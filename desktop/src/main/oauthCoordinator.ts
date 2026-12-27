import crypto from 'node:crypto';
import type { DesktopOAuthDonePayload, DesktopOAuthStartPayload } from '../shared/types';

export interface PKCEPair {
  codeVerifier: string;
  codeChallenge: string;
}

export interface PendingDesktopOAuth {
  flowId: string;
  workspaceId: string;
  kind: 'oidc' | 'mail';
  provider?: string;
  codeVerifier?: string;
  createdAt: number;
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

function isHttpOrHttpsUrl(rawUrl: string): boolean {
  try {
    const u = new URL(rawUrl);
    return u.protocol === 'http:' || u.protocol === 'https:';
  } catch {
    return false;
  }
}

function resolveSameOriginStartUrl(startPath: string | undefined, workspaceOrigin: string): URL {
  const wsUrl = new URL(workspaceOrigin);
  if (wsUrl.protocol !== 'http:' && wsUrl.protocol !== 'https:') {
    throw new Error('Invalid workspace origin');
  }
  const candidate = startPath?.trim() || '/api/v1/auth/oidc/start';
  if (!candidate.startsWith('/') || candidate.startsWith('//') || candidate.startsWith('/\\')) {
    throw new Error('Invalid OAuth start path');
  }
  const target = new URL(candidate, wsUrl.origin);
  if (target.origin !== wsUrl.origin) {
    throw new Error('OAuth start path must remain on workspace origin');
  }
  return target;
}

export class DesktopOAuthCoordinator {
  private readonly pendingFlows = new Map<string, PendingDesktopOAuth>();

  private pruneExpired(now = Date.now()): void {
    for (const [key, flow] of this.pendingFlows) {
      if (now > flow.expiresAt) {
        this.pendingFlows.delete(key);
      }
    }
  }

  clearWorkspace(workspaceId: string): void {
    for (const [key, flow] of this.pendingFlows) {
      if (flow.workspaceId === workspaceId) {
        this.pendingFlows.delete(key);
      }
    }
  }

  buildExternalAuthUrl(
    workspaceId: string,
    workspaceOrigin: string,
    payload: DesktopOAuthStartPayload,
  ): string {
    const now = Date.now();
    this.pruneExpired(now);

    if (payload.kind === 'oidc') {
      const { codeVerifier, codeChallenge } = generatePKCEPair();
      const target = resolveSameOriginStartUrl(payload.startPath, workspaceOrigin);
      target.searchParams.set('client', 'desktop');
      target.searchParams.set('code_challenge', codeChallenge);

      const flowId = `oidc:${workspaceId}`;
      this.pendingFlows.set(flowId, {
        flowId,
        workspaceId,
        kind: 'oidc',
        codeVerifier,
        createdAt: now,
        expiresAt: now + PENDING_OAUTH_TTL_MS,
      });
      return target.toString();
    }

    const authUrl = payload.authUrl?.trim() || '';
    if (!authUrl || !isHttpOrHttpsUrl(authUrl)) {
      throw new Error('Invalid external OAuth URL');
    }
    const providerKey = payload.provider?.trim().toLowerCase() || 'default';
    const flowId = `mail:${workspaceId}:${providerKey}`;
    this.pendingFlows.set(flowId, {
      flowId,
      workspaceId,
      kind: 'mail',
      provider: payload.provider,
      createdAt: now,
      expiresAt: now + PENDING_OAUTH_TTL_MS,
    });
    return authUrl;
  }

  resolveDeepLink(rawUrl: string): { workspaceId: string; payload: DesktopOAuthDonePayload } | null {
    const parsed = parseBryfoDeepLink(rawUrl);
    if (!parsed) return null;
    const now = Date.now();
    this.pruneExpired(now);

    let best: PendingDesktopOAuth | null = null;
    for (const flow of this.pendingFlows.values()) {
      if (flow.kind !== parsed.kind) continue;
      if (
        parsed.kind === 'mail' &&
        parsed.provider &&
        flow.provider &&
        flow.provider.toLowerCase() !== parsed.provider.toLowerCase()
      ) {
        continue;
      }
      if (!best || flow.createdAt >= best.createdAt) {
        best = flow;
      }
    }

    // Fallback for mail OAuth if provider query param didn't match a stored provider label.
    if (!best && parsed.kind === 'mail') {
      for (const flow of this.pendingFlows.values()) {
        if (flow.kind !== 'mail') continue;
        if (!best || flow.createdAt >= best.createdAt) {
          best = flow;
        }
      }
    }

    if (!best) return null;
    this.pendingFlows.delete(best.flowId);

    if (parsed.kind === 'oidc') {
      return {
        workspaceId: best.workspaceId,
        payload: {
          kind: 'oidc',
          ticket: parsed.ticket,
          codeVerifier: best.codeVerifier,
          error: parsed.error,
        },
      };
    }

    return {
      workspaceId: best.workspaceId,
      payload: {
        kind: 'mail',
        provider: parsed.provider || best.provider,
        status: parsed.status,
        error: parsed.error,
      },
    };
  }
}
