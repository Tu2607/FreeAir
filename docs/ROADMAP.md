# Roadmap

## Screen mirroring MVP

Follow [the milestone checklist](TESTING.md#milestone-checklist) in order. Each milestone needs an [approved implementation specification](specs/README.md) and must pass its checks before the next begins.

**Milestones 1–3 complete.** The [QUIC transport results](research/quic-transport-results.md) cover the [baseline loss cases](research/quic-recovery-baseline.md) on macOS, Linux and Windows. The Mac host follows [spec 003](specs/003-macos-capture-encode.md) and passed its [hardware verification](research/macos-capture-encode.md#host-verification) on macOS 27 with an Apple M4: 60 fps capture at 1440p, HEVC Main10 recordings at native size, 1080p and 720p, idle refresh within 15 ms and about 10% of one core. Milestone 3 closed on 2026-12-21 with [Windows verification notes](research/windows-renderer.md#milestone-3-closeout). [Native Windows playback](research/windows-renderer.md) passed at all three resolutions. The [one-reference trial](research/windows-renderer.md#005-windows-pre-promotion-results) averaged 205.30 MiB over 30 minutes of 1440p playback with zero drops. Rapid resolution changes peaked at 373.85 MiB sampled.

**Milestone 4 accepted on 2026-12-23.** Pairing, credential storage, the streaming host and the Windows client follow [spec 006](specs/006-lan-streaming.md) and pass the automated checks on the Mac. Pairing and wired 1440p60 streaming then worked between a real Mac and PC on 2026-12-21, with no pictures dropped except while minimized. [Tone and colour errors](research/lan-streaming.md#dark-tones-are-too-light) found on the PC are fixed. Security, latency and recovery checks passed. The [one-hour run](research/lan-streaming.md#one-hour-soak) passed its functional checks. A small rise in client memory was [followed up](research/lan-streaming.md#follow-up) in Milestone 5, where it levelled off. Wi-Fi was not tested. See the [results](research/lan-streaming.md#hardware-checks).

**Milestone 5 complete on 2026-12-24.** The stream keeps running at 1440p when the Mac's monitor is switched to another device. [Display-switch recovery](specs/007-display-switch.md) and the optional [stand-in resolution](specs/008-stand-in-resolution.md) are implemented. The session survived every HDMI switch made while the Mac was unlocked, including two within about a second, and the PC lost at most about half a second of picture per switch. See [display switching](research/display-switching.md) and [stand-in resolution](research/stand-in-resolution.md). The [three-hour run](research/display-switching.md#three-hour-run) kept one session through seven switches at 60 fps in motion, dropped no pictures and showed client memory level over its second half.

**Milestone 6 complete on 2026-12-25.** A small [desktop app](specs/009-desktop-apps.md) on each machine replaces the terminal for everyday use. Twenty connects in a row worked without memory growth, the hidden Mac app kept 60 fps, and settings, port changes and the stand-in choice work from the windows. See the [results](research/desktop-apps.md), including three points that were [not checked](research/desktop-apps.md#not-checked).

| Milestone | Verification target |
| --- | --- |
| 1. Protocol and QUIC | Race-tested enrollment, mutual TLS and loopback negotiation, GOP framing, QUIC repair and fresh IDR recovery. |
| 2. macOS host | Native-resolution hardware HEVC Main10 capture without B-frames, verified from a local recording. |
| 3. Windows renderer | Play the host recording at 1:1 with hardware decoding in the DLL smoke test. |
| 4. LAN streaming | Verify automatic decoder pool selection on Windows, pixel mapping and recovery. Target 60 fps during motion and recovery within 250 ms. Target under 50 ms at default settings and verify [one-hour stability](TESTING.md#latency-and-soak-test). |
| 5. Display switching | Keep one session at 1440p through HDMI switches, with the picture back within 2 seconds and client memory level over about three hours. |
| 6. Desktop apps | Pair, stream and change settings on both machines without a terminal, with 20 connects in a row and 60 fps while the Mac app is hidden. |

## Milestone 7 — Native HEVC 4:4:4

**Scope agreed on 2026-12-30.** Native HEVC Main44410 will be the sole supported format. Keep 4:2:0 working during migration as the production path and comparison baseline. Retire it only after live 4:4:4 passes end-to-end validation. There will be no permanent 4:2:0 fallback or format selector. Each planned step needs an [approved specification](specs/README.md) before implementation.

| Planned step | Verification target |
| --- | --- |
| 010. FFmpeg migration | Reproduce a pinned LGPL shared build of FFmpeg 9.1 with the [Range Extensions patch](https://code.ffmpeg.org/FFmpeg/FFmpeg/pulls/20334). Verify existing 4:2:0 playback and packaging before retiring 8.1. Freeze the validated build until an applicable security fix requires an update. |
| 011. Windows renderer | Decode actual Main44410 streams through D3D11VA, verify compact surface allocation and present Y410 directly through a pixel shader to RGB10. |
| 012. macOS capture | Verify ScreenCaptureKit xf44 capture and hardware VideoToolbox Main44410 encoding during motion and idle refresh. |
| 013. Stream compatibility | Verify Main44410 support at both endpoints, validate colour metadata and report incompatible hardware or peers clearly. |
| 014. End-to-end integration | Verify live streaming through the desktop apps on the M4 and RTX 5070 Ti, including sustained playback and recovery. |

Verify colour fidelity and single-pixel chroma detail without subsampling or CPU pixel readback. Preserve hardware encoding and decoding, existing security controls, reference-only decoding, presentation candidates, idle redraw, recovery, display switching and resolution changes.

Target native 2560 × 1440 at 60 fps during motion and under 50 ms glass-to-glass latency at default settings. Profile sustained memory use against 256 MiB per application and report the cost of full-resolution chroma. Treat memory as a profiling target.

**Open decisions** include how to check hardware capabilities, signal and validate colour metadata, handle older peers and sequence the removal of 4:2:0 after validation.
