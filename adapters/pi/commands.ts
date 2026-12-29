import { execFile } from "node:child_process";

export interface ExecCliOptions {
  cwd?: string;
  env?: NodeJS.ProcessEnv;
  inheritEnv?: boolean;
  timeoutMs?: number;
}

export interface ExecCliResult {
  exitCode: number;
  stdout: string;
  stderr: string;
}

export type ExecCliFn = (
  binaryPath: string,
  args: string[],
  opts?: ExecCliOptions,
) => Promise<ExecCliResult>;

export interface SubcommandSpec {
  value: string;
  label: string;
  description: string;
}

export type LifecycleSurfaceMode = "footer" | "below" | "above" | "off";

export interface LifecycleCommandHooks {
  env: NodeJS.ProcessEnv;
  resolveBinary: () => string | null;
  execCli: ExecCliFn;
  getSurface: () => LifecycleSurfaceMode;
  setSurface: (mode: LifecycleSurfaceMode, ctx: any) => void;
  reloadHud: (ctx: any) => void;
  isUninstalling: () => boolean;
  beginUninstall: (ctx: any) => boolean;
  endUninstall: () => void;
}

export const AGENT_HUD_SUBCOMMANDS: readonly SubcommandSpec[] = [
  { value: "init", label: "init", description: "Initialize binary, config, and host integrations" },
  { value: "config", label: "config", description: "Configure preset, theme, layout, language, sync, and overrides" },
  { value: "doctor", label: "doctor", description: "Diagnose environment and optionally repair issues" },
  { value: "sync", label: "sync", description: "Sync pricing catalog and quota snapshots" },
  { value: "uninstall", label: "uninstall", description: "Safely unwire hosts and optionally purge data" },
  { value: "footer", label: "footer", description: "Render HUD in the footer area" },
  { value: "below", label: "below", description: "Render HUD below the editor" },
  { value: "above", label: "above", description: "Render HUD above the editor" },
  { value: "off", label: "off", description: "Hide HUD and disconnect daemon" },
  { value: "status", label: "status", description: "Show current HUD and daemon status" },
  { value: "reload", label: "reload", description: "Reload binary and reconnect daemon" },
];

export const AGENT_HUD_USAGE =
  "Usage: /agent-hud <init|config|doctor|uninstall|sync|footer|below|above|off|status|reload>";

const MISSING_BINARY_MSG =
  "agent-hud: binary not found — install agent-hud to ~/.local/share/agent-hud/bin/agent-hud or PATH, then run /agent-hud reload";

const DEFAULT_CLI_TIMEOUT_MS = 15_000;
const DEFAULT_MAX_BUFFER = 4 * 1024 * 1024;
const CWD_ALLOWED_CONFIG_SUBS = new Set(["inspect", "apply", "preview", "undo", "reset"]);
const CWD_ALLOWED_ROOT_SUBS = new Set(["init", "doctor", "sync", "uninstall"]);
const FALLBACK_THEMES = ["default", "tokyo-night", "catppuccin-mocha", "nord", "minimal-mono", "capsule"];
const LOCALES = ["auto", "en", "zh-CN", "zh-TW", "ja", "ko"];

export function getAgentHudArgumentCompletions(prefix: string): SubcommandSpec[] {
  const needle = (prefix ?? "").trim().toLowerCase();
  if (!needle) return [...AGENT_HUD_SUBCOMMANDS];
  return AGENT_HUD_SUBCOMMANDS.filter((item) => item.value.startsWith(needle));
}

