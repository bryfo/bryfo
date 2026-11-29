import { useState, type ReactNode } from 'react';
import { MemoryRouter } from 'react-router';
import { I18nextProvider } from 'react-i18next';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Toast, toast } from '@heroui/react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ComposeModal } from '@/components/ComposeModal';
import { ScreenerBannerAndView, ScreenerInboxBanner } from '@/components/ScreenerBannerAndView';
import { Sidebar } from '@/components/Sidebar';
import { SubscriptionsModal } from '@/components/SubscriptionsModal';
import { MailRulesPanel } from '@/components/settings/MailRulesPanel';
import { MyAISettingsPanel } from '@/components/settings/MyAISettingsPanel';
import { ApiError, clearStepUpToken } from '@/lib/api/client';
import { getErrorSeverity } from '@/lib/api/errorFeedback';
import type { Label, MailAccount, SubscriptionItem, User } from '@/lib/api/types';
import { ThemeProvider } from '@/lib/theme';
import { i18n, setLanguagePreference, translateErrorCode } from '@/shared/i18n';

MotionGlobalConfig.skipAnimations = true;

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  });
}

function TestProviders({ children }: { children: ReactNode }) {
  const [qc] = useState(createTestQueryClient);
  return (
    <MemoryRouter initialEntries={['/']}>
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

describe('Bryfo M5 Workflow, Subscriptions, Screener, Writing Style & AI Rule Compiler', () => {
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

  it('selects low-read-rate subscriptions, submits bulk unsubscribe with archive_existing, chunks >20 senders, and renders safe manual links', async () => {
    const baseSubs: SubscriptionItem[] = [
      {
        sender_email: 'news@promo.example',
        sender_name: 'Promo Weekly',
        total_messages: 40,
        unread_messages: 40,
        read_rate_pct: 0,
        latest_sent_at: '2026-11-28T10:00:00Z',
        latest_thread_id: 'th-promo-1',
        supports_one_click: true,
        unsubscribe_url: 'https://promo.example/unsub',
        already_unsubscribed: false,
      },
      {
        sender_email: 'digest@updates.example',
        sender_name: 'Daily Digest',
        total_messages: 20,
        unread_messages: 19,
        read_rate_pct: 5,
        latest_sent_at: '2026-11-27T08:00:00Z',
        latest_thread_id: 'th-digest-1',
        supports_one_click: false,
        unsubscribe_url: 'https://updates.example/manage',
        already_unsubscribed: false,
      },
      {
        sender_email: 'security@bank.example',
        sender_name: 'Security Notices',
        total_messages: 10,
        unread_messages: 1,
        read_rate_pct: 90,
        latest_sent_at: '2026-11-29T01:00:00Z',
        latest_thread_id: 'th-bank-1',
        supports_one_click: true,
        unsubscribe_url: 'https://bank.example/unsub',
        already_unsubscribed: false,
      },
    ];

    const bulkBodies: Array<{ sender_emails: string[]; archive_existing: boolean }> = [];
    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/subscriptions') && method === 'GET') {
        return jsonResponse({ subscriptions: baseSubs });
      }
      if (url.endsWith('/api/v1/subscriptions/bulk-unsubscribe') && method === 'POST') {
        const parsed = JSON.parse(String(init?.body || '{}')) as {
          sender_emails: string[];
          archive_existing: boolean;
        };
        bulkBodies.push(parsed);
        return jsonResponse({
          unsubscribed_count: 1,
          archived_threads: 12,
          failed: [],
          manual_required: [
            {
              sender_email: 'digest@updates.example',
              method: 'url',
              target: 'https://updates.example/manage',
            },
            {
              sender_email: 'evil@bad.example',
              method: 'url',
              target: 'javascript:alert(1)',
            },
          ],
        });
      }
      return jsonResponse({});
    });

    render(
      <TestProviders>
        <SubscriptionsModal isOpen onOpenChange={vi.fn()} />
      </TestProviders>,
    );

    expect(await screen.findByText('Promo Weekly')).toBeTruthy();
    expect(screen.getByText('Security Notices')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /Select rarely read/i }));
    fireEvent.click(
      screen.getByRole('checkbox', {
        name: /Also archive existing emails from selected senders/i,
      }),
    );

    const unsubBtn = screen.getByRole('button', { name: 'Unsubscribe (2)' });
    fireEvent.click(unsubBtn);

    await waitFor(() => {
      expect(bulkBodies).toHaveLength(1);
    });
    expect(bulkBodies[0]).toEqual({
      sender_emails: ['news@promo.example', 'digest@updates.example'],
      archive_existing: true,
    });

    const openPageLink = await screen.findByRole('link', { name: /Open page/i });
    expect(openPageLink.getAttribute('href')).toBe('https://updates.example/manage');
    // Unsafe javascript: target must not render a clickable link
    expect(screen.getAllByRole('link', { name: /Open page/i })).toHaveLength(1);
  });

  it('chunks bulk unsubscribe requests into batches of <= 20 senders', async () => {
    const manySubs: SubscriptionItem[] = Array.from({ length: 23 }, (_, idx) => ({
      sender_email: `list-${idx + 1}@bulk.example`,
      sender_name: `List ${idx + 1}`,
      total_messages: 10,
      unread_messages: 10,
      read_rate_pct: 0,
      latest_sent_at: '2026-11-28T00:00:00Z',
      latest_thread_id: `th-${idx + 1}`,
      supports_one_click: true,
      unsubscribe_url: `https://bulk.example/u/${idx + 1}`,
      already_unsubscribed: false,
    }));

    const batchSizes: number[] = [];
    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/subscriptions') && method === 'GET') {
        return jsonResponse({ subscriptions: manySubs });
      }
      if (url.endsWith('/api/v1/subscriptions/bulk-unsubscribe') && method === 'POST') {
        const parsed = JSON.parse(String(init?.body || '{}')) as { sender_emails: string[] };
        batchSizes.push(parsed.sender_emails.length);
        return jsonResponse({
          unsubscribed_count: parsed.sender_emails.length,
          archived_threads: 0,
          failed: [],
          manual_required: [],
        });
      }
      return jsonResponse({});
    });

    render(
      <TestProviders>
        <SubscriptionsModal isOpen onOpenChange={vi.fn()} />
      </TestProviders>,
    );

    await screen.findByText('List 1');
    fireEvent.click(screen.getByRole('button', { name: /Select rarely read/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Unsubscribe (23)' }));

    await waitFor(() => {
      expect(batchSizes).toEqual([20, 3]);
    });
  });

  it('renders Screener banner and handles Allow / Block decisions plus MailRulesPanel Screener sub-tab', async () => {
    const onReview = vi.fn();
    const decisions: Array<{ sender_match: string; decision: string }> = [];
    const deletedRuleIds: string[] = [];
    const settingsUpdates: boolean[] = [];

    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/screener') && method === 'GET') {
        return jsonResponse({
          enabled: true,
          pending: [
            {
              sender_email: 'founder@newstartup.example',
              sender_name: 'Alex Founder',
              thread_count: 2,
              latest_subject: 'Partnership intro',
              latest_snippet: 'Quick note about our upcoming integration.',
              latest_at: '2026-11-29T06:00:00Z',
              latest_thread_id: 'th-screen-1',
            },
          ],
          rules: [
            {
              id: 'scr-rule-1',
              sender_match: '@coldspam.example',
              decision: 'block',
              display_name: 'Cold Spam',
              sample_subj: 'Buy leads',
              updated_at: '2026-11-28T12:00:00Z',
            },
          ],
        });
      }
      if (url.endsWith('/api/v1/screener/decide') && method === 'POST') {
        const body = JSON.parse(String(init?.body || '{}')) as {
          sender_match: string;
          decision: string;
        };
        decisions.push(body);
        return jsonResponse({ ok: true, affected_threads: 2 });
      }
      if (url.endsWith('/api/v1/screener/settings') && method === 'PUT') {
        const body = JSON.parse(String(init?.body || '{}')) as { enabled: boolean };
        settingsUpdates.push(body.enabled);
        return jsonResponse({ enabled: body.enabled });
      }
      if (url.includes('/api/v1/screener/senders/') && method === 'DELETE') {
        deletedRuleIds.push(url.split('/').pop() || '');
        return jsonResponse({ ok: true });
      }
      if (url.endsWith('/api/v1/rules') && method === 'GET') {
        return jsonResponse({ rules: [] });
      }
      if (url.endsWith('/api/v1/privacy/trusted-senders') && method === 'GET') {
        return jsonResponse({ trusted_senders: [] });
      }
      return jsonResponse({});
    });

    const { unmount } = render(
      <TestProviders>
        <ScreenerInboxBanner count={3} onReview={onReview} />
        <ScreenerBannerAndView />
      </TestProviders>,
    );

    expect(screen.getByText('3 first-time sender(s) waiting in Screener')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Review' }));
    expect(onReview).toHaveBeenCalledTimes(1);

    expect(await screen.findByText('Alex Founder')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Allow' }));
    await waitFor(() => {
      expect(decisions).toContainEqual({
        sender_match: 'founder@newstartup.example',
        decision: 'allow',
      });
    });

    fireEvent.click(screen.getByRole('button', { name: 'Block' }));
    await waitFor(() => {
      expect(decisions).toContainEqual({
        sender_match: 'founder@newstartup.example',
        decision: 'block',
      });
    });

    unmount();

    // Verify MailRulesPanel 'screener' sub-tab
    render(
      <TestProviders>
        <MailRulesPanel labels={[]} onError={vi.fn()} onChanged={vi.fn()} />
      </TestProviders>,
    );

    const screenerTab = await screen.findByRole('tab', { name: /Screener/i });
    fireEvent.click(screenerTab);

    expect(await screen.findByText('@coldspam.example')).toBeTruthy();
    fireEvent.click(
      screen.getByRole('switch', { name: /Enable Screener for incoming inbox mail/i }),
    );
    await waitFor(() => {
      expect(settingsUpdates).toEqual([false]);
    });

    fireEvent.click(
      screen.getByRole('button', { name: 'Remove screener rule @coldspam.example' }),
    );
    await waitFor(() => {
      expect(deletedRuleIds).toEqual(['scr-rule-1']);
    });
  });

  it('auto-populates MailRulesPanel form fields via Create with AI (/ai/rules/generate) before saving', async () => {
    const labels: Label[] = [{ id: 'lbl-fin', name: 'Finance', color_hex: '#10b981' }];
    const generatedPrompts: string[] = [];
    const savedRuleBodies: Array<Record<string, unknown>> = [];

    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/rules') && method === 'GET') {
        return jsonResponse({ rules: [] });
      }
      if (url.endsWith('/api/v1/screener') && method === 'GET') {
        return jsonResponse({ enabled: false, pending: [], rules: [] });
      }
      if (url.endsWith('/api/v1/privacy/trusted-senders') && method === 'GET') {
        return jsonResponse({ trusted_senders: [] });
      }
      if (url.endsWith('/api/v1/ai/rules/generate') && method === 'POST') {
        const body = JSON.parse(String(init?.body || '{}')) as { prompt: string };
        generatedPrompts.push(body.prompt);
        return jsonResponse({
          rule: {
            name: 'Archive Vendor Invoices',
            match_mode: 'all',
            conditions: [
              { field: 'from', operator: 'contains', value: 'billing@vendor.example' },
              { field: 'subject', operator: 'contains', value: 'Invoice' },
            ],
            actions: [
              { type: 'archive' },
              { type: 'mark_read' },
              { type: 'add_label', value: 'Finance' },
            ],
          },
        });
      }
      if (url.endsWith('/api/v1/rules') && method === 'POST') {
        const body = JSON.parse(String(init?.body || '{}')) as Record<string, unknown>;
        savedRuleBodies.push(body);
        return jsonResponse({
          rule: {
            id: 'r-new',
            user_id: 'u-1',
            priority: 100,
            enabled: true,
            created_at: '2026-11-29T00:00:00Z',
            updated_at: '2026-11-29T00:00:00Z',
            ...body,
          },
        });
      }
      return jsonResponse({});
    });

    render(
      <TestProviders>
        <MailRulesPanel labels={labels} onError={vi.fn()} onChanged={vi.fn()} />
      </TestProviders>,
    );

    fireEvent.click(await screen.findByRole('button', { name: /New Rule/i }));

    const aiInput = await screen.findByRole('textbox', { name: 'Create with AI' });
    fireEvent.change(aiInput, {
      target: {
        value: 'Archive all invoices from billing@vendor.example, mark read, and label Finance',
      },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Generate' }));

    await waitFor(() => {
      expect(generatedPrompts).toEqual([
        'Archive all invoices from billing@vendor.example, mark read, and label Finance',
      ]);
    });

    expect((screen.getByDisplayValue('Archive Vendor Invoices') as HTMLInputElement).value).toBe(
      'Archive Vendor Invoices',
    );
    expect(screen.getByDisplayValue('billing@vendor.example')).toBeTruthy();
    expect(screen.getByDisplayValue('Invoice')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /Save Rule/i }));

    await waitFor(() => {
      expect(savedRuleBodies).toHaveLength(1);
    });
    expect(savedRuleBodies[0]).toMatchObject({
      name: 'Archive Vendor Invoices',
      match_mode: 'all',
      conditions: [
        { field: 'from', operator: 'contains', value: 'billing@vendor.example' },
        { field: 'subject', operator: 'contains', value: 'Invoice' },
      ],
      actions: [
        { type: 'archive' },
        { type: 'mark_read' },
        { type: 'add_label', value: 'Finance' },
      ],
    });
  });

  it('learns & saves Personal Writing Style, maps INSUFFICIENT_SENT_SAMPLES, and wires Compose voice chip + follow-up ISO', async () => {
    for (const lng of ['en', 'zh-CN'] as const) {
      await setLanguagePreference(lng);
      const localized = translateErrorCode('INSUFFICIENT_SENT_SAMPLES', 'raw');
      expect(localized).not.toBe('raw');
      expect(getErrorSeverity(new ApiError(400, localized, 'INSUFFICIENT_SENT_SAMPLES'))).toBe(
        'warning',
      );
    }
    await setLanguagePreference('en');

    const savedMyAIConfigs: Array<Record<string, unknown>> = [];
    const sentEmailPayloads: Array<Record<string, unknown>> = [];

    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/auth/providers')) {
        return jsonResponse({ billing_enabled: true, deployment_mode: 'cloud' });
      }
      if (url.endsWith('/api/v1/ai/my-config') && method === 'GET') {
        const latestSaved = savedMyAIConfigs[savedMyAIConfigs.length - 1];
        return jsonResponse({
          config: {
            user_id: 'u-1',
            mode: 'site',
            site_chat_model: '',
            byok_base_url: '',
            byok_has_api_key: false,
            byok_chat_model: '',
            byok_classify_model: '',
            byok_user_agent: '',
            allow_byok: true,
            writing_style_enabled: latestSaved ? Boolean(latestSaved.writing_style_enabled) : false,
            writing_style_profile: latestSaved ? String(latestSaved.writing_style_profile) : '',
          },
          site_models: [],
        });
      }
      if (url.endsWith('/api/v1/ai/my-style/learn') && method === 'POST') {
        return jsonResponse({
          writing_style_profile: 'Direct sentences, concise bullet lists, sign off with Best.',
          sample_count: 8,
          writing_style_enabled: true,
        });
      }
      if (url.endsWith('/api/v1/ai/my-config') && method === 'PUT') {
        const body = JSON.parse(String(init?.body || '{}')) as Record<string, unknown>;
        savedMyAIConfigs.push(body);
        return jsonResponse({ config: body });
      }
      if (url.endsWith('/api/v1/aliases/provider')) {
        return jsonResponse({ configured: false, has_api_key: false });
      }
      if (url.includes('/api/v1/contacts')) {
        return jsonResponse({ contacts: [] });
      }
      if (url.endsWith('/api/v1/messages/send') && method === 'POST') {
        const body = JSON.parse(String(init?.body || '{}')) as Record<string, unknown>;
        sentEmailPayloads.push(body);
        return jsonResponse({ ok: true, status: 'sent' });
      }
      return jsonResponse({});
    });

    const { unmount } = render(
      <TestProviders>
        <MyAISettingsPanel />
      </TestProviders>,
    );

    const learnBtn = await screen.findByRole('button', { name: /Learn from Sent Mail/i });
    fireEvent.click(learnBtn);

    const profileArea = (await screen.findByDisplayValue(
      'Direct sentences, concise bullet lists, sign off with Best.',
    )) as HTMLTextAreaElement;
    fireEvent.change(profileArea, {
      target: { value: 'Direct sentences, concise bullet lists, sign off with Warmly.' },
    });

    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(savedMyAIConfigs).toHaveLength(1);
    });
    expect(savedMyAIConfigs[0]).toMatchObject({
      writing_style_enabled: true,
      writing_style_profile: 'Direct sentences, concise bullet lists, sign off with Warmly.',
    });

    unmount();

    const account: MailAccount = {
      id: 'acc-1',
      user_id: 'u-1',
      email: 'me@example.com',
      display_name: 'Me',
      provider_preset: 'custom',
      auth_type: 'password',
      imap_host: 'imap.example.com',
      imap_port: 993,
      imap_security: 'tls',
      smtp_host: 'smtp.example.com',
      smtp_port: 465,
      smtp_security: 'tls',
      username: 'me@example.com',
      server_saves_sent: true,
      color_hex: '#3b82f6',
      sync_status: 'idle',
      undo_send_seconds: 0,
      created_at: '2026-11-01T00:00:00Z',
    };

    render(
      <TestProviders>
        <ComposeModal
          isOpen
          accounts={[account]}
          templates={[]}
          defaultAccountId="acc-1"
          initialPrefill={{
            to: ['client@partner.example'],
            subject: 'Contract review',
            body_text: 'Please let me know your thoughts.',
          }}
          onOpenChange={vi.fn()}
          onSentOrSaved={vi.fn()}
        />
      </TestProviders>,
    );

    expect(await screen.findByText('Personal voice active')).toBeTruthy();

    const followupTrigger = screen.getByRole('button', { name: /Remind if no reply/i });
    fireEvent.click(followupTrigger);
    const opt3d = await screen.findByRole('option', { name: '3d no reply' });
    fireEvent.click(opt3d);

    const beforeSend = Date.now();
    fireEvent.click(screen.getByRole('button', { name: 'Send' }));

    await waitFor(() => {
      expect(sentEmailPayloads).toHaveLength(1);
    });
    const followupIso = String(sentEmailPayloads[0]?.followup_at || '');
    const parsedFollowupMs = new Date(followupIso).getTime();
    expect(Number.isNaN(parsedFollowupMs)).toBe(false);
    const deltaDays = (parsedFollowupMs - beforeSend) / 86_400_000;
    expect(deltaDays).toBeGreaterThan(2.95);
    expect(deltaDays).toBeLessThan(3.05);

    // Also verify Sidebar renders Screener & Awaiting Reply badges cleanly
    const testUser: User = {
      id: 'u-1',
      email: 'me@example.com',
      display_name: 'Me',
      role: 'member',
      is_active: true,
      totp_enabled: false,
      screener_enabled: true,
      created_at: '2026-11-01T00:00:00Z',
    };

    render(
      <TestProviders>
        <Sidebar
          user={testUser}
          accounts={[account]}
          unread={{
            total_inbox: 2,
            by_account: { 'acc-1': 2 },
            by_role: { inbox: 2 },
            awaiting_count: 4,
            followup_due_count: 1,
            screener_count: 3,
          }}
          labels={[]}
          customFolders={[]}
          activeScope="all"
          activeFolder="awaiting"
          activeFolderId=""
          activeLabelId={null}
          pendingApprovalCount={0}
          aiSidebarOpen={false}
          desktopOpen
          mobileOpen={false}
          onToggleDesktop={vi.fn()}
          onMobileOpenChange={vi.fn()}
          onSelectScope={vi.fn()}
          onSelectFolder={vi.fn()}
          onSelectLabel={vi.fn()}
          onCompose={vi.fn()}
          onAddAccount={vi.fn()}
          onSyncAccount={vi.fn()}
          onToggleAI={vi.fn()}
          onOpenMCPApprovals={vi.fn()}
          onOpenSubscriptions={vi.fn()}
          onOpenSettings={vi.fn()}
          onLogout={vi.fn()}
        />
      </TestProviders>,
    );

    expect(screen.getByText('Awaiting Reply')).toBeTruthy();
    expect(screen.getByText('Screener')).toBeTruthy();
    expect(screen.getByText('Subscriptions')).toBeTruthy();
  });
});
