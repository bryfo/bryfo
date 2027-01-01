import 'app_strings.dart';

/// Simplified Chinese (`zh-CN`) localization table for Bryfo.
final class AppStringsZh extends AppStrings {
  const AppStringsZh();

  @override
  String get langCode => 'zh';

  @override
  bool get isZh => true;

  @override
  String translateErrorCode(String? code, String fallback) {
    final normalized = code?.trim().toUpperCase();
    return switch (normalized) {
      'INSUFFICIENT_CREDITS' => 'AI 额度不足，请前往充值或配置个人 BYOK 密钥。',
      'STORAGE_QUOTA_EXCEEDED' => '存储空间已满，请清理附件或升级订阅套餐。',
      'BYOK_SSRF_BLOCKED' => 'BYOK 接口地址被安全策略拦截（仅允许公网可达地址）。',
      'EMAIL_NOT_VERIFIED' => '邮箱尚未验证，请先完成 6 位验证码校验。',
      'STEP_UP_REQUIRED' => '此敏感操作需要再次验证身份（Step-Up）。',
      'STEP_UP_REAUTH_REQUIRED' => '登录会话已超出安全时效，请重新登录后再试。',
      'RATE_LIMITED' => '操作过于频繁，请稍后再试。',
      'TURNSTILE_FAILED' => '人机验证未通过，请重试。',
      'PASSKEY_NOT_FOUND' => '未找到对应的通行密钥，可能已被移除。',
      'PASSKEY_OWNERSHIP_MISMATCH' => '此通行密钥不属于当前账号。',
      'EMERGENCY_READ_ONLY' => '系统当前处于紧急只读保护模式，暂不可写入。',
      'OUTBOUND_SMTP_PAUSED' => '站点已临时暂停外发邮件，请稍后再试。',
      'AI_DISABLED' => '站点已临时停用 AI 功能。',
      'MCP_DISABLED' => '站点已临时停用 MCP 服务。',
      'INVITE_AND_OIDC_REGISTER_PAUSED' => '站点已临时暂停新用户注册。',
      'PRORATION_STATE_CHANGED' => '订阅状态已变化，请刷新页面后重新确认。',
      'API_KEY_REQUIRED_ON_ORIGIN_CHANGE' => '修改上游接口地址时必须重新输入 API Key。',
      'INVALID_CREDENTIALS' => '邮箱或密码错误。',
      'INVALID_TOTP_CODE' => '动态验证码无效或已过期，请重试。',
      'NETWORK_ERROR' => '网络连接异常，请检查网络或服务地址。',
      'UNAUTHORIZED' => '登录状态已失效，请重新登录。',
      'FORBIDDEN' => '没有权限执行此操作。',
      'NOT_FOUND' => '请求的资源不存在。',
      _ => fallback.trim().isNotEmpty ? fallback : unknownError,
    };
  }

  // Common actions
  @override
  String get appName => 'Bryfo';
  @override
  String get save => '保存';
  @override
  String get cancel => '取消';
  @override
  String get delete => '删除';
  @override
  String get confirm => '确认';
  @override
  String get retry => '重试';
  @override
  String get close => '关闭';
  @override
  String get copy => '复制';
  @override
  String get copied => '已复制';
  @override
  String get search => '搜索';
  @override
  String get loading => '加载中…';
  @override
  String get refresh => '刷新';
  @override
  String get openInBrowser => '在浏览器中打开';
  @override
  String get more => '更多';
  @override
  String get back => '返回';
  @override
  String get edit => '编辑';
  @override
  String get create => '创建';
  @override
  String get enabled => '已启用';
  @override
  String get disabled => '已停用';
  @override
  String get done => '完成';
  @override
  String get next => '下一步';
  @override
  String get skip => '跳过';
  @override
  String get reset => '重置';
  @override
  String get apply => '应用';
  @override
  String get add => '添加';
  @override
  String get remove => '移除';
  @override
  String get clear => '清空';
  @override
  String get selectAll => '全选';
  @override
  String get errorTitle => '出错了';
  @override
  String get noResults => '未找到匹配结果';
  @override
  String get unknownError => '发生未知错误，请稍后重试。';
  @override
  String get copyCode => '复制代码';
  @override
  String get codeCopied => '代码已复制';
  @override
  String otpCopiedToast(String code) => '已复制验证码 $code';
  @override
  String otpCopyAria(String code) => '复制验证码 $code';

