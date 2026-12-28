import 'package:cookie_jar/cookie_jar.dart';
import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../cache/local_cache_db.dart';
import '../models/workspace_models.dart';
import '../network/bryfo_api_client.dart';
import '../network/bryfo_http_client.dart';
import '../network/bryfo_sse_client.dart';
import '../network/persistent_cookie_store.dart';
import '../network/server_discovery.dart';
import '../network/step_up_manager.dart';
import '../storage/client_settings.dart';
import '../storage/secure_key_store.dart';
import '../storage/workspace_store.dart';

/// Must be overridden at app startup in `ProviderScope(overrides: [...])`.
final workspaceStoreProvider = Provider<WorkspaceStore>((ref) {
  throw UnimplementedError(
    'workspaceStoreProvider must be overridden with a loaded WorkspaceStore.',
  );
});

/// Must be overridden at app startup in `ProviderScope(overrides: [...])`.
final localCacheDbProvider = Provider<LocalCacheDb>((ref) {
  throw UnimplementedError(
    'localCacheDbProvider must be overridden with an opened LocalCacheDb.',
  );
});

/// OS-keystore-backed secret manager (fail-closed local SQLite master key).
final secureKeyStoreProvider = Provider<SecureKeyStore>((ref) {
  return SecureKeyStore();
});

/// Per-workspace persistent cookie jar manager.
final persistentCookieStoreProvider = Provider<PersistentCookieStore>((ref) {
  return PersistentCookieStore();
});

/// In-memory 10-minute session-bound `X-Bryfo-Step-Up` token cache.
final stepUpManagerProvider = Provider<StepUpManager>((ref) {
  return StepUpManager();
});

/// Optional callback hook wired by UI layer to surface self-hosted TOFU dialogs.
final untrustedCertCallbackProvider =
    Provider<void Function(PendingUntrustedCert cert)?>((ref) => null);

/// Reactive notifier exposing all configured workspaces and active workspace ID.
class WorkspacesNotifier extends Notifier<List<WorkspaceConfig>> {
  @override
  List<WorkspaceConfig> build() {
    final store = ref.watch(workspaceStoreProvider);
    void listener() => state = store.workspaces;
    store.addListener(listener);
    ref.onDispose(() => store.removeListener(listener));
    return store.workspaces;
  }

  WorkspaceStore get _store => ref.read(workspaceStoreProvider);

  Future<WorkspaceConfig> upsertCloud({
    String? baseUrl,
    String name = 'Bryfo Cloud',
    String? userEmail,
    String? userDisplayName,
    String? serverVersion,
    bool activate = true,
  }) =>
      _store.upsertCloudWorkspace(
        baseUrl: baseUrl,
        name: name,
        userEmail: userEmail,
        userDisplayName: userDisplayName,
        serverVersion: serverVersion,
        activate: activate,
      );

  Future<WorkspaceConfig> upsertLocal(
    String url, {
    String name = 'Local',
    String? serverVersion,
    bool activate = true,
  }) =>
      _store.upsertLocalWorkspace(
        url,
        name: name,
        serverVersion: serverVersion,
        activate: activate,
      );

  Future<WorkspaceConfig> addSelfHosted({
    String? id,
    required String baseUrl,
    String? name,
    String? userEmail,
    String? userDisplayName,
    String? serverVersion,
    bool activate = true,
  }) =>
      _store.addSelfHostedWorkspace(
        id: id,
        baseUrl: baseUrl,
        name: name,
        userEmail: userEmail,
        userDisplayName: userDisplayName,
        serverVersion: serverVersion,
        activate: activate,
      );

  Future<void> removeWorkspace(String id) async {
    await _store.removeWorkspace(id);
    ref.read(stepUpManagerProvider).clear(id);
    ref.read(localCacheDbProvider).clearWorkspace(id);
    await ref.read(persistentCookieStoreProvider).clearWorkspaceCookies(id);
  }

  Future<void> setActive(String? id) => _store.setActiveWorkspace(id);
}

final workspacesProvider =
    NotifierProvider<WorkspacesNotifier, List<WorkspaceConfig>>(
  WorkspacesNotifier.new,
);

/// Reactive notifier exposing the currently active [WorkspaceConfig].
class ActiveWorkspaceNotifier extends Notifier<WorkspaceConfig?> {
  @override
  WorkspaceConfig? build() {
    final store = ref.watch(workspaceStoreProvider);
    void listener() => state = store.activeWorkspace;
    store.addListener(listener);
    ref.onDispose(() => store.removeListener(listener));
    return store.activeWorkspace;
  }

