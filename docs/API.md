# Bryfo HTTP, SSE & MCP API Reference

Base HTTP prefix for application routes: `/api/v1`  
MCP Streamable HTTP endpoint: `/mcp` (and `/mcp/*`)  
Infrastructure probes, anti-indexing & metrics: `/healthz`, `/readyz`, `/robots.txt`, `/metrics`

---

## 1. Conventions, Authentication, Headers, CSRF & Rate Limits

### Authentication, Cookies & Custom Headers

- **Web / API Session**: Cookie `bryfo_session` (`HttpOnly`, `SameSite=Lax`, 7-day sliding TTL / 30-day absolute cap, `Secure` when `COOKIE_SECURE=true`). Re-authenticating via password or OIDC automatically revokes any prior `bryfo_session` cookie on the request.
- **Step-Up Authentication (`X-Bryfo-Step-Up`)**: High-risk endpoints (user account deletion, GDPR archive export, TOTP recovery-code regeneration, MCP token creation/privacy updates, and privileged admin mutations) require an ephemeral session-bound `X-Bryfo-Step-Up: <token>` header issued by `POST /api/v1/auth/step-up` (10-minute TTL). Five consecutive failed Step-Up verifications within 15 minutes lock out Step-Up for that `(user, IP)` pair for 15 minutes.
- **Client Timezone & Build Skew Headers**:
  - `X-Bryfo-Timezone`: Optional client IANA timezone identifier (e.g., `America/New_York`, `Asia/Shanghai`) used for localized notifications and scheduling context.
  - `X-Bryfo-Web-Build` & `X-Bryfo-Web-Target-Since`: Build metadata headers allowing the SPA (`PwaUpdatePrompt`) to detect backend/frontend version skew smoothly.
- **MCP Authentication**: `Authorization: Bearer <token>` issued via `/api/v1/mcp/tokens`.
- **Prometheus Metrics**: `Authorization: Bearer <METRICS_TOKEN>` or an authenticated Admin session on `GET /metrics`.

### CSRF, Anti-Indexing & Body Size Rules

- All state-changing HTTP methods (`POST`, `PUT`, `PATCH`, `DELETE`) pass through `CSRFMiddleware`:
  - Requests with `Sec-Fetch-Site: cross-site` are rejected.
  - `Origin` or `Referer` must match `APP_PUBLIC_URL` (or the validated proxy origin).
  - Exempt paths (authenticated independently via signatures or Bearer tokens): `/healthz`, `/readyz`, `/mcp`, `/mcp/*`, `/api/v1/payments/callback/*`, `/api/v1/webhooks/stripe`.
- **Self-Hosted Anti-Indexing**: SPA HTML responses automatically include `X-Robots-Tag: noindex, nofollow`, and `GET /robots.txt` returns `User-agent: *\nDisallow: /` so exposed self-hosted deployments are not indexed by search or AI crawlers.
- **JSON Payload Limit**: `JSONBodyLimitMiddleware` caps JSON request bodies at `2 MiB` (multipart endpoints such as `/api/v1/account/import` enforce a `256 MiB` stream cap; configure reverse proxies with `260m`).

### Standard Error Response

Errors return JSON using a uniform envelope:

```json
{
  "code": "VALIDATION_ERROR",
  "error": "Human-readable localized message",
  "details": {}
}
```

> `Accept-Language` selects localized validation and domain error messages (`en` default fallback; `zh-CN` supported).

Notable Passkey, Desktop OAuth, Local Mode & Migration machine error codes: `INVALID_PASSKEY_NAME`, `PASSKEY_VERIFY_FAILED`, `PASSKEY_NOT_FOUND` (explicit HTTP `404` for WebAuthn Signal API cleanup), `NO_PASSKEYS`, `PASSKEY_OWNERSHIP_MISMATCH` (`403`), `PASSKEY_ALREADY_EXISTS`, `PASSKEY_LAST_FACTOR`, `WEBAUTHN_NOT_SUPPORTED`, `WEBAUTHN_SERIALIZE_FAILED`, `INVALID_PKCE` (`400`), `LOCAL_SINGLE_USER` (`403`), `FEATURE_UNAVAILABLE_IN_LOCAL_MODE`, `INVALID_MIGRATION_PASSPHRASE` (`400`), `INVALID_MIGRATION_ARCHIVE` (`400`), `RESTORE_FAILED`.

### Redis Rate Limits

| Scope / Endpoint | Limit |
| :--- | :--- |
| `POST /api/v1/auth/login` | `15 req / 1 min` per IP **and** `10 req / 5 min` per email SHA-256 |
| `GET /api/v1/auth/oidc/start`, `/auth/oidc/callback`, `POST /api/v1/auth/oidc/totp` | `20 req / 1 min` per IP (`CheckOIDCRateLimit`, plus `15 req / 1 min` Redis guard & 5-fail challenge cap on `/auth/oidc/totp`) |
| `POST /api/v1/auth/register`, `/reset-password` | `10 req / 1 hr` per IP |
| `POST /api/v1/auth/send-code`, `/forgot-password` | `10 req / 10 min` per IP **and** `5 req / 10 min` per email |
| `POST /api/v1/auth/totp/enable`, `/totp/disable`, `/totp/recovery-codes`, `PATCH /auth/password` | `5 req / 10 min` per `(user, IP)` (with bounded in-memory fallback if Valkey is unreachable) |
| `POST /api/v1/auth/step-up` | `10 req / 15 min` (plus 5-fail lockout per `(user, IP)`) |
| `GET /api/v1/account/export` | `3 req / 10 min` |
| `POST /api/v1/account/import` | `5 req / 10 min` |
| `GET /api/v1/proxy/image` | `120 req / 1 min` |
| `POST /api/v1/messages/send` | `20 req / 1 min` |
| `POST /api/v1/attachments` | `30 req / 1 min` |
| `POST /api/v1/billing/redeem` | `5 req / 10 min` |
| `POST /api/v1/billing/orders`, `/billing/stripe/checkout` | `10 req / 10 min` |
| `POST /api/v1/subscriptions/bulk-unsubscribe` | `10 req / 10 min` |
| `POST /api/v1/ai/my-style/learn` | `10 req / 10 min` |
| Expensive AI endpoints (`/ai/classify`, `/ai/summarize/*`, `/ai/compose`, `/ai/rules/generate`, `/ai/conversations/{id}/messages`) | `30 req / 1 min` |
| `ANY /mcp` & `/mcp/*` | `120 req / 1 min` per MCP token (`rl:mcp:<tokenID>`) |

