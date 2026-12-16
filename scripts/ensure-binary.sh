#!/bin/sh
# ensure-binary.sh — Verified fail-closed bootstrap for the static agent-hud Go binary.
# Order: (1) already exact-version in stable data dir, (2) bundled npm optionalDependencies,
# (3) compressed release archive (.tar.gz) download with retries & backup mirrors + mandatory
#     fail-closed SHA-256 verification, (4) offline local `go build` fallback.
set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
REPO_ROOT="${AGENT_HUD_REPO_ROOT:-$(dirname -- "$SCRIPT_DIR")}"
VERSION="${AGENT_HUD_VERSION:-2.0.2}"
DATA_DIR="${AGENT_HUD_DATA_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/agent-hud}"
if [ -z "$DATA_DIR" ]; then
  echo "agent-hud: refusing to install binary — data directory is empty" >&2
  exit 1
fi
if [ -e "${DATA_DIR}/.git" ] || [ -e "${DATA_DIR}/go.mod" ] || [ -e "${DATA_DIR}/Makefile" ]; then
  echo "agent-hud: refusing to install binary into repository checkout directory (${DATA_DIR})" >&2
  exit 1
fi
BIN_DIR="${DATA_DIR}/bin"
TARGET_BIN="${BIN_DIR}/agent-hud"
LOCK_FILE="${BIN_DIR}/agent-hud.lock"
META_FILE="${BIN_DIR}/.agent-hud-managed.json"
FORCE="${AGENT_HUD_FORCE:-0}"

DEFAULT_MIRRORS="https://gh-proxy.com https://ghfast.top"
MIRRORS="${AGENT_HUD_MIRRORS-$DEFAULT_MIRRORS}"
MIRROR_FIRST="${AGENT_HUD_MIRROR_FIRST:-0}"

is_nonneg_int() {
  case "$1" in
    ''|*[!0-9]*) return 1 ;;
    *) return 0 ;;
  esac
}

CONNECT_TIMEOUT="${AGENT_HUD_CONNECT_TIMEOUT:-10}"
is_nonneg_int "$CONNECT_TIMEOUT" || CONNECT_TIMEOUT=10
MAX_TIME="${AGENT_HUD_MAX_TIME:-60}"
is_nonneg_int "$MAX_TIME" || MAX_TIME=60
DOWNLOAD_RETRIES="${AGENT_HUD_DOWNLOAD_RETRIES:-2}"
is_nonneg_int "$DOWNLOAD_RETRIES" || DOWNLOAD_RETRIES=2
RETRY_DELAY="${AGENT_HUD_RETRY_DELAY:-2}"
is_nonneg_int "$RETRY_DELAY" || RETRY_DELAY=2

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

