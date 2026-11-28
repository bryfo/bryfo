import type { ReactNode } from 'react';
import { MemoryRouter } from 'react-router';
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import { Checkbox, Switch } from '@heroui/react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ActionBar } from '@/components/ActionBar';
import { AuthPage } from '@/components/AuthPage';
import { SenderAvatar } from '@/components/SenderAvatar';
import { PrivacyPage } from '@/features/legal/PrivacyPage';
import type { User } from '@/lib/api/types';
import { ThemeProvider } from '@/lib/theme';
import { setLanguagePreference } from '@/shared/i18n';

MotionGlobalConfig.skipAnimations = true;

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

describe('SenderAvatar', () => {
  const OriginalImage = window.Image;

  afterEach(() => {
    cleanup();
    window.Image = OriginalImage;
  });

  it('renders initials fallback when no valid email domain is provided', () => {
    const { container } = render(<SenderAvatar name="Ada Lovelace" email="not-an-email" />);
    expect(screen.getByText('AL')).toBeTruthy();
    expect(container.querySelector('img')).toBeNull();
  });

  it('requests BIMI avatar for valid email domain and renders img when loaded', async () => {
    const loadedSrcs: string[] = [];

    class MockLoadedImage {
      private _src = '';
      complete = false;
      naturalWidth = 0;
      onload: ((event: { currentTarget: MockLoadedImage }) => void) | null = null;
      onerror: ((event: { currentTarget: MockLoadedImage }) => void) | null = null;
      referrerPolicy = '';
      crossOrigin: string | null = null;

      addEventListener(event: string, listener: (ev: { currentTarget: MockLoadedImage }) => void) {
        if (event === 'load') this.onload = listener;
        if (event === 'error') this.onerror = listener;
      }
      removeEventListener() {
        // no-op
      }
      get src() {
        return this._src;
      }
      set src(value: string) {
        this._src = value;
        loadedSrcs.push(value);
        queueMicrotask(() => {
          this.complete = true;
          this.naturalWidth = 64;
          this.onload?.({ currentTarget: this });
        });
      }
    }

    window.Image = MockLoadedImage as unknown as typeof window.Image;

    const { container } = render(
      <SenderAvatar name="Grace Hopper" email="grace@bimi-ok.example" size="sm" />,
    );

    await waitFor(() => {
      const img = container.querySelector('img');
      expect(img).not.toBeNull();
      expect(img?.getAttribute('src')).toBe('/api/v1/bimi/bimi-ok.example');
      expect(img?.getAttribute('alt')).toBe('Grace Hopper');
    });
    expect(loadedSrcs).toContain('/api/v1/bimi/bimi-ok.example');
  });

  it('falls back to initials when BIMI image fails to load', async () => {
    class MockFailedImage {
      private _src = '';
      complete = false;
      naturalWidth = 0;
      onerror: ((event: { currentTarget: MockFailedImage }) => void) | null = null;
      referrerPolicy = '';
      crossOrigin: string | null = null;

      addEventListener(event: string, listener: (ev: { currentTarget: MockFailedImage }) => void) {
        if (event === 'error') this.onerror = listener;
      }
      removeEventListener() {
        // no-op
      }
      get src() {
        return this._src;
      }
      set src(value: string) {
        this._src = value;
        queueMicrotask(() => {
          this.complete = true;
          this.naturalWidth = 0;
          this.onerror?.({ currentTarget: this });
        });
      }
    }

    window.Image = MockFailedImage as unknown as typeof window.Image;

    const { container } = render(
      <SenderAvatar name="Alan Turing" email="alan@bimi-fail.example" />,
    );

    await waitFor(() => {
      expect(screen.getByText('AT')).toBeTruthy();
      expect(container.querySelector('img')).toBeNull();
    });
  });
});

describe('ActionBar', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders nothing when closed and renders toolbar children when open', () => {
    const onArchive = vi.fn();
    const { rerender } = render(
      <TestProviders>
        <ActionBar isOpen={false}>
          <button type="button" onClick={onArchive}>
            归档
          </button>
        </ActionBar>
      </TestProviders>,
    );

    expect(screen.queryByRole('toolbar', { name: 'Bulk email actions' })).toBeNull();

    rerender(
      <TestProviders>
        <ActionBar isOpen={true}>
          <button type="button" onClick={onArchive}>
            归档
          </button>
        </ActionBar>
      </TestProviders>,
    );

    const toolbar = screen.getByRole('toolbar', { name: 'Bulk email actions' });
    expect(toolbar).toBeTruthy();
    const btn = screen.getByRole('button', { name: '归档' });
    fireEvent.click(btn);
    expect(onArchive).toHaveBeenCalledTimes(1);
  });
});

