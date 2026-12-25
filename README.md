# FreeAir

FreeAir is a screen mirroring tool for coding and desktop work. A Mac host sends one display to a Windows x64 client over the local network. The first target is 1440p at 60 fps.

**Status** — A Mac streams to a real PC over the wired network at 1440p, and the stream continues when the Mac's monitor is switched to another device. Milestones 1–5 are complete, the last being [display switching](docs/research/display-switching.md). See the [roadmap](docs/ROADMAP.md).

## Start here

| To understand | Read |
| --- | --- |
| Goals and scope | [Project](docs/PROJECT.md) |
| Setup, trust, protocol and playback | [Architecture](docs/ARCHITECTURE.md) |
| First-use risk and network exposure | [Security](docs/SECURITY.md) · [Networking](docs/NETWORKING.md) |
| What's next | [Roadmap](docs/ROADMAP.md) · [Step specifications](docs/specs/README.md) |
| Building and verifying each step | [Development](docs/DEVELOPMENT.md) · [Testing](docs/TESTING.md) |
| Why the design changed | [Decisions](docs/decisions/README.md) · [Research](docs/research/README.md) |

## License

FreeAir is available under the [MIT License](LICENSE). FFmpeg and the Go libraries it uses keep their [own licenses](docs/DEVELOPMENT.md).

## AirPlay archive

The `legacy/airplay` branch preserves the old Windows receiver, tests, build instructions and research. To inspect the pairing blocker without switching branches, run

```sh
git show legacy/airplay:docs/research/008-pairing-and-mfi.md
```
