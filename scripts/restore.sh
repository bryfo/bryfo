#!/usr/bin/env bash
# Bryfo disaster recovery script: strictly verifies SHA256SUMS before restoring PostgreSQL and
# the mail-blobs volume (or S3 snapshot). Supports age decryption, STORAGE_BACKEND=s3, Stalwart
# sidecar volume verification/restoration, authenticated Valkey FLUSHDB, non-destructive --dry-run
# preflight checks, and dynamic /readyz health polling.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

COMPOSE_FILE="${REPO_ROOT}/deploy/docker-compose.yml"
ENV_FILE="${REPO_ROOT}/deploy/.env"
BACKUP_DIR=""
DRY_RUN=0
AUTO_YES=0
SKIP_DB=0
SKIP_BLOBS=0
SKIP_MAILSERVER=0
FLUSH_VALKEY=0
AGE_KEY_FILE_ARG=""
RCLONE_TARGET=""

usage() {
  cat <<'EOF'
Usage: scripts/restore.sh [OPTIONS] <BACKUP_DIR>

Verify SHA256SUMS and restore Bryfo data from a directory created by scripts/backup.sh.
Automatically detects age-encrypted archives (requires AGE_KEY_FILE or --age-key) and S3 backups.

Options:
  --backup-dir PATH       Backup directory path (can also be passed as positional argument)
  --compose-file PATH     Path to docker-compose.yml (default: deploy/docker-compose.yml)
  --env-file PATH         Path to .env file (default: deploy/.env)
  --age-key PATH          Path to age private key file (default: AGE_KEY_FILE env or .env value)
  --rclone-target REMOTE  Target rclone remote when restoring s3-blobs.tar.gz (e.g., r2:bryfo-blobs)
  --dry-run               Verify checksums, archive headers, and environment without mutating data
  --yes                   Skip interactive RESTORE confirmation (for automated DR drills)
  --skip-db               Skip PostgreSQL restoration (restore blobs only)
  --skip-blobs            Skip mail-blobs / S3 restoration (restore PostgreSQL only)
  --skip-mailserver       Skip restoring stalwart-etc / stalwart-data sidecar archives if present
  --flush-valkey          Run Valkey FLUSHDB (with REDIS_PASSWORD/REDIS_DB) after restore to clear stale sessions/queues
  -h, --help              Show this help message

Examples:
  ./scripts/restore.sh --dry-run ./backups/bryfo-backup-20261125T020000Z
  ./scripts/restore.sh ./backups/bryfo-backup-20261125T020000Z --flush-valkey
  ./scripts/restore.sh --age-key ~/.config/age/bryfo.key ./backups/bryfo-backup-20261125T020000Z --flush-valkey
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

count_tar_entries() {
  local src="$1"
  local encrypted="$2"
  local key_file="$3"
  if [[ "$encrypted" -eq 1 ]]; then
    age -d -i "$key_file" "$src" | tar -tzf - | wc -l | tr -d ' '
  else
    tar -tzf "$src" | wc -l | tr -d ' '
  fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --backup-dir)
      [[ $# -ge 2 ]] || { log_error "--backup-dir requires an argument"; exit 1; }
      BACKUP_DIR="$2"
      shift 2
      ;;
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
    --age-key)
      [[ $# -ge 2 ]] || { log_error "--age-key requires an argument"; exit 1; }
      AGE_KEY_FILE_ARG="$2"
      shift 2
      ;;
    --rclone-target)
      [[ $# -ge 2 ]] || { log_error "--rclone-target requires an argument"; exit 1; }
      RCLONE_TARGET="$2"
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --yes)
      AUTO_YES=1
      shift
      ;;
    --skip-db)
      SKIP_DB=1
      shift
      ;;
    --skip-blobs)
      SKIP_BLOBS=1
      shift
      ;;
    --skip-mailserver)
      SKIP_MAILSERVER=1
      shift
      ;;
    --flush-valkey)
      FLUSH_VALKEY=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    -*)
      log_error "Unknown option: $1"
      usage >&2
      exit 1
      ;;
    *)
      if [[ -z "$BACKUP_DIR" ]]; then
        BACKUP_DIR="$1"
        shift
      else
        log_error "Unexpected positional argument: $1"
        usage >&2
        exit 1
      fi
      ;;
  esac
done