---

## 2. Infrastructure Probes, Robots & Metrics

| Method | Path | Auth | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/healthz` | Public | Fast liveness check. Also served on `WORKER_METRICS_ADDR` when `APP_MODE=worker`. |
| `GET` | `/readyz` | Public | Readiness check validating PostgreSQL, Valkey, and non-shutdown state. |
| `GET` | `/robots.txt` | Public | Emits `User-agent: *\nDisallow: /` (`text/plain; charset=utf-8`) to prevent indexing of app servers. |
| `GET` | `/metrics` | `METRICS_TOKEN` Bearer or Admin | Prometheus text exposition metrics (`bryfo_*`). |

---

## 3. Public Auth, OIDC, Plan Catalog & Payment Callbacks (`/api/v1`)

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/auth/providers` | Returns enabled auth capabilities (including `passkeys_enabled`, `desktop_capabilities`), deployment mode (`self_hosted`, `cloud`, `local`), 5 emergency kill-switch flags, and optional `maintenance_banner` (`<= 500` chars). |
| `GET` | `/public/plans` | Public read-only subscription plan catalog (`active_subscribers` scrubbed to `0`) available when `BILLING_ENABLED=true` for external marketing pages. |
| `POST` | `/auth/login` | Authenticates with email + password (and optional TOTP / recovery code), rotating any prior session cookie and setting `bryfo_session`. |
| `POST` | `/auth/register` | Creates an account (requires invite code when invite-only, or email verification code / Turnstile in cloud mode; returns `403 LOCAL_SINGLE_USER` in `local` mode). |
| `POST` | `/auth/logout` | Revokes the active session and clears `bryfo_session`. |
| `POST` | `/auth/send-code` | Sends email registration verification code via `SYSTEM_SMTP_*`. |
| `POST` | `/auth/forgot-password` | Dispatches password reset verification code. |
| `POST` | `/auth/reset-password` | Completes password reset using verification code. |
| `GET` | `/auth/oidc/start` | Initiates OIDC SSO authorization redirect (`20/m` per IP). Pass `?client=desktop` with a PKCE `code_challenge` for Electron desktop handoff. |
| `GET` | `/auth/oidc/callback` | Handles OIDC code exchange (`CompleteOIDCWithOptions`), blocks unauthenticated takeovers of password accounts (`?error=oidc_link_requires_login`), enforces `emergency_read_only`, redirects 2FA-enabled accounts to `/auth/login?oidc_totp=<token>`, and for `?client=desktop` redirects via a CSP-safe `bryfo://` deep-link with a 60s single-use ticket. |
| `POST` | `/auth/oidc/totp` | Verifies 6-digit TOTP or recovery code against a 5-minute single-use `challenge_token`, minting `bryfo_session` and returning `{"user": user}`. |
| `POST` | `/auth/desktop/exchange` | Exchanges a 60s desktop OIDC ticket + PKCE `code_verifier` (`INVALID_PKCE` on mismatch) for an `HttpOnly` `bryfo_session` cookie inside the isolated desktop `WebContentsView`. |
| `POST` | `/auth/local/bootstrap` | **Loopback-only (`DEPLOYMENT_MODE=local`)**: verifies peer loopback IP and constant-time `BRYFO_LOCAL_BOOT_TOKEN` (`X-Bryfo-Local-Boot` header or JSON `boot_token`) to mint the local single-user `bryfo_session` cookie. |
| `POST` | `/auth/local/shutdown` | **Loopback-only (`DEPLOYMENT_MODE=local`)**: requests cross-platform graceful sidecar shutdown authenticated by `X-Bryfo-Local-Boot` (desktop client falls back to stdin EOF / `SIGTERM` for older sidecars). |
| `POST` | `/auth/passkeys/login/begin` | Starts discoverable WebAuthn Passkey assertion (`challenge_id` + `PublicKeyCredentialRequestOptions`). |
| `POST` | `/auth/passkeys/login/finish` | Verifies Passkey assertion and mints `bryfo_session`. Returns explicit `404 PASSKEY_NOT_FOUND` on unknown/deleted credentials so clients can invoke WebAuthn Signal API cleanup (`signalUnknownCredential`). |
| `GET` | `/accounts/oauth/{provider}/callback` | Completes XOAUTH2 authorization for mail accounts (`google` / `microsoft`; blocked with `503 EMERGENCY_READ_ONLY` during emergency read-only mode). |
| `ANY` | `/payments/callback/{provider}` | Fail-closed payment gateway webhook (`alipay`, `wxpay`, `epay`). CSRF-exempt. |
| `POST` | `/webhooks/stripe` | Fail-closed Stripe signed webhook handler. CSRF-exempt. |

---

## 4. Account Security, Step-Up, Personal Privacy & GDPR (`/api/v1`, Authenticated)

