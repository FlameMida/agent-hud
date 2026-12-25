#!/bin/sh
# install.sh — Standalone git-clone / local fallback installer for agent-hud.
# Supports: --no-modify-path, --wire <host> (or --wire=<host>) in any order.
set -eu

NO_MODIFY_PATH=0
WIRE_HOST=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --no-modify-path)
      NO_MODIFY_PATH=1
      shift
      ;;
    --wire)
      if [ "$#" -lt 2 ] || [ -z "${2:-}" ]; then
        echo "agent-hud: --wire requires a host argument (e.g. claude, agy, codex, pi)" >&2
        exit 2
      fi
      WIRE_HOST="$2"
      shift 2
      ;;
    --wire=*)
      WIRE_HOST="${1#--wire=}"
      if [ -z "$WIRE_HOST" ]; then
        echo "agent-hud: --wire requires a non-empty host argument" >&2
        exit 2
      fi
      shift
      ;;
    *)
      echo "agent-hud: unknown option: $1" >&2
      echo "Usage: install.sh [--no-modify-path] [--wire <host>]" >&2
      exit 2
      ;;
  esac
done

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
BIN_PATH="$("${SCRIPT_DIR}/ensure-binary.sh")"

echo "agent-hud installed to: ${BIN_PATH}"
"${BIN_PATH}" --version

if [ "$NO_MODIFY_PATH" = "1" ]; then
  "${BIN_PATH}" path install --no-modify-path >/dev/null 2>&1 || true
else
  if ! "${BIN_PATH}" path install; then
    echo "agent-hud: warning — PATH setup did not complete cleanly; run '${BIN_PATH} path status' for details" >&2
  fi
fi

if [ -n "$WIRE_HOST" ]; then
  "${BIN_PATH}" wire --host "$WIRE_HOST"
else
  echo "Next steps:"
  echo "  ${BIN_PATH} preview --width 120"
  echo "  ${BIN_PATH} wire --host claude   # or: --host agy"
  echo "  ${BIN_PATH} path status"
  echo "  ${BIN_PATH} doctor"
fi
