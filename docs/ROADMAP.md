# Roadmap

## Screen mirroring MVP

Follow [the milestone checklist](TESTING.md#milestone-checklist) in order. Each milestone needs an [approved implementation specification](specs/README.md) and must pass its checks before the next begins. No MVP milestone has been verified. Milestone 1 has a [measured QUIC recovery baseline](research/quic-recovery-baseline.md). Use the results to resolve the [Milestone 1 design questions](ARCHITECTURE.md#before-milestone-1) and review the transport specification before implementation.

| Milestone | Verification target |
| --- | --- |
| 1. Protocol and QUIC | Race-tested enrollment, mutual TLS and loopback negotiation, GOP framing, QUIC repair and fresh IDR recovery. |
| 2. macOS host | Native-resolution hardware HEVC Main10 capture without B-frames, verified from a local recording. |
| 3. Windows renderer | Play the host recording at 1:1 with hardware decoding in the DLL smoke test. |
| 4. LAN streaming | Verify 60 fps during motion, pixel mapping and recovery within 250 ms. Target under 50 ms at default settings and verify [one-hour stability](TESTING.md#latency-and-soak-test). |
