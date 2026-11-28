import { useState, type ReactNode } from 'react';
import { MemoryRouter } from 'react-router';
import { I18nextProvider } from 'react-i18next';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { toast } from '@heroui/react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AddressChipInput } from '@/components/AddressChipInput';
import { AISidebar } from '@/components/AISidebar';
import { AuthPage } from '@/components/AuthPage';
import { CalendarInviteCard } from '@/components/CalendarInviteCard';
import { OnboardingCard } from '@/components/OnboardingCard';
import { SecuritySettingsPanel } from '@/components/settings/SecuritySettingsPanel';
import { SystemHealthPanel } from '@/features/admin/components/SystemHealthPanel';
import { BillingPage } from '@/features/billing/BillingPage';
import type { CalendarEventMeta, Contact, User } from '@/lib/api/types';
import { ThemeProvider } from '@/lib/theme';
import {
  formatCurrencyAmount,
  type BillingSummaryResponse,
  type CreditLedgerEntry,
  type CreditPackage,
  type PaymentOrder,
  type Plan,
  type PlanChangePreview,
} from '@/shared/api/commercial';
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
            <LazyMotion features={domMax}>{children}</LazyMotion>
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

function ControlledAddressChipInput({
  initial = [],
  onValueChange,
}: {
  initial?: string[];
  onValueChange?: (next: string[]) => void;
}) {
  const [value, setValue] = useState<string[]>(initial);
  return (
    <AddressChipInput
      id="test-address-chip-input"
      name="to"
      label="To"
      placeholder="Enter recipients"
      value={value}
      onChange={(next) => {
        setValue(next);
        onValueChange?.(next);
      }}
    />
  );
}

