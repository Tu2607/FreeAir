# Testing

Use the [milestone checklist](#milestone-checklist) for the ordered checks and acceptance targets. Record results for each platform before advancing. Start with the [recovery baseline](specs/001-quic-recovery-baseline.md). Its synthetic decoder measures transport recovery only.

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

## Milestone checklist

Implement and verify in strict sequential order. Do not move to the next milestone until all verification checks for the current milestone pass.

### Milestone 1: Protocol & QUIC Transport Core (Cross-Platform Pure Go)
- Implement `pkg/proto` (`frame.go`, `control.go`) and `internal/transport` (`quic_config.go`, `sender.go`, `receiver.go`, `session_host.go`, `session_client.go`).
- **Verification:** `go test -race ./pkg/proto/... ./internal/transport/...` must pass unit tests covering:
  - Compare serialized headers with fixed byte sequences for the [wire format](ARCHITECTURE.md#video-wire-format). Include nonzero high bytes, back-to-back pictures and increasing frame IDs across GOPs with the same configuration.
  - Frame round trips, partial reads, concatenated records, invalid lengths, truncated input and bounded allocations.
  - Exercise enrollment with temporary identities. Verify pairing requires local opt-in on both sides, defaults to rejection and times out. Reject unsolicited prompts, concurrent viewers and key replacement. Never allow video or session negotiation during enrollment.
  - Verify the displayed SHA-256 fingerprints against the local and peer public keys in verbose mode. Test rejection, one-sided approval, certificate renewal with the same key and a changed key at the same IP.
  - Test [mutual TLS](ARCHITECTURE.md#device-trust) with temporary identities. Connect twice with the same identities. On both peers verify fresh certificate exchange and `DidResume == false` each time. Reject absent client certificates, substituted keys on either side, expired certificates and revoked peers, including on reconnect. Reject early data and verify no configuration or media escapes on failure.
  - Simulate interrupted trust updates and inaccessible private keys. Verify existing approvals survive interrupted writes and no peer is trusted automatically.
  - Exercise mutual authentication → `HELLO` → `SESSION_CONFIG` → multiple GOP streams, including a 1 MB IDR. Reject a stream starting with dependent video.
  - Verify periodic `STATUS` on the existing control stream during motion and idle. Reject reports before authentication. Stall writes and verify pending snapshots coalesce, control messages remain intact and a queued `REQUEST_IDR` takes priority over unsent status. Confirm reporting stops at session teardown.
  - Inject packet loss and verify repair on the current stream. Block an old GOP and verify control messages and a replacement GOP can progress independently. Test both possible completion orders, late old data and configuration changes.
  - Simulate decoder failure, a truncated stream, stalled refresh and a dropped final encoded update. Verify bounded retries, stream cancellation and cleanup. Verify legitimate idle periods do not cause repeated refreshes.

### Milestone 2: macOS Capture & Hardware Encode (`cmd/host` + `internal/capture`)
- Implement [spec 003](specs/003-macos-capture-encode.md).
- **Verification (on macOS):**
  - `go build -o freeair-host ./cmd/host` succeeds with zero clang/cgo warnings. `go vet ./...`, `go test -race ./...` and the Windows cross-build still pass.
  - Allow Screen Recording for the terminal, keep the desktop still and run the hardware tests. `TestIdleRefresh` requests three IDRs while the picture is static and requires each within 100 ms, without mouse or keyboard input.
    ```sh
    FREEAIR_CAPTURE=1 go test -count=1 -v ./internal/capture
    ```
    Then open [motion.html](../tools/capture-probe/motion.html) in a large Safari window and rerun `-run TestKeyframeInterval` to check an IDR about every 5 s during motion.
  - Record 5 s with `./freeair-host --dump-h265 test.h265 --duration 5s` and check it:
    ```sh
    ffprobe -v error -select_streams v:0 -show_entries stream=codec_name,profile,pix_fmt,width,height,has_b_frames,color_primaries,color_transfer,color_space,color_range test.h265
    ffprobe -v error -show_entries frame=pict_type,key_frame -of csv test.h265 | sort | uniq -c
    ```
    Expect `hevc`, `Main 10`, `yuv420p10le`, the exact native display size, `has_b_frames=0`, BT.709 `tv` range and only `I` and `P` frames. The recording plays in `ffplay`.
  - Repeat with `--resolution 1080p` and `720p`. Check the dimensions and that `ffplay` shows the whole desktop.
  - Confirm hardware encoding: `freeair-host` stays under 25% of one core in `top` (%CPU, where 100% is one core) at 1440p60 during continuous motion, sampled with `top -l 30 -s 1 -pid <pid>` while recording. The system's encoder and capture processes are not counted. Record the host's statistics, including 60 fps capture, and its peak memory.
### Milestone 3: Windows Native Renderer DLL (`native/win_renderer`)
- Implement `CMakeLists.txt`, `renderer_api.h`, `d3d11_presenter.*`, `hw_decoder.*`, and `renderer_api.cpp`.
- Add a tiny C++ standalone smoke test executable (`renderer_smoke.exe`) that reads a local `.h265` file (from Milestone 2) and feeds complete Annex-B pictures into the renderer.
- **Verification (on Windows):**
  - Verify decode without presentation preserves references. Test resize, shutdown and buffer reuse during slow rendering.
  - `cmake --build build --config Release` produces `win_renderer.dll` cleanly.
  - `renderer_smoke.exe test.h265` opens a window, renders crisp 1:1 frames, reports `hw_accelerated == 1` in `RendererStats`, and shows active Video Decode utilization in Windows Task Manager (Nvidia GPU).

### Milestone 4: End-to-End Go Client & LAN Streaming (`cmd/client` + `internal/clientwin`)
- Implement `window_windows.go`, `renderer_windows.go`, and `cmd/client/main.go`.
- **Verification (Mac → Windows over LAN):**
  - `go build ./cmd/client` succeeds on Windows without `cgo` (`CGO_ENABLED=0`).
  - Use [pairing mode](ARCHITECTURE.md#command-line-interface) on real devices. Compare fingerprints with `--verbose`, approve locally and reconnect. Also test the standard prompt without fingerprints. Restart both applications and verify automatic authentication. Forget the receiver on the Mac and verify the active stream stops and the old key cannot reconnect. Check logs for secret disclosure.
  - Verify key protection in Keychain and current-user DPAPI. Reject an unsupported 4K source without silently downscaling it.
  - Client connects to host over a single UDP port, negotiates native resolution, and sustains 60 fps during continuous motion.
  - Visual 1:1 check: display a 1-pixel checkerboard / sharp monospace text test pattern on macOS and confirm zero scaling blur on the Windows client.
  - Inject loss during motion and on the last update before idle. Verify the latest correct picture appears without further input. Target recovery within 250 ms of restored connectivity for a live session. Record whether QUIC repair or a fresh IDR restored playback. Test reconnection after session timeout separately.
  - Confirm the host observes the final presented frame ID after a single update followed by idle.
  - Verify all three playback settings, including a single typed character followed by inactivity. Check that the final update appears on schedule without requiring another frame.
  - Complete the [latency and soak test](#latency-and-soak-test).

## Latency and soak test

1. On wired gigabit LAN, film the Mac and PC together showing the same changing counter. Record display refresh rates, camera frame rate, resolution, workload and sample count. Report median and p95 glass-to-glass delay. Target under 50 ms at 60 fps with the default one-frame delay. Test under 16 ms as a stretch goal only at `--buffer-frames 0`.
2. Mirror continuously for at least one hour at default settings. Establish a baseline after warm-up. Repeat comparable motion and typing workloads periodically. Track latency, queue depth and age, process memory, GPU memory and goroutine counts on the applicable hosts.
   Compare each application with the [memory budget](ARCHITECTURE.md#memory-budget). Record steady-state and peak usage during normal playback and GOP replacement. Document the counters used, avoid double-counting shared surfaces and flag any unmeasured native or GPU allocations.
3. Introduce repeated temporary network impairments within the live session. After each, record time to the first correct image separately from time to baseline latency. Verify automatic recovery without restarting or replaying a growing backlog.
4. Compare equivalent healthy periods before and after each hitch and at the end. Fail for sustained latency drift, persistent extra queueing or unbounded resource growth. Verify session resources are released on disconnect.

## QUIC recovery baseline

Run the [approved experiment](specs/001-quic-recovery-baseline.md) from the repository root. Allow IPv4 loopback UDP and temporary qlog files. Go removes trial traces through the test temporary directory.

```sh
go vet ./...
go test -race -count=1 ./...
FREEAIR_BASELINE=1 FREEAIR_TRIALS=1 go test -race -count=1 -run '^TestBaseline$/^(drop-.*|blackout-.*|large-picture|broken|retry.*|repair-first|replacement-first|prewrite|exhausted|idle-refresh)$' ./internal/baseline
FREEAIR_BASELINE=1 go test -count=1 -timeout 25m -v -run '^TestBaseline$' ./internal/baseline
```

The final command runs the uninstrumented controls and 30 repetitions of each fault. Lines beginning with `{` contain JSON trial records. Use the subtest filter to rerun a case. Check the test exit status and trial counts before aggregating. Report an unconfirmed injection separately and repeat its series. Keep timing-sensitive healthy controls outside race instrumentation. See the [measured baseline](research/quic-recovery-baseline.md).
