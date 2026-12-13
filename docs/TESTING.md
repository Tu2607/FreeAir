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

## Step 001 handoff

The portable tests cover command options, synthetic identity, records, adapter selection, registration rollback, connection closure, cancellation and network changes. The listener tests require permission to bind loopback. Run `go test -race ./...` on macOS. Cross-compile the Windows tests using `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o dist/discovery.test.exe ./internal/discovery`. Run the resulting test executable with `-test.v` on Windows to include native ABI and callback tests.

### Live checks still required

1. Record Windows and macOS versions, network type, and chosen adapter. Compare `.\FreeAir.exe --list-interfaces` to `Get-NetConnectionProfile`. Verify Public adapters are excluded by default. Test `--interface 5 --allow-public --verbose` with a verified Public adapter at index 5 on a trusted LAN. Confirm no other adapter advertises, neither flag alone enables Public, and unknown, domain, virtual and disconnected adapters stay excluded. Verify both profile transitions stop discovery and no firewall rules or profile settings change.
2. Start `.\FreeAir.exe --verbose` without elevation. Note registration time. In a second PowerShell inspect `Get-Process FreeAir | Select-Object CPU,WorkingSet64` twice a minute apart and `Get-NetTCPConnection -OwningProcess (Get-Process FreeAir).Id`. Check the selected address and port. Starting a second instance on that port should fail. Check a custom port separately.
3. On the Mac run `dns-sd -B _airplay._tcp local.` and `dns-sd -B _raop._tcp local.` in separate terminals. Resolve each exact instance with `dns-sd -L "<instance>" <service-type> local.`. Check port, TXT and target addresses. Verify absence on a separate excluded network. End each browse with Ctrl+C.
4. Open Screen Mirroring and record whether the PC name appears before selecting it. Stop FreeAir with Ctrl+C and verify withdrawal and socket closure. Relaunch with `--name "Living Room TV"` and verify the override and stable ID. Record DNS success and menu visibility separately. If only DNS works, report the results for review before adding any session negotiation.
5. Disconnect the selected adapter or use a controlled profile change and verify shutdown. Test restart, repeated connections and withdrawal. Measure any delay. Keep captures private and redact identifiers before sharing logs.

### Initial build results

On macOS ARM64 with Go 1.26.6, the portable suite passed twice under the race detector. Statement coverage was 49.3% for the CLI and 74.8% for portable discovery code. Vet passed on macOS and for Windows AMD64. The CGO-disabled CLI and native discovery tests compiled to PE32+ x86-64 executables. Windows execution, actual network scope, macOS menu behavior, startup time and resource measurements are pending.
