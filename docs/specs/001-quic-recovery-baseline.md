# 001 — QUIC recovery baseline

## Scope

Measure reliable QUIC repair and application refresh against the [250 ms recovery target](../TESTING.md#milestone-checklist). Use an isolated Go harness with a pinned `quic-go` release, deterministic synthetic pictures and a decoder stand-in that verifies each picture's frame ID and payload integrity. Production transport and enrollment belong to step 002. Native capture and presentation follow in later milestones. [Recovery analysis](../research/recovery-timing.md)

Bind all sockets to ephemeral IPv4 loopback ports. Use temporary Ed25519 identities, mutually pinned TLS 1.3 and fresh handshakes. Disable early data and QUIC datagrams. Allow one control stream and at most two live GOP streams. Cap pictures at 8 MiB and transport-owned picture storage at 32 MiB per endpoint, including a reserved replacement slot. Cap each relay direction's queue at 8 MiB and record any overflow separately. Release resources after each trial.

## Experiment

Use one process and a UDP relay shaped to 1 Gb/s per direction with 1 ms one-way delay and no added jitter. Keep 250 ms status reports and [QUIC liveness settings](../ARCHITECTURE.md#quic-session) in both configurations. Replay synthetic video at 60 fps and an average of 100 Mbps, including a decimal 1 MB IDR every five seconds. Warm up for two seconds before each fault.

- **A — QUIC repair.** Disable application refresh. Run 60 seconds without loss, then two seconds idle. Check an isolated 8 MiB picture. In separate trials, drop one middle packet, drop the final packet, and block host-to-client delivery for 50 ms and 200 ms starting with the final update. Send no further source updates after the tested final picture. Verify the intended dropped stream offsets and confirm that each blackout hid the entire final picture until reopening.
- **B — Repair plus refresh.** Replay any A case that misses the target and repeat the healthy and idle controls. Start with 100 ms after visible stall evidence and 100 ms between refresh requests, with at most three requests and a 450 ms window from the first. Leave recovery on the original GOP eligible while a replacement is in flight. Exercise successful repair during replacement, successful replacement before repair, a broken GOP, and a failed first replacement. Switch only after a newer IDR passes integrity checks and simulated decode. Verify teardown after exhausted retries and refresh while idle after a pre-write drop. Evaluate a last-frame notice only if invisible final-update loss still misses the target.

## Evidence and acceptance

Repeat each timed fault 30 times. Use one monotonic clock to record fault onset, relay reopening, first stall evidence, request send and host receipt, and first correct decode. Verify packet loss and retransmission with [qlog](https://quic-go.net/docs/quic/qlog/). Record the dependency version and license, harness configuration and reproduction command, median, p95, maximum, recovery path, refresh count and peak buffered bytes.

Require the bounded harness to pass race tests. Check every final update for correct decode without further source activity and require zero false refreshes during healthy delivery and idle. The live-session performance objective is p95 within 250 ms of relay reopening. Measure teardown and reconnect separately. Report misses as findings, adjust timing candidates from observations and document recommendations. Resolve any missed recovery objective before production transport implementation.
