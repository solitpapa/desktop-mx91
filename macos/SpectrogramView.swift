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
}
@MainActor struct SpectrogramView: View {
    let request:SpectrumRequest
    @Environment(\.dismiss) private var dismiss
    @State private var left=""
    @State private var right=""
    @State private var loading=false
    @State private var result:SpectrumResponse?
    @State private var failure=""
    var candidates:[Track]{request.tracks.filter{$0.integrity=="verified"}}
    var body:some View {
        VStack(alignment:.leading,spacing:12) {
            HStack {
                Text("Analizator widma • spektrogram").font(.title2.bold())
                Spacer()
                Button("Zamknij"){dismiss()}.disabled(loading)
            }
            HStack {
                Picker("Plik A",selection:$left){ForEach(candidates){t in Text(t.path).tag(t.path)}}.frame(maxWidth:.infinity)
                if candidates.count>1 {
                    Picker("Plik B",selection:$right){
                        Text("Nie porównuj").tag("")
                        ForEach(candidates){t in Text(t.path).tag(t.path)}
                    }.frame(maxWidth:.infinity)
                }
                Button("Generuj widma"){generate()}.disabled(loading || left.isEmpty || left==right)
            }.disabled(loading)
            if loading {ProgressView("Dekodowanie i analiza FFT…").frame(maxWidth:.infinity)}
            if !failure.isEmpty{Text(failure).foregroundStyle(.red)}
            if let r=result, r.error.isEmpty {
                HStack(alignment:.top,spacing:16){
                    ForEach(r.plots,id:\.path){p in
                        VStack(alignment:.leading,spacing:5){
                            Text(candidates.first(where:{$0.path==p.path})?.displayTitle ?? p.path).font(.headline).lineLimit(2)
                            Text(p.path).font(.caption).lineLimit(2)
                            Text(String(format:"%.1f kHz • %.1f s",Double(p.rate)/1000,p.seconds)).font(.caption)
                            HStack(spacing:4){
                                VStack {
                                    ForEach(Array((0...4).reversed()),id:\.self){i in
                                        Text(String(format:"%.1f",r.hz/1000*Double(i)/4)).font(.caption2).monospacedDigit()
                                        if i>0{Spacer(minLength:0)}
                                    }
                                }.frame(width:36)
                                if let ns=NSImage(data:p.png){
                                    Image(nsImage:ns).resizable().interpolation(.none)
                                } else {Text("Błąd obrazu")}
                            }.frame(height:300)
                            HStack {
                                ForEach(0...4,id:\.self){i in
                                    let time=Int(r.seconds*Double(i)/4)
                                    Text(String(format:"%d:%02d",time/60,time%60)).font(.caption2).monospacedDigit()
                                    if i<4{Spacer(minLength:0)}
                                }
                            }.padding(.leading,40)
                            Text("Czas [min:s] • częstotliwość [kHz]").font(.caption).foregroundStyle(.secondary)
                        }.frame(maxWidth:.infinity,alignment:.leading)
                    }
                    VStack(spacing:5){
                        Text("dBFS").font(.caption)
                        HStack(spacing:4){
                            LinearGradient(colors:[Color(red:1,green:1,blue:190.0/255),Color(red:1,green:170.0/255,blue:25.0/255),Color(red:230.0/255,green:55.0/255,blue:50.0/255),Color(red:135.0/255,green:30.0/255,blue:155.0/255),Color(red:25.0/255,green:35.0/255,blue:155.0/255),Color(red:30.0/255,green:5.0/255,blue:75.0/255),.black],startPoint:.top,endPoint:.bottom).frame(width:16)
                            VStack {ForEach([0,-20,-40,-60,-80,-100],id:\.self){db in Text("\(db)").font(.caption2);if db != -100{Spacer(minLength:0)}}}
                        }.frame(height:300)
                    }
                }
            } else if !loading {
                Text("Wybierz zweryfikowane pliki do porównania.").foregroundStyle(.secondary)
            }
            Spacer(minLength:0)
            Text("FFT 4096 • okno Hann • maksima kanałów i przedziałów czasu • wspólna skala −100…0 dBFS. Szare pole: poza czasem nagrania lub pasmem Nyquista. Widmo nie dowodzi autentyczności 24 bit ani jakości masteringu.").font(.caption).foregroundStyle(.secondary)
        }.padding(18).frame(minWidth:1000,minHeight:470).interactiveDismissDisabled(loading)
            .onAppear {
                left=request.initial ?? candidates.first?.path ?? ""
                right=candidates.first(where:{$0.path != left})?.path ?? ""
                if !left.isEmpty{generate()}
            }
    }
    func generate(){
        guard !loading,left != right,let a=candidates.first(where:{$0.path==left}) else{return}
        var ts=[a];if let b=candidates.first(where:{$0.path==right}){ts.append(b)}
        let job=Job(roots:request.roots,destination:"",tracks:ts)
        loading=true;result=nil;failure=""
        Task {
            do {
                let r=try await Task.detached(priority:.utility){try engine("spectrum",job,as:SpectrumResponse.self)}.value
                if !r.error.isEmpty{failure=r.error}else{result=r}
            }catch{failure=error.localizedDescription}
            loading=false
        }
    }
}
