export interface DesktopOAuthStartPayload {
  kind: 'oidc' | 'mail';
  provider?: string;
  authUrl?: string;
  startPath?: string;
}

export interface DesktopOAuthDonePayload {
  kind: 'oidc' | 'mail';
  provider?: string;
  status?: 'ok' | 'error';
  ticket?: string;
  codeVerifier?: string;
  error?: string;
}

export interface DesktopNotificationPayload {
  title: string;
  body: string;
  tag?: string;
  url?: string;
}

export interface DesktopAppearancePayload {
  skin: string;
  resolvedTheme: 'light' | 'dark';
  lang: string;
}

export interface BryfoDesktopBridge {
  readonly platform: 'darwin' | 'win32' | 'linux' | 'android' | 'ios';
  readonly appVersion: string;
  readonly isLocalWorkspace: boolean;
  setUnreadBadge(count: number): void;
  notify(payload: DesktopNotificationPayload): void;
  openExternal(url: string): Promise<void>;
  startDesktopOAuth(payload: DesktopOAuthStartPayload): Promise<void>;
  onOAuthDone(cb: (payload: DesktopOAuthDonePayload) => void): () => void;
  openDesktopSwitcher?: () => void;
  openDesktopSettings?: () => void;
  syncAppearance?: (payload: DesktopAppearancePayload) => void;
  saveBase64File?: (filename: string, mimeType: string, base64Data: string) => Promise<void> | void;
}

declare global {
  interface Window {
    __BRYFO_DESKTOP__?: BryfoDesktopBridge;
    __BRYFO_HANDLE_BACK__?: () => boolean;
  }
}

export function getDesktopBridge(): BryfoDesktopBridge | null {
  if (typeof window === 'undefined') return null;
  const bridge = window.__BRYFO_DESKTOP__;
  if (!bridge || typeof bridge !== 'object') return null;
  return bridge;
}

export function isDesktopApp(): boolean {
  return getDesktopBridge() !== null;
}

export function isMobileNativeApp(): boolean {
  const platform = getDesktopBridge()?.platform;
  return platform === 'android' || platform === 'ios';
}

export function syncNativeAppearance(payload: DesktopAppearancePayload): void {
  const fn = getDesktopBridge()?.syncAppearance;
  if (typeof fn !== 'function') return;
  try {
    fn(payload);
  } catch {
    // ignore bridge errors in degraded environments
  }
}

const mobileBackHandlers: Array<{ handler: () => boolean }> = [];

function dispatchMobileBack(): boolean {
  for (let i = mobileBackHandlers.length - 1; i >= 0; i -= 1) {
    try {
      if (mobileBackHandlers[i].handler()) {
        return true;
      }
    } catch {
      // ignore handler errors and fall through to lower handlers
    }
  }
  return false;
}

export function registerMobileBackHandler(handler: () => boolean): () => void {
  if (typeof window === 'undefined') return () => {};
  const entry = { handler };
  mobileBackHandlers.push(entry);
  window.__BRYFO_HANDLE_BACK__ = dispatchMobileBack;
  let removed = false;
  return () => {
    if (removed) return;
    removed = true;
    const idx = mobileBackHandlers.indexOf(entry);
    if (idx >= 0) {
      mobileBackHandlers.splice(idx, 1);
    }
    if (mobileBackHandlers.length === 0 && window.__BRYFO_HANDLE_BACK__ === dispatchMobileBack) {
      delete window.__BRYFO_HANDLE_BACK__;
    }
  };
}

export function setDesktopUnreadBadge(count: number): void {
  const bridge = getDesktopBridge();
  if (!bridge) return;
  try {
    const safeCount = Number.isFinite(count) && count > 0 ? Math.floor(count) : 0;
    bridge.setUnreadBadge(safeCount);
  } catch {
    // ignore bridge errors in degraded environments
  }
}

export function sendDesktopNotification(payload: DesktopNotificationPayload): void {
  const bridge = getDesktopBridge();
  if (!bridge) return;
  try {
    bridge.notify(payload);
  } catch {
    // ignore bridge errors
  }
}

export function hasDesktopWorkspaceSwitcher(): boolean {
  return typeof getDesktopBridge()?.openDesktopSwitcher === 'function';
}

export function openDesktopWorkspaceSwitcher(): boolean {
  const fn = getDesktopBridge()?.openDesktopSwitcher;
  if (typeof fn !== 'function') return false;
  try {
    fn();
    return true;
  } catch {
    // ignore bridge errors in degraded environments
    return false;
  }
}

export function openDesktopSettings(): boolean {
  const fn = getDesktopBridge()?.openDesktopSettings;
  if (typeof fn !== 'function') return false;
  try {
    fn();
    return true;
  } catch {
    // ignore bridge errors in degraded environments
    return false;
  }
}
