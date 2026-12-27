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

function defaultGoos(nodePlatform = process.platform) {
  if (nodePlatform === 'win32') return 'windows';
  if (nodePlatform === 'darwin') return 'darwin';
  return 'linux';
}

function defaultGoarch(nodeArch = process.arch) {
  if (nodeArch === 'arm64') return 'arm64';
  if (nodeArch === 'ia32') return '386';
  return 'amd64';
}

const targetGoos = (process.env.TARGET_GOOS || defaultGoos()).trim();
const targetGoarch = (process.env.TARGET_GOARCH || defaultGoarch()).trim();
const appVersion = (process.env.BRYFO_VERSION || '').trim();
const skipWebCopy = process.argv.includes('--skip-web');

const binName = targetGoos === 'windows' ? 'bryfo.exe' : 'bryfo';
const outBinDir = path.join(desktopDir, 'resources', 'bin');
const outWebDir = path.join(desktopDir, 'resources', 'web-dist');

// Clean previous platform binaries so extraResources only ships the target binary.
fs.rmSync(outBinDir, { recursive: true, force: true });
fs.mkdirSync(outBinDir, { recursive: true });
const outBinPath = path.join(outBinDir, binName);

const ldflagsParts = ['-s', '-w'];
if (appVersion) {
  ldflagsParts.push(`-X bryfo/internal/api.ServerVersion=${appVersion}`);
}

console.log(
  `[prepare-sidecar] Building pure-Go Bryfo sidecar (${targetGoos}/${targetGoarch}, CGO_ENABLED=0) -> ${outBinPath}`,
);
execFileSync(
  'go',
  ['build', '-trimpath', `-ldflags=${ldflagsParts.join(' ')}`, '-o', outBinPath, './cmd/bryfo'],
  {
    cwd: backendDir,
    stdio: 'inherit',
    env: {
      ...process.env,
      CGO_ENABLED: '0',
      GOOS: targetGoos,
      GOARCH: targetGoarch,
    },
  },
);

if (!skipWebCopy) {
  if (fs.existsSync(path.join(webDistSrc, 'index.html'))) {
    console.log(`[prepare-sidecar] Copying web/dist -> ${outWebDir}`);
    fs.rmSync(outWebDir, { recursive: true, force: true });
    fs.cpSync(webDistSrc, outWebDir, { recursive: true });
  } else {
    console.error('[prepare-sidecar] ERROR: web/dist/index.html not found; run `cd web && pnpm build` before packaging desktop (or pass --skip-web).');
    process.exit(1);
  }
}
console.log('[prepare-sidecar] Done.');
