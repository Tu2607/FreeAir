# Development

Develop on macOS ARM64 and target Windows AMD64. Keep portable Go code testable on the development machine. Use Windows-specific files for native integrations.

Prefer the standard library. Document the purpose, license and build impact of a new dependency. Justify any CGO requirement and verify the cross-build path.

Keep changes focused on the approved step. Format changed Go files with gofmt and follow the [testing guide](TESTING.md). Update documentation with behavior changes and distinguish measured results from proposals.