describe('AddressChipInput', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(async () => {
    await setLanguagePreference('en');
    fetchMock.mockImplementation(async () => jsonResponse({ contacts: [] }));
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    toast.clear();
    localStorage.clear();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('commits addresses on Enter, splits comma/semicolon input, and removes via button and Backspace', () => {
    const onValueChange = vi.fn();
    render(
      <TestProviders>
        <ControlledAddressChipInput onValueChange={onValueChange} />
      </TestProviders>,
    );

    const input = screen.getByRole('combobox', { name: 'To' }) as HTMLInputElement;

    fireEvent.change(input, { target: { value: 'alice@example.com' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onValueChange).toHaveBeenLastCalledWith(['alice@example.com']);
    expect(screen.getByText('alice@example.com')).toBeTruthy();
    expect(input.value).toBe('');

    fireEvent.change(input, { target: { value: 'bob@example.com, carol@example.org; ' } });
    expect(onValueChange).toHaveBeenLastCalledWith([
      'alice@example.com',
      'bob@example.com',
      'carol@example.org',
    ]);
    expect(screen.getByText('bob@example.com')).toBeTruthy();
    expect(screen.getByText('carol@example.org')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Remove bob@example.com' }));
    expect(onValueChange).toHaveBeenLastCalledWith(['alice@example.com', 'carol@example.org']);
    expect(screen.queryByText('bob@example.com')).toBeNull();

    fireEvent.keyDown(input, { key: 'Backspace' });
    expect(onValueChange).toHaveBeenLastCalledWith(['alice@example.com']);
    expect(screen.queryByText('carol@example.org')).toBeNull();
  });

  it('splits and deduplicates pasted multi-address lists including display names', () => {
    const onValueChange = vi.fn();
    render(
      <TestProviders>
        <ControlledAddressChipInput initial={['alice@example.com']} onValueChange={onValueChange} />
      </TestProviders>,
    );

    const input = screen.getByRole('combobox', { name: 'To' });
    const pasted = '"Bob Builder" <bob@example.com>, carol@example.org；ALICE@example.com';

    fireEvent.paste(input, {
      clipboardData: {
        getData: (type: string) => (type === 'text/plain' ? pasted : ''),
      },
    });

    expect(onValueChange).toHaveBeenLastCalledWith([
      'alice@example.com',
      '"Bob Builder" <bob@example.com>',
      'carol@example.org',
    ]);
    expect(screen.getByText('Bob Builder')).toBeTruthy();
    expect(screen.getByText('carol@example.org')).toBeTruthy();
  });

  it('debounces contact autocomplete fetches to /api/v1/contacts and selects suggestions', async () => {
    const sampleContact: Contact = {
      id: 'ct-1',
      email: 'alice@example.com',
      display_name: 'Alice Wonder',
      interaction_count: 7,
      last_contacted_at: '2026-11-20T00:00:00Z',
      notes: '',
      created_at: '2026-11-01T00:00:00Z',
      updated_at: '2026-11-20T00:00:00Z',
    };

    fetchMock.mockImplementation(async (inputUrl) => {
      const url = String(inputUrl);
      if (url.includes('q=ali')) {
        return jsonResponse({ contacts: [sampleContact] });
      }
      return jsonResponse({ contacts: [] });
    });

    const onValueChange = vi.fn();
    render(
      <TestProviders>
        <ControlledAddressChipInput onValueChange={onValueChange} />
      </TestProviders>,
    );

    const input = screen.getByRole('combobox', { name: 'To' });
    fireEvent.focus(input);
    fireEvent.change(input, { target: { value: 'ali' } });

    // Debounce (180ms) prevents immediate query on keystroke
    const immediateQueryHits = fetchMock.mock.calls.filter(([u]) => String(u).includes('q=ali'));
    expect(immediateQueryHits.length).toBe(0);

    await waitFor(() => {
      const calls = fetchMock.mock.calls.map(([u]) => String(u));
      expect(calls.some((u) => u.includes('/api/v1/contacts?q=ali&limit=8'))).toBe(true);
    });

    const listbox = await screen.findByRole('listbox', { name: 'Contact suggestions' });
    expect(listbox).toBeTruthy();
    expect(screen.getByText('Alice Wonder')).toBeTruthy();
    expect(screen.getByText('7x')).toBeTruthy();

    const suggestionItem =
      screen.queryByRole('option', { name: /Alice Wonder/ }) ??
      screen.getByRole('button', { name: /Alice Wonder/ });
    fireEvent.mouseDown(suggestionItem);
    expect(onValueChange).toHaveBeenLastCalledWith(['Alice Wonder <alice@example.com>']);
  });
});

describe('CalendarInviteCard', () => {
  const fetchMock = vi.fn<typeof fetch>();

  const baseEvent: CalendarEventMeta = {
    uid: 'evt-q4-arch',
    method: 'REQUEST',
    summary: 'Q4 Architecture Review',
    description: 'Agenda: API hardening and privacy filters.',
    location: 'Room 402 / Meet',
    start_at: '2026-12-01T14:00:00Z',
    end_at: '2026-12-01T15:00:00Z',
    organizer: 'alice@example.com',
    organizer_cn: 'Alice Organiser',
    attendees: [
      { name: 'Bob Attendee', email: 'bob@example.com', status: 'NEEDS-ACTION' },
      { name: 'Alice Organiser', email: 'alice@example.com', status: 'ACCEPTED' },
    ],
  };

  beforeEach(async () => {
    await setLanguagePreference('en');
    fetchMock.mockImplementation(async (_url, init) => {
      const parsed = JSON.parse(String(init?.body ?? '{}')) as { status?: string };
      return jsonResponse({ ok: true, status: parsed.status ?? 'ACCEPTED' });
    });
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    toast.clear();
    localStorage.clear();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('renders event metadata and submits Accept, Tentative, and Decline RSVPs', async () => {
    const onRsvpUpdated = vi.fn();
    render(
      <TestProviders>
        <CalendarInviteCard
          messageId="msg-cal-1"
          event={baseEvent}
          currentUserEmail="bob@example.com"
          onRsvpUpdated={onRsvpUpdated}
        />
      </TestProviders>,
    );

    expect(screen.getByText('Calendar Invitation')).toBeTruthy();
    expect(screen.getByText('Q4 Architecture Review')).toBeTruthy();
    expect(screen.getByText(/2026/)).toBeTruthy();
    expect(screen.getByText(/–/)).toBeTruthy();
    expect(screen.getByText('Room 402 / Meet')).toBeTruthy();
    expect(screen.getByText('Alice Organiser <alice@example.com>')).toBeTruthy();
    expect(screen.getByText('Agenda: API hardening and privacy filters.')).toBeTruthy();
    expect(screen.getByText('Attendees (2)')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Accept' }));
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/messages/msg-cal-1/rsvp',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ status: 'ACCEPTED' }),
        }),
      );
      expect(onRsvpUpdated).toHaveBeenCalledWith('ACCEPTED');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Maybe' }));
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/messages/msg-cal-1/rsvp',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ status: 'TENTATIVE' }),
        }),
      );
      expect(onRsvpUpdated).toHaveBeenCalledWith('TENTATIVE');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Decline' }));
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/messages/msg-cal-1/rsvp',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ status: 'DECLINED' }),
        }),
      );
      expect(onRsvpUpdated).toHaveBeenCalledWith('DECLINED');
    });
  });

  it('shows Cancelled badge and omits RSVP action buttons when cancelled', () => {
    render(
      <TestProviders>
        <CalendarInviteCard
          messageId="msg-cal-cancel"
          event={{ ...baseEvent, method: 'CANCEL', status: 'CANCELLED' }}
        />
      </TestProviders>,
    );

    expect(screen.getByText('Cancelled')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Accept' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Maybe' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Decline' })).toBeNull();
  });
});

