# LAN streaming validation

Status of [spec 006](../specs/006-lan-streaming.md). Automated checks and the first hardware session ran on 2026-12-21. Pairing and wired 1440p60 streaming work between the real Mac and PC. The one-hour run on 2026-12-23 passed its functional checks. Milestone 4 was accepted that day with one [follow-up](#follow-up) on client memory. A [colour fault](#dark-tones-are-too-light) found in this session is fixed.

## Automated results

| Check | Result |
| --- | --- |
| `go vet ./...` for macOS and Windows, `go test -race -count=1 ./...` | Pass |
| `freeair-host` build, `freeair-client.exe` cross-build with `CGO_ENABLED=0` | Pass |
| Portable CMake build and CTest on the Mac | Pass, 2 of 2 |
| [Full session](../../cmd/host/e2e_test.go) with a fake screen and renderer | Pass, 17 of 17 runs |

The full session covers pairing, 3 s of motion at 60 fps, an update after idle, a damaged final update, a fatal renderer failure while idle, revocation and a refused reconnect. It ran over loopback in a temporary copy with the private-address check relaxed. The repository keeps the check, so the test there needs a LAN address.

An independent review found no high-severity defects. Its five findings are fixed, four of them with regression tests. The most serious let a `y` typed while waiting for a device approve that device unseen. Another fix removed a 75 ms limit from the host, which could discard a valid retry when jitter brought two requests closer together. The viewer still spaces its requests. Refresh callbacks waiting in the Objective-C bridge now have no fixed cap, which matters only if a paired viewer misbehaves.

A later check found that the host looked up `--display` by index for every session, so a changed display list could have streamed another screen. With `--display 1` or higher, the host now keeps the [screen chosen at startup](../ARCHITECTURE.md#capture). The default still follows the main display. Tests use simulated display lists; it has not been tried with two real screens.

Playback timing was checked with a simulated clock only. Go reads a Windows clock that can advance in steps of up to 15.6 ms, so the client asks Windows for 1 ms steps. On the test PC, `TestClockStep` measured a mean step of 0.88 ms. In simulation, `--vsync=true` added delay that kept growing. The option was removed on 2026-12-22 without a test on Windows, because the default never used it.

## Hardware checks

### Setup

| Part | Details |
| --- | --- |
| Mac | Mac mini with Apple M4, macOS 27, main display Dell U2717D at 2560 × 1440, connected through an HDMI switch |
| PC | AMD Ryzen 9 7900X, Nvidia RTX 5070 Ti with driver 621.47, Windows build 26300 |
| PC monitor | HP OMEN 27qs at 2560 × 1440, set to 120 Hz. It supports up to 240 Hz. HDR is off. The colour profile changed from Gaming to Standard on 2026-12-22, before the delay measurements. |
| Network | Wired. The Mac links at 1 Gbps and the PC at 2.5 Gbps. |
| Renderer build | Visual Studio 2026 (MSVC 19.52), CMake 4.3.1, Windows SDK 10.0.26100 |

The first session, on 2026-12-21, used the GPL kit `ffmpeg-n8.1-latest-win64-gpl-shared-8.1.zip`, SHA-256 `9d114e028614750db9fbf0e013683f6978d421eeb7069b39c8b24671a5fcdc17`. [Spec 004](../specs/004-windows-renderer.md) requires the LGPL one. Do not distribute FreeAir with the GPL kit.

On 2026-12-22 the renderer was rebuilt in a clean folder from commit 61215e7 with `ffmpeg-n8.1-latest-win64-lgpl-shared-8.1.zip`, SHA-256 `25d87e1437178c1c55165a4615498e9611f90f1fc91199b64d46a1d5e450fc56`. The renderer source was unchanged from the first session. Both kits decode through the same D3D11VA path, so the earlier picture and playback checks were not repeated. The remaining checks use the LGPL build.

### Results

| Check | Result |
| --- | --- |
| Mac capture tests with `FREEAIR_CAPTURE=1` | Pass. Idle refresh took 14.3–15.0 ms, average encode 13.0 ms and the IDR interval in motion was 5.004 s. |
| Windows Release build and CTest with the changed DLL | Pass, no warnings, 2 of 2 |
| Renderer self-test and looped playback | Pass. The loop showed 1,337 pictures at 60 fps with no drops and hardware decode. |
| Clean rebuild, CTest and self-test with the LGPL kit | Pass, no warnings, 2 of 2. The self-test decoded 362 pictures in hardware, with the four intended skips. |
| Windows `credstore`, `clientwin` and `client` tests | Pass |
| Pairing with `--verbose` | Pass. The fingerprints matched on both devices. |
| Reconnect from a restarted client without pairing | Pass. The host kept listening. |
| Motion at 1440p60 | Pass. See [streaming](#streaming). |
| F11, resize, maximize and restore | Pass |
| Minimize and restore, in motion and idle | Pass |
| Final update before idle at `--buffer-frames 1` | Pass |
| Motion and final update at `--buffer-frames` 0 and 2 | Pass. See [playback settings](#playback-settings). |
| 1:1 sharpness and chroma with the test pattern | Pass. See [sharpness](#sharpness). |
| Tone and colour accuracy | Dark tones were too light. Pass after two fixes on the Mac side. See [dark tones](#dark-tones-are-too-light). |
| `--forget` during streaming | Pass. The session ended 0.08 s after the command reported the removal. The limit is 1 s. |
| Reconnect after `--forget` | Pass. The host rejected the PC during the TLS handshake and no picture was shown. |
| Pairing without `--verbose` | Pass. Enter rejected on both devices and nothing was saved. `y` approved on both, and streaming then worked. |
| Restarted host and client without pairing | Pass |
| Keychain after a rebuild | Pass. macOS asked for access. Once allowed, the PC reconnected without pairing, so the Mac's key and fingerprint are unchanged. With access denied to another build, the host stopped before listening (OSStatus -128), and the normal host still started with its pairing intact. |
| Stored identities | Pass. On the PC the private key is a DPAPI blob for the current user. Only that user and SYSTEM have access to the folder and its files, including the pairing file written after `--forget` and a new pairing. On the Mac the key is one login Keychain item, unchanged since it was created, and only the owner can open the folder and pairing file. |
| Secrets in logs | Pass. None appeared in the host and client output from these checks. |
| Second Windows account | Pass. A standard account was denied listing the folder, reading the pairing file, and creating, changing, renaming and deleting files. |
| Client without administrator rights | Pass. Pairing, streaming and `--forget` ran at medium integrity. |
| Compact eight-surface pool confirmed with `FA_POOL_TRACE` | Pass. The decoder array was 2560 × 1536 with 8 surfaces. |
| Delay with the changing counter, 60 fps | Pass for the 50 ms target, measured against the Mac's own screen. At the default setting the PC was 10 ms ahead of it. The Mac display's own delay is not known. See [delay](#delay). |
| Loss recovery in motion | Pass. Six cuts of 50 and 200 ms recovered without help, within about 115 ms of the network returning. See [loss recovery](#loss-recovery). |
| Loss on the last update before idle | Pass. Six of six updates reached the viewer without further input or a new picture. See [one-hour soak](#one-hour-soak). A first attempt earlier that day was not valid: the 50 ms cuts ended before the update was sent, and the screen changed about once a second instead of staying still. |
| Reconnect after a 10 s cut | Pass. The client closed with "no recent network activity". The host ended the session about 6 s into the cut and kept listening. Rerunning the client connected without pairing. See [loss recovery](#loss-recovery). |
| One-hour soak | Functional checks pass: 63 minutes, 60 fps in motion, drops only during the deliberate 200 ms cuts, no added delay and a clean close. Accepted with a [follow-up](#follow-up): the client's memory rose by about 1.4 MiB between the first and last window. |
| Wi-Fi (optional) | Not tested. Left for later. |

### Streaming

Both sessions used the default settings: 60 fps, a 100 Mbps ceiling, one buffered frame and vsync off.

| | [motion.html](../../tools/capture-probe/motion.html) | Full-screen video and desktop use |
| --- | --- | --- |
| Length seen in the logs | Over 3 minutes | 5,878 pictures |
| Rate while the screen was changing continuously | 59–61 fps | 58–61 fps |
| Host drops | 0 | 0 |
| Client drops | 0 | 347, all while minimized |
| Bitrate | Up to 7.3 Mbps | Mostly 5–20 Mbps, peak 34 Mbps |
| Host encode average per second | 11.3–14.1 ms | 10.8–13.7 ms |

- **No recovery was needed.** IDRs came only at the normal interval, so neither run tested loss recovery.
- **The gap in the host log is not latency.** The host printed a presented frame 15–16 behind the last one sent throughout motion. The client reports every 250 ms, so that number can be up to 15 frames old. The gap did not grow.
- **Idle works.** When the desktop went still, the presented frame reached the last one sent and stayed there, once for about 30 seconds.
- **Minimize works.** In motion, 346 pictures were skipped and playback resumed at the current one without a replay. While idle, two pictures arrived during a minimize, and restoring showed the newer one without further input.
- **Client decode and present times are small** (about 0.1 and 0.05 ms). They probably measure handing work to the GPU rather than its completion, so do not add them up as latency.
- **The bitrate setting is untested near its ceiling.** The heaviest content used about a third of it.

### Playback settings

Both sessions used video, desktop work and typing on the wired network, after the colour fix.

| `--buffer-frames` | Pictures sent | Drops | Sent pictures shown when idle | Typical gap in the host log during motion |
| --- | ---: | ---: | --- | ---: |
| 0 | 6,795 | 0 | All | 15 |
| 2 | 8,586 | 0 | All | 17 |

- **Both looked smooth to the user.** Setting 0 looked almost the same as 1, and no lag was noticed at 2.
- **The gap grew by two pictures**, which matches the two buffered frames. It also includes the 250 ms reporting interval, so it is not a latency figure.
- **Bitrate peaked at 36 Mbps** and host encode averaged 11–13 ms.
- Neither run had network trouble, so they do not show how much each setting helps with jitter or loss.

### Delay

Measured on 2026-12-22 on the wired network. A phone filmed both screens showing the counter and moving bar of the [test pattern](../../tools/test-pattern/pattern.html), mirrored at 1440p60. The Mac reaches its Dell through an HDMI switch. The PC monitor ran at 120 Hz with G-SYNC Compatible on, and FreeAir ran in fullscreen with vsync off.

Positive numbers mean the PC showed the same picture before the Mac's screen, and negative numbers mean after it.

| `--buffer-frames` | Samples | Median | Middle 90% | Range |
| --- | ---: | ---: | --- | --- |
| 0 | 45 | +19 ms | +14 to +27 ms | +13 to +29 ms |
| 1 (default) | 50 | +10 ms | +6 to +13 ms | +5 to +14 ms |
| 2 | 44 | -10 ms | -13 to -6 ms | -14 to -4 ms |

- **This is not FreeAir's total delay.** It is the difference between the two screens. The Mac's path to the Dell, including the HDMI switch, has a delay of its own, which was not measured, so the total is higher by that amount. The 16 ms stretch goal at setting 0 cannot be judged from this.
- **Each setting adds delay as designed.** Setting 2 is about 20 ms behind setting 1, where one frame is 16.7 ms. Setting 0 gains less than a frame over setting 1, because setting 1 schedules from the fastest recent arrival while setting 0 shows each picture as it arrives.
- **Accuracy is about ±4 ms.** The clips are 1080p at about 150 fps, not the 240 fps selected on the phone, so the timestamp of every video frame was used. Each sample averages 12 consecutive video frames.
- **Method.** Bar positions were measured in the video and calibrated against counters read by eye. The setting 0 clip was framed differently and used another on-screen reference. Setting 1 was measured with both references, and the medians were 9 and 10 ms.

### Loss recovery

On 2026-12-22 all traffic on the stream's UDP port was dropped at the Mac, three times for 50 ms and three times for 200 ms, about 4 s apart. The test pattern was moving at 1440p60 with default settings on the wired network. macOS `dnctl` and `pfctl` made the cuts and dropped 256 outgoing packets in total. A phone filmed both screens. The first 50 ms cut came before filming started, so it appears only in the logs.

| Cut | Timed | Picture frozen | Back to live, from the last normal picture | Fresh IDR |
| --- | ---: | ---: | ---: | --- |
| 50 ms | 2 | 67–75 ms | 100–108 ms | No. QUIC resent the missing data. |
| 200 ms | 3 | 213–225 ms | 267–288 ms | Yes, two in the same second as each cut |

- **Recovery is within the 250 ms target.** The live picture was back at most about 85 ms after the network returned for the 50 ms cuts and 115 ms for the 200 ms cuts. The exact moment of return was not recorded, so these are upper limits worked out from the length of each cut and the normal playback delay.
- **After a 200 ms cut** the PC showed two or three late pictures and then jumped to the live one.
- **No delay was left behind.** Once recovered, the PC's lead over the Mac's screen was within about 3 ms of what it was before each cut. The host log showed the usual gap between sent and presented pictures, and the session never ended.
- **The client reported two drops in total**, both during 200 ms cuts.
- **Precision.** Video frames are 4 to 13 ms apart.
- **The 10 s cut was a separate run** on 2026-12-23 with a mostly still screen. The host reported "context deadline exceeded" rather than its lost-contact message. From the code, the likely cause is that it could not open a stream for a new IDR within 450 ms, just before the 6 s idle timeout.

### One-hour soak

Run on 2026-12-23 at default settings on the wired network, fullscreen on the PC. The session lasted 63 minutes and sent 193,792 pictures. A page on the Mac scrolled code-like text and, in the last two minutes of each window, typed for 10 s and stayed still for 5 s, eight times. The host and client were builds of the current code with extra logging only: timestamps, every viewer report and goroutine counts.

| Motion, 3 minutes each | From minute 5 | From minute 25 | From minute 55 |
| --- | ---: | ---: | ---: |
| Host rate, mean and lowest second | 59.94, 59 fps | 59.95, 59 fps | 59.95, 59 fps |
| Client rate, mean and lowest second | 59.93, 57 fps | 59.94, 58 fps | 59.94, 57 fps |
| Pictures sent but not yet shown, mean and highest | 1.00, 2 | 0.98, 2 | 0.97, 2 |
| Client queue depth, mean and highest | 0.01, 1 | 0.01, 1 | 0.01, 1 |
| Drops, host and client | 0, 0 | 0, 0 | 0, 0 |
| Bitrate, mean | 6.0 Mbps | 6.0 Mbps | 5.9 Mbps |
| Host encode | 11.4 ms | 11.4 ms | 11.5 ms |
| CPU, host and client, % of one core | 17.0, 4.3 | 16.9, 4.3 | 16.9, 4.5 |
| Host memory (`top`) | 41 MiB | 55–56 MiB | 55–57 MiB |
| Client private working set | 97.8 MiB | 98.4 MiB | 99.1 MiB |
| Client dedicated GPU memory | 154.0 MiB | 154.0 MiB | 154.0 MiB |
| Goroutines, host and client | 23, 18–19 | 23, 18–19 | 23–24, 18–19 |

While typing, the same comparison gave a client working set of 92.1, 93.0 and 93.6 MiB, no drops and 1–3% of a core on each side.

- **Delay did not build up.** The viewer reported its last shown picture every 250 ms. The host compared each report with the last picture it had sent, which gives the delay from sending to showing in whole pictures. The average for every full minute of motion was between 0.89 and 1.05.
- **This is not screen-to-screen delay.** That was measured [separately](#delay) and not filmed again here, which departs from the test guide. The figures above exclude capture, encoding and both displays.
- **Last update before idle.** Six single changes on a still screen were each sent during a cut that ended about 0.15 s or 0.30 s after the change was due. Between 16 and 26 outgoing packets were dropped each time. All six were shown without a new picture being sent, so QUIC repaired them. Four were confirmed within 175 ms of the network returning. The other two are known only to within one report, at most 325 and 425 ms, so the 250 ms target is not confirmed for them.
- **Cuts during motion.** Two of 50 ms and four of 200 ms. The 50 ms cuts left no trace in the viewer's reports. During the 200 ms cuts the viewer fell 13–15 pictures behind, and it was back to one behind in the next report, at most 230 ms after the network returned. The four long cuts used fresh IDRs. The host discarded five encoded pictures in total during them, and the client skipped one. There were no other drops in the run. The delay 30 s after each cut matched the 30 s before it.
- **Close.** The client exited with code 0. The host went back to listening, its goroutines returned to 8, as before the session, and its memory fell from 55 to 23 MiB. It had used 7 MiB before the first session.
- **Host memory is steady.** It rose from 42 to 55 MiB at the first 200 ms cut and stayed at 54–57 MiB for the remaining 45 minutes.
- **Client memory is unexplained.** The working set rose by about 0.7 MiB between each pair of windows, in motion and while typing. GPU memory, goroutines and, after minute 27, handles and threads did not grow. The client's own playback queues are bounded in the code. The native renderer, driver and Go heap are not ruled out. Private bytes, which do not depend on what Windows keeps in RAM, rose by the same amount. Memory briefly jumped by about 5 MiB after the longer cuts and when motion restarted, and some may have been kept, but there was no clear step after each jump. One hour is too short to tell a slow leak from settling.
- **Memory budget.** Client private and dedicated GPU memory together averaged 252–253 MiB in motion, just inside the advisory 256 MiB. Brief samples after cuts and when motion restarted reached 258 MiB.
- **The last 9 seconds of typing were disturbed**, most likely by the user returning to the Mac. They are left out of the client's typing figures.

#### Follow-up

The [test guide](../TESTING.md#latency-and-soak-test) keeps acceptance pending while a trend is unexplained. On 2026-12-23 the user accepted Milestone 4 as a deliberate exception, because every functional check passed and the rise is about 1.5 MiB per hour. The question stays open. It moves to the final test of Milestone 5, a run of several hours at 1440p with the monitor switched to another device. If memory keeps rising instead of levelling off, find the cause.

### Sharpness

The [test pattern](../../tools/test-pattern/pattern.html) was shown fullscreen at 2560 × 1440 on both machines and compared pixel by pixel.

| Area | Result on the PC |
| --- | --- |
| 1-pixel checkerboard | Exact position, no blur. White measured 254 and black 0. RMS error was at most 1.5 steps. |
| Small white-on-black and black-on-white text | Same. RMS error was at most 2.2 steps, and no pixel was more than 32 steps off. |
| Small coloured text | Readable, with softer and duller colour. Thin red or blue strokes on black lose the most. |
| Alternating 1-pixel colour columns | Colours blend, for example red and blue into purple. |

The colour loss is the expected cost of [4:2:0](../ARCHITECTURE.md), which halves colour resolution in both directions. Brightness detail is not affected.

### Dark tones are too light

Dark scenes in a video looked washed out, blocky and slightly olive on the PC, while bright areas looked right. Turning Windows HDR off did not help.

One VS Code window was compared three ways: a Mac screenshot converted to sRGB, a frame decoded from a `--dump-h265` recording with the BT.709 matrix and no transfer conversion, and a full-screen PC screenshot of FreeAir with HDR off. Values are the most common RGB in flat areas.

| Area | Mac screen | Recorded stream | FreeAir on the PC |
| --- | --- | --- | --- |
| Darkest panels | 10, 10, 10 | 19, 19, 22 | 20, 21, 20 |
| Editor background | 20, 20, 24 | 27, 27, 30 | 27, 28, 30 |
| Menu bar | 32, 32, 32 | 37, 37, 37 | 37, 39, 37 |
| Highlighted block | 55, 55, 57 | 55, 55, 58 | 55, 57, 57 |
| White | 255, 255, 255 | Not measured | 252, 254, 252 |

- **The error is in the stream before it leaves the Mac.** The recording has it already. The network, Windows renderer and Nvidia video settings are not the cause.
- **It looks like a transfer-function mismatch.** Re-encoding sRGB values with a pure 2.2 gamma predicts 18, 27, 37 and 58 for the four grey levels, close to the stream's 19, 27, 37 and 55. This is a fit, not a confirmed cause. The Milestone 2 [colour check](macos-capture-encode.md#colour-check) had already found that the conversion restores brightness only partly.
- **The PC adds a small green shift** of up to 2 steps in most of these areas.
- **The strong blue tint in photos of the PC monitor is not in the stream.** The Nvidia desktop colour settings had been changed earlier, and the monitor has its own colour temperature.
- **The blocks are unexplained.** Lighter shadows make blocks easier to see, but they could come from the source video or the encoder. Compare Mac and PC screenshots of one paused dark frame after the tone fix.

**First fix, not sufficient:** the host now captures in sRGB and tags the encoder session with the sRGB transfer function. Primaries and matrix stay BT.709. Only the Mac host changed. The same VS Code areas now measure:

| Area | Mac screen | Recorded stream | FreeAir on the PC |
| --- | --- | --- | --- |
| Darkest panels | 10, 10, 10 | 6, 6, 9 | 7, 8, 8 |
| Editor background | 20, 20, 24 | 18, 18, 20 | 18, 20, 21 |
| Menu bar | 32, 32, 32 | 30, 30, 30 | 30, 32, 30 |
| Highlighted block | 55, 55, 57 | 53, 53, 55 | 53, 54, 55 |
| White | 255, 255, 255 | 253, 253, 253 | Not measured |

- **It matches a native window.** VS Code running on the PC with the same theme, beside the stream in one screenshot, has an editor background of 20, 20, 23.
- **Tones are now up to 4 steps dark** in the recording, mostly 2. The cause is not known.
- **Encoding is not faster.** It averaged 12.4–12.7 ms in a two-second recording, so whether VideoToolbox still converts the frames is unknown.
- **The Mac values come from an earlier screenshot** of the same window and theme.
- **Paused video matches in tone.** On a dark YouTube frame, shadows were 1–3 steps darker than on the Mac and mid-tones were within about 2. Luma PSNR against the Mac screenshot was 45.3 dB.
- **The blocks are mostly in the source video.** With shadows brightened four times, both screenshots of the paused frame show them, and FreeAir adds almost none. After the second fix, the user played the same video on the PC and saw no blocks or trails.

**The fix introduced a colour error.** Saturated colours, such as Dock icons, look duller on the PC. The picture is encoded with the BT.601 matrix but tagged and decoded as BT.709. Averages over flat areas of Dock icons:

| Colour | Mac screen | FreeAir on the PC | Predicted for BT.601 in, BT.709 out |
| --- | --- | --- | --- |
| Red | 247, 40, 44 | 250, 60, 39 | 251, 60, 41 |
| Green | 57, 223, 85 | 43, 199, 80 | 45, 199, 81 |
| Blue | 4, 144, 249 | 2, 136, 251 | 2, 137, 252 |
| Orange | 246, 140, 46 | 251, 144, 39 | 251, 145, 41 |

The Mac's own sRGB recording shows the same error, and the PC screenshot taken with the earlier BT.709 capture does not. The renderer, monitor and Nvidia settings are therefore not the cause. Greys are unaffected, so the VS Code comparison could not show it.

**Cause.** A test captured ten known colours and encoded each capture with several settings. Errors are RMS steps out of 255 against the intended colours:

| Capture | Encoder input | Greys | Colours | Encode |
| --- | --- | ---: | ---: | ---: |
| BT.709 space (first version) | As captured, BT.709 stream | 6.5 | 3.3 | 13.0 ms |
| sRGB space (first fix) | As captured, sRGB stream | 1.2 | 8.6 | 12.3 ms |
| sRGB space | **Tagged sRGB and BT.601, sRGB stream** | **1.2** | **0.5** | **11.5 ms** |
| sRGB space, BGRA pixels | As captured, sRGB stream | 1.2 | 0.7 | 12.3 ms |

- **ScreenCaptureKit produced BT.601 pixels** for sRGB `x420` capture, whether the BT.709 matrix was requested or left unset. The buffers carried only a colour space and no matrix tag.
- **VideoToolbox was accurate** when the input was tagged with its real matrix. The colour space tag hides a mismatch, so it must be removed.
- **Encoding BT.601 unconverted took 9.3 ms.** That would need a BT.601 stream and a renderer change, so it is left as a later option.

**Second fix:** the host tags each captured picture as sRGB with the BT.601 matrix, and VideoToolbox converts it to the BT.709 stream. The PC side is unchanged.

**Confirmed on the PC.** The repeated Dock comparison matches the Mac screenshot:

| Colour | Mac screen | FreeAir on the PC |
| --- | --- | --- |
| Red | 247, 40, 44 | 244, 40, 42 |
| Green | 57, 223, 85 | 55, 223, 83 |
| Blue | 4, 144, 249 | 3, 144, 247 |
| Orange | 246, 140, 46 | 244, 139, 45 |

RMS error over the flat icon areas fell from 10.5 to 2.3 steps. Across the whole screen, average tones at every brightness were within 3 steps of the Mac, always on the dark side. The cause of that small offset is not known. Coloured edges are softer than on the Mac, as expected with 4:2:0 chroma.

The PC used custom Nvidia desktop colours in every colour test. These normally apply after a screenshot is taken, so they should not affect the values here.

### Switching the monitor to another device

The Mac shares its Dell with a games console through an HDMI switch. On 2026-12-23 the switch was set to the console while the Mac streamed at 60 fps.

- **The switch disconnects the Mac's display.** The macOS log shows the 2560 × 1440 Dell removed and a new display added at the same moment. In an earlier attempt that replacement was listed at 1920 × 1080. Switching back restored the Dell.
- **The session ended as designed.** The host sent 59–60 fps until the switch, reported "Failed to find any displays or windows to capture" and kept listening. The client has to be started again.
- **Reconnecting on the stand-in display failed.** Two client starts ended with "no displays found", although the macOS log shows ScreenCaptureKit offering a 1920 × 1080 display both times. The running host got no display mode for it from CoreGraphics and skipped it, most likely because its view of the displays dated from before the switch. The host now falls back to the size that ScreenCaptureKit reports. The fallback gave the right size when forced on the Dell. In a retest with the switch, the client reconnected on the PS5 input and the Mac was usable through the stream. The picture was blurry, as expected from 1080p scaled to 1440p with `--integer-scale=false`. Moving the mouse also left a ghosting trail on some moving parts. Without that option, at 1080p pixel for pixel, the picture was sharper and the ghosting seemed to subside. This points to the scaling on the PC, but the exact cause is not confirmed.
- **An earlier attempt is not valid.** The picture froze about 5 s before the switch, while `freeair-host --list-displays` was being run every 1.6 s for monitoring. Each run interrupted the streaming host's connection to macOS screen capture.
- **Open problem.** In that attempt capture stopped without an error, so the host stayed connected at 0 fps and the viewer kept a frozen picture. Do not list displays while streaming until this is fixed.

#### Can the stand-in run at 1440p?

On 2026-12-23, a read-only probe on the M4 Mac mini running macOS 27.3.1 (26C91) queried the main display in fresh processes on each input. Each sample had one online display. The measurements describe the Mac desktop, independent of the PS5 video signal.

| HDMI input | Mac display ID | Current pixels at 60 Hz | Standard modes | Expanded modes | Private modes |
|---|---:|---|---:|---:|---:|
| PS5 | 8 | 1920 × 1080 | 1 | 1 | 1 |
| Mac (Dell U2717D) | 1 | 2560 × 1440 | 31 | 56 | 68 |
| PS5 again | 9 | 1920 × 1080 | 1 | 1 | 1 |

The probe called `CGDisplayCopyAllDisplayModes` with default options and again with `kCGDisplayShowDuplicateLowResolutionModes` enabled. It also checked the private CGS mode list used by [displayplacer](https://github.com/jakehilborn/displayplacer/blob/master/src/Header.h). Both stand-ins offered only 1920 × 1080. Selecting an existing mode cannot deliver native 1440p on this setup. No mode was changed.

The viewer disconnected when switching back to the Mac. A separate long-running probe registered a CoreGraphics reconfiguration callback but logged neither transition during the test. The cause is unknown. The table relies on fresh processes. The probe did not measure capture rate or test a custom virtual display.

#### Changing the stand-in's initial size

On the same build, read-only inspection of SkyLight with `dyld_info` showed that `CAWSManager::select_display_set` reads two integer preferences when the set of enabled online displays is empty. It passes the resulting dimensions to a single mode for `CAVirtualDisplay::make_display`. The vendor and model (`0x756e6b6e`, `0x76697274`) match both stand-ins above. The similarly named `virtualDisplayWidth` and `virtualDisplayHeight` fields belong to the AirPlay path.

| WindowServer preference | Default | Allowed range | Trial |
|---|---:|---:|---:|
| `DefaultVFBWide` | 1920 | 1024–4096 | 2560 |
| `DefaultVFBHigh` | 1080 | 768–2160 | 1440 |

`WSIntegerPreferenceForKey` checks session user preferences before server preferences. These keys are undocumented and may change across OS builds. The experiment used the current user's host-specific `com.apple.windowserver.displays` domain. Both keys were absent before the test. Preserve any existing values before repeating it.

```sh
defaults -currentHost write com.apple.windowserver.displays DefaultVFBWide -int 2560
defaults -currentHost write com.apple.windowserver.displays DefaultVFBHigh -int 1440
```

**Live switch result on 2026-12-23.** Both integers read back correctly before and after switching. Fresh CoreGraphics processes reported one online display at each step, all at 60 Hz.

| Step | Display ID | Physical pixels |
|---|---:|---:|
| Existing stand-in after writing preferences | 9 | 1920 × 1080 |
| Switch to the Mac (Dell) | 1 | 2560 × 1440 |
| Switch back to PS5 (new stand-in) | 10 | 1920 × 1080 |

**Restart result on 2026-12-23.** The Mac restarted with the Dell connected. WindowServer started at 18:35:45 PST (PID 436, previously 433). Both keys survived in the user's ByHost file and read back correctly before and after switching. With the PC off and no stream, CoreGraphics reported the Dell (ID 2) at 2560 × 1440 at 60 Hz. After switching to the PS5, two fresh processes three seconds apart saw the stand-in (ID 4, same vendor and model as above) at 1920 × 1080 at 60 Hz in both logical and physical dimensions.

The user-level override was ineffective even after a restart. A stale pre-restart WindowServer process cannot explain this result. Reading the keys back does not establish that WindowServer loaded them into its session preferences. No system-wide override was tested. Even if the size changes, FreeAir still needs to handle loss of its capture source.

After the restart test we removed only the two trial keys and verified that both were absent again.

```sh
defaults -currentHost delete com.apple.windowserver.displays DefaultVFBWide
defaults -currentHost delete com.apple.windowserver.displays DefaultVFBHigh
```

#### System-wide stand-in trial

On build 26C91, SkyLight's `CGSGetPerUserPerMachineKeys` lists only `DisplaySets`, `account` and `last_mode`. This explains why writing the two sizing keys in the user's ByHost domain may have had no effect. The server preference loader requests the whole domain.

On 2026-12-23 we backed up `/Library/Preferences/com.apple.windowserver.displays.plist` and used administrator authorization to set `DefaultVFBWide` to 2560 and `DefaultVFBHigh` to 1440 in that domain. Both keys were originally absent. The file passed validation and all other preference values matched the initial backup. The file group changed from `admin` to `wheel` with owner `root` and mode 0644 unchanged.

**Passed on 2026-12-23 after restart.** WindowServer started at 18:54:33 PST (PID 440). Both system-wide keys survived and the file group returned to `admin` with mode 0644. The Dell (ID 2, vendor/model `10ac/40eb`) reported 2560 × 1440 at 60 Hz. Switching to the PS5 replaced it with the built-in stand-in (ID 4, `756e6b6e/76697274`). Two fresh CoreGraphics processes three seconds apart reported 2560 × 1440 in both logical and physical dimensions at 60 Hz. Both preference values remained set.

Switching back to the Mac restored the Dell (ID 2, `10ac/40eb`) at 2560 × 1440 logical and physical pixels, 60 Hz. The user confirmed that VS Code was maximized before the switch and remained maximized on return.

**Live stream on 2026-12-23.** Switching from the Dell (ID 2) to the PS5 replaced the capture source with stand-in ID 5. Both reported 2560 × 1440 at 60 Hz. The Windows stream disconnected. The same host process kept listening on UDP 5000. After manually reconnecting with `--fullscreen`, the user confirmed a 2560 × 1440 picture filling the Windows screen without black borders.

With the HDMI switch still on the PS5, the user saw no ghosting during mouse movement or scrolling and reported that YouTube playback looked good. The stand-in showed a different wallpaper from the Dell. These were visual observations.

On the return switch, CoreGraphics reported the Dell (ID 2) at 2560 × 1440 logical and physical pixels at 60 Hz. The original host process (PID 3941) still held UDP port 5000. The user confirmed that the Windows client disconnected again.

On this Mac and OS build the built-in stand-in provides native 1440p without a FreeAir-managed display. Keeping the same resolution did not preserve the session across the display ID change. Delivered frame rate, the size and position of non-maximized windows and memory use remain unverified. The keys are undocumented and affect all users. The successful trial included a restart. Whether it is required is unknown.

The trial settings remain enabled. To restore the original absence of these keys, use administrator privileges to remove just the two entries, preserve subsequent display changes and verify the stand-in after restart.

```sh
sudo defaults delete /Library/Preferences/com.apple.windowserver.displays DefaultVFBWide
sudo defaults delete /Library/Preferences/com.apple.windowserver.displays DefaultVFBHigh
```

#### Stop code and lock detection

On 2026-12-23 the [display-switch probe](../../tools/capture-probe/display-switch.m) captured the main display with the host's settings through four switches. This was work step 1 of [spec 007](../specs/007-display-switch.md). Times start at the stop callback and leave out the HDMI switch itself, the network and the client.

| Switch | Screen | Stop code | New main display listed | First picture |
| --- | --- | ---: | ---: | ---: |
| Mac to PS5 | Unlocked | -3815 | 44 ms | 85 ms |
| PS5 to Mac | Unlocked | -3815 | 105 ms | 155 ms |
| Mac to PS5 | Locked | -3815 | 36 ms | 77 ms |
| PS5 to Mac | Locked | -3815 | 97 ms | 146 ms |

- **One code for every switch.** It is `SCStreamErrorNoCaptureSource` in `SCStreamErrorDomain`. The first ScreenCaptureKit lookup after each stop no longer listed the lost display.
- **CoreGraphics cannot confirm the loss.** In the same process, `CGDisplayIsOnline` still reported the lost display as online every time.
- **A locked screen can be detected.** `CGSSessionScreenIsLocked` was absent while unlocked and 1 while locked. `IOConsoleLocked` was 0 and 1. Both changed within the same 100 ms sample and were right at every stop. Neither key is documented.
- **Display sleep did not disturb either check.** The Mac's display turned off for 19 seconds while it was locked on the PS5 input. Capture did not stop and both keys still reported the lock. The power log shows no system sleep.

#### Display-switch recovery

First run of [spec 007](../specs/007-display-switch.md) on the real HDMI switch, on 2026-12-23, with the Mac streaming to the PC at 1440p60 and the 1440p stand-in enabled. The client was the unchanged Milestone 4 build. Times run from the loss until the replacement IDR was ready on the Mac.

| Switch | Screen | Result |
| --- | --- | --- |
| Mac to PS5 | Unlocked | Resumed after 164 ms |
| PS5 to Mac | Unlocked | Resumed after 258 ms |
| Mac to PS5 | Unlocked | Resumed after 165 ms |
| PS5 to Mac, about 6 s later | Unlocked | Resumed after 254 ms |
| Mac to PS5 | Locked | Session ended, and the host kept listening |

- **One session covered all four recoveries.** The client presented pictures after each one and stayed near 60 fps in motion. Neither side dropped a picture in 3,691 sent.
- **On the PC** the user saw a brief hitch of about a second or less at each recovery, with no black flash, wrong colours or change in the window's size or position. This was judged by eye. The target is 2 seconds.
- **The [end-to-end test](../TESTING.md#milestone-5-display-switching-cmdhost--internalcapture) passed** the same evening, including a simulated change to 1080p and back.
- **Still open:** client memory, the long session, two switches in immediate succession, starting on the other input, the 1080p stand-in and window positions.

### Setup problems

- **Leftover AirPlay folder.** The old receiver also used `%AppData%\FreeAir`, with ordinary inherited permissions. The new client refuses such a folder and never repairs it, so pairing stopped with "unsafe storage directory". Deleting the old folder fixed it. No administrator access is needed. The message should say what to do.
- **No Go on the PC.** The client and its tests were [built on the Mac](../DEVELOPMENT.md#testing-on-a-pc-without-go).
