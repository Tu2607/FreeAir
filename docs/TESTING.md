# Testing

Use [MVP section 10](specs/freeair_spec.md) for the ordered checks and acceptance targets. Record results for each platform before advancing. The AirPlay results below do not count toward MVP verification.

## General Go checks

Run applicable checks from the repository root.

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

The default build uses the [frozen discovery profile](#frozen-discovery-baseline--001f). Follow the [README](../README.md#build-from-source) for the current executable. The numbered trials below preserve historical results. Their experimental tags and packaging commands belong to the Git snapshot `discovery-001f` and may require archived artifacts. Current builds have no profile selectors.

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

## Step 001D · Feature bit 47

The [diagnostic build](specs/001d-feature-bit-47.md) changes only the AirPlay `features` value. Use the verified **001C candidate** as both controls. The older 001C control lacks `psi`.

From the repository root on macOS, package the experiment with Go 1.26.6. Stop if any check fails. The archived 001C build is required.

```sh
(
  set -e
  (cd dist/001c && shasum -a 256 -c SHA256SUMS)
  mkdir -p dist/001d/control dist/001d/candidate
  cp dist/001c/candidate/FreeAir.exe dist/001d/control/
  export CGO_ENABLED=0 GOOS=windows GOARCH=amd64
  go build -trimpath -tags freeair_001d -o dist/001d/candidate/FreeAir.exe ./cmd/freeair
  go test -c -trimpath -tags freeair_001d -o dist/001d/candidate/discovery.test.exe ./internal/discovery
  cd dist/001d
  shasum -a 256 control/FreeAir.exe candidate/FreeAir.exe candidate/discovery.test.exe > SHA256SUMS
  shasum -a 256 -c SHA256SUMS
)
```

1. On Windows, verify each transferred binary with `Get-FileHash -Algorithm SHA256` against the Mac manifest. Run the candidate's `.\discovery.test.exe -test.v` before starting the trial.
2. Use a trusted LAN. Run control, candidate, control with the same Windows user, launch path, identity files, name, adapter, TCP 7000, firewall rules and Mac build. Check the deployed hash before each launch. Keep the existing Public profile opt-in if applicable.
3. Start the [001B log stream](#step-001b--airplay-only-experiment) and [Bonjour browsers](research/002-airplay-service-discovery.md) before launch. Resolve each new AirPlay advertisement. Verify no matching RAOP service and compare all six TXT fields locally. Only `features` should change, from `0x80,0x0` to `0x80,0x8000` and back.
4. Keep Screen Mirroring closed for 15 seconds after arrival, then open it for 15 seconds without selecting a receiver. Record visibility. Stop with Ctrl+C, confirm Bonjour removal and check that `Get-NetTCPConnection -State Listen -LocalPort 7000` no longer shows the receiver before switching builds.
5. Record arrival and withdrawal times, cache classification, parser errors or missing keys, endpoint creation, observed preselection TCP contact and menu visibility separately. Keep raw logs local and redact identifiers. Repeat any run with an unverified record or withdrawal. A consistent difference from both controls supports an effect on that signal alone. Missing log events are inconclusive.

### Results · 2026-12-13

Mac local times. The operator confirmed absence from Screen Mirroring in all three runs.

| Run | TXT arrival | Features | Cache token | Cache classification | Bonjour withdrawal |
| --- | --- | --- | --- | --- | --- |
| Control 1 | 20:02:42 | `0x80,0x0` | `gA` | Non-cacheable | 20:10:54 |
| Candidate | 20:15:41 | `0x80,0x8000` | `gAAAAACA` | Non-cacheable | 20:28:17 |
| Control 2 | 20:38:02 | `0x80,0x0` | `gA` | Non-cacheable | Still running at observation |

All three resolved on TCP 7000 with identical remaining TXT fields and no matching RAOP service. Bit 47 changed the logged feature vector reversibly. It was insufficient on this baseline to change cache classification or make FreeAir visible. No sampled logs established a FreeAir-specific TXT error, endpoint creation or preselection request. The same generic transport metrics errors appeared in each run without a FreeAir attribution.

Windows native test results, deployed hashes and local listener closure were not independently confirmed. Detailed discovery began at different intervals after arrival, so timing was not controlled.

## Step 001E · Full AirPlay TXT record

The [approved 001E experiment](specs/001e-full-record.md) compares the verified 001C control with its six TXT keys against the candidate with the full 20-key profile. The control is archived as `dist/001d/control/FreeAir.exe`. The 001E build uses `freeair_001e`, mutually exclusive with `freeair_001d`. Normal and 001D records must remain unchanged. The values and identity rules are specified in 001E.

From the repository root on macOS, package the experiment with Go 1.26.6. Stop if any check fails. This requires the archived control. `-trimpath` matches the established 001D packaging procedure.

```sh
(
  set -e
  (cd dist/001d && shasum -a 256 -c SHA256SUMS)
  mkdir -p dist/001e/control dist/001e/candidate
  cp dist/001d/control/FreeAir.exe dist/001e/control/
  export CGO_ENABLED=0 GOOS=windows GOARCH=amd64
  go build -trimpath ./...
  go build -trimpath -tags freeair_001d ./...
  go build -trimpath -tags freeair_001e -o dist/001e/candidate/FreeAir.exe ./cmd/freeair
  go test -c -trimpath -tags freeair_001e -o dist/001e/candidate/discovery.test.exe ./internal/discovery
  cd dist/001e
  shasum -a 256 control/FreeAir.exe candidate/FreeAir.exe candidate/discovery.test.exe > SHA256SUMS
  shasum -a 256 -c SHA256SUMS
)
```

The normal and 001D commands above are compile checks. Confirm through tests that normal emits its exact baseline record, 001D emits its established record, and 001E emits the specified 20-key map. Verify `fex` against both feature words, persistent `gid` and `pk` behavior, malformed identity rejection and identifier collision handling. Run vet and portable race tests as required by the approved spec, then run the candidate's native test executable with `-test.v` on Windows. Check transferred SHA-256 values before launch.

After verifying prior service withdrawal, run the candidate once on a trusted LAN. Keep the same Windows account, executable path, identity files, name, adapter, port, firewall policy and Mac build as the control. Start the [001B log stream](#step-001b--airplay-only-experiment) and Bonjour browsers. Resolve the fresh advertisement, verify all 20 TXT values and absence of RAOP, and observe Screen Mirroring closed for 15 seconds after arrival, then open for 15 seconds without selecting the receiver. Confirm Bonjour withdrawal and listener closure after Ctrl+C. Record arrival and withdrawal, cache classification, parser errors, endpoint creation, attributable preselection TCP contact and menu visibility separately. Redact identifiers and keep raw logs local. Treat missing events as inconclusive. Repeat the control and candidate only if there is a meaningful signal or uncertainty. Menu eligibility requires actual Screen Mirroring visibility.

### Initial 001E observation · 2026-12-13

The Mac logged prior PTR removal at 21:34:43, fresh PTR and TXT arrival at 21:36:30 and an immediate change from the earlier non-cacheable classification to **unpaired**. Detailed discovery ran from 21:36:44 to 21:36:51. At 21:38:53 the Mac resolved all 20 expected fields on TCP 7000 with no matching RAOP service. The sampled connection at 21:38:04 targeted a different host. No sampled endpoint creation, parser failure or preselection connection was attributable to FreeAir.

The tester confirmed that **FreeAir was absent from Screen Mirroring**. The [visible TV in research 005](research/005-post-001a-diagnostics.md) also logged unpaired, but macOS created an AirPlay endpoint for it. The cache change alone does not establish menu eligibility. Deployed hashes, Windows native tests and final shutdown remain unverified. Confirm the classification against the six-key control and repeat 001E before trimming.

## Step 001F · 13-key AirPlay TXT record

The [approved 001F experiment](specs/001f-13-key-record.md) removes seven fields from the 001E candidate while preserving the other 13 exact keys and values. The diagnostic tag `freeair_001f` is mutually exclusive with `freeair_001d` and `freeair_001e`. Normal, 001D and 001E records must remain unchanged.

Package from the repository root on macOS with Go 1.26.6. Stop if any check fails. This requires the archived 001E candidate and checksum manifest.

```sh
(
  set -e
  (cd dist/001e && shasum -a 256 -c SHA256SUMS)
  mkdir -p dist/001f/control dist/001f/candidate
  cp dist/001e/candidate/FreeAir.exe dist/001f/control/
  export CGO_ENABLED=0 GOOS=windows GOARCH=amd64
  go build -trimpath ./...
  go build -trimpath -tags freeair_001d ./...
  go build -trimpath -tags freeair_001e ./...
  go build -trimpath -tags freeair_001f -o dist/001f/candidate/FreeAir.exe ./cmd/freeair
  go test -c -trimpath -tags freeair_001f -o dist/001f/candidate/discovery.test.exe ./internal/discovery
  cd dist/001f
  shasum -a 256 control/FreeAir.exe candidate/FreeAir.exe candidate/discovery.test.exe > SHA256SUMS
  shasum -a 256 -c SHA256SUMS
)
```

Verify the exact 13-key map, its seven-key difference from 001E, identity validation and rejection of combined diagnostic tags. Run vet and portable race tests. Verify transferred hashes and run the candidate native discovery test executable with `-test.v` on Windows before any live trial.

### Live gate

Complete the pending 001E comparison before launching 001F. On a trusted LAN, use the same Windows account, identity files, launch path, adapter, port, firewall policy and Mac build. Run the archived six-key 001E control, then repeat the 20-key 001E candidate. Confirm fresh TXT and service withdrawal between runs, including listener closure. Proceed to 001F only if the 001E candidate reproduces the unpaired classification and the control does not. Bring any other outcome back for review.

Run 001F with the same setup and the [15-second closed and 15-second open menu timing](#step-001e--full-airplay-txt-record). Resolve all 13 expected keys and verify there is no RAOP service. Observe Screen Mirroring without selecting the receiver. Record classification, parser errors, endpoint creation, attributable preselection contact, menu visibility, withdrawal and listener closure separately. Keep raw logs and identifiers local. Compare with the confirmed 001E run. If unpaired classification persists, the removed fields were dispensable together for that signal under these conditions. If it changes, repeat the comparison before attributing the difference to the group. This trial cannot identify an individual field. Menu eligibility requires actual Screen Mirroring visibility.

### Initial 001F observation · 2026-12-13

**The tester saw FreeAir in the native macOS Screen Mirroring menu.** At the tester's direction, this trial used the recorded 001E observation and skipped the planned six-key control and 001E repeat.

At 22:31:34.902 PST the Mac logged fresh AirPlay PTR and TXT arrival. It classified the receiver as unpaired at 22:31:34.903 and created both `APEndpoint-AP` and `APEndpoint-RC` at 22:31:34.906. At 22:32:06 a Bonjour lookup resolved exactly the 13 retained 001E values on TCP 7000. No matching RAOP service appeared. The sampled logs showed no attributable preselection TCP connection.

This establishes initial discovery success on this setup. Both 001E and 001F logged unpaired. The trial does not identify a causal field or establish repeatability. Deployed hashes, native Windows tests, withdrawal and listener closure remain unverified. Pairing and streaming are outside this trial.

At 22:39:55, about 8 minutes 20 seconds after arrival, a second Mac lookup found one matching AirPlay instance with all 13 keys on TCP 7000 and no matching RAOP service. The Mac logged `TransportTypeForMetrics` errors for both endpoints despite successful visibility. Ten shuffled runs of the portable 001F suite passed with the race detector. The follow-up trials are recorded below.

At 22:41:43.319 PST the Mac logged Bonjour PTR removal. One millisecond later it removed both the AP and RC endpoints and cleared their state. A six-second follow-up browse found other services but no matching receiver, and the AirPlay lookup returned no result. This confirms Mac-side withdrawal. The interval from Ctrl+C to withdrawal, menu disappearance and Windows listener closure were not independently measured.

On the first 001F restart, the Mac logged fresh PTR arrival at 22:43:27.746 PST, TXT arrival and unpaired classification at 22:43:27.747, and creation of both AP and RC endpoints at 22:43:27.748. At 22:43:50 a five-second browse found one matching AirPlay instance and no matching RAOP service. TCP port 7000 and all 13 TXT values, including the five persistent identifiers, matched the first run. The tester confirmed menu visibility on restart.

On the second shutdown the tester reported that the menu entry lingered. The Mac logged PTR removal at 22:47:15.820 and removal of both endpoints at 22:47:15.821. Detailed discovery started at 22:47:17 and 22:47:34 without a logged return of the receiver. A five-second Bonjour check at 22:48:19 found other AirPlay services but no matching advertisement or successful lookup. Menu disappearance time and cause remain unknown.

The tester confirmed the entry persisted after closing and reopening Control Center. Four detailed discovery cycles completed after withdrawal, the last ending at 22:49:46, with no logged return of the receiver. A further Bonjour browse at 22:49:55 found no matching AirPlay or RAOP instance. Treat menu presence alone as insufficient evidence of a fresh launch.

### 001F custom name · 2026-12-13

With the same identities and all 13 TXT values unchanged, Bonjour reported the custom service name at 22:51:49.561 PST. Both endpoints were created under that name at 22:51:49.562. The first detailed discovery interval ran from 22:51:56 to 22:52:10. At 22:52:33 the custom instance resolved to the original host on TCP 7000 and the old instance did not resolve. At 22:52:39.368 Control Center logged creation of the renamed mirroring display, 49.807 seconds after Bonjour arrival. The tester confirmed the displayed name switched after an initial delay. This interval measures two log events, not a fixed refresh period or the exact time of the visible change.

### 001F selection attempt · 2026-12-13

The tester selected the renamed receiver and reported a connection failure. At 22:55:44.956 PST the Mac activated the endpoint for screen use. It tried IPv6 first and connected over IPv4 to TCP 7000 at 22:55:45.145. The sender logged `PairVerify client M1` and `CombinedGetInfoWithPairing: yes` at 22:55:45.152. Its HTTP client reported writing 283 header bytes and 40 body bytes, then `kConnectionErr` (-6753) at 22:55:45.153. This is consistent with the close-only listener. The logs did not establish the request method or path, a separate pair-setup exchange or successful pairing. The advertisement still resolved at 22:56:13. The tester confirmed that the receiver remained selectable in Screen Mirroring after the failure.

### Frozen discovery baseline · 001F

On 2026-12-13 the tester accepted the [13-key 001F profile](specs/001f-13-key-record.md) as the reference for future discovery comparisons. Preserve its TXT values, identity behavior and AirPlay-only registration when comparing later session work. Verify a fresh Bonjour arrival and endpoint creation alongside menu visibility because the menu can retain withdrawn receivers.

The archived Windows AMD64 candidate at `dist/001f/candidate/FreeAir.exe` has SHA-256 `fd0d74c89714dca5602c42fad315b84b554010b4081d15d3944afc04d1494b64`. A local Go 1.26.6 rebuild with `-trimpath -tags freeair_001f` matched it byte for byte before freezing. Go may embed different VCS metadata on later builds. The Windows deployment hash, native test results and local listener closure remain unverified. No single removed field has been established as causal. The discovery public key has no retained private key and cannot authenticate a session.

### Consolidation check

The untagged implementation produced identical service records to the tagged 001F snapshot using the same temporary identity files across three names and two ports. The macOS race suite, host and Windows vet, and Windows AMD64 executable and test cross-builds passed. The live observations above belong to the frozen binary.

## Subsequent discovery experiments

Use the last verified record as the baseline and run each new candidate once by default. Verify withdrawal between builds, resolve fresh TXT and record the Mac logs and menu result. Repeat a control when a signal changes, the baseline is uncertain or observations conflict. If several fields change together, isolate the contributing fields before assigning a cause.

## Step 002 Stage 1 · Observe connection requests

The [Stage 1 build](specs/002-session-authorization.md#work-sequence-and-live-gates) keeps the frozen 001F advertisement. It logs each request on TCP 7000 and never pairs. Portable tests cover request framing limits, pipelined requests, CSeq injection, log redaction, the connection limit and shutdown of held connections. A 60-second fuzz run of the request parser found no failures.

1. Verify `dist/002-stage1/SHA256SUMS` against `Get-FileHash` on the PC. Run `.\discovery.test.exe -test.v` there.
2. Start `.\FreeAir.exe --verbose` with the usual adapter options. Confirm Screen Mirroring still lists the PC.
3. On the Mac, start the [001B log stream](#step-001b--airplay-only-experiment), then select FreeAir once. Note whether the Mac shows a code prompt or an error.
4. Copy the console request lines. They contain no identifiers or body contents, but check before sharing. Record the matching Mac log lines locally.
5. Press Ctrl+C and confirm withdrawal and listener closure.

### Stage 1 results · 2026-12-14

At 00:58:55 PC local time the Mac (AirPlay/1005.13.5) opened one connection and sent four requests.

| CSeq | Request | Body | FreeAir reply |
| --- | --- | --- | --- |
| 0 | `POST /pair-verify`, `X-Apple-HKP: 3`, `X-Apple-CombineGetInfo` present | 40-byte TLV8: Method (1 byte), State (1 byte), PublicKey (32 bytes) | 200, State 2 with Authentication error |
| 1 | `GET /info` | 70-byte binary plist | 501 |
| 2 | `GET /info` | 70-byte binary plist | 501 |
| 3 | `POST /pair-pin-start`, `X-Apple-HKP: 3`, `X-Apple-SupportedPINLengths` present | Empty | 501 |

No code prompt appeared. The Mac used normal HomeKit pairing (`X-Apple-HKP: 3`), not transient pairing. Rejecting pair-verify made it request a code, so flags `0x244` with bit 48 still set was enough to reach the PIN path. The 501 to pin-start most likely ended the attempt. The follow-up build accepts `pair-pin-start` with 200 and prints a throwaway code so the prompt and the pair-setup request can be observed. Pairing still fails by design.

The Mac log for the same attempt showed `isPeerKnown: no`, pairing flags `0x4D` (MFi, System, PerDevice, UserSession) and pair-verify M1 with Method 7. It treated the State 2 error as `kNotFoundErr` because no receiver public key came back. It then sent `GET /info` (`apsession_fetchInfo`) and, after both returned 501, started "Pair-setup over Infra" with `pair-pin-start`. The 501 there ended activation after 146 ms with `Not Implemented`. The Mac did not need `/info` to succeed before trying pair-setup.

### Stage 1 follow-up results · 2026-12-14

With `pair-pin-start` accepted, the Mac logged `Setting PIN length to 4`, treated the empty 200 as `Unauthorized` and asked its authorization delegate for a code. The code prompt appeared. About 3 seconds after code entry it opened a new connection, sent `GET /info` (501), then "Control pair-setup CU, type 3" with pairing flags `0x4D` (MFi, System, PerDevice, UserSession). Pair-setup M1 carried Method `0x01` and State `0x01`, with `X-Apple-HKP: 3` and a plist `Content-Type` on a TLV8 body. FreeAir's 501 ended activation.

In HomeKit pairing, Method 1 is pair-setup with MFi authentication. The receiver must sign with an Apple-certified authentication chip, which FreeAir cannot do. The advertised feature bit 51 (SupportsUnifiedPairSetupAndMFi) is the likely cause. Bit 43 was not tested separately.

### Stage 1C · Feature bit 51 cleared

Diagnostic candidate in `dist/002-stage1c`. The only advertisement change from 001F is `features=0x7F8AD0,0x383CB46` (bit 51 cleared). The console now also prints the value of one-byte TLV items such as Method and State.

1. Verify the hashes and run `discovery.test.exe -test.v`.
2. Stop the previous receiver and confirm withdrawal. Start the candidate. Resolve the fresh TXT record on the Mac and confirm only `features` changed. Record Screen Mirroring visibility.
3. Select FreeAir, enter any code, and record the pair-setup M1 Method value and the Mac's pairing flags.

Expected if bit 51 is the cause: FreeAir stays visible, the flags drop MFi, and M1 carries Method `0x00`. Bring any other result back for review.

#### Stage 1C results · 2026-12-14

At 01:12:53 PC-adjacent Mac time the Mac logged fresh PTR and TXT arrival, then `Ignoring device found unpaired` for FreeAir. No endpoint was created and the code window never appeared. With the 001F mask the same Mac had classified FreeAir as unpaired and still created endpoints. Clearing bit 51 alone removed FreeAir from Screen Mirroring, so this Mac lists an unpaired receiver of this shape only when it advertises unified pair-setup with MFi. The source reverts to the 001F mask. Whether the Mac enforces the MFi proof in pair-setup M4 can only be tested once SRP pair-setup exists.

## Step 002 Stage 3 · Pairing build

`dist/002-stage3` keeps the 001F TXT record except `pk`, which now comes from the new DPAPI-protected receiver key. It implements pair-pin-start, pair-setup M1–M6, pair-verify and the encrypted control channel. Portable tests cover SRP against the HomeKit ADK test vector, full in-process pairing and verification, wrong codes, lockout, unknown senders, transient and out-of-order pair-setup, trust-store corruption, frame tampering, and fuzzing of TLV8 and request parsing.

1. Verify the hashes and run `discovery.test.exe -test.v` on the PC. It exercises DPAPI.
2. Start FreeAir and confirm it still appears in Screen Mirroring with the new `pk`.
3. Select it and enter the code printed in the console. Record the console output and the Mac's `APPairingClientCoreUtils` lines after pair-setup M4. This shows whether the Mac accepts M4 without MFi.
4. If pairing completes, select FreeAir again. It should verify without a code, and the console should log `(encrypted)` requests. Then run `--forget-senders` and confirm the code is requested again.

### Stage 3 results · 2026-12-14

The new receiver key kept FreeAir visible. The Mac requested `pair-pin-start` (supported code lengths `4,6`), the console showed a code, and the tester entered it. Pair-setup M1 used Method 1. FreeAir's SRP M2 was accepted, the Mac's M3 proof verified against the real code ("code accepted"), and FreeAir returned M4 with its proof and no MFi data. The Mac logged `MFi verify failed: kNotFoundErr`, then `kMFiVerifyErr` and `kFigEndpointError_AuthenticationFailed`, and never sent M5.

The code-based SRP exchange is correct against a real Mac. With this advertisement, macOS enforces MFi authentication in pair-setup M4. Only Apple-certified receivers can supply that signature. Clearing bit 51 avoids the MFi method but makes macOS ignore the unpaired receiver ([Stage 1C](#stage-1c--feature-bit-51-cleared)). The HomeKit pairing route is closed for an uncertified receiver unless another advertisement lets macOS list an unpaired receiver without MFi.
