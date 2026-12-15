# Step 002 — Connection setup and sender authorization

**Status** — Approved 2026-12-14, including the receiver key change. **Blocked on the 001F advertisement:** live tests showed the Mac requires MFi authentication in pair-setup M4 ([research 008](../research/008-pairing-and-mfi.md)). Stages 1 to 3 are built, and the code-based SRP exchange was accepted by the Mac. The next direction depends on the FairPlay question below.

## Objective

A Mac that the PC owner has approved establishes an authenticated, encrypted control session on TCP 7000. Unapproved senders cannot get past pairing. The first connection from a Mac requires a 4-digit code shown on the PC. Later connections from that Mac verify without a code. Media setup, FairPlay and streaming remain out of scope.

## Evidence

In the [001F selection attempt](../TESTING.md#001f-selection-attempt--2026-12-13) the Mac connected over IPv4 to TCP 7000, logged `PairVerify client M1` and `CombinedGetInfoWithPairing: yes`, and wrote 283 header bytes and a 40-byte body before the close-only listener dropped it. The advertised record sets feature bits 38 (CoreUtils pairing and encryption), 43 (system pairing), 46 (HomeKit pairing and access control) and 48 (transient pairing), and status flags `0x244`, which include bit 9, OneTimePairingRequired ([openairplay features](https://openairplay.github.io/airplay-spec/features.html), [status flags](https://openairplay.github.io/airplay-spec/status_flags.html)). This suggests HomeKit-style pairing (TLV8 over HTTP-style requests) rather than the legacy plist pairing. The exact request path, the 40-byte M1 layout and whether `GET /info` precedes pairing are unconfirmed. Stage 1 below confirms them before any cryptography is built.

## Trust model

- **Pairing (once per Mac).** Pair-setup with a PIN, following the HomeKit Accessory Protocol pair-setup flow (SRP-6a, 3072-bit group, SHA-512, username `Pair-Setup`). FreeAir generates a fresh 4-digit PIN from `crypto/rand` for each attempt and prints it in the console. On success FreeAir stores the Mac's pairing identifier and Ed25519 long-term public key.
- **Verification (every connection).** Pair-verify with X25519 and Ed25519. A sender whose identifier and key are not in the trust store is rejected with an authentication error and the connection closes.
- **Transient pairing** (fixed code `3939`) is refused. It authenticates nobody and would bypass the requirement in [SECURITY.md](../SECURITY.md).
- **Revocation.** `--forget-senders` clears the trust store and exits. Deleting the file has the same effect.

## Architecture

New portable package `internal/session`, tested on macOS:

| File | Responsibility |
| --- | --- |
| `request.go` | Bounded reader and writer for RTSP/1.0 and HTTP/1.1 style requests on one connection. Echoes `CSeq`. No `net/http`, because the same connection switches to encrypted framing. |
| `tlv8.go` | TLV8 encode and decode with fragment joining and size limits. |
| `srp.go` | SRP-6a server for the RFC 5054 3072-bit group with SHA-512, on `math/big`. |
| `pairing.go` | Pair-setup M1–M6 and pair-verify M1–M4 state machines. HKDF-SHA-512 from `crypto/hkdf`, X25519 from `crypto/ecdh`, Ed25519 from `crypto/ed25519`. |
| `channel.go` | Encrypted framing after verify: 2-byte little-endian length as associated data, ChaCha20-Poly1305, 64-bit counter nonces, keys from HKDF with `Control-Salt` and `Control-Read/Write-Encryption-Key`. |
| `info.go` | Minimal binary plist encoder and the `GET /info` reply. |
| `trust.go` | Trust store of paired Macs. |
| `server.go` | Per-connection handler, session limits and timeouts. |

Windows-only `keystore_windows.go` protects the receiver's Ed25519 private key with DPAPI (`CryptProtectData`, current user scope, via `golang.org/x/sys/windows`). A portable fallback exists only for tests.

`discovery.Run` gains a connection handler parameter in place of its immediate close. Discovery, adapter safeguards and profile monitoring are unchanged.

## Receiver identity change

The advertised `pk` currently has no private key, so it cannot sign pair-verify. Step 002 replaces `discovery-public-key` with a DPAPI-protected `receiver-key` file holding an Ed25519 seed. The advertised `pk` becomes its public key. This changes one value in the frozen 001F record, keeping its format. Stage 2 re-checks Screen Mirroring visibility with the new key before pairing work continues. `deviceid`, `pi`, `psi` and `gid` stay unchanged. Which identifier the Mac expects in pair-setup M5/M6 (`pi` or `deviceid`) is confirmed from Mac logs during Stage 3.

## Requests handled

| Request | Before verify | After verify |
| --- | --- | --- |
| `GET /info` | Plist containing only values already public in the TXT record | Same, plus any field the Mac needs that Stage 1 identifies |
| `POST /pair-pin-start` | Generate and print a PIN | — |
| `POST /pair-setup` | PIN pairing only | — |
| `POST /pair-verify` | Trusted senders only | — |
| Anything else (`fp-setup`, `SETUP`, ...) | 403, close | Log method and path, reply 501, keep session until the Mac closes |

## Network exposure

No new ports. TCP 7000 on the selected IPv4 address now reads requests from LAN peers instead of closing immediately. This is the main new attack surface, so every input is bounded:

- Request line and headers at most 8 KiB, body at most 64 KiB, encrypted frame at most 1024 bytes of plaintext (the framing limit). Larger input closes the connection before allocation.
- At most 4 concurrent connections. One pairing attempt and one verified session at a time. Others get the HomeKit Busy error or close.
- Handshake deadline of 10 seconds per request, 120 seconds for the PIN entry gap between pair-setup M1 and M3, 60 seconds idle after verify.
- After 5 wrong PINs, pair-setup returns the HomeKit backoff error for 60 seconds. A new PIN is generated per attempt so a failed guess reveals nothing about the next.
- Logs show method, path, status, timing and the sender address. They never contain keys, SRP values, TLV payloads or decrypted bodies. The PIN appears only in the console prompt meant for the owner.

[NETWORKING.md](../NETWORKING.md) is updated with the new listener behaviour, trust store and identity files.

## Dependencies

Add `golang.org/x/crypto` (BSD-3-Clause, Go project) for `chacha20poly1305`. The standard library has no public ChaCha20-Poly1305. Everything else is standard library or the existing `golang.org/x/sys`. No CGO.

SRP-6a has no maintained library in the standard library or `x/crypto`, so it is implemented on `math/big` (about 100 lines) and tested against the RFC 5054 test vectors adapted to SHA-512 and against an independent client in tests. `math/big` exponentiation is not guaranteed constant-time. The exposure is limited because each PIN is single-use and attempts are rate-limited. This is a documented trade-off.

## Failure handling

Any parse error, oversized input, unexpected state, failed proof, failed signature or failed decryption closes that connection, zeroes session keys and releases its slot. It never stops discovery. Trust-store or key-store corruption stops startup before binding, like the existing identity files. Shutdown closes all sessions before withdrawing the advertisement.

## Work sequence and live gates

1. **Observe.** Replace the immediate close with a handler that reads up to 16 requests per connection within the limits and prints each one's method, path, protocol, header names, `CSeq`, `Content-Type`, `Content-Length`, `User-Agent`, `X-Apple-HKP` and `Connection` values, and the body format with TLV item types and lengths only. It answers `POST /pair-verify` with the HomeKit authentication error (State 2, Error 2), so the Mac reveals its fallback for an unknown receiver, accepts `POST /pair-pin-start` with an empty 200 and prints a throwaway code (added after the first live run showed the Mac requests it), and answers every other request with 501. At most 4 connections are handled at once, and shutdown closes them. On the Mac, record the corresponding log lines. Bring the observed sequence back for review if it contradicts this spec.
2. **Receiver key.** Introduce the DPAPI-protected receiver key and real `pk`. Confirm a fresh Bonjour arrival, endpoint creation and Screen Mirroring visibility, like 001F.
3. **Pair-setup with PIN.** Implement `GET /info`, `pair-pin-start` and pair-setup. On the Mac, selecting FreeAir should prompt for a code. Confirm the correct code pairs and a wrong code is rejected.
4. **Pair-verify and encrypted channel.** Implement pair-verify and the encrypted framing. Confirm the Mac sends at least one encrypted request that FreeAir decrypts and logs by method and path.
5. Update NETWORKING.md, TESTING.md, ARCHITECTURE.md and the README, and record measured results.

## Tests

- Unit tests for request framing, TLV8, plist encoding, SRP and channel framing, including known vectors and round trips against a test client built from the same primitives.
- A full in-process pair-setup and pair-verify between a test controller and the server, including wrong PIN, unknown sender, replayed M3, tampered signature, out-of-order states, rate limiting and concurrent attempts.
- Go fuzz targets for request parsing, TLV8 decoding and encrypted frame decoding.
- Resource checks: goroutines and connections return to baseline after rejection, timeout and shutdown.
- gofmt, `go vet`, `go test -race ./...`, CGO-disabled Windows AMD64 builds of the executable and native test binary, and the native DPAPI test on Windows.

## Acceptance

On the test LAN with the Mac and Windows PC:

1. FreeAir still appears in Screen Mirroring after the key change.
2. First selection shows a code prompt on the Mac. The PC prints the code. Entering it completes pairing.
3. A wrong code is rejected, and repeated wrong codes trigger the backoff.
4. After restarting FreeAir, selecting it again verifies without a code and reaches an encrypted session. FreeAir logs the first encrypted request. Mirroring still fails at that point, which is expected.
5. After `--forget-senders`, the code prompt returns.
6. A sender that is not paired (another Mac or a scripted client) cannot reach any request beyond pairing.
7. Discovery stays up throughout, and listener closure and withdrawal are confirmed on Ctrl+C.

## Effects on the priorities

- **Security.** Moves from "anyone on the LAN can connect" to mutual authentication with a one-time code and encrypted control traffic. The new parsing surface is bounded and fuzzed. The private key is protected by DPAPI rather than a plain file.
- **Convenience.** One code entry per Mac, then no prompts, matching how the LG TV behaves with "first time only". Pairing is per Windows user.
- **Performance.** SRP runs once per pairing (tens of milliseconds). Pair-verify costs one X25519 and two Ed25519 operations per connection. Idle cost is unchanged.

## Watch items

- **Pairing fallback.** Stage 1 shows whether rejecting pair-verify M1 makes macOS fall back to `POST /pair-pin-start` and `POST /pair-setup` with its code prompt, and which `X-Apple-HKP` value it sends.
- **Feature bit 48.** The frozen mask sets bit 48 (transient pairing), and bit 43 (system pairing) is documented as implying it. Stage 3 checks whether flags `0x244` (OneTimePairingRequired) alone produces the code prompt. If the Mac picks transient pairing instead, clearing bit 48 (and likely 43) is a discovery change that needs its own visibility re-check against the 001F baseline.
- **MFi in pair-setup.** The Mac logged pairing flags `0x4D` (MFi, System, PerDevice, UserSession) and sent pair-verify M1 with Method 7, not the HomeKit Method 0. The frozen mask also sets bit 51 (SupportsUnifiedPairSetupAndMFi). If pair-setup M1 asks for MFi authentication, FreeAir cannot provide it, because that needs an Apple-certified authentication chip. The fallback would be to clear bit 51, which is another discovery change that needs a visibility re-check. **Observed 2026-12-14:** pair-setup M1 carried Method 1 (MFi). [Stage 1C](../TESTING.md#stage-1c--feature-bit-51-cleared) tests the same build with bit 51 cleared.

## Open risk: FairPlay

If the first encrypted request after verify is `POST /fp-setup`, mirroring in Step 003 needs FairPlay SAP, which Apple does not document. Public receivers rely on reverse-engineered code. That decision belongs to Step 003, but Stage 4 records which request arrives so it can be raised early.
