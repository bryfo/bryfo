import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { pruneLocalesInDir } from '../../scripts/after-pack.mjs';

const tempDirs: string[] = [];

function makeTempDir(prefix: string): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  tempDirs.push(dir);
  return dir;
}

afterEach(() => {
  while (tempDirs.length > 0) {
    fs.rmSync(tempDirs.pop()!, { recursive: true, force: true });
  }
});

describe('after-pack locale pruning', () => {
  it('keeps only allowed .pak locales and removes unused ones', () => {
    const dir = makeTempDir('bryfo-after-pack-pak-');
    for (const file of ['en-US.pak', 'en.pak', 'zh-CN.pak', 'zh-TW.pak', 'fr.pak', 'de.pak', 'ja.pak', 'README.txt']) {
      fs.writeFileSync(path.join(dir, file), 'stub', 'utf-8');
    }

    const result = pruneLocalesInDir(dir);
    expect(result.kept.sort()).toEqual(['en-US.pak', 'en.pak', 'zh-CN.pak', 'zh-TW.pak']);
    expect(result.removed.sort()).toEqual(['de.pak', 'fr.pak', 'ja.pak']);

    const remaining = fs.readdirSync(dir).sort();
    expect(remaining).toEqual(['README.txt', 'en-US.pak', 'en.pak', 'zh-CN.pak', 'zh-TW.pak']);
  });

  it('keeps only allowed macOS .lproj directories and removes unused ones', () => {
    const dir = makeTempDir('bryfo-after-pack-lproj-');
    for (const sub of ['en.lproj', 'zh_CN.lproj', 'zh_TW.lproj', 'fr.lproj', 'de.lproj', 'ja.lproj']) {
      const subDir = path.join(dir, sub);
      fs.mkdirSync(subDir);
      fs.writeFileSync(path.join(subDir, 'locale.strings'), 'stub', 'utf-8');
    }
    fs.writeFileSync(path.join(dir, 'MainMenu.nib'), 'stub', 'utf-8');

    const result = pruneLocalesInDir(dir);
    expect(result.kept.sort()).toEqual(['en.lproj', 'zh_CN.lproj', 'zh_TW.lproj']);
    expect(result.removed.sort()).toEqual(['de.lproj', 'fr.lproj', 'ja.lproj']);

    const remaining = fs.readdirSync(dir).sort();
    expect(remaining).toEqual(['MainMenu.nib', 'en.lproj', 'zh_CN.lproj', 'zh_TW.lproj']);
  });

  it('is a safe no-op when directory does not exist', () => {
    const missing = path.join(makeTempDir('bryfo-after-pack-missing-'), 'does-not-exist');
    expect(pruneLocalesInDir(missing)).toEqual({ kept: [], removed: [] });
  });
});
