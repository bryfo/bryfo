# Privacy & Data Handling (`v2026-11`)

This document describes how **Bryfo** collects, processes, protects, retains, and deletes user data across both self-hosted (`self_hosted`, MIT) and multi-tenant hosted (`cloud`) deployments.

> Related technical reference: [Security Architecture](SECURITY.md)

---

## 1. Core Privacy Commitments

- **No Advertising or Model Training**: Bryfo contains no ad trackers, does not sell user profiles, and never uses user emails or attachments to train AI models.
- **Code-Enforced Boundaries**: Remote tracking image proxying (`/api/v1/proxy/image`), credential envelope encryption (`KeyRing`), outbound PII masking (`internal/privacy`), Step-Up authentication (`X-Bryfo-Step-Up`), and cascading GDPR erasure (`DeleteUserCascade`) are enforced directly in backend handlers and database schema.
- **Full Open-Source Auditability**: Self-hosted operators and end users can inspect all data flows directly in the repository source code.

---

## 2. Data Categories & Processing Purposes

| Category | Stored Data | Purpose & Protection | Implementation Reference |
| :--- | :--- | :--- | :--- |
| **Account & Authentication** | Email address, display name, Argon2id password hash (`t=3, m=64 MiB, p=2`), optional TOTP 2FA seed, active session IP / User-Agent / timestamps | Account login, session management (`bryfo_session` HttpOnly cookie, 7-day TTL), brute-force rate limiting, and per-device session revocation | `backend/internal/auth/`, `backend/cmd/bryfo/` |
| **Connected Mailboxes & Mail Content** | Google/Microsoft XOAUTH2 tokens or IMAP/SMTP credentials, synced headers, message bodies, attachments, folders, drafts, contacts, filter rules, and managed mailbox records (if enabled) | Multi-account sync and inbox workflows; mailbox secrets use AES-256-GCM encryption at rest and are never exposed after write | `backend/internal/mail/`, `backend/internal/mailserver/` |
| **Tracking Protection & Media Sandbox** | Trusted remote-image sender allowlist (`privacy/trusted-senders`) and cached MIME objects | Untrusted remote tracking images are blocked by default or fetched via `/api/v1/proxy/image` with `netguard` SSRF checks so senders do not receive your client IP | `backend/internal/api/router_mail_ux.go`, `backend/internal/netguard/` |
| **Billing & Credits (Cloud Mode Only)** | Subscription tier, credit balance ledger (`credit_ledger`), order numbers, gateway webhook status (Stripe, Alipay, WeChat Pay V3, EPay) | Quota tracking and idempotent billing fulfillment; full card numbers and payment passwords are never stored by Bryfo | `backend/internal/billing/` |
| **Optional Web Push** | VAPID subscription endpoints and quiet-hours preferences (default timezone `UTC`; stored only when explicitly enabled by user) | Delivers browser notifications (`push_subscriptions`, `user_push_preferences`) | `backend/internal/extras/webpush.go` |

---

## 3. AI Processing, Bidirectional PII Redaction & Semantic Search

### 3.1 Built-In & User-Layered PII Redaction (`backend/internal/privacy/`)
Before email content or user prompts are sent to an external LLM endpoint (including both hosted models and BYOK):

1. **7 Built-In Validators**: RE2 pattern + mathematical/context validators match `EMAIL`, `PHONE`, `ID_CARD` (GB 11643-1999 checksum), `BANK_CARD` (Luhn mod-10), context-gated `OTP`, `SECRET` (API tokens, JWTs, PEM private keys, DB URIs), and `IP` addresses (`builtin_rules` in `internal/privacy/config.go`).
2. **User Overlay (`UserPrivacyOverlay`)**: Users may add personal allowlist entries and custom Go RE2 regex rules (`PUT /api/v1/privacy/my-config`) on top of the immutable site privacy baseline.
3. **Ephemeral AES-256-GCM Surrogate Maps**: Original values are replaced deterministically with format-preserving surrogates in `obfuscate` mode (e.g., `u_...@example.invalid`, Luhn-preserving numeric surrogates, `[OTP_1]`) or `{{KIND_xxxxxxxx}}` tokens in `placeholder` mode. Session maps are encrypted with `KeyRing` inside Valkey (`privacy:sess:*`, 24-hour TTL; purged immediately on conversation/account deletion) and restored inline as responses stream back to the browser (`StreamUnmasker`).

### 3.2 Semantic Search Embeddings (`pgvector` HNSW)
- **Self-Hosted Internal Sidecar (`deploy/docker-compose.embedding.yml`)**: Operators can deploy an isolated local embedding container (such as Hugging Face TEI with quantized INT8 `bge-m3`) attached solely to the private `embedding-internal` bridge network with zero public host ports, ensuring email chunks never leave the server infrastructure.
- **Configurable Redaction Scope**: `embedding_mode` (`high_risk_only` | `full` | `off`) controls PII masking before vector indexing and query embedding (`internal/ai/embeddings.go`, `internal/ai/rag.go`).

### 3.3 Bring Your Own Key (BYOK) & Telemetry Hygiene
- Personal BYOK API keys (`user_ai_configs`) are encrypted at rest with AES-256-GCM, enforce strict public-only outbound dialing (`ForcePublicOnly`) to prevent SSRF, keep local PII redaction enabled, and consume zero platform credits. Prompts sent to a BYOK endpoint are governed by the chosen provider's privacy terms.
- AI telemetry (`ai_usage_logs`) records only model identifier, token counts, latency, redacted category hit counts, and status/error codes — never raw email text or chat prompts.

---

