# 003 · Receiver capabilities

## FreeAir baseline · 2026-12-12

The [record builder](../../internal/discovery/records.go) defines the following experimental values. The Mac resolved the AirPlay TXT record. The follow-up on December 13 also confirmed the RAOP TXT values.

| Property | AirPlay | RAOP |
| --- | --- | --- |
| Instance | PC name or override | Compact synthetic ID, then `@`, then the same name |
| Identity | `deviceid` with colon separators | Instance prefix |
| Features | `features=0x80,0x0` | `ft=0x80` |
| Model | `model=FreeAir1,1` | `am=FreeAir1,1` |
| Version | `srcvers=1.0` | `vs=1.0`, `txtvers=1` |

## Live comparison · 2026-12-13

The operator confirmed that an LG TV consistently appeared in the same Mac's Screen Mirroring menu. Both AirPlay records advertised TCP 7000. The LG firmware version was not recorded.

| AirPlay TXT observation | LG TV | FreeAir |
| --- | --- | --- |
| Property count | 17 | 4 |
| Feature words | `0x7F8AD0,0x38BCB46` | `0x80,0x0` |
| Enabled bits | 27, including bit 7 | Bit 7 only |
| Source version | `377.25.06` | `1.0` |
| Protocol version | `1.1` | Absent |
| Flags | `0x244` | Absent |
| Other fields present only on the TV | `acl`, `rsf`, `fv`, `manufacturer`, `serialNumber`, `pi`, `psi`, `gid`, `gcgl`, `pk` | Absent |

The browse found no RAOP instance matching the TV display name. A different name or timing could explain this. The comparison does not establish whether RAOP is required. Both receivers advertise bit 7, so checking that bit alone cannot explain the difference in menu visibility.

## Third-party evidence

[UxPlay's feature handling](https://github.com/FDH2/UxPlay/blob/master/uxplay.cpp#L2410-L2444) associates bit 7 with mirroring. Its [DNS-SD implementation](https://github.com/FDH2/UxPlay/blob/master/lib/dns_sd/dns_sd.c#L246-L356) publishes additional metadata. These references track the upstream master branch as reviewed on 2026-12-12. No upstream commit was pinned.

## Hypothesis and comparison plan

The Mac may filter the minimal feature set, version or other metadata. A field present on another receiver does not prove macOS requires it.

1. On the same Mac, verify a known working receiver actually appears in Screen Mirroring. Browse and resolve its services using the [same commands](002-airplay-service-discovery.md).
2. Compare feature words, model and version formats, and presence of `flags`, `pw`, `pk`, `pi` and `vv`. Record only presence for keys and identifiers. Never copy another device's identity, keys or pairing data.
3. Keep the Mac version, network, port and listener behavior fixed. For each approved experiment vary one property, wait for withdrawal between runs and repeat the baseline. Avoid claiming unsupported security or media capabilities.
4. Record DNS visibility, menu visibility and timing of any TCP contact separately. If contact precedes listing, investigate [session setup](004-session-negotiation.md) before attributing failure to TXT alone.
