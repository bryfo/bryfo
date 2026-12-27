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
  shell,
  type MenuItemConstructorOptions,
} from 'electron';
import { autoUpdater } from 'electron-updater';
import type {
  BryfoAppearance,
  DesktopMigrationRequest,
  DesktopNotificationPayload,
  DesktopOAuthStartPayload,
  DesktopSettings,
  ShellCommand,
  ShellStateSnapshot,
  WorkspaceKind,
} from '../shared/types';
import { LocalRuntimeManager } from './localRuntime';
import { MigrationCoordinator } from './migrationCoordinator';
import { isAllowedExternalUrl } from './navigationGuard';
import { DesktopOAuthCoordinator } from './oauthCoordinator';
import { discoverBryfoServer } from './serverDiscovery';
import { DesktopConfigStore } from './store';
import { TrayAndNotifyManager } from './trayAndNotify';
import {
  resolveDefaultAppearance,
  resolveWindowBackgroundColor,
  WorkspaceManager,
} from './workspaceManager';

const PROTOCOL_SCHEME = 'bryfo';

let mainWindow: BrowserWindow | null = null;
let store: DesktopConfigStore | null = null;
let workspaceManager: WorkspaceManager | null = null;
let trayManager: TrayAndNotifyManager | null = null;
let localRuntime: LocalRuntimeManager | null = null;
let migrationCoordinator: MigrationCoordinator | null = null;
let isQuitting = false;
let shutdownCompleted = false;
let pendingDeepLink: string | null = null;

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
    path.join(process.resourcesPath, 'web-dist', 'apple-touch-icon.png'),
    path.join(app.getAppPath(), 'resources', 'web-dist', 'apple-touch-icon.png'),
    path.resolve(app.getAppPath(), '..', 'web', 'public', 'apple-touch-icon.png'),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      return candidate;
    }
  }
  return undefined;
}

function focusMainWindow(): void {
  if (!mainWindow || mainWindow.isDestroyed()) return;
  if (mainWindow.isMinimized()) mainWindow.restore();
  mainWindow.show();
  mainWindow.focus();
}

