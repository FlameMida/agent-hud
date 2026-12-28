import test from "node:test";
import assert from "node:assert/strict";

import { createAgentHudExtension } from "../extension.ts";

// Minimal ANSI-stripping CJK-aware visibleWidth & truncateToWidth matching Pi's invariant for standalone tests.
const ANSI_RE = /\x1b\[[0-9;]*[a-zA-Z]|\x1b\]8;;[^\x07]*\x07/g;

function charWidth(cp: number): number {
  if (cp < 0x20 || (cp >= 0x7f && cp < 0xa0)) return 0;
  // Common CJK / fullwidth ranges
  if (
    (cp >= 0x1100 && cp <= 0x115f) ||
    (cp >= 0x2e80 && cp <= 0xa4cf) ||
    (cp >= 0xac00 && cp <= 0xd7a3) ||
    (cp >= 0xf900 && cp <= 0xfaff) ||
    (cp >= 0xfe10 && cp <= 0xfe6f) ||
    (cp >= 0xff00 && cp <= 0xff60) ||
    (cp >= 0xffe0 && cp <= 0xffe6) ||
    (cp >= 0x1f300 && cp <= 0x1faff)
  ) {
    return 2;
  }
  return 1;
}

function visibleWidth(line: string): number {
  const plain = line.replace(ANSI_RE, "");
  let w = 0;
  for (const ch of plain) {
    w += charWidth(ch.codePointAt(0) ?? 0);
  }
  return w;
}

function testTruncateToWidth(line: string, maxWidth: number, ellipsis = ""): string {
  if (maxWidth <= 0) return "";
  if (visibleWidth(line) <= maxWidth) return line;
  const plain = line.replace(ANSI_RE, "");
  const ellW = visibleWidth(ellipsis);
  const budget = Math.max(0, maxWidth - ellW);
  let out = "";
  let w = 0;
  for (const ch of plain) {
    const cw = charWidth(ch.codePointAt(0) ?? 0);
    if (w + cw > budget) break;
    out += ch;
    w += cw;
  }
  return ellW <= maxWidth ? out + ellipsis : out;
}

function makeMockPiHost(mode: "tui" | "print" = "tui") {
  const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
  const commands = new Map<string, (args: string, ctx: any) => Promise<void> | void>();
  let footerFactory: any = undefined;
  let footerInstance: any = undefined;
  const widgets = new Map<string, { factory: any; placement?: string; instance?: any }>();
  let requestRenderCalls = 0;
  const branchListeners: Array<() => void> = [];
  const extStatuses = new Map<string, string>();
  const notifications: Array<{ msg: string; level?: string }> = [];

  const tui = {
    requestRender() {
      requestRenderCalls++;
    },
  };
  const footerData = {
    getGitBranch: () => "feat/daemon",
    getExtensionStatuses: () => extStatuses,
    onBranchChange: (cb: () => void) => {
      branchListeners.push(cb);
      return () => {};
    },
  };

  const ctx: any = {
    mode,
    hasUI: mode === "tui",
    cwd: "/workspace/agent-hud",
    model: { provider: "anthropic", id: "claude-sonnet-4", name: "Sonnet 4" },
    thinkingLevel: "high",
    isIdle: () => true,
    getContextUsage: () => ({ tokens: 100000, contextWindow: 1000000, percent: 10 }),
    sessionManager: {
      getSessionId: () => "pi-ui-test-1",
      getSessionName: () => "中文会话标题",
      getBranch: () => [],
      getEntries: () => [],
      getHeader: () => ({ timestamp: new Date().toISOString() }),
    },
    ui: {
      setFooter(factory: any) {
        footerInstance?.dispose?.();
        footerFactory = factory;
        footerInstance = factory ? factory(tui, {}, footerData) : undefined;
      },
      setWidget(key: string, content: any, options?: { placement?: string }) {
        const prev = widgets.get(key);
        prev?.instance?.dispose?.();
        if (content === undefined) {
          widgets.delete(key);
          return;
        }
        const instance = typeof content === "function" ? content(tui, {}) : content;
        widgets.set(key, { factory: content, placement: options?.placement ?? "aboveEditor", instance });
      },
      notify(msg: string, level?: string) {
        notifications.push({ msg, level });
      },
    },
  };

  const pi: any = {
    on(event: string, fn: any) {
      const list = handlers.get(event) ?? [];
      list.push(fn);
      handlers.set(event, list);
      return () => {};
    },
    registerCommand(name: string, opts: any) {
      commands.set(name, opts.handler);
    },
    getMcpServers: () => [{ name: "docs" }, { name: "git" }],
    getThinkingLevel: () => "high",
    getSessionName: () => "中文会话标题",
  };

  return {
    pi,
    ctx,
    handlers,
    commands,
    extStatuses,
    notifications,
    widgets,
    getFooter: () => ({ factory: footerFactory, instance: footerInstance }),
    getRequestRenderCalls: () => requestRenderCalls,
    async emit(event: string, payload: any = {}) {
      for (const fn of handlers.get(event) ?? []) {
        await fn({ type: event, ...payload }, ctx);
      }
    },
    async runCommand(name: string, args: string) {
      const h = commands.get(name);
      assert.ok(h, `command /${name} not registered`);
      await h(args, ctx);
    },
  };
}

