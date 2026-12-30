import test from "node:test";
import assert from "node:assert/strict";

import { PiSessionState } from "../state.ts";
import { createAgentHudExtension } from "../extension.ts";

function makeLinearBranch(count: number, prefix = "n"): Array<{ id: string; type: string; message?: any }> {
  const out: Array<{ id: string; type: string; message?: any }> = [];
  for (let i = 1; i <= count; i++) {
    out.push({
      id: `${prefix}-${i}`,
      type: "message",
      message: {
        role: "assistant",
        model: "claude-sonnet-4-5",
        usage: { input: 100, output: 10, cacheRead: 0, cacheWrite: 0, totalTokens: 110 },
      },
    });
  }
  return out;
}

test("Pi measures real TTFT/speed with hasTurnStart, distinguishes partial.usage.output vs estimated", () => {
  let fakeNow = 10_000;
  const st = new PiSessionState(() => fakeNow);
  st.onModelSelect({ provider: "anthropic", id: "claude-sonnet-4-5", name: "Sonnet 4.5" });

  // turn_start(10000) -> message_start -> empty thinking_start(10300) -> non-empty thinking_delta(10800)
  st.onTurnStart();
  fakeNow = 10_100;
  st.onMessageStart("assistant");

  fakeNow = 10_300;
  st.onMessageUpdate("assistant", { type: "thinking_start", delta: "" });
  assert.equal((st.toPayload(120) as any).speed?.ttftMs ?? 0, 0, "empty thinking_start must not record TTFT");

  fakeNow = 10_800;
  st.onMessageUpdate("assistant", { type: "thinking_delta", delta: "let me think..." });

  // text_delta at 11800 WITHOUT partial.usage.output -> live streaming MUST be marked estimated!
  fakeNow = 11_800;
  st.onMessageUpdate("assistant", { type: "text_delta", delta: "here is a partial response string of decent length" });
  const liveEstPayload = st.toPayload(120) as any;
  assert.equal(liveEstPayload.speed?.ttftMs, 800, "TTFT must be 10800 - 10000 = 800ms");
  assert.equal(liveEstPayload.speed?.ttftProvenance, "measured");
  assert.equal(liveEstPayload.speed?.currentProvenance, "estimated", "streaming without partial.usage.output must be estimated");

  // message_end at 16800 with output=600 -> effectiveGenMs = 16800 - 10800 = 6000ms -> 100 tok/s (measured)!
  fakeNow = 16_800;
  st.onMessageEnd(
    {
      role: "assistant",
      model: "claude-sonnet-4-5",
      usage: { input: 1000, output: 600, cacheRead: 0, cacheWrite: 0 },
    },
    null,
  );
  const donePayload = st.toPayload(120) as any;
  assert.equal(donePayload.speed?.ttftMs, 800);
  assert.equal(donePayload.speed?.ttftProvenance, "measured");
  assert.equal(donePayload.speed?.currentProvenance, "measured");
  assert.ok(Math.abs((donePayload.speed?.currentTokSec ?? 0) - 100) < 1e-6, `got ${donePayload.speed?.currentTokSec}`);
  assert.equal(donePayload.speed?.sampleCount, 1);

  // Turn 2: streaming WITH partial.usage.output advance after >= 500ms -> live measured!
  fakeNow = 20_000;
  st.onTurnStart();
  st.onMessageStart("assistant");
  fakeNow = 20_500;
  st.onMessageUpdate("assistant", { type: "text_delta", delta: "hi", partial: { usage: { output: 50 } } });
  fakeNow = 21_500;
  st.onMessageUpdate("assistant", { type: "text_delta", delta: " more", partial: { usage: { output: 150 } } });
  const liveMeasPayload = st.toPayload(120) as any;
  assert.equal(liveMeasPayload.speed?.currentProvenance, "measured", "streaming with true partial.usage.output advance must be measured");
  assert.ok(liveMeasPayload.speed?.currentTokSec > 0);
});

