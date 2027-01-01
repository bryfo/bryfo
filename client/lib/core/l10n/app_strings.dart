import 'package:flutter/widgets.dart';

import 'strings_en.dart';
import 'strings_zh.dart';

/// Zero-codegen bilingual localization contract (`zh-CN` & `en`) for Bryfo.
abstract class AppStrings {
  const AppStrings();

  static const AppStringsZh zh = AppStringsZh();
  static const AppStringsEn en = AppStringsEn();

  /// Resolves localized strings from a Flutter [Locale].
  static AppStrings of(Locale locale) => forLangCode(locale.languageCode);

  /// Resolves localized strings from a BCP-47 language code (`'zh'`, `'zh-CN'`, `'en'`).
  static AppStrings forLangCode(String langCode) {
    final normalized = langCode.trim().toLowerCase();
    if (normalized.startsWith('en')) return en;
    return zh;
  }

  /// Resolves localized strings from the nearest [Localizations] ancestor.
  static AppStrings maybeOf(BuildContext context) {
    final locale = Localizations.maybeLocaleOf(context);
    if (locale == null) return zh;
    return of(locale);
  }

  /// Active language code (`'zh'` or `'en'`).
  String get langCode;

  /// True when the active locale is Chinese.
  bool get isZh;

  /// Returns a localized display label for a [BryfoSkin] key.
  String skinNameByKey(String key) => switch (key.trim().toLowerCase()) {
        'contrast' => skinContrast,
        'default' || 'standard' => skinStandard,
        'glass' => skinGlass,
        'mouve' => skinMouve,
        'brutalism' => skinBrutalism,
        _ => skinContrast,
      };

  /// Returns a localized display label for a design system key
  /// (`'liquid_glass'`, `'miuix'`, `'md3e'`).
  String designSystemLabel(String key) => switch (key.trim().toLowerCase()) {
        'liquid_glass' => designLiquidGlass,
        'miuix' => designMiuix,
        'md3e' => designMd3e,
        _ => designLiquidGlass,
      };

  /// Translates a backend machine error code into localized copy.
  String translateErrorCode(String? code, String fallback);

  // ---------------------------------------------------------------------------
  // Common actions
  // ---------------------------------------------------------------------------
  String get appName;
  String get save;
  String get cancel;
  String get delete;
  String get confirm;
  String get retry;
  String get close;
  String get copy;
  String get copied;
  String get search;
  String get loading;
  String get refresh;
  String get openInBrowser;
  String get more;
  String get back;
  String get edit;
  String get create;
  String get enabled;
  String get disabled;
  String get done;
  String get next;
  String get skip;
  String get reset;
  String get apply;
  String get add;
  String get remove;
  String get clear;
  String get selectAll;
  String get errorTitle;
  String get noResults;
  String get unknownError;
  String get copyCode;
  String get codeCopied;
  String otpCopiedToast(String code);
  String otpCopyAria(String code);

  // ---------------------------------------------------------------------------
  // Onboarding & Workspaces
  // ---------------------------------------------------------------------------
  String get onboardingTitle;
  String get onboardingSubtitle;
  String get workspaceLocalTitle;
  String get workspaceLocalDesc;
  String get workspaceCloudTitle;
  String get workspaceCloudDesc;
  String get workspaceSelfHostedTitle;
  String get workspaceSelfHostedDesc;
  String get workspaceSwitcher;
  String get workspaceAdd;
  String get workspaceRemove;
  String get workspaceServerUrl;
  String get workspaceServerUrlHint;
  String get workspaceProbe;
  String get workspaceProbing;
  String get workspaceProbeOk;
  String get workspaceProbeFailed;
  String get workspaceName;
  String get workspaceActive;
  String get workspaceSwitchConfirm;
  String get certTrustTitle;
  String get certTrustBody;
  String get certFingerprintLabel;
  String get certTrustAction;
  String get certRejectAction;
  String get engineStarting;
  String get engineReady;
  String get engineError;
  String get engineHibernating;
  String get engineRestart;

