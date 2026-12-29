#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLIENT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

ARCH=""
VERSION=""
BUNDLE_DIR=""
SIDECAR=""
OUT_DIR=""
SKIP_APPIMAGE=0
SKIP_DEB=0
APPIMAGETOOL_BIN=""

ICON_SIZES=(16x16 24x24 32x32 48x48 64x64 128x128 256x256 512x512)

usage() {
  cat <<EOF
Usage: $(basename "$0") --arch <x64|arm64> --version <ver> --bundle-dir <path> --sidecar <path> --out-dir <path> [options]

Packages a Flutter Linux release bundle and pure-Go local_lite sidecar into:
  - Bryfo-<ver>-linux-<arch>.tar.gz
  - Bryfo-<ver>-linux-<deb_arch>.deb          (when dpkg-deb is available)
  - Bryfo-<ver>-linux-<appimage_arch>.AppImage (gzip-compressed, when appimagetool is available)

Options:
  --arch <x64|arm64>       Target architecture
  --version <ver>          Application version (e.g. 0.4.0)
  --bundle-dir <path>      Flutter build/linux/<arch>/release/bundle directory
  --sidecar <path>         Path to compiled Go local_lite bryfo sidecar binary
  --out-dir <path>         Output directory for release artifacts
  --appimagetool <path>    Explicit path to appimagetool binary
  --skip-appimage          Skip AppImage creation
  --skip-deb               Skip Debian (.deb) package creation
  -h, --help               Show this help message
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
    --bundle-dir)
      BUNDLE_DIR="${2:-}"
      shift 2
      ;;
    --bundle-dir=*)
      BUNDLE_DIR="${1#--bundle-dir=}"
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
    --appimagetool)
      APPIMAGETOOL_BIN="${2:-}"
      shift 2
      ;;
    --appimagetool=*)
      APPIMAGETOOL_BIN="${1#--appimagetool=}"
      shift
      ;;
    --skip-appimage)
      SKIP_APPIMAGE=1
      shift
      ;;
    --skip-deb)
      SKIP_DEB=1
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

if [[ -z "${ARCH}" || -z "${VERSION}" || -z "${BUNDLE_DIR}" || -z "${SIDECAR}" || -z "${OUT_DIR}" ]]; then
  echo "ERROR: --arch, --version, --bundle-dir, --sidecar, and --out-dir are required." >&2
  usage >&2
  exit 1
fi

case "${ARCH}" in
  x64|amd64|x86_64)
    NORM_ARCH="x64"
    DEB_ARCH="amd64"
    APPIMAGE_ARCH="x86_64"
    ;;
  arm64|aarch64)
    NORM_ARCH="arm64"
    DEB_ARCH="arm64"
    APPIMAGE_ARCH="aarch64"
    ;;
  *)
    echo "ERROR: Unsupported architecture '${ARCH}' (expected x64 or arm64)." >&2
    exit 1
    ;;
esac

if [[ ! -f "${BUNDLE_DIR}/bryfo" ]]; then
  echo "ERROR: Missing Flutter runner binary: ${BUNDLE_DIR}/bryfo" >&2
  exit 1
fi
if [[ ! -d "${BUNDLE_DIR}/lib" || ! -d "${BUNDLE_DIR}/data" ]]; then
  echo "ERROR: Incomplete Flutter Linux bundle at ${BUNDLE_DIR} (expected lib/ and data/)." >&2
  exit 1
fi
if [[ ! -f "${SIDECAR}" ]]; then
  echo "ERROR: Missing Go sidecar binary: ${SIDECAR}" >&2
  exit 1
fi

ICONS_SRC=""
if [[ -d "${CLIENT_DIR}/linux/icons" ]]; then
  ICONS_SRC="${CLIENT_DIR}/linux/icons"
elif [[ -d "${BUNDLE_DIR}/data/icons" ]]; then
  ICONS_SRC="${BUNDLE_DIR}/data/icons"
else
  echo "ERROR: Could not locate Linux icon set (checked ${CLIENT_DIR}/linux/icons and ${BUNDLE_DIR}/data/icons)." >&2
  exit 1
fi

