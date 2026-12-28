import fs from 'node:fs';
import path from 'node:path';
import {
  app,
  BrowserWindow,
  ipcMain,
  Menu,
  nativeImage,
  nativeTheme,
  safeStorage,
  screen,
  shell,
  type IpcMainInvokeEvent,
  type MenuItemConstructorOptions,
} from 'electron';
import type {
  BryfoAppearance,
  DesktopMigrationRequest,
  DesktopNotificationPayload,
  DesktopOAuthStartPayload,
  DesktopSettings,
  ShellCommand,
  ShellStateSnapshot,
  WindowBounds,
  WorkspaceKind,
} from '../shared/types';
import { LocalRuntimeManager } from './localRuntime';
import { MigrationCoordinator } from './migrationCoordinator';
import { isAllowedExternalUrl } from './navigationGuard';
import { DesktopOAuthCoordinator } from './oauthCoordinator';
import { discoverBryfoServer, normalizeServerUrl } from './serverDiscovery';
import { DesktopConfigStore } from './store';
import { TrayAndNotifyManager } from './trayAndNotify';
import { DesktopUpdaterManager } from './updaterManager';
import {
  resolveDefaultAppearance,
  resolveWindowBackgroundColor,
  WorkspaceManager,
} from './workspaceManager';

const PROTOCOL_SCHEME = 'bryfo';
const DEFAULT_WIN_WIDTH = 1280;
const DEFAULT_WIN_HEIGHT = 820;
const MIN_WIN_WIDTH = 960;
const MIN_WIN_HEIGHT = 620;

// Lean Chromium & V8 memory flags (must be applied before app.whenReady()).
app.commandLine.appendSwitch('js-flags', '--max-old-space-size=256');
app.commandLine.appendSwitch('disable-features', 'MediaRouter,HardwareMediaKeyHandling');

let mainWindow: BrowserWindow | null = null;
let store: DesktopConfigStore | null = null;
let oauthCoordinator: DesktopOAuthCoordinator | null = null;
let workspaceManager: WorkspaceManager | null = null;
let trayManager: TrayAndNotifyManager | null = null;
let updaterManager: DesktopUpdaterManager | null = null;
let localRuntime: LocalRuntimeManager | null = null;
let migrationCoordinator: MigrationCoordinator | null = null;
let isQuitting = false;
let shutdownPromise: Promise<void> | null = null;
let shutdownCompleted = false;
let pendingDeepLink: string | null = null;
let boundsSaveTimer: NodeJS.Timeout | null = null;

function extractDeepLinkFromArgv(argv: string[]): string | null {
  for (const arg of argv) {
    if (typeof arg === 'string' && arg.toLowerCase().startsWith(`${PROTOCOL_SCHEME}://`)) {
      return arg;
    }
  }
  return null;
}

function resolveAppIconPath(): string | undefined {
  const candidates = [
    path.join(process.resourcesPath, 'tray', 'icon.png'),
    path.join(app.getAppPath(), 'build', 'icon.png'),
    path.resolve(__dirname, '../../build/icon.png'),
    path.join(process.resourcesPath, 'web-dist', 'apple-touch-icon.png'),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      return candidate;
    }
  }
  return undefined;
}

function assertShellSender(evt: IpcMainInvokeEvent): void {
  if (!mainWindow || mainWindow.isDestroyed() || evt.sender.id !== mainWindow.webContents.id) {
    throw new Error('Unauthorized shell IPC sender');
  }
}

function isAllowedShellNavigation(targetUrl: string): boolean {
  const devUrl = process.env.ELECTRON_RENDERER_URL;
  if (devUrl) {
    try {
      return new URL(targetUrl).origin === new URL(devUrl).origin;
    } catch {
      return false;
    }
  }
  if (targetUrl.startsWith('file://')) {
    const shellFile = path.resolve(__dirname, '../renderer/index.html');
    try {
      return path.resolve(new URL(targetUrl).pathname) === shellFile;
    } catch {
      return false;
    }
  }
  return false;
}

