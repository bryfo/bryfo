# Bryfo `/admin` Control Plane & Administrator Guide

Bryfo intentionally keeps static `.env` files minimal (only infrastructure bootstrap keys plus your first-boot administrator seed). Operational integrations — including OIDC SSO, Google/Microsoft Mail XOAUTH2, Cloudflare Turnstile, S3/R2 object storage, transactional SMTP, AI routing & pricing, Stalwart managed mail servers, emergency circuit breakers, and payment gateways — are stored encrypted in PostgreSQL (`system_settings` and domain tables) and **hot-reloaded live across API and worker nodes via Valkey Pub/Sub**.

> For Docker Compose setup, reverse-proxy templates, backups, and key rotation, see [DEPLOYMENT.md](./DEPLOYMENT.md) and [operations.md](./operations.md).

---

## 1. Admin Bootstrap & Step-Up Security (`X-Bryfo-Step-Up`)

### Creating the First Administrator
- **Zero Default Credentials & Invite-Only Default**: Bryfo ships with **no hardcoded `admin/admin` login**, and `self_hosted` defaults to **invite-only registration** (`open_registration = false`, returning `403 INVALID_INVITE` on `/register` without a valid invite code).
- **Seed on First Boot (`BOOTSTRAP_ADMIN_*`)**: Set `BOOTSTRAP_ADMIN_EMAIL=admin@example.com` and `BOOTSTRAP_ADMIN_PASSWORD=<8-128-char-password>` in `.env` before first boot (`ChangeMe123!` is rejected at startup; `BOOTSTRAP_ADMIN_NAME` defaults to `"Admin"`). When `SELECT COUNT(*) FROM users == 0`, Bryfo hashes the password with Argon2id and creates the verified `admin` account automatically. Once at least one user row exists, `BOOTSTRAP_ADMIN_*` is a no-op, so you can safely delete `BOOTSTRAP_ADMIN_PASSWORD` from `.env` after your first sign-in.
- **Recovery If Omitted on First Boot**: If you already started the containers with an empty `users` table and cannot sign in or register without an invite code, add `BOOTSTRAP_ADMIN_EMAIL` and `BOOTSTRAP_ADMIN_PASSWORD` to `.env` and run `docker compose up -d app`. Look for `"bootstrapped initial admin user"` in `docker compose logs app`, sign in, and enable **TOTP 2FA** (`Settings -> Security`) immediately.

### Step-Up Re-Verification (`X-Bryfo-Step-Up`)
Viewing `/admin/*` dashboards only requires an active `admin` session, whereas **mutating privileged settings, credentials, users, mailserver resources, or orders** prompts for **Step-Up Authentication** (`POST /api/v1/auth/step-up`):
- Issues a **10-minute session-bound token** (`X-Bryfo-Step-Up`).
- Requires a live **6-digit TOTP code** (or single-use recovery code) whenever `totp_enabled = true`; otherwise verifies your local password or a fresh (`<= 5m`) OIDC login.
- **Anti-Brute-Force Lockout**: 5 consecutive failed Step-Up attempts within 15 minutes lock out Step-Up for that `(user, IP)` pair for 15 minutes.
- **Secret Origin Guard (`API_KEY_REQUIRED_ON_ORIGIN_CHANGE`)**: Upstream API keys and secrets are encrypted via `KeyRing` (AES-256-GCM) and never returned unmasked in `GET` responses. Updating non-secret fields on the same endpoint preserves the stored secret, whereas changing an upstream URL/origin requires supplying the secret again so an attacker cannot redirect existing credentials to an external host.

---

## 2. Recommended First-Boot Setup Sequence

After `docker compose up -d` and reverse-proxy TLS setup, complete these steps in `/admin`:

1. **Lock Down Admin Security (`Settings -> Security` & `/admin/security`)**:
   - Enroll **TOTP 2FA** and store your 10 recovery codes offline.
   - Configure **System Transactional SMTP** and click **Send Test Email** (required before enabling 6-digit registration/reset verification emails or security alert emails).
   - Set **Registration Policy** (`Invite Only` for private teams, `Open Registration` + Email Verification + Turnstile for public `cloud` deployments).
2. **Configure Object Storage (`/admin/infra`)**:
   - Keep `local` (`/data/blobs`) for single-node self-hosting, or switch live to **S3-compatible storage** (Cloudflare R2, AWS S3, Aliyun OSS, Garage, SeaweedFS). All blobs are content-addressed and deduplicated by SHA-256 (`blob_objects`).
