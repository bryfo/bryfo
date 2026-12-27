# Bryfo System Architecture

Bryfo is a self-hostable, multi-tenant cloud, and zero-Redis local SQLite AI email workspace built as a single-binary Go backend (`backend/cmd/bryfo`), an embeddable Go engine (`backend/pkg/mobilecore`), an Electron multi-workspace desktop shell (`desktop/`), a native Kotlin Android shell (`mobile/android/`, `dev.bryfo.mobile`), and a React + HeroUI v3 Progressive Web App (`web/`). It supports multiple deployment topologies (`APP_MODE=all`, `api`, `worker` and `DEPLOYMENT_MODE=self_hosted`, `cloud`, `local`) backed by PostgreSQL 17 (`pgvector` + `pg_trgm`) + Valkey 8 (`Asynq`) or standalone SQLite (FTS5) + in-process `localbus`, and content-addressed local or S3-compatible object storage.

---

## 1. High-Level System Architecture

```mermaid
flowchart TB
    subgraph Client["Client Layer"]
        PWA["Browser PWA (React + HeroUI v3 + PDF.js Canvas)"]
        MCPClient["External MCP Agent / IDE"]
    end

    subgraph Ingress["Reverse Proxy / Ingress"]
        Proxy["Nginx or Caddy (TLS + Trusted Proxy Headers)"]
    end

    subgraph App["Go Application Binary (backend/cmd/bryfo)"]
        direction TB
        HTTP["HTTP Router & Security Middleware (CSRF, TrustedRealIP, CSP, Rate Limit)"]
        SSE["SSE Hub (/api/v1/events, 25s Heartbeat, 50-Event Backlog)"]
        MCP["MCP Streamable HTTP Server (/mcp, bryfo-mail v0.2.0)"]
        IDLE["IMAP IDLE Manager (25m RFC 2177 DONE + Cloud Active Tiering)"]
        Worker["Asynq Worker (critical:6, default:3, low:1 + 6h GC Cron)"]
        NetGuard["netguard Safe Dialer (Anti-SSRF + Anti-DNS-Rebinding)"]
        Privacy["AI Privacy Overlay (7 Builtin Validators + User Overlay + StreamUnmasker)"]
        AI["AI Engine (Hybrid pg_trgm/HNSW Search + 6-Round Magpie Tool Loop)"]
        Billing["Billing & Credit Engine (Dual Pools + Idempotent Ledger + Webhooks)"]
        MailServer["Managed Mailserver Control Plane (Stalwart v1.2.1 JMAP + Durable Queue)"]
        Storage["Content-Addressable Blob Store (SHA-256 Dedup + On-Demand Cache)"]
    end

    subgraph Data["Data & State Layer"]
        PG[("PostgreSQL 17 + pgvector + pg_trgm")]
        Valkey[("Valkey 8 (noeviction: Asynq, Locks, Rate Limits, Privacy Hashes)")]
        Blobs[("Local Disk (/data/blobs) or S3 / R2 / Garage / OSS")]
    end

    subgraph External["External Services"]
        MailSrv["IMAP / SMTP Servers & XOAUTH2 (Google / Microsoft)"]
        OIDC["OIDC Identity Provider"]
        LLM["LLM & Embedding APIs (Site / BYOK Strict Public-Only)"]
        Pay["Stripe / Alipay / WeChat Pay V3 / EPay"]
        Push["Web Push Services (VAPID) & System SMTP"]
    end

    PWA -->|"HTTPS + SSE + Cookies"| Proxy
    MCPClient -->|"HTTPS + Bearer Token (120 req/m)"| Proxy
    Proxy -->|"127.0.0.1:18090 (or :8080)"| HTTP
    Proxy -->|"Bypass Buffering"| SSE
    Proxy -->|"/mcp & /mcp/*"| MCP

    HTTP --> AI
    HTTP --> Billing
    HTTP --> Privacy
    HTTP --> Storage
    HTTP --> SSE
    MCP --> AI
    MCP --> Privacy
    Worker --> IDLE
    Worker --> AI
    Worker --> Storage

    HTTP --> PG
    MCP --> PG
    Worker --> PG
    Billing --> PG
    AI --> PG

    HTTP --> Valkey
    SSE --> Valkey
    Worker --> Valkey
    Privacy --> Valkey
    Billing --> Valkey
    IDLE --> Valkey

    Storage --> Blobs
    IDLE --> NetGuard
    AI --> NetGuard
    HTTP --> NetGuard

    NetGuard --> MailSrv
    NetGuard --> OIDC
    NetGuard --> LLM
    NetGuard --> Push
    Pay -->|"Signed Webhooks (CSRF-Exempt)"| HTTP
    Billing --> NetGuard
```