function sendShellCommand(cmd: ShellCommand): void {
  if (!mainWindow || mainWindow.isDestroyed()) return;
  focusMainWindow();
  mainWindow.webContents.send('bryfo:shell:command', cmd);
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
      label: 'Workspace',
      submenu: [
        switcherItem,
        ...(isMac ? [] : [settingsItem]),
        {
          label: 'Reload Active Workspace',
          accelerator: 'CmdOrCtrl+R',
          click: () => {
            workspaceManager?.reloadActiveWorkspace();
          },
        },
        { type: 'separator' },
        ...workspaceShortcuts,
      ],
    },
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
  return {
    onboardingCompleted: s.isOnboardingCompleted(),
    railVisible: workspaceManager?.isRailVisible() ?? false,
    windowMaximized: Boolean(mainWindow && !mainWindow.isDestroyed() && mainWindow.isMaximized()),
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
  const snapshot = buildShellSnapshot();
  trayManager?.setWorkspaces(snapshot.workspaces, snapshot.activeWorkspaceId, mainWindow);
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

  mainWindow = new BrowserWindow({
    width: 1320,
    height: 860,
    minWidth: 960,
    minHeight: 620,
    title: 'Bryfo',
    icon: iconPath ? nativeImage.createFromPath(iconPath) : undefined,
    frame: isMac,
    titleBarStyle: isMac ? 'hiddenInset' : 'hidden',
    autoHideMenuBar: true,
    backgroundColor: resolveWindowBackgroundColor(initialAppearance),
    webPreferences: {
      preload: shellPreload,
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  mainWindow.setMenuBarVisibility(false);

  mainWindow.on('maximize', () => broadcastShellState());
  mainWindow.on('unmaximize', () => broadcastShellState());
  mainWindow.on('enter-full-screen', () => broadcastShellState());
  mainWindow.on('leave-full-screen', () => broadcastShellState());

  const oauth = new DesktopOAuthCoordinator();
  workspaceManager = new WorkspaceManager({
    mainWindow,
    store: store!,
    oauth,
    localRuntime: localRuntime ?? undefined,
    workspacePreloadPath: workspacePreload,
    onStateUpdated: broadcastShellState,
  });

  trayManager = new TrayAndNotifyManager({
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
  trayManager.initTray(mainWindow);

  mainWindow.on('close', (event) => {
    if (!isQuitting && store?.getSettings().minimizeToTray && process.platform !== 'linux') {
      event.preventDefault();
      mainWindow?.hide();
    }
  });

  mainWindow.on('closed', () => {
    workspaceManager?.destroy();
    workspaceManager = null;
    mainWindow = null;
  });

  if (process.env.ELECTRON_RENDERER_URL) {
    void mainWindow.loadURL(process.env.ELECTRON_RENDERER_URL);
  } else {
    void mainWindow.loadFile(path.join(__dirname, '../renderer/index.html'));
  }

  mainWindow.webContents.once('did-finish-load', () => {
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
  ipcMain.handle('bryfo:shell:get-state', () => buildShellSnapshot());

  ipcMain.handle('bryfo:shell:select-workspace', (_evt, id: string) => {
    workspaceManager?.activateWorkspace(id);
  });

  ipcMain.handle('bryfo:shell:discover-server', async (_evt, rawUrl: string) => {
    return await discoverBryfoServer(rawUrl);
  });

  ipcMain.handle(
    'bryfo:shell:add-workspace',
    async (_evt, input: { name: string; url: string; kind: WorkspaceKind; color?: string }) => {
      const discovered = await discoverBryfoServer(input.url);
      const ws = store!.addWorkspace({
        name: input.name || discovered.siteName,
        url: discovered.normalizedUrl || input.url,
        kind: input.kind,
        color: input.color,
        deploymentMode: discovered.ok ? discovered.deploymentMode : undefined,
        serverVersion: discovered.ok ? discovered.serverVersion : undefined,
      });
      workspaceManager?.activateWorkspace(ws.id);
      return ws;
    },
  );

  ipcMain.handle('bryfo:shell:complete-onboarding-cloud', () => {
    const ws = store!.upsertCloudWorkspace();
    store!.setOnboardingCompleted(true);
    workspaceManager?.setModalOverlayActive(false);
    workspaceManager?.activateWorkspace(ws.id);
    broadcastShellState();
    return ws;
  });

  ipcMain.handle('bryfo:shell:complete-onboarding-local', async () => {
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
    async (_evt, input: { name: string; url: string }) => {
      const discovered = await discoverBryfoServer(input.url);
      const ws = store!.addWorkspace({
        name: input.name || discovered.siteName,
        url: discovered.normalizedUrl || input.url,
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

  ipcMain.handle('bryfo:shell:enable-cloud', () => {
    const ws = store!.upsertCloudWorkspace();
    workspaceManager?.activateWorkspace(ws.id);
    broadcastShellState();
    return ws;
  });

  ipcMain.handle('bryfo:shell:reopen-onboarding', () => {
    workspaceManager?.setModalOverlayActive(true);
    sendShellCommand({ kind: 'open-onboarding' });
  });

  ipcMain.handle(
    'bryfo:shell:set-appearance-pref',
    (_evt, patch: { resolvedTheme?: 'light' | 'dark'; lang?: 'zh-CN' | 'en' }) => {
      workspaceManager?.setManualAppearancePreference(patch);
      const appearance = workspaceManager?.getActiveAppearance();
      if (appearance && mainWindow) {
        trayManager?.setLanguage(appearance.lang, mainWindow);
      }
      broadcastShellState();
    },
  );

  ipcMain.handle('bryfo:shell:enable-local', async () => {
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

  ipcMain.handle('bryfo:shell:restart-local', async () => {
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

  ipcMain.handle('bryfo:shell:stop-local', async () => {
    if (!localRuntime) {
      return { state: 'stopped' as const };
    }
    const status = await localRuntime.stop();
    broadcastShellState();
    return status;
  });

  ipcMain.handle('bryfo:shell:open-local-data', async () => {
    const dataDir = localRuntime?.getStatus().dataDir;
    if (dataDir) {
      await shell.openPath(dataDir);
    }
  });

  ipcMain.handle('bryfo:shell:remove-workspace', async (_evt, id: string) => {
    const ws = store?.getWorkspace(id);
    trayManager?.removeWorkspaceUnread(id, mainWindow);
    workspaceManager?.removeWorkspace(id);
    if (ws?.kind === 'local' && localRuntime?.isRunning()) {
      await localRuntime.stop();
    }
    broadcastShellState();
  });

  ipcMain.handle('bryfo:shell:reload-active', () => {
    workspaceManager?.reloadActiveWorkspace();
  });

  ipcMain.handle('bryfo:shell:update-settings', (_evt, patch: Partial<DesktopSettings>) => {
    const next = store!.updateSettings(patch);
    workspaceManager?.layoutActiveView();
    broadcastShellState();
    return next;
  });

  ipcMain.handle('bryfo:shell:respond-cert', (_evt, requestId: string, trust: boolean) => {
    workspaceManager?.respondCertPrompt(requestId, trust);
  });

  ipcMain.handle('bryfo:shell:set-modal-overlay', (_evt, active: boolean) => {
    workspaceManager?.setModalOverlayActive(Boolean(active));
  });

  ipcMain.handle('bryfo:shell:inspect-migration-source', async (_evt, workspaceId: string) => {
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

  ipcMain.handle('bryfo:shell:start-migration', async (_evt, req: DesktopMigrationRequest) => {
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
    broadcastShellState();
    return summary;
  });

  // Custom frameless titlebar window controls
  ipcMain.handle('bryfo:window:minimize', () => {
    if (mainWindow && !mainWindow.isDestroyed()) {
      mainWindow.minimize();
    }
  });

  ipcMain.handle('bryfo:window:toggle-maximize', () => {
    if (!mainWindow || mainWindow.isDestroyed()) return;
    if (mainWindow.isMaximized()) {
      mainWindow.unmaximize();
    } else {
      mainWindow.maximize();
    }
    broadcastShellState();
  });

  ipcMain.handle('bryfo:window:close', () => {
    if (mainWindow && !mainWindow.isDestroyed()) {
      mainWindow.close();
    }
  });

  // Workspace webview bridge IPC (strictly allowlisted, zero privileged FS/Node access)
  ipcMain.on('bryfo:workspace:set-badge', (evt, count: number) => {
    const wsId = workspaceManager?.getWorkspaceIdForWebContents(evt.sender.id);
    if (!wsId) return;
    trayManager?.setWorkspaceUnread(wsId, count, mainWindow);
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
      if (appearance && mainWindow) {
        trayManager?.setLanguage(appearance.lang, mainWindow);
      }
      broadcastShellState();
    }
  });

  ipcMain.on('bryfo:workspace:open-switcher', () => sendShellCommand({ kind: 'open-switcher' }));
  ipcMain.on('bryfo:workspace:open-settings', () => sendShellCommand({ kind: 'open-settings' }));

  ipcMain.handle('bryfo:workspace:open-external', async (_evt, rawUrl: string) => {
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

const gotSingleInstanceLock = app.requestSingleInstanceLock();
if (!gotSingleInstanceLock) {
  app.quit();
} else {
  pendingDeepLink = extractDeepLinkFromArgv(process.argv);

  app.on('second-instance', (_event, argv) => {
    const link = extractDeepLinkFromArgv(argv);
    if (link && workspaceManager) {
      workspaceManager.handleDeepLink(link);
    }
    if (mainWindow) {
      if (mainWindow.isMinimized()) mainWindow.restore();
      mainWindow.show();
      mainWindow.focus();
    }
  });

  app.on('open-url', (event, rawUrl) => {
    event.preventDefault();
    if (workspaceManager) {
      workspaceManager.handleDeepLink(rawUrl);
    } else {
      pendingDeepLink = rawUrl;
    }
  });

  app.on('before-quit', (event) => {
    isQuitting = true;
    trayManager?.destroy();
    workspaceManager?.destroy();
    if (!shutdownCompleted && localRuntime?.isRunning()) {
      event.preventDefault();
      void localRuntime
        .stop(8000)
        .catch(() => {
          // ignore shutdown errors
        })
        .finally(() => {
          shutdownCompleted = true;
          app.exit(0);
        });
    }
  });

  app.on('window-all-closed', () => {
    if (process.platform !== 'darwin') {
      app.quit();
    }
  });

  app.on('activate', () => {
    if (mainWindow) {
      mainWindow.show();
    } else {
      createMainWindow();
    }
  });

  void app.whenReady().then(() => {
    registerProtocolClient();
    const userData = app.getPath('userData');
    store = new DesktopConfigStore(path.join(userData, 'bryfo-desktop.json'));
    localRuntime = new LocalRuntimeManager({
      dataDir: path.join(userData, 'local-data'),
      resourcesPath: process.resourcesPath,
      appPath: app.getAppPath(),
      cipher: {
        isEncryptionAvailable: () => safeStorage.isEncryptionAvailable(),
        encryptString: (plain) => safeStorage.encryptString(plain),
        decryptString: (buf) => safeStorage.decryptString(buf),
      },
      onStatusChange: () => broadcastShellState(),
    });
    migrationCoordinator = new MigrationCoordinator();
    registerIpcHandlers();
    Menu.setApplicationMenu(buildApplicationMenu());
    createMainWindow();

    nativeTheme.on('updated', () => {
      const appearance = workspaceManager?.getActiveAppearance() ?? resolveDefaultAppearance();
      workspaceManager?.syncWindowBackground(appearance);
      broadcastShellState();
    });

    if (app.isPackaged) {
      autoUpdater.autoDownload = false;
      void autoUpdater.checkForUpdatesAndNotify().catch(() => {
        // Ignore offline update check failures.
      });
    }
  });
}
