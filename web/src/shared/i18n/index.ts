import i18n from 'i18next';
import LanguageDetector from 'i18next-browser-languagedetector';
import { initReactI18next } from 'react-i18next';

export type SupportedLocale = 'zh-CN' | 'en';
export type LanguagePreference = 'auto' | SupportedLocale;

const LANG_PREF_KEY = 'bryfo-lang';

export function normalizeLocale(raw?: string | null): SupportedLocale {
  if (!raw) return 'en';
  const lower = raw.trim().toLowerCase();
  if (lower.startsWith('zh')) return 'zh-CN';
  return 'en';
}

export function detectBrowserLocale(): SupportedLocale {
  if (typeof navigator === 'undefined') return 'en';
  const langs = Array.isArray(navigator.languages) && navigator.languages.length > 0
    ? navigator.languages
    : [navigator.language];
  for (const l of langs) {
    if (!l) continue;
    const lower = l.toLowerCase();
    if (lower.startsWith('zh')) return 'zh-CN';
    if (lower.startsWith('en')) return 'en';
  }
  return 'en';
}

export function getLanguagePreference(): LanguagePreference {
  try {
    const stored = window.localStorage.getItem(LANG_PREF_KEY);
    if (stored === 'zh-CN' || stored === 'en' || stored === 'auto') {
      return stored;
    }
  } catch {
    // ignore storage errors in restricted environments
  }
  return 'auto';
}

export function consumeUrlLangParam(search?: string): SupportedLocale | null {
  if (typeof window === 'undefined' && search === undefined) return null;
  const rawSearch = search ?? window.location?.search ?? '';
  if (!rawSearch) return null;
  const raw = new URLSearchParams(rawSearch).get('lang')?.trim().toLowerCase();
  if (!raw) return null;
  if (raw === 'zh' || raw.startsWith('zh-')) {
    try {
      window.localStorage?.setItem(LANG_PREF_KEY, 'zh-CN');
    } catch {
      // ignore
    }
    return 'zh-CN';
  }
  if (raw === 'en' || raw.startsWith('en-')) {
    try {
      window.localStorage?.setItem(LANG_PREF_KEY, 'en');
    } catch {
      // ignore
    }
    return 'en';
  }
  return null;
}

function resolveInitialLanguage(): SupportedLocale {
  const fromUrl = consumeUrlLangParam();
  if (fromUrl) return fromUrl;
  const pref = getLanguagePreference();
  if (pref === 'zh-CN' || pref === 'en') return pref;
  return detectBrowserLocale();
}

export function getActiveLocale(): SupportedLocale {
  return normalizeLocale(i18n.resolvedLanguage || i18n.language || resolveInitialLanguage());
}

function applyDocumentLang(locale: SupportedLocale) {
  if (typeof document !== 'undefined') {
    document.documentElement.lang = locale;
    document.documentElement.setAttribute('lang', locale);
  }
}

type LazyNS = 'common' | 'auth' | 'mail' | 'billing' | 'settings';

const CORE_NS: readonly LazyNS[] = ['common', 'auth', 'mail'];
const nsInFlight = new Map<string, Promise<void>>();
let settingsActivated = false;
let billingActivated = false;

function importNamespace(locale: SupportedLocale, ns: LazyNS): Promise<{ default: Record<string, unknown> }> {
  if (locale === 'zh-CN') {
    switch (ns) {
      case 'common':
        return import('./locales/zh-CN/common.json');
      case 'auth':
        return import('./locales/zh-CN/auth.json');
      case 'mail':
        return import('./locales/zh-CN/mail.json');
      case 'billing':
        return import('./locales/zh-CN/billing.json');
      case 'settings':
        return import('./locales/zh-CN/settings.json');
    }
  }
  switch (ns) {
    case 'common':
      return import('./locales/en/common.json');
    case 'auth':
      return import('./locales/en/auth.json');
    case 'mail':
      return import('./locales/en/mail.json');
    case 'billing':
      return import('./locales/en/billing.json');
    case 'settings':
      return import('./locales/en/settings.json');
  }
}

