const MAX_TRACKED_TOOLS = 20;

const ALLOWLIST_PREFIXES = [
  "anthropic-ratelimit-",
  "x-codex-",
  "x-ratelimit-",
];

const ALLOWLIST_EXACT = new Set(["retry-after"]);

/**
 * Strictly filters provider HTTP response headers to allowlisted rate-limit headers only.
 * Supports plain Record<string, string> objects and Fetch Headers / iterable entries().
 * Sensitive headers (authorization, set-cookie, x-api-key, etc.) are dropped immediately.
 */
export function filterRateLimitHeaders(
  headers: Record<string, string> | { entries(): IterableIterator<[string, string]> } | undefined | null,
): Record<string, string> {
  const out: Record<string, string> = {};
  if (!headers || typeof headers !== "object") return out;

  const entries: Iterable<[string, unknown]> =
    typeof (headers as any).entries === "function"
      ? (headers as { entries(): IterableIterator<[string, string]> }).entries()
      : Object.entries(headers);

  for (const [rawKey, rawVal] of entries) {
    const key = String(rawKey).trim().toLowerCase();
    if (!key) continue;
    const allowed =
      ALLOWLIST_EXACT.has(key) ||
      ALLOWLIST_PREFIXES.some((prefix) => key.startsWith(prefix));
    if (!allowed) continue;
    if (typeof rawVal === "string" && rawVal.trim() !== "") {
      out[key] = rawVal.trim();
    }
  }
  return out;
}

interface ToolEntry {
  id: string;
  name: string;
  target: string;
  running: boolean;
  startMs: number;
  durationMs: number;
  hasError: boolean;
}

interface ModelSnapshot {
  id: string;
  displayName: string;
  provider: string;
  thinkingLevel: string;
}

interface ContextSnapshot {
  usedTokens: number | null;
  maxTokens: number;
  usedPercentage: number | null;
}

/**
 * Pure in-memory session telemetry aggregator for Pi.
 * Zero disk I/O and zero subprocesses; produces JSON matching Go host/pi.Normalizer.
 */
export class PiSessionState {
  sessionId = "";
  sessionName = "";
  cwd = "";
  sessionStartMs = Date.now();
  hostVersion = "";

  runState: "ready" | "working" | "confirm" = "ready";
  pendingConfirmations = 0;
  activeThinking = false;
  private agentWorking = false;

  model: ModelSnapshot = {
    id: "",
    displayName: "",
    provider: "",
    thinkingLevel: "",
  };

  context: ContextSnapshot | null = null;

  inputTokens = 0;
  outputTokens = 0;
  cacheReadTokens = 0;
  cacheWriteTokens = 0;
  totalTokens = 0;
  totalCostUsd = 0;
  hasCost = false;
  speedTokSec = 0;

  compactions = 0;
  mcpServerCount = 0;

  private streamStartMs = 0;
  private streamChars = 0;
  private tools: ToolEntry[] = [];
  private rateLimitStatus: number | undefined = undefined;
  private rateLimitHeaders: Record<string, string> | undefined = undefined;

  resetForSession(ctx: any, pi: any): void {
    this.sessionStartMs = Date.now();
    this.runState = "ready";
    this.agentWorking = false;
    this.pendingConfirmations = 0;
    this.activeThinking = false;
    this.tools = [];
    this.streamStartMs = 0;
    this.streamChars = 0;
    this.speedTokSec = 0;
    this.clearRateLimitCache();
    this.hydrateFromContext(ctx, pi);
  }

  hydrateFromContext(ctx: any, pi: any): void {
    if (!ctx) return;
    if (typeof ctx.cwd === "string" && ctx.cwd) {
      this.cwd = ctx.cwd;
    }
    try {
      const sid = ctx.sessionManager?.getSessionId?.();
      if (typeof sid === "string") this.sessionId = sid;
    } catch {
      /* ignore */
    }
    try {
      const sname = ctx.sessionManager?.getSessionName?.() ?? pi?.getSessionName?.();
      this.sessionName = typeof sname === "string" ? sname : "";
    } catch {
      /* ignore */
    }
    try {
      const hdr = ctx.sessionManager?.getHeader?.();
      if (hdr?.timestamp) {
        const parsed = Date.parse(hdr.timestamp);
        if (!Number.isNaN(parsed) && parsed > 0) {
          this.sessionStartMs = parsed;
        }
      }
    } catch {
      /* ignore */
    }

    if (ctx.model) {
      this.setModelFields(ctx.model, false);
    }
    const thinking = ctx.thinkingLevel ?? safeCall(() => pi?.getThinkingLevel?.());
    if (typeof thinking === "string") {
      this.model.thinkingLevel = thinking;
    }

    this.refreshContextUsage(ctx);
    this.refreshUsageFromBranch(ctx);
    this.refreshMcpReadOnly(pi);
  }

