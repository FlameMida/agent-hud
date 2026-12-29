import { createHash } from "node:crypto";

const MAX_TRACKED_TOOLS = 20;
const MAX_COUNTED_IDS = 512;
const MAX_MCP_SERVERS = 16;
const MAX_MCP_SERVER_BYTES = 64;
const MCP_ERROR_RETENTION_MAX_MS = 60_000;
const MAX_PAYLOAD_TOOLS = 6;
const MAX_RESERVED_MCP_ERROR_SLOTS = 2;
const REDACT_MAX_LEN = 48;

const LONG_CONTEXT_THRESHOLD = 200_000;
const MAX_MODEL_USAGE_ENTRIES = 32;
const MAX_RECENT_ANCESTORS = 64;
const MAX_SPEED_SAMPLES = 256;
const SPEED_MIN_DENOM_MS = 500;
const SPEED_MAX_SPAN_MS = 15 * 60 * 1000;
const SPEED_SLIDING_WINDOW_MS = 3000;
const MAX_PAYLOAD_BYTES = 60 * 1024;

const ALLOWLIST_PREFIXES = [
  "anthropic-ratelimit-",
  "x-codex-",
  "x-ratelimit-",
];

const ALLOWLIST_EXACT = new Set(["retry-after"]);

const RE_CONTROL = /[\x00-\x1f\x7f]/g;
const RE_ANSI = /\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g;
const RE_URL_USERINFO = /((?:[a-z][a-z0-9+.-]*:)?\/\/)([^/\s?#]+)@/gi;
const RE_BEARER = /(^|[^A-Za-z0-9])(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{4,}/gi;
const RE_JWT = /eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}/g;
const RE_API_KEY = /(^|[^A-Za-z0-9])(?:sk-[A-Za-z0-9_-]{6,}|gh[pousr]_[A-Za-z0-9]{8,}|github_pat_[A-Za-z0-9_]{8,}|AIza[0-9A-Za-z_-]{8,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{8,}|glpat-[A-Za-z0-9_-]{8,}|npm_[A-Za-z0-9]{8,})/g;
const RE_QUERY_KEY = /([?&](?:api[_-]?key|apikey|token|access[_-]?token|secret|password|passwd|auth|key|signature|sig)=)([^&\s'"#]+)/gi;
const RE_FLAG_SECRET = /((?:^|[^A-Za-z0-9])(?:--?(?:api[-_]?key|token|secret|password)|(?:api_key|auth_token|access_token|secret_key|password))[=\s]+)([^\s'"&#]+)/gi;
const RE_EMAIL = /[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g;
const RE_AGY_SCOPE = /agy-[0-9a-f]{12}/gi;
const RE_URL_SCHEME_PREFIX = /^[a-z][a-z0-9+.-]*:\/\//i;

function stripControlsAndAnsi(raw: string): string {
  if (!raw) return "";
  return raw
    .replace(/[\r\n\t]+/g, " ")
    .replace(RE_ANSI, "")
    .replace(RE_CONTROL, "");
}

/**
 * Redacts credentials, URL userinfo/query secrets, tokens, emails, and agy scopes WITHOUT truncating.
 */
export function redactText(raw: string): string {
  const clean = stripControlsAndAnsi(raw);
  if (!clean) return "";
  return clean
    .replace(RE_URL_USERINFO, "$1***@")
    .replace(RE_BEARER, "$1***")
    .replace(RE_JWT, "***")
    .replace(RE_API_KEY, "$1***")
    .replace(RE_QUERY_KEY, "$1***")
    .replace(RE_FLAG_SECRET, "$1***")
    .replace(RE_EMAIL, "***")
    .replace(RE_AGY_SCOPE, "agy-***")
    .replace(/\s+/g, " ")
    .trim();
}

/**
 * Redacts credentials, tokens, URL userinfo/query secrets, and email addresses before IPC transmission,
 * stripping control/escape sequences and capping output to 48 characters.
 */
export function redactSensitive(raw: string): string {
  const s = redactText(raw);
  if (!s) return "";
  if (s.length > REDACT_MAX_LEN) {
    return `${s.slice(0, REDACT_MAX_LEN - 1)}…`;
  }
  return s;
}

function sha256Hex12(s: string): string {
  return createHash("sha256").update(s, "utf8").digest("hex").slice(0, 12);
}

/**
 * Redacts credentials/emails/agy scopes from an MCP server name and caps UTF-8 byte length to <= 64.
 */
export function redactMcpServerName(raw: string): string {
  const s = redactText(raw);
  if (!s) return "";
  if (Buffer.byteLength(s, "utf8") <= MAX_MCP_SERVER_BYTES) return s;
  let out = "";
  let bytes = 0;
  for (const ch of s) {
    const chBytes = Buffer.byteLength(ch, "utf8");
    if (bytes + chBytes > MAX_MCP_SERVER_BYTES) break;
    out += ch;
    bytes += chBytes;
  }
  return out.trim();
}

function hasReservedToolCallPrefix(s: string): boolean {
  const low = s.toLowerCase();
  return (
    low.startsWith("__hud_anon:") ||
    low.startsWith("call-") ||
    low.startsWith("ext-") ||
    low.startsWith("pi-call-")
  );
}

function isCleanSafeToolCallID(norm: string): boolean {
  if (!norm || norm.length > 128 || hasReservedToolCallPrefix(norm)) return false;
  if (norm.toLowerCase().startsWith("mcp__")) return false;
  if (redactText(norm) !== norm) return false;
  if (norm.includes("://") || norm.includes("//") || /[\s?#@=&*"'\\/]/.test(norm)) return false;
  return /^[A-Za-z0-9._:-]+$/.test(norm);
}

/**
 * Mirrors Go layout.SanitizeExternalToolCallID bit-for-bit:
 *  - reserved prefixes (__hud_anon:, call-, ext-, pi-call-) -> ext-<12hex>;
 *  - clean non-reserved IDs pass through verbatim;
 *  - sensitive/URL/malformed IDs -> call-<12hex>.
 */
export function sanitizeExternalToolCallID(raw: string): string {
  const norm = stripControlsAndAnsi(raw).trim();
  if (!norm) return "";
  if (hasReservedToolCallPrefix(norm)) {
    return `ext-${sha256Hex12(`ext-tool:${norm}`)}`;
  }
  if (isCleanSafeToolCallID(norm)) {
    return norm;
  }
  return `call-${sha256Hex12(`tool:${norm}`)}`;
}

function hasReservedModelPrefix(s: string): boolean {
  const low = s.toLowerCase();
  return (
    low.startsWith("redacted-model-") ||
    low.startsWith("redacted-provider-") ||
    low.startsWith("ext-model-") ||
    low.startsWith("ext-provider-")
  );
}

const RE_SAFE_PREFIX_SEG = /^[A-Za-z0-9_-]{1,32}$/;
const RE_SAFE_TAIL_SEG = /^[A-Za-z0-9._:\-\[\]() ]{1,64}$/;
const RE_SAFE_MODEL_VERSION_AT_SUFFIX = /^(?:[0-9]{6,8}|v?[0-9]+(?:\.[0-9]+)*|latest)$/i;

function isSafeModelPrefixSeg(seg: string): boolean {
  return Boolean(seg) && !seg.toLowerCase().startsWith("mcp__") && RE_SAFE_PREFIX_SEG.test(seg);
}

function isSafeModelTailSeg(seg: string): boolean {
  return Boolean(seg) && !seg.toLowerCase().startsWith("mcp__") && RE_SAFE_TAIL_SEG.test(seg);
}

function cleanSafeModelLastSeg(seg: string): string {
  let s = seg.trim();
  if (!s || s.includes("*")) return "";
  const atIdx = s.indexOf("@");
  if (atIdx >= 0) {
    const before = s.slice(0, atIdx).trim();
    const after = s.slice(atIdx + 1).trim();
    if (!before || before.includes(":") || !RE_SAFE_MODEL_VERSION_AT_SUFFIX.test(after)) {
      return "";
    }
    s = before;
  }
  if (isSafeModelTailSeg(s)) return s;
  const colonIdx = s.indexOf(":");
  if (colonIdx >= 0) {
    const trimmed = s.slice(0, colonIdx).trim();
    if (isSafeModelTailSeg(trimmed)) return trimmed;
  }
  return "";
}

function isCleanSafeModelIdent(norm: string): boolean {
  if (!norm || hasReservedModelPrefix(norm)) return false;
  if (redactText(norm) !== norm) return false;
  if (norm.includes("://") || norm.includes("//") || /[?#@=&*]/.test(norm)) return false;
  for (const seg of norm.split("/")) {
    if (!seg || seg.toLowerCase().startsWith("mcp__")) return false;
    if (!/^[A-Za-z0-9._:\-\[\]() ]+$/.test(seg)) return false;
  }
  return true;
}

function stripURLAuthorityFromPath(s: string): { pathPart: string; hadAuthority: boolean } {
  const m = s.match(RE_URL_SCHEME_PREFIX);
  if (m) {
    const rest = s.slice(m[0].length);
    const slash = rest.indexOf("/");
    return { pathPart: slash < 0 ? "" : rest.slice(slash + 1), hadAuthority: true };
  }
  if (s.startsWith("//")) {
    const rest = s.slice(2);
    const slash = rest.indexOf("/");
    return { pathPart: slash < 0 ? "" : rest.slice(slash + 1), hadAuthority: true };
  }
  return { pathPart: s, hadAuthority: false };
}

function extractSafeChannelAndTail(norm: string): { safeChannel0: string; safeModelSuffix: string } {
  let masked = redactText(norm);
  let rawWork = norm;
  const mq = masked.search(/[?#]/);
  if (mq >= 0) masked = masked.slice(0, mq);
  const rq = rawWork.search(/[?#]/);
  if (rq >= 0) rawWork = rawWork.slice(0, rq);

  const mAuth = stripURLAuthorityFromPath(masked);
  const rAuth = stripURLAuthorityFromPath(rawWork);
  const hadAuth = mAuth.hadAuthority || rAuth.hadAuthority;
  if (!mAuth.pathPart) return { safeChannel0: "", safeModelSuffix: "" };

  const segs = mAuth.pathPart.split("/");
  const rawSegs = rAuth.pathPart.split("/");

  let safeChannel0 = "";
  if (
    !hadAuth &&
    segs.length >= 2 &&
    rawSegs.length >= 1 &&
    !hasReservedModelPrefix(segs[0]!) &&
    isSafeModelPrefixSeg(segs[0]!) &&
    rawSegs[0] === segs[0]
  ) {
    safeChannel0 = segs[0]!;
  }

  let lastUnsafe = -1;
  for (let i = 0; i < segs.length; i++) {
    const seg = segs[i]!;
    if (!seg || seg.includes("***") || seg.includes("*") || /[?#=&]/.test(seg) || hasReservedModelPrefix(seg)) {
      lastUnsafe = i;
      continue;
    }
    if (i < segs.length - 1) {
      if (!isSafeModelPrefixSeg(seg)) lastUnsafe = i;
    } else {
      if (!cleanSafeModelLastSeg(seg)) lastUnsafe = i;
    }
  }
  if (lastUnsafe === segs.length - 1) return { safeChannel0, safeModelSuffix: "" };

  let tailSegs = segs.slice(lastUnsafe + 1);
  if (tailSegs.length > 3) tailSegs = tailSegs.slice(tailSegs.length - 3);
  const cleaned: string[] = [];
  for (let i = 0; i < tailSegs.length; i++) {
    const seg = tailSegs[i]!;
    if (i === tailSegs.length - 1) {
      const c = cleanSafeModelLastSeg(seg);
      if (!c) return { safeChannel0, safeModelSuffix: "" };
      cleaned.push(c);
    } else {
      if (!isSafeModelPrefixSeg(seg)) return { safeChannel0, safeModelSuffix: "" };
      cleaned.push(seg);
    }
  }
  return { safeChannel0, safeModelSuffix: cleaned.join("/") };
}

/**
 * Mirrors Go layout.SanitizeExternalModelIdentifier bit-for-bit using a positive clean allowlist,
 * URL authority stripping, decoupled safeChannel0 (-c-), and ext-<kind>-* collision-proof escaping.
 */
export function sanitizeExternalModelIdentifier(raw: string, kind: "model" | "provider" = "model"): string {
  const k = kind === "provider" ? "provider" : "model";
  const norm = stripControlsAndAnsi(raw).trim();
  if (!norm) return "";

  if (hasReservedModelPrefix(norm)) {
    const h12 = sha256Hex12(`ext:${k}:${norm}`);
    if (k === "model") {
      const { safeModelSuffix } = extractSafeChannelAndTail(norm);
      if (safeModelSuffix) return `ext-${k}-${h12}/${safeModelSuffix}`;
    }
    return `ext-${k}-${h12}`;
  }

  if (isCleanSafeModelIdent(norm)) return norm;

  const h12 = sha256Hex12(`${k}:${norm}`);
  if (k !== "model") return `redacted-${k}-${h12}`;

  const { safeChannel0, safeModelSuffix } = extractSafeChannelAndTail(norm);
  if (safeModelSuffix) {
    if (safeChannel0) {
      const lowTail = safeModelSuffix.toLowerCase();
      const lowCh = safeChannel0.toLowerCase();
      const combined =
        lowTail === lowCh || lowTail.startsWith(`${lowCh}/`)
          ? safeModelSuffix
          : `${safeChannel0}/${safeModelSuffix}`;
      return `redacted-model-c-${h12}/${combined}`;
    }
    return `redacted-model-${h12}/${safeModelSuffix}`;
  }
  return `redacted-model-${h12}`;
}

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

type SpeedProvenance = "measured" | "estimated" | "unavailable";

interface SpeedSample {
  outputTokens: number;
  effectiveGenMs: number;
  spanMs: number;
  ttftMs: number;
  ttftProvenance: SpeedProvenance;
  provenance: SpeedProvenance;
  completedAtMs: number;
}

interface LiveStreamMeasurement {
  tokSec: number;
  provenance: SpeedProvenance;
  observedAtMs: number;
}

interface TokenPricingVector {
  uncachedInput: number;
  output: number;
  cacheRead: number;
  cacheWrite5m: number;
  cacheWrite1h?: number;
}

interface ModelTokenUsageEntry {
  normal: TokenPricingVector;
  longContext: TokenPricingVector;
}

export interface PiBranchProof {
  baseStateRevision: number;
  baseLeafEntryId: string;
  leafEntryId: string;
  branchDepth: number;
  branchPathHash: string;
  recentAncestorIds: string[];
  baseLeafFoundAtDepth: number;
  baseLeafPrefixHash: string;
  branchScanComplete: boolean;
  targetIsBaseAncestor: boolean;
  reverseScanComplete: boolean;
}

interface ToolEntry {
  id: string;
  /** Internal-only pairing key (never emitted in IPC payload). */
  matchKey: string;
  /** Internal-only anonymous marker (never emitted in IPC payload). */
  isAnon: boolean;
  name: string;
  target: string;
  running: boolean;
  startMs: number;
  completedAtMs: number;
  durationMs: number;
  hasError: boolean;
  isMcp: boolean;
  category: "tool" | "mcp" | "agent";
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

type Tuple10 = [number, number, number, number, number, number, number, number, number, number];

interface CompactPiMigrationPaid {
  h: string;
  m: boolean;
  v?: Tuple10;
}

interface CompactPiMigrationEntry {
  v2?: Tuple10;
  v0?: Tuple10;
  paid?: CompactPiMigrationPaid;
}

interface CompactPiMigration {
  base_leaf_same_as_current?: boolean;
  incomplete?: boolean;
  budget_exceeded?: boolean;
  entries?: Record<string, CompactPiMigrationEntry>;
}

const ZERO_TUPLE10: Tuple10 = [0, 0, 0, 0, 0, 0, 0, 0, 0, 0];

function piModelKeyHash24(sanitizedModelId: string): string {
  return createHash("sha256").update(sanitizedModelId, "utf8").digest("hex").slice(0, 24);
}

function piVectorHash16(t: readonly number[]): string {
  return createHash("sha256")
    .update(`pi-v0-target\0${t.join(",")}`, "utf8")
    .digest("hex")
    .slice(0, 16);
}

function tuplesEqual10(a: readonly number[], b: readonly number[]): boolean {
  if (a.length !== 10 || b.length !== 10) return false;
  for (let i = 0; i < 10; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

function isTuple10Zero(t: readonly number[]): boolean {
  for (let i = 0; i < 10; i++) {
    if (t[i] !== 0) return false;
  }
  return true;
}

function cloneTuple10(t: readonly number[]): Tuple10 {
  return [
    t[0] ?? 0, t[1] ?? 0, t[2] ?? 0, t[3] ?? 0, t[4] ?? 0,
    t[5] ?? 0, t[6] ?? 0, t[7] ?? 0, t[8] ?? 0, t[9] ?? 0,
  ];
}

function addToTuple10(
  target: Tuple10,
  isLong: boolean,
  uIn: number,
  uOut: number,
  uCR: number,
  uCW5m: number,
  uCW1h: number,
): void {
  const off = isLong ? 5 : 0;
  target[off] += uIn;
  target[off + 1] += uOut;
  target[off + 2] += uCR;
  target[off + 3] += uCW5m;
  target[off + 4] += uCW1h;
}

function truncateUtf8Bytes(raw: string, maxBytes: number): string {
  if (Buffer.byteLength(raw, "utf8") <= maxBytes) return raw;
  let out = "";
  let bytes = 0;
  for (const ch of raw) {
    const cb = Buffer.byteLength(ch, "utf8");
    if (bytes + cb > maxBytes) break;
    out += ch;
    bytes += cb;
  }
  return out;
}

function cloneCompactPiMigration(src: CompactPiMigration): CompactPiMigration {
  const out: CompactPiMigration = {};
  if (src.base_leaf_same_as_current) out.base_leaf_same_as_current = true;
  if (src.incomplete) out.incomplete = true;
  if (src.budget_exceeded) out.budget_exceeded = true;
  if (src.entries) {
    const entries: Record<string, CompactPiMigrationEntry> = Object.create(null);
    for (const [kh, ent] of Object.entries(src.entries)) {
      const cp: CompactPiMigrationEntry = {};
      if (ent.v2) cp.v2 = cloneTuple10(ent.v2);
      if (ent.v0) cp.v0 = cloneTuple10(ent.v0);
      if (ent.paid) {
        cp.paid = ent.paid.v ? { h: ent.paid.h, m: ent.paid.m, v: cloneTuple10(ent.paid.v) } : { h: ent.paid.h, m: ent.paid.m };
      }
      entries[kh] = cp;
    }
    out.entries = entries;
  }
  return out;
}

function extractReasoningTokens(usage: any): number {
  for (const key of ["reasoning", "reasoningTokens", "reasoning_tokens", "reasoningOutputTokens", "reasoning_output_tokens"]) {
    const v = usage?.[key];
    if (typeof v === "number" && Number.isFinite(v) && v > 0) {
      return Math.trunc(v);
    }
  }
  return 0;
}

function stepBranchHash(prevHash: string, entryId: string): string {
  return createHash("sha256").update(`${prevHash}\0${entryId}`, "utf8").digest("hex").slice(0, 24);
}

function extractSafeGatewayHost(raw: string | undefined): string {
  if (!raw || typeof raw !== "string") return "";
  const trimmed = raw.trim();
  if (!trimmed) return "";
  try {
    const urlStr = trimmed.includes("://") ? trimmed : `https://${trimmed}`;
    const u = new URL(urlStr);
    return (u.hostname || "").trim().toLowerCase();
  } catch {
    return "";
  }
}

function emptyTokenVector(): TokenPricingVector {
  return { uncachedInput: 0, output: 0, cacheRead: 0, cacheWrite5m: 0 };
}

function isTokenVectorZero(v: TokenPricingVector): boolean {
  return v.uncachedInput === 0 && v.output === 0 && v.cacheRead === 0 && v.cacheWrite5m === 0 && (v.cacheWrite1h ?? 0) === 0;
}

function totalTokensInEntry(e: ModelTokenUsageEntry): number {
  return (
    e.normal.uncachedInput +
    e.normal.output +
    e.normal.cacheRead +
    e.normal.cacheWrite5m +
    (e.normal.cacheWrite1h ?? 0) +
    e.longContext.uncachedInput +
    e.longContext.output +
    e.longContext.cacheRead +
    e.longContext.cacheWrite5m +
    (e.longContext.cacheWrite1h ?? 0)
  );
}

/**
 * Pure in-memory session telemetry aggregator for Pi.
 * Zero disk I/O and zero subprocesses; produces JSON matching Go host/pi.Normalizer.
 */
export class PiSessionState {
  private readonly nowFn: () => number;

  sessionId = "";
  sessionName = "";
  cwd = "";
  sessionStartMs: number;
  hostVersion = "";
  gatewayHost = "";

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
  reasoningTokens = 0;
  cacheReadTokens = 0;
  cacheWriteTokens = 0;
  totalTokens = 0;
  totalCostUsd = 0;
  hasCost = false;
  speedTokSec = 0;

  compactions = 0;
  mcpServerCount = 0;
  private mcpServerNames: string[] = [];
  private mcpUsedServers: string[] = [];
  private mcpRecentErrors: ToolEntry[] = [];
  private toolSeq = 0;

  // Session-lifetime independent mutually-exclusive activity counters (never truncated by MAX_TRACKED_TOOLS).
  private toolsCompleted = 0;
  private mcpCompleted = 0;
  private mcpErrors = 0;
  private agentsCompleted = 0;
  private countedCompletedIds: string[] = [];
  private countedCompletedSet = new Set<string>();

  // Real-time streaming speed & TTFT telemetry state.
  private hasTurnStart = false;
  private turnStartMs = 0;
  private streamInFlight = false;
  private streamStartMs = 0;
  private streamFirstTokenMs = 0;
  private streamTtftMs = 0;
  private streamTtftProvenance: SpeedProvenance = "unavailable";
  private streamChars = 0;
  private streamOutputWatermark = 0;
  private streamHasTrueDelta = false;
  private streamWindow: Array<{ tsMs: number; outTok: number }> = [];
  private liveSpeed: LiveStreamMeasurement | undefined = undefined;
  private speedSamples: SpeedSample[] = [];

  // Per-model 10-dim dual-bucket usage (rebuilt solely in refreshUsageFromBranch).
  private modelUsage = new Map<string, ModelTokenUsageEntry>();
  private modelUsageIncomplete = false;

  // Daemon-acknowledged monotonic session revision, accounting version & forward/reverse branch ancestry proof.
  private baseStateRevision = 0;
  private baseSourceGen = 0;
  private baseLeafEntryId = "";
  private sessionAccountingVersion = 0;
  private pendingMigrationPrefixTargets: Record<string, Tuple10> | null = null;
  private pendingTargetsAnchorKey = "";
  private piMigration: CompactPiMigration | null = null;
  private branchProof: PiBranchProof | null = null;

  private tools: ToolEntry[] = [];
  private rateLimitStatus: number | undefined = undefined;
  private rateLimitHeaders: Record<string, string> | undefined = undefined;
  private rateLimitObservedAtMs: number | undefined = undefined;

  constructor(nowFn: () => number = Date.now) {
    this.nowFn = nowFn;
    this.sessionStartMs = this.nowFn();
  }

  /** Returns a sanitized display label safe for offline fallback HUD rendering. */
  getSafeModelDisplayLabel(): string {
    const raw = (this.model.displayName || this.model.id || "").trim();
    if (!raw) return "agent-hud";
    return sanitizeExternalModelIdentifier(raw, "model") || "agent-hud";
  }

  /** Returns the current branch leaf entry ID without serializing a full payload. */
  getCurrentLeafEntryId(): string {
    return this.branchProof?.leafEntryId ?? "";
  }

  /** Synchronizes daemon accounting version (>= 2 clears pi_migration) and on-demand Case C prefix targets. */
  syncDaemonAccounting(
    version: number,
    targets?: Record<string, number[]> | null,
    ctx?: any,
  ): void {
    const anchorKey = `${this.baseLeafEntryId}\0${this.baseStateRevision}`;
    if (typeof version === "number" && version >= 2) {
      this.sessionAccountingVersion = version;
      this.pendingMigrationPrefixTargets = null;
      this.pendingTargetsAnchorKey = "";
      this.piMigration = null;
      return;
    }
    if (targets && typeof targets === "object") {
      const cleaned: Record<string, Tuple10> = {};
      for (const [kh, tuple] of Object.entries(targets)) {
        if (/^[0-9a-f]{24}$/i.test(kh) && Array.isArray(tuple) && tuple.length === 10) {
          cleaned[kh.toLowerCase()] = cloneTuple10(tuple);
        }
      }
      if (Object.keys(cleaned).length > 0) {
        this.pendingMigrationPrefixTargets = cleaned;
        this.pendingTargetsAnchorKey = anchorKey;
        if (ctx) {
          this.refreshUsageFromBranch(ctx);
        }
      }
    }
  }

  /** Synchronizes the daemon-committed monotonic session revision & leaf anchor, rebasing cached branchProof. */
  syncDaemonSessionRevision(
    stateRevision: number,
    sourceGen: number,
    leafEntryId: string,
    ctx?: any,
    authoritative = false,
  ): void {
    const cleanLeaf = typeof leafEntryId === "string" ? leafEntryId.trim() : "";
    let changed = false;
    if (authoritative) {
      if (
        (typeof stateRevision === "number" && stateRevision !== this.baseStateRevision) ||
        cleanLeaf !== this.baseLeafEntryId
      ) {
        if (typeof stateRevision === "number" && stateRevision >= 0) {
          this.baseStateRevision = stateRevision;
        }
        if (typeof sourceGen === "number" && sourceGen > 0) {
          this.baseSourceGen = sourceGen;
        }
        this.baseLeafEntryId = cleanLeaf;
        changed = true;
      }
    } else if (typeof stateRevision === "number" && stateRevision > this.baseStateRevision) {
      this.baseStateRevision = stateRevision;
      changed = true;
      if (typeof sourceGen === "number" && sourceGen > 0) {
        this.baseSourceGen = sourceGen;
      }
      if (cleanLeaf !== "") {
        this.baseLeafEntryId = cleanLeaf;
      }
    } else if (
      typeof stateRevision === "number" &&
      stateRevision === this.baseStateRevision &&
      this.baseLeafEntryId === "" &&
      cleanLeaf !== ""
    ) {
      this.baseLeafEntryId = cleanLeaf;
      changed = true;
      if (typeof sourceGen === "number" && sourceGen > 0) {
        this.baseSourceGen = sourceGen;
      }
    }
    if (changed) {
      const newAnchorKey = `${this.baseLeafEntryId}\0${this.baseStateRevision}`;
      if (this.pendingTargetsAnchorKey !== "" && this.pendingTargetsAnchorKey !== newAnchorKey) {
        this.pendingMigrationPrefixTargets = null;
        this.pendingTargetsAnchorKey = "";
      }
      if (ctx) {
        this.refreshUsageFromBranch(ctx);
      } else if (this.branchProof) {
        this.branchProof = {
          ...this.branchProof,
          baseStateRevision: this.baseStateRevision,
          baseLeafEntryId: this.baseLeafEntryId,
        };
      }
    }
  }

  resetForSession(ctx: any, pi: any): void {
    const prevSessionId = this.sessionId;
    this.sessionStartMs = this.nowFn();
    this.runState = "ready";
    this.agentWorking = false;
    this.pendingConfirmations = 0;
    this.activeThinking = false;
    this.tools = [];
    this.mcpServerCount = 0;
    this.mcpServerNames = [];
    this.mcpUsedServers = [];
    this.mcpRecentErrors = [];
    this.toolSeq = 0;
    this.toolsCompleted = 0;
    this.mcpCompleted = 0;
    this.mcpErrors = 0;
    this.agentsCompleted = 0;
    this.countedCompletedIds = [];
    this.countedCompletedSet.clear();
    this.resetStreamState();
    this.speedSamples = [];
    this.speedTokSec = 0;
    this.modelUsage.clear();
    this.modelUsageIncomplete = false;
    this.reasoningTokens = 0;
    this.piMigration = null;
    this.branchProof = null;
    this.clearRateLimitCache();

    // Determine whether we switched to a brand-new session ID; reset daemon base revision if so.
    let nextSid = "";
    try {
      const sid = ctx?.sessionManager?.getSessionId?.();
      if (typeof sid === "string") nextSid = sid;
    } catch {
      /* ignore */
    }
    if (nextSid !== prevSessionId) {
      this.baseStateRevision = 0;
      this.baseSourceGen = 0;
      this.baseLeafEntryId = "";
      this.sessionAccountingVersion = 0;
      this.pendingMigrationPrefixTargets = null;
      this.pendingTargetsAnchorKey = "";
    }

    this.hydrateFromContext(ctx, pi);
  }

  private resetStreamState(): void {
    this.hasTurnStart = false;
    this.turnStartMs = 0;
    this.streamInFlight = false;
    this.streamStartMs = 0;
    this.streamFirstTokenMs = 0;
    this.streamTtftMs = 0;
    this.streamTtftProvenance = "unavailable";
    this.streamChars = 0;
    this.streamOutputWatermark = 0;
    this.streamHasTrueDelta = false;
    this.streamWindow = [];
    this.liveSpeed = undefined;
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
      } else {
        this.context = null;
      }
    } catch {
      this.context = null;
    }
  }

  /**
   * Single authoritative rebuild of session token totals, per-message >200k dual-bucket model_usage,
   * compact Pi v0->v2 migration evidence (including on-demand paid prefix matching),
   * and forward/reverse branch ancestry proof directly from Pi's active sessionManager.getBranch().
   */
  refreshUsageFromBranch(ctx: any): void {
    let input = 0;
    let output = 0;
    let reasoning = 0;
    let cacheRead = 0;
    let cacheWrite = 0;
    let total = 0;
    let cost = 0;
    let hasCost = false;
    let compactions = 0;

    const nextModelUsage = new Map<string, ModelTokenUsageEntry>();
    let branchProof: PiBranchProof | null = null;
    let nextPiMigration: CompactPiMigration | null = null;

    const trackMigration = this.sessionAccountingVersion < 2 && this.baseLeafEntryId !== "";
    const curAnchorKey = `${this.baseLeafEntryId}\0${this.baseStateRevision}`;
    const activeTargets =
      trackMigration && this.pendingMigrationPrefixTargets && this.pendingTargetsAnchorKey === curAnchorKey
        ? this.pendingMigrationPrefixTargets
        : null;

    const fullV2ByHash = new Map<string, Tuple10>();
    const fullV0ByHash = new Map<string, Tuple10>();
    const keyHashOwner = new Map<string, string>();
    let keyHashCollision = false;

    const paidMatchedAtOrBeforeBase = new Map<string, Tuple10>();
    let baseV2Snap: Map<string, Tuple10> | null = null;
    let baseV0Snap: Map<string, Tuple10> | null = null;
    let basePaidSnap: Map<string, Tuple10> | null = null;

    const checkPrefixTargetMatch = (kh: string) => {
      if (!activeTargets || paidMatchedAtOrBeforeBase.has(kh)) return;
      const want = activeTargets[kh];
      if (!want) return;
      const curV0 = fullV0ByHash.get(kh) ?? ZERO_TUPLE10;
      if (tuplesEqual10(curV0, want)) {
        paidMatchedAtOrBeforeBase.set(kh, cloneTuple10(fullV2ByHash.get(kh) ?? ZERO_TUPLE10));
      }
    };

    try {
      const sm = ctx?.sessionManager;
      const branch = sm?.getBranch?.();
      if (Array.isArray(branch)) {
        const entryIds: string[] = [];
        let pathHash = "";
        let depth = 0;
        let baseLeafFoundAtDepth = -1;
        let baseLeafPrefixHash = "";

        if (activeTargets) {
          for (const kh of Object.keys(activeTargets)) {
            checkPrefixTargetMatch(kh);
          }
        }

        for (let idx = 0; idx < branch.length; idx++) {
          const entry = branch[idx];
          if (!entry || typeof entry !== "object") continue;

          const entryId =
            typeof entry.id === "string" && entry.id.trim() !== ""
              ? entry.id.trim()
              : `idx-${idx}`;
          depth++;
          pathHash = stepBranchHash(pathHash, entryId);
          entryIds.push(entryId);

          if (entry.type === "compaction") {
            compactions++;
          } else {
            const usage =
              entry.type === "message" && entry.message?.role === "assistant"
                ? entry.message.usage
                : entry.type === "usage"
                  ? entry.usage
                  : undefined;
            if (usage && typeof usage === "object") {
              const uIn = typeof usage.input === "number" && usage.input > 0 ? usage.input : 0;
              const uOut = typeof usage.output === "number" && usage.output > 0 ? usage.output : 0;
              const uReas = extractReasoningTokens(usage);
              const uCR = typeof usage.cacheRead === "number" && usage.cacheRead > 0 ? usage.cacheRead : 0;
              const uCW = typeof usage.cacheWrite === "number" && usage.cacheWrite > 0 ? usage.cacheWrite : 0;

              // v2 fixed cacheWrite1h split: prevent double-counting cacheWrite1h inside cacheWrite5m.
              const hasExplicit5m = typeof usage.cacheWrite5m === "number";
              const raw1h = typeof usage.cacheWrite1h === "number" && usage.cacheWrite1h > 0 ? usage.cacheWrite1h : 0;
              const v2CW1h = hasExplicit5m ? raw1h : Math.min(uCW, raw1h);
              const v2CW5m = hasExplicit5m ? Math.max(0, usage.cacheWrite5m) : Math.max(0, uCW - v2CW1h);
              const v2CacheWrite = v2CW5m + v2CW1h;

              // Parallel v0 legacy split for zero-repricing migration evidence.
              const v0CW5m = hasExplicit5m && usage.cacheWrite5m > 0 ? usage.cacheWrite5m : uCW;
              const v0CW1h = raw1h;

              input += uIn;
              output += uOut;
              reasoning += uReas;
              cacheRead += uCR;
              cacheWrite += v2CacheWrite;
              const dimSum = uIn + uOut + uCR + v2CacheWrite;
              if (typeof usage.totalTokens === "number" && usage.totalTokens > 0) {
                total += Math.max(usage.totalTokens, dimSum);
              } else {
                total += dimSum;
              }
              if (typeof usage.cost?.total === "number") {
                cost += usage.cost.total;
                hasCost = true;
              }

              // Classify EACH assistant message individually against >200,000 prompt threshold.
              const msgModel =
                (typeof entry.message?.model === "string" && entry.message.model.trim()) ||
                (typeof entry.model === "string" && entry.model.trim()) ||
                this.model.id;
              if (msgModel) {
                let bucket = nextModelUsage.get(msgModel);
                if (!bucket) {
                  bucket = { normal: emptyTokenVector(), longContext: emptyTokenVector() };
                  nextModelUsage.set(msgModel, bucket);
                }
                const promptV2 = uIn + uCR + v2CW5m + v2CW1h;
                const isLongV2 = promptV2 > LONG_CONTEXT_THRESHOLD;
                const target = isLongV2 ? bucket.longContext : bucket.normal;
                target.uncachedInput += uIn;
                target.output += uOut;
                target.cacheRead += uCR;
                target.cacheWrite5m += v2CW5m;
                if (v2CW1h > 0) {
                  target.cacheWrite1h = (target.cacheWrite1h ?? 0) + v2CW1h;
                }

                if (trackMigration && baseLeafFoundAtDepth === -1) {
                  const sanModel = sanitizeExternalModelIdentifier(msgModel, "model");
                  if (sanModel) {
                    const kh = piModelKeyHash24(sanModel);
                    const prevOwner = keyHashOwner.get(kh);
                    if (prevOwner && prevOwner !== sanModel) {
                      keyHashCollision = true;
                    } else {
                      keyHashOwner.set(kh, sanModel);
                    }
                    let tV2 = fullV2ByHash.get(kh);
                    if (!tV2) {
                      tV2 = cloneTuple10(ZERO_TUPLE10);
                      fullV2ByHash.set(kh, tV2);
                    }
                    addToTuple10(tV2, isLongV2, uIn, uOut, uCR, v2CW5m, v2CW1h);

                    const promptV0 = uIn + uCR + v0CW5m + v0CW1h;
                    const isLongV0 = promptV0 > LONG_CONTEXT_THRESHOLD;
                    let tV0 = fullV0ByHash.get(kh);
                    if (!tV0) {
                      tV0 = cloneTuple10(ZERO_TUPLE10);
                      fullV0ByHash.set(kh, tV0);
                    }
                    addToTuple10(tV0, isLongV0, uIn, uOut, uCR, v0CW5m, v0CW1h);

                    checkPrefixTargetMatch(kh);
                  }
                }
              }
            }
          }

          if (this.baseLeafEntryId !== "" && entryId === this.baseLeafEntryId) {
            baseLeafFoundAtDepth = depth;
            baseLeafPrefixHash = pathHash;
            if (trackMigration) {
              baseV2Snap = new Map<string, Tuple10>();
              for (const [k, v] of fullV2ByHash.entries()) baseV2Snap.set(k, cloneTuple10(v));
              baseV0Snap = new Map<string, Tuple10>();
              for (const [k, v] of fullV0ByHash.entries()) baseV0Snap.set(k, cloneTuple10(v));
              basePaidSnap = new Map<string, Tuple10>();
              for (const [k, v] of paidMatchedAtOrBeforeBase.entries()) basePaidSnap.set(k, cloneTuple10(v));
            }
          }
        }

        const leafEntryId = entryIds.length > 0 ? entryIds[entryIds.length - 1]! : "";
        const recentAncestorIds =
          entryIds.length > MAX_RECENT_ANCESTORS
            ? entryIds.slice(entryIds.length - MAX_RECENT_ANCESTORS)
            : entryIds;

        // Build compact pi_migration object when baseLeafEntryId was found on the active branch.
        if (trackMigration && baseLeafFoundAtDepth > 0 && baseV2Snap && baseV0Snap && basePaidSnap) {
          if (keyHashCollision) {
            nextPiMigration = { incomplete: true, budget_exceeded: true };
          } else {
            const baseSameAsCurrent = leafEntryId === this.baseLeafEntryId && baseLeafFoundAtDepth === depth;
            const entries: Record<string, CompactPiMigrationEntry> = Object.create(null);
            const allKeys = new Set<string>([
              ...baseV2Snap.keys(),
              ...baseV0Snap.keys(),
              ...(activeTargets ? Object.keys(activeTargets) : []),
            ]);
            for (const kh of Array.from(allKeys).sort()) {
              const v2 = baseV2Snap.get(kh) ?? ZERO_TUPLE10;
              const v0 = baseV0Snap.get(kh) ?? ZERO_TUPLE10;
              const ent: CompactPiMigrationEntry = {};
              if (!baseSameAsCurrent && (!isTuple10Zero(v2) || !tuplesEqual10(v0, v2))) {
                ent.v2 = cloneTuple10(v2);
              }
              if (!tuplesEqual10(v0, v2)) {
                ent.v0 = cloneTuple10(v0);
              }
              if (activeTargets && Object.prototype.hasOwnProperty.call(activeTargets, kh)) {
                const targetTuple = activeTargets[kh]!;
                const h = piVectorHash16(targetTuple);
                const matchedV2 = basePaidSnap.get(kh);
                ent.paid = matchedV2 ? { h, m: true, v: cloneTuple10(matchedV2) } : { h, m: false };
              }
              if (Object.keys(ent).length > 0) {
                entries[kh] = ent;
              }
            }
            nextPiMigration = {};
            if (baseSameAsCurrent) {
              nextPiMigration.base_leaf_same_as_current = true;
            }
            if (Object.keys(entries).length > 0) {
              nextPiMigration.entries = entries;
            }
          }
        }

        // Reverse scan via official getBranch(baseLeafEntryId) when baseLeaf is NOT on current branch.
        let targetIsBaseAncestor = false;
        let reverseScanComplete = false;
        if (baseLeafFoundAtDepth === -1 && this.baseLeafEntryId !== "" && typeof sm?.getBranch === "function") {
          try {
            const revBranch = sm.getBranch(this.baseLeafEntryId);
            if (Array.isArray(revBranch) && revBranch.length > 0) {
              let revHash = "";
              for (let rIdx = 0; rIdx < revBranch.length; rIdx++) {
                const rEntry = revBranch[rIdx];
                if (!rEntry || typeof rEntry !== "object") continue;
                const rId =
                  typeof rEntry.id === "string" && rEntry.id.trim() !== ""
                    ? rEntry.id.trim()
                    : `idx-${rIdx}`;
                revHash = stepBranchHash(revHash, rId);
                if (leafEntryId !== "" && rId === leafEntryId && revHash === pathHash) {
                  targetIsBaseAncestor = true;
                  break;
                }
              }
              reverseScanComplete = true;
            }
          } catch {
            reverseScanComplete = false;
          }
        }

        if (depth > 0 || this.baseStateRevision > 0 || this.baseLeafEntryId !== "") {
          branchProof = {
            baseStateRevision: this.baseStateRevision,
            baseLeafEntryId: this.baseLeafEntryId,
            leafEntryId,
            branchDepth: depth,
            branchPathHash: pathHash,
            recentAncestorIds,
            baseLeafFoundAtDepth,
            baseLeafPrefixHash,
            branchScanComplete: true,
            targetIsBaseAncestor,
            reverseScanComplete,
          };
        }
      }
    } catch {
      /* ignore */
    }

    // Cap modelUsage to MAX_MODEL_USAGE_ENTRIES (32) keeping highest-token models and active model,
    // recording modelUsageIncomplete whenever any entry is dropped.
    let truncated = false;
    if (nextModelUsage.size > MAX_MODEL_USAGE_ENTRIES) {
      truncated = true;
      const sorted = Array.from(nextModelUsage.entries()).sort((a, b) => {
        if (a[0] === this.model.id) return -1;
        if (b[0] === this.model.id) return 1;
        return totalTokensInEntry(b[1]) - totalTokensInEntry(a[1]);
      });
      nextModelUsage.clear();
      for (const [k, v] of sorted.slice(0, MAX_MODEL_USAGE_ENTRIES)) {
        nextModelUsage.set(k, v);
      }
    }

    this.inputTokens = input;
    this.outputTokens = output;
    this.reasoningTokens = reasoning;
    this.cacheReadTokens = cacheRead;
    this.cacheWriteTokens = cacheWrite;
    this.totalTokens = Math.max(total, input + output + cacheRead + cacheWrite);
    this.totalCostUsd = cost;
    this.hasCost = hasCost;
    this.compactions = compactions;
    this.modelUsage = nextModelUsage;
    this.modelUsageIncomplete = truncated;
    this.piMigration = nextPiMigration;
    this.branchProof = branchProof;
  }

  refreshMcpReadOnly(pi: any): void {
    const servers = safeCall(() => pi?.getMcpServers?.());
    if (!Array.isArray(servers)) {
      return;
    }
    const seen = new Set<string>();
    const names: string[] = [];
    let nonSelfTotal = 0;
    for (const item of servers) {
      let rawName = "";
      if (typeof item === "string") {
        rawName = item.trim();
      } else if (item && typeof item === "object") {
        rawName =
          (typeof item.name === "string" && item.name.trim()) ||
          (typeof item.serverName === "string" && item.serverName.trim()) ||
          (typeof item.id === "string" && item.id.trim()) ||
          "";
      }
      if (rawName && rawName.toLowerCase() === "agent-hud") {
        continue;
      }
      nonSelfTotal++;
      if (!rawName) continue;
      const safe = redactMcpServerName(rawName);
      if (!safe || safe.toLowerCase() === "agent-hud") continue;
      if (!seen.has(safe)) {
        seen.add(safe);
        names.push(safe);
      }
    }
    names.sort();
    this.mcpServerNames = names.slice(0, MAX_MCP_SERVERS);
    this.mcpServerCount = nonSelfTotal;
  }

  private recordMcpUsedServer(rawServer: string): void {
    const safe = redactMcpServerName(rawServer);
    if (!safe || safe.toLowerCase() === "agent-hud") return;
    const filtered = this.mcpUsedServers.filter((s) => s !== safe);
    this.mcpUsedServers = [safe, ...filtered].slice(0, MAX_MCP_SERVERS);
  }

  private recordMcpRecentError(entry: ToolEntry, now: number): void {
    const copy: ToolEntry = { ...entry };
    const filtered = this.mcpRecentErrors.filter(
      (e) => e.id !== copy.id && now - e.completedAtMs <= MCP_ERROR_RETENTION_MAX_MS,
    );
    this.mcpRecentErrors = [copy, ...filtered].slice(0, MAX_MCP_SERVERS);
  }

  private pruneMcpRecentErrors(now: number): void {
    if (this.mcpRecentErrors.length === 0) return;
    this.mcpRecentErrors = this.mcpRecentErrors.filter(
      (e) => e.completedAtMs > 0 && now - e.completedAtMs >= 0 && now - e.completedAtMs <= MCP_ERROR_RETENTION_MAX_MS,
    );
  }

  clearRateLimitCache(): void {
    this.rateLimitHeaders = undefined;
    this.rateLimitStatus = undefined;
    this.rateLimitObservedAtMs = undefined;
  }

  onModelSelect(model: { id?: string; name?: string; provider?: string; baseUrl?: string } | undefined): void {
    this.setModelFields(model, true);
  }

  private setModelFields(
    model: { id?: string; name?: string; provider?: string; baseUrl?: string } | undefined,
    clearOnChange: boolean,
  ): void {
    const nextId = typeof model?.id === "string" ? model.id : "";
    const nextName = typeof model?.name === "string" && model.name ? model.name : nextId;
    const nextProvider = typeof model?.provider === "string" ? model.provider : "";
    if (typeof model?.baseUrl === "string" && model.baseUrl.trim() !== "") {
      this.gatewayHost = extractSafeGatewayHost(model.baseUrl);
    }

    const changed = nextId !== this.model.id || nextProvider !== this.model.provider;
    this.model.id = nextId;
    this.model.displayName = nextName;
    this.model.provider = nextProvider;
    if (clearOnChange && changed) {
      this.clearRateLimitCache();
      this.speedTokSec = 0;
      this.context = null;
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

  onProviderResponse(status: number, headers: Record<string, string>, urlOrHost?: string): void {
    if (urlOrHost) {
      const host = extractSafeGatewayHost(urlOrHost);
      if (host) this.gatewayHost = host;
    }
    const filtered = filterRateLimitHeaders(headers);
    if (Object.keys(filtered).length > 0 || status === 429) {
      this.rateLimitStatus = status;
      this.rateLimitHeaders = filtered;
      // Capture observation timestamp ONCE when provider response arrives; redraws NEVER refresh this.
      this.rateLimitObservedAtMs = this.nowFn();
    }
  }

  onAgentStart(): void {
    this.agentWorking = true;
    if (this.pendingConfirmations === 0) {
      this.runState = "working";
    }
  }

  /** Terminates any orphaned running tools when an agent run ends and folds them into lifetime counters. */
  onAgentEnd(): void {
    const now = this.nowFn();
    this.activeThinking = false;
    this.streamInFlight = false;
    this.liveSpeed = undefined;
    for (const entry of this.tools) {
      if (entry.running) {
        entry.running = false;
        entry.completedAtMs = now;
        entry.durationMs = Math.max(0, now - entry.startMs);
        this.incrementLifetimeCounter(entry.id, entry.category, entry.hasError);
      }
    }
  }

  onAgentSettled(): void {
    this.agentWorking = false;
    this.activeThinking = false;
    this.streamInFlight = false;
    this.liveSpeed = undefined;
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

  /** Records the exact turn_start timestamp for one-shot consumption by the next assistant message_start. */
  onTurnStart(): void {
    this.hasTurnStart = true;
    this.turnStartMs = this.nowFn();
  }

  onMessageStart(role: string | undefined): void {
    if (role !== "assistant") return;
    const now = this.nowFn();
    this.streamStartMs = this.hasTurnStart ? this.turnStartMs : now;
    this.hasTurnStart = false;
    this.streamInFlight = true;
    this.streamFirstTokenMs = 0;
    this.streamTtftMs = 0;
    this.streamTtftProvenance = "unavailable";
    this.streamChars = 0;
    this.streamOutputWatermark = 0;
    this.streamHasTrueDelta = false;
    this.streamWindow = [];
    this.liveSpeed = undefined;
  }

  onMessageUpdate(role: string | undefined, assistantEvent: any, message?: any): boolean {
    if (role !== "assistant" || !assistantEvent) return false;
    const now = this.nowFn();
    const t = assistantEvent.type;
    if (t === "thinking_delta" || t === "thinking_start") {
      this.activeThinking = true;
    } else if (t === "text_delta" || t === "text_start") {
      this.activeThinking = false;
    }

    const delta = typeof assistantEvent.delta === "string" ? assistantEvent.delta : "";
    const partialOutRaw = assistantEvent?.partial?.usage?.output ?? message?.usage?.output;
    const hasPartialOutAdvance =
      typeof partialOutRaw === "number" &&
      Number.isFinite(partialOutRaw) &&
      partialOutRaw > this.streamOutputWatermark;

    const hasContent = delta.length > 0 || hasPartialOutAdvance;
    if (!hasContent) {
      return false;
    }

    // Record measured TTFT strictly on first non-empty delta or real partial output advance.
    if (this.streamFirstTokenMs === 0) {
      this.streamFirstTokenMs = now;
      if (this.streamStartMs > 0 && now >= this.streamStartMs && now - this.streamStartMs <= SPEED_MAX_SPAN_MS) {
        this.streamTtftMs = now - this.streamStartMs;
        this.streamTtftProvenance = "measured";
      }
    }

    if (hasPartialOutAdvance) {
      this.streamOutputWatermark = partialOutRaw;
      this.streamHasTrueDelta = true;
      this.streamWindow.push({ tsMs: now, outTok: partialOutRaw });
      const cutoff = now - SPEED_SLIDING_WINDOW_MS;
      while (this.streamWindow.length > 2 && this.streamWindow[1]!.tsMs < cutoff) {
        this.streamWindow.shift();
      }
      const elapsedMs = now - (this.streamFirstTokenMs || this.streamStartMs);
      if (elapsedMs >= SPEED_MIN_DENOM_MS) {
        let rate = 0;
        if (this.streamWindow.length >= 2) {
          const first = this.streamWindow[0]!;
          const last = this.streamWindow[this.streamWindow.length - 1]!;
          const winMs = last.tsMs - first.tsMs;
          const winTok = last.outTok - first.outTok;
          if (winMs >= SPEED_MIN_DENOM_MS && winTok > 0) {
            rate = (winTok * 1000) / winMs;
          }
        }
        if (rate <= 0) {
          rate = (partialOutRaw * 1000) / Math.max(elapsedMs, SPEED_MIN_DENOM_MS);
        }
        if (Number.isFinite(rate) && rate > 0) {
          this.liveSpeed = {
            tokSec: rate,
            provenance: "measured",
            observedAtMs: now,
          };
          this.speedTokSec = Math.round(rate * 10) / 10;
        }
      }
      return true;
    }

    this.streamChars += delta.length;
    if (!this.streamHasTrueDelta) {
      const elapsedMs = now - (this.streamFirstTokenMs || this.streamStartMs);
      if (elapsedMs >= 250) {
        const denomMs = Math.max(elapsedMs, SPEED_MIN_DENOM_MS);
        const rate = ((this.streamChars / 4) * 1000) / denomMs;
        if (Number.isFinite(rate) && rate > 0) {
          this.liveSpeed = {
            tokSec: rate,
            provenance: "estimated",
            observedAtMs: now,
          };
          this.speedTokSec = Math.round(rate * 10) / 10;
        }
      }
    }
    return true;
  }

  onMessageEnd(message: any, ctx: any): void {
    if (message?.role !== "assistant") return;
    const now = this.nowFn();
    this.activeThinking = false;
    this.streamInFlight = false;
    this.liveSpeed = undefined;

    const usage = message.usage;
    if (
      usage &&
      typeof usage === "object" &&
      typeof usage.output === "number" &&
      usage.output > 0 &&
      this.streamStartMs > 0
    ) {
      const genStart = this.streamFirstTokenMs > 0 ? this.streamFirstTokenMs : this.streamStartMs;
      const effectiveGenMs = now - genStart;
      const spanMs = now - this.streamStartMs;
      if (effectiveGenMs >= 0 && spanMs > 0 && spanMs <= SPEED_MAX_SPAN_MS) {
        const denomMs = Math.max(effectiveGenMs, SPEED_MIN_DENOM_MS);
        const rate = (usage.output * 1000) / denomMs;
        if (Number.isFinite(rate) && rate > 0) {
          const ttftMs = this.streamTtftMs > 0 ? this.streamTtftMs : 0;
          const ttftProvenance: SpeedProvenance = ttftMs > 0 ? this.streamTtftProvenance : "unavailable";
          this.speedSamples.push({
            outputTokens: usage.output,
            effectiveGenMs,
            spanMs,
            ttftMs,
            ttftProvenance,
            provenance: "measured",
            completedAtMs: now,
          });
          if (this.speedSamples.length > MAX_SPEED_SAMPLES) {
            this.speedSamples.shift();
          }
          this.speedTokSec = Math.round(rate * 10) / 10;
        }
      }
    }

    this.streamStartMs = 0;
    this.streamFirstTokenMs = 0;
    this.streamTtftMs = 0;
    this.streamTtftProvenance = "unavailable";

    this.refreshUsageFromBranch(ctx);
    this.refreshContextUsage(ctx);
  }

  onToolExecutionStart(toolCallId: string, toolName: string, args: any): void {
    const now = this.nowFn();
    const rawId = typeof toolCallId === "string" ? toolCallId.trim() : "";
    const rawName = typeof toolName === "string" ? toolName.trim() : "";
    const isAnon = rawId === "";
    const safeId = isAnon ? `pi-call-${++this.toolSeq}-${now}` : sanitizeExternalToolCallID(rawId);
    const matchKey = isAnon ? `name:${rawName}` : `id:${rawId}`;

    const { displayName, isMcp, category, mcpServer } = classifyPiTool(rawName, args);
    if (isMcp && mcpServer) {
      this.recordMcpUsedServer(mcpServer);
    }
    const target = extractToolTarget(args);
    this.tools.unshift({
      id: safeId,
      matchKey,
      isAnon,
      name: displayName,
      target,
      running: true,
      startMs: now,
      completedAtMs: 0,
      durationMs: 0,
      hasError: false,
      isMcp,
      category,
    });
    if (this.tools.length > MAX_TRACKED_TOOLS) {
      this.tools.length = MAX_TRACKED_TOOLS;
    }
  }

  onToolExecutionEnd(toolCallId: string, toolName: string, isError: boolean, durationMs?: number): void {
    const now = this.nowFn();
    const rawId = typeof toolCallId === "string" ? toolCallId.trim() : "";
    const rawName = typeof toolName === "string" ? toolName.trim() : "";
    const { displayName, isMcp, category, mcpServer } = classifyPiTool(rawName, undefined);
    if (isMcp && mcpServer) {
      this.recordMcpUsedServer(mcpServer);
    }

    let idx = -1;
    if (rawId !== "") {
      const wantKey = `id:${rawId}`;
      const safeId = sanitizeExternalToolCallID(rawId);
      idx = this.tools.findIndex((t) => t.matchKey === wantKey || t.id === safeId);
    }
    if (idx < 0 && rawName !== "") {
      const wantNameKey = `name:${rawName}`;
      // Prefer exact raw-name match on anonymous running tool (handles colliding redacted display names).
      idx = this.tools.findIndex((t) => t.running && t.matchKey === wantNameKey);
      if (idx < 0) {
        idx = this.tools.findIndex((t) => t.running && (t.name === displayName || t.name === rawName));
      }
    }
    if (idx < 0 && rawId === "" && rawName === "") {
      // Conservative unnamed end: close only when exactly one running anonymous tool exists.
      const anonRunning = this.tools
        .map((t, i) => ({ t, i }))
        .filter(({ t }) => t.running && t.isAnon);
      if (anonRunning.length === 1) {
        idx = anonRunning[0]!.i;
      }
    }

    if (idx >= 0) {
      const entry = this.tools[idx]!;
      const wasRunning = entry.running;
      entry.running = false;
      entry.hasError = Boolean(isError);
      entry.completedAtMs = now;
      entry.durationMs = typeof durationMs === "number" ? durationMs : Math.max(0, now - entry.startMs);
      if (entry.isMcp && entry.hasError) {
        this.recordMcpRecentError(entry, now);
      }
      if (wasRunning) {
        this.incrementLifetimeCounter(entry.id, entry.category, entry.hasError);
      }
      return;
    }

    // End arrived without matching tracked start (e.g., evicted): still record chip & lifetime counter with opaque/sanitized ID.
    const safeId = rawId !== "" ? sanitizeExternalToolCallID(rawId) : `pi-call-${++this.toolSeq}-${now}`;
    const entry: ToolEntry = {
      id: safeId,
      matchKey: rawId !== "" ? `id:${rawId}` : `name:${rawName}`,
      isAnon: rawId === "",
      name: displayName,
      target: "",
      running: false,
      startMs: now,
      completedAtMs: now,
      durationMs: typeof durationMs === "number" ? durationMs : 0,
      hasError: Boolean(isError),
      isMcp,
      category,
    };
    this.tools.unshift(entry);
    if (this.tools.length > MAX_TRACKED_TOOLS) {
      this.tools.length = MAX_TRACKED_TOOLS;
    }
    if (entry.isMcp && entry.hasError) {
      this.recordMcpRecentError(entry, now);
    }
    this.incrementLifetimeCounter(safeId, category, Boolean(isError));
  }

  private incrementLifetimeCounter(id: string, category: "tool" | "mcp" | "agent", hasError: boolean): void {
    if (id) {
      if (this.countedCompletedSet.has(id)) return;
      this.countedCompletedSet.add(id);
      this.countedCompletedIds.push(id);
      if (this.countedCompletedIds.length > MAX_COUNTED_IDS) {
        const evicted = this.countedCompletedIds.shift();
        if (evicted) this.countedCompletedSet.delete(evicted);
      }
    }
    if (category === "mcp") {
      this.mcpCompleted++;
      if (hasError) this.mcpErrors++;
    } else if (category === "agent") {
      this.agentsCompleted++;
    } else {
      this.toolsCompleted++;
    }
  }

  private buildSpeedPayload(): Record<string, unknown> | undefined {
    let totalOut = 0;
    let totalDenomMs = 0;
    for (const s of this.speedSamples) {
      const denom = Math.max(s.effectiveGenMs, SPEED_MIN_DENOM_MS);
      totalOut += s.outputTokens;
      totalDenomMs += denom;
    }
    const sampleCount = this.speedSamples.length;
    const sessionAvgTokSec = sampleCount > 0 && totalDenomMs > 0 ? (totalOut * 1000) / totalDenomMs : 0;

    let currentTokSec = 0;
    let currentProvenance: SpeedProvenance = "unavailable";
    let ttftMs = 0;
    let ttftProvenance: SpeedProvenance = "unavailable";

    if (this.streamInFlight) {
      if (this.streamTtftMs > 0 && this.streamTtftProvenance !== "unavailable") {
        ttftMs = this.streamTtftMs;
        ttftProvenance = this.streamTtftProvenance;
      }
      if (this.liveSpeed && this.liveSpeed.tokSec > 0) {
        currentTokSec = this.liveSpeed.tokSec;
        currentProvenance = this.liveSpeed.provenance;
      }
    } else if (sampleCount > 0) {
      const last = this.speedSamples[sampleCount - 1]!;
      const denom = Math.max(last.effectiveGenMs, SPEED_MIN_DENOM_MS);
      currentTokSec = (last.outputTokens * 1000) / denom;
      currentProvenance = last.provenance;
      if (last.ttftMs > 0 && last.ttftProvenance !== "unavailable") {
        ttftMs = last.ttftMs;
        ttftProvenance = last.ttftProvenance;
      }
    }

    if (currentTokSec <= 0 && sessionAvgTokSec <= 0 && ttftMs <= 0) {
      return undefined;
    }

    return {
      currentTokSec,
      currentProvenance,
      sessionAvgTokSec,
      sampleCount,
      ttftMs,
      ttftProvenance,
      inFlight: this.streamInFlight,
      inFlightStartMs: this.streamInFlight ? this.streamStartMs : 0,
    };
  }

  private serializeModelUsage(
    maxEntries = MAX_MODEL_USAGE_ENTRIES,
  ): { usage: Record<string, unknown> | undefined; truncated: boolean } {
    if (this.modelUsage.size === 0) return { usage: undefined, truncated: false };
    // Null-prototype object ensures special keys like "__proto__" are serialized as own properties.
    const out: Record<string, unknown> = Object.create(null);
    let count = 0;
    let truncated = false;
    for (const [rawModelId, entry] of this.modelUsage.entries()) {
      if (count >= maxEntries) {
        truncated = true;
        break;
      }
      const modelId = sanitizeExternalModelIdentifier(rawModelId, "model");
      if (!modelId) continue;
      const obj: Record<string, unknown> = {};
      if (!isTokenVectorZero(entry.normal)) {
        obj.normal = { ...entry.normal };
      }
      if (!isTokenVectorZero(entry.longContext)) {
        obj.longContext = { ...entry.longContext };
      }
      if (Object.keys(obj).length > 0) {
        if (Object.prototype.hasOwnProperty.call(out, modelId)) {
          const prev = out[modelId] as { normal?: TokenPricingVector; longContext?: TokenPricingVector };
          if (obj.normal) {
            const n = obj.normal as TokenPricingVector;
            const p = prev.normal ?? emptyTokenVector();
            prev.normal = {
              uncachedInput: p.uncachedInput + n.uncachedInput,
              output: p.output + n.output,
              cacheRead: p.cacheRead + n.cacheRead,
              cacheWrite5m: p.cacheWrite5m + n.cacheWrite5m,
              ...(p.cacheWrite1h || n.cacheWrite1h ? { cacheWrite1h: (p.cacheWrite1h ?? 0) + (n.cacheWrite1h ?? 0) } : {}),
            };
          }
          if (obj.longContext) {
            const l = obj.longContext as TokenPricingVector;
            const p = prev.longContext ?? emptyTokenVector();
            prev.longContext = {
              uncachedInput: p.uncachedInput + l.uncachedInput,
              output: p.output + l.output,
              cacheRead: p.cacheRead + l.cacheRead,
              cacheWrite5m: p.cacheWrite5m + l.cacheWrite5m,
              ...(p.cacheWrite1h || l.cacheWrite1h ? { cacheWrite1h: (p.cacheWrite1h ?? 0) + (l.cacheWrite1h ?? 0) } : {}),
            };
          }
        } else {
          out[modelId] = obj;
          count++;
        }
      }
    }
    return { usage: Object.keys(out).length > 0 ? out : undefined, truncated };
  }

  toPayload(
    width: number,
    gitBranch?: string | null,
    layoutMeta?: { surface?: string; terminalHeight?: number; hasExtensionStatus?: boolean },
  ): Record<string, unknown> | null {
    const now = this.nowFn();
    const durationSec = Math.max(0, Math.floor((now - this.sessionStartMs) / 1000));

    const payload: Record<string, unknown> = {
      session_id: this.sessionId,
      session_name: this.sessionName,
      cwd: this.cwd,
      terminal_width: width,
      host_version: this.hostVersion,
      duration_sec: durationSec,
      compactions: this.compactions,
      usage_accounting_version: 2,
      status: {
        state: this.runState,
        pending_confirmations: this.pendingConfirmations,
        active_thinking: this.activeThinking,
      },
      model: {
        id: sanitizeExternalModelIdentifier(this.model.id, "model"),
        display_name: sanitizeExternalModelIdentifier(this.model.displayName, "model"),
        provider: sanitizeExternalModelIdentifier(this.model.provider, "provider"),
        thinking_level: redactText(this.model.thinkingLevel),
      },
      sanitized_identifiers: true,
    };

    if (layoutMeta?.surface) {
      payload.surface = layoutMeta.surface;
    }
    if (typeof layoutMeta?.terminalHeight === "number" && layoutMeta.terminalHeight > 0) {
      payload.terminal_height = Math.floor(layoutMeta.terminalHeight);
    }
    if (typeof layoutMeta?.hasExtensionStatus === "boolean") {
      payload.has_extension_status = layoutMeta.hasExtensionStatus;
    }

    if (this.gatewayHost) {
      payload.gateway_host = this.gatewayHost;
    }

    if (this.context) {
      payload.context = {
        used_tokens: this.context.usedTokens,
        max_tokens: this.context.maxTokens,
        used_percentage: this.context.usedPercentage,
      };
    }

    if (this.totalTokens > 0 || this.cacheWriteTokens > 0 || this.reasoningTokens > 0 || this.hasCost || this.speedTokSec > 0) {
      const usageObj: Record<string, unknown> = {
        input_tokens: this.inputTokens,
        output_tokens: this.outputTokens,
        cache_read_tokens: this.cacheReadTokens,
        cache_write_tokens: this.cacheWriteTokens,
        total_tokens: this.totalTokens,
        total_cost_usd: this.hasCost ? this.totalCostUsd : undefined,
        speed_tok_sec: this.speedTokSec,
      };
      if (this.reasoningTokens > 0) {
        usageObj.reasoning_tokens = this.reasoningTokens;
      }
      payload.usage = usageObj;
    }

    const speedPayload = this.buildSpeedPayload();
    if (speedPayload) {
      payload.speed = speedPayload;
    }

    const serializedUsage = this.serializeModelUsage(MAX_MODEL_USAGE_ENTRIES);
    let usageIncomplete = this.modelUsageIncomplete || serializedUsage.truncated;
    if (serializedUsage.usage) {
      payload.model_usage = serializedUsage.usage;
    }
    if (usageIncomplete) {
      payload.model_usage_incomplete = true;
    }
    if (this.sessionAccountingVersion < 2 && this.piMigration) {
      payload.pi_migration = cloneCompactPiMigration(this.piMigration);
    }

    if (this.branchProof) {
      payload.branch_proof = { ...this.branchProof };
    }

    this.pruneMcpRecentErrors(now);
    if (this.tools.length > 0 || this.mcpRecentErrors.length > 0) {
      // Reserve up to 2 slots in the 6-slot IPC tools[] slice for the newest 60s MCP errors
      // even when 6 concurrent running tools saturate capacity.
      const reservedErrs: ToolEntry[] = [];
      const seenIds = new Set<string>();
      for (const e of this.mcpRecentErrors) {
        if (reservedErrs.length >= MAX_RESERVED_MCP_ERROR_SLOTS) break;
        if (!seenIds.has(e.id)) {
          seenIds.add(e.id);
          reservedErrs.push(e);
        }
      }
      const remainingSlots = Math.max(0, MAX_PAYLOAD_TOOLS - reservedErrs.length);
      const running: ToolEntry[] = [];
      const completed: ToolEntry[] = [];
      for (const t of this.tools) {
        if (seenIds.has(t.id)) continue;
        if (t.running) {
          running.push(t);
        } else {
          completed.push(t);
        }
      }
      const otherSelected = [...running, ...completed].slice(0, remainingSlots);
      const ordered = [
        ...otherSelected.filter((t) => t.running),
        ...reservedErrs,
        ...otherSelected.filter((t) => !t.running),
      ].slice(0, MAX_PAYLOAD_TOOLS);

      if (ordered.length > 0) {
        payload.tools = ordered.map((t) => ({
          id: t.id,
          name: t.name,
          target: t.target,
          running: t.running,
          started_at_ms: t.startMs,
          completed_at_ms: t.completedAtMs,
          duration_ms: t.running ? Math.max(0, now - t.startMs) : t.durationMs,
          count: 1,
          has_error: t.hasError,
          is_mcp: t.isMcp,
          category: t.category,
        }));
      }
    }

    if (this.toolsCompleted > 0 || this.mcpCompleted > 0 || this.mcpErrors > 0 || this.agentsCompleted > 0) {
      payload.activity = {
        tools_completed: this.toolsCompleted,
        mcp_completed: this.mcpCompleted,
        mcp_errors: this.mcpErrors,
        agents_completed: this.agentsCompleted,
      };
    }

    if (this.mcpServerCount > 0 || this.mcpServerNames.length > 0 || this.mcpUsedServers.length > 0) {
      const mcpObj: Record<string, unknown> = {};
      if (this.mcpServerCount > 0) {
        mcpObj.server_count = this.mcpServerCount;
      }
      if (this.mcpServerNames.length > 0) {
        mcpObj.server_names = [...this.mcpServerNames];
      }
      if (this.mcpUsedServers.length > 0) {
        mcpObj.used_servers = [...this.mcpUsedServers];
      }
      payload.mcp = mcpObj;
    }

    if (typeof gitBranch === "string" && gitBranch.trim() !== "") {
      payload.git_branch = gitBranch.trim();
    }

    if (this.rateLimitHeaders && Object.keys(this.rateLimitHeaders).length > 0) {
      payload.rate_limit_headers = { ...this.rateLimitHeaders };
      if (this.rateLimitStatus !== undefined) {
        payload.rate_limit_status = this.rateLimitStatus;
      }
      if (this.rateLimitObservedAtMs !== undefined) {
        payload.rate_limit_observed_at_ms = this.rateLimitObservedAtMs;
      }
    } else if (this.rateLimitStatus === 429) {
      payload.rate_limit_status = 429;
      if (this.rateLimitObservedAtMs !== undefined) {
        payload.rate_limit_observed_at_ms = this.rateLimitObservedAtMs;
      }
    }

    // 4-stage unconditional <= 60 KiB (61,440 B < 64 KiB) full-envelope UTF-8 byte guard.
    // All incomplete / budget_exceeded flags are written BEFORE the final byte check.
    const fitsBudget = (): boolean => Buffer.byteLength(JSON.stringify(payload), "utf8") <= MAX_PAYLOAD_BYTES;

    // Stage 1: Prefer degrading pi_migration.entries to {incomplete: true, budget_exceeded: true} to preserve model_usage.
    if (!fitsBudget() && payload.pi_migration) {
      payload.pi_migration = { incomplete: true, budget_exceeded: true };
    }

    // Stage 2: Trim model_usage progressively down to cap=0 (marking model_usage_incomplete BEFORE re-checking).
    if (!fitsBudget() && payload.model_usage) {
      payload.model_usage_incomplete = true;
      for (const cap of [16, 8, 4, 2, 1, 0]) {
        if (cap === 0) {
          delete payload.model_usage;
        } else {
          const capped = this.serializeModelUsage(cap);
          if (capped.usage) {
            payload.model_usage = capped.usage;
          } else {
            delete payload.model_usage;
          }
        }
        if (fitsBudget()) break;
      }
    }

    // Stage 3: Trim/omit display-only optional metadata without ever mutating billing identity or integrity fields
    // (session_id, model.id, model.provider, branch_proof, usage_accounting_version, model_usage_incomplete, pi_migration).
    if (!fitsBudget()) {
      if (typeof payload.session_name === "string" && Buffer.byteLength(payload.session_name, "utf8") > 256) {
        payload.session_name = truncateUtf8Bytes(payload.session_name, 256);
      }
      if (!fitsBudget()) delete payload.session_name;
      if (!fitsBudget()) delete payload.git_branch;
      if (!fitsBudget() && payload.model && typeof payload.model === "object") {
        const mObj = payload.model as Record<string, unknown>;
        delete mObj.display_name;
        if (!fitsBudget()) {
          delete mObj.thinking_level;
          delete mObj.route_tag;
        }
      }
      if (!fitsBudget()) {
        for (const optKey of [
          "rate_limit_headers",
          "rate_limit_status",
          "rate_limit_observed_at_ms",
          "tools",
          "mcp",
          "activity",
          "speed",
        ]) {
          delete payload[optKey];
          if (fitsBudget()) break;
        }
      }
    }

    // Stage 4: Final UTF-8 byte re-check after all flags are in place -> fail-closed null if still > 61,440 B.
    if (!fitsBudget()) {
      return null;
    }

    return payload;
  }
}

function classifyPiTool(
  rawName: string,
  args: any,
): { displayName: string; isMcp: boolean; category: "tool" | "mcp" | "agent"; mcpServer: string } {
  const name = (rawName ?? "").trim();
  const low = name.toLowerCase();
  if (low === "agent" || low === "task" || low === "invoke_subagent") {
    const role = typeof args?.role === "string" && args.role.trim()
      ? redactSensitive(args.role)
      : typeof args?.subagent_type === "string" && args.subagent_type.trim()
        ? redactSensitive(args.subagent_type)
        : redactSensitive(name);
    return { displayName: role || "agent", isMcp: false, category: "agent", mcpServer: "" };
  }
  if (low === "call_mcp_tool") {
    const rawSrv = typeof args?.ServerName === "string" ? args.ServerName.trim()
      : typeof args?.serverName === "string" ? args.serverName.trim()
        : typeof args?.server === "string" ? args.server.trim() : "";
    const srv = redactMcpServerName(rawSrv);
    return { displayName: srv ? `mcp:${srv}` : "mcp", isMcp: true, category: "mcp", mcpServer: srv };
  }
  if (low.startsWith("mcp__")) {
    const rest = name.slice(5);
    const sep = rest.indexOf("__");
    const srv = redactMcpServerName(sep > 0 ? rest.slice(0, sep) : rest);
    return { displayName: srv ? `mcp:${srv}` : "mcp", isMcp: true, category: "mcp", mcpServer: srv };
  }
  if (low.startsWith("mcp_")) {
    const rest = name.slice(4);
    const sep = rest.indexOf("_");
    const srv = redactMcpServerName(sep > 0 ? rest.slice(0, sep) : rest);
    return { displayName: srv ? `mcp:${srv}` : "mcp", isMcp: true, category: "mcp", mcpServer: srv };
  }
  return { displayName: redactSensitive(name), isMcp: false, category: "tool", mcpServer: "" };
}

function extractToolTarget(args: any): string {
  if (!args || typeof args !== "object") return "";
  for (const key of ["path", "filePath", "command", "pattern", "query", "url"]) {
    const val = args[key];
    if (typeof val === "string" && val.trim() !== "") {
      const firstLine = val.trim().split(/\r?\n/, 1)[0] ?? "";
      return redactSensitive(firstLine);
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
