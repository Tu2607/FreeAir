# 009: Desktop apps

Status: approved on 2026-12-24, with the bitrate choice added later that day. Implemented and accepted on 2026-12-25 after its [hardware checks](../research/desktop-apps.md). Three points were [accepted without a check](../research/desktop-apps.md#not-checked): a PC without Visual Studio, a standard Mac account and the delay in the apps. This is the only step of Milestone 6.

## Objective

Use FreeAir every day on both machines without Terminal or PowerShell.

## Scope

- **Included:** a small window on each machine, saved settings, pairing dialogs, the stand-in display choice on the Mac and portable packaging.
- **Not included:** tray or menu bar icons, finding the Mac automatically, starting at login, a display picker, other stand-in sizes, dark mode on Windows, code signing, older macOS versions and published downloads.

The first version is for the project's two test machines. Others can build it from source.

## Windows

```text
Mac: FreeAir.app                    PC: FreeAir.exe
Address  [192.168.1.50 ▾]           Mac address  [192.168.1.50]
Port     [50000]                    Port         [50000]
[ Start ]   [ Pair… ]               Buffer       [ 1 frame ▾ ]
Status: PC connected, 1440p         Bitrate      [ 100 Mbps ▾ ]
Stand-in display  [ 1440p ▾ ]       [x] Fullscreen on connect
                                    [ Connect ]   [ Pair… ]
                                    Status: ready
```

### Port

- Each window has its own port field, starting at 50000. The last port used is remembered.
- Accept 1024 to 65535. Lower ports can need administrator rights, which the apps never have.
- Both machines must use the same port. If the PC cannot connect, the message says to check the address and port on the Mac.
- Changing the port does not need a new pairing. It can be changed only while the host is stopped or the PC is not connected.

### Mac

- The address list shows only this Mac's private addresses.
- Start and Stop control the host. Pairing and stand-in changes are available only while it is stopped.
- Closing the window stops the host. If a PC is connected, the app asks first.
- Streaming continues at full speed while the app is in the background or hidden.

### PC

- Buffer offers 0, 1 (default) or 2 frames. Fullscreen on connect starts switched on.
- Bitrate offers 25, 50 or 100 (default) Mbps for a slow or busy network. It takes effect at the next connection. The Mac app sends at most 100 Mbps.
- Enter connects. The window stays visible with a way to cancel until the first picture, then hides.
- Esc ends the stream, as it does now. The window returns after every session and shows the reason if it failed.

### Pairing

- Keep the [enrollment rules](../ARCHITECTURE.md#enrollment): 60 seconds, one candidate and approval on both machines.
- Show the device's name, address and both fingerprints. Mark the name as chosen by the device and not verified. No is the default button.
- If a device is already paired, ask before forgetting it. Never replace a pairing silently.

### Settings

Save the address, port, buffer, bitrate and fullscreen choices in the existing FreeAir folder of the current user. The file holds no keys or passwords. The stand-in choice is not saved there, because macOS holds it.

## Design

| Part | Choice |
| --- | --- |
| Mac window | Go with a small AppKit window in Objective-C. It follows the system's dark mode without extra work. |
| PC window | Go with Win32 controls, still cross-built on the Mac with `CGO_ENABLED=0` |
| New dependencies | None |
| Streaming, pairing and credential storage | Reused without changes |
| Command-line programs | Kept for testing and diagnosis |

Qt and Fyne would need a C toolchain for Windows, and Qt would add large libraries. Gio would avoid the toolchain but adds a dependency and does not look native. The two windows share too little to justify any of them.

### Packaging

- **Mac:** one `FreeAir.app`. It uses only libraries that come with macOS.
- **Windows:** a zip with `FreeAir.exe`, `win_renderer.dll`, the three FFmpeg DLLs and their licence notices. Use the LGPL FFmpeg kit.
- Build the Microsoft C++ runtime into `win_renderer.dll`, so the zip does not depend on an installed runtime.
- `FreeAir.exe` is built for the Windows GUI subsystem, so no console window appears. `freeair-client.exe` stays a console program.
- Settings and pairing stay in the user's account, so the folder can be moved or replaced.

### Administrator rights

Changing the stand-in display setting, or undoing a half-finished change, is the **only** action that may ask for administrator rights.

- Ask only after the user confirms that change, and only for that one command. Reading the setting needs no extra rights.
- Neither app ever runs as administrator. Install no helper or background service, and never save the password or keep the rights for later.
- The PC app never asks for administrator rights.
- If anything else turns out to need them, such as a firewall rule or a low port, show an error or instructions instead. Do not ask for the rights.

### Stand-in display

Offer 1440p and the macOS default, following the rules of [008](008-stand-in-resolution.md):

1. Read the saved values. Show unknown values and never overwrite them.
2. Explain that the setting is undocumented and affects every user, then ask for confirmation.
3. Let macOS ask for the administrator password. FreeAir never sees it.
4. Run one fixed command, with no text from the user in it, that changes only the two known values.
5. Read the values back. Tell the user to keep the monitor connected and restart before switching HDMI.

macOS asks for the password through AppleScript's `do shell script … with administrator privileges`, in a separate `osascript` process with an empty environment. This runs a shell as root, which is broader than the current `sudo` with `defaults`. The [trial](../research/stand-in-resolution.md#asking-for-the-password-in-the-app) found it acceptable under the [rule above](#administrator-rights): the command is fixed, macOS asks every time and nothing of FreeAir keeps running. macOS keeps its own helper for these requests idle in the background.

### Notes from the current code

- `run`, `pair`, `stream` and `explain` are in package main under `cmd/client`. The host's equivalents are in `cmd/host`. Share or move them instead of copying.
- Several errors tell the user to run a command: `explain` in `cmd/client/stream.go`, and `sessionResult` and `pairError` in `cmd/host/stream.go`. The apps need their own wording.
- `transport.Prompt` is a callback, so a dialog can replace the terminal prompt. `describe` in `internal/pairing/prompt.go` shows how to quote and shorten the name.
- `internal/clientwin` allows one stream window at a time and calls `PostQuitMessage` when it is destroyed. The launcher needs its own window state and must start its message loop again afterwards.
- The renderer DLL stays loaded until the process exits. Until now each session had its own process, so repeated sessions in one process are new.
- The host does nothing today to stop macOS from slowing down a background app. Check this and prevent it while hosting.
- Both AppKit and Win32 windows need the main thread.
- Never list displays through ScreenCaptureKit during a stream. It can [freeze the picture](../research/display-switching.md#before-the-change).

## Network exposure

Nothing new. The host listens on the chosen private address and UDP port only after Start or Pair. Neither app connects or listens when it opens.

## Failure handling

| Problem | Result |
| --- | --- |
| Cannot connect, Mac busy or not paired | A plain message that says what to do, without commands |
| Pairing refused or timed out | Nothing is saved |
| Screen Recording not allowed | Say where to turn it on |
| Keychain access denied | The host does not start and nothing changes |
| Address or port unavailable | Show the reason and stay stopped |
| Renderer DLL missing | Name the missing file |
| Password prompt cancelled | Nothing changes |
| Stand-in setting half changed | Show what was saved and offer to undo it |
| Settings file missing or damaged | Use the defaults |

## Trade-offs

- **Security:** the pairing and network rules stay the same. The Mac app adds an administrator prompt for the stand-in setting only, limited to one fixed command.
- **Convenience:** no commands for everyday use. macOS may ask for Screen Recording and Keychain access again after a rebuild, because the app is not signed with a developer certificate. It may also ask for Local Network access. This has not been checked.
- **Performance:** the streaming path does not change.

## Work sequence

1. Rerun the Windows tests and the Mac capture tests on current `main`. Neither has been run since the last small client cleanup.
2. Try the administrator prompt on its own. If it is not safe, stop and revise this specification.
3. Build the PC app and the zip, then the Mac app.
4. Add the automated tests.
5. Check both apps on the real machines. Then update the project scope, roadmap, architecture, security, development and testing documents.

## Automated tests

- Settings: defaults, saving, damaged files and values out of range
- Port: the limits, text that is not a number, and a port already in use
- Every known session and pairing error has a message without a command in it
- Pairing: No by default, closing the dialog refuses, and an existing pairing is never replaced without a yes
- Stand-in: the exact command, unknown values, a cancelled prompt, a half change and a failed check
- The address list contains only private addresses
- Only the stand-in change and its undo can reach the code that asks for administrator rights
- The command-line options still work as before

## Hardware checks

- Pair, stream, stop, reconnect and pair again using only the apps
- Change the port on both machines and reconnect without pairing again
- Each buffer, bitrate and fullscreen choice takes effect and is remembered after a restart of the app
- The stream runs at 60 fps with the Mac app hidden for at least 10 minutes
- An HDMI switch during a session started from the app
- 20 connects in a row in one run of the PC app
- Change the stand-in setting in both directions and cancel the password prompt once. No restart is needed, because the [checks of 008](../research/stand-in-resolution.md) already showed that both settings survive one.
- Run the zip on Windows without Visual Studio or its runtime installed

## Acceptance

- All the automated and hardware checks pass.
- The 20 connects leave no stuck session and no steady growth in memory.
- Frame rate and delay match the command-line programs.
- Pairing, streaming and every other setting work from a standard user account without an administrator prompt from FreeAir.
- Neither app runs as administrator, and nothing of FreeAir keeps running after it closes.