export function defaultExecCli(
  binaryPath: string,
  args: string[],
  opts?: ExecCliOptions,
): Promise<ExecCliResult> {
  return new Promise((resolve) => {
    const childEnv: NodeJS.ProcessEnv =
      opts?.inheritEnv === false ? { ...opts?.env } : { ...process.env, ...opts?.env };
    const hasCwd = typeof opts?.cwd === "string" && opts.cwd.length > 0;
    if (hasCwd) {
      // Preserve trailing spaces verbatim; never trim opts.cwd.
      childEnv.PWD = opts!.cwd;
    }
    execFile(
      binaryPath,
      args,
      {
        cwd: hasCwd ? opts!.cwd : undefined,
        env: childEnv,
        timeout: opts?.timeoutMs ?? DEFAULT_CLI_TIMEOUT_MS,
        maxBuffer: DEFAULT_MAX_BUFFER,
        windowsHide: true,
        encoding: "utf8",
      },
      (err, stdout, stderr) => {
        if (!err) {
          resolve({ exitCode: 0, stdout: String(stdout ?? ""), stderr: String(stderr ?? "") });
          return;
        }
        const rawCode = (err as any).code;
        const code = typeof rawCode === "number" ? rawCode : 1;
        // Never fall back to err.message because Node's execFile error includes the full binary path and raw CLI args.
        const rawStderr = String(stderr ?? "");
        const safeStderr =
          rawStderr !== ""
            ? rawStderr
            : typeof rawCode === "string" && rawCode !== ""
              ? `spawn failed (${rawCode})`
              : "";
        resolve({
          exitCode: code,
          stdout: String(stdout ?? ""),
          stderr: safeStderr,
        });
      },
    );
  });
}

function supportsCwdFlag(baseArgs: readonly string[]): boolean {
  const cmd = baseArgs[0] ?? "";
  if (CWD_ALLOWED_ROOT_SUBS.has(cmd)) return true;
  if (cmd === "config") {
    return CWD_ALLOWED_CONFIG_SUBS.has(baseArgs[1] ?? "");
  }
  return false;
}

function hasInteractiveUI(ctx: any): boolean {
  return Boolean(
    ctx &&
      ctx.hasUI === true &&
      ctx.mode !== "print" &&
      ctx.ui &&
      typeof ctx.ui.select === "function",
  );
}

function notify(ctx: any, msg: string, level: "info" | "warning" | "error" = "info"): void {
  ctx?.ui?.notify?.(msg, level);
}

async function confirmDialog(ctx: any, title: string, body: string): Promise<boolean> {
  if (typeof ctx?.ui?.confirm !== "function") return false;
  return (await ctx.ui.confirm(title, body)) === true;
}

async function selectDialog(ctx: any, title: string, items: string[]): Promise<string | undefined> {
  if (typeof ctx?.ui?.select !== "function") return undefined;
  return await ctx.ui.select(title, items);
}

async function inputDialog(ctx: any, title: string, placeholder?: string): Promise<string | undefined> {
  if (typeof ctx?.ui?.input !== "function") return undefined;
  return await ctx.ui.input(title, placeholder);
}

interface JsonCliOutcome {
  res: ExecCliResult;
  data: any;
  parseError?: string;
}

async function runJsonCli(
  hooks: LifecycleCommandHooks,
  bin: string,
  baseArgs: string[],
  ctx: any,
): Promise<JsonCliOutcome> {
  const cwd = typeof ctx?.cwd === "string" && ctx.cwd.length > 0 ? ctx.cwd : undefined;
  const args = [...baseArgs];
  if (cwd !== undefined && supportsCwdFlag(baseArgs)) {
    args.push("--cwd", cwd);
  }
  if (!args.includes("--json")) {
    args.push("--json");
  }
  const childEnv: NodeJS.ProcessEnv = { ...hooks.env };
  if (cwd !== undefined) {
    childEnv.PWD = cwd;
  }
  const res = await hooks.execCli(bin, args, { cwd, env: childEnv });
  const trimmed = res.stdout.trim();
  if (!trimmed) {
    return { res, data: null };
  }
  try {
    return { res, data: JSON.parse(trimmed) };
  } catch (err: any) {
    return { res, data: null, parseError: err?.message ?? "invalid JSON output" };
  }
}

function requireBinary(hooks: LifecycleCommandHooks, ctx: any): string | null {
  const bin = hooks.resolveBinary();
  if (!bin) {
    notify(ctx, MISSING_BINARY_MSG, "warning");
    return null;
  }
  return bin;
}

async function loadThemeNames(hooks: LifecycleCommandHooks, bin: string, ctx: any): Promise<string[]> {
  // `config themes` does NOT accept --cwd (enforced by supportsCwdFlag).
  const tOut = await runJsonCli(hooks, bin, ["config", "themes"], ctx);
  if (tOut.res.exitCode === 0 && Array.isArray(tOut.data?.themes) && tOut.data.themes.length > 0) {
    const names = tOut.data.themes
      .map((t: any) => (typeof t === "string" ? t : String(t?.name ?? "")))
      .filter(Boolean);
    if (names.length > 0) return names;
  }
  return [...FALLBACK_THEMES];
}

