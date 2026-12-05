#!/usr/bin/env bash
# Install the Everstack CLI (evs).
#
# Usage:
#   curl -fsSL https://get.everstack.ai/install.sh | bash
#   curl -fsSL https://get.everstack.ai/install.sh | bash -s -- --version v0.2.1
#   curl -fsSL https://get.everstack.ai/install.sh | bash -s -- --bin-dir ~/bin
#
# The installer never asks for sudo. It installs to ~/.local/bin unless told
# otherwise, and adds that directory to your shell's PATH if it is missing.

set -euo pipefail

usage() {
  cat <<'USAGE'
Install the Everstack CLI (evs).

Usage:
  curl -fsSL https://get.everstack.ai/install.sh | bash
  curl -fsSL https://get.everstack.ai/install.sh | bash -s -- --version v0.2.1
  curl -fsSL https://get.everstack.ai/install.sh | bash -s -- --bin-dir ~/bin

Flags:
  --version <vX.Y.Z|latest>    Version to install (default: latest)
  --bin-dir <path>             Install directory (default: ~/.local/bin, or
                               $EVS_INSTALL_DIR when set)
  --no-modify-path             Do not add the install directory to your shell
                               startup file
  --no-verify                  Skip SHA256 checksum verification
  --check-version <vX.Y.Z>     Validate release eligibility and exit
  -h, --help                   Show this message

The installer never asks for sudo.
USAGE
}

VERSION=""
BIN_DIR=""
BIN_DIR_EXPLICIT=0
MODIFY_PATH=1
VERIFY=1
CHECK_VERSION_ONLY=0
RELEASES_REPO="everstacklabs/everstack"
MIN_SAFE_VERSION="v0.1.25"
MIN_SAFE_MAJOR=0
MIN_SAFE_MINOR=1
MIN_SAFE_PATCH=25

validate_release_version() {
  local candidate="$1"

  # Only stable semantic versions are eligible for the installer. This also
  # prevents unrelated release tags from becoming download URL components.
  if [[ ! "$candidate" =~ ^v?([0-9]+)\.([0-9]+)\.([0-9]+)(\+[0-9A-Za-z.-]+)?$ ]]; then
    echo "error: release version must be a stable semantic version (vX.Y.Z)" >&2
    return 1
  fi

  local major=$((10#${BASH_REMATCH[1]}))
  local minor=$((10#${BASH_REMATCH[2]}))
  local patch=$((10#${BASH_REMATCH[3]}))

  if (( major < MIN_SAFE_MAJOR ||
        (major == MIN_SAFE_MAJOR && minor < MIN_SAFE_MINOR) ||
        (major == MIN_SAFE_MAJOR && minor == MIN_SAFE_MINOR && patch < MIN_SAFE_PATCH) )); then
    echo "error: $candidate predates security-hardened Community Edition binary releases (minimum $MIN_SAFE_VERSION)" >&2
    echo "build Community Edition from source or choose $MIN_SAFE_VERSION or newer" >&2
    return 1
  fi
}

# Parse flags
while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      [[ $# -ge 2 ]] || { echo "error: --version requires a value" >&2; exit 2; }
      VERSION="$2"; shift 2 ;;
    --bin-dir)
      [[ $# -ge 2 ]] || { echo "error: --bin-dir requires a value" >&2; exit 2; }
      [[ -n "$2" ]] || { echo "error: --bin-dir requires a value" >&2; exit 2; }
      BIN_DIR="$2"; BIN_DIR_EXPLICIT=1; shift 2 ;;
    --no-modify-path) MODIFY_PATH=0; shift ;;
    --no-verify) VERIFY=0; shift ;;
    --check-version)
      [[ $# -ge 2 ]] || { echo "error: --check-version requires a value" >&2; exit 2; }
      VERSION="$2"; CHECK_VERSION_ONLY=1; shift 2 ;;
    -h|--help)
      usage
      exit 0 ;;
    *) echo "Unknown flag: $1" >&2; exit 1 ;;
  esac
done

# Resolve latest version if not pinned. github.com redirects /releases/latest
# to /releases/tag/<tag>; that is tried first because the REST API allows 60
# unauthenticated requests an hour per IP, which an office network or a CI
# runner can use up. The API is the fallback, and the only way with wget.
latest_from_redirect() {
  command -v curl >/dev/null 2>&1 || return 0
  local url
  url=$(curl -fsSLI --retry 3 -o /dev/null -w '%{url_effective}' \
    "https://github.com/${RELEASES_REPO}/releases/latest" 2>/dev/null) || return 0
  case "$url" in
    */releases/tag/*) printf '%s\n' "${url##*/releases/tag/}" ;;
  esac
}

latest_from_api() {
  local api="https://api.github.com/repos/${RELEASES_REPO}/releases/latest" body=""
  if command -v curl >/dev/null 2>&1; then
    body=$(curl -fsSL --retry 3 "$api" 2>/dev/null) || return 0
  elif command -v wget >/dev/null 2>&1; then
    body=$(wget -qO- "$api" 2>/dev/null) || return 0
  fi
  printf '%s\n' "$body" \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
    | head -n 1
}

if [[ -z "$VERSION" || "$VERSION" == "latest" ]]; then
  echo "Fetching latest version..."
  VERSION=$(latest_from_redirect)
  if [[ -z "$VERSION" ]]; then
    VERSION=$(latest_from_api)
  fi
  if [[ -z "$VERSION" || "$VERSION" == "null" ]]; then
    echo "error: could not fetch the latest version from GitHub" >&2
    echo "Pick one from https://github.com/${RELEASES_REPO}/releases and pass it with:" >&2
    echo "  curl -fsSL https://get.everstack.ai/install.sh | bash -s -- --version vX.Y.Z" >&2
    exit 1
  fi
fi

validate_release_version "$VERSION"
if [[ "$CHECK_VERSION_ONLY" -eq 1 ]]; then
  echo "$VERSION is eligible for installation (minimum $MIN_SAFE_VERSION)."
  exit 0
fi

# Detect OS and architecture
os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$os" in
  linux)   ;;
  darwin)  ;;
  *) echo "error: unsupported OS: $os" >&2; exit 1 ;;
esac
case "$arch" in
  x86_64|amd64)  arch="amd64" ;;
  arm64|aarch64) arch="arm64" ;;
  *) echo "error: unsupported architecture: $arch" >&2; exit 1 ;;
