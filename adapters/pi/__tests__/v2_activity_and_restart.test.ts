import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";

import { PiSessionState } from "../state.ts";
import { DaemonClient } from "../client.ts";
import { createAgentHudExtension } from "../extension.ts";

const __dirname = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(__dirname, "../../..");

function makeHost() {
  const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
  const commands = new Map<string, (args: string, ctx: any) => Promise<void> | void>();
  let footerInstance: any = undefined;
  let requestRenderCalls = 0;
  let sessionId = "sess-gen-1";

  const tui = {
    requestRender() {
      requestRenderCalls++;
    },
  };
  const footerData = {
    getGitBranch: () => "main",
    getExtensionStatuses: () => new Map<string, string>(),
    onBranchChange: () => () => {},
  };
  const ctx: any = {
    mode: "tui",
    hasUI: true,
    cwd: "/workspace/repo",
    model: { provider: "anthropic", id: "claude-sonnet-4", name: "Sonnet 4" },
    thinkingLevel: "high",
    getContextUsage: () => ({ tokens: 1000, contextWindow: 100000, percent: 1 }),
    sessionManager: {
      getSessionId: () => sessionId,
      getSessionName: () => "Test",
      getBranch: () => [],
      getHeader: () => ({ timestamp: new Date().toISOString() }),
    },
    ui: {
      setFooter(factory: any) {
        footerInstance?.dispose?.();
        footerInstance = factory ? factory(tui, {}, footerData) : undefined;
      },
      setWidget() {},
      notify() {},
    },
  };
  const pi: any = {
    on(ev: string, fn: any) {
      const list = handlers.get(ev) ?? [];
      list.push(fn);
      handlers.set(ev, list);
      return () => {};
    },
    registerCommand(name: string, opts: any) {
      commands.set(name, opts.handler);
    },
    getMcpServers: () => [],
    getThinkingLevel: () => "high",
  };
  return {
    pi,
    ctx,
    setSessionId(next: string) {
      sessionId = next;
    },
    getFooter: () => footerInstance,
    getRequestRenderCalls: () => requestRenderCalls,
    async emit(ev: string, payload: any = {}) {
      for (const fn of handlers.get(ev) ?? []) {
        await fn({ type: ev, ...payload }, ctx);
      }
    },
    async runCommand(name: string, args: string) {
      const h = commands.get(name);
      assert.ok(h);
      await h(args, ctx);
    },
  };
}

test("Pi captures rate_limit_observed_at_ms once on response and preserves it across redraws", () => {
  let fakeNow = 1_700_000_000_000;
  const st = new PiSessionState(() => fakeNow);
  st.onModelSelect({ provider: "anthropic", id: "claude-sonnet-4", name: "Sonnet 4" });
  st.onProviderResponse(200, {
    "anthropic-ratelimit-unified-5h-utilization": "0.55",
  });

  const p1 = st.toPayload(120) as any;
  assert.equal(p1.rate_limit_observed_at_ms, 1_700_000_000_000);

  // Advance clock 120s and redraw without new provider response -> observed_at_ms MUST stay unchanged!
  fakeNow += 120_000;
  const p2 = st.toPayload(120) as any;
  assert.equal(p2.rate_limit_observed_at_ms, 1_700_000_000_000);

  // Genuine second provider response updates observed_at_ms!
  fakeNow += 60_000;
  st.onProviderResponse(200, {
    "anthropic-ratelimit-unified-5h-utilization": "0.55",
  });
  const p3 = st.toPayload(120) as any;
  assert.equal(p3.rate_limit_observed_at_ms, 1_700_000_180_000);

  // Tool target redaction + lifetime counters beyond 20 tools + agent_end terminates running tools.
  for (let i = 1; i <= 25; i++) {
    fakeNow += 100;
    st.onToolExecutionStart(`t-${i}`, "bash", { command: `curl -H 'Authorization: Bearer sk-secret${i}' dev@example.com` });
    fakeNow += 50;
    st.onToolExecutionEnd(`t-${i}`, "bash", false, 50);
  }
  st.onToolExecutionStart("mcp-1", "mcp__codegraph__find", { query: "foo" });
  st.onToolExecutionEnd("mcp-1", "mcp__codegraph__find", true, 30);
  // Start a running tool and trigger agent_end -> MUST terminate it and count it!
  st.onToolExecutionStart("run-1", "read", { path: "main.go" });
  st.onAgentEnd();

  const p4 = st.toPayload(120) as any;
  assert.equal(p4.activity?.tools_completed, 26, "lifetime tool counter must survive >20 tool cap + agent_end");
  assert.equal(p4.activity?.mcp_completed, 1);
  assert.equal(p4.activity?.mcp_errors, 1);
  assert.equal(
    p4.tools.some((t: any) => t.running === true),
    false,
    "agent_end must terminate all running tools",
  );
  const redactedJson = JSON.stringify(p4.tools);
  assert.equal(redactedJson.includes("sk-secret"), false, "tool target must be redacted");
  assert.equal(redactedJson.includes("dev@example.com"), false, "email in tool target must be redacted");
});

