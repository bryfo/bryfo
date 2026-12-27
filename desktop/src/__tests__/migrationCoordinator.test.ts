import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import {
  MigrationCoordinator,
  type LocalRuntimeLike,
} from '../main/migrationCoordinator';
import type {
  DesktopMigrationSummary,
  MigrationProgress,
  WorkspaceConfig,
} from '../shared/types';

const tempDirs: string[] = [];
const servers: http.Server[] = [];

function makeTempDir(): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bryfo-migrate-test-'));
  tempDirs.push(dir);
  return dir;
}

async function startMockServer(
  handler: (req: http.IncomingMessage, res: http.ServerResponse) => void,
): Promise<{ url: string; server: http.Server }> {
  const server = http.createServer(handler);
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const addr = server.address();
  if (!addr || typeof addr === 'string') {
    throw new Error('Failed to bind mock server');
  }
  servers.push(server);
  return { url: `http://127.0.0.1:${addr.port}`, server };
}

function readRequestBody(req: http.IncomingMessage): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk) => chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk)));
    req.on('end', () => resolve(Buffer.concat(chunks)));
    req.on('error', reject);
  });
}

function sampleSummary(overrides: Partial<DesktopMigrationSummary> = {}): DesktopMigrationSummary {
  return {
    scope: 'full',
    accounts_created: 1,
    accounts_updated: 0,
    accounts_credentials_restored: 1,
    auth_required_accounts: [],
    labels_restored: 3,
    rules_restored: 2,
    templates_restored: 1,
    contacts_restored: 5,
    trusted_senders_restored: 2,
    screener_senders_restored: 0,
    unsubscribed_restored: 0,
    notes_restored: 1,
    privacy_restored: true,
    ai_config_restored: true,
    ai_key_restored: true,
    alias_key_restored: false,
    has_credentials_vault: true,
    credentials_unlocked: true,
    messages_imported: 42,
    messages_skipped: 0,
    messages_failed: 0,
    ...overrides,
  };
}

function makeWorkspace(url: string): WorkspaceConfig {
  return {
    id: 'ws-source-1',
    name: 'Bryfo Cloud',
    url,
    kind: 'cloud',
    color: '#2563eb',
    createdAt: new Date().toISOString(),
  };
}

