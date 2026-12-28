#!/usr/bin/env node
/**
 * CI performance, dependency-isolation, and binary size budget checker for Bryfo.
 *
 * Modes:
 *   node scripts/check-size-budgets.mjs --web [web/dist]
 *   node scripts/check-size-budgets.mjs --desktop-sidecar [client/build/sidecar/bryfo]
 *   node scripts/check-size-budgets.mjs --android-aar [client/android/app/libs/mobilecore.aar]
 *
 * Exits non-zero if any artifact exceeds its configured regression ceiling or
 * pulls forbidden server-only dependencies into local_lite targets.
 */
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');
const backendDir = path.join(repoRoot, 'backend');

const KIB = 1024;
const MIB = 1024 * 1024;

// Generous headroom (~15-20% above measured optimized baselines) to prevent
// false flakes while immediately catching accidental bloat (e.g., re-importing
// aws-sdk-go-v2, stripe-go, gopay, prometheus, asynq, or full HeroUI CSS).
const BUDGETS = {
  webIndexJsGzipBytes: 135 * KIB, // measured: ~101.7 KiB
  webIndexCssRawBytes: 420 * KIB, // measured: ~349.3 KiB
  webFontsTotalBytes: 105 * KIB, // measured: ~81.8 KiB
  desktopSidecarBytes: 52 * MIB, // measured: ~45.1 MiB (pure-Go local_lite)
  androidAarDualAbiBytes: 32 * MIB, // measured: ~27.1 MiB compressed (arm64 + amd64, no web-dist)
  androidAarSingleAbiBytes: 22 * MIB, // single-ABI arm64 compressed (no web-dist)
  androidArm64SoBytes: 50 * MIB, // measured: ~45.2 MiB raw libgojni.so
};

const FORBIDDEN_LOCAL_LITE_DEPS =
  /aws-sdk-go-v2|stripe-go|gopay|prometheus|asynq|sentry-go|go-oidc|webauthn|bryfo\/internal\/mailserver/;

function fail(msg) {
  console.error(`BUDGET FAILED: ${msg}`);
  process.exit(1);
}

function fmtKiB(b) {
  return `${(b / KIB).toFixed(1)} KiB`;
}

function fmtMiB(b) {
  return `${(b / MIB).toFixed(2)} MiB`;
}

function checkLocalLiteDeps(label, tags, pkg) {
  if (!fs.existsSync(path.join(backendDir, 'go.mod'))) {
    console.log(`[deps:${label}] backend/go.mod not present; skipping go list check.`);
    return;
  }
  const out = execFileSync('go', ['list', '-tags', tags, '-deps', pkg], {
    cwd: backendDir,
    encoding: 'utf8',
    maxBuffer: 16 * 1024 * 1024,
  });
  const leaked = out
    .split(/\r?\n/)
    .filter((line) => FORBIDDEN_LOCAL_LITE_DEPS.test(line));
  if (leaked.length > 0) {
    fail(
      `Forbidden server-only dependencies leaked into ${label} (${tags}):\n${leaked.join('\n')}`,
    );
  }
  console.log(`[deps:${label}] local_lite isolation clean (${tags} -> ${pkg})`);
}

function checkWeb(distDir) {
  const assetsDir = path.join(distDir, 'assets');
  if (!fs.existsSync(assetsDir)) {
    fail(`Missing web assets directory: ${assetsDir}`);
  }
  const files = fs.readdirSync(assetsDir);

  const indexJs = files.find((f) => /^index-[^.]+\.js$/.test(f));
  if (!indexJs) fail('Could not locate entry chunk index-*.js in web/dist/assets');
  const indexJsBuf = fs.readFileSync(path.join(assetsDir, indexJs));
  const indexJsGz = zlib.gzipSync(indexJsBuf, { level: 6 }).length;

  const indexCss = files.find((f) => /^index-[^.]+\.css$/.test(f));
  if (!indexCss) fail('Could not locate entry stylesheet index-*.css in web/dist/assets');
  const indexCssRaw = fs.statSync(path.join(assetsDir, indexCss)).size;

  const fontFiles = files.filter((f) => f.endsWith('.woff2'));
  const fontsBytes = fontFiles.reduce((acc, f) => acc + fs.statSync(path.join(assetsDir, f)).size, 0);

  const brFiles = files.filter((f) => f.endsWith('.br'));
  if (brFiles.length === 0) {
    fail('Expected build-time Brotli (.br) precompressed assets in web/dist/assets');
  }

  console.log(
    `[budget:web] ${indexJs}: ${fmtKiB(indexJsBuf.length)} raw / ${fmtKiB(indexJsGz)} gz (limit ${fmtKiB(BUDGETS.webIndexJsGzipBytes)})`,
  );
  console.log(
    `[budget:web] ${indexCss}: ${fmtKiB(indexCssRaw)} raw (limit ${fmtKiB(BUDGETS.webIndexCssRawBytes)})`,
  );
  console.log(
    `[budget:web] fonts: ${fontFiles.length} woff2 files, ${fmtKiB(fontsBytes)} total (limit ${fmtKiB(BUDGETS.webFontsTotalBytes)})`,
  );
  console.log(`[budget:web] precompressed .br assets: ${brFiles.length}`);

  if (indexJsGz > BUDGETS.webIndexJsGzipBytes) {
    fail(`${indexJs} gzip size ${fmtKiB(indexJsGz)} exceeds limit ${fmtKiB(BUDGETS.webIndexJsGzipBytes)}`);
  }
  if (indexCssRaw > BUDGETS.webIndexCssRawBytes) {
    fail(`${indexCss} raw size ${fmtKiB(indexCssRaw)} exceeds limit ${fmtKiB(BUDGETS.webIndexCssRawBytes)}`);
  }
  if (fontsBytes > BUDGETS.webFontsTotalBytes) {
    fail(`woff2 fonts total ${fmtKiB(fontsBytes)} exceeds limit ${fmtKiB(BUDGETS.webFontsTotalBytes)}`);
  }
}

