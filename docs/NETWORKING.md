# Discovery networking

Step 001 targets one physical Ethernet or Wi-Fi adapter on a trusted home LAN. Automatic selection requires Private. On a trusted LAN classified Public, use `--interface <index> --allow-public` for one run. Domain, uncertain and conflicting profiles stay excluded. FreeAir stops on profile changes. Windows firewall policy may still block discovery. A nonzero adapter index is mandatory for native registration. Automatic selection requires exactly one eligible adapter with one usable IPv4 address. The override only changes the accepted profile category.

| Transport | Owner and scope | Purpose and lifetime |
| --- | --- | --- |
| UDP 5353 | Windows mDNS, selected interface requested | Local multicast DNS queries and responses. Fixed by [RFC 6762](https://www.rfc-editor.org/rfc/rfc6762). FreeAir requests registrations while running and never binds this port itself. Windows may use it for other services afterward. |
| TCP 7000 | FreeAir, inbound on selected IPv4 only | Shared endpoint for both advertisements. Change with `--port 1` through `--port 65535`. A bind conflict stops startup. Connections close immediately without reading data or establishing a session. |

No media ports, pairing or remote control. Discovery is visible without authentication. The app rechecks adapter identity, profile and addresses once per second. Changes can take a polling interval plus system call and withdrawal time to detect and handle. A failure stops the process instead of switching networks. DNS caches may outlive withdrawal.

## What peers see

- `_airplay._tcp.local` uses the PC name or `--name`. TXT contains `deviceid` (colon-separated synthetic ID), `features=0x80,0x0`, `model=FreeAir1,1` and `srcvers=1.0`.
- `_raop._tcp.local` uses the compact ID followed by `@` and the same name. TXT contains `txtvers=1`, `ft=0x80`, `am=FreeAir1,1` and `vs=1.0`.
- Bit 7 is an experimental mirroring discovery signal. The minimal records have not been validated with macOS. No streaming capability is implemented.
- The name must fit 50 UTF-8 bytes after reserving room for the RAOP prefix. Interior spaces are allowed. Avoid dots, backslashes, control characters and surrounding whitespace.
- The per-user ID persists in `%APPDATA%\FreeAir\device-id`. Creation uses a hard link, requiring a compatible filesystem such as NTFS. It is public metadata. A custom name does not hide the PC's DNS hostname or address.

## Firewall

Start with existing policy. Verify both devices share a multicast-capable LAN without guest isolation. FreeAir never changes firewall settings, opens router ports or requests elevation. The CLI does not enforce a remote subnet filter on its close-only listener.

If policy blocks discovery, check the Windows mDNS service and its Private profile rules with the administrator. Avoid blanket exceptions. For an explicitly approved manual TCP exception, use Windows Defender Firewall with Advanced Security, Inbound Rules, New Rule, Custom. Select the exact FreeAir.exe, TCP, the configured local port, selected local address, remote Local subnet and Private profile only. Name the rule FreeAir Discovery. Remove it under Inbound Rules by deleting that named rule when testing ends. A TCP exception alone cannot enable blocked multicast.
