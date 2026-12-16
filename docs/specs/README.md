# Implementation specifications

The [architecture](../ARCHITECTURE.md) is the design reference. This directory holds approved implementation steps and preserves completed steps as history.

[001 — QUIC recovery baseline](001-quic-recovery-baseline.md) has been measured. The [results](../research/quic-recovery-baseline.md) informed [002 — QUIC transport](002-quic-transport.md), now [verified](../research/quic-transport-results.md). [003 — macOS capture and hardware encode](003-macos-capture-encode.md) covers Milestone 2. Review the [architecture](../ARCHITECTURE.md), [security requirements](../SECURITY.md), [network exposure](../NETWORKING.md) and [Milestone 1 tests](../TESTING.md#milestone-checklist).

## Writing step specifications

Use sequential names such as `001-quic-recovery-baseline.md`. Present the draft and path for approval before saving the agreed specification and starting implementation.

Include scope, interfaces, dependencies, network exposure, failure handling, work sequence, tests and observable acceptance criteria. Address security, convenience and performance, including any significant trade-offs. Preserve completed specifications.
