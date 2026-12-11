# Architecture

`tix-shared` (`github.com/zakotixera/tix-shared`) is the foundational Go shared module library for the **Tix** ecosystem:

1. **`zako-tix` Distributed SaaS Control Plane & Execution Cluster** — multi-tenant SaaS orchestration, Ed25519/API-key auth, RBAC, quota enforcement, tamper-evident audit trails, emergency platform kill-switches, epoch-fenced worker leases, checkout idempotency, multi-channel notifications, and millisecond-synchronized scheduled execution.
2. **`MyGo` Cross-Platform Frontend Client** — pure-Go (`CGO_ENABLED=0`) desktop/client application supporting both **Native Go UI** (`package ui` per-frame GPU rendering) and **Web Frontend** (`mygo.Bind()` typed TypeScript IPC), capable of running in Cloud SaaS, Hybrid Client-Edge, or Standalone Local modes with built-in closed-audio-track desktop notifications.
3. **`tix-api-*` Platform SDK / SPI Adapters** — custom wrapped SDKs for live-event ticketing (e.g. `tix-api-bilishow`, `tix-api-comicup`) and e-commerce/merchandise shop platforms (e.g. `tix-api-biligoods`, `tix-api-bilivip`), unified and shielded from vendor API quirks by the Wire Serialization & Anti-Corruption Codec (`codec`).

---

## Core Design Principles

- **Zero External Dependency Bloat:** `tix-shared` relies strictly on the Go standard library (`go 1.24+`). Downstream SPI adapter repositories, `MyGo` desktop binaries, and SaaS control-plane services never inherit transitive ORM, RPC, or UI dependency conflicts.
- **Strict `CGO_ENABLED=0` Portability:** Every package compiles cleanly without CGO across `windows/{amd64,arm64}`, `darwin/{amd64,arm64}`, and `linux/{amd64,arm64}`, preserving instant cross-compilation and minimal binary footprint for `MyGo` clients and edge workers.
- **Acyclic Layered Dependency DAG:** All packages are organized into five strict layers (`Layer 0` through `Layer 4`). Lower layers never import higher layers, and `Layer 3` domain packages depend strictly on `Layer 0` primitives and fellow `Layer 3` domain models.
- **Unified Serialization & Anti-Corruption Codec (`codec`):** Combines URL-safe unescaped JSON, strict JSON, deterministic sorted-key canonical JSON, struct-to-form/query encoding, bounded gzip/zlib/deflate decompression, and NDJSON streaming with full anti-corruption wire translation (polymorphic JSON primitives, PHP empty-array `[]` vs `{}` coercion, double-encoded JSON strings, mixed epoch/UTC+8 timestamps, HTTP 200 business error `CodeBook`s, risk-voucher header interception such as `x-bili-gaia-vvoucher`, passive HTTP `Date` server-clock sampling, and deduplicated schema drift tracking).
- **Defense-in-Depth Security & Tenancy Isolation:**
  - `secret.String` redacts across `fmt`, `log/slog`, and `encoding/json`; `logx` and `audit` scrub sensitive keys automatically.
  - `secret.KeyRing` binds AES-256-GCM session envelopes (`httpx.SessionSnapshot`) to tenant/account AAD.
  - `authx` separates Ed25519 private signing on the control plane from public-key verification on worker/edge nodes and stores only constant-time SHA-256 digests for API keys.
  - `notify.ValidateWebhookURL` blocks SSRF against loopback, private RFC1918/ULA, and cloud metadata IPs in SaaS mode, while `notify.SoundID` enforces a closed built-in audio track allow-list.
- **Evidence-Aligned Two-Phase & Idempotent Checkout:** `domain/order`, `spi.OrderAdapter`, and `idempotency` explicitly separate Phase-1 order preparation (`PrepareToken` + risk context) from Phase-2 idempotent order submission (`Order` + zero-custody `PaymentInfo` cashier handoff).

