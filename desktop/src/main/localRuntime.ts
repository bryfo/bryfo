import { spawn, type ChildProcess } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import net from 'node:net';
import path from 'node:path';
import type { LocalEngineStatus } from '../shared/types';

export const LOCAL_WORKSPACE_ID = 'bryfo-local';
export const DEFAULT_LOCAL_HOST = '127.0.0.1';
const READY_POLL_INTERVAL_MS = 120;
const DEFAULT_READY_TIMEOUT_MS = 15_000;
const DEFAULT_STOP_TIMEOUT_MS = 8_000;
const SHUTDOWN_HTTP_TIMEOUT_MS = 1_500;
const STDIN_GRACE_TIMEOUT_MS = 2_000;
const SIGKILL_WAIT_TIMEOUT_MS = 1_500;
const MAX_STDERR_CHARS = 4096;
const MAX_LOG_FILE_BYTES = 2 * 1024 * 1024;
const CRASH_WINDOW_MS = 60_000;
const DEFAULT_CRASH_BACKOFF_MS = [1_000, 3_000, 6_000];
const LOCKFILE_NAME = 'bryfo.lock';

const SAFE_CHILD_ENV_KEYS = [
  'PATH',
  'HOME',
  'USERPROFILE',
  'APPDATA',
  'LOCALAPPDATA',
  'TEMP',
  'TMP',
  'TMPDIR',
  'LANG',
  'LC_ALL',
  'TZ',
  'HTTP_PROXY',
  'HTTPS_PROXY',
  'NO_PROXY',
  'SSL_CERT_FILE',
  'SSL_CERT_DIR',
] as const;

export interface SecretCipher {
  isEncryptionAvailable(): boolean;
  encryptString(plainText: string): Buffer;
  decryptString(encrypted: Buffer): string;
}

export interface LocalRuntimeOptions {
  dataDir: string;
  logFilePath?: string;
  resourcesPath?: string;
  appPath?: string;
  binaryPathOverride?: string;
  webDistDirOverride?: string;
  cipher?: SecretCipher;
  readyTimeoutMs?: number;
  crashBackoffMs?: number[];
  onStatusChange?: (status: LocalEngineStatus) => void;
  onRecovered?: () => void;
  spawnProcess?: typeof spawn;
}

export function platformBinaryName(platform: NodeJS.Platform = process.platform): string {
  return platform === 'win32' ? 'bryfo.exe' : 'bryfo';
}

export function buildSanitizedChildEnv(
  sourceEnv: NodeJS.ProcessEnv,
  overrides: Record<string, string>,
): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = {};
  for (const key of SAFE_CHILD_ENV_KEYS) {
    const val = sourceEnv[key];
    if (typeof val === 'string' && val.length > 0) {
      env[key] = val;
    }
  }
  return { ...env, ...overrides };
}

class RotatingLogWriter {
  private readonly filePath: string;
  private readonly backupPath: string;

  constructor(filePath: string) {
    this.filePath = filePath;
    this.backupPath = `${filePath}.1`;
  }

  append(chunk: Buffer | string): void {
    try {
      const dir = path.dirname(this.filePath);
      fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
      try {
        const stat = fs.statSync(this.filePath);
        if (stat.size >= MAX_LOG_FILE_BYTES) {
          try {
            if (fs.existsSync(this.backupPath)) {
              fs.unlinkSync(this.backupPath);
            }
          } catch {
            // ignore backup delete failure
          }
          fs.renameSync(this.filePath, this.backupPath);
        }
      } catch {
        // file does not exist yet
      }
      fs.appendFileSync(this.filePath, chunk, { mode: 0o600 });
    } catch {
      // Never crash runtime management on logging failures.
    }
  }
}

export function resolveLocalBinaryPath(opts: {
  binaryPathOverride?: string;
  resourcesPath?: string;
  appPath?: string;
  platform?: NodeJS.Platform;
}): string | null {
  const envOverride = opts.binaryPathOverride?.trim() || process.env.BRYFO_LOCAL_BIN?.trim();
  if (envOverride && fs.existsSync(envOverride)) {
    return path.resolve(envOverride);
  }
  const binName = platformBinaryName(opts.platform);
  const candidates: string[] = [];
  if (opts.resourcesPath) {
    candidates.push(path.join(opts.resourcesPath, 'bin', binName));
  }
  if (opts.appPath) {
    candidates.push(path.join(opts.appPath, 'resources', 'bin', binName));
    candidates.push(path.resolve(opts.appPath, '..', 'backend', 'bin', binName));
  }
  candidates.push(path.resolve(__dirname, '../../resources/bin', binName));
  candidates.push(path.resolve(__dirname, '../../../backend/bin', binName));

  for (const c of candidates) {
    if (fs.existsSync(c)) {
      return c;
    }
  }
  return null;
}

