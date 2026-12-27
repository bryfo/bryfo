# Security Architecture & Vulnerability Disclosure

Bryfo is designed for hostile multi-tenant environments as well as hardened single-tenant self-hosting. Security controls span network egress (`netguard`), HTTP transport and browser sandboxing, multi-key cryptography, Step-Up authentication, fail-closed billing callbacks, AI PII isolation, and GDPR erasure.

---

## 1. Threat Model & Defense-in-Depth Controls

| Threat Vector | Primary Mitigation | Implementation Reference |
| :--- | :--- | :--- |
| SSRF & DNS Rebinding (IMAP/SMTP, OIDC, AI/BYOK, Webhooks, Image Proxy) | Pre-dial DNS resolution, private/metadata CIDR blocklist, literal-IP socket dialing, redirect re-validation (max 3 hops), forced public-only BYOK dialer | `backend/internal/netguard/netguard.go`, `backend/internal/mail/ssrf.go` |
| Untrusted Email / PDF / SVG / HTML XSS | `GlobalSecurityCSP`, `SandboxMediaCSP`, `X-Content-Type-Options: nosniff`, `Content-Disposition: attachment` for non-safe-bitmaps, frontend PDF.js `<canvas>` worker | `backend/internal/api/security_middleware.go`, `web/src/components/AttachmentPreviewModal.tsx` |
| CSRF & Spoofed Proxy Headers | `Sec-Fetch-Site` + `Origin`/`Referer` enforcement, right-to-left `X-Forwarded-For` parsing, proxy-gated `X-Forwarded-Proto` validation | `backend/internal/api/security_middleware.go` |
| Credential & Secret Exposure at Rest | AES-256-GCM Multi-Key `KeyRing` envelope encryption (`CREDENTIALS_ENCRYPTION_KEYS`), `bryfo rotate-keys` across 5 DB tables + Valkey `privacy:sess:*` & `totp:pending:*`, Argon2id (`t=3, m=64MiB, p=2`) | `backend/internal/crypto/`, `backend/cmd/bryfo/main.go` |
| Account Takeover & Privilege Escalation | Dual rate limiting (IP + SHA-256 email + bounded in-memory fallback), TOTP with Valkey pending/replay guard + Step-Up protected recovery codes, OIDC TOTP challenge & login-gated linking, session-bound Step-Up `X-Bryfo-Step-Up` | `backend/internal/auth/`, `backend/internal/api/router_security.go` |
| Forged Payment / Replay Webhooks | Fail-closed signature verification (Stripe, Alipay RSA2, WeChat Pay V3 cert map, EPay), `FOR UPDATE` locks, exact amount check, `idempotency_key` ledger | `backend/internal/billing/payments.go`, `stripe.go` |
| AI PII Leakage & MCP Prompt Injection | Bidirectional PII masking (7 RE2+checksum validators + `UserPrivacyOverlay`), Valkey encrypted session maps, `<untrusted_email_content>` wrapping, `confirm_write` approval, per-token MCP privacy filter | `backend/internal/privacy/`, `backend/internal/mcp/server.go`, `backend/internal/tools/service.go` |

---

## 2. SSRF & Anti-DNS-Rebinding (`netguard`)

All outbound network connections initiated by user-supplied hosts or URLs (IMAP/SMTP servers, remote image proxy, OIDC/XOAUTH2 endpoints, AI/Embedding probes, BIMI lookups, Web Push) pass through `netguard`:

- **Blocked CIDR Ranges**: Loopback (`127.0.0.0/8`, `::1/128`), RFC 1918 private networks (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), Carrier-Grade NAT (`100.64.0.0/10`), link-local / cloud metadata (`169.254.0.0/16` including `169.254.169.254`, `fe80::/10`, `fd00:ec2::254`), RFC 5737 / RFC 3849 documentation ranges, IPv6 Unique Local Addresses (`fc00::/7`), and multicast ranges.
- **Anti-DNS-Rebinding (`NewSafeDialContext`)**: Hostnames are resolved once prior to connecting; every resolved IP is verified against the CIDR policy, and the TCP socket dials the validated literal IP address directly so a short-TTL malicious DNS record cannot rebind to an internal IP between validation and `connect()`.
- **Redirect Re-Validation**: HTTP clients (such as `/api/v1/proxy/image`) allow at most 3 redirects and re-run full CIDR/IP checks on every redirect target.
- **Self-Hosted vs Cloud Private Policy**:
  - `MAIL_ALLOW_PRIVATE_SERVERS` and `AI_ALLOW_PRIVATE_ENDPOINTS` default to `true` in `self_hosted` mode (to support LAN mail relays or local Ollama/vLLM nodes) and `false` in `cloud` mode.
  - **Strict BYOK Exception**: User-configured BYOK AI providers (`PUT /api/v1/ai/my-config`, `/probe`, `/ai/conversations/...`) **always** set `ForcePublicOnly: true` (`strictPublicOnlyDialer`), unconditionally blocking private/loopback/metadata IPs even when `AI_ALLOW_PRIVATE_ENDPOINTS=true` in self-hosted mode.

---

## 3. HTTP Hardening, CSRF, Trusted Proxies & Media Sandboxing

### Trusted Proxy Boundary (`TrustedRealIPMiddleware`)

- Client IP extraction (`X-Real-IP`, right-to-left `X-Forwarded-For` traversal skipping trusted hops) and `X-Forwarded-Proto: https` evaluation are **ignored** unless the immediate TCP peer matches `TRUSTED_PROXIES`.
- Unconfigured or untrusted peers cannot spoof `X-Forwarded-For` to bypass login/API rate limits or forge `X-Forwarded-Proto` during origin checks.

### CSRF Protection (`CSRFMiddleware`)

- Mutating requests (`POST`, `PUT`, `PATCH`, `DELETE`) reject `Sec-Fetch-Site: cross-site` immediately and verify `Origin` or `Referer` against `APP_PUBLIC_URL` (or the validated request origin).
- Session cookies use `bryfo_session` with `HttpOnly`, `SameSite=Lax`, 7-day TTL, and `Secure` controlled by `COOKIE_SECURE`.
- Explicitly exempted paths — which perform independent authentication — are `/healthz`, `/readyz`, `/mcp`, `/mcp/*`, `/api/v1/payments/callback/*`, and `/api/v1/webhooks/stripe`.

### Attachment, Receipt & Image Sandboxing

- **Headers**: Global API/SPA responses apply `GlobalSecurityCSP` and `X-Frame-Options: DENY` (plus `X-Robots-Tag: noindex, nofollow` on SPA HTML responses). Untrusted downloads, BIMI icons (`/api/v1/bimi/{domain}`), and HTML billing receipts (`/api/v1/billing/orders/{order_no}/receipt`) enforce `SandboxMediaCSP` (`sandbox; default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'`) and `X-Content-Type-Options: nosniff`.
- **Safe Attachment Streaming & S3 Presign Boundary**: Only validated safe raster bitmaps may render inline; `application/pdf`, `image/svg+xml`, `text/html`, and active/unknown MIME types force `Content-Disposition: attachment` with RFC 5987 filename encoding (`GET /api/v1/attachments/{id}?preview=1`). Even when `S3_PRESIGN_DOWNLOAD=true`, `302` presigned redirects are issued **strictly** for explicit external downloads (`?download=1` and non-`preview=1`); all CID inline images, `?preview=1` previews, and frontend `fetch` calls stream same-origin with `SandboxMediaCSP` so `img-src 'self'` and CORS are never violated.
- **PDF.js Canvas Isolation**: Rather than embedding raw PDFs in `<iframe src=...>` or `<object>`, `web/src/components/AttachmentPreviewModal.tsx` fetches the attachment bytes and renders pages inside a Web Worker (`pdf.worker.min.mjs`) onto an isolated `<canvas>` element.
- **Request Body Caps**: `JSONBodyLimitMiddleware` caps JSON request payloads at `2 MiB` (excluding multipart uploads, where `/api/v1/account/import` is bounded at `256 MiB` / reverse-proxy `260m` and `2,000` messages).
- **Remote Image Proxy**: `/api/v1/proxy/image?url=...` (120 req/min) proxies remote tracking images through `netguard` when senders are not whitelisted via `/api/v1/privacy/trusted-senders`.

