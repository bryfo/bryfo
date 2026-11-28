import { describe, expect, it } from 'vitest';
import {
  cleanTrackingUrl,
  detectLinkPhishing,
  isSenderTrusted,
  processMailHtml,
} from '@/lib/mailPrivacy';

describe('mailPrivacy', () => {
  it('strips common tracking query params while preserving meaningful params', () => {
    const res = cleanTrackingUrl(
      'https://store.example.com/item?id=42&utm_source=newsletter&utm_medium=email&fbclid=abc123&gclid=xyz&mc_eid=999',
    );
    expect(res.stripped).toBe(true);
    expect(res.url).toBe('https://store.example.com/item?id=42');
    expect(res.strippedParams).toEqual(
      expect.arrayContaining(['utm_source', 'utm_medium', 'fbclid', 'gclid', 'mc_eid']),
    );
  });

  it('detects mismatched display domain phishing links', () => {
    const suspicious = detectLinkPhishing(
      'https://account.apple.com/verify',
      'https://evil-login.example.net/steal',
    );
    expect(suspicious.suspicious).toBe(true);
    expect(suspicious.displayHost).toBe('account.apple.com');
    expect(suspicious.targetHost).toBe('evil-login.example.net');

    const safe = detectLinkPhishing(
      'https://docs.example.com/guide',
      'https://docs.example.com/guide?page=2',
    );
    expect(safe.suspicious).toBe(false);
  });

  it('matches trusted sender emails and domain patterns', () => {
    expect(isSenderTrusted('noreply@steampowered.com', ['*@steampowered.com'])).toBe(true);
    expect(isSenderTrusted('news@sub.github.com', ['github.com'])).toBe(true);
    expect(isSenderTrusted('attacker@evil.com', ['github.com', 'trusted@example.org'])).toBe(false);
  });

  it('blocks remote images by default, preserves style blocks, and proxies images when allowed', () => {
    const raw = `
      <style>.hero { color: #fff; background: #171a21; }</style>
      <div class="hero">
        <img src="https://cdn.example.com/banner.jpg" width="600" height="200" />
        <img src="https://track.example.com/open.gif" width="1" height="1" />
        <a href="https://example.com/deal?utm_source=mail&id=7">Deal</a>
      </div>
    `;

    const blocked = processMailHtml(raw, {
      allowRemoteImages: false,
      stripTrackingParams: true,
    });
    expect(blocked.blockedImageCount).toBe(2);
    expect(blocked.trackerCount).toBeGreaterThanOrEqual(1);
    expect(blocked.strippedLinkCount).toBe(1);
    expect(blocked.html).toContain('<style>');
    expect(blocked.html).not.toContain(' src="https://cdn.example.com/banner.jpg"');
    expect(blocked.html).toContain('data-bryfo-blocked-src="https://cdn.example.com/banner.jpg"');
    expect(blocked.html).toContain('data-bryfo-tracker="1"');
    expect(blocked.html).toContain('https://example.com/deal?id=7');

    const allowed = processMailHtml(raw, {
      allowRemoteImages: true,
      proxyImages: true,
      stripTrackingParams: true,
    });
    expect(allowed.blockedImageCount).toBe(0);
    expect(allowed.html).toContain('/api/v1/proxy/image?url=');
  });

  it('blocks pre-proxied /api/v1/proxy/image URLs when remote images are disallowed, strips unsafe /api/* paths, and appends guard CSS after sender styles', () => {
    const raw = `
      <style>
        .hero { background-image: url("/api/v1/proxy/image?url=https%3A%2F%2Fcdn.example.com%2Fbg.png"); }
        .hero img { width: 600px !important; height: 400px !important; }
      </style>
      <div class="hero">
        <img src="/api/v1/proxy/image?url=https%3A%2F%2Fcdn.example.com%2Fhero.png" />
        <img src="api/v1/proxy/image?url=https%3A%2F%2Ftrack.example.com%2Fopen.gif" />
        <img src="/api/v1/bimi/evil.example.com" />
        <img src="/api/v1/attachments/att_inline_01" />
      </div>
    `;

    const blocked = processMailHtml(raw, {
      allowRemoteImages: false,
      proxyImages: true,
    });
    expect(blocked.blockedImageCount).toBe(3);
    expect(blocked.trackerCount).toBeGreaterThanOrEqual(1);
    expect(blocked.html).not.toContain('/api/v1/proxy/image');
    expect(blocked.html).not.toContain('/api/v1/bimi/');
    expect(blocked.html).toContain('/api/v1/attachments/att_inline_01');
    expect(blocked.html).toContain('data-bryfo-blocked-src="https://cdn.example.com/hero.png"');
    expect(blocked.html.indexOf('data-bryfo-guard="1"')).toBeGreaterThan(
      blocked.html.indexOf('.hero img'),
    );

    const allowed = processMailHtml(raw, {
      allowRemoteImages: true,
      proxyImages: true,
    });
    expect(allowed.blockedImageCount).toBe(0);
    expect(allowed.html).toContain(
      '/api/v1/proxy/image?url=https%3A%2F%2Fcdn.example.com%2Fhero.png',
    );
    expect(allowed.html).not.toContain('proxy%2Fimage');
    expect(allowed.html).not.toContain('/api/v1/bimi/');
  });

  it('flags external http(s) links from untrusted senders while allowing trusted senders', () => {
    const untrusted = detectLinkPhishing('View release notes', 'https://docs.example.com/guide', {
      senderTrusted: false,
    });
    expect(untrusted.suspicious).toBe(true);
    expect(untrusted.untrustedExternal).toBe(true);
    expect(untrusted.targetHost).toBe('docs.example.com');

    const trusted = detectLinkPhishing('View release notes', 'https://docs.example.com/guide', {
      senderTrusted: true,
    });
    expect(trusted.suspicious).toBe(false);
  });
});
