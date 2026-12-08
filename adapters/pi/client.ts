import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { createConnection, type Socket } from "node:net";
import { homedir } from "node:os";
import { posix as posixPath } from "node:path";

const MAX_POSIX_SOCKET_PATH_BYTES = 96;
const MAX_LINE_BYTES = 1024 * 1024; // 1 MiB
// Tight initial polling catches the Go daemon's ~10-20ms bind latency on the first try,
// then backs off smoothly if the host is under heavy load.
const CONNECT_BACKOFF_MS = [4, 6, 8, 12, 16, 25, 40, 80, 150, 250, 400, 500];
const DEFAULT_REQUEST_TIMEOUT_MS = 1000;
const DEFAULT_SPAWN_COOLDOWN_MS = 3000;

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

export interface DaemonClientOptions {
  binaryPath?: string | null;
  socketPath?: string;
  idleTimeout?: string;
  env?: NodeJS.ProcessEnv;
  spawnCooldownMs?: number;
  requestTimeoutMs?: number;
}

export interface RenderRequestArgs {
  sessionId: string;
  width: number;
  cwd: string;
  payload: Record<string, unknown>;
}

export interface RenderResult {
  ok: boolean;
  lines: string[];
  width: number;
  elapsedMs: number;
}

export interface DaemonClientStatus {
  connected: boolean;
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

/**
 * Zero-dependency Node.js net NDJSON client for the companion agent-hud daemon.
 * Supports lazy detached auto-spawn with fork-storm cooldown, auto-reconnect, and clean disconnect.
 */
export class DaemonClient {
  private readonly binaryPath: string | null;
  private readonly explicitSocket: string | undefined;
  private readonly socketPath: string;
  private readonly idleTimeout: string;
  private readonly env: NodeJS.ProcessEnv;
  private readonly spawnCooldownMs: number;
  private readonly requestTimeoutMs: number;

  private socket: Socket | null = null;
  private connectPromise: Promise<Socket | null> | null = null;
  private recvBuf = "";
  private nextId = 1;
  private pending = new Map<string, PendingReq>();
  private activeSleepCancel: (() => void) | null = null;
  private lastSpawnMs = 0;
  private daemonVersion = "";
  private daemonPid = 0;
  private closed = false;

  constructor(opts: DaemonClientOptions = {}) {
    this.env = opts.env ?? process.env;
    this.binaryPath = opts.binaryPath ?? null;
    this.explicitSocket = opts.socketPath?.trim() || undefined;
    this.socketPath = this.explicitSocket ?? resolveSocketPath(this.env);
    this.idleTimeout = opts.idleTimeout ?? this.env.AGENT_HUD_DAEMON_IDLE_TIMEOUT ?? "15s";
    this.spawnCooldownMs = opts.spawnCooldownMs ?? DEFAULT_SPAWN_COOLDOWN_MS;
    this.requestTimeoutMs = opts.requestTimeoutMs ?? DEFAULT_REQUEST_TIMEOUT_MS;
  }

  isConnected(): boolean {
    return this.socket !== null && !this.socket.destroyed;
  }

  getStatus(): DaemonClientStatus {
    return {
      connected: this.isConnected(),
      socketPath: this.socketPath,
      version: this.daemonVersion,
      pid: this.daemonPid,
      binaryMissing: !this.binaryPath,
    };
  }

  disconnect(): void {
    this.closed = true;
    this.activeSleepCancel?.();
    this.activeSleepCancel = null;
    this.teardownSocket();
  }

  /** Re-enables a previously disconnected client without disturbing an already healthy socket. */
  resume(): void {
    this.closed = false;
  }

  /** Forces socket teardown and allows re-establishing a fresh connection on next render. */
  reconnect(): void {
    this.closed = false;
    this.teardownSocket();
  }

