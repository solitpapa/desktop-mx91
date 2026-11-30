package main
import("bytes";"crypto/sha256";"encoding/binary";"fmt";"math";"os";"os/exec";"path/filepath";"strings";"testing")
func decoder(t *testing.T)string{t.Helper();p:=os.Getenv("FLAC_VERIFIER");if !filepath.IsAbs(p){t.Fatal("FLAC_VERIFIER must be absolute")};return p}
func fixture(t *testing.T,dir,name string,secs,level int,tag string)string{
 t.Helper();var e error;dir,e=filepath.EvalSymlinks(dir);if e!=nil{t.Fatal(e)};var b bytes.Buffer
 w:=func(v any){if e:=binary.Write(&b,binary.LittleEndian,v);e!=nil{t.Fatal(e)}}
 n:=8000*secs;b.WriteString("RIFF");w(uint32(36+n*2));b.WriteString("WAVEfmt ");w(uint32(16));w(uint16(1));w(uint16(1));w(uint32(8000));w(uint32(16000));w(uint16(2));w(uint16(16));b.WriteString("data");w(uint32(n*2))
 for i:=0;i<n;i++{w(int16(15000*math.Sin(float64(i)*.07)))}
 wav:=filepath.Join(dir,name+".wav");if e:=os.WriteFile(wav,b.Bytes(),0600);e!=nil{t.Fatal(e)}
 p:=filepath.Join(dir,name+".flac")
 cmd:=exec.Command(decoder(t),"--silent","--force",fmt.Sprintf("-%d",level),"-T","ARTIST=Test Artist","-T","TITLE="+tag,"-o",p,wav)
 if v,e:=cmd.CombinedOutput();e!=nil{t.Fatalf("%v: %s",e,v)}
 return p
}
func TestRealFLAC(t *testing.T){
 aRoot,bRoot:=t.TempDir(),t.TempDir();a:=fixture(t,aRoot,"a",15,0,"Track");b:=fixture(t,bRoot,"b",15,8,"Track");c:=fixture(t,bRoot,"c",2,5,"Track")
 r:=scan([]string{aRoot,bRoot},decoder(t));if len(r.Errors)!=0||r.Count!=3||len(r.Groups)!=1{t.Fatalf("%+v",r)}
 g:=r.Groups[0];if g.Kind!="review"||g.Recommended!=""||!strings.Contains(g.Reason,">10"){t.Fatal(g)}
 m:=map[string]Track{};for _,v:=range g.Tracks{m[v.Path]=v;if v.Integrity!="verified"||v.PCMSHA==""{t.Fatal(v)}}
 if m[a].PCMSHA!=m[b].PCMSHA||m[a].AudioSHA==m[b].AudioSHA||m[c].Seconds!=2{t.Fatal(m)}
 if group([]Track{m[a],m[b]})[0].Kind!="exact"{t.Fatal("PCM duplicate missed")}
 f,_:=os.ReadFile(a);if m[a].FileSHA!=fmt.Sprintf("%x",sha256.Sum256(f)){t.Fatal("wrong file hash")}
 if m[a].Bitrate<=0||m[a].PCMRate!=128{t.Fatal("invalid bitrate")}
}
func TestCopyAndNoOverwrite(t *testing.T){
 root,dst:=t.TempDir(),t.TempDir();p:=fixture(t,root,"source",2,5,"../A/B");r:=scan([]string{root},decoder(t));tr:=r.Groups[0].Tracks[0]
 job:=Job{Roots:[]string{root},Destination:dst,Tracks:[]Track{tr}}
 if e:=copyJob(job,decoder(t));len(e)!=0{t.Fatal(e)}
 items,_:=os.ReadDir(dst);if len(items)!=1{t.Fatal(items)}
 a,_:=os.ReadFile(p);b,_:=os.ReadFile(filepath.Join(dst,items[0].Name()));if !bytes.Equal(a,b){t.Fatal("source bytes differ")}
 if e:=copyJob(job,decoder(t));len(e)!=0{t.Fatal("idempotent copy failed",e)}
 items,_=os.ReadDir(dst);if len(items)!=1{t.Fatal("duplicate copy")}
 job.Destination=root;if e:=copyJob(job,decoder(t));len(e)!=1{t.Fatal("overlap accepted")}
 job.Destination=dst;os.WriteFile(p,[]byte("changed"),0600);if e:=copyJob(job,decoder(t));len(e)!=1{t.Fatal("stale source accepted")}
}
func TestDifferentVersions(t *testing.T){
 root,dst:=t.TempDir(),t.TempDir();a:=fixture(t,root,"a",15,5,"Song");b:=fixture(t,root,"b",2,5,"Song");r:=scan([]string{root},decoder(t));j:=Job{Roots:[]string{root},Destination:dst,Tracks:r.Groups[0].Tracks}
 if e:=copyJob(j,decoder(t));len(e)!=0{t.Fatal(e)}
 items,_:=os.ReadDir(dst);if len(items)!=2{t.Fatal(items)}
 for _,p:=range []string{a,b}{orig,_:=os.ReadFile(p);found:=false;for _,it:=range items{v,_:=os.ReadFile(filepath.Join(dst,it.Name()));if bytes.Equal(orig,v){found=true}};if !found{t.Fatal("missing source")}}
}
func TestCorruptAndSymlinks(t *testing.T){
 root:=t.TempDir();p:=fixture(t,root,"source",2,5,"Song");v,_:=os.ReadFile(p);v[len(v)-15]^=255;os.WriteFile(p,v,0600);os.Symlink(p,filepath.Join(root,"alias.flac"));os.WriteFile(filepath.Join(root,"fake.flac"),[]byte("fLaC\xff\xff\xff\xff"),0600)
 r:=scan([]string{root},decoder(t));if r.Count!=2||len(r.Errors)!=1||r.Groups[0].Recommended!=""||r.Groups[0].Tracks[0].Integrity!="failed"{t.Fatalf("%+v",r)}
}
func TestUnverifiedBlocked(t *testing.T){
 root,dst:=t.TempDir(),t.TempDir();fixture(t,root,"source",1,5,"Track");r:=scan([]string{root},"");if r.Groups[0].Recommended!=""{t.Fatal(r)}
 if e:=copyJob(Job{Roots:[]string{root},Destination:dst,Tracks:r.Groups[0].Tracks},"");len(e)!=1{t.Fatal(e)}
}
func TestBounds(t *testing.T){
 for _,data:=range [][]byte{{},{0,0,0,0},{255,255,255,255},make([]byte,40)}{tr:=Track{Tags:map[string][]string{}};_=parseTags(data,&tr);_=parsePicture(data,&tr)}
 if !within("/a","/a/b")||within("/a","/ab"){t.Fatal("bad containment")}
 if strings.ContainsAny(safeName("../x\\y:z\n"),"/\\:\n"){t.Fatal("unsafe name")}
}
func TestGroupScale(t *testing.T){
 ts:=make([]Track,25000);for i:=range ts{ts[i]=Track{Path:fmt.Sprintf("/a/%d.flac",i),Rate:44100,Bits:16,Channels:2,Samples:44100,Seconds:1,PCMSHA:fmt.Sprint(i/2),Integrity:"verified"}}
 gs:=group(ts);if len(gs)!=12500{t.Fatal(len(gs))};for _,g:=range gs{if g.Kind!="exact"||len(g.Tracks)!=2||g.Recommended==""{t.Fatal(g)}}
}
func FuzzMetadata(f *testing.F){f.Add([]byte{0,0,0,0,0,0,0,0});f.Add([]byte{255,255,255,255});f.Fuzz(func(t *testing.T,b []byte){if len(b)>100000{return};tr:=Track{Tags:map[string][]string{}};_=parseTags(b,&tr);_=parsePicture(b,&tr)})}

func TestNoStoredMD5(t *testing.T){
 root,dst:=t.TempDir(),t.TempDir();p:=fixture(t,root,"no-md5",2,5,"Song")
 v,e:=os.ReadFile(p);if e!=nil{t.Fatal(e)};for i:=26;i<42;i++{v[i]=0}
 if e=os.WriteFile(p,v,0600);e!=nil{t.Fatal(e)}
 r:=scan([]string{root},decoder(t));if len(r.Errors)!=0||len(r.Groups)!=1{t.Fatal(r)}
 tr:=r.Groups[0].Tracks[0];if tr.Integrity!="verified"||tr.PCMSHA==""||tr.MD5!=strings.Repeat("0",32){t.Fatal(tr)}
 if e:=copyJob(Job{Roots:[]string{root},Destination:dst,Tracks:[]Track{tr}},decoder(t));len(e)!=0{t.Fatal(e)}
 v[len(v)-15]^=255;if e=os.WriteFile(p,v,0600);e!=nil{t.Fatal(e)}
 r=scan([]string{root},decoder(t));if r.Groups[0].Tracks[0].Integrity=="verified"{t.Fatal("corrupt file without MD5 accepted")}
}
