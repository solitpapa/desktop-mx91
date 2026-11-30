import SwiftUI
import AppKit

enum WorkMode:String,Hashable,Sendable {case copy,clean}
enum RemovalMethod:String,CaseIterable,Identifiable,Sendable{
    case trash="Przenieś do Kosza macOS", quarantine="Przenieś do kwarantanny", permanent="Usuń trwale"
    var id:String{rawValue}
    var action:String{switch self{case .trash:return "Do Kosza";case .quarantine:return "Do kwarantanny";case .permanent:return "Usuń trwale"}}
}
struct CleanupPlan:Codable,Sendable{
    let keep:[Track], remove:[Track], manual:Bool
}
struct CleanupResult:Decodable,Sendable{
    let batch:String, done:Int, total:Int, errors:[String]
}
enum SelectionState{case none,partial,all,locked}
struct SelectionMark:View{
    let state:SelectionState,enabled:Bool
    let action:()->Void
    var body:some View{
        Button(action:action){
            Image(systemName:state == .all ? "checkmark.square.fill" : state == .partial ? "minus.square.fill" : state == .locked ? "lock" : "square")
                .foregroundStyle(state == .all || state == .partial ? Color.accentColor : Color.secondary)
                .font(.system(size:15))
        }.buttonStyle(.borderless).disabled(!enabled).accessibilityLabel("Zaznaczenie sekcji lub grupy")
    }
}
@MainActor extension Model{
    func invalidateReport(){
        report=nil;selection=[];cleanupEnabled=[];savedChoices=[:];selectedGroup=nil;scanProgress=nil;cleanupProgress=nil;copyTotal=0;scanCancelled=false;needsRescan=false
    }
    func changeMode(_ value:WorkMode){
        guard !busy,value != mode else{return}
        modeStates[mode]=ModeState(self)
        mode=value
        if let saved=modeStates.removeValue(forKey:value){saved.restore(to:self)}
        else{
            roots=[];destination="";filter="";reviewsOnly=false;invalidateReport()
            removalMethod = .trash;expandedSections=[.review,.duplicates];showArtworks=true
            status=value == .clean ? "Wybierz jeden folder do uporządkowania." : "Wskaż foldery źródłowe."
        }
    }
    func category(_ g:Group)->GroupCategory{
        if mode == .clean {
            if g.tracks.contains(where:{$0.integrity != "verified"}){return .damaged}
            if g.kind=="full"{return .review}
        }
        return g.category
    }
    func initializeSelections(_ r:Report){
        selection=[];savedChoices=[:];cleanupEnabled=[]
        for g in r.groups{
            if mode == .clean {
                if g.kind=="unique",let p=g.recommended{selection.insert(p)}
                if cleanEligible(g),["exact","quality"].contains(g.kind),let p=g.recommended {
                    selection.insert(p);cleanupEnabled.insert(g.id)
                }
            }else if let p=g.recommended{
                selection.insert(p);savedChoices[g.id]=[p]
            }
        }
    }
    func cleanEligible(_ g:Group)->Bool{g.tracks.count>1 && g.tracks.allSatisfy{$0.integrity=="verified" && !$0.pcmSHA.isEmpty}}
    func validKeep(_ g:Group)->Bool{
        let n=g.tracks.filter{selection.contains($0.path)}.count
        return cleanEligible(g) && n>0 && n<g.tracks.count
    }
    func autoClean(_ g:Group)->Bool{
        if !validKeep(g){return false}
        if g.kind=="exact"{return g.tracks.filter{selection.contains($0.path)}.count==1}
        if g.kind=="quality",let p=g.recommended{return selection.contains(p) && g.tracks.filter{selection.contains($0.path)}.count==1}
        return false
    }
    func approveCleanup(_ g:Group,_ yes:Bool){
        guard !busy else{return}
        if yes && validKeep(g){cleanupEnabled.insert(g.id)}else{cleanupEnabled.remove(g.id)}
        if validKeep(g){savedChoices[g.id]=Set(g.tracks.map(\.path)).intersection(selection)}
    }
    func cleanupLabel(_ t:Track,_ g:Group)->String{
        if !cleanEligible(g){return "CHRONIONY"}
        if selection.contains(t.path){return "ZACHOWAJ"}
        return cleanupEnabled.contains(g.id) ? "DO USUNIĘCIA" : "NIEZATWIERDZONY"
    }
    func isIncluded(_ g:Group)->Bool{
        if mode == .clean{return cleanupEnabled.contains(g.id)}
        return g.tracks.contains{selection.contains($0.path)}
    }
    func canToggle(_ g:Group)->Bool{
        if mode == .clean{return cleanEligible(g) && (cleanupEnabled.contains(g.id) || autoClean(g) || savedChoices[g.id] != nil)}
        return g.tracks.contains{$0.integrity=="verified"} && (g.recommended != nil || savedChoices[g.id] != nil || isIncluded(g))
    }
    func setGroup(_ g:Group,_ yes:Bool){
        if mode == .clean{
            guard cleanEligible(g) else{return}
            if !yes{if cleanupEnabled.contains(g.id),validKeep(g){savedChoices[g.id]=Set(g.tracks.map(\.path)).intersection(selection)};cleanupEnabled.remove(g.id);return}
            // A changed manual decision is never restored or approved by a bulk action.
            if let saved=savedChoices[g.id],saved==Set(g.tracks.map(\.path)).intersection(selection),validKeep(g){cleanupEnabled.insert(g.id)}
            else if autoClean(g){cleanupEnabled.insert(g.id)}
            else if ["exact","quality"].contains(g.kind),let p=g.recommended,g.tracks.allSatisfy({!selection.contains($0.path)}){
                selection.insert(p);if autoClean(g){cleanupEnabled.insert(g.id)}
            }
        }else{
            let paths=Set(g.tracks.map(\.path))
            if !yes{
                let selected=paths.intersection(selection)
                if !selected.isEmpty{savedChoices[g.id]=selected}
                selection.subtract(paths)
            }else if let saved=savedChoices[g.id]{
                selection.formUnion(saved.intersection(Set(g.tracks.filter{$0.integrity=="verified"}.map(\.path))))
            }else if let p=g.recommended,g.tracks.contains(where:{$0.path==p && $0.integrity=="verified"}){selection.insert(p)}
        }
    }
    func groupMark(_ g:Group)->SelectionState{!canToggle(g) ? .locked : isIncluded(g) ? .all : .none}
    func toggleGroup(_ g:Group){guard !busy,canToggle(g) else{return};setGroup(g,!isIncluded(g))}
    func sectionGroups(_ c:GroupCategory)->[Group]{(report?.groups ?? []).filter{category($0)==c}}
    func sectionMark(_ c:GroupCategory)->SelectionState{
        let gs=sectionGroups(c),available=gs.filter{canToggle($0)},n=gs.filter{isIncluded($0)}.count
        if available.isEmpty{return .locked}
        return n==0 ? .none : n==gs.count ? .all : .partial
    }
    func sectionCount(_ c:GroupCategory)->String{
        let gs=sectionGroups(c)
        return "\(gs.filter{isIncluded($0)}.count)/\(gs.count)"
    }
    func canToggleSection(_ c:GroupCategory)->Bool{sectionGroups(c).contains{canToggle($0)}}
    func toggleSection(_ c:GroupCategory){
        guard !busy else{return}
        let gs=sectionGroups(c).filter{canToggle($0)}
        let yes=gs.contains{!isIncluded($0)}
        for g in gs{setGroup(g,yes)}
    }
    func bulkSelect(_ yes:Bool){
        guard !busy else{return}
        for g in report?.groups ?? []{if !yes || category(g) != .review{setGroup(g,yes)}}
    }
    func groupSubtitle(_ g:Group)->String{
        if mode == .clean{return "\(g.tracks.count) pliki • "+(cleanEligible(g) ? (isIncluded(g) ? "zatwierdzono" : "wyłączono / do decyzji") : "chronione")}
        return "\(g.tracks.count) • \(g.kind) • \(g.tracks.filter{selection.contains($0.path)}.count) wybrano"
    }
    var plans:[CleanupPlan]{
        guard mode == .clean else{return []}
        return (report?.groups ?? []).compactMap{g in
            guard cleanupEnabled.contains(g.id),validKeep(g) else{return nil}
            return CleanupPlan(keep:g.tracks.filter{selection.contains($0.path)},remove:g.tracks.filter{!selection.contains($0.path)},manual:!autoClean(g))
        }
    }
    var removeCount:Int{plans.reduce(0){$0+$1.remove.count}}
    var removeBytes:Int64{plans.flatMap(\.remove).reduce(Int64(0)){$0+$1.size}}
    func runCleanup(){
        guard !busy,!needsRescan,mode == .clean,roots.count==1,report?.errors.isEmpty==true,!plans.isEmpty else{return}
        let j=Job(roots:roots,destination:"",tracks:[],cleanup:plans)
        let method=removalMethod,id=UUID()
        cleanupID=id;busy=true;copyTotal=0;scanProgress=nil;cleanupProgress=ScanProgress(phase:"compare",done:0,total:j.cleanup?.count ?? 0,current:"")
        status="Weryfikacja i przenoszenie do kwarantanny…"
        Task{
            do{
                let receive:@Sendable(ScanProgress)->Void={ [weak self] p in Task{@MainActor in
                    guard let self=self,self.cleanupID==id else{return};self.cleanupProgress=p
                }}
                let staged=try await Task.detached(priority:.utility){try engine("clean-stage",j,as:CleanupResult.self,progress:receive)}.value
                cleanupBatch=staged.batch
                var message="Kwarantanna: \(staged.done)/\(staged.total). "+staged.errors.joined(separator:"\n")
                if staged.errors.isEmpty,staged.done==staged.total,!staged.batch.isEmpty,method != .quarantine{
                    let final=Job(roots:j.roots,destination:"",tracks:[],batch:staged.batch)
                    let action=method == .permanent ? "clean-permanent" : "clean-check"
                    let r=try await Task.detached(priority:.utility){try engine(action,final,as:CleanupResult.self)}.value
                    if r.errors.isEmpty && r.done==r.total{
                        if method == .trash{
                            do{
                                let trashPath=try await Task.detached(priority:.utility){
                                    var result:NSURL?
                                    try FileManager.default.trashItem(at:URL(fileURLWithPath:staged.batch),resultingItemURL:&result)
                                    return result?.path ?? ""
                                }.value
                                message="Przeniesiono \(r.done) kopii do Kosza macOS. "+trashPath
                            }catch{message+="\nKosz niedostępny — kopie pozostały w kwarantannie: "+error.localizedDescription}
                        }else{message="Usunięto trwale \(r.done) kopii. Raport zachowano w kwarantannie."}
                    }else{message+="\nFinalizacja: \(r.done)/\(r.total). "+r.errors.joined(separator:"\n")}
                }
                let audit=URL(fileURLWithPath:staged.batch).deletingLastPathComponent().appendingPathComponent(URL(fileURLWithPath:staged.batch).lastPathComponent+"-report.json").path
                status=message+"\nRaport operacji: "+(staged.batch.isEmpty ? "nie utworzono":audit)
            }catch{status="Operacja przerwana: "+error.localizedDescription+"\nSprawdź kwarantannę przed ponowieniem."}
            cleanupID=nil;cleanupProgress=nil;busy=false;markOtherModeStale();invalidateReport()
        }
    }
    func openQuarantine(){
        guard let root=roots.first else{return}
        let u=URL(fileURLWithPath:root).appendingPathComponent(".flac-library-quarantine",isDirectory:true)
        if FileManager.default.fileExists(atPath:u.path){NSWorkspace.shared.open(u)}
        else{status="Kwarantanna jeszcze nie została utworzona."}
    }
    func openTrash(){
        guard let root=roots.first else{return}
        let src=URL(fileURLWithPath:root)
        let url=(try? FileManager.default.url(for:.trashDirectory,in:.userDomainMask,appropriateFor:src,create:false)) ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".Trash")
        if !NSWorkspace.shared.open(url){status="Otwórz Kosz ręcznie w Docku."}
    }
    func chooseTrashBatch(){
        guard !busy,mode == .clean,roots.count==1 else{return}
        let panel=NSOpenPanel()
        panel.canChooseDirectories=true;panel.canChooseFiles=false;panel.allowsMultipleSelection=false;panel.showsHiddenFiles=true
        panel.message="Wskaż cały katalog batch-… z Kosza. Musi zawierać manifest.json. Jeśli macOS blokuje dostęp, odłóż katalog do kwarantanny i użyj przywracania z kwarantanny."
        panel.prompt="Przywróć"
        if panel.runModal() == .OK,let u=panel.url{runUndo(fromTrash:true,source:u.resolvingSymlinksInPath().path)}
    }
    func runUndo(fromTrash:Bool=false,source:String=""){
        guard !busy,mode == .clean,roots.count==1 else{return}
        let j=Job(roots:roots,destination:source,tracks:[])
        let action=fromTrash ? "clean-restore-trash" : "clean-undo"
        busy=true;status=fromTrash ? "Przywracanie z Kosza…" : "Przywracanie z kwarantanny…"
        Task{
            do{
                let r=try await Task.detached(priority:.utility){try engine(action,j,as:CleanupResult.self)}.value
                if r.done==0 && !r.errors.isEmpty {
                    status="Nie przywrócono plików. "+r.errors.joined(separator:"\n")
                    if !fromTrash{status+="\nJeśli użyto Kosza macOS, wybierz „Przywróć z Kosza…”."}
                }else{status="Przywrócono \(r.done) plików. "+r.errors.joined(separator:"\n")+"\nRaport: "+r.batch}
                if r.done>0{markOtherModeStale();invalidateReport()}
            }catch{status=error.localizedDescription}
            busy=false
        }
    }
}

@MainActor func verifyCleanupSelection(_ report:Report)throws{
    let model=Model()
    model.report=report
    model.initializeSelections(report)
    guard let g=report.groups.first else{throw EngineError(message:"Empty smoke report")}
    func require(_ value:Bool)throws{if !value{throw EngineError(message:"Section selection regression")}}
    try require(model.selection.count==1)
    model.filter="no visible matches"
    try require(model.groups.isEmpty)
    model.toggleSection(.duplicates);try require(model.selection.isEmpty)
    model.toggleSection(.duplicates);try require(model.selection.count==1)
    model.bulkSelect(false);try require(model.selection.isEmpty)
    model.bulkSelect(true);try require(model.selection.count==1)
    model.mode = .clean
    model.initializeSelections(report)
    try require(model.removeCount==1)
    model.toggleSection(.duplicates);try require(model.removeCount==0)
    model.toggleSection(.duplicates);try require(model.removeCount==1)
    if let keeper=g.tracks.first(where:{model.selection.contains($0.path)}){
        model.select(keeper,in:g,value:false);try require(model.removeCount==0)
    }
    print("Native section selection smoke PASS")
}