describe('OnboardingCard', () => {
  beforeEach(async () => {
    await setLanguagePreference('en');
    localStorage.clear();
  });

  afterEach(() => {
    cleanup();
    localStorage.clear();
  });

  it('renders 3-step checklist, fires callbacks, and tracks completion state', () => {
    const onConnect = vi.fn();
    const onSettings = vi.fn();
    const onCommand = vi.fn();

    const { rerender } = render(
      <TestProviders>
        <OnboardingCard
          hasConnectedAccount={false}
          onConnectAccount={onConnect}
          onOpenSettings={onSettings}
          onOpenCommand={onCommand}
        />
      </TestProviders>,
    );

    expect(screen.getByText('Welcome to Bryfo')).toBeTruthy();
    expect(screen.getByText('0 / 3 completed')).toBeTruthy();
    expect(screen.getByText('1. Connect your first mailbox')).toBeTruthy();
    expect(screen.getByText('2. Configure AI & privacy shield')).toBeTruthy();
    expect(screen.getByText('3. Learn keyboard shortcuts')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Connect mailbox' }));
    expect(onConnect).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: 'Open settings' }));
    expect(onSettings).toHaveBeenCalledTimes(1);
    expect(screen.getByText('1 / 3 completed')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Command palette' }));
    expect(onCommand).toHaveBeenCalledTimes(1);
    expect(screen.getByText('2 / 3 completed')).toBeTruthy();

    // Toggle manual step off and back on
    const doneButtons = screen.getAllByRole('button', { name: 'Done' });
    expect(doneButtons.length).toBe(2);
    fireEvent.click(doneButtons[0]);
    expect(screen.getByText('1 / 3 completed')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Mark done' }));
    expect(screen.getByText('2 / 3 completed')).toBeTruthy();

    // Mark step 1 connected via prop
    rerender(
      <TestProviders>
        <OnboardingCard
          hasConnectedAccount={true}
          onConnectAccount={onConnect}
          onOpenSettings={onSettings}
          onOpenCommand={onCommand}
        />
      </TestProviders>,
    );

    expect(screen.getByText('Connected')).toBeTruthy();
    expect(screen.getByText('3 / 3 completed')).toBeTruthy();
  });
});

describe('AuthPage ToS consent', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(async () => {
    await setLanguagePreference('en');
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    toast.clear();
    localStorage.clear();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('requires ToS checkbox in register mode and blocks submission until checked', async () => {
    const createdUser: User = {
      id: 'u-reg-1',
      email: 'newuser@example.com',
      display_name: 'New User',
      role: 'member',
      is_active: true,
      totp_enabled: false,
      created_at: '2026-11-25T00:00:00Z',
    };

    fetchMock.mockImplementation(async (inputUrl) => {
      const url = String(inputUrl);
      if (url.endsWith('/api/v1/auth/providers')) {
        return jsonResponse({
          password_enabled: true,
          oidc_enabled: false,
          oidc_provider_name: '',
          open_registration: false,
          require_email_verify: false,
          system_smtp_configured: false,
        });
      }
      if (url.endsWith('/api/v1/auth/register')) {
        return jsonResponse({ user: createdUser });
      }
      return jsonResponse({});
    });

    const onSuccess = vi.fn();
    const { container } = render(
      <TestProviders>
        <AuthPage onSuccess={onSuccess} />
      </TestProviders>,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'Sign up' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Create account' })).toBeTruthy();
    });

    const tosCheckbox = screen.getByRole('checkbox') as HTMLInputElement;
    expect(tosCheckbox.checked).toBe(false);
    expect(tosCheckbox.getAttribute('aria-required') === 'true' || tosCheckbox.required).toBe(true);
    expect(
      screen.getByText('I have read and agree to the Terms of Service and Privacy Policy (v2026-11)'),
    ).toBeTruthy();

    const emailInput = container.querySelector('input[name="email"]') as HTMLInputElement;
    const nameInput = container.querySelector('input[name="display_name"]') as HTMLInputElement;
    const passwordInput = container.querySelector('input[name="password"]') as HTMLInputElement;
    const inviteInput = container.querySelector('input[name="invite_code"]') as HTMLInputElement;
    const form = container.querySelector('form') as HTMLFormElement;

    fireEvent.change(emailInput, { target: { value: 'newuser@example.com' } });
    fireEvent.change(nameInput, { target: { value: 'New User' } });
    fireEvent.change(passwordInput, { target: { value: 'password123' } });
    fireEvent.change(inviteInput, { target: { value: 'INV-DEMO-1' } });

    // Submit without accepting ToS -> blocked client-side
    fireEvent.submit(form);

    await waitFor(() => {
      expect(
        screen.getByText('Please accept the Terms of Service and Privacy Policy to continue'),
      ).toBeTruthy();
    });
    expect(
      fetchMock.mock.calls.some(([u]) => String(u).endsWith('/api/v1/auth/register')),
    ).toBe(false);
    expect(onSuccess).not.toHaveBeenCalled();

    // Check ToS and resubmit -> succeeds
    fireEvent.click(tosCheckbox);
    expect(tosCheckbox.checked).toBe(true);
    fireEvent.submit(form);

    await waitFor(() => {
      expect(onSuccess).toHaveBeenCalledWith(createdUser);
    });

    const registerCall = fetchMock.mock.calls.find(([u]) =>
      String(u).endsWith('/api/v1/auth/register'),
    );
    expect(registerCall).toBeTruthy();
    const sentPayload = JSON.parse(String(registerCall?.[1]?.body ?? '{}')) as {
      tos_accepted?: boolean;
      tos_version?: string;
    };
    expect(sentPayload.tos_accepted).toBe(true);
    expect(sentPayload.tos_version).toBe('2026-11');
  });
});

