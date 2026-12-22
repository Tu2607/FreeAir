# Windows renderer verification

Milestone 3 closed on 2026-12-21. See [spec 004](../specs/004-windows-renderer.md), the [renderer design](../ARCHITECTURE.md#windows-renderer), [build instructions](../DEVELOPMENT.md#building-the-renderer) and [test procedure](../TESTING.md#milestone-3-windows-native-renderer-dll-nativewin_renderer).

## Local results

- macOS passed `go vet ./...` and `go test -race ./...` with loopback enabled.
- Apple Clang passed the portable CTest suite in Release and with AddressSanitizer and UndefinedBehaviorSanitizer. Tests include chunk boundaries, mixed start codes, multiple slices, consecutive pictures, parameter sets, truncated input and the 8 MiB boundary.
- A synthetic 2560 × 1440 HEVC Main10 4:2:0 test pattern with no B-frames yielded the same 90 pictures counted by ffprobe. Reading in 127-byte chunks under sanitizers and concatenating the results reproduced the original file byte for byte. This clip contains no captured desktop data.
- LLVM-MinGW Clang 23.1.8 on macOS cross-built the Windows x64 Release DLL, player and parser test with `-Wall -Wextra -Werror`. The debug DLL sources passed a syntax check. The binaries have not run on Windows.
- The [Windows LGPL shared kit](https://github.com/FFmpeg-Builds/FFmpeg-Builds/releases) was `ffmpeg-n8.1-latest-win64-lgpl-shared-8.1.zip`, version `n8.1.4-42-g989534991c-20261217`, SHA-256 `39bcbe33aabf98d123c4d4388a63ae076415985055298b126d99eb6de5faecdd`. The upstream latest URL changes. The kit carries LGPL v3. The renderer imports avcodec-62 and avutil-60. PE inspection also found a runtime dependency on swresample-6 through avcodec. The renderer and player have no direct Winsock imports. The general-purpose FFmpeg build imports system networking libraries. FreeAir supplies packets in memory and uses no network input or listeners in this step.

## Revision 2

The Windows x64 Release cross-build, debug DLL syntax check and macOS Release CTest passed again. CMake rejected an invalid header path and a kit missing its runtime DLLs during configuration.

The self-test checks that a rejected zero-ID flush leaves the queued picture available, then tests minimize and restore after draining the queued test resizes. It overwrites the caller buffer throughout playback, uses vsync and adds a 25 ms delay for the first 30 pictures. Use normal playback for performance measurements. FPS and per-call times cover each reporting interval, with cumulative frame counters and a final partial interval at EOF.

## Revision 3

Use `FreeAir-M3-Windows-x64-r3.zip` for manual validation. The Windows x64 Release cross-build and debug syntax check passed. Inspection of the compiled objects confirmed that neither `RendererDecode` nor `HardwareDecoder::Decode` calls `av_frame_alloc` or `av_frame_free`. The renderer and decoder each reuse one scratch frame. The effect on hardware playback has not been measured.

## Native Windows build — 2026-12-18

The user built revision 3 on Windows x64 with Visual Studio 18 2026, MSVC 19.52.37032.0 and SDK 10.0.26100.0 targeting Windows build 10.0.26300. The Release build produced `win_renderer.dll` and `renderer_smoke.exe` with no reported warnings. CTest passed 1/1 (`annexb_splitter_test`, 0.29 s).

The original backslash path failed during the generated glob check. A fresh configuration using `G:/deps/ffmpeg` succeeded. This run used the r3 workaround and did not exercise r3a path normalization.

## Synthetic hardware self-test — 2026-12-18

The user ran the native r3 Release player on `synthetic.h265`. It reported `PASS self-test hw_accelerated=1`. All 90 pictures at 2560 × 1440 decoded, 86 were presented and four were deliberately skipped (three reference-only and one queued skip). No first-receive EAGAIN was reported. The FFmpeg NAL parsing and missing-start-code diagnostics after playback are consistent with the intentional dimension mismatch and corrupt-input tests. A subsequent valid IDR succeeded.

The user reported a 120 Hz PC monitor. The two intervals reported 32.9 and 120.0 fps, with decode/present times of 0.941/2.305 ms and 0.180/8.084 ms respectively. The test delays the first 30 frames and then runs with vsync without normal pacing. Use normal playback to assess 60 fps.

## Synthetic playback observations

The original 2560 × 1440 synthetic loop sustained about 60 fps for roughly 5 min 31 s through the last reported interval. The native r3 player reported 19,852 decoded, 19,852 presented, zero drops and hardware acceleration throughout. Interval rates ranged from 59.1 to 60.8 fps. Interval mean call times ranged from 0.183 to 0.876 ms for decode and 0.054 to 0.196 ms for presentation. Both maxima occurred in the first interval. These counters do not measure individual display refreshes or pixel response.

The user saw no tearing and slight smearing around the moving cyan arm in the upper right. On a Ryzen 9 7900X and RTX 5070 Ti, reported CPU was 0.1–0.2%, process memory about 48.5 MB and GPU utilization 16–18% with Video Decode active. The GPU memory readings were adapter totals and cannot establish the renderer footprint.

Software decoding the original clip showed compression artifacts around the dots. A faint extra arm is also present in the generated pattern. For comparison, `dist/FreeAir-M3-motion-control.h265` uses lossless HEVC with the same 90-frame pattern. Its software-decoded frames matched the BT.709 limited-range 10-bit source by SHA-256. The user reported no visible ghosting or smearing with the lossless clip. No renderer change was made between the two tests. This points to compression in the original synthetic clip as the likely cause. Check motion separately on the Mac recordings.

## Mac motion recordings

The native 2560 × 1440, 1920 × 1080 and 1280 × 720 recordings each decoded without errors in FFmpeg. Each had 362 HEVC Main10 pictures (two I, 360 P), 10-bit 4:2:0 and limited-range BT.709. Each began with VPS/SPS/PPS and an IDR followed by P pictures. The renderer splitter produced 362 access units per file and concatenation matched each original byte for byte. Downsampled luma changed throughout all six one-second groups at assumed 60 fps. Raw streams do not establish capture timing.

## Native 1440p recording self-test and fullscreen playback

The r3 Windows Release self-test passed on the Mac recording with hardware acceleration. All 362 pictures decoded, 358 were presented and four were intentionally skipped. The NAL diagnostics followed playback during rejection tests. After the initial slow-render phase, the test reported 120 fps on the 120 Hz monitor. Synthetic resize messages requested a small render area. During subsequent normal playback the user reported good visual quality with no visible ghosting or smearing. Task Manager showed about 121,120 K (118.3 MiB) of active private working set and 10.2–11.1% on GPU 0 Video Decode. Exact pixel mapping remains unconfirmed.

The native r3 Release player ran `native.h265 --loop --fullscreen` at about 60 fps for approximately 6 min 59 s through the last report. All 25,112 decoded pictures were presented with zero reported drops and hardware acceleration active. This covers 69 complete passes of the 362-picture recording plus 134 pictures. Reporting intervals ranged from 59.1 to 60.9 fps. The timing ranges below are interval means including startup, not individual frame extremes.

During the same loop, Task Manager reported 342,336 K dedicated (334.3 MiB) and 12,724 K shared (12.4 MiB) GPU memory for the player. The active private working set plus dedicated GPU memory totaled approximately 452.6 MiB, 76.8% above the 256 MiB profiling target. Shared GPU memory is reported separately to avoid possible overlap with system memory. This snapshot does not establish peak usage or growth over time.

## 1080p recording self-test and fullscreen playback

The native r3 Release player passed `1080p.h265 --self-test` with hardware acceleration. It decoded all 362 pictures at 1920 × 1080 and presented 358, with four intentional skips. After the initial delay phase, the player reported 120 fps with vsync. The NAL diagnostics followed playback during the rejection checks.

The native r3 Release player ran `1080p.h265 --loop --fullscreen` for approximately 4 min 5 s through the last report. All 14,695 pictures were decoded and presented with hardware acceleration and zero reported drops, covering 40 complete passes plus 215 pictures. Interval rates ranged from 59.1 to 60.7 fps. Both maximum interval mean call times occurred at startup.

During 1080p playback the user reported a centered, legible image with some softness and active GPU 0 Video Decode. Task Manager showed 79,624 K active private working set and 216,244 K dedicated GPU memory, totaling 288.9 MiB. Shared GPU memory was 10,228 K with spikes to about 13,000 K (10.0–12.7 MiB), excluded from the sum.

## 720p recording self-test and fullscreen playback

The native r3 Release player passed `720p.h265 --self-test` with hardware acceleration at 1280 × 720. It decoded all 362 pictures, presented 358 and intentionally skipped four. After the slow-render phase, the player reported 120 fps with vsync. The NAL diagnostics followed playback during the rejection checks. All three Mac recordings passed without a reported first-receive EAGAIN.

During the fullscreen loop the user observed a centered, soft image. Task Manager showed GPU 0 – 3D. The [GPU engine column](https://devblogs.microsoft.com/directx/gpus-in-the-task-manager/) identifies the busiest engine for the process. The user also observed activity on the Video Decode graph during playback.

The native r3 Release player ran `720p.h265 --loop --fullscreen` for about 4 min 8 s. All 14,867 pictures were decoded and presented with zero reported drops and hardware acceleration throughout. This covers 41 full passes plus 25 pictures. Interval rates ranged from 59.1 to 60.9 fps.

The active private working set (51,504 K) and dedicated GPU memory (123,676 K) totaled 171.1 MiB. Shared GPU memory (9,204 K, 9.0 MiB) is excluded. Only 720p came under the 256 MiB target. Dedicated GPU memory fell by 123.1 MiB from 1440p to 1080p and another 90.4 MiB at 720p. These snapshots suggest a substantial resolution-dependent cost without identifying a specific allocation.

## Fullscreen results and outstanding measurements

Across the three Mac recording loops the player reported 54,674 presentations and zero drops. The table gives ranges of interval averages including startup. The NVIDIA driver version, exact local FFmpeg kit version, lower-resolution CPU readings and debug-layer results remain unrecorded.

| Recording | 1:1 and Video Decode | FPS | Decode / present ms | CPU | System / dedicated GPU MiB |
| --- | --- | --- | --- | --- | --- |
| Native 1440p | Visual check good, Video Decode active | ~60 | 0.226–0.984 / 0.058–0.210 | 0.1% | 118.3 / 334.3 |
| 1080p | Centered and legible, Video Decode active | ~60 | 0.206–1.042 / 0.060–0.206 | — | 77.8 / 211.2 |
| 720p | Centered and soft, Video Decode active | ~60 | 0.195–1.000 / 0.061–0.210 | — | 50.3 / 120.8 |

Use the player process in Task Manager. Record private working set and dedicated GPU memory separately during steady looping, resize and GOP restarts. Include peaks and note the sampling method. Compare the combined footprint with the 256 MiB profiling target before changing the pool. The printed times measure CPU wall time in the decode and presentation calls, including waits. They do not measure GPU completion or glass-to-glass latency.

## Decoder memory investigation

The approved spec estimated 22 visible-size surfaces. Upstream FFmpeg n8.1 [DXVA frame parameters](https://github.com/FFmpeg/FFmpeg/blob/n8.1/libavcodec/dxva2.c#L542-L579) align HEVC dimensions to 128 pixels and start with 17 surfaces. [Automatic pool setup](https://github.com/FFmpeg/FFmpeg/blob/n8.1/libavcodec/decode.c#L1003-L1064) adds three work surfaces and the [decoder's](../../native/win_renderer/hw_decoder.cpp) four extra frames. With one decoder thread this predicts 24 slices. Verify against the actual Windows kit using the first output texture's GetDesc after each configuration.

| Input | Predicted P010 array dimensions | Payload MiB (3 bytes/pixel × 24) | Dedicated snapshot minus payload MiB |
| --- | --- | ---: | ---: |
| 1440p | 2560 × 1536 | 270.0 | 64.3 |
| 1080p | 1920 × 1152 | 151.9 | 59.3 |
| 720p | 1280 × 768 | 67.5 | 53.3 |

These estimates exclude driver padding and residency effects. The remainder includes presentation and other allocations whose individual costs are unknown. Removing all four extras would save only 45 MiB of nominal 1440p payload. At unchanged system and remaining GPU usage, only six slices would fit the combined target.

Local FFmpeg trace_headers on all three Mac recordings showed sps_max_dec_pic_buffering_minus1[1] = 15 and zero reorder pictures. In the native recording 332 of 360 P pictures selected short-term reference set 14, which lists 15 preceding pictures. Those references need retention even if only a subset predicts the current picture. A six-slice pool cannot support this stream.

Measure private working set and dedicated memory at device creation, first decode, first presentation, steady playback and stream replacement. Log actual array and swap-chain dimensions and counts. Check whether the Mac encoder can emit smaller reference sets before considering a custom pool. FFmpeg's default HEVC allocation is independent of the stream's actual reference count.

## Mac reference count probe, 2026-12-19

In native.h265 all 360 P pictures used the default single active L0 reference. Set 14 marked only its first picture for current prediction. This suggested trying a smaller retained set at the encoder.

On macOS 27.2.1 (26B131), a temporary harness reused makeLatSession, encodeFrame and onEncoded from the [capture probe](../../tools/capture-probe/probe.m). It set [ReferenceBufferCount](https://developer.apple.com/documentation/videotoolbox/kvtcompressionpropertykey_referencebuffercount) before preparation. Each fresh hardware session encoded the same 360 synthetic 2560 × 1440 BGRA frames at 60 fps with scrolling glyph-like patterns and a moving cyan bar. HEVC Main10, low-latency rate control, 100 Mbps target, BT.709, five-second keyframe interval and reordering disabled. No screen capture. One run per setting in table order.

| Requested | Read back | Max negative pictures | SPS DPB pictures | Mbps | Mean / max submit-to-callback ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| Default | -1 | 15 | 16 | 15.049 | 12.432 / 52.839 |
| 1 | 1 | 1 | 2 | 15.048 | 12.176 / 44.584 |
| 2 | 2 | 2 | 3 | 15.049 | 12.257 / 44.385 |
| 4 | 4 | 4 | 5 | 15.050 | 12.222 / 44.983 |

All settings succeeded. Each run completed in 6.005–6.009 seconds with 360 outputs, zero drops, errors or malformed samples. FFmpeg trace_headers confirmed the DPB limits and zero reorder pictures. FFmpeg decoded each file with -xerror -f hash and produced the same raw video SHA-256, d0333658a72ef3345f3557c5658112c7cc6dfb4762de7489d75e5482008c4e97. Pixel equality applies only to this workload. Timing includes startup and cannot establish a speed improvement.

One reference is the first candidate for a paired Windows experiment. Confirm real desktop output and measure the original and reduced arrays on hardware, keeping all display slots, idle redraw and recovery. Preserve compatibility with larger reference sets. No Windows savings measured yet.

## Experiment 005 desktop replay

Decoded all 362 frames from native.h265 to BGRA once and submitted identical rows at 60 fps to two fresh hardware sessions using the probe settings above. This is a second-generation encode of desktop motion. An initial blank-input harness run was discarded. The corrected runs each produced 362 distinct decoded frame hashes and matched frame by frame across settings. Both had zero drops, errors and reordered pictures.

| Setting | SPS DPB pictures | Mbps | Mean / max callback ms | Elapsed s |
| --- | ---: | ---: | ---: | ---: |
| Default | 16 | 2.706 | 13.076 / 54.238 | 6.044 |
| One reference | 2 | 2.705 | 13.079 / 47.115 | 6.044 |

The one-reference file replay1.h265 has SHA-256 ac00a251856b4fee241052912ce713c3ea51cedd69351131b59b3780a0d72aed. Keep both files private. These results do not establish quality on other material or performance during live capture.

The [005 experiment](../specs/005-reference-memory.md) cross-built both Windows Release variants using LLVM-MinGW 20261215 with static C++ runtime and the r3a FFmpeg kit. The local ZIP FreeAir-005.zip has SHA-256 4b019dcda0afe83a409736ad9111e380d5d7b547c592f8e986d34a042b4a2f33. Each directory contains renderer_smoke.exe, annexb_splitter_test.exe, win_renderer.dll, avcodec-62.dll, avutil-60.dll and swresample-6.dll. See the returned Windows results below.

### 005 Windows desktop comparison

Returned Windows logs confirm both self-tests passed with hardware decode (362 decoded, 358 presented, four intentional skips each). NAL errors appeared during rejection tests only. Both fullscreen loops used the same one-reference replay. The actual P010 arrays were 2560 × 1536 with 24 and 8 slices respectively.

| Pool | Private working set MiB | Dedicated MiB | Combined MiB | Highest sampled combined MiB | Last reported presented / dropped |
| --- | ---: | ---: | ---: | ---: | ---: |
| Default | 51.46 | 334.31 | 385.77 | 393.00 | 2733 / 0 |
| Eight | 52.80 | 153.99 | 206.80 | 208.13 | 2676 / 0 |

Means use CIM samples from 10 seconds onward (31 and 30). Maxima include all 34 and 38 samples over about 45 seconds each. Both averaged about 60 fps across reported intervals. Dedicated savings of 180.32 MiB closely match the predicted 180 MiB. Compare against this paired baseline because its private working set was much lower than the earlier Task Manager snapshot. The reason for that difference is unresolved.

The smaller pool met the target in this local player test. Sampling may miss transient peaks. Full queue pressure, sustained resize and reconfiguration, wider workloads and the integrated Go/QUIC client remain unverified. Keep the override restricted to verified one-reference recordings.

### 005 pre-promotion package

LLVM-MinGW 20261215 cross-built the eight-surface Release stress player with the r3a FFmpeg kit and static C++ runtime. Portable Release CTest passed. FreeAir-005-validation.zip SHA-256 is 21f9f5297db3230e56860c7e71848927f7522944054beb081b731f1ad24bb741. The archive passed its integrity check and contains validate.ps1, renderer_smoke.exe, annexb_splitter_test.exe, win_renderer.dll, avcodec-62.dll, avutil-60.dll and swresample-6.dll. [Native stress and soak validation](../TESTING.md#005-pre-promotion-validation) pending.

The experimental Mac recorder captured motion.html in Safari for ten seconds per resolution. Native 1440p, 1080p and 720p produced 602, 601 and 602 frames respectively with zero reported drops. FFmpeg decoded all three files without errors. Each SPS check showed a two-picture DPB, no reordering and at most one preceding reference in the short-term sets. Each clip started with an I picture followed by at least eleven P pictures. Consecutive 160 × 90 grayscale frame hashes differed throughout. All three local SHA-256 checks passed. The captures include desktop areas outside the Safari content and should remain private.

### 005 Windows pre-promotion results

The returned validation logs show the eight-surface self-test passed with hardware decoding (602 decoded, 598 presented, four intentional skips). NAL diagnostics are consistent with the rejection tests. No self-test CSV was produced. The script requires both private working set and positive dedicated GPU counters for a sample. The logs do not identify which counter was unavailable.

All 61 pressure and recovery steps passed, including 20 cycles from 1440p through 1080p and 720p back to 1440p. Each array trace showed the expected aligned dimensions and eight slices. Of 17 CIM samples, nine exceeded 256 MiB combined. The highest observed was 373.85 MiB at 16.86 s (155.65 private, 218.20 dedicated). The final sample was 221.08 MiB. Sampling roughly every 1.2 s misses some transitions. This process exited without a steady 1440p hold, so memory settling after reconfiguration remains unverified.

The separate 30-minute 1440p loop reported 107,940 presented of 107,940 decoded through the last interval. All 1,781 reports showed hardware decode and zero drops. Interval FPS averaged 60.00 (59.1–61.0). Mean reported decode and present times were 0.329 and 0.094 ms. The 1,490 CIM samples through 1800.06 s averaged 51.30 MiB private and 153.99 MiB dedicated, 205.30 MiB combined, with a sampled maximum of 209.09 MiB. First and last five-minute combined means were 205.30 and 205.69 MiB. No sustained growth was apparent during fixed-resolution playback. This test covers the local player only.

The operator reported at most 15 seconds of application switching over the 30-minute run. Its timing relative to the separate stress process is unknown. There is no basis for attributing the 373.85 MiB sample to switching applications. The fixed-resolution soak supports promotion for one-reference streams. The 256 MiB target remains advisory.

### Promotion verification

The [005 amendment](../specs/005-reference-memory.md#approved-amendment--promote-the-measured-configuration) promoted one-reference encoding and conditional pool selection. The default Mac recorder built. Go vet and race tests passed. A temporary hardware probe used the promoted encoder properties on synthetic BGRA input. The portable selector chose the compact pool for 720p, 1080p and 1440p VideoToolbox output and the standard pool for a larger-reference x265 stream. AddressSanitizer and UndefinedBehaviorSanitizer reported no errors during classification or prefix truncation tests. Both portable Release CTest cases passed.

LLVM-MinGW 20261215 cross-built Windows x64 Release with diagnostics off and on. The current FFmpeg n8.1 shared development archive (SHA-256 57debb6c20f70bc884c2167a2b2a0ece861ec5baef7b27d4d0a7770444523a05) differed from the earlier kit. The Windows measurements above cover the fixed eight-surface experiment. Native Windows execution of the automatic selector remains unverified.

## Milestone 3 closeout

Milestone 3 was accepted on the recorded hardware playback, pressure and soak results. The [original measurement gaps](#fullscreen-results-and-outstanding-measurements) remain documented, including missing driver, kit, CPU and debug-layer results.

Milestone 4 owns [native verification of automatic pool selection](../specs/006-lan-streaming.md#acceptance). Confirm that the integrated Windows client selects the eight-surface pool for the promoted one-reference stream. The fixed-pool tests above establish no result for automatic selection.
