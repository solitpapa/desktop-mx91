package main
import (
 "context"
 "encoding/binary"
 "bytes"
 "errors"
 "fmt"
 "crypto/sha256"
 "image"
 "image/color"
 "image/png"
 "io"
 "math"
 "math/cmplx"
 "os"
 "os/exec"
 "path/filepath"
 "time"
)
const fftN=4096
const plotW=1000
const plotH=400
type Spectrum struct {
 Path string `json:"path"`
 PNG []byte `json:"png"`
 Seconds float64 `json:"seconds"`
 Rate int `json:"rate"`
}
type Spectra struct {
 Plots []Spectrum `json:"plots"`
 Seconds float64 `json:"seconds"`
 Hz float64 `json:"hz"`
 Error string `json:"error"`
}
func fft(a []complex128){
 n:=len(a);j:=0
 for i:=1;i<n;i++{bit:=n>>1;for ;j&bit!=0;bit>>=1{j^=bit};j^=bit;if i<j{a[i],a[j]=a[j],a[i]}}
 for size:=2;size<=n;size*=2{
  w0:=cmplx.Rect(1,-2*math.Pi/float64(size))
  for i:=0;i<n;i+=size{w:=complex(1,0);for k:=0;k<size/2;k++{u,v:=a[i+k],a[i+k+size/2]*w;a[i+k]=u+v;a[i+k+size/2]=u-v;w*=w0}}
 }
}
func pcmValue(b []byte,bits int)float64{
 var u uint32;for i,v:=range b{u|=uint32(v)<<uint(8*i)}
 shift:=uint(32-8*len(b));s:=int32(u<<shift)>>shift
 return float64(s)/math.Ldexp(1,bits-1)
}
func palette(db float64) color.RGBA {
 stops:=[]color.RGBA{{0,0,0,255},{30,5,75,255},{25,35,155,255},{135,30,155,255},{230,55,50,255},{255,170,25,255},{255,255,190,255}}
 p:=math.Max(0,math.Min(1,(db+100)/100))*float64(len(stops)-1);i:=int(p)
 if i==len(stops)-1{return stops[i]}
 f:=p-float64(i);a,b:=stops[i],stops[i+1]
 mix:=func(x,y uint8)uint8{return uint8(float64(x)*(1-f)+float64(y)*f)}
 return color.RGBA{mix(a.R,b.R),mix(a.G,b.G),mix(a.B,b.B),255}
}
func spectrum(t Track,decoder string,seconds,hz float64)(Spectrum,error){
 p:=Spectrum{Path:t.Path,Seconds:t.Seconds,Rate:t.Rate}
 if decoder==""||t.Integrity!="verified"||t.PCMSHA==""{return p,errors.New("source not verified")}
 if t.Seconds<=0||t.Seconds>7200||t.Rate>384000||t.Channels>8||t.Bits<4||t.Bits>32{return p,errors.New("unsupported analysis size or parameters")}
 real,e:=filepath.EvalSymlinks(t.Path);if e!=nil||real!=t.Path{return p,errors.New("source path changed")}
 old,e:=inspect(real,t.Root);if e!=nil||old.FileSHA!=t.FileSHA{return p,errors.New("source changed; rescan")}
 f,e:=os.Open(real);if e!=nil{return p,e};defer f.Close()
 ctx,cancel:=context.WithTimeout(context.Background(),4*time.Minute);defer cancel()
 diag:=&diagnostics{}
 cmd:=exec.CommandContext(ctx,decoder,"--decode","--stdout","--force-raw-format","--endian=little","--sign=signed","--silent","--","-")
 cmd.Env=[]string{"PATH=/usr/bin:/bin","LC_ALL=C","LANG=C"};cmd.Stdin=f;cmd.Stderr=diag
 pipe,e:=cmd.StdoutPipe();if e!=nil{return p,e};if e=cmd.Start();e!=nil{return p,e}
 waited:=false;defer func(){if !waited{cancel();_=cmd.Wait()}}()
 hash:=sha256.New();reader:=io.TeeReader(pipe,hash)
 bps:=(t.Bits+7)/8;frame:=bps*t.Channels;hop:=fftN/2
 buf:=make([]byte,hop*frame)
 samples:=make([][]float64,t.Channels);for ch:=range samples{samples[ch]=make([]float64,fftN)}
 window:=make([]float64,fftN);sum:=0.0;for i:=range window{window[i]=0.5-0.5*math.Cos(2*math.Pi*float64(i)/float64(fftN-1));sum+=window[i]}
 a:=make([]complex128,fftN)
 power:=make([]float64,plotW*plotH)
 rows:=make([]int,fftN/2+1);for k:=range rows{rows[k]=int(float64(k)*float64(t.Rate)/fftN/hz*float64(plotH-1))}
 var readFrames uint64
 // Begin with half-window zero padding; fixed overlap and maximum pooling.
 analyze:=func(center uint64){
  x:=int(float64(center)/float64(t.Rate)/seconds*float64(plotW));if x>=plotW{x=plotW-1};if x<0{return}
  for ch:=range samples{
   for i,v:=range samples[ch]{a[i]=complex(v*window[i],0)};fft(a)
   for k,y:=range rows{if y<0||y>=plotH{continue};v:=cmplx.Abs(a[k])/sum;if k!=0&&k!=fftN/2{v*=2};idx:=x*plotH+y;if v>power[idx]{power[idx]=v}}
  }
 }
 for readFrames<t.Samples{
  if ctx.Err()!=nil{return p,ctx.Err()}
  count:=uint64(hop);if t.Samples-readFrames<count{count=t.Samples-readFrames}
  chunk:=buf[:int(count)*frame];if _,e=io.ReadFull(reader,chunk);e!=nil{return p,e}
  for ch:=range samples{
   copy(samples[ch][:hop],samples[ch][hop:]);clear(samples[ch][hop:])
   for i:=0;i<int(count);i++{off:=i*frame+ch*bps;samples[ch][hop+i]=pcmValue(chunk[off:off+bps],t.Bits)}
  }
  analyze(readFrames);readFrames+=count
 }
 // Check decoder's end-of-stream, then validate decoded PCM against scan.
 extra:=make([]byte,1);n,e:=reader.Read(extra);if n!=0||e!=io.EOF{return p,errors.New("unexpected PCM length")}
 e=cmd.Wait();waited=true;if e!=nil||!diag.ok(){return p,errors.New("FLAC decoder failed")}
 if fmt.Sprintf("%x",hash.Sum(nil))!=t.PCMSHA{return p,errors.New("PCM changed; rescan")}
 // Render unrepresented time/frequency as distinct charcoal; short files
 // are filled between measured windows using nearest preceding time bin.
 img:=image.NewRGBA(image.Rect(0,0,plotW,plotH))
 maxX:=int(math.Ceil(t.Seconds/seconds*plotW));if maxX>plotW{maxX=plotW}
 maxY:=int(float64(t.Rate)/2/hz*float64(plotH-1))
 last:=0
 for x:=0;x<plotW;x++{
  // hop spacing can exceed a pixel on very short clips.
  if x<maxX{has:=false;for y:=0;y<=maxY;y++{if power[x*plotH+y]>0{has=true;break}};if has{last=x}}
  for y:=0;y<plotH;y++{c:=color.RGBA{22,22,25,255};if x<maxX&&y<=maxY{
    v:=power[x*plotH+y];if v==0&&float64(hop)/float64(t.Rate)/seconds*plotW>1{v=power[last*plotH+y]}
    c=palette(20*math.Log10(math.Max(v,1e-5)))
   };img.SetRGBA(x,plotH-1-y,c)}
 }
 var out bytes.Buffer;if e=png.Encode(&out,img);e!=nil{return p,e};p.PNG=out.Bytes();return p,nil
}
func analyzeSpectra(j Job,decoder string)Spectra{
 r:=Spectra{Plots:[]Spectrum{}}
 if len(j.Tracks)<1||len(j.Tracks)>2{r.Error="choose one or two tracks";return r}
 roots:=[]string{};for _,p:=range j.Roots{root,e:=realDir(p);if e!=nil{r.Error=e.Error();return r};roots=append(roots,root)}
 // Reinspect headers instead of trusting arbitrary numeric values from UI.
 for i,t:=range j.Tracks{
  allowed:=false;for _,root:=range roots{if within(root,t.Path){allowed=true}}
  if !allowed{r.Error="source outside selected folders";return r}
  v,e:=inspect(t.Path,t.Root);if e!=nil||v.FileSHA!=t.FileSHA{r.Error="source changed; rescan";return r}
  v.PCMSHA=t.PCMSHA;v.Integrity=t.Integrity;j.Tracks[i]=v
  r.Seconds=math.Max(r.Seconds,v.Seconds);r.Hz=math.Max(r.Hz,float64(v.Rate)/2)
 }
 for _,t:=range j.Tracks{p,e:=spectrum(t,decoder,r.Seconds,r.Hz);if e!=nil{r.Error=e.Error();return r};r.Plots=append(r.Plots,p)}
 return r
}
