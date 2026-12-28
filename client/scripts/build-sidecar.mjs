#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const clientDir = path.resolve(__dirname, '..');
const repoRoot = path.resolve(clientDir, '..');
const backendDir = path.join(repoRoot, 'backend');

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

function parseOutArg(argv) {
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--out' && i + 1 < argv.length) {
      return path.resolve(process.cwd(), argv[i + 1]);
    }
    if (arg.startsWith('--out=')) {
      return path.resolve(process.cwd(), arg.slice('--out='.length));
    }
  }
  return null;
}

const targetGoos = (process.env.TARGET_GOOS || defaultGoos()).trim();
const targetGoarch = (process.env.TARGET_GOARCH || defaultGoarch()).trim();
const goTags =
  process.env.BRYFO_GO_TAGS !== undefined
    ? process.env.BRYFO_GO_TAGS.trim()
    : 'local_lite';
const appVersion = (process.env.BRYFO_VERSION || '').trim();

const binName = targetGoos === 'windows' ? 'bryfo.exe' : 'bryfo';
const defaultOutPath = path.join(clientDir, 'build', 'sidecar', binName);
const outBinPath = parseOutArg(process.argv.slice(2)) || defaultOutPath;

fs.mkdirSync(path.dirname(outBinPath), { recursive: true });

const ldflagsParts = ['-s', '-w'];
if (appVersion) {
  ldflagsParts.push(`-X bryfo/internal/api.ServerVersion=${appVersion}`);
}

const buildArgs = ['build', '-trimpath'];
if (goTags) {
  buildArgs.push('-tags', goTags);
}
buildArgs.push(
  `-ldflags=${ldflagsParts.join(' ')}`,
  '-o',
  outBinPath,
  './cmd/bryfo',
);

console.log(
  `[build-sidecar] Building pure-Go Bryfo sidecar (${targetGoos}/${targetGoarch}, CGO_ENABLED=0${goTags ? `, tags=${goTags}` : ''}) -> ${outBinPath}`,
);

execFileSync('go', buildArgs, {
  cwd: backendDir,
  stdio: 'inherit',
  env: {
    ...process.env,
    CGO_ENABLED: '0',
    GOOS: targetGoos,
    GOARCH: targetGoarch,
  },
});

const stat = fs.statSync(outBinPath);
const sizeMb = (stat.size / (1024 * 1024)).toFixed(2);
console.log(`[build-sidecar] Done (${sizeMb} MiB): ${outBinPath}`);
