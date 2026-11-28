import '@/shared/i18n';
import { Toast } from '@heroui/react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/lib/pwa/swRegister', () => ({
  loadRegisterSW: vi.fn(async () => ({
    registerSW: vi.fn(() => vi.fn(async () => {})),
  })),
}));

import { PwaUpdatePrompt } from '@/components/PwaUpdatePrompt';
import { registerDirtyGuard, resetDirtyGuardsForTest } from '@/lib/pwa/dirtyGuard';
import {
  decidePreloadRecovery,
  installPreloadErrorHandler,
  STALE_RELOAD_STORAGE_KEY,
  webBuildMonitor,
} from '@/lib/pwa/webBuild';
import { ThemeProvider } from '@/lib/theme';
import { setLanguagePreference } from '@/shared/i18n';

function setBuildMeta(build: string | null): void {
  document.querySelector('meta[name="bryfo-build"]')?.remove();
  if (build !== null) {
    const meta = document.createElement('meta');
    meta.setAttribute('name', 'bryfo-build');
    meta.setAttribute('content', build);
    document.head.appendChild(meta);
  }
}

function renderPrompt(onReload = vi.fn()) {
  return {
    onReload,
    ...render(
      <ThemeProvider>
        <MemoryRouter>
          <Toast.Provider placement="top" />
          <PwaUpdatePrompt onReload={onReload} />
        </MemoryRouter>
      </ThemeProvider>,
    ),
  };
}

describe('PwaUpdatePrompt & stale preload recovery', () => {
  beforeEach(async () => {
    await setLanguagePreference('zh-CN');
    setBuildMeta('1111111111111111');
    window.sessionStorage.clear();
    resetDirtyGuardsForTest();
    webBuildMonitor.resetForTest();
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ build: '1111111111111111', since: 1000 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
  });

  afterEach(() => {
    cleanup();
    setBuildMeta(null);
    window.sessionStorage.clear();
    resetDirtyGuardsForTest();
    webBuildMonitor.resetForTest();
    vi.restoreAllMocks();
  });

  it('shows CCHP-style update alert when response header build changes, supports dismiss & next build, and reloads on action', async () => {
    const { onReload } = renderPrompt();
    expect(screen.queryByTestId('pwa-update-prompt')).toBeNull();

    webBuildMonitor.observeHeaders(
      new Headers({
        'X-Bryfo-Web-Build': '2222222222222222',
        'X-Bryfo-Web-Target-Since': '2000',
      }),
    );

    const prompt = await screen.findByTestId('pwa-update-prompt');
    expect(prompt.textContent).toContain('发现新版本');

      fireEvent.click(screen.getByRole('button', { name: '稍后' }));
      await waitFor(() => {
        expect(screen.queryByTestId('pwa-update-prompt')).toBeNull();
      });

      // Late Service Worker precache completion for the SAME build must NOT re-open a dismissed prompt
      webBuildMonitor.markSwNeedRefresh(true);
      expect(screen.queryByTestId('pwa-update-prompt')).toBeNull();

      webBuildMonitor.observeHeaders(
        new Headers({
          'X-Bryfo-Web-Build': '3333333333333333',
          'X-Bryfo-Web-Target-Since': '3000',
        }),
      );

      await screen.findByTestId('pwa-update-prompt');
      fireEvent.click(screen.getByRole('button', { name: '立即刷新' }));
      await waitFor(() => {
        expect(onReload).toHaveBeenCalledTimes(1);
      });
    });

  it('asks for confirmation before reloading when a dirty guard is active', async () => {
    const unregister = registerDirtyGuard(() => true);
    try {
      const { onReload } = renderPrompt();
      webBuildMonitor.observeTarget('2222222222222222', 2000);

      await screen.findByTestId('pwa-update-prompt');
      fireEvent.click(screen.getByRole('button', { name: '立即刷新' }));

      expect(onReload).not.toHaveBeenCalled();
      expect(await screen.findByText('现在更新？')).toBeTruthy();

      const reloadButtons = screen.getAllByRole('button', { name: '立即刷新' });
      fireEvent.click(reloadButtons[reloadButtons.length - 1]);

      await waitFor(() => {
        expect(onReload).toHaveBeenCalledTimes(1);
      });
    } finally {
      unregister();
    }
  });

  it('auto-reloads once on first vite:preloadError when clean and falls back to stale-assets prompt inside loop window', async () => {
    expect(
      decidePreloadRecovery({
        runningBuild: '1111111111111111',
        stored: null,
        now: 10_000,
        dirty: false,
      }),
    ).toBe('reload');

    expect(
      decidePreloadRecovery({
        runningBuild: '1111111111111111',
        stored: { build: '1111111111111111', at: 5_000 },
        now: 10_000,
        dirty: false,
      }),
    ).toBe('prompt');

    const { onReload } = renderPrompt();
    const preloadReload = vi.fn();
    const uninstall = installPreloadErrorHandler(preloadReload);

    try {
      window.dispatchEvent(new Event('vite:preloadError', { cancelable: true }));
      await waitFor(() => {
        expect(preloadReload).toHaveBeenCalledTimes(1);
      });
      expect(window.sessionStorage.getItem(STALE_RELOAD_STORAGE_KEY)).toContain('1111111111111111');

      // A second preload failure for the same build inside 60s avoids reload loops and prompts instead.
      window.dispatchEvent(new Event('vite:preloadError', { cancelable: true }));
      const stalePrompt = await screen.findByTestId('pwa-update-prompt');
      expect(stalePrompt.textContent).toContain('页面已更新，请刷新');
      expect(preloadReload).toHaveBeenCalledTimes(1);
      expect(onReload).not.toHaveBeenCalled();
    } finally {
      uninstall();
    }
  });

  it('silently promotes a catch-up waiting Service Worker without re-prompting when runningBuild already matches targetBuild', async () => {
    const postMessage = vi.fn();
    const origSW = Object.getOwnPropertyDescriptor(navigator, 'serviceWorker');
    const origProd = import.meta.env.PROD;
    import.meta.env.PROD = true;

    let capturedOptions: {
      onNeedRefresh?: () => void;
      onNeedReload?: () => void;
      onRegisteredSW?: (url: string, reg: ServiceWorkerRegistration) => void;
    } | null = null;

    const { loadRegisterSW } = await import('@/lib/pwa/swRegister');
    vi.mocked(loadRegisterSW).mockResolvedValueOnce({
      registerSW: vi.fn((opts) => {
        capturedOptions = opts ?? null;
        return vi.fn(async () => {});
      }),
    });

    const fakeReg = {
      waiting: { postMessage },
      update: vi.fn(async () => {}),
    } as unknown as ServiceWorkerRegistration;

    Object.defineProperty(navigator, 'serviceWorker', {
      configurable: true,
      value: {
        getRegistration: vi.fn(async () => fakeReg),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      },
    });

    try {
      const { onReload } = renderPrompt();
      await waitFor(() => {
        expect(capturedOptions).not.toBeNull();
      });

      capturedOptions!.onRegisteredSW?.('/sw.js', fakeReg);
      capturedOptions!.onNeedRefresh?.();

      await waitFor(() => {
        expect(postMessage).toHaveBeenCalledWith({ type: 'SKIP_WAITING' });
      });
      expect(screen.queryByTestId('pwa-update-prompt')).toBeNull();
      expect(onReload).not.toHaveBeenCalled();
    } finally {
      import.meta.env.PROD = origProd;
      if (origSW) {
        Object.defineProperty(navigator, 'serviceWorker', origSW);
      } else {
        Reflect.deleteProperty(navigator, 'serviceWorker');
      }
    }
  });
});
