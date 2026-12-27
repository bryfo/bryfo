import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import type { KeyboardEvent } from 'react';
import { isPlainEnterSubmit } from '@/lib/ime';
import { SafeQuotedHtmlPreview } from '@/lib/safeHtml';
import {
  getDesktopBridge,
  hasDesktopWorkspaceSwitcher,
  isDesktopApp,
  isMobileNativeApp,
  openDesktopSettings,
  openDesktopWorkspaceSwitcher,
  registerMobileBackHandler,
  sendDesktopNotification,
  setDesktopUnreadBadge,
  syncNativeAppearance,
  type BryfoDesktopBridge,
} from '@/lib/desktop/bridge';

afterEach(() => {
  cleanup();
  delete window.__BRYFO_DESKTOP__;
  delete window.__BRYFO_HANDLE_BACK__;
});

function fakeKeyEvent(overrides: {
  key?: string;
  shiftKey?: boolean;
  ctrlKey?: boolean;
  metaKey?: boolean;
  altKey?: boolean;
  isComposing?: boolean;
  keyCode?: number;
}): KeyboardEvent {
  return {
    key: overrides.key ?? 'Enter',
    shiftKey: overrides.shiftKey ?? false,
    ctrlKey: overrides.ctrlKey ?? false,
    metaKey: overrides.metaKey ?? false,
    altKey: overrides.altKey ?? false,
    keyCode: overrides.keyCode ?? 13,
    nativeEvent: {
      isComposing: overrides.isComposing ?? false,
    },
  } as unknown as KeyboardEvent;
}

describe('isPlainEnterSubmit', () => {
  it('accepts plain non-composing Enter', () => {
    expect(isPlainEnterSubmit(fakeKeyEvent({ key: 'Enter', isComposing: false, keyCode: 13 }))).toBe(true);
  });

  it('blocks IME composition Enter via isComposing and Safari keyCode 229', () => {
    expect(isPlainEnterSubmit(fakeKeyEvent({ key: 'Enter', isComposing: true, keyCode: 13 }))).toBe(false);
    expect(isPlainEnterSubmit(fakeKeyEvent({ key: 'Enter', isComposing: false, keyCode: 229 }))).toBe(false);
  });

  it('ignores modified Enter and non-Enter keys', () => {
    expect(isPlainEnterSubmit(fakeKeyEvent({ key: 'Enter', shiftKey: true }))).toBe(false);
    expect(isPlainEnterSubmit(fakeKeyEvent({ key: 'Enter', ctrlKey: true }))).toBe(false);
    expect(isPlainEnterSubmit(fakeKeyEvent({ key: 'Escape' }))).toBe(false);
  });
});

describe('SafeQuotedHtmlPreview', () => {
  it('strips scripts, event handlers, and javascript URLs while keeping safe content', () => {
    const { container } = render(
      <SafeQuotedHtmlPreview
        html={`<blockquote><p>Hello <strong>world</strong></p><script>window.__xss=1</script><img src="x" onerror="window.__xss=2" /><a href="javascript:alert(1)">Bad</a><a href="https://example.com">Good</a></blockquote>`}
      />,
    );
    expect(container.querySelector('script')).toBeNull();
    const img = container.querySelector('img');
    expect(img?.getAttribute('onerror')).toBeNull();
    const links = Array.from(container.querySelectorAll('a'));
    const bad = links.find((a) => a.textContent === 'Bad');
    expect(bad?.getAttribute('href')).toBeNull();
    const good = links.find((a) => a.textContent === 'Good');
    expect(good?.getAttribute('href')).toBe('https://example.com');
    expect(good?.getAttribute('rel')).toContain('noopener');
    expect(container.textContent).toContain('Hello world');
  });
});