test("骤窄缩放下同步渲染永不溢出 width 且透传第三方 setStatus", async () => {
  const renderCalls: Array<{ width: number }> = [];
  let resolveSecondRender: ((val: any) => void) | undefined;

  const mockClient = {
    connected: true,
    async render(req: { width: number }) {
      renderCalls.push({ width: req.width });
      if (renderCalls.length === 1) {
        return {
          ok: true,
          width: req.width,
          elapsedMs: 2,
          lines: [
            "\x1b[1;94mSonnet 4 (high)\x1b[0m │ \x1b[32mctx ████░░░░░░ 10% (100k/1M)\x1b[0m │ 中文项目路径很长很长很长很长 │ ⎇ feat/daemon",
            "\x1b[33m5h 75%\x1b[0m │ \x1b[36m▸ bash(go test ./...) 1.2s\x1b[0m │ 额外超宽中文信息展示测试",
          ],
        };
      }
      return await new Promise((resolve) => {
        resolveSecondRender = resolve;
      });
    },
    disconnect() {
      this.connected = false;
    },
    isConnected() {
      return this.connected;
    },
    getStatus() {
      return { connected: this.connected, socketPath: "/tmp/mock.sock", version: "0.2.0", pid: 42, binaryMissing: false };
    },
  };

  const host = makeMockPiHost("tui");
  host.extStatuses.set("tasks", "\x1b[36m任务进度 3/5 进行中 超长第三方扩展状态文本\x1b[0m\n第二行恶意换行");

  const ext = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    clientFactory: () => mockClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  ext(host.pi);

  await host.emit("session_start", { reason: "startup" });
  const footer = host.getFooter().instance;
  assert.ok(footer, "default mode must mount footer via setFooter");

  // Trigger initial render at 120 cols and let async response populate cache.
  footer.render(120);
  await new Promise((r) => setTimeout(r, 40));
  assert.ok(renderCalls.length >= 1, "initial async render should have fired");

  // Sudden shrink to 40, 10, 1 while next async daemon render is still pending -> sync render MUST NOT block or exceed width!
  for (const w of [40, 10, 1]) {
    const lines: string[] = footer.render(w);
    assert.ok(lines.length >= 2, `expected cached lines + status line at width ${w}`);
    for (const line of lines) {
      assert.equal(line.includes("\n"), false, "rendered line must never contain raw newline");
      assert.ok(
        visibleWidth(line) <= w,
        `line visibleWidth(${visibleWidth(line)}) exceeded terminal width ${w}: ${JSON.stringify(line)}`,
      );
    }
  }

  // Wait for debounced resize dispatch and resolve async response -> tui.requestRender() must fire.
  await new Promise((r) => setTimeout(r, 40));
  const beforeCalls = host.getRequestRenderCalls();
  assert.ok(resolveSecondRender, "debounced resize render must have been dispatched");
  resolveSecondRender({ ok: true, width: 1, elapsedMs: 1, lines: ["S"] });
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(host.getRequestRenderCalls() > beforeCalls, "async response must trigger tui.requestRender()");

  await host.emit("session_shutdown", { reason: "quit" });
});

