import {
  app,
  Menu,
  nativeImage,
  Notification,
  Tray,
  type BrowserWindow,
  type MenuItemConstructorOptions,
} from 'electron';
import type { DesktopNotificationPayload, WorkspaceConfig, WorkspaceKind } from '../shared/types';

// Brand Bryfo folded-envelope icon matching web/public/icon.svg for the system tray.
const TRAY_ICON_SVG =
  'data:image/svg+xml;base64,' +
  Buffer.from(
    `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 512 512" fill="none">` +
      `<rect x="24" y="24" width="464" height="464" rx="112" fill="#0B1220" stroke="#1E293B" stroke-width="12"/>` +
      `<path d="M130 170L267 110L348 150C360 156 366 167 366 181V210C366 223 358 234 345 240L237 256L130 170Z" fill="#2563EB"/>` +
      `<path d="M130 170L267 110L352 152L241 212C234 215.8 225.5 215.5 218.8 211.2L130 170Z" fill="#FFFFFF"/>` +
      `<path d="M237 256L320 243L368 268C377 273 382 282 382 293V324L237 256Z" fill="#F8FAFC"/>` +
      `<path d="M237 256L382 324L237 388V256Z" fill="#1D4ED8"/>` +
      `<path d="M130 170L237 256L130 336V170Z" fill="#FFFFFF"/>` +
      `<path d="M130 336L237 256V388L130 336Z" fill="#DCE6F7"/>` +
      `</svg>`,
  ).toString('base64');

export class TrayAndNotifyManager {
  private tray: Tray | null = null;
  private lang: 'zh-CN' | 'en' = (app.getLocale() || '').toLowerCase().startsWith('zh') ? 'zh-CN' : 'en';
  private workspaces: WorkspaceConfig[] = [];
  private activeWorkspaceId = '';
  private readonly unreadByWorkspace = new Map<string, number>();
  private readonly onFocusWorkspace: (workspaceId: string, targetPath?: string) => void;
  private readonly onOpenSwitcher?: () => void;
  private readonly onOpenSettings?: () => void;
  private readonly onQuit: () => void;

  constructor(opts: {
    onFocusWorkspace: (workspaceId: string, targetPath?: string) => void;
    onOpenSwitcher?: () => void;
    onOpenSettings?: () => void;
    onQuit: () => void;
  }) {
    this.onFocusWorkspace = opts.onFocusWorkspace;
    this.onOpenSwitcher = opts.onOpenSwitcher;
    this.onOpenSettings = opts.onOpenSettings;
    this.onQuit = opts.onQuit;
  }

  initTray(mainWindow: BrowserWindow): void {
    if (this.tray) return;
    try {
      const icon = nativeImage.createFromDataURL(TRAY_ICON_SVG);
      this.tray = new Tray(icon);
      this.tray.setToolTip('Bryfo Mail');
      this.tray.on('click', () => {
        if (mainWindow.isMinimized()) mainWindow.restore();
        mainWindow.show();
        mainWindow.focus();
      });
      this.refreshTrayMenu(mainWindow);
    } catch {
      // Headless or tray-less Linux desktop environments can degrade gracefully.
      this.tray = null;
    }
  }

  setLanguage(lang: 'zh-CN' | 'en', mainWindow?: BrowserWindow | null): void {
    if (this.lang === lang) return;
    this.lang = lang;
    if (mainWindow) {
      this.refreshTrayMenu(mainWindow);
    }
  }

  setWorkspaces(
    workspaces: WorkspaceConfig[],
    activeWorkspaceId: string,
    mainWindow?: BrowserWindow | null,
  ): void {
    this.workspaces = [...workspaces];
    this.activeWorkspaceId = activeWorkspaceId;
    if (mainWindow) {
      this.refreshTrayMenu(mainWindow);
    }
  }

  private getWorkspaceKindLabel(kind: WorkspaceKind, isZh: boolean): string {
    if (kind === 'local') return isZh ? '本地' : 'Local';
    if (kind === 'cloud') return isZh ? '云端' : 'Cloud';
    return isZh ? '自部署' : 'Self-hosted';
  }

  private refreshTrayMenu(mainWindow: BrowserWindow): void {
    if (!this.tray) return;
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
        click: () => {
          if (mainWindow.isMinimized()) mainWindow.restore();
          mainWindow.show();
          mainWindow.focus();
        },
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
          click: () => this.onFocusWorkspace(ws.id),
        });
      }
      template.push({ type: 'separator' });
    }

    if (this.onOpenSwitcher) {
      template.push({
        label: isZh ? '切换模式 / 添加工作区…' : 'Switch Mode / Add Workspace…',
        click: () => this.onOpenSwitcher?.(),
      });
    }

    if (this.onOpenSettings) {
      template.push({
        label: isZh ? '桌面端设置…' : 'Desktop Settings…',
        click: () => this.onOpenSettings?.(),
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

  setWorkspaceUnread(workspaceId: string, count: number, mainWindow?: BrowserWindow | null): number {
    const safe = Number.isFinite(count) && count > 0 ? Math.floor(count) : 0;
    this.unreadByWorkspace.set(workspaceId, safe);
    const total = this.getTotalUnread();
    this.applyAppBadge(total);
    if (mainWindow) {
      this.refreshTrayMenu(mainWindow);
    }
    return total;
  }

  removeWorkspaceUnread(workspaceId: string, mainWindow?: BrowserWindow | null): number {
    this.unreadByWorkspace.delete(workspaceId);
    const total = this.getTotalUnread();
    this.applyAppBadge(total);
    if (mainWindow) {
      this.refreshTrayMenu(mainWindow);
    }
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
      this.onFocusWorkspace(workspaceId, payload.url);
    });
    notif.show();
  }

  destroy(): void {
    this.tray?.destroy();
    this.tray = null;
  }
}