  // Onboarding & Workspaces
  @override
  String get onboardingTitle => '选择工作区模式';
  @override
  String get onboardingSubtitle => '你可以随时在设置或侧边栏切换或添加多个工作区。';
  @override
  String get workspaceLocalTitle => '本地独立工作区';
  @override
  String get workspaceLocalDesc => '内置零依赖 SQLite 引擎，邮件与索引仅保留在本机设备。';
  @override
  String get workspaceCloudTitle => 'Bryfo 云端工作区';
  @override
  String get workspaceCloudDesc => '多端实时同步、云端语义搜索、订阅额度与团队协作。';
  @override
  String get workspaceSelfHostedTitle => '自托管服务器';
  @override
  String get workspaceSelfHostedDesc => '连接你自己的 Bryfo 实例地址，数据完全由你掌控。';
  @override
  String get workspaceSwitcher => '切换工作区';
  @override
  String get workspaceAdd => '添加工作区';
  @override
  String get workspaceRemove => '移除工作区';
  @override
  String get workspaceServerUrl => '服务器地址';
  @override
  String get workspaceServerUrlHint => 'https://mail.example.com';
  @override
  String get workspaceProbe => '检测连接';
  @override
  String get workspaceProbing => '正在检测…';
  @override
  String get workspaceProbeOk => '连接正常';
  @override
  String get workspaceProbeFailed => '无法连接到服务器';
  @override
  String get workspaceName => '工作区名称';
  @override
  String get workspaceActive => '当前';
  @override
  String get workspaceSwitchConfirm => '切换工作区';
  @override
  String get certTrustTitle => '信任此服务器证书？';
  @override
  String get certTrustBody => '该自托管实例使用自签名或未被系统信任的 TLS 证书，请核对指纹后再继续。';
  @override
  String get certFingerprintLabel => 'SHA-256 指纹';
  @override
  String get certTrustAction => '信任并继续';
  @override
  String get certRejectAction => '取消连接';
  @override
  String get engineStarting => '正在启动本地引擎…';
  @override
  String get engineReady => '本地引擎已就绪';
  @override
  String get engineError => '本地引擎启动失败';
  @override
  String get engineHibernating => '本地引擎已休眠';
  @override
  String get engineRestart => '重启本地引擎';

  // Auth & Security
  @override
  String get loginTitle => '登录 Bryfo';
  @override
  String get loginSubtitle => '高密度、隐私优先的多邮箱智能工作台';
  @override
  String get registerTitle => '创建账号';
  @override
  String get registerSubtitle => '注册后即可接入多个 IMAP/SMTP 邮箱';
  @override
  String get emailLabel => '邮箱地址';
  @override
  String get emailPlaceholder => 'you@example.com';
  @override
  String get passwordLabel => '密码';
  @override
  String get passwordPlaceholder => '输入密码';
  @override
  String get confirmPasswordLabel => '确认密码';
  @override
  String get inviteCodeLabel => '邀请码';
  @override
  String get verificationCodeLabel => '邮箱验证码';
  @override
  String get sendVerificationCode => '发送验证码';
  @override
  String get signIn => '登录';
  @override
  String get signUp => '注册';
  @override
  String get signInWithOidc => '使用 SSO / OIDC 登录';
  @override
  String get signInWithPasskey => '使用通行密钥登录';
  @override
  String get totpTitle => '双重验证 (2FA)';
  @override
  String get totpSubtitle => '请输入验证器应用生成的 6 位动态码';
  @override
  String get totpCodeLabel => '6 位动态码';
  @override
  String get totpVerify => '验证';
  @override
  String get totpUseRecoveryCode => '改用恢复码';
  @override
  String get totpUseAppCode => '改用验证器动态码';
  @override
  String get recoveryCodesTitle => '恢复码';
  @override
  String get recoveryCodesSubtitle => '请将恢复码保存在安全位置，每个恢复码仅可使用一次。';
  @override
  String get recoveryCodesRegenerate => '重新生成恢复码';
  @override
  String get recoveryCodeLabel => '恢复码';
  @override
  String get passkeysTitle => '通行密钥 (Passkeys)';
  @override
  String get passkeysAdd => '添加通行密钥';
  @override
  String get passkeysEmpty => '暂未绑定通行密钥';
  @override
  String get passkeyCloneWarning => '检测到该通行密钥计数器异常，请核查设备安全。';
  @override
  String get stepUpTitle => '安全验证 (Step-Up)';
  @override
  String get stepUpSubtitle => '执行此敏感操作前，请先确认你的身份。';
  @override
  String get stepUpPasswordHint => '输入当前账号密码';
  @override
  String get stepUpTotpHint => '输入 6 位动态码或恢复码';
  @override
  String get stepUpOidcNote => '当前账号通过 OIDC 登录，若验证过期请在浏览器中重新登录后再试。';
  @override
  String get stepUpVerify => '验证并继续';
  @override
  String get stepUpFailed => '身份验证未通过，请重试。';
  @override
  String get activeSessionsTitle => '活跃会话与设备';
  @override
  String get activeSessionsRevoke => '踢下线';
  @override
  String get activeSessionsRevokeOthers => '退出其他所有设备';
  @override
  String get activeSessionsCurrent => '当前设备';
  @override
  String get logout => '退出登录';
  @override
  String get logoutConfirm => '确定要退出当前工作区账号吗？';
  @override
  String get deleteAccountTitle => '注销账号';
  @override
  String get deleteAccountSubtitle => '此操作不可撤销，请仔细阅读并勾选以下两项影响说明。';
  @override
  String get deleteAccountCloudCheck => '我知晓云端/服务器上的账号、邮箱配置、AI 对话与历史索引将被永久删除。';
  @override
  String get deleteAccountLocalCheck => '我知晓本机客户端缓存与本地数据库（如使用本地工作区）也将一并清除。';
  @override
  String get deleteAccountConfirm => '确认永久注销';
  @override
  String get deleteAccountPhraseHint => '输入 DELETE 以确认';
  @override
  String get emailNotVerifiedBanner => '你的邮箱尚未验证，部分功能已受限。';
  @override
  String get resendVerificationEmail => '重新发送验证邮件';

