import test from "node:test";
import assert from "node:assert/strict";

import { createAgentHudExtension, type ExtensionClientLike } from "../extension.ts";
import { AGENT_HUD_SUBCOMMANDS, defaultExecCli, type ExecCliOptions, type ExecCliResult } from "../commands.ts";

interface CliCall {
  binary: string;
  args: string[];
  opts?: ExecCliOptions;
}

function makeHarness(opts: {
  mode?: "tui" | "print";
  hasUI?: boolean;
  cwd?: string;
  env?: NodeJS.ProcessEnv;
  binary?: string | null;
  execCli?: (binary: string, args: string[], o?: ExecCliOptions) => Promise<ExecCliResult>;
  selectQueue?: Array<string | undefined>;
  confirmQueue?: Array<boolean | undefined>;
  inputQueue?: Array<string | undefined>;
} = {}) {
  const mode = opts.mode ?? "tui";
  const hasUI = opts.hasUI ?? mode === "tui";
  const cwd = opts.cwd ?? "/workspace/demo";
  const calls: CliCall[] = [];
  const notifications: Array<{ msg: string; level?: string }> = [];
  const selectPrompts: Array<{ title: string; items: string[] }> = [];
  const confirmPrompts: Array<{ title: string; body?: string }> = [];
  const handlers = new Map<string, Array<(ev: any, ctx: any) => any>>();
  let commandDef: any = null;
  let footerMounted = false;
  let widgetMounted = false;
  let disconnectCount = 0;
  let renderCount = 0;
  let clientCreated = 0;
  let pendingRenderResolve: ((val: any) => void) | null = null;

  const clientFactory = (): ExtensionClientLike => {
    clientCreated++;
    return {
      async render() {
        renderCount++;
        return await new Promise((resolve) => {
          pendingRenderResolve = resolve;
        });
      },
      disconnect() {
        disconnectCount++;
      },
      isConnected: () => disconnectCount === 0,
      getStatus: () => ({
        connected: disconnectCount === 0,
        pid: 4242,
        version: "1.0.0",
        socketPath: "/tmp/test.sock",
        reconnectAttempts: 0,
      } as any),
    };
  };

  const selectQueue = [...(opts.selectQueue ?? [])];
  const confirmQueue = [...(opts.confirmQueue ?? [])];
  const inputQueue = [...(opts.inputQueue ?? [])];

  const ui: any = {
    setFooter(factory: any) {
      footerMounted = Boolean(factory);
    },
    setWidget(_key: string, content: any) {
      widgetMounted = content !== undefined;
    },
    notify(msg: string, level?: string) {
      notifications.push({ msg, level });
    },
  };
  if (hasUI) {
    ui.select = async (title: string, items: string[]) => {
      selectPrompts.push({ title, items: [...items] });
      return selectQueue.shift();
    };
    ui.confirm = async (title: string, body?: string) => {
      confirmPrompts.push({ title, body });
      return confirmQueue.shift();
    };
    ui.input = async () => inputQueue.shift();
  }

  const ctx: any = {
    mode,
    hasUI,
    cwd,
    model: { provider: "anthropic", id: "claude-sonnet-4", name: "Sonnet 4" },
    thinkingLevel: "high",
    isIdle: () => true,
    getContextUsage: () => ({ tokens: 1000, contextWindow: 100000, percent: 1 }),
    sessionManager: {
      getSessionId: () => "sess-1",
      getSessionName: () => "demo",
      getBranch: () => [],
      getEntries: () => [],
      getHeader: () => ({ timestamp: new Date().toISOString() }),
    },
    ui,
  };

  const pi: any = {
    on(event: string, fn: any) {
      const list = handlers.get(event) ?? [];
      list.push(fn);
      handlers.set(event, list);
    },
    registerCommand(name: string, def: any) {
      if (name === "agent-hud") {
        commandDef = def;
      }
    },
  };

  const execCli = async (binary: string, args: string[], o?: ExecCliOptions): Promise<ExecCliResult> => {
    calls.push({ binary, args: [...args], opts: o });
    if (opts.execCli) {
      return await opts.execCli(binary, args, o);
    }
    return { exitCode: 0, stdout: JSON.stringify({ ok: true }), stderr: "" };
  };

  const ext = createAgentHudExtension({
    env: opts.env ?? { PWD: "/stale/dir" },
    resolveBinary: () => (opts.binary === undefined ? "/usr/local/bin/agent-hud" : opts.binary),
    clientFactory,
    execCli,
  });
  ext(pi);

  return {
    ctx,
    calls,
    notifications,
    selectPrompts,
    confirmPrompts,
    getCommandDef: () => commandDef,
    isFooterMounted: () => footerMounted,
    isWidgetMounted: () => widgetMounted,
    getDisconnectCount: () => disconnectCount,
    getRenderCount: () => renderCount,
    getClientCreated: () => clientCreated,
    resolvePendingRender: (val: any) => {
      pendingRenderResolve?.(val);
      pendingRenderResolve = null;
    },
    async emit(event: string, payload: any = {}) {
      for (const fn of handlers.get(event) ?? []) {
        await fn(payload, ctx);
      }
    },
    async run(rawArgs: string) {
      assert.ok(commandDef?.handler, "agent-hud command handler must be registered");
      await commandDef.handler(rawArgs, ctx);
    },
  };
}

