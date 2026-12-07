#!/bin/sh
# install.sh — Standalone git-clone / local fallback installer for agent-hud.
set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
BIN_PATH="$("${SCRIPT_DIR}/ensure-binary.sh")"

echo "agent-hud installed to: ${BIN_PATH}"
"${BIN_PATH}" --version

if [ "${1:-}" = "--wire" ] && [ -n "${2:-}" ]; then
  "${BIN_PATH}" wire --host "$2"
else
  echo "Next steps:"
  echo "  ${BIN_PATH} preview --width 120"
  echo "  ${BIN_PATH} wire --host claude   # or: --host agy"
  echo "  ${BIN_PATH} doctor"
fi
