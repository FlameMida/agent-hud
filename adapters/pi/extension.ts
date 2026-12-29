import { createHash } from "node:crypto";
import { resolveAgentHudBinary } from "./binary.ts";
import { DaemonClient, type DaemonClientOptions, type DaemonClientStatus, type RenderResult } from "./client.ts";
import {
  AGENT_HUD_USAGE,
  createLifecycleCommandHandler,
  defaultExecCli,
  getAgentHudArgumentCompletions,
  type ExecCliFn,
} from "./commands.ts";
import { PiSessionState } from "./state.ts";

export type SurfaceMode = "footer" | "below" | "above" | "off";

export interface ExtensionClientLike {
  render(req: {
    sessionId: string;
    width: number;
    cwd: string;
    payload: Record<string, unknown>;
    offline?: boolean;
    gatewayHost?: string;
  }): Promise<RenderResult | null>;
  disconnect(): void;
  resume?(): void;
  reconnect?(): void;
  prewarm?(sessionId: string): void;
  getLastSessionRevision?(sessionId?: string): {
    sessionStateRevision: number;
    sessionSourceGen: number;
    sessionLeafEntryId: string;
  } | null;
  recordSessionRevision?(
    sessionId: string,
    stateRevision: number,
    sourceGen: number,
    leafEntryId: string,
    authoritative?: boolean,
  ): void;
  isConnected(): boolean;
  getStatus(): DaemonClientStatus;
}

export interface ExtensionDeps {
  truncateToWidth?: (text: string, maxWidth: number, ellipsis?: string, pad?: boolean) => string;
  visibleWidth?: (text: string) => number;
  clientFactory?: (opts: DaemonClientOptions) => ExtensionClientLike;
  resolveBinary?: (env?: NodeJS.ProcessEnv) => string | null;
  execCli?: ExecCliFn;
  env?: NodeJS.ProcessEnv;
}

const OFFLINE_BINARY_HINT = "agent-hud: binary not found — install agent-hud to ~/.local/share/agent-hud/bin/agent-hud or PATH, then run /agent-hud reload";
const NORMAL_DEBOUNCE_MS = 16;
const STREAM_THROTTLE_MS = 150;
const WIDGET_KEY = "agent-hud";

// Strip non-SGR control escapes (CSI cursor/clear, OSC-52, DCS/APC, raw CR/LF) while keeping SGR colors.
const NON_SGR_ESCAPE_RE = /\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-9;?]*[A-Za-ln-z]|\x1b[PX^_][\s\S]*?\x1b\\/g;
// Strip ALL ANSI terminal escape sequences (SGR + CSI + OSC + DCS/APC) for visibility and plain re-truncation.
const ALL_ANSI_ESCAPE_RE = /\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[PX^_][\s\S]*?\x1b\\/g;

const graphemeSegmenter =
  typeof Intl !== "undefined" && typeof Intl.Segmenter === "function"
    ? new Intl.Segmenter(undefined, { granularity: "grapheme" })
    : null;

function splitGraphemes(text: string): string[] {
  if (graphemeSegmenter) {
    const out: string[] = [];
    for (const { segment } of graphemeSegmenter.segment(text)) {
      out.push(segment);
    }
    return out;
  }
  return Array.from(text);
}

function stripTerminalEscapes(raw: string): string {
  return raw.replace(ALL_ANSI_ESCAPE_RE, "");
}

export function hasVisibleText(raw: string): boolean {
  const plain = stripTerminalEscapes(raw)
    .replace(/[\x00-\x1f\x7f]/g, "")
    .trim();
  return plain.length > 0;
}

