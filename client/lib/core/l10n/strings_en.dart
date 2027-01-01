import 'app_strings.dart';

/// English (`en`) localization table for Bryfo.
final class AppStringsEn extends AppStrings {
  const AppStringsEn();

  @override
  String get langCode => 'en';

  @override
  bool get isZh => false;

  @override
  String translateErrorCode(String? code, String fallback) {
    final normalized = code?.trim().toUpperCase();
    return switch (normalized) {
      'INSUFFICIENT_CREDITS' =>
        'Insufficient AI credits. Top up or configure a personal BYOK key.',
      'STORAGE_QUOTA_EXCEEDED' =>
        'Storage quota exceeded. Clean up attachments or upgrade your plan.',
      'BYOK_SSRF_BLOCKED' =>
        'BYOK endpoint was blocked by security policy (public hosts only).',
      'EMAIL_NOT_VERIFIED' =>
        'Email address is not verified yet. Complete the 6-digit code check.',
      'STEP_UP_REQUIRED' =>
        'This sensitive action requires Step-Up identity verification.',
      'STEP_UP_REAUTH_REQUIRED' =>
        'Your sign-in session is too old for this action. Sign in again to continue.',
      'RATE_LIMITED' => 'Too many requests. Please wait a moment and try again.',
      'TURNSTILE_FAILED' => 'Human verification failed. Please retry.',
      'PASSKEY_NOT_FOUND' =>
        'Passkey not found. It may have been removed on another device.',
      'PASSKEY_OWNERSHIP_MISMATCH' =>
        'This passkey does not belong to the current account.',
      'EMERGENCY_READ_ONLY' =>
        'System is in emergency read-only mode. Writes are temporarily paused.',
      'OUTBOUND_SMTP_PAUSED' =>
        'Outbound SMTP sending is temporarily paused by the administrator.',
      'AI_DISABLED' => 'AI features are temporarily disabled on this instance.',
      'MCP_DISABLED' => 'MCP service is temporarily disabled on this instance.',
      'INVITE_AND_OIDC_REGISTER_PAUSED' =>
        'New user registration is temporarily paused.',
      'PRORATION_STATE_CHANGED' =>
        'Subscription state changed. Refresh and review your proration preview.',
      'API_KEY_REQUIRED_ON_ORIGIN_CHANGE' =>
        'You must re-enter the API key when changing the upstream origin.',
      'INVALID_CREDENTIALS' => 'Incorrect email address or password.',
      'INVALID_TOTP_CODE' => 'Invalid or expired 6-digit authenticator code.',
      'NETWORK_ERROR' =>
        'Network error. Check your connection and server address.',
      'UNAUTHORIZED' => 'Your session has expired. Please sign in again.',
      'FORBIDDEN' => 'You do not have permission to perform this action.',
      'NOT_FOUND' => 'The requested resource was not found.',
      _ => fallback.trim().isNotEmpty ? fallback : unknownError,
    };
  }

  // Common actions
  @override
  String get appName => 'Bryfo';
  @override
  String get save => 'Save';
  @override
  String get cancel => 'Cancel';
  @override
  String get delete => 'Delete';
  @override
  String get confirm => 'Confirm';
  @override
  String get retry => 'Retry';
  @override
  String get close => 'Close';
  @override
  String get copy => 'Copy';
  @override
  String get copied => 'Copied';
  @override
  String get search => 'Search';
  @override
  String get loading => 'Loading…';
  @override
  String get refresh => 'Refresh';
  @override
  String get openInBrowser => 'Open in browser';
  @override
  String get more => 'More';
  @override
  String get back => 'Back';
  @override
  String get edit => 'Edit';
  @override
  String get create => 'Create';
  @override
  String get enabled => 'Enabled';
  @override
  String get disabled => 'Disabled';
  @override
  String get done => 'Done';
  @override
  String get next => 'Next';
  @override
  String get skip => 'Skip';
  @override
  String get reset => 'Reset';
  @override
  String get apply => 'Apply';
  @override
  String get add => 'Add';
  @override
  String get remove => 'Remove';
  @override
  String get clear => 'Clear';
  @override
  String get selectAll => 'Select all';
  @override
  String get errorTitle => 'Something went wrong';
  @override
  String get noResults => 'No matching results';
  @override
  String get unknownError => 'An unexpected error occurred. Please try again.';
  @override
  String get copyCode => 'Copy code';
  @override
  String get codeCopied => 'Code copied';
  @override
  String otpCopiedToast(String code) => 'Copied code $code';
  @override
  String otpCopyAria(String code) => 'Copy verification code $code';