function formatPurgeSummary(jReq: any): string {
  if (!jReq) return "none (Phase A only)";
  if (jReq.purgeAll) return "all (cache, pi-package, config, data_residuals, binary)";
  const parts: string[] = [];
  if (jReq.purgeCache) parts.push("cache");
  if (jReq.purgePiPackage) parts.push("pi-package");
  if (jReq.purgeConfig) parts.push("config");
  if (jReq.purgeBinary) parts.push("binary");
  return parts.length > 0 ? parts.join(", ") : "none (Phase A only)";
}

async function handleInit(hooks: LifecycleCommandHooks, ctx: any): Promise<void> {
  if (!hasInteractiveUI(ctx)) {
    notify(ctx, "Run /agent-hud init in an interactive TUI, or use CLI: agent-hud init --detect --json");
    return;
  }
  const bin = requireBinary(hooks, ctx);
  if (!bin) return;

  const detect = await runJsonCli(hooks, bin, ["init", "--detect"], ctx);
  if (detect.res.exitCode !== 0 || !detect.data) {
    notify(ctx, `agent-hud init --detect failed: ${detect.data?.error ?? detect.res.stderr}`, "error");
    return;
  }

  const hostChoice = await selectDialog(ctx, "Select target hosts for initialization", [
    "detected — Auto-detected hosts",
    "all — All four hosts (claude, agy, pi, codex)",
    "pi — Pi only",
    "none — Skip host wiring",
  ]);
  if (!hostChoice) return;
  const hostSelector = hostChoice.split(" ")[0] ?? "detected";

  const hosts: any[] = Array.isArray(detect.data.hosts) ? detect.data.hosts : [];
  const foreignTargets = hosts
    .filter((h) => {
      if (!h?.foreignOwner) return false;
      if (hostSelector === "all") return true;
      if (hostSelector === "pi") return h.host === "pi";
      return false;
    })
    .map((h) => String(h.host));

  let replaceHosts: string[] = [];
  if (foreignTargets.length > 0) {
    const okReplace = await confirmDialog(
      ctx,
      "Replace existing third-party statusLine?",
      `Foreign configuration detected on: ${foreignTargets.join(", ")}. Confirm replacing them?`,
    );
    if (!okReplace) return;
    replaceHosts = foreignTargets;
  }

  const okApply = await confirmDialog(
    ctx,
    "Apply agent-hud initialization?",
    `Target hosts: ${hostSelector}${detect.data.binary?.needsInstall ? " (will also install stable binary)" : ""}.`,
  );
  if (!okApply) return;

  const applyArgs = ["init", "--apply", "--hosts", hostSelector];
  if (replaceHosts.length > 0) {
    applyArgs.push("--replace-hosts", replaceHosts.join(","));
  }
  const apply = await runJsonCli(hooks, bin, applyArgs, ctx);
  if (apply.res.exitCode === 0 && apply.data?.ok) {
    const guidance = apply.data.binary?.pathGuidance ? ` | PATH: ${apply.data.binary.pathGuidance}` : "";
    notify(ctx, `agent-hud init completed.${guidance}`, "info");
    if (hooks.getSurface() !== "off") {
      hooks.reloadHud(ctx);
    }
    return;
  }
  notify(
    ctx,
    `agent-hud init failed (${apply.data?.errorCode ?? apply.res.exitCode}): ${apply.data?.error ?? apply.res.stderr}`,
    "error",
  );
}