describe('AuthPage', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(() => {
    setLanguagePreference('zh-CN');
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('switches between login and invite-register tabs with expected validation fields', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ password_enabled: true, oidc_enabled: false, oidc_provider_name: '' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    const onSuccess = vi.fn();
    const { container } = render(
      <TestProviders>
        <AuthPage onSuccess={onSuccess} />
      </TestProviders>,
    );

    // Default login mode on '/' hides redundant backToHome link, shows Bryfo brand and privacy guide link
    expect(screen.queryByRole('link', { name: '返回首页' })).toBeNull();
    expect(screen.getByText('Bryfo')).toBeTruthy();
    expect(screen.getByRole('button', { name: '登录' })).toBeTruthy();
    const loginPrivacyLink = screen.getByRole('link', { name: /如何处理你的隐私数据/ });
    expect(loginPrivacyLink.getAttribute('href')).toBe('/privacy');
    const emailInput = container.querySelector('input[name="email"]') as HTMLInputElement | null;
    const passwordInput = container.querySelector('input[name="password"]') as HTMLInputElement | null;
    expect(emailInput).not.toBeNull();
    expect(passwordInput).not.toBeNull();
    expect(emailInput?.required).toBe(true);
    expect(passwordInput?.required).toBe(true);
    expect(passwordInput?.minLength).toBe(8);
    expect(container.querySelector('input[name="invite_code"]')).toBeNull();

    // Switch to invite registration tab
    const registerTab = screen.getByRole('tab', { name: '注册' });
    fireEvent.click(registerTab);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: '创建账号' })).toBeTruthy();
    });

    const displayNameInput = container.querySelector('input[name="display_name"]') as HTMLInputElement | null;
    const inviteInput = container.querySelector('input[name="invite_code"]') as HTMLInputElement | null;
    expect(displayNameInput).not.toBeNull();
    expect(inviteInput).not.toBeNull();
    expect(inviteInput?.required).toBe(true);
    const registerTermsLink = screen.getByRole('link', { name: /服务条款（版本 2026-11）/ });
    expect(registerTermsLink.getAttribute('href')).toBe('/terms');
    const registerPrivacyLink = screen.getByRole('link', { name: /隐私与数据处理说明（版本 2026-11）/ });
    expect(registerPrivacyLink.getAttribute('href')).toBe('/privacy');

    // Switch back to login tab
    fireEvent.click(screen.getByRole('tab', { name: '登录' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: '登录' })).toBeTruthy();
    });
    expect(container.querySelector('input[name="invite_code"]')).toBeNull();
  });

  it('submits login credentials, handles API errors, and supports OIDC provider link', async () => {
    const sampleUser: User = {
      id: 'u-1',
      email: 'tester@example.com',
      display_name: 'Tester',
      role: 'member',
      totp_enabled: false,
      is_active: true,
      created_at: '2026-01-01T00:00:00Z',
    };

    // 1. Providers response (with OIDC enabled)
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({ password_enabled: true, oidc_enabled: true, oidc_provider_name: 'CorpSSO' }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    // 2. First login attempt -> 401 invalid credentials
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ error: 'invalid email or password' }), {
        status: 401,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    // 3. Second login attempt -> 200 success
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ user: sampleUser }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    const onSuccess = vi.fn();
    const { container } = render(
      <TestProviders>
        <AuthPage onSuccess={onSuccess} />
      </TestProviders>,
    );

    // OIDC SSO button should appear once providers load
    await waitFor(() => {
      expect(screen.getByText(/CorpSSO/)).toBeTruthy();
    });

    const emailInput = container.querySelector('input[name="email"]') as HTMLInputElement;
    const passwordInput = container.querySelector('input[name="password"]') as HTMLInputElement;
    const form = container.querySelector('form') as HTMLFormElement;

    fireEvent.change(emailInput, { target: { value: 'tester@example.com' } });
    fireEvent.change(passwordInput, { target: { value: 'wrongpassword' } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect(screen.getByText('invalid email or password')).toBeTruthy();
    });
    expect(onSuccess).not.toHaveBeenCalled();

    fireEvent.change(passwordInput, { target: { value: 'correctpassword' } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect(onSuccess).toHaveBeenCalledWith(sampleUser);
    });
  });

  it('transitions to two-factor TOTP verification step when login returns totp_required', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ password_enabled: true, oidc_enabled: false, oidc_provider_name: '' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ totp_required: true }), {
        status: 202,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    const { container } = render(
      <TestProviders>
        <AuthPage onSuccess={vi.fn()} />
      </TestProviders>,
    );

    const emailInput = container.querySelector('input[name="email"]') as HTMLInputElement;
    const passwordInput = container.querySelector('input[name="password"]') as HTMLInputElement;
    const form = container.querySelector('form') as HTMLFormElement;

    fireEvent.change(emailInput, { target: { value: '2fa@example.com' } });
    fireEvent.change(passwordInput, { target: { value: 'password123' } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect(screen.getByText(/两步验证码/)).toBeTruthy();
      expect(screen.getByRole('button', { name: '验证并登录' })).toBeTruthy();
    });
  });

  it('renders top-left backToHome link on /login while hiding it on /', () => {
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ password_enabled: true, oidc_enabled: false, oidc_provider_name: '' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    window.history.replaceState({}, '', '/login');
    try {
      render(
        <TestProviders>
          <AuthPage onSuccess={vi.fn()} />
        </TestProviders>,
      );
      const backLink = screen.getByRole('link', { name: '返回首页' });
      expect(backLink.getAttribute('href')).toBe('/');
    } finally {
      window.history.replaceState({}, '', '/');
    }
  });
});

