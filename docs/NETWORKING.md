# Discovery networking

Step 001 targets one physical Ethernet or Wi-Fi adapter on a trusted home LAN. Automatic selection requires Private. On a trusted LAN classified Public, use `--interface <index> --allow-public` for one run. Domain, uncertain and conflicting profiles stay excluded. FreeAir stops on profile changes. Windows firewall policy may still block discovery. A nonzero adapter index is mandatory for native registration. Automatic selection requires exactly one eligible adapter with one usable IPv4 address. The override only changes the accepted profile category.

| Transport | Owner and scope | Purpose and lifetime |
| --- | --- | --- |
| UDP 5353 | Windows mDNS, selected interface requested | Local multicast DNS queries and responses. Fixed by [RFC 6762](https://www.rfc-editor.org/rfc/rfc6762). FreeAir requests one registration while running and never binds this port itself. Windows may use it for other services afterward. |
| TCP 7000 | FreeAir, inbound on selected IPv4 only | AirPlay endpoint. Change with `--port 1` through `--port 65535`. A bind conflict stops startup. Connections close immediately without reading data or establishing a session. |

No media ports, pairing or remote control. Discovery is visible without authentication. The app rechecks adapter identity, profile and addresses once per second. Changes can take a polling interval plus system call and withdrawal time to detect and handle. A failure stops the process instead of switching networks. DNS caches may outlive withdrawal.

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
| `pk` | `discovery-public-key` | Ed25519 public key in lowercase hex |

Missing files are created using hard links on a compatible filesystem such as NTFS. Storage errors, malformed identifiers and duplicate UUIDs stop startup before binding. The receiver retains no private key for this advertisement. None of these fields authenticates a sender.

## Firewall

Start with existing policy. Verify both devices share a multicast-capable LAN without guest isolation. FreeAir never changes firewall settings, opens router ports or requests elevation. The CLI does not enforce a remote subnet filter on its close-only listener.

If policy blocks discovery, check the Windows mDNS service and its Private profile rules with the administrator. Avoid blanket exceptions. For an explicitly approved manual TCP exception, use Windows Defender Firewall with Advanced Security, Inbound Rules, New Rule, Custom. Select the exact FreeAir.exe, TCP, the configured local port, selected local address, remote Local subnet and Private profile only. Name the rule FreeAir Discovery. Remove it under Inbound Rules by deleting that named rule when testing ends. A TCP exception alone cannot enable blocked multicast.
