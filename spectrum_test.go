package main
import("testing";"math";"math/cmplx";"bytes";"image/png";"os";"crypto/sha256")
func TestSpectrumFFT(t *testing.T){
 a:=make([]complex128,fftN);for i:=range a{a[i]=complex(math.Sin(2*math.Pi*128*float64(i)/fftN),0)};fft(a)
 if math.Abs(cmplx.Abs(a[128])-fftN/2)>1e-6||cmplx.Abs(a[127])>1e-6{t.Fatal("FFT frequency or amplitude incorrect")}
 if pcmValue([]byte{0,128},16)!=-1||pcmValue([]byte{0,0,128},24)!=-1{t.Fatal("PCM sign extension")}
}
func TestSpectrogramReadOnly(t *testing.T){
 root:=t.TempDir();p:=fixture(t,root,"spec",2,5,"Spectrum")
 before,_:=os.ReadFile(p);r:=scan([]string{root},decoder(t));tr:=r.Groups[0].Tracks[0]
 if tr.Integrity!="verified"{t.Fatal(tr)}
 result:=analyzeSpectra(Job{Roots:[]string{root},Tracks:[]Track{tr,tr}},decoder(t))
 if result.Error!=""||len(result.Plots)!=2||result.Hz!=4000||result.Seconds!=2{t.Fatal(result.Error,result.Hz,result.Seconds)}
 im,e:=png.Decode(bytes.NewReader(result.Plots[0].PNG));if e!=nil||im.Bounds().Dx()!=plotW||im.Bounds().Dy()!=plotH{t.Fatal(e)}
 if !bytes.Equal(result.Plots[0].PNG,result.Plots[1].PNG){t.Fatal("identical audio plots differ")}
 // Fixture tone is ~89 Hz; its row must be brighter than the distant high band.
 toneHz:=float64(8000)
 toneHz=0.07*toneHz/(2*math.Pi)
 y:=plotH-1-int(toneHz/4000*float64(plotH-1))
 r1,g1,b1,_:=im.At(plotW/2,y).RGBA();r2,g2,b2,_:=im.At(plotW/2,20).RGBA()
 if r1+g1+b1<=r2+g2+b2{t.Fatal("tone missing")}
 after,_:=os.ReadFile(p);if sha256.Sum256(before)!=sha256.Sum256(after){t.Fatal("source changed")}
}
