import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import os from 'node:os';
import path from 'node:path';
import { Readable } from 'node:stream';
import type {
  DesktopMigrationRequest,
  DesktopMigrationSummary,
  LocalEngineStatus,
  MigrationProgress,
  MigrationSourceInspectResult,
  WorkspaceConfig,
} from '../shared/types';

const DEFAULT_TIMEOUT_MS = 30_000;
const IDLE_STALL_TIMEOUT_MS = 120_000;
const PROGRESS_EMIT_INTERVAL_BYTES = 128 * 1024;
const PROGRESS_EMIT_INTERVAL_MS = 100;
const ORPHAN_TEMP_FILE_RE = /^bryfo-migrate-.*\.zip$/;

export type SourceCookieReader = (ws: WorkspaceConfig) => Promise<string | null>;
export type SourceFetchFn = (ws: WorkspaceConfig, input: string, init?: RequestInit) => Promise<Response>;
export type LocalFetchFn = (input: string, init?: RequestInit) => Promise<Response>;

export interface LocalRuntimeLike {
  start(preferredPort: number): Promise<LocalEngineStatus>;
  bootstrapSessionCookie(): Promise<{ url: string; sessionId: string }>;
}

export interface MigrationCoordinatorOptions {
  readSourceCookie?: SourceCookieReader;
  sourceFetch?: SourceFetchFn;
  localFetch?: LocalFetchFn;
  tempDir?: string;
  idleStallTimeoutMs?: number;
}

export interface MigrateToLocalOptions {
  sourceWorkspace: WorkspaceConfig;
  req: DesktopMigrationRequest;
  localRuntime: LocalRuntimeLike;
  localPort: number;
  onProgress?: (progress: MigrationProgress) => void;
  tempDir?: string;
}

interface ElectronCookieLike {
  name: string;
  value: string;
  expirationDate?: number;
}

interface ElectronSessionLike {
  cookies: {
    get(filter: { url: string; name?: string }): Promise<ElectronCookieLike[]>;
  };
  fetch?: (input: string, init?: RequestInit) => Promise<Response>;
}

interface StallGuard {
  signal: AbortSignal;
  touch(): void;
  dispose(): void;
}

function defaultTempDir(): string {
  return path.join(os.tmpdir(), 'bryfo-migrate');
}

function ensurePrivateDir(dirPath: string): void {
  fs.mkdirSync(dirPath, { recursive: true, mode: 0o700 });
  try {
    fs.chmodSync(dirPath, 0o700);
  } catch {
    // Best-effort on platforms without POSIX modes (e.g. Windows).
  }
}

function createAbortError(message: string): Error {
  const err = new Error(message);
  err.name = 'AbortError';
  return err;
}

function createStallGuard(parentSignal: AbortSignal, idleTimeoutMs: number): StallGuard {
  const controller = new AbortController();
  let timer: NodeJS.Timeout | null = null;
  let disposed = false;

  const onParentAbort = () => {
    if (disposed) return;
    const reason = parentSignal.reason instanceof Error
      ? parentSignal.reason
      : createAbortError('Migration cancelled');
    controller.abort(reason);
  };

  if (parentSignal.aborted) {
    onParentAbort();
  } else {
    parentSignal.addEventListener('abort', onParentAbort, { once: true });
  }

  const resetTimer = () => {
    if (disposed || controller.signal.aborted) return;
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => {
      controller.abort(createAbortError('Migration timed out due to inactivity'));
    }, idleTimeoutMs);
    timer.unref?.();
  };

  resetTimer();

  return {
    signal: controller.signal,
    touch: resetTimer,
    dispose: () => {
      if (disposed) return;
      disposed = true;
      if (timer) {
        clearTimeout(timer);
        timer = null;
      }
      parentSignal.removeEventListener('abort', onParentAbort);
    },
  };
}

