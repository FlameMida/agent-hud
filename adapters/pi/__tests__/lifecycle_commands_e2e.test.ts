import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, rmSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve, delimiter } from "node:path";
import { fileURLToPath } from "node:url";

import { defaultExecCli } from "../commands.ts";

const __dirname = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(__dirname, "../../..");

test("E2E: 14-variable isolated real binary wire -> doctor -> uninstall preserves trailing-space cwd verbatim", async () => {
  const root = mkdtempSync(join(tmpdir(), "ahe2e-"));
  try {
    const ext = process.platform === "win32" ? ".exe" : "";
    const builtBin = join(root, `agent-hud${ext}`);
    execFileSync("go", ["build", "-o", builtBin, "./cmd/agent-hud"], { cwd: repoRoot, stdio: "pipe" });

    // Create BOTH `ws` (no trailing space) and `ws ` (with trailing space).
    const wsNoSpace = join(root, "ws");
    const wsSpace = join(root, "ws ");
    mkdirSync(wsNoSpace, { recursive: true });
    mkdirSync(wsSpace, { recursive: true });
    const pkgManifest = JSON.stringify({ name: "agent-hud", pi: { extensions: ["adapters/pi/index.ts"] } });
    writeFileSync(join(wsNoSpace, "package.json"), pkgManifest);
    writeFileSync(join(wsSpace, "package.json"), pkgManifest);
    writeFileSync(join(wsSpace, ".agent-hud.jsonc"), JSON.stringify({ theme: { name: "nord" } }));

    // Full 14-variable isolation (no leakage to user's real HOME/XDG/host directories).
    const env: NodeJS.ProcessEnv = {
      HOME: root,
      XDG_CONFIG_HOME: join(root, "cfg"),
      XDG_CACHE_HOME: join(root, "cache"),
      XDG_DATA_HOME: join(root, "data"),
      CLAUDE_CONFIG_DIR: join(root, "claude"),
      ANTIGRAVITY_CLI_CONFIG_DIR: join(root, "agy-cli"),
      ANTIGRAVITY_HOOKS_PATH: join(root, "agy-cfg", "hooks.json"),
      ANTIGRAVITY_SKILLS_DIR: join(root, "agy-cfg", "skills"),
      CODEX_HOME: join(root, "codex"),
      PI_CODING_AGENT_DIR: join(root, "pi"),
      AGENT_HUD_SOCKET: join(root, "cache", "agent-hud", "daemon.sock"),
      AGENT_HUD_BIN: builtBin,
      AGENT_HUD_PACKAGE_DIR: "",
      PATH: `/usr/bin${delimiter}/bin`,
      PWD: "/stale/should-be-overridden",
    };

    // 1. config inspect with trailing-space cwd resolves wsSpace's .agent-hud.jsonc (not wsNoSpace).
    const cfgRes = await defaultExecCli(builtBin, ["config", "inspect", "--project", "--cwd", wsSpace, "--json"], { cwd: wsSpace, env });
    assert.equal(cfgRes.exitCode, 0, `config inspect failed: ${cfgRes.stderr} ${cfgRes.stdout}`);
    const cfgJson = JSON.parse(cfgRes.stdout);
    assert.equal(cfgJson.effectiveProfile?.theme?.name, "nord");

    // 2. Wire Pi using trailing-space path `ws ` (must preserve trailing space and never confuse with `ws`).
    const piSettingsPath = join(env.PI_CODING_AGENT_DIR!, "settings.json");
    mkdirSync(env.PI_CODING_AGENT_DIR!, { recursive: true });
    writeFileSync(piSettingsPath, JSON.stringify({ packages: ["npm:unrelated"] }));

    const wireRes = await defaultExecCli(builtBin, ["wire", "--host", "pi", "--package-dir", wsSpace], { cwd: wsSpace, env });
    assert.equal(wireRes.exitCode, 0, `wire pi failed: ${wireRes.stderr}`);
    const wiredDoc = JSON.parse(readFileSync(piSettingsPath, "utf8"));
    assert.ok(wiredDoc.packages.includes(wsSpace), `expected exact wsSpace entry, got ${JSON.stringify(wiredDoc.packages)}`);
    assert.equal(wiredDoc.packages.includes(wsNoSpace), false, `must not confuse wsSpace with wsNoSpace`);

    // 3. Doctor reports Pi wired cleanly and preserves exact trailing-space source (never wsNoSpace).
    const docRes = await defaultExecCli(builtBin, ["doctor", "--host", "pi", "--cwd", wsSpace, "--json"], { cwd: wsSpace, env });
    assert.equal(docRes.exitCode, 0, `doctor failed: ${docRes.stderr} ${docRes.stdout}`);
    const docJson = JSON.parse(docRes.stdout);
    const piHost = docJson.hosts?.find((h: any) => h.host === "pi");
    assert.ok(piHost?.wired, `expected pi wired: ${docRes.stdout}`);

    // 4. Uninstall --plan is read-only & detects workspace config in wsSpace; --apply --purge all succeeds.
    const planRes = await defaultExecCli(builtBin, ["uninstall", "--plan", "--purge", "all", "--cwd", wsSpace, "--json"], { cwd: wsSpace, env });
    assert.equal(planRes.exitCode, 0, `uninstall plan failed: ${planRes.stderr} ${planRes.stdout}`);
    const planJson = JSON.parse(planRes.stdout);
    assert.equal(planJson.requiresConfirmPurge, true);
    assert.ok(
      (planJson.manualFollowups ?? []).some((m: string) => m.includes("ws /.agent-hud.jsonc")),
      `expected trailing-space workspace config in manualFollowups: ${JSON.stringify(planJson.manualFollowups)}`,
    );

    const applyRes = await defaultExecCli(builtBin, ["uninstall", "--apply", "--hosts", "pi", "--purge-cache", "--confirm-purge", "--cwd", wsSpace, "--json"], { cwd: wsSpace, env });
    assert.equal(applyRes.exitCode, 0, `uninstall apply failed: ${applyRes.stderr} ${applyRes.stdout}`);
    const afterPi = JSON.parse(readFileSync(piSettingsPath, "utf8"));
    assert.ok(afterPi.packages.includes("npm:unrelated"), "unrelated Pi package must remain");
    assert.equal(afterPi.packages.includes(wsSpace), false, "wsSpace agent-hud entry must be unwired");
    assert.equal(existsSync(wsNoSpace), true, "wsNoSpace must be untouched");
    assert.equal(existsSync(wsSpace), true, "wsSpace must be untouched");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
