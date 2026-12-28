import test from "node:test";
import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { resolveAgentHudBinary } from "../binary.ts";
import { DaemonClient } from "../client.ts";
import { createAgentHudExtension } from "../extension.ts";
import { PiSessionState, filterRateLimitHeaders } from "../state.ts";

function makeTuiHost() {
  const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
  const commands = new Map<string, (args: string, ctx: any) => Promise<void> | void>();
  let footerInstance: any = undefined;
  const notifications: string[] = [];

  const tui = { requestRender() {} };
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
      getSessionId: () => "sess-review-1",
      getSessionName: () => "Review",
      getBranch: () => [],
      getHeader: () => ({ timestamp: new Date().toISOString() }),
    },
    ui: {
      setFooter(factory: any) {
        footerInstance?.dispose?.();
        footerInstance = factory ? factory(tui, {}, footerData) : undefined;
      },
      setWidget() {},
      notify(msg: string) {
        notifications.push(msg);
      },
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
    notifications,
    getFooter: () => footerInstance,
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

test("High #1: ensureClient must NOT call reconnect() during normal renders or in-flight bursts", async () => {
  let reconnectCalls = 0;
  let resumeCalls = 0;
  let renderCalls = 0;
  let releaseInFlight: (() => void) | undefined;

  const strictClient = {
    connected: true,
    async render(req: { width: number }) {
      renderCalls++;
      if (renderCalls === 1) {
        await new Promise<void>((resolve) => {
          releaseInFlight = resolve;
        });
      }
      return { ok: true, width: req.width, elapsedMs: 1, lines: [`frame-${renderCalls}`] };
    },
    disconnect() {
      this.connected = false;
    },
    resume() {
      resumeCalls++;
      this.connected = true;
    },
    reconnect() {
      reconnectCalls++;
      this.connected = false;
    },
    isConnected() {
      return this.connected;
    },
    getStatus() {
      return { connected: this.connected, socketPath: "/tmp/s", version: "0.2.0", pid: 1, binaryMissing: false };
    },
  };

  const host = makeTuiHost();
  const ext = createAgentHudExtension({
    clientFactory: () => strictClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  ext(host.pi);

  await host.emit("session_start", { reason: "startup" });
  // Wait for first render to become in-flight.
  await new Promise((r) => setTimeout(r, 35));
  assert.equal(renderCalls, 1, "first render should be in-flight");

  // Fire burst of events while render 1 is still in-flight!
  await host.emit("tool_execution_start", { toolCallId: "t1", toolName: "bash", args: { command: "ls" } });
  await host.emit("turn_start", {});
  host.getFooter().render(90);

  assert.equal(reconnectCalls, 0, "scheduleRender/dispatchRender MUST NEVER call reconnect() on healthy client");

  releaseInFlight?.();
  await new Promise((r) => setTimeout(r, 50));
  assert.equal(renderCalls, 2, "dirty flag must coalesce burst into exactly one trailing render");
  assert.equal(reconnectCalls, 0, "trailing coalesced render MUST NOT call reconnect()");

  // /agent-hud status works cleanly
  await host.runCommand("agent-hud", "status");
  assert.ok(host.notifications.some((m) => m.includes("surface=footer")));

  // /agent-hud off then /agent-hud footer must resume without breaking
  await host.runCommand("agent-hud", "off");
  await host.runCommand("agent-hud", "footer");
  assert.ok(resumeCalls >= 1 || strictClient.isConnected(), "re-enabling after off should resume client");

  await host.emit("session_shutdown", { reason: "quit" });
});

test("High #2: missing binary must NOT re-scan disk/PATH synchronously inside render(width)", async () => {
  let resolveCalls = 0;
  const host = makeTuiHost();
  const ext = createAgentHudExtension({
    resolveBinary: () => {
      resolveCalls++;
      return null;
    },
  });
  ext(host.pi);

  await host.emit("session_start", { reason: "startup" });
  const afterMount = resolveCalls;
  assert.equal(afterMount, 1, "resolveBinary should run once during mountSurface");

  const footer = host.getFooter();
  // Resize repeatedly inside synchronous Component.render(width) + fire events.
  footer.render(120);
  footer.render(80);
  footer.render(40);
  footer.render(12);
  await host.emit("turn_start", {});
  await host.emit("tool_execution_start", { toolCallId: "t1", toolName: "read", args: {} });

  assert.equal(
    resolveCalls,
    afterMount,
    `render(width) or events re-scanned binary synchronously (${resolveCalls} > ${afterMount})`,
  );

  // Explicit /agent-hud reload DOES re-resolve binary and rebuilds client if now available.
  let nowAvailable = false;
  let constructedBins: Array<string | null | undefined> = [];
  const host2 = makeTuiHost();
  const ext2 = createAgentHudExtension({
    resolveBinary: () => (nowAvailable ? "/new/path/agent-hud" : "/old/path/agent-hud"),
    clientFactory: (opts) => {
      constructedBins.push(opts.binaryPath);
      return {
        render: async () => ({ ok: true, width: 80, elapsedMs: 1, lines: ["ok"] }),
        disconnect() {},
        isConnected: () => true,
        getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "0.2.0", pid: 1, binaryMissing: false }),
      };
    },
  });
  ext2(host2.pi);
  await host2.emit("session_start", { reason: "startup" });
  nowAvailable = true;
  await host2.runCommand("agent-hud", "reload");
  assert.deepEqual(constructedBins, ["/old/path/agent-hud", "/new/path/agent-hud"]);
  await host2.emit("session_shutdown", { reason: "quit" });
});

test("High #3 & Medium #4: DaemonClient disconnect race safety, fork-storm cooldown, binary resolver, and Headers/toolCallId edge cases", async () => {
  // 1. Disconnect racing with render on non-existent socket must never leak connection or throw.
  const dir = mkdtempSync(join(tmpdir(), "ahud-rev-"));
  try {
    const fakeBin = join(dir, "fake-agent-hud");
    writeFileSync(fakeBin, "#!/bin/sh\nexit 0\n");
    chmodSync(fakeBin, 0o755);

    const client = new DaemonClient({
      binaryPath: fakeBin,
      socketPath: join(dir, "missing.sock"),
      spawnCooldownMs: 60_000,
    });
    const renderPromise = client.render({
      sessionId: "race-1",
      width: 80,
      cwd: dir,
      payload: {},
    });
    // Disconnect immediately mid-connect!
    client.disconnect();
    const res = await renderPromise;
    assert.equal(res, null);
    assert.equal(client.isConnected(), false);

    // 2. resolveAgentHudBinary offline lookup order: AGENT_HUD_BIN -> stable data dir -> PATH.
    assert.equal(resolveAgentHudBinary({ AGENT_HUD_BIN: fakeBin }, dir), fakeBin);

    const dataDir = join(dir, "xdg-data");
    const stableBinDir = join(dataDir, "agent-hud", "bin");
    mkdirSync(stableBinDir, { recursive: true });
    const stableBin = join(stableBinDir, "agent-hud");
    writeFileSync(stableBin, "#!/bin/sh\nexit 0\n");
    chmodSync(stableBin, 0o755);
    assert.equal(resolveAgentHudBinary({ XDG_DATA_HOME: dataDir, PATH: "" }, dir, "darwin", "arm64"), stableBin);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }

  // 3. Web Headers instance support in filterRateLimitHeaders.
  const webHeaders = new Headers({
    Authorization: "Bearer secret",
    "Anthropic-RateLimit-Unified-5h-Utilization": "0.42",
  });
  const filteredWeb = filterRateLimitHeaders(webHeaders as any);
  assert.deepEqual(filteredWeb, { "anthropic-ratelimit-unified-5h-utilization": "0.42" });

  // 4. Concurrent same-name tool executions match exact toolCallId first & ui_prompt_end restores idle state.
  const st = new PiSessionState();
  st.onToolExecutionStart("call-1", "bash", { command: "cmd1" });
  st.onToolExecutionStart("call-2", "bash", { command: "cmd2" });
  st.onToolExecutionEnd("call-1", "bash", false, 50);
  const p = st.toPayload(100) as any;
  const runningTool = p.tools.find((t: any) => t.running === true);
  assert.equal(runningTool?.target, "cmd2", "ending call-1 must leave call-2 running");

  // Idle prompt -> ui_prompt_start -> ui_prompt_end must restore "ready", not "working".
  st.onAgentSettled();
  st.onUiPromptStart();
  assert.equal((st.toPayload(100) as any).status.state, "confirm");
  st.onUiPromptEnd();
  assert.equal((st.toPayload(100) as any).status.state, "ready");
});

test("T01: resolveAgentHudBinary honors absolute AGENT_HUD_DATA_DIR with trailing space and rejects relative path without HOME fallback", () => {
  const dir = mkdtempSync(join(tmpdir(), "ahud-datadir-"));
  try {
    const trailingDataDir = join(dir, "custom data ");
    const customBinDir = join(trailingDataDir, "bin");
    mkdirSync(customBinDir, { recursive: true });
    const customBin = join(customBinDir, "agent-hud");
    writeFileSync(customBin, "#!/bin/sh\nexit 0\n");
    chmodSync(customBin, 0o755);

    const fallbackHome = join(dir, "fallback-home");
    const fallbackBinDir = join(fallbackHome, ".local", "share", "agent-hud", "bin");
    mkdirSync(fallbackBinDir, { recursive: true });
    const fallbackBin = join(fallbackBinDir, "agent-hud");
    writeFileSync(fallbackBin, "#!/bin/sh\nexit 0\n");
    chmodSync(fallbackBin, 0o755);

    // Absolute AGENT_HUD_DATA_DIR with trailing space takes precedence and is NOT trimmed.
    assert.equal(
      resolveAgentHudBinary(
        { AGENT_HUD_DATA_DIR: trailingDataDir, HOME: fallbackHome, PATH: "" },
        dir,
        "darwin",
        "arm64",
      ),
      customBin,
    );

    // Relative AGENT_HUD_DATA_DIR MUST fail closed (null), NEVER fall back to HOME/XDG_DATA_HOME.
    assert.equal(
      resolveAgentHudBinary(
        { AGENT_HUD_DATA_DIR: "rel/data", HOME: fallbackHome, XDG_DATA_HOME: join(fallbackHome, ".local", "share"), PATH: "" },
        dir,
        "darwin",
        "arm64",
      ),
      null,
    );

    // Windows drive-relative C:rel MUST also fail closed.
    assert.equal(
      resolveAgentHudBinary(
        { AGENT_HUD_DATA_DIR: "C:rel", LOCALAPPDATA: fallbackHome, HOME: fallbackHome, PATH: "" },
        dir,
        "win32",
        "x64",
      ),
      null,
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
