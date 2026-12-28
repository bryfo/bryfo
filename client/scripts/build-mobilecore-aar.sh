#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLIENT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${CLIENT_DIR}/.." && pwd)"
BACKEND_DIR="${REPO_ROOT}/backend"
OUT_AAR="${CLIENT_DIR}/android/app/libs/mobilecore.aar"

ABIS="arm64,amd64"
ANDROID_API="26"

usage() {
  cat <<EOF
Usage: $(basename "$0") [options]

Builds the embedded Go/SQLite mobilecore.aar in pure API mode (no web/dist bundle)
for the Bryfo Flutter Android client.

Options:
  --abis=<list>       Comma-separated Android ABIs (default: arm64,amd64; e.g. --abis=arm64)
  --androidapi=<api>  Android API level for gomobile bind (default: 26)
  -h, --help          Show this help message
EOF
}

for arg in "$@"; do
  case "$arg" in
    --abis=*)
      ABIS="${arg#--abis=}"
      ;;
    --androidapi=*)
      ANDROID_API="${arg#--androidapi=}"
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

# Auto-detect JDK 17/21 (JAVA_HOME / javac) if not already on PATH.
if ! command -v javac >/dev/null 2>&1; then
  if [[ -n "${JAVA_HOME:-}" && -x "${JAVA_HOME}/bin/javac" ]]; then
    export PATH="${JAVA_HOME}/bin:${PATH}"
  else
    for candidate in \
      /usr/lib/jvm/java-17-openjdk \
      /usr/lib/jvm/java-21-openjdk \
      "${HOME}"/.gradle/jdks/eclipse_adoptium-21-* \
      "${HOME}"/.gradle/jdks/eclipse_adoptium-17-* \
      "${HOME}"/.gradle/jdks/*-21-* \
      "${HOME}"/.gradle/jdks/*-17-* \
      /opt/android-studio/jbr \
      "${HOME}/.local/share/JetBrains/Toolbox/apps/android-studio/jbr" \
      /usr/lib/jvm/java-*-openjdk; do
      if [[ -x "${candidate}/bin/javac" ]]; then
        export JAVA_HOME="${candidate}"
        export PATH="${JAVA_HOME}/bin:${PATH}"
        break
      fi
    done
  fi
fi

if ! command -v javac >/dev/null 2>&1; then
  echo "Error: javac not found in PATH and no JDK with bin/javac was detected." >&2
  exit 1
fi

# Auto-detect ANDROID_HOME and newest installed NDK if unset.
if [[ -z "${ANDROID_HOME:-}" ]]; then
  if [[ -n "${ANDROID_SDK_ROOT:-}" ]]; then
    ANDROID_HOME="${ANDROID_SDK_ROOT}"
  elif [[ -d "${HOME}/Android/Sdk" ]]; then
    ANDROID_HOME="${HOME}/Android/Sdk"
  fi
fi

if [[ -z "${ANDROID_HOME:-}" || ! -d "${ANDROID_HOME}" ]]; then
  echo "Error: ANDROID_HOME is not set and \$HOME/Android/Sdk does not exist." >&2
  exit 1
fi
export ANDROID_HOME
export ANDROID_SDK_ROOT="${ANDROID_HOME}"

if [[ -z "${ANDROID_NDK_HOME:-}" ]]; then
  if [[ -d "${ANDROID_HOME}/ndk" ]]; then
    NEWEST_NDK="$(ls -1d "${ANDROID_HOME}"/ndk/*/ 2>/dev/null | sort -V | tail -n 1 || true)"
    NEWEST_NDK="${NEWEST_NDK%/}"
    if [[ -n "${NEWEST_NDK}" && -d "${NEWEST_NDK}" ]]; then
      ANDROID_NDK_HOME="${NEWEST_NDK}"
    fi
  fi
fi

if [[ -z "${ANDROID_NDK_HOME:-}" || ! -d "${ANDROID_NDK_HOME}" ]]; then
  echo "Error: ANDROID_NDK_HOME could not be detected under ${ANDROID_HOME}/ndk/." >&2
  exit 1
fi
export ANDROID_NDK_HOME

# Build gomobile -target string from comma-separated ABI list.
TARGETS=""
IFS=',' read -r -a ABI_ARR <<< "${ABIS}"
for abi in "${ABI_ARR[@]}"; do
  abi="$(echo "$abi" | tr -d '[:space:]')"
  [[ -z "$abi" ]] && continue
  case "$abi" in
    arm64|arm64-v8a) t="android/arm64" ;;
    amd64|x86_64)    t="android/amd64" ;;
    arm|armeabi-v7a) t="android/arm" ;;
    386|x86)         t="android/386" ;;
    *)
      echo "Error: unsupported ABI '${abi}' (expected arm64, amd64, arm, or 386)" >&2
      exit 1
      ;;
  esac
  if [[ -z "$TARGETS" ]]; then
    TARGETS="$t"
  else
    TARGETS="${TARGETS},${t}"
  fi
done

if [[ -z "$TARGETS" ]]; then
  echo "Error: no valid target ABIs specified." >&2
  exit 1
fi

mkdir -p "$(dirname "${OUT_AAR}")"

echo "==> Building mobilecore.aar (pure API mode, no web/dist)"
echo "    JAVA_HOME        = ${JAVA_HOME:-$(dirname "$(dirname "$(command -v javac)")")}"
echo "    ANDROID_HOME     = ${ANDROID_HOME}"
echo "    ANDROID_NDK_HOME = ${ANDROID_NDK_HOME}"
echo "    ANDROID_API      = ${ANDROID_API}"
echo "    TARGETS          = ${TARGETS}"
echo "    OUT_AAR          = ${OUT_AAR}"

export CGO_CFLAGS="${CGO_CFLAGS:+${CGO_CFLAGS} }-Os -ffunction-sections -fdata-sections -DSQLITE_ENABLE_FTS5"

cd "${BACKEND_DIR}"
gomobile bind -v \
  -trimpath \
  -tags "sqlite_fts5 mobile local_lite" \
  -ldflags="-s -w" \
  -androidapi "${ANDROID_API}" \
  -target="${TARGETS}" \
  -o "${OUT_AAR}" \
  ./pkg/mobilecore

echo "==> Built ${OUT_AAR} ($(du -h "${OUT_AAR}" | awk '{print $1}'))"