  refreshContextUsage(ctx: any): void {
    try {
      const u = ctx?.getContextUsage?.();
      if (u && typeof u === "object") {
        this.context = {
          usedTokens: typeof u.tokens === "number" ? u.tokens : null,
          maxTokens: typeof u.contextWindow === "number" ? u.contextWindow : 0,
          usedPercentage: typeof u.percent === "number" ? u.percent : null,
        };
      }
    } catch {
      /* ignore */
    }
  }

  refreshUsageFromBranch(ctx: any): void {
    let input = 0;
    let output = 0;
    let cacheRead = 0;
    let cacheWrite = 0;
    let total = 0;
    let cost = 0;
    let hasCost = false;
    let compactions = 0;

    try {
      const branch = ctx?.sessionManager?.getBranch?.();
      if (Array.isArray(branch)) {
        for (const entry of branch) {
          if (!entry || typeof entry !== "object") continue;
          if (entry.type === "compaction") {
            compactions++;
            continue;
          }
          const usage =
            entry.type === "message" && entry.message?.role === "assistant"
              ? entry.message.usage
              : entry.type === "usage"
                ? entry.usage
                : undefined;
          if (!usage || typeof usage !== "object") continue;
          if (typeof usage.input === "number") input += usage.input;
          if (typeof usage.output === "number") output += usage.output;
          if (typeof usage.cacheRead === "number") cacheRead += usage.cacheRead;
          if (typeof usage.cacheWrite === "number") cacheWrite += usage.cacheWrite;
          if (typeof usage.totalTokens === "number") {
            total += usage.totalTokens;
          }
          if (typeof usage.cost?.total === "number") {
            cost += usage.cost.total;
            hasCost = true;
          }
        }
      }
    } catch {
      /* ignore */
    }

    this.inputTokens = input;
    this.outputTokens = output;
    this.cacheReadTokens = cacheRead;
    this.cacheWriteTokens = cacheWrite;
    this.totalTokens = total > 0 ? total : input + output;
    this.totalCostUsd = cost;
    this.hasCost = hasCost;
    this.compactions = compactions;
  }

  refreshMcpReadOnly(pi: any): void {
    const servers = safeCall(() => pi?.getMcpServers?.());
    if (Array.isArray(servers)) {
      this.mcpServerCount = servers.length;
    }
  }

  clearRateLimitCache(): void {
    this.rateLimitHeaders = undefined;
    this.rateLimitStatus = undefined;
  }

  onModelSelect(model: { id?: string; name?: string; provider?: string } | undefined): void {
    this.setModelFields(model, true);
  }

  private setModelFields(
    model: { id?: string; name?: string; provider?: string } | undefined,
    clearOnChange: boolean,
  ): void {
    const nextId = typeof model?.id === "string" ? model.id : "";
    const nextName = typeof model?.name === "string" && model.name ? model.name : nextId;
    const nextProvider = typeof model?.provider === "string" ? model.provider : "";

    const changed = nextId !== this.model.id || nextProvider !== this.model.provider;
    this.model.id = nextId;
    this.model.displayName = nextName;
    this.model.provider = nextProvider;
    if (clearOnChange && changed) {
      this.clearRateLimitCache();
      this.speedTokSec = 0;
    }
  }

  onThinkingLevelSelect(level: string | undefined): void {
    if (typeof level === "string") {
      this.model.thinkingLevel = level;
    }
  }

  onSessionNameChanged(name: string | undefined): void {
    this.sessionName = typeof name === "string" ? name : "";
  }

  onProviderResponse(status: number, headers: Record<string, string>): void {
    const filtered = filterRateLimitHeaders(headers);
    if (Object.keys(filtered).length > 0 || status === 429) {
      this.rateLimitStatus = status;
      this.rateLimitHeaders = filtered;
    }
  }

  onAgentStart(): void {
    this.agentWorking = true;
    if (this.pendingConfirmations === 0) {
      this.runState = "working";
    }
  }

  onAgentSettled(): void {
    this.agentWorking = false;
    this.activeThinking = false;
    if (this.pendingConfirmations === 0) {
      this.runState = "ready";
    }
  }

  onUiPromptStart(): void {
    this.pendingConfirmations++;
    this.runState = "confirm";
  }

  onUiPromptEnd(): void {
    if (this.pendingConfirmations > 0) this.pendingConfirmations--;
    if (this.pendingConfirmations === 0) {
      this.runState = this.agentWorking ? "working" : "ready";
    }
  }

  onMessageStart(role: string | undefined): void {
    if (role !== "assistant") return;
    this.streamStartMs = Date.now();
    this.streamChars = 0;
  }

  onMessageUpdate(role: string | undefined, assistantEvent: any): boolean {
    if (role !== "assistant" || !assistantEvent) return false;
    const t = assistantEvent.type;
    if (t === "thinking_delta" || t === "thinking_start") {
      this.activeThinking = true;
    } else if (t === "text_delta" || t === "text_start") {
      this.activeThinking = false;
    }
    const delta = typeof assistantEvent.delta === "string" ? assistantEvent.delta : "";
    if (delta.length === 0) return false;

    this.streamChars += delta.length;
    const elapsedSec = (Date.now() - this.streamStartMs) / 1000;
    if (elapsedSec >= 0.25) {
      // Conservative ~4 chars/token streaming estimate until authoritative message_end usage arrives.
      this.speedTokSec = Math.round((this.streamChars / 4 / elapsedSec) * 10) / 10;
    }
    return true;
  }

