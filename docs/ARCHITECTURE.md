# FreeAir architecture

This document defines the planned MVP. The [project scope](PROJECT.md), [security requirements](SECURITY.md) and [verification checklist](TESTING.md) govern implementation. See the [roadmap](ROADMAP.md) for verification status.

| Topic | Design |
| --- | --- |
| Getting connected | [Device trust](#device-trust) · [CLI](#command-line-interface) · [Network exposure](NETWORKING.md) |
| Session protocol | [QUIC](#quic-session) · [Control messages](#control-messages) · [Video records](#video-wire-format) |
| Keeping up | [Feedback](#client-feedback-and-backpressure) · [Recovery](#recovery-and-stream-switching) · [Playback](#playback-timing) · [Memory](#memory-budget) |
| Platform design | [Mac capture](#macos-host) · [Windows client](#windows-client) · [Native renderer](#windows-renderer) |
| Planning | [Repository layout](#planned-repository-structure) · [Open questions](#open-questions) · [Decision log](decisions/README.md) |

## Data flow

The reference workload is coding at 2560 × 1440, 60 fps during motion and a target average bitrate of 100 Mbps. Start with hardware HEVC Main10, 10-bit 4:2:0 and no B-frames. Preserve native pixel dimensions within the resolution ceiling. Evaluate optional formats separately.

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

These are planned commands. The example uses a private Mac address on the selected LAN. The host must supply an assigned private address and port.

| Action | Mac | Windows |
| --- | --- | --- |
| Enroll | `freeair-host --listen 192.168.1.50:50000 --pair` | `freeair-client --host 192.168.1.50:50000 --pair` |
| Inspect fingerprints | Add `--verbose` | Add `--verbose` |
| Revoke local trust | `freeair-host --forget` | `freeair-client --forget` |

After enrollment, run the normal streaming commands without `--pair`.

### Host (`freeair-host`)
```text
freeair-host \
  --listen 192.168.1.50:50000 \
  --display 0 \
  --fps 60 \
  --bitrate 100 \
  --codec hevc \
  --chroma 420-10bit \
  --dump-h265 ""         # Optional: write raw Annex-B file locally for Milestone 2 verification
```

### Client (`freeair-client`)
```text
freeair-client --host 192.168.1.50:50000 --buffer-frames 1 --fullscreen=false --vsync=false --integer-scale=true --title-stats=true
```

`--buffer-frames` accepts 0, 1 (default) or 2. At 60 fps these select 0, 16.67 or 33.33 ms of [intentional playback delay](#playback-timing). Reject other values.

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

Frame IDs report the latest successful decode and presentation in this session. Use `null` until each first succeeds. Queue depth counts complete pictures awaiting decode. Dropped frames count pictures the client deliberately skips for presentation, cumulatively across GOP switches. Reset on a new session. Frame ID gaps alone do not measure throughput when pictures are skipped.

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

Allow two seconds for control negotiation, 150 ms to observe initial picture bytes after configuration, and 100 ms for a missing configuration. Keep the active configuration and one pending change. Once a picture starts, trigger recovery after 100 ms without progress or 250 ms total. Space requests by at least 75 ms and suppress retries during viable replacement progress. Allow three attempts and fail the session after 450 ms from the first request. The failure bound is distinct from the 250 ms recovery target.

## Bounded latency

Limit the bytes, work and age of pending updates across capture, encoding, transport, decoding and presentation. The [playback delay](#playback-timing) is one intentional delay across the client. It does not set queue capacity or limit the number of decoder reference surfaces. An unchanged desktop can stay visible indefinitely without counting as a backlog.

Target under 50 ms glass-to-glass on a healthy wired gigabit LAN with one frame of playback delay. Under 16 ms is a stretch goal only with intentional buffering disabled.

The initial 60 fps planning budget is approximately 49.3 ms across capture (5 ms), encode (5 ms), network (3 ms), playback delay (16.67 ms), decode (3 ms) and presentation (16.67 ms). These estimates guide profiling. Verify the full path with [glass-to-glass measurements](TESTING.md#latency-and-soak-test).

## Playback timing

Use the negotiated frame rate to convert [the buffer setting](#command-line-interface) into a duration. Schedule presentation from capture timestamp differences anchored to a client monotonic clock. Apply the delay once to the playback timeline. Restarting a full delay on every arrival would reproduce arrival jitter. Never directly subtract timestamps from different machines.

- Release an isolated update on its deadline even when no more frames arrive. Zero disables intentional waiting.
- During a short hitch, use available buffered pictures, then hold the last good image. Resume the original schedule when possible. Never permanently shift it later after each stall.
- When behind, decode required references in order and present only the newest correct picture due. If the backlog exceeds the catch-up budget, trigger [GOP recovery](#recovery-and-stream-switching). Discard stale scheduled work on handoff.
- Account for clock drift over long sessions. Reestablish timing after a discontinuity without replaying old work. Validate with the [soak test](TESTING.md#latency-and-soak-test).

## Memory budget

For the first 1440p60 iteration, target **256 MiB per application**. Count the Mac host’s unified memory once. For the Windows client, include system memory and dedicated GPU allocations in the same budget. Measure [steady use and recovery peaks](TESTING.md#latency-and-soak-test) before optimizing.

Cap a compressed picture at 8 MiB, with 32 MiB of transport-owned picture storage per endpoint, including space for an 8 MiB replacement. Allow two concurrent GOP streams and two pending encoded pictures. Use 8 MiB per-stream and 24 MiB connection receive windows. QUIC and kernel buffers are separate. Allocate buffers on demand and reuse them. A larger IDR can require more bytes per buffer. Keep queue depths bounded independently of available memory and release obsolete GOP resources promptly. Reserve enough capacity for recovery.

Treat the overall budget as a profiling target. Investigate overruns without terminating a healthy session solely for exceeding it. Enforce separate hard limits on frame size, queued bytes, concurrent work and stream counts before allocating resources. Define those limits in the relevant implementation specifications.

## macOS host

The following platform details are implementation candidates for Milestone 2. Verify SDK support and the actual negotiated format on hardware. Reject unsupported dimensions before capture. The first iteration excludes 4K. H.264 and 4:4:4 are optional investigations. Never silently switch to software.

### Cgo & Framework Directives

In `internal/capture/capture_darwin.go`:
```go
/*
#cgo CFLAGS: -x objective-c -fobjc-arc -Wno-deprecated-declarations
#cgo LDFLAGS: -framework Foundation -framework ScreenCaptureKit -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreGraphics
#include "capture_darwin.h"
*/
import "C"
```

### ScreenCaptureKit Configuration (`capture_darwin.m`)

1. Enumerate displays with `[SCShareableContent getShareableContentWithCompletionHandler:]`. Select the display matching `--display` index (default `0`, main display).
2. Read the display's native pixel dimensions (`CGDisplayModeGetPixelWidth` / `CGDisplayModeGetPixelHeight` from `CGDisplayCopyDisplayMode(display.displayID)`) so Retina/HiDPI displays capture at true 1:1 physical pixels unless `--width` and `--height` explicitly override them.
3. Configure `SCStreamConfiguration`:
   - `width` / `height`: target pixel dimensions.
   - `scalesToFit = NO`.
   - `minimumFrameInterval = CMTimeMake(1, fps)`.
   - `queueDepth = 3` (keeps latency low while avoiding capture starvation).
   - `showsCursor = YES`.
   - `pixelFormat`:
     - `kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange` for `420-10bit` (default).
     - `kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange` for `420-8bit`.
     - `kCVPixelFormatType_32BGRA` for `444` probe mode.
   - `colorSpaceName = kCGColorSpaceITUR_709`.
4. Attach `SCStreamOutput` on a dedicated serial dispatch queue (`DISPATCH_QUEUE_SERIAL` with `QOS_CLASS_USER_INTERACTIVE`).
5. **Filter idle/empty frames:** Check `SCStreamFrameInfoStatus` in the sample buffer attachments; ignore frames where status is not `SCFrameStatusComplete`.

### VideoToolbox Zero-Copy Encoding

1. Create `VTCompressionSessionRef` with `kCMVideoCodecType_HEVC` (or `kCMVideoCodecType_H264` if `--codec=h264`).
2. Encoder specification dictionary:
   - `kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder = kCFBooleanTrue` (unless `--allow-sw` is set).
   - `kVTVideoEncoderSpecification_EnableLowLatencyRateControl = kCFBooleanTrue`.
3. Session properties (set before `VTCompressionSessionPrepareToEncodeFrames`):
   - `kVTCompressionPropertyKey_RealTime = kCFBooleanTrue`
   - `kVTCompressionPropertyKey_AllowFrameReordering = kCFBooleanFalse` (zero B-frames)
   - `kVTCompressionPropertyKey_ExpectedFrameRate = fps`
   - `kVTCompressionPropertyKey_AverageBitRate = bitrateMbps * 1_000_000`
   - `kVTCompressionPropertyKey_DataRateLimits = @[ @(bitrateBytesPerSec * 1.5), @(1.0) ]`
   - `kVTCompressionPropertyKey_MaxKeyFrameInterval = fps * 5` (5-second GOP; client requests IDR on loss)
   - `kVTCompressionPropertyKey_ProfileLevel`:
     - If `chroma == "444"`: probe for a supported hardware profile. If session creation returns an error on the host's Apple Silicon chip, log a clear warning and fall back cleanly to `kVTProfileLevel_HEVC_Main10_AutoLevel`.
     - If `chroma == "420-10bit"`: `kVTProfileLevel_HEVC_Main10_AutoLevel`.
     - If `chroma == "420-8bit"`: `kVTProfileLevel_HEVC_Main_AutoLevel`.
4. **Zero-copy encode call inside `stream:didOutputSampleBuffer:ofType:`:**
   - Extract `CVImageBufferRef pixelBuffer = CMSampleBufferGetImageBuffer(sampleBuffer)`.
   - Extract `CMTime pts = CMSampleBufferGetPresentationTimeStamp(sampleBuffer)`.
   - Check an atomic `forceIDR` flag (set by Go when `REQUEST_IDR` arrives). If set, pass `@{ (__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame: @YES }` as `frameProperties` and atomically clear the flag. Verify the output is an IDR with parameter sets before starting the new stream.
   - If the desktop is idle, service refresh requests without waiting for new input. Validate an on-demand capture or re-encode path in Milestone 2. Stop refreshing when sharing ends or capture permission is lost.
   - Call `VTCompressionSessionEncodeFrame(session, pixelBuffer, pts, kCMTimeInvalid, frameProperties, NULL, NULL)`.
5. **Annex-B Conversion & Go Callback:**
   - Inside the `VTCompressionOutputCallback`, check `kCMSampleAttachmentKey_NotSync` to determine `isKeyframe`.
   - Maintain a reusable `NSMutableData` scratch buffer on the encoder context to avoid per-frame heap churn.
   - If `isKeyframe`: extract HEVC parameter sets (`VPS`, `SPS`, `PPS` via `CMVideoFormatDescriptionGetHEVCParameterSetAtIndex`, or `SPS`/`PPS` for H.264) and write each prefixed with the 4-byte Annex-B start code `00 00 00 01`.
   - Read the HVCC/AVCC length-prefixed NAL units from `CMSampleBufferGetDataBuffer(sampleBuffer)` (`CMBlockBufferGetDataPointer`), replacing each 4-byte big-endian NAL length prefix with `00 00 00 01`.
   - Call `goOnEncodedFrame(ctxID, bytesPtr, bytesLen, ptsMicros, isKeyframe)` exported from `capture_darwin.go`. Go copies only compressed bytes into an owned buffer and enqueues it to a bounded GOP sender queue. If congestion forces an encoded reference to be dropped, stop the broken chain and produce a fresh IDR. Never silently drop the last desktop update.

### Permissions & Headless Mac Handling
- On startup, check `CGPreflightScreenCaptureAccess()`; if false, call `CGRequestScreenCaptureAccess()` and exit with an actionable message telling the user to enable Screen Recording permission in **System Settings → Privacy & Security → Screen & System Audio Recording**.
- If the Mac has no physical monitor attached (e.g., behind an HDMI switcher), `SCShareableContent` may return zero displays unless an HDMI EDID dummy plug or virtual display is active. Return a descriptive startup error if `displays.count == 0`.

## Windows client

- **DPI Awareness:** Before creating any window, invoke `SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)` from `user32.dll` so Windows never applies bitmap DPI scaling to the mirrored stream.
- **Window Management (`window_windows.go`):**
  - Create a Win32 window sized initially to match `SESSION_CONFIG` dimensions (clamped to monitor work area) or start borderless fullscreen if `--fullscreen` is passed.
  - Handle `WM_KEYDOWN` for `F11` or `Alt+Enter` to toggle borderless fullscreen (`WS_POPUP` covering the current monitor's `MONITORINFO.rcMonitor`), and `WM_SIZE` to call `RendererResize`.
  - Keep the Win32 message pump on the locked OS main thread (`runtime.LockOSThread()`).
- **DLL Loading (`renderer_windows.go`):**
  - Load `win_renderer.dll` from the executable's directory via `windows.NewLazyDLL`.
  - Call the renderer from a single dedicated render goroutine (`runtime.LockOSThread()`) that reads complete frames in decode order from a bounded queue. Discard obsolete queued frames on GOP replacement and report decoder failures to the transport.
- **Diagnostics:** Print live 1-second stats to stdout (or window title bar when `--title-stats` is set): `FPS | Bitrate Mbps | Decode ms | Present ms | Drops`.

## Windows renderer

Milestone 3 will validate this draft DLL interface and D3D11 pipeline. The [playback policy](#playback-timing) requires decoding references without presenting every picture. Resolve that gap in the draft ABI before implementation.

### C ABI (`renderer_api.h`)

```c
#pragma once
#include <stdint.h>

#ifdef _WIN32
#define FA_API __declspec(dllexport)
#else
#define FA_API
#endif

#ifdef __cplusplus
extern "C" {
#endif

typedef struct RendererHandle RendererHandle;

typedef struct RendererConfig {
    uint32_t width;
    uint32_t height;
    uint32_t codec_id;      // 1 = HEVC, 2 = H264
    uint32_t bit_depth;     // 8 or 10
    uint32_t vsync;         // 0 = immediate/allow-tearing (lowest latency), 1 = vsync
    uint32_t integer_scale; // 1 = exact 1:1 pixel mapping (center/letterbox), 0 = stretch to window
} RendererConfig;

typedef struct RendererStats {
    uint64_t frames_decoded;
    uint64_t frames_dropped;
    double   avg_decode_ms;
    double   avg_present_ms;
    uint32_t hw_accelerated; // 1 if D3D11VA active, 0 if software fallback
} RendererStats;

FA_API RendererHandle* RendererCreate(void* hwnd, const RendererConfig* cfg, char* err_buf, int err_buf_len);
FA_API int             RendererDecodeAndPresent(RendererHandle* h, const uint8_t* annex_b, int len, uint64_t pts_us, int is_keyframe);
FA_API int             RendererResize(RendererHandle* h, uint32_t width, uint32_t height);
FA_API void            RendererGetStats(RendererHandle* h, RendererStats* out);
FA_API void            RendererDestroy(RendererHandle* h);

#ifdef __cplusplus
}
#endif
```

### Direct3D 11 + FFmpeg `D3D11VA` Zero-Readback Pipeline

1. **D3D11 Device Initialization (`d3d11_presenter.cpp`):**
   - Call `D3D11CreateDevice` with `D3D_DRIVER_TYPE_HARDWARE`, `D3D11_CREATE_DEVICE_VIDEO_SUPPORT`, and feature levels `11_1` / `11_0`.
   - Query `ID3D11Multithread` on the immediate context and call `SetMultithreadProtected(TRUE)` (required when sharing the device with FFmpeg's `D3D11VA` decoder).
   - Query `ID3D11VideoDevice` and `ID3D11VideoContext`.
   - Check tearing support via `IDXGIFactory5::CheckFeatureSupport(DXGI_FEATURE_PRESENT_ALLOW_TEARING)`.
   - Create `IDXGISwapChain1` for `hwnd`:
     - `Format`: `DXGI_FORMAT_R10G10B10A2_UNORM` when `bit_depth == 10` (fallback `DXGI_FORMAT_B8G8R8A8_UNORM`), or `DXGI_FORMAT_B8G8R8A8_UNORM` when `bit_depth == 8`.
     - `BufferCount = 2`, `SwapEffect = DXGI_SWAP_EFFECT_FLIP_DISCARD`, `Scaling = DXGI_SCALING_NONE` (or `DXGI_SCALING_STRETCH` if resized).
     - `Flags = tearingSupported ? DXGI_SWAP_CHAIN_FLAG_ALLOW_TEARING : 0`.

2. **Shared-Device Hardware Decoder (`hw_decoder.cpp`):**
   - Find decoder with `avcodec_find_decoder(cfg->codec_id == 1 ? AV_CODEC_ID_HEVC : AV_CODEC_ID_H264)`.
   - Allocate `AVBufferRef* hwDevCtx = av_hwdevice_ctx_alloc(AV_HWDEVICE_TYPE_D3D11VA)`.
   - Cast `AVHWDeviceContext*` → `AVD3D11VADeviceContext*` and assign `d3d11va_ctx->device = d3d11Device` (after calling `d3d11Device->AddRef()`), then call `av_hwdevice_ctx_init(hwDevCtx)`. Profile the shared device path for unexpected copies and verify there is no CPU readback.
   - Set `codecCtx->hw_device_ctx = av_buffer_ref(hwDevCtx)`, `codecCtx->get_format` callback selecting `AV_PIX_FMT_D3D11`, `codecCtx->flags |= AV_CODEC_FLAG_LOW_DELAY`, `codecCtx->flags2 |= AV_CODEC_FLAG2_FAST`, and `codecCtx->thread_count = 1` (single-threaded frame submission avoids frame-threading decode latency).
   - Open codec with `avcodec_open2`.

3. **Decode & 1:1 Present (`RendererDecodeAndPresent`):**
   - Wrap `annex_b` in an `AVPacket`, submit via `avcodec_send_packet`, and drain `avcodec_receive_frame`.
   - From the decoded `AVFrame` (`format == AV_PIX_FMT_D3D11`):
     - `ID3D11Texture2D* srcTex = reinterpret_cast<ID3D11Texture2D*>(frame->data[0]);`
     - `UINT arraySlice = static_cast<UINT>(reinterpret_cast<intptr_t>(frame->data[1]));`
   - Create/cache `ID3D11VideoProcessorEnumerator` and `ID3D11VideoProcessor` matching `(srcWidth, srcHeight)` and `(dstWidth, dstHeight)`.
   - Create `ID3D11VideoProcessorInputView` for `(srcTex, arraySlice)` and `ID3D11VideoProcessorOutputView` for the current swap chain back buffer.
   - If `integer_scale == 1` and window size matches stream size, set `VideoProcessorSetStreamSourceRect` and `VideoProcessorSetStreamDestRect` to exact `0, 0, width, height` for pixel-exact 1:1 presentation.
   - Call `VideoProcessorBlt` to convert NV12/P010 directly to the RGB back buffer on the GPU.
   - Call `SwapChain->Present(vsync ? 1 : 0, (!vsync && tearingSupported) ? DXGI_PRESENT_ALLOW_TEARING : 0)`.
   - Unref `AVFrame` immediately so D3D11VA surface pool entries return to the decoder.

## Planned repository structure

```text
freeair/
├── go.mod
├── go.sum
├── README.md
├── cmd/
│   ├── host/
│   │   └── main.go                 # macOS CLI entry point, signal handling, host pipeline wiring
│   └── client/
│       └── main.go                 # Windows CLI entry point, Win32 DPI-aware window, client wiring
├── pkg/
│   └── proto/
│       ├── frame.go                # Length-prefixed video frame codec
│       ├── frame_test.go           # Unit tests for serialization, bounds, fuzzing
│       └── control.go              # Length-prefixed JSON control message types & stream codec
├── internal/
│   ├── capture/
│   │   ├── capture.go              # Platform-agnostic Go types & FrameCallback interface
│   │   ├── capture_darwin.go       # cgo wrapper + exported Go callback
│   │   ├── capture_darwin.h        # C interface for Objective-C capture/encode shim
│   │   ├── capture_darwin.m        # ScreenCaptureKit + VideoToolbox zero-copy implementation
│   │   └── capture_stub.go         # Build-tagged stub for non-darwin builds (`!darwin`)
│   ├── transport/
│   │   ├── quic_config.go          # Persistent Ed25519 identities and mTLS, ALPN, 8MB UDP socket config
│   │   ├── sender.go               # Write one reliable stream per IDR-led GOP
│   │   ├── receiver.go             # Bounded GOP reads, stall detection and stream switching
│   │   ├── session_host.go         # Host QUIC listener, control stream (HELLO/SESSION_CONFIG/IDR)
│   │   ├── session_client.go       # Client QUIC dialer, control stream + debounced IDR requests
│   │   └── transport_test.go       # Loopback QUIC repair and GOP handoff tests
│   └── clientwin/
│       ├── window_windows.go       # Pure-Go Win32 window (Per-Monitor DPI v2, Alt+Enter fullscreen)
│       ├── renderer_windows.go     # `windows.NewLazyDLL` bindings to `win_renderer.dll`
│       └── stub_nonwindows.go      # Build-tagged stub for `!windows`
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

Resolve these in the relevant [step specifications](specs/README.md). The following proposals are unverified.

### Before Milestones 2 and 3

- **Verify format support.** Start with HEVC Main10 4:2:0 on a known Mac and GPU. The [host](#macos-host) mentions H.264 but lists HEVC profiles only. The [renderer](#windows-renderer) describes NV12 and P010 without a 4:4:4 presentation path. Specify which combinations both ends accept, report the actual format after fallback and reject unsupported combinations before capture.
- **Define ownership across the DLL boundary.** The [client](#windows-client) queues frames across GOP transitions. Choose one buffer lifetime and serialize resize, presentation and shutdown. For a simple first implementation, copy compressed bytes into a decoder-owned packet with zeroed [FFmpeg input padding](https://ffmpeg.org/doxygen/trunk/group__lavc__decoding.html). Keep decoded pixels on the GPU. Test buffer reuse during slow rendering and window closure during resize.

### Before Milestone 4

**Make acceptance reproducible.** At 60 Hz a refresh takes about 16.7 ms. Use the [agreed latency targets](TESTING.md#latency-and-soak-test). Define the acceptance percentile, drift tolerance and post-hitch settling window before testing. Specify display refresh rates, camera frame rate, sample count and median and p95 latency. Measure 60 fps with moving content because idle frames are filtered. Check spatial scaling and chroma fidelity separately. Define cropping or scaling when the desktop exceeds the window. Measure the 250 ms recovery target from restored connectivity and test reconnect separately after the six-second idle timeout.
