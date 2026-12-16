# QUIC transport results

Step [002](../specs/002-quic-transport.md) replays the [001 loss cases](quic-recovery-baseline.md) against the production `pkg/proto` and `internal/transport` code. **All four loss cases recovered within 250 ms on Windows AMD64, macOS ARM64 and Linux AMD64.** These loopback results exclude capture, hardware decoding, display and LAN latency.

## Replay

Each loss row contains 30 trials. Times in milliseconds start at the packet drop or, for blackouts, when the relay resumes forwarding. They end when the synthetic decoder verifies the picture payload. The relay used a 1 Gbps ceiling per direction, 1 ms delay each way and an 8 MiB queue. Qlog confirmed every injected loss. No trial needed a repeat for an unconfirmed injection.

### Windows AMD64

The native Windows run passed all 120 loss trials on the first attempt. The full replay took 352.63 s.

| Case | Median | p95 | Maximum |
| --- | ---: | ---: | ---: |
| One middle packet | 7.67655 | 8.636 | 8.648 |
| Last 400 payload bytes | 31.94735 | 33.2136 | 33.2168 |
| 50 ms blackout | 57.4728 | 61.228 | 63.6338 |
| 200 ms blackout | 29.417 | 38.096 | 122.0525 |

The steady control delivered 3,600 pictures in 60.0004021 s. The relay queue peaked at 713,634 bytes. Both UDP buffers reached 8 MiB. The separate 8 MiB IDR replacement test passed in 38.4189 ms.

### macOS ARM64 (before the superseded replacement retry fix)

| Case | Median | p95 | Maximum |
| --- | ---: | ---: | ---: |
| One middle packet | 10.96 | 11.82 | 11.87 |
| Last 400 payload bytes | 31.21 | 31.83 | 32.10 |
| 50 ms blackout | 68.80 | 72.18 | 73.54 |
| 200 ms blackout | 39.82 | 44.98 | 47.98 |

The steady control delivered 3,600 pictures in 60.0011 s at about 100 Mbps, with a 1 MB IDR every five seconds. The relay queue peaked at 585,402 bytes. The 8 MiB socket buffers were granted in full. No refresh occurred during the trailing idle periods.

The uninstrumented 8 MiB replacement test completed in 46.52 to 66.80 ms over five runs, inside the 100 ms stall deadline and without a duplicate request.

### Linux AMD64 (initial run)

| Case | Median | p95 | Maximum |
| --- | ---: | ---: | ---: |
| One middle packet | 16.95 | 20.35 | 20.50 |
| Last 400 payload bytes | 32.41 | 33.58 | 33.78 |
| 50 ms blackout | 78.21 | 83.81 | 85.36 |
| 200 ms blackout | 51.44 | 62.63 | 74.81 |

The steady control delivered 3,600 pictures in 60.0005 s at about 100 Mbps, with a 1 MB IDR every five seconds. The relay queue peaked at 198,070 bytes. The 8 MiB socket buffers were granted in full. No refresh occurred during the trailing idle periods. An earlier run of the same code gave the same pattern, with p95 values of 20.42, 34.01, 88.42 and 62.57 ms.

The uninstrumented 8 MiB replacement test completed in 33 to 37 ms over five runs, inside the 100 ms stall deadline and without a duplicate request. Under the race detector the same transfer exceeds the deadline. That test now skips under `-race`, as with the other timing gates.

## Fixes found during verification

- Retiring a visible replacement during a configuration change left retries suppressed. The receiver now restores the retry timer while preserving the original attempt count and deadline. `TestReceiverRetriesAfterSupersededReplacement` timed out before the fix and passed five consecutive runs afterward, including successful decode under the new configuration. The full Mac race suite and Mac and Windows vet checks passed. The Mac and Linux replays predate this fix. The Windows replay includes it.

- `IsGOPStart` rejected IDR pictures with more than one slice. It now accepts repeated slices of the same IDR type. Annex B parsing now rejects input that does not begin with a start code, empty NAL units, a set forbidden bit and a zero temporal ID. A fuzz target checks that every accepted GOP start is also an IDR.
- In the short default replay, the tail fault sometimes landed on a non-video datagram, likely a path MTU probe early in the connection. Qlog verification correctly flagged it. The replay now reports such trials and repeats them up to five times instead of failing. Recovery was never affected.
- Rapid consecutive `SESSION_CONFIG` updates previously terminated the session if a prior configuration's IDR was still decoding. The receiver now supersedes the pending configuration, retires any GOP reader targeting the superseded configuration, and preserves the active-plus-one-pending bound.
- Overlapping GOP streams previously triggered unnecessary `REQUEST_IDR` messages if a newer GOP's IDR became visible before the older stream hit its stall deadline. Each GOP reader now tracks visibility independently of recovery state so a progressing newer IDR suppresses duplicate requests.

## Environment

- **macOS:** macOS 27.2.1 (ARM64), Go 1.26.6, quic-go v0.66.0, loopback only. `gofmt`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test -race -count=1 ./...`, 5/5 uninstrumented `TestLargeReplacement`, and full `FREEAIR_REPLAY=1` (120/120 loss trials + steady control) passed.
- **Linux:** Go 1.26.6 on Linux AMD64, quic-go v0.66.0, loopback only. `go vet ./...` and `GOOS=windows go vet ./...` passed. `go test -race -count=1 ./...` passed three consecutive times.
- **Windows:** AMD64 test binaries (`dist/proto.test.exe` and `dist/transport.test.exe`) cross-compiled with `CGO_ENABLED=0` passed both suites and the full replay on the PC, according to the supplied PowerShell output. The Windows binaries ran without race instrumentation.

## Reproduction

```sh
go vet ./...
go test -race -count=1 ./...
FREEAIR_REPLAY=1 go test -count=1 -timeout 12m -v -run '^TestReplay$' ./internal/transport
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o dist/transport.test.exe ./internal/transport
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o dist/proto.test.exe ./pkg/proto
```

On Windows, run these commands in PowerShell from the directory containing both binaries. Quote each dotted flag so PowerShell passes it as one argument.

```powershell
.\proto.test.exe '-test.v'
.\transport.test.exe '-test.v'
$env:FREEAIR_REPLAY = "1"
.\transport.test.exe '-test.v' '-test.run=^TestReplay$' '-test.timeout=12m'
Remove-Item Env:FREEAIR_REPLAY
```
