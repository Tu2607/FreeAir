# Discovery consolidation

**Approved cleanup**

Promote the [001F profile](001f-13-key-record.md) to the sole default implementation. Keep historical experiments in Git at `discovery-001f`. Remove profile selectors and versioned Go files. Consolidate identity storage and validation in identity.go, advertisement construction in records.go and tests alongside them. The CLI loads one identity and builds one service.

Preserve all five public identity files, the exact 13 fields, adapter safeguards, Windows mDNS registration and close-only listener. Storage and validation failures must stop startup before binding. No new dependencies or network exposure. The default build now exposes the same persistent public identifiers as the frozen build. No special build options are needed. Construct the record once without intermediate profiles.

Accept when the untagged build matches frozen service output for identical inputs, identity and malformed-input tests pass, and race checks, vet and Windows AMD64 cross-builds pass. Preserve historical specs and the archived binaries.
