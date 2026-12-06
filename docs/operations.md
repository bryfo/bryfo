# Bryfo Production Operations Runbook

This day-2 operations guide covers container resource baselines, rolling upgrades and rollbacks, automated backups and disaster recovery drills, zero-downtime encryption key rotation (`bryfo rotate-keys`), Prometheus observability, Valkey/PostgreSQL memory troubleshooting, reverse-proxy SSE configuration, and commercial cloud operations.

---

## 1. Resource & Logging Baselines (Recommended ~15 GiB Host Baseline)

[`deploy/docker-compose.yml`](../deploy/docker-compose.yml) configures log rotation and memory caps on all three services so runaway logs or memory spikes cannot exhaust host disk or trigger host-wide OOM kills:

| Service | Default Memory Limit | Log Rotation | Key Operational Controls |
| :--- | :--- | :--- | :--- |
| `app` | `1g` (`BRYFO_APP_MEM_LIMIT`) | `json-file` (`10m x 3`) | `/healthz` liveness + `/readyz` readiness probes, `ASYNQ_TASK_RETENTION=24h` |
| `postgres` | `1536m` (`BRYFO_PG_MEM_LIMIT`) | `json-file` (`10m x 3`) | `shm_size: 256m` (supports `pgvector` HNSW index builds), `pg_isready` healthcheck |
| `valkey` | `512m` (`BRYFO_VALKEY_MEM_LIMIT`) | `json-file` (`10m x 3`) | `--maxmemory 384mb --maxmemory-policy noeviction` + AOF auto-rewrite (`>=64mb`, `100%` growth) |

> Tune memory limits via `BRYFO_*_MEM_LIMIT` in `deploy/.env` to match your host capacity.

---

## 2. Upgrades & Rollbacks

### 2.1 Zero-Friction Upgrade via GHCR Multi-Arch Image (Recommended)

When running the default pre-built GHCR image (`image: ${BRYFO_IMAGE:-ghcr.io/bryfo/bryfo:latest}`, `linux/amd64` and `linux/arm64`) in `deploy/docker-compose.yml`:

```bash
# 1. Always take a verified snapshot before upgrading
./scripts/backup.sh

# 2. Pull the target release tag (pin explicit semver tags such as v0.2.0 in production)
cd deploy
docker compose pull app

# 3. Recreate the app container (runs advisory-locked SQL migrations 0001..0019 with SHA-256 checksum checks)
docker compose up -d app

# 4. Verify health/readiness probes (substitute 18090 if BRYFO_HTTP_PORT=18090)
docker compose ps
docker compose logs --tail=50 app
curl -fsS http://127.0.0.1:18090/healthz
curl -fsS http://127.0.0.1:18090/readyz
```

### 2.2 Local Source Build Upgrade

```bash
./scripts/backup.sh
git pull --ff-only
cd deploy
docker compose up -d --build app
docker compose logs --tail=50 app
```

### 2.3 Rolling Back a Failed Upgrade

1. **Application-only rollback (no incompatible schema change)**: Point `image:` back to the previous stable tag and run `docker compose up -d app`.
2. **Database migration rollback**: Restore from the pre-upgrade backup snapshot:
   ```bash
   ./scripts/restore.sh --dry-run ./backups/bryfo-backup-<TIMESTAMP>
   ./scripts/restore.sh ./backups/bryfo-backup-<TIMESTAMP> --flush-valkey
   ```

---

## 3. Backups & Cross-Host Disaster Recovery Drills

Bryfo relies on three stateful assets that must never be lost:
1. **PostgreSQL database**: Users, session metadata, email threads/messages/labels, `pgvector` embeddings, encrypted mailbox credentials, billing ledgers, and system settings.
2. **`mail-blobs` volume (or S3 bucket)**: Content-addressed `.eml` sources, attachments, draft uploads, and BIMI caches.
3. **`CREDENTIALS_ENCRYPTION_KEYS` (in `deploy/.env`)**: The AES-256-GCM envelope encryption key ring.