---

## 2. Core Components & Process Modes

Bryfo compiles into one binary (`/usr/local/bin/bryfo`) configured by `APP_MODE`:

| `APP_MODE` | Responsibilities | Typical Topology |
| :--- | :--- | :--- |
| `all` (default) | Serves HTTP API, SPA static assets (`/srv/web`), SSE Hub, MCP `/mcp`, IMAP `IDLE` Manager, and Asynq background workers (`critical:6, default:3, low:1`) + periodic GC cron (`0 */6 * * *`). | Single container (`deploy/docker-compose.yml`). |
| `api` | Serves HTTP API, SPA assets, SSE Hub, MCP `/mcp`, and enqueues background jobs into Valkey. | Stateless horizontally scaled API replicas behind a reverse proxy. |
| `worker` | Runs Asynq workers, scheduled cron jobs, IMAP `IDLE` manager (when enabled), and exposes an internal HTTP listener on `WORKER_METRICS_ADDR` (`/healthz`, `/readyz`, `/metrics`). | Dedicated background worker replicas. |

### Key Package Map (`backend/internal/`)

- **`config/`**: Loads environment variables (including optional `.env` / `../deploy/.env`), resolves PostgreSQL or SQLite DSN (`DATABASE_URL=sqlite://...` or `PG*` components with URL-encoding), and applies `DEPLOYMENT_MODE` defaults (`self_hosted` vs `cloud` vs `local`).
- **`db/` & `dbx/`**: `pgx` connection pooling (`DB_MAX_CONNS`) and `modernc.org/sqlite` support, dual-DB SQL dialect adapter (`dbx.DB`, `dbx.Tx`, enforced by AST lint `TestDualDBDialectLint`), embedded **22 PostgreSQL migrations (`0001`–`0022`) + 3 SQLite core migrations (`sqlite/0001_core_init.sql`–`0003_push_prefs_notnull.sql`)** verified by SHA-256 checksums and `TestSQLiteMigrationsAndCoreSchemaParity`.
- **`localbus/` & `queue/sqlite_worker.go`**: Zero-Redis in-process pub/sub event bus and SQLite-backed background job runner used when `DEPLOYMENT_MODE=local`.
- **`ai/search_sqlite.go`**: SQLite FTS5 lexical search implementation implementing the same `ai.SearchStore` contract as PostgreSQL `pg_trgm` + `pgvector` HNSW hybrid search.
- **`backend/pkg/mobilecore/`**: Embeddable Go runtime facade packaging the zero-Redis SQLite Bryfo engine for Electron/mobile hosts (compiled with `-tags "sqlite_fts5 mobile"` into `mobilecore.aar` for Android).
- **`mobile/android/`**: Native Kotlin Android client (`dev.bryfo.mobile`, `minSdk 26`) supporting Bryfo Cloud, Self-Hosted, and embedded local SQLite (`mobilecore.aar` + bundled `web/dist` assets), `WorkManager` background sync with one-click OTP copy notifications, one-click Web → Local migration, and Android 14+ Passkey support via `/.well-known/assetlinks.json`.
- **`desktop/`**: Electron multi-workspace client hosting Bryfo Cloud, Self-Hosted instances (PKCE `bryfo://` OAuth + per-host TLS cert pinning), and the embedded local SQLite sidecar inside isolated `WebContentsView` sessions (`main/` modules: `workspaceManager.ts`, `localRuntime.ts`, `migrationCoordinator.ts`, `oauthCoordinator.ts`, `navigationGuard.ts`, `serverDiscovery.ts`).
- **`crypto/`**: Multi-key AES-256-GCM `KeyRing` (`CREDENTIALS_ENCRYPTION_KEYS`) envelope encryption for database secrets and `bryfo rotate-keys` key rotation across 5 PostgreSQL tables (`mail_accounts`, `system_settings`, `users.totp_secret_enc`, `privacy_alias_configs`, `user_ai_configs`) plus live Valkey `privacy:sess:*` and `totp:pending:*` envelopes.
- **`mailserver/`**: Managed Stalwart v1.2.1 JMAP control plane (`mailserver_domains`, `managed_mailboxes`, `mailserver_cleanup_tasks`), DNS ownership/MX/SPF/DKIM/DMARC verifier, plan entitlement sync, and graceful worker drain.
- **`netguard/` & `mail/ssrf.go`**: Pre-dial DNS resolution, private/reserved CIDR rejection, literal-IP socket dialing, and redirect target re-validation (max 3 hops).
- **`sse/`**: Session-bound per-user real-time event fan-out (`/api/v1/events`), 25-second `: ping` keepalives with live user/IP revalidation, targeted single-session or full-user disconnects, and 50-event / 5-minute Valkey backlog replay (`sse:backlog:<uid>`) keyed by `Last-Event-ID`.
- **`mcp/` & `tools/`**: MCP Streamable HTTP server (`bryfo-mail` v0.2.0) exposing 12 mail/label tools (`list_accounts`, `list_threads`, `search_emails`, `get_thread`, `create_draft`, `apply_label`, `archive_thread`, `mark_read`, `snooze_thread`, `trash_thread`, `send_email`, `delete_thread`) with Bearer scoping, global `mcp_disabled` circuit-breaker hooks, prompt-injection delimiters, human-approval staging, and per-token PII filtering.
- **`ops/`**: `/healthz` liveness and `/readyz` readiness probes, live IMAP `IDLE` active connection reporting (`SetIDLEActiveCountFunc`), and Prometheus metrics (`bryfo_ai_requests_total{mode,kind,status}`, `bryfo_payment_revenue_currency_cents_total{provider,currency}`, etc.).

