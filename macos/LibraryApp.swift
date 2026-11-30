import SwiftUI
import AppKit
import Foundation

struct Track: Codable, Identifiable, Sendable {
    var id: String { path }
    let path: String, root: String, size: Int64, modified: Int64
    let rate: Int, bits: Int, channels: Int, samples: UInt64, seconds: Double, bitrate: Double, pcmRate: Int
    let md5: String, audioSHA: String, pcmSHA: String, fileSHA: String
    let tags: [String: [String]], cover: Bool, coverWidth: UInt32, coverHeight: UInt32, lyrics: Bool, integrity: String
    var title: String { tags["TITLE"]?.first ?? URL(fileURLWithPath:path).lastPathComponent }
    var artist: String { tags["ARTIST"]?.joined(separator:", ") ?? "" }
    var duration: String { String(format:"%d:%02d",Int(seconds)/60,Int(seconds)%60) }
}
struct Group: Codable, Identifiable, Sendable {
    var id: String { tracks.first?.path ?? "" }
    let tracks: [Track], kind: String, reason: String, recommended: String?
}
struct Report: Codable, Sendable { let groups: [Group], errors: [String], count: Int }
struct Job: Codable, Sendable { let roots: [String], destination: String, tracks: [Track] }
struct EngineError: LocalizedError { let message: String; var errorDescription: String? { message } }
func engine<T: Decodable & Sendable>(_ action: String, _ job: Job, as type: T.Type) throws -> T {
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
    process.standardInput=ih; process.standardOutput=oh; process.standardError=FileHandle.nullDevice
    try process.run(); process.waitUntilExit()
    guard process.terminationStatus==0 else { throw EngineError(message:"Silnik zakończył pracę błędem \(process.terminationStatus)") }
    return try JSONDecoder().decode(type,from:Data(contentsOf:output))
}
@MainActor final class Model: ObservableObject {
    @Published var roots:[String]=[]
    @Published var destination=""
    @Published var report:Report?
    @Published var selection=Set<String>()
    @Published var busy=false
    @Published var status="Wskaż foldery źródłowe."
    @Published var filter=""
    @Published var selectedGroup:String?
    @Published var reviewsOnly=false
    func folders(destinationOnly:Bool){
        let panel=NSOpenPanel();panel.canChooseDirectories=true;panel.canChooseFiles=false;panel.allowsMultipleSelection = !destinationOnly
        if panel.runModal() == .OK {
            if destinationOnly {destination=panel.urls.first?.path ?? ""}
            else {for u in panel.urls where !roots.contains(u.path){roots.append(u.path)};report=nil;selection=[];selectedGroup=nil}
        }
    }
    func scan(){
        let j=Job(roots:roots,destination:destination,tracks:[])
        busy=true;status="Skanowanie i dekodowanie kontrolne…";report=nil;selection=[];selectedGroup=nil
        Task {
            do {
                let r=try await Task.detached(priority:.utility){try engine("scan",j,as:Report.self)}.value
                report=r;selection=Set(r.groups.compactMap{$0.recommended});selectedGroup=r.groups.first?.id
                status="Przeskanowano \(r.count) plików; grupy: \(r.groups.count); błędy: \(r.errors.count); ręczna kontrola: \(r.groups.filter{$0.kind == "review"}.count)."
            } catch {status=error.localizedDescription}
            busy=false
        }
    }
    func copy(){
        let ts=report?.groups.flatMap{$0.tracks}.filter{selection.contains($0.path)} ?? []
        let j=Job(roots:roots,destination:destination,tracks:ts)
        busy=true;status="Kopiowanie bez zmian danych audio…"
        Task {
            do {
                let failures=try await Task.detached(priority:.utility){try engine("copy",j,as:[String].self)}.value
                status=failures.isEmpty ? "Kopiowanie zakończone. Zweryfikowane pliki w MASTER: \(ts.count) (łącznie z identycznymi już obecnymi)." : "Kopiowanie nie w pełni zakończone:\n"+failures.joined(separator:"\n")
            }catch{status=error.localizedDescription}
            busy=false
        }
    }
    var groups:[Group]{(report?.groups ?? []).filter{g in (!reviewsOnly || g.kind=="review") && (filter.isEmpty || g.tracks.contains{($0.artist+" "+$0.title+" "+$0.path).localizedCaseInsensitiveContains(filter)})}}
    func select(_ t:Track,in g:Group,value:Bool) {
        if value {if g.kind=="exact" {for other in g.tracks {selection.remove(other.path)}};selection.insert(t.path)}
        else {selection.remove(t.path)}
    }
}
@MainActor struct LibraryView: View {
    @StateObject var m=Model(); @State private var confirm=false
    var body: some View {
        VStack(alignment:.leading,spacing:12){
            HStack {Text("FLAC Library Manager").font(.title2.bold());Spacer();Text("R1 • TEST • Copy only").foregroundStyle(.secondary)}
            HStack(alignment:.top){
                VStack(alignment:.leading){
                    Text("Źródła (tylko odczyt)").font(.headline)
                    ScrollView {ForEach(m.roots,id:\.self){r in
                        HStack{Text(r).lineLimit(1).truncationMode(.middle);Spacer();Button("Usuń z listy"){m.roots.removeAll{$0==r};m.report=nil;m.selection=[]}.buttonStyle(.borderless)}
                    }}
                    Button("Dodaj foldery…"){m.folders(destinationOnly:false)}
                }.frame(maxWidth:.infinity)
                Divider()
                VStack(alignment:.leading){
                    Text("MASTER").font(.headline);Text(m.destination.isEmpty ? "Nie wybrano" : m.destination).lineLimit(2)
                    Button("Wybierz folder…"){m.folders(destinationOnly:true)}
                }.frame(maxWidth:.infinity,alignment:.leading)
            }.frame(height:135).disabled(m.busy)
            HStack {
                Button("Skanuj"){m.scan()}.disabled(m.busy || m.roots.isEmpty)
                TextField("Filtruj nagrania",text:$m.filter)
                Toggle("Do weryfikacji",isOn:$m.reviewsOnly)
                Spacer();Text("Wybrano: \(m.selection.count)")
                Button("Kopiuj do MASTER…"){confirm=true}.disabled(m.busy || m.destination.isEmpty || m.selection.isEmpty)
            }
            HSplitView {
                List(m.groups,selection:$m.selectedGroup){g in
                    VStack(alignment:.leading){
                        Text(g.tracks.first?.title ?? "").lineLimit(2)
                        Text("\(g.tracks.count) • \(g.kind)").font(.caption).foregroundStyle(.secondary)
                    }.tag(g.id)
                }.frame(minWidth:220)
                ScrollView {
                    if let g=m.report?.groups.first(where:{$0.id==m.selectedGroup}) {
                        VStack(alignment:.leading,spacing:12){
                            Text(g.reason).font(.callout)
                            ForEach(g.tracks){t in
                                VStack(alignment:.leading,spacing:4){
                                    Toggle(isOn:Binding(get:{m.selection.contains(t.path)},set:{m.select(t,in:g,value:$0)})){
                                        Text(t.artist+" – "+t.title).font(.headline)
                                    }.disabled(t.integrity != "verified" || m.busy)
                                    Text(t.path).font(.caption).textSelection(.enabled)
                                    Text("\(t.duration) • \(t.bits) bit / \(t.rate) Hz • \(t.channels) ch • \(Int(t.bitrate)) kb/s • PCM \(t.pcmRate) kb/s")
                                    Text("\(ByteCountFormatter.string(fromByteCount:t.size,countStyle:.file)) • okładka: \(t.cover ? "\(t.coverWidth)×\(t.coverHeight) (deklarowane)" : "brak") • lyrics: \(t.lyrics ? "tak" : "nie") • \(t.integrity)")
                                    Text(t.md5.allSatisfy{$0 == "0"} ? "MD5: brak w pliku (dekodowanie + SHA-256 PCM)" : "MD5: zapisane w STREAMINFO").font(.caption).foregroundStyle(.secondary)
                                    DisclosureGroup("Tagi"){ForEach(t.tags.keys.sorted(),id:\.self){k in Text(k+": "+(t.tags[k] ?? []).joined(separator:"; ")).font(.caption).textSelection(.enabled)}}
                                    Divider()
                                }
                            }
                        }.padding()
                    }else{Text("Wybierz grupę nagrań").foregroundStyle(.secondary).padding()}
                }.frame(minWidth:480)
            }
            if m.busy {ProgressView().controlSize(.small)}
            ScrollView {
                Text(m.status).font(.caption).textSelection(.enabled)
                if let r=m.report,!r.errors.isEmpty{DisclosureGroup("Błędy skanowania"){ForEach(Array(r.errors.enumerated()),id:\.offset){_,e in Text(e).font(.caption)}}}
            }.frame(maxHeight:90)
            Text("R1: dopasowanie PCM/tagi/ISRC. Różne nagrania wymagają decyzji ręcznej. Brak oceny autentycznego Hi-Res.").font(.caption).foregroundStyle(.secondary)
        }.padding(16).frame(minWidth:900,minHeight:580).confirmationDialog("Kopiować wybrane pliki? Źródła pozostaną nienaruszone.",isPresented:$confirm){Button("Kopiuj"){m.copy()};Button("Anuluj",role:.cancel){}}
    }
}
@main @MainActor struct LibraryApp: App {
    init() {
        let args=ProcessInfo.processInfo.arguments
        if args.count==4 && args[1]=="--smoke-test" {
            do {
                let r=try engine("scan",Job(roots:[args[2]],destination:args[3],tracks:[]),as:Report.self)
                guard r.count==2,r.errors.isEmpty,r.groups.count==1,r.groups[0].kind=="exact",let chosen=r.groups[0].tracks.first(where:{$0.path==r.groups[0].recommended}) else {throw EngineError(message:"Smoke scan failed")}
                let failures=try engine("copy",Job(roots:[args[2]],destination:args[3],tracks:[chosen]),as:[String].self)
                guard failures.isEmpty else {throw EngineError(message:failures.joined(separator:"; "))}
                print("Native application engine smoke PASS");exit(0)
            } catch {print(error.localizedDescription);exit(1)}
        }
    }
    var body: some Scene {WindowGroup{LibraryView()}}
}