describe('DesktopBridge', () => {
  it('returns null and safely no-ops outside Electron', () => {
    expect(getDesktopBridge()).toBeNull();
    expect(isDesktopApp()).toBe(false);
    expect(hasDesktopWorkspaceSwitcher()).toBe(false);
    expect(openDesktopWorkspaceSwitcher()).toBe(false);
    expect(openDesktopSettings()).toBe(false);
    expect(() => setDesktopUnreadBadge(5)).not.toThrow();
    expect(() => sendDesktopNotification({ title: 'T', body: 'B' })).not.toThrow();
  });

  it('forwards badge counts, notifications, switcher, and settings when desktop bridge is injected', () => {
    const setUnreadBadge = vi.fn();
    const notify = vi.fn();
    const openDesktopSwitcher = vi.fn();
    const openSettings = vi.fn();
    const mockBridge: BryfoDesktopBridge = {
      platform: 'linux',
      appVersion: '0.1.0',
      isLocalWorkspace: false,
      setUnreadBadge,
      notify,
      openExternal: vi.fn().mockResolvedValue(undefined),
      startDesktopOAuth: vi.fn().mockResolvedValue(undefined),
      onOAuthDone: vi.fn(() => () => {}),
      openDesktopSwitcher,
      openDesktopSettings: openSettings,
    };
    window.__BRYFO_DESKTOP__ = mockBridge;

    expect(isDesktopApp()).toBe(true);
    expect(hasDesktopWorkspaceSwitcher()).toBe(true);
    expect(openDesktopWorkspaceSwitcher()).toBe(true);
    expect(openDesktopSwitcher).toHaveBeenCalledTimes(1);
    expect(openDesktopSettings()).toBe(true);
    expect(openSettings).toHaveBeenCalledTimes(1);

    setDesktopUnreadBadge(3.9);
    expect(setUnreadBadge).toHaveBeenCalledWith(3);
    setDesktopUnreadBadge(-5);
    expect(setUnreadBadge).toHaveBeenCalledWith(0);

    sendDesktopNotification({ title: 'Bryfo', body: 'New mail', url: '/mail' });
    expect(notify).toHaveBeenCalledWith({ title: 'Bryfo', body: 'New mail', url: '/mail' });
  });

  it('handles older desktop bridges without optional switcher/settings methods and catches errors', () => {
    window.__BRYFO_DESKTOP__ = {
      platform: 'darwin',
      appVersion: '0.0.9',
      isLocalWorkspace: true,
      setUnreadBadge: vi.fn(),
      notify: vi.fn(),
      openExternal: vi.fn().mockResolvedValue(undefined),
      startDesktopOAuth: vi.fn().mockResolvedValue(undefined),
      onOAuthDone: vi.fn(() => () => {}),
    };

    expect(hasDesktopWorkspaceSwitcher()).toBe(false);
    expect(openDesktopWorkspaceSwitcher()).toBe(false);
    expect(openDesktopSettings()).toBe(false);

    window.__BRYFO_DESKTOP__ = {
      ...window.__BRYFO_DESKTOP__,
      openDesktopSwitcher: vi.fn(() => {
        throw new Error('bridge error');
      }),
      openDesktopSettings: vi.fn(() => {
        throw new Error('bridge error');
      }),
    };

    expect(hasDesktopWorkspaceSwitcher()).toBe(true);
    expect(openDesktopWorkspaceSwitcher()).toBe(false);
    expect(openDesktopSettings()).toBe(false);
  });

  it('detects mobile native platforms via isMobileNativeApp', () => {
    expect(isMobileNativeApp()).toBe(false);

    const makeBridge = (platform: BryfoDesktopBridge['platform']): BryfoDesktopBridge => ({
      platform,
      appVersion: '0.1.0',
      isLocalWorkspace: false,
      setUnreadBadge: vi.fn(),
      notify: vi.fn(),
      openExternal: vi.fn().mockResolvedValue(undefined),
      startDesktopOAuth: vi.fn().mockResolvedValue(undefined),
      onOAuthDone: vi.fn(() => () => {}),
    });

    for (const desktopPlatform of ['linux', 'darwin', 'win32'] as const) {
      window.__BRYFO_DESKTOP__ = makeBridge(desktopPlatform);
      expect(isMobileNativeApp()).toBe(false);
    }

    for (const mobilePlatform of ['android', 'ios'] as const) {
      window.__BRYFO_DESKTOP__ = makeBridge(mobilePlatform);
      expect(isMobileNativeApp()).toBe(true);
    }
  });

  it('dispatches registerMobileBackHandler in LIFO order and cleans up window.__BRYFO_HANDLE_BACK__', () => {
    const order: string[] = [];
    const baseHandler = vi.fn(() => {
      order.push('base');
      return true;
    });
    const middleHandler = vi.fn(() => {
      order.push('middle');
      return false;
    });
    const topHandler = vi.fn(() => {
      order.push('top');
      return true;
    });

    const unregBase = registerMobileBackHandler(baseHandler);
    const unregMiddle = registerMobileBackHandler(middleHandler);
    const unregTop = registerMobileBackHandler(topHandler);

    expect(typeof window.__BRYFO_HANDLE_BACK__).toBe('function');
    expect(window.__BRYFO_HANDLE_BACK__?.()).toBe(true);
    expect(order).toEqual(['top']);

    order.length = 0;
    unregTop();
    // Double unsubscribe should be idempotent
    unregTop();
    expect(window.__BRYFO_HANDLE_BACK__?.()).toBe(true);
    expect(order).toEqual(['middle', 'base']);

    order.length = 0;
    unregBase();
    expect(window.__BRYFO_HANDLE_BACK__?.()).toBe(false);
    expect(order).toEqual(['middle']);

    unregMiddle();
    expect(window.__BRYFO_HANDLE_BACK__).toBeUndefined();
  });

  it('delegates syncNativeAppearance safely and catches bridge errors', () => {
    expect(() =>
      syncNativeAppearance({ skin: 'contrast', resolvedTheme: 'dark', lang: 'en' }),
    ).not.toThrow();

    const syncAppearance = vi.fn();
    window.__BRYFO_DESKTOP__ = {
      platform: 'android',
      appVersion: '0.1.0',
      isLocalWorkspace: false,
      setUnreadBadge: vi.fn(),
      notify: vi.fn(),
      openExternal: vi.fn().mockResolvedValue(undefined),
      startDesktopOAuth: vi.fn().mockResolvedValue(undefined),
      onOAuthDone: vi.fn(() => () => {}),
      syncAppearance,
    };

    syncNativeAppearance({ skin: 'glass', resolvedTheme: 'light', lang: 'zh-CN' });
    expect(syncAppearance).toHaveBeenCalledWith({
      skin: 'glass',
      resolvedTheme: 'light',
      lang: 'zh-CN',
    });

    window.__BRYFO_DESKTOP__ = {
      ...window.__BRYFO_DESKTOP__,
      syncAppearance: vi.fn(() => {
        throw new Error('sync failed');
      }),
    };
    expect(() =>
      syncNativeAppearance({ skin: 'default', resolvedTheme: 'dark', lang: 'en' }),
    ).not.toThrow();
  });
});