function resolveInitialWindowBounds(saved?: WindowBounds): {
  x?: number;
  y?: number;
  width: number;
  height: number;
  maximized: boolean;
} {
  const displays = screen.getAllDisplays();
  const primary = screen.getPrimaryDisplay();
  const fallbackArea = primary.workArea;

  const baseWidth = saved?.width ?? DEFAULT_WIN_WIDTH;
  const baseHeight = saved?.height ?? DEFAULT_WIN_HEIGHT;

  if (saved && typeof saved.x === 'number' && typeof saved.y === 'number') {
    const rectRight = saved.x + baseWidth;
    const rectBottom = saved.y + baseHeight;
    const match = displays.find((d) => {
      const a = d.workArea;
      const overlapX = Math.min(rectRight, a.x + a.width) - Math.max(saved.x!, a.x);
      const overlapY = Math.min(rectBottom, a.y + a.height) - Math.max(saved.y!, a.y);
      return overlapX >= 100 && overlapY >= 100;
    });
    if (match) {
      const a = match.workArea;
      const width = Math.max(Math.min(MIN_WIN_WIDTH, a.width), Math.min(baseWidth, a.width));
      const height = Math.max(Math.min(MIN_WIN_HEIGHT, a.height), Math.min(baseHeight, a.height));
      const x = Math.min(Math.max(saved.x, a.x), a.x + a.width - width);
      const y = Math.min(Math.max(saved.y, a.y), a.y + a.height - height);
      return { x, y, width, height, maximized: Boolean(saved.maximized) };
    }
  }

  const width = Math.max(Math.min(MIN_WIN_WIDTH, fallbackArea.width), Math.min(baseWidth, fallbackArea.width));
  const height = Math.max(Math.min(MIN_WIN_HEIGHT, fallbackArea.height), Math.min(baseHeight, fallbackArea.height));
  return { width, height, maximized: Boolean(saved?.maximized) };
}

function persistWindowBounds(win: BrowserWindow): void {
  if (!store || win.isDestroyed()) return;
  const maximized = win.isMaximized();
  const bounds = maximized || win.isFullScreen() ? win.getNormalBounds() : win.getBounds();
  store.setWindowBounds({
    x: bounds.x,
    y: bounds.y,
    width: bounds.width,
    height: bounds.height,
    maximized,
  });
}

function schedulePersistWindowBounds(win: BrowserWindow): void {
  if (boundsSaveTimer) {
    clearTimeout(boundsSaveTimer);
  }
  boundsSaveTimer = setTimeout(() => {
    boundsSaveTimer = null;
    persistWindowBounds(win);
  }, 400);
  boundsSaveTimer.unref?.();
}

function ensureMainWindow(): BrowserWindow {
  if (mainWindow && !mainWindow.isDestroyed()) {
    return mainWindow;
  }
  createMainWindow();
  return mainWindow!;
}

function focusMainWindow(): void {
  const win = ensureMainWindow();
  if (win.isMinimized()) win.restore();
  win.show();
  win.focus();
}

function sendShellCommand(cmd: ShellCommand): void {
  const win = ensureMainWindow();
  if (win.isMinimized()) win.restore();
  win.show();
  win.focus();
  if (win.webContents.isLoading()) {
    win.webContents.once('did-finish-load', () => {
      if (!win.isDestroyed()) {
        win.webContents.send('bryfo:shell:command', cmd);
      }
    });
  } else {
    win.webContents.send('bryfo:shell:command', cmd);
  }
}

