import { spawn } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import {
  ensureMasterEncryptionKey,
  extractSessionCookieFromHeaders,
  findAvailableLoopbackPort,
  LocalRuntimeManager,
  type SecretCipher,
} from '../main/localRuntime';

const tempDirs: string[] = [];

function makeTempDir(): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bryfo-local-rt-'));
  tempDirs.push(dir);
  return dir;
}

afterEach(() => {
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop()!;
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

describe('localRuntime helpers', () => {
  it('increments preferred loopback port when already occupied', async () => {
    const blocker = net.createServer();
    await new Promise<void>((resolve) => blocker.listen(0, '127.0.0.1', () => resolve()));
    const addr = blocker.address() as net.AddressInfo;
    try {
      const picked = await findAvailableLoopbackPort(addr.port, 10);
      expect(picked).toBeGreaterThan(addr.port);
      expect(picked).toBeLessThanOrEqual(addr.port + 10);
    } finally {
      await new Promise<void>((resolve) => blocker.close(() => resolve()));
    }
  });

  it('persists master key via SecretCipher when available and reloads identically', () => {
    const dir = makeTempDir();
    const fakeCipher: SecretCipher = {
      isEncryptionAvailable: () => true,
      encryptString: (plain) => Buffer.from(`ENC::${plain}`, 'utf-8'),
      decryptString: (buf) => buf.toString('utf-8').replace(/^ENC::/, ''),
    };

    const k1 = ensureMasterEncryptionKey(dir, fakeCipher);
    expect(k1.startsWith('v1:')).toBe(true);
    expect(fs.existsSync(path.join(dir, 'master.key.enc'))).toBe(true);
    expect(fs.existsSync(path.join(dir, 'master.key'))).toBe(false);

    const k2 = ensureMasterEncryptionKey(dir, fakeCipher);
    expect(k2).toBe(k1);
  });

  it('falls back to 0600 file when OS encryption is unavailable and upgrades once available', () => {
    const dir = makeTempDir();
    const noCipher: SecretCipher = {
      isEncryptionAvailable: () => false,
      encryptString: () => Buffer.alloc(0),
      decryptString: () => '',
    };
    const k1 = ensureMasterEncryptionKey(dir, noCipher);
    expect(fs.existsSync(path.join(dir, 'master.key'))).toBe(true);

    const workingCipher: SecretCipher = {
      isEncryptionAvailable: () => true,
      encryptString: (plain) => Buffer.from(`ENC::${plain}`, 'utf-8'),
      decryptString: (buf) => buf.toString('utf-8').replace(/^ENC::/, ''),
    };
    const k2 = ensureMasterEncryptionKey(dir, workingCipher);
    expect(k2).toBe(k1);
    expect(fs.existsSync(path.join(dir, 'master.key.enc'))).toBe(true);
    expect(fs.existsSync(path.join(dir, 'master.key'))).toBe(false);
  });

  it('extracts bryfo_session cookie value from Set-Cookie headers', () => {
    expect(
      extractSessionCookieFromHeaders([
        'other=123; Path=/',
        'bryfo_session=abcDEF012345; Path=/; HttpOnly; SameSite=Lax',
      ]),
    ).toBe('abcDEF012345');
    expect(extractSessionCookieFromHeaders(['other=123; Path=/'])).toBeNull();
  });
});

describe('LocalRuntimeManager sidecar lifecycle', () => {
  it('spawns sidecar, waits for /readyz, exchanges boot token for cookie, and stops cleanly on SIGTERM', async () => {
    const dir = makeTempDir();
    // Create a minimal executable node shim that mimics bryfo DEPLOYMENT_MODE=local
    const stubPath = path.join(dir, 'fake-bryfo.mjs');
    fs.writeFileSync(
      stubPath,
      `#!${process.execPath}
import http from 'node:http';
const [host, portStr] = (process.env.LISTEN_ADDR || '127.0.0.1:0').split(':');
const expectedToken = process.env.BRYFO_LOCAL_BOOT_TOKEN || '';
const srv = http.createServer((req, res) => {
  if (req.url === '/readyz') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ ready: true, db: 'sqlite' }));
    return;
  }
  if (req.method === 'POST' && req.url === '/api/v1/auth/local/bootstrap') {
    if (req.headers['x-bryfo-local-boot'] !== expectedToken || !expectedToken) {
      res.writeHead(401);
      res.end('unauthorized');
      return;
    }
    res.writeHead(200, {
      'Content-Type': 'application/json',
      'Set-Cookie': 'bryfo_session=stub-sid-98765; Path=/; HttpOnly; SameSite=Lax',
    });
    res.end(JSON.stringify({ ok: true }));
    return;
  }
  res.writeHead(404);
  res.end();
});
srv.listen(Number(portStr), host);
process.on('SIGTERM', () => {
  srv.close(() => process.exit(0));
});
`,
      { mode: 0o755 },
    );

    const mgr = new LocalRuntimeManager({
      dataDir: path.join(dir, 'data'),
      binaryPathOverride: stubPath,
      readyTimeoutMs: 5000,
      spawnProcess: ((cmd, args, opts) =>
        spawn(process.execPath, [cmd, ...(args ?? [])], opts as Parameters<typeof spawn>[2])) as typeof spawn,
    });

    const status = await mgr.start(19470);
    expect(status.state).toBe('running');
    expect(status.port).toBeGreaterThanOrEqual(19470);
    expect(status.mcpUrl).toBe(`http://127.0.0.1:${status.port}/mcp`);

    const boot = await mgr.bootstrapSessionCookie();
    expect(boot.sessionId).toBe('stub-sid-98765');
    expect(boot.url).toBe(status.url);

    const stopped = await mgr.stop(3000);
    expect(stopped.state).toBe('stopped');
    expect(mgr.isRunning()).toBe(false);
  });
});