# Built-in release binary SHA-256 table (populated per tagged release by `bump-version.py --embed-checksums`).
lookup_builtin_sha256() {
  ver="$1"
  os="$2"
  arch="$3"
  case "${ver}:${os}:${arch}" in
    # Release builds populate exact 64-hex SHA-256 digests here before publishing tags.
    "1.0.0:darwin:amd64") echo "0abc870ab1176abbe0db3f4f4db81f434130c0a853b9476f7ab7a82e1ae56a29" ;;
    "1.0.0:darwin:arm64") echo "fee7d0a37fa73e943dd4acf68f7473db46681f3b3edd421e38ff8f319e300af7" ;;
    "1.0.0:linux:amd64") echo "4fb2081bd16ecaff1f2732d6b0e13f865e6fd4dda6d4e7c59c956974274e8bad" ;;
    "1.0.0:linux:arm64") echo "4b923634faf195cf59b08bb9c8322c9bc0f939707b0791b53a5cae7d9d4ef5e2" ;;
    "2.0.0:darwin:amd64") echo "2e2bc7452cbd66ebc3ec2a3de11f17abed50256c520e882f9deb752687ca3381" ;;
    "2.0.0:darwin:arm64") echo "6db5b486933bb1a7974500f42a1668391345abf5118578eb3d018796c1927f88" ;;
    "2.0.0:linux:amd64") echo "1f35726c280af0d0afc2c4ef962ae54a21a6662ccd86f870bcb07d534ebd61a3" ;;
    "2.0.0:linux:arm64") echo "c90bbcbf319006187ab71c94ef98c6ea3003e5aac162e9f193da6c2e73d7d54e" ;;
    "2.0.1:darwin:amd64") echo "6efbfe67677317307ed81dace22a13de6e97953551ab80967ba9844faf38710c" ;;
    "2.0.1:darwin:arm64") echo "f0b44811e512666718dac4be7f1d71349ab2d99d536c70d4ed6a1cb7a8bfd05d" ;;
    "2.0.1:linux:amd64") echo "4166b456832d9fb524ebdf5c2ff29930bc5f2741f027928affb8109c9a3e71aa" ;;
    "2.0.1:linux:arm64") echo "03d3ddf0b63a6549b54e27f6e836330d34792c2cc4bc0453cd085068619985e4" ;;
    "2.0.2:darwin:amd64") echo "5697865019a7fcaeab2fc70fcb8c9f0536362217066e07e8ba4fa0fc562e6149" ;;
    "2.0.2:darwin:arm64") echo "ee14f5a0006d8d8de03c4de3bedaf81d06ae7c5d2da4cd092732f7c7268af4c3" ;;
    "2.0.2:linux:amd64") echo "d69171b8664def7edd06f128bec43f4fe54a67fa35540ee1f61effee432b43ac" ;;
    "2.0.2:linux:arm64") echo "9e1e90b40facedd9356af0731322d93c5a26d02b897333281685ca1b2085a1d8" ;;
    *) echo "" ;;
  esac
}

# Built-in release archive (.tar.gz) SHA-256 table (populated per tagged release by `bump-version.py --embed-checksums`).
lookup_builtin_archive_sha256() {
  ver="$1"
  os="$2"
  arch="$3"
  case "${ver}:${os}:${arch}" in
    # Release builds populate exact 64-hex archive SHA-256 digests here before publishing tags.
    "1.0.0:darwin:amd64") echo "e1b58f67f5d98aa2f4be6463a46ee55d038d3d625ae636d660ebd44ba333068d" ;;
    "1.0.0:darwin:arm64") echo "5fbc2726fa8b4005eff1a4258f3af26e57f8f8721f85506e8e3b9bbee5e99790" ;;
    "1.0.0:linux:amd64") echo "c6c9f243ef79dedae5992e762b6bea4dfb4f291eb9507269c41ddb81c1d169e7" ;;
    "1.0.0:linux:arm64") echo "04bce9e57e62f8e3801e5d430d1c0d222d59eef92768412b4bb01c580091c583" ;;
    "2.0.0:darwin:amd64") echo "055795e9d19788a13e51f310aab71f5cb6008e7780f9d04e3d2f5b40b5e8d261" ;;
    "2.0.0:darwin:arm64") echo "ecb21a290d23c31fb22f44f32132678a1200ca960ebee70f6bd3f2e68eb3abb0" ;;
    "2.0.0:linux:amd64") echo "8334f224c93f8e4a81e81c56bda469956c1424b02d2ede9d9f75cc630b4cece9" ;;
    "2.0.0:linux:arm64") echo "27abca0aedc67b36ce9a25c34c7df8d31b21523e98ba171bebfe5aab2fe01440" ;;
    "2.0.1:darwin:amd64") echo "562be15d793f21a6ebdf0239548e96fd9ba6870f68cdc795288b804a89118170" ;;
    "2.0.1:darwin:arm64") echo "1f36190ecf623cb70219eeff63633b479b8f6a58a3cbce32d0182ccd5b84b10e" ;;
    "2.0.1:linux:amd64") echo "a61595875ec62fae3ce45f1921fa5a7889d37ef7ea06ebfce3b906906bd9ae5d" ;;
    "2.0.1:linux:arm64") echo "21bb4243b0a1a66b052994ed8c3b7486f6c9aa7ac12e8284ed01e9dde3d581d6" ;;
    "2.0.2:darwin:amd64") echo "fafd069a0840462c727b6a07917a0f68aa373d2c0aaa0271b0a0420d6a78c1e2" ;;
    "2.0.2:darwin:arm64") echo "40cc30e31116142ea515858ea5e058de63f845fe24c6c9efe43cabcbe483e72f" ;;
    "2.0.2:linux:amd64") echo "dfd5d4dd2e259c90802678921bd924b1f12072b0dba7b325541fdedb565036aa" ;;
    "2.0.2:linux:arm64") echo "19bc74a55d5fc62ad0d724014b48b0bbe4b7e7fa8646c77b474e89c7c0ddf68f" ;;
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
  label="${3:-$file}"
  if [ -z "$expected" ]; then
    echo "agent-hud: refusing unverified download — no expected SHA-256 checksum available for ${VERSION}/${OS}-${ARCH}" >&2
    rm -f "$file"
    return 1
  fi
  actual="$(sha256_file "$file")" || {
    rm -f "$file"
    return 1
  }
  expected_lc="$(printf '%s' "$expected" | tr 'A-F' 'a-f')"
  actual_lc="$(printf '%s' "$actual" | tr 'A-F' 'a-f')"
  if [ "$actual_lc" != "$expected_lc" ]; then
    echo "agent-hud: SHA-256 checksum mismatch for ${label} (expected=${expected_lc} actual=${actual_lc})" >&2
    rm -f "$file"
    return 1
  fi
  return 0
}

