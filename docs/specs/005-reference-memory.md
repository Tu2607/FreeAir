# 005 — Reference memory experiment

Approved pre-Milestone 4 experiment. Test whether a smaller reference set can reduce [Windows memory](../ARCHITECTURE.md#memory-budget) without compromising [renderer behavior](../ARCHITECTURE.md#windows-renderer).

1. Build a separate Mac recorder with FA_ONE_REFERENCE. Require hardware acceptance of ReferenceBufferCount = 1 and verify the resulting HEVC headers. Compare identical desktop inputs against default encoding for pixel changes, latency, throughput and bitrate.
2. Build instrumented baseline and eight-surface Windows smoke variants. Use the latter only on verified one-reference test recordings. Keep the existing ABI, D3D11VA device, three candidate slots, redraw reference, validation and hardware-only failure path. Reject allocation and decode failures. Record actual P010 dimensions and array size.
3. Compare [Milestone 3 tests](../TESTING.md), steady playback and recovery peaks on the same Windows hardware. Require 60 fps, no new drops, preserved flush, resize, minimize, restore and redraw behavior and measured combined savings before considering promotion. The memory goal is advisory.

No new network exposure, dependencies or automatic fallback. Keep recordings private. Separate opt-in builds preserve normal operation at the cost of explicit test setup. A smaller pool risks starvation on larger reference sets. Do not ship this override as a general decoder.

## Approved amendment — promote the measured configuration

This amendment supersedes the opt-in build restriction above. The [paired comparison](../research/windows-renderer.md#005-windows-desktop-comparison) saved 180.32 MiB of dedicated memory. The [hardware validation](../research/windows-renderer.md#005-windows-pre-promotion-results) showed 107,940 presentations without drops and passed all 61 pressure and recovery steps. The 373.85 MiB sampled stress peak remains documented. Same-process settling was not measured.

Promote the [encoder](../ARCHITECTURE.md#encoding) and [renderer](../ARCHITECTURE.md#gpu-pipeline) together. Require one reference on Mac. Use a bounded sequence parameter set (SPS) check before selecting eight surfaces. Keep FFmpeg's normal hardware pool when the initial requirements are larger or uncertain. Block incompatible parameter changes on a compact pool until reconfiguration. Preserve the ABI, all display slots, idle redraw, error handling and hardware-only operation. Remove the unconditional experimental switch. No new dependency, listener, user setting or protocol change.

Verify pool selection for one-reference, larger, reordered, truncated and changing headers. Run portable tests, Mac checks and a Windows cross-build. Distinguish the measured Windows experiment from native verification of automatic selection.
