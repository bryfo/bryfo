# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0] - 2026-11-28

### Changed
- **Rebrand to Bryfo & English-Default Open-Source Standardization**:
  - Renamed the project, Go module/CLI (`cmd/bryfo`), Docker runtime user (`bryfo:bryfo`), session cookie (`bryfo_session`), HTTP headers (`X-Bryfo-Step-Up`, `X-Bryfo-Timezone`, `X-Bryfo-Web-Build`, `X-Bryfo-Web-Target-Since`), Prometheus metrics (`bryfo_*`), MCP server identity (`bryfo-mail`), and `BRYFO_*` environment variables to **Bryfo**.
  - Standardized default locale fallback across backend, frontend, CI templates, scripts, and repository documentation to English (`en`), with full Simplified Chinese (`zh-CN`) localization preserved (`README.zh-CN.md`).
  - Enforced `X-Robots-Tag: noindex, nofollow` and restrictive `/robots.txt` (`Disallow: /`) on the open-source application server while keeping a scrubbed `GET /api/v1/public/plans` endpoint for decoupled marketing deployments.

### Added
- **Commercial Cloud, Dual-Currency Billing, Dedicated Admin Console & i18n Platform (C0-C4)**:
  - **Dual-Mode Architecture & Dedicated Admin Console (`/admin/*`)**: Unified `DEPLOYMENT_MODE=self_hosted|cloud` and `BILLING_ENABLED` flags with physically lazy-loaded React Router v7 routes (`/login`, `/register`, `/auth/*`, `/mail/*`, `/billing/*`, `/admin/*`), 9 dedicated admin workbenches (Overview with Recharts 14-day trends, Users & Credit/Plan controls, Orders/Packages/Payment Gateways, Plans & Batch Redeem Codes with CSV export, AI Routing & Model Pricing, Privacy Baseline, Storage & Infra, Managed Mail Server with Stalwart v1.2.1 JMAP provisioning/DNS verification/cleanup queue, and Security & Site Policy), 5 blue-team circuit-breaker switches, immutable forensic audit logs, and 10-minute `X-Bryfo-Step-Up` (password/TOTP) re-verification for high-risk mutations.
  - **Internationalization (`en` / `zh-CN`)**: Auto-detects browser language with English (`en`) fallback via `i18next` + `react-aria-components` `<I18nProvider>` + backend `Accept-Language` middleware, localized `Intl` formatting, AI response language directives, bilingual transactional email templates, and lazy-loaded `admin.json` translations kept out of normal users' initial bundle.
  - **Dual-Pool Credits, Dual-Currency Subscriptions & Dual-Track AI/BYOK (C1)**: PostgreSQL `FOR UPDATE` dual-pool wallet (`bonus` expiring buckets first, then permanent `paid` pool), append-only idempotent `credit_ledger`, exact `shopspring/decimal` token-to-credit billing, CNY + USD plan/package pricing with currency-exact proration previews, Redis per-user AI concurrency slots, SHA-256 redeem codes, and encrypted user BYOK AI configs (`user_ai_configs`, rotated by `bryfo rotate-keys`) with forced public-only SSRF protection.
  - **Cloud Storage, SHA-256 Deduplication & On-Demand IMAP Fetch (C2)**: Official `aws-sdk-go-v2/service/s3` object storage backend (Cloudflare R2 / S3 / OSS / Garage / SeaweedFS), cross-user content-addressed SHA-256 deduplication (`blob_objects`), per-plan storage quotas, threshold-based (`>2 MiB` in cloud mode) on-demand streaming IMAP attachment fetch with 7-day ephemeral cache, and periodic two-phase tombstone GC reconciliation.
  - **Multi-Gateway Payments (C3)**: Encrypted gateway configs for Stripe Checkout (USD), EPay, official Alipay, and WeChat Pay V3 (`go-pay/gopay`, CNY), QR/checkout modal with live polling, strict fail-closed callback signature + amount verification + idempotent order fulfillment, Step-Up protected manual fulfill, and local ledger/snapshot refund rollback.
  - **Cloud Open Registration, Personal Privacy Overlay & Tiered IDLE (C4)**: Optional open self-registration with 6-digit email verification codes (`go-mail` transactional SMTP), password reset flow, Cloudflare Turnstile verification, additive personal outbound privacy rules on top of the mandatory site baseline, Valkey-tracked tiered IMAP IDLE connection management, official `prometheus/client_golang` `bryfo_*` metrics, and Tiptap v3 (`3.x`) rich editor upgrade.