function buildApplicationMenu(): Menu {
  const isMac = process.platform === 'darwin';
  const switcherItem: MenuItemConstructorOptions = {
    label: 'Switch Workspace / Mode',
    accelerator: 'CmdOrCtrl+Shift+M',
    click: () => sendShellCommand({ kind: 'open-switcher' }),
  };
  const settingsItem: MenuItemConstructorOptions = {
    label: 'Settings',
    accelerator: 'CmdOrCtrl+,',
    click: () => sendShellCommand({ kind: 'open-settings' }),
  };
  const checkUpdatesItem: MenuItemConstructorOptions = {
    label: 'Check for Updates…',
    click: () => {
      sendShellCommand({ kind: 'open-settings' });
      void updaterManager?.checkForUpdates();
    },
  };
  const workspaceShortcuts: MenuItemConstructorOptions[] = Array.from({ length: 9 }, (_, i) => ({
    label: `Workspace ${i + 1}`,
    accelerator: `CmdOrCtrl+${i + 1}`,
    click: () => {
      const list = store?.listWorkspaces() ?? [];
      const target = list[i];
      if (!target) return;
      focusMainWindow();
      workspaceManager?.activateWorkspace(target.id);
    },
  }));

  const template: MenuItemConstructorOptions[] = [
    ...(isMac
      ? [
          {
            label: app.name,
            submenu: [
              { role: 'about' as const },
              checkUpdatesItem,
              { type: 'separator' as const },
              settingsItem,
              { type: 'separator' as const },
              { role: 'hide' as const },
              { role: 'hideOthers' as const },
              { role: 'unhide' as const },
              { type: 'separator' as const },
              { role: 'quit' as const },
            ],
          } satisfies MenuItemConstructorOptions,
        ]
      : []),
    {
      label: 'Edit',
      submenu: [
        { role: 'undo' },
        { role: 'redo' },
        { type: 'separator' },
        { role: 'cut' },
        { role: 'copy' },
        { role: 'paste' },
        { role: 'selectAll' },
      ],
    },
    {
      label: 'View',
      submenu: [
        {
          label: 'Reload Active Workspace',
          accelerator: 'CmdOrCtrl+R',
          click: () => {
            workspaceManager?.reloadActiveWorkspace();
          },
        },
        { type: 'separator' },
        { role: 'togglefullscreen' },
      ],
    },
    {
      label: 'Workspace',
      submenu: [
        switcherItem,
        ...(isMac ? [] : [settingsItem, checkUpdatesItem]),
        { type: 'separator' },
        ...workspaceShortcuts,
      ],
    },
    ...(isMac
      ? [
          {
            label: 'Window',
            role: 'windowMenu' as const,
            submenu: [
              { role: 'minimize' as const },
              { role: 'zoom' as const },
              { type: 'separator' as const },
              { role: 'front' as const },
            ],
          } satisfies MenuItemConstructorOptions,
        ]
      : []),
  ];

  return Menu.buildFromTemplate(template);
}

function buildShellSnapshot(): ShellStateSnapshot {
  const s = store!;
  const workspaces = s.listWorkspaces().map((ws) => ({
    ...ws,
    unreadCount: trayManager?.getWorkspaceUnread(ws.id) ?? 0,
    hibernated: workspaceManager?.isWorkspaceHibernated(ws.id) ?? false,
  }));
  const alive = Boolean(mainWindow && !mainWindow.isDestroyed());
  return {
    onboardingCompleted: s.isOnboardingCompleted(),
    railVisible: workspaceManager?.isRailVisible() ?? false,
    windowMaximized: alive && Boolean(mainWindow!.isMaximized()),
    windowFullScreen: alive && Boolean(mainWindow!.isFullScreen()),
    updateState: updaterManager?.getState() ?? { status: 'idle' },
    workspaces,
    activeWorkspaceId: s.getActiveWorkspaceId(),
    settings: s.getSettings(),
    pendingCertPrompt: workspaceManager?.getPendingCertPrompt() ?? null,
    localEngine: localRuntime?.getStatus() ?? { state: 'stopped' },
    appearance: workspaceManager?.getActiveAppearance() ?? resolveDefaultAppearance(),
    appVersion: app.getVersion(),
    platform: process.platform,
  };
}

function broadcastShellState(): void {
  if (!store) return;
  const snapshot = buildShellSnapshot();
  trayManager?.setWorkspaces(snapshot.workspaces, snapshot.activeWorkspaceId);
  if (!mainWindow || mainWindow.isDestroyed()) return;
  mainWindow.webContents.send('bryfo:shell:state', snapshot);
}

function registerProtocolClient(): void {
  if (process.defaultApp && process.argv.length >= 2) {
    app.setAsDefaultProtocolClient(PROTOCOL_SCHEME, process.execPath, [path.resolve(process.argv[1])]);
  } else {
    app.setAsDefaultProtocolClient(PROTOCOL_SCHEME);
  }
}