  Future<void> select(String? workspaceId) =>
      ref.read(workspaceStoreProvider).setActiveWorkspace(workspaceId);
}

final activeWorkspaceProvider =
    NotifierProvider<ActiveWorkspaceNotifier, WorkspaceConfig?>(
  ActiveWorkspaceNotifier.new,
);

/// Reactive notifier exposing persisted [ClientSettings].
class ClientSettingsNotifier extends Notifier<ClientSettings> {
  @override
  ClientSettings build() {
    final store = ref.watch(workspaceStoreProvider);
    void listener() => state = store.settings;
    store.addListener(listener);
    ref.onDispose(() => store.removeListener(listener));
    return store.settings;
  }

  Future<void> update(ClientSettings next) =>
      ref.read(workspaceStoreProvider).updateSettings(next);

  Future<void> updateWith(ClientSettings Function(ClientSettings current) fn) =>
      update(fn(state));
}

final clientSettingsProvider =
    NotifierProvider<ClientSettingsNotifier, ClientSettings>(
  ClientSettingsNotifier.new,
);

/// Server discovery helper wired to [workspaceStoreProvider] for TOFU pins.
final serverDiscoveryProvider = Provider<ServerDiscoveryService>((ref) {
  final store = ref.watch(workspaceStoreProvider);
  return ServerDiscoveryService(workspaceStore: store);
});

/// Lazily initializes the [PersistCookieJar] for the active workspace.
///
/// Only watches `workspace.id` so metadata updates (`lastConnectedAt`,
/// `userDisplayName`, `serverVersion`) never recreate the jar or tear down
/// active HTTP connections.
final activeCookieJarProvider = FutureProvider<CookieJar?>((ref) async {
  final workspaceId = ref.watch(activeWorkspaceProvider.select((w) => w?.id));
  if (workspaceId == null) return null;
  final cookieStore = ref.watch(persistentCookieStoreProvider);
  return cookieStore.jarFor(workspaceId);
});

/// Configured [Dio] instance bound to the active workspace's connection identity
/// `(id, kind, baseUrl)`.
final activeDioProvider = Provider<Dio?>((ref) {
  final endpoint = ref.watch(
    activeWorkspaceProvider.select(
      (w) => w == null ? null : (id: w.id, kind: w.kind, baseUrl: w.baseUrl),
    ),
  );
  if (endpoint == null) return null;

  final workspace = ref.read(activeWorkspaceProvider);
  if (workspace == null) return null;

  final cookieJarAsync = ref.watch(activeCookieJarProvider);
  final cookieJar = cookieJarAsync.asData?.value;
  if (cookieJar == null) return null;

  final store = ref.watch(workspaceStoreProvider);
  final stepUp = ref.watch(stepUpManagerProvider);
  final onUntrustedCert = ref.watch(untrustedCertCallbackProvider);

  final dio = createBryfoDio(
    workspace: workspace,
    workspaceStore: store,
    cookieJar: cookieJar,
    stepUpManager: stepUp,
    localeProvider: () {
      final lang = ref.read(clientSettingsProvider).lang;
      return lang == 'system' ? '' : lang;
    },
    onUntrustedCert: onUntrustedCert,
  );
  ref.onDispose(() => dio.close(force: false));
  return dio;
});

/// Typed [BryfoApiClient] bound to the active workspace.
final apiClientProvider = Provider<BryfoApiClient?>((ref) {
  final endpoint = ref.watch(
    activeWorkspaceProvider.select(
      (w) => w == null ? null : (id: w.id, baseUrl: w.baseUrl),
    ),
  );
  final dio = ref.watch(activeDioProvider);
  if (endpoint == null || dio == null) return null;
  final stepUp = ref.watch(stepUpManagerProvider);
  return BryfoApiClient(
    dio: dio,
    baseUrl: endpoint.baseUrl,
    workspaceId: endpoint.id,
    stepUpManager: stepUp,
  );
});

/// Streaming [BryfoSseClient] bound to the active workspace.
final sseClientProvider = Provider<BryfoSseClient?>((ref) {
  final dio = ref.watch(activeDioProvider);
  if (dio == null) return null;
  final client = BryfoSseClient(dio);
  ref.onDispose(client.dispose);
  return client;
});