- **Security & Auth (M0-M4)**:
  - Global CSRF origin/referer protection middleware and security response headers (`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Content-Security-Policy`).
  - `TRUSTED_PROXIES` reverse-proxy IP parsing and dual-dimension (IP + account) login rate limiting.
  - `OIDC_AUTO_REGISTER` toggle, login-gated linking, OIDC 2FA challenge, and strict `email_verified` enforcement.
  - Valkey-staged TOTP enrollment, replay prevention, one-time recovery codes, live session revocation, admin user management, security audit logs (`GET /api/v1/admin/audit-logs`), and `bryfo rotate-keys` key-ring re-encryption CLI.
- **Mail Experience & Privacy (M1)**:
  - Dynamic full-height HTML email rendering, sanitized `<style>` preservation, case-insensitive `cid:` inline images, thread list pagination, and multi-folder history backfill.
  - Reply All, Forward, CC/BCC, reply attachments, bidirectional IMAP sync (`MOVE`/`EXPUNGE` + flag reconciliation), advanced search syntax, and server-side mail sorting rules.
  - Remote tracker blocking with trusted-sender allowlist & SSRF-safe image proxy, UTM link stripping & external domain warning, RFC 8058 one-click `List-Unsubscribe`, Undo Send buffer, raw `.eml` viewer with SPF/DKIM/DMARC `Authentication-Results`, signatures/send-as aliases, and SimpleLogin/Addy.io alias integration.
- **AI Bidirectional Privacy Filter & RAG Hardening (M2-M3)**:
  - Pure-Go outbound PII/secret detection and bidirectional format-preserving obfuscation / placeholder engine (`backend/internal/privacy`) with streaming SSE tail-buffer unmasking and Tool Calling unmask/remask loop.
  - Configurable `AI_ALLOW_PRIVATE_ENDPOINTS` SSRF guard, `halfvec` HNSW indexes for >2000-dimension embeddings, Valkey-backed classification progress, AI usage logs, and 429 `Retry-After` backoff.
- **Stability, Memory Defense & Operations (M3-M4)**:
  - Streaming IMAP fetch, duplicate-ingest deduplication, `UIDVALIDITY` cleanup, RFC 2177 IDLE renewal & backoff reset, OAuth2 refresh locking, PostgreSQL advisory-locked migrations, and periodic blob/trash GC.
  - Docker Compose `json-file` log rotation (`10m x 3`), container memory limits (`app: 1g`, `postgres: 1536m` + `shm_size: 256m`, `valkey: 512m`), and Valkey `maxmemory 384mb` + AOF auto-rewrite tuning.
  - Production backup & disaster recovery scripts ([scripts/backup.sh](./scripts/backup.sh), [scripts/restore.sh](./scripts/restore.sh)) with `age` encryption, `SHA256SUMS` verification, `--dry-run` preflight, and comprehensive operations manual ([docs/operations.md](./docs/operations.md)).
  - Lightweight Prometheus `/metrics` & `/api/v1/admin/metrics` exporter (`METRICS_TOKEN` Bearer or admin session auth), HTTP latency histogram middleware, and `GET /api/v1/admin/system/status` health dashboard API.
  - GitHub Actions CI (`ci.yml`), multi-arch GHCR release (`release.yml` with SBOM/provenance), monthly `pi-ai` model catalog sync (`sync-models.yml`), and MIT `LICENSE`.

### Fixed
- Sandboxed inline attachments and BIMI SVG responses with `Content-Security-Policy: sandbox` and RFC 5987 safe `Content-Disposition` headers to prevent same-origin stored XSS.
- Fixed SMTP `multipart/alternative` part ordering (`text/plain` before `text/html`) per RFC 2046 section 5.1.4.
- Fixed MCP auth error JSON serialization and missing `ai.classify_progress` SSE subscription.
- Hardened Turnstile single-use token reset during cloud signup, OIDC auto-link protection & `nonce`/cookie state binding, Stripe `$0` portal invoice & currency checks, `settings.Store` in-memory caching with fail-closed kill-switches, `DynamicStore` S3 tombstone cleanup, CSS control-escape & remote tracker sanitization, Workbox `navigateFallbackDenylist` & asset cache guards, and Stalwart/backup/restore verification (`0016`-`0017`).

## [0.1.0] - 2026-11-25

### Added
- Initial self-hosted multi-account webmail client baseline built with Go, PostgreSQL (`pgvector`), Valkey (`asynq`), and React 19 / HeroUI v3 / Tailwind v4.
- Unified multi-account IMAP/SMTP inbox with per-account IMAP IDLE, incremental UID sync, backfill, drafts, attachments, labels, snooze, scheduled send, private thread notes, templates, BIMI/Favicon caching, and Web Push notifications.
- Multi-user authentication with Argon2id passwords, TOTP 2FA, OIDC SSO, invite-code registration, and AES-256-GCM credential encryption.
- Streaming AI sidebar assistant with Tool Calling, auto-classification, summarization, compose assist, variable-dimension pgvector hybrid RAG, embedded model catalog, and Streamable HTTP MCP Server (`/mcp`) with web-based write approvals.
