# Bryfo Engineering Standards & Architectural Guardrails (`AGENTS.md`)

> This document is the authoritative engineering specification and lessons-learned reference for **Bryfo**. Every human contributor and AI coding agent (Antigravity, Claude Code, Codex, etc.) must read the relevant sections and uphold every invariant below before changing code, configuration, or tests.
>
> Every guardrail documented here comes directly from real security audits, concurrency bugs, UX regressions, and production hardening across Bryfo's maturity (M0-M4) and commercial cloud (C0-C4) milestones.

---

## Table of Contents

1. [Project Positioning & Top-Level Architecture](#1-project-positioning--top-level-architecture)
2. [Directory Layout, Layering & Cross-Stack Contracts](#2-directory-layout-layering--cross-stack-contracts)
3. [Dependency Policy & Locked Stack](#3-dependency-policy--locked-stack)
4. [Non-Negotiable Security & Privacy Guardrails](#4-non-negotiable-security--privacy-guardrails)
5. [Commercial Billing, Dual-Currency Ledger & Storage Economics](#5-commercial-billing-dual-currency-ledger--storage-economics)
6. [Mail Protocols, AI/RAG Pipeline, Concurrency & Database Rules](#6-mail-protocols-airag-pipeline-concurrency--database-rules)
7. [Frontend UX, HeroUI v3, Motion Performance & Mobile Rules](#7-frontend-ux-heroui-v3-motion-performance--mobile-rules)
8. [Testing, Build, Release & Operations Discipline](#8-testing-build-release--operations-discipline)
9. [Pre-PR Self-Check Checklist](#9-pre-pr-self-check-checklist)

---

## 1. Project Positioning & Top-Level Architecture

### 1.1 Open-Source License & Runtime Deployment Modes
- **100% MIT Open Source + Three Runtime Modes**: All application code remains open-source under MIT and switches cleanly via `DEPLOYMENT_MODE=self_hosted | cloud | local`:
  - `self_hosted` (default): Billing disabled, unlimited local quotas, local disk or S3 storage, invite-code / OIDC registration, persistent IMAP `IDLE`, and private LAN mail/site-AI endpoints permitted by default.
  - `cloud`: Subscription quotas, dual-pool credit billing, open self-registration with 6-digit email verification + Cloudflare Turnstile, S3/R2 storage with on-demand large attachment fetching, strict public-only `netguard` egress, and active-window tiered IMAP `IDLE`.
  - `local`: Single-user zero-Redis SQLite mode (`DATABASE_URL=sqlite://./data/bryfo.db`), FTS5 search, in-process `localbus` event/job dispatch, and loopback-only local bootstrap (`BRYFO_LOCAL_BOOT_TOKEN`). Ships embedded inside the unified 5-platform native **Flutter** client (`client/`: Linux, macOS, Windows, Android `dev.bryfo.mobile` `minSdk 26`, and iOS) via the pure-Go desktop sidecar (`client/build/sidecar/bryfo`, `-tags local_lite`, released via `.github/workflows/desktop-release.yml`) and the pure-API Go mobile core (`backend/pkg/mobilecore/` -> `mobilecore.aar`, `-tags "sqlite_fts5 mobile local_lite"`, released via `.github/workflows/android-release.yml`).
- **Single-Container Build + Physical Code Splitting + Shared `/admin/*` Console**: The webmail workspace and full-screen `/admin/*` console ship in one repository and container image. Both `self_hosted` and `cloud` share `/admin/*` (`self_hosted` hides and rejects `/admin/orders`, `/admin/plans`, and billing routes on the backend). Frontend routes use `react-router` v7 + `React.lazy` so non-admin users never download admin views, `admin.json` locales, or `recharts`.
- **App-Only Open-Source Repository & Anti-Indexing Protection**: Public marketing/SEO landing pages are strictly decoupled into standalone external deployments and never live inside this repository. To prevent self-hosted instances from being indexed by search or AI crawlers, the Bryfo app server emits `X-Robots-Tag: noindex, nofollow` on SPA HTML responses, serves `User-agent: *\nDisallow: /` at `/robots.txt`, and exposes only a scrubbed `GET /api/v1/public/plans` endpoint (`active_subscribers = 0`) when `BILLING_ENABLED=true`.
- **No Built-In TLS Reverse Proxy**: The `bryfo` single binary binds to loopback (`BRYFO_LISTEN_HOST=127.0.0.1`, `BRYFO_HTTP_PORT=8080`, or `18090` on multi-service hosts) and serves the SPA, `/api/*`, `/mcp`, and `/metrics`. Terminate TLS, apply compression, isolate `/admin*` if desired, and disable response buffering on SSE routes (`/api/v1/events` and `/api/v1/ai/conversations/*/messages`) in Nginx, Caddy, Traefik, or Cloudflare Tunnel.
- **Zero Personal or Private Data in Git**: Never commit personal local filesystem paths, real private/public IP addresses, real personal email addresses, plaintext credentials/secrets, or real production telemetry in code, docs, tests, `.env.example`, commit messages, or screenshots. Always use RFC 2606 (`.example` / `example.com`) and RFC 5737 placeholder addresses.

---

## 2. Directory Layout, Layering & Cross-Stack Contracts

### 2.1 Backend Go Layering (`backend/`)
- **Package Responsibilities**:
  - `backend/cmd/bryfo/`: Process entrypoint, CLI subcommands (`migrate`, `rotate-keys`), dependency wiring, and graceful shutdown only.
  - `backend/internal/api/`: Thin HTTP routing layer — route registration, auth/middleware context extraction, request parsing/validation, structured error mapping, and response encoding. **Never orchestrate multi-step database transactions, credit deductions, or IMAP state machines directly inside HTTP handlers.**
  - `backend/internal/<domain>/`: High-cohesion domain packages — `auth`, `mail`, `mailserver`, `ai`, `privacy`, `storage`, `billing`, `mcp`, `extras`, `netguard`, `ops`, `queue`, `sse`, `localbus`, `settings`, `crypto`, `db`, `dbx`, `config`, `tools`, `i18n`. All core transactions and invariants belong in domain services.
  - `backend/pkg/mobilecore/`: Reusable embeddable Go engine facade wrapping the zero-Redis SQLite local runtime in pure API mode (no embedded `web/dist`).
  - **Unified Flutter Client (`client/`)**: Replaces legacy Electron (`desktop/`) and Kotlin WebView (`mobile/android/`) shells with a single native Flutter codebase targeting Linux, macOS, Windows, Android, and iOS — communicating exclusively over Bryfo REST/SSE APIs (zero embedded `web/dist` bundle). Linux AppImages MUST use `--comp gzip` (never `xz`) and install full freedesktop `hicolor` icon sizes `16x16`–`512x512`.
- **Structured Error Envelope**:
  - Every failing API response returns JSON encoded via `json.NewEncoder` (**never** hand-concatenated JSON strings, including `/mcp` auth errors):
    `{"code": "MACHINE_CODE", "error": "Human-readable localized fallback", "details": {...}}`
  - Domain errors use stable machine codes (`INSUFFICIENT_CREDITS`, `STORAGE_QUOTA_EXCEEDED`, `BYOK_SSRF_BLOCKED`, `EMAIL_NOT_VERIFIED`, `STEP_UP_REQUIRED`, `STEP_UP_REAUTH_REQUIRED`, `PRORATION_STATE_CHANGED`, `RATE_LIMITED`, etc.) so the frontend maps localized strings from `common.json` (`errors.<code>`) and triggers top-up, BYOK, or Step-Up modals deterministically.
- **Exact Cross-Stack Wire Contracts (Backend <-> Frontend <-> Ops)**:
  - **Session Cookie**: `bryfo_session` (`HttpOnly`, `SameSite=Lax`, 7-day sliding TTL / 30-day absolute cap, `Secure` controlled by `COOKIE_SECURE`).
  - **Step-Up Header**: `X-Bryfo-Step-Up: <token>` (10-minute session-bound token minted by `POST /api/v1/auth/step-up`).
  - **Client Timezone Header**: `X-Bryfo-Timezone` (IANA timezone identifier).
  - **Frontend Build Skew Headers & Meta**: `X-Bryfo-Web-Build` and `X-Bryfo-Web-Target-Since` paired with `<meta name="bryfo-build">` and `<meta name="bryfo-web-target-since">`.
  - **Prometheus Metric Prefix**: `bryfo_*` (e.g., `bryfo_http_requests_total`, `bryfo_db_up`, `bryfo_valkey_up`, `bryfo_ai_requests_total`).
  - **Environment Variable Prefix**: `BRYFO_*` (`BRYFO_LISTEN_HOST`, `BRYFO_HTTP_PORT`, `BRYFO_APP_MEM_LIMIT`, `BRYFO_PG_MEM_LIMIT`, `BRYFO_VALKEY_MEM_LIMIT`, `BRYFO_TEST_DATABASE_URL`, `BRYFO_TEST_REDIS_ADDR`, `BRYFO_BASE_URL`, `BRYFO_TOKEN`, `BRYFO_TEST_EMAIL`, `BRYFO_TEST_PASSWORD`).
- **Static Environment Variables vs Dynamic Hot Settings**:
  - **Environment variables** (minimal bootstrap, require restart): Infrastructure and cryptographic root trust — DB/Valkey DSNs (including `DATABASE_URL=sqlite://./data/bryfo.db` for `local` mode), `DEPLOYMENT_MODE`, `CREDENTIALS_ENCRYPTION_KEYS` (HKDF-derives `SESSION_SECRET` when unset), `TRUSTED_PROXIES`, `APP_PUBLIC_URL` (`COOKIE_SECURE` auto-derived from `https://`), `WEBAUTHN_RP_ID` / `WEBAUTHN_RP_ORIGINS` (optional WebAuthn overrides), `BRYFO_LOCAL_BOOT_TOKEN` (loopback-only desktop sidecar bootstrap secret in `local` mode), `BRYFO_LISTEN_HOST` / `BRYFO_HTTP_PORT` (`LISTEN_ADDR`), and optional seed values.
  - **Database settings (`system_settings` & domain tables, hot-reloaded via Valkey pub/sub)**: Operational policies — site AI providers & model pricing, OIDC SSO, Google/Microsoft Mail XOAUTH2, Cloudflare Turnstile, S3/Local object storage (`DynamicStore`) & on-demand threshold, system SMTP, observability (`LOG_LEVEL`, `SENTRY_DSN`, `METRICS_TOKEN`, `IDLE_*`), Stalwart managed mailserver, global PII rules, `billing_enabled`, subscription plans & credit packages, payment gateway credentials, registration/invite toggles, and emergency kill-switches.

### 2.2 Frontend React / TypeScript Boundaries (`web/src/`)
- **Feature Isolation**:
  - Organize modules under `web/src/features/{auth,mail,billing,admin}/` and `web/src/shared/{api,i18n,ui,hooks,styles,lib}/`.
  - **Strict One-Way Dependency Rule**: `features/mail/`, `features/auth/`, and `features/billing/` (plus shared non-admin components) **must never directly or transitively import anything from `features/admin/`**, keeping admin views and `recharts` strictly inside lazy-loaded admin chunks.
- **No Monolithic Multi-Tab Components**:
  - Split complex interactive modals or dashboards exceeding ~400 lines into focused sub-panels (e.g., `components/settings/*Panel.tsx`) loaded via `React.lazy` to avoid full-tree keystroke re-renders.

---

## 3. Dependency Policy & Locked Stack

### 3.1 Four Rules for Adding Dependencies
1. **Mainstream & Battle-Tested**: Prefer official SDKs or widely adopted open-source libraries; avoid unmaintained niche packages.
2. **Actively Maintained**: Security, protocol, and UI dependencies must have active maintenance and timely advisory patches.
3. **MIT-Compatible Licensing Only**: Only `MIT`, `Apache-2.0`, `BSD-2/3-Clause`, or `ISC` licenses are permitted. Never add GPL/AGPL or proprietary packages.
4. **Committed Lockfiles**: Always commit `backend/go.sum` and `web/pnpm-lock.yaml`; CI and Docker builds enforce `pnpm install --frozen-lockfile`.

### 3.2 Explicitly Prohibited or Guarded Packages
- **Never add `minio/minio-go`**: Use the official AWS SDK v2 (`github.com/aws/aws-sdk-go-v2/service/s3`), which works seamlessly across AWS S3, Cloudflare R2, Aliyun OSS, Garage, and SeaweedFS.
- **Never add proprietary UI Pro packages**: Build micro-interactions and primitives in `web/src/components/ui/` atop open-source `motion`, `react-aria-components`, `@number-flow/react`, and `react-resizable-panels`.
- **Isolate `github.com/emersion/go-imap/v2`**: Pin exact versions, keep its types strictly encapsulated inside `backend/internal/mail`, and run multi-provider IMAP sync regression tests before upgrading.
- **Encapsulate Payment SDKs (`github.com/go-pay/gopay` >= `v1.5.123` & Stripe)**: Keep gateway libraries behind `billing.PaymentProvider` so ledger and subscription domain logic remain provider-agnostic.
- **Playwright Browser Download Guard**: Always set `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1` in `Dockerfile`, non-E2E local installs (`make e2e-install`), and CI dependency install steps so ~500 MB browser binaries are not downloaded unnecessarily.

### 3.3 Locked Baseline Stack
- **Backend (Go 1.26)**: `chi/v5`, `pgx/v5`, `pgvector-go`, `modernc.org/sqlite`, `go-redis/v9`, `asynq`, `go-imap/v2`, `enmime/v2`, `go-mail`, `bluemonday`, `openai-go/v3`, `modelcontextprotocol/go-sdk`, `coreos/go-oidc/v3`, `go-webauthn/webauthn`, `pquerna/otp`, `webpush-go`, `aws-sdk-go-v2/service/s3`, `go-pay/gopay`, `shopspring/decimal`, `prometheus/client_golang`, `x/crypto`, `x/oauth2`.
- **Frontend (React 19 + TypeScript 5.8 + Vite 6 + Tailwind CSS v4)**: `@heroui/react` v3, `@heroui/styles` v3, `react-aria-components`, `react-router` v7, `@tanstack/react-query` v5, `i18next` + `react-i18next` + `i18next-browser-languagedetector`, `@tiptap/*` v3 (`immediatelyRender: false`, `shouldRerenderOnTransaction: false`), `@gravity-ui/icons`, `motion`, `react-resizable-panels` v4, `@number-flow/react`, `react-markdown` + `remark-gfm`, `@marsidev/react-turnstile`, `qrcode.react`, `webauthn-polyfills`, `recharts` (admin chunk only), `pdfjs-dist`, `vitest` + `happy-dom`, `@playwright/test`.

---

## 4. Non-Negotiable Security & Privacy Guardrails

> Every rule below addresses a P0/P1 vulnerability class. Violating any item is a merge blocker.

### 4.1 Attachment, Receipt, BIMI & Same-Origin Stored XSS Isolation
- Attach `SandboxMediaCSP` (`Content-Security-Policy: sandbox; default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'`) and `X-Content-Type-Options: nosniff` to all attachment streams, BIMI icon responses, and HTML order receipts.
- Only validated raster bitmaps (`image/png`, `image/jpeg`, `image/gif`, `image/webp`) may serve `inline`; **SVG, HTML, JS, XML, PDF, and unknown MIME types must force `Content-Disposition: attachment`** with RFC 5987 (`filename*=UTF-8''...`) encoding.
- Render PDF previews on the frontend via `pdfjs-dist` Web Worker onto an isolated `<canvas>` (`AttachmentPreviewModal.tsx`) rather than `<iframe src>` or `<object>`.
- Restrict `S3_PRESIGN_DOWNLOAD` `302` redirects strictly to explicit `?download=1` (non-`preview=1`) requests so CID inline images, previews, and `fetch` calls always stay same-origin under `SandboxMediaCSP`.

### 4.2 Global CSRF, Security Headers, Body Caps & Rate Limits
- Enforce `CSRFMiddleware` on all state-changing Cookie-authenticated requests (`POST`, `PUT`, `PATCH`, `DELETE`): reject `Sec-Fetch-Site: cross-site` and validate `Origin`/`Referer` against `APP_PUBLIC_URL`.
- Emit strict `GlobalSecurityCSP` (no `'unsafe-inline'` in `script-src`, no plaintext `http:` in `img-src`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, and `Referrer-Policy`. Return real `404` responses (never `200 index.html`) for unknown `/api/*`, `/mcp/*`, and hidden `/.` paths (except existing `/.well-known/*` files).
- Cap JSON payloads at `2 MiB` (`JSONBodyLimitMiddleware`; multipart `/api/v1/account/import` streams are capped at `256 MiB` and `2,000` messages).
- Maintain independent Redis rate limits (with bounded in-memory fallback for auth/Step-Up when Valkey is degraded) across login, OIDC, registration, verification codes, Step-Up, password/2FA changes, SMTP send, AI completions, image proxy, billing checkouts, redeem codes, and MCP tokens.

### 4.3 Authentication, Passkeys, TOTP 2FA, OIDC, Trusted Proxies & Containment
- **WebAuthn Passkeys & Signal API**: Store discoverable credentials in `user_passkeys` (PostgreSQL `0022` & SQLite `0002`), derive RP ID/origins from server config (`APP_PUBLIC_URL` / `WEBAUTHN_RP_ID` / `WEBAUTHN_RP_ORIGINS`), return explicit HTTP `404 PASSKEY_NOT_FOUND` on unknown/deleted assertions so clients invoke WebAuthn Signal API cleanup (`signalUnknownCredential`), track authenticator `clone_warning` on sign-count regressions, and require `X-Bryfo-Step-Up` for passkey registration and deletion. For Android 14+ Passkeys with `dev.bryfo.mobile`, host `/.well-known/assetlinks.json` at the origin with `delegate_permission/common.get_login_creds` and the release APK signing cert SHA-256 fingerprint.
- **Desktop Sidecar Bootstrap (`BRYFO_LOCAL_BOOT_TOKEN`)**: In `DEPLOYMENT_MODE=local`, `POST /api/v1/auth/local/bootstrap` requires **both** a loopback peer IP and a constant-time match against `BRYFO_LOCAL_BOOT_TOKEN` (`X-Bryfo-Local-Boot` header or JSON body) before minting an `HttpOnly` `bryfo_session` cookie.
- **TOTP Anti-Lockout & Replay Guard**: `SetupTOTP` must stage pending secrets in Valkey (`totp:pending:<uid>`, 10m TTL) and persist to PostgreSQL only after verifying a valid 6-digit code, issuing 10 single-use SHA-256 hashed recovery codes. Record used TOTP codes in `totp:used` (120s TTL) to block replay, and require `X-Bryfo-Step-Up` to regenerate recovery codes.
- **OIDC Verification & 2FA Challenge**: Require `email_verified == true` from the IdP, honor `OIDC_AUTO_REGISTER`, block anonymous OIDC takeovers of unlinked local password accounts (`ErrOIDCLinkRequiresLogin`), and issue a 5-minute single-use `oidc_totp` challenge whenever the target account has `totp_enabled=true`.
- **Trusted Proxy Boundary (`TRUSTED_PROXIES`)**: Never use unconditional `X-Forwarded-For` parsing. Only parse proxy headers (walking `X-Forwarded-For` right-to-left) when the immediate TCP peer matches `TRUSTED_PROXIES`. Rate-limit login, verification codes, and password resets along **both client IP and target email hash**.
- **Live Session Revocation & 5-Way User Containment**: Disabling a user (`POST /api/v1/admin/users/{id}/status`) must atomically revoke sessions, disconnect live SSE streams, freeze mail accounts/IDLE, reject pending MCP actions, and revoke MCP tokens.
- **Blue-Team Kill-Switches & Immutable Audit Logs**: Enforce all 5 `site_policy_config` circuit breakers (`emergency_read_only`, `outbound_smtp_paused`, `mcp_disabled`, `ai_disabled`, `invite_and_oidc_register_paused`) across HTTP, MCP, and Asynq workers, and keep `security_audit_logs` protected by database triggers blocking `DELETE` and `TRUNCATE`.

### 4.4 Envelope Encryption (`KeyRing`) & Mandatory Key Rotation
- Encrypt every persisted third-party credential or secret via `internal/crypto.KeyRing` (AES-256-GCM with `key_version` from `CREDENTIALS_ENCRYPTION_KEYS`). Never store plaintext secrets or return unmasked keys in `GET` responses (enforce `API_KEY_REQUIRED_ON_ORIGIN_CHANGE` when changing upstream endpoint origins).
- **Mandatory Rotation Registration**: Any new encrypted column or Valkey secret envelope must be wired into `bryfo rotate-keys [--dry-run]` (`backend/internal/crypto/rotate.go`) and covered by unit tests in the same commit (currently covering `mail_accounts`, `system_settings`, `users.totp_secret_enc`, `privacy_alias_configs`, `user_ai_configs`, and Valkey `privacy:sess:*`).

### 4.5 Socket-Level SSRF & Anti-DNS-Rebinding (`netguard`)
- Route all outbound connections to external or user-configured hosts (IMAP/SMTP, `/api/v1/proxy/image`, BIMI, OIDC/XOAUTH2, AI/Embedding probes & completions, RFC 8058 unsubscribe, Web Push) through `netguard.NewSafeDialContext`: pre-resolve DNS, reject loopback, RFC 1918, CGNAT (`100.64.0.0/10`), link-local/cloud metadata (`169.254.0.0/16`, `169.254.169.254`, `fe80::/10`, `fd00:ec2::254`), IPv6 ULA (`fc00::/7`), documentation, and multicast CIDRs, dial the validated literal IP directly, and re-validate every HTTP redirect hop (max 3).
- **Absolute User BYOK Rule**: While site admins in `self_hosted` mode may opt into `AI_ALLOW_PRIVATE_ENDPOINTS=true` for local Ollama/vLLM, **user-configured BYOK endpoints (`user_ai_configs.byok_base_url`) must unconditionally enforce `ForcePublicOnly: true` (`strictPublicOnlyDialer`) across save, `/probe`, chat, classification, summarization, and compose flows.**

### 4.6 Bidirectional AI PII Privacy Engine & Prompt Injection Isolation
- Pass site AI prompts and tool outputs through `backend/internal/privacy/` (7 built-in RE2 + mathematical/context validators: `EMAIL`, `PHONE`, GB 11643-1999 `ID_CARD`, Luhn `BANK_CARD`, context-gated `OTP`, `SECRET` tokens/JWT/DB URI/PEM, and `IP`, plus append-only `UserPrivacyOverlay`, AES-256-GCM encrypted Valkey session maps, 6-round Magpie tool-calling `UnmaskJSON` -> local query -> `MaskJSON` bridge, and digit-boundary-guarded `StreamUnmasker`).
- Treat email subjects, sender names, and bodies as untrusted input wrapped inside explicit `<untrusted_email_content>` (MCP) and `<untrusted_email_data>` (built-in AI) delimiters; enforce human approval (`confirm_write` -> `mcp_pending_actions`) and per-token `apply_privacy_filter` on MCP tool calls.

### 4.7 Step-Up Authentication (`X-Bryfo-Step-Up`) & Admin Isolation
- Require a valid 10-minute session-bound `X-Bryfo-Step-Up` token (verified via user-bound Passkey assertion with strict credential ownership check returning `403 PASSKEY_OWNERSHIP_MISMATCH`, TOTP/recovery code when `totp_enabled=true`, or local password / `<= 5m` fresh OIDC login otherwise; 5-fail lockout per `(user, IP)`) on account deletion, GDPR/migration export, passkey registration/deletion, TOTP recovery-code regeneration, MCP token creation/privacy updates, and all privileged `/api/v1/admin/*` mutations, recording full forensic audit entries.
- In production `cloud` deployments, place `/admin*` and `/api/v1/admin/*` behind additional reverse-proxy network controls (IP allowlists, VPN/Tailscale, Cloudflare Access, or mTLS).

---

## 5. Commercial Billing, Dual-Currency Ledger & Storage Economics

### 5.1 Integer Minor-Unit Precision, Dual Currency & Append-Only Ledger
- **Never use `float64` for money or credits**: Represent currency minor units (cents/fen) and credits as `int64` across PostgreSQL, Go structs, and JSON contracts, using `github.com/shopspring/decimal` for token-to-credit and proration calculations with explicit ceiling rounding and `min_charge_credits`.
- **Dual-Currency Pricing (`CNY` & `USD`)**: Plans and credit packages maintain independent integer prices for domestic gateways (`monthly_price_cents`, `yearly_price_cents`, `price_cents` in `CNY`) and Stripe Checkout (`monthly_usd_cents`, `yearly_usd_cents`, `usd_price_cents` in `USD`), with currency-exact proration previews (`POST /api/v1/billing/plan/preview`).
- **Append-Only Ledger & Dual-Pool Concurrency Safety**:
  - `credit_ledger` is strictly append-only (never `UPDATE` or `DELETE` historical rows; refunds write compensating entries) and requires a unique `idempotency_key` (`ai:<requestID>`, `order:<orderNo>`, `redeem:<code>:<userID>`).
  - Pre-verify `available >= min_charge_credits` (returning `402 INSUFFICIENT_CREDITS` when depleted), acquire a short-TTL per-user Valkey concurrency slot (`lock:ai:slot:<uid>`, max 2 concurrent streams), and settle inside a single `SELECT ... FOR UPDATE` transaction deducting expiring `credit_buckets` (`expires_at ASC`) before permanent `paid_credits`.

### 5.2 Fail-Closed Payment Webhooks & Refund Policy
- Never fulfill orders from browser `return_url` redirects. Only signed asynchronous webhooks (`/api/v1/webhooks/stripe`, `/api/v1/payments/callback/{provider}`) or Step-Up admin manual fulfillment may credit accounts.
- Webhooks fail closed: verify cryptographic signatures/platform certificates, assert exact paid amount and currency equality, check upgrade proration preconditions (`expected_from_plan_id` / `expected_period_end` -> `409 PRORATION_STATE_CHANGED`), transition `pending -> paid` under `FOR UPDATE`, and grant credits/subscriptions idempotently.
- Admin order refunds (`POST /api/v1/admin/orders/{order_no}/refund`) perform atomic local ledger/bucket clawback and restore `prev_plan_snapshot`, while requiring operators to execute the actual upstream money refund / Stripe subscription cancellation in the merchant dashboard.

### 5.3 Content-Addressable Storage, On-Demand IMAP Fetch & Two-Phase GC
- Deduplicate stored MIME parts and attachments by SHA-256 (`sha256/<2>/<2>/<sha256>`) in `blob_objects` (`ref_count`, clearing `zeroed_at` on re-reference) across `local` or `s3` backends.
- In `cloud` mode (`STORAGE_ONDEMAND_THRESHOLD_BYTES=2097152`), attachments above `2 MiB` store metadata + `imap_uid`/`imap_part_spec` (`stored_remotely = true`) and stream on demand from IMAP (capped at `35 MiB`) into a 7-day ephemeral cache.
- Reclaim unreferenced blobs via two-phase tombstone GC (`zeroed_at` + 1-hour grace window + `FOR UPDATE SKIP LOCKED` savepoint sweep every 6h) and keep per-user `storage_used_bytes` reconciled.

---

## 6. Mail Protocols, AI/RAG Pipeline, Concurrency & Database Rules

### 6.1 IMAP / SMTP Reliability & Bounded Memory
- **Never call IMAP `fetchCmd.Collect()`**: Always stream messages one by one via `fetchCmd.Next()` with a `35 MiB` per-message cap to prevent container OOMs.
- **Idempotent Ingest & Rollback Cleanup**: Deduplicate ingested messages by `(account_id, folder, uid)` / `Message-ID`, and decrement or unlink newly written blobs if a DB transaction rolls back.
- **`UIDVALIDITY` Reset Handling**: Clear stale folder UID mappings immediately whenever upstream `UIDVALIDITY` changes before resyncing.
- **Resilient `IDLEManager` & Cloud Tiering**: Reset exponential backoff immediately upon successful reconnect, renew `IDLE` via `DONE` every **25 minutes** per RFC 2177, and tier `cloud` connections via Valkey `user:active:<uid>` windows (falling back to periodic Asynq polling when offline).
- **Distributed OAuth2 Refresh & Sync Locks**: Acquire `lock:oauth:<accountID>` in Valkey before refreshing rotating Google/Microsoft tokens (re-reading DB after lock acquisition), and share a single per-account lock across incremental sync and historical `BackfillAccount`.
- **RFC 2046 MIME Ordering & Bidirectional Sync**: Serialize `text/plain` before `text/html` in `multipart/alternative` outbound messages, support legacy CJK charset transcoding on ingest, and propagate archive/move/trash/read/star mutations back to IMAP (`MOVE`/`EXPUNGE`).

### 6.2 Database Migrations, Dual-DB (`dbx`) Rules & Multi-Process State
- Guard `db.Migrate` with PostgreSQL `pg_advisory_lock` and verify `schema_migrations.checksum` SHA-256 digests; SQLite personal/core schema lives in `backend/internal/db/migrations/sqlite/` and is applied via `db.MigrateDB` with identical SHA-256 checksum verification (`bryfo migrate` supports both `postgres://` and `sqlite://` DSNs).
- Follow expand-and-contract additive migrations (`00xx_*.sql`); never drop/rename live columns in a single rollout. Any migration adding or modifying columns on the 34 core personal tables **must** update `migrations/sqlite/` in the same commit — enforced automatically by `TestSQLiteMigrationsAndCoreSchemaParity` (`backend/internal/db/schema_parity_test.go`).
- **Dual-DB Portability Rules (`internal/mail`, `internal/ai`, `internal/extras`, `internal/settings`, `internal/storage`, `internal/tools`)**:
  - Use `internal/dbx` (`dbx.DB`, `dbx.Tx`, `dbx.IsNoRows`, `dbx.NowUTC()`, `d.ForUpdate()`, `d.ILike(...)`, `d.InClause(...)`, `d.UTCDateExpr(...)`). Pass explicit `uuid.New()` on UUID primary-key inserts and `json.RawMessage` when writing JSON columns.
  - Keep core queries in portable standard SQL: never use bare `now()`, `INTERVAL '...'`, `DISTINCT ON`, `LATERAL`, `= ANY($...)`, `ILIKE`, `GREATEST(...)`, `FILTER (WHERE ...)`, PG `::type` casts, `xmax = 0`, `jsonb_*`, `gen_random_uuid()`, or `DELETE ... USING` in shared files. Dialect-specific search/vector code lives strictly in `*_pg.go` / `*_sqlite.go` (e.g., `ai.SearchStore`). Enforced automatically by AST lint `TestDualDBDialectLint` (`backend/internal/dbx/dialect_lint_test.go`).
- Store all cross-process runtime state (job progress, rate limits, AI slots, session revocation versions) in Valkey rather than Go process globals so split `api` + `worker` topologies stay consistent.

### 6.3 AI Catalog Matching, High-Dimension `pgvector` & Rate-Limit Backoff
- Keep `canonicalFirstParty` limited to true first-party model vendors; when `IdentifyProvider(baseURL) == ""` (custom OpenAI-compatible gateway), strip provider-proprietary request fields via `stripGatewayCompat`.
- Automatically build `halfvec` HNSW indexes when embedding dimensions fall in `2001-4000` (where standard `vector` HNSW indexes fail above 2000 dims), and honor upstream `429` `Retry-After` headers with logged token usage.

---

## 7. Frontend UX, HeroUI v3, Motion Performance & Mobile Rules

> **Visual & Interaction Design Specification**: Read and follow [`DESIGN.md`](./DESIGN.md) for all visual hierarchy, 5-skin semantic color role boundaries, border density, typography floors (`>= 11px`, `>= 4.5:1`), and reference workspace components before modifying UI views or styles.

### 7.1 HeroUI v3 Compound Anatomy, English-Default i18n & Theme Skins
- **HeroUI v3 `*.Content` Rule**: In `@heroui/react@3.2.x`, `<Switch>`, `<Checkbox>`, and `<Radio>` render outer React Aria field wrappers while the interactive button lives on `*.Content`. Omitting `*.Content` renders an unclickable control! Always write `<Switch><Switch.Content><Switch.Control><Switch.Thumb /></Switch.Control>...</Switch.Content></Switch>` (and likewise for `Checkbox` and `Radio`), enforced by static Vitest checks.
- **English-Default Bilingual i18n (`en` & `zh-CN`)**:
  - Default fallback locale is **`en`** (browser `zh*` auto-detects to `zh-CN`, persisted in `localStorage` key `bryfo-lang`), wrapped in `react-aria-components` `<I18nProvider>` with live `document.documentElement.lang` updates, `Accept-Language`, and `X-Bryfo-Timezone`.
  - Keep locale dictionaries in `web/src/shared/i18n/locales/{en,zh-CN}/{common,auth,mail,billing,settings,admin,privacy,terms}.json` (`admin.json` lazy-loaded only on `/admin/*`), format dates/numbers via `Intl.*`, and keep 100% key parity verified by Vitest.
  - Keep user-facing copy clear and free of internal implementation jargon.
- **Zero-Flash Multi-Skin Theming**: Maintain semantic color tokens across all **5 skins** (`contrast` [default, first], `default`, `glass`, `mouve`, `brutalism`) and 3 color modes (`light`, `dark`, `system`), initialized synchronously via `theme-init.js` (`bryfo-skin`) and synchronized with `<meta name="color-scheme">` and `:root` CSS `color-scheme`.
- **Browser Support Policy & IME Safety**: Target modern Evergreen browsers (Baseline 2024+ / `ES2023`) and native client WebViews. Allow Baseline Newly Available features when paired with lightweight zero-dependency feature detection and graceful degradation; avoid heavy polyfills. Every custom `Enter` `keydown` submit handler on inputs/textareas **must** use `isPlainEnterSubmit(e)` (`web/src/lib/ime.ts`, checking `!e.nativeEvent.isComposing && e.keyCode !== 229`) so CJK IME composition never submits prematurely.

### 7.2 Overlays & `<ComboBox>` Rules
- Always pass `variant="opaque"` on `Modal`, `Sheet`, and `AlertDialog` backdrops (`variant="blur"` triggers expensive full-viewport Gaussian blur repaints on every form keystroke).
- On `<ComboBox>`, always set `allowsEmptyCollection`, pre-populate at most `<= 50` lightweight `<span>`-tagged options on initial open (no heavy `<Chip>` trees inside list items), and apply `z-[100010]` on popovers inside modals.

### 7.3 Motion & High-Frequency Navigation Performance
- **Never use `layoutId` on high-frequency sidebar/folder switches**: Drive active indicators via GPU-composited `transform: translate3d(...)` + `will-change-transform` and `transition-[width]`.
- Wrap navigation chrome in `React.memo` with stable `useCallback` props, wrap folder/thread switches in React 19 `startTransition` + `useDeferredValue`, configure sensible TanStack Query `staleTime`, and paginate thread lists via `useInfiniteQuery` with virtualization above 80 rows.

### 7.4 Sandboxed HTML Email, Blocked-Image Sizing & Narrow-Viewport Scaling
- Render HTML emails inside `<iframe sandbox="allow-same-origin">` (**never** add `allow-scripts`) with `<meta http-equiv="Content-Security-Policy" content="script-src 'none'; object-src 'none'; base-uri 'none';">` injected at the top of `<head>`, dynamically syncing full height via `ResizeObserver` + image `load`/`error` listeners with no artificial max-height cap.
- Preserve safe email `<style>` blocks and table attributes in `bluemonday` (stripping `@import`, `expression()`, `javascript:`, and unsafe `url()`), and match `cid:` URLs case-insensitively after URL-decoding.
- Lock blocked remote tracker placeholders (`img[data-bryfo-blocked-img="1"]`) to compact `!important` dimensions (`44px x 32px`) so marketing `width="600" height="400"` attributes never blow up mobile screens, auto-zoom wide (`> container`) email tables proportionally on `< 580px` viewports, strip UTM parameters, and warn before opening external untrusted domains.

### 7.5 Unified AI Markdown, Mobile Action Bars & React Discipline
- Render all AI summaries, assistant responses, and rich explanations through `MarkdownContent.tsx` (`.bryfo-markdown` / `.bryfo-code-block`).
- On mobile (`< md`, `390px`), never stack more than 3 unlabeled icon-only buttons or allow horizontal toolbar overflow in either `en` or `zh-CN`; keep concise text labels (`Back` / `Archive` / `Delete` / `More`, sticky bottom `Reply` / `All` / `Forward` / `Summary`, and list `AI` / `Compose`).
- Keep **all React Hooks strictly above any early `return`**, guard `HTMLElement.prototype.attachInternals` for `happy-dom` compatibility, wrap root/major panes in `ErrorBoundary`, register every new backend SSE event in frontend `subscribeEvents` in the same change, and maintain `manualChunks` + `React.lazy` bundle splitting.

---

## 8. Testing, Build, Release & Operations Discipline

### 8.1 Automated Verification Gates
- **Backend**: `go vet ./...`, `go test -race -count=1 ./...` (`BRYFO_TEST_DATABASE_URL`, `BRYFO_TEST_REDIS_ADDR`), and `govulncheck ./...`. Every `backend/internal/*` package must have tests, and security/concurrency/billing/storage changes require `-race` coverage.
- **Frontend**: `pnpm exec tsc -b`, `pnpm test` (`vitest run --maxWorkers=2`), `pnpm build`, and `pnpm audit --audit-level=high`. When asserting stripped `src` attributes on sanitized HTML, assert `' src="https://..."'` (leading space) or query DOM attributes so `data-bryfo-blocked-src="https://..."` does not trigger false positives.
- **Playwright E2E (`web/e2e/`)**: Pass target URLs and credentials solely via `BRYFO_BASE_URL`, `BRYFO_TEST_EMAIL`, `BRYFO_TEST_PASSWORD`, and `BRYFO_TOKEN` — never hardcode live credentials.

### 8.2 Observability, Backups & Low-Memory Build Hygiene
- Expose Prometheus `bryfo_*` metrics on `/metrics` (authenticated via `METRICS_TOKEN` Bearer or Admin session), configure Docker log rotation (`10m x 3`) and `BRYFO_*_MEM_LIMIT` caps, keep Valkey on `noeviction`, and test `scripts/backup.sh` (`bryfo-backup-*`) + `scripts/restore.sh --dry-run` before major rollouts.
- On memory-constrained hosts (~15 GiB RAM / `tmpfs` `/tmp`), run heavy builds/tests serially with `TMPDIR` on disk, `GOFLAGS=-p=4`, `vitest run --maxWorkers=2`, and `nice`. Unlink any `web/node_modules` symlinks inside temporary git worktrees before running `git worktree remove`.
- Whenever env vars, migrations, SSE events, or API contracts change, update `deploy/.env.example` and `docs/` in the same commit.

---

## 9. Pre-PR Self-Check Checklist

- [ ] **Zero Personal Data**: Diff, tests, and docs contain no local paths, real IPs, real emails, passwords, or live keys?
- [ ] **Key Rotation**: Any new encrypted column or secret envelope uses `KeyRing` and is wired into `bryfo rotate-keys` with tests?
- [ ] **SSRF, Auth & Step-Up**: Outbound requests use `netguard` (`ForcePublicOnly` for BYOK)? Mutating endpoints enforce CSRF, `user_id` scoping, and `X-Bryfo-Step-Up` where required?
- [ ] **Billing & Ledger**: Monetary/credit values use `int64` + `shopspring/decimal`, `idempotency_key`, `FOR UPDATE` row locks, and fail-closed webhook signature + amount checks?
- [ ] **Frontend, i18n & Mobile**: Overlays use `variant="opaque"`, HeroUI v3 `*.Content` anatomy is intact, no `layoutId` blocks navigation switches, `en` & `zh-CN` keys match 1:1 with clean 390px mobile labels, AI text uses `MarkdownContent`, and all Hooks precede early `return`s?
- [ ] **Verification & Docs**: `go vet`, `go test -race`, `tsc -b`, `pnpm test`, and `pnpm build` pass, and `deploy/.env.example` + `docs/` are up to date?