  // Mail Navigation & Folders
  @override
  String get folderInbox => '收件箱';
  @override
  String get folderPrimary => '主要';
  @override
  String get folderUpdates => '动态';
  @override
  String get folderNewsletters => '订阅通讯';
  @override
  String get folderPromotions => '推广';
  @override
  String get folderSocial => '社交';
  @override
  String get folderStarred => '已加星标';
  @override
  String get folderDrafts => '草稿箱';
  @override
  String get folderScheduled => '定时发送';
  @override
  String get folderSnoozed => '已延后';
  @override
  String get folderAwaitingReply => '等待回复';
  @override
  String get folderScreener => '筛选器';
  @override
  String get folderFeed => '阅读流';
  @override
  String get folderBriefs => 'AI 简报';
  @override
  String get folderSent => '已发送';
  @override
  String get folderArchive => '归档';
  @override
  String get folderSpam => '垃圾邮件';
  @override
  String get folderTrash => '废纸篓';
  @override
  String get sectionCustomFolders => '自定义文件夹';
  @override
  String get sectionLabels => '标签';
  @override
  String get sectionAccounts => '邮箱账号';
  @override
  String get allAccounts => '全部账号';
  @override
  String get addMailAccount => '添加邮箱账号';
  @override
  String get manageLabels => '管理标签';
  @override
  String get manageFolders => '管理文件夹';