test("Pi refreshUsageFromBranch classifies >200k per message into long_context and caps at 32 models / <64 KiB", () => {
  const st = new PiSessionState(() => 1_700_000_000_000);
  const branch: any[] = [
    {
      id: "m1",
      type: "message",
      message: {
        role: "assistant",
        model: "claude-sonnet-4-5",
        usage: { input: 10_000, output: 500, cacheRead: 5_000, cacheWrite: 1_000 },
      },
    },
    {
      id: "m2",
      type: "message",
      message: {
        role: "assistant",
        model: "claude-sonnet-4-5",
        usage: { input: 150_000, output: 800, cacheRead: 60_000, cacheWrite: 5_000 }, // prompt = 215000 > 200000 -> long_context!
      },
    },
  ];
  // Add 38 additional distinct models to verify 32-model cap.
  for (let i = 0; i < 38; i++) {
    branch.push({
      id: `extra-${i}`,
      type: "message",
      message: {
        role: "assistant",
        model: `extra-model-${String(i).padStart(2, "0")}`,
        usage: { input: 100, output: 10 },
      },
    });
  }

  st.refreshUsageFromBranch({
    sessionManager: {
      getBranch: () => branch,
    },
  });

  const payload = st.toPayload(120) as any;
  const mu = payload.model_usage;
  assert.ok(mu && typeof mu === "object", "model_usage must be emitted");
  assert.ok(Object.keys(mu).length <= 32, `model_usage keys=${Object.keys(mu).length}, must be <= 32`);
  assert.ok(Buffer.byteLength(JSON.stringify(payload), "utf8") < 64 * 1024, "payload must stay < 64 KiB");

  const sonnet = mu["claude-sonnet-4-5"];
  assert.ok(sonnet, "claude-sonnet-4-5 must be present");
  assert.deepEqual(sonnet.normal, {
    uncachedInput: 10_000,
    output: 500,
    cacheRead: 5_000,
    cacheWrite5m: 1_000,
  });
  assert.deepEqual(sonnet.longContext, {
    uncachedInput: 150_000,
    output: 800,
    cacheRead: 60_000,
    cacheWrite5m: 5_000,
  });
});

test("Pi branch_proof proves same-branch advances (64/65/80/1000 nodes), ancestor rollback, and true fork", () => {
  const st = new PiSessionState(() => 1_700_000_000_000);

  // Initial base at depth 2: R -> A
  const branch2 = makeLinearBranch(2, "n");
  const allBranches = new Map<string, any[]>();
  allBranches.set("n-2", branch2);
  let activeBranch = branch2;

  const ctx = {
    sessionManager: {
      getBranch: (targetLeaf?: string) => (targetLeaf ? (allBranches.get(targetLeaf) ?? []) : activeBranch),
    },
  };

  st.refreshUsageFromBranch(ctx);
  const pBase = st.toPayload(120) as any;
  assert.equal(pBase.branch_proof?.leafEntryId, "n-2");
  assert.equal(pBase.branch_proof?.branchDepth, 2);
  const baseHash = pBase.branch_proof?.branchPathHash;
  assert.ok(typeof baseHash === "string" && baseHash.length > 0);

  // Simulate daemon committing rev=1 at leaf="n-2"
  st.syncDaemonSessionRevision(1, 1, "n-2");

  // Advance across 64, 65, 80, and 1000 nodes along the SAME branch!
  for (const depth of [64, 65, 80, 1000]) {
    activeBranch = makeLinearBranch(depth, "n");
    st.refreshUsageFromBranch(ctx);
    const p = st.toPayload(120) as any;
    const bp = p.branch_proof;
    assert.equal(bp.baseStateRevision, 1);
    assert.equal(bp.baseLeafEntryId, "n-2");
    assert.equal(bp.leafEntryId, `n-${depth}`);
    assert.equal(bp.branchDepth, depth);
    assert.equal(bp.baseLeafFoundAtDepth, 2, `depth=${depth}: baseLeafFoundAtDepth must be 2`);
    assert.equal(bp.baseLeafPrefixHash, baseHash, `depth=${depth}: baseLeafPrefixHash must equal baseHash`);
    assert.equal(bp.branchScanComplete, true, `depth=${depth}: branchScanComplete must be true`);
    assert.ok(Array.isArray(bp.recentAncestorIds) && bp.recentAncestorIds.length <= 64);
  }

  // Advance base to depth 3: R -> A -> B (n-1, n-2, n-3)
  const branch3 = makeLinearBranch(3, "n");
  allBranches.set("n-3", branch3);
  activeBranch = branch3;
  st.refreshUsageFromBranch(ctx);
  st.syncDaemonSessionRevision(2, 1, "n-3");

  // Case: Rollback to old ancestor R -> A (n-1, n-2) -> reverse getBranch("n-3") finds "n-2" -> targetIsBaseAncestor = true!
  activeBranch = branch2;
  st.refreshUsageFromBranch(ctx);
  const pRollback = st.toPayload(120) as any;
  assert.equal(pRollback.branch_proof?.baseLeafFoundAtDepth, -1);
  assert.equal(pRollback.branch_proof?.branchScanComplete, true);
  assert.equal(pRollback.branch_proof?.targetIsBaseAncestor, true, "rollback to old ancestor must set targetIsBaseAncestor=true");
  assert.equal(pRollback.branch_proof?.reverseScanComplete, true);

  // Case: True fork R -> C (n-1, fork-c) -> reverse getBranch("n-3") does NOT contain "fork-c" -> targetIsBaseAncestor = false!
  const branchFork = [
    branch3[0]!,
    {
      id: "fork-c",
      type: "message",
      message: { role: "assistant", model: "claude-sonnet-4-5", usage: { input: 50, output: 5 } },
    },
  ];
  activeBranch = branchFork;
  st.refreshUsageFromBranch(ctx);
  const pFork = st.toPayload(120) as any;
  assert.equal(pFork.branch_proof?.baseLeafFoundAtDepth, -1);
  assert.equal(pFork.branch_proof?.branchScanComplete, true);
  assert.equal(pFork.branch_proof?.targetIsBaseAncestor, false, "true fork must set targetIsBaseAncestor=false");
  assert.equal(pFork.branch_proof?.reverseScanComplete, true);
});

