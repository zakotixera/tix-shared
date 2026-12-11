# Architecture

`tix-shared` (`github.com/zakotixera/tix-shared`) is the zero-dependency foundational Go shared module library for the **Tix** ecosystem, providing common primitives, wire/anti-corruption abstractions, domain models, SPI contracts, notification routing, and client state bridges for downstream modules (`tix-api-*`, `tix-engine`, `tix-server`, and `tix-desktop`).

> For the broader multi-repository topology and cross-repo governance, see `tix-docs` (`docs/architecture/repository-family.md`).

---

## Core Design Principles

- **Zero External Dependencies:** `tix-shared` relies strictly on the Go standard library (`go 1.24+`). Downstream adapters, execution runtimes, client binaries, and server services never inherit transitive third-party dependency conflicts.
- **Strict `CGO_ENABLED=0` Portability:** Every package compiles cleanly without CGO across `windows/{amd64,arm64}`, `darwin/{amd64,arm64}`, and `linux/{amd64,arm64}`, preserving fast cross-compilation and minimal binary footprint across server, edge, and desktop targets.
- **Acyclic 5-Layer Dependency DAG & Domain Purity:** All packages are organized into five strict layers (`Layer 0` through `Layer 4`). Lower layers never import higher layers, `Layer 0` primitives have zero internal imports, and `Layer 3` domain models depend strictly on `Layer 0` primitives and fellow `Layer 3` domain models—never on transport, wire protocol, SPI, or UI packages.
- **Anti-Corruption & Transport Boundary Isolation:** Upstream wire decoding, payload normalization, error translation, and schema drift tracking (`codec`, `httpx`) sit below the domain and SPI layers so inconsistent external APIs never leak into core domain logic.
- **Defense-in-Depth Security & Tenancy Isolation:**
  - `secret.String` enforces automatic redaction across formatting, logging, and JSON serialization, paired with sensitive-key scrubbing in `logx` and `audit`.
  - `secret.KeyRing` provides key-rotated AES-256-GCM envelope encryption bound to tenant/account additional authenticated data (AAD).
  - `authx` separates asymmetric token signing (`authx.Signer`) on the control plane from public-key verification (`authx.Verifier`) on worker/edge nodes and stores only constant-time hashed API keys.
  - `ctxmeta` propagates tenant, node, task, and trace context consistently across process and HTTP boundaries.
- **Capability-Driven SPI & Two-Phase Domain Contracts:** Platform integrations are decomposed into narrow, capability-declared SPI interfaces verified by a reusable conformance suite (`spi/spitest`), while domain contracts separate preparation from idempotent execution and zero-custody payment handoff.
- **Decoupled Reactive Client State:** `client.Bridge` exposes lock-free `atomic.Pointer` snapshots (`StateStore`) alongside transport-neutral `protocol.Envelope[T]` IPC methods, decoupling core domain state from frontend rendering frameworks.

---

## Layered Package Dependency Graph

```mermaid
flowchart TD
    subgraph L4["Layer 4: Platform SPI, Notifications & Client Bridge"]
        SPI["spi"]
        SPITEST["spi/spitest"]
        CHAL["spi/challenge"]
        NOTIFY["notify"]
        CLIENT["client"]
    end

    subgraph L3["Layer 3: Pure Domain Models"]
        TENANT["domain/tenant"]
        CLUSTER["domain/cluster"]
        CATALOG["domain/catalog"]
        ACCOUNT["domain/account"]
        ORDER["domain/order"]
        TASK["domain/task"]
    end

    subgraph L2["Layer 2: Transport & Wire Protocol"]
        HTTPX["httpx"]
        PROTO["protocol"]
    end

    subgraph L1["Layer 1: Runtime, Serialization, Security & Observability"]
        CODEC["codec"]
        AUTHX["authx"]
        IDEMP["idempotency"]
        AUDIT["audit"]
        FEAT["feature"]
        LIFE["lifecycle"]
        CTX["ctxmeta"]
        LOGX["logx"]
        TELEM["telemetry"]
        CFG["config"]
        BUS["eventbus"]
        RES["resilience"]
    end

    subgraph L0["Layer 0: Core Primitives"]
        VER["version"]
        ERRX["errx"]
        ID["id"]
        CLK["clock"]
        MONEY["money"]
        SEC["secret"]
    end

    SPITEST --> SPI
    CLIENT --> NOTIFY
    CLIENT --> SPI
    CLIENT --> CHAL
    CLIENT --> TASK
    CLIENT --> ORDER
    CLIENT --> CLUSTER
    CLIENT --> TENANT
    CLIENT --> PROTO
    NOTIFY --> CODEC
    NOTIFY --> HTTPX
    NOTIFY --> ORDER
    NOTIFY --> CHAL
    SPI --> CHAL
    SPI --> ACCOUNT
    SPI --> CATALOG
    SPI --> ORDER
    SPI --> HTTPX
    TASK --> ORDER
    TASK --> CATALOG
    HTTPX --> CODEC
    HTTPX --> RES
    HTTPX --> TELEM
    HTTPX --> SEC
    PROTO --> CTX
    PROTO --> SEC
    PROTO --> VER
    IDEMP --> CODEC
    IDEMP --> CLK
    CODEC --> MONEY
    CODEC --> CLK
    CODEC --> ERRX
    AUDIT --> LOGX
    AUDIT --> CTX
    AUTHX --> CLK
    AUTHX --> SEC
    FEAT --> ID
    LIFE --> ERRX
    LOGX --> CTX
    LOGX --> SEC
    TELEM --> CTX
    CTX --> ID
    CFG --> ERRX
    BUS --> ERRX
    RES --> CLK
    RES --> ERRX
    ORDER --> MONEY
    CATALOG --> MONEY
    ACCOUNT --> SEC
    CLUSTER --> VER
    TENANT --> ID
```

