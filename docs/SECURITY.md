# Security requirements

A device on the same network can send malformed traffic or attempt an unwanted connection. Discovery does not grant permission to mirror.

- Default to private networks. A verified Public profile requires per-run consent via both `--allow-public` and an explicit adapter index on a trusted LAN. Require receiver authorization before a sender can display content. The trust mechanism remains open.
- Run normally without administrator privileges. Obtain consent before changing firewall rules. Never request router port forwarding.
- Validate protocol state, lengths and boundaries before allocating or decoding. Bound concurrent work, queues, timeouts and memory use.
- Use established cryptographic libraries. Keep credentials, session keys and captured media out of logs and fixtures.
- Release resources on rejection, timeout, disconnect and shutdown.
- Review dependencies and test parsers with malformed inputs and fuzzing. Review security findings before accepting each step.
- Keep telemetry off and avoid external services by default.

See [Networking](NETWORKING.md) for exposure rules and [Testing](TESTING.md) for verification.