test("Pi extension forwards session_tree/turn_start and syncs daemon session revision from render result", async () => {
  const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
  const sentPayloads: any[] = [];
  let revCounter = 0;

  const mockClient = {
    async render(req: any) {
      sentPayloads.push(req.payload);
      revCounter++;
      return {
        ok: true,
        width: req.width,
        elapsedMs: 1,
        lines: ["OK"],
        nextActivityExpiryUnixMs: 0,
        sessionStateRevision: revCounter,
        sessionSourceGen: 1,
        sessionLeafEntryId: req.payload?.branch_proof?.leafEntryId ?? "",
      };
    },
    disconnect() {},
    resume() {},
    isConnected() {
      return true;
    },
    getStatus() {
      return { connected: true, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false };
    },
  };

  let activeBranch = makeLinearBranch(2, "t");
  const ctx: any = {
    mode: "tui",
    cwd: "/repo",
    model: { provider: "anthropic", id: "claude-sonnet-4-5", name: "Sonnet 4.5" },
    getContextUsage: () => ({ tokens: 100, contextWindow: 200000, percent: 0.1 }),
    sessionManager: {
      getSessionId: () => "sess-ext-1",
      getSessionName: () => "Ext",
      getBranch: () => activeBranch,
      getHeader: () => ({ timestamp: new Date().toISOString() }),
    },
    ui: {
      setFooter() {},
      setWidget() {},
      notify() {},
    },
  };
  const pi: any = {
    on(ev: string, fn: any) {
      const list = handlers.get(ev) ?? [];
      list.push(fn);
      handlers.set(ev, list);
    },
    registerCommand() {},
    getMcpServers: () => [],
    getThinkingLevel: () => "high",
  };
  const emit = async (ev: string, payload: any = {}) => {
    for (const fn of handlers.get(ev) ?? []) {
      await fn({ type: ev, ...payload }, ctx);
    }
  };

  const ext = createAgentHudExtension({
    clientFactory: () => mockClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  });
  ext(pi);

  await emit("session_start", { reason: "startup" });
  await new Promise((r) => setTimeout(r, 30));
  assert.ok(sentPayloads.length >= 1);

  activeBranch = makeLinearBranch(3, "t");
  await emit("session_tree", {});
  await new Promise((r) => setTimeout(r, 40));
  assert.ok(sentPayloads.length >= 2);
  const second = sentPayloads[sentPayloads.length - 1];
  assert.equal(second.branch_proof?.baseStateRevision, 1, "second render must carry synced baseStateRevision=1");
  assert.equal(second.branch_proof?.baseLeafEntryId, "t-2");
  assert.equal(second.branch_proof?.leafEntryId, "t-3");

  await emit("session_shutdown", {});
});

