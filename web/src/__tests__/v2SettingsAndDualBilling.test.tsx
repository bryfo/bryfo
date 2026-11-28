import { useState, type ReactNode } from 'react';
import { MemoryRouter } from 'react-router';
import { I18nextProvider } from 'react-i18next';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Toast, toast } from '@heroui/react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/lib/pwa/swRegister', () => ({
  loadRegisterSW: vi.fn(async () => ({
    registerSW: vi.fn(() => vi.fn(async () => {})),
  })),
}));

import { PwaUpdatePrompt } from '@/components/PwaUpdatePrompt';
import { AccountsSettingsPanel } from '@/components/settings/AccountsSettingsPanel';
import { SecuritySettingsPanel } from '@/components/settings/SecuritySettingsPanel';
import { BillingPage } from '@/features/billing/BillingPage';
import { clearStepUpToken } from '@/lib/api/client';
import type { User } from '@/lib/api/types';
import { webBuildMonitor } from '@/lib/pwa/webBuild';
import { ThemeProvider } from '@/lib/theme';
import type {
  BillingSummaryResponse,
  CreditPackage,
  Plan,
  PlanChangePreview,
} from '@/shared/api/commercial';
import { i18n, setLanguagePreference } from '@/shared/i18n';
import settingsEn from '@/shared/i18n/locales/en/settings.json';
import settingsZh from '@/shared/i18n/locales/zh-CN/settings.json';

MotionGlobalConfig.skipAnimations = true;

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  });
}

