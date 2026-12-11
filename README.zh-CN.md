# tix-shared

[English](README.md) | **简体中文**

**Tix** 分布式多节点 SaaS 平台、跨平台 **MyGo** 前端客户端以及票务/商城平台自定义封装 SDK/SPI 适配器的 Go 核心共享模块库。

关于分层边界、依赖规则、统一编解码与防腐层（`codec`）设计、多渠道通知路由、SPI 契约与 `MyGo` 客户端集成架构，请参阅 [ARCHITECTURE.md](ARCHITECTURE.md)。

## 核心特性

- **纯 Go 实现、零第三方依赖膨胀（`CGO_ENABLED=0`）：** 全部模块完全基于 Go 标准库（`go 1.24+`）构建，确保云端 SaaS 控制面、分布式工作节点、`tix-api-*` 平台适配器仓库以及跨平台 `MyGo` 客户端（`windows`、`darwin`、`linux` 的 `amd64`/`arm64` 架构）零依赖冲突与极速交叉编译。
- **统一序列化编解码与防腐层模块（`codec`）：** 将通用序列化（禁用 HTML 转义的 URL 安全 JSON、严格未知字段校验 JSON、排序键确定性 Canonical JSON、结构体到 `url.Values`/`x-www-form-urlencoded` 表单编码、防解压炸弹的 `gzip`/`zlib`/`deflate` 报文编解码、流式 `NDJSON`）与防腐层（ACL）深度融合——原生吸收上游平台数字/字符串多态 ID、PHP 空数组 `[]` 顶替空对象 `{}`、双重转义内嵌 JSON 字符串、秒/毫秒/无时区 UTC+8 时间戳、无浮点精度损失的金额字符串解析、HTTP 200 业务错误码本（`CodeBook`）与风控响应头（如 `x-bili-gaia-vvoucher`）拦截映射、被动提取 HTTP `Date` 校准服务端时钟，以及去重式上游契约漂移检测（`DriftCollector`）。
- **多渠道通知与告警集成（`notify`）：** 内置按业务类别与优先级的并发扇出路由器、告警风暴抑制去重窗口，以及 10 种开箱即用的纯 Go 推送渠道：**Bark**（支持 iOS `timeSensitive`/`critical` 专注模式突破与收银台跳转）、**PushPlus**、**Server酱（FTQQ）**、**钉钉自定义机器人**（支持 HMAC-SHA256 加签与 `actionCard` 一键支付按钮）、**飞书/Lark 机器人**（支持 HMAC-SHA256 加签）、**企业微信机器人（WeCom）**、**Telegram Bot**（支持内联收银台跳转按钮）、**防 SSRF 签名 Webhook**、**SMTP 邮件**（同时支持 465 隐式 SSL/TLS 与 587 STARTTLS 及防 CRLF 头注入）以及 **MyGo 桌面弹窗与封闭内置音轨（`zako`、`alarm`、`chime`）**。
- **生产级 SaaS 与分布式容错模块：** 非对称 Ed25519 公钥验签无状态令牌与哈希前缀 API Key（`authx`）、防并发/故障转移重复下单的幂等协调器（`idempotency`）、自动脱敏且基于 SHA-256 哈希链防篡改的安全审计日志（`audit`）、平台级紧急熔断开关（Kill-Switch）与一致性哈希灰度特性开关（`feature`）、按依赖顺序启停回滚与 `/healthz` 聚合探针的生命周期管理器（`lifecycle`）。
- **职责分离的平台 SPI 与 MyGo 双模客户端桥接：** 基于能力位（`spi.Capability`）细分的适配器契约及 `spi/spitest.VerifyProvider` 一致性测试套件；配合 `client.Bridge` 基于 `atomic.Pointer` 的无锁快照 `StateStore`（支撑 Native Go UI 60/120 FPS 渲染）、`mygo.Bind()` TypeScript IPC 绑定方法、`notify.DesktopBackend` 原生集成与交互式验证回传通道。

## 模块总览

