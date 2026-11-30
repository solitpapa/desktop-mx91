package main
import("context";"testing";"errors")
func TestScanCancellation(t *testing.T){
 root:=t.TempDir();fixture(t,root,"a",2,5,"Song");fixture(t,root,"b",2,5,"Song")
 old:=operationContext;ctx,cancel:=context.WithCancel(old);operationContext=ctx
 defer func(){cancel();operationContext=old}()
 complete:=false
 scanWithProgress([]string{root},decoder(t),func(p ScanProgress){if p.Phase=="verify"{cancel()};if p.Phase=="complete"{complete=true}})
 if complete||!errors.Is(ctx.Err(),context.Canceled){t.Fatal("cancelled scan published completion")}
}