function TestProviders({
  children,
  initialEntries = ['/'],
}: {
  children: ReactNode;
  initialEntries?: string[];
}) {
  const [qc] = useState(createTestQueryClient);
  return (
    <MemoryRouter initialEntries={initialEntries}>
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={qc}>
          <ThemeProvider>
            <LazyMotion features={domMax}>
              <Toast.Provider placement="top" />
              {children}
            </LazyMotion>
          </ThemeProvider>
        </QueryClientProvider>
      </I18nextProvider>
    </MemoryRouter>
  );
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('BillingPage dual-currency (CNY <-> USD) & extended proration preview', () => {
  const fetchMock = vi.fn<typeof fetch>();

  const freePlan: Plan = {
    id: 'free',
    name: 'Free',
    description: 'Starter plan',
    monthly_price_cents: 0,
    yearly_price_cents: 0,
    monthly_usd_cents: 0,
    yearly_usd_cents: 0,
    max_mail_accounts: 2,
    storage_quota_bytes: 512 * 1024 * 1024,
    monthly_bonus_credits: 100,
    monthly_free_classifications: 200,
    allow_byok: false,
    allow_mcp: false,
    allow_personal_privacy: false,
    history_backfill_limit: 500,
    is_active: true,
    sort_order: 1,
  };

  const proPlan: Plan = {
    id: 'pro',
    name: 'Pro',
    description: 'Pro workspace',
    monthly_price_cents: 2900,
    yearly_price_cents: 29000,
    monthly_usd_cents: 500,
    yearly_usd_cents: 5000,
    max_mail_accounts: 10,
    storage_quota_bytes: 2048 * 1024 * 1024,
    monthly_bonus_credits: 3000,
    monthly_free_classifications: 2000,
    allow_byok: true,
    allow_mcp: true,
    allow_personal_privacy: true,
    history_backfill_limit: 5000,
    is_active: true,
    sort_order: 2,
  };

  const ultraPlan: Plan = {
    id: 'ultra',
    name: 'Ultra',
    description: 'Enterprise AI mail',
    monthly_price_cents: 7900,
    yearly_price_cents: 79000,
    monthly_usd_cents: 1200,
    yearly_usd_cents: 12000,
    max_mail_accounts: 50,
    storage_quota_bytes: 10 * 1024 * 1024 * 1024,
    monthly_bonus_credits: 10000,
    monthly_free_classifications: 10000,
    allow_byok: true,
    allow_mcp: true,
    allow_personal_privacy: true,
    history_backfill_limit: 50000,
    is_active: true,
    sort_order: 3,
  };

  const starterPack: CreditPackage = {
    id: 'pack_starter',
    name: 'Starter Credits',
    description: 'Permanent paid pool',
    price_cents: 1400,
    usd_price_cents: 200,
    credits_amount: 1000,
    bonus_credits: 100,
    is_active: true,
    sort_order: 1,
  };

  beforeEach(async () => {
    await setLanguagePreference('en');
    clearStepUpToken();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    toast.clear();
    localStorage.clear();
    clearStepUpToken();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('switches CNY <-> USD pricing, passes currency="USD" to previewPlanChange, and renders $0.50 minimum + extended days notice', async () => {
    const dualSummary: BillingSummaryResponse = {
      deployment_mode: 'cloud',
      billing_enabled: true,
      stripe_enabled: true,
      payment_providers: [{ provider: 'epay', channels: ['alipay', 'wxpay'] }],
      entitlements: {
        deployment_mode: 'cloud',
        billing_enabled: true,
        plan: proPlan,
        subscription: {
          user_id: 'u-dual',
          plan_id: 'pro',
          status: 'active',
          current_period_start: '2026-11-01T00:00:00Z',
          current_period_end: '2027-11-01T00:00:00Z',
          paid_amount_cents: 5000,
          paid_currency: 'USD',
          monthly_classify_used: 5,
          monthly_classify_reset_at: '2026-12-01T00:00:00Z',
        },
        wallet: {
          user_id: 'u-dual',
          paid_credits: 500,
          bonus_credits: 3000,
          total_credits: 3500,
          updated_at: '2026-11-25T00:00:00Z',
        },
        buckets: [],
        storage_used_bytes: 1024 * 1024,
        storage_quota_bytes: proPlan.storage_quota_bytes,
        ondemand_threshold_bytes: 5 * 1024 * 1024,
        connected_accounts_count: 1,
      },
    };

    const usdExtendedPreview: PlanChangePreview = {
      current_plan_id: 'pro',
      target_plan_id: 'ultra',
      billing_cycle: 'monthly',
      currency: 'USD',
      change_type: 'upgrade',
      base_price_cents: 1200,
      proration_credit_cents: 4500,
      payable_cents: 50,
      remaining_days: 330,
      effective_immediate: true,
      target_plan_days: 113,
    };

    fetchMock.mockImplementation(async (inputUrl, init) => {
      const url = String(inputUrl);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.endsWith('/api/v1/billing/summary')) return jsonResponse(dualSummary);
      if (url.endsWith('/api/v1/billing/plans')) {
        return jsonResponse({ plans: [freePlan, proPlan, ultraPlan] });
      }
      if (url.endsWith('/api/v1/billing/packages')) {
        return jsonResponse({ packages: [starterPack] });
      }
      if (url.includes('/api/v1/billing/ledger')) return jsonResponse({ entries: [] });
      if (url.includes('/api/v1/billing/orders')) return jsonResponse({ orders: [] });
      if (url.endsWith('/api/v1/billing/plan/preview') && method === 'POST') {
        return jsonResponse({ preview: usdExtendedPreview });
      }
      return jsonResponse({});
    });

    render(
      <TestProviders initialEntries={['/billing']}>
        <BillingPage />
      </TestProviders>,
    );

    // Initially renders Domestic CNY pricing when both domestic & Stripe are enabled
    await waitFor(() => {
      expect(screen.getByTestId('billing-currency-switcher')).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Monthly ¥79' })).toBeTruthy();
      expect(screen.getByText('¥14')).toBeTruthy();
    });

    // Switch to International Card (USD $)
    fireEvent.click(screen.getByRole('button', { name: 'International Card (USD $)' }));

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Monthly $12' })).toBeTruthy();
    });
    expect(screen.getByRole('button', { name: 'Yearly $120' })).toBeTruthy();
    expect(screen.getByText('$2')).toBeTruthy();

    // Trigger plan preview in USD mode
    fireEvent.click(screen.getByRole('button', { name: 'Monthly $12' }));

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/billing/plan/preview',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            target_plan_id: 'ultra',
            billing_cycle: 'monthly',
            currency: 'USD',
          }),
        }),
      );
    });

    const previewDialog = await screen.findByRole('dialog', { name: 'Confirm Plan Change' });
    expect(previewDialog).toBeTruthy();
    expect(screen.getByText('$0.50')).toBeTruthy();
    expect(screen.getByText('113 days')).toBeTruthy();
    expect(
      screen.getByText(/Excess value is automatically extended to 113 total days of validity/i),
    ).toBeTruthy();
  });

  it('automatically defaults to USD when Stripe is enabled and no domestic gateway is configured', async () => {
    const stripeOnlySummary: BillingSummaryResponse = {
      deployment_mode: 'cloud',
      billing_enabled: true,
      stripe_enabled: true,
      payment_providers: [],
      entitlements: {
        deployment_mode: 'cloud',
        billing_enabled: true,
        plan: freePlan,
        subscription: {
          user_id: 'u-stripe',
          plan_id: 'free',
          status: 'active',
          current_period_start: '2026-11-01T00:00:00Z',
          monthly_classify_used: 0,
          monthly_classify_reset_at: '2026-12-01T00:00:00Z',
        },
        wallet: {
          user_id: 'u-stripe',
          paid_credits: 0,
          bonus_credits: 100,
          total_credits: 100,
          updated_at: '2026-11-25T00:00:00Z',
        },
        buckets: [],
        storage_used_bytes: 0,
        storage_quota_bytes: freePlan.storage_quota_bytes,
        ondemand_threshold_bytes: 5 * 1024 * 1024,
        connected_accounts_count: 1,
      },
    };

    fetchMock.mockImplementation(async (inputUrl) => {
      const url = String(inputUrl);
      if (url.endsWith('/api/v1/billing/summary')) return jsonResponse(stripeOnlySummary);
      if (url.endsWith('/api/v1/billing/plans')) {
        return jsonResponse({ plans: [freePlan, proPlan] });
      }
      if (url.endsWith('/api/v1/billing/packages')) {
        return jsonResponse({ packages: [starterPack] });
      }
      if (url.includes('/api/v1/billing/ledger')) return jsonResponse({ entries: [] });
      if (url.includes('/api/v1/billing/orders')) return jsonResponse({ orders: [] });
      return jsonResponse({});
    });

    render(
      <TestProviders initialEntries={['/billing']}>
        <BillingPage />
      </TestProviders>,
    );

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Monthly $5' })).toBeTruthy();
    });
    expect(screen.queryByTestId('billing-currency-switcher')).toBeNull();
    expect(screen.getByText('$2')).toBeTruthy();
  });
});

