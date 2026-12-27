import fs from 'node:fs';
import path from 'node:path';
import {
  app,
  Menu,
  nativeImage,
  Notification,
  Tray,
  type BrowserWindow,
  type MenuItemConstructorOptions,
  type NativeImage,
} from 'electron';
import type { DesktopNotificationPayload, WorkspaceConfig, WorkspaceKind } from '../shared/types';

function resolveTrayIconPath(filename: string): string | null {
  const candidates = [
    path.join(process.resourcesPath, 'tray', filename),
    path.join(app.getAppPath(), 'build', filename),
    path.resolve(__dirname, '../../build', filename),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      return candidate;
    }
  }
  return null;
}

function loadTrayIcon(): NativeImage | null {
  const isMac = process.platform === 'darwin';
  const filename = isMac ? 'trayTemplate.png' : 'tray.png';
  const iconPath = resolveTrayIconPath(filename);
  if (!iconPath) {
    return null;
  }
  const img = nativeImage.createFromPath(iconPath);
  if (img.isEmpty()) {
    return null;
  }
  if (isMac) {
    img.setTemplateImage(true);
  }
  return img;
}

export class TrayAndNotifyManager {
  private tray: Tray | null = null;
  private lang: 'zh-CN' | 'en' = (app.getLocale() || '').toLowerCase().startsWith('zh') ? 'zh-CN' : 'en';
  private workspaces: WorkspaceConfig[] = [];
  private activeWorkspaceId = '';
  private readonly unreadByWorkspace = new Map<string, number>();
  private readonly getMainWindow: () => BrowserWindow | null;
  private readonly ensureMainWindow: () => BrowserWindow;
  private readonly onFocusWorkspace: (workspaceId: string, targetPath?: string) => void;
  private readonly onOpenSwitcher?: () => void;
  private readonly onOpenSettings?: () => void;
  private readonly onQuit: () => void;

  constructor(opts: {
    getMainWindow: () => BrowserWindow | null;
    ensureMainWindow: () => BrowserWindow;
    onFocusWorkspace: (workspaceId: string, targetPath?: string) => void;
    onOpenSwitcher?: () => void;
    onOpenSettings?: () => void;
    onQuit: () => void;
  }) {
    this.getMainWindow = opts.getMainWindow;
    this.ensureMainWindow = opts.ensureMainWindow;
    this.onFocusWorkspace = opts.onFocusWorkspace;
    this.onOpenSwitcher = opts.onOpenSwitcher;
    this.onOpenSettings = opts.onOpenSettings;
    this.onQuit = opts.onQuit;
  }

  initTray(): boolean {
    if (this.tray) return true;
    try {
      const icon = loadTrayIcon();
      if (!icon) {
        this.tray = null;
        return false;
      }
      this.tray = new Tray(icon);
      this.tray.setToolTip('Bryfo Mail');
      this.tray.on('click', () => {
        this.showMainWindow();
      });
      this.refreshTrayMenu();
      return true;
    } catch {
      // Headless or tray-less Linux desktop environments can degrade gracefully.
      this.tray = null;
      return false;
    }
  }

  hasTray(): boolean {
    return this.tray !== null && !this.tray.isDestroyed();
  }

  private showMainWindow(): void {
    const existing = this.getMainWindow();
    const win = existing && !existing.isDestroyed() ? existing : this.ensureMainWindow();
    if (!win || win.isDestroyed()) return;
    if (win.isMinimized()) win.restore();
    win.show();
    win.focus();
  }

  setLanguage(lang: 'zh-CN' | 'en'): void {
    if (this.lang === lang) return;
    this.lang = lang;
    this.refreshTrayMenu();
  }

  setWorkspaces(workspaces: WorkspaceConfig[], activeWorkspaceId: string): void {
    this.workspaces = [...workspaces];
    this.activeWorkspaceId = activeWorkspaceId;
    this.refreshTrayMenu();
  }

  private getWorkspaceKindLabel(kind: WorkspaceKind, isZh: boolean): string {
    if (kind === 'local') return isZh ? '本地' : 'Local';
    if (kind === 'cloud') return isZh ? '云端' : 'Cloud';
    return isZh ? '自部署' : 'Self-hosted';
  }

