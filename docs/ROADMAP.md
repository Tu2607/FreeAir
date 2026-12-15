# Roadmap

## Screen mirroring MVP

Follow [section 10 of the MVP specification](specs/freeair_spec.md) in order. Each milestone needs an [approved implementation specification](specs/README.md) and must pass its checks before the next begins. No MVP milestone has been verified.

| Milestone | Verification target |
| --- | --- |
| 1. Protocol and QUIC | Race-tested loopback negotiation, fragmentation, reassembly and keyframe recovery after loss. |
| 2. macOS host | Native-resolution hardware HEVC Main10 capture without B-frames, verified from a local recording. |
| 3. Windows renderer | Play the host recording at 1:1 with hardware decoding in the DLL smoke test. |
| 4. LAN streaming | Verify 60+ fps, pixel mapping and recovery within 250 ms. Measure latency against the sub-16 ms wired LAN target. |