esac

# Pick the install directory. Order: --bin-dir, $EVS_INSTALL_DIR, the directory
# of an evs this installer put somewhere we can still write (so an upgrade
# replaces it instead of leaving two copies), then ~/.local/bin.
path_has_dir() {
  case ":${PATH}:" in
    *":$1:"*) return 0 ;;
    *) return 1 ;;
  esac
}

if [[ "$BIN_DIR_EXPLICIT" -eq 0 && -n "${EVS_INSTALL_DIR:-}" ]]; then
  BIN_DIR="$EVS_INSTALL_DIR"
  BIN_DIR_EXPLICIT=1
fi

EXISTING_EVS=$(command -v evs 2>/dev/null || true)
if [[ -z "$BIN_DIR" && -n "$EXISTING_EVS" && "$EXISTING_EVS" == /* ]]; then
  existing_dir=$(dirname "$EXISTING_EVS")
  # A symlink is a package manager's copy (Homebrew links into its Cellar);
  # leave that one to the package manager.
  if [[ ! -L "$EXISTING_EVS" && -w "$existing_dir" && -w "$EXISTING_EVS" ]]; then
    BIN_DIR="$existing_dir"
  fi
fi

if [[ -z "$BIN_DIR" ]]; then
  if [[ -z "${HOME:-}" ]]; then
    echo "error: HOME is not set; pass --bin-dir <path>" >&2
    exit 1
  fi
  BIN_DIR="${HOME}/.local/bin"
fi

ARCHIVE="everstack-${os}-${arch}.gz"
BASE_URL="https://github.com/${RELEASES_REPO}/releases/download/${VERSION}"

echo "Installing evs ${VERSION} (${os}/${arch}) to ${BIN_DIR}"

tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT

# Download binary archive
echo "Downloading ${ARCHIVE}..."
if command -v curl >/dev/null 2>&1; then
  curl -fsSL --retry 3 -o "${tmpdir}/${ARCHIVE}" "${BASE_URL}/${ARCHIVE}"
else
  wget -qO "${tmpdir}/${ARCHIVE}" "${BASE_URL}/${ARCHIVE}"
fi

# Verify checksum. Verification is fail-closed unless the caller explicitly
# opts out with --no-verify.
if [[ "$VERIFY" -eq 1 ]]; then
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 -o "${tmpdir}/SHA256SUMS.txt" "${BASE_URL}/SHA256SUMS.txt"
  else
    wget -qO "${tmpdir}/SHA256SUMS.txt" "${BASE_URL}/SHA256SUMS.txt"
  fi

  checksum_line=$(grep -E "[ *]${ARCHIVE}$" "${tmpdir}/SHA256SUMS.txt" || true)
  if [[ -z "$checksum_line" ]]; then
    echo "error: ${ARCHIVE} is missing from SHA256SUMS.txt" >&2
    exit 1
  fi

  expected=$(printf '%s\n' "$checksum_line" | awk '{print $1}')
  if command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 "${tmpdir}/${ARCHIVE}" | awk '{print $1}')
  elif command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "${tmpdir}/${ARCHIVE}" | awk '{print $1}')
  else
    echo "error: checksum verification requires shasum or sha256sum" >&2
    exit 1
  fi

  if [[ "$actual" != "$expected" ]]; then
    echo "error: checksum mismatch for ${ARCHIVE}" >&2
    exit 1
  fi
  echo "Checksum verified."
fi

# Extract and install
gunzip -c "${tmpdir}/${ARCHIVE}" > "${tmpdir}/evs"
chmod +x "${tmpdir}/evs"

# Install as the current user. This script never escalates: a directory we
# cannot write is an error with a way forward, not a password prompt.
if ! mkdir -p "$BIN_DIR" 2>/dev/null || [[ ! -w "$BIN_DIR" ]]; then
  echo "error: cannot write to ${BIN_DIR}" >&2
  echo "Choose a directory you own, for example:" >&2
  echo "  curl -fsSL https://get.everstack.ai/install.sh | bash -s -- --bin-dir ~/.local/bin" >&2
  exit 1
fi
BIN_DIR=$(cd "$BIN_DIR" && pwd)

install -m 0755 "${tmpdir}/evs" "${BIN_DIR}/evs"

# Keep 'everstack' as a backward-compatible alias
if [[ ! -e "${BIN_DIR}/everstack" ]]; then
  ln -sf "${BIN_DIR}/evs" "${BIN_DIR}/everstack" 2>/dev/null || true
fi

echo ""
"${BIN_DIR}/evs" --version 2>/dev/null || echo "Installed ${VERSION}"
echo "Installed to ${BIN_DIR}/evs"

# Make `evs` reachable. Only the default location is added to a startup file;
# a directory the caller chose is the caller's to manage.
# Written with a literal $HOME so the line survives a moved home directory.
path_entry="$BIN_DIR"
if [[ -n "${HOME:-}" && "$BIN_DIR" == "${HOME}"/* ]]; then
  path_entry="\$HOME${BIN_DIR#"${HOME}"}"
fi
export_line="export PATH=\"${path_entry}:\$PATH\""

# An older copy that this script (or an older version of it) installed, which
# the shell still finds first. A package manager's copy (a symlink) is left to
# the package manager.
OLD_COPY_FIRST=0
if [[ -n "$EXISTING_EVS" && "$EXISTING_EVS" != "${BIN_DIR}/evs" && ! -L "$EXISTING_EVS" ]] \
    && path_has_dir "$BIN_DIR"; then
  hash -r 2>/dev/null || true
  [[ "$(command -v evs 2>/dev/null || true)" == "${BIN_DIR}/evs" ]] || OLD_COPY_FIRST=1
fi

# Make `evs` reachable: put the install directory on PATH, in front of any
# older copy. Only the default location is written to a startup file; a
# directory the caller chose is the caller's to manage.
RC_WRITTEN=0
if ! path_has_dir "$BIN_DIR" || [[ "$OLD_COPY_FIRST" -eq 1 ]]; then
  rc_file=""
  rc_line="$export_line"
  if [[ "$MODIFY_PATH" -eq 1 && "$BIN_DIR_EXPLICIT" -eq 0 && -n "${HOME:-}" ]]; then
    case "$(basename "${SHELL:-}")" in
      zsh)  rc_file="${ZDOTDIR:-$HOME}/.zshrc" ;;
      bash)
        if [[ "$os" == "darwin" ]]; then
          rc_file="${HOME}/.bash_profile"
        else
          rc_file="${HOME}/.bashrc"
        fi ;;
      fish)
        rc_file="${HOME}/.config/fish/conf.d/evs.fish"
        rc_line="fish_add_path --move --prepend \"${path_entry}\"" ;;
    esac
  fi

  echo ""
  if [[ -n "$rc_file" ]]; then
    if [[ -f "$rc_file" ]] && grep -Fq "$rc_line" "$rc_file"; then
      echo "${BIN_DIR} is already set up in ${rc_file}."
      RC_WRITTEN=1
    elif mkdir -p "$(dirname "$rc_file")" 2>/dev/null \
        && printf '\n# Everstack CLI\n%s\n' "$rc_line" >> "$rc_file" 2>/dev/null; then
      echo "Added ${BIN_DIR} to the front of your PATH in ${rc_file}."
      RC_WRITTEN=1
    fi
  fi
  if [[ "$RC_WRITTEN" -eq 1 ]]; then
    echo "Open a new terminal, or run this now:"
  else
    echo "Put ${BIN_DIR} first on your PATH by adding this line to your shell startup file:"
  fi
  echo "  ${export_line}"
fi

# Say what happens to an older copy. Never suggest anything that needs
# administrator rights: the old copy can stay where it is.
if [[ -n "$EXISTING_EVS" && "$EXISTING_EVS" != "${BIN_DIR}/evs" ]]; then
  hash -r 2>/dev/null || true
  echo ""
  if [[ "$(command -v evs 2>/dev/null || true)" == "${BIN_DIR}/evs" ]]; then
    echo "Note: an older evs at ${EXISTING_EVS} is no longer used."
  elif [[ -L "$EXISTING_EVS" ]]; then
    echo "Note: a package manager installed the evs at ${EXISTING_EVS}, and it still runs first."
    echo "Upgrade it there, or uninstall it to use this copy."
  elif [[ "$RC_WRITTEN" -eq 1 ]]; then
    echo "Note: an older evs at ${EXISTING_EVS} still runs in this terminal. New terminals use ${BIN_DIR}/evs."
  else
    echo "Note: an older evs at ${EXISTING_EVS} still runs first until ${BIN_DIR} is ahead of it on your PATH."
  fi
fi

echo ""
echo "Get started:"
echo "  evs login"
echo "  evs --help"
