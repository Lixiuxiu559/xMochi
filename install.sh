#!/bin/sh
# xMochi one-click installer for macOS and Linux.
# Downloads the latest formal GitHub Release asset, verifies SHA-256 against
# checksums.txt, and atomically installs xmochi into a user-writable directory.
# No administrator privileges are required and shell profiles are never edited.

set -eu
umask 077

REPO="Lixiuxiu559/xMochi"
DEFAULT_RELEASE_BASE_URL="https://github.com/${REPO}/releases/latest/download"
RELEASE_BASE_URL="${XMOCHI_RELEASE_BASE_URL:-$DEFAULT_RELEASE_BASE_URL}"
INSTALL_DIR="${XMOCHI_INSTALL_DIR:-${HOME:-}/.local/bin}"

die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

if [ "$#" -ne 0 ]; then
  die "unexpected arguments; run ./install.sh with no arguments"
fi
if [ -z "${HOME:-}" ]; then
  die "HOME is not set; cannot determine a user installation directory"
fi

os_name=$(uname -s 2>/dev/null || true)
case "$os_name" in
  Darwin) goos="darwin" ;;
  Linux) goos="linux" ;;
  *) die "unsupported operating system: ${os_name:-unknown} (supported: macOS/Darwin, Linux; on Windows use install.ps1 in PowerShell)" ;;
esac
arch_name=$(uname -m 2>/dev/null || true)
case "$arch_name" in
  x86_64|amd64) goarch="amd64" ;;
  arm64|aarch64) goarch="arm64" ;;
  *) die "unsupported architecture: ${arch_name:-unknown} (supported: x86_64/amd64, arm64/aarch64)" ;;
esac
asset="xmochi_${goos}_${goarch}.tar.gz"
base="${RELEASE_BASE_URL%/}"
if [ -z "$base" ]; then
  die "XMOCHI_RELEASE_BASE_URL is empty"
fi

[ -n "$INSTALL_DIR" ] || die "install directory is empty"
case "$INSTALL_DIR" in
  /*) ;;
  *) die "XMOCHI_INSTALL_DIR must be an absolute path" ;;
esac
while [ "$INSTALL_DIR" != "/" ] && [ "${INSTALL_DIR%/}" != "$INSTALL_DIR" ]; do
  INSTALL_DIR="${INSTALL_DIR%/}"
done
if [ "$INSTALL_DIR" = "/" ]; then
  die "XMOCHI_INSTALL_DIR must not be the filesystem root"
fi

command -v awk >/dev/null 2>&1 || die "required command not found: awk"
command -v mktemp >/dev/null 2>&1 || die "required command not found: mktemp"
command -v tar >/dev/null 2>&1 || die "required command not found: tar"
if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
  die "required command not found: curl or wget"
fi
if command -v sha256sum >/dev/null 2>&1; then
  sha_tool="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  sha_tool="shasum"
else
  die "required command not found: sha256sum or shasum"
fi

download() {
  url=$1
  dest=$2
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --connect-timeout 20 -o "$dest" "$url"
    return $?
  fi
  wget -q --timeout=60 -O "$dest" "$url"
}

sha256_file() {
  if [ "$sha_tool" = "sha256sum" ]; then
    sha256sum "$1" | awk '{print tolower($1)}'
  else
    shasum -a 256 "$1" | awk '{print tolower($1)}'
  fi
}

STAGE_DIR=""
TMP_BIN=""
cleanup() {
  if [ -n "$STAGE_DIR" ] && [ -d "$STAGE_DIR" ]; then
    rm -rf "$STAGE_DIR"
  fi
  if [ -n "$TMP_BIN" ] && [ -e "$TMP_BIN" ]; then
    rm -f "$TMP_BIN"
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

stage_root="${TMPDIR:-$HOME}"
STAGE_DIR=$(mktemp -d "${stage_root%/}/.xmochi-install.XXXXXX") || die "cannot create temporary staging directory under $stage_root"

if ! download "$base/checksums.txt" "$STAGE_DIR/checksums.txt"; then
  die "failed to download checksums.txt from $base (no published Release or matching asset yet; existing installation unchanged)"
fi
if ! download "$base/$asset" "$STAGE_DIR/$asset"; then
  die "failed to download $asset from $base (no matching Release asset for ${goos}/${goarch} yet; existing installation unchanged)"
fi

want=$(awk -v target="$asset" '
  function fail() { bad = 1; exit 1 }
  {
    line = $0
    sub(/\r$/, "", line)
    if (line == "") next
    if (line ~ /^[ \t]/ || line ~ /[ \t]$/) fail()
    if (split(line, f, /[ \t]+/) != 2) fail()
    h = f[1]
    name = f[2]
    if (length(h) != 64 || h !~ /^[0-9A-Fa-f]+$/) fail()
    h = tolower(h)
    sub(/^\*/, "", name)
    if (name == "" || name == "." || name == ".." || name ~ /[\/\\]/) fail()
    if (seen[name]++) fail()
    total++
    if (name == target) {
      matches++
      value = h
    }
  }
  END {
    if (bad || matches != 1 || total == 0) exit 1
    print value
  }