function combineSignals(a: AbortSignal, timeoutMs: number): { signal: AbortSignal; dispose: () => void } {
  const controller = new AbortController();
  const onAbort = () => {
    const reason = a.reason instanceof Error ? a.reason : createAbortError('Migration cancelled');
    controller.abort(reason);
  };
  if (a.aborted) {
    onAbort();
  } else {
    a.addEventListener('abort', onAbort, { once: true });
  }
  const timer = setTimeout(() => {
    controller.abort(createAbortError(`Request timed out after ${timeoutMs}ms`));
  }, timeoutMs);
  timer.unref?.();
  return {
    signal: controller.signal,
    dispose: () => {
      clearTimeout(timer);
      a.removeEventListener('abort', onAbort);
    },
  };
}

function isRedirectResponse(res: Response): boolean {
  return res.type === 'opaqueredirect' || (res.status >= 300 && res.status < 400);
}

async function getElectronPartitionSession(ws: WorkspaceConfig): Promise<ElectronSessionLike> {
  const electron = await import('electron');
  return electron.session.fromPartition(`persist:bryfo-${ws.id}`) as unknown as ElectronSessionLike;
}

async function defaultReadSourceCookie(ws: WorkspaceConfig): Promise<string | null> {
  const ses = await getElectronPartitionSession(ws);
  const cookies = await ses.cookies.get({ url: ws.url, name: 'bryfo_session' });
  const nowMs = Date.now();
  const match = cookies.find(
    (c) =>
      c.name === 'bryfo_session' &&
      c.value.length > 0 &&
      (!c.expirationDate || c.expirationDate * 1000 > nowMs),
  );
  return match ? match.value : null;
}

async function defaultSourceFetch(ws: WorkspaceConfig, input: string, init?: RequestInit): Promise<Response> {
  const ses = await getElectronPartitionSession(ws);
  if (typeof ses.fetch === 'function') {
    const headers = new Headers(init?.headers);
    headers.delete('cookie');
    return ses.fetch(input, { ...init, headers, credentials: 'include' });
  }
  return fetch(input, init);
}

function normalizeOrigin(rawUrl: string): string {
  const parsed = new URL(rawUrl);
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error('Only http:// and https:// workspace URLs are supported');
  }
  return parsed.origin;
}

async function readApiError(res: Response, fallback: string): Promise<string> {
  try {
    const raw = await res.text();
    if (!raw.trim()) {
      return `${fallback} (HTTP ${res.status})`;
    }
    const parsed = JSON.parse(raw) as { error?: string; code?: string; message?: string };
    const msg = parsed.error || parsed.message;
    if (msg && parsed.code) {
      return `${msg} (${parsed.code})`;
    }
    if (msg) {
      return msg;
    }
    return `${fallback} (HTTP ${res.status})`;
  } catch {
    return `${fallback} (HTTP ${res.status})`;
  }
}

function readApiErrorText(raw: string, status: number, fallback: string): string {
  try {
    if (!raw.trim()) {
      return `${fallback} (HTTP ${status})`;
    }
    const parsed = JSON.parse(raw) as { error?: string; code?: string; message?: string };
    const msg = parsed.error || parsed.message;
    if (msg && parsed.code) {
      return `${msg} (${parsed.code})`;
    }
    if (msg) {
      return msg;
    }
    return `${fallback} (HTTP ${status})`;
  } catch {
    return `${fallback} (HTTP ${status})`;
  }
}

function removeTempFileQuietly(filePath: string): void {
  try {
    if (fs.existsSync(filePath)) {
      fs.unlinkSync(filePath);
    }
  } catch {
    // Best-effort cleanup of temporary archive.
  }
}

function parseOmittedAttachmentsHeader(headerValue: string | null): number {
  if (!headerValue) return 0;
  const parsed = Number.parseInt(headerValue.trim(), 10);
  if (!Number.isFinite(parsed) || parsed <= 0) return 0;
  return parsed;
}

