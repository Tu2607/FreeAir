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

## Keep VideoToolbox's colour conversion

ScreenCaptureKit tags its BT.709 buffers with a `CGColorSpace`, while the encoder session sets BT.709 primaries, transfer function and matrix. VideoToolbox converts every frame between the two, which costs about 2.8 ms of the ~12 ms encode time at 1440p. Removing the attachment skips the conversion, but the encoded picture then comes out brighter than the screen. The host keeps the conversion for correct colour. A capture colour space and stream tags that agree might remove the cost later. See the [colour check](../research/macos-capture-encode.md#colour-check).

## Separate decode from presentation

Skipping a frame on screen can still require decoding it for the next update. The [renderer](../ARCHITECTURE.md#windows-renderer) therefore exposes separate operations. One compressed copy lets the caller immediately reuse transport buffers while decoded pixels remain on the GPU. The [Windows comparison](../research/windows-renderer.md#005-windows-desktop-comparison) measured a 180.32 MiB reduction in dedicated memory with a smaller decoder pool while preserving those references.