---

## Layered Package Dependency Graph

```mermaid
flowchart TD
    subgraph L4["Layer 4: Platform SPI, Notify & MyGo Client Bridge"]
        SPI["spi"]
        SPITEST["spi/spitest"]
        CHAL["spi/challenge"]
        NOTIFY["notify"]
        CLIENT["client"]
    end

    subgraph L3["Layer 3: Pure SaaS, Cluster & Ticket/Shop Domain"]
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

    subgraph L1["Layer 1: Codec (with ACL), Auth, Idempotency, Audit, Flags, Lifecycle & Observability"]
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
    RES --> CLK
    RES --> ERRX
    CATALOG --> MONEY
    ACCOUNT --> SEC
    CLUSTER --> VER
    TENANT --> ID
```

---

## Layer Responsibilities

| Layer | Package | Responsibility |
| --- | --- | --- |
| **Layer 0** | `version` | Build metadata, SemVer 2.0 parser, SPI (`SPIContractVersion`) and node wire (`NodeProtocolVersion`) compatibility negotiation. |
| **Layer 0** | `errx` | Transport-agnostic error taxonomy (`CodeStockOut`, `CodeChallengeRequired`, `CodeFenceRejected`, `CodeQuotaExceeded`, etc.), `RetryClass` recovery directives, HTTP status mapping, and cause-redacted JSON serialization. |
| **Layer 0** | `id` | Prefixed, lexicographically time-sortable 128-bit resource IDs (`ten_`, `nod_`, `tsk_`, `ord_`, `acc_`, `chg_`) plus a 64-bit per-node monotonic `Snowflake` generator. |
| **Layer 0** | `clock` | Deterministic `Clock` / `FakeClock` abstractions and `SyncedClock` (minimum-RTT sliding-window server clock offset estimator and `LocalFireTime` lead calculator). |
| **Layer 0** | `money` | Exact integer minor-unit ISO-4217 monetary representation (`CNY`, `JPY`, `USD`, `HKD`, `TWD`, `EUR`) with overflow-checked arithmetic. |
| **Layer 0** | `secret` | Redaction-enforcing `secret.String` wrapper and key-rotated AES-256-GCM `KeyRing` / `Envelope` authenticated encryption with AAD binding. |
| **Layer 1** | `codec` | **Wire Serialization & Anti-Corruption Codec**: pluggable `Codec` (`JSON`, `StrictJSON`, `CanonicalJSON`, `Form`), bounded `gzip`/`zlib`/`deflate` payload compression (`DecompressHTTPBody`), streaming `NDJSONEncoder`/`DecodeNDJSON`, polymorphic ACL wire types (`FlexString`, `FlexInt64`, `FlexBool`, `FlexTime`, `FlexObject[T]`, `FlexSlice[T]`, `EmbeddedJSON[T]`), float-free `ParseDecimalMoney`, declarative `CodeBook` & risk-header error translator, HTTP `Date` server-clock extractor, and deduplicating schema `DriftCollector`. |
| **Layer 1** | `ctxmeta` | `context.Context` tenancy, node, task, client kind, and W3C `traceparent` propagation with HTTP header injection/extraction. |
| **Layer 1** | `logx` | `log/slog` context-attributing handler, sensitive key scrubber, and observable `RingBuffer` for streaming live task logs to `MyGo`. |
| **Layer 1** | `telemetry` | Zero-dependency `Provider` (`Tracer`, `Meter`, `Counter`, `Gauge`, `Histogram`) with `NoopProvider` and snapshot-exporting `MemoryProvider`. |
| **Layer 1** | `config` | JSON + `TIX_*` environment overlay loader, human-friendly `Duration`, `Validator` hook, and lock-free `atomic.Pointer` hot-reload `Store[T]`. |
| **Layer 1** | `eventbus` | Generic `Topic[T]` pub/sub multiplexor with non-blocking `OverflowDropOldest` / `OverflowDropNewest` backpressure policies. |
| **Layer 1** | `resilience` | Exponential-backoff `Retry` (honoring `errx.RetryClass` and `RetryAfter`), 3-state `Breaker`, per-key token-bucket `KeyedLimiter`, and context-aware generic `Singleflight[K, V]`. |
| **Layer 1** | `authx` | Asymmetric Ed25519 key-rotated `tix.v1` stateless access tokens and prefixed SHA-256 hashed API keys (`tix_live_...`, `tix_node_...`). |
| **Layer 1** | `idempotency` | Deterministic checkout key derivation (`DeriveOrderKey`), canonical JSON payload fingerprinting, and atomic claim/replay `Store` (`Execute[T]`) preventing duplicate orders across bursts and failovers. |
| **Layer 1** | `audit` | Sensitive-key-scrubbing, SHA-256 hash-chained tamper-evident SaaS & node security audit trail (`Recorder` + `VerifyChain`). |
| **Layer 1** | `feature` | Lock-free dynamic SaaS feature flags, FNV-1a consistent-hash basis-point canary rollouts, and emergency per-platform / per-operation `KillSwitch` gates. |
| **Layer 1** | `lifecycle` | Dependency-ordered `Component` startup with automatic partial-boot rollback, reverse-order graceful drain, and aggregated `/healthz` readiness probing. |
| **Layer 2** | `httpx` | Platform SDK HTTP runtime: `DeviceProfile`, portable/sealable `SessionJar` (`http.CookieJar` + tokens), sticky `ProxyPool` with block cooldowns, `Signer` hook, URL-safe JSON & form request marshaling, automatic `Content-Encoding` decompression, `codec.HTTPResponse` support, and typed `DoJSON[T]`. |
| **Layer 2** | `protocol` | Unified REST/IPC `Envelope[T]`, offset & cursor pagination, duplex stream `Frame`s, and replay-guarded HMAC-SHA256 `SignNodeRequest` / `VerifyNodeRequest`. |
| **Layer 3** | `domain/tenant` | SaaS `Tenant`, `Workspace`, `Member`, RBAC `Role` / `Permission` bitmask authorization, `PlanTier`, and `Entitlements.CheckTaskAdmission`. |
| **Layer 3** | `domain/cluster` | Control, shared worker, dedicated worker, and `MyGo` `client_edge` `Node` models, `PlacementScore` affinity ranking, and epoch-fenced `Lease.ValidateFence`. |
| **Layer 3** | `domain/catalog` | Unified ticketing & shop `Product`, `Session`, `SKU` (including presale deposits), and lightweight `StockSnapshot`. |
| **Layer 3** | `domain/account` | `PlatformAccount`, PII-masked real-name `BuyerIdentity`, and `ShippingAddress` models with encrypted session/PII envelopes. |
| **Layer 3** | `domain/order` | Two-phase `PrepareToken` (with expiry and price-ceiling validation), `Order` lifecycle states, and zero-custody `PaymentInfo` cashier links/QR payloads. |
| **Layer 3** | `domain/task` | `Task` aggregate root, deterministic lifecycle state machine (`CanTransition`), `TargetSpec.ValidateAgainstProduct` policy verifier, `ScheduleSpec`, and `AttemptRecord`. |
| **Layer 4** | `spi` | Platform adapter `Descriptor`, `Capability` bitmask, segregated adapter interfaces (`ClockProber`, `Authenticator`, `CatalogAdapter`, `ProfileAdapter`, `OrderAdapter`, `ChallengeAdapter`), and thread-safe `Registry`. |
| **Layer 4** | `spi/challenge` | Platform-neutral verification `Spec`, `Answer`, `Handler`, and fallback `Router`. |
| **Layer 4** | `spi/spitest` | One-line `VerifyProvider(t, provider)` conformance suite for `tix-api-*` adapter test suites. |
| **Layer 4** | `notify` | **Multi-Channel Notification Engine**: priority & category `Dispatcher`, TTL storm deduplicator, SSRF-guarded signed `WebhookSender`, Bark, PushPlus, ServerChan, HMAC-signed DingTalk, HMAC-signed Feishu, WeCom, Telegram, TLS/STARTTLS `SMTPSender`, and closed-audio-track `DesktopSender`. |
| **Layer 4** | `client` | `MyGo` frontend bridge: lock-free `atomic.Pointer` `StateStore[AppSnapshot]` for 60/120 FPS Native Go UI views, `mygo.Bind()`-ready IPC methods, cashier alerts, `notify.DesktopBackend` toast/sound integration, and interactive `challenge.Handler`. |