  // Onboarding & Workspaces
  @override
  String get onboardingTitle => 'Choose a workspace';
  @override
  String get onboardingSubtitle =>
      'You can switch between or add multiple workspaces anytime.';
  @override
  String get workspaceLocalTitle => 'Local workspace';
  @override
  String get workspaceLocalDesc =>
      'Embedded zero-Redis SQLite engine. Mail and indexes stay on this device.';
  @override
  String get workspaceCloudTitle => 'Bryfo Cloud';
  @override
  String get workspaceCloudDesc =>
      'Realtime sync, semantic search, subscription quotas, and web access.';
  @override
  String get workspaceSelfHostedTitle => 'Self-hosted server';
  @override
  String get workspaceSelfHostedDesc =>
      'Connect to your own Bryfo instance and keep full control of your data.';
  @override
  String get workspaceSwitcher => 'Switch workspace';
  @override
  String get workspaceAdd => 'Add workspace';
  @override
  String get workspaceRemove => 'Remove workspace';
  @override
  String get workspaceServerUrl => 'Server URL';
  @override
  String get workspaceServerUrlHint => 'https://mail.example.com';
  @override
  String get workspaceProbe => 'Test connection';
  @override
  String get workspaceProbing => 'Testing…';
  @override
  String get workspaceProbeOk => 'Connection successful';
  @override
  String get workspaceProbeFailed => 'Could not reach server';
  @override
  String get workspaceName => 'Workspace name';
  @override
  String get workspaceActive => 'Active';
  @override
  String get workspaceSwitchConfirm => 'Switch workspace';
  @override
  String get certTrustTitle => 'Trust this server certificate?';
  @override
  String get certTrustBody =>
      'This self-hosted instance presented a self-signed or untrusted TLS certificate. Verify the fingerprint before continuing.';
  @override
  String get certFingerprintLabel => 'SHA-256 fingerprint';
  @override
  String get certTrustAction => 'Trust & continue';
  @override
  String get certRejectAction => 'Cancel';
  @override
  String get engineStarting => 'Starting local engine…';
  @override
  String get engineReady => 'Local engine ready';
  @override
  String get engineError => 'Local engine failed to start';
  @override
  String get engineHibernating => 'Local engine hibernating';
  @override
  String get engineRestart => 'Restart local engine';

  // Auth & Security
  @override
  String get loginTitle => 'Sign in to Bryfo';
  @override
  String get loginSubtitle =>
      'High-density, privacy-first multi-mailbox AI workspace';
  @override
  String get registerTitle => 'Create account';
  @override
  String get registerSubtitle =>
      'Register to connect multiple IMAP/SMTP mailboxes';
  @override
  String get emailLabel => 'Email address';
  @override
  String get emailPlaceholder => 'you@example.com';
  @override
  String get passwordLabel => 'Password';
  @override
  String get passwordPlaceholder => 'Enter password';
  @override
  String get confirmPasswordLabel => 'Confirm password';
  @override
  String get inviteCodeLabel => 'Invite code';
  @override
  String get verificationCodeLabel => 'Verification code';
  @override
  String get sendVerificationCode => 'Send code';
  @override
  String get signIn => 'Sign in';
  @override
  String get signUp => 'Sign up';
  @override
  String get signInWithOidc => 'Continue with SSO / OIDC';
  @override
  String get signInWithPasskey => 'Sign in with passkey';
  @override
  String get totpTitle => 'Two-factor authentication';
  @override
  String get totpSubtitle =>
      'Enter the 6-digit code from your authenticator app';
  @override
  String get totpCodeLabel => '6-digit code';
  @override
  String get totpVerify => 'Verify';
  @override
  String get totpUseRecoveryCode => 'Use a recovery code instead';
  @override
  String get totpUseAppCode => 'Use authenticator code instead';
  @override
  String get recoveryCodesTitle => 'Recovery codes';
  @override
  String get recoveryCodesSubtitle =>
      'Store these safely. Each recovery code can only be used once.';
  @override
  String get recoveryCodesRegenerate => 'Regenerate recovery codes';
  @override
  String get recoveryCodeLabel => 'Recovery code';
  @override
  String get passkeysTitle => 'Passkeys';
  @override
  String get passkeysAdd => 'Add passkey';
  @override
  String get passkeysEmpty => 'No passkeys registered yet';
  @override
  String get passkeyCloneWarning =>
      'Authenticator sign-count regression detected. Please review device security.';
  @override
  String get stepUpTitle => 'Security verification';
  @override
  String get stepUpSubtitle =>
      'Confirm your identity before performing this sensitive action.';
  @override
  String get stepUpPasswordHint => 'Enter your account password';
  @override
  String get stepUpTotpHint => 'Enter a 6-digit code or recovery code';
  @override
  String get stepUpOidcNote =>
      'This account uses OIDC sign-in. If your login is stale, re-authenticate in the browser first.';
  @override
  String get stepUpVerify => 'Verify & continue';
  @override
  String get stepUpFailed => 'Verification failed. Please try again.';
  @override
  String get activeSessionsTitle => 'Active sessions & devices';
  @override
  String get activeSessionsRevoke => 'Revoke';
  @override
  String get activeSessionsRevokeOthers => 'Sign out other devices';
  @override
  String get activeSessionsCurrent => 'This device';
  @override
  String get logout => 'Sign out';
  @override
  String get logoutConfirm =>
      'Sign out of your account in this workspace?';
  @override
  String get deleteAccountTitle => 'Delete account';
  @override
  String get deleteAccountSubtitle =>
      'This action is irreversible. Confirm both impact statements below.';
  @override
  String get deleteAccountCloudCheck =>
      'I understand my server account, mailbox configs, AI history, and indexes will be permanently deleted.';
  @override
  String get deleteAccountLocalCheck =>
      'I understand local client caches and embedded database data (if using Local mode) will also be wiped.';
  @override
  String get deleteAccountConfirm => 'Delete account permanently';
  @override
  String get deleteAccountPhraseHint => 'Type DELETE to confirm';
  @override
  String get emailNotVerifiedBanner =>
      'Your email address is not verified. Some actions are restricted.';
  @override
  String get resendVerificationEmail => 'Resend verification email';

