# Development

The [MVP specification](specs/freeair_spec.md) lists planned dependencies and toolchains in section 2. Keep the shared protocol and QUIC code portable. The Mac capture bridge requires cgo and Xcode Command Line Tools. Build the Windows Go client without cgo and compile the C++ renderer separately with CMake and FFmpeg.

Develop on macOS ARM64 and target Windows AMD64. Keep portable Go code testable on the development machine. Use Windows-specific files for native integrations.

Prefer the standard library. Document the purpose, license and build impact of a new dependency. Justify any CGO requirement and verify the cross-build path.

Keep changes focused on the approved step. Format changed Go files with gofmt and follow the [testing guide](TESTING.md). Update documentation with behavior changes and distinguish measured results from proposals.
