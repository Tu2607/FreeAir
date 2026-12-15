# Networking

## Recovery baseline

The [test harness](specs/001-quic-recovery-baseline.md) binds the host, client and impairment relay to ephemeral UDP ports on IPv4 loopback only. It needs no LAN access or firewall changes. All identities are temporary.

## Planned exposure

| Owner | Direction | Purpose |
| --- | --- | --- |
| macOS host | Inbound UDP on one selected private LAN address, port 50000 in the examples | QUIC for [enrollment and authenticated streaming](ARCHITECTURE.md#device-trust) |
| Windows client | Outbound UDP to the supplied Mac address and port | Initiate QUIC and receive replies on the same socket |

There is no separate pairing listener, TCP listener, discovery broadcast or router forwarding. Keep the receiver local to the trusted network. Obtain consent before changing firewall rules. Report bind failure and stop without broadening exposure. The exact interface selection policy remains [open](ARCHITECTURE.md#before-milestone-1).

See [QUIC settings](ARCHITECTURE.md#quic-session), [command examples](ARCHITECTURE.md#command-line-interface) and [first-use risk](SECURITY.md#first-use-risk).