---

## Implementing a Platform Adapter (`tix-api-*`)

Each platform SDK repository (for example `tix-api-bilishow` or `tix-api-biligoods`) depends only on `github.com/zakotixera/tix-shared`:

1. Embed an `httpx.Client` configured with platform `DeviceProfile`, `Signer`, and `ProxyPool`.
2. Define raw upstream wire structs using `codec` anti-corruption types (`codec.FlexString`, `codec.FlexTime`, `codec.FlexObject[T]`, `codec.EmbeddedJSON[T]`), serialize query/form signatures via `codec.EncodeValues` / `codec.MarshalCanonicalJSON`, and unwrap `*httpx.Response` via `codec.UnwrapEnvelope(codeBook, endpoint, resp)`.
3. Feed passive `codec.ExtractServerClockSample(resp)` observations into `clock.SyncedClock`.
4. Implement `spi.Provider` plus the segregated interfaces matching declared `spi.Capability` bits, register in `init()` via `spi.MustRegister`, and run `spitest.VerifyProvider(t, provider)` in CI.

## Integrating with the `MyGo` Frontend Client

`client.Bridge` supports both rendering modes of `MyGo` (`CGO_ENABLED=0`) simultaneously:

- **Native Go UI (`package ui`)**: Read `bridge.Store().Ptr()` directly inside the render loop with zero mutex contention, and subscribe via `bridge.Store().Subscribe(invalidateWindow)` to trigger redraws on state mutations.
- **WebView Frontend (`mygo.Bind`)**: Bind `bridge` directly; exported methods (`GetSnapshot`, `GetTaskLogs`, `SubmitChallengeAnswer`, `AcknowledgeOrderAlert`) return `protocol.Envelope[T]` values with complete JSON tags for automatic TypeScript client generation.
- **Unified Alerts (`notify.DesktopBackend`)**: `client.Bridge` implements `notify.DesktopBackend` directly (`ShowToast` + closed-track `PlaySound`) and automatically fans out `notify.NewOrderLockedMessage(order)` across configured user push channels whenever an order locks.

---

## Automated Architecture & Quality Enforcement

Every architectural rule in this document is machine-enforced via [`justfile`](justfile), [`.golangci.yml`](.golangci.yml) (**golangci-lint v2**), `staticcheck`, `govulncheck`, and [`arch_test.go`](arch_test.go):

- **Zero External Dependencies (`TestArchitectureZeroExternalDependencies`):** Fails immediately if any `require` directive enters `go.mod`.
- **5-Layer DAG & Domain Purity (`TestArchitectureLayeredDAGNoCGOAndDocComments`):** Parses the Go AST of every file in the repository to reject upward layer imports, Layer 0 internal imports, non-primitive imports inside Layer 3 `domain/*` models, unregistered new packages, or missing GoDoc package comments.
- **Strict `CGO_ENABLED=0` & DTO Credential Safety:** Rejects `import "C"` anywhere in the tree and flags any exported JSON-tagged struct field carrying sensitive credential names (`password`, `secret`, `privatekey`, `sessdata`) if typed as plain `string` rather than `secret.String` or `secret.Envelope`.
