<div align="center">
  <a href="https://bryfo.com">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/banner-dark.svg" />
      <source media="(prefers-color-scheme: light)" srcset="./docs/assets/banner-light.svg" />
      <img alt="Bryfo — 集中管理所有邮箱，用 AI 提效，敏感信息不外发。" src="./docs/assets/banner-light.svg" width="100%" />
    </picture>
  </a>

  <br />

  <p>
    <a href="./README.md">English</a> · <strong>简体中文</strong>
  </p>

  <p>
    <a href="https://bryfo.com"><strong>官方网站</strong></a> ·
    <a href="https://app.bryfo.com"><strong>Bryfo 云端版</strong></a> ·
    <a href="https://docs.bryfo.com/zh"><strong>完整文档站</strong></a> ·
    <a href="#快速开始"><strong>2 分钟自建</strong></a> ·
    <a href="#系统架构"><strong>系统架构</strong></a> ·
    <a href="./docs/API.md"><strong>API 与 MCP</strong></a> ·
    <a href="./SECURITY.md"><strong>安全策略</strong></a>
  </p>

  <p>
    <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-2563eb?style=flat-square" alt="MIT License" /></a>
    <a href="https://github.com/bryfo/bryfo/releases"><img src="https://img.shields.io/github/v/release/bryfo/bryfo?style=flat-square&color=0f172a" alt="Release" /></a>
    <a href="https://github.com/bryfo/bryfo/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/bryfo/bryfo/ci.yml?branch=main&style=flat-square&label=CI" alt="CI Status" /></a>
    <a href="https://github.com/bryfo/bryfo/actions/workflows/release.yml"><img src="https://img.shields.io/badge/GHCR-amd64%20%7C%20arm64-0ea5e9?style=flat-square&logo=docker&logoColor=white" alt="Multi-arch GHCR" /></a>
    <img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.26" />
    <img src="https://img.shields.io/badge/React-19-149ECA?style=flat-square&logo=react&logoColor=white" alt="React 19" />
  </p>
</div>

<br />

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/workspace-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="./docs/assets/workspace-light.png" />
    <img alt="Bryfo 统一收件箱工作台" src="./docs/assets/workspace-light.png" width="100%" />
  </picture>
</div>

<details>
  <summary><strong>查看内置 <code>/admin</code> 管理控制台预览</strong>（热更新配置 OIDC、AI 模型路由、S3/R2 存储、Stalwart 托管邮局与安全策略）</summary>
  <br />
  <img alt="Bryfo 管理控制台" src="./docs/assets/admin-dark.png" width="100%" />
</details>

---

## 项目简介

**Bryfo** 是一个现代化的**隐私优先、AI 原生开源邮件工作台**，采用 **Go 单二进制后端 (`cmd/bryfo`) + React 19 / HeroUI v3 PWA 前端 + PostgreSQL 17 (`pgvector`) + Valkey 8 (`Asynq`)** 构建。

全部核心代码基于 **MIT 协议**开源，通过 `DEPLOYMENT_MODE` 原生支持三种运行形态：

- **`self_hosted`（默认自托管模式）** — 关闭计费、本地无配额限制、4 行极简 `.env` 启动、支持本地磁盘或 S3/R2 存储、邀请码 / OIDC 注册、常驻 IMAP `IDLE`，并可选接入内网私有大模型（Ollama / vLLM）。
- **`cloud`（多租户云服务模式）** — 支持订阅配额、人民币与美元（`CNY` / `USD`）双币种支付与双积分池账本、6 位邮件验证码开放注册 + Cloudflare Turnstile、S3/R2 去重存储与 `> 2 MiB` 大附件按需流式拉取，以及活跃窗口分级 IMAP `IDLE`。
- **`local`（原生客户端 / 零 Redis SQLite 模式）** — 内置纯 Go SQLite（`DATABASE_URL=sqlite://./data/bryfo.db`）、FTS5 全文检索与进程内 `localbus` 事件/队列总线，无需 PostgreSQL 与 Valkey 即可单二进制运行，或以纯 API 模式（无内嵌 `web/dist`）集成至统一 **Bryfo Flutter** 桌面/移动端客户端（`client/`）。