  // Thread List & Thread View
  @override
  String get searchPlaceholder => '搜索邮件…';
  @override
  String get semanticSearch => '语义搜索';
  @override
  String get filterUnread => '未读';
  @override
  String get filterStarred => '星标';
  @override
  String get filterHasAttachments => '有附件';
  @override
  String get emptyFolderTitle => '这里很干净';
  @override
  String get emptyFolderSubtitle => '当前视图下没有符合条件的邮件会话。';
  @override
  String get archive => '归档';
  @override
  String get unarchive => '移回收件箱';
  @override
  String get markRead => '标为已读';
  @override
  String get markUnread => '标为未读';
  @override
  String get star => '加星标';
  @override
  String get unstar => '取消星标';
  @override
  String get moveToTrash => '移至废纸篓';
  @override
  String get deleteForever => '彻底删除';
  @override
  String get markSpam => '标记为垃圾邮件';
  @override
  String get notSpam => '非垃圾邮件';
  @override
  String get snooze => '延后';
  @override
  String get snoozeLaterToday => '今天晚些时候';
  @override
  String get snoozeTomorrow => '明天上午';
  @override
  String get snoozeThisWeekend => '本周末';
  @override
  String get snoozeNextWeek => '下周一';
  @override
  String get snoozeCustom => '自定义时间…';
  @override
  String get clearSnooze => '取消延后';
  @override
  String get followUp => '提醒跟进';
  @override
  String get followUp2Days => '2 天后无回复提醒';
  @override
  String get followUp3Days => '3 天后无回复提醒';
  @override
  String get followUp1Week => '1 周后无回复提醒';
  @override
  String get unsubscribe => '退订';
  @override
  String get unsubscribeConfirm => '确定要向该发件人发送一键退订请求吗？';
  @override
  String get unsubscribed => '已发送退订请求';
  @override
  String get showRemoteImages => '显示远程图片';
  @override
  String get trustSender => '信任此发件人';
  @override
  String get trackingPixelBlocked => '已拦截追踪像素';
  @override
  String trackingPixelCount(int count) => '已拦截 $count 个追踪像素';
  @override
  String get expandAllMessages => '展开全部';
  @override
  String get collapseOlderMessages => '折叠较早消息';
  @override
  String earlierMessagesCount(int count) => '已折叠 $count 封较早消息';
  @override
  String get viewRawSource => '查看邮件源码';
  @override
  String get printThread => '打印会话';
  @override
  String get reply => '回复';
  @override
  String get replyAll => '回复全部';
  @override
  String get forward => '转发';
  @override
  String get icsAccept => '接受';
  @override
  String get icsTentative => '待定';
  @override
  String get icsDecline => '拒绝';
  @override
  String get icsEventTitle => '日历邀请';
  @override
  String get notesTitle => '私人备注';
  @override
  String get notesPlaceholder => '添加仅自己可见的会话备注…';
  @override
  String get notesSave => '保存备注';
  @override
  String get attachmentsTitle => '附件';
  @override
  String get attachmentDownload => '下载';
  @override
  String get attachmentPreview => '预览';
  @override
  String get attachmentRemoteHint => '按需从 IMAP 拉取';
  @override
  String get viewModeNative => '原生阅读';
  @override
  String get viewModeOriginalHtml => '原始 HTML';
  @override
  String get threadArchivedUndo => '已归档会话';
  @override
  String get threadTrashedUndo => '已移至废纸篓';
  @override
  String get threadSpamUndo => '已标为垃圾邮件';
  @override
  String get undo => '撤销';
  @override
  String get selectThreadHint => '选择一封邮件开始阅读';
  @override
  String get signatureValid => '验签通过';
  @override
  String get signatureInvalid => '验签失败';
  @override
  String get awaitingReplyBadge => '待回';
  @override
  String get overdueBadge => '逾期未回';
  @override
  String get snoozedBadge => '已延后';
  @override
  String get scheduledBadge => '已排期';

  // Compose & Drafts
  @override
  String get composeTitle => '撰写邮件';
  @override
  String get composeNew => '写信';
  @override
  String get toLabel => '收件人';
  @override
  String get ccLabel => '抄送';
  @override
  String get bccLabel => '密送';
  @override
  String get fromLabel => '发件人';
  @override
  String get subjectLabel => '主题';
  @override
  String get subjectPlaceholder => '输入邮件主题';
  @override
  String get bodyPlaceholder => '输入正文内容…';
  @override
  String get send => '发送';
  @override
  String get sending => '正在发送…';
  @override
  String get sentSuccess => '邮件已发送';
  @override
  String get undoSendToast => '邮件已加入发送队列';
  @override
  String get scheduleSend => '定时发送';
  @override
  String get saveDraft => '存草稿';
  @override
  String get draftSaved => '草稿已保存';
  @override
  String get discardDraft => '丢弃草稿';
  @override
  String get discardDraftConfirm => '确定丢弃当前未发送的草稿吗？';
  @override
  String get templatesLabel => '模板';
  @override
  String get privacyAliasLabel => '隐私别名';
  @override
  String get attachFile => '添加附件';
  @override
  String get aiComposeAssist => 'AI 写作助手';
  @override
  String get aiDraftPolish => '润色';
  @override
  String get aiDraftShorter => '精简';
  @override
  String get aiDraftFormal => '更正式';
  @override
  String get invalidEmailAddress => '邮箱格式无效';
  @override
  String get addRecipientHint => '输入邮箱地址，回车确认';
  @override
  String get recipientsRequired => '请至少添加一位收件人';