test("Pi /agent-hud config applies via 5-category ctx.ui menu with synced cwd/PWD, cancels cleanly, and re-confirms on config_conflict", async () => {
  const trailingCwd = "/real/ws ";

  // (1) Select Preset & Theme -> Theme -> tokyo-night -> Apply.
  let applyAttempt = 0;
  const h = makeHarness({
    cwd: trailingCwd,
    env: { PWD: "/stale/dir" },
    selectQueue: [
      "1. Preset & Theme",
      "Theme",
      "tokyo-night",
      "Apply",
    ],
    execCli: async (_bin, args) => {
      if (args[0] === "config" && args[1] === "inspect") {
        return { exitCode: 0, stdout: JSON.stringify({ ok: true, valid: true, rawSha256: "sha-1", hasUndo: false }), stderr: "" };
      }
      if (args[0] === "config" && args[1] === "themes") {
        return { exitCode: 0, stdout: JSON.stringify({ themes: [{ name: "default" }, { name: "nord" }, { name: "tokyo-night" }] }), stderr: "" };
      }
      if (args[0] === "config" && args[1] === "apply") {
        applyAttempt++;
        return { exitCode: 0, stdout: JSON.stringify({ ok: true, newSha256: "sha-2" }), stderr: "" };
      }
      return { exitCode: 0, stdout: "{}", stderr: "" };
    },
  });
  await h.emit("session_start");
  const initialClientCount = h.getClientCreated();

  await h.run("config");
  assert.equal(applyAttempt, 1);

  // Verify all 5 high-frequency categories are present in the main config menu.
  assert.ok(h.selectPrompts.length >= 1, "expected config select prompt");
  const mainItems = h.selectPrompts[0]!.items.join(" | ");
  assert.match(mainItems, /Preset & Theme/);
  assert.match(mainItems, /Layout & Spacing/);
  assert.match(mainItems, /Language & Metrics/);
  assert.match(mainItems, /Pricing & Sync/);
  assert.match(mainItems, /Scope & Overrides/);

  // Verify cwd/PWD sync (preserving trailing space) and NO --cwd on `config themes`.
  const inspectCall = h.calls.find((c) => c.args[0] === "config" && c.args[1] === "inspect");
  assert.ok(inspectCall, "expected config inspect call");
  assert.equal(inspectCall.opts?.env?.PWD, trailingCwd);
  assert.ok(inspectCall.args.includes("--cwd") && inspectCall.args.includes(trailingCwd));

  const themesCall = h.calls.find((c) => c.args[0] === "config" && c.args[1] === "themes");
  assert.ok(themesCall, "expected config themes call");
  assert.equal(themesCall.args.includes("--cwd"), false, "config themes MUST NOT receive --cwd");
  assert.equal(themesCall.opts?.env?.PWD, trailingCwd);

  const applyCall = h.calls.find((c) => c.args[0] === "config" && c.args[1] === "apply");
  assert.ok(applyCall, "expected config apply call");
  assert.ok(applyCall.args.includes("--expected-sha256") && applyCall.args.includes("sha-1"));
  assert.ok(applyCall.args.includes("--set") && applyCall.args.includes("theme.name=tokyo-night"));
  assert.ok(applyCall.args.includes("--cwd") && applyCall.args.includes(trailingCwd));
  assert.equal(applyCall.opts?.env?.PWD, trailingCwd);
  assert.ok(h.getClientCreated() > initialClientCount, "expected HUD reload after config apply");

  // (2) Cancel at any dialog -> zero write calls & surface unchanged.
  const hCancel = makeHarness({
    cwd: trailingCwd,
    selectQueue: [undefined],
    execCli: async () => ({ exitCode: 0, stdout: JSON.stringify({ ok: true, valid: true, rawSha256: "sha-1" }), stderr: "" }),
  });
  await hCancel.emit("session_start");
  await hCancel.run("config");
  assert.equal(hCancel.calls.some((c) => c.args.includes("apply")), false);
  assert.equal(hCancel.isFooterMounted(), true);

  // (3) config_conflict MUST NOT auto-resubmit; re-inspects and waits for explicit Apply (or cancels).
  let conflictApplies = 0;
  let inspectCount = 0;
  const hConflict = makeHarness({
    cwd: trailingCwd,
    selectQueue: [
      "1. Preset & Theme",
      "Theme",
      "nord",
      "Apply",
      "Cancel", // user declines re-confirm after seeing conflict!
    ],
    execCli: async (_bin, args) => {
      if (args[1] === "inspect") {
        inspectCount++;
        return { exitCode: 0, stdout: JSON.stringify({ ok: true, valid: true, rawSha256: `sha-${inspectCount}` }), stderr: "" };
      }
      if (args[1] === "themes") {
        return { exitCode: 0, stdout: JSON.stringify({ themes: [{ name: "nord" }] }), stderr: "" };
      }
      if (args[1] === "apply") {
        conflictApplies++;
        return { exitCode: 1, stdout: JSON.stringify({ ok: false, errorCode: "config_conflict", error: "changed" }), stderr: "" };
      }
      return { exitCode: 0, stdout: "{}", stderr: "" };
    },
  });
  await hConflict.run("config");
  assert.equal(conflictApplies, 1, "MUST NOT auto-resubmit after config_conflict");
  assert.equal(inspectCount, 2, "MUST re-inspect after config_conflict");
  assert.ok(hConflict.notifications.some((n) => /conflict/i.test(n.msg)));
});

