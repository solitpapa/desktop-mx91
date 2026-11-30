package main
import("testing";"os";"bytes";"image";"image/color";"image/png";"encoding/binary";"encoding/base64";"crypto/sha256";"path/filepath")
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

func TestArtworkZeroDeclaredAndComment(t *testing.T){
 var buf bytes.Buffer
 if e:=png.Encode(&buf,image.NewRGBA(image.Rect(0,0,31,23)));e!=nil{t.Fatal(e)}
 var block bytes.Buffer
 put:=func(v uint32){if e:=binary.Write(&block,binary.BigEndian,v);e!=nil{t.Fatal(e)}}
 field:=func(b []byte){put(uint32(len(b)));block.Write(b)}
 put(0);field([]byte("image/png"));field(nil);put(0);put(0);put(0);put(0);field(buf.Bytes())
 tr:=Track{Tags:map[string][]string{}}
 if e:=parsePicture(block.Bytes(),&tr);e!=nil||!tr.Cover||tr.CoverWidth!=31||tr.CoverHeight!=23{t.Fatal(tr,e)}
 for _,item:=range []struct{k string;b []byte}{{"METADATA_BLOCK_PICTURE",block.Bytes()},{"COVERART",buf.Bytes()}}{
  text:=item.k+"="+base64.StdEncoding.EncodeToString(item.b)
  var b bytes.Buffer
  for _,v:=range []uint32{0,1,uint32(len(text))}{if e:=binary.Write(&b,binary.LittleEndian,v);e!=nil{t.Fatal(e)}}
  b.WriteString(text)
  track:=Track{Tags:map[string][]string{}}
  if e:=parseTags(b.Bytes(),&track);e!=nil||!track.Cover||track.CoverWidth!=31||len(track.Tags)!=0{t.Fatal(track,e)}
  a:=commentArtwork(b.Bytes());if a.Width!=31||a.Height!=23||a.Format!="png"{t.Fatal(a)}
 }
}
func TestDecodeHashRejectsWrongMD5(t *testing.T){
 root:=t.TempDir();p:=fixture(t,root,"wrong",2,5,"Song")
 tr,e:=inspect(p,filepath.Dir(p));if e!=nil{t.Fatal(e)}
 if decodeHash(tr,decoder(t))==""{t.Fatal("valid rejected")}
 tr.MD5="11111111111111111111111111111111"
 if decodeHash(tr,decoder(t))!=""{t.Fatal("wrong MD5 accepted")}
}
