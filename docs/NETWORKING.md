# Discovery networking

Step 001 targets one physical Ethernet or Wi-Fi adapter on a trusted home LAN. Automatic selection requires Private. On a trusted LAN classified Public, use `--interface <index> --allow-public` for one run. Domain, uncertain and conflicting profiles stay excluded. FreeAir stops on profile changes. Windows firewall policy may still block discovery. A nonzero adapter index is mandatory for native registration. Automatic selection requires exactly one eligible adapter with one usable IPv4 address. The override only changes the accepted profile category.

| Transport | Owner and scope | Purpose and lifetime |
| --- | --- | --- |
| UDP 5353 | Windows mDNS, selected interface requested | Local multicast DNS queries and responses. Fixed by [RFC 6762](https://www.rfc-editor.org/rfc/rfc6762). FreeAir requests one registration while running and never binds this port itself. Windows may use it for other services afterward. |
| TCP 7000 | FreeAir, inbound on selected IPv4 only | AirPlay endpoint. Change with `--port 1` through `--port 65535`. A bind conflict stops startup. Connections close immediately without reading data or establishing a session. |

No media ports, pairing or remote control. Discovery is visible without authentication. The app rechecks adapter identity, profile and addresses once per second. Changes can take a polling interval plus system call and withdrawal time to detect and handle. A failure stops the process instead of switching networks. DNS caches may outlive withdrawal.

## What peers see

- `_airplay._tcp.local` uses the PC name or `--name`. TXT contains `deviceid` (colon-separated synthetic ID), `features=0x80,0x0`, `model=FreeAir1,1`, `srcvers=1.0`, `pi` and `psi`.
- [Step 001B](specs/001b-airplay-only.md) omits RAOP. Audio clients that rely on `_raop._tcp` cannot discover this build.
- Bit 7 is an experimental mirroring discovery signal. macOS resolved the baseline records but reported a missing pairing ID. No streaming capability is implemented.
- The name must fit 63 UTF-8 bytes in one DNS label. Interior spaces are allowed. Avoid dots, backslashes, control characters and surrounding whitespace.
- The per-user ID persists in `%APPDATA%\FreeAir\device-id`. Creation uses a hard link, requiring a compatible filesystem such as NTFS. It is public metadata. A custom name does not hide the PC's DNS hostname or address.

The [001A experiment](specs/001a-receiver-eligibility.md) adds a random lowercase UUIDv4 in the AirPlay TXT record only. It persists independently in `%APPDATA%\FreeAir\pairing-id`. This public identifier lets observers correlate launches and grants no trust. A malformed file or storage failure stops startup before binding. The app never repairs a damaged identity automatically.

[Step 001C](specs/001c-system-pairing-id.md) adds `psi`, a separate public UUIDv4 stored in `%APPDATA%\FreeAir\system-pairing-id`. It stays stable across launches and can link observations of this receiver. A missing file is created automatically. An invalid value or one equal to `pi` stops startup before the listener opens. Neither identifier authenticates a sender.

[Step 001D](specs/001d-feature-bit-47.md) uses the diagnostic Go build tag `freeair_001d` to advertise `features=0x80,0x8000` for a controlled trial on a trusted LAN. Bit 47 has uncertain meaning and may prompt peers to connect. Normal builds keep `0x80,0x0`. Both builds close incoming connections immediately and use the same ports and profile checks. See the [trial procedure](TESTING.md#step-001d--feature-bit-47).

[Step 001E](specs/001e-full-record.md) uses the mutually exclusive diagnostic build tag `freeair_001e` to publish the full 20-key AirPlay TXT profile. It adds persistent public `gid` and `pk` values; these can correlate launches and do not authenticate senders. The complete record is 414 bytes. The trial uses the existing selected adapter, profile checks, Windows mDNS registration on UDP 5353 and close-only inbound IPv4 TCP listener, normally on port 7000. The candidate closes accepted sockets without reading or writing. Normal and 001D records remain unchanged. See the [trial procedure](TESTING.md#step-001e--full-airplay-txt-record).

[Step 001F](specs/001f-13-key-record.md) uses the diagnostic tag `freeair_001f`, mutually exclusive with 001D and 001E. It removes `act`, `at`, `igl`, `fex`, `fv`, `manufacturer` and `serialNumber` from the 001E TXT profile. The resulting 13-key payload is 327 bytes. Persistent public `deviceid`, `pi`, `psi`, `gid` and `pk` remain visible. Network listeners and profile controls stay the same. See the [gated trial procedure](TESTING.md#step-001f--13-key-airplay-txt-record).

## Firewall

Start with existing policy. Verify both devices share a multicast-capable LAN without guest isolation. FreeAir never changes firewall settings, opens router ports or requests elevation. The CLI does not enforce a remote subnet filter on its close-only listener.

If policy blocks discovery, check the Windows mDNS service and its Private profile rules with the administrator. Avoid blanket exceptions. For an explicitly approved manual TCP exception, use Windows Defender Firewall with Advanced Security, Inbound Rules, New Rule, Custom. Select the exact FreeAir.exe, TCP, the configured local port, selected local address, remote Local subnet and Private profile only. Name the rule FreeAir Discovery. Remove it under Inbound Rules by deleting that named rule when testing ends. A TCP exception alone cannot enable blocked multicast.