---

## 3. Data Flows

### 3.1 Mail Sync & Cloud-Tiered IMAP `IDLE`

```mermaid
sequenceDiagram
    participant IMAP as External IMAP Server
    participant IdleMgr as IMAP IDLE Manager
    participant Sync as Sync Pipeline (Worker)
    participant Net as netguard Dialer
    participant Blob as SHA-256 Blob Store
    participant PG as PostgreSQL (pgvector)
    participant Valkey as Valkey
    participant SSE as SSE Hub & Push

    IdleMgr->>Net: Resolve host and verify public CIDR policy
    Net-->>IdleMgr: Validated literal IP socket
    IdleMgr->>IMAP: LOGIN / XOAUTH2 + IDLE (RFC 2177)
    Note over IdleMgr,IMAP: Renews IDLE with DONE every 25m; Cloud checks user:active:uid window
    IMAP-->>IdleMgr: EXISTS / RECENT untagged update
    IdleMgr->>Sync: Enqueue incremental sync task
    Sync->>IMAP: UID FETCH stream via fetchCmd.Next()
    Sync->>Blob: Deduplicate bodies/attachments (or defer if > threshold)
    Sync->>PG: Upsert thread/message + pg_trgm/HNSW index + evaluate Rules
    Sync->>Valkey: Push event to sse:backlog:uid
    Sync->>SSE: Publish mail.new & account.sync_status + Web Push
```

- **Streaming Hydration**: Messages are streamed iteratively using `fetchCmd.Next()` instead of `.Collect()` to bound per-worker memory usage even on large mailboxes.
- **Cloud Active-Window Tiering**: When `DEPLOYMENT_MODE=cloud`, `user:active:<uid>` keys in Valkey track recently active tenants so long-lived IMAP `IDLE` connections scale within active windows instead of keeping idle sockets open indefinitely.
- **Automated Processing, Screener, Follow-Up & Attachment Indexing**: Virtual `\All` / `[Gmail]/All Mail` folders (`is_all_mail`) skip redundant bulk syncs when dedicated Inbox/Sent folders exist while remaining addressable for archive moves and on-demand raw lookups. Non-inline local attachments `<= 2 MiB` (`.txt`, `.csv`, `.html`, `.docx`, `.xlsx`, `.pptx`, `.pdf`) undergo bounded pure-Go text extraction (`8 MiB` decompression cap, `4,000`-rune per-message ceiling) into `attachments.extracted_text` and `messages.search_text`. Incoming external replies automatically clear pending thread `followup_at` reminders (`TaskFollowupWakeup` bumps unanswered threads back to Inbox upon expiry). When `users.screener_enabled=true`, first-time external senders not in prior sent recipients, `trusted_senders`, or `screener_senders('allow')` are held in `screener_status='pending'` with Web Push and automatic AI classification suppressed until approved.

### 3.2 Outbound Send, Undo Window & Scheduled Delivery

