import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { chmodSync, existsSync, mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";

import {
  DaemonClient,
  isCacheIsolatedSocketPath,
  normalizeCacheDirForHash,
  resolveCacheDirHash,
  resolveSocketPath,
  validateSocketPath,
} from "../client.ts";
import { createAgentHudExtension } from "../extension.ts";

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

test("T06: hudLineRoles 经真实 Go Daemon IPC 1:1 透传", async () => {
  if (process.platform === "win32") {
    return;
  }
  const workDir = mkdtempSync(join(tmpdir(), "ahud-roles-e2e-"));
  const sockDir = mkdtempSync("/tmp/ahud-r-");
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
        layout: { paddingTop: 1 },
        pricing: { autoRefresh: false },
        update: { mode: "off" },
      }),
      "utf8",
    );

    const sockPath = join(sockDir, "d.sock");
    const env: NodeJS.ProcessEnv = {
      ...process.env,
      HOME: workDir,
      XDG_CONFIG_HOME: join(workDir, "cfg"),
      XDG_CACHE_HOME: join(workDir, "cache"),
      XDG_DATA_HOME: join(workDir, "data"),
      AGENT_HUD_DAEMON_IDLE_TIMEOUT: "400ms",
      AGENT_HUD_OFFLINE: "1",
    };

    const client = new DaemonClient({
      binaryPath: binPath,
      socketPath: sockPath,
      idleTimeout: "400ms",
      env,
    });
    try {
      const wide = await client.render({
        sessionId: "roles-e2e",
        width: 120,
        cwd: workDir,
        payload: {
          session_id: "roles-e2e",
          cwd: workDir,
          terminal_width: 120,
          terminal_height: 24,
          surface: "footer",
          status: { state: "working" },
          model: { provider: "anthropic", id: "claude-sonnet-4-5", display_name: "Sonnet 4.5" },
          context: { used_tokens: 100000, max_tokens: 1000000, used_percentage: 10 },
          rate_limit_status: 200,
          rate_limit_headers: { "anthropic-ratelimit-unified-5h-utilization": "0.35" },
          tools: [{ id: "t1", name: "read_file", target: "a.go", running: true, duration_ms: 150 }],
          activity: { tools_completed: 2 },
          mcp: { server_count: 1, used_servers: ["codegraph"] },
          speed: { current_tok_sec: 74, session_avg_tok_sec: 62, sample_count: 2 },
        },
      });
      assert.ok(wide && wide.ok, `expected successful render, got ${JSON.stringify(wide)}`);
      assert.ok(Array.isArray(wide.hudLineRoles), `expected hudLineRoles array, got ${JSON.stringify(wide)}`);
      assert.equal(wide.hudLineRoles.length, wide.lines.length, "hudLineRoles must match lines 1:1");
      assert.deepEqual(wide.hudLineRoles, ["blank", "identity", "metrics", "activity", "bottom"]);
      daemonPid = client.getStatus().pid;
    } finally {
      daemonPid = daemonPid || client.getStatus().pid;
      client.disconnect();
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
    rmSync(sockDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 50 });
    rmSync(workDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 50 });
  }
});

