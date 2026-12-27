import { describe, expect, it } from 'vitest';
import { ApiError } from '@/lib/api/client';
import { getErrorSeverity } from '@/lib/api/errorFeedback';
import { consumeUrlLangParam, detectBrowserLocale, normalizeLocale, translateErrorCode } from '@/shared/i18n';
import commonZh from '@/shared/i18n/locales/zh-CN/common.json';
import authZh from '@/shared/i18n/locales/zh-CN/auth.json';
import mailZh from '@/shared/i18n/locales/zh-CN/mail.json';
import billingZh from '@/shared/i18n/locales/zh-CN/billing.json';
import adminZh from '@/shared/i18n/locales/zh-CN/admin.json';
import settingsZh from '@/shared/i18n/locales/zh-CN/settings.json';
import privacyZh from '@/shared/i18n/locales/zh-CN/privacy.json';
import termsZh from '@/shared/i18n/locales/zh-CN/terms.json';
import commonEn from '@/shared/i18n/locales/en/common.json';
import authEn from '@/shared/i18n/locales/en/auth.json';
import mailEn from '@/shared/i18n/locales/en/mail.json';
import billingEn from '@/shared/i18n/locales/en/billing.json';
import adminEn from '@/shared/i18n/locales/en/admin.json';
import settingsEn from '@/shared/i18n/locales/en/settings.json';
import privacyEn from '@/shared/i18n/locales/en/privacy.json';
import termsEn from '@/shared/i18n/locales/en/terms.json';

function collectLeafKeys(obj: Record<string, unknown>, prefix = ''): string[] {
  const keys: string[] = [];
  for (const [k, v] of Object.entries(obj)) {
    const full = prefix ? `${prefix}.${k}` : k;
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      keys.push(...collectLeafKeys(v as Record<string, unknown>, full));
    } else {
      keys.push(full);
    }
  }
  return keys.sort();
}

const restrictedSources = import.meta.glob<string>(
  [
    '../features/account/**/*.{ts,tsx}',
    '../features/auth/**/*.{ts,tsx}',
    '../features/mail/**/*.{ts,tsx}',
    '../features/billing/**/*.{ts,tsx}',
    '../features/legal/**/*.{ts,tsx}',
    '../components/**/*.{ts,tsx}',
    '../shared/**/*.{ts,tsx}',
    '../lib/**/*.{ts,tsx}',
    '../app/App.tsx',
  ],
  { query: '?raw', import: 'default', eager: true },
);

const allTsxSources = import.meta.glob<string>(
  ['../**/*.tsx', '!../__tests__/**/*.tsx'],
  { query: '?raw', import: 'default', eager: true },
);