if [[ -z "$BACKUP_DIR" ]]; then
  log_error "Please specify a backup directory path"
  usage >&2
  exit 1
fi

if [[ ! -d "$BACKUP_DIR" ]]; then
  log_error "Backup directory does not exist: $BACKUP_DIR"
  exit 1
fi
BACKUP_DIR="$(cd "$BACKUP_DIR" && pwd)"

if [[ "$SKIP_DB" -eq 1 && "$SKIP_BLOBS" -eq 1 ]]; then
  log_error "Cannot specify both --skip-db and --skip-blobs"
  exit 1
fi

if [[ ! -f "$COMPOSE_FILE" ]]; then
  log_error "Compose file not found: $COMPOSE_FILE"
  exit 1
fi

if [[ ! -f "${BACKUP_DIR}/SHA256SUMS" ]]; then
  log_error "Backup directory is missing SHA256SUMS; refusing restore: ${BACKUP_DIR}"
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

STORAGE_BACKEND_VAL="$(resolve_var "STORAGE_BACKEND" "local" | tr '[:upper:]' '[:lower:]')"
REDIS_PASSWORD_VAL="$(resolve_var "REDIS_PASSWORD" "")"
REDIS_DB_VAL="$(resolve_var "REDIS_DB" "0")"
if ! [[ "$REDIS_DB_VAL" =~ ^[0-9]+$ ]]; then
  log_error "REDIS_DB must be a non-negative integer, got: ${REDIS_DB_VAL}"
  exit 1
fi

AGE_KEY_FILE_VAL="$AGE_KEY_FILE_ARG"
if [[ -z "$AGE_KEY_FILE_VAL" ]]; then
  AGE_KEY_FILE_VAL="$(resolve_var "AGE_KEY_FILE" "")"
fi
if [[ -z "$RCLONE_TARGET" ]]; then
  RCLONE_TARGET="$(resolve_var "BACKUP_RCLONE_SOURCE" "")"
fi

DECRYPT_DIR=""
S3_UNPACK_DIR=""
RESTORE_WORK_BASE="$(dirname "$BACKUP_DIR")"
if [[ ! -w "$RESTORE_WORK_BASE" ]]; then
  RESTORE_WORK_BASE="$BACKUP_DIR"
fi
cleanup() {
  if [[ -n "${DECRYPT_DIR:-}" && -d "$DECRYPT_DIR" ]]; then
    rm -rf "$DECRYPT_DIR"
  fi
  if [[ -n "${S3_UNPACK_DIR:-}" && -d "$S3_UNPACK_DIR" ]]; then
    rm -rf "$S3_UNPACK_DIR"
  fi
}
trap cleanup EXIT

# 1. Verify SHA256SUMS
log_info "[Preflight 1/4] Verifying SHA256SUMS ..."
(
  cd "$BACKUP_DIR"
  sha256_verify SHA256SUMS
)

# Detect age encryption and metadata flags
IS_ENCRYPTED=0
if [[ -f "${BACKUP_DIR}/postgres.dump.age" || -f "${BACKUP_DIR}/mail-blobs.tar.gz.age" || -f "${BACKUP_DIR}/s3-blobs.tar.gz.age" || -f "${BACKUP_DIR}/stalwart-etc.tar.gz.age" || -f "${BACKUP_DIR}/stalwart-data.tar.gz.age" ]]; then
  IS_ENCRYPTED=1
fi
if [[ "$IS_ENCRYPTED" -eq 1 ]]; then
  if ! command -v age >/dev/null 2>&1; then
    log_error "Age-encrypted backup detected, but age command was not found"
    exit 1
  fi
  if [[ -z "$AGE_KEY_FILE_VAL" || ! -r "$AGE_KEY_FILE_VAL" ]]; then
    log_error "Age-encrypted backup detected; provide a readable private key file via --age-key or AGE_KEY_FILE"
    exit 1
  fi
fi

BACKUP_META_STORAGE=""
BACKUP_META_MAILSERVER=""
if [[ -f "${BACKUP_DIR}/metadata.json" ]]; then
  BACKUP_META_STORAGE="$(grep -Eo '"storage_backend"[[:space:]]*:[[:space:]]*"[^"]*"' "${BACKUP_DIR}/metadata.json" | head -n 1 | sed -E 's/.*"([^"]*)"$/\1/' || true)"
  BACKUP_META_MAILSERVER="$(grep -Eo '"mailserver_included"[[:space:]]*:[[:space:]]*(true|false)' "${BACKUP_DIR}/metadata.json" | head -n 1 | sed -E 's/.*:[[:space:]]*(true|false)$/\1/' || true)"
