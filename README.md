# Bryfo

**English** | [简体中文](README.zh-CN.md)

Bryfo is a modern, privacy-first, AI-native open-source email workspace built with a **single-binary Go backend (`cmd/bryfo`), React 19 / HeroUI v3 PWA frontend, PostgreSQL 17 (`pgvector`), and Valkey 8 (`Asynq`)**. It supports both **`self_hosted`** and multi-tenant **`cloud`** deployment modes under the **MIT** license.

---

## Key Features

- **Multi-Account Mail Sync & Complete Inbox Workflows**
  - Connects standard IMAP/SMTP providers (with built-in ISP presets) as well as Google and Microsoft XOAUTH2 accounts.
  - RFC 2177 IMAP `IDLE` real-time push (25-minute `DONE` renewal plus Cloud active-window tiering) paired with bounded streaming message hydration (`fetchCmd.Next()`).
  - Supports custom folders, scheduled sending, undo-send cancellation windows (`<= 60s` Valkey tokens), automated filter rules, reusable templates, private thread notes, automatic contact collection, iCal RSVP (`METHOD:REPLY`), snoozing, and RFC 8058 one-click unsubscribe.
- **Defense-in-Depth Security Architecture**
  - **`netguard` SSRF Defense**: Pre-resolves DNS, blocks loopback, RFC 1918, CGNAT (`100.64.0.0/10`), cloud metadata (`169.254.169.254`, `fd00:ec2::254`), and reserved CIDRs, and dials the validated literal IP directly to eliminate DNS rebinding. User BYOK AI endpoints strictly force public-only dialing (`ForcePublicOnly`).
  - **Cryptography & Key Rotation**: Uses Argon2id (`t=3, m=64MiB, p=2`) password hashing and multi-key AES-256-GCM `KeyRing` envelope encryption (`CREDENTIALS_ENCRYPTION_KEYS`), with zero-downtime key rotation (`bryfo rotate-keys`) across all 5 encrypted PostgreSQL tables and live Valkey `privacy:sess:*` & `totp:pending:*` keys.
  - **Auth, Step-Up 2FA & Sandboxing**: TOTP 2FA (Valkey staging & replay guard + 10 recovery codes), OIDC SSO, session-bound `X-Bryfo-Step-Up` elevation tokens (with brute-force lockout), `bryfo_session` HttpOnly cookies, strict CSRF & trusted-proxy header validation (`TRUSTED_PROXIES`), `SandboxMediaCSP` attachment/BIMI/receipt isolation, PDF.js Web Worker `<canvas>` rendering, and default `X-Robots-Tag: noindex, nofollow` anti-indexing protection.
  - **GDPR Portability & Erasure**: Streams `.zip` exports (`mail.mbox`, `messages_metadata.json`, `contacts.json`, `manifest.json`), imports `.eml`/`.mbox` archives (up to `256 MiB` / `2,000` messages), and performs cascading account deletion (`DeleteUserCascade`).
- **AI Hybrid Search, Privacy Masking Overlay & MCP Server**
  - **Hybrid Retrieval**: Combines `pg_trgm` lexical search and `pgvector` HNSW cosine similarity (`vector`/`halfvec`) fused via Reciprocal Rank Fusion (`k=60`, `1.2` semantic weight).
  - **Bidirectional PII Protection**: Combines 7 built-in RE2 + mathematical validators (`EMAIL`, `PHONE`, GB 11643-1999 `ID_CARD`, Luhn `BANK_CARD`, context-gated `OTP`, `SECRET` tokens/JWT/DB URI/PEM, `IP`) with append-only `UserPrivacyOverlay`, encrypted Valkey session maps, 6-round Magpie tool-calling mask/unmask loops, and digit-boundary-guarded `StreamUnmasker`.
  - **Dual-Track AI (`site` / `byok`) & MCP `/mcp`**: Supports both platform credits and user-supplied BYOK keys; exposes a Streamable HTTP MCP server (`bryfo-mail` v0.2.0) with 12 tools, 4 scopes (`read_only`, `draft_only`, `confirm_write`, `full`), `<untrusted_email_content>` isolation wrappers, and per-token `apply_privacy_filter`.
- **Content-Addressable Storage & Dual-Currency Billing (`cloud` Mode)**
  - SHA-256 blob deduplication (`sha256/<2>/<2>/<sha256>`) with two-phase tombstone garbage collection (1h grace window + `FOR UPDATE SKIP LOCKED` sweeper), supporting local disk or S3 / R2 / Garage / OSS and 35 MiB-capped on-demand IMAP fetching with 7-day ephemeral caching.
  - Optional `BILLING_ENABLED=true` subsystem featuring `int64` + `shopspring/decimal` precision, dual-currency (`CNY` & `USD`) pricing, dual credit pools (`credit_buckets` ordered by `expires_at ASC` before `paid_credits`), idempotent `credit_ledger`, plan proration previews, and fail-closed webhooks for Stripe, Alipay, WeChat Pay V3, and EPay.
- **HeroUI v3 Interface, English-First i18n & PWA**
  - Ships **5 built-in theme skins** (`default`, `glass`, `mouve`, `brutalism`, `contrast` WCAG AAA) across 3 color modes (`light`, `dark`, `system`), English (`en`) & Simplified Chinese (`zh-CN`) localization, live SSE updates, offline PWA support, and VAPID Web Push notifications.

