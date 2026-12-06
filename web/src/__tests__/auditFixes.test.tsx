import { forwardRef, useEffect, useImperativeHandle, type ReactNode } from 'react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { loadAdminTranslations, setLanguagePreference, translateErrorCode } from '@/shared/i18n';
import { classifyAttachmentPreview } from '@/components/AttachmentPreviewModal';
import { AuthPage } from '@/components/AuthPage';
import { ObjectStorageCard } from '@/features/admin/components/infra/ObjectStorageCard';
import { StepUpProvider, useStepUp } from '@/features/admin/StepUpContext';
import {
  exportAuditLogsJSONL,
  getAdminMailOAuthConfig,
  getAdminObservabilityConfig,
  getAdminObjectStorageConfig,
  getAdminOIDCConfig,
  getAdminTurnstileConfig,
  saveAdminObservabilityConfig,
  saveAdminOIDCConfig,
  testAdminObjectStorageConfig,
  testAdminOIDCConfig,
} from '@/lib/api/adminExtras';
import {
  ApiError,
  apiRequest,
  clearStepUpToken,
  getStepUpToken,
  setStepUpToken,
  subscribeEvents,
} from '@/lib/api/client';
import { getErrorSeverity } from '@/lib/api/errorFeedback';
import type { AttachmentMeta } from '@/lib/api/types';
import { ThemeProvider } from '@/lib/theme';

MotionGlobalConfig.skipAnimations = true;

const turnstileMockState = vi.hoisted(() => ({
  resetSpy: vi.fn(),
  nextToken: 'cf-turnstile-tok-1',
}));

vi.mock('@marsidev/react-turnstile', () => ({
  Turnstile: forwardRef(function MockTurnstile(
    props: { onSuccess?: (token: string) => void; siteKey: string },
    ref,
  ) {
    useImperativeHandle(ref, () => ({
      reset: () => {
        turnstileMockState.resetSpy();
      },
    }));
    useEffect(() => {
      if (turnstileMockState.nextToken) {
        props.onSuccess?.(turnstileMockState.nextToken);
      }
    }, [props]);
    return (
      <button
        type="button"
        data-testid="mock-turnstile-solve"
        onClick={() => props.onSuccess?.('cf-turnstile-tok-fresh')}
      >
        Solve Turnstile
      </button>
    );
  }),
}));

function TestProviders({ children }: { children: ReactNode }) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return (
    <QueryClientProvider client={qc}>
      <ThemeProvider>
        <LazyMotion features={domMax}>{children}</LazyMotion>
      </ThemeProvider>
    </QueryClientProvider>
  );
}

afterEach(() => {
  cleanup();
  clearStepUpToken();
  turnstileMockState.resetSpy.mockClear();
  turnstileMockState.nextToken = 'cf-turnstile-tok-1';
  vi.restoreAllMocks();
});

describe('AttachmentPreviewModal XSS & SVG classification guardrails', () => {
  it('routes SVG attachments to text preview rather than raster <img>', () => {
    const svgByMime: AttachmentMeta = {
      id: 'att-svg-1',
      message_id: 'msg-1',
      filename: 'diagram.svg',
      content_type: 'image/svg+xml',
      size_bytes: 1024,
      is_inline: false,
    };
    const svgByExt: AttachmentMeta = {
      id: 'att-svg-2',
      message_id: 'msg-1',
      filename: 'payload.SVG',
      content_type: 'application/octet-stream',
      size_bytes: 512,
      is_inline: false,
    };
    const pngAtt: AttachmentMeta = {
      id: 'att-png',
      message_id: 'msg-1',
      filename: 'photo.png',
      content_type: 'image/png',
      size_bytes: 4096,
      is_inline: false,
    };
    const pdfAtt: AttachmentMeta = {
      id: 'att-pdf',
      message_id: 'msg-1',
      filename: 'invoice.pdf',
      content_type: 'application/pdf',
      size_bytes: 8192,
      is_inline: false,
    };

    expect(classifyAttachmentPreview(svgByMime)).toBe('text');
    expect(classifyAttachmentPreview(svgByExt)).toBe('text');
    expect(classifyAttachmentPreview(pngAtt)).toBe('image');
    expect(classifyAttachmentPreview(pdfAtt)).toBe('pdf');
  });
});