export function resolveWebDistDir(opts: {
  webDistDirOverride?: string;
  resourcesPath?: string;
  appPath?: string;
}): string {
  const envOverride = opts.webDistDirOverride?.trim() || process.env.BRYFO_WEB_DIST_DIR?.trim();
  if (envOverride && fs.existsSync(path.join(envOverride, 'index.html'))) {
    return path.resolve(envOverride);
  }
  const candidates: string[] = [];
  if (opts.resourcesPath) {
    candidates.push(path.join(opts.resourcesPath, 'web-dist'));
  }
  if (opts.appPath) {
    candidates.push(path.join(opts.appPath, 'resources', 'web-dist'));
    candidates.push(path.resolve(opts.appPath, '..', 'web', 'dist'));
  }
  candidates.push(path.resolve(__dirname, '../../resources/web-dist'));
  candidates.push(path.resolve(__dirname, '../../../web/dist'));

  for (const c of candidates) {
    if (fs.existsSync(path.join(c, 'index.html'))) {
      return c;
    }
  }
  return '';
}

function isProcessAlive(pid: number): boolean {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    const code = (err as NodeJS.ErrnoException).code;
    return code === 'EPERM';
  }
}

function acquireLockfile(dataDir: string): string {
  fs.mkdirSync(dataDir, { recursive: true, mode: 0o700 });
  const lockPath = path.join(dataDir, LOCKFILE_NAME);

  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      const fd = fs.openSync(lockPath, 'wx', 0o600);
      try {
        fs.writeFileSync(fd, `${process.pid}\n`, 'utf-8');
      } finally {
        fs.closeSync(fd);
      }
      return lockPath;
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== 'EEXIST') {
        throw err;
      }
      let existingPid = 0;
      try {
        const raw = fs.readFileSync(lockPath, 'utf-8').trim();
        existingPid = Number.parseInt(raw, 10);
      } catch {
        // Unreadable lockfile — try to reclaim
      }
      if (existingPid > 0 && isProcessAlive(existingPid)) {
        throw new Error(
          `Another Bryfo local engine instance (PID ${existingPid}) is already using ${dataDir}. Close the other instance and try again.`,
        );
      }
      try {
        fs.unlinkSync(lockPath);
      } catch {
        // Another process may have already removed it
      }
    }
  }
  throw new Error(`Failed to acquire local engine lockfile at ${lockPath}`);
}

function updateLockfilePid(lockPath: string | null, pid: number): void {
  if (!lockPath || !Number.isInteger(pid) || pid <= 0) return;
  try {
    const tmp = `${lockPath}.tmp-${process.pid}`;
    fs.writeFileSync(tmp, `${pid}\n`, { encoding: 'utf-8', mode: 0o600 });
    fs.renameSync(tmp, lockPath);
  } catch {
    // ignore lockfile update failure
  }
}

function releaseLockfile(lockPath: string | null, expectedPids: number[]): void {
  if (!lockPath) return;
  try {
    if (!fs.existsSync(lockPath)) return;
    const raw = fs.readFileSync(lockPath, 'utf-8').trim();
    const currentPid = Number.parseInt(raw, 10);
    if (expectedPids.length === 0 || expectedPids.includes(currentPid)) {
      fs.unlinkSync(lockPath);
    }
  } catch {
    // best-effort cleanup
  }
}

function isPortFree(port: number, host = DEFAULT_LOCAL_HOST): Promise<boolean> {
  return new Promise((resolve) => {
    const srv = net.createServer();
    srv.unref();
    srv.once('error', () => resolve(false));
    srv.once('listening', () => {
      srv.close(() => resolve(true));
    });
    srv.listen(port, host);
  });
}

/**
 * Probes preferredPort (default 18470) on 127.0.0.1 and increments up to maxSpan
 * until a free loopback port is found.
 */
export async function findAvailableLoopbackPort(preferredPort: number, maxSpan = 20): Promise<number> {
  const start =
    Number.isInteger(preferredPort) && preferredPort >= 1024 && preferredPort <= 65535
      ? preferredPort
      : 18470;
  for (let offset = 0; offset <= maxSpan; offset++) {
    const candidate = start + offset;
    if (candidate > 65535) break;
    if (await isPortFree(candidate, DEFAULT_LOCAL_HOST)) {
      return candidate;
    }
  }
  throw new Error(`No available loopback port found in range ${start}-${Math.min(65535, start + maxSpan)}`);
}

