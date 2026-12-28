import 'dart:async';

import 'package:bryfo_client/core/cache/local_cache_db.dart';
import 'package:bryfo_client/core/engine/local_engine_interface.dart';
import 'package:bryfo_client/core/l10n/l10n.dart';
import 'package:bryfo_client/core/models/models.dart';
import 'package:bryfo_client/core/network/api_error.dart';
import 'package:bryfo_client/core/network/bryfo_api_client.dart';
import 'package:bryfo_client/core/network/step_up_manager.dart';
import 'package:bryfo_client/core/platform/update_checker.dart';
import 'package:bryfo_client/core/providers/core_providers.dart';
import 'package:bryfo_client/core/storage/workspace_store.dart';
import 'package:bryfo_client/core/theme/theme.dart';
import 'package:bryfo_client/features/settings/settings.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:mocktail/mocktail.dart';

class _MockApiClient extends Mock implements BryfoApiClient {}

class _FakeLocalEngine implements LocalEngineController {
  _FakeLocalEngine(this._status);

  LocalEngineSnapshot _status;
  final _ctrl = StreamController<LocalEngineSnapshot>.broadcast();
  int startCalls = 0;
  int restartCalls = 0;
  int stopCalls = 0;
  List<String> logs = const [
    '[INFO] Local SQLite engine listening on 127.0.0.1:18470',
    '[INFO] FTS5 index ready',
  ];

  @override
  LocalEngineSnapshot get currentStatus => _status;

  @override
  Stream<LocalEngineSnapshot> get statusStream => _ctrl.stream;

  @override
  bool get isRunning => _status.isRunning;

  void _emit(LocalEngineSnapshot next) {
    _status = next;
    _ctrl.add(next);
  }

  @override
  Future<LocalEngineSnapshot> start({int preferredPort = 18470}) async {
    startCalls++;
    _emit(
      LocalEngineSnapshot(
        state: LocalEngineState.running,
        port: preferredPort,
        url: 'http://127.0.0.1:$preferredPort',
        mcpUrl: 'http://127.0.0.1:$preferredPort/mcp',
        dataDir: '/tmp/bryfo-test',
      ),
    );
    return _status;
  }

  @override
  Future<LocalEngineSnapshot> restart({int preferredPort = 18470}) async {
    restartCalls++;
    return start(preferredPort: preferredPort);
  }

  @override
  Future<LocalEngineSnapshot> stop() async {
    stopCalls++;
    _emit(const LocalEngineSnapshot.stopped(dataDir: '/tmp/bryfo-test'));
    return _status;
  }

  @override
  Future<void> pause() async {}

  @override
  Future<void> resume() async {}

  @override
  Future<void> trimMemory() async {}

  @override
  Future<int> syncNow() async => 0;

  @override
  Future<LocalBootstrapResult> bootstrapSessionCookie() async =>
      const LocalBootstrapResult(
        baseUrl: 'http://127.0.0.1:18470',
        sessionCookieValue: 'tok',
        rawSetCookieHeader: 'bryfo_session=tok',
      );

  @override
  Future<List<String>> getRecentLogs() async => logs;

  @override
  Future<void> dispose() async {
    await _ctrl.close();
  }
}

void _setFallbackValues() {
  registerFallbackValue(const MailRuleInput(name: 'fallback'));
  registerFallbackValue(const UserAIConfigUpdate());
  registerFallbackValue(const UserPrivacyOverlay());
}

Widget _wrapApp(
  Widget child, {
  required WorkspaceStore store,
  required StepUpManager stepUp,
  BryfoSkin skin = BryfoSkin.contrast,
  Brightness brightness = Brightness.light,
}) {
  return ProviderScope(
    overrides: [
      workspaceStoreProvider.overrideWithValue(store),
      localCacheDbProvider.overrideWithValue(LocalCacheDb.inMemory()),
      stepUpManagerProvider.overrideWithValue(stepUp),
    ],
    child: MaterialApp(
      theme: BryfoThemes.build(skin, brightness),
      home: child,
    ),
  );
}

