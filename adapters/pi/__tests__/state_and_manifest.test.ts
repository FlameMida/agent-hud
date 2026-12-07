import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";

import { PiSessionState, filterRateLimitHeaders } from "../state.ts";
import { resolveSocketPath } from "../client.ts";

const __dirname = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(__dirname, "../../..");

test("TS 响应头白名单过滤严禁敏感头进入 IPC 且切模型立即清缓存", () => {
  const filtered = filterRateLimitHeaders({
    Authorization: "Bearer sk-secret",
    "Set-Cookie": "sid=topsecret",
    "X-Api-Key": "secret-key",
    "Anthropic-RateLimit-Unified-5h-Utilization": "0.75",
    "X-Codex-Primary-Used-Percent": "42",
    "Retry-After": "30",
    "X-Custom-Private": "nope",
  });

  assert.deepEqual(filtered, {
    "anthropic-ratelimit-unified-5h-utilization": "0.75",
    "x-codex-primary-used-percent": "42",
    "retry-after": "30",
  });
  assert.equal("authorization" in filtered, false);
  assert.equal("set-cookie" in filtered, false);
  assert.equal("x-api-key" in filtered, false);

  const state = new PiSessionState();
  state.onModelSelect({ provider: "anthropic", id: "claude-sonnet-4", name: "Sonnet 4" });
  state.onProviderResponse(200, {
    authorization: "Bearer sk-secret",
    "set-cookie": "abc=1",
    "x-api-key": "k",
    "anthropic-ratelimit-unified-5h-utilization": "0.75",
  });

  const payload1 = state.toPayload(120) as any;
  assert.deepEqual(payload1.rate_limit_headers, {
    "anthropic-ratelimit-unified-5h-utilization": "0.75",
  });
  assert.equal(payload1.rate_limit_status, 200);

  // Switch model/provider -> MUST immediately clear cached rate_limit_headers and status.
  state.onModelSelect({ provider: "openai", id: "gpt-5", name: "GPT-5" });
  const payload2 = state.toPayload(120) as any;
  assert.equal(payload2.rate_limit_headers, undefined);
  assert.equal(payload2.rate_limit_status, undefined);
  assert.equal(payload2.model?.provider, "openai");
});

test("校验 Pi 包清单零宿主运行依赖告警", () => {
  const pkg = JSON.parse(readFileSync(resolve(repoRoot, "package.json"), "utf8"));

  assert.equal(pkg.dependencies, undefined, "runtime dependencies must be empty");
  assert.ok(Array.isArray(pkg.keywords) && pkg.keywords.includes("pi-package"), "keywords must include pi-package");
  assert.ok(Array.isArray(pkg.files) && pkg.files.includes("adapters"), "files must include adapters");
  assert.deepEqual(pkg.pi, {
    extensions: ["./adapters/pi/index.ts"],
    skills: ["./skills"],
  });

  const expectedPeers = [
    "@earendil-works/pi-coding-agent",
    "@earendil-works/pi-tui",
    "@mariozechner/pi-coding-agent",
    "@mariozechner/pi-tui",
  ];
  for (const dep of expectedPeers) {
    assert.equal(pkg.peerDependencies?.[dep], "*", `peerDependencies[${dep}] must be "*"`);
    assert.equal(pkg.peerDependenciesMeta?.[dep]?.optional, true, `peerDependenciesMeta[${dep}].optional must be true`);
  }

  // Verify resolveSocketPath parity for Windows and deep POSIX paths.
  const winPipe = resolveSocketPath({ LOCALAPPDATA: "C:\\Users\\Alice\\AppData\\Local" }, "win32", 0);
  assert.match(winPipe, /^\\\\\.\\pipe\\agent-hud-[0-9a-f]{12}$/);
});