  // ---------------------------------------------------------------------------
  // Auth & Security
  // ---------------------------------------------------------------------------
  String get loginTitle;
  String get loginSubtitle;
  String get registerTitle;
  String get registerSubtitle;
  String get emailLabel;
  String get emailPlaceholder;
  String get passwordLabel;
  String get passwordPlaceholder;
  String get confirmPasswordLabel;
  String get inviteCodeLabel;
  String get verificationCodeLabel;
  String get sendVerificationCode;
  String get signIn;
  String get signUp;
  String get signInWithOidc;
  String get signInWithPasskey;
  String get totpTitle;
  String get totpSubtitle;
  String get totpCodeLabel;
  String get totpVerify;
  String get totpUseRecoveryCode;
  String get totpUseAppCode;
  String get recoveryCodesTitle;
  String get recoveryCodesSubtitle;
  String get recoveryCodesRegenerate;
  String get recoveryCodeLabel;
  String get passkeysTitle;
  String get passkeysAdd;
  String get passkeysEmpty;
  String get passkeyCloneWarning;
  String get stepUpTitle;
  String get stepUpSubtitle;
  String get stepUpPasswordHint;
  String get stepUpTotpHint;
  String get stepUpOidcNote;
  String get stepUpVerify;
  String get stepUpFailed;
  String get activeSessionsTitle;
  String get activeSessionsRevoke;
  String get activeSessionsRevokeOthers;
  String get activeSessionsCurrent;
  String get logout;
  String get logoutConfirm;
  String get deleteAccountTitle;
  String get deleteAccountSubtitle;
  String get deleteAccountCloudCheck;
  String get deleteAccountLocalCheck;
  String get deleteAccountConfirm;
  String get deleteAccountPhraseHint;
  String get emailNotVerifiedBanner;
  String get resendVerificationEmail;

  // ---------------------------------------------------------------------------
  // Mail Navigation & Folders
  // ---------------------------------------------------------------------------
  String get folderInbox;
  String get folderPrimary;
  String get folderUpdates;
  String get folderNewsletters;
  String get folderPromotions;
  String get folderSocial;
  String get folderStarred;
  String get folderDrafts;
  String get folderScheduled;
  String get folderSnoozed;
  String get folderAwaitingReply;
  String get folderScreener;
  String get folderFeed;
  String get folderBriefs;
  String get folderSent;
  String get folderArchive;
  String get folderSpam;
  String get folderTrash;
  String get sectionCustomFolders;
  String get sectionLabels;
  String get sectionAccounts;
  String get allAccounts;
  String get addMailAccount;
  String get manageLabels;
  String get manageFolders;

  // ---------------------------------------------------------------------------
  // Thread List & Thread View
  // ---------------------------------------------------------------------------
  String get searchPlaceholder;
  String get semanticSearch;
  String get filterUnread;
  String get filterStarred;
  String get filterHasAttachments;
  String get emptyFolderTitle;
  String get emptyFolderSubtitle;
  String get archive;
  String get unarchive;
  String get markRead;
  String get markUnread;
  String get star;
  String get unstar;
  String get moveToTrash;
  String get deleteForever;
  String get markSpam;
  String get notSpam;
  String get snooze;
  String get snoozeLaterToday;
  String get snoozeTomorrow;
  String get snoozeThisWeekend;
  String get snoozeNextWeek;
  String get snoozeCustom;
  String get clearSnooze;
  String get followUp;
  String get followUp2Days;
  String get followUp3Days;
  String get followUp1Week;
  String get unsubscribe;
  String get unsubscribeConfirm;
  String get unsubscribed;
  String get showRemoteImages;
  String get trustSender;
  String get trackingPixelBlocked;
  String trackingPixelCount(int count);
  String get expandAllMessages;
  String get collapseOlderMessages;
  String earlierMessagesCount(int count);
  String get viewRawSource;
  String get printThread;
  String get reply;
  String get replyAll;
  String get forward;
  String get icsAccept;
  String get icsTentative;
  String get icsDecline;
  String get icsEventTitle;
  String get notesTitle;
  String get notesPlaceholder;
  String get notesSave;
  String get attachmentsTitle;
  String get attachmentDownload;
  String get attachmentPreview;
  String get attachmentRemoteHint;
  String get viewModeNative;
  String get viewModeOriginalHtml;
  String get threadArchivedUndo;
  String get threadTrashedUndo;
  String get threadSpamUndo;
  String get undo;
  String get selectThreadHint;
  String get signatureValid;
  String get signatureInvalid;
  String get awaitingReplyBadge;
  String get overdueBadge;
  String get snoozedBadge;
  String get scheduledBadge;

  // ---------------------------------------------------------------------------
  // Compose & Drafts
  // ---------------------------------------------------------------------------
  String get composeTitle;
  String get composeNew;
  String get toLabel;
  String get ccLabel;
  String get bccLabel;
  String get fromLabel;
  String get subjectLabel;
  String get subjectPlaceholder;
  String get bodyPlaceholder;
  String get send;
  String get sending;
  String get sentSuccess;
  String get undoSendToast;
  String get scheduleSend;
  String get saveDraft;
  String get draftSaved;
  String get discardDraft;
  String get discardDraftConfirm;
  String get templatesLabel;
  String get privacyAliasLabel;
  String get attachFile;
  String get aiComposeAssist;
  String get aiDraftPolish;
  String get aiDraftShorter;
  String get aiDraftFormal;
  String get invalidEmailAddress;
  String get addRecipientHint;
  String get recipientsRequired;

