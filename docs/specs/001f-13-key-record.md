# 001F — 13-key AirPlay TXT record

**Approved**

## Objective

Test whether removing seven TXT keys from 001E changes macOS cache classification, endpoint creation or Screen Mirroring visibility. The first 001E run resolved all 20 keys and logged the receiver as unpaired. No sampled endpoint creation or preselection connection was attributable to FreeAir, and the tester confirmed it was absent from Screen Mirroring. The matching six-key control and 001E repeat are pending. [Initial 001E observation](../TESTING.md#initial-001e-observation--2026-12-13)

## Implementation

Build 001F with `freeair_001f`. The 001D, 001E and 001F diagnostic tags are mutually exclusive. Preserve the normal, 001D and 001E records.

Remove only `act`, `at`, `igl`, `fex`, `fv`, `manufacturer` and `serialNumber` from the [001E profile](001e-full-record.md#implementation). Preserve the exact values of `deviceid`, `pi`, `psi`, `model`, `features`, `flags`, `srcvers`, `protovers`, `acl`, `gcgl`, `rsf`, `gid` and `pk`. Reuse the existing identity files, including `group-id` and `discovery-public-key`. Invalid or colliding identifiers and storage failures still stop startup before binding.

Keep one `_airplay._tcp` registration through Windows mDNS on UDP 5353 and one close-only TCP listener on the selected IPv4 address, normally port 7000. Use the existing trusted-LAN and profile controls, including explicit per-run consent for a Public profile. The port, CLI and dependencies stay the same. The TXT payload drops from 414 to 327 bytes. Removing `serialNumber` removes a redundant identifier from the advertisement. Persistent `deviceid`, `pi`, `psi`, `gid` and `pk` remain visible to local peers.

## Verification and live gate

1. After approval, implement and package 001F. Run gofmt, vet, portable race tests and CGO-disabled Windows AMD64 builds for normal, 001D, 001E and 001F. Verify the exact 13-key map, the seven-key difference from 001E, identity validation and rejection of combined diagnostic tags. Under `dist/001f`, package the candidate, its native discovery test executable, the checksum-verified archived 001E candidate as the 001F control, and a SHA-256 manifest.
2. Complete the pending 001E comparison before launching 001F live. Verify deployed hashes and run the Windows native tests. With the same Windows account, identity files, launch path, adapter, port, firewall policy and macOS build, run the archived six-key 001E control, then repeat the 20-key 001E candidate. Confirm fresh TXT and withdrawal, including listener closure, between runs. Proceed to live 001F only if 001E reproduces the unpaired classification and the control does not. Bring any other outcome back for review.
3. Run 001F with the same setup and menu timing. Resolve all 13 expected keys and verify absence of RAOP. Observe Screen Mirroring without selecting a receiver. Record cache classification, parser errors, endpoint creation, attributable preselection contact, menu visibility, withdrawal and listener closure separately. Keep raw logs and identifiers local.
4. Compare 001F with the confirmed 001E run. If the unpaired classification persists, the seven removed keys were dispensable together for that signal under the tested conditions. If it changes, repeat the comparison before attributing the difference to the removed group. The trial cannot identify an individual contributing key. Step 001 menu eligibility requires actual Screen Mirroring visibility.
