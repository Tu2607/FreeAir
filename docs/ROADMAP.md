# Roadmap

## Screen mirroring MVP

Follow [section 10 of the MVP specification](specs/freeair_spec.md) in order. Each milestone needs an [approved implementation specification](specs/README.md) and must pass its checks before the next begins. No MVP milestone has been verified.

| Milestone | Verification target |
| --- | --- |
| 1. Protocol and QUIC | Race-tested loopback negotiation, fragmentation, reassembly and keyframe recovery after loss. |
| 2. macOS host | Native-resolution hardware HEVC Main10 capture without B-frames, verified from a local recording. |
| 3. Windows renderer | Play the host recording at 1:1 with hardware decoding in the DLL smoke test. |
| 4. LAN streaming | Verify 60+ fps, pixel mapping and recovery within 250 ms. Measure latency against the sub-16 ms wired LAN target. |

## Retired AirPlay roadmap

Work stopped at step 002. Later rows record the former plan.

| Step | Observable result |
| --- | --- |
| 001 | **Observed on the test LAN.** The Mac lists FreeAir in Screen Mirroring. [001F is the frozen discovery baseline](TESTING.md#frozen-discovery-baseline--001f). |
| 002 | An authorized Mac establishes a session and unauthorized attempts are rejected. **Blocked:** with the 001F record macOS requires MFi pairing, which an uncertified receiver cannot provide. A legacy-style profile is the remaining route and implies FairPlay ([research 008](research/008-pairing-and-mfi.md)). |
| 003 | The receiver delivers valid video data to a decoder. |
| 004 | The Windows window displays the live Mac desktop. |
| 005 | Audio plays in sync with video. |
| 006 | The receiver recovers from interruptions and accepts a new session without restarting. |
