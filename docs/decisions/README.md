# Architectural decisions

The [architecture](../ARCHITECTURE.md) defines the current design. This log records the reasoning behind it.

## Use a dedicated Mac host and Windows client

The [AirPlay 2 experiment](../research/README.md) reached discovery but could not satisfy pair-setup authentication. The [MVP](../ARCHITECTURE.md) replaces native menu selection with two applications and an explicit host address. This adds setup on the Mac and gives FreeAir control over capture, encoding and recovery.

## One reliable QUIC stream per GOP

QUIC can repair missing bytes even when the desktop goes idle. Within a GOP, ordered delivery matches the decoder’s need for earlier references. A fresh IDR can bypass a stalled GOP on a new stream. This avoids application-level datagram reassembly and the stream churn of opening a stream per picture. The trade-off is waiting for repair within a GOP. All streams still compete for bandwidth and connection credit.

See the [recovery analysis](../research/recovery-timing.md) and [transport design](../ARCHITECTURE.md#recovery-and-stream-switching). Timing and resource limits require measurement.

## Authenticate devices with mutual TLS

Explicit [first-use enrollment](../ARCHITECTURE.md#device-trust) keeps private keys local and lets TLS handle proof of possession. It removes the need to copy secrets or maintain a PIN exchange. Approving a device without comparing fingerprints accepts the [first-use risk](../SECURITY.md#first-use-risk). Full handshakes simplify revocation at the cost of extra work on reconnect.

## Bound playback latency for desktop work

The [playback policy](../ARCHITECTURE.md#playback-timing) trades a small delay for smoother scrolling. Releasing frames by time keeps a single keystroke visible even if no later frame arrives. Limiting queued work prevents a temporary hitch from adding permanent delay. Verify this in the [soak test](../TESTING.md#latency-and-soak-test).

## Refresh by re-encoding the latest capture

ScreenCaptureKit delivers nothing while the desktop is idle, so a flag applied to the next capture cannot produce a requested IDR. The host instead holds the latest complete capture buffer and re-encodes it as a forced IDR. This costs one capture surface, about 11 MiB at 1440p 10-bit, and keeps idle refreshes within the recovery budget. The [probe](../research/macos-capture-encode.md) measured about 12 ms per refresh with no capture stalls.

## Use low-latency rate control

VideoToolbox's low-latency mode halved the measured encode time at 1440p compared with standard real-time mode. In exchange, the host cannot confirm hardware use or peak data-rate limits from the session. Requiring the hardware encoder at session creation keeps the [hardware-only rule](../PROJECT.md#outside-the-mvp), and the bounded queues limit bursts. See the [macOS host design](../ARCHITECTURE.md#macos-host).

## Capture and encode in sRGB

The host first captured in BT.709 and kept VideoToolbox's colour conversion, because removing it made the picture [brighter than the screen](../research/macos-capture-encode.md#colour-check). The first Windows session showed that dark tones were still [too light](../research/lan-streaming.md#dark-tones-are-too-light). The host now captures in sRGB and declares the sRGB transfer function, with BT.709 primaries and matrix. The Windows renderer shows the decoded RGB without a transfer conversion, so it needed no change. ScreenCaptureKit produces BT.601 pixels without a matrix tag, so the host tags them and lets VideoToolbox convert them to BT.709. Skipping that conversion would save about 2 ms, but needs a BT.601 stream and a renderer change. The result was [confirmed on the PC](../research/lan-streaming.md#dark-tones-are-too-light).

## Separate decode from presentation

Skipping a frame on screen can still require decoding it for the next update. The [renderer](../ARCHITECTURE.md#windows-renderer) therefore exposes separate operations. One compressed copy lets the caller immediately reuse transport buffers while decoded pixels remain on the GPU. The [Windows comparison](../research/windows-renderer.md#005-windows-desktop-comparison) measured a 180.32 MiB reduction in dedicated memory with a smaller decoder pool while preserving those references.

## Schedule playback from the smallest recent arrival offset

The client estimates the host's clock from the smallest arrival offset over the last 2 seconds or 120 pictures. Anchoring to the first picture instead would turn a slow first decode into permanent delay. A rolling minimum also follows clock drift without a separate correction. The cost is up to about 2 seconds to adopt a lasting increase in network delay. See [playback timing](../ARCHITECTURE.md#playback-timing).

## Continue on the new main display after a display change

The Mac's monitor is shared through an HDMI switch, so losing it is normal use and should not end the session. The host continues only when ScreenCaptureKit reports a missing capture source and a fresh list confirms it. The [lock keys](../research/display-switching.md#stop-code-and-lock-detection) are undocumented, so the host reads two and treats a missing session or an unexpected value as locked. This cannot cover every change in macOS, because one key may be derived from the other. Repeat the locked switch after each macOS update. Continuing across a lock would need its own security decision. See [display changes](../ARCHITECTURE.md#display-changes).

## Reconnect by rerunning the client

A lost session ends with an explanation, and the user starts the client again. Every connection already needs a full handshake, and automatic retry would add states to test around revocation and renderer failure. The host keeps listening, so only the PC needs attention. After a lost close, the host can report busy for about 8 seconds.

## Keep the Mac identity in the login Keychain

An unsigned Go binary cannot use the Data Protection Keychain, which needs a signing entitlement. The login Keychain protects the key without one. The trade-off is that macOS can ask for access again after a rebuild. See [device trust](../ARCHITECTURE.md#device-trust).
