export type NavigationDecision =
  | { action: 'allow' }
  | { action: 'open_external'; url: string }
  | { action: 'block'; reason: string };

const EXTERNAL_ALLOWED_PROTOCOLS = new Set(['http:', 'https:', 'mailto:']);

export function normalizeOrigin(rawUrl: string): string | null {
  try {
    const u = new URL(rawUrl);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return null;
    if (!u.hostname) return null;
    return u.origin;
  } catch {
    return null;
  }
}

export function isAllowedExternalUrl(rawUrl: string): boolean {
  try {
    const u = new URL(rawUrl);
    return EXTERNAL_ALLOWED_PROTOCOLS.has(u.protocol);
  } catch {
    return false;
  }
}

/**
 * Decides whether a workspace WebContentsView navigation or window.open target should stay
 * inside the workspace, open in the OS default browser, or be blocked outright.
 */
export function classifyNavigation(targetUrl: string, workspaceUrl: string): NavigationDecision {
  let target: URL;
  try {
    target = new URL(targetUrl);
  } catch {
    return { action: 'block', reason: 'invalid_url' };
  }

  // Never allow opaque or executable schemes inside workspace navigation.
  if (target.protocol === 'javascript:' || target.protocol === 'file:' || target.protocol === 'data:') {
    return { action: 'block', reason: 'disallowed_scheme' };
  }

  if (target.protocol === 'mailto:') {
    return { action: 'open_external', url: target.toString() };
  }

  const wsOrigin = normalizeOrigin(workspaceUrl);
  if (!wsOrigin) {
    return { action: 'block', reason: 'invalid_workspace_origin' };
  }

  if ((target.protocol === 'http:' || target.protocol === 'https:') && target.origin === wsOrigin) {
    return { action: 'allow' };
  }

  if (EXTERNAL_ALLOWED_PROTOCOLS.has(target.protocol)) {
    return { action: 'open_external', url: target.toString() };
  }

  return { action: 'block', reason: 'unsupported_scheme' };
}
