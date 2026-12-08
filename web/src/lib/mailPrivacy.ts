export interface CleanTrackingUrlResult {
  url: string;
  stripped: boolean;
  strippedParams: string[];
}

export interface ProcessedMailHtml {
  html: string;
  blockedImageCount: number;
  trackerCount: number;
  totalRemoteImages: number;
  strippedLinkCount: number;
}

export interface ProcessMailHtmlOptions {
  allowRemoteImages: boolean;
  proxyImages?: boolean;
  proxyBasePath?: string;
  stripTrackingParams?: boolean;
}

export interface LinkPhishingCheck {
  suspicious: boolean;
  untrustedExternal?: boolean;
  reason?: string;
  displayHost?: string;
  targetHost?: string;
  targetUrl: string;
}

export interface DetectLinkPhishingOptions {
  senderTrusted?: boolean;
}

const EXACT_TRACKING_PARAMS = new Set([
  'fbclid',
  'gclid',
  'dclid',
  'gbraid',
  'wbraid',
  'mc_eid',
  'mc_cid',
  'mkt_tok',
  'igshid',
  'spm',
  'yclid',
  'msclkid',
  '_hsenc',
  '_hsmi',
  'hsctatracking',
  'oly_enc_id',
  'oly_anon_id',
  'vero_id',
  'vero_conv',
  'rb_clickid',
  's_cid',
  'wickedid',
  'twclid',
  'ttclid',
  'sc_cid',
  'pk_campaign',
  'pk_kwd',
  'pk_source',
  'pk_medium',
  'pk_content',
]);

const TRACKER_HOST_HINTS = [
  'mailtrack.io',
  'mandrillapp.com',
  'list-manage.com',
  'sendgrid.net',
  'hubspotemail.net',
  'doubleclick.net',
  'google-analytics.com',
  'awstrack.me',
  'mailgun.org',
  'postmarkapp.com',
  'sendinblue.com',
  'brevo.com',
  'klaviyomail.com',
  'mixmax.com',
  'yesware.com',
  'boomeranggmail.com',
  'salesforceiq.com',
  'litmus.com',
  'returnpath.net',
  'sparkpostmail.com',
  'ct.sendgrid.net',
  'links.iterable.com',
  'open.convertkit',
];

const TRACKER_SUBDOMAIN_RE = /^(?:trk|track|tracking|pixel|px|beacon|open|opens|o|t|click|stats|metrics)\./i;
const TRACKER_PATH_RE = /\/(?:track|tracking|pixel|beacon|open|wf\/open|t\/o|imp|impression|1x1)(?:[/.?]|$)/i;

// Subtle inline SVG placeholder for blocked non-tracker remote images (no network requests).
const BLOCKED_IMG_PLACEHOLDER =
  "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='44' height='32' viewBox='0 0 44 32'%3E%3Ccircle cx='15' cy='12' r='2.5' fill='%2352525b' fill-opacity='0.82'/%3E%3Cpath d='M8 25l8-8 5.5 5 5.5-4 9 7' fill='none' stroke='%2352525b' stroke-opacity='0.82' stroke-width='1.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E";
const BLOCKED_TRACKER_PIXEL =
  'data:image/gif;base64,R0lGODlhAQABAAAAACH5BAEKAAEALAAAAAABAAEAAAICTAEAOw==';

