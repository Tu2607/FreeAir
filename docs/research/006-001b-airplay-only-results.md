# 006 · Step 001B AirPlay-only experiment results

**Date:** 2026-12-13  
**Sender platform:** macOS 27.2.1 (`26B131`)  
**Builds compared:** `001A` B executable (Control: `_airplay._tcp` + `_raop._tcp`) vs. `001B` executable (Candidate: `_airplay._tcp` only), built with Go 1.26.6 for Windows AMD64 ([001b-airplay-only.md](../specs/001b-airplay-only.md)).  
**Identifier policy:** All hardware MACs, synthetic IDs, UUIDs, public keys, hostnames, and LAN IPs are redacted per [SECURITY.md](../SECURITY.md) and [docs/research/README.md](README.md).

---

## 1. Sources

1. **Mac unified logs** across the `16:36`–`17:04` local-time trial window:
   ```sh
   /usr/bin/log show --info --debug --style compact \
     --start "2026-12-13 16:36:00" --end "2026-12-13 17:04:00" \
     --predicate 'process == "AirPlayXPCHelper" AND (subsystem == "com.apple.airplay" OR subsystem == "com.apple.CoreUtils")'
   ```
   A separate unfiltered check of `process == "AirPlayXPCHelper"` and `process IN {"AirPlayXPCHelper", "ControlCenter"}` across the Candidate arrival and menu-open window (`16:40:26`–`16:40:42`) confirmed no additional receiver events were hidden by the subsystem filter.
2. **Live Bonjour lookup** (`dns-sd -t 2 -L "<test-pc>" _airplay._tcp local.`) at `16:45:56.914` during the Candidate run, confirming live `_airplay._tcp` resolution on TCP `7000` with the expected 5 TXT fields (`deviceid`, `features=0x80,0x0`, `model=FreeAir1,1`, `pi=<uuid4>`, `srcvers=1.0`).
3. **Operator menu checks** on macOS **Control Center → Screen Mirroring** during each run.

---

## 2. Observations

### 2.1 Control / Candidate / Control timeline

| Run | Mac log window | Bonjour events observed | RAOP `-6727` error (`APSLogUtils`) | `APBonjourCache` event on `_airplay._tcp` | `APEndpoint` created | Logged preselection request | Menu visible |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **Control 1** (`001A` B) | `16:36:57.666` → `16:39:58.249` | `_airplay._tcp` Add (`16:36:57.666`), `_raop._tcp` Add (`16:36:58.458`); menu open `16:37:11.778`–`16:37:19.232`; `_raop._tcp` Rmv (`16:39:58.123`), `_airplay._tcp` Rmv (`16:39:58.249`) | **Yes, twice** (`16:36:58.458` on RAOP TXT Add; `16:37:19.233` on browse mode switch) | `Ignoring device found without pairing ID` (`16:36:57.666`); `lost` (`16:39:58.249`) | **No** | None logged | **No** |
| **Candidate** (`001B`) | `16:40:26.666` → `16:50:24.106` | `_airplay._tcp` Add only (`16:40:26.666`), no `_raop._tcp`; menu open `16:40:32.450`–`16:40:41.164`; `_airplay._tcp` Rmv (`16:50:24.106`) | **None (0 occurrences)** across arrival, `DetailedDiscovery`, `PresenceScan`, and removal | `Ignoring device found without pairing ID` (`16:40:26.667`); `lost` (`16:50:24.106`) | **No** | None logged | **No** |
| **Control 2** (`001A` B) | `16:50:43.349` → *(post-trial)* | `_airplay._tcp` Add (`16:50:43.349`–`.350`), `_raop._tcp` Add (`16:50:44.141`–`.142`) | **Yes** (`16:50:44.142`, same ms as RAOP TXT Add) | `Ignoring device found without pairing ID` (`16:50:43.350`) | **No** | None logged | **No** |

### 2.2 Causal isolation of error `-6727` (`kNotFoundErr`)
- In both Control 1 (`16:36:58.458`) and Control 2 (`16:50:44.142`), `_APAdvertiserInfoAddRAOPData:2356` → `APAdvertiserInfoCreateWithDeviceTXTRecordDataAndDeviceName:521` → `APBrowserCreateAdvertiserInfoForDevice:75` → `browser_createAdvertiserInfoForDevice:2989` failed with `-6727/0xFFFFE5B9 kNotFoundErr` in the exact millisecond `_raop._tcp` TXT arrived.
- In Candidate (`16:40:26.666`–`16:50:24.106`), withholding `_raop._tcp` eliminated `-6727` completely across service arrival, opening Screen Mirroring (`SetDiscoveryMode: DiscoveryMode_DetailedDiscovery` seed 28 at `16:40:32.450`), closing Screen Mirroring (`DiscoveryMode_PresenceScan` seed 29 at `16:40:41.164`), and withdrawal (`16:50:24.106`).