---

## Layer Responsibilities

| Layer | Package | Responsibility |
| --- | --- | --- |
| **Layer 0** | `version` | Build metadata, SemVer 2.0 parsing, and SPI/node wire protocol compatibility negotiation. |
| **Layer 0** | `errx` | Transport-agnostic error taxonomy, `RetryClass` recovery directives, HTTP status mapping, and cause-redacted JSON serialization. |
| **Layer 0** | `id` | Prefixed, lexicographically time-sortable 128-bit resource IDs and a 64-bit per-node monotonic `Snowflake` generator. |
| **Layer 0** | `clock` | Deterministic `Clock` / `FakeClock` abstractions and RTT-filtered `SyncedClock` for server clock offset estimation. |
| **Layer 0** | `money` | Exact integer minor-unit ISO-4217 monetary representation with overflow-checked arithmetic. |
| **Layer 0** | `secret` | Redaction-enforcing `secret.String` wrapper and key-rotated AES-256-GCM `KeyRing` / `Envelope` authenticated encryption with AAD binding. |
| **Layer 1** | `codec` | Pluggable wire serialization, bounded payload decompression, streaming decoding, anti-corruption wire translation, declarative error mapping, passive clock sampling, and schema drift tracking. |
| **Layer 1** | `ctxmeta` | `context.Context` propagation for tenancy, node/task correlation, client metadata, and distributed trace headers across process and HTTP boundaries. |
| **Layer 1** | `logx` | Context-attributing `log/slog` handler, sensitive-key scrubbing, and bounded `RingBuffer` for structured log streaming. |
| **Layer 1** | `telemetry` | Zero-dependency tracing and metrics facade with `NoopProvider` and snapshot-exporting `MemoryProvider`. |
| **Layer 1** | `config` | Layered JSON and environment overlay loader, validation hook, and lock-free `atomic.Pointer` hot-reload `Store[T]`. |
| **Layer 1** | `eventbus` | Generic typed `Topic[T]` pub/sub multiplexor with non-blocking backpressure policies. |
| **Layer 1** | `resilience` | Exponential-backoff `Retry` (honoring `errx.RetryClass`), 3-state circuit `Breaker`, per-key `KeyedLimiter`, and context-aware generic `Singleflight[K, V]`. |
| **Layer 1** | `authx` | Key-rotated asymmetric (Ed25519) stateless access tokens and constant-time SHA-256 hashed API key verification. |
| **Layer 1** | `idempotency` | Deterministic key derivation, canonical payload fingerprinting, and atomic claim/replay `Store`. |
| **Layer 1** | `audit` | Sensitive-key-scrubbing, SHA-256 hash-chained tamper-evident security audit trail with chain verification. |
| **Layer 1** | `feature` | Lock-free dynamic feature flags, consistent-hash rollouts, and per-platform / per-operation `KillSwitch` gates. |
| **Layer 1** | `lifecycle` | Dependency-ordered `Component` startup with partial-boot rollback, reverse-order graceful drain, and aggregated readiness probing. |
| **Layer 2** | `httpx` | Adapter HTTP runtime with device profiles, portable/sealable `SessionJar`, sticky `ProxyPool`, request `Signer` hooks, and automatic decompression. |
| **Layer 2** | `protocol` | Unified REST/IPC `Envelope[T]`, offset and cursor pagination, duplex stream `Frame`s, and replay-guarded HMAC node request authentication. |
| **Layer 3** | `domain/tenant` | Multi-tenant models (`Tenant`, `Workspace`, `Member`), RBAC permission authorization, plans, and admission quota checks. |
| **Layer 3** | `domain/cluster` | Cluster node topology models, placement affinity scoring, and epoch-fenced `Lease` validation. |
| **Layer 3** | `domain/catalog` | Unified catalog domain models for products, sessions, SKUs, and stock snapshots. |
| **Layer 3** | `domain/account` | Platform account models, PII-masked buyer identities, and shipping addresses with encrypted credential envelopes. |
| **Layer 3** | `domain/order` | Two-phase `PrepareToken`, order lifecycle states, and zero-custody payment handoff models. |
| **Layer 3** | `domain/task` | `Task` aggregate root, deterministic lifecycle state machine, catalog policy verification, scheduling specs, and attempt records. |
| **Layer 4** | `spi` | Platform adapter `Descriptor`, `Capability` flags, segregated adapter interfaces, and thread-safe `Registry`. |
| **Layer 4** | `spi/challenge` | Platform-neutral verification `Spec`, `Answer`, `Handler` contract, and priority fallback `Router`. |
| **Layer 4** | `spi/spitest` | Reusable `VerifyProvider` conformance test suite for external platform adapters. |
| **Layer 4** | `notify` | Priority- and category-routed notification dispatcher with storm deduplication and pluggable sender contracts. |
| **Layer 4** | `client` | Client bridge providing a lock-free `atomic.Pointer` `StateStore`, envelope-based IPC methods, desktop notification backend, and interactive `challenge.Handler`. |