```mermaid
flowchart LR
    Req["POST /api/v1/messages/send"] --> RL["Rate Limit (20 req/min)"]
    RL --> Mode{"undo_seconds or scheduled_at?"}
    Mode -->|"undo_seconds <= 60s"| UndoValkey["Store undo_send:token in Valkey + Delayed Asynq Task"]
    Mode -->|"scheduled_at set"| SchedAsynq["Enqueue Delayed Asynq Task (Cancel via /messages/id/cancel-schedule)"]
    Mode -->|"Immediate"| Composer["RFC 2046 MIME Builder (text/plain before text/html)"]
    UndoValkey -->|"POST /send/cancel/token within window"| Cancelled["Task Aborted (No SMTP Dispatch)"]
    UndoValkey -->|"Window expires"| Composer
    SchedAsynq -->|"Target time reached"| Composer
    Composer --> NetCheck["netguard Safe Dialer (MAIL_ALLOW_PRIVATE_SERVERS)"]
    NetCheck --> SMTP["SMTP Transmission + TLS"]
    SMTP --> Append["IMAP APPEND to Sent Folder + Local Thread Update"]
```

- **RFC 2046 Ordering & Unified Send Guard**: Multipart alternative payloads serialize `text/plain` before `text/html`. `mail.Service` enforces a unified domain-level outbound send guard (`outbound_smtp_paused`, `emergency_read_only`, and `billing.CheckSendAllowed` / `RecordEmailSent`) across instant sends, 8s Undo Send, scheduled sends, Calendar RSVP, and MCP `send_email`, atomically claiming `send_status = 'sending'` (`409 DRAFT_ALREADY_SENDING`) and persisting `raw_blob_key` + handed-off `attachments` locally.
- **Undo & Scheduling**: Undo sends use short-lived `undo_send:<token>` cancellation tokens in Valkey (`undo_seconds <= 60s`), while future deliveries bind each schedule revision to a unique `messages.schedule_token` (`sched_send:<schedule_token>`) manageable via `/api/v1/messages/scheduled`.

### 3.3 Content-Addressable Blob Dedup, On-Demand Fetch & Two-Phase GC

```mermaid
flowchart TB
    Write["Incoming MIME Part / Attachment"] --> Hash["Compute SHA-256 Digest"]
    Hash --> Key["Blob Key: sha256/ab/cd/abcdef..."]
    Key --> SizeCheck{"Mode == cloud and size > STORAGE_ONDEMAND_THRESHOLD_BYTES?"}
    SizeCheck -->|"No (Store Eagerly)"| Upsert["INSERT/INCREMENT blob_objects (ref_count + 1, clear zeroed_at)"]
    SizeCheck -->|"Yes (Defer to IMAP)"| MetaOnly["Store IMAP UID + Part Locator Only"]
    MetaOnly -->|"GET /api/v1/attachments/id"| Fetch["On-Demand IMAP Fetch (Capped at 35 MiB) -> 7d Ephemeral Cache"]

    Delete["Message / Account Deleted"] --> Dec["Decrement ref_count in blob_objects"]
    Dec -->|"ref_count == 0"| Stamp["Phase 1 Tombstone: Set zeroed_at = NOW()"]
    Stamp -->|"Cron (0 */6 * * *) after 1h grace"| Sweep["Phase 2 SweepZeroedBlobs (FOR UPDATE SKIP LOCKED + Savepoints -> DeleteDirect)"]
    Sweep --> Reconcile["ReconcileBlobRefCounts & SweepOrphanBlobs (>24h orphans / >1h .tmp-*)"]
```

- **Concurrency-Safe Deduplication**: `blob_objects` maintains an atomic `ref_count` per SHA-256 key (`sha256/<2>/<2>/<sha256>`). Re-inserting an identical attachment clears any pending `zeroed_at` tombstone before incrementing `ref_count`.
- **Two-Phase Tombstone Garbage Collection**: Deleting references never immediately unlinks shared storage objects inside the request transaction. Instead, `zeroed_at` marks objects for reclamation after a 1-hour grace window. Every 6 hours (`0 */6 * * *` on the `low` queue, or manually via `POST /api/v1/admin/infra/gc`), `SweepZeroedBlobs` uses row-level `FOR UPDATE SKIP LOCKED` and PostgreSQL savepoints to safely delete expired blobs (`DeleteDirect`), reconcile ref counts (`ReconcileBlobRefCounts`), and purge dangling storage objects (`SweepOrphanBlobs` for >24h unreferenced keys and >1h `.tmp-*` partial uploads).
- **On-Demand Cap**: In `cloud` mode (`STORAGE_ONDEMAND_THRESHOLD_BYTES` defaults to `2 MiB`), oversized attachments remain on the origin IMAP server until requested, up to a 35 MiB IMAP on-demand ceiling, with a 7-day ephemeral cache.

