# FreeAir

FreeAir is a planned screen mirroring tool for coding and desktop work. A Mac host sends one display to a Windows x64 client over the local network. The first target is 1440p at 60 fps.

**Status** — Milestone 1 begins with a [loopback QUIC recovery experiment](docs/specs/001-quic-recovery-baseline.md). The host and client have yet to be implemented. Commands in the design describe planned behavior.

## Start here

| To understand | Read |
| --- | --- |
| Goals and scope | [Project](docs/PROJECT.md) |
| Setup, trust, protocol and playback | [Architecture](docs/ARCHITECTURE.md) |
| First-use risk and network exposure | [Security](docs/SECURITY.md) · [Networking](docs/NETWORKING.md) |
| What's next | [Roadmap](docs/ROADMAP.md) · [Step specifications](docs/specs/README.md) |
| Building and verifying each step | [Development](docs/DEVELOPMENT.md) · [Testing](docs/TESTING.md) |
| Why the design changed | [Decisions](docs/decisions/README.md) · [Research](docs/research/README.md) |

## AirPlay archive

The `legacy/airplay` branch preserves the old Windows receiver, tests, build instructions and research. To inspect the pairing blocker without switching branches, run

```sh
git show legacy/airplay:docs/research/008-pairing-and-mfi.md
```
