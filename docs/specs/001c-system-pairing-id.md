# 001C — System pairing ID

**Approved**

Research 006 observed a missing-ID cache message despite `pi`. Test whether adding `psi` changes `APBonjourCache` behavior. Cache acceptance alone cannot establish mirroring eligibility.

## Implementation

Preserve the 001B candidate and hash as control. Reuse existing random UUIDv4 generation and atomic persistence for an independent lowercase `psi` in `%APPDATA%\FreeAir\system-pairing-id`. Pass it through the CLI to `Records`. Fail before binding on storage errors, malformed IDs or equality with `pi`. Preserve existing files.

Add only `psi` to AirPlay TXT. Keep RAOP absent and networking unchanged. This public identifier enables tracking and grants no trust. Automatic reuse costs one startup read. Update docs.

## Verification

Test persistence, concurrent creation, invalid and duplicate IDs, and exact TXT differences. Run vet, race tests and Windows AMD64 cross-builds. Hash executables.

Run control/candidate/control with identical settings and confirmed withdrawal. Verify TXT. Record fresh Mac cache messages, endpoint creation, logged preselection requests and actual menu visibility separately. Silence is inconclusive.
