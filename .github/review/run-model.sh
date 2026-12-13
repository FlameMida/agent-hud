#!/usr/bin/env bash
# No GitHub token, API key or PR-provided arguments are needed here.
set -euo pipefail

work="$(mktemp -d "$RUNNER_TEMP/agent-hud-model.XXXXXXXX")"
server=''
cleanup() {
  if [[ -n "$server" ]]; then
    kill "$server" 2>/dev/null || true
    wait "$server" 2>/dev/null || true
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT

fetch() {
  curl --proto '=https' --proto-redir '=https' --fail --silent --show-error --location \
    --connect-timeout 15 --max-time 420 --retry 2 --output "$1" "$2"
  printf '%s  %s\n' "$3" "$1" | sha256sum --check --strict
}

fetch "$work/llama.tar.gz" \
  'https://github.com/ggml-org/llama.cpp/releases/download/b13171/llama-b13171-bin-ubuntu-x64.tar.gz' \
  '9dfd06783e12d2d03db426fa77497f380acea847b8b3ce1c24b9d6b11b401e9b'
fetch "$work/qwen.gguf" \
  'https://huggingface.co/Qwen/Qwen2.5-Coder-7B-Instruct-GGUF/resolve/13fb94bfda8c8cf22497dc57b78f391a9acb426a/qwen2.5-coder-7b-instruct-q4_k_m.gguf' \
  '509287f78cb4d4cf6b3843734733b914b2c158e43e22a7f4bf5e963800894d3c'
tar -xzf "$work/llama.tar.gz" -C "$work" --strip-components=1

env -i PATH="$PATH" HOME="$work" LD_LIBRARY_PATH="$work" \
  "$work/llama-server" -m "$work/qwen.gguf" -a reviewer --no-webui \
  --host 127.0.0.1 --port 8080 --parallel 1 --threads 4 --ctx-size 16384 \
  --no-warmup -ngl 0 >"$work/server.log" 2>&1 &
server=$!
for attempt in {1..60}; do
  if ! kill -0 "$server" 2>/dev/null; then
    tail -20 "$work/server.log" >&2
    exit 1
  fi
  if curl --silent --fail --max-time 2 http://127.0.0.1:8080/health >/dev/null; then
    python3 -B .github/review/review.py infer
    exit 0
  fi
  sleep 2
done
echo 'Local model did not become ready.' >&2
exit 1
