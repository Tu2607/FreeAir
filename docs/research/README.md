# Research

## AirPlay prototype history

**Step 001 reached Screen Mirroring with the 001F record. Step 002 is blocked.** macOS requires MFi authentication to pair with a receiver advertising that record. See [note 008](008-pairing-and-mfi.md).

| Note | Question |
| --- | --- |
| [001 · Apple references](001-apple-official-references.md) | What does Apple document about discovery, ports and identity? |
| [002 · Service discovery](002-airplay-service-discovery.md) | What reached the Mac, and how can we reproduce it? |
| [003 · Receiver capabilities](003-receiver-capabilities.md) | Which properties should we compare against a working receiver? |
| [004 · Session negotiation](004-session-negotiation.md) | Does the Mac contact the receiver before selection? |
| [005 · Post-001A diagnostics](005-post-001a-diagnostics.md) | What did Gemini find in the wider AirPlay logs, beyond the Bonjour cache? |
| [006 · AirPlay-only results](006-001b-airplay-only-results.md) | What changed when FreeAir stopped advertising RAOP? |
| [007 · Feature bitmask analysis](007-001c-feature-bitmask-analysis.md) | How do the cache tokens and advertised feature bits compare across receivers? |
| [008 · Pairing and MFi](008-pairing-and-mfi.md) | How does macOS pair with FreeAir, and why does it fail at MFi? |

## Reading the diagnostic evidence

Gemini contributed note 005 as an independent review of the [001A experiment](../TESTING.md#step-001a--pairing-id-experiment). A separate check of the same Mac logs confirmed that at 15:12:56.772 on December 13, FreeAir’s RAOP TXT arrival coincided with error `-6727` in both `_APAdvertiserInfoAddRAOPData` and `browser_createAdvertiserInfoForDevice`. The logs do not identify a missing field or establish that this error alone explains the absent menu entry.

Gemini’s [001B results](006-001b-airplay-only-results.md) document the return of the parser error in both controls and its absence in the AirPlay-only candidate. Keep that candidate as the baseline. The four observed receivers suggest a link between missing `psi` and the cache warning. The audio speaker still produced an endpoint despite that warning. Evaluate cache messages, endpoint creation and menu visibility separately.

Gemini’s [bitmask analysis](007-001c-feature-bitmask-analysis.md) connects the [001C results](../TESTING.md#step-001c--system-pairing-id) to the advertised feature words. The logged token `gA` decodes to `0x80`, matching FreeAir’s feature mask. The match alone cannot establish which bits macOS requires for endpoint creation or menu visibility. The proposed masks are experimental hypotheses.

These notes inform the [approved discovery specification](../specs/001-discovery.md). See the [port inventory](../NETWORKING.md) for actual exposure and the [testing guide](../TESTING.md) for acceptance checks.

For each investigation, record sources, software versions, observations, hypotheses and remaining questions separately. Remove secrets and device identifiers from examples.
