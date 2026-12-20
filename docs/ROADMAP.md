# Roadmap

## Screen mirroring MVP

Follow [the milestone checklist](TESTING.md#milestone-checklist) in order. Each milestone needs an [approved implementation specification](specs/README.md) and must pass its checks before the next begins.

**Milestones 1 and 2 verified.** The [QUIC transport results](research/quic-transport-results.md) cover the [baseline loss cases](research/quic-recovery-baseline.md) on macOS, Linux and Windows. The Mac host follows [spec 003](specs/003-macos-capture-encode.md) and passed its [hardware verification](research/macos-capture-encode.md#host-verification) on macOS 27 with an Apple M4: 60 fps capture at 1440p, HEVC Main10 recordings at native size, 1080p and 720p, idle refresh within 15 ms and about 10% of one core. Milestone 3 is in progress. [Native Windows playback](research/windows-renderer.md) passed at all three resolutions. The [one-reference trial](research/windows-renderer.md#005-windows-pre-promotion-results) averaged 205.30 MiB over 30 minutes of 1440p playback with zero drops. Rapid resolution changes peaked at 373.85 MiB sampled.

| Milestone | Verification target |
| --- | --- |
| 1. Protocol and QUIC | Race-tested enrollment, mutual TLS and loopback negotiation, GOP framing, QUIC repair and fresh IDR recovery. |
| 2. macOS host | Native-resolution hardware HEVC Main10 capture without B-frames, verified from a local recording. |
| 3. Windows renderer | Play the host recording at 1:1 with hardware decoding in the DLL smoke test. |
| 4. LAN streaming | Verify 60 fps during motion, pixel mapping and recovery within 250 ms. Target under 50 ms at default settings and verify [one-hour stability](TESTING.md#latency-and-soak-test). |
