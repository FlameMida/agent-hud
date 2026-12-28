import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";

import { DaemonClient, resolveSocketPath } from "../client.ts";

const __dirname = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(__dirname, "../../..");

async function waitForPidExit(pid: number, timeoutMs = 2500): Promise<void> {
  if (!Number.isInteger(pid) || pid <= 0) {
    return;
  }
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      process.kill(pid, 0);
    } catch {
      return;
    }
    await new Promise((r) => setTimeout(r, 25));
  }
}

test("超长 POSIX 路径下 Go 与 TypeScript 计算出一致短路径并跨语言互通", async () => {
  if (process.platform === "win32") {
    return;
  }

  const workDir = mkdtempSync(join(tmpdir(), "ahud-e2e-"));
  let activePid = 0;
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
      AGENT_HUD_OFFLINE: "1",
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
    activePid = recoveredClient.getStatus().pid;
    assert.notEqual(activePid, firstPid, "recovered daemon must have a new PID");

    // Disconnect clients and wait for Go daemon idle auto-shutdown + socket unlink ("关窗即净").
    client.disconnect();
    recoveredClient.disconnect();
    const deadline = Date.now() + 2500;
    while (Date.now() < deadline && existsSync(sockPath)) {
      await new Promise((r) => setTimeout(r, 40));
    }
    assert.equal(existsSync(sockPath), false, `daemon should auto-exit and unlink socket ${sockPath}`);
    // Wait for daemon process exit so step-5 shutdown receipt & lock teardown finish before rmSync.
    await waitForPidExit(activePid, 2500);
  } finally {
    if (activePid > 0) {
      try {
        process.kill(activePid, "SIGKILL");
      } catch {
        // already exited
      }
      await waitForPidExit(activePid, 1000);
    }
    rmSync(workDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 50 });
  }
});

