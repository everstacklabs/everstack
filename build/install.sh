#!/usr/bin/env bash

set -euo pipefail

# Auto-detect OS/ARCH, fetch the right binary (local dist/ or remote), and install it.
#
# Usage examples:
#   ./build/install.sh                                         # defaults to latest CE; from GitHub Releases
#   ./build/install.sh --edition ee --version v0.1.0           # install EE edition
#   ./build/install.sh --version v0.1.0                        # from local dist/ if present, else GitHub Releases
#   ./build/install.sh --version v0.1.0 --download-base https://github.com/everstacklabs/everstack/releases
#   sudo ./build/install.sh --version v0.1.0 --bin-dir /usr/local/bin
#
# Env/flags:
#   --edition <ce|ee>            Edition to install (default: ce)
#   --version <vX.Y.Z|latest>    Release/version tag (default: latest)
#   --bin-dir <path>             Install dir (default: /usr/local/bin)
#   --download-base <url>        Base URL to download from (default empty; uses local dist/ if available)
#   --name <everstack|mf>        Install name (default: everstack)

EDITION="ce"
VERSION=""
BIN_DIR="/usr/local/bin"
# Default to GitHub Releases; supports both explicit version and "latest"
DOWNLOAD_BASE="https://github.com/everstacklabs/everstack/releases"
INSTALL_NAME="everstack"
VERIFY=1

while [[ $# -gt 0 ]]; do
  case "$1" in
    --edition)
      EDITION="${2:-}"; shift 2 ;;
    --version)
      VERSION="${2:-}"; shift 2 ;;
    --bin-dir)
      BIN_DIR="${2:-}"; shift 2 ;;
    --download-base)
      DOWNLOAD_BASE="${2:-}"; shift 2 ;;
    --name)
      INSTALL_NAME="${2:-}"; shift 2 ;;
    --no-verify)
      VERIFY=0; shift 1 ;;
    -h|--help)
      echo "Usage: $0 [--edition ce|ee] [--version vX.Y.Z|latest] [--bin-dir /usr/local/bin] [--download-base URL] [--name everstack] [--no-verify]"; exit 0 ;;
    *) echo "Unknown flag: $1" >&2; exit 1 ;;
  esac
done

# Validate edition
case "$EDITION" in
  ce|ee) ;;
  *) echo "ERROR: --edition must be 'ce' or 'ee', got: $EDITION" >&2; exit 1 ;;
esac

# Set binary name prefix based on edition
if [[ "$EDITION" == "ee" ]]; then
  BINARY_PREFIX="everstack-ee"
else
  BINARY_PREFIX="everstack"
fi

# Default to latest if no version provided
if [[ -z "$VERSION" ]]; then
  VERSION="latest"
fi

# Detect OS
uname_s=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$uname_s" in
  linux)   OS="linux";;
  darwin)  OS="darwin";;
  msys*|mingw*|cygwin*|windows) OS="windows";;
  *) echo "ERROR: unsupported OS: $uname_s" >&2; exit 1;;
esac

# Detect ARCH
uname_m=$(uname -m)
case "$uname_m" in
  x86_64|amd64) ARCH="amd64";;
  arm64|aarch64) ARCH="arm64";;
  *) echo "ERROR: unsupported ARCH: $uname_m" >&2; exit 1;;
esac

TARBALL="${BINARY_PREFIX}-${OS}-${ARCH}.tgz"
LOCAL_TARBALL="dist/${TARBALL}"

workdir=$(mktemp -d)
cleanup() { rm -rf "$workdir"; }
trap cleanup EXIT

echo "Installing ${INSTALL_NAME} ${VERSION} (${EDITION}) for ${OS}/${ARCH} → ${BIN_DIR}"

# Acquire tarball: prefer local dist/, else download from GitHub Releases
if [[ -f "$LOCAL_TARBALL" ]]; then
  echo "Using local artifact: ${LOCAL_TARBALL}"
  cp "$LOCAL_TARBALL" "$workdir/${TARBALL}"
else
  # Helper fetch function (curl or wget)
  fetch() {
    local url="$1" out="$2"
    if command -v curl >/dev/null 2>&1; then
      curl -fL --retry 3 -o "$out" "$url"
    else
      wget -qO "$out" "$url"
    fi
  }

  if [[ "$VERSION" == "latest" ]]; then
    URL_TGZ="${DOWNLOAD_BASE}/latest/download/${TARBALL}"
    URL_SUMS="${DOWNLOAD_BASE}/latest/download/SHA256SUMS.txt"
  else
    URL_TGZ="${DOWNLOAD_BASE}/download/${VERSION}/${TARBALL}"
    URL_SUMS="${DOWNLOAD_BASE}/download/${VERSION}/SHA256SUMS.txt"
  fi

  echo "Downloading: ${URL_TGZ}"
  fetch "$URL_TGZ" "$workdir/${TARBALL}"

  if [[ "$VERIFY" -eq 1 ]]; then
    if command -v shasum >/dev/null 2>&1 || command -v sha256sum >/dev/null 2>&1; then
      echo "Downloading checksums: ${URL_SUMS}"
      fetch "$URL_SUMS" "$workdir/SHA256SUMS.txt" || echo "WARN: checksum file unavailable; skipping verification" >&2
      if [[ -s "$workdir/SHA256SUMS.txt" ]]; then
        echo "Verifying checksum..."
        if command -v shasum >/dev/null 2>&1; then
          (cd "$workdir" && shasum -a 256 -c SHA256SUMS.txt 2>/dev/null | grep "${TARBALL}: OK") || echo "WARN: checksum not found/matched; continuing" >&2
        else
          (cd "$workdir" && sha256sum -c SHA256SUMS.txt 2>/dev/null | grep "${TARBALL}: OK") || echo "WARN: checksum not found/matched; continuing" >&2
        fi
      fi
    else
      echo "INFO: sha256 tool not found; skipping checksum verification"
    fi
  fi
fi

tar -xzf "$workdir/${TARBALL}" -C "$workdir"

# Determine extracted binary name
BIN_SRC="${workdir}/${BINARY_PREFIX}-${OS}-${ARCH}"
if [[ "$OS" == "windows" ]]; then
  BIN_SRC="${workdir}/${BINARY_PREFIX}-windows-amd64.exe"
fi

if [[ ! -f "$BIN_SRC" ]]; then
  # fallback to generic name if packaged differently
  if [[ -f "${workdir}/everstack" ]]; then
    BIN_SRC="${workdir}/everstack"
  else
    echo "ERROR: extracted binary not found in archive" >&2
    ls -la "$workdir" >&2 || true
    exit 1
  fi
fi

mkdir -p "$BIN_DIR"
install_path="${BIN_DIR}/${INSTALL_NAME}"
cp "$BIN_SRC" "$install_path"
chmod +x "$install_path"

# Optionally install a short alias 'mf'
if [[ "$INSTALL_NAME" != "mf" && ! -e "${BIN_DIR}/mf" ]]; then
  ln -sf "$install_path" "${BIN_DIR}/mf" || true
fi

echo "Installed: ${install_path}"
"$install_path" --version || true

echo "Done."


