# QUIC recovery baseline

[Step 001](../specs/001-quic-recovery-baseline.md) tested the final desktop update followed by silence. **All 120 verified network faults recovered through QUIC alone.** Keep the current GOP design and defer an extra final-frame notice. A host that drops a picture before submission must still arrange a fresh IDR on its own.

## Network repair

Each row contains 30 trials. Times in milliseconds run from the relay allowing traffic again to checksum-verified synthetic decode. For a single dropped datagram the clock starts at the drop. Median uses the two middle measurements and p95 uses the 29th ordered value. No client refresh requests were enabled.

| Host to client fault | Median | p95 | Maximum |
| --- | ---: | ---: | ---: |
| One middle packet | 6.34 | 8.30 | 8.45 |
| Last 400 payload bytes | 34.65 | 36.57 | 37.55 |
| First 50 ms of final picture hidden | 65.03 | 68.37 | 75.96 |
| First 200 ms of final picture hidden | 35.47 | 40.17 | 49.76 |

The longer blackout recovered faster after reopening in this sample. A backed-off QUIC probe timer can be at different points when the link returns. These trials do not establish the cause or bound other outage lengths.

For single drops the writer paused at the target boundary until the prefix was read. A first middle-loss series was discarded when a non-video datagram consumed the fault. The repeated series excluded small datagrams and required qlog confirmation of the target offsets. For blackouts the relay discarded all host packets until reopening. The client could not see the final stream before reopening. QUIC flow control could hold part of the picture at the sender. Sender and receiver qlogs confirmed missing packets, affected stream offsets and eventual coverage.

## Scripted application faults

The following times start at the synthetic host fault, including detection. The link stayed available. Each case ran 30 times. The host normally waits 20 ms to simulate generating a 1 MB replacement. These are scripted tests of the recovery policy, not measurements of a native encoder.

| Case | Requests | Median ms | p95 ms | Max ms |
| --- | ---: | ---: | ---: | ---: |
| Broken GOP | 1 | 35.83 | 39.48 | 39.69 |
| Failed first IDR, 100 ms spacing | 2 | 245.65 | 248.03 | 248.52 |
| Failed first IDR, 75 ms spacing | 2 | 216.10 | 222.40 | 229.52 |
| Original completed first | 1 | 146.40 | 147.34 | 148.18 |
| Replacement completed first | 1 | 139.99 | 145.55 | 146.21 |
| Host dropped update before writing | 0 | 39.55 | 41.20 | 41.25 |

Both completion orders were deliberately forced. The original was released after 140 or 400 ms. In the repair-first case a partial replacement stayed open for 200 ms. The harness checked the winning frame ID and payload. The pre-write case generated a replacement during idle without exposing any bytes of the lost update.

## Exhaustion and reconnect

With every replacement withheld, all 30 trials sent three requests and closed the session. These failure trials are separate from successful recovery. Each new connection reused the temporary identities with fresh TLS authentication and a new loopback relay. Reconnect ends at the control bootstrap, before video.

| Interval | Median ms | p95 ms | Max ms |
| --- | ---: | ---: | ---: |
| First request to teardown start | 451.06 | 451.09 | 451.10 |
| Local close and cleanup | 0.35 | 0.50 | 0.50 |
| New connection and control setup | 7.52 | 8.50 | 8.50 |

## Controls and limits

Both 60-second runs completed 3,600 pictures each, with a 1 MB picture every five seconds. The largest observed scheduled picture transfer in these runs took 18.89 ms with refresh off and 14.12 ms with it enabled. Isolated 8 MiB transfers took 72.19 and 72.27 ms respectively. No false refresh occurred in the uninstrumented controls, including two seconds idle after stream closure and a separate two-second wait inside an open GOP.

A separate race-instrumented 8 MiB control triggered the 100 ms deadline. This is a real sensitivity to slower processing. Keep performance measurements separate from race checks. The 100 ms candidate has limited headroom at the size cap. Retest under native load and on slower paths before fixing an absolute record deadline.

The highest sampled relay queue occupancy was 2,229,227 bytes against an 8 MiB limit per direction. No overflow or forwarding error was reported in accepted trials. Per-endpoint synthetic payload ownership was bounded by one 8 MiB picture in the size control or a 256 KiB original plus a 1 MB replacement in the overlapping fixtures. These are fixture-derived sizes. They exclude QUIC buffers, kernel memory, allocations awaiting collection and qlog analysis.

## Recommendation for step 002

- Start a **100 ms** stall timer on visible incomplete video. Keep idle silence untimed. Request recovery immediately on a known broken chain.
- Test **75 ms** between attempts after a failed replacement. It left 27.60 ms of p95 headroom in the scripted case. Check for duplicate requests while a healthy large IDR is still in progress.
- Keep three attempts and 450 ms from the first request as provisional failure bounds. They limit work. They do not establish the best disconnect policy. The initial IDR and missing configuration deadlines still need dedicated tests.
- Measure the live pipeline separately. The 250 ms objective includes presentation on Windows. This experiment ends at verified synthetic decode.

## Reproduction

Run the [test commands](../TESTING.md#quic-recovery-baseline). The measurements used Go 1.26.6 on macOS 27.2.1 ARM64 with quic-go v0.66.0. The relay imposed a 1 Gbps ceiling per direction and 1 ms scheduled delay each way. Scheduling and loopback overhead add variability. Video was paced at 60 fps and approximately 100 Mbps with two seconds of warmup. Each fault used a separate connection. The synthetic control stream used a 250 ms status marker and QUIC keepalive remained enabled.

Results combine staged runs on one development machine. Some test processes overlapped. They establish a local baseline rather than isolated hardware or LAN performance. The fault cases use a separate final stream after warmup and no more source updates. They do not simulate every loss distribution, concurrent desktop activity, real certificates in OS stores, capture, decoding or physical display latency.
