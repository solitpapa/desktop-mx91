package main
import("testing";"os";"path/filepath";"encoding/json";"reflect")
func TestScanCacheFullHashAndParallel(t *testing.T){
 root:=t.TempDir();a:=fixture(t,root,"a",2,0,"Song");fixture(t,root,"b",2,8,"Song")
 dec:=decoder(t);r:=scan([]string{root},dec);if len(r.Groups)!=1{t.Fatal(r)}
 prev:=r.Groups[0].Tracks
 hit:=scanCached([]string{root},"/nonexistent-decoder",nil,false,prev,4)
 if hit.CacheHits!=2||!reflect.DeepEqual(hit.Groups,r.Groups){t.Fatal("cache mismatch",hit)}
 parallel:=scanCached([]string{root},dec,nil,false,nil,4)
 if !reflect.DeepEqual(parallel,r){t.Fatal("parallel mismatch",parallel)}
 // Same length and restored mtime do not authorize reuse of altered bytes.
 st,e:=os.Stat(a);if e!=nil{t.Fatal(e)}
 data,e:=os.ReadFile(a);if e!=nil{t.Fatal(e)};data[len(data)-1]^=1
 if e=os.WriteFile(a,data,0600);e!=nil{t.Fatal(e)}
 if e=os.Chtimes(a,st.ModTime(),st.ModTime());e!=nil{t.Fatal(e)}
 changed:=scanCached([]string{root},dec,nil,false,prev,2)
 if changed.CacheHits!=1{t.Fatal("altered file reused",changed)}
}
func TestQuarantineOriginalNameAndTrash(t *testing.T){
 root:=t.TempDir();trash,e:=filepath.EvalSymlinks(t.TempDir());if e!=nil{t.Fatal(e)}
 fixture(t,root,"A – Song (Original Mix)",2,0,"Song");fixture(t,root,"B – Song (Original Mix)",2,8,"Song")
 g:=scan([]string{root},decoder(t)).Groups[0];a,b:=g.Tracks[0],g.Tracks[1]
 j:=Job{Roots:[]string{root},Cleanup:[]CleanupPlan{{Keep:[]Track{a},Remove:[]Track{b}}}}
 x:=stageCleanup(j,decoder(t),nil);if x.Done!=1||len(x.Errors)!=0{t.Fatal(x)}
 m,e:=loadManifest(a.Root,x.Batch);if e!=nil||m.Version!=2||m.Entries[0].Stored!=filepath.Base(b.Path){t.Fatal(m,e)}
 bad:=m;bad.Entries=append([]CleanupEntry{},m.Entries...);bad.Entries[0].Stored="../escape.flac";raw,_:=json.Marshal(bad)
 if _,e=parseCleanupReport(a.Root,raw);e==nil{t.Fatal("unsafe manifest accepted")}
 source:=filepath.Join(trash,filepath.Base(x.Batch));if e=os.Rename(x.Batch,source);e!=nil{t.Fatal(e)}
 j.Destination=source
 if v:=recoverTrash(j);v.Done!=1||len(v.Errors)!=0{t.Fatal(v)}
 restored,e:=inspect(b.Path,b.Root);if e!=nil||restored.FileSHA!=b.FileSHA{t.Fatal("restore changed file",e)}
}
