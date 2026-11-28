# Bryfo Open-Source Commercial & Multi-Tenant Cloud Architecture

> Positioning: **100% MIT open-source codebase supporting both single-tenant self-hosting and multi-tenant commercial cloud operations**, switched cleanly via `DEPLOYMENT_MODE=self_hosted | cloud`.

---

## 1. Core Product & Architectural Decisions

| Domain | Architecture Decision |
| :--- | :--- |
| **Distribution & Licensing** | 100% MIT open-source application codebase. `self_hosted` defaults to zero billing, unlimited local quotas, and local or S3 storage; `cloud` enables plan quotas, credit billing, open registration, S3/R2 storage, and on-demand IMAP fetching. Decoupled marketing sites query `GET /api/v1/public/plans` while the app server enforces `X-Robots-Tag: noindex, nofollow`. |
| **Site AI Billing Model** | **Hybrid Precision Metering**: Chat, thread summaries, and compose assistance bill exact `prompt_tokens` + `completion_tokens` multiplied by per-model rates via `shopspring/decimal` (with a `min_charge_credits` floor); auto-classification uses a low fixed credit cost backed by monthly free classification allowances per plan. |
| **Bring Your Own Key (BYOK)** | Users can configure custom `Base URL`, `API Key` (AES-256-GCM encrypted in `user_ai_configs`), chat/classify models, and custom `User-Agent` under **Settings -> My AI**. **BYOK calls consume 0 site credits**, respect plan `allow_byok` gates, and **unconditionally enforce public-only `netguard` SSRF dialing (`ForcePublicOnly: true`)**. |
| **Vector Embeddings** | Multi-tenant `cloud` deployments use **site-managed embeddings** so vector dimensions remain uniform across shared `pgvector` (`vector` / `halfvec`) HNSW indexes. |
| **Storage & Cost Control** | **S3-compatible object storage (Cloudflare R2 recommended for zero egress fees)** + **on-demand IMAP streaming for large attachments (`> 2 MiB` deferred until requested, 7-day ephemeral cache)** + **per-user storage quotas** + **cross-message SHA-256 content deduplication**. |
| **Dual-Currency Payments** | Built-in **dual-pool credit wallet + append-only ledger**, **SHA-256 redeem codes**, admin credit adjustments, **CNY gateways** (Alipay, WeChat Pay V3 via `go-pay/gopay`, and EPay), and **USD international billing** via **Stripe Checkout & Customer Portal**. |
| **Dedicated Admin Console** | **Single-repo, single-container build with a standalone full-screen `/admin/*` console** split via `react-router` v7 + `React.lazy` so non-admin users download zero admin UI, `admin.json` locales, or `recharts` bundles. |
| **Internationalization (i18n)** | Supports **English (`en`, default fallback)** and **Simplified Chinese (`zh-CN`)** powered by `i18next`, `react-i18next`, `i18next-browser-languagedetector`, and `react-aria-components` `<I18nProvider>`, propagating `Accept-Language` and `X-Bryfo-Timezone` to transactional emails and AI responses. |
| **Cloud Operations Guardrails** | Open self-registration with 6-digit SMTP verification codes + password reset + Cloudflare Turnstile + additive `UserPrivacyOverlay` + active-window tiered IMAP `IDLE` scheduling. |

---

## 2. Topology & `DEPLOYMENT_MODE` Matrix

```mermaid
flowchart LR
  U["User (Web / PWA / MCP)"] --> GW["Bryfo API & Policy Middleware"]
  GW -->|"Quota & Step-Up Checks"| BILL["Billing & Subscription Engine"]
  GW -->|"AI Routing"| AIR["Dual-Track AI Router"]
  AIR -->|"Track A: Site AI"| SITE["Site Model Pool + PII Privacy + Atomic Ledger"]
  AIR -->|"Track B: User BYOK"| BYOK["User BaseURL (Strict Public-Only SSRF Guard) + 0 Credits"]
  GW -->|"Attachment / Raw Read-Write"| ST["Storage Gateway (Quotas + SHA-256 Dedup)"]
  ST -->|"<= 2 MiB Hot Objects"| OBJ["Cloudflare R2 / S3 / LocalStore"]
  ST -->|"> 2 MiB Cold Attachments"| IMAP["Origin IMAP On-Demand Stream + 7d Cache"]
  BILL --> PAY["Gateways (Stripe USD / Alipay / WeChat Pay V3 / EPay CNY / Redeem)"]
```

