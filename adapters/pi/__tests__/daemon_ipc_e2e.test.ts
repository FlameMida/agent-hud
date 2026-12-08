import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdtempSync, mkdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";

import { DaemonClient, resolveSocketPath } from "../client.ts";

const __dirname = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(__dirname, "../../..");

test("超长 POSIX 路径下 Go 与 TypeScript 计算出一致短路径并跨语言互通", async () => {
  if (process.platform === "win32") {
    return;
  }

  const workDir = mkdtempSync(join(tmpdir(), "ahud-e2e-"));
  try {
    // Build real Go agent-hud binary from current worktree.
    const binPath = join(workDir, "agent-hud");
    execFileSync("go", ["build", "-o", binPath, "./cmd/agent-hud"], {
      cwd: repoRoot,
      env: { ...process.env, CGO_ENABLED: "0" },
      stdio: "pipe",
    });

    // Construct an XDG_CACHE_HOME whose .../agent-hud/daemon.sock exceeds 100 bytes (>96B limit) on both Linux (/tmp) and macOS.
    const deepCache = join(workDir, "deep-a", "deep-b", "deep-c", "deep-d", "deep-e", "deep-f", "deep-g", "deep-h", "deep-i", "cache-root");
    mkdirSync(deepCache, { recursive: true });
    assert.ok(Buffer.byteLength(join(deepCache, "agent-hud", "daemon.sock"), "utf8") > 100);

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      HOME: workDir,
      XDG_CONFIG_HOME: join(workDir, "cfg"),
      XDG_CACHE_HOME: deepCache,
      XDG_DATA_HOME: join(workDir, "data"),
      AGENT_HUD_DAEMON_IDLE_TIMEOUT: "250ms",
    };
    delete env.XDG_RUNTIME_DIR;
    delete env.AGENT_HUD_SOCKET;

    const sockPath = resolveSocketPath(env);
    assert.ok(Buffer.byteLength(sockPath, "utf8") < 96, `resolved short socket must be <96B, got ${sockPath}`);
    assert.match(sockPath, /^\/tmp\/ahud-\d+\/d-[0-9a-f]{8}\.sock$/);

    // Do NOT pass socketPath explicitly: both TS client and spawned Go daemon compute it independently!
    const client = new DaemonClient({
      binaryPath: binPath,
      idleTimeout: "250ms",
      env,
    });

    const result = await client.render({
      sessionId: "e2e-pi-1",
      width: 100,
      cwd: workDir,
      payload: {
        session_id: "e2e-pi-1",
        cwd: workDir,
        terminal_width: 100,
        status: { state: "working" },
        model: { provider: "anthropic", id: "claude-sonnet-4-5", display_name: "Sonnet E2E", thinking_level: "high" },
        context: { used_tokens: 100000, max_tokens: 1000000, used_percentage: 10 },
        rate_limit_status: 200,
        rate_limit_headers: { "anthropic-ratelimit-unified-5h-utilization": "0.5" },
      },
    });

    assert.ok(result && result.ok, `expected successful cross-language render, got ${JSON.stringify(result)}`);
    assert.ok(result.lines.length >= 1);
    const plain = result.lines.join("\n").replace(/\x1b\[[0-9;]*[a-zA-Z]|\x1b\]8;;[^\x07]*\x07/g, "");
    assert.match(plain, /Sonnet E2E/);
    assert.match(plain, /50%/);

    // Second render reuses the SAME daemon PID (persistent connection).
    const firstPid = client.getStatus().pid;
    assert.ok(firstPid > 0, "daemon pid should be populated from hello_ok");
    const result2 = await client.render({
      sessionId: "e2e-pi-1",
      width: 100,
      cwd: workDir,
      payload: {
        session_id: "e2e-pi-1",
        cwd: workDir,
        terminal_width: 100,
        model: { provider: "anthropic", id: "claude-sonnet-4-5", display_name: "Sonnet Reuse" },
      },
    });
    assert.ok(result2 && result2.ok);
    assert.equal(client.getStatus().pid, firstPid, "second render must reuse same live daemon process");

    // Simulate abrupt daemon crash (SIGKILL) -> client cleans stale socket via Go daemon respawn & recovers!
    process.kill(firstPid, "SIGKILL");
    await new Promise((r) => setTimeout(r, 80));
    const recoveredClient = new DaemonClient({
      binaryPath: binPath,
      idleTimeout: "250ms",
      spawnCooldownMs: 0,
      env,
    });
    const recovered = await recoveredClient.render({
      sessionId: "e2e-pi-1",
      width: 100,
      cwd: workDir,
      payload: {
        session_id: "e2e-pi-1",
        cwd: workDir,
        terminal_width: 100,
        model: { provider: "anthropic", id: "claude-sonnet-4-5", display_name: "Sonnet Recovered" },
      },
    });
    assert.ok(recovered && recovered.ok, "client must recover cleanly after daemon SIGKILL");
    assert.notEqual(recoveredClient.getStatus().pid, firstPid, "recovered daemon must have a new PID");

    // Disconnect clients and wait for Go daemon idle auto-shutdown + socket unlink ("关窗即净").
    client.disconnect();
    recoveredClient.disconnect();
    const deadline = Date.now() + 2500;
    while (Date.now() < deadline && existsSync(sockPath)) {
      await new Promise((r) => setTimeout(r, 40));
    }
    assert.equal(existsSync(sockPath), false, `daemon should auto-exit and unlink socket ${sockPath}`);
  } finally {
    rmSync(workDir, { recursive: true, force: true });
  }
});
