import { expect, test, type Locator, type Page, type Route } from '@playwright/test';

test.use({ serviceWorkers: 'block' });

interface RuntimeIssueTracker {
  errors: string[];
  warnings: string[];
}

function trackRuntimeIssues(page: Page): RuntimeIssueTracker {
  const tracker: RuntimeIssueTracker = { errors: [], warnings: [] };

  page.on('pageerror', (err) => {
    tracker.errors.push(`pageerror: ${err.message}`);
  });

  page.on('console', (msg) => {
    const text = msg.text();
    if (msg.type() === 'error') {
      if (text.includes("Blocked script execution in 'about:srcdoc'")) return;
      tracker.errors.push(`console.error: ${text}`);
      return;
    }
    if (msg.type() === 'warning') {
      if (
        text.includes('PressResponder') ||
        text.includes('missingKey') ||
        text.includes('aria-label')
      ) {
        tracker.warnings.push(`console.warn: ${text}`);
      }
    }
  });

  return tracker;
}

function assertNoRuntimeIssues(tracker: RuntimeIssueTracker): void {
  expect(tracker.errors, `Runtime errors:\n${tracker.errors.join('\n')}`).toEqual([]);
  expect(tracker.warnings, `Runtime warnings:\n${tracker.warnings.join('\n')}`).toEqual([]);
}

async function stubEventSource(page: Page): Promise<void> {
  await page.addInitScript(() => {
    class MockEventSource {
      static CONNECTING = 0;
      static OPEN = 1;
      static CLOSED = 2;
      CONNECTING = 0;
      OPEN = 1;
      CLOSED = 2;
      url: string;
      readyState = 1;
      withCredentials = false;
      onopen: ((ev: Event) => void) | null = null;
      onmessage: ((ev: MessageEvent) => void) | null = null;
      onerror: ((ev: Event) => void) | null = null;
      private listeners = new Map<string, Set<EventListenerOrEventListenerObject>>();

      constructor(url: string) {
        this.url = url;
        window.setTimeout(() => {
          const ev = new Event('open');
          this.onopen?.(ev);
          this.listeners.get('open')?.forEach((fn) => {
            if (typeof fn === 'function') fn(ev);
            else fn.handleEvent(ev);
          });
        }, 0);
      }

      addEventListener(type: string, cb: EventListenerOrEventListenerObject) {
        if (!this.listeners.has(type)) this.listeners.set(type, new Set());
        this.listeners.get(type)!.add(cb);
      }

      removeEventListener(type: string, cb: EventListenerOrEventListenerObject) {
        this.listeners.get(type)?.delete(cb);
      }

      close() {
        this.readyState = 2;
      }
    }

    Object.defineProperty(window, 'EventSource', {
      configurable: true,
      writable: true,
      value: MockEventSource,
    });
  });
}

async function fulfillJson(route: Route, body: unknown, status = 200): Promise<void> {
  await route.fulfill({
    status,
    contentType: 'application/json',
    body: JSON.stringify(body),
  });
}

async function auditViewportAndI18n(
  page: Page,
  contextLabel: string,
  options: { expectEnglishOnly?: boolean } = {},
): Promise<void> {
  const result = await page.evaluate(() => {
    const vw = window.innerWidth;
    const docOverflow = document.documentElement.scrollWidth - vw;
    const clipped: Array<{ tag: string; label: string; left: number; right: number }> = [];

    const candidates = document.querySelectorAll<HTMLElement>(
      'button, a[href], input, select, textarea, [role="button"], [role="tab"], [role="switch"]',
    );

    for (const el of candidates) {
      if (el.closest('.sr-only') || el.classList.contains('sr-only')) continue;
      const cs = getComputedStyle(el);
      if (cs.display === 'none' || cs.visibility === 'hidden' || parseFloat(cs.opacity || '1') === 0) {
        continue;
      }
      const rect = el.getBoundingClientRect();
      if (rect.width < 2 || rect.height < 2) continue;

      let hiddenOrScrollable = false;
      let cur: HTMLElement | null = el.parentElement;
      while (cur && cur !== document.documentElement) {
        const acs = getComputedStyle(cur);
        const arect = cur.getBoundingClientRect();
        if (
          acs.display === 'none' ||
          acs.visibility === 'hidden' ||
          parseFloat(acs.opacity || '1') === 0 ||
          cur.getAttribute('aria-hidden') === 'true' ||
          arect.width < 2
        ) {
          hiddenOrScrollable = true;
          break;
        }
        if (
          (acs.overflowX === 'auto' || acs.overflowX === 'scroll') &&
          cur.scrollWidth > cur.clientWidth + 2
        ) {
          hiddenOrScrollable = true;
          break;
        }
        cur = cur.parentElement;
      }
      if (hiddenOrScrollable) continue;

      if (rect.left < -1 || rect.right > vw + 1) {
        const label =
          el.getAttribute('aria-label') ||
          el.textContent?.trim() ||
          el.getAttribute('name') ||
          el.getAttribute('placeholder') ||
          el.tagName;
        clipped.push({
          tag: el.tagName.toLowerCase(),
          label: label.slice(0, 48),
          left: Math.round(rect.left),
          right: Math.round(rect.right),
        });
      }
    }

    const bodyText = document.body.innerText || '';
    const leakedKeys = bodyText.match(/\b(common|auth|mail|settings|billing|admin):[a-zA-Z0-9_.]+\b/g) ?? [];
    const cjkMatches = bodyText.match(/[\u4e00-\u9fff]+/g) ?? [];

    return { vw, docOverflow, clipped, leakedKeys, cjkMatches };
  });

  expect(
    result.docOverflow,
    `[${contextLabel}] horizontal overflow ${result.docOverflow}px (vw=${result.vw})`,
  ).toBeLessThanOrEqual(1);
  expect(
    result.clipped,
    `[${contextLabel}] clipped controls: ${JSON.stringify(result.clipped)}`,
  ).toEqual([]);
  expect(
    result.leakedKeys,
    `[${contextLabel}] raw i18n keys found: ${result.leakedKeys.join(', ')}`,
  ).toEqual([]);

  if (options.expectEnglishOnly) {
    expect(
      result.cjkMatches,
      `[${contextLabel}] unexpected CJK text in English mode: ${result.cjkMatches.join(', ')}`,
    ).toEqual([]);
  }
}

