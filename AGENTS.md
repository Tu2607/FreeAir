# FreeAir

FreeAir is a LAN screen mirroring project with a macOS host and a Windows x86_64 client, written primarily in Go.

## Engineering philosophy

**Simplicity is best.**

Prefer the simplest solution that satisfies the project's requirements. Complexity must be justified by a concrete need.

- Prefer simple, readable and idiomatic Go.
- Prefer the standard library where practical.
- Minimize external dependencies.
- Avoid premature optimization.
- Avoid unnecessary abstractions and indirection.
- Avoid designing for hypothetical future requirements.
- Favor maintainability and ease of debugging.
- Reuse existing functionality before introducing new components.

## Engineering priorities

FreeAir has three equally important engineering priorities:

- Security
- Convenience
- Performance

Evaluate decisions against all three priorities while keeping the implementation as simple as practical.

Document significant trade-offs and their rationale.

## Documentation catalogue

Read the first four documents before beginning any assignment.

| Document | Purpose |
| --- | --- |
| [Project](docs/PROJECT.md) | Objectives and scope |
| [Security](docs/SECURITY.md) | Security requirements |
| [Architecture](docs/ARCHITECTURE.md) | Authoritative product architecture |
| [Development](docs/DEVELOPMENT.md) | Engineering conventions |
| [Networking](docs/NETWORKING.md) | Protocols, ports and firewall |
| [Testing](docs/TESTING.md) | Validation requirements |
| [Roadmap](docs/ROADMAP.md) | Milestones and progress |
| [Decisions](docs/decisions/README.md) | Architectural decisions |
| [Research](docs/research/README.md) | Technical research |
| [Specifications](docs/specs/README.md) | Implementation specifications |

## Documentation ownership

Keep the current design in [ARCHITECTURE.md](docs/ARCHITECTURE.md). Link to the relevant section instead of duplicating the design in guides or step specifications. Keep research and decisions for rationale, approved step specifications for implementation history and the testing guide for verification.

## Working rules

- Read the approved specification before implementing a step.
- Read NETWORKING.md before modifying network behavior and TESTING.md before implementing or validating changes.
- Document every network listener and dependency. Keep the relevant docs current with the code.
- Do not silently weaken security controls for compatibility. Raise unresolved security or architectural concerns with the orchestrator.
- Respect the assigned scope and file ownership. Workers must not delegate further.
- Report changes, checks performed and outstanding limitations. Never claim unverified functionality works.

## Implementation workflow

Each implementation step requires an approved specification under [docs/specs/](docs/specs/README.md).
Cover the objective, scope, architecture, interfaces, network exposure, failure handling, tests and acceptance criteria.
Explain the effects on security, convenience and performance. Preserve completed specifications as project history.
