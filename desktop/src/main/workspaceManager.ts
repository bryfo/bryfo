import crypto from 'node:crypto';
import path from 'node:path';
import { app, nativeTheme, session, shell, WebContentsView, type BrowserWindow } from 'electron';
import type {
  BryfoAppearance,
  BryfoSkin,
  CertPromptPayload,
  DesktopOAuthDonePayload,
  DesktopOAuthStartPayload,
  RailMode,
  WorkspaceConfig,
} from '../shared/types';
import type { LocalRuntimeManager } from './localRuntime';
import { classifyNavigation } from './navigationGuard';
import { formatHostPort } from './serverDiscovery';
import type { DesktopConfigStore } from './store';
import type { DesktopOAuthCoordinator } from './oauthCoordinator';

export const SHELL_RAIL_WIDTH = 56;
export const SHELL_TITLEBAR_HEIGHT = 36;

export function computeRailVisible(
  onboardingCompleted: boolean,
  railMode: RailMode,
  workspaceCount: number,
): boolean {
  if (!onboardingCompleted) return false;
  if (railMode === 'always') return true;
  return workspaceCount > 1;
}

export function computeWorkspaceViewBounds(
  contentBounds: { width: number; height: number },
  railVisible: boolean,
  railWidth = SHELL_RAIL_WIDTH,
  titleBarHeight = SHELL_TITLEBAR_HEIGHT,
): { x: number; y: number; width: number; height: number } {
  const x = railVisible ? railWidth : 0;
  const y = Math.max(0, titleBarHeight);
  return {
    x,
    y,
    width: Math.max(0, contentBounds.width - x),
    height: Math.max(0, contentBounds.height - y),
  };
}

const VALID_SKINS = new Set<BryfoSkin>(['contrast', 'default', 'glass', 'mouve', 'brutalism']);

export function resolveDefaultAppearance(): BryfoAppearance {
  const locale = (app.getLocale() || '').toLowerCase();
  return {
    resolvedTheme: nativeTheme.shouldUseDarkColors ? 'dark' : 'light',
    skin: 'contrast',
    lang: locale.startsWith('zh') ? 'zh-CN' : 'en',
  };
}

export function resolveWindowBackgroundColor(appearance: BryfoAppearance): string {
  const dark = appearance.resolvedTheme === 'dark';
  switch (appearance.skin) {
    case 'contrast':
      return dark ? '#000000' : '#ffffff';
    case 'glass':
      return dark ? '#1a1c20' : '#f5f6f9';
    case 'mouve':
      return dark ? '#1d1726' : '#f3eff8';
    case 'brutalism':
      return dark ? '#18181b' : '#ffffff';
    case 'default':
    default:
      return dark ? '#18181b' : '#f7f7f7';
  }
}

interface ManagedWorkspaceView {
  workspaceId: string;
  view: WebContentsView;
  lastActiveAt: number;
}

interface PendingCertDecision {
  prompt: CertPromptPayload;
  callbacks: Array<(trusted: boolean) => void>;
}

export class WorkspaceManager {
  private readonly mainWindow: BrowserWindow;
  private readonly store: DesktopConfigStore;
  private readonly oauth: DesktopOAuthCoordinator;
  private readonly localRuntime?: LocalRuntimeManager;
  private readonly workspacePreloadPath: string;
  private readonly onStateUpdated: () => void;
  private readonly views = new Map<string, ManagedWorkspaceView>();
  private readonly webContentsToWorkspace = new Map<number, string>();
  private readonly appearanceByWorkspace = new Map<string, BryfoAppearance>();
  private manualAppearancePref: { resolvedTheme?: 'light' | 'dark'; lang?: 'zh-CN' | 'en' } = {};
  private pendingCert: PendingCertDecision | null = null;
  private modalOverlayActive = false;
  private hibernateTimer: NodeJS.Timeout | null = null;

  constructor(opts: {
    mainWindow: BrowserWindow;
    store: DesktopConfigStore;
    oauth: DesktopOAuthCoordinator;
    localRuntime?: LocalRuntimeManager;
    workspacePreloadPath: string;
    onStateUpdated: () => void;
  }) {
    this.mainWindow = opts.mainWindow;
    this.store = opts.store;
    this.oauth = opts.oauth;
    this.localRuntime = opts.localRuntime;
    this.workspacePreloadPath = opts.workspacePreloadPath;
    this.onStateUpdated = opts.onStateUpdated;

    this.mainWindow.on('resize', () => this.layoutActiveView());
    this.hibernateTimer = setInterval(() => this.sweepInactiveViews(), 60_000);
  }

  getWorkspaceIdForWebContents(webContentsId: number): string | undefined {
    return this.webContentsToWorkspace.get(webContentsId);
  }