  // AI Assistant, Feed, Digests, Screener, Subscriptions, MCP Approval
  @override
  String get aiAssistantTitle => 'AI 邮件助手';
  @override
  String get aiInputPlaceholder => '向 AI 提问、总结或检索邮件…';
  @override
  String get aiSummarizeThread => '总结当前会话';
  @override
  String get aiAskAnything => '询问关于邮箱的任何问题';
  @override
  String get aiPrivacyActive => '双向隐私脱敏已开启';
  @override
  String get aiByokActive => '个人 BYOK 模式';
  @override
  String get aiStopGenerating => '停止生成';
  @override
  String get aiClearConversation => '清空对话';
  @override
  String get feedTitle => '订阅阅读流';
  @override
  String get feedEmpty => '暂无新的订阅内容';
  @override
  String get feedMarkAllRead => '全部标为已读';
  @override
  String get digestsTitle => 'AI 简报';
  @override
  String get digestsEmpty => '暂无已生成的 AI 简报';
  @override
  String get digestsGenerate => '立即生成简报';
  @override
  String get screenerTitle => '发件人筛选器';
  @override
  String get screenerEmpty => '没有待审核的新发件人';
  @override
  String get screenerApprove => '放行到收件箱';
  @override
  String get screenerBlock => '拦截';
  @override
  String get screenerMoveToFeed => '归入阅读流';
  @override
  String get subscriptionsTitle => '订阅管理';
  @override
  String get subscriptionsEmpty => '暂未识别到邮件订阅';
  @override
  String get subscriptionsUnsubscribe => '一键退订';
  @override
  String get mcpApprovalTitle => 'MCP 操作审批';
  @override
  String get mcpApprovalSubtitle => '外部 AI 客户端请求执行以下邮件写入操作，请核对内容后决定。';
  @override
  String get mcpApprove => '批准执行';
  @override
  String get mcpReject => '拒绝';
  @override
  String get mcpPendingEmpty => '当前没有待审批的 MCP 操作';
  @override
  String get mcpPrivacyFilterLabel => '启用隐私脱敏过滤';
  @override
  String get mcpTokenCreated => 'MCP 令牌已创建，请立即保存（仅显示一次）。';

  // Settings
  @override
  String get settingsTitle => '设置';
  @override
  String get settingsTabGeneral => '常规';
  @override
  String get settingsTabAccounts => '邮箱账号';
  @override
  String get settingsTabAi => 'AI 配置';
  @override
  String get settingsTabRules => '规则与筛选';
  @override
  String get settingsTabTemplates => '邮件模板';
  @override
  String get settingsTabSecurity => '账号与安全';
  @override
  String get settingsTabMcp => 'MCP 接入';
  @override
  String get settingsTabPrivacy => '个人隐私';
  @override
  String get settingsTabClient => '客户端';
  @override
  String get settingsAppearance => '外观与主题';
  @override
  String get themeModeLabel => '明暗模式';
  @override
  String get themeLight => '浅色';
  @override
  String get themeDark => '深色';
  @override
  String get themeSystem => '跟随系统';
  @override
  String get skinLabel => '界面皮肤';
  @override
  String get skinContrast => '高对比';
  @override
  String get skinStandard => '标准';
  @override
  String get skinGlass => '毛玻璃';
  @override
  String get skinMouve => '柔紫';
  @override
  String get skinBrutalism => '粗野';
  @override
  String get languageLabel => '界面语言';
  @override
  String get languageZh => '简体中文';
  @override
  String get languageEn => 'English';
  @override
  String get privacyRulesTitle => '全局脱敏规则';
  @override
  String get privacyOverlayTitle => '个人自定义规则';
  @override
  String get privacyExportData => '导出数据 (GDPR)';
  @override
  String get privacyImportData => '导入数据';
  @override
  String get clientTrayHibernation => '最小化到托盘时休眠本地引擎';
  @override
  String get clientTrayHibernationDesc => '空闲时释放内存占用，恢复窗口时自动唤醒。';
  @override
  String get clientLocalPort => '本地服务端口';
  @override
  String get clientMcpEndpoint => '本地 MCP 地址';
  @override
  String get clientMcpCopyConfig => '复制 MCP 配置';
  @override
  String get clientDataFolder => '数据存储目录';
  @override
  String get clientOpenDataFolder => '打开目录';
  @override
  String get clientBackgroundSync => '后台静默同步';
  @override
  String get clientBackgroundSyncDesc => '定期拉取新邮件并推送系统通知。';
  @override
  String get clientCheckUpdates => '检查更新';
  @override
  String get clientUpToDate => '已是最新版本';
  @override
  String get openAdminInBrowser => '在浏览器中打开管理后台';
  @override
  String get openBillingInBrowser => '在浏览器中管理账单与订阅';
  @override
  String get clientVersionLabel => '客户端版本';

