import { accessSync, constants, statSync } from "node:fs";
import { homedir } from "node:os";
import { delimiter, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = dirname(fileURLToPath(import.meta.url));
const defaultPackageRoot = resolve(__dirname, "../..");

function isExecutableFile(filePath: string): boolean {
  try {
    const st = statSync(filePath);
    if (!st.isFile()) return false;
    if (process.platform === "win32") return true;
    accessSync(filePath, constants.X_OK);
    return true;
  } catch {
    return false;
  }
}

function isValidAbsDataDir(raw: string, platform: NodeJS.Platform): boolean {
  if (!raw || /[\x00-\x1f\x7f]/.test(raw)) return false;
  if (platform === "win32") {
    if (/^[A-Za-z]:[\\/]/.test(raw)) return true;
    const m = /^(?:\\\\|\/\/)([^\\/:*?"<>|]+)[\\/]([^\\/:*?"<>|]+)(?:[\\/].*)?$/.exec(raw);
    if (m && m[1] !== "." && m[1] !== ".." && m[2] !== "." && m[2] !== "..") {
      return true;
    }
    return false;
  }
  return raw.startsWith("/");
}

function stableDataDir(env: NodeJS.ProcessEnv, platform: NodeJS.Platform): string {
  const explicit = env.AGENT_HUD_DATA_DIR;
  if (explicit !== undefined && explicit !== "") {
    if (!isValidAbsDataDir(explicit, platform)) return "";
    return explicit;
  }
  const xdg = env.XDG_DATA_HOME?.trim();
  if (xdg) return join(xdg, "agent-hud");
  if (platform === "win32") {
    const local = env.LOCALAPPDATA?.trim();
    if (local) return join(local, "agent-hud", "data");
  }
  const home = env.HOME?.trim() || env.USERPROFILE?.trim() || (env === process.env ? homedir() : "");
  if (home) return join(home, ".local", "share", "agent-hud");
  return "";
}

/**
 * Resolves the native agent-hud binary path offline (zero network requests):
 *   1. AGENT_HUD_BIN env override
 *   2. Platform optionalDependencies package (@agent-hud/<platform>-<arch>/bin/agent-hud)
 *   3. Local checkout bin/agent-hud (git clone development fallback)
 *   4. Stable platform data directory bin/agent-hud
 *   5. System PATH
 */
export function resolveAgentHudBinary(
  env: NodeJS.ProcessEnv = process.env,
  pkgRoot: string = defaultPackageRoot,
  platform: NodeJS.Platform = process.platform,
  arch: string = process.arch,
): string | null {
  const binName = platform === "win32" ? "agent-hud.exe" : "agent-hud";

  const explicit = env.AGENT_HUD_BIN?.trim();
  if (explicit && isExecutableFile(explicit)) {
    return explicit;
  }

  const platformPkg = `${platform}-${arch}`;
  const candidates: string[] = [
    join(pkgRoot, "node_modules", "@agent-hud", platformPkg, "bin", binName),
    join(pkgRoot, "..", "@agent-hud", platformPkg, "bin", binName),
    join(pkgRoot, "bin", binName),
  ];

  const dataDir = stableDataDir(env, platform);
  if (dataDir) {
    candidates.push(join(dataDir, "bin", binName));
  }

  for (const cand of candidates) {
    if (isExecutableFile(cand)) {
      return cand;
    }
  }

  const pathEnv = env.PATH || env.Path || "";
  if (pathEnv) {
    for (const dir of pathEnv.split(delimiter)) {
      const trimmed = dir.trim();
      if (!trimmed) continue;
      const cand = join(trimmed, binName);
      if (isExecutableFile(cand)) {
        return cand;
      }
    }
  }

  return null;
}
