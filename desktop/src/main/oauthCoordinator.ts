import crypto from 'node:crypto';
import type { DesktopOAuthDonePayload, DesktopOAuthStartPayload } from '../shared/types';
import { isAllowedExternalUrl } from './navigationGuard';

export interface PKCEPair {
  codeVerifier: string;
  codeChallenge: string;
}

export interface PendingDesktopOAuth {
  workspaceId: string;
  kind: 'oidc' | 'mail';
  provider?: string;
  codeVerifier?: string;
  expiresAt: number;
}

const PENDING_OAUTH_TTL_MS = 10 * 60 * 1000;

export function generatePKCEPair(): PKCEPair {
  // 48 random bytes -> 64 base64url chars (RFC 7636 requires 43..128)
  const codeVerifier = crypto.randomBytes(48).toString('base64url');
  const codeChallenge = crypto.createHash('sha256').update(codeVerifier).digest('base64url');
  return { codeVerifier, codeChallenge };
}

export interface ParsedDeepLink {
  kind: 'oidc' | 'mail';
  ticket?: string;
  provider?: string;
  status?: 'ok' | 'error';
  error?: string;
}

export function parseBryfoDeepLink(rawUrl: string): ParsedDeepLink | null {
  let u: URL;
  try {
    u = new URL(rawUrl);
  } catch {
    return null;
  }
  if (u.protocol !== 'bryfo:') return null;
  const route = (u.hostname || u.pathname.replace(/^\/+/, '')).toLowerCase();

  if (route === 'oidc-callback') {
    const ticket = u.searchParams.get('ticket')?.trim() || undefined;
    const error = u.searchParams.get('error')?.trim() || undefined;
    if (!ticket && !error) return null;
    return { kind: 'oidc', ticket, error };
  }

  if (route === 'oauth-done') {
    const provider = u.searchParams.get('provider')?.trim() || undefined;
    const statusRaw = u.searchParams.get('status')?.trim().toLowerCase();
    const error = u.searchParams.get('error')?.trim() || undefined;
    const status: 'ok' | 'error' = statusRaw === 'ok' && !error ? 'ok' : 'error';
    return { kind: 'mail', provider, status, error };
  }

  return null;
}

export class DesktopOAuthCoordinator {
  private pending: PendingDesktopOAuth | null = null;

  buildExternalAuthUrl(
    workspaceId: string,
    workspaceOrigin: string,
    payload: DesktopOAuthStartPayload,
  ): string {
    const now = Date.now();
    if (payload.kind === 'oidc') {
      const { codeVerifier, codeChallenge } = generatePKCEPair();
      const startPath = payload.startPath?.startsWith('/') ? payload.startPath : '/api/v1/auth/oidc/start';
      const target = new URL(startPath, workspaceOrigin);
      target.searchParams.set('client', 'desktop');
      target.searchParams.set('code_challenge', codeChallenge);

      this.pending = {
        workspaceId,
        kind: 'oidc',
        codeVerifier,
        expiresAt: now + PENDING_OAUTH_TTL_MS,
      };
      return target.toString();
    }

    const authUrl = payload.authUrl?.trim() || '';
    if (!authUrl || !isAllowedExternalUrl(authUrl)) {
      throw new Error('Invalid external OAuth URL');
    }
    this.pending = {
      workspaceId,
      kind: 'mail',
      provider: payload.provider,
      expiresAt: now + PENDING_OAUTH_TTL_MS,
    };
    return authUrl;
  }

  resolveDeepLink(rawUrl: string): { workspaceId: string; payload: DesktopOAuthDonePayload } | null {
    const parsed = parseBryfoDeepLink(rawUrl);
    if (!parsed) return null;
    const active = this.pending;
    if (!active || Date.now() > active.expiresAt) {
      this.pending = null;
      return null;
    }
    if (active.kind !== parsed.kind) {
      return null;
    }
    this.pending = null;

    if (parsed.kind === 'oidc') {
      return {
        workspaceId: active.workspaceId,
        payload: {
          kind: 'oidc',
          ticket: parsed.ticket,
          codeVerifier: active.codeVerifier,
          error: parsed.error,
        },
      };
    }

    return {
      workspaceId: active.workspaceId,
      payload: {
        kind: 'mail',
        provider: parsed.provider || active.provider,
        status: parsed.status,
        error: parsed.error,
      },
    };
  }
}
