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
const MAX_STDERR_CHARS = 4096;

export interface SecretCipher {
  isEncryptionAvailable(): boolean;
  encryptString(plainText: string): Buffer;
  decryptString(encrypted: Buffer): string;
}

export interface LocalRuntimeOptions {
  dataDir: string;
  resourcesPath?: string;
  appPath?: string;
  binaryPathOverride?: string;
  webDistDirOverride?: string;
  cipher?: SecretCipher;
  readyTimeoutMs?: number;
  onStatusChange?: (status: LocalEngineStatus) => void;
  spawnProcess?: typeof spawn;
}

export function platformBinaryName(platform: NodeJS.Platform = process.platform): string {
  return platform === 'win32' ? 'bryfo.exe' : 'bryfo';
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
  const start = Number.isInteger(preferredPort) && preferredPort >= 1024 && preferredPort <= 65535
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
 * Uses OS keychain encryption (Electron safeStorage) when available, falling back
 * to a 0600-protected file on headless Linux desktops without a keyring daemon.
 */
export function ensureMasterEncryptionKey(dataDir: string, cipher?: SecretCipher): string {
  fs.mkdirSync(dataDir, { recursive: true, mode: 0o700 });
  const encPath = path.join(dataDir, 'master.key.enc');
  const plainPath = path.join(dataDir, 'master.key');
  const canEncrypt = Boolean(cipher && cipher.isEncryptionAvailable());

  if (canEncrypt && fs.existsSync(encPath)) {
    const raw = fs.readFileSync(encPath);
    const decrypted = cipher!.decryptString(raw).trim();
    if (decrypted.startsWith('v1:')) {
      return decrypted;
    }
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

export class LocalRuntimeManager {
  private readonly opts: LocalRuntimeOptions;
  private child: ChildProcess | null = null;
  private bootToken: string | null = null;
  private startPromise: Promise<LocalEngineStatus> | null = null;
  private stopping = false;
  private stderrTail = '';
  private status: LocalEngineStatus;

  constructor(opts: LocalRuntimeOptions) {
    this.opts = opts;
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

  async start(preferredPort: number): Promise<LocalEngineStatus> {
    if (this.status.state === 'running' && this.child && !this.child.killed) {
      return this.getStatus();
    }
    if (this.startPromise) {
      return this.startPromise;
    }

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

    try {
      const port = await findAvailableLoopbackPort(preferredPort);
      const baseUrl = `http://${DEFAULT_LOCAL_HOST}:${port}`;
      const dataDir = path.resolve(this.opts.dataDir);
      const blobDir = path.join(dataDir, 'blobs');
      fs.mkdirSync(blobDir, { recursive: true, mode: 0o700 });

      const masterKey = ensureMasterEncryptionKey(dataDir, this.opts.cipher);
      const bootToken = crypto.randomBytes(32).toString('hex');
      const webDistDir = resolveWebDistDir({
        webDistDirOverride: this.opts.webDistDirOverride,
        resourcesPath: this.opts.resourcesPath,
        appPath: this.opts.appPath,
      });

      const dbPath = path.join(dataDir, 'bryfo.db');
      const dbUrl = `sqlite://${dbPath.replace(/\\/g, '/')}`;

      const childEnv: NodeJS.ProcessEnv = {
        ...process.env,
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
      };
      if (webDistDir) {
        childEnv.WEB_DIST_DIR = webDistDir;
      }

      this.stopping = false;
      this.stderrTail = '';
      this.bootToken = bootToken;

      const spawner = this.opts.spawnProcess ?? spawn;
      const child = spawner(binPath, [], {
        cwd: dataDir,
        env: childEnv,
        stdio: ['ignore', 'pipe', 'pipe'],
        windowsHide: true,
      });
      this.child = child;

      let earlyExitError: string | null = null;
      const appendLog = (chunk: Buffer) => {
        this.stderrTail = (this.stderrTail + chunk.toString('utf-8')).slice(-MAX_STDERR_CHARS);
      };
      child.stderr?.on('data', appendLog);
      child.stdout?.on('data', appendLog);

      child.once('exit', (code, signal) => {
        if (this.child === child) {
          this.child = null;
          this.bootToken = null;
        }
        const reason = `Local engine exited (code=${code ?? 'null'}, signal=${signal ?? 'none'})`;
        earlyExitError = this.stderrTail ? `${reason}: ${this.stderrTail.trim().slice(-300)}` : reason;
        if (!this.stopping) {
          this.setStatus({
            state: 'error',
            binaryPath: binPath,
            error: earlyExitError,
          });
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

      this.setStatus({
        state: 'running',
        port,
        url: baseUrl,
        mcpUrl: `${baseUrl}/mcp`,
        binaryPath: binPath,
      });
      return this.getStatus();
    } catch (err) {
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
    await this.stop();
    return this.start(preferredPort);
  }

  async stop(timeoutMs = DEFAULT_STOP_TIMEOUT_MS): Promise<LocalEngineStatus> {
    const child = this.child;
    this.stopping = true;
    this.bootToken = null;
    if (!child || child.exitCode !== null) {
      this.child = null;
      this.setStatus({ state: 'stopped' });
      return this.getStatus();
    }

    await new Promise<void>((resolve) => {
      let settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        clearTimeout(killTimer);
        resolve();
      };
      child.once('exit', done);
      const killTimer = setTimeout(() => {
        try {
          child.kill('SIGKILL');
        } catch {
          // ignore already exited
        }
        done();
      }, timeoutMs);

      try {
        child.kill('SIGTERM');
      } catch {
        done();
      }
    });

    if (this.child === child) {
      this.child = null;
    }
    this.setStatus({ state: 'stopped' });
    return this.getStatus();
  }
}
