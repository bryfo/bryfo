export type WorkspaceKind = 'cloud' | 'self_hosted' | 'local';
export type BryfoSkin = 'contrast' | 'default' | 'glass' | 'mouve' | 'brutalism';
export type RailMode = 'auto' | 'always';
export type MigrationScope = 'config_only' | 'full';

export interface BryfoAppearance {
  resolvedTheme: 'light' | 'dark';
  skin: BryfoSkin;
  lang: 'zh-CN' | 'en';
}

export type ShellCommand =
  | { kind: 'open-switcher' }
  | { kind: 'open-settings' }
  | { kind: 'open-onboarding' }
  | { kind: 'open-migration' };

export interface DesktopMigrationSummary {
  scope: string;
  accounts_created: number;
  accounts_updated: number;
  accounts_credentials_restored: number;
  auth_required_accounts: string[];
  labels_restored: number;
  rules_restored: number;
  templates_restored: number;
  contacts_restored: number;
  trusted_senders_restored: number;
  screener_senders_restored: number;
  unsubscribed_restored: number;
  notes_restored: number;
  privacy_restored: boolean;
  ai_config_restored: boolean;
  ai_key_restored: boolean;
  alias_key_restored: boolean;
  has_credentials_vault: boolean;
  credentials_unlocked: boolean;
  messages_imported: number;
  messages_skipped: number;
  messages_failed: number;
  omitted_remote_attachments?: number;
}

export interface MigrationSourceInspectResult {
  loggedIn: boolean;
  email?: string;
  displayName?: string;
  totpEnabled?: boolean;
  hasPassword?: boolean;
  hasPasskeys?: boolean;
  hasOidc?: boolean;
  error?: string;
}

export interface DesktopMigrationRequest {
  sourceWorkspaceId: string;
  scope: MigrationScope;
  includeCredentials: boolean;
  stepUpPassword?: string;
  stepUpTotp?: string;
}

export interface MigrationProgress {
  phase: 'idle' | 'authenticating' | 'downloading' | 'starting_local' | 'restoring' | 'done' | 'error';
  message?: string;
  bytesTransferred?: number;
  fallbackLegacyExport?: boolean;
  summary?: DesktopMigrationSummary;
  error?: string;
}

export interface WorkspaceConfig {
  id: string;
  name: string;
  url: string;
  kind: WorkspaceKind;
  color: string;
  deploymentMode?: 'cloud' | 'self_hosted' | 'local';
  serverVersion?: string;
  unreadCount?: number;
  hibernated?: boolean;
  createdAt: string;
}

export interface TrustedCertPin {
  hostPort: string;
  fingerprintSha256: string;
  subjectName: string;
  issuerName: string;
  trustedAt: string;
}

export interface WindowBounds {
  x?: number;
  y?: number;
  width: number;
  height: number;
  maximized?: boolean;
}

export interface DesktopUpdateState {
  status: 'idle' | 'checking' | 'available' | 'downloading' | 'downloaded' | 'not-available' | 'error';
  version?: string;
  percent?: number;
  releaseUrl?: string;
  message?: string;
  canAutoInstall?: boolean;
}

export interface DesktopSettings {
  localPort: number;
  hibernateAfterMinutes: number;
  trayHibernateAfterMinutes: number;
  minimizeToTray: boolean;
  defaultCloudUrl: string;
  railMode: RailMode;
}

export interface DesktopStoreData {
  version: 1;
  onboardingCompleted: boolean;
  activeWorkspaceId: string;
  workspaces: WorkspaceConfig[];
  trustedCerts: TrustedCertPin[];
  settings: DesktopSettings;
  windowBounds?: WindowBounds;
}

export interface DiscoveryResult {
  ok: boolean;
  normalizedUrl: string;
  siteName: string;
  deploymentMode: 'cloud' | 'self_hosted';
  serverVersion: string;
  oidcEnabled: boolean;
  oidcProviderName: string;
  desktopCapabilities: {
    oauth_exchange: boolean;
    mail_oauth_desktop: boolean;
  };
  error?: string;
}

export interface CertPromptPayload {
  requestId: string;
  workspaceId: string;
  hostPort: string;
  url: string;
  subjectName: string;
  issuerName: string;
  fingerprintSha256: string;
  errorCode: string;
}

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

export interface LocalEngineStatus {
  state: 'stopped' | 'starting' | 'running' | 'error';
  port?: number;
  url?: string;
  mcpUrl?: string;
  dataDir?: string;
  binaryPath?: string;
  error?: string;
}

export interface ShellStateSnapshot {
  onboardingCompleted: boolean;
  railVisible: boolean;
  windowMaximized: boolean;
  windowFullScreen: boolean;
  updateState: DesktopUpdateState;
  workspaces: WorkspaceConfig[];
  activeWorkspaceId: string;
  settings: DesktopSettings;
  pendingCertPrompt: CertPromptPayload | null;
  localEngine: LocalEngineStatus;
  appearance: BryfoAppearance;
  appVersion: string;
  platform: NodeJS.Platform;
}

export interface BryfoShellBridge {
  getState(): Promise<ShellStateSnapshot>;
  onStateChange(cb: (snapshot: ShellStateSnapshot) => void): () => void;
  onShellCommand(cb: (cmd: ShellCommand) => void): () => void;
  selectWorkspace(id: string): Promise<void>;
  discoverServer(rawUrl: string): Promise<DiscoveryResult>;
  addWorkspace(input: { name: string; url: string; kind: WorkspaceKind; color?: string }): Promise<WorkspaceConfig>;
  completeOnboardingCloud(): Promise<WorkspaceConfig>;
  completeOnboardingLocal(): Promise<WorkspaceConfig>;
  completeOnboardingSelfHosted(input: { name: string; url: string }): Promise<WorkspaceConfig>;
  enableCloudWorkspace(): Promise<WorkspaceConfig>;
  enableLocalWorkspace(): Promise<WorkspaceConfig>;
  reopenOnboarding(): Promise<void>;
  setShellAppearancePreference(patch: {
    resolvedTheme?: 'light' | 'dark';
    lang?: 'zh-CN' | 'en';
  }): Promise<void>;
  restartLocalEngine(): Promise<LocalEngineStatus>;
  stopLocalEngine(): Promise<LocalEngineStatus>;
  openLocalDataDir(): Promise<void>;
  removeWorkspace(id: string): Promise<void>;
  reloadActiveWorkspace(): Promise<void>;
  updateSettings(patch: Partial<DesktopSettings>): Promise<DesktopSettings>;
  respondCertPrompt(requestId: string, trust: boolean): Promise<void>;
  setModalOverlayActive(active: boolean): Promise<void>;
  inspectMigrationSource(workspaceId: string): Promise<MigrationSourceInspectResult>;
  startWorkspaceMigration(req: DesktopMigrationRequest): Promise<DesktopMigrationSummary>;
  cancelMigration(): Promise<boolean>;
  onMigrationProgress(cb: (progress: MigrationProgress) => void): () => void;
  checkForUpdates(): Promise<DesktopUpdateState>;
  downloadUpdate(): Promise<void>;
  quitAndInstallUpdate(): Promise<void>;
  openReleasePage(url?: string): Promise<void>;
  windowMinimize(): Promise<void>;
  windowToggleMaximize(): Promise<void>;
  windowClose(): Promise<void>;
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
  openDesktopSwitcher(): void;
  openDesktopSettings(): void;
}
