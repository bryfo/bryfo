import { expect, test, type Page, type Route } from '@playwright/test';

test.use({ serviceWorkers: 'block', locale: 'zh-CN' });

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
    if (
      msg.type() === 'warning' &&
      (text.includes('PressResponder') || text.includes('missingKey') || text.includes('aria-label'))
    ) {
      tracker.warnings.push(`console.warn: ${text}`);
    }
  });
  return tracker;
}

async function injectBuildMetaAndEventSource(
  page: Page,
  initialBuild: string,
  initialSince: string,
): Promise<void> {
  await page.addInitScript(
    ({ defaultBuild, defaultSince }: { defaultBuild: string; defaultSince: string }) => {
      class MockEventSource {
        url: string;
        readyState = 1;
        onopen: ((ev: Event) => void) | null = null;
        onmessage: ((ev: MessageEvent) => void) | null = null;
        onerror: ((ev: Event) => void) | null = null;
        constructor(url: string) {
          this.url = url;
          window.setTimeout(() => this.onopen?.(new Event('open')), 0);
        }
        addEventListener() {}
        removeEventListener() {}
        close() {
          this.readyState = 2;
        }
      }
      Object.defineProperty(window, 'EventSource', {
        configurable: true,
        writable: true,
        value: MockEventSource,
      });

      const injectMeta = () => {
        const head = document.head || document.documentElement;
        if (!head) return false;
        const build = window.sessionStorage.getItem('__e2e_html_build') || defaultBuild;
        const since = window.sessionStorage.getItem('__e2e_html_since') || defaultSince;
        let metaBuild = document.querySelector('meta[name="bryfo-build"]');
        if (!metaBuild) {
          metaBuild = document.createElement('meta');
          metaBuild.setAttribute('name', 'bryfo-build');
          head.appendChild(metaBuild);
        }
        metaBuild.setAttribute('content', build);

        let metaSince = document.querySelector('meta[name="bryfo-web-target-since"]');
        if (!metaSince) {
          metaSince = document.createElement('meta');
          metaSince.setAttribute('name', 'bryfo-web-target-since');
          head.appendChild(metaSince);
        }
        metaSince.setAttribute('content', since);
        return Boolean(document.head);
      };

      if (!injectMeta() && typeof MutationObserver !== 'undefined') {
        const observer = new MutationObserver(() => {
          if (injectMeta()) {
            observer.disconnect();
          }
        });
        observer.observe(document, { childList: true, subtree: true });
      }
      document.addEventListener('readystatechange', injectMeta);
    },
    { defaultBuild: initialBuild, defaultSince: initialSince },
  );
}

async function fulfillJsonWithBuild(
  route: Route,
  body: unknown,
  buildState: { build: string; since: number },
  status = 200,
): Promise<void> {
  await route.fulfill({
    status,
    contentType: 'application/json',
    headers: {
      'Cache-Control': 'no-store',
      'X-Bryfo-Web-Build': buildState.build,
      'X-Bryfo-Web-Target-Since': String(buildState.since),
    },
    body: JSON.stringify(body),
  });
}

async function setupVersionMocks(
  page: Page,
  opts: {
    authenticated: boolean;
    getServerState: () => { build: string; since: number };
  },
): Promise<void> {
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

  await page.route('**/version.json*', async (route) => {
    const serverState = opts.getServerState();
    await fulfillJsonWithBuild(route, serverState, serverState);
  });

  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url());
    const p = url.pathname;
    const serverState = opts.getServerState();

    if (p === '/api/v1/auth/me') {
      return fulfillJsonWithBuild(
        route,
        { user: opts.authenticated ? adminUser : null },
        serverState,
      );
    }
    if (p === '/api/v1/auth/providers') {
      return fulfillJsonWithBuild(
        route,
        {
          password_enabled: true,
          oidc_enabled: false,
          oidc_provider_name: '',
          deployment_mode: 'cloud',
          billing_enabled: true,
          open_registration: true,
          require_email_verify: false,
          system_smtp_configured: true,
        },
        serverState,
      );
    }
    if (p === '/api/v1/accounts') return fulfillJsonWithBuild(route, { accounts: [] }, serverState);
    if (p === '/api/v1/accounts/presets') return fulfillJsonWithBuild(route, { presets: [] }, serverState);
    if (p === '/api/v1/accounts/oauth/providers') {
      return fulfillJsonWithBuild(route, { providers: [] }, serverState);
    }
    if (p === '/api/v1/threads/unread-summary' || p === '/api/v1/unread') {
      return fulfillJsonWithBuild(
        route,
        { total_inbox: 0, by_account: {}, by_role: {}, total_by_role: {} },
        serverState,
      );
    }
    if (p === '/api/v1/threads') return fulfillJsonWithBuild(route, { threads: [] }, serverState);
    if (p === '/api/v1/folders') return fulfillJsonWithBuild(route, { folders: [] }, serverState);
    if (p === '/api/v1/labels') return fulfillJsonWithBuild(route, { labels: [] }, serverState);
    if (p === '/api/v1/templates') return fulfillJsonWithBuild(route, { templates: [] }, serverState);
    if (p === '/api/v1/drafts') return fulfillJsonWithBuild(route, { drafts: [] }, serverState);
    if (p === '/api/v1/mcp/pending') return fulfillJsonWithBuild(route, { actions: [] }, serverState);
    if (p === '/api/v1/ai/status') {
      return fulfillJsonWithBuild(
        route,
        {
          configured: false,
          site_configured: false,
          mode: 'site',
          allow_byok: false,
          embedding_configured: false,
        },
        serverState,
      );
    }
    if (p === '/api/v1/admin/overview') {
      return fulfillJsonWithBuild(
        route,
        {
          deployment_mode: 'cloud',
          billing_enabled: true,
          total_users: 1,
          active_mail_accounts: 0,
          ai_requests_7d: 0,
          credits_charged_7d: 0,
          revenue_30d_cents: 0,
          total_storage_used_bytes: 0,
          remote_attachments_count: 0,
          trend: [],
        },
        serverState,
      );
    }
    if (p === '/api/v1/admin/site-policy') {
      return fulfillJsonWithBuild(
        route,
        {
          policy: {
            open_registration: true,
            require_email_verify: false,
            deployment_mode: 'cloud',
            billing_enabled: true,
            turnstile_configured: false,
            system_smtp_configured: true,
            sentry_configured: false,
            oidc_enabled: false,
            oidc_auto_register: false,
            idle_active_window_minutes: 15,
          },
        },
        serverState,
      );
    }
    return fulfillJsonWithBuild(route, { ok: true }, serverState);
  });
}

