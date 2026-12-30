import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { join } from "node:path";
import { test } from "node:test";
import { DaemonClient, resolveCacheDirHash } from "../client.ts";
import { createAgentHudExtension } from "../extension.ts";
import { PiSessionState } from "../state.ts";

const MAX_PAYLOAD_BYTES = 60 * 1024; // 61,440 B

function keyHash24(modelId: string): string {
  return createHash("sha256").update(modelId, "utf8").digest("hex").slice(0, 24);
}

function vecHash16(tuple10: number[]): string {
  return createHash("sha256")
    .update(`pi-v0-target\0${tuple10.join(",")}`, "utf8")
    .digest("hex")
    .slice(0, 16);
}

test("PiSessionState v2 cacheWrite1h split, reasoning_tokens, mixed totalTokens, and model-switch context clear", () => {
  const st = new PiSessionState(() => 1_700_000_000_000);
  const ctx: any = {
    cwd: "/repo",
    model: { id: "claude-sonnet-4-5", name: "Sonnet 4.5", provider: "anthropic" },
    getContextUsage: () => ({ tokens: 50_000, contextWindow: 200_000, percent: 25 }),
    sessionManager: {
      getSessionId: () => "sess-cw1h",
      getBranch: () => [
        {
          id: "e1",
          type: "message",
          message: {
            role: "assistant",
            model: "claude-sonnet-4-5",
            usage: {
              input: 1000,
              output: 500,
              reasoning: 200,
              cacheRead: 400,
              cacheWrite: 1000,
              cacheWrite1h: 600,
            },
          },
        },
        {
          id: "e2",
          type: "message",
          message: {
            role: "assistant",
            model: "claude-sonnet-4-5",
            usage: {
              input: 100,
              output: 50,
              cacheRead: 0,
              cacheWrite: 0,
              totalTokens: 150,
            },
          },
        },
      ],
    },
  };
  st.hydrateFromContext(ctx, {});
  const p = st.toPayload(120);
  assert.ok(p !== null);
  assert.equal((p as any).usage_accounting_version, 2);
  // e1: input=1000, out=500, cr=400, cw=1000 (cw5m=400, cw1h=600) => dimSum=2900; e2: totalTokens=150 => total=3050.
  assert.equal((p as any).usage.cache_write_tokens, 1000);
  assert.equal((p as any).usage.total_tokens, 3050);
  assert.equal((p as any).usage.reasoning_tokens, 200);
  const mu = (p as any).model_usage["claude-sonnet-4-5"].normal;
  assert.equal(mu.cacheWrite5m, 400);
  assert.equal(mu.cacheWrite1h, 600);

  // Model switch when getContextUsage() returns undefined MUST clear stale context!
  st.onModelSelect({ id: "gpt-5.4", name: "GPT-5.4", provider: "openai" });
  st.refreshContextUsage({ getContextUsage: () => undefined });
  const pSwitched = st.toPayload(120);
  assert.ok(pSwitched !== null);
  assert.equal((pSwitched as any).context, undefined);
});

