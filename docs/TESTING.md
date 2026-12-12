# Testing

Once the Go module exists, run applicable checks from the repository root.

```sh
go vet ./...
go test ./...
GOOS=windows GOARCH=amd64 go build ./...
```

A cross-build checks compilation only. Run Windows-specific tests on Windows. Record platform versions and distinguish passed, failed, skipped and unavailable checks.

For each step, verify the relevant outcomes.

- **Security** — Reject unauthorized sessions, exercise malformed input and port conflicts, and inspect network bindings and resource cleanup.
- **Convenience** — Try discovery, connection, cancellation and reconnection from the native Mac controls. Record any manual configuration.
- **Performance** — Measure startup time, mirroring latency and CPU and memory usage as those features become available. State the hardware and network conditions.

For live mirroring acceptance, select FreeAir on a Mac, confirm changing desktop content appears on the Windows PC and disconnect cleanly.
