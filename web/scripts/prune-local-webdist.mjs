#!/usr/bin/env node
/**
 * Prunes a built `web/dist` directory for offline Local-Mode shells
 * (Electron desktop sidecar and Android `assets/web-dist`).
 *
 * Skips:
 * - Precompressed sidecars (`*.br`, `*.gz`) since loopback serves raw assets
 *   directly and APK packaging already zip-compresses embedded assets.
 * - Admin/Cloud-only lazy chunks that are unreachable in `DEPLOYMENT_MODE=local`.
 *
 * Usage:
 *   node web/scripts/prune-local-webdist.mjs --src web/dist --dest /path/to/target
 */
import fs from 'node:fs';
import path from 'node:path';

function parseArgs(argv) {
  let src = '';
  let dest = '';
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--src' && argv[i + 1]) {
      src = argv[i + 1];
      i += 1;
    } else if (arg === '--dest' && argv[i + 1]) {
      dest = argv[i + 1];
      i += 1;
    } else if (arg.startsWith('--src=')) {
      src = arg.slice('--src='.length);
    } else if (arg.startsWith('--dest=')) {
      dest = arg.slice('--dest='.length);
    } else if (arg === '--help' || arg === '-h') {
      console.log('Usage: node prune-local-webdist.mjs --src <web/dist> --dest <targetDir>');
      process.exit(0);
    }
  }
  if (!src || !dest) {
    console.error('Error: both --src and --dest are required.');
    process.exit(1);
  }
  return { src: path.resolve(src), dest: path.resolve(dest) };
}

const SKIP_CHUNK_PATTERNS = [
  /^Admin.*\.js$/,
  /^admin-.*\.js$/,
  /^charts-.*\.js$/,
  /^TurnstileSettingsCard.*\.js$/,
  /^ObjectStorageCard.*\.js$/,
  /^OidcSettingsCard.*\.js$/,
  /^MailOAuthSettingsCard.*\.js$/,
  /^ObservabilityTuningCard.*\.js$/,
  /^SystemHealthPanel.*\.js$/,
  /^UsersAuditPanel.*\.js$/,
];

function findStaticallyImportedCandidates(assetsDir) {
  const protectedNames = new Set();
  if (!fs.existsSync(assetsDir)) return protectedNames;
  const entries = fs.readdirSync(assetsDir).filter((f) => f.endsWith('.js'));
  const candidates = entries.filter((f) => SKIP_CHUNK_PATTERNS.some((re) => re.test(f)));
  const retained = entries.filter((f) => !candidates.includes(f));
  if (candidates.length === 0 || retained.length === 0) return protectedNames;

  // Match static ES imports (e.g. `from"./foo.js"` or `import"./foo.js"`), NOT dynamic `import("./foo.js")`.
  const staticImportRe = /(?:^|[;,\s}])(?:import\s*["']|from\s*["'])\.\/([^"']+\.js)["']/g;
  for (const file of retained) {
    const src = fs.readFileSync(path.join(assetsDir, file), 'utf8');
    staticImportRe.lastIndex = 0;
    let m;
    while ((m = staticImportRe.exec(src)) !== null) {
      if (candidates.includes(m[1])) {
        protectedNames.add(m[1]);
      }
    }
  }
  return protectedNames;
}

function shouldSkipFile(fileName, protectedNames) {
  if (fileName.endsWith('.br') || fileName.endsWith('.gz')) {
    return true;
  }
  if (protectedNames.has(fileName)) {
    return false;
  }
  return SKIP_CHUNK_PATTERNS.some((re) => re.test(fileName));
}

function measureDir(dir) {
  let files = 0;
  let bytes = 0;
  if (!fs.existsSync(dir)) return { files, bytes };
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      const sub = measureDir(full);
      files += sub.files;
      bytes += sub.bytes;
    } else if (entry.isFile()) {
      files += 1;
      bytes += fs.statSync(full).size;
    }
  }
  return { files, bytes };
}

function copyPruned(srcDir, destDir, stats, protectedNames) {
  fs.mkdirSync(destDir, { recursive: true });
  for (const entry of fs.readdirSync(srcDir, { withFileTypes: true })) {
    const srcPath = path.join(srcDir, entry.name);
    const destPath = path.join(destDir, entry.name);
    if (entry.isDirectory()) {
      copyPruned(srcPath, destPath, stats, protectedNames);
    } else if (entry.isFile()) {
      if (shouldSkipFile(entry.name, protectedNames)) {
        stats.skippedFiles += 1;
        stats.skippedBytes += fs.statSync(srcPath).size;
        continue;
      }
      fs.copyFileSync(srcPath, destPath);
      stats.copiedFiles += 1;
      stats.copiedBytes += fs.statSync(destPath).size;
    }
  }
}

function formatMiB(bytes) {
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}

const { src, dest } = parseArgs(process.argv.slice(2));
if (!fs.existsSync(src)) {
  console.error(`Error: source directory does not exist: ${src}`);
  process.exit(1);
}

const resolvedSrc = fs.realpathSync(src);
const parentDest = path.dirname(dest);
if (resolvedSrc === dest || (fs.existsSync(dest) && fs.realpathSync(dest) === resolvedSrc)) {
  console.error('Error: --dest must be a separate directory from --src.');
  process.exit(1);
}

const before = measureDir(resolvedSrc);
fs.rmSync(dest, { recursive: true, force: true });
fs.mkdirSync(parentDest, { recursive: true });

const protectedNames = findStaticallyImportedCandidates(path.join(resolvedSrc, 'assets'));
const stats = {
  copiedFiles: 0,
  copiedBytes: 0,
  skippedFiles: 0,
  skippedBytes: 0,
};
copyPruned(resolvedSrc, dest, stats, protectedNames);

console.log(
  `prune-local-webdist: ${before.files} files (${formatMiB(before.bytes)}) -> ` +
    `${stats.copiedFiles} files (${formatMiB(stats.copiedBytes)}) ` +
    `[skipped ${stats.skippedFiles} files / ${formatMiB(stats.skippedBytes)}]`,
);