test("/agent-hud 槽位切换、off 立即断连与非 TUI 模式静默跳过", async () => {
  let disconnectCount = 0;
  let clientCreatedForPrint = false;

  // 1. Non-TUI print mode MUST skip UI registration and MUST NOT spawn or create daemon client.
  const printHost = makeMockPiHost("print");
  const printExt = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    clientFactory: () => {
      clientCreatedForPrint = true;
      return { render: async () => null, disconnect() {}, isConnected: () => false, getStatus: () => ({}) };
    },
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  printExt(printHost.pi);
  assert.equal(printHost.handlers.has("mcp_servers_change"), false, "MUST NEVER subscribe to mcp_servers_change");
  await printHost.emit("session_start", { reason: "startup" });
  assert.equal(printHost.getFooter().factory, undefined);
  assert.equal(printHost.widgets.size, 0);
  assert.equal(clientCreatedForPrint, false);

  // 2. TUI mode: switch below -> above -> off (disconnect!) -> footer.
  const mockClient = {
    connected: true,
    async render(req: { width: number }) {
      return { ok: true, width: req.width, elapsedMs: 1, lines: ["Sonnet 4 │ ctx 10%"] };
    },
    disconnect() {
      disconnectCount++;
      this.connected = false;
    },
    isConnected() {
      return this.connected;
    },
    getStatus() {
      return { connected: this.connected, socketPath: "/tmp/mock.sock", version: "0.2.0", pid: 42, binaryMissing: false };
    },
  };

  const tuiHost = makeMockPiHost("tui");
  const tuiExt = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    clientFactory: () => mockClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  tuiExt(tuiHost.pi);
  assert.equal(tuiHost.handlers.has("mcp_servers_change"), false, "MUST NEVER subscribe to mcp_servers_change");

  await tuiHost.emit("session_start", { reason: "startup" });
  assert.ok(tuiHost.getFooter().factory, "starts in footer mode");

  await tuiHost.runCommand("agent-hud", "below");
  assert.equal(tuiHost.getFooter().factory, undefined, "below widget mode restores built-in footer");
  assert.equal(tuiHost.widgets.get("agent-hud")?.placement, "belowEditor");

  await tuiHost.runCommand("agent-hud", "above");
  assert.equal(tuiHost.widgets.get("agent-hud")?.placement, "aboveEditor");

  await tuiHost.runCommand("agent-hud", "off");
  assert.equal(tuiHost.getFooter().factory, undefined, "off restores built-in footer");
  assert.equal(tuiHost.widgets.size, 0, "off removes widget");
  assert.ok(disconnectCount >= 1, "off MUST immediately disconnect daemon IPC socket");

  await tuiHost.runCommand("agent-hud", "footer");
  assert.ok(tuiHost.getFooter().factory, "footer command re-mounts custom footer");
  await tuiHost.emit("session_shutdown", { reason: "quit" });
});

test("二进制缺失或 Daemon 异常断开时优雅离线降级与受控重连", async () => {
  // Case A: binary missing -> renders offline setup hint within width, never throws.
  const hostA = makeMockPiHost("tui");
  const extA = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    resolveBinary: () => null,
  });
  extA(hostA.pi);
  await hostA.emit("session_start", { reason: "startup" });
  const footerA = hostA.getFooter().instance;
  assert.ok(footerA);

  const linesWide: string[] = footerA.render(100);
  assert.equal(linesWide.length, 1);
  assert.match(linesWide[0], /agent-hud.*(\/agent-hud|ensure-binary)/i);
  assert.ok(visibleWidth(linesWide[0]) <= 100);

  const linesTiny: string[] = footerA.render(12);
  assert.equal(linesTiny.length, 1);
  assert.ok(visibleWidth(linesTiny[0]) <= 12);

  // Case B: transient daemon failure recovers cleanly on next call without throwing.
  let attempts = 0;
  const flakyClient = {
    async render(req: { width: number }) {
      attempts++;
      if (attempts === 1) return null; // simulates killed daemon disconnect
      return { ok: true, width: req.width, elapsedMs: 2, lines: ["RECOVERED_HUD"] };
    },
    disconnect() {},
    isConnected: () => attempts > 1,
    getStatus: () => ({ connected: attempts > 1, socketPath: "/tmp/s", version: "0.2.0", pid: 9, binaryMissing: false }),
  };

  const hostB = makeMockPiHost("tui");
  const extB = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    clientFactory: () => flakyClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  extB(hostB.pi);
  await hostB.emit("session_start", { reason: "startup" });
  const footerB = hostB.getFooter().instance;
  footerB.render(80);
  await new Promise((r) => setTimeout(r, 40));

  await hostB.emit("turn_end", {});
  await new Promise((r) => setTimeout(r, 40));
  const recovered: string[] = footerB.render(80);
  assert.ok(recovered.some((l) => l.includes("RECOVERED_HUD")), `expected recovered HUD lines, got ${JSON.stringify(recovered)}`);
  await hostB.emit("session_shutdown", { reason: "quit" });
});