export function escapeHtml(input: string): string {
  return input
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export function plainTextToHtml(text: string): string {
  if (!text) return '';
  const escaped = escapeHtml(text);
  const linked = escaped.replace(
    /(https?:\/\/[^\s<>"')]+[^\s<>"').,;!?])/gi,
    (match) => {
      const cleaned = cleanTrackingUrl(match).url;
      const safeHref = escapeHtml(cleaned);
      return `<a href="${safeHref}" target="_blank" rel="noopener noreferrer">${match}</a>`;
    },
  );
  return `<div style="white-space:pre-wrap;word-break:break-word;">${linked}</div>`;
}

const SAFE_INLINE_ATTACHMENT_PATH_RE = /^\/api\/v1\/attachments\/[a-z0-9_-]+(?:\?preview=1)?$/i;

interface ClassifiedMailResource {
  remoteUrl: string | null;
  unsafeApiPath: boolean;
}

function classifyMailResourceUrl(
  raw: string,
  proxyBasePath = '/api/v1/proxy/image',
): ClassifiedMailResource {
  const trimmed = raw.trim();
  if (!trimmed) return { remoteUrl: null, unsafeApiPath: false };

  const compact = trimmed.replace(/[\u0000-\u0020\u007f]+/g, '');
  const relApiMatch = compact.match(/^(?:\.{1,2}\/)*\/?(api(?:\/|$|\?).*)$/i);
  if (relApiMatch) {
    const normalizedApi = `/${relApiMatch[1].replace(/^\/+/, '')}`;
    if (SAFE_INLINE_ATTACHMENT_PATH_RE.test(normalizedApi)) {
      return { remoteUrl: null, unsafeApiPath: false };
    }
    try {
      const u = new URL(normalizedApi, 'https://bryfo.invalid');
      const normProxy = proxyBasePath.startsWith('/') ? proxyBasePath : `/${proxyBasePath}`;
      if (u.pathname.toLowerCase() === normProxy.toLowerCase()) {
        const inner = normalizeRemoteUrl(u.searchParams.get('url') ?? '');
        if (inner) {
          return { remoteUrl: inner, unsafeApiPath: false };
        }
      }
    } catch {
      // Fall through and reject malformed /api/* path
    }
    return { remoteUrl: null, unsafeApiPath: true };
  }

  const directRemote = normalizeRemoteUrl(trimmed);
  if (directRemote) {
    try {
      const u = new URL(directRemote);
      const normProxy = proxyBasePath.startsWith('/') ? proxyBasePath : `/${proxyBasePath}`;
      if (u.pathname.toLowerCase() === normProxy.toLowerCase()) {
        const inner = normalizeRemoteUrl(u.searchParams.get('url') ?? '');
        if (inner) {
          return { remoteUrl: inner, unsafeApiPath: false };
        }
      }
    } catch {
      // Keep directRemote if URL parsing fails on edge cases
    }
    return { remoteUrl: directRemote, unsafeApiPath: false };
  }

  return { remoteUrl: null, unsafeApiPath: false };
}

export function normalizeRemoteUrl(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (trimmed.startsWith('//')) {
    return `https:${trimmed}`;
  }
  if (/^https?:\/\//i.test(trimmed)) {
    return trimmed;
  }
  return null;
}

export function isTrustedSenderPatternMatch(senderEmail: string, pattern: string): boolean {
  const email = senderEmail.trim().toLowerCase();
  const pat = pattern.trim().toLowerCase();
  if (!email || !pat) return false;
  if (email === pat) return true;

  const atIdx = email.lastIndexOf('@');
  const domain = atIdx >= 0 ? email.slice(atIdx + 1) : '';
  if (!domain) return false;

  if (pat.startsWith('*@')) {
    const targetDomain = pat.slice(2);
    return domain === targetDomain || domain.endsWith(`.${targetDomain}`);
  }
  if (pat.startsWith('@')) {
    const targetDomain = pat.slice(1);
    return domain === targetDomain || domain.endsWith(`.${targetDomain}`);
  }
  if (pat.startsWith('*.')) {
    const targetDomain = pat.slice(2);
    return domain === targetDomain || domain.endsWith(`.${targetDomain}`);
  }
  if (!pat.includes('@')) {
    return domain === pat || domain.endsWith(`.${pat}`);
  }
  return false;
}

export function isSenderTrusted(senderEmail: string, patterns: string[]): boolean {
  if (!senderEmail || patterns.length === 0) return false;
  return patterns.some((p) => isTrustedSenderPatternMatch(senderEmail, p));
}

export function isTrackingPixelUrl(rawUrl: string): boolean {
  const normalized = normalizeRemoteUrl(rawUrl);
  if (!normalized) return false;
  try {
    const parsed = new URL(normalized);
    const host = parsed.hostname.toLowerCase();
    if (TRACKER_SUBDOMAIN_RE.test(host)) return true;
    if (TRACKER_HOST_HINTS.some((hint) => host === hint || host.endsWith(`.${hint}`))) {
      return true;
    }
    if (TRACKER_PATH_RE.test(parsed.pathname)) return true;
    return false;
  } catch {
    return false;
  }
}

function parsePixelSize(val: string | null): number | null {
  if (!val) return null;
  const m = val.trim().match(/^(\d+(?:\.\d+)?)(?:px)?$/i);
  if (!m) return null;
  return Number.parseFloat(m[1]);
}

function isTinyElement(el: Element): boolean {
  const wAttr = parsePixelSize(el.getAttribute('width'));
  const hAttr = parsePixelSize(el.getAttribute('height'));
  if (wAttr !== null && hAttr !== null && wAttr <= 2 && hAttr <= 2) {
    return true;
  }
  const style = (el.getAttribute('style') ?? '').toLowerCase();
  if (!style) return false;
  if (/display\s*:\s*none/.test(style) || /visibility\s*:\s*hidden/.test(style) || /opacity\s*:\s*0(?:\D|$)/.test(style)) {
    return true;
  }
  const sw = style.match(/(?:^|;)\s*(?:max-)?width\s*:\s*(\d+(?:\.\d+)?)px/);
  const sh = style.match(/(?:^|;)\s*(?:max-)?height\s*:\s*(\d+(?:\.\d+)?)px/);
  if (sw && sh && Number.parseFloat(sw[1]) <= 2 && Number.parseFloat(sh[1]) <= 2) {
    return true;
  }
  return false;
}

export function isTrackingParamName(name: string): boolean {
  const lower = name.toLowerCase();
  if (lower.startsWith('utm_')) return true;
  return EXACT_TRACKING_PARAMS.has(lower);
}

export function cleanTrackingUrl(rawUrl: string): CleanTrackingUrlResult {
  const trimmed = rawUrl.trim();
  if (!/^https?:\/\//i.test(trimmed)) {
    return { url: rawUrl, stripped: false, strippedParams: [] };
  }
  try {
    const u = new URL(trimmed);
    const toRemove: string[] = [];
    for (const key of u.searchParams.keys()) {
      if (isTrackingParamName(key)) {
        toRemove.push(key);
      }
    }
    if (toRemove.length === 0) {
      return { url: rawUrl, stripped: false, strippedParams: [] };
    }
    const unique = Array.from(new Set(toRemove));
    for (const key of unique) {
      u.searchParams.delete(key);
    }
    return { url: u.toString(), stripped: true, strippedParams: unique };
  } catch {
    return { url: rawUrl, stripped: false, strippedParams: [] };
  }
}

function normalizeHost(host: string): string {
  return host.trim().toLowerCase().replace(/^www\./, '').replace(/\.$/, '');
}

function hostsAreCompatible(displayHost: string, targetHost: string): boolean {
  const d = normalizeHost(displayHost);
  const t = normalizeHost(targetHost);
  if (!d || !t) return true;
  if (d === t) return true;
  // Same parent domain relationship: e.g. display "github.com" -> target "docs.github.com"
  // or display "app.stripe.com" -> target "stripe.com".
  // Note: "paypal.com.evil.com" does NOT end with ".paypal.com", so spoofing is caught!
  if (t.endsWith(`.${d}`) || d.endsWith(`.${t}`)) return true;
  return false;
}

function extractDisplayHost(displayText: string): string | null {
  const text = displayText.trim();
  if (!text || text.length > 260) return null;

  // Ignore email addresses displayed as link text (e.g. "support@company.com")
  if (/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(text)) return null;

  // Case 1: Explicitly formatted URL in link text
  const urlMatch = text.match(/^(https?:\/\/[^\s]+)$/i);
  if (urlMatch) {
    try {
      const u = new URL(urlMatch[1]);
      return u.hostname || null;
    } catch {
      return null;
    }
  }

  // Case 2: Bare domain or domain/path (e.g., "www.paypal.com/verify", "account.apple.com")
  // Avoid matching normal sentences with spaces.
  if (!/\s/.test(text)) {
    const bareMatch = text.match(
      /^(?:www\.)?([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z]{2,12})(?:[/:?#].*)?$/i,
    );
    if (bareMatch) {
      const candidate = bareMatch[1].toLowerCase();
      // Exclude common file extensions so filenames like "invoice.pdf" or "report.zip" aren't treated as domains
      const tld = candidate.slice(candidate.lastIndexOf('.') + 1);
      const fileExts = new Set([
        'pdf', 'doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'zip', 'tar', 'gz', 'rar', '7z',
        'png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'mp4', 'mp3', 'txt', 'csv', 'json', 'xml', 'eml',
      ]);
      if (!fileExts.has(tld)) {
        return candidate;
      }
    }
  }

  return null;
}

function isUnsafeProtocolUri(raw: string): boolean {
  const compact = raw.replace(/[\u0000-\u0020\u007f]+/g, '').toLowerCase();
  return (
    compact.startsWith('javascript:') ||
    compact.startsWith('vbscript:') ||
    compact.startsWith('data:text/html') ||
    compact.startsWith('data:application/xhtml+xml')
  );
}

function escapeStyleCloseTag(cssText: string): string {
  return cssText.replace(/<\/style/gi, '<\\/style');
}

function isDocZh(): boolean {
  return (
    typeof document !== 'undefined' &&
    Boolean(document.documentElement?.lang?.toLowerCase().startsWith('zh'))
  );
}

export function detectLinkPhishing(
  displayText: string,
  href: string,
  options?: DetectLinkPhishingOptions,
): LinkPhishingCheck {
  const targetUrl = href.trim();
  if (!targetUrl) {
    return { suspicious: false, targetUrl };
  }
  const zh = isDocZh();

  if (isUnsafeProtocolUri(targetUrl)) {
    return {
      suspicious: true,
      reason: zh ? '检测到危险脚本协议链接' : 'Blocked dangerous script URI',
      targetHost: targetUrl.split(':')[0]?.toLowerCase() || 'unsafe',
      targetUrl,
    };
  }

  let parsed: URL;
  try {
    parsed = new URL(targetUrl);
  } catch {
    return { suspicious: false, targetUrl };
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    if (parsed.protocol === 'mailto:' || parsed.protocol === 'tel:') {
      return { suspicious: false, targetUrl };
    }
    return {
      suspicious: true,
      reason: zh
        ? `非常规协议链接 (${parsed.protocol})`
        : `Unusual link protocol (${parsed.protocol})`,
      targetHost: parsed.hostname || parsed.protocol,
      targetUrl,
    };
  }

  const targetHost = parsed.hostname.toLowerCase();

  // Catch userinfo spoofing like https://paypal.com@evil.com/login
  if (parsed.username || parsed.password) {
    return {
      suspicious: true,
      reason: zh
        ? '链接包含伪装身份前缀（@ 域名欺骗）'
        : 'Link contains deceptive userinfo (@ domain spoofing)',
      displayHost: parsed.username || displayText.trim(),
      targetHost,
      targetUrl,
    };
  }

  // Catch punycode / IDN lookalike domains when display text looks like a domain
  const displayHost = extractDisplayHost(displayText);
  if (displayHost && !hostsAreCompatible(displayHost, targetHost)) {
    return {
      suspicious: true,
      reason: zh
        ? '链接显示域名与实际跳转目标域名不一致'
        : 'Displayed domain does not match the actual destination domain',
      displayHost: normalizeHost(displayHost),
      targetHost: normalizeHost(targetHost),
      targetUrl,
    };
  }

  if (targetHost.includes('xn--') || /[^\x00-\x7f]/.test(targetHost)) {
    return {
      suspicious: true,
      reason: zh
        ? '目标域名包含国际化编码（Punycode），可能存在同形异义字符伪装'
        : 'Destination domain uses Punycode (IDN) and may be a homograph spoof',
      displayHost: displayHost ? normalizeHost(displayHost) : undefined,
      targetHost,
      targetUrl,
    };
  }

  const isSameOrigin =
    typeof window !== 'undefined' &&
    Boolean(window.location?.origin) &&
    parsed.origin === window.location.origin;

  if (options?.senderTrusted === false && !isSameOrigin) {
    return {
      suspicious: true,
      untrustedExternal: true,
      reason: zh
        ? '该邮件来自未加入信任列表的发件人，打开外部链接前请确认目标域名安全'
        : 'This message is from an untrusted sender. Confirm the destination domain before opening external links.',
      displayHost: displayHost ? normalizeHost(displayHost) : undefined,
      targetHost: normalizeHost(targetHost),
      targetUrl,
    };
  }

  return {
    suspicious: false,
    displayHost: displayHost ? normalizeHost(displayHost) : undefined,
    targetHost: normalizeHost(targetHost),
    targetUrl,
  };
}

function analyzeAndRewriteSrcSet(
  srcset: string,
  allowRemoteImages: boolean,
  proxyImages: boolean,
  proxyBasePath: string,
): { value: string; remoteUrls: string[]; hadUnsafe: boolean } {
  const remoteUrls: string[] = [];
  let hadUnsafe = false;
  const parts = srcset.split(',').map((entry) => {
    const trimmed = entry.trim();
    if (!trimmed) return '';
    const pieces = trimmed.split(/\s+/);
    const classified = classifyMailResourceUrl(pieces[0], proxyBasePath);
    if (classified.unsafeApiPath) {
      hadUnsafe = true;
      return '';
    }
    if (!classified.remoteUrl) return trimmed;
    remoteUrls.push(classified.remoteUrl);
    if (!allowRemoteImages) return '';
    pieces[0] = proxyImages
      ? `${proxyBasePath}?url=${encodeURIComponent(classified.remoteUrl)}`
      : classified.remoteUrl;
    return pieces.join(' ');
  });
  return {
    value: parts.filter(Boolean).join(', '),
    remoteUrls,
    hadUnsafe,
  };
}

function rewriteSingleCssUrlToken(
  rawCandidate: string,
  fallbackFull: string,
  allowRemoteImages: boolean,
  proxyImages: boolean,
  proxyBasePath: string,
  counters: { blocked: number; remote: number; trackers: number },
): string {
  const classified = classifyMailResourceUrl(rawCandidate, proxyBasePath);
  if (classified.unsafeApiPath) {
    return 'none';
  }
  const abs = classified.remoteUrl;
  if (!abs) return fallbackFull;
  counters.remote += 1;
  if (isTrackingPixelUrl(abs)) counters.trackers += 1;
  if (!allowRemoteImages) {
    counters.blocked += 1;
    return 'none';
  }
  if (proxyImages) {
    return `url("${proxyBasePath}?url=${encodeURIComponent(abs)}")`;
  }
  return `url("${abs}")`;
}

function rewriteCssUrls(
  cssText: string,
  allowRemoteImages: boolean,
  proxyImages: boolean,
  proxyBasePath: string,
): { css: string; blocked: number; remote: number; trackers: number } {
  const counters = { blocked: 0, remote: 0, trackers: 0 };
  const imageSetPlaceholders: string[] = [];

  // 0. Intercept bare quoted @import "..." rules before url(...) pass
  let css = cssText.replace(
    /@import\s+(["'])\s*([^"']*?)\s*\1/gi,
    (full, _q: string, rawUrl: string) => {
      const classified = classifyMailResourceUrl(rawUrl, proxyBasePath);
      if (classified.unsafeApiPath) return '@import ""';
      const abs = classified.remoteUrl;
      if (!abs) return full;
      counters.remote += 1;
      if (isTrackingPixelUrl(abs)) counters.trackers += 1;
      if (!allowRemoteImages) {
        counters.blocked += 1;
        return '@import ""';
      }
      return proxyImages
        ? `@import url("${proxyBasePath}?url=${encodeURIComponent(abs)}")`
        : `@import url("${abs}")`;
    },
  );

  // 1. Intercept image-set(...) / -webkit-image-set(...), supporting both url(...) and bare quoted string URLs
  css = css.replace(
    /(?:-webkit-)?image-set\s*\(([^)]*)\)/gi,
    (fullMatch, inner: string) => {
      let innerRemote = 0;
      let innerMutated = false;
      // First rewrite explicit url(...) tokens inside image-set(...)
      const urlHandled = inner.replace(
        /url\s*\(\s*(?:"([^"]*)"|'([^']*)'|([^)'"]+))\s*\)/gi,
        (uFull, dq?: string, sq?: string, uq?: string) => {
          const raw = (dq ?? sq ?? uq ?? '').trim();
          const classified = classifyMailResourceUrl(raw, proxyBasePath);
          if (classified.unsafeApiPath) {
            innerMutated = true;
            return 'none';
          }
          const abs = classified.remoteUrl;
          if (!abs) return uFull;
          innerRemote += 1;
          innerMutated = true;
          counters.remote += 1;
          if (isTrackingPixelUrl(abs)) counters.trackers += 1;
          if (!allowRemoteImages) {
            counters.blocked += 1;
            return 'none';
          }
          return proxyImages
            ? `url("${proxyBasePath}?url=${encodeURIComponent(abs)}")`
            : `url("${abs}")`;
        },
      );

      // Next rewrite bare quoted URLs inside image-set("..." 1x) that aren't wrapped in url(...)
      const rewrittenInner = urlHandled.replace(
        /(^|[,\s])(["'])\s*([^"']*?)\s*\2/gi,
        (qFull, prefix: string, _q: string, rawUrl: string) => {
          const classified = classifyMailResourceUrl(rawUrl, proxyBasePath);
          if (classified.unsafeApiPath) {
            innerMutated = true;
            return `${prefix}none`;
          }
          const abs = classified.remoteUrl;
          if (!abs) return qFull;
          innerRemote += 1;
          innerMutated = true;
          counters.remote += 1;
          if (isTrackingPixelUrl(abs)) counters.trackers += 1;
          if (!allowRemoteImages) {
            counters.blocked += 1;
            return `${prefix}none`;
          }
          return proxyImages
            ? `${prefix}url("${proxyBasePath}?url=${encodeURIComponent(abs)}")`
            : `${prefix}url("${abs}")`;
        },
      );

      if (!innerMutated) return fullMatch;
      const prefixFn = fullMatch.slice(0, fullMatch.indexOf('('));
      const replacement =
        innerRemote > 0 && !allowRemoteImages ? 'none' : `${prefixFn}(${rewrittenInner})`;
      const token = `__BRYFO_IMGSET_${imageSetPlaceholders.length}__`;
      imageSetPlaceholders.push(replacement);
      return token;
    },
  );

  // 2. Rewrite standard url(...) tokens (including leading/trailing whitespace inside or outside quotes)
  css = css.replace(
    /url\s*\(\s*(?:"([^"]*)"|'([^']*)'|([^)'"]+))\s*\)/gi,
    (full, dq?: string, sq?: string, uq?: string) =>
      rewriteSingleCssUrlToken(
        dq ?? sq ?? uq ?? '',
        full,
        allowRemoteImages,
        proxyImages,
        proxyBasePath,
        counters,
      ),
  );

  // 3. Guard against unclosed url( ... EOF CSS parser recovery bypass
  css = css.replace(/url\s*\(\s*['"]?\s*([^)]*)$/gi, (full, rawTail: string) => {
    const classified = classifyMailResourceUrl(rawTail.replace(/['"\s]+$/, ''), proxyBasePath);
    if (classified.unsafeApiPath) return 'none';
    const abs = classified.remoteUrl;
    if (!abs) return full;
    counters.remote += 1;
    if (isTrackingPixelUrl(abs)) counters.trackers += 1;
    if (!allowRemoteImages) {
      counters.blocked += 1;
      return 'none';
    }
    return proxyImages ? `url("${proxyBasePath}?url=${encodeURIComponent(abs)}")` : `url("${abs}")`;
  });

  if (imageSetPlaceholders.length > 0) {
    css = css.replace(/__BRYFO_IMGSET_(\d+)__/g, (_m, idxStr: string) => {
      const idx = Number.parseInt(idxStr, 10);
      return imageSetPlaceholders[idx] ?? _m;
    });
  }

  return { css, ...counters };
}

/**
 * Strips global <style>, <script>, and unsafe metadata tags when quoting or forwarding
 * an HTML message so original email stylesheets cannot leak into or pollute the composer/DOM.
 */
export function sanitizeQuotedMailHtml(
  rawHtml: string,
  options?: { proxyImages?: boolean; proxyBasePath?: string },
): string {
  if (!rawHtml) return '';
  const proxyImages = options?.proxyImages ?? true;
  const proxyBasePath = options?.proxyBasePath ?? '/api/v1/proxy/image';

  if (typeof DOMParser === 'undefined') {
    return rawHtml
      .replace(/<style\b[^>]*>[\s\S]*?<\/style>/gi, '')
      .replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, '');
  }

  const parser = new DOMParser();
  const doc = parser.parseFromString(rawHtml, 'text/html');
  doc
    .querySelectorAll('style, script, link, meta, base, title, iframe, object, embed, applet, form')
    .forEach((el) => el.remove());

  doc.querySelectorAll('img').forEach((img) => {
    const srcAttr = img.getAttribute('src') ?? '';
    const classified = classifyMailResourceUrl(srcAttr, proxyBasePath);
    if (classified.unsafeApiPath) {
      img.remove();
      return;
    }
    const remoteSrc = classified.remoteUrl;
    if ((remoteSrc && isTrackingPixelUrl(remoteSrc)) || isTinyElement(img)) {
      img.remove();
      return;
    }
    if (remoteSrc) {
      img.setAttribute(
        'src',
        proxyImages ? `${proxyBasePath}?url=${encodeURIComponent(remoteSrc)}` : remoteSrc,
      );
    }
    img.removeAttribute('srcset');
    img.setAttribute('referrerpolicy', 'no-referrer');
  });

  doc.querySelectorAll('*').forEach((el) => {
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (name.startsWith('on') || name === 'srcdoc' || name === 'background' || name === 'formaction') {
        el.removeAttribute(attr.name);
        continue;
      }
      if (name === 'style') {
        const res = rewriteCssUrls(attr.value, false, proxyImages, proxyBasePath);
        if (res.remote > 0 || res.css !== attr.value) {
          el.setAttribute('style', res.css);
        }
      }
      if (
        (name === 'href' || name === 'xlink:href' || name === 'src' || name === 'action' || name === 'data' || name === 'poster') &&
        isUnsafeProtocolUri(attr.value)
      ) {
        el.removeAttribute(attr.name);
      }
    }
  });

  doc.querySelectorAll('a[href], area[href]').forEach((anchor) => {
    const href = anchor.getAttribute('href') ?? '';
    if (/^https?:\/\//i.test(href.trim())) {
      const cleaned = cleanTrackingUrl(href);
      if (cleaned.stripped) anchor.setAttribute('href', cleaned.url);
      anchor.setAttribute('target', '_blank');
      anchor.setAttribute('rel', 'noopener noreferrer');
    }
  });

  return doc.body.innerHTML;
}

/**
 * Preserves user's own inline formatting (colors, alignment, inline styles, images, lists)
 * when reopening a saved draft while stripping active XSS elements and event/script protocols.
 */
export function sanitizeDraftBodyHtml(rawHtml: string): string {
  if (!rawHtml) return '';
  if (typeof DOMParser === 'undefined') {
    return rawHtml
      .replace(/<(?:script|iframe|object|embed|applet|form|meta|base)\b[^>]*>[\s\S]*?<\/(?:script|iframe|object|embed|applet|form)>/gi, '')
      .replace(/<(?:script|iframe|object|embed|applet|form|meta|base|link)\b[^>]*\/?>/gi, '');
  }
  const parser = new DOMParser();
  const doc = parser.parseFromString(rawHtml, 'text/html');
  doc
    .querySelectorAll('script, iframe, frame, frameset, object, embed, applet, form, meta, base, link')
    .forEach((el) => el.remove());
  doc.querySelectorAll('*').forEach((el) => {
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (name.startsWith('on') || name === 'srcdoc' || name === 'formaction') {
        el.removeAttribute(attr.name);
        continue;
      }
      if (
        (name === 'href' || name === 'xlink:href' || name === 'src' || name === 'action' || name === 'data' || name === 'poster') &&
        isUnsafeProtocolUri(attr.value)
      ) {
        el.removeAttribute(attr.name);
      }
    }
  });
  return doc.body.innerHTML;
}

export function processMailHtml(rawHtml: string, options: ProcessMailHtmlOptions): ProcessedMailHtml {
  const {
    allowRemoteImages,
    proxyImages = true,
    proxyBasePath = '/api/v1/proxy/image',
    stripTrackingParams = true,
  } = options;

  if (!rawHtml) {
    return {
      html: '',
      blockedImageCount: 0,
      trackerCount: 0,
      totalRemoteImages: 0,
      strippedLinkCount: 0,
    };
  }

  let blockedImageCount = 0;
  let trackerCount = 0;
  let totalRemoteImages = 0;
  let strippedLinkCount = 0;

  if (typeof DOMParser === 'undefined') {
    // Non-DOM fallback (safety net)
    const fallbackSafe = rawHtml
      .replace(/<(?:script|iframe|object|embed|applet|form)\b[^>]*>[\s\S]*?<\/(?:script|iframe|object|embed|applet|form)>/gi, '')
      .replace(/<(?:script|iframe|object|embed|applet|form|meta|base|link)\b[^>]*\/?>/gi, '')
      .replace(/\s+on[a-z0-9_-]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
      .replace(/(?:javascript|vbscript)\s*:/gi, 'blocked:')
      .replace(/data\s*:\s*text\/html/gi, 'blocked:text/plain');
    return {
      html: fallbackSafe,
      blockedImageCount,
      trackerCount,
      totalRemoteImages,
      strippedLinkCount,
    };
  }

  const parser = new DOMParser();
  const doc = parser.parseFromString(rawHtml, 'text/html');

  // 0. Defense-in-depth: strip active/executable tags, unsafe <link> relations, on* handlers, and script protocols
  doc
    .querySelectorAll('script, iframe, frame, frameset, object, embed, applet, form, meta, base')
    .forEach((el) => el.remove());

  doc.querySelectorAll('link').forEach((linkEl) => {
    const relTokens = (linkEl.getAttribute('rel') ?? '')
      .toLowerCase()
      .split(/\s+/)
      .filter(Boolean);
    const hrefVal = linkEl.getAttribute('href') ?? '';
    const linkClass = classifyMailResourceUrl(hrefVal, proxyBasePath);
    if (
      relTokens.length === 0 ||
      relTokens.some(
        (r) =>
          r === 'import' ||
          r === 'preload' ||
          r === 'modulepreload' ||
          r === 'prefetch' ||
          r === 'dns-prefetch' ||
          r === 'preconnect' ||
          r === 'prerender' ||
          r === 'stylesheet',
      ) ||
      isUnsafeProtocolUri(hrefVal) ||
      linkClass.unsafeApiPath ||
      Boolean(linkClass.remoteUrl)
    ) {
      linkEl.remove();
    }
  });

  doc.querySelectorAll('*').forEach((el) => {
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (name.startsWith('on') || name === 'srcdoc' || name === 'formaction') {
        el.removeAttribute(attr.name);
        continue;
      }
      if (
        (name === 'href' ||
          name === 'xlink:href' ||
          name === 'src' ||
          name === 'action' ||
          name === 'data' ||
          name === 'poster' ||
          name === 'background') &&
        isUnsafeProtocolUri(attr.value)
      ) {
        el.removeAttribute(attr.name);
      }
    }
  });

  // 1. Preserve & sanitize <style> blocks from head + body while preventing </style> breakout
  const headStyles: string[] = [];
  doc.querySelectorAll('style').forEach((styleEl) => {
    const res = rewriteCssUrls(styleEl.textContent ?? '', allowRemoteImages, proxyImages, proxyBasePath);
    blockedImageCount += res.blocked;
    totalRemoteImages += res.remote;
    trackerCount += res.trackers;
    const safeCss = escapeStyleCloseTag(res.css);
    if (safeCss.trim()) {
      headStyles.push(`<style>${safeCss}</style>`);
    }
    styleEl.remove();
  });

  // 2. Process <img> tags
  doc.querySelectorAll('img').forEach((img) => {
    const srcAttr = img.getAttribute('src') ?? '';
    const srcsetAttr = img.getAttribute('srcset') ?? '';
    const srcClass = classifyMailResourceUrl(srcAttr, proxyBasePath);
    const srcsetRes = srcsetAttr
      ? analyzeAndRewriteSrcSet(srcsetAttr, allowRemoteImages, proxyImages, proxyBasePath)
      : null;

    if (srcClass.unsafeApiPath) {
      img.removeAttribute('src');
    }
    if (srcsetRes?.hadUnsafe && srcsetRes.remoteUrls.length === 0) {
      if (srcsetRes.value) {
        img.setAttribute('srcset', srcsetRes.value);
      } else {
        img.removeAttribute('srcset');
      }
    }

    const remoteSrc = srcClass.remoteUrl;
    const hasRemoteSrcset = Boolean(srcsetRes && srcsetRes.remoteUrls.length > 0);

    if (!remoteSrc && !hasRemoteSrcset) return;

    totalRemoteImages += 1;
    const primaryRemote = remoteSrc ?? srcsetRes?.remoteUrls[0] ?? null;
    const isTracker = (primaryRemote ? isTrackingPixelUrl(primaryRemote) : false) || isTinyElement(img);
    if (isTracker) {
      trackerCount += 1;
    }

    if (!allowRemoteImages) {
      blockedImageCount += 1;
      if (primaryRemote) {
        img.setAttribute('data-bryfo-blocked-src', primaryRemote);
      }
      img.removeAttribute('srcset');
      if (isTracker) {
        img.setAttribute('src', BLOCKED_TRACKER_PIXEL);
        img.setAttribute('data-bryfo-tracker', '1');
        img.setAttribute('style', 'display:none !important;width:0;height:0;');
      } else {
        img.setAttribute('data-bryfo-blocked-img', '1');
        img.setAttribute('src', BLOCKED_IMG_PLACEHOLDER);
        if (!img.getAttribute('title')) {
          img.setAttribute(
            'title',
            isDocZh()
              ? '已拦截远程图片（点击上方“加载外部图片”通过隐私代理查看）'
              : 'Remote image blocked (click "Load remote images" above to view via privacy proxy)',
          );
        }
      }
    } else {
      if (remoteSrc) {
        const finalUrl = proxyImages
          ? `${proxyBasePath}?url=${encodeURIComponent(remoteSrc)}`
          : remoteSrc;
        img.setAttribute('src', finalUrl);
      }
      if (hasRemoteSrcset && srcsetRes) {
        if (srcsetRes.value) {
          img.setAttribute('srcset', srcsetRes.value);
        } else {
          img.removeAttribute('srcset');
        }
      }
      img.setAttribute('referrerpolicy', 'no-referrer');
    }
  });

  // 3. Process <source srcset> (inside <picture>)
  doc.querySelectorAll('source[srcset]').forEach((source) => {
    const srcsetAttr = source.getAttribute('srcset') ?? '';
    const srcsetRes = analyzeAndRewriteSrcSet(
      srcsetAttr,
      allowRemoteImages,
      proxyImages,
      proxyBasePath,
    );
    if (srcsetRes.remoteUrls.length === 0 && !srcsetRes.hadUnsafe) return;
    if (!allowRemoteImages || !srcsetRes.value) {
      source.removeAttribute('srcset');
    } else {
      source.setAttribute('srcset', srcsetRes.value);
    }
  });

  // 4. Process legacy background="http..." attributes on tables/cells/body
  doc.querySelectorAll('[background]').forEach((el) => {
    const bg = el.getAttribute('background') ?? '';
    const bgClass = classifyMailResourceUrl(bg, proxyBasePath);
    if (bgClass.unsafeApiPath) {
      el.removeAttribute('background');
      return;
    }
    const remoteBg = bgClass.remoteUrl;
    if (!remoteBg) return;
    totalRemoteImages += 1;
    if (isTrackingPixelUrl(remoteBg)) trackerCount += 1;
    if (!allowRemoteImages) {
      blockedImageCount += 1;
      el.removeAttribute('background');
    } else {
      el.setAttribute(
        'background',
        proxyImages ? `${proxyBasePath}?url=${encodeURIComponent(remoteBg)}` : remoteBg,
      );
    }
  });

  // 4.5. Process <video poster> and SVG <image href / xlink:href>
  doc.querySelectorAll('video[poster], image').forEach((el) => {
    for (const attrName of ['poster', 'href', 'xlink:href']) {
      if (!el.hasAttribute(attrName)) continue;
      const rawVal = el.getAttribute(attrName) ?? '';
      const attrClass = classifyMailResourceUrl(rawVal, proxyBasePath);
      if (attrClass.unsafeApiPath) {
        el.removeAttribute(attrName);
        continue;
      }
      const remoteVal = attrClass.remoteUrl;
      if (!remoteVal) continue;
      totalRemoteImages += 1;
      if (isTrackingPixelUrl(remoteVal)) trackerCount += 1;
      if (!allowRemoteImages) {
        blockedImageCount += 1;
        el.removeAttribute(attrName);
      } else {
        el.setAttribute(
          attrName,
          proxyImages ? `${proxyBasePath}?url=${encodeURIComponent(remoteVal)}` : remoteVal,
        );
      }
    }
  });

  // 5. Process inline style="...url(http...) / image-set(...)..."
  doc.querySelectorAll('[style]').forEach((el) => {
    const style = el.getAttribute('style') ?? '';
    if (!/(?:url|image-set)\s*\(/i.test(style)) return;
    const res = rewriteCssUrls(style, allowRemoteImages, proxyImages, proxyBasePath);
    if (res.remote > 0 || res.css !== style) {
      blockedImageCount += res.blocked;
      totalRemoteImages += res.remote;
      trackerCount += res.trackers;
      el.setAttribute('style', res.css);
    }
  });

  // 6. Clean tracking parameters from <a href="..."> and <area href="..."> and enforce safe attributes
  doc.querySelectorAll('a[href], area[href]').forEach((anchor) => {
    const href = anchor.getAttribute('href') ?? '';
    if (isUnsafeProtocolUri(href)) {
      anchor.removeAttribute('href');
      return;
    }
    if (stripTrackingParams && /^https?:\/\//i.test(href.trim())) {
      const cleaned = cleanTrackingUrl(href);
      if (cleaned.stripped) {
        strippedLinkCount += 1;
        anchor.setAttribute('href', cleaned.url);
      }
    }
    if (/^https?:\/\//i.test((anchor.getAttribute('href') ?? '').trim())) {
      anchor.setAttribute('target', '_blank');
      anchor.setAttribute('rel', 'noopener noreferrer');
    }
  });

  const blockedImgOverrideStyle =
    blockedImageCount > 0
      ? '<style data-bryfo-guard="1">img[data-bryfo-blocked-img="1"],body img[data-bryfo-blocked-img="1"],.bryfo-mail-root img[data-bryfo-blocked-img="1"]{display:inline-block!important;width:44px!important;height:32px!important;max-width:44px!important;max-height:32px!important;min-width:0!important;min-height:0!important;object-fit:contain!important;}</style>'
      : '';
  const combinedHtml = `${headStyles.join('\n')}${doc.body.innerHTML}${blockedImgOverrideStyle}`;
  return {
    html: combinedHtml,
    blockedImageCount,
    trackerCount,
    totalRemoteImages,
    strippedLinkCount,
  };
}
