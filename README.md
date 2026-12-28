<div align="center">
  <a href="https://bryfo.com">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/banner-dark.svg" />
      <source media="(prefers-color-scheme: light)" srcset="./docs/assets/banner-light.svg" />
      <img alt="Bryfo — All your mail in one fast, private workspace." src="./docs/assets/banner-light.svg" width="100%" />
    </picture>
  </a>

  <br />

  <p>
    <strong>English</strong> · <a href="./README.zh-CN.md">简体中文</a>
  </p>

  <p>
    <a href="https://bryfo.com"><strong>Website</strong></a> ·
    <a href="https://app.bryfo.com"><strong>Bryfo Cloud</strong></a> ·
    <a href="https://docs.bryfo.com"><strong>Docs</strong></a> ·
    <a href="#quick-start"><strong>Quick Start</strong></a> ·
    <a href="#system-architecture"><strong>Architecture</strong></a> ·
    <a href="./docs/API.md"><strong>API &amp; MCP</strong></a> ·
    <a href="./SECURITY.md"><strong>Security</strong></a>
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
    <img alt="Bryfo Unified Inbox Workspace" src="./docs/assets/workspace-light.png" width="100%" />
  </picture>
</div>

<details>
  <summary><strong>Preview the Built-In <code>/admin</code> Control Plane</strong> (hot-reloaded SSO, AI routing, S3 storage, Stalwart mailserver &amp; security policies)</summary>
  <br />
  <img alt="Bryfo Admin Console" src="./docs/assets/admin-dark.png" width="100%" />
</details>

---

## Overview

**Bryfo** is an open-source, privacy-first, AI-native email workspace built as a **single Go binary (`cmd/bryfo`) + React 19 / HeroUI v3 PWA + PostgreSQL 17 (`pgvector`) + Valkey 8 (`Asynq`)**.

The entire application ships under the **MIT License** and supports three runtime modes via `DEPLOYMENT_MODE`:

- **`self_hosted` (Default)** — Zero billing, unlimited local quotas, 4-variable `.env` bootstrap, local disk or S3/R2 storage, invite-code / OIDC registration, persistent IMAP `IDLE`, and optional private LAN AI endpoints (Ollama / vLLM).
- **`cloud`** — Multi-tenant quotas, dual-currency (`USD` & `CNY`) subscriptions & dual-pool credit ledger, 6-digit SMTP verification + Cloudflare Turnstile, S3/R2 deduplicated storage with `> 2 MiB` on-demand IMAP streaming, and active-window tiered IMAP `IDLE`.
- **`local` (Native Client / Zero-Redis SQLite)** — Single-user standalone engine backed by embedded SQLite (`DATABASE_URL=sqlite://./data/bryfo.db`), FTS5 search, and in-process `localbus` event/job dispatch — no PostgreSQL or Valkey required. Runs directly inside the unified **Bryfo Flutter** desktop/mobile client (`client/`) as a pure-Go sidecar or `mobilecore.aar` (pure API mode, zero embedded `web/dist`).

---

## Why Bryfo?

