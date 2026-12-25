#!/bin/bash
# Builds FreeAir.exe on the Mac and packs it with the native renderer into
# dist/FreeAir-windows.zip. The argument is the folder that this command on the
# PC filled, copied to the Mac:
#   cmake --install build --config Release --prefix <folder>
set -euo pipefail
ulimit -f 488000

fail() { echo "package-windows: $*" >&2; exit 1; }
[ $# -eq 1 ] || fail "usage: tools/package-windows.sh <runtime-folder>"
[ -d "$1" ] || fail "$1 is not a folder"
runtime=$(cd "$1" && pwd)
cd "$(dirname "$0")/.."

shopt -s nullglob
dlls=()
for pattern in 'win_renderer.dll' 'avcodec-*.dll' 'avutil-*.dll' 'swresample-*.dll'; do
    found=("$runtime"/$pattern)
    [ ${#found[@]} -eq 1 ] && [ -s "${found[0]}" ] || fail "expected one $pattern in $runtime"
    dlls+=("${found[0]}")
done
[ -s "$runtime/LICENSE.txt" ] || fail "the FFmpeg LICENSE.txt is missing from $runtime"
# An import is stored as the plain name of the DLL.
if LC_ALL=C grep -aqiE '(vcruntime|msvcp|concrt)[0-9][0-9a-z_]*\.dll' "$runtime/win_renderer.dll"; then
    fail "win_renderer.dll needs the Visual C++ runtime; rebuild it with the current CMakeLists.txt in a new build folder"
fi

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
app="$stage/FreeAir"
mkdir "$app"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags '-H windowsgui' -o "$app/FreeAir.exe" ./cmd/clientapp
cp cmd/clientapp/FreeAir.exe.manifest "${dlls[@]}" "$app/"
cp "$runtime/LICENSE.txt" "$app/FFmpeg-LICENSE.txt"
cp LICENSE "$app/FreeAir-LICENSE.txt"

mkdir -p dist
rm -f dist/FreeAir-windows.zip
(cd "$stage" && zip -qrX - FreeAir) > dist/FreeAir-windows.zip
echo "wrote dist/FreeAir-windows.zip"
unzip -l dist/FreeAir-windows.zip