3. **Configure Authentication & OAuth (`/admin/security`)**:
   - Optional **OIDC Single Sign-On** (Pocket ID, Authentik, Keycloak, Okta, Authelia).
   - Optional **Google & Microsoft Mail XOAUTH2** client credentials so users can connect Gmail and Outlook accounts with one click (for private Google `External` OAuth apps, click **Publish App** on the consent screen so Google does not expire refresh tokens after 7 days; for Microsoft Entra, select `/common` multitenant + personal accounts and ensure M365 work mailboxes have `Authenticated SMTP` enabled).
4. **Configure Site AI Pool (`/admin/ai` & `/admin/privacy`)**:
   - Add your primary chat, classification, and embedding provider(s) from the built-in `@earendil-works/pi-ai` catalog (or custom OpenAI-compatible gateway; `self_hosted` admins default to `AI_ALLOW_PRIVATE_ENDPOINTS=true` and can connect host Ollama/vLLM via reachable LAN/bridge IP such as `http://192.0.2.10:11434/v1` while user BYOK stays strictly public-only).
   - Review the **Global Privacy Baseline** in `/admin/privacy` (`EMAIL`, `PHONE`, `ID_CARD`, `BANK_CARD`, `OTP`, `SECRET`, `IP`).
5. **Optional Managed Domain Mail Server (`/admin/mailserver`)**:
   - Connect a Stalwart v1.2.1 sidecar (`deploy/docker-compose.mailserver.yml`) or external Stalwart cluster, add your domain, publish the generated `TXT`/`MX`/DKIM records, and run **Verify DNS**.

---

## 3. Reference: The 9 `/admin/*` Workbenches

> `/admin/*` routes, `admin.json` translations, and `recharts` bundles are physically code-split via `React.lazy` so non-admin webmail users never download admin assets. In `self_hosted` mode (`BILLING_ENABLED=false`), `/admin/plans` and `/admin/orders` are hidden and rejected on the backend.

### 3.1 Overview (`/admin`)
- Displays total users, active mailboxes, message/thread counts, 14-day AI & revenue/activity charts, and quick links to subsystem health.

### 3.2 Users & Containment (`/admin/users`)
- Search accounts, inspect storage consumption and connected mailbox counts, promote/demote roles, and adjust plan assignments or manual credit grants (`BILLING_ENABLED=true`).
- **5-Way Atomic User Containment**: Disabling a user (`POST /api/v1/admin/users/{id}/status`) immediately revokes active `bryfo_session` cookies, disconnects live `/api/v1/events` SSE streams, pauses IMAP `IDLE` & background syncs, rejects pending MCP approvals, and revokes all `/mcp` Bearer tokens.

### 3.3 AI Routing, Embeddings & Model Pricing (`/admin/ai`)
- Configure upstream Base URLs, encrypted API keys, default Chat / Classification / Summarization models, and Embedding model + vector dimensions.
  - Dimensions `<= 2000` use standard `pgvector` `vector` HNSW indexes; dimensions `2001–4000` automatically use `halfvec` HNSW indexes.
- When `BILLING_ENABLED=true`, configure per-model input/output token rates (`shopspring/decimal` ceiling conversion into integer credits) and `min_charge_credits`.

### 3.4 Global Privacy Baseline (`/admin/privacy`)
- Manage the mandatory instance-wide outbound PII redaction rules (`obfuscate` format-preserving vs. `placeholder` mode) that execute before every site-AI prompt and tool response. Users can add stricter personal rules in `Settings -> Personal Privacy`, but cannot weaken the global baseline.

### 3.5 Storage, Observability & System Health (`/admin/infra`)
- **Deduplication & Storage Telemetry**: Real-time unique SHA-256 object count, reference count, physical bytes stored, and `cloud` on-demand IMAP attachment threshold (`STORAGE_ONDEMAND_THRESHOLD_BYTES`, default `2 MiB` in `cloud`).
- **Object Storage Hot-Switch (`DynamicStore`)**: Configure S3 endpoint, region, bucket, path-style toggle, credentials, and presigned download settings without restarting containers.
- **Manual Garbage Collection**: Trigger an immediate two-phase tombstone GC sweep (`Trigger GC`, Step-Up protected) outside the default 6-hour cron schedule.
- **Observability & Runtime Tuning**: Live-adjust `LOG_LEVEL`, `SENTRY_DSN`, Prometheus `METRICS_TOKEN`, and IMAP `IDLE` concurrency/tiering parameters, and inspect PostgreSQL, Valkey, and Asynq queue depths (`critical`, `default`, `low`).

