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
