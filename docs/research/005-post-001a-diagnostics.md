# 005 · Post-001A unified log & Bonjour TXT diagnostics

**Date:** 2026-12-13  
**Sender platform:** macOS 27.2.1 (`26B131`)  
**Receiver baseline:** FreeAir working tree (`Step 001A`, Go 1.26.6, Windows AMD64 cross-build target)  
**Identifier policy:** All hardware MACs, synthetic IDs, UUIDs, serial numbers, public keys, hostnames, and LAN IPs are redacted per [SECURITY.md](../SECURITY.md) and [docs/research/README.md](README.md).

Widening macOS unified log inspection from `category == "APBonjourCache"` to the full `AirPlayXPCHelper` process (`com.apple.airplay` and `com.apple.CoreUtils`) exposed a deterministic `-6727` (`kNotFoundErr`) failure in `_APAdvertiserInfoAddRAOPData` every time FreeAir's `_raop._tcp` TXT record arrives, preventing `APEndpoint` creation completely.

---

## 1. Sources & commands used

1. **Historical unified log inspection on the Mac sender** across the `001A` A1 → B → A2 trial window (`13:30`–`15:35` local time):
   ```sh
   /usr/bin/log show --info --debug --style compact \
     --start "2026-12-13 13:30:00" --end "2026-12-13 15:35:00" \
     --predicate 'process == "AirPlayXPCHelper" AND (subsystem == "com.apple.airplay" OR subsystem == "com.apple.CoreUtils")'
   ```
2. **Live Bonjour browse and TXT lookup** (`dns-sd -t 2 -B` and `dns-sd -t 2 -L`) on the same LAN comparing three working receivers observed by `AirPlayXPCHelper`:
   - **`[LG TV]`** — Third-party TV receiver; visible in macOS **Screen Mirroring**.
   - **`[macOS Receiver]`** — Built-in macOS AirPlay Receiver; supports **Screen Mirroring** and audio.
   - **`[Audio Speaker]`** — Third-party AirPlay 2 smart speaker (ecobee); audio-only receiver (not a display target, but creates valid `APEndpoint` objects in `AirPlayXPCHelper`).

---

## 2. Observations from `AirPlayXPCHelper` unified logs

### 2.1 `APBonjourCache` does not gate `APEndpoint` creation for unpaired receivers
In the full `AirPlayXPCHelper` log stream, `APBonjourCache` logs an ignore notice for **every** unpaired receiver on the LAN, yet `APEndpoint` still creates endpoints (`APEndpoint-AP` and `APEndpoint-RC`) within 1 ms for working devices:

| Device | `APBonjourCache` event | `APSLogUtils` error | `APEndpoint` outcome (same millisecond) |
| --- | --- | --- | --- |
| `[LG TV]` | `Ignoring device found unpaired` | None | `Created APEndpoint-AP` + `Created APEndpoint-RC` |
| `[Audio Speaker]` | `### Ignoring device found without pairing ID` | None | `Created APEndpoint-AP` + `Created APEndpoint-RC` |
| `FreeAir` (`A1` / `A2`, no `pi`) | `### Ignoring device found without pairing ID` | `-6727 kNotFoundErr` | **No `APEndpoint` created** |
| `FreeAir` (`B`, UUIDv4 `pi`) | *(No missing-`pi` error on fresh browse)* | `-6727 kNotFoundErr` | **No `APEndpoint` created** |

