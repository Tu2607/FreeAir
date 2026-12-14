# FreeAir

A Windows x64 AirPlay receiver in development. The [001F discovery baseline](docs/TESTING.md#frozen-discovery-baseline--001f) appeared in macOS Screen Mirroring on the test LAN. It advertises 13 AirPlay TXT fields with RAOP disabled. It advertises the PC name and closes incoming connections immediately. Selecting it cannot start mirroring yet.

## Try discovery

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

## Build from source

Build the frozen discovery profile from the repository root on macOS with Go 1.26.6. Keep the tag because an untagged build still uses the earlier six-field record.

```sh
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -tags freeair_001f -o dist/FreeAir.exe ./cmd/freeair
```

Copy just `dist/FreeAir.exe` to the PC. See the [roadmap](docs/ROADMAP.md) for subsequent milestones.