' "$STAGE_DIR/checksums.txt") || die "checksums.txt is invalid or has no unique entry for $asset (existing installation unchanged)"
case "$want" in
  *[!0-9a-f]*|"") die "checksums.txt has an invalid SHA-256 entry for $asset (existing installation unchanged)" ;;
esac
if [ "${#want}" -ne 64 ]; then
  die "checksums.txt has an invalid SHA-256 entry for $asset (existing installation unchanged)"
fi

if ! got=$(sha256_file "$STAGE_DIR/$asset"); then
  die "failed to compute SHA-256 for $asset (existing installation unchanged)"
fi
if [ "$got" != "$want" ]; then
  die "SHA-256 mismatch for $asset (expected $want, got $got; existing installation unchanged)"
fi

if ! listing=$(tar -tzf "$STAGE_DIR/$asset"); then
  die "failed to inspect archive $asset (existing installation unchanged)"
fi
case "$listing" in
  "xmochi") member="xmochi" ;;
  "./xmochi") member="./xmochi" ;;
  *) die "archive $asset must contain exactly one root file xmochi (existing installation unchanged)" ;;
esac

mkdir "$STAGE_DIR/unpack" || die "cannot create extraction directory (existing installation unchanged)"
if ! tar -xzf "$STAGE_DIR/$asset" -C "$STAGE_DIR/unpack" "$member"; then
  die "failed to extract $asset (existing installation unchanged)"
fi
extracted="$STAGE_DIR/unpack/xmochi"
if [ -L "$extracted" ] || [ ! -f "$extracted" ]; then
  die "archive $asset does not contain a regular xmochi executable (existing installation unchanged)"
fi
if ! bin_hash=$(sha256_file "$extracted"); then
  die "failed to compute SHA-256 for extracted executable (existing installation unchanged)"
fi

if ! mkdir -p "$INSTALL_DIR"; then
  die "cannot create install directory $INSTALL_DIR"
fi
if [ ! -d "$INSTALL_DIR" ]; then
  die "install path is not a directory: $INSTALL_DIR"
fi
target="$INSTALL_DIR/xmochi"
if [ -L "$target" ]; then
  die "install target is a symlink: $target (existing installation unchanged)"
fi
if [ -d "$target" ]; then
  die "install target is a directory: $target"
fi
TMP_BIN=$(mktemp "$INSTALL_DIR/.xmochi-install.XXXXXX") || die "cannot create temporary file in $INSTALL_DIR (existing installation unchanged)"
if ! cp "$extracted" "$TMP_BIN"; then
  die "cannot stage new executable in $INSTALL_DIR (existing installation unchanged)"
fi
if ! chmod 0755 "$TMP_BIN"; then
  die "cannot mark staged executable as executable (existing installation unchanged)"
fi
if ! staged_hash=$(sha256_file "$TMP_BIN"); then
  die "failed to verify staged executable (existing installation unchanged)"
fi
if [ "$staged_hash" != "$bin_hash" ]; then
  die "staged executable checksum mismatch (existing installation unchanged)"
fi
if ! mv -f "$TMP_BIN" "$target"; then
  die "cannot replace $target (existing installation unchanged)"
fi
TMP_BIN=""

printf 'installed xmochi to %s\nsha256: %s\n' "$target" "$want"
in_path=false
trimmed_dir="${INSTALL_DIR%/}"
case ":${PATH:-}:" in
  *":$INSTALL_DIR:"*|*":$trimmed_dir:"*) in_path=true ;;
esac
if [ "$in_path" = true ]; then
  printf 'Verify the installation with: xmochi version\n'
else
  printf 'xmochi is installed at %s; %s is not in PATH.\n' "$target" "$INSTALL_DIR" >&2
  printf 'Use it in this shell:\n' >&2
  printf "  export PATH=\"%s:\$PATH\"\n" "$INSTALL_DIR" >&2
  printf '  xmochi version\n' >&2
  printf 'To make it permanent, add this line to your shell profile (for example ~/.zshrc or ~/.bashrc):\n' >&2
  printf "  export PATH=\"%s:\$PATH\"\n" "$INSTALL_DIR" >&2
  printf 'Then open a new terminal and run: xmochi version\n' >&2
fi