void main() {
  setUpAll(_setFallbackValues);

  late _MockApiClient api;
  late WorkspaceStore store;
  late StepUpManager stepUp;

  setUp(() {
    api = _MockApiClient();
    store = WorkspaceStore.inMemory(
      trustedCerts: {
        'mail.example.com:443': TrustedCertPin(
          hostPort: 'mail.example.com:443',
          sha256Fingerprint: 'aabbccddeeff00112233445566778899',
          trustedAt: DateTime.utc(2026, 12, 1),
        ),
      },
    );
    stepUp = StepUpManager();
    when(() => api.workspaceId).thenReturn('ws_test');
    when(() => api.baseUrl).thenReturn('https://bryfo.example');

    // Sensible defaults for Accounts panel on initial load
    when(() => api.listAccounts()).thenAnswer((_) async => const []);
    when(() => api.listProviderPresets()).thenAnswer((_) async => const []);
    when(() => api.listMailOAuthProviders()).thenAnswer((_) async => const []);
    when(() => api.getAliasProvider()).thenAnswer(
      (_) async => const PrivacyAliasProviderView(
        configured: false,
        hasApiKey: false,
      ),
    );
    when(() => api.listLabels()).thenAnswer((_) async => const []);
  });

  testWidgets('SettingsScreen desktop renders grouped rail and switches tabs',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() => tester.view.resetPhysicalSize());

    await tester.pumpWidget(
      _wrapApp(
        SettingsScreen(
          apiClientOverride: api,
          stepUpManagerOverride: stepUp,
          strings: AppStrings.en,
          isAdmin: true,
          onOpenAdminWeb: () {},
          onOpenBillingWeb: () {},
        ),
        store: store,
        stepUp: stepUp,
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Mail & AI'), findsOneWidget);
    expect(find.text('Account & Security'), findsOneWidget);
    expect(find.text('App & Local Engine'), findsOneWidget);
    expect(find.text('Mail Accounts'), findsOneWidget);
    expect(find.text(AppStrings.en.openAdminInBrowser), findsOneWidget);
    expect(find.text(AppStrings.en.openBillingInBrowser), findsOneWidget);

    await tester.tap(find.text(AppStrings.en.manageLabels));
    await tester.pumpAndSettle();
    verify(() => api.listLabels()).called(1);
    expect(find.text('No labels yet'), findsOneWidget);
  });

  testWidgets('SettingsScreen mobile renders menu list and pushes panel route',
      (tester) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() => tester.view.resetPhysicalSize());

    await tester.pumpWidget(
      _wrapApp(
        SettingsScreen(
          apiClientOverride: api,
          stepUpManagerOverride: stepUp,
          strings: AppStrings.en,
        ),
        store: store,
        stepUp: stepUp,
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Mail & AI'), findsOneWidget);
    expect(find.byIcon(Icons.chevron_right_rounded), findsWidgets);

    await tester.tap(find.text(AppStrings.en.manageLabels));
    await tester.pumpAndSettle();

    expect(find.text('No labels yet'), findsOneWidget);
  });

  testWidgets(
      'RulesAndPrivacyPanel supports AI rule generation pre-fill and trusted senders',
      (tester) async {
    when(() => api.listRules()).thenAnswer(
      (_) async => const [
        MailRule(
          id: 'r1',
          name: 'Archive Dependabot',
          priority: 10,
          enabled: true,
          matchMode: 'all',
          conditions: [
            MailRuleCondition(
              field: 'from',
              operator: 'contains',
              value: 'dependabot',
            ),
          ],
          actions: [MailRuleAction(type: 'archive')],
        ),
      ],
    );
    when(() => api.listTrustedSenders()).thenAnswer(
      (_) async => const [
        TrustedSender(
          id: 'ts1',
          senderPattern: '@example.com',
          createdAt: '2026-12-01T00:00:00Z',
        ),
      ],
    );
    when(() => api.generateMailRule(any())).thenAnswer(
      (_) async => const MailRuleInput(
        name: 'GitHub Digest',
        priority: 20,
        enabled: true,
        matchMode: 'any',
        conditions: [
          MailRuleCondition(
            field: 'from',
            operator: 'ends_with',
            value: 'github.com',
          ),
        ],
        actions: [MailRuleAction(type: 'mark_read')],
      ),
    );
    when(() => api.createRule(any())).thenAnswer(
      (_) async => const MailRule(
        id: 'r2',
        name: 'GitHub Digest',
        priority: 20,
        enabled: true,
        matchMode: 'any',
      ),
    );

    await tester.pumpWidget(
      _wrapApp(
        Scaffold(
          body: RulesAndPrivacyPanel(
            apiClient: api,
            strings: AppStrings.en,
          ),
        ),
        store: store,
        stepUp: stepUp,
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Archive Dependabot'), findsOneWidget);
    expect(find.text('@example.com'), findsOneWidget);

    await tester.enterText(
      find.byType(TextField).first,
      'Mark github.com emails read',
    );
    await tester.tap(find.text('Generate'));
    await tester.pumpAndSettle();

    verify(() => api.generateMailRule('Mark github.com emails read')).called(1);
    expect(find.text('Create mail rule'), findsOneWidget);
    expect(find.text('GitHub Digest'), findsOneWidget);

    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    verify(() => api.createRule(any())).called(1);
  });

  testWidgets(
      'MyAISettingsPanel probes BYOK models, explains BYOK_SSRF_BLOCKED, and learns style',
      (tester) async {
    when(() => api.getMyAIConfig()).thenAnswer(
      (_) async => (
        config: const UserAIConfig(
          mode: 'byok',
          allowByok: true,
          byokBaseUrl: 'https://api.example.com/v1',
          byokHasApiKey: true,
        ),
        siteModels: const <AIModelOption>[],
      ),
    );

    when(
      () => api.probeMyBYOKModels(
        baseUrl: 'http://127.0.0.1:11434/v1',
        apiKey: any(named: 'apiKey'),
        userAgent: any(named: 'userAgent'),
      ),
    ).thenThrow(
      const BryfoApiException(
        statusCode: 400,
        code: 'BYOK_SSRF_BLOCKED',
        message: 'blocked',
      ),
    );

    when(
      () => api.probeMyBYOKModels(
        baseUrl: 'https://api.example.com/v1',
        apiKey: any(named: 'apiKey'),
        userAgent: any(named: 'userAgent'),
      ),
    ).thenAnswer(
      (_) async => const {
        'models': ['gpt-4o-mini', 'gpt-4.1'],
      },
    );

    when(() => api.learnMyWritingStyle()).thenAnswer(
      (_) async => (
        profile: 'Concise, warm, and direct.',
        sampleCount: 12,
        enabled: true,
      ),
    );

    await tester.pumpWidget(
      _wrapApp(
        Scaffold(
          body: MyAISettingsPanel(
            apiClient: api,
            strings: AppStrings.en,
          ),
        ),
        store: store,
        stepUp: stepUp,
      ),
    );
    await tester.pumpAndSettle();

    // Probe valid public URL
    await tester.tap(find.text('Probe Models'));
    await tester.pumpAndSettle();
    expect(find.text('Probe succeeded: 2 models discovered'), findsOneWidget);

    // Probe blocked loopback URL
    await tester.enterText(
      find.widgetWithText(TextField, 'BYOK Base URL'),
      'http://127.0.0.1:11434/v1',
    );
    await tester.tap(find.text('Probe Models'));
    await tester.pumpAndSettle();
    expect(find.textContaining('BYOK_SSRF_BLOCKED'), findsOneWidget);

    // Learn writing style
    final learnBtn = find.text('Learn My Writing Style');
    await tester.ensureVisible(learnBtn);
    await tester.tap(learnBtn);
    await tester.pumpAndSettle();
    expect(find.text('Concise, warm, and direct.'), findsOneWidget);
    expect(find.text('Analyzed 12 samples'), findsOneWidget);
  });

  testWidgets(
      'AccountSecurityPanel handles TOTP setup QR, MCP token Step-Up, and Dual-Impact delete modal',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() => tester.view.resetPhysicalSize());

    const user = User(
      id: 'u1',
      email: 'alice@example.com',
      displayName: 'Alice',
      role: 'member',
      isActive: true,
      totpEnabled: false,
      hasPassword: true,
      createdAt: '2026-01-01T00:00:00Z',
    );

    when(() => api.me()).thenAnswer((_) async => user);
    when(() => api.listPasskeys()).thenAnswer(
      (_) async => const PasskeyListResponse(
        rpId: 'bryfo.example',
        passkeyUserId: 'pu1',
        passkeys: [
          PasskeyInfo(
            id: 'pk1',
            credentialId: 'cred1',
            name: 'YubiKey 5',
            cloneWarning: true,
            createdAt: '2026-06-01T00:00:00Z',
          ),
        ],
      ),
    );
    when(() => api.listSessions()).thenAnswer(
      (_) async => const [
        UserSession(
          sessionIdHash: 'sh1',
          userId: 'u1',
          ipAddress: '203.0.113.10',
          lastUsedIp: '203.0.113.10',
          userAgent: 'Bryfo Linux',
          loginMethod: 'password',
          createdAt: '2026-12-01T00:00:00Z',
          lastActiveAt: '2026-12-28T00:00:00Z',
          expiresAt: '2027-01-05T00:00:00Z',
          isCurrent: true,
        ),
      ],
    );
    when(() => api.listApiTokens()).thenAnswer((_) async => const []);
    when(() => api.setupTotp()).thenAnswer(
      (_) async => const TOTPSetupResponse(
        secret: 'JBSWY3DPEHPK3PXP',
        otpauthUrl: 'otpauth://totp/Bryfo:alice@example.com?secret=JBSWY3DPEHPK3PXP',
      ),
    );
    when(
      () => api.verifyStepUp(
        password: 'correct-password',
        totpCode: null,
      ),
    ).thenAnswer((_) async => (token: 'stepup_tok_123', expiresIn: 600));
    when(
      () => api.createApiToken(
        name: any(named: 'name'),
        scope: any(named: 'scope'),
        applyPrivacyFilter: any(named: 'applyPrivacyFilter'),
      ),
    ).thenAnswer(
      (_) async => (
        token: 'bryfo_mcp_raw_secret_token',
        record: const APIToken(
          id: 'tok1',
          name: 'Cursor Agent',
          tokenPrefix: 'bryfo_mcp_',
          scope: 'confirm_write',
          applyPrivacyFilter: true,
          createdAt: '2026-12-28T00:00:00Z',
        ),
      ),
    );

    await tester.pumpWidget(
      _wrapApp(
        Scaffold(
          body: AccountSecurityPanel(
            apiClient: api,
            stepUpManager: stepUp,
            strings: AppStrings.en,
          ),
        ),
        store: store,
        stepUp: stepUp,
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('YubiKey 5'), findsOneWidget);
    expect(find.text(AppStrings.en.passkeyCloneWarning), findsOneWidget);

    // Start TOTP setup -> shows secret key
    await tester.tap(find.text('Set up 2FA'));
    await tester.pumpAndSettle();
    expect(find.text('JBSWY3DPEHPK3PXP'), findsOneWidget);

    // Create MCP token -> triggers Step-Up dialog -> shows one-time token
    final createBtn = find.text('Create');
    await tester.ensureVisible(createBtn);
    await tester.tap(createBtn);
    await tester.pumpAndSettle();

    expect(find.text(AppStrings.en.stepUpTitle), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, AppStrings.en.passwordLabel),
      'correct-password',
    );
    await tester.tap(find.text(AppStrings.en.stepUpVerify));
    await tester.pumpAndSettle();

    expect(find.text('Create MCP API Token'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Token name'),
      'Cursor Agent',
    );
    await tester.tap(find.text('Create').last);
    await tester.pumpAndSettle();

    expect(find.text('bryfo_mcp_raw_secret_token'), findsOneWidget);
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();

    // Open Delete Account Dual-Impact modal
    final deleteBtn = find.text(AppStrings.en.deleteAccountTitle);
    await tester.ensureVisible(deleteBtn);
    await tester.tap(deleteBtn);
    await tester.pumpAndSettle();

    expect(find.text(AppStrings.en.deleteAccountCloudCheck), findsOneWidget);
    expect(find.text(AppStrings.en.deleteAccountLocalCheck), findsOneWidget);
  });

  testWidgets(
      'ClientSettingsPanel renders skin picker, desktop tray, local engine logs, and update check',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 1200);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() => tester.view.resetPhysicalSize());

    final engine = _FakeLocalEngine(
      const LocalEngineSnapshot(
        state: LocalEngineState.running,
        port: 18470,
        url: 'http://127.0.0.1:18470',
        mcpUrl: 'http://127.0.0.1:18470/mcp',
        dataDir: '/tmp/bryfo-test',
      ),
    );
    addTearDown(engine.dispose);

    await tester.pumpWidget(
      _wrapApp(
        Scaffold(
          body: ClientSettingsPanel(
            localEngine: engine,
            platformOverride: TargetPlatform.linux,
            currentVersion: '0.4.0',
            onCheckUpdates: () async => const UpdateCheckResult(
              status: UpdateCheckStatus.updateAvailable,
              currentVersion: '0.4.0',
              latestVersion: '0.5.0',
              releaseUrl: 'https://github.com/bryfo/bryfo/releases/tag/v0.5.0',
            ),
            strings: AppStrings.en,
          ),
        ),
        store: store,
        stepUp: stepUp,
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Desktop Behavior'), findsOneWidget);
    expect(find.text('Local SQLite Engine'), findsOneWidget);
    expect(find.text('mail.example.com:443'), findsOneWidget);

    // Open logs dialog
    await tester.tap(find.text('View Recent Logs'));
    await tester.pumpAndSettle();
    expect(find.textContaining('FTS5 index ready'), findsOneWidget);
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();

    // Check for updates
    final checkBtn = find.text(AppStrings.en.clientCheckUpdates);
    await tester.ensureVisible(checkBtn);
    await tester.tap(checkBtn);
    await tester.pumpAndSettle();
    expect(find.text('New version available: v0.5.0'), findsOneWidget);

    // Switch skin via ThemeSkinPicker swatch tooltip
    await tester.tap(find.bySemanticsLabel(AppStrings.en.skinGlass));
    await tester.pumpAndSettle();
    expect(store.settings.skin, 'glass');

    // Verify mobile background sync appears on Android
    await tester.pumpWidget(
      _wrapApp(
        Scaffold(
          body: ClientSettingsPanel(
            localEngine: engine,
            platformOverride: TargetPlatform.android,
            strings: AppStrings.en,
          ),
        ),
        store: store,
        stepUp: stepUp,
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text(AppStrings.en.clientBackgroundSync), findsOneWidget);
    expect(find.text('Desktop Behavior'), findsNothing);
  });
}
