import { expect, test, type Page, type Route } from '@playwright/test';

// Live-backend credentials come strictly from environment variables (never hardcode real secrets or IPs).
const TEST_EMAIL = process.env.BRYFO_TEST_EMAIL?.trim() ?? '';
const TEST_PASSWORD = process.env.BRYFO_TEST_PASSWORD ?? '';
const RUN_LIVE_E2E = Boolean(TEST_EMAIL && TEST_PASSWORD);

function trackUncaughtErrors(page: Page): string[] {
  const errors: string[] = [];
  page.on('pageerror', (err) => {
    errors.push(`pageerror: ${err.message}`);
  });
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      const text = msg.text();
      // Playwright injects frame instrumentation into child frames; our sandboxed mail iframe intentionally blocks scripts in about:srcdoc.
      if (text.includes("Blocked script execution in 'about:srcdoc'")) {
        return;
      }
      errors.push(`console.error: ${text}`);
    }
  });
  return errors;
}

async function fulfillJson(route: Route, body: unknown, status = 200): Promise<void> {
  await route.fulfill({
    status,
    contentType: 'application/json',
    body: JSON.stringify(body),
  });
}

async function loginThroughUI(page: Page): Promise<void> {
  await page.goto('/auth/login');
  const folderNav = page.getByRole('navigation', { name: /Mail folders|邮件文件夹/ });
  if (await folderNav.isVisible().catch(() => false)) {
    return;
  }

  await page.locator('input[name="email"]').fill(TEST_EMAIL);
  await page.locator('input[name="password"]').fill(TEST_PASSWORD);
  await page.getByRole('button', { name: /^(Sign in|登录)$/ }).click();
  await expect(folderNav).toBeVisible({ timeout: 15_000 });
}