async function setupFullWorkspaceMocks(
  page: Page,
  opts: {
    emptyAccounts?: boolean;
    systemWarnings?: string[];
    onSyncAccount?: (id: string) => void;
    sitePolicyStatus?: number;
    stripeEnabled?: boolean;
    selfHosted?: boolean;
    onCommercialHit?: (path: string) => void;
  } = {},
): Promise<void> {
  const deploymentMode = opts.selfHosted ? 'self_hosted' : 'cloud';
  const billingEnabled = !opts.selfHosted;

  const adminUser = {
    id: 'user-admin-1',
    email: 'admin@example.test',
    display_name: 'Alex Admin',
    role: 'admin',
    is_active: true,
    totp_enabled: false,
    has_password: true,
    email_verified_at: '2026-01-10T08:05:00Z',
    created_at: '2026-01-10T08:00:00Z',
  };

  const accounts = opts.emptyAccounts
    ? []
    : [
        {
          id: 'acc-1',
          user_id: adminUser.id,
          email: 'work@example.test',
          display_name: 'Work Box',
          provider_preset: 'gmail',
          auth_type: 'password',
          imap_host: 'imap.example.test',
          imap_port: 993,
          imap_security: 'tls',
          smtp_host: 'smtp.example.test',
          smtp_port: 465,
          smtp_security: 'tls',
          username: 'work@example.test',
          server_saves_sent: true,
          color_hex: '#0ea5e9',
          sync_status: 'idle',
          created_at: '2026-01-12T08:00:00Z',
        },
        {
          id: 'acc-2',
          user_id: adminUser.id,
          email: 'personal@example.test',
          display_name: 'Personal',
          provider_preset: 'custom',
          auth_type: 'password',
          imap_host: 'mail.example.test',
          imap_port: 993,
          imap_security: 'tls',
          smtp_host: 'smtp.example.test',
          smtp_port: 587,
          smtp_security: 'starttls',
          username: 'personal@example.test',
          server_saves_sent: true,
          color_hex: '#10b981',
          sync_status: 'idle',
          created_at: '2026-01-14T08:00:00Z',
        },
      ];

  const labels = [
    { id: 'lbl-1', name: 'Receipts', color_hex: '#10b981' },
    { id: 'lbl-2', name: 'Priority', color_hex: '#ef4444' },
  ];

  const customFolders = opts.emptyAccounts
    ? []
    : [
        {
          id: 'cf-1',
          account_id: 'acc-1',
          remote_path: 'Projects/Bryfo',
          display_name: 'Projects/Bryfo',
          role: 'custom',
          unread_count: 2,
          total_count: 5,
        },
      ];

  const threads = opts.emptyAccounts
    ? []
    : [
        {
          id: 'thr-1',
          account_id: 'acc-1',
          account_email: 'work@example.test',
          account_name: 'Work Box',
          account_color: '#0ea5e9',
          subject: 'Q4 Security Review & Checklist',
          snippet: 'Please review the attached checklist before the release window.',
          participants: [{ name: 'Jordan Lee', email: 'jordan@example.test' }],
          primary_sender: 'jordan@example.test',
          message_count: 1,
          unread_count: 1,
          is_starred: false,
          has_attachments: false,
          primary_role: 'inbox',
          ai_category: 'primary',
          labels: [labels[0]],
          last_message_at: '2026-11-25T10:00:00Z',
        },
        {
          id: 'thr-2',
          account_id: 'acc-2',
          account_email: 'personal@example.test',
          account_name: 'Personal',
          account_color: '#10b981',
          subject: 'Weekly Design Critique Notes',
          snippet: 'Action items for touch accessibility and dark theme charts.',
          participants: [{ name: 'Taylor Kim', email: 'taylor@example.test' }],
          primary_sender: 'taylor@example.test',
          message_count: 1,
          unread_count: 0,
          is_starred: true,
          has_attachments: false,
          primary_role: 'inbox',
          ai_category: 'updates',
          labels: [],
          last_message_at: '2026-11-24T15:00:00Z',
        },
      ];

  const plans = [
    {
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
      max_recipients_per_email: 10,
      daily_send_limit: 50,
      is_active: true,
      sort_order: 1,
      active_subscribers: 12,
    },
    {
      id: 'pro',
      name: 'Pro',
      description: 'Full AI + Privacy + MCP',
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
      max_recipients_per_email: 50,
      daily_send_limit: 300,
      is_active: true,
      sort_order: 2,
      active_subscribers: 8,
    },
  ];

  const packages = [
    {
      id: 'pack-1k',
      name: '1,000 Credits Pack',
      description: 'Never expires',
      price_cents: 990,
      usd_price_cents: 200,
      credits_amount: 1000,
      bonus_credits: 100,
      is_active: true,
      sort_order: 1,
    },
  ];

  const rules = [
    {
      id: 'rule-1',
      user_id: adminUser.id,
      name: 'Archive CI digests',
      priority: 100,
      enabled: true,
      match_mode: 'all',
      conditions: [{ field: 'from', operator: 'contains', value: '@example.test' }],
      actions: [{ type: 'archive' }],
      created_at: '2026-11-01T00:00:00Z',
      updated_at: '2026-11-01T00:00:00Z',
    },
  ];

  const templates = [
    {
      id: 'tpl-1',
      name: 'Meeting Follow-up',
      subject: 'Next steps',
      body_html: '<p>Thanks for joining today.</p>',
      created_at: '2026-11-01T00:00:00Z',
      updated_at: '2026-11-01T00:00:00Z',
    },
  ];

  const drafts = [
    {
      id: 'drf-1',
      account_id: 'acc-1',
      thread_id: '',
      to: [{ name: 'Jordan Lee', email: 'jordan@example.test' }],
      cc: [],
      bcc: [],
      subject: 'Draft Project Update',
      body_html: '<p>Draft body</p>',
      body_text: 'Draft body',
      attachment_ids: [],
      updated_at: '2026-11-24T12:00:00Z',
    },
  ];

  const tokens = [
    {
      id: 'tok-1',
      name: 'Desktop MCP Client',
      token_prefix: 'bry_tok1',
      scope: 'confirm_write',
      apply_privacy_filter: true,
      created_at: '2026-11-10T09:00:00Z',
    },
  ];

  let personalPrivacyConfig: Record<string, unknown> = {
    enabled: false,
    mode: '',
    allowlist: ['billing@example.test'],
    custom_rules: [],
  };

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const p = url.pathname;
    const m = req.method();

    if (
      opts.selfHosted &&
      ((p.startsWith('/api/v1/billing/') && p !== '/api/v1/billing/summary') ||
        /^\/api\/v1\/admin\/(orders|plans|packages|redeem-codes|payments|ai\/pricing)/.test(p) ||
        /^\/api\/v1\/admin\/users\/[^/]+\/(credits|plan|ledger)$/.test(p))
    ) {
      opts.onCommercialHit?.(p);
      return fulfillJson(
        route,
        {
          code: 'BILLING_DISABLED',
          error: 'Commercial billing is disabled in self_hosted mode',
        },
        403,
      );
    }

    if (p === '/api/v1/auth/me') return fulfillJson(route, { user: adminUser });
    if (p === '/api/v1/auth/providers') {
      return fulfillJson(route, {
        password_enabled: true,
        oidc_enabled: false,
        oidc_provider_name: '',
        deployment_mode: deploymentMode,
        billing_enabled: billingEnabled,
        open_registration: true,
        require_email_verify: true,
        system_smtp_configured: true,
        maintenance_banner: '',
      });
    }
    if (p === '/api/v1/accounts') return fulfillJson(route, { accounts });
    if (p === '/api/v1/accounts/presets') {
      return fulfillJson(route, {
        presets: [
          {
            id: 'gmail',
            name: 'Gmail',
            imap_host: 'imap.gmail.com',
            imap_port: 993,
            imap_security: 'tls',
            smtp_host: 'smtp.gmail.com',
            smtp_port: 465,
            smtp_security: 'tls',
            server_saves_sent: true,
            default_color: '#ea4335',
            hint: 'Use an App Password for IMAP/SMTP access.',
          },
          {
            id: 'custom',
            name: 'Custom IMAP',
            imap_host: '',
            imap_port: 993,
            imap_security: 'tls',
            smtp_host: '',
            smtp_port: 465,
            smtp_security: 'tls',
            server_saves_sent: true,
            default_color: '#6366f1',
            hint: '',
          },
        ],
      });
    }
    if (p === '/api/v1/accounts/oauth/providers') return fulfillJson(route, { providers: [] });
    if (/^\/api\/v1\/accounts\/[^/]+\/sync$/.test(p) && m === 'POST') {
      const id = p.split('/')[4] ?? '';
      opts.onSyncAccount?.(id);
      return fulfillJson(route, { queued: true });
    }
    if (p === '/api/v1/threads/unread-summary' || p === '/api/v1/unread') {
      return fulfillJson(route, {
        total_inbox: opts.emptyAccounts ? 0 : 1,
        by_account: opts.emptyAccounts ? {} : { 'acc-1': 1 },
        by_role: { inbox: opts.emptyAccounts ? 0 : 1 },
        total_by_role: { inbox: opts.emptyAccounts ? 0 : 2 },
      });
    }
    if (p === '/api/v1/threads') return fulfillJson(route, { threads });
    if (p.startsWith('/api/v1/threads/') && p.endsWith('/notes')) {
      if (m === 'POST') {
        return fulfillJson(route, {
          note: {
            id: 'note-1',
            thread_id: 'thr-1',
            content: 'Verified mobile view',
            color: 'default',
            is_pinned: false,
            created_at: '2026-11-25T10:05:00Z',
            updated_at: '2026-11-25T10:05:00Z',
          },
        });
      }
      return fulfillJson(route, { notes: [] });
    }
    if (/^\/api\/v1\/threads\/thr-\d+$/.test(p)) {
      const thread = threads.find((t) => p.endsWith(t.id)) ?? threads[0];
      return fulfillJson(route, {
        thread,
        drafts: [],
        messages: thread
          ? [
              {
                id: 'msg-1',
                account_id: thread.account_id,
                thread_id: thread.id,
                folder_id: 'fld-inbox',
                rfc_message_id: '<msg-1@example.test>',
                in_reply_to: '',
                references: [],
                from_name: 'Jordan Lee',
                from_email: 'jordan@example.test',
                to: [{ name: 'Alex Admin', email: 'work@example.test' }],
                cc: [],
                subject: thread.subject,
                body_text: thread.snippet,
                body_html: `<p>${thread.snippet}</p>`,
                is_read: false,
                is_starred: false,
                sent_at: '2026-11-25T10:00:00Z',
                attachments: [],
              },
            ]
          : [],
      });
    }
    if (p === '/api/v1/folders') return fulfillJson(route, { folders: customFolders });
    if (p === '/api/v1/labels') return fulfillJson(route, { labels });
    if (p === '/api/v1/contacts') {
      return fulfillJson(route, {
        contacts: [
          {
            id: 'cnt-1',
            email: 'jordan@example.test',
            display_name: 'Jordan Lee',
            interaction_count: 7,
            last_contacted_at: '2026-11-24T10:00:00Z',
            notes: 'Security lead',
            created_at: '2026-11-01T00:00:00Z',
            updated_at: '2026-11-24T10:00:00Z',
          },
        ],
      });
    }
    if (p === '/api/v1/rules') return fulfillJson(route, { rules });
    if (p === '/api/v1/privacy/trusted-senders') return fulfillJson(route, { trusted_senders: [] });
    if (p === '/api/v1/templates') return fulfillJson(route, { templates });
    if (p === '/api/v1/drafts') return fulfillJson(route, { drafts });
    if (p === '/api/v1/messages/scheduled') return fulfillJson(route, { scheduled: [] });
    if (p === '/api/v1/push/preferences') {
      return fulfillJson(route, {
        preferences: {
          enabled: false,
          primary_only: true,
          hide_preview: false,
          quiet_hours_start: '',
          quiet_hours_end: '',
          disabled_account_ids: [],
        },
      });
    }
    if (p === '/api/v1/aliases/provider') {
      return fulfillJson(route, { configured: false, has_api_key: false });
    }
    if (p === '/api/v1/aliases') return fulfillJson(route, { aliases: [] });
    if (p === '/api/v1/security/sessions') {
      return fulfillJson(route, {
        sessions: [
          {
            session_id_hash: 'sess-hash-current',
            user_id: adminUser.id,
            ip_address: '198.51.100.10',
            last_used_ip: '198.51.100.10',
            user_agent: 'Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0',
            login_method: 'password',
            created_at: '2026-11-25T08:00:00Z',
            last_active_at: '2026-11-25T10:00:00Z',
            expires_at: '2026-12-25T08:00:00Z',
            is_current: true,
          },
        ],
      });
    }
    if (p === '/api/v1/mcp/tokens') {
      return fulfillJson(route, { tokens, allow_mcp: true, billing_enabled: billingEnabled });
    }
    if (p === '/api/v1/mcp/pending') return fulfillJson(route, { actions: [] });
    if (p === '/api/v1/ai/status') {
      return fulfillJson(route, {
        configured: true,
        site_configured: true,
        mode: 'site',
        allow_byok: true,
        embedding_configured: false,
        chat_model: 'gpt-4o-mini',
        classify_model: 'gpt-4o-mini',
      });
    }
    if (p === '/api/v1/ai/conversations') {
      return fulfillJson(route, {
        conversations: [
          {
            id: 'conv-1',
            title: 'Recent Inbox Summary',
            created_at: '2026-11-25T08:00:00Z',
            updated_at: '2026-11-25T08:00:00Z',
          },
        ],
      });
    }
    if (p === '/api/v1/ai/conversations/conv-1') {
      return fulfillJson(route, {
        conversation: {
          id: 'conv-1',
          title: 'Recent Inbox Summary',
          created_at: '2026-11-25T08:00:00Z',
          updated_at: '2026-11-25T08:00:00Z',
        },
        messages: [
          { id: 'm1', role: 'user', content: 'Summarize my inbox', created_at: '2026-11-25T08:00:00Z' },
          { id: 'm2', role: 'assistant', content: '1 unread security review thread.', created_at: '2026-11-25T08:01:00Z' },
        ],
      });
    }
    if (p === '/api/v1/ai/my-config') {
      return fulfillJson(route, {
        config: {
          user_id: adminUser.id,
          mode: 'site',
          site_chat_model: 'gpt-4o-mini',
          byok_base_url: '',
          byok_has_api_key: false,
          byok_chat_model: '',
          byok_classify_model: '',
          byok_user_agent: '',
          allow_byok: true,
        },
        site_models: [
          {
            model_id: 'gpt-4o-mini',
            display_name: 'GPT-4o Mini',
            enabled: true,
            min_plan_id: 'free',
            input_credits_per_1m: 150,
            output_credits_per_1m: 600,
            min_charge_credits: 1,
            classify_fixed_credits: 1,
            is_default_chat: true,
            is_default_classify: true,
          },
        ],
      });
    }
    if (p === '/api/v1/privacy/my-config') {
      if (m === 'PUT') {
        personalPrivacyConfig = JSON.parse(req.postData() || '{}') as Record<string, unknown>;
      }
      return fulfillJson(route, {
        config: personalPrivacyConfig,
        allow_personal_privacy: true,
        billing_enabled: billingEnabled,
      });
    }
    if (p === '/api/v1/billing/summary') {
      return fulfillJson(route, {
        deployment_mode: deploymentMode,
        billing_enabled: billingEnabled,
        stripe_enabled: Boolean(opts.stripeEnabled),
        payment_providers: [{ provider: 'epay', channels: ['alipay', 'wxpay'] }],
        entitlements: {
          deployment_mode: deploymentMode,
          billing_enabled: billingEnabled,
          in_grace_period: false,
          plan: plans[0],
          subscription: {
            user_id: adminUser.id,
            plan_id: 'free',
            status: 'active',
            current_period_start: '2026-11-01T00:00:00Z',
            monthly_classify_used: 12,
            monthly_classify_reset_at: '2026-12-01T00:00:00Z',
          },
          wallet: {
            user_id: adminUser.id,
            paid_credits: 1000,
            bonus_credits: 100,
            total_credits: 1100,
            updated_at: '2026-11-25T08:00:00Z',
          },
          buckets: [],
          storage_used_bytes: 12 * 1024 * 1024,
          storage_quota_bytes: plans[0].storage_quota_bytes,
          ondemand_threshold_bytes: 5 * 1024 * 1024,
          connected_accounts_count: accounts.length,
        },
      });
    }
    if (p === '/api/v1/billing/plans') return fulfillJson(route, { plans });
    if (p === '/api/v1/billing/packages') {
      return fulfillJson(route, { packages });
    }
    if (p === '/api/v1/billing/orders') return fulfillJson(route, { orders: [] });
    if (p === '/api/v1/billing/ledger') return fulfillJson(route, { entries: [] });
    if (p === '/api/v1/billing/plan/preview') {
      const body = JSON.parse(req.postData() || '{}') as {
        target_plan_id?: string;
        billing_cycle?: string;
        currency?: string;
      };
      const isUsd = String(body.currency || '').toUpperCase() === 'USD';
      const isYearly = body.billing_cycle === 'yearly';
      const baseCents = isUsd ? (isYearly ? 5000 : 500) : isYearly ? 29000 : 2900;
      const days = isYearly ? 365 : 30;
      return fulfillJson(route, {
        preview: {
          current_plan_id: 'free',
          target_plan_id: body.target_plan_id || 'pro',
          billing_cycle: isYearly ? 'yearly' : 'monthly',
          currency: isUsd ? 'USD' : 'CNY',
          change_type: 'upgrade',
          base_price_cents: baseCents,
          proration_credit_cents: 0,
          payable_cents: baseCents,
          remaining_days: days,
          effective_immediate: true,
          target_plan_days: days,
        },
      });
    }
    if (p === '/api/v1/admin/site-policy') {
      if (opts.sitePolicyStatus && opts.sitePolicyStatus >= 400) {
        return fulfillJson(route, { error: 'Policy unavailable' }, opts.sitePolicyStatus);
      }
      return fulfillJson(route, {
        policy: {
          open_registration: true,
          require_email_verify: true,
          deployment_mode: deploymentMode,
          billing_enabled: billingEnabled,
          turnstile_configured: false,
          system_smtp_configured: true,
          sentry_configured: false,
          oidc_enabled: false,
          oidc_auto_register: false,
          idle_active_window_minutes: 15,
          maintenance_banner: '',
          breakers: {
            emergency_read_only: false,
            outbound_smtp_paused: false,
            mcp_disabled: false,
            ai_disabled: false,
            register_paused: false,
          },
        },
      });
    }
    if (p === '/api/v1/admin/overview') {
      return fulfillJson(route, {
        deployment_mode: deploymentMode,
        billing_enabled: billingEnabled,
        total_users: 42,
        active_mail_accounts: 64,
        ai_requests_7d: 320,
        credits_charged_7d: 1850,
        revenue_30d_cents: 58000,
        revenue_30d_cny_cents: 58000,
        revenue_30d_usd_cents: 0,
        total_storage_used_bytes: 200 * 1024 * 1024,
        remote_attachments_count: 14,
        trend: [
          { date: '11-23', revenue_cents: 2900, revenue_cny_cents: 2900, revenue_usd_cents: 0, credits_used: 410, new_users: 3 },
          { date: '11-24', revenue_cents: 5800, revenue_cny_cents: 5800, revenue_usd_cents: 0, credits_used: 520, new_users: 5 },
          { date: '11-25', revenue_cents: 2900, revenue_cny_cents: 2900, revenue_usd_cents: 0, credits_used: 480, new_users: 4 },
        ],
      });
    }
    if (p === '/api/v1/admin/users') {
      return fulfillJson(route, {
        users: [
          {
            ...adminUser,
            plan_id: 'pro',
            total_credits: 1100,
            paid_credits: 1000,
            bonus_credits: 100,
            mail_account_count: accounts.length,
            storage_used_bytes: 12 * 1024 * 1024,
            last_active_at: '2026-11-25T10:00:00Z',
          },
        ],
        total: 1,
        limit: 50,
        offset: 0,
      });
    }
    if (/^\/api\/v1\/admin\/users\/[^/]+\/mail-accounts$/.test(p)) {
      return fulfillJson(route, { accounts });
    }
    if (/^\/api\/v1\/admin\/users\/[^/]+\/mail-accounts\/[^/]+\/sync$/.test(p) && m === 'POST') {
      return fulfillJson(route, { queued: true });
    }
    if (/^\/api\/v1\/admin\/users\/[^/]+\/sessions$/.test(p)) {
      return fulfillJson(route, {
        sessions: [
          {
            session_id_hash: 'sess-hash-current',
            user_id: adminUser.id,
            ip_address: '198.51.100.10',
            last_used_ip: '198.51.100.10',
            user_agent: 'Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0',
            login_method: 'password',
            created_at: '2026-11-25T08:00:00Z',
            last_active_at: '2026-11-25T10:00:00Z',
            expires_at: '2026-12-25T08:00:00Z',
            is_current: true,
          },
        ],
      });
    }
    if (/^\/api\/v1\/admin\/users\/[^/]+\/mcp-tokens$/.test(p)) {
      return fulfillJson(route, { tokens });
    }
    if (/^\/api\/v1\/admin\/users\/[^/]+\/verify-email$/.test(p) && m === 'POST') {
      return fulfillJson(route, { ok: true });
    }
    if (/^\/api\/v1\/admin\/users\/[^/]+\/ledger$/.test(p)) {
      return fulfillJson(route, { entries: [] });
    }
    if (p === '/api/v1/admin/invites') return fulfillJson(route, { invites: [] });
    if (p === '/api/v1/admin/security/posture') {
      return fulfillJson(route, {
        posture: {
          window_hours: 24,
          generated_at: '2026-11-25T10:00:00Z',
          failed_logins_24h: 0,
          ssrf_blocked_24h: 0,
          idor_scan_suspected_24h: 0,
          verification_lockouts_24h: 0,
          active_admin_sessions: 1,
          active_blocklist_rules: 0,
        },
      });
    }
    if (p === '/api/v1/admin/security/blocklist') {
      return fulfillJson(route, { entries: [] });
    }
    if (p === '/api/v1/admin/security/alerts') {
      return fulfillJson(route, {
        config: { webhook_url: '', alert_email: '', enabled: false },
      });
    }
    if (p === '/api/v1/admin/security/oidc') {
      return fulfillJson(route, {
        config: {
          enabled: false,
          auto_register: false,
          provider_name: 'Enterprise SSO',
          issuer_url: '',
          client_id: '',
          client_secret_set: false,
          redirect_url: 'https://mail.example.test/api/v1/auth/oidc/callback',
          source: 'env',
        },
      });
    }
    if (p === '/api/v1/admin/security/oauth') {
      return fulfillJson(route, {
        config: {
          google_client_id: '',
          google_secret_set: false,
          google_redirect_url: 'https://mail.example.test/api/v1/accounts/oauth/google/callback',
          microsoft_client_id: '',
          microsoft_secret_set: false,
          microsoft_redirect_url:
            'https://mail.example.test/api/v1/accounts/oauth/microsoft/callback',
          source: 'env',
        },
      });
    }
    if (p === '/api/v1/admin/security/turnstile') {
      return fulfillJson(route, {
        config: {
          site_key: '',
          secret_set: false,
          source: 'env',
        },
      });
    }
    if (p === '/api/v1/admin/smtp/config') {
      return fulfillJson(route, {
        config: {
          host: 'smtp.example.test',
          port: 465,
          username: 'noreply@example.test',
          has_password: true,
          from: 'Bryfo <noreply@example.test>',
          security: 'tls',
          source: 'env',
        },
      });
    }
    if (p === '/api/v1/admin/audit-logs/actions') {
      return fulfillJson(route, { actions: ['admin.login', 'security.ssrf.blocked'] });
    }
    if (p === '/api/v1/admin/audit-logs') {
      return fulfillJson(route, {
        logs: [
          {
            id: 'aud-1',
            actor_email: adminUser.email,
            action: 'admin.login',
            target_type: 'user',
            target_id: adminUser.id,
            ip_address: '198.51.100.10',
            user_agent: 'Playwright',
            status: 'success',
            created_at: '2026-11-25T09:00:00Z',
          },
        ],
        total: 1,
        limit: 50,
        offset: 0,
      });
    }
    if (p === '/api/v1/admin/orders') {
      return fulfillJson(route, {
        orders: [
          {
            id: 'ord-1',
            order_no: 'ORD-20261125-001',
            invoice_no: 'INV-001',
            user_id: adminUser.id,
            user_email: adminUser.email,
            provider: 'epay',
            channel: 'alipay',
            currency: 'CNY',
            product_type: 'plan_monthly',
            product_id: 'pro',
            amount_cents: 2900,
            credits_granted: 0,
            plan_days: 30,
            status: 'paid',
            paid_at: '2026-11-25T08:00:00Z',
            expires_at: '2026-11-25T08:30:00Z',
            created_at: '2026-11-25T07:59:00Z',
          },
        ],
        total: 1,
        limit: 50,
        offset: 0,
      });
    }
    if (p === '/api/v1/admin/payments/config') {
      return fulfillJson(route, {
        config: {
          epay: { enabled: true, gateway_url: 'https://pay.example.test', pid: '1001', notify_url: '', return_url: '', has_key: true },
          alipay: { enabled: false, is_prod: false, app_id: '', notify_url: '', return_url: '' },
          wxpay: { enabled: false, mch_id: '', app_id: '', serial_no: '', notify_url: '' },
          stripe: {
            enabled: false,
            publishable_key: '',
            has_secret_key: false,
            has_webhook_secret: false,
            currency: 'usd',
            success_url: '',
            cancel_url: '',
            portal_return_url: '',
          },
        },
      });
    }
    if (p === '/api/v1/admin/plans') return fulfillJson(route, { plans });
    if (p === '/api/v1/admin/packages') return fulfillJson(route, { packages });
    if (p === '/api/v1/admin/redeem-codes') return fulfillJson(route, { codes: [], total: 0, limit: 50, offset: 0 });
    if (p === '/api/v1/admin/ai/pricing') {
      return fulfillJson(route, {
        models: [
          {
            model_id: 'gpt-4o-mini',
            display_name: 'GPT-4o Mini',
            enabled: true,
            min_plan_id: 'free',
            input_credits_per_1m: 150,
            output_credits_per_1m: 600,
            min_charge_credits: 1,
            classify_fixed_credits: 1,
            is_default_chat: true,
            is_default_classify: true,
          },
        ],
      });
    }
    if (p === '/api/v1/admin/ai/config') {
      return fulfillJson(route, {
        config: {
          base_url: 'https://api.example.test/v1',
          has_api_key: true,
          chat_model: 'gpt-4o-mini',
          classify_model: 'gpt-4o-mini',
          user_agent: '',
          embedding_base_url: '',
          has_embedding_api_key: false,
          embedding_model: '',
          embedding_user_agent: '',
        },
        default_user_agent: 'bryfo/1.0',
        catalog: { source: 'builtin', version: '2026-11', provider_count: 1, model_count: 1 },
        chat_model_meta: { matched: false, catalog_version: '2026-11' },
        classify_model_meta: { matched: false, catalog_version: '2026-11' },
      });
    }
    if (p === '/api/v1/admin/ai/embeddings') return fulfillJson(route, { models: [] });
    if (p === '/api/v1/admin/ai/usage') {
      return fulfillJson(route, {
        days: 30,
        totals: {
          calls: 10,
          prompt_tokens: 1200,
          completion_tokens: 400,
          total_tokens: 1600,
          privacy_hits: 2,
          error_calls: 0,
          error_rate: 0,
          avg_latency_ms: 420,
        },
        by_day: [],
        by_feature: [],
        by_model: [],
        by_error_code: [],
        top_users: [],
        limits: { daily_chat_limit: 0, daily_classify_limit: 0 },
      });
    }
    if (p === '/api/v1/admin/privacy/config') {
      return fulfillJson(route, {
        config: {
          enabled: true,
          mode: 'obfuscate',
          apply_to_upstream: true,
          observability_retention: 'surrogate',
          archive_retention: 'surrogate',
          scopes: { chat: true, classify: true, embedding_mode: 'high_risk_only' },
          allowlist: [],
          rules: [],
          ner_endpoint: '',
        },
      });
    }
    if (p === '/api/v1/admin/privacy/stats') {
      return fulfillJson(route, { days: 7, total_hits: 0, by_kind: {}, by_feature: {}, daily: [] });
    }
    if (p === '/api/v1/admin/system/status') {
      return fulfillJson(route, {
        status: 'degraded',
        collected_at: '2026-11-25T15:52:00Z',
        runtime: {
          go_version: 'go1.26.1',
          started_at: '2026-11-25T13:45:00Z',
          uptime_seconds: 7620,
          goroutines: 40,
          num_cpu: 8,
          alloc_bytes: 8400000,
          heap_alloc_bytes: 8400000,
          heap_inuse_bytes: 12000000,
          heap_idle_bytes: 4000000,
          heap_objects: 12000,
          sys_bytes: 35200000,
          gc_cycles: 74,
          gc_pause_total_ms: 12,
        },
        database: {
          healthy: true,
          total_size_bytes: 24 * 1024 * 1024,
          pool_total_conns: 16,
          pool_acquired_conns: 1,
          pool_idle_conns: 4,
          pool_max_conns: 16,
          active_connections: 1,
          connections_by_state: { idle: 4, active: 1 },
          tables: [],
        },
        valkey: {
          healthy: true,
          used_memory_bytes: 1900000,
          used_memory_rss_bytes: 3800000,
          used_memory_peak_bytes: 2500000,
          maxmemory_bytes: 384 * 1024 * 1024,
          memory_usage_ratio: 0.005,
          maxmemory_policy: 'noeviction',
          connected_clients: 4,
          db_keys: 83,
          aof_enabled: true,
          uptime_seconds: 7620,
        },
        queues: {
          healthy: true,
          queues: [
            {
              name: 'default',
              pending: 0,
              active: 0,
              scheduled: 0,
              retry: 0,
              archived: opts.systemWarnings?.length ? 2 : 0,
              completed: 10,
              aggregating: 0,
              processed_today: 10,
              failed_today: 0,
              processed_total: 10,
              failed_total: 0,
              memory_usage_bytes: 1024,
              latency_seconds: 0.01,
              paused: false,
            },
          ],
          recent_failed_tasks: [],
        },
        imap_idle: {
          worker_running: true,
          online_connections: accounts.length,
          total_accounts: accounts.length,
          active_accounts: accounts.length,
          accounts_by_status: { idle: accounts.length },
          recent_sync_errors: [],
        },
        blob_storage: {
          dir: '/var/lib/bryfo/blobs',
          total_bytes: 199 * 1024 * 1024,
          file_count: 942,
          fs_total_bytes: 4000 * 1024 * 1024 * 1024,
          fs_available_bytes: 3663 * 1024 * 1024 * 1024,
          fs_used_ratio: 0.08,
          scanned_at: '2026-11-25T15:52:00Z',
        },
        warnings: opts.systemWarnings ?? [],
      });
    }
    if (p === '/api/v1/admin/infra/storage') {
      return fulfillJson(route, {
        dedup: {
          backend: 'local',
          unique_objects: 942,
          total_references: 1120,
          stored_bytes: 199 * 1024 * 1024,
          logical_bytes: 260 * 1024 * 1024,
          saved_bytes: 61 * 1024 * 1024,
          ephemeral_objects: 3,
        },
        ondemand_threshold_bytes: 5 * 1024 * 1024,
      });
    }
    if (p === '/api/v1/admin/infra/storage-config') {
      return fulfillJson(route, {
        config: {
          backend: 'local',
          s3_endpoint: '',
          s3_bucket: '',
          s3_region: 'auto',
          s3_access_key_id: '',
          s3_secret_set: false,
          s3_force_path_style: false,
          s3_presign_download: false,
          ondemand_threshold_bytes: 5 * 1024 * 1024,
          source: 'env',
        },
      });
    }
    if (p === '/api/v1/admin/infra/observability') {
      return fulfillJson(route, {
        config: {
          log_level: 'info',
          sentry_dsn_masked: '',
          sentry_configured: false,
          metrics_token_set: true,
          idle_active_window_minutes: 30,
          idle_offline_poll_interval_minutes: 15,
          source: 'env',
        },
      });
    }
    if (p === '/api/v1/admin/mailserver/config') {
      return fulfillJson(route, {
        capabilities: {
          mode: deploymentMode,
          enabled: true,
          external_client_allowed: deploymentMode === 'self_hosted',
        },
        provider_id: 'stalwart-default',
        admin_secret_set: true,
        config: {
          enabled: true,
          provider_kind: 'sidecar',
          public_hostname: 'mx.example.test',
          public_ipv4: '203.0.113.10',
          jmap_base_url: 'http://stalwart:8080',
          jmap_auth: 'basic',
          admin_username: 'admin',
          internal_imap: { host: 'stalwart', port: 993, security: 'tls' },
          internal_smtp: { host: 'stalwart', port: 465, security: 'tls' },
          external_client:
            deploymentMode === 'self_hosted'
              ? {
                  imap: { host: 'mx.example.test', port: 993, security: 'tls' },
                  smtp: { host: 'mx.example.test', port: 465, security: 'tls' },
                }
              : null,
        },
      });
    }
    if (p === '/api/v1/admin/mailserver/domains') {
      return fulfillJson(route, {
        items: [
          {
            id: 'dom-1',
            domain: 'mail.example.test',
            status: 'active',
            allocation_mode: 'self_claim',
            min_plan_id: 'free',
            max_mailboxes_per_user: 2,
            default_quota_bytes: 1024 * 1024 * 1024,
            custom_reserved_localparts: ['admin', 'postmaster'],
            is_active: true,
            dkim_algorithm: 'ed25519',
            dkim_selector: 'bryfo',
            dns_verified: true,
            dns_verified_at: '2026-11-20T08:00:00Z',
            dns_checked_at: '2026-11-25T08:00:00Z',
            dns_records: [],
            created_at: '2026-11-20T08:00:00Z',
            updated_at: '2026-11-25T08:00:00Z',
          },
        ],
        next_offset: null,
      });
    }
    if (
      p === '/api/v1/admin/mailserver/mailboxes' ||
      p === '/api/v1/admin/mailserver/cleanup-tasks' ||
      p === '/api/v1/admin/mailserver/operations'
    ) {
      return fulfillJson(route, { items: [], next_offset: null });
    }
    if (p === '/api/v1/mailserver/claimable-domains') {
      return fulfillJson(route, {
        capabilities: {
          mode: deploymentMode,
          enabled: false,
          external_client_allowed: deploymentMode === 'self_hosted',
        },
        domains: [],
      });
    }

    return fulfillJson(route, { ok: true });
  });
}

