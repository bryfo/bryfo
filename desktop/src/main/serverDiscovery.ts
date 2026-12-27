import type { DiscoveryResult } from '../shared/types';

export function normalizeServerUrl(rawInput: string): string {
  const trimmed = rawInput.trim();
  if (!trimmed) {
    throw new Error('Server URL is required');
  }
  const hasScheme = /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(trimmed);
  const candidate = hasScheme
    ? trimmed
    : /^(localhost|127\.0\.0\.1|\[::1\]|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/i.test(trimmed)
      ? `http://${trimmed}`
      : `https://${trimmed}`;

  const parsed = new URL(candidate);
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error('Only http:// and https:// server URLs are supported');
  }
  if (!parsed.hostname) {
    throw new Error('Server URL must include a hostname');
  }
  return parsed.origin;
}

export function formatHostPort(rawUrl: string): string {
  const u = new URL(rawUrl);
  const port = u.port || (u.protocol === 'https:' ? '443' : '80');
  return `${u.hostname.toLowerCase()}:${port}`;
}

export async function discoverBryfoServer(
  rawInput: string,
  fetchImpl: typeof fetch = fetch,
): Promise<DiscoveryResult> {
  let normalizedUrl: string;
  try {
    normalizedUrl = normalizeServerUrl(rawInput);
  } catch (err) {
    return {
      ok: false,
      normalizedUrl: '',
      siteName: '',
      deploymentMode: 'self_hosted',
      serverVersion: '',
      oidcEnabled: false,
      oidcProviderName: '',
      desktopCapabilities: { oauth_exchange: false, mail_oauth_desktop: false },
      error: err instanceof Error ? err.message : 'Invalid URL',
    };
  }

  try {
    const healthRes = await fetchImpl(`${normalizedUrl}/healthz`, {
      method: 'GET',
      signal: AbortSignal.timeout(8_000),
    });
    if (!healthRes.ok) {
      throw new Error(`Health check failed (HTTP ${healthRes.status})`);
    }

    const providersRes = await fetchImpl(`${normalizedUrl}/api/v1/auth/providers`, {
      method: 'GET',
      headers: { Accept: 'application/json' },
      signal: AbortSignal.timeout(8_000),
    });
    if (!providersRes.ok) {
      throw new Error(`Server metadata probe failed (HTTP ${providersRes.status})`);
    }
    const body = (await providersRes.json()) as {
      site_name?: string;
      server_version?: string;
      deployment_mode?: string;
      oidc_enabled?: boolean;
      oidc_provider_name?: string;
      desktop_capabilities?: {
        oauth_exchange?: boolean;
        mail_oauth_desktop?: boolean;
      };
    };

    const deploymentMode = body.deployment_mode === 'cloud' ? 'cloud' : 'self_hosted';
    const fallbackName = deploymentMode === 'cloud' ? 'Bryfo Cloud' : new URL(normalizedUrl).hostname;

    return {
      ok: true,
      normalizedUrl,
      siteName: body.site_name?.trim() || fallbackName,
      deploymentMode,
      serverVersion: body.server_version?.trim() || 'legacy',
      oidcEnabled: Boolean(body.oidc_enabled),
      oidcProviderName: body.oidc_provider_name?.trim() || 'SSO',
      desktopCapabilities: {
        oauth_exchange: Boolean(body.desktop_capabilities?.oauth_exchange),
        mail_oauth_desktop: Boolean(body.desktop_capabilities?.mail_oauth_desktop),
      },
    };
  } catch (err) {
    return {
      ok: false,
      normalizedUrl,
      siteName: '',
      deploymentMode: 'self_hosted',
      serverVersion: '',
      oidcEnabled: false,
      oidcProviderName: '',
      desktopCapabilities: { oauth_exchange: false, mail_oauth_desktop: false },
      error: err instanceof Error ? err.message : 'Unable to reach Bryfo server',
    };
  }
}
