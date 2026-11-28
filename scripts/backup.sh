#!/usr/bin/env bash
# Bryfo production backup script: backs up PostgreSQL (`pg_dump -Fc`) + `mail-blobs` volume
# (or S3/rclone snapshot), supports optional `age` public-key encryption, and generates `SHA256SUMS`.
# Excludes `deploy/.env` by default so `CREDENTIALS_ENCRYPTION_KEYS` is never mixed into plain data archives.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

COMPOSE_FILE="${REPO_ROOT}/deploy/docker-compose.yml"
ENV_FILE="${REPO_ROOT}/deploy/.env"
OUTPUT_DIR=""
KEEP_COUNT=""
INCLUDE_ENV=0
SKIP_MAILSERVER=0
AGE_RECIPIENT=""
RCLONE_SOURCE=""

usage() {
  cat <<'EOF'
Usage: scripts/backup.sh [OPTIONS]

Back up Bryfo stateful data (PostgreSQL custom-format dump + mail-blobs volume + SHA256SUMS).
Automatically skips the empty local /data/blobs volume when STORAGE_BACKEND=s3 and optionally
exports object storage snapshots via BACKUP_RCLONE_SOURCE.

Options:
  --compose-file PATH       Path to docker-compose.yml (default: deploy/docker-compose.yml)
  --env-file PATH           Path to .env file (default: deploy/.env)
  --output-dir PATH         Backup output root directory (default: BACKUP_DIR in .env or ./backups)
  --keep N                  Retain the N most recent backups; 0 disables pruning (default: 7)
  --age-recipient KEY       Encrypt backup archives with an age public key (default: BACKUP_AGE_RECIPIENT)
  --rclone-source REMOTE    Export S3 object snapshot via rclone when STORAGE_BACKEND=s3 (default: BACKUP_RCLONE_SOURCE)
  --skip-mailserver         Skip backing up optional stalwart-etc / stalwart-data sidecar volumes
  --include-env             [SECURITY WARNING] Copy .env as env.backup into the archive and checksum manifest
  -h, --help                Show this help message

Examples:
  ./scripts/backup.sh
  ./scripts/backup.sh --output-dir /mnt/nas/bryfo-backups --keep 14
  ./scripts/backup.sh --age-recipient age1example...
EOF
}

log_info()  { printf '[INFO]  %s\n' "$*"; }
log_warn()  { printf '[WARN]  %s\n' "$*" >&2; }
log_error() { printf '[ERROR] %s\n' "$*" >&2; }

