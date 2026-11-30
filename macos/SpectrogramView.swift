import SwiftUI
import AppKit

struct SpectrumPlot: Decodable, Sendable {
    let path: String, png: Data, seconds: Double, rate: Int
}
struct SpectrumResponse: Decodable, Sendable {
    let plots: [SpectrumPlot], seconds: Double, hz: Double, error: String
}
struct SpectrumRequest: Identifiable {
    let id=UUID()
    let tracks:[Track]
    let roots:[String]
    let initial:String?
    let chosen:Set<String>
    let showArt:Bool
    var cleaning:Bool=false
    var single:Bool {initial != nil}
}
enum ComparisonTab:String,CaseIterable,Identifiable {
    case spectrum="Widma", tagsA="Tagi A", tagsB="Tagi B", differences="Porównanie tagów", artwork="Artwork"
    var id:String{rawValue}
}
func initialSpectrumPaths(_ request:SpectrumRequest)->[String]{
    let valid=request.tracks.filter{$0.integrity=="verified"}
    if let p=request.initial{return valid.contains(where:{$0.path==p}) ? [p] : []}
    return Array(valid.prefix(2).map(\.path))
}
@MainActor final class ComparisonWindow:NSObject,ObservableObject,NSWindowDelegate {
    private var window:NSWindow?
    func present(_ request:SpectrumRequest,choose:@escaping(String,[String])->Bool){
        window?.close()
        let frame=NSScreen.main?.visibleFrame ?? NSRect(x:0,y:0,width:1280,height:800)
        let size=NSSize(width:min(1320,frame.width-40),height:min(820,frame.height-40))
        let w=NSWindow(contentRect:NSRect(origin:.zero,size:size),styleMask:[.titled,.closable,.miniaturizable,.resizable],backing:.buffered,defer:false)
        w.title=request.single ? "Spektrogram pliku" : "Porównanie widm i metadanych"
        w.isReleasedWhenClosed=false
        w.contentMinSize=NSSize(width:min(760,size.width),height:min(480,size.height))
        w.contentViewController=NSHostingController(rootView:SpectrogramView(request:request,choose:choose,close:{[weak w] in w?.close()}))
        w.setContentSize(size);w.center();w.delegate=self;window=w;w.makeKeyAndOrderFront(nil)
    }
    func windowWillClose(_ notification:Notification){if (notification.object as? NSWindow) === window{window=nil}}
}
@MainActor struct SpectrogramView: View {
    let request:SpectrumRequest
    let choose:(String,[String])->Bool
    let close:()->Void
    @State private var left:String
    @State private var right:String
    @State private var selected:String
    @State private var tab:ComparisonTab = .spectrum
    @State private var vertical=false
    @State private var onlyDifferences=false
    @State private var loading=false
    @State private var result:SpectrumResponse?
    @State private var failure=""
    @State private var selectionFailure=""
    @State private var requestID=UUID()
    init(request:SpectrumRequest,choose:@escaping(String,[String])->Bool,close:@escaping()->Void){
        self.request=request;self.choose=choose;self.close=close
        let paths=initialSpectrumPaths(request)
        _left=State(initialValue:paths.first ?? "")
        _right=State(initialValue:paths.count>1 ? paths[1] : "")
        _selected=State(initialValue:paths.first(where:{request.chosen.contains($0)}) ?? "")
    }
    var candidates:[Track]{request.tracks.filter{$0.integrity=="verified"}}
    var displayed:[Track]{[left,right].compactMap{p in candidates.first(where:{$0.path==p})}}
    var tabs:[ComparisonTab]{displayed.count==2 ? ComparisonTab.allCases : [.spectrum,.tagsA,.artwork]}
    var body:some View{
        VStack(alignment:.leading,spacing:10){
            HStack{
                Text(request.single ? "Spektrogram i metadane" : "Porównanie nagrań").font(.title2.bold())
                Spacer()
                Button("Zamknij"){close()}
            }
            if !request.single{
                HStack{
                    Picker("Plik A",selection:$left){
                        ForEach(candidates){t in Text(t.filename+" • "+t.root).tag(t.path)}
                    }.frame(maxWidth:.infinity)
                    Picker("Plik B",selection:$right){
                        ForEach(candidates.filter{$0.path != left}){t in Text(t.filename+" • "+t.root).tag(t.path)}
                    }.frame(maxWidth:.infinity)
                    Button("Generuj widma"){generate()}.disabled(loading || displayed.count != 2)
                }.disabled(loading)
                .onChange(of:left){_,new in
                    if right==new{right=candidates.first(where:{$0.path != new})?.path ?? ""}
                    resetComparison()
                }
                .onChange(of:right){_,_ in resetComparison()}
            }
            HStack(alignment:.top,spacing:14){
                ForEach(displayed){t in
                    HStack(alignment:.top,spacing:8){
                        if request.showArt{ArtworkImage(track:t,roots:request.roots,side:52)}
                        VStack(alignment:.leading,spacing:3){
                            Text(t.path==left ? "Plik A" : "Plik B").font(.caption.bold())
                            Text(t.filename).font(.headline).lineLimit(2).help(t.filename)
                            Text(t.path).font(.caption2).lineLimit(2).truncationMode(.middle).help(t.path)
                            Text("\(t.bits) bit / \(t.rate) Hz • \(t.duration) • \(Int(t.bitrate)) kb/s • \(ByteCountFormatter.string(fromByteCount:t.size,countStyle:.file))").font(.caption)
                            Text("Punktacja metadanych: \(t.metadataScore)/11").font(.caption2).foregroundStyle(.secondary)
                        }
                    }.frame(maxWidth:.infinity,alignment:.leading)
                }
            }
            Picker("Widok",selection:$tab){ForEach(tabs){t in Text(t.rawValue).tag(t)}}.pickerStyle(.segmented).labelsHidden()
            if tab == .spectrum && displayed.count==2 {
                Toggle("Widma jedno pod drugim",isOn:$vertical).toggleStyle(.switch).controlSize(.small)
            }
            Divider()
            ScrollView {
                VStack(alignment:.leading,spacing:12){
                    switch tab {
                    case .spectrum:spectrumBody
                    case .tagsA:if let t=displayed.first{TagRows(track:t)}
                    case .tagsB:if displayed.count==2{TagRows(track:displayed[1])}
                    case .differences:if displayed.count==2{tagComparison}
                    case .artwork:artworkBody
                    }
                }.frame(maxWidth:.infinity,alignment:.leading).padding(4)
            }.frame(maxWidth:.infinity,maxHeight:.infinity)
            Divider()
            if !selectionFailure.isEmpty{Text(selectionFailure).foregroundStyle(.red).font(.caption)}
            HStack{
                Picker(request.cleaning ? "Zachowaj plik" : "Wybierz do MASTER",selection:$selected){
                    Text("Nie wybrano").tag("")
                    ForEach(displayed){t in Text(t.path==left ? "Plik A" : "Plik B").tag(t.path)}
                }.pickerStyle(.radioGroup)
                Spacer()
                Button("Zatwierdź i wróć do listy"){
                    if choose(selected,displayed.map(\.path)){close()}
                    else{selectionFailure="Lista źródeł została zmieniona lub trwa inna operacja. Zamknij i otwórz porównanie ponownie."}
                }.disabled(selected.isEmpty || !displayed.contains{$0.path==selected})
            }
            Text("Analiza tylko do odczytu. Widmo nie dowodzi autentyczności 24 bit ani jakości masteringu.").font(.caption).foregroundStyle(.secondary)
        }.padding(16).frame(minWidth:680,minHeight:400)
        .onAppear{if result==nil && !loading{generate()}}
        .onDisappear{requestID=UUID()}
    }
    @ViewBuilder var spectrumBody:some View{
        if loading {ProgressView("Dekodowanie i analiza FFT…").progressViewStyle(.linear).frame(maxWidth:.infinity)}
        if !failure.isEmpty{Text(failure).foregroundStyle(.red)}
        if let r=result, r.error.isEmpty{
            if vertical{
                VStack(alignment:.leading,spacing:16){ForEach(r.plots,id:\.path){p in plot(p,r,height:330)}}
            }else{
                HStack(alignment:.top,spacing:14){ForEach(r.plots,id:\.path){p in plot(p,r,height:displayed.count==1 ? 390:320)}}
            }
            Text("FFT 4096 • okno Hann • wspólna skala −100…0 dBFS • szare pole: poza czasem nagrania lub pasmem Nyquista.").font(.caption).foregroundStyle(.secondary)
        }else if !loading{
            Button("Generuj widma"){generate()}.disabled(displayed.isEmpty || (!request.single && displayed.count != 2))
        }
    }
    func plot(_ p:SpectrumPlot,_ r:SpectrumResponse,height:CGFloat)->some View{
        VStack(alignment:.leading,spacing:6){
            Text(candidates.first(where:{$0.path==p.path})?.filename ?? p.path).font(.headline).lineLimit(2)
            HStack(spacing:4){
                VStack{
                    ForEach(Array((0...4).reversed()),id:\.self){i in
                        Text(String(format:"%.1f",r.hz/1000*Double(i)/4)).font(.caption2).monospacedDigit()
                        if i>0{Spacer(minLength:0)}
                    }
                }.frame(width:34)
                if let ns=NSImage(data:p.png){Image(nsImage:ns).resizable().interpolation(.none)}
                else{Text("Błąd obrazu")}
                legend
            }.frame(height:height)
            HStack{
                ForEach(0...4,id:\.self){i in
                    let time=Int(r.seconds*Double(i)/4)
                    Text(String(format:"%d:%02d",time/60,time%60)).font(.caption2).monospacedDigit()
                    if i<4{Spacer(minLength:0)}
                }
            }.padding(.leading,38).padding(.trailing,54)
            Text("Czas [min:s] • częstotliwość [kHz] • poziom [dBFS]").font(.caption).foregroundStyle(.secondary)
        }.frame(maxWidth:.infinity,alignment:.leading)
    }
    var legend:some View{
        HStack(spacing:3){
            LinearGradient(colors:[Color(red:1,green:1,blue:190.0/255),Color(red:1,green:170.0/255,blue:25.0/255),Color(red:230.0/255,green:55.0/255,blue:50.0/255),Color(red:135.0/255,green:30.0/255,blue:155.0/255),Color(red:25.0/255,green:35.0/255,blue:155.0/255),Color(red:30.0/255,green:5.0/255,blue:75.0/255),.black],startPoint:.top,endPoint:.bottom).frame(width:12)
            VStack{
                ForEach([0,-20,-40,-60,-80,-100],id:\.self){db in Text("\(db)").font(.caption2);if db != -100{Spacer(minLength:0)}}
            }.frame(width:34)
        }
    }
    var tagComparison:some View{
        let a=displayed[0],b=displayed[1]
        let keys=Set(a.tags.keys).union(b.tags.keys).sorted().filter{!onlyDifferences || a.tags[$0] != b.tags[$0]}
        return VStack(alignment:.leading,spacing:6){
            Toggle("Tylko różnice",isOn:$onlyDifferences)
            HStack{
                Text("Tag").frame(width:130,alignment:.leading)
                Text("Plik A").frame(maxWidth:.infinity,alignment:.leading)
                Text("Plik B").frame(maxWidth:.infinity,alignment:.leading)
            }.font(.headline)
            Divider()
            ForEach(keys,id:\.self){k in
                HStack(alignment:.top,spacing:10){
                    Text(k).font(.caption.bold()).frame(width:130,alignment:.leading)
                    tagCell(a.tags[k],other:b.tags[k])
                    tagCell(b.tags[k],other:a.tags[k])
                }
                Divider()
            }
            if keys.isEmpty{Text("Brak różnic").foregroundStyle(.secondary)}
            Text("Zielony: dodatkowy tag • pomarańczowy: różna wartość • czerwony: brak.").font(.caption).foregroundStyle(.secondary)
        }
    }
    func tagCell(_ value:[String]?,other:[String]?)->some View{
        Text(value?.joined(separator:"; ") ?? "Brak")
            .font(.callout).foregroundStyle(value==nil ? Color.red : other==nil ? Color.green : value != other ? Color.orange : Color.primary)
            .multilineTextAlignment(.leading).frame(maxWidth:.infinity,alignment:.leading)
            .textSelection(.enabled).fixedSize(horizontal:false,vertical:true)
    }
    var artworkBody:some View{
        HStack(alignment:.top,spacing:18){
            ForEach(displayed){t in
                VStack(alignment:.leading,spacing:8){
                    Text(t.path==left ? "Artwork A" : "Artwork B").font(.headline)
                    ArtworkImage(track:t,roots:request.roots,side:280,details:true)
                }.frame(maxWidth:.infinity,alignment:.leading)
            }
        }
    }
    func resetComparison(){
        requestID=UUID();result=nil;failure="";selected=displayed.first(where:{request.chosen.contains($0.path)})?.path ?? ""
        if !tabs.contains(tab){tab = .spectrum}
    }
    func generate(){
        guard !loading,!displayed.isEmpty,request.single || displayed.count==2 else{return}
        let id=UUID();requestID=id
        let job=Job(roots:request.roots,destination:"",tracks:displayed)
        loading=true;result=nil;failure=""
        Task {
            do{
                let r=try await Task.detached(priority:.utility){try engine("spectrum",job,as:SpectrumResponse.self)}.value
                guard requestID==id else{return}
                if !r.error.isEmpty{failure=r.error}else{result=r}
            }catch{guard requestID==id else{return};failure=error.localizedDescription}
            loading=false
        }
    }
}
@MainActor struct TagRows:View{
    let track:Track
    var body:some View{
        VStack(alignment:.leading,spacing:6){
            HStack{
                Text("Metadane").font(.headline)
                Spacer()
                Button("Kopiuj tagi"){
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(track.tags.keys.sorted().map{ $0+": "+(track.tags[$0] ?? []).joined(separator:"; ") }.joined(separator:"\n"),forType:.string)
                }
            }
            ForEach(track.tags.keys.sorted(),id:\.self){k in
                HStack(alignment:.top,spacing:10){
                    Text(k).font(.caption.bold()).frame(width:130,alignment:.leading)
                    Text((track.tags[k] ?? []).joined(separator:"; ")).font(.callout).multilineTextAlignment(.leading).frame(maxWidth:.infinity,alignment:.leading).textSelection(.enabled).fixedSize(horizontal:false,vertical:true)
                }
                Divider()
            }
        }.frame(maxWidth:.infinity,alignment:.leading)
    }
}