replace_token() {
  str="$1"
  tok="$2"
  val="$3"
  out=""
  while :; do
    case "$str" in
      *"$tok"*)
        out="${out}${str%%"$tok"*}${val}"
        str="${str#*"$tok"}"
        ;;
      *)
        out="${out}${str}"
        break
        ;;
    esac
  done
  printf '%s' "$out"
}

normalize_list() {
  printf '%s\n' "$1" | awk '{ gsub(/,/, " "); for (i = 1; i <= NF; i++) print $i }'
}

expand_mirror_url() {
  tmpl="$1"
  primary="$2"
  case "$tmpl" in
    *"{url}"*|*"{asset}"*)
      u="$(replace_token "$tmpl" "{url}" "$primary")"
      u="$(replace_token "$u" "{version}" "$VERSION")"
      u="$(replace_token "$u" "{asset}" "$ASSET")"
      u="$(replace_token "$u" "{os}" "$OS")"
      u="$(replace_token "$u" "{arch}" "$ARCH")"
      printf '%s' "$u"
      ;;
    *)
      base="${tmpl%/}"
      printf '%s/%s' "$base" "$primary"
      ;;
  esac
}

is_archive_url() {
  clean="${1%%\?*}"
  clean="${clean%%\#*}"
  case "$clean" in
    *.tar.gz|*.tgz) return 0 ;;
    *) return 1 ;;
  esac
}

fetch_url_once() {
  url="$1"
  out="$2"
  rm -f "$out"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --connect-timeout "$CONNECT_TIMEOUT" --max-time "$MAX_TIME" -o "$out" "$url" 2>/dev/null
    return $?
  elif command -v wget >/dev/null 2>&1; then
    wget -q -T "$CONNECT_TIMEOUT" -O "$out" "$url" 2>/dev/null
    return $?
  else
    return 127
  fi
}

download_with_retries() {
  url="$1"
  out="$2"
  attempt=0
  max_attempts=$((DOWNLOAD_RETRIES + 1))
  while [ "$attempt" -lt "$max_attempts" ]; do
    attempt=$((attempt + 1))
    rc=0
    fetch_url_once "$url" "$out" || rc=$?
    if [ "$rc" -eq 0 ] && [ -s "$out" ]; then
      return 0
    fi
    rm -f "$out"
    if [ "$rc" -eq 127 ]; then
      echo "agent-hud: neither curl nor wget is available for downloading ${url}" >&2
      return 127
    fi
    if [ "$attempt" -lt "$max_attempts" ]; then
      echo "agent-hud: download attempt ${attempt}/${max_attempts} failed for ${url}, retrying in ${RETRY_DELAY}s..." >&2
      if [ "$RETRY_DELAY" -gt 0 ]; then
        sleep "$RETRY_DELAY"
      fi
    fi
  done
  return 1
}