for size in "${ICON_SIZES[@]}"; do
  if [[ ! -f "${ICONS_SRC}/${size}.png" ]]; then
    echo "ERROR: Missing required hicolor icon ${ICONS_SRC}/${size}.png" >&2
    exit 1
  fi
done

mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"
WORK_DIR="$(mktemp -d)"
cleanup() {
  rm -rf "${WORK_DIR}"
}
trap cleanup EXIT

copy_bundle_base() {
  local dest="$1"
  mkdir -p "${dest}/bin" "${dest}/icons"
  cp -a "${BUNDLE_DIR}/bryfo" "${dest}/bryfo"
  chmod 0755 "${dest}/bryfo"
  cp -a "${BUNDLE_DIR}/lib" "${dest}/lib"
  cp -a "${BUNDLE_DIR}/data" "${dest}/data"
  cp -a "${SIDECAR}" "${dest}/bin/bryfo"
  chmod 0755 "${dest}/bin/bryfo"
  for size in "${ICON_SIZES[@]}"; do
    cp -a "${ICONS_SRC}/${size}.png" "${dest}/icons/${size}.png"
  done
}

install_hicolor_icons() {
  local share_dir="$1"
  for size in "${ICON_SIZES[@]}"; do
    local icon_dir="${share_dir}/icons/hicolor/${size}/apps"
    mkdir -p "${icon_dir}"
    cp -a "${ICONS_SRC}/${size}.png" "${icon_dir}/bryfo.png"
    chmod 0644 "${icon_dir}/bryfo.png"
  done
}

write_desktop_entry() {
  local dest="$1"
  local exec_cmd="$2"
  mkdir -p "$(dirname "${dest}")"
  cat > "${dest}" <<EOF
[Desktop Entry]
Type=Application
Name=Bryfo
GenericName=Email Client
Comment=Native AI mail workspace
Exec=${exec_cmd}
Icon=bryfo
Terminal=false
StartupWMClass=dev.bryfo.desktop
MimeType=x-scheme-handler/bryfo;
Categories=Network;Email;
EOF
  chmod 0644 "${dest}"
}

# 1. Portable tar.gz archive
TAR_NAME="Bryfo-${VERSION}-linux-${NORM_ARCH}"
TAR_STAGE="${WORK_DIR}/${TAR_NAME}"
copy_bundle_base "${TAR_STAGE}"
write_desktop_entry "${TAR_STAGE}/dev.bryfo.desktop.desktop" "bryfo %U"

TAR_OUT="${OUT_DIR}/${TAR_NAME}.tar.gz"
echo "[package-linux] Creating ${TAR_OUT}"
tar -C "${WORK_DIR}" -czf "${TAR_OUT}" "${TAR_NAME}"

# 2. Debian package (.deb)
if [[ "${SKIP_DEB}" -eq 0 ]]; then
  if command -v dpkg-deb >/dev/null 2>&1; then
    DEB_VERSION="${VERSION//-/\~}"
    DEB_STAGE="${WORK_DIR}/deb"
    mkdir -p "${DEB_STAGE}/DEBIAN" "${DEB_STAGE}/opt/bryfo" "${DEB_STAGE}/usr/local/bin"
    copy_bundle_base "${DEB_STAGE}/opt/bryfo"
    ln -sf "/opt/bryfo/bryfo" "${DEB_STAGE}/usr/local/bin/bryfo"
    write_desktop_entry "${DEB_STAGE}/usr/share/applications/dev.bryfo.desktop.desktop" "/opt/bryfo/bryfo %U"
    install_hicolor_icons "${DEB_STAGE}/usr/share"

    INSTALLED_KB="$(du -sk "${DEB_STAGE}/opt" "${DEB_STAGE}/usr" | awk '{sum += $1} END {print sum}')"
    cat > "${DEB_STAGE}/DEBIAN/control" <<EOF
Package: bryfo
Version: ${DEB_VERSION}
Section: mail
Priority: optional
Architecture: ${DEB_ARCH}
Installed-Size: ${INSTALLED_KB}
Depends: libgtk-3-0, libwebkit2gtk-4.1-0, libsecret-1-0, libnotify4, libayatana-appindicator3-1 | libappindicator3-1, ca-certificates
Maintainer: Bryfo Maintainers <maintainers@bryfo.example>
Homepage: https://bryfo.com
Description: Native AI mail workspace
 Bryfo is a privacy-first, multi-account email client with unified inbox,
 local SQLite offline engine, and encrypted AI assistance.