describe('BillingPage', () => {
  const fetchMock = vi.fn<typeof fetch>();

  const freePlan: Plan = {
    id: 'free',
    name: 'Free',
    description: 'Starter plan',
    monthly_price_cents: 0,
    yearly_price_cents: 0,
    max_mail_accounts: 1,
    storage_quota_bytes: 100 * 1024 * 1024,
    monthly_bonus_credits: 50,
    monthly_free_classifications: 100,
    allow_byok: false,
    allow_mcp: false,
    allow_personal_privacy: false,
    history_backfill_limit: 200,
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
    max_mail_accounts: 5,
    storage_quota_bytes: 1024 * 1024 * 1024,
    monthly_bonus_credits: 1000,
    monthly_free_classifications: 5000,
    allow_byok: true,
    allow_mcp: true,
    allow_personal_privacy: true,
    history_backfill_limit: 5000,
    is_active: true,
    sort_order: 2,
  };

  const maxPlan: Plan = {
    id: 'max',
    name: 'Max',
    description: 'Unlimited power plan',
    monthly_price_cents: 9900,
    yearly_price_cents: 99000,
    monthly_usd_cents: 1500,
    yearly_usd_cents: 15000,
    max_mail_accounts: 20,
    storage_quota_bytes: 10 * 1024 * 1024 * 1024,
    monthly_bonus_credits: 5000,
    monthly_free_classifications: 50000,
    allow_byok: true,
    allow_mcp: true,
    allow_personal_privacy: true,
    history_backfill_limit: 50000,
    is_active: true,
    sort_order: 3,
  };

  const summaryPayload: BillingSummaryResponse = {
    deployment_mode: 'cloud',
    billing_enabled: true,
    stripe_enabled: true,
    payment_providers: [{ provider: 'epay', channels: ['alipay', 'wxpay'] }],
    entitlements: {
      deployment_mode: 'cloud',
      billing_enabled: true,
      in_grace_period: true,
      plan: proPlan,
      subscription: {
        user_id: 'u-1',
        plan_id: 'pro',
        status: 'grace_period',
        current_period_start: '2026-11-01T00:00:00Z',
        current_period_end: '2026-12-01T00:00:00Z',
        scheduled_plan_id: 'free',
        grace_period_end: '2026-12-05T00:00:00Z',
        monthly_classify_used: 42,
        monthly_classify_reset_at: '2026-12-01T00:00:00Z',
      },
      wallet: {
        user_id: 'u-1',
        paid_credits: 800,
        bonus_credits: 200,
        total_credits: 1000,
        updated_at: '2026-11-25T00:00:00Z',
      },
      buckets: [
        {
          id: 'bkt-1',
          remaining_credits: 200,
          expires_at: '2026-12-01T00:00:00Z',
          source: 'monthly',
        },
      ],
      storage_used_bytes: 2 * 1024 * 1024,
      storage_quota_bytes: 1024 * 1024 * 1024,
      ondemand_threshold_bytes: 5 * 1024 * 1024,
      connected_accounts_count: 1,
    },
  };

  const creditPackage: CreditPackage = {
    id: 'pack-1000',
    name: '1,000 Credits Pack',
    description: 'Never expires',
    price_cents: 1900,
    usd_price_cents: 300,
    credits_amount: 1000,
    bonus_credits: 100,
    is_active: true,
    sort_order: 1,
  };

  const paidOrder: PaymentOrder = {
    id: 'ord-1',
    order_no: 'ORD-20261125-001',
    invoice_no: 'INV-2026-0001',
    user_id: 'u-1',
    provider: 'stripe',
    channel: 'card',
    product_type: 'plan_monthly',
    product_id: 'pro',
    amount_cents: 1400,
    proration_credit_cents: 1500,
    credits_granted: 0,
    plan_days: 30,
    status: 'paid',
    paid_at: '2026-11-25T10:00:00Z',
    expires_at: '2026-11-25T11:00:00Z',
    created_at: '2026-11-25T09:58:00Z',
  };

  const pendingOrder: PaymentOrder = {
    id: 'ord-2',
    order_no: 'ORD-20261125-002',
    user_id: 'u-1',
    provider: 'epay',
    channel: 'alipay',
    product_type: 'credits_pack',
    product_id: 'pack-1000',
    amount_cents: 1900,
    credits_granted: 1000,
    plan_days: 0,
    status: 'pending',
    expires_at: '2026-11-25T12:00:00Z',
    created_at: '2026-11-25T11:00:00Z',
  };

  const ledgerEntry: CreditLedgerEntry = {
    id: 'led-1',
    user_id: 'u-1',
    delta_credits: 1000,
    balance_after: 1000,
    pool: 'paid',
    reason: 'topup',
    ref_id: 'ORD-20261125-001',
    idempotency_key: 'idem-1',
    created_at: '2026-11-25T10:00:00Z',
  };

  const upgradePreview: PlanChangePreview = {
    current_plan_id: 'pro',
    target_plan_id: 'max',
    billing_cycle: 'monthly',
    change_type: 'upgrade',
    base_price_cents: 9900,
    proration_credit_cents: 1500,
    payable_cents: 8400,
    remaining_days: 15,
    effective_at: '2026-11-25T12:00:00Z',
    effective_immediate: true,
    target_plan_days: 30,
  };

  beforeEach(async () => {
    await setLanguagePreference('en');
    fetchMock.mockImplementation(async (inputUrl, init) => {
      const url = String(inputUrl);
      const method = (init?.method ?? 'GET').toUpperCase();

      if (url.endsWith('/api/v1/billing/summary')) {
        return jsonResponse(summaryPayload);
      }
      if (url.endsWith('/api/v1/billing/plans')) {
        return jsonResponse({ plans: [freePlan, proPlan, maxPlan] });
      }
      if (url.endsWith('/api/v1/billing/packages')) {
        return jsonResponse({ packages: [creditPackage] });
      }
      if (url.includes('/api/v1/billing/ledger')) {
        return jsonResponse({ entries: [ledgerEntry] });
      }
      if (url.includes('/api/v1/billing/orders?')) {
        return jsonResponse({ orders: [paidOrder, pendingOrder] });
      }
      if (url.endsWith('/api/v1/billing/plan/preview') && method === 'POST') {
        return jsonResponse({ preview: upgradePreview });
      }
      if (url.endsWith('/api/v1/billing/plan/downgrade') && method === 'DELETE') {
        return jsonResponse({
          subscription: {
            ...summaryPayload.entitlements!.subscription,
            scheduled_plan_id: '',
          },
        });
      }
      if (url.endsWith('/api/v1/billing/stripe/portal') && method === 'POST') {
        return jsonResponse({ session_id: 'bps_test_1', url: '' });
      }
      if (url.endsWith('/api/v1/billing/stripe/checkout') && method === 'POST') {
        return jsonResponse({ session_id: 'cs_test_1', url: '' });
      }
      return jsonResponse({});
    });
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    toast.clear();
    localStorage.clear();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('renders grace period banner, scheduled downgrade cancel, proration preview, Stripe CTAs, and order receipts', async () => {
    render(
      <TestProviders initialEntries={['/billing']}>
        <BillingPage />
      </TestProviders>,
    );

    // 1. Grace period warning banner
    await waitFor(() => {
      expect(screen.getByText('Subscription in Read-Only Grace Period')).toBeTruthy();
    });
    expect(screen.getByText(/Grace period ends:/)).toBeTruthy();

    // 2. Scheduled downgrade banner and cancel CTA
    expect(screen.getByText('Scheduled Plan Change')).toBeTruthy();
    const cancelDowngradeBtn = screen.getByRole('button', {
      name: 'Cancel Scheduled Downgrade',
    });
    fireEvent.click(cancelDowngradeBtn);
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/billing/plan/downgrade',
        expect.objectContaining({ method: 'DELETE' }),
      );
    });

    // 3. Stripe buttons when stripe_enabled
    const portalBtn = screen.getByRole('button', {
      name: 'Manage Subscription / Stripe Portal',
    });
    fireEvent.click(portalBtn);
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/billing/stripe/portal',
        expect.objectContaining({ method: 'POST' }),
      );
    });

    const stripeTopupBtn = screen.getByRole('button', { name: 'Pay with Stripe' });
    fireEvent.click(stripeTopupBtn);
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/billing/stripe/checkout',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            product_type: 'credits_pack',
            product_id: 'pack-1000',
          }),
        }),
      );
    });

    // 4. Order history table & receipt link
    expect(screen.getByText('Order History & Receipts')).toBeTruthy();
    expect(screen.getByText('ORD-20261125-001')).toBeTruthy();
    expect(screen.getByText('INV-2026-0001')).toBeTruthy();
    expect(
      screen.getByText(`Proration credit ${formatCurrencyAmount(1500, 'CNY')}`),
    ).toBeTruthy();
    const receiptLink = screen.getByRole('link', { name: 'Receipt' });
    expect(receiptLink.getAttribute('href')).toBe(
      '/api/v1/billing/orders/ORD-20261125-001/receipt',
    );

    // 5. Plan change proration preview modal (stripeTopupBtn switched region to USD, switch back to CNY to verify CNY preview)
    fireEvent.click(screen.getByRole('button', { name: 'Domestic Pay (CNY ¥)' }));
    const maxMonthlyBtn = screen.getByRole('button', {
      name: `Monthly ${formatCurrencyAmount(9900, 'CNY')}`,
    });
    fireEvent.click(maxMonthlyBtn);

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/billing/plan/preview',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            target_plan_id: 'max',
            billing_cycle: 'monthly',
            currency: 'CNY',
          }),
        }),
      );
    });

    const previewDialog = await screen.findByRole('dialog', { name: 'Confirm Plan Change' });
    expect(previewDialog).toBeTruthy();
    expect(screen.getByText('Prorated Upgrade')).toBeTruthy();
    expect(screen.getByText('15 days')).toBeTruthy();
    expect(screen.getByText(`-${formatCurrencyAmount(1500, 'CNY')}`)).toBeTruthy();
    expect(screen.getByText(formatCurrencyAmount(8400, 'CNY'))).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Pay with Gateway' })).toBeTruthy();
    // Both credit-pack and modal Stripe checkout buttons are visible
    expect(screen.getAllByRole('button', { name: 'Pay with Stripe' }).length).toBeGreaterThanOrEqual(2);
  });
});