  // Mail Navigation & Folders
  @override
  String get folderInbox => 'Inbox';
  @override
  String get folderPrimary => 'Primary';
  @override
  String get folderUpdates => 'Updates';
  @override
  String get folderNewsletters => 'Newsletters';
  @override
  String get folderPromotions => 'Promotions';
  @override
  String get folderSocial => 'Social';
  @override
  String get folderStarred => 'Starred';
  @override
  String get folderDrafts => 'Drafts';
  @override
  String get folderScheduled => 'Scheduled';
  @override
  String get folderSnoozed => 'Snoozed';
  @override
  String get folderAwaitingReply => 'Awaiting reply';
  @override
  String get folderScreener => 'Screener';
  @override
  String get folderFeed => 'The Feed';
  @override
  String get folderBriefs => 'AI Briefs';
  @override
  String get folderSent => 'Sent';
  @override
  String get folderArchive => 'Archive';
  @override
  String get folderSpam => 'Spam';
  @override
  String get folderTrash => 'Trash';
  @override
  String get sectionCustomFolders => 'Folders';
  @override
  String get sectionLabels => 'Labels';
  @override
  String get sectionAccounts => 'Accounts';
  @override
  String get allAccounts => 'All accounts';
  @override
  String get addMailAccount => 'Add mail account';
  @override
  String get manageLabels => 'Manage labels';
  @override
  String get manageFolders => 'Manage folders';

