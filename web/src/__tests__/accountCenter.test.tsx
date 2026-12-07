import { useState, type ReactNode } from 'react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';
import { I18nextProvider } from 'react-i18next';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Toast } from '@heroui/react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SettingsModal } from '@/components/SettingsModal';
import { AccountRoutes } from '@/features/account/AccountRoutes';
import type { User } from '@/lib/api/types';
import { ThemeProvider } from '@/lib/theme';
import type { BillingSummaryResponse } from '@/shared/api/commercial';
import { i18n, setLanguagePreference } from '@/shared/i18n';

MotionGlobalConfig.skipAnimations = true;

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  });
}

function LocationProbe() {
  const loc = useLocation();
  return <div data-testid="current-path">{`${loc.pathname}${loc.search}`}</div>;
}

function TestProviders({
  children,
  initialEntries = ['/account'],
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
              <LocationProbe />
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

const sampleUser: User = {
  id: 'u-1',
  email: 'alex@example.com',
  display_name: 'Alex',
  role: 'member',
  is_active: true,
  totp_enabled: true,
  has_password: true,
  has_oidc: false,
  created_at: '2026-11-01T00:00:00Z',
};

const cloudEntitlements: NonNullable<BillingSummaryResponse['entitlements']> = {
  deployment_mode: 'cloud',
  billing_enabled: true,
  in_grace_period: false,
  connected_accounts_count: 2,
  storage_used_bytes: 256 * 1024 * 1024,
  storage_quota_bytes: 1024 * 1024 * 1024,
  ondemand_threshold_bytes: 2 * 1024 * 1024,
  wallet: {
    user_id: 'u-1',
    paid_credits: 1200,
    bonus_credits: 300,
    total_credits: 1500,
    updated_at: '2026-12-07T00:00:00Z',
  },
  buckets: [],
  subscription: {
    user_id: 'u-1',
    plan_id: 'pro',
    status: 'active',
    current_period_start: '2026-12-01T00:00:00Z',
    current_period_end: '2026-12-31T00:00:00Z',
    monthly_classify_used: 45,
    monthly_classify_reset_at: '2027-01-01T00:00:00Z',
  },
  plan: {
    id: 'pro',
    name: 'Pro',
    description: 'Pro tier',
    monthly_price_cents: 2900,
    yearly_price_cents: 29000,
    max_mail_accounts: 10,
    storage_quota_bytes: 1024 * 1024 * 1024,
    monthly_bonus_credits: 3000,
    monthly_free_classifications: 2000,
    allow_byok: true,
    allow_mcp: true,
    allow_personal_privacy: true,
    history_backfill_limit: 5000,
    is_active: true,
    sort_order: 2,
  },
};

const cloudSummary: BillingSummaryResponse = {
  billing_enabled: true,
  stripe_enabled: true,
  payment_providers: [],
  entitlements: cloudEntitlements,
};

const selfHostedSummary: BillingSummaryResponse = {
  ...cloudSummary,
  billing_enabled: false,
  stripe_enabled: false,
  entitlements: {
    ...cloudEntitlements,
    deployment_mode: 'self_hosted',
    billing_enabled: false,
    storage_quota_bytes: 0,
  },
};

describe('Dedicated /account Personal Center & SettingsModal streamlining', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(async () => {
    vi.stubGlobal('fetch', fetchMock);
    await setLanguagePreference('en');
  });

  afterEach(async () => {
    cleanup();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
    await setLanguagePreference('en');
  });

  it('renders two-column Account Center overview in cloud mode and updates display_name via PATCH /auth/profile', async () => {
    let currentUser = { ...sampleUser };
    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/auth/me')) return jsonResponse({ user: currentUser });
      if (url.endsWith('/api/v1/auth/profile') && method === 'PATCH') {
        const body = JSON.parse(String(init?.body || '{}')) as { display_name?: string };
        currentUser = { ...currentUser, display_name: body.display_name ?? '' };
        return jsonResponse({ user: currentUser });
      }
      if (url.endsWith('/api/v1/billing/summary')) return jsonResponse(cloudSummary);
      if (url.endsWith('/api/v1/billing/plans')) return jsonResponse({ plans: [cloudEntitlements.plan] });
      if (url.endsWith('/api/v1/billing/packages')) return jsonResponse({ packages: [] });
      if (url.includes('/api/v1/billing/orders')) return jsonResponse({ orders: [] });
      if (url.includes('/api/v1/billing/ledger')) return jsonResponse({ entries: [] });
      if (url.endsWith('/api/v1/accounts')) return jsonResponse({ accounts: [] });
      if (url.endsWith('/api/v1/security/sessions')) {
        return jsonResponse({
          sessions: [
            {
              session_id_hash: 'h1',
              user_id: 'u-1',
              ip_address: '198.51.100.10',
              last_used_ip: '198.51.100.10',
              user_agent: 'Mozilla/5.0 Chrome/135.0',
              login_method: 'password',
              created_at: '2026-12-07T00:00:00Z',
              last_active_at: '2026-12-07T01:00:00Z',
              expires_at: '2026-12-14T00:00:00Z',
              is_current: true,
            },
          ],
        });
      }
      if (url.endsWith('/api/v1/mcp/tokens')) return jsonResponse({ tokens: [] });
      return jsonResponse({});
    });

    render(
      <TestProviders initialEntries={['/account']}>
        <Routes>
          <Route path="/account/*" element={<AccountRoutes />} />
        </Routes>
      </TestProviders>,
    );

    expect(await screen.findByRole('heading', { name: 'Welcome back, Alex' })).toBeTruthy();
    expect(screen.getByText('2 connected, limit 10')).toBeTruthy();
    expect(screen.getByRole('link', { name: /Plans & Credits/i })).toBeTruthy();
    expect(screen.getByRole('link', { name: /Orders & Ledger/i })).toBeTruthy();

    // Navigate to Profile & Security and update display name
    fireEvent.click(screen.getByRole('link', { name: /Profile & Security/i }));
    expect(await screen.findByRole('heading', { name: 'Profile & Sign-In Security' })).toBeTruthy();
    expect(screen.getByText('Single Sign-On (SSO)')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
    const input = screen.getByPlaceholderText('Your name');
    fireEvent.change(input, { target: { value: 'Alex Chen' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => {
      expect(screen.getAllByText('Alex Chen').length).toBeGreaterThan(0);
    });
  });

  it('hides commercial subscription/orders tabs in self_hosted mode while keeping Data Sovereignty & dual-impact checklist accessible', async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (url.endsWith('/api/v1/auth/me')) return jsonResponse({ user: sampleUser });
      if (url.endsWith('/api/v1/billing/summary')) return jsonResponse(selfHostedSummary);
      if (url.endsWith('/api/v1/accounts')) return jsonResponse({ accounts: [] });
      if (url.endsWith('/api/v1/security/sessions')) return jsonResponse({ sessions: [] });
      if (url.endsWith('/api/v1/mcp/tokens')) return jsonResponse({ tokens: [] });
      if (url.endsWith('/api/v1/privacy/my-config')) {
        return jsonResponse({
          config: { enabled: false, mode: '', allowlist: [], custom_rules: [] },
          allow_personal_privacy: true,
        });
      }
      return jsonResponse({});
    });

    render(
      <TestProviders initialEntries={['/account/data']}>
        <Routes>
          <Route path="/account/*" element={<AccountRoutes />} />
        </Routes>
      </TestProviders>,
    );

    expect(await screen.findByRole('heading', { name: 'Privacy & Data Sovereignty' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: /Plans & Credits/i })).toBeNull();
    expect(screen.queryByRole('link', { name: /Orders & Ledger/i })).toBeNull();

    // Dual-column reassurance checklist ("Permanently erased from Bryfo" vs "Completely unaffected")
    expect(screen.getByText('Permanently erased from Bryfo')).toBeTruthy();
    expect(screen.getByText('Completely unaffected')).toBeTruthy();
  });

  it('streamlines SettingsModal to 7 mail/AI workspace tabs and redirects legacy security tab to /account/profile', async () => {
    fetchMock.mockImplementation(async () => jsonResponse({ billing_enabled: true }));
    const onOpenChange = vi.fn();

    const { rerender } = render(
      <TestProviders initialEntries={['/mail']}>
        <SettingsModal
          isOpen
          user={sampleUser}
          accounts={[]}
          labels={[]}
          initialTab="accounts"
          onOpenChange={onOpenChange}
          onAddAccount={() => {}}
          onOpenDraft={() => {}}
          onChanged={() => {}}
        />
      </TestProviders>,
    );

    const tabs = await screen.findAllByRole('tab');
    expect(tabs).toHaveLength(7);
    expect(screen.getByText('Account Center')).toBeTruthy();

    rerender(
      <TestProviders initialEntries={['/mail']}>
        <SettingsModal
          isOpen
          user={sampleUser}
          accounts={[]}
          labels={[]}
          initialTab="security"
          onOpenChange={onOpenChange}
          onAddAccount={() => {}}
          onOpenDraft={() => {}}
          onChanged={() => {}}
        />
      </TestProviders>,
    );

    await waitFor(() => {
      expect(onOpenChange).toHaveBeenCalledWith(false);
      expect(screen.getByTestId('current-path').textContent).toBe('/account/profile');
    });
  });
});