/**
 * Loads or generates the 256-bit v1 master encryption key for SQLite local mode.
 * Fail-closed: if master.key.enc already exists and the OS keyring is unavailable
 * or decryption fails, throws instead of ever generating a replacement key.
 */
export function ensureMasterEncryptionKey(dataDir: string, cipher?: SecretCipher): string {
  fs.mkdirSync(dataDir, { recursive: true, mode: 0o700 });
  const encPath = path.join(dataDir, 'master.key.enc');
  const plainPath = path.join(dataDir, 'master.key');
  const canEncrypt = Boolean(cipher && cipher.isEncryptionAvailable());

  if (fs.existsSync(encPath)) {
    if (!canEncrypt) {
      throw new Error(
        'Your local database key is encrypted, but the OS keyring is locked or unavailable. Please unlock your OS keyring and restart Bryfo.',
      );
    }
    let decrypted = '';
    try {
      const raw = fs.readFileSync(encPath);
      decrypted = cipher!.decryptString(raw).trim();
    } catch (err) {
      const detail = err instanceof Error ? err.message : String(err);
      throw new Error(
        `Failed to decrypt your local database key. Please unlock your OS keyring and restart Bryfo (${detail}).`,
      );
    }
    if (!decrypted.startsWith('v1:') || decrypted.length < 16) {
      throw new Error(
        'Failed to decrypt a valid local database key. Please unlock your OS keyring and restart Bryfo; existing encrypted data was preserved.',
      );
    }
    return decrypted;
  }

  if (fs.existsSync(plainPath)) {
    const existing = fs.readFileSync(plainPath, 'utf-8').trim();
    if (existing.startsWith('v1:')) {
      if (canEncrypt) {
        const encrypted = cipher!.encryptString(existing);
        const tmp = `${encPath}.tmp-${process.pid}`;
        fs.writeFileSync(tmp, encrypted, { mode: 0o600 });
        fs.renameSync(tmp, encPath);
        try {
          fs.unlinkSync(plainPath);
        } catch {
          // ignore cleanup failure
        }
      }
      return existing;
    }
  }

  const generated = `v1:${crypto.randomBytes(32).toString('base64')}`;
  if (canEncrypt) {
    const encrypted = cipher!.encryptString(generated);
    const tmp = `${encPath}.tmp-${process.pid}`;
    fs.writeFileSync(tmp, encrypted, { mode: 0o600 });
    fs.renameSync(tmp, encPath);
  } else {
    const tmp = `${plainPath}.tmp-${process.pid}`;
    fs.writeFileSync(tmp, generated, { encoding: 'utf-8', mode: 0o600 });
    fs.renameSync(tmp, plainPath);
  }
  return generated;
}

export function extractSessionCookieFromHeaders(setCookieHeaders: string[]): string | null {
  for (const header of setCookieHeaders) {
    const firstPart = header.split(';')[0]?.trim();
    if (!firstPart) continue;
    const eqIdx = firstPart.indexOf('=');
    if (eqIdx <= 0) continue;
    const name = firstPart.slice(0, eqIdx).trim();
    const val = firstPart.slice(eqIdx + 1).trim();
    if (name === 'bryfo_session' && val.length > 0) {
      return val;
    }
  }
  return null;
}

function readSetCookieList(headers: Headers): string[] {
  const maybeGetSetCookie = (headers as unknown as { getSetCookie?: () => string[] }).getSetCookie;
  if (typeof maybeGetSetCookie === 'function') {
    return maybeGetSetCookie.call(headers);
  }
  const single = headers.get('set-cookie');
  return single ? [single] : [];
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function waitForExit(child: ChildProcess, timeoutMs: number): Promise<boolean> {
  if (child.exitCode !== null || child.signalCode !== null) {
    return Promise.resolve(true);
  }
  return new Promise<boolean>((resolve) => {
    let settled = false;
    const onExit = () => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve(true);
    };
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      child.removeListener('exit', onExit);
      resolve(false);
    }, timeoutMs);
    child.once('exit', onExit);
  });
}