---

## 核心能力

| 维度 | 开箱即用特性 |
| :--- | :--- |
| **全协议多邮箱统一收件** | 支持标准 `IMAP/SMTP`（内置 Gmail、Outlook、飞书、腾讯企业邮、QQ、iCloud、Fastmail 预设）、Google / Microsoft `XOAUTH2`，以及内置 **Stalwart v1.2.1** JMAP 托管自建邮局控制面（`/admin/mailserver`）。支持 RFC 2177 `IDLE` 实时推送、有界流式同步（`fetchCmd.Next()`）、发送撤回（`0–30s`）、定时发送、无人回复跟进提醒（`等回复`）、陌生发件人准入门禁（`Screener`）、沉浸式订阅杂志阅读流（`The Feed`）、订阅体检与 RFC 8058 批量退订、规则引擎、邮件模板、线程私密备注、稍后处理（Snooze）与 iCal 日历回复（`METHOD:REPLY`）。 |
| **五端统一原生客户端（`client/`）** | 基于单一 **Flutter** 代码库全面替代原 Electron（`desktop/`）与 Kotlin WebView（`mobile/android/`）外壳，覆盖 **Linux、macOS、Windows、Android（`dev.bryfo.mobile`，`minSdk 26`）与 iOS**。统一接入 **Bryfo 云端**、**自托管实例**（PKCE OAuth 回跳与 TLS 证书指纹固定）与内嵌零 Redis **本地 SQLite** 引擎（纯 Go `local_lite` 侧车 / 纯 API `mobilecore.aar`，零 `web/dist` 体积开销）。提供双层邮件渲染、5 套 `DESIGN.md` 皮肤、加密持久化 Cookie、**网页端 → 本地端一键迁移**、`gzip` 高速启动 Linux AppImage + `16x16`–`512x512` 标准 hicolor 图标、macOS 通用 `.dmg`/`.zip`、Windows Inno Setup 安装包与便携 zip，以及自动化 Android APK/AAB 发布（`desktop-release.yml`、`android-release.yml`）。 |
| **敏感信息不外发的 AI 辅助** | 发往云端大模型前，先经纯 Go 双向 PII 脱敏引擎（自动识别邮箱、手机号、GB 11643-1999 身份证号、Luhn 银行卡号、上下文验证码 `OTP`、API 密钥/JWT/PEM/数据库串、`IP`）及个人自定义 `UserPrivacyOverlay` 规则替换为占位符；映射表经 AES-256-GCM 加密暂存于 Valkey，流式响应经 `StreamUnmasker` 无缝还原。支持脱敏学习已发邮件个人写作风格、可选的收信自动预拟回复草稿（`is_ai_predraft`，仅存草稿、绝不自动发出）、每日早晚及即时 `AI 简报`（支持一键归档非待办邮件）、一句话自然语言生成过滤规则、平台模型池与 **0 点数消耗的用户自带 Key（BYOK）**。 |
| **混合检索与原生 MCP (`/mcp`)** | 融合 `pg_trgm` 词法检索与 `pgvector` HNSW 向量检索（`vector` / `halfvec`），经 RRF（`k=60`）重排（`local` 模式下使用 SQLite FTS5），同时覆盖邮件正文与 `<= 2 MiB` 本地常见附件内容（`.txt`、`.csv`、`.html`、`.docx`、`.xlsx`、`.pptx`、`.pdf`）。内置 Streamable HTTP MCP 服务（`bryfo-mail` v0.2.0），提供 12 个邮件工具、4 级权限作用域（`read_only`、`draft_only`、`confirm_write` 人工审批、`full`）、`<untrusted_email_content>` 提示词注入隔离与 Token 级隐私过滤。 |
| **纵深安全基线** | 套接字级 `netguard` 防 SSRF 与防 DNS 重绑定拨号器（用户 BYOK 强制锁定纯公网 `ForcePublicOnly`）、Argon2id 密码哈希、支持无停机 `bryfo rotate-keys` 轮换的多版本 AES-256-GCM `KeyRing`、**WebAuthn 通行密钥（Passkeys）**（无密登录、Step-Up 验证、Signal API `404` 同步清理与克隆检测）、防重放 TOTP 2FA、OIDC SSO、会话绑定 `X-Bryfo-Step-Up` 二次验证、`SandboxMediaCSP` 附件沙盒 + PDF.js `<canvas>` 隔离预览，以及 GDPR / 迁移包 `.zip` 导出与级联擦除。 |
| **克制顺手的现代界面** | 内置 **5 套主题皮肤**（`contrast` [默认，WCAG AAA]、`default`、`glass`、`mouve`、`brutalism`）× 3 种明暗模式（`light` / `dark` / `system`），中英双语（`en` / `zh-CN`）、全键盘流操作（`j`/`k`、`e`、`Cmd+K`）、长列表虚拟化、物理分包的独立 `/admin/*` 控制台、离线 PWA 与 VAPID Web Push 通知。 |