  // Thread List & Thread View
  @override
  String get searchPlaceholder => 'Search mail…';
  @override
  String get semanticSearch => 'Semantic';
  @override
  String get filterUnread => 'Unread';
  @override
  String get filterStarred => 'Starred';
  @override
  String get filterHasAttachments => 'Attachments';
  @override
  String get emptyFolderTitle => 'All clear here';
  @override
  String get emptyFolderSubtitle => 'No conversations match this view.';
  @override
  String get archive => 'Archive';
  @override
  String get unarchive => 'Move to Inbox';
  @override
  String get markRead => 'Mark as read';
  @override
  String get markUnread => 'Mark as unread';
  @override
  String get star => 'Star';
  @override
  String get unstar => 'Remove star';
  @override
  String get moveToTrash => 'Move to Trash';
  @override
  String get deleteForever => 'Delete forever';
  @override
  String get markSpam => 'Report spam';
  @override
  String get notSpam => 'Not spam';
  @override
  String get snooze => 'Snooze';
  @override
  String get snoozeLaterToday => 'Later today';
  @override
  String get snoozeTomorrow => 'Tomorrow morning';
  @override
  String get snoozeThisWeekend => 'This weekend';
  @override
  String get snoozeNextWeek => 'Next Monday';
  @override
  String get snoozeCustom => 'Pick date & time…';
  @override
  String get clearSnooze => 'Clear snooze';
  @override
  String get followUp => 'Follow up';
  @override
  String get followUp2Days => 'Remind in 2 days';
  @override
  String get followUp3Days => 'Remind in 3 days';
  @override
  String get followUp1Week => 'Remind in 1 week';
  @override
  String get unsubscribe => 'Unsubscribe';
  @override
  String get unsubscribeConfirm =>
      'Send a one-click unsubscribe request to this sender?';
  @override
  String get unsubscribed => 'Unsubscribe request sent';
  @override
  String get showRemoteImages => 'Show remote images';
  @override
  String get trustSender => 'Trust sender';
  @override
  String get trackingPixelBlocked => 'Tracking pixel blocked';
  @override
  String trackingPixelCount(int count) =>
      '$count tracking ${count == 1 ? 'pixel' : 'pixels'} blocked';
  @override
  String get expandAllMessages => 'Expand all';
  @override
  String get collapseOlderMessages => 'Collapse older';
  @override
  String earlierMessagesCount(int count) =>
      '$count earlier ${count == 1 ? 'message' : 'messages'} collapsed';
  @override
  String get viewRawSource => 'View raw source';
  @override
  String get printThread => 'Print thread';
  @override
  String get reply => 'Reply';
  @override
  String get replyAll => 'Reply all';
  @override
  String get forward => 'Forward';
  @override
  String get icsAccept => 'Accept';
  @override
  String get icsTentative => 'Tentative';
  @override
  String get icsDecline => 'Decline';
  @override
  String get icsEventTitle => 'Calendar invite';
  @override
  String get notesTitle => 'Private notes';
  @override
  String get notesPlaceholder => 'Add a private note on this thread…';
  @override
  String get notesSave => 'Save note';
  @override
  String get attachmentsTitle => 'Attachments';
  @override
  String get attachmentDownload => 'Download';
  @override
  String get attachmentPreview => 'Preview';
  @override
  String get attachmentRemoteHint => 'Fetched on demand via IMAP';
  @override
  String get viewModeNative => 'Native';
  @override
  String get viewModeOriginalHtml => 'Original HTML';
  @override
  String get threadArchivedUndo => 'Thread archived';
  @override
  String get threadTrashedUndo => 'Moved to Trash';
  @override
  String get threadSpamUndo => 'Reported as spam';
  @override
  String get undo => 'Undo';
  @override
  String get selectThreadHint => 'Select a conversation to read';
  @override
  String get signatureValid => 'Verified';
  @override
  String get signatureInvalid => 'Verification failed';
  @override
  String get awaitingReplyBadge => 'Awaiting';
  @override
  String get overdueBadge => 'Overdue';
  @override
  String get snoozedBadge => 'Snoozed';
  @override
  String get scheduledBadge => 'Scheduled';

  // Compose & Drafts
  @override
  String get composeTitle => 'New message';
  @override
  String get composeNew => 'Compose';
  @override
  String get toLabel => 'To';
  @override
  String get ccLabel => 'Cc';
  @override
  String get bccLabel => 'Bcc';
  @override
  String get fromLabel => 'From';
  @override
  String get subjectLabel => 'Subject';
  @override
  String get subjectPlaceholder => 'Message subject';
  @override
  String get bodyPlaceholder => 'Write your message…';
  @override
  String get send => 'Send';
  @override
  String get sending => 'Sending…';
  @override
  String get sentSuccess => 'Message sent';
  @override
  String get undoSendToast => 'Message queued to send';
  @override
  String get scheduleSend => 'Schedule send';
  @override
  String get saveDraft => 'Save draft';
  @override
  String get draftSaved => 'Draft saved';
  @override
  String get discardDraft => 'Discard draft';
  @override
  String get discardDraftConfirm => 'Discard this unsent draft?';
  @override
  String get templatesLabel => 'Templates';
  @override
  String get privacyAliasLabel => 'Privacy alias';
  @override
  String get attachFile => 'Attach file';
  @override
  String get aiComposeAssist => 'AI compose';
  @override
  String get aiDraftPolish => 'Polish';
  @override
  String get aiDraftShorter => 'Shorten';
  @override
  String get aiDraftFormal => 'More formal';
  @override
  String get invalidEmailAddress => 'Invalid email address';
  @override
  String get addRecipientHint => 'Enter email, press Enter';
  @override
  String get recipientsRequired => 'Add at least one recipient';

