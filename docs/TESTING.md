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
3. On the Mac run `dns-sd -B _airplay._tcp local.` and `dns-sd -B _raop._tcp local.` in separate terminals. For 001B expect only the AirPlay instance. Resolve each advertised instance with `dns-sd -L "<instance>" <service-type> local.`. Check port, TXT and target addresses. Verify absence on a separate excluded network. End each browse with Ctrl+C.
4. Open Screen Mirroring and record whether the PC name appears before selecting it. Stop FreeAir with Ctrl+C and verify withdrawal and socket closure. Relaunch with `--name "Living Room TV"` and verify the override and stable ID. Record DNS success and menu visibility separately. If only DNS works, report the results for review before adding any session negotiation.
5. Disconnect the selected adapter or use a controlled profile change and verify shutdown. Test restart, repeated connections and withdrawal. Measure any delay. Keep captures private and redact identifiers before sharing logs.

### Initial build results

On macOS ARM64 with Go 1.26.6, the portable suite passed twice under the race detector. Statement coverage was 49.3% for the CLI and 74.8% for portable discovery code. Vet passed on macOS and for Windows AMD64. The CGO-disabled CLI and native discovery tests compiled to PE32+ x86-64 executables. Windows execution, actual network scope, macOS menu behavior, startup time and resource measurements are pending.

## Step 001A · Pairing ID experiment

Compare A (commit `e38b1bb`) with B (the [pairing ID candidate](specs/001a-receiver-eligibility.md)). Each folder in `dist/001a` contains a file named `FreeAir.exe`. Check `SHA256SUMS` against `Get-FileHash` after transferring. The separate B test binary runs with `-test.v` and needs no receiver launch.

1. Keep the same Windows account, executable path, adapter, port, name and firewall rules throughout. Run one receiver at a time. Stop any existing receiver with Ctrl+C. Watch both services with the [Bonjour commands](research/002-airplay-service-discovery.md) and confirm removal between runs.
2. Start A, then B, then A again, copying each into the same launch path. Use the same command every time. On a trusted LAN with a Public profile, for example, use `.\FreeAir.exe --interface 5 --allow-public --verbose` if 5 is the selected index. Preserve both identity files across runs.
3. Record each start time. Resolve both service instances afresh. Confirm the only TXT difference is a lowercase UUIDv4 in the AirPlay `pi` field for B. Record presence only. Keep the Mac menu closed for 15 seconds, then open it for 15 seconds without selecting a device. Note actual visibility separately.
4. Compare fresh Mac log events for each time window. For example, run the command below on macOS during the experiment. Keep identifiers and raw logs private.

```sh
/usr/bin/log stream --style compact --predicate 'process == "AirPlayXPCHelper" AND category == "APBonjourCache"'
```

### Results · 2026-12-13

Times below are Mac log timestamps in local time. The operator confirmed menu visibility for each run.

| Run | AirPlay pi observed | Both records resolved | APBonjourCache | Menu visible | Withdrawal |
| --- | --- | --- | --- | --- | --- |
| A1 | Absent | Yes | Missing ID at 13:31:51 | No | Not independently verified |
| B | Valid UUIDv4 | Yes | Inconclusive | No | Both services absent before A2 |
| A2 | Absent | Yes | Missing ID at 15:12:56 | No | Final run |

Adding `pi` alone did not make the PC appear. A missing-ID event at 15:00:25 could not be tied to a fresh B record. Later cache refreshes gave no receiver-specific verdict. The working TV also elicited an unpaired-device cache message while remaining visible. Cache messages alone cannot establish menu eligibility.