export class LocalRuntimeManager {
  private readonly opts: LocalRuntimeOptions;
  private readonly logWriter: RotatingLogWriter;
  private readonly backoffSchedule: number[];
  private child: ChildProcess | null = null;
  private lockPath: string | null = null;
  private bootToken: string | null = null;
  private lastPreferredPort = 18470;
  private startPromise: Promise<LocalEngineStatus> | null = null;
  private stopping = false;
  private stderrTail = '';
  private status: LocalEngineStatus;
  private crashRestartTimestamps: number[] = [];
  private restartTimer: NodeJS.Timeout | null = null;

  constructor(opts: LocalRuntimeOptions) {
    this.opts = opts;
    const defaultLogPath = path.resolve(opts.dataDir, '..', 'logs', 'sidecar.log');
    this.logWriter = new RotatingLogWriter(opts.logFilePath || defaultLogPath);
    this.backoffSchedule = opts.crashBackoffMs?.length ? opts.crashBackoffMs : DEFAULT_CRASH_BACKOFF_MS;
    this.status = {
      state: 'stopped',
      dataDir: opts.dataDir,
    };
  }

  getStatus(): LocalEngineStatus {
    return { ...this.status };
  }

  isRunning(): boolean {
    return this.child !== null && (this.status.state === 'running' || this.status.state === 'starting');
  }

  private setStatus(next: LocalEngineStatus): void {
    this.status = { ...next, dataDir: this.opts.dataDir };
    this.opts.onStatusChange?.(this.getStatus());
  }

  private clearRestartTimer(): void {
    if (this.restartTimer) {
      clearTimeout(this.restartTimer);
      this.restartTimer = null;
    }
  }

  private scheduleCrashRestart(binPath: string, reason: string): void {
    const now = Date.now();
    this.crashRestartTimestamps = this.crashRestartTimestamps.filter((ts) => now - ts < CRASH_WINDOW_MS);
    const attemptIndex = this.crashRestartTimestamps.length;
    if (attemptIndex >= this.backoffSchedule.length) {
      this.setStatus({
        state: 'error',
        binaryPath: binPath,
        error: `${reason} (auto-restart limit reached)`,
      });
      return;
    }

    const delayMs = this.backoffSchedule[attemptIndex];
    this.crashRestartTimestamps.push(now);
    this.logWriter.append(
      `[supervisor ${new Date().toISOString()}] unexpected exit (${reason}); scheduling restart #${attemptIndex + 1} in ${delayMs}ms\n`,
    );
    this.setStatus({
      state: 'starting',
      binaryPath: binPath,
      error: `${reason} — restarting in ${Math.round(delayMs / 1000)}s`,
    });

    this.clearRestartTimer();
    this.restartTimer = setTimeout(() => {
      this.restartTimer = null;
      if (this.stopping) return;
      void this.start(this.lastPreferredPort)
        .then(() => {
          this.opts.onRecovered?.();
        })
        .catch(() => {
          // status already updated by start()
        });
    }, delayMs);
    this.restartTimer.unref?.();
  }

  async start(preferredPort: number): Promise<LocalEngineStatus> {
    this.lastPreferredPort = preferredPort;
    if (this.status.state === 'running' && this.child && !this.child.killed) {
      return this.getStatus();
    }
    if (this.startPromise) {
      return this.startPromise;
    }

    this.clearRestartTimer();
    this.startPromise = this.startInternal(preferredPort).finally(() => {
      this.startPromise = null;
    });
    return this.startPromise;
  }