test("Pi /agent-hud uninstall aborts on cancel, holds uninstalling mutex, guides footer/below/above, and resumes unfinished journal with expected-run-id", async () => {
  // (a) Cancel on second purge confirmation -> zero uninstall --apply, footer intact.
  const hCancel = makeHarness({
    selectQueue: ["Unwire hosts + purge cache"],
    confirmQueue: [false],
    execCli: async (_bin, args) => {
      if (args.includes("--plan")) {
        return { exitCode: 0, stdout: JSON.stringify({ ok: true, hasUnfinishedJournal: false }), stderr: "" };
      }
      return { exitCode: 0, stdout: "{}", stderr: "" };
    },
  });
  await hCancel.emit("session_start");
  assert.equal(hCancel.isFooterMounted(), true);
  await hCancel.run("uninstall");
  assert.equal(hCancel.calls.some((c) => c.args.includes("--apply")), false);
  assert.equal(hCancel.isFooterMounted(), true);
  assert.equal(hCancel.getDisconnectCount(), 0);

  // (b) Confirm -> uninstalling mutex blocks reload, footer, session_start, and late render;
  //     failure guides /agent-hud uninstall or /agent-hud footer|below|above (NOT reload).
  let finishApply!: (r: ExecCliResult) => void;
  let started = false;
  let applyStarted!: () => void;
  const applyStartedP = new Promise<void>((r) => {
    applyStarted = () => {
      started = true;
      r();
    };
  });
  const hMutex = makeHarness({
    selectQueue: ["Unwire hosts only (Phase A)"],
    confirmQueue: [true],
    execCli: async (_bin, args) => {
      if (args.includes("--plan")) {
        return { exitCode: 0, stdout: JSON.stringify({ ok: true, hasUnfinishedJournal: false }), stderr: "" };
      }
      applyStarted();
      return await new Promise<ExecCliResult>((resolve) => {
        finishApply = resolve;
      });
    },
  });
  await hMutex.emit("session_start");
  const rendersBefore = hMutex.getRenderCount();
  const clientsBefore = hMutex.getClientCreated();
  const uninstallP = hMutex.run("uninstall");
  await Promise.race([applyStartedP, uninstallP]);
  assert.equal(started, true, "expected uninstall --apply to start");

  assert.equal(hMutex.isFooterMounted(), false, "surface must switch off before uninstall --apply");
  assert.ok(hMutex.getDisconnectCount() >= 1, "client must disconnect before uninstall --apply");

  // Trigger concurrent reload, footer, session_start, and resolve late render.
  await hMutex.run("reload");
  await hMutex.run("footer");
  await hMutex.emit("session_start");
  hMutex.resolvePendingRender({ ok: true, lines: ["late-frame"] });

  assert.equal(hMutex.isFooterMounted(), false, "concurrent commands must not remount during uninstall");
  assert.equal(hMutex.getClientCreated(), clientsBefore, "no new client during uninstall");
  assert.equal(hMutex.getRenderCount(), rendersBefore, "no new render during uninstall");

  finishApply({
    exitCode: 1,
    stdout: JSON.stringify({ ok: false, errorCode: "partial_failure", error: "claude failed" }),
    stderr: "",
  });
  await uninstallP;
  assert.equal(hMutex.isFooterMounted(), false, "surface remains off after uninstall finishes");
  const failMsg = hMutex.notifications.map((n) => n.msg).join("\n");
  assert.match(failMsg, /\/agent-hud uninstall/);
  assert.match(failMsg, /\/agent-hud footer/);
  assert.match(failMsg, /\/agent-hud below/);
  assert.match(failMsg, /\/agent-hud above/);
  assert.equal(/restore.*reload/i.test(failMsg), false, "must not mislead users to run /agent-hud reload");

  // (c) hasUnfinishedJournal === true -> displays runId, confirms purge twice, passes --expected-run-id.
  const runId = "deadbeef01234567";
  const planWithJournal = {
    ok: true,
    hasUnfinishedJournal: true,
    requiresConfirmPurge: true,
    journalSummary: {
      runId,
      request: { hosts: ["claude", "pi"], purgeCache: true, purgeAll: false },
    },
  };
  // Cancel second purge confirm -> zero apply.
  const hResCancel = makeHarness({
    cwd: "/ws/proj ",
    confirmQueue: [true, false],
    execCli: async () => ({ exitCode: 0, stdout: JSON.stringify(planWithJournal), stderr: "" }),
  });
  await hResCancel.run("uninstall");
  assert.equal(hResCancel.calls.some((c) => c.args.includes("--apply")), false);
  assert.ok(hResCancel.confirmPrompts[0]!.body?.includes(runId) || hResCancel.confirmPrompts[0]!.title.includes(runId));

  // Confirm both -> passes --resume --expected-run-id <runId> --confirm-purge --cwd <cwd> --json.
  const hResOk = makeHarness({
    cwd: "/ws/proj ",
    confirmQueue: [true, true],
    execCli: async (_bin, args) => {
      if (args.includes("--plan")) {
        return { exitCode: 0, stdout: JSON.stringify(planWithJournal), stderr: "" };
      }
      return { exitCode: 0, stdout: JSON.stringify({ ok: true, runId, resumed: true }), stderr: "" };
    },
  });
  await hResOk.run("uninstall");
  const resApply = hResOk.calls.find((c) => c.args.includes("--apply"));
  assert.ok(resApply, "expected resume --apply call");
  assert.ok(resApply.args.includes("--resume"));
  assert.ok(resApply.args.includes("--expected-run-id"));
  assert.equal(resApply.args[resApply.args.indexOf("--expected-run-id") + 1], runId);
  assert.ok(resApply.args.includes("--confirm-purge"));
  assert.ok(resApply.args.includes("--cwd") && resApply.args.includes("/ws/proj "));
  assert.ok(resApply.args.includes("--json"));

  // (d) Fatal resume error codes stop immediately with zero retries.
  for (const errCode of ["resume_run_id_mismatch", "resume_target_drift", "daemon_flush_unverified"]) {
    let applyCalls = 0;
    const hErr = makeHarness({
      confirmQueue: [true, true],
      execCli: async (_bin, args) => {
        if (args.includes("--plan")) {
          return { exitCode: 0, stdout: JSON.stringify(planWithJournal), stderr: "" };
        }
        applyCalls++;
        return { exitCode: errCode === "daemon_flush_unverified" ? 1 : 2, stdout: JSON.stringify({ ok: false, errorCode: errCode, error: errCode }), stderr: "" };
      },
    });
    await hErr.run("uninstall");
    assert.equal(applyCalls, 1, `must not retry on ${errCode}`);
    assert.ok(hErr.notifications.some((n) => n.msg.includes(errCode)));
  }
});