| 包路径 | 职责说明 |
| --- | --- |
| `version` | 构建元信息、SemVer 2.0 解析以及 SPI/节点通信协议版本兼容性校验 |
| `errx` | 统一错误码体系、`RetryClass` 恢复策略指令、HTTP 状态码映射与脱敏 JSON 序列化 |
| `id` | 带资源前缀的字典序时间可排序 128 位 ID（`tsk_...`、`ord_...`、`nod_...`）与 64 位 `Snowflake` 生成器 |
| `clock` | `Clock` / `FakeClock` 抽象与基于最小 RTT 窗口滤波的 `SyncedClock`（支持提前量发包时间计算 `LocalFireTime`） |
| `money` | 基于最小货币单位（分/日元等）的 ISO-4217 精确金额表示与防溢出算术运算 |
| `secret` | 自动全局脱敏的 `secret.String` 与支持密钥轮换及租户上下文绑定（AAD）的 AES-256-GCM 信封加密 `KeyRing` |
| `codec` | 统一编解码与防腐层：URL 安全/严格/规范化 JSON、结构体表单编码、`gzip`/`zlib`/`deflate` 解压、流式 `NDJSON`、多态容错 `Flex*` 类型、`CodeBook` 错误码/风控头转换器与契约漂移收集器 `DriftCollector` |
| `ctxmeta` | 多租户身份、节点/任务关联信息与 W3C `traceparent` 的 Context 及 HTTP Header 透传 |
| `logx` | 自动提取 `ctxmeta` 的 `log/slog` 处理器、敏感字段清洗与支持实时流式订阅的内存环形日志缓冲 `RingBuffer` |
| `telemetry` | 零依赖链路追踪与指标门面，内置零开销 `NoopProvider` 与内存快照导出器 `MemoryProvider` |
| `config` | JSON 文件 + `TIX_*` 环境变量覆盖加载、可读 `Duration`、结构体校验以及无锁热更新 `Store[T]` |
| `eventbus` | 泛型类型安全 `Topic[T]` 发布/订阅总线，支持丢弃旧帧/新帧等非阻塞背压策略 |
| `resilience` | 抖动指数退避重试 `Retry`、三态熔断器 `Breaker`、分键令牌桶限流 `KeyedLimiter` 与泛型请求合并 `Singleflight` |
| `authx` | Ed25519 密钥轮换 `tix.v1` 访问令牌与带环境前缀的 SHA-256 哈希 API Key（`tix_live_...`、`tix_node_...`） |
| `idempotency` | 确定性下单幂等键推导、Canonical JSON 请求指纹校验与原子抢占/结果重放 `Store` |
| `audit` | 自动敏感词清洗、基于 SHA-256 前后哈希链防篡改的多租户与节点安全审计日志（含 `VerifyChain` 校验） |
| `feature` | 无锁动态特性开关、基于一致性哈希的万分比灰度放量以及平台/接口级紧急停机开关 `KillSwitch` |
| `lifecycle` | 按依赖序启动、失败自动逆序回滚、逆序优雅停机与 `/healthz` 组件健康度聚合探测 |
| `httpx` | 平台 SDK 专用 HTTP 运行时：设备指纹 `DeviceProfile`、可持久化加密导出的 `SessionJar`、粘性代理池 `ProxyPool`、表单/JSON 编码、自动压缩包解码与请求签名 `Signer` |
| `protocol` | REST/IPC 统一响应信封 `Envelope[T]`、分页模型、全双工实时帧 `Frame` 以及节点 HMAC 鉴权 |
| `domain/tenant` | SaaS 租户、工作空间、RBAC 角色与权限掩码、订阅套餐与并发配额准入检查 |
| `domain/cluster` | 控制节点、共享/独享工作节点与 `MyGo` 本地边缘节点模型、节点调度评分与 Epoch 栅栏租约校验 |
| `domain/catalog` | 统一的演出票务与商城商品、场次、票档/SKU 及高频库存快照模型 |
| `domain/account` | 平台账号会话状态、脱敏实名观演人身份与收货地址模型 |
| `domain/order` | 两阶段下单准备凭证 `PrepareToken`（含过期与价格上限保护）、订单状态与零托管收银台 `PaymentInfo` |
| `domain/task` | 分布式抢购/监控任务聚合根、商品规则前置校验与确定性生命周期状态机 |
| `spi` | 平台适配器元数据 `Descriptor`、能力位掩码、职责分离的适配器接口契约与全局注册表 `Registry` |
| `spi/challenge` | 平台无关的风控/验证描述 `Spec`、结果载荷 `Answer`、`Handler` 接口与优先级降级路由器 `Router` |
| `spi/spitest` | 面向 `tix-api-*` 平台适配器仓库的一行式标准契约校验测试套件 `VerifyProvider` |
| `notify` | 多渠道并发通知引擎（Bark、PushPlus、Server酱、钉钉、飞书、企业微信、Telegram、防 SSRF 签名 Webhook、SMTP、MyGo 桌面通知与内置音效） |
| `client` | `MyGo` 客户端无锁响应式 `StateStore`、`Bridge` 控制器、`notify.DesktopBackend` 原生桥接与交互式验证处理器 |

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