function graphemeWidth(seg: string): number {
  if (!seg) return 0;
  const cp = seg.codePointAt(0) ?? 0;
  if (cp < 0x20 || (cp >= 0x7f && cp < 0xa0)) return 0;
  if (seg.includes("\uFE0F") || seg.includes("\u200D")) return 2;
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

function fallbackVisibleWidth(text: string): number {
  const plain = stripTerminalEscapes(text);
  let w = 0;
  for (const seg of splitGraphemes(plain)) {
    w += graphemeWidth(seg);
  }
  return w;
}

function fallbackTruncateToWidth(text: string, maxWidth: number): string {
  if (maxWidth <= 0) return "";
  const clean = stripTerminalEscapes(text);
  let out = "";
  let w = 0;
  for (const seg of splitGraphemes(clean)) {
    const cw = graphemeWidth(seg);
    if (w + cw > maxWidth) break;
    out += seg;
    w += cw;
  }
  return out;
}

function parseInitialSurface(env: NodeJS.ProcessEnv): SurfaceMode {
  const raw = env.AGENT_HUD_PI_SURFACE?.trim().toLowerCase();
  if (raw === "below" || raw === "beloweditor") return "below";
  if (raw === "above" || raw === "aboveeditor") return "above";
  if (raw === "off") return "off";
  return "footer";
}

function sanitizeSingleLine(raw: string): string {
  return raw
    .replace(NON_SGR_ESCAPE_RE, "")
    .replace(/[\r\n]+/g, " ")
    .replace(/[\x00-\x08\x0b\x0c\x0e-\x1a\x1c-\x1f\x7f]/g, "")
    .trim();
}

/**
 * Factory creating the Pi extension handler.
 * Accepts injectable truncateToWidth / DaemonClient for deterministic zero-dependency testing.
 */
export function createAgentHudExtension(deps: ExtensionDeps = {}) {
  const truncate = deps.truncateToWidth ?? fallbackTruncateToWidth;
  const measureWidth = deps.visibleWidth ?? fallbackVisibleWidth;
  const env = deps.env ?? process.env;
  const resolveBin = deps.resolveBinary ?? ((e?: NodeJS.ProcessEnv) => resolveAgentHudBinary(e));
  const execCli = deps.execCli ?? defaultExecCli;
  const createClient =
    deps.clientFactory ?? ((opts: DaemonClientOptions) => new DaemonClient(opts));

  function safeTruncate(line: string, width: number): string {
    if (width <= 0) return "";
    const noNewline = line.replace(/[\r\n]+/g, " ");
    const truncated = truncate(noNewline, width, "");
    // Final host visibleWidth re-check guard: if segmented SGR across a grapheme cluster
    // caused truncateToWidth to exceed width, strip all escapes and re-truncate plain graphemes.
    if (measureWidth(truncated) <= width) {
      return truncated;
    }
    const plain = stripTerminalEscapes(noNewline).replace(/[\x00-\x1f\x7f]/g, "");
    let acc = "";
    for (const seg of splitGraphemes(plain)) {
      const next = acc + seg;
      if (measureWidth(next) > width) break;
      acc = next;
    }
    return acc;
  }

  return function agentHudPiExtension(pi: any): void {
    const state = new PiSessionState();
    let surface: SurfaceMode = parseInitialSurface(env);
    let binaryPath: string | null = null;
    let binaryResolved = false;
    let client: ExtensionClientLike | null = null;
    let activeTui: any = null;
    let activeFooterData: any = null;
    let latestCtx: any = null;

    let cachedLines: string[] = [];
    let cachedSurface: SurfaceMode | null = null;
    let cachedHudNormalHeight: number | undefined = undefined;
    let cachedHudHasNotice = false;
    let cachedHudLineRoles: string[] | undefined = undefined;

    let lastWidth =
      process.stdout?.isTTY && typeof process.stdout.columns === "number" && process.stdout.columns > 0
        ? process.stdout.columns
        : 120;
    let lastHeight = 0;
    let lastSurface: SurfaceMode = surface;
    let lastHasExtStatus = false;
    let layoutGeneration = 0;

    let renderTimer: ReturnType<typeof setTimeout> | undefined;
    let expiryTimer: ReturnType<typeof setTimeout> | undefined;
    let inFlight = false;
    let dirty = false;
    let isTuiActive = false;
    let initialRenderPending = false;
    let hasSettledRender = false;
    let hasValidEmptyFrame = false;
    let sessionGeneration = 0;
    let lastResyncKey = "";
    let uninstalling = false;

    function detectTerminalHeight(): number {
      const tuiRows = activeTui?.terminal?.rows;
      if (typeof tuiRows === "number" && Number.isFinite(tuiRows) && tuiRows > 0) {
        return Math.floor(tuiRows);
      }
      if (process.stdout?.isTTY && typeof process.stdout.rows === "number" && process.stdout.rows > 0) {
        return Math.floor(process.stdout.rows);
      }
      const envLines = Number.parseInt((env.LINES ?? "").trim(), 10);
      if (Number.isFinite(envLines) && envLines > 0) {
        return envLines;
      }
      return 0;
    }

    function extractVisibleExtensionStatus(footerData: any): { hasVisible: boolean; line: string } {
      if (surface !== "footer" || !footerData?.getExtensionStatuses) {
        return { hasVisible: false, line: "" };
      }
      const statusMap: ReadonlyMap<string, string> | undefined = footerData.getExtensionStatuses();
      if (!statusMap || statusMap.size === 0) {
        return { hasVisible: false, line: "" };
      }
      const parts: string[] = [];
      for (const rawVal of statusMap.values()) {
        const cleaned = sanitizeSingleLine(String(rawVal ?? ""));
        if (cleaned && hasVisibleText(cleaned)) {
          parts.push(cleaned);
        }
      }
      if (parts.length === 0) {
        return { hasVisible: false, line: "" };
      }
      return { hasVisible: true, line: parts.join(" · ") };
    }

    function verticalDropRank(role: string, idx: number): number {
      switch (role) {
        case "activity":
          return 1;
        case "secondary_quota":
          return 2;
        case "primary_quota":
          return 3;
        case "bottom":
          return 4;
        case "metrics":
          return 5;
        case "identity":
          return 6;
        default:
          return idx === 0 ? 6 : 1;
      }
    }

    function dropLowestPriorityEntry(entries: Array<{ line: string; role: string }>): void {
      if (entries.length <= 1) return;
      let dropIdx = entries.length - 1;
      let minRank = verticalDropRank(entries[dropIdx]!.role, dropIdx);
      for (let i = entries.length - 2; i >= 0; i--) {
        const rank = verticalDropRank(entries[i]!.role, i);
        if (rank < minRank) {
          minRank = rank;
          dropIdx = i;
        }
      }
      entries.splice(dropIdx, 1);
    }

    function capCachedLinesForSync(lines: string[], height: number, curSurface: SurfaceMode, extRows: number): string[] {
      if (lines.length === 0) return [];
      let syncTargetMax = Number.POSITIVE_INFINITY;
      if (height > 0) {
        const reserved = curSurface === "footer" ? 6 : 8;
        const hardMax =
          height >= 20
            ? Math.max(1, height - reserved)
            : Math.max(1, Math.min(Math.max(1, height - reserved), Math.max(1, Math.floor(height / 4))));
        syncTargetMax = Math.min(syncTargetMax, hardMax);
      }
      if (
        typeof cachedHudNormalHeight === "number" &&
        cachedHudNormalHeight > 0 &&
        cachedSurface === curSurface &&
        (extRows > 0 || cachedHudHasNotice)
      ) {
        const stableMax = Math.max(cachedHudNormalHeight, 1 + (cachedHudHasNotice ? 1 : 0) + extRows);
        syncTargetMax = Math.min(syncTargetMax, stableMax);
      }
      if (!Number.isFinite(syncTargetMax)) {
        return lines;
      }
      const syncHudCap = Math.max(0, syncTargetMax - extRows);
      if (lines.length <= syncHudCap) {
        return lines;
      }
      if (syncHudCap === 0) {
        return [];
      }

      const hasRoles = Array.isArray(cachedHudLineRoles) && cachedHudLineRoles.length === lines.length;
      const entries = lines.map((line, i) => ({
        line,
        role: hasRoles ? (cachedHudLineRoles![i] ?? "") : "",
      }));
      const isBlank = (e: { line: string; role: string }) =>
        hasRoles ? e.role === "blank" : !hasVisibleText(e.line);

      // 1. Strip leading paddingTop blank lines first.
      while (entries.length > syncHudCap && entries.length > 0 && isBlank(entries[0]!)) {
        entries.shift();
      }
      // 2. Strip internal rowGap blank lines next.
      for (let i = entries.length - 1; i >= 0 && entries.length > syncHudCap; i--) {
        if (isBlank(entries[i]!)) {
          entries.splice(i, 1);
        }
      }
      if (entries.length <= syncHudCap) {
        return entries.map((e) => e.line);
      }

      // 3. Legacy daemon compatibility path when hudLineRoles is omitted.
      if (!hasRoles) {
        if (syncHudCap === 1) {
          return [entries[0]!.line];
        }
        if (syncHudCap >= 2 && cachedHudHasNotice && entries.length >= 2) {
          return [...entries.slice(0, syncHudCap - 1).map((e) => e.line), entries[entries.length - 1]!.line];
        }
        return entries.slice(0, syncHudCap).map((e) => e.line);
      }

      // 4. Semantic priority-aware vertical budget matching Go layout.ApplyVerticalBudgetWithCapacity:
      //    activity -> secondary_quota -> primary_quota -> bottom -> metrics (identity survives last).
      let noticeEntry: { line: string; role: string } | undefined;
      const body: Array<{ line: string; role: string }> = [];
      for (const e of entries) {
        if (e.role === "notice") {
          noticeEntry = e;
        } else if (e.role !== "blank") {
          body.push(e);
        }
      }

      if (syncHudCap === 1) {
        if (body.length > 0) {
          while (body.length > 1) {
            dropLowestPriorityEntry(body);
          }
          return [body[0]!.line];
        }
        return noticeEntry ? [noticeEntry.line] : [];
      }

      const bodyCap = noticeEntry ? syncHudCap - 1 : syncHudCap;
      while (body.length > bodyCap && body.length > 1) {
        dropLowestPriorityEntry(body);
      }
      const out = body.map((e) => e.line);
      if (noticeEntry) {
        out.push(noticeEntry.line);
      }
      return out;
    }

    function clearTimer(): void {
      if (renderTimer !== undefined) {
        clearTimeout(renderTimer);
        renderTimer = undefined;
      }
    }

    function clearExpiryTimer(): void {
      if (expiryTimer !== undefined) {
        clearTimeout(expiryTimer);
        expiryTimer = undefined;
      }
    }

    function scheduleExpiryRedraw(nextExpiryUnixMs: number, gen: number): void {
      clearExpiryTimer();
      if (!nextExpiryUnixMs || nextExpiryUnixMs <= 0 || uninstalling || !isTuiActive || surface === "off") {
        return;
      }
      const delayMs = Math.max(10, nextExpiryUnixMs - Date.now() + 20);
      expiryTimer = setTimeout(() => {
        expiryTimer = undefined;
        if (gen !== sessionGeneration || uninstalling || !isTuiActive || surface === "off") return;
        scheduleRender(0);
      }, delayMs);
      expiryTimer.unref?.();
    }

    function resolveBinaryOnce(): string | null {
      if (!binaryResolved) {
        binaryPath = resolveBin(env);
        binaryResolved = true;
      }
      return binaryPath;
    }

    function ensureClient(): ExtensionClientLike | null {
      if (uninstalling || surface === "off" || !isTuiActive) return null;
      if (!binaryPath) return null;
      if (!client) {
        client = createClient({ binaryPath, env });
      }
      return client;
    }

    function disconnectClient(): void {
      clearTimer();
      clearExpiryTimer();
      dirty = false;
      if (client) {
        client.disconnect();
      }
    }

    function scheduleRender(delayMs = NORMAL_DEBOUNCE_MS): void {
      if (uninstalling || !isTuiActive || surface === "off" || !binaryPath) return;

      if (inFlight) {
        dirty = true;
        return;
      }
      if (renderTimer !== undefined) {
        return;
      }
      renderTimer = setTimeout(() => {
        renderTimer = undefined;
        void dispatchRender();
      }, delayMs);
      renderTimer.unref?.();
    }

    async function dispatchRender(): Promise<void> {
      if (uninstalling || !isTuiActive || surface === "off" || !binaryPath) return;
      const c = ensureClient();
      if (!c) return;

      if (inFlight) {
        dirty = true;
        return;
      }
      inFlight = true;
      dirty = false;

      const reqGen = sessionGeneration;
      const reqLayoutGen = layoutGeneration;
      const reqSurface = surface;
      const reqSessionId = state.sessionId;
      const reqWidth = lastWidth > 0 ? lastWidth : 120;
      const reqHeight = detectTerminalHeight();
      const extStatus = extractVisibleExtensionStatus(activeFooterData);
      lastHeight = reqHeight;
      lastSurface = reqSurface;
      lastHasExtStatus = extStatus.hasVisible;

      const helloRev = c.getLastSessionRevision?.(reqSessionId);
      if (helloRev) {
        state.syncDaemonSessionRevision(
          helloRev.sessionStateRevision,
          helloRev.sessionSourceGen,
          helloRev.sessionLeafEntryId,
          latestCtx,
        );
      }
      const gitBranch = activeFooterData?.getGitBranch?.() ?? null;
      const payload = state.toPayload(reqWidth, gitBranch, {
        surface: reqSurface,
        terminalHeight: reqHeight,
        hasExtensionStatus: extStatus.hasVisible,
      });
      if (payload === null) {
        // Fail-closed Stage 4 envelope overflow: zero IPC transmit, zero retry loop; fall back cleanly to modelLabel.
        initialRenderPending = false;
        hasSettledRender = true;
        hasValidEmptyFrame = false;
        inFlight = false;
        activeTui?.requestRender?.();
        return;
      }

      let supersededByLayoutGen = false;
      try {
        const res = await c.render({
          sessionId: reqSessionId,
          width: reqWidth,
          cwd: state.cwd,
          payload,
          gatewayHost: state.gatewayHost || undefined,
        });
        // Drop late responses from a previous session, stale generation, reload, or /agent-hud off
        // BEFORE updating either DaemonClient or PiSessionState revision caches!
        if (
          uninstalling ||
          reqGen !== sessionGeneration ||
          !isTuiActive ||
          surface === "off" ||
          state.sessionId !== reqSessionId
        ) {
          return;
        }
        if (res && res.ok) {
          const auth = Boolean(res.sessionRevisionResyncNeeded);
          const rev = typeof res.sessionStateRevision === "number" ? res.sessionStateRevision : 0;
          const gen = typeof res.sessionSourceGen === "number" ? res.sessionSourceGen : 0;
          const leaf = typeof res.sessionLeafEntryId === "string" ? res.sessionLeafEntryId : "";
          const acctVer = typeof res.sessionAccountingVersion === "number" ? res.sessionAccountingVersion : 0;
          if (rev > 0 || leaf !== "") {
            c.recordSessionRevision?.(reqSessionId, rev, gen, leaf, auth);
            state.syncDaemonSessionRevision(rev, gen, leaf, latestCtx, auth);
          }
          state.syncDaemonAccounting(acctVer, res.sessionMigrationPrefixTargets, latestCtx);
          if (auth) {
            const curLeaf = state.getCurrentLeafEntryId();
            let targetsSig = "";
            if (res.sessionMigrationPrefixTargets && Object.keys(res.sessionMigrationPrefixTargets).length > 0) {
              const canon = Object.keys(res.sessionMigrationPrefixTargets)
                .sort()
                .map((k) => `${k}:${res.sessionMigrationPrefixTargets![k]!.join(",")}`)
                .join(";");
              targetsSig = createHash("sha256").update(canon, "utf8").digest("hex").slice(0, 16);
            }
            const resyncKey = `${reqSessionId}|${curLeaf}|${rev}|${targetsSig}`;
            if (resyncKey !== lastResyncKey) {
              lastResyncKey = resyncKey;
              dirty = true;
            }
          }
        }
        if (reqLayoutGen !== layoutGeneration) {
          supersededByLayoutGen = true;
          dirty = true;
          return;
        }
        initialRenderPending = false;
        hasSettledRender = true;
        if (res && res.ok) {
          cachedLines = res.lines;
          cachedSurface = reqSurface;
          cachedHudNormalHeight = typeof res.hudNormalHeight === "number" ? res.hudNormalHeight : undefined;
          cachedHudHasNotice = Boolean(res.hudHasNotice);
          cachedHudLineRoles =
            Array.isArray(res.hudLineRoles) && res.hudLineRoles.length === res.lines.length
              ? res.hudLineRoles
              : undefined;
          hasValidEmptyFrame = res.lines.length === 0;
          scheduleExpiryRedraw(res.nextActivityExpiryUnixMs ?? 0, reqGen);
          activeTui?.requestRender?.();
        } else if (cachedLines.length === 0) {
          hasValidEmptyFrame = false;
          // Trigger repaint so offline modelLabel fallback appears cleanly if initial render failed.
          activeTui?.requestRender?.();
        }
      } finally {
        if (reqGen === sessionGeneration) {
          if (!supersededByLayoutGen || !isTuiActive || surface === "off") {
            initialRenderPending = false;
          }
          inFlight = false;
          if (dirty && !uninstalling && isTuiActive && surface !== "off") {
            dirty = false;
            scheduleRender(NORMAL_DEBOUNCE_MS);
          }
        }
      }
    }

    function renderSyncLines(width: number, footerData?: any): string[] {
      if (width <= 0) return [];
      if (!binaryPath) {
        lastWidth = width;
        return [safeTruncate(OFFLINE_BINARY_HINT, width)];
      }
      const curHeight = detectTerminalHeight();
      const extStatus = extractVisibleExtensionStatus(footerData);
      const extRows = extStatus.hasVisible ? 1 : 0;

      if (
        width !== lastWidth ||
        curHeight !== lastHeight ||
        surface !== lastSurface ||
        extStatus.hasVisible !== lastHasExtStatus
      ) {
        lastWidth = width;
        lastHeight = curHeight;
        lastSurface = surface;
        lastHasExtStatus = extStatus.hasVisible;
        layoutGeneration++;
        scheduleRender(NORMAL_DEBOUNCE_MS);
      }

      const cappedHudLines = capCachedLinesForSync(cachedLines, curHeight, surface, extRows);
      const out: string[] = [];
      for (const line of cappedHudLines) {
        out.push(safeTruncate(line, width));
      }

      // Independently append visible third-party extension setStatus line (SGR-only blank statuses ignored).
      if (extStatus.hasVisible) {
        out.push(safeTruncate(extStatus.line, width));
      }

      if (out.length === 0) {
        // Avoid flashing a 1-line placeholder while the initial multi-row daemon render is in-flight;
        // also honor a valid empty frame ({ok:true, lines:[]}) by keeping rendered lines empty.
        if ((initialRenderPending && !hasSettledRender) || hasValidEmptyFrame) {
          return [];
        }
        const modelLabel = state.getSafeModelDisplayLabel();
        out.push(safeTruncate(modelLabel, width));
      }
      return out;
    }

    function mountSurface(ctx: any): void {
      if (!ctx?.ui || ctx.mode !== "tui") return;
      if (uninstalling && surface !== "off") return;

      if (surface === "off") {
        sessionGeneration++;
        inFlight = false;
        dirty = false;
        initialRenderPending = false;
        hasValidEmptyFrame = false;
        disconnectClient();
        activeFooterData = null;
        activeTui = null;
        ctx.ui.setWidget(WIDGET_KEY, undefined);
        ctx.ui.setFooter(undefined);
        return;
      }

      resolveBinaryOnce();
      let activeClient: ExtensionClientLike | null = null;
      if (client) {
        client.resume?.();
        activeClient = client;
      } else {
        activeClient = ensureClient();
      }
      activeClient?.prewarm?.(state.sessionId);

      if (cachedLines.length === 0 && binaryPath) {
        initialRenderPending = true;
        hasSettledRender = false;
      }

      if (surface === "footer") {
        ctx.ui.setWidget(WIDGET_KEY, undefined);
        ctx.ui.setFooter((tui: any, _theme: any, footerData: any) => {
          activeTui = tui;
          activeFooterData = footerData;
          const unsubBranch = footerData?.onBranchChange?.(() => {
            scheduleRender(NORMAL_DEBOUNCE_MS);
          });
          return {
            dispose() {
              unsubBranch?.();
              if (activeTui === tui) activeTui = null;
              if (activeFooterData === footerData) activeFooterData = null;
            },
            invalidate() {},
            render(width: number): string[] {
              return renderSyncLines(width, footerData);
            },
          };
        });
      } else {
        const placement = surface === "above" ? "aboveEditor" : "belowEditor";
        activeFooterData = null;
        ctx.ui.setFooter(undefined);
        ctx.ui.setWidget(
          WIDGET_KEY,
          (tui: any) => {
            activeTui = tui;
            return {
              dispose() {
                if (activeTui === tui) activeTui = null;
              },
              invalidate() {},
              render(width: number): string[] {
                return renderSyncLines(width);
              },
            };
          },
          { placement },
        );
      }

      // Dispatch initial paint immediately (0ms) so all HUD rows appear together ASAP without debounce delay.
      if (cachedLines.length === 0 && binaryPath) {
        void dispatchRender();
      } else {
        scheduleRender(NORMAL_DEBOUNCE_MS);
      }
    }

    function performReload(ctx: any): void {
      if (uninstalling) return;
      sessionGeneration++;
      layoutGeneration++;
      lastResyncKey = "";
      cachedLines = [];
      cachedSurface = null;
      cachedHudNormalHeight = undefined;
      cachedHudHasNotice = false;
      cachedHudLineRoles = undefined;
      hasValidEmptyFrame = false;
      inFlight = false;
      disconnectClient();
      client = null;
      binaryResolved = false;
      binaryPath = null;
      if (ctx?.mode === "tui") {
        isTuiActive = true;
        state.hydrateFromContext(ctx, pi);
        mountSurface(ctx);
      }
    }

    function applySurfaceMode(next: SurfaceMode, ctx: any): void {
      if (uninstalling) return;
      surface = next;
      layoutGeneration++;
      if (ctx?.mode === "tui") {
        isTuiActive = true;
        mountSurface(ctx);
      }
      ctx?.ui?.notify?.(`agent-hud surface set to ${surface}`, "info");
    }

    function beginUninstall(ctx: any): boolean {
      if (uninstalling) return false;
      uninstalling = true;
      surface = "off";
      sessionGeneration++;
      layoutGeneration++;
      cachedLines = [];
      cachedSurface = null;
      cachedHudNormalHeight = undefined;
      cachedHudHasNotice = false;
      cachedHudLineRoles = undefined;
      hasValidEmptyFrame = false;
      inFlight = false;
      dirty = false;
      initialRenderPending = false;
      disconnectClient();
      client = null;
      activeFooterData = null;
      activeTui = null;
      ctx?.ui?.setWidget?.(WIDGET_KEY, undefined);
      ctx?.ui?.setFooter?.(undefined);
      return true;
    }

    function endUninstall(): void {
      uninstalling = false;
    }

    const lifecycleHandler = createLifecycleCommandHandler({
      env,
      resolveBinary: () => resolveBin(env),
      execCli,
      getSurface: () => surface,
      setSurface: applySurfaceMode,
      reloadHud: performReload,
      isUninstalling: () => uninstalling,
      beginUninstall,
      endUninstall,
    });

    // ── Slash command: /agent-hud [init|config|doctor|uninstall|sync|footer|below|above|off|status|reload] ──
    pi.registerCommand?.("agent-hud", {
      description: "Manage agent-hud lifecycle and surface (init|config|doctor|uninstall|sync|footer|below|above|off|status|reload)",
      getArgumentCompletions: getAgentHudArgumentCompletions,
      handler: async (rawArgs: string, ctx: any) => {
        if (uninstalling) {
          ctx?.ui?.notify?.("agent-hud uninstall is in progress; please wait until it finishes.", "warning");
          return;
        }
        const arg = (rawArgs ?? "").trim().toLowerCase();
        if (arg === "status") {
          const st = client?.getStatus();
          const summary = st
            ? `agent-hud surface=${surface} connected=${st.connected} pid=${st.pid} version=${st.version || "-"} socket=${st.socketPath}`
            : `agent-hud surface=${surface} binary=${binaryPath ?? "missing"}`;
          ctx?.ui?.notify?.(summary, "info");
          return;
        }
        if (arg === "reload") {
          performReload(ctx);
          ctx?.ui?.notify?.("agent-hud reloaded", "info");
          return;
        }
        if (arg === "footer" || arg === "below" || arg === "above" || arg === "off") {
          applySurfaceMode(arg, ctx);
          return;
        }
        if (arg === "" || arg === "init" || arg === "config" || arg === "doctor" || arg === "sync" || arg === "uninstall") {
          await lifecycleHandler(arg, ctx);
          return;
        }
        ctx?.ui?.notify?.(AGENT_HUD_USAGE, "info");
      },
    });

    // ── Lifecycle Events (NOTE: intentionally NEVER subscribes to mcp_servers_change) ──
    pi.on("session_start", (_event: any, ctx: any) => {
      sessionGeneration++;
      layoutGeneration++;
      lastResyncKey = "";
      cachedLines = [];
      cachedSurface = null;
      cachedHudNormalHeight = undefined;
      cachedHudHasNotice = false;
      cachedHudLineRoles = undefined;
      hasValidEmptyFrame = false;
      inFlight = false;
      clearTimer();
      clearExpiryTimer();
      if (uninstalling) {
        surface = "off";
        isTuiActive = false;
        return;
      }
      if (ctx?.mode !== "tui") {
        isTuiActive = false;
        return;
      }
      isTuiActive = true;
      latestCtx = ctx;
      state.resetForSession(ctx, pi);
      mountSurface(ctx);
    });

    pi.on("session_shutdown", () => {
      sessionGeneration++;
      inFlight = false;
      dirty = false;
      initialRenderPending = false;
      hasValidEmptyFrame = false;
      isTuiActive = false;
      disconnectClient();
    });

    pi.on("session_info_changed", (event: any) => {
      if (!isTuiActive) return;
      state.onSessionNameChanged(event?.name);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("session_tree", (_event: any, ctx: any) => {
      if (!isTuiActive) return;
      sessionGeneration++;
      lastResyncKey = "";
      inFlight = false;
      clearTimer();
      latestCtx = ctx;
      state.hydrateFromContext(ctx, pi);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("session_before_compact", () => {
      if (!isTuiActive) return;
      state.onAgentStart();
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("session_compact", (_event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.hydrateFromContext(ctx, pi);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("session_compact_failed", (_event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.refreshContextUsage(ctx);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("model_select", (event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.onModelSelect(event?.model ?? ctx?.model);
      state.refreshContextUsage(ctx);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("thinking_level_select", (event: any) => {
      if (!isTuiActive) return;
      state.onThinkingLevelSelect(event?.level);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("after_provider_response", (event: any) => {
      if (!isTuiActive) return;
      state.onProviderResponse(Number(event?.status ?? 0), event?.headers ?? {}, event?.url ?? event?.gatewayHost);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("agent_start", (_event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.onAgentStart();
      state.refreshMcpReadOnly(pi);
      state.refreshContextUsage(ctx);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("agent_end", (_event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.onAgentEnd();
      state.refreshUsageFromBranch(ctx);
      state.refreshContextUsage(ctx);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("agent_settled", (_event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.onAgentSettled();
      state.refreshUsageFromBranch(ctx);
      state.refreshContextUsage(ctx);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("turn_start", (_event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.onTurnStart();
      state.refreshMcpReadOnly(pi);
      state.refreshContextUsage(ctx);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("turn_end", (_event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.refreshUsageFromBranch(ctx);
      state.refreshContextUsage(ctx);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("message_start", (event: any) => {
      if (!isTuiActive) return;
      state.onMessageStart(event?.message?.role);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("message_update", (event: any) => {
      if (!isTuiActive) return;
      if (state.onMessageUpdate(event?.message?.role, event?.assistantMessageEvent, event?.message)) {
        scheduleRender(STREAM_THROTTLE_MS);
      }
    });

    pi.on("message_end", (event: any, ctx: any) => {
      if (!isTuiActive) return;
      state.onMessageEnd(event?.message, ctx);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("tool_execution_start", (event: any) => {
      if (!isTuiActive) return;
      state.onToolExecutionStart(event?.toolCallId ?? "", event?.toolName ?? "", event?.args);
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("tool_execution_end", (event: any) => {
      if (!isTuiActive) return;
      state.onToolExecutionEnd(
        event?.toolCallId ?? "",
        event?.toolName ?? "",
        Boolean(event?.isError),
        event?.durationMs,
      );
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("ui_prompt_start", () => {
      if (!isTuiActive) return;
      state.onUiPromptStart();
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });

    pi.on("ui_prompt_end", () => {
      if (!isTuiActive) return;
      state.onUiPromptEnd();
      scheduleRender(NORMAL_DEBOUNCE_MS);
    });
  };
}