describe('SSE subscribeEvents contract', () => {
  it('registers mail.otp and the existing mail, AI, MCP, and billing events', () => {
    const registeredTypes: string[] = [];
    class FakeEventSource {
      onopen: (() => void) | null = null;
      onerror: (() => void) | null = null;
      closed = false;
      constructor(_url: string, _init?: EventSourceInit) {}
      addEventListener(type: string) {
        registeredTypes.push(type);
      }
      close() {
        this.closed = true;
      }
    }

    const origES = globalThis.EventSource;
    (globalThis as unknown as { EventSource: typeof FakeEventSource }).EventSource =
      FakeEventSource;
    try {
      const unsubscribe = subscribeEvents(() => {});
      expect(registeredTypes).toContain('billing.updated');
      expect(registeredTypes).toContain('billing.expiry_notice');
      expect(registeredTypes).toContain('mcp.pending_action');
      expect(registeredTypes).toContain('ai.digest_ready');
      expect(registeredTypes).toContain('mail.otp');
      expect(registeredTypes.length).toBe(12);
      unsubscribe();
    } finally {
      globalThis.EventSource = origES;
    }
  });
});

describe('Admin dynamic settings API contracts & Step-Up header propagation', () => {
  it('calls Section C admin endpoints and attaches X-Bryfo-Step-Up on mutations', async () => {
    const calls: Array<{ url: string; method: string; stepUp: string | null }> = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const headers = new Headers(init?.headers);
      calls.push({
        url,
        method: init?.method || 'GET',
        stepUp: headers.get('X-Bryfo-Step-Up'),
      });
      return new Response(JSON.stringify({ ok: true, config: {} }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    setStepUpToken('stepup-test-tok', 600);

    await getAdminOIDCConfig();
    await saveAdminOIDCConfig({
      enabled: true,
      auto_register: false,
      provider_name: 'Okta',
      issuer_url: 'https://idp.example.com',
      client_id: 'bryfo-web',
    });
    await testAdminOIDCConfig('https://idp.example.com');
    await getAdminMailOAuthConfig();
    await getAdminTurnstileConfig();
    await getAdminObjectStorageConfig();
    await testAdminObjectStorageConfig({ s3_bucket: 'bryfo-blobs' });
    await getAdminObservabilityConfig();
    await saveAdminObservabilityConfig({
      log_level: 'info',
      rotate_metrics_token: true,
      idle_active_window_minutes: 30,
      idle_offline_poll_interval_minutes: 15,
    });

    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      'GET /api/v1/admin/security/oidc',
      'PUT /api/v1/admin/security/oidc',
      'POST /api/v1/admin/security/oidc/test',
      'GET /api/v1/admin/security/oauth',
      'GET /api/v1/admin/security/turnstile',
      'GET /api/v1/admin/infra/storage-config',
      'POST /api/v1/admin/infra/storage-config/test',
      'GET /api/v1/admin/infra/observability',
      'PUT /api/v1/admin/infra/observability',
    ]);
    for (const c of calls) {
      expect(c.stepUp).toBe('stepup-test-tok');
    }
  });
});