function checkDesktopSidecar(binPath, skipDeps) {
  let target = binPath;
  if (!fs.existsSync(target) && fs.existsSync(`${target}.exe`)) {
    target = `${target}.exe`;
  }
  if (!fs.existsSync(target)) {
    fail(`Missing desktop sidecar binary: ${target}`);
  }
  const sz = fs.statSync(target).size;
  console.log(
    `[budget:desktop-sidecar] ${path.basename(target)}: ${fmtMiB(sz)} (limit ${fmtMiB(BUDGETS.desktopSidecarBytes)})`,
  );
  if (sz > BUDGETS.desktopSidecarBytes) {
    fail(`Desktop sidecar ${fmtMiB(sz)} exceeds limit ${fmtMiB(BUDGETS.desktopSidecarBytes)}`);
  }
  if (!skipDeps) {
    checkLocalLiteDeps('desktop-sidecar', 'local_lite', './cmd/bryfo');
  }
}

function checkAndroidAar(aarPath, skipDeps) {
  if (!fs.existsSync(aarPath)) {
    fail(`Missing mobilecore AAR: ${aarPath}`);
  }
  const aarSize = fs.statSync(aarPath).size;
  const out = execFileSync('unzip', ['-l', aarPath], { encoding: 'utf8' });
  const abiMatches = [...out.matchAll(/^\s*(\d+)\s+\S+\s+\S+\s+jni\/([^/]+)\/libgojni\.so$/gm)];
  if (abiMatches.length === 0) {
    fail(`Could not find any jni/*/libgojni.so inside ${aarPath}`);
  }

  const isDualOrMulti = abiMatches.length >= 2;
  const aarLimit = isDualOrMulti ? BUDGETS.androidAarDualAbiBytes : BUDGETS.androidAarSingleAbiBytes;
  const abisLabel = abiMatches.map((m) => m[2]).join(',');
  console.log(
    `[budget:android-aar] ${path.basename(aarPath)} (${abisLabel}): ${fmtMiB(aarSize)} compressed (limit ${fmtMiB(aarLimit)})`,
  );
  if (aarSize > aarLimit) {
    fail(`mobilecore.aar (${abisLabel}) ${fmtMiB(aarSize)} exceeds limit ${fmtMiB(aarLimit)}`);
  }

  const arm64Entry = abiMatches.find((m) => m[2] === 'arm64-v8a');
  if (arm64Entry) {
    const arm64Size = Number(arm64Entry[1]);
    console.log(
      `[budget:android-aar] jni/arm64-v8a/libgojni.so: ${fmtMiB(arm64Size)} raw (limit ${fmtMiB(BUDGETS.androidArm64SoBytes)})`,
    );
    if (arm64Size > BUDGETS.androidArm64SoBytes) {
      fail(`arm64 libgojni.so ${fmtMiB(arm64Size)} exceeds limit ${fmtMiB(BUDGETS.androidArm64SoBytes)}`);
    }
  }
  if (!skipDeps) {
    checkLocalLiteDeps('android-aar', 'sqlite_fts5 mobile local_lite', './pkg/mobilecore');
  }
}

const args = process.argv.slice(2);
if (args.length === 0) {
  fail('Specify one or more of: --web [dir], --desktop-sidecar [bin], --android-aar [aar] [--skip-deps]');
}

const skipDeps = args.includes('--skip-deps');
const checks = [];
for (let i = 0; i < args.length; i += 1) {
  const flag = args[i];
  if (flag === '--skip-deps') continue;
  const next = args[i + 1] && !args[i + 1].startsWith('--') ? args[++i] : undefined;
  checks.push({ flag, next });
}

if (checks.length === 0) {
  fail('Specify at least one artifact flag: --web, --desktop-sidecar, or --android-aar');
}

for (const { flag, next } of checks) {
  if (flag === '--web') {
    checkWeb(path.resolve(next || 'web/dist'));
  } else if (flag === '--desktop-sidecar') {
    checkDesktopSidecar(path.resolve(next || 'client/build/sidecar/bryfo'), skipDeps);
  } else if (flag === '--android-aar') {
    checkAndroidAar(path.resolve(next || 'client/android/app/libs/mobilecore.aar'), skipDeps);
  } else {
    fail(`Unknown argument: ${flag}`);
  }
}
console.log('All size budgets passed.');