### `DEPLOYMENT_MODE` Behavior Matrix

| Capability | `self_hosted` (Default) | `cloud` (Multi-Tenant Commercial) |
| :--- | :--- | :--- |
| Onboarding | Invite code / OIDC SSO | Open self-registration + email verification + Turnstile (invite/OIDC optional) |
| Site AI Billing | Disabled by default (`BILLING_ENABLED=false`) | Enforces credit wallet & plan quotas with atomic ledger settlement |
| User BYOK | Available to all users (strict public-only SSRF guard) | Controlled per plan (`allow_byok`), strict public-only SSRF guard |
| Storage Backend | `local` (`/data/blobs`) by default; `s3` optional | `s3` (Cloudflare R2 / S3) + `STORAGE_ONDEMAND_THRESHOLD_BYTES=2097152` |
| Account & Storage Quotas | Unlimited by default | Enforced per plan (`max_mail_accounts`, `storage_quota_bytes`) |
| IMAP `IDLE` | Persistent per-account `IDLE` sockets | Active-window `IDLE` (`IDLE_ACTIVE_WINDOW_MINUTES=30`), periodic Asynq polling when idle |

---

## 3. Commercial Schema Architecture (`0006` - `0017`)

### Billing, Dual-Currency Route B Plans, Wallets & BYOK (`0006`, `0014`, `0016`)
1. **`plans`**:
   - `id TEXT PRIMARY KEY` (`free`, `pro`, `ultra`, or custom admin plan slugs), `name`, `description`
   - Dual-currency integer pricing (Route B defaults: `Free` `$0 / ¥0` with 5 accounts, 1 GiB, `allow_byok = TRUE`, 200 credits; `Pro` `$2/mo ($15/yr)` / `¥5/mo (¥48/yr)` with 15 accounts, 10 GiB, `allow_mcp = TRUE`, 600 credits; `Ultra` `$4/mo ($39/yr)` / `¥15/mo (¥148/yr)` with 50 accounts, 50 GiB, 2,000 credits)
   - Quotas & entitlements: `max_mail_accounts`, `storage_quota_bytes`, `monthly_bonus_credits`, `monthly_free_classifications`, `allow_byok`, `allow_mcp`, `allow_personal_privacy`, `history_backfill_limit`, `is_active`, `sort_order`
2. **`user_subscriptions`**:
   - Tracks `plan_id`, `status` (`active`, `past_due`, `expired`, `cancelled`), `current_period_start`, `current_period_end`, scheduled downgrade target, grace window, and `monthly_classify_used`.
3. **`credit_wallets`, `credit_buckets` & `credit_ledger`**:
   - `credit_wallets`: `paid_credits BIGINT` (non-expiring) + cached `bonus_credits BIGINT`.
   - `credit_buckets`: Expiring promotional/monthly grant buckets (`remaining_credits`, `expires_at`, `source`). Under `SELECT ... FOR UPDATE`, deductions consume **`credit_buckets` ordered by `expires_at ASC` first, then `paid_credits`**.
   - `credit_ledger`: Immutable append-only ledger (`delta_credits`, `balance_after`, `pool`, `reason`, `ref_id`, `idempotency_key TEXT UNIQUE`, `meta_json`).
4. **`ai_model_pricing`**:
   - Per-model `input_credits_per_1m`, `output_credits_per_1m`, `min_charge_credits`, `classify_fixed_credits`, `min_plan_id`, and default chat/classify flags.
5. **`user_ai_configs`**:
   - Stores `mode` (`site` | `byok`), `site_chat_model`, `byok_base_url`, `KeyRing`-encrypted `byok_api_key_enc` (`key_version`, rotated by `bryfo rotate-keys`), `byok_chat_model`, `byok_classify_model`, and `byok_user_agent`.
6. **`payment_orders`, `credit_packages` & `redeem_codes`**:
   - `payment_orders`: Tracks `order_no`, `provider` (`stripe`, `alipay`, `wxpay`, `epay`), `currency` (`USD` / `CNY`), `amount_cents`, proration preconditions (`expected_from_plan_id`, `expected_period_end`), `prev_plan_snapshot` (for local refund rollback), and `status` (`pending`, `paid`, `expired`, `refunded`).
   - `credit_packages`: Top-up packs priced in both `price_cents` (`CNY`) and `usd_price_cents` (`USD`).
   - `redeem_codes`: SHA-256 `code_hash` batches granting credits or subscription days with usage tracking.

