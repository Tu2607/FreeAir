# Display switching

Hardware results for [spec 007](../specs/007-display-switch.md), collected on 2026-12-23 and 2026-12-24. The Mac shares its Dell monitor with a PS5 through an HDMI switch and streams to the PC over the wired network. The [test setup](lan-streaming.md#setup) is the same as in Milestone 4.

**All checks passed.** The stream survives every switch while the Mac is unlocked, and the client's memory levels off over [three hours](#three-hour-run).

| Check | Result |
| --- | --- |
| Same session after a switch | Pass in every run |
| Picture back within 2 seconds | Pass. The PC lost 0.2–0.5 s of picture per switch in the [short run](#short-switch-run) and had new pictures within 1.2 s every time in the [long one](#three-hour-run). |
| Two quick switches in a row | Pass, with the second loss 0.6 s after the first recovery |
| Starting on the PS5 input | Pass, at 2560 × 1440 |
| 1440p stand-in | Pass. The stream stays at 1440p, at 60 fps in motion with no sign of growing delay. |
| 1080p stand-in | Pass. [Both size changes](stand-in-resolution.md#reset-followed-by-restart-and-live-hdmi-switching) worked in one session. |
| Mac locked during a switch | Pass. The session ends and the host keeps listening. |
| Mac windows that are not maximized | Position and size unchanged, unless they were resized on the other display. See [window layouts](#window-layouts). |
| Client memory around a switch | Returns to normal within about 7 s |
| Client memory over three hours | Pass. Level from the second measurement to the third. |

## Before the change

With the Milestone 4 host, setting the switch to the PS5 ended the session.

- **The switch disconnects the Mac's display.** macOS removes the 2560 × 1440 Dell and adds a stand-in at the same moment, by default at 1920 × 1080. Switching back restores the Dell.
- **The session ended cleanly.** The host sent 59–60 fps until the switch, reported "Failed to find any displays or windows to capture" and kept listening. The client had to be started again.
- **Reconnecting on the stand-in failed at first** with "no displays found". The running host got no display mode for it from CoreGraphics, most likely because its view of the displays dated from before the switch. The host now falls back to the size that ScreenCaptureKit reports, and the retest worked.
- **1080p looked blurry when scaled.** With `--integer-scale=false` the 1080p picture was soft and moving the mouse left a trail on some parts. Pixel for pixel it was sharper and the trail seemed to subside. This points to scaling on the PC, but the cause is not confirmed. A [1440p stand-in](stand-in-resolution.md) avoids it.

**Open problem: listing displays can freeze a stream.** In one attempt `freeair-host --list-displays` ran every 1.6 s for monitoring. Each run interrupted the streaming host's connection to macOS screen capture. Capture then stopped without an error, so the host stayed connected at 0 fps and the viewer kept a frozen picture. Do not list displays while streaming. `--stand-in-resolution status` is safe.

## Stop code and lock detection

The [display-switch probe](../../tools/capture-probe/display-switch.m) captured the main display with the host's settings through four switches. This was work step 1 of the spec. Times start at the stop callback and leave out the HDMI switch itself, the network and the client.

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

## First recovery run

First run on the real HDMI switch, with the Mac streaming to the PC at 1440p60 and the 1440p stand-in enabled. The client was recorded as the unchanged Milestone 4 build. Times run from the loss until the replacement IDR was ready on the Mac.

| Switch | Screen | Result |
| --- | --- | --- |
| Mac to PS5 | Unlocked | Resumed after 164 ms |
| PS5 to Mac | Unlocked | Resumed after 258 ms |
| Mac to PS5 | Unlocked | Resumed after 165 ms |
| PS5 to Mac, about 6 s later | Unlocked | Resumed after 254 ms |
| Mac to PS5 | Locked | Session ended, and the host kept listening |

- **One session covered all four recoveries.** The client presented pictures after each one and stayed near 60 fps in motion. Neither side dropped a picture in 3,691 sent.
- **On the PC** the user saw a brief hitch of about a second or less at each recovery, with no black flash, wrong colours or change in the window's size or position. This was judged by eye. The target is 2 seconds.
- **The [end-to-end test](../TESTING.md#milestone-5-display-switching-internalhosting--internalcapture) passed** the same evening, including a simulated change to 1080p and back.
- **At other sizes.** [Separate round trips](stand-in-resolution.md#reset-followed-by-restart-and-live-hdmi-switching) from 1440p to 1080p and back, and at 1440p throughout, also kept one session. The host recovered in 122–221 ms.

## Short switch run

Run from 22:40 to 22:51 PST with the Mac scrolling code-like text at 1440p. A sampler on the PC read the client's memory and frame counts. A second recorder on the Mac put times on the host log. One session covered one switch each way and then two switches as fast as the user could make them.

| Switch | Host recovery | Picture time lost on the PC |
| --- | ---: | ---: |
| PS5 to Mac | 204 ms | 0.47 s |
| Mac to PS5 | 159 ms | 0.20 s |
| PS5 to Mac to PS5, second loss 0.6 s after the first recovery | 172 and 162 ms | 0.68 s in total |

The time lost comes from the client's own once-a-second frame counts, compared with its normal rate. It does not include the HDMI switch or the PC's monitor. All four are well within the 2 second target.

**Memory rises briefly at each switch and then comes back.** Both sets of counters were read 4.00 times a second, with no gap above 251 ms. Values are medians in motion, in MiB.

| | Before | On the Mac input | Back on the PS5 | After the double switch |
| --- | ---: | ---: | ---: | ---: |
| Private bytes | 189.8 | 186.8 | 188.3 | 188.9 |
| Private working set | 70.2 | 68.1 | 68.3 | 73.4 |
| Working set | 111.6 | 109.5 | 109.8 | 114.9 |
| Dedicated GPU memory | 151.4 | 151.4 | 151.4 | 151.4 |
| Shared GPU memory | 12.8 | 12.5 | 12.5 | 12.5 |
| Handles, threads | 700, 32 | 712, 33 | 714, 33 | 726, 34 |

- **Peaks.** Private bytes reached 216–217 MiB at the single switches and 231 MiB at the double switch, and were back to normal after 6.3–7.0 s. Dedicated GPU memory reached 164–168 MiB for about half a second. One sample, at the switch back to the PS5, read 259 MiB. Shorter peaks can fall between samples.
- **Nothing clearly stays allocated in motion.** While idle, private bytes were 2.6 MiB higher after the run than before it, and the private working set 6 MiB higher. One short run cannot tell whether that is a leak. The [long run](#three-hour-run) found that it levels off.
- **Handles and threads do not grow with switches.** They rose between switches, about a dozen handles with each new thread. The [one-hour run](lan-streaming.md#one-hour-soak) had no switches and went through the same steps, from 700 and 32 to 730 and 34, where it stayed.
- **Drops.** None on either side during the run. About nine minutes earlier the client had skipped 21 pictures in one burst of about a second while the user worked in another window that did not cover the picture. It then showed the current picture. In the code this happens when Windows reports the window as not visible, but the log does not confirm that and the trigger is unknown.
- **Rate.** Motion averaged 59.05 fps on both inputs, against 59.95 in the one-hour run. The Mac recorder listed the windows once a second, which may have cost the stream one picture each time. The [long run](#three-hour-run) listed them once a minute and averaged 59.98, which fits.
- **Windows on the Mac.** A Finder and a Terminal window that were not maximized kept their exact position and size through all four switches.
- **Starting on the PS5 input.** The client was then closed and started again with the PS5 selected. It connected to the stand-in at 2560 × 1440.
- **Client build.** The running client has SHA-256 `0606d8222a0ef2b36bb6c03d0bb4c06bad3478d7b924b34c92c814a4a7c10b16`. It matches no build kept on the Mac, so its exact source is not known. The client was not checked in the earlier runs that day. It ran with `--fullscreen` and otherwise default settings, the FFmpeg 8.1 libraries avcodec 62.28.104 and avutil 60.26.104, and `win_renderer.dll` with SHA-256 `b4131b9e22318a13c8969753be8401b1a5f67326e699b0b4f8dd5c301f2cee64`. The host was built from `91101d5`, SHA-256 `509a8109bbe2de20943533abe729c28e8e64827a9142d73233ac56a973044602`.

## Three-hour run

Run on 2026-12-24 from 13:13 to 16:17 PST. One session lasted 3 hours 4 minutes, sent 52,564 pictures and closed cleanly. The monitor was on the PS5 except for the first three minutes and three visits to the Mac. The Mac and PC were in normal use between three identical measurements of five minutes each, which began 5, 90 and 170 minutes after the page started its clock. Each one scrolled code-like text, typed and then stayed still. The PC was sampled every 5 s with no gap above 5,001 ms. Something moved briefly in the first two still periods, so the idle values come from the quiet time just after.

**Client memory levels off.** Values are medians in MiB.

| Client on the PC | From minute 5 | From minute 90 | From minute 170 |
| --- | ---: | ---: | ---: |
| Private bytes, scrolling | 184.3 | 187.5 | 187.7 |
| Private bytes, typing | 179.3 | 182.0 | 182.3 |
| Private bytes, idle | 179.1 | 181.9 | 181.9 |
| Private working set, scrolling | 97.8 | 100.1 | 100.4 |
| Dedicated GPU memory | 154.0 | 154.0 | 154.0 |
| Handles, threads | 683, 31 | 706, 33 | 706, 33 |

- **The rise is early and in small steps.** Private bytes grew by about 1 MiB around the 13:46 switch and again after the second measurement. In between they held at 180–181 MiB for 55 minutes. They stayed near 182 MiB for the rest of the run and ended at 181.5. What the client keeps in those steps is not known.
- **Switches leave nothing large behind.** The highest sample at each switch was 192–217 MiB, and memory was back to normal within about 12 s. Samples 5 s apart can miss the true peak.
- **Memory budget.** Private working set and dedicated GPU memory together reached 254 MiB while scrolling, just inside the advisory 256 MiB.
- **Limits of this evidence.** It is one run, mostly with little motion. Growth of a few tenths of a MiB per hour would not show.

**Every switch kept the session.** Times run from the loss of the display. The host logs the client's progress once a second, so the last column is an upper limit.

| Switch | Host recovery | New picture confirmed on the PC within |
| --- | ---: | ---: |
| 13:16 Mac to PS5 | 158 ms | 1.1 s |
| 13:41 PS5 to Mac | 264 ms | 0.4 s |
| 13:46 Mac to PS5 | 158 ms | 0.9 s |
| 14:21 PS5 to Mac | 236 ms | 0.7 s |
| 14:26 Mac to PS5 | 181 ms | 0.5 s |
| 15:25 PS5 to Mac | 292 ms | 1.1 s |
| 15:31 Mac to PS5 | 154 ms | 0.8 s |

- **Motion.** Each measurement averaged 59.98 fps, with no second below 59. Neither side dropped a picture in the whole run, and the client never had more than one waiting. Another window covered the stream for part of the time, while the Mac's screen was almost still.
- **Encoding** took 11.3, 11.2 and 11.1 ms on average.
- **Delay.** The log's once-a-second comparison put the client 1.4, 2.0 and 3.0 pictures behind. This is most likely the age of the client's last report, which is sent every 250 ms on a separate clock. In the [one-hour run](lan-streaming.md#one-hour-soak) the same comparison moved between 16 and 1 while the delay at each report stayed at about 1 picture for 55 minutes. The playback code is unchanged since then. This run did not log each report, so it cannot confirm that by itself.
- **Host memory** was 43.2, 45.7 and 45.1 MiB while scrolling.
- **Builds.** The client had the code of `fc29800`, SHA-256 `f20bc757c99098824872729362acc8e6667933d96b166a3fbaeaadeac33bc22b`. The host, renderer and FFmpeg libraries were those of the [short run](#short-switch-run).

### Window layouts

A VS Code window filled the screen on the Dell and was made smaller while the Mac was on the stand-in. It filled the screen again when the Dell returned, and went back to exactly the smaller size and position on the next switch to the PS5. The same happened on the next two round trips. Windows that were not resized did not move.

macOS appears to keep one window layout for each display. FreeAir does not move or resize Mac windows.