async function handleConfig(hooks: LifecycleCommandHooks, ctx: any): Promise<void> {
  if (!hasInteractiveUI(ctx)) {
    notify(ctx, "Run /agent-hud config in an interactive TUI, or use CLI: agent-hud config inspect --json");
    return;
  }
  const bin = requireBinary(hooks, ctx);
  if (!bin) return;

  let projectScope = false;
  const pendingSet: Record<string, string> = {};
  const pendingUnset = new Set<string>();

  const inspectCurrent = async (): Promise<string | null> => {
    const base = projectScope ? ["config", "inspect", "--project"] : ["config", "inspect"];
    const out = await runJsonCli(hooks, bin, base, ctx);
    if (out.res.exitCode !== 0 || !out.data) {
      notify(ctx, `agent-hud config inspect failed: ${out.data?.error ?? out.res.stderr}`, "error");
      return null;
    }
    return String(out.data.rawSha256 ?? "");
  };

  let sha = await inspectCurrent();
  if (sha === null) return;

  while (true) {
    const pendingCount = Object.keys(pendingSet).length + pendingUnset.size;
    const scopeLabel = projectScope ? "project" : "global";
    const title = `agent-hud config (${scopeLabel}${pendingCount > 0 ? `, ${pendingCount} pending` : ""})`;
    const choice = await selectDialog(ctx, title, [
      "1. Preset & Theme",
      "2. Layout & Spacing",
      "3. Language & Metrics",
      "4. Pricing & Sync",
      "5. Scope & Overrides",
      "Preview",
      "Apply",
      "Cancel",
    ]);
    if (!choice || choice === "Cancel") {
      return;
    }

    if (choice === "1. Preset & Theme") {
      const sub = await selectDialog(ctx, "Preset & Theme", ["Preset", "Theme", "Icons"]);
      if (sub === "Preset") {
        const val = await selectDialog(ctx, "Select preset", ["full", "compact", "minimal", "zen"]);
        if (val) {
          pendingSet.preset = val;
          pendingUnset.delete("preset");
        }
      } else if (sub === "Theme") {
        const names = await loadThemeNames(hooks, bin, ctx);
        const val = await selectDialog(ctx, "Select theme", names);
        if (val) {
          pendingSet["theme.name"] = val;
          pendingUnset.delete("theme.name");
        }
      } else if (sub === "Icons") {
        const val = await selectDialog(ctx, "Select icons", ["unicode", "nerd", "ascii"]);
        if (val) {
          pendingSet["theme.icons"] = val;
          pendingUnset.delete("theme.icons");
        }
      }
      continue;
    }

    if (choice === "2. Layout & Spacing") {
      const sub = await selectDialog(ctx, "Layout & Spacing", ["Path style", "Padding left", "Padding right", "Row gap"]);
      if (sub === "Path style") {
        const val = await selectDialog(ctx, "Select path style", ["basename", "tail", "fish", "full"]);
        if (val) {
          pendingSet["layout.path.style"] = val;
          pendingUnset.delete("layout.path.style");
        }
      } else if (sub === "Padding left" || sub === "Padding right" || sub === "Row gap") {
        const key =
          sub === "Padding left" ? "layout.paddingLeft" : sub === "Padding right" ? "layout.paddingRight" : "layout.rowGap";
        const val = await inputDialog(ctx, `Enter ${sub} (integer)`, "0");
        if (val !== undefined && val.trim() !== "") {
          pendingSet[key] = val.trim();
          pendingUnset.delete(key);
        }
      }
      continue;
    }

    if (choice === "3. Language & Metrics") {
      const sub = await selectDialog(ctx, "Language & Metrics", [
        "CLI locale",
        "HUD locale",
        "Value format",
        "Bar style",
        "Currency",
      ]);
      if (sub === "CLI locale") {
        const val = await selectDialog(ctx, "Select CLI locale", LOCALES);
        if (val) {
          pendingSet.locale = val;
          pendingUnset.delete("locale");
        }
      } else if (sub === "HUD locale") {
        const val = await selectDialog(ctx, "Select HUD locale", LOCALES);
        if (val) {
          pendingSet.hudLocale = val;
          pendingUnset.delete("hudLocale");
        }
      } else if (sub === "Value format") {
        const val = await selectDialog(ctx, "Select value format", ["percent", "fraction", "both", "none"]);
        if (val) {
          pendingSet["metrics.default.valueFormat"] = val;
          pendingUnset.delete("metrics.default.valueFormat");
        }
      } else if (sub === "Bar style") {
        const val = await selectDialog(ctx, "Select bar style", ["none", "bar", "blocks", "squares"]);
        if (val) {
          pendingSet["metrics.default.barStyle"] = val;
          pendingUnset.delete("metrics.default.barStyle");
        }
      } else if (sub === "Currency") {
        const val = await selectDialog(ctx, "Select currency", ["$", "¥", "both"]);
        if (val) {
          pendingSet["cost.currency"] = val;
          pendingUnset.delete("cost.currency");
        }
      }
      continue;
    }

    if (choice === "4. Pricing & Sync") {
      const sub = await selectDialog(ctx, "Pricing & Sync", [
        "Cost tracking (cost.enabled)",
        "Pricing auto-refresh",
        "Agy quota auto-sync",
        "Offline mode",
      ]);
      if (sub === "Cost tracking (cost.enabled)") {
        const val = await selectDialog(ctx, "Cost tracking (cost.enabled)", ["true", "false", "inherit"]);
        if (val === "true" || val === "false") {
          pendingSet["cost.enabled"] = val;
          pendingUnset.delete("cost.enabled");
        } else if (val === "inherit") {
          delete pendingSet["cost.enabled"];
          pendingUnset.add("cost.enabled");
        }
      } else if (sub) {
        const val = await selectDialog(ctx, sub, ["true", "false"]);
        if (val) {
          const key =
            sub === "Pricing auto-refresh"
              ? "pricing.autoRefresh"
              : sub === "Agy quota auto-sync"
                ? "quota.agyAutoSync"
                : "behavior.offline";
          pendingSet[key] = val;
          pendingUnset.delete(key);
        }
      }
      continue;
    }

    if (choice === "5. Scope & Overrides") {
      const sub = await selectDialog(ctx, "Scope & Overrides", [
        `Switch scope (currently ${scopeLabel})`,
        "Set host theme override",
        "Unset host theme override",
        "Undo last change",
        "Reset to defaults",
      ]);
      if (sub?.startsWith("Switch scope")) {
        projectScope = !projectScope;
        for (const k of Object.keys(pendingSet)) delete pendingSet[k];
        pendingUnset.clear();
        const nextSha = await inspectCurrent();
        if (nextSha === null) {
          projectScope = !projectScope;
        } else {
          sha = nextSha;
        }
      } else if (sub === "Set host theme override") {
        const host = await selectDialog(ctx, "Select host", ["claude", "agy", "pi", "codex"]);
        if (host) {
          const names = await loadThemeNames(hooks, bin, ctx);
          const theme = await selectDialog(ctx, `Theme override for ${host}`, names);
          if (theme) {
            const key = `hostOverrides.${host}.theme.name`;
            pendingSet[key] = theme;
            pendingUnset.delete(key);
          }
        }
      } else if (sub === "Unset host theme override") {
        const host = await selectDialog(ctx, "Select host", ["claude", "agy", "pi", "codex"]);
        if (host) {
          const key = `hostOverrides.${host}.theme.name`;
          delete pendingSet[key];
          pendingUnset.add(key);
        }
      } else if (sub === "Undo last change") {
        if (await confirmDialog(ctx, "Undo configuration?", `Restore previous ${scopeLabel} config backup?`)) {
          const base = projectScope ? ["config", "undo", "--project"] : ["config", "undo"];
          const u = await runJsonCli(hooks, bin, base, ctx);
          if (u.res.exitCode === 0 && u.data?.ok) {
            notify(ctx, "Configuration restored from undo backup.");
            if (hooks.getSurface() !== "off") hooks.reloadHud(ctx);
            return;
          }
          notify(ctx, `Undo failed: ${u.data?.error ?? u.res.stderr}`, "error");
        }
      } else if (sub === "Reset to defaults") {
        if (await confirmDialog(ctx, "Reset configuration?", `Reset ${scopeLabel} config to defaults?`)) {
          const base = projectScope ? ["config", "reset", "--project"] : ["config", "reset"];
          const r = await runJsonCli(hooks, bin, base, ctx);
          if (r.res.exitCode === 0 && r.data?.ok) {
            notify(ctx, "Configuration reset to defaults.");
            if (hooks.getSurface() !== "off") hooks.reloadHud(ctx);
            return;
          }
          notify(ctx, `Reset failed: ${r.data?.error ?? r.res.stderr}`, "error");
        }
      }
      continue;
    }

    const setArgs: string[] = [];
    for (const k of Object.keys(pendingSet).sort()) {
      setArgs.push("--set", `${k}=${pendingSet[k]}`);
    }
    const unsetArgs: string[] = [];
    for (const k of Array.from(pendingUnset).sort()) {
      unsetArgs.push("--unset", k);
    }

    if (choice === "Preview") {
      const pArgs = [
        "config",
        "preview",
        ...(projectScope ? ["--project"] : []),
        "--host",
        "pi",
        "--format",
        "ansi",
        ...setArgs,
        ...unsetArgs,
      ];
      const p = await runJsonCli(hooks, bin, pArgs, ctx);
      if (p.res.exitCode === 0 && p.data?.ok) {
        const lines: string[] = Array.isArray(p.data.plainLines) ? p.data.plainLines : [];
        notify(ctx, lines.length > 0 ? `Preview:\n${lines.join("\n")}` : "Preview: (empty frame)");
      } else {
        notify(ctx, `Preview failed: ${p.data?.error ?? p.res.stderr}`, "error");
      }
      continue;
    }

    if (choice === "Apply") {
      if (setArgs.length === 0 && unsetArgs.length === 0) {
        notify(ctx, "No pending configuration changes.");
        continue;
      }
      const aArgs = [
        "config",
        "apply",
        ...(projectScope ? ["--project"] : []),
        "--expected-sha256",
        sha,
        ...setArgs,
        ...unsetArgs,
      ];
      const a = await runJsonCli(hooks, bin, aArgs, ctx);
      if (a.res.exitCode === 0 && a.data?.ok) {
        notify(ctx, "agent-hud configuration updated.");
        if (hooks.getSurface() !== "off") {
          hooks.reloadHud(ctx);
        }
        return;
      }
      if (a.data?.errorCode === "config_conflict") {
        // NEVER auto-resubmit on conflict; re-inspect and require explicit user re-confirmation.
        const refreshed = await inspectCurrent();
        if (refreshed !== null) {
          sha = refreshed;
        }
        notify(
          ctx,
          "Configuration conflict detected: file changed on disk. Refreshed latest state; review and select Apply again to confirm.",
          "warning",
        );
        continue;
      }
      notify(ctx, `Apply failed (${a.data?.errorCode ?? a.res.exitCode}): ${a.data?.error ?? a.res.stderr}`, "error");
    }
  }
}

