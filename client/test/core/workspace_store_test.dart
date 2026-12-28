import 'dart:convert';
import 'dart:io';

import 'package:bryfo_client/core/cache/local_cache_db.dart';
import 'package:bryfo_client/core/models/models.dart';
import 'package:bryfo_client/core/network/persistent_cookie_store.dart';
import 'package:bryfo_client/core/providers/core_providers.dart';
import 'package:bryfo_client/core/storage/secure_key_store.dart';
import 'package:bryfo_client/core/storage/workspace_store.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

class _FakeSecureStorageAdapter implements SecureStorageAdapter {
  final Map<String, String> data = {};
  bool throwOnRead = false;

  @override
  Future<void> delete(String key) async => data.remove(key);

  @override
  Future<String?> read(String key) async {
    if (throwOnRead) throw Exception('keystore locked');
    return data[key];
  }

  @override
  Future<void> write(String key, String value) async => data[key] = value;
}

void main() {
  group('WorkspaceStore', () {
    test('manages cloud, local, self-hosted workspaces and cert pins', () async {
      final store = WorkspaceStore.inMemory();
      expect(store.workspaces, isEmpty);
      expect(store.activeWorkspace, isNull);

      final cloud = await store.upsertCloudWorkspace(
        userEmail: 'alice@example.com',
      );
      expect(cloud.kind, WorkspaceKind.cloud);
      expect(cloud.baseUrl, 'https://app.bryfo.com');
      expect(store.activeWorkspaceId, cloud.id);

      final local = await store.upsertLocalWorkspace('http://127.0.0.1:18470/');
      expect(local.kind, WorkspaceKind.local);
      expect(local.baseUrl, 'http://127.0.0.1:18470');
      expect(store.activeWorkspaceId, local.id);

      final sh = await store.addSelfHostedWorkspace(
        baseUrl: 'https://mail.corp.example/',
        name: 'Corp',
      );
      expect(sh.kind, WorkspaceKind.selfHosted);
      expect(sh.baseUrl, 'https://mail.corp.example');
      expect(store.workspaces.length, 3);

      // TLS cert pinning
      await store.trustCert(
        hostPort: 'MAIL.CORP.EXAMPLE:443',
        sha256Fingerprint: 'AA:BB:CC:11:22:33',
        subject: 'CN=mail.corp.example',
      );
      expect(store.isCertTrusted('mail.corp.example:443', 'aabbcc112233'), true);
      expect(store.isCertTrusted('mail.corp.example:443', 'deadbeef'), false);

      await store.removeTrustedCert('mail.corp.example:443');
      expect(store.isCertTrusted('mail.corp.example:443', 'aabbcc112233'), false);

      await store.removeWorkspace(sh.id);
      expect(store.workspaces.length, 2);
      expect(store.activeWorkspaceId, cloud.id);
    });

    test('persists across SharedPreferences reload', () async {
      SharedPreferences.setMockInitialValues({});
      final sp = await SharedPreferences.getInstance();
      final store1 = await WorkspaceStore.load(sp);
      await store1.upsertCloudWorkspace(userEmail: 'alice@example.com');
      await store1.setOnboardingCompleted(true);
      await store1.updateSettings(
        store1.settings.copyWith(lang: 'zh-CN', syncIntervalMinutes: 30),
      );
      await store1.trustCert(
        hostPort: 'self.example:8443',
        sha256Fingerprint: '01:23:45:67',
      );

      final store2 = await WorkspaceStore.load(sp);
      expect(store2.onboardingCompleted, true);
      expect(store2.activeWorkspace?.userEmail, 'alice@example.com');
      expect(store2.settings.lang, 'zh-CN');
      expect(store2.settings.syncIntervalMinutes, 30);
      expect(store2.isCertTrusted('self.example:8443', '01234567'), true);
    });
  });

  group('SecureKeyStore fail-closed behavior', () {
    late Directory tmpDir;

    setUp(() async {
      tmpDir = await Directory.systemTemp.createTemp('bryfo_key_test_');
    });

    tearDown(() async {
      if (await tmpDir.exists()) {
        await tmpDir.delete(recursive: true);
      }
    });

    test('creates 32-byte key on first launch and reuses it', () async {
      final adapter = _FakeSecureStorageAdapter();
      final sentinel = File('${tmpDir.path}/master.key.sentinel');
      final store = SecureKeyStore(
        adapter: adapter,
        masterKeySentinelFile: sentinel,
      );

      final key1 = await store.getOrCreateMasterKey();
      expect(base64Decode(key1).length, 32);
      expect(await sentinel.exists(), true);

      final key2 = await store.getOrCreateMasterKey();
      expect(key2, key1);
    });

    test('fails closed when sentinel exists but keystore entry is missing',
        () async {
      final adapter = _FakeSecureStorageAdapter();
      final sentinel = File('${tmpDir.path}/master.key.sentinel');
      await sentinel.writeAsString('v1');

      final store = SecureKeyStore(
        adapter: adapter,
        masterKeySentinelFile: sentinel,
      );

      await expectLater(
        () => store.getOrCreateMasterKey(),
        throwsA(isA<SecureKeyStoreException>()),
      );
      expect(adapter.data, isEmpty);
    });

    test('fails closed when keystore read throws', () async {
      final adapter = _FakeSecureStorageAdapter()..throwOnRead = true;
      final store = SecureKeyStore(adapter: adapter);

      await expectLater(
        () => store.getOrCreateMasterKey(),
        throwsA(isA<SecureKeyStoreException>()),
      );
    });

    test('fails closed when stored key is corrupted', () async {
      final adapter = _FakeSecureStorageAdapter();
      adapter.data[SecureKeyStore.masterKeyStorageSlot] = 'not-32-bytes';
      final store = SecureKeyStore(adapter: adapter);

      await expectLater(
        () => store.getOrCreateMasterKey(),
        throwsA(isA<SecureKeyStoreException>()),
      );
    });
  });

  group('activeDioProvider lifecycle', () {
    test('does not recreate or close Dio when workspace metadata updates',
        () async {
      final tmpDir = await Directory.systemTemp.createTemp('bryfo_dio_life_');
      final cacheDb = LocalCacheDb.inMemory();
      try {
        final store = WorkspaceStore.inMemory(onboardingCompleted: true);
        final ws = await store.upsertLocalWorkspace('http://127.0.0.1:18470');
        final cookieStore = PersistentCookieStore(baseDirectory: tmpDir);

        final container = ProviderContainer(
          overrides: [
            workspaceStoreProvider.overrideWithValue(store),
            localCacheDbProvider.overrideWithValue(cacheDb),
            persistentCookieStoreProvider.overrideWithValue(cookieStore),
          ],
        );
        addTearDown(container.dispose);

        await container.read(activeCookieJarProvider.future);
        final dio1 = container.read(activeDioProvider);
        expect(dio1, isNotNull);

        // Updating non-endpoint metadata must NOT dispose/recreate Dio.
        await store.updateWorkspace(
          ws.copyWith(
            userEmail: 'local@bryfo.local',
            userDisplayName: 'Local User',
            serverVersion: '0.4.0',
            lastConnectedAt: DateTime.now().toUtc(),
          ),
        );
        final dio2 = container.read(activeDioProvider);
        expect(identical(dio1, dio2), isTrue);

        // Changing baseUrl MUST rebuild Dio cleanly.
        await store.upsertLocalWorkspace('http://127.0.0.1:18471');
        final dio3 = container.read(activeDioProvider);
        expect(dio3, isNotNull);
        expect(identical(dio1, dio3), isFalse);
        expect(dio3!.options.baseUrl, 'http://127.0.0.1:18471/api/v1');
      } finally {
        cacheDb.close();
        if (await tmpDir.exists()) {
          await tmpDir.delete(recursive: true);
        }
      }
    });
  });
}