test("首次渲染期间原子等待不闪烁单行占位，响应到达后一次性绘制全部行；失败时优雅回退", async () => {
  let prewarmCalls = 0;
  let resolveFirst: ((val: any) => void) | undefined;
  let renderStartedAt = 0;

  const atomicClient = {
    connected: false,
    prewarm() {
      prewarmCalls++;
    },
    async render(req: { width: number }) {
      renderStartedAt = Date.now();
      return await new Promise((resolve) => {
        resolveFirst = resolve;
      });
    },
    disconnect() {
      this.connected = false;
    },
    isConnected() {
      return this.connected;
    },
    getStatus() {
      return { connected: this.connected, socketPath: "/tmp/atomic.sock", version: "1.0.0", pid: 7, binaryMissing: false };
    },
  };

  const host = makeMockPiHost("tui");
  const ext = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    clientFactory: () => atomicClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  ext(host.pi);

  const startedAt = Date.now();
  await host.emit("session_start", { reason: "startup" });
  // Must prewarm daemon and dispatch first render immediately (no 16ms debounce wait).
  assert.equal(prewarmCalls, 1, "mountSurface must prewarm daemon immediately");
  assert.ok(resolveFirst, "first render must dispatch immediately without 16ms debounce delay");
  assert.ok(renderStartedAt - startedAt < 15, `first render took ${renderStartedAt - startedAt}ms to start`);

  const footer = host.getFooter().instance;
  // While first daemon render is in-flight, sync render MUST NOT flash a 1-line modelLabel placeholder!
  const beforeLines: string[] = footer.render(120);
  assert.deepEqual(beforeLines, [], "must not flash 1-line placeholder before first multi-row render completes");

  // Resolve with 3 rows -> all 3 rows appear simultaneously on next render!
  resolveFirst({
    ok: true,
    width: 120,
    elapsedMs: 3,
    lines: ["ROW-1 model │ ctx", "ROW-2 5h 28% │ 7d 21%", "ROW-3 mcp:2 │ rules:2 hooks:1"],
  });
  await new Promise((r) => setTimeout(r, 10));
  const afterLines: string[] = footer.render(120);
  assert.equal(afterLines.length, 3, "all 3 rows must paint atomically together");
  assert.match(afterLines[0], /ROW-1/);
  assert.match(afterLines[1], /ROW-2/);
  assert.match(afterLines[2], /ROW-3/);

  await host.emit("session_shutdown", { reason: "quit" });

  // When first render fails (returns null), gracefully fall back to 1-line modelLabel instead of staying blank.
  const failingClient = {
    async render() {
      return null;
    },
    disconnect() {},
    isConnected: () => false,
    getStatus: () => ({ connected: false, socketPath: "/tmp/fail.sock", version: "", pid: 0, binaryMissing: false }),
  };
  const hostFail = makeMockPiHost("tui");
  const extFail = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    clientFactory: () => failingClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  extFail(hostFail.pi);
  await hostFail.emit("session_start", { reason: "startup" });
  await new Promise((r) => setTimeout(r, 15));
  const fallbackLines: string[] = hostFail.getFooter().instance.render(120);
  assert.equal(fallbackLines.length, 1);
  assert.match(fallbackLines[0], /Sonnet 4/);
  await hostFail.emit("session_shutdown", { reason: "quit" });
});

