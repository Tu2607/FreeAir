# FreeAir

FreeAir is a screen mirroring tool for coding and desktop work. A Mac host sends one display to a Windows x64 client over the local network. The first target is 1440p at 60 fps.

**Status** — Milestone 1 passed [protocol and QUIC loopback verification](docs/research/quic-transport-results.md). Milestone 2 is complete: the Mac host captures a display with hardware HEVC encoding and records it to a local file ([results](docs/research/macos-capture-encode.md#host-verification)). Milestone 3 is complete. The [Windows renderer smoke player](docs/research/windows-renderer.md) played all three Mac recordings at approximately 60 fps on Windows. Milestone 4 is complete: the Go client streams the Mac to a real PC over the wired network, with [one follow-up on client memory](docs/research/lan-streaming.md#follow-up).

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
