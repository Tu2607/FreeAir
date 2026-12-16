# 002 — QUIC transport

## Scope and work sequence

Implement the portable protocol and authenticated transport using Go and the pinned `quic-go` v0.66.0. Follow the [control messages](../ARCHITECTURE.md#control-messages), [video records](../ARCHITECTURE.md#video-wire-format) and [feedback policy](../ARCHITECTURE.md#client-feedback-and-backpressure). Develop framing and trust in parallel, then integrate negotiation, feedback and recovery. Use synthetic pictures and a decoder stand-in for verification. Native credential storage, CLI wiring, capture, decoding and presentation follow in their platform milestones.

Initial file layout

```text
pkg/proto/
  control.go
  frame.go
internal/transport/
  trust.go
  quic_config.go
  session_host.go
  session_client.go
  sender.go
  receiver.go
```

Keep protocol and transport tests in the corresponding packages. Reuse the step 001 impairment harness for verification where practical.

## Network and trust

Require an explicit assigned private host IP and port. Use UDP 50000 in examples. Reject wildcard, public and unassigned binds. The client dials the supplied private endpoint. Allow loopback in tests. Request the documented socket buffers and report effective sizes. Stop on bind failure. [Networking](../NETWORKING.md)

Use `freeair-pair-v1` for enrollment and `freeair-v1` for streaming on the same UDP endpoint. Reject mode mismatches during TLS. Require fresh mutual TLS 1.3 with early data and resumption disabled. Admit one viewer. Enrollment allows one candidate and a 60-second window with local approval, default rejection and zero application streams.

Use one-year self-signed Ed25519 certificates. Renew at startup with the same key when 30 days or less remain. Verify certificate validity, signature, TLS role and the pinned full public key. Each side commits its own approval atomically through a compare-and-swap pin store. An interrupted update preserves the prior pin. Retry partial enrollment with the same identities. Fail closed on inaccessible or corrupt trust state. Serialize revocation with admission and terminate active access after successful revocation. [Device trust](../ARCHITECTURE.md#device-trust)

## Interfaces and limits

The host source supplies configurations and compressed pictures and accepts a coalesced request for a fresh IDR while idle. Transfer buffer ownership on acceptance and return it on release. Serialize decoder calls and report decode and presentation separately. Keep control I/O and stream acceptance independent of video I/O.

Cap each length-prefixed UTF-8 JSON control payload at 64 KiB. Serialize writes and send `STATUS` every 250 ms during the configured session, including idle periods. Keep only the latest unsent snapshot and prioritize `REQUEST_IDR` over unsent `STATUS`. Stop reporting at teardown.

Allow one control stream and two concurrent GOP streams. Start with 8 MiB per-stream and 24 MiB connection receive windows. Cap each picture at 8 MiB and endpoint transport-owned picture storage at 32 MiB, reserving one maximum-sized picture for replacement. Limit pending encoded pictures to two and apply backpressure at the limit. Bound encoder submissions when capture is integrated. Reject malformed framing, illegal message order and GOP starts lacking parameter sets and an IDR. Start frame and configuration IDs at 1 and close before either wraps.

## Recovery

Allow two seconds for control negotiation and 150 ms from initial configuration to the first picture bytes. Keep the active and one pending configuration. Give a GOP referencing an unknown configuration 100 ms for the matching control message, then cancel it and request recovery.

For a visible partial picture, use a 100 ms deadline without forward progress and a 250 ms hard cap from its first byte. Request recovery immediately for a broken chain. Leave idle between records untimed. Retry at least 75 ms after the previous request only if the replacement has failed or has yet to become visible. Apply the picture deadlines to a visible replacement. Allow three attempts and close after 450 ms from the first request if recovery remains unresolved.

Allow the original GOP to repair while a replacement assembles. Commit the switch after successful decode of a newer matching IDR. Cancel obsolete streams and discard their late work. Rely on QUIC for submitted final updates. Track locally dropped updates and request an idle-capable IDR from the host source. [Step 001 measurements](../research/quic-recovery-baseline.md)

## Acceptance

Pass the [Milestone 1 checklist](../TESTING.md#milestone-checklist), including framing and parser fuzzing, authentication and authorization failures, interrupted pin updates, control priority, configuration reordering and timeout, both recovery completion orders, credit and buffer bounds, and resource cleanup. Run `go vet ./...` and `go test -race ./...`. Cross-compile Windows AMD64 tests with cgo disabled and record native execution results separately.

Replay the 001 loss cases against the production core. Verify sustained 100 Mbps, zero missed or corrupted final updates, zero false idle refreshes, a healthy 8 MiB replacement without duplicate requests, and p95 within 250 ms from restored connectivity to correct synthetic decode. Measure presentation during LAN integration. Explicit enrollment constrains access, same-key reconnect avoids repeat approvals, and bounded credit preserves capacity for recovery.
