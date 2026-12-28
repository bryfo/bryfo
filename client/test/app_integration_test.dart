import 'dart:async';
import 'dart:io';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:bryfo_client/app/app.dart';
import 'package:bryfo_client/core/cache/local_cache_db.dart';
import 'package:bryfo_client/core/engine/local_engine_interface.dart';
import 'package:bryfo_client/core/network/persistent_cookie_store.dart';
import 'package:bryfo_client/core/providers/core_providers.dart';
import 'package:bryfo_client/core/storage/workspace_store.dart';
import 'package:bryfo_client/features/auth/auth_controller.dart';
import 'package:bryfo_client/features/onboarding/onboarding_screen.dart';
import 'package:bryfo_client/features/workspaces/workspaces.dart';

class _FailingLocalEngine implements LocalEngineController {
  final _ctrl = StreamController<LocalEngineSnapshot>.broadcast();
  LocalEngineSnapshot _snap = const LocalEngineSnapshot(
    state: LocalEngineState.stopped,
  );

  @override
  LocalEngineSnapshot get currentStatus => _snap;

  @override
  Stream<LocalEngineSnapshot> get statusStream => _ctrl.stream;

  @override
  bool get isRunning => false;

  @override
  Future<LocalEngineSnapshot> start({int preferredPort = 18470}) async {
    _snap = const LocalEngineSnapshot(
      state: LocalEngineState.error,
      error: 'Simulated SQLite sidecar launch failure',
    );
    _ctrl.add(_snap);
    throw StateError('Simulated SQLite sidecar launch failure');
  }

  @override
  Future<LocalEngineSnapshot> restart({int preferredPort = 18470}) =>
      start(preferredPort: preferredPort);

  @override
  Future<LocalEngineSnapshot> stop() async => _snap;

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
      throw StateError('not running');

  @override
  Future<List<String>> getRecentLogs() async => const <String>[
        '[ERROR] Simulated SQLite sidecar launch failure',
      ];

  @override
  Future<void> dispose() => _ctrl.close();
}

void main() {
  late Directory tempDir;

  setUp(() {
    tempDir = Directory.systemTemp.createTempSync('bryfo_app_int_');
  });

  tearDown(() {
    if (tempDir.existsSync()) {
      tempDir.deleteSync(recursive: true);
    }
  });

  testWidgets('boots cleanly to OnboardingScreen on first launch', (tester) async {
    tester.view.physicalSize = const Size(1280, 820);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);

    final store = WorkspaceStore.inMemory();
    final cache = LocalCacheDb.inMemory();
    addTearDown(cache.close);

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          workspaceStoreProvider.overrideWithValue(store),
          localCacheDbProvider.overrideWithValue(cache),
          persistentCookieStoreProvider.overrideWithValue(
            PersistentCookieStore(baseDirectory: tempDir),
          ),
        ],
        child: const BryfoApp(enablePlatformBridges: false),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byType(OnboardingScreen), findsOneWidget);
  });

  testWidgets('surfaces LocalEngineErrorView when local sidecar fails instead of hanging',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 820);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);

    final store = WorkspaceStore.inMemory();
    await store.upsertLocalWorkspace('http://127.0.0.1:18470');
    await store.setOnboardingCompleted(true);
    final cache = LocalCacheDb.inMemory();
    addTearDown(cache.close);
    final engine = _FailingLocalEngine();
    addTearDown(engine.dispose);

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          workspaceStoreProvider.overrideWithValue(store),
          localCacheDbProvider.overrideWithValue(cache),
          persistentCookieStoreProvider.overrideWithValue(
            PersistentCookieStore(baseDirectory: tempDir),
          ),
          localEngineControllerProvider.overrideWithValue(engine),
        ],
        child: const BryfoApp(enablePlatformBridges: false),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byType(LocalEngineErrorView), findsOneWidget);
    expect(find.textContaining('Simulated SQLite sidecar launch failure'), findsOneWidget);
  });
}