test("Pi /agent-hud degrades gracefully without hasUI or missing binary while preserving 6 legacy subcommands and 11 completions", async () => {
  // 11 completions exported from AGENT_HUD_SUBCOMMANDS.
  assert.equal(AGENT_HUD_SUBCOMMANDS.length, 11);
  const values = new Set(AGENT_HUD_SUBCOMMANDS.map((s) => s.value));
  for (const want of ["init", "config", "doctor", "uninstall", "sync", "footer", "below", "above", "off", "status", "reload"]) {
    assert.ok(values.has(want), `missing subcommand ${want}`);
  }

  // hasUI=false: no exceptions, never calls select, emits readable notify.
  const hNoUI = makeHarness({ mode: "print", hasUI: false });
  assert.ok(typeof hNoUI.getCommandDef()?.getArgumentCompletions === "function");
  assert.equal(hNoUI.getCommandDef().getArgumentCompletions("in").some((c: any) => c.value === "init"), true);
  await hNoUI.run("");
  await hNoUI.run("doctor");
  await hNoUI.run("init");
  assert.ok(hNoUI.notifications.length >= 3);
  assert.equal(hNoUI.calls.length, 0);

  // Missing binary: emits install guidance, no exceptions.
  const hNoBin = makeHarness({ binary: null });
  await hNoBin.run("init");
  await hNoBin.run("doctor");
  await hNoBin.run("sync");
  assert.ok(hNoBin.notifications.some((n) => /binary not found/i.test(n.msg)));
  assert.equal(hNoBin.calls.length, 0);

  // Interactive init, doctor --fix, sync, and 6 legacy subcommands.
  const hFull = makeHarness({
    selectQueue: ["detected — Auto-detected hosts"],
    confirmQueue: [true, true],
    execCli: async (_bin, args) => {
      if (args[0] === "init" && args[1] === "--detect") {
        return { exitCode: 0, stdout: JSON.stringify({ ok: true, hosts: [], binary: { needsInstall: false } }), stderr: "" };
      }
      if (args[0] === "doctor" && !args.includes("--fix")) {
        return { exitCode: 1, stdout: JSON.stringify({ ok: false, hosts: [] }), stderr: "" };
      }
      return { exitCode: 0, stdout: JSON.stringify({ ok: true }), stderr: "" };
    },
  });
  await hFull.emit("session_start");
  await hFull.run("init");
  await hFull.run("doctor");
  await hFull.run("sync");
  assert.ok(hFull.calls.some((c) => c.args[0] === "init" && c.args[1] === "--apply"));
  assert.ok(hFull.calls.some((c) => c.args[0] === "doctor" && c.args.includes("--fix")));
  assert.ok(hFull.calls.some((c) => c.args[0] === "sync"));

  // Legacy 6 subcommands.
  await hFull.run("below");
  assert.equal(hFull.isWidgetMounted(), true);
  await hFull.run("above");
  assert.equal(hFull.isWidgetMounted(), true);
  await hFull.run("footer");
  assert.equal(hFull.isFooterMounted(), true);
  await hFull.run("status");
  await hFull.run("reload");
  await hFull.run("off");
  assert.equal(hFull.isFooterMounted(), false);
});