| Method | Path | Step-Up | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/auth/me` | No | Returns current user profile (`display_name`, `has_password`, `has_oidc`, `has_passkeys`, `totp_enabled`, `role`, preferences). |
| `PATCH` | `/auth/profile` | No | Updates user's `display_name` (`<= 64` runes, trimmed, control characters rejected via `INVALID_DISPLAY_NAME`), audits `auth.profile.update`, and invalidates cached session state. |
| `PATCH` | `/auth/password` | No | Updates password after verifying current password (`5/10m` rate limit) and revokes other sessions & MCP tokens. |
| `GET` | `/auth/passkeys` | No | Lists registered WebAuthn passkeys (`rp_id`, `passkey_user_id`, `passkeys[]` including `clone_warning`). |
| `POST` | `/auth/passkeys/register/begin` | **Yes** | Starts WebAuthn passkey registration challenge. |
| `POST` | `/auth/passkeys/register/finish` | **Yes** | Verifies attestation, validates nickname (`INVALID_PASSKEY_NAME`), and stores credential in `user_passkeys`. |
| `PATCH` | `/auth/passkeys/{id}` | No | Renames a passkey (`1–64` chars, no control characters). |
| `DELETE` | `/auth/passkeys/{id}` | **Yes** | Deletes a passkey and returns the refreshed `passkeys` list for Signal API sync. |
| `POST` | `/auth/passkeys/step-up/begin` | No | Starts user-bound Passkey Step-Up assertion (`allowCredentials` restricted to caller's passkeys; `400 NO_PASSKEYS` if none). |
| `POST` | `/auth/passkeys/step-up/finish` | No | Verifies ownership (`403 PASSKEY_OWNERSHIP_MISMATCH` on cross-account credential) and mints a 10-minute session-bound `X-Bryfo-Step-Up` token. |
| `POST` | `/auth/totp/setup` | No | Stages pending TOTP secret in Valkey (`totp:pending:<uid>`, 10m TTL) and returns provisioning URI. |
| `POST` | `/auth/totp/enable` | No | Verifies TOTP code (`totp:used` replay guard), enables 2FA, audits `auth.totp.enable`, and returns 10 recovery codes. |
| `POST` | `/auth/totp/disable` | No | Verifies current TOTP / recovery code and disables 2FA (`auth.totp.recovery_used` audited when using recovery code). |
| `POST` | `/auth/totp/recovery-codes` | **Yes** | Regenerates 10 single-use TOTP recovery codes (`RegenerateRecoveryCodesVerified`; accepts optional `{password, totp_code}`). |
| `POST` | `/auth/step-up` | No | Verifies password, TOTP/recovery code, or fresh OIDC session (`<= 5m`, else `403 STEP_UP_REAUTH_REQUIRED`) and mints a 10-minute session-bound `X-Bryfo-Step-Up` token. |
| `GET` | `/security/sessions` | No | Lists active sessions within the 7-day sliding window (`is_current`, IP, UA, login method). |
| `DELETE` | `/security/sessions/{hash}` | No | Revokes an individual session by `session_id_hash` and terminates its SSE stream. |
| `POST` | `/auth/account/delete` | **Yes** | GDPR right-to-erasure cascade (`DeleteUserCascade`; requires `"DELETE"` or matching email confirmation). |
| `GET` | `/account/export` | **Yes** | Streams GDPR / migration `.zip` archive (`?scope=full\|config_only`; never accepts passphrases in query strings). |
| `POST` | `/account/export` | **Yes** | Streams migration `.zip` archive accepting JSON `{scope: "full"\|"config_only", include_credentials: bool, passphrase: string}` (`>= 12` chars when encrypting `credentials_vault.json` via Argon2id + AES-256-GCM). |
| `POST` | `/account/import` | No | Multipart `.eml` / `.mbox` / `.zip` mail import (capped at `256 MiB` / reverse-proxy `260m` and `2,000` messages). |
| `POST` | `/account/restore` | No | Multipart Bryfo migration bundle restore (`.zip` / `.json`; flags `restore_config`, `restore_mail`, `skip_credentials`, `passphrase`). Capped at `256 MiB / 2,000` messages in server mode and `2 GiB / 50,000` messages in `local` mode. |
| `GET` | `/privacy/my-config` | No | Retrieves user's `UserPrivacyOverlay` settings (append-only custom rules + masking preferences). |
| `PUT` | `/privacy/my-config` | No | Updates user's privacy overlay configuration. |
| `POST` | `/privacy/test` | No | Tests PII detection and masking/obfuscation output against sample text using current overlay rules. |

---

## 5. Real-Time Events SSE (`/api/v1/events`)

- **Endpoint**: `GET /api/v1/events` (Authenticated)
- **Resumption**: Supply `Last-Event-ID` header to replay missed events from Valkey backlog (`sse:backlog:<uid>`, capped at 50 events / 5-minute TTL).
- **Keepalive**: Server emits `: ping` comment lines every 25 seconds.

### Event Types

| Event | Trigger / Payload Purpose |
| :--- | :--- |
| `connected` | Initial stream handshake confirmation. |
| `mail.new` | Newly synced or received email arrival notification. |
| `mail.otp` | Live arrival of an unread inbox email with a recognized verification code, sent within the last 15 minutes. |
| `thread.updated` | Read/star/archive/folder/label/delete state updates on a thread. |
| `account.sync_status` | Mail account sync/backfill state and error transitions. |
| `ai.classified` | AI classification result for a message/thread. |
| `ai.classify_progress` | Batch AI classification progress update. |
| `ai.reindex_progress` | Vector embedding reindex progress notification. |
| `ai.digest_ready` | Twice-daily or manual AI inbox brief generation completed (`digest_id`, `period_label`). |
| `mcp.pending_action` | New write action awaiting human approval (`confirm_write` scope). |
| `billing.updated` | Credit ledger/plan/order state changed (webhook fulfillment, downgrade, redeem). |
| `billing.expiry_notice` | Expiring credit bucket or subscription grace warning. |

`mail.otp` carries `{"id":"","type":"mail.otp","payload":{"thread_id":"<uuid>","otp_code":"482910"},"ts":<unix_ms>}`. It is delivered to connected clients and excluded from reconnect replay and historical sync.

---

## 6. Mail Accounts, XOAUTH2, Folders & Contacts (`/api/v1`, Authenticated)

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/accounts/presets` | Lists built-in ISP IMAP/SMTP presets (ports, TLS modes, provider hints). |
| `GET` | `/accounts/oauth/providers` | Lists configured XOAUTH2 providers (`google`, `microsoft`). |
| `GET` | `/accounts/oauth/{provider}/start` | Starts XOAUTH2 account linking flow. |
| `GET` | `/accounts` | Lists user's connected mail accounts. |
| `POST` | `/accounts` | Connects a new IMAP/SMTP account (validated via `netguard`; encrypted at rest). |
| `PATCH` | `/accounts/{id}` | Updates account credentials, sync settings, or server config. |
| `DELETE` | `/accounts/{id}` | Removes a connected mail account and triggers blob tombstone decrements. |
| `PATCH` | `/accounts/{id}/profile` | Updates sender display name and signature profile. |
| `POST` | `/accounts/{id}/sync` | Triggers immediate incremental mailbox sync. |
| `POST` | `/accounts/{id}/backfill` | Enqueues historical mailbox backfill sync. |
| `GET` | `/folders` | Lists system and custom IMAP folders across accounts. |
| `POST` | `/folders` | Creates a custom folder. |
| `PATCH` | `/folders/{id}` | Renames or updates a custom folder. |
| `DELETE` | `/folders/{id}` | Deletes a custom folder. |
| `GET` | `/unread` | Returns unread counts per folder/account. |
| `GET` | `/contacts` | Lists/searches address book contacts (including auto-collected correspondents). |
| `POST` | `/contacts` | Creates or updates a contact. |
| `DELETE` | `/contacts/{id}` | Deletes a contact. |

---

## 7. Threads, Messages, Attachments, Labels, Templates, Rules & Privacy Shield