function buildMultipartEnvelope(
  fields: Array<{ name: string; value: string }>,
  fileFieldName: string,
  fileName: string,
  fileContentType: string,
): { boundary: string; preamble: Buffer; epilogue: Buffer } {
  const boundary = `----BryfoMigrate${crypto.randomBytes(16).toString('hex')}`;
  const parts: string[] = [];
  for (const field of fields) {
    parts.push(
      `--${boundary}\r\n` +
        `Content-Disposition: form-data; name="${field.name}"\r\n\r\n` +
        `${field.value}\r\n`,
    );
  }
  parts.push(
    `--${boundary}\r\n` +
      `Content-Disposition: form-data; name="${fileFieldName}"; filename="${fileName}"\r\n` +
      `Content-Type: ${fileContentType}\r\n\r\n`,
  );
  const preamble = Buffer.from(parts.join(''), 'utf-8');
  const epilogue = Buffer.from(`\r\n--${boundary}--\r\n`, 'utf-8');
  return { boundary, preamble, epilogue };
}

async function waitForDrain(stream: fs.WriteStream | http.ClientRequest, signal: AbortSignal): Promise<void> {
  if (signal.aborted) {
    throw signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled');
  }
  await new Promise<void>((resolve, reject) => {
    const cleanup = () => {
      stream.off('drain', onDrain);
      stream.off('error', onError);
      signal.removeEventListener('abort', onAbort);
    };
    const onDrain = () => {
      cleanup();
      resolve();
    };
    const onError = (err: Error) => {
      cleanup();
      reject(err);
    };
    const onAbort = () => {
      cleanup();
      reject(signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled'));
    };
    stream.once('drain', onDrain);
    stream.once('error', onError);
    signal.addEventListener('abort', onAbort, { once: true });
  });
}

async function streamResponseToSecureFile(
  res: Response,
  filePath: string,
  onBytes: (bytesTransferred: number) => void,
  stallGuard: StallGuard,
): Promise<number> {
  const { signal } = stallGuard;
  if (signal.aborted) {
    await res.body?.cancel().catch(() => {});
    throw signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled');
  }

  const ws = fs.createWriteStream(filePath, { flags: 'wx', mode: 0o600 });
  let streamError: Error | null = null;
  let bytesTransferred = 0;
  let lastEmitBytes = 0;
  let lastEmitAt = Date.now();

  const onStreamError = (err: Error) => {
    streamError = err;
  };
  ws.on('error', onStreamError);

  const waitStreamClose = () =>
    new Promise<void>((resolve) => {
      if (ws.closed) {
        resolve();
        return;
      }
      ws.once('close', () => resolve());
    });

  const writeChunk = async (chunk: Buffer): Promise<void> => {
    if (streamError) throw streamError;
    if (signal.aborted) {
      throw signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled');
    }
    stallGuard.touch();
    if (!ws.write(chunk)) {
      await waitForDrain(ws, signal);
    }
    bytesTransferred += chunk.length;
    const now = Date.now();
    if (
      bytesTransferred - lastEmitBytes >= PROGRESS_EMIT_INTERVAL_BYTES ||
      now - lastEmitAt >= PROGRESS_EMIT_INTERVAL_MS
    ) {
      lastEmitBytes = bytesTransferred;
      lastEmitAt = now;
      onBytes(bytesTransferred);
    }
  };

  let reader: ReadableStreamDefaultReader<Uint8Array> | null = null;
  const onAbort = () => {
    void reader?.cancel(signal.reason).catch(() => {});
    ws.destroy();
  };
  signal.addEventListener('abort', onAbort, { once: true });

  try {
    if (!res.body) {
      const buf = Buffer.from(await res.arrayBuffer());
      if (buf.length > 0) {
        await writeChunk(buf);
      }
    } else {
      reader = res.body.getReader();
      while (true) {
        if (signal.aborted) {
          throw signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled');
        }
        const { done, value } = await reader.read();
        if (done) break;
        if (value && value.byteLength > 0) {
          await writeChunk(Buffer.from(value.buffer, value.byteOffset, value.byteLength));
        }
      }
    }

    if (streamError) throw streamError;

    await new Promise<void>((resolve, reject) => {
      const onFinish = () => {
        ws.off('error', onEndError);
        resolve();
      };
      const onEndError = (err: Error) => {
        ws.off('finish', onFinish);
        reject(err);
      };
      ws.once('finish', onFinish);
      ws.once('error', onEndError);
      ws.end();
    });

    onBytes(bytesTransferred);
    return bytesTransferred;
  } catch (err) {
    if (reader) {
      await reader.cancel().catch(() => {});
    }
    if (!ws.destroyed) {
      ws.destroy();
    }
    await waitStreamClose();
    if (signal.aborted) {
      throw signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled');
    }
    throw err;
  } finally {
    signal.removeEventListener('abort', onAbort);
    ws.off('error', onStreamError);
    if (reader) {
      try {
        reader.releaseLock();
      } catch {
        // Ignore release errors after cancel.
      }
    }
  }
}

async function streamMultipartUploadNodeHttp(params: {
  url: string;
  headers: Record<string, string>;
  preamble: Buffer;
  epilogue: Buffer;
  filePath: string;
  fileSize: number;
  stallGuard: StallGuard;
}): Promise<{ status: number; rawBody: string }> {
  const { url, headers, preamble, epilogue, filePath, fileSize, stallGuard } = params;
  const { signal } = stallGuard;
  const target = new URL(url);
  const client = target.protocol === 'https:' ? https : http;
  const totalLength = preamble.length + fileSize + epilogue.length;

  return new Promise<{ status: number; rawBody: string }>((resolve, reject) => {
    let settled = false;
    let fileStream: fs.ReadStream | null = null;

    const fail = (err: unknown) => {
      if (settled) return;
      settled = true;
      signal.removeEventListener('abort', onAbort);
      if (fileStream && !fileStream.destroyed) {
        fileStream.destroy();
      }
      reject(err instanceof Error ? err : new Error(String(err)));
    };

    const req = client.request(
      {
        protocol: target.protocol,
        hostname: target.hostname,
        port: target.port || (target.protocol === 'https:' ? 443 : 80),
        path: `${target.pathname}${target.search}`,
        method: 'POST',
        headers: {
          ...headers,
          'Content-Length': String(totalLength),
        },
      },
      (res) => {
        const chunks: Buffer[] = [];
        res.on('data', (chunk) => {
          stallGuard.touch();
          chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk));
        });
        res.on('end', () => {
          if (settled) return;
          settled = true;
          signal.removeEventListener('abort', onAbort);
          resolve({
            status: res.statusCode ?? 0,
            rawBody: Buffer.concat(chunks).toString('utf-8'),
          });
        });
        res.on('error', fail);
      },
    );

    const onAbort = () => {
      const err = signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled');
      req.destroy(err);
      fail(err);
    };

    req.on('error', fail);

    if (signal.aborted) {
      onAbort();
      return;
    }
    signal.addEventListener('abort', onAbort, { once: true });

    const pump = async () => {
      stallGuard.touch();
      if (!req.write(preamble)) {
        await waitForDrain(req, signal);
      }

      fileStream = fs.createReadStream(filePath);
      fileStream.on('error', (err) => {
        req.destroy(err);
        fail(err);
      });

      for await (const chunk of fileStream) {
        if (settled) return;
        if (signal.aborted) {
          throw signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled');
        }
        stallGuard.touch();
        const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
        if (!req.write(buf)) {
          await waitForDrain(req, signal);
        }
      }

      if (settled) return;
      stallGuard.touch();
      if (!req.write(epilogue)) {
        await waitForDrain(req, signal);
      }
      req.end();
    };

    void pump().catch((err) => {
      req.destroy(err instanceof Error ? err : undefined);
      fail(err);
    });
  });
}

