package main
import("testing";"os";"path/filepath";"bytes")
func TestCleanupQuarantineUndo(t *testing.T){
 root:=t.TempDir();a:=fixture(t,root,"a",2,0,"Song");b:=fixture(t,root,"b",2,8,"Song")
 r:=scan([]string{root},decoder(t));g:=r.Groups[0]
 var keep,remove Track;for _,v:=range g.Tracks{if v.Path==a{keep=v}else{remove=v}}
 original,_:=os.ReadFile(b)
 j:=Job{Roots:[]string{root},Cleanup:[]CleanupPlan{{Keep:[]Track{keep},Remove:[]Track{remove}}}}
 v:=stageCleanup(j,decoder(t),nil)
 if len(v.Errors)!=0||v.Done!=1{t.Fatal(v)}
 if _,e:=os.Stat(b);!os.IsNotExist(e){t.Fatal("not moved")}
 if v,e:=os.ReadFile(filepath.Join(v.Batch,filepath.Base(b)));e!=nil||!bytes.Equal(v,original){t.Fatal("original filename or bytes lost",e)}
 if _,e:=os.Stat(a);e!=nil{t.Fatal("keeper lost")}
 r=scan([]string{root},decoder(t));if r.Count!=1{t.Fatal("quarantine scanned")}
 j.Batch=v.Batch
 if x:=checkCleanup(j,decoder(t),false);len(x.Errors)!=0||x.Done!=1{t.Fatal(x)}
 if e:=os.WriteFile(b,[]byte("occupied"),0600);e!=nil{t.Fatal(e)}
 if x:=undoCleanup(j);len(x.Errors)!=1||x.Done!=0{t.Fatal(x)}
 if e:=os.Remove(b);e!=nil{t.Fatal(e)}
 if x:=undoCleanup(j);len(x.Errors)!=0||x.Done!=1{t.Fatal(x)}
 after,_:=os.ReadFile(b);if !bytes.Equal(original,after){t.Fatal("restored bytes changed")}
}
func TestCleanupRejectUnsafe(t *testing.T){
 root:=t.TempDir();fixture(t,root,"a",2,5,"Song");fixture(t,root,"b",3,5,"Song")
 g:=scan([]string{root},decoder(t)).Groups[0];a,b:=g.Tracks[0],g.Tracks[1]
 for _,p:=range []CleanupPlan{{Remove:[]Track{a}},{Keep:[]Track{a},Remove:[]Track{a}},{Keep:[]Track{a},Remove:[]Track{b}}}{
  if x:=stageCleanup(Job{Roots:[]string{root},Cleanup:[]CleanupPlan{p}},decoder(t),nil);len(x.Errors)==0||x.Done!=0{t.Fatal(x)}
 }
 j:=Job{Roots:[]string{root},Cleanup:[]CleanupPlan{{Keep:[]Track{a},Remove:[]Track{b},Manual:true}}}
 if e:=os.WriteFile(a.Path,[]byte("changed"),0600);e!=nil{t.Fatal(e)}
 if x:=stageCleanup(j,decoder(t),nil);len(x.Errors)==0||x.Done!=0{t.Fatal(x)}
 if _,e:=os.Stat(b.Path);e!=nil{t.Fatal(e)}
}
func TestCleanupPermanent(t *testing.T){
 root:=t.TempDir();fixture(t,root,"a",2,5,"Song");fixture(t,root,"b",2,5,"Song")
 g:=scan([]string{root},decoder(t)).Groups[0];a,b:=g.Tracks[0],g.Tracks[1]
 j:=Job{Roots:[]string{root},Cleanup:[]CleanupPlan{{Keep:[]Track{a},Remove:[]Track{b}}}}
 x:=stageCleanup(j,decoder(t),nil);if len(x.Errors)!=0{t.Fatal(x)};j.Batch=x.Batch
 if x=checkCleanup(j,decoder(t),true);len(x.Errors)!=0||x.Done!=1{t.Fatal(x)}
 if _,e:=os.Stat(a.Path);e!=nil{t.Fatal(e)}
 if _,e:=os.Stat(filepath.Join(j.Batch,"manifest.json"));e!=nil{t.Fatal(e)}
}
func TestCleanupShallow(t *testing.T){
 root:=t.TempDir();fixture(t,root,"a",1,5,"Song")
 sub:=filepath.Join(root,"sub");if e:=os.Mkdir(sub,0700);e!=nil{t.Fatal(e)};fixture(t,sub,"b",1,5,"Song")
 if r:=scanMode([]string{root},decoder(t),nil,true);r.Count!=1{t.Fatal(r)}
 if r:=scan([]string{root},decoder(t));r.Count!=2{t.Fatal(r)}
}

func TestCleanupUnexpectedFileBlocksFinalization(t *testing.T){
 root:=t.TempDir();fixture(t,root,"a",2,0,"Song");fixture(t,root,"b",2,8,"Song")
 g:=scan([]string{root},decoder(t)).Groups[0]
 j:=Job{Roots:[]string{root},Cleanup:[]CleanupPlan{{Keep:[]Track{g.Tracks[0]},Remove:[]Track{g.Tracks[1]}}}}
 x:=stageCleanup(j,decoder(t),nil);if len(x.Errors)!=0{t.Fatal(x)};j.Batch=x.Batch
 p:=filepath.Join(x.Batch,"unrelated.txt");if e:=os.WriteFile(p,[]byte("preserve"),0600);e!=nil{t.Fatal(e)}
 if r:=checkCleanup(j,decoder(t),true);len(r.Errors)==0||r.Done!=0{t.Fatal(r)}
 if b,e:=os.ReadFile(p);e!=nil||string(b)!="preserve"{t.Fatal(e)}
 if r:=undoCleanup(j);len(r.Errors)!=0||r.Done!=1{t.Fatal(r)}
}
