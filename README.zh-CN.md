# Bryfo

[English](README.md) | **简体中文**

Bryfo 是一个现代化的 **隐私优先、AI 原生开源邮件工作台**，采用 **Go 单二进制后端 (`cmd/bryfo`) + React 19 / HeroUI v3 PWA 前端 + PostgreSQL 17 (`pgvector`) + Valkey 8 (`Asynq`)** 架构，原生支持 **自托管 (`self_hosted`)** 与 **多租户商业化云托管 (`cloud`)** 双部署模式，以 **MIT** 协议开源。

---

## 核心特性

- **多账号同步与完整邮件工作流**
  - 支持标准 IMAP/SMTP（内置常用邮箱预设）及 Google / Microsoft XOAUTH2 授权接入。
  - 原生 RFC 2177 IMAP `IDLE` 实时推送（支持 25 分钟自动 `DONE` 续期与云端活跃窗口分级调度）及全链路流式拉取（`fetchCmd.Next()`）。
  - 支持自定义文件夹、定时发送、撤回发送（`<= 60s` Valkey 令牌）、自动化规则引擎、模板、线程内部备注、联系人自动采集、iCal RSVP (`METHOD:REPLY`)、延迟提醒（Snooze）与 RFC 8058 一键退订。
- **纵深防御与企业级安全架构**
  - **`netguard` SSRF 防护**：预解析 DNS 并阻断回环、私网、CGNAT（`100.64.0.0/10`）、云元数据（`169.254.169.254` / `fd00:ec2::254`）等保留网段，直连校验后的字面量 IP 彻底杜绝 DNS Rebinding；用户 BYOK AI 请求强制锁定严格公网拨号（`ForcePublicOnly`）。
  - **加密与密钥轮换**：密码采用 Argon2id（`t=3, m=64MiB, p=2`），敏感凭据采用多密钥 AES-256-GCM `KeyRing`（`CREDENTIALS_ENCRYPTION_KEYS`）信封加密，支持 `bryfo rotate-keys` 对全部 5 张核心加密表及在线 Valkey `privacy:sess:*` 与 `totp:pending:*` 密文无损轮换。
  - **认证、Step-Up 2FA 与沙盒隔离**：TOTP 双因素认证（Valkey 防重放 + 10 个一次性恢复码）、OIDC SSO、会话绑定的 `X-Bryfo-Step-Up` 高危操作二次验证（失败锁定保护）、`bryfo_session` HttpOnly Cookie、CSRF 严格源校验与可信代理边界（`TRUSTED_PROXIES`），附件/BIMI/收据采用 `SandboxMediaCSP` 并在前端通过 PDF.js `<canvas>` Worker 安全预览，同时默认输出 `X-Robots-Tag: noindex, nofollow` 防止自托管实例被搜索引擎收录。
  - **GDPR 合规**：一键导出 `.zip`（含 `mail.mbox`、`messages_metadata.json`、`contacts.json`、`manifest.json`）、支持最高 `256 MiB` / `2,000` 封邮件的 `.eml`/`.mbox` 导入，以及原子级级联删除（`DeleteUserCascade`）。
- **AI 混合检索、隐私脱敏引擎与 MCP 服务**
  - **混合检索**：融合 `pg_trgm` 词法匹配与 `pgvector` HNSW 向量余弦相似度（`vector`/`halfvec`），通过 RRF（`k=60`，语义权重 `1.2`）排序。
  - **双向 PII 隐私护盾**：内置 7 类 RE2 + 数学校验规则（邮箱、手机号、GB 11643-1999 身份证号、Luhn 银行卡号、上下文 `OTP`、密钥/JWT/DB URI/PEM、`IP`）及可叠加的 `UserPrivacyOverlay`；配合加密 Valkey 会话映射、6 轮 Magpie 工具调用加解密闭环与 `StreamUnmasker` 边界防泄漏流式还原。
  - **双轨 AI（Site / BYOK）与 MCP `/mcp`**：支持平台额度与用户自带 Key（BYOK）；内置 MCP Streamable HTTP 服务（`bryfo-mail` v0.2.0），提供 12 个标准工具、4 级权限作用域（`read_only` / `draft_only` / `confirm_write` / `full`）、`<untrusted_email_content>` 注入隔离及 `apply_privacy_filter` Token 级脱敏。
- **内容寻址存储与双币种商业化计费（Cloud 模式）**
  - 基于 SHA-256（`sha256/<2>/<2>/<sha256>`）的对象去重与两阶段墓碑 GC（1 小时宽限期 + `FOR UPDATE SKIP LOCKED` 安全清扫），支持本地磁盘或 S3 / R2 / Garage / OSS 与按需流式下载（上限 35 MiB，7 天缓存）。
  - 可选 `BILLING_ENABLED=true` 开启商业化计费：精确 `int64` + `shopspring/decimal` 运算、双币种（`CNY` 与 `USD`）定价、双积分池（优先扣减即将过期的 `credit_buckets`，再扣减 `paid_credits`）、幂等 `credit_ledger` 账本、订阅升降级按日折算预览，以及 Fail-Closed 验证的 Stripe / 支付宝 / 微信支付 V3 / EPay 回调。
- **HeroUI v3 现代化界面、中英双语与 PWA**
  - 内置 **5 套主题皮肤**（`default`、`glass`、`mouve`、`brutalism`、`contrast` WCAG AAA）× 3 种明暗模式（`light` / `dark` / `system`），支持英文（`en`）与简体中文（`zh-CN`）、SSE 实时同步、PWA 离线安装与 Web Push（VAPID）通知。

