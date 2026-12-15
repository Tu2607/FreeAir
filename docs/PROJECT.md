# Project overview

FreeAir’s [MVP](specs/freeair_spec.md) mirrors one macOS display to one Windows x64 PC over a trusted LAN. Run `freeair-host` on the Mac and connect `freeair-client` on Windows to its address. The goal is hardware-accelerated video at native pixel dimensions and 60 fps or better.

Version 1 covers video only. Audio and input forwarding are optional future work. See the [roadmap](ROADMAP.md) for the four verification milestones.

The [AirPlay 2 prototype](research/008-pairing-and-mfi.md) reached the native Screen Mirroring menu but stalled at pair setup. The MVP requires software on both machines.
