# 007 · Step 001C `fex` decoding & feature bitmask analysis

**Date:** 2026-12-13  
**Sender platform:** macOS 27.2.1 (`26B131`)  
**Receiver baseline:** `001C` candidate (`_airplay._tcp` only, persistent `deviceid`, `pi`, and `psi`, Go 1.26.6, close-only TCP `7000`) ([001c-system-pairing-id.md](../specs/001c-system-pairing-id.md)).  
**Identifier policy:** All hardware MACs, synthetic IDs, UUIDs, public keys, hostnames, and LAN IPs are redacted per [SECURITY.md](../SECURITY.md) and [docs/research/README.md](README.md).

---

## 1. Sources

1. **Mac unified logs** across the `001C` Control 1 → Candidate → Control 2 window (`17:58`–`18:50` local time), inspected across `APBonjourCache`, `APSLogUtils`, `APEndpoint`, and `CoreUtils:BonjourBrowser`:
   ```sh
   /usr/bin/log show --info --debug --style compact \
     --start "2026-12-13 17:58:45" --end "2026-12-13 18:50:00" \
     --predicate 'process == "AirPlayXPCHelper" AND (subsystem == "com.apple.airplay" OR subsystem == "com.apple.CoreUtils")'
   ```
2. **Step 001C results** recorded in [TESTING.md](../TESTING.md#step-001c--system-pairing-id).
3. **Live Bonjour TXT records** previously captured in [005 · Post-001A diagnostics](005-post-001a-diagnostics.md#33-_airplay_tcp-txt-comparison) for `[LG TV]`, `[macOS Receiver]`, and `[Audio Speaker]`.

---

## 2. Observations

### 2.1 Reversible `APBonjourCache` transition in `001C`
- **Control 1 (`17:58:52.499`, `psi` absent):** `APBonjourCache` logged `E ### Ignoring device found without pairing ID: <id>, '<test-pc>'`. Withdrawal logged at `18:31:11.417`.
- **Candidate (`18:31:38.538`, distinct UUIDv4 `psi` present):** `Bonjour PTR Add` and `Bonjour TXT Add` at `18:31:38.537` were followed 1 ms later by:
  ```text
  18:31:38.538 Df [airplay:APBonjourCache] Ignoring device found non-cacheable: <id>, '<test-pc>', gA
  ```
  Zero `Error` (`E`) events were logged for `<test-pc>` during arrival, `DiscoveryMode_DetailedDiscovery` (`18:31:45.488`–`18:31:53.511`), or withdrawal (`18:34:16.079`).
- **Control 2 (`18:34:47.567`, `psi` absent):** Reverted to `E ### Ignoring device found without pairing ID: <id>, '<test-pc>'`.
- Across all three runs, `AirPlayXPCHelper` logged no `APSLogUtils` parser errors for `<test-pc>`, no `Created APEndpoint-AP`, and no `HTTPClient` preselection requests to `<test-pc>:7000`. FreeAir did not appear in Screen Mirroring.

### 2.2 Decoding the trailing `gA` token in `APBonjourCache`
When `APBonjourCache` logs `Ignoring device found non-cacheable`, the third field is the device's extended feature bitvector in unpadded standard Base64 (matching the `fex` TXT format on `[macOS Receiver]`):

| Device | Advertised `features` | Advertised `fex` | Trailing token logged by `APBonjourCache` | Little-endian byte decoding |
| --- | --- | --- | --- | --- |
| `[macOS Receiver]` | `0x4A7FCFD5,0x38174FDE` | `1c9/St5PFzg2IYxA` | `1c9/St5PFzg2IYxA` | Bytes `0..3` = `D5 CF 7F 4A` (`0x4A7FCFD5`); bytes `4..7` = `DE 4F 17 38` (`0x38174FDE`); bytes `8..11` = `36 21 8C 40` |
| `FreeAir 001C` | `0x80,0x0` | *(absent)* | `gA` | `'g'` (`32` = `100000`) + `'A'` (`0` = `000000`) → byte `0` = `10000000` = **`0x80`** |

This confirms that even without an `fex` TXT key, `AirPlayXPCHelper` parses FreeAir's `features=0x80,0x0` into a 1-byte internal feature vector `[0x80]` (`gA`) and evaluates cacheability and endpoint eligibility against that bitset.

### 2.3 Bitwise comparison against working LAN receivers
Comparing `features` across the four receivers observed by `AirPlayXPCHelper` on this Mac:

| Receiver | Word 0 (`bits 0..31`) | Word 1 (`bits 32..63`) | `APBonjourCache` classification (with `psi`) | `APEndpoint` created? | Screen Mirroring visible? |
| --- | --- | --- | --- | --- | --- |
| `FreeAir 001C` | `0x00000080` | `0x00000000` | `non-cacheable` (`gA`) | **No** | **No** |
| `[LG TV]` | `0x007F8AD0` | `0x038BCB46` | `unpaired` (cacheable) | **Yes** (`AP` + `RC`) | **Yes** |
| `[macOS Receiver]` | `0x4A7FCFD5` | `0x38174FDE` | `non-cacheable` | *(self)* | *(Mirroring capable)* |
| `[Audio Speaker]` | `0x445F8A00` | `0x4001C340` | *(lacks `psi`)* | **Yes** (`AP` + `RC`) | No (audio-only) |

Key bitmask properties:
1. **3-way intersection across all working AirPlay 2 receivers (`[LG TV] & [macOS Receiver] & [Audio Speaker]`):**
   - **Word 0:** `0x005F8A00` — bits `9, 11, 15, 16, 17, 18, 19, 20, 22` (core audio/metadata/control capability bits).
   - **Word 1:** `0x00014340` — bits `38` (`0x40`, unified media control), `40` (`0x100`), `41` (`0x200`), `46` (`0x4000`, HomeKit pairing/access control), and **`48` (`0x10000`, CoreUtils pairing and encryption)**.
2. **2-way intersection across both Screen Mirroring targets (`[LG TV] & [macOS Receiver]`):**
   - **Word 0:** `0x007F8AD0` — every word-0 bit set on `[LG TV]` is also set on `[macOS Receiver]`, adding mirroring/display bits `4, 6, 7` (`0xD0`) and bit `21` (`0x200000`) to the 3-way baseline.
   - **MFi hardware bit 14 (`0x4000` in word 0) is `0` on `[LG TV]`**, confirming third-party Screen Mirroring visibility does not require claiming Apple MFi hardware authentication.
   - **Word 1:** `0x00034B46` — bits `33, 34, 38, 40, 41, 43, 46, 48, 49`.
3. **Cacheability bit difference (`[LG TV]` `unpaired` vs. `[macOS Receiver]` / `FreeAir` `non-cacheable`):**
   - `[LG TV]` and `[Audio Speaker]` both set **bit 47** (`0x00008000` in word 1, peer management), whereas `[macOS Receiver]` and `FreeAir 001C` leave bit 47 at `0`. `[LG TV]` additionally sets bits `51` (`0x00080000`, unified pair-setup), `55`, `56`, and `57` in `0x038BCB46`.

---

## 3. Hypotheses & Step 001D options

### Hypothesis 1 — `features=0x80,0x0` lacks mandatory AirPlay 2 pairing/transport bits
Advertising bit 7 (`0x80`) with all pairing, encryption, and media-control bits set to `0` declares a receiver with no supported authentication or session protocol. Updating `features` on top of the `001C` baseline (keeping the close-only TCP `7000` listener, so no unauthenticated session can start) tests two observable signals immediately:
- Whether `APBonjourCache` switches from `non-cacheable` (`gA`) to `unpaired` (if word 1 includes bit 47 / `[LG TV]`'s non-MFi word-1 mask `0x38BCB46`).
- Whether enabling AirPlay 2 pairing/mirroring feature bits either triggers `Created APEndpoint-AP` directly **or** causes `APSLogUtils` to log a specific `kNotFoundErr` identifying the next required companion TXT key (such as `pk`, `flags`, or `srcvers`).

### Hypothesis 2 — `APEndpoint` creation may `AND`-gate `features` with companion AirPlay 2 TXT fields
Every working `APEndpoint` observed on this LAN also advertises four companion properties absent (or legacy) in `001C`:
- `pk` — 32-byte Ed25519 public key (64 lowercase hex characters; generate/persist synthetically with Go stdlib `crypto/ed25519`, never copied from another device).
- `srcvers` — modern AirPlay 2 source version (e.g., `366.0` or `377.25.06`, vs. `1.0`) and `protovers=1.1`.
- `flags` — status flags (`0x4` on all working endpoints; `0x204` or `0x244` on both Screen Mirroring targets).
- Access/group defaults (`acl=0`, `gcgl=0`, `rsf=0x0`, `gid`).

If `APAdvertiserInfo` / `APEndpoint` requires `features` **AND** one or more of `{pk, flags, srcvers, protovers}`, a single-variable `features` update (`001D`) will isolate the `APBonjourCache` classification shift and any newly triggered `APSLogUtils` key-lookup error, after which a bracketed synthetic AirPlay 2 TXT candidate (`001E`) can establish the positive upper bound and bisect downward to the minimal required set.

---

## 4. Remaining questions

1. **Single-variable `features` test (`001D`):** Keeping `001C` (`deviceid`, `pi`, `psi`, `model=FreeAir1,1`, `srcvers=1.0`, `_airplay._tcp` only, close-only TCP `7000`) fixed and changing only `features` to a non-MFi Screen Mirroring mask (e.g. `0x7F8AD0,0x38BCB46` matching `[LG TV]`'s feature words, or the `[LG TV] ∩ [macOS Receiver]` intersection `0x7F8AD0,0x34B46`):
   - Does `APBonjourCache` change from `non-cacheable` to `unpaired`?
   - Does `APSLogUtils` log a missing companion field (e.g. `pk` or `flags`), or does `APEndpoint` create `APEndpoint-AP`?
2. **Bracket-and-bisect follow-up (if `features` alone produces no `APEndpoint` and no new error):** Does adding a synthetic per-user Ed25519 `pk`, `flags=0x204` (or `0x244`), `srcvers=377.25.06`, and `protovers=1.1` trigger `Created APEndpoint-AP`, Screen Mirroring visibility, or an `HTTPClient` `GET /info` connection attempt to `<test-pc>:7000`?