fi
effective_storage="${BACKUP_META_STORAGE:-$STORAGE_BACKEND_VAL}"

# 2. Verify archive integrity
log_info "[Preflight 2/4] Checking archive integrity (encrypted=${IS_ENCRYPTED}, storage=${effective_storage}) ..."
db_toc_count="n/a"
DB_DUMP_SRC="${BACKUP_DIR}/postgres.dump"
if [[ "$IS_ENCRYPTED" -eq 1 ]]; then
  DB_DUMP_SRC="${BACKUP_DIR}/postgres.dump.age"
fi

if [[ "$SKIP_DB" -eq 0 ]]; then
  if [[ ! -s "$DB_DUMP_SRC" ]]; then
    log_error "Missing or empty database dump file: $DB_DUMP_SRC"
    exit 1
  fi
  if [[ "$IS_ENCRYPTED" -eq 1 ]]; then
    magic="$(age -d -i "$AGE_KEY_FILE_VAL" "$DB_DUMP_SRC" | head -c 5 || true)"
  else
    magic="$(head -c 5 "$DB_DUMP_SRC" || true)"
  fi
  if [[ "$magic" != "PGDMP" ]]; then
    log_error "postgres.dump header is not a valid pg_dump custom archive (PGDMP) or age decryption failed"
    exit 1
  fi
fi

blob_mode="local"
blob_entry_count="n/a"
BLOB_TAR_SRC="${BACKUP_DIR}/mail-blobs.tar.gz"
S3_TAR_SRC="${BACKUP_DIR}/s3-blobs.tar.gz"
STALWART_ETC_SRC="${BACKUP_DIR}/stalwart-etc.tar.gz"
STALWART_DATA_SRC="${BACKUP_DIR}/stalwart-data.tar.gz"
if [[ "$IS_ENCRYPTED" -eq 1 ]]; then
  BLOB_TAR_SRC="${BACKUP_DIR}/mail-blobs.tar.gz.age"
  S3_TAR_SRC="${BACKUP_DIR}/s3-blobs.tar.gz.age"
  STALWART_ETC_SRC="${BACKUP_DIR}/stalwart-etc.tar.gz.age"
  STALWART_DATA_SRC="${BACKUP_DIR}/stalwart-data.tar.gz.age"
fi

if [[ "$SKIP_BLOBS" -eq 0 ]]; then
  if [[ "$effective_storage" == "s3" ]] && [[ ! -f "$BLOB_TAR_SRC" ]]; then
    if [[ -s "$S3_TAR_SRC" ]]; then
      blob_mode="s3-rclone"
      blob_entry_count="$(count_tar_entries "$S3_TAR_SRC" "$IS_ENCRYPTED" "$AGE_KEY_FILE_VAL")"
    else
      blob_mode="s3-skipped"
      log_info "STORAGE_BACKEND=s3 without local mail-blobs archive; local /data/blobs restore will be skipped"
    fi
  else
    if [[ ! -s "$BLOB_TAR_SRC" ]]; then
      log_error "Missing or empty mail-blobs archive: $BLOB_TAR_SRC"
      exit 1
    fi
    blob_entry_count="$(count_tar_entries "$BLOB_TAR_SRC" "$IS_ENCRYPTED" "$AGE_KEY_FILE_VAL")"
  fi
else
  blob_mode="skipped"
fi

mailserver_mode="none"
stalwart_etc_count="n/a"
stalwart_data_count="n/a"
COMPOSE_DIR="$(cd "$(dirname "$COMPOSE_FILE")" && pwd)"
MAILSERVER_COMPOSE_FILE="${COMPOSE_DIR}/docker-compose.mailserver.yml"
if [[ ! -f "$MAILSERVER_COMPOSE_FILE" ]]; then
  MAILSERVER_COMPOSE_FILE="${REPO_ROOT}/deploy/docker-compose.mailserver.yml"
fi

if [[ "$SKIP_MAILSERVER" -eq 1 ]]; then
  mailserver_mode="skipped"
