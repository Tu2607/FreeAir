# Security requirements

A device on the same network can send malformed traffic or attempt an unwanted connection. A network connection alone grants no permission to view or present a desktop.

## Mutual authentication

Enforce [device trust](ARCHITECTURE.md#device-trust) on every streaming connection, including reconnects. Reject missing, invalid, expired, unapproved or revoked credentials before processing application messages. Disable early data. Never accept an unknown key automatically or grant access based on a LAN address.

Only local approval may change trusted keys. Preserve existing trust on interrupted updates. Fail closed when key material or trust records cannot be loaded. Never export private keys during provisioning.

## First-use risk

Enrollment is the only mode that may inspect an unknown peer certificate. Require explicit local opt-in on each end, a bounded approval window and a fresh authenticated connection before any streaming. A device name or IP address is only a hint. Never downgrade to enrollment after a failed reconnect.

[Trust On First Use](https://www.rfc-editor.org/rfc/rfc7435.html) cannot rule out an active intermediary on first contact. Approving the wrong public key can preserve that mistake across reconnects. Pair only on a network you trust. For stronger assurance, compare both full fingerprints directly on the two screens. The desktop apps always show them, and the commands do with `--verbose`. Reject any mismatch. If the wrong device was approved, forget it and repeat enrollment.

## Shared requirements

- Default to private networks. Require the host to authorize the viewer before streaming and the client to verify the host before presenting video.
- Run FreeAir without administrator privileges. Only the optional [stand-in setting](ARCHITECTURE.md#stand-in-resolution) uses an elevated system command after local confirmation. In the Mac app, macOS asks for the password for every change. Obtain consent before changing firewall rules. Never request router port forwarding.
- Stream only the display that the host selected. When it is disconnected, continue only on the [new main display](ARCHITECTURE.md#display-changes), and never if the Mac is locked or its lock state is unknown.
- Validate protocol state, lengths and boundaries before allocating or decoding. Bound concurrent work, queues, timeouts and memory use.
- Use established cryptographic libraries. Keep credentials, session keys and captured media out of logs and fixtures.
- Release resources on rejection, timeout, disconnect and shutdown.
- Review dependencies and test parsers with malformed inputs and fuzzing. Review security findings before accepting each step.
- Keep telemetry off and avoid external services by default.

See [Networking](NETWORKING.md) for exposure rules and [Testing](TESTING.md) for verification.