> **Security Principle**: `scripts/backup.sh` **excludes `deploy/.env` by default** so plaintext encryption keys are never bundled alongside encrypted database dumps. Store `CREDENTIALS_ENCRYPTION_KEYS` and `POSTGRES_PASSWORD` independently in an offline password manager (1Password, Bitwarden, KeePassXC) or hardware-backed vault. When running the optional Stalwart managed mailserver (`deploy/docker-compose.mailserver.yml`), `scripts/backup.sh` and `scripts/restore.sh` also snapshot and restore the `stalwart-etc` and `stalwart-data` volumes.

### 3.1 Running Manual Backups

```bash
# Writes to BACKUP_DIR in deploy/.env (or ./backups) and retains the 7 latest snapshots
./scripts/backup.sh

# Custom output path, retention count, and optional age encryption
./scripts/backup.sh --output-dir /mnt/backup/bryfo --keep 14 --age-recipient age1example...
```

Each run produces a timestamped directory `bryfo-backup-YYYYMMDDTHHMMSSZ/` containing:
- `postgres.dump` (or `.age`): `pg_dump -Fc` custom compressed database archive
- `mail-blobs.tar.gz` / `s3-blobs.tar.gz` (or `.age`): Blob storage snapshot
- `metadata.json`: Secret-free snapshot manifest (`format_version: 2`)
- `SHA256SUMS`: Automatically verified SHA-256 checksum manifest

### 3.2 Scheduled Cron Backups

Example daily cron job at `03:15` retaining 14 snapshots (`crontab -e`):

```cron
15 3 * * * cd /srv/bryfo && ./scripts/backup.sh --output-dir /mnt/backup/bryfo --keep 14 >> /var/log/bryfo-backup.log 2>&1
```

### 3.3 Cross-Host Recovery & Quarterly DR Drills

Run a full restore drill at least once per quarter on a staging host or isolated Compose project:

```bash
# 1. Prepare deploy/.env on the target host
#    CRITICAL: Restore the exact CREDENTIALS_ENCRYPTION_KEYS active when the backup was taken!
cp deploy/.env.example deploy/.env
chmod 600 deploy/.env

# 2. Bring up PostgreSQL and Valkey
docker compose -f deploy/docker-compose.yml up -d postgres valkey

# 3. Run non-destructive preflight checks (verifies SHA256SUMS, PGDMP magic, and TOC)
./scripts/restore.sh --dry-run /path/to/bryfo-backup-YYYYMMDDTHHMMSSZ

# 4. Execute full restore and flush stale Valkey state (pass --yes for non-interactive drills)
./scripts/restore.sh /path/to/bryfo-backup-YYYYMMDDTHHMMSSZ --flush-valkey

# 5. Sign in to the Web UI and verify historical threads, attachments, IMAP sync, and 2FA
```

---

## 4. Zero-Downtime Encryption Key Rotation (`bryfo rotate-keys`)

`CREDENTIALS_ENCRYPTION_KEYS` supports comma-separated versioned keys (`version:base64(32bytes)`): new writes always encrypt under the **highest version number**, while reads decrypt seamlessly using the `key_version` stored on each ciphertext envelope.

Rotate from key `v1` to `v2` in six steps:

1. **Take a full backup**:
   ```bash
   ./scripts/backup.sh
   ```
2. **Generate a new 32-byte key**:
   ```bash
   echo "2:$(openssl rand -base64 32)"
   ```
3. **Deploy dual keys**: Edit `deploy/.env` to **keep `1:...` and append `2:...`**:
   ```dotenv
   CREDENTIALS_ENCRYPTION_KEYS=1:<old-base64-key>,2:<new-base64-key>
   ```
   Restart `app` (`docker compose -f deploy/docker-compose.yml up -d app`). New writes now use `v2` while `v1` records remain readable.
