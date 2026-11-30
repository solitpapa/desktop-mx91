package main
import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "io"
 "os"
 "os/exec"
 "math/bits"
 "fmt"
 "time"
 "sort"
 "strings"
)
type pcmStream struct {
 cmd *exec.Cmd
 cancel context.CancelFunc
 file *os.File
 reader io.ReadCloser
 diag *diagnostics
 done bool
}
func openPCM(t Track,decoder string)(*pcmStream,error){
 f,e:=os.Open(t.Path);if e!=nil{return nil,e}
 ctx,cancel:=context.WithTimeout(operationContext,3*time.Minute)
 d:=&diagnostics{}
 cmd:=exec.CommandContext(ctx,decoder,"--decode","--stdout","--force-raw-format","--endian=little","--sign=signed","--silent","--","-")
 cmd.Env=[]string{"PATH=/usr/bin:/bin","LC_ALL=C","LANG=C"};cmd.Stdin=f;cmd.Stderr=d
 r,e:=cmd.StdoutPipe();if e==nil{e=cmd.Start()};if e!=nil{cancel();f.Close();return nil,e}
 return &pcmStream{cmd:cmd,cancel:cancel,file:f,reader:r,diag:d},nil
}
func(p *pcmStream)close(){p.cancel();if !p.done{_=p.cmd.Wait();p.done=true};_=p.file.Close()}
func(p *pcmStream)finish()bool{
 var extra [1]byte;n,e:=io.ReadFull(p.reader,extra[:]);if n!=0||e!=io.EOF{return false}
 e=p.cmd.Wait();p.done=true;return e==nil&&p.diag.ok()
}
func alignedSample(b []byte,depth int)int64{
 var u uint32;for i,v:=range b{u|=uint32(v)<<uint(8*i)}
 return int64(int32(u<<uint(32-depth)))
}
func supportedDepth(b int)bool{return b==16||b==24||b==32}
type depthComparison struct{ equivalent bool; highEffective int; lowEffective int }
// Full-track comparison, not a fingerprint or proof of genuine Hi-Res.
// Tolerate at most four low-resolution LSBs peak and 1.5 LSBs RMS.
func compareDepth(a,b Track,decoder string)depthComparison{
 result:=depthComparison{}
 if decoder==""||a.Integrity!="verified"||b.Integrity!="verified"||a.PCMSHA==""||b.PCMSHA==""||
 a.Rate!=b.Rate||a.Channels!=b.Channels||a.Samples!=b.Samples||a.Bits==b.Bits||!supportedDepth(a.Bits)||!supportedDepth(b.Bits){return result}
 if a.Bits>b.Bits{a,b=b,a}
 p,e:=openPCM(a,decoder);if e!=nil{return result};defer p.close()
 q,e:=openPCM(b,decoder);if e!=nil{return result};defer q.close()
 na,nb:=(a.Bits+7)/8,(b.Bits+7)/8
 ha,hb:=sha256.New(),sha256.New()
 left,right:=make([]byte,8192*na),make([]byte,8192*nb)
 remain:=a.Samples*uint64(a.Channels);count:=remain
 unit:=int64(1)<<uint(32-a.Bits)
 var deltaSum,signalSum float64
 var usedA,usedB uint32
 for remain>0{
  n:=remain;if n>8192{n=8192}
  aa,bb:=left[:int(n)*na],right[:int(n)*nb]
  if _,e=io.ReadFull(p.reader,aa);e!=nil{return result};if _,e=io.ReadFull(q.reader,bb);e!=nil{return result}
  ha.Write(aa);hb.Write(bb)
  for i:=0;i<int(n);i++{
   x,y:=alignedSample(aa[i*na:(i+1)*na],a.Bits),alignedSample(bb[i*nb:(i+1)*nb],b.Bits)
   d:=x-y;if d<0{d=-d};if d>4*unit{return result}
   z:=float64(d)/float64(unit);deltaSum+=z*z
   v:=float64(x)/2147483648;signalSum+=v*v
   usedA|=uint32(x);usedB|=uint32(y)
  }
  remain-=n
 }
 if !p.finish()||!q.finish()||hex.EncodeToString(ha.Sum(nil))!=a.PCMSHA||hex.EncodeToString(hb.Sum(nil))!=b.PCMSHA{return result}
 if count==0||signalSum/float64(count)<1e-8||deltaSum/float64(count)>2.25{return result}
 result.equivalent=true
 result.lowEffective=32-bits.TrailingZeros32(usedA)
 result.highEffective=32-bits.TrailingZeros32(usedB)
 return result
}
func sameIdentity(a,b Track)bool{
 if k:=key(a);k!=""&&k==key(b){return true}
 k,l:=strings.TrimSpace(first(a,"ISRC")),strings.TrimSpace(first(b,"ISRC"))
 return k!=""&&strings.EqualFold(k,l)&&norm(first(a,"TITLE"))!=""&&norm(first(a,"TITLE"))==norm(first(b,"TITLE"))
}
// Strong, conservative evidence: the shorter PCM is an exact prefix or suffix
// of the longer PCM, at identical format and matching tags. No approximate
// alignment and no assertion that a longer edit is always the original.
func exactEdge(short,long Track,decoder string)bool{
 if decoder==""||short.Integrity!="verified"||long.Integrity!="verified"||short.PCMSHA==""||long.PCMSHA==""||
 short.Rate!=long.Rate||short.Channels!=long.Channels||short.Bits!=long.Bits||
 short.Samples>=long.Samples||short.Seconds<30||long.Seconds-short.Seconds<10||
 long.Seconds>short.Seconds*5{return false}
 p,e:=openPCM(long,decoder);if e!=nil{return false};defer p.close()
 frame:=int64(long.Channels)*int64((long.Bits+7)/8)
 size:=int64(long.Samples)*frame;part:=int64(short.Samples)*frame
 full,first,last:=sha256.New(),sha256.New(),sha256.New()
 buf:=make([]byte,128<<10)
 var pos int64
 for pos<size{
  n:=int64(len(buf));if size-pos<n{n=size-pos};chunk:=buf[:int(n)]
  if _,e=io.ReadFull(p.reader,chunk);e!=nil{return false};full.Write(chunk)
  if pos<part{end:=part-pos;if end>n{end=n};first.Write(chunk[:int(end)])}
  if pos+n>size-part{start:=size-part-pos;if start<0{start=0};last.Write(chunk[int(start):])}
  pos+=n
 }
 if !p.finish()||hex.EncodeToString(full.Sum(nil))!=long.PCMSHA{return false}
 return hex.EncodeToString(first.Sum(nil))==short.PCMSHA||hex.EncodeToString(last.Sum(nil))==short.PCMSHA
}
func refineGroups(gs []Group,decoder string)[]Group{return refineGroupsWithProgress(gs,decoder,nil)}
func refineGroupsWithProgress(gs []Group,decoder string,notify func(ScanProgress))[]Group{
 if notify==nil{notify=func(ScanProgress){}}
 for i:=range gs{
  if operationContext.Err()!=nil{return gs}
  g:=&gs[i]
  current:="";if len(g.Tracks)>0{current=g.Tracks[0].Path}
  notify(ScanProgress{Phase:"compare",Done:i,Total:len(gs),Current:current})
  if g.Kind!="review"||len(g.Tracks)<2||len(g.Tracks)>8{continue}
  valid:=[]Track{};for _,t:=range g.Tracks{if t.Integrity=="verified"&&t.PCMSHA!=""{valid=append(valid,t)}}
  // Never silently resolve a group containing unverified files.
  if len(valid)!=len(g.Tracks)||len(valid)<2{continue}
  sort.SliceStable(valid,func(i,j int)bool{
   a,b:=valid[i],valid[j]
   if a.Bits!=b.Bits{return a.Bits>b.Bits}
   if a.Rate!=b.Rate{return a.Rate>b.Rate}
   if rank(a)!=rank(b){return rank(a)>rank(b)}
   return a.Path<b.Path
  })
  best:=valid[0];matched:=true;upgrades:=0;padded:=false
  for _,t:=range valid[1:]{
   if exact(best)==exact(t){continue}
   if !sameIdentity(best,t)||best.Bits<=t.Bits||best.Rate!=t.Rate||best.Samples!=t.Samples||best.Channels!=t.Channels{matched=false;break}
   c:=compareDepth(t,best,decoder)
   if !c.equivalent{matched=false;break}
   if c.highEffective<=t.Bits{padded=true;matched=false;break}
   upgrades++
  }
  if matched&&upgrades>0{
   g.Kind="quality";g.Recommended=best.Path
   g.Reason=fmt.Sprintf("Zgodne próbki PCM w całym nagraniu (tolerancja kwantyzacji), %d bit z niezerowymi niższymi bitami. Nie dowodzi źródła Hi-Res. Bitrate audio: %.0f kb/s.",best.Bits,best.Bitrate)
   continue
  }
  if padded{
   g.Reason="Próbki zgodne, ale wyższa głębia zawiera wyłącznie zerowe dodatkowe bity; brak dowodu poprawy jakości. Porównaj widma lub wybierz ręcznie."
   continue
  }
  // Existing list is sorted by duration. Prefer a confirmed containing file
  // only when every other candidate matches its exact PCM or exact edge.
  longest:=g.Tracks[0];matched=true;edges:=0
  for _,t:=range g.Tracks[1:]{
   if exact(longest)==exact(t){continue}
   if !sameIdentity(t,longest)||!exactEdge(t,longest,decoder){matched=false;break}
   edges++
  }
  if matched&&edges>0{
   g.Kind="full";g.Recommended=longest.Path
   g.Reason="Dłuższy plik zawiera dokładnie zgodny początek lub koniec krótszego nagrania. Wybrano dłuższą wersję o tym samym formacie PCM; sprawdź, jeśli chcesz zachować krótszy edit."
   continue
  }
  if len(valid)==2&&sameIdentity(valid[0],valid[1]){
   a,b:=valid[0],valid[1]
   if a.Seconds-b.Seconds<0.25&&b.Seconds-a.Seconds<0.25&&a.Bits>b.Bits&&a.Rate>=b.Rate{
    g.Reason=fmt.Sprintf("Kandydat %d bit / %d Hz / %.0f kb/s; zgodny tytuł i zbliżony czas, lecz brak potwierdzenia zgodności PCM. Wybierz po porównaniu widm.",a.Bits,a.Rate,a.Bitrate)
   }
  }
 }
 notify(ScanProgress{Phase:"compare",Done:len(gs),Total:len(gs)})
 return gs
}
