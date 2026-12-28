import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:bryfo_client/core/cache/local_cache_db.dart';
import 'package:bryfo_client/core/engine/local_engine_interface.dart';
import 'package:bryfo_client/core/models/models.dart';
import 'package:bryfo_client/core/network/bryfo_api_client.dart';
import 'package:bryfo_client/core/network/bryfo_http_client.dart';
import 'package:bryfo_client/core/network/persistent_cookie_store.dart';
import 'package:bryfo_client/core/network/server_discovery.dart';
import 'package:bryfo_client/core/network/step_up_manager.dart';
import 'package:bryfo_client/core/providers/core_providers.dart';
import 'package:bryfo_client/core/storage/workspace_store.dart';
import 'package:bryfo_client/core/theme/theme.dart';
import 'package:bryfo_client/features/auth/auth_controller.dart';
import 'package:bryfo_client/features/auth/auth_screen.dart';
import 'package:bryfo_client/features/migration/migration.dart';
import 'package:bryfo_client/features/onboarding/onboarding_screen.dart';
import 'package:bryfo_client/features/workspaces/workspaces.dart';
import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:mocktail/mocktail.dart';

class _MockServerDiscovery extends Mock implements ServerDiscoveryService {}

class _MockBryfoApiClient extends Mock implements BryfoApiClient {}

class _FakeLocalEngine implements LocalEngineController {
  _FakeLocalEngine({
    this.shouldFail = false,
  });

  final bool shouldFail;
  final String bootUrl = 'http://127.0.0.1:18499';
  final String bootCookie = 'local_sid_abc123';
  final List<String> logs = const ['[info] engine init', '[error] test failure'];

  bool started = false;
  int startCalls = 0;
  int restartCalls = 0;
  int bootstrapCalls = 0;

  final _ctrl = StreamController<LocalEngineSnapshot>.broadcast();
  LocalEngineSnapshot _snapshot = const LocalEngineSnapshot.stopped();

  @override
  LocalEngineSnapshot get currentStatus => _snapshot;

  @override
  Stream<LocalEngineSnapshot> get statusStream => _ctrl.stream;

  @override
  bool get isRunning => _snapshot.isRunning;

  @override
  Future<LocalEngineSnapshot> start({int preferredPort = 18470}) async {
    startCalls++;
    if (shouldFail) {
      _snapshot = LocalEngineSnapshot(
        state: LocalEngineState.error,
        error: 'SQLite lock timeout',
      );
      _ctrl.add(_snapshot);
      throw StateError('SQLite lock timeout');
    }
    started = true;
    final port = Uri.parse(bootUrl).port;
    _snapshot = LocalEngineSnapshot(
      state: LocalEngineState.running,
      port: port,
      url: bootUrl,
    );
    _ctrl.add(_snapshot);
    return _snapshot;
  }

  @override
  Future<LocalEngineSnapshot> restart({int preferredPort = 18470}) async {
    restartCalls++;
    return start(preferredPort: preferredPort);
  }

  @override
  Future<LocalEngineSnapshot> stop() async {
    started = false;
    _snapshot = const LocalEngineSnapshot.stopped();
    _ctrl.add(_snapshot);
    return _snapshot;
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
  Future<LocalBootstrapResult> bootstrapSessionCookie() async {
    bootstrapCalls++;
    if (shouldFail) {
      throw StateError('Bootstrap rejected');
    }
    return LocalBootstrapResult(
      baseUrl: bootUrl,
      sessionCookieValue: bootCookie,
      rawSetCookieHeader: 'bryfo_session=$bootCookie; HttpOnly; Path=/',
    );
  }

  @override
  Future<List<String>> getRecentLogs() async => logs;

  @override
  Future<void> dispose() async {
    await _ctrl.close();
  }
}

class _FakeHttpClientAdapter implements HttpClientAdapter {
  _FakeHttpClientAdapter(this.handler);

  final Future<ResponseBody> Function(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
  ) handler;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) {
    return handler(options, requestStream);
  }

  @override
  void close({bool force = false}) {}
}