  private async startInternal(preferredPort: number): Promise<LocalEngineStatus> {
    const binPath = resolveLocalBinaryPath({
      binaryPathOverride: this.opts.binaryPathOverride,
      resourcesPath: this.opts.resourcesPath,
      appPath: this.opts.appPath,
    });
    if (!binPath) {
      const msg =
        'Local Bryfo engine binary not found. Run `pnpm build:sidecar` in desktop/ (or set BRYFO_LOCAL_BIN) to enable local SQLite mode.';
      this.setStatus({ state: 'error', error: msg });
      throw new Error(msg);
    }

    this.setStatus({ state: 'starting', binaryPath: binPath });

    let acquiredLock: string | null = null;
    let spawnedPid = 0;
    let booted = false;

    try {
      const dataDir = path.resolve(this.opts.dataDir);
      const blobDir = path.join(dataDir, 'blobs');
      fs.mkdirSync(blobDir, { recursive: true, mode: 0o700 });

      acquiredLock = acquireLockfile(dataDir);
      this.lockPath = acquiredLock;

      const port = await findAvailableLoopbackPort(preferredPort);
      const baseUrl = `http://${DEFAULT_LOCAL_HOST}:${port}`;

      const masterKey = ensureMasterEncryptionKey(dataDir, this.opts.cipher);
      const bootToken = crypto.randomBytes(32).toString('hex');
      const webDistDir = resolveWebDistDir({
        webDistDirOverride: this.opts.webDistDirOverride,
        resourcesPath: this.opts.resourcesPath,
        appPath: this.opts.appPath,
      });

      const dbPath = path.join(dataDir, 'bryfo.db');
      const dbUrl = `sqlite://${dbPath.replace(/\\/g, '/')}`;

      const envOverrides: Record<string, string> = {
        DEPLOYMENT_MODE: 'local',
        APP_MODE: 'all',
        LISTEN_ADDR: `${DEFAULT_LOCAL_HOST}:${port}`,
        APP_PUBLIC_URL: baseUrl,
        DATABASE_URL: dbUrl,
        BLOB_DIR: blobDir,
        AUTO_MIGRATE: 'true',
        STORAGE_BACKEND: 'local',
        REDIS_ADDR: '',
        REDIS_PASSWORD: '',
        BOOTSTRAP_ADMIN_EMAIL: '',
        BOOTSTRAP_ADMIN_PASSWORD: '',
        PGHOST: '',
        PGUSER: '',
        PGDATABASE: '',
        PGPASSWORD: '',
        CREDENTIALS_ENCRYPTION_KEYS: masterKey,
        BRYFO_LOCAL_BOOT_TOKEN: bootToken,
        BRYFO_WATCH_STDIN_EOF: '1',
      };
      if (webDistDir) {
        envOverrides.WEB_DIST_DIR = webDistDir;
      }
      const childEnv = buildSanitizedChildEnv(process.env, envOverrides);

      this.stopping = false;
      this.stderrTail = '';
      this.bootToken = bootToken;

      const spawner = this.opts.spawnProcess ?? spawn;
      const child = spawner(binPath, [], {
        cwd: dataDir,
        env: childEnv,
        stdio: ['pipe', 'pipe', 'pipe'],
        windowsHide: true,
      });
      this.child = child;
      spawnedPid = child.pid ?? 0;
      if (spawnedPid > 0) {
        updateLockfilePid(acquiredLock, spawnedPid);
      }

      this.logWriter.append(
        `\n[supervisor ${new Date().toISOString()}] starting ${binPath} pid=${spawnedPid} addr=${DEFAULT_LOCAL_HOST}:${port}\n`,
      );

      let earlyExitError: string | null = null;
      const appendLog = (chunk: Buffer) => {
        this.logWriter.append(chunk);
        this.stderrTail = (this.stderrTail + chunk.toString('utf-8')).slice(-MAX_STDERR_CHARS);
      };
      child.stderr?.on('data', appendLog);
      child.stdout?.on('data', appendLog);
      child.stdin?.on('error', () => {
        // Ignore EPIPE when child exits before stdin closes
      });

      child.once('exit', (code, signal) => {
        if (this.child === child) {
          this.child = null;
          this.bootToken = null;
        }
        releaseLockfile(acquiredLock, spawnedPid > 0 ? [spawnedPid, process.pid] : [process.pid]);
        if (this.lockPath === acquiredLock) {
          this.lockPath = null;
        }
        const reason = `Local engine exited (code=${code ?? 'null'}, signal=${signal ?? 'none'})`;
        this.logWriter.append(`[supervisor ${new Date().toISOString()}] ${reason}\n`);
        earlyExitError = this.stderrTail ? `${reason}: ${this.stderrTail.trim().slice(-300)}` : reason;
        if (!this.stopping) {
          if (booted) {
            this.scheduleCrashRestart(binPath, reason);
          } else {
            this.setStatus({
              state: 'error',
              binaryPath: binPath,
              error: earlyExitError,
            });
          }
        }
      });

      const deadline = Date.now() + (this.opts.readyTimeoutMs ?? DEFAULT_READY_TIMEOUT_MS);
      let ready = false;
      while (Date.now() < deadline) {
        if (earlyExitError) {
          throw new Error(earlyExitError);
        }
        try {
          const res = await fetch(`${baseUrl}/readyz`, {
            method: 'GET',
            signal: AbortSignal.timeout(1000),
          });
          if (res.ok) {
            ready = true;
            break;
          }
        } catch {
          // engine still booting
        }
        await sleep(READY_POLL_INTERVAL_MS);
      }

      if (!ready) {
        await this.stop(3000);
        throw new Error(
          `Local engine timed out waiting for /readyz on ${baseUrl}${this.stderrTail ? `: ${this.stderrTail.trim().slice(-240)}` : ''}`,
        );
      }

      booted = true;
      this.setStatus({
        state: 'running',
        port,
        url: baseUrl,
        mcpUrl: `${baseUrl}/mcp`,
        binaryPath: binPath,
      });
      return this.getStatus();
    } catch (err) {
      if (!booted && this.child === null && acquiredLock) {
        releaseLockfile(acquiredLock, spawnedPid > 0 ? [spawnedPid, process.pid] : [process.pid]);
        if (this.lockPath === acquiredLock) {
          this.lockPath = null;
        }
      }
      const msg = err instanceof Error ? err.message : String(err);
      this.setStatus({ state: 'error', binaryPath: binPath, error: msg });
      throw err;
    }
  }

