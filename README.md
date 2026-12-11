# tix-shared

**English** | [简体中文](README.zh-CN.md)

Foundational Go shared module library for the **Tix** distributed multi-node SaaS platform, cross-platform **MyGo** frontend client, and custom wrapped ticket/shop platform SDK/SPI adapters.

See [ARCHITECTURE.md](ARCHITECTURE.md) for layer boundaries, dependency rules, wire serialization & anti-corruption codec patterns, notification routing, SPI contracts, and `MyGo` integration.

## Highlights

- **Pure Go, Zero External Dependencies (`CGO_ENABLED=0`):** All packages build strictly on the Go standard library (`go 1.24+`) for conflict-free consumption across cloud control-plane services, distributed worker nodes, `tix-api-*` SDK repositories, and cross-platform `MyGo` desktop clients (`windows`, `darwin`, `linux` on `amd64` and `arm64`).
- **Unified Wire Serialization & Anti-Corruption Codec (`codec`):** Combines URL-safe unescaped JSON, strict JSON, deterministic sorted-key canonical JSON, struct-to-form/query encoding, bounded `gzip`/`zlib`/`deflate` payload decompression, and streaming NDJSON with full Anti-Corruption Layer translation (polymorphic numeric/string IDs, PHP empty-array `[]` vs `{}` objects, double-encoded JSON strings, mixed epoch/UTC+8 timestamps, float-free decimal currency strings, HTTP 200 business `CodeBook`s, risk headers like `x-bili-gaia-vvoucher`, passive HTTP `Date` clock extraction, and deduplicated upstream schema drift tracking).
- **Multi-Channel Notification Integration (`notify`):** Priority & category routing engine with storm-suppression deduplication and 10 built-in channels: **Bark** (iOS `timeSensitive`/`critical`), **PushPlus**, **ServerChan (FTQQ)**, **DingTalk** (HMAC-SHA256 signed `actionCard`), **Feishu/Lark** (HMAC-SHA256 signed), **WeCom**, **Telegram** (inline cashier buttons), **SSRF-Guarded Signed Webhook**, **SMTP Email** (Port 465 Implicit TLS & Port 587 STARTTLS), and **MyGo Desktop Toast + Closed-Track Audio (`zako`, `alarm`, `chime`)**.
- **Production SaaS & Distributed Safety Modules:** Stateless Ed25519 access tokens & hashed API keys (`authx`), burst/failover duplicate-order prevention (`idempotency`), SHA-256 hash-chained tamper-evident audit logs (`audit`), emergency per-platform kill-switches & canary rollouts (`feature`), ordered component lifecycle & `/healthz` probes (`lifecycle`), RBAC & quotas (`domain/tenant`), and epoch-fenced cluster leases (`domain/cluster`).
- **Segregated Platform Adapter SPI & MyGo Dual-UI Bridge:** Capability-driven `spi.Provider` contracts with `spi/spitest.VerifyProvider` conformance verification, paired with `client.Bridge`'s lock-free `atomic.Pointer` `StateStore` for 60/120 FPS Native Go UI rendering and `mygo.Bind()` TypeScript IPC.

## Package Overview

| Package | Description |
| --- | --- |
| `version` | Build metadata, SemVer 2.0 parsing, and SPI/Node wire protocol compatibility checks |
| `errx` | Structured error codes, `RetryClass` recovery directives, HTTP mapping, and redacted JSON output |
| `id` | Prefixed k-sortable 128-bit resource IDs (`tsk_...`, `ord_...`, `nod_...`) and 64-bit `Snowflake` generator |
| `clock` | `Clock` / `FakeClock` and minimum-RTT `SyncedClock` with `LocalFireTime` lead calculation |
| `money` | Exact integer minor-unit ISO-4217 currency representation and overflow-checked arithmetic |
| `secret` | Auto-redacting `secret.String` and key-rotated AES-256-GCM `KeyRing` envelope encryption |
| `codec` | Wire serialization (`JSON`, `StrictJSON`, `CanonicalJSON`, `Form`, `NDJSON`, `gzip`/`zlib`/`deflate`) + Anti-Corruption Layer (`Flex*` types, `CodeBook` error/risk-header translator, and `DriftCollector`) |
| `ctxmeta` | Multi-tenant SaaS, node/task correlation, and W3C `traceparent` context & HTTP propagation |
| `logx` | Context-aware `log/slog` setup, sensitive key scrubbing, and live-streaming `RingBuffer` |
| `telemetry` | Zero-dependency tracing & metrics facade with `NoopProvider` and snapshot `MemoryProvider` |
| `config` | JSON + `TIX_*` env loader, human-readable `Duration`, validation, and atomic hot-reload `Store[T]` |
| `eventbus` | Generic typed `Topic[T]` pub/sub with non-blocking drop-oldest/newest backpressure |
| `resilience` | Jittered `Retry`, 3-state `Breaker`, per-key `KeyedLimiter`, and generic `Singleflight[K, V]` |
| `authx` | Ed25519 key-rotated `tix.v1` access tokens and prefixed SHA-256 hashed SaaS/node API keys |
| `idempotency` | Deterministic checkout key derivation, canonical payload fingerprinting, and atomic claim/replay `Store` |
| `audit` | Sensitive-key-scrubbing, SHA-256 hash-chained tamper-evident security audit trail |
| `feature` | Lock-free SaaS feature flags, consistent-hash canary rollouts, and emergency platform `KillSwitch` gates |
| `lifecycle` | Ordered component startup with rollback, reverse-order graceful drain, and `/healthz` probes |
| `httpx` | Adapter HTTP SDK runtime: `DeviceProfile`, portable `SessionJar`, sticky `ProxyPool`, `FormBody`, auto-decompression, and `Signer` |
| `protocol` | REST/IPC `Envelope[T]`, pagination, real-time duplex `Frame`s, and HMAC node request auth |
| `domain/tenant` | SaaS tenants, workspaces, RBAC roles/permissions, plans, and quota admission |
| `domain/cluster` | Control, shared/dedicated worker, and `MyGo` client-edge nodes, placement scoring, and fenced leases |
| `domain/catalog` | Unified ticketing & shop products, sessions, SKUs, and stock snapshots |
| `domain/account` | Platform accounts, PII-masked real-name buyer identities, and shipping addresses |
| `domain/order` | Two-phase `PrepareToken`, order lifecycle states, and cashier/QR `PaymentInfo` |
| `domain/task` | Distributed task specification, catalog policy validation, and deterministic state machine |
| `spi` | Platform adapter `Descriptor`, `Capability` flags, segregated SPI contracts, and `Registry` |
| `spi/challenge` | Normalized verification `Spec`, `Answer`, `Handler`, and priority fallback `Router` |
| `spi/spitest` | Reusable `VerifyProvider` conformance test suite for `tix-api-*` adapter repositories |
| `notify` | Multi-channel notification dispatcher (Bark, PushPlus, ServerChan, DingTalk, Feishu, WeCom, Telegram, Webhook, SMTP, Desktop) |
| `client` | `MyGo` frontend reactive `StateStore`, `Bridge` IPC controller, `notify.DesktopBackend`, and interactive challenge handler |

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
