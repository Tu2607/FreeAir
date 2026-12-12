# Development

Develop on macOS ARM64 and target Windows AMD64. Keep portable Go code testable on the development machine. Use Windows-specific files for native integrations.

Prefer the standard library. Document the purpose, license and build impact of a new dependency. Justify any CGO requirement and verify the cross-build path.

Keep changes focused on the approved step. Format changed Go files with gofmt and follow the [testing guide](TESTING.md). Update documentation with behavior changes and distinguish measured results from proposals.

The [build instructions](../README.md) produce a standalone console executable. The only direct module dependency is [golang.org/x/sys/windows](https://pkg.go.dev/golang.org/x/sys/windows) v0.47.0 (BSD-3-Clause). It supplies Windows types, system DLL loading, callbacks and adapter APIs without CGO or a separate Bonjour install. The Windows host supplies DNS API, IP Helper and COM Network List Manager. Run `go mod verify` and review module updates before changing the pinned version.