afterEach(async () => {
  while (servers.length > 0) {
    const srv = servers.pop()!;
    await new Promise<void>((resolve) => srv.close(() => resolve()));
  }
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop()!;
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

describe('MigrationCoordinator', () => {
  it('inspectSource reads /api/v1/auth/me with source cookie and maps profile fields', async () => {
    let seenCookie = '';
    const source = await startMockServer((req, res) => {
      if (req.method === 'GET' && req.url === '/api/v1/auth/me') {
        seenCookie = req.headers.cookie ?? '';
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(
          JSON.stringify({
            user: {
              email: 'alice@example.com',
              display_name: 'Alice',
              totp_enabled: true,
              has_password: true,
              has_passkeys: true,
              has_oidc: true,
            },
          }),
        );
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const coordinator = new MigrationCoordinator({
      readSourceCookie: async () => 'src-session-abc',
      sourceFetch: async (_ws, input, init) => fetch(input, init),
    });

    const info = await coordinator.inspectSource(makeWorkspace(source.url));
    expect(seenCookie).toBe('bryfo_session=src-session-abc');
    expect(info).toEqual({
      loggedIn: true,
      email: 'alice@example.com',
      displayName: 'Alice',
      totpEnabled: true,
      hasPassword: true,
      hasPasskeys: true,
      hasOidc: true,
    });
  });

  it('inspectSource rejects unexpected redirects so cookies cannot leak', async () => {
    const source = await startMockServer((_req, res) => {
      res.writeHead(302, { Location: 'http://evil.example/api/v1/auth/me' });
      res.end();
    });

    const coordinator = new MigrationCoordinator({
      readSourceCookie: async () => 'src-session-abc',
      sourceFetch: async (_ws, input, init) => fetch(input, init),
    });

    const info = await coordinator.inspectSource(makeWorkspace(source.url));
    expect(info.loggedIn).toBe(false);
    expect(info.error).toMatch(/redirect/i);
  });

  it('inspectSource returns loggedIn: false when unauthenticated (401)', async () => {
    const source = await startMockServer((_req, res) => {
      res.writeHead(401, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ error: 'unauthorized' }));
    });

    const coordinator = new MigrationCoordinator({
      readSourceCookie: async () => 'expired',
      sourceFetch: async (_ws, input, init) => fetch(input, init),
    });

    const info = await coordinator.inspectSource(makeWorkspace(source.url));
    expect(info).toEqual({ loggedIn: false });
  });

  it('performs full direct migration with auto-generated ephemeral passphrase and cleans up temp zip', async () => {
    const tempDir = makeTempDir();
    const fakeZipPayload = Buffer.from('PK\x03\x04fake-bryfo-archive-bytes-1234567890');
    const sourceCalls: Array<{
      method: string;
      url: string;
      origin?: string;
      cookie?: string;
      stepUp?: string;
      bodyText: string;
    }> = [];
    let localRestoreCookie = '';
    let localRestoreOrigin = '';
    let localRestoreStepUp = '';
    let localStepUpSawEmptyBody = false;
    let localRestoreBody: Buffer<ArrayBufferLike> = Buffer.alloc(0);
    let localRestoreContentType = '';
    let sourceExportPassphrase = '';
    const expectedSummary = sampleSummary();

    const source = await startMockServer(async (req, res) => {
      const body = await readRequestBody(req);
      const bodyText = body.toString('utf-8');
      sourceCalls.push({
        method: req.method ?? '',
        url: req.url ?? '',
        origin: req.headers.origin,
        cookie: req.headers.cookie,
        stepUp: typeof req.headers['x-bryfo-step-up'] === 'string' ? req.headers['x-bryfo-step-up'] : undefined,
        bodyText,
      });

      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'step-up-token-xyz', expires_in: 600 }));
        return;
      }

      if (req.method === 'POST' && req.url === '/api/v1/account/export') {
        const parsed = JSON.parse(bodyText) as {
          scope: string;
          include_credentials: boolean;
          passphrase: string;
        };
        expect(parsed.scope).toBe('full');
        expect(parsed.include_credentials).toBe(true);
        expect(parsed.passphrase.length).toBeGreaterThanOrEqual(24);
        sourceExportPassphrase = parsed.passphrase;

        res.writeHead(200, { 'Content-Type': 'application/zip' });
        res.end(fakeZipPayload);
        return;
      }

      res.writeHead(404);
      res.end();
    });

    const local = await startMockServer(async (req, res) => {
      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        const body = await readRequestBody(req);
        localStepUpSawEmptyBody = body.toString('utf-8') === '{}';
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'local-step-up-1' }));
        return;
      }
      if (req.method === 'POST' && req.url === '/api/v1/account/restore') {
        localRestoreCookie = req.headers.cookie ?? '';
        localRestoreOrigin = req.headers.origin ?? '';
        localRestoreStepUp = String(req.headers['x-bryfo-step-up'] ?? '');
        localRestoreContentType = req.headers['content-type'] ?? '';
        localRestoreBody = await readRequestBody(req);
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ result: expectedSummary }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const localRuntime: LocalRuntimeLike = {
      start: async (port) => {
        expect(port).toBe(18470);
        return { state: 'running', port, url: local.url };
      },
      bootstrapSessionCookie: async () => ({
        url: local.url,
        sessionId: 'local-session-999',
      }),
    };

    const coordinator = new MigrationCoordinator({
      readSourceCookie: async () => 'src-session-123',
      sourceFetch: async (_ws, input, init) => fetch(input, init),
      localFetch: fetch,
    });

    const progressEvents: MigrationProgress[] = [];
    const summary = await coordinator.migrateToLocal({
      sourceWorkspace: makeWorkspace(source.url),
      req: {
        sourceWorkspaceId: 'ws-source-1',
        scope: 'full',
        includeCredentials: true,
        stepUpPassword: 'secret-password',
        stepUpTotp: '123456',
      },
      localRuntime,
      localPort: 18470,
      tempDir,
      onProgress: (p) => progressEvents.push(p),
    });

    expect(summary).toEqual(expectedSummary);

    // Verify Step-Up request
    expect(sourceCalls[0]).toMatchObject({
      method: 'POST',
      url: '/api/v1/auth/step-up',
      origin: source.url,
      cookie: 'bryfo_session=src-session-123',
    });
    expect(JSON.parse(sourceCalls[0].bodyText)).toEqual({
      password: 'secret-password',
      totp_code: '123456',
    });

    // Verify POST export received Step-Up token & Origin
    expect(sourceCalls[1]).toMatchObject({
      method: 'POST',
      url: '/api/v1/account/export',
      origin: source.url,
      cookie: 'bryfo_session=src-session-123',
      stepUp: 'step-up-token-xyz',
    });

    // Verify local step-up and restore received exact same passphrase & flags
    expect(localStepUpSawEmptyBody).toBe(true);
    expect(localRestoreCookie).toBe('bryfo_session=local-session-999');
    expect(localRestoreOrigin).toBe(local.url);
    expect(localRestoreStepUp).toBe('local-step-up-1');
    expect(localRestoreContentType).toContain('multipart/form-data');

    const restoreReq = new Request('http://local/restore', {
      method: 'POST',
      headers: { 'Content-Type': localRestoreContentType },
      body: new Uint8Array(localRestoreBody),
    });
    const parsedForm = await restoreReq.formData();
    expect(parsedForm.get('restore_config')).toBe('true');
    expect(parsedForm.get('restore_mail')).toBe('true');
    expect(parsedForm.get('skip_credentials')).toBe('false');
    expect(parsedForm.get('passphrase')).toBe(sourceExportPassphrase);
    const uploadedFile = parsedForm.get('file') as File;
    expect(uploadedFile).toBeTruthy();
    expect(Buffer.from(await uploadedFile.arrayBuffer()).equals(fakeZipPayload)).toBe(true);

    // Temp file must be deleted
    expect(fs.readdirSync(tempDir)).toEqual([]);

    // Progress phases & no leaked passphrase
    const phases = progressEvents.map((p) => p.phase);
    expect(phases).toContain('authenticating');
    expect(phases).toContain('downloading');
    expect(phases).toContain('starting_local');
    expect(phases).toContain('restoring');
    expect(phases[phases.length - 1]).toBe('done');
    expect(JSON.stringify(progressEvents)).not.toContain(sourceExportPassphrase);
  });

  it('falls back to legacy GET /account/export when source returns 405', async () => {
    const tempDir = makeTempDir();
    let sawLegacyGet = false;
    let legacyStepUp = '';
    const summaryData = sampleSummary({
      scope: 'config_only',
      has_credentials_vault: false,
      credentials_unlocked: false,
      accounts_credentials_restored: 0,
      messages_imported: 0,
    });

    const source = await startMockServer(async (req, res) => {
      await readRequestBody(req);
      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'legacy-step-up' }));
        return;
      }
      if (req.method === 'POST' && req.url === '/api/v1/account/export') {
        res.writeHead(405, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'Method Not Allowed' }));
        return;
      }
      if (req.method === 'GET' && req.url === '/api/v1/account/export?scope=config_only') {
        sawLegacyGet = true;
        legacyStepUp = String(req.headers['x-bryfo-step-up'] ?? '');
        res.writeHead(200, { 'Content-Type': 'application/zip' });
        res.end(Buffer.from('PK\x03\x04legacy-zip'));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    let capturedForm: FormData | null = null;
    const local = await startMockServer(async (req, res) => {
      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        await readRequestBody(req);
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'local-step-up-legacy' }));
        return;
      }
      if (req.method === 'POST' && req.url === '/api/v1/account/restore') {
        const body = await readRequestBody(req);
        const r = new Request('http://local/restore', {
          method: 'POST',
          headers: { 'Content-Type': req.headers['content-type'] ?? '' },
          body: new Uint8Array(body),
        });
        capturedForm = await r.formData();
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ result: summaryData }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const coordinator = new MigrationCoordinator({
      readSourceCookie: async () => 'src-cookie',
      sourceFetch: async (_ws, input, init) => fetch(input, init),
      localFetch: fetch,
    });

    const progressEvents: MigrationProgress[] = [];
    const summary = await coordinator.migrateToLocal({
      sourceWorkspace: makeWorkspace(source.url),
      req: {
        sourceWorkspaceId: 'ws-source-1',
        scope: 'config_only',
        includeCredentials: true,
        stepUpPassword: 'pw',
      },
      localRuntime: {
        start: async (port) => ({ state: 'running', port, url: local.url }),
        bootstrapSessionCookie: async () => ({ url: local.url, sessionId: 'local-sid' }),
      },
      localPort: 18471,
      tempDir,
      onProgress: (p) => progressEvents.push(p),
    });

    expect(sawLegacyGet).toBe(true);
    expect(legacyStepUp).toBe('legacy-step-up');
    expect(summary).toEqual(summaryData);
    expect(capturedForm).not.toBeNull();
    expect(capturedForm!.get('restore_config')).toBe('true');
    expect(capturedForm!.get('restore_mail')).toBe('false');
    expect(capturedForm!.get('skip_credentials')).toBe('true');
    expect(capturedForm!.get('passphrase')).toBeNull();
    expect(progressEvents.some((p) => p.fallbackLegacyExport === true)).toBe(true);
    expect(progressEvents[progressEvents.length - 1].phase).toBe('done');
    expect(fs.readdirSync(tempDir)).toEqual([]);
  });

  it('cleans up temporary zip file when local restore fails', async () => {
    const tempDir = makeTempDir();
    const source = await startMockServer(async (req, res) => {
      await readRequestBody(req);
      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'step-up-ok' }));
        return;
      }
      if (req.method === 'POST' && req.url === '/api/v1/account/export') {
        res.writeHead(200, { 'Content-Type': 'application/zip' });
        res.end(Buffer.from('PK\x03\x04zip-will-fail-restore'));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const local = await startMockServer(async (req, res) => {
      await readRequestBody(req);
      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'local-step-up-fail' }));
        return;
      }
      if (req.method === 'POST' && req.url === '/api/v1/account/restore') {
        res.writeHead(500, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ code: 'RESTORE_FAILED', error: 'corrupt archive' }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const coordinator = new MigrationCoordinator({
      readSourceCookie: async () => 'src-cookie',
      sourceFetch: async (_ws, input, init) => fetch(input, init),
      localFetch: fetch,
    });

    const progressEvents: MigrationProgress[] = [];
    await expect(
      coordinator.migrateToLocal({
        sourceWorkspace: makeWorkspace(source.url),
        req: {
          sourceWorkspaceId: 'ws-source-1',
          scope: 'full',
          includeCredentials: true,
          stepUpPassword: 'pw',
        },
        localRuntime: {
          start: async (port) => ({ state: 'running', port, url: local.url }),
          bootstrapSessionCookie: async () => ({ url: local.url, sessionId: 'local-sid' }),
        },
        localPort: 18472,
        tempDir,
        onProgress: (p) => progressEvents.push(p),
      }),
    ).rejects.toThrow(/corrupt archive \(RESTORE_FAILED\)/);

    expect(fs.readdirSync(tempDir)).toEqual([]);
    expect(progressEvents[progressEvents.length - 1]).toMatchObject({
      phase: 'error',
      error: 'corrupt archive (RESTORE_FAILED)',
    });
  });

  it('streams multipart upload over real loopback node:http without injected localFetch and propagates omitted attachments header', async () => {
    const tempDir = makeTempDir();
    // Create a multi-chunk payload (~600 KB) to exercise real streaming & backpressure.
    const zipPayload = Buffer.alloc(600 * 1024);
    zipPayload.write('PK\x03\x04', 0, 'binary');
    for (let i = 4; i < zipPayload.length; i++) {
      zipPayload[i] = i % 251;
    }

    let sourcePassphrase = '';
    const source = await startMockServer(async (req, res) => {
      const body = await readRequestBody(req);
      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'src-step-up-stream' }));
        return;
      }
      if (req.method === 'POST' && req.url === '/api/v1/account/export') {
        const parsed = JSON.parse(body.toString('utf-8')) as { passphrase: string };
        sourcePassphrase = parsed.passphrase;
        res.writeHead(200, {
          'Content-Type': 'application/zip',
          'X-Bryfo-Export-Omitted-Attachments': '3',
        });
        res.write(zipPayload.subarray(0, 200 * 1024));
        res.write(zipPayload.subarray(200 * 1024, 400 * 1024));
        res.end(zipPayload.subarray(400 * 1024));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    let seenStepUp = '';
    let seenCookie = '';
    let seenContentType = '';
    let seenContentLength = 0;
    let rawRestoreBody: Buffer<ArrayBufferLike> = Buffer.alloc(0);
    const local = await startMockServer(async (req, res) => {
      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        await readRequestBody(req);
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'loopback-step-up-token' }));
        return;
      }
      if (req.method === 'POST' && req.url === '/api/v1/account/restore') {
        seenStepUp = String(req.headers['x-bryfo-step-up'] ?? '');
        seenCookie = String(req.headers.cookie ?? '');
        seenContentType = String(req.headers['content-type'] ?? '');
        seenContentLength = Number(req.headers['content-length'] ?? 0);
        rawRestoreBody = await readRequestBody(req);
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ result: sampleSummary() }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    // No localFetch injected -> exercises real node:http streaming uploader.
    const coordinator = new MigrationCoordinator({
      readSourceCookie: async () => 'src-session-stream',
      sourceFetch: async (_ws, input, init) => fetch(input, init),
      tempDir,
    });

    const summary = await coordinator.migrateToLocal({
      sourceWorkspace: makeWorkspace(source.url),
      req: {
        sourceWorkspaceId: 'ws-source-1',
        scope: 'full',
        includeCredentials: true,
        stepUpPassword: 'pw',
      },
      localRuntime: {
        start: async (port) => ({ state: 'running', port, url: local.url }),
        bootstrapSessionCookie: async () => ({ url: local.url, sessionId: 'local-stream-sid' }),
      },
      localPort: 18473,
    });

    expect(seenStepUp).toBe('loopback-step-up-token');
    expect(seenCookie).toBe('bryfo_session=local-stream-sid');
    expect(seenContentType).toMatch(/^multipart\/form-data; boundary=/);
    expect(seenContentLength).toBe(rawRestoreBody.length);

    const parsedForm = await new Request('http://local/restore', {
      method: 'POST',
      headers: { 'Content-Type': seenContentType },
      body: new Uint8Array(rawRestoreBody),
    }).formData();
    expect(parsedForm.get('restore_config')).toBe('true');
    expect(parsedForm.get('restore_mail')).toBe('true');
    expect(parsedForm.get('skip_credentials')).toBe('false');
    expect(parsedForm.get('passphrase')).toBe(sourcePassphrase);
    const uploadedFile = parsedForm.get('file') as File;
    expect(uploadedFile).toBeTruthy();
    const uploadedBytes = Buffer.from(await uploadedFile.arrayBuffer());
    expect(uploadedBytes.length).toBe(zipPayload.length);
    expect(uploadedBytes.equals(zipPayload)).toBe(true);

    expect(summary.omitted_remote_attachments).toBe(3);
    expect(fs.readdirSync(tempDir)).toEqual([]);
    expect(coordinator.isRunning()).toBe(false);
  });

  it('enforces single-flight lock and supports cancel() aborting mid-transfer', async () => {
    const tempDir = makeTempDir();
    let resolveStarted!: () => void;
    const downloadStarted = new Promise<void>((resolve) => {
      resolveStarted = resolve;
    });

    const source = await startMockServer(async (req, res) => {
      await readRequestBody(req);
      if (req.method === 'POST' && req.url === '/api/v1/auth/step-up') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ token: 'src-step-up-cancel' }));
        return;
      }
      if (req.method === 'POST' && req.url === '/api/v1/account/export') {
        res.writeHead(200, { 'Content-Type': 'application/zip' });
        res.write(Buffer.from('PK\x03\x04partial-chunk-'));
        res.flushHeaders?.();
        resolveStarted();
        // Hold response open until client cancels.
        req.on('close', () => {
          if (!res.writableEnded) res.end();
        });
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const coordinator = new MigrationCoordinator({
      readSourceCookie: async () => 'src-cookie',
      sourceFetch: async (_ws, input, init) => fetch(input, init),
      tempDir,
    });

    expect(coordinator.isRunning()).toBe(false);
    expect(coordinator.cancel()).toBe(false);

    const runPromise = coordinator.migrateToLocal({
      sourceWorkspace: makeWorkspace(source.url),
      req: {
        sourceWorkspaceId: 'ws-source-1',
        scope: 'full',
        includeCredentials: false,
        stepUpPassword: 'pw',
      },
      localRuntime: {
        start: async (port) => ({ state: 'running', port, url: 'http://127.0.0.1:18474' }),
        bootstrapSessionCookie: async () => ({ url: 'http://127.0.0.1:18474', sessionId: 'unused' }),
      },
      localPort: 18474,
    });

    await downloadStarted;
    expect(coordinator.isRunning()).toBe(true);

    // Concurrent migration call must be rejected while active.
    await expect(
      coordinator.migrateToLocal({
        sourceWorkspace: makeWorkspace(source.url),
        req: {
          sourceWorkspaceId: 'ws-source-1',
          scope: 'config_only',
          includeCredentials: false,
          stepUpPassword: 'pw',
        },
        localRuntime: {
          start: async (port) => ({ state: 'running', port, url: 'http://127.0.0.1:18474' }),
          bootstrapSessionCookie: async () => ({ url: 'http://127.0.0.1:18474', sessionId: 'unused' }),
        },
        localPort: 18474,
      }),
    ).rejects.toThrow(/already in progress/i);

    expect(coordinator.cancel()).toBe(true);
    await expect(runPromise).rejects.toThrow(/cancel/i);
    expect(coordinator.isRunning()).toBe(false);
    expect(fs.readdirSync(tempDir)).toEqual([]);
  });

  it('cleanupOrphanTempFiles deletes leftover bryfo-migrate-*.zip files and preserves other files', () => {
    const tempDir = makeTempDir();
    fs.writeFileSync(path.join(tempDir, 'bryfo-migrate-aaa111.zip'), 'stale1');
    fs.writeFileSync(path.join(tempDir, 'bryfo-migrate-bbb222.zip'), 'stale2');
    fs.writeFileSync(path.join(tempDir, 'keep-me.txt'), 'safe');

    const coordinator = new MigrationCoordinator({ tempDir });
    const removed = coordinator.cleanupOrphanTempFiles();

    expect(removed).toBe(2);
    expect(fs.readdirSync(tempDir)).toEqual(['keep-me.txt']);
  });
});
