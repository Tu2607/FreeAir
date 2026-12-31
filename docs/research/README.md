# Research

AirPlay discovery and pairing notes are archived on `legacy/airplay`. See the [archive instructions](../../README.md#airplay-archive) for the pair-setup findings. Record new MVP investigations here.

## Native HEVC 4:4:4

See [picture quality and native HEVC 4:4:4](xf44.md) for the findings, decoder decision and [experiment index](xf44.md#experiment-index), from fullscreen sharpness and colour controls through Windows v18 and Mac v19.

## Video transport

[Can FreeAir skip a late video frame?](quic-frame-recovery.md) follows one lost packet through QUIC delivery, HEVC decoding and presentation. It compares one video stream, a stream per picture and datagrams.

[When should FreeAir give up on a picture?](recovery-timing.md) compares repair and refresh, including the case where the desktop goes idle after a lost update.

[QUIC recovery baseline](quic-recovery-baseline.md) records the loopback measurements and timing recommendations for step 002.

[QUIC transport results](quic-transport-results.md) replays the baseline loss cases against the step 002 code.

## macOS host

[macOS capture and encode probe](macos-capture-encode.md) records the step 003 hardware checks of ScreenCaptureKit and VideoToolbox, and the host verification results, including the reworded CPU criterion.

[Stand-in resolution](stand-in-resolution.md) explains how the display that macOS creates without a monitor can run at 1440p, and records the hardware checks of step 008.

## Windows playback

[Windows renderer verification](windows-renderer.md) records the Milestone 3 hardware results and [verification carried into Milestone 4](windows-renderer.md#milestone-3-closeout).

## LAN streaming

[LAN streaming validation](lan-streaming.md) records the Milestone 4 automated and hardware results.

[Desktop apps](desktop-apps.md) records the checks of both apps for step 009, including repeated sessions, a hidden Mac app and the bitrate choices.

[Display switching](display-switching.md) records how the stream survives an HDMI switch, with recovery times and client memory for step 007, including a three-hour run.
