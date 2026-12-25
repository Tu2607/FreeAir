# FreeAir

FreeAir is a screen mirroring tool for coding and desktop work. A Mac host sends one display to a Windows x64 client over the local network. The first target is 1440p at 60 fps.

**Status** — A Mac streams to a real PC over the wired network at 1440p, and the stream continues when the Mac's monitor is switched to another device. Both machines have a small desktop app. Milestones 1–6 are complete, the last being the [desktop apps](docs/research/desktop-apps.md). See the [roadmap](docs/ROADMAP.md).

## Start here

| To understand | Read |
| --- | --- |
| Goals and scope | [Project](docs/PROJECT.md) |
| Setup, trust, protocol and playback | [Architecture](docs/ARCHITECTURE.md) |
| First-use risk and network exposure | [Security](docs/SECURITY.md) · [Networking](docs/NETWORKING.md) |
| What's next | [Roadmap](docs/ROADMAP.md) · [Step specifications](docs/specs/README.md) |
| Building and verifying each step | [Development](docs/DEVELOPMENT.md) · [Testing](docs/TESTING.md) |
| Why the design changed | [Decisions](docs/decisions/README.md) · [Research](docs/research/README.md) |

## Using the apps

There is no download yet. [Build both apps](docs/DEVELOPMENT.md#building-the-desktop-apps) first.

| | Mac: `FreeAir.app` | PC: `FreeAir.exe` |
| --- | --- | --- |
| Needs | macOS 27 on Apple silicon | Windows 10 or 11, 64-bit, and a graphics card that decodes 10-bit HEVC video |
| Tested on | Mac mini with M4 | Windows 11 with an Nvidia RTX 5070 Ti |
| Install first | Nothing | Nothing. Keep all the files of the zip in one folder. |

Both machines must be on the same private network. A wired one is recommended, because Wi-Fi has not been tested.

1. Open both apps. On the PC, enter the address that the Mac app shows, and use the same port on both.
2. Choose Pair on the Mac, then on the PC within 60 seconds. Compare the fingerprints on both screens before you say Yes.
3. Choose Start on the Mac. The first time, allow FreeAir under System Settings > Privacy & Security > Screen & System Audio Recording, then reopen it. macOS can also ask about the Keychain and the local network.
4. Choose Connect on the PC. Esc ends the session.

FreeAir runs without administrator rights. Only changing the Mac's [stand-in display](docs/ARCHITECTURE.md#stand-in-resolution) needs an administrator's name and password. Without them, the stand-in keeps the size that macOS chooses, which was 1920 × 1080 on the test Mac. macOS may also want an administrator to allow screen recording.

If the PC app says that a DLL is missing, unzip the whole folder again. The zip is expected to run without Visual Studio or its runtime, but this has [not been tested](docs/research/desktop-apps.md#not-checked).

## License

FreeAir is available under the [MIT License](LICENSE). FFmpeg and the Go libraries it uses keep their [own licenses](docs/DEVELOPMENT.md).

## AirPlay archive

The `legacy/airplay` branch preserves the old Windows receiver, tests, build instructions and research. To inspect the pairing blocker without switching branches, run

```sh
git show legacy/airplay:docs/research/008-pairing-and-mfi.md
```
