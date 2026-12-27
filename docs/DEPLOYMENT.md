# Deployment & Operations Runbook

This guide covers deploying Bryfo in production via hardened Docker Compose, configuring `self_hosted` vs `cloud` modes, running database migrations and key rotations, integrating S3, OIDC, XOAUTH2, and payment webhooks, monitoring with Prometheus/Grafana, and executing encrypted backup/restore procedures.

---

## 1. Hardened Docker Compose Deployment

Bryfo ships two volume-compatible Compose files sharing the same `bryfo` project name and persistent volumes (`mail-blobs`, `pg-data`, `valkey-data`):
- **Quick-Start Standard Stack ([`docker-compose.yml`](../docker-compose.yml))**: Clean ~55-line Compose file at the repository root for self-hosters, Portainer/Dockge/1Panel, and NAS setups without cloning the full repository.
- **Hardened Production & Sidecar Stack ([`deploy/docker-compose.yml`](../deploy/docker-compose.yml))**: Full production stack pulling `${BRYFO_IMAGE:-ghcr.io/bryfo/bryfo:latest}` alongside `pgvector/pgvector:pg17` and `valkey/valkey:8-alpine`, with strict container sandboxing, memory limits, log rotation, and optional Stalwart / TEI sidecar overlays.

### Container Hardening Defaults

The production compose configuration applies defense-in-depth container restrictions out of the box:

- **Non-Root Runtime**: Multi-stage [`Dockerfile`](../Dockerfile) (`node:22-alpine` + `pnpm@10.32.1` -> `golang:1.26-alpine` `CGO_ENABLED=0` -> `alpine:3.24`) runs as non-root `USER bryfo`.
- **Filesystem & Capabilities**:
  - `cap_drop: [ALL]`
  - `security_opt: [no-new-privileges:true]`
  - `read_only: true` with bounded ephemeral `tmpfs` (`/tmp:size=128m,mode=1777`)
  - Persistent named volumes: `mail-blobs` (`/data/blobs`), `pg-data`, `valkey-data`.
  - **Host Bind-Mount Note (`/data/blobs`)**: Because the container runs as non-root `USER bryfo`, keep the default named volume `mail-blobs:/data/blobs` whenever possible. If you replace it with a host directory bind mount (e.g., `./blobs:/data/blobs`), grant ownership to `bryfo` (`docker compose exec -u 0 app chown -R bryfo:bryfo /data/blobs`); otherwise local blob writes fail with `permission denied` (`GET /api/v1/admin/system/status` and mailbox sync indicators surface a warning automatically).
- **Probes & Graceful Shutdown**: Image `HEALTHCHECK` probes `/healthz` on `${WORKER_METRICS_ADDR:-${LISTEN_ADDR:-:8080}}`, while Docker Compose / load-balancer readiness checks probe `/readyz` (`stop_grace_period: 30s`). On `SIGTERM`/`SIGINT`, `bryfo` toggles `/readyz` to `503 shutting_down` immediately, stops the SSE hub (`sseHub.Shutdown()`), shuts down HTTP (`15s` timeout), closes IMAP `IDLE` connections (`idleMgr.StopAll()`), and drains Asynq workers (`worker.Shutdown()`).
- **Resource Limits & Logging**:
  - Default container memory limits (configurable via `BRYFO_*_MEM_LIMIT` variables in `deploy/.env.example`): App `1g`, PostgreSQL `1536m` (`shm_size: 256m`), Valkey `512m`.
  - Docker `json-file` log driver capped at `10m` max size x `3` rotated files.

### Quick Production Bring-Up

