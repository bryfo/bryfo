import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import type {
  DesktopMigrationRequest,
  DesktopMigrationSummary,
  LocalEngineStatus,
  MigrationProgress,
  MigrationSourceInspectResult,
  WorkspaceConfig,
} from '../shared/types';

const DEFAULT_TIMEOUT_MS = 30_000;
const EXPORT_TIMEOUT_MS = 10 * 60_000;
const RESTORE_TIMEOUT_MS = 10 * 60_000;
const PROGRESS_EMIT_INTERVAL_BYTES = 128 * 1024;
const PROGRESS_EMIT_INTERVAL_MS = 100;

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
}

export interface MigrateToLocalOptions {
  sourceWorkspace: WorkspaceConfig;
  req: DesktopMigrationRequest;
  localRuntime: LocalRuntimeLike;
  localPort: number;
  onProgress?: (progress: MigrationProgress) => void;
  tempDir?: string;
}

interface ElectronSessionLike {
  cookies: {
    get(filter: { url: string; name?: string }): Promise<Array<{ name: string; value: string }>>;
  };
  fetch?: (input: string, init?: RequestInit) => Promise<Response>;
}

async function getElectronPartitionSession(ws: WorkspaceConfig): Promise<ElectronSessionLike> {
  const electron = await import('electron');
  return electron.session.fromPartition(`persist:bryfo-${ws.id}`) as unknown as ElectronSessionLike;
}

async function defaultReadSourceCookie(ws: WorkspaceConfig): Promise<string | null> {
  const ses = await getElectronPartitionSession(ws);
  const cookies = await ses.cookies.get({ url: ws.url });
  const match = cookies.find((c) => c.name === 'bryfo_session' && c.value.length > 0);
  return match ? match.value : null;
}