EOF
    chmod 0644 "${DEB_STAGE}/DEBIAN/control"

    cat > "${DEB_STAGE}/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database -q /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
exit 0
EOF
    chmod 0755 "${DEB_STAGE}/DEBIAN/postinst"

    cat > "${DEB_STAGE}/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database -q /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
exit 0
EOF
    chmod 0755 "${DEB_STAGE}/DEBIAN/postrm"

    DEB_OUT="${OUT_DIR}/Bryfo-${VERSION}-linux-${DEB_ARCH}.deb"
    echo "[package-linux] Creating ${DEB_OUT}"
    dpkg-deb --build --root-owner-group "${DEB_STAGE}" "${DEB_OUT}"
  else
    echo "[package-linux] Notice: dpkg-deb not found; skipping .deb package."
  fi
fi

# 3. AppImage (gzip compressed for fast cold-start FUSE decompression)
if [[ "${SKIP_APPIMAGE}" -eq 0 ]]; then
  TOOL="${APPIMAGETOOL_BIN}"
  if [[ -z "${TOOL}" ]] && command -v appimagetool >/dev/null 2>&1; then
    TOOL="$(command -v appimagetool)"
  fi

  if [[ -n "${TOOL}" && -x "${TOOL}" ]]; then
    APPDIR="${WORK_DIR}/Bryfo.AppDir"
    mkdir -p "${APPDIR}"
    copy_bundle_base "${APPDIR}"
    install_hicolor_icons "${APPDIR}/usr/share"
    write_desktop_entry "${APPDIR}/dev.bryfo.desktop.desktop" "bryfo %U"
    write_desktop_entry "${APPDIR}/usr/share/applications/dev.bryfo.desktop.desktop" "bryfo %U"

    ln -sf "usr/share/icons/hicolor/512x512/apps/bryfo.png" "${APPDIR}/bryfo.png"
    ln -sf "usr/share/icons/hicolor/512x512/apps/bryfo.png" "${APPDIR}/.DirIcon"

    cat > "${APPDIR}/AppRun" <<'EOF'
#!/bin/sh
set -e
HERE="$(dirname "$(readlink -f "$0")")"
export LD_LIBRARY_PATH="${HERE}/lib${LD_LIBRARY_PATH:+:${LD_LIBRARY_PATH}}"
export XDG_DATA_DIRS="${HERE}/usr/share:${XDG_DATA_DIRS:-/usr/local/share:/usr/share}"
exec "${HERE}/bryfo" "$@"
EOF
    chmod 0755 "${APPDIR}/AppRun"

    APPIMAGE_OUT="${OUT_DIR}/Bryfo-${VERSION}-linux-${APPIMAGE_ARCH}.AppImage"
    echo "[package-linux] Creating ${APPIMAGE_OUT} (compression: zstd -> gzip fallback, never xz)"
    if ! ARCH="${APPIMAGE_ARCH}" APPIMAGE_EXTRACT_AND_RUN="${APPIMAGE_EXTRACT_AND_RUN:-1}" \
      "${TOOL}" --comp zstd "${APPDIR}" "${APPIMAGE_OUT}"; then
      echo "[package-linux] zstd unavailable in appimagetool; falling back to gzip..."
      ARCH="${APPIMAGE_ARCH}" APPIMAGE_EXTRACT_AND_RUN="${APPIMAGE_EXTRACT_AND_RUN:-1}" \
        "${TOOL}" --comp gzip "${APPDIR}" "${APPIMAGE_OUT}"
    fi
    chmod 0755 "${APPIMAGE_OUT}"
  else
    echo "[package-linux] Notice: appimagetool not found; skipping AppImage (pass --appimagetool or --skip-appimage)."
  fi
fi

echo "[package-linux] Done. Artifacts in ${OUT_DIR}:"
ls -lh "${OUT_DIR}"