test.describe('Comprehensive UI/UX Expert Audit Suite', () => {
  test('1. AuthPage: 390x844 overflow guard, forgot shortcut, TOTP back button, theme & i18n', async ({
    page,
  }) => {
    await stubEventSource(page);
    const tracker = trackRuntimeIssues(page);

    await page.route('**/api/v1/**', async (route) => {
      const url = new URL(route.request().url());
      if (url.pathname === '/api/v1/auth/me') return fulfillJson(route, { user: null });
      if (url.pathname === '/api/v1/auth/providers') {
        return fulfillJson(route, {
          password_enabled: true,
          oidc_enabled: false,
          oidc_provider_name: '',
          open_registration: true,
          require_email_verify: true,
          system_smtp_configured: true,
        });
      }
      if (url.pathname === '/api/v1/auth/login') {
        return fulfillJson(route, { totp_required: true });
      }
      return fulfillJson(route, {});
    });

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/auth/login', { waitUntil: 'networkidle' });
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await auditViewportAndI18n(page, 'Auth Login Mobile EN', { expectEnglishOnly: true });

    // Theme switcher on AuthPage
    await page.getByRole('radio', { name: 'Dark' }).click();
    await expect(page.locator('html')).toHaveClass(/dark/);
    await page.getByRole('radio', { name: 'Light' }).click();

    // Forgot password link switches to reset password tab & fits cleanly on 390px
    await page.getByRole('button', { name: 'Forgot password?' }).click();
    await expect(page.locator('input[name="verify_code"]')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Send code' })).toBeVisible();
    await auditViewportAndI18n(page, 'Auth Forgot Mobile EN', { expectEnglishOnly: true });

    // Sign up tab with verify_code + Send code fits cleanly at 390x844 in EN and zh-CN
    await page.getByRole('tab', { name: 'Sign up' }).click();
    await auditViewportAndI18n(page, 'Auth SignUp Mobile EN', { expectEnglishOnly: true });

    await page.getByRole('button', { name: /Language|界面语言/ }).click();
    await page.getByRole('menuitemradio', { name: '简体中文' }).click();
    await auditViewportAndI18n(page, 'Auth SignUp Mobile zh-CN');

    // Switch back to EN & Sign in -> TOTP step -> Back to sign in
    await page.getByRole('button', { name: /Language|界面语言/ }).click();
    await page.getByRole('menuitemradio', { name: 'English' }).click();
    await page.getByRole('tab', { name: 'Sign in' }).click();
    await page.locator('input[name="email"]').fill('user@example.test');
    await page.locator('input[name="password"]').fill('correct-horse-battery');
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();

    await expect(page.locator('input[name="totp_code"]')).toBeVisible();
    await auditViewportAndI18n(page, 'Auth TOTP Mobile EN', { expectEnglishOnly: true });
    await page.getByRole('button', { name: 'Back to sign in' }).click();
    await expect(page.locator('input[name="totp_code"]')).toBeHidden();

    // Desktop check
    await page.setViewportSize({ width: 1440, height: 900 });
    await auditViewportAndI18n(page, 'Auth Desktop EN', { expectEnglishOnly: true });

    assertNoRuntimeIssues(tracker);
  });

  test('2. Onboarding & AddAccountModal: mobile 390x844 responsive grid with expanded advanced config', async ({
    page,
  }) => {
    await stubEventSource(page);
    const tracker = trackRuntimeIssues(page);
    await setupFullWorkspaceMocks(page, { emptyAccounts: true });

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/mail', { waitUntil: 'networkidle' });
    await auditViewportAndI18n(page, 'Onboarding Mobile EN', { expectEnglishOnly: true });

    await page.getByRole('button', { name: 'Connect mailbox' }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();

    await dialog.getByRole('button', { name: /Advanced/i }).click();
    await expect(dialog.locator('input[name="imap_host"]')).toBeVisible();
    await auditViewportAndI18n(page, 'AddAccountModal Advanced Mobile EN', { expectEnglishOnly: true });

    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();

    assertNoRuntimeIssues(tracker);
  });

  test('3. Mail Workspace Mobile (390x844) & Desktop (1440x900): drawers, sync, touch batch select, ThreadView & modals', async ({
    page,
  }) => {
    test.setTimeout(60_000);
    await stubEventSource(page);
    const tracker = trackRuntimeIssues(page);
    const syncedAccounts: string[] = [];
    await setupFullWorkspaceMocks(page, {
      onSyncAccount: (id) => syncedAccounts.push(id),
    });

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/mail', { waitUntil: 'networkidle' });
    await expect(page.getByText('Q4 Security Review & Checklist')).toBeVisible();
    await auditViewportAndI18n(page, 'Mail Inbox Mobile EN', { expectEnglishOnly: true });

    // Mobile visible Refresh/Sync button triggers sync
    await page.locator('button[aria-label="Sync mail"]').click();
    await expect.poll(() => syncedAccounts.length).toBeGreaterThanOrEqual(2);

    // Open Left Navigation Drawer -> verify touch-visible account sync & custom folder actions + bottom Settings click
    await page.locator('button[aria-label="Expand sidebar"]').click();
    const navDrawer = page.getByRole('dialog', { name: 'Navigation menu' });
    await expect(navDrawer).toBeVisible();
    await expect(page.locator('[data-slot="drawer-content"]')).not.toHaveAttribute('data-entering', 'true');
    await page.waitForTimeout(300);
    await expect(navDrawer.getByRole('button', { name: 'Sync now' }).first()).toHaveCSS('opacity', '1');
    await expect(navDrawer.getByRole('button', { name: 'Rename' }).first()).toHaveCSS('opacity', '1');
    await auditViewportAndI18n(page, 'Mobile Sidebar Drawer EN', { expectEnglishOnly: true });

    // Clicking bottom Settings closes Drawer and opens Settings cleanly
    await navDrawer.getByRole('button', { name: 'Settings' }).click();
    const settingsDialog = page.getByRole('dialog', { name: 'Settings' });
    await expect(settingsDialog).toBeVisible();
    await expect(navDrawer).toBeHidden();
    await page.keyboard.press('Escape');
    await expect(settingsDialog).toBeHidden();

    // Open AI Sidebar Drawer on mobile -> verify delete conversation opens AlertDialog confirmation
    await page.getByRole('button', { name: 'AI Mail Assistant' }).click();
    const aiDialog = page.getByRole('dialog', { name: 'AI Mail Assistant' });
    await expect(aiDialog).toBeVisible();
    const deleteChatBtn = aiDialog.locator('button[aria-label="Delete conversation"]');
    await expect(deleteChatBtn).toBeVisible();
    await deleteChatBtn.click();
    const deleteConfirm = page.getByRole('alertdialog');
    await expect(deleteConfirm).toBeVisible();
    await deleteConfirm.getByRole('button', { name: 'Cancel' }).click();
    await expect(deleteConfirm).toBeHidden();
    await page.keyboard.press('Escape');
    await expect(aiDialog).toBeHidden();

    // Touch batch select: tapping first checkbox reveals persistent batch checkboxes on remaining rows
    const rowCheckboxes = page.getByRole('checkbox', { name: /^Select /i });
    await expect(rowCheckboxes).toHaveCount(2);
    await rowCheckboxes.first().click({ force: true });
    const secondWrapperOpacity = await rowCheckboxes
      .nth(1)
      .evaluate((el) => getComputedStyle(el.parentElement!).opacity);
    expect(secondWrapperOpacity).toBe('1');
    await rowCheckboxes.first().click({ force: true });

    // Open ThreadView on mobile & verify reply button
    await page.getByText('Q4 Security Review & Checklist').click();
    await expect(page.getByRole('button', { name: 'Reply' }).first()).toBeVisible();
    await auditViewportAndI18n(page, 'ThreadView Mobile EN', { expectEnglishOnly: true });

    // Switch to Desktop for Compose & CommandPalette
    await page.setViewportSize({ width: 1440, height: 900 });
    await auditViewportAndI18n(page, 'Mail Desktop Split EN', { expectEnglishOnly: true });

    // Verify single unread dot rule, multi-account mailbox pill, non-overlapping Line 1 quick actions, and hover Tooltip
    const unreadRow = page.locator('[data-slot="thread-row"]').filter({ hasText: 'Q4 Security Review & Checklist' }).first();
    const readRow = page.locator('[data-slot="thread-row"]').filter({ hasText: 'Weekly Design Critique Notes' }).first();
    await expect(unreadRow.locator('[aria-label="Unread"]')).toHaveCount(1);
    await expect(readRow.locator('[aria-label="Unread"]')).toHaveCount(0);
    await expect(unreadRow.locator('[aria-label="Mailbox: work@example.test"]')).toBeVisible();
    await expect(readRow.locator('[aria-label="Mailbox: personal@example.test"]')).toBeVisible();

    await unreadRow.hover();
    const rowArchiveBtn = unreadRow.locator('button[aria-label="Archive"]');
    await expect(rowArchiveBtn).toBeVisible();
    await expect(unreadRow.locator('button[aria-label="Mark as read"]')).toBeVisible();
    await expect(unreadRow.locator('button[aria-label="Move to Trash"]')).toBeVisible();
    const rowSubject = unreadRow.getByText('Q4 Security Review & Checklist');
    const archiveBox = await rowArchiveBtn.boundingBox();
    const subjectBox = await rowSubject.boundingBox();
    expect(archiveBox).not.toBeNull();
    expect(subjectBox).not.toBeNull();
    expect(archiveBox!.y + archiveBox!.height).toBeLessThanOrEqual(subjectBox!.y + 2);

    await rowArchiveBtn.hover();
    await expect(page.getByRole('tooltip', { name: 'Archive' })).toBeVisible();
    await page.mouse.move(0, 0);

    // Verify expanded desktop Sidebar theme & skin pickers align in height and stay >=10px clear of the right border across all 5 skins (defaulting to 1st = High Contrast)
    await expect(page.locator('html')).toHaveAttribute('data-skin', 'contrast');
    const desktopAside = page.locator('aside[data-state="expanded"]');
    const modeGroup = desktopAside.getByRole('radiogroup').nth(0);
    const skinGroup = desktopAside.getByRole('radiogroup').nth(1);
    const firstSkinRadio = skinGroup.getByRole('radio').first();
    const lastSkinRadio = skinGroup.getByRole('radio').last();
    await lastSkinRadio.click();
    const asideBox = await desktopAside.boundingBox();
    const modeGroupBox = await modeGroup.boundingBox();
    const skinGroupBox = await skinGroup.boundingBox();
    const lastSkinRadioBox = await lastSkinRadio.boundingBox();
    expect(asideBox).not.toBeNull();
    expect(modeGroupBox).not.toBeNull();
    expect(skinGroupBox).not.toBeNull();
    expect(lastSkinRadioBox).not.toBeNull();
    expect(Math.abs(modeGroupBox!.height - skinGroupBox!.height)).toBeLessThanOrEqual(1);
    expect(asideBox!.x + asideBox!.width - (lastSkinRadioBox!.x + lastSkinRadioBox!.width)).toBeGreaterThanOrEqual(10);

    // High Contrast skin (1st & default): compound search / chip inputs keep outer border crisp and inner <input> borderless without clipped outline
    await firstSkinRadio.click();
    await expect(page.locator('html')).toHaveAttribute('data-skin', 'contrast');
    const aiSearchBtn = page.getByRole('button', { name: 'AI Search' });
    await aiSearchBtn.click();
    await expect(page.locator('#bryfo-search-input')).toBeFocused();
    const searchStyles = await page.locator('#bryfo-search-input').evaluate((inputEl) => {
      const group = inputEl.closest('.search-field__group');
      const inputCs = getComputedStyle(inputEl);
      const groupCs = group ? getComputedStyle(group) : null;
      return {
        inputBorderLeft: inputCs.borderLeftWidth,
        inputBorderRight: inputCs.borderRightWidth,
        inputOutlineStyle: inputCs.outlineStyle,
        inputOutlineWidth: inputCs.outlineWidth,
        groupBorderTop: groupCs ? parseFloat(groupCs.borderTopWidth) : 0,
        groupBorderLeft: groupCs ? parseFloat(groupCs.borderLeftWidth) : 0,
        groupBorderStyle: groupCs?.borderTopStyle ?? '',
        fieldBorderWidthToken: getComputedStyle(document.documentElement)
          .getPropertyValue('--field-border-width')
          .trim(),
      };
    });
    expect(searchStyles.fieldBorderWidthToken).toBe('1.5px');
    expect(searchStyles.groupBorderStyle).toBe('solid');
    expect(searchStyles.groupBorderTop).toBeGreaterThanOrEqual(1);
    expect(searchStyles.groupBorderLeft).toBeGreaterThanOrEqual(1);
    expect(searchStyles.inputBorderLeft).toBe('0px');
    expect(searchStyles.inputBorderRight).toBe('0px');
    expect(searchStyles.inputOutlineStyle === 'none' || searchStyles.inputOutlineWidth === '0px').toBe(true);
    await aiSearchBtn.click();

    await page.getByRole('button', { name: 'Compose' }).first().click();
    const composeDialog = page.getByRole('dialog').last();
    await expect(composeDialog).toBeVisible();
    await expect
      .poll(async () => {
        const b = await composeDialog.boundingBox();
        return b ? Math.round(b.x + b.width) : 9999;
      })
      .toBeLessThanOrEqual(1441);
    const chipStyles = await composeDialog.locator('[data-slot="address-chip-group"] input').first().evaluate((inputEl) => {
      const group = inputEl.closest('[data-slot="address-chip-group"]');
      const inputCs = getComputedStyle(inputEl);
      const groupCs = group ? getComputedStyle(group) : null;
      return {
        inputBorderLeft: inputCs.borderLeftWidth,
        inputBorderRight: inputCs.borderRightWidth,
        groupBorderTop: groupCs ? parseFloat(groupCs.borderTopWidth) : 0,
      };
    });
    expect(chipStyles.groupBorderTop).toBeGreaterThanOrEqual(1);
    expect(chipStyles.inputBorderLeft).toBe('0px');
    expect(chipStyles.inputBorderRight).toBe('0px');
    await auditViewportAndI18n(page, 'Compose Modal Desktop EN', { expectEnglishOnly: true });
    await page.keyboard.press('Escape');
    await expect(composeDialog).toBeHidden();

    await page.locator('button[aria-label="Command Palette"]').click();
    const cmdDialog = page.getByRole('dialog').last();
    await expect(cmdDialog).toBeVisible();
    const cmdInputStyles = await cmdDialog.locator('[data-slot="command-palette-search"] input').evaluate((inputEl) => {
      const cs = getComputedStyle(inputEl);
      return { borderLeft: cs.borderLeftWidth, borderRight: cs.borderRightWidth };
    });
    expect(cmdInputStyles.borderLeft).toBe('0px');
    expect(cmdInputStyles.borderRight).toBe('0px');
    await auditViewportAndI18n(page, 'CommandPalette Desktop EN', { expectEnglishOnly: true });
    await page.keyboard.press('Escape');
    await expect(cmdDialog).toBeHidden();

    await firstSkinRadio.click();

    assertNoRuntimeIssues(tracker);
  });

  test('4. SettingsModal & Account Center: audit all 7 mail tabs, Account Center sections, AlertDialog confirmations, PersonalPrivacy visual builder & dark Brutalism', async ({
    page,
  }) => {
    test.setTimeout(60_000);
    await stubEventSource(page);
    const tracker = trackRuntimeIssues(page);
    await setupFullWorkspaceMocks(page);

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/mail', { waitUntil: 'networkidle' });
    await page.locator('button[aria-label="Expand sidebar"]').click();
    await page.getByRole('dialog', { name: 'Navigation menu' }).getByRole('button', { name: 'Settings' }).click();

    const settingsDialog = page.getByRole('dialog', { name: 'Settings' });
    await expect(settingsDialog).toBeVisible();

    const tabList = settingsDialog.getByRole('tablist', { name: 'Settings' });
    const tabs: Locator = tabList.getByRole('tab');
    const tabCount = await tabs.count();
    expect(tabCount).toBe(7);

    // Audit every single Settings tab on mobile 390x844 in English
    for (let i = 0; i < tabCount; i++) {
      const tabBtn = tabs.nth(i);
      const tabLabel = (await tabBtn.innerText()).trim();
      await tabBtn.click();
      await expect(tabBtn).toHaveAttribute('aria-selected', 'true');
      await page.waitForTimeout(100);
      await auditViewportAndI18n(page, `Settings Mobile Tab: ${tabLabel}`, {
        expectEnglishOnly: true,
      });
    }

    // Verify AlertDialog confirmation in Rules tab
    await tabs.filter({ hasText: 'Rules & Anti-Tracking' }).click();
    await settingsDialog.getByRole('button', { name: 'Delete rule' }).first().click();
    await expect(page.getByRole('alertdialog')).toBeVisible();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByRole('alertdialog')).toBeHidden();

    // Verify AlertDialog confirmation in Labels tab
    await tabs.filter({ hasText: 'Labels' }).click();
    await settingsDialog.getByRole('button', { name: 'Delete label' }).first().click();
    await expect(page.getByRole('alertdialog')).toBeVisible();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click();

    // Verify AlertDialog confirmation in Templates tab
    await tabs.filter({ hasText: 'Templates' }).click();
    await settingsDialog.getByRole('button', { name: 'Delete template' }).first().click();
    await expect(page.getByRole('alertdialog')).toBeVisible();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click();

    // Verify AlertDialog confirmation in Drafts tab
    await tabs.filter({ hasText: 'Drafts & Scheduled' }).click();
    await settingsDialog.getByRole('button', { name: 'Delete draft' }).first().click();
    await expect(page.getByRole('alertdialog')).toBeVisible();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click();

    // Jump from SettingsModal footer into Account Center (/account)
    await settingsDialog.getByRole('button', { name: 'Account Center' }).click();
    await expect(page).toHaveURL(/\/account$/);
    await auditViewportAndI18n(page, 'Account Overview Mobile EN', {
      expectEnglishOnly: true,
    });

    // Verify AlertDialog confirmation in /account/devices (MCP & Tokens)
    await page.goto('/account/devices', { waitUntil: 'networkidle' });
    await auditViewportAndI18n(page, 'Account Devices & MCP Mobile EN', {
      expectEnglishOnly: true,
    });
    await page.getByRole('button', { name: 'Revoke' }).first().click();
    await expect(page.getByRole('alertdialog')).toBeVisible();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByRole('alertdialog')).toBeHidden();

    // Personal Privacy (/account/data): paused notice -> enable -> invalid regex check -> valid visual rule -> JSON sync
    await page.goto('/account/data', { waitUntil: 'networkidle' });
    await expect(page.getByText(/overlay is paused/i)).toBeVisible();
    await page
      .getByRole('switch', { name: 'Enable personal privacy overlay' })
      .locator('xpath=ancestor::label[1]')
      .click();
    await page.getByPlaceholder('e.g. Internal Ticket ID').fill('Ticket ID');
    await page.getByPlaceholder('e.g. TKT-[0-9]{6}').fill('[');
    await page.getByRole('button', { name: 'Add Rule' }).click();
    await expect(page.getByText(/Invalid regex syntax/i)).toBeVisible();

    await page.getByPlaceholder('e.g. TKT-[0-9]{6}').fill('TKT-[0-9]{6}');
    await page.getByRole('button', { name: 'Add Rule' }).click();
    await expect(page.getByText('Ticket ID', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: /Advanced JSON Editor/i }).click();
    await expect(
      page.getByLabel('Custom Go RE2 regex rules (JSON array)'),
    ).toHaveValue(/TKT-\[0-9\]\{6\}/);
    await auditViewportAndI18n(page, 'Account Data & Privacy Mobile EN', {
      expectEnglishOnly: true,
    });

    // Profile & Security (/account/profile): switch to Dark + Brutalism & re-audit Desktop 1440x900
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/account/profile', { waitUntil: 'networkidle' });
    await page.getByRole('radio', { name: 'Dark' }).first().click();
    await page.getByRole('radio', { name: /Brutalism/i }).first().click();
    await expect(page.locator('html')).toHaveClass(/dark/);
    await expect(page.locator('html')).toHaveAttribute('data-skin', 'brutalism');
    await auditViewportAndI18n(page, 'Account Profile Dark Brutalism Desktop', {
      expectEnglishOnly: true,
    });

    assertNoRuntimeIssues(tracker);
  });

  test('5. BillingPage: mobile 390x844 & desktop 1440x900, CNY/USD switcher, ThemeSwitcher, preview modal & i18n', async ({
    page,
  }) => {
    await stubEventSource(page);
    const tracker = trackRuntimeIssues(page);
    await setupFullWorkspaceMocks(page, { stripeEnabled: true });

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/billing', { waitUntil: 'networkidle' });
    await expect(page.getByText('1,100')).toBeVisible();
    await expect(page.getByTestId('billing-currency-switcher')).toBeVisible();
    await auditViewportAndI18n(page, 'Billing Mobile CNY EN', { expectEnglishOnly: true });

    await page.getByRole('radio', { name: 'Dark' }).click();
    await expect(page.locator('html')).toHaveClass(/dark/);

    // Switch settlement currency to Stripe USD ($) and verify USD pricing + preview modal
    await page
      .getByTestId('billing-currency-switcher')
      .getByRole('button', { name: /International Card \(USD \$\)/i })
      .click();
    await expect(page.getByRole('button', { name: 'Monthly $5' })).toBeVisible();
    await expect(page.getByText('$2', { exact: true }).first()).toBeVisible();
    await auditViewportAndI18n(page, 'Billing Mobile USD EN', { expectEnglishOnly: true });

    // Plan change preview modal triggers cleanly with 0 PressResponder warnings
    await page.getByRole('button', { name: 'Monthly $5' }).click();
    const previewModal = page.getByRole('dialog', { name: 'Confirm Plan Change' });
    await expect(previewModal).toBeVisible();
    await expect(previewModal.getByText('$5', { exact: true }).first()).toBeVisible();
    await auditViewportAndI18n(page, 'Billing Preview Modal Mobile EN', {
      expectEnglishOnly: true,
    });
    await previewModal.getByRole('button', { name: 'Close' }).click();

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.getByRole('button', { name: /Language|界面语言/ }).click();
    await page.getByRole('menuitemradio', { name: '简体中文' }).click();
    await auditViewportAndI18n(page, 'Billing Desktop zh-CN');

    assertNoRuntimeIssues(tracker);
  });

  test('6. Admin Console: all 9 routes, dark Recharts, warning localization, selects & policy error resilience', async ({
    page,
  }) => {
    test.setTimeout(60_000);
    await stubEventSource(page);
    const tracker = trackRuntimeIssues(page);
    await setupFullWorkspaceMocks(page, {
      systemWarnings: ['asynq 队列存在 2 个已归档失败任务（archived）'],
    });

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/admin', { waitUntil: 'networkidle' });
    await expect(page.getByRole('button', { name: 'Back to Mail' })).toBeVisible();
    await auditViewportAndI18n(page, 'Admin Overview Mobile EN', { expectEnglishOnly: true });

    // Switch to Dark mode and verify desktop Recharts tokens + all 9 Admin routes
    await page.getByRole('radio', { name: 'Dark' }).click();
    await page.setViewportSize({ width: 1440, height: 900 });
    await auditViewportAndI18n(page, 'Admin Overview Desktop Dark EN', {
      expectEnglishOnly: true,
    });

    const chartStrokes = await page.evaluate(() =>
      Array.from(document.querySelectorAll('.recharts-cartesian-grid line')).map((el) =>
        el.getAttribute('stroke'),
      ),
    );
    expect(chartStrokes).toContain('var(--border)');

    const adminPaths = [
      '/admin/users',
      '/admin/orders',
      '/admin/plans',
      '/admin/ai',
      '/admin/privacy',
      '/admin/mailserver',
      '/admin/infra',
      '/admin/security',
    ];

    for (const routePath of adminPaths) {
      await page.goto(routePath, { waitUntil: 'networkidle' });
      await auditViewportAndI18n(page, `Admin Desktop EN: ${routePath}`, {
        expectEnglishOnly: true,
      });

      await page.setViewportSize({ width: 390, height: 844 });
      await auditViewportAndI18n(page, `Admin Mobile EN: ${routePath}`, {
        expectEnglishOnly: true,
      });
      await page.setViewportSize({ width: 1440, height: 900 });
    }

    // Check Plan Editor currency preview & Redeem Code Select on /admin/plans
    await page.goto('/admin/plans', { waitUntil: 'networkidle' });
    await expect(page.getByText(/Monthly \(cents\)/)).toBeVisible();
    await page.getByRole('button', { name: 'Redeem Codes' }).click();
    await expect(page.getByRole('button', { name: 'Generate Batch' })).toBeVisible();

    // Check localized Go operational warning on /admin/infra in English
    await page.goto('/admin/infra', { waitUntil: 'networkidle' });
    await expect(page.getByText('asynq queue has 2 archived failed task(s)')).toBeVisible();
    await auditViewportAndI18n(page, 'Admin Infra Warning EN', { expectEnglishOnly: true });

    assertNoRuntimeIssues(tracker);

    // Policy error resilience: 500 from /admin/site-policy renders localized retry Alert instead of ErrorBoundary
    await page.route('**/api/v1/admin/site-policy', (route) =>
      fulfillJson(route, { error: 'Temporary outage' }, 500),
    );
    await page.goto('/admin', { waitUntil: 'networkidle' });
    await expect(page.getByText('Unable to load admin site policy')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Refresh' })).toBeVisible();

    // Only the intentional mocked HTTP 500 network console message is allowed during error resilience check
    expect(
      tracker.errors.filter((e) => !e.includes('status of 500')),
      `Unexpected crash errors:\n${tracker.errors.join('\n')}`,
    ).toEqual([]);
    expect(tracker.warnings).toEqual([]);
  });

  test('7. Self-Hosted Mode (billing_enabled: false): hidden billing nav, route guards, and zero commercial API 403s', async ({
    page,
  }) => {
    test.setTimeout(60_000);
    await stubEventSource(page);
    const tracker = trackRuntimeIssues(page);
    const commercialHits: string[] = [];

    await setupFullWorkspaceMocks(page, {
      selfHosted: true,
      onCommercialHit: (path) => commercialHits.push(path),
    });

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/mail', { waitUntil: 'networkidle' });
    await expect(page.getByText('Q4 Security Review & Checklist')).toBeVisible();

    // Mail sidebar hides Credits & Plans entry in self_hosted mode
    await expect(page.getByRole('button', { name: 'Credits & Plans' })).toHaveCount(0);
    await auditViewportAndI18n(page, 'Self-Hosted Mail Desktop EN', { expectEnglishOnly: true });

    // Direct navigation to /billing redirects cleanly to /account (hiding billing sub-routes) without firing billing APIs
    await page.goto('/billing', { waitUntil: 'networkidle' });
    await expect(page).toHaveURL(/\/account$/);
    await expect(page.getByRole('link', { name: 'Subscription & Credits' })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Orders & Ledger' })).toHaveCount(0);
    await auditViewportAndI18n(page, 'Self-Hosted Account Center EN', { expectEnglishOnly: true });

    // Admin console in self_hosted mode hides commercial nav entries and skips commercial API calls
    await page.goto('/admin', { waitUntil: 'networkidle' });
    await expect(page.getByText('Self-Hosted')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Orders & Pay' })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Plans & Codes' })).toHaveCount(0);
    await expect(page.getByText('CNY Revenue 30d (¥)')).toHaveCount(0);
    await auditViewportAndI18n(page, 'Self-Hosted Admin Overview EN', { expectEnglishOnly: true });

    // Direct navigation to /admin/orders redirects to /admin without triggering /api/v1/admin/orders
    await page.goto('/admin/orders', { waitUntil: 'networkidle' });
    await expect(page).toHaveURL(/\/admin$/);

    const selfHostedAdminPaths = [
      '/admin/users',
      '/admin/ai',
      '/admin/privacy',
      '/admin/mailserver',
      '/admin/infra',
      '/admin/security',
    ];
    for (const routePath of selfHostedAdminPaths) {
      await page.goto(routePath, { waitUntil: 'networkidle' });
      await auditViewportAndI18n(page, `Self-Hosted Admin EN: ${routePath}`, {
        expectEnglishOnly: true,
      });
    }

    expect(commercialHits).toEqual([]);
    assertNoRuntimeIssues(tracker);
  });

  test('8. Admin Orders: Step-Up 403 intercept & auto-replay + manual refund warning & 409 REFUND_INSUFFICIENT_CREDITS force clawback', async ({
    page,
  }) => {
    await stubEventSource(page);
    const tracker = trackRuntimeIssues(page);
    await setupFullWorkspaceMocks(page);

    const orderRecord: Record<string, unknown> = {
      id: 'ord-1',
      order_no: 'ORD-20261125-001',
      invoice_no: 'INV-001',
      user_id: 'user-admin-1',
      user_email: 'admin@example.test',
      provider: 'epay',
      channel: 'alipay',
      currency: 'CNY',
      product_type: 'credit_pack',
      product_id: 'pack-1k',
      amount_cents: 990,
      credits_granted: 1100,
      plan_days: 0,
      status: 'paid',
      paid_at: '2026-11-25T08:00:00Z',
      expires_at: '2026-11-25T08:30:00Z',
      created_at: '2026-11-25T07:59:00Z',
    };

    const stepUpPayloads: Array<Record<string, unknown>> = [];
    const refundAttempts: Array<{
      stepUpToken: string | null;
      body: { reason?: string; force?: boolean };
    }> = [];

    await page.route('**/api/v1/admin/orders**', async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      if (url.pathname === '/api/v1/admin/orders' && req.method() === 'GET') {
        return fulfillJson(route, {
          orders: [orderRecord],
          total: 1,
          limit: 50,
          offset: 0,
        });
      }
      if (
        url.pathname === '/api/v1/admin/orders/ORD-20261125-001/refund' &&
        req.method() === 'POST'
      ) {
        const stepUpToken = req.headers()['x-bryfo-step-up'] ?? null;
        const body = JSON.parse(req.postData() || '{}') as {
          reason?: string;
          force?: boolean;
        };
        refundAttempts.push({ stepUpToken, body });

        if (!stepUpToken) {
          return fulfillJson(
            route,
            {
              code: 'STEP_UP_REQUIRED',
              error: 'Step-up re-verification required',
            },
            403,
          );
        }

        if (!body.force) {
          return fulfillJson(
            route,
            {
              code: 'REFUND_INSUFFICIENT_CREDITS',
              error: 'User has already consumed part of the granted credits',
            },
            409,
          );
        }

        orderRecord.status = 'refunded';
        orderRecord.refund_reason = body.reason || 'admin_refund';
        orderRecord.refunded_at = '2026-11-26T08:00:00Z';
        return fulfillJson(route, { order: orderRecord });
      }
      return route.fallback();
    });

    await page.route('**/api/v1/auth/step-up', async (route) => {
      if (route.request().method() === 'POST') {
        stepUpPayloads.push(JSON.parse(route.request().postData() || '{}') as Record<string, unknown>);
        return fulfillJson(route, {
          token: 'stepup-e2e-admin-token',
          expires_in: 600,
        });
      }
      return route.fallback();
    });

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/admin/orders', { waitUntil: 'networkidle' });
    await expect(page.getByText('ORD-20261125-001')).toBeVisible();

    // Open Refund dialog -> verify explicit manual upstream merchant refund warning banner
    await page.getByRole('button', { name: 'Refund', exact: true }).click();
    const refundDialog = page.getByRole('dialog', { name: 'Refund Order & Roll Back Entitlements' });
    await expect(refundDialog).toBeVisible();
    await expect(
      refundDialog.getByText('Important: Complete Upstream Merchant Refund Manually'),
    ).toBeVisible();
    await expect(
      refundDialog.getByText(/does NOT automatically refund funds/i),
    ).toBeVisible();
    await auditViewportAndI18n(page, 'Admin Refund Modal Initial EN', {
      expectEnglishOnly: true,
    });

    await refundDialog.getByLabel(/Refund reason/i).fill('duplicate_charge');
    await refundDialog.getByRole('button', { name: 'Refund', exact: true }).click();

    // 1st attempt returned 403 STEP_UP_REQUIRED -> Step-Up verification modal opens
    const stepUpDialog = page.getByRole('dialog', { name: 'Security re-verification' });
    await expect(stepUpDialog).toBeVisible();
    expect(refundAttempts).toHaveLength(1);
    expect(refundAttempts[0]).toEqual({
      stepUpToken: null,
      body: { reason: 'duplicate_charge', force: false },
    });
    await auditViewportAndI18n(page, 'Admin Step-Up Modal EN', { expectEnglishOnly: true });

    // Complete Step-Up -> request automatically replays (2nd attempt) -> hits 409 REFUND_INSUFFICIENT_CREDITS
    await stepUpDialog.getByLabel('Account password').fill('admin-secret-password');
    await stepUpDialog.getByRole('button', { name: 'Verify & continue' }).click();
    await expect(stepUpDialog).toBeHidden();

    expect(stepUpPayloads).toEqual([{ password: 'admin-secret-password' }]);
    await expect.poll(() => refundAttempts.length).toBe(2);
    expect(refundAttempts[1]).toEqual({
      stepUpToken: 'stepup-e2e-admin-token',
      body: { reason: 'duplicate_charge', force: false },
    });

    // 409 REFUND_INSUFFICIENT_CREDITS danger alert & Force Refund checkbox gate the submit button
    await expect(
      refundDialog.getByText('Insufficient Remaining Credits (REFUND_INSUFFICIENT_CREDITS)'),
    ).toBeVisible();
    const refundSubmitBtn = refundDialog.getByRole('button', { name: 'Refund', exact: true });
    await expect(refundSubmitBtn).toBeDisabled();

    const forceCheckbox = refundDialog.getByRole('checkbox');
    await expect(forceCheckbox).not.toBeChecked();
    await refundDialog
      .getByText(/Force refund \(deduct remaining order credits/i)
      .click();
    await expect(forceCheckbox).toBeChecked();
    await expect(refundSubmitBtn).toBeEnabled();
    await refundSubmitBtn.click();

    // 3rd attempt reuses cached Step-Up token with force: true and marks order Refunded
    await expect.poll(() => refundAttempts.length).toBe(3);
    expect(refundAttempts[2]).toEqual({
      stepUpToken: 'stepup-e2e-admin-token',
      body: { reason: 'duplicate_charge', force: true },
    });
    await expect(refundDialog).toBeHidden();
    await expect(
      page.locator('tr', { hasText: 'ORD-20261125-001' }).getByText('Refunded', { exact: true }),
    ).toBeVisible();

    // Filter out expected browser network logs for intentional 403/409 mock responses
    expect(
      tracker.errors.filter((e) => !e.includes('status of 403') && !e.includes('status of 409')),
      `Unexpected runtime errors:\n${tracker.errors.join('\n')}`,
    ).toEqual([]);
    expect(tracker.warnings).toEqual([]);
  });
});