test("PiSessionState 4-stage <= 61,440 B envelope guard: 32x400 Case C fits, 32x1900 degrades, 65k session_name + 33k model.id keeps model.id, 65k required model.id returns null, exact 61440/61441 boundary", () => {
  // 1. 32 x 400-char models full Case C payload MUST fit <= 61,440 B with budget_exceeded falsy!
  const models32x400 = Array.from({ length: 32 }, (_, i) => `m${String(i).padStart(2, "0")}-${"a".repeat(396)}`);
  const branch32x400: any[] = [];
  const targets32: Record<string, number[]> = {};
  for (let i = 0; i < models32x400.length; i++) {
    const m = models32x400[i]!;
    branch32x400.push({
      id: `p-${i}`,
      type: "message",
      message: {
        role: "assistant",
        model: m,
        usage: { input: 1000, output: 200, cacheRead: 100, cacheWrite: 1000, cacheWrite1h: 600 },
      },
    });
    targets32[keyHash24(m)] = [1000, 200, 100, 1000, 600, 0, 0, 0, 0, 0];
  }
  const baseLeaf32 = branch32x400[branch32x400.length - 1]!.id;
  const st32 = new PiSessionState(() => 1_700_000_000_000);
  const ctx32: any = {
    cwd: "/repo",
    model: { id: models32x400[0], name: models32x400[0], provider: "anthropic" },
    sessionManager: { getSessionId: () => "sess-32x400", getBranch: () => branch32x400 },
  };
  st32.hydrateFromContext(ctx32, {});
  st32.syncDaemonSessionRevision(1, 1, baseLeaf32, ctx32, true);
  (st32 as any).syncDaemonAccounting(0, targets32, ctx32);
  const p32 = st32.toPayload(120);
  assert.ok(p32 !== null);
  const bytes32 = Buffer.byteLength(JSON.stringify(p32), "utf8");
  assert.ok(bytes32 <= MAX_PAYLOAD_BYTES, `32x400 Case C payload bytes=${bytes32} must be <= ${MAX_PAYLOAD_BYTES}`);
  assert.ok(!(p32 as any).pi_migration?.budget_exceeded, "32x400 Case C must not overflow budget");
  const firstPaid = (p32 as any).pi_migration.entries[keyHash24(models32x400[0]!)].paid;
  assert.equal(firstPaid.m, true);
  assert.equal(firstPaid.h, vecHash16(targets32[keyHash24(models32x400[0]!)]!));
  assert.deepEqual(firstPaid.v, [1000, 200, 100, 400, 600, 0, 0, 0, 0, 0]);

  // 2. 32 x 1900-char models overflow -> Stage 1 strips pi_migration.entries + budget_exceeded:true,
  //    Stage 2 trims model_usage, total bytes <= 61,440 B!
  const models32x1900 = Array.from({ length: 32 }, (_, i) => `m${String(i).padStart(2, "0")}-${"b".repeat(1896)}`);
  const branch32x1900 = models32x1900.map((m, i) => ({
    id: `o-${i}`,
    type: "message",
    message: { role: "assistant", model: m, usage: { input: 500, output: 100, cacheWrite: 1000, cacheWrite1h: 600 } },
  }));
  const stOv = new PiSessionState(() => 1_700_000_000_000);
  const ctxOv: any = {
    cwd: "/repo",
    model: { id: models32x1900[0], name: models32x1900[0], provider: "anthropic" },
    sessionManager: { getSessionId: () => "sess-32x1900", getBranch: () => branch32x1900 },
  };
  stOv.hydrateFromContext(ctxOv, {});
  stOv.syncDaemonSessionRevision(1, 1, branch32x1900[branch32x1900.length - 1]!.id, ctxOv, true);
  const pOv = stOv.toPayload(120);
  assert.ok(pOv !== null);
  assert.ok(Buffer.byteLength(JSON.stringify(pOv), "utf8") <= MAX_PAYLOAD_BYTES);
  assert.equal((pOv as any).pi_migration?.budget_exceeded, true);
  assert.equal((pOv as any).pi_migration?.incomplete, true);

  // 3. 65,536-char session_name + 33,000-char active model.id -> Stage 3 trims/omits display metadata,
  //    keeps model.id intact, fits <= 61,440 B!
  const longModel33k = `m-${"c".repeat(32_998)}`;
  const st33k = new PiSessionState(() => 1_700_000_000_000);
  const ctx33k: any = {
    cwd: "/repo",
    model: { id: longModel33k, name: longModel33k, provider: "anthropic" },
    sessionManager: {
      getSessionId: () => "sess-33k",
      getSessionName: () => "N".repeat(65_536),
      getBranch: () => [
        { id: "e1", type: "message", message: { role: "assistant", model: longModel33k, usage: { input: 100, output: 50 } } },
      ],
    },
  };
  st33k.hydrateFromContext(ctx33k, {});
  const p33k = st33k.toPayload(120);
  assert.ok(p33k !== null, "33k model.id + 65k session_name must fit via Stage 3 display trimming");
  assert.ok(Buffer.byteLength(JSON.stringify(p33k), "utf8") <= MAX_PAYLOAD_BYTES);
  assert.equal((p33k as any).model.id, longModel33k, "billing identity model.id MUST NOT be mutated");

  // 4. 65,000-char required model.id -> Stage 4 returns null (cannot fit without breaking billing identity)!
  const longModel65k = `m-${"d".repeat(64_998)}`;
  const st65k = new PiSessionState(() => 1_700_000_000_000);
  const ctx65k: any = {
    cwd: "/repo",
    model: { id: longModel65k, name: "short", provider: "anthropic" },
    sessionManager: { getSessionId: () => "sess-65k", getBranch: () => [] },
  };
  st65k.hydrateFromContext(ctx65k, {});
  assert.equal(st65k.toPayload(120), null, "65k required model.id must fail-closed returning null");

  // 5. Exact boundary 61,440 B allowed vs 61,441 B triggers guard and post-flag re-check <= 61,440 B.
  const stExact = new PiSessionState(() => 1_700_000_000_000);
  const ctxExact: any = {
    cwd: "/repo",
    model: { id: "claude-sonnet-4-5", name: "Sonnet", provider: "anthropic" },
    sessionManager: {
      getSessionId: () => "sess-exact",
      getSessionName: () => "",
      getBranch: () => [
        { id: "e1", type: "message", message: { role: "assistant", model: "claude-sonnet-4-5", usage: { input: 100, output: 50 } } },
      ],
    },
  };
  stExact.hydrateFromContext(ctxExact, {});
  const baseEmpty = stExact.toPayload(120)!;
  const baseBytes = Buffer.byteLength(JSON.stringify(baseEmpty), "utf8");
  const exactPad = MAX_PAYLOAD_BYTES - baseBytes;
  stExact.onSessionNameChanged("X".repeat(exactPad));
  const p61440 = stExact.toPayload(120);
  assert.ok(p61440 !== null);
  assert.equal(Buffer.byteLength(JSON.stringify(p61440), "utf8"), MAX_PAYLOAD_BYTES);
  assert.equal((p61440 as any).model_usage_incomplete, undefined, "exact 61,440 B must pass untouched");

  stExact.onSessionNameChanged("X".repeat(exactPad + 1));
  const p61441 = stExact.toPayload(120);
  assert.ok(p61441 !== null);
  assert.ok(Buffer.byteLength(JSON.stringify(p61441), "utf8") <= MAX_PAYLOAD_BYTES, "61,441 B must trigger guard and fit <= 61,440 B post-flags");
});