test("offline fallback HUD sanitizes sensitive model displayName and id on initial and reconnect failure", async () => {
  const vectors: Array<{ label: string; model: { id: string; name?: string }; forbidden: string[] }> = [
    {
      label: "api-key-displayName",
      model: { id: "claude-sonnet-4", name: "sk-ant-dummy123456" },
      forbidden: ["sk-ant-dummy123456"],
    },
    {
      label: "api-key-id-fallback",
      model: { id: "sk-ant-dummy123456", name: "" },
      forbidden: ["sk-ant-dummy123456"],
    },
    {
      label: "bearer-header",
      model: { id: "Bearer abcd/PRIVATESEG/SECRETTAIL", name: "Bearer abcd/PRIVATESEG/SECRETTAIL" },
      forbidden: ["abcd", "PRIVATESEG", "SECRETTAIL"],
    },
    {
      label: "embedded-underscore-bearer",
      model: { id: "vendor__Bearer abcd/PRIVATESEG/SECRETTAIL", name: "vendor__Bearer abcd/PRIVATESEG/SECRETTAIL" },
      forbidden: ["abcd", "PRIVATESEG", "SECRETTAIL"],
    },
    {
      label: "https-userinfo-url",
      model: { id: "https://alice:examplePW@10.0.0.8:8443/claude-sonnet-4-5", name: "https://alice:examplePW@10.0.0.8:8443/claude-sonnet-4-5" },
      forbidden: ["alice", "examplePW", "10.0.0.8"],
    },
    {
      label: "protocol-relative-userinfo-url",
      model: { id: "//alice:examplePW@10.0.0.8:8443/claude-sonnet-4-5", name: "//alice:examplePW@10.0.0.8:8443/claude-sonnet-4-5" },
      forbidden: ["alice", "examplePW", "10.0.0.8"],
    },
  ];

  for (const vec of vectors) {
    // 1. Initial render failure
    const failingClient = {
      async render() {
        return null;
      },
      disconnect() {},
      isConnected: () => false,
      getStatus: () => ({ connected: false, socketPath: "/tmp/fail.sock", version: "", pid: 0, binaryMissing: false }),
    };
    const host = makeMockPiHost("tui");
    host.ctx.model = { provider: "anthropic", id: vec.model.id, name: vec.model.name };
    const ext = createAgentHudExtension({
      truncateToWidth: testTruncateToWidth,
      clientFactory: () => failingClient,
      resolveBinary: () => "/usr/local/bin/agent-hud",
    });
    ext(host.pi);
    await host.emit("session_start", { reason: "startup" });
    await new Promise((r) => setTimeout(r, 15));
    const lines: string[] = host.getFooter().instance.render(120);
    assert.equal(lines.length, 1, `${vec.label}: expected 1 offline fallback line`);
    for (const bad of vec.forbidden) {
      assert.ok(!lines[0]!.includes(bad), `${vec.label} initial failure leaked ${bad}: ${lines[0]}`);
    }
    await host.emit("session_shutdown", { reason: "quit" });
  }

  // 2. Reconnect failure after reload (empty cache) + normal model preservation + valid empty frame preservation
  let returnEmptyFrame = false;
  const switchClient = {
    async render() {
      if (returnEmptyFrame) {
        return { ok: true, width: 120, elapsedMs: 1, lines: [] };
      }
      return null;
    },
    disconnect() {},
    isConnected: () => false,
    getStatus: () => ({ connected: false, socketPath: "/tmp/fail.sock", version: "", pid: 0, binaryMissing: false }),
  };
  const hostReconn = makeMockPiHost("tui");
  hostReconn.ctx.model = { provider: "anthropic", id: "sk-ant-dummy123456", name: "sk-ant-dummy123456" };
  const extReconn = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    clientFactory: () => switchClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  extReconn(hostReconn.pi);
  await hostReconn.emit("session_start", { reason: "startup" });
  await new Promise((r) => setTimeout(r, 15));
  await hostReconn.runCommand("agent-hud", "reload");
  await new Promise((r) => setTimeout(r, 15));
  const reconnLines: string[] = hostReconn.getFooter().instance.render(120);
  assert.equal(reconnLines.length, 1);
  assert.ok(!reconnLines[0]!.includes("sk-ant-dummy123456"), `reconnect failure leaked secret: ${reconnLines[0]}`);

  // Valid empty frame MUST remain empty (not replaced with model label)
  returnEmptyFrame = true;
  await hostReconn.emit("model_select", { model: { provider: "anthropic", id: "claude-sonnet-4", name: "Sonnet 4" } });
  await new Promise((r) => setTimeout(r, 30));
  assert.deepEqual(hostReconn.getFooter().instance.render(120), [], "valid empty frame must stay empty");
  await hostReconn.emit("session_shutdown", { reason: "quit" });
});

