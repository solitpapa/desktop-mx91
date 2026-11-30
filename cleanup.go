package main
import(
 "encoding/json"
 "bytes"
 "strconv"
 "errors"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "sort"
 "strings"
)
const quarantineName=".flac-library-quarantine"
type CleanupPlan struct{
 Keep []Track
 Remove []Track
 Manual bool
}
type CleanupEntry struct{
 Source string
 Stored string
 SHA string
 KeepPaths []string
}
type CleanupManifest struct{
 Version int
 Root string
 Keep []Track
 Entries []CleanupEntry
}
type CleanupResult struct{
 Batch string `json:"batch"`
 Done int `json:"done"`
 Total int `json:"total"`
 Errors []string `json:"errors"`
}
func cleanResult()CleanupResult{return CleanupResult{Errors:[]string{}}}
func cleanRoot(j Job)(string,error){
 if len(j.Roots)!=1{return "",errors.New("Wybierz dokładnie jeden folder")}
 root,e:=realDir(j.Roots[0]);if e!=nil{return "",e}
 for p:=root;;p=filepath.Dir(p){
  if filepath.Base(p)==quarantineName{return "",errors.New("Nie można usuwać plików wewnątrz kwarantanny")}
  if filepath.Dir(p)==p{break}
 }
 return root,nil
}
func directTrack(root string,t Track)(Track,error){
 if filepath.Dir(t.Path)!=root||!strings.EqualFold(filepath.Ext(t.Path),".flac"){return Track{},errors.New("Plik poza wybranym folderem")}
 real,e:=filepath.EvalSymlinks(t.Path);if e!=nil||real!=t.Path{return Track{},errors.New("Zmieniona ścieżka lub dowiązanie")}
 v,e:=inspect(real,root)
 if e!=nil||v.FileSHA!=t.FileSHA||v.AudioSHA!=t.AudioSHA||t.Integrity!="verified"||t.PCMSHA==""{return Track{},errors.New("Plik zmieniony lub niezweryfikowany")}
 return v,nil
}
func validatedPlan(root string,p CleanupPlan,decoder string)([]Track,error){
 if len(p.Keep)==0||len(p.Remove)==0||decoder==""{return nil,errors.New("Brak zachowanej kopii lub pliku do usunięcia")}
 all:=append(append([]Track{},p.Keep...),p.Remove...)
 seen:=map[string]bool{}
 live:=[]Track{}
 for _,t:=range all{
  if seen[t.Path]{return nil,errors.New("Powtórzona ścieżka")};seen[t.Path]=true
  v,e:=directTrack(root,t);if e!=nil{return nil,e}
  v.PCMSHA=decodeHash(v,decoder);if v.PCMSHA==""||v.PCMSHA!=t.PCMSHA{return nil,errors.New("PCM zmienione lub uszkodzone")}
  v.Integrity="verified";live=append(live,v)
 }
 gs:=group(live)
 if len(gs)!=1||len(gs[0].Tracks)!=len(all){return nil,errors.New("Pliki nie należą do jednej grupy")}
 if !p.Manual{
  gs=refineGroups(gs,decoder)
  if gs[0].Kind!="exact"&&gs[0].Kind!="quality"{return nil,errors.New("Wymagana ręczna decyzja")}
  // Every removed copy must correspond to a keeper; automatic mode keeps
  // only the independently recommended audio or exact PCM equivalent.
  if len(p.Keep)!=1{return nil,errors.New("Niejednoznaczny wybór")}
  if gs[0].Kind=="quality"&&p.Keep[0].Path!=gs[0].Recommended{return nil,errors.New("Wymagana decyzja dla niższej jakości")}
 }
 return live,nil
}
func quarantineDir(root string,create bool)(string,error){
 dir:=filepath.Join(root,quarantineName)
 if create{if e:=os.Mkdir(dir,0700);e!=nil&&!os.IsExist(e){return "",e}}
 st,e:=os.Lstat(dir);if e!=nil||!st.IsDir()||st.Mode()&os.ModeSymlink!=0{return "",errors.New("Kwarantanna nie jest zwykłym katalogiem")}
 real,e:=filepath.EvalSymlinks(dir);if e!=nil||real!=dir{return "",errors.New("Niebezpieczna ścieżka kwarantanny")}
 return dir,nil
}
func writeManifest(dir string,m CleanupManifest)error{
 f,e:=os.OpenFile(filepath.Join(dir,"manifest.json"),os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if e!=nil{return e}
 e=json.NewEncoder(f).Encode(m);if e==nil{e=f.Sync()};ce:=f.Close();if e==nil{e=ce};return e
}
// Separate durable audit survives trashing of the batch itself.
func writeAudit(dir string,m CleanupManifest)error{
 p:=filepath.Join(filepath.Dir(dir),filepath.Base(dir)+"-report.json")
 f,e:=os.OpenFile(p,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if e!=nil{return e}
 e=json.NewEncoder(f).Encode(m);if e==nil{e=f.Sync()};ce:=f.Close();if e==nil{e=ce};return e
}
func logCleanup(dir,event,path string)error{
 p:=filepath.Join(filepath.Dir(dir),filepath.Base(dir)+"-events.jsonl")
 // The file is created by the batch and subsequent writes are append-only.
 if st,e:=os.Lstat(p);e==nil&&!st.Mode().IsRegular(){return errors.New("Niepoprawny dziennik")}
 f,e:=os.OpenFile(p,os.O_WRONLY|os.O_CREATE|os.O_APPEND,0600);if e!=nil{return e}
 e=json.NewEncoder(f).Encode(map[string]string{"event":event,"path":path});if e==nil{e=f.Sync()};ce:=f.Close();if e==nil{e=ce};return e
}
func checkKeeper(root string,t Track,decoder string)error{
 v,e:=directTrack(root,t);if e!=nil{return e}
 if decoder!=""&&decodeHash(v,decoder)!=t.PCMSHA{return errors.New("Zachowywana kopia nie przeszła weryfikacji")}
 return nil
}
func stageCleanup(j Job,decoder string,notify func(ScanProgress))CleanupResult{
 return stageCleanupVersion(j,decoder,notify,2)
}
func stageCleanupVersion(j Job,decoder string,notify func(ScanProgress),version int)CleanupResult{
 r:=cleanResult();fail:=func(e error)CleanupResult{r.Errors=append(r.Errors,e.Error());return r}
 if notify==nil{notify=func(ScanProgress){}}
 root,e:=cleanRoot(j);if e!=nil{return fail(e)}
 if len(j.Cleanup)==0{return fail(errors.New("Brak grup do uporządkowania"))}
 all:=map[string]bool{};m:=CleanupManifest{Version:version,Root:root,Keep:[]Track{},Entries:[]CleanupEntry{}}
 for _,p:=range j.Cleanup{
  for _,t:=range append(append([]Track{},p.Keep...),p.Remove...){
   if all[t.Path]{return fail(errors.New("Plik występuje w kilku planach"))};all[t.Path]=true
  }
  keepPaths:=[]string{};for _,k:=range p.Keep{keepPaths=append(keepPaths,k.Path);k.Tags=nil;m.Keep=append(m.Keep,k)}
  for _,t:=range p.Remove{
   stored:=filepath.Base(t.Path)
   if version==1{stored=fmt.Sprintf("%08d.flac",len(m.Entries)+1)}
   m.Entries=append(m.Entries,CleanupEntry{t.Path,stored,t.FileSHA,keepPaths})
  }
 }
 r.Total=len(m.Entries)
 for i,p:=range j.Cleanup{
  if len(p.Keep)==0||len(p.Remove)==0{return fail(errors.New("Niekompletny plan"))}
  notify(ScanProgress{Phase:"compare",Done:i,Total:len(j.Cleanup),Current:p.Keep[0].Path})
  if _,e=validatedPlan(root,p,decoder);e!=nil{return fail(e)}
 }
 parent,e:=quarantineDir(root,true);if e!=nil{return fail(e)}
 dir,e:=os.MkdirTemp(parent,"batch-");if e!=nil{return fail(e)}
 r.Batch=dir
 if e=writeManifest(dir,m);e!=nil{return fail(e)}
 if e=writeAudit(dir,m);e!=nil{return fail(e)}
 idx:=0
 for _,p:=range j.Cleanup{
  for _,t:=range p.Remove{
   notify(ScanProgress{Phase:"verify",Done:r.Done,Total:r.Total,Current:t.Path})
   // Check keeper and candidate again just before moving; no audio is written.
   for _,k:=range p.Keep{if e=checkKeeper(root,k,"");e!=nil{return fail(e)}}
   if _,e=directTrack(root,t);e!=nil{return fail(e)}
   entry:=m.Entries[idx];idx++
   dst:=filepath.Join(dir,entry.Stored)
   if _,e=os.Lstat(dst);!os.IsNotExist(e){return fail(errors.New("Cel kwarantanny już istnieje"))}
   if e=os.Rename(t.Path,dst);e!=nil{return fail(e)}
   r.Done++
   v,e:=inspect(dst,dir);if e!=nil||v.FileSHA!=entry.SHA{return fail(errors.New("Przeniesiono plik, ale nie potwierdzono sumy; pozostaje w kwarantannie"))}
   if e=logCleanup(dir,"staged",entry.Source);e!=nil{return fail(e)}
  }
 }
 notify(ScanProgress{Phase:"verify",Done:r.Done,Total:r.Total})
 return r
}
func loadManifest(root,batch string)(CleanupManifest,error){
 var m CleanupManifest
 parent,e:=quarantineDir(root,false);if e!=nil{return m,e}
 if filepath.Dir(batch)!=parent||!strings.HasPrefix(filepath.Base(batch),"batch-"){return m,errors.New("Nieprawidłowa ścieżka operacji")}
 real,e:=filepath.EvalSymlinks(batch);if e!=nil||real!=batch{return m,errors.New("Nieprawidłowa kwarantanna")}
 data,e:=readCleanupReport(filepath.Join(batch,"manifest.json"));if e!=nil{return m,e}
 return parseCleanupReport(root,data)
}
func readCleanupReport(p string)([]byte,error){
 st,e:=os.Lstat(p);if e!=nil{return nil,e}
 if !st.Mode().IsRegular()||st.Size()>128<<20{return nil,errors.New("Niepoprawny raport")}
 f,e:=os.Open(p);if e!=nil{return nil,e};defer f.Close()
 opened,e:=f.Stat();if e!=nil||!os.SameFile(st,opened){return nil,errors.New("Zmieniono raport")}
 return io.ReadAll(io.LimitReader(f,128<<20))
}
func parseCleanupReport(root string,data []byte)(CleanupManifest,error){
 var m CleanupManifest
 if e:=json.Unmarshal(data,&m);e!=nil{return m,e}
 if (m.Version!=1&&m.Version!=2)||m.Root!=root||len(m.Keep)==0||len(m.Entries)==0{return m,errors.New("Niepoprawny raport")}
 seen:=map[string]bool{};storedSeen:=map[string]bool{}
 for i,v:=range m.Entries{
  expected:=filepath.Base(v.Source);if m.Version==1{expected=fmt.Sprintf("%08d.flac",i+1)}
  if filepath.Dir(v.Source)!=root||!strings.EqualFold(filepath.Ext(v.Source),".flac")||v.Stored!=expected||storedSeen[v.Stored]||len(v.SHA)!=64||seen[v.Source]{return m,errors.New("Niepoprawny wpis raportu")}
  seen[v.Source]=true;storedSeen[v.Stored]=true
 }
 keeperSet:=map[string]bool{}
 for _,k:=range m.Keep{if filepath.Dir(k.Path)!=root||seen[k.Path]{return m,errors.New("Zachowywany plik jest na liście usuwania")};seen[k.Path]=true;keeperSet[k.Path]=true}
 for _,v:=range m.Entries{
  if len(v.KeepPaths)==0{return m,errors.New("Brak zachowywanej kopii w raporcie")}
  for _,p:=range v.KeepPaths{if !keeperSet[p]{return m,errors.New("Niepoprawna kopia w raporcie")}}
 }
 return m,nil
}
func checkCleanup(j Job,decoder string,permanent bool)CleanupResult{
 r:=cleanResult();r.Batch=j.Batch
 fail:=func(e error)CleanupResult{r.Errors=append(r.Errors,e.Error());return r}
 root,e:=cleanRoot(j);if e!=nil{return fail(e)}
 m,e:=loadManifest(root,j.Batch);if e!=nil{return fail(e)}
 r.Total=len(m.Entries)
 if decoder==""{return fail(errors.New("Brak dekodera"))}
 keepers:=map[string]Track{}
 for _,k:=range m.Keep{if e=checkKeeper(root,k,decoder);e!=nil{return fail(e)};keepers[k.Path]=k}
 allowed:=map[string]bool{"manifest.json":true}
 for _,v:=range m.Entries{allowed[v.Stored]=true}
 children,e:=os.ReadDir(j.Batch);if e!=nil{return fail(e)}
 for _,d:=range children{
  if allowed[d.Name()]&&d.Type().IsRegular(){continue}
  if appleDoubleSidecar(filepath.Join(j.Batch,d.Name())){continue}
  return fail(errors.New("Nieoczekiwany plik w kwarantannie; finalizacja zablokowana"))
 }
 // Validate the entire batch before finalizing any deletion.
 for _,v:=range m.Entries{
  p:=filepath.Join(j.Batch,v.Stored);t,e:=inspect(p,j.Batch)
  if e!=nil||t.FileSHA!=v.SHA{return fail(errors.New("Kwarantanna niekompletna lub zmieniona"))}
 }
 if !permanent{if e=logCleanup(j.Batch,"trash-ready",j.Batch);e!=nil{return fail(e)};r.Done=r.Total;return r}
 for _,v:=range m.Entries{
  for _,p:=range v.KeepPaths{if e=checkKeeper(root,keepers[p],"");e!=nil{return fail(e)}}
  p:=filepath.Join(j.Batch,v.Stored)
  t,e:=inspect(p,j.Batch);if e!=nil||t.FileSHA!=v.SHA{return fail(errors.New("Plik kwarantanny zmieniony"))}
  if e=os.Remove(p);e!=nil{return fail(e)};r.Done++
  if e=logCleanup(j.Batch,"permanent",v.Source);e!=nil{return fail(e)}
 }
 // Keep the journal as an audit trail. Never recursively delete a folder.
 return r
}
func restoreExclusive(src,dst,sha string)error{
 if _,e:=os.Lstat(dst);!os.IsNotExist(e){return errors.New("Oryginalna ścieżka zajęta; nie nadpisano")}
 if e:=os.Link(src,dst);e==nil{
  t,e:=inspect(dst,filepath.Dir(dst));if e!=nil||t.FileSHA!=sha{return errors.New("Niepotwierdzona kopia po przywróceniu")}
  return os.Remove(src)
 }
 // FAT/exFAT may not support hard links. Create exclusively, verify all bytes
 // before removing the quarantined original. Failed copies never replace files.
 in,e:=os.Open(src);if e!=nil{return e};defer in.Close()
 st,e:=in.Stat();if e!=nil{return e}
 out,e:=os.OpenFile(dst,os.O_CREATE|os.O_EXCL|os.O_WRONLY,st.Mode().Perm());if e!=nil{return e}
 made,_:=out.Stat()
 _,e=io.Copy(out,in);if e==nil{e=out.Sync()};ce:=out.Close();if e==nil{e=ce}
 if e==nil{t,er:=inspect(dst,filepath.Dir(dst));if er!=nil||t.FileSHA!=sha{e=errors.New("Niepotwierdzona kopia po przywróceniu")}}
 if e!=nil{if now,er:=os.Lstat(dst);er==nil&&made!=nil&&os.SameFile(now,made){_=os.Remove(dst)};return e}
 return os.Remove(src)
}
func latestBatch(root string)(string,error){
 parent,e:=quarantineDir(root,false);if e!=nil{return "",e}
 ds,e:=os.ReadDir(parent);if e!=nil{return "",e}
 type candidate struct{path string; stamp int64};cs:=[]candidate{}
 for _,d:=range ds{
  if !d.IsDir()||!strings.HasPrefix(d.Name(),"batch-"){continue}
  p:=filepath.Join(parent,d.Name());m,e:=loadManifest(root,p);if e!=nil{continue}
  pending:=false;for _,v:=range m.Entries{if st,e:=os.Lstat(filepath.Join(p,v.Stored));e==nil&&st.Mode().IsRegular(){pending=true;break}}
  if pending{if st,e:=os.Stat(filepath.Join(p,"manifest.json"));e==nil{cs=append(cs,candidate{p,st.ModTime().UnixNano()})}}
 }
 if len(cs)==0{return "",errors.New("Brak kopii do przywrócenia")}
 sort.Slice(cs,func(i,j int)bool{return cs[i].stamp>cs[j].stamp})
 return cs[0].path,nil
}
func undoCleanup(j Job)CleanupResult{
 r:=cleanResult();fail:=func(e error)CleanupResult{r.Errors=append(r.Errors,e.Error());return r}
 root,e:=cleanRoot(j);if e!=nil{return fail(e)}
 batch:=j.Batch;if batch==""{batch,e=latestBatch(root);if e!=nil{return fail(e)}}
 r.Batch=batch;m,e:=loadManifest(root,batch);if e!=nil{return fail(e)}
 r.Total=len(m.Entries)
 for _,v:=range m.Entries{
  src:=filepath.Join(batch,v.Stored)
  if _,e=os.Lstat(src);os.IsNotExist(e){continue}
  t,e:=inspect(src,batch);if e!=nil||t.FileSHA!=v.SHA{r.Errors=append(r.Errors,v.Source+": zmieniona kopia");continue}
  if e=restoreExclusive(src,v.Source,v.SHA);e!=nil{r.Errors=append(r.Errors,v.Source+": "+e.Error());continue};r.Done++
  if e=logCleanup(batch,"restored",v.Source);e!=nil{r.Errors=append(r.Errors,e.Error())}
 }
 return r
}

// Recovery from Trash requires a byte-identical local audit, an exact batch
// identifier, verified source bytes and an exclusive destination. R9 journals
// remain compatible. Never use Finder's Put Back on numbered FLAC files.
func validBatchName(s string)bool{
 if !strings.HasPrefix(s,"batch-"){return false}
 n:=strings.TrimPrefix(s,"batch-");if len(n)==0||len(n)>20{return false}
 for _,c:=range n{if c<'0'||c>'9'{return false}}
 return true
}
func trashRoots(root string)[]string{
 uid:=strconv.Itoa(os.Getuid())
 out:=[]string{}
 if home,e:=os.UserHomeDir();e==nil{out=append(out,filepath.Join(home,".Trash"))}
 // Only exact per-user Trash directories on ancestors of the chosen volume.
 for p:=root;;p=filepath.Dir(p){
  if filepath.Dir(p)=="/Volumes"||p=="/"{out=append(out,filepath.Join(p,".Trashes",uid))}
  if filepath.Dir(p)==p{break}
 }
 return out
}
func trashCandidate(root,parent,source string)(string,CleanupManifest,error){
 var empty CleanupManifest
 if !filepath.IsAbs(source){return "",empty,errors.New("Niepoprawna ścieżka odzyskiwania")}
 source=filepath.Clean(source)
 real,e:=realDir(source);if e!=nil||real!=source{return "",empty,errors.New("Katalog odzyskiwania niedostępny lub jest dowiązaniem")}
 if within(root,source)||within(source,root){return "",empty,errors.New("Wskaż katalog operacji w Koszu, nie folder źródłowy")}
 st,e:=os.Lstat(source);if e!=nil||!st.IsDir()||st.Mode()&os.ModeSymlink!=0{return "",empty,errors.New("Niepoprawny katalog")}
 data,e:=readCleanupReport(filepath.Join(source,"manifest.json"));if e!=nil{return "",empty,e}
 // Match the exact audit. A Finder-renamed Trash folder is supported only if
 // its manifest matches a unique local audit, never based on its name alone.
 ds,e:=os.ReadDir(parent);if e!=nil{return "",empty,e}
 matched:=""
 for _,d:=range ds{
  if !strings.HasSuffix(d.Name(),"-report.json"){continue}
  name:=strings.TrimSuffix(d.Name(),"-report.json")
  if !validBatchName(name){continue}
  audit,e:=readCleanupReport(filepath.Join(parent,d.Name()))
  if e==nil&&bytes.Equal(data,audit){if matched!=""{return "",empty,errors.New("Niejednoznaczny raport")};matched=name}
 }
 if matched==""{return "",empty,errors.New("Brak zgodnego raportu operacji w wybranym folderze")}
 m,e:=parseCleanupReport(root,data);if e!=nil{return "",empty,e}
 return filepath.Join(parent,matched),m,nil
}
func recoverTrash(j Job)CleanupResult{
 r:=cleanResult();fail:=func(e error)CleanupResult{r.Errors=append(r.Errors,e.Error());return r}
 root,e:=cleanRoot(j);if e!=nil{return fail(e)}
 parent,e:=quarantineDir(root,false);if e!=nil{return fail(e)}
 source:=j.Destination
 if source==""{
  // Locate the newest eligible Trash operation without scanning user data.
  ds,e:=os.ReadDir(parent);if e!=nil{return fail(e)}
  type candidate struct{name string;time int64};cs:=[]candidate{}
  for _,d:=range ds{
   if !strings.HasSuffix(d.Name(),"-report.json"){continue}
   name:=strings.TrimSuffix(d.Name(),"-report.json");if !validBatchName(name){continue}
   if st,e:=d.Info();e==nil&&st.Mode().IsRegular(){cs=append(cs,candidate{name,st.ModTime().UnixNano()})}
  }
  sort.Slice(cs,func(i,j int)bool{return cs[i].time>cs[j].time})
  for _,c:=range cs{
   // Do not skip a more recent operation and unexpectedly restore an older one.
   for _,dir:=range trashRoots(root){
    p:=filepath.Join(dir,c.name)
    if _,e:=os.Lstat(p);e==nil{source=p;break}
   }
   if source!=""{break}
   // Only try the newest report; explicit folder selection handles older batches.
   break
  }
  if source==""{return fail(errors.New("Nie znaleziono ostatniego katalogu w Koszu lub macOS odmówił dostępu. Użyj „Wskaż folder z Kosza…”"))}
 }
 auditBatch,m,e:=trashCandidate(root,parent,source);if e!=nil{return fail(e)}
 r.Batch=auditBatch;r.Total=len(m.Entries)
 // Validate every pending file before modifying any original path.
 pending:=[]CleanupEntry{}
 for _,v:=range m.Entries{
  src:=filepath.Join(source,v.Stored)
  if _,e:=os.Lstat(src);os.IsNotExist(e){continue}
  t,e:=inspect(src,source);if e!=nil||t.FileSHA!=v.SHA{return fail(errors.New("Zmieniony lub niedostępny plik w Koszu: "+v.Source))}
  pending=append(pending,v)
 }
 if len(pending)==0{return fail(errors.New("Brak nagrań do przywrócenia w tym katalogu"))}
 for _,v:=range pending{
  src:=filepath.Join(source,v.Stored)
  t,e:=inspect(src,source);if e!=nil||t.FileSHA!=v.SHA{r.Errors=append(r.Errors,v.Source+": zmieniona kopia");continue}
  if e=restoreExclusive(src,v.Source,v.SHA);e!=nil{r.Errors=append(r.Errors,v.Source+": "+e.Error());continue};r.Done++
  if e=logCleanup(auditBatch,"restored-from-trash",v.Source);e!=nil{r.Errors=append(r.Errors,e.Error())}
 }
 return r
}
