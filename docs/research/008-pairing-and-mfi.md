# 008 · Pairing with macOS Screen Mirroring and the MFi requirement

**Date:** 2026-12-14
**Sender:** macOS, AirPlay/1005.13.5
**Receiver:** FreeAir Step 002 builds on Windows (Stage 1, 1C and 3), advertising the [frozen 001F record](../TESTING.md#frozen-discovery-baseline--001f) except where noted
**Identifier policy:** Device IDs, client IDs, public keys and session values from the logs are omitted.

## Summary

macOS starts HomeKit-style pairing (`X-Apple-HKP: 3`) with FreeAir. FreeAir can show a code, and its SRP pair-setup interoperates with a real Mac. But with the advertised feature bit 51 set, macOS uses pair-setup with MFi authentication (Method 1) and rejects the receiver at M4 because there is no Apple-certified MFi signature. Clearing bit 51 makes macOS ignore the unpaired receiver entirely. **On this advertisement profile, an uncertified receiver cannot complete pairing.**

## Observed sequence

All on one TCP connection to port 7000 unless noted. Console and Mac logs agree. Details are in [TESTING.md](../TESTING.md#step-002-stage-1--observe-connection-requests).

| Step | Sender request | Notes |
| --- | --- | --- |
| 1 | `POST /pair-verify` M1 | TLV8 Method `0x07`, State 1, 32-byte X25519 key. Headers include `X-Apple-HKP: 3` and `X-Apple-CombineGetInfo`. Mac pairing flags `0x4D` (MFi, System, PerDevice, UserSession). The Mac first checks its own pairing store (`isPeerKnown: no`). |
| 2 | `GET /info` ×2 | 70-byte binary plist body, `X-Apple-ProtocolVersion: 1`. A 501 reply does not stop the Mac. |
| 3 | `POST /pair-pin-start` | Empty body, `X-Apple-SupportedPINLengths: 4,6`. A 200 reply makes the Mac show its code prompt. A 501 ends activation. |
| 4 | New connection: `GET /info`, then `POST /pair-setup` M1 | Sent about 3 to 10 seconds after code entry. TLV8 Method `0x01`, State 1. No Flags item, so not transient. The body is TLV8 despite a binary-plist `Content-Type`. |
| 5 | `POST /pair-setup` M3 | 384-byte SRP public key (fragmented 255 + 129) and a 64-byte proof. FreeAir verified it against the displayed code. |
| 6 | (none) | After FreeAir's M4, the Mac logged `MFi verify failed: kNotFoundErr`, `kMFiVerifyErr` and `kFigEndpointError_AuthenticationFailed`. |

The Mac logs that answering pair-verify M1 with State 2 and the Authentication error is read as `kNotFoundErr` ("get PK") and leads to the pair-setup fallback.

## Feature bit 51

| Build | Features | Mac result |
| --- | --- | --- |
| 001F / Stage 1 / Stage 3 | `0x7F8AD0,0x38BCB46` (LG TV mask) | Listed. Pair-setup uses Method 1 (MFi). |
| Stage 1C | `0x7F8AD0,0x383CB46` (bit 51 cleared) | `Ignoring device found unpaired`. Not listed. |

Bit 51 is named SupportsUnifiedPairSetupAndMFi ([openairplay features](https://openairplay.github.io/airplay-spec/features.html)). On this Mac it is what lets an unpaired receiver of this shape be listed, and it also commits pairing to MFi. Bit 43 (system pairing) and bit 48 (transient pairing) were not tested separately.

## What MFi means here

In Apple's HomeKit ADK, pair-setup Method 1 (PairSetupWithAuth) adds an encrypted sub-TLV to M4 with a signature from the Apple Authentication Coprocessor over a challenge derived from the SRP session key, plus the coprocessor's certificate. Without the coprocessor the ADK cannot produce M4 for Method 1 ([HAPPairingPairSetup.c](https://github.com/apple/HomeKitADK/blob/master/HAP/HAPPairingPairSetup.c)). The certificate chains to Apple, so FreeAir cannot produce a valid one. Copying keys or certificates from another device, such as the LG TV, is out of bounds under [research note 003](003-receiver-capabilities.md) and [SECURITY.md](../SECURITY.md).

## What worked

These parts are implemented in the uncommitted Stage 3 build, unit-tested and partly validated live:

- Bounded RTSP/HTTP request framing on TCP 7000 (fuzzed).
- TLV8 with fragmentation (fuzzed).
- SRP-6a, 3072-bit, SHA-512, following the HomeKit ADK padding rules. It matches the ADK test vector and was **accepted by the Mac with a real code**.
- Pair-setup M5/M6, pair-verify, ChaCha20-Poly1305 control-channel framing and the paired-sender trust store. These were tested in-process only. The Mac never reached them.
- A DPAPI-protected Ed25519 receiver key whose public half is advertised as `pk`. FreeAir stayed visible after the key change.

## Remaining route

Open-source mirroring receivers such as UxPlay advertise an older profile without the HomeKit pairing bits and use legacy pairing, which supports a PIN and remembered clients ([UxPlay crypto notes](https://github.com/FDH2/UxPlay/wiki/crypto)). On that path the sender then runs FairPlay SAP (`POST /fp-setup`), and the mirroring stream key is unwrapped through FairPlay. FairPlay is undocumented. Public receivers rely on reverse-engineered code. Whether macOS lists such a record with FreeAir's identity, and which pairing it requests, is untested.

## Open questions

1. Will macOS list an unpaired receiver advertising a legacy-style record, and does it then use legacy or HomeKit pairing?
2. Does any HomeKit-pairing path avoid MFi for an unpaired receiver, for example through bit 43 alone, the PIN-required status flag or other bits?
3. Is FairPlay required for mirroring on every path? Public sources indicate yes. This decides whether FreeAir can meet its goal without reverse-engineered FairPlay code.