1. Copy the environment template and populate production secrets:
   ```bash
   cd deploy
   cp .env.example .env
   chmod 600 .env
   ```
   Set the bootstrap variables in `.env` (operational integrations such as OIDC, Google/Microsoft XOAUTH2, Turnstile, S3 object storage, system SMTP, observability, and billing gateways can be configured and hot-reloaded in `/admin/*` after first sign-in):
   - `APP_PUBLIC_URL=https://mail.example.com` (`COOKIE_SECURE` auto-enables on `https://`; must match the exact scheme, host, and port opened in the browser — for direct LAN HTTP testing such as `http://192.0.2.10:8080`, set `BRYFO_LISTEN_HOST=0.0.0.0` and `APP_PUBLIC_URL=http://192.0.2.10:8080`, otherwise browsers drop `Secure` cookies and `CSRFMiddleware` returns `403`)
   - `TRUSTED_PROXIES=127.0.0.1/32,172.16.0.0/12` (exact CIDR of your reverse proxy)
   - `POSTGRES_PASSWORD=<strong-random-password>`
   - `CREDENTIALS_ENCRYPTION_KEYS=1:<32-byte-base64-key>` (generate via `echo "1:$(openssl rand -base64 32)"`; bare `<32-byte-base64>` and `v1:<base64>` are also accepted as version `1`, while all-zero placeholder keys are rejected at boot)
   - **Initial Administrator (`BOOTSTRAP_ADMIN_EMAIL` & `BOOTSTRAP_ADMIN_PASSWORD`)**: Bryfo has **zero hardcoded default credentials**, and `self_hosted` defaults to **invite-only registration** (`open_registration = false`). Set `BOOTSTRAP_ADMIN_EMAIL=admin@example.com` and `BOOTSTRAP_ADMIN_PASSWORD=<8-128-char-password>` (`ChangeMe123!` is rejected; optional `BOOTSTRAP_ADMIN_NAME` defaults to `"Admin"`). On startup, `EnsureBootstrapAdmin` creates this `admin` user (`email_verified_at = now()`) **only when `SELECT COUNT(*) FROM users == 0`**. If you booted without setting them on an empty database, add both keys to `.env` and run `docker compose up -d app`; after signing in, you may delete `BOOTSTRAP_ADMIN_PASSWORD` from `.env`.

2. Start PostgreSQL 17 (`pgvector`), Valkey 8, and Bryfo (to compile locally from source instead, uncomment `build:` in `docker-compose.yml` and pass `--build`):
   ```bash
   docker compose up -d
   ```

3. Verify readiness:
   ```bash
   curl -fsS http://127.0.0.1:8080/readyz
   ```

### Database DSN (`PG*` vs `DATABASE_URL`) & Valkey Authentication

- **PostgreSQL DSN Construction (`resolveDatabaseURL`)**: When `DATABASE_URL` is omitted, Bryfo assembles the connection URL safely from `PGHOST`, `PGPORT`, `PGUSER`, `PGPASSWORD`, `PGDATABASE`, and `PGSSLMODE`, automatically URL-encoding special characters in credentials (including `+` as `%2B`). Pool concurrency is controlled via `DB_MAX_CONNS`.
- **Valkey 8 Conditional Auth & Eviction Policy**: `deploy/docker-compose.yml` launches `valkey:8-alpine` with `--maxmemory 384mb --maxmemory-policy noeviction` and conditionally appends `--requirepass "${REDIS_PASSWORD}"` only when `REDIS_PASSWORD` is non-empty. **Do not** change `noeviction` to an LRU/LFU policy — evicting Valkey keys breaks Asynq queues, rate-limit buckets, undo-send tokens, and AI privacy session mappings. Select database index via `REDIS_DB`.

---

## 2. CLI Commands, Modes & Database Migrations

### Process Topologies (`APP_MODE`)

- `APP_MODE=all` (default): Runs HTTP/SSE/MCP server, IMAP `IDLE` manager, and Asynq worker (`WORKER_CONCURRENCY`, `ASYNQ_TASK_RETENTION`) in one process.
- `APP_MODE=api`: Runs stateless HTTP API + SSE + MCP frontend only (scales behind L7 proxy).
- `APP_MODE=worker`: Runs Asynq consumers, periodic GC (`0 */6 * * *`), and background sync/AI tasks, plus a lightweight health/Prometheus listener on `WORKER_METRICS_ADDR` (automatically falling back to `LISTEN_ADDR` / `:8080` when unset so container `HEALTHCHECK` succeeds out of the box).