### Threads, Notes & Labels

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/threads` | Lists paginated threads with folder (`inbox`, `awaiting`, `screener`, `snoozed`, `starred`, `sent`, `drafts`, `archive`, `spam`, `trash`, `all`), account, label, search, and unread/starred filters. |
| `GET` | `/threads/{id}` | Returns full thread with messages, attachment metadata, labels, and notes. |
| `DELETE` | `/threads/{id}` | Permanently deletes a thread. |
| `PATCH` | `/threads/batch` | Batch read/unread, star/unstar, archive, trash, or folder update across thread IDs. |
| `POST` | `/threads/move-folder` | Moves threads to a target custom or system folder. |
| `POST` | `/threads/{id}/snooze` | Snoozes a thread until a scheduled timestamp. |
| `POST` | `/threads/{id}/followup` | Sets or clears (`followup_at: null`) a no-reply follow-up reminder on a thread. |
| `POST` | `/threads/{id}/unsubscribe` | Executes RFC 8058 / `List-Unsubscribe` action safely through `netguard`. |
| `POST` | `/threads/{id}/labels/{label_id}` | Attaches a label to a thread. |
| `DELETE` | `/threads/{id}/labels/{label_id}` | Removes a label from a thread. |
| `GET` | `/threads/{id}/notes` | Lists internal private notes on a thread. |
| `POST` | `/threads/{id}/notes` | Adds an internal private note to a thread. |
| `PATCH` | `/notes/{id}` | Edits a thread note. |
| `DELETE` | `/notes/{id}` | Deletes a thread note. |

Thread summaries from `GET /threads` and `GET /threads/{id}`, and hits from `GET /ai/search`, may include an `otp_code` string. The code comes from the latest inbound message in the thread. Spam, trash, threads classified as `promotions` or `newsletters`, and messages with explicit authentication failures without a passing DKIM signature are excluded. When a search hit includes an `otp_code`, an omitted `unread_count` means zero unread messages. After a successful copy, the web client uses `PATCH /threads/batch` with `action: "mark_read"` for an unread thread. New-mail Web Push can prefix the preview body with the code. `hide_preview` suppresses that body.

### Messages, Drafts, Send/Undo/Schedule, Raw, RSVP & Attachments

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/drafts` | Lists saved drafts. |
| `POST` | `/drafts` | Creates a draft. |
| `PATCH` | `/drafts/{id}` | Updates a draft. |
| `DELETE` | `/drafts/{id}` | Deletes a draft. |
| `GET` | `/messages/scheduled` | Lists pending scheduled outgoing messages. |
| `POST` | `/messages/send` | Sends email immediately, with `undo_seconds` (`<= 60s`), or at `scheduled_at` (optional `followup_at` schedules no-reply follow-up; rate limit `20/m`). |
| `POST` | `/messages/{id}/cancel-schedule` | Cancels a future scheduled message before delivery. |
| `POST` | `/send/cancel/{token}` | Aborts an in-flight undoable send (`undo_send:<token>`) before window expiration. |
| `GET` | `/messages/{id}/raw` | Downloads raw RFC 5322 `.eml` source. |
| `POST` | `/messages/{id}/rsvp` | Sends an iCalendar `METHOD:REPLY` RSVP (`ACCEPTED`, `TENTATIVE`, `DECLINED`). |
| `POST` | `/attachments` | Uploads an outgoing attachment into content-addressed storage (`30/m`). |
| `GET` | `/attachments/{id}` | Streams attachment same-origin with `SandboxMediaCSP` (`?preview=1` enables inline headers for safe bitmaps; PDF/SVG/HTML always force `Content-Disposition: attachment`). `S3_PRESIGN_DOWNLOAD` `302` redirect is restricted strictly to explicit `?download=1` (non-preview) requests so CID inline images, previews, and `fetch` never break CSP or CORS. |

### Labels, Templates, Rules, Trusted Senders, Image Proxy & Relay Aliases

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/labels` | Lists user labels. |
| `POST` | `/labels` | Creates a label. |
| `DELETE` | `/labels/{id}` | Deletes a label. |
| `GET` | `/templates` | Lists reusable email reply/compose templates. |
| `POST` | `/templates` | Creates a template. |
| `PATCH` | `/templates/{id}` | Updates a template. |
| `DELETE` | `/templates/{id}` | Deletes a template. |
| `GET` | `/rules` | Lists automated mail filter/action rules. |
| `POST` | `/rules` | Creates a mail rule. |
| `PATCH` | `/rules/{id}` | Updates a mail rule. |
| `DELETE` | `/rules/{id}` | Deletes a mail rule. |
| `GET` | `/privacy/trusted-senders` | Lists senders permitted to autoload remote images. |
| `POST` | `/privacy/trusted-senders` | Adds a sender/domain to trusted remote-image list. |
| `DELETE` | `/privacy/trusted-senders` | Bulk removes or deletes by query/body. |
| `DELETE` | `/privacy/trusted-senders/{id}` | Removes a trusted sender entry by ID. |
| `GET` | `/proxy/image?url=...` | SSRF-protected remote image proxy (`netguard`, `120/m`). |
| `GET` | `/aliases/provider` | Reads user's privacy alias provider integration settings (secret masked). |
| `PUT` | `/aliases/provider` | Saves encrypted alias provider credentials (`privacy_alias_configs`). |
| `GET` | `/aliases` | Lists generated privacy aliases. |
| `POST` | `/aliases` | Generates a new alias via the configured provider. |
| `PATCH` | `/aliases/{id}` | Enables/disables or updates an alias note. |
| `GET` | `/subscriptions` | Aggregates newsletter/mailing-list senders (`list_unsubscribe_url != ''`) with message counts, read rates, one-click capability, and unsubscribed status. |
| `POST` | `/subscriptions/bulk-unsubscribe` | Executes bounded (`<= 20` senders, `3` concurrent, `5s` timeout) RFC 8058 One-Click unsubscribes via `netguard` (`10/10m`) and optionally archives existing Inbox threads. |
| `GET` | `/screener` | Returns `screener_enabled` state, pending first-time stranger senders, and saved `allow`/`block` sender/domain rules. |
| `PUT` | `/screener/settings` | Enables or disables the first-time sender `Screener` gatekeeper (`users.screener_enabled`). |
| `POST` | `/screener/decide` | Records `allow` or `block` for an exact email or `@domain` (`screener_senders`) and transitions matching pending threads. |
| `DELETE` | `/screener/senders/{id}` | Deletes a saved Screener allow/block rule. |
| `GET` | `/feed` | Returns chronological newsletter magazine stream (`ai_category = 'newsletters'` or `list_unsubscribe_url != ''`, excluding Trash/Spam/Drafts/Sent) with rewritten CID inline image URLs, attachment metadata, and `scope` / `unread_only` / `limit` (`<= 50`) / `offset` pagination. |

---

## 8. Web Push & BIMI (`/api/v1`)

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/push/vapid-key` | Returns server VAPID public key for Service Worker registration. |
| `POST` | `/push/subscribe` | Registers browser Web Push subscription endpoint & keys. |
| `DELETE` | `/push/subscribe` | Unregisters Web Push subscription. |
| `GET` | `/push/preferences` | Reads notification preferences (enabled, quiet hours, VIP/primary filters, locale, timezone). |
| `PUT` | `/push/preferences` | Updates Web Push preferences. |
| `GET` | `/bimi/{domain}` | Fetches BIMI brand logo SVG/asset safely via `netguard` with `SandboxMediaCSP`. |