test.describe('Global CCHP-style version update prompt', () => {
  for (const scenario of [
    {
      name: 'Auth login route on desktop (1440x900)',
      path: '/auth/login',
      authenticated: false,
      viewport: { width: 1440, height: 900 },
    },
    {
      name: 'Mail workspace route on mobile (375x812)',
      path: '/mail',
      authenticated: true,
      viewport: { width: 375, height: 812 },
    },
    {
      name: 'Admin overview route on desktop (1440x900)',
      path: '/admin/overview',
      authenticated: true,
      viewport: { width: 1440, height: 900 },
    },
  ]) {
    test(`detects new deploy, fits viewport cleanly, dismisses & reloads on ${scenario.name}`, async ({
      page,
    }) => {
      await injectBuildMetaAndEventSource(page, '1111111111111111', '1000');
      const tracker = trackRuntimeIssues(page);

      let serverState = { build: '1111111111111111', since: 1000 };
      let documentRequests = 0;
      page.on('request', (req) => {
        if (req.resourceType() === 'document') {
          documentRequests += 1;
        }
      });

      await setupVersionMocks(page, {
        authenticated: scenario.authenticated,
        getServerState: () => serverState,
      });

      await page.setViewportSize(scenario.viewport);
      await page.goto(scenario.path, { waitUntil: 'networkidle' });

      const prompt = page.getByTestId('pwa-update-prompt');
      await expect(prompt).toHaveCount(0);

      // Deploy build 2222... and focus the tab -> /version.json probe should surface the update card.
      serverState = { build: '2222222222222222', since: 2000 };
      await page.evaluate(() => window.dispatchEvent(new Event('focus')));

      await expect(prompt).toBeVisible();
      await expect(prompt).toContainText('发现新版本');

      // Check zero horizontal overflow & strict viewport bounds on mobile/desktop.
      const geometry = await page.evaluate(() => {
        const el = document.querySelector('[data-testid="pwa-update-prompt"]');
        const rect = el?.getBoundingClientRect();
        return {
          overflow: document.documentElement.scrollWidth - window.innerWidth,
          vw: window.innerWidth,
          vh: window.innerHeight,
          left: rect?.left ?? -1,
          right: rect?.right ?? -1,
          top: rect?.top ?? -1,
          bottom: rect?.bottom ?? -1,
        };
      });
      expect(geometry.overflow).toBeLessThanOrEqual(1);
      expect(geometry.left).toBeGreaterThanOrEqual(0);
      expect(geometry.right).toBeLessThanOrEqual(geometry.vw);
      expect(geometry.top).toBeGreaterThanOrEqual(0);
      expect(geometry.bottom).toBeLessThanOrEqual(geometry.vh);

      // Dismiss build 2222..., then deploy build 3333... -> card must reappear.
      await prompt.getByRole('button', { name: '稍后' }).click();
      await expect(prompt).toHaveCount(0);

      await page.waitForTimeout(300);
      serverState = { build: '3333333333333333', since: 3000 };
      await page.evaluate(() => window.dispatchEvent(new Event('focus')));
      await expect(prompt).toBeVisible();

      // Clicking "立即刷新" reloads the document onto the new build cleanly.
      const beforeReloadCount = documentRequests;
      await page.evaluate(() => {
        window.sessionStorage.setItem('__e2e_html_build', '3333333333333333');
        window.sessionStorage.setItem('__e2e_html_since', '3000');
      });
      await Promise.all([
        page.waitForURL('**/*', { waitUntil: 'load' }),
        prompt.getByRole('button', { name: '立即刷新' }).click(),
      ]);

      await expect.poll(() => documentRequests).toBeGreaterThan(beforeReloadCount);
      await expect(page.getByTestId('pwa-update-prompt')).toHaveCount(0);
      expect(tracker.errors).toEqual([]);
      expect(tracker.warnings).toEqual([]);
    });
  }
});