test("Plan4 review: host theme override uses canonical backend theme names and defaultExecCli does not leak raw argv into stderr", async () => {
  const h = makeHarness({
    selectQueue: [
      "5. Scope & Overrides",
      "Set host theme override",
      "codex",
      undefined,
      "Cancel",
    ],
    execCli: async (_bin, args) => {
      if (args[1] === "inspect") {
        return { exitCode: 0, stdout: JSON.stringify({ ok: true, valid: true, rawSha256: "sha-1" }), stderr: "" };
      }
      // Force fallback list when themes command fails.
      return { exitCode: 1, stdout: "", stderr: "" };
    },
  });
  await h.run("config");
  const themePrompt = h.selectPrompts.find((p) => p.title.includes("Theme override for codex"));
  assert.ok(themePrompt, "expected theme override prompt");
  assert.ok(themePrompt.items.includes("catppuccin-mocha"), `missing catppuccin-mocha: ${themePrompt.items}`);
  assert.ok(themePrompt.items.includes("minimal-mono"), `missing minimal-mono: ${themePrompt.items}`);
  assert.equal(themePrompt.items.includes("catppuccin"), false, "must not list invalid theme 'catppuccin'");
  assert.equal(themePrompt.items.includes("minimal"), false, "must not list invalid theme 'minimal'");

  // defaultExecCli must NOT leak raw CLI args (err.message) into stderr when child exits non-zero with empty stderr.
  const secretArg = "--token=sk-supersecret99999";
  const res = await defaultExecCli(process.execPath, ["-e", "process.exit(2)", "--", secretArg]);
  assert.equal(res.exitCode, 2);
  assert.equal(res.stderr.includes(secretArg), false, `stderr leaked raw argv: ${res.stderr}`);
});