test("Pi clears stale rendered lines on valid empty frame, rejects stale session generation, and auto-redraws on expiry", async () => {
  let renderCalls = 0;
  let resolveStale: ((val: any) => void) | undefined;
  let mode: "initial" | "empty" | "hold_stale" | "expiry" = "initial";

  const mockClient = {
    connected: true,
    async render(req: { sessionId: string; width: number }) {
      renderCalls++;
      if (mode === "initial") {
        return {
          ok: true,
          width: req.width,
          elapsedMs: 1,
          lines: ["STALE-LINE-TO-CLEAR"],
          nextActivityExpiryUnixMs: Date.now() + 60,
        };
      }
      if (mode === "empty") {
        return {
          ok: true,
          width: req.width,
          elapsedMs: 1,
          lines: [],
          nextActivityExpiryUnixMs: 0,
        };
      }
      if (mode === "hold_stale") {
        return await new Promise((resolve) => {
          resolveStale = resolve;
        });
      }
      return {
        ok: true,
        width: req.width,
        elapsedMs: 1,
        lines: ["FRESH-SESSION-2"],
        nextActivityExpiryUnixMs: 0,
      };
    },
    disconnect() {
      this.connected = false;
    },
    resume() {
      this.connected = true;
    },
    isConnected() {
      return this.connected;
    },
    getStatus() {
      return { connected: this.connected, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false };
    },
  };

  const host = makeHost();
  const ext = createAgentHudExtension({
    clientFactory: () => mockClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  ext(host.pi);

  await host.emit("session_start", { reason: "startup" });
  await new Promise((r) => setTimeout(r, 25));
  assert.deepEqual(host.getFooter().render(100), ["STALE-LINE-TO-CLEAR"]);

  // Expiry timer fires automatically after ~60ms and receives valid empty frame {ok:true, lines:[]} -> MUST clear stale line!
  mode = "empty";
  await new Promise((r) => setTimeout(r, 140));
  assert.ok(renderCalls >= 2, `expiry timer should trigger automatic redraw, calls=${renderCalls}`);
  assert.deepEqual(
    host.getFooter().render(100),
    [],
    "valid empty frame {ok:true, lines:[]} MUST clear stale cached lines instead of keeping old lines or modelLabel",
  );

  // Start an in-flight render in session 1, then switch session -> late response from session 1 MUST be dropped!
  mode = "hold_stale";
  await host.emit("turn_start", {});
  await new Promise((r) => setTimeout(r, 35));
  assert.ok(resolveStale, "expected in-flight render for session 1");

  // Switch to session 2!
  mode = "expiry";
  host.setSessionId("sess-gen-2");
  await host.emit("session_start", { reason: "switch" });
  await new Promise((r) => setTimeout(r, 25));
  assert.deepEqual(host.getFooter().render(100), ["FRESH-SESSION-2"]);

  // Now resolve the stale session-1 response -> MUST be ignored!
  resolveStale({ ok: true, width: 100, elapsedMs: 1, lines: ["ZOMBIE-OLD-SESSION"] });
  await new Promise((r) => setTimeout(r, 25));
  assert.deepEqual(
    host.getFooter().render(100),
    ["FRESH-SESSION-2"],
    "stale response from previous session generation MUST NOT overwrite active session",
  );

  await host.emit("session_shutdown", { reason: "quit" });
});

test("Pi /agent-hud off during in-flight render does not deadlock subsequent re-enable", async () => {
  let resolveHung: ((val: any) => void) | undefined;
  let calls = 0;

  const mockClient = {
    connected: true,
    async render(req: { width: number }) {
      calls++;
      if (calls === 1) {
        return await new Promise((resolve) => {
          resolveHung = resolve;
        });
      }
      return {
        ok: true,
        width: req.width,
        elapsedMs: 1,
        lines: ["RE-ENABLED-OK"],
        nextActivityExpiryUnixMs: 0,
      };
    },
    disconnect() {
      this.connected = false;
    },
    resume() {
      this.connected = true;
    },
    isConnected() {
      return this.connected;
    },
    getStatus() {
      return { connected: this.connected, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false };
    },
  };

  let cmdHandler: ((args: string, ctx: any) => Promise<void>) | undefined;
  const host = makeHost();
  (host.pi as any).registerCommand = (_name: string, def: { handler: (args: string, ctx: any) => Promise<void> }) => {
    cmdHandler = def.handler;
  };
  const ext = createAgentHudExtension({
    clientFactory: () => mockClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  ext(host.pi);

  // Start initial session -> render #1 stays in-flight.
  await host.emit("session_start", { reason: "startup" });
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(resolveHung, "expected initial render to be in-flight");
  assert.ok(cmdHandler, "expected /agent-hud command handler registered");

  // Disable HUD via /agent-hud off WHILE render #1 is still in-flight!
  await cmdHandler("off", host.ctx);
  // Resolve the old in-flight promise AFTER sessionGeneration was bumped.
  resolveHung({ ok: true, width: 100, elapsedMs: 1, lines: ["STALE-OFF"] });
  await new Promise((r) => setTimeout(r, 15));

  // Re-enable HUD via /agent-hud footer -> MUST dispatch render #2 and NOT be deadlocked by inFlight!
  await cmdHandler("footer", host.ctx);
  await new Promise((r) => setTimeout(r, 35));
  assert.ok(calls >= 2, `expected render #2 after re-enabling HUD, calls=${calls}`);
  assert.deepEqual(host.getFooter().render(100), ["RE-ENABLED-OK"]);

  await host.emit("session_shutdown", { reason: "quit" });
});

test("Pi client state machine upgrades older daemon once without killing newer daemon", async () => {
  if (process.platform === "win32") {
    return;
  }

  const workDir = mkdtempSync(join(tmpdir(), "ahud-up-"));
  const procs: Array<ReturnType<typeof spawn>> = [];
  try {
    const binOld = join(workDir, "agent-hud-old");
    const binCur = join(workDir, "agent-hud-cur");
    const binNew = join(workDir, "agent-hud-new");
    const pkgVerVar = "github.com/FlameMida/agent-hud/internal/adapter/inbound/cli.Version";

    for (const [out, ver] of [
      [binOld, "1.5.0"],
      [binCur, "2.0.0"],
      [binNew, "2.1.0"],
    ]) {
      execFileSync("go", ["build", "-ldflags", `-X ${pkgVerVar}=${ver}`, "-o", out, "./cmd/agent-hud"], {
        cwd: repoRoot,
        env: { ...process.env, CGO_ENABLED: "0" },
        stdio: "pipe",
      });
    }

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      HOME: workDir,
      XDG_CONFIG_HOME: join(workDir, "cfg"),
      XDG_CACHE_HOME: join(workDir, "cache"),
      XDG_DATA_HOME: join(workDir, "data"),
      AGENT_HUD_OFFLINE: "1",
    };
    delete env.XDG_RUNTIME_DIR;
    delete env.AGENT_HUD_SOCKET;

    const waitSock = async (p: string) => {
      const deadline = Date.now() + 2500;
      while (Date.now() < deadline && !existsSync(p)) {
        await new Promise((r) => setTimeout(r, 20));
      }
    };

    // 1. Start old daemon 1.5.0; client running binary 2.0.0 connects -> smoothly upgrades to 2.0.0!
    const sock1 = join(workDir, "up1.sock");
    const oldProc = spawn(binOld, ["daemon", "--socket", sock1, "--idle-timeout", "5s"], { env, stdio: "ignore" });
    procs.push(oldProc);
    await waitSock(sock1);

    const clientUpgrade = new DaemonClient({
      binaryPath: binCur,
      socketPath: sock1,
      idleTimeout: "1s",
      env,
    });
    const res1 = await clientUpgrade.render({
      sessionId: "up-1",
      width: 100,
      cwd: workDir,
      payload: { model: { id: "claude-sonnet-4", display_name: "Sonnet Upgraded" } },
    });
    assert.ok(res1 && res1.ok, "upgrade render must succeed");
    assert.equal(clientUpgrade.getStatus().version, "2.0.0", "client 2.0.0 must upgrade older daemon 1.5.0 to 2.0.0");
    clientUpgrade.disconnect();

    // 2. Start newer daemon 2.1.0; client running binary 2.0.0 connects -> MUST NOT kill 2.1.0!
    const sock2 = join(workDir, "up2.sock");
    const newProc = spawn(binNew, ["daemon", "--socket", sock2, "--idle-timeout", "5s"], { env, stdio: "ignore" });
    procs.push(newProc);
    await waitSock(sock2);

    const clientOlder = new DaemonClient({
      binaryPath: binCur,
      socketPath: sock2,
      idleTimeout: "1s",
      env,
    });
    const res2 = await clientOlder.render({
      sessionId: "up-2",
      width: 100,
      cwd: workDir,
      payload: { model: { id: "claude-sonnet-4", display_name: "Sonnet KeepNewer" } },
    });
    assert.ok(res2 && res2.ok, "older client connecting to newer daemon must still render cleanly");
    assert.equal(clientOlder.getStatus().version, "2.1.0", "older client 2.0.0 MUST NOT kill newer daemon 2.1.0");
    clientOlder.disconnect();
  } finally {
    const waitExit = (p: ReturnType<typeof spawn>) =>
      new Promise<void>((resolve) => {
        if (p.exitCode !== null || p.signalCode !== null) {
          resolve();
          return;
        }
        const timer = setTimeout(() => {
          try {
            p.kill("SIGKILL");
          } catch {
            /* ignore */
          }
          resolve();
        }, 2000);
        p.once("exit", () => {
          clearTimeout(timer);
          resolve();
        });
        try {
          p.kill("SIGTERM");
        } catch {
          clearTimeout(timer);
          resolve();
        }
      });
    await Promise.all(procs.map(waitExit));
    rmSync(workDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 50 });
  }
});

test("Pi bounded 60s MCP error survives 6 reads, 6 concurrent running tools, >20 history, and multiple MCP errors", () => {
  let fakeNow = 1_700_000_000_000;
  const st = new PiSessionState(() => fakeNow);

  // Trigger an MCP error on codegraph at T=0.
  st.onToolExecutionStart("mcp-err-1", "mcp__codegraph__find", { query: "foo" });
  fakeNow += 50;
  st.onToolExecutionEnd("mcp-err-1", "mcp__codegraph__find", true, 50);

  // 1) Follow with 6 normal reads -> MCP error MUST still be present in 6-slot payload.tools & mcp.used_servers!
  for (let i = 1; i <= 6; i++) {
    fakeNow += 100;
    st.onToolExecutionStart(`read-${i}`, "read", { path: `f${i}.ts` });
    fakeNow += 20;
    st.onToolExecutionEnd(`read-${i}`, "read", false, 20);
  }
  const pAfterReads = st.toPayload(100) as any;
  assert.ok(
    pAfterReads.tools.some((t: any) => t.is_mcp && t.has_error && t.name === "mcp:codegraph"),
    `MCP error must survive 6 reads, got tools=${JSON.stringify(pAfterReads.tools)}`,
  );
  assert.ok(
    Array.isArray(pAfterReads.mcp?.used_servers) && pAfterReads.mcp.used_servers.includes("codegraph"),
    `mcp.used_servers must retain codegraph, got ${JSON.stringify(pAfterReads.mcp)}`,
  );

  // 2) Exceed 20 completed history entries -> MCP error still survives independently within 60s!
  for (let i = 1; i <= 24; i++) {
    fakeNow += 100;
    st.onToolExecutionStart(`hist-${i}`, "bash", { command: `echo ${i}` });
    fakeNow += 20;
    st.onToolExecutionEnd(`hist-${i}`, "bash", false, 20);
  }
  const pAfter24 = st.toPayload(100) as any;
  assert.ok(
    pAfter24.tools.some((t: any) => t.is_mcp && t.has_error && t.name === "mcp:codegraph"),
    `MCP error must survive >20 completed tool history, got tools=${JSON.stringify(pAfter24.tools)}`,
  );

  // 3) Add a second MCP error (blender) + 6 concurrent running tools saturating 6-slot capacity ->
  //    MUST reserve up to 2 slots for newest MCP errors even with 6 running tools!
  fakeNow += 200;
  st.onToolExecutionStart("mcp-err-2", "mcp__blender__render", {});
  fakeNow += 50;
  st.onToolExecutionEnd("mcp-err-2", "mcp__blender__render", true, 50);

  for (let i = 1; i <= 6; i++) {
    fakeNow += 10;
    st.onToolExecutionStart(`run-sat-${i}`, "bash", { command: `sleep ${i}` });
  }
  const pSaturated = st.toPayload(100) as any;
  assert.equal(pSaturated.tools.length, 6, "payload.tools cap must remain 6");
  const errNames = pSaturated.tools.filter((t: any) => t.is_mcp && t.has_error).map((t: any) => t.name);
  assert.ok(
    errNames.includes("mcp:blender") && errNames.includes("mcp:codegraph"),
    `6 saturated running tools MUST reserve 2 slots for newest MCP errors, got errNames=${JSON.stringify(errNames)} tools=${JSON.stringify(pSaturated.tools)}`,
  );

  // 4) Advance past 60s window -> MCP errors expire out of reserved slots cleanly.
  fakeNow += 61_000;
  const pExpired = st.toPayload(100) as any;
  assert.equal(
    pExpired.tools.some((t: any) => t.is_mcp && t.has_error),
    false,
    `MCP error >60s old must expire out of reserved slots, got ${JSON.stringify(pExpired.tools)}`,
  );
  assert.ok(
    Array.isArray(pExpired.mcp?.used_servers) && pExpired.mcp.used_servers.includes("codegraph"),
    `mcp.used_servers must still preserve session used servers after error expires`,
  );
});

test("Pi sanitizes missing and sensitive toolCallId with zero cleartext leakage and closes anonymous tools", () => {
  let fakeNow = 1_700_000_100_000;
  const st = new PiSessionState(() => fakeNow);

  // Missing toolCallId with sensitive tool names + explicit sensitive toolCallId.
  st.onToolExecutionStart("", "mcp__dev@example.com__find", { query: "q" });
  st.onToolExecutionStart("", "mcp__sk-ant-dummy123456__find", { query: "q" });
  st.onToolExecutionStart("agy-0123456789ab", "mcp__codegraph__search", { query: "q" });
  st.onToolExecutionStart("sk-ant-callsecret999", "bash", { command: "ls" });

  const pRunning = st.toPayload(80) as any;
  const rawRunning = JSON.stringify(pRunning);
  for (const secret of ["dev@example.com", "sk-ant-dummy123456", "agy-0123456789ab", "sk-ant-callsecret999"]) {
    assert.equal(rawRunning.includes(secret), false, `running payload leaked secret ${secret}: ${rawRunning}`);
  }

  // Close anonymous tool via empty toolCallId -> must match and increment mcp_completed accurately!
  fakeNow += 100;
  st.onToolExecutionEnd("", "mcp__dev@example.com__find", false, 100);
  fakeNow += 100;
  st.onToolExecutionEnd("", "mcp__sk-ant-dummy123456__find", true, 100);
  fakeNow += 100;
  st.onToolExecutionEnd("agy-0123456789ab", "mcp__codegraph__search", false, 100);

  const pAfter = st.toPayload(80) as any;
  const rawAfter = JSON.stringify(pAfter);
  for (const secret of ["dev@example.com", "sk-ant-dummy123456", "agy-0123456789ab", "sk-ant-callsecret999"]) {
    assert.equal(rawAfter.includes(secret), false, `completed payload leaked secret ${secret}: ${rawAfter}`);
  }
  assert.equal(pAfter.activity?.mcp_completed, 3, `expected 3 closed MCP calls, got ${JSON.stringify(pAfter.activity)}`);
  assert.equal(pAfter.activity?.mcp_errors, 1, `expected 1 MCP error, got ${JSON.stringify(pAfter.activity)}`);
});

test("Pi resetForSession clears stale MCP servers across empty, populated, and throwing hosts", () => {
  let fakeNow = 1_700_000_200_000;
  const st = new PiSessionState(() => fakeNow);

  const mkCtx = (sid: string) => ({
    cwd: "/workspace/repo",
    sessionManager: {
      getSessionId: () => sid,
      getSessionName: () => sid,
      getBranch: () => [],
      getHeader: () => ({ timestamp: new Date(fakeNow).toISOString() }),
    },
  });

  // Seed session 1 with configured + used + errored MCP servers.
  st.hydrateFromContext(mkCtx("s1"), { getMcpServers: () => ["old-mcp", "agent-hud"] });
  st.onToolExecutionStart("m1", "mcp__old-used__call", {});
  st.onToolExecutionEnd("m1", "mcp__old-used__call", true, 20);
  const p1 = st.toPayload(100) as any;
  assert.deepEqual(p1.mcp?.server_names, ["old-mcp"]);
  assert.deepEqual(p1.mcp?.used_servers, ["old-used"]);

  // Case 1: new session host returns [] -> zero old MCP residue!
  st.resetForSession(mkCtx("s2"), { getMcpServers: () => [] });
  const pEmpty = st.toPayload(100) as any;
  assert.equal(pEmpty.mcp, undefined, `expected undefined mcp on empty new session, got ${JSON.stringify(pEmpty.mcp)}`);
  assert.equal(pEmpty.tools, undefined, `expected no old MCP error chips after reset, got ${JSON.stringify(pEmpty.tools)}`);

  // Re-seed then Case 2: new session host returns ["new-mcp", "agent-hud"] -> only ["new-mcp"], zero old residue!
  st.onToolExecutionStart("m2", "mcp__stale-srv__call", {});
  st.onToolExecutionEnd("m2", "mcp__stale-srv__call", false, 10);
  st.resetForSession(mkCtx("s3"), { getMcpServers: () => ["new-mcp", "agent-hud"] });
  const pNew = st.toPayload(100) as any;
  assert.deepEqual(pNew.mcp?.server_names, ["new-mcp"]);
  assert.equal(pNew.mcp?.used_servers, undefined, `stale used_servers leaked: ${JSON.stringify(pNew.mcp)}`);
  assert.equal(pNew.mcp?.server_count, 1);

  // Case 3: new session host throws in getMcpServers() -> zero old MCP residue (server_count cleared to 0)!
  st.resetForSession(mkCtx("s4"), {
    getMcpServers: () => {
      throw new Error("mcp unavailable");
    },
  });
  const pThrow = st.toPayload(100) as any;
  assert.equal(pThrow.mcp, undefined, `expected undefined mcp when getMcpServers throws, got ${JSON.stringify(pThrow.mcp)}`);
});
