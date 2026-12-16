# Development

The [module](../go.mod) currently declares Go 1.26.6 and pins MIT-licensed `github.com/quic-go/quic-go` v0.66.0 for real QUIC sessions and qlog packet evidence in the [recovery baseline](specs/001-quic-recovery-baseline.md). Its indirect Go dependencies are `x/crypto`, `x/net` and `x/sys` under BSD-style licenses. The `internal/capture` bridge links only Apple frameworks. The [toolchains](#technology-stack--prerequisites) below are planned. Verify versions, licensing and native packaging when introducing each dependency. Keep the shared protocol and QUIC code portable. The Mac capture bridge requires cgo and Xcode Command Line Tools. Build the Windows Go client without cgo and compile the C++ renderer separately with CMake and FFmpeg.

Develop on macOS ARM64 and target Windows AMD64. Keep portable Go code testable on the development machine. Use Windows-specific files for native integrations.

Prefer the standard library. Document the purpose, license and build impact of a new dependency. Justify any CGO requirement and verify the cross-build path.

Use the [planned layout](ARCHITECTURE.md#planned-repository-structure). Keep changes focused on the [approved step](specs/README.md). Format changed Go files with gofmt and follow the [testing guide](TESTING.md). Update documentation with behavior changes and distinguish measured results from proposals.

## Technology Stack & Prerequisites

| Component | Platform | Language / Frameworks | Build Toolchain |
| :--- | :--- | :--- | :--- |
| Host binary (`freeair-host`) | macOS 27 on Apple M4, the only tested configuration | Go, `cgo` + Objective-C (ARC), `ScreenCaptureKit`, `VideoToolbox`, `CoreMedia`, `CoreVideo`, `CoreGraphics`; Keychain in Milestone 4 | Go 1.26.6, Xcode Command Line Tools (`clang`) |
| Client binary (`freeair-client`) | Windows 10/11 x64 (Nvidia GPU / D3D11) | Go (`golang.org/x/sys/windows`, Win32, DPAPI and DLL calls) | Go 1.26.6 (no MinGW/cgo needed) |
| Native renderer (`win_renderer.dll`) | Windows 10/11 x64 | C++17, Direct3D 11 (`d3d11`, `dxgi`), FFmpeg shared libs (`avcodec`, `avutil`) | CMake 3.24+, MSVC 2022 (or clang-cl), FFmpeg dev headers/libs (`vcpkg` or prebuilt shared kit) |
| Shared protocol & transport | Cross-platform | Pure Go (`github.com/quic-go/quic-go`, `crypto/tls`, `crypto/x509`, `crypto/ed25519`, `encoding/binary`, `encoding/json`) | Go 1.26.6 |

Support is claimed only for tested platform versions.

## Building the host

```sh
go build -o freeair-host ./cmd/host
```

The host needs cgo and the Xcode Command Line Tools. `capture_darwin.m` compiles with ARC through the cgo flags in `capture_darwin.go`. Other platforms build `capture_stub.go`, so `go vet ./...` and `go test ./...` still run there and `cmd/host` cross-compiles without cgo. To check the bridge with extra warnings, run `CGO_CFLAGS='-Wall -Wextra' go build -a ./internal/capture`.

FFmpeg from Homebrew (`ffprobe`, `ffplay`) checks recordings during development only; nothing links it. The standalone [capture probe](../tools/capture-probe/probe.m) builds with `clang` as described in its header and records the [hardware measurements](research/macos-capture-encode.md).
