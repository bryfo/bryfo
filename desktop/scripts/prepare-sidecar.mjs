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
const webPruneScript = path.join(repoRoot, 'web', 'scripts', 'prune-local-webdist.mjs');

const SERVER_ONLY_CHUNK_PREFIXES = [
  'Admin',
  'admin-',
  'charts-',
  'TurnstileSettingsCard',
  'ObjectStorageCard',
  'OidcSettingsCard',
  'MailOAuthSettingsCard',
  'ObservabilityTuningCard',
  'SystemHealthPanel',
  'UsersAuditPanel',
  'mailserver-',
];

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

function removePrecompressedSidecars(dir) {
  let removedFiles = 0;
  let removedBytes = 0;
  if (!fs.existsSync(dir)) return { removedFiles, removedBytes };

  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const fullPath = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      const sub = removePrecompressedSidecars(fullPath);
      removedFiles += sub.removedFiles;
      removedBytes += sub.removedBytes;
      continue;
    }
    if (entry.isFile() && (entry.name.endsWith('.br') || entry.name.endsWith('.gz'))) {
      removedBytes += fs.statSync(fullPath).size;
      fs.rmSync(fullPath, { force: true });
      removedFiles += 1;
    }
  }
  return { removedFiles, removedBytes };
}

function pruneLocalWebDistFallback(outWebDir) {
  let removedFiles = 0;
  let removedBytes = 0;

  const sidecars = removePrecompressedSidecars(outWebDir);
  removedFiles += sidecars.removedFiles;
  removedBytes += sidecars.removedBytes;

  const assetsDir = path.join(outWebDir, 'assets');
  if (!fs.existsSync(assetsDir)) {
    return { removedFiles, removedBytes, keptReferenced: [] };
  }

  const assetEntries = fs.readdirSync(assetsDir);
  const candidates = new Set(
    assetEntries.filter((name) =>
      SERVER_ONLY_CHUNK_PREFIXES.some((prefix) => name.startsWith(prefix)),
    ),
  );

  // Safety guard: keep any candidate chunk that is statically imported by a retained JS bundle
  // (e.g. if a shared helper chunk temporarily shares a prefix with server-only views).
  const staticallyReferenced = new Set();
  const staticImportRe = /(?:from|import)\s*["']\.\/([^"']+)["']/g;
  for (const name of assetEntries) {
    if (!name.endsWith('.js') || candidates.has(name)) continue;
    const content = fs.readFileSync(path.join(assetsDir, name), 'utf-8');
    let match;
    while ((match = staticImportRe.exec(content)) !== null) {
      const target = match[1];
      if (candidates.has(target)) {
        staticallyReferenced.add(target);
      }
    }
  }

  const keptReferenced = [];
  for (const name of candidates) {
    if (staticallyReferenced.has(name)) {
      keptReferenced.push(name);
      continue;
    }
    const fullPath = path.join(assetsDir, name);
    if (!fs.existsSync(fullPath)) continue;
    removedBytes += fs.statSync(fullPath).size;
    fs.rmSync(fullPath, { force: true });
    removedFiles += 1;
  }

  return { removedFiles, removedBytes, keptReferenced };
}

const targetGoos = (process.env.TARGET_GOOS || defaultGoos()).trim();
const targetGoarch = (process.env.TARGET_GOARCH || defaultGoarch()).trim();
const goTags = process.env.BRYFO_GO_TAGS !== undefined ? process.env.BRYFO_GO_TAGS.trim() : 'local_lite';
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

const buildArgs = ['build', '-trimpath'];
if (goTags) {
  buildArgs.push('-tags', goTags);
}
buildArgs.push(`-ldflags=${ldflagsParts.join(' ')}`, '-o', outBinPath, './cmd/bryfo');

console.log(
  `[prepare-sidecar] Building pure-Go Bryfo sidecar (${targetGoos}/${targetGoarch}, CGO_ENABLED=0${goTags ? `, tags=${goTags}` : ''}) -> ${outBinPath}`,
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

if (!skipWebCopy) {
  if (fs.existsSync(path.join(webDistSrc, 'index.html'))) {
    let usedExternalPruner = false;
    if (fs.existsSync(webPruneScript)) {
      console.log(`[prepare-sidecar] Syncing pruned web/dist -> ${outWebDir} via ${webPruneScript}`);
      try {
        execFileSync(process.execPath, [webPruneScript, '--src', webDistSrc, '--dest', outWebDir], {
          cwd: repoRoot,
          stdio: 'inherit',
        });
        usedExternalPruner = true;
      } catch (err) {
        console.warn(
          `[prepare-sidecar] External prune script failed (${err instanceof Error ? err.message : String(err)}); falling back to built-in pruner.`,
        );
      }
    }

    if (!usedExternalPruner) {
      console.log(`[prepare-sidecar] Copying web/dist -> ${outWebDir}`);
      fs.rmSync(outWebDir, { recursive: true, force: true });
      fs.cpSync(webDistSrc, outWebDir, { recursive: true });
      const stats = pruneLocalWebDistFallback(outWebDir);
      const savedKb = (stats.removedBytes / 1024).toFixed(1);
      console.log(
        `[prepare-sidecar] Pruned ${stats.removedFiles} server-only/sidecar file(s) (${savedKb} KiB saved) from web-dist.`,
      );
      if (stats.keptReferenced.length > 0) {
        console.log(
          `[prepare-sidecar] Kept statically referenced chunk(s): ${stats.keptReferenced.join(', ')}`,
        );
      }
    }
  } else {
    console.error('[prepare-sidecar] ERROR: web/dist/index.html not found; run `cd web && pnpm build` before packaging desktop (or pass --skip-web).');
    process.exit(1);
  }
}
console.log('[prepare-sidecar] Done.');
