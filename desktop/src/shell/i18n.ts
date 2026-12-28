export type ShellLang = 'zh-CN' | 'en';

export interface ShellMessages {
  workspacesAria: string;
  switcherTitle: string;
  switcherHint: string;
  switcherActiveWorkspaces: string;
  switcherActiveBadge: string;
  switcherQuickModes: string;
  addSelfHostedHeading: string;
  addServerTitle: string;
  addServerHint: string;
  localModeRail: string;
  reloadWorkspace: string;
  desktopSettings: string;
  loadingWorkspace: string;
  close: string;
  serverUrlLabel: string;
  serverUrlPlaceholder: string;
  checkBtn: string;
  checkingBtn: string;
  probeConnected: (siteName: string, mode: string) => string;
  probeVersion: (ver: string, oauthSupported: boolean) => string;
  probeWarning: (err: string) => string;
  displayNameLabel: string;
  displayNamePlaceholder: string;
  addWorkspaceBtn: string;
  addingBtn: string;
  cloudCardTitle: string;
  cloudCardDesc: string;
  connectCloudBtn: string;
  switchCloudBtn: string;
  connectingBtn: string;
  localCardTitle: string;
  localCardDesc: string;
  openLocalBtn: string;
  switchLocalBtn: string;
  enableLocalBtn: string;
  startingBtn: string;
  settingsTitle: string;
  settingsSubtitle: string;
  railModeLabel: string;
  railModeAuto: string;
  railModeAlways: string;
  reopenOnboardingBtn: string;
  localPortLabel: string;
  localPortDesc: string;
  hibernateLabel: string;
  trayHibernateLabel: string;
  trayHibernateDesc: string;
  trayHibernateOff: string;
  trayHibernateMinutes: (minutes: number) => string;
  minimizeToTrayLabel: string;
  localEngineTitle: string;
  engineStates: {
    stopped: string;
    starting: string;
    running: string;
    error: string;
  };
  copyMcp: string;
  copied: string;
  startLocal: string;
  restart: string;
  stop: string;
  dataFolder: string;
  configuredWorkspaces: string;
  remove: string;
  saveSettings: string;
  certTitle: (hostPort: string) => string;
  certDesc: (errorCode: string) => string;
  certSubject: string;
  certIssuer: string;
  certFingerprint: string;
  cancel: string;
  trustCert: (hostPort: string) => string;
  kindLabels: {
    cloud: string;
    self_hosted: string;
    local: string;
  };
  // First-run onboarding
  onboardingTitle: string;
  onboardingSubtitle: string;
  onboardingBackBtn: string;
  onboardingThemeToLight: string;
  onboardingThemeToDark: string;
  onboardingLangSwitch: string;
  onboardingLangSwitchAria: string;
  onboardingLocalTitle: string;
  onboardingLocalTag: string;
  onboardingLocalBullets: string[];
  onboardingLocalAction: string;
  onboardingLocalStarting: string;
  onboardingCloudTitle: string;
  onboardingCloudTag: string;
  onboardingCloudBullets: string[];
  onboardingCloudAction: string;
  onboardingCloudConnecting: string;
  onboardingSelfHostedToggle: string;
  onboardingSelfHostedAction: string;
  onboardingSelfHostedConnecting: string;
  onboardingShortcutPrefix: string;
  onboardingShortcutSuffix: string;
  // Migration modal & entries
  migrateEntrySwitcher: string;
  migrateEntrySwitcherHint: string;
  migrateEntrySettings: string;
  migrateTitle: string;
  migrateSubtitle: string;
  migrateSourceLabel: string;
  migrateInspecting: string;
  migrateLoggedInLabel: string;
  migrateNotLoggedInTitle: string;
  migrateNotLoggedInDesc: string;
  migrateGoSignInBtn: string;
  migrateScopeLabel: string;
  migrateScopeConfigTitle: string;
  migrateScopeConfigTag: string;
  migrateScopeConfigDesc: string;
  migrateScopeFullTitle: string;
  migrateScopeFullDesc: string;
  migrateIncludeCredsLabel: string;
  migrateIncludeCredsNote: string;
  migrateStepUpTitle: string;
  migratePasswordLabel: string;
  migratePasswordPlaceholder: string;
  migrateTotpLabel: string;
  migrateTotpPlaceholder: string;
  migrateOidcFreshNote: string;
  migrateStartBtn: string;
  migrateStartingBtn: string;
  migrateProgressTitle: string;
  migrateProgressKeepOpen: string;
  migrateTransferredLabel: string;
  migrateStages: {
    authenticating: string;
    downloading: string;
    starting_local: string;
    restoring: string;
  };
  migrateDoneTitle: string;
  migrateDoneScopeConfig: string;
  migrateDoneScopeFull: string;
  migrateSummaryAccounts: string;
  migrateSummaryAccountsDetail: (created: number, updated: number) => string;
  migrateSummaryCreds: string;
  migrateSummaryConfigs: string;
  migrateSummaryConfigsLabels: string;
  migrateSummaryConfigsRules: string;
  migrateSummaryConfigsTemplates: string;
  migrateSummaryConfigsContacts: string;
  migrateSummaryMessages: string;
  migrateSummaryMessagesImported: string;
  migrateSummaryMessagesSkipped: string;
  migrateSummaryMessagesFailed: string;
  migrateSummaryConfigOnlyNote: string;
  migrateSummaryExtras: string;
  migrateSummaryExtrasDetail: (trusted: number, screener: number, unsub: number, notes: number) => string;
  migrateSummaryPrivacyRestored: string;
  migrateSummaryAiRestored: string;
  migrateSummaryAiKeyRestored: string;
  migrateSummaryAliasKeyRestored: string;
  migrateAuthRequiredTitle: string;
  migrateAuthRequiredDesc: string;
  migrateVaultLockedWarning: string;
  migrateOpenLocalBtn: string;
  migrateFallbackLegacyNote: string;
  migrateNoRemoteSources: string;
  migrateRetryHint: string;
  migrateCancelBtn: string;
  migrateCancelling: string;
  migrateRecheckBtn: string;
  migrateReauthBtn: string;
  migratePasskeyOnlyHint: string;
  migrateEmptyStepUpError: string;
  migrateOmittedRemoteWarn: (count: number) => string;
  // Auto-update & desktop settings hints
  updateSectionTitle: string;
  updateCheckBtn: string;
  updateChecking: string;
  updateAvailable: string;
  updateDownloading: string;
  updateReady: string;
  updateDownloadBtn: string;
  updateInstallBtn: string;
  updateOpenReleaseBtn: string;
  updateUpToDate: string;
  updateError: string;
  localPortRestartHint: string;
  trayUnavailableLinux: string;
}