### 3.6 Managed Mail Server (`/admin/mailserver`)
- **Connection & Probe**: Bind Bryfo to Stalwart v1.2.1 (`sidecar` or `external`) over JMAP (`Basic` or `Bearer`), internal IMAP/SMTP, and optional `self_hosted` external client endpoints (`POST /api/v1/admin/mailserver/test` verifies JMAP, IMAP, and SMTP non-destructively).
- **Domains & Automated DNS Verification**: Provision custom domains with `ed25519` or `rsa2048` DKIM keys, inspect expected vs. live DNS records (`_bryfo-verify` ownership `TXT`, `MX`, single valid `SPF`, `DKIM`, and `DMARC`), and configure `admin_only` vs. `self_claim` allocation policies, minimum plan tiers, per-user mailbox caps (`1–50`), quotas, and custom reserved localparts.
- **Mailboxes & Durable Operations Queue**: Assign, suspend, adjust quotas, or destroy managed mailboxes (`202 Accepted` tracked via `/admin/mailserver/cleanup-tasks` with exponential-backoff upstream reconciliation). Full wire contract: [MAILSERVER_API_CONTRACT.md](./MAILSERVER_API_CONTRACT.md).

### 3.7 Security, Auth Providers & Circuit Breakers (`/admin/security`)
- **24-Hour Security Posture**: Summarizes failed logins, Step-Up lockouts, blocked SSRF/rate-limit events, and active admin accounts.
- **Site Policy & Maintenance Banner**: Toggle open registration, mandatory email verification, `billing_enabled`, and an optional workspace-wide maintenance banner.
- **5 Blue-Team Emergency Circuit Breakers** (enforced immediately across HTTP, `/mcp`, and Asynq workers):
  1. `emergency_read_only` — Blocks state-changing user mutations across web and API.
  2. `outbound_smtp_paused` — Halts all user SMTP submissions and scheduled sends.
  3. `mcp_disabled` — Rejects all `/mcp` requests instance-wide.
  4. `ai_disabled` — Halts site AI completions, background classification, briefs, and pre-drafts.
  5. `invite_and_oidc_register_paused` — Freezes new account creation via invite codes and OIDC auto-registration.
- **Auth & Anti-Bot Cards**: Configure **System Transactional SMTP**, **OIDC SSO** (`email_verified` enforced, login-gated account linking, OIDC + TOTP challenge), **Google/Microsoft Mail XOAUTH2**, **Cloudflare Turnstile**, **IP / Email / Domain Blocklist**, **Invite Codes**, **Security Alert Notifications**, and **Immutable Forensic Audit Logs** (`security_audit_logs`, protected against `DELETE` and `TRUNCATE` by PostgreSQL triggers).

### 3.8 Plans & Redeem Codes (`/admin/plans`, `BILLING_ENABLED=true`)
- Manage subscription tiers (`free`, `pro`, `ultra`, or custom lowercase slugs) with dual-currency integer minor-unit pricing (`CNY` fen & `USD` cents), storage/account quotas, monthly bonus credit grants, MCP/personal-privacy feature entitlements, and batch-generated SHA-256 hashed redeem codes (`BRYFO-XXXX-XXXX-XXXX`) with CSV export.

### 3.9 Orders & Payment Gateways (`/admin/orders`, `BILLING_ENABLED=true`)
- Configure encrypted credentials for **Stripe Checkout (`USD`)** (subscribe webhook `/api/v1/webhooks/stripe` to `checkout.session.completed` and `invoice.paid`, and enable Customer Portal), **Official Alipay (`CNY`)** (use Alipay's generated `alipay_public_key`, not your app public key), **WeChat Pay V3 (`CNY`)** (with platform certificate map), and **EPay (`CNY`)**.
- Inspect order lifecycles (`pending`, `paid`, `refunded`, `expired`), execute Step-Up audited **Manual Fulfillment** for verified bank/offline transfers, or run **Order Refunds** (`POST /api/v1/admin/orders/{order_no}/refund` performs atomic local credit clawback and restores `prev_plan_snapshot`, after which the operator completes the upstream monetary refund in the payment merchant dashboard).