async function handleDoctor(hooks: LifecycleCommandHooks, ctx: any): Promise<void> {
  if (!hasInteractiveUI(ctx)) {
    notify(ctx, "Run /agent-hud doctor in an interactive TUI, or use CLI: agent-hud doctor --json");
    return;
  }
  const bin = requireBinary(hooks, ctx);
  if (!bin) return;

  const doc = await runJsonCli(hooks, bin, ["doctor"], ctx);
  if (!doc.data) {
    notify(ctx, `agent-hud doctor failed: ${doc.res.stderr}`, "error");
    return;
  }
  const ok = Boolean(doc.data.ok);
  const guidance = doc.data.binary?.pathGuidance ? ` | PATH: ${doc.data.binary.pathGuidance}` : "";
  notify(ctx, `agent-hud doctor: ${ok ? "OK" : "issues detected"}${guidance}`, ok ? "info" : "warning");

  if (!ok) {
    const fix = await confirmDialog(ctx, "Run doctor --fix?", "Attempt safe automatic repairs?");
    if (!fix) return;
    const rep = await runJsonCli(hooks, bin, ["doctor", "--fix"], ctx);
    let summary = "completed";
    if (rep.res.exitCode !== 0) {
      const actions: any[] = Array.isArray(rep.data?.actions) ? rep.data.actions : [];
      const failed = actions
        .filter((a) => a?.status === "failed")
        .map((a) => `${a.id ?? "action"}: ${a.message ?? "failed"}`);
      summary =
        failed.length > 0
          ? failed.join("; ")
          : rep.data?.error ?? (rep.res.stderr || `exit code ${rep.res.exitCode}`);
    }
    notify(ctx, `agent-hud doctor --fix: ${summary}`, rep.res.exitCode === 0 ? "info" : "warning");
    if (hooks.getSurface() !== "off") {
      hooks.reloadHud(ctx);
    }
  }
}

