import { execFileSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { createConnection, type Socket } from "node:net";
import { homedir } from "node:os";
import { posix as posixPath } from "node:path";

const MAX_POSIX_SOCKET_PATH_BYTES = 96;
const MAX_LINE_BYTES = 1024 * 1024; // 1 MiB
const MAX_PAYLOAD_BYTES = 60 * 1024; // 61,440 B (< 64 KiB)
const REQUIRED_DAEMON_CAPABILITY = "pi_usage_v2";
// Tight initial polling catches the Go daemon's ~10-20ms bind latency on the first try,
// then backs off smoothly if the host is under heavy load.
const CONNECT_BACKOFF_MS = [4, 6, 8, 12, 16, 25, 40, 80, 150, 250, 400, 500];
const DEFAULT_REQUEST_TIMEOUT_MS = 1000;
const DEFAULT_RESTART_BUDGET_MS = 3000;
const DEFAULT_SPAWN_COOLDOWN_MS = 3000;

export type ClientState = "idle" | "connecting" | "handshaking" | "ready" | "restarting" | "closed";

function hasControlChars(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

function isASCIIAlpha(code: number): boolean {
  return (code >= 0x41 && code <= 0x5a) || (code >= 0x61 && code <= 0x7a);
}

function asciiLower(s: string): string {
  return s.replace(/[A-Z]/g, (ch) => String.fromCharCode(ch.charCodeAt(0) + 32));
}

function isValidUNCSegment(seg: string): boolean {
  if (!seg || seg === "." || seg === "..") return false;
  return !/[:*?"<>|]/.test(seg);
}

function isWindowsAbsPath(raw: string): boolean {
  if (raw.length >= 3 && isASCIIAlpha(raw.charCodeAt(0)) && raw[1] === ":" && (raw[2] === "\\" || raw[2] === "/")) {
    return true;
  }
  if (raw.startsWith("\\\\") || raw.startsWith("//")) {
    const rest = raw.slice(2);
    if (!rest || rest[0] === "\\" || rest[0] === "/") return false;
    const parts = rest.replaceAll("/", "\\").split("\\");
    if (parts.length < 2) return false;
    return isValidUNCSegment(parts[0]!) && isValidUNCSegment(parts[1]!);
  }
  return false;
}

function isAbsForOS(platform: NodeJS.Platform, p: string): boolean {
  if (!p || hasControlChars(p)) return false;
  if (platform === "win32") return isWindowsAbsPath(p);
  return p.startsWith("/");
}

function cleanWinSegments(raw: string[]): string[] {
  const out: string[] = [];
  for (const seg of raw) {
    if (!seg || seg === ".") continue;
    if (seg === "..") {
      if (out.length > 0) out.pop();
      continue;
    }
    out.push(seg);
  }
  return out;
}

function normalizeWinAbs(p: string): string {
  if (p.length >= 3 && isASCIIAlpha(p.charCodeAt(0)) && p[1] === ":" && p[2] === "\\") {
    const prefix = `${asciiLower(p.slice(0, 2))}\\`;
    const segs = cleanWinSegments(p.slice(3).split("\\"));
    if (segs.length === 0) return prefix;
    return `${prefix}${asciiLower(segs.join("\\"))}`;
  }
  if (p.startsWith("\\\\")) {
    const rest = p.slice(2);
    if (!rest || rest[0] === "\\") return "";
    const parts = rest.split("\\");
    if (parts.length < 2 || !isValidUNCSegment(parts[0]!) || !isValidUNCSegment(parts[1]!)) return "";
    const prefix = `\\\\${asciiLower(parts[0]!)}\\${asciiLower(parts[1]!)}`;
    const segs = cleanWinSegments(parts.slice(2));
    if (segs.length === 0) return prefix;
    return `${prefix}\\${asciiLower(segs.join("\\"))}`;
  }
  return "";
}

function normalizeWinPathForHash(raw: string, cwd: string): string {
  const p = raw.replaceAll("/", "\\");
  if (p.length >= 2 && isASCIIAlpha(p.charCodeAt(0)) && p[1] === ":" && (p.length === 2 || p[2] !== "\\")) {
    return "";
  }
  if (p.startsWith("\\") && !p.startsWith("\\\\")) {
    return "";
  }
  if (isWindowsAbsPath(p)) {
    return normalizeWinAbs(p);
  }
  if (!cwd || hasControlChars(cwd)) return "";
  const cwdWin = cwd.replaceAll("/", "\\");
  if (!isWindowsAbsPath(cwdWin)) return "";
  const normCwd = normalizeWinAbs(cwdWin);
  if (!normCwd) return "";
  return normCwd.endsWith("\\") ? normalizeWinAbs(`${normCwd}${p}`) : normalizeWinAbs(`${normCwd}\\${p}`);
}

function cleanPOSIXPath(full: string): string {
  let cleaned = posixPath.normalize(full);
  if (cleaned.length > 1) {
    cleaned = cleaned.replace(/\/+$/, "");
  }
  return cleaned;
}

function joinWinRaw(base: string, ...subs: string[]): string {
  let out = base.replaceAll("/", "\\");
  for (const sub of subs) {
    if (!sub) continue;
    out = out.endsWith("\\") ? `${out}${sub}` : `${out}\\${sub}`;
  }
  return out;
}

function safeProcessCwd(): string {
  try {
    return process.cwd();
  } catch {
    return "";
  }
}

function actualHomeDir(env: NodeJS.ProcessEnv | undefined): string {
  const src = env ?? process.env;
  if (src.HOME) return src.HOME;
  if (src.USERPROFILE) return src.USERPROFILE;
  if (env === undefined) {
    try {
      return homedir() || "";
    } catch {
      return "";
    }
  }
  return "";
}

function actualCacheDirForOS(platform: NodeJS.Platform, env: NodeJS.ProcessEnv | undefined): string {
  const src = env ?? process.env;
  if (src.XDG_CACHE_HOME) {
    return platform === "win32"
      ? joinWinRaw(src.XDG_CACHE_HOME, "agent-hud")
      : cleanPOSIXPath(`${src.XDG_CACHE_HOME}/agent-hud`);
  }
  if (platform === "win32") {
    if (src.LOCALAPPDATA) {
      return joinWinRaw(src.LOCALAPPDATA, "agent-hud", "cache");
    }
    const home = actualHomeDir(env);
    if (home) return joinWinRaw(home, ".cache", "agent-hud");
    return "";
  }
  const home = actualHomeDir(env);
  if (home) {
    return cleanPOSIXPath(`${home}/.cache/agent-hud`);
  }
  return "";
}

function trimTrailingPOSIXSlash(p: string): string {
  const cleaned = posixPath.normalize(p.trim());
  if (cleaned === "/") return "";
  return cleaned.replace(/\/+$/, "");
}

function joinCleanWin(...parts: string[]): string {
  const cleaned: string[] = [];
  for (let i = 0; i < parts.length; i++) {
    let p = (parts[i] ?? "").trim().replaceAll("/", "\\");
    if (!p) continue;
    p = i === 0 ? p.replace(/\\+$/, "") : p.replace(/^\\+|\\+$/g, "");
    if (p) cleaned.push(p);
  }
  return cleaned.join("\\");
}

function cacheDirForOS(platform: NodeJS.Platform, env: NodeJS.ProcessEnv | undefined): string {
  const src = env ?? process.env;
  const xdg = src.XDG_CACHE_HOME?.trim();
  if (xdg) {
    return platform === "win32"
      ? joinCleanWin(xdg, "agent-hud")
      : `${trimTrailingPOSIXSlash(xdg)}/agent-hud`;
  }
  if (platform === "win32") {
    const local = src.LOCALAPPDATA?.trim();
    if (local) return joinCleanWin(local, "agent-hud", "cache");
    const home = actualHomeDir(env).trim();
    if (home) return joinCleanWin(home, ".cache", "agent-hud");
    return "agent-hud\\cache";
  }
  const home = actualHomeDir(env).trim();
  if (home) {
    return `${trimTrailingPOSIXSlash(home)}/.cache/agent-hud`;
  }
  return "/tmp/agent-hud-cache";
}

/**
 * Validates a socket path, rejecting ASCII control characters before trimming and rejecting empty paths.
 */
export function validateSocketPath(raw: string): string {
  if (hasControlChars(raw)) {
    throw new Error("invalid socket path: contains ASCII control characters");
  }
  const trimmed = raw.trim();
  if (!trimmed) {
    throw new Error("invalid socket path: empty");
  }
  return trimmed;
}

/**
 * Normalizes a cacheDir path for cross-language CacheDirHash matching Go paths.NormalizeCacheDirForHash byte-for-byte.
 */
export function normalizeCacheDirForHash(
  platform: NodeJS.Platform,
  cacheDir: string,
  cwd: string = safeProcessCwd(),
): string {
  if (!cacheDir || hasControlChars(cacheDir)) return "";
  if (platform === "win32") {
    return normalizeWinPathForHash(cacheDir, cwd);
  }
  let full = cacheDir;
  if (!full.startsWith("/")) {
    if (!cwd || hasControlChars(cwd) || !cwd.startsWith("/")) return "";
    full = `${cwd}/${full}`;
  }
  return cleanPOSIXPath(full);
}

/**
 * Computes the 64-char lowercase hex SHA-256 handshake identity hash mirroring Go paths.CacheDirHashForOS.
 */
export function resolveCacheDirHash(
  env?: NodeJS.ProcessEnv,
  platform: NodeJS.Platform = process.platform,
  cwd: string = safeProcessCwd(),
): string {
  const actual = actualCacheDirForOS(platform, env);
  const norm = normalizeCacheDirForHash(platform, actual, cwd);
  if (!norm) return "";
  return createHash("sha256").update(norm, "utf8").digest("hex");
}

function resolveDefaultSocketTarget(
  env: NodeJS.ProcessEnv | undefined,
  platform: NodeJS.Platform,
  uid: number,
  cwd: string,
): { path: string; isolated: boolean } {
  const src = env ?? process.env;
  const endpointCacheDir = cacheDirForOS(platform, env);
  const hash = createHash("sha256").update(endpointCacheDir, "utf8").digest("hex");

  const actualCache = actualCacheDirForOS(platform, env);
  const normActual = normalizeCacheDirForHash(platform, actualCache, cwd);
  const normEndpoint = normalizeCacheDirForHash(platform, endpointCacheDir, cwd);
  const isolated =
    isAbsForOS(platform, actualCache) &&
    isAbsForOS(platform, endpointCacheDir) &&
    normActual !== "" &&
    normActual === normEndpoint;

  if (platform === "win32") {
    return { path: `\\\\.\\pipe\\agent-hud-${hash.slice(0, 12)}`, isolated };
  }

  const rawRT = src.XDG_RUNTIME_DIR;
  if (rawRT && hasControlChars(rawRT)) {
    throw new Error("invalid socket path: XDG_RUNTIME_DIR contains ASCII control characters");
  }
  const rt = rawRT?.trim();
  const candidate = rt
    ? `${trimTrailingPOSIXSlash(rt)}/agent-hud/d-${hash.slice(0, 12)}.sock`
    : `${trimTrailingPOSIXSlash(endpointCacheDir)}/daemon.sock`;

  if (Buffer.byteLength(candidate, "utf8") < MAX_POSIX_SOCKET_PATH_BYTES) {
    if (hasControlChars(candidate)) {
      throw new Error("invalid socket path: resolved socket path contains ASCII control characters");
    }
    return { path: candidate, isolated };
  }
  return { path: `/tmp/ahud-${uid}/d-${hash.slice(0, 8)}.sock`, isolated };
}

function isSocketPathInsideCacheDir(
  platform: NodeJS.Platform,
  sockPath: string,
  cacheDir: string,
  cwd: string,
): boolean {
  if (!sockPath || !cacheDir || hasControlChars(sockPath) || hasControlChars(cacheDir)) return false;
  if (platform === "win32") {
    if (asciiLower(sockPath.replaceAll("/", "\\")).startsWith("\\\\.\\pipe\\")) return false;
  }
  if (!isAbsForOS(platform, sockPath) || !isAbsForOS(platform, cacheDir)) return false;
  const normCache = normalizeCacheDirForHash(platform, cacheDir, cwd);
  const normSock = normalizeCacheDirForHash(platform, sockPath, cwd);
  if (!normCache || !normSock) return false;

  if (platform === "win32") {
    const lastSlash = normSock.lastIndexOf("\\");
    if (lastSlash < 2) return false;
    if (normSock.startsWith("\\\\")) {
      const restSlashes = normSock.slice(2).split("\\").length - 1;
      if (restSlashes < 2) return false;
      const parent = normSock.slice(0, lastSlash);
      return parent === normCache || parent.startsWith(`${normCache}\\`);
    }
    let parent = normSock.slice(0, lastSlash);
    if (parent.length === 2 && parent[1] === ":") parent += "\\";
    if (normCache.endsWith("\\")) {
      return parent === normCache || parent.startsWith(normCache);
    }
    return parent === normCache || parent.startsWith(`${normCache}\\`);
  }
  if (normCache === "/") return false;
  const parent = posixPath.dirname(normSock);
  return parent === normCache || parent.startsWith(`${normCache}/`);
}

function sameSocketPath(platform: NodeJS.Platform, a: string, b: string, cwd: string): boolean {
  if (platform === "win32") {
    const sa = asciiLower(a.trim().replaceAll("/", "\\"));
    const sb = asciiLower(b.trim().replaceAll("/", "\\"));
    if (sa.startsWith("\\\\.\\pipe\\") || sb.startsWith("\\\\.\\pipe\\")) return sa === sb;
    const na = normalizeCacheDirForHash(platform, a, cwd);
    const nb = normalizeCacheDirForHash(platform, b, cwd);
    if (na && nb) return na === nb;
    return sa === sb;
  }
  if (a.startsWith("/") && b.startsWith("/")) {
    return cleanPOSIXPath(a) === cleanPOSIXPath(b);
  }
  return a === b;
}

/**
 * Reports whether sockPath is proven isolated to the actual CacheDir resolved from env,
 * mirroring Go paths.IsCacheIsolatedSocketPath.
 */
export function isCacheIsolatedSocketPath(
  platform: NodeJS.Platform,
  sockPath: string,
  env?: NodeJS.ProcessEnv,
  cwd: string = safeProcessCwd(),
): boolean {
  let validSock: string;
  try {
    validSock = validateSocketPath(sockPath);
  } catch {
    return false;
  }
  const uid = platform === "win32" ? 0 : (typeof process.getuid === "function" ? process.getuid() : 0);
  try {
    const defTarget = resolveDefaultSocketTarget(env, platform, uid, cwd);
    if (sameSocketPath(platform, validSock, defTarget.path, cwd)) {
      return defTarget.isolated;
    }
  } catch {
    // Fall through to cache-dir containment check.
  }
  return isSocketPathInsideCacheDir(platform, validSock, actualCacheDirForOS(platform, env), cwd);
}

/**
 * Deterministic cross-platform IPC endpoint path mirroring Go paths.ResolveRuntimeSocketTargetForOS byte-for-byte.
 */
export function resolveSocketPath(
  env?: NodeJS.ProcessEnv,
  platform: NodeJS.Platform = process.platform,
  uid: number = typeof process.getuid === "function" ? process.getuid() : 0,
): string {
  const src = env ?? process.env;
  const rawOverride = src.AGENT_HUD_SOCKET;
  if (rawOverride !== undefined && rawOverride !== "") {
    if (hasControlChars(rawOverride)) {
      throw new Error("invalid socket path: AGENT_HUD_SOCKET contains ASCII control characters");
    }
    const trimmed = rawOverride.trim();
    if (trimmed) return trimmed;
  }
  return resolveDefaultSocketTarget(env, platform, uid, safeProcessCwd()).path;
}

interface Semver {
  major: number;
  minor: number;
  patch: number;
  pre: string;
}

function parseStrictSemver(raw: string): Semver | null {
  let s = (raw ?? "").trim().replace(/^v/, "");
  if (!s) return null;
  const plusIdx = s.indexOf("+");
  if (plusIdx >= 0) s = s.slice(0, plusIdx);
  let pre = "";
  const dashIdx = s.indexOf("-");
  if (dashIdx >= 0) {
    pre = s.slice(dashIdx + 1);
    s = s.slice(0, dashIdx);
  }
  const parts = s.split(".");
  if (parts.length !== 3) return null;
  const major = Number(parts[0]);
  const minor = Number(parts[1]);
  const patch = Number(parts[2]);
  if (
    !Number.isInteger(major) ||
    !Number.isInteger(minor) ||
    !Number.isInteger(patch) ||
    major < 0 ||
    minor < 0 ||
    patch < 0 ||
    !/^\d+$/.test(parts[0]!) ||
    !/^\d+$/.test(parts[1]!) ||
    !/^\d+$/.test(parts[2]!)
  ) {
    return null;
  }
  return { major, minor, patch, pre };
}

/**
 * Compares two strict SemVer strings; returns -1, 0, 1, or null when either side is non-semver (e.g. "dev").
 */
export function compareSemver(a: string, b: string): -1 | 0 | 1 | null {
  const va = parseStrictSemver(a);
  const vb = parseStrictSemver(b);
  if (!va || !vb) return null;
  if (va.major !== vb.major) return va.major < vb.major ? -1 : 1;
  if (va.minor !== vb.minor) return va.minor < vb.minor ? -1 : 1;
  if (va.patch !== vb.patch) return va.patch < vb.patch ? -1 : 1;
  if (va.pre === vb.pre) return 0;
  if (va.pre === "") return 1;
  if (vb.pre === "") return -1;
  return va.pre < vb.pre ? -1 : 1;
}

export interface DaemonClientOptions {
  binaryPath?: string | null;
  expectedVersion?: string;
  socketPath?: string;
  idleTimeout?: string;
  env?: NodeJS.ProcessEnv;
  spawnCooldownMs?: number;
  requestTimeoutMs?: number;
  restartBudgetMs?: number;
}

export interface RenderRequestArgs {
  sessionId: string;
  width: number;
  cwd: string;
  payload: Record<string, unknown>;
  offline?: boolean;
  gatewayHost?: string;
}

export interface SessionRevisionInfo {
  sessionStateRevision: number;
  sessionSourceGen: number;
  sessionLeafEntryId: string;
}

const DISPLAY_ENV_ALLOWLIST = ["NO_COLOR", "TERM", "HOME", "USERPROFILE", "LINES", "PI_CODING_AGENT_DIR"] as const;

function buildDisplayEnvAllowlist(env: NodeJS.ProcessEnv): Record<string, string> {
  const out: Record<string, string> = {};
  for (const key of DISPLAY_ENV_ALLOWLIST) {
    const v = env[key];
    out[key] = typeof v === "string" ? v : "";
  }
  return out;
}

function isEnvOfflineTruthy(env: NodeJS.ProcessEnv): boolean {
  const v = (env.AGENT_HUD_OFFLINE ?? "").trim().toLowerCase();
  return v === "1" || v === "true" || v === "yes" || v === "on";
}

export interface RenderResult {
  ok: boolean;
  lines: string[];
  width: number;
  elapsedMs: number;
  hudNormalHeight?: number;
  hudHasNotice?: boolean;
  hudLineRoles?: string[];
  nextActivityExpiryUnixMs?: number;
  sessionStateRevision?: number;
  sessionSourceGen?: number;
  sessionLeafEntryId?: string;
  sessionRevisionResyncNeeded?: boolean;
  sessionMigrationPrefixTargets?: Record<string, number[]>;
  sessionAccountingVersion?: number;
}

export interface DaemonClientStatus {
  connected: boolean;
  state?: ClientState;
  socketPath: string;
  version: string;
  pid: number;
  binaryMissing: boolean;
}

interface PendingReq {
  resolve: (val: any) => void;
  reject: (err: Error) => void;
  timer: ReturnType<typeof setTimeout>;
}

interface HelloInfo {
  version: string;
  pid: number;
  capabilities: string[];
  cacheDirHash: string;
  cacheDirHashMatched: boolean;
}

/**
 * Zero-dependency Node.js net NDJSON client for the companion agent-hud daemon.
 * Implements an explicit connection/handshake/restart state machine bound to the actual
 * selected binaryPath version, safely upgrading older daemons via negotiated IPC shutdown
 * without ever terminating newer or incomparable daemons.
 */
export class DaemonClient {
  private readonly binaryPath: string | null;
  private readonly explicitSocket: string | undefined;
  private readonly hasExplicitSocket: boolean;
  private readonly socketPath: string;
  private readonly expectedCacheDirHash: string;
  private readonly idleTimeout: string;
  private readonly env: NodeJS.ProcessEnv;
  private readonly rawEnv: NodeJS.ProcessEnv | undefined;
  private readonly spawnCooldownMs: number;
  private readonly requestTimeoutMs: number;
  private readonly restartBudgetMs: number;

  private expectedVersion: string | undefined;
  private versionProbed = false;
  private upgradedOnce = false;

  private state: ClientState = "idle";
  private socket: Socket | null = null;
  private connectPromise: Promise<Socket | null> | null = null;
  private recvBuf = "";
  private nextId = 1;
  private pending = new Map<string, PendingReq>();
  private activeSleepCancel: (() => void) | null = null;
  private lastSpawnMs = 0;
  private daemonVersion = "";
  private daemonPid = 0;
  private daemonCapabilities: string[] = [];
  private daemonCacheDirHashMatched = false;
  private sessionRevisions = new Map<string, SessionRevisionInfo>();
  private closed = false;

  constructor(opts: DaemonClientOptions = {}) {
    const rawEnv = opts.env;
    this.rawEnv = rawEnv;
    this.env = rawEnv ?? process.env;
    this.binaryPath = opts.binaryPath ?? null;
    this.expectedVersion = opts.expectedVersion?.trim() || undefined;
    if (this.expectedVersion) {
      this.versionProbed = true;
    }
    if (opts.socketPath !== undefined && opts.socketPath !== "") {
      if (hasControlChars(opts.socketPath)) {
        throw new Error("invalid socket path: contains ASCII control characters");
      }
      const trimmed = opts.socketPath.trim();
      if (trimmed) {
        this.explicitSocket = validateSocketPath(opts.socketPath);
      }
    }
    this.socketPath = this.explicitSocket ?? resolveSocketPath(rawEnv);
    this.hasExplicitSocket = Boolean(this.explicitSocket || this.env.AGENT_HUD_SOCKET?.trim());
    this.expectedCacheDirHash = resolveCacheDirHash(rawEnv);
    this.idleTimeout = opts.idleTimeout ?? this.env.AGENT_HUD_DAEMON_IDLE_TIMEOUT ?? "15s";
    this.spawnCooldownMs = opts.spawnCooldownMs ?? DEFAULT_SPAWN_COOLDOWN_MS;
    this.requestTimeoutMs = opts.requestTimeoutMs ?? DEFAULT_REQUEST_TIMEOUT_MS;
    this.restartBudgetMs = opts.restartBudgetMs ?? DEFAULT_RESTART_BUDGET_MS;
  }

  isConnected(): boolean {
    return this.socket !== null && !this.socket.destroyed && this.state === "ready";
  }

  getStatus(): DaemonClientStatus {
    return {
      connected: this.isConnected(),
      state: this.state,
      socketPath: this.socketPath,
      version: this.daemonVersion,
      pid: this.daemonPid,
      binaryMissing: !this.binaryPath,
    };
  }

  disconnect(): void {
    this.closed = true;
    this.state = "closed";
    this.activeSleepCancel?.();
    this.activeSleepCancel = null;
    this.teardownSocket();
  }

  /** Re-enables a previously disconnected client without disturbing an already healthy socket. */
  resume(): void {
    this.closed = false;
    if (this.state === "closed") {
      this.state = "idle";
    }
  }

  /** Forces socket teardown and allows re-establishing a fresh connection on next render. */
  reconnect(): void {
    this.closed = false;
    this.state = "idle";
    this.teardownSocket();
  }

  /** Eagerly connects to or spawns the companion daemon in the background without blocking startup. */
  prewarm(sessionId: string): void {
    if (this.closed || !this.binaryPath) return;
    if (this.isConnected() && this.socket) {
      return;
    }
    void this.ensureConnected(sessionId).catch(() => {
      /* tolerate background prewarm failure */
    });
  }

  recordSessionRevision(
    sessionId: string,
    stateRevision: number,
    sourceGen: number,
    leafEntryId: string,
    authoritative = false,
  ): void {
    const sid = (sessionId ?? "").trim();
    if (!sid || (stateRevision <= 0 && !leafEntryId)) return;
    const prev = this.sessionRevisions.get(sid);
    if (!authoritative && prev && stateRevision < prev.sessionStateRevision) return;
    this.sessionRevisions.set(sid, {
      sessionStateRevision: stateRevision,
      sessionSourceGen: sourceGen,
      sessionLeafEntryId: leafEntryId,
    });
    if (this.sessionRevisions.size > 32) {
      const oldest = this.sessionRevisions.keys().next().value;
      if (oldest) this.sessionRevisions.delete(oldest);
    }
  }

  getLastSessionRevision(sessionId?: string): SessionRevisionInfo | null {
    const sid = (sessionId ?? "").trim();
    if (!sid) return null;
    const info = this.sessionRevisions.get(sid);
    return info ? { ...info } : null;
  }

  async render(req: RenderRequestArgs): Promise<RenderResult | null> {
    if (this.closed || !this.binaryPath) return null;
    // Pre-send fail-closed <= 61,440 B envelope guard (zero IPC transmit on oversized payload).
    if (!req.payload || typeof req.payload !== "object") return null;
    try {
      if (Buffer.byteLength(JSON.stringify(req.payload), "utf8") > MAX_PAYLOAD_BYTES) {
        return null;
      }
    } catch {
      return null;
    }

    const sock = await this.ensureConnected(req.sessionId);
    if (!sock || this.closed) return null;
    if (!this.daemonCapabilities.includes(REQUIRED_DAEMON_CAPABILITY)) {
      this.teardownSocket();
      return null;
    }

    try {
      const body: Record<string, unknown> = {
        type: "render",
        host: "pi",
        sessionId: req.sessionId,
        width: req.width,
        cwd: req.cwd,
        env: buildDisplayEnvAllowlist(this.env),
        payload: req.payload,
      };
      if (req.offline === true || isEnvOfflineTruthy(this.env)) {
        body.offline = true;
      } else if (typeof req.offline === "boolean") {
        body.offline = req.offline;
      }
      if (typeof req.gatewayHost === "string" && req.gatewayHost.trim() !== "") {
        body.gatewayHost = req.gatewayHost.trim();
      }
      const resp = await this.sendRequest(sock, body);
      if (resp && resp.type === "render_result" && resp.ok === true && Array.isArray(resp.lines)) {
        const rev = typeof resp.sessionStateRevision === "number" ? resp.sessionStateRevision : 0;
        const gen = typeof resp.sessionSourceGen === "number" ? resp.sessionSourceGen : 0;
        const leaf = typeof resp.sessionLeafEntryId === "string" ? resp.sessionLeafEntryId : "";
        const resyncNeeded = resp.sessionRevisionResyncNeeded === true;
        const acctVer = typeof resp.sessionAccountingVersion === "number" ? resp.sessionAccountingVersion : 0;
        // Revision cache is NEVER mutated here before extension generation/sessionId validation!
        const result: RenderResult = {
          ok: true,
          lines: resp.lines.filter((l: unknown): l is string => typeof l === "string"),
          width: typeof resp.width === "number" ? resp.width : req.width,
          elapsedMs: typeof resp.elapsedMs === "number" ? resp.elapsedMs : 0,
          nextActivityExpiryUnixMs:
            typeof resp.nextActivityExpiryUnixMs === "number" ? resp.nextActivityExpiryUnixMs : 0,
          sessionStateRevision: rev,
          sessionSourceGen: gen,
          sessionLeafEntryId: leaf,
          sessionRevisionResyncNeeded: resyncNeeded,
          sessionAccountingVersion: acctVer,
        };
        if (resp.sessionMigrationPrefixTargets && typeof resp.sessionMigrationPrefixTargets === "object" && !Array.isArray(resp.sessionMigrationPrefixTargets)) {
          const parsedTargets: Record<string, number[]> = {};
          for (const [k, v] of Object.entries(resp.sessionMigrationPrefixTargets as Record<string, unknown>)) {
            if (/^[0-9a-f]{24}$/i.test(k) && Array.isArray(v) && v.length === 10 && v.every((n) => typeof n === "number" && Number.isFinite(n) && n >= 0)) {
              parsedTargets[k.toLowerCase()] = v.map((n) => Math.trunc(n));
            }
          }
          if (Object.keys(parsedTargets).length > 0) {
            result.sessionMigrationPrefixTargets = parsedTargets;
          }
        }
        if (typeof resp.hudNormalHeight === "number" && resp.hudNormalHeight >= 0) {
          result.hudNormalHeight = resp.hudNormalHeight;
        }
        if (typeof resp.hudHasNotice === "boolean") {
          result.hudHasNotice = resp.hudHasNotice;
        }
        if (Array.isArray(resp.hudLineRoles)) {
          result.hudLineRoles = resp.hudLineRoles.filter((r: unknown): r is string => typeof r === "string");
        }
        return result;
      }
      return null;
    } catch {
      return null;
    }
  }

  private resolveExpectedBinaryVersion(): string {
    if (this.versionProbed) return this.expectedVersion ?? "";
    this.versionProbed = true;
    if (!this.binaryPath) return "";
    try {
      const out = execFileSync(this.binaryPath, ["--version"], {
        encoding: "utf8",
        timeout: 2000,
        windowsHide: true,
        stdio: ["ignore", "pipe", "ignore"],
      });
      // Expected format: "agent-hud 2.0.0\n"
      const m = out.trim().match(/agent-hud\s+([^\s]+)/i);
      if (m && m[1]) {
        this.expectedVersion = m[1].trim();
      }
    } catch {
      this.expectedVersion = "";
    }
    return this.expectedVersion ?? "";
  }

  private async ensureConnected(sessionId: string): Promise<Socket | null> {
    if (this.closed) return null;
    if (this.isConnected()) return this.socket;
    if (this.connectPromise) return this.connectPromise;

    this.connectPromise = this.connectStateMachine(sessionId).finally(() => {
      this.connectPromise = null;
    });
    return this.connectPromise;
  }

  private async connectStateMachine(sessionId: string): Promise<Socket | null> {
    if (this.closed || !this.binaryPath) return null;

    // 1. Try existing live daemon first.
    this.state = "connecting";
    const existing = await this.tryConnectOnce(300);
    if (existing) {
      if (this.closed) {
        existing.destroy();
        return null;
      }
      this.attachSocket(existing);
      const hello = await this.performHandshake(existing, sessionId);
      if (!hello || this.closed || existing.destroyed) {
        this.teardownSocket();
        return null;
      }

      // Check strict semver arbitration AND mandatory "pi_usage_v2" capability negotiation.
      // Auto-upgrade shutdown is ONLY permitted when cacheDirHash strictly matched.
      const expectedVer = this.resolveExpectedBinaryVersion();
      const cmp = expectedVer ? compareSemver(hello.version, expectedVer) : null;
      const missingRequiredCap = !hello.capabilities.includes(REQUIRED_DAEMON_CAPABILITY);
      const shouldUpgrade =
        hello.cacheDirHashMatched &&
        (cmp === -1 || missingRequiredCap) &&
        !this.upgradedOnce &&
        hello.capabilities.includes("shutdown");

      if (shouldUpgrade) {
        this.upgradedOnce = true;
        const upgradedSock = await this.restartOutdatedDaemon(existing, sessionId, missingRequiredCap);
        if (
          upgradedSock &&
          !this.closed &&
          !upgradedSock.destroyed &&
          this.daemonCapabilities.includes(REQUIRED_DAEMON_CAPABILITY)
        ) {
          this.state = "ready";
          return upgradedSock;
        }
        this.teardownSocket();
        if (!this.closed) {
          this.state = "idle";
        }
        return null;
      }

      if (missingRequiredCap) {
        this.teardownSocket();
        if (!this.closed) {
          this.state = "idle";
        }
        return null;
      }

      this.state = "ready";
      return existing;
    }

    // 2. Spawn detached companion daemon respecting fork-storm cooldown.
    return this.spawnAndConnect(sessionId, Date.now() + this.restartBudgetMs, false);
  }

  private async restartOutdatedDaemon(oldSock: Socket, sessionId: string, requireUpgrade = false): Promise<Socket | null> {
    if (!this.daemonCacheDirHashMatched) {
      return requireUpgrade ? null : oldSock;
    }
    this.state = "restarting";
    const deadline = Date.now() + this.restartBudgetMs;

    // Request graceful IPC shutdown and wait for OK ACK within independent restart budget.
    try {
      const ack = await this.sendRequest(oldSock, { type: "shutdown" }, Math.min(500, this.restartBudgetMs));
      if (!ack || ack.type !== "ok") {
        if (requireUpgrade) {
          this.teardownSocket();
          if (!this.closed) {
            this.state = "idle";
          }
          return null;
        }
        // Fallback safely: keep existing live daemon if ACK wasn't ok and capabilities already satisfied.
        return oldSock;
      }
    } catch {
      this.teardownSocket();
      if (!this.closed) {
        this.state = "idle";
      }
      return null;
    }

    // Close client socket so old daemon can finish draining & unlinking.
    this.teardownSocket();

    // Wait briefly for the old endpoint to stop accepting connections before spawning replacement.
    while (Date.now() < deadline && !this.closed) {
      const probe = await this.tryConnectOnce(60);
      if (!probe) {
        break;
      }
      probe.destroy();
      await this.sleepAbortable(25);
    }

    return this.spawnAndConnect(sessionId, deadline, true);
  }

  private async spawnAndConnect(
    sessionId: string,
    deadlineMs: number,
    bypassCooldown: boolean,
  ): Promise<Socket | null> {
    if (this.closed || !this.binaryPath) return null;

    const now = Date.now();
    if (bypassCooldown || now - this.lastSpawnMs >= this.spawnCooldownMs) {
      this.lastSpawnMs = now;
      this.spawnDetachedDaemon();
    }

    this.state = "connecting";
    for (const delayMs of CONNECT_BACKOFF_MS) {
      if (this.closed || Date.now() >= deadlineMs) {
        if (!this.closed) this.state = "idle";
        return null;
      }
      await this.sleepAbortable(Math.min(delayMs, Math.max(1, deadlineMs - Date.now())));
      if (this.closed) return null;
      const sock = await this.tryConnectOnce(300);
      if (sock) {
        if (this.closed) {
          sock.destroy();
          return null;
        }
        this.attachSocket(sock);
        const hello = await this.performHandshake(sock, sessionId);
        if (!hello || this.closed || sock.destroyed || !hello.capabilities.includes(REQUIRED_DAEMON_CAPABILITY)) {
          this.teardownSocket();
          if (!this.closed) this.state = "idle";
          return null;
        }
        this.state = "ready";
        return sock;
      }
    }
    if (!this.closed) {
      this.state = "idle";
    }
    return null;
  }

  private async performHandshake(sock: Socket, sessionId: string): Promise<HelloInfo | null> {
    this.state = "handshaking";
    try {
      const resp = await this.sendRequest(
        sock,
        {
          type: "hello",
          protocol: 1,
          host: "pi",
          sessionId,
          clientPid: process.pid,
        },
        Math.min(500, this.requestTimeoutMs),
      );
      if (resp?.type === "hello_ok") {
        const version = typeof resp.version === "string" ? resp.version : "";
        const pid = typeof resp.pid === "number" ? resp.pid : 0;
        const capabilities = Array.isArray(resp.capabilities)
          ? resp.capabilities.filter((c: unknown): c is string => typeof c === "string")
          : [];
        const gotHash = typeof resp.cacheDirHash === "string" ? resp.cacheDirHash.trim() : "";
        const wantHash = this.expectedCacheDirHash;

        let matched = false;
        if (gotHash !== "") {
          if (!wantHash || gotHash.toLowerCase() !== wantHash.toLowerCase()) {
            return null;
          }
          matched = true;
        } else {
          // Missing cacheDirHash: ONLY permit legacy render compatibility when endpoint is NOT explicit,
          // endpoint isolation to CacheDir is proven, and daemon supports pi_usage_v2 (auto-upgrade still blocked).
          const allowLegacyCompat =
            !this.hasExplicitSocket &&
            isCacheIsolatedSocketPath(process.platform, this.socketPath, this.rawEnv) &&
            capabilities.includes(REQUIRED_DAEMON_CAPABILITY);
          if (!allowLegacyCompat) {
            return null;
          }
        }

        this.daemonVersion = version;
        this.daemonPid = pid;
        this.daemonCapabilities = capabilities;
        this.daemonCacheDirHashMatched = matched;
        return { version, pid, capabilities, cacheDirHash: gotHash, cacheDirHashMatched: matched };
      }
      return null;
    } catch {
      return null;
    }
  }

  private sleepAbortable(ms: number): Promise<void> {
    return new Promise((resolve) => {
      const done = () => {
        if (this.activeSleepCancel === cancel) {
          this.activeSleepCancel = null;
        }
        resolve();
      };
      const timer = setTimeout(done, ms);
      timer.unref?.();
      const cancel = () => {
        clearTimeout(timer);
        done();
      };
      this.activeSleepCancel = cancel;
    });
  }

  private spawnDetachedDaemon(): void {
    if (!this.binaryPath) return;
    try {
      const args = ["daemon", "--idle-timeout", this.idleTimeout];
      if (this.explicitSocket) {
        args.push("--socket", this.explicitSocket);
      }
      const child = spawn(this.binaryPath, args, {
        detached: true,
        stdio: "ignore",
        windowsHide: true,
        env: this.env,
      });
      child.on("error", () => {
        /* ignore spawn failure */
      });
      child.unref();
    } catch {
      /* ignore synchronous spawn failure */
    }
  }

  private tryConnectOnce(timeoutMs: number): Promise<Socket | null> {
    return new Promise((resolve) => {
      let settled = false;
      const finish = (s: Socket | null) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        resolve(s);
      };

      const sock = createConnection(this.socketPath);
      const timer = setTimeout(() => {
        sock.destroy();
        finish(null);
      }, timeoutMs);
      timer.unref?.();

      sock.once("connect", () => {
        sock.removeAllListeners("error");
        finish(sock);
      });
      sock.once("error", () => {
        sock.destroy();
        finish(null);
      });
    });
  }

  private attachSocket(sock: Socket): void {
    this.teardownSocket();
    this.socket = sock;
    this.recvBuf = "";
    sock.setEncoding("utf8");

    sock.on("data", (chunk: string) => {
      this.recvBuf += chunk;
      if (Buffer.byteLength(this.recvBuf, "utf8") > MAX_LINE_BYTES * 2) {
        this.teardownSocket();
        return;
      }
      let nl = this.recvBuf.indexOf("\n");
      while (nl !== -1) {
        const line = this.recvBuf.slice(0, nl).trim();
        this.recvBuf = this.recvBuf.slice(nl + 1);
        if (line) this.handleLine(line);
        nl = this.recvBuf.indexOf("\n");
      }
    });

    sock.on("error", () => {
      if (this.socket === sock) this.teardownSocket();
    });
    sock.on("close", () => {
      if (this.socket === sock) this.teardownSocket();
    });
  }

  private teardownSocket(): void {
    if (this.socket) {
      const s = this.socket;
      this.socket = null;
      s.removeAllListeners();
      s.destroy();
    }
    if (!this.closed && this.state === "ready") {
      this.state = "idle";
    }
    this.recvBuf = "";
    for (const [id, req] of this.pending) {
      clearTimeout(req.timer);
      req.reject(new Error("daemon socket closed"));
      this.pending.delete(id);
    }
  }

  private handleLine(line: string): void {
    let msg: any;
    try {
      msg = JSON.parse(line);
    } catch {
      return;
    }
    const id = typeof msg?.id === "string" ? msg.id : "";
    if (!id) return;
    const waiter = this.pending.get(id);
    if (!waiter) return;
    this.pending.delete(id);
    clearTimeout(waiter.timer);
    waiter.resolve(msg);
  }

  private sendRequest(
    sock: Socket,
    body: Record<string, unknown>,
    timeoutMs: number = this.requestTimeoutMs,
  ): Promise<any> {
    const id = String(this.nextId++);
    const line = `${JSON.stringify({ id, ...body })}\n`;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error("daemon request timed out"));
      }, timeoutMs);
      timer.unref?.();

      this.pending.set(id, { resolve, reject, timer });
      try {
        sock.write(line, "utf8", (err) => {
          if (err) {
            const p = this.pending.get(id);
            if (p) {
              this.pending.delete(id);
              clearTimeout(p.timer);
              p.reject(err);
            }
          }
        });
      } catch (err) {
        this.pending.delete(id);
        clearTimeout(timer);
        reject(err instanceof Error ? err : new Error(String(err)));
      }
    });
  }
}