elif [[ "$BACKUP_META_MAILSERVER" == "true" || -f "$STALWART_ETC_SRC" || -f "$STALWART_DATA_SRC" ]]; then
  if [[ ! -s "$STALWART_ETC_SRC" || ! -s "$STALWART_DATA_SRC" ]]; then
    log_error "Incomplete Stalwart mailserver backup (expected both $(basename "$STALWART_ETC_SRC") and $(basename "$STALWART_DATA_SRC") when mailserver_included=${BACKUP_META_MAILSERVER:-auto}); pass --skip-mailserver to ignore"
    exit 1
  fi
  stalwart_etc_count="$(count_tar_entries "$STALWART_ETC_SRC" "$IS_ENCRYPTED" "$AGE_KEY_FILE_VAL")"
  stalwart_data_count="$(count_tar_entries "$STALWART_DATA_SRC" "$IS_ENCRYPTED" "$AGE_KEY_FILE_VAL")"
  if [[ ! -f "$MAILSERVER_COMPOSE_FILE" ]]; then
    if [[ "$DRY_RUN" -eq 1 ]]; then
      log_warn "Stalwart archives verified, but ${MAILSERVER_COMPOSE_FILE} was not found locally"
    else
      log_error "Stalwart backup archives present, but ${MAILSERVER_COMPOSE_FILE} was not found; pass --skip-mailserver or restore overlay file"
      exit 1
    fi
  fi
  mailserver_mode="restore"
fi

# 3. Check .env and encryption key ring presence
log_info "[Preflight 3/4] Checking environment configuration and key ring ..."
if [[ ! -f "$ENV_FILE" ]]; then
  log_warn "${ENV_FILE} not found; make sure your .env contains the original CREDENTIALS_ENCRYPTION_KEYS."
else
  enc_keys="$(read_env_value "$ENV_FILE" "CREDENTIALS_ENCRYPTION_KEYS")"
  if [[ -z "$enc_keys" || "$enc_keys" == *"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="* ]]; then
    log_warn "CREDENTIALS_ENCRYPTION_KEYS in ${ENV_FILE} is empty or still set to the placeholder example!"
    log_warn "When restoring on a new host, you must restore the original CREDENTIALS_ENCRYPTION_KEYS or encrypted secrets cannot be decrypted."
  else
    log_info "CREDENTIALS_ENCRYPTION_KEYS detected in ${ENV_FILE}."
  fi
fi

# 4. Check Docker Compose target environment and verify pg_restore TOC
log_info "[Preflight 4/4] Checking Docker Compose target environment ..."
compose_cmd=(docker compose -f "$COMPOSE_FILE")
if [[ -f "$ENV_FILE" ]]; then
  compose_cmd+=(--env-file "$ENV_FILE")
fi
if command -v docker >/dev/null 2>&1 && [[ -z "$(resolve_var "COMPOSE_PROJECT_NAME" "")" ]]; then
  if [[ -z "$("${compose_cmd[@]}" ps -q postgres 2>/dev/null || true)" ]] && [[ -n "$(docker compose -p deploy -f "$COMPOSE_FILE" ps -q postgres 2>/dev/null || true)" ]]; then
    compose_cmd=(docker compose -p deploy -f "$COMPOSE_FILE")
    if [[ -f "$ENV_FILE" ]]; then
      compose_cmd+=(--env-file "$ENV_FILE")
    fi
  fi
fi

docker_ok=0
if command -v docker >/dev/null 2>&1; then
  docker_ok=1
  if [[ "$SKIP_DB" -eq 0 ]]; then
    pg_cid="$("${compose_cmd[@]}" ps -q --status running postgres 2>/dev/null || true)"
    if [[ -n "$pg_cid" ]]; then
      if [[ "$IS_ENCRYPTED" -eq 1 ]]; then
        toc_out="$(age -d -i "$AGE_KEY_FILE_VAL" "$DB_DUMP_SRC" | "${compose_cmd[@]}" exec -T postgres pg_restore --list 2>/dev/null || true)"
      else
        toc_out="$("${compose_cmd[@]}" exec -T postgres pg_restore --list < "$DB_DUMP_SRC" 2>/dev/null || true)"
      fi
      if [[ -n "$toc_out" ]]; then
        db_toc_count="$(printf '%s\n' "$toc_out" | grep -cvE '^[[:space:]]*(;|$)' || true)"
      else
        log_error "pg_restore --list inside postgres container failed; postgres.dump may be corrupted"
        exit 1
      fi
    elif command -v pg_restore >/dev/null 2>&1 && [[ "$IS_ENCRYPTED" -eq 0 ]]; then
      if toc_out="$(pg_restore --list "$DB_DUMP_SRC" 2>/dev/null)"; then
        db_toc_count="$(printf '%s\n' "$toc_out" | grep -cvE '^[[:space:]]*(;|$)' || true)"
      else
        log_warn "Host pg_restore could not parse TOC (possible version mismatch vs PG17 container); PGDMP magic and SHA-256 checks passed."
      fi
    fi
  fi
