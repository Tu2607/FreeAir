# Architectural decisions

Record consequential choices here with their context, alternatives, rationale and effects on security, convenience and performance. Link each record to its specification and supporting evidence.

## Use a dedicated Mac host and Windows client

The [AirPlay 2 experiment](../research/008-pairing-and-mfi.md) reached discovery but could not satisfy pair-setup authentication. The [MVP](../specs/freeair_spec.md) replaces native menu selection with two applications and an explicit host address. This adds setup on the Mac and gives FreeAir control over capture, encoding and recovery.

QUIC datagrams favor timely video over retransmission. Lost frames may interrupt playback until a keyframe arrives. A reliable control stream carries recovery requests on the same port. The Mac now exposes the desktop to connecting clients, so [peer verification and viewer authorization](../SECURITY.md) need explicit decisions.
