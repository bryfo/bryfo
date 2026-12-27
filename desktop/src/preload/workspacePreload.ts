/// <reference lib="dom" />
import { contextBridge, ipcRenderer } from 'electron';
import type {
  BryfoAppearance,
  BryfoDesktopBridge,
  BryfoSkin,
  DesktopNotificationPayload,
  DesktopOAuthDonePayload,
  DesktopOAuthStartPayload,
} from '../shared/types';

function readArg(prefix: string, fallback: string): string {
  const found = process.argv.find((a) => a.startsWith(prefix));
  return found ? found.slice(prefix.length) : fallback;
}

const VALID_SKINS = new Set<BryfoSkin>(['contrast', 'default', 'glass', 'mouve', 'brutalism']);

function normalizeSkin(raw: string | null): BryfoSkin {
  if (raw && VALID_SKINS.has(raw as BryfoSkin)) {
    return raw as BryfoSkin;
  }
  return 'contrast';
}

function normalizeLang(raw: string | null | undefined): 'zh-CN' | 'en' {
  const value = (raw || '').trim().toLowerCase();
  if (value.startsWith('zh')) return 'zh-CN';
  return 'en';
}

function readCurrentAppearance(): BryfoAppearance {
  const root = document.documentElement;
  const classList = root?.classList;
  const dataTheme = root?.getAttribute('data-theme');
  const resolvedTheme: 'light' | 'dark' =
    classList?.contains('dark') || dataTheme === 'dark'
      ? 'dark'
      : classList?.contains('light') || dataTheme === 'light'
        ? 'light'
        : window.matchMedia?.('(prefers-color-scheme: dark)').matches
          ? 'dark'
          : 'light';

  const skin = normalizeSkin(root?.getAttribute('data-skin') ?? null);
  const rawLang = root?.getAttribute('lang') || root?.lang || navigator.language;
  const lang = normalizeLang(rawLang);
  return { resolvedTheme, skin, lang };
}

function startAppearanceSync(): void {
  let lastKey = '';
  const push = () => {
    try {
      const next = readCurrentAppearance();
      const key = `${next.resolvedTheme}:${next.skin}:${next.lang}`;
      if (key === lastKey) return;
      lastKey = key;
      ipcRenderer.send('bryfo:workspace:sync-appearance', next);
    } catch {
      // ignore detached document timing issues
    }
  };

  const attachObserver = () => {
    push();
    if (!document.documentElement) return;
    const observer = new MutationObserver(() => push());
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['class', 'data-skin', 'data-theme', 'lang'],
    });
    const mql = window.matchMedia?.('(prefers-color-scheme: dark)');
    mql?.addEventListener?.('change', push);
    window.addEventListener('load', push, { once: true });
    window.setTimeout(push, 180);
    window.setTimeout(push, 800);
  };

  if (document.readyState === 'loading') {
    window.addEventListener('DOMContentLoaded', attachObserver, { once: true });
  } else {
    attachObserver();
  }
}

const platform: 'darwin' | 'win32' | 'linux' =
  process.platform === 'darwin' ? 'darwin' : process.platform === 'win32' ? 'win32' : 'linux';

const desktopBridge: BryfoDesktopBridge = {
  platform,
  appVersion: readArg('--bryfo-app-version=', '0.1.0'),
  isLocalWorkspace: readArg('--bryfo-local-workspace=', '0') === '1',
  setUnreadBadge: (count: number) => {
    ipcRenderer.send('bryfo:workspace:set-badge', count);
  },
  notify: (payload: DesktopNotificationPayload) => {
    ipcRenderer.send('bryfo:workspace:notify', payload);
  },
  openExternal: (url: string) => ipcRenderer.invoke('bryfo:workspace:open-external', url),
  startDesktopOAuth: (payload: DesktopOAuthStartPayload) =>
    ipcRenderer.invoke('bryfo:workspace:start-oauth', payload),
  onOAuthDone: (cb: (payload: DesktopOAuthDonePayload) => void) => {
    const listener = (_evt: Electron.IpcRendererEvent, payload: DesktopOAuthDonePayload) => cb(payload);
    ipcRenderer.on('bryfo:oauth-done', listener);
    return () => ipcRenderer.removeListener('bryfo:oauth-done', listener);
  },
  openDesktopSwitcher: () => {
    ipcRenderer.send('bryfo:workspace:open-switcher');
  },
  openDesktopSettings: () => {
    ipcRenderer.send('bryfo:workspace:open-settings');
  },
};

contextBridge.exposeInMainWorld('__BRYFO_DESKTOP__', desktopBridge);
startAppearanceSync();