---

## 4. Cryptography, Key Rotation & Credential Storage

- **Password Hashing**: Account passwords use **Argon2id** (`t=3` iterations, `m=64 MiB` memory, `p=2` parallelism).
- **Multi-Key Envelope Encryption (`KeyRing`)**: Secrets stored in PostgreSQL use authenticated **AES-256-GCM** encryption keyed by `CREDENTIALS_ENCRYPTION_KEYS` (supporting comma-separated versioned keys for seamless decryption of historical records).
- **Automated Key Rotation**: Running `bryfo rotate-keys [--dry-run]` re-encrypts all persisted secret envelopes using the highest active key version across all 5 PostgreSQL tables **and** active Valkey `privacy:sess:*` + `totp:pending:*` envelopes (`RotateRedisPrivacySessionsWithOptions`, `RotateRedisPendingTOTPWithOptions`):
  1. `mail_accounts` (IMAP/SMTP passwords and OAuth refresh/access tokens)
  2. `system_settings` (OAuth, payment gateway, Turnstile, SMTP, Stalwart, S3, and site AI credentials; re-entering API/SMTP secrets is enforced via `API_KEY_REQUIRED_ON_ORIGIN_CHANGE` when changing endpoint origins)
  3. `users.totp_secret_enc` (2FA TOTP seeds)
  4. `privacy_alias_configs` (relay alias provider API tokens)
  5. `user_ai_configs` (user BYOK API keys)
  6. Valkey `privacy:sess:*` (bidirectional AI PII surrogate maps) & `totp:pending:*` (staged 2FA enrollment seeds)
- **Secret Discipline**: Plaintext secrets are never returned after write (`GET /api/v1/ai/my-config`, `/admin/ai/config`, `/admin/payments/config` return masked/configured flags only) and are excluded from structured logs.

---

## 5. Authentication, 2FA, OIDC & Step-Up Enforcement

- **Brute-Force Rate Limiting (with In-Memory Fallback)**:
  - `POST /api/v1/auth/login`: `15 req / 1 min` per IP and `10 req / 5 min` per SHA-256 email hash.
  - `GET /api/v1/auth/oidc/start`, `/auth/oidc/callback`, `POST /api/v1/auth/oidc/totp`: `20 req / 1 min` per IP (`CheckOIDCRateLimit`).
  - `POST /api/v1/auth/register` & `/reset-password`: `10 req / 1 hr` per IP.
  - `POST /api/v1/auth/send-code` & `/forgot-password`: `10 req / 10 min` per IP and `5 req / 10 min` per email.
  - `POST /api/v1/auth/totp/enable`, `/totp/disable`, `/totp/recovery-codes`, `PATCH /api/v1/auth/password`: `5 req / 10 min` per `(user, IP)`. All auth/credential/Step-Up limiters fall back to bounded, lazily swept in-memory buckets if Valkey is unavailable.
- **TOTP Two-Factor Authentication**:
  - Pending enrollment secrets stage in Valkey (`totp:pending:<uid>`, 10-minute TTL) until verified.
  - Used 6-digit TOTP codes are recorded in `totp:used` for 120 seconds to prevent within-window replay attacks; recovery-code consumption emits `auth.totp.recovery_used`.
  - Enrollment issues 10 single-use recovery codes; regenerating them via `POST /api/v1/auth/totp/recovery-codes` requires **Step-Up (`X-Bryfo-Step-Up`)** (`RegenerateRecoveryCodesVerified`).