  private getFallbackAppearance(): BryfoAppearance {
    const osDefault = resolveDefaultAppearance();
    return {
      resolvedTheme: this.manualAppearancePref.resolvedTheme ?? osDefault.resolvedTheme,
      skin: osDefault.skin,
      lang: this.manualAppearancePref.lang ?? osDefault.lang,
    };
  }

  setManualAppearancePreference(patch: {
    resolvedTheme?: 'light' | 'dark';
    lang?: 'zh-CN' | 'en';
  }): void {
    if (patch.resolvedTheme === 'light' || patch.resolvedTheme === 'dark') {
      this.manualAppearancePref.resolvedTheme = patch.resolvedTheme;
    }
    if (patch.lang === 'zh-CN' || patch.lang === 'en') {
      this.manualAppearancePref.lang = patch.lang;
    }
    this.syncWindowBackground(this.getActiveAppearance());
  }

  getActiveAppearance(): BryfoAppearance {
    if (!this.store.isOnboardingCompleted()) {
      return this.getFallbackAppearance();
    }
    const activeId = this.store.getActiveWorkspaceId();
    if (activeId) {
      const wsAppearance = this.appearanceByWorkspace.get(activeId);
      if (wsAppearance) return wsAppearance;
    }
    return this.getFallbackAppearance();
  }

  updateWorkspaceAppearance(webContentsId: number, raw: Partial<BryfoAppearance> | null | undefined): boolean {
    const wsId = this.webContentsToWorkspace.get(webContentsId);
    if (!wsId || !raw) return false;
    const fallback = this.getFallbackAppearance();
    const next: BryfoAppearance = {
      resolvedTheme: raw.resolvedTheme === 'dark' ? 'dark' : raw.resolvedTheme === 'light' ? 'light' : fallback.resolvedTheme,
      skin: raw.skin && VALID_SKINS.has(raw.skin) ? raw.skin : fallback.skin,
      lang: raw.lang === 'zh-CN' ? 'zh-CN' : raw.lang === 'en' ? 'en' : fallback.lang,
    };
    const prev = this.appearanceByWorkspace.get(wsId);
    if (
      prev &&
      prev.resolvedTheme === next.resolvedTheme &&
      prev.skin === next.skin &&
      prev.lang === next.lang
    ) {
      return false;
    }
    this.appearanceByWorkspace.set(wsId, next);
    if (wsId === this.store.getActiveWorkspaceId()) {
      this.syncWindowBackground(next);
      return true;
    }
    return false;
  }

  syncWindowBackground(appearance: BryfoAppearance): void {
    if (this.mainWindow.isDestroyed()) return;
    try {
      this.mainWindow.setBackgroundColor(resolveWindowBackgroundColor(appearance));
    } catch {
      // ignore platform background update issues
    }
  }

  getPendingCertPrompt(): CertPromptPayload | null {
    return this.pendingCert ? { ...this.pendingCert.prompt } : null;
  }

  isWorkspaceHibernated(workspaceId: string): boolean {
    return !this.views.has(workspaceId);
  }

  isRailVisible(): boolean {
    return computeRailVisible(
      this.store.isOnboardingCompleted(),
      this.store.getSettings().railMode,
      this.store.listWorkspaces().length,
    );
  }

  detachAllViews(): void {
    for (const entry of this.views.values()) {
      try {
        this.mainWindow.contentView.removeChildView(entry.view);
      } catch {
        // already detached
      }
    }
  }

  setModalOverlayActive(active: boolean): void {
    this.modalOverlayActive = active;
    this.layoutActiveView();
  }

