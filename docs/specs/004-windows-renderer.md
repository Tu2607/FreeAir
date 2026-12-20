# 004 — Windows native renderer DLL

## Objective and scope

Implement the Windows x64 hardware HEVC Main10 decoder and Direct3D 11 presenter in `win_renderer.dll`, together with a standalone C++17 smoke player (`renderer_smoke.exe`) and automated renderer tests that play local `.h265` recordings from [Milestone 2](003-macos-capture-encode.md) at 1:1 pixel accuracy with zero CPU pixel readback.

Follow the [Windows renderer](../ARCHITECTURE.md#windows-renderer), [playback timing](../ARCHITECTURE.md#playback-timing) and [memory budget](../ARCHITECTURE.md#memory-budget) designs. Pure-Go client window wiring, QUIC integration and LAN streaming belong to Milestone 4.

## Work sequence and layout

1. **Portable Annex-B splitter and tests:** split raw `.h265` byte streams into complete access units capped at `8 MiB` (`proto.MaxPictureBytes`), testable on both macOS and Windows.
2. **C ABI and D3D11 presenter:** device creation, tearing check, swap chain, `ID3D11VideoProcessor` P010 → RGB conversion, explicit BT.709 limited-to-full-range colour space, 1:1 and aspect-fit destination rectangles, and lock-free `RendererResize` staging.
3. **Shared-device `D3D11VA` decoder:** FFmpeg hardware device context bound to the presenter's `ID3D11Device`, hardware-only `get_format` gate, decoder-owned padded input copy, bounded GPU surface ring and GOP flush.
4. **`renderer_smoke.exe` and Windows automated checks:** Per-Monitor DPI v2 window, 1:1 playback of Milestone 2 recordings, and `--self-test` verification of reference-only decode, caller buffer reuse under slow rendering, resize/minimize/idle redraw and shutdown.
5. **Documentation:** record Windows hardware measurements and update architecture, development, testing and roadmap docs.

```text
native/win_renderer/
  CMakeLists.txt        # Builds win_renderer.dll, renderer_smoke.exe, annexb_splitter_test
  renderer_api.h        # Stable extern "C" ABI (pointer/integer args for pure-Go LazyDLL)
  renderer_api.cpp      # Handle lifecycle, 3-slot GPU frame ring, thread serialization, atomic stats
  d3d11_presenter.hpp   # D3D11 device, swap chain, VideoProcessor (P010 -> R10G10B10A2 / BGRA8)
  d3d11_presenter.cpp
  hw_decoder.hpp        # FFmpeg AV_HWDEVICE_TYPE_D3D11VA HEVC Main10 decoder
  hw_decoder.cpp
  annexb_splitter.hpp   # Portable HEVC Annex-B access-unit splitter for local .h265 files
  annexb_splitter.cpp
  annexb_splitter_test.cpp
  smoke_main.cpp        # renderer_smoke.exe player and --self-test harness
```

## Interfaces

Resolve the [draft ABI gap](../ARCHITECTURE.md#windows-renderer) by separating `RendererDecode` from `RendererPresent` while keeping `RendererDecodeAndPresent` for direct callers. Every parameter and return value is an integer or pointer so Milestone 4's `CGO_ENABLED=0` `golang.org/x/sys/windows.LazyProc.Call` passes all arguments in Win64 general-purpose registers without shims.

```c
#pragma once
#include <stdint.h>

#ifdef _WIN32
  #ifdef FA_RENDERER_EXPORTS
    #define FA_API __declspec(dllexport)
  #else
    #define FA_API __declspec(dllimport)
  #endif
#else
  #define FA_API
#endif

#ifdef __cplusplus
extern "C" {
#endif

typedef struct RendererHandle RendererHandle;

enum {
    RENDERER_CODEC_HEVC = 1,
};

enum {
    RENDERER_DECODE_NONE           = 0,
    RENDERER_DECODE_KEYFRAME       = 1u << 0, // Access unit starts an IDR
    RENDERER_DECODE_REFERENCE_ONLY = 1u << 1, // Decode into DPB only; do not queue for presentation
    RENDERER_DECODE_FLUSH          = 1u << 2, // Flush decoder DPB and discard queued unpresented frames first
};

typedef struct RendererConfig {
    uint32_t width;         // Expected stream width (0 = accept any valid SPS width up to 2560)
    uint32_t height;        // Expected stream height (0 = accept any valid SPS height up to 1440)
    uint32_t codec_id;      // Must be RENDERER_CODEC_HEVC (1)
    uint32_t bit_depth;     // Must be 10 (HEVC Main10 -> P010)
    uint32_t vsync;         // 0 = immediate (allow tearing when supported), 1 = sync to vblank
    uint32_t integer_scale; // 1 = exact 1:1 centered (aspect-fit if window < stream), 0 = aspect-fit
} RendererConfig;

typedef struct RendererStats {
    uint64_t frames_decoded;
    uint64_t frames_presented;
    uint64_t frames_dropped;   // Decoded frames skipped/evicted without presentation (includes REFERENCE_ONLY)
    uint64_t decode_time_us;   // Cumulative decode time in microseconds
    uint64_t present_time_us;  // Cumulative blit + Present time in microseconds
    double   avg_decode_ms;
    double   avg_present_ms;
    uint32_t stream_width;     // Visible decoded stream width (0 until first decode)
    uint32_t stream_height;    // Visible decoded stream height (0 until first decode)
    uint32_t hw_accelerated;   // 1 when D3D11VA hardware decode is active, 0 otherwise
    uint32_t reserved;         // Explicit padding; static_assert(sizeof(RendererStats) == 72)
} RendererStats;

FA_API RendererHandle* RendererCreate(void* hwnd, const RendererConfig* cfg, char* err_buf, int err_buf_len);
FA_API int             RendererConfigureStream(RendererHandle* h, uint32_t width, uint32_t height);
FA_API int             RendererDecode(RendererHandle* h, const uint8_t* annex_b, uint32_t len, uint64_t frame_id, uint32_t flags);
FA_API int             RendererPresent(RendererHandle* h, uint64_t frame_id);
FA_API int             RendererDecodeAndPresent(RendererHandle* h, const uint8_t* annex_b, uint32_t len, uint64_t frame_id, uint32_t flags);
FA_API int             RendererResize(RendererHandle* h, uint32_t width, uint32_t height);
FA_API void            RendererGetStats(const RendererHandle* h, RendererStats* out);
FA_API int             RendererLastError(const RendererHandle* h, char* err_buf, int err_buf_len);
FA_API void            RendererDestroy(RendererHandle* h);

#ifdef __cplusplus
}
#endif
```

### Ownership, queueing and threading

- **Input buffer lifetime:** `RendererDecode` validates `0 < len <= 8 * 1024 * 1024` and copies `[annex_b, annex_b + len)` into a reusable internal buffer allocated with `AV_INPUT_BUFFER_PADDING_SIZE` zeroed trailing bytes before calling `avcodec_send_packet`. The caller retains ownership of `annex_b` and may reuse or free it immediately on return.
- **Decoded GPU surface ring:** `RendererHandle` pre-allocates a 3-slot ring of `AVFrame*` references (sufficient for `--buffer-frames` 0, 1 or 2) plus one `last_presented` `AVFrame*` for idle window redraws, and sets `codecCtx->extra_hw_frames = 4` so the fixed D3D11VA texture array pool cannot starve.
  - With `RENDERER_DECODE_REFERENCE_ONLY`, `RendererDecode` updates the decoder's DPB, immediately calls `av_frame_unref`, and increments `frames_decoded` and `frames_dropped`.
  - Otherwise `frame_id` must be nonzero and strictly increasing (until a flush). If all 3 slots are full, the oldest unpresented slot is evicted (`av_frame_unref`, `frames_dropped++`).
  - `RendererPresent(h, frame_id)` unrefs any queued slots older than `frame_id` (`frames_dropped++`), blits and presents `frame_id`, moves its surface reference to `last_presented` (unreffing the prior `last_presented`), and increments `frames_presented`.
  - `RendererPresent(h, 0)` re-blits and presents `last_presented` at the current window size without changing `frames_presented`, allowing immediate crisp redraws when an idle window is resized.
  - `RENDERER_DECODE_FLUSH` and `RendererConfigureStream` call `avcodec_flush_buffers` and unref all queued unpresented slots while keeping `last_presented` visible on the swap chain until a new frame is presented.
- **Serialization and non-blocking resize:** `RendererDecode`, `RendererPresent`, `RendererConfigureStream` and `RendererDestroy` serialize on an internal mutex and are intended to run on a single render thread. `RendererResize` atomically records `(pending_width, pending_height)` without locking that mutex, preventing Win32 `WM_SIZE` ↔ DXGI `Present` deadlocks; the render thread applies `ResizeBuffers` right before acquiring the next back buffer. `RendererGetStats` reads atomic counters without blocking on `Decode` or `Present`.

## D3D11 and `D3D11VA` pipeline

1. **Device and swap chain (`d3d11_presenter`):**
   - Create a hardware `ID3D11Device` (`D3D_DRIVER_TYPE_HARDWARE`, `D3D11_CREATE_DEVICE_VIDEO_SUPPORT`, feature levels `11_1` / `11_0`; add `D3D11_CREATE_DEVICE_DEBUG` in Debug builds when the SDK layer is installed).
   - Use a small local COM RAII wrapper rather than `Microsoft::WRL::ComPtr` so the source compiles identically under both MSVC and `clang-cl`.
   - Enable `ID3D11Multithread::SetMultithreadProtected(TRUE)` on the immediate context before initializing FFmpeg `D3D11VA`.
   - Query `IDXGIFactory5` tearing support and call `MakeWindowAssociation(hwnd, DXGI_MWA_NO_ALT_ENTER)` so `Alt+Enter` stays under application borderless-fullscreen control instead of entering exclusive fullscreen (which conflicts with `DXGI_PRESENT_ALLOW_TEARING`).
   - Create a flip-model `IDXGISwapChain1` (`BufferCount = 2`, `DXGI_SWAP_EFFECT_FLIP_DISCARD`, `DXGI_SCALING_NONE`, `DXGI_SWAP_CHAIN_FLAG_ALLOW_TEARING` when supported). Select `DXGI_FORMAT_R10G10B10A2_UNORM` when the device supports display + video processor output on it, falling back to `DXGI_FORMAT_B8G8R8A8_UNORM`, and tag `DXGI_COLOR_SPACE_RGB_FULL_G22_NONE_P709` via `IDXGISwapChain3` when available.
2. **Hardware decoder (`hw_decoder`):**
   - Require `codec_id == RENDERER_CODEC_HEVC` and `bit_depth == 10`; reject other combinations in `RendererCreate` rather than leaving untested H.264 or 8-bit paths enabled.
   - Share `d3d11Device` (`AddRef`) via `AV_HWDEVICE_TYPE_D3D11VA` (`AVD3D11VADeviceContext`), configure `AV_CODEC_FLAG_LOW_DELAY`, `thread_count = 1`, and `extra_hw_frames = 4`.
   - In `get_format`, verify before GPU surface allocation that:
     - `0 < ctx->width <= 2560` and `0 < ctx->height <= 1440`;
     - `ctx->width == expected_width && ctx->height == expected_height` whenever nonzero expected dimensions are configured;
     - `ctx->sw_pix_fmt == AV_PIX_FMT_YUV420P10LE`; and
     - `AV_PIX_FMT_D3D11` is offered in `pix_fmts`.
     Return `AV_PIX_FMT_NONE` on any mismatch so FFmpeg aborts immediately without software fallback or oversized VRAM allocation.
   - Require each complete access unit to yield one `AV_PIX_FMT_D3D11` frame immediately; treat `AVERROR(EAGAIN)` (missing picture or B-frame reordering delay) as a decode error.
3. **Zero-readback blit and scaling:**
   - Build/cache `ID3D11VideoProcessorEnumerator` and `ID3D11VideoProcessor` keyed on `(texDesc.Width, texDesc.Height)` (the padded D3D11VA array texture dimensions) and `(dstWidth, dstHeight)`.
   - Set `SourceRect` to the visible picture `{0, 0, visibleWidth, visibleHeight}` so codec CTU alignment padding (for example `1472` rows for `1440p` or `1088` rows for `1080p`) is cropped cleanly before output mapping.
   - Disable driver video enhancements (`VideoProcessorSetStreamAutoProcessingMode(vp, 0, FALSE)`), set opaque black background and full `TargetRect`, and explicitly configure BT.709 studio-range YCbCr input (`DXGI_COLOR_SPACE_YCBCR_STUDIO_G22_LEFT_P709`) to full-range RGB BT.709 output (`DXGI_COLOR_SPACE_RGB_FULL_G22_NONE_P709`) via `ID3D11VideoContext1` (with `ID3D11VideoContext` fallback).
   - Compute `DestRect`:
     - When `integer_scale == 1` and `dstWidth >= visibleWidth && dstHeight >= visibleHeight`: exact 1:1 `{ (dstW - srcW)/2, (dstH - srcH)/2, ... }` (`VideoProcessorBlt` has no point-sampling filter, so 1:1 is the only blur-free hardware blit).
     - When `integer_scale == 0` or the window is smaller than the stream: aspect-preserving fit centered inside `(dstWidth, dstHeight)` so no part of the desktop is cropped in a smaller bordered window.
   - Present with `SyncInterval = vsync ? 1 : 0` and `(!vsync && tearingSupported) ? DXGI_PRESENT_ALLOW_TEARING : 0`.

## Dependencies and network exposure

- **Dependencies:** Windows 10/11 SDK (`d3d11.lib`, `dxgi.lib`, `user32.lib`) and an **LGPL v2.1+ shared build of FFmpeg 6.0+** (`avcodec`, `avutil` only — no `avformat`, `swscale` or GPL codecs). Build natively on Windows with CMake 3.24+ and MSVC 2022 (or `clang-cl`) in C++17 mode with `/W4 /WX`, passing `-DFFMPEG_ROOT=<path>` (or a `vcpkg` toolchain). An optional `clang-cl` + `xwin` CMake toolchain file may be used to cross-compile the same project from macOS. `CMakeLists.txt` stages `win_renderer.dll` and the FFmpeg runtime DLLs beside `renderer_smoke.exe`.
- **Network exposure:** None. Neither `win_renderer.dll` nor `renderer_smoke.exe` links Winsock or opens sockets. [NETWORKING.md](../NETWORKING.md) needs no new entries.

## Failure handling

- **Hardware-only guarantee:** Fail closed in `RendererCreate` or `RendererDecode` with an actionable diagnostic via `err_buf` / `RendererLastError` when no hardware D3D11 video device exists, `D3D11VA` HEVC Main10 is unsupported, or any decoded frame is not `AV_PIX_FMT_D3D11`.
- **Minimized and occluded windows:** `RendererResize(h, 0, 0)` marks the window minimized without calling `ResizeBuffers`. While minimized or when `Present` returns `DXGI_STATUS_OCCLUDED`, `RendererDecode` continues maintaining DPB references and `RendererPresent` skips blitting without failing.
- **Device removal and bounds:** Report `DXGI_ERROR_DEVICE_REMOVED` / `DEVICE_RESET` (including `GetDeviceRemovedReason()`), malformed or oversized (`> 8 MiB`) packets, and unknown `frame_id` values as negative return codes without crashing or leaking COM/FFmpeg references. Release all views before `ResizeBuffers` and release all GPU/FFmpeg objects on `RendererDestroy`.

## Smoke player (`renderer_smoke.exe`)

```text
renderer_smoke.exe <recording.h265> [--fps 60] [--vsync] [--stretch]
                   [--fullscreen] [--loop] [--self-test]
```

- Sets `DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2` before window creation and links only `win_renderer.dll` and Win32 (`user32`), exercising the exact DLL boundary Milestone 4 will load from Go.
- Decodes the first IDR to learn `(stream_width, stream_height)`, then sizes the window before showing it: borderless `WS_POPUP` covering the monitor when `--fullscreen` is passed or when the stream fits the monitor but exceeds its bordered work area (such as a `2560 × 1440` recording on a `2560 × 1440` monitor), and an exact-client-size `WS_OVERLAPPEDWINDOW` otherwise. `F11` / `Alt+Enter` toggles fullscreen; `Esc` exits.
- Paces frames with `QueryPerformanceCounter` at `--fps` (default 60), prints 1-second stats (`fps | decode ms | present ms | decoded | presented | dropped | hw | WxH`), and at EOF either holds the final frame until closed (default, redrawn on resize via `RendererPresent(h, 0)`), loops cleanly with `RENDERER_DECODE_FLUSH` (`--loop`), or runs the automated suite and exits (`--self-test`).

## Security, convenience and performance

- **Security:** Zero network listeners. Compressed inputs are length-checked (`<= 8 MiB`) and copied with zeroed `AV_INPUT_BUFFER_PADDING_SIZE` padding so FFmpeg bitstream readers never over-read caller memory. `get_format` enforces codec/chroma and the `2560 × 1440` ceiling before allocating GPU texture arrays. Frame bytes are never logged.
- **Convenience:** `renderer_smoke.exe test.h265` inspects the stream dimensions from the first IDR and automatically picks an unscaled 1:1 window (or borderless fullscreen when native matches the display), while staging FFmpeg DLLs automatically at build time.
- **Performance:** Decoded pixels stay exclusively on the GPU (`D3D11VA` `P010` texture array → `VideoProcessorBlt` → flip-model swap chain) with single-threaded low-delay decode (`thread_count = 1`) and tearing-enabled immediate presentation when `--vsync` is off.
- **Trade-offs:**
  - Copying compressed pictures across the DLL boundary adds one CPU memcpy (~50–350 KB typical, `<= 8 MiB` cap) in exchange for trivial caller buffer lifetime across Go/C++ and safe FFmpeg input padding.
  - FFmpeg's `D3D11VA` HEVC surface pool allocates `16 + 2 + extra_hw_frames` = 22 `P010` surfaces (~232 MiB VRAM at 1440p) plus two swap chain buffers (~28 MiB), putting dedicated GPU + system memory close to the [256 MiB profiling target](../ARCHITECTURE.md#memory-budget). Milestone 3 will measure actual system and dedicated GPU memory on Windows before any custom pool-size tuning.

## Tests

- **Portable C++ unit tests (`annexb_splitter_test`, runnable on macOS and Windows):**
  - 3- and 4-byte start codes, VPS+SPS+PPS+IDR + P-frame sequences, multi-slice pictures (`first_slice_segment_in_pic_flag`), trailing bytes at EOF, empty/garbage inputs, and `> 8 MiB` access-unit rejection.
- **Windows automated DLL verification (`renderer_smoke.exe <recording.h265> --self-test`):**
  - **Config and malformed-input rejection:** invalid `codec_id`/`bit_depth`, oversized dimensions, mismatched `RendererConfigureStream` dimensions, empty/`> 8 MiB`/corrupt payloads.
  - **Decode without presentation:** decode an IDR and a chain of dependent P-frames with `RENDERER_DECODE_REFERENCE_ONLY` (and by skipping queued `frame_id`s), then decode and present a subsequent P-frame; require zero decode errors and matching `frames_decoded` / `frames_presented` / `frames_dropped` counts.
  - **Caller buffer reuse during slow rendering:** reuse a single input buffer across a full GOP, overwriting it with `0xAA` immediately after each `RendererDecode` while delaying presentation (`Sleep(25)` / `vsync = 1`).
  - **Resize, minimize, idle redraw, GOP flush and shutdown:** exercise multiple `RendererResize` transitions, `(0, 0)` minimize + restore, `RendererPresent(h, 0)` idle redraw, `RENDERER_DECODE_FLUSH` mid-stream restart, and concurrent `WM_SIZE` racing with rendering followed by window close and `RendererDestroy` (checking zero live D3D11 leaks when the debug layer is present).
- **Interactive Windows hardware check:** play Milestone 2 recordings (`native` 1440p, `1080p`, `720p`) with `renderer_smoke.exe` (`--loop` for Task Manager sampling).

## Acceptance

Pass the [Milestone 3 checklist](../TESTING.md#milestone-checklist) with results recorded in `docs/research/windows-renderer.md`:

1. `go vet ./...`, `go test -race ./...` and `annexb_splitter_test` pass on macOS; `cmake --build build --config Release` on Windows x64 builds `win_renderer.dll` and `renderer_smoke.exe` with zero warnings.
2. `renderer_smoke.exe test.h265 --self-test` passes all automated checks (reference-only decode, buffer reuse under slow rendering, resize/minimize/idle redraw, GOP flush, malformed-input rejection and clean shutdown) and reports `hw_accelerated == 1`.
3. `renderer_smoke.exe test.h265 --loop` opens a DPI-unscaled window, renders crisp 1:1 frames from the Milestone 2 recording (plus `1080p` and `720p` recordings), reports `hw_accelerated == 1`, and shows active **Video Decode** engine utilization on the Nvidia GPU in Windows Task Manager. Record Windows/GPU/driver/FFmpeg versions, average decode and present times, CPU %, and system + dedicated GPU memory.
4. Update [ARCHITECTURE.md](../ARCHITECTURE.md) (finalized C ABI and resolved pre-Milestone-3 open questions), [DEVELOPMENT.md](../DEVELOPMENT.md), [TESTING.md](../TESTING.md), [ROADMAP.md](../ROADMAP.md), [README.md](../../README.md), [decisions/README.md](../decisions/README.md) and [specs/README.md](README.md).