test("T06: capCachedLinesForSync 严格对齐 Go 4/5 行真值表且优雅兼容旧 Daemon", async () => {
  async function runSyncCapScenario(opts: {
    lines: string[];
    roles?: string[];
    hudNormalHeight?: number;
    hudHasNotice?: boolean;
    dropToHeight: number;
    extVisible?: boolean;
  }): Promise<string[]> {
    let termRows = 30;
    let firstDone = false;
    const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
    const extStatuses = new Map<string, string>();
    let footerComp: any = null;
    const tui = {
      terminal: {
        get rows() {
          return termRows;
        },
      },
      requestRender() {},
    };
    const ctx: any = {
      mode: "tui",
      cwd: "/tmp/proj",
      sessionManager: { getSessionId: () => "cap-test", getBranch: () => [], getLeafEntry: () => null },
      ui: {
        setWidget() {},
        setFooter(factory: any) {
          footerComp = factory
            ? factory(tui, {}, {
                getGitBranch: () => "main",
                getExtensionStatuses: () => extStatuses,
                onBranchChange: () => () => {},
              })
            : null;
        },
        notify() {},
      },
    };
    const pi = {
      on(ev: string, fn: (e: any, c: any) => any) {
        const list = handlers.get(ev) ?? [];
        list.push(fn);
        handlers.set(ev, list);
      },
      registerCommand() {},
    };
    const client = {
      async render(req: any) {
        if (!firstDone) {
          firstDone = true;
          const res: any = {
            ok: true,
            width: req.width,
            elapsedMs: 1,
            lines: opts.lines,
            hudNormalHeight: opts.hudNormalHeight,
            hudHasNotice: opts.hudHasNotice ?? false,
          };
          if (opts.roles !== undefined) {
            res.hudLineRoles = opts.roles;
          }
          return res;
        }
        return await new Promise(() => {});
      },
      disconnect() {},
      isConnected: () => true,
      getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.1.0", pid: 1, binaryMissing: false }),
    };

    const ext = createAgentHudExtension({
      clientFactory: () => client,
      resolveBinary: () => "/bin/agent-hud",
      env: { ...process.env, AGENT_HUD_PI_SURFACE: "footer" },
    });
    ext(pi);
    for (const fn of handlers.get("session_start") ?? []) {
      await fn({ reason: "startup" }, ctx);
    }
    await new Promise((r) => setTimeout(r, 25));
    assert.ok(footerComp, "footer component must be mounted");

    termRows = opts.dropToHeight;
    if (opts.extVisible) {
      extStatuses.set("ext", "EXT");
    }
    const rendered: string[] = footerComp.render(120);
    for (const fn of handlers.get("session_shutdown") ?? []) {
      await fn({ reason: "quit" }, ctx);
    }
    return rendered;
  }

  // Helper: map desired hudCapacity (when extVisible=false, surface=footer reserved=6) to terminal height H.
  // For H >= 20: hardMax = H - 6. For H < 20: hardMax = min(H - 6, floor(H / 4)).
  // Exact reachable heights:
  // cap=1 -> H=7 (hardMax=1); cap=2 -> H=8 (hardMax=2); cap=3 -> H=12 (hardMax=3); cap=4 -> H=16 (hardMax=4); cap=5 -> H=20? (20-6=14), use hudNormalHeight=5+extVisible or H=20 with stableMax!
  const agy5Lines = ["R1-id", "R2-ctx", "R3-gemini", "R4-3p", "R5-bottom"];
  const agy5Roles = ["identity", "metrics", "primary_quota", "secondary_quota", "bottom"];

  // 1. 5-row Agy narrow: hudCap=4 (H=16, no Notice) -> drops R4(secondary_quota), keeps [R1, R2, R3, R5]!
  assert.deepEqual(
    await runSyncCapScenario({
      lines: agy5Lines,
      roles: agy5Roles,
      hudNormalHeight: 5,
      hudHasNotice: false,
      dropToHeight: 16,
    }),
    ["R1-id", "R2-ctx", "R3-gemini", "R5-bottom"],
    "5-row Agy hudCap=4 must drop R4(secondary_quota) and keep R5(bottom)",
  );

  // 2. 5-row Agy narrow: hudCap=3 (H=12, no Notice) -> drops R4+R3, keeps [R1, R2, R5]!
  assert.deepEqual(
    await runSyncCapScenario({
      lines: agy5Lines,
      roles: agy5Roles,
      hudNormalHeight: 5,
      hudHasNotice: false,
      dropToHeight: 12,
    }),
    ["R1-id", "R2-ctx", "R5-bottom"],
    "5-row Agy hudCap=3 must drop R4+R3 and keep R5(bottom)",
  );

  // 3. 5-row Agy narrow + Notice: hudCap=4 (H=16) -> bodyCap=3 -> drops R4+R3, keeps [R1, R2, R5, Notice]!
  assert.deepEqual(
    await runSyncCapScenario({
      lines: [...agy5Lines, "⚠ Notice"],
      roles: [...agy5Roles, "notice"],
      hudNormalHeight: 5,
      hudHasNotice: true,
      dropToHeight: 16,
    }),
    ["R1-id", "R2-ctx", "R5-bottom", "⚠ Notice"],
    "5-row Agy + Notice hudCap=4 must keep [R1, R2, R5, Notice]",
  );

  // 4. 5-row Agy narrow + Notice: hudCap=5 (H=24, stableMax=5) -> bodyCap=4 -> drops R4, keeps [R1, R2, R3, R5, Notice]!
  assert.deepEqual(
    await runSyncCapScenario({
      lines: [...agy5Lines, "⚠ Notice"],
      roles: [...agy5Roles, "notice"],
      hudNormalHeight: 5,
      hudHasNotice: true,
      dropToHeight: 24,
    }),
    ["R1-id", "R2-ctx", "R3-gemini", "R5-bottom", "⚠ Notice"],
    "5-row Agy + Notice hudCap=5 must drop R4 and keep [R1, R2, R3, R5, Notice]",
  );

  // 5. 4-row wide + extVisible (H=24, stableMax=4, extRows=1 -> hudCap=3) -> drops R3(activity), keeps [R1, R2, R4(bottom), EXT]!
  assert.deepEqual(
    await runSyncCapScenario({
      lines: ["R1-id", "R2-ctx", "R3-act", "R4-bottom"],
      roles: ["identity", "metrics", "activity", "bottom"],
      hudNormalHeight: 4,
      hudHasNotice: false,
      dropToHeight: 24,
      extVisible: true,
    }),
    ["R1-id", "R2-ctx", "R4-bottom", "EXT"],
    "4-row wide with ext must drop R3(activity) and protect R4(bottom)",
  );

  // 6. hudCap=1 with Notice (H=7) -> drops Notice and keeps R1-id only!
  assert.deepEqual(
    await runSyncCapScenario({
      lines: ["R1-id", "R2-ctx", "R3-act", "R4-bottom", "⚠ Notice"],
      roles: ["identity", "metrics", "activity", "bottom", "notice"],
      hudNormalHeight: 4,
      hudHasNotice: true,
      dropToHeight: 7,
    }),
    ["R1-id"],
    "hudCap=1 must keep R1 only and drop Notice",
  );

  // 7. Legacy daemon omitting hudLineRoles -> degrades gracefully without throwing.
  assert.deepEqual(
    await runSyncCapScenario({
      lines: ["R1-id", "R2-ctx", "R3-act", "R4-bottom"],
      roles: undefined,
      hudNormalHeight: 4,
      hudHasNotice: false,
      dropToHeight: 12,
    }),
    ["R1-id", "R2-ctx", "R3-act"],
    "legacy daemon omitting hudLineRoles must fall back safely",
  );
});