describe('Phase 4 SPA security, Step-Up, storage contract & error-mapping fixes', () => {
  it('resets single-use Turnstile widget after sendVerificationCode and on registration error', async () => {
    await setLanguagePreference('en');
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.endsWith('/api/v1/auth/providers')) {
        return new Response(
          JSON.stringify({
            password_enabled: true,
            oidc_enabled: false,
            open_registration: true,
            require_email_verify: true,
            system_smtp_configured: true,
            turnstile_site_key: '0x4AAAAAA_test_key',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/auth/send-code')) {
        return new Response(JSON.stringify({ ok: true }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/api/v1/auth/register')) {
        return new Response(
          JSON.stringify({ code: 'EMAIL_NOT_VERIFIED', error: 'Invalid verification code' }),
          { status: 400, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    const { container } = render(
      <TestProviders>
        <AuthPage onSuccess={vi.fn()} />
      </TestProviders>,
    );

    const signUpTab = await screen.findByRole('tab', { name: 'Sign up' });
    fireEvent.click(signUpTab);

    const emailInput = (await waitFor(() =>
      container.querySelector('input[name="email"]'),
    )) as HTMLInputElement;
    fireEvent.change(emailInput, { target: { value: 'alice@example.com' } });

    const sendCodeBtn = await screen.findByRole('button', { name: 'Send code' });
    fireEvent.click(sendCodeBtn);

    await waitFor(() => {
      expect(turnstileMockState.resetSpy).toHaveBeenCalledTimes(1);
    });

    // Re-solve Turnstile and trigger a registration failure -> widget must reset again
    fireEvent.click(screen.getByTestId('mock-turnstile-solve'));
    const pwdInput = container.querySelector('input[name="password"]') as HTMLInputElement;
    const codeInput = container.querySelector('input[name="verify_code"]') as HTMLInputElement;
    fireEvent.change(pwdInput, { target: { value: 'StrongPass123!' } });
    fireEvent.change(codeInput, { target: { value: '000000' } });
    fireEvent.click(screen.getByRole('checkbox'));
    fireEvent.click(screen.getByRole('button', { name: 'Create account' }));

    await waitFor(() => {
      expect(turnstileMockState.resetSpy).toHaveBeenCalledTimes(2);
    });
  });

  it('clears stale Step-Up token on 403 STEP_UP_REQUIRED and resolves all concurrent StepUpProvider callers', async () => {
    await loadAdminTranslations();
    await setLanguagePreference('en');
    setStepUpToken('stale-revoked-token', 600);
    expect(getStepUpToken()).toBe('stale-revoked-token');

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const headers = new Headers(init?.headers);
      if (url.endsWith('/api/v1/auth/step-up')) {
        return new Response(JSON.stringify({ token: 'fresh-stepup-tok', expires_in: 600 }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      const stepTok = headers.get('X-Bryfo-Step-Up');
      if (stepTok !== 'fresh-stepup-tok') {
        return new Response(
          JSON.stringify({ code: 'STEP_UP_REQUIRED', error: 'Step-Up required' }),
          { status: 403, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify({ ok: true, url }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    await expect(apiRequest('/admin/site-policy', { method: 'PUT', body: '{}' })).rejects.toBeInstanceOf(
      ApiError,
    );
    expect(getStepUpToken()).toBe('');

    const results: string[] = [];
    function ConcurrentCaller() {
      const { runWithStepUp } = useStepUp();
      return (
        <button
          type="button"
          onClick={() => {
            void Promise.all([
              runWithStepUp(() => apiRequest<{ url: string }>('/admin/security/oidc')),
              runWithStepUp(() => apiRequest<{ url: string }>('/admin/security/turnstile')),
            ]).then(([a, b]) => {
              if (a?.url) results.push(a.url);
              if (b?.url) results.push(b.url);
            });
          }}
        >
          Trigger Both
        </button>
      );
    }

    render(
      <TestProviders>
        <StepUpProvider
          currentUser={{
            id: 'u-admin',
            email: 'admin@example.com',
            display_name: 'Admin',
            role: 'admin',
            is_active: true,
            totp_enabled: false,
            has_password: true,
            created_at: '2026-11-01T00:00:00Z',
          }}
        >
          <ConcurrentCaller />
        </StepUpProvider>
      </TestProviders>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Trigger Both' }));
    const dialog = await screen.findByRole('dialog', { name: 'Security re-verification' });
    fireEvent.change(screen.getByLabelText('Account password'), {
      target: { value: 'AdminPass123!' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Verify & continue' }));

    await waitFor(() => {
      expect(results).toEqual(['/api/v1/admin/security/oidc', '/api/v1/admin/security/turnstile']);
    });
    expect(dialog).toBeTruthy();
  });

  it('preserves fractional on-demand MiB thresholds and retries ObjectStorageCard save with force: true on 409 STORAGE_BUCKET_IN_USE', async () => {
    await loadAdminTranslations();
    await setLanguagePreference('en');
    setStepUpToken('valid-stepup-tok', 600);
    const putBodies: Array<Record<string, unknown>> = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/admin/infra/storage-config') && method === 'GET') {
        return new Response(
          JSON.stringify({
            config: {
              backend: 's3',
              s3_endpoint: 'https://s3.example.com',
              s3_bucket: 'bryfo-blobs',
              s3_region: 'auto',
              s3_access_key_id: 'AKIAEXAMPLE',
              s3_secret_set: true,
              s3_force_path_style: false,
              s3_presign_download: false,
              ondemand_threshold_bytes: 524288, // 0.5 MiB
              source: 'database',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/admin/infra/storage-config') && method === 'PUT') {
        const body = JSON.parse(String(init?.body || '{}')) as Record<string, unknown>;
        putBodies.push(body);
        if (!body.force) {
          return new Response(
            JSON.stringify({
              code: 'STORAGE_BUCKET_IN_USE',
              error: 'Existing blobs present in active bucket',
            }),
            { status: 409, headers: { 'Content-Type': 'application/json' } },
          );
        }
        return new Response(JSON.stringify({ config: body }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    render(
      <TestProviders>
        <StepUpProvider>
          <ObjectStorageCard />
        </StepUpProvider>
      </TestProviders>,
    );

    const thresholdInput = (await screen.findByDisplayValue('0.5')) as HTMLInputElement;
    expect(thresholdInput.value).toBe('0.5');

    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    const confirmHeading = await screen.findByText('Switch Storage Target with Existing Blobs?');
    expect(confirmHeading).toBeTruthy();
    expect(putBodies).toHaveLength(1);
    expect(putBodies[0]?.ondemand_threshold_bytes).toBe(524288);
    expect(putBodies[0]?.force).toBeUndefined();

    fireEvent.click(screen.getByRole('button', { name: 'Force Switch Storage' }));

    await waitFor(() => {
      expect(putBodies).toHaveLength(2);
      expect(putBodies[1]?.force).toBe(true);
      expect(putBodies[1]?.ondemand_threshold_bytes).toBe(524288);
    });
  });

  it('maps all newly registered backend error codes and parses RFC 5987 audit JSONL exports cleanly', async () => {
    const newCodes: Array<{ code: string; severity: 'danger' | 'warning' | 'accent' }> = [
      { code: 'SOLE_ADMIN_CANNOT_DELETE', severity: 'warning' },
      { code: 'STORAGE_BUCKET_IN_USE', severity: 'warning' },
      { code: 'SSRF_BLOCKED', severity: 'danger' },
      { code: 'REGISTRATION_CLOSED', severity: 'warning' },
      { code: 'ACCOUNT_DISABLED', severity: 'danger' },
      { code: 'UPSTREAM_TIMEOUT', severity: 'warning' },
      { code: 'UPSTREAM_ERROR', severity: 'danger' },
      { code: 'CONTEXT_CANCELED', severity: 'warning' },
    ];

    for (const lng of ['en', 'zh-CN'] as const) {
      await setLanguagePreference(lng);
      for (const item of newCodes) {
        const msg = translateErrorCode(item.code, item.code);
        expect(msg).not.toBe(item.code);
        expect(msg.length).toBeGreaterThan(4);
        expect(getErrorSeverity(new ApiError(400, msg, item.code))).toBe(item.severity);
      }
    }

    setStepUpToken('audit-export-tok', 600);
    const revokeSpy = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:https://example.com/audit-1');
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response('{"id":"1"}\n{"id":"2"}\n', {
        status: 200,
        headers: {
          'Content-Type': 'application/x-ndjson',
          'Content-Disposition': "attachment; filename*=UTF-8''forensic%20audit-2026.jsonl",
        },
      }),
    );

    const exported = await exportAuditLogsJSONL();
    expect(exported.filename).toBe('forensic audit-2026.jsonl');
    expect(exported.count).toBe(2);
    expect(revokeSpy).not.toHaveBeenCalled();
  });
});
