package main
import("testing";"os";"bytes";"image";"image/color";"image/png";"encoding/binary";"crypto/sha256";"path/filepath")
func TestArtworkReadOnly(t *testing.T){
 root:=t.TempDir();p:=fixture(t,root,"cover",2,5,"Artwork")
 var pic bytes.Buffer
 im:=image.NewRGBA(image.Rect(0,0,48,32));im.Set(1,1,color.RGBA{255,0,0,255})
 if e:=png.Encode(&pic,im);e!=nil{t.Fatal(e)}
 var block bytes.Buffer
 put:=func(v uint32){if e:=binary.Write(&block,binary.BigEndian,v);e!=nil{t.Fatal(e)}}
 field:=func(b []byte){put(uint32(len(b)));block.Write(b)}
 put(3);field([]byte("image/png"));field(nil);put(100);put(100);put(24);put(0);field(pic.Bytes())
 original,e:=os.ReadFile(p);if e!=nil{t.Fatal(e)}
 n:=block.Len();data:=append([]byte{},original[:42]...);data[4]&=127
 data=append(data,6,byte(n>>16),byte(n>>8),byte(n));data=append(data,block.Bytes()...);data=append(data,original[42:]...)
 if e=os.WriteFile(p,data,0600);e!=nil{t.Fatal(e)}
 r:=scan([]string{root},decoder(t));if len(r.Errors)!=0||len(r.Groups)!=1{t.Fatal(r)}
 tr:=r.Groups[0].Tracks[0];j:=Job{Roots:[]string{root},Tracks:[]Track{tr}}
 a:=readArtwork(j);if a.Error!=""||a.Width!=48||a.Height!=32||a.Format!="png"||!bytes.Equal(a.Data,pic.Bytes()){t.Fatal(a.Error,a.Width,a.Height,a.Format)}
 after,_:=os.ReadFile(p);if sha256.Sum256(after)!=sha256.Sum256(data){t.Fatal("source changed")}
 j.Roots=[]string{t.TempDir()};if readArtwork(j).Error==""{t.Fatal("outside roots accepted")}
 j.Roots=[]string{root};j.Tracks[0].Modified--;if readArtwork(j).Error==""{t.Fatal("stale accepted")}
 alias:=filepath.Join(filepath.Dir(p),"alias.flac");if e=os.Symlink(p,alias);e!=nil{t.Fatal(e)}
 j.Tracks[0]=tr;j.Tracks[0].Path=alias;if readArtwork(j).Error==""{t.Fatal("symlink accepted")}
}
func TestArtworkMissing(t *testing.T){
 root:=t.TempDir();fixture(t,root,"none",1,5,"Artwork");r:=scan([]string{root},decoder(t))
 a:=readArtwork(Job{Roots:[]string{root},Tracks:r.Groups[0].Tracks})
 if a.Error!=""||len(a.Data)!=0{t.Fatal(a)}
}
