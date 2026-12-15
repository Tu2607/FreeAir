# Research

AirPlay discovery and pairing notes are archived on `legacy/airplay`. See the [archive instructions](../../README.md#airplay-archive) for the pair-setup findings. Record new MVP investigations here.

## Video transport

[Can FreeAir skip a late video frame?](quic-frame-recovery.md) follows one lost packet through QUIC delivery, HEVC decoding and presentation. It compares one video stream, a stream per picture and datagrams.

[When should FreeAir give up on a picture?](recovery-timing.md) compares repair and refresh, including the case where the desktop goes idle after a lost update.

[QUIC recovery baseline](quic-recovery-baseline.md) records the loopback measurements and timing recommendations for step 002.