test("Pi /agent-hud config exposes cost.enabled tri-state true/false/inherit via set/unset", async () => {
  for (const tc of [
    { choice: "true", wantFlag: "--set", wantVal: "cost.enabled=true" },
    { choice: "false", wantFlag: "--set", wantVal: "cost.enabled=false" },
    { choice: "inherit", wantFlag: "--unset", wantVal: "cost.enabled" },
  ]) {
    const h = makeHarness({
      selectQueue: [
        "4. Pricing & Sync",
        "Cost tracking (cost.enabled)",
        tc.choice,
        "Apply",
      ],
      execCli: async (_bin, args) => {
        if (args[0] === "config" && args[1] === "inspect") {
          return { exitCode: 0, stdout: JSON.stringify({ ok: true, valid: true, rawSha256: "sha-cost" }), stderr: "" };
        }
        if (args[0] === "config" && args[1] === "apply") {
          return { exitCode: 0, stdout: JSON.stringify({ ok: true, newSha256: "sha-cost-2" }), stderr: "" };
        }
        return { exitCode: 0, stdout: "{}", stderr: "" };
      },
    });
    await h.run("config");
    const pricingPrompt = h.selectPrompts.find((p) => p.title === "Pricing & Sync");
    assert.ok(pricingPrompt, `expected Pricing & Sync prompt for ${tc.choice}`);
    assert.ok(
      pricingPrompt.items.includes("Cost tracking (cost.enabled)"),
      `Pricing & Sync menu missing cost.enabled item: ${JSON.stringify(pricingPrompt.items)}`,
    );
    const applyCall = h.calls.find((c) => c.args[0] === "config" && c.args[1] === "apply");
    assert.ok(applyCall, `expected config apply call for ${tc.choice}`);
    const flagIdx = applyCall.args.indexOf(tc.wantFlag);
    assert.ok(
      flagIdx >= 0 && applyCall.args[flagIdx + 1] === tc.wantVal,
      `choice=${tc.choice} expected ${tc.wantFlag} ${tc.wantVal}, got args=${JSON.stringify(applyCall.args)}`,
    );
  }
});