test("Phase 3: below/above 槽位留白策略与共享在线 Daemon 下双窗口 NO_COLOR/offline 隔离", async () => {
  if (process.platform === "win32") {
    return;
  }
  const workDir = mkdtempSync(join(tmpdir(), "ahud-p3-e2e-"));
  let daemonPid = 0;
  try {
    const binPath = join(workDir, "agent-hud");
    execFileSync("go", ["build", "-o", binPath, "./cmd/agent-hud"], {
      cwd: repoRoot,
      env: { ...process.env, CGO_ENABLED: "0" },
      stdio: "pipe",
    });

    const cfgDir = join(workDir, "cfg", "agent-hud");
    mkdirSync(cfgDir, { recursive: true });
    writeFileSync(
      join(cfgDir, "config.jsonc"),
      JSON.stringify({
        theme: { name: "capsule" },
        pricing: { autoRefresh: false },
        update: { mode: "off" },
      }),
      "utf8",
    );

    const sockPath = join(workDir, "d.sock");
    const baseEnv: NodeJS.ProcessEnv = {
      ...process.env,
      HOME: workDir,
      XDG_CONFIG_HOME: join(workDir, "cfg"),
      XDG_CACHE_HOME: join(workDir, "cache"),
      XDG_DATA_HOME: join(workDir, "data"),
      AGENT_HUD_DAEMON_IDLE_TIMEOUT: "400ms",
    };
    delete baseEnv.NO_COLOR;
    delete baseEnv.AGENT_HUD_OFFLINE;

    // Window A: NO_COLOR unset (online) -> colored capsule (48;2;...)
    const clientA = new DaemonClient({
      binaryPath: binPath,
      socketPath: sockPath,
      idleTimeout: "400ms",
      env: { ...baseEnv, TERM: "xterm-256color" },
    });
    // Window B: NO_COLOR=1 + AGENT_HUD_OFFLINE=1 sharing the SAME daemon -> zero SGR [text]!
    const clientB = new DaemonClient({
      binaryPath: binPath,
      socketPath: sockPath,
      idleTimeout: "400ms",
      env: { ...baseEnv, NO_COLOR: "1", AGENT_HUD_OFFLINE: "1", TERM: "xterm-256color" },
    });

    try {
      const samplePayload = (surface: string) => ({
        session_id: "p3-slot",
        cwd: workDir,
        terminal_width: 120,
        terminal_height: 24,
        surface,
        status: { state: "ready" },
        model: { provider: "anthropic", id: "claude-sonnet-4-5", display_name: "Sonnet 4.5" },
        context: { used_tokens: 10000, max_tokens: 200000, used_percentage: 5 },
      });

      // 1. footer defaults to paddingTop=0 (no leading blank line) and colored capsule on Window A.
      const resFooterA = await clientA.render({
        sessionId: "p3-slot",
        width: 120,
        cwd: workDir,
        payload: samplePayload("footer"),
      });
      assert.ok(resFooterA && resFooterA.ok);
      assert.notEqual(resFooterA.lines[0], "", "footer must default to paddingTop=0 without leading blank line");
      assert.ok(resFooterA.lines.some((l) => l.includes("\x1b[") && l.includes("48;2;")), `Window A must receive colored capsule SGR, got ${JSON.stringify(resFooterA.lines)}`);
      assert.equal(resFooterA.hudNormalHeight, 2, "footer with default top=0 + 2 rows (model & context) must report hudNormalHeight=2");

      // 2. Window B (NO_COLOR=1 + AGENT_HUD_OFFLINE=1) on the SAME daemon PID gets zero SGR and [text] capsule!
      const resFooterB = await clientB.render({
        sessionId: "p3-slot",
        width: 120,
        cwd: workDir,
        payload: samplePayload("footer"),
      });
      assert.ok(resFooterB && resFooterB.ok);
      assert.equal(clientB.getStatus().pid, clientA.getStatus().pid, "Window A and B must share the same daemon");
      for (const l of resFooterB.lines) {
        assert.equal(l.includes("\x1b["), false, `Window B (NO_COLOR=1) leaked SGR escape: ${JSON.stringify(l)}`);
      }
      assert.ok(resFooterB.lines.some((l) => l.includes("[Sonnet 4.5]")), `Window B capsule should degrade to [Sonnet 4.5], got ${JSON.stringify(resFooterB.lines)}`);

      // 3. Explicit global layout.paddingTop=1 restores top blank line on footer while below still suppresses it.
      writeFileSync(
        join(cfgDir, "config.jsonc"),
        JSON.stringify({
          theme: { name: "capsule" },
          pricing: { autoRefresh: false },
          update: { mode: "off" },
          layout: { paddingTop: 1 },
        }),
        "utf8",
      );
      const resFooterGlobalTop1 = await clientA.render({
        sessionId: "p3-slot",
        width: 120,
        cwd: workDir,
        payload: samplePayload("footer"),
      });
      assert.ok(resFooterGlobalTop1 && resFooterGlobalTop1.ok);
      assert.equal(resFooterGlobalTop1.lines[0], "", "explicit global layout.paddingTop=1 must add leading blank line on footer");
      assert.equal(resFooterGlobalTop1.hudNormalHeight, 3, "footer with explicit global top=1 + 2 rows must report hudNormalHeight=3");

      const resBelow = await clientA.render({
        sessionId: "p3-slot",
        width: 120,
        cwd: workDir,
        payload: samplePayload("below"),
      });
      assert.ok(resBelow && resBelow.ok);
      assert.notEqual(resBelow.lines[0], "", "below surface must still suppress global layout.paddingTop=1");
      assert.equal(resBelow.hudNormalHeight, 2, "below surface without explicit pi hostOverride reports hudNormalHeight=2");

      // 4. Explicit hostOverrides.pi.layout.paddingTop=1 restores top blank line in below mode.
      writeFileSync(
        join(cfgDir, "config.jsonc"),
        JSON.stringify({
          theme: { name: "capsule" },
          pricing: { autoRefresh: false },
          update: { mode: "off" },
          layout: { paddingTop: 1 },
          hostOverrides: { pi: { layout: { paddingTop: 1 } } },
        }),
        "utf8",
      );
      const resBelowExplicit = await clientA.render({
        sessionId: "p3-slot",
        width: 120,
        cwd: workDir,
        payload: samplePayload("below"),
      });
      assert.ok(resBelowExplicit && resBelowExplicit.ok);
      assert.equal(resBelowExplicit.lines[0], "", "explicit hostOverrides.pi.layout.paddingTop=1 must restore top blank line in below mode");
      assert.equal(resBelowExplicit.hudNormalHeight, 3);
      daemonPid = clientA.getStatus().pid;
    } finally {
      daemonPid = daemonPid || clientA.getStatus().pid || clientB.getStatus().pid;
      clientA.disconnect();
      clientB.disconnect();
    }
  } finally {
    await waitForPidExit(daemonPid, 2500);
    if (daemonPid > 0) {
      try {
        process.kill(daemonPid, "SIGKILL");
      } catch {
        // already exited
      }
      await waitForPidExit(daemonPid, 1000);
    }
    rmSync(workDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 50 });
  }
});
