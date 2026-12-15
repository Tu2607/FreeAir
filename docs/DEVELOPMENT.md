# Development

The [MVP specification](specs/freeair_spec.md) lists planned dependencies and toolchains in section 2. Keep the shared protocol and QUIC code portable. The Mac capture bridge requires cgo and Xcode Command Line Tools. Build the Windows Go client without cgo and compile the C++ renderer separately with CMake and FFmpeg.

Develop on macOS ARM64 and target Windows AMD64. Keep portable Go code testable on the development machine. Use Windows-specific files for native integrations.

Prefer the standard library. Document the purpose, license and build impact of a new dependency. Justify any CGO requirement and verify the cross-build path.

Keep changes focused on the approved step. Format changed Go files with gofmt and follow the [testing guide](TESTING.md). Update documentation with behavior changes and distinguish measured results from proposals.

## Legacy AirPlay prototype

The [build instructions](../README.md) produce a standalone console executable. Discovery uses [golang.org/x/sys/windows](https://pkg.go.dev/golang.org/x/sys/windows) v0.47.0 (BSD-3-Clause). It supplies Windows types, system DLL loading, callbacks and adapter APIs without CGO or a separate Bonjour install. The Windows host supplies DNS API, IP Helper and COM Network List Manager. Step 002 adds [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) v0.56.0 (BSD-3-Clause) for ChaCha20-Poly1305 only. That is the newest release that keeps `x/sys` at v0.47.0. HKDF, X25519, Ed25519 and SHA-512 come from the standard library, and SRP-6a is implemented on `math/big`. Run `go mod verify` and review module updates before changing the pinned versions.