  // AI Assistant, Feed, Digests, Screener, Subscriptions, MCP Approval
  @override
  String get aiAssistantTitle => 'AI Assistant';
  @override
  String get aiInputPlaceholder => 'Ask AI to summarize or search mail…';
  @override
  String get aiSummarizeThread => 'Summarize thread';
  @override
  String get aiAskAnything => 'Ask anything about your mailbox';
  @override
  String get aiPrivacyActive => 'PII redaction active';
  @override
  String get aiByokActive => 'Personal BYOK';
  @override
  String get aiStopGenerating => 'Stop generating';
  @override
  String get aiClearConversation => 'Clear chat';
  @override
  String get feedTitle => 'The Feed';
  @override
  String get feedEmpty => 'No new feed entries';
  @override
  String get feedMarkAllRead => 'Mark all read';
  @override
  String get digestsTitle => 'AI Briefs';
  @override
  String get digestsEmpty => 'No AI briefs generated yet';
  @override
  String get digestsGenerate => 'Generate brief';
  @override
  String get screenerTitle => 'Screener';
  @override
  String get screenerEmpty => 'No new senders waiting for review';
  @override
  String get screenerApprove => 'Allow to Inbox';
  @override
  String get screenerBlock => 'Block';
  @override
  String get screenerMoveToFeed => 'Send to Feed';
  @override
  String get subscriptionsTitle => 'Subscriptions';
  @override
  String get subscriptionsEmpty => 'No recurring subscriptions detected';
  @override
  String get subscriptionsUnsubscribe => 'Unsubscribe';
  @override
  String get mcpApprovalTitle => 'MCP action approval';
  @override
  String get mcpApprovalSubtitle =>
      'An external AI client requested the following write action. Review carefully before approving.';
  @override
  String get mcpApprove => 'Approve';
  @override
  String get mcpReject => 'Reject';
  @override
  String get mcpPendingEmpty => 'No pending MCP approvals';
  @override
  String get mcpPrivacyFilterLabel => 'Apply PII privacy filter';
  @override
  String get mcpTokenCreated =>
      'MCP token created. Copy it now — it will not be shown again.';

  // Settings
  @override
  String get settingsTitle => 'Settings';
  @override
  String get settingsTabGeneral => 'General';
  @override
  String get settingsTabAccounts => 'Accounts';
  @override
  String get settingsTabAi => 'AI';
  @override
  String get settingsTabRules => 'Rules';
  @override
  String get settingsTabTemplates => 'Templates';
  @override
  String get settingsTabSecurity => 'Security';
  @override
  String get settingsTabMcp => 'MCP';
  @override
  String get settingsTabPrivacy => 'Privacy';
  @override
  String get settingsTabClient => 'Client';
  @override
  String get settingsAppearance => 'Appearance';
  @override
  String get themeModeLabel => 'Color mode';
  @override
  String get themeLight => 'Light';
  @override
  String get themeDark => 'Dark';
  @override
  String get themeSystem => 'System';
  @override
  String get skinLabel => 'Skin';
  @override
  String get skinContrast => 'Contrast';
  @override
  String get skinStandard => 'Default';
  @override
  String get skinGlass => 'Glass';
  @override
  String get skinMouve => 'Mouve';
  @override
  String get skinBrutalism => 'Brutalism';
  @override
  String get languageLabel => 'Language';
  @override
  String get languageZh => '简体中文';
  @override
  String get languageEn => 'English';
  @override
  String get privacyRulesTitle => 'Global PII rules';
  @override
  String get privacyOverlayTitle => 'Personal overlay rules';
  @override
  String get privacyExportData => 'Export data (GDPR)';
  @override
  String get privacyImportData => 'Import data';
  @override
  String get clientTrayHibernation => 'Hibernate local engine in tray';
  @override
  String get clientTrayHibernationDesc =>
      'Free memory while idle and wake automatically when reopened.';
  @override
  String get clientLocalPort => 'Local port';
  @override
  String get clientMcpEndpoint => 'Local MCP endpoint';
  @override
  String get clientMcpCopyConfig => 'Copy MCP config';
  @override
  String get clientDataFolder => 'Data folder';
  @override
  String get clientOpenDataFolder => 'Open folder';
  @override
  String get clientBackgroundSync => 'Background sync';
  @override
  String get clientBackgroundSyncDesc =>
      'Periodically fetch new mail and send system notifications.';
  @override
  String get clientCheckUpdates => 'Check for updates';
  @override
  String get clientUpToDate => 'You are up to date';
  @override
  String get openAdminInBrowser => 'Open Admin Console in browser';
  @override
  String get openBillingInBrowser => 'Manage billing & plan in browser';
  @override
  String get clientVersionLabel => 'Client version';

