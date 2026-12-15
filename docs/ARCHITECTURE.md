# Architecture

The [MVP specification](specs/freeair_spec.md) describes the planned packages, wire format and native interfaces.

1. On macOS, ScreenCaptureKit supplies display buffers to VideoToolbox through an Objective-C bridge. Only compressed video crosses into Go.
2. The Windows client connects to the Mac over [QUIC](NETWORKING.md). One reliable stream carries configuration and keyframe requests. Unreliable datagrams carry video fragments.
3. The client reassembles frames in bounded storage. On loss it discards incomplete video and requests a fresh keyframe to resume decoding.
4. The Go client owns the DPI-aware Win32 window. A C++17 DLL uses FFmpeg with D3D11VA to decode and present on the GPU without CPU readback.

See the [decision log](decisions/README.md) for the trade-offs and [security requirements](SECURITY.md) for open trust decisions.

## Legacy AirPlay prototype

FreeAir targets Windows x86_64 with Go. Step 001 implements a discovery-only CLI. The CLI selects one eligible adapter with Windows Network List Manager and IP Helper, then starts a TCP listener. Step 002 Stage 1 adds `internal/session`, which logs requests on that listener without pairing. Portable code constructs one AirPlay record and supervises registration, profile checks and shutdown. Windows DNS-SD handles publication. The [001F discovery baseline](TESTING.md#frozen-discovery-baseline--001f) reached the native Mac Screen Mirroring menu. Windows native test results remain unverified.