---

## 9. AI, Hybrid Search, BYOK & MCP Management (`/api/v1`)

| Method | Path | Step-Up | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/ai/status` | No | Returns active AI track (`site` vs `byok`), model availability, `ai_disabled` flag, and classification stats (accessible even when `ai_disabled=true`). |
| `GET` | `/ai/my-config` | No | Reads user's BYOK, personal writing style, auto pre-drafting (`auto_predraft_enabled`), and twice-daily brief (`digest_enabled`) configuration (accessible even when `ai_disabled=true`). |
| `PUT` | `/ai/my-config` | No | Saves encrypted BYOK provider base URL, model, API key, writing style toggle/profile, and proactive AI toggles (`user_ai_configs`; accessible even when `ai_disabled=true`). |
| `POST` | `/ai/my-config/probe` | No | Probes user's BYOK endpoint via `strictPublicOnlyDialer` (`ForcePublicOnly: true`). |
| `POST` | `/ai/my-style/learn` | No | Samples recent `Sent` prose (quote/signature stripped + mandatory PII redaction) to learn and save a personal writing style profile (`10/10m`; `400 INSUFFICIENT_SENT_SAMPLES` if `< 3` samples). |
| `POST` | `/ai/rules/generate` | No | Compiles a plain-English prompt (with bidirectional PII mask/unmask and user label context) into a validated `MailRuleInput` preview (`30/m`). |
| `GET` | `/ai/digests` | No | Lists recent twice-daily (`morning` / `evening`) and on-demand (`manual`) AI inbox briefs (`ai_digests`) alongside `digest_enabled`. |
| `POST` | `/ai/digests/generate` | No | Synthesizes an on-demand PII-redacted AI inbox brief with actionable vs. low-priority thread highlights (`10/10m` & `30/m`). |
| `POST` | `/ai/digests/{id}/archive-low-priority` | No | Batch-archives Inbox threads marked `action_needed = false` in a brief (`ai_digests.highlights_json`) and propagates archive state to upstream IMAP. |
| `POST` | `/ai/classify` | No | Triggers AI classification on user's unclassified threads (`30/m`). |
| `GET` | `/ai/search` | No | Hybrid search combining `pg_trgm` lexical matching + `pgvector` HNSW cosine similarity merged via RRF (`k=60`, `1.2` semantic weight) across message bodies and bounded (`<= 2 MiB`) local attachments. |
| `GET` | `/ai/conversations` | No | Lists AI assistant conversations. |
| `POST` | `/ai/conversations` | No | Creates a new AI conversation. |
| `GET` | `/ai/conversations/{id}` | No | Retrieves conversation message history. |
| `DELETE` | `/ai/conversations/{id}` | No | Deletes an AI conversation and purges its encrypted Valkey `privacy:sess:conv:*` session map. |
| `POST` | `/ai/conversations/{id}/messages` | No | Streams AI response with bidirectional PII mask/unmask & 6-round Magpie tool loop (`30/m`). Emits SSE events: `delta`, `tool_call`, `tool_result`, `done`, `error`. |
| `POST` | `/ai/summarize/{thread_id}` | No | Generates a PII-protected AI summary for a thread (`30/m`). |
| `POST` | `/ai/compose` | No | Generates AI draft/reply suggestions (`30/m`). |
| `GET` | `/mcp/tokens` | No | Lists issued MCP Bearer tokens (remains accessible during `mcp_disabled=true` for emergency inspection). |
| `POST` | `/mcp/tokens` | **Yes** | Issues a new `bry_`-prefixed MCP Bearer token (plaintext returned once upon creation; legacy `inl_` tokens remain valid). |
| `PATCH` | `/mcp/tokens/{id}` | **Yes** | Updates per-token `apply_privacy_filter`. |
| `DELETE` | `/mcp/tokens/{id}` | No | Revokes an MCP token (remains accessible during `mcp_disabled=true` for emergency containment). |
| `GET` | `/mcp/pending` | No | Lists pending MCP `confirm_write` actions awaiting approval (remains accessible during `mcp_disabled=true`). |
| `POST` | `/mcp/pending/{id}/approve` | No | Approves and executes a staged MCP write action (re-verifies `mcp_disabled` & plan MCP entitlement; audits `mcp.pending.approve`). |
| `POST` | `/mcp/pending/{id}/reject` | No | Rejects and discards a staged MCP write action (audits `mcp.pending.reject`; remains accessible during `mcp_disabled=true`). |

---

## 10. MCP Streamable HTTP Endpoint (`/mcp`, `/mcp/*`)

- **Server Identity**: `bryfo-mail` (`v0.2.0`)
- **Authorization**: `Authorization: Bearer <mcp_token>` (`120 req/min` per token; structured JSON `{"code": "...", "error": "..."}` on auth/quota/rate-limit rejections)
- **Capability Scopes**:
  - `read_only`: Read & search tools only
  - `draft_only`: Read tools + `create_draft`
  - `confirm_write`: Read tools + drafts + staged writes (`mcp_pending_actions`, 15m TTL)
  - `full`: Direct execution across all permitted tools
- **Guardrails**: Optional `allowed_account_ids` scoping, `<untrusted_email_content>` boundaries around external email content (`<untrusted_email_data>` on built-in sidebar AI), and per-token `apply_privacy_filter` (`walkAndMaskJSON`).

### Registered MCP Tools (12)

| Tool Name | Action | Minimum Scope |
| :--- | :--- | :--- |
| `list_accounts` | Enumerate connected accounts within `allowed_account_ids` | `read_only` |
| `list_threads` | List recent threads filtered by folder, AI category, unread flag, or query | `read_only` |
| `search_emails` | Query threads/messages with hybrid filters | `read_only` |
| `get_thread` | Retrieve full thread messages wrapped in `<untrusted_email_content>` | `read_only` |
| `create_draft` | Save a compose/reply draft | `draft_only` |
| `apply_label` | Attach/remove labels on a thread | `confirm_write` / `full` |
| `archive_thread` | Archive thread out of Inbox | `confirm_write` / `full` |
| `mark_read` | Mark thread read or unread | `confirm_write` / `full` |
| `snooze_thread` | Snooze thread until target time | `confirm_write` / `full` |
| `trash_thread` | Move thread to Trash | `confirm_write` / `full` |
| `send_email` | Dispatch email via SMTP/IMAP Sent | `confirm_write` / `full` |
| `delete_thread` | Permanently delete thread | `confirm_write` / `full` |

---

## 11. Billing & Subscriptions (`/api/v1/billing`, when `BILLING_ENABLED=true`)

Plans and credit packages support dual-currency pricing: domestic **CNY** minor units (`monthly_price_cents`, `yearly_price_cents`, `price_cents`) for Alipay / WeChat Pay V3 / EPay, and international **USD** cents (`monthly_usd_cents`, `yearly_usd_cents`, `usd_price_cents`) for Stripe Checkout.

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/billing/summary` | Current plan, grace period status, expiring `credit_buckets`, `paid_credits`, enabled domestic providers, and `stripe_enabled`. |
| `GET` | `/billing/plans` | Available subscription plans with CNY + USD pricing and quotas. |
| `GET` | `/billing/packages` | One-time credit top-up packages with CNY + USD pricing. |
| `GET` | `/billing/ledger` | Paginated append-only `credit_ledger` history (`limit`, `offset`). |
| `GET` | `/billing/orders` | User's payment order history. |
| `POST` | `/billing/orders` | Creates a CNY checkout order for Alipay / WeChat Pay / EPay (`10/10m`; locks proration state via `expected_from_plan_id` / `expected_period_end`, returning `409 PRORATION_STATE_CHANGED` on concurrent state drift). |
| `GET` | `/billing/orders/{order_no}` | Polls order status and payment details. |
| `GET` | `/billing/orders/{order_no}/receipt` | Renders printable HTML receipt protected by `SandboxMediaCSP`. |
| `POST` | `/billing/plan/preview` | Calculates exact `shopspring/decimal` proration in `CNY` or `USD` (accepts `{target_plan_id, billing_cycle, currency?, provider?}`, defaulting `provider=="stripe"` to `"USD"`). |
| `POST` | `/billing/plan/downgrade` | Schedules end-of-cycle plan downgrade. |
| `DELETE` | `/billing/plan/downgrade` | Cancels a pending scheduled downgrade. |
| `POST` | `/billing/stripe/checkout` | Creates a USD Stripe Checkout session (`10/10m`). |
| `POST` | `/billing/stripe/portal` | Creates a Stripe Customer Portal redirect URL. |
| `POST` | `/billing/redeem` | Redeems a promotional/credit code idempotently (`5/10m`). |

---

## 12. Admin Endpoints (`/api/v1/admin`, `RequireAdmin`)

All routes below require an authenticated Admin user (`role=admin`). Routes marked **Step-Up: Yes** additionally require a valid session-bound `X-Bryfo-Step-Up` header.

### Users, Invites, Blue-Team Security & Audit

| Method | Path | Step-Up | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/invites` | No | Lists registration invite codes. |
| `POST` | `/invites` | **Yes** | Generates new registration invite code(s). |
| `DELETE` | `/invites/{id}` | **Yes** | Revokes an invite code. |
| `GET` | `/users` | No | Lists paginated users (each item includes `has_password`, `email_verified_at`, status, role, plan, credits, storage, and account count). |
| `POST` | `/users` | **Yes** | Creates a user (`email`, `display_name`, `password`, `role`, `email_verified`), initializes billing wallet, and audits `admin.user.create`. |
| `DELETE` | `/users/{id}` | **Yes** | Permanently deletes a user (forbids self-delete and deleting the last active admin; freezes mail/IDLE, disconnects SSE, runs `DeleteUserCascade`, and audits `admin.user.delete`). |
| `POST` | `/users/{id}/verify-email` | **Yes** | Marks or unmarks user email verification (`{verified: bool}`, audits `admin.user.verify_email`). |
| `POST` | `/users/{id}/status` | **Yes** | Enables or disables a user account (disabling freezes mail/IDLE, revokes sessions/MCP tokens, rejects pending MCP actions, and kicks SSE). |
| `PATCH` | `/users/{id}/role` | **Yes** | Promotes or demotes user role (`admin` / `member`; forbids self-demotion). |
| `POST` | `/users/{id}/reset-password` | **Yes** | Resets user password and revokes all active sessions & MCP tokens. |
| `POST` | `/users/{id}/disable-totp` | **Yes** | Emergency 2FA reset (clears TOTP secret + recovery codes and revokes sessions). |
| `POST` | `/users/{id}/revoke-sessions` | **Yes** | Invalidates all active sessions for a user. |
| `GET` | `/users/{id}/sessions` | No | Lists a target user's active device sessions. |
| `DELETE` | `/users/{id}/sessions/{hash}` | **Yes** | Revokes a single user session by `session_id_hash`, kicks its SSE stream, and audits `admin.user.sessions_revoke`. |
| `GET` | `/users/{id}/mcp-tokens` | No | Lists a target user's MCP tokens for forensic inspection. |
| `DELETE` | `/users/{id}/mcp-tokens/{token_id}` | **Yes** | Revokes a target user's MCP token and rejects pending actions. |
| `GET` | `/users/{id}/mail-accounts` | No | Lists a target user's connected mail accounts (`sync_status`, `last_error`, hosts; secrets excluded). |
| `POST` | `/users/{id}/mail-accounts/{acc_id}/sync` | **Yes** | Verifies account ownership under `{id}`, enqueues incremental sync, and audits `admin.user.mail_sync`. |
| `GET` | `/smtp/config` | No | Reads system transactional SMTP settings (password masked). |
| `PUT` | `/smtp/config` | **Yes** | Saves encrypted system transactional SMTP settings. |
| `POST` | `/smtp/test` | **Yes** | Sends a test transactional email via configured system SMTP. |
| `GET` | `/security/oidc` | No | Reads hot-reloaded OIDC SSO configuration (`secret_set`, `source`, `callback_url`; secret masked). |
| `PUT` | `/security/oidc` | **Yes** | Saves encrypted OIDC SSO settings (`400 API_KEY_REQUIRED_ON_ORIGIN_CHANGE` when `issuer_url` origin changes without secret). |
| `POST` | `/security/oidc/test` | **Yes** | Probes OIDC `.well-known/openid-configuration` discovery via `netguard`. |
| `GET` | `/security/oauth` | No | Reads Google & Microsoft Mail XOAUTH2 client IDs, `*_secret_set`, and callback URLs. |
| `PUT` | `/security/oauth` | **Yes** | Saves encrypted Google & Microsoft Mail XOAUTH2 credentials. |
| `GET` | `/security/turnstile` | No | Reads Cloudflare Turnstile `site_key`, `secret_set`, and `source`. |
| `PUT` | `/security/turnstile` | **Yes** | Saves encrypted Cloudflare Turnstile keys. |
| `GET` | `/security/alerts` | No | Reads security alert settings (`webhook_url_masked`, `webhook_configured`; raw URL never echoed). |
| `PUT` | `/security/alerts` | **Yes** | Saves encrypted `security_alert_webhook_url` (`clear_webhook_url` supported) and alert emails. |
| `GET` | `/security/blocklist` | No | Lists active IP/CIDR and email-domain blocklist entries. |
| `POST` | `/security/blocklist` | **Yes** | Adds an IP/CIDR or email-domain blocklist rule (immediately disconnects matching SSE streams). |
| `DELETE` | `/security/blocklist/{id}` | **Yes** | Removes a blocklist rule. |
| `GET` | `/security/posture` | No | Returns 24h security posture summary (failed logins, SSRF blocks, IDOR scan alerts, lockouts, active admin sessions). |
| `GET` | `/audit-logs` | No | Queries immutable `security_audit_logs`. |
| `GET` | `/audit-logs/actions` | No | Lists standard and historical audit action codes. |
| `GET` | `/audit-logs/export` | **Yes** | Exports filtered audit logs as NDJSON (`application/x-ndjson`), emitting `X-Audit-Export-SHA256` and `X-Audit-Export-Count` response headers (buffered up to `8 MiB`, with HTTP Trailer fallback on larger streams). |

### Site AI & Global Privacy Management

| Method | Path | Step-Up | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/ai/config` | No | Reads site AI/embedding/Jev decision configuration (secrets masked). |
| `PATCH` | `/ai/config` | **Yes** | Updates encrypted site AI, embedding, and Jev System One settings (`400 API_KEY_REQUIRED_ON_ORIGIN_CHANGE` if endpoint origin changes without re-supplying key; skips silent global auto-backfill when `BILLING_ENABLED=true`). |
| `POST` | `/ai/models/probe` | **Yes** | Tests connectivity and capabilities against configured AI provider. |
| `POST` | `/ai/jev/probe` | **Yes** | Tests connectivity, resolved model version, and round-trip latency against TypeSafe Jev System One (`/v1/systemone`). |
| `GET` | `/ai/models/lookup` | No | Queries model metadata/context limits. |
| `POST` | `/ai/classify` | **Yes** | Enqueues administrative historical classification backfill. |
| `GET` | `/ai/embeddings` | No | Inspects vector index statistics and status. |
| `POST` | `/ai/embeddings/reindex` | **Yes** | Queues background pgvector reindexing job (`409 REINDEX_ALREADY_RUNNING` if a build is already active). |
| `DELETE` | `/ai/embeddings/{id}` | **Yes** | Removes stale embedding model record and index. |
| `GET` | `/ai/usage` | No | Queries site `ai_usage_logs` aggregates. |
| `PATCH` | `/ai/limits` | **Yes** | Adjusts daily chat/classification limits. |
| `GET` | `/privacy/config` | No | Reads site-wide PII privacy engine configuration. |
| `PATCH` | `/privacy/config` | **Yes** | Updates site-wide PII privacy configuration and rules. |
| `POST` | `/privacy/test` | No | Tests site-wide PII rules against sample text. |
| `GET` | `/privacy/rules/export` | No | Exports custom PII ruleset as JSON. |
| `POST` | `/privacy/rules/import` | **Yes** | Imports PII ruleset (`merge` or `replace`). |
| `GET` | `/privacy/stats` | No | Returns aggregated PII masking hit metrics. |

### System Status, Queues, Storage GC & Site Policy

| Method | Path | Step-Up | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/system/status` | No | Runtime build, DB/Valkey/worker connectivity, live IMAP `IDLE` count, and queue depth info. |
| `POST` | `/system/queues/archived/retry` | **Yes** | Retries archived (dead-letter) Asynq tasks. |
| `POST` | `/system/queues/archived/clear` | **Yes** | Purges archived Asynq tasks. |
| `POST` | `/system/queues/tasks/action` | **Yes** | Retries or deletes an individual Asynq task. |
| `GET` | `/metrics` | No | Admin-authenticated operational metric snapshot. |
| `GET` | `/overview` | No | Admin dashboard summary metrics (including CNY & USD revenue breakdown). |
| `GET` | `/infra/storage` | No | Reports `blob_objects`, tombstones, and storage backend utilization. |
| `POST` | `/infra/gc` | **Yes** | Manually triggers two-phase blob tombstone sweep & orphan reconciliation. |
| `GET` | `/infra/storage-config` | No | Reads active object storage backend (`local` \| `s3`), masked S3 credentials, and `ondemand_threshold_bytes`. |
| `PUT` | `/infra/storage-config` | **Yes** | Saves hot-reloaded object storage config (`DynamicStore`) and `ondemand_threshold_bytes` (`400 API_KEY_REQUIRED_ON_ORIGIN_CHANGE` on S3 endpoint origin change). |
| `POST` | `/infra/storage-config/test` | **Yes** | Probes S3 bucket connectivity via `HeadBucket` before saving. |
| `GET` | `/infra/observability` | No | Reads active `log_level`, `sentry_dsn_masked`, `metrics_token_set`, and `idle_*` intervals. |
| `PUT` | `/infra/observability` | **Yes** | Updates live `log_level`, encrypted `sentry_dsn`, `metrics_token` (with one-time `rotate_metrics_token`), and `idle_*` intervals. |
| `GET` | `/site-policy` | No | Reads global registration, `billing_enabled`, `maintenance_banner`, and 5 emergency kill-switch settings. |
| `PUT` | `/site-policy` | **Yes** | Updates global site policy, `billing_enabled`, `maintenance_banner` (`<= 500` chars), and kill-switches. |

### Managed Mail Server Control Plane (`/api/v1/mailserver` & `/api/v1/admin/mailserver`)

Full wire contract and error catalog in [`docs/MAILSERVER_API_CONTRACT.md`](MAILSERVER_API_CONTRACT.md). All responses emit `Cache-Control: no-store`.

| Method | Path | Audience / Step-Up | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/mailserver/claimable-domains` | User (No) | Lists active `self_claim` domains with plan/quota eligibility (`claim_allowed`, `claim_block_reason`). |
| `POST` | `/api/v1/mailserver/claim` | User (No) | Reserves and asynchronously provisions (`202`) a self-claimed mailbox (`Idempotency-Key` supported). |
| `POST` | `/api/v1/mailserver/mailboxes/{id}/reset-client-password` | User (**Yes**) | Mints or rotates an external IMAP/SMTP app password (returned once; `self_hosted` only when allowed). |
| `DELETE` | `/api/v1/mailserver/mailboxes/{id}` | User (**Yes**) | Schedules managed mailbox destruction (`202`). |
| `GET` | `/api/v1/mailserver/cleanup-tasks/{id}` | User (No) | Polls an async operation initiated by or targeting the caller. |
| `GET` | `/api/v1/admin/mailserver/config` | Admin (No) | Reads Stalwart JMAP/IMAP/SMTP provider configuration (`admin_secret` never echoed). |
| `PUT` | `/api/v1/admin/mailserver/config` | Admin (**Yes**) | Saves encrypted Stalwart provider config (`sidecar` or `external` HTTPS). |
| `POST` | `/api/v1/admin/mailserver/test` | Admin (**Yes**) | Probes JMAP, internal IMAP/SMTP, and optional external client endpoints. |
| `GET` | `/api/v1/admin/mailserver/domains` | Admin (No) | Paginated managed domains (`status`, `min_plan_id` custom slug, DKIM/SPF/DMARC `dns_records`). |
| `POST` | `/api/v1/admin/mailserver/domains` | Admin (**Yes**) | Asynchronously creates domain & DKIM key in Stalwart (`202`). |
| `PATCH` | `/api/v1/admin/mailserver/domains/{id}` | Admin (**Yes**) | Updates domain allocation mode, `min_plan_id`, per-user cap, quota, reserved localparts, or `is_active`. |
| `POST` | `/api/v1/admin/mailserver/domains/{id}/verify-dns` | Admin (**Yes**) | Verifies ownership TXT, MX, SPF, DKIM, and DMARC DNS records. |
| `DELETE` | `/api/v1/admin/mailserver/domains/{id}` | Admin (**Yes**) | Schedules domain deletion (`409 DOMAIN_IN_USE` if mailboxes remain). |
| `GET` | `/api/v1/admin/mailserver/mailboxes` | Admin (No) | Paginated managed mailboxes (`domain_id`, `user_id`, `status`, `q` filters). |
| `POST` | `/api/v1/admin/mailserver/mailboxes` | Admin (**Yes**) | Assigns a managed mailbox to a target user (`202`). |
| `PATCH` | `/api/v1/admin/mailserver/mailboxes/{id}` | Admin (**Yes**) | Updates `quota_bytes`, `suspended`, or `external_client_enabled` (`202`). |
| `DELETE` | `/api/v1/admin/mailserver/mailboxes/{id}` | Admin (**Yes**) | Schedules managed mailbox destruction (`202`). |
| `GET` | `/api/v1/admin/mailserver/cleanup-tasks` | Admin (No) | Paginated durable JMAP operation/reconciliation tasks (`status`, `kind` filters). |
| `GET` | `/api/v1/admin/mailserver/cleanup-tasks/{id}` | Admin (No) | Retrieves a single cleanup/provisioning task by ID. |

### Commercial Billing Admin (requires `BILLING_ENABLED=true`)

| Method | Path | Step-Up | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/plans` | No | Lists subscription plan definitions (CNY + USD pricing & `active_subscribers`). |
| `PUT` | `/plans` | **Yes** | Creates or updates subscription plans (CNY + USD). |
| `GET` | `/packages` | No | Lists credit top-up packages (CNY + USD). |
| `PUT` | `/packages` | **Yes** | Creates or updates credit top-up packages (CNY + USD). |
| `GET` | `/ai/pricing` | No | Lists model token pricing rates. |
| `PUT` | `/ai/pricing` | **Yes** | Updates model token pricing multipliers/rates. |
| `DELETE` | `/ai/pricing/{model_id}` | **Yes** | Deletes custom model pricing (`400 DEFAULT_PRICING_PROTECTED` on built-in defaults). |
| `GET` | `/orders` | No | Lists tenant payment orders (supports `provider`, `status`, `q`, `limit`, `offset`). |
| `POST` | `/orders/{order_no}/fulfill` | **Yes** | Manually fulfills a pending order idempotently. |
| `POST` | `/orders/{order_no}/refund` | **Yes** | Performs local credit/ledger clawback and `prev_plan_snapshot` subscription rollback (`409 REFUND_INSUFFICIENT_CREDITS` unless `force: true`). **Does not call upstream payment gateways — complete the actual money refund / Stripe subscription cancellation manually in the merchant dashboard.** |
| `GET` | `/payments/config` | No | Reads gateway configuration status (secrets masked). |
| `PUT` | `/payments/config` | **Yes** | Updates Stripe / Alipay / WeChat Pay V3 / EPay config. |
| `GET` | `/redeem-codes` | No | Lists issued redeem codes (supports `status` = `active`\|`exhausted`\|`expired`\|`revoked`, `reward_type` = `credits`\|`plan_days`, `batch_label`, `q`, `limit`, `offset`). |
| `GET` | `/redeem-codes/{id}/usages` | No | Lists redemption history for a specific code. |
| `POST` | `/redeem-codes` | **Yes** | Generates new batch of redeem codes. |
| `DELETE` | `/redeem-codes/{id}` | **Yes** | Revokes a redeem code. |
| `POST` | `/users/{id}/credits` | **Yes** | Grants or adjusts user `credit_buckets` / `paid_credits` with ledger audit. |
| `PUT` | `/users/{id}/plan` | **Yes** | Assigns or overrides a user's active subscription plan. |
| `GET` | `/users/{id}/ledger` | No | Inspects a user's `credit_ledger` (`limit` & `offset` pagination). |