---

## Integration Contracts

### Platform Adapter SPI (`spi` & `spi/spitest`)

External platform adapter modules depend only on `github.com/zakotixera/tix-shared`:

1. Configure an `httpx.Client` with platform transport settings, request signing, and session/proxy management.
2. Isolate raw upstream payloads and error conventions behind `codec` (`CodeBook` and anti-corruption wire decoders) before mapping into `Layer 3` domain models.
3. Feed passive server clock observations from transport responses into `clock.SyncedClock` where supported.
4. Implement `spi.Provider` plus the segregated interfaces matching declared `spi.Capability` flags, register via `spi.Registry`, and verify compliance with `spitest.VerifyProvider` in CI.

### Runtime & Wire Protocol Contracts (`version`, `protocol`, `authx`)

Downstream execution kernels, server services, and clients integrate against `tix-shared` through explicit versioned boundaries:

- **SPI Resolution:** Consumers resolve registered adapters through `spi.Registry` and capability checks (`spi.AsClockProber`, `spi.AsCatalog`, `spi.AsOrder`) guarded by `version.SPIContractVersion`.
- **Node & Wire Protocol:** Distributed peers negotiate `version.NodeProtocolVersion`, exchange `protocol.Envelope[T]` and duplex `protocol.Frame` messages, and authenticate requests via `authx` tokens or replay-guarded HMAC node signatures.

### Client Integration (`client.Bridge`)

`client.Bridge` decouples core state and domain events from frontend rendering models:

- **Native UI State Access:** Exposes lock-free `atomic.Pointer` snapshots (`StateStore`) and change subscriptions for contention-free render loops.
- **IPC / WebView Binding:** Exposes JSON-serializable query and command methods returning `protocol.Envelope[T]` payloads.
- **Pluggable Side Effects:** Implements `notify.DesktopBackend` and `challenge.Handler` so desktop notifications and interactive verification flow through standard Layer 4 contracts without coupling core logic to OS or frontend frameworks.

---

## Automated Architecture & Quality Enforcement

Every architectural rule in this document is machine-enforced via [`justfile`](justfile), [`.golangci.yml`](.golangci.yml) (**golangci-lint v2**), `staticcheck`, `govulncheck`, and [`arch_test.go`](arch_test.go):

- **Zero External Dependencies (`TestArchitectureZeroExternalDependencies`):** Fails immediately if any `require` directive enters `go.mod`.
- **5-Layer DAG & Domain Purity (`TestArchitectureLayeredDAGNoCGOAndDocComments`):** Parses the Go AST of every file in the repository to reject upward layer imports, Layer 0 internal imports, non-primitive imports inside Layer 3 `domain/*` models, unregistered new packages, or missing GoDoc package comments.
- **Strict `CGO_ENABLED=0` & DTO Credential Safety:** Rejects `import "C"` anywhere in the tree and flags any exported JSON-tagged struct field carrying sensitive credential names if typed as plain `string` rather than `secret.String` or `secret.Envelope`.