  private refreshTrayMenu(): void {
    if (!this.hasTray() || !this.tray) return;
    const total = this.getTotalUnread();
    const isZh = this.lang === 'zh-CN';
    const openLabel = isZh
      ? total > 0
        ? `打开 Bryfo（${total} 封未读）`
        : '打开 Bryfo'
      : total > 0
        ? `Open Bryfo (${total} unread)`
        : 'Open Bryfo';
    const quitLabel = isZh ? '退出 Bryfo' : 'Quit Bryfo';
    const tooltip = isZh
      ? total > 0
        ? `Bryfo 邮箱 — ${total} 封未读`
        : 'Bryfo 邮箱'
      : total > 0
        ? `Bryfo Mail — ${total} unread`
        : 'Bryfo Mail';

    const template: MenuItemConstructorOptions[] = [
      {
        label: openLabel,
        click: () => this.showMainWindow(),
      },
      { type: 'separator' },
    ];

    if (this.workspaces.length > 0) {
      for (const ws of this.workspaces) {
        const kindTag = this.getWorkspaceKindLabel(ws.kind, isZh);
        const rawUnread = this.unreadByWorkspace.get(ws.id) ?? ws.unreadCount ?? 0;
        const unread = Number.isFinite(rawUnread) && rawUnread > 0 ? Math.floor(rawUnread) : 0;
        const detail = unread > 0 ? `${kindTag} · ${unread}` : kindTag;
        const label = isZh ? `${ws.name}（${detail}）` : `${ws.name} (${detail})`;
        template.push({
          label,
          type: 'radio',
          checked: ws.id === this.activeWorkspaceId,
          click: () => {
            this.showMainWindow();
            this.onFocusWorkspace(ws.id);
          },
        });
      }
      template.push({ type: 'separator' });
    }

    if (this.onOpenSwitcher) {
      template.push({
        label: isZh ? '切换模式 / 添加工作区…' : 'Switch Mode / Add Workspace…',
        click: () => {
          this.showMainWindow();
          this.onOpenSwitcher?.();
        },
      });
    }

    if (this.onOpenSettings) {
      template.push({
        label: isZh ? '桌面端设置…' : 'Desktop Settings…',
        click: () => {
          this.showMainWindow();
          this.onOpenSettings?.();
        },
      });
    }

    if (this.onOpenSwitcher || this.onOpenSettings) {
      template.push({ type: 'separator' });
    }

    template.push({
      label: quitLabel,
      click: () => this.onQuit(),
    });

    const menu = Menu.buildFromTemplate(template);
    this.tray.setContextMenu(menu);
    this.tray.setToolTip(tooltip);
  }

  setWorkspaceUnread(workspaceId: string, count: number): number {
    const safe = Number.isFinite(count) && count > 0 ? Math.floor(count) : 0;
    this.unreadByWorkspace.set(workspaceId, safe);
    const total = this.getTotalUnread();
    this.applyAppBadge(total);
    this.refreshTrayMenu();
    return total;
  }

  removeWorkspaceUnread(workspaceId: string): number {
    this.unreadByWorkspace.delete(workspaceId);
    const total = this.getTotalUnread();
    this.applyAppBadge(total);
    this.refreshTrayMenu();
    return total;
  }

  getWorkspaceUnread(workspaceId: string): number {
    return this.unreadByWorkspace.get(workspaceId) ?? 0;
  }

  getTotalUnread(): number {
    let sum = 0;
    for (const v of this.unreadByWorkspace.values()) {
      sum += v;
    }
    return sum;
  }

  private applyAppBadge(total: number): void {
    try {
      if (process.platform === 'darwin' && app.dock) {
        app.dock.setBadge(total > 0 ? (total > 99 ? '99+' : String(total)) : '');
      } else if (typeof app.setBadgeCount === 'function') {
        app.setBadgeCount(total);
      }
    } catch {
      // ignore unsupported OS badge errors
    }
  }

  showNotification(workspaceId: string, workspaceName: string, payload: DesktopNotificationPayload): void {
    if (!Notification.isSupported()) return;
    const title = payload.title?.trim() || workspaceName || 'Bryfo';
    const body = payload.body?.trim() || '';
    const notif = new Notification({
      title: workspaceName && title !== workspaceName ? `${title} · ${workspaceName}` : title,
      body,
      silent: false,
    });
    notif.on('click', () => {
      this.showMainWindow();
      this.onFocusWorkspace(workspaceId, payload.url);
    });
    notif.show();
  }

  destroy(): void {
    if (this.tray && !this.tray.isDestroyed()) {
      this.tray.destroy();
    }
    this.tray = null;
  }
}