async function defaultSourceFetch(ws: WorkspaceConfig, input: string, init?: RequestInit): Promise<Response> {
  const ses = await getElectronPartitionSession(ws);
  if (typeof ses.fetch === 'function') {
    return ses.fetch(input, init);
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

function removeTempFileQuietly(filePath: string): void {
  try {
    if (fs.existsSync(filePath)) {
      fs.unlinkSync(filePath);
    }
  } catch {
    // Best-effort cleanup of temporary archive.
  }
}

async function streamResponseToSecureFile(
  res: Response,
  filePath: string,
  onBytes: (bytesTransferred: number) => void,
): Promise<number> {
  const fd = fs.openSync(filePath, 'wx', 0o600);
  let closed = false;
  let bytesTransferred = 0;
  let lastEmitBytes = 0;
  let lastEmitAt = Date.now();

  const writeBuffer = async (chunk: Buffer): Promise<void> => {
    let offset = 0;
    while (offset < chunk.length) {
      const written = fs.writeSync(fd, chunk, offset, chunk.length - offset);
      offset += written;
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

  try {
    if (!res.body) {
      const buf = Buffer.from(await res.arrayBuffer());
      if (buf.length > 0) {
        await writeBuffer(buf);
      }
      onBytes(bytesTransferred);
      return bytesTransferred;
    }

    const reader = res.body.getReader();
    try {
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        if (value && value.byteLength > 0) {
          await writeBuffer(Buffer.from(value.buffer, value.byteOffset, value.byteLength));
        }
      }
    } finally {
      reader.releaseLock();
    }
    onBytes(bytesTransferred);
    return bytesTransferred;
  } finally {
    if (!closed) {
      closed = true;
      try {
        fs.closeSync(fd);
      } catch {
        // Ignore close error during cleanup.
      }
    }
  }
}

/**
 * Coordinates direct, main-process-only migration from a Cloud or Self-Hosted
 * Bryfo workspace into the local SQLite sidecar without ever exposing source
 * session cookies or ephemeral export passphrases to renderer JS.
 */
export class MigrationCoordinator {
  private readonly readSourceCookie: SourceCookieReader;
  private readonly sourceFetch: SourceFetchFn;
  private readonly localFetch: LocalFetchFn;

  constructor(opts: MigrationCoordinatorOptions = {}) {
    this.readSourceCookie = opts.readSourceCookie ?? defaultReadSourceCookie;
    this.sourceFetch = opts.sourceFetch ?? defaultSourceFetch;
    this.localFetch = opts.localFetch ?? fetch;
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
        signal: AbortSignal.timeout(DEFAULT_TIMEOUT_MS),
      });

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
      };
    } catch (err) {
      return {
        loggedIn: false,
        error: err instanceof Error ? err.message : 'Failed to connect to source workspace',
      };
    }
  }

  async migrateToLocal(opts: MigrateToLocalOptions): Promise<DesktopMigrationSummary> {
    const { sourceWorkspace, req, localRuntime, localPort, onProgress } = opts;
    const emit = (progress: MigrationProgress) => {
      onProgress?.(progress);
    };

    const sourceOrigin = normalizeOrigin(sourceWorkspace.url);
    if (req.scope !== 'config_only' && req.scope !== 'full') {
      throw new Error(`Unsupported migration scope: ${String(req.scope)}`);
    }

    let ephemeralPassphrase = '';
    let fallbackLegacyExport = false;
    let bytesTransferred = 0;

    const baseTempDir = opts.tempDir || os.tmpdir();
    fs.mkdirSync(baseTempDir, { recursive: true });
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

      const stepUpRes = await this.sourceFetch(sourceWorkspace, `${sourceOrigin}/api/v1/auth/step-up`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'application/json',
          Origin: sourceOrigin,
          Cookie: `bryfo_session=${sourceCookie}`,
        },
        credentials: 'include',
        body: JSON.stringify({
          password: req.stepUpPassword ?? '',
          totp_code: req.stepUpTotp ?? '',
        }),
        signal: AbortSignal.timeout(DEFAULT_TIMEOUT_MS),
      });

      if (!stepUpRes.ok) {
        throw new Error(await readApiError(stepUpRes, 'Step-Up verification failed'));
      }

      const stepUpBody = (await stepUpRes.json()) as { token?: string };
      const stepUpToken = typeof stepUpBody?.token === 'string' ? stepUpBody.token.trim() : '';
      if (!stepUpToken) {
        throw new Error('Source workspace did not return a Step-Up token');
      }

      // Step B: Export workspace archive to a 0600 temporary file.
      if (req.includeCredentials) {
        ephemeralPassphrase = crypto.randomBytes(24).toString('base64url');
      }

      emit({
        phase: 'downloading',
        message: 'Exporting source workspace archive...',
        bytesTransferred: 0,
      });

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
        body: JSON.stringify({
          scope: req.scope,
          include_credentials: req.includeCredentials,
          passphrase: ephemeralPassphrase,
        }),
        signal: AbortSignal.timeout(EXPORT_TIMEOUT_MS),
      });

      if (exportRes.status === 404 || exportRes.status === 405) {
        // Legacy Bryfo server before POST /account/export existed.
        ephemeralPassphrase = '';
        fallbackLegacyExport = true;
        emit({
          phase: 'downloading',
          message: 'Falling back to legacy archive export...',
          bytesTransferred: 0,
          fallbackLegacyExport: true,
        });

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
            signal: AbortSignal.timeout(EXPORT_TIMEOUT_MS),
          },
        );
      }

      if (!exportRes.ok) {
        throw new Error(await readApiError(exportRes, 'Failed to export source workspace'));
      }

      bytesTransferred = await streamResponseToSecureFile(exportRes, tempZipPath, (bytes) => {
        emit({
          phase: 'downloading',
          message: 'Downloading workspace archive...',
          bytesTransferred: bytes,
          fallbackLegacyExport,
        });
      });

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

      // Step D: Restore archive into local SQLite engine.
      emit({
        phase: 'restoring',
        message: 'Restoring workspace into local SQLite engine...',
        bytesTransferred,
        fallbackLegacyExport,
      });

      const form = new FormData();
      const zipBytes = fs.readFileSync(tempZipPath);
      form.append('file', new Blob([zipBytes], { type: 'application/zip' }), 'bryfo-migrate.zip');
      form.append('restore_config', 'true');
      form.append('restore_mail', req.scope === 'full' ? 'true' : 'false');
      if (ephemeralPassphrase) {
        form.append('passphrase', ephemeralPassphrase);
      }
      form.append('skip_credentials', ephemeralPassphrase ? 'false' : 'true');

      const restoreRes = await this.localFetch(`${localOrigin}/api/v1/account/restore`, {
        method: 'POST',
        headers: {
          Cookie: `bryfo_session=${localSessionId}`,
          Origin: localOrigin,
          Accept: 'application/json',
        },
        body: form,
        signal: AbortSignal.timeout(RESTORE_TIMEOUT_MS),
      });

      if (!restoreRes.ok) {
        throw new Error(await readApiError(restoreRes, 'Failed to restore archive into local workspace'));
      }

      const restoreBody = (await restoreRes.json()) as { result?: DesktopMigrationSummary };
      if (!restoreBody?.result) {
        throw new Error('Local engine did not return a migration summary');
      }

      const summary = restoreBody.result;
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
      removeTempFileQuietly(tempZipPath);
    }
  }
}