test("Phase 3: height sync capping, SGR visibleWidth guard, blank SGR setStatus, and empty frame clear", async () => {
  // 1. Height 24 -> 8 (IPC delayed/failed): sync render immediately strips paddingTop and caps <= 2 lines.
  {
    let reqCount = 0;
    const host = makeMockPiHost("tui");
    let termRows = 24;
    const tui = {
      terminal: {
        get rows() {
          return termRows;
        },
      },
      requestRender() {},
    };
    host.ctx.ui.setFooter = (factory: any) => {
      (host as any)._f = factory
        ? factory(tui, {}, {
            getGitBranch: () => "main",
            getExtensionStatuses: () => host.extStatuses,
            onBranchChange: () => () => {},
          })
        : undefined;
    };

    const client = {
      async render(req: any) {
        reqCount++;
        if (reqCount === 1) {
          return {
            ok: true,
            width: req.width,
            elapsedMs: 1,
            lines: ["", "Row0", "Row1", "Row2"],
            hudNormalHeight: 4,
            hudHasNotice: false,
          };
        }
        return await new Promise(() => {});
      },
      disconnect() {},
      isConnected: () => true,
      getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false }),
    };

    const ext = createAgentHudExtension({
      truncateToWidth: testTruncateToWidth,
      visibleWidth,
      clientFactory: () => client,
      resolveBinary: () => "/bin/agent-hud",
    });
    ext(host.pi);
    await host.emit("session_start", { reason: "startup" });
    await new Promise((r) => setTimeout(r, 30));
    const footer = (host as any)._f;
    assert.equal(footer.render(120).length, 4);

    // Sudden height drop 24 -> 8 while IPC is stalled: sync render MUST immediately cap <= 2 lines and strip leading blank!
    termRows = 8;
    const shrunk: string[] = footer.render(120);
    assert.ok(shrunk.length <= 2, `height 24->8 sync lines must be <= 2, got ${shrunk.length}: ${JSON.stringify(shrunk)}`);
    assert.notEqual(shrunk[0], "", "leading paddingTop blank line must be stripped first");
    await host.emit("session_shutdown", { reason: "quit" });
  }

  // 2. Height 8 -> 24 with extRows=1: Scenario A (hudNormalHeight=2 -> syncHudCap=1) vs Scenario B (hudNormalHeight=3 -> syncHudCap=2)
  //    vs legacy daemon omitting hudNormalHeight (falls back to hard cap).
  for (const scenario of [
    { name: "hudNormalHeight=2 -> cap=1", hudNormalHeight: 2, wantHudLines: ["R0"] },
    { name: "hudNormalHeight=3 -> cap=2", hudNormalHeight: 3, wantHudLines: ["R0", "R1"] },
    { name: "legacy missing hudNormalHeight -> hard cap", hudNormalHeight: undefined, wantHudLines: ["R0", "R1"] },
  ]) {
    let termRows = 8;
    let firstDone = false;
    const host = makeMockPiHost("tui");
    const tui = {
      terminal: {
        get rows() {
          return termRows;
        },
      },
      requestRender() {},
    };
    host.ctx.ui.setFooter = (factory: any) => {
      (host as any)._f = factory
        ? factory(tui, {}, {
            getGitBranch: () => "main",
            getExtensionStatuses: () => host.extStatuses,
            onBranchChange: () => () => {},
          })
        : undefined;
    };
    const client = {
      async render(req: any) {
        if (!firstDone) {
          firstDone = true;
          const res: any = { ok: true, width: req.width, elapsedMs: 1, lines: ["R0", "R1"] };
          if (scenario.hudNormalHeight !== undefined) {
            res.hudNormalHeight = scenario.hudNormalHeight;
            res.hudHasNotice = false;
          }
          return res;
        }
        return await new Promise(() => {});
      },
      disconnect() {},
      isConnected: () => true,
      getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false }),
    };
    const ext = createAgentHudExtension({
      truncateToWidth: testTruncateToWidth,
      visibleWidth,
      clientFactory: () => client,
      resolveBinary: () => "/bin/agent-hud",
    });
    ext(host.pi);
    await host.emit("session_start", { reason: "startup" });
    await new Promise((r) => setTimeout(r, 30));
    const footer = (host as any)._f;

    termRows = 24;
    host.extStatuses.set("ext", "EXT_VISIBLE");
    const out: string[] = footer.render(120);
    assert.deepEqual(out, [...scenario.wantHudLines, "EXT_VISIBLE"], scenario.name);
    await host.emit("session_shutdown", { reason: "quit" });
  }

  // 3. Width shrink 10 -> 9 with segmented SGR cross-grapheme text (● READY + ⚠ + \x1b[0m\uFE0FZ)
  //    on BOTH HUD line and third-party setStatus: host visibleWidth guard strips escapes & re-truncates strictly <= 9.
  {
    const graphemeHostVisibleWidth = (line: string): number => {
      const plain = line.replace(/\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, "");
      const seg = new Intl.Segmenter(undefined, { granularity: "grapheme" });
      let w = 0;
      for (const { segment } of seg.segment(plain)) {
        if (segment.includes("\uFE0F")) {
          w += 2;
        } else {
          w += charWidth(segment.codePointAt(0) ?? 0);
        }
      }
      return w;
    };
    const buggyHostTruncate = (line: string, maxWidth: number): string => {
      if (maxWidth === 9 && line.includes("\uFE0F")) {
        return line; // simulates segmented SGR cross-grapheme overrun (10 > 9)
      }
      return testTruncateToWidth(line, maxWidth, "");
    };

    const sgrSplitLine = "● READY\x1b[33m⚠\x1b[0m\uFE0FZ";
    const host = makeMockPiHost("tui");
    host.extStatuses.set("sgr", sgrSplitLine);

    const client = {
      async render(req: any) {
        return { ok: true, width: req.width, elapsedMs: 1, lines: [sgrSplitLine] };
      },
      disconnect() {},
      isConnected: () => true,
      getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false }),
    };
    const ext = createAgentHudExtension({
      truncateToWidth: buggyHostTruncate,
      visibleWidth: graphemeHostVisibleWidth,
      clientFactory: () => client,
      resolveBinary: () => "/bin/agent-hud",
    });
    ext(host.pi);
    await host.emit("session_start", { reason: "startup" });
    await new Promise((r) => setTimeout(r, 30));
    const footer = host.getFooter().instance;
    const lines9: string[] = footer.render(9);
    assert.equal(lines9.length, 2, "expected HUD line + setStatus line");
    for (const l of lines9) {
      const w = graphemeHostVisibleWidth(l);
      assert.ok(w <= 9, `visibleWidth guard failed: width=${w} > 9 for ${JSON.stringify(l)}`);
    }
    await host.emit("session_shutdown", { reason: "quit" });
  }

  // 4 & 5. SGR color-only blank setStatus is ignored (neither rendered nor sets has_extension_status),
  //        and {ok:true, lines:[]} clears HUD while preserving independent visible setStatus.
  {
    const seenPayloads: any[] = [];
    let returnEmpty = false;
    const host = makeMockPiHost("tui");
    host.extStatuses.set("blank", "\x1b[32m   \x1b[0m");

    const client = {
      async render(req: any) {
        seenPayloads.push(req.payload);
        return {
          ok: true,
          width: req.width,
          elapsedMs: 1,
          lines: returnEmpty ? [] : ["HUD_ROW_0"],
        };
      },
      disconnect() {},
      isConnected: () => true,
      getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false }),
    };

    const ext = createAgentHudExtension({
      truncateToWidth: testTruncateToWidth,
      visibleWidth,
      clientFactory: () => client,
      resolveBinary: () => "/bin/agent-hud",
    });
    ext(host.pi);
    await host.emit("session_start", { reason: "startup" });
    await new Promise((r) => setTimeout(r, 30));
    const footer = host.getFooter().instance;
    const linesWithBlankExt: string[] = footer.render(100);
    assert.deepEqual(linesWithBlankExt, ["HUD_ROW_0"], "SGR color-only blank setStatus must NOT be rendered");
    assert.equal(seenPayloads[0]?.has_extension_status, false, "SGR blank setStatus must NOT set has_extension_status=true");

    returnEmpty = true;
    host.extStatuses.set("real", "\x1b[36mLIVE_STATUS\x1b[0m");
    footer.render(100);
    await new Promise((r) => setTimeout(r, 40));
    const linesEmptyHudWithExt: string[] = footer.render(100);
    assert.equal(linesEmptyHudWithExt.length, 1, "{ok:true, lines:[]} clears HUD while preserving visible setStatus");
    assert.match(linesEmptyHudWithExt[0]!, /LIVE_STATUS/);
    assert.equal(seenPayloads.at(-1)?.has_extension_status, true, "visible setStatus must report has_extension_status=true");
    await host.emit("session_shutdown", { reason: "quit" });
  }

  // 5. Initial render superseded mid-flight by layoutGeneration bump must NOT flash modelLabel fallback before retry lands.
  {
    let reqCount = 0;
    let resolveFirst!: (val: any) => void;
    let resolveSecond!: (val: any) => void;
    const host = makeMockPiHost("tui");
    const client = {
      async render() {
        reqCount++;
        if (reqCount === 1) {
          return await new Promise((r) => {
            resolveFirst = r;
          });
        }
        return await new Promise((r) => {
          resolveSecond = r;
        });
      },
      disconnect() {},
      isConnected: () => true,
      getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false }),
    };

    const ext = createAgentHudExtension({
      truncateToWidth: testTruncateToWidth,
      visibleWidth,
      clientFactory: () => client,
      resolveBinary: () => "/bin/agent-hud",
    });
    ext(host.pi);
    await host.emit("session_start", { reason: "startup" });
    await new Promise((r) => setTimeout(r, 15));
    const footer = host.getFooter().instance;
    // Trigger width change while first IPC render is in flight (bumps layoutGeneration).
    assert.deepEqual(footer.render(100), [], "initial pending render returns [] before first settle");
    assert.deepEqual(footer.render(90), [], "layoutGeneration bump while first render in flight keeps []");

    // Resolve stale first response -> must be discarded AND keep initialRenderPending=true (no modelLabel flash).
    resolveFirst({ ok: true, width: 100, elapsedMs: 1, lines: ["STALE_100"] });
    await new Promise((r) => setTimeout(r, 5));
    assert.deepEqual(
      footer.render(90),
      [],
      "superseded initial render must NOT flash modelLabel fallback before rescheduled render lands",
    );

    // Wait for rescheduled render to start and resolve it.
    await new Promise((r) => setTimeout(r, 40));
    resolveSecond({ ok: true, width: 90, elapsedMs: 1, lines: ["FRESH_90"] });
    await new Promise((r) => setTimeout(r, 10));
    assert.deepEqual(footer.render(90), ["FRESH_90"]);
    await host.emit("session_shutdown", { reason: "quit" });
  }
});

