# tix-shared

[English](README.md) | **简体中文**

**Tix** 分布式 SaaS 平台、跨平台 **MyGo** 客户端以及平台 SPI 适配器的 Go 核心共享模块库。

关于分层架构、依赖规则、核心设计原则与集成契约，请参阅 [ARCHITECTURE.md](ARCHITECTURE.md)。

## 架构亮点

- **纯 Go 实现、零外部依赖（`CGO_ENABLED=0`）：** 全部模块完全基于 Go 标准库（`go 1.24+`）构建且全局禁用 CGO，确保在 `windows`、`darwin`、`linux`（`amd64` / `arm64`）多目标间实现无依赖冲突复用与干净的交叉编译。
- **严格五层无环依赖 DAG 与领域纯净性：** 所有包按 `Layer 0` 至 `Layer 4` 单向分层组织——`Layer 0` 基础原语零内部依赖，`Layer 3` 领域模型与传输层、线协议、SPI 及 UI 层完全隔离。
- **自动化 AST 架构与安全不变量校验：** 通过 [`arch_test.go`](arch_test.go) 在测试与 CI 阶段自动强制校验五层依赖方向、`go.mod` 纯标准库约束、`CGO_ENABLED=0`、包级 GoDoc 注释完整性以及 DTO 敏感凭据类型安全（强制使用自动脱敏/加密的 `secret` 类型）。
- **防腐层与传输边界隔离：** 上游报文编解码、格式归一化、错误映射与契约漂移追踪均收敛在领域层与 SPI 之下，避免外部接口差异泄漏至核心领域逻辑。
- **能力驱动的接口隔离 SPI 与解耦客户端桥接：** 平台适配器采用基于能力位的细粒度 SPI 契约，并配套可复用一致性测试套件（`spi/spitest`）；`client.Bridge` 通过无锁 `atomic.Pointer` 快照与传输无关的 IPC 信封解耦核心状态与前端渲染层。

## 模块总览

| 包路径 | 职责说明 |
| --- | --- |
| `version` | 构建元信息、SemVer 2.0 解析以及 SPI/节点通信协议版本兼容性校验 |
| `errx` | 统一错误码体系、`RetryClass` 恢复策略指令、HTTP 状态码映射与脱敏 JSON 序列化 |
| `id` | 带资源前缀的字典序时间可排序 128 位 ID 与 64 位 `Snowflake` 生成器 |
| `clock` | 确定性 `Clock` / `FakeClock` 抽象与基于 RTT 滤波的 `SyncedClock` |
| `money` | 基于最小货币单位的 ISO-4217 精确金额表示与防溢出算术运算 |
| `secret` | 自动脱敏的 `secret.String` 与支持密钥轮换及 AAD 绑定的 AES-256-GCM 信封加密 `KeyRing` |
| `codec` | 可插拔报文序列化、有界解压以及防腐层上游解码、错误映射与契约漂移追踪 |
| `ctxmeta` | 跨进程与 HTTP 边界的多租户身份、节点/任务关联信息与链路上下文透传 |
| `logx` | 上下文感知的 `log/slog` 处理器、敏感字段清洗与有界环形日志缓冲 `RingBuffer` |
| `telemetry` | 零依赖链路追踪与指标门面，内置 `NoopProvider` 与内存快照 `MemoryProvider` |
| `config` | 分层 JSON 与环境变量配置加载、校验以及无锁热更新 `Store[T]` |
| `eventbus` | 泛型类型安全 `Topic[T]` 发布/订阅总线，支持非阻塞背压策略 |
| `resilience` | 抖动退避重试 `Retry`、三态熔断器 `Breaker`、分键限流 `KeyedLimiter` 与泛型请求合并 `Singleflight[K, V]` |
| `authx` | 支持密钥轮换的非对称（Ed25519）无状态访问令牌与 SHA-256 哈希 API Key 校验 |
| `idempotency` | 确定性幂等键推导、规范化请求指纹校验与原子抢占/结果重放 `Store` |
| `audit` | 自动敏感字段清洗、基于 SHA-256 哈希链防篡改的安全审计日志 |
| `feature` | 无锁动态特性开关、一致性哈希灰度放量以及平台级紧急熔断开关 `KillSwitch` |
| `lifecycle` | 按依赖顺序启动与失败回滚、逆序优雅停机以及聚合就绪探针 |
| `httpx` | 适配器 HTTP 运行时：设备配置、可持久化 `SessionJar`、粘性 `ProxyPool`、请求签名与自动解压 |
| `protocol` | 统一 REST/IPC 响应信封 `Envelope[T]`、分页模型、全双工实时帧 `Frame` 与节点 HMAC 鉴权 |
| `domain/tenant` | 多租户模型、工作空间、RBAC 角色/权限、订阅方案与配额准入检查 |
| `domain/cluster` | 集群节点拓扑模型、调度评分与 Epoch 栅栏租约校验 |
| `domain/catalog` | 统一的目录领域模型（商品、场次、SKU 及库存快照） |
| `domain/account` | 平台账号会话、脱敏实名身份与收货地址模型 |
| `domain/order` | 两阶段下单准备凭证 `PrepareToken`、订单状态机与零托管支付交接模型 |
| `domain/task` | 分布式任务规格、目录规则校验与确定性生命周期状态机 |
| `spi` | 平台适配器元数据 `Descriptor`、能力位标记、职责分离的 SPI 接口契约与全局 `Registry` |
| `spi/challenge` | 平台无关的验证描述 `Spec`、结果载荷 `Answer`、`Handler` 契约与优先级降级 `Router` |
| `spi/spitest` | 面向外部平台适配器的可复用标准契约校验测试套件 `VerifyProvider` |
| `notify` | 按类别与优先级路由、支持风暴去重与可插拔发送器契约的通知调度引擎 |
| `client` | 客户端无锁响应式 `StateStore`、双模 IPC `Bridge`、桌面通知后端与交互式验证处理器 |

## 开发、静态检查与 `justfile` 工作流

仓库内置跨平台 [`justfile`](justfile)、**golangci-lint v2** 配置（[`.golangci.yml`](.golangci.yml)）以及基于 AST 的架构与安全不变量检查器（[`arch_test.go`](arch_test.go)）：

```bash
just check         # 日常提交门禁：gofmt -s、go.mod 零外部依赖校验、go vet、AST 分层/无 CGO/DTO 脱敏检查、单测、golangci-lint v2
just ci            # 完整 CI 门禁：check + staticcheck + govulncheck + 6 平台 CGO_ENABLED=0 交叉编译矩阵
just arch          # 强制校验五层单向依赖 DAG、零外部依赖、零 CGO 导入、包注释完整性及 DTO 敏感字段封装
just lint          # 运行 golangci-lint v2（优先使用本地二进制，未安装时自动回退至 go run）
just staticcheck   # 运行 staticcheck 静态分析
just vuln          # 运行官方 govulncheck 漏洞扫描
just coverage      # 生成 coverage.out 与 HTML 覆盖率报告
just tools         # 可选：将 golangci-lint v2、staticcheck、govulncheck 安装至本地 GOBIN/GOPATH
```

## 开源许可

基于 [Apache License, Version 2.0](LICENSE) 许可发布。
