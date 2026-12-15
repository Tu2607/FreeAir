# Networking

## Planned MVP

The macOS host listens on one UDP port (50000 in the [CLI example](specs/freeair_spec.md)). Windows initiates a QUIC connection to the supplied host address. Video datagrams and reliable control traffic share that connection using ALPN `freeair-v1`. No TCP listener, Bonjour registration or router forwarding is needed. See [security](SECURITY.md) before choosing bind and trust defaults.

## Legacy AirPlay discovery

Step 001 targets one physical Ethernet or Wi-Fi adapter on a trusted home LAN. Automatic selection requires Private. On a trusted LAN classified Public, use `--interface <index> --allow-public` for one run. Domain, uncertain and conflicting profiles stay excluded. FreeAir stops on profile changes. Windows firewall policy may still block discovery. A nonzero adapter index is mandatory for native registration. Automatic selection requires exactly one eligible adapter with one usable IPv4 address. The override only changes the accepted profile category.

| Transport | Owner and scope | Purpose and lifetime |
| --- | --- | --- |
| UDP 5353 | Windows mDNS, selected interface requested | Local multicast DNS queries and responses. Fixed by [RFC 6762](https://www.rfc-editor.org/rfc/rfc6762). FreeAir requests one registration while running and never binds this port itself. Windows may use it for other services afterward. |
| TCP 7000 | FreeAir, inbound on selected IPv4 only | AirPlay endpoint. Change with `--port 1` through `--port 65535`. A bind conflict stops startup. [Step 002](specs/002-session-authorization.md) answers `pair-pin-start`, `pair-setup` and `pair-verify`. After a successful pair-verify the connection switches to ChaCha20-Poly1305 framing, and every request then gets 501 because media setup is not implemented. Before verification only pairing requests are accepted. `GET /info` gets 501, and anything else gets 403 and the connection closes. Limits: 4 concurrent connections (others close at once), 64 requests per connection, 30 seconds per request, 4 KiB per header line, 8 KiB of headers, 64 KiB of body, 1024-byte encrypted frames. |

No media ports or remote control. Console logs show each request's method, path, sender address, header names, selected header values and body item types. They omit other header values and body contents. Discovery is visible without authentication. The app rechecks adapter identity, profile and addresses once per second. Changes can take a polling interval plus system call and withdrawal time to detect and handle. A failure stops the process instead of switching networks. DNS caches may outlive withdrawal.

## What peers see

The receiver advertises one `_airplay._tcp.local` service using the PC name or `--name`. Use 1–63 UTF-8 bytes without dots, backslashes, control characters or surrounding whitespace. A custom name leaves the PC hostname and address visible. No RAOP service is published.

The default build uses the [frozen 13-field profile](TESTING.md#frozen-discovery-baseline--001f). Its 327-byte TXT record includes `model=FreeAir1,1`, `features=0x7F8AD0,0x38BCB46`, `flags=0x244`, `srcvers=377.25.06`, `protovers=1.1`, `acl=0`, `gcgl=0` and `rsf=0x3`. These discovery values can prompt connection attempts. Streaming is unavailable.

Five public fields persist under `%APPDATA%\FreeAir` and allow peers to correlate launches.

| Field | File | Contents |
| --- | --- | --- |
| `deviceid` | `device-id` | Synthetic ID advertised as colon-separated hex |
| `pi` | `pairing-id` | UUIDv4 |
| `psi` | `system-pairing-id` | UUIDv4 |
| `gid` | `group-id` | UUIDv4 |
| `pk` | `receiver-key` | Public half of the receiver's Ed25519 key in lowercase hex. The file holds the private seed protected with Windows DPAPI for the current user. It replaced `discovery-public-key`, which is now ignored and can be deleted. |

Missing files are created using hard links on a compatible filesystem such as NTFS. Storage errors, malformed identifiers and duplicate UUIDs stop startup before binding. None of these fields authenticates a sender.

## Pairing

A Mac that FreeAir has not paired with gets the HomeKit authentication error on pair-verify. It then requests `pair-pin-start`, and FreeAir prints a fresh 4-digit code from `crypto/rand`. The code is valid for 2 minutes and allows one guess. After 5 wrong codes, pairing is locked for 60 seconds. Pair-setup uses SRP-6a (3072-bit group, SHA-512). On success FreeAir stores the Mac's pairing identifier and Ed25519 public key in `%APPDATA%\FreeAir\paired-senders` (at most 16 Macs) and returns its own signed identity. Later connections use pair-verify against that file. Transient pairing is refused. `--forget-senders` deletes the file. The Mac requests pair-setup with MFi authentication (method 1) because of feature bit 51, which it requires before listing an unpaired receiver. FreeAir has no MFi certificate and replies without one.

## Firewall

Start with existing policy. Verify both devices share a multicast-capable LAN without guest isolation. FreeAir never changes firewall settings, opens router ports or requests elevation. The CLI does not enforce a remote subnet filter on its close-only listener.

If policy blocks discovery, check the Windows mDNS service and its Private profile rules with the administrator. Avoid blanket exceptions. For an explicitly approved manual TCP exception, use Windows Defender Firewall with Advanced Security, Inbound Rules, New Rule, Custom. Select the exact FreeAir.exe, TCP, the configured local port, selected local address, remote Local subnet and Private profile only. Name the rule FreeAir Discovery. Remove it under Inbound Rules by deleting that named rule when testing ends. A TCP exception alone cannot enable blocked multicast.
