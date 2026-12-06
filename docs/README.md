# Bryfo Documentation Index

Canonical open-source engineering, operator, and end-user documentation for **Bryfo** (`v0.2.1+`).

---

## 1. Product & Administrator Guides

| Document | Audience | Summary |
| :--- | :--- | :--- |
| [USER_GUIDE.md](./USER_GUIDE.md) | End Users & Power Users | Connecting mailboxes (`XOAUTH2`, presets, managed domains, `.mbox`/`.eml` import), `Screener`, `The Feed`, `AI Briefs`, hybrid search operators, bidirectional PII redaction, `0`-credit BYOK, external `/mcp` agent setup, and keyboard shortcuts |
| [ADMIN_GUIDE.md](./ADMIN_GUIDE.md) | Instance & Cloud Admins | Post-bootstrap configuration inside `/admin/*`, `X-Bryfo-Step-Up` elevation, S3/R2 hot-switching, OIDC/XOAUTH2/Turnstile, AI pool & token pricing, Stalwart mailserver management, and 5 blue-team circuit breakers |

---

## 2. Self-Hosting & Production Operations

| Document | Audience | Summary |
| :--- | :--- | :--- |
| [DEPLOYMENT.md](./DEPLOYMENT.md) | Self-Hosters & DevOps | Quick-start vs. hardened Docker Compose stacks, Stalwart v1.2.1 & TEI sidecar overlays, `BRYFO_*` bootstrap variables, Nginx/Caddy SSE proxy templates, Prometheus/Grafana monitoring, and `age`-encrypted backups |
| [operations.md](./operations.md) | SRE & Operators | Zero-downtime upgrades, rollbacks, cross-host disaster recovery drills (`restore.sh --dry-run`), `bryfo rotate-keys` key-ring re-encryption, Valkey memory tuning, and `cloud` mode operations |

---

## 3. Architecture, API & Protocol Contracts

| Document | Audience | Summary |
| :--- | :--- | :--- |
| [ARCHITECTURE.md](./ARCHITECTURE.md) | Developers & Architects | Single-binary + split `APP_MODE` topologies, IMAP `IDLE` tiering, SHA-256 deduplicated storage & two-phase GC, `pg_trgm` + `pgvector` HNSW RRF search, and Magpie tool-calling PII unmask/remask pipeline |
| [API.md](./API.md) | Integrators & Agent Authors | Full HTTP `/api/v1`, SSE `/api/v1/events`, and Streamable HTTP MCP `/mcp` reference (`bryfo-mail` `v0.2.0`), rate limits, CSRF rules, and structured error codes |
| [MAILSERVER_API_CONTRACT.md](./MAILSERVER_API_CONTRACT.md) | Backend & Frontend Devs | Managed Stalwart v1.2.1 JMAP control-plane routes, TypeScript DTOs, DNS ownership/SPF/DKIM/DMARC checks, durable `202` cleanup operations, and localpart validation vectors |
| [commercial-architecture.md](./commercial-architecture.md) | Cloud Operators & Contributors | `self_hosted` vs. `cloud` capability matrix, integer dual-currency (`USD`/`CNY`) billing, append-only dual-pool `credit_ledger`, fail-closed webhooks, and lazy-loaded `/admin/*` chunk isolation |

---

## 4. Security, Privacy & Contributor Standards

| Document | Audience | Summary |
| :--- | :--- | :--- |
| [SECURITY.md](./SECURITY.md) | Security Auditors & Operators | Threat model, socket-level `netguard` anti-SSRF/anti-rebinding, `SandboxMediaCSP` + PDF.js `<canvas>` isolation, Argon2id/AES-256-GCM cryptography, TOTP/OIDC/Step-Up controls, and private vulnerability disclosure |
| [PRIVACY.md](./PRIVACY.md) | Users, DPOs & Auditors | Data inventory, 7 built-in PII validators + `UserPrivacyOverlay`, encrypted Valkey session maps, retention windows, and GDPR `.zip` export / cascade erasure |
| [../AGENTS.md](../AGENTS.md) | Contributors & Coding Agents | Architectural invariants, security merge-blockers, HeroUI v3 rules, and pre-PR verification checklist |
| [../CONTRIBUTING.md](../CONTRIBUTING.md) | Open-Source Contributors | Local development setup, testing commands (`make lint`, `make test-race`, `make e2e`), and pull request conventions |