- **OIDC SSO & 2FA Isolation**:
  - Login requires verified email claims (`email_verified`) from the IdP and gates new account provisioning behind `OIDC_AUTO_REGISTER` (and `!invite_and_oidc_register_paused` / `!emergency_read_only`).
  - Unlinked local password accounts cannot be silently merged by anonymous OIDC callbacks (`ErrOIDCLinkRequiresLogin` redirects to `/auth/login?error=oidc_link_requires_login` unless already authenticated as that user).
  - When a target account has `totp_enabled=true`, OIDC never mints a session directly — it issues a 5-minute single-use `oidc_totp:<token>` challenge redirecting to `/auth/login?oidc_totp=<token>`, completed via `POST /api/v1/auth/oidc/totp`.
- **WebAuthn Passkeys (`user_passkeys`)**:
  - Relying Party ID and allowed origins are derived strictly from server config (`APP_PUBLIC_URL`, optional `WEBAUTHN_RP_ID` / `WEBAUTHN_RP_ORIGINS`).
  - Passkey login/registration request `UserVerification: preferred`, while Passkey Step-Up enforces `UserVerification: required` (`VerificationRequired`), restricts `allowCredentials` to the signed-in user, and enforces strict ownership matching (`403 PASSKEY_OWNERSHIP_MISMATCH`). Deleting a passkey checks remaining authentication factors to prevent self-lockout (`409 PASSKEY_LAST_FACTOR`), and authenticator `clone_warning` regressions emit `auth.passkey.clone_warning` security audit alerts.
  - Sign-count regressions flag `clone_warning = true` for user visibility. Deleted or unknown credentials return explicit HTTP `404 PASSKEY_NOT_FOUND` so clients invoke WebAuthn Signal API cleanup (`signalUnknownCredential`).
  - Registering or deleting a passkey requires a valid `X-Bryfo-Step-Up` token.
- **Desktop Client Isolation, TLS Pinning & Local Sidecar Bootstrap**:
  - Electron (`desktop/`) isolates each Cloud, Self-Hosted, and Local workspace inside a separate `WebContentsView` session partition with navigation guards and PKCE (`S256`) `bryfo://` OAuth ticket exchange (`POST /api/v1/auth/desktop/exchange`).
  - Self-signed HTTPS certificates on Self-Hosted workspaces prompt explicit user confirmation and persist per-`host:port` SHA-256 fingerprint pins.
  - In `DEPLOYMENT_MODE=local`, the embedded SQLite sidecar stores its AES-256-GCM master key via Electron `safeStorage` (`master.key.enc`) and **fails closed** if `master.key.enc` exists while the OS keyring is locked or decryption fails (never silently overwriting the key). On fresh headless Linux environments without a keyring daemon, it falls back to a `0600`-permission `master.key` file. `POST /api/v1/auth/local/bootstrap` requires **both** a loopback peer address and a constant-time match against `BRYFO_LOCAL_BOOT_TOKEN`.
- **Android Client & Passkey Association (`mobile/android/`, `dev.bryfo.mobile`)**:
  - Embedded `mobilecore.aar` binds strictly to `127.0.0.1` inside the app sandbox and uses the same loopback `BRYFO_LOCAL_BOOT_TOKEN` bootstrap contract in offline local mode.
  - Android 14+ Passkeys verify origin ownership via Digital Asset Links at `/.well-known/assetlinks.json` (`delegate_permission/common.get_login_creds` pinned to the release signing certificate SHA-256 fingerprint; see [DEPLOYMENT.md](./DEPLOYMENT.md)).
  - Release signing keystores are injected strictly via ephemeral `0600` runner temp files in `.github/workflows/android-release.yml` and deleted in an `always()` cleanup step; `*.keystore` and `*.jks` files are excluded from Git via `.gitignore`.