  // Migration Wizard
  @override
  String get migrationTitle => 'Migration wizard';
  @override
  String get migrationSubtitle =>
      'Safely migrate settings and mail between Local, Self-hosted, and Cloud workspaces.';
  @override
  String get migrationModeLabel => 'Migration scope';
  @override
  String get migrationModeConfigOnly => 'Configuration only';
  @override
  String get migrationModeConfigOnlyDesc =>
      'Migrate mail accounts, labels, rules, templates, and preferences.';
  @override
  String get migrationModeFull => 'Full migration';
  @override
  String get migrationModeFullDesc =>
      'Include all configuration plus mail history and indexes.';
  @override
  String get migrationVaultPassword => 'Credentials vault password';
  @override
  String get migrationVaultHint => 'Protects exported IMAP/SMTP credentials';
  @override
  String get migrationStart => 'Start migration';
  @override
  String get migrationStageExport => 'Exporting source workspace…';
  @override
  String get migrationStageTransfer => 'Transferring bundle…';
  @override
  String get migrationStageImport => 'Importing into target workspace…';
  @override
  String get migrationStageVerify => 'Verifying integrity…';
  @override
  String get migrationSummaryTitle => 'Migration summary';
  @override
  String migrationSummaryCounts(int accounts, int threads, int labels) =>
      'Migrated $accounts accounts, $threads threads, $labels labels';
  @override
  String get migrationAuthRequiredTitle =>
      'Accounts requiring re-authorization';
  @override
  String get migrationAuthRequiredDesc =>
      'OAuth or expired credentials must be re-verified on the target workspace.';
  @override
  String get migrationReauthAction => 'Re-authorize';
  @override
  String get migrationComplete => 'Migration complete';

  // Design Systems (Liquid Glass / MIUIX / MD3E)
  @override
  String get designSystemTitle => 'Design System';
  @override
  String get designSystemSubtitle =>
      'Switch full native UI style and motion physics live';
  @override
  String get designLiquidGlass => 'Liquid Glass';
  @override
  String get designLiquidGlassDesc => 'Restrained · Floating optical glass';
  @override
  String get designMiuix => 'MIUIX';
  @override
  String get designMiuixDesc => 'HyperOS · Squircle cards & Folme spring';
  @override
  String get designMd3e => 'MD3E';
  @override
  String get designMd3eDesc => 'Android 16 · Expressive tones & spring';
  @override
  String get liquidGlassModeTitle => 'Glass Appearance';
  @override
  String get liquidGlassModeFrosted => 'Frosted';
  @override
  String get liquidGlassModeHybrid => 'Hybrid';
  @override
  String get liquidGlassModeLiquid => 'Clear';

  // Mobile Bottom Navigation & Quick Filters
  @override
  String get navShortInbox => 'Inbox';
  @override
  String get navShortBrief => 'Brief';
  @override
  String get navShortFeed => 'Feed';
  @override
  String get navShortSettings => 'Settings';
  @override
  String get navShortScreener => 'Screen';
  @override
  String get filterAll => 'All';
  @override
  String get filterNeedsReply => 'Reply';
  @override
  String get moreFolders => 'More folders';
  @override
  String get mailActions => 'Mail actions';
  @override
  String get quickReplyHint => 'Quick reply…';

  // Progressive Disclosure & Simplified Onboarding
  @override
  String get advancedEngineTitle => 'Advanced & Local Engine';
  @override
  String get advancedEngineSubtitle =>
      'Local port, tray hibernation, certificates & diagnostics';
  @override
  String get onboardingHeroTitle => 'Welcome to Bryfo';
  @override
  String get onboardingHeroSubtitle =>
      'A calm, fast multi-account AI mail app';
  @override
  String get onboardingLocalDesc =>
      'Stored privately on your device, instant & offline-ready';
  @override
  String get onboardingCloudDesc => 'Sync seamlessly across all your devices';
  @override
  String get onboardingSelfHostedDesc =>
      'Connect to your own self-hosted Bryfo server';
  @override
  String get onboardingDesignHint =>
      'Pick a look you like — switch anytime in Settings';
}
