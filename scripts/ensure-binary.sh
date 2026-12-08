#!/bin/sh
# ensure-binary.sh — Verified fail-closed bootstrap for the static agent-hud Go binary.
# Order: (1) already exact-version in stable data dir, (2) bundled npm optionalDependencies,
# (3) GitHub Releases download + mandatory fail-closed SHA-256 verification, (4) offline local `go build` fallback.
set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
REPO_ROOT="${AGENT_HUD_REPO_ROOT:-$(dirname -- "$SCRIPT_DIR")}"
VERSION="${AGENT_HUD_VERSION:-1.0.0}"
DATA_DIR="${AGENT_HUD_DATA_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/agent-hud}"
BIN_DIR="${DATA_DIR}/bin"
TARGET_BIN="${BIN_DIR}/agent-hud"
FORCE="${AGENT_HUD_FORCE:-0}"

detect_os() {
  case "$(uname -s)" in
    Darwin) echo "darwin" ;;
    Linux) echo "linux" ;;
    *)
      echo "agent-hud: unsupported POSIX OS: $(uname -s)" >&2
      exit 1
      ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    arm64|aarch64) echo "arm64" ;;
    x86_64|amd64) echo "amd64" ;;
    *)
      echo "agent-hud: unsupported architecture: $(uname -m)" >&2
      exit 1
      ;;
  esac
}

# Built-in release SHA-256 table (populated per tagged release by `make checksums`).
lookup_builtin_sha256() {
  ver="$1"
  os="$2"
  arch="$3"
  case "${ver}:${os}:${arch}" in
    # Release builds populate exact 64-hex SHA-256 digests here before publishing tags.
    *) echo "" ;;
  esac
}

sha256_file() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$1" | awk '{print $NF}'
  else
    echo "agent-hud: no sha256 tool found (shasum/sha256sum/openssl)" >&2
    return 1
  fi
}

# Fail-closed SHA-256 verification: refuses to accept any remote artifact without a matching expected digest.
verify_sha256_required() {
  file="$1"
  expected="$2"
  if [ -z "$expected" ]; then
    echo "agent-hud: refusing unverified download — no expected SHA-256 checksum available for ${VERSION}/${OS}-${ARCH}" >&2
    rm -f "$file"
    return 1
  fi
  actual="$(sha256_file "$file")"
  if [ "$actual" != "$expected" ]; then
    echo "agent-hud: SHA-256 checksum mismatch for $file (expected=$expected actual=$actual)" >&2
    rm -f "$file"
    return 1
  fi
  return 0
}

OS="$(detect_os)"
ARCH="$(detect_arch)"
NPM_ARCH="$ARCH"
if [ "$NPM_ARCH" = "amd64" ]; then
  NPM_ARCH="x64"
fi

# Fast path: already installed and matching exact version string.
if [ "$FORCE" != "1" ] && [ -x "$TARGET_BIN" ]; then
  if "$TARGET_BIN" --version 2>/dev/null | grep -Fxq "agent-hud ${VERSION}"; then
    printf '%s\n' "$TARGET_BIN"
    exit 0
  fi
fi

mkdir -p "$BIN_DIR"
chmod 700 "$DATA_DIR" "$BIN_DIR" 2>/dev/null || true

TMP_BIN="${BIN_DIR}/.agent-hud.tmp.$$"
cleanup() {
  rm -f "$TMP_BIN"
}
trap cleanup EXIT INT TERM

EXPECTED_SHA="${AGENT_HUD_EXPECTED_SHA256:-$(lookup_builtin_sha256 "$VERSION" "$OS" "$ARCH")}"

# 1. Check bundled npm optionalDependencies package binary (only when no custom URL override is set).
if [ -z "${AGENT_HUD_DOWNLOAD_URL:-}" ]; then
  NPM_CAND="${REPO_ROOT}/node_modules/@agent-hud/${OS}-${NPM_ARCH}/bin/agent-hud"
  if [ -f "$NPM_CAND" ]; then
    cp "$NPM_CAND" "$TMP_BIN"
    if [ -n "$EXPECTED_SHA" ] && ! verify_sha256_required "$TMP_BIN" "$EXPECTED_SHA"; then
      exit 1
    fi
    chmod 700 "$TMP_BIN"
    mv -f "$TMP_BIN" "$TARGET_BIN"
    printf '%s\n' "$TARGET_BIN"
    exit 0
  fi
fi

# 2. Download from GitHub Releases (or AGENT_HUD_DOWNLOAD_URL override) and fail-closed verify SHA-256.
DOWNLOAD_URL="${AGENT_HUD_DOWNLOAD_URL:-https://github.com/FlameMida/agent-hud/releases/download/v${VERSION}/agent-hud-${OS}-${ARCH}}"
DOWNLOAD_OK=0
if command -v curl >/dev/null 2>&1; then
  if curl -fsSL --connect-timeout 5 --max-time 30 -o "$TMP_BIN" "$DOWNLOAD_URL" 2>/dev/null; then
    DOWNLOAD_OK=1
  fi
elif command -v wget >/dev/null 2>&1; then
  if wget -q -T 10 -O "$TMP_BIN" "$DOWNLOAD_URL" 2>/dev/null; then
    DOWNLOAD_OK=1
  fi
fi

if [ "$DOWNLOAD_OK" = "1" ] && [ -s "$TMP_BIN" ]; then
  # Checksum mismatch or missing checksum on downloaded artifact is a hard fail-closed error.
  if ! verify_sha256_required "$TMP_BIN" "$EXPECTED_SHA"; then
    exit 1
  fi
  chmod 700 "$TMP_BIN"
  mv -f "$TMP_BIN" "$TARGET_BIN"
  printf '%s\n' "$TARGET_BIN"
  exit 0
fi

rm -f "$TMP_BIN"

# 3. Offline / unreachable fallback: build statically from local Go source if available.
if command -v go >/dev/null 2>&1 && [ -f "${REPO_ROOT}/go.mod" ] && [ -d "${REPO_ROOT}/cmd/agent-hud" ]; then
  (
    cd "$REPO_ROOT"
    CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/FlameMida/agent-hud/internal/adapter/inbound/cli.Version=${VERSION}" \
      -o "$TMP_BIN" ./cmd/agent-hud
  )
  chmod 700 "$TMP_BIN"
  mv -f "$TMP_BIN" "$TARGET_BIN"
  printf '%s\n' "$TARGET_BIN"
  exit 0
fi

echo "agent-hud: failed to download binary from ${DOWNLOAD_URL} and local Go toolchain/source fallback unavailable" >&2
exit 1
