#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const desktopDir = path.resolve(__dirname, '..');
const repoRoot = path.resolve(desktopDir, '..');
const backendDir = path.join(repoRoot, 'backend');
const webDistSrc = path.join(repoRoot, 'web', 'dist');

const binName = process.platform === 'win32' ? 'bryfo.exe' : 'bryfo';
const outBinDir = path.join(desktopDir, 'resources', 'bin');
const outWebDir = path.join(desktopDir, 'resources', 'web-dist');

fs.mkdirSync(outBinDir, { recursive: true });
const outBinPath = path.join(outBinDir, binName);

console.log(`[prepare-sidecar] Building pure-Go Bryfo sidecar (CGO_ENABLED=0) -> ${outBinPath}`);
execFileSync('go', ['build', '-trimpath', '-ldflags=-s -w', '-o', outBinPath, './cmd/bryfo'], {
  cwd: backendDir,
  stdio: 'inherit',
  env: {
    ...process.env,
    CGO_ENABLED: '0',
  },
});

if (fs.existsSync(path.join(webDistSrc, 'index.html'))) {
  console.log(`[prepare-sidecar] Copying web/dist -> ${outWebDir}`);
  fs.rmSync(outWebDir, { recursive: true, force: true });
  fs.cpSync(webDistSrc, outWebDir, { recursive: true });
} else {
  console.warn('[prepare-sidecar] web/dist not found; run `cd web && pnpm build` before packaging desktop.');
}
console.log('[prepare-sidecar] Done.');