  private ensureView(ws: WorkspaceConfig): ManagedWorkspaceView {
    const existing = this.views.get(ws.id);
    if (existing) {
      existing.lastActiveAt = Date.now();
      return existing;
    }

    const partition = `persist:bryfo-${ws.id}`;

    const view = new WebContentsView({
      webPreferences: {
        preload: path.resolve(this.workspacePreloadPath),
        partition,
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        spellcheck: true,
        additionalArguments: [
          `--bryfo-app-version=${app.getVersion()}`,
          `--bryfo-local-workspace=${ws.kind === 'local' ? '1' : '0'}`,
        ],
      },
    });

    const wc = view.webContents;
    this.webContentsToWorkspace.set(wc.id, ws.id);

    // Work around Chromium/Electron WebContentsView GPU compositor black-box bug on
    // scroll-driven mask-image layers (e.g. HeroUI ScrollShadow fade inside modals).
    wc.on('dom-ready', () => {
      void wc
        .insertCSS(
          `.scroll-shadow.scroll-shadow--fade, .bryfo-chat-scroll-mask { animation: none !important; -webkit-mask-image: none !important; mask-image: none !important; }`,
        )
        .catch(() => {
          // ignore if view was closed during navigation
        });
    });

    wc.setWindowOpenHandler(({ url }) => {
      const decision = classifyNavigation(url, ws.url);
      if (decision.action === 'open_external') {
        void shell.openExternal(decision.url);
      } else if (decision.action === 'allow') {
        void wc.loadURL(url);
      }
      return { action: 'deny' };
    });

    wc.on('will-navigate', (event, url) => {
      const decision = classifyNavigation(url, ws.url);
      if (decision.action === 'allow') return;
      event.preventDefault();
      if (decision.action === 'open_external') {
        void shell.openExternal(decision.url);
      }
    });

    wc.on('certificate-error', (event, url, errorCode, certificate, callback) => {
      let hostPort = '';
      try {
        hostPort = formatHostPort(url);
      } catch {
        callback(false);
        return;
      }
      const fp = certificate.fingerprint || '';
      if (this.store.isCertTrusted(hostPort, fp)) {
        event.preventDefault();
        callback(true);
        return;
      }

      // Only prompt for self-hosted/local workspaces; never weaken TLS for official Cloud.
      if (ws.kind === 'cloud') {
        callback(false);
        return;
      }

      event.preventDefault();
      if (
        this.pendingCert &&
        this.pendingCert.prompt.hostPort === hostPort &&
        this.pendingCert.prompt.fingerprintSha256 === fp
      ) {
        this.pendingCert.callbacks.push(callback);
        return;
      }

      const requestId = crypto.randomBytes(8).toString('hex');
      this.pendingCert = {
        prompt: {
          requestId,
          workspaceId: ws.id,
          hostPort,
          url,
          subjectName: certificate.subjectName || hostPort,
          issuerName: certificate.issuerName || 'Self-Signed',
          fingerprintSha256: fp,
          errorCode,
        },
        callbacks: [callback],
      };
      this.modalOverlayActive = true;
      this.layoutActiveView();
      this.onStateUpdated();
    });

    if (ws.kind !== 'local') {
      void wc.loadURL(ws.url);
    }

    const managed: ManagedWorkspaceView = {
      workspaceId: ws.id,
      view,
      lastActiveAt: Date.now(),
    };
    this.views.set(ws.id, managed);
    return managed;
  }

  private async ensureLocalSessionAndLoad(ws: WorkspaceConfig, view: WebContentsView, navigatePath?: string): Promise<void> {
    if (!this.localRuntime) {
      void view.webContents.loadURL(ws.url);
      return;
    }
    const status = await this.localRuntime.start(this.store.getSettings().localPort);
    const activeUrl = status.url || ws.url;
    if (activeUrl !== ws.url) {
      this.store.upsertLocalWorkspace(activeUrl);
    }
    const { sessionId } = await this.localRuntime.bootstrapSessionCookie();
    const partition = `persist:bryfo-${ws.id}`;
    const ses = session.fromPartition(partition);
    await ses.cookies.set({
      url: activeUrl,
      name: 'bryfo_session',
      value: sessionId,
      path: '/',
      httpOnly: true,
      sameSite: 'lax',
    });
    const dest = navigatePath && navigatePath.startsWith('/') ? new URL(navigatePath, activeUrl).toString() : activeUrl;
    await view.webContents.loadURL(dest);
  }

  async refreshLocalWorkspace(): Promise<void> {
    const localWs = this.store.listWorkspaces().find((w) => w.kind === 'local');
    if (!localWs) return;
    const managed = this.views.get(localWs.id);
    if (!managed) return;
    await this.ensureLocalSessionAndLoad(localWs, managed.view);
  }

  respondCertPrompt(requestId: string, trust: boolean): void {
    if (!this.pendingCert || this.pendingCert.prompt.requestId !== requestId) return;
    const current = this.pendingCert;
    this.pendingCert = null;
    if (trust) {
      this.store.trustCert({
        hostPort: current.prompt.hostPort,
        fingerprintSha256: current.prompt.fingerprintSha256,
        subjectName: current.prompt.subjectName,
        issuerName: current.prompt.issuerName,
      });
    }
    for (const cb of current.callbacks) {
      cb(trust);
    }
    this.modalOverlayActive = false;
    this.layoutActiveView();
    this.syncWindowBackground(this.getActiveAppearance());
    this.onStateUpdated();
  }

