# FreeAir architecture

This document defines the planned MVP. The [project scope](PROJECT.md), [security requirements](SECURITY.md) and [verification checklist](TESTING.md) govern implementation. See the [roadmap](ROADMAP.md) for verification status.

| Topic | Design |
| --- | --- |
| Getting connected | [Device trust](#device-trust) · [CLI](#command-line-interface) · [Desktop apps](#desktop-apps) · [Network exposure](NETWORKING.md) |
| Session protocol | [QUIC](#quic-session) · [Control messages](#control-messages) · [Video records](#video-wire-format) |
| Keeping up | [Feedback](#client-feedback-and-backpressure) · [Recovery](#recovery-and-stream-switching) · [Playback](#playback-timing) · [Memory](#memory-budget) |
| Platform design | [Mac capture](#macos-host) · [Windows client](#windows-client) · [Native renderer](#windows-renderer) |
| Planning | [Repository layout](#repository-structure) · [Open questions](#open-questions) · [Decision log](decisions/README.md) |

## Data flow

The reference workload is coding at 2560 × 1440, 60 fps during motion and a target average bitrate of 100 Mbps. Start with hardware HEVC Main10, 10-bit 4:2:0 and no B-frames. Preserve native pixel dimensions within the resolution ceiling unless the user explicitly selects a 1080p or 720p output. Evaluate optional formats separately.

1. On macOS, ScreenCaptureKit supplies display buffers to VideoToolbox through an Objective-C bridge. Only compressed video crosses into Go.
2. The Windows client connects to the Mac over [QUIC](NETWORKING.md). After mutual authentication, the client opens one bidirectional control stream. After negotiation the Mac opens a reliable unidirectional stream for each group of pictures (GOP).
3. The client reads frames in order within a GOP. QUIC repairs lost bytes. If recovery stalls, the client requests a fresh IDR on the control stream and can switch to a new GOP.
4. The Go client owns the DPI-aware Win32 window. A C++17 DLL uses FFmpeg with D3D11VA to decode and present on the GPU without CPU readback.

## Device trust

Each installation creates a persistent Ed25519 identity and self-signed certificate locally. Protect the private key in macOS Keychain or with Windows current-user DPAPI. Private keys stay on their originating devices. Use one-year certificates. Renew at startup with the same key when 30 days or less remain. The Mac authorizes one Windows receiver.

### Enrollment

Use explicit **Trust On First Use (TOFU)**. On both devices, the user starts a 60-second local `--pair` window for one candidate with zero application streams. Exchange certificates and prove possession of the corresponding private keys during the QUIC TLS 1.3 handshake. In enrollment mode an unknown peer is a candidate only. Never send desktop data or accept normal session messages on this connection.

1. Show the candidate name, if available, and address for context. Prompt locally on both devices. Default to rejection. No PIN or key file transfer is required.
2. With `--verbose`, show clearly labeled local and peer SHA-256 fingerprints of the DER-encoded SubjectPublicKeyInfo, encoded in unpadded Base64. The user can compare each peer value against the local value on the other machine before approving. Fingerprints are optional. See the [first-use risk](SECURITY.md#first-use-risk).
3. Pin the approved full public key locally. Never silently replace an existing pin. Close enrollment after the attempt or timeout. Both endpoints must have approved the other before a fresh connection can stream.

### Streaming and revocation

Require a full mutual TLS handshake on every new QUIC connection. Both ends validate the peer certificate and proof of private-key possession against the saved public key. A renewed valid certificate with the same key keeps its identity. Address changes do not change trust. Unknown or changed keys fail without enrollment prompts. All streams inherit the authenticated connection.

`--forget` removes local authorization and terminates active access. A new key requires explicit re-enrollment. Keep the local device identity separate from its peer approval. See [security requirements](SECURITY.md#mutual-authentication).

## Command-line interface

The commands are implemented. They are [validated between a real Mac and PC](research/lan-streaming.md). The example uses a private Mac address on the selected LAN. The host must supply an assigned private address and port.

| Action | Mac | Windows |
| --- | --- | --- |
| Enroll | `freeair-host --listen 192.168.1.50:50000 --pair` | `freeair-client --host 192.168.1.50:50000 --pair` |
| Inspect fingerprints | Add `--verbose` | Add `--verbose` |
| Revoke local trust | `freeair-host --forget` | `freeair-client --forget` |

After enrollment, run the normal streaming commands without `--pair`.

### Host (`freeair-host`)

```text
freeair-host --listen 192.168.1.50:50000 [--display 0] [--resolution native|1080p|720p] \
             [--fps 60] [--bitrate 100] [--verbose]
freeair-host --dump-h265 test.h265 [--display 0] [--resolution native|1080p|720p] \
             [--fps 60] [--bitrate 100] [--duration 5s]
freeair-host --list-displays
freeair-host --stand-in-resolution status|1440p|reset
```

While streaming, the viewer chooses the frame rate unless `--fps` is given, in which case a viewer asking for another rate is refused. `--bitrate` is a ceiling that a viewer may lower.

`--dump-h265` creates a new owner-only file and never overwrites one. `--fps` accepts 1–60 and `--bitrate` 1–200 Mbps. The recording duration starts when the recorder receives the first encoded frame and includes idle time. `--duration 0` records until Ctrl-C. Statistics print once a second.

#### Stand-in resolution

When the monitor disconnects, macOS can supply a stand-in display. Run `--stand-in-resolution` alone as your normal user. Start with `status` to see the saved setting and current main display separately. To request 2560 × 1440, choose `1440p`. To undo it, choose `reset` and let macOS choose the size.

**Keep the monitor connected to the Mac and restart before switching HDMI.** After restart, check the saved setting with `status`, then switch away and check the stand-in's actual resolution. In [two tests without a restart](research/stand-in-resolution.md#reset-without-restarting), the stand-in stayed at 1440p after `reset` and the deleted values returned shortly after the monitor reconnected. When we [restarted before switching](research/stand-in-resolution.md#reset-followed-by-restart-and-live-hdmi-switching), the reset persisted and the stand-in used 1080p on the test Mac.

The two WindowServer preferences are undocumented, affect every user and may stop working after an OS update. The host recognizes only two absent keys or the integer pair `DefaultVFBWide=2560` and `DefaultVFBHigh=1440`. After local confirmation, only `/usr/bin/defaults` runs through `/usr/bin/sudo`. Each key changes separately. The command checks the result and attempts to restore the first key if the second change fails. Avoid concurrent edits. If interrupted, check `status` before proceeding.

This command works offline without pairing, Keychain access or Screen Recording permission. It uses the main display's vendor and model to identify the stand-in. Streaming never reads or changes these settings.

### Client (`freeair-client`)
```text
freeair-client --host 192.168.1.50:50000 --buffer-frames 1 --fullscreen=false --integer-scale=true --title-stats=true \
               --fps 60 --bitrate 100
```

`--buffer-frames` accepts 0, 1 (default) or 2. At 60 fps these select 0, 16.67 or 33.33 ms of [intentional playback delay](#playback-timing). Reject other values.

## Desktop apps

`FreeAir.app` on the Mac and `FreeAir.exe` on the PC are small windows over the same hosting, viewing, pairing and credential code as the commands. [Spec 009](specs/009-desktop-apps.md) defines their behaviour. The [roadmap](ROADMAP.md) says what has been verified.

| Part | Mac (`cmd/hostapp`) | PC (`cmd/clientapp`) |
| --- | --- | --- |
| Window | AppKit through cgo, on the main thread | Win32 controls in Go, on the main thread |
| Session | `internal/hosting` on goroutines | `internal/viewer`, each session on its own OS thread |
| Fixed values | Main display, native size, up to 60 fps and 100 Mbps | 60 fps, pixel for pixel when it fits |

- **Decisions** are in portable Go behind a small window interface, so the tests run without a screen. The window code only draws and passes on events.
- **Settings** are in `host-settings.json` and `client-settings.json`, in the same folder as the [trust state](DEVELOPMENT.md#building-the-client). They hold the address, port, buffer, bitrate and fullscreen choices. A damaged file or a value out of range gives the default.
- **Pairing** follows the [enrollment rules](#enrollment). The dialog always shows both fingerprints. Everything except a click on Yes, or choosing it with the keyboard, means No. The Mac must open pairing first.
- **The PC's session thread** exits after each session. A stream window ends only its own message loop, so the launcher keeps running.
- **The Mac app** tells macOS not to slow it down while it hosts or pairs. The Mac can still go to sleep when it is idle.
- **Stand-in display:** the Mac app shows the [saved setting](#stand-in-resolution). After a confirmation it changes both values with one fixed command, which `osascript` runs as root once macOS has [asked for the password](research/stand-in-resolution.md#asking-for-the-password-in-the-app). It then reads the values back and offers to undo a half change.

## QUIC session

Use [one UDP endpoint](NETWORKING.md) for enrollment and streaming. Only a trusted streaming connection may carry application traffic. Initial transport settings for validation follow.

- **UDP Socket Buffers:** Create the underlying `*net.UDPConn` explicitly and call `SetReadBuffer(8 * 1024 * 1024)` and `SetWriteBuffer(8 * 1024 * 1024)` (8 MiB) before passing it into `&quic.Transport{Conn: udpConn}`. Measure effective buffer sizes and burst behavior on both platforms.
- **QUIC Config (`*quic.Config`):**
  - Leave QUIC datagrams disabled.
  - `KeepAlivePeriod: 2 * time.Second`
  - `MaxIdleTimeout: 6 * time.Second`
  - Allow one incoming bidirectional control stream on the host. On Windows allow bounded incoming unidirectional streams with room for a replacement while an old GOP is blocked. Reject unexpected stream directions.
- **TLS 1.3 Config:**
  - Use only `freeair-pair-v1` during enrollment and only `freeair-v1` for streaming and enforce the [device trust policy](#device-trust) during the handshake. Require the client certificate on the Mac. Disable 0-RTT and set `SessionTicketsDisabled: true` on both peers to require fresh certificate exchange. Reject failed authentication without opening application streams or falling back to enrollment.

## Control messages

After the authenticated streaming handshake completes, the client opens **one bidirectional QUIC stream** (`conn.OpenStreamSync`). Every control message on this stream is framed as a **4-byte big-endian `uint32` length prefix** followed by UTF-8 JSON (max message size 64 KiB).

```jsonc
// Client -> Host (after mutual authentication)
{
  "type": "HELLO",
  "codec": "hevc",
  "chroma": "420-10bit",
  "width": 0,
  "height": 0,
  "fps": 60,
  "bitrate_mbps": 100
}
```
*(Setting `width: 0, height: 0` tells the host to stream the captured display's exact native pixel dimensions within the [MVP ceiling](PROJECT.md).)*

```jsonc
// Host -> Client (sent in response to HELLO and on display mode changes)
{
  "type": "SESSION_CONFIG",
  "config_id": 1,
  "width": 2560,
  "height": 1440,
  "fps": 60,
  "codec": "hevc",
  "chroma": "420-10bit",
  "bit_depth": 10,
  "color_space": "bt709",
  "full_range": false
}
```

```jsonc
// Client -> Host (rate-limited refresh request after a stall or decoder failure)
{
  "type": "REQUEST_IDR",
  "last_complete_frame_id": 1420,
  "reason": "stream_stalled"
}
```

```jsonc
// Optional RTT probe every 2 seconds (QUIC native keepalive handles liveness)
{
  "type": "PING",
  "ts_unix_micro": 1734216000000000
}
```

The optional application-level probe is a proposal. Define its response and timing semantics before enabling it.

### Client status

Use the existing length-prefixed JSON control framing and the [client feedback policy](#client-feedback-and-backpressure).

```json
{
  "type": "STATUS",
  "last_decoded_frame": 1842,
  "last_presented_frame": 1841,
  "queue_depth": 1,
  "dropped_frames": 0
}
```

Frame IDs report the latest successful decode and presentation in this session. Use `null` until each first succeeds. Queue depth counts complete pictures in the receiver’s decode queue plus the picture inside `Decoder.Decode` until that call returns, including time spent waiting for presentation capacity. Pictures retained solely for presentation are excluded. Dropped frames count pictures the client deliberately skips for presentation, cumulatively across GOP switches. Reset on a new session. Frame ID gaps alone do not measure throughput when pictures are skipped.

## Video wire format

One authenticated QUIC connection represents one receiver session. Each host-initiated video stream carries one GOP. QUIC identifies the stream, so the application sends no separate session or GOP ID.

Write one **4-byte stream header** followed by one or more **20-byte frame headers**, each immediately followed by its picture payload. Encode integers explicitly in big-endian order without Go struct padding. Offsets start at zero for each header.

| Header | Byte offset | Field | Type | Meaning |
| --- | ---: | --- | --- | --- |
| Stream | 0 | `ConfigID` | `uint32` | Matches `config_id` in [SESSION_CONFIG](#control-messages) |
| Frame | 0 | `FrameID` | `uint64` | Strictly increasing across GOPs for the entire session |
| Frame | 8 | `PTSMicros` | `uint64` | Capture time in microseconds relative to session start |
| Frame | 16 | `PayloadLen` | `uint32` | Byte count of the following Annex-B access unit, excluding headers |

The first payload includes parameter sets and an IDR. A configuration change starts a new stream with a new configuration ID. A periodic refresh can reuse the current configuration ID. Use frame IDs to prevent late arrivals from rolling playback back.

Every periodic or requested IDR starts a new stream. End the previous GOP at a picture boundary. Do not wait for acknowledgment of its final bytes before opening a replacement. Control and video may arrive in either order. Decode only with the matching configuration.

Validate payload lengths before allocation. Reject zero or excessive lengths, truncated records, invalid stream starts and inconsistent IDs. QUIC handles packetization, reassembly and retransmission.

## Client feedback and backpressure

During an authenticated, configured session, Windows sends a [STATUS snapshot](#client-status) every 250 ms on the existing bidirectional control stream, including while the desktop is idle. The Mac can compare the last submitted frame with the last presented frame to check whether the final update reached the viewer. Unchanged IDs during idle are normal. No polling, extra stream or extra port is required.

At 60 fps each interval spans 15 frames. Use reports to identify sustained backlog. Keep immediate backpressure local through bounded queues and QUIC flow control. Propagate congestion toward capture and retain only the newest pending raw capture. For encoded work, preserve required decoder references first, check for a usable newer replacement second and consider age last. Never discard the latest desktop update solely because it is old.

Serialize control writes. Keep only the latest unsent snapshot and send pending recovery requests first. Bytes already written are ordered, so a lost status message can delay a subsequent request. Recovery must never wait for the next reporting interval.

## Recovery and stream switching

1. **Normal delivery.** Read complete pictures in order. Let QUIC repair missing bytes. Keep the control reader and new stream acceptance independent of blocked video reads and writes. Bound concurrent streams, buffered bytes and queued work.
2. **Detect a stall.** Start a local deadline when progress is expected, for example during a partial record or while waiting for the initial IDR. Silence between pictures can mean a static desktop. Excessive queued work can also require a fresh GOP even when bytes are arriving. Bound catch-up time and preserve room for the replacement. A reset, truncated picture, missing reference or decoder error requires recovery unless a usable replacement is already available.
3. **Request a refresh.** Send `REQUEST_IDR` on the control stream. Keep the last good picture visible during recovery. Allow viable repairs to finish within budget. The host coalesces requests and starts a fresh GOP even if the desktop is idle. A blocked writer must not prevent the host from servicing control requests.
4. **Switch safely.** A new stream alone does not prove recovery. Validate the configuration and complete IDR, reset decoder references as needed and confirm successful decode. Retire obsolete streams, release their buffers and ignore late completions. Never feed old dependent pictures into a new decoder chain.
5. **Bound retries.** Retry a failed refresh on a timer with rate and retry limits. On session failure release resources and require fresh authentication before resuming. Do not wait indefinitely for another screen change.

The [recovery baseline](research/quic-recovery-baseline.md) supports relying on QUIC for submitted final updates. On a local drop before submission, the source must arrange a fresh IDR even during idle. No extra final-frame notice is sent.

Allow 2 seconds after admission for the client to send and the host to receive `HELLO`. Once the host validates it, use one 10-second deadline for all capture initialization through the first encoded IDR. Send `SESSION_CONFIG` immediately when ready with a fresh 2-second write deadline. The client waits up to 12 seconds after sending `HELLO` for that initial response, including time for delivery. QUIC keepalive continues throughout setup. Cancel setup on disconnect, revocation or shutdown. On expiry close the connection and discard late results.

After the initial configuration, allow 150 ms to observe initial picture bytes and 100 ms for a missing configuration. Keep the active configuration and one pending change. Once a picture starts, trigger recovery after 100 ms without progress or 250 ms total. Space requests by at least 75 ms and suppress retries during viable replacement progress. Allow three attempts and fail the session after 450 ms from the first request. The failure bound is distinct from the 250 ms recovery target.

## Bounded latency

Limit the bytes, work and age of pending updates across capture, encoding, transport, decoding and presentation. The [playback delay](#playback-timing) is one intentional delay across the client. It does not set queue capacity or limit the number of decoder reference surfaces. An unchanged desktop can stay visible indefinitely without counting as a backlog.

Target under 50 ms glass-to-glass on a healthy wired gigabit LAN with one frame of playback delay. Under 16 ms is a stretch goal only with intentional buffering disabled.

The initial 60 fps planning budget is approximately 49.3 ms across capture (5 ms), encode (5 ms), network (3 ms), playback delay (16.67 ms), decode (3 ms) and presentation (16.67 ms). These estimates guide profiling. On the test Mac, low-latency HEVC encoding at 1440p averaged about 12 ms in the [capture probe](research/macos-capture-encode.md), so revisit the encode estimate after profiling the host. Verify the full path with [glass-to-glass measurements](TESTING.md#latency-and-soak-test).

## Playback timing

Use the negotiated frame rate to convert [the buffer setting](#command-line-interface) into a duration. Schedule presentation from capture timestamp differences anchored to a client monotonic clock. Apply the delay once to the playback timeline. Restarting a full delay on every arrival would reproduce arrival jitter. Never directly subtract timestamps from different machines.

- The Windows client raises the system clock rate to 1 ms, because Go's clock otherwise advances in steps of up to 15.6 ms.
- Release an isolated update on its deadline even when no more frames arrive. Zero disables intentional waiting.
- During a short hitch, use available buffered pictures, then hold the last good image. Resume the original schedule when possible. Never permanently shift it later after each stall.
- When behind, decode required references in order and present only the newest correct picture due. If the backlog exceeds the catch-up budget, trigger [GOP recovery](#recovery-and-stream-switching). Discard stale scheduled work on handoff.
- Account for clock drift over long sessions. Reestablish timing after a discontinuity without replaying old work. Validate with the [soak test](TESTING.md#latency-and-soak-test).

## Memory budget

For the first 1440p60 iteration, target **256 MiB per application**. Count the Mac host’s unified memory once. For the Windows client, include system memory and dedicated GPU allocations in the same budget. Measure [steady use and recovery peaks](TESTING.md#latency-and-soak-test) before optimizing.

Cap a compressed picture at 8 MiB, with 32 MiB of transport-owned picture storage per endpoint, including space for an 8 MiB replacement. Allow two concurrent GOP streams and two pending encoded pictures. Use 8 MiB per-stream and 24 MiB connection receive windows. QUIC and kernel buffers are separate. Allocate buffers on demand and reuse them. A larger IDR can require more bytes per buffer. Keep queue depths bounded independently of available memory and release obsolete GOP resources promptly. Reserve enough capacity for recovery.

Treat the overall budget as a profiling target. Investigate overruns without terminating a healthy session solely for exceeding it. Enforce separate hard limits on frame size, queued bytes, concurrent work and stream counts before allocating resources. Define those limits in the relevant implementation specifications.

## macOS host

Milestone 2 implements this design in `internal/capture` following [spec 003](specs/003-macos-capture-encode.md). The [probe results](research/macos-capture-encode.md) record the measurements behind it. It has been tested only on macOS 27 with an Apple M4.

### Capture

- Display index 0 is only ever the main display. If macOS identifies none, capture fails instead of using another screen. Other displays follow in ScreenCaptureKit order.
- While streaming, `--display 0`, the default, follows the current main display. A session moves to a new one only when [its display is disconnected](#display-changes). Any other index is resolved to its macOS display ID when the host starts, and every session uses that screen. If it is gone, the session is refused, so a changed display list never exposes another screen.
- The default output uses the display's physical pixels from `CGDisplayCopyDisplayMode` with `scalesToFit` off, up to 2560 × 1440. An explicit 1080p or 720p output keeps the aspect ratio, rounds the width to an even number and turns `scalesToFit` on so the whole display is scaled on the GPU. No output may exceed 2560 × 1440. The host never scales up and never scales down unless asked.
- `SCStreamConfiguration` uses `x420` (10-bit 4:2:0 video range), the sRGB colour space, a queue depth of 4 and a visible cursor. The minimum frame interval is three quarters of the frame period, because exactly one period dropped about two frames a second at 60 Hz. ScreenCaptureKit writes BT.601 YCbCr whatever matrix is requested, so the host replaces the colour space attachment with sRGB transfer and BT.601 matrix tags. VideoToolbox then converts to the BT.709 matrix that the stream declares ([measurements](research/lan-streaming.md#dark-tones-are-too-light)).
- Only frames with status `Complete` are used. The host holds the latest one for refreshes.

### Encoding

- One `VTCompressionSession` encodes HEVC with `RequireHardwareAcceleratedVideoEncoder` and `EnableLowLatencyRateControl`. It uses Main10 at automatic level, real-time mode, one reference picture (ReferenceBufferCount = 1), no frame reordering, the expected frame rate, the average bitrate, BT.709 primaries and matrix, and the sRGB transfer function. Low-latency mode rejects `AllowOpenGOP`, `PrioritizeEncodingSpeedOverQuality` and `MaxFrameDelayCount`, and `DataRateLimits` can't be confirmed in it, so none of them is set.
- The host requires macOS 13 or newer and fails startup if VideoToolbox rejects the reference limit.
- The encoder inserts an IDR every 5 s during motion. A refresh re-encodes the held capture as a forced IDR with the current host time, so an idle desktop can be refreshed without new input and needs no periodic refresh.

### Hand-off to Go

- One serial dispatch queue carries capture, refresh and encoder-completion events. A portable Go pacer decides each submission: at most two frames are in the encoder, and only the newest capture waits for a slot.
- The VideoToolbox callback passes the length-prefixed sample to Go while it is still valid. Go converts it to Annex B in one copy into a pooled buffer, puts the VPS, SPS and PPS in front of every IDR, checks every length and rejects pictures over 8 MiB.
- At most two encoded frames wait for the consumer. On overflow, or when VideoToolbox skips a frame, the host drops the frame and the dependent frames after it, then requests a refresh as soon as the queue has room. Timestamps are microseconds since the first frame and strictly increase.

### Permissions and failures

- Screen Recording permission belongs to the terminal app that runs the host. Without it the host asks macOS to prompt and exits with instructions.
- Before capture starts, the host reports a clear error when there is no display (check for a [stand-in display](#stand-in-resolution) or attach a monitor), no hardware HEVC encoder or an unsupported output size. It never falls back to software or another format.
- After display and encoder setup, `StartContext` requests capture asynchronously. Its context bounds display lookup and encoder setup, though a native call that has already begun cannot be interrupted. `Next` reports a startup error if ScreenCaptureKit fails or no encoded frame arrives within 10 seconds. Callers must close the capturer even during startup. If startup succeeds after shutdown, the completion handler stops the stream.
- If capture stops because of a display change, sleep, lock or lost permission, recording stops with an error. A streaming host moves to the new main display if the [rules below](#display-changes) allow it. Otherwise it ends the session, releases capture and keeps listening.

### Display changes

A session that follows the main display continues when that display is disconnected or restored, for example by an HDMI switch. [Spec 007](specs/007-display-switch.md) defines the rules and `internal/hosting/source.go` implements them.

1. ScreenCaptureKit stops with `SCStreamErrorNoCaptureSource`. No other code starts a recovery, and the message text is never used.
2. The host ends the session if the Mac is locked or its lock state is unknown. Otherwise it closes the old capture and lists the displays again. It ends the session if the lost display is still there. CoreGraphics is not used for this, because it [still reported lost displays as online](research/display-switching.md#stop-code-and-lock-detection).
3. It starts capture on the current main display and waits for the first IDR. It tries again every 100 ms while there is no main display or the new one disappears too. Any other error ends the session.
4. It checks the lock again, then sends the next `SESSION_CONFIG` with that IDR on a new stream. The client keeps its last picture until then and rebuilds its decoder.

One 10-second deadline runs from the loss until the IDR is ready. The native calls run on their own goroutine, so the session ends on time even if one is stuck. The source then waits for that call before it is released, and new viewers are refused as busy until it returns.

Frame IDs, frame rate and bitrate carry over. `ConfigID` rises by one for each successful switch. Timestamps continue from the time since the session's first picture. The client restarts its [playback clock](#playback-timing) for each configuration, so the two captures need no exact alignment.

Three limits are known.

- With two monitors, a session that moved to the second one stays there when the first returns, because macOS does not stop the capture. Reconnect to follow the main display again.
- If the viewer has just asked for a [refresh](#recovery-and-stream-switching) when the display disappears, its 450 ms failure limit still applies. It disconnects if the new picture takes longer. In the [measured recoveries](research/display-switching.md) the host had one ready within 292 ms.
- Running `--list-displays` during a stream can [stop capture without an error](research/display-switching.md#before-the-change). The session stays connected with a frozen picture. `--stand-in-resolution status` does not cause this.

## Windows client

- **DPI Awareness:** Before creating any window, invoke `SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)` from `user32.dll` so Windows never applies bitmap DPI scaling to the mirrored stream.
- **Window Management (`window_windows.go`):**
  - Create a Win32 window sized initially to match `SESSION_CONFIG` dimensions (clamped to monitor work area) or start borderless fullscreen if `--fullscreen` is passed.
  - Handle `WM_KEYDOWN` for `F11` or `Alt+Enter` to toggle borderless fullscreen (`WS_POPUP` covering the current monitor's `MONITORINFO.rcMonitor`), and `WM_SIZE` to call `RendererResize`.
  - Keep the Win32 message pump on one locked OS thread (`runtime.LockOSThread()`). The command uses the main thread and the [desktop app](#desktop-apps) a new thread for each session.
- **DLL Loading (`renderer_windows.go`):**
  - Load `win_renderer.dll` by absolute path from the executable's directory via `windows.LoadLibraryEx`, searching only that directory and System32 for dependencies.
  - Call the renderer from a single dedicated render goroutine (`runtime.LockOSThread()`) that reads complete frames in decode order from a bounded queue. Discard obsolete queued frames on GOP replacement and report decoder failures to the transport.
- **Diagnostics:** Print live 1-second stats to stdout, and in the window title bar unless `--title-stats=false`: `FPS | Bitrate Mbps | Decode ms | Present ms | Drops`.

## Windows renderer

The [C ABI](../native/win_renderer/renderer_api.h) separates decode from presentation. Milestone 3 exercises it with a local C++ smoke player. The [Windows results](research/windows-renderer.md) track hardware validation. The Go client calls it through `internal/clientwin`.

### Ownership and threading

- The UI thread owns a Per-Monitor v2 window and pumps messages through shutdown. Resize publishes a packed size without waiting for DXGI. The render thread applies the latest size before blitting, after releasing back-buffer views. Stop callbacks before destroying the renderer.
- One render thread owns decode, presentation, reconfiguration and destruction. Each decode takes one complete Annex-B picture up to 8 MiB, copies it into a padded FFmpeg packet allocated on demand and reused only while writable and releases the caller's bytes on return. A reference-only decode updates decoder state without queuing a display surface.
- Three slots retain display candidates by frame ID. Presenting a newer frame discards older candidates. A fourth reference keeps the last successful picture for idle redraw via ID zero. A GOP flush discards queued work and flushes decoder references. Stream reconfiguration opens a fresh codec context on the same hardware device to renegotiate the format. Both preserve the last presented picture. A minimized or occluded presentation returns 1 and leaves the candidate retryable. Errors return negative values.
- Smoke playback uses a fixed frame rate because raw recordings lack capture timestamps. Live playback uses the [playback timeline](#playback-timing).

### GPU pipeline

The presenter and FFmpeg D3D11VA share one multithread-protected D3D11 hardware device. Require HEVC Main10, 4:2:0 and P010 output with visible dimensions up to 2560 × 1440. Reject software fallback. The decoder requires one immediate output per input picture, an assumption to verify on Windows.

Before submitting a picture, the renderer checks the HEVC sequence parameter sets for the [measured reference limits](research/windows-renderer.md#005-windows-pre-promotion-results). For supported Main10 headers with a two-picture decoded picture buffer and no reordering, allocate eight D3D11VA surfaces in total, including space for the three candidates and idle redraw. Other or unknown requirements use FFmpeg’s standard hardware allocation with four extra surfaces. An incompatible parameter set on an eight-surface stream fails before submission. Reconfigure the stream to renegotiate the pool. A GOP flush alone keeps the existing pool. FFmpeg still validates the full bitstream.

The video processor reads the decoded texture array slice, crops alignment padding and converts studio-range BT.709 to full-range RGB on the GPU. Prefer RGB10 output when supported, otherwise BGRA8. Center at 1:1 when the picture fits. Smaller windows and explicit fit mode preserve aspect ratio with black borders. Present through a two-buffer flip-discard swap chain, allowing tearing when supported. The client always presents without vsync, because in simulation a blocking present at 59.94 or 60 Hz delayed the next network read and the delay accumulated. Only the native test player uses vsync.

## Repository structure

```text
freeair/
├── go.mod
├── go.sum
├── README.md
├── cmd/
│   ├── host/                       # macOS commands: streaming, pairing, recording, stand-in setting
│   ├── client/                     # Windows commands: streaming and pairing
│   ├── hostapp/                    # FreeAir.app: decisions, messages and the AppKit window
│   └── clientapp/                  # FreeAir.exe: decisions, messages and the Win32 launcher
├── pkg/
│   └── proto/
│       ├── frame.go                # Length-prefixed video frame codec
│       ├── frame_test.go           # Unit tests for serialization, bounds, fuzzing
│       └── control.go              # Length-prefixed JSON control message types & stream codec
├── internal/
│   ├── hosting/
│   │   ├── hosting.go              # Checks before streaming, shared by the command and the app
│   │   ├── source.go               # Feeds captured frames to a transport session
│   │   └── e2e_test.go             # Opt-in full session with a fake screen and renderer
│   ├── viewer/                     # One viewing session: window, player, statistics
│   ├── settings/                   # Saved choices of the desktop apps
│   ├── standin/                    # macOS stand-in display setting
│   ├── credstore/                  # Keychain and DPAPI identities, atomic peer pin files
│   ├── pairing/                    # Approval prompt and dialog text
│   ├── capture/
│   │   ├── capture.go              # Options, frames, output size and the bounded output queue
│   │   ├── annexb.go               # Single-copy length-prefixed → Annex B conversion
│   │   ├── pacer.go                # Portable encoder submission policy
│   │   ├── capture_darwin.go       # cgo wrapper + exported Go callbacks
│   │   ├── capture_darwin.h        # C interface for the Objective-C bridge
│   │   ├── capture_darwin.m        # ScreenCaptureKit + VideoToolbox bridge
│   │   └── capture_stub.go         # Build-tagged stub for non-darwin builds (`!darwin`)
│   ├── transport/
│   │   ├── quic_config.go          # Persistent Ed25519 identities and mTLS, ALPN, 8MB UDP socket config
│   │   ├── sender.go               # Write one reliable stream per IDR-led GOP
│   │   ├── receiver.go             # Bounded GOP reads, stall detection and stream switching
│   │   ├── errors.go               # Close codes and errors that callers act on
│   │   ├── session.go              # First-cause teardown, deadlines and revocation polling
│   │   ├── session_host.go         # Host QUIC listener, control stream (HELLO/SESSION_CONFIG/IDR)
│   │   ├── session_client.go       # Client QUIC dialer, control stream + debounced IDR requests
│   │   └── transport_test.go       # Loopback QUIC repair and GOP handoff tests
│   └── clientwin/
│       ├── playback.go             # Portable playback timeline and render loop
│       ├── renderer.go             # Renderer interface and statistics layout
│       ├── native.go               # Portable result-code and ABI helpers
│       ├── window_windows.go       # Pure-Go Win32 window (Per-Monitor DPI v2, Alt+Enter fullscreen)
│       ├── renderer_windows.go     # `windows.LoadLibraryEx` bindings to `win_renderer.dll`
│       └── stub_nonwindows.go      # Build-tagged stub for `!windows`
├── tools/
│   ├── package-mac.sh              # Builds and signs FreeAir.app
│   ├── package-windows.sh          # Builds FreeAir.exe and packs the zip
│   ├── capture-probe/              # Capture measurements and the display-switch probe
│   └── test-pattern/               # Motion, clock, sharpness and chroma test page
└── native/
    └── win_renderer/
        ├── CMakeLists.txt          # Builds `win_renderer.dll` linking d3d11, dxgi, avcodec, avutil
        ├── renderer_api.h          # Stable `extern "C"` C ABI exported from the DLL
        ├── d3d11_presenter.hpp     # D3D11 device, VideoProcessor (NV12/P010 -> BGRA/RGB10), SwapChain
        ├── d3d11_presenter.cpp
        ├── hw_decoder.hpp          # FFmpeg `AV_HWDEVICE_TYPE_D3D11VA` decoder sharing the D3D11 device
        ├── hw_decoder.cpp
        └── renderer_api.cpp        # C ABI entry points + thread-safe stats tracking
```

## Open questions

### Before Milestone 4

[Spec 006](specs/006-lan-streaming.md#end-to-end-hardware-validation-mac--windows) settles the measurement method: display and camera rates, sample count, median and p95 latency, separate spatial and chroma checks, and recovery timed from restored connectivity. Numerical targets are recorded as a baseline and do not gate the milestone. A picture larger than the window is scaled to fit with its aspect ratio kept.