const ZH: ShellMessages = {
  workspacesAria: '工作区切换栏',
  switcherTitle: '切换模式 / 管理工作区',
  switcherHint: '在云端、本地 SQLite 与自部署实例之间一键切换，数据、会话与 Cookie 完全隔离。',
  switcherActiveWorkspaces: '已连接的工作区',
  switcherActiveBadge: '当前',
  switcherQuickModes: '快速切换 / 添加模式',
  addSelfHostedHeading: '添加自部署 Bryfo 实例',
  addServerTitle: '切换模式 / 管理工作区',
  addServerHint: '连接 Bryfo 官方云端、独立本地模式或你的自部署服务。',
  localModeRail: '本地模式（SQLite）',
  reloadWorkspace: '刷新当前工作区',
  desktopSettings: '桌面端设置',
  loadingWorkspace: '正在载入工作区…',
  close: '关闭',
  serverUrlLabel: '服务器地址（NAS / Docker 自部署）',
  serverUrlPlaceholder: 'https://mail.example.com',
  checkBtn: '探测',
  checkingBtn: '探测中…',
  probeConnected: (siteName, mode) => `已连接：${siteName}（${mode === 'cloud' ? '云端模式' : '自部署模式'}）`,
  probeVersion: (ver, oauthSupported) =>
    `服务端版本 ${ver} · 桌面端 OAuth ${oauthSupported ? '已支持' : '兼容模式'}`,
  probeWarning: (err) => `连接探测提示：${err}`,
  displayNameLabel: '显示名称（可选）',
  displayNamePlaceholder: '例如：家庭 NAS 邮箱',
  addWorkspaceBtn: '添加工作区',
  addingBtn: '正在添加…',
  cloudCardTitle: 'Bryfo 官方云端',
  cloudCardDesc: '连接 app.bryfo.com，多端同步且零本机资源占用。',
  connectCloudBtn: '一键连接官方云端',
  switchCloudBtn: '切换到官方云端',
  connectingBtn: '连接中…',
  localCardTitle: '独立本地模式（SQLite）',
  localCardDesc: '零 Docker/PG/Redis，在 127.0.0.1 本地存储并开放 MCP。',
  openLocalBtn: '打开本地工作区',
  switchLocalBtn: '切换到本地模式',
  enableLocalBtn: '一键启用本地模式',
  startingBtn: '启动中…',
  settingsTitle: '桌面端设置',
  settingsSubtitle: '多工作区外观会自动跟随当前 Bryfo 实例的主题皮肤与语言。',
  railModeLabel: '左侧工作区栏显示方式',
  railModeAuto: '多工作区时自动显示（推荐）',
  railModeAlways: '始终显示',
  reopenOnboardingBtn: '重新查看模式引导',
  localPortLabel: '本地回环端口（127.0.0.1）',
  localPortDesc: '默认 18470（冲突自动递增），固定端口可保持本地 MCP 地址稳定；休眠填 0 表示永不休眠。',
  hibernateLabel: '后台休眠时间（分钟）',
  trayHibernateLabel: '托盘深度休眠',
  trayHibernateDesc: '隐藏到托盘后自动销毁页面视图以释放内存，保留本地引擎后台同步。',
  trayHibernateOff: '关闭',
  trayHibernateMinutes: (minutes) => `${minutes} 分钟`,
  minimizeToTrayLabel: '关闭窗口时最小化到系统托盘',
  localEngineTitle: '本地 SQLite 引擎',
  engineStates: {
    stopped: '未启动',
    starting: '启动中',
    running: '运行中',
    error: '异常',
  },
  copyMcp: '复制 MCP',
  copied: '已复制',
  startLocal: '启动本地引擎',
  restart: '重启',
  stop: '停止',
  dataFolder: '数据目录',
  configuredWorkspaces: '已配置的工作区',
  remove: '移除',
  saveSettings: '保存设置',
  certTitle: (hostPort) => `未受信任的 TLS 证书（${hostPort}）`,
  certDesc: (errorCode) =>
    `该自部署服务器提供了未被操作系统信任的证书（${errorCode}）。仅在你明确掌控此服务器并核对下方指纹无误后才可信任。`,
  certSubject: '证书主体',
  certIssuer: '签发机构',
  certFingerprint: 'SHA-256 指纹',
  cancel: '取消',
  trustCert: (hostPort) => `信任 ${hostPort}`,
  kindLabels: {
    cloud: '云端',
    self_hosted: '自部署',
    local: '本地',
  },
  onboardingTitle: '选择 Bryfo 的运行方式',
  onboardingSubtitle: '后续随时可一键切换模式或同时连接多个工作区，数据与会话完全隔离。',
  onboardingBackBtn: '返回当前工作区',
  onboardingThemeToLight: '切换到浅色模式',
  onboardingThemeToDark: '切换到深色模式',
  onboardingLangSwitch: 'EN',
  onboardingLangSwitchAria: 'Switch language to English',
  onboardingLocalTitle: '独立本地模式（SQLite）',
  onboardingLocalTag: 'local-first',
  onboardingLocalBullets: [
    '零 Docker / PostgreSQL / Redis 依赖',
    '100% 本地 SQLite 持久化存储',
    '内置本地 MCP 服务（127.0.0.1）',
  ],
  onboardingLocalAction: '启用本地模式',
  onboardingLocalStarting: '正在初始化本地 SQLite 引擎…',
  onboardingCloudTitle: 'Bryfo 官方云端',
  onboardingCloudTag: 'app.bryfo.com',
  onboardingCloudBullets: [
    '多设备实时云端同步',
    '开箱即用的托管存储与 AI 服务',
    '零本机引擎资源占用',
  ],
  onboardingCloudAction: '连接官方云端',
  onboardingCloudConnecting: '正在连接官方云端…',
  onboardingSelfHostedToggle: '我有自部署 Bryfo 实例（NAS / Docker）',
  onboardingSelfHostedAction: '连接自部署实例',
  onboardingSelfHostedConnecting: '正在连接实例…',
  onboardingShortcutPrefix: '随时按下',
  onboardingShortcutSuffix: '切换模式或管理工作区',
  migrateEntrySwitcher: '从云端 / 自部署迁移到本地…',
  migrateEntrySwitcherHint: '一键迁入邮箱账号、规则、标签与可选的完整离线邮件',
  migrateEntrySettings: '从网页端迁移数据',
  migrateTitle: '从云端 / 自部署一键迁移到本地',
  migrateSubtitle: '通过本机回环一次性加密通道将配置与邮件安全导入独立本地 SQLite 工作区。',
  migrateSourceLabel: '选择源工作区',
  migrateInspecting: '正在检测源工作区登录状态…',
  migrateLoggedInLabel: '已连接账号',
  migrateNotLoggedInTitle: '请先登录源工作区',
  migrateNotLoggedInDesc: '检测到该工作区尚未登录有效会话。请先完成登录后再返回发起迁移。',
  migrateGoSignInBtn: '前往源工作区登录',
  migrateScopeLabel: '选择迁移范围',
  migrateScopeConfigTitle: '轻量配置迁移',
  migrateScopeConfigTag: '推荐',
  migrateScopeConfigDesc: '秒级迁入账号、标签、规则、模板、联系人、隐私词典与 AI 偏好，随后由本地直接同步完整 IMAP。',
  migrateScopeFullTitle: '完整离线迁移（含全部邮件）',
  migrateScopeFullDesc: '迁入全部配置，并额外导出完整离线邮件归档（文件夹、已读 / 星标状态与标签映射）。',
  migrateIncludeCredsLabel: '同步迁移邮箱凭证与 AI 密钥（一次性内存加密，免重填授权码）',
  migrateIncludeCredsNote: '导出凭证仅使用进程内存生成的 Argon2id + AES-256-GCM 一次性临时密钥加密传输，迁移完成后立即销毁，不落盘任何明文。',
  migrateStepUpTitle: '安全核验（Step-Up）',
  migratePasswordLabel: '源账号登录密码',
  migratePasswordPlaceholder: '输入当前源工作区账号密码',
  migrateTotpLabel: '6 位动态验证码 / 恢复码',
  migrateTotpPlaceholder: '例如 123456 或恢复码',
  migrateOidcFreshNote: '当前账号未设置本地密码与 2FA，服务端将核验近期 OIDC 登录会话。',
  migrateStartBtn: '开始一键迁移',
  migrateStartingBtn: '正在准备…',
  migrateProgressTitle: '正在执行一键迁移',
  migrateProgressKeepOpen: '迁移期间请保持窗口开启，请勿退出应用或断开网络。',
  migrateTransferredLabel: '已传输数据',
  migrateStages: {
    authenticating: '核验源工作区身份并获取临时加密票据',
    downloading: '加密导出并下载迁移数据包',
    starting_local: '启动本地 SQLite 引擎并初始化工作区',
    restoring: '写入配置、加密凭证与离线邮件到本地',
  },
  migrateDoneTitle: '迁移已完成，本地工作区已就绪',
  migrateDoneScopeConfig: '轻量配置迁移',
  migrateDoneScopeFull: '完整离线迁移',
  migrateSummaryAccounts: '邮箱账号',
  migrateSummaryAccountsDetail: (created, updated) => `新增 ${created} · 合并 ${updated}`,
  migrateSummaryCreds: '已恢复邮箱凭证',
  migrateSummaryConfigs: '已迁入配置项',
  migrateSummaryConfigsLabels: '标签',
  migrateSummaryConfigsRules: '规则',
  migrateSummaryConfigsTemplates: '模板',
  migrateSummaryConfigsContacts: '联系人',
  migrateSummaryMessages: '离线邮件导入',
  migrateSummaryMessagesImported: '导入',
  migrateSummaryMessagesSkipped: '跳过',
  migrateSummaryMessagesFailed: '失败',
  migrateSummaryConfigOnlyNote: '轻量模式未打包邮件正文，进入本地工作台后将自动通过 IMAP 同步。',
  migrateSummaryExtras: '其他偏好',
  migrateSummaryExtrasDetail: (trusted, screener, unsub, notes) =>
    `信任发件人 ${trusted} · 筛查规则 ${screener} · 退订记录 ${unsub} · 备注 ${notes}`,
  migrateSummaryPrivacyRestored: '隐私规则已恢复',
  migrateSummaryAiRestored: 'AI 偏好已恢复',
  migrateSummaryAiKeyRestored: 'AI 密钥已恢复',
  migrateSummaryAliasKeyRestored: '别名密钥已恢复',
  migrateAuthRequiredTitle: '以下邮箱账号需要手动重新授权',
  migrateAuthRequiredDesc: '由于未携带凭证或上游授权令牌已失效，请在进入本地工作台后为这些账号重新完成授权：',
  migrateVaultLockedWarning: '检测到加密凭证包未能自动解封，请进入本地工作台后手动检查并重填邮箱授权码或 AI 密钥。',
  migrateOpenLocalBtn: '立即进入本地工作台',
  migrateFallbackLegacyNote: '源服务器版本较旧，已自动切换至兼容导出通道。',
  migrateNoRemoteSources: '当前没有可用的云端或自部署工作区。请先添加一个远程工作区后再发起迁移。',
  migrateRetryHint: '请检查密码 / 验证码与网络状态后重试。',
  migrateCancelBtn: '取消迁移',
  migrateCancelling: '正在取消…',
  migrateRecheckBtn: '重新检测会话',
  migrateReauthBtn: '重新登录',
  migratePasskeyOnlyHint:
    '检测到该账号仅启用了通行密钥（Passkey），暂不支持在桌面端直接完成 Step-Up 核验。请先在网页端「账户中心 → 数据导出」下载归档包，再导入本地模式。',
  migrateEmptyStepUpError: '请输入密码或 6 位动态验证码 / 恢复码后再开始迁移。',
  migrateOmittedRemoteWarn: (count) =>
    `有 ${count} 个超大远端附件未打包进归档，进入本地工作台后可按需通过 IMAP 重新拉取。`,
  updateSectionTitle: '应用更新',
  updateCheckBtn: '检查更新',
  updateChecking: '正在检查更新…',
  updateAvailable: '发现新版本',
  updateDownloading: '正在下载更新…',
  updateReady: '更新已就绪，重启后生效',
  updateDownloadBtn: '下载更新',
  updateInstallBtn: '重启并安装',
  updateOpenReleaseBtn: '前往发布页',
  updateUpToDate: '当前已是最新版本',
  updateError: '检查或下载更新失败',
  localPortRestartHint: '修改端口后需重启本地 SQLite 引擎才能生效。',
  trayUnavailableLinux: '当前 Linux 桌面环境未检测到系统托盘支持，关闭窗口时将直接退出或保持后台。',
};

