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

export interface BryfoDesktopBridge {
  readonly platform: 'darwin' | 'win32' | 'linux';
  readonly appVersion: string;
  readonly isLocalWorkspace: boolean;
  setUnreadBadge(count: number): void;
  notify(payload: DesktopNotificationPayload): void;
  openExternal(url: string): Promise<void>;
  startDesktopOAuth(payload: DesktopOAuthStartPayload): Promise<void>;
  onOAuthDone(cb: (payload: DesktopOAuthDonePayload) => void): () => void;
  openDesktopSwitcher?: () => void;
  openDesktopSettings?: () => void;
}

declare global {
  interface Window {
    __BRYFO_DESKTOP__?: BryfoDesktopBridge;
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
