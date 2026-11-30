import SwiftUI
import Foundation

// Per-window RAM only. No library metadata is written to persistent storage.
@MainActor struct ModeState{
    let roots:[String],destination:String,report:Report?,selection:Set<String>
    let cleanupEnabled:Set<String>,savedChoices:[String:Set<String>],selectedGroup:String?
    let filter:String,reviewsOnly:Bool,showArtworks:Bool,expanded:Set<GroupCategory>
    let status:String,progress:ScanProgress?,cancelled:Bool,method:RemovalMethod
    var stale:Bool
    let copyTotal:Int,copyDone:Int,copyVerified:Int,copyErrors:Int
    init(_ m:Model){
        roots=m.roots;destination=m.destination;report=m.report;selection=m.selection
        cleanupEnabled=m.cleanupEnabled;savedChoices=m.savedChoices;selectedGroup=m.selectedGroup
        filter=m.filter;reviewsOnly=m.reviewsOnly;showArtworks=m.showArtworks;expanded=m.expandedSections
        status=m.status;progress=m.scanProgress;cancelled=m.scanCancelled;method=m.removalMethod;stale=m.needsRescan
        copyTotal=m.copyTotal;copyDone=m.copyDone;copyVerified=m.copyVerified;copyErrors=m.copyErrors
    }
    func restore(to m:Model){
        m.roots=roots;m.destination=destination;m.report=report;m.selection=selection
        m.cleanupEnabled=cleanupEnabled;m.savedChoices=savedChoices;m.selectedGroup=selectedGroup
        m.filter=filter;m.reviewsOnly=reviewsOnly;m.showArtworks=showArtworks;m.expandedSections=expanded
        m.status=status;m.scanProgress=progress;m.scanCancelled=cancelled;m.removalMethod=method;m.needsRescan=stale
        m.copyTotal=copyTotal;m.copyDone=copyDone;m.copyVerified=copyVerified;m.copyErrors=copyErrors
        m.copyCurrent="";m.cleanupProgress=nil
    }
}
@MainActor extension Model{
    func markOtherModeStale(){
        // Conservative: a destructive operation may affect a cached recursive
        // source through filesystem aliases. Keep the report but disable writes.
        let other:WorkMode=mode == .copy ? .clean : .copy
        if var state=modeStates[other],state.report != nil{state.stale=true;modeStates[other]=state}
    }
}
final class ScanCancellation:@unchecked Sendable{
    private let lock=NSLock()
    private var cancelled=false
    private var process:Process?
    var isCancelled:Bool{lock.lock();defer{lock.unlock()};return cancelled}
    func launch(_ p:Process)throws{
        lock.lock();defer{lock.unlock()}
        if cancelled{throw CancellationError()}
        try p.run();process=p
    }
    func cancel(){
        lock.lock();defer{lock.unlock()}
        cancelled=true
        if let p=process,p.isRunning{p.terminate()}
    }
    func finish(){lock.lock();process=nil;lock.unlock()}
}
extension View{
    func panelStyle(selected:Bool=false)->some View{
        self.padding(10)
            .background(selected ? Color.accentColor.opacity(0.08):Color(nsColor:.controlBackgroundColor),in:RoundedRectangle(cornerRadius:10))
            .overlay(RoundedRectangle(cornerRadius:10).strokeBorder(selected ? Color.accentColor.opacity(0.45):Color.secondary.opacity(0.18),lineWidth:1))
    }
}
@MainActor func verifySessionMemory(_ r:Report,root:String,destination:String)throws{
    let m=Model();m.roots=[root];m.destination=destination;m.report=r;m.initializeSelections(r)
    m.filter="test";m.reviewsOnly=true;m.showArtworks=false;m.expandedSections=[.unique];m.selectedGroup=r.groups.first?.id
    let selected=m.selection
    m.changeMode(.clean)
    guard m.roots.isEmpty,m.report==nil,m.filter.isEmpty else{throw EngineError(message:"Mode isolation regression")}
    m.roots=[root];m.report=r;m.initializeSelections(r);m.removalMethod = .quarantine;m.filter="clean"
    m.changeMode(.copy)
    guard m.roots==[root],m.destination==destination,m.report?.count==r.count,m.selection==selected,m.filter=="test",m.reviewsOnly,!m.showArtworks,m.expandedSections==[.unique],m.selectedGroup==r.groups.first?.id else{throw EngineError(message:"MASTER session regression")}
    m.changeMode(.clean)
    guard m.filter=="clean",m.removalMethod == .quarantine,m.removeCount==1 else{throw EngineError(message:"Cleanup session regression")}
    m.markOtherModeStale();m.changeMode(.copy)
    guard m.needsRescan,m.report?.count==r.count else{throw EngineError(message:"Stale session safety regression")}
    print("Native mode session isolation smoke PASS")
}
func verifyScanCancellation(root:String)throws{
    let token=ScanCancellation();token.cancel()
    do{
        _=try engine("scan",Job(roots:[root],destination:"",tracks:[]),as:Report.self,cancellation:token)
        throw EngineError(message:"Cancelled scan unexpectedly returned report")
    }catch is CancellationError{}
    let live=ScanCancellation()
    do{
        _=try engine("scan",Job(roots:[root],destination:"",tracks:[]),as:Report.self,progress:{_ in live.cancel()},cancellation:live)
        throw EngineError(message:"Live cancelled scan returned report")
    }catch is CancellationError{}
    print("Native scan cancellation smoke PASS")
}
