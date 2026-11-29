import { useState, type ReactNode } from 'react';
import { MemoryRouter } from 'react-router';
import { I18nextProvider } from 'react-i18next';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Toast, toast } from '@heroui/react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CommandPalette } from '@/components/CommandPalette';
import { DigestsView } from '@/components/DigestsView';
import { FeedView } from '@/components/FeedView';
import { Sidebar } from '@/components/Sidebar';
import { ThreadView } from '@/components/ThreadView';
import { MyAISettingsPanel } from '@/components/settings/MyAISettingsPanel';
import { clearStepUpToken, subscribeEvents } from '@/lib/api/client';
import type { Draft, FeedItem, ThreadDetail, User } from '@/lib/api/types';
import { ThemeProvider } from '@/lib/theme';
import type { DigestRecord } from '@/shared/api/commercial';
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

describe('Bryfo M6 Newsletter FeedView, Twice-Daily DigestsView & Proactive AI Pre-Drafts', () => {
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
    sessionStorage.clear();
    clearStepUpToken();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('renders FeedView in CSP-sandboxed iframe without allow-scripts, proxies images on demand, and handles quick actions', async () => {
    const sampleFeed: FeedItem[] = [
      {
        thread_id: 'th-feed-1',
        message_id: 'msg-feed-1',
        account_id: 'acc-1',
        account_email: 'reader@workspace.example',
        account_name: 'Reader',
        account_color: '#6366f1',
        subject: 'Systems Engineering Weekly #42',
        from_name: 'Systems Weekly',
        from_email: 'editor@newsletter.example',
        sent_at: '2026-11-29T08:00:00Z',
        is_read: false,
        is_starred: false,
        snippet: 'Deep dive into distributed consensus.',
        body_html:
          '<p>Welcome to issue 42.</p><img src="https://cdn.newsletter.example/hero.png" width="600" height="300" /><script>alert(1)</script>',
        body_text: 'Welcome to issue 42.',
        list_unsubscribe_url: 'https://newsletter.example/unsubscribe',
        list_unsubscribe_post: true,
        attachments: [],
      },
    ];

    const feedQueries: string[] = [];
    const batchCalls: Array<{ thread_ids: string[]; action: string }> = [];
    const unsubCalls: string[] = [];
    const onOpenThread = vi.fn();

    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.includes('/api/v1/feed') && method === 'GET') {
        feedQueries.push(url);
        return jsonResponse({ items: sampleFeed });
      }
      if (url.endsWith('/api/v1/threads/batch') && method === 'PATCH') {
        batchCalls.push(
          JSON.parse(String(init?.body || '{}')) as { thread_ids: string[]; action: string },
        );
        return jsonResponse({ ok: true });
      }
      if (url.endsWith('/api/v1/threads/th-feed-1/unsubscribe') && method === 'POST') {
        unsubCalls.push('th-feed-1');
        return jsonResponse({
          method: 'one_click_post',
          executed: true,
          message: 'Unsubscribed',
        });
      }
      return jsonResponse({});
    });

    const { container } = render(
      <TestProviders>
        <FeedView activeScope="all" onOpenThread={onOpenThread} />
      </TestProviders>,
    );

    expect(await screen.findByText('Systems Engineering Weekly #42')).toBeTruthy();
    expect(screen.getByText('Systems Weekly')).toBeTruthy();

    const iframe = container.querySelector('iframe');
    expect(iframe).toBeTruthy();
    expect(iframe?.getAttribute('sandbox')).toBe('allow-same-origin');
    expect(iframe?.getAttribute('sandbox')).not.toContain('allow-scripts');

    const initialSrcDoc = iframe?.getAttribute('srcdoc') || '';
    expect(initialSrcDoc).toContain(
      "script-src 'none'; object-src 'none'; base-uri 'none';",
    );
    expect(initialSrcDoc).not.toContain('<script>');
    expect(initialSrcDoc).not.toContain(' src="https://cdn.newsletter.example/hero.png"');

    // Load remote images via privacy proxy for this card
    fireEvent.click(screen.getByRole('button', { name: /Load images via proxy/i }));
    const proxiedSrcDoc = container.querySelector('iframe')?.getAttribute('srcdoc') || '';
    expect(proxiedSrcDoc).toContain(
      '/api/v1/proxy/image?url=https%3A%2F%2Fcdn.newsletter.example%2Fhero.png',
    );

    // Quick actions: Mark read, Archive, Unsubscribe, Open thread
    fireEvent.click(screen.getByRole('button', { name: 'Mark read' }));
    await waitFor(() => {
      expect(batchCalls).toContainEqual({ thread_ids: ['th-feed-1'], action: 'mark_read' });
    });

    fireEvent.click(screen.getByRole('button', { name: 'Archive' }));
    await waitFor(() => {
      expect(batchCalls).toContainEqual({ thread_ids: ['th-feed-1'], action: 'archive' });
    });

    fireEvent.click(screen.getByRole('button', { name: 'Unsubscribe' }));
    await waitFor(() => {
      expect(unsubCalls).toEqual(['th-feed-1']);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Open thread' }));
    expect(onOpenThread).toHaveBeenCalledWith('th-feed-1');

    // Toggle Unread only filter
    fireEvent.click(screen.getByRole('switch', { name: /Unread only/i }));
    await waitFor(() => {
      expect(feedQueries.some((u) => u.includes('unread_only=true'))).toBe(true);
    });
  });

  it('renders DigestsView markdown summary, triggers on-demand brief generation, archives low-priority items, and handles {} responses safely', async () => {
    const sampleDigest: DigestRecord = {
      id: 'dig-morning-1',
      period_label: 'morning',
      window_start: '2026-11-28T20:00:00Z',
      window_end: '2026-11-29T08:00:00Z',
      thread_count: 3,
      summary_markdown: '### Key Focus\n- **Contract review** needs sign-off today.',
      highlights: [
        {
          thread_id: 'th-act-1',
          subject: 'MSA Final Redline',
          from_name: 'Legal Counsel',
          from_email: 'counsel@partner.example',
          category: 'primary',
          action_needed: true,
          one_liner: 'Confirm clause 4 before 5 PM.',
        },
        {
          thread_id: 'th-low-1',
          subject: 'Cloud Build Succeeded',
          from_name: 'CI Bot',
          from_email: 'ci@build.example',
          category: 'updates',
          action_needed: false,
          one_liner: 'Routine deployment completed.',
        },
      ],
      created_at: '2026-11-29T08:05:00Z',
    };

    let generateCalls = 0;
    const archiveCalls: string[] = [];
    const onOpenThread = vi.fn();

    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.includes('/api/v1/ai/digests') && method === 'GET') {
        return jsonResponse({
          digests: [sampleDigest],
          digest_enabled: true,
        });
      }
      if (url.endsWith('/api/v1/ai/digests/generate') && method === 'POST') {
        generateCalls += 1;
        return jsonResponse({ digest: { ...sampleDigest, id: 'dig-manual-2', period_label: 'manual' } });
      }
      if (
        url.endsWith('/api/v1/ai/digests/dig-morning-1/archive-low-priority') &&
        method === 'POST'
      ) {
        archiveCalls.push('dig-morning-1');
        return jsonResponse({ ok: true, archived_threads: 1 });
      }
      return jsonResponse({});
    });

    const { container, unmount } = render(
      <TestProviders>
        <DigestsView onOpenThread={onOpenThread} />
      </TestProviders>,
    );

    expect(await screen.findByText('Morning Brief')).toBeTruthy();
    expect(container.querySelector('h3')?.textContent).toBe('Key Focus');
    expect(container.querySelector('strong')?.textContent).toBe('Contract review');

    expect(screen.getByText('Needs Action')).toBeTruthy();
    expect(screen.getByText('Updates & Reads')).toBeTruthy();

    fireEvent.click(screen.getByText('MSA Final Redline'));
    expect(onOpenThread).toHaveBeenCalledWith('th-act-1');

    fireEvent.click(screen.getByRole('button', { name: 'Archive low-priority items' }));
    await waitFor(() => {
      expect(archiveCalls).toEqual(['dig-morning-1']);
    });
    expect(
      await screen.findByRole('button', { name: 'Low-priority items archived' }),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Generate brief now' }));
    await waitFor(() => {
      expect(generateCalls).toBe(1);
    });

    unmount();

    // Verify defensive optional chaining when unmocked endpoints return {}
    fetchMock.mockImplementation(async () => jsonResponse({}));
    render(
      <TestProviders>
        <FeedView />
        <DigestsView />
      </TestProviders>,
    );
    expect(await screen.findByText('Your feed is caught up')).toBeTruthy();
    expect(await screen.findByText('No AI briefs yet')).toBeTruthy();
  });

  it('displays AI pre-draft banner in ThreadView with Review & Edit and Discard actions', async () => {
    const preDraft: Draft = {
      id: 'draft-ai-1',
      account_id: 'acc-1',
      thread_id: 'th-1',
      to: [{ name: 'Jordan Lee', email: 'jordan@client.example' }],
      cc: [],
      bcc: [],
      subject: 'Re: Q4 Architecture Sync',
      body_html: '<p>Hi Jordan, Thursday at 2 PM works well for me. Best.</p>',
      body_text: 'Hi Jordan, Thursday at 2 PM works well for me. Best.',
      attachment_ids: [],
      is_ai_predraft: true,
      send_status: 'draft',
      updated_at: '2026-11-29T09:00:00Z',
    };

    const detail: ThreadDetail = {
      thread: {
        id: 'th-1',
        account_id: 'acc-1',
        account_email: 'me@workspace.example',
        account_name: 'Workspace',
        account_color: '#10b981',
        subject: 'Q4 Architecture Sync',
        snippet: 'Does Thursday at 2 PM work?',
        participants: [{ name: 'Jordan Lee', email: 'jordan@client.example' }],
        primary_sender: 'Jordan Lee',
        message_count: 1,
        unread_count: 0,
        is_starred: false,
        has_attachments: false,
        primary_role: 'inbox',
        last_message_at: '2026-11-29T08:55:00Z',
      },
      messages: [
        {
          id: 'msg-1',
          account_id: 'acc-1',
          thread_id: 'th-1',
          folder_id: 'fld-inbox',
          rfc_message_id: '<msg-1@client.example>',
          in_reply_to: '',
          references: [],
          from_name: 'Jordan Lee',
          from_email: 'jordan@client.example',
          to: [{ name: 'Me', email: 'me@workspace.example' }],
          cc: [],
          subject: 'Q4 Architecture Sync',
          body_text: 'Does Thursday at 2 PM work for our sync?',
          body_html: '<p>Does Thursday at 2 PM work for our sync?</p>',
          is_read: true,
          is_starred: false,
          sent_at: '2026-11-29T08:55:00Z',
          attachments: [],
        },
      ],
      drafts: [preDraft],
    };

    const deletedDraftIds: string[] = [];
    const onOpenDraft = vi.fn();

    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/drafts/draft-ai-1') && method === 'DELETE') {
        deletedDraftIds.push('draft-ai-1');
        return jsonResponse({ ok: true });
      }
      if (url.includes('/notes') && method === 'GET') {
        return jsonResponse({ notes: [] });
      }
      if (url.endsWith('/api/v1/privacy/trusted-senders') && method === 'GET') {
        return jsonResponse({ trusted_senders: [] });
      }
      if (url.endsWith('/api/v1/aliases/provider') && method === 'GET') {
        return jsonResponse({ configured: false, has_api_key: false });
      }
      return jsonResponse({});
    });

    render(
      <TestProviders>
        <ThreadView
          detail={detail}
          loading={false}
          accounts={[]}
          labels={[]}
          templates={[]}
          desktopSidebarOpen
          onToggleSidebar={vi.fn()}
          onAction={vi.fn()}
          onSnooze={vi.fn()}
          onToggleLabel={vi.fn()}
          onAskAI={vi.fn()}
          onOpenDraft={onOpenDraft}
          onReplySend={vi.fn()}
        />
      </TestProviders>,
    );

    expect(await screen.findByText('AI pre-drafted a reply in your style')).toBeTruthy();
    expect(
      screen.getByText('Hi Jordan, Thursday at 2 PM works well for me. Best.'),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Review & Edit' }));
    expect(onOpenDraft).toHaveBeenCalledTimes(1);
    expect(onOpenDraft.mock.calls[0][0]).toMatchObject({
      id: 'draft-ai-1',
      is_ai_predraft: true,
    });

    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    await waitFor(() => {
      expect(deletedDraftIds).toEqual(['draft-ai-1']);
    });
  });

  it('saves Auto Pre-Draft Replies and Twice-Daily AI Briefs switches in MyAISettingsPanel and exposes feed/digests in Sidebar, CommandPalette & SSE', async () => {
    const savedPayloads: Array<Record<string, unknown>> = [];

    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      if (url.endsWith('/api/v1/auth/providers') && method === 'GET') {
        return jsonResponse({ billing_enabled: true, deployment_mode: 'cloud' });
      }
      if (url.endsWith('/api/v1/ai/my-config') && method === 'GET') {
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
            writing_style_enabled: true,
            writing_style_profile: 'Direct and concise.',
            auto_predraft_enabled: false,
            digest_enabled: false,
          },
          site_models: [],
        });
      }
      if (url.endsWith('/api/v1/ai/my-config') && method === 'PUT') {
        const body = JSON.parse(String(init?.body || '{}')) as Record<string, unknown>;
        savedPayloads.push(body);
        return jsonResponse({ config: body });
      }
      return jsonResponse({});
    });

    const { unmount } = render(
      <TestProviders>
        <MyAISettingsPanel />
      </TestProviders>,
    );

    const predraftSwitch = await screen.findByRole('switch', {
      name: 'Auto Pre-Draft Replies',
    });
    const digestSwitch = screen.getByRole('switch', {
      name: 'Twice-Daily AI Briefs',
    });

    fireEvent.click(predraftSwitch);
    fireEvent.click(digestSwitch);
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => {
      expect(savedPayloads).toHaveLength(1);
    });
    expect(savedPayloads[0]).toMatchObject({
      mode: 'site',
      auto_predraft_enabled: true,
      digest_enabled: true,
    });

    unmount();

    // Verify Sidebar & CommandPalette expose 'feed' and 'digests'
    const onSelectFolder = vi.fn();
    const mockUser: User = {
      id: 'u-1',
      email: 'member@workspace.example',
      display_name: 'Member',
      role: 'member',
      is_active: true,
      totp_enabled: false,
      created_at: '2026-11-29T00:00:00Z',
    };

    render(
      <TestProviders>
        <Sidebar
          user={mockUser}
          accounts={[]}
          labels={[]}
          activeScope="all"
          activeFolder="inbox"
          activeLabelId={null}
          pendingApprovalCount={0}
          aiSidebarOpen={false}
          desktopOpen
          mobileOpen={false}
          onToggleDesktop={vi.fn()}
          onMobileOpenChange={vi.fn()}
          onSelectScope={vi.fn()}
          onSelectFolder={onSelectFolder}
          onSelectLabel={vi.fn()}
          onCompose={vi.fn()}
          onAddAccount={vi.fn()}
          onSyncAccount={vi.fn()}
          onToggleAI={vi.fn()}
          onOpenMCPApprovals={vi.fn()}
          onOpenSettings={vi.fn()}
          onLogout={vi.fn()}
        />
        <CommandPalette
          isOpen
          accounts={[]}
          onOpenChange={vi.fn()}
          onSelectScope={vi.fn()}
          onSelectFolder={onSelectFolder}
          onCompose={vi.fn()}
          onToggleAI={vi.fn()}
          onOpenMCPApprovals={vi.fn()}
          onAddAccount={vi.fn()}
          onOpenSettings={vi.fn()}
        />
      </TestProviders>,
    );

    const feedButtons = screen.getAllByText('The Feed');
    expect(feedButtons.length).toBeGreaterThanOrEqual(2);
    fireEvent.click(feedButtons[0]);
    expect(onSelectFolder).toHaveBeenCalledWith('feed');

    const digestButtons = screen.getAllByText('AI Briefs');
    expect(digestButtons.length).toBeGreaterThanOrEqual(2);
    fireEvent.click(digestButtons[0]);
    expect(onSelectFolder).toHaveBeenCalledWith('digests');

    // Verify subscribeEvents registers 'ai.digest_ready'
    const registeredTypes: string[] = [];
    class FakeEventSource {
      static instances: FakeEventSource[] = [];
      onopen: (() => void) | null = null;
      onerror: (() => void) | null = null;
      listeners = new Map<string, (ev: MessageEvent) => void>();
      constructor(_url: string, _opts?: EventSourceInit) {
        FakeEventSource.instances.push(this);
      }
      addEventListener(type: string, cb: (ev: MessageEvent) => void) {
        registeredTypes.push(type);
        this.listeners.set(type, cb);
      }
      close() {}
    }
    vi.stubGlobal('EventSource', FakeEventSource);

    const received: Array<{ type: string; data: unknown }> = [];
    const unsubscribe = subscribeEvents((type, data) => {
      received.push({ type, data });
    });
    expect(registeredTypes).toContain('ai.digest_ready');
    FakeEventSource.instances[0]?.listeners
      .get('ai.digest_ready')
      ?.({ data: JSON.stringify({ digest_id: 'dig-1', period_label: 'morning' }) } as MessageEvent);
    expect(received).toEqual([
      { type: 'ai.digest_ready', data: { digest_id: 'dig-1', period_label: 'morning' } },
    ]);
    unsubscribe();
  });
});
