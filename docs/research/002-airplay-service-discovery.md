# 002 · AirPlay service discovery

## Test record · 2026-12-12

The sender ran macOS 27.2.1 (26B131). The receiver ran the Windows AMD64 Step 001 build with the Public profile amendment, built with Go 1.26.6. The Windows version was not recorded. Both devices used the same home LAN. The operator explicitly selected a physical Ethernet adapter with a Windows Public profile.

| Observation | Evidence and limits |
| --- | --- |
| Local registration | FreeAir reported both Windows DNS-SD registrations complete in 1.594 seconds. This was one startup measurement. |
| Mac browse | The first browse listed the expected AirPlay instance and the corresponding ID-prefixed RAOP instance. |
| Mac resolution | The AirPlay instance resolved to the PC hostname on TCP 7000. The hostname resolved to the expected IPv4 address. The [AirPlay TXT values](003-receiver-capabilities.md) matched the build. |
| Native menu | The operator did not see the PC in Screen Mirroring. The Step 001 acceptance criterion remains unmet. |
| Later checks | The RAOP lookup and TCP probe did not complete successfully. Both instances disappeared on a subsequent browse. The PC was later confirmed off. The exact shutdown time is unknown, so those results cannot establish a firewall block, a bad RAOP record or clean withdrawal. |

## Follow-up with both machines online · 2026-12-13

The Mac resolved both services to the same host and TCP port 7000. Windows confirmed FreeAir owned the listener on the selected Ethernet address. Mac-side `nc` tests initially timed out. After the operator changed a Windows firewall rule manually, four consecutive native `nc` probes connected. The exact rule scope was not inspected. A separate Python probe reported a routing error.

FreeAir still did not appear in Screen Mirroring after restarting the receiver. The [LG reference receiver](003-receiver-capabilities.md) remained visible. The manual connections establish TCP reachability from this Mac. Whether the menu itself initiates a connection remains unknown.

## Repeat with both machines online

Run FreeAir with `--verbose` and keep its console visible. Use the [launch instructions](../../README.md) to choose an eligible adapter. Confirm the PC stays awake. In separate Mac terminals run the following commands, substituting the exact names returned by each browse.

```sh
dns-sd -B _airplay._tcp local.
dns-sd -B _raop._tcp local.
dns-sd -L '<AirPlay instance>' _airplay._tcp local.
dns-sd -L '<RAOP instance>' _raop._tcp local.
dns-sd -G v4 '<SRV target hostname>'
```

Record each result separately. Leave both browsers running while opening Screen Mirroring, stopping FreeAir with Ctrl+C and restarting it. Record removal and reappearance times. Repeat with a custom name. Stop each browser with Ctrl+C.

A cached instance can outlive its receiver. Correlate observations with the Windows console and the [connection timing test](004-session-negotiation.md). Keep raw output private.
