# 007: Display-switch recovery

Status: approved on 2026-12-23. Implemented, with the automated tests passing. A [first run on the real HDMI switch](../research/lan-streaming.md#display-switch-recovery) passed. The remaining hardware checks are pending. Part of Milestone 5, followed by [008](008-stand-in-resolution.md).

## Objective

When the Mac's main display is disconnected or restored, the stream continues by itself in the same client. The [display switch results](../research/lan-streaming.md#switching-the-monitor-to-another-device) describe the problem.

## Scope

- **Included:** streaming sessions that follow the main display (`--display 0`, the default).
- **Not included:** recordings, a fixed `--display`, recovery across sleep or lock, and the case where capture stops without an error.
- **Unchanged:** the protocol, client, renderer, command options and dependencies.

## Design

1. Capture stops because its display is gone. The connection stays open.
2. The host closes the old capture and looks up the new main display, retrying until the recovery deadline.
3. It starts a new capture and waits for the first full picture (IDR).
4. It sends the next `SESSION_CONFIG` together with that picture.
5. The client keeps showing its last picture until the new one arrives.

`internal/capture` reports a lost display as its own error type. The recovery itself goes in `cmd/host/source.go`. The protocol, sender and client already accept a new configuration during a session. Only automated tests have covered that so far.

### Main display only

With `--display 0`, capture only a display that is identified as the current main display. Today index 0 is the first display in the list, which could be another screen if none is recognized as main. This rule applies to every session:

- When a session starts, fail with a clear error if there is no main display.
- During recovery, keep retrying until the deadline.

### Recovery deadline

One 10-second deadline runs from the first loss until the replacement IDR is ready. It covers closing the old capture, display lookup and retries, encoder setup, the wait for the IDR and any further display changes in that time. A display change after a successful recovery gets a new deadline.

Native macOS calls cannot be interrupted. If one is stuck, the session still ends at the deadline. Cleanup finishes in the background and new viewers are refused as busy until then, as they are today.

## When to recover

All three must be true:

1. The session follows the main display.
2. macOS reports by error code that the capture source is gone. Never use the localized text.
3. A fresh lookup confirms that the captured display no longer exists.

| Event | Result |
| --- | --- |
| Main display disconnected or restored | Recover |
| Display chosen with `--display` disconnected | End session |
| Screen Recording permission removed | End session |
| Hardware encoder failure | End session |
| Pairing removed, even during recovery | End session within the existing 1-second limit |
| Mac locked when the display changes | End session |
| Sleep, or lock without a display change | Same as today |
| No working main display before the deadline | End session |

Except when the host itself is stopped, it keeps listening after a session ends.

## Session continuity

- Frame IDs stay consecutive across capture restarts.
- Timestamps keep increasing from the start of the session.
- The negotiated frame rate and bitrate stay the same.
- `ConfigID` goes up by exactly one per successful switch. Failed attempts do not use a number.
- New video starts with an IDR containing fresh parameter sets.
- Statistics and refresh requests never reach a closed capture.

## Network exposure

None added.

## Trade-offs

- **Security:** same paired viewer, encryption and main-display rule. Pairing checks continue during recovery. Recovery across lock is left out because it needs its own security decision.
- **Convenience:** no client restart after a switch.
- **Performance:** a short freeze per switch. The client rebuilds its decoder each time, so its memory is measured.

## Work sequence

1. Log the macOS error code during one switch each way, and check that a locked screen can be detected reliably. If either check fails, stop and revise this spec.
2. Add the main-display rule, the lost-display error and the recovery.
3. Add the automated tests and update the docs.
4. Run the hardware checks, combined with those of 008.

## Automated tests

- Same-size and different-size switches
- Retry then success, and the deadline
- A second display loss during recovery, which must not extend the deadline
- A display list without a main display, at session start and during recovery
- A native call that outlasts the deadline
- Every "End session" row in the table
- Every session continuity rule
- Each old capture closed exactly once, with the race detector on

## Hardware checks

- One session of about 3 hours with the monitor on another device, and at least three switches each way. Sample client memory every 5 seconds.
- A short separate run that samples client memory about four times a second around one switch each way. Tell brief peaks from memory that stays allocated. Windows' graphics memory counters may not keep up, so record the rate achieved.
- Starting the stream while the monitor is already on the other device
- Two quick switches in a row
- Recovery with the original 1080p stand-in: 2560 × 1440, then 1920 × 1080, then 2560 × 1440 in the same session
- Size and position of windows that are not maximized

## Acceptance

- The same client runs through every switch in the long session.
- The picture returns within 2 seconds of a normal HDMI switch. Ten seconds is the hard limit.
- With the 1440p stand-in, the stream stays at 1440p, with about 60 fps in motion and no growing delay.
- With the 1080p stand-in, both size changes work within one session.
- Client memory levels off. If it does not, the cause is found before Milestone 5 closes. This also settles the [Milestone 4 follow-up](../research/lan-streaming.md#follow-up).
- Window changes are recorded. macOS controls them, so they do not block acceptance.
