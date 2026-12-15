# Testing

Use [MVP section 10](specs/freeair_spec.md) for the ordered checks and acceptance targets. Record results for each platform before advancing. The first runnable checks arrive with the protocol and transport packages.

## General Go checks

Run Go checks from the repository root as packages land. The Windows build applies from Milestone 4.

```sh
go vet ./...
go test -race ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/client
```

A cross-build checks compilation only. Run Windows-specific tests on Windows. Record platform versions and distinguish passed, failed, skipped and unavailable checks.

For each step, verify the relevant outcomes.

- **Security** — Reject unauthorized sessions, exercise malformed input and port conflicts, and inspect network bindings and resource cleanup.
- **Convenience** — Try starting the host, connecting by address, cancelling and reconnecting from the client. Record any manual configuration.
- **Performance** — Measure startup time, mirroring latency and CPU and memory usage as those features become available. State the hardware and network conditions.