test("DaemonClient pi_usage_v2 capability negotiation restarts outdated daemon (even dev/equal version), fail-closes without capability, forwards PI_CODING_AGENT_DIR, and blocks >61440 B pre-send", async () => {
  // Part A: Old daemon missing pi_usage_v2 WITHOUT shutdown capability -> fail-closed null, ZERO render requests sent!
  {
    const dir = mkdtempSync("/tmp/ahud-cap-fc-");
    const sockPath = join(dir, "d.sock");
    let renderCount = 0;
    const sockets = new Set<any>();
    const expectedHash = resolveCacheDirHash(process.env);
    const server = createServer((socket) => {
      sockets.add(socket);
      socket.unref();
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
              socket.write(JSON.stringify({ id: req.id, type: "hello_ok", protocol: 1, version: "dev", pid: 1, cacheDirHash: expectedHash, capabilities: ["render"] }) + "\n");
            } else if (req.type === "render") {
              renderCount++;
              socket.write(JSON.stringify({ id: req.id, type: "render_result", ok: true, lines: ["BAD"], width: 100, elapsedMs: 1 }) + "\n");
            }
          }
          nl = buf.indexOf("\n");
        }
      });
    });
    server.unref();
    await new Promise<void>((res, rej) => { server.once("error", rej); server.listen(sockPath, res); });
    const client = new DaemonClient({ binaryPath: "/bin/echo", expectedVersion: "dev", socketPath: sockPath });
    try {
      const r = await client.render({ sessionId: "s-fc", width: 100, cwd: "/repo", payload: { usage_accounting_version: 2 } });
      assert.equal(r, null, "missing pi_usage_v2 MUST fail-closed returning null");
      assert.equal(renderCount, 0, "ZERO render requests may be sent to daemon missing pi_usage_v2");
      assert.equal(client.isConnected(), false, "client must disconnect fail-closed");
    } finally {
      client.disconnect();
      for (const s of sockets) s.destroy();
      server.close();
      rmSync(dir, { recursive: true, force: true });
    }
  }

  // Part B: Old daemon missing pi_usage_v2 WITH shutdown capability (even on version="dev") triggers restart upgrade!
  {
    const dir = mkdtempSync("/tmp/ahud-cap-up-");
    const sockPath = join(dir, "d.sock");
    let shutdownSeen = false;
    let oldRenderCount = 0;
    let newRenderCount = 0;
    let capturedEnv: Record<string, string> | undefined;

    const upgradeEnv = { ...process.env, PI_CODING_AGENT_DIR: "/my/pi/agent" };
    const upgradeHash = resolveCacheDirHash(upgradeEnv);

    // Fake replacement daemon executable (node script) that listens on --socket and advertises pi_usage_v2.
    const fakeBin = join(dir, "fake-agent-hud");
    const fakeScript = `#!/usr/bin/env node
const { createServer } = require("node:net");
const args = process.argv.slice(2);
if (args.includes("--version")) { process.stdout.write("agent-hud dev\\n"); process.exit(0); }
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
        if (req.type === "hello") c.write(JSON.stringify({ id: req.id, type: "hello_ok", protocol: 1, version: "dev", pid: process.pid, cacheDirHash: ${JSON.stringify(upgradeHash)}, capabilities: ["render", "shutdown", "pi_usage_v2"] }) + "\\n");
        else if (req.type === "render") c.write(JSON.stringify({ id: req.id, type: "render_result", ok: true, lines: ["UPGRADED:" + (req.env?.PI_CODING_AGENT_DIR || "")], width: req.width, elapsedMs: 1, sessionAccountingVersion: 2 }) + "\\n");
        else if (req.type === "shutdown") { c.write(JSON.stringify({ id: req.id, type: "ok" }) + "\\n"); srv.close(() => process.exit(0)); }
      }
      nl = buf.indexOf("\\n");
    }
  });
});
srv.listen(sock);
setTimeout(() => process.exit(0), 5000).unref();
`;
    writeFileSync(fakeBin, fakeScript, "utf8");
    chmodSync(fakeBin, 0o755);

    const sockets = new Set<any>();
    const oldServer = createServer((socket) => {
      sockets.add(socket);
      socket.unref();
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
              socket.write(JSON.stringify({ id: req.id, type: "hello_ok", protocol: 1, version: "dev", pid: 99999, cacheDirHash: upgradeHash, capabilities: ["render", "shutdown"] }) + "\n");
            } else if (req.type === "shutdown") {
              shutdownSeen = true;
              socket.write(JSON.stringify({ id: req.id, type: "ok" }) + "\n");
              oldServer.close();
              rmSync(sockPath, { force: true });
            } else if (req.type === "render") {
              oldRenderCount++;
            }
          }
          nl = buf.indexOf("\n");
        }
      });
    });
    oldServer.unref();
    await new Promise<void>((res, rej) => { oldServer.once("error", rej); oldServer.listen(sockPath, res); });

    const client = new DaemonClient({
      binaryPath: fakeBin,
      expectedVersion: "dev",
      socketPath: sockPath,
      env: upgradeEnv,
    });
    try {
      const res = await client.render({ sessionId: "s-up", width: 100, cwd: "/repo", payload: { usage_accounting_version: 2 } });
      assert.equal(shutdownSeen, true, "missing pi_usage_v2 must restart old daemon even on version=dev");
      assert.equal(oldRenderCount, 0, "ZERO render calls sent to old daemon");
      assert.ok(res?.ok, "upgraded daemon must succeed");
      assert.equal(res!.lines[0], "UPGRADED:/my/pi/agent", "PI_CODING_AGENT_DIR must be forwarded");
      assert.equal(res!.sessionAccountingVersion, 2);

      // Pre-send > 61,440 B guard on DaemonClient.render() MUST block without sending!
      const blocked = await client.render({
        sessionId: "s-up",
        width: 100,
        cwd: "/repo",
        payload: { huge: "Z".repeat(MAX_PAYLOAD_BYTES + 100) },
      });
      assert.equal(blocked, null, "DaemonClient.render() must fail-closed pre-send when payload > 61,440 B");
    } finally {
      client.disconnect();
      for (const s of sockets) s.destroy();
      oldServer.close();
      rmSync(dir, { recursive: true, force: true });
    }
    void newRenderCount;
    void capturedEnv;
  }
});