describe('SecuritySettingsPanel Web Push handling', () => {
  it('explains Chromium/Brave FCM AbortError cleanly and retries stale VAPID state mismatch', async () => {
    await setLanguagePreference('en');
    const validVapid = 'B' + 'A'.repeat(86);
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.endsWith('/api/v1/push/vapid-key')) {
        return jsonResponse({ public_key: validVapid });
      }
      if (url.endsWith('/api/v1/push/subscribe')) {
        return jsonResponse({ ok: true });
      }
      return jsonResponse({});
    });
    vi.stubGlobal('fetch', fetchMock);

    const staleUnsubscribe = vi.fn(async () => true);
    const staleSub = { endpoint: 'https://push.example/old', unsubscribe: staleUnsubscribe };
    const subscribeMock = vi
      .fn()
      .mockRejectedValueOnce(new DOMException('Error retrieving push subscription.', 'AbortError'))
      .mockRejectedValueOnce(new DOMException('different applicationServerKey', 'InvalidStateError'))
      .mockResolvedValueOnce({
        toJSON: () => ({
          endpoint: 'https://push.example/new',
          keys: { p256dh: 'p256dh_key', auth: 'auth_key' },
        }),
      });
    const getSubscriptionMock = vi
      .fn()
      .mockResolvedValueOnce(null)
      .mockResolvedValueOnce(null)
      .mockResolvedValueOnce(null)
      .mockResolvedValueOnce(staleSub);

    const mockReg = {
      active: {} as ServiceWorker,
      pushManager: {
        getSubscription: getSubscriptionMock,
        subscribe: subscribeMock,
      },
    } as unknown as ServiceWorkerRegistration;

    const origSW = Object.getOwnPropertyDescriptor(navigator, 'serviceWorker');
    const origPushManager = Object.getOwnPropertyDescriptor(window, 'PushManager');
    const origNotification = Object.getOwnPropertyDescriptor(window, 'Notification');
    const origSecure = Object.getOwnPropertyDescriptor(window, 'isSecureContext');

    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: true });
    Object.defineProperty(window, 'PushManager', { configurable: true, value: function MockPM() {} });
    Object.defineProperty(window, 'Notification', {
      configurable: true,
      value: { requestPermission: vi.fn(async () => 'granted') },
    });
    Object.defineProperty(navigator, 'serviceWorker', {
      configurable: true,
      value: {
        getRegistration: vi.fn(async () => mockReg),
        register: vi.fn(async () => mockReg),
        ready: Promise.resolve(mockReg),
      },
    });

    try {
      const onError = vi.fn();
      const testUser: User = {
        id: 'u-push',
        email: 'user@example.com',
        display_name: 'Push Tester',
        role: 'member',
        is_active: true,
        totp_enabled: false,
        created_at: '2026-11-25T00:00:00Z',
      };

      render(
        <TestProviders>
          <SecuritySettingsPanel user={testUser} onError={onError} />
        </TestProviders>,
      );

      const pushSwitch = await screen.findByRole('switch', { name: 'Browser Web Push Notifications' });

      // 1. AbortError ("Error retrieving push subscription.") surfaces helpful diagnostic guidance
      fireEvent.click(pushSwitch);
      await waitFor(() => {
        expect(onError).toHaveBeenCalledWith(
          expect.stringContaining('browser push service failed (Error retrieving push subscription.)'),
        );
      });
      expect(onError).toHaveBeenLastCalledWith(expect.stringContaining('Brave'));

      // 2. InvalidStateError unsubscribes stale registration and retries cleanly
      fireEvent.click(pushSwitch);
      await waitFor(() => {
        expect(staleUnsubscribe).toHaveBeenCalledTimes(1);
      });
      await waitFor(() => {
        expect(
          fetchMock.mock.calls.some(([u]) => String(u).endsWith('/api/v1/push/subscribe')),
        ).toBe(true);
      });
    } finally {
      vi.unstubAllGlobals();
      if (origSW) Object.defineProperty(navigator, 'serviceWorker', origSW);
      if (origPushManager) Object.defineProperty(window, 'PushManager', origPushManager);
      if (origNotification) Object.defineProperty(window, 'Notification', origNotification);
      if (origSecure) Object.defineProperty(window, 'isSecureContext', origSecure);
    }
  });
});

