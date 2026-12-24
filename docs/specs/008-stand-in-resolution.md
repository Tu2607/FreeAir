# 008: Stand-in resolution

Status: approved on 2026-12-23. Implemented. The automated tests and all [hardware checks](../research/stand-in-resolution.md) have passed. Part of Milestone 5, after [007](007-display-switch.md).

## Objective

Let the user choose 1440p for the stand-in display that macOS creates when no monitor is connected. The [system-wide trial](../research/stand-in-resolution.md#system-wide-setting) showed that this works on the test Mac.

## Scope

- **Included:** a separate host command and manual instructions.
- **Not included:** other resolutions, restarting the Mac, and any change made while starting a stream.

## Commands

| Command | Action | Admin password |
| --- | --- | --- |
| `freeair-host --stand-in-resolution status` | Show the saved setting and the current display | No |
| `freeair-host --stand-in-resolution 1440p` | Set 2560 × 1440 | Yes |
| `freeair-host --stand-in-resolution reset` | Remove both settings, which restores the macOS default | Yes |

The option cannot be combined with any other. `reset` does not promise a size. The default is 1920 × 1080 on the tested system, and a later macOS version could choose another. There is no `1080p` choice.

### Status output

```text
Stand-in display configuration

Saved resolution:    2560 × 1440
Current display:     Dell U2717D
Current resolution:  2560 × 1440 @ 60 Hz
Scope:               System-wide
Stand-in active:     No
```

- Show the saved values without claiming that macOS is using them.
- Recognize the stand-in by its vendor and model (`756e6b6e/76697274`). Report "unknown" for anything that cannot be established reliably.
- Never use ScreenCaptureKit. Listing displays through it has interrupted a running stream.

## Design

The setting is two values, `DefaultVFBWide` and `DefaultVFBHigh`, in `/Library/Preferences/com.apple.windowserver.displays`. FreeAir recognizes two states: both absent, or both set for 1440p.

For `1440p` and `reset`, the host:

1. Reads the current values. If they are already right, it says so and stops.
2. Explains that the setting is undocumented, affects every user and may stop working after a macOS update.
3. Asks for confirmation.
4. Runs `/usr/bin/defaults` through `/usr/bin/sudo` with fixed arguments, changing only those two values.
5. Reads them back and says to restart the Mac. The successful trial included a restart. Whether it is required is unknown.

## Failure handling

| Problem | Result |
| --- | --- |
| Values that FreeAir would not have set, or only one value present | Show them and stop without changing anything |
| Confirmation or password refused | Stop without changing anything |
| The second change fails, for `1440p` or `reset` | Put the first value back and verify the result |
| Putting it back fails | Show exactly what remains and the commands to fix it |
| Values do not match after the change | Report failure and the current values |
| Command run as root | Refuse, and ask the user to run it normally |

Unknown values are never overwritten, so no backup copy is needed.

## Network exposure

None. The command never opens a network connection.

## Trade-offs

- **Security:** only `defaults` gets admin rights, never FreeAir itself. Streaming stays unprivileged.
- **Convenience:** one command and a restart. Without it, streaming still works at the macOS default size.
- **Performance:** a 1440p stand-in has more pixels to capture and encode than a 1080p one, but FreeAir creates no extra display.

## Work sequence

1. Add the command, using a replaceable runner so tests never change real settings.
2. Add the automated tests and the manual set, check and undo instructions.
3. Run the hardware checks, combined with those of 007.

## Automated tests

- Parsing, and rejecting combinations with other options
- Values absent, already set, partly set and unknown
- Refused confirmation and failed `sudo`
- A failed second change for `1440p` and `reset`, with the first value put back, and with that also failing
- A failed check after the change
- The exact commands run, with nothing else touched
- Starting a stream never reads or writes the setting

## Hardware checks

- `status` on the test Mac, where the trial values are already set, on both HDMI inputs
- `status` during a stream, which must not interrupt it
- `reset`, restart and switch: the stand-in uses the macOS default. This also provides the 1080p check for 007.
- `1440p`, restart and switch: the stand-in is 1440p
- All other values in the file are unchanged after each command

## Acceptance

- All the hardware checks pass.
- Streaming needs no administrator privileges and never changes the setting.
- The command needs no pairing or Keychain access.
- `status` needs no Screen Recording permission.
- Nothing keeps running in the background.