test("T03: Scheme B short XDG_RUNTIME_DIR, 95/96/97 UTF-8 boundary, cross-language CacheDirHash vectors, and control-char rejection", () => {
  const sha = (s: string) => (s ? createHash("sha256").update(s, "utf8").digest("hex") : "");

  // 1. Distinct XDG_CACHE_HOME under same XDG_RUNTIME_DIR produces distinct d-<hash[:12]>.sock.
  const sA = resolveSocketPath({ XDG_RUNTIME_DIR: "/run/user/1000", XDG_CACHE_HOME: "/tmp/cache-a" }, "linux", 1000);
  const sB = resolveSocketPath({ XDG_RUNTIME_DIR: "/run/user/1000", XDG_CACHE_HOME: "/tmp/cache-b" }, "linux", 1000);
  assert.notEqual(sA, sB);
  assert.equal(sA, `/run/user/1000/agent-hud/d-${sha("/tmp/cache-a/agent-hud").slice(0, 12)}.sock`);
  assert.equal(isCacheIsolatedSocketPath("linux", sA, { XDG_RUNTIME_DIR: "/run/user/1000", XDG_CACHE_HOME: "/tmp/cache-a" }, "/work"), true);

  // 2. Exact 95 / 96 / 97 UTF-8 byte boundary (ASCII & multibyte "中").
  const cacheEnv = "/tmp/boundary-cache";
  const epHex = sha(`${cacheEnv}/agent-hud`);
  const wantFallback = `/tmp/ahud-1000/d-${epHex.slice(0, 8)}.sock`;
  const rt95 = "/" + "a".repeat(64);
  const rt96 = "/" + "a".repeat(65);
  const rt97 = "/" + "a".repeat(66);
  const rtUTF895 = "/" + "中".repeat(21) + "x";
  const rtUTF896 = "/" + "中".repeat(21) + "xx";
  const rtUTF897 = "/" + "中".repeat(21) + "xxx";

  assert.equal(resolveSocketPath({ XDG_RUNTIME_DIR: rt95, XDG_CACHE_HOME: cacheEnv }, "linux", 1000), `${rt95}/agent-hud/d-${epHex.slice(0, 12)}.sock`);
  assert.equal(resolveSocketPath({ XDG_RUNTIME_DIR: rtUTF895, XDG_CACHE_HOME: cacheEnv }, "linux", 1000), `${rtUTF895}/agent-hud/d-${epHex.slice(0, 12)}.sock`);
  assert.equal(resolveSocketPath({ XDG_RUNTIME_DIR: rt96, XDG_CACHE_HOME: cacheEnv }, "linux", 1000), wantFallback);
  assert.equal(resolveSocketPath({ XDG_RUNTIME_DIR: rt97, XDG_CACHE_HOME: cacheEnv }, "linux", 1000), wantFallback);
  assert.equal(resolveSocketPath({ XDG_RUNTIME_DIR: rtUTF896, XDG_CACHE_HOME: cacheEnv }, "linux", 1000), wantFallback);
  assert.equal(resolveSocketPath({ XDG_RUNTIME_DIR: rtUTF897, XDG_CACHE_HOME: cacheEnv }, "linux", 1000), wantFallback);

  // 3. Trailing-space & relative XDG_CACHE_HOME yield isCacheIsolatedSocketPath === false.
  for (const env of [
    { XDG_RUNTIME_DIR: "/run/user/1000", XDG_CACHE_HOME: "/tmp/cache " },
    { XDG_CACHE_HOME: "/tmp/cache " },
    { XDG_RUNTIME_DIR: "/run/user/1000", XDG_CACHE_HOME: "rel/cache" },
    { XDG_CACHE_HOME: "rel/cache" },
    {},
  ]) {
    const p = resolveSocketPath(env, "linux", 1000);
    assert.equal(isCacheIsolatedSocketPath("linux", p, env, "/work"), false, `expected non-isolated for ${JSON.stringify(env)}`);
  }

  // 4. Shared cross-language CacheDirHash vectors (identical to Go TestCacheDirHashCrossLanguageVectors).
  const vectors: Array<[string, NodeJS.Platform, string, string, string]> = [
    ["posix_clean", "linux", "/tmp/a/./b//c/", "/work", "/tmp/a/b/c"],
    ["posix_trailing_space", "linux", "/tmp/cache /agent-hud", "/work", "/tmp/cache /agent-hud"],
    ["posix_case_preserved", "darwin", "/Users/Alice/Cache/Agent-HUD", "/work", "/Users/Alice/Cache/Agent-HUD"],
    ["posix_relative_with_cwd", "linux", "rel/cache/agent-hud", "/work/dir", "/work/dir/rel/cache/agent-hud"],
    ["posix_relative_no_cwd", "linux", "rel/cache/agent-hud", "", ""],
    ["posix_utf8", "linux", "/tmp/缓存/agent-hud/", "/work", "/tmp/缓存/agent-hud"],
    ["posix_control_char", "linux", "/tmp/bad\ncache", "/work", ""],
    ["win_drive_slash_case", "win32", "C:/Users/Alice/AppData/Local/agent-hud/cache/", "C:\\Work", "c:\\users\\alice\\appdata\\local\\agent-hud\\cache"],
    ["win_drive_root", "win32", "D:/", "C:\\Work", "d:\\"],
    ["win_drive_root_dotdot", "win32", "D:\\a\\..", "C:\\Work", "d:\\"],
    ["win_unc_clean", "win32", "//Server/Share/Sub/../Cache/", "C:\\Work", "\\\\server\\share\\cache"],
    ["win_unc_root", "win32", "\\\\Server\\Share\\", "C:\\Work", "\\\\server\\share"],
    ["win_drive_relative_foo", "win32", "C:foo", "C:\\Work", ""],
    ["win_drive_relative_bare", "win32", "C:", "C:\\Work", ""],
    ["win_rooted_no_drive", "win32", "\\foo\\bar", "C:\\Work", ""],
    ["win_relative_with_cwd", "win32", "rel/cache", "C:\\Work\\Proj", "c:\\work\\proj\\rel\\cache"],
    ["win_relative_no_cwd", "win32", "rel/cache", "", ""],
    ["win_control_char", "win32", "C:\\bad\x00cache", "C:\\Work", ""],
    ["empty_dir", "linux", "", "/work", ""],
  ];
  for (const [name, plat, dir, cwd, wantNorm] of vectors) {
    assert.equal(normalizeCacheDirForHash(plat, dir, cwd), wantNorm, `vector ${name}`);
  }
  assert.equal(resolveCacheDirHash({}, "linux", "/work"), "");
  assert.equal(resolveCacheDirHash({ HOME: "/home/alice" }, "linux", "/work"), sha("/home/alice/.cache/agent-hud"));
  assert.equal(resolveCacheDirHash({ LOCALAPPDATA: "C:\\Users\\Alice\\AppData\\Local" }, "win32", "C:\\Work"), sha("c:\\users\\alice\\appdata\\local\\agent-hud\\cache"));
  assert.notEqual(
    resolveCacheDirHash({ XDG_CACHE_HOME: "/tmp/cache" }, "linux", "/work"),
    resolveCacheDirHash({ XDG_CACHE_HOME: "/tmp/cache " }, "linux", "/work"),
  );

  // 5. Control characters rejected across validateSocketPath, resolveSocketPath, and DaemonClient constructor.
  for (const bad of ["/tmp/a\nb.sock", "/tmp/a\rb.sock", "/tmp/a\tb.sock", "/tmp/a\x00b.sock", "/tmp/a\x7fb.sock", "\t"]) {
    assert.throws(() => validateSocketPath(bad));
    assert.throws(() => resolveSocketPath({ AGENT_HUD_SOCKET: bad }, "linux", 1000));
    assert.throws(() => new DaemonClient({ binaryPath: "/bin/echo", socketPath: bad }));
    assert.throws(() => new DaemonClient({ binaryPath: "/bin/echo", env: { AGENT_HUD_SOCKET: bad } }));
  }
});