### 2.3 Direct correlation showing `pi` does not clear `APBonjourCache`'s missing-pairing-ID message
- Unlike `001A` (where `CoreUtils:BonjourBrowser` events were not captured alongside `APBonjourCache`), the wider `001B` log predicate captured both lines back-to-back during Candidate while `dns-sd -L` independently confirmed `pi=<uuid4>` was live in `_airplay._tcp`:
  ```text
  16:40:26.666 I  [CoreUtils:BonjourBrowser] Bonjour PTR Add <test-pc>._airplay._tcp.local. on <if>
  16:40:26.666 I  [CoreUtils:BonjourBrowser] Bonjour TXT Add <test-pc>._airplay._tcp.local. on <if>
  16:40:26.667 E  [airplay:APBonjourCache] ### Ignoring device found without pairing ID: <id>, '<test-pc>'
  ```
- Comparing all four `_airplay._tcp` records observed on the LAN ([005 · Post-001A diagnostics](005-post-001a-diagnostics.md#33-_airplay_tcp-txt-comparison)), `APBonjourCache`'s `"without pairing ID"` log correlates 4-for-4 with the absence of **`psi`** (AirPlay 2 Pairing System Identifier), not `pi`:
  - `[LG TV]` (`pi=<colon-hex-6B>`, `psi` present) → `Ignoring device found unpaired`
  - `[macOS Receiver]` (`pi=<uuid4>`, `psi` present) → `Ignoring device found non-cacheable`
  - `[Audio Speaker]` (`pi=<colon-hex-6B>`, `psi` absent) → `### Ignoring device found without pairing ID`
  - `FreeAir 001B` (`pi=<uuid4>`, `psi` absent) → `### Ignoring device found without pairing ID`

### 2.4 No `APEndpoint` creation or logged preselection requests
- After `-6727` was cleared in Candidate, `AirPlayXPCHelper` logged no `APSLogUtils` errors for `<test-pc>`, created no `APEndpoint-AP` or `APEndpoint-RC`, and logged no `HTTPClient` / `APBrowserDeviceQueryManagerGetInfo` connection attempts to `<test-pc>:7000`. (An unrelated BLE-triggered `HTTPClientBTLE` timeout to `<other-lan-ip>:7000` appeared at `16:55:19`–`16:55:29`, matching the nearby Apple BLE `NearbyInfoV2` device noted in `005`.)
- Absence of Mac HTTP log lines does not by itself rule out raw socket probes outside `AirPlayXPCHelper`'s logged HTTP client, since FreeAir's Windows TCP listener currently closes accepted sockets without receiver-side logging.

---

## 3. Hypotheses

1. **Keep AirPlay-only (`001B`) as the discovery baseline:** Omitting the incomplete `_raop._tcp` stub deterministically removes `-6727` and aligns FreeAir's advertised service set with `[LG TV]` (`_airplay._tcp` only on TCP `7000`, no `_raop._tcp`), which macOS 27.2.1 lists in Screen Mirroring.
2. **Remaining pre-endpoint gate is inside `_airplay._tcp` TXT metadata:** With service topology matched to `[LG TV]` (`_airplay._tcp` only) and `-6727` gone, FreeAir's 5-field `_airplay._tcp` TXT (`deviceid`, `pi`, `features=0x80,0x0`, `model=FreeAir1,1`, `srcvers=1.0`) is silently skipped before `Created APEndpoint-AP`. The candidate `_airplay._tcp` properties shared by working `APEndpoint` receivers on this Mac ([005 §3.3](005-post-001a-diagnostics.md#33-_airplay_tcp-txt-comparison)) are:
   - **Protocol/version baseline:** `srcvers` >= `366.0` (e.g. `366.0` or `377.25.06` instead of `1.0`) and `protovers=1.1`.
   - **Status flags:** `flags` (`0x4` across all working endpoints; `0x204` across both Screen Mirroring receivers).
   - **Pairing/public-key metadata:** `pk` (32-byte Ed25519 public key as 64 lowercase hex characters via Go standard library `crypto/ed25519`) and `psi` (UUID, which also matches `APBonjourCache`'s pairing-ID presence check).
   - **Feature words (`features`):** Non-MFi Screen Mirroring capability bits beyond bit 7 alone (the two Screen Mirroring receivers on this LAN intersect on `0x7F8AD0` in word 0—with MFi bit 14 unset—and `0x34B46` in word 1, including CoreUtils pairing bit 48 `0x10000`).

---

## 4. Remaining questions

1. Which minimal `_airplay._tcp` TXT additions on top of `001B` cause `AirPlayXPCHelper` to emit `Created APEndpoint-AP` (and does adding `psi` simultaneously switch `APBonjourCache` from `"without pairing ID"` to `"unpaired"` like `[LG TV]`)?
2. Once `Created APEndpoint-AP` occurs, does `<test-pc>` appear immediately in **Control Center → Screen Mirroring**, or does macOS issue a preselection TCP `7000` request (such as `GET /info`) that requires either receiver-side connection logging to confirm or a Step 002/preflight response to list?
