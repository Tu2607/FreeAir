# Architecture

FreeAir targets Windows x86_64 with Go. Step 001 implements a discovery-only CLI. The CLI selects one eligible adapter with Windows Network List Manager and IP Helper, then starts a close-only TCP listener. Portable code constructs one AirPlay record and supervises registration, profile checks and shutdown. Windows DNS-SD handles publication. The [001F discovery baseline](TESTING.md#frozen-discovery-baseline--001f) reached the native Mac Screen Mirroring menu. Windows native test results remain unverified.

## Proposed data flow

1. Advertise the receiver on the selected local network through Bonjour.
2. Handle connection setup and authorize the sender before presenting media.
3. Receive the negotiated stream and pass bounded units of media to the decoder.
4. Display decoded frames in a Windows window. Add synchronized audio in a later step.
5. Release session resources on disconnect and return to discovery.

These responsibilities can live in one process. Keep Windows-specific playback separate from protocol logic so protocol tests can run on macOS.

Media Foundation, Direct3D 11 and WASAPI are candidates for decoding, rendering and audio. Validate interoperability, latency and build requirements before committing to them. Record decisions in the [decision log](decisions/README.md).