test("extension Case C single resync round-trip clears pi_migration on v2 and null payload produces zero retry loop", async () => {
  const sentPayloads: any[] = [];
  const targetModel = "claude-sonnet-4-5";
  const kh = keyHash24(targetModel);
  const targetOld = [1000, 200, 100, 1000, 600, 0, 0, 0, 0, 0];

  let callNum = 0;
  const fakeClient: any = {
    isConnected: () => true,
    getStatus: () => ({ connected: true, socketPath: "/tmp/s", version: "2.1.0", pid: 1, binaryMissing: false }),
    disconnect() {},
    getLastSessionRevision: () => null,
    recordSessionRevision() {},
    async render(req: any) {
      sentPayloads.push(req.payload);
      callNum++;
      if (callNum === 1) {
        return {
          ok: true,
          lines: ["FRAME-1"],
          width: req.width,
          elapsedMs: 1,
          sessionStateRevision: 1,
          sessionSourceGen: 1,
          sessionLeafEntryId: "e2",
          sessionRevisionResyncNeeded: true,
          sessionMigrationPrefixTargets: { [kh]: targetOld },
          sessionAccountingVersion: 0,
        };
      }
      return {
        ok: true,
        lines: ["FRAME-2"],
        width: req.width,
        elapsedMs: 1,
        sessionStateRevision: 2,
        sessionSourceGen: 1,
        sessionLeafEntryId: "e2",
        sessionRevisionResyncNeeded: false,
        sessionAccountingVersion: 2,
      };
    },
  };

  const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
  const branch = [
    { id: "e1", type: "message", message: { role: "assistant", model: targetModel, usage: { input: 1000, output: 200, cacheRead: 100, cacheWrite: 1000, cacheWrite1h: 600 } } },
    { id: "e2", type: "message", message: { role: "assistant", model: targetModel, usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 100, cacheWrite5m: 100, cacheWrite1h: 600 } } },
  ];
  const extCtx: any = {
    mode: "tui",
    cwd: "/repo",
    model: { provider: "anthropic", id: targetModel, name: "Sonnet" },
    sessionManager: {
      getSessionId: () => "sess-case-c",
      getBranch: () => branch,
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

  const ext = createAgentHudExtension({
    binaryPath: undefined,
    resolveBinary: () => "/bin/echo",
    clientFactory: () => fakeClient,
  } as any);
  ext(pi);

  for (const fn of handlers.get("session_start") ?? []) {
    await fn({ type: "session_start" }, extCtx);
  }
  await new Promise((r) => setTimeout(r, 80));

  assert.equal(sentPayloads.length, 2, "Case C must execute exactly 1 automatic resync round-trip (no loop)");
  const secondPaid = sentPayloads[1]?.pi_migration?.entries?.[kh]?.paid;
  assert.ok(secondPaid?.m === true, "second render must carry matched paid prefix");
  assert.deepEqual(secondPaid.v, [1000, 200, 100, 400, 600, 0, 0, 0, 0, 0]);

  // Trigger a third render after sessionAccountingVersion==2 -> pi_migration MUST be cleared!
  for (const fn of handlers.get("turn_end") ?? []) {
    await fn({ type: "turn_end" }, extCtx);
  }
  await new Promise((r) => setTimeout(r, 60));
  assert.equal(sentPayloads.length, 3);
  assert.equal(sentPayloads[2]?.pi_migration, undefined, "pi_migration must be cleared after sessionAccountingVersion >= 2");

  // Unfit 65k required model.id -> toPayload() === null -> ZERO IPC calls, ZERO retry loop!
  extCtx.model = { provider: "anthropic", id: `m-${"k".repeat(64_998)}`, name: "short" };
  for (const fn of handlers.get("model_select") ?? []) {
    await fn({ type: "model_select", model: extCtx.model }, extCtx);
  }
  await new Promise((r) => setTimeout(r, 80));
  assert.equal(sentPayloads.length, 3, "null payload from 65k model.id must send ZERO IPC calls and never retry-loop");
});
