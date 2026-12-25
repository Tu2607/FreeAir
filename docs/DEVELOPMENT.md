# Development

The [module](../go.mod) currently declares Go 1.26.6 and pins MIT-licensed `github.com/quic-go/quic-go` v0.66.0 for real QUIC sessions and qlog packet evidence in the [recovery baseline](specs/001-quic-recovery-baseline.md). It uses BSD-licensed `golang.org/x/sys` directly for file locks, DPAPI, access control lists and Win32 calls. The indirect Go dependencies are `x/crypto` and `x/net`, also under BSD-style licenses. The capture bridge, Keychain store and `internal/standin` link only Apple frameworks. The stand-in command uses CoreFoundation to read typed preferences, CoreGraphics for display identification and mode, and ColorSync for the display name. It requires the same macOS build tools as capture. Verify versions, licensing and native packaging when introducing each dependency. Keep the shared protocol and QUIC code portable. The Mac capture bridge requires cgo and Xcode Command Line Tools. Build the Windows Go client without cgo and compile the C++ renderer separately with CMake and FFmpeg.

Develop on macOS ARM64 and target Windows AMD64. Keep portable Go code testable on the development machine. Use Windows-specific files for native integrations.

Prefer the standard library. Document the purpose, license and build impact of a new dependency. Justify any CGO requirement and verify the cross-build path.

