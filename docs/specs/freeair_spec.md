# FreeAir: Engineering & Implementation Specification

## 1. Objective & Scope

Build a personal, ultra-low-latency screen mirroring application (**FreeAir**) that streams a macOS desktop over a local network to a Windows PC with **1:1 native image quality** and **hardware-accelerated GPU encoding and decoding**.

### Core Goals
- **Host (macOS):** Written in Go with a thin `cgo` Objective-C/C bridge using **ScreenCaptureKit** and **VideoToolbox**. Raw video frames must remain on the GPU (zero CPU pixel copies) from capture through hardware encoding.
- **Client (Windows):** Written in Go loading a small native C++17 DLL (`win_renderer.dll`) via Windows DLL syscalls (no `cgo` required on Windows). Uses **Direct3D 11 Video Acceleration (`D3D11VA` via FFmpeg `libavcodec`)**—which runs on Nvidia NVDEC hardware while generalizing across DirectX 11 GPUs—and presents directly to a **D3D11 Flip-Model SwapChain** with zero GPU-to-CPU readback.
- **Image Quality:** Native 1:1 pixel mapping (DPI-unscaled, no forced resampling), high LAN bitrate (default 100 Mbps), zero B-frames, 10-bit HEVC (`Main10`) default with optional HEVC `Main444` probe/fallback for sharp desktop text.
- **Transport:** Single-port **QUIC over UDP (`quic-go`)** with zero TCP sockets—**Unreliable Datagrams (RFC 9221)** for fire-and-forget video frames (zero retries, zero head-of-line blocking) paired with a single reliable bidirectional QUIC stream for session handshake and IDR recovery.

### Explicit Non-Goals (v1)
Do **not** implement any of the following in v1:
- Any TCP sockets, authentication servers, Sunshine/Moonlight RTSP pairing, NAT traversal, ICE/STUN/TURN, or WebRTC.
- Web UI, Electron/browser frontend, system tray GUIs, or multi-client broadcasting.
- Mouse/keyboard input forwarding or audio streaming (documented in Section 11 as v2 extensions only).
- Software x264/x265 fallback encoders (fail fast with a clear error if hardware acceleration is unavailable unless `--allow-sw` is explicitly passed for debugging).

---

## 2. Technology Stack & Prerequisites

| Component | Platform | Language / Frameworks | Build Toolchain |
| :--- | :--- | :--- | :--- |
| Host binary (`freeair-host`) | macOS 13+ (Apple Silicon / Intel) | Go 1.22+, `cgo` + Objective-C (ARC), `ScreenCaptureKit`, `VideoToolbox`, `CoreMedia`, `CoreVideo`, `CoreGraphics` | Go 1.22+, Xcode Command Line Tools (`clang`) |
| Client binary (`freeair-client`) | Windows 10/11 x64 (Nvidia GPU / D3D11) | Go 1.22+ (`golang.org/x/sys/windows`, pure Go Win32 window + DLL calls) | Go 1.22+ (no MinGW/cgo needed) |
| Native renderer (`win_renderer.dll`) | Windows 10/11 x64 | C++17, Direct3D 11 (`d3d11`, `dxgi`), FFmpeg shared libs (`avcodec`, `avutil`) | CMake 3.24+, MSVC 2022 (or clang-cl), FFmpeg dev headers/libs (`vcpkg` or prebuilt shared kit) |
| Shared protocol & transport | Cross-platform | Pure Go (`github.com/quic-go/quic-go`, `crypto/ed25519`, `encoding/binary`, `encoding/json`) | Go 1.22+ |

---

## 3. Repository Structure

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
│       ├── packet.go               # Binary QUIC datagram video packet header encode/decode
│       ├── packet_test.go          # Unit tests for serialization, bounds, fuzzing
│       └── control.go              # Length-prefixed JSON control message types & stream codec
├── internal/
│   ├── capture/
│   │   ├── capture.go              # Platform-agnostic Go types & FrameCallback interface
│   │   ├── capture_darwin.go       # cgo wrapper + exported Go callback
│   │   ├── capture_darwin.h        # C interface for Objective-C capture/encode shim
│   │   ├── capture_darwin.m        # ScreenCaptureKit + VideoToolbox zero-copy implementation
│   │   └── capture_stub.go         # Build-tagged stub for non-darwin builds (`!darwin`)
│   ├── transport/
│   │   ├── quic_config.go          # Ephemeral ED25519 TLS 1.3 cert, ALPN, 8MB UDP socket config
│   │   ├── sender.go               # Annex-B NALU fragmentation into QUIC Unreliable Datagrams
│   │   ├── receiver.go             # Bounded ring-buffer frame reassembly + loss/IDR detection
│   │   ├── session_host.go         # Host QUIC listener, control stream (HELLO/SESSION_CONFIG/IDR)
│   │   ├── session_client.go       # Client QUIC dialer, control stream + debounced IDR requests
│   │   └── transport_test.go       # Loopback QUIC datagram, out-of-order, and drop recovery tests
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

