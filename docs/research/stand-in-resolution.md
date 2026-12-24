# Stand-in resolution after reset

**On 2026-12-23, switching HDMI without restarting the Mac failed to restore the default resolution.** Both times, the stand-in stayed at 2560 × 1440 at 60 Hz even though the saved override was absent. Both keys reappeared several seconds after the Dell returned. No one ran the `1440p` command during these tests.

## Observations

The Mac ran macOS 27.3.1 (26C91) with the [system-wide 1440p override](lan-streaming.md#system-wide-stand-in-trial) active. We ran the [008](../specs/008-stand-in-resolution.md) host from `09cc358` with the Dell U2717D connected. Switching the monitor to the PS5 left macOS using its stand-in. Times below are PST.

| Trial | Stand-in first observed | Dell first observed on return | Saved values |
| --- | --- | --- | --- |
| Reset at 21:24:34.907, then switch | 21:24:41.961 | 21:24:59.212 | Both absent until 21:25:05.300, then 2560 and 1440 about 6.1 s after return |
| Reset at 21:26:50.236, leave the Dell connected | Never | Dell stayed active | Both absent for all 362 samples over 90.25 s |
| Switch after the control, without another reset | 21:30:00.739 | 21:30:37.489 | Both absent until 21:30:45.280, then 2560 and 1440 about 7.8 s after return |

The first rewrite occurred about 30 seconds after reset and the second about 235 seconds after reset. The timing fits a delayed write following the monitor's return better than a fixed 30-second timer after reset. We did not identify the writer or confirm whether WindowServer cached the values.

## Measurement

We launched a fresh `freeair-host --stand-in-resolution status` process every 250 ms and read the system display preferences file before and after each invocation. Display times mark the start of the first sample reporting that display. The longest gap between samples was 434 ms. Reset and rewrite times come from file modification timestamps. The [digest of all other preferences](../TESTING.md#stand-in-resolution-checks) stayed the same across all three trials. A final `defaults read` confirmed both 1440p values.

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

The same session continued through both switches and repeated `status` checks. At 22:12:16 the saved pair was still present. The host reported zero drops through frame 1217 and the client reported zero drops through presented frame 1216. Host recovery times exclude Windows presentation latency. The display refresh rate does not establish sustained playback FPS. The [remaining hardware checks](../TESTING.md#stand-in-resolution-checks) include the long 007 session and testing status without Screen Recording permission.
