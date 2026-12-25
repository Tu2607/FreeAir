# Desktop apps

Results for [spec 009](../specs/009-desktop-apps.md), collected on 2026-12-24 and 2026-12-25 on the [same machines](lan-streaming.md#setup) as Milestone 4. The apps were built from the code of `594ff5c`. Times are PST.

## Results

| Check | Result |
| --- | --- |
| Mac capture tests with `FREEAIR_CAPTURE=1` | Pass. Idle refresh took 13.4–13.9 ms, average encode 12.3 ms and the IDR interval in motion was 5.004 s. |
| Windows tests, with the code before and after this step | Pass |
| Renderer with the C++ runtime built in, and its CTest | Pass, 2 of 2 |
| Pair again, stream, stop and reconnect with only the apps | Pass. The new pairing replaced the one made with the commands. |
| 20 connects in a row | Pass. See [repeated sessions](#repeated-sessions). |
| Mac app hidden for 10 minutes | Pass. See [hidden Mac app](#hidden-mac-app). |
| HDMI switch to the PS5 and back during a session | Pass. The PC lost about 0.3 and 0.55 s of picture. |
| Bitrate choices | Pass. See [bitrate](#bitrate). |
| Buffer and fullscreen choices | Pass. Settings 0 and 2 streamed at 60 fps in a window. The app remembered the last choices after a restart. |
| Changing the port on both machines | Pass, without pairing again. With the old port the PC said to check the address and port. |
| Closing the Mac app during a session | Pass. It asked first. The PC's window returned and said that the Mac had ended the session. |
| Stand-in setting in both directions | Pass. macOS asked for the password for both changes, 14 seconds apart. The setting ended at 1440p. |
| Cancelling the password prompt | Pass. Nothing changed. |
| Final zip from `tools/package-windows.sh`, unzipped in a new folder on the PC | Pass. It connected without pairing again. |
| After closing the Mac app | No FreeAir process and no open port were left. A [helper of macOS](stand-in-resolution.md#asking-for-the-password-in-the-app) stays idle after a password prompt. |

A script on the PC recorded the window title, memory, handles and threads once a second. The Mac app's CPU and memory were sampled about every 5 seconds.

## Repeated sessions

The script pressed Enter and Esc in one run of the PC app, one session about every 2.2 s. All 20 showed a picture and returned to the launcher.

- **PC memory did not grow.** Private bytes after each session varied between 127 and 157 MiB. They averaged 143 MiB over the first five and 141 MiB over the last five, and were back at 77 MiB within 25 s.
- **Mac memory** was 28–29 MiB after each sampled session.

## Hidden Mac app

[motion.html](../../tools/capture-probe/motion.html) ran on the Mac for 11 minutes while the app was hidden with Cmd-H. The Mac's display was kept awake.

- The PC showed 59.94 fps on average. The lowest second was 56 fps, near the start. No picture was dropped.
- The Mac app used about 10% of one core and 64–65 MiB throughout.

## Bitrate

A page of moving noise filled the Mac's screen, because motion.html needs only about 3 Mbps.

| Choice | Average received | Range per second | Average rate |
| --- | ---: | ---: | ---: |
| 100 Mbps | 95.5 Mbps | 59–102 | 59.9 fps |
| 50 Mbps | 48.8 Mbps | 40–59 | 59.8 fps |
| 25 Mbps | 25.1 Mbps | 22–29 | 59.8 fps |

This is also the first test near the [100 Mbps ceiling](lan-streaming.md#streaming). No picture was dropped. How ordinary content looks at 25 and 50 Mbps was not compared.

## Not checked

The user accepted these three on 2026-12-25.

- **A PC without Visual Studio.** The test PC has it installed. The import tables of every file in the zip name only each other and parts of Windows 10 and 11.
- **A standard Mac account.** The Mac's user is an administrator. The app ran as that user, and only the stand-in setting asked for a password. Someone who cannot give an administrator password keeps the default stand-in size.
- **Delay.** It was not filmed again. The apps use the streaming code and default settings of the commands, whose [delay](lan-streaming.md#delay) was measured in Milestone 4.