async function handleSync(hooks: LifecycleCommandHooks, ctx: any): Promise<void> {
  const bin = requireBinary(hooks, ctx);
  if (!bin) return;

  const out = await runJsonCli(hooks, bin, ["sync"], ctx);
  if (out.res.exitCode === 0) {
    notify(ctx, "agent-hud sync completed.");
    if (hooks.getSurface() !== "off") {
      hooks.reloadHud(ctx);
    }
    return;
  }
  const syncParts: string[] = [];
  if (out.data?.pricing?.status === "failed") {
    syncParts.push(`pricing=${out.data.pricing.error || out.data.pricing.reason || "failed"}`);
  }
  if (out.data?.quota?.status === "failed") {
    syncParts.push(`quota=${out.data.quota.error || out.data.quota.reason || "failed"}`);
  }
  const syncDetail =
    syncParts.length > 0
      ? syncParts.join(", ")
      : out.data?.error ?? (out.res.stderr || `exit code ${out.res.exitCode}`);
  notify(
    ctx,
    `agent-hud sync failed (${out.data?.errorCode ?? out.res.exitCode}): ${syncDetail}`,
    "warning",
  );
}

async function handleUninstall(hooks: LifecycleCommandHooks, ctx: any): Promise<void> {
  if (!hasInteractiveUI(ctx)) {
    notify(ctx, "Run /agent-hud uninstall in an interactive TUI, or use CLI: agent-hud uninstall --plan --json");
    return;
  }
  if (hooks.isUninstalling()) {
    notify(ctx, "agent-hud uninstall is already in progress.", "warning");
    return;
  }
  const bin = requireBinary(hooks, ctx);
  if (!bin) return;

  const planOut = await runJsonCli(hooks, bin, ["uninstall", "--plan"], ctx);
  if (planOut.res.exitCode !== 0 || !planOut.data) {
    notify(ctx, `agent-hud uninstall --plan failed: ${planOut.data?.error ?? planOut.res.stderr}`, "error");
    return;
  }
  const plan = planOut.data;

  const executeWithGuard = async (applyArgs: string[]): Promise<void> => {
    if (!hooks.beginUninstall(ctx)) {
      notify(ctx, "agent-hud uninstall is already in progress.", "warning");
      return;
    }
    try {
      const res = await runJsonCli(hooks, bin, applyArgs, ctx);
      if (res.res.exitCode === 0 && res.data?.ok) {
        const notes: string[] = Array.isArray(res.data.manualFollowups) ? res.data.manualFollowups : [];
        const suffix = notes.length > 0 ? `\n${notes.join("\n")}` : "";
        notify(ctx, `agent-hud uninstall completed. HUD is now off.${suffix}`, "info");
        return;
      }
      const errCode = String(res.data?.errorCode ?? "");
      let detail = String(res.data?.error ?? res.res.stderr ?? "unknown error");
      if (errCode === "resume_run_id_mismatch") {
        detail = "resume_run_id_mismatch: unfinished journal runId changed concurrently; stopped without modifying files.";
      } else if (errCode === "resume_target_drift") {
        detail = "resume_target_drift: target paths changed since the journal was created; restore the original environment before retrying.";
      } else if (errCode === "daemon_flush_unverified") {
        detail = "daemon_flush_unverified: prior daemon instance flush receipt could not be verified; Phase B was blocked to protect data.";
      } else if (errCode) {
        detail = `${errCode}: ${detail}`;
      }
      notify(
        ctx,
        `agent-hud uninstall stopped: ${detail}\nHUD remains off. Run /agent-hud uninstall again to resume, or restore display with /agent-hud footer, /agent-hud below, or /agent-hud above.`,
        "error",
      );
    } finally {
      hooks.endUninstall();
    }
  };

  if (plan.hasUnfinishedJournal === true) {
    const summary = plan.journalSummary ?? {};
    const runId = String(summary.runId ?? "").trim();
    const jReq = summary.request ?? {};
    const hostsList = Array.isArray(jReq.hosts) ? jReq.hosts.join(", ") : "all";
    const purgeDesc = formatPurgeSummary(jReq);
    if (!runId) {
      notify(ctx, "Unfinished uninstall journal is missing runId; inspect manually via CLI.", "error");
      return;
    }
    const okResume = await confirmDialog(
      ctx,
      "Resume unfinished uninstall?",
      `Found unfinished uninstall journal runId=${runId}\nHosts: ${hostsList}\nPurge: ${purgeDesc}`,
    );
    if (!okResume) return;

    const hasPurge = Boolean(
      jReq.purgeAll ||
        jReq.purgeCache ||
        jReq.purgeConfig ||
        jReq.purgePiPackage ||
        jReq.purgeBinary ||
        plan.requiresConfirmPurge,
    );
    if (hasPurge) {
      const okPurge = await confirmDialog(
        ctx,
        "Confirm irreversible purge on resume?",
        `Resuming runId=${runId} will permanently delete whitelisted files (${purgeDesc}). Continue?`,
      );
      if (!okPurge) return;
    }
    const applyArgs = ["uninstall", "--apply", "--resume", "--expected-run-id", runId];
    if (hasPurge) applyArgs.push("--confirm-purge");
    await executeWithGuard(applyArgs);
    return;
  }

  const scope = await selectDialog(ctx, "Choose uninstall scope", [
    "Unwire hosts only (Phase A)",
    "Unwire hosts + purge cache",
    "Unwire hosts + purge cache & config",
    "Unwire hosts + purge all",
    "Cancel",
  ]);
  if (!scope || scope === "Cancel") return;

  let purgeFlags: string[] = [];
  if (scope === "Unwire hosts + purge cache") purgeFlags = ["--purge-cache"];
  else if (scope === "Unwire hosts + purge cache & config") purgeFlags = ["--purge-cache", "--purge-config"];
  else if (scope === "Unwire hosts + purge all") purgeFlags = ["--purge", "all"];

  if (purgeFlags.length > 0) {
    const okPurge = await confirmDialog(
      ctx,
      "Confirm irreversible purge?",
      `This will unwire hosts and permanently delete whitelisted data (${purgeFlags.join(" ")}). Continue?`,
    );
    if (!okPurge) return;
  } else {
    const okUnwire = await confirmDialog(
      ctx,
      "Confirm uninstall?",
      "Unwire agent-hud from detected host configurations (Phase A, reversible)?",
    );
    if (!okUnwire) return;
  }

  const applyArgs = ["uninstall", "--apply", ...purgeFlags];
  if (purgeFlags.length > 0) applyArgs.push("--confirm-purge");
  await executeWithGuard(applyArgs);
}

