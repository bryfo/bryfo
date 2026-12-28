#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

export const ALLOWED_LOCALES = new Set([
  'en-US',
  'en',
  'zh-CN',
  'zh-TW',
  'zh_CN',
  'zh_TW',
]);

/**
 * Removes unused Electron/Chromium locale files from a directory:
 * - `.pak` files (Linux / Windows `locales/` directory)
 * - `.lproj` directories (macOS `Resources/` directory)
 * Safe no-op if `dir` does not exist.
 */
export function pruneLocalesInDir(dir) {
  const kept = [];
  const removed = [];
  if (!dir || !fs.existsSync(dir)) {
    return { kept, removed };
  }

  let entries;
  try {
    entries = fs.readdirSync(dir, { withFileTypes: true });
  } catch {
    return { kept, removed };
  }

  for (const entry of entries) {
    const name = entry.name;
    let localeKey = null;
    if (entry.isFile() && name.endsWith('.pak')) {
      localeKey = name.slice(0, -4);
    } else if (entry.isDirectory() && name.endsWith('.lproj')) {
      localeKey = name.slice(0, -6);
    } else {
      continue;
    }

    if (ALLOWED_LOCALES.has(localeKey)) {
      kept.push(name);
      continue;
    }

    const fullPath = path.join(dir, name);
    fs.rmSync(fullPath, { recursive: true, force: true });
    removed.push(name);
  }

  return { kept, removed };
}

export default async function afterPack(context) {
  const { appOutDir, electronPlatformName, packager } = context || {};
  if (!appOutDir) return;

  const candidateDirs = [];
  if (electronPlatformName === 'darwin') {
    const productFilename = packager?.appInfo?.productFilename || 'Bryfo';
    const contentsDir = path.join(appOutDir, `${productFilename}.app`, 'Contents');
    candidateDirs.push(
      path.join(contentsDir, 'Frameworks', 'Electron Framework.framework', 'Versions', 'A', 'Resources'),
      path.join(contentsDir, 'Resources'),
    );
  } else {
    candidateDirs.push(path.join(appOutDir, 'locales'));
  }

  let totalRemoved = 0;
  let totalKept = 0;
  for (const dir of candidateDirs) {
    const result = pruneLocalesInDir(dir);
    totalRemoved += result.removed.length;
    totalKept += result.kept.length;
  }

  if (totalRemoved > 0 || totalKept > 0) {
    console.log(
      `[after-pack] Pruned ${totalRemoved} unused locale(s), kept ${totalKept} locale(s) in ${electronPlatformName || 'unknown'} bundle.`,
    );
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  const targetDir = process.argv[2];
  if (targetDir) {
    const result = pruneLocalesInDir(targetDir);
    console.log(`[after-pack] Pruned ${result.removed.length}, kept ${result.kept.length} in ${targetDir}`);
  }
}
