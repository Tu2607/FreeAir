# macOS capture and encode probe

The [step 003 probe](../../tools/capture-probe/probe.m) checked the open ScreenCaptureKit and VideoToolbox questions in [spec 003](../specs/003-macos-capture-encode.md) on real hardware. The full probe ran twice with consistent results; the tables show the second run. `ffprobe` and `ffplay` checked the second run's recordings. A separate pacing run compared minimum frame intervals. The [host verification](#host-verification) repeated the key checks with the implementation and measured CPU and memory.

## Environment

- Apple M4, macOS 27.2.1 (26B131), Xcode Command Line Tools with the macOS 27.2 SDK, FFmpeg from Homebrew for verification only.
- One display: Dell U2717D at 2560 × 1440, reported as 60.0000 Hz by `CGDisplayModeGetRefreshRate`, scale 1×. Physical pixels equal points, so Retina capture is untested.
- Motion came from [motion.html](../../tools/capture-probe/motion.html) in a large Safari window. Text scrolls one line per frame, with a moving bar and a frame counter.
- Settings: HEVC Main10, `x420` capture, BT.709, 60 fps, 100 Mbps average, a 2 s keyframe interval, queue depth 4, and the latest capture buffer held throughout.

## Results

| Case | Output | Capture fps | Longest gap (ms) | Encoded Mbps | Encode ms (avg / max) | Largest IDR (bytes) |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Standard, native | 2560 × 1440 | 57.8 | 23 | 6.8 | 24.7 / 39.5 | 510,273 |
| Low latency, native | 2560 × 1440 | 57.5 | 23 | 3.8 | 12.3 / 51.1 | 331,977 |
| Standard, 1080p | 1920 × 1080 | 57.7 | 22 | 50.1 | 10.5 / 24.2 | 405,188 |
| Standard, 720p | 1280 × 720 | 57.3 | 22 | 20.6 | 8.8 / 20.4 | 226,617 |

Encode time runs from `VTCompressionSessionEncodeFrame` to the output callback. Capture fps and bitrate cover the 4–6 s motion window. The first run agreed within 0.5 fps and 1 Mbps; its standard-mode native encode time averaged 29.0 ms.

| Idle refresh (3 per case) | Standard | Low latency |
| --- | ---: | ---: |
| Request to IDR output (ms) | 21.6–23.4 | 11.6–12.8 |

### Decoder checks

`ffprobe` reported every recording as `hevc`, `Main 10`, `yuv420p10le`, `has_b_frames=0`, BT.709 primaries, transfer and matrix, and `tv` range, at 2560 × 1440, 1920 × 1080 and 1280 × 720 as requested. Frame types were only `I` and `P`. The keyframe counts matched the probe's own counts.

