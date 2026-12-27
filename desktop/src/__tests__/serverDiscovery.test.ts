import { describe, expect, it, vi } from 'vitest';
import { discoverBryfoServer, formatHostPort, normalizeServerUrl } from '../main/serverDiscovery';

describe('serverDiscovery', () => {
  it('normalizes public domains to https and local/RFC1918 hosts to http', () => {
    expect(normalizeServerUrl('mail.example.com/inbox')).toBe('https://mail.example.com');
    expect(normalizeServerUrl('127.0.0.1:18470')).toBe('http://127.0.0.1:18470');
    expect(normalizeServerUrl('192.168.1.50:8080')).toBe('http://192.168.1.50:8080');
    expect(formatHostPort('https://mail.example.com/path')).toBe('mail.example.com:443');
  });

  it('probes /healthz and /api/v1/auth/providers cleanly', async () => {
    const fakeFetch = vi.fn(async (input: string | URL | Request) => {
      const url = String(input);
      if (url.endsWith('/healthz')) {
        return new Response(JSON.stringify({ status: 'ok' }), { status: 200 });
      }
      return new Response(
        JSON.stringify({
          site_name: 'Self-Hosted Mail',
          server_version: '0.2.0',
          deployment_mode: 'self_hosted',
          oidc_enabled: true,
          oidc_provider_name: 'Authentik',
          desktop_capabilities: { oauth_exchange: true, mail_oauth_desktop: true },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    }) as unknown as typeof fetch;

    const result = await discoverBryfoServer('https://mail.example.com', fakeFetch);
    expect(result.ok).toBe(true);
    expect(result.siteName).toBe('Self-Hosted Mail');
    expect(result.deploymentMode).toBe('self_hosted');
    expect(result.desktopCapabilities.oauth_exchange).toBe(true);
  });
});
