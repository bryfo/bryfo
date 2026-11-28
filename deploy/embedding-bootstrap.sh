#!/usr/bin/env bash
# Download and validate the INT8 ONNX bundle for BAAI/bge-m3 (568 MB, 1024-dim multilingual)
# compatible with Hugging Face Text Embeddings Inference (TEI) CPU ONNX backend.
#
# Optional environment pins for reproducible air-gapped / supply-chain-pinned builds:
#   HF_XENOVA_REV=<git-commit-sha>       (default: main)
#   HF_BAAI_REV=<git-commit-sha>         (default: main)
#   BGE_M3_ONNX_SHA256=<64-hex-sha256>   (verified against onnx/model.onnx when set)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
DEST="${1:-${REPO_ROOT}/embedding-models/bge-m3-int8}"

for cmd in curl python3; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "Error: required command '$cmd' was not found in PATH." >&2
    exit 1
  fi
done

mkdir -p "${DEST}/onnx" "${DEST}/1_Pooling"

HF_XENOVA_REV="${HF_XENOVA_REV:-main}"
HF_BAAI_REV="${HF_BAAI_REV:-main}"
MIN_ONNX_BYTES=104857600 # 100 MiB guard against truncated downloads or Git LFS pointer text files

cleanup_tmp() {
  rm -f "${DEST}"/*.tmp "${DEST}/onnx"/*.tmp "${DEST}/1_Pooling"/*.tmp 2>/dev/null || true
}
trap cleanup_tmp EXIT

sha256_file() {
  local f="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$f" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$f" | awk '{print $1}'
  else
    python3 -c 'import hashlib,sys
h = hashlib.sha256()
with open(sys.argv[1], "rb") as fp:
    for chunk in iter(lambda: fp.read(1048576), b""):
        h.update(chunk)
print(h.hexdigest())' "$f"
  fi
}

validate_json_file() {
  local f="$1"
  python3 -c '
import json, sys
with open(sys.argv[1], "r", encoding="utf-8") as fp:
    data = json.load(fp)
if not isinstance(data, dict) or not data:
    raise SystemExit("JSON root must be a non-empty object")
' "$f"
}

validate_onnx_file() {
  local f="$1"
  local expected_sha="${2:-}"
  python3 -c '
import os, sys
path = sys.argv[1]
min_bytes = int(sys.argv[2])
size = os.path.getsize(path)
if size < min_bytes:
    raise SystemExit(f"ONNX file {path} is too small ({size} bytes < {min_bytes}); possible truncated download or LFS pointer")
with open(path, "rb") as fp:
    head = fp.read(64)
if head.startswith(b"version https://git-lfs.github.com") or head.lstrip().startswith(b"<"):
    raise SystemExit(f"ONNX file {path} contains text/HTML instead of binary protobuf model weights")
' "$f" "$MIN_ONNX_BYTES"

  if [ -n "$expected_sha" ]; then
    local actual_sha
    actual_sha="$(sha256_file "$f")"
    if [ "${actual_sha,,}" != "${expected_sha,,}" ]; then
      echo "Error: SHA-256 mismatch for ${f}: expected ${expected_sha}, got ${actual_sha}" >&2
      rm -f "$f"
      exit 1
    fi
  fi
}

download_if_missing() {
  local url="$1"
  local out="$2"
  local kind="$3"
  local expected_sha="${4:-}"

  if [ -s "${out}" ]; then
    if [ "$kind" = "json" ]; then
      validate_json_file "${out}"
    else
      validate_onnx_file "${out}" "${expected_sha}"
    fi
    echo "verified present: ${out}"
    return 0
  fi

  echo "downloading: ${url} -> ${out}"
  curl -fsSL --retry 3 --retry-delay 2 -o "${out}.tmp" "${url}"
  if [ "$kind" = "json" ]; then
    validate_json_file "${out}.tmp"
  else
    validate_onnx_file "${out}.tmp" "${expected_sha}"
  fi
  mv -f "${out}.tmp" "${out}"
}

XENOVA_BASE="https://huggingface.co/Xenova/bge-m3/resolve/${HF_XENOVA_REV}"
BAAI_BASE="https://huggingface.co/BAAI/bge-m3/resolve/${HF_BAAI_REV}"

download_if_missing "${XENOVA_BASE}/config.json" "${DEST}/config.json" "json"
download_if_missing "${XENOVA_BASE}/tokenizer.json" "${DEST}/tokenizer.json" "json"
download_if_missing "${XENOVA_BASE}/tokenizer_config.json" "${DEST}/tokenizer_config.json" "json"
download_if_missing "${XENOVA_BASE}/special_tokens_map.json" "${DEST}/special_tokens_map.json" "json"
download_if_missing "${XENOVA_BASE}/onnx/model_int8.onnx" "${DEST}/onnx/model.onnx" "onnx" "${BGE_M3_ONNX_SHA256:-}"
download_if_missing "${BAAI_BASE}/1_Pooling/config.json" "${DEST}/1_Pooling/config.json" "json"

(
  cd "${DEST}"
  for rel in config.json tokenizer.json tokenizer_config.json special_tokens_map.json 1_Pooling/config.json onnx/model.onnx; do
    printf '%s  %s\n' "$(sha256_file "$rel")" "$rel"
  done > SHA256SUMS
)

echo "bge-m3 INT8 ONNX bundle verified and ready in ${DEST} (checksums recorded in ${DEST}/SHA256SUMS)"