test("zero-paddingTop single-row HUD with Notice preserves Notice in sync cap", async () => {
  let firstDone = false;
  let termRows = 24;
  const host = makeMockPiHost("tui");
  const tui = {
    terminal: {
      get rows() {
        return termRows;
      },
    },
    requestRender() {},
  };
  host.ctx.ui.setFooter = (factory: any) => {
    (host as any)._f = factory
      ? factory(tui, {}, {
          getGitBranch: () => "main",
          getExtensionStatuses: () => host.extStatuses,
          onBranchChange: () => () => {},
        })
      : undefined;
  };
  const client = {
    async render(req: any) {
      if (!firstDone) {
        firstDone = true;
        return {
          ok: true,
          width: req.width,
          elapsedMs: 1,
          lines: ["R0", "⚠ Config error"],
          hudNormalHeight: 1,
          hudHasNotice: true,
        };
      }
      return await new Promise(() => {});
    },
    disconnect() {},
    isConnected: () => true,
    getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false }),
  };

  const ext = createAgentHudExtension({
    truncateToWidth: testTruncateToWidth,
    visibleWidth,
    clientFactory: () => client,
    resolveBinary: () => "/bin/agent-hud",
  });
  ext(host.pi);
  await host.emit("session_start", { reason: "startup" });
  await new Promise((r) => setTimeout(r, 30));
  const footer = (host as any)._f;

  assert.deepEqual(footer.render(120), ["R0", "⚠ Config error"], "termRows=24 without ext must preserve Notice");

  host.extStatuses.set("ext", "EXT_VISIBLE");
  assert.deepEqual(
    footer.render(120),
    ["R0", "⚠ Config error", "EXT_VISIBLE"],
    "termRows=24 with visible ext must preserve Notice alongside ext",
  );

  termRows = 8;
  assert.deepEqual(
    footer.render(120),
    ["R0", "EXT_VISIBLE"],
    "short terminal termRows=8 with visible ext must still obey hardMax=2",
  );

  await host.emit("session_shutdown", { reason: "quit" });
});
