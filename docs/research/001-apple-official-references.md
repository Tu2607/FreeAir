# 001 · Apple references

Reviewed 2026-12-12 for the Windows discovery proof of concept. Apple describes several receiver types and deployment environments. The public material reviewed does not specify a minimum third-party mirroring advertisement or the Mac menu's eligibility algorithm.

## Discovery

[Apple Platform Deployment](https://support.apple.com/en-gb/guide/deployment/-dep9151c4ace/web) describes Bonjour, Bluetooth Low Energy advertisements and peer-to-peer discovery. Our experiment uses Bonjour over an existing LAN. Apple recommends carrying both `_airplay._tcp` and `_raop._tcp` through Bonjour gateways. Whether a particular Mac requires both for local discovery remains open.

[Apple's Bonjour architecture guide](https://developer.apple.com/library/archive/documentation/Cocoa/Conceptual/NetServices/Articles/NetServicesArchitecture.html) distinguishes browsing for instances (PTR), resolving a target and port (SRV), and supplying service-specific properties (TXT). A successful lookup establishes what the Mac can resolve. The consuming application decides how to use those properties.

## Ports

[Apple's port catalogue](https://support.apple.com/en-us/103229) associates the following ports with AirPlay across products and workflows.

| Transport | Ports | Interpretation for FreeAir |
| --- | --- | --- |
| UDP | 5353 | Bonjour discovery |
| TCP | 7000 | FreeAir's configurable default endpoint |
| TCP | 80, 443, 3689, 5000, 6000 | No Step 001 requirement established |
| TCP and UDP | 554, 49152–65535 | RTSP and a shared high port range respectively. No broad firewall exception is justified. |

The reviewed table does not identify TCP 7100 as a required video port. It also does not say that all media travels over 7000. Consult the [FreeAir inventory](../NETWORKING.md) before changing any rules.

## Identity, authorization and further sources

- [Apple's deployment guide](https://support.apple.com/en-gb/guide/deployment/-dep9151c4ace/web) describes changes to MAC-based identification for Apple TV with tvOS 18. [Apple's management schema](https://github.com/apple/device-management/blob/release/mdm/profiles/com.apple.airplay.yaml) documents the move toward device names in managed destinations. These management changes do not establish which Bonjour TXT fields a third-party receiver can omit.
- Apple describes AES protection and optional onscreen verification for Apple TV. Discovery alone neither authorizes a sender nor establishes an encrypted session.
- [Apple diagnostic resources](https://developer.apple.com/bug-reporting/profiles-and-logs/) include AirPlay diagnostics for tvOS. [MFi](https://mfi.apple.com/en/how-it-works) lists AirPlay audio. Neither page supplies a public Windows screen mirroring receiver specification.
