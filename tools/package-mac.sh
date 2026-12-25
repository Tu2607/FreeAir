#!/bin/bash
# Builds dist/FreeAir.app. The app is signed without a developer certificate, so
# macOS can ask for its permissions again after each build.
set -euo pipefail
cd "$(dirname "$0")/.."

app=dist/FreeAir.app
program=$app/Contents/MacOS/FreeAir
rm -rf "$app"
mkdir -p "$app/Contents/MacOS"
cp cmd/hostapp/Info.plist "$app/Contents/Info.plist"
plutil -lint -s "$app/Contents/Info.plist"
# Go passes -lobjc once for each Objective-C package, which the linker would
# report.
CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=27.0 go build -trimpath \
	-ldflags='-extldflags=-Wl,-no_warn_duplicate_libraries' -o "$program" ./cmd/hostapp

# The app must run on a Mac without any developer tools or extra libraries.
if otool -L "$program" | tail -n +2 | grep -vE '^[[:space:]]+(/usr/lib|/System/Library)/'; then
	echo "FreeAir links the libraries above, which macOS does not include." >&2
	exit 1
fi

codesign --force --sign - "$app"
codesign --verify --strict "$app"
echo "Built $app"