test("H9: DaemonClient isolates session revision per sessionId, rebases branchProof on sync, and session_tree drops stale in-flight render", async () => {
  const { DaemonClient } = await import("../client.ts");
  const client = new DaemonClient({ binaryPath: "/nonexistent/agent-hud" });
  (client as any).recordSessionRevision("sess-A", 10, 2, "leaf-A");
  assert.equal(client.getLastSessionRevision("sess-A")?.sessionStateRevision, 10);
  assert.equal(client.getLastSessionRevision("sess-B"), null, "session B must not inherit session A revision");

  // syncDaemonSessionRevision must immediately rebase cached branchProof when baseline advances.
  const branch2 = makeLinearBranch(2, "rb");
  const ctx: any = {
    cwd: "/repo",
    sessionManager: {
      getSessionId: () => "sess-rebase",
      getBranch: () => branch2,
    },
  };
  const st = new PiSessionState(() => 10_000);
  st.resetForSession(ctx, {});
  assert.equal((st.toPayload(120) as any).branch_proof?.baseStateRevision, 0);
  st.syncDaemonSessionRevision(4, 1, "rb-1", ctx);
  const rebased = (st.toPayload(120) as any).branch_proof;
  assert.equal(rebased?.baseStateRevision, 4);
  assert.equal(rebased?.baseLeafEntryId, "rb-1");
  assert.equal(rebased?.baseLeafFoundAtDepth, 1);

  // session_tree must increment sessionGeneration so an in-flight pre-switch response is dropped!
  const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
  let resolveFirst!: (val: any) => void;
  let calls = 0;
  let renderedLines: string[] = [];
  const mockClient = {
    async render(req: any) {
      calls++;
      if (calls === 1) {
        return new Promise((r) => {
          resolveFirst = r;
        });
      }
      return {
        ok: true,
        width: req.width,
        elapsedMs: 1,
        lines: ["NEW-BRANCH"],
        nextActivityExpiryUnixMs: 0,
        sessionStateRevision: 2,
        sessionSourceGen: 1,
        sessionLeafEntryId: "tr-3",
      };
    },
    disconnect() {},
    resume() {},
    isConnected: () => true,
    getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.0.0", pid: 1, binaryMissing: false }),
  };
  let curBranch = makeLinearBranch(2, "tr");
  let footerRender: ((w: number) => string[]) | null = null;
  const extCtx: any = {
    mode: "tui",
    cwd: "/repo",
    model: { provider: "anthropic", id: "claude-sonnet-4-5", name: "Sonnet 4.5" },
    sessionManager: {
      getSessionId: () => "sess-tree-gen",
      getBranch: () => curBranch,
      getHeader: () => ({ timestamp: new Date().toISOString() }),
    },
    ui: {
      setWidget() {},
      setFooter(factory: any) {
        if (factory) {
          const inst = factory({ requestRender() {} }, {}, { getGitBranch: () => null });
          footerRender = (w: number) => inst.render(w);
        }
      },
      notify() {},
    },
  };
  const pi: any = {
    on(ev: string, fn: any) {
      const list = handlers.get(ev) ?? [];
      list.push(fn);
      handlers.set(ev, list);
    },
    registerCommand() {},
    getMcpServers: () => [],
    getThinkingLevel: () => "high",
  };
  const emit = async (ev: string, payload: any = {}) => {
    for (const fn of handlers.get(ev) ?? []) {
      await fn({ type: ev, ...payload }, extCtx);
    }
  };
  createAgentHudExtension({
    clientFactory: () => mockClient,
    resolveBinary: () => "/usr/local/bin/agent-hud",
  })(pi);
  await emit("session_start", { reason: "startup" });
  assert.equal(calls, 1);

  // Switch branch while call #1 is still in flight!
  curBranch = makeLinearBranch(3, "tr");
  await emit("session_tree", {});
  // Resolve stale call #1 from old branch -> MUST be dropped!
  resolveFirst({
    ok: true,
    width: 120,
    elapsedMs: 1,
    lines: ["STALE-OLD-BRANCH"],
    nextActivityExpiryUnixMs: 0,
    sessionStateRevision: 99,
    sessionSourceGen: 1,
    sessionLeafEntryId: "tr-2",
  });
  await new Promise((r) => setTimeout(r, 40));
  renderedLines = footerRender ? footerRender(120) : [];
  assert.ok(!renderedLines.includes("STALE-OLD-BRANCH"), `stale pre-tree render leaked: ${JSON.stringify(renderedLines)}`);
  await emit("session_shutdown", {});
});