test.describe('Bryfo Route-Mocked E2E Smoke Suite', () => {
  test('1. /login boots cleanly with 0 errors, verifies register ToS checkbox, and toggles zh-CN <-> en', async ({
    page,
  }) => {
    const errors = trackUncaughtErrors(page);
    let registerRequests = 0;

    await page.route('**/api/v1/**', async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      if (url.pathname === '/api/v1/auth/me') {
        await fulfillJson(route, { user: null });
        return;
      }
      if (url.pathname === '/api/v1/auth/providers') {
        await fulfillJson(route, {
          password_enabled: true,
          oidc_enabled: false,
          oidc_provider_name: '',
          open_registration: false,
          require_email_verify: false,
          system_smtp_configured: false,
        });
        return;
      }
      if (url.pathname === '/api/v1/auth/register') {
        registerRequests += 1;
        await fulfillJson(route, { ok: true });
        return;
      }
      await fulfillJson(route, {});
    });

    await page.goto('/login', { waitUntil: 'networkidle' });

    // Confirm auth card rendered cleanly in English default (en-US browser locale)
    await expect(page.getByText('Modern multi-account AI privacy webmail')).toBeVisible();

    // Toggle language: en -> zh-CN -> en
    await page.getByRole('button', { name: /Language|界面语言/ }).click();
    await page.getByRole('menuitemradio', { name: '简体中文' }).click();
    await expect(page.getByText('现代多账号 AI 隐私邮件客户端')).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');

    await page.getByRole('button', { name: /Language|界面语言/ }).click();
    await page.getByRole('menuitemradio', { name: 'English' }).click();
    await expect(page.getByText('Modern multi-account AI privacy webmail')).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');

    // Switch to Sign up tab and verify ToS checkbox blocks submission until checked
    await page.getByRole('tab', { name: 'Sign up' }).click();
    const tosCheckbox = page.getByRole('checkbox');
    await expect(tosCheckbox).not.toBeChecked();

    await page.locator('input[name="email"]').fill('newuser@example.com');
    await page.locator('input[name="display_name"]').fill('New User');
    await page.locator('input[name="password"]').fill('password123');
    await page.locator('input[name="invite_code"]').fill('INV-SMOKE-1');

    await page.getByRole('button', { name: 'Create account' }).click();
    await expect(
      page.getByText('Please accept the Terms of Service and Privacy Policy to continue'),
    ).toBeVisible();
    expect(registerRequests).toBe(0);

    await page
      .getByText('I have read and agree to the Terms of Service and Privacy Policy (v2026-11)')
      .click();
    await expect(tosCheckbox).toBeChecked();

    expect(errors).toEqual([]);
  });

  test('2. authenticated inbox covers custom folder, CalendarInviteCard RSVP, High-Contrast skin, compose AddressChipInput, and ? shortcuts modal', async ({
    page,
  }) => {
    const errors = trackUncaughtErrors(page);
    const rsvpPayloads: Array<{ status?: string }> = [];

    const demoUser = {
      id: 'u-1',
      email: 'demo@example.com',
      display_name: 'Demo User',
      role: 'member',
      is_active: true,
      totp_enabled: false,
      has_password: true,
      email_verified_at: '2026-11-01T00:05:00Z',
      created_at: '2026-11-01T00:00:00Z',
    };

    const demoAccount = {
      id: 'acc-1',
      user_id: 'u-1',
      email: 'demo@example.com',
      display_name: 'Demo Mail',
      provider_preset: 'gmail',
      auth_type: 'password',
      imap_host: 'imap.example.com',
      imap_port: 993,
      imap_security: 'tls',
      smtp_host: 'smtp.example.com',
      smtp_port: 465,
      smtp_security: 'tls',
      username: 'demo@example.com',
      server_saves_sent: true,
      color_hex: '#2563eb',
      sync_status: 'idle',
      undo_send_seconds: 8,
      created_at: '2026-11-01T00:00:00Z',
    };

    const customFolder = {
      id: 'fld-proj-1',
      account_id: 'acc-1',
      remote_path: 'Projects',
      display_name: 'Projects',
      role: 'custom',
      unread_count: 2,
      total_count: 5,
    };

    const calendarThread = {
      id: 'thr-cal-1',
      account_id: 'acc-1',
      account_email: 'demo@example.com',
      account_name: 'Demo Mail',
      account_color: '#2563eb',
      subject: 'Q4 Architecture Review',
      snippet: 'Please join our Q4 Architecture Review.',
      participants: [{ name: 'Alice Organiser', email: 'alice@example.com' }],
      primary_sender: 'alice@example.com',
      message_count: 1,
      unread_count: 1,
      is_starred: false,
      has_attachments: false,
      primary_role: 'inbox',
      ai_category: 'primary',
      last_message_at: '2026-11-25T10:00:00Z',
    };

    const projectThread = {
      ...calendarThread,
      id: 'thr-proj-1',
      subject: 'Project Milestone Sync',
      snippet: 'Updated deliverables inside custom folder.',
      unread_count: 0,
    };

    const calendarThreadDetail = {
      thread: calendarThread,
      drafts: [],
      messages: [
        {
          id: 'msg-cal-1',
          account_id: 'acc-1',
          thread_id: 'thr-cal-1',
          folder_id: 'fld-inbox-1',
          rfc_message_id: '<cal-1@example.com>',
          in_reply_to: '',
          references: [],
          from_name: 'Alice Organiser',
          from_email: 'alice@example.com',
          to: [{ name: 'Demo User', email: 'demo@example.com' }],
          cc: [],
          subject: 'Q4 Architecture Review',
          body_text: 'Please join our Q4 Architecture Review.',
          body_html: '<p>Please join our Q4 Architecture Review.</p>',
          is_read: true,
          is_starred: false,
          sent_at: '2026-11-25T10:00:00Z',
          calendar_event: {
            uid: 'evt-q4-2026',
            method: 'REQUEST',
            summary: 'Q4 Architecture Review',
            description: 'Agenda: API hardening and privacy filters.',
            location: 'Room 402 / Meet',
            start_at: '2026-12-01T14:00:00Z',
            end_at: '2026-12-01T15:00:00Z',
            organizer: 'alice@example.com',
            organizer_cn: 'Alice Organiser',
            attendees: [
              { name: 'Demo User', email: 'demo@example.com', status: 'NEEDS-ACTION' },
              { name: 'Alice Organiser', email: 'alice@example.com', status: 'ACCEPTED' },
            ],
          },
          attachments: [],
        },
      ],
    };

    await page.route('**/api/v1/**', async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;

      if (path === '/api/v1/auth/me') {
        await fulfillJson(route, { user: demoUser });
        return;
      }
      if (path === '/api/v1/accounts') {
        await fulfillJson(route, { accounts: [demoAccount] });
        return;
      }
      if (path === '/api/v1/folders') {
        await fulfillJson(route, { folders: [customFolder] });
        return;
      }
      if (path === '/api/v1/unread') {
        await fulfillJson(route, {
          total_inbox: 1,
          by_account: { 'acc-1': 1 },
          by_role: { inbox: 1 },
          total_by_role: { inbox: 1 },
        });
        return;
      }
      if (path === '/api/v1/labels') {
        await fulfillJson(route, { labels: [{ id: 'lbl-1', name: 'Work', color_hex: '#16a34a' }] });
        return;
      }
      if (path === '/api/v1/templates') {
        await fulfillJson(route, { templates: [] });
        return;
      }
      if (path === '/api/v1/mcp/pending') {
        await fulfillJson(route, { actions: [] });
        return;
      }
      if (path === '/api/v1/ai/status') {
        await fulfillJson(route, {
          configured: true,
          chat_model: 'gpt-4o-mini',
          embedding_configured: true,
        });
        return;
      }
      if (path === '/api/v1/threads') {
        const folderId = url.searchParams.get('folder_id');
        await fulfillJson(route, {
          threads: folderId === customFolder.id ? [projectThread] : [calendarThread],
        });
        return;
      }
      if (path === '/api/v1/threads/thr-cal-1') {
        await fulfillJson(route, calendarThreadDetail);
        return;
      }
      if (path === '/api/v1/threads/thr-cal-1/notes') {
        await fulfillJson(route, { notes: [] });
        return;
      }
      if (path === '/api/v1/threads/batch') {
        await fulfillJson(route, { ok: true });
        return;
      }
      if (path === '/api/v1/privacy/trusted-senders') {
        await fulfillJson(route, { trusted_senders: [] });
        return;
      }
      if (path === '/api/v1/messages/msg-cal-1/rsvp' && req.method() === 'POST') {
        const body = JSON.parse(req.postData() ?? '{}') as { status?: string };
        rsvpPayloads.push(body);
        await fulfillJson(route, { ok: true, status: body.status ?? 'ACCEPTED' });
        return;
      }
      if (path === '/api/v1/contacts') {
        const q = (url.searchParams.get('q') ?? '').trim().toLowerCase();
        const allContacts = [
          {
            id: 'ct-1',
            email: 'bob@example.com',
            display_name: 'Bob Builder',
            interaction_count: 4,
            last_contacted_at: '2026-11-20T00:00:00Z',
            notes: '',
            created_at: '2026-11-01T00:00:00Z',
            updated_at: '2026-11-20T00:00:00Z',
          },
        ];
        const filtered = q
          ? allContacts.filter(
              (c) =>
                c.email.toLowerCase().includes(q) ||
                c.display_name.toLowerCase().includes(q),
            )
          : [];
        await fulfillJson(route, { contacts: filtered });
        return;
      }
      if (path === '/api/v1/aliases/provider') {
        await fulfillJson(route, { configured: false, has_api_key: false });
        return;
      }
      if (path === '/api/v1/events') {
        await route.fulfill({
          status: 204,
          body: '',
        });
        return;
      }
      if (path.startsWith('/api/v1/bimi/')) {
        await route.fulfill({
          status: 200,
          contentType: 'image/svg+xml',
          body: '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"></svg>',
        });
        return;
      }
      await fulfillJson(route, {});
    });

    await page.goto('/', { waitUntil: 'networkidle' });
    await page.evaluate(() => {
      window.localStorage.setItem('bryfo-lang', 'en');
    });
    await page.reload({ waitUntil: 'networkidle' });

    const desktopSidebar = page.locator('aside');
    const folderNav = desktopSidebar.getByRole('navigation', { name: 'Mail folders' });
    await expect(folderNav).toBeVisible();

    // 1. Custom folder in sidebar
    const customFolderBtn = desktopSidebar.getByRole('button', { name: /Projects/ }).first();
    await expect(customFolderBtn).toBeVisible();
    await customFolderBtn.click();
    await expect(page.getByText('Folder: Projects')).toBeVisible();
    await expect(page.getByText('Project Milestone Sync')).toBeVisible();

    // Return to Inbox
    await folderNav.getByRole('button', { name: /Inbox/ }).click();
    await expect(page.getByText('Q4 Architecture Review').first()).toBeVisible();

    // 2. Thread list -> thread detail with CalendarInviteCard RSVP click
    await page.getByText('Alice Organiser').first().click();
    await expect(page.getByText('Calendar Invitation')).toBeVisible();
    await expect(page.getByText('Room 402 / Meet')).toBeVisible();
    await expect(page.getByText('Alice Organiser <alice@example.com>')).toBeVisible();

    await page.getByRole('button', { name: 'Accept', exact: true }).click();
    await expect.poll(() => rsvpPayloads.length).toBe(1);
    expect(rsvpPayloads[0]).toEqual({ status: 'ACCEPTED' });
    await expect(page.getByText('RSVP updated: Accepted')).toBeVisible();

    // 3. High-Contrast skin switch
    await desktopSidebar.getByRole('radio', { name: 'High Contrast' }).click();
    await expect(page.locator('html')).toHaveAttribute('data-skin', 'contrast');

    // 4. Compose modal AddressChipInput
    await desktopSidebar.getByRole('button', { name: 'Compose' }).click();
    const composeDialog = page.getByRole('dialog', { name: 'New Message' });
    await expect(composeDialog).toBeVisible();

    const toInput = composeDialog.locator('#compose-to');
    await toInput.fill('alice@example.com');
    await toInput.press('Enter');
    await expect(composeDialog.getByText('alice@example.com')).toBeVisible();

    await toInput.fill('carol@example.org, dave@example.org, ');
    await expect(composeDialog.getByText('carol@example.org')).toBeVisible();
    await expect(composeDialog.getByText('dave@example.org')).toBeVisible();

    await toInput.fill('bob');
    await expect(composeDialog.getByRole('listbox', { name: 'Contact suggestions' })).toBeVisible();
    await expect(
      composeDialog.locator('[role="option"], button').filter({ hasText: 'Bob Builder' }).first(),
    ).toBeVisible();
    await toInput.press('Enter');
    await expect(composeDialog.getByText('Bob Builder')).toBeVisible();

    await composeDialog.getByRole('button', { name: 'Close' }).click();
    await expect(composeDialog).toBeHidden();

    // 5. ? shortcuts cheat sheet modal (focus outside input first)
    await page.locator('h1', { hasText: 'Q4 Architecture Review' }).click();
    await page.keyboard.press('?');
    const shortcutsDialog = page.getByRole('dialog', { name: 'Keyboard Shortcuts' });
    await expect(shortcutsDialog).toBeVisible();
    await expect(shortcutsDialog.getByText('Open Command Palette')).toBeVisible();
    await expect(shortcutsDialog.getByText('Compose new message')).toBeVisible();

    await page.keyboard.press('Escape');
    await expect(shortcutsDialog).toBeHidden();

    expect(errors).toEqual([]);
  });
});