describe('AISidebar multi-tool collapsing', () => {
  it('collapses 11 tool calls into a compact summary card and expands on click', async () => {
    await setLanguagePreference('zh-CN');

    const conv = {
      id: 'conv-11-tools',
      title: '总结重要邮件',
      created_at: '2026-11-25T15:50:00Z',
      updated_at: '2026-11-25T15:51:07Z',
    };
    const toolCalls = [
      { name: 'list_accounts', result: '[]' },
      { name: 'search_emails', result: '{"hits":[]}' },
      { name: 'search_emails', result: '{"hits":[]}' },
      { name: 'search_emails', result: '{"hits":[]}' },
      { name: 'search_emails', result: '{"hits":[]}' },
      { name: 'search_emails', result: '{"hits":[]}' },
      { name: 'search_emails', result: '{"hits":[]}' },
      { name: 'get_thread', result: '{"thread_id":"t-1"}' },
      { name: 'get_thread', result: '{"thread_id":"t-2"}' },
      { name: 'search_emails', result: '{"hits":[]}' },
      { name: 'search_emails', result: '{"hits":[]}' },
    ];
    const messages = [
      {
        id: 'm-user',
        role: 'user',
        content: '总结我收件箱里最近需要处理的重要邮件',
        created_at: '2026-11-25T15:50:54Z',
      },
      {
        id: 'm-assistant',
        role: 'assistant',
        content: '以下是您的重要邮件总结。',
        tool_calls: toolCalls,
        created_at: '2026-11-25T15:51:07Z',
      },
    ];

    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.endsWith('/api/v1/ai/status')) {
        return jsonResponse({
          configured: true,
          chat_model: 'deepseek-v4.1-flash',
          has_embedding: false,
        });
      }
      if (url.endsWith('/api/v1/ai/conversations')) {
        return jsonResponse({ conversations: [conv] });
      }
      if (url.endsWith(`/api/v1/ai/conversations/${conv.id}`)) {
        return jsonResponse({ conversation: conv, messages });
      }
      return jsonResponse({});
    });
    vi.stubGlobal('fetch', fetchMock);

    const origMatchMedia = Object.getOwnPropertyDescriptor(window, 'matchMedia');
    const origScrollIntoView = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollIntoView');

    Object.defineProperty(window, 'matchMedia', {
      configurable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: true,
        media: query,
        onchange: null,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        addListener: vi.fn(),
        removeListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    });
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      value: vi.fn(),
    });

    try {
      render(
        <TestProviders>
          <AISidebar
            open
            embedded
            selectedThreadId={null}
            isAdmin={false}
            onClose={() => {}}
            onOpenAISettings={() => {}}
          />
        </TestProviders>,
      );

      const summaryBtn = await screen.findByRole('button', {
        name: /已调用 11 次工具（list_accounts, search_emails ×8, get_thread ×2）/,
      });
      expect(summaryBtn.getAttribute('aria-expanded')).toBe('false');
      expect(screen.queryByRole('button', { name: 'get_thread' })).toBeNull();
      expect(screen.getByText('以下是您的重要邮件总结。')).toBeTruthy();

      fireEvent.click(summaryBtn);
      await waitFor(() => {
        expect(summaryBtn.getAttribute('aria-expanded')).toBe('true');
        expect(screen.getAllByRole('button', { name: 'get_thread' })).toHaveLength(2);
      });
    } finally {
      vi.unstubAllGlobals();
      if (origMatchMedia) Object.defineProperty(window, 'matchMedia', origMatchMedia);
      if (origScrollIntoView) Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', origScrollIntoView);
    }
  });
});