else
  if [[ "$DRY_RUN" -eq 0 ]]; then
    log_error "docker command not found; cannot execute restore"
    exit 1
  fi
  log_warn "docker command not found (skipping container checks in --dry-run mode)"
fi

if [[ "$DRY_RUN" -eq 1 ]]; then
  printf '\n'
  log_info "================ DRY-RUN PASSED (no data modified) ================"
  log_info "Backup Dir      : ${BACKUP_DIR}"
  log_info "Compose File    : ${COMPOSE_FILE}"
  log_info "Env File        : ${ENV_FILE}"
  log_info "Encryption      : $([[ "$IS_ENCRYPTED" -eq 1 ]] && echo "age (${AGE_KEY_FILE_VAL})" || echo 'none')"
  log_info "SHA256SUMS      : PASS"
  if [[ "$SKIP_DB" -eq 0 ]]; then
    log_info "PostgreSQL      : Will drop & recreate '${PG_DB}' (pg_dump TOC entries: ${db_toc_count})"
  else
    log_info "PostgreSQL      : Skipped (--skip-db)"
  fi
  case "$blob_mode" in
    local)
      log_info "Blob Storage    : Will clear & restore /data/blobs (archive entries: ${blob_entry_count})"
      ;;
    s3-rclone)
      log_info "Blob Storage    : S3 snapshot archive s3-blobs.tar.gz (entries: ${blob_entry_count}, target: ${RCLONE_TARGET:-not set via --rclone-target})"
      ;;
    s3-skipped)
      log_info "Blob Storage    : S3 mode skips local /data/blobs (managed via bucket policy/independent snapshot)"
      ;;
    skipped)
      log_info "Blob Storage    : Skipped (--skip-blobs)"
      ;;
  esac
  case "$mailserver_mode" in
    restore)
      log_info "Mailserver      : Will clear & restore stalwart-etc (${stalwart_etc_count} entries) + stalwart-data (${stalwart_data_count} entries)"
      ;;
    skipped)
      log_info "Mailserver      : Skipped (--skip-mailserver)"
      ;;
    none)
      log_info "Mailserver      : Not included in backup"
      ;;
  esac
  log_info "Valkey Flush    : $([[ "$FLUSH_VALKEY" -eq 1 ]] && echo "yes (--flush-valkey, DB=${REDIS_DB_VAL}, auth=$([[ -n "$REDIS_PASSWORD_VAL" ]] && echo 'yes' || echo 'no'))" || echo 'no')"
  log_info "Docker Status   : $([[ "$docker_ok" -eq 1 ]] && echo 'available' || echo 'unavailable')"
  log_info "==================================================================="
  exit 0
fi

# Interactive confirmation for destructive restore
if [[ "$AUTO_YES" -ne 1 ]]; then
  printf '\n'
  log_warn "WARNING: Existing data in the target environment will be OVERWRITTEN. This cannot be undone!"
  log_warn "  - Backup Source : ${BACKUP_DIR}"
  log_warn "  - Compose File  : ${COMPOSE_FILE}"
  log_warn "  - PostgreSQL    : $([[ "$SKIP_DB" -eq 0 ]] && echo "Drop and recreate database ${PG_DB}" || echo 'skipped')"
  log_warn "  - Blobs         : ${blob_mode}"
  log_warn "  - Mailserver    : ${mailserver_mode}"
  printf 'Type uppercase RESTORE to proceed: '
  read -r confirm
  if [[ "$confirm" != "RESTORE" ]]; then
    log_info "Restore cancelled by user; no changes were made."
    exit 1
  fi
fi

