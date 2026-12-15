# 001G — Discovery profile for pairing without MFi

**Approved 2026-12-14** (tester: "doesn't hurt to try")

## Objective

Find an advertisement that keeps FreeAir listed in Screen Mirroring but leads the Mac to a pairing FreeAir can complete without Apple MFi authentication. With the 001F record the Mac lists FreeAir but uses pair-setup Method 1 and enforces MFi. With bit 51 cleared, it ignores the unpaired receiver ([research 008](../research/008-pairing-and-mfi.md)).

## Candidates

Each candidate is one run against the Step 002 Stage 3 pairing build, with only `features` and `flags` changed from 001F. All other TXT fields, the receiver key, identity files, port and network controls stay the same.

| Candidate | `features` | `flags` | Hypothesis |
| --- | --- | --- | --- |
| A | `0x7F8AD0,0x383CB46` (bit 51 off) | `0x24C` (adds bit 3, PINRequired) | An explicit code requirement makes an unpaired receiver acceptable without MFi. |
| B | `0x87F8AD0,0x383CB46` (bit 51 off, bit 27 SupportsLegacyPairing on) | `0x244` | Legacy pairing support makes the receiver acceptable. |
| C | Legacy-style profile, defined only if A and B fail | | Matches the profile open receivers use. Expect FairPlay. |

Stop at the first candidate that is listed and pairs. Bring the result back before trying the next.

## Implementation

The default build keeps the 001F values. Candidates override `featuresTXT` and `flagsTXT` with `-ldflags -X` and are packaged under `dist/001g-<candidate>` with a SHA-256 manifest. No code paths differ between candidates. No new ports, dependencies or network exposure beyond Step 002.

## Observations per run

Record, keeping identifiers private:

1. Fresh Bonjour arrival and the Mac's cache classification (`unpaired`, `Ignoring device found unpaired`), endpoint creation and menu visibility.
2. On selection, the pair-verify, `pair-pin-start` and pair-setup requests with their Method and Flags values from the console.
3. Whether pair-setup completes M5/M6, whether a second selection verifies without a code, and the first request after verification, especially whether it is `POST /fp-setup`.

## Acceptance

A candidate passes if FreeAir is listed, pairs with the displayed code and verifies on reconnection without MFi. Record the first post-verify request either way, because it answers the FairPlay question. Adopting a passing profile as the new default needs a separate approval.
