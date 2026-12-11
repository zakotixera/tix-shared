# tix-shared

**English** | [简体中文](README.zh-CN.md)

Foundational Go shared module library for the **Tix** distributed SaaS platform, cross-platform **MyGo** client, and platform SPI adapters.

See [ARCHITECTURE.md](ARCHITECTURE.md) for the layered architecture, dependency rules, design principles, and integration contracts.

## Architecture Highlights

- **Pure Go, Zero External Dependencies (`CGO_ENABLED=0`):** Built strictly on the Go standard library (`go 1.24+`) with CGO forbidden across the tree for conflict-free reuse and clean cross-compilation across `windows`, `darwin`, and `linux` (`amd64` / `arm64`).
- **Strict 5-Layer Acyclic Dependency DAG & Domain Purity:** Packages are partitioned into five unidirectional layers (`Layer 0`–`Layer 4`). `Layer 0` primitives have zero internal imports, and `Layer 3` domain models remain strictly isolated from transport, wire protocol, SPI, and UI packages.
- **Machine-Enforced Architectural & Security Invariants:** AST tests ([`arch_test.go`](arch_test.go)) enforce the 5-layer DAG, `go.mod` stdlib purity, `CGO_ENABLED=0`, package GoDoc coverage, and DTO credential safety (requiring redacting/encrypted `secret` types for sensitive fields).
- **Anti-Corruption & Transport Boundary Isolation:** Upstream wire decoding, payload normalization, error translation, and schema drift tracking sit below the domain and SPI layers so external API quirks never leak into core domain logic.
- **Capability-Driven SPI & Decoupled Client Bridge:** Platform integrations use segregated, capability-declared SPI contracts verified by a reusable conformance suite (`spi/spitest`), while `client.Bridge` exposes lock-free `atomic.Pointer` snapshots and transport-neutral IPC envelopes.

## Package Overview

| Package | Description |
| --- | --- |
| `version` | Build metadata, SemVer 2.0 parsing, and SPI/node wire protocol compatibility checks |
| `errx` | Structured error codes, `RetryClass` recovery directives, HTTP mapping, and redacted JSON output |
| `id` | Prefixed k-sortable 128-bit resource IDs and 64-bit `Snowflake` generator |
| `clock` | Deterministic `Clock` / `FakeClock` abstractions and RTT-filtered `SyncedClock` |
| `money` | Exact integer minor-unit ISO-4217 currency representation and overflow-checked arithmetic |
| `secret` | Auto-redacting `secret.String` and key-rotated AES-256-GCM `KeyRing` envelope encryption |
| `codec` | Pluggable wire serialization, bounded decompression, and anti-corruption decoding, error translation, and drift tracking |
| `ctxmeta` | Multi-tenant, node/task correlation, and trace context propagation across process and HTTP boundaries |
| `logx` | Context-aware `log/slog` handler, sensitive-key scrubbing, and bounded `RingBuffer` |
| `telemetry` | Zero-dependency tracing and metrics facade with `NoopProvider` and snapshot `MemoryProvider` |
| `config` | Layered JSON/env config loader, validation, and atomic hot-reload `Store[T]` |
| `eventbus` | Generic typed `Topic[T]` pub/sub with non-blocking backpressure policies |
| `resilience` | Jittered `Retry`, 3-state `Breaker`, per-key `KeyedLimiter`, and generic `Singleflight[K, V]` |
| `authx` | Key-rotated asymmetric (Ed25519) stateless access tokens and SHA-256 hashed API keys |
| `idempotency` | Deterministic key derivation, canonical payload fingerprinting, and atomic claim/replay `Store` |
| `audit` | Sensitive-key-scrubbing, SHA-256 hash-chained tamper-evident security audit trail |
| `feature` | Lock-free feature flags, consistent-hash rollouts, and per-platform `KillSwitch` gates |
| `lifecycle` | Dependency-ordered component startup with rollback, graceful drain, and readiness probes |
| `httpx` | Adapter HTTP runtime with device profiles, portable `SessionJar`, sticky `ProxyPool`, signing, and decompression |
| `protocol` | Unified REST/IPC `Envelope[T]`, pagination, duplex `Frame`s, and HMAC node request authentication |
| `domain/tenant` | Multi-tenant models, workspaces, RBAC roles/permissions, plans, and quota admission |
| `domain/cluster` | Cluster node topology models, placement scoring, and epoch-fenced leases |
| `domain/catalog` | Unified catalog models for products, sessions, SKUs, and stock snapshots |
| `domain/account` | Platform account sessions, PII-masked buyer identities, and shipping addresses |
| `domain/order` | Two-phase `PrepareToken`, order lifecycle states, and zero-custody payment handoff models |
| `domain/task` | Distributed task specification, catalog policy validation, and deterministic state machine |
| `spi` | Platform adapter `Descriptor`, `Capability` flags, segregated SPI contracts, and `Registry` |
| `spi/challenge` | Platform-neutral verification `Spec`, `Answer`, `Handler`, and priority fallback `Router` |
| `spi/spitest` | Reusable `VerifyProvider` conformance test suite for external platform adapters |
| `notify` | Priority- and category-routed notification dispatcher with deduplication and pluggable sender contracts |
| `client` | Client reactive `StateStore`, dual-mode IPC `Bridge`, desktop notification backend, and interactive challenge handler |

## Quick Start

```bash
go get github.com/zakotixera/tix-shared
```

### Verification, Linting & `justfile` Workflows

`tix-shared` ships a cross-platform [`justfile`](justfile), a **golangci-lint v2** config ([`.golangci.yml`](.golangci.yml)), and an AST architectural & security invariant checker ([`arch_test.go`](arch_test.go)):

```bash
just check         # Fast gate: gofmt -s, go.mod zero-dep check, go vet, AST layer/CGO/DTO check, tests, golangci-lint v2
just ci            # Full CI gate: check + staticcheck + govulncheck + 6-target CGO_ENABLED=0 cross-compile matrix
just arch          # Enforce 5-layer dependency DAG, zero external deps, CGO-free purity, GoDoc, and DTO secret safety
just lint          # Run golangci-lint v2 (uses local binary or automatic `go run` fallback)
just staticcheck   # Run staticcheck analyzer
just vuln          # Run govulncheck vulnerability scanner
just coverage      # Generate coverage.out and coverage.html
just tools         # Optional: pre-install golangci-lint v2, staticcheck, and govulncheck into GOBIN/GOPATH
```

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