### Content-Addressable Dedup & On-Demand Storage (`0007`)
- **`blob_objects`**: Keyed by `sha256` (`sha256/<2>/<2>/<sha256>`) with `ref_count`, `zeroed_at` tombstone timestamp, and `is_ephemeral_cache` flag.
- **On-Demand Attachment & Raw `.eml` Columns**: `attachments` (`stored_remotely`, `imap_part_spec`, `cached_until`) and `messages` (`raw_stored_remotely`, `raw_size_bytes`) combined with atomic per-user `users.storage_used_bytes`.

### Cloud Auth, Privacy Overlay, Managed Mailserver & Immutable Audit (`0008` - `0017`)
- `auth_verification_tokens` (hashed 6-digit registration/reset codes with attempt caps), `users.email_verified_at` & `last_active_at`, `user_privacy_configs` (`UserPrivacyOverlay`), device session tracking, dynamic IP/domain blocklists (`0013`), append-only immutability triggers on `security_audit_logs` (`0014`), Stalwart v1.2.1 managed domains/mailboxes/cleanup queue (`0015`-`0016`), and schema hardening (`0017`).

---

## 4. Security & Financial Guardrails

1. **Zero Overdraft Concurrency Control**: Pre-check `available >= min_charge_credits` (`402 INSUFFICIENT_CREDITS`), hold a per-user Valkey AI concurrency slot (`lock:ai:slot:<uid>`, max 2 active streams), and settle exact `shopspring/decimal` token usage inside a single `SELECT ... FOR UPDATE` transaction with `idempotency_key = "ai:" + requestID`.
2. **Unconditional Public-Only BYOK Dialing**: Every user BYOK probe and inference request dials through `strictPublicOnlyDialer` (`ForcePublicOnly: true` in `netguard`), blocking loopback, RFC 1918, CGNAT, and cloud metadata IPs at TCP socket connect time to defeat DNS rebinding.
3. **Fail-Closed Payment Webhooks**: Stripe (`Stripe-Signature`), Alipay (RSA2), WeChat Pay V3 (platform certificate map), and EPay callbacks verify signatures and exact integer amount + currency matches under `FOR UPDATE` locks before granting credits or plan periods via `idempotency_key = "order:" + orderNo`.
4. **Tiered IMAP `IDLE`**: Authenticated API/SSE activity refreshes `user:active:<uid>` TTL keys in Valkey without DB write amplification; `IDLEManager` keeps live `IDLE` sockets open for recently active tenants and falls back to scheduled Asynq polling for offline tenants.

---

## 5. Standalone `/admin/*` Console & Frontend Route Isolation

`react-router` v7 partitions the frontend into lazy-loaded route boundaries so standard `member` sessions never download `/admin/*` components, `admin.json`, or `recharts`:

| Route Prefix | Audience | Responsibilities |
| :--- | :--- | :--- |
| `/login`, `/register`, `/auth/*` | Public | Sign-in, self-registration (6-digit email verification + Turnstile), password reset, OIDC & 2FA challenge |
| `/` & `/mail/*`, `/threads/:id` | Authenticated Users | 3-pane mail workspace, thread reader, AI assistant sidebar, and personal Settings modal (Accounts, Rules, Labels/Templates, My AI BYOK, Personal Privacy, Security & Appearance, MCP Tokens) |
| `/billing/*` | Authenticated Users (`BILLING_ENABLED`) | Dual-currency (`CNY` / `USD`) plan comparison & proration preview, credit top-up packs, QR/Stripe checkout, redeem codes, and `credit_ledger` history |
| `/admin/*` | **Admins Only (Full-Screen Layout)** | 9 operational workbenches shared across `self_hosted` and `cloud`:<br>1. `/admin` **Overview** (health, sync/AI telemetry, CNY + USD revenue & 14-day Recharts trends)<br>2. `/admin/users` **Users** (search, status/5-way containment, roles, sessions, MCP tokens, invites, credits/plan overrides)<br>3. `/admin/orders` **Orders & Gateways** (`BILLING_ENABLED`: order search, manual fulfill, local refund rollback, credit packs, Stripe/Alipay/WeChat/EPay config)<br>4. `/admin/plans` **Plans & Redeem Codes** (`BILLING_ENABLED`: CNY + USD plan quotas, batch redeem code generation/CSV export)<br>5. `/admin/ai` **AI Routing & Pricing** (site LLM/embedding endpoints, pgvector reindex, model token credit rates)<br>6. `/admin/privacy` **Privacy Baseline** (site-wide outbound PII detectors, allowlists, custom RE2 rules, live tester)<br>7. `/admin/infra` **Storage & Infrastructure** (hot-reloaded local/S3/R2 config & bucket probe, SHA-256 dedup savings, manual GC, live observability/IDLE tuning, Asynq queue governance)<br>8. `/admin/mailserver` **Managed Mail Server** (Stalwart v1.2.1 JMAP provider, custom domains & DNS verifier, managed mailboxes, durable cleanup queue)<br>9. `/admin/security` **Security & Site Policy** (immutable audit log search/NDJSON export, 5 emergency kill-switches, `billing_enabled`, IP/domain blocklist, hot-reloaded OIDC, Mail XOAUTH2, system SMTP, Turnstile, encrypted alert webhooks) |