# Verifies downloaded artifact (archive or raw binary) and stages the verified binary at $TMP_BIN.
# Returns: 0 = ok, 2 = verification/extract mismatch (caller may try next mirror), 3 = no expected checksum (hard abort).
verify_and_stage_download() {
  url="$1"
  dl_file="$2"

  if is_archive_url "$url"; then
    if [ -z "$EXPECTED_ARCHIVE_SHA" ] && [ -z "$EXPECTED_BIN_SHA" ]; then
      echo "agent-hud: refusing unverified download — no expected SHA-256 checksum available for ${VERSION}/${OS}-${ARCH}" >&2
      rm -f "$dl_file"
      return 3
    fi
    if [ -n "$EXPECTED_ARCHIVE_SHA" ]; then
      if ! verify_sha256_required "$dl_file" "$EXPECTED_ARCHIVE_SHA" "archive (${url})"; then
        return 2
      fi
    fi
    rm -rf "$TMP_EXTRACT"
    mkdir -p "$TMP_EXTRACT"
    if ! (tar -xzf "$dl_file" -C "$TMP_EXTRACT" agent-hud 2>/dev/null || tar -xzf "$dl_file" -C "$TMP_EXTRACT" ./agent-hud 2>/dev/null); then
      echo "agent-hud: failed to extract agent-hud from archive ${url}" >&2
      rm -rf "$TMP_EXTRACT" "$dl_file"
      return 2
    fi
    extracted="${TMP_EXTRACT}/agent-hud"
    if [ ! -f "$extracted" ] || [ -L "$extracted" ]; then
      echo "agent-hud: archive from ${url} did not contain a regular agent-hud binary" >&2
      rm -rf "$TMP_EXTRACT" "$dl_file"
      return 2
    fi
    mv -f "$extracted" "$TMP_BIN"
    rm -rf "$TMP_EXTRACT" "$dl_file"
    if [ -n "$EXPECTED_BIN_SHA" ]; then
      if ! verify_sha256_required "$TMP_BIN" "$EXPECTED_BIN_SHA" "extracted binary (${url})"; then
        return 2
      fi
    fi
    return 0
  fi

  if [ -z "$EXPECTED_BIN_SHA" ]; then
    echo "agent-hud: refusing unverified download — no expected SHA-256 checksum available for ${VERSION}/${OS}-${ARCH}" >&2
    rm -f "$dl_file"
    return 3
  fi
  if ! verify_sha256_required "$dl_file" "$EXPECTED_BIN_SHA" "binary (${url})"; then
    return 2
  fi
  mv -f "$dl_file" "$TMP_BIN"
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
TMP_META="${BIN_DIR}/.agent-hud.meta.$$"
TMP_DL="${BIN_DIR}/.agent-hud.dl.$$"
TMP_EXTRACT="${BIN_DIR}/.agent-hud.extract.$$"
LOCK_HELD=0
cleanup() {
  rm -rf "$TMP_BIN" "$TMP_META" "$TMP_DL" "$TMP_EXTRACT"
  if [ "${LOCK_HELD:-0}" = "1" ]; then
    cur_lock="$(cat "$LOCK_FILE" 2>/dev/null || true)"
    if [ "$cur_lock" = "pid=$$" ]; then
      rm -f "$LOCK_FILE"
    fi
    LOCK_HELD=0
  fi
}
trap cleanup EXIT INT TERM

acquire_publish_lock() {
  attempt=0
  max_attempts=5
  while [ "$attempt" -lt "$max_attempts" ]; do
    attempt=$((attempt + 1))
    if (set -C; printf 'pid=%s\n' "$$" > "$LOCK_FILE") 2>/dev/null; then
      LOCK_HELD=1
      return 0
    fi
    if [ -f "$LOCK_FILE" ] && [ ! -L "$LOCK_FILE" ]; then
      raw_tok="$(tr -d ' \t\r\n' < "$LOCK_FILE" 2>/dev/null || true)"
      pid_part="${raw_tok#pid=}"
      pid_part="${pid_part%%-*}"
      if is_nonneg_int "$pid_part" && [ "$pid_part" -gt 0 ]; then
        if ! kill -0 "$pid_part" 2>/dev/null && ! ps -p "$pid_part" >/dev/null 2>&1; then
          cur_tok="$(tr -d ' \t\r\n' < "$LOCK_FILE" 2>/dev/null || true)"
          if [ "$cur_tok" = "$raw_tok" ]; then
            rm -f "$LOCK_FILE"
            continue
          fi
        fi
      fi
    fi
    if [ "$attempt" -lt "$max_attempts" ]; then
      sleep 0.1 2>/dev/null || sleep 1
    fi
  done
  echo "agent-hud: another binary install/uninstall holds ${LOCK_FILE}" >&2
  return 1
}

publish_binary() {
  src="$1"
  acquire_publish_lock || return 1
  chmod 700 "$src"
  final_sha="$(sha256_file "$src" | tr 'A-F' 'a-f')" || return 1
  if [ -z "$final_sha" ]; then
    echo "agent-hud: failed to compute SHA-256 before publish" >&2
    return 1
  fi
  now_unix="$(date +%s)"
  mv -f "$src" "$TARGET_BIN"
  printf '{"schemaVersion":1,"binaryName":"agent-hud","sha256":"%s","installedAtUnix":%s}\n' "$final_sha" "$now_unix" > "$TMP_META"
  chmod 600 "$TMP_META"
  mv -f "$TMP_META" "$META_FILE"
  return 0
}

EXPECTED_BIN_SHA="${AGENT_HUD_EXPECTED_SHA256:-$(lookup_builtin_sha256 "$VERSION" "$OS" "$ARCH")}"
EXPECTED_ARCHIVE_SHA="${AGENT_HUD_EXPECTED_ARCHIVE_SHA256:-$(lookup_builtin_archive_sha256 "$VERSION" "$OS" "$ARCH")}"

# 1. Check bundled npm optionalDependencies package binary (only when no custom URL override is set).
if [ -z "${AGENT_HUD_DOWNLOAD_URL:-}" ] && [ -z "${AGENT_HUD_DOWNLOAD_URLS:-}" ]; then
  NPM_CAND="${REPO_ROOT}/node_modules/@agent-hud/${OS}-${NPM_ARCH}/bin/agent-hud"
  if [ -f "$NPM_CAND" ]; then
    cp "$NPM_CAND" "$TMP_BIN"
    if [ -n "$EXPECTED_BIN_SHA" ] && ! verify_sha256_required "$TMP_BIN" "$EXPECTED_BIN_SHA" "$NPM_CAND"; then
      exit 1
    fi
    if ! publish_binary "$TMP_BIN"; then
      exit 1
    fi
    printf '%s\n' "$TARGET_BIN"
    exit 0
  fi
fi

# 2. Build ordered candidate URL list (archive-first on releases, with retries and backup mirrors).
NL='
'
CANDIDATE_URLS=""
if [ -n "${AGENT_HUD_DOWNLOAD_URLS:-}" ]; then
  CANDIDATE_URLS="$(normalize_list "$AGENT_HUD_DOWNLOAD_URLS")"
elif [ -n "${AGENT_HUD_DOWNLOAD_URL:-}" ]; then
  CANDIDATE_URLS="$AGENT_HUD_DOWNLOAD_URL"
else
  if command -v tar >/dev/null 2>&1; then
    ASSET="agent-hud-v${VERSION}-${OS}-${ARCH}.tar.gz"
  else
    ASSET="agent-hud-${OS}-${ARCH}"
  fi
  PRIMARY_URL="https://github.com/FlameMida/agent-hud/releases/download/v${VERSION}/${ASSET}"

  MIRROR_URLS=""
  mirrors_lc="$(printf '%s' "$MIRRORS" | tr 'A-Z' 'a-z')"
  if [ -n "$MIRRORS" ] && [ "$mirrors_lc" != "none" ] && [ "$mirrors_lc" != "off" ]; then
    MIRROR_ITEMS="$(normalize_list "$MIRRORS")"
    OLD_IFS="$IFS"
    IFS="$NL"
    set -f
    for m in $MIRROR_ITEMS; do
      set +f
      IFS="$OLD_IFS"
      if [ -n "$m" ]; then
        expanded="$(expand_mirror_url "$m" "$PRIMARY_URL")"
        if [ -n "$MIRROR_URLS" ]; then
          MIRROR_URLS="${MIRROR_URLS}${NL}${expanded}"
        else
          MIRROR_URLS="$expanded"
        fi
      fi
      IFS="$NL"
      set -f
    done
    set +f
    IFS="$OLD_IFS"
  fi

  if [ "$MIRROR_FIRST" = "1" ] && [ -n "$MIRROR_URLS" ]; then
    CANDIDATE_URLS="${MIRROR_URLS}${NL}${PRIMARY_URL}"
  elif [ -n "$MIRROR_URLS" ]; then
    CANDIDATE_URLS="${PRIMARY_URL}${NL}${MIRROR_URLS}"
  else
    CANDIDATE_URLS="$PRIMARY_URL"
  fi
fi

HAD_CHECKSUM_FAILURE=0
NO_FETCH_TOOL=0
OLD_IFS="$IFS"
IFS="$NL"
set -f
for url in $CANDIDATE_URLS; do
  set +f
  IFS="$OLD_IFS"
  [ -z "$url" ] && { IFS="$NL"; set -f; continue; }

  dl_rc=0
  download_with_retries "$url" "$TMP_DL" || dl_rc=$?
  if [ "$dl_rc" -eq 0 ]; then
    ver_rc=0
    verify_and_stage_download "$url" "$TMP_DL" || ver_rc=$?
    if [ "$ver_rc" -eq 0 ]; then
      if ! publish_binary "$TMP_BIN"; then
        exit 1
      fi
      printf '%s\n' "$TARGET_BIN"
      exit 0
    elif [ "$ver_rc" -eq 3 ]; then
      exit 1
    else
      HAD_CHECKSUM_FAILURE=1
    fi
  elif [ "$dl_rc" -eq 127 ]; then
    NO_FETCH_TOOL=1
    break
  else
    echo "agent-hud: mirror/source unreachable (${url}), trying next fallback..." >&2
  fi

  IFS="$NL"
  set -f
done
set +f
IFS="$OLD_IFS"

if [ "$HAD_CHECKSUM_FAILURE" = "1" ]; then
  echo "agent-hud: refusing unverified binary after SHA-256 verification failure across candidate sources" >&2
  exit 1
fi

rm -rf "$TMP_DL" "$TMP_BIN" "$TMP_EXTRACT"

# 3. Offline / unreachable fallback: build statically from local Go source if available.
if command -v go >/dev/null 2>&1 && [ -f "${REPO_ROOT}/go.mod" ] && [ -d "${REPO_ROOT}/cmd/agent-hud" ]; then
  (
    cd "$REPO_ROOT"
    CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/FlameMida/agent-hud/internal/adapter/inbound/cli.Version=${VERSION}" \
      -o "$TMP_BIN" ./cmd/agent-hud
  )
  if ! publish_binary "$TMP_BIN"; then
    exit 1
  fi
  printf '%s\n' "$TARGET_BIN"
  exit 0
fi

if [ "$NO_FETCH_TOOL" = "1" ]; then
  echo "agent-hud: no curl/wget available and local Go toolchain/source fallback unavailable" >&2
else
  echo "agent-hud: failed to download binary from all candidate sources and local Go toolchain/source fallback unavailable" >&2
fi
exit 1
