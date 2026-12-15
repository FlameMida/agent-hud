import test from "node:test";
import assert from "node:assert/strict";
import { writeFileSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { registerHooks } from "node:module";
import { pathToFileURL, fileURLToPath } from "node:url";
import { readFileSync } from "node:fs";

// The Pi extension entry point (adapters/pi/index.ts) imports the host's TUI helpers
// by bare package name. Those packages are never installed in this repo; Pi resolves
// them at runtime through its extension loader, which maps a fixed set of package
// names (the "alias table") onto the host's own bundled modules.
//
// Both maintained Pi forks keep a compatibility alias for the legacy
// "@mariozechner/pi-tui" name, which is why the entry point may import it by that
// name. This contract is otherwise implicit and untested, so a Pi release that drops
// the alias would silently break the extension at load time ("Failed to load
// extension"). These tests make the contract explicit.
//
// Alias tables below mirror the pi-tui / pi-coding-agent entries of each fork's
// dist/core/extensions/loader.js getAliases() + virtual-modules.js at the pinned
// versions; update them together with the peerDependencies in package.json.
const PI_FORKS = {
  "legacy @mariozechner/pi-coding-agent@0.73.1": [
    "@mariozechner/pi-coding-agent",
    "@mariozechner/pi-tui",
  ],
  "current @earendil-works/pi-coding-agent@1.8.0": [
    "@earendil-works/pi-coding-agent",
    "@earendil-works/pi-tui",
    // Back-compat aliases for extensions written against the legacy package names.
    "@mariozechner/pi-coding-agent",
    "@mariozechner/pi-tui",
  ],
} as const;

const ENTRY_URL = new URL("../index.ts", import.meta.url).href;

// Distinguishes cached-module loads: Node keys the ESM cache by URL including the
// query string, so each fork's import goes through the resolve hook for real.
let loadCounter = 0;

/**
 * Loads the real entry point while resolving bare host imports exactly like Pi's
 * loader alias table: any specifier present in `aliases` maps to a stub host module;
 * anything else falls through to Node's default resolution (so a new unaliased
 * runtime import in the entry point fails loudly instead of being papered over).
 */
async function loadEntryWithAliases(aliases: readonly string[]): Promise<Record<string, unknown>> {
  const dir = mkdtempSync(join(tmpdir(), "agent-hud-pi-alias-"));
  try {
    const tuiStub = join(dir, "host-pi-tui.mjs");
    const agentStub = join(dir, "host-pi-coding-agent.mjs");
    writeFileSync(
      tuiStub,
      "export function truncateToWidth(text) { return text; }\nexport function visibleWidth(text) { return text.length; }\n",
    );
    writeFileSync(agentStub, "export default function hostFactory() {}\n");

    const seen: string[] = [];
    const hook = registerHooks({
      resolve(specifier, context, nextResolve) {
        if (aliases.includes(specifier)) {
          seen.push(specifier);
          const target = specifier.endsWith("/pi-tui") ? tuiStub : agentStub;
          return { url: pathToFileURL(target).href, shortCircuit: true };
        }
        return nextResolve(specifier, context);
      },
    });
    try {
      const mod = (await import(`${ENTRY_URL}?fork=${++loadCounter}`)) as Record<string, unknown>;
      return { mod, seen };
    } finally {
      hook.deregister();
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

for (const [label, aliases] of Object.entries(PI_FORKS)) {
  test(`entry point loads under the alias table of ${label}`, async () => {
    const { mod, seen } = (await loadEntryWithAliases(aliases)) as {
      mod: Record<string, unknown>;
      seen: string[];
    };
    assert.equal(typeof mod.default, "function", "default export must be the Pi extension factory");
    // The only runtime host import is the TUI helper; the coding-agent package is a
    // type-only import and must never become a runtime dependency of the entry point.
    assert.deepEqual(
      seen.filter((s) => !s.endsWith("/pi-tui")),
      [],
      "entry point must not import host packages at runtime other than pi-tui",
    );
    assert.ok(seen.some((s) => s.endsWith("/pi-tui")), "entry point should use the host pi-tui helpers");
  });
}

test("entry point imports pi-tui only through a name every supported Pi fork aliases", () => {
  const pkg = JSON.parse(readFileSync(new URL("../../../package.json", import.meta.url), "utf8")) as {
    peerDependencies?: Record<string, string>;
  };
  const entrySrc = readFileSync(new URL("../index.ts", import.meta.url), "utf8");

  const runtimeImports = [...entrySrc.matchAll(/^import\s+(?!type\b)[^"']*from\s+"([^"]+)"/gm)].map((m) => m[1]);
  const hostImports = runtimeImports.filter((s) => s.startsWith("@mariozechner/") || s.startsWith("@earendil-works/"));
  assert.deepEqual(hostImports, ["@mariozechner/pi-tui"], "the single runtime host import is the legacy pi-tui name");

  // Every fork that can load the entry point must be a declared (optional) peer.
  const peers = Object.keys(pkg.peerDependencies ?? {});
  for (const forkPackage of ["@mariozechner/pi-coding-agent", "@earendil-works/pi-coding-agent", "@mariozechner/pi-tui", "@earendil-works/pi-tui"]) {
    assert.ok(peers.includes(forkPackage), `package.json peerDependencies must declare ${forkPackage}`);
  }
});