  // ---------------------------------------------------------------------------
  // AI Assistant, Feed, Digests, Screener, Subscriptions, MCP Approval
  // ---------------------------------------------------------------------------
  String get aiAssistantTitle;
  String get aiInputPlaceholder;
  String get aiSummarizeThread;
  String get aiAskAnything;
  String get aiPrivacyActive;
  String get aiByokActive;
  String get aiStopGenerating;
  String get aiClearConversation;
  String get feedTitle;
  String get feedEmpty;
  String get feedMarkAllRead;
  String get digestsTitle;
  String get digestsEmpty;
  String get digestsGenerate;
  String get screenerTitle;
  String get screenerEmpty;
  String get screenerApprove;
  String get screenerBlock;
  String get screenerMoveToFeed;
  String get subscriptionsTitle;
  String get subscriptionsEmpty;
  String get subscriptionsUnsubscribe;
  String get mcpApprovalTitle;
  String get mcpApprovalSubtitle;
  String get mcpApprove;
  String get mcpReject;
  String get mcpPendingEmpty;
  String get mcpPrivacyFilterLabel;
  String get mcpTokenCreated;

  // ---------------------------------------------------------------------------
  // Settings (7 panels + Personal Privacy + Client Settings)
  // ---------------------------------------------------------------------------
  String get settingsTitle;
  String get settingsTabGeneral;
  String get settingsTabAccounts;
  String get settingsTabAi;
  String get settingsTabRules;
  String get settingsTabTemplates;
  String get settingsTabSecurity;
  String get settingsTabMcp;
  String get settingsTabPrivacy;
  String get settingsTabClient;
  String get settingsAppearance;
  String get themeModeLabel;
  String get themeLight;
  String get themeDark;
  String get themeSystem;
  String get skinLabel;
  String get skinContrast;
  String get skinStandard;
  String get skinGlass;
  String get skinMouve;
  String get skinBrutalism;
  String get languageLabel;
  String get languageZh;
  String get languageEn;
  String get privacyRulesTitle;
  String get privacyOverlayTitle;
  String get privacyExportData;
  String get privacyImportData;
  String get clientTrayHibernation;
  String get clientTrayHibernationDesc;
  String get clientLocalPort;
  String get clientMcpEndpoint;
  String get clientMcpCopyConfig;
  String get clientDataFolder;
  String get clientOpenDataFolder;
  String get clientBackgroundSync;
  String get clientBackgroundSyncDesc;
  String get clientCheckUpdates;
  String get clientUpToDate;
  String get openAdminInBrowser;
  String get openBillingInBrowser;
  String get clientVersionLabel;

  // ---------------------------------------------------------------------------
  // Migration Wizard
  // ---------------------------------------------------------------------------
  String get migrationTitle;
  String get migrationSubtitle;
  String get migrationModeLabel;
  String get migrationModeConfigOnly;
  String get migrationModeConfigOnlyDesc;
  String get migrationModeFull;
  String get migrationModeFullDesc;
  String get migrationVaultPassword;
  String get migrationVaultHint;
  String get migrationStart;
  String get migrationStageExport;
  String get migrationStageTransfer;
  String get migrationStageImport;
  String get migrationStageVerify;
  String get migrationSummaryTitle;
  String migrationSummaryCounts(int accounts, int threads, int labels);
  String get migrationAuthRequiredTitle;
  String get migrationAuthRequiredDesc;
  String get migrationReauthAction;
  String get migrationComplete;

  // ---------------------------------------------------------------------------
  // Design Systems (Liquid Glass / MIUIX / MD3E)
  // ---------------------------------------------------------------------------
  String get designSystemTitle;
  String get designSystemSubtitle;
  String get designLiquidGlass;
  String get designLiquidGlassDesc;
  String get designMiuix;
  String get designMiuixDesc;
  String get designMd3e;
  String get designMd3eDesc;
  String get liquidGlassModeTitle;
  String get liquidGlassModeFrosted;
  String get liquidGlassModeHybrid;
  String get liquidGlassModeLiquid;

  // ---------------------------------------------------------------------------
  // Mobile Bottom Navigation & Quick Filters
  // ---------------------------------------------------------------------------
  String get navShortInbox;
  String get navShortBrief;
  String get navShortFeed;
  String get navShortSettings;
  String get navShortScreener;
  String get filterAll;
  String get filterNeedsReply;
  String get moreFolders;
  String get mailActions;
  String get quickReplyHint;

  // ---------------------------------------------------------------------------
  // Progressive Disclosure & Simplified Onboarding
  // ---------------------------------------------------------------------------
  String get advancedEngineTitle;
  String get advancedEngineSubtitle;
  String get onboardingHeroTitle;
  String get onboardingHeroSubtitle;
  String get onboardingLocalDesc;
  String get onboardingCloudDesc;
  String get onboardingSelfHostedDesc;
  String get onboardingDesignHint;
}