function createStreamingMultipartBody(
  preamble: Buffer,
  filePath: string,
  epilogue: Buffer,
  stallGuard: StallGuard,
): ReadableStream<Uint8Array> {
  const { signal } = stallGuard;
  async function* generate(): AsyncGenerator<Buffer> {
    stallGuard.touch();
    yield preamble;
    const fileStream = fs.createReadStream(filePath);
    const onAbort = () => {
      if (!fileStream.destroyed) {
        fileStream.destroy(signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled'));
      }
    };
    signal.addEventListener('abort', onAbort, { once: true });
    try {
      for await (const chunk of fileStream) {
        if (signal.aborted) {
          throw signal.reason instanceof Error ? signal.reason : createAbortError('Migration cancelled');
        }
        stallGuard.touch();
        yield Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
      }
      stallGuard.touch();
      yield epilogue;
    } finally {
      signal.removeEventListener('abort', onAbort);
      if (!fileStream.destroyed) {
        fileStream.destroy();
      }
    }
  }
  return Readable.toWeb(Readable.from(generate())) as unknown as ReadableStream<Uint8Array>;
}

/**
 * Coordinates direct, main-process-only migration from a Cloud or Self-Hosted
 * Bryfo workspace into the local SQLite sidecar without ever exposing source
 * session cookies or ephemeral export passphrases to renderer JS.
 */
export class MigrationCoordinator {
  private readonly readSourceCookie: SourceCookieReader;
  private readonly sourceFetch: SourceFetchFn;
  private readonly injectedLocalFetch: LocalFetchFn | null;
  private readonly tempDir: string;
  private readonly idleStallTimeoutMs: number;
  private activeController: AbortController | null = null;

  constructor(opts: MigrationCoordinatorOptions = {}) {
    this.readSourceCookie = opts.readSourceCookie ?? defaultReadSourceCookie;
    this.sourceFetch = opts.sourceFetch ?? defaultSourceFetch;
    this.injectedLocalFetch = opts.localFetch ?? null;
    this.tempDir = opts.tempDir ?? defaultTempDir();
    this.idleStallTimeoutMs = opts.idleStallTimeoutMs ?? IDLE_STALL_TIMEOUT_MS;
  }

  isRunning(): boolean {
    return this.activeController !== null;
  }

  cancel(): boolean {
    if (!this.activeController || this.activeController.signal.aborted) {
      return false;
    }
    this.activeController.abort(createAbortError('Migration cancelled'));
    return true;
  }

  cleanupOrphanTempFiles(): number {
    let removed = 0;
    try {
      if (!fs.existsSync(this.tempDir)) return 0;
      for (const entry of fs.readdirSync(this.tempDir)) {
        if (!ORPHAN_TEMP_FILE_RE.test(entry)) continue;
        const fullPath = path.join(this.tempDir, entry);
        try {
          const stat = fs.statSync(fullPath);
          if (stat.isFile()) {
            fs.unlinkSync(fullPath);
            removed += 1;
          }
        } catch {
          // Best-effort cleanup.
        }
      }
    } catch {
      // Best-effort cleanup.
    }
    return removed;
  }

  async inspectSource(ws: WorkspaceConfig): Promise<MigrationSourceInspectResult> {
    let sourceOrigin: string;
    try {
      sourceOrigin = normalizeOrigin(ws.url);
    } catch (err) {
      return {
        loggedIn: false,
        error: err instanceof Error ? err.message : 'Invalid workspace URL',
      };
    }

    let cookie: string | null;
    try {
      cookie = await this.readSourceCookie(ws);
    } catch (err) {
      return {
        loggedIn: false,
        error: err instanceof Error ? err.message : 'Failed to inspect workspace session',
      };
    }

    if (!cookie) {
      return { loggedIn: false };
    }

    try {
      const res = await this.sourceFetch(ws, `${sourceOrigin}/api/v1/auth/me`, {
        method: 'GET',
        headers: {
          Accept: 'application/json',
          Cookie: `bryfo_session=${cookie}`,
        },
        credentials: 'include',
        redirect: 'manual',
        signal: AbortSignal.timeout(DEFAULT_TIMEOUT_MS),
      });

      if (isRedirectResponse(res)) {
        await res.body?.cancel().catch(() => {});
        return {
          loggedIn: false,
          error: 'Source workspace redirected unexpectedly while checking session',
        };
      }
      if (res.status === 401 || res.status === 403) {
        return { loggedIn: false };
      }
      if (!res.ok) {
        return {
          loggedIn: false,
          error: await readApiError(res, 'Failed to read source workspace profile'),
        };
      }

      const body = (await res.json()) as {
        user?: {
          email?: string;
          display_name?: string;
          totp_enabled?: boolean;
          has_password?: boolean;
          has_passkeys?: boolean;
          has_oidc?: boolean;
        };
      };
      const user = body?.user;
      if (!user || typeof user.email !== 'string' || !user.email) {
        return {
          loggedIn: false,
          error: 'Source workspace returned an invalid profile response',
        };
      }

      return {
        loggedIn: true,
        email: user.email,
        displayName: user.display_name,
        totpEnabled: Boolean(user.totp_enabled),
        hasPassword: Boolean(user.has_password),
        hasPasskeys: Boolean(user.has_passkeys),
        hasOidc: Boolean(user.has_oidc),
      };
    } catch (err) {
      return {
        loggedIn: false,
        error: err instanceof Error ? err.message : 'Failed to connect to source workspace',
      };
    }
  }

  async migrateToLocal(opts: MigrateToLocalOptions): Promise<DesktopMigrationSummary> {
    if (this.activeController !== null) {
      throw new Error('A migration is already in progress');
    }

    const { sourceWorkspace, req, localRuntime, localPort, onProgress } = opts;
    const emit = (progress: MigrationProgress) => {
      onProgress?.(progress);
    };

    const sourceOrigin = normalizeOrigin(sourceWorkspace.url);
    if (req.scope !== 'config_only' && req.scope !== 'full') {
      throw new Error(`Unsupported migration scope: ${String(req.scope)}`);
    }

    const controller = new AbortController();
    this.activeController = controller;

    let ephemeralPassphrase = '';
    let fallbackLegacyExport = false;
    let bytesTransferred = 0;
    let omittedRemoteAttachments = 0;

    const baseTempDir = opts.tempDir || this.tempDir;
    ensurePrivateDir(baseTempDir);
    const tempZipPath = path.join(baseTempDir, `bryfo-migrate-${crypto.randomBytes(12).toString('hex')}.zip`);

    try {
      // Step A: Mint Step-Up token on source workspace.
      emit({
        phase: 'authenticating',
        message: 'Verifying source workspace credentials...',
      });

      const sourceCookie = await this.readSourceCookie(sourceWorkspace);
      if (!sourceCookie) {
        throw new Error('Source workspace is not signed in. Please sign in before migrating.');
      }

      const stepUpAbort = combineSignals(controller.signal, DEFAULT_TIMEOUT_MS);
      let stepUpRes: Response;
      try {
        stepUpRes = await this.sourceFetch(sourceWorkspace, `${sourceOrigin}/api/v1/auth/step-up`, {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            Accept: 'application/json',
            Origin: sourceOrigin,
            Cookie: `bryfo_session=${sourceCookie}`,
          },
          credentials: 'include',
          redirect: 'manual',
          body: JSON.stringify({
            password: req.stepUpPassword ?? '',
            totp_code: req.stepUpTotp ?? '',
          }),
          signal: stepUpAbort.signal,
        });
      } finally {
        stepUpAbort.dispose();
      }

      if (isRedirectResponse(stepUpRes)) {
        await stepUpRes.body?.cancel().catch(() => {});
        throw new Error('Source workspace redirected unexpectedly during Step-Up verification');
      }
      if (!stepUpRes.ok) {
        throw new Error(await readApiError(stepUpRes, 'Step-Up verification failed'));
      }

      const stepUpBody = (await stepUpRes.json()) as { token?: string };
      const stepUpToken = typeof stepUpBody?.token === 'string' ? stepUpBody.token.trim() : '';
      if (!stepUpToken) {
        throw new Error('Source workspace did not return a Step-Up token');
      }

      // Step B: Export workspace archive to a 0600 temporary file with idle stall watchdog.
      if (req.includeCredentials) {
        ephemeralPassphrase = crypto.randomBytes(24).toString('base64url');
      }

      emit({
        phase: 'downloading',
        message: 'Exporting source workspace archive...',
        bytesTransferred: 0,
      });

      const downloadGuard = createStallGuard(controller.signal, this.idleStallTimeoutMs);
      try {
        let exportRes = await this.sourceFetch(sourceWorkspace, `${sourceOrigin}/api/v1/account/export`, {
          method: 'POST',
          headers: {
            'X-Bryfo-Step-Up': stepUpToken,
            'Content-Type': 'application/json',
            Accept: 'application/zip, application/json',
            Origin: sourceOrigin,
            Cookie: `bryfo_session=${sourceCookie}`,
          },
          credentials: 'include',
          redirect: 'manual',
          body: JSON.stringify({
            scope: req.scope,
            include_credentials: req.includeCredentials,
            passphrase: ephemeralPassphrase,
          }),
          signal: downloadGuard.signal,
        });

        if (exportRes.status === 404 || exportRes.status === 405) {
          await exportRes.body?.cancel().catch(() => {});
          // Legacy Bryfo server before POST /account/export existed.
          ephemeralPassphrase = '';
          fallbackLegacyExport = true;
          emit({
            phase: 'downloading',
            message: 'Falling back to legacy archive export...',
            bytesTransferred: 0,
            fallbackLegacyExport: true,
          });

          downloadGuard.touch();
          exportRes = await this.sourceFetch(
            sourceWorkspace,
            `${sourceOrigin}/api/v1/account/export?scope=${encodeURIComponent(req.scope)}`,
            {
              method: 'GET',
              headers: {
                'X-Bryfo-Step-Up': stepUpToken,
                Accept: 'application/zip, application/json',
                Cookie: `bryfo_session=${sourceCookie}`,
              },
              credentials: 'include',
              redirect: 'manual',
              signal: downloadGuard.signal,
            },
          );
        }

        if (isRedirectResponse(exportRes)) {
          await exportRes.body?.cancel().catch(() => {});
          throw new Error('Source workspace redirected unexpectedly during archive export');
        }
        if (!exportRes.ok) {
          throw new Error(await readApiError(exportRes, 'Failed to export source workspace'));
        }

        omittedRemoteAttachments = parseOmittedAttachmentsHeader(
          exportRes.headers.get('X-Bryfo-Export-Omitted-Attachments'),
        );

        bytesTransferred = await streamResponseToSecureFile(
          exportRes,
          tempZipPath,
          (bytes) => {
            emit({
              phase: 'downloading',
              message: 'Downloading workspace archive...',
              bytesTransferred: bytes,
              fallbackLegacyExport,
            });
          },
          downloadGuard,
        );
      } finally {
        downloadGuard.dispose();
      }

      if (controller.signal.aborted) {
        throw controller.signal.reason instanceof Error
          ? controller.signal.reason
          : createAbortError('Migration cancelled');
      }

      // Step C: Ensure local SQLite engine is running and bootstrap session cookie.
      emit({
        phase: 'starting_local',
        message: 'Starting local SQLite engine...',
        bytesTransferred,
        fallbackLegacyExport,
      });

      const localStatus = await localRuntime.start(localPort);
      if (!localStatus.url) {
        throw new Error('Local engine started without reporting a URL');
      }
      const { url: localUrl, sessionId: localSessionId } = await localRuntime.bootstrapSessionCookie();
      const localOrigin = normalizeOrigin(localUrl);

      // Step C.5: Mint local Step-Up token (local_boot sessions succeed with empty JSON body).
      const localFetchFn = this.injectedLocalFetch ?? fetch;
      const localStepUpAbort = combineSignals(controller.signal, DEFAULT_TIMEOUT_MS);
      let localStepUpRes: Response;
      try {
        localStepUpRes = await localFetchFn(`${localOrigin}/api/v1/auth/step-up`, {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            Accept: 'application/json',
            Cookie: `bryfo_session=${localSessionId}`,
            Origin: localOrigin,
          },
          body: '{}',
          signal: localStepUpAbort.signal,
        });
      } finally {
        localStepUpAbort.dispose();
      }

      if (!localStepUpRes.ok) {
        throw new Error(await readApiError(localStepUpRes, 'Failed to obtain local Step-Up token'));
      }
      const localStepUpBody = (await localStepUpRes.json()) as { token?: string };
      const localStepUpToken = typeof localStepUpBody?.token === 'string' ? localStepUpBody.token.trim() : '';
      if (!localStepUpToken) {
        throw new Error('Local engine did not return a Step-Up token');
      }

      // Step D: Stream archive into local SQLite engine via true O(1) multipart upload.
      emit({
        phase: 'restoring',
        message: 'Restoring workspace into local SQLite engine...',
        bytesTransferred,
        fallbackLegacyExport,
      });

      const fields: Array<{ name: string; value: string }> = [
        { name: 'restore_config', value: 'true' },
        { name: 'restore_mail', value: req.scope === 'full' ? 'true' : 'false' },
      ];
      if (ephemeralPassphrase) {
        fields.push({ name: 'passphrase', value: ephemeralPassphrase });
      }
      fields.push({ name: 'skip_credentials', value: ephemeralPassphrase ? 'false' : 'true' });

      const { boundary, preamble, epilogue } = buildMultipartEnvelope(
        fields,
        'file',
        'bryfo-migrate.zip',
        'application/zip',
      );
      const stat = fs.statSync(tempZipPath);
      const totalLength = preamble.length + stat.size + epilogue.length;
      const restoreHeaders: Record<string, string> = {
        Cookie: `bryfo_session=${localSessionId}`,
        Origin: localOrigin,
        Accept: 'application/json',
        'X-Bryfo-Step-Up': localStepUpToken,
        'Content-Type': `multipart/form-data; boundary=${boundary}`,
      };

      const uploadGuard = createStallGuard(controller.signal, this.idleStallTimeoutMs);
      let restoreBody: { result?: DesktopMigrationSummary };
      try {
        if (!this.injectedLocalFetch) {
          const { status, rawBody } = await streamMultipartUploadNodeHttp({
            url: `${localOrigin}/api/v1/account/restore`,
            headers: restoreHeaders,
            preamble,
            epilogue,
            filePath: tempZipPath,
            fileSize: stat.size,
            stallGuard: uploadGuard,
          });
          if (status < 200 || status >= 300) {
            throw new Error(readApiErrorText(rawBody, status, 'Failed to restore archive into local workspace'));
          }
          restoreBody = JSON.parse(rawBody) as { result?: DesktopMigrationSummary };
        } else {
          const streamBody = createStreamingMultipartBody(preamble, tempZipPath, epilogue, uploadGuard);
          const init: RequestInit & { duplex: 'half' } = {
            method: 'POST',
            headers: {
              ...restoreHeaders,
              'Content-Length': String(totalLength),
            },
            body: streamBody,
            duplex: 'half',
            signal: uploadGuard.signal,
          };
          const restoreRes = await this.injectedLocalFetch(`${localOrigin}/api/v1/account/restore`, init);
          if (!restoreRes.ok) {
            throw new Error(await readApiError(restoreRes, 'Failed to restore archive into local workspace'));
          }
          restoreBody = (await restoreRes.json()) as { result?: DesktopMigrationSummary };
        }
      } finally {
        uploadGuard.dispose();
      }

      if (!restoreBody?.result) {
        throw new Error('Local engine did not return a migration summary');
      }

      const summary: DesktopMigrationSummary =
        omittedRemoteAttachments > 0
          ? {
              ...restoreBody.result,
              omitted_remote_attachments: Math.max(
                restoreBody.result.omitted_remote_attachments ?? 0,
                omittedRemoteAttachments,
              ),
            }
          : restoreBody.result;

      emit({
        phase: 'done',
        message: 'Migration completed',
        bytesTransferred,
        fallbackLegacyExport,
        summary,
      });
      return summary;
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      emit({
        phase: 'error',
        message,
        error: message,
        bytesTransferred,
        fallbackLegacyExport,
      });
      throw err;
    } finally {
      ephemeralPassphrase = '';
      this.activeController = null;
      removeTempFileQuietly(tempZipPath);
    }
  }
}