test("DaemonClient prewarm on already-connected socket does not throw sendHello across sessions", async () => {
  const { createServer } = await import("node:net");
  const { mkdtempSync, rmSync } = await import("node:fs");
  const { tmpdir } = await import("node:os");
  const { join } = await import("node:path");
  const { DaemonClient, resolveCacheDirHash } = await import("../client.ts");
  const expectedHash = resolveCacheDirHash(process.env);

  const dir = mkdtempSync("/tmp/ahud-pw-");
  const sockPath = join(dir, "d.sock");
  const sockets = new Set<any>();
  const server = createServer((socket) => {
    sockets.add(socket);
    socket.unref();
    socket.on("close", () => sockets.delete(socket));
    let buf = "";
    socket.setEncoding("utf8");
    socket.on("data", (chunk: string) => {
      buf += chunk;
      let nl = buf.indexOf("\n");
      while (nl !== -1) {
        const line = buf.slice(0, nl).trim();
        buf = buf.slice(nl + 1);
        if (line) {
          const req = JSON.parse(line);
          if (req.type === "hello") {
            socket.write(JSON.stringify({ id: req.id, type: "hello_ok", protocol: 1, version: "2.1.0", pid: 1, cacheDirHash: expectedHash, capabilities: ["render", "pi_usage_v2"] }) + "\n");
          } else if (req.type === "render") {
            socket.write(JSON.stringify({ id: req.id, type: "render_result", ok: true, lines: ["OK"], width: req.width, elapsedMs: 1 }) + "\n");
          }
        }
        nl = buf.indexOf("\n");
      }
    });
  });

  server.unref();
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(sockPath, resolve);
  });
  const client = new DaemonClient({ binaryPath: "/bin/echo", expectedVersion: "2.1.0", socketPath: sockPath });
  try {
    // Establish connection via session A
    const res = await client.render({ sessionId: "sess-A", width: 120, cwd: "/repo", payload: {} });
    assert.ok(res?.ok, "initial render must connect client");
    assert.equal(client.isConnected(), true);

    // Calling prewarm for a new session on an already-connected socket MUST NOT throw (previously called nonexistent this.sendHello)!
    assert.doesNotThrow(() => {
      client.prewarm("sess-B");
    });
  } finally {
    client.disconnect();
    for (const s of sockets) s.destroy();
    server.close();
    rmSync(dir, { recursive: true, force: true });
  }
});