  // Migration Wizard
  @override
  String get migrationTitle => '工作区迁移向导';
  @override
  String get migrationSubtitle => '在本地工作区、自托管服务器与云端之间安全迁移配置与邮件。';
  @override
  String get migrationModeLabel => '迁移范围';
  @override
  String get migrationModeConfigOnly => '仅迁移配置';
  @override
  String get migrationModeConfigOnlyDesc => '迁移邮箱账号、标签、规则、模板与偏好设置。';
  @override
  String get migrationModeFull => '完整迁移';
  @override
  String get migrationModeFullDesc => '包含全部配置及历史邮件索引（耗时较长）。';
  @override
  String get migrationVaultPassword => '凭证加密口令';
  @override
  String get migrationVaultHint => '用于保护导出的 IMAP/SMTP 凭证';
  @override
  String get migrationStart => '开始迁移';
  @override
  String get migrationStageExport => '正在导出源工作区…';
  @override
  String get migrationStageTransfer => '正在传输数据包…';
  @override
  String get migrationStageImport => '正在导入目标工作区…';
  @override
  String get migrationStageVerify => '正在校验完整性…';
  @override
  String get migrationSummaryTitle => '迁移摘要';
  @override
  String migrationSummaryCounts(int accounts, int threads, int labels) =>
      '已迁移 $accounts 个账号、$threads 个会话、$labels 个标签';
  @override
  String get migrationAuthRequiredTitle => '以下账号需要重新授权';
  @override
  String get migrationAuthRequiredDesc => '出于安全策略，OAuth 或失效凭证需在目标端重新登录验证。';
  @override
  String get migrationReauthAction => '重新授权';
  @override
  String get migrationComplete => '迁移已完成';

  // Design Systems (Liquid Glass / MIUIX / MD3E)
  @override
  String get designSystemTitle => '设计体系';
  @override
  String get designSystemSubtitle => '随时切换整套界面形态与交互手感，无需重启';
  @override
  String get designLiquidGlass => '液态玻璃';
  @override
  String get designLiquidGlassDesc => '克制通透 · 悬浮光学折射';
  @override
  String get designMiuix => 'MIUIX';
  @override
  String get designMiuixDesc => 'HyperOS · 超椭圆分层与阻尼手感';
  @override
  String get designMd3e => 'MD3E';
  @override
  String get designMd3eDesc => 'Android 16 · 表现力色调与形变弹簧';
  @override
  String get liquidGlassModeTitle => '液态玻璃质感';
  @override
  String get liquidGlassModeFrosted => '柔雾';
  @override
  String get liquidGlassModeHybrid => '混合';
  @override
  String get liquidGlassModeLiquid => '澄澈';

  // Mobile Bottom Navigation & Quick Filters
  @override
  String get navShortInbox => '收件箱';
  @override
  String get navShortBrief => '简报';
  @override
  String get navShortFeed => '阅读流';
  @override
  String get navShortSettings => '设置';
  @override
  String get navShortScreener => '筛选';
  @override
  String get filterAll => '全部';
  @override
  String get filterNeedsReply => '待回复';
  @override
  String get moreFolders => '更多文件夹';
  @override
  String get mailActions => '邮件操作';
  @override
  String get quickReplyHint => '快速回复…';

  // Progressive Disclosure & Simplified Onboarding
  @override
  String get advancedEngineTitle => '高级与本地引擎';
  @override
  String get advancedEngineSubtitle => '本地端口、托盘休眠、证书指纹与同步诊断';
  @override
  String get onboardingHeroTitle => '欢迎使用 Bryfo';
  @override
  String get onboardingHeroSubtitle => '纯净专注的多邮箱与 AI 邮件客户端';
  @override
  String get onboardingLocalDesc => '邮件保存在本机，打开即用、离线随时可查';
  @override
  String get onboardingCloudDesc => '跨设备云端同步，随时随地接续处理邮件';
  @override
  String get onboardingSelfHostedDesc => '连接你自己部署的 Bryfo 服务器';
  @override
  String get onboardingDesignHint => '先挑一套顺眼的界面风格，之后随时可在设置切换';
}
