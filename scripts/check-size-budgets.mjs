#!/usr/bin/env node
/**
 * CI performance & binary size budget checker for Bryfo.
 *
 * Modes:
 *   node scripts/check-size-budgets.mjs --web [web/dist]
 *   node scripts/check-size-budgets.mjs --desktop-sidecar [desktop/resources/bin/bryfo]
 *   node scripts/check-size-budgets.mjs --android-aar [mobile/android/app/libs/mobilecore.aar]
 *
 * Exits non-zero if any artifact exceeds its configured regression ceiling.
 */
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { execFileSync } from 'node:child_process';

const KIB = 1024;
const MIB = 1024 * 1024;

// Generous headroom (~15-20% above measured v0.3.0 optimized baselines) to prevent
// false flakes while immediately catching accidental bloat (e.g., re-importing
// aws-sdk-go-v2, material-icons-extended, eager motion/domMax, or full HeroUI CSS).
const BUDGETS = {
  webIndexJsGzipBytes: 135 * KIB, // measured: ~101.7 KiB
  webIndexCssRawBytes: 420 * KIB, // measured: ~349.3 KiB (down from 542.3 KiB)
  webFontsTotalBytes: 105 * KIB, // measured: ~81.8 KiB (down from 143.3 KiB)
  desktopSidecarBytes: 50 * MIB, // measured: ~45.2 MiB (down from 57.3 MiB)
  androidArm64SoBytes: 50 * MIB, // measured: ~45.2 MiB raw (down from 51.5 MiB)
};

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

function checkDesktopSidecar(binPath) {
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
}

function checkAndroidAar(aarPath) {
  if (!fs.existsSync(aarPath)) {
    fail(`Missing mobilecore AAR: ${aarPath}`);
  }
  const out = execFileSync('unzip', ['-l', aarPath], { encoding: 'utf8' });
  const match = out.match(/^\s*(\d+)\s+\S+\s+\S+\s+jni\/arm64-v8a\/libgojni\.so$/m);
  if (!match) {
    fail(`Could not find jni/arm64-v8a/libgojni.so inside ${aarPath}`);
  }
  const arm64Size = Number(match[1]);
  console.log(
    `[budget:android-aar] jni/arm64-v8a/libgojni.so: ${fmtMiB(arm64Size)} raw (limit ${fmtMiB(BUDGETS.androidArm64SoBytes)})`,
  );
  if (arm64Size > BUDGETS.androidArm64SoBytes) {
    fail(`arm64 libgojni.so ${fmtMiB(arm64Size)} exceeds limit ${fmtMiB(BUDGETS.androidArm64SoBytes)}`);
  }
}

const args = process.argv.slice(2);
if (args.length === 0) {
  fail('Specify one of: --web [dir], --desktop-sidecar [bin], --android-aar [aar]');
}

for (let i = 0; i < args.length; i += 1) {
  const flag = args[i];
  const next = args[i + 1] && !args[i + 1].startsWith('--') ? args[++i] : undefined;
  if (flag === '--web') {
    checkWeb(path.resolve(next || 'web/dist'));
  } else if (flag === '--desktop-sidecar') {
    checkDesktopSidecar(path.resolve(next || 'desktop/resources/bin/bryfo'));
  } else if (flag === '--android-aar') {
    checkAndroidAar(path.resolve(next || 'mobile/android/app/libs/mobilecore.aar'));
  } else {
    fail(`Unknown argument: ${flag}`);
  }
}
console.log('All size budgets passed.');