test("real DaemonClient does not pollute revision cache before extension generation check on stale normal or resync render responses", async () => {
  const { createServer } = await import("node:net");
  const { mkdtempSync, rmSync } = await import("node:fs");
  const { tmpdir } = await import("node:os");
  const { join } = await import("node:path");
  const { DaemonClient, resolveCacheDirHash } = await import("../client.ts");
  const expectedHash = resolveCacheDirHash(process.env);

  const dir = mkdtempSync("/tmp/ahud-rg-");
  const sockPath = join(dir, "d.sock");

  const pendingRenderSockets: Array<{ req: any; socket: any }> = [];
  const sockets = new Set<any>();
  let onRenderArrived: (() => void) | null = null;
  const server = createServer((socket) => {
    sockets.add(socket);
    socket.unref();
    socket.on("close", () => sockets.delete(socket));
    let buf = "";
    socket.setEncoding("utf8");
    socket.on("data", (chunk: string) => {
      buf += chunk;
      let nl = buf.indexOf("\n");
      while (nl !== -1) {
        const line = buf.slice(0, nl).trim();
        buf = buf.slice(nl + 1);
        if (line) {
          const req = JSON.parse(line);
          if (req.type === "hello") {
            socket.write(JSON.stringify({ id: req.id, type: "hello_ok", protocol: 1, version: "2.1.0", pid: 1, cacheDirHash: expectedHash, capabilities: ["render", "pi_usage_v2"] }) + "\n");
          } else if (req.type === "render") {
            pendingRenderSockets.push({ req, socket });
            onRenderArrived?.();
          }
        }
        nl = buf.indexOf("\n");
      }
    });
  });

  server.unref();
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(sockPath, resolve);
  });
  let realClient!: InstanceType<typeof DaemonClient>;

  try {
    const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
    let curBranch = makeLinearBranch(2, "rg");
    const extCtx: any = {
      mode: "tui",
      cwd: "/repo",
      model: { provider: "anthropic", id: "claude-sonnet-4-5", name: "Sonnet 4.5" },
      sessionManager: {
        getSessionId: () => "sess-rev-guard",
        getBranch: () => curBranch,
        getHeader: () => ({ timestamp: new Date().toISOString() }),
      },
      ui: {
        setWidget() {},
        setFooter(factory: any) {
          if (factory) factory({ requestRender() {} }, {}, { getGitBranch: () => null });
        },
        notify() {},
      },
    };
    const pi: any = {
      on(ev: string, fn: any) {
        const list = handlers.get(ev) ?? [];
        list.push(fn);
        handlers.set(ev, list);
      },
      registerCommand() {},
      getMcpServers: () => [],
      getThinkingLevel: () => "high",
    };
    const emit = async (ev: string, payload: any = {}) => {
      for (const fn of handlers.get(ev) ?? []) {
        await fn({ type: ev, ...payload }, extCtx);
      }
    };

    createAgentHudExtension({
      clientFactory: () => {
        realClient = new DaemonClient({ binaryPath: "/bin/echo", expectedVersion: "2.1.0", socketPath: sockPath });
        return realClient;
      },
      resolveBinary: () => "/bin/echo",
    })(pi);

    const waitForCount = async (want: number) => {
      for (let i = 0; i < 60 && pendingRenderSockets.length < want; i++) {
        await new Promise((r) => setTimeout(r, 15));
      }
      assert.ok(pendingRenderSockets.length >= want, `expected >=${want} render requests, got ${pendingRenderSockets.length}`);
    };

    // 1. Start session -> request #1 arrives at mock daemon (held open)
    await emit("session_start", { reason: "startup" });
    await waitForCount(1);
    const first = pendingRenderSockets[0]!;

    // 2. Trigger session_tree -> bumps sessionGeneration; request #2 arrives (held open)
    curBranch = makeLinearBranch(3, "rg");
    await emit("session_tree", {});
    await waitForCount(2);
    const second = pendingRenderSockets[1]!;

    // 3. Respond to STALE request #1 with normal success rev=77 -> real DaemonClient MUST NOT pollute revision cache!
    first.socket.write(JSON.stringify({
      id: first.req.id,
      type: "render_result",
      ok: true,
      lines: ["STALE-NORMAL"],
      width: 120,
      elapsedMs: 1,
      sessionStateRevision: 77,
      sessionSourceGen: 2,
      sessionLeafEntryId: "stale-leaf-77",
    }) + "\n");
    await new Promise((r) => setTimeout(r, 30));
    assert.equal(
      realClient.getLastSessionRevision("sess-rev-guard"),
      null,
      "real DaemonClient must NOT cache session revision from stale normal response before extension generation check",
    );

    // 4. Bump generation again with session_tree -> request #3 arrives; respond to STALE request #2 with resync rev=88 -> MUST NOT pollute!
    curBranch = makeLinearBranch(4, "rg");
    await emit("session_tree", {});
    await waitForCount(3);
    const third = pendingRenderSockets[2]!;

    second.socket.write(JSON.stringify({
      id: second.req.id,
      type: "render_result",
      ok: true,
      lines: ["STALE-RESYNC"],
      width: 120,
      elapsedMs: 1,
      sessionStateRevision: 88,
      sessionSourceGen: 2,
      sessionLeafEntryId: "stale-leaf-88",
      sessionRevisionResyncNeeded: true,
    }) + "\n");
    await new Promise((r) => setTimeout(r, 30));
    assert.equal(
      realClient.getLastSessionRevision("sess-rev-guard"),
      null,
      "real DaemonClient must NOT cache session revision from stale resync response before extension generation check",
    );

    // 5. Respond to CURRENT request #3 with rev=5, leaf="rg-4" -> MUST update revision cache!
    third.socket.write(JSON.stringify({
      id: third.req.id,
      type: "render_result",
      ok: true,
      lines: ["CURRENT-OK"],
      width: 120,
      elapsedMs: 1,
      sessionStateRevision: 5,
      sessionSourceGen: 1,
      sessionLeafEntryId: "rg-4",
    }) + "\n");
    await new Promise((r) => setTimeout(r, 30));
    const cached = realClient.getLastSessionRevision("sess-rev-guard");
    assert.equal(cached?.sessionStateRevision, 5);
    assert.equal(cached?.sessionLeafEntryId, "rg-4");

    await emit("session_shutdown", {});
  } finally {
    realClient?.disconnect();
    for (const s of sockets) s.destroy();
    server.close();
    rmSync(dir, { recursive: true, force: true });
  }
});