---

## 系统架构

```mermaid
flowchart LR
  Client["Web PWA · 移动端 · MCP 客户端"] --> API["Bryfo 单二进制 (Go 1.26)\nAPI · SSE · /mcp · Asynq Worker"]
  API --> PG[("PostgreSQL 17\npg_trgm + pgvector HNSW")]
  API --> VK[("Valkey 8\n会话 · 队列 · 加密脱敏映射")]
  API --> Store[("SHA-256 去重对象存储\n本地磁盘或 S3 / R2")]
  API --> NetGuard["netguard 安全拨号器\n防 SSRF 与防 DNS 重绑定"]
  NetGuard --> Mail["外部 IMAP / SMTP / XOAUTH2\n或托管 Stalwart v1.2.1 邮局"]
  NetGuard --> AI["双向 PII 隐私护盾\n站点模型池或用户 BYOK"]
```

---

## 快速开始

Bryfo 将静态 `.env` 压缩至极简的基础设施引导与初始管理员配置；OIDC 单点登录、Google/Microsoft XOAUTH2、Cloudflare Turnstile、S3/R2 对象存储、系统发信 SMTP、AI 服务商与模型定价、Stalwart 托管邮局及支付网关，均在登录 **`/admin` 管理控制台**后加密保存并经 Valkey Pub/Sub 实时热生效。

### 1. 下载 `docker-compose.yml` 与 `.env`

无需克隆整个源码仓库，新建目录直接下载即可：

```bash
mkdir bryfo && cd bryfo
curl -fsSLO https://raw.githubusercontent.com/bryfo/bryfo/main/docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/bryfo/bryfo/main/.env.example -o .env
chmod 600 .env
```

编辑 `.env` 填入数据库/加密密钥与**首次启动的初始管理员账号密码**：

```dotenv
DEPLOYMENT_MODE=self_hosted
APP_PUBLIC_URL=https://mail.example.com
POSTGRES_PASSWORD=<通过 openssl rand -hex 24 生成>
CREDENTIALS_ENCRYPTION_KEYS=1:<通过 openssl rand -base64 32 生成>
BOOTSTRAP_ADMIN_EMAIL=admin@example.com
BOOTSTRAP_ADMIN_PASSWORD=<8-128 位高强度密码>
```

