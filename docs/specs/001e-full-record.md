# 001E — Full AirPlay TXT record

**Approved**

## Objective and scope

Test whether the full set of 20 `_airplay._tcp` TXT keys named in [research 005](../research/005-post-001a-diagnostics.md#33-_airplay_tcp-txt-comparison) changes macOS discovery. In [001D](../TESTING.md#step-001d--feature-bit-47), feature bit 47 changed the logged feature vector. Cache classification and menu visibility stayed the same, and the sampled logs showed no endpoint or preselection request attributable to FreeAir. The early TV survey reported 17 properties and named 16 across the project's notes. The additional property remains unidentified.

## Implementation

Build the candidate with `freeair_001e`. Preserve the exact normal and `freeair_001d` records. The diagnostic build tags are mutually exclusive. Use the verified, archived 001C candidate from `dist/001d/control/FreeAir.exe` as the control.

| TXT key | Candidate value |
| --- | --- |
| `deviceid` | Existing uppercase colon-separated synthetic device ID |
| `pi`, `psi` | Existing independent lowercase UUIDv4 values |
| `model` | `FreeAir1,1` |
| `features` | `0x7F8AD0,0x38BCB46` |
| `flags` | `0x244` |
| `srcvers`, `protovers` | `377.25.06`, `1.1` |
| `acl`, `gcgl` | `0`, `0` |
| `rsf` | `0x3` |
| `gid` | Independent persistent lowercase UUIDv4 |
| `pk` | Persistent synthetic Ed25519 public key, 64 lowercase hex characters |
| `fv` | `1.0` |
| `fex` | `0Ip/AEbLiwM`, the two feature words in little-endian order encoded as unpadded standard Base64 |
| `act`, `at`, `igl` | `2`, `4`, `0` |
| `manufacturer` | `FreeAir` |
| `serialNumber` | Existing synthetic `deviceid` as 12 uppercase hex characters without colons |

The feature words, flags and source version use the observed TV profile as experimental metadata. Its MFi hardware bit is clear. The additional fields complete the documented union and their combined effect is unverified.

Reuse the existing per-user identity storage for `group-id` and `discovery-public-key` in `%APPDATA%\FreeAir`. Generate `gid` with the existing UUIDv4 generator. Generate `pk` with Go's `crypto/ed25519` and persist only the public key. Load these files only for 001E. An invalid stored value, a `gid` equal to `pi` or `psi`, or an identity storage failure stops startup before binding.

## Network exposure and trade-offs

Run 001E on a trusted LAN. Keep the existing adapter selection, Public-profile consent, profile rechecks, Windows mDNS registration and withdrawal behavior. Publish one AirPlay service through Windows mDNS on UDP 5353. Bind one inbound IPv4 TCP listener on the selected address, normally port 7000. Close accepted sockets immediately without reading or writing.

The additional capability metadata may prompt peers to connect. The candidate implements discovery only. The persistent public identifiers can correlate launches. A build tag makes the candidate reproducible with the existing CLI and dependencies. The complete TXT data is 414 bytes and requires two additional identity reads at startup.

## Verification and acceptance

1. After specification approval, implement the record, update Networking and Testing, and run gofmt, vet, portable race tests, and CGO-disabled Windows AMD64 cross-builds for the normal, 001D and 001E configurations. Verify exact record maps, `fex` consistency, identity persistence and rejection of malformed or colliding identities. Build the 001E native discovery test executable.
2. Package the verified control, candidate and native test executable under `dist/001e` with SHA-256 checksums. Verify the deployed binaries on Windows and pass the native tests before starting the live trial.
3. Verify any prior service withdrawal. Run the candidate with the same Windows account, identity files, executable path, name, adapter, port, firewall policy and macOS build as the control. Resolve the fresh advertisement and verify all 20 values and the absence of RAOP. Observe Screen Mirroring without selecting a receiver. Confirm service withdrawal and listener closure after Ctrl+C.
4. Record Bonjour arrival and withdrawal, cache classification, parser errors, endpoint creation, observed preselection TCP contact and menu visibility separately. Keep identifiers and raw logs local. Missing log events are inconclusive.
5. If macOS shows a positive cache classification change, a new endpoint, attributable preselection contact or menu visibility, compare with the verified control and reproduce the candidate signal before proposing any trim. A transition from non-cacheable to unpaired is a positive cache classification change. A feature token change or a parser change is diagnostic evidence. If no qualifying signal is confirmed, record the full-profile result and bring the evidence back for review. Step 001 menu eligibility requires actual Screen Mirroring visibility.