  activateWorkspace(workspaceId: string, navigatePath?: string): void {
    if (!workspaceId) return;
    const ws = this.store.getWorkspace(workspaceId);
    if (!ws) return;
    this.store.setActiveWorkspace(workspaceId);

    const isFreshView = !this.views.has(ws.id);
    const managed = this.ensureView(ws);
    managed.lastActiveAt = Date.now();

    for (const [id, entry] of this.views) {
      if (id !== workspaceId) {
        try {
          this.mainWindow.contentView.removeChildView(entry.view);
        } catch {
          // already detached
        }
      }
    }

    if (!this.modalOverlayActive && !this.pendingCert && this.store.isOnboardingCompleted()) {
      this.attachAndSizeView(managed.view);
    }

    if (ws.kind === 'local') {
      if (isFreshView || !this.localRuntime?.isRunning() || (navigatePath && navigatePath.startsWith('/'))) {
        void this.ensureLocalSessionAndLoad(ws, managed.view, navigatePath).catch(() => {
          this.onStateUpdated();
        });
      }
    } else if (navigatePath && navigatePath.startsWith('/')) {
      try {
        const dest = new URL(navigatePath, ws.url).toString();
        void managed.view.webContents.loadURL(dest);
      } catch {
        // ignore invalid relative path
      }
    }

    this.syncWindowBackground(this.getActiveAppearance());
    this.onStateUpdated();
  }

  private attachAndSizeView(view: WebContentsView): void {
    const children = this.mainWindow.contentView.children;
    if (!children.includes(view)) {
      this.mainWindow.contentView.addChildView(view);
    }
    const bounds = this.mainWindow.getContentBounds();
    view.setBounds(computeWorkspaceViewBounds(bounds, this.isRailVisible()));
  }

  layoutActiveView(): void {
    if (!this.store.isOnboardingCompleted() || this.modalOverlayActive || this.pendingCert) {
      this.detachAllViews();
      return;
    }
    const activeId = this.store.getActiveWorkspaceId();
    const active = this.views.get(activeId);
    if (!active) return;
    this.attachAndSizeView(active.view);
  }

  reloadActiveWorkspace(): void {
    const activeId = this.store.getActiveWorkspaceId();
    const active = this.views.get(activeId);
    if (active) {
      active.view.webContents.reload();
    } else {
      this.activateWorkspace(activeId);
    }
  }

  removeWorkspace(workspaceId: string): boolean {
    const existing = this.views.get(workspaceId);
    if (existing) {
      try {
        this.mainWindow.contentView.removeChildView(existing.view);
      } catch {
        // ignore
      }
      this.webContentsToWorkspace.delete(existing.view.webContents.id);
      existing.view.webContents.close();
      this.views.delete(workspaceId);
    }
    this.appearanceByWorkspace.delete(workspaceId);
    const removed = this.store.removeWorkspace(workspaceId);
    if (removed) {
      this.activateWorkspace(this.store.getActiveWorkspaceId());
    }
    return removed;
  }

  async startDesktopOAuth(webContentsId: number, payload: DesktopOAuthStartPayload): Promise<void> {
    const wsId = this.webContentsToWorkspace.get(webContentsId);
    if (!wsId) throw new Error('Unknown workspace');
    const ws = this.store.getWorkspace(wsId);
    if (!ws) throw new Error('Workspace not found');
    const targetUrl = this.oauth.buildExternalAuthUrl(ws.id, ws.url, payload);
    await shell.openExternal(targetUrl);
  }

  handleDeepLink(rawUrl: string): boolean {
    const resolved = this.oauth.resolveDeepLink(rawUrl);
    if (!resolved) return false;
    this.activateWorkspace(resolved.workspaceId);
    const managed = this.views.get(resolved.workspaceId);
    if (managed) {
      managed.view.webContents.send('bryfo:oauth-done', resolved.payload satisfies DesktopOAuthDonePayload);
    }
    if (this.mainWindow.isMinimized()) this.mainWindow.restore();
    this.mainWindow.show();
    this.mainWindow.focus();
    return true;
  }

  private sweepInactiveViews(): void {
    const mins = this.store.getSettings().hibernateAfterMinutes;
    if (mins <= 0) return;
    const cutoff = Date.now() - mins * 60_000;
    const activeId = this.store.getActiveWorkspaceId();
    let changed = false;
    for (const [id, entry] of this.views) {
      if (id === activeId) continue;
      if (entry.lastActiveAt < cutoff) {
        try {
          this.mainWindow.contentView.removeChildView(entry.view);
        } catch {
          // ignore
        }
        this.webContentsToWorkspace.delete(entry.view.webContents.id);
        entry.view.webContents.close();
        this.views.delete(id);
        changed = true;
      }
    }
    if (changed) {
      this.onStateUpdated();
    }
  }

  destroy(): void {
    if (this.hibernateTimer) {
      clearInterval(this.hibernateTimer);
      this.hibernateTimer = null;
    }
    for (const entry of this.views.values()) {
      try {
        this.mainWindow.contentView.removeChildView(entry.view);
      } catch {
        // ignore
      }
      entry.view.webContents.close();
    }
    this.views.clear();
    this.webContentsToWorkspace.clear();
  }
}
