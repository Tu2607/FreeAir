# 010 — FFmpeg migration

Approved for [Milestone 7](../ROADMAP.md#milestone-7--native-hevc-444) on 2026-12-30. Implementation and acceptance are pending.

## Objective and scope

Replace FFmpeg 8.1 on Windows with one reproducible, pinned FFmpeg 9.1 shared build carrying HEVC Range Extensions support. Verify the existing 4:2:0 renderer and packaged desktop apps before retiring 8.1. Step 011 enables 4:4:4 playback.

Limit changes to the dependency build, packaging, documentation, tests and any renderer adaptations required by the 9.1 API. Preserve the [Windows renderer](../ARCHITECTURE.md#windows-renderer), its C ABI and Go bindings. No changes to capture, authentication, playback scheduling, format negotiation, desktop app behaviour or [network exposure](../NETWORKING.md). No new runtime listeners, protocols, telemetry or external services. Defer memory tuning and renderer optimizations.

## Build and reproduce

1. Pin the official FFmpeg `n9.1` source revision and the [Range Extensions patch](https://code.ffmpeg.org/FFmpeg/FFmpeg/pulls/20334) at `98fec6c0713fe155fac4bb8ffcd3abb60df0d823`. Preserve the reviewed patch, record and verify both SHA-256 hashes and check that the patch applies cleanly. Prefer the unmodified patch. Document and review any deviation.
2. Build minimal LGPL-compatible Windows AMD64 shared libraries for HEVC and D3D11VA. Disable unrelated codecs, encoders, formats, filters, network protocols, command-line programs, GPL and nonfree components. Require headers defining `DXVA_PicParams_HEVC_RangeExt`. Fail validation unless the generated configuration includes both `hevc_d3d11va` and `hevc_d3d11va2` acceleration.
3. Document the build commands, environment, compiler, linker, SDK, tools, configuration, library versions and runtime imports. Preserve inputs sufficient to rebuild without a moving branch or latest-release URL. Require matching SHA-256 hashes of FFmpeg runtime DLLs from two independent clean builds. Investigate differences before acceptance.
4. Rebuild `win_renderer.dll` with matching 9.1 headers and import libraries. Keep the shared device, hardware-only P010 path, [pool safeguards](005-reference-memory.md), malformed-input rejection, reference and presentation behaviour. Document required API changes.

## Packaging and maintenance

Update CMake and `tools/package-windows.sh` to ship exactly one matching avcodec and avutil DLL and only required additional dependencies. Include swresample only if imported. Reject missing, duplicate or incompatible libraries. Preserve restricted DLL loading and a self-contained installation without PATH changes or system FFmpeg. Provide the applicable licence, attribution, corresponding source, patch and build instructions following [FFmpeg's guidance](https://ffmpeg.org/legal.html).

Owning the build adds security review and rebuild work. Freeze the validated dependency. Review [security advisories](https://ffmpeg.org/security.html) for applicability to the enabled components and FreeAir's use. Update only for applicable security fixes and repeat relevant verification before adoption.

## Verification and acceptance

Record versions, workloads, measurements and passed, failed or skipped checks. Follow the [testing guide](../TESTING.md), distinguishing cross-builds from native Windows results.

- Require a warning-free native Release renderer build, passing CTest, unchanged exported ABI and verified imports and package contents. Launch without a system FFmpeg installation.
- On the RTX 5070 Ti run the [renderer checks](../TESTING.md#milestone-3-windows-native-renderer-dll-nativewin_renderer) at 1440p, 1080p and 720p. Confirm D3D11VA P010, eight surfaces for eligible streams and standard allocation for larger or uncertain initial requirements. Verify malformed input rejection without crashes or software fallback.
- Verify reference-only counters and subsequent output, three-candidate pressure and eviction, idle redraw, flush and resolution reconfiguration. Require all 61 existing `--stress` steps to pass.
- Compare equivalent 8.1 and 9.1 recordings and conditions. Require sustained 60 fps during motion without unexpected drops. Record decode and presentation timings, CPU, dedicated GPU memory, process memory and reconfiguration peaks. Investigate material regressions. The [256 MiB target](../ARCHITECTURE.md#memory-budget) is advisory.

### Packaged desktop apps

Use the packaged `FreeAir.exe` and existing `FreeAir.app` for live 4:2:0 mirroring. Require normal launch, connection with existing trust, smooth 1440p60 motion and no visible regression against 8.1. Verify fullscreen and windowed scaling, minimize and restore, final idle picture, HDMI display-switch recovery, disconnect and reconnect, and clean shutdown. Standalone renderer results alone cannot establish acceptance.

### Failure and retirement

Retain the known-working 8.1 distribution until all checks pass. Reject allocation and decode failures as before. On failure keep the current production dependency and report the blocker. Do not add automatic software fallback, parallel runtimes or unreviewed workarounds.

Require a documented reproducible build, complete licensing and provenance, passing package and hardware checks, preserved everyday 4:2:0 operation and no unresolved material security, performance or reliability regressions. Then retire 8.1 from production. Step 011 requires separate approval.