  /** Eagerly connects to or spawns the companion daemon in the background without blocking startup. */
  prewarm(sessionId: string): void {
    if (this.closed || !this.binaryPath) return;
    if (this.socket && !this.socket.destroyed) return;
    void this.ensureConnected(sessionId).catch(() => {
      /* tolerate background prewarm failure */
    });
  }

  async render(req: RenderRequestArgs): Promise<RenderResult | null> {
    if (this.closed || !this.binaryPath) return null;
    const sock = await this.ensureConnected(req.sessionId);
    if (!sock) return null;

    try {
      const resp = await this.sendRequest(sock, {
        type: "render",
        host: "pi",
        sessionId: req.sessionId,
        width: req.width,
        cwd: req.cwd,
        payload: req.payload,
      });
      if (resp && resp.type === "render_result" && resp.ok === true && Array.isArray(resp.lines)) {
        return {
          ok: true,
          lines: resp.lines.filter((l: unknown): l is string => typeof l === "string"),
          width: typeof resp.width === "number" ? resp.width : req.width,
          elapsedMs: typeof resp.elapsedMs === "number" ? resp.elapsedMs : 0,
        };
      }
      return null;
    } catch {
      return null;
    }
  }

  private async ensureConnected(sessionId: string): Promise<Socket | null> {
    if (this.closed) return null;
    if (this.socket && !this.socket.destroyed) return this.socket;
    if (this.connectPromise) return this.connectPromise;

    this.connectPromise = this.connectWithAutoSpawn(sessionId).finally(() => {
      this.connectPromise = null;
    });
    return this.connectPromise;
  }

  private async connectWithAutoSpawn(sessionId: string): Promise<Socket | null> {
    // 1. Try existing live daemon first.
    const existing = await this.tryConnectOnce(300);
    if (existing) {
      if (this.closed) {
        existing.destroy();
        return null;
      }
      this.attachSocket(existing);
      this.sendHelloPipelined(existing, sessionId);
      if (this.closed || existing.destroyed) {
        this.teardownSocket();
        return null;
      }
      return existing;
    }

    if (this.closed || !this.binaryPath) return null;

    // 2. Spawn detached companion daemon respecting fork-storm cooldown.
    const now = Date.now();
    if (now - this.lastSpawnMs >= this.spawnCooldownMs) {
      this.lastSpawnMs = now;
      this.spawnDetachedDaemon();
    }

    // 3. Retry connection with tight initial polling then exponential backoff.
    for (const delayMs of CONNECT_BACKOFF_MS) {
      if (this.closed) return null;
      await this.sleepAbortable(delayMs);
      if (this.closed) return null;
      const sock = await this.tryConnectOnce(300);
      if (sock) {
        if (this.closed) {
          sock.destroy();
          return null;
        }
        this.attachSocket(sock);
        this.sendHelloPipelined(sock, sessionId);
        if (this.closed || sock.destroyed) {
          this.teardownSocket();
          return null;
        }
        return sock;
      }
    }
    return null;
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

  /**
   * Pipelines the hello handshake onto the freshly connected NDJSON stream without
   * waiting a full RTT before sending the first render request. The daemon processes
   * requests strictly FIFO per connection, so hello_ok always populates daemonVersion
   * and daemonPid before the subsequent render_result resolves.
   */
  private sendHelloPipelined(sock: Socket, sessionId: string): void {
    void this.sendRequest(sock, {
      type: "hello",
      protocol: 1,
      host: "pi",
      sessionId,
      clientPid: process.pid,
    })
      .then((resp) => {
        if (resp?.type === "hello_ok") {
          if (typeof resp.version === "string") this.daemonVersion = resp.version;
          if (typeof resp.pid === "number") this.daemonPid = resp.pid;
        }
      })
      .catch(() => {
        /* tolerate handshake failure */
      });
  }

  private sendRequest(sock: Socket, body: Record<string, unknown>): Promise<any> {
    const id = String(this.nextId++);
    const line = `${JSON.stringify({ id, ...body })}\n`;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error("daemon request timed out"));
      }, this.requestTimeoutMs);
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