test.describe('Bryfo Live-Backend E2E Smoke Suite', () => {
  test('1. health check returns 200 and home page renders without uncaught console errors', async ({
    page,
    request,
  }) => {
    test.skip(
      !RUN_LIVE_E2E,
      'Set BRYFO_TEST_EMAIL and BRYFO_TEST_PASSWORD to execute live-backend smoke tests',
    );

    const healthRes = await request.get('/healthz');
    expect(healthRes.status()).toBe(200);
    const healthJson = (await healthRes.json()) as { status?: string };
    expect(healthJson.status).toBe('ok');

    const errors = trackUncaughtErrors(page);
    await page.goto('/', { waitUntil: 'networkidle' });

    const authCard = page.getByText(/Modern multi-account AI privacy webmail|现代多账号 AI 隐私邮件客户端/);
    const folderNav = page.getByRole('navigation', { name: /Mail folders|邮件文件夹/ });
    await expect(authCard.or(folderNav).first()).toBeVisible();

    expect(errors).toEqual([]);
  });

  test('2. login flow enters 3-pane inbox layout and switches folders cleanly', async ({ page }) => {
    test.skip(
      !RUN_LIVE_E2E,
      'Set BRYFO_TEST_EMAIL and BRYFO_TEST_PASSWORD to execute authenticated smoke tests',
    );

    const errors = trackUncaughtErrors(page);
    await loginThroughUI(page);

    const folderNav = page.getByRole('navigation', { name: /Mail folders|邮件文件夹/ });
    await expect(folderNav).toBeVisible();
    await expect(page.getByRole('button', { name: /^(Compose|写信)$/ }).first()).toBeVisible();

    for (const folderPattern of [/(Sent|已发送)/, /(Archive|归档)/, /(Inbox|收件箱)/]) {
      await folderNav.getByRole('button', { name: folderPattern }).click();
      await page.waitForLoadState('networkidle');
    }

    expect(errors).toEqual([]);
  });

  test('3. opening an HTML email expands sandboxed iframe beyond static 260px cap', async ({ page }) => {
    test.skip(
      !RUN_LIVE_E2E,
      'Set BRYFO_TEST_EMAIL and BRYFO_TEST_PASSWORD to execute HTML email rendering smoke test',
    );

    const errors = trackUncaughtErrors(page);
    await loginThroughUI(page);

    const iframe = page.locator('iframe[title="mail-body"]').first();

    if (!(await iframe.isVisible().catch(() => false))) {
      const candidate = page.locator('main [data-slot="thread-row"], main [role="button"]').first();
      if (await candidate.isVisible().catch(() => false)) {
        await candidate.click();
      }
    }

    const hasIframe = await iframe.isVisible({ timeout: 8_000 }).catch(() => false);
    test.skip(!hasIframe, 'Test mailbox has no HTML email thread available to inspect iframe height');

    const sandboxAttr = (await iframe.getAttribute('sandbox')) ?? '';
    expect(sandboxAttr).not.toContain('allow-scripts');

    await page.waitForTimeout(500);
    const metrics = await iframe.evaluate((el) => {
      const node = el as HTMLIFrameElement;
      const box = node.getBoundingClientRect();
      const doc = node.contentDocument;
      const docHeight = doc
        ? Math.max(doc.documentElement?.scrollHeight ?? 0, doc.body?.scrollHeight ?? 0)
        : 0;
      return {
        renderedHeight: Math.round(box.height),
        inlineStyleHeight: node.style.height,
        docHeight,
      };
    });

    expect(metrics.renderedHeight).toBeGreaterThan(0);
    if (metrics.docHeight > 260) {
      expect(metrics.renderedHeight).toBeGreaterThan(260);
    }

    expect(errors).toEqual([]);
  });
});
