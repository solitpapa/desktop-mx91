#!/bin/bash
set -euo pipefail
umask 022
cd "$(dirname "$0")/.."
export MACOSX_DEPLOYMENT_TARGET=14.0
export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off CGO_ENABLED=1
test "$(uname -m)" = arm64
xcrun swiftc --version
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
work="$(cd "$work" && pwd -P)"
curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-time 180 https://go.dev/dl/go1.27.4.darwin-arm64.tar.gz -o "$work/go.tar.gz"
printf '%s  %s\n' 91a44a2b8a716600ad94a4f143e156116620db8828086a6e3602291be9bd0bb4 "$work/go.tar.gz" | shasum -a 256 -c -
tar -xzf "$work/go.tar.gz" -C "$work"
export PATH="$work/go/bin:$PATH"
go version
test "$(go env GOVERSION)" = go1.27.4

curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-time 120 \
 https://downloads.xiph.org/releases/flac/flac-1.5.0.tar.xz -o "$work/flac-1.5.0.tar.xz"
printf '%s  %s\n' f2c1c76592a82ffff8413ba3c4a1299b6c7ab06c734dee03fd88630485c2b920 "$work/flac-1.5.0.tar.xz" | shasum -a 256 -c -
tar -xJf "$work/flac-1.5.0.tar.xz" -C "$work"
cmake -S "$work/flac-1.5.0" -B "$work/flac-build" \
 -DCMAKE_BUILD_TYPE=Release -DCMAKE_OSX_ARCHITECTURES=arm64 -DCMAKE_OSX_DEPLOYMENT_TARGET=14.0 \
 -DCMAKE_DISABLE_FIND_PACKAGE_Intl=TRUE -DBUILD_SHARED_LIBS=OFF -DWITH_OGG=OFF -DBUILD_CXXLIBS=OFF -DBUILD_TESTING=OFF \
 -DBUILD_EXAMPLES=OFF -DBUILD_DOCS=OFF -DBUILD_PROGRAMS=ON
cmake --build "$work/flac-build" --parallel 3
# CMake's command-line target may be named flacapp, while its binary is flac.
verifier="$(find "$work/flac-build" -type f -name flac -perm -111 -print | head -n 1)"
test -n "$verifier"
export FLAC_VERIFIER="$verifier"
"$FLAC_VERIFIER" --version
mkdir -p dist
echo '=== ROUND 1: functional and integration tests ==='
go test -v -count=1 ./... | tee dist/round-1.txt
echo '=== ROUND 2: static and regression tests ==='
{ go vet ./...; go test -race -v -count=1 ./...; go test -run='^$' -fuzz=FuzzMetadata -fuzztime=15s -parallel=2; } 2>&1 | tee dist/round-2.txt
app="$work/FLAC Library Manager.app"
mac="$app/Contents/MacOS"
mkdir -p "$mac" "$app/Contents/Resources"
cp "$verifier" "$mac/flac-verifier"
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -buildvcs=false -o "$mac/flac-engine" .
xcrun swiftc -swift-version 5 -parse-as-library -target arm64-apple-macos14.0 -O macos/LibraryApp.swift macos/SpectrogramView.swift macos/ArtworkView.swift macos/CleanupView.swift macos/SessionView.swift -o "$mac/FLAC Library Manager"
cat > "$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>FLAC Library Manager</string>
<key>CFBundleDisplayName</key><string>FLAC Library Manager</string>
<key>CFBundleIdentifier</key><string>local.desktop.mx91.flaclibrary</string>
<key>CFBundleExecutable</key><string>FLAC Library Manager</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleIconFile</key><string>AppIcon</string>
<key>CFBundleShortVersionString</key><string>0.12.0</string>
<key>CFBundleVersion</key><string>12</string>
<key>LSMinimumSystemVersion</key><string>14.0</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
mkdir -p "$work/AppIcon.iconset"
python3 macos/make_icon.py "$work/icon.png"
for size in 16 32 128 256 512; do
 sips -z "$size" "$size" "$work/icon.png" --out "$work/AppIcon.iconset/icon_${size}x${size}.png" >/dev/null
 doubled=$((size*2))
 sips -z "$doubled" "$doubled" "$work/icon.png" --out "$work/AppIcon.iconset/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$work/AppIcon.iconset" -o "$app/Contents/Resources/AppIcon.icns"
