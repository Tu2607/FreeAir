# Can FreeAir skip a late video frame?

Imagine the Windows client has just displayed frame 101. Frame 102 is missing a few bytes. Every byte of frame 103 has reached the PC. Should the client throw away 102?

**If 103 can be decoded without 102, skip ahead. If 103 needs 102, recovering the missing bytes may be the fastest way to show 103.** QUIC determines when the application can read the bytes. HEVC determines which pictures the decoder needs. FreeAir chooses what to show.

This note compares alternatives. The subsequent [MVP decision](../decisions/README.md#one-reliable-quic-stream-per-gop) uses one reliable stream per GOP. The examples below are illustrative, not benchmark results.

## What QUIC fixed

Head-of-line blocking occurs when something ready to use has to wait behind an earlier item. Consider several downloads sharing one TCP connection. TCP delivers one ordered sequence of bytes. A gap in the first download can hide bytes belonging to a second download, even when that second download is intact.

QUIC gives each reliable stream its own sequence of byte offsets. It can deliver bytes from stream B while stream A has a gap. Within stream A, a normal ordered read still stops at the gap. That's the scope of the improvement described in [RFC 9000 §13](https://www.rfc-editor.org/rfc/rfc9000.html#section-13).

Three units are easy to confuse here.

| Unit | What it contains |
| --- | --- |
| Video frame | One encoded picture, potentially hundreds of packets long |
| QUIC STREAM frame | A range of bytes identified by stream ID and offset |
| QUIC packet | One or more QUIC frames, potentially from different streams |

A packet carrying parts of both A and B can leave gaps in both. Streams also share bandwidth, congestion control and connection-level flow control. Independent ordering doesn't give each frame its own network connection.

## Follow one missing packet

Suppose the middle of picture 102 is lost. Letters represent chunks of encoded video. Assume all the chunks of 103 arrive separately from the lost packet.

```text
                              Time →
One video stream      [102a] [ gap ] [102c] [103a] [103b]
Ordered read          [102a] ↑ stops here until the gap is filled

One stream per picture
  Stream  3           [102a] [ gap ] [102c]                 waiting
  Stream  7                                 [103a] [103b]   readable

Video datagrams       [102a] [lost ] [102c] [103a] [103b]
FreeAir's buffer      102 incomplete         103 complete
```

**One video stream.** QUIC retransmits the missing byte range in a new packet. Once it arrives, the reader can advance through 103. A separate control stream can still carry commands. Giving 102 a length prefix tells the reader how many bytes to skip, but the ordered stream still has to deliver those bytes.

**One stream per picture.** QUIC can repair 102 while FreeAir reads 103. Each stream ends after one picture. FreeAir still needs a bounded frame size, frame ID and timing information. The Mac is the QUIC server, so its first unidirectional stream IDs are 3, 7, 11 and so on. The client-initiated equivalents are 2, 6, 10. These IDs identify streams, independently of video frame numbering. See [RFC 9000 §2.1](https://www.rfc-editor.org/rfc/rfc9000.html#section-2.1).

**Video datagrams.** QUIC uses acknowledgments for loss detection and congestion control but does not retransmit the lost video. FreeAir must group fragments, detect missing pictures and decide when to stop waiting. An acknowledgment doesn't establish that the decoder received a complete picture. See [RFC 9221 §5](https://www.rfc-editor.org/rfc/rfc9221.html#section-5).

## Why a complete picture can still be unusable

Imagine a window moving across the desktop. The encoder can describe part of the new image by referring to a region of a previously decoded image, moving it and applying a correction. If that reference image is missing, the correction alone cannot reconstruct the intended pixels.

Here are two possible reference chains. An arrow means the picture on the right uses the one on the left.

```text
A.  101 ──→ 102 ──→ 103          103 needs 102
B.  101 ──→ 102      103 (IDR)   103 starts a fresh chain
```

In A, if 102 arrives soon enough, decode 102 and 103 in order, then **present only 103**. The user never has to see 102. In B, discard 102 and decode the complete IDR immediately with its required codec configuration. An IDR is an instantaneous decoding refresh picture. It provides a clean restart point. See [HEVC terminology in RFC 7798](https://www.rfc-editor.org/rfc/rfc7798.html#section-3.1).

A P-picture can refer to an older picture instead of its immediate predecessor. Disabling B-frames doesn't guarantee a simple chain. FreeAir's proposed header doesn't list reference dependencies. A conservative receiver treats a confirmed gap as a broken chain until a usable IDR arrives. This can discard some usable pictures, but avoids implementing an HEVC dependency parser.

## How long should we wait?

At 60 fps, new pictures are about 16.7 ms apart. Suppose we notice a gap at time zero and the next picture is already buffered.

| Illustrative outcome | Client action |
| --- | --- |
| Missing bytes arrive 3 ms later, within budget | Decode both pictures and present the latest one. |
| A complete IDR arrives 1 ms later | Skip the older work immediately. |
| The deadline passes without a usable reference | Keep the last good image, abandon dependent pictures and request an IDR. |
| The replacement IDR also loses a fragment | Retry the request at a bounded rate until recovery or session timeout. |

A reliable `REQUEST_IDR` delivers a request while the stream remains healthy. It cannot guarantee that the resulting picture reaches the decoder. Recovery also needs to work when the desktop stops changing. Waiting for the next mouse movement could leave the viewer frozen.

Measure deadlines using the client's local monotonic clock. A Mac capture timestamp and a Windows clock reading have different origins. Subtracting them directly won't yield network latency.

## What a stream-per-picture experiment should test

A receiver that accepts a stream, reads it to completion and only then accepts another has recreated the very queue it wanted to avoid. Use bounded concurrent reads, cap total buffered bytes and stop waiting for obsolete streams. In [quic-go](https://quic-go.net/docs/quic/streams/), `CancelRead` asks the sender to stop. Bytes already in flight still cost bandwidth. Opening the next stream can also stall when the peer's stream limit is reached.

Compare the three layouts with the same recorded video and network conditions. First delay one fragment without dropping it. Then lose a fragment, a whole picture and a replacement IDR in separate runs. Repeat with a burst of loss. Record when each picture becomes readable, decodable and visible. Measure time frozen, age of the displayed image, bytes retransmitted, keyframe requests and peak buffer memory.

The deciding question is how quickly the viewer sees a **current, correct image**. If 103 becomes readable earlier but still waits for 102 to decode, independent delivery alone has bought us no visible improvement.