async function ensureNamespace(locale: SupportedLocale, ns: LazyNS): Promise<void> {
  if (i18n.hasResourceBundle(locale, ns)) return;
  const key = `${locale}:${ns}`;
  const pending = nsInFlight.get(key);
  if (pending) return pending;
  const promise = importNamespace(locale, ns)
    .then((mod) => {
      i18n.addResourceBundle(locale, ns, mod.default, true, true);
    })
    .finally(() => {
      nsInFlight.delete(key);
    });
  nsInFlight.set(key, promise);
  return promise;
}

function getActiveNamespaces(): LazyNS[] {
  const list: LazyNS[] = [...CORE_NS];
  if (settingsActivated) list.push('settings');
  if (billingActivated) list.push('billing');
  return list;
}

function hasAllBundles(locale: SupportedLocale, namespaces: readonly LazyNS[]): boolean {
  return namespaces.every((ns) => i18n.hasResourceBundle(locale, ns));
}

async function ensureLocaleBundles(locale: SupportedLocale, namespaces: readonly LazyNS[]): Promise<void> {
  await Promise.all(namespaces.map((ns) => ensureNamespace(locale, ns)));
}

let initPromise: Promise<SupportedLocale> | null = null;

/**
 * Loads only the resolved initial locale's core namespaces (common, auth, mail)
 * before mounting the app root so inactive locales and heavy settings/billing
 * dictionaries never bloat the initial bundle or flash raw keys.
 */
export function initI18n(): Promise<SupportedLocale> {
  if (initPromise) return initPromise;
  const initialLng = resolveInitialLanguage();
  initPromise = ensureLocaleBundles(initialLng, CORE_NS).then(async () => {
    if (normalizeLocale(i18n.resolvedLanguage || i18n.language) !== initialLng) {
      await i18n.changeLanguage(initialLng);
    }
    applyDocumentLang(initialLng);
    return initialLng;
  });
  return initPromise;
}

/**
 * Lazily loads `settings` translations for the active (or specified) locale.
 */
export async function loadSettingsTranslations(locale?: SupportedLocale): Promise<void> {
  settingsActivated = true;
  await ensureNamespace(locale ?? getActiveLocale(), 'settings');
}

/**
 * Lazily loads `billing` translations for the active (or specified) locale.
 */
export async function loadBillingTranslations(locale?: SupportedLocale): Promise<void> {
  billingActivated = true;
  await ensureNamespace(locale ?? getActiveLocale(), 'billing');
}

let adminLoaded = false;
let adminLoadingPromise: Promise<void> | null = null;
let privacyLoaded = false;
let privacyLoadingPromise: Promise<void> | null = null;
let termsLoaded = false;
let termsLoadingPromise: Promise<void> | null = null;

/**
 * 仅在进入 /admin/* 时动态加载管理后台中英词条，确保普通用户首屏不下载 admin.json。
 */
export async function loadAdminTranslations(): Promise<void> {
  if (adminLoaded) return;
  if (adminLoadingPromise) return adminLoadingPromise;
  adminLoadingPromise = Promise.all([
    import('./locales/zh-CN/admin.json'),
    import('./locales/en/admin.json'),
  ]).then(([zhMod, enMod]) => {
    i18n.addResourceBundle('zh-CN', 'admin', zhMod.default, true, true);
    i18n.addResourceBundle('en', 'admin', enMod.default, true, true);
    adminLoaded = true;
  });
  return adminLoadingPromise;
}

/**
 * 仅在进入 /privacy 时按需加载隐私与数据处理说明中英词条，避免增加邮箱首屏包体积。
 */
export async function loadPrivacyTranslations(): Promise<void> {
  if (privacyLoaded) return;
  if (privacyLoadingPromise) return privacyLoadingPromise;
  privacyLoadingPromise = Promise.all([
    import('./locales/zh-CN/privacy.json'),
    import('./locales/en/privacy.json'),
  ]).then(([zhMod, enMod]) => {
    i18n.addResourceBundle('zh-CN', 'privacy', zhMod.default, true, true);
    i18n.addResourceBundle('en', 'privacy', enMod.default, true, true);
    privacyLoaded = true;
  });
  return privacyLoadingPromise;
}

export async function loadTermsTranslations(): Promise<void> {
  if (termsLoaded) return;
  if (termsLoadingPromise) return termsLoadingPromise;
  termsLoadingPromise = Promise.all([
    import('./locales/zh-CN/terms.json'),
    import('./locales/en/terms.json'),
  ]).then(([zhMod, enMod]) => {
    i18n.addResourceBundle('zh-CN', 'terms', zhMod.default, true, true);
    i18n.addResourceBundle('en', 'terms', enMod.default, true, true);
    termsLoaded = true;
  });
  return termsLoadingPromise;
}

