package main
import("testing";"os";"os/exec";"path/filepath";"math";"fmt")
func depthFixture(t *testing.T,root,name string,depth int,extra bool,freq float64)string{
 t.Helper();root,e:=filepath.EvalSymlinks(root);if e!=nil{t.Fatal(e)}
 raw:=filepath.Join(root,name+".raw");p:=filepath.Join(root,name+".flac")
 b:=make([]byte,8000*3*((depth+7)/8));n:=(depth+7)/8
 for i:=0;i<8000*3;i++{v:=int32(15000*math.Sin(float64(i)*freq));if depth==24{v*=256;if extra{v+=int32(i%101-50)}};for k:=0;k<n;k++{b[i*n+k]=byte(uint32(v)>>uint(8*k))}}
 if e=os.WriteFile(raw,b,0600);e!=nil{t.Fatal(e)}
 cmd:=exec.Command(decoder(t),"--silent","--force-raw-format","--endian=little","--sign=signed","--channels=1","--sample-rate=8000",fmt.Sprintf("--bps=%d",depth),"-T","ARTIST=Fixture","-T","TITLE=Same recording","-o",p,raw)
 if v,e:=cmd.CombinedOutput();e!=nil{t.Fatalf("%v %s",e,v)};return p
}
func TestQualityUpgrade(t *testing.T){
 for _,tc:=range []struct{name string;extra bool;freq float64;want string}{{"additional-bits",true,.07,"quality"},{"zero-padded",false,.07,"review"},{"different-audio",true,.08,"review"}}{
  t.Run(tc.name,func(t *testing.T){
   root:=t.TempDir();depthFixture(t,root,"a",16,false,.07);p:=depthFixture(t,root,"b",24,tc.extra,tc.freq)
   r:=scan([]string{root},decoder(t));if len(r.Errors)!=0||len(r.Groups)!=1||r.Groups[0].Kind!=tc.want{t.Fatalf("%+v",r)}
   if tc.want=="quality"&&r.Groups[0].Recommended!=p{t.Fatal(r.Groups[0])}
   if tc.want=="review"&&r.Groups[0].Recommended!=""{t.Fatal("unconfirmed recommendation")}
  })
 }
}
func TestFullVersionExactPrefix(t *testing.T){
 root:=t.TempDir();fixture(t,root,"short",35,5,"Same");long:=fixture(t,root,"long",50,5,"Same")
 r:=scan([]string{root},decoder(t));if len(r.Errors)!=0||len(r.Groups)!=1||r.Groups[0].Kind!="full"||r.Groups[0].Recommended!=long{t.Fatalf("%+v",r)}
}
