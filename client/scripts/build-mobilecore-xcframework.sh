#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLIENT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${CLIENT_DIR}/.." && pwd)"
BACKEND_DIR="${REPO_ROOT}/backend"
OUT_XCFRAMEWORK="${CLIENT_DIR}/ios/Frameworks/Mobilecore.xcframework"

IOS_VERSION="15.0"
TARGET="ios"

usage() {
  cat <<EOF
Usage: $(basename "$0") [options]

Builds the embedded Go/SQLite Mobilecore.xcframework in pure API mode
for the Bryfo Flutter iOS client (requires macOS with Xcode CLI tools).

Options:
  --iosversion=<ver>  Minimum iOS deployment version (default: 15.0)
  --target=<target>   gomobile target (default: ios; e.g. ios/arm64,iossimulator/arm64)
  -h, --help          Show this help message
EOF
}

for arg in "$@"; do
  case "$arg" in
    --iosversion=*)
      IOS_VERSION="${arg#--iosversion=}"
      ;;
    --target=*)
      TARGET="${arg#--target=}"
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Error: unknown option: $arg" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "Error: Mobilecore.xcframework can only be built on macOS with Xcode installed." >&2
  exit 1
fi

# Ensure GOPATH/bin and $HOME/go/bin are on PATH for gomobile/gobind.
if command -v go >/dev/null 2>&1; then
  GO_BIN="$(go env GOPATH 2>/dev/null || true)/bin"
  if [[ -n "$GO_BIN" && -d "$GO_BIN" ]]; then
    export PATH="${GO_BIN}:${PATH}"
  fi
fi
if [[ -d "${HOME}/go/bin" ]]; then
  export PATH="${HOME}/go/bin:${PATH}"
fi

if ! command -v gomobile >/dev/null 2>&1; then
  echo "Error: gomobile not found in PATH (checked \$HOME/go/bin). Install via:" >&2
  echo "  go install golang.org/x/mobile/cmd/gomobile@latest && gomobile init" >&2
  exit 1
fi

mkdir -p "$(dirname "${OUT_XCFRAMEWORK}")"
rm -rf "${OUT_XCFRAMEWORK}"

echo "==> Building Mobilecore.xcframework (pure API mode)"
echo "    IOS_VERSION     = ${IOS_VERSION}"
echo "    TARGET          = ${TARGET}"
echo "    OUT_XCFRAMEWORK = ${OUT_XCFRAMEWORK}"

export CGO_CFLAGS="${CGO_CFLAGS:+${CGO_CFLAGS} }-Os -ffunction-sections -fdata-sections -DSQLITE_ENABLE_FTS5"

cd "${BACKEND_DIR}"
gomobile bind -v \
  -trimpath \
  -tags "sqlite_fts5 mobile local_lite" \
  -ldflags="-s -w" \
  -iosversion "${IOS_VERSION}" \
  -target="${TARGET}" \
  -o "${OUT_XCFRAMEWORK}" \
  ./pkg/mobilecore

echo "==> Built ${OUT_XCFRAMEWORK} ($(du -sh "${OUT_XCFRAMEWORK}" | awk '{print $1}'))"
