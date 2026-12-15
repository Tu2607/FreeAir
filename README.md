# FreeAir

FreeAir aims to mirror a Mac desktop to a Windows x64 PC over a trusted LAN at native resolution and low latency. The [MVP specification](docs/specs/freeair_spec.md) calls for a macOS host and a Windows client connected over QUIC. Both applications are planned. See the [roadmap](docs/ROADMAP.md) for verification milestones.

## Legacy AirPlay prototype

AirPlay 2 work stopped at [pair setup](docs/research/008-pairing-and-mfi.md). The instructions below apply only to the prototype.

The [001F discovery baseline](docs/TESTING.md#frozen-discovery-baseline--001f) appeared in macOS Screen Mirroring on the test LAN. It advertises 13 AirPlay TXT fields with RAOP disabled. It advertises the PC name and logs the requests a Mac sends when you select it, without pairing. Selecting it cannot start mirroring yet.

### Try discovery

Connect both devices to the same trusted LAN. Automatic selection requires a Private Windows network profile. Run the executable from PowerShell as a standard user.

```powershell
.\FreeAir.exe --verbose
```

On the Mac, open **Control Center → Screen Mirroring** and look for the Windows PC name. Press **Ctrl+C** in PowerShell to stop. The console confirms local registration. Only the Mac can confirm menu visibility.

If the PC has several eligible adapters, list them and use the index shown for the desired connection. For example, if the index is 7, run

```powershell
.\FreeAir.exe --list-interfaces
.\FreeAir.exe --interface 7 --name "Living Room TV" --port 7000
```

If Windows labels your trusted home LAN Public, check the index with `--list-interfaces` and opt in for this run only. For example, for adapter 5 run

```powershell
.\FreeAir.exe --interface 5 --allow-public --verbose
```

Local peers can discover the name, ID and endpoint. Avoid shared or untrusted networks. A change of profile stops discovery. Windows network settings remain unchanged.

Use `--help` for all options. No installation or automatic firewall edits. See [network scope](docs/NETWORKING.md) and [Windows and Mac checks](docs/TESTING.md) before changing firewall settings.

### Build the prototype from source

Build the 13-field discovery profile from the repository root on macOS with Go 1.26.6. No build tag is required.

```sh
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o dist/FreeAir.exe ./cmd/freeair
```

Copy just `dist/FreeAir.exe` to the PC. This executable cannot connect to the planned QUIC host.