---

## 4. Wire Protocol Specification (`pkg/proto`)

All traffic runs over a **single UDP port** inside one **QUIC connection** (`ALPN: "freeair-v1"`).

### 4.1 Video Channel (QUIC Unreliable Datagrams — RFC 9221)

Video frames are transmitted exclusively via `conn.SendDatagram` / `conn.ReceiveDatagram` with **no retransmissions** and **no head-of-line blocking**.

All multi-byte integers are **Big-Endian (network byte order)**. Maximum QUIC datagram application payload is **`1150` bytes** (`24`-byte header + up to `1126` bytes of Annex-B bitstream payload) so every datagram fits safely inside QUIC's minimum 1200-byte UDP packet budget after QUIC framing and TLS 1.3 AEAD overhead without triggering `DatagramTooLargeError`.

| Offset | Size (bytes) | Field | Type | Description |
| :--- | :--- | :--- | :--- | :--- |
| `0` | `2` | `Magic` | `uint16` | Constant `0x4641` (`"FA"`) |
| `2` | `1` | `Version` | `uint8` | Constant `1` |
| `3` | `1` | `Flags` | `uint8` | Bitmask: `0x01` = Keyframe (IDR), `0x02` = Has Parameter Sets (VPS/SPS/PPS), `0x04` = End of Frame |
| `4` | `4` | `FrameID` | `uint32` | Monotonically increasing frame counter (wraps cleanly) |
| `8` | `2` | `PacketIndex` | `uint16` | 0-based fragment index within `FrameID` |
| `10` | `2` | `PacketCount` | `uint16` | Total number of fragments for `FrameID` (`>= 1`) |
| `12` | `2` | `PayloadLen` | `uint16` | Byte length of video payload immediately following header (`<= 1126`) |
| `14` | `2` | `Reserved` | `uint16` | Must be `0` |
| `16` | `8` | `PTSMicros` | `uint64` | Host capture timestamp in microseconds (`CMTime` monotonic clock) |
| `24` | `PayloadLen` | `Payload` | `[]byte` | Slice of the frame's Annex-B bitstream |

### 4.2 Control Channel (QUIC Bidirectional Stream 0)

Immediately after the QUIC handshake completes, the client opens **one bidirectional QUIC stream** (`conn.OpenStreamSync`). Every control message on this stream is framed as a **4-byte big-endian `uint32` length prefix** followed by UTF-8 JSON (max message size 64 KiB).