| Capability | What Ships Out of the Box |
| :--- | :--- |
| **Unified Multi-Account Mail** | Standard `IMAP/SMTP` (built-in presets for Gmail, Outlook, Lark, QQ, iCloud, Fastmail) + Google & Microsoft `XOAUTH2` + optional **Stalwart v1.2.1** JMAP managed mailserver control plane (`/admin/mailserver`). Includes RFC 2177 `IDLE` push, bounded streaming ingest (`fetchCmd.Next()`), undo send (`0–30s`), scheduled send, no-reply follow-up reminders (`Awaiting Reply`), optional first-time sender `Screener`, distraction-free newsletter magazine stream (`The Feed`), bulk RFC 8058 unsubscribe & cleanup, filter rules, templates, private thread notes, snoozing, and iCal RSVP (`METHOD:REPLY`). |
| **Unified 5-Platform Native Client (`client/`)** | Single **Flutter** codebase replacing the legacy Electron (`desktop/`) and Kotlin WebView (`mobile/android/`) shells across **Linux, macOS, Windows, Android (`dev.bryfo.mobile`, `minSdk 26`), and iOS**. Unites **Bryfo Cloud**, **Self-Hosted** instances (with PKCE OAuth handoff & TLS cert pinning), and the embedded zero-Redis **Local SQLite** engine (pure-Go `local_lite` sidecar / `mobilecore.aar` with zero `web/dist` bloat). Includes dual-layer mail rendering, 5-skin `DESIGN.md` theming, encrypted persistent cookies, **one-click Web → Local migration**, fast `gzip` Linux AppImage + `16x16`–`512x512` hicolor icons, universal macOS `.dmg`/`.zip`, Windows Inno Setup installer + portable zip, and automated Android APK/AAB releases (`desktop-release.yml`, `android-release.yml`). |
| **AI Without Raw PII Exposure** | Outbound prompts pass through a pure-Go bidirectional PII redaction engine (`EMAIL`, `PHONE`, GB 11643-1999 `ID_CARD`, Luhn `BANK_CARD`, context-gated `OTP`, `SECRET` tokens/JWT/PEM/DB URIs, `IP`) plus custom `UserPrivacyOverlay` rules. Placeholders are stored in AES-256-GCM encrypted Valkey session maps and restored live via `StreamUnmasker`. Includes PII-redacted personal writing style learning from `Sent` mail, opt-in draft-only auto pre-drafted replies (`is_ai_predraft`, never auto-sent), twice-daily & on-demand `AI Briefs` with one-click low-priority batch archive, plain-English rule generation, site-managed models, and **0-credit user BYOK**. |
| **Hybrid Search & Native MCP (`/mcp`)** | Fuses `pg_trgm` lexical search with `pgvector` HNSW cosine similarity (`vector` / `halfvec`) via Reciprocal Rank Fusion (`k=60`) — or SQLite FTS5 in `local` mode — indexing message bodies and bounded local attachments (`<= 2 MiB` `.txt`, `.csv`, `.html`, `.docx`, `.xlsx`, `.pptx`, `.pdf`). Built-in Streamable HTTP MCP server (`bryfo-mail` v0.2.0) exposes 12 tools across 4 scopes (`read_only`, `draft_only`, `confirm_write` human approval, `full`) with `<untrusted_email_content>` prompt-injection isolation. |
| **Defense-in-Depth Security** | Socket-level `netguard` SSRF & anti-DNS-rebinding dialer (unconditional `ForcePublicOnly` on user BYOK), Argon2id password hashing, multi-key AES-256-GCM `KeyRing` with zero-downtime `bryfo rotate-keys`, **WebAuthn Passkeys** (passwordless sign-in, Step-Up, Signal API `404` cleanup & clone detection), TOTP 2FA with replay guard, OIDC SSO, session-bound `X-Bryfo-Step-Up` elevation, `SandboxMediaCSP` + PDF.js Web Worker `<canvas>` previews, and GDPR / migration `.zip` export & cascade erasure. |
| **Fast, Restrained Interface** | **5 theme skins** (`contrast` [default, WCAG AAA], `default`, `glass`, `mouve`, `brutalism`) × 3 color modes (`light`, `dark`, `system`), English (`en`) & Simplified Chinese (`zh-CN`), keyboard-first triage (`j`/`k`, `e`, `Cmd+K`), virtualized lists, lazy-split `/admin/*` chunks, offline PWA, and VAPID Web Push. |

---

## System Architecture

```mermaid
flowchart LR
  Client["Web PWA · Mobile · MCP Client"] --> API["Bryfo Single Binary (Go 1.26)\nAPI · SSE · /mcp · Asynq Worker"]
  API --> PG[("PostgreSQL 17\npg_trgm + pgvector HNSW")]
  API --> VK[("Valkey 8\nSessions · Queues · Encrypted PII Maps")]
  API --> Store[("SHA-256 Dedup Store\nLocal Disk or S3 / R2")]
  API --> NetGuard["netguard SafeDialer\nAnti-SSRF & Anti-Rebinding"]
  NetGuard --> Mail["External IMAP / SMTP / XOAUTH2\nor Managed Stalwart v1.2.1"]
  NetGuard --> AI["Bidirectional PII Shield\nSite AI Pool or User BYOK"]
```