function createMainWindow(): void {
  const preloadDir = path.join(__dirname, '../preload');
  const shellPreload = path.join(preloadDir, 'shellPreload.js');
  const workspacePreload = path.join(preloadDir, 'workspacePreload.js');

  const initialAppearance = resolveDefaultAppearance();
  const iconPath = resolveAppIconPath();
  const isMac = process.platform === 'darwin';
  const initialBounds = resolveInitialWindowBounds(store?.getWindowBounds());
  const workArea = screen.getPrimaryDisplay().workArea;

  const win = new BrowserWindow({
    x: initialBounds.x,
    y: initialBounds.y,
    width: initialBounds.width,
    height: initialBounds.height,
    minWidth: Math.min(MIN_WIN_WIDTH, workArea.width),
    minHeight: Math.min(MIN_WIN_HEIGHT, workArea.height),
    title: 'Bryfo',
    icon: iconPath ? nativeImage.createFromPath(iconPath) : undefined,
    frame: isMac,
    titleBarStyle: isMac ? 'hiddenInset' : 'hidden',
    ...(isMac ? { trafficLightPosition: { x: 12, y: 10 } } : {}),
    autoHideMenuBar: true,
    backgroundColor: resolveWindowBackgroundColor(initialAppearance),
    webPreferences: {
      preload: shellPreload,
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  mainWindow = win;
  win.setMenuBarVisibility(false);

  if (initialBounds.maximized) {
    win.maximize();
  }

  // Harden shell renderer against navigation / popup escapes.
  win.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
  win.webContents.on('will-navigate', (event, url) => {
    if (!isAllowedShellNavigation(url)) {
      event.preventDefault();
    }
  });

  const handleGeometryChange = () => {
    workspaceManager?.layoutActiveView();
    schedulePersistWindowBounds(win);
    broadcastShellState();
  };
  win.on('maximize', handleGeometryChange);
  win.on('unmaximize', handleGeometryChange);
  win.on('enter-full-screen', handleGeometryChange);
  win.on('leave-full-screen', handleGeometryChange);
  win.on('resize', () => schedulePersistWindowBounds(win));
  win.on('move', () => schedulePersistWindowBounds(win));

  workspaceManager = new WorkspaceManager({
    mainWindow: win,
    store: store!,
    oauth: oauthCoordinator!,
    localRuntime: localRuntime ?? undefined,
    isMigrationRunning: () => migrationCoordinator?.isRunning() ?? false,
    workspacePreloadPath: workspacePreload,
    onStateUpdated: broadcastShellState,
  });

  win.on('close', (event) => {
    persistWindowBounds(win);
    const canTrayHide =
      Boolean(store?.getSettings().minimizeToTray) &&
      (process.platform !== 'linux' || Boolean(trayManager?.hasTray()));
    if (!isQuitting && canTrayHide) {
      event.preventDefault();
      win.hide();
    }
  });

  win.on('closed', () => {
    if (boundsSaveTimer) {
      clearTimeout(boundsSaveTimer);
      boundsSaveTimer = null;
    }
    workspaceManager?.destroy();
    workspaceManager = null;
    if (mainWindow === win) {
      mainWindow = null;
    }
  });

  if (process.env.ELECTRON_RENDERER_URL) {
    void win.loadURL(process.env.ELECTRON_RENDERER_URL);
  } else {
    void win.loadFile(path.join(__dirname, '../renderer/index.html'));
  }

  win.webContents.once('did-finish-load', () => {
    const activeId = store!.getActiveWorkspaceId();
    if (store!.isOnboardingCompleted() && activeId) {
      workspaceManager?.activateWorkspace(activeId);
    }
    if (pendingDeepLink) {
      const link = pendingDeepLink;
      pendingDeepLink = null;
      if (store!.isOnboardingCompleted()) {
        workspaceManager?.handleDeepLink(link);
      }
    }
  });
}

function registerIpcHandlers(): void {
  ipcMain.handle('bryfo:shell:get-state', (evt) => {
    assertShellSender(evt);
    return buildShellSnapshot();
  });

  ipcMain.handle('bryfo:shell:select-workspace', (evt, id: string) => {
    assertShellSender(evt);
    workspaceManager?.activateWorkspace(id);
  });

  ipcMain.handle('bryfo:shell:discover-server', async (evt, rawUrl: string) => {
    assertShellSender(evt);
    return await discoverBryfoServer(rawUrl);
  });

  ipcMain.handle(
    'bryfo:shell:add-workspace',
    async (evt, input: { name: string; url: string; kind: WorkspaceKind; color?: string }) => {
      assertShellSender(evt);
      const normalized = normalizeServerUrl(input.url);
      const discovered = await discoverBryfoServer(normalized);
      const ws = store!.addWorkspace({
        name: input.name || discovered.siteName,
        url: discovered.normalizedUrl || normalized,
        kind: input.kind,
        color: input.color,
        deploymentMode: discovered.ok ? discovered.deploymentMode : undefined,
        serverVersion: discovered.ok ? discovered.serverVersion : undefined,
      });
      workspaceManager?.activateWorkspace(ws.id);
      return ws;
    },
  );

  ipcMain.handle('bryfo:shell:complete-onboarding-cloud', (evt) => {
    assertShellSender(evt);
    const ws = store!.upsertCloudWorkspace();
    store!.setOnboardingCompleted(true);
    workspaceManager?.setModalOverlayActive(false);
    workspaceManager?.activateWorkspace(ws.id);
    broadcastShellState();
    return ws;
  });

  ipcMain.handle('bryfo:shell:complete-onboarding-local', async (evt) => {
    assertShellSender(evt);
    if (!localRuntime || !store) {
      throw new Error('Local runtime manager not initialized');
    }
    const status = await localRuntime.start(store.getSettings().localPort);
    const ws = store.upsertLocalWorkspace(status.url!);
    store.setOnboardingCompleted(true);
    workspaceManager?.setModalOverlayActive(false);
    workspaceManager?.activateWorkspace(ws.id);
    broadcastShellState();
    return ws;
  });

  ipcMain.handle(
    'bryfo:shell:complete-onboarding-self-hosted',
    async (evt, input: { name: string; url: string }) => {
      assertShellSender(evt);
      const normalized = normalizeServerUrl(input.url);
      const discovered = await discoverBryfoServer(normalized);
      const ws = store!.addWorkspace({
        name: input.name || discovered.siteName,
        url: discovered.normalizedUrl || normalized,
        kind: 'self_hosted',
        deploymentMode: discovered.ok ? discovered.deploymentMode : undefined,
        serverVersion: discovered.ok ? discovered.serverVersion : undefined,
      });
      store!.setOnboardingCompleted(true);
      workspaceManager?.setModalOverlayActive(false);
      workspaceManager?.activateWorkspace(ws.id);
      broadcastShellState();
      return ws;
    },
  );

  ipcMain.handle('bryfo:shell:enable-cloud', (evt) => {
    assertShellSender(evt);
    const ws = store!.upsertCloudWorkspace();
    workspaceManager?.activateWorkspace(ws.id);
    broadcastShellState();
    return ws;
  });

  ipcMain.handle('bryfo:shell:reopen-onboarding', (evt) => {
    assertShellSender(evt);
    workspaceManager?.setModalOverlayActive(true);
    sendShellCommand({ kind: 'open-onboarding' });
  });

  ipcMain.handle(
    'bryfo:shell:set-appearance-pref',
    (evt, patch: { resolvedTheme?: 'light' | 'dark'; lang?: 'zh-CN' | 'en' }) => {
      assertShellSender(evt);
      workspaceManager?.setManualAppearancePreference(patch);
      const appearance = workspaceManager?.getActiveAppearance();
      if (appearance) {
        trayManager?.setLanguage(appearance.lang);
      }
      broadcastShellState();
    },
  );

  ipcMain.handle('bryfo:shell:enable-local', async (evt) => {
    assertShellSender(evt);
    if (!localRuntime || !store) {
      throw new Error('Local runtime manager not initialized');
    }
    const status = await localRuntime.start(store.getSettings().localPort);
    const url = status.url!;
    const ws = store.upsertLocalWorkspace(url);
    workspaceManager?.activateWorkspace(ws.id);
    broadcastShellState();
    return ws;
  });

  ipcMain.handle('bryfo:shell:restart-local', async (evt) => {
    assertShellSender(evt);
    if (!localRuntime || !store) {
      throw new Error('Local runtime manager not initialized');
    }
    const status = await localRuntime.restart(store.getSettings().localPort);
    if (status.url) {
      store.upsertLocalWorkspace(status.url);
      await workspaceManager?.refreshLocalWorkspace();
    }
    broadcastShellState();
    return status;
  });

  ipcMain.handle('bryfo:shell:stop-local', async (evt) => {
    assertShellSender(evt);
    if (!localRuntime) {
      return { state: 'stopped' as const };
    }
    const status = await localRuntime.stop();
    broadcastShellState();
    return status;
  });

  ipcMain.handle('bryfo:shell:open-local-data', async (evt) => {
    assertShellSender(evt);
    const dataDir = localRuntime?.getStatus().dataDir;
    if (dataDir) {
      fs.mkdirSync(dataDir, { recursive: true, mode: 0o700 });
      await shell.openPath(dataDir);
    }
  });

  ipcMain.handle('bryfo:shell:remove-workspace', async (evt, id: string) => {
    assertShellSender(evt);
    const ws = store?.getWorkspace(id);
    const removed = workspaceManager?.removeWorkspace(id) ?? false;
    if (!removed) return;
    trayManager?.removeWorkspaceUnread(id);
    if (ws?.kind === 'local' && localRuntime?.isRunning()) {
      await localRuntime.stop();
    }
    broadcastShellState();
  });

  ipcMain.handle('bryfo:shell:reload-active', (evt) => {
    assertShellSender(evt);
    workspaceManager?.reloadActiveWorkspace();
  });

  ipcMain.handle('bryfo:shell:update-settings', (evt, patch: Partial<DesktopSettings>) => {
    assertShellSender(evt);
    const next = store!.updateSettings(patch);
    workspaceManager?.syncTrayHibernationSettings();
    workspaceManager?.layoutActiveView();
    broadcastShellState();
    return next;
  });

  ipcMain.handle('bryfo:shell:respond-cert', (evt, requestId: string, trust: boolean) => {
    assertShellSender(evt);
    workspaceManager?.respondCertPrompt(requestId, trust);
  });

  ipcMain.handle('bryfo:shell:set-modal-overlay', (evt, active: boolean) => {
    assertShellSender(evt);
    workspaceManager?.setModalOverlayActive(Boolean(active));
  });

  ipcMain.handle('bryfo:shell:inspect-migration-source', async (evt, workspaceId: string) => {
    assertShellSender(evt);
    const ws = store?.getWorkspace(workspaceId);
    if (!ws) {
      return { loggedIn: false, error: 'Source workspace not found' };
    }
    if (ws.kind === 'local') {
      return { loggedIn: false, error: 'Cannot migrate from the local workspace to itself' };
    }
    if (!migrationCoordinator) {
      return { loggedIn: false, error: 'Migration coordinator is not initialized' };
    }
    return await migrationCoordinator.inspectSource(ws);
  });

  ipcMain.handle('bryfo:shell:start-migration', async (evt, req: DesktopMigrationRequest) => {
    assertShellSender(evt);
    if (!store || !localRuntime || !migrationCoordinator) {
      throw new Error('Desktop migration services are not initialized');
    }
    const ws = store.getWorkspace(req.sourceWorkspaceId);
    if (!ws) {
      throw new Error('Source workspace not found');
    }
    if (ws.kind === 'local') {
      throw new Error('Cannot migrate from the local workspace to itself');
    }
    const summary = await migrationCoordinator.migrateToLocal({
      sourceWorkspace: ws,
      req,
      localRuntime,
      localPort: store.getSettings().localPort,
      onProgress: (progress) => {
        if (mainWindow && !mainWindow.isDestroyed()) {
          mainWindow.webContents.send('bryfo:shell:migration-progress', progress);
        }
      },
    });
    const localStatus = localRuntime.getStatus();
    if (localStatus.url) {
      store.upsertLocalWorkspace(localStatus.url);
    }
    await workspaceManager?.refreshLocalWorkspace();
    broadcastShellState();
    return summary;
  });

  ipcMain.handle('bryfo:shell:cancel-migration', (evt) => {
    assertShellSender(evt);
    return migrationCoordinator?.cancel() ?? false;
  });

  // Auto-updater IPC
  ipcMain.handle('bryfo:shell:check-updates', async (evt) => {
    assertShellSender(evt);
    if (!updaterManager) {
      return { status: 'idle' as const };
    }
    return await updaterManager.checkForUpdates();
  });

  ipcMain.handle('bryfo:shell:download-update', async (evt) => {
    assertShellSender(evt);
    await updaterManager?.downloadUpdate();
  });

  ipcMain.handle('bryfo:shell:install-update', (evt) => {
    assertShellSender(evt);
    updaterManager?.quitAndInstall();
  });

  ipcMain.handle('bryfo:shell:open-release-page', async (evt, url?: string) => {
    assertShellSender(evt);
    await updaterManager?.openReleasePage(url);
  });

  // Custom frameless titlebar window controls
  ipcMain.handle('bryfo:window:minimize', (evt) => {
    assertShellSender(evt);
    if (mainWindow && !mainWindow.isDestroyed()) {
      mainWindow.minimize();
    }
  });

  ipcMain.handle('bryfo:window:toggle-maximize', (evt) => {
    assertShellSender(evt);
    if (!mainWindow || mainWindow.isDestroyed()) return;
    if (mainWindow.isMaximized()) {
      mainWindow.unmaximize();
    } else {
      mainWindow.maximize();
    }
    workspaceManager?.layoutActiveView();
    broadcastShellState();
  });

  ipcMain.handle('bryfo:window:close', (evt) => {
    assertShellSender(evt);
    if (mainWindow && !mainWindow.isDestroyed()) {
      mainWindow.close();
    }
  });

  // Workspace webview bridge IPC (strictly allowlisted, zero privileged FS/Node access)
  ipcMain.on('bryfo:workspace:set-badge', (evt, count: number) => {
    const wsId = workspaceManager?.getWorkspaceIdForWebContents(evt.sender.id);
    if (!wsId) return;
    trayManager?.setWorkspaceUnread(wsId, count);
    broadcastShellState();
  });

  ipcMain.on('bryfo:workspace:notify', (evt, payload: DesktopNotificationPayload) => {
    const wsId = workspaceManager?.getWorkspaceIdForWebContents(evt.sender.id);
    if (!wsId || !payload) return;
    const ws = store?.getWorkspace(wsId);
    trayManager?.showNotification(wsId, ws?.name || 'Bryfo', payload);
  });

  ipcMain.on('bryfo:workspace:sync-appearance', (evt, payload: Partial<BryfoAppearance>) => {
    const changed = workspaceManager?.updateWorkspaceAppearance(evt.sender.id, payload);
    if (changed) {
      const appearance = workspaceManager?.getActiveAppearance();
      if (appearance) {
        trayManager?.setLanguage(appearance.lang);
      }
      broadcastShellState();
    }
  });

  ipcMain.on('bryfo:workspace:open-switcher', (evt) => {
    if (!workspaceManager?.getWorkspaceIdForWebContents(evt.sender.id)) return;
    sendShellCommand({ kind: 'open-switcher' });
  });

  ipcMain.on('bryfo:workspace:open-settings', (evt) => {
    if (!workspaceManager?.getWorkspaceIdForWebContents(evt.sender.id)) return;
    sendShellCommand({ kind: 'open-settings' });
  });

  ipcMain.handle('bryfo:workspace:open-external', async (evt, rawUrl: string) => {
    if (!workspaceManager?.getWorkspaceIdForWebContents(evt.sender.id)) {
      throw new Error('Unauthorized workspace IPC sender');
    }
    if (!isAllowedExternalUrl(rawUrl)) {
      throw new Error('Blocked disallowed external URL protocol');
    }
    await shell.openExternal(rawUrl);
  });

  ipcMain.handle('bryfo:workspace:start-oauth', async (evt, payload: DesktopOAuthStartPayload) => {
    if (!workspaceManager) throw new Error('Desktop workspace manager not ready');
    await workspaceManager.startDesktopOAuth(evt.sender.id, payload);
  });
}

function beginGracefulShutdown(): Promise<void> {
  if (shutdownPromise) return shutdownPromise;
  isQuitting = true;
  updaterManager?.stop();
  trayManager?.destroy();
  workspaceManager?.destroy();

  shutdownPromise = (async () => {
    if (localRuntime?.isRunning()) {
      try {
        await localRuntime.stop(8000);
      } catch {
        // ignore shutdown errors
      }
    }
    shutdownCompleted = true;
    app.quit();
  })();
  return shutdownPromise;
}

const gotSingleInstanceLock = app.requestSingleInstanceLock();
if (!gotSingleInstanceLock) {
  app.quit();
} else {
  pendingDeepLink = extractDeepLinkFromArgv(process.argv);

  app.on('second-instance', (_event, argv) => {
    const link = extractDeepLinkFromArgv(argv);
    focusMainWindow();
    if (link && workspaceManager) {
      workspaceManager.handleDeepLink(link);
    }
  });

  app.on('open-url', (event, rawUrl) => {
    event.preventDefault();
    if (!app.isReady()) {
      pendingDeepLink = rawUrl;
      return;
    }
    const win = ensureMainWindow();
    if (win.isMinimized()) win.restore();
    win.show();
    win.focus();
    if (workspaceManager) {
      workspaceManager.handleDeepLink(rawUrl);
    } else {
      pendingDeepLink = rawUrl;
    }
  });

  app.on('before-quit', (event) => {
    isQuitting = true;
    if (!shutdownCompleted && localRuntime?.isRunning()) {
      event.preventDefault();
      void beginGracefulShutdown();
      return;
    }
    updaterManager?.stop();
    trayManager?.destroy();
    workspaceManager?.destroy();
  });

  process.on('SIGINT', () => {
    void beginGracefulShutdown();
  });
  process.on('SIGTERM', () => {
    void beginGracefulShutdown();
  });

  app.on('window-all-closed', () => {
    if (process.platform !== 'darwin') {
      app.quit();
    }
  });

  app.on('activate', () => {
    focusMainWindow();
  });

  void app.whenReady().then(() => {
    registerProtocolClient();
    const userData = app.getPath('userData');
    store = new DesktopConfigStore(path.join(userData, 'bryfo-desktop.json'));
    oauthCoordinator = new DesktopOAuthCoordinator();

    localRuntime = new LocalRuntimeManager({
      dataDir: path.join(userData, 'local-data'),
      logFilePath: path.join(userData, 'logs', 'sidecar.log'),
      resourcesPath: process.resourcesPath,
      appPath: app.getAppPath(),
      cipher: {
        isEncryptionAvailable: () => safeStorage.isEncryptionAvailable(),
        encryptString: (plain) => safeStorage.encryptString(plain),
        decryptString: (buf) => safeStorage.decryptString(buf),
      },
      onStatusChange: () => broadcastShellState(),
      onRecovered: () => {
        void workspaceManager?.refreshLocalWorkspace();
      },
    });

    migrationCoordinator = new MigrationCoordinator({
      tempDir: path.join(userData, 'local-data', 'tmp'),
    });
    migrationCoordinator.cleanupOrphanTempFiles();

    updaterManager = new DesktopUpdaterManager({
      onStateChange: () => broadcastShellState(),
    });

    trayManager = new TrayAndNotifyManager({
      getMainWindow: () => mainWindow,
      ensureMainWindow,
      onFocusWorkspace: (wsId, targetPath) => {
        focusMainWindow();
        workspaceManager?.activateWorkspace(wsId, targetPath);
      },
      onOpenSwitcher: () => sendShellCommand({ kind: 'open-switcher' }),
      onOpenSettings: () => sendShellCommand({ kind: 'open-settings' }),
      onQuit: () => {
        isQuitting = true;
        app.quit();
      },
    });
    trayManager.initTray();

    registerIpcHandlers();
    Menu.setApplicationMenu(buildApplicationMenu());
    createMainWindow();

    nativeTheme.on('updated', () => {
      const appearance = workspaceManager?.getActiveAppearance() ?? resolveDefaultAppearance();
      workspaceManager?.syncWindowBackground(appearance);
      broadcastShellState();
    });

    updaterManager.startPeriodicChecks();
  });
}