### Database Migrations (`0001`-`0022` PostgreSQL + SQLite Core)

Bryfo embeds **22 PostgreSQL migrations (`0001_init.sql` through `0022_passkeys.sql`)** and **3 SQLite core migrations (`sqlite/0001_core_init.sql` through `0003_push_prefs_notnull.sql`)** directly in the binary. PostgreSQL migrations initialize `pgcrypto`, `vector`, `pg_trgm`, forensic session/blocklist tables (`0013`), immutable `DELETE`/`TRUNCATE` audit triggers + CNY/USD dual-currency pricing (`0014`), Stalwart managed mailserver control-plane tables (`0015`), Route B plan alignment + custom plan slug constraints + UTC push defaults (`0016`), `messages.from_alias` `NOT NULL DEFAULT ''` schema alignment (`0017`), Screener/follow-up/writing-style/attachment-search columns (`0018`), `ai_digests` / `is_ai_predraft` / `idx_threads_feed` (`0019`), OTP candidate/resolution columns (`0020`–`0021`), and `user_passkeys` (`0022`). `bryfo migrate` supports both `postgres://` and `sqlite://` DSNs, and `TestSQLiteMigrationsAndCoreSchemaParity` enforces parity across the 34 core personal tables.

- **Automatic vs Manual**: Set `AUTO_MIGRATE=true` for zero-step container startups, or `AUTO_MIGRATE=false` for controlled production rollouts using the CLI:
  ```bash
  # Inspect applied migrations and checksum state
  docker compose exec app /usr/local/bin/bryfo migrate --status

  # Preview pending migrations without executing SQL
  docker compose exec app /usr/local/bin/bryfo migrate --dry-run

  # Apply pending migrations (serialized with pg_advisory_lock 7418529630147)
  docker compose exec app /usr/local/bin/bryfo migrate
  ```
- **Integrity & Concurrency**: Migrations acquire advisory lock `7418529630147`, verify SHA-256 `schema_migrations.checksum` to prevent silent drift, and honor `-- +migrate no-transaction` directives for DDL statements that cannot run inside a transaction block.

### Encryption Key Rotation

To rotate `CREDENTIALS_ENCRYPTION_KEYS`:
1. Add the new versioned key to `CREDENTIALS_ENCRYPTION_KEYS="1:<old_key>,2:<new_key>"` and restart/deploy.
2. Dry-run and execute key rotation across all 5 PostgreSQL encrypted targets (`mail_accounts`, `system_settings`, `users.totp_secret_enc`, `privacy_alias_configs`, `user_ai_configs`) **and** live Valkey `privacy:sess:*` + `totp:pending:*` envelopes (`redis_privacy_sessions`, `redis_pending_totp`):
   ```bash
   docker compose exec app /usr/local/bin/bryfo rotate-keys --dry-run
   docker compose exec app /usr/local/bin/bryfo rotate-keys
   ```
3. Once rotation reports zero remaining records on the old key, remove `1:<old_key>` from `CREDENTIALS_ENCRYPTION_KEYS`.

---

## 3. `self_hosted`, `cloud` & `local` Deployment Modes

`DEPLOYMENT_MODE` selects built-in architectural defaults in `backend/internal/config/config.go`:

| Behavior / Default | `DEPLOYMENT_MODE=self_hosted` (default) | `DEPLOYMENT_MODE=cloud` | `DEPLOYMENT_MODE=local` |
| :--- | :--- | :--- | :--- |
| Database / Queue | PostgreSQL 17 (`pgvector`) + Valkey 8 (`Asynq`) | PostgreSQL 17 (`pgvector`) + Valkey 8 (`Asynq`) | Single-file SQLite (`sqlite://./data/bryfo.db`) + FTS5 + in-process `localbus` (zero Redis) |
| `BILLING_ENABLED` | `false` (disabled unless explicitly enabled) | `true` (plans, packages, credit ledger, webhooks) | `false` (single-user standalone / desktop sidecar) |
| `MAIL_ALLOW_PRIVATE_SERVERS` | `true` (allows LAN/VPN IMAP/SMTP servers) | `false` (strictly blocks private/metadata CIDRs via `netguard`) | `true` (allows local mail bridges & LAN relays) |
| `AI_ALLOW_PRIVATE_ENDPOINTS` | `true` (allows site admin private Ollama/vLLM; **BYOK remains strictly public-only**) | `false` (strictly blocks private endpoints for both site AI and BYOK) | `true` (BYOK remains strictly public-only unless local config applies) |
| `STORAGE_ONDEMAND_THRESHOLD_BYTES` | `0` (stores all attachments eagerly in blob store) | `2097152` (`2 MiB`; larger attachments fetched on-demand from IMAP up to 35 MiB, cached 7d) | `0` (local filesystem blob store) |
| IMAP `IDLE` Policy | Persistent per-account connections (`IDLE_*` tuning) | Active-window tiering driven by Valkey `user:active:<uid>` | Persistent per-account connections |

### Single-Binary Local SQLite Mode (`DEPLOYMENT_MODE=local`)

Run Bryfo standalone without PostgreSQL or Valkey (used by the Electron desktop sidecar or `backend/pkg/mobilecore/`):

```bash
DEPLOYMENT_MODE=local \
DATABASE_URL=sqlite://./data/bryfo.db \
CREDENTIALS_ENCRYPTION_KEYS="1:$(openssl rand -base64 32)" \
BRYFO_LOCAL_BOOT_TOKEN="$(openssl rand -hex 24)" \
./bin/bryfo
```

For `cloud` registrations, password reset emails, and bot mitigation, configure System SMTP and Cloudflare Turnstile in `/admin/security` (or via optional `SYSTEM_SMTP_*` and `TURNSTILE_*` seed variables; see Section 9).

---

## 4. Object Storage (Local vs S3 / R2 / Garage / OSS)

Configure `STORAGE_BACKEND`:

- **Local Filesystem (`local`)**: Persists SHA-256 content-addressed blobs under `/data/blobs/sha256/<2>/<2>/<sha256>`. Back up using `scripts/backup.sh`.
- **S3-Compatible (`s3`)**: Supports AWS S3, Cloudflare R2, Garage, SeaweedFS, and Aliyun OSS via `S3_*` variables (`S3_ENDPOINT`, `S3_BUCKET`, `S3_REGION`, `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY`, `S3_FORCE_PATH_STYLE`, `S3_PRESIGN_DOWNLOAD`).
  - Set `S3_FORCE_PATH_STYLE=true` for Garage, SeaweedFS, MinIO, or custom self-hosted gateways.
  - When `S3_PRESIGN_DOWNLOAD=true`, `302` presigned S3 redirects are issued **only** on explicit external downloads (`GET /api/v1/attachments/{id}?download=1` without `preview=1`); CID inline images, `?preview=1`, and frontend `fetch` calls always stream same-origin with `SandboxMediaCSP`.
  - Tune `STORAGE_ONDEMAND_THRESHOLD_BYTES` to control eager upload vs IMAP on-demand proxy caching.

---

## 5. Authentication, OAuth, Push & Payment Webhooks

### OIDC SSO, Email XOAUTH2 & Web Push

- **OIDC SSO (`OIDC_*`)**: Configure issuer/client credentials and point your IdP callback URL to `https://mail.example.com/api/v1/auth/oidc/callback`. Verify `OIDC_AUTO_REGISTER` matches your onboarding policy (only `email_verified` claims are accepted).
- **Mail Account XOAUTH2 (`GOOGLE_OAUTH_*`, `MICROSOFT_OAUTH_*`)**: Register callback URL `https://mail.example.com/api/v1/accounts/oauth/{provider}/callback`.
- **Web Push (`VAPID_*`)**: Provide VAPID public/private keys and subject (`mailto:admin@example.com`) to enable browser push notifications via `/api/v1/push/*`.

