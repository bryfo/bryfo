#!/usr/bin/env bash
set -euo pipefail

ARCH=""
VERSION=""
APP_PATH=""
SIDECAR=""
OUT_DIR=""

usage() {
  cat <<EOF
Usage: $(basename "$0") --arch <arm64|x64|universal> --version <ver> --app-path <path-to-Bryfo.app> --sidecar <path> --out-dir <path>

Embeds the pure-Go local_lite sidecar into Bryfo.app, signs the bundle
(Developer ID when configured, otherwise ad-hoc), and creates:
  - Bryfo-<ver>-mac-<arch>.zip
  - Bryfo-<ver>-mac-<arch>.dmg

Environment variables:
  CODESIGN_IDENTITY   Optional Developer ID Application identity name
  CSC_LINK            When set together with CODESIGN_IDENTITY, enables hardened runtime + timestamp signing
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch)
      ARCH="${2:-}"
      shift 2
      ;;
    --arch=*)
      ARCH="${1#--arch=}"
      shift
      ;;
    --version)
      VERSION="${2:-}"
      shift 2
      ;;
    --version=*)
      VERSION="${1#--version=}"
      shift
      ;;
    --app-path)
      APP_PATH="${2:-}"
      shift 2
      ;;
    --app-path=*)
      APP_PATH="${1#--app-path=}"
      shift
      ;;
    --sidecar)
      SIDECAR="${2:-}"
      shift 2
      ;;
    --sidecar=*)
      SIDECAR="${1#--sidecar=}"
      shift
      ;;
    --out-dir)
      OUT_DIR="${2:-}"
      shift 2
      ;;
    --out-dir=*)
      OUT_DIR="${1#--out-dir=}"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: Unknown argument: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [[ -z "${ARCH}" || -z "${VERSION}" || -z "${APP_PATH}" || -z "${SIDECAR}" || -z "${OUT_DIR}" ]]; then
  echo "ERROR: --arch, --version, --app-path, --sidecar, and --out-dir are required." >&2
  usage >&2
  exit 1
fi

case "${ARCH}" in
  arm64|x64|universal)
    ;;
  amd64|x86_64)
    ARCH="x64"
    ;;
  *)
    echo "ERROR: Unsupported architecture '${ARCH}' (expected arm64, x64, or universal)." >&2
    exit 1
    ;;
esac

if [[ ! -d "${APP_PATH}/Contents/MacOS" ]]; then
  echo "ERROR: Invalid macOS app bundle: ${APP_PATH}" >&2
  exit 1
fi
if [[ ! -f "${SIDECAR}" ]]; then
  echo "ERROR: Missing Go sidecar binary: ${SIDECAR}" >&2
  exit 1
fi

mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"
WORK_DIR="$(mktemp -d)"
cleanup() {
  rm -rf "${WORK_DIR}"
}
trap cleanup EXIT

APP_NAME="$(basename "${APP_PATH}")"
STAGED_APP="${WORK_DIR}/${APP_NAME}"

echo "[package-macos] Copying ${APP_PATH} -> ${STAGED_APP}"
if command -v ditto >/dev/null 2>&1; then
  ditto "${APP_PATH}" "${STAGED_APP}"
else
  cp -a "${APP_PATH}" "${STAGED_APP}"
fi

# Place real sidecar binary in Contents/MacOS/bin/bryfo (primary lookup path) and
# symlink Contents/Resources/bin/bryfo to it so DesktopSidecarEngine finds either
# path without duplicating the binary inside the bundle.
mkdir -p "${STAGED_APP}/Contents/MacOS/bin" "${STAGED_APP}/Contents/Resources/bin"
cp -a "${SIDECAR}" "${STAGED_APP}/Contents/MacOS/bin/bryfo"
chmod 0755 "${STAGED_APP}/Contents/MacOS/bin/bryfo"
ln -sf "../../MacOS/bin/bryfo" "${STAGED_APP}/Contents/Resources/bin/bryfo"

INFO_PLIST="${STAGED_APP}/Contents/Info.plist"
if [[ -f "${INFO_PLIST}" && -x /usr/libexec/PlistBuddy ]]; then
  /usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString ${VERSION}" "${INFO_PLIST}" || true
  /usr/libexec/PlistBuddy -c "Set :CFBundleVersion ${VERSION}" "${INFO_PLIST}" || true
fi

if command -v codesign >/dev/null 2>&1; then
  SIGN_ID="${CODESIGN_IDENTITY:-}"
  if [[ -n "${CSC_LINK:-}" && -n "${SIGN_ID}" ]]; then
    echo "[package-macos] Signing with Developer ID identity: ${SIGN_ID}"
    codesign --force --options runtime --timestamp --sign "${SIGN_ID}" "${STAGED_APP}/Contents/MacOS/bin/bryfo"
    codesign --force --deep --options runtime --timestamp --sign "${SIGN_ID}" "${STAGED_APP}"
    codesign --verify --deep --strict "${STAGED_APP}"
  else
    echo "[package-macos] No CSC_LINK/CODESIGN_IDENTITY configured; applying ad-hoc signature."
    codesign --force --sign - "${STAGED_APP}/Contents/MacOS/bin/bryfo"
    codesign --force --deep --sign - "${STAGED_APP}"
  fi
else
  echo "[package-macos] Notice: codesign not available on this host; skipping signing."
fi

ZIP_OUT="${OUT_DIR}/Bryfo-${VERSION}-mac-${ARCH}.zip"
echo "[package-macos] Creating ${ZIP_OUT}"
if command -v ditto >/dev/null 2>&1; then
  ditto -c -k --keepParent "${STAGED_APP}" "${ZIP_OUT}"
else
  (cd "${WORK_DIR}" && zip -r -y -q "${ZIP_OUT}" "${APP_NAME}")
fi

DMG_OUT="${OUT_DIR}/Bryfo-${VERSION}-mac-${ARCH}.dmg"
if command -v hdiutil >/dev/null 2>&1; then
  DMG_STAGE="${WORK_DIR}/dmg-stage"
  mkdir -p "${DMG_STAGE}"
  ditto "${STAGED_APP}" "${DMG_STAGE}/${APP_NAME}"
  ln -s "/Applications" "${DMG_STAGE}/Applications"
  echo "[package-macos] Creating ${DMG_OUT}"
  hdiutil create \
    -volname "Bryfo ${VERSION}" \
    -srcfolder "${DMG_STAGE}" \
    -ov \
    -format UDZO \
    "${DMG_OUT}"
else
  echo "[package-macos] Notice: hdiutil not available on this host; skipping DMG."
fi

echo "[package-macos] Done. Artifacts in ${OUT_DIR}:"
ls -lh "${OUT_DIR}"