describe('SystemHealthPanel archived queue actions', () => {
  it('displays Retry Archived and Clear Archived buttons in warning banner and triggers retry endpoint', async () => {
    await setLanguagePreference('en');

    const statusPayload = {
      status: 'healthy',
      collected_at: '2026-11-25T15:52:00Z',
      runtime: {
        go_version: 'go1.26.11',
        started_at: '2026-11-25T13:45:00Z',
        uptime_seconds: 7620,
        goroutines: 40,
        num_cpu: 8,
        alloc_bytes: 8400000,
        heap_alloc_bytes: 8400000,
        heap_inuse_bytes: 12000000,
        heap_idle_bytes: 4000000,
        heap_objects: 32000,
        sys_bytes: 35200000,
        gc_cycles: 74,
        gc_pause_total_ms: 12.5,
      },
      database: {
        healthy: true,
        total_size_bytes: 24000000,
        pool_total_conns: 4,
        pool_acquired_conns: 0,
        pool_idle_conns: 4,
        pool_max_conns: 16,
        active_connections: 1,
        connections_by_state: { idle: 4 },
        tables: [],
      },
      valkey: {
        healthy: true,
        used_memory_bytes: 1900000,
        used_memory_rss_bytes: 4000000,
        used_memory_peak_bytes: 2200000,
        maxmemory_bytes: 384000000,
        memory_usage_ratio: 0.005,
        maxmemory_policy: 'noeviction',
        connected_clients: 14,
        db_keys: 83,
        aof_enabled: true,
        uptime_seconds: 7620,
      },
      queues: {
        healthy: true,
        queues: [
          {
            name: 'critical',
            pending: 0,
            active: 0,
            scheduled: 0,
            retry: 0,
            archived: 4,
            completed: 10,
            aggregating: 0,
            processed_today: 20,
            failed_today: 4,
            processed_total: 20,
            failed_total: 4,
            memory_usage_bytes: 1024,
            latency_seconds: 0.1,
            paused: false,
          },
          {
            name: 'default',
            pending: 0,
            active: 0,
            scheduled: 0,
            retry: 0,
            archived: 7,
            completed: 30,
            aggregating: 0,
            processed_today: 50,
            failed_today: 7,
            processed_total: 50,
            failed_total: 7,
            memory_usage_bytes: 2048,
            latency_seconds: 0.2,
            paused: false,
          },
        ],
        recent_failed_tasks: [
          {
            id: 'task-cls-1',
            queue: 'default',
            type: 'ai:classify',
            state: 'archived',
            retried: 2,
            max_retry: 2,
            last_err: 'OpenAI API error: 503 Service Unavailable',
            last_failed_at: '2026-11-25T15:30:00Z',
          },
          {
            id: 'task-sync-1',
            queue: 'critical',
            type: 'mail:sync_incremental',
            state: 'archived',
            retried: 3,
            max_retry: 3,
            last_err: 'imap: NO [ALERT] Invalid credentials',
            last_failed_at: '2026-11-25T14:10:00Z',
          },
        ],
      },
      imap_idle: {
        worker_running: true,
        online_connections: 3,
        total_accounts: 3,
        active_accounts: 3,
        accounts_by_status: { idle: 3 },
        recent_sync_errors: [],
      },
      blob_storage: {
        dir: '/data/blobs',
        total_bytes: 199400000,
        file_count: 942,
        fs_total_bytes: 4000000000000,
        fs_available_bytes: 3663770000000,
        fs_used_ratio: 0.08,
        scanned_at: '2026-11-25T15:52:00Z',
      },
      warnings: ['asynq 队列存在 11 个已归档失败任务（archived）'],
    };

    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.endsWith('/api/v1/admin/system/status')) {
        return jsonResponse(statusPayload);
      }
      if (url.endsWith('/api/v1/admin/system/queues/archived/retry')) {
        return jsonResponse({ ok: true, retried_count: 11 });
      }
      return jsonResponse({});
    });
    vi.stubGlobal('fetch', fetchMock);

    try {
      render(
        <TestProviders>
          <SystemHealthPanel onError={vi.fn()} />
        </TestProviders>,
      );

      const retryBtns = await screen.findAllByRole('button', { name: 'Retry Archived (11)' });
      expect(retryBtns.length).toBeGreaterThanOrEqual(2);
      expect(screen.getAllByRole('button', { name: 'Clear Archived' }).length).toBeGreaterThanOrEqual(2);

      fireEvent.click(retryBtns[0]);
      await waitFor(() => {
        expect(fetchMock).toHaveBeenCalledWith(
          '/api/v1/admin/system/queues/archived/retry',
          expect.objectContaining({
            method: 'POST',
            body: JSON.stringify({}),
          }),
        );
      });
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