The comparison is complete. Step 001 remains open. [Gemini’s follow-up analysis](research/005-post-001a-diagnostics.md) examines RAOP parsing and endpoint creation outside the original cache log filter. See the [evidence review](research/README.md#reading-the-diagnostic-evidence) for the proposed isolation test.

## Step 001B · AirPlay-only experiment

The [approved experiment](specs/001b-airplay-only.md) compares the preserved 001A B executable (control) with a candidate omitting RAOP. Both advertise the same AirPlay TXT record, including the pairing ID. See [research 005](research/005-post-001a-diagnostics.md) for the earlier error sequence.

1. Verify the control matches the 001A B hash in `dist/001a/SHA256SUMS`. From `dist/001b`, run `shasum -a 256 -c SHA256SUMS`. On Windows compare the deployed executable with `Get-FileHash`. The candidate test executable can be run separately with `-test.v`.
2. Keep the 001A account, receiver name, identity files, executable path, adapter, TCP port and firewall settings unchanged. Use a name within the old 50-byte limit for both builds. Run control, candidate, control. Before each launch confirm the previous receiver has disappeared from both Bonjour browsers.
3. Start the Mac log stream below before each launch. Resolve the AirPlay TXT record and check that RAOP appears only for the control. Keep the menu closed for 15 seconds, then open it for 15 seconds without selecting anything. Record actual menu visibility. Stop with Ctrl+C and verify withdrawal.
4. Match events by receiver and timestamp. Record RAOP error -6727, endpoint creation and any logged preselection requests separately. Redact identifiers and keep raw logs local. Missing events alone cannot establish that a request never occurred.

```sh
/usr/bin/log stream --info --style compact --predicate 'process == "AirPlayXPCHelper" AND (subsystem == "com.apple.airplay" OR subsystem == "com.apple.CoreUtils")'
```

### Results · 2026-12-13

| Run | Observed services | RAOP error | Endpoint logged | Preselection request logged | Menu visible |
| --- | --- | --- | --- | --- | --- |
| Control 1 | AirPlay and RAOP | Yes | No | No | No |
| Candidate | AirPlay only | No | No | No | No |
| Control 2 | AirPlay and RAOP | Yes | No | No | No |

[Gemini’s timeline](research/006-001b-airplay-only-results.md) documents withdrawal between runs. In both controls, error `-6727` coincided with RAOP TXT arrival. The candidate retained `pi` and still triggered the missing pairing ID warning. The AirPlay-only candidate is the next baseline. Screen Mirroring eligibility remains unresolved.

## Step 001C · System pairing ID

The [001C experiment](specs/001c-system-pairing-id.md) uses the 001B candidate as the control. Both builds publish only AirPlay. The sole intended difference is the candidate's independent `psi` field.

1. From `dist/001c`, run `shasum -a 256 -c SHA256SUMS`. Check the Windows copy with `Get-FileHash`. Run `candidate/discovery.test.exe -test.v` on Windows for native checks.
2. Stop the previous receiver. Confirm withdrawal before each launch, including any old RAOP instance. Run control, candidate, control in order, with the same Windows user, executable path, name, interface and port. Preserve identity files and firewall rules.
3. Use the 001B Mac log stream and menu timing above. Resolve the AirPlay TXT record each time. Compare the unchanged five fields locally. For the candidate verify a sixth field, `psi`, containing a lowercase UUIDv4 distinct from `pi`. Keep actual IDs out of test reports.
4. Correlate each fresh TXT arrival with cache events. Record endpoint creation, preselection requests and actual menu visibility separately. Silence is inconclusive. A changed cache message alone cannot establish eligibility.

### Results · 2026-12-13

| Run | Observed psi | Cache message (Mac local time) | Endpoint logged | Preselection request logged | Menu visible |
| --- | --- | --- | --- | --- | --- |
| Control 1 | Absent | Missing pairing ID at 17:58:52.499 | No | No | No |
| Candidate | Distinct UUIDv4 | Non-cacheable at 18:31:38.538 | No | No | No |
| Control 2 | Absent | Missing pairing ID at 18:34:47.567 | No | No | No |

The Mac logged withdrawal at 18:31:11.417 and 18:34:16.079. All runs resolved AirPlay on TCP 7000 without a matching RAOP service. Adding `psi` changed the cache classification reversibly. The operator confirmed that FreeAir was absent from Screen Mirroring in all three runs. No endpoint or preselection event attributable to FreeAir was observed in the sampled logs.
