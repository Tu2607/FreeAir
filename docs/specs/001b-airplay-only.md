# 001B — AirPlay-only discovery

**Approved**

Research 005 linked FreeAir’s RAOP arrival to macOS error `-6727`. Test whether removing RAOP enables endpoint creation and menu visibility.

## Implementation

Preserve the 001A B executable and hash as control. Update `Records`, `Run`, Windows DNS-SD, CLI output and docs for one `_airplay._tcp` registration. Preserve all AirPlay TXT including persistent `pi`, identities, selected interface, close-only TCP port (default 7000), mDNS and security controls. Remove RAOP-specific validation and hostname logic. Allow names through 63 UTF-8 bytes. Add no RAOP switch, receiver diagnostics or dependencies.

One fewer registration reduces publication work and exposure. RAOP clients lose discovery. Reject invalid records before binding. Close the listener and withdraw any registration on failure, cancellation or network change.

## Verification

Test exact records, name boundaries, single registration, failure cleanup and shutdown. Run vet, race tests and Windows AMD64 cross-builds. Hash candidate and test executables.

Run control/candidate/control under identical conditions with confirmed withdrawal. Verify unchanged AirPlay and candidate-only RAOP absence. Use Mac `AirPlayXPCHelper` logs alone for diagnostics. Record `-6727`, endpoint creation, preflight and observed Screen Mirroring visibility separately. Silence is inconclusive.
