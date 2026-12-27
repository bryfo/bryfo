import { contextBridge, ipcRenderer } from 'electron';
import type {
  BryfoShellBridge,
  DesktopMigrationRequest,
  DesktopSettings,
  MigrationProgress,
  ShellCommand,
  ShellStateSnapshot,
  WorkspaceKind,
} from '../shared/types';

const shellBridge: BryfoShellBridge = {
  getState: () => ipcRenderer.invoke('bryfo:shell:get-state'),
  onStateChange: (cb: (snapshot: ShellStateSnapshot) => void) => {
    const listener = (_evt: Electron.IpcRendererEvent, snapshot: ShellStateSnapshot) => cb(snapshot);
    ipcRenderer.on('bryfo:shell:state', listener);
    return () => ipcRenderer.removeListener('bryfo:shell:state', listener);
  },
  onShellCommand: (cb: (cmd: ShellCommand) => void) => {
    const listener = (_evt: Electron.IpcRendererEvent, cmd: ShellCommand) => cb(cmd);
    ipcRenderer.on('bryfo:shell:command', listener);
    return () => ipcRenderer.removeListener('bryfo:shell:command', listener);
  },
  selectWorkspace: (id: string) => ipcRenderer.invoke('bryfo:shell:select-workspace', id),
  discoverServer: (rawUrl: string) => ipcRenderer.invoke('bryfo:shell:discover-server', rawUrl),
  addWorkspace: (input: { name: string; url: string; kind: WorkspaceKind; color?: string }) =>
    ipcRenderer.invoke('bryfo:shell:add-workspace', input),
  completeOnboardingCloud: () => ipcRenderer.invoke('bryfo:shell:complete-onboarding-cloud'),
  completeOnboardingLocal: () => ipcRenderer.invoke('bryfo:shell:complete-onboarding-local'),
  completeOnboardingSelfHosted: (input: { name: string; url: string }) =>
    ipcRenderer.invoke('bryfo:shell:complete-onboarding-self-hosted', input),
  enableCloudWorkspace: () => ipcRenderer.invoke('bryfo:shell:enable-cloud'),
  enableLocalWorkspace: () => ipcRenderer.invoke('bryfo:shell:enable-local'),
  reopenOnboarding: () => ipcRenderer.invoke('bryfo:shell:reopen-onboarding'),
  setShellAppearancePreference: (patch: { resolvedTheme?: 'light' | 'dark'; lang?: 'zh-CN' | 'en' }) =>
    ipcRenderer.invoke('bryfo:shell:set-appearance-pref', patch),
  restartLocalEngine: () => ipcRenderer.invoke('bryfo:shell:restart-local'),
  stopLocalEngine: () => ipcRenderer.invoke('bryfo:shell:stop-local'),
  openLocalDataDir: () => ipcRenderer.invoke('bryfo:shell:open-local-data'),
  removeWorkspace: (id: string) => ipcRenderer.invoke('bryfo:shell:remove-workspace', id),
  reloadActiveWorkspace: () => ipcRenderer.invoke('bryfo:shell:reload-active'),
  updateSettings: (patch: Partial<DesktopSettings>) => ipcRenderer.invoke('bryfo:shell:update-settings', patch),
  respondCertPrompt: (requestId: string, trust: boolean) =>
    ipcRenderer.invoke('bryfo:shell:respond-cert', requestId, trust),
  setModalOverlayActive: (active: boolean) => ipcRenderer.invoke('bryfo:shell:set-modal-overlay', active),
  inspectMigrationSource: (workspaceId: string) =>
    ipcRenderer.invoke('bryfo:shell:inspect-migration-source', workspaceId),
  startWorkspaceMigration: (req: DesktopMigrationRequest) =>
    ipcRenderer.invoke('bryfo:shell:start-migration', req),
  cancelMigration: () => ipcRenderer.invoke('bryfo:shell:cancel-migration'),
  onMigrationProgress: (cb: (progress: MigrationProgress) => void) => {
    const listener = (_evt: Electron.IpcRendererEvent, progress: MigrationProgress) => cb(progress);
    ipcRenderer.on('bryfo:shell:migration-progress', listener);
    return () => ipcRenderer.removeListener('bryfo:shell:migration-progress', listener);
  },
  checkForUpdates: () => ipcRenderer.invoke('bryfo:shell:check-updates'),
  downloadUpdate: () => ipcRenderer.invoke('bryfo:shell:download-update'),
  quitAndInstallUpdate: () => ipcRenderer.invoke('bryfo:shell:install-update'),
  openReleasePage: (url?: string) => ipcRenderer.invoke('bryfo:shell:open-release-page', url),
  windowMinimize: () => ipcRenderer.invoke('bryfo:window:minimize'),
  windowToggleMaximize: () => ipcRenderer.invoke('bryfo:window:toggle-maximize'),
  windowClose: () => ipcRenderer.invoke('bryfo:window:close'),
};

contextBridge.exposeInMainWorld('__BRYFO_SHELL__', shellBridge);