### Billing, Dual-Currency Pricing, Refunds & Payment Webhooks (`BILLING_ENABLED=true`)

Bryfo supports **dual-currency pricing**:
- **Domestic Gateways (`CNY`)**: Alipay, WeChat Pay V3, and EPay settle using `monthly_price_cents` / `yearly_price_cents` (plans) and `price_cents` (credit packages).
- **International Stripe (`USD`)**: Stripe Checkout settles using `monthly_usd_cents` / `yearly_usd_cents` (plans) and `usd_price_cents` (credit packages), with currency-matched proration previews via `POST /api/v1/billing/plan/preview` (`currency: "USD"`).
- **Refund Policy (Manual Upstream + Automated Local Rollback)**: Triggering `POST /api/v1/admin/orders/{order_no}/refund` (protected by `X-Bryfo-Step-Up`) reverses local `credit_ledger` / `credit_buckets` grants and restores the pre-upgrade subscription from `prev_plan_snapshot`, **without** calling upstream gateway refund APIs. Operators must execute the actual money refund (and cancel any upstream Stripe Subscription) in the respective merchant portal.

Configure public webhook endpoints behind HTTPS (never buffered or blocked by CSRF, as webhook routes are CSRF-exempt and cryptographically verified):

| Gateway | Callback Endpoint | Configuration Source |
| :--- | :--- | :--- |
| **Stripe** | `POST https://mail.example.com/api/v1/webhooks/stripe` | `STRIPE_*` env vars (secret key, webhook signing secret) + Admin Settings |
| **Alipay (RSA2)** | `POST https://mail.example.com/api/v1/payments/callback/alipay` | Encrypted `system_settings` via `PUT /api/v1/admin/payments/config` |
| **WeChat Pay V3** | `POST https://mail.example.com/api/v1/payments/callback/wxpay` | Merchant ID, API v3 key, private key, and **platform certificate map** via Admin Payments Config (fail-closed) |
| **EPay** | `GET/POST https://mail.example.com/api/v1/payments/callback/epay` | Gateway URL, merchant PID, and secret key via Admin Payments Config |

---

## 6. Reverse Proxy Configuration (SSE & Trusted Headers)

Bind Bryfo strictly to loopback (`BRYFO_LISTEN_HOST=127.0.0.1`, converging `BRYFO_HTTP_PORT=18090` -> `127.0.0.1:18090` on multi-service production hosts, or `8080` on dedicated single-service hosts) and terminate TLS at Nginx or Caddy. **Disable response buffering on SSE routes** (`/api/v1/events` and `/api/v1/ai/conversations/`) and forward real proxy headers matching `TRUSTED_PROXIES`.

### Nginx Example

```nginx
server {
    listen 443 ssl http2;
    server_name mail.example.com;

    # Allow 256 MiB /api/v1/account/import MBOX/ZIP uploads
    client_max_body_size 260m;

    location ~ ^/api/v1/(events|ai/conversations/.+/messages)$ {
        proxy_pass http://127.0.0.1:18090;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
        add_header X-Accel-Buffering no;
    }

    location / {
        proxy_pass http://127.0.0.1:18090;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

> **Tip**: Consider restricting `/metrics` at your reverse proxy or authenticating scrapes with a high-entropy `METRICS_TOKEN` Bearer header.

### Android 14+ Passkeys (`/.well-known/assetlinks.json`)

To enable native WebAuthn Passkeys in the Bryfo Android app (`dev.bryfo.mobile`, `minSdk 26`) against your `cloud` or `self_hosted` origin, serve a static Digital Asset Links file at `https://mail.example.com/.well-known/assetlinks.json` (`Content-Type: application/json`; note Bryfo already exempts existing `/.well-known/*` files from hidden-path `404` blocks):