### `/admin/*` Dual-Mode Visibility Matrix

| Workbench | `self_hosted` (`BILLING_ENABLED=false`) | `cloud` (`BILLING_ENABLED=true`) |
| :--- | :---: | :---: |
| `/admin` Overview | Users, mailboxes, AI usage, storage, system health | Adds CNY/USD revenue trends & credit consumption |
| `/admin/users` Users | Status, password reset, sessions, invites | Adds plan assignment, dual-pool credit adjustments & ledger |
| `/admin/ai` AI & Models | Provider config, embeddings/reindex, usage | Adds per-model token credit pricing & minimum plan gates |
| `/admin/privacy` Privacy | Site-wide outbound PII baseline & custom RE2 | Identical (mandatory floor beneath `UserPrivacyOverlay`) |
| `/admin/infra` Infra | Local/S3 storage, GC, DB/Valkey/Asynq status | Adds tenant quota & on-demand fetch savings telemetry |
| `/admin/security` Security | Audit logs, kill-switches, blocklist, OIDC, invites | Adds open registration, system SMTP & Turnstile controls |
| `/admin/orders` Orders | Hidden in UI & rejected on backend | Enabled: orders, manual fulfill/refund, packs & gateways |
| `/admin/plans` Plans | Hidden in UI & rejected on backend | Enabled: CNY + USD plan tiers & batch redeem codes |

---

## 6. Open-Source Dependency Matrix

All commercial and infrastructure dependencies strictly use MIT-compatible permissive licenses (`MIT`, `Apache-2.0`, `BSD`, `ISC`):

| Layer | Package | Purpose | License |
| :--- | :--- | :--- | :---: |
| Backend | `github.com/aws/aws-sdk-go-v2/{config,credentials,service/s3}` | Cloudflare R2 / AWS S3 / OSS / Garage / SeaweedFS object storage | Apache-2.0 |
| Backend | `github.com/go-pay/gopay` (`>= v1.5.123`) | Official Alipay & WeChat Pay V3 adapters (paired with standard-library EPay & Stripe) | Apache-2.0 |
| Backend | `github.com/shopspring/decimal` | Exact decimal arithmetic for token-to-credit billing and plan proration | MIT |
| Backend | `github.com/prometheus/client_golang` | `/metrics` runtime, queue, AI, storage, and payment telemetry (`bryfo_*`) | Apache-2.0 |
| Frontend | `react-router` (v7) | Multi-domain routing and physical `/admin/*` lazy chunk isolation | MIT |
| Frontend | `i18next` + `react-i18next` + `i18next-browser-languagedetector` | English-default (`en`) & `zh-CN` localization synced with `<I18nProvider>` | MIT |
| Frontend | `@tiptap/*` (v3) | React 19 rich-text email composer | MIT |
| Frontend | `@marsidev/react-turnstile` | Cloudflare Turnstile bot verification widget | MIT |
| Frontend | `qrcode.react` | High-DPI SVG QR codes for payment checkouts and TOTP setup | ISC |
| Frontend | `recharts` | Admin overview analytics charts (isolated inside `/admin/*` chunk) | MIT |
