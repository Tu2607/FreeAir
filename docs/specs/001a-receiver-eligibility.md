# 001A — Receiver eligibility

**Approved**

macOS `APBonjourCache` ignored FreeAir six times for a missing pairing ID. Test whether adding `pi` clears that rejection and whether FreeAir appears in Screen Mirroring.

## Implementation

1. Add `discovery.PairingID()` using `crypto/rand` to generate an independent canonical lowercase UUIDv4. Persist it per user in `%APPDATA%\FreeAir\pairing-id` using the existing atomic hard-link approach. Preserve `device-id`. Reuse the winning file on concurrent creation. Fail before publication on invalid data or storage errors. Never overwrite malformed files.
2. Pass the ID from the CLI to `Records`, validate it and add only `pi` to `_airplay._tcp` TXT. Preserve all other TXT, RAOP, listeners, network controls and authentication behavior.
3. Update networking and testing docs. Build separate Windows AMD64 baseline and candidate executables and candidate discovery tests. Record hashes.

The public ID enables tracking across launches. It grants no trust. Automatic persistence adds one small startup read and no dependencies.

## Verification and acceptance

Test UUID format, persistence, concurrent creation, malformed files, device-ID preservation and exact record differences. Run vet, portable race tests and Windows cross-builds.

Run A/B/A with A at `e38b1bb`, identical settings and confirmed withdrawal between runs. Resolve both services each time. Record DNS, `APBonjourCache` and menu visibility separately. Confirm rejection clears only in B with fresh log evidence. Count menu success only if visibly listed. Report inconclusive results without further changes.