# Decrypt age-encrypted archives into a restricted temporary directory on disk (never /tmp tmpfs)
DB_RESTORE_FILE="$DB_DUMP_SRC"
BLOB_RESTORE_FILE="$BLOB_TAR_SRC"
S3_RESTORE_FILE="$S3_TAR_SRC"
STALWART_ETC_RESTORE="$STALWART_ETC_SRC"
STALWART_DATA_RESTORE="$STALWART_DATA_SRC"
if [[ "$IS_ENCRYPTED" -eq 1 ]]; then
  DECRYPT_DIR="$(mktemp -d "${RESTORE_WORK_BASE}/.bryfo-restore-dec-XXXXXX")"
  chmod 700 "$DECRYPT_DIR"
  log_info "Decrypting age backup archives into restricted on-disk directory ..."
  if [[ "$SKIP_DB" -eq 0 ]]; then
    age -d -i "$AGE_KEY_FILE_VAL" -o "${DECRYPT_DIR}/postgres.dump" "$DB_DUMP_SRC"
    DB_RESTORE_FILE="${DECRYPT_DIR}/postgres.dump"
  fi
  if [[ "$blob_mode" == "local" ]]; then
    age -d -i "$AGE_KEY_FILE_VAL" -o "${DECRYPT_DIR}/mail-blobs.tar.gz" "$BLOB_TAR_SRC"
    BLOB_RESTORE_FILE="${DECRYPT_DIR}/mail-blobs.tar.gz"
  elif [[ "$blob_mode" == "s3-rclone" ]]; then
    age -d -i "$AGE_KEY_FILE_VAL" -o "${DECRYPT_DIR}/s3-blobs.tar.gz" "$S3_TAR_SRC"
    S3_RESTORE_FILE="${DECRYPT_DIR}/s3-blobs.tar.gz"
  fi
  if [[ "$mailserver_mode" == "restore" ]]; then
    age -d -i "$AGE_KEY_FILE_VAL" -o "${DECRYPT_DIR}/stalwart-etc.tar.gz" "$STALWART_ETC_SRC"
    age -d -i "$AGE_KEY_FILE_VAL" -o "${DECRYPT_DIR}/stalwart-data.tar.gz" "$STALWART_DATA_SRC"
    STALWART_ETC_RESTORE="${DECRYPT_DIR}/stalwart-etc.tar.gz"
    STALWART_DATA_RESTORE="${DECRYPT_DIR}/stalwart-data.tar.gz"
  fi
fi

# Step 1: Stop app container to prevent concurrent writes during restore
log_info "[Restore 1/5] Stopping app container to prevent concurrent writes ..."
"${compose_cmd[@]}" stop app >/dev/null 2>&1 || true

# Step 2: Restore PostgreSQL
if [[ "$SKIP_DB" -eq 0 ]]; then
  log_info "[Restore 2/5] Ensuring postgres container is running and healthy ..."
  "${compose_cmd[@]}" up -d postgres
  ready=0
  for _ in $(seq 1 30); do
    if "${compose_cmd[@]}" exec -T postgres pg_isready -U "$PG_USER" -d postgres >/dev/null 2>&1; then
      ready=1
      break
    fi
    sleep 1
  done
  if [[ "$ready" -ne 1 ]]; then
    log_error "postgres container did not become ready within 30 seconds; aborting restore"
    exit 1
  fi

  log_info "Terminating active connections to ${PG_DB} and recreating clean database ..."
  "${compose_cmd[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 -U "$PG_USER" -d postgres <<SQL
SELECT pg_terminate_backend(pid)
FROM pg_stat_activity
WHERE datname = '${PG_DB}' AND pid <> pg_backend_pid();
DROP DATABASE IF EXISTS "${PG_DB}";
CREATE DATABASE "${PG_DB}" OWNER "${PG_USER}";
SQL

  log_info "Running pg_restore ..."
  "${compose_cmd[@]}" exec -T postgres pg_restore \
    --no-owner \
    --no-privileges \
    --exit-on-error \
    -U "$PG_USER" \
    -d "$PG_DB" \
    < "$DB_RESTORE_FILE"
else
  log_info "[Restore 2/5] Skipped PostgreSQL restore (--skip-db)"
fi