- **Session-Bound Step-Up Authentication (`X-Bryfo-Step-Up`) & Emergency Kill-Switches**:
  - **Step-Up: Yes Matrix**: Required on `POST /api/v1/auth/account/delete`, `GET /api/v1/account/export`, `POST /api/v1/auth/totp/recovery-codes`, `POST /api/v1/mcp/tokens`, `PATCH /api/v1/mcp/tokens/{id}`, and all privileged `/api/v1/admin/*` mutations (`POST/DELETE /invites`, `POST/DELETE /users`, `POST /users/{id}/{verify-email,status,reset-password,disable-totp,revoke-sessions,credits}`, `PATCH /users/{id}/role`, `PUT /users/{id}/plan`, `DELETE /users/{id}/sessions/{hash}`, `DELETE /users/{id}/mcp-tokens/{token_id}`, `POST /users/{id}/mail-accounts/{acc_id}/sync`, `PUT/POST /smtp/*`, `PUT /security/alerts`, `POST/DELETE /security/blocklist`, `GET /audit-logs/export`, `PATCH /ai/config`, `POST /ai/{models/probe,jev/probe,classify,embeddings/reindex}`, `DELETE /ai/embeddings/{id}`, `PATCH /ai/limits`, `PATCH /privacy/config`, `POST /privacy/rules/import`, `POST /system/queues/**`, `POST /infra/gc`, `PUT /site-policy`, `PUT /plans`, `PUT /packages`, `PUT/DELETE /ai/pricing`, `POST /orders/{order_no}/{fulfill,refund}`, `PUT /payments/config`, `POST/DELETE /redeem-codes`).
  - Step-Up tokens are cryptographically bound to `(userID, sessionIDHash)` (10-minute TTL; 5-fail lockout per `(user, IP)`). Accounts with `totp_enabled=true` must supply a valid TOTP/recovery code; accounts without 2FA verify local password or a fresh OIDC login (`<= 5m`, otherwise returning `403 STEP_UP_REAUTH_REQUIRED`).
  - **5 Defense-in-Depth Kill-Switches (`site_policy_config`)**: `emergency_read_only`, `outbound_smtp_paused`, `mcp_disabled`, `ai_disabled`, and `invite_and_oidc_register_paused` enforce blocks across both HTTP/MCP middleware (including `/accounts/oauth/{provider}/callback`) and background Asynq workers (`mail`, `ai`, `tools`), while `mcp_disabled` explicitly keeps `GET/DELETE /api/v1/mcp/tokens` and `GET /api/v1/mcp/pending` + `POST .../reject` open for emergency token revocation and action rejection, and `ai_disabled` keeps `GET /api/v1/ai/status` + `GET/PUT /api/v1/ai/my-config` readable.
- **Immutable Forensic Audit Trail (`0013`-`0014`)**: `security_audit_logs` enforces database triggers blocking `DELETE`, `TRUNCATE`, and column tampering (permitting only `actor_user_id -> NULL` upon GDPR `ON DELETE SET NULL`), and `GET /api/v1/admin/audit-logs/export` exports NDJSON with `X-Audit-Export-SHA256` and `X-Audit-Export-Count` response headers (buffered up to `8 MiB` for browser `fetch()` inspection, with HTTP Trailer fallback for larger streams).

---

## 6. Fail-Closed Payment & Webhook Integrity

When `BILLING_ENABLED=true`, payment fulfillment callbacks (`/api/v1/webhooks/stripe` and `/api/v1/payments/callback/{provider}`) operate fail-closed:

- **Signature Verification**:
  - **Stripe**: Verified using the raw request body and `Stripe-Signature` against the configured webhook signing secret.
  - **Alipay**: Verified via RSA2 asymmetric signature against the configured Alipay public key.
  - **WeChat Pay V3**: Verified using platform serial/signature headers against the configured platform certificate map; missing or unrecognized certificate serials fail closed immediately rather than skipping verification.
  - **EPay**: Verified via signed callback parameter verification using the configured merchant key.
- **Database Integrity & Refund Safety**: Callbacks acquire `SELECT ... FOR UPDATE` row locks on the target order, validate exact monetary amount and currency (`CNY` / `USD`) equality in integer minor units / `shopspring/decimal`, verify upgrade proration preconditions (`expected_from_plan_id` / `expected_period_end`), and write idempotent `credit_ledger` entries (`idempotency_key`) so duplicate webhook deliveries cannot double-credit accounts. Administrative refunds (`POST /api/v1/admin/orders/{order_no}/refund`) execute local ledger/bucket clawback and `prev_plan_snapshot` rollback while requiring explicit manual refund confirmation in the upstream payment gateway dashboard.