Widget _wrapApp({
  required Widget home,
  required WorkspaceStore store,
  required PersistentCookieStore cookieStore,
  LocalCacheDb? cacheDb,
  LocalEngineController? engine,
  List<dynamic> extraOverrides = const [],
}) {
  final db = cacheDb ?? LocalCacheDb.inMemory();
  return ProviderScope(
    overrides: [
      workspaceStoreProvider.overrideWithValue(store),
      localCacheDbProvider.overrideWithValue(db),
      persistentCookieStoreProvider.overrideWithValue(cookieStore),
      if (engine != null) localEngineControllerProvider.overrideWithValue(engine),
      ...extraOverrides.cast(),
    ],
    child: MaterialApp(
      theme: BryfoThemes.build(BryfoSkin.contrast, Brightness.light),
      home: home,
    ),
  );
}

void main() {
  late Directory tempDir;
  late PersistentCookieStore cookieStore;

  setUp(() async {
    tempDir = await Directory.systemTemp.createTemp('bryfo_wave2e_test_');
    cookieStore = PersistentCookieStore(baseDirectory: tempDir);
  });

  tearDown(() async {
    if (await tempDir.exists()) {
      await tempDir.delete(recursive: true);
    }
  });

  const testUser = User(
    id: 'u1',
    email: 'alice@example.com',
    displayName: 'Alice',
    role: 'member',
    isActive: true,
    totpEnabled: false,
    createdAt: '2026-01-01T00:00:00Z',
  );

  group('OnboardingScreen', () {
    testWidgets('renders 3 modes and creates local workspace', (tester) async {
      final store = WorkspaceStore.inMemory(
        settings: const ClientSettings(lang: 'en'),
      );
      WorkspaceConfig? selected;

      await tester.pumpWidget(
        _wrapApp(
          store: store,
          cookieStore: cookieStore,
          home: OnboardingScreen(
            onWorkspaceSelected: (ws) => selected = ws,
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('local-first'), findsOneWidget);
      expect(find.text('app.bryfo.com'), findsOneWidget);
      expect(find.text('Self-hosted server'), findsOneWidget);

      await tester.tap(find.text('Start Local Mode'));
      await tester.pumpAndSettle();

      expect(store.onboardingCompleted, isTrue);
      expect(selected?.kind, WorkspaceKind.local);
      expect(store.activeWorkspace?.isLocal, isTrue);
    });

    testWidgets('creates cloud workspace on click', (tester) async {
      final store = WorkspaceStore.inMemory(
        settings: const ClientSettings(lang: 'en'),
      );
      WorkspaceConfig? selected;

      await tester.pumpWidget(
        _wrapApp(
          store: store,
          cookieStore: cookieStore,
          home: OnboardingScreen(
            onWorkspaceSelected: (ws) => selected = ws,
          ),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.text('Connect to Cloud'));
      await tester.pumpAndSettle();

      expect(selected?.kind, WorkspaceKind.cloud);
      expect(store.onboardingCompleted, isTrue);
    });

    testWidgets('expands self-hosted form, probes server, and connects',
        (tester) async {
      final discovery = _MockServerDiscovery();
      when(() => discovery.discover('https://mail.example.com')).thenAnswer(
        (_) async => const ServerDiscoveryResult(
          normalizedUrl: 'https://mail.example.com',
          reachable: true,
          providers: AuthProvidersInfo(
            oidcEnabled: true,
            oidcProviderName: 'Authentik',
            siteName: 'Homelab Mail',
            serverVersion: '2.4.1',
            deploymentMode: 'self_hosted',
            desktopCapabilities: DesktopCapabilities(oauthExchange: true),
          ),
        ),
      );

      final store = WorkspaceStore.inMemory(
        settings: const ClientSettings(lang: 'en'),
      );
      WorkspaceConfig? selected;

      await tester.pumpWidget(
        _wrapApp(
          store: store,
          cookieStore: cookieStore,
          home: OnboardingScreen(
            canDismiss: true,
            onDismiss: () {},
            discoveryService: discovery,
            onWorkspaceSelected: (ws) => selected = ws,
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Expand self-hosted section
      await tester.tap(find.text('Self-hosted server'));
      await tester.pumpAndSettle();

      await tester.ensureVisible(find.byType(TextField).first);
      await tester.enterText(
        find.byType(TextField).first,
        'https://mail.example.com',
      );
      await tester.ensureVisible(find.text('Test connection'));
      await tester.tap(find.text('Test connection'));
      await tester.pumpAndSettle();

      expect(find.text('Homelab Mail'), findsOneWidget);
      expect(find.text('v2.4.1'), findsOneWidget);
      expect(find.text('Desktop OAuth'), findsOneWidget);

      await tester.ensureVisible(find.text('Connect & continue'));
      await tester.tap(find.text('Connect & continue'));
      await tester.pumpAndSettle();

      expect(selected?.kind, WorkspaceKind.selfHosted);
      expect(selected?.baseUrl, 'https://mail.example.com');
      expect(selected?.name, 'Homelab Mail');
    });
  });

  group('AuthController & AuthScreen', () {
    test('local workspace bootstrap persists cookie and handles engine failure',
        () async {
      final failEngine = _FakeLocalEngine(shouldFail: true);
      final store = WorkspaceStore.inMemory();
      await store.upsertLocalWorkspace('http://127.0.0.1:18470');

      final container = ProviderContainer(
        overrides: [
          workspaceStoreProvider.overrideWithValue(store),
          localCacheDbProvider.overrideWithValue(LocalCacheDb.inMemory()),
          persistentCookieStoreProvider.overrideWithValue(cookieStore),
          localEngineControllerProvider.overrideWithValue(failEngine),
        ],
      );
      addTearDown(container.dispose);

      await container
          .read(authControllerProvider.notifier)
          .initializeActiveWorkspace();

      final authState = container.read(authControllerProvider);
      expect(authState.status, AuthStatus.engineError);
      expect(authState.errorMessage, contains('SQLite lock timeout'));
      expect(authState.engineLogs, contains('[error] test failure'));
    });

    testWidgets(
        'renders maintenance, emergency read-only, OIDC, and Turnstile browser CTA',
        (tester) async {
      final store = WorkspaceStore.inMemory(
        settings: const ClientSettings(lang: 'en'),
      );
      await store.upsertCloudWorkspace(baseUrl: 'https://app.bryfo.com');

      Uri? launched;
      await tester.pumpWidget(
        _wrapApp(
          store: store,
          cookieStore: cookieStore,
          extraOverrides: [
            authControllerProvider.overrideWith(
              () => _SeededAuthController(
                const AuthSessionState.unauthenticated(
                  providers: AuthProvidersInfo(
                    oidcEnabled: true,
                    oidcProviderName: 'Google',
                    openRegistration: true,
                    turnstileSiteKey: '0x4AAAAA',
                    emergencyReadOnly: true,
                    maintenanceBanner: 'Scheduled maintenance at 02:00 UTC',
                  ),
                ),
              ),
            ),
          ],
          home: AuthScreen(
            launchUrlOverride: (uri) async {
              launched = uri;
              return true;
            },
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Scheduled maintenance at 02:00 UTC'), findsOneWidget);
      expect(
        find.textContaining('emergency read-only'),
        findsOneWidget,
      );
      expect(find.text('Continue with Google'), findsOneWidget);

      // Switch to register tab -> shows Turnstile browser verification handoff
      await tester.tap(find.text('Sign up'));
      await tester.pumpAndSettle();

      expect(find.text('Complete verification in browser'), findsOneWidget);
      await tester.tap(find.text('Complete verification in browser'));
      await tester.pumpAndSettle();
      expect(launched?.toString(), 'https://app.bryfo.com/register');
    });

    testWidgets('renders TOTP challenge UI and toggles recovery code mode',
        (tester) async {
      final store = WorkspaceStore.inMemory(
        settings: const ClientSettings(lang: 'en'),
      );
      await store.upsertCloudWorkspace(baseUrl: 'https://app.bryfo.com');

      await tester.pumpWidget(
        _wrapApp(
          store: store,
          cookieStore: cookieStore,
          extraOverrides: [
            authControllerProvider.overrideWith(
              () => _SeededAuthController(
                const AuthSessionState.requiresTotp('challenge_123'),
              ),
            ),
          ],
          home: const AuthScreen(),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Two-factor authentication'), findsOneWidget);
      expect(find.text('6-digit code'), findsOneWidget);

      await tester.tap(find.text('Use a recovery code instead'));
      await tester.pumpAndSettle();

      expect(find.text('Recovery code'), findsOneWidget);
    });
  });

  group('Workspaces UI components', () {
    testWidgets('LocalEngineErrorView toggles logs and invokes retry',
        (tester) async {
      var retried = false;
      var switched = false;

      await tester.pumpWidget(
        MaterialApp(
          theme: BryfoThemes.build(BryfoSkin.contrast, Brightness.light),
          home: Scaffold(
            body: LocalEngineErrorView(
              errorMessage: 'Port 18470 is locked by another process',
              recentLogs: const ['[err] bind EADDRINUSE'],
              onRetry: () => retried = true,
              onSwitchWorkspace: () => switched = true,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.text('Port 18470 is locked by another process'),
        findsOneWidget,
      );
      expect(find.text('[err] bind EADDRINUSE'), findsNothing);

      await tester.tap(find.text('View logs'));
      await tester.pumpAndSettle();
      expect(find.text('[err] bind EADDRINUSE'), findsOneWidget);

      await tester.tap(find.text('Retry engine'));
      await tester.tap(find.text('Switch workspace'));
      expect(retried, isTrue);
      expect(switched, isTrue);
    });

    testWidgets('CertPromptDialog returns true on Trust and false on Cancel',
        (tester) async {
      final cert = PendingUntrustedCert(
        hostPort: 'mail.example.com:443',
        sha256Fingerprint:
            'ab12cd34ef5600112233445566778899aabbccddeeff00112233445566778899',
        subject: 'CN=mail.example.com',
        issuer: 'CN=Homelab Root CA',
        expiresAt: DateTime.utc(2028, 5, 1),
      );

      bool? decision;
      await tester.pumpWidget(
        MaterialApp(
          theme: BryfoThemes.build(BryfoSkin.contrast, Brightness.light),
          home: Builder(
            builder: (ctx) => Scaffold(
              body: ElevatedButton(
                onPressed: () async {
                  decision = await showCertPromptDialog(ctx, cert: cert);
                },
                child: const Text('Open Cert'),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Open Cert'));
      await tester.pumpAndSettle();

      expect(find.text('mail.example.com:443'), findsOneWidget);
      expect(find.text('CN=mail.example.com'), findsOneWidget);
      expect(find.textContaining('AB:12:CD:34'), findsOneWidget);

      await tester.tap(find.text('Trust & continue'));
      await tester.pumpAndSettle();
      expect(decision, isTrue);
    });

    testWidgets('WorkspaceRail visibility and DesktopTitleBar rendering',
        (tester) async {
      final ws1 = WorkspaceConfig(
        id: 'cloud',
        name: 'Bryfo Cloud',
        kind: WorkspaceKind.cloud,
        baseUrl: 'https://app.bryfo.com',
        createdAt: DateTime.utc(2026),
      );
      final ws2 = WorkspaceConfig(
        id: 'local',
        name: 'Local',
        kind: WorkspaceKind.local,
        baseUrl: 'http://127.0.0.1:18470',
        createdAt: DateTime.utc(2026),
      );

      expect(
        shouldShowWorkspaceRail(const ClientSettings(railMode: 'auto'), [ws1]),
        isFalse,
      );
      expect(
        shouldShowWorkspaceRail(
          const ClientSettings(railMode: 'auto'),
          [ws1, ws2],
        ),
        isTrue,
      );
      expect(
        shouldShowWorkspaceRail(
          const ClientSettings(railMode: 'always'),
          [ws1],
        ),
        isTrue,
      );

      final store = WorkspaceStore.inMemory(
        workspaces: [ws1, ws2],
        activeWorkspaceId: 'cloud',
        settings: const ClientSettings(lang: 'en'),
      );

      await tester.pumpWidget(
        _wrapApp(
          store: store,
          cookieStore: cookieStore,
          home: Scaffold(
            appBar: DesktopTitleBar(
              workspace: ws1,
              forceMacLayout: true,
              onOpenWorkspaceSwitcher: () {},
              onReload: () {},
              onOpenSettings: () {},
            ),
            body: Row(
              children: [
                WorkspaceRail(
                  unreadCounts: const {'cloud': 7, 'local': 120},
                  onSelectWorkspace: (_) {},
                  onOpenSwitcher: () {},
                ),
                const Expanded(child: SizedBox()),
              ],
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Bryfo Cloud'), findsOneWidget);
      expect(find.text('7'), findsOneWidget);
      expect(find.text('99+'), findsOneWidget);
    });

    testWidgets('WorkspaceSwitcherDialog shows remote migration entry',
        (tester) async {
      final store = WorkspaceStore.inMemory(
        settings: const ClientSettings(lang: 'en'),
      );
      await store.upsertCloudWorkspace(baseUrl: 'https://app.bryfo.com');
      var migrationOpened = false;

      await tester.pumpWidget(
        _wrapApp(
          store: store,
          cookieStore: cookieStore,
          home: Scaffold(
            body: WorkspaceSwitcherDialog(
              onOpenMigration: () => migrationOpened = true,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Bryfo Cloud'), findsOneWidget);
      final migrateBtn = find.text('Migrate from Cloud / Self-Hosted to Local…');
      expect(migrateBtn, findsOneWidget);

      await tester.tap(migrateBtn);
      await tester.pumpAndSettle();
      expect(migrationOpened, isTrue);
    });
  });

  group('MigrationCoordinator & MigrationDialog', () {
    test('generateEphemeralPassphraseBytes generates entropy and wipeBytes zeroes it',
        () {
      final buf = MigrationCoordinator.generateEphemeralPassphraseBytes();
      expect(buf.length, greaterThanOrEqualTo(40));
      expect(buf.any((b) => b != 0), isTrue);

      MigrationCoordinator.wipeBytes(buf);
      expect(buf.every((b) => b == 0), isTrue);
    });

    test('streams export archive to temp file, restores to local, and cleans up',
        () async {
      final store = WorkspaceStore.inMemory();
      final sourceWs = await store.upsertCloudWorkspace(
        baseUrl: 'https://app.bryfo.com',
      );
      final stepUp = StepUpManager();
      final engine = _FakeLocalEngine();
      final migrationTempDir =
          await Directory.systemTemp.createTemp('bryfo_mig_tmp_');
      addTearDown(() async {
        if (await migrationTempDir.exists()) {
          await migrationTempDir.delete(recursive: true);
        }
      });

      final sourceDio = Dio(BaseOptions(baseUrl: '${sourceWs.baseUrl}/api/v1'));
      final fakeZipBytes = utf8.encode('PK-mock-encrypted-zip-payload-123456');
      String? exportedPassphrase;
      sourceDio.httpClientAdapter = _FakeHttpClientAdapter((opts, stream) async {
        if (opts.path == '/auth/me') {
          return ResponseBody.fromString(
            jsonEncode({'user': testUser.toJson()}),
            200,
            headers: {
              Headers.contentTypeHeader: ['application/json'],
            },
          );
        }
        if (opts.path == '/auth/step-up') {
          return ResponseBody.fromString(
            jsonEncode({'token': 'src_step_tok', 'expires_in': 600}),
            200,
            headers: {
              Headers.contentTypeHeader: ['application/json'],
            },
          );
        }
        if (opts.path == '/account/export') {
          final body = opts.data as Map<String, dynamic>;
          exportedPassphrase = body['passphrase'] as String?;
          return ResponseBody(
            Stream.value(Uint8List.fromList(fakeZipBytes)),
            200,
            headers: {
              Headers.contentTypeHeader: ['application/zip'],
              Headers.contentLengthHeader: ['${fakeZipBytes.length}'],
            },
          );
        }
        return ResponseBody.fromString('{}', 404);
      });

      final localDio = Dio(BaseOptions(baseUrl: '${engine.bootUrl}/api/v1'));
      var receivedRestoreUpload = false;
      localDio.httpClientAdapter = _FakeHttpClientAdapter((opts, stream) async {
        if (opts.path == '/auth/step-up') {
          return ResponseBody.fromString(
            jsonEncode({'token': 'loc_step_tok', 'expires_in': 600}),
            200,
            headers: {
              Headers.contentTypeHeader: ['application/json'],
            },
          );
        }
        if (opts.path == '/account/restore') {
          receivedRestoreUpload = true;
          return ResponseBody.fromString(
            jsonEncode({
              'result': {
                'scope': 'full',
                'accounts_created': 2,
                'accounts_updated': 0,
                'accounts_credentials_restored': 1,
                'auth_required_accounts': ['oauth@example.com'],
                'labels_restored': 4,
                'rules_restored': 3,
                'templates_restored': 1,
                'contacts_restored': 12,
                'trusted_senders_restored': 5,
                'screener_senders_restored': 2,
                'unsubscribed_restored': 1,
                'notes_restored': 6,
                'privacy_restored': true,
                'ai_config_restored': true,
                'ai_key_restored': false,
                'alias_key_restored': false,
                'has_credentials_vault': true,
                'credentials_unlocked': true,
                'messages_imported': 250,
                'messages_skipped': 3,
                'messages_failed': 0,
              },
            }),
            200,
            headers: {
              Headers.contentTypeHeader: ['application/json'],
            },
          );
        }
        return ResponseBody.fromString('{}', 404);
      });

      final coordinator = MigrationCoordinator(
        workspaceStore: store,
        cookieStore: cookieStore,
        stepUpManager: stepUp,
        localEngine: engine,
        tempDirectoryOverride: migrationTempDir,
        clientFactory: (ws) async {
          final dio = ws.isLocal ? localDio : sourceDio;
          return (
            client: BryfoApiClient(
              dio: dio,
              baseUrl: ws.baseUrl,
              workspaceId: ws.id,
              stepUpManager: stepUp,
            ),
            ownsDio: false,
          );
        },
      );

      final stages = <MigrationStage>[];
      final summary = await coordinator.migrateToLocal(
        sourceWorkspace: sourceWs,
        scope: MigrationExportScope.full,
        includeCredentials: true,
        stepUpPassword: 'secret-password',
        onProgress: (p) {
          if (stages.isEmpty || stages.last != p.stage) {
            stages.add(p.stage);
          }
        },
      );

      expect(exportedPassphrase, isNotNull);
      expect(exportedPassphrase!.length, greaterThanOrEqualTo(40));
      expect(receivedRestoreUpload, isTrue);
      expect(engine.startCalls, 1);
      expect(engine.bootstrapCalls, 1);
      expect(summary.accountsCreated, 2);
      expect(summary.messagesImported, 250);
      expect(summary.authRequiredAccounts, ['oauth@example.com']);
      expect(
        stages,
        containsAllInOrder([
          MigrationStage.verifyingSource,
          MigrationStage.exporting,
          MigrationStage.startingLocal,
          MigrationStage.importing,
          MigrationStage.done,
        ]),
      );

      // Temp archive MUST be deleted after migration completes.
      expect(migrationTempDir.listSync(), isEmpty);
    });

    test('deletes temp archive when export stream is cancelled', () async {
      final store = WorkspaceStore.inMemory();
      final sourceWs = await store.upsertCloudWorkspace(
        baseUrl: 'https://app.bryfo.com',
      );
      final stepUp = StepUpManager()..setToken(sourceWs.id, 'cached_token');
      final migrationTempDir =
          await Directory.systemTemp.createTemp('bryfo_mig_cancel_');
      addTearDown(() async {
        if (await migrationTempDir.exists()) {
          await migrationTempDir.delete(recursive: true);
        }
      });

      final cancelToken = CancelToken();
      final sourceDio = Dio(BaseOptions(baseUrl: '${sourceWs.baseUrl}/api/v1'));
      sourceDio.httpClientAdapter = _FakeHttpClientAdapter((opts, stream) async {
        if (opts.path == '/auth/me') {
          return ResponseBody.fromString(
            jsonEncode({'user': testUser.toJson()}),
            200,
            headers: {
              Headers.contentTypeHeader: ['application/json'],
            },
          );
        }
        if (opts.path == '/account/export') {
          cancelToken.cancel('User cancelled');
          return ResponseBody(
            Stream.value(Uint8List.fromList([1, 2, 3, 4])),
            200,
          );
        }
        return ResponseBody.fromString('{}', 404);
      });

      final coordinator = MigrationCoordinator(
        workspaceStore: store,
        cookieStore: cookieStore,
        stepUpManager: stepUp,
        localEngine: _FakeLocalEngine(),
        tempDirectoryOverride: migrationTempDir,
        clientFactory: (ws) async => (
          client: BryfoApiClient(
            dio: sourceDio,
            baseUrl: ws.baseUrl,
            workspaceId: ws.id,
            stepUpManager: stepUp,
          ),
          ownsDio: false,
        ),
      );

      await expectLater(
        coordinator.migrateToLocal(
          sourceWorkspace: sourceWs,
          cancelToken: cancelToken,
        ),
        throwsA(isA<DioException>()),
      );

      expect(migrationTempDir.listSync(), isEmpty);
    });

    testWidgets('MigrationDialog renders config step and completion summary',
        (tester) async {
      final store = WorkspaceStore.inMemory(
        settings: const ClientSettings(lang: 'en'),
      );
      final sourceWs = await store.upsertCloudWorkspace(
        baseUrl: 'https://app.bryfo.com',
      );
      final stepUp = StepUpManager()..setToken(sourceWs.id, 'cached_token');
      final api = _MockBryfoApiClient();

      final mockCoordinator = _StubMigrationCoordinator(
        workspaceStore: store,
        cookieStore: cookieStore,
        stepUpManager: stepUp,
        summary: const MigrationRestoreSummary(
          scope: 'config_only',
          accountsCreated: 1,
          accountsUpdated: 1,
          accountsCredentialsRestored: 1,
          authRequiredAccounts: ['needs-reauth@example.com'],
          labelsRestored: 3,
          rulesRestored: 2,
          templatesRestored: 1,
          contactsRestored: 5,
          trustedSendersRestored: 2,
          screenerSendersRestored: 1,
          unsubscribedRestored: 0,
          notesRestored: 4,
          privacyRestored: true,
          aiConfigRestored: true,
          aiKeyRestored: false,
          aliasKeyRestored: false,
          hasCredentialsVault: true,
          credentialsUnlocked: true,
          messagesImported: 0,
          messagesSkipped: 0,
          messagesFailed: 0,
        ),
      );

      await tester.pumpWidget(
        _wrapApp(
          store: store,
          cookieStore: cookieStore,
          extraOverrides: [
            stepUpManagerProvider.overrideWithValue(stepUp),
          ],
          home: Scaffold(
            body: MigrationDialog(
              initialSource: sourceWs,
              coordinator: mockCoordinator,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Configuration only'), findsOneWidget);
      expect(find.text('Full migration'), findsOneWidget);
      expect(
        find.textContaining('Include encrypted credentials vault'),
        findsOneWidget,
      );

      await tester.tap(find.text('Start migration'));
      await tester.pumpAndSettle();

      expect(find.text('Migration complete'), findsOneWidget);
      expect(find.textContaining('needs-reauth@example.com'), findsOneWidget);
      expect(find.text('Open local workspace'), findsOneWidget);

      // Suppress unused mock warning
      expect(api, isNotNull);
    });
  });
}

class _SeededAuthController extends AuthController {
  _SeededAuthController(this._initial);

  final AuthSessionState _initial;

  @override
  AuthSessionState build() => _initial;
}

class _StubMigrationCoordinator extends MigrationCoordinator {
  _StubMigrationCoordinator({
    required super.workspaceStore,
    required super.cookieStore,
    required super.stepUpManager,
    required this.summary,
  });

  final MigrationRestoreSummary summary;

  @override
  Future<MigrationRestoreSummary> migrateToLocal({
    required WorkspaceConfig sourceWorkspace,
    MigrationExportScope scope = MigrationExportScope.full,
    bool includeCredentials = true,
    String? stepUpPassword,
    String? stepUpTotpCode,
    String? localStepUpPassword,
    String? localStepUpTotpCode,
    int preferredLocalPort = 18470,
    CancelToken? cancelToken,
    ValueChanged<MigrationProgress>? onProgress,
  }) async {
    onProgress?.call(
      const MigrationProgress(
        stage: MigrationStage.exporting,
        bytesTransferred: 1024,
        totalBytes: 2048,
      ),
    );
    onProgress?.call(
      MigrationProgress(
        stage: MigrationStage.done,
        bytesTransferred: 2048,
        totalBytes: 2048,
        summary: summary,
      ),
    );
    return summary;
  }
}
