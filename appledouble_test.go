package main
import("testing";"os";"path/filepath";"encoding/binary";"bytes")
func TestAppleDoubleScan(t *testing.T){
 root:=t.TempDir()
 real:=fixture(t,root,"song",2,5,"Song")
 fixture(t,root,"._genuine",2,5,"Another")
 header:=make([]byte,26)
 binary.BigEndian.PutUint32(header[:4],0x00051607)
 binary.BigEndian.PutUint32(header[4:8],0x00020000)
 side:=filepath.Join(root,"._song.flac")
 if e:=os.WriteFile(side,header,0600);e!=nil{t.Fatal(e)}
 if e:=os.WriteFile(filepath.Join(root,"._broken.flac"),[]byte("broken"),0600);e!=nil{t.Fatal(e)}
 if e:=os.WriteFile(filepath.Join(root,"not-a-sidecar.flac"),header,0600);e!=nil{t.Fatal(e)}
 before,_:=os.ReadFile(real)
 r:=scan([]string{root,root},decoder(t))
 if r.Count!=4||r.IgnoredAppleDouble!=1||len(r.Errors)!=2{t.Fatalf("count=%d ignored=%d errors=%v",r.Count,r.IgnoredAppleDouble,r.Errors)}
 tracks:=0;for _,g:=range r.Groups{for _,tr:=range g.Tracks{tracks++;if tr.Integrity!="verified"{t.Fatal(tr)}}}
 if tracks!=2{t.Fatal(tracks)}
 after,_:=os.ReadFile(real);if !bytes.Equal(before,after){t.Fatal("audio modified")}
 saved,_:=os.ReadFile(side);if !bytes.Equal(saved,header){t.Fatal("sidecar modified")}
}
