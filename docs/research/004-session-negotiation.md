# 004 · Session negotiation

## What the implementation does

As of 2026-12-12, [FreeAir's listener](../../internal/discovery/run.go) accepts TCP connections and immediately closes them without reading data. Both advertisements point to the same configured port. A successful TCP connection would establish reachability only. Authentication, media negotiation and playback remain outside Step 001.

## Third-party observations

[UxPlay assigns both services the same endpoint](https://github.com/FDH2/UxPlay/blob/master/uxplay.cpp#L3141-L3149). Its [request handler](https://github.com/FDH2/UxPlay/blob/master/lib/raop_handlers.h#L32-L109) handles early information requests including a Bluetooth-specific case. Its [stream setup](https://github.com/FDH2/UxPlay/blob/master/lib/raop_handlers.h#L950-L967) returns a data port and a [separate receiver](https://github.com/FDH2/UxPlay/blob/master/lib/raop_rtp_mirror.c#L231-L263) accepts a TCP stream. These upstream master references were reviewed on 2026-12-12. The implementation illustrates one approach. It cannot establish whether macOS requires a reply before listing a Bonjour destination.

## Next experiment

1. Confirm that FreeAir is still running, its TCP listener matches the resolved address and port, and both services resolve on the Mac. Record the listener's owning process on Windows.
2. Observe only connection timing for that endpoint, without recording payloads. Compare idle time, opening the menu without selecting anything, and selecting the receiver if it appears. Repeat to distinguish background connections from menu activity.
3. Separately test TCP reachability from the Mac while the PC is awake. Mark that manual probe in the timeline so it cannot be mistaken for an AirPlay request.

| Result | Next investigation |
| --- | --- |
| Manual connection fails while the listener is confirmed active | Inspect binding, routing and effective firewall policy before changing rules. |
| Manual connection succeeds but no menu-related traffic appears | Prioritize the [metadata comparison](003-receiver-capabilities.md). Absence of observed traffic alone does not prove filtering. |
| Connection attempts occur before selection | Establish whether a protocol reply is needed. Review any proposed preflight handler before expanding Step 001. |
| Receiver appears and contact begins only on selection | Verify restart and withdrawal. Defer session handling to Step 002. |

No additional ports or firewall changes are proposed by this research.