export function createLifecycleCommandHandler(
  hooks: LifecycleCommandHooks,
): (subcommand: string, ctx: any) => Promise<void> {
  const dispatch = async (sub: string, ctx: any): Promise<void> => {
    if (hooks.isUninstalling()) {
      notify(ctx, "agent-hud uninstall is in progress; please wait until it finishes.", "warning");
      return;
    }
    switch (sub) {
      case "init":
        await handleInit(hooks, ctx);
        return;
      case "config":
        await handleConfig(hooks, ctx);
        return;
      case "doctor":
        await handleDoctor(hooks, ctx);
        return;
      case "sync":
        await handleSync(hooks, ctx);
        return;
      case "uninstall":
        await handleUninstall(hooks, ctx);
        return;
      case "footer":
      case "below":
      case "above":
      case "off":
        hooks.setSurface(sub, ctx);
        return;
      case "reload":
        hooks.reloadHud(ctx);
        notify(ctx, "agent-hud reloaded", "info");
        return;
      default:
        notify(ctx, AGENT_HUD_USAGE, "info");
    }
  };

  return async (subcommand: string, ctx: any): Promise<void> => {
    const sub = (subcommand ?? "").trim().toLowerCase();
    if (sub === "") {
      if (!hasInteractiveUI(ctx)) {
        notify(ctx, AGENT_HUD_USAGE, "info");
        return;
      }
      const picked = await selectDialog(ctx, "agent-hud", [
        "init — Initialize integrations",
        "config — Configure HUD",
        "doctor — Diagnose & repair",
        "sync — Sync pricing & quota",
        "uninstall — Safely uninstall",
        "reload — Reload HUD",
        "footer — Surface: footer",
        "below — Surface: below editor",
        "above — Surface: above editor",
        "off — Hide HUD",
      ]);
      if (!picked) return;
      await dispatch(picked.split(" ")[0] ?? "", ctx);
      return;
    }
    await dispatch(sub, ctx);
  };
}
