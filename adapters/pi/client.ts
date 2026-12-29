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

function cacheDirForOS(platform: NodeJS.Platform, env: NodeJS.ProcessEnv): string {
  const xdg = env.XDG_CACHE_HOME?.trim();
  if (xdg) {
    return platform === "win32"
      ? joinCleanWin(xdg, "agent-hud")
      : `${trimTrailingPOSIXSlash(xdg)}/agent-hud`;
  }
  if (platform === "win32") {
    const local = env.LOCALAPPDATA?.trim();
    if (local) return joinCleanWin(local, "agent-hud", "cache");
    const home = env.HOME?.trim() || env.USERPROFILE?.trim() || "";
    if (home) return joinCleanWin(home, ".cache", "agent-hud");
    return "agent-hud\\cache";
  }
  const home = env.HOME?.trim() || env.USERPROFILE?.trim() || homedir();
  if (home) {
    return `${trimTrailingPOSIXSlash(home)}/.cache/agent-hud`;
  }
  return "/tmp/agent-hud-cache";
}

/**
 * Deterministic cross-platform IPC endpoint path mirroring Go paths.RuntimeSocketPathForOS byte-for-byte.
 */
export function resolveSocketPath(
  env: NodeJS.ProcessEnv = process.env,
  platform: NodeJS.Platform = process.platform,
  uid: number = typeof process.getuid === "function" ? process.getuid() : 0,
): string {
  const override = env.AGENT_HUD_SOCKET?.trim();
  if (override) return override;

  const cacheDir = cacheDirForOS(platform, env);
  const hash = createHash("sha256").update(cacheDir, "utf8").digest("hex");

  if (platform === "win32") {
    return `\\\\.\\pipe\\agent-hud-${hash.slice(0, 12)}`;
  }

  const rt = env.XDG_RUNTIME_DIR?.trim();
  const baseDir = rt ? `${trimTrailingPOSIXSlash(rt)}/agent-hud` : cacheDir;
  const candidate = `${trimTrailingPOSIXSlash(baseDir)}/daemon.sock`;
  if (Buffer.byteLength(candidate, "utf8") < MAX_POSIX_SOCKET_PATH_BYTES) {
    return candidate;
  }
  return `/tmp/ahud-${uid}/d-${hash.slice(0, 8)}.sock`;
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
  private readonly socketPath: string;
  private readonly idleTimeout: string;
  private readonly env: NodeJS.ProcessEnv;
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
  private sessionRevisions = new Map<string, SessionRevisionInfo>();
  private closed = false;

  constructor(opts: DaemonClientOptions = {}) {
    this.env = opts.env ?? process.env;
    this.binaryPath = opts.binaryPath ?? null;
    this.expectedVersion = opts.expectedVersion?.trim() || undefined;
    if (this.expectedVersion) {
      this.versionProbed = true;
    }
    this.explicitSocket = opts.socketPath?.trim() || undefined;
    this.socketPath = this.explicitSocket ?? resolveSocketPath(this.env);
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
      // Missing "pi_usage_v2" triggers upgrade even on "dev" or equal version; fail-closed if unavailable.
      const expectedVer = this.resolveExpectedBinaryVersion();
      const cmp = expectedVer ? compareSemver(hello.version, expectedVer) : null;
      const missingRequiredCap = !hello.capabilities.includes(REQUIRED_DAEMON_CAPABILITY);
      const shouldUpgrade =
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
        this.daemonVersion = version;
        this.daemonPid = pid;
        this.daemonCapabilities = capabilities;
        return { version, pid, capabilities };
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
