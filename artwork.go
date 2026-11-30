package main
import (
 "bytes"
 "encoding/binary"
 "encoding/base64"
 "strings"
 "errors"
 "image"
 _ "image/jpeg"
 _ "image/png"
 "io"
 "os"
 "path/filepath"
)
const maxArtworkBytes=16<<20
type ArtworkResult struct {
 Data []byte `json:"data,omitempty"`
 Width int `json:"width"`
 Height int `json:"height"`
 Format string `json:"format"`
 Error string `json:"error"`
 priority int
}
func pictureData(b []byte)(ArtworkResult,error){
 c:=cursor{b:b};o:=binary.BigEndian
 typ,e:=c.num(o);if e!=nil{return ArtworkResult{},e}
 mime,e:=c.field(o);if e!=nil{return ArtworkResult{},e}
 if _,e=c.field(o);e!=nil{return ArtworkResult{},e}
 if _,e=c.take(16);e!=nil{return ArtworkResult{},e}
 data,e:=c.field(o);if e!=nil||c.p!=len(b){return ArtworkResult{},errors.New("invalid picture")}
 if typ>20||string(mime)=="-->"{return ArtworkResult{},nil}
 priority:=1;if typ==3{priority=3}else if typ==0{priority=2}
 return imagePicture(data,priority),nil
}
func imagePicture(data []byte,priority int)ArtworkResult{
 if len(data)==0||len(data)>maxArtworkBytes{return ArtworkResult{}}
 cfg,format,e:=image.DecodeConfig(bytes.NewReader(data))
 if e!=nil||cfg.Width<1||cfg.Height<1||cfg.Width>12000||cfg.Height>12000||int64(cfg.Width)*int64(cfg.Height)>64_000_000{return ArtworkResult{}}
 if format!="jpeg"&&format!="png"{return ArtworkResult{}}
 return ArtworkResult{Data:data,Width:cfg.Width,Height:cfg.Height,Format:format,priority:priority}
}
func commentPicture(key,value string)ArtworkResult{
 if len(value)>base64.StdEncoding.EncodedLen(maxArtworkBytes){return ArtworkResult{}}
 data,e:=base64.StdEncoding.DecodeString(value)
 if e!=nil{data,e=base64.RawStdEncoding.DecodeString(value)}
 if e!=nil{return ArtworkResult{}}
 if key=="METADATA_BLOCK_PICTURE"{p,_:=pictureData(data);return p}
 if key=="COVERART"{return imagePicture(data,2)}
 return ArtworkResult{}
}
func bestPicture(a,b ArtworkResult)ArtworkResult{
 if len(b.Data)>0&&(len(a.Data)==0||b.priority>a.priority||(b.priority==a.priority&&b.Width*b.Height>a.Width*a.Height)){return b}
 return a
}
func commentArtwork(b []byte)ArtworkResult{
 c:=cursor{b:b};if _,e:=c.field(binary.LittleEndian);e!=nil{return ArtworkResult{}}
 n,e:=c.num(binary.LittleEndian);if e!=nil||n>100000{return ArtworkResult{}}
 var best ArtworkResult
 for i:=uint32(0);i<n;i++{
  v,e:=c.field(binary.LittleEndian);if e!=nil{return best}
  k,s,ok:=strings.Cut(string(v),"=");if !ok{continue}
  k=strings.ToUpper(k);if k=="COVERART"||k=="METADATA_BLOCK_PICTURE"{best=bestPicture(best,commentPicture(k,s))}
 }
 return best
}
func readArtwork(j Job)ArtworkResult{
 fail:=func(s string)ArtworkResult{return ArtworkResult{Error:s}}
 if len(j.Tracks)!=1{return fail("Wybierz jeden plik")}
 t:=j.Tracks[0]
 real,e:=filepath.EvalSymlinks(t.Path);if e!=nil||real!=t.Path{return fail("Zmieniono ścieżkę pliku")}
 allowed:=false;for _,p:=range j.Roots{r,e:=realDir(p);if e==nil&&within(r,real){allowed=true}}
 if !allowed{return fail("Plik poza folderami źródłowymi")}
 st,e:=os.Lstat(real);if e!=nil||!st.Mode().IsRegular()||st.Size()!=t.Size||st.ModTime().UnixNano()!=t.Modified{return fail("Plik zmieniony; przeskanuj ponownie")}
 f,e:=os.Open(real);if e!=nil{return fail(e.Error())};defer f.Close()
 opened,e:=f.Stat();if e!=nil||!os.SameFile(st,opened){return fail("Plik zmieniony")}
 magic,e:=readN(f,4);if e!=nil||string(magic)!="fLaC"{return fail("Niepoprawny FLAC")}
 var best ArtworkResult
 var off int64=4
 for i:=0;i<4096;i++{
  h,e:=readN(f,4);if e!=nil{return fail("Niepoprawne metadane FLAC")}
  typ:=h[0]&127;n:=int(h[1])<<16|int(h[2])<<8|int(h[3]);off+=int64(n+4)
  if off>metadataLimit||off>=st.Size()||typ==127||(i==0&&(typ!=0||n!=34)){return fail("Niepoprawne metadane FLAC")}
  if typ==6&&n<=maxArtworkBytes {
   b,e:=readN(f,n);if e!=nil{return fail("Niepoprawna okładka")}
   pic,e:=pictureData(b);if e!=nil{return fail("Niepoprawna okładka")}
   best=bestPicture(best,pic)
  }else if typ==4&&n<=maxArtworkBytes{
   b,e:=readN(f,n);if e!=nil{return fail("Niepoprawne metadane FLAC")}
   best=bestPicture(best,commentArtwork(b))
  }else if _,e=f.Seek(int64(n),io.SeekCurrent);e!=nil{return fail("Niepoprawne metadane")}
  if h[0]&128!=0{
   end,e:=f.Stat();if e!=nil||end.Size()!=t.Size||end.ModTime().UnixNano()!=t.Modified{return fail("Plik zmieniony")}
   return best
  }
 }
 return fail("Za dużo bloków metadanych")
}