const EN: ShellMessages = {
  workspacesAria: 'Workspaces',
  switcherTitle: 'Switch Mode / Workspaces',
  switcherHint: 'Switch between cloud, local SQLite, and self-hosted instances with isolated sessions and cookies.',
  switcherActiveWorkspaces: 'Connected Workspaces',
  switcherActiveBadge: 'Active',
  switcherQuickModes: 'Quick Mode Switch',
  addSelfHostedHeading: 'Add Self-Hosted Bryfo Instance',
  addServerTitle: 'Switch Mode / Workspaces',
  addServerHint: 'Connect Bryfo Cloud, standalone local mode, or your self-hosted instance.',
  localModeRail: 'Standalone Local Mode (SQLite)',
  reloadWorkspace: 'Reload active workspace',
  desktopSettings: 'Desktop Settings',
  loadingWorkspace: 'Loading workspace…',
  close: 'Close',
  serverUrlLabel: 'Server URL (NAS / Docker Self-Hosted)',
  serverUrlPlaceholder: 'https://mail.example.com',
  checkBtn: 'Check',
  checkingBtn: 'Checking…',
  probeConnected: (siteName, mode) => `Connected: ${siteName} (${mode})`,
  probeVersion: (ver, oauthSupported) =>
    `Version ${ver} · Desktop OAuth ${oauthSupported ? 'Supported' : 'Legacy'}`,
  probeWarning: (err) => `Probe warning: ${err}`,
  displayNameLabel: 'Display Name (optional)',
  displayNamePlaceholder: 'My NAS Mail',
  addWorkspaceBtn: 'Add Workspace',
  addingBtn: 'Adding…',
  cloudCardTitle: 'Bryfo Cloud',
  cloudCardDesc: 'Connect app.bryfo.com for multi-device sync with zero local overhead.',
  connectCloudBtn: 'Connect Bryfo Cloud',
  switchCloudBtn: 'Switch to Cloud',
  connectingBtn: 'Connecting…',
  localCardTitle: 'Standalone Local Mode (SQLite)',
  localCardDesc: 'Zero Docker, PostgreSQL, or Redis. Runs privately on 127.0.0.1 with local MCP.',
  openLocalBtn: 'Open Local',
  switchLocalBtn: 'Switch to Local',
  enableLocalBtn: 'Enable Local Mode',
  startingBtn: 'Starting…',
  settingsTitle: 'Bryfo Desktop Settings',
  settingsSubtitle: 'Desktop shell automatically syncs skin, light/dark mode, and language from your active Bryfo workspace.',
  railModeLabel: 'Workspace Rail Visibility',
  railModeAuto: 'Auto when multiple (Recommended)',
  railModeAlways: 'Always show',
  reopenOnboardingBtn: 'Reopen setup guide',
  localPortLabel: 'Local Port (127.0.0.1)',
  localPortDesc: 'Default 18470 (increments on conflict) keeps local MCP URLs stable; set hibernate to 0 to disable.',
  hibernateLabel: 'Idle Hibernate (min)',
  trayHibernateLabel: 'Tray Deep Hibernation',
  trayHibernateDesc: 'Destroys page views while hidden in the tray to free RAM while keeping the local engine alive.',
  trayHibernateOff: 'Off',
  trayHibernateMinutes: (minutes) => `${minutes} min`,
  minimizeToTrayLabel: 'Minimize to system tray when closing window',
  localEngineTitle: 'Local SQLite Engine',
  engineStates: {
    stopped: 'Stopped',
    starting: 'Starting',
    running: 'Running',
    error: 'Error',
  },
  copyMcp: 'Copy MCP',
  copied: 'Copied',
  startLocal: 'Start Local',
  restart: 'Restart',
  stop: 'Stop',
  dataFolder: 'Data Folder',
  configuredWorkspaces: 'Configured Workspaces',
  remove: 'Remove',
  saveSettings: 'Save Settings',
  certTitle: (hostPort) => `Untrusted TLS Certificate (${hostPort})`,
  certDesc: (errorCode) =>
    `This self-hosted server presented a certificate that is not trusted by your operating system (${errorCode}). Only trust it if you control this server and verify the fingerprint below.`,
  certSubject: 'Subject',
  certIssuer: 'Issuer',
  certFingerprint: 'SHA-256 Fingerprint',
  cancel: 'Cancel',
  trustCert: (hostPort) => `Trust ${hostPort}`,
  kindLabels: {
    cloud: 'Cloud',
    self_hosted: 'Self-hosted',
    local: 'Local',
  },
  onboardingTitle: 'Choose how Bryfo runs',
  onboardingSubtitle: 'Switch modes or connect multiple workspaces anytime with completely isolated data and sessions.',
  onboardingBackBtn: 'Back to workspace',
  onboardingThemeToLight: 'Switch to light mode',
  onboardingThemeToDark: 'Switch to dark mode',
  onboardingLangSwitch: '中文',
  onboardingLangSwitchAria: '切换为简体中文',
  onboardingLocalTitle: 'Standalone Local Mode (SQLite)',
  onboardingLocalTag: 'local-first',
  onboardingLocalBullets: [
    'Zero Docker, PostgreSQL, or Redis required',
    '100% local SQLite persistent storage',
    'Built-in local MCP service (127.0.0.1)',
  ],
  onboardingLocalAction: 'Start Local Mode',
  onboardingLocalStarting: 'Initializing local SQLite engine…',
  onboardingCloudTitle: 'Bryfo Cloud',
  onboardingCloudTag: 'app.bryfo.com',
  onboardingCloudBullets: [
    'Real-time multi-device cloud sync',
    'Ready-to-use hosted storage & AI',
    'Zero local engine resource usage',
  ],
  onboardingCloudAction: 'Connect Bryfo Cloud',
  onboardingCloudConnecting: 'Connecting to Bryfo Cloud…',
  onboardingSelfHostedToggle: 'I have a self-hosted Bryfo instance (NAS / Docker)',
  onboardingSelfHostedAction: 'Connect Self-Hosted Instance',
  onboardingSelfHostedConnecting: 'Connecting instance…',
  onboardingShortcutPrefix: 'Press',
  onboardingShortcutSuffix: 'anytime to switch modes or manage workspaces',
  migrateEntrySwitcher: 'Migrate from Cloud / Self-Hosted…',
  migrateEntrySwitcherHint: 'Import accounts, rules, labels, and optional full offline mail archive',
  migrateEntrySettings: 'Migrate from Web',
  migrateTitle: 'Migrate Cloud / Self-Hosted to Local',
  migrateSubtitle: 'Securely import your settings and mail into local SQLite via an ephemeral encrypted channel.',
  migrateSourceLabel: 'Source Workspace',
  migrateInspecting: 'Checking source workspace session…',
  migrateLoggedInLabel: 'Connected account',
  migrateNotLoggedInTitle: 'Sign in to source workspace first',
  migrateNotLoggedInDesc: 'No active session was found in this workspace. Sign in there, then return to start migration.',
  migrateGoSignInBtn: 'Go to Source Sign-In',
  migrateScopeLabel: 'Migration Scope',
  migrateScopeConfigTitle: 'Lightweight Config Migration',
  migrateScopeConfigTag: 'Recommended',
  migrateScopeConfigDesc: 'Imports accounts, labels, rules, templates, contacts, privacy dictionary & AI preferences in seconds, then syncs full IMAP locally.',
  migrateScopeFullTitle: 'Full Offline Migration (All Mail)',
  migrateScopeFullDesc: 'Imports all configs plus the complete offline mail archive (folders, read/starred states, and label mappings).',
  migrateIncludeCredsLabel: 'Also migrate mail credentials & AI keys (ephemeral memory encryption, no re-entry)',
  migrateIncludeCredsNote: 'Credentials are sealed with an ephemeral in-memory Argon2id + AES-256-GCM key and wiped immediately after restore. No plaintext is written to disk.',
  migrateStepUpTitle: 'Security Verification (Step-Up)',
  migratePasswordLabel: 'Source Account Password',
  migratePasswordPlaceholder: 'Enter your password for the source workspace',
  migrateTotpLabel: '6-digit TOTP / Recovery Code',
  migrateTotpPlaceholder: 'e.g. 123456 or recovery code',
  migrateOidcFreshNote: 'This account has no local password or 2FA configured; the server will verify your recent OIDC sign-in.',
  migrateStartBtn: 'Start Migration',
  migrateStartingBtn: 'Preparing…',
  migrateProgressTitle: 'Migration in Progress',
  migrateProgressKeepOpen: 'Please keep this window open until migration completes.',
  migrateTransferredLabel: 'Transferred',
  migrateStages: {
    authenticating: 'Authenticating source workspace & issuing ephemeral key',
    downloading: 'Exporting & downloading encrypted migration bundle',
    starting_local: 'Starting local SQLite engine & preparing workspace',
    restoring: 'Restoring configs, encrypted credentials & mail locally',
  },
  migrateDoneTitle: 'Migration complete — local workspace is ready',
  migrateDoneScopeConfig: 'Config Only',
  migrateDoneScopeFull: 'Full Offline',
  migrateSummaryAccounts: 'Mail Accounts',
  migrateSummaryAccountsDetail: (created, updated) => `${created} created · ${updated} merged`,
  migrateSummaryCreds: 'Credentials Restored',
  migrateSummaryConfigs: 'Restored Configs',
  migrateSummaryConfigsLabels: 'Labels',
  migrateSummaryConfigsRules: 'Rules',
  migrateSummaryConfigsTemplates: 'Templates',
  migrateSummaryConfigsContacts: 'Contacts',
  migrateSummaryMessages: 'Mail Archive',
  migrateSummaryMessagesImported: 'Imported',
  migrateSummaryMessagesSkipped: 'Skipped',
  migrateSummaryMessagesFailed: 'Failed',
  migrateSummaryConfigOnlyNote: 'Messages were skipped in lightweight mode. Full mail will sync over IMAP once you open local mode.',
  migrateSummaryExtras: 'Other Preferences',
  migrateSummaryExtrasDetail: (trusted, screener, unsub, notes) =>
    `Trusted ${trusted} · Screener ${screener} · Unsubscribed ${unsub} · Notes ${notes}`,
  migrateSummaryPrivacyRestored: 'Privacy rules restored',
  migrateSummaryAiRestored: 'AI preferences restored',
  migrateSummaryAiKeyRestored: 'AI key restored',
  migrateSummaryAliasKeyRestored: 'Alias key restored',
  migrateAuthRequiredTitle: 'Manual re-authorization required',
  migrateAuthRequiredDesc: 'Credentials were not included or tokens expired. Re-authorize these accounts after opening local mode:',
  migrateVaultLockedWarning: 'The encrypted credential vault could not be unlocked automatically. Please re-enter mail passwords or AI keys in local settings.',
  migrateOpenLocalBtn: 'Open Local Workspace Now',
  migrateFallbackLegacyNote: 'Source server is older; automatically fell back to compatible export mode.',
  migrateNoRemoteSources: 'No cloud or self-hosted workspaces available. Add a remote workspace before migrating.',
  migrateRetryHint: 'Verify your password / code and network connection, then try again.',
  migrateCancelBtn: 'Cancel Migration',
  migrateCancelling: 'Cancelling…',
  migrateRecheckBtn: 'Re-check session',
  migrateReauthBtn: 'Sign in again',
  migratePasskeyOnlyHint:
    'This account only uses passkeys, so desktop Step-Up cannot run directly. Export your archive from Web Account Center → Data, then import it into Local Mode.',
  migrateEmptyStepUpError: 'Please enter your password or 6-digit TOTP / recovery code before starting.',
  migrateOmittedRemoteWarn: (count) =>
    `${count} oversized remote attachment${count === 1 ? ' was' : 's were'} omitted from the archive. You can re-fetch them over IMAP after opening Local Mode.`,
  updateSectionTitle: 'App Updates',
  updateCheckBtn: 'Check for updates',
  updateChecking: 'Checking for updates…',
  updateAvailable: 'Update available',
  updateDownloading: 'Downloading update…',
  updateReady: 'Update ready to install',
  updateDownloadBtn: 'Download update',
  updateInstallBtn: 'Restart & install',
  updateOpenReleaseBtn: 'Open release page',
  updateUpToDate: 'You are up to date',
  updateError: 'Failed to check or download update',
  localPortRestartHint: 'Restart the local SQLite engine after changing the port to apply it.',
  trayUnavailableLinux: 'No system tray host detected on this Linux desktop; closing the window may exit directly.',
};

export function getShellMessages(lang: ShellLang): ShellMessages {
  return lang === 'zh-CN' ? ZH : EN;
}
