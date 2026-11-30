package main
import (
 "bufio"
 "context"
 "crypto/sha256"
 "crypto/md5"
 "encoding/binary"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "os"
 "os/exec"
 "os/signal"
 "syscall"
 "path/filepath"
 "sort"
 "strings"
 "sync"
 "time"
 "unicode"
)
// Set once in the CLI for scan commands only, before any work begins.
var operationContext=context.Background()
type cancelReader struct{r io.Reader}
func(c cancelReader)Read(p []byte)(int,error){
 if e:=operationContext.Err();e!=nil{return 0,e}
 return c.r.Read(p)
}
const metadataLimit=64<<20
type Track struct {
 Path string `json:"path"`
 Root string `json:"root"`
 Size int64 `json:"size"`
 Modified int64 `json:"modified"`
 Rate int `json:"rate"`
 Bits int `json:"bits"`
 Channels int `json:"channels"`
 Samples uint64 `json:"samples"`
 Seconds float64 `json:"seconds"`
 Bitrate float64 `json:"bitrate"`
 PCMRate int `json:"pcmRate"`
 MD5 string `json:"md5"`
 AudioSHA string `json:"audioSHA"`
 PCMSHA string `json:"pcmSHA"`
 FileSHA string `json:"fileSHA"`
 Tags map[string][]string `json:"tags"`
 Cover bool `json:"cover"`
 CoverWidth uint32 `json:"coverWidth"`
 CoverHeight uint32 `json:"coverHeight"`
 coverPriority int
 Lyrics bool `json:"lyrics"`
 Integrity string `json:"integrity"`
}
type Group struct {
 Tracks []Track `json:"tracks"`
 Kind string `json:"kind"`
 Reason string `json:"reason"`
 Recommended string `json:"recommended,omitempty"`
}
type Report struct {
 Groups []Group `json:"groups"`
 Errors []string `json:"errors"`
 Count int `json:"count"`
 IgnoredAppleDouble int `json:"ignoredAppleDouble"`
 CacheHits int `json:"cacheHits"`
}
type Job struct {
 Roots []string `json:"roots"`
 Destination string `json:"destination"`
 Tracks []Track `json:"tracks"`
 Cleanup []CleanupPlan `json:"cleanup,omitempty"`
 Batch string `json:"batch,omitempty"`
 Workers int `json:"workers,omitempty"`
}
func readN(r io.Reader,n int)([]byte,error){
 if n<0||n>metadataLimit{return nil,errors.New("invalid length")}
 b:=make([]byte,n);_,e:=io.ReadFull(r,b);return b,e
}
type cursor struct{b []byte;p int}
func(c *cursor) take(n uint32)([]byte,error){
 if uint64(n)>uint64(len(c.b)-c.p){return nil,io.ErrUnexpectedEOF}
 s:=c.b[c.p:c.p+int(n)];c.p+=int(n);return s,nil
}
func(c *cursor) num(order binary.ByteOrder)(uint32,error){b,e:=c.take(4);if e!=nil{return 0,e};return order.Uint32(b),nil}
func(c *cursor) field(order binary.ByteOrder)([]byte,error){n,e:=c.num(order);if e!=nil{return nil,e};return c.take(n)}
func parseTags(b []byte,t *Track)error{
 c:=cursor{b:b};if _,e:=c.field(binary.LittleEndian);e!=nil{return e}
 n,e:=c.num(binary.LittleEndian);if e!=nil||n>100000{return errors.New("invalid comment count")}
 for i:=uint32(0);i<n;i++{
  v,e:=c.field(binary.LittleEndian);if e!=nil{return e}
  k,s,ok:=strings.Cut(string(v),"=");if !ok||len(k)>128{continue}
  // Limit retained text independently of input file metadata size.
  k=strings.ToUpper(k)
  // Embedded artwork may be encoded in Vorbis comments instead of a native PICTURE.
  // Never send megabytes of base64 through the track report or tag viewer.
  if k=="METADATA_BLOCK_PICTURE"||k=="COVERART"{
   applyPicture(t,commentPicture(k,s))
   continue
  }
  if len(s)>1<<20{return errors.New("oversized tag")}
  t.Tags[k]=append(t.Tags[k],s)
 }
 if c.p!=len(b){return errors.New("trailing comments")};return nil
}
func parsePicture(b []byte,t *Track)error{
 pic,e:=pictureData(b);if e!=nil{return e}
 applyPicture(t,pic)
 return nil
}
func applyPicture(t *Track,pic ArtworkResult){
 if len(pic.Data)==0{return}
 area:=uint64(pic.Width)*uint64(pic.Height)
 if !t.Cover||pic.priority>t.coverPriority||(pic.priority==t.coverPriority&&area>uint64(t.CoverWidth)*uint64(t.CoverHeight)){
  t.Cover=true;t.CoverWidth=uint32(pic.Width);t.CoverHeight=uint32(pic.Height);t.coverPriority=pic.priority
 }
}
func inspect(path,root string)(Track,error){
 t:=Track{Path:path,Root:root,Tags:map[string][]string{},Integrity:"unverified"}
 st,e:=os.Lstat(path);if e!=nil{return t,e};if !st.Mode().IsRegular(){return t,errors.New("not regular")}
 t.Size=st.Size();t.Modified=st.ModTime().UnixNano()
 f,e:=os.Open(path);if e!=nil{return t,e};defer f.Close()
 opened,e:=f.Stat();if e!=nil||!os.SameFile(st,opened){return t,errors.New("file changed")}
 whole:=sha256.New();r:=bufio.NewReaderSize(io.TeeReader(cancelReader{f},whole),128<<10)
 b,e:=readN(r,4);if e!=nil||string(b)!="fLaC"{return t,errors.New("not native FLAC")}
 off:=int64(4);stream,comments:=false,false
 for blocks:=0;;blocks++{
  if blocks>=4096{return t,errors.New("too many metadata blocks")}
  h,e:=readN(r,4);if e!=nil{return t,e}
  typ:=h[0]&127;n:=int(h[1])<<16|int(h[2])<<8|int(h[3]);off+=int64(n+4)
  if off>metadataLimit||off>=t.Size{return t,errors.New("metadata bounds")}
  b,e:=readN(r,n);if e!=nil{return t,e}
  if blocks==0&&typ!=0{return t,errors.New("missing STREAMINFO")}
  switch typ{
  case 0:
   if stream||n!=34{return t,errors.New("invalid STREAMINFO")};stream=true
   v:=binary.BigEndian.Uint64(b[10:18]);t.Rate=int(v>>44);t.Channels=int((v>>41)&7)+1;t.Bits=int((v>>36)&31)+1;t.Samples=v&((1<<36)-1);t.MD5=hex.EncodeToString(b[18:34])
  case 4:
   if comments{return t,errors.New("multiple comment blocks")};comments=true;if e=parseTags(b,&t);e!=nil{return t,e}
  case 6:
   if e=parsePicture(b,&t);e!=nil{return t,e}
  case 127:return t,errors.New("invalid block type")
  }
  if h[0]&128!=0{break}
 }
 if !stream||t.Rate<=0||t.Rate>655350||t.Bits<4||t.Bits>32||t.Samples==0{return t,errors.New("invalid or unknown stream parameters")}
 audio:=sha256.New();n,e:=io.Copy(audio,r);if e!=nil||n!=t.Size-off||n<=0{return t,errors.New("audio truncated or changed")}
 end,e:=f.Stat();if e!=nil||end.Size()!=t.Size||end.ModTime().UnixNano()!=t.Modified{return t,errors.New("file changed")}
 t.AudioSHA=hex.EncodeToString(audio.Sum(nil));t.FileSHA=hex.EncodeToString(whole.Sum(nil));t.Seconds=float64(t.Samples)/float64(t.Rate);t.Bitrate=float64(n)*8/t.Seconds/1000;t.PCMRate=t.Rate*t.Bits*t.Channels/1000
 t.Lyrics=len(t.Tags["LYRICS"])+len(t.Tags["UNSYNCEDLYRICS"])+len(t.Tags["SYNCEDLYRICS"])>0
 return t,nil
}
// FLAC may legitimately have no STREAMINFO MD5. Feed via stdin so diagnostics
// cannot contain a filename controlled by untrusted metadata. Permit only the
// exact upstream absent-MD5 warning; any other diagnostic fails closed.
type diagnostics struct{ text strings.Builder; overflow bool }
func(d *diagnostics) Write(p []byte)(int,error){
 if d.text.Len()+len(p)>4096{d.overflow=true;return len(p),nil}
 _,_=d.text.Write(p);return len(p),nil
}
func(d *diagnostics) ok()bool{
 if d.overflow{return false}
 v:=strings.TrimSpace(d.text.String())
 return v==""||v=="-: WARNING, cannot check MD5 signature since it was unset in the STREAMINFO"
}
func verify(path,decoder string)string{
 if decoder==""{return "unverified"}
 f,e:=os.Open(path);if e!=nil{return "failed"};defer f.Close()
 ctx,cancel:=context.WithTimeout(operationContext,3*time.Minute);defer cancel()
 diag:=&diagnostics{}
 cmd:=exec.CommandContext(ctx,decoder,"--test","--silent","--","-")
 cmd.Env=[]string{"PATH=/usr/bin:/bin","LC_ALL=C","LANG=C"};cmd.Stdin=f;cmd.Stdout=io.Discard;cmd.Stderr=diag
 if e:=cmd.Run();e!=nil{if ctx.Err()!=nil{return "timeout"};return "failed"}
 if !diag.ok(){return "failed"};return "verified"
}
func decodeHash(t Track,decoder string)string{
 if decoder==""{return ""}
 f,e:=os.Open(t.Path);if e!=nil{return ""};defer f.Close()
 ctx,cancel:=context.WithTimeout(operationContext,3*time.Minute);defer cancel()
 diag:=&diagnostics{}
 cmd:=exec.CommandContext(ctx,decoder,"--decode","--stdout","--force-raw-format","--endian=little","--sign=signed","--silent","--","-")
 cmd.Env=[]string{"PATH=/usr/bin:/bin","LC_ALL=C","LANG=C"};cmd.Stdin=f;cmd.Stderr=diag
 pipe,e:=cmd.StdoutPipe();if e!=nil{return ""};if e=cmd.Start();e!=nil{return ""}
 expected:=int64(t.Samples)*int64(t.Channels)*int64((t.Bits+7)/8);h:=sha256.New();m:=md5.New();n,e:=io.Copy(io.MultiWriter(h,m),io.LimitReader(pipe,expected+1))
 if n!=expected||e!=nil{cancel()};if err:=cmd.Wait();err!=nil||n!=expected||e!=nil||!diag.ok(){return ""}
 // FLAC STREAMINFO MD5 is over signed, little-endian interleaved PCM.
 // Check it independently in the same full decode, not with a second decode.
 if t.MD5!=strings.Repeat("0",32)&&t.MD5!=hex.EncodeToString(m.Sum(nil)){return ""}
 return hex.EncodeToString(h.Sum(nil))
}
func first(t Track,k string)string{if a:=t.Tags[k];len(a)>0{return a[0]};return ""}
func norm(s string)string{return strings.Join(strings.FieldsFunc(strings.ToLower(s),func(r rune)bool{return !unicode.IsLetter(r)&&!unicode.IsNumber(r)})," ")}
func key(t Track)string{
 a:=norm(strings.Join(t.Tags["ARTIST"]," "));b:=norm(first(t,"TITLE"));if a==""||b==""{return ""};return a+"\x00"+b
}
func exact(t Track)string{
 if t.Integrity!="verified"||t.PCMSHA==""{return "unverified:"+t.Path}
 return fmt.Sprintf("%d/%d/%d/%d/%s",t.Rate,t.Bits,t.Channels,t.Samples,t.PCMSHA)
}
func rank(t Track)int{
 n:=0;for _,k:=range []string{"TITLE","ARTIST","ALBUM","DATE","GENRE","ISRC","TRACKNUMBER"}{if first(t,k)!=""{n++}}
 if t.Lyrics{n+=2};if t.Cover{n+=2};return n
}
func group(tracks []Track)[]Group{
 parent:=make([]int,len(tracks));for i:=range parent{parent[i]=i}
 root:=func(i int)int{for parent[i]!=i{parent[i]=parent[parent[i]];i=parent[i]};return i}
 seen:=map[string]int{}
 for i,t:=range tracks{
  keys:=[]string{"audio:"+exact(t)};if k:=key(t);k!=""{keys=append(keys,"tag:"+k)};if k:=strings.ToUpper(strings.TrimSpace(first(t,"ISRC")));k!=""{keys=append(keys,"isrc:"+k)}
  for _,k:=range keys{if j,ok:=seen[k];ok{parent[root(i)]=root(j)}else{seen[k]=i}}
 }
 by:=map[int][]Track{};for i,t:=range tracks{j:=root(i);by[j]=append(by[j],t)}
 out:=make([]Group,0,len(by))
 for _,ts:=range by{
  sort.SliceStable(ts,func(i,j int)bool{
   a,b:=ts[i],ts[j];if (a.Integrity=="verified")!=(b.Integrity=="verified"){return a.Integrity=="verified"}
   if a.Seconds!=b.Seconds{return a.Seconds>b.Seconds};if a.Bits!=b.Bits{return a.Bits>b.Bits};if a.Rate!=b.Rate{return a.Rate>b.Rate};if rank(a)!=rank(b){return rank(a)>rank(b)}
   if uint64(a.CoverWidth)*uint64(a.CoverHeight)!=uint64(b.CoverWidth)*uint64(b.CoverHeight){return uint64(a.CoverWidth)*uint64(a.CoverHeight)>uint64(b.CoverWidth)*uint64(b.CoverHeight)};if a.Bitrate!=b.Bitrate{return a.Bitrate>b.Bitrate};return a.Path<b.Path
  })
  g:=Group{Tracks:ts,Kind:"review",Reason:"Różne dane audio lub brak weryfikacji. Wybierz właściwą wersję ręcznie."}
  same:=true;min,max:=ts[0].Seconds,ts[0].Seconds
  for _,t:=range ts{if exact(t)!=exact(ts[0]){same=false};if t.Seconds<min{min=t.Seconds};if t.Seconds>max{max=t.Seconds}}
  if same&&ts[0].Integrity=="verified"&&ts[0].PCMSHA!=""{
   g.Kind="exact";g.Reason="Identyczne zweryfikowane PCM i parametry. Bitrate kompresji nie oznacza różnicy jakości."
   if len(ts)==1{g.Kind="unique";g.Reason="Brak kandydata według tagów, ISRC lub identycznego PCM; brak pełnego fingerprintingu."}
   g.Recommended=ts[0].Path
  }
  if !same&&max-min>10{g.Reason="Różnica czasu >10 s: możliwy fragment DJ seta lub odrębna wersja. Nie wybieramy automatycznie."}
  out=append(out,g)
 }
 sort.Slice(out,func(i,j int)bool{return out[i].Tracks[0].Path<out[j].Tracks[0].Path});return out
}
func realDir(s string)(string,error){p,e:=filepath.Abs(s);if e!=nil{return "",e};r,e:=filepath.EvalSymlinks(p);if e!=nil{return "",e};st,e:=os.Stat(r);if e!=nil||!st.IsDir(){return "",errors.New("not a directory")};return r,nil}
func within(base,p string)bool{r,e:=filepath.Rel(base,p);return e==nil&&r!=".."&&!strings.HasPrefix(r,".."+string(os.PathSeparator))}
// Compare filesystem identities as well as strings, including APFS case aliases.
func directoryAncestor(base,p string) bool{
 ref,e:=os.Stat(base);if e!=nil{return true}
 for {
  current,e:=os.Stat(p);if e!=nil{return true}
  if os.SameFile(ref,current){return true}
  parent:=filepath.Dir(p);if parent==p{return false};p=parent
 }
}
type ScanProgress struct {
 Phase string `json:"phase"`
 Done int `json:"done"`
 Total int `json:"total"`
 Current string `json:"current"`
 Files int `json:"files"`
 Groups int `json:"groups"`
 Errors int `json:"errors"`
}
type scanItem struct{path,root string}
func scan(roots []string,decoder string)Report{return scanWithProgress(roots,decoder,nil)}
// Only ignore confirmed AppleDouble sidecars, not ordinary hidden audio.
// A matching filename alone is insufficient to silently discard a file.
func appleDoubleSidecar(p string)bool{
 if !strings.HasPrefix(filepath.Base(p),"._"){return false}
 st,e:=os.Lstat(p);if e!=nil||!st.Mode().IsRegular(){return false}
 f,e:=os.Open(p);if e!=nil{return false};defer f.Close()
 opened,e:=f.Stat();if e!=nil||!os.SameFile(st,opened){return false}
 var header [26]byte
 if _,e=io.ReadFull(f,header[:]);e!=nil{return false}
 if binary.BigEndian.Uint32(header[:4])!=0x00051607{return false}
 version:=binary.BigEndian.Uint32(header[4:8])
 return version==0x00010000||version==0x00020000
}
func scanWithProgress(roots []string,decoder string,notify func(ScanProgress))Report{return scanMode(roots,decoder,notify,false)}
func scanMode(roots []string,decoder string,notify func(ScanProgress),shallow bool)Report{
 return scanCached(roots,decoder,notify,shallow,nil,1)
}
type scanOutcome struct{track Track;err error;hit bool}
func scanOne(item scanItem,decoder string,cache map[string]Track)scanOutcome{
 p,root:=item.path,item.root
 t,e:=inspect(p,root);if e!=nil{return scanOutcome{err:e}}
 hit:=false
 // Never trust timestamps or size alone. Read and hash every compressed
 // file, including its metadata. Reuse PCM only after identical full bytes.
 if old,ok:=cache[t.FileSHA];ok&&decoder!=""&&old.Rate==t.Rate&&old.Bits==t.Bits&&old.Channels==t.Channels&&old.Samples==t.Samples&&old.AudioSHA==t.AudioSHA{
  t.PCMSHA=old.PCMSHA;t.Integrity="verified";hit=true
 }else if decoder!=""{
  t.PCMSHA=decodeHash(t,decoder)
  if t.PCMSHA!=""{t.Integrity="verified"}else{t.Integrity="failed"}
 }
 st,e:=os.Lstat(p);if e!=nil||!st.Mode().IsRegular()||st.Size()!=t.Size||st.ModTime().UnixNano()!=t.Modified{t.Integrity="failed";t.PCMSHA="";hit=false}
 return scanOutcome{track:t,hit:hit}
}
func scanCached(roots []string,decoder string,notify func(ScanProgress),shallow bool,previous []Track,workers int)Report{
 if workers<1{workers=1};if workers>4{workers=4}
 cache:=map[string]Track{}
 for _,t:=range previous{
  if t.Integrity=="verified"&&len(t.FileSHA)==64&&len(t.AudioSHA)==64&&len(t.PCMSHA)==64{
   if _,e:=hex.DecodeString(t.PCMSHA);e==nil{cache[t.FileSHA]=t}
  }
 }
 if notify==nil{notify=func(ScanProgress){}}
 r:=Report{Groups:[]Group{},Errors:[]string{}};ts:=[]Track{};seen:=map[string]bool{}
 items:=[]scanItem{}
 notify(ScanProgress{Phase:"discover"})
 for _,s:=range roots{
  if operationContext.Err()!=nil{return r}
  root,e:=realDir(s);if e!=nil{r.Errors=append(r.Errors,s+": "+e.Error());continue}
  e=filepath.WalkDir(root,func(p string,d os.DirEntry,e error)error{
   if err:=operationContext.Err();err!=nil{return err}
   if e!=nil{r.Errors=append(r.Errors,p+": "+e.Error());return nil}
   if d.IsDir()&&p!=root&&(shallow||d.Name()==quarantineName){return filepath.SkipDir}
   if d.Type()&os.ModeSymlink!=0||d.IsDir()||!strings.EqualFold(filepath.Ext(p),".flac")||seen[p]{return nil}
   seen[p]=true
   if appleDoubleSidecar(p){r.IgnoredAppleDouble++;return nil}
   items=append(items,scanItem{p,root})
   notify(ScanProgress{Phase:"discover",Done:len(items),Current:p,Files:len(items),Errors:len(r.Errors)})
   return nil
  });if e!=nil{r.Errors=append(r.Errors,e.Error())}
 }
 r.Count=len(items)
 // A bounded batch avoids unbounded goroutines and limits disk contention.
 // The result order stays deterministic; only the main goroutine emits IPC.
 for start:=0;start<len(items);start+=workers{
  if operationContext.Err()!=nil{return r}
  end:=start+workers;if end>len(items){end=len(items)}
  notify(ScanProgress{Phase:"verify",Done:start,Total:r.Count,Current:items[start].path,Files:r.Count,Errors:len(r.Errors)})
  results:=make([]scanOutcome,end-start)
  var wg sync.WaitGroup
  for i:=start;i<end;i++{
   wg.Add(1);go func(i int){defer wg.Done();if operationContext.Err()==nil{results[i-start]=scanOne(items[i],decoder,cache)}}(i)
  }
  wg.Wait()
  if operationContext.Err()!=nil{return r}
  for i,v:=range results{
   if v.err!=nil{r.Errors=append(r.Errors,items[start+i].path+": "+v.err.Error());continue}
   if v.hit{r.CacheHits++}
   ts=append(ts,v.track)
  }
 }
 if operationContext.Err()!=nil{return r}
 notify(ScanProgress{Phase:"verify",Done:r.Count,Total:r.Count,Files:r.Count,Errors:len(r.Errors)})
 notify(ScanProgress{Phase:"grouping",Files:r.Count,Errors:len(r.Errors)})
 gs:=group(ts)
 if operationContext.Err()!=nil{return r}
 r.Groups=refineGroupsWithProgress(gs,decoder,func(p ScanProgress){p.Files=r.Count;p.Groups=len(gs);p.Errors=len(r.Errors);notify(p)})
 if operationContext.Err()!=nil{return r}
 notify(ScanProgress{Phase:"complete",Done:r.Count,Total:r.Count,Files:r.Count,Groups:len(r.Groups),Errors:len(r.Errors)})
 return r
}
// Bound UI updates, never hide phase transitions or completion.
func scanReporter(w io.Writer)func(ScanProgress){
 enc:=json.NewEncoder(w);var last time.Time;phase:=""
 return func(p ScanProgress){
  now:=time.Now()
  if p.Phase!=phase||p.Phase=="complete"||(p.Total>0&&p.Done==p.Total)||now.Sub(last)>=150*time.Millisecond{
   _=enc.Encode(p);last=now;phase=p.Phase
  }
 }
}
func safeName(s string)string{
 s=strings.Map(func(r rune)rune{if r=='/'||r=='\\'||r==':'||unicode.IsControl(r){return '-'};return r},s)
 s=strings.Trim(s," .");if s==""{s="Track"};for len(s)>180{rr:=[]rune(s);s=string(rr[:len(rr)-1])};return s
}
func copyOne(t Track,roots []string,dst,decoder string)error{
 real,e:=filepath.EvalSymlinks(t.Path);if e!=nil||real!=t.Path{return errors.New("source path changed or symlink")}
 allowed:=false;for _,r:=range roots{if within(r,real){allowed=true}}
 if !allowed{return errors.New("source outside selected roots")}
 before,e:=inspect(real,t.Root);if e!=nil||before.FileSHA!=t.FileSHA||before.AudioSHA!=t.AudioSHA{return errors.New("source differs from scanned file")}
 if verify(real,decoder)!="verified"{return errors.New("source not verified")}
 name:=strings.TrimSuffix(filepath.Base(real),filepath.Ext(real));a,b:=strings.Join(before.Tags["ARTIST"],", "),first(before,"TITLE");if a!=""&&b!=""{name=a+" - "+b};name=safeName(name)
 target:=filepath.Join(dst,name+".flac")
 // An existing exact file is already complete; never overwrite. Different versions get a deterministic suffix.
 if st,e:=os.Lstat(target);e==nil{if st.Mode().IsRegular(){if old,e:=inspect(target,dst);e==nil&&old.FileSHA==before.FileSHA{return nil}};target=filepath.Join(dst,name+" ["+before.AudioSHA[:12]+"].flac");if st,e:=os.Lstat(target);e==nil&&st.Mode().IsRegular(){if old,e:=inspect(target,dst);e==nil&&old.FileSHA==before.FileSHA{return nil}}}
 in,e:=os.Open(real);if e!=nil{return e};defer in.Close()
 tmp,e:=os.CreateTemp(dst,".flac-master-*");if e!=nil{return e};temp:=tmp.Name();defer os.Remove(temp)
 _,e=io.Copy(tmp,in);if e==nil{e=tmp.Sync()};ce:=tmp.Close();if e==nil{e=ce};if e!=nil{return e}
 after,e:=inspect(temp,dst);if e!=nil||after.FileSHA!=before.FileSHA||after.AudioSHA!=before.AudioSHA{return errors.New("copy checksum mismatch")}
 if verify(temp,decoder)!="verified"{return errors.New("copy integrity check failed")}
 if e=os.Link(temp,target);e!=nil{return fmt.Errorf("destination exists or does not support safe publish: %w",e)};return nil
}
func copyJob(j Job,decoder string)[]string{
 errs:=[]string{};dst,e:=realDir(j.Destination);if e!=nil{return []string{e.Error()}}
 roots:=[]string{};for _,s:=range j.Roots{r,e:=realDir(s);if e!=nil{return []string{e.Error()}};if within(r,dst)||within(dst,r)||directoryAncestor(r,dst)||directoryAncestor(dst,r){return []string{"source and destination overlap"}};roots=append(roots,r)}
 for _,t:=range j.Tracks{if e=copyOne(t,roots,dst,decoder);e!=nil{errs=append(errs,t.Path+": "+e.Error())}};return errs
}
func main(){
 if len(os.Args)!=2{fmt.Fprintln(os.Stderr,"scan | copy");os.Exit(2)}
 decoder:="";self,e:=os.Executable();if e==nil{p:=filepath.Join(filepath.Dir(self),"flac-verifier");if s,e:=os.Lstat(p);e==nil&&s.Mode().IsRegular()&&s.Mode().Perm()&0111!=0{decoder=p}}
 if os.Args[1]=="scan"||os.Args[1]=="scan-clean"{
  ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer stop();operationContext=ctx
 }
 var j Job;if e:=json.NewDecoder(io.LimitReader(os.Stdin,256<<20)).Decode(&j);e!=nil{fmt.Fprintln(os.Stderr,e);os.Exit(2)}
 enc:=json.NewEncoder(os.Stdout);switch os.Args[1]{case "scan":e=enc.Encode(scanCached(j.Roots,decoder,scanReporter(os.Stderr),false,j.Tracks,j.Workers));case "scan-clean":e=enc.Encode(scanCached(j.Roots,decoder,scanReporter(os.Stderr),true,j.Tracks,j.Workers));case "clean-stage":e=enc.Encode(stageCleanup(j,decoder,scanReporter(os.Stderr)));case "clean-check":e=enc.Encode(checkCleanup(j,decoder,false));case "clean-permanent":e=enc.Encode(checkCleanup(j,decoder,true));case "clean-undo":e=enc.Encode(undoCleanup(j));case "clean-restore-trash":e=enc.Encode(recoverTrash(j));case "copy":e=enc.Encode(copyJob(j,decoder));case "spectrum":e=enc.Encode(analyzeSpectra(j,decoder));case "artwork":e=enc.Encode(readArtwork(j));default:e=errors.New("unknown action")}
 if operationContext.Err()!=nil{os.Exit(130)}
 if e!=nil{fmt.Fprintln(os.Stderr,e);os.Exit(1)}
}
