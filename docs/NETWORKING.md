# Networking and firewall

FreeAir currently opens **no ports**. No firewall changes are needed at this stage.

## Port inventory

| Transport | Port | Purpose | Status |
| --- | --- | --- | --- |
| UDP | 5353 | Local multicast DNS discovery | Standard mDNS port per [RFC 6762](https://www.rfc-editor.org/rfc/rfc6762). Planned for discovery. |

[UxPlay](https://github.com/FDH2/UxPlay) lists legacy TCP ports 7000, 7001 and 7100 and UDP ports 6000, 6001 and 7011. These are research references only. Do not open them based on this list. FreeAir's session ports remain undecided.

## Before adding a listener

Document its purpose, transport, direction, default or negotiated port, configuration option, listening interface, lifetime, authorization requirements and behavior on a bind failure. Identify whether FreeAir or a system service owns the socket.

Prefer configurable ports where the protocol allows. Report effective bindings and actionable conflicts. Never silently expand the allowed port range or switch to a broader interface.

Scope any Windows Firewall exception to the necessary program or service, private profile, local peers and required ports. Explain how to remove it. Require consent before applying changes. Verify actual bindings during discovery, streaming and teardown on Windows.
