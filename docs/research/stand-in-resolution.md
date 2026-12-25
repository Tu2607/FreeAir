# Stand-in resolution

When no monitor is connected, macOS creates a stand-in display, by default at 1920 × 1080. This is the research and verification behind [spec 008](../specs/008-stand-in-resolution.md), all from 2026-12-23 on the M4 Mac mini running macOS 27.3.1 (26C91). Times are PST.

**Two undocumented system-wide settings make the stand-in 2560 × 1440.** They affect every user and may stop working after a macOS update. The [command](../ARCHITECTURE.md#stand-in-resolution) that manages them passed all its hardware checks.

| Finding | Evidence |
| --- | --- |
| The stand-in offers no 1440p mode to select | [Available modes](#available-modes) |
| Setting the size for one user has no effect | [User-level setting](#user-level-setting) |
| Setting it system-wide works after a restart | [System-wide setting](#system-wide-setting) |
| `reset` without a restart does not last | [Reset without restarting](#reset-without-restarting) |
| The app can ask for the password safely | [Asking for the password in the app](#asking-for-the-password-in-the-app) |
| `reset` with a restart gives 1080p again | [Reset and restart](#reset-followed-by-restart-and-live-hdmi-switching) |
| `1440p` with a restart gives 1440p again | [Restore and restart](#restoring-1440p-and-switching-after-restart) |
| `status` needs no Screen Recording access | [Permission check](#status-without-screen-recording-permission) |

## Available modes

A read-only probe queried the main display in a fresh process on each input. Each sample had one online display.

| HDMI input | Mac display ID | Current pixels at 60 Hz | Standard modes | Expanded modes | Private modes |
|---|---:|---|---:|---:|---:|
| PS5 | 8 | 1920 × 1080 | 1 | 1 | 1 |
| Mac (Dell U2717D) | 1 | 2560 × 1440 | 31 | 56 | 68 |
| PS5 again | 9 | 1920 × 1080 | 1 | 1 | 1 |

The probe called `CGDisplayCopyAllDisplayModes` with and without `kCGDisplayShowDuplicateLowResolutionModes`, and checked the private CGS mode list used by [displayplacer](https://github.com/jakehilborn/displayplacer/blob/master/src/Header.h). Selecting an existing mode cannot give 1440p. No mode was changed.

A separate long-running probe registered a CoreGraphics reconfiguration callback but logged neither switch. The cause is unknown, so the results here come from fresh processes.

## Where the size comes from

Read-only inspection of SkyLight with `dyld_info` showed that `CAWSManager::select_display_set` reads two integer preferences when no enabled display is online. It passes them as the only mode to `CAVirtualDisplay::make_display`. The vendor and model (`756e6b6e/76697274`) match the stand-ins above.

| WindowServer preference | Default | Allowed range | Trial |
|---|---:|---:|---:|
| `DefaultVFBWide` | 1920 | 1024–4096 | 2560 |
| `DefaultVFBHigh` | 1080 | 768–2160 | 1440 |

The similarly named `virtualDisplayWidth` and `virtualDisplayHeight` belong to AirPlay.

## User-level setting

Both keys were written to the current user's `com.apple.windowserver.displays` ByHost domain. They read back correctly and survived a restart, but the stand-in stayed at 1920 × 1080 both before and after it. On this build SkyLight's `CGSGetPerUserPerMachineKeys` lists only `DisplaySets`, `account` and `last_mode`, which may explain why. The two keys were then removed.

## System-wide setting

Both keys were originally absent. After a backup, administrator rights were used to set 2560 and 1440 in `/Library/Preferences/com.apple.windowserver.displays.plist`. All other values matched the backup.

**It worked after a restart.** Both keys survived. Switching to the PS5 replaced the Dell (`10ac/40eb`) with the stand-in, and two fresh processes three seconds apart reported 2560 × 1440 at 60 Hz in logical and physical pixels. Switching back restored the Dell at 1440p. A maximized VS Code window stayed maximized.

**It looked right on the PC.** The Milestone 4 host still ended the session at each switch. After reconnecting on the PS5 input, the 1440p picture filled the screen without black borders. The user saw no ghosting while moving the mouse or scrolling, and video looked good. The stand-in showed a different wallpaper from the Dell.

Keeping the same size did not keep the session, because the display ID changes. [Display-switch recovery](display-switching.md) solves that.

## Reset without restarting

**Switching HDMI without restarting did not restore the default size.** The stand-in stayed at 2560 × 1440 both times, although the saved values were absent. Both keys reappeared several seconds after the Dell returned. No one ran the `1440p` command during these tests. They used the 008 host from `09cc358` with the system-wide setting active.

| Trial | Stand-in first observed | Dell first observed on return | Saved values |
| --- | --- | --- | --- |
| Reset at 21:24:34.907, then switch | 21:24:41.961 | 21:24:59.212 | Both absent until 21:25:05.300, then 2560 and 1440 about 6.1 s after return |
| Reset at 21:26:50.236, leave the Dell connected | Never | Dell stayed active | Both absent for all 362 samples over 90.25 s |
| Switch after the control, without another reset | 21:30:00.739 | 21:30:37.489 | Both absent until 21:30:45.280, then 2560 and 1440 about 7.8 s after return |

The first rewrite came about 30 seconds after the reset and the second about 235 seconds after it. This fits a delayed write after the monitor returns better than a fixed timer. We did not identify the writer or confirm that WindowServer caches the values.

**Method.** A fresh `freeair-host --stand-in-resolution status` ran every 250 ms, with the preferences file read before and after each run. The longest gap between samples was 434 ms. Reset and rewrite times are file modification times. The [digest of all other preferences](../TESTING.md#stand-in-resolution-checks) stayed the same across all three trials.

## Reset followed by restart and live HDMI switching

**Passed on 2026-12-23 with the integrated 007 and 008 host at `30c84ff`.** We verified both keys were absent at 21:57:27 PST and restarted at 21:58:38 with the Dell connected. Both keys were still absent after startup. The digest of other preferences matched before reset, immediately after reset and after startup.

The same Windows client stayed connected throughout the wired session. The viewer confirmed both resolution changes. Times below are the first observations from `status`. Recovery times come from the host log and exclude Windows presentation latency.

| Time (PST) | Main display | Resolution at 60 Hz | Host recovery |
| --- | --- | --- | --- |
| 22:04:25 | Dell U2717D (ID 3) | 2560 × 1440 | Initial stream |
| 22:04:33 | Stand-in (ID 4) | 1920 × 1080 | 139 ms |
| 22:05:24 | Dell U2717D (ID 3) | 2560 × 1440 | 221 ms |

Repeated `status` checks during streaming caused no observed interruption. Host and client reported zero drops through frame 830. Both keys remained absent 15 seconds after the Dell returned. The digest of other preferences differed between the post-boot and post-switch checks. We did not identify which values changed or why.

The [restart sequence](../ARCHITECTURE.md#stand-in-resolution) preserved the reset on this Mac. These results support the cached configuration hypothesis without identifying the writer or proving that a restart is the only way to apply changes.

## Restoring 1440p and switching after restart

**Passed on 2026-12-23.** With the Dell active, `freeair-host --stand-in-resolution 1440p` saved both integer values. The digest of unrelated preferences matched immediately before and after the command. We restarted at 22:08:40 PST with the Dell connected. Both values survived. The digest returned to the earlier boot baseline and stayed there through the HDMI test.

The host built from `91101d5` streamed to one Windows client over wired Ethernet. The viewer confirmed 1440p on the PS5 input and again after switching back. Both displays reported 2560 × 1440 at 60 Hz.

| Time (PST) | Main display | Host recovery |
| --- | --- | --- |
| 22:11:05 | Dell U2717D (ID 3) | Initial stream |
| 22:11:21 | Stand-in (ID 4) | 122 ms |
| 22:12:01 | Dell U2717D (ID 3) | 142 ms |

The same session continued through both switches and repeated `status` checks. At 22:12:16 the saved pair was still present. The host reported zero drops through frame 1217 and the client reported zero drops through presented frame 1216. Host recovery times exclude Windows presentation latency. The display refresh rate does not establish sustained playback FPS.

## Status without Screen Recording permission

**Passed on 2026-12-23 at 22:21 PST** with the host built from `91101d5`, on the PS5 input while the same build streamed to the PC. We started a terminal session that gave up the privacy permissions of the app that launched it. macOS confirmed before and after the command that the session had no Screen Recording access. No permission was revoked and no separate terminal app was used.

- `status` reported the saved 1440p pair, the active stand-in and 2560 × 1440 at 60 Hz, then exited with code 0. No status process was left running.
- The macOS privacy log shows no Screen Recording request and no prompt. Its only entries for the command are silent input-monitoring checks (`ListenEvent`) from connecting to the window server.
- A second run in a sandbox gave the same output. The sandbox kills the process if it tries to use the network, Keychain, FreeAir's pairing folder, `sudo`, `defaults` or the ScreenCaptureKit service. Control commands that touched the network and the pairing folder were killed.
- The stream continued with zero drops.

## Asking for the password in the app

**Tried on 2026-12-24** with a throwaway file instead of the real setting, for [spec 009](../specs/009-desktop-apps.md#stand-in-display). A separate `/usr/bin/osascript` process ran one fixed command through `do shell script … with administrator privileges`.

| Question | Result |
| --- | --- |
| What runs as root? | `/bin/sh -c` with the fixed command, started by macOS's own `authtrampoline` |
| Does root receive the caller's environment? | Yes. A marker variable arrived, so FreeAir starts `osascript` with an empty environment. |
| Does macOS reuse the password? | No. A second request right after the first asked again, although the same `authtrampoline` process handled both. |
| Is anything left running? | Nothing of FreeAir. `authtrampoline`, a root service of macOS that starts on demand, was still there an hour later. |
| Are the values saved as integers? | Yes, judging by the file size, which is 66 bytes for integers and 70 for text |

The new file could be read only by root, because `defaults` creates files that way in an ordinary folder. The real file already exists and every user can read it.

`authtrampoline` closed both connections within a second and then did nothing. Its launchd settings let macOS keep it until memory runs short. The trial script searched for it under an older name and wrongly reported that nothing was left.

Cancelling was tried later, in the app. It showed "The password prompt was cancelled. Nothing was changed." and the saved values stayed the same. FreeAir recognizes a cancel by the error number -128, which a test checks against the real `osascript` without asking for rights.
