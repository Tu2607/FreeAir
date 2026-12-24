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

## What remains to verify

An immediate readback confirms the saved values at that moment. It cannot establish which size the next stand-in will use or whether the change will persist. Follow the [restart sequence](../ARCHITECTURE.md#stand-in-resolution) before switching HDMI. The earlier 1440p trial succeeded after a restart. Whether restarting preserves a reset and whether it is necessary in both directions remain open for the [joint 007 and 008 checks](../TESTING.md#stand-in-resolution-checks).
