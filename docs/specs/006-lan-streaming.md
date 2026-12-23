# 006 — End-to-end client and LAN streaming

## Objective and scope

Deliver end-to-end macOS-to-Windows screen mirroring over a trusted LAN (wired Gigabit Ethernet as the acceptance target, plus a best-effort Wi-Fi measurement track) by combining the verified [QUIC transport](002-quic-transport.md), [macOS capture and encode bridge](003-macos-capture-encode.md), [Windows native renderer DLL](004-windows-renderer.md) and [promoted one-reference memory configuration](005-reference-memory.md).

This milestone implements:

1. **Persistent credential and trust storage (`internal/credstore`)** using macOS Keychain, Windows current-user DPAPI and atomic file-backed peer pins.
2. **Cross-process revocation enforcement** in `internal/transport` so `--forget` terminates an active session and blocks reconnects.
3. **macOS streaming host (`cmd/host`)** adding `--listen`, `--pair`, `--verbose` and `--forget` alongside the existing `--dump-h265` and `--list-displays` modes.
4. **Pure-Go Windows client (`internal/clientwin`, `cmd/client`)** with Per-Monitor DPI v2 Win32 window management, exe-directory bindings to `win_renderer.dll`, a portable playback timeline scheduler, live stats and `CGO_ENABLED=0` builds.
5. **End-to-end LAN and Wi-Fi verification**, resolving the [pre-Milestone 4 open questions](../ARCHITECTURE.md#before-milestone-4), confirming the promoted [automatic compact pool](../research/windows-renderer.md#promotion-verification) natively on Windows and validating the [latency and soak targets](../TESTING.md#latency-and-soak-test).

Out of scope: 4K output, audio streaming, input forwarding, NAT traversal, discovery broadcasts, GUI launchers and automatic fallback to software codecs. Receiver-initiated resolution-change negotiation and live macOS display-change callbacks are deferred as post-trial refinements once Milestone 4 establishes real LAN behavior.

## Work sequence and layout

1. **Credential and pin stores (`internal/credstore`):** atomic `FilePinStore` with OS file locking and compare-and-swap, macOS Keychain `IdentityStore` (`Security.framework`), Windows current-user DPAPI `IdentityStore` (`golang.org/x/sys/windows`) and fail-closed `!darwin && !windows` stub.
2. **Cross-process revocation (`internal/transport`):** start 250 ms pin checks immediately after admission on both endpoints and test revocation during negotiation and streaming under `-race`. Add the startup deadlines, picture arrival times, queue-depth snapshot, session cleanup hook and fatal-error path described below.
3. **Host streaming adapter and CLI (`cmd/host`):** `transport.Source` adapter over `internal/capture`, context-bounded capture startup, TOFU terminal prompt, `--listen`, `--pair`, `--verbose`, `--forget` and live 1-second stats including viewer `STATUS`.
4. **Portable client playback scheduler (`internal/clientwin/playback.go`):** arrival-offset timeline, `--buffer-frames` (0, 1, 2), catch-up/drop policy, periodic-IDR preservation vs. recovery flush, `SESSION_CONFIG` reconfiguration and `transport.Decoder` / `STATUS` integration — thoroughly race-tested on macOS.
5. **Windows native bindings and CLI (`internal/clientwin/*_windows.go`, `cmd/client`):** DPI-aware Win32 window (`F11`/`Alt+Enter`, `Esc`, `WM_SIZE`, `WM_PAINT`, `--title-stats`), exe-directory `win_renderer.dll` loader, distinct native result codes for recoverable and fatal errors, single locked render thread and `cmd/client` flags (`--host`, `--pair`, `--verbose`, `--forget`, `--buffer-frames`, `--fullscreen`, `--integer-scale`, `--title-stats`, `--fps`, `--bitrate`).
6. **Test pattern (`tools/test-pattern/pattern.html`):** local zero-network HTML page providing a high-contrast millisecond clock, frame counter, 60 fps motion bar, toggleable 1-pixel checkerboard + monochrome monospace text (spatial 1:1 check) and colored text swatches (4:2:0 chroma check).
7. **Hardware LAN and Wi-Fi validation + documentation:** execute the wired Milestone 4 checklist on real Mac + Windows hardware and optionally profile Wi-Fi, record results in `docs/research/lan-streaming.md`, and update `ARCHITECTURE.md`, `DEVELOPMENT.md`, `TESTING.md`, `ROADMAP.md`, `README.md`, `decisions/README.md` and `specs/README.md`.

```text
internal/credstore/
  pin_store.go          # Atomic compare-and-swap FilePinStore
  lock_unix.go          # flock-based cross-process lock + directory fsync
  lock_windows.go       # LockFileEx + MoveFileExW atomic replacement
  identity_darwin.go    # cgo Security.framework one Keychain item for key and certificate
  identity_windows.go   # Pure-Go current-user DPAPI (CryptProtectData/UnprotectData)
  identity_other.go     # !darwin && !windows fail-closed stub
  credstore_test.go     # Atomic CAS, corruption, crash-safety and platform round-trip tests
internal/pairing/
  prompt.go             # TOFU approval prompt shared by both CLIs (default reject, --verbose fingerprints)
  prompt_test.go        # Default reject, EOF, cancellation and fingerprint output
internal/clientwin/
  playback.go           # Portable Renderer interface, arrival-offset timeline, catch-up, transport.Decoder
  playback_test.go      # Simulated-clock tests for buffer 0/1/2, idle, hitches, drift, recovery, reconfig
  renderer_windows.go   # windows.LoadLibraryEx bindings to win_renderer.dll (exe-dir loaded)
  renderer_windows_test.go # ABI struct size/offset checks
  window_windows.go     # Pure-Go Per-Monitor DPI v2 Win32 window and message pump
  stub_nonwindows.go    # !windows stub so go vet/test succeed on macOS and Linux
cmd/host/
  main.go               # CLI flags (--listen, --pair, --verbose, --forget, --dump-h265, --list-displays)
  source.go             # transport.Source adapter for internal/capture + stats/STATUS reporting
  main_test.go          # Flag validation, negotiation, priming, backpressure and prompt tests
cmd/client/
  main.go               # Windows client CLI (--host, --pair, --verbose, --forget, playback & window flags)
  main_test.go          # Flag validation, buffer-frames bounds and prompt tests
internal/transport/      # Existing: startup deadlines, revocation, arrival times, queue depth, fatal errors
internal/capture/        # Existing: context-bounded startup and late-start cleanup
native/win_renderer/     # Existing: distinct recoverable and fatal result codes
tools/test-pattern/
  pattern.html          # Local millisecond clock + 1-px checkerboard + monospace + chroma check
```

## Interfaces and architecture

### Persistent credential and trust storage (`internal/credstore`)

Storage root: `os.UserConfigDir()` + `/FreeAir` (`~/Library/Application Support/FreeAir` on macOS, `%AppData%\FreeAir` on Windows). Separate role prefixes (`host` and `client`) avoid collisions if both run on one machine.

- **Directory and file permissions:** On macOS use `0700` for the directory and `0600` for files. On Windows create the directory with a protected NTFS DACL granting full control only to the current user SID and SYSTEM. Disable inheritance from the parent and propagate those permissions to all child files, including identity, pin, lock and temporary files. Verify existing permissions before use and fail closed if the restriction cannot be enforced. No elevation is required.
- **Identity initialization:** Reuse the peer store's file-locking code with a separate `<role>-identity.lock`. Acquire the exclusive lock before loading the identity and hold it through any creation, renewal and save. Release it on success or error before starting a session. If locking fails, stop initialization.
- **Peer pin (`FilePinStore`, implements `transport.PinStore`):**
  - Stores the approved 32-byte Ed25519 peer public key in `<role>-peer.pin` serialized by an in-process mutex and an OS exclusive lock on `<role>-peer.lock`.
  - `CompareAndSwap(expected, next)`: verifies the on-disk pin matches `expected`; writes `next` to a temp file in the same directory, calls `Sync()`, closes and atomically replaces `<role>-peer.pin` (`os.Rename` + dir `fsync` on Unix; `MoveFileExW` with `MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH` on Windows). When `next == nil`, removes `<role>-peer.pin`.
  - Missing file returns `transport.ErrNotFound`. Corrupt, truncated or unreadable files return a fatal error (fail closed). `--forget` does not clear a corrupt pin. The error names the file so the user can inspect and delete it, then pair again.
- **macOS identity (`identity_darwin.go`, implements `transport.IdentityStore`):**
  - Store the complete `transport.IdentityRecord` (Ed25519 private key and self-signed certificate DER) as the data of one non-synchronizing item in the current user’s traditional login Keychain via `Security.framework` (`kSecClassGenericPassword`, service `com.freeair.<role>`, account `ed25519-identity-key`). Scope creation, lookup and renewal to that keychain. Preserve its application access controls. Omit Data Protection Keychain accessibility attributes. Keep the peer pin separate so `--forget` leaves the local identity intact.
  - Return `transport.ErrNotFound` only when the item is absent. Fail closed on denied access, unreadable data or an invalid key/certificate pair. Create the complete record with `SecItemAdd`. Renew with the same key using `SecItemUpdate` on that item, without deleting it first or writing a separate certificate file.
- **Windows identity (`identity_windows.go`, implements `transport.IdentityStore`):**
  - Uses `golang.org/x/sys/windows` (`CryptProtectData` / `CryptUnprotectData` from `crypt32.dll`, `CRYPTPROTECT_UI_FORBIDDEN`, current-user scope — never `CRYPTPROTECT_LOCAL_MACHINE` — with fixed application entropy `freeair-identity-v1`) with `CGO_ENABLED=0`.
  - Persists the DPAPI-encrypted key blob and public certificate DER together in a single atomically replaced file (`<role>-identity.json`) so key and certificate cannot diverge on crash.

### Cross-process revocation (`internal/transport`)

- In `Device.host` and `Device.view`, start polling immediately after `d.admit` succeeds, before control stream negotiation. Every **250 ms** through setup and streaming, call `d.pins.Load()` and compare the saved pin with the admitted peer's public key. Stop and join the watcher on every exit.
- Repeat the check synchronously before the host enters `Source.Run` and before the client starts receiving video. This covers revocation during setup even when negotiation finishes between polls.
- If either check finds a missing, changed or unreadable pin, cancel setup and streaming, close the QUIC connection with application error `0` (`"peer trust revoked"`) and return `ErrUntrustedPeer` without retrying. Release any primed capture resources.
- Reconnects already reload the pin during TLS verification (`Device.tlsConfig` and `Device.admit`), so revoked peers are rejected immediately without application traffic.

### Enrollment (`--pair`) prompt

- Both `freeair-host --listen <ip:port> --pair [--verbose]` and `freeair-client --host <ip:port> --pair [--verbose]` run the 60-second `PairHost` / `PairClient` window on ALPN `freeair-pair-v1` with zero application streams.
- On verified TLS handshake, display the peer common name (if non-empty) and remote UDP address.
- Without `--verbose`, note that `--verbose` displays full fingerprints for out-of-band verification.
- With `--verbose`, display clearly labeled:
  - `Local fingerprint (SHA-256 SPKI): <base64>`
  - `Peer fingerprint  (SHA-256 SPKI): <base64>`
- Prompt `Approve this device? [y/N]: `. Only `y` or `yes` (case-insensitive) approves; empty input, any other response, EOF, Ctrl-C or timeout rejects. Discard anything typed on the terminal before the candidate is shown, so an early keystroke cannot approve an unseen device. If a different peer key is already pinned, fail before prompting and instruct the user to run `--forget` first.

### macOS host (`cmd/host`)

```text
freeair-host --listen <private-ip:port> [--display 0] [--resolution native|1080p|720p]
             [--fps 60] [--bitrate 100] [--verbose]
freeair-host --listen <private-ip:port> --pair [--verbose]
freeair-host --forget
freeair-host --dump-h265 <file> [--display 0] [--resolution native|1080p|720p]
             [--fps 60] [--bitrate 100] [--duration 0]
freeair-host --list-displays
```

- **Mode validation:** exactly one mode (`--listen` streaming, `--listen --pair`, `--forget`, `--dump-h265`, or `--list-displays`) must be active; reject conflicting combinations.
- **Startup preflight (streaming mode):** verify the identity/pin stores load, a peer is already pinned (otherwise exit with an actionable hint to run `--pair`), Screen Recording permission is granted, and the chosen `--display` + `--resolution` is within `2560 × 1440` (rejecting 4K displays without silently downscaling). Each session looks the display up again. `--display 0`, the default, follows the current main display. Any other index is resolved to its macOS display ID when the host starts, and every session uses that screen. If it is gone, the session is refused, so a changed display list never exposes another screen. Print the display that each session captures. Log the effective kernel UDP send/receive buffer sizes reported by `transport.Serve`.
- **Negotiation and first-IDR priming (`Source.Configure`):**
  - Validate `hello.Codec == "hevc"`, `hello.Chroma == "420-10bit"`, `hello.FPS` matches the host's configured FPS (if `--fps` was explicitly set, reject mismatches; otherwise accept `1..60`), and `hello.Width == 0 && hello.Height == 0` (or exact match to the configured capture dimensions).
  - Effective bitrate is `min(hostBitrateMbps, hello.BitrateMbps)` (clamped to `1..200`), allowing the client to throttle bitrate for Wi-Fi without exceeding the host's cap.
  - Apply the [startup deadlines](../ARCHITECTURE.md#recovery-and-stream-switching) on both peers. Replace the initial stream deadlines after `HELLO`. Give `Source.Configure` one setup context covering display lookup, encoder and stream creation and `c.Next(setup)` through the first IDR. Reuse a single display lookup within capture startup where practical. Each native wait gets only the remaining budget. Keep local recording behavior unchanged.
  - Observe expiry, disconnect, revocation and shutdown independently of blocking native calls. End the connection promptly and never publish a late configuration or frame. A Go timer cannot interrupt a synchronous native call. Keep at most one startup in flight and reject overlapping attempts as busy until cleanup completes. Report when cleanup is pending.
  - Register per-session source cleanup before calling `Configure`. Release any unsubmitted primed frame and close any started capturer exactly once, including late native success after cancellation. Keep the listener running and release the admission slot after cleanup.
  - Call `Run` only after validating the initial configuration, writing the complete `SESSION_CONFIG` and clearing the control stream deadline. Leave retransmission to QUIC. Never repeat a failed write on the same stream or wait for an application ACK.
- **Streaming loop (`Source.Run`):**
  - Submits the primed first IDR as `FrameID = 1`, then streams consecutive frames from `c.Next(ctx)` via `sender.Send(ctx, cfg, frame, frame.Release)`.
  - Increments `frameID` only when `sender.Send` accepts ownership (`err == nil`). On `transport.ErrBackpressure`, calls `frame.Release()`, drops dependent frames until the next IDR (relying on `Sender.Dropped()` → `refresh`), and forwards any `refresh` channel signal to `c.Refresh()`.
  - Transfer ownership of the primed frame to the sender on successful submission. Clear the stored reference on transfer or local release so cleanup cannot release it twice.
  - Prints 1-second stats to stderr: `fps | Mbps | encode ms | IDR | drops | sent <id> | client presented <id|none> (q=<depth> drop=<n>)`, directly showing the host observing the viewer's final `last_presented_frame` during idle.
  - On display mode change, sleep, lock or permission loss, `capture.Next` returns an error that ends the current session cleanly; `freeair-host --listen` stays running. Rerun the client after cleanup to stream with the new display dimensions.

### Windows client (`internal/clientwin` and `cmd/client`)

```text
freeair-client --host <private-ip:port> [--buffer-frames 1] [--fullscreen=false]
               [--integer-scale=true] [--title-stats=true]
               [--fps 60] [--bitrate 100] [--verbose]
freeair-client --host <private-ip:port> --pair [--verbose]
freeair-client --forget
```

- **Flag bounds:** `--buffer-frames` accepts only `0`, `1` (default) or `2`; `--fps` `1..60`; `--bitrate` `1..200`. Reject invalid values and conflicting mode flags. A planned `--vsync` flag was [removed during validation](../research/lan-streaming.md#automated-results).
- **Streaming startup.** Before calling `Device.View`, create a hidden DPI-aware window with a nonzero client area and start pumping messages. On the render thread, call `RendererCreate` with HEVC Main10 and unknown video dimensions (`0 × 0`). Attach the renderer before dialing. If setup fails, release acquired resources and exit without connecting. Skip window, DLL and renderer initialization entirely for `--pair` and `--forget`.
- When the first validated configuration reaches `Decoder.Decode`, call `RendererConfigureStream` once with the negotiated dimensions before decoding the initial IDR. Size and show the window on the UI thread. On cancellation or connection failure, detach callbacks, destroy the renderer and then close the window.
- **Connection policy.** Call `Device.View` once per streaming invocation. Leave packet retransmission to QUIC. On connection or negotiation failure, release resources, report the error and exit non-zero. Never fall back to enrollment. Rerunning the client starts a fresh mTLS handshake with current pin checks. If the host closes with code 1 (`busy`), explain that it may still be ending the previous session and suggest trying again in a few seconds. A lost close can hold the old session for up to about 8 s, because the last keepalive restarts the 6 s idle timeout.
- **Session exit.** Closing the window, pressing `Esc` or `Ctrl-C` exits cleanly with status 0. Report session failures and exit non-zero.
- **DLL loading (`renderer_windows.go`):**
  - Resolves `win_renderer.dll` strictly from the directory of `os.Executable()` using `windows.LoadLibraryEx` with `LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | LOAD_LIBRARY_SEARCH_SYSTEM32` (preventing CWD DLL hijacking while automatically locating co-located `avcodec-62.dll`, `avutil-60.dll` and `swresample-6.dll`).
  - Wraps all 9 C ABI functions from [renderer_api.h](../../native/win_renderer/renderer_api.h) by wrapping the loaded handle in `windows.DLL` and calling `FindProc` and `Proc.Call` (`CGO_ENABLED=0`). Unit tests verify `RendererConfig` (24 bytes) and `RendererStats` (72 bytes) struct layouts.
- **Win32 window (`window_windows.go`):**
  - Calls `SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)` before creating any window; fails startup if unavailable.
  - Runs the Win32 message loop on the locked main OS thread (`runtime.LockOSThread()`). `Device.View` runs on another goroutine.
  - Before showing the window, size the bordered window to match `SESSION_CONFIG` physical pixel dimensions via `AdjustWindowRectExForDpi` (clamped to `MONITORINFO.rcWork`), or start borderless fullscreen (`WS_POPUP` covering `rcMonitor`) when `--fullscreen=true`.
  - Handles `F11` and `Alt+Enter` (ignoring key repeat) to toggle borderless fullscreen, `Esc` and `WM_CLOSE` to cancel the session, `WM_SIZE` to call non-blocking `RendererResize` + request idle redraw, and `WM_PAINT` to validate and request idle redraw.
  - Synchronously attaches/detaches the renderer handle pointer on the UI thread before `RendererDestroy` so `WM_SIZE` can never race with teardown.
  - When `--title-stats=true`, updates the window title once per second via `SetWindowTextW`.
- **Render thread and playback timeline (`playback.go`):**
  - One dedicated locked OS thread (`runtime.LockOSThread()`) owns `RendererCreate`, `RendererConfigureStream`, `RendererDecode`, `RendererPresent` and `RendererDestroy`.
  - `transport.Decoder.Decode(ctx, cfg, frame, arrival)` may wait for presentation capacity before submitting a picture. Return success only after native decode succeeds and any presentation candidate is scheduled. Stop using the borrowed input before returning, without waiting for that picture to be displayed.
  - **Stream/GOP flags:**
    - On `cfg.ConfigID` change: call `RendererConfigureStream(h, cfg.Width, cfg.Height)`, clear pending scheduled entries, notify the window of the new stream size, reset the timeline and decode the IDR with `RENDERER_DECODE_KEYFRAME`. This keeps the receiver backend ready for live resolution changes.
    - On consecutive periodic 5 s motion IDR (`frame.FrameID == lastDecoded + 1`, same `ConfigID`, no prior decode error): pass `RENDERER_DECODE_KEYFRAME` *without* `RENDERER_DECODE_FLUSH` so buffered frames in the 3-slot GPU ring present smoothly with zero periodic drops.
    - On recovery/discontinuity IDR (`frame.FrameID > lastDecoded + 1` or after a decode error): clear stale scheduled entries, reset the timeline and pass `RENDERER_DECODE_FLUSH | RENDERER_DECODE_KEYFRAME`.
  - **Playback delay (`D = bufferFrames * (1s / cfg.FPS)`):**
    - Timestamp each complete picture with the client monotonic clock as soon as `proto.ReadFrame` succeeds, before queueing, waiting for a presentation slot or decoding. Pass it to playback by adding an `arrival time.Time` parameter to `transport.Decoder.Decode`. Keep it out of the wire type `proto.Frame`. A same-GOP read can still be delayed by the previous decode. No wire change is needed.
    - For buffered playback, take the first accepted picture's arrival and PTS as local and source origins. For each accepted picture compute `p = (PTS - firstPTS) * µs` and `offset = (arrival - firstArrival) - p`. Schedule at `firstArrival + p + min(recent offsets) + D`. This compares elapsed durations across clocks. Never use decode completion as the origin.
    - Trial a rolling window of the last 2 seconds of arrivals, capped at 120 samples. On each new sample expire old entries and include the current one. A lower minimum advances pending deadlines immediately, including when all slots are full. Re-arm the timer and service overdue work. A rising minimum affects future submissions only. Never postpone a scheduled picture. Reset the window on reconfiguration or playback discontinuity. After idle, expired samples fall out on the next arrival.
    - A single timer releases the newest due frame on schedule even when no subsequent frame arrives (guaranteeing a single typed character followed by idle appears at `due` under `--buffer-frames` 0, 1 and 2).
    - When `bufferFrames == 0`, `D == 0` and frames present immediately after decode.
  - **Catch-up and backpressure:**
    - The client scheduler tracks at most three pending frame IDs and deadlines, matching the renderer's existing candidate slots. Keep all queue capacities unchanged. During normal playback, if all slots are full and none is due, defer the next candidate until the earliest deadline. Keep the render timer, control traffic, recovery requests and replacement GOP acceptance responsive. Cancel pending waits on shutdown. A superseded picture needs no separate cancellation because its wait ends at the earliest deadline, at most `D` away. A recovery flush or reconfiguration can proceed without waiting for obsolete slots.
    - Decode each accepted picture in order as a display candidate. During catch-up, choose the newest due picture among already decoded candidates without looking ahead into the transport queue. After successful presentation, remove that picture and all older entries from the schedule. Never discard the latest update solely because of age.
    - If a single frame arrives late after a short hitch, present it immediately without resetting the timeline to its arrival time.
    - If consecutive frames remain behind schedule by more than a hard catch-up budget (`> 150 ms` sustained across `>= 4` frames while frames are arriving), return a decode-backlog error so `internal/transport` triggers `REQUEST_IDR` and switches to a fresh GOP.
    - If `RendererPresent` returns `1` (minimized or occluded), keep the candidate retryable without spinning or blocking decode. Allow a newer decoded candidate to evict the oldest when full and remove the evicted ID from the schedule on successful decode. Retry the newest due picture on restore, on new input and every 250 ms while one waits, because Windows may not announce the end of an occlusion.
    - On idle `WM_SIZE` / `WM_PAINT` with no frame due, call `RendererPresent(h, 0)` to redraw `last_presented` cleanly without changing `last_presented_frame`.
  - **Status and live diagnostics:**
    - `Status()` reads atomics without locking the render thread: `LastDecodedFrame` (`nil` until first decode), `LastPresentedFrame` (`nil` until first successful `RendererPresent` returning `0`) and `DroppedFrames` (cumulative skipped/evicted pictures from `RendererStats.frames_dropped`).
    - For [client status](../ARCHITECTURE.md#client-status), the receiver publishes a single atomic snapshot of `len(queue)` plus one while `decoding` is true. Update it after each queue or decode transition, treating handoff as one transition. Transport uses that snapshot for `QueueDepth` without reading receiver state concurrently. Playback backpressure remains local.
    - Prints 1-second stats to stdout (and window title when `--title-stats=true`): `FPS | Bitrate Mbps | Decode ms | Present ms | Drops`.

### Wi-Fi operation

Wi-Fi uses the exact same private-LAN protocol, mutual TLS trust model and single UDP port — no separate transport mode or security relaxation. Users on congested or lower-throughput Wi-Fi links can tune `--bitrate` (for example `40`–`60` Mbps) and `--buffer-frames 2` (`33.33 ms`) to absorb wireless A-MPDU/contention jitter. Wired Gigabit Ethernet is the MVP acceptance target; Wi-Fi is a documented best-effort measurement track where higher latency or interference-induced drops are expected and do not block acceptance.

## Dependencies and network exposure

- **Dependencies:**
  - Promote `golang.org/x/sys` (already in `go.mod` v0.47.0, BSD-3-Clause) from indirect to direct for Windows Win32, DPAPI and file-locking syscalls. Zero new third-party Go modules.
  - macOS host adds `-framework Security -framework CoreFoundation` via cgo in `internal/credstore/identity_darwin.go` (only compiled on `darwin`).
  - Windows client loads `win_renderer.dll` and its staged LGPL v3 FFmpeg DLLs (`avcodec-62.dll`, `avutil-60.dll`, `swresample-6.dll`) from the executable directory.
- **Network exposure:** Unchanged from [NETWORKING.md](../NETWORKING.md). One inbound UDP listener on the Mac's explicit assigned private IP and nonzero port; one ephemeral outbound UDP socket on Windows. No separate pairing port, no TCP listener, no IPC listener, no discovery broadcasts and no router port forwarding.

## Failure handling

- **Fail closed on credentials and trust:** Corrupt, unreadable or partially missing Keychain/DPAPI/pin records abort startup; never overwrite an existing pin or fall back to plaintext key storage or enrollment mode.
- **Strict hardware and resolution gates:** Reject displays exceeding `2560 × 1440` when `--resolution native` is requested (suggesting `1080p` or `720p`); reject missing hardware HEVC encoding on macOS or missing D3D11VA HEVC Main10 decoding on Windows.
- **Recoverable playback errors.** A damaged picture, missing reference or excessive decode backlog triggers bounded GOP recovery while retaining the last good image. A retryable presentation result (`1`) means occlusion or minimization.
- **Fatal renderer errors.** Define distinct negative result codes in the native renderer and Go bindings for recoverable picture damage and fatal failures. Do not parse diagnostic strings. FFmpeg can report a lost device as an ordinary decode error, so check `GetDeviceRemovedReason` and hardware format selection before classifying a failure as picture damage. Device removal, unsupported hardware, failed configuration and unrecoverable presentation errors terminate playback immediately. Wrap the original diagnostic in a typed fatal error. Check for it before the receiver's generic decode recovery path. Presentation and redraw failures must also signal the session directly during idle, without waiting for another decode.
- **Shutdown and diagnostics.** Preserve the first fatal cause locally through teardown and exit non-zero. For a connected renderer failure, use `CloseWithError(2, "client renderer failure")` before generic cancellation can close the connection. Route the client cancellation callback and session cleanup through the same close decision. Never send raw diagnostics, request an IDR or retry the connection for a fatal error. The host records the category if received. Close delivery is best effort. On disconnect, recovery expiry (450 ms), QUIC idle timeout (6 s) or revocation, release session resources on both ends and keep the host listening.
- **Log hygiene:** Never log private keys, DPAPI blobs, raw TLS secrets or compressed video payloads. Log public SPKI fingerprints only when `--verbose` is passed.

## Security, convenience and performance

- **Security:** Mutual TLS 1.3 with fresh certificate exchange (`DidResume == false`, no 0-RTT), Keychain/DPAPI private-key protection, atomic CAS pin store, cross-process revocation checked on a 250 ms polling interval, strict exe-directory DLL loading and zero new listeners or third-party dependencies.
- **Convenience:** Explicit `--pair` without PINs or key files, automatic authentication on restart without re-approval, single-command host and client CLIs, native resolution by default, `F11`/`Alt+Enter` borderless fullscreen, live stats in stdout/title bar and simple `--bitrate`/`--buffer-frames` tuning for Wi-Fi.
- **Performance:** Zero CPU pixel readback on both ends, hardware HEVC Main10 encode and D3D11VA P010→RGB decode/blit, client-side backpressure at three pending presentation candidates, periodic 5 s motion IDRs preserved without flushing buffered frames, rolling minimum arrival offset for buffered playback and promoted 8-surface compact D3D11VA pool.
- **Significant trade-offs:**
  - *Revocation polling* avoids an IPC listener. Frames may continue to flow until the next check detects revocation. Scheduling, storage and teardown can add delay beyond the 250 ms polling interval.
  - *Manual reconnect* keeps startup simple and avoids classifying ambiguous connection failures for automatic retries.
  - *Clean session stop on macOS display change vs. live CoreGraphics display callbacks:* avoids brittle run-loop/sleep-race complexity in cgo while keeping the host listening for a client rerun; client-side live `SESSION_CONFIG` reconfiguration is still fully wired and tested so the receiver backend handles live resolution changes. Receiver-initiated resolution-change negotiation and live host display-change callbacks remain post-trial refinements.
  - *Self-built macOS CLI.* The login Keychain requires no Developer ID distribution certificate or provisioning profile. Disabling synchronization provides no guarantee against migration through backup restoration. macOS may ask for local access again after a rebuild. Keep access restricted and preserve the existing identity and pairing.
  - *Wired baseline.* Verify streaming on wired Gigabit Ethernet first. Wi-Fi measurements are optional and can help identify wireless-specific issues.

## Tests

### Automated checks (macOS + Windows)

- **Portable Go checks (run on macOS and Windows):**
  ```sh
  go vet ./...
  GOOS=windows GOARCH=amd64 go vet ./...
  go test -race -count=1 ./...
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/freeair-client.exe ./cmd/client
  go build -o freeair-host ./cmd/host
  ```
- **Unit & race test coverage:**
  - On macOS, use an isolated test item. Verify creation and renewal leave one complete Keychain record and no separate certificate file. A failed renewal must leave the previous record readable. Verify access denial and corrupt records never trigger replacement, and `--forget` preserves the device identity.
  - Start two processes against the same empty identity store. Verify both load the same public key and a restart preserves it. Repeat with renewal due and verify the key stays unchanged. Check that a failed initialization releases the lock.
  - `internal/credstore`: atomic CAS, concurrent cross-process/goroutine updates, corrupt/truncated pin fail-closed behavior, key+cert round-trip and renewal (Keychain on macOS, DPAPI on Windows, verifying private key bytes do not appear in plaintext on disk).
  - With a controlled clock and fake capture, verify startup beyond 2 seconds but inside the 10-second budget succeeds immediately when ready. Split setup time across display lookup and first IDR to verify the deadline never resets. Test timeout with native startup blocked, disconnect and revocation. Check prompt connection closure, no late configuration or video, no overlapping capture, exactly-once cleanup and successful manual reconnect after cleanup. Verify the client waits up to 12 seconds for initial configuration and starts its 150 ms picture timer only after configuration.
  - Inject failure during priming, configuration validation, partial control write and deadline clearing. Verify zero calls to `Run`, exactly-once cleanup of acquired resources and successful reuse of the listener. Check normal shutdown after sender ownership transfer.
  - Inject a negotiation failure. Verify one connection attempt, cleanup, a clear error and no fallback to pairing. Rerun the client against the same host listener and verify fresh authentication succeeds with valid pins and fails after revocation.
  - `internal/transport` on both endpoints: remove the pin from another process while negotiation is blocked and during streaming. Verify cancellation within 500 ms, cleanup and rejection of reconnects. Separately revoke between polls just before the final check and verify the host never submits video or the client never starts video reception, respectively. Verify no automatic retry.
  - Sample `STATUS` with one picture waiting inside `Decoder.Decode` for a presentation slot (depth 1), then another queued in transport (2). Depth stays at 2 during native decode. After the first call returns, depth is 1 through handoff of the second picture and reaches 0 when it completes. Verify discarded queued work leaves the count immediately and check for stale counts after cancellation or reconnect.
  - Inject recoverable picture damage, fatal decode failure and fatal presentation during idle. Only recoverable damage should request an IDR. For fatal cases verify prompt teardown, original local cause, no retry and a sanitized code 2 close on healthy loopback even with cancellation during cleanup. Verify the host also releases capture and accepts another connection if the close is lost. Before then, verify a rerun reports the busy host clearly. After changing the native result codes, rebuild the DLL on Windows and rerun CTest and `renderer_smoke.exe --self-test`.
  - Verify streaming creates the window and renderer before dialing, configures once before first decode and shows the negotiated size. Exercise setup failure without dialing and teardown on cancellation or failed authentication. Verify pairing and forgetting work without the renderer DLL.
  - Compare identical continuous motion runs with and without a 300 ms first-decode delay, then repeat with a delayed first arrival. Model serialized same-GOP reads and a full presentation queue. With buffering 1 and 2, verify playback returns to the healthy run’s delay after catch-up without waiting for idle. Include a smaller fixed startup delay. Fail if a persistent extra offset remains even with zero drift.
  - With three decoded pictures and only the first two due, verify all three were decoded in order as display candidates. Present only the second, count the first as skipped and present the third at its deadline without further input.
  - Fill three slots with future deadlines and submit a fourth picture. Verify no early eviction, timer-driven resumption, newest-due presentation and cancellation while full. Exercise recovery and control traffic under pressure. While occluded, exceed capacity and restore after idle. Verify the latest picture appears, no evicted ID is presented and drops are counted once.
  - `internal/clientwin`: simulated-clock playback tests covering `--buffer-frames` 0, 1 and 2; single-frame/idle release without a following frame; short hitch recovery returning to baseline schedule; sustained backlog triggering recovery; periodic 5 s IDR preserving queued frames vs. recovery IDR flushing; live `SESSION_CONFIG` reconfiguration; zero skew with jitter, short spikes and sustained delay steps in both directions (expire stale minima and promptly adopt lower offsets), ±50/100/200 ppm over one simulated hour (record absolute timing error, including startup), idle and recovery without accumulated corrections; minimized/occluded retry; `STATUS` frame IDs (`nil` before first decode/present); and Windows `RendererConfig`/`RendererStats` ABI layout tests.
  - `cmd/host` & `cmd/client`: flag validation, conflict rejection, `Source.Configure` priming and bitrate clamping, `ErrBackpressure` handling and TOFU prompt default-reject / `--verbose` fingerprint output.

### End-to-end hardware validation (Mac → Windows)

Record hardware details (Mac model/macOS version, PC CPU/GPU/driver/Windows version, FFmpeg kit SHA-256, display refresh rates, NIC/Wi-Fi PHY rate/band/RSSI) in `docs/research/lan-streaming.md`.

1. **Enrollment, trust, revocation and security:**
   - Pair real Mac and Windows devices with `--pair --verbose`; verify both full SHA-256 SPKI fingerprints match across screens, approve locally and stream.
   - Restart both binaries and verify fresh mutual TLS authentication without pairing prompts.
   - Repeat `--forget` → `--pair` without `--verbose` (standard prompt) and verify rejection on default Enter and approval on `y`.
   - While streaming, run `freeair-host --forget` in a second Mac terminal; verify the active stream terminates within 1 s and the Windows client cannot reconnect.
   - Run the Windows client without elevation for pairing, streaming and `--forget`. Verify the directory and files retain the restricted ACL after atomic replacement. Confirm a second standard user cannot read, create, modify, replace or delete files there.
   - Rebuild the host from source with a changed executable. Record any local Keychain authorization prompt separately from FreeAir pairing. After granting access, confirm the same public key fingerprint and reconnect without `--pair`. On denial, verify startup fails without replacing the identity or changing trust.
   - Confirm the host identity item exists in macOS Keychain (`security find-generic-password -s com.freeair.host`) and `%AppData%\FreeAir\client-identity.json` contains no plaintext private key; verify zero secrets appear in logs.
   - Verify an unsupported 4K source (if available, or via unit/integration test) is rejected without silent downscaling.
   - Confirm native Windows execution of the promoted [spec 005](005-reference-memory.md) automatic 8-surface compact pool (e.g., via `-DFA_POOL_TRACE=ON` build once during validation).
2. **Visual 1:1 scaling and chroma fidelity (checked separately):**
   - Display `tools/test-pattern/pattern.html` on the Mac at native 2560 × 1440.
   - **Spatial check:** view 1-pixel checkerboard and sharp monochrome monospace text in borderless fullscreen (`--integer-scale=true`) on Windows; confirm zero scaling blur or moiré.
   - **Windowed fit check:** exit fullscreen into a smaller bordered window and confirm aspect-preserving fit with black borders and zero cropping; resize while idle and confirm crisp redraw (`RendererPresent(h, 0)`).
   - **Chroma check:** inspect red/green/blue 1-pixel text separately and record 4:2:0 10-bit appearance distinct from spatial scaling.
3. **Playback delay and idle delivery:**
   - Test `--buffer-frames 0`, `1` and `2` on wired Gigabit Ethernet with continuous motion (`pattern.html`) and with a single typed character followed by 5 seconds of idle.
   - Confirm the single character appears on schedule without needing another frame and that `freeair-host` logs `client presented <frame_id>` matching its final submitted frame ID during idle.
4. **Glass-to-glass latency (reproducible methodology):**
   - On wired Gigabit Ethernet at 1440p60, 100 Mbps, film Mac and Windows displays side-by-side showing `pattern.html`'s millisecond clock + frame counter with a `>= 120 fps` (prefer `240 fps`) camera.
   - Record display refresh rates, camera frame rate, resolution and sample count (`>= 30` frames spaced `>= 0.5 s` apart during active 60 fps motion).
   - Report min, **median (p50)**, **p95** and max for `--buffer-frames 1` (primary target), `--buffer-frames 0` (stretch goal `< 16 ms`) and `--buffer-frames 2`.
5. **Loss recovery, post-hitch settling and idle timeout reconnect:**
   - During live wired streaming, inject brief packet loss / 50 ms and 200 ms connectivity blackouts (using macOS `dnctl`/`pfctl` or an inline UDP impairment relay) during motion and on the last update before idle.
   - Measure time from restored connectivity to the first correct picture and record whether QUIC repair or a fresh IDR restored playback. Separately measure how long latency and queue depth take to return to their healthy ranges. Report measurement precision.
   - Separately interrupt connectivity for `> 7 s` (exceeding the 6 s QUIC idle timeout), confirm clean session teardown and resource release on both hosts, restore connectivity, rerun the client and confirm clean reconnect via fresh mTLS handshake.
6. **One-hour wired Gigabit Ethernet soak test:**
   - Stream continuously for `>= 60 minutes` at default settings (1440p60, 100 Mbps, `--buffer-frames 1`).
   - Follow the [latency and soak test](../TESTING.md#latency-and-soak-test) for the three measurement windows, impairment schedule and failure criteria. Use `pattern.html` for motion and repeat the same typing and idle sequence in each window.
   - Sample Windows dedicated GPU memory separately and avoid double-counting shared memory. Measure glass-to-glass latency in each window.
   - Confirm disconnect releases capture, GPU surfaces, sockets and goroutines cleanly.
7. **Wi-Fi measurement track (best-effort, non-gating):**
   - Connect over real 5 GHz / 6 GHz Wi-Fi on the same private LAN; record band, channel width, PHY rate and RSSI.
   - Run 5-minute motion + typing checks at default `100 Mbps` and a tuned Wi-Fi bitrate (e.g. `40`–`60 Mbps`) with `--buffer-frames 1` and `--buffer-frames 2`.
   - Record sustained FPS, drops, IDR recovery count, glass-to-glass median/p95 latency and any macOS background-scan / RF jitter effects. Higher latency or interference-induced drops on Wi-Fi are expected and do not block acceptance.

## Acceptance

First demonstrate secure, working Mac-to-Windows streaming on the wired LAN. Then record the first integrated performance baseline in `docs/research/lan-streaming.md` before tuning. Compare measurements with the [project goals](../TESTING.md#latency-and-soak-test) and [recovery target](../TESTING.md). Numerical performance goals guide follow-up work and do not gate this milestone. Security checks, protocol deadlines and resource limits remain mandatory.

1. **Builds and automated tests:** `go vet ./...`, `GOOS=windows GOARCH=amd64 go vet ./...`, `go test -race -count=1 ./...`, native `go build ./cmd/host` (zero cgo warnings) and `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/client` all pass. Native Windows `credstore` and `clientwin` tests pass on Windows.
2. **Security and trust:** Real-device `--pair` (with and without `--verbose`), automatic authentication on restart, cross-process `--forget` stopping an active stream and blocking reconnect, Keychain + current-user DPAPI key protection, 4K rejection without silent downscaling and zero secrets in logs all pass.
3. **Playback and visual fidelity.** Demonstrate live motion at the 1440p60 setting over wired Gigabit Ethernet. Record sustained FPS and drops. Verify 1:1 spatial sharpness, aspect-fit windowed mode and hardware decode with automatic selection of the compact eight-surface pool for the promoted one-reference stream. Document chroma fidelity separately.
4. **Latency and idle delivery.** Report median and p95 glass-to-glass latency for all three buffer settings. On each setting, a final keystroke must appear without further input and the host must observe the matching `last_presented_frame`.
5. **Recovery and timeout.** Recover the latest correct picture after temporary loss during motion and before idle. Record recovery and settling times. After an idle timeout, verify clean teardown and a fresh authenticated connection on client restart.
6. **One-hour soak.** Pass the [functional stability checks](../TESTING.md#latency-and-soak-test) and document the three checkpoint comparisons, recovery and settling times, resource release and investigation of suspicious trends. Record the first successful integrated run as the performance baseline.
7. **Optional Wi-Fi measurements.** If tested, record results alongside the wired baseline.
8. **Documentation updated:** [ARCHITECTURE.md](../ARCHITECTURE.md) (resolving pre-Milestone 4 open questions), [DEVELOPMENT.md](../DEVELOPMENT.md), [TESTING.md](../TESTING.md), [ROADMAP.md](../ROADMAP.md), [README.md](../../README.md), [decisions/README.md](../decisions/README.md) and [specs/README.md](README.md).