describe('i18n bilingual parity and feature boundaries', () => {
  const pairs: Array<[string, Record<string, unknown>, Record<string, unknown>]> = [
    ['common', commonZh, commonEn],
    ['auth', authZh, authEn],
    ['mail', mailZh, mailEn],
    ['billing', billingZh, billingEn],
    ['admin', adminZh, adminEn],
    ['settings', settingsZh, settingsEn],
    ['privacy', privacyZh, privacyEn],
    ['terms', termsZh, termsEn],
  ];

  for (const [ns, zh, en] of pairs) {
    it(`has identical translation keys between zh-CN and en for namespace "${ns}"`, () => {
      const zhKeys = collectLeafKeys(zh);
      const enKeys = collectLeafKeys(en);
      expect(zhKeys).toEqual(enKeys);
      expect(zhKeys.length).toBeGreaterThan(0);
    });
  }

  it('normalizes browser locale tags to zh-CN or en and defaults to en without navigator', () => {
    expect(commonEn.appName).toBe('Bryfo');
    expect(commonZh.appName).toBe('Bryfo');
    expect(normalizeLocale('zh-CN')).toBe('zh-CN');
    expect(normalizeLocale('zh-TW')).toBe('zh-CN');
    expect(normalizeLocale('zh')).toBe('zh-CN');
    expect(normalizeLocale('en-US')).toBe('en');
    expect(normalizeLocale('ja-JP')).toBe('en');
    expect(normalizeLocale('')).toBe('en');

    expect(consumeUrlLangParam('?lang=zh-CN')).toBe('zh-CN');
    expect(consumeUrlLangParam('?lang=en')).toBe('en');
    expect(consumeUrlLangParam('?mode=register')).toBeNull();

    const origNav = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
    Object.defineProperty(globalThis, 'navigator', { value: undefined, configurable: true });
    try {
      expect(detectBrowserLocale()).toBe('en');
    } finally {
      if (origNav) {
        Object.defineProperty(globalThis, 'navigator', origNav);
      }
    }
  });

  it('maps known commercial machine error codes via common:errors', () => {
    const msg = translateErrorCode('INSUFFICIENT_CREDITS', 'raw fallback');
    expect(msg).not.toBe('raw fallback');
    expect(msg.length).toBeGreaterThan(4);

    // Auth semantic error codes always map to specific localized copy
    const invalidCred = translateErrorCode('INVALID_CREDENTIALS', 'invalid email or password');
    expect(invalidCred).not.toContain('已过期');
    expect(invalidCred.toLowerCase()).not.toContain('session expired');

    // Generic HTTP fallback codes preserve detailed server messages instead of clobbering them
    expect(translateErrorCode('BAD_REQUEST', 'IMAP connection refused')).toBe('IMAP connection refused');
    expect(translateErrorCode('UNAUTHORIZED', 'unauthorized')).not.toBe('unauthorized');

    expect(translateErrorCode('UNKNOWN_CUSTOM_CODE', 'custom fallback')).toBe('custom fallback');
  });

  it('classifies API errors into distinct visual severities (danger / warning / accent)', () => {
    expect(getErrorSeverity(new ApiError(401, 'bad', 'INVALID_CREDENTIALS'))).toBe('danger');
    expect(getErrorSeverity(new ApiError(403, 'disabled', 'USER_DISABLED'))).toBe('danger');
    expect(getErrorSeverity(new ApiError(429, 'slow down', 'RATE_LIMITED'))).toBe('warning');
    expect(getErrorSeverity(new ApiError(402, 'no credits', 'INSUFFICIENT_CREDITS'))).toBe('warning');
    expect(getErrorSeverity(new ApiError(403, 'mcp denied', 'MCP_NOT_ALLOWED'))).toBe('warning');
    expect(getErrorSeverity(new ApiError(403, 'privacy denied', 'PERSONAL_PRIVACY_NOT_ALLOWED'))).toBe('warning');
    expect(getErrorSeverity(new ApiError(403, 'backfill quota', 'BACKFILL_QUOTA_EXCEEDED'))).toBe('warning');
    expect(getErrorSeverity(new ApiError(401, 'replayed', 'TOTP_REPLAYED'))).toBe('warning');
    expect(getErrorSeverity(new ApiError(401, 'expired', 'UNAUTHORIZED'))).toBe('accent');
    expect(getErrorSeverity(new ApiError(403, 'step up', 'STEP_UP_REQUIRED'))).toBe('accent');
  });

  it('enforces feature isolation: non-admin code never imports features/admin', () => {
    const files = Object.entries(restrictedSources);
    expect(files.length).toBeGreaterThan(5);
    for (const [file, content] of files) {
      expect(content, `forbidden import of features/admin inside ${file}`).not.toMatch(
        /from\s+['"][^'"]*features\/admin/,
      );
    }
  });

  it('requires HeroUI v3.2 Switch.Content and Checkbox.Content wrappers on all Switch/Checkbox controls', () => {
    const files = Object.entries(allTsxSources);
    expect(files.length).toBeGreaterThan(10);
    for (const [file, content] of files) {
      const switchBlocks = content.match(/<Switch(?:\s|>)[\s\S]*?<\/Switch>/g) ?? [];
      for (const block of switchBlocks) {
        expect(block, `missing <Switch.Content> in ${file}`).toContain('<Switch.Content');
      }
      const checkboxBlocks = content.match(/<Checkbox(?:\s|>)[\s\S]*?<\/Checkbox>/g) ?? [];
      for (const block of checkboxBlocks) {
        expect(block, `missing <Checkbox.Content> in ${file}`).toContain('<Checkbox.Content');
      }
    }
  });

  it('enforces HeroUI v3 overlay/input hygiene (no blur backdrops, native <select>, or window.confirm)', () => {
    const files = Object.entries(allTsxSources);
    expect(files.length).toBeGreaterThan(10);
    for (const [file, content] of files) {
      expect(content, `forbidden variant="blur" in ${file}`).not.toMatch(/variant=["']blur["']/);
      expect(content, `forbidden native <select> in ${file}`).not.toMatch(/<select\b/);
      expect(content, `forbidden window.confirm in ${file}`).not.toMatch(/window\.confirm\s*\(/);
    }
  });

  it('requires explicit cross-axis alignment on fixed-height vertical HeroUI Separators', () => {
    const files = Object.entries(allTsxSources);
    let checkedCount = 0;
    for (const [file, content] of files) {
      const verticalSeps = content.match(/<Separator\b[^>]*orientation=["']vertical["'][^>]*>/g) ?? [];
      for (const tag of verticalSeps) {
        if (/\bh-\d/.test(tag)) {
          checkedCount++;
          expect(
            tag,
            `vertical <Separator> with fixed height in ${file} must specify self-center (or explicit self-*) to override .separator--vertical self-stretch`,
          ).toMatch(/\bself-(?:center|start|end|stretch)\b/);
        }
      }
    }
    expect(checkedCount).toBeGreaterThanOrEqual(6);
  });
});