---

## Documentation Index

| Document | Description |
| :--- | :--- |
| [Architecture Guide](docs/ARCHITECTURE.md) | System Mermaid diagram, `APP_MODE` topologies, and data flows for IDLE sync, send/undo/schedule, blob dedup & GC, AI hybrid search + PII masking, and billing webhooks |
| [API Reference](docs/API.md) | Complete REST (`/api/v1`), SSE (`/api/v1/events`), MCP Streamable HTTP (`/mcp`), `X-Bryfo-Step-Up` header, rate-limit, and admin API documentation |
| [Managed Mail Server API Contract](docs/MAILSERVER_API_CONTRACT.md) | Stalwart v1.2.1 JMAP control-plane endpoints (`/api/v1/mailserver`, `/api/v1/admin/mailserver`), domain DNS verifier, and error codes |
| [Deployment & Operations](docs/DEPLOYMENT.md) | Hardened Docker Compose deployment, `BRYFO_*` env vars, `bryfo migrate` / `rotate-keys`, `self_hosted` vs `cloud` defaults, S3/OIDC/payment setups, Prometheus/Grafana, and encrypted backup/restore |
| [Operations Runbook](docs/operations.md) | Day-2 production runbook covering upgrades, rollbacks, disaster recovery drills, key rotation, Valkey OOM troubleshooting, and Nginx/Caddy reverse-proxy configs |
| [Commercial Cloud Architecture](docs/commercial-architecture.md) | Multi-tenant `cloud` design covering dual-pool credit ledgers, dual-currency gateways, S3 on-demand storage, tiered IMAP IDLE, and `/admin/*` console isolation |
| [Privacy & Data Handling](docs/PRIVACY.md) | End-to-end data processing disclosure (`v2026-11`): credential encryption, bidirectional AI PII redaction, vector embeddings, MCP controls, retention TTLs, and GDPR export/erasure |
| [Security Architecture](docs/SECURITY.md) | Threat model, `netguard` SSRF defense, CSP/PDF.js sandboxing, CSRF & trusted proxies, envelope encryption, fail-closed payment checks, and vulnerability disclosure |
| [Engineering Guardrails](AGENTS.md) | Mandatory architecture boundaries, security invariants, HeroUI v3 / mobile UX rules, and testing standards for contributors and AI agents |
| [Contributing Guide](CONTRIBUTING.md) | Local prerequisites, unified `Makefile` targets, repo layout, and pull request checklist |
| [Code of Conduct](CODE_OF_CONDUCT.md) | Contributor Covenant v2.1 community standards |

---

## Quick Start (Hardened Docker Compose)

1. **Configure Environment**

   ```bash
   cd deploy
   cp .env.example .env
   chmod 600 .env
   ```

   Configure the minimal bootstrap settings (`APP_PUBLIC_URL`, `TRUSTED_PROXIES`, `POSTGRES_PASSWORD`, `CREDENTIALS_ENCRYPTION_KEYS`, and optional `BOOTSTRAP_ADMIN_*`); remaining integrations (OIDC, Google/Microsoft XOAUTH2, Turnstile, S3 storage, system SMTP, Stalwart mailserver, and payment gateways) can be configured directly in `/admin/*`.

2. **Start the Stack**

   ```bash
   docker compose up -d --build
   ```

3. **Configure TLS Reverse Proxy**

   Bryfo listens on `127.0.0.1:8080` (configurable via `BRYFO_LISTEN_HOST` and `BRYFO_HTTP_PORT`) inside a hardened non-root (`bryfo:bryfo`), read-only container. Terminate HTTPS with Nginx or Caddy and proxy to `127.0.0.1:8080`, ensuring **response buffering is disabled on SSE routes** (`/api/v1/events` and `/api/v1/ai/conversations/*/messages` require `proxy_buffering off` and `X-Accel-Buffering: no`). See [Deployment & Operations](docs/DEPLOYMENT.md) for complete examples.

---

## Local Development

Use the root [Makefile](Makefile) for consistent backend, frontend, database migration, and test workflows:

```bash
# 1. Start local PostgreSQL 17 (pgvector) & Valkey 8 on 127.0.0.1:5432 and :6379
make dev-infra

# 2. Inspect migration status or preview pending SQL migrations
make migrate-status
make migrate-dry-run

# 3. Start Go API + Worker process (terminal 1)
make dev-backend

# 4. Start Vite frontend dev server on :5173 (terminal 2)
make dev-frontend
```

### Common Developer Targets

```bash
make lint        # Run go vet ./... and frontend tsc -b
make test        # Run Go unit tests and Vitest frontend tests
make test-race   # Run Go test suite with -race enabled
make build       # Build web assets and Go binary at bin/bryfo
make e2e         # Run Playwright end-to-end tests
make backup      # Run scripts/backup.sh using deploy/.env settings
```

---

## License & Security Reporting

- Released under the [MIT License](LICENSE).
- Please report security vulnerabilities privately via GitHub Security Advisories as described in [docs/SECURITY.md](docs/SECURITY.md) (and [SECURITY.md](SECURITY.md)) — never in public issues or pull requests.
