import SwiftUI
import AppKit
import Foundation

struct Track: Codable, Identifiable, Sendable {
    var id: String { path }
    let path: String, root: String, size: Int64, modified: Int64
    let rate: Int, bits: Int, channels: Int, samples: UInt64, seconds: Double, bitrate: Double, pcmRate: Int
    let md5: String, audioSHA: String, pcmSHA: String, fileSHA: String
    let tags: [String: [String]], cover: Bool, coverWidth: UInt32, coverHeight: UInt32, lyrics: Bool, integrity: String
    var filename:String {URL(fileURLWithPath:path).lastPathComponent}
    var title: String { tags["TITLE"]?.first ?? URL(fileURLWithPath:path).lastPathComponent }
    var artist: String { tags["ARTIST"]?.joined(separator:", ") ?? "" }
    var displayTitle: String {
        let performers = artist.trimmingCharacters(in:.whitespacesAndNewlines)
        return (performers.isEmpty ? "Nieznany wykonawca" : performers)+" – "+title
    }
    var metadataScore: Int {
        let keys = ["TITLE","ARTIST","ALBUM","DATE","GENRE","ISRC","TRACKNUMBER"]
        return keys.filter{ !(tags[$0]?.first ?? "").isEmpty }.count + (lyrics ? 2 : 0) + (cover ? 2 : 0)
    }
    var duration: String { String(format:"%d:%02d",Int(seconds)/60,Int(seconds)%60) }
}
struct Group: Codable, Identifiable, Sendable {
    var id: String { tracks.first?.path ?? "" }
    let tracks: [Track], kind: String, reason: String, recommended: String?
}
enum GroupCategory: String, CaseIterable, Identifiable {
    case review, duplicates, unique, damaged
    var id:String {rawValue}
    var title:String {
        switch self {
        case .review: return "Wymagające decyzji"
        case .duplicates: return "Automatycznie rozstrzygnięte duplikaty"
        case .unique: return "Utwory bez duplikatów"
        case .damaged: return "Uszkodzone lub niezweryfikowane"
        }
    }
}
extension Group {
    var category:GroupCategory {
        if !tracks.contains(where:{$0.integrity=="verified"}) {return .damaged}
        if kind=="unique" {return .unique}
        if kind=="review" {return .review}
        return .duplicates
    }
}
struct Report: Codable, Sendable { let groups: [Group], errors: [String], count: Int, ignoredAppleDouble: Int; var cacheHits:Int?=nil }
struct Job: Codable, Sendable {
    let roots: [String], destination: String, tracks: [Track]
    var cleanup:[CleanupPlan]?=nil
    var batch:String?=nil
    var workers:Int?=nil
}
struct EngineError: LocalizedError { let message: String; var errorDescription: String? { message } }
struct ScanProgress: Codable, Sendable {
    let phase:String, done:Int, total:Int, current:String
    var files:Int?=nil, groups:Int?=nil, errors:Int?=nil
    var title:String {
        switch phase {
        case "discover": return "1/3 • Wyszukiwanie plików FLAC"
        case "verify": return "2/3 • Skanowanie i weryfikacja audio"
        case "grouping": return "3/3 • Grupowanie nagrań"
        case "compare": return "3/3 • Porównywanie nagrań"
        case "complete": return "Skanowanie zakończone"
        default:return "Skanowanie"
        }
    }
    var determinate:Bool {phase=="verify" || phase=="compare" || phase=="complete"}
    var percent:Int {total>0 ? Int(100*Double(done)/Double(total)) : (determinate ? 100 : 0)}
    var countLabel:String {
        if phase=="discover" {return "Znaleziono: "+String(done)}
        if phase=="grouping" {return ""}
        return String(done)+"/"+String(total)+(phase=="compare" ? " grup" : " plików")+" • "+String(percent)+"%"
    }
}
final class ScanRecorder: @unchecked Sendable {
    private let lock=NSLock()
    private var events:[ScanProgress]=[]
    func append(_ value:ScanProgress){lock.lock();defer{lock.unlock()};events.append(value)}
    func snapshot()->[ScanProgress]{lock.lock();defer{lock.unlock()};return events}
}
func engine<T: Decodable & Sendable>(_ action: String, _ job: Job, as type: T.Type, progress:(@Sendable (ScanProgress)->Void)?=nil, cancellation:ScanCancellation?=nil) throws -> T {
    guard let exe = Bundle.main.executableURL?.deletingLastPathComponent().appendingPathComponent("flac-engine"),
          FileManager.default.isExecutableFile(atPath: exe.path) else { throw EngineError(message:"Brak silnika") }
    let fm = FileManager.default
    let dir = fm.temporaryDirectory.appendingPathComponent("flac-job-" + UUID().uuidString, isDirectory:true)
    try fm.createDirectory(at:dir,withIntermediateDirectories:false,attributes:[.posixPermissions:0o700])
    defer { try? fm.removeItem(at:dir) }
    let input = dir.appendingPathComponent("in.json"), output = dir.appendingPathComponent("out.json")
    try JSONEncoder().encode(job).write(to:input,options:.atomic)
    guard fm.createFile(atPath:output.path,contents:nil,attributes:[.posixPermissions:0o600]) else { throw EngineError(message:"Nie można utworzyć wyniku") }
    let ih = try FileHandle(forReadingFrom:input), oh = try FileHandle(forWritingTo:output)
    defer { try? ih.close(); try? oh.close() }
    let process = Process(); process.executableURL=exe; process.arguments=[action]
    process.environment=["PATH":"/usr/bin:/bin","LANG":"en_US.UTF-8"]
    process.standardInput=ih; process.standardOutput=oh
    let progressPipe=progress == nil ? nil : Pipe()
    if let pipe=progressPipe {process.standardError=pipe} else {process.standardError=FileHandle.nullDevice}
    if let cancellation=cancellation{try cancellation.launch(process)}else{try process.run()}
    defer{cancellation?.finish()}
    if let pipe=progressPipe,let progress=progress {
        try? pipe.fileHandleForWriting.close()
        defer {try? pipe.fileHandleForReading.close()}
        var pending=Data()
        let decoder=JSONDecoder()
        do {
            while let chunk=try pipe.fileHandleForReading.read(upToCount:4096),!chunk.isEmpty {
                pending.append(chunk)
                while let newline=pending.firstIndex(of:10) {
                    let line=Data(pending[..<newline]);pending.removeSubrange(...newline)
                    if let event=try? decoder.decode(ScanProgress.self,from:line){progress(event)}
                }
                if pending.count>65536{pending.removeAll()}
            }
        } catch {
            if process.isRunning{process.terminate()}
            process.waitUntilExit()
            throw error
        }
    }
    process.waitUntilExit()
    if cancellation?.isCancelled == true{throw CancellationError()}
    guard process.terminationStatus==0 else { throw EngineError(message:"Silnik zakończył pracę błędem \(process.terminationStatus)") }
    return try JSONDecoder().decode(type,from:Data(contentsOf:output))
}
enum CopyPhase: String { case idle, running, pauseRequested, paused, cancelRequested }
struct CopyGate {
    private(set) var phase: CopyPhase = .idle
    mutating func start() { phase = .running }
    mutating func pause() { if phase == .running { phase = .pauseRequested } }
    mutating func resume() { if phase == .paused || phase == .pauseRequested { phase = .running } }
    mutating func cancel() { if phase != .idle { phase = .cancelRequested } }
    mutating func boundary() -> Bool {
        if phase == .pauseRequested { phase = .paused }
        return phase == .running
    }
    mutating func finish() { phase = .idle }
}
func verifyCopyGate() throws {
    var g = CopyGate()
    func require(_ value: Bool) throws { if !value { throw EngineError(message:"Copy control regression") } }
    try require(!g.boundary())
    g.start(); try require(g.boundary())
    g.pause(); try require(g.phase == .pauseRequested)
    try require(!g.boundary()); try require(g.phase == .paused)
    g.resume(); try require(g.boundary())
    g.pause(); g.resume(); try require(g.boundary())
    g.pause(); _ = g.boundary(); g.cancel()
    try require(!g.boundary()); try require(g.phase == .cancelRequested)
    g.resume(); try require(!g.boundary())
    g.finish(); try require(g.phase == .idle)
    g.start(); g.cancel(); try require(!g.boundary()); g.finish()
    print("Copy pause/resume/cancel state regression PASS")
}
@MainActor final class Model: ObservableObject {
    @Published var mode:WorkMode = .copy
    @Published var removalMethod:RemovalMethod = .trash
    @Published var cleanupEnabled=Set<String>()
    @Published var cleanupProgress:ScanProgress?
    @Published var cleanupBatch=""
    var cleanupID:UUID?
    var savedChoices:[String:Set<String>]=[:]
    @Published var roots:[String]=[]
    @Published var destination=""
    @Published var report:Report?
    @Published var selection=Set<String>()
    @Published var busy=false
    @Published var status="Wskaż foldery źródłowe."
    @Published var filter=""
    @Published var selectedGroup:String?
    @Published var reviewsOnly=false
    @Published var scanProgress:ScanProgress?
    private var scanID:UUID?
    private var scanCancellation:ScanCancellation?
    @Published var scanning=false
    @Published var scanWorkers=0
    @Published var cancellingScan=false
    @Published var scanCancelled=false
    @Published var needsRescan=false
    @Published var expandedSections:Set<GroupCategory>=[.review,.duplicates]
    @Published var showArtworks=true
    var modeStates:[WorkMode:ModeState]=[:]
    @Published var copyGate = CopyGate()
    @Published var copyTotal=0
    @Published var copyDone=0
    @Published var copyVerified=0
    @Published var copyErrors=0
    @Published var copyCurrent=""
    var copying: Bool { copyGate.phase != .idle }
    func pauseOrResume() {
        if copyGate.phase == .running { copyGate.pause() } else { copyGate.resume() }
    }
    func cancelCopy() { copyGate.cancel() }
    var copyPhaseLabel: String {
        switch copyGate.phase {
        case .idle: return "Operacja zakończona"
        case .running: return "Kopiowanie i weryfikacja"
        case .pauseRequested: return "Wstrzymywanie po bieżącym pliku…"
        case .paused: return "Wstrzymano"
        case .cancelRequested: return "Anulowanie po bieżącym pliku…"
        }
    }
    func folders(destinationOnly:Bool){
        let panel=NSOpenPanel();panel.canChooseDirectories=true;panel.canChooseFiles=false;panel.allowsMultipleSelection = !destinationOnly && mode == .copy
        if panel.runModal() == .OK {
            if destinationOnly {destination=panel.urls.first?.path ?? ""}
            else {if mode == .clean {roots=[]};for u in panel.urls where !roots.contains(u.path){roots.append(u.path)};invalidateReport()}
        }
    }
    func scan(force:Bool=false){
        guard !busy else{return}
        let id=UUID();scanID=id
        let cancellation=ScanCancellation();scanCancellation=cancellation;scanning=true;cancellingScan=false;scanCancelled=false
        scanProgress=ScanProgress(phase:"discover",done:0,total:0,current:"")
        let previous=force ? [] : (report?.groups.flatMap{$0.tracks} ?? [])
        // Internal Apple Silicon storage is SSD; unknown/external defaults
        // to serial to avoid random seeks on spinning disks.
        let internalOnly = !roots.isEmpty && roots.allSatisfy{path in
            (try? URL(fileURLWithPath:path).resourceValues(forKeys:[.volumeIsInternalKey]).volumeIsInternal) == true
        }
        let j=Job(roots:roots,destination:destination,tracks:previous,workers:scanWorkers==0 ? (internalOnly ? 2 : 1) : scanWorkers)
        let started=Date()
        copyTotal=0;copyDone=0;copyVerified=0;copyErrors=0;copyCurrent=""
        busy=true;status="Skanowanie i dekodowanie kontrolne…";cleanupProgress=nil
        let action=mode == .clean ? "scan-clean" : "scan"
        Task {
            do {
                let receive: @Sendable (ScanProgress)->Void = { [weak self] event in
                    Task { @MainActor in
                        guard let self=self,self.scanID==id,!self.cancellingScan else{return}
                        self.scanProgress=event
                    }
                }
                let r=try await Task.detached(priority:.utility){try engine(action,j,as:Report.self,progress:receive,cancellation:cancellation)}.value
                guard !cancellation.isCancelled else{throw CancellationError()}
                needsRescan=false
                scanProgress=ScanProgress(phase:"complete",done:r.count,total:r.count,current:"",files:r.count,groups:r.groups.count,errors:r.errors.count)
                report=r;initializeSelections(r);selectedGroup=r.groups.first(where:{category($0) == .review})?.id ?? r.groups.first?.id
                status="Przeskanowano \(r.count) plików; grupy: \(r.groups.count); błędy: \(r.errors.count); ręczna kontrola: \(r.groups.filter{$0.kind == "review"}.count). Pominięte techniczne AppleDouble: \(r.ignoredAppleDouble). Cache: \(r.cacheHits ?? 0). Czas: \(String(format:"%.1f",Date().timeIntervalSince(started))) s."
            } catch {
                if cancellation.isCancelled{
                    scanCancelled=true
                    status=report == nil ? "Skanowanie anulowane. Brak kompletnego wyniku." : "Skanowanie anulowane. Zachowano ostatni kompletny wynik i zaznaczenia."
                }else{scanCancelled=true;status="Skanowanie przerwane: "+error.localizedDescription}
            }
            scanID=nil;scanCancellation=nil;scanning=false;cancellingScan=false;busy=false
        }
    }
    func cancelScan(){
        guard scanning,!cancellingScan else{return}
        cancellingScan=true;status="Anulowanie skanowania…";scanCancellation?.cancel()
    }
    func copy(){
        guard !busy,!needsRescan,mode == .copy else {return}
        let ts=report?.groups.flatMap{$0.tracks}.filter{selection.contains($0.path)} ?? []
        guard !ts.isEmpty,!destination.isEmpty else {return}
        let sourceRoots=roots, target=destination
        copyTotal=ts.count;copyDone=0;copyVerified=0;copyErrors=0;copyCurrent=""
        scanProgress=nil;copyGate.start();busy=true;status="Kopiowanie bez zmian danych audio…"
        Task {
            var failures:[String]=[]
            for t in ts {
                while !copyGate.boundary() && copyGate.phase != .cancelRequested {
                    try? await Task.sleep(nanoseconds:150_000_000)
                }
                if copyGate.phase == .cancelRequested {break}
                copyCurrent=t.artist+" – "+t.title
                let j=Job(roots:sourceRoots,destination:target,tracks:[t])
                do {
                    let errors=try await Task.detached(priority:.utility){try engine("copy",j,as:[String].self)}.value
                    if errors.isEmpty {copyVerified+=1} else {copyErrors+=1;failures.append(contentsOf:errors)}
                } catch {copyErrors+=1;failures.append(t.path+": "+error.localizedDescription)}
                copyDone+=1;copyCurrent=""
            }
            let cancelled=copyDone<copyTotal && copyGate.phase == .cancelRequested
            copyGate.finish();busy=false
            if copyVerified>0{markOtherModeStale()}
            status=(cancelled ? "Anulowano. " : "Zakończono. ")+"Sprawdzono \(copyDone)/\(copyTotal); poprawne (w tym już obecne): \(copyVerified); błędy: \(copyErrors). Źródła bez zmian."
            if !failures.isEmpty {status+="\n"+failures.joined(separator:"\n")}
        }
    }
    var omittedGroups:Int {(report?.groups ?? []).filter{g in !g.tracks.contains{selection.contains($0.path)}}.count}
    var unresolvedGroups:Int {(report?.groups ?? []).filter{g in category(g) == .review && !g.tracks.contains{selection.contains($0.path)}}.count}
    var groups:[Group]{(report?.groups ?? []).filter{g in (!reviewsOnly || category(g) == .review) && (filter.isEmpty || g.tracks.contains{($0.displayTitle+" "+$0.artist+" "+$0.title+" "+$0.path).localizedCaseInsensitiveContains(filter)})}}
    func select(_ t:Track,in g:Group,value:Bool) {
        guard !busy,t.integrity=="verified" else{return}
        if mode == .clean {
            guard cleanEligible(g) else{return}
            if value {
                if g.kind=="exact" || g.kind=="quality" {for other in g.tracks{selection.remove(other.path)}}
                selection.insert(t.path)
            }else{selection.remove(t.path)}
            cleanupEnabled.remove(g.id)
            if autoClean(g) && validKeep(g) {cleanupEnabled.insert(g.id)}
        } else {
            if value {if g.kind=="exact" || g.kind=="quality" || g.kind=="full" {for other in g.tracks {selection.remove(other.path)}};selection.insert(t.path)}
            else {selection.remove(t.path)}
            let selected=Set(g.tracks.map(\.path)).intersection(selection)
            if !selected.isEmpty{savedChoices[g.id]=selected}
        }
    }
}
@MainActor struct LibraryView: View {
    @StateObject var m=Model(); @State private var confirm=false
    @State private var confirmClean=false
    @State private var confirmUndo=false
    @State private var confirmTrashUndo=false
    @State private var permanentText=""
    @State private var showStatusDetails=false
    @StateObject private var comparison=ComparisonWindow()
    private var showArtworks:Bool {m.showArtworks}
    func openComparison(_ group:Group,initial:String?){
        let openedMode=m.mode
        let request=SpectrumRequest(tracks:group.tracks,roots:m.roots,initial:initial,chosen:m.selection,showArt:showArtworks,cleaning:openedMode == .clean)
        comparison.present(request){path,displayed in
            guard !m.busy,m.mode == openedMode,let live=m.report?.groups.first(where:{$0.id==group.id}),
                  live.tracks.map(\.fileSHA)==group.tracks.map(\.fileSHA),
                  live.tracks.map(\.path)==group.tracks.map(\.path),
                  let chosen=live.tracks.first(where:{$0.path==path&&$0.integrity=="verified"}) else{return false}
            if m.mode == .clean && !m.cleanEligible(live){return false}
            for p in displayed{m.selection.remove(p)}
            m.select(chosen,in:live,value:true)
            return true
        }
    }
    func expanded(_ cat:GroupCategory)->Binding<Bool>{
        Binding(get:{m.expandedSections.contains(cat)},set:{if $0{m.expandedSections.insert(cat)}else{m.expandedSections.remove(cat)}})
    }
    func setExpanded(_ value:Bool){m.expandedSections=value ? Set(GroupCategory.allCases):[]}
    @ViewBuilder func scanBanner(_ p:ScanProgress)->some View{
        VStack(alignment:.leading,spacing:8){
            HStack{
                Image(systemName:m.scanCancelled ? "stop.circle" : m.scanning ? "waveform.path" : "checkmark.circle.fill")
                    .font(.title2).foregroundStyle(m.scanCancelled ? Color.orange : m.scanning ? Color.accentColor : Color.green)
                VStack(alignment:.leading,spacing:3){
                    Text(m.cancellingScan ? "Anulowanie analizy…" : m.scanCancelled ? "Analiza przerwana" : p.title).font(.headline)
                    if !p.current.isEmpty{Text(URL(fileURLWithPath:p.current).lastPathComponent).font(.caption).lineLimit(1).truncationMode(.middle)}
                }
                Spacer()
                Text(p.countLabel).monospacedDigit().font(.callout)
                if m.scanning{
                    Button{m.cancelScan()}label:{Label("Anuluj analizę",systemImage:"stop.fill")}
                        .buttonStyle(.bordered).tint(.red).disabled(m.cancellingScan)
                }
            }
            if p.determinate{ProgressView(value:Double(p.done),total:Double(max(1,p.total)))}
            else if m.scanning && !m.cancellingScan{ProgressView().progressViewStyle(.linear)}
            else{ProgressView(value:0,total:1)}
            HStack{
                Text("Pliki: \(p.files ?? 0)")
                if let groups=p.groups,p.phase=="compare" || p.phase=="complete"{Text("Grupy: \(groups)")}else{Text("Grupy: —")}
                Text("Błędy odczytu: \(p.errors ?? 0)")
                Spacer()
                if m.scanning && m.report != nil{Text("Ostatni kompletny wynik zachowany")}
            }.font(.caption).foregroundStyle(.secondary)
        }.panelStyle(selected:m.scanning)
    }
    func nextReview(after g:Group){
        let candidates=m.groups.filter{m.category($0) == .review && !m.isIncluded($0)}
        if let n=candidates.first(where:{$0.id != g.id}){m.selectedGroup=n.id}
    }
    var body: some View {
        VStack(alignment:.leading,spacing:12){
            HStack(spacing:10){
                Image(nsImage:NSApp.applicationIconImage).resizable().frame(width:36,height:36)
                VStack(alignment:.leading,spacing:2){
                    Text("FLAC Library Manager").font(.title2.bold())
                    Text("Biblioteka audio • bez zmian danych PCM").font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Text("R12 • TEST").font(.caption.monospaced()).foregroundStyle(.secondary)
            }
            Picker("Tryb pracy",selection:Binding(get:{m.mode},set:{m.changeMode($0)})){
                Text("Kopiowanie do MASTER").tag(WorkMode.copy)
                Text("Usuwanie duplikatów").tag(WorkMode.clean)
            }.pickerStyle(.segmented).labelsHidden().controlSize(.large).disabled(m.busy)
            HStack(alignment:.top){
                VStack(alignment:.leading){
                    Label(m.mode == .copy ? "Źródła (tylko odczyt)" : "Folder do uporządkowania",systemImage:"folder").font(.headline)
                    ScrollView {ForEach(m.roots,id:\.self){r in
                        HStack{Image(systemName:"folder.fill").foregroundStyle(.blue);Text(r).lineLimit(1).truncationMode(.middle);Spacer();Button("Usuń z listy"){m.roots.removeAll{$0==r};m.invalidateReport()}.buttonStyle(.borderless)}
                    }}
                    Button(m.mode == .copy ? "Dodaj foldery…" : "Wybierz folder…"){m.folders(destinationOnly:false)}
                }.frame(maxWidth:.infinity,alignment:.leading).panelStyle()
                
                if m.mode == .copy{
                    VStack(alignment:.leading){
                        Label("MASTER",systemImage:"externaldrive").font(.headline);Text(m.destination.isEmpty ? "Nie wybrano" : m.destination).lineLimit(2)
                        Button("Wybierz folder…"){m.folders(destinationOnly:true)}
                    }.frame(maxWidth:.infinity,alignment:.leading).panelStyle()
                }else{
                    VStack(alignment:.leading,spacing:6){
                        Text("Sposób usuwania").font(.headline)
                        Picker("Sposób",selection:$m.removalMethod){ForEach(RemovalMethod.allCases){v in Text(v.rawValue).tag(v)}}.labelsHidden()
                        Text("Tylko pliki bezpośrednio w folderze. Podfoldery i ostatnie kopie są chronione.").font(.caption).foregroundStyle(.secondary)
                        HStack{
                            Button("Przywróć z kwarantanny…"){confirmUndo=true}
                            Button("Przywróć z Kosza…"){confirmTrashUndo=true}
                            Button("Wskaż folder z Kosza…"){m.chooseTrashBatch()}
                        }.disabled(m.roots.count != 1)
                        HStack{
                            Button("Otwórz kwarantannę"){m.openQuarantine()}
                            Button("Otwórz Kosz"){m.openTrash()}
                        }.disabled(m.roots.count != 1)
                    }.frame(maxWidth:.infinity,alignment:.leading).panelStyle()
                }
            }.frame(height:m.mode == .copy ? CGFloat(76 + min(3,max(1,m.roots.count))*20) : 142).disabled(m.busy)
            if let p=m.scanProgress,m.scanning {scanBanner(p)}
            if m.needsRescan{Label("Wynik zapisany w sesji. Zawartość źródeł mogła się zmienić — przeskanuj ponownie przed operacją.",systemImage:"exclamationmark.triangle.fill").font(.caption).foregroundStyle(.orange)}
            HStack {
                Button{m.scan()}label:{Label("Skanuj",systemImage:"magnifyingglass")}.buttonStyle(.borderedProminent).disabled(m.busy || m.roots.isEmpty)
                Menu{Button("Pełny skan bez cache"){m.scan(force:true)};Picker("Równoległe dekodowanie",selection:$m.scanWorkers){Text("Automatycznie").tag(0);Text("1 – HDD").tag(1);Text("2").tag(2);Text("4 – szybki SSD").tag(4)}}label:{Image(systemName:"gearshape")}.menuStyle(.borderlessButton).fixedSize().disabled(m.busy || m.roots.isEmpty).help("Ustawienia skanowania")
                HStack{Image(systemName:"magnifyingglass").foregroundStyle(.secondary);TextField("Filtruj nagrania",text:$m.filter).textFieldStyle(.plain)}.padding(7).background(.quaternary,in:RoundedRectangle(cornerRadius:7))
                Toggle("Do weryfikacji",isOn:$m.reviewsOnly)
                Toggle("Artworki",isOn:$m.showArtworks)
                Spacer()
                if m.mode == .copy {
                    Text("Wybrano: \(m.selection.count) • pominięte grupy: \(m.omittedGroups)")
                    Button("Kopiuj do MASTER…"){confirm=true}.disabled(m.busy || m.needsRescan || m.destination.isEmpty || m.selection.isEmpty)
                }else{
                    Button(m.removalMethod.action+" (\(m.removeCount))"){permanentText="";confirmClean=true}
                        .tint(.red).disabled(m.busy || m.needsRescan || m.removeCount==0 || !(m.report?.errors.isEmpty ?? false))
                }
            }
            if m.mode == .clean,let r=m.report {
                Text("Pliki: \(r.count) • do usunięcia: \(m.removeCount) • pozostanie: \(r.count-m.removeCount) • rozmiar: \(ByteCountFormatter.string(fromByteCount:m.removeBytes,countStyle:.file))").font(.callout.monospacedDigit())
            }
            if let r=m.report,!r.errors.isEmpty{
                HStack{
                    Image(systemName:"exclamationmark.triangle.fill").foregroundStyle(.orange)
                    Text("Błędy skanowania: \(r.errors.count) • nie wszystkie pliki można uwzględnić").font(.caption.bold())
                    Spacer()
                    Button("Kopiuj raport błędów"){
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(r.errors.joined(separator:"\n"),forType:.string)
                    }.controlSize(.small)
                }
            }
            HSplitView {
                VStack(alignment:.leading,spacing:4){
                    HStack{
                        Button("Zaznacz rozstrzygnięte"){m.bulkSelect(true)}
                        Button("Odznacz wszystkie"){m.bulkSelect(false)}
                    }.buttonStyle(.borderless).font(.caption).disabled(m.busy || m.report==nil)
                    Text("Zaznaczanie obejmuje także ukryte przez filtr.").font(.caption2).foregroundStyle(.secondary)
                    HStack{
                        Button("Rozwiń wszystkie"){setExpanded(true)}
                        Button("Zwiń wszystkie"){setExpanded(false)}
                    }.buttonStyle(.borderless).font(.caption)
                    List(selection:$m.selectedGroup){
                        ForEach(GroupCategory.allCases){cat in
                            let entries=m.groups.filter{m.category($0)==cat}.sorted{($0.tracks.first?.displayTitle ?? "").localizedStandardCompare($1.tracks.first?.displayTitle ?? "") == .orderedAscending}
                            if !entries.isEmpty || !m.reviewsOnly {
                                Section {
                                    if expanded(cat).wrappedValue {
                                        ForEach(entries){g in
                                            HStack(spacing:8){
                                                SelectionMark(state:m.groupMark(g),enabled:!m.busy && m.canToggle(g)){m.toggleGroup(g)}
                                                if showArtworks,let t=g.tracks.first(where:{m.selection.contains($0.path)}) ?? g.tracks.first {
                                                    ArtworkBitmap(track:t,roots:m.roots,side:36)
                                                }
                                                VStack(alignment:.leading,spacing:2){
                                                    Text(g.tracks.first?.displayTitle ?? "").lineLimit(2)
                                                    Text(m.groupSubtitle(g)).font(.caption).foregroundStyle(.secondary)
                                                }
                                            }.padding(.vertical,4).tag(g.id)
                                        }
                                    }
                                } header: {
                                    HStack(spacing:6){
                                        SelectionMark(state:m.sectionMark(cat),enabled:!m.busy && m.canToggleSection(cat)){m.toggleSection(cat)}
                                        Button{
                                            expanded(cat).wrappedValue.toggle()
                                        }label:{
                                            HStack{
                                                Image(systemName:expanded(cat).wrappedValue ? "chevron.down" : "chevron.right")
                                                Text(cat.title).lineLimit(2);Spacer();Text(m.sectionCount(cat))
                                            }.contentShape(Rectangle())
                                        }.buttonStyle(.plain)
                                    }
                                }
                            }
                        }
                    }.listStyle(.inset(alternatesRowBackgrounds:true))
                }.frame(minWidth:300).panelStyle()
                ScrollView {
                    if let g=m.report?.groups.first(where:{$0.id==m.selectedGroup}) {
                        VStack(alignment:.leading,spacing:12){
                            Label(g.tracks.first?.displayTitle ?? "Nagranie",systemImage:"music.note").font(.headline)
                            Text(g.reason).font(.callout).foregroundStyle(.secondary)
                            if m.mode == .clean {
                                if m.cleanEligible(g) {
                                    Toggle("Zatwierdzam zachowanie wybranych kopii i przeniesienie pozostałych",isOn:Binding(get:{m.cleanupEnabled.contains(g.id)},set:{m.approveCleanup(g,$0)}))
                                        .disabled(m.busy || !m.validKeep(g))
                                    if !m.autoClean(g){Text("Różne wersje / niepotwierdzona zgodność: decyzja ręczna.").font(.caption).foregroundStyle(.orange)}
                                }else{Text("Grupa chroniona przed usunięciem").font(.caption.bold()).foregroundStyle(.green)}
                            }else if m.category(g) == .review {
                                Button("Zatwierdź i przejdź dalej"){nextReview(after:g)}.disabled(m.busy || !g.tracks.contains{m.selection.contains($0.path)})
                            }
                            if g.tracks.filter({$0.integrity=="verified"}).count>=2 {
                                Button("Porównaj widma i metadane"){openComparison(g,initial:nil)}.disabled(m.busy)
                            }
                            ForEach(g.tracks){t in
                                VStack(alignment:.leading,spacing:8){
                                    Toggle(isOn:Binding(get:{m.selection.contains(t.path)},set:{m.select(t,in:g,value:$0)})){
                                        VStack(alignment:.leading){
                                            Text(t.artist+" – "+t.title).font(.headline)
                                            if m.mode == .clean {
                                                Text(m.cleanupLabel(t,g)).font(.caption.bold())
                                                    .foregroundStyle(m.cleanupEnabled.contains(g.id) && !m.selection.contains(t.path) ? Color.red : Color.secondary)
                                            }
                                        }
                                    }.disabled(t.integrity != "verified" || m.busy || (m.mode == .clean && !m.cleanEligible(g)))
                                    if g.recommended == t.path {
                                        Text("Rekomendowana kopia • \(g.kind == "exact" ? "identyczne PCM, ranking metadanych i okładki" : g.kind == "quality" ? "porównanie próbek i głębi bitowej" : g.kind == "full" ? "potwierdzony fragment PCM" : "brak dopasowania w R12")").font(.caption).foregroundStyle(.green)
                                    }
                                    Text("Punktacja metadanych: \(t.metadataScore)/11").font(.caption).foregroundStyle(.secondary)
                                    HStack(alignment:.top,spacing:10){
                                        if showArtworks{ArtworkImage(track:t,roots:m.roots,side:76,details:false)}
                                        VStack(alignment:.leading,spacing:5){
                                            Text(t.filename).font(.title3.bold()).textSelection(.enabled).fixedSize(horizontal:false,vertical:true)
                                            Text(t.path).font(.caption).foregroundStyle(.secondary).textSelection(.enabled).fixedSize(horizontal:false,vertical:true)
                                        }.frame(maxWidth:.infinity,alignment:.leading)
                                    }
                                    Button("Widmo"){openComparison(g,initial:t.path)}.disabled(m.busy || t.integrity != "verified")
                                    Text("\(t.duration) • \(t.bits) bit / \(t.rate) Hz • \(t.channels) ch • \(Int(t.bitrate)) kb/s • PCM \(t.pcmRate) kb/s")
                                    Text("\(ByteCountFormatter.string(fromByteCount:t.size,countStyle:.file)) • okładka: \(t.cover ? "\(t.coverWidth)×\(t.coverHeight)" : "brak") • lyrics: \(t.lyrics ? "tak" : "nie") • \(t.integrity)")
                                    Text(t.md5.allSatisfy{$0 == "0"} ? "MD5: brak w pliku (dekodowanie + SHA-256 PCM)" : "MD5: zapisane w STREAMINFO").font(.caption).foregroundStyle(.secondary)
                                    DisclosureGroup("Tagi") {
                                        VStack(alignment:.leading,spacing:4) {
                                            ForEach(t.tags.keys.sorted(),id:\.self){k in
                                                Text(k+": "+(t.tags[k] ?? []).joined(separator:"; "))
                                                    .font(.caption).multilineTextAlignment(.leading)
                                                    .frame(maxWidth:.infinity,alignment:.leading).textSelection(.enabled)
                                            }
                                        }.frame(maxWidth:.infinity,alignment:.leading)
                                    }
                                }.panelStyle(selected:m.selection.contains(t.path))
                            }
                        }.padding()
                    }else{VStack(spacing:8){Image(systemName:"music.note.list").font(.system(size:36)).foregroundStyle(.secondary);Text(m.scanning ? "Analiza w toku…" : "Wybierz grupę nagrań").font(.headline);Text("Szczegóły pojawią się w tym panelu.").font(.caption).foregroundStyle(.secondary)}.frame(maxWidth:.infinity,minHeight:180)}
                }.id(m.selectedGroup).frame(minWidth:440).panelStyle()
            }.frame(maxHeight:.infinity).layoutPriority(1).disabled(m.scanning)
            if let p=m.cleanupProgress {
                VStack(alignment:.leading,spacing:4){
                    Text(p.phase=="compare" ? "Weryfikacja planu usuwania" : "Przenoszenie do kwarantanny").font(.headline)
                    ProgressView(value:Double(p.done),total:Double(max(1,p.total)))
                    Text("\(p.done)/\(p.total) • "+URL(fileURLWithPath:p.current).lastPathComponent).font(.caption).lineLimit(1)
                }
            }else if m.copyTotal > 0 {
                VStack(alignment:.leading,spacing:5) {
                    HStack {
                        Text(m.copyPhaseLabel).font(.headline)
                        Spacer()
                        Text("\(m.copyDone)/\(m.copyTotal) • \(Int(Double(m.copyDone)/Double(m.copyTotal)*100))%").monospacedDigit()
                        if m.copying {
                            Button(m.copyGate.phase == .running ? "Wstrzymaj" : "Wznów"){m.pauseOrResume()}
                                .disabled(m.copyGate.phase == .cancelRequested)
                            Button("Anuluj",role:.cancel){m.cancelCopy()}
                                .disabled(m.copyGate.phase == .cancelRequested)
                        }
                    }
                    ProgressView(value:Double(m.copyDone),total:Double(m.copyTotal))
                    if !m.copyCurrent.isEmpty { Text(m.copyCurrent).font(.caption).lineLimit(1) }
                    Text("Poprawne: \(m.copyVerified) • błędy: \(m.copyErrors) • pauza i anulowanie po bieżącym pliku").font(.caption).foregroundStyle(.secondary)
                }.padding(8)
            } else if m.busy && !m.scanning {ProgressView().progressViewStyle(.linear)}
            HStack(spacing:8){
                Image(systemName:m.scanCancelled ? "stop.circle" : m.report == nil ? "info.circle" : "checkmark.circle")
                    .foregroundStyle(m.scanCancelled ? Color.orange : Color.secondary)
                Text(m.status).font(.caption).lineLimit(1).truncationMode(.tail).textSelection(.enabled)
                Spacer(minLength:4)
                Button{showStatusDetails.toggle()}label:{Label("Raport",systemImage:"info.circle")}.buttonStyle(.borderless)
                    .popover(isPresented:$showStatusDetails){
                        ScrollView{
                            VStack(alignment:.leading,spacing:10){
                                Text("Raport operacji").font(.headline)
                                Text(m.status).textSelection(.enabled)
                                if let r=m.report,!r.errors.isEmpty{ForEach(Array(r.errors.enumerated()),id:\.offset){_,e in Text(e).font(.caption).textSelection(.enabled)}}
                            }.frame(maxWidth:.infinity,alignment:.leading).padding(14)
                        }.frame(width:520,height:240)
                    }
            }.frame(height:24)
        }.padding(16).background(Color(nsColor:.windowBackgroundColor)).frame(minWidth:980,minHeight:650).confirmationDialog("Kopiowanie do MASTER",isPresented:$confirm){
            if m.omittedGroups > 0 || (m.report?.errors.count ?? 0)>0 {
                Button("Kopiuj mimo pominiętych grup lub błędów"){m.copy()}
                Button("Przejdź do weryfikacji"){m.reviewsOnly=true;m.expandedSections.insert(.review);m.selectedGroup=m.groups.first(where:{g in !g.tracks.contains{m.selection.contains($0.path)}})?.id}
            } else {Button("Kopiuj"){m.copy()}}
            Button("Anuluj",role:.cancel){}
        } message:{
            Text("Wybrano \(m.selection.count) plików. Bez wyboru: \(m.omittedGroups) grup, w tym \(m.unresolvedGroups) wymagających decyzji. Błędy skanowania: \(m.report?.errors.count ?? 0). Źródła pozostaną nienaruszone.")
        }
        .sheet(isPresented:$confirmClean){
            VStack(alignment:.leading,spacing:12){
                Text("Potwierdzenie porządkowania folderu").font(.title2.bold())
                Text(m.roots.first ?? "").textSelection(.enabled)
                Text("Do przeniesienia: \(m.removeCount) plików • \(ByteCountFormatter.string(fromByteCount:m.removeBytes,countStyle:.file))")
                Text("Najpierw wszystkie wskazane kopie trafią do kwarantanny. Jeśli weryfikacja się nie powiedzie, nie nastąpi dalsze usuwanie.")
                Text("Tryb: "+m.removalMethod.rawValue).font(.headline)
                if m.removalMethod == .permanent{
                    Text("Operacja nieodwracalna. Wpisz USUŃ, aby potwierdzić.").foregroundStyle(.red)
                    TextField("USUŃ",text:$permanentText)
                }
                if m.removalMethod == .trash{
                    Text("W razie braku obsługi Kosza kopie pozostaną w kwarantannie. Aby przywrócić, użyj „Przywróć z Kosza” lub wskaż katalog operacji.").font(.caption)
                }
                HStack{
                    Button("Anuluj"){confirmClean=false}
                    Spacer()
                    Button("Potwierdź"){confirmClean=false;m.runCleanup()}.tint(.red)
                        .disabled(m.removalMethod == .permanent && permanentText != "USUŃ")
                }
            }.padding(24).frame(width:520)
        }
        .confirmationDialog("Przywrócić ostatnią kwarantannę w wybranym folderze?",isPresented:$confirmUndo){
            Button("Przywróć"){m.runUndo()}
            Button("Anuluj",role:.cancel){}
        }message:{Text("Istniejące pliki nie zostaną nadpisane.")}
        .confirmationDialog("Przywrócić ostatnią operację z Kosza?",isPresented:$confirmTrashUndo){
            Button("Przywróć"){m.runUndo(fromTrash:true)}
            Button("Anuluj",role:.cancel){}
        }message:{Text("Aplikacja zweryfikuje raport i sumy SHA-256. Istniejące pliki nie zostaną nadpisane.")}
    }
}
@main @MainActor struct LibraryApp: App {
    init() {
        let args=ProcessInfo.processInfo.arguments
        if args.count==4 && args[1]=="--smoke-test" {
            do {
                try verifyCopyGate()
                let recorder=ScanRecorder()
                let r=try engine("scan",Job(roots:[args[2]],destination:args[3],tracks:[]),as:Report.self,progress:{recorder.append($0)})
                let events=recorder.snapshot()
                guard events.first?.phase=="discover",events.contains(where:{$0.phase=="verify"&&$0.total==2}),events.contains(where:{$0.phase=="compare"}),events.last?.phase=="complete",events.last?.done==2 else{throw EngineError(message:"Scan progress IPC regression")}
                print("Scan progress IPC smoke PASS")
                guard r.count==2,r.errors.isEmpty,r.groups.count==1,r.groups[0].kind=="exact",let chosen=r.groups[0].tracks.first(where:{$0.path==r.groups[0].recommended}) else {throw EngineError(message:"Smoke scan failed")}
                let spectra=try engine("spectrum",Job(roots:[args[2]],destination:"",tracks:r.groups[0].tracks),as:SpectrumResponse.self)
                guard spectra.error.isEmpty,spectra.plots.count==2,spectra.plots[0].png==spectra.plots[1].png,NSImage(data:spectra.plots[0].png) != nil else {throw EngineError(message:"Spectrum smoke failed: "+spectra.error)}
                let pair=SpectrumRequest(tracks:r.groups[0].tracks,roots:[args[2]],initial:nil,chosen:[],showArt:true)
                let single=SpectrumRequest(tracks:r.groups[0].tracks,roots:[args[2]],initial:chosen.path,chosen:[],showArt:true)
                guard initialSpectrumPaths(pair).count==2,initialSpectrumPaths(single)==[chosen.path] else{throw EngineError(message:"Single/pair routing regression")}
                let image=try engine("artwork",Job(roots:[args[2]],destination:"",tracks:[chosen]),as:ArtworkResponse.self)
                let thumb=try renderArtwork(image,pixels:96)
                guard image.width==48,image.height==32,image.format=="png",let png=thumb.png,NSImage(data:png) != nil else{throw EngineError(message:"Artwork preview regression")}
                print("Native artwork and comparison routing smoke PASS")
                print("Native spectrogram smoke PASS")
                let failures=try engine("copy",Job(roots:[args[2]],destination:args[3],tracks:[chosen]),as:[String].self)
                guard failures.isEmpty else {throw EngineError(message:failures.joined(separator:"; "))}
                try verifyCleanupSelection(r)
                try verifySessionMemory(r,root:args[2],destination:args[3])
                try verifyScanCancellation(root:args[2])
                let other=r.groups[0].tracks.filter{$0.path != chosen.path}
                let cleanupJob=Job(roots:[args[2]],destination:"",tracks:[],cleanup:[CleanupPlan(keep:[chosen],remove:other,manual:false)])
                let staged=try engine("clean-stage",cleanupJob,as:CleanupResult.self)
                guard staged.errors.isEmpty,staged.done==1,!FileManager.default.fileExists(atPath:other[0].path),FileManager.default.fileExists(atPath:chosen.path) else{throw EngineError(message:"Cleanup smoke failed: "+staged.errors.joined(separator:"; "))}
                let undoJob=Job(roots:[args[2]],destination:"",tracks:[],batch:staged.batch)
                let restored=try engine("clean-undo",undoJob,as:CleanupResult.self)
                guard restored.errors.isEmpty,restored.done==1,FileManager.default.fileExists(atPath:other[0].path) else{throw EngineError(message:"Cleanup undo smoke failed")}
                let rescanned=try engine("scan-clean",Job(roots:[args[2]],destination:"",tracks:[]),as:Report.self)
                guard rescanned.count==2,Set(rescanned.groups.flatMap{$0.tracks}.map(\.fileSHA))==Set(r.groups.flatMap{$0.tracks}.map(\.fileSHA)) else{throw EngineError(message:"Cleanup restore hash regression")}
                print("Native cleanup quarantine and restore smoke PASS")
                print("Native application engine smoke PASS");exit(0)
            } catch {print(error.localizedDescription);exit(1)}
        }
    }
    var body: some Scene {WindowGroup{LibraryView()}}
}