---

## Quick Start

Bryfo keeps static `.env` files minimal — only infrastructure bootstrap keys plus your initial administrator credentials are needed on first boot. Operational integrations (OIDC SSO, Google/Microsoft XOAUTH2, Cloudflare Turnstile, S3/R2 object storage, system SMTP, AI providers, Stalwart mailserver, and payment gateways) are configured live and hot-reloaded inside **`/admin`**.

### 1. Download `docker-compose.yml` & `.env`

```bash
mkdir bryfo && cd bryfo
curl -fsSLO https://raw.githubusercontent.com/bryfo/bryfo/main/docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/bryfo/bryfo/main/.env.example -o .env
chmod 600 .env
```

Edit `.env` and fill in your secrets and initial administrator credentials:

```dotenv
DEPLOYMENT_MODE=self_hosted
APP_PUBLIC_URL=https://mail.example.com
POSTGRES_PASSWORD=<openssl rand -hex 24>
CREDENTIALS_ENCRYPTION_KEYS=1:<openssl rand -base64 32>
BOOTSTRAP_ADMIN_EMAIL=admin@example.com
BOOTSTRAP_ADMIN_PASSWORD=<strong-8-to-128-char-password>
```

> **Important — Initial Admin Login & LAN HTTP Notes**:
> - **Zero Default Passwords**: Bryfo has **no hardcoded `admin/admin` account**, and `self_hosted` defaults to **invite-only registration** (`open_registration = false`). `BOOTSTRAP_ADMIN_EMAIL` and `BOOTSTRAP_ADMIN_PASSWORD` (`8–128` chars; `ChangeMe123!` is rejected) seed your initial `admin` account when the `users` table is empty. If you already booted without setting them, add both lines to `.env` and run `docker compose up -d app` — once signed in, you can remove `BOOTSTRAP_ADMIN_PASSWORD` from `.env`.
> - **LAN / Local HTTP vs. Production HTTPS**: `APP_PUBLIC_URL` must match the exact URL you open in your browser (`https://` automatically enables `Secure` cookies and enforces `Origin` CSRF checks). For direct LAN HTTP testing without a reverse proxy (e.g. `http://192.0.2.10:8080`), set `BRYFO_LISTEN_HOST=0.0.0.0` and `APP_PUBLIC_URL=http://192.0.2.10:8080`.
> - **Compose Flavors**: Root [`docker-compose.yml`](./docker-compose.yml) pulls the Cosign-signed multi-arch image (`ghcr.io/bryfo/bryfo:latest`, `linux/amd64` & `linux/arm64`) for CLI, Portainer, Dockge, and NAS. For hardened cloud/production setups (`read_only` rootfs, `cap_drop: ALL`, memory caps, and Stalwart / TEI sidecar overlays), use [`deploy/docker-compose.yml`](./deploy/docker-compose.yml) as documented at **[docs.bryfo.com](https://docs.bryfo.com)** and [docs/DEPLOYMENT.md](./docs/DEPLOYMENT.md).

### 2. Start Services & Sign In

```bash
docker compose up -d
```

Open `APP_PUBLIC_URL` in your browser, sign in with `BOOTSTRAP_ADMIN_EMAIL` + `BOOTSTRAP_ADMIN_PASSWORD`, enable **TOTP 2FA** in **Settings -> Security**, and open **`/admin`** to generate team invite codes or configure S3, OIDC, XOAUTH2, and AI providers.

### 3. Reverse Proxy (Nginx / Caddy)

Bryfo binds to `127.0.0.1:8080` (`BRYFO_LISTEN_HOST` / `BRYFO_HTTP_PORT`) inside a non-root (`bryfo:bryfo`), read-only container. Point Nginx or Caddy to `127.0.0.1:8080` and **disable response buffering on SSE routes** (`/api/v1/events` and `/api/v1/ai/conversations/*/messages` require `proxy_buffering off` / `X-Accel-Buffering: no`). Complete templates are in [docs/DEPLOYMENT.md](./docs/DEPLOYMENT.md).

---

## Local Development

Use the root [Makefile](./Makefile) for consistent development, migrations, and verification:

```bash
make dev-infra         # Start local PostgreSQL 17 (pgvector) & Valkey 8
make migrate-status    # Inspect SQL migration state & SHA-256 checksums
make dev-backend           # Run Go API + Asynq worker
make dev-frontend          # Run Vite dev server on :5173
make client-analyze        # Run Flutter static analysis for client/
```

```bash
make lint                  # go vet ./... + frontend tsc -b
make test                  # Go unit suite + Vitest frontend suite
make client-test           # Flutter widget & unit tests for client/
make test-race             # Go test suite with -race enabled
make e2e                   # Playwright end-to-end UI/UX & security smoke suite
make build                 # Production web assets + Go binary at bin/bryfo
make build-sidecar         # Build pure-Go local_lite sidecar into client/build/sidecar/
make build-mobilecore-aar  # Build pure-API mobilecore.aar (no web-dist) into client/android/app/libs/
make client-linux          # Build Go sidecar + Flutter Linux release bundle
make client-android-debug  # Build Android arm64 debug APK via Flutter
make client-android-release # Build Android split-per-ABI release APKs via Flutter
make client-icons          # Regenerate cross-platform Flutter icons from client/assets/icons/
```

---

## Documentation

| Guide | Contents |
| :--- | :--- |
| [User Guide](./docs/USER_GUIDE.md) | Connecting mailboxes, `Screener`, `The Feed`, `AI Briefs`, hybrid search syntax, PII shield, `0`-credit BYOK, `/mcp` setup, and keyboard shortcuts |
| [Admin Control Plane Guide](./docs/ADMIN_GUIDE.md) | First-boot setup across all 9 `/admin/*` workbenches, `X-Bryfo-Step-Up`, hot-reloaded OIDC/XOAUTH2/S3/AI, and emergency circuit breakers |
| [Architecture Guide](./docs/ARCHITECTURE.md) | Component topology, `APP_MODE` split deployments, IDLE sync, blob dedup/GC, AI RRF search, and PII redaction flows |
| [Deployment & Operations](./docs/DEPLOYMENT.md) | Docker Compose overlays (Stalwart mailserver & TEI embeddings), `BRYFO_*` variables, S3/OIDC setup, Prometheus/Grafana, and `age`-encrypted backups |
| [Operations Runbook](./docs/operations.md) | Upgrades, rollbacks, disaster recovery drills, zero-downtime `bryfo rotate-keys`, and reverse-proxy configs |
| [API & MCP Reference](./docs/API.md) | REST (`/api/v1`), SSE (`/api/v1/events`), Streamable HTTP MCP (`/mcp`), `X-Bryfo-Step-Up`, and structured error codes |
| [Managed Mail Server Contract](./docs/MAILSERVER_API_CONTRACT.md) | Stalwart v1.2.1 JMAP provisioning, automated DNS verification (`MX`/`SPF`/`DKIM`/`DMARC`), and mailbox lifecycle |
| [Commercial Cloud Architecture](./docs/commercial-architecture.md) | Multi-tenant `cloud` billing, dual-pool ledger, USD/CNY gateways, on-demand IMAP storage, and `/admin/*` chunk isolation |
| [Privacy & Data Handling](./docs/PRIVACY.md) | Credential encryption, bidirectional AI PII redaction, vector embeddings, retention TTLs, and GDPR export/erasure |
| [Security Architecture](./docs/SECURITY.md) | Threat model, `netguard` SSRF defense, CSP/PDF.js sandboxing, CSRF & `TRUSTED_PROXIES`, and coordinated disclosure |
| [Engineering Guardrails](./AGENTS.md) | Architectural invariants, security non-negotiables, HeroUI v3 rules, and pre-PR checklist |
| [Contributing](./CONTRIBUTING.md) · [Code of Conduct](./CODE_OF_CONDUCT.md) | Contributor workflow and community standards |

---

## License & Security

- Licensed under the **[MIT License](./LICENSE)**.
- Found a security vulnerability? Please report it privately via **[GitHub Private Vulnerability Reporting](https://github.com/bryfo/bryfo/security/advisories/new)** as detailed in [SECURITY.md](./SECURITY.md) — never in public issues.