test("T03: DaemonClient CacheDirHash handshake matrix (explicitSocket precedence, legacy isolated compat without auto-upgrade, and post-spawn mismatch rejection)", async () => {
  if (process.platform === "win32") {
    return;
  }
  const baseDir = mkdtempSync("/tmp/ahud-t03-");
  try {
    const startMockDaemon = async (
      sockPath: string,
      helloOpts: { version?: string; cacheDirHash?: string; capabilities?: string[] },
    ) => {
      let shutdownCount = 0;
      let renderCount = 0;
      const sockets = new Set<any>();
      const srv = createServer((socket) => {
        sockets.add(socket);
        socket.unref();
        let buf = "";
        socket.setEncoding("utf8");
        socket.on("data", (ch: string) => {
          buf += ch;
          let nl = buf.indexOf("\n");
          while (nl !== -1) {
            const ln = buf.slice(0, nl).trim();
            buf = buf.slice(nl + 1);
            if (ln) {
              const req = JSON.parse(ln);
              if (req.type === "hello") {
                const resp: Record<string, unknown> = {
                  id: req.id,
                  type: "hello_ok",
                  protocol: 1,
                  version: helloOpts.version ?? "1.0.0",
                  pid: process.pid,
                  capabilities: helloOpts.capabilities ?? ["render", "shutdown", "pi_usage_v2"],
                };
                if (helloOpts.cacheDirHash !== undefined) {
                  resp.cacheDirHash = helloOpts.cacheDirHash;
                }
                socket.write(JSON.stringify(resp) + "\n");
              } else if (req.type === "shutdown") {
                shutdownCount++;
                socket.write(JSON.stringify({ id: req.id, type: "ok" }) + "\n");
              } else if (req.type === "render") {
                renderCount++;
                socket.write(JSON.stringify({ id: req.id, type: "render_result", ok: true, lines: ["OK"], width: req.width, elapsedMs: 1 }) + "\n");
              }
            }
            nl = buf.indexOf("\n");
          }
        });
      });
      srv.unref();
      await new Promise<void>((res, rej) => { srv.once("error", rej); srv.listen(sockPath, res); });
      return {
        getCounts: () => ({ shutdownCount, renderCount }),
        close: () => {
          for (const s of sockets) s.destroy();
          srv.close();
        },
      };
    };

    // (1) opts.socketPath takes precedence over AGENT_HUD_SOCKET AND forwards --socket string on spawn;
    //     hasExplicitSocket=true (both via opts.socketPath and via AGENT_HUD_SOCKET) rejects missing-hash legacy daemon!
    {
      const envSocket = join(baseDir, "env.sock");
      const optSocket = join(baseDir, "opt.sock");
      const env = { ...process.env, XDG_CACHE_HOME: join(baseDir, "c1"), AGENT_HUD_SOCKET: envSocket };
      const goodHash = resolveCacheDirHash(env);

      // Put valid daemon on optSocket and missing-hash daemon on envSocket -> opts.socketPath wins!
      const optSrv = await startMockDaemon(optSocket, { version: "2.0.0", cacheDirHash: goodHash });
      const envSrv = await startMockDaemon(envSocket, { version: "2.0.0" });
      const cOpt = new DaemonClient({ binaryPath: "/bin/echo", expectedVersion: "2.0.0", socketPath: optSocket, env });
      const cEnv = new DaemonClient({ binaryPath: "/bin/echo", expectedVersion: "2.0.0", env });
      try {
        assert.equal(cOpt.getStatus().socketPath, optSocket, "opts.socketPath must take precedence over AGENT_HUD_SOCKET");
        const rOpt = await cOpt.render({ sessionId: "s1", width: 80, cwd: baseDir, payload: {} });
        assert.ok(rOpt?.ok, "matched opts.socketPath daemon must render");

        // AGENT_HUD_SOCKET pointing to missing-hash legacy daemon -> hasExplicitSocket=true MUST reject!
        const rEnv = await cEnv.render({ sessionId: "s2", width: 80, cwd: baseDir, payload: {} });
        assert.equal(rEnv, null, "AGENT_HUD_SOCKET (hasExplicitSocket=true) MUST reject missing cacheDirHash");
        assert.equal(envSrv.getCounts().renderCount, 0);
        assert.equal(envSrv.getCounts().shutdownCount, 0);
      } finally {
        cOpt.disconnect();
        cEnv.disconnect();
        optSrv.close();
        envSrv.close();
      }
    }

    // (2) Isolated default endpoint + missing cacheDirHash + pi_usage_v2 + older version:
    //     MUST allow legacy render compatibility WITHOUT triggering auto-upgrade shutdown!
    {
      const rtDir = join(baseDir, "rt2");
      const cacheHome = join(baseDir, "c2");
      mkdirSync(join(rtDir, "agent-hud"), { recursive: true });
      const env: NodeJS.ProcessEnv = { ...process.env, XDG_RUNTIME_DIR: rtDir, XDG_CACHE_HOME: cacheHome };
      delete env.AGENT_HUD_SOCKET;
      const defaultSock = resolveSocketPath(env);
      const legSrv = await startMockDaemon(defaultSock, {
        version: "1.0.0",
        capabilities: ["render", "shutdown", "pi_usage_v2"],
      });
      const client = new DaemonClient({ binaryPath: "/bin/echo", expectedVersion: "2.0.0", env });
      try {
        const res = await client.render({ sessionId: "s-leg", width: 80, cwd: baseDir, payload: {} });
        assert.ok(res?.ok, "isolated default endpoint missing hash with pi_usage_v2 must allow legacy render");
        assert.equal(legSrv.getCounts().shutdownCount, 0, "missing cacheDirHash MUST NOT trigger restartOutdatedDaemon shutdown");
      } finally {
        client.disconnect();
        legSrv.close();
      }
    }

    // (3) Mismatched cacheDirHash rejected on BOTH initial connect AND post-spawn connect (verifying --socket forwarding too)!
    {
      const optSock = join(baseDir, "spawn-mismatch.sock");
      const fakeBin = join(baseDir, "fake-mismatch-daemon");
      const wrongHash = "f".repeat(64);
      const argsLog = join(baseDir, "spawn-args.json");
      writeFileSync(
        fakeBin,
        `#!/usr/bin/env node
const { createServer } = require("node:net");
const { writeFileSync } = require("node:fs");
const args = process.argv.slice(2);
writeFileSync(${JSON.stringify(argsLog)}, JSON.stringify(args));
const sIdx = args.indexOf("--socket");
const sock = args[sIdx + 1];
const srv = createServer((c) => {
  let buf = ""; c.setEncoding("utf8");
  c.on("data", (ch) => {
    buf += ch; let nl = buf.indexOf("\\n");
    while (nl !== -1) {
      const ln = buf.slice(0, nl).trim(); buf = buf.slice(nl + 1);
      if (ln) {
        const req = JSON.parse(ln);
        if (req.type === "hello") c.write(JSON.stringify({ id: req.id, type: "hello_ok", protocol: 1, version: "2.0.0", pid: process.pid, cacheDirHash: ${JSON.stringify(wrongHash)}, capabilities: ["render", "shutdown", "pi_usage_v2"] }) + "\\n");
        else if (req.type === "render") c.write(JSON.stringify({ id: req.id, type: "render_result", ok: true, lines: ["SHOULD_NOT_HAPPEN"], width: 80, elapsedMs: 1 }) + "\\n");
      }
      nl = buf.indexOf("\\n");
    }
  });
});
srv.listen(sock);
setTimeout(() => process.exit(0), 2500).unref();
`,
        "utf8",
      );
      chmodSync(fakeBin, 0o755);

      const env = { ...process.env, XDG_CACHE_HOME: join(baseDir, "c3") };
      const client = new DaemonClient({
        binaryPath: fakeBin,
        expectedVersion: "2.0.0",
        socketPath: optSock,
        restartBudgetMs: 900,
        env,
      });
      try {
        const r = await client.render({ sessionId: "s-sp", width: 80, cwd: baseDir, payload: {} });
        assert.equal(r, null, "post-spawn daemon returning mismatched cacheDirHash MUST be rejected in performHandshake");
        assert.equal(existsSync(argsLog), true, "spawnDetachedDaemon must have launched fake binary");
        const spawnedArgs = JSON.parse(readFileSync(argsLog, "utf8"));
        assert.ok(spawnedArgs.includes("--socket") && spawnedArgs.includes(optSock), `spawned args must forward --socket ${optSock}: ${JSON.stringify(spawnedArgs)}`);
      } finally {
        client.disconnect();
      }
    }
  } finally {
    rmSync(baseDir, { recursive: true, force: true });
  }
});
