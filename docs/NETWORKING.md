# Networking

## Planned MVP

The macOS host listens on one UDP port (50000 in the [CLI example](specs/freeair_spec.md)). Windows initiates a QUIC connection to the supplied host address. Video datagrams and reliable control traffic share that connection using ALPN `freeair-v1`. No TCP listener, Bonjour registration or router forwarding is needed. See [security](SECURITY.md) before choosing bind and trust defaults.
