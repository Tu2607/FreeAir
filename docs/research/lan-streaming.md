# LAN streaming validation

Status of [spec 006](../specs/006-lan-streaming.md). Automated checks and the first hardware session ran on 2026-12-21. Pairing and wired 1440p60 streaming work between the real Mac and PC. Milestone 4 stays open for the [remaining checks](#hardware-checks). A [colour fault](#dark-tones-are-too-light) found in this session is fixed.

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

Playback timing was checked with a simulated clock only. Go reads a Windows clock that can advance in steps of up to 15.6 ms, so the client asks Windows for 1 ms steps. On the test PC, `TestClockStep` measured a mean step of 0.88 ms. The simulated `--vsync=true` result is an [open question](../ARCHITECTURE.md#open).

## Hardware checks

### Setup

| Part | Details |
| --- | --- |
| Mac | Mac mini with Apple M4, macOS 27, main display Dell U2717D at 2560 × 1440 |
| PC | AMD Ryzen 9 7900X, Nvidia RTX 5070 Ti with driver 621.47, Windows build 26300 |
| PC monitor | HP OMEN 27q or 27qs (exact model unconfirmed) at 2560 × 1440, set to 120 Hz. It supports up to 240 Hz. |
| Network | Wired. The Mac links at 1 Gbps and the PC at 2.5 Gbps. |
| Renderer build | Visual Studio 2026 (MSVC 19.52), CMake 4.3.1, Windows SDK 10.0.26100 |

The renderer used `ffmpeg-n8.1-latest-win64-gpl-shared-8.1.zip`, SHA-256 `9d114e028614750db9fbf0e013683f6978d421eeb7069b39c8b24671a5fcdc17`. This is the GPL kit. [Spec 004](../specs/004-windows-renderer.md) requires the LGPL one, so switch kits, rebuild and rerun the renderer self-test before closing the milestone. Do not distribute FreeAir with the GPL kit.

Still to record: the exact PC monitor model.

### Results

| Check | Result |
| --- | --- |
| Mac capture tests with `FREEAIR_CAPTURE=1` | Pass. Idle refresh took 14.3–15.0 ms, average encode 13.0 ms and the IDR interval in motion was 5.004 s. |
| Windows Release build and CTest with the changed DLL | Pass, no warnings, 2 of 2 |
| Renderer self-test and looped playback | Pass. The loop showed 1,337 pictures at 60 fps with no drops and hardware decode. |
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
| `--forget` during streaming, refused reconnect, rejected prompt | Pending |
| Restarted host, second Windows account, Keychain after a rebuild | Pending |
| Compact eight-surface pool confirmed with `FA_POOL_TRACE` | Pending |
| Glass-to-glass latency | Pending |
| Loss recovery, settling and reconnect after timeout | Pending |
| One-hour soak | Pending |
| Wi-Fi (optional) | Pending |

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

### Setup problems

- **Leftover AirPlay folder.** The old receiver also used `%AppData%\FreeAir`, with ordinary inherited permissions. The new client refuses such a folder and never repairs it, so pairing stopped with "unsafe storage directory". Deleting the old folder fixed it. No administrator access is needed. The message should say what to do.
- **No Go on the PC.** The client and its tests were [built on the Mac](../DEVELOPMENT.md#testing-on-a-pc-without-go).