  onMessageEnd(message: any, ctx: any): void {
    if (message?.role !== "assistant") return;
    this.activeThinking = false;
    const usage = message.usage;
    if (usage && typeof usage === "object") {
      const elapsedSec = this.streamStartMs > 0 ? (Date.now() - this.streamStartMs) / 1000 : 0;
      if (elapsedSec >= 0.1 && typeof usage.output === "number" && usage.output > 0) {
        this.speedTokSec = Math.round((usage.output / elapsedSec) * 10) / 10;
      }
    }
    this.refreshUsageFromBranch(ctx);
    this.refreshContextUsage(ctx);
  }

  onToolExecutionStart(toolCallId: string, toolName: string, args: any): void {
    const target = extractToolTarget(args);
    this.tools.unshift({
      id: toolCallId || `${toolName}-${Date.now()}`,
      name: toolName,
      target,
      running: true,
      startMs: Date.now(),
      durationMs: 0,
      hasError: false,
    });
    if (this.tools.length > MAX_TRACKED_TOOLS) {
      this.tools.length = MAX_TRACKED_TOOLS;
    }
  }

  onToolExecutionEnd(toolCallId: string, toolName: string, isError: boolean, durationMs?: number): void {
    let idx = toolCallId ? this.tools.findIndex((t) => t.id === toolCallId) : -1;
    if (idx < 0) {
      idx = this.tools.findIndex((t) => t.running && t.name === toolName);
    }
    if (idx >= 0) {
      const entry = this.tools[idx]!;
      entry.running = false;
      entry.hasError = Boolean(isError);
      entry.durationMs = typeof durationMs === "number" ? durationMs : Math.max(0, Date.now() - entry.startMs);
    }
  }

  toPayload(width: number, gitBranch?: string | null): Record<string, unknown> {
    const now = Date.now();
    const durationSec = Math.max(0, Math.floor((now - this.sessionStartMs) / 1000));

    const payload: Record<string, unknown> = {
      session_id: this.sessionId,
      session_name: this.sessionName,
      cwd: this.cwd,
      terminal_width: width,
      host_version: this.hostVersion,
      duration_sec: durationSec,
      compactions: this.compactions,
      status: {
        state: this.runState,
        pending_confirmations: this.pendingConfirmations,
        active_thinking: this.activeThinking,
      },
      model: {
        id: this.model.id,
        display_name: this.model.displayName,
        provider: this.model.provider,
        thinking_level: this.model.thinkingLevel,
      },
    };

    if (this.context) {
      payload.context = {
        used_tokens: this.context.usedTokens,
        max_tokens: this.context.maxTokens,
        used_percentage: this.context.usedPercentage,
      };
    }

    if (this.totalTokens > 0 || this.hasCost || this.speedTokSec > 0) {
      payload.usage = {
        input_tokens: this.inputTokens,
        output_tokens: this.outputTokens,
        cache_read_tokens: this.cacheReadTokens,
        cache_write_tokens: this.cacheWriteTokens,
        total_tokens: this.totalTokens,
        total_cost_usd: this.hasCost ? this.totalCostUsd : undefined,
        speed_tok_sec: this.speedTokSec,
      };
    }

    if (this.tools.length > 0) {
      const running = this.tools.filter((t) => t.running);
      const completed = this.tools.filter((t) => !t.running);
      const ordered = [...running, ...completed].slice(0, 6);
      payload.tools = ordered.map((t) => ({
        name: t.name,
        target: t.target,
        running: t.running,
        duration_ms: t.running ? Math.max(0, now - t.startMs) : t.durationMs,
        count: 1,
        has_error: t.hasError,
      }));
    }

    if (this.mcpServerCount > 0) {
      payload.mcp = { server_count: this.mcpServerCount };
    }

    if (typeof gitBranch === "string" && gitBranch.trim() !== "") {
      payload.git_branch = gitBranch.trim();
    }

    if (this.rateLimitHeaders && Object.keys(this.rateLimitHeaders).length > 0) {
      payload.rate_limit_headers = { ...this.rateLimitHeaders };
      if (this.rateLimitStatus !== undefined) {
        payload.rate_limit_status = this.rateLimitStatus;
      }
    } else if (this.rateLimitStatus === 429) {
      payload.rate_limit_status = 429;
    }

    return payload;
  }
}

function extractToolTarget(args: any): string {
  if (!args || typeof args !== "object") return "";
  for (const key of ["path", "filePath", "command", "pattern", "query", "url"]) {
    const val = args[key];
    if (typeof val === "string" && val.trim() !== "") {
      return val.trim().split(/\r?\n/, 1)[0] ?? "";
    }
  }
  return "";
}

function safeCall<T>(fn: () => T): T | undefined {
  try {
    return fn();
  } catch {
    return undefined;
  }
}
