# When should FreeAir give up on a picture?

[Part one](quic-frame-recovery.md) explains why a later picture can be readable but unusable. This note compares recovery policies for the [proposed receiver](../ARCHITECTURE.md#recovery-and-stream-switching). The [GOP layout was selected](../decisions/README.md#one-reliable-quic-stream-per-gop) after this analysis. Timings remain illustrative.

## Trace the last screen update

The viewer sees a document before the user presses Save. Picture 102 shows the updated status. Then the desktop goes idle. What tells the viewer that the displayed image is wrong?

| What reached Windows | Evidence available | What can make progress |
| --- | --- | --- |
| All but one fragment of 102 | An incomplete assembly | A local expiry timer that fires even without incoming packets |
| None of 102, then picture 103 | A gap after 101 | Track the next expected picture independently of occupied slots |
| None of 102, then silence | Exactly the same video observations as an unchanged desktop | Reliable delivery of 102 or a separate signal identifying the last update |
| A complete 102 that the decoder rejects | A local decoder error | Ask for a fresh restart picture and verify decode before declaring recovery |

A QUIC keepalive establishes liveness. It carries no last-picture information. For a datagram experiment, try a reliable end-of-burst notice with the latest encoded picture ID when capture goes idle. Allow for reordering between the notice and the video. Send the notice even if the last encoded picture was dropped locally. Include the notice delay in recovery measurements.

Detection is only half the problem. The [capture design](../ARCHITECTURE.md#macos-host) checks a force-keyframe flag on the next complete sample. If no such sample arrives, even a perfectly delivered request can stall. Test a way to obtain a fresh image on demand or re-encode the last valid capture while sharing is authorized. Invalidate cached pixels on display changes, permission loss and shutdown. Never depend on pointer movement for recovery.

## Two clocks race each other

A stream can repair missing bytes. A host can also encode a fresh independent picture. Compare time until the first correct presentation from the same starting event.

| Repair the chain | Restart the chain |
| --- | --- |
| Detect packet loss and retransmit missing bytes | Detect the gap and deliver a refresh request |
| Decode missing references and catch up | Obtain a capture and encode a restart picture |
| Present the newest decoded picture | Deliver, decode and present the restart picture |

At 60 Hz, a new presentation opportunity comes roughly every 16.7 ms with synchronized presentation. A decimal 1 MB restart picture takes at least 8 ms to serialize at 1 Gbit/s, or 80 ms at 100 Mbit/s. Those are link-rate examples. The encoder's 100 Mbps average target does not set the link speed.

A low round-trip time alone cannot predict repair time. In a burst, acknowledgments of later packets can reveal a gap quickly. If the last packet disappears, the sender may need a probe timeout. For illustration, the application-data formula with 2 ms smoothed RTT, 0.5 ms variation, 1 ms timer granularity and 25 ms maximum ACK delay yields 29 ms. That is a probe timer, neither a measured FreeAir value nor a promise of recovery by 29 ms. See [RFC 9002 §6](https://www.rfc-editor.org/rfc/rfc9002.html#section-6).

## A receiver policy to test

1. **Track the next required picture.** Assign IDs before dropping encoded output. Use wrap-aware comparisons within a bounded window. Keep separate records of received, decoded and displayed pictures.
2. **Wait briefly on evidence of a gap.** Start a local timer on incomplete reception or evidence of a missing picture. Duplicate arrivals must not extend the deadline. Account for the time a healthy large picture takes to arrive. Do not assume every 16.7 ms of silence means loss.
3. **Request a refresh without immediately abandoning repair.** Keep the last good image visible. If the missing reference becomes usable while a refresh is in flight, decode forward and present the latest picture. Bound catch-up work and memory. Datagrams only get late arrivals unless FreeAir explicitly implements retransmission.
4. **Switch on a usable restart.** A complete, newer IDR with matching configuration can bypass a gap. Validate it through the decoder before marking recovery successful. Ignore older arrivals after the switch. Cancel obsolete streams and release buffers. Cancellation cannot reclaim bandwidth already spent.
5. **Retry with a limit.** If the replacement fails, retry on a timer even without new traffic. Coalesce requests at the host. With the proposed 150 ms request spacing, a 250 ms target measured from the first request leaves just 100 ms after the second request. Detection delay reduces that budget when measuring from loss. Stop on session failure and handle reconnection separately.

## A smaller experiment than one stream per picture

Try one reliable unidirectional stream per independently decodable sequence, beginning at each IDR. Length-prefix pictures within it. Keep a reliable control stream separate. The receiver must read a new sequence even while the previous one is blocked. The sender must also be able to start that sequence despite an outstanding write on the old one.

This aligns transport ordering with the conservative assumption that each dependent picture needs its predecessors. An IDR on a new stream can bypass a stalled sequence. A five-second periodic interval alone is too long for a 250 ms recovery target, so retain explicit refresh requests. If the application needs to learn about a completely missing final picture before transport repair, test the same end-of-burst notice here too.

The trade-off is reduced visibility into later pictures in the same sequence. Per-picture streams expose those arrivals and permit finer cancellation. Neither layout isolates congestion or removes connection-level flow control.

## Reproduce the decision

Replay the same encoded sequence with the same link capacity and loss schedule. Compare datagrams, reliable streams per IDR sequence and reliable streams per picture. Include a no-loss baseline, a reordered fragment, middle loss, final-packet loss followed by silence, loss of the entire final picture, and a lost refresh. Also drop an encoded picture before sending to isolate application loss from network loss.

Measure receiver-local time from fault evidence to first correct presentation and count undetected stale screens separately. For silent loss, use an external test clock or a single-clock harness from the injected loss. Record median and p95 freeze duration, refreshes per minute, peak buffered bytes and retransmitted bytes. Verify the final Save status appears without further input. Favor the simplest layout that meets the latency and recovery goals under the same conditions.
