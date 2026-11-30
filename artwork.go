package main
import (
 "bytes"
 "encoding/binary"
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
}
func pictureData(b []byte)(ArtworkResult,error){
 c:=cursor{b:b};o:=binary.BigEndian
 typ,e:=c.num(o);if e!=nil{return ArtworkResult{},e}
 mime,e:=c.field(o);if e!=nil{return ArtworkResult{},e}
 if _,e=c.field(o);e!=nil{return ArtworkResult{},e}
 if _,e=c.take(16);e!=nil{return ArtworkResult{},e}
 data,e:=c.field(o);if e!=nil||c.p!=len(b){return ArtworkResult{},errors.New("invalid picture")}
 if typ!=3||string(mime)=="-->"||len(data)==0||len(data)>maxArtworkBytes{return ArtworkResult{},nil}
 cfg,format,e:=image.DecodeConfig(bytes.NewReader(data))
 if e!=nil||cfg.Width<1||cfg.Height<1||cfg.Width>12000||cfg.Height>12000||int64(cfg.Width)*int64(cfg.Height)>64_000_000{return ArtworkResult{},nil}
 if format!="jpeg"&&format!="png"{return ArtworkResult{},nil}
 return ArtworkResult{Data:data,Width:cfg.Width,Height:cfg.Height,Format:format},nil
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
   if pic.Width*pic.Height>best.Width*best.Height{best=pic}
  }else if _,e=f.Seek(int64(n),io.SeekCurrent);e!=nil{return fail("Niepoprawne metadane")}
  if h[0]&128!=0{
   end,e:=f.Stat();if e!=nil||end.Size()!=t.Size||end.ModTime().UnixNano()!=t.Modified{return fail("Plik zmieniony")}
   return best
  }
 }
 return fail("Za dużo bloków metadanych")
}