```json
[
  {
    "relation": ["delegate_permission/common.get_login_creds"],
    "target": {
      "namespace": "android_app",
      "package_name": "dev.bryfo.mobile",
      "sha256_cert_fingerprints": ["AA:BB:CC:..."]
    }
  }
]
```

Replace `AA:BB:CC:...` with the SHA-256 certificate fingerprint of the signing keystore configured for `.github/workflows/android-release.yml` (`ANDROID_KEYSTORE_BASE64`).

---

## 7. Observability: Prometheus, Alerts & Grafana

Bryfo ships ready-to-import monitoring assets in `deploy/monitoring/`:

- **Scrape Endpoints & Key Metrics**:
  - `GET /healthz`: Liveness probe (fast process health; probed by `Dockerfile` `HEALTHCHECK` on `${WORKER_METRICS_ADDR:-${LISTEN_ADDR:-:8080}}`).
  - `GET /readyz`: Readiness probe (returns `503` during graceful shutdown or if PostgreSQL/Valkey checks fail).
  - `GET /metrics`: Prometheus exposition format protected by `Authorization: Bearer <METRICS_TOKEN>` or an authenticated Admin session (`bryfo_ai_requests_total{mode,kind,status}`, `bryfo_ai_credits_charged_total{kind}`, `bryfo_payment_callbacks_total{provider,status}`, `bryfo_payment_revenue_currency_cents_total{provider,currency}`). In split deployments (`APP_MODE=worker`), scrape `WORKER_METRICS_ADDR` internally.
- **Alert Rules (`deploy/monitoring/alerts.yml`)**: Defines **14 alert rules** across 3 groups:
  - `bryfo.availability`
  - `bryfo.capacity_and_queues`
  - `bryfo.http_mail_and_billing`
- **Grafana Dashboard (`deploy/monitoring/grafana-dashboard.json`)**: Pre-built operations dashboard (`uid: bryfo-ops-overview`, datasource variable `DS_PROMETHEUS`). Import directly into Grafana and bind `DS_PROMETHEUS` to your Prometheus datasource.
- **Logging & Error Tracking**: Configure `LOG_LEVEL`, `LOG_FORMAT` (`json` recommended in production), and optional `SENTRY_DSN`.

---

## 8. Encrypted Backup & Restore (`scripts/backup.sh`, `scripts/restore.sh`)

Bryfo provides reproducible snapshot tooling producing versioned (`format_version: 2`) archives (`bryfo-backup-<TIMESTAMP>`) with `metadata.json`, `SHA256SUMS`, PostgreSQL custom-format dump, optional local blob tarballs or `rclone` S3 object snapshots, and optional `age` public-key encryption (`AGE_KEY_FILE`, `BACKUP_*` env vars).

### Backup

```bash
# Create a backup (optionally age-encrypted) using settings from deploy/.env
./scripts/backup.sh
```

Configure `BACKUP_*` and `AGE_KEY_FILE` (for encryption identity/recipients) in `deploy/.env`. When `STORAGE_BACKEND=s3`, `backup.sh` integrates with `rclone` if configured to mirror object data alongside the database dump.

### Restore

```bash
# 1. Inspect backup integrity, SHA256SUMS, and restoration plan without mutating data
./scripts/restore.sh --dry-run ./backups/bryfo-backup-20261125T020000Z

# 2. Restore PostgreSQL, blobs, and flush stale Valkey state (recommended for DR)
./scripts/restore.sh --flush-valkey ./backups/bryfo-backup-20261125T020000Z
```

`scripts/restore.sh`:
- Decrypts `.age` archives using `AGE_KEY_FILE` and validates `SHA256SUMS` + `metadata.json` (`format_version: 2`).
- Restores the PostgreSQL database and blob store.
- Optionally flushes Valkey (`--flush-valkey`, honoring `REDIS_PASSWORD` and `REDIS_DB`) so stale privacy sessions, rate limits, and in-flight locks do not outlive a point-in-time DB rollback.
- Polls `http://127.0.0.1:8080/readyz` after restart to verify service recovery.