4. **Re-encrypt all persisted records**:
   ```bash
   docker compose -f deploy/docker-compose.yml exec app bryfo rotate-keys --dry-run
   docker compose -f deploy/docker-compose.yml exec app bryfo rotate-keys
   ```
   This re-encrypts all 5 PostgreSQL tables (`mail_accounts`, `system_settings`, `users.totp_secret_enc`, `privacy_alias_configs`, `user_ai_configs`) plus live Valkey privacy session hashes (`privacy:sess:*`, reported as `redis_privacy_sessions`) and pending TOTP secrets (`totp:pending:*`, reported as `redis_pending_totp`) to version `2`.
5. **Retire the old key**:
   - Confirm IMAP sync, AI completions, and TOTP login succeed in the Web UI.
   - Update `CREDENTIALS_ENCRYPTION_KEYS` in `deploy/.env` to retain only `2:<new-base64-key>` and restart `app`.
6. **Update offline vault**: Save the `v2` key in your password manager (keep `v1` archived alongside older backup sets if needed).

---

## 5. Observability: Admin System Status & Prometheus `/metrics`

### 5.1 Admin Health Dashboard API

`GET /api/v1/admin/system/status` (Admin session required) returns:
- `status`: `healthy` or `degraded` with actionable `warnings`
- `runtime`: Go version, uptime, goroutine count, heap usage, and GC pause totals
- `database`: `pgx` pool utilization, `pg_stat_activity` active count, total DB size, and top 20 largest tables
- `valkey`: `used_memory_bytes` / `maxmemory_bytes` ratio, AOF rewrite status, connected clients, and key count
- `queues`: Asynq queue depths (`critical`, `default`, `low`) and sanitized recent failed/archived task summaries
- `imap_idle`: Live IMAP `IDLE` socket count, account sync state distribution, and recent sync errors
- `blob_storage`: `BLOB_DIR` byte usage, object count, and underlying filesystem free space

### 5.2 Prometheus Scraping

`GET /metrics` accepts either:
1. `Authorization: Bearer <METRICS_TOKEN>` when `METRICS_TOKEN` is set in `deploy/.env`; or
2. An authenticated Admin `bryfo_session` cookie (also exposed at `GET /api/v1/admin/metrics`).

Example `prometheus.yml` scrape config:

```yaml
scrape_configs:
  - job_name: "bryfo"
    metrics_path: "/metrics"
    scrape_interval: 30s
    authorization:
      type: Bearer
      credentials: "<METRICS_TOKEN>"
    static_configs:
      - targets: ["127.0.0.1:8080"]
```

Key alert thresholds (pre-configured in [`deploy/monitoring/alerts.yml`](../deploy/monitoring/alerts.yml)):
- `bryfo_valkey_memory_usage_ratio > 0.80` (for 5m) -> Inspect queue backlog or raise Valkey memory
- `bryfo_asynq_queue_tasks{state="archived"} > 0` -> Dead-letter tasks exhausted retries
- `bryfo_mail_accounts_with_errors > 0` -> Expired mailbox credentials or upstream IMAP outage
- `bryfo_db_up == 0` or `bryfo_valkey_up == 0` -> Critical datastore unreachable
- `bryfo_blob_fs_available_bytes / bryfo_blob_fs_total_bytes < 0.15` -> Disk below 15% free space

---

## 6. Memory & Valkey Troubleshooting

### 6.1 Valkey Hitting `maxmemory` (`OOM command not allowed`)

Because Asynq requires `--maxmemory-policy noeviction` so queued jobs are never silently dropped, logins and job enqueues fail if Valkey reaches its 384 MiB cap:

```bash
# 1. Inspect memory and keyspace breakdown
docker compose -f deploy/docker-compose.yml exec valkey valkey-cli INFO memory
docker compose -f deploy/docker-compose.yml exec valkey valkey-cli INFO keyspace

# 2. Sample large keys during off-peak hours
docker compose -f deploy/docker-compose.yml exec valkey valkey-cli --bigkeys

# 3. Trigger background AOF compaction if appendonly files grew large
docker compose -f deploy/docker-compose.yml exec valkey valkey-cli BGREWRITEAOF
```

