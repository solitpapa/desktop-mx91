package main
import("testing";"path/filepath";"os";"bytes";"encoding/json";"io")
func TestScanProgressStages(t *testing.T){
 root:=t.TempDir();fixture(t,root,"a",2,0,"Song");fixture(t,root,"b",2,8,"Song")
 if e:=os.WriteFile(filepath.Join(root,"bad.flac"),[]byte("bad"),0600);e!=nil{t.Fatal(e)}
 var events []ScanProgress
 r:=scanWithProgress([]string{root,root},decoder(t),func(p ScanProgress){events=append(events,p)})
 if r.Count!=3||len(r.Errors)!=1||len(r.Groups)!=1{t.Fatal(r)}
 if events[0].Phase!="discover"||events[len(events)-1]!=(ScanProgress{Phase:"complete",Done:3,Total:3,Files:3,Groups:1,Errors:1}){t.Fatal(events)}
 last:=map[string]int{};phases:=map[string]bool{}
 for _,p:=range events{
  if p.Done<last[p.Phase]||(p.Total>0&&p.Done>p.Total){t.Fatal(events)}
  last[p.Phase]=p.Done;phases[p.Phase]=true
 }
 if last["discover"]!=3||last["verify"]!=3||last["compare"]!=1||!phases["grouping"]{t.Fatal(events)}
}
func TestScanProgressEmpty(t *testing.T){
 var events []ScanProgress
 r:=scanWithProgress([]string{t.TempDir()},decoder(t),func(p ScanProgress){events=append(events,p)})
 if r.Count!=0||len(r.Groups)!=0||events[len(events)-1].Phase!="complete"{t.Fatal(r,events)}
}
func TestScanReporterJSON(t *testing.T){
 var buf bytes.Buffer;emit:=scanReporter(&buf)
 emit(ScanProgress{Phase:"discover"})
 emit(ScanProgress{Phase:"verify",Total:2,Current:"a\nb.flac"})
 emit(ScanProgress{Phase:"verify",Done:2,Total:2})
 emit(ScanProgress{Phase:"compare",Total:1})
 emit(ScanProgress{Phase:"complete",Done:2,Total:2})
 d:=json.NewDecoder(&buf);var events []ScanProgress
 for{var p ScanProgress;e:=d.Decode(&p);if e==io.EOF{break};if e!=nil{t.Fatal(e)};events=append(events,p)}
 if len(events)!=5||events[1].Current!="a\nb.flac"||events[4].Phase!="complete"{t.Fatal(events)}
}