### 3.4 AI Hybrid Search, Privacy Mask/Restore & Magpie Tool Calling

```mermaid
sequenceDiagram
    participant User as User / Browser
    participant API as AI Router (/ai/conversations/id/messages)
    participant Privacy as Privacy Overlay & Valkey
    participant Search as Hybrid Search (pg_trgm + HNSW)
    participant LLM as LLM Endpoint (Site or BYOK Public-Only)
    participant Tools as Internal Mail Tools

    User->>API: Prompt (Site slot lock:ai:slot:uid max 2, or BYOK key)
    API->>Privacy: Mask PII (7 RE2+checksum rules + UserPrivacyOverlay)
    Privacy->>Valkey: HSetNX encrypted mappings (privacy:sess:scope, 24h TTL)
    Privacy-->>API: Masked prompt (CCH-Plus or {{KIND_xxxxxxxx}})
    API->>Search: Lexical (pg_trgm) + Vector (HNSW) -> RRF (k=60, 1.2x semantic)
    API->>LLM: Stream chat completion (masked context)

    loop Up to 6 Tool Calling Rounds (Magpie Bridge)
        LLM-->>API: tool_call (with masked arguments)
        API-->>User: SSE event: tool_call
        API->>Privacy: UnmaskJSON (restore real IDs/emails for internal query)
        API->>Tools: Execute search/thread read/action
        Tools-->>API: Raw JSON result
        API->>Privacy: MaskJSON (strip/replace PII before LLM sees result)
        API-->>User: SSE event: tool_result
        API->>LLM: Submit masked tool output
    end

    LLM-->>API: Masked token stream
    API->>Privacy: StreamUnmasker (prefix buffer + digit boundary guard)
    Privacy-->>User: SSE event: delta (unmasked in real time) -> done
```

- **Hybrid Retrieval**: `GET /api/v1/ai/search` fuses lexical trigram similarity (`pg_trgm`) and vector cosine similarity (`vector(<=2000)` or `halfvec(2001..4000)` HNSW index depending on embedding dimensions) using Reciprocal Rank Fusion (`k=60`, weighting semantic results at `1.2`).
- **7 Builtin PII Detectors + User Overlay**: Prompts and tool payloads are scrubbed by RE2 patterns coupled with mathematical checksums and context rules: `EMAIL`, `PHONE`, `ID_CARD` (GB 11643-1999 checksum), `BANK_CARD` (Luhn check), `OTP` (context-gated), `SECRET` (gitleaks token prefixes, JWTs, DB URIs, PEM blocks), and `IP`. Users can layer append-only custom rules via `UserPrivacyOverlay` (`Obfuscate` format-preserving CCH-Plus vs `{{KIND_xxxxxxxx}}` placeholders).
- **Magpie Loop & Streaming Unmasker**: During the 6-round tool calling loop (+ final synthesis round), `UnmaskJSON` translates placeholders back to real identifiers so database/IMAP lookups succeed, while `MaskJSON` re-masks results before re-entering the LLM context. Final tokens pass through `StreamUnmasker`, which holds a prefix buffer with digit-boundary guards so split placeholder tokens or adjacent numeric characters never leak partially to the UI.
- **Dual-Track Execution (`site` vs `byok`)**: Site AI tracks quota/credits (`ReserveAIUsage` -> `FinalizeAIUsage`) and limits concurrency to 2 slots (`lock:ai:slot:<uid>`). BYOK configurations decrypt user keys in memory and always route external API calls through `strictPublicOnlyDialer` (`ForcePublicOnly: true`), even if `AI_ALLOW_PRIVATE_ENDPOINTS=true`.

### 3.5 Billing & Payment Webhooks (`DEPLOYMENT_MODE=cloud`)

```mermaid
flowchart LR
    Checkout["Checkout / Proration (/billing/orders or /stripe/checkout)"] --> Gateway["Stripe / Alipay / WeChat Pay V3 / EPay"]
    Gateway -->|"POST /webhooks/stripe or /payments/callback/provider"| Verify["Fail-Closed Signature Verification (Platform Certs / RSA2 / HMAC)"]
    Verify --> Lock["DB Transaction: SELECT ... FOR UPDATE on Order"]
    Lock --> Check{"Amount & Status Valid?"}
    Check -->|"Mismatch"| Reject["Reject & Audit"]
    Check -->|"Valid (Idempotent)"| Ledger["Append credit_ledger (idempotency_key)"]
    Ledger --> Pools["Grant credit_buckets (expires_at ASC) or paid_credits"]
    Pools --> Notify["Emit SSE billing.updated"]
```

