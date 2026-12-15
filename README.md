# FreeAir

FreeAir aims to mirror a Mac desktop to a Windows x64 PC over a trusted LAN at native resolution and low latency. The [MVP specification](docs/specs/freeair_spec.md) calls for a macOS host and a Windows client connected over QUIC. Both applications are planned. See the [roadmap](docs/ROADMAP.md) for verification milestones.

This branch contains the Go module and design documents. There are no runnable binaries yet. Start with the [development guide](docs/DEVELOPMENT.md) and [implementation specifications](docs/specs/README.md).

## AirPlay archive

The `legacy/airplay` branch preserves the old Windows receiver, tests, build instructions and research. To inspect the pairing blocker without switching branches, run

```sh
git show legacy/airplay:docs/research/008-pairing-and-mfi.md
```
