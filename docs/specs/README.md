# Implementation specifications

The [architecture](../ARCHITECTURE.md) is the design reference. This directory holds approved implementation steps and preserves completed steps as history.

[001 — QUIC recovery baseline](001-quic-recovery-baseline.md) has been measured. Use the [results](../research/quic-recovery-baseline.md) to draft `002-quic-transport.md` before implementing production transport. Review the [open questions](../ARCHITECTURE.md#before-milestone-1), [security requirements](../SECURITY.md), [network exposure](../NETWORKING.md) and [Milestone 1 tests](../TESTING.md#milestone-checklist).

## Writing step specifications

Use sequential names such as `001-quic-recovery-baseline.md`. Present the draft and path for approval before saving the agreed specification and starting implementation.

Include scope, interfaces, dependencies, network exposure, failure handling, work sequence, tests and observable acceptance criteria. Address security, convenience and performance, including any significant trade-offs. Preserve completed specifications.
