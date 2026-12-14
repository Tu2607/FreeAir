# 001D — Feature bit 47

**Approved**

## Objective

Determine whether setting AirPlay feature bit 47 alone changes macOS cache classification, TXT parser errors, endpoint creation, preselection connection attempts or Screen Mirroring visibility. In 001C, the sampled macOS logs showed no parser error attributable to FreeAir. [Research 007](../research/007-001c-feature-bitmask-analysis.md) identifies a correlation between bit 47 and cache classification. The meaning of bit 47 remains uncertain.

## Implementation

1. Use `dist/001c/candidate/FreeAir.exe` as the control. Verify its SHA-256 against `dist/001c/SHA256SUMS` before copying it.
2. Select a fixed feature string at build time using complementary `freeair_001d` and `!freeair_001d` constraints in `internal/discovery`. The tagged build emits `features=0x80,0x8000`. Normal builds emit `features=0x80,0x0`. Reuse `Records` and the existing CLI. The diagnostic build provides no runtime option to set capability bits.
3. Put the control, tagged candidate, candidate native test binary and SHA-256 manifest under `dist/001d`. Add the approved specification to the [catalogue](README.md). Document the diagnostic build and test procedure in [Networking](../NETWORKING.md) and [Testing](../TESTING.md).

## Network exposure and trade-offs

Run the tagged candidate for this trial on a controlled, trusted LAN. Use the same selected adapter and port throughout. Apply existing Windows profile checks, including explicit adapter selection and per-run consent for a verified Public profile. Windows continues to own mDNS on UDP 5353. FreeAir advertises one `_airplay._tcp` service and binds one IPv4 TCP listener, normally on port 7000. The listener immediately closes accepted sockets without reading or writing. Existing startup validation, registration rollback and withdrawal on shutdown or network change apply. Keep firewall policy and identity files fixed.

Local peers may see the diagnostic advertisement and attempt a connection. The receiver cannot pair, authorize a sender or accept media. The build tag makes the trial reproducible and gives regular builds the established feature string. The tagged TXT value adds three bytes per advertisement. Both builds use the same dependencies, listeners and request handling.

## Verification and acceptance

Run gofmt, vet, portable race tests and CGO-disabled Windows AMD64 CLI and test cross-builds in both configurations. Assert the exact advertised record in each configuration, with independent expected values for `features`. Run the tagged native discovery tests on Windows and verify the transfer hashes before the live trial.

Run control, candidate, control. Use the same Windows user, executable path, receiver name, adapter, port, identity files, firewall rules, macOS build and menu timing. Confirm withdrawal and listener closure between runs. Resolve each fresh record and verify that bit 47 is the sole difference, with only AirPlay advertised. Observe Screen Mirroring without selecting the receiver.

Record DNS arrival and withdrawal, cache classification, `APSLogUtils` TXT parser errors including any missing-key reports, endpoint creation, observed preselection TCP contact and actual menu visibility independently. Use the macOS AirPlay and CoreUtils log filter in [Testing](../TESTING.md#step-001b--airplay-only-experiment). Keep raw logs local and redact identifiers in the report.

A valid trial requires verified records, confirmed withdrawal and recorded menu observations for all three runs. Claim an effect on a diagnostic signal only when the candidate differs consistently from both controls. Treat missing events as inconclusive. Step 001D can complete with a negative result. Step 001 menu eligibility remains open unless the Mac actually lists FreeAir.
