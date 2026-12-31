# Implementation specifications

The [architecture](../ARCHITECTURE.md) is the design reference. This directory holds approved implementation steps and preserves completed steps as history.

[001 — QUIC recovery baseline](001-quic-recovery-baseline.md) has been measured. The [results](../research/quic-recovery-baseline.md) informed [002 — QUIC transport](002-quic-transport.md), now [verified](../research/quic-transport-results.md). [003 — macOS capture and hardware encode](003-macos-capture-encode.md) covers Milestone 2. [004 — Windows native renderer DLL](004-windows-renderer.md) covers the completed Milestone 3 with [Windows playback results and closeout](../research/windows-renderer.md#milestone-3-closeout). Review the [architecture](../ARCHITECTURE.md), [security requirements](../SECURITY.md), [network exposure](../NETWORKING.md) and [milestone tests](../TESTING.md#milestone-checklist).

[005 — Reference memory](005-reference-memory.md) records the experiment and approved promotion amendment. [006 — End-to-end client and LAN streaming](006-lan-streaming.md) covers Milestone 4. It is implemented and was accepted after [hardware validation](../research/lan-streaming.md), and its follow-up on client memory was settled in Milestone 5.

Milestone 5 has two approved steps, both complete. [007 — Display-switch recovery](007-display-switch.md) keeps the stream running when the main display changes. It [passed every check](../research/display-switching.md), including a three-hour session. [008 — Stand-in resolution](008-stand-in-resolution.md) adds an optional command for a 1440p stand-in display and [passed its hardware checks](../research/stand-in-resolution.md).

Milestone 6 has one approved step, now complete. [009 — Desktop apps](009-desktop-apps.md) adds a small window on each machine for everyday use. It was accepted after its [hardware checks](../research/desktop-apps.md).

Milestone 7 begins with [010 — FFmpeg migration](010-ffmpeg-migration.md). The step is approved and awaits implementation and verification.

## Writing step specifications

Use sequential names such as `001-quic-recovery-baseline.md`. Present the draft and path for approval before saving the agreed specification and starting implementation.

Include scope, interfaces, dependencies, network exposure, failure handling, work sequence, tests and observable acceptance criteria. Address security, convenience and performance, including any significant trade-offs. Preserve completed specifications.
