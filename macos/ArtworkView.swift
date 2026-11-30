import SwiftUI
import AppKit
import ImageIO
import UniformTypeIdentifiers

struct ArtworkResponse: Decodable, Sendable {
    let data:Data?
    let width:Int, height:Int, format:String, error:String
}
struct ArtworkPreview: Sendable {
    let png:Data?
    let width:Int, height:Int, format:String, error:String
    var description:String {
        if png != nil {return "\(width) × \(height) px • \(format.uppercased()) • osadzona w FLAC"}
        return error.isEmpty ? "Brak obsługiwanej okładki JPEG/PNG" : error
    }
}
private final class CachedArtwork {
    let value:ArtworkPreview
    init(_ value:ArtworkPreview){self.value=value}
}
actor ArtworkCache {
    static let shared=ArtworkCache()
    private let cache=NSCache<NSString,CachedArtwork>()
    init(){cache.countLimit=256;cache.totalCostLimit=48*1024*1024}
    func preview(_ track:Track,roots:[String],pixels:Int)->ArtworkPreview {
        let key="\(track.path)|\(track.fileSHA)|\(track.modified)|\(pixels)" as NSString
        if let existing=cache.object(forKey:key){return existing.value}
        if Task.isCancelled{return ArtworkPreview(png:nil,width:0,height:0,format:"",error:"Anulowano")}
        let result:ArtworkPreview
        if !track.cover {
            result=ArtworkPreview(png:nil,width:0,height:0,format:"",error:"Brak okładki")
        } else {
            do {
                let r=try engine("artwork",Job(roots:roots,destination:"",tracks:[track]),as:ArtworkResponse.self)
                result=try renderArtwork(r,pixels:pixels)
            } catch {
                result=ArtworkPreview(png:nil,width:0,height:0,format:"",error:error.localizedDescription)
            }
        }
        let cost=max(1,(result.png?.count ?? 0)+pixels*pixels*4)
        if result.error.isEmpty || !track.cover{cache.setObject(CachedArtwork(result),forKey:key,cost:cost)}
        return result
    }
}
func renderArtwork(_ response:ArtworkResponse,pixels:Int)throws->ArtworkPreview {
    guard response.error.isEmpty,let data=response.data else{
        return ArtworkPreview(png:nil,width:0,height:0,format:"",error:response.error)
    }
    guard pixels>0,pixels<=1600,data.count<=16*1024*1024,response.width>0,response.height>0,
          response.width<=12000,response.height<=12000,response.width*response.height<=64_000_000,
          let source=CGImageSourceCreateWithData(data as CFData,[kCGImageSourceShouldCache:false] as CFDictionary),
          let type=CGImageSourceGetType(source),
          [UTType.jpeg.identifier,UTType.png.identifier].contains(type as String),
          let img=CGImageSourceCreateThumbnailAtIndex(source,0,[
            kCGImageSourceCreateThumbnailFromImageAlways:true,
            kCGImageSourceCreateThumbnailWithTransform:true,
            kCGImageSourceThumbnailMaxPixelSize:pixels,
            kCGImageSourceShouldCacheImmediately:true
          ] as CFDictionary)
    else {throw EngineError(message:"Nie można bezpiecznie odczytać okładki")}
    let buf=NSMutableData()
    guard let dest=CGImageDestinationCreateWithData(buf as CFMutableData,UTType.png.identifier as CFString,1,nil) else{
        throw EngineError(message:"Nie można utworzyć miniatury")
    }
    CGImageDestinationAddImage(dest,img,nil)
    guard CGImageDestinationFinalize(dest) else{throw EngineError(message:"Błąd miniatury")}
    return ArtworkPreview(png:buf as Data,width:response.width,height:response.height,format:response.format,error:"")
}
@MainActor struct ArtworkBitmap:View {
    let track:Track
    let roots:[String]
    let side:CGFloat
    var details=false
    @State private var preview:ArtworkPreview?
    var pixels:Int {min(1400,max(96,Int(side*2)))}
    var key:String {"\(track.path)|\(track.fileSHA)|\(track.modified)|\(pixels)"}
    var body:some View {
        VStack(alignment:.leading,spacing:4){
            ZStack{
                RoundedRectangle(cornerRadius:5).fill(Color.secondary.opacity(0.10))
                if let data=preview?.png,let img=NSImage(data:data){
                    Image(nsImage:img).resizable().scaledToFit()
                } else {
                    Image(systemName:track.cover && preview==nil ? "photo" : "music.note").font(.system(size:min(30,side*0.4))).foregroundStyle(.secondary)
                }
            }.frame(width:side,height:side).clipShape(RoundedRectangle(cornerRadius:5))
            .help(preview?.description ?? "Odczyt okładki")
            if details{Text(preview?.description ?? "Odczyt okładki…").font(.caption).foregroundStyle(.secondary).fixedSize(horizontal:false,vertical:true)}
        }
        .task(id:key){
            preview=nil
            guard !Task.isCancelled else{return}
            let value=await ArtworkCache.shared.preview(track,roots:roots,pixels:pixels)
            if !Task.isCancelled{preview=value}
        }
    }
}
@MainActor struct ArtworkImage:View{
    let track:Track
    let roots:[String]
    let side:CGFloat
    var details=false
    @State private var zoom=false
    var body:some View{
        Button{zoom=true}label:{
            ArtworkBitmap(track:track,roots:roots,side:side,details:details)
        }.buttonStyle(.plain)
        .popover(isPresented:$zoom){
            VStack(alignment:.leading,spacing:8){
                Text(track.filename).font(.headline).fixedSize(horizontal:false,vertical:true)
                ArtworkBitmap(track:track,roots:roots,side:440,details:true)
                Button("Zamknij"){zoom=false}
            }.padding().frame(width:480)
        }
    }
}
