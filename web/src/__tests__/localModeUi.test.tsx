import { useState, type ReactNode } from 'react';
import { MemoryRouter } from 'react-router';
import { I18nextProvider } from 'react-i18next';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Sidebar } from '@/components/Sidebar';
import type { MailAccount, User } from '@/lib/api/types';
import type { BryfoDesktopBridge } from '@/lib/desktop/bridge';
import { ThemeProvider } from '@/lib/theme';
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
            <LazyMotion features={domMax}>{children}</LazyMotion>
          </ThemeProvider>
        </QueryClientProvider>
      </I18nextProvider>
    </MemoryRouter>
  );
}

const adminUser: User = {
  id: 'u-local-admin',
  email: 'local@example.com',
  display_name: 'Local Admin',
  role: 'admin',
  is_active: true,
  totp_enabled: false,
  created_at: '2026-12-01T00:00:00Z',
};

const sampleAccount: MailAccount = {
  id: 'acc-1',
  user_id: 'u-local-admin',
  email: 'local@example.com',
  display_name: 'Local Admin',
  provider_preset: 'custom',
  auth_type: 'password',
  imap_host: 'imap.example.com',
  imap_port: 993,
  imap_security: 'tls',
  smtp_host: 'smtp.example.com',
  smtp_port: 465,
  smtp_security: 'tls',
  username: 'local@example.com',
  server_saves_sent: true,
  color_hex: '#3b82f6',
  sync_status: 'idle',
  undo_send_seconds: 0,
  created_at: '2026-12-01T00:00:00Z',
};

function createDesktopBridgeMock(): BryfoDesktopBridge {
  return {
    platform: 'darwin',
    appVersion: '0.1.0',
    isLocalWorkspace: true,
    setUnreadBadge: vi.fn(),
    notify: vi.fn(),
    openExternal: vi.fn(async () => undefined),
    startDesktopOAuth: vi.fn(async () => undefined),
    onOAuthDone: vi.fn(() => () => undefined),
    openDesktopSwitcher: vi.fn(),
  };
}

function renderSidebar(overrides: Partial<Parameters<typeof Sidebar>[0]> = {}) {
  return render(
    <TestProviders>
      <Sidebar
        user={adminUser}
        accounts={[sampleAccount]}
        unread={{
          total_inbox: 1,
          by_account: { 'acc-1': 1 },
          by_role: { inbox: 1 },
        }}
        labels={[]}
        customFolders={[]}
        activeScope="all"
        activeFolder="inbox"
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
        onOpenSettings={vi.fn()}
        onOpenAccount={vi.fn()}
        {...overrides}
      />
    </TestProviders>,
  );
}

describe('Local Mode Sidebar UI gating', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(async () => {
    await setLanguagePreference('en');
    fetchMock.mockImplementation(
      async () =>
        new Response(JSON.stringify({}), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
    );
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    delete window.__BRYFO_DESKTOP__;
    localStorage.clear();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('hides Admin Console, Logout, and desktop workspace switcher in Local Mode even for admin with desktop bridge (en)', () => {
    window.__BRYFO_DESKTOP__ = createDesktopBridgeMock();

    renderSidebar({
      isLocalMode: true,
      onOpenAdmin: undefined,
      onLogout: undefined,
    });

    expect(screen.queryByRole('button', { name: 'Admin Console' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Sign out' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Switch Mode / Workspaces' })).toBeNull();

    expect(screen.getByRole('button', { name: 'Mail Settings' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Data & MCP' })).toBeTruthy();
  });

  it('hides Admin Console, Logout, and desktop workspace switcher in Local Mode even for admin with desktop bridge (zh-CN)', async () => {
    await setLanguagePreference('zh-CN');
    window.__BRYFO_DESKTOP__ = createDesktopBridgeMock();

    renderSidebar({
      isLocalMode: true,
      onOpenAdmin: undefined,
      onLogout: undefined,
    });

    expect(screen.queryByRole('button', { name: '管理后台' })).toBeNull();
    expect(screen.queryByRole('button', { name: '退出登录' })).toBeNull();
    expect(screen.queryByRole('button', { name: '切换工作区 / 模式' })).toBeNull();

    expect(screen.getByRole('button', { name: '邮件设置' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '数据与 MCP' })).toBeTruthy();
  });

  it('renders Admin Console and Logout buttons cleanly in non-local admin mode', () => {
    const onOpenAdmin = vi.fn();
    const onLogout = vi.fn();

    renderSidebar({
      isLocalMode: false,
      onOpenAdmin,
      onLogout,
    });

    const adminBtn = screen.getByRole('button', { name: 'Admin Console' });
    const logoutBtn = screen.getByRole('button', { name: 'Sign out' });
    expect(adminBtn).toBeTruthy();
    expect(logoutBtn).toBeTruthy();

    fireEvent.click(adminBtn);
    expect(onOpenAdmin).toHaveBeenCalledTimes(1);

    fireEvent.click(logoutBtn);
    expect(onLogout).toHaveBeenCalledTimes(1);
  });
});
