# Networking

## Recovery baseline

The [test harness](specs/001-quic-recovery-baseline.md) binds the host, client and impairment relay to ephemeral UDP ports on IPv4 loopback only. It needs no LAN access or firewall changes. All identities are temporary.

## Transport core

| Owner | Direction | Purpose |
| --- | --- | --- |
| macOS host | Inbound UDP on one selected private LAN address, port 50000 by default in the app and in the examples | QUIC for [enrollment and authenticated streaming](ARCHITECTURE.md#device-trust) |
| Windows client | Outbound UDP to the supplied Mac address and port | Initiate QUIC and receive replies on the same socket |

There is no separate pairing listener, TCP listener, discovery broadcast or router forwarding. Keep the receiver local to the trusted network. Obtain consent before changing firewall rules. Report bind failure and stop without broadening exposure. The host requires an explicit assigned private IP address and nonzero port. A failed bind never falls back to a wildcard. The client uses an ephemeral outbound UDP socket for the private endpoint. Loopback and ephemeral host ports are reserved for internal tests. The opt-in [end-to-end test](TESTING.md#milestone-4-end-to-end-go-client--lan-streaming-cmdclient--internalclientwin) briefly listens on the private address and port given in `FREEAIR_E2E`. Both sides request 8 MiB kernel send and receive buffers and expose the effective sizes. Kernel limits may reduce these values.

The [desktop apps](ARCHITECTURE.md#desktop-apps) use the same endpoints. They accept ports 1024 to 65535 and neither connect nor listen when they open. The Mac app listens only between Start and Stop, or while it pairs.

See [QUIC settings](ARCHITECTURE.md#quic-session), [command examples](ARCHITECTURE.md#command-line-interface) and [first-use risk](SECURITY.md#first-use-risk).