*(Note: `[Audio Speaker]` advertises a colon-separated MAC in `_airplay._tcp` `pi` and omits `pi` in `_raop._tcp`, which triggers the `APBonjourCache` log line on the `_raop._tcp` browser thread without blocking `APEndpoint` creation. Retaining FreeAir's lowercase UUIDv4 `pi` from [001a-receiver-eligibility.md](../specs/001a-receiver-eligibility.md) remains clean and matches `[macOS Receiver]`.)*

### 2.2 Hard failure `-6727 (kNotFoundErr)` on FreeAir's `_raop._tcp` TXT record
Because [run.go](../../internal/discovery/run.go) registers `_airplay._tcp` and `_raop._tcp` sequentially, the Mac receives them ~770 ms apart. To the exact millisecond that FreeAir's `_raop._tcp` TXT record arrives (observed at `13:31:51.282`, `15:00:25.394`, `15:04:17.844` during Run `B`, `15:12:56.772` during Run `A2`, and `15:27:00.033`):

```text
15:12:56.001 I  [CoreUtils:BonjourBrowser] Bonjour PTR Add <test-pc>._airplay._tcp.local. on <if>
15:12:56.002 I  [CoreUtils:BonjourBrowser] Bonjour TXT Add <test-pc>._airplay._tcp.local. on <if>
...
15:12:56.771 I  [CoreUtils:BonjourBrowser] Bonjour PTR Add <ID>@<test-pc>._raop._tcp.local. on <if>
15:12:56.772 I  [CoreUtils:BonjourBrowser] Bonjour TXT Add <ID>@<test-pc>._raop._tcp.local. on <if>
15:12:56.772 E  [airplay:APSLogUtils] _APAdvertiserInfoAddRAOPData:2356: got error -6727/0xFFFFE5B9 kNotFoundErr
15:12:56.772 E  [airplay:APSLogUtils] APAdvertiserInfoCreateWithDeviceTXTRecordDataAndDeviceName:521: got error -6727/0xFFFFE5B9 kNotFoundErr
15:12:56.772 E  [airplay:APSLogUtils] APBrowserCreateAdvertiserInfoForDevice:75: got error -6727/0xFFFFE5B9 kNotFoundErr
15:12:56.772 E  [airplay:APSLogUtils] browser_createAdvertiserInfoForDevice:2989: got error -6727/0xFFFFE5B9 kNotFoundErr
```

### 2.3 Behavior during the 770 ms `_airplay._tcp`-only window and TCP activity
- Between `15:12:56.002` (`_airplay._tcp` TXT arrival) and `15:12:56.772` (`_raop._tcp` TXT arrival), `AirPlayXPCHelper` logged neither an `APSLogUtils` error nor `Created APEndpoint-AP`.
- Across the entire `13:30`–`15:35` window, `AirPlayXPCHelper` made **zero TCP connections** to `<test-pc>:7000`. (Unrelated `HTTPClientBTLE` / `APBrowserDeviceQueryManagerGetInfo` timeouts to `<other-lan-ip>:7000` in the same window were cross-checked against `bluetoothd` and confirmed to come from a nearby Apple BLE `NearbyInfoV2` advertisement, not Bonjour discovery of `<test-pc>`.)

---

## 3. Live Bonjour comparison across LAN receivers

### 3.1 Service publication matrix
A fresh `dns-sd -B` scan for both `_airplay._tcp` and `_raop._tcp` confirmed:

| Receiver | `_airplay._tcp` published? | `_raop._tcp` published? | Creates `APEndpoint`? | Visible in Screen Mirroring? |
| --- | --- | --- | --- | --- |
| **`[LG TV]`** | **Yes** (`7000`) | **No** (confirmed absent) | Yes (`AP` + `RC`) | **Yes** |
| **`[macOS Receiver]`** | **Yes** (`7000`) | **Yes** (`7000`) | *(self / non-cacheable)* | *(Screen Mirroring capable)* |
| **`[Audio Speaker]`** | **Yes** (`7000`) | **Yes** (`7000`) | Yes (`AP` + `RC`) | No (audio-only features) |
| **`FreeAir 001A`** | **Yes** (`7000`) | **Yes** (`7000`, 4-key stub) | **No** (`-6727` abort) | **No** |

`[LG TV]` publishes **no `_raop._tcp` record at all**, yet `AirPlayXPCHelper` creates both `APEndpoint-AP` and `APEndpoint-RC` for it and macOS lists it in Screen Mirroring. Conversely, publishing an incomplete 4-key `_raop._tcp` record causes `_APAdvertiserInfoAddRAOPData` to fail with `kNotFoundErr`.

### 3.2 `_raop._tcp` TXT comparison (why FreeAir triggers `-6727`)
Both devices on the LAN that publish `_raop._tcp` without triggering `_APAdvertiserInfoAddRAOPData` `-6727` include 11+ standard RAOP keys and omit `txtvers`:

| Key | `[macOS Receiver]` | `[Audio Speaker]` | `FreeAir 001A` ([records.go](../../internal/discovery/records.go)) |
| --- | --- | --- | --- |
| `cn` (audio codecs) | `0,1,2,3` | `0,1` | **Absent** |
| `da` (digest auth flag) | `true` | `true` | **Absent** |
| `et` (encryption types) | `0,3,5` | `0,4` | **Absent** |
| `ft` (feature words) | `0x4A7FCFD5,0x38174FDE` | `0x445F8A00,0x4001C340` | `0x80` *(single word)* |
| `md` (metadata types) | `0,1,2` | `0,1,2` | **Absent** |
| `am` (model) | `<MacModel>` | `<SpeakerModel>` | `FreeAir1,1` |
| `pk` (32-byte public key) | `<64-hex-chars>` | `<64-hex-chars>` | **Absent** |
| `sf` (status flags) | `0x204` | `0x4` | **Absent** |
| `tp` (transport) | `UDP` | `UDP` | **Absent** |
| `vn` (RAOP version) | `65537` | `65537` | **Absent** |
| `vs` (source version) | `1005.13.5` | `366.0` | `1.0` |
| `vv` / `fv` | `vv=0` | `fv=<firmware>` | **Absent** |
| `txtvers` | *(absent)* | *(absent)* | `1` |

### 3.3 `_airplay._tcp` TXT comparison
Comparing the two Screen Mirroring-capable receivers (`[LG TV]` and `[macOS Receiver]`), the audio-only receiver (`[Audio Speaker]`), and `FreeAir 001A`:

| Key | `[LG TV]` (Mirroring) | `[macOS Receiver]` (Mirroring) | `[Audio Speaker]` (Audio only) | `FreeAir 001A` |
| --- | --- | --- | --- | --- |
| `deviceid` | `<colon-hex-6B>` | `<colon-hex-6B>` | `<colon-hex-6B>` | `<colon-hex-6B>` |
| `pi` | `<colon-hex-6B>` | `<uuid4>` | `<colon-hex-6B>` | `<uuid4>` |
| `features` | `0x7F8AD0,0x38BCB46` | `0x4A7FCFD5,0x38174FDE` | `0x445F8A00,0x4001C340` | `0x80,0x0` |
| `flags` | `0x244` | `0x204` | `0x4` | **Absent** |
| `srcvers` | `377.25.06` | `1005.13.5` | `366.0` | `1.0` |
| `protovers` | `1.1` | `1.1` | `1.1` | **Absent** |
| `pk` | `<64-hex-chars>` | `<64-hex-chars>` | `<64-hex-chars>` | **Absent** |
| `acl` | `0` | `0` | `0` | **Absent** |
| `rsf` | `0x3` | `0x8` | `0x0` | **Absent** |
| `gcgl` | `0` | `0` | `0` | **Absent** |
| `gid` | `<uuid-format>` | `<uuid4>` | `<colon-hex-6B>` | **Absent** |
| `psi` | `<uuid-format>` | `<uuid>` | *(absent)* | **Absent** |
| `model` | `<TVModel>` | `<MacModel>` | `<SpeakerModel>` | `FreeAir1,1` |
| `fv` | `<firmware>` | *(absent)* | `<firmware>` | **Absent** |
| `fex` | *(absent)* | `<base64-flags>` | `<base64-flags>` | **Absent** |
| `act` / `at` / `igl` | *(absent)* | `2` / `4` / `0` | *(absent)* | **Absent** |
| `manufacturer` / `serialNumber` | Present | *(absent)* | Present | **Absent** |

**Bitwise comparison of `features` and `flags` across the two Screen Mirroring targets:**
- **Word 0 intersection (`0x007F8AD0 & 0x4A7FCFD5`):** `0x007F8AD0` — bits `4, 6, 7, 9, 11, 15, 16..22` are set on **both** `[LG TV]` and `[macOS Receiver]`. Notably:
  - Bits `4, 6, 7` (`0xD0`, including bit 7 Screen Mirroring) and bit `21` (`0x200000`) are set on both mirroring targets and `0` on `[Audio Speaker]`.
  - Bit `14` (`0x4000`, legacy MFi hardware FairPlay flag) is **`0` on `[LG TV]`**, confirming third-party mirroring visibility does not require claiming MFi hardware bit 14.
- **Word 1 intersection (`0x038BCB46 & 0x38174FDE`):** `0x00034B46` — bits `33, 34, 38, 40, 41, 43, 46, 48, 49` (which includes CoreUtils pairing/encryption capability bits such as bit 48 = `0x10000` in word 1).
- **`flags` intersection (`0x244 & 0x204`):** `0x204` (`0x4` is present on all three endpoints; `0x200` is additionally set on both Screen Mirroring targets).

---

## 4. Hypotheses & recommended next checks (`001B`)

### Hypotheses
1. **Primary blocker (confirmed by error log):** Publishing a 4-key `_raop._tcp` stub actively aborts `browser_createAdvertiserInfoForDevice` via `_APAdvertiserInfoAddRAOPData` (`-6727 kNotFoundErr`). Removing `_raop._tcp` in discovery/video-only steps (matching `[LG TV]`)—or supplying a complete RAOP TXT key set—is required before `AirPlayXPCHelper` can construct an `APEndpoint`.
2. **Secondary eligibility gates in `_airplay._tcp`:** Even without `_raop._tcp` aborting, `FreeAir`'s minimal `_airplay._tcp` TXT (`features=0x80,0x0`, `srcvers=1.0`, no `flags`/`protovers`/`pk`) lacks fields present on every working `APEndpoint` observed on macOS 27.2.1:
   - A modern AirPlay 2 `srcvers` (e.g., `366.0` or `377.25.06` vs `1.0`) and `protovers=1.1`.
   - `flags` (e.g., `0x4` or `0x204`).
   - `pk` (32-byte Ed25519 public key hex, which can be generated/persisted with Go standard library `crypto/ed25519` and reused in Step 002 pairing).
   - Required capability bits in `features` beyond bit 7 alone (without claiming MFi bit 14 or unsupported DRM).
3. **Possible post-`APEndpoint` gate (open until tested):** Once `Created APEndpoint-AP` appears in `AirPlayXPCHelper`, macOS will either list FreeAir immediately in Screen Mirroring or issue an HTTP/RTSP `GET /info` preflight to TCP `7000` (which currently hits immediate `c.Close()` in [run.go](../../internal/discovery/run.go)).

### Recommended isolation order & log command
1. **Decide `_raop._tcp` strategy first:** Under FreeAir's *"Simplicity is best"* rule ([AGENTS.md](../../AGENTS.md)), dropping `_raop._tcp` for Step 001 (mirroring `[LG TV]`) is simpler than advertising unimplemented RAOP audio codecs/transports, halves Windows DNS-SD registrations, removes the 50-byte RAOP name limit, and eliminates `_APAdvertiserInfoAddRAOPData` `-6727` directly. Test whether `_airplay._tcp`-only with `001A` fields still suppresses `Created APEndpoint-AP`, then vary `_airplay._tcp` capability fields (`srcvers`/`protovers`/`flags`/`pk`/`features`) in controlled steps.
2. **Add `--verbose` accept timestamp logging on TCP `7000`** (logging connection occurrence/timing only, reading zero bytes) so Windows console output immediately shows if clearing `APEndpoint` triggers a preflight TCP connection from macOS.
3. **Use the full AirPlay subsystem predicate on macOS during all future trials** so `APSLogUtils` errors, `APEndpoint` creation, and `HTTPClient` preflight attempts are all visible in real time:
   ```sh
   /usr/bin/log stream --info --style compact \
     --predicate 'process == "AirPlayXPCHelper" AND (subsystem == "com.apple.airplay" OR subsystem == "com.apple.CoreUtils")'
   ```
