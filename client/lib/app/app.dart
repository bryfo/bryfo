import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter_localizations/flutter_localizations.dart'
    show GlobalWidgetsLocalizations;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../core/engine/mobile_engine_bridge.dart';
import '../core/engine/mobile_local_engine_controller.dart';
import '../core/l10n/l10n.dart';
import '../core/models/models.dart';
import '../core/network/bryfo_http_client.dart';
import '../core/platform/platform.dart';
import '../core/providers/core_providers.dart';
import '../core/theme/theme.dart';
import '../features/ai/ai.dart';
import '../features/auth/auth_controller.dart';
import '../features/auth/auth_screen.dart';
import '../features/compose/compose.dart';
import '../features/digests/digests.dart';
import '../features/feed/feed.dart';
import '../features/mail/mail.dart';
import '../features/migration/migration.dart';
import '../features/onboarding/onboarding_screen.dart';
import '../features/screener/screener.dart';
import '../features/settings/settings.dart';
import '../features/updates/update_dialog.dart';
import '../features/workspaces/workspaces.dart';
import '../shared/widgets/widgets.dart';

/// Current client semantic version for update checks and Settings display.
const String kBryfoAppVersion = '0.5.0';

/// Mutable callback bridge bound by [_BryfoRootShell] so desktop platform
/// services initialized in `main.dart` can dispatch UI actions cleanly.
class DesktopPlatformCallbacks {
  VoidCallback? onHibernate;
  VoidCallback? onWakeFromTray;
  VoidCallback? onOpenApp;
  ValueChanged<String>? onSelectWorkspace;
  VoidCallback? onSwitchMode;
  VoidCallback? onOpenSettings;
  VoidCallback? onQuit;
  NotificationTapCallback? onNotificationTap;
}

/// Shared callback registry for desktop window/tray/notification events.
final desktopPlatformCallbacksProvider =
    Provider<DesktopPlatformCallbacks>((ref) => DesktopPlatformCallbacks());

/// Optional mobile background sync / notifications bridge (Android/iOS only).
final mobileBackgroundBridgeProvider = Provider<MobileBackgroundBridge?>((ref) {
  return null;
});

/// Optional desktop tray manager (Linux/macOS/Windows only).
final desktopTrayManagerProvider = Provider<DesktopTrayManager?>((ref) {
  return null;
});

/// Optional desktop native notifier (Linux/macOS/Windows only).
final desktopNotifierProvider = Provider<DesktopNotifier?>((ref) {
  return null;
});

/// Root Bryfo Flutter application coordinating 5 skins, light/dark/system mode,
/// ZH/EN locale, desktop/mobile lifecycle hooks, and all feature workspaces.
class BryfoApp extends ConsumerWidget {
  const BryfoApp({
    super.key,
    this.enablePlatformBridges = true,
  });

  /// Set to `false` in headless widget tests to avoid platform channel calls.
  final bool enablePlatformBridges;

  static ThemeMode _themeModeFromSetting(String raw) =>
      switch (raw.toLowerCase()) {
        'light' => ThemeMode.light,
        'dark' => ThemeMode.dark,
        _ => ThemeMode.system,
      };

  static Locale? _localeFromSetting(String raw) => switch (raw) {
        'zh-CN' || 'zh' => const Locale('zh', 'CN'),
        'en' => const Locale('en'),
        _ => null,
      };

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final settings = ref.watch(clientSettingsProvider);
    final designSystem = BryfoDesignSystem.fromKey(settings.designSystem);
    final glassMode = LiquidGlassMode.fromKey(settings.liquidGlassMode);
    final themeMode = _themeModeFromSetting(settings.themeMode);
    final locale = _localeFromSetting(settings.lang);

