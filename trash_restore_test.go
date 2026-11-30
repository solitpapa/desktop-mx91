package main
import("testing";"os";"path/filepath";"bytes";"strings")
func TestRestoreFromTrashR9(t *testing.T){
 root:=t.TempDir();trash,e:=filepath.EvalSymlinks(t.TempDir());if e!=nil{t.Fatal(e)}
 fixture(t,root,"a",2,0,"Song");fixture(t,root,"b",2,8,"Song")
 g:=scan([]string{root},decoder(t)).Groups[0];a,b:=g.Tracks[0],g.Tracks[1]
 before,_:=os.ReadFile(b.Path)
 j:=Job{Roots:[]string{root},Cleanup:[]CleanupPlan{{Keep:[]Track{a},Remove:[]Track{b}}}}
 x:=stageCleanupVersion(j,decoder(t),nil,1);if len(x.Errors)!=0||x.Done!=1{t.Fatal(x)}
 // Simulates macOS moving the R9 directory to Trash, including renaming.
 source:=filepath.Join(trash,filepath.Base(x.Batch)+" renamed")
 if e:=os.Rename(x.Batch,source);e!=nil{t.Fatal(e)}
 j.Destination=source
 if v:=undoCleanup(j);v.Done!=0||len(v.Errors)==0{t.Fatal(v)}
 if e:=os.WriteFile(b.Path,[]byte("existing"),0600);e!=nil{t.Fatal(e)}
 if v:=recoverTrash(j);v.Done!=0||len(v.Errors)==0||!strings.Contains(v.Errors[0],"ścieżka zajęta"){t.Fatal(v)}
 if v,e:=os.ReadFile(b.Path);e!=nil||string(v)!="existing"{t.Fatal(e)}
 if e:=os.Remove(b.Path);e!=nil{t.Fatal(e)}
 if v:=recoverTrash(j);v.Done!=1||len(v.Errors)!=0{t.Fatal(v)}
 after,_:=os.ReadFile(b.Path);if !bytes.Equal(before,after){t.Fatal("restore changed bytes")}
 if v:=recoverTrash(j);v.Done!=0||len(v.Errors)==0{t.Fatal(v)}
}
func TestRestoreTrashRejectChangedManifest(t *testing.T){
 root:=t.TempDir();trash,e:=filepath.EvalSymlinks(t.TempDir());if e!=nil{t.Fatal(e)}
 fixture(t,root,"a",2,0,"Song");fixture(t,root,"b",2,8,"Song")
 g:=scan([]string{root},decoder(t)).Groups[0]
 j:=Job{Roots:[]string{root},Cleanup:[]CleanupPlan{{Keep:[]Track{g.Tracks[0]},Remove:[]Track{g.Tracks[1]}}}}
 x:=stageCleanup(j,decoder(t),nil);if len(x.Errors)!=0{t.Fatal(x)}
 source:=filepath.Join(trash,filepath.Base(x.Batch));if e:=os.Rename(x.Batch,source);e!=nil{t.Fatal(e)}
 f,e:=os.OpenFile(filepath.Join(source,"manifest.json"),os.O_WRONLY|os.O_APPEND,0600);if e!=nil{t.Fatal(e)};f.WriteString(" ");f.Close()
 j.Destination=source
 if v:=recoverTrash(j);v.Done!=0||len(v.Errors)==0||!strings.Contains(v.Errors[0],"Brak zgodnego raportu"){t.Fatal(v)}
}