# Step 3: Restore mail-blobs volume or S3 snapshot
case "$blob_mode" in
  local)
    log_info "[Restore 3/5] Clearing and restoring mail-blobs volume (/data/blobs) ..."
    "${compose_cmd[@]}" run --rm --no-deps -T --entrypoint sh app \
      -c 'find /data/blobs -mindepth 1 -delete && tar -xzf - -C /data/blobs' \
      < "$BLOB_RESTORE_FILE"
    ;;
  s3-rclone)
    if [[ -n "$RCLONE_TARGET" ]] && command -v rclone >/dev/null 2>&1; then
      log_info "[Restore 3/5] Restoring S3 object snapshot via rclone to ${RCLONE_TARGET} ..."
      S3_UNPACK_DIR="$(mktemp -d "${RESTORE_WORK_BASE}/.bryfo-restore-s3-XXXXXX")"
      tar -xzf "$S3_RESTORE_FILE" -C "$S3_UNPACK_DIR"
      rclone copy "$S3_UNPACK_DIR" "$RCLONE_TARGET"
      rm -rf "$S3_UNPACK_DIR"
      S3_UNPACK_DIR=""
    else
      log_warn "[Restore 3/5] Archive contains s3-blobs.tar.gz, but --rclone-target was not provided or rclone is missing; unpack and upload to your S3/R2 bucket manually."
    fi
    ;;
  s3-skipped)
    log_info "[Restore 3/5] STORAGE_BACKEND=s3; skipped local /data/blobs restore"
    ;;
  skipped)
    log_info "[Restore 3/5] Skipped blob restore (--skip-blobs)"
    ;;
esac

if [[ "$mailserver_mode" == "restore" ]]; then
  log_info "[Restore 3b/5] Restoring Stalwart sidecar volumes (stalwart-etc & stalwart-data) ..."
  ms_compose=("${compose_cmd[@]}" -f "$MAILSERVER_COMPOSE_FILE")
  "${ms_compose[@]}" stop stalwart >/dev/null 2>&1 || true
  "${ms_compose[@]}" run --rm --no-deps -T --entrypoint sh stalwart \
    -c 'find /etc/stalwart -mindepth 1 -delete && tar -xzf - -C /etc/stalwart' < "$STALWART_ETC_RESTORE"
  "${ms_compose[@]}" run --rm --no-deps -T --entrypoint sh stalwart \
    -c 'find /var/lib/stalwart -mindepth 1 -delete && tar -xzf - -C /var/lib/stalwart' < "$STALWART_DATA_RESTORE"
  "${ms_compose[@]}" up -d stalwart
fi

# Step 4: Optionally flush stale Valkey state (with REDIS_PASSWORD and REDIS_DB)
if [[ "$FLUSH_VALKEY" -eq 1 ]]; then
  log_info "[Restore 4/5] Flushing stale Valkey cache and queues (DB=${REDIS_DB_VAL}, FLUSHDB) ..."
  "${compose_cmd[@]}" up -d valkey
  valkey_exec_args=(-T)
  if [[ -n "$REDIS_PASSWORD_VAL" ]]; then
    valkey_exec_args+=(-e "REDISCLI_AUTH=${REDIS_PASSWORD_VAL}")
  fi
  "${compose_cmd[@]}" exec "${valkey_exec_args[@]}" valkey valkey-cli -n "$REDIS_DB_VAL" FLUSHDB >/dev/null
else
  log_info "[Restore 4/5] Skipped Valkey flush (pass --flush-valkey to clear old sessions/queues)"
fi

# Step 5: Start app and poll /readyz using dynamic LISTEN_ADDR port
log_info "[Restore 5/5] Starting app and waiting for /readyz ..."
"${compose_cmd[@]}" up -d app

healthy=0
for _ in $(seq 1 30); do
  if "${compose_cmd[@]}" exec -T app sh -c 'addr="${LISTEN_ADDR:-:8080}"; port="${addr##*:}"; wget -qO- "http://127.0.0.1:${port:-8080}/readyz" >/dev/null' >/dev/null 2>&1; then
    healthy=1
    break
  fi
  sleep 1
done

if [[ "$healthy" -eq 1 ]]; then
  log_info "Restore complete: Bryfo app readiness check (/readyz) passed!"
else
  log_warn "Data restored and app started, but /readyz did not pass within 30s; inspect 'docker compose -f ${COMPOSE_FILE} logs --tail=100 app'."
fi
