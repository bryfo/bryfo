import { describe, expect, it, beforeEach } from 'vitest';
import { DEFAULT_SKIN, THEME_SKINS, readStoredSkin } from '@/lib/theme';

describe('theme skin ordering & default migration', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('places High Contrast (contrast) first as the default skin', () => {
    expect(DEFAULT_SKIN).toBe('contrast');
    expect(THEME_SKINS.map((s) => s.key)).toEqual([
      'contrast',
      'default',
      'glass',
      'mouve',
      'brutalism',
    ]);
  });

  it('defaults to contrast when localStorage is empty', () => {
    expect(readStoredSkin()).toBe('contrast');
    expect(localStorage.getItem('bryfo-skin')).toBe('contrast');
    expect(localStorage.getItem('bryfo-skin-v2')).toBe('1');
  });

  it('migrates legacy auto-written default skin to contrast once, then preserves explicit default choice', () => {
    localStorage.setItem('bryfo-skin', 'default');
    expect(readStoredSkin()).toBe('contrast');
    expect(localStorage.getItem('bryfo-skin')).toBe('contrast');
    expect(localStorage.getItem('bryfo-skin-v2')).toBe('1');

    // User explicitly switches back to 'default' after v2 migration
    localStorage.setItem('bryfo-skin', 'default');
    expect(readStoredSkin()).toBe('default');
  });

  it('preserves explicit non-default skin choices across v2 migration', () => {
    localStorage.setItem('bryfo-skin', 'glass');
    expect(readStoredSkin()).toBe('glass');
    expect(localStorage.getItem('bryfo-skin-v2')).toBe('1');
  });
});