Use the [repository layout](ARCHITECTURE.md#repository-structure). Keep changes focused on the [approved step](specs/README.md). Format changed Go files with gofmt and follow the [testing guide](TESTING.md). Update documentation with behavior changes and distinguish measured results from proposals.

## Technology Stack & Prerequisites

| Component | Platform | Language / Frameworks | Build Toolchain |
| :--- | :--- | :--- | :--- |
| Host binary (`freeair-host`) | macOS 27 on Apple M4, the only tested configuration | Go, `cgo` + Objective-C (ARC), `ScreenCaptureKit`, `VideoToolbox`, `CoreMedia`, `CoreVideo`, `CoreGraphics`, `IOKit` (lock state), `Security` (Keychain) | Go 1.26.6, Xcode Command Line Tools (`clang`) |
| Client binary (`freeair-client`) | Windows 10/11 x64 (Nvidia GPU / D3D11) | Go (`golang.org/x/sys/windows`, Win32, DPAPI and DLL calls) | Go 1.26.6 (no MinGW/cgo needed) |
| Native renderer (`win_renderer.dll`) | Windows 10/11 x64 | C++17, Direct3D 11 (`d3d11`, `dxgi`), FFmpeg shared libs (`avcodec`, `avutil`) | CMake 3.24+, MSVC 2022 (or clang-cl), FFmpeg dev headers/libs (`vcpkg` or prebuilt shared kit) |
| Mac app (`FreeAir.app`) | macOS 27 on Apple silicon | Go, `cgo` + Objective-C (ARC), `AppKit` and the host's frameworks | Same as the host |
| PC app (`FreeAir.exe`) | Windows 10/11 x64 | Go, Win32 controls | Same as the client |
| Shared protocol & transport | Cross-platform | Pure Go (`github.com/quic-go/quic-go`, `crypto/tls`, `crypto/x509`, `crypto/ed25519`, `encoding/binary`, `encoding/json`) | Go 1.26.6 |

Support is claimed only for tested platform versions.

## Building the host

```sh
go build -o freeair-host ./cmd/host
```

The host needs cgo and the Xcode Command Line Tools. `capture_darwin.m` compiles with ARC through the cgo flags in `capture_darwin.go`. Other platforms build `capture_stub.go`, so `go vet ./...` and `go test ./...` still run there and `cmd/host` cross-compiles without cgo. To check the bridge with extra warnings, run `CGO_CFLAGS='-Wall -Wextra' go build -a ./internal/capture`.

FFmpeg from Homebrew (`ffprobe`, `ffplay`) checks recordings during development only; nothing links it. The standalone [capture probe](../tools/capture-probe/probe.m) builds with `clang` as described in its header and records the [hardware measurements](research/macos-capture-encode.md). The [display-switch probe](../tools/capture-probe/display-switch.m) builds the same way and logs [stop codes and lock state](research/display-switching.md#stop-code-and-lock-detection).

## Building the client

```sh
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o freeair-client.exe ./cmd/client
```

Place `freeair-client.exe` in the same directory as `win_renderer.dll` and the FFmpeg DLLs from the [renderer build](#building-the-renderer). The client loads them only from its own directory and System32. Pairing and `--forget` work without the DLLs.

Each device keeps its trust state in `~/Library/Application Support/FreeAir` or `%AppData%\FreeAir`. The Mac's private key is in the login Keychain. macOS may ask for Keychain access again after the host is rebuilt. The old AirPlay receiver used the same Windows folder. The client refuses that folder because of its permissions, so move or delete it before pairing.

### Testing on a PC without Go

Build the client and its tests on the Mac:

```sh
export CGO_ENABLED=0 GOOS=windows GOARCH=amd64
go build -o dist/freeair-client.exe ./cmd/client
go test -c -o dist/credstore.test.exe ./internal/credstore
go test -c -o dist/clientwin.test.exe ./internal/clientwin
go test -c -o dist/client.test.exe ./cmd/client
go test -c -o dist/viewer.test.exe ./internal/viewer
go test -c -o dist/clientapp.test.exe ./cmd/clientapp
unset CGO_ENABLED GOOS GOARCH
```

Copy `dist` to the PC and run each test program with `"-test.v"`. Two of them open small windows for a moment. Keep the tests out of the directory that holds `win_renderer.dll`, because one checks what happens without it. Copy only `freeair-client.exe` there.

## Building the desktop apps

Build the Mac app on the Mac. It needs the same tools as the host.

```sh
tools/package-mac.sh
```

This writes `dist/FreeAir.app`, signs it without a developer certificate and checks that it uses only libraries that come with macOS. macOS can ask for Screen Recording and Keychain access again after each build. The app and `freeair-host` share one identity and pairing.

The Windows zip combines a program built on the Mac with a renderer built on the PC.

1. On the PC, [build the renderer](#building-the-renderer) in a new build folder, then collect the files:
   ```powershell
   cmake --install build --config Release --prefix runtime
   ```
2. Copy `runtime` to the Mac and pack it:
   ```sh
   tools/package-windows.sh dist/runtime
   ```

This writes `dist/FreeAir-windows.zip`. The script stops if a file is missing or the renderer still needs an installed Visual C++ runtime. Keep `FreeAir.exe.manifest` beside `FreeAir.exe`, because without it the controls have the old Windows look. The zip includes the licences of FFmpeg and FreeAir. Add those of the [Go libraries](#development) before publishing it.

## Building the renderer

The [renderer](ARCHITECTURE.md#windows-renderer) uses a separate C++17 build. To run only the portable parser tests on macOS, start in the project root.

```sh
cmake -S native/win_renderer -B build/splitter -DCMAKE_BUILD_TYPE=Release
cmake --build build/splitter
ctest --test-dir build/splitter --output-on-failure
```

On Windows use Visual Studio 2022 Desktop development with C++, a Windows 10/11 SDK and CMake 3.24+. Extract the shared x64 FFmpeg development kit outside the repository. This example uses `C:\deps\ffmpeg`. Run these PowerShell commands from the project root.

```powershell
cmake -S native/win_renderer -B build -G "Visual Studio 17 2022" -A x64 "-DFFMPEG_ROOT=C:\deps\ffmpeg"
cmake --build build --config Release
ctest --test-dir build -C Release --output-on-failure
```

The Microsoft C++ runtime is built into the DLL. Use a new build folder if an older one was made without this.

Visual Studio 2026 also works. Omit `-G` so that CMake picks the installed version. Visual Studio includes `cmake.exe` and `ctest.exe` under `Common7\IDE\CommonExtensions\Microsoft\CMake\CMake\bin`.

Use a single matching set of headers, import libraries and DLLs. The [checked FFmpeg kit](research/windows-renderer.md) provides LGPL shared libraries for decoding and hardware device management. CMake stages the runtime files beside the player. No system FFmpeg installation or PATH edits are needed. Follow the [Windows tests](TESTING.md#milestone-3-windows-native-renderer-dll-nativewin_renderer).
