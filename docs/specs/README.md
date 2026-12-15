# Implementation specifications

The [FreeAir MVP specification](freeair_spec.md) defines the macOS host, QUIC transport and Windows client. Section 10 contains the [roadmap](../ROADMAP.md) verification checklist. Use it as the design brief for individual step specifications. Address [peer authorization](../SECURITY.md) in the first transport step.

## AirPlay prototype history

Statuses below describe the earlier project. These steps are no longer active.

| Step | Specification | Status |
| --- | --- | --- |
| 001 | [Discovery](001-discovery.md) | Approved |
| 001A | [Receiver eligibility](001a-receiver-eligibility.md) | Approved |
| 001B | [AirPlay-only discovery](001b-airplay-only.md) | Approved |
| 001C | [System pairing ID](001c-system-pairing-id.md) | Approved |
| 001D | [Feature bit 47](001d-feature-bit-47.md) | Approved |
| 001E | [Full AirPlay TXT record](001e-full-record.md) | Approved |
| 001F | [13-key AirPlay TXT record](001f-13-key-record.md) | Approved, frozen discovery baseline |
| Maintenance | [Discovery consolidation](discovery-consolidation.md) | Approved |
| 001G | [Pairing without MFi](001g-pairing-without-mfi.md) | Approved, candidate A built |
| 002 | [Connection setup and sender authorization](002-session-authorization.md) | Approved, blocked by the MFi requirement ([research 008](../research/008-pairing-and-mfi.md)) |

## Writing step specifications

Use sequential names such as `001-discovery.md`. Present the draft and path for approval before saving the agreed specification and starting implementation.

Include scope, interfaces, dependencies, network exposure, failure handling, work sequence, tests and observable acceptance criteria. Address security, convenience and performance, including any significant trade-offs. Preserve completed specifications.