Common root causes and fixes:
- **Accumulated `archived` / `retry` Asynq tasks**: Inspect `queues.recent_failed_tasks` in `/api/v1/admin/system/status` (e.g., upstream LLM outage or SMTP timeout), resolve the upstream issue, and retry or clear dead-letter tasks from `/admin/infra`.
- **High tenant/account concurrency**: Increase `BRYFO_VALKEY_MEM_LIMIT` and `--maxmemory` proportionally (keep `--maxmemory` around 70%-75% of the container `mem_limit`).

### 6.2 Elevated `app` or `postgres` Memory

- Check `go_memstats_heap_alloc_bytes` and `go_goroutines` on `/metrics` alongside `docker stats`.
- If PostgreSQL logs `could not resize shared memory segment` while building large `pgvector` HNSW indexes, raise `postgres.shm_size` in `deploy/docker-compose.yml` from `256m` to `512m`.

---

## 7. Reverse Proxy & SSE Configuration

When placing Nginx or Caddy in front of Bryfo, set in `deploy/.env`:
- `BRYFO_LISTEN_HOST=127.0.0.1`
- `BRYFO_HTTP_PORT=18090` (or `8080`, matching your upstream `proxy_pass`)
- `APP_PUBLIC_URL=https://mail.example.com` (`COOKIE_SECURE` auto-derives `true` when `APP_PUBLIC_URL` uses `https://`)
- `TRUSTED_PROXIES=127.0.0.1/32` (set to your exact proxy IP/CIDR)

### 7.1 Nginx Example

```nginx
server {
    listen 443 ssl http2;
    server_name mail.example.com;

    ssl_certificate     /etc/letsencrypt/live/mail.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/mail.example.com/privkey.pem;

    # Allow 256 MiB MBOX/ZIP mail imports (/api/v1/account/import) and large attachments
    client_max_body_size 260m;

    # Restrict direct public access to /metrics
    location = /metrics {
        allow 127.0.0.1;
        allow 10.0.0.0/8;
        allow 172.16.0.0/12;
        deny all;
        proxy_pass http://127.0.0.1:18090;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }

    # SSE event stream and streaming AI chat: disable proxy buffering and extend timeouts
    location ~ ^/api/v1/(events|ai/conversations/[^/]+/messages)$ {
        proxy_pass http://127.0.0.1:18090;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        proxy_buffering off;
        proxy_cache off;
        chunked_transfer_encoding on;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        add_header X-Accel-Buffering no;
    }

    # Web SPA, REST API, and /mcp
    location / {
        proxy_pass http://127.0.0.1:18090;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 120s;
    }
}
```

### 7.2 Caddy Example

```caddyfile
mail.example.com {
    request_body {
        max_size 260MB
    }

    @metrics_public {
        path /metrics
        not remote_ip private_ranges
    }
    respond @metrics_public 403

    @sse {
        path /api/v1/events /api/v1/ai/conversations/*/messages
    }
    reverse_proxy @sse 127.0.0.1:18090 {
        flush_interval -1
        transport http {
            read_timeout 1h
            write_timeout 1h
        }
    }

    reverse_proxy 127.0.0.1:18090
}
```

---

## 8. Commercial Cloud Mode Operations (`DEPLOYMENT_MODE=cloud`)

Setting `DEPLOYMENT_MODE=cloud` enables multi-tenant billing, quotas, S3 on-demand storage, and tiered IMAP `IDLE` in the same container image while sharing the `/admin/*` console.

### 8.1 Cloudflare R2 / S3 Storage & SHA-256 Deduplication

Set `STORAGE_BACKEND=s3` along with `S3_ENDPOINT`, `S3_BUCKET`, `S3_REGION`, `S3_ACCESS_KEY_ID`, and `S3_SECRET_ACCESS_KEY` in `deploy/.env`:
- Stored raw messages and attachments are deduplicated across tenants by SHA-256 (`sha256/ab/cd/<hash>`).
- `STORAGE_ONDEMAND_THRESHOLD_BYTES` defaults to `2097152` (`2 MiB`) in `cloud` mode: oversized attachments store metadata only (`stored_remotely=true`) and stream on demand from IMAP into a 7-day ephemeral cache swept by periodic GC.
- Monitor deduplication savings and trigger manual GC in `/admin/infra`.