read_env_value() {
  local file="$1"
  local key="$2"
  if [[ ! -f "$file" ]]; then
    return 0
  fi
  local line
  line="$(grep -E "^[[:space:]]*(export[[:space:]]+)?${key}[[:space:]]*=" "$file" | tail -n 1 || true)"
  if [[ -z "$line" ]]; then
    return 0
  fi
  local val="${line#*=}"
  val="${val#"${val%%[![:space:]]*}"}"
  if [[ "$val" =~ ^\"([^\"]*)\"([[:space:]]+#.*)?[[:space:]]*$ ]]; then
    val="${BASH_REMATCH[1]}"
  elif [[ "$val" =~ ^\'([^\']*)\'([[:space:]]+#.*)?[[:space:]]*$ ]]; then
    val="${BASH_REMATCH[1]}"
  else
    val="$(printf '%s' "$val" | sed -E 's/[[:space:]]+#.*$//; s/[[:space:]]+$//')"
  fi
  printf '%s' "$val"
}

resolve_var() {
  local key="$1"
  local fallback="${2:-}"
  local val="${!key:-}"
  if [[ -n "$val" ]]; then
    printf '%s' "$val"
    return 0
  fi
  val="$(read_env_value "$ENV_FILE" "$key")"
  if [[ -n "$val" ]]; then
    printf '%s' "$val"
    return 0
  fi
  printf '%s' "$fallback"
}

json_escape() {
  local s="$1"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  s="${s//$'\n'/\\n}"
  s="${s//$'\r'/\\r}"
  s="${s//$'\t'/\\t}"
  printf '%s' "$s"
}

sha256_generate() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$@"
  else
    log_error "Neither sha256sum nor shasum command found"
    exit 1
  fi
}

sha256_verify() {
  local sum_file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -c "$sum_file"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 -c "$sum_file"
  else
    log_error "Neither sha256sum nor shasum command found"
    exit 1
  fi
}

archive_volume_tar_gz() {
  local vol="$1"
  local dest="$2"
  local rc=0
  # Both GNU tar and BusyBox tar exit 1 when an active WAL/SST file changes mid-read;
  # exit codes >= 2 indicate fatal read/I/O failures. Always verify resulting gzip + tar headers.
  docker run --rm -v "${vol}:/src:ro" alpine:3.21 sh -c \
    'tar --warning=no-file-changed -czf - -C /src . 2>/dev/null || tar -czf - -C /src .' \
    > "$dest" || rc=$?
  if [[ "$rc" -ne 0 && "$rc" -ne 1 ]]; then
    log_error "Failed to archive volume ${vol} (tar exit code ${rc})"
    exit "$rc"
  fi
  if [[ ! -s "$dest" ]] || ! tar -tzf "$dest" >/dev/null 2>&1; then
    log_error "Volume archive ${dest} is empty or failed tar/gzip integrity verification"
    exit 1
  fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --compose-file)
      [[ $# -ge 2 ]] || { log_error "--compose-file requires an argument"; exit 1; }
      COMPOSE_FILE="$2"
      shift 2
      ;;
    --env-file)
      [[ $# -ge 2 ]] || { log_error "--env-file requires an argument"; exit 1; }
      ENV_FILE="$2"
      shift 2
      ;;
    --output-dir)
      [[ $# -ge 2 ]] || { log_error "--output-dir requires an argument"; exit 1; }
      OUTPUT_DIR="$2"
      shift 2
      ;;
    --keep)
      [[ $# -ge 2 ]] || { log_error "--keep requires an argument"; exit 1; }
      KEEP_COUNT="$2"
      shift 2
      ;;
    --age-recipient)
      [[ $# -ge 2 ]] || { log_error "--age-recipient requires an argument"; exit 1; }
      AGE_RECIPIENT="$2"
      shift 2
      ;;
    --rclone-source)
      [[ $# -ge 2 ]] || { log_error "--rclone-source requires an argument"; exit 1; }
      RCLONE_SOURCE="$2"
      shift 2
      ;;
    --include-env)
      INCLUDE_ENV=1
      shift
      ;;
    --skip-mailserver)
      SKIP_MAILSERVER=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      log_error "Unknown option: $1"
      usage >&2
      exit 1
      ;;
  esac
done

if [[ ! -f "$COMPOSE_FILE" ]]; then
  log_error "Compose file not found: $COMPOSE_FILE"
  exit 1
fi

if ! command -v docker >/dev/null 2>&1; then
  log_error "docker command not found"
  exit 1
fi

PG_USER="$(resolve_var "POSTGRES_USER" "bryfo")"
PG_DB="$(resolve_var "POSTGRES_DB" "bryfo")"
if ! [[ "$PG_USER" =~ ^[a-zA-Z0-9_]+$ ]]; then
  log_error "POSTGRES_USER must match ^[a-zA-Z0-9_]+$, got: ${PG_USER}"
  exit 1
fi
if ! [[ "$PG_DB" =~ ^[a-zA-Z0-9_]+$ ]]; then
  log_error "POSTGRES_DB must match ^[a-zA-Z0-9_]+$, got: ${PG_DB}"
  exit 1
fi

EXPLICIT_STORAGE_BACKEND="$(resolve_var "STORAGE_BACKEND" "")"
STORAGE_BACKEND_VAL="$(printf '%s' "${EXPLICIT_STORAGE_BACKEND:-local}" | tr '[:upper:]' '[:lower:]')"
if [[ -z "$AGE_RECIPIENT" ]]; then
  AGE_RECIPIENT="$(resolve_var "BACKUP_AGE_RECIPIENT" "")"
fi
if [[ -z "$RCLONE_SOURCE" ]]; then
  RCLONE_SOURCE="$(resolve_var "BACKUP_RCLONE_SOURCE" "")"
  if [[ -z "$RCLONE_SOURCE" ]]; then
    RCLONE_SOURCE="$(resolve_var "BACKUP_RCLONE_REMOTE" "")"
  fi
fi

if [[ -n "$AGE_RECIPIENT" ]] && ! command -v age >/dev/null 2>&1; then
  log_error "BACKUP_AGE_RECIPIENT / --age-recipient is set, but the age command was not found"
  exit 1
fi

if [[ -z "$OUTPUT_DIR" ]]; then
  env_backup_dir="$(resolve_var "BACKUP_DIR" "")"
  if [[ -n "$env_backup_dir" ]]; then
    if [[ "$env_backup_dir" = /* ]]; then
      OUTPUT_DIR="$env_backup_dir"
    else
      OUTPUT_DIR="${REPO_ROOT}/${env_backup_dir#./}"
    fi
  else
    OUTPUT_DIR="${REPO_ROOT}/backups"
  fi
fi

if [[ -z "$KEEP_COUNT" ]]; then
  KEEP_COUNT="$(resolve_var "BACKUP_RETENTION_COUNT" "7")"
fi

if ! [[ "$KEEP_COUNT" =~ ^[0-9]+$ ]]; then
  log_error "--keep must be a non-negative integer, got: $KEEP_COUNT"
  exit 1
fi

mkdir -p "$OUTPUT_DIR"
OUTPUT_DIR="$(cd "$OUTPUT_DIR" && pwd)"

TIMESTAMP="$(date -u +%Y%m%dT%H%M%SZ)"
STAGING_DIR="${OUTPUT_DIR}/.staging-bryfo-backup-${TIMESTAMP}-$$"
FINAL_DIR="${OUTPUT_DIR}/bryfo-backup-${TIMESTAMP}"

cleanup() {
  if [[ -n "${STAGING_DIR:-}" && -d "$STAGING_DIR" ]]; then
    rm -rf "$STAGING_DIR"
  fi
}
trap cleanup EXIT

mkdir -p "$STAGING_DIR"
chmod 700 "$STAGING_DIR"

compose_cmd=(docker compose -f "$COMPOSE_FILE")
if [[ -f "$ENV_FILE" ]]; then
  compose_cmd+=(--env-file "$ENV_FILE")
fi

find_project_volume() {
  local vol_label="$1"
  local proj="$2"
  local matched=()
  if [[ -n "$proj" ]]; then
    mapfile -t matched < <(docker volume ls --filter "label=com.docker.compose.volume=${vol_label}" --filter "label=com.docker.compose.project=${proj}" -q 2>/dev/null || true)
    if [[ "${#matched[@]}" -eq 1 ]]; then
      printf '%s' "${matched[0]}"
      return 0
    fi
  fi
  for cand_proj in bryfo deploy; do
    mapfile -t matched < <(docker volume ls --filter "label=com.docker.compose.volume=${vol_label}" --filter "label=com.docker.compose.project=${cand_proj}" -q 2>/dev/null || true)
    if [[ "${#matched[@]}" -eq 1 ]]; then
      printf '%s' "${matched[0]}"
      return 0
    fi
  done
  mapfile -t matched < <(docker volume ls --filter "label=com.docker.compose.volume=${vol_label}" -q 2>/dev/null || true)
  if [[ "${#matched[@]}" -eq 1 ]]; then
    printf '%s' "${matched[0]}"
    return 0
  fi
  return 1
}

# 1. Back up PostgreSQL (auto-detect legacy `deploy` project if default `bryfo` has no running postgres)
pg_cid="$("${compose_cmd[@]}" ps -q --status running postgres 2>/dev/null || true)"
if [[ -z "$pg_cid" && -z "$(resolve_var "COMPOSE_PROJECT_NAME" "")" ]]; then
  legacy_pg_cid="$(docker compose -p deploy -f "$COMPOSE_FILE" ps -q --status running postgres 2>/dev/null || true)"
  if [[ -n "$legacy_pg_cid" ]]; then
    compose_cmd=(docker compose -p deploy -f "$COMPOSE_FILE")
    if [[ -f "$ENV_FILE" ]]; then
      compose_cmd+=(--env-file "$ENV_FILE")
    fi
    pg_cid="$legacy_pg_cid"
  fi
fi
if [[ -z "$pg_cid" ]]; then
  log_error "postgres container is not running; start the database container before running pg_dump."
  exit 1
fi

compose_project="$(resolve_var "COMPOSE_PROJECT_NAME" "")"
if [[ -z "$compose_project" ]]; then
  compose_project="$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' "$pg_cid" 2>/dev/null || true)"
fi

# Auto-detect dynamic storage_config in system_settings when STORAGE_BACKEND is not explicitly pinned in .env
if [[ -z "$EXPLICIT_STORAGE_BACKEND" ]]; then
  db_storage_backend="$("${compose_cmd[@]}" exec -T postgres psql -tAq -U "$PG_USER" -d "$PG_DB" \
    -c "SELECT COALESCE((value_text::jsonb->>'backend'), '') FROM system_settings WHERE key = 'storage_config' LIMIT 1" 2>/dev/null | tr '[:upper:]' '[:lower:]' | tr -d '[:space:]' || true)"
  if [[ "$db_storage_backend" == "s3" || "$db_storage_backend" == "local" ]]; then
    STORAGE_BACKEND_VAL="$db_storage_backend"
  fi
fi

log_info "Starting Bryfo backup (project=${compose_project:-bryfo}, STORAGE_BACKEND=${STORAGE_BACKEND_VAL}) -> ${FINAL_DIR}"

log_info "[1/4] Exporting PostgreSQL database (${PG_DB}) ..."
"${compose_cmd[@]}" exec -T postgres pg_dump \
  -U "$PG_USER" \
  -d "$PG_DB" \
  -Fc \
  --no-owner \
  --no-privileges \
  > "${STAGING_DIR}/postgres.dump"

if [[ ! -s "${STAGING_DIR}/postgres.dump" ]]; then
  log_error "postgres.dump is empty; aborting backup"
  exit 1
fi

# 2. Back up local mail-blobs volume or S3/rclone snapshot based on STORAGE_BACKEND
payload_files=(postgres.dump)
blob_source="none"
blob_archive=""

if [[ "$STORAGE_BACKEND_VAL" == "s3" ]]; then
  if [[ -n "$RCLONE_SOURCE" ]]; then
    if ! command -v rclone >/dev/null 2>&1; then
      log_error "STORAGE_BACKEND=s3 with rclone source (${RCLONE_SOURCE}) configured, but rclone command not found"
      exit 1
    fi
    log_info "[2/4] STORAGE_BACKEND=s3 detected; exporting object storage snapshot via rclone (${RCLONE_SOURCE}) ..."
    mkdir -p "${STAGING_DIR}/s3-blobs"
    rclone copy "$RCLONE_SOURCE" "${STAGING_DIR}/s3-blobs"
    tar -czf "${STAGING_DIR}/s3-blobs.tar.gz" -C "${STAGING_DIR}/s3-blobs" .
    rm -rf "${STAGING_DIR}/s3-blobs"
    if [[ ! -s "${STAGING_DIR}/s3-blobs.tar.gz" ]]; then
      log_error "s3-blobs.tar.gz is empty; aborting backup"
      exit 1
    fi
    blob_source="rclone:${RCLONE_SOURCE}"
    blob_archive="s3-blobs.tar.gz"
    payload_files+=(s3-blobs.tar.gz)
  else
    log_info "[2/4] STORAGE_BACKEND=s3 detected; skipping empty local /data/blobs volume"
    log_warn "Note: BACKUP_RCLONE_SOURCE is not set, so S3/R2 bucket objects are not included in this archive. Ensure bucket versioning/replication is enabled or configure rclone."
    blob_source="s3-skipped"
  fi
else
  log_info "[2/4] Archiving mail-blobs volume ..."
  app_running_cid="$("${compose_cmd[@]}" ps -q --status running app || true)"
  blob_source="app-container"
  blob_archive="mail-blobs.tar.gz"

  if [[ -n "$app_running_cid" ]]; then
    rc=0
    "${compose_cmd[@]}" exec -T app sh -c \
      'tar --warning=no-file-changed -czf - -C /data/blobs . 2>/dev/null || tar -czf - -C /data/blobs .' \
      > "${STAGING_DIR}/mail-blobs.tar.gz" || rc=$?
    if [[ "$rc" -ne 0 && "$rc" -ne 1 ]]; then
      log_error "Failed to archive /data/blobs from app container (exit code ${rc})"
      exit "$rc"
    fi
  else
    app_any_cid="$("${compose_cmd[@]}" ps -aq app || true)"
    blob_volume=""
    if [[ -n "$app_any_cid" ]]; then
      blob_volume="$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/data/blobs"}}{{.Name}}{{end}}{{end}}' "$app_any_cid" || true)"
    fi
    if [[ -z "$blob_volume" ]]; then
      blob_volume="$(find_project_volume "mail-blobs" "$compose_project" || true)"
    fi
    if [[ -z "$blob_volume" ]]; then
      log_error "app container is not running and mail-blobs Docker volume could not be located for project (${compose_project:-unknown})"
      exit 1
    fi
    blob_source="volume:${blob_volume}"
    archive_volume_tar_gz "$blob_volume" "${STAGING_DIR}/mail-blobs.tar.gz"
  fi

  if [[ ! -s "${STAGING_DIR}/mail-blobs.tar.gz" ]] || ! tar -tzf "${STAGING_DIR}/mail-blobs.tar.gz" >/dev/null 2>&1; then
    log_error "mail-blobs.tar.gz is empty or failed tar/gzip verification; aborting backup"
    exit 1
  fi
  payload_files+=(mail-blobs.tar.gz)
fi

# 2b. Optionally archive Stalwart sidecar volumes (stalwart-etc & stalwart-data) when present
mailserver_included_json="false"
if [[ "$SKIP_MAILSERVER" -eq 0 ]]; then
  stalwart_etc_vol="$(find_project_volume "stalwart-etc" "$compose_project" || true)"
  stalwart_data_vol="$(find_project_volume "stalwart-data" "$compose_project" || true)"
  if [[ -n "$stalwart_etc_vol" && -n "$stalwart_data_vol" ]]; then
    log_info "Archiving optional Stalwart mailserver volumes (${stalwart_etc_vol}, ${stalwart_data_vol}) ..."
    archive_volume_tar_gz "$stalwart_etc_vol" "${STAGING_DIR}/stalwart-etc.tar.gz"
    archive_volume_tar_gz "$stalwart_data_vol" "${STAGING_DIR}/stalwart-data.tar.gz"
    payload_files+=(stalwart-etc.tar.gz stalwart-data.tar.gz)
    mailserver_included_json="true"
  fi
fi

# 3. Optionally include .env (disabled by default to avoid plaintext secret exposure)
env_included_json="false"
if [[ "$INCLUDE_ENV" -eq 1 ]]; then
  if [[ ! -f "$ENV_FILE" ]]; then
    log_error "--include-env was specified, but file not found: $ENV_FILE"
    exit 1
  fi
  log_warn "======================================================================"
  log_warn "SECURITY WARNING: --include-env enabled; ${ENV_FILE} secrets are copied into this backup!"
  if [[ -z "$AGE_RECIPIENT" ]]; then
    log_warn "Strongly consider enabling BACKUP_AGE_RECIPIENT for age encryption before uploading off-site."
  fi
  log_warn "======================================================================"
  cp "$ENV_FILE" "${STAGING_DIR}/env.backup"
  chmod 600 "${STAGING_DIR}/env.backup"
  payload_files+=(env.backup)
  env_included_json="true"
fi

# Optionally encrypt all sensitive payload files with age
files_to_hash=()
encrypted_json="none"
if [[ -n "$AGE_RECIPIENT" ]]; then
  log_info "Encrypting backup archives with age public key ..."
  for f in "${payload_files[@]}"; do
    age -r "$AGE_RECIPIENT" -o "${STAGING_DIR}/${f}.age" "${STAGING_DIR}/${f}"
    chmod 600 "${STAGING_DIR}/${f}.age"
    rm -f "${STAGING_DIR}/${f}"
    files_to_hash+=("${f}.age")
  done
  encrypted_json="age"
else
  files_to_hash=("${payload_files[@]}")
fi

files_to_hash+=(metadata.json)

git_commit="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || printf 'unknown')"

cat > "${STAGING_DIR}/metadata.json" <<EOF
{
  "format_version": 2,
  "created_at_utc": "$(json_escape "$TIMESTAMP")",
  "git_commit": "$(json_escape "$git_commit")",
  "compose_project": "$(json_escape "$compose_project")",
  "storage_backend": "$(json_escape "$STORAGE_BACKEND_VAL")",
  "postgres_db": "$(json_escape "$PG_DB")",
  "postgres_dump_format": "custom",
  "blob_source": "$(json_escape "$blob_source")",
  "blob_archive": "$(json_escape "$blob_archive")",
  "mailserver_included": ${mailserver_included_json},
  "encrypted": "$(json_escape "$encrypted_json")",
  "env_included": ${env_included_json}
}
EOF

# 4. Generate and verify SHA256SUMS
log_info "[3/4] Generating and verifying SHA256SUMS ..."
(
  cd "$STAGING_DIR"
  sha256_generate "${files_to_hash[@]}" > SHA256SUMS
  sha256_verify SHA256SUMS >/dev/null
)

mv "$STAGING_DIR" "$FINAL_DIR"
STAGING_DIR=""

# 5. Prune old backups according to retention count
if [[ "$KEEP_COUNT" -gt 0 ]]; then
  log_info "[4/4] Applying retention policy (keeping latest ${KEEP_COUNT} backups) ..."
  mapfile -t all_backups < <(find "$OUTPUT_DIR" -maxdepth 1 -mindepth 1 -type d -name 'bryfo-backup-*' | sort)
  total_backups="${#all_backups[@]}"
  if [[ "$total_backups" -gt "$KEEP_COUNT" ]]; then
    remove_count=$(( total_backups - KEEP_COUNT ))
    for (( i = 0; i < remove_count; i++ )); do
      old_dir="${all_backups[$i]}"
      log_info "Removing expired backup: ${old_dir}"
      rm -rf "$old_dir"
    done
  fi
else
  log_info "[4/4] Retention pruning disabled (--keep 0)"
fi

log_info "Backup completed: ${FINAL_DIR}"
for f in "${files_to_hash[@]}"; do
  if [[ -f "${FINAL_DIR}/${f}" ]]; then
    f_size="$(du -sh "${FINAL_DIR}/${f}" | awk '{print $1}')"
    log_info "  - ${f}: ${f_size}"
  fi
done
log_info "  - SHA256SUMS: verified (encryption=${encrypted_json}, storage=${STORAGE_BACKEND_VAL})"

if [[ "$INCLUDE_ENV" -eq 0 ]]; then
  printf '\n'
  log_warn "IMPORTANT: deploy/.env was NOT included in this archive (keeps plaintext keys separate from data)."
  log_warn "Store CREDENTIALS_ENCRYPTION_KEYS (and SESSION_SECRET) separately in a password manager or offline vault."
  log_warn "Without CREDENTIALS_ENCRYPTION_KEYS, encrypted mail credentials, TOTP seeds, and AI keys cannot be decrypted after restore!"
fi
