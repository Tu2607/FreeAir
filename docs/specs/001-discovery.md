# Step 001 — Discovery

**Status** — Approved

## Goal

A Mac on the same private LAN lists FreeAir in native Screen Mirroring. Selection may fail. Sessions, authorization, media and GUI remain out of scope.

## Interface

One unprivileged Windows AMD64 Go CLI supports `--help`, `--name <name>`, `--port <port>` (default 7000), `--interface <index>`, `--allow-public`, `--list-interfaces` and `--verbose`. Help and listing open no sockets.

Use the Windows PC name by default. Advertise `<name>` for AirPlay and `<deviceID>@<name>` for RAOP. An explicit `--name` overrides the PC name for both services. If the effective name is missing or blank, exit before binding and prompt the user to supply `--name`.

Automatically select only one unambiguous active physical Ethernet or Wi-Fi adapter with a verified Windows Private profile and one usable IPv4 address. Explicit selection applies the same checks by default.

`--allow-public` requires an explicit positive `--interface` index. It also permits a verified Windows Public profile on that adapter for this run only. All other checks remain mandatory. Automatic selection remains Private only.

## Implementation sequence

1. Build portable validation, record construction and lifecycle tests. Isolate native Windows calls in platform files. Use Go without CGO. Prefer the standard library and allow `golang.org/x/sys/windows` for native bindings.
2. Persist a random synthetic per-user device ID. Bind one inbound TCP listener to the selected IPv4 address and configured port. Immediately close connections without reading data or starting sessions.
3. Register `_airplay._tcp.local` and `_raop._tcp.local` asynchronously through Windows `DnsServiceRegister` on the selected nonzero interface index and shared port. Windows owns mDNS UDP 5353. Test mirroring feature bit 7 experimentally. Report readiness only after both registrations succeed.
4. Document bindings, dependencies, TXT fields, firewall consent and removal, and measured results.

## Failures and trade-offs

Reject invalid settings, uncertain profiles and conflicts with actionable diagnostics. On timeout, partial failure, network or profile change, or shutdown, close the listener, cancel pending operations, withdraw registrations and exit. This includes transitions between Private and Public with `--allow-public`. Never switch adapters, edit firewall rules or change Windows network profiles. Public discovery exposes the receiver name, identifier and endpoint to local peers. Native discovery minimizes deployment and idle work. Strict selection can require manual configuration.

## Verification and acceptance

Run gofmt, go vet, Go tests and a CGO-disabled Windows AMD64 cross-build. On Windows test profile changes, conflicts, cleanup and repeated connections. Record versions, bindings, startup time, CPU and memory usage.

Verify automatic and default explicit selection exclude Public adapters. Reject `--allow-public` without a positive explicit index. With both flags, verify discovery is scoped to the selected verified Public adapter and all other exclusions still apply. Verify withdrawal and exit on profile or network change, including Private to Public and back in separate runs. Confirm FreeAir leaves firewall rules and network profiles unchanged.

Verify that native macOS Screen Mirroring shows the Windows PC name by default and the override when supplied. Verify withdrawal and rediscovery after restart. DNS records alone cannot pass. If macOS requires preflight, document the blocker for review.