---

## 文档导航

| 文档 | 内容说明 |
| :--- | :--- |
| [系统架构文档](docs/ARCHITECTURE.md) | 整体拓扑 Mermaid 图、`APP_MODE` 运行模式，以及同步/IDLE、发送撤回、Blob 去重 GC、AI 混合检索与 PII 脱敏、计费回调核心数据流 |
| [API 参考文档](docs/API.md) | 完整 REST (`/api/v1`)、SSE (`/api/v1/events`)、MCP Streamable HTTP (`/mcp`) 端点、`X-Bryfo-Step-Up` 头、速率限制与管理后台接口 |
| [托管邮局 API 契约](docs/MAILSERVER_API_CONTRACT.md) | Stalwart v1.2.1 JMAP 托管邮局管理端与用户端接口、DNS 验证与错误码规范 |
| [部署与运维指南](docs/DEPLOYMENT.md) | 加固 Docker Compose 部署、`BRYFO_*` 环境变量、`bryfo migrate` / `rotate-keys`、`self_hosted` 与 `cloud` 差异、S3/OIDC/支付回调、Prometheus/Grafana 监控及加密备份恢复 |
| [生产运维手册](docs/operations.md) | 生产升级回滚、异机灾难恢复演练、密钥轮换、Valkey 内存排障及 Nginx/Caddy 反向代理示例 |
| [商业化云架构设计](docs/commercial-architecture.md) | 多租户 `cloud` 双积分池账本、双币种网关、S3 按需拉取、分级 IMAP IDLE 与独立 `/admin/*` 管理后台架构 |
| [隐私与数据处理说明](docs/PRIVACY.md) | 全链路用户隐私数据处理说明（`v2026-11`）：凭据加密、AI 双向脱敏、向量检索、MCP 权限控制、保留周期与 GDPR 导出/彻底删除 |
| [安全架构与漏洞披露](docs/SECURITY.md) | 威胁模型、`netguard` 防 SSRF、CSP/PDF.js 沙盒、CSRF 与可信代理校验、密钥轮换、Fail-Closed 支付验签及漏洞披露策略 |
| [工程规范与避坑铁律](AGENTS.md) | 架构分层边界、安全红线、HeroUI v3 / 移动端规范与自动化测试要求 |
| [贡献指南](CONTRIBUTING.md) | 本地开发环境、统一 `Makefile` 命令、代码边界与 PR 检查表 |
| [行为准则](CODE_OF_CONDUCT.md) | Contributor Covenant v2.1 社区行为准则 |

---

## 快速开始（Docker Compose 生产部署）

1. **配置环境变量**

   ```bash
   cd deploy
   cp .env.example .env
   chmod 600 .env
   ```

   仅需填写极简引导参数（`APP_PUBLIC_URL`、`TRUSTED_PROXIES`、`POSTGRES_PASSWORD`、`CREDENTIALS_ENCRYPTION_KEYS` 及可选初始管理员 `BOOTSTRAP_ADMIN_*`）；其余集成（OIDC、Google/Microsoft XOAUTH2、Turnstile、S3 对象存储、系统 SMTP、Stalwart 托管邮局及收款网关）均可在登录 `/admin/*` 后热更新配置。

2. **启动加固栈**

   ```bash
   docker compose up -d --build
   ```

3. **配置反向代理**

   容器默认监听 `127.0.0.1:8080`（可通过 `BRYFO_LISTEN_HOST` 与 `BRYFO_HTTP_PORT` 调整）并以非特权用户（`bryfo:bryfo`）和只读根文件系统运行。请在 Nginx 或 Caddy 中配置 HTTPS 终结并转发至 `127.0.0.1:8080`，同时**务必对 SSE 接口关闭代理缓冲**（`/api/v1/events` 与 `/api/v1/ai/conversations/*/messages` 需设置 `proxy_buffering off` 与 `X-Accel-Buffering: no`）。详细配置示例请参考 [部署与运维指南](docs/DEPLOYMENT.md)。

---

## 本地开发

仓库根目录提供统一的 [Makefile](Makefile) 简化日常开发、迁移检查与测试流程：

```bash
# 1. 启动本地 PostgreSQL 17 (pgvector) 与 Valkey 8（分别暴露在 127.0.0.1:5432 与 :6379）
make dev-infra

# 2. 查看数据库迁移状态与预览待执行 SQL
make migrate-status
make migrate-dry-run

# 3. 启动 Go 后端服务（默认同时运行 API 与 Worker）
make dev-backend

# 4. 在另一终端启动 Vite 前端开发服务器（默认监听 :5173）
make dev-frontend
```

### 常用工程命令

```bash
make lint        # 运行 go vet ./... 与前端 tsc -b 类型检查
make test        # 运行 Go 单元测试与 Vitest 前端测试
make test-race   # 使用 -race 竞态检测器运行 Go 测试
make build       # 构建前端产物并输出 Go 单文件二进制到 bin/bryfo
make e2e         # 运行 Playwright 端到端测试
make backup      # 调用 scripts/backup.sh 执行（可选 age 加密的）备份
```

---

## 开源协议与安全反馈

- 本项目基于 [MIT License](LICENSE) 开源。
- 如发现安全漏洞，请勿公开提交 Issue 或 PR，请按照 [安全文档](docs/SECURITY.md)（及 [SECURITY.md](SECURITY.md)）中的指引通过 GitHub Security Advisories 私密报告。