### 8.2 Dual-Currency Pricing, Webhooks, Step-Up & Order Refunds

1. **Dual-Currency Pricing & Gateways**:
   - Plans and credit packages support both **CNY** (`monthly_price_cents`, `yearly_price_cents`, `price_cents` for Alipay, WeChat Pay V3, and EPay) and **USD** (`monthly_usd_cents`, `yearly_usd_cents`, `usd_price_cents` for Stripe Checkout).
   - Gateway secrets are encrypted at rest under `CREDENTIALS_ENCRYPTION_KEYS` via `/admin/orders` and rotated automatically by `bryfo rotate-keys`.
2. **Webhook Routes**:
   - `POST/GET /api/v1/payments/callback/epay`
   - `POST /api/v1/payments/callback/alipay`
   - `POST /api/v1/payments/callback/wxpay`
   - `POST /api/v1/webhooks/stripe`
   All webhook endpoints are CSRF-exempt and enforce fail-closed signature verification, exact amount/currency checks, `FOR UPDATE` row locks, upgrade proration state checks (`expected_from_plan_id` / `expected_period_end`), and idempotent `idempotency_key` fulfillment.
3. **Step-Up Authentication (`X-Bryfo-Step-Up`)**: Updating site policies/kill-switches, payment/SMTP/AI/privacy configs, manual order fulfillment, refunds, credit adjustments, user creation/deletion/role/password/session changes, streaming audit exports, dead-letter queue actions, and manual GC all require a valid 10-minute `X-Bryfo-Step-Up` token.
4. **Manual Fulfillment & Refund Workflow**:
   - **Manual Fulfill**: If a transient network issue drops an upstream webhook after payment succeeds in the merchant portal, verify settlement in the gateway dashboard and run **Fulfill Order** in `/admin/orders` (idempotent).
   - **Order Refunds (Important)**: `POST /api/v1/admin/orders/{order_no}/refund` performs **local ledger/credit clawback and restores `prev_plan_snapshot` only — it never calls Stripe/Alipay/WeChat/EPay refund APIs automatically**. Complete the actual money refund (and cancel any upstream Stripe Subscription) in the merchant portal; if the user already spent part of the granted credits (`409 REFUND_INSUFFICIENT_CREDITS`), confirm `Force refund` to clamp remaining credits to `0` and complete the rollback.

### 8.3 Isolating `/admin/*` at the Reverse Proxy

In multi-tenant `cloud` deployments, restrict `/admin` and `/api/v1/admin` at Nginx/Caddy to internal VPN/Tailscale CIDRs, Cloudflare Access, or mTLS:

```nginx
location ^~ /admin {
    allow 10.0.0.0/8;
    deny all;
    proxy_pass http://127.0.0.1:18090;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

### 8.4 Commercial Prometheus Metrics & Error Tracking

`/metrics` exposes dedicated commercial and storage series via `prometheus/client_golang`:
- `bryfo_ai_requests_total{mode,kind,status}`: AI request outcomes by track (`site` / `byok`) and workload (`chat`, `summarize`, `classify`, `compose`, `embedding`)
- `bryfo_ai_request_duration_seconds{mode,kind}`: AI latency histogram
- `bryfo_ai_credits_charged_total{kind}`: Cumulative credits billed per AI feature
- `bryfo_payment_callbacks_total{provider,status}`: Payment webhook verification and fulfillment outcomes
- `bryfo_payment_revenue_cents_total{provider}` & `bryfo_payment_revenue_currency_cents_total{provider,currency}`: Confirmed revenue in integer minor units split by gateway and currency (`CNY` / `USD`)
- `bryfo_storage_ondemand_fetches_total{status}`: On-demand IMAP attachment fetch outcomes
- `bryfo_storage_dedup_hits_total`: SHA-256 blob deduplication hits

Set `SENTRY_DSN` in `deploy/.env` or configure it live under `/admin/infra` to enable optional Sentry or self-hosted GlitchTip error reporting.