> **必读 — 初始管理员账号与局域网 HTTP 说明**：
> - **无内置默认账号密码**：Bryfo **不存在 `admin/admin` 等硬编码默认口令**，且 `self_hosted` 默认开启**仅限邀请码注册**（`open_registration = false`）。首次启动空库（`users` 表为空）时，程序会读取 `BOOTSTRAP_ADMIN_EMAIL` 与 `BOOTSTRAP_ADMIN_PASSWORD`（`8–128` 个字符，禁止使用占位符 `ChangeMe123!`）自动创建首个 `admin` 管理员账号。如果你已经先启动了容器却未填写这两项，只需补进 `.env` 后执行 `docker compose up -d app` 即可补建；首次登录成功后可将 `.env` 中的 `BOOTSTRAP_ADMIN_PASSWORD` 删除。
> - **局域网 HTTP 直连 vs. 公网 HTTPS 反代**：`APP_PUBLIC_URL` 必须与你在浏览器地址栏实际打开的协议、域名/IP 和端口完全一致（以 `https://` 开头会自动启用 `Secure` Cookie 并校验同源 CSRF）。若在 NAS 或内网无反代直接访问 `http://192.0.2.10:8080`，请将 `.env` 中的 `BRYFO_LISTEN_HOST` 设为 `0.0.0.0`，并将 `APP_PUBLIC_URL` 设为 `http://192.0.2.10:8080`。
> - **Compose 编排选型**：根目录 [`docker-compose.yml`](./docker-compose.yml) 默认拉取经 Cosign 签名的多架构镜像（`ghcr.io/bryfo/bryfo:latest`，支持 `linux/amd64`、`linux/arm64`），适合命令行、1Panel、Portainer、Dockge 与 NAS。公网生产安全加固版（只读根文件系统、`cap_drop: ALL`、内存限额及 Stalwart 邮局 / BGE-M3 向量 Sidecar 编排）请使用 [`deploy/docker-compose.yml`](./deploy/docker-compose.yml)，详见 **[在线文档站 docs.bryfo.com/zh](https://docs.bryfo.com/zh)** 与 [部署指南](./docs/DEPLOYMENT.md)。

### 2. 启动服务并首次登录

```bash
docker compose up -d
```

打开 `APP_PUBLIC_URL`，使用刚才设置的 `BOOTSTRAP_ADMIN_EMAIL` 与 `BOOTSTRAP_ADMIN_PASSWORD` 登录；建议先在 **设置 -> 安全** 开启 **TOTP 两步验证（2FA）**，随后进入 **`/admin`** 生成团队注册邀请码或热配置 S3、OIDC、XOAUTH2 与 AI 模型池。

### 3. 配置 HTTPS 反向代理

容器默认以非 root 用户（`bryfo:bryfo`）与只读根文件系统监听 `127.0.0.1:8080`（可通过 `BRYFO_LISTEN_HOST` / `BRYFO_HTTP_PORT` 修改）。使用 Nginx 或 Caddy 反代至 `127.0.0.1:8080` 时，**请务必对 SSE 路由关闭响应缓冲**（`/api/v1/events` 与 `/api/v1/ai/conversations/*/messages` 需开启 `proxy_buffering off` / `X-Accel-Buffering: no`）。完整配置模板见 [部署与运维指南](./docs/DEPLOYMENT.md)。

---

## 本地开发

根目录提供统一的 [Makefile](./Makefile)：

```bash
make dev-infra         # 启动本地 PostgreSQL 17 (pgvector) 与 Valkey 8
make migrate-status    # 查看数据库迁移状态与 SHA-256 校验和
make dev-backend           # 启动 Go API + Asynq Worker
make dev-frontend          # 启动 Vite 前端开发服务 (:5173)
make client-analyze        # 运行 Flutter 客户端静态分析 (client/)
```

```bash
make lint                  # 运行 go vet ./... 与前端 tsc -b 类型检查
make test                  # 运行 Go 单元测试与 Vitest 前端测试
make client-test           # 运行 Flutter 客户端组件与单元测试
make test-race             # 开启 -race 竞态检测运行 Go 测试
make e2e                   # 运行 Playwright 端到端 UI/UX 与安全测试套件
make build                 # 构建前端静态资源与 Go 单文件二进制 (bin/bryfo)
make build-sidecar         # 构建纯 Go local_lite 侧车至 client/build/sidecar/
make build-mobilecore-aar  # 构建纯 API mobilecore.aar（无 web-dist）至 client/android/app/libs/
make client-linux          # 构建 Go 侧车与 Flutter Linux 发布包
make client-android-debug  # 通过 Flutter 构建 Android arm64 Debug APK
make client-android-release # 通过 Flutter 构建 Android 分架构 Release APK
make client-icons          # 从 client/assets/icons/ 重新生成跨平台 Flutter 应用图标
```

---

## 文档导航

| 文档 | 内容说明 |
| :--- | :--- |
| [工作台与 AI 使用指南](./docs/USER_GUIDE.md) | 邮箱接入、`Screener`、`The Feed`、`AI Briefs`、混合搜索语法、双向脱敏、`0` 积分 BYOK、`/mcp` 接入与快捷键速查 |
| [管理后台配置手册](./docs/ADMIN_GUIDE.md) | 首次启动后 9 大 `/admin/*` 工作台热配置指南、`X-Bryfo-Step-Up` 提权、OIDC/XOAUTH2/S3/AI 路由与蓝队熔断开关 |
| [系统架构指南](./docs/ARCHITECTURE.md) | 模块拓扑、`APP_MODE` 拆分部署、IDLE 同步、SHA-256 去重与 GC、AI 混合检索与双向脱敏数据流 |
| [部署与运维指南](./docs/DEPLOYMENT.md) | Docker Compose 扩展编排（Stalwart 邮局与 TEI 向量服务）、`BRYFO_*` 变量、S3/OIDC 配置、Prometheus/Grafana 监控与 `age` 加密备份 |
| [生产运维手册](./docs/operations.md) | 升级回滚、异机灾难恢复演练、`bryfo rotate-keys` 无停机密钥轮换与反代排障 |
| [API 与 MCP 参考](./docs/API.md) | REST (`/api/v1`)、SSE (`/api/v1/events`)、Streamable HTTP MCP (`/mcp`)、`X-Bryfo-Step-Up` 与错误码契约 |
| [托管邮局 API 契约](./docs/MAILSERVER_API_CONTRACT.md) | Stalwart v1.2.1 JMAP 编排、DNS 自动核验（`MX`/`SPF`/`DKIM`/`DMARC`）与邮箱生命周期 |
| [商业化云架构设计](./docs/commercial-architecture.md) | 多租户 `cloud` 双积分池账本、中英双币种支付网关、大附件按需流式缓存与 `/admin/*` 物理分包 |
| [隐私与数据处理说明](./docs/PRIVACY.md) | 凭据加密、AI 双向脱敏、向量索引、数据保留周期与 GDPR 导出/彻底擦除 |
| [安全架构与漏洞披露](./docs/SECURITY.md) | 威胁模型、`netguard` 防 SSRF、CSP/PDF.js 沙盒、CSRF 与可信代理校验及私密漏洞披露 |
| [工程规范与避坑铁律](./AGENTS.md) | 架构分层边界、安全红线、HeroUI v3 规范与合并前自检清单 |
| [贡献指南](./CONTRIBUTING.md) · [行为准则](./CODE_OF_CONDUCT.md) | 本地开发规范与社区协作准则 |

---

## 开源协议与安全反馈

- 本项目基于 **[MIT License](./LICENSE)** 开源。
- 如发现安全漏洞，请通过 **[GitHub 私密漏洞上报 (Private Vulnerability Reporting)](https://github.com/bryfo/bryfo/security/advisories/new)** 提交（详见 [SECURITY.md](./SECURITY.md)），请勿在公开 Issue 或 PR 中披露。