describe('HeroUI v3 Switch and Checkbox interactivity', () => {
  afterEach(() => {
    cleanup();
  });

  it('toggles Switch when Control is wrapped inside Switch.Content', () => {
    const onChange = vi.fn();
    render(
      <Switch aria-label="测试总开关" isSelected={false} onChange={onChange}>
        <Switch.Content>
          <Switch.Control>
            <Switch.Thumb />
          </Switch.Control>
        </Switch.Content>
      </Switch>,
    );
    const control = screen.getByRole('switch', { name: '测试总开关' });
    fireEvent.click(control);
    expect(onChange).toHaveBeenCalledWith(true);
  });

  it('toggles Checkbox when Control is wrapped inside Checkbox.Content', () => {
    const onChange = vi.fn();
    render(
      <Checkbox aria-label="测试勾选框" isSelected={false} onChange={onChange}>
        <Checkbox.Content>
          <Checkbox.Control>
            <Checkbox.Indicator />
          </Checkbox.Control>
        </Checkbox.Content>
      </Checkbox>,
    );
    const box = screen.getByRole('checkbox', { name: '测试勾选框' });
    fireEvent.click(box);
    expect(onChange).toHaveBeenCalledWith(true);
  });

  it('notifies mounted auth query observer immediately on logout cache cleanup', async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(['auth', 'me'], { user: { id: 'u1', email: 'a@example.com' } });
    qc.setQueryData(['threads'], { threads: ['t1'] });

    function AuthProbe() {
      const q = useQuery<{ user: { email: string } } | null>({
        queryKey: ['auth', 'me'],
        queryFn: async () => null,
        enabled: false,
      });
      return <div>{q.data?.user ? `signed-in:${q.data.user.email}` : 'signed-out'}</div>;
    }

    render(
      <QueryClientProvider client={qc}>
        <AuthProbe />
      </QueryClientProvider>,
    );

    expect(screen.getByText('signed-in:a@example.com')).toBeTruthy();

    qc.setQueryData(['auth', 'me'], null);
    qc.removeQueries({
      predicate: (query) => !(query.queryKey[0] === 'auth' && query.queryKey[1] === 'me'),
    });

    await waitFor(() => {
      expect(screen.getByText('signed-out')).toBeTruthy();
    });
    expect(qc.getQueryData(['threads'])).toBeUndefined();
  });
});

describe('PrivacyPage (in-app /privacy route)', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(async () => {
    vi.stubGlobal('fetch', fetchMock);
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ error: 'unauthorized' }), {
        status: 401,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    await setLanguagePreference('zh-CN');
  });

  afterEach(async () => {
    cleanup();
    vi.unstubAllGlobals();
    fetchMock.mockReset();
    await setLanguagePreference('zh-CN');
  });

  it('loads lazy privacy translations and renders key sections in zh-CN and en', async () => {
    render(
      <MemoryRouter initialEntries={['/privacy']}>
        <TestProviders>
          <PrivacyPage />
        </TestProviders>
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(screen.getByRole('heading', { level: 1, name: 'Bryfo 如何处理与保护你的隐私数据' })).toBeTruthy();
    });
    expect(screen.getByRole('heading', { level: 2, name: '1. 核心隐私承诺' })).toBeTruthy();
    expect(screen.getByRole('heading', { level: 2, name: '7. 保留期限、导出与永久删除（GDPR）' })).toBeTruthy();

    await setLanguagePreference('en');
    await waitFor(() => {
      expect(screen.getByRole('heading', { level: 1, name: 'How Bryfo handles and protects your privacy data' })).toBeTruthy();
    });
    expect(screen.getByRole('heading', { level: 2, name: '1. Core Privacy Commitments' })).toBeTruthy();
    expect(screen.getByRole('heading', { level: 2, name: '7. Retention, Export & Permanent Erasure' })).toBeTruthy();
  });
});