```json
// Client -> Host (first message sent on control stream)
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
*(Setting `width: 0, height: 0` tells the host to stream the captured display's exact native pixel dimensions.)*

```json
// Host -> Client (sent in response to HELLO and on display mode changes)
{
  "type": "SESSION_CONFIG",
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

```json
// Client -> Host (sent on datagram loss or decoder error, debounced to max 1 per 150ms)
{
  "type": "REQUEST_IDR",
  "last_complete_frame_id": 1420,
  "reason": "packet_loss"
}
```

```json
// Optional RTT probe every 2 seconds (QUIC native keepalive handles liveness)
{
  "type": "PING",
  "ts_unix_micro": 1734216000000000
}
```

---

## 5. macOS Host Specification (`internal/capture`)

### 5.1 Cgo & Framework Directives

In `internal/capture/capture_darwin.go`:
```go
/*
#cgo CFLAGS: -x objective-c -fobjc-arc -Wno-deprecated-declarations
#cgo LDFLAGS: -framework Foundation -framework ScreenCaptureKit -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreGraphics
#include "capture_darwin.h"
*/
import "C"
```

### 5.2 ScreenCaptureKit Configuration (`capture_darwin.m`)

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

### 5.3 VideoToolbox Zero-Copy Encoding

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
     - If `chroma == "444"`: attempt `kVTProfileLevel_HEVC_Main444_AutoLevel` (or `Main44410`). If session creation returns an error on the host's Apple Silicon chip, log a clear warning and fall back cleanly to `kVTProfileLevel_HEVC_Main10_AutoLevel`.
     - If `chroma == "420-10bit"`: `kVTProfileLevel_HEVC_Main10_AutoLevel`.
     - If `chroma == "420-8bit"`: `kVTProfileLevel_HEVC_Main_AutoLevel`.
4. **Zero-copy encode call inside `stream:didOutputSampleBuffer:ofType:`:**
   - Extract `CVImageBufferRef pixelBuffer = CMSampleBufferGetImageBuffer(sampleBuffer)`.
   - Extract `CMTime pts = CMSampleBufferGetPresentationTimeStamp(sampleBuffer)`.
   - Check an atomic `forceIDR` flag (set by Go when `REQUEST_IDR` arrives). If set, pass `@{ (__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame: @YES }` as `frameProperties` and atomically clear the flag.
   - Call `VTCompressionSessionEncodeFrame(session, pixelBuffer, pts, kCMTimeInvalid, frameProperties, NULL, NULL)`.
5. **Annex-B Conversion & Go Callback:**
   - Inside the `VTCompressionOutputCallback`, check `kCMSampleAttachmentKey_NotSync` to determine `isKeyframe`.
   - Maintain a reusable `NSMutableData` scratch buffer on the encoder context to avoid per-frame heap churn.
   - If `isKeyframe`: extract HEVC parameter sets (`VPS`, `SPS`, `PPS` via `CMVideoFormatDescriptionGetHEVCParameterSetAtIndex`, or `SPS`/`PPS` for H.264) and write each prefixed with the 4-byte Annex-B start code `00 00 00 01`.
   - Read the HVCC/AVCC length-prefixed NAL units from `CMSampleBufferGetDataBuffer(sampleBuffer)` (`CMBlockBufferGetDataPointer`), replacing each 4-byte big-endian NAL length prefix with `00 00 00 01`.
   - Call `goOnEncodedFrame(ctxID, bytesPtr, bytesLen, ptsMicros, isKeyframe)` exported from `capture_darwin.go`. Go copies `C.GoBytes` (compressed bitstream only) into a pooled `[]byte` and enqueues it to the QUIC datagram sender channel (non-blocking drop-oldest if congested).

### 5.4 Permissions & Headless Mac Handling
- On startup, check `CGPreflightScreenCaptureAccess()`; if false, call `CGRequestScreenCaptureAccess()` and exit with an actionable message telling the user to enable Screen Recording permission in **System Settings → Privacy & Security → Screen & System Audio Recording**.
- If the Mac has no physical monitor attached (e.g., behind an HDMI switcher), `SCShareableContent` may return zero displays unless an HDMI EDID dummy plug or virtual display is active. Return a descriptive startup error if `displays.count == 0`.

---

## 6. QUIC Transport & Recovery Specification (`internal/transport`)

### 6.1 QUIC Session & Ephemeral TLS Setup (`quic_config.go`)
- **UDP Socket Buffers:** Create the underlying `*net.UDPConn` explicitly and call `SetReadBuffer(8 * 1024 * 1024)` and `SetWriteBuffer(8 * 1024 * 1024)` (8 MB) before passing it into `&quic.Transport{Conn: udpConn}`. This prevents kernel UDP queue drops during 4K IDR bursts and eliminates `quic-go` buffer size warnings.
- **QUIC Config (`*quic.Config`):**
  - `EnableDatagrams: true`
  - `KeepAlivePeriod: 2 * time.Second`
  - `MaxIdleTimeout: 6 * time.Second`
  - `MaxIncomingStreams: 4` (v1 uses 1 control stream; leaves headroom for v2)
- **TLS 1.3 Config:**
  - Host generates an ephemeral self-signed **Ed25519** X.509 certificate in memory at startup (`NextProtos: []string{"freeair-v1"}`) and prints its SHA-256 fingerprint to stdout.
  - Client dials with `NextProtos: []string{"freeair-v1"}` and `InsecureSkipVerify: true` by default for zero-config personal LAN use, with optional `--cert-pin <sha256>` verification via `VerifyPeerCertificate`.

### 6.2 Host Datagram Sender (`sender.go`)
- Fragment each Annex-B frame into `N = ceil(len(frame) / 1126)` datagrams.
- Populate `PacketHeader` for each chunk, setting `FlagKeyframe` and `FlagConfig` on all fragments of an IDR frame and `FlagEndOfFrame` on the final fragment (`PacketIndex == PacketCount - 1`).
- Write directly via a pre-allocated `[1150]byte` buffer into `conn.SendDatagram(buf[:24+payloadLen])` (zero per-packet heap allocations).

### 6.3 Client Datagram Receiver & Reassembler (`receiver.go`)
- Read datagrams in a dedicated goroutine via `conn.ReceiveDatagram(ctx)`.
- Maintain a fixed ring buffer of `8` frame assembly slots indexed by `FrameID % 8`. Each slot holds:
  - `frameID uint32`, `ptsMicros uint64`, `flags uint8`
  - `expectedPackets uint16`, `receivedPackets uint16`
  - Pre-allocated backing slice + received bitmap (`[]uint64` bitset) to ignore duplicates.
- **Completion & Drop Rules:**
  1. Ignore datagrams with `FrameID` older than `lastDeliveredFrameID`.
  2. When `receivedPackets == expectedPackets`:
     - If `awaitingIDR` is true and `(flags & FlagKeyframe) == 0`, discard the frame and keep waiting for an IDR.
     - Otherwise, clear `awaitingIDR`, update `lastDeliveredFrameID = FrameID`, and pass the contiguous Annex-B buffer synchronously to the decoder.
  3. If a datagram arrives for `newFrameID` while an older slot (`frameID < newFrameID`) is still incomplete and `newFrameID - oldestIncomplete >= 2` (or a frame older than 12 ms is incomplete):
     - Evict the incomplete frame, set `awaitingIDR = true`, and trigger a debounced `REQUEST_IDR` over the QUIC control stream (minimum 150 ms between requests).

---

## 7. Windows Native Renderer DLL (`native/win_renderer`)

### 7.1 C ABI (`renderer_api.h`)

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

### 7.2 Direct3D 11 + FFmpeg `D3D11VA` Zero-Readback Pipeline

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
   - Cast `AVHWDeviceContext*` → `AVD3D11VADeviceContext*` and assign `d3d11va_ctx->device = d3d11Device` (after calling `d3d11Device->AddRef()`), then call `av_hwdevice_ctx_init(hwDevCtx)`. Sharing the device guarantees zero GPU-to-GPU or GPU-to-CPU texture copies.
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

---

## 8. Windows Go Client Specification (`cmd/client` & `internal/clientwin`)

- **DPI Awareness:** Before creating any window, invoke `SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)` from `user32.dll` so Windows never applies bitmap DPI scaling to the mirrored stream.
- **Window Management (`window_windows.go`):**
  - Create a Win32 window sized initially to match `SESSION_CONFIG` dimensions (clamped to monitor work area) or start borderless fullscreen if `--fullscreen` is passed.
  - Handle `WM_KEYDOWN` for `F11` or `Alt+Enter` to toggle borderless fullscreen (`WS_POPUP` covering the current monitor's `MONITORINFO.rcMonitor`), and `WM_SIZE` to call `RendererResize`.
  - Keep the Win32 message pump on the locked OS main thread (`runtime.LockOSThread()`).
- **DLL Loading (`renderer_windows.go`):**
  - Load `win_renderer.dll` from the executable's directory via `windows.NewLazyDLL`.
  - Call `RendererDecodeAndPresent` from a single dedicated render goroutine (`runtime.LockOSThread()`) that reads completed frames from the QUIC datagram reassembler channel.
- **Diagnostics:** Print live 1-second stats to stdout (or window title bar when `--title-stats` is set): `FPS | Bitrate Mbps | Decode ms | Present ms | Drops`.

---

## 9. CLI Interface

### Host (`freeair-host`)
```text
freeair-host \
  --listen :50000 \
  --display 0 \
  --fps 60 \
  --bitrate 100 \
  --codec hevc \
  --chroma 420-10bit \
  --dump-h265 ""         # Optional: write raw Annex-B file locally for Milestone 2 verification
```

### Client (`freeair-client`)
```text
freeair-client \
  --host 192.168.1.50:50000 \
  --cert-pin "" \
  --fullscreen=false \
  --vsync=false \
  --integer-scale=true \
  --title-stats=true
```

---

## 10. Implementation Milestones & Verification Checklist

Implement and verify in strict sequential order. Do not move to the next milestone until all verification checks for the current milestone pass.

### Milestone 1: Protocol & QUIC Transport Core (Cross-Platform Pure Go)
- Implement `pkg/proto` (`packet.go`, `control.go`) and `internal/transport` (`quic_config.go`, `sender.go`, `receiver.go`, `session_host.go`, `session_client.go`).
- **Verification:** `go test -race ./pkg/proto/... ./internal/transport/...` must pass unit tests covering:
  - Header round-trip serialization and malformed/truncated packet rejection.
  - End-to-end loopback QUIC session (`HELLO` → `SESSION_CONFIG`) + multi-datagram frame fragmentation and reassembly (including 1 MB IDR frames) over `SendDatagram` / `ReceiveDatagram`.
  - Out-of-order datagram arrival.
  - Simulated datagram drop triggering `REQUEST_IDR` over the QUIC control stream and suppressing non-keyframes until the next IDR arrives.

### Milestone 2: macOS Capture & Hardware Encode (`cmd/host` + `internal/capture`)
- Implement `capture_darwin.h`, `capture_darwin.m`, `capture_darwin.go`, and `cmd/host/main.go`.
- **Verification (on macOS):**
  - `go build ./cmd/host` succeeds with zero clang/cgo warnings.
  - Running `freeair-host --dump-h265 test.h265 --fps 60 --bitrate 100` for 5 seconds produces a valid Annex-B HEVC stream playable in VLC / `ffplay` and confirmed by `ffprobe` as 10-bit HEVC with exact native display resolution and no B-frames (`has_b_frames=0`).
  - Confirm hardware encoder usage (low CPU usage, under 10% total CPU at 1440p60/4K60).

### Milestone 3: Windows Native Renderer DLL (`native/win_renderer`)
- Implement `CMakeLists.txt`, `renderer_api.h`, `d3d11_presenter.*`, `hw_decoder.*`, and `renderer_api.cpp`.
- Add a tiny C++ standalone smoke test executable (`renderer_smoke.exe`) that reads a local `.h265` file (from Milestone 2) and feeds NAL units into `RendererDecodeAndPresent`.
- **Verification (on Windows):**
  - `cmake --build build --config Release` produces `win_renderer.dll` cleanly.
  - `renderer_smoke.exe test.h265` opens a window, renders crisp 1:1 frames, reports `hw_accelerated == 1` in `RendererStats`, and shows active Video Decode utilization in Windows Task Manager (Nvidia GPU).

### Milestone 4: End-to-End Go Client & LAN Streaming (`cmd/client` + `internal/clientwin`)
- Implement `window_windows.go`, `renderer_windows.go`, and `cmd/client/main.go`.
- **Verification (Mac → Windows over LAN):**
  - `go build ./cmd/client` succeeds on Windows without `cgo` (`CGO_ENABLED=0`).
  - Client connects to host over a single UDP port, negotiates native resolution, and streams smoothly at 60+ fps.
  - Visual 1:1 check: display a 1-pixel checkerboard / sharp monospace text test pattern on macOS and confirm zero scaling blur on the Windows client.
  - Resilience check: simulate packet loss (or temporarily unplug/replug network) and verify automatic IDR recovery within 250 ms without freezing.
  - Measure glass-to-glass latency (stopwatch/camera test) targeting under 16 ms on wired gigabit LAN.

---

## 11. Optional v2 Extensions (Out of Scope for v1)

Keep clean extension seams in `pkg/proto/control.go` so these can be added later over the existing QUIC connection without opening new ports:
- **Input Forwarding:** Capture `WM_INPUT` (Windows Raw Input) mouse deltas and virtual key codes on the client, send binary input packets over a second QUIC stream (or tagged datagrams), and inject on macOS via `CGEventPost(kCGHIDEventTap, event)` (requires macOS Accessibility permission).
- **Audio Streaming:** Register a second `SCStreamOutputTypeAudio` handler on macOS, encode 48 kHz stereo PCM with Opus (`2.5 ms` or `5 ms` frames), transmit as tagged QUIC datagrams, and play back on Windows via WASAPI shared-mode low-latency audio (`IAudioClient3`).
- **HEVC 4:4:4 Fallback Strategy:** If a specific Apple Silicon host lacks hardware `Main444` encoding in VideoToolbox, explore either dual-stream YUV444 or high-bitrate 10-bit 4:2:0 (`150+ Mbps`) tuned with minimal QP.