- **Dual-Currency Precision & Consumption Order**: Plans and credit packages maintain independent **CNY** (`monthly_price_cents`, `yearly_price_cents`, `price_cents`) and **USD** (`monthly_usd_cents`, `yearly_usd_cents`, `usd_price_cents`) integer minor-unit prices. Usage deducts from expiring `credit_buckets` ordered by `expires_at ASC` before falling back to non-expiring `paid_credits`, backed by an append-only `credit_ledger`.
- **Subscription Lifecycle & Snapshot Rollback**: Plan switches preview currency-exact proration via `POST /api/v1/billing/plan/preview` (`currency: "CNY" | "USD"`), guard pending checkouts against concurrent subscription changes (`expected_from_plan_id` / `expected_period_end` -> `409 PRORATION_STATE_CHANGED`), support scheduled downgrades (`POST/DELETE /api/v1/billing/plan/downgrade`), and enforce a 3-day read-only grace period upon delinquency. Administrative order refunds (`POST /api/v1/admin/orders/{order_no}/refund`) perform atomic local ledger/bucket clawback and restore pre-upgrade subscriptions from `prev_plan_snapshot`, paired with manual upstream refund execution in the payment provider's merchant dashboard.

### 3.6 Public Plan Catalog & Self-Hosted Anti-Indexing Protection

- **Decoupled App-Only Hosting & Scrubbed Catalog (`GET /api/v1/public/plans`)**: Public marketing pages are intentionally decoupled from the open-source application server. When `BILLING_ENABLED=true`, `GET /api/v1/public/plans` exposes active plan specifications (quotas, monthly/yearly `CNY` & `USD` prices) with `active_subscribers` scrubbed to `0` so external landing pages can render live tier specs safely.
- **Default Anti-Indexing Protection (`X-Robots-Tag` & `/robots.txt`)**: Every HTML response served by `spaHandler` (`serveIndexHTML`) attaches `X-Robots-Tag: noindex, nofollow`, and `GET /robots.txt` returns `User-agent: *\nDisallow: /\n` (`text/plain; charset=utf-8`), ensuring self-hosted Bryfo instances exposed on the internet are never indexed by search engines or AI crawlers. Unmatched `/api/*`, `/mcp/*`, and hidden `/.` paths (except `/.well-known/*` files) return genuine `HTTP 404` responses rather than `200 index.html` SPA fallbacks.

### 3.7 Account Center (`/account/*`) vs Mail Workspace Settings (`SettingsModal`)

- **Dedicated Two-Column Account Center (`/account/*`)**: Account-level security, sessions, MCP client tokens, billing/subscriptions, order receipts, and GDPR data sovereignty live on a dedicated lazy-loaded route (`web/src/features/account/`) available in both `self_hosted` and `cloud` modes:
  - `/account` (`OverviewSection`): Tier summary, semantic `4px` quota meters (`QuotaMeter`), and quick-action cards.
  - `/account/profile` (`ProfileSecuritySection`): Display name editing (`PATCH /api/v1/auth/profile`), sign-in method badges (`has_password`, `has_oidc`, `totp_enabled`), password/TOTP management, Web Push, and theme/language preferences.
  - `/account/devices` (`DevicesAndClientsSection`): Active browser/PWA sessions (`GET/DELETE /api/v1/security/sessions`) and Streamable HTTP MCP client tokens.
  - `/account/subscription` & `/account/orders` (`cloud` / `billing_enabled=true` only): Plan upgrades/downgrades, dual-currency checkout, transparent zero-data-loss guarantees, HTML order receipts, and dual-pool credit ledger. Legacy `/billing*` URLs forward all query parameters (`?stripe=success&order=...`) to `/account/subscription` seamlessly.
  - `/account/data` (`DataSovereigntySection`): Personal AI redaction dictionary (`UserPrivacyOverlay`), GDPR `.zip` archive export, and account erasure guarded by a two-column **"Erased from Bryfo vs Unaffected on Provider Mail Servers"** (`DualImpactChecklist`) confirmation.
- **Streamlined Mail Workspace Modal (`SettingsModal`)**: Retains only the 7 high-frequency mail and AI workflow tabs (`accounts`, `rules`, `labels`, `contacts`, `templates`, `drafts`, `my_ai`), redirecting legacy security/privacy/MCP tab invocations cleanly to `/account/*`.