## Optional Self-Hosted Mail Server Sidecar (Stalwart v1.2.1)

Bryfo can optionally manage your own domain mail server via the `/admin/mailserver` control plane.

- **License boundary**: Bryfo itself remains 100% MIT licensed and talks to Stalwart solely over standard HTTP/JMAP (`urn:stalwart:jmap`), IMAP, and SMTP protocols. The optional `stalwartlabs/stalwart:v1.2.1-alpine` container image is distributed separately under AGPLv3 / SELv2 terms.
- **Persistent volumes**: Stalwart v1.2.1 Alpine runs as `UID/GID 2000` and persists configuration and mailbox storage across two volumes: `/etc/stalwart` (`stalwart-etc`) and `/var/lib/stalwart` (`stalwart-data`). Back up both volumes together.
- **Network isolation**: `deploy/docker-compose.mailserver.yml` attaches `stalwart` only to `mailserver-internal` (shared with `app`), leaving `postgres` and `valkey` unreachable on the default backend network.

### 1. First-Time Headless Bootstrap

```bash
cd deploy
./stalwart-bootstrap.sh mx.example.com
docker compose -f docker-compose.yml -f docker-compose.mailserver.yml up -d
```

Save the one-time admin username and password printed by `stalwart-bootstrap.sh` (or mint a dedicated restricted Bearer API key in Stalwart) and configure it in Bryfo at `/admin/mailserver`.

### 2. Zero-Conflict TLS & Firewall Checklist

- **No host `:80` / `:443` conflict**: `docker-compose.mailserver.yml` binds `0.0.0.0:25` (inbound MX), loopback `127.0.0.1:465` (SMTPS) and `127.0.0.1:993` (IMAPS) by default (`BRYFO_MAIL_CLIENT_BIND_IP:-127.0.0.1`; port `587` stays commented out unless you configure an explicit STARTTLS listener in Stalwart), plus `127.0.0.1:18095:8080`.
  - **Nginx / Caddy HTTP-01 forward**: proxy `http://mx.example.com/.well-known/acme-challenge/` to `http://127.0.0.1:18095` so Stalwart renews TLS certificates automatically without touching your existing web server on `:80`/`:443`, or configure DNS-01 ACME inside Stalwart.
- **Firewall**: allow inbound `25/tcp` for public MX delivery; on `self_hosted` instances where external mail clients connect directly (`BRYFO_MAIL_CLIENT_BIND_IP=0.0.0.0`), also allow `465/tcp` and `993/tcp` (plus `587/tcp` only if uncommented and configured in Stalwart).
- **Reverse DNS (PTR)**: set both IPv4 and IPv6 PTR records in your VPS provider console to match `mx.example.com` before sending directly over outbound port `25`.
- **Cloud vs Self-Hosted External Clients**: in `cloud` mode, direct external IMAP/SMTP client submission is disabled by default so users cannot bypass Bryfo's daily sending limits and kill-switches; in `self_hosted` mode, administrators can optionally enable per-mailbox `AppPassword` access in `/admin/mailserver`.

---

## 9. Environment Variable Reference (Bootstrap vs Optional Seed Overrides)

Most operational integrations are stored encrypted in `system_settings` and hot-reloaded from `/admin/*`. Environment variables below serve either as **immutable infrastructure bootstrap** or as **optional fallback seeds** when no database setting has been saved yet:

| Variable | Kind | Default / Format | Notes |
| :--- | :--- | :--- | :--- |
| `APP_PUBLIC_URL` | Bootstrap (Required) | `https://mail.example.com` | Public HTTPS origin (`COOKIE_SECURE` auto-derives `true` when `https://`). |
| `CREDENTIALS_ENCRYPTION_KEYS` | Bootstrap (Required) | `1:<base64-32B>[,2:<base64-32B>]` | AES-256-GCM keyring (`1:`, `v1:`, or bare 32-byte base64; all-zero keys rejected). |
| `TRUSTED_PROXIES` | Bootstrap | `127.0.0.1/32` | Reverse-proxy CIDRs permitted to supply `X-Forwarded-For` / `X-Real-IP`. |
| `DEPLOYMENT_MODE` | Bootstrap | `self_hosted` (`self_hosted` \| `cloud` \| `local`) | Selects single-tenant, multi-tenant SaaS, or zero-Redis SQLite local defaults. |
| `DATABASE_URL` / `PG*` | Bootstrap | Assembled from `PGHOST`..`PGDATABASE` (or `sqlite://./data/bryfo.db` in `local`) | PostgreSQL 17 (`pgvector`) or SQLite connection DSN (`DB_MAX_CONNS=16`, `AUTO_MIGRATE=true`). |
| `WEBAUTHN_RP_ID` / `WEBAUTHN_RP_ORIGINS` | Optional Bootstrap | Derived from `APP_PUBLIC_URL` | Optional overrides for WebAuthn Passkey Relying Party ID and allowed origin CSV. |
| `BRYFO_LOCAL_BOOT_TOKEN` | Bootstrap (`local` desktop) | Empty | Loopback-only constant-time token required by `POST /api/v1/auth/local/bootstrap`. |
| `REDIS_ADDR` / `REDIS_PASSWORD` / `REDIS_DB` | Bootstrap | `valkey:6379` / empty / `0` | Valkey 8 (`noeviction`) connection parameters. |
| `BRYFO_IMAGE` | Optional Bootstrap | `ghcr.io/bryfo/bryfo:latest` | Container image tag pulled by `deploy/docker-compose.yml` (pin explicit semver tags in production). |
| `BRYFO_LISTEN_HOST` / `BRYFO_HTTP_PORT` / `LISTEN_ADDR` | Bootstrap | `127.0.0.1` / `8080` (`:8080`) | Bind address for both Docker host port mapping and direct `bryfo` binary execution. |
| `SESSION_SECRET` | Optional Bootstrap | Derived via HKDF from primary keyring key | Explicit override optional. |
| `BOOTSTRAP_ADMIN_EMAIL` / `BOOTSTRAP_ADMIN_PASSWORD` | Optional First-Boot | Empty | Seeds initial admin when `users` table is empty (`ChangeMe123!` rejected). |
| `BILLING_ENABLED` | Optional Seed (UI: `/admin/security`) | `false` (`self_hosted`), `true` (`cloud`) | Overridden dynamically by `site_policy_config.billing_enabled`. |
| `OIDC_*`, `GOOGLE_OAUTH_*`, `MICROSOFT_OAUTH_*`, `TURNSTILE_*` | Optional Seed (UI: `/admin/security`) | Empty | Hot-reloadable via `/admin/security` (`KeyRing`-encrypted). |
| `STORAGE_BACKEND`, `S3_*`, `STORAGE_ONDEMAND_THRESHOLD_BYTES` | Optional Seed (UI: `/admin/infra`) | `local`, `/data/blobs`, `0` (`2 MiB` in `cloud`) | Hot-reloadable via `/admin/infra` (`DynamicStore`). |
| `LOG_LEVEL`, `SENTRY_DSN`, `METRICS_TOKEN`, `IDLE_*` | Optional Seed (UI: `/admin/infra`) | `info`, empty, empty, `30m` / `15m` | Hot-reloadable across `api` & `worker` via Valkey pub/sub. |
| `PUBLIC_CORS_ORIGINS` | Optional Bootstrap | Sibling apex & `www` auto-allowed | Comma-separated extra origins permitted on `/api/v1/public/plans` & `/api/v1/auth/providers`. |
| `MAILSERVER_SIDECAR_HOSTS` / `AI_EMBEDDING_SIDECAR_HOSTS` | Optional Bootstrap | `stalwart` / `embedding,ollama` | Approved internal sidecar container hostnames. |