## 4. External AI Agents (`/mcp` Guardrails)

External Model Context Protocol access via Streamable HTTP (`/mcp`) is disabled until a user creates a Bearer token (`POST /api/v1/mcp/tokens`):

- Each token carries an explicit capability scope (`read_only`, `draft_only`, `confirm_write`, or `full`), optional `allowed_account_ids` restrictions, and a `120 req/min` rate limit.
- Under `confirm_write`, mutating operations (such as sending or deleting mail) pause in `mcp_pending_actions` (15-minute TTL) until approved in the web UI.
- Email bodies delivered over MCP are wrapped in `<untrusted_email_content>` markers against indirect prompt injection, and per-token `apply_privacy_filter` scrubs PII from tool JSON responses before transmission.

---

## 5. Encryption at Rest, Sandboxing & Sub-Processors

- **Multi-Key Envelope Encryption (`KeyRing`)**: Protects 5 PostgreSQL secret surfaces (`mail_accounts`, `system_settings`, `users.totp_secret_enc`, `privacy_alias_configs`, `user_ai_configs`) plus active Valkey `privacy:sess:*` and `totp:pending:*` keys, with zero-downtime rotation via `bryfo rotate-keys`.
- **Execution Sandboxes**: HTML emails render in restricted frames (`sandbox="allow-same-origin"` without scripts), attachments/BIMI/receipts enforce `SandboxMediaCSP`, and PDF attachments render locally in a PDF.js Web Worker `<canvas>`.
- **SHA-256 Deduplicated Blobs & GC**: Attachments and raw MIME blobs reside on local disk or S3-compatible object storage. Cloud on-demand IMAP fetches expire ephemally after 7 days; unreferenced blobs enter a 1-hour tombstone grace period before garbage collection removes them physically.
- **External Sub-Processors (Triggered Only When Enabled/Used)**:
  1. Connected mailbox providers (Google, Microsoft, or user-configured IMAP/SMTP servers).
  2. External LLM / embedding providers when external AI or non-local embeddings are invoked.
  3. Cloudflare Turnstile for signup/password-reset abuse prevention (only when configured).
  4. Payment gateways (Stripe, Alipay, WeChat Pay V3, EPay) for paid orders in `cloud` mode.

---

## 6. Self-Hosted (`self_hosted`), Cloud (`cloud`) & Local SQLite (`local`)

- **Self-Hosted (`self_hosted`, MIT)**: PostgreSQL, Valkey, blob storage, encryption keys, and local embedding containers stay 100% under the operator's infrastructure. Bryfo sends zero telemetry, analytics, or license calls home.
- **Local SQLite (`local`, Desktop / Single-Binary)**: Stores all mail, indexes (FTS5), rules, notes, and passkeys on the user's own device inside a single SQLite database + local blob directory with zero PostgreSQL or Valkey dependencies.
- **Cloud (`cloud`)**: Enforces tenant row scoping, forced public-only BYOK dialing (`ForcePublicOnly`), Step-Up 2FA/Passkey verification for high-risk actions, and append-only database triggers blocking `DELETE`/`TRUNCATE`/mutation on `security_audit_logs`.

---

## 7. Retention Timelines, Data Export & Permanent Erasure

| Data / Artifact | Retention / TTL | Removal Mechanism |
| :--- | :--- | :--- |
| Valkey PII session maps (`privacy:sess:*`) | 24 hours | Automatic Redis/Valkey expiry or key rotation |
| Web login sessions (`bryfo_session`) | 7 days | Instant manual revocation in **Account Center -> Devices & Clients** |
| Undo-send cancellation tokens | Up to 30 seconds | Discarded on cancellation or delivery |
| MCP write approvals / Step-Up tokens | 15 min (MCP) / 10 min (Step-Up) | Automatic TTL expiry or rejection/logout |
| Mailboxes, messages, vectors, attachments | Until disconnected or account deleted | Cloud on-demand cache expires in 7d; tombstone GC sweeps unreferenced blobs after 1h |
| Security audit & AI usage logs | De-identified after erasure | Foreign keys set to `NULL` (`ON DELETE SET NULL`); zero email bodies stored |

- **Data Export & Encrypted Migration Bundles (`GET` / `POST /api/v1/account/export`, `POST /api/v1/account/restore`)**: Protected by `X-Bryfo-Step-Up`. Supports `config_only` and `full` `.zip` archives (`mail.mbox`, `messages_metadata.json`, `contacts.json`, `manifest.json`). When `include_credentials=true` with a passphrase (`>= 12` chars), mailbox and AI keys are sealed inside `credentials_vault.json` using **Argon2id (`t=3, m=64 MiB, p=2`) + AES-256-GCM** (with KDF upper-bound validation on decrypt to prevent DoS); omitting it exports zero secrets.
- **Permanent Account Deletion (`POST /api/v1/auth/account/delete`)**: Protected by `X-Bryfo-Step-Up` and explicit confirmation (`DELETE` or account email). Executes `DeleteUserCascade` in a single transaction, deleting user profile, mail accounts, messages, attachment/blob references, embeddings, drafts, notes, rules, AI conversations, personal privacy configs, and MCP tokens (and queuing managed mailbox cleanup when enabled).

---

## 8. Version & Reporting Channels

- **Policy Version**: `v2026-11` (aligned with `TOS_VERSION = '2026-11'` in registration consent).
- **Security & Privacy Reports**: Submit suspected vulnerabilities privately via **GitHub Security Advisories** (see [SECURITY.md](../SECURITY.md)). For data export or deletion requests on a specific deployment, use **Settings -> Security** or contact your instance administrator.
