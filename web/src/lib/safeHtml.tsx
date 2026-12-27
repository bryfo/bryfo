import { useEffect, useRef } from 'react';
import { sanitizeQuotedMailHtml } from '@/lib/mailPrivacy';

const SAFE_QUOTED_TAGS = new Set([
  'A',
  'ABBR',
  'B',
  'BLOCKQUOTE',
  'BR',
  'CODE',
  'DEL',
  'DIV',
  'EM',
  'H1',
  'H2',
  'H3',
  'H4',
  'H5',
  'H6',
  'HR',
  'I',
  'IMG',
  'INS',
  'LI',
  'OL',
  'P',
  'PRE',
  'S',
  'SMALL',
  'SPAN',
  'STRONG',
  'SUB',
  'SUP',
  'TABLE',
  'TBODY',
  'TD',
  'TFOOT',
  'TH',
  'THEAD',
  'TR',
  'U',
  'UL',
]);

const SAFE_QUOTED_ATTRS: Record<string, Set<string>> = {
  A: new Set(['href', 'title', 'target', 'rel']),
  IMG: new Set(['src', 'alt', 'title', 'width', 'height']),
  TD: new Set(['colspan', 'rowspan']),
  TH: new Set(['colspan', 'rowspan']),
};

function isSafeHref(raw: string): boolean {
  const val = raw.trim().toLowerCase();
  if (!val) return false;
  return (
    val.startsWith('https://') ||
    val.startsWith('http://') ||
    val.startsWith('mailto:') ||
    val.startsWith('#')
  );
}

function isSafeImgSrc(raw: string): boolean {
  const val = raw.trim();
  if (!val) return false;
  if (val.startsWith('/api/v1/attachments/') || val.startsWith('/api/v1/proxy/image')) {
    return true;
  }
  const lower = val.toLowerCase();
  return lower.startsWith('data:image/png;') ||
    lower.startsWith('data:image/jpeg;') ||
    lower.startsWith('data:image/gif;') ||
    lower.startsWith('data:image/webp;');
}

function cloneSafeNodes(sourceParent: Node, targetDoc: Document): DocumentFragment {
  const frag = targetDoc.createDocumentFragment();
  for (const child of Array.from(sourceParent.childNodes)) {
    if (child.nodeType === Node.TEXT_NODE) {
      frag.appendChild(targetDoc.createTextNode(child.textContent ?? ''));
      continue;
    }
    if (child.nodeType !== Node.ELEMENT_NODE) {
      continue;
    }
    const el = child as Element;
    const tag = el.tagName.toUpperCase();
    if (!SAFE_QUOTED_TAGS.has(tag)) {
      if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'IFRAME' || tag === 'OBJECT' || tag === 'EMBED') {
        continue;
      }
      frag.appendChild(cloneSafeNodes(el, targetDoc));
      continue;
    }
    const cleanEl = targetDoc.createElement(tag.toLowerCase());
    const allowedAttrs = SAFE_QUOTED_ATTRS[tag];
    if (allowedAttrs) {
      for (const attr of Array.from(el.attributes)) {
        const name = attr.name.toLowerCase();
        if (!allowedAttrs.has(name)) continue;
        if (tag === 'A' && name === 'href') {
          if (!isSafeHref(attr.value)) continue;
          cleanEl.setAttribute('href', attr.value.trim());
          cleanEl.setAttribute('target', '_blank');
          cleanEl.setAttribute('rel', 'noopener noreferrer');
          continue;
        }
        if (tag === 'IMG' && name === 'src') {
          if (!isSafeImgSrc(attr.value)) continue;
          cleanEl.setAttribute('src', attr.value.trim());
          continue;
        }
        if (tag === 'A' && (name === 'target' || name === 'rel')) {
          continue;
        }
        cleanEl.setAttribute(name, attr.value);
      }
    }
    cleanEl.appendChild(cloneSafeNodes(el, targetDoc));
    frag.appendChild(cleanEl);
  }
  return frag;
}

type SanitizerCapableElement = HTMLElement & {
  setHTML?: (html: string) => void;
};

/**
 * Renders sanitized quoted email HTML into an isolated DOM container without raw innerHTML
 * or dangerouslySetInnerHTML, preferring the native Sanitizer API (Element.setHTML) with a
 * strict allowlisted DocumentFragment fallback for browsers without native setHTML().
 */
export function SafeQuotedHtmlPreview({
  html,
  className,
}: {
  html: string;
  className?: string;
}) {
  const ref = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const el = ref.current as SanitizerCapableElement | null;
    if (!el) return;
    const preSanitized = sanitizeQuotedMailHtml(html);
    if (!preSanitized) {
      el.replaceChildren();
      return;
    }
    if (typeof el.setHTML === 'function') {
      try {
        el.setHTML(preSanitized);
        // Ensure every anchor inside quoted preview opens safely in a new tab/external browser.
        el.querySelectorAll('a[href]').forEach((anchor) => {
          const href = anchor.getAttribute('href') ?? '';
          if (!isSafeHref(href)) {
            anchor.removeAttribute('href');
          } else {
            anchor.setAttribute('target', '_blank');
            anchor.setAttribute('rel', 'noopener noreferrer');
          }
        });
        return;
      } catch {
        // Fall through to deterministic DOM allowlist clone below.
      }
    }
    if (typeof DOMParser === 'undefined') {
      el.replaceChildren(document.createTextNode(preSanitized));
      return;
    }
    const parsed = new DOMParser().parseFromString(preSanitized, 'text/html');
    const frag = cloneSafeNodes(parsed.body, el.ownerDocument);
    el.replaceChildren(frag);
  }, [html]);

  return <div ref={ref} className={className} />;
}