test -s "$app/Contents/Resources/AppIcon.icns"
plutil -lint "$app/Contents/Info.plist"
for bin in "$mac/flac-verifier" "$mac/flac-engine" "$mac/FLAC Library Manager"; do
 test "$(lipo -archs "$bin")" = arm64
 xcrun vtool -show-build "$bin" | tee -a dist/binary-audit.txt
 # No non-system dynamic dependencies. Swift runtime on Sonoma is built into the OS.
 otool -L "$bin" | tee -a dist/binary-audit.txt
 otool -L "$bin" | tail -n +2 | awk '{print $1}' | while read -r lib; do
   case "$lib" in /usr/lib/*|/System/Library/*|@rpath/libswift*.dylib) ;; *) echo "Unexpected dependency: $lib"; exit 1;; esac
 done
 xcrun vtool -show-build "$bin" | awk '/minos/{print $2}' | python3 -c 'import sys; v=sys.stdin.read().split(); assert v and all(tuple(map(int,x.split("."))) <= (14,0,0) for x in v),v'
done
# Keep decoder license and corresponding source inside the single .app bundle.
mkdir -p "$app/Contents/Resources/ThirdParty"
cp "$work/flac-1.5.0.tar.xz" "$app/Contents/Resources/ThirdParty/"
cp "$work/flac-1.5.0"/COPYING* "$app/Contents/Resources/ThirdParty/"
# Ad-hoc signing is not Developer ID or notarization. Never disable Gatekeeper.
codesign --force --sign - "$mac/flac-verifier"
codesign --force --sign - "$mac/flac-engine"
codesign --force --sign - "$app"
codesign --verify --deep --strict --verbose=2 "$app" 2>&1 | tee -a dist/binary-audit.txt
mkdir -p "$work/synthetic" "$work/master"
python3 - "$work/sample.wav" "$work/cover.png" <<'PY'
import wave,struct,math,sys
with wave.open(sys.argv[1],"wb") as w:
    w.setparams((1,2,44100,0,"NONE","not compressed"))
    w.writeframes(b"".join(struct.pack("<h",int(12000*math.sin(2*math.pi*523*i/44100))) for i in range(44100*3)))
import zlib
def chunk(t,d):
    return struct.pack(">I",len(d))+t+d+struct.pack(">I",zlib.crc32(t+d)&0xffffffff)
with open(sys.argv[2],"wb") as f:
    f.write(b"\x89PNG\r\n\x1a\n"+chunk(b"IHDR",struct.pack(">IIBBBBB",48,32,8,2,0,0,0))+chunk(b"IDAT",zlib.compress((b"\x00"+b"\x20\x60\xa0"*48)*32))+chunk(b"IEND",b""))
PY
"$verifier" --silent -0 --picture="$work/cover.png" -T 'ARTIST=Fixture' -T 'TITLE=Smoke' -o "$work/synthetic/a.flac" "$work/sample.wav"
"$verifier" --silent -8 --picture="$work/cover.png" -T 'ARTIST=Fixture' -T 'TITLE=Smoke' -o "$work/synthetic/b.flac" "$work/sample.wav"
"$mac/FLAC Library Manager" --smoke-test "$work/synthetic" "$work/master" | tee dist/native-smoke.txt
python3 - "$work" <<'PY'
import pathlib,sys,hashlib
p=pathlib.Path(sys.argv[1])
a=list((p/"synthetic").glob("*.flac"))
b=list((p/"master").glob("*.flac"))
assert len(a)==2 and len(b)==1
h=lambda f:hashlib.sha256(f.read_bytes()).digest()
assert h(b[0]) in {h(f) for f in a}
print("Copied FLAC is byte-identical to source.")
PY
# Always provide a verified macOS ZIP; image creation may fail on hosted runners.
ditto -c -k --sequesterRsrc --keepParent "$app" dist/FLAC-Library-Manager-R12-arm64-TEST.zip
unzip -tq dist/FLAC-Library-Manager-R12-arm64-TEST.zip
mkdir -p "$work/extracted" "$work/master2"
ditto -x -k dist/FLAC-Library-Manager-R12-arm64-TEST.zip "$work/extracted"
unpacked="$work/extracted/FLAC Library Manager.app"
test -d "$unpacked"
codesign --verify --deep --strict --verbose=2 "$unpacked" 2>&1 | tee dist/archive-audit.txt
"$unpacked/Contents/MacOS/FLAC Library Manager" --smoke-test "$work/synthetic" "$work/master2" | tee -a dist/archive-audit.txt
python3 - "$work" <<'PY'
import pathlib,sys,hashlib
p=pathlib.Path(sys.argv[1])
a=list((p/"synthetic").glob("*.flac"))
b=list((p/"master2").glob("*.flac"))
assert len(a)==2 and len(b)==1
h=lambda f:hashlib.sha256(f.read_bytes()).digest()
assert h(b[0]) in {h(f) for f in a}
print("Verified archive extraction and byte-identical copy.")
PY
(cd dist && shasum -a 256 FLAC-Library-Manager-R12-arm64-TEST.zip > SHA256SUMS.txt)