---

## 7. AI Privacy Overlay & MCP Guardrails

- **PII Masking & Session Isolation**:
  - Builtin validators combine RE2 patterns with validation math/context checks (`EMAIL`, `PHONE`, `ID_CARD` GB 11643-1999, `BANK_CARD` Luhn, context-gated `OTP`, `SECRET` token prefixes/JWT/DB URI/PEM, `IP`).
  - Bidirectional mapping tables live in encrypted Valkey hashes (`privacy:sess:<scope>`, 24-hour TTL, atomic `HSetNX` token allocation) and never leak real PII to upstream LLM logs.
  - `UserPrivacyOverlay` lets users add or customize redaction rules while maintaining append-only baseline safety controls.
- **MCP (`/mcp`) Controls**:
  - Bearer tokens are rate-limited to `120 req/min` (`rl:mcp:<tokenID>`) and bound to strict capability scopes (`read_only`, `draft_only`, `confirm_write`, `full`) and optional `allowed_account_ids` allowlists.
  - Email content returned to MCP agents is wrapped in `<untrusted_email_content>` markers to mitigate indirect prompt injection.
  - Mutating actions under `confirm_write` enter `mcp_pending_actions` (15-minute TTL) for explicit human approval (`POST /api/v1/mcp/pending/{id}/approve`) and emit `mcp.pending_action` over SSE.
  - Per-token `apply_privacy_filter` traverses tool responses (`walkAndMaskJSON`, preserving structural fields via `mcpPrivacySkipKeys`) so MCP clients receive redacted PII when enabled.

---

## 8. GDPR Data Portability, Right-to-Erasure & Backup Security

- **Export (`GET /api/v1/account/export`)**: Generates a portable `.zip` archive containing `mail.mbox`, `messages_metadata.json`, `contacts.json`, and `manifest.json`.
- **Erasure (`POST /api/v1/auth/account/delete`)**: Protected by Step-Up (`X-Bryfo-Step-Up`) and explicit confirmation (`DELETE` or matching account email). `DeleteUserCascade` removes all user-owned records (`ON DELETE CASCADE`) — mail accounts, messages, labels, drafts, notes, rules, embeddings, privacy configs, MCP tokens, billing/AI profiles — while preserving legal/audit integrity by nullifying user foreign keys (`ON DELETE SET NULL`) on `security_audit_logs` and `ai_usage_logs`.
- **Encrypted Backups**: `scripts/backup.sh` supports `age` encryption (`AGE_KEY_FILE`, `BACKUP_*`), `SHA256SUMS` verification (`format_version: 2`), and remote archival via `rclone`.

---

## 9. Vulnerability Disclosure Policy

Please report suspected security vulnerabilities privately rather than opening public GitHub issues or pull requests.

### How to Report

1. **GitHub Security Advisories** (preferred): Navigate to the repository's **Security -> Advisories -> Report a vulnerability** page and submit reproduction steps, affected component/version, and impact analysis.
2. **Maintainer Security Channel**: If Security Advisories are unavailable in a mirror or fork, contact the repository maintainers via their designated private channel listed in repository metadata.

### Scope & Rules of Engagement

- **In Scope**: Authentication/Step-Up bypasses, SSRF (`netguard`) bypasses, cross-tenant data leakage, XSS/CSP/attachment sandbox escapes, webhook signature bypasses, cryptographic flaws, and MCP permission/privacy bypasses.
- **Out of Scope**: Denial-of-service / volumetric flooding against third-party instances, social engineering, or findings requiring physical host root access.
- **Coordinated Disclosure**: Please allow maintainers reasonable time to investigate, reproduce, and ship a fix (typically 7 days for initial acknowledgment and up to 90 days before public disclosure, sooner once patched).
