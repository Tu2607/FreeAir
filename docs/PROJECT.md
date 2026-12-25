# Project overview

FreeAir will mirror one macOS display to one Windows x64 PC for coding and everyday desktop work. Both devices run local software on a trusted LAN. The [AirPlay prototype](../README.md#airplay-archive) is archived.

## MVP scope

- Preserve native pixel dimensions up to 2560 × 1440. Downscale to 1080p or 720p only when the user asks. Prioritize crisp text, responsive typing and smooth scrolling at 60 fps during motion.
- Deliver the final change even when the desktop goes idle. Recover from temporary network hitches without accumulating delay over long sessions.
- Use hardware encoding and decoding. Keep raw pixels on the GPU and avoid forced scaling on Windows.
- Provide a small desktop app on each machine for everyday use, and a CLI for testing and diagnosis. Enroll one receiver and reconnect without repeated approval while the trusted identities remain valid.

See the [architecture](ARCHITECTURE.md) for the current design, the [roadmap](ROADMAP.md) for sequencing and the [test plan](TESTING.md#latency-and-soak-test) for performance targets.

## Outside the MVP

- 4K capture or playback.
- Any TCP sockets, authentication servers, Sunshine/Moonlight RTSP pairing, NAT traversal, ICE/STUN/TURN, or WebRTC.
- Web UI, Electron/browser frontend, system tray GUIs, or multi-client broadcasting.
- Mouse/keyboard input forwarding or audio streaming (documented in [Future work](#future-work) as v2 extensions only).
- Software x264/x265 fallback encoders (fail fast with a clear error if hardware acceleration is unavailable unless `--allow-sw` is explicitly passed for debugging).

## Future work

These are exploratory options for later releases.
- **Input Forwarding:** Capture `WM_INPUT` (Windows Raw Input) mouse deltas and virtual key codes on the client, send binary input packets over a second QUIC stream (or tagged datagrams), and inject on macOS via `CGEventPost(kCGHIDEventTap, event)` (requires macOS Accessibility permission).
- **Audio Streaming:** Register a second `SCStreamOutputTypeAudio` handler on macOS, encode 48 kHz stereo PCM with Opus (`2.5 ms` or `5 ms` frames), transmit as tagged QUIC datagrams, and play back on Windows via WASAPI shared-mode low-latency audio (`IAudioClient3`).
- **HEVC 4:4:4 Fallback Strategy:** If a specific Apple Silicon host lacks hardware `Main444` encoding in VideoToolbox, explore either dual-stream YUV444 or high-bitrate 10-bit 4:2:0 (`150+ Mbps`) tuned with minimal QP.
