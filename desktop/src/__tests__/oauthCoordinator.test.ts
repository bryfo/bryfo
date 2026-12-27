import crypto from 'node:crypto';
import { describe, expect, it } from 'vitest';
import { DesktopOAuthCoordinator, generatePKCEPair, parseBryfoDeepLink } from '../main/oauthCoordinator';

describe('oauthCoordinator', () => {
  it('generates RFC 7636 S256 PKCE pairs', () => {
    const pair = generatePKCEPair();
    expect(pair.codeVerifier.length).toBeGreaterThanOrEqual(43);
    expect(pair.codeVerifier.length).toBeLessThanOrEqual(128);
    const expected = crypto.createHash('sha256').update(pair.codeVerifier).digest('base64url');
    expect(pair.codeChallenge).toBe(expected);
  });

  it('parses bryfo:// OIDC and mailbox OAuth deep links', () => {
    expect(parseBryfoDeepLink('bryfo://oidc-callback?ticket=tok123')).toEqual({
      kind: 'oidc',
      ticket: 'tok123',
      error: undefined,
    });
    expect(parseBryfoDeepLink('bryfo://oauth-done?provider=google&status=ok')).toEqual({
      kind: 'mail',
      provider: 'google',
      status: 'ok',
      error: undefined,
    });
    expect(parseBryfoDeepLink('https://example.com/oidc-callback?ticket=1')).toBeNull();
  });

  it('binds PKCE verifier to active workspace and consumes callback once', () => {
    const coord = new DesktopOAuthCoordinator();
    const externalUrl = coord.buildExternalAuthUrl('ws-1', 'https://mail.example.com', {
      kind: 'oidc',
      startPath: '/api/v1/auth/oidc/start',
    });
    const parsed = new URL(externalUrl);
    expect(parsed.origin).toBe('https://mail.example.com');
    expect(parsed.searchParams.get('client')).toBe('desktop');
    const challenge = parsed.searchParams.get('code_challenge')!;
    expect(challenge.length).toBeGreaterThanOrEqual(43);

    const resolved = coord.resolveDeepLink('bryfo://oidc-callback?ticket=t-abc');
    expect(resolved?.workspaceId).toBe('ws-1');
    expect(resolved?.payload.ticket).toBe('t-abc');
    expect(resolved?.payload.codeVerifier).toBeTruthy();
    const recomputed = crypto.createHash('sha256').update(resolved!.payload.codeVerifier!).digest('base64url');
    expect(recomputed).toBe(challenge);

    // Replay returns null.
    expect(coord.resolveDeepLink('bryfo://oidc-callback?ticket=t-abc')).toBeNull();
  });
});
