# Roadmap

Project guidance is in place. The following implementation sequence is proposed. Each step needs a separate [approved specification](specs/README.md).

| Step | Observable result |
| --- | --- |
| 001 | **Observed on the test LAN.** The Mac lists FreeAir in Screen Mirroring. [001F is the frozen discovery baseline](TESTING.md#frozen-discovery-baseline--001f). |
| 002 | An authorized Mac establishes a session and unauthorized attempts are rejected. |
| 003 | The receiver delivers valid video data to a decoder. |
| 004 | The Windows window displays the live Mac desktop. |
| 005 | Audio plays in sync with video. |
| 006 | The receiver recovers from interruptions and accepts a new session without restarting. |
