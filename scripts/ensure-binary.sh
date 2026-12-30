#!/bin/sh
# ensure-binary.sh — Verified fail-closed bootstrap for the static agent-hud Go binary.
# Order: (1) already verified managed exact/newer version in stable data dir (when no tx/lock/invalidated-gen),
# (2) bundled npm optionalDependencies,
# (3) compressed release archive (.tar.gz) download with retries & backup mirrors + mandatory
#     fail-closed SHA-256 verification, (4) offline local `go build` fallback.
# Publish protocol: L1a (SH) -> L1b (SH) -> bin/agent-hud-publish.flock (EX) -> exact-target hardlink
# compat bin/agent-hud.lock -> 5-state 14-row tx recovery -> provenance-first -> SemVer anti-downgrade ->
# transactional sibling publish with 16-hex publishGenId.
set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
REPO_ROOT="${AGENT_HUD_REPO_ROOT:-$(dirname -- "$SCRIPT_DIR")}"
VERSION="${AGENT_HUD_VERSION:-2.3.0}"

# Strict fail-closed AGENT_HUD_DATA_DIR validation (preserving trailing spaces, never falling back to $HOME).
validate_abs_posix_dir() {
  raw="$1"
  label="$2"
  if [ -z "$raw" ]; then
    echo "agent-hud: refusing to install binary — ${label} is empty" >&2
    exit 1
  fi
  trimmed="$(printf '%s' "$raw" | tr -d ' \t')"
  if [ -z "$trimmed" ]; then
    echo "agent-hud: refusing to install binary — ${label} is whitespace-only" >&2
    exit 1
  fi
  _nl='
'
  _cr="$(printf '\r')"
  case "$raw" in
    *"$_nl"*|*"$_cr"*)
      echo "agent-hud: refusing to install binary — ${label} contains control characters" >&2
      exit 1
      ;;
  esac
  case "$raw" in
    /*) ;;
    *)
      echo "agent-hud: refusing to install binary — ${label} must be an absolute path (${raw})" >&2
      exit 1
      ;;
  esac
}

if [ -n "${AGENT_HUD_DATA_DIR:-}" ]; then
  validate_abs_posix_dir "$AGENT_HUD_DATA_DIR" "AGENT_HUD_DATA_DIR"
  DATA_DIR="$AGENT_HUD_DATA_DIR"
else
  if [ -n "${XDG_DATA_HOME:-}" ]; then
    validate_abs_posix_dir "$XDG_DATA_HOME" "XDG_DATA_HOME"
    DATA_DIR="${XDG_DATA_HOME}/agent-hud"
  else
    validate_abs_posix_dir "${HOME:-}" "HOME"
    DATA_DIR="${HOME}/.local/share/agent-hud"
  fi
fi

if [ -e "${DATA_DIR}/.git" ] || [ -e "${DATA_DIR}/go.mod" ] || [ -e "${DATA_DIR}/Makefile" ]; then
  echo "agent-hud: refusing to install binary into repository checkout directory (${DATA_DIR})" >&2
  exit 1
fi

BIN_DIR="${DATA_DIR}/bin"
TARGET_BIN="${BIN_DIR}/agent-hud"
LOCK_FILE="${BIN_DIR}/agent-hud.lock"
META_FILE="${BIN_DIR}/.agent-hud-managed.json"
TX_FILE="${BIN_DIR}/.agent-hud-publish-tx.json"
INV_FILE="${BIN_DIR}/.agent-hud-gen-invalidated.json"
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
    "2.1.0:darwin:amd64") echo "2851d263b817ef02f36f7c566412a56f5f383a3c46f1d20f843d450689a9fe85" ;;
    "2.1.0:darwin:arm64") echo "59c05883df5cd29fdb9b070249ae230dbef78c6a079b2b313489fe50d48d814d" ;;
    "2.1.0:linux:amd64") echo "39f80f27a8a4b036daba04797a6bac49ceb08b61133b7f07b9fc1ac59fca1d18" ;;
    "2.1.0:linux:arm64") echo "988be9053cd139c97bd4bdc6f70a6ec0c04c18b392bd17b0f4c6dda840de4edd" ;;
    "2.2.0:darwin:amd64") echo "acb7bc25f132495f9e3ca13c897319058a44ab7ab4052b7ec96ee71a3260b3be" ;;
    "2.2.0:darwin:arm64") echo "0515f0b0df3bb8fddbbe02ecb37152c2730130c9ead6bec375ce1e44c6cbf2a6" ;;
    "2.2.0:linux:amd64") echo "748a2398dfa650805906c990fed9e568e3e90450c746ec36c392c672d1fd9281" ;;
    "2.2.0:linux:arm64") echo "4deb6da6f494e112a15fd0c47d8ae93fb6828b4bb8c22760c6628b4caa2c5a72" ;;
    "2.3.0:darwin:amd64") echo "819b4c25e557508584277253c45d834c17df3f4f569b87152901e6c65705fe5f" ;;
    "2.3.0:darwin:arm64") echo "c20f914fc0eb6d044a946e03e0ccb6e3bd1a891307d595c3d7ec197133ac956a" ;;
    "2.3.0:linux:amd64") echo "3dd2ec1aaca2363503db0c90c564bc8341022468817c08c1d444fc058422bbd6" ;;
    "2.3.0:linux:arm64") echo "f91b204fb134463c3d7af66819ac03edd34dcbfcc5d9fc6a8f9c00370cc8928f" ;;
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
    "2.1.0:darwin:amd64") echo "3fd93b3b43648eaa2181abdc2033fa7ebffd7a7476354cbec61ca9ddfe3e5954" ;;
    "2.1.0:darwin:arm64") echo "e525b14299419240f97b7d686b14deb78df39efb78cbedf85db24e8305027ba2" ;;
    "2.1.0:linux:amd64") echo "c42481289519508beae95ad9850ddbae1f2211a21cab99fc77e4dead9a0dfd12" ;;
    "2.1.0:linux:arm64") echo "9c238e53e779ae1e751ae6296f5c397559c052c32e10c6f9038997b63de76f6f" ;;
    "2.2.0:darwin:amd64") echo "10acb7ae27ebeba54b62fba0f64a9a729dde575263cc1fd57e1319ee1b50287a" ;;
    "2.2.0:darwin:arm64") echo "9ed8f7fce692af0ac742f7f862710a88b1d79508f93bc6fe10f3fdd03c537adc" ;;
    "2.2.0:linux:amd64") echo "2f6603f734b7616aed717919ccdf66af121896f5009828f87040dc6778115660" ;;
    "2.2.0:linux:arm64") echo "25eb2d4d28469616c5ce7c1d6805b28effc2230761984344bccea11fe5a3f86c" ;;
    "2.3.0:darwin:amd64") echo "82874d22f2d779fd6c3cc80b5a713fbe9d089429d5d33980eb3d58b921b61599" ;;
    "2.3.0:darwin:arm64") echo "62d12ab7aca48d4f9ec2f2371282ae6ceb564fcb53cbefd07072bcebdcdde750" ;;
    "2.3.0:linux:amd64") echo "5e4fd1756d4e147960de564953cb0c52b422029ca84c470f17c93ffb6f70135f" ;;
    "2.3.0:linux:arm64") echo "bf57b204a995ee462ff07da26634f19f71dabdedaef129092fae5fc8be7a302f" ;;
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

# Strict fast-path probe: ONLY triggers when NO tx, NO lock, NO invalidated-gen record exist,
# TARGET_BIN is a regular non-symlink matching .agent-hud-managed.json live SHA-256,
# AND its --version is >= VERSION. Never executes unmanaged binaries!
fast_path_verified_up_to_date() {
  if [ "$FORCE" = "1" ]; then
    return 1
  fi
  if [ -e "$TX_FILE" ] || [ -L "$TX_FILE" ] || [ -e "$LOCK_FILE" ] || [ -L "$LOCK_FILE" ] || [ -e "$INV_FILE" ] || [ -L "$INV_FILE" ]; then
    return 1
  fi
  if [ ! -f "$TARGET_BIN" ] || [ -L "$TARGET_BIN" ] || [ ! -x "$TARGET_BIN" ]; then
    return 1
  fi
  if [ ! -f "$META_FILE" ] || [ -L "$META_FILE" ]; then
    return 1
  fi
  live_sha="$(sha256_file "$TARGET_BIN" 2>/dev/null | tr 'A-F' 'a-f')" || return 1
  [ -n "$live_sha" ] || return 1
  if command -v perl >/dev/null 2>&1 && perl -MJSON::PP -e 'exit 0' 2>/dev/null; then
    perl -MJSON::PP -e '
      my ($meta_path, $live_sha, $bin_path, $want_ver) = @ARGV;
      open my $fh, "<", $meta_path or exit 1;
      local $/; my $raw = <$fh>; close $fh;
      my $m = eval { JSON::PP::decode_json($raw) };
      exit 1 if !$m || ref($m) ne "HASH";
      exit 1 if ($m->{schemaVersion} // 0) != 1;
      exit 1 if ($m->{binaryName} // "") ne "agent-hud";
      exit 1 if lc($m->{sha256} // "") ne lc($live_sha);
      my $out = "";
      if (open my $p, "-|", $bin_path, "--version") { local $/; $out = <$p> // ""; close $p; }
      exit 1 unless $out =~ /agent-hud\s+v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?(?:\s|$)/;
      my ($a1,$a2,$a3,$apre) = ($1+0,$2+0,$3+0,$4 // "");
      exit 1 unless $want_ver =~ /^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?$/;
      my ($b1,$b2,$b3,$bpre) = ($1+0,$2+0,$3+0,$4 // "");
      my $cmp = ($a1 <=> $b1) || ($a2 <=> $b2) || ($a3 <=> $b3);
      if ($cmp == 0) {
        if ($apre ne "" && $bpre eq "") { $cmp = -1; }
        elsif ($apre eq "" && $bpre ne "") { $cmp = 1; }
        elsif ($apre ne $bpre) { $cmp = ($apre cmp $bpre); }
      }
      exit($cmp >= 0 ? 0 : 1);
    ' "$META_FILE" "$live_sha" "$TARGET_BIN" "$VERSION" 2>/dev/null
    return $?
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c '
import json, re, subprocess, sys
meta_path, live_sha, bin_path, want_ver = sys.argv[1:5]
try:
    with open(meta_path, "rb") as f:
        m = json.loads(f.read().decode("utf-8"))
    if not isinstance(m, dict) or m.get("schemaVersion") != 1 or m.get("binaryName") != "agent-hud" or str(m.get("sha256", "")).lower() != live_sha.lower():
        sys.exit(1)
    out = subprocess.check_output([bin_path, "--version"], stderr=subprocess.DEVNULL, timeout=5).decode("utf-8", "replace")
    mm = re.search(r"agent-hud\s+v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?(?:\s|$)", out)
    wm = re.match(r"^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?$", want_ver)
    if not mm or not wm:
        sys.exit(1)
    a = (int(mm.group(1)), int(mm.group(2)), int(mm.group(3)), 1 if not mm.group(4) else 0, mm.group(4) or "")
    b = (int(wm.group(1)), int(wm.group(2)), int(wm.group(3)), 1 if not wm.group(4) else 0, wm.group(4) or "")
    sys.exit(0 if a >= b else 1)
except Exception:
    sys.exit(1)
' "$META_FILE" "$live_sha" "$TARGET_BIN" "$VERSION" 2>/dev/null
    return $?
  fi
  return 1
}

# Publish engine: L1a SH -> L1b SH -> bin/agent-hud-publish.flock EX -> exact-target hardlink
# compat bin/agent-hud.lock -> 5-state 14-row tx recovery -> provenance-first -> SemVer anti-downgrade ->
# transactional sibling publish with 16-hex publishGenId.
publish_binary_perl() {
  perl - "$DATA_DIR" "$BIN_DIR" "$1" "$VERSION" "$FORCE" <<'PERL_EOF'
use strict;
use warnings;
use Fcntl qw(:DEFAULT :flock);
use POSIX qw(errno_h);
use Digest::SHA;
use JSON::PP;
use Time::HiRes qw(sleep time);

my ($data_dir, $bin_dir, $src_tmp, $target_ver, $force_flag) = @ARGV;
my $target_name = "agent-hud";
my $target_path = "$bin_dir/$target_name";
my $meta_path   = "$bin_dir/.agent-hud-managed.json";
my $tx_path     = "$bin_dir/.agent-hud-publish-tx.json";
my $inv_path    = "$bin_dir/.agent-hud-gen-invalidated.json";
my $lock_path   = "$bin_dir/agent-hud.lock";
my $pub_flock   = "$bin_dir/agent-hud-publish.flock";
my $l1a_flock   = "$data_dir/lifecycle-data.flock";
my $l1b_flock   = "$bin_dir/lifecycle-binary.flock";
my $max_inv_bytes = 65536;

sub fail {
  my ($msg) = @_;
  print STDERR "agent-hud: $msg\n";
  exit 1;
}

sub is_hex16 { defined($_[0]) && $_[0] =~ /^[0-9a-f]{16}$/ }
sub is_hex64 { defined($_[0]) && $_[0] =~ /^[0-9a-f]{64}$/ }

sub rand_hex {
  my ($nbytes) = @_;
  my $buf = "";
  if (open my $uf, "<:raw", "/dev/urandom") {
    read($uf, $buf, $nbytes);
    close $uf;
  }
  if (length($buf) < $nbytes) {
    $buf .= pack("C", int(rand(256))) while length($buf) < $nbytes;
  }
  return unpack("H*", substr($buf, 0, $nbytes));
}

sub sha256_file_reg {
  my ($p) = @_;
  my @st = lstat($p);
  return (0, undef, undef) if !@st;
  return (1, undef, "symlink or non-regular file: $p") if (-l _ || !-f _);
  open my $fh, "<:raw", $p or return (1, undef, "open $p: $!");
  my $sha = Digest::SHA->new(256);
  $sha->addfile($fh);
  close $fh;
  return (1, lc($sha->hexdigest), undef);
}

sub read_file_raw {
  my ($p) = @_;
  open my $fh, "<:raw", $p or return (undef, "open $p: $!");
  local $/;
  my $raw = <$fh>;
  close $fh;
  return ($raw, undef);
}

sub write_atomic_file {
  my ($path, $bytes, $mode) = @_;
  my $tmp = "$bin_dir/.agent-hud.atmp.$$." . rand_hex(4);
  sysopen(my $fh, $tmp, O_CREAT|O_EXCL|O_WRONLY, $mode) or return "create $tmp: $!";
  binmode($fh);
  my $off = 0;
  while ($off < length($bytes)) {
    my $w = syswrite($fh, $bytes, length($bytes) - $off, $off);
    if (!defined $w) {
      close $fh; unlink $tmp;
      return "write $tmp: $!";
    }
    $off += $w;
  }
  chmod($mode, $tmp);
  eval { require IO::Handle; $fh->sync(); };
  close($fh) or do { unlink $tmp; return "close $tmp: $!"; };
  if (!rename($tmp, $path)) {
    my $e = $!;
    unlink $tmp;
    return "rename $tmp -> $path: $e";
  }
  return undef;
}

sub parse_strict_lock_token {
  my ($raw) = @_;
  return (0, 0, 0) if !defined($raw) || $raw eq "";
  if ($raw =~ /^pid=([1-9][0-9]*)-modern-([0-9]+)-([0-9a-zA-Z]+)\r?\n\z/) {
    return (int($1), 1, 1);
  }
  if ($raw =~ /^pid=([1-9][0-9]*)\r?\n\z/) {
    return (int($1), 0, 1);
  }
  if ($raw =~ /^([1-9][0-9]*)-([0-9]+)-([0-9]+)\r?\n\z/) {
    return (int($1), 0, 1);
  }
  return (0, 0, 0);
}

sub probe_pid {
  my ($pid) = @_;
  return "unknown" if !$pid || $pid <= 0;
  if (kill(0, $pid)) {
    return "alive";
  }
  return "alive" if $! == EPERM;
  return "dead"  if $! == ESRCH;
  return "unknown";
}

sub verify_lock_unchanged {
  my ($exp_dev, $exp_ino, $exp_tok) = @_;
  my @st = lstat($lock_path);
  return 0 if !@st || -l _ || !-f _;
  return 0 if $st[0] != $exp_dev || $st[1] != $exp_ino;
  my ($cur, $err) = read_file_raw($lock_path);
  return 0 if defined($err) || !defined($cur);
  return $cur eq $exp_tok ? 1 : 0;
}

sub load_invalidated_gens {
  my @st = lstat($inv_path);
  return ({}, undef) if !@st;
  return (undef, "unrecoverable publish tx: .agent-hud-gen-invalidated.json is symlink or non-regular") if (-l _ || !-f _);
  return (undef, "unrecoverable publish tx: .agent-hud-gen-invalidated.json exceeds 64 KiB") if $st[7] > $max_inv_bytes;
  my ($raw, $rerr) = read_file_raw($inv_path);
  return (undef, "unrecoverable publish tx: $rerr") if defined($rerr);
  return (undef, "unrecoverable publish tx: .agent-hud-gen-invalidated.json exceeds 64 KiB") if length($raw) > $max_inv_bytes;
  my $doc = eval { JSON::PP::decode_json($raw) };
  return (undef, "unrecoverable publish tx: corrupt .agent-hud-gen-invalidated.json") if !$doc || ref($doc) ne "HASH";
  return (undef, "unrecoverable publish tx: invalid schemaVersion in .agent-hud-gen-invalidated.json") if ($doc->{schemaVersion} // 0) != 1;
  my $arr = $doc->{invalidatedPublishGenIds};
  return (undef, "unrecoverable publish tx: invalid invalidatedPublishGenIds") if ref($arr) ne "ARRAY";
  my %set;
  for my $id (@$arr) {
    return (undef, "unrecoverable publish tx: invalid hex id in .agent-hud-gen-invalidated.json") if !is_hex16($id);
    $set{$id} = 1;
  }
  return (\%set, undef);
}

sub record_invalidated_gens {
  my (@add) = @_;
  my ($set, $err) = load_invalidated_gens();
  return $err if defined($err);
  my $changed = 0;
  for my $id (@add) {
    if (is_hex16($id) && !$set->{$id}) {
      $set->{$id} = 1;
      $changed = 1;
    }
  }
  return undef if !$changed && !@add;
  my @sorted = sort keys %$set;
  my $json = JSON::PP->new->utf8->canonical(1)->encode({
    schemaVersion => 1,
    invalidatedPublishGenIds => \@sorted,
  }) . "\n";
  if (length($json) > $max_inv_bytes) {
    return "unrecoverable publish tx: .agent-hud-gen-invalidated.json exceeds 64 KiB capacity limit";
  }
  return write_atomic_file($inv_path, $json, 0600);
}

sub collect_gens_readonly {
  my %seen;
  my @out;
  for my $p ($meta_path, $tx_path) {
    my @st = lstat($p);
    next if !@st || -l _ || !-f _;
    my ($raw, $rerr) = read_file_raw($p);
    return (undef, $rerr) if defined($rerr);
    my $doc = eval { JSON::PP::decode_json($raw) };
    next if !$doc || ref($doc) ne "HASH";
    for my $k (qw(publishGenId oldPublishGenId newPublishGenId)) {
      my $v = $doc->{$k};
      if (is_hex16($v) && !$seen{$v}) {
        $seen{$v} = 1;
        push @out, $v;
      }
    }
  }
  return (\@out, undef);
}

sub inspect_managed_meta {
  my @st = lstat($meta_path);
  return (undef, 0, undef) if !@st;
  return (undef, 1, "unrecoverable publish tx: .agent-hud-managed.json is symlink or non-regular") if (-l _ || !-f _);
  my ($raw, $rerr) = read_file_raw($meta_path);
  return (undef, 1, "unrecoverable publish tx: $rerr") if defined($rerr);
  my $m = eval { JSON::PP::decode_json($raw) };
  return (undef, 1, "unrecoverable publish tx: corrupt .agent-hud-managed.json") if !$m || ref($m) ne "HASH";
  my $pg = $m->{publishGenId} // "";
  if (($m->{schemaVersion} // 0) != 1 || !($m->{binaryName} // "") || !is_hex64($m->{sha256}) || ($pg ne "" && !is_hex16($pg))) {
    return (undef, 1, "unrecoverable publish tx: invalid .agent-hud-managed.json schema");
  }
  return ($m, 1, undef);
}

sub write_managed_meta {
  my ($sha, $pub_gen) = @_;
  my %doc = (
    schemaVersion   => 1,
    binaryName      => $target_name,
    sha256          => $sha,
    installedAtUnix => int(CORE::time()),
  );
  $doc{publishGenId} = $pub_gen if defined($pub_gen) && $pub_gen ne "";
  my $json = JSON::PP->new->utf8->canonical(1)->encode(\%doc) . "\n";
  return write_atomic_file($meta_path, $json, 0600);
}

sub write_tx {
  my ($tx) = @_;
  my $json = JSON::PP->new->utf8->canonical(1)->encode($tx) . "\n";
  return write_atomic_file($tx_path, $json, 0600);
}

sub remove_verified_tmp {
  my ($tmp_name, $want_sha) = @_;
  my $p = "$bin_dir/$tmp_name";
  my ($ex, $sha, $err) = sha256_file_reg($p);
  return "unrecoverable publish tx: verify tmp: $err" if defined($err);
  return undef if !$ex;
  return "unrecoverable publish tx: tmp SHA mismatch before delete" if $sha ne $want_sha;
  unlink($p) or return "unlink $p: $!";
  return undef;
}

# Acquire Tier 1 L1a SH -> L1b SH (0ms non-blocking).
sysopen(my $l1a_fh, $l1a_flock, O_CREAT|O_RDWR, 0600) or fail("open $l1a_flock: $!");
flock($l1a_fh, LOCK_SH | LOCK_NB) or fail("uninstall in progress (L1a locked)");

sysopen(my $l1b_fh, $l1b_flock, O_CREAT|O_RDWR, 0600) or fail("open $l1b_flock: $!");
flock($l1b_fh, LOCK_SH | LOCK_NB) or fail("uninstall in progress (L1b locked)");

# Acquire Tier 2 publish.flock EX + compat bin/agent-hud.lock (exact-target CORE::link).
my $pub_fh;
my $held_tok = "";
my ($held_dev, $held_ino) = (0, 0);
my $held_compat = 0;

END {
  if ($held_compat) {
    if (verify_lock_unchanged($held_dev, $held_ino, $held_tok)) {
      unlink($lock_path);
    }
    $held_compat = 0;
  }
  close($pub_fh) if $pub_fh;
  close($l1b_fh) if $l1b_fh;
  close($l1a_fh) if $l1a_fh;
}

my $deadline = time() + 2.0;
my $last_lock_err = "publish lock busy";
while (1) {
  sysopen($pub_fh, $pub_flock, O_CREAT|O_RDWR, 0600) or fail("open $pub_flock: $!");
  if (!flock($pub_fh, LOCK_EX | LOCK_NB)) {
    close($pub_fh); $pub_fh = undef;
    $last_lock_err = "publish lock held by another active process";
    last if time() >= $deadline;
    sleep(0.02);
    next;
  }

  my $tok = "pid=$$-modern-" . int(CORE::time()) . "-" . rand_hex(4) . "\n";
  my $ltmp = "$bin_dir/.agent-hud.lock.tmp.$$." . rand_hex(4);
  sysopen(my $tfh, $ltmp, O_CREAT|O_EXCL|O_WRONLY, 0600) or fail("create $ltmp: $!");
  syswrite($tfh, $tok) == length($tok) or do { close $tfh; unlink $ltmp; fail("write $ltmp: $!"); };
  eval { require IO::Handle; $tfh->sync(); };
  my @tst = stat($tfh);
  close($tfh);

  my $linked = CORE::link($ltmp, $lock_path);
  my $link_errno = $!;
  if ($linked) {
    my @lst = lstat($lock_path);
    unlink($ltmp);
    if (!@lst || -l _ || !-f _ || $lst[0] != $tst[0] || $lst[1] != $tst[1]) {
      fail("publish lock unverifiable after hardlink");
    }
    $held_tok = $tok;
    ($held_dev, $held_ino) = ($lst[0], $lst[1]);
    $held_compat = 1;
    last;
  }
  unlink($ltmp);

  if (!lstat($lock_path) && ($link_errno == ENOTSUP || $link_errno == ENOSYS || $link_errno == EPERM || $link_errno == EXDEV)) {
    # Hardlink unsupported fallback: O_CREAT|O_EXCL only when target does not exist.
    if (sysopen(my $efh, $lock_path, O_CREAT|O_EXCL|O_WRONLY, 0600)) {
      syswrite($efh, $tok);
      eval { require IO::Handle; $efh->sync(); };
      my @lst = stat($efh);
      close($efh);
      $held_tok = $tok;
      ($held_dev, $held_ino) = ($lst[0], $lst[1]);
      $held_compat = 1;
      last;
    }
  }

  # bin/agent-hud.lock already exists: inspect strictly without following symlinks!
  my @est = lstat($lock_path);
  if (!@est) {
    close($pub_fh); $pub_fh = undef;
    last if time() >= $deadline;
    sleep(0.01);
    next;
  }
  if (-l _ || !-f _) {
    close($pub_fh); $pub_fh = undef;
    $last_lock_err = "publish lock is unverifiable (symlink or directory)";
    last if time() >= $deadline;
    sleep(0.02);
    next;
  }
  my ($eraw, $rerr) = read_file_raw($lock_path);
  if (defined($rerr)) {
    close($pub_fh); $pub_fh = undef;
    $last_lock_err = "publish lock is unverifiable ($rerr)";
    last if time() >= $deadline;
    sleep(0.02);
    next;
  }
  my ($epid, $is_modern, $tok_ok) = parse_strict_lock_token($eraw);
  if (!$tok_ok) {
    close($pub_fh); $pub_fh = undef;
    $last_lock_err = "publish lock is unverifiable (empty or malformed token)";
    last if time() >= $deadline;
    sleep(0.02);
    next;
  }
  my $live = probe_pid($epid);
  if ($live eq "alive") {
    close($pub_fh); $pub_fh = undef;
    $last_lock_err = "another binary install/uninstall holds $lock_path (pid=$epid)";
    last if time() >= $deadline;
    sleep(0.02);
    next;
  }
  if ($live eq "unknown") {
    close($pub_fh); $pub_fh = undef;
    $last_lock_err = "publish lock is unverifiable (pid=$epid liveness unknown)";
    last if time() >= $deadline;
    sleep(0.02);
    next;
  }

  # LockDead
  if ($is_modern) {
    if (verify_lock_unchanged($est[0], $est[1], $eraw)) {
      if (!unlink($lock_path) && $! != ENOENT) {
        close($pub_fh); $pub_fh = undef;
        fail("unlink stale modern lock $lock_path: $!");
      }
    }
    close($pub_fh); $pub_fh = undef;
    $last_lock_err = "publish lock contended during dead-lock reclaim";
    last if time() >= $deadline;
    sleep(0.02);
    next;
  }

  # Legacy dead lock: Step (a) read-only collect + write .agent-hud-gen-invalidated.json
  my ($collected, $cerr) = collect_gens_readonly();
  if (defined($cerr)) {
    close($pub_fh); $pub_fh = undef;
    fail("legacy lock reclaim read failed: $cerr");
  }
  if (!verify_lock_unchanged($est[0], $est[1], $eraw)) {
    close($pub_fh); $pub_fh = undef;
    $last_lock_err = "publish lock replaced during legacy dead-lock reclaim";
    last if time() >= $deadline;
    sleep(0.02);
    next;
  }
  if (@$collected > 0) {
    my $ierr = record_invalidated_gens(@$collected);
    if (defined($ierr)) {
      close($pub_fh); $pub_fh = undef;
      fail($ierr);
    }
  } else {
    my (undef, $ierr) = load_invalidated_gens();
    if (defined($ierr)) {
      close($pub_fh); $pub_fh = undef;
      fail($ierr);
    }
  }
  # Step (b) legacy dead lock coexisting with .agent-hud-publish-tx.json -> fail closed!
  if (lstat($tx_path) || $! != ENOENT) {
    close($pub_fh); $pub_fh = undef;
    fail("unrecoverable publish tx: legacy dead lock coexists with .agent-hud-publish-tx.json");
  }
  # Step (c) tight-to-delete re-verify
  if (verify_lock_unchanged($est[0], $est[1], $eraw)) {
    if (!unlink($lock_path) && $! != ENOENT) {
      close($pub_fh); $pub_fh = undef;
      fail("unlink stale legacy lock $lock_path: $!");
    }
  }
  close($pub_fh); $pub_fh = undef;
  $last_lock_err = "publish lock contended during legacy dead-lock reclaim";
  last if time() >= $deadline;
  sleep(0.02);
}

fail($last_lock_err) if !$held_compat;

# --- RecoverInterruptedPublishTx (5-state 14-row POSIX closed truth table) ---
my ($inv_set, $inv_err) = load_invalidated_gens();
fail($inv_err) if defined($inv_err);

if (lstat($tx_path)) {
  fail("unrecoverable publish tx: .agent-hud-publish-tx.json is symlink or non-regular") if (-l _ || !-f _);
  my ($tx_raw, $tx_rerr) = read_file_raw($tx_path);
  fail("unrecoverable publish tx: $tx_rerr") if defined($tx_rerr);
  my $tx = eval { JSON::PP::decode_json($tx_raw) };
  fail("unrecoverable publish tx: corrupt tx JSON") if !$tx || ref($tx) ne "HASH";

  my $st      = $tx->{state} // "";
  my $tx_id   = $tx->{txId} // "";
  my $tname   = $tx->{targetName} // "";
  my $oname   = $tx->{oldName} // "";
  my $tmpname = $tx->{tmpName} // "";
  my $osha    = $tx->{oldSha256} // "";
  my $nsha    = $tx->{newSha256} // "";
  my $ogen    = $tx->{oldPublishGenId} // "";
  my $ngen    = $tx->{newPublishGenId} // "";

  fail("unrecoverable publish tx: invalid schemaVersion") if ($tx->{schemaVersion} // 0) != 1;
  fail("unrecoverable publish tx: invalid txId/newPublishGenId") if !is_hex16($tx_id) || !is_hex16($ngen);
  fail("unrecoverable publish tx: invalid oldPublishGenId") if $ogen ne "" && !is_hex16($ogen);
  fail("unrecoverable publish tx: unknown state $st") if $st !~ /^(prepared|old_moved|new_activated|provenance_committed|rollback_pending)$/;
  fail("unrecoverable publish tx: invalid targetName $tname") if $tname ne $target_name;
  fail("unrecoverable publish tx: oldName must be empty on POSIX") if $oname ne "";
  fail("unrecoverable publish tx: invalid tmpName $tmpname") if $tmpname !~ /^\.agent-hud\.upd\.[0-9]+\.[0-9]+\.[0-9a-f]{4}$/;
  fail("unrecoverable publish tx: invalid sha256") if !is_hex64($nsha) || ($osha ne "" && !is_hex64($osha));
  fail("unrecoverable publish tx: distinct names violated") if $tname eq $tmpname;
  fail("unrecoverable publish tx: old_moved invalid on POSIX") if $st eq "old_moved";
  fail("unrecoverable publish tx: references invalidated publishGenId") if ($ogen ne "" && $inv_set->{$ogen}) || $inv_set->{$ngen};

  my ($tex, $tsha, $terr) = sha256_file_reg($target_path);
  fail("unrecoverable publish tx: $terr") if defined($terr);
  my ($tmpex, $tmpsha, $tmperr) = sha256_file_reg("$bin_dir/$tmpname");
  fail("unrecoverable publish tx: $tmperr") if defined($tmperr);
  my ($lmeta, $mex, $merr) = inspect_managed_meta();
  fail($merr) if defined($merr);

  my $meta_matches = sub {
    my ($ws, $wg) = @_;
    return $mex && ($lmeta->{binaryName} // "") eq $target_name && lc($lmeta->{sha256} // "") eq lc($ws) && ($lmeta->{publishGenId} // "") eq $wg;
  };
  my $tmp_ok_or_absent = !$tmpex || $tmpsha eq $nsha;

  my $persist_rollback = sub {
    return if $tx->{state} eq "rollback_pending";
    $tx->{state} = "rollback_pending";
    my $e = write_tx($tx);
    fail("persist rollback_pending: $e") if defined($e);
  };
  my $roll_forward = sub {
    if ($osha eq "") {
      fail("unrecoverable publish tx: fresh roll-forward meta mismatch") if $mex && !$meta_matches->($nsha, $ngen);
    } else {
      fail("unrecoverable publish tx: upgrade roll-forward meta mismatch") if !$meta_matches->($osha, $ogen) && !$meta_matches->($nsha, $ngen);
    }
    my $we = write_managed_meta($nsha, $ngen);
    fail("roll-forward write meta: $we") if defined($we);
    $tx->{state} = "provenance_committed";
    my $te = write_tx($tx);
    fail("roll-forward write tx: $te") if defined($te);
    unlink($tx_path) or fail("unlink tx: $!");
  };

  my $recovered = 0;
  if ($st eq "rollback_pending") {
    if ($osha eq "" && !$tex && $tmp_ok_or_absent) {
      fail("unrecoverable publish tx: unexpected meta on fresh rollback") if $mex;
      if ($tmpex) { my $e = remove_verified_tmp($tmpname, $nsha); fail($e) if defined($e); }
      unlink($tx_path) or fail("unlink tx: $!");
      $recovered = 1;
    } elsif ($osha ne "" && $tex && $tsha eq $osha && $tmp_ok_or_absent) {
      fail("unrecoverable publish tx: upgrade rollback meta mismatch") if !$meta_matches->($osha, $ogen);
      if ($tmpex) { my $e = remove_verified_tmp($tmpname, $nsha); fail($e) if defined($e); }
      unlink($tx_path) or fail("unlink tx: $!");
      $recovered = 1;
    }
  } elsif ($st eq "prepared") {
    if ($osha ne "" && $tex && $tsha eq $osha && $tmpex && $tmpsha eq $nsha) {
      fail("unrecoverable publish tx: upgrade rollback meta mismatch") if !$meta_matches->($osha, $ogen);
      $persist_rollback->();
      my $e = remove_verified_tmp($tmpname, $nsha); fail($e) if defined($e);
      unlink($tx_path) or fail("unlink tx: $!");
      $recovered = 1;
    } elsif ($osha eq "" && !$tex && $tmp_ok_or_absent) {
      fail("unrecoverable publish tx: unexpected meta on fresh rollback") if $mex;
      $persist_rollback->();
      if ($tmpex) { my $e = remove_verified_tmp($tmpname, $nsha); fail($e) if defined($e); }
      unlink($tx_path) or fail("unlink tx: $!");
      $recovered = 1;
    } elsif ($tex && $tsha eq $nsha && !$tmpex) {
      $roll_forward->();
      $recovered = 1;
    }
  } elsif ($st eq "new_activated") {
    if ($tex && $tsha eq $nsha && !$tmpex) {
      $roll_forward->();
      $recovered = 1;
    }
  } elsif ($st eq "provenance_committed") {
    if ($tex && $tsha eq $nsha && !$tmpex && $meta_matches->($nsha, $ngen)) {
      unlink($tx_path) or fail("unlink tx: $!");
      $recovered = 1;
    }
  }
  fail("unrecoverable publish tx: state $st does not match any valid recovery row") if !$recovered;
} elsif ($! != ENOENT) {
  fail("unrecoverable publish tx: lstat $tx_path: $!");
}

# --- Candidate SHA-256 ---
chmod(0755, $src_tmp);
my ($sex, $new_sha, $serr) = sha256_file_reg($src_tmp);
fail("candidate binary error: " . ($serr // "missing")) if !$sex || defined($serr);

# --- Provenance-First Target Inspection (ZERO --version exec on unmanaged binaries, even with FORCE=1!) ---
my ($tex, $old_sha, $terr) = sha256_file_reg($target_path);
fail("unmanaged_binary: $terr") if defined($terr);
my ($live_meta, $meta_ex, $meta_err) = inspect_managed_meta();
my $old_pub_gen = "";
my $dangling_pub_gen = "";

if ($tex) {
  if (defined($meta_err) || !$meta_ex || ($live_meta->{binaryName} // "") ne $target_name || lc($live_meta->{sha256} // "") ne lc($old_sha)) {
    fail("unmanaged_binary: refusing to execute or overwrite existing target without matching .agent-hud-managed.json");
  }
  $old_pub_gen = $live_meta->{publishGenId} // "";

  # Anti-downgrade check when FORCE != 1 (target is now provenance-verified!)
  if ($force_flag ne "1") {
    my $ver_out = "";
    if (open my $vp, "-|", $target_path, "--version") {
      local $/; $ver_out = <$vp> // ""; close $vp;
    }
    if ($ver_out =~ /agent-hud\s+v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?(?:\s|$)/) {
      my ($a1,$a2,$a3,$apre) = ($1+0,$2+0,$3+0,$4 // "");
      if ($target_ver =~ /^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?$/) {
        my ($b1,$b2,$b3,$bpre) = ($1+0,$2+0,$3+0,$4 // "");
        my $cmp = ($a1 <=> $b1) || ($a2 <=> $b2) || ($a3 <=> $b3);
        if ($cmp == 0) {
          if ($apre ne "" && $bpre eq "") { $cmp = -1; }
          elsif ($apre eq "" && $bpre ne "") { $cmp = 1; }
          elsif ($apre ne $bpre) { $cmp = ($apre cmp $bpre); }
        }
        if ($cmp > 0 || ($cmp == 0 && lc($old_sha) eq lc($new_sha))) {
          unlink($src_tmp);
          exit 0;
        }
      }
    }
  }

  # Step 0 upgrade normalization: clear invalidated oldPublishGenId BEFORE writing prepared tx!
  if ($old_pub_gen ne "" && $inv_set->{$old_pub_gen}) {
    my $ne = write_managed_meta($old_sha, "");
    fail("normalize invalidated publishGenId: $ne") if defined($ne);
    $old_pub_gen = "";
  }
} else {
  $old_sha = "";
  if (defined($meta_err)) {
    fail($meta_err);
  }
  if ($meta_ex) {
    if (($live_meta->{binaryName} // "") ne $target_name) {
      fail("unrecoverable publish tx: dangling provenance binaryName mismatch");
    }
    $dangling_pub_gen = $live_meta->{publishGenId} // "";
    unlink($meta_path) or fail("remove dangling provenance: $!");
  }
}

# Generate distinct 16-hex newPublishGenId & txId.
my %avoid = %$inv_set;
$avoid{$old_pub_gen} = 1 if $old_pub_gen ne "";
$avoid{$dangling_pub_gen} = 1 if $dangling_pub_gen ne "";
my $new_pub_gen = "";
for (1..16) {
  my $cand = rand_hex(8);
  if (!$avoid{$cand}) { $new_pub_gen = $cand; last; }
}
fail("failed to generate unique publishGenId") if $new_pub_gen eq "";
my $tx_id = rand_hex(8);

my $now_sec = int(CORE::time());
my $upd_name = ".agent-hud.upd.$now_sec.$$." . rand_hex(2);
my $upd_path = "$bin_dir/$upd_name";

# Step 1: Move candidate into sibling .agent-hud.upd.* and verify SHA-256.
rename($src_tmp, $upd_path) or fail("stage sibling binary $upd_path: $!");
chmod(0755, $upd_path);
my ($uex, $usha, $uerr) = sha256_file_reg($upd_path);
if (!$uex || defined($uerr) || $usha ne $new_sha) {
  unlink($upd_path);
  fail("staged sibling binary SHA-256 verification failed");
}

# Step 2: Persist tx(prepared)
my $tx = {
  schemaVersion   => 1,
  txId            => $tx_id,
  pid             => $$,
  state           => "prepared",
  targetName      => $target_name,
  oldName         => "",
  tmpName         => $upd_name,
  oldSha256       => $old_sha,
  newSha256       => $new_sha,
  newPublishGenId => $new_pub_gen,
  newVersion      => $target_ver,
  createdAtUnix   => $now_sec,
};
$tx->{oldPublishGenId} = $old_pub_gen if $old_pub_gen ne "";
my $we = write_tx($tx);
if (defined($we)) {
  unlink($upd_path);
  fail("write tx prepared: $we");
}

# Step 3: Atomic replace tmp -> target
if (!rename($upd_path, $target_path)) {
  my $re = $!;
  $tx->{state} = "rollback_pending";
  if (!defined(write_tx($tx))) {
    if (!defined(remove_verified_tmp($upd_name, $new_sha))) {
      unlink($tx_path);
    }
  }
  fail("rename $upd_path -> $target_path: $re");
}
$tx->{state} = "new_activated";
my $ae = write_tx($tx);
fail("write tx new_activated: $ae") if defined($ae);

# Step 4: Commit provenance -> provenance_committed -> remove tx
my $me = write_managed_meta($new_sha, $new_pub_gen);
fail("write managed metadata: $me") if defined($me);
$tx->{state} = "provenance_committed";
my $pe = write_tx($tx);
fail("write tx provenance_committed: $pe") if defined($pe);
unlink($tx_path) or fail("unlink tx: $!");
exit 0;
PERL_EOF
}

publish_binary_python3() {
  python3 - "$DATA_DIR" "$BIN_DIR" "$1" "$VERSION" "$FORCE" <<'PY_EOF'
import errno, fcntl, hashlib, json, os, re, secrets, subprocess, sys, time

data_dir, bin_dir, src_tmp, target_ver, force_flag = sys.argv[1:6]
target_name = "agent-hud"
target_path = os.path.join(bin_dir, target_name)
meta_path   = os.path.join(bin_dir, ".agent-hud-managed.json")
tx_path     = os.path.join(bin_dir, ".agent-hud-publish-tx.json")
inv_path    = os.path.join(bin_dir, ".agent-hud-gen-invalidated.json")
lock_path   = os.path.join(bin_dir, "agent-hud.lock")
pub_flock   = os.path.join(bin_dir, "agent-hud-publish.flock")
l1a_flock   = os.path.join(data_dir, "lifecycle-data.flock")
l1b_flock   = os.path.join(bin_dir, "lifecycle-binary.flock")
MAX_INV_BYTES = 65536

HEX16 = re.compile(r"^[0-9a-f]{16}$")
HEX64 = re.compile(r"^[0-9a-f]{64}$")
UPD_RE = re.compile(r"^\.agent-hud\.upd\.[0-9]+\.[0-9]+\.[0-9a-f]{4}$")
TOK_MOD = re.compile(r"^pid=([1-9][0-9]*)-modern-([0-9]+)-([0-9a-zA-Z]+)\r?\n$")
TOK_SH  = re.compile(r"^pid=([1-9][0-9]*)\r?\n$")
TOK_GO  = re.compile(r"^([1-9][0-9]*)-([0-9]+)-([0-9]+)\r?\n$")

def fail(msg):
    sys.stderr.write(f"agent-hud: {msg}\n")
    sys.exit(1)

def is_hex16(s): return isinstance(s, str) and bool(HEX16.match(s))
def is_hex64(s): return isinstance(s, str) and bool(HEX64.match(s))

def sha256_reg(p):
    try:
        st = os.lstat(p)
    except FileNotFoundError:
        return False, None, None
    except OSError as e:
        return True, None, str(e)
    if os.path.islink(p) or not (st.st_mode & 0o170000 == 0o100000):
        return True, None, f"symlink or non-regular file: {p}"
    h = hashlib.sha256()
    with open(p, "rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return True, h.hexdigest().lower(), None

def write_atomic(path, raw_bytes, mode):
    tmp = os.path.join(bin_dir, f".agent-hud.atmp.{os.getpid()}.{secrets.token_hex(4)}")
    fd = os.open(tmp, os.O_CREAT | os.O_EXCL | os.O_WRONLY, mode)
    try:
        os.write(fd, raw_bytes)
        os.fsync(fd)
    except Exception:
        os.close(fd)
        try: os.unlink(tmp)
        except OSError: pass
        raise
    os.close(fd)
    os.chmod(tmp, mode)
    os.replace(tmp, path)

def verify_lock_unchanged(exp_dev, exp_ino, exp_tok):
    try:
        st = os.lstat(lock_path)
    except OSError:
        return False
    if (st.st_mode & 0o170000) != 0o100000 or st.st_dev != exp_dev or st.st_ino != exp_ino:
        return False
    try:
        with open(lock_path, "rb") as f:
            return f.read() == exp_tok
    except OSError:
        return False

def parse_strict_token(raw_bytes):
    try:
        s = raw_bytes.decode("utf-8")
    except UnicodeDecodeError:
        return 0, False, False
    for rx, mod in ((TOK_MOD, True), (TOK_SH, False), (TOK_GO, False)):
        m = rx.match(s)
        if m:
            return int(m.group(1)), mod, True
    return 0, False, False

def probe_pid(pid):
    if pid <= 0:
        return "unknown"
    try:
        os.kill(pid, 0)
        return "alive"
    except PermissionError:
        return "alive"
    except ProcessLookupError:
        return "dead"
    except OSError:
        return "unknown"

def load_invalidated():
    try:
        st = os.lstat(inv_path)
    except FileNotFoundError:
        return set()
    except OSError as e:
        fail(f"unrecoverable publish tx: {e}")
    if (st.st_mode & 0o170000) != 0o100000 or st.st_size > MAX_INV_BYTES:
        fail("unrecoverable publish tx: invalid .agent-hud-gen-invalidated.json")
    raw = open(inv_path, "rb").read()
    if len(raw) > MAX_INV_BYTES:
        fail("unrecoverable publish tx: .agent-hud-gen-invalidated.json exceeds 64 KiB")
    try:
        doc = json.loads(raw.decode("utf-8"))
    except Exception:
        fail("unrecoverable publish tx: corrupt .agent-hud-gen-invalidated.json")
    if not isinstance(doc, dict) or doc.get("schemaVersion") != 1 or not isinstance(doc.get("invalidatedPublishGenIds"), list):
        fail("unrecoverable publish tx: invalid schema in .agent-hud-gen-invalidated.json")
    out = set()
    for x in doc["invalidatedPublishGenIds"]:
        if not is_hex16(x):
            fail("unrecoverable publish tx: invalid hex id in .agent-hud-gen-invalidated.json")
        out.add(x)
    return out

def record_invalidated(add_ids):
    cur = load_invalidated()
    changed = False
    for x in add_ids:
        if is_hex16(x) and x not in cur:
            cur.add(x)
            changed = True
    if not changed and not add_ids:
        return
    raw = (json.dumps({"schemaVersion": 1, "invalidatedPublishGenIds": sorted(cur)}, separators=(",", ":")) + "\n").encode("utf-8")
    if len(raw) > MAX_INV_BYTES:
        fail("unrecoverable publish tx: .agent-hud-gen-invalidated.json exceeds 64 KiB capacity limit")
    write_atomic(inv_path, raw, 0o600)

def collect_gens():
    out = []
    seen = set()
    for p in (meta_path, tx_path):
        try:
            st = os.lstat(p)
        except FileNotFoundError:
            continue
        if (st.st_mode & 0o170000) != 0o100000:
            continue
        raw = open(p, "rb").read()
        try:
            doc = json.loads(raw.decode("utf-8"))
        except Exception:
            continue
        if isinstance(doc, dict):
            for k in ("publishGenId", "oldPublishGenId", "newPublishGenId"):
                v = doc.get(k)
                if is_hex16(v) and v not in seen:
                    seen.add(v)
                    out.append(v)
    return out

def inspect_meta():
    try:
        st = os.lstat(meta_path)
    except FileNotFoundError:
        return None, False
    except OSError as e:
        fail(f"unrecoverable publish tx: {e}")
    if (st.st_mode & 0o170000) != 0o100000:
        fail("unrecoverable publish tx: .agent-hud-managed.json is symlink or non-regular")
    try:
        m = json.loads(open(meta_path, "rb").read().decode("utf-8"))
    except Exception:
        fail("unrecoverable publish tx: corrupt .agent-hud-managed.json")
    pg = m.get("publishGenId", "") if isinstance(m, dict) else ""
    if not isinstance(m, dict) or m.get("schemaVersion") != 1 or not m.get("binaryName") or not is_hex64(m.get("sha256")) or (pg != "" and not is_hex16(pg)):
        fail("unrecoverable publish tx: invalid .agent-hud-managed.json schema")
    return m, True

def write_meta(sha, pub_gen):
    doc = {"schemaVersion": 1, "binaryName": target_name, "sha256": sha, "installedAtUnix": int(time.time())}
    if pub_gen:
        doc["publishGenId"] = pub_gen
    write_atomic(meta_path, (json.dumps(doc, separators=(",", ":")) + "\n").encode("utf-8"), 0o600)

def write_tx(tx):
    write_atomic(tx_path, (json.dumps(tx, separators=(",", ":")) + "\n").encode("utf-8"), 0o600)

def remove_verified_tmp(tmp_name, want_sha):
    p = os.path.join(bin_dir, tmp_name)
    ex, sha, err = sha256_reg(p)
    if err:
        fail(f"unrecoverable publish tx: {err}")
    if not ex:
        return
    if sha != want_sha:
        fail("unrecoverable publish tx: tmp SHA mismatch before delete")
    os.unlink(p)

l1a_fd = os.open(l1a_flock, os.O_CREAT | os.O_RDWR, 0o600)
try:
    fcntl.flock(l1a_fd, fcntl.LOCK_SH | fcntl.LOCK_NB)
except OSError:
    os.close(l1a_fd)
    fail("uninstall in progress (L1a locked)")

l1b_fd = os.open(l1b_flock, os.O_CREAT | os.O_RDWR, 0o600)
try:
    fcntl.flock(l1b_fd, fcntl.LOCK_SH | fcntl.LOCK_NB)
except OSError:
    os.close(l1b_fd)
    os.close(l1a_fd)
    fail("uninstall in progress (L1b locked)")

pub_fd = None
held_tok = b""
held_dev = held_ino = 0
held_compat = False

try:
    deadline = time.monotonic() + 2.0
    last_err = "publish lock busy"
    while True:
        pub_fd = os.open(pub_flock, os.O_CREAT | os.O_RDWR, 0o600)
        try:
            fcntl.flock(pub_fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            os.close(pub_fd); pub_fd = None
            last_err = "publish lock held by another active process"
            if time.monotonic() >= deadline:
                break
            time.sleep(0.02)
            continue

        tok = f"pid={os.getpid()}-modern-{int(time.time())}-{secrets.token_hex(4)}\n".encode("utf-8")
        ltmp = os.path.join(bin_dir, f".agent-hud.lock.tmp.{os.getpid()}.{secrets.token_hex(4)}")
        tfd = os.open(ltmp, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        try:
            os.write(tfd, tok)
            os.fsync(tfd)
            tst = os.fstat(tfd)
        finally:
            os.close(tfd)

        linked = False
        link_err = 0
        try:
            os.link(ltmp, lock_path)
            linked = True
        except OSError as e:
            link_err = e.errno or 0

        if linked:
            try:
                lst = os.lstat(lock_path)
            except OSError:
                lst = None
            try: os.unlink(ltmp)
            except OSError: pass
            if lst is None or (lst.st_mode & 0o170000) != 0o100000 or lst.st_dev != tst.st_dev or lst.st_ino != tst.st_ino:
                fail("publish lock unverifiable after hardlink")
            held_tok, held_dev, held_ino, held_compat = tok, lst.st_dev, lst.st_ino, True
            break
        try: os.unlink(ltmp)
        except OSError: pass

        if link_err in (errno.ENOTSUP, errno.ENOSYS, errno.EPERM, errno.EXDEV) and not os.path.lexists(lock_path):
            try:
                efd = os.open(lock_path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
                os.write(efd, tok)
                os.fsync(efd)
                lst = os.fstat(efd)
                os.close(efd)
                held_tok, held_dev, held_ino, held_compat = tok, lst.st_dev, lst.st_ino, True
                break
            except OSError:
                pass

        try:
            est = os.lstat(lock_path)
        except FileNotFoundError:
            os.close(pub_fd); pub_fd = None
            continue
        if (est.st_mode & 0o170000) != 0o100000:
            os.close(pub_fd); pub_fd = None
            last_err = "publish lock is unverifiable (symlink or directory)"
            if time.monotonic() >= deadline:
                break
            time.sleep(0.02)
            continue
        eraw = open(lock_path, "rb").read()
        epid, is_mod, ok = parse_strict_token(eraw)
        if not ok:
            os.close(pub_fd); pub_fd = None
            last_err = "publish lock is unverifiable (empty or malformed token)"
            if time.monotonic() >= deadline:
                break
            time.sleep(0.02)
            continue
        lv = probe_pid(epid)
        if lv == "alive":
            os.close(pub_fd); pub_fd = None
            last_err = f"another binary install/uninstall holds {lock_path} (pid={epid})"
            if time.monotonic() >= deadline:
                break
            time.sleep(0.02)
            continue
        if lv == "unknown":
            os.close(pub_fd); pub_fd = None
            last_err = f"publish lock is unverifiable (pid={epid})"
            if time.monotonic() >= deadline:
                break
            time.sleep(0.02)
            continue

        if is_mod:
            if verify_lock_unchanged(est.st_dev, est.st_ino, eraw):
                try:
                    os.unlink(lock_path)
                except FileNotFoundError:
                    pass
                except OSError as e:
                    os.close(pub_fd); pub_fd = None
                    fail(f"unlink stale modern lock {lock_path}: {e}")
            os.close(pub_fd); pub_fd = None
            last_err = "publish lock contended during dead-lock reclaim"
            if time.monotonic() >= deadline:
                break
            time.sleep(0.02)
            continue

        collected = collect_gens()
        if not verify_lock_unchanged(est.st_dev, est.st_ino, eraw):
            os.close(pub_fd); pub_fd = None
            last_err = "publish lock replaced during legacy dead-lock reclaim"
            if time.monotonic() >= deadline:
                break
            time.sleep(0.02)
            continue
        if collected:
            record_invalidated(collected)
        else:
            load_invalidated()
        tx_present = False
        try:
            os.lstat(tx_path)
            tx_present = True
        except FileNotFoundError:
            tx_present = False
        except OSError as e:
            os.close(pub_fd); pub_fd = None
            fail(f"unrecoverable publish tx: cannot inspect {tx_path}: {e}")
        if tx_present:
            os.close(pub_fd); pub_fd = None
            fail("unrecoverable publish tx: legacy dead lock coexists with .agent-hud-publish-tx.json")
        if verify_lock_unchanged(est.st_dev, est.st_ino, eraw):
            try:
                os.unlink(lock_path)
            except FileNotFoundError:
                pass
            except OSError as e:
                os.close(pub_fd); pub_fd = None
                fail(f"unlink stale legacy lock {lock_path}: {e}")
        os.close(pub_fd); pub_fd = None
        last_err = "publish lock contended during legacy dead-lock reclaim"
        if time.monotonic() >= deadline:
            break
        time.sleep(0.02)

    if not held_compat:
        fail(last_err)

    inv_set = load_invalidated()
    if os.path.lexists(tx_path):
        stx = os.lstat(tx_path)
        if (stx.st_mode & 0o170000) != 0o100000:
            fail("unrecoverable publish tx: tx is symlink or non-regular")
        try:
            tx = json.loads(open(tx_path, "rb").read().decode("utf-8"))
        except Exception:
            fail("unrecoverable publish tx: corrupt tx JSON")
        st = tx.get("state", "")
        tx_id = tx.get("txId", "")
        tname = tx.get("targetName", "")
        oname = tx.get("oldName", "")
        tmpname = tx.get("tmpName", "")
        osha = tx.get("oldSha256", "")
        nsha = tx.get("newSha256", "")
        ogen = tx.get("oldPublishGenId", "")
        ngen = tx.get("newPublishGenId", "")
        if tx.get("schemaVersion") != 1 or not is_hex16(tx_id) or not is_hex16(ngen) or (ogen != "" and not is_hex16(ogen)):
            fail("unrecoverable publish tx: invalid tx metadata")
        if st not in ("prepared", "old_moved", "new_activated", "provenance_committed", "rollback_pending") or st == "old_moved":
            fail("unrecoverable publish tx: invalid tx state")
        if tname != target_name or oname != "" or not UPD_RE.match(tmpname) or tname == tmpname:
            fail("unrecoverable publish tx: invalid tx filenames")
        if not is_hex64(nsha) or (osha != "" and not is_hex64(osha)):
            fail("unrecoverable publish tx: invalid tx sha256")
        if (ogen and ogen in inv_set) or ngen in inv_set:
            fail("unrecoverable publish tx: references invalidated publishGenId")

        tex, tsha, terr = sha256_reg(target_path)
        if terr: fail(f"unrecoverable publish tx: {terr}")
        tmpex, tmpsha, tmperr = sha256_reg(os.path.join(bin_dir, tmpname))
        if tmperr: fail(f"unrecoverable publish tx: {tmperr}")
        lmeta, mex = inspect_meta()

        def meta_matches(ws, wg):
            return mex and lmeta.get("binaryName") == target_name and lmeta.get("sha256", "").lower() == ws.lower() and lmeta.get("publishGenId", "") == wg
        tmp_ok = (not tmpex) or (tmpsha == nsha)

        def persist_rb():
            if tx["state"] != "rollback_pending":
                tx["state"] = "rollback_pending"
                write_tx(tx)

        def roll_fwd():
            if osha == "":
                if mex and not meta_matches(nsha, ngen):
                    fail("unrecoverable publish tx: fresh roll-forward meta mismatch")
            else:
                if not meta_matches(osha, ogen) and not meta_matches(nsha, ngen):
                    fail("unrecoverable publish tx: upgrade roll-forward meta mismatch")
            write_meta(nsha, ngen)
            tx["state"] = "provenance_committed"
            write_tx(tx)
            os.unlink(tx_path)

        recovered = False
        if st == "rollback_pending":
            if osha == "" and not tex and tmp_ok:
                if mex: fail("unrecoverable publish tx: unexpected meta")
                if tmpex: remove_verified_tmp(tmpname, nsha)
                os.unlink(tx_path); recovered = True
            elif osha != "" and tex and tsha == osha and tmp_ok:
                if not meta_matches(osha, ogen): fail("unrecoverable publish tx: meta mismatch")
                if tmpex: remove_verified_tmp(tmpname, nsha)
                os.unlink(tx_path); recovered = True
        elif st == "prepared":
            if osha != "" and tex and tsha == osha and tmpex and tmpsha == nsha:
                if not meta_matches(osha, ogen): fail("unrecoverable publish tx: meta mismatch")
                persist_rb()
                remove_verified_tmp(tmpname, nsha)
                os.unlink(tx_path); recovered = True
            elif osha == "" and not tex and tmp_ok:
                if mex: fail("unrecoverable publish tx: unexpected meta")
                persist_rb()
                if tmpex: remove_verified_tmp(tmpname, nsha)
                os.unlink(tx_path); recovered = True
            elif tex and tsha == nsha and not tmpex:
                roll_fwd(); recovered = True
        elif st == "new_activated":
            if tex and tsha == nsha and not tmpex:
                roll_fwd(); recovered = True
        elif st == "provenance_committed":
            if tex and tsha == nsha and not tmpex and meta_matches(nsha, ngen):
                os.unlink(tx_path); recovered = True
        if not recovered:
            fail(f"unrecoverable publish tx: unmatched state {st}")

    os.chmod(src_tmp, 0o755)
    sex, new_sha, serr = sha256_reg(src_tmp)
    if not sex or serr:
        fail(f"candidate binary error: {serr}")

    tex, old_sha, terr = sha256_reg(target_path)
    if terr: fail(f"unmanaged_binary: {terr}")
    live_meta, meta_ex = inspect_meta()
    old_pub_gen = ""
    dangling_pub_gen = ""

    if tex:
        if not meta_ex or live_meta.get("binaryName") != target_name or live_meta.get("sha256", "").lower() != old_sha.lower():
            fail("unmanaged_binary: refusing to execute or overwrite existing target without matching .agent-hud-managed.json")
        old_pub_gen = live_meta.get("publishGenId", "")
        if force_flag != "1":
            try:
                out = subprocess.check_output([target_path, "--version"], stderr=subprocess.DEVNULL, timeout=5).decode("utf-8", "replace")
                mm = re.search(r"agent-hud\s+v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?(?:\s|$)", out)
                wm = re.match(r"^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?$", target_ver)
                if mm and wm:
                    a = (int(mm.group(1)), int(mm.group(2)), int(mm.group(3)), 1 if not mm.group(4) else 0, mm.group(4) or "")
                    b = (int(wm.group(1)), int(wm.group(2)), int(wm.group(3)), 1 if not wm.group(4) else 0, wm.group(4) or "")
                    if a > b or (a == b and old_sha.lower() == new_sha.lower()):
                        os.unlink(src_tmp)
                        sys.exit(0)
            except Exception:
                pass
        if old_pub_gen and old_pub_gen in inv_set:
            write_meta(old_sha, "")
            old_pub_gen = ""
    else:
        old_sha = ""
        if meta_ex:
            if live_meta.get("binaryName") != target_name:
                fail("unrecoverable publish tx: dangling provenance binaryName mismatch")
            dangling_pub_gen = live_meta.get("publishGenId", "")
            os.unlink(meta_path)

    avoid = set(inv_set)
    if old_pub_gen: avoid.add(old_pub_gen)
    if dangling_pub_gen: avoid.add(dangling_pub_gen)
    new_pub_gen = ""
    for _ in range(16):
        c = secrets.token_hex(8)
        if c not in avoid:
            new_pub_gen = c
            break
    if not new_pub_gen:
        fail("failed to generate unique publishGenId")
    tx_id = secrets.token_hex(8)
    now_sec = int(time.time())
    upd_name = f".agent-hud.upd.{now_sec}.{os.getpid()}.{secrets.token_hex(2)}"
    upd_path = os.path.join(bin_dir, upd_name)

    os.replace(src_tmp, upd_path)
    os.chmod(upd_path, 0o755)
    uex, usha, uerr = sha256_reg(upd_path)
    if not uex or uerr or usha != new_sha:
        try: os.unlink(upd_path)
        except OSError: pass
        fail("staged sibling binary SHA-256 verification failed")

    tx = {
        "schemaVersion": 1, "txId": tx_id, "pid": os.getpid(), "state": "prepared",
        "targetName": target_name, "oldName": "", "tmpName": upd_name,
        "oldSha256": old_sha, "newSha256": new_sha,
        "newPublishGenId": new_pub_gen, "newVersion": target_ver, "createdAtUnix": now_sec,
    }
    if old_pub_gen:
        tx["oldPublishGenId"] = old_pub_gen
    write_tx(tx)

    try:
        os.replace(upd_path, target_path)
    except OSError as e:
        tx["state"] = "rollback_pending"
        write_tx(tx)
        remove_verified_tmp(upd_name, new_sha)
        os.unlink(tx_path)
        fail(f"rename failed: {e}")

    tx["state"] = "new_activated"
    write_tx(tx)
    write_meta(new_sha, new_pub_gen)
    tx["state"] = "provenance_committed"
    write_tx(tx)
    os.unlink(tx_path)
finally:
    if held_compat and verify_lock_unchanged(held_dev, held_ino, held_tok):
        try: os.unlink(lock_path)
        except OSError: pass
    if pub_fd is not None:
        os.close(pub_fd)
    os.close(l1b_fd)
    os.close(l1a_fd)
PY_EOF
}

publish_binary() {
  src="$1"
  mkdir -p "$BIN_DIR"
  chmod 700 "$DATA_DIR" "$BIN_DIR" 2>/dev/null || true

  # POSIX kernel lock + exact-target hardlink publish backend:
  # Prefer perl (Fcntl :flock + CORE::link + JSON::PP + Digest::SHA), else python3 (fcntl.flock + os.link),
  # else fail closed if neither kernel-lock runtime is available.
  if command -v perl >/dev/null 2>&1 && perl -MFcntl=:flock -MJSON::PP -MDigest::SHA -MPOSIX -MTime::HiRes -e 'exit 0' 2>/dev/null; then
    publish_binary_perl "$src"
    return $?
  elif command -v python3 >/dev/null 2>&1 && python3 -c 'import fcntl, hashlib, json, os, secrets' 2>/dev/null; then
    publish_binary_python3 "$src"
    return $?
  elif command -v flock >/dev/null 2>&1; then
    echo "agent-hud: flock CLI detected without perl/python3 JSON+hardlink runtime; refusing unsafe non-transactional publish (fail-closed)" >&2
    return 1
  else
    echo "agent-hud: no OS kernel flock runtime found (perl/python3/flock required; refusing unsafe fallback)" >&2
    return 1
  fi
}

OS="$(detect_os)"
ARCH="$(detect_arch)"
NPM_ARCH="$ARCH"
if [ "$NPM_ARCH" = "amd64" ]; then
  NPM_ARCH="x64"
fi

# Safe fast path (only when verified managed binary, no tx/lock/invalidated-gen, and installed >= VERSION).
if fast_path_verified_up_to_date; then
  printf '%s\n' "$TARGET_BIN"
  exit 0
fi

mkdir -p "$BIN_DIR"
chmod 700 "$DATA_DIR" "$BIN_DIR" 2>/dev/null || true

TMP_BIN="${BIN_DIR}/.agent-hud.tmp.$$"
TMP_DL="${BIN_DIR}/.agent-hud.dl.$$"
TMP_EXTRACT="${BIN_DIR}/.agent-hud.extract.$$"
cleanup() {
  rm -rf "$TMP_BIN" "$TMP_DL" "$TMP_EXTRACT"
}
trap cleanup EXIT INT TERM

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
