# Testing

Use the [milestone checklist](#milestone-checklist) for the ordered checks and acceptance targets. Record results for each platform before advancing. Start with the [recovery baseline](specs/001-quic-recovery-baseline.md). Its synthetic decoder measures transport recovery only.

## General Go checks

Run Go checks from the repository root as packages land. The Go client cross-build applies from Milestone 4.

```sh
go vet ./...
go test -race ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/client ./cmd/clientapp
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
    Expect `hevc`, `Main 10`, `yuv420p10le`, the exact native display size, `has_b_frames=0`, BT.709 primaries and matrix, the `iec61966-2-1` (sRGB) transfer function, `tv` range and only `I` and `P` frames. The recording plays in `ffplay`.
  - Repeat with `--resolution 1080p` and `720p`. Check the dimensions and that `ffplay` shows the whole desktop.
  - Confirm hardware encoding: `freeair-host` stays under 25% of one core in `top` (%CPU, where 100% is one core) at 1440p60 during continuous motion, sampled with `top -l 30 -s 1 -pid <pid>` while recording. The system's encoder and capture processes are not counted. Record the host's statistics, including 60 fps capture, and its peak memory.
### Milestone 3: Windows Native Renderer DLL (`native/win_renderer`)
Run the [portable and Windows build commands](DEVELOPMENT.md#building-the-renderer). Require a warning-free native Release build and passing CTest. A cross-build alone cannot establish hardware behavior.

1. Generate fresh recordings on the Mac from a non-sensitive desktop. Keep motion visible for each run and include fine text. Use new filenames. Run from the project root after building the host.

   ```sh
   for size in native 1080p 720p; do
     ./freeair-host --resolution "$size" --duration 6s --dump-h265 "$size.h265" || break
   done
   ```

2. Transfer the files privately. From the Windows desktop, run the following in PowerShell with recordings in the working directory. Require exit code zero, hardware decode and matching reference-only, skipped, redraw and flush counters. Keep the window visible. The self-test requires an IDR followed by at least four dependent pictures. Run a Debug build under the debugger with Graphics Tools for D3D live-object output.

   ```powershell
   $player = ".\build\Release\renderer_smoke.exe"
   foreach ($size in 'native','1080p','720p') {
     & $player "$size.h265" --self-test
     if ($LASTEXITCODE) { throw "Failed $size" }
     & $player "$size.h265" --loop
     if ($LASTEXITCODE) { throw "Playback failed $size" }
   }
   ```

3. Check sharp 1:1 text at native size, F11 and Alt+Enter, aspect fit, minimize and restore. Esc advances to the next size. Without `--loop`, resize at EOF to verify the final image persists. Confirm Nvidia Video Decode activity in Task Manager. Record [measurements](research/windows-renderer.md) including memory during looping and resize. Delete private recordings when finished.

### Milestone 4: End-to-End Go Client & LAN Streaming (`cmd/client` + `internal/clientwin`)
- Implement [spec 006](specs/006-lan-streaming.md). Record results in [LAN streaming](research/lan-streaming.md).
- **In-process session on the Mac:** join the real host source, transport and playback scheduler with a fake screen and renderer. Use an address assigned to the Mac and a free UDP port. macOS may ask to allow incoming connections.
  ```sh
  FREEAIR_E2E=192.168.1.50:50001 go test -race -count=1 -v -run EndToEnd ./internal/hosting
  ```
- **On Windows, before streaming:** rebuild the DLL, run CTest and `renderer_smoke.exe <recording> --self-test`, then run `go test -count=1 ./internal/credstore ./internal/clientwin ./internal/viewer ./cmd/client ./cmd/clientapp`. [Prebuilt tests](DEVELOPMENT.md#testing-on-a-pc-without-go) work on a PC without Go.
- **Verification (Mac → Windows over LAN):**
  - `go build ./cmd/client` succeeds on Windows without `cgo` (`CGO_ENABLED=0`).
  - Use [pairing mode](ARCHITECTURE.md#command-line-interface) on real devices. Compare fingerprints with `--verbose`, approve locally and reconnect. Also test the standard prompt without fingerprints. Restart both applications and verify automatic authentication. Forget the receiver on the Mac and verify the active stream stops and the old key cannot reconnect. Check logs for secret disclosure.
  - Verify key protection in Keychain and current-user DPAPI. Reject an unsupported 4K source without silently downscaling it.
  - Connect over a single UDP port and negotiate native resolution. Run continuous motion at the 60 fps setting and record sustained presentation FPS and drops. Use the first integrated run to establish a performance baseline. Numerical performance goals guide tuning and do not gate Milestone 4.
  - Visual 1:1 check: display a 1-pixel checkerboard / sharp monospace text test pattern on macOS and confirm zero scaling blur on the Windows client.
  - Inject loss during motion and on the last update before idle. Verify the latest correct picture appears without further input. Target recovery within 250 ms of restored connectivity for a live session. Record whether QUIC repair or a fresh IDR restored playback. Test reconnection after session timeout separately.
  - Confirm the host observes the final presented frame ID after a single update followed by idle.
  - Verify all three playback settings, including a single typed character followed by inactivity. Check that the final update appears on schedule without requiring another frame.
  - Complete the [latency and soak test](#latency-and-soak-test).

### Milestone 5: Display Switching (`internal/hosting` + `internal/capture`)
- Implement [spec 007](specs/007-display-switch.md). Its automated tests run with `go test -race ./...`.
- The [end-to-end test](#milestone-4-end-to-end-go-client--lan-streaming-cmdclient--internalclientwin) also switches to a 1080p screen in the middle of a session.
- The default tests do not cover the macOS error codes and lock keys in `capture_darwin.m`. After each macOS update, switch the display once while the Mac is unlocked and once while it is locked. The stream must continue the first time and end the second time.
- **Verification (Mac → Windows over LAN):** run the [hardware checks](specs/007-display-switch.md#hardware-checks) together with those of [spec 008](specs/008-stand-in-resolution.md). Record results in [display switching](research/display-switching.md) and [stand-in resolution](research/stand-in-resolution.md).

#### Stand-in resolution checks

Use a Mac host build containing both [007](specs/007-display-switch.md#hardware-checks) and [008](specs/008-stand-in-resolution.md#hardware-checks). Run the [stand-in command](ARCHITECTURE.md#stand-in-resolution) as a normal user. Coordinate restarts with the viewer and save open work first.

1. Run `./freeair-host --stand-in-resolution status` on each HDMI input, including during a live stream. Confirm the viewer continues playing. Check the saved 1440p trial setting separately from the current display and verify that only the stand-in reports active. Also check status from a terminal without Screen Recording permission.
2. With the monitor on the Mac, compare unrelated preferences immediately before and after each change using the function below. Keep the display configuration stable during each comparison. Confirm the warning locally and enter the administrator password only at the sudo prompt.
3. Run `other_settings`, then `./freeair-host --stand-in-resolution reset`, then `other_settings` again. Require identical digests. Check that `status` shows no saved override. Restart with the monitor still connected to the Mac. Confirm the override is still absent before starting the stream. Switch away and back. Record the actual default size (previously 1920 × 1080) and verify the same session recovers both ways.
4. Repeat the comparison with `./freeair-host --stand-in-resolution 1440p`. Verify the saved pair before and after restarting with the monitor connected, then switch away and back. Require a 2560 × 1440 stand-in and run the remaining 007 checks. Verify that the command exits after each invocation and streaming never requests admin access.

For both changes, check `status` again after the monitor returns and at least 10 seconds later. Record any change in the saved values. In the [trials without a restart](research/stand-in-resolution.md#reset-without-restarting), the override returned about 6–8 seconds after the Dell reappeared.

```sh
other_settings() {
    python3 - <<'PYTHON'
import hashlib, plistlib
with open("/Library/Preferences/com.apple.windowserver.displays.plist", "rb") as f:
    settings = plistlib.load(f)
for key in ("DefaultVFBWide", "DefaultVFBHigh"):
    settings.pop(key, None)
print(hashlib.sha256(plistlib.dumps(settings, fmt=plistlib.FMT_BINARY)).hexdigest())
PYTHON
}
```

### Milestone 6: Desktop Apps (`cmd/hostapp` + `cmd/clientapp`)
- Implement [spec 009](specs/009-desktop-apps.md). Its automated tests run with `go test -race ./...`. The tests of the Windows launcher run only [on the PC](DEVELOPMENT.md#testing-on-a-pc-without-go).
- One test reads the source and fails if anything besides the stand-in setting can ask for administrator rights.
- **Verification (Mac → Windows over LAN):** build [both apps](DEVELOPMENT.md#building-the-desktop-apps) and run the [hardware checks](specs/009-desktop-apps.md#hardware-checks) from a standard user account. See the [results](research/desktop-apps.md).

## Latency and soak test

1. On wired gigabit LAN, film the Mac and PC together showing the same changing counter. Record display refresh rates, camera frame rate, resolution, workload and sample count. Report median and p95 glass-to-glass delay. Target under 50 ms at 60 fps with the default one-frame delay. Test under 16 ms as a stretch goal only at `--buffer-frames 0`.
2. Mirror continuously for at least one hour at default settings. Repeat the same motion and typing/idle sequence during minutes 5–10 (baseline), 25–30 and 55–60. Compare like workloads separately. Record latency, queue depth and age, FPS, drops, CPU usage, process and GPU memory, and goroutine counts for each window.
   Compare each application with the [memory budget](ARCHITECTURE.md#memory-budget). Record steady-state and peak usage during normal playback and GOP replacement. Document the counters used, avoid double-counting shared surfaces and flag any unmeasured native or GPU allocations.
3. Introduce at least three temporary network impairments between measurement windows. After each, record time to the first correct image separately from time to baseline latency. Verify automatic recovery without restarting or replaying a growing backlog. Record any recovery that extends into the next window.
4. Compare the three windows and check post-startup and post-hitch latency against an independent healthy run under matching conditions. This catches fixed playback lag as well as accumulating delay. Verify session resources are released on disconnect.
5. Fail for a crash, deadlock, unexpected disconnect, failed recovery, missing final update, persistent added delay or backlog, accumulating latency, confirmed resource leak or incomplete teardown.
6. Investigate suspicious trends before acceptance. For example, if memory or goroutine counts increase across both comparisons, inspect the time series and repeat the workload to distinguish a stable allocation plateau from continued growth. Document the evidence and keep acceptance pending while a trend remains unexplained. Use the first successful integrated run as the baseline for future regression limits.

## QUIC recovery baseline

Run the [approved experiment](specs/001-quic-recovery-baseline.md) from the repository root. Allow IPv4 loopback UDP and temporary qlog files. Go removes trial traces through the test temporary directory.

```sh
go vet ./...
go test -race -count=1 ./...
FREEAIR_BASELINE=1 FREEAIR_TRIALS=1 go test -race -count=1 -run '^TestBaseline$/^(drop-.*|blackout-.*|large-picture|broken|retry.*|repair-first|replacement-first|prewrite|exhausted|idle-refresh)$' ./internal/baseline
FREEAIR_BASELINE=1 go test -count=1 -timeout 25m -v -run '^TestBaseline$' ./internal/baseline
```

The final command runs the uninstrumented controls and 30 repetitions of each fault. Lines beginning with `{` contain JSON trial records. Use the subtest filter to rerun a case. Check the test exit status and trial counts before aggregating. Report an unconfirmed injection separately and repeat its series. Keep timing-sensitive healthy controls outside race instrumentation. See the [measured baseline](research/quic-recovery-baseline.md).

## Reference memory validation

Build the normal Mac recorder and Windows renderer per [Development](DEVELOPMENT.md#building-the-renderer). For diagnostics configure CMake with `-DFA_POOL_TRACE=ON` to print the actual texture dimensions and count. Run both CTest cases. Verify that a larger-reference legacy file uses the standard pool and a fresh FreeAir recording uses eight surfaces. Confirm incompatible SPS changes require reconfiguration. The original [comparison and validation results](research/windows-renderer.md#005-windows-desktop-comparison) describe the experimental builds.

### 005 pre-promotion validation

With the default recorder built as ./freeair-host, run `bash tools/capture-probe/record-005.sh` from the Mac project root. Keep non-sensitive motion visible on the main 2560 × 1440 display for three 10-second recordings. The script checks the dimensions, HEVC headers and decoding before writing a checksum manifest. Use a fresh output directory for each attempt.

On Windows, place native/win_renderer/validate.ps1 beside the trace-enabled smoke player and test executables. Copy the contents of build/ref005/validation privately beside validate.ps1 and run `.\validate.ps1` from that directory. Keep the screen awake and player visible. The script verifies the manifest, runs the splitter and self-test, then runs `renderer_smoke.exe native.h265 --stress` and a 30-minute fullscreen loop. Return only the results directory.

Stress uses 20 cycles through 1440p, 1080p and 720p, finishing at 1440p. It simulates minimized and restored render sizes, keeps the last presented picture and three candidates, advances four reference-only pictures, checks eviction and tests redraw, flush and stream replacement. Intentional skips apply only to the scripted tests. Check the soak for sustained 60 fps, zero drops, hardware decode, memory drift and sampled peaks. CIM sampling can miss brief spikes. Inspect the physical window separately for visual issues. Remove private recordings after validation.
