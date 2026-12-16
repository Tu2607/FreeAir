# 003 — macOS capture and hardware encode

## Scope and work sequence

Capture one Mac display with ScreenCaptureKit, encode it with hardware HEVC Main10 4:2:0 without B-frames and write a local Annex-B recording. Follow the [macOS host](../ARCHITECTURE.md#macos-host) and [bounded latency](../ARCHITECTURE.md#bounded-latency) design. Networking, pairing, Keychain storage and the `transport.Source` adapter belong to Milestone 4.

1. **Hardware probe.** `tools/capture-probe/probe.m` checks the following on the test Mac:
   - `x420` capture into Main10;
   - low-latency rate control with HEVC Main10;
   - `DataRateLimits` in both low-latency and standard real-time modes;
   - IDR (not CRA) sync frames with `AllowOpenGOP` off;
   - whether `MaxKeyFrameInterval` is honoured;
   - capture at physical pixels rather than logical points;
   - `scalesToFit` downscaling without cropping;
   - whether holding one capture buffer affects capture;
   - idle re-encode latency of the held buffer, and whether its timestamp is accepted after capture timestamps;
   - sample buffer contiguity;
   - IDR sizes and encode time at 100 Mbps.

   Done: see the [probe results](../research/macos-capture-encode.md). This specification includes the resulting changes.
2. **Portable Go:** Annex-B conversion, option and resolution checks, and the bounded hand-off.
3. **Native bridge:** the Objective-C capture and encode code and the cgo callback.
4. **`cmd/host`** recording mode.
5. **Darwin integration tests.**
6. **Documentation.**

```text
internal/capture/
  capture.go          # Options, Frame, Display, validation, output size
  annexb.go           # length-prefixed → Annex-B conversion into a pooled buffer
  capture_darwin.go   # cgo bridge and exported callback
  capture_darwin.h
  capture_darwin.m    # ScreenCaptureKit + VideoToolbox
  capture_stub.go     # !darwin: unsupported
cmd/host/main.go
tools/capture-probe/probe.m
```

## Interfaces

```go
type Options struct {
    Display     int // index from Displays; 0 is the main display
    Height      int // 0 = native; otherwise 1080 or 720
    FPS         int
    BitrateMbps int
}
type Display struct { Index int; ID uint32; Width, Height int; Main bool }
type Frame struct { Payload []byte; PTSMicros uint64; IDR bool } // plus an unexported release

func Displays() ([]Display, error)
func Start(Options) (*Capturer, error)
func (c *Capturer) Size() (width, height int)
func (c *Capturer) Next(ctx context.Context) (Frame, error) // first frame is an IDR
func (c *Capturer) Refresh()                                  // coalesced; works while idle
func (f Frame) Release()
func (c *Capturer) Close() error
```

The consumer assigns frame IDs. Payloads come from a pool, and the consumer owns each one until it calls `Release`. This matches the `Sender.Send` release contract, so the Milestone 4 adapter stays thin. In Milestone 4 the host will announce its active resolution during negotiation.

## Capture and encoding

- **Display selection.** Index 0 is the main display. Other displays follow in ScreenCaptureKit order. `--list-displays` prints index, display ID, physical pixel size and which one is main.
- **Output size.** Every output is limited to 2560 × 1440, matching the `pkg/proto` negotiation limits.
  - `native` (the default) uses the physical pixel size from `CGDisplayCopyDisplayMode` with `scalesToFit = NO`. It rejects displays over the limit with an error suggesting `--resolution 1080p` or `720p`.
  - `1080p` and `720p` set the output height. The width follows the display's aspect ratio, rounded to an even number. Use `scalesToFit = YES` so ScreenCaptureKit scales the whole display on the GPU instead of cropping it.
  - Reject computed widths over 2560, for example 3840 × 1080 from a 32:9 display, with a clear error.
  - Never scale up, and never scale down unless the user asks. A display already at the requested height is captured natively.
  - 4K output is future work.
- **Capture.** Use `x420`, a BT.709 matrix and colour space, a minimum frame interval of three quarters of the frame period (12.5 ms at 60 fps), a queue depth of 4 and a visible cursor. Keep the buffers' `CGColorSpace` attachment. VideoToolbox then converts every frame (about 2.8 ms at 1440p), but removing the attachment made the encoded picture brighter than the screen ([colour transfer](../research/macos-capture-encode.md#colour-transfer-and-encoder-settings)). An interval of exactly 1/fps captured only about 58 fps at 60 Hz, while 1/120 s and zero reached 60 ([capture pacing](../research/macos-capture-encode.md#capture-pacing)). Confirm 60 fps with the host statistics. Accept only frames whose status is `Complete`.
- **Encoder.**
  - Hardware HEVC is required: Main10 at automatic level, real-time mode, no frame reordering, the expected frame rate and the average bitrate.
  - Set BT.709 primaries, transfer function and matrix, so the stream declares BT.709 limited range.
  - Use low-latency rate control. On the test Mac it cut the average encode time at 1440p from 29 ms to 12 ms ([probe results](../research/macos-capture-encode.md)).
  - Do not set `AllowOpenGOP` or `DataRateLimits` in low-latency mode. The first is rejected as unsupported and the second can't be read back. Sync frames were IDRs without the open-GOP setting.
  - Rely on `RequireHardwareAcceleratedVideoEncoder` for the hardware guarantee: session creation fails without a hardware encoder. Low-latency sessions don't report the hardware flag.
  - Set a 5 s keyframe interval on the encoder (`MaxKeyFrameIntervalDuration` and `MaxKeyFrameInterval`). Both modes honoured it in the probe. An idle desktop needs no periodic refresh, so there is no Go timer.
- **Annex-B conversion.** The cgo callback runs while the encoded sample buffer is still valid. It passes the sample bytes, the NAL length size from the format description and, for keyframes, the parameter sets (VPS, SPS, PPS) to a portable Go function. That function converts them into one pooled Go buffer in a single copy, putting the parameter sets first and replacing each length prefix with a start code. Sample buffers were always contiguous in the probe. If one is not, Objective-C first copies it into a reusable scratch buffer. Every IDR must pass `proto.IsGOPStart`.
- **Timestamps** count microseconds from the first captured frame on the host clock and strictly increase, including for refresh frames.

## Limits, refresh and failure handling

- **Bounded hand-off.**
  - One pending capture slot: a newer capture replaces one that hasn't been encoded yet.
  - At most 2 frames in the encoder.
  - At most 2 encoded frames waiting for the consumer.
  - If the output queue overflows, drop the frame, mark the chain broken and trigger `Refresh()` as soon as the queue has room (at once if it already has). That re-encodes the held latest capture as an IDR, so the update isn't lost even when the desktop goes idle right after it, and a stalled consumer doesn't cause a stream of discarded IDRs.
  - Never discard the latest desktop update.
- **Idle refresh.** Hold the latest complete capture buffer. `Refresh()` and overflow recovery re-encode it as a forced IDR with the current host time. Release the held buffer when a newer capture replaces it and on `Close`.
- **Encoder skips.** A frame VideoToolbox skips is treated as an overflow, because it may be a refresh or the last update before idle.
- **Frame size.** Payloads are capped at `proto.MaxPictureBytes` (8 MiB), checked before any copy, including a non-contiguous sample's copy into the reusable scratch buffer. An oversized dependent frame is treated as an overflow. An oversized IDR stops with an error suggesting a lower bitrate.
- **Startup checks.** Check Screen Recording permission first. If it's missing, request it and exit with instructions. The permission belongs to the terminal app that runs the host. Also fail with a clear error when:
  - there are zero displays;
  - the hardware encoder is unavailable;
  - the output size is unsupported.

  Never fall back to software encoding or to another format.
- **Stopping.** If capture stops because of a display change, sleep, lock or lost permission, stop with a clear error and release everything. Live reconfiguration under a new configuration ID is part of Milestone 4.

## Command line

```text
freeair-host --dump-h265 out.h265 [--display 0] [--resolution native|1080p|720p]
             [--fps 60] [--bitrate 100] [--duration 0] [--list-displays]
```

- `--fps` accepts 1–60.
- `--bitrate` accepts 1–200 Mbps.
- `--duration 0` runs until Ctrl-C.
- Without `--dump-h265` or `--list-displays`, exit with a message that streaming arrives in Milestone 4.
- Print statistics to stderr once a second: fps, Mbps, encode ms, IDRs and drops.
- Add no codec, chroma or software-encoder flags until a later step needs them.

## Platform support

Tested on macOS 27 (Apple M4) only. The documentation claims support only for tested versions.

## Security, convenience and performance

- **Security:** there is no network listener and no dependency beyond Apple frameworks. Recordings contain the screen, so:
  - create them owner-only (0600);
  - refuse to overwrite an existing file;
  - keep the existing `*.h265` ignore rule.

  Check lengths coming from VideoToolbox before copying, fuzz the Annex-B converter and never log frame contents.
- **Convenience:** native resolution needs no options. Displays that are too large get an actionable error. `--list-displays` avoids guessing.
- **Performance:** pixels stay on the GPU until they are encoded. Only compressed bytes cross into Go, with one copy into pooled buffers. Holding the last capture costs one surface of about 11 MiB at 1440p 10-bit, counted in the [memory budget](../ARCHITECTURE.md#memory-budget).
- **Trade-off:** 1080p and 720p reduce bitrate and decode load but blur text. They are explicit choices and never automatic.

## Tests

- **Portable** (`go test -race ./...`):
  - Annex-B conversion with 1-, 2- and 4-byte length prefixes, truncated, zero-length and oversized inputs, and parameter-set prefixing;
  - a fuzz target checking that output is either rejected or valid Annex-B no larger than the cap;
  - output size for 16:9, 16:10, 32:9, over-ceiling and smaller-than-requested displays;
  - option bounds;
  - hand-off behaviour with a fake encoder: newest capture wins, overflow triggers an immediate refresh of the held capture, refresh requests coalesce;
  - `pkg/proto` accepts temporal-layer NAL units.
- **Darwin integration**, gated by `FREEAIR_CAPTURE=1` and run by the user because it needs Screen Recording permission:
  - a 5 s encode in which every IDR passes `IsGOPStart`;
  - a `Refresh()` while idle produces an IDR from the held buffer within 100 ms;
  - the encoder inserts an IDR about every 5 s during motion;
  - `Close` releases resources with frames still in flight.

## Acceptance

The [Milestone 2 checklist](../TESTING.md#milestone-checklist), with these results recorded:

1. `go build -o freeair-host ./cmd/host` produces no clang or cgo warnings. `go vet ./...`, `go test -race ./...` and the Windows cross-build pass.
2. The user runs `./freeair-host --dump-h265 test.h265 --duration 5s`, then:
   ```sh
   ffprobe -v error -select_streams v:0 -show_entries stream=codec_name,profile,pix_fmt,width,height,has_b_frames,color_primaries,color_transfer,color_space,color_range test.h265
   ffprobe -v error -show_entries frame=pict_type,key_frame -of csv test.h265 | sort | uniq -c
   ```
   Expected: `hevc`, `Main 10`, `yuv420p10le`, native 2560×1440, `has_b_frames=0`, BT.709 tv range and no B frames. The recording plays in `ffplay`.
3. Repeat with `--resolution 1080p` and `720p`. Check the dimensions and that the whole desktop is visible, not cropped.
4. The idle refresh integration test passes.
5. **Hardware encoding.** The session requires the hardware encoder. During continuous motion at 1440p60, `freeair-host` stays under 25% of one core in `top` (%CPU, where 100% is one core), sampled with `top -l 30 -s 1 -pid <pid>`. Software HEVC encoding at this rate would need several cores. The system's encoder and capture processes are not counted; Milestone 4 sets the host's CPU budget including networking. Peak memory is recorded. This item originally read "Total CPU stays under 10%", which did not state its unit; the [host verification](../research/macos-capture-encode.md#cpu-criterion-conflict) explains the change.
6. Documentation is updated:
   - the architecture's macOS host and CLI sections and the `PROJECT.md` MVP bullet for the resolution option;
   - the Milestone 2 commands in TESTING;
   - the cgo build notes and tested platform in DEVELOPMENT;
   - the ROADMAP and README status.