    return MaterialApp(
      title: 'Bryfo',
      debugShowCheckedModeBanner: false,
      theme: BryfoThemes.buildForDesignSystem(
        designSystem,
        Brightness.light,
        liquidGlassMode: glassMode,
      ),
      darkTheme: BryfoThemes.buildForDesignSystem(
        designSystem,
        Brightness.dark,
        liquidGlassMode: glassMode,
      ),
      themeMode: themeMode,
      locale: locale,
      supportedLocales: const <Locale>[
        Locale('zh', 'CN'),
        Locale('en'),
      ],
      localizationsDelegates: const <LocalizationsDelegate<dynamic>>[
        GlobalMaterialLocalizations.delegate,
        GlobalWidgetsLocalizations.delegate,
      ],
      home: _BryfoRootShell(enablePlatformBridges: enablePlatformBridges),
    );
  }
}

class _BryfoRootShell extends ConsumerStatefulWidget {
  const _BryfoRootShell({required this.enablePlatformBridges});

  final bool enablePlatformBridges;

  @override
  ConsumerState<_BryfoRootShell> createState() => _BryfoRootShellState();
}

class _BryfoRootShellState extends ConsumerState<_BryfoRootShell>
    with WidgetsBindingObserver {
  bool _reopenedOnboarding = false;
  bool _trayHibernated = false;
  bool _certDialogOpen = false;
  bool _mcpDialogOpen = false;
  bool _updateDialogOpen = false;

  DeepLinkHandler? _deepLinkHandler;
  StreamSubscription<SSEEvent>? _sseAlertSub;
  StreamSubscription<MobileEngineEvent>? _mobileEventSub;
  String? _lastInitializedWorkspaceKey;

  bool get _isDesktop =>
      !kIsWeb && (Platform.isLinux || Platform.isMacOS || Platform.isWindows);

  bool get _isMobile => !kIsWeb && (Platform.isAndroid || Platform.isIOS);

  @override
  void initState() {
    super.initState();
    unawaited(LiquidGlassShaderProgram.ensureLoaded());
    WidgetsBinding.instance.addObserver(this);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      unawaited(_bootstrapLifecycle());
    });
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    unawaited(_sseAlertSub?.cancel());
    unawaited(_mobileEventSub?.cancel());
    unawaited(_deepLinkHandler?.dispose());
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final sse = ref.read(sseClientProvider);
    if (state == AppLifecycleState.paused ||
        state == AppLifecycleState.detached) {
      sse?.pause();
    } else if (state == AppLifecycleState.resumed) {
      sse?.resume();
      if (widget.enablePlatformBridges && !kIsWeb && Platform.isAndroid) {
        unawaited(
          ref
              .read(appUpdaterProvider.notifier)
              .resumeInstallIfPermissionGranted(),
        );
      }
    }
  }

  Future<void> _bootstrapLifecycle() async {
    if (!mounted) return;

    // 1. Register deep-link listener (`bryfo://` OIDC & Mail XOAUTH2 callbacks)
    if (widget.enablePlatformBridges) {
      _deepLinkHandler = DeepLinkHandler(
        oauthCoordinator: ref.read(desktopOAuthCoordinatorProvider),
        onOAuthCallback: (cb) => unawaited(_handleDeepLink(cb.rawUri)),
        onUnhandledUri: (uri) => unawaited(_handleDeepLink(uri)),
      );
      await _deepLinkHandler!.initialize();
    }

    // 2. Wire desktop window/tray/notifier callbacks
    if (widget.enablePlatformBridges && _isDesktop) {
      await _setupDesktopServices();
    }

    // 3. Wire mobile background sync & notification tap events
    if (widget.enablePlatformBridges && _isMobile) {
      await _setupMobileServices();
    }

    // 4. Kick off active workspace auth / local engine bootstrap
    final store = ref.read(workspaceStoreProvider);
    if (store.onboardingCompleted && store.activeWorkspace != null) {
      await _initWorkspaceIfChanged(store.activeWorkspace);
    }

    // 5. Wire in-app auto-updater lifecycle hooks & delayed background check
    if (widget.enablePlatformBridges) {
      final updater = ref.read(appUpdaterProvider.notifier);
      updater.setLifecycleHooks(
        onPrepareForRestart: _stopServicesBeforeDesktopUpdate,
        onExitApp: _exitDesktopAfterUpdate,
      );
      unawaited(_scheduleStartupUpdateCheck());
    }
  }

  Future<void> _stopServicesBeforeDesktopUpdate() async {
    final engine = ref.read(localEngineControllerProvider);
    if (engine != null && engine.isRunning) {
      try {
        await engine.stop();
      } catch (_) {}
    }
    if (_isDesktop) {
      final tray = ref.read(desktopTrayManagerProvider);
      if (tray != null) {
        try {
          await tray.dispose();
        } catch (_) {}
      }
    }
  }

  Future<void> _exitDesktopAfterUpdate() async {
    if (!_isDesktop) return;
    final wm = ref.read(desktopWindowManagerProvider);
    if (wm != null) {
      await wm.quit();
    } else {
      exit(0);
    }
  }

  Future<void> _scheduleStartupUpdateCheck() async {
    await Future<void>.delayed(const Duration(seconds: 4));
    if (!mounted) return;
    final updater = ref.read(appUpdaterProvider.notifier);
    await updater.checkForUpdates(
      currentVersion: kBryfoAppVersion,
      manual: false,
    );
    if (!mounted) return;
    final st = ref.read(appUpdaterProvider);
    if (st.shouldPromptUser && !_updateDialogOpen) {
      _updateDialogOpen = true;
      await showAppUpdateDialog(context);
      _updateDialogOpen = false;
    }
  }

  Future<void> _setupDesktopServices() async {
    final wm = ref.read(desktopWindowManagerProvider);
    final tray = ref.read(desktopTrayManagerProvider);
    final notifier = ref.read(desktopNotifierProvider);
    final callbacks = ref.read(desktopPlatformCallbacksProvider);
    final settings = ref.read(clientSettingsProvider);

    callbacks.onHibernate = () {
      if (!mounted) return;
      setState(() => _trayHibernated = true);
    };
    callbacks.onWakeFromTray = () {
      if (!mounted) return;
      if (_trayHibernated) {
        setState(() => _trayHibernated = false);
      }
      ref.read(sseClientProvider)?.resume();
    };
    callbacks.onOpenApp = () => unawaited(wm?.showAndFocus());
    callbacks.onSelectWorkspace = (id) {
      unawaited(wm?.showAndFocus());
      unawaited(_selectWorkspaceById(id));
    };
    callbacks.onSwitchMode = () {
      unawaited(wm?.showAndFocus());
      if (mounted) _openWorkspaceSwitcher();
    };
    callbacks.onOpenSettings = () {
      unawaited(wm?.showAndFocus());
      if (mounted) _openSettings();
    };
    callbacks.onQuit = () => unawaited(_quitDesktopApp());
    callbacks.onNotificationTap = (threadId) {
      unawaited(wm?.showAndFocus());
      if (threadId != null && threadId.isNotEmpty && mounted) {
        unawaited(
          ref.read(mailControllerProvider.notifier).selectThread(threadId),
        );
      }
    };

    if (wm != null) {
      wm.closeToTray = settings.minimizeToTray;
      wm.updateHibernateMinutes(settings.trayHibernateAfterMinutes);
    }

    if (tray != null) {
      await tray.initialize();
      await _refreshTrayMenu();
    }

    if (notifier != null) {
      await notifier.initialize();
    }
  }

  Future<void> _setupMobileServices() async {
    final engine = ref.read(localEngineControllerProvider);
    if (engine is MobileLocalEngineController) {
      await _mobileEventSub?.cancel();
      _mobileEventSub = engine.rawEvents.listen((evt) {
        if (evt.kind == 'app.target_url') {
          final map = evt.tryParsePayloadMap();
          final path = map?['url']?.toString();
          if (path != null && path.isNotEmpty) {
            _handleNotificationTargetPath(path);
          }
        }
      });
    }

    final bg = ref.read(mobileBackgroundBridgeProvider);
    if (bg != null) {
      final initialPath = await bg.getInitialTargetUrl();
      if (initialPath != null && initialPath.isNotEmpty) {
        _handleNotificationTargetPath(initialPath);
      }
      final store = ref.read(workspaceStoreProvider);
      final hasLocal = store.workspaces.any((w) => w.isLocal);
      final s = store.settings;
      if (hasLocal && s.syncIntervalMinutes > 0) {
        unawaited(
          bg.scheduleSync(
            intervalMinutes: s.syncIntervalMinutes,
            wifiOnly: s.wifiOnlySync,
          ),
        );
      }
    }
  }

  void _handleNotificationTargetPath(String targetPath) {
    final match = RegExp(r'threads?/([a-zA-Z0-9_-]+)').firstMatch(targetPath);
    if (match != null) {
      final threadId = match.group(1);
      if (threadId != null && threadId.isNotEmpty) {
        unawaited(
          ref.read(mailControllerProvider.notifier).selectThread(threadId),
        );
      }
    }
  }

  Future<void> _handleDeepLink(Uri uri) async {
    if (uri.scheme.toLowerCase() != 'bryfo') return;
    final host = uri.host.toLowerCase();
    final path = uri.path.toLowerCase();
    if (host.contains('mail-oauth') || path.contains('accounts/oauth')) {
      if (mounted) {
        unawaited(ref.read(mailControllerProvider.notifier).refreshAll());
      }
      return;
    }
    await ref.read(authControllerProvider.notifier).handleOidcCallbackUri(uri);
  }

  Future<void> _quitDesktopApp() async {
    final engine = ref.read(localEngineControllerProvider);
    if (engine != null && engine.isRunning) {
      try {
        await engine.stop();
      } catch (_) {}
    }
    final wm = ref.read(desktopWindowManagerProvider);
    if (wm != null) {
      await wm.quit();
    } else {
      exit(0);
    }
  }

  Future<void> _refreshTrayMenu() async {
    if (!widget.enablePlatformBridges || !_isDesktop) return;
    final tray = ref.read(desktopTrayManagerProvider);
    if (tray == null) return;
    final workspaces = ref.read(workspacesProvider);
    final active = ref.read(activeWorkspaceProvider);
    final counts = ref.read(workspaceUnreadCountsProvider);
    final lang = ref.read(clientSettingsProvider).lang;
    final strings = AppStrings.forLangCode(lang == 'system' ? 'zh-CN' : lang);
    final totalUnread = counts.values.fold<int>(0, (sum, v) => sum + v);

    await tray.updateMenu(
      unreadCount: totalUnread,
      workspaces: workspaces
          .map((w) {
            final kindLabel = switch (w.kind) {
              WorkspaceKind.local => strings.workspaceLocalTitle,
              WorkspaceKind.cloud => strings.workspaceCloudTitle,
              WorkspaceKind.selfHosted => strings.workspaceSelfHostedTitle,
            };
            final unread = counts[w.id] ?? 0;
            final suffix = unread > 0 ? '$kindLabel · $unread' : kindLabel;
            return TrayWorkspaceItem(
              id: w.id,
              label: '${w.name} ($suffix)',
              isActive: w.id == active?.id,
            );
          })
          .toList(growable: false),
      labels: TrayMenuLabels(
        openBryfo: strings.isZh ? '打开 Bryfo' : 'Open Bryfo',
        switchMode: strings.workspaceSwitcher,
        settings: strings.settingsTitle,
        quit: strings.isZh ? '退出 Bryfo' : 'Quit Bryfo',
      ),
      tooltip: totalUnread > 0
          ? (strings.isZh
              ? 'Bryfo 邮箱 — $totalUnread 封未读'
              : 'Bryfo Mail — $totalUnread unread')
          : (strings.isZh ? 'Bryfo 邮箱' : 'Bryfo Mail'),
    );
  }

  Future<void> _initWorkspaceIfChanged(
    WorkspaceConfig? ws, {
    bool force = false,
  }) async {
    final key = ws == null ? null : '${ws.id}|${ws.baseUrl}';
    if (!force && key == _lastInitializedWorkspaceKey) return;
    _lastInitializedWorkspaceKey = key;
    if (ws == null) return;
    await ref.read(authControllerProvider.notifier).initializeActiveWorkspace();
    _bindSseAlerts();
  }

  void _bindSseAlerts() {
    unawaited(_sseAlertSub?.cancel());
    _sseAlertSub = null;
    if (!widget.enablePlatformBridges) return;

    final sse = ref.read(sseClientProvider);
    if (sse == null) return;
    _sseAlertSub = sse.events.listen((evt) {
      if (!mounted) return;
      final data = evt.jsonData;
      if (evt.event == 'mcp.pending_action' && !_mcpDialogOpen) {
        final status = data?['status']?.toString();
        if (status == null || status == 'pending') {
          _openMcpApproval();
        }
      } else if (_isDesktop && evt.event == 'mail.otp' && data != null) {
        final code = data['otp_code']?.toString() ?? '';
        final sender = data['sender']?.toString() ?? 'Bryfo';
        final threadId = data['thread_id']?.toString();
        if (code.isNotEmpty) {
          unawaited(
            ref.read(desktopNotifierProvider)?.showOtpNotification(
                  otpCode: code,
                  sender: sender,
                  threadId: threadId,
                ),
          );
        }
      } else if (_isDesktop && evt.event == 'mail.new' && data != null) {
        final subject = data['subject']?.toString() ?? '';
        final sender = data['sender']?.toString() ?? 'Bryfo';
        final threadId = data['thread_id']?.toString();
        if (subject.isNotEmpty) {
          unawaited(
            ref.read(desktopNotifierProvider)?.showMailNotification(
                  title: sender,
                  body: subject,
                  threadId: threadId,
                ),
          );
        }
      }
    });
  }

  Future<void> _selectWorkspaceById(String workspaceId) async {
    await ref.read(workspacesProvider.notifier).setActive(workspaceId);
    final ws = ref.read(activeWorkspaceProvider);
    await _initWorkspaceIfChanged(ws, force: true);
    if (mounted) {
      unawaited(ref.read(mailControllerProvider.notifier).loadInitial());
      unawaited(_refreshTrayMenu());
    }
  }

  Future<void> _selectWorkspaceByIndex(int index) async {
    final list = ref.read(workspacesProvider);
    if (index < 0 || index >= list.length) return;
    await _selectWorkspaceById(list[index].id);
  }

  Future<void> _quickLaunchLocal() async {
    final settings = ref.read(clientSettingsProvider);
    final ws = await ref
        .read(workspacesProvider.notifier)
        .upsertLocal('http://127.0.0.1:${settings.localPort}');
    await _initWorkspaceIfChanged(ws, force: true);
  }

  void _openWorkspaceSwitcher() {
    if (!mounted) return;
    final counts = ref.read(workspaceUnreadCountsProvider);
    unawaited(
      showWorkspaceSwitcherDialog(
        context,
        unreadCounts: counts,
        onWorkspaceActivated: (ws) {
          unawaited(_initWorkspaceIfChanged(ws, force: true));
          unawaited(_refreshTrayMenu());
        },
        onOpenMigration: _openMigration,
      ),
    );
  }

  void _openMigration() {
    if (!mounted) return;
    final active = ref.read(activeWorkspaceProvider);
    unawaited(
      showMigrationDialog(
        context,
        initialSource: (active != null && !active.isLocal) ? active : null,
        onOpenLocalWorkspace: () {
          final local = ref
              .read(workspacesProvider)
              .where((w) => w.isLocal)
              .firstOrNull;
          if (local != null) {
            unawaited(_selectWorkspaceById(local.id));
          }
        },
      ),
    );
  }

  void _openMcpApproval() {
    if (!mounted || _mcpDialogOpen) return;
    _mcpDialogOpen = true;
    unawaited(
      showMcpApprovalDialog(context).whenComplete(() {
        _mcpDialogOpen = false;
      }),
    );
  }

  void _openCompose({
    Draft? draft,
    MessageDetail? replyTo,
    bool replyAll = false,
    bool forward = false,
  }) {
    if (!mounted) return;
    final mailState = ref.read(mailControllerProvider);
    final defaultAccId =
        replyTo?.accountId ??
        draft?.accountId ??
        mailState.accountFilter ??
        mailState.accounts.firstOrNull?.id;
    final selfEmail = mailState.accounts
        .where((a) => a.id == defaultAccId)
        .firstOrNull
        ?.email;

    final ComposeInitialData initialData;
    if (draft != null) {
      initialData = ComposeInitialData.fromDraft(draft);
    } else if (replyTo != null && forward) {
      initialData = ComposeInitialData.forward(
        original: replyTo,
        accountId: defaultAccId ?? '',
      );
    } else if (replyTo != null) {
      initialData = ComposeInitialData.reply(
        original: replyTo,
        accountId: defaultAccId ?? '',
        replyAll: replyAll,
        selfEmail: selfEmail,
      );
    } else {
      initialData = ComposeInitialData.newEmail(accountId: defaultAccId);
    }

    unawaited(
      showComposeModal(
        context,
        initial: initialData,
        accounts: mailState.accounts,
        onSent: (_) {
          unawaited(ref.read(mailControllerProvider.notifier).refreshAll());
        },
      ),
    );
  }

  void _openSettings({SettingsTab initialTab = SettingsTab.accounts}) {
    if (!mounted) return;
    final authState = ref.read(authControllerProvider);
    final engine = ref.read(localEngineControllerProvider);
    final mobileBg = ref.read(mobileBackgroundBridgeProvider);
    final active = ref.read(activeWorkspaceProvider);

    unawaited(
      showSettingsScreen(
        context,
        initialTab: initialTab,
        currentUser: authState.user,
        isAdmin: authState.user?.isAdmin ?? false,
        localEngine: engine,
        currentVersion: kBryfoAppVersion,
        onResumeDraft: (draft) => _openCompose(draft: draft),
        onOpenMigration: _openMigration,
        onReopenOnboarding: () {
          setState(() => _reopenedOnboarding = true);
        },
        onOpenAdminWeb: (active != null && !active.isLocal)
            ? () => unawaited(_openExternalPath(active.baseUrl, '/admin'))
            : null,
        onOpenBillingWeb: (active != null &&
                active.isCloud &&
                (authState.providers?.billingEnabled ?? false))
            ? () => unawaited(
                  _openExternalPath(active.baseUrl, '/account/subscription'),
                )
            : null,
        onOpenSubscriptions: () {
          unawaited(showSubscriptionsDialog(context));
        },
        onScheduleMobileSync: mobileBg == null
            ? null
            : (intervalMinutes, wifiOnly) async {
                if (intervalMinutes <= 0) {
                  await mobileBg.cancelSync();
                } else {
                  await mobileBg.scheduleSync(
                    intervalMinutes: intervalMinutes,
                    wifiOnly: wifiOnly,
                  );
                }
              },
        onRequestMobileNotificationPerm: mobileBg == null
            ? null
            : () => mobileBg.requestNotificationPermission(),
        onAccountsChanged: () {
          unawaited(ref.read(mailControllerProvider.notifier).refreshAll());
        },
        onUserUpdated: (_) {
          unawaited(
            ref
                .read(authControllerProvider.notifier)
                .initializeActiveWorkspace(),
          );
        },
        onAccountDeleted: () {
          unawaited(ref.read(authControllerProvider.notifier).logout());
        },
      ),
    );
  }

  Future<void> _openExternalPath(String baseUrl, String path) async {
    final cleanBase = baseUrl.replaceFirst(RegExp(r'/+$'), '');
    final uri = Uri.tryParse('$cleanBase$path');
    if (uri == null) return;
    await launchUrl(uri, mode: LaunchMode.externalApplication);
  }

  void _handleUntrustedCert(PendingUntrustedCert cert) {
    if (!mounted || _certDialogOpen) return;
    _certDialogOpen = true;
    unawaited(
      showCertPromptDialog(context, cert: cert).then((trusted) async {
        _certDialogOpen = false;
        if (trusted) {
          final store = ref.read(workspaceStoreProvider);
          await store.trustCert(
            hostPort: cert.hostPort,
            sha256Fingerprint: cert.sha256Fingerprint,
            subject: cert.subject,
            issuer: cert.issuer,
            expiresAt: cert.expiresAt,
          );
          if (mounted) {
            await ref
                .read(authControllerProvider.notifier)
                .initializeActiveWorkspace();
          }
        }
      }),
    );
  }

  Widget _wrapWithDesktopTitleBar(Widget body, {bool showActions = true}) {
    if (!_isDesktop) return body;
    return Column(
      children: <Widget>[
        DesktopTitleBar(
          onOpenWorkspaceSwitcher: showActions ? _openWorkspaceSwitcher : null,
          onReload: showActions
              ? () => unawaited(
                    ref.read(mailControllerProvider.notifier).refreshAll(),
                  )
              : null,
          onOpenSettings: showActions ? _openSettings : null,
        ),
        Expanded(child: body),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final store = ref.watch(workspaceStoreProvider);
    final workspaces = ref.watch(workspacesProvider);
    final activeWorkspace = ref.watch(activeWorkspaceProvider);
    final settings = ref.watch(clientSettingsProvider);
    final authState = ref.watch(authControllerProvider);
    final s = AppStrings.maybeOf(context);
    final c = context.bryfo;

    ref.listen<ClientSettings>(clientSettingsProvider, (prev, next) {
      if (_isDesktop && widget.enablePlatformBridges) {
        final wm = ref.read(desktopWindowManagerProvider);
        if (wm != null) {
          wm.closeToTray = next.minimizeToTray;
          wm.updateHibernateMinutes(next.trayHibernateAfterMinutes);
        }
        unawaited(_refreshTrayMenu());
      }
    });

    ref.listen<MailWorkspaceState>(mailControllerProvider, (prev, next) {
      final ws = ref.read(activeWorkspaceProvider);
      if (ws == null) return;
      final inboxUnread = next.unreadSummary?.totalInbox ?? 0;
      ref
          .read(workspaceUnreadCountsProvider.notifier)
          .setCount(ws.id, inboxUnread);
      if (_isDesktop && widget.enablePlatformBridges) {
        unawaited(_refreshTrayMenu());
      }
    });

    ref.listen<WorkspaceConfig?>(activeWorkspaceProvider, (prev, next) {
      if (next != null && store.onboardingCompleted && prev?.id != next.id) {
        unawaited(_initWorkspaceIfChanged(next));
      }
    });

    // When hidden in desktop tray hibernation, drop heavy mail subtree to keep RAM tiny
    // while keeping Go local sidecar alive for IMAP IDLE & notifications.
    if (_trayHibernated && _isDesktop) {
      return Scaffold(
        backgroundColor: c.background,
        body: Center(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: <Widget>[
              const BryfoLogo(size: 40),
              const SizedBox(height: 12),
              Text(
                s.engineHibernating,
                style: TextStyle(fontSize: 13, color: c.muted),
              ),
            ],
          ),
        ),
      );
    }

    // 1. First-run or reopened Onboarding
    if (!store.onboardingCompleted ||
        _reopenedOnboarding ||
        activeWorkspace == null) {
      return _wrapWithDesktopTitleBar(
        OnboardingScreen(
          canDismiss: store.onboardingCompleted && activeWorkspace != null,
          onDismiss: () => setState(() => _reopenedOnboarding = false),
          onWorkspaceSelected: (ws) {
            setState(() => _reopenedOnboarding = false);
            unawaited(_initWorkspaceIfChanged(ws, force: true));
          },
        ),
        showActions: false,
      );
    }

    // 2. Local SQLite engine failure state (actionable retry/logs/switch — never hangs!)
    if (authState.isEngineError) {
      return _wrapWithDesktopTitleBar(
        LocalEngineErrorView(
          errorMessage: authState.errorMessage ?? s.engineError,
          recentLogs: authState.engineLogs,
          onRetry: () => unawaited(
            ref.read(authControllerProvider.notifier).retryLocalEngine(),
          ),
          onSwitchWorkspace: _openWorkspaceSwitcher,
        ),
      );
    }

    // 3. Checking session or booting local SQLite engine
    if (authState.isChecking || authState.isEngineStarting) {
      return _wrapWithDesktopTitleBar(
        Scaffold(
          backgroundColor: c.background,
          body: Center(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: <Widget>[
                const BryfoLogo(size: 44),
                const SizedBox(height: 16),
                SizedBox(
                  width: 22,
                  height: 22,
                  child: CircularProgressIndicator(
                    strokeWidth: 2.2,
                    color: c.accent,
                  ),
                ),
                const SizedBox(height: 12),
                Text(
                  authState.isEngineStarting ? s.engineStarting : s.loading,
                  style: TextStyle(fontSize: 13, color: c.muted),
                ),
              ],
            ),
          ),
        ),
      );
    }

    // 4. Remote workspace login / 2FA / OIDC
    if (authState.isUnauthenticated || authState.isRequiresTotp) {
      return _wrapWithDesktopTitleBar(
        AuthScreen(onSwitchWorkspace: _openWorkspaceSwitcher),
      );
    }

    // 5. Authenticated Adaptive Mail Workspace
    final isRemote = !activeWorkspace.isLocal;
    final isAdmin = authState.user?.isAdmin ?? false;
    final isCloudBilling =
        activeWorkspace.isCloud && (authState.providers?.billingEnabled ?? false);

    return ProviderScope(
      overrides: [
        untrustedCertCallbackProvider.overrideWithValue(_handleUntrustedCert),
      ],
      child: MailWorkspaceShell(
        isAdmin: isAdmin,
        isCloudBilling: isCloudBilling,
        isRemoteWorkspace: isRemote,
        onOpenCompose: _openCompose,
        onOpenSettings: () => _openSettings(),
        onOpenSwitcher: _openWorkspaceSwitcher,
        onOpenMigration: _openMigration,
        onOpenSubscriptions: () => unawaited(showSubscriptionsDialog(context)),
        onOpenAdminWeb: isRemote
            ? () => unawaited(_openExternalPath(activeWorkspace.baseUrl, '/admin'))
            : null,
        onOpenBillingWeb: isCloudBilling
            ? () => unawaited(
                  _openExternalPath(activeWorkspace.baseUrl, '/account/subscription'),
                )
            : null,
        onLogout: () =>
            unawaited(ref.read(authControllerProvider.notifier).logout()),
        onSwitchWorkspaceIndex: (idx) =>
            unawaited(_selectWorkspaceByIndex(idx)),
        topBarBuilder: _isDesktop
            ? (_) => DesktopTitleBar(
                  onOpenWorkspaceSwitcher: _openWorkspaceSwitcher,
                  onReload: () => unawaited(
                    ref.read(mailControllerProvider.notifier).refreshAll(),
                  ),
                  onOpenSettings: () => _openSettings(),
                )
            : null,
        workspaceRailBuilder:
            (_isDesktop && shouldShowWorkspaceRail(settings, workspaces))
                ? (_) => WorkspaceRail(
                      onSelectWorkspace: (ws) =>
                          unawaited(_selectWorkspaceById(ws.id)),
                      onOpenSwitcher: _openWorkspaceSwitcher,
                      onQuickLocal: () => unawaited(_quickLaunchLocal()),
                      onReload: () => unawaited(
                        ref.read(mailControllerProvider.notifier).refreshAll(),
                      ),
                      onOpenSettings: () => _openSettings(),
                    )
                : null,
        aiSidebarBuilder: (ctx, activeThread, onClose) => AISidebarPanel(
          activeThreadId: activeThread?.thread.id,
          activeThreadSubject: activeThread?.thread.subject,
          onClose: onClose,
          onOpenMcpApprovals: _openMcpApproval,
        ),
        feedViewBuilder: (ctx) => FeedView(
          onOpenThread: (threadId) {
            final ctrl = ref.read(mailControllerProvider.notifier);
            unawaited(ctrl.selectTarget(const MailNavTarget.inbox()));
            unawaited(ctrl.selectThread(threadId));
          },
        ),
        digestsViewBuilder: (ctx) => DigestsView(
          onOpenThread: (threadId) {
            final ctrl = ref.read(mailControllerProvider.notifier);
            unawaited(ctrl.selectTarget(const MailNavTarget.inbox()));
            unawaited(ctrl.selectThread(threadId));
          },
        ),
        screenerViewBuilder: (ctx) => const ScreenerView(),
      ),
    );
  }
}