export async function setLanguagePreference(pref: LanguagePreference): Promise<SupportedLocale> {
  try {
    if (pref === 'auto') {
      window.localStorage.removeItem(LANG_PREF_KEY);
    } else {
      window.localStorage.setItem(LANG_PREF_KEY, pref);
    }
  } catch {
    // ignore
  }
  const target: SupportedLocale = pref === 'auto' ? detectBrowserLocale() : pref;
  const activeNamespaces = getActiveNamespaces();
  if (!hasAllBundles(target, activeNamespaces)) {
    await ensureLocaleBundles(target, activeNamespaces);
  }
  applyDocumentLang(target);
  await i18n.changeLanguage(target);
  return target;
}

if (!i18n.isInitialized) {
  const initialLng = resolveInitialLanguage();
  void i18n
    .use(LanguageDetector)
    .use(initReactI18next)
    .init({
      lng: initialLng,
      fallbackLng: 'en',
      supportedLngs: ['zh-CN', 'en'],
      defaultNS: 'common',
      ns: ['common', 'auth', 'mail', 'billing', 'settings'],
      resources: {},
      initAsync: false,
      interpolation: {
        escapeValue: false,
      },
      detection: {
        order: ['navigator'],
        caches: [],
      },
    });
  applyDocumentLang(initialLng);
  i18n.on('languageChanged', (lng) => {
    applyDocumentLang(normalizeLocale(lng));
  });
} else {
  applyDocumentLang(getActiveLocale());
}

const GENERIC_HTTP_ERROR_CODES = new Set([
  'BAD_REQUEST',
  'UNAUTHORIZED',
  'FORBIDDEN',
  'NOT_FOUND',
  'CONFLICT',
  'INTERNAL_ERROR',
  'SERVICE_UNAVAILABLE',
  'REQUEST_FAILED',
]);

function isGenericFallbackMessage(msg?: string): boolean {
  const s = (msg || '').trim().toLowerCase();
  if (!s) return true;
  if (/^http\s+\d{3}$/.test(s)) return true;
  return (
    s === 'unauthorized' ||
    s === 'forbidden' ||
    s === 'not found' ||
    s === 'bad request' ||
    s === 'conflict' ||
    s === 'internal server error' ||
    s === 'service unavailable' ||
    s === 'invalid json'
  );
}

export function translateErrorCode(code?: string, fallbackMessage?: string): string {
  if (code) {
    // 通用 HTTP 状态兜底码（如 BAD_REQUEST/UNAUTHORIZED）若服务端已给出具体错误文案，优先保留具体文案，
    // 避免把“密码错误 / IMAP 认证失败 / 参数校验详情”误覆盖成“登录已过期”或“请求参数有误”。
    if (GENERIC_HTTP_ERROR_CODES.has(code) && !isGenericFallbackMessage(fallbackMessage)) {
      return fallbackMessage!;
    }
    const key = `common:errors.${code}`;
    if (i18n.exists(key)) {
      return i18n.t(key);
    }
  }
  return fallbackMessage || i18n.t('common:errors.INTERNAL_ERROR');
}

export function formatLocaleDateTime(iso?: string | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat(getActiveLocale(), {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(d);
}

export function formatLocaleBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let idx = 0;
  let value = bytes;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx++;
  }
  const formatted = new Intl.NumberFormat(getActiveLocale(), {
    maximumFractionDigits: value >= 100 || idx === 0 ? 0 : 1,
  }).format(value);
  return `${formatted} ${units[idx]}`;
}

export function formatLocaleNumber(value: number): string {
  if (!Number.isFinite(value)) return '0';
  return new Intl.NumberFormat(getActiveLocale()).format(value);
}

export function formatCentsCNY(cents: number): string {
  const yuan = cents / 100;
  return new Intl.NumberFormat(getActiveLocale(), {
    style: 'currency',
    currency: 'CNY',
    minimumFractionDigits: cents % 100 === 0 ? 0 : 2,
    maximumFractionDigits: 2,
  }).format(yuan);
}

export const formatLocaleCurrency = formatCentsCNY;

export { i18n };