  /**
   * Exchanges the main-process-only BRYFO_LOCAL_BOOT_TOKEN over loopback for a genuine
   * HttpOnly bryfo_session cookie without ever exposing the boot token to renderer JS.
   */
  async bootstrapSessionCookie(): Promise<{ url: string; sessionId: string }> {
    const url = this.status.url;
    const token = this.bootToken;
    if (this.status.state !== 'running' || !url || !token) {
      throw new Error('Local engine is not running');
    }
    const res = await fetch(`${url}/api/v1/auth/local/bootstrap`, {
      method: 'POST',
      headers: {
        'X-Bryfo-Local-Boot': token,
      },
      signal: AbortSignal.timeout(5000),
    });
    if (!res.ok) {
      throw new Error(`Local session bootstrap failed with HTTP ${res.status}`);
    }
    const sid = extractSessionCookieFromHeaders(readSetCookieList(res.headers));
    if (!sid) {
      throw new Error('Local session bootstrap succeeded without returning bryfo_session cookie');
    }
    return { url, sessionId: sid };
  }

  async restart(preferredPort: number): Promise<LocalEngineStatus> {
    this.crashRestartTimestamps = [];
    await this.stop();
    return this.start(preferredPort);
  }

  async stop(timeoutMs = DEFAULT_STOP_TIMEOUT_MS): Promise<LocalEngineStatus> {
    this.stopping = true;
    this.clearRestartTimer();

    const child = this.child;
    const url = this.status.url;
    const token = this.bootToken;
    const lockPath = this.lockPath;
    const childPid = child?.pid ?? 0;

    this.bootToken = null;
    if (!child || child.exitCode !== null || child.signalCode !== null) {
      this.child = null;
      releaseLockfile(lockPath, childPid > 0 ? [childPid, process.pid] : [process.pid]);
      if (this.lockPath === lockPath) {
        this.lockPath = null;
      }
      this.setStatus({ state: 'stopped' });
      return this.getStatus();
    }

    // Step 1: Request graceful HTTP shutdown (cross-platform, works cleanly on Windows).
    if (url && token) {
      try {
        await fetch(`${url}/api/v1/auth/local/shutdown`, {
          method: 'POST',
          headers: {
            'X-Bryfo-Local-Boot': token,
          },
          signal: AbortSignal.timeout(SHUTDOWN_HTTP_TIMEOUT_MS),
        });
      } catch {
        // Older sidecar binary or already shutting down — continue to stdin EOF / signal fallback.
      }
    }

    // Step 2: Close stdin pipe (signals BRYFO_WATCH_STDIN_EOF=1).
    try {
      child.stdin?.end();
    } catch {
      // ignore closed pipe
    }

    let exited = await waitForExit(child, Math.min(STDIN_GRACE_TIMEOUT_MS, timeoutMs));

    // Step 3: Escalate to SIGTERM.
    if (!exited) {
      try {
        child.kill('SIGTERM');
      } catch {
        // ignore already exited
      }
      exited = await waitForExit(child, timeoutMs);
    }

    // Step 4: Force SIGKILL and wait briefly for exit instead of resolving immediately.
    if (!exited) {
      try {
        child.kill('SIGKILL');
      } catch {
        // ignore already exited
      }
      await waitForExit(child, SIGKILL_WAIT_TIMEOUT_MS);
    }

    if (this.child === child) {
      this.child = null;
    }
    releaseLockfile(lockPath, childPid > 0 ? [childPid, process.pid] : [process.pid]);
    if (this.lockPath === lockPath) {
      this.lockPath = null;
    }
    this.setStatus({ state: 'stopped' });
    return this.getStatus();
  }
}