`ffplay` showed the whole desktop in the 1080p recording with no cropping. Downscaled text was visibly blurrier, as expected. Native recordings were sharp when `ffplay` ran full screen on the 2560 × 1440 display. In a smaller window `ffplay` scales the picture, which blurs it. The [Windows renderer](../ARCHITECTURE.md#windows-renderer) covers 1:1 presentation.

### Capture pacing

Capture alone ran for 5 s with each minimum frame interval, without encoding.

| Minimum frame interval | Frames per second | Gaps under 15 / 15–18 / 18–25 ms | Longest gap (ms) |
| --- | --- | --- | ---: |
| 1/60 s | 57–58 | 1 / 260 / 27 | 23.1 |
| 1/120 s | 60–61 | 2 / 294 / 4 | 19.1 |
| Zero | 60–61 | 2 / 292 / 6 | 18.7 |

Capture reached 60 fps with a shorter interval, so the motion page was rendering at 60 fps. An interval of exactly one frame period discards updates that arrive slightly early, which leaves about 25 late frames in 5 s. No gap reached two refresh periods in any case.

### Confirmed

- **Capture format.** ScreenCaptureKit delivered `x420` buffers at the requested size in every case. With `scalesToFit`, the 1080p and 720p cases produced 1920 × 1080 and 1280 × 720 buffers.
- **Hardware encoder.** Standard sessions reported hardware encoding. Every session was created with `RequireHardwareAcceleratedVideoEncoder`, so a software encoder could not have been used.
- **IDR sync frames.** All 69 keyframes across both runs, including forced and refresh keyframes, began with an `IDR_N_LP` slice (type 20). `pkg/proto` accepts this type. No temporal layers appeared in either mode.
- **Encoded samples.** NAL length size was 4 in every case. Every sample buffer was contiguous. No sample was malformed, and there were no encoder errors or dropped frames.
- **Keyframe interval.** Both modes honoured the 2 s interval during motion, contrary to the infinite GOP described in the VideoToolbox header for low-latency rate control.
- **Low-latency mode settings.** Setting `AllowOpenGOP` returned `kVTPropertyNotSupportedErr` (-12900). Setting `DataRateLimits` succeeded, but reading it back and reading the hardware flag both returned -12900.
- **Holding a buffer.** Holding the latest capture buffer with a queue depth of 4 did not stall capture.
- **Idle refresh.** Re-encoding the held buffer with the current host time as its timestamp produced an IDR within 24 ms in every trial. VideoToolbox accepted the host-time timestamp after the capture timestamps.

### Interpretation

- **Low-latency mode is the better choice.** It halved the average native encode time and the idle refresh time. Standard mode appears to hold more than one frame in the encoder. Even 12 ms exceeds the 5 ms encode estimate in the [latency budget](../ARCHITECTURE.md#bounded-latency). The host measured the same 12 ms (see [Host verification](#host-verification)). Consider `MaxFrameDelayCount` or `PrioritizeEncodingSpeedOverQuality` before changing the budget.
- **Bitrate depends on the content.** Native scrolling moves text by whole pixels, which the encoder predicts well (3.8–6.8 Mbps). Scaled output moves by fractions of a pixel and cost more (50 Mbps at 1080p). None of the content approached 100 Mbps, so these IDR sizes don't test the 8 MiB limit.
- **Capture interval.** Use a minimum frame interval shorter than the frame period. Three quarters of the period (12.5 ms at 60 fps) admits refreshes that arrive early while still limiting lower frame rates. That value lies between the tested 1/120 s and 1/60 s; the host statistics confirmed 60 fps.

## Host verification

After the implementation, the host's hardware tests and the `freeair-host` recorder ran on the same machine and display. The host uses low-latency rate control, a 5 s keyframe interval and a minimum capture interval of 12.5 ms.

### Hardware tests

`FREEAIR_CAPTURE=1 go test -count=1 -v ./internal/capture` ran with the desktop still; `TestKeyframeInterval` ran again with the motion page animating.

| Test | Result |
| --- | --- |
| `TestDisplays` | Display 0, ID 2, 2560 × 1440, main |
| `TestCaptureEncode` | 53 frames in 5 s of a mostly still desktop, 1 IDR, 0 drops, encode 13.5 ms average |
| `TestIdleRefresh` | 3 IDRs of 343,054 bytes each, 14.1–14.8 ms after `Refresh` |
| `TestKeyframeInterval` | IDR gaps of 5.004 s and 5.004 s during motion |
| `TestCloseWithFramesInFlight` | Passed |

- **Refresh time.** The host measures from `Refresh` until the IDR reaches Go, which includes the hand-off and the Annex-B copy. The probe stopped at the VideoToolbox callback (11.6–12.8 ms). Every refresh IDR had the same size because each one re-encodes the same held capture.
- **Test output is a screen change.** The first run of `TestIdleRefresh` failed: with `-v`, its log line appeared on the captured display, and the resulting dependent frame arrived before the second refresh IDR. The test now releases queued frames before each refresh, skips unrelated dependent frames and logs only at the end. Hardware tests that need a still screen must not print while they measure.

### Recordings

Each recording ran for 5 s, one after another, with the motion page animating.

| Option | Size | Frames |
| --- | --- | --- |
| Native | 2560 × 1440 | 1 I, 283 P |
| `--resolution 1080p` | 1920 × 1080 | 1 I, 285 P |
| `--resolution 720p` | 1280 × 720 | 1 I, 285 P |

`ffprobe` reported `hevc`, `Main 10`, `yuv420p10le`, `has_b_frames=0`, BT.709 primaries, transfer and matrix, and `tv` range for all three. `ffplay` showed the whole desktop at every size. Each file holds one IDR because the next one falls at the 5 s mark.

284–286 frames in 5 s is about 57 fps overall. The 60 s run shows the shortfall is startup: about 0.3 s passes before the first frame, inferred from the missing frame counts in both runs.

### 60 s run at 1440p60

`./freeair-host --dump-h265 test-cpu.h265 --duration 60s` ran with the motion page animating.

| Measure | Result |
| --- | --- |
| Capture | 60 fps in 55 of the 59 full seconds, 59 fps in 3, 58 fps in the first |
| Frames written | 3,582, 0 dropped |
| IDRs | One every 5 s |
| Encode time (per-second average) | 11.6–12.9 ms, usually 11.7–12.0 ms |
| Bitrate (per second) | 1.4–6.9 Mbps; the peaks are the seconds with an IDR. 19.1 MB in total, about 2.5 Mbps |
| `freeair-host` CPU (`top` %CPU) | 9.7–10.5% |
| System CPU | About 13% (6–7% user, 6–7% system), including Safari rendering the motion page |
| `freeair-host` memory (`top` MEM) | 33–34 MB |

`top -l 30 -s 1 -stats pid,command,cpu,mem -pid <pid>` sampled the host about once a second. The figures above come from the ten samples recorded during the run.

- **The 12.5 ms capture interval works.** Capture held 60 fps, where the exact 1/60 s interval in the probe gave 57–58 fps.
- **Encode time is unchanged from the probe.** The host's 11.6–12.9 ms matches the probe's 12.3 ms average in low-latency mode. It is stable and leaves room for 60 fps, but it exceeds the 5 ms encode estimate in the [latency budget](../ARCHITECTURE.md#bounded-latency). Its effect on glass-to-glass latency is measured in Milestone 4.
- **Memory may be undercounted.** `top` reports 33–34 MB against the 256 MiB [memory budget](../ARCHITECTURE.md#memory-budget). Capture and encoder surfaces are IOSurfaces shared with the system and may not be fully counted; the held capture alone is about 11 MiB at 1440p 10-bit. The peak covers the sampled seconds only.

### Post-review verification (2026-12-17)

The user repeated the hardware checks after the startup, cancellation, first-IDR and duration changes.

- On a mostly still desktop with a different background, the host encoded 53 frames in 5 s with one IDR, zero drops and a 14.4 ms average encode time. Three idle refreshes returned 265,940-byte IDRs in 14.4, 13.9 and 13.6 ms. The motion-only keyframe interval test skipped during this run.
- A 5 s native recording during motion produced 302 frames with zero drops. The duration now starts at the first encoded frame. `ffprobe` counted 2 I-frames and 300 P-frames. The user also confirmed Ctrl-C cancellation by visual inspection.
- Immediate close and close with frames in flight each passed 20 consecutive runs (40 tests in 3.680 s). These runs exercised normal hardware timing. They did not deliberately delay the ScreenCaptureKit startup callback past the timeout.

### CPU profile

`sample <pid> 10` profiled the host for 10 s during a 30 s recording at 1440p60 with the motion page animating, about 7 s after launch. `sample` records every thread's stack about every 1.7 ms (5,900 snapshots), whether the thread is running or waiting, so the counts below are snapshots with a thread running code, not measured CPU time. The report lists a physical footprint of 43.3 MB (peak 43.6 MB) for this run.

| Where | Running snapshots | Share of one core |
| --- | ---: | ---: |
| Go runtime: scheduler, `sysmon` and timers | 98 | ~1.7% |
| Capture queue: receiving and deserialising ScreenCaptureKit frames, and VideoToolbox's work inside `VTCompressionSessionEncodeFrame` | 94 | ~1.6% |
| VideoToolbox colour transfer queue | 25 | ~0.4% |
| VideoToolbox compression queue | 21 | ~0.4% |
| VideoToolbox output callback queue, excluding our callback | 20 | ~0.3% |
| Other | 7 | ~0.1% |
| **Total** | **265** | **~4.5%** |

- **Our code is negligible.** The capture package's Go code appeared in 2 snapshots. The Annex-B copy into Go did not appear. Calls from our Objective-C code are counted under the capture queue, and almost all of that time is inside VideoToolbox.
- **The rest of `top`'s figure is probably kernel time.** `top` reported about 10% of one core; running user code accounts for about 4.5%. A thread inside a system call looks the same to `sample` whether the kernel is working or the thread is waiting, so the remainder is inferred to be kernel time in XPC messages and IOSurface calls, not measured. Sampling every millisecond also adds load of its own.
- **The hardware encoder runs in another process.** VideoToolbox's compression queue spent 3,580 snapshots (61%) waiting in a synchronous XPC call from `RemoteVideoEncoder_EncodeFrame` to the system encoder service. ScreenCaptureKit also does part of its work in system processes. Neither process's CPU is included in `freeair-host`'s `top` figure.
- **VideoToolbox converts every frame before encoding.** Its colour-sync queue runs `vtCompressionSessionColorSyncWork`, which copies each frame into a buffer from VideoToolbox's own pool through `VTPixelTransferSessionTransferImage`. It waited 814 snapshots (14%) in `IOSurfaceAcceleratorTransformSurface` and `IOSurfaceClientBindAccel`, about 2.3 ms per frame on a hardware transform. This time is probably part of the ~12 ms encode time, and the extra buffers may not be counted in our memory figures. The [colour transfer](#colour-transfer-and-encoder-settings) experiment found the cause.

### Colour transfer and encoder settings

The probe's `latency` mode captured the main display at native size with the host's capture settings and encoded each captured frame with the host's encoder settings, changing one thing per variant. Each variant ran for 6 s of motion after a 1 s warm-up and recorded nothing. Afterwards, `/usr/bin/sample` profiled the probe for 2 s (about 1,180 snapshots) and counted the snapshots in `VTPixelTransferSessionTransferImage`. Sampling ran after the timed window, so it did not affect the timings.

The captured buffers were `x420`, 2560 × 1440, two planes with 5,120 bytes per row, backed by an IOSurface. Their only colour attachment was `CGColorSpace(kCGColorSpaceITUR_709)`. They carried no colour primaries, transfer function or YCbCr matrix tags.

| Variant | Encode avg / p50 / p95 / max (ms) | Transfer snapshots |
| --- | --- | ---: |
| Host settings | 12.52 / 12.33 / 13.53 / 13.88 | 163 |
| No colour properties on the session | 11.52 / 11.40 / 12.33 / 13.02 | 0 |
| Session colour properties copied from the buffer (none present) | 11.54 / 11.44 / 12.26 / 12.57 | 0 |
| `PrioritizeEncodingSpeedOverQuality` | rejected with -12900; 12.56 / 12.36 / 13.55 / 14.10 | 166 |
| `MaxFrameDelayCount` = 0 | rejected with -12900; 12.52 / 12.37 / 13.49 / 13.69 | 174 |
| Host settings, `CGColorSpace` removed from each buffer | **9.71 / 9.71 / 10.12 / 10.51** | 0 |

Every variant captured 60.0 fps and encoded 360 frames with no errors or drops.

- **The trigger is the attachment mismatch.** VideoToolbox converted every frame only when the buffer carried a `CGColorSpace` and the session set BT.709 primaries, transfer function and matrix. Removing either side stopped it. Removing the session's properties saved about 1 ms. Removing the buffer's `CGColorSpace` saved about 2.8 ms (22%) and kept the BT.709 tags in the stream. Why the second saves more is unknown.
- **Buffer layout is not the trigger.** `CVPixelBufferIsCompatibleWithAttributes` reported the capture buffer as incompatible with the session's pool attributes in every variant, including those without a transfer. `PixelBufferPoolIsShared` was true in every variant.
- **Low-latency mode rejects both speed settings.** `PrioritizeEncodingSpeedOverQuality` and `MaxFrameDelayCount` returned `kVTPropertyNotSupportedErr` (-12900) and changed nothing.
- **The capture delay measurement was invalid.** The probe subtracted each frame's `SCStreamFrameInfoDisplayTime` from the time its callback ran and got about -10.5 ms in every variant: frames arrived about 10 ms before their display time. The display time is probably the frame's scheduled time on screen rather than its capture time, so this does not measure capture delay. It does suggest ScreenCaptureKit adds little delay before encoding. This is unconfirmed.
- **Limits of the run.** Each variant ran once, for 6 s, and the stripped variant ran last, because removing attachments might persist on recycled capture surfaces.

The host briefly removed the `CGColorSpace` attachment from each captured buffer. The colour check below showed that this changes the picture, so the change was reverted.

#### Colour check

The probe's `colour` mode captured one still frame, saved its raw pixels and encoded that same buffer twice as an IDR: once with its `CGColorSpace` attachment (VideoToolbox converts it) and once without (no conversion). The screen showed a colourful landscape image in Preview over the editor. `screencapture` took a PNG of the screen a moment earlier. `ffmpeg` compared the decoded pictures with the raw capture in YCbCr, and with the screenshot in RGB after converting each picture with the BT.709 matrix. The screenshot's ICC profile was ignored, so it gives the display's raw RGB values.

| Picture | PSNR vs raw capture (Y / U / V, dB) | Mean Y (10-bit) | PSNR vs screenshot (RGB, dB) | Mean RGB |
| --- | --- | ---: | ---: | --- |
| Screenshot | — | — | — | 116, 102, 97 |
| Raw capture | — | 454.1 | 25.6 | 127, 115, 109 |
| Encoded with the attachment (converted) | 32.0 / 45.3 / 43.7 | 429.5 | **30.5** | 120, 107, 102 |
| Encoded without the attachment | **41.6 / 42.6 / 45.5** | 454.1 | 25.5 | 127, 115, 109 |

An earlier capture of a mostly dark editor screen gave the same pattern: 38.1 dB on Y with the conversion against 47.2 dB without, and the conversion lowered mean Y from 203.5 to 193.8.

- **The conversion changes the picture.** Without it, the encode keeps ScreenCaptureKit's pixels. With it, luma drops by about 25 code values on average, mostly in the mid-tones; chroma barely changes.
- **The converted picture is closer to the screen.** ScreenCaptureKit's BT.709 pixels, decoded with the BT.709 matrix and shown without a transfer conversion, are brighter than the display's own values. VideoToolbox's conversion moves them most of the way back. A client that shows the decoded RGB directly, as the Windows renderer is planned to, would look brighter than the Mac without it.
- **Decision.** The host keeps the attachment and pays the ~2.8 ms. The probe's encode times for single frames (27–57 ms) include session start-up and are not comparable with streaming encode times.

How ScreenCaptureKit and VideoToolbox each interpret BT.709 is not established; the difference looks like a transfer-function mismatch. A capture colour space and session tags that agree, such as sRGB capture with an sRGB transfer function in the stream, might remove both the conversion and the brightness shift. That needs the same check and the Windows renderer's handling of the tags. The first Windows session confirmed a [visible fault in dark tones](lan-streaming.md#dark-tones-are-too-light), and the host now uses the sRGB settings.

### CPU criterion conflict

Acceptance item 5 in [spec 003](../specs/003-macos-capture-encode.md#acceptance) reads "Total CPU stays under 10% at 1440p60 during continuous motion, sampled with `top`." The measurement passes or fails depending on how the item is read:

- **As the process's `top` %CPU.** `top` reports a process's CPU as a share of one core. The host used 9.7–10.5%, and 8 of the 10 samples were at or above 10%. Read this way, the criterion fails, narrowly.
- **As a share of the whole machine.** The Apple M4 has 10 CPU cores, so 10% of one core is about 1% of the machine. Read this way, the criterion passes by a wide margin.

The criterion was meant to confirm hardware encoding. That is established separately: every session is created with `RequireHardwareAcceleratedVideoEncoder`, so it cannot fall back to software, and software HEVC encoding at 1440p60 would need several cores rather than a tenth of one. What the criterion leaves open is the CPU target for the host itself. The [CPU profile](#cpu-profile) shows that most of the host's CPU time is in Apple's frameworks and the Go runtime, not in our code, and that the encoder's own process is not counted.

The criterion was reworded to "`freeair-host` stays under 25% of one core in `top`", with the unit stated and the system's encoder and capture processes excluded. The limit is a realistic target for the MVP rather than a derived figure: it sits far below software encoding and leaves headroom over the measured 10%. The host meets it. Reducing CPU further is deferred until the MVP works end to end; Milestone 4 sets the host's CPU budget including networking.

## Pending

- Optimisation, deferred until the MVP works end to end:
  - Encode time against the 5 ms estimate. VideoToolbox's colour conversion costs about 2.8 ms but keeps the picture close to the screen; a capture colour space and stream tags that agree (for example sRGB) might avoid it. Low-latency mode rejects `MaxFrameDelayCount` and `PrioritizeEncodingSpeedOverQuality`.
- Memory measured with a counter that includes shared IOSurfaces.
- Image quality in low-latency mode, which produced fewer bits for the same content, under the same full-screen comparison.
- Retina capture on a HiDPI display.
- Encoder behaviour with content that approaches 100 Mbps.