test("Pi serializeModelUsage preserves __proto__ key and marks 33-model truncation as model_usage_incomplete", () => {
  const st = new PiSessionState(() => 1_700_000_000_000);
  const branch: any[] = [
    {
      id: "proto-1",
      type: "message",
      message: {
        role: "assistant",
        model: "__proto__",
        usage: { input: 5000, output: 100 },
      },
    },
  ];
  for (let i = 0; i < 33; i++) {
    branch.push({
      id: `m-${i}`,
      type: "message",
      message: {
        role: "assistant",
        model: `model-cap-${String(i).padStart(2, "0")}`,
        usage: { input: 100 + i, output: 10 },
      },
    });
  }
  st.refreshUsageFromBranch({ sessionManager: { getBranch: () => branch } });
  const payload = st.toPayload(120) as any;
  assert.equal(payload.model_usage_incomplete, true, "33+ models truncation must emit model_usage_incomplete: true");
  const rawJSON = JSON.stringify(payload);
  assert.ok(rawJSON.includes('"__proto__"'), `serializeModelUsage must preserve "__proto__" key in JSON: ${rawJSON}`);
});

test("Pi sanitizeExternalModelIdentifier and redactText block schemeless user:pass@host and email-as-username URLs", async () => {
  const { sanitizeExternalModelIdentifier, redactText } = await import("../state.ts");

  const schemelessCases = [
    { raw: "alice:SecretPass99@10.0.0.8", forbid: ["alice", "SecretPass99", "10.0.0.8"] },
    { raw: "openrouter/alice:SecretPass99@10.0.0.8:8443", forbid: ["alice", "SecretPass99", "10.0.0.8", "8443"] },
    { raw: "alice:Secret!@localhost", forbid: ["alice", "Secret!", "localhost"] },
    { raw: "alice@internal-proxy", forbid: ["alice", "internal-proxy"] },
  ];
  for (const tc of schemelessCases) {
    const got = sanitizeExternalModelIdentifier(tc.raw, "model");
    assert.ok(got.startsWith("redacted-model-"), `got ${got} for ${tc.raw}`);
    for (const bad of tc.forbid) {
      assert.ok(!got.includes(bad), `sanitizeExternalModelIdentifier(${tc.raw}) leaked ${bad} in ${got}`);
    }
  }

  // Legitimate version/date @suffix still preserved.
  assert.ok(sanitizeExternalModelIdentifier("claude-sonnet-4@20250514", "model").endsWith("/claude-sonnet-4"));
  assert.ok(sanitizeExternalModelIdentifier("openrouter/gemini-2.5-pro@v1.2", "model").endsWith("/gemini-2.5-pro"));

  // Email-as-username URL authority must mask the entire userinfo up to the last @.
  for (const url of [
    "https://alice@corp.com:SecretPass99@10.0.0.8:8443/v1/claude-sonnet-4",
    "//alice@corp.com:SecretPass99@localhost/v1/claude-sonnet-4",
  ]) {
    for (const got of [redactText(url), sanitizeExternalModelIdentifier(url, "model")]) {
      for (const secret of ["SecretPass99", "alice@corp.com", "corp.com"]) {
        assert.ok(!got.includes(secret), `output ${got} leaked ${secret} for ${url}`);
      }
    }
  }
});