describe('SecuritySettingsPanel pure OIDC Step-Up, session revocation & 2FA recovery codes', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(async () => {
    await setLanguagePreference('en');
    clearStepUpToken();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    toast.clear();
    localStorage.clear();
    clearStepUpToken();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('completes passwordless OIDC Step-Up ({}) on 403 STEP_UP_REQUIRED and replays remote session revocation', async () => {
    const oidcUser: User = {
      id: 'u-oidc-1',
      email: 'sso.user@example.com',
      display_name: 'SSO User',
      role: 'member',
      is_active: true,
      totp_enabled: false,
      has_password: false,
      created_at: '2026-11-20T00:00:00Z',
    };

    let stepUpPayloads: Array<Record<string, unknown>> = [];
    let deleteHeaders: Array<Record<string, string>> = [];
    let revoked = false;

    fetchMock.mockImplementation(async (inputUrl, init) => {
      const url = String(inputUrl);
      const method = (init?.method ?? 'GET').toUpperCase();
      const hdrs = (init?.headers ?? {}) as Record<string, string>;

      if (url.endsWith('/api/v1/security/sessions') && method === 'GET') {
        return jsonResponse({
          sessions: [
            {
              session_id_hash: 'sess-current',
              ip_address: '198.51.100.1',
              last_used_ip: '198.51.100.1',
              user_agent: 'Mozilla/5.0 Chrome/131.0',
              login_method: 'oidc',
              created_at: '2026-11-26T08:00:00Z',
              last_active_at: '2026-11-26T08:01:00Z',
              expires_at: '2026-12-03T08:00:00Z',
              is_current: true,
            },
            ...(revoked
              ? []
              : [
                  {
                    session_id_hash: 'sess-ipad-2',
                    ip_address: '203.0.113.55',
                    last_used_ip: '203.0.113.55',
                    user_agent: 'Mozilla/5.0 (iPad; CPU OS 18_0 like Mac OS X) Safari/605.1',
                    login_method: 'oidc',
                    created_at: '2026-11-25T10:00:00Z',
                    last_active_at: '2026-11-25T12:00:00Z',
                    expires_at: '2026-12-02T10:00:00Z',
                    is_current: false,
                  },
                ]),
          ],
        });
      }

      if (url.endsWith('/api/v1/security/sessions/sess-ipad-2') && method === 'DELETE') {
        deleteHeaders.push(hdrs);
        if (!hdrs['X-Bryfo-Step-Up']) {
          return jsonResponse(
            { code: 'STEP_UP_REQUIRED', error: 'step-up required' },
            403,
          );
        }
        revoked = true;
        return jsonResponse({ ok: true });
      }

      if (url.endsWith('/api/v1/auth/step-up') && method === 'POST') {
        stepUpPayloads.push(JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>);
        return jsonResponse({ token: 'stepup-oidc-tok-1', expires_in: 600 });
      }

      return jsonResponse({});
    });

    const onError = vi.fn();
    render(
      <TestProviders>
        <SecuritySettingsPanel user={oidcUser} onError={onError} />
      </TestProviders>,
    );

    const revokeBtn = await screen.findByRole('button', { name: 'Sign out device' });
    fireEvent.click(revokeBtn);

    // InlineStepUpModal opens for passwordless OIDC user without password input blocking
    const stepUpDialog = await screen.findByRole('dialog', { name: 'Security re-verification' });
    expect(stepUpDialog).toBeTruthy();
    expect(
      screen.getByText(/Signed in via SSO \/ OIDC without a local password/i),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Verify & continue' }));

    await waitFor(() => {
      expect(stepUpPayloads).toEqual([{}]);
      expect(deleteHeaders.length).toBe(2);
      expect(deleteHeaders[1]['X-Bryfo-Step-Up']).toBe('stepup-oidc-tok-1');
    });

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Sign out device' })).toBeNull();
    });
    expect(onError).toHaveBeenLastCalledWith(null);
  });

  it('surfaces SSO re-authentication CTA when pure OIDC Step-Up returns STEP_UP_REAUTH_REQUIRED', async () => {
    const oidcUser: User = {
      id: 'u-oidc-stale',
      email: 'stale.sso@example.com',
      display_name: 'Stale SSO',
      role: 'member',
      is_active: true,
      totp_enabled: false,
      has_password: false,
      created_at: '2026-11-20T00:00:00Z',
    };

    fetchMock.mockImplementation(async (inputUrl, init) => {
      const url = String(inputUrl);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.endsWith('/api/v1/security/sessions')) {
        return jsonResponse({ sessions: [] });
      }
      if (url.endsWith('/api/v1/auth/step-up') && method === 'POST') {
        return jsonResponse(
          { code: 'STEP_UP_REAUTH_REQUIRED', error: 'fresh OIDC login required' },
          403,
        );
      }
      return jsonResponse({});
    });

    render(
      <TestProviders>
        <SecuritySettingsPanel user={oidcUser} onError={vi.fn()} />
      </TestProviders>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Delete Account Permanently' }));
    const deleteDialog = await screen.findByRole('dialog', { name: 'Delete Account Permanently' });
    expect(deleteDialog).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Verify & continue' }));

    const reauthBtn = await screen.findByRole('button', { name: 'Re-authenticate via SSO' });
    expect(reauthBtn).toBeTruthy();
    expect(
      screen.getByText(/older than the 5-minute sensitive action window/i),
    ).toBeTruthy();
  });

  it('acquires Step-Up token before regenerating 2FA recovery codes when totp_enabled is true', async () => {
    const totpUser: User = {
      id: 'u-2fa-1',
      email: 'sec@example.com',
      display_name: 'Sec User',
      role: 'member',
      is_active: true,
      totp_enabled: true,
      has_password: true,
      created_at: '2026-11-20T00:00:00Z',
    };

    let regenCalls = 0;
    fetchMock.mockImplementation(async (inputUrl, init) => {
      const url = String(inputUrl);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.endsWith('/api/v1/security/sessions')) return jsonResponse({ sessions: [] });
      if (url.endsWith('/api/v1/auth/totp/recovery-codes') && method === 'POST') {
        regenCalls += 1;
        if (regenCalls === 1) {
          return jsonResponse({ code: 'STEP_UP_REQUIRED', error: 'step-up required' }, 403);
        }
        return jsonResponse({
          recovery_codes: ['AAAA-1111', 'BBBB-2222'],
        });
      }
      if (url.endsWith('/api/v1/auth/step-up') && method === 'POST') {
        return jsonResponse({ token: 'stepup-2fa-tok', expires_in: 600 });
      }
      return jsonResponse({});
    });

    render(
      <TestProviders>
        <SecuritySettingsPanel user={totpUser} onError={vi.fn()} />
      </TestProviders>,
    );

    fireEvent.click(screen.getByRole('button', { name: /Regenerate 10 Recovery Codes/i }));
    const pwdInputs = await screen.findAllByPlaceholderText('Enter current password');
    const pwdInput = pwdInputs[pwdInputs.length - 1];
    fireEvent.change(pwdInput, { target: { value: 'MyStrongPass123' } });
    fireEvent.click(screen.getByRole('button', { name: 'Regenerate' }));

    // Step-Up modal opens and enforces 2FA code when totp_enabled === true
    const stepUpDialog = await screen.findByRole('dialog', { name: 'Security re-verification' });
    expect(stepUpDialog).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Verify & continue' }));
    expect(
      await screen.findByText(/2FA is enabled\. Please enter your 6-digit authenticator code/i),
    ).toBeTruthy();

    const codeInput = screen.getByPlaceholderText('6-digit code or recovery code');
    fireEvent.change(codeInput, { target: { value: '654321' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify & continue' }));

    await waitFor(() => {
      expect(regenCalls).toBe(2);
      expect(screen.getByText('AAAA-1111')).toBeTruthy();
      expect(screen.getByText('BBBB-2222')).toBeTruthy();
    });
  });
});

describe('Push locale sync, PWA offline banner avoidance & complete audit action i18n', () => {
  afterEach(() => {
    cleanup();
    webBuildMonitor.resetForTest();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('sends active locale and browser timezone when saving Web Push preferences', async () => {
    await setLanguagePreference('en');
    let savedBody: Record<string, unknown> | null = null;
    const fetchMock = vi.fn(async (inputUrl: RequestInfo | URL, init?: RequestInit) => {
      const url = String(inputUrl);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.endsWith('/api/v1/push/preferences') && method === 'GET') {
        return jsonResponse({
          preferences: {
            enabled: true,
            primary_only: false,
            hide_preview: false,
            quiet_hours_start: '',
            quiet_hours_end: '',
            timezone: 'Asia/Shanghai',
            locale: '',
            disabled_account_ids: [],
          },
        });
      }
      if (url.endsWith('/api/v1/push/preferences') && method === 'PUT') {
        savedBody = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        return jsonResponse({ preferences: savedBody });
      }
      if (url.endsWith('/api/v1/aliases/provider')) {
        return jsonResponse({ configured: false, has_api_key: false });
      }
      return jsonResponse({});
    });
    vi.stubGlobal('fetch', fetchMock);

    render(
      <TestProviders>
        <AccountsSettingsPanel
          accounts={[]}
          onError={vi.fn()}
          onAddAccount={vi.fn()}
          onCloseModal={vi.fn()}
          onChanged={vi.fn()}
        />
      </TestProviders>,
    );

    const saveBtn = await screen.findByRole('button', { name: 'Save Push Preferences' });
    fireEvent.click(saveBtn);

    await waitFor(() => {
      expect(savedBody).not.toBeNull();
      expect(savedBody?.locale).toBe('en');
      expect(savedBody?.primary_only).toBe(false);
      expect(typeof savedBody?.timezone).toBe('string');
    });
  });

  it('shifts PwaUpdatePrompt bottom offset from bottom-4 to bottom-16 while offline', async () => {
    await setLanguagePreference('en');
    document.querySelector('meta[name="bryfo-build"]')?.remove();
    const meta = document.createElement('meta');
    meta.setAttribute('name', 'bryfo-build');
    meta.setAttribute('content', '1111111111111111');
    document.head.appendChild(meta);

    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      jsonResponse({ build: '1111111111111111', since: 1000 }),
    );

    render(
      <TestProviders>
        <PwaUpdatePrompt onReload={vi.fn()} />
      </TestProviders>,
    );

    webBuildMonitor.observeTarget('2222222222222222', 2000);
    const prompt = await screen.findByTestId('pwa-update-prompt');
    expect(prompt.className).toContain('bottom-4');
    expect(prompt.getAttribute('data-online')).toBe('true');

    window.dispatchEvent(new Event('offline'));
    await waitFor(() => {
      expect(prompt.className).toContain('bottom-16');
      expect(prompt.getAttribute('data-online')).toBe('false');
    });

    window.dispatchEvent(new Event('online'));
    await waitFor(() => {
      expect(prompt.className).toContain('bottom-4');
      expect(prompt.getAttribute('data-online')).toBe('true');
    });

    meta.remove();
  });

  it('provides complete zh-CN and en translations for all 25+ standard backend audit action codes', () => {
    const requiredCodes = [
      'auth.login',
      'auth.login_failed',
      'auth.logout',
      'auth.step_up',
      'auth.step_up.failed',
      'auth.totp.enable',
      'auth.totp.disable',
      'auth.totp.recovery_regen',
      'auth.totp.recovery_regenerated',
      'auth.totp.recovery_used',
      'auth.password.change',
      'auth.password.reset',
      'account.delete',
      'account.export',
      'mcp.token.create',
      'mcp.token.revoke',
      'mcp.pending.approve',
      'mcp.pending.reject',
      'admin.user.create',
      'admin.user.delete',
      'admin.user.verify_email',
      'admin.user.totp_disable',
      'admin.blocklist.add',
      'admin.blocklist.remove',
      'security.blocklist.hit',
    ];

    const zhMap = settingsZh.usersAudit.auditActions as Record<string, string>;
    const enMap = settingsEn.usersAudit.auditActions as Record<string, string>;

    for (const code of requiredCodes) {
      const key = code.replace(/\./g, '_');
      expect(zhMap[key], `missing zh-CN translation for ${code}`).toBeTruthy();
      expect(enMap[key], `missing en translation for ${code}`).toBeTruthy();
    }
  });
});
