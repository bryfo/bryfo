import 'dart:convert';
import 'dart:io';

import 'package:bryfo_client/core/platform/app_updater.dart';
import 'package:bryfo_client/core/platform/mobile_updater_bridge.dart';
import 'package:bryfo_client/core/platform/update_checker.dart';
import 'package:bryfo_client/core/providers/core_providers.dart';
import 'package:bryfo_client/core/storage/workspace_store.dart';
import 'package:bryfo_client/core/theme/theme.dart';
import 'package:bryfo_client/features/updates/update_dialog.dart';
import 'package:crypto/crypto.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:path/path.dart' as p;

class _FakeMobileUpdaterBridge extends MobileUpdaterBridge {
  _FakeMobileUpdaterBridge({
    this.canInstall = true,
  });

  bool canInstall;
  final List<String> installedPaths = <String>[];
  int openedSettingsCount = 0;

  @override
  Future<List<String>> getSupportedAbis() async => const <String>[
    'arm64-v8a',
    'armeabi-v7a',
  ];

  @override
  Future<bool> canRequestPackageInstalls() async => canInstall;

  @override
  Future<bool> openInstallUnknownAppsSettings() async {
    openedSettingsCount++;
    return true;
  }

  @override
  Future<MobileApkInstallResult> installApk(String filePath) async {
    installedPaths.add(filePath);
    if (!canInstall) return MobileApkInstallResult.needsPermission;
    return MobileApkInstallResult.launched;
  }
}

List<ReleaseAsset> _sampleReleaseAssets({String version = '0.5.0'}) => [
  ReleaseAsset(
    name: 'Bryfo-$version-android-arm64-v8a.apk',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-android-arm64-v8a.apk',
    sizeBytes: 26700000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-android-universal.apk',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-android-universal.apk',
    sizeBytes: 52800000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-linux-x86_64.AppImage',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-linux-x86_64.AppImage',
    sizeBytes: 27180000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-linux-aarch64.AppImage',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-linux-aarch64.AppImage',
    sizeBytes: 25560000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-linux-amd64.deb',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-linux-amd64.deb',
    sizeBytes: 23120000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-linux-arm64.deb',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-linux-arm64.deb',
    sizeBytes: 21800000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-linux-x64.tar.gz',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-linux-x64.tar.gz',
    sizeBytes: 29260000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-win-x64-setup.exe',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-win-x64-setup.exe',
    sizeBytes: 24390000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-win-x64-portable.zip',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-win-x64-portable.zip',
    sizeBytes: 32960000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-mac-universal.dmg',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-mac-universal.dmg',
    sizeBytes: 66010000,
  ),
  ReleaseAsset(
    name: 'Bryfo-$version-mac-universal.zip',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/Bryfo-$version-mac-universal.zip',
    sizeBytes: 57720000,
  ),
  ReleaseAsset(
    name: 'SHA256SUMS-android.txt',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/SHA256SUMS-android.txt',
    sizeBytes: 290,
  ),
  ReleaseAsset(
    name: 'SHA256SUMS-desktop.txt',
    downloadUrl:
        'https://github.com/bryfo/bryfo/releases/download/v$version/SHA256SUMS-desktop.txt',
    sizeBytes: 968,
  ),
];

String _releasePayloadJson(
  String version,
  List<ReleaseAsset> assets, {
  String body = '### Fixed\n- Faster updates',
}) {
  return jsonEncode({
    'tag_name': 'v$version',
    'html_url': 'https://github.com/bryfo/bryfo/releases/tag/v$version',
    'body': body,
    'assets': [
      for (final a in assets)
        {
          'name': a.name,
          'browser_download_url': a.downloadUrl,
          'size': a.sizeBytes,
        },
    ],
  });
}

void main() {
  group('Update asset matching, SHA256SUMS & HTTPS allowlist', () {
    test('parseSha256Sums parses standard and binary-mode manifests', () {
      const digestA =
          'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';
      const digestB =
          'BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB';
      final parsed = parseSha256Sums('''
# comment line
$digestA  Bryfo-0.5.0-android-arm64-v8a.apk
$digestB *./dir/Bryfo-0.5.0-win-x64-setup.exe
invalid line
''');
      expect(parsed['Bryfo-0.5.0-android-arm64-v8a.apk'], digestA);
      expect(parsed['Bryfo-0.5.0-win-x64-setup.exe'], digestB.toLowerCase());
      expect(parsed.length, 2);
    });

    test('isAllowedUpdateDownloadUri enforces HTTPS GitHub release hosts only', () {
      expect(
        isAllowedUpdateDownloadUri(
          Uri.parse('https://github.com/bryfo/bryfo/releases/download/v0.5.0/a.apk'),
        ),
        isTrue,
      );
      expect(
        isAllowedUpdateDownloadUri(
          Uri.parse('https://objects.githubusercontent.com/github-production-release-asset/foo'),
        ),
        isTrue,
      );
      expect(
        isAllowedUpdateDownloadUri(
          Uri.parse('https://release-assets.githubusercontent.com/foo'),
        ),
        isTrue,
      );
      // Reject HTTP, untrusted domains, and loopback/private hosts
      expect(
        isAllowedUpdateDownloadUri(
          Uri.parse('http://github.com/bryfo/bryfo/releases/download/v0.5.0/a.apk'),
        ),
        isFalse,
      );
      expect(
        isAllowedUpdateDownloadUri(Uri.parse('https://evil.example/a.apk')),
        isFalse,
      );
      expect(
        isAllowedUpdateDownloadUri(Uri.parse('https://169.254.169.254/latest')),
        isFalse,
      );
    });

    test('selectUpdateAsset matches exact binary across Android, Linux, Windows, macOS, iOS', () {
      final assets = _sampleReleaseAssets();

      // Android arm64 phone -> smaller arm64-v8a APK
      final androidArm64 = selectUpdateAsset(
        assets,
        const UpdatePlatformEnvironment(
          os: 'android',
          arch: 'arm64',
          androidAbis: ['arm64-v8a', 'armeabi-v7a'],
        ),
      );
      expect(androidArm64?.asset.name, 'Bryfo-0.5.0-android-arm64-v8a.apk');
      expect(androidArm64?.checksumAsset?.name, 'SHA256SUMS-android.txt');
      expect(androidArm64?.installKind, UpdateInstallKind.androidApk);

      // Android x86_64 emulator -> universal APK (not arm64-v8a!)
      final androidX86 = selectUpdateAsset(
        assets,
        const UpdatePlatformEnvironment(
          os: 'android',
          arch: 'x64',
          androidAbis: ['x86_64', 'arm64-v8a'],
        ),
      );
      expect(androidX86?.asset.name, 'Bryfo-0.5.0-android-universal.apk');
      expect(androidX86?.installKind, UpdateInstallKind.androidApk);

      // Linux x64 AppImage -> x86_64.AppImage
      final linuxAppImage = selectUpdateAsset(
        assets,
        const UpdatePlatformEnvironment(
          os: 'linux',
          arch: 'x64',
          appImagePath: '/home/user/Bryfo.AppImage',
        ),
      );
      expect(linuxAppImage?.asset.name, 'Bryfo-0.5.0-linux-x86_64.AppImage');
      expect(linuxAppImage?.checksumAsset?.name, 'SHA256SUMS-desktop.txt');
      expect(linuxAppImage?.installKind, UpdateInstallKind.linuxAppImage);

      // Linux arm64 .deb -> arm64.deb
      final linuxArmDeb = selectUpdateAsset(
        assets,
        const UpdatePlatformEnvironment(
          os: 'linux',
          arch: 'arm64',
          isDebInstalled: true,
        ),
      );
      expect(linuxArmDeb?.asset.name, 'Bryfo-0.5.0-linux-arm64.deb');
      expect(linuxArmDeb?.installKind, UpdateInstallKind.linuxDeb);

      // Windows x64 -> Inno Setup setup.exe
      final winSetup = selectUpdateAsset(
        assets,
        const UpdatePlatformEnvironment(
          os: 'windows',
          arch: 'x64',
          isWindowsInstalled: true,
        ),
      );
      expect(winSetup?.asset.name, 'Bryfo-0.5.0-win-x64-setup.exe');
      expect(winSetup?.installKind, UpdateInstallKind.windowsInstaller);

      // macOS universal -> .dmg
      final macDmg = selectUpdateAsset(
        assets,
        const UpdatePlatformEnvironment(os: 'macos', arch: 'arm64'),
      );
      expect(macDmg?.asset.name, 'Bryfo-0.5.0-mac-universal.dmg');
      expect(macDmg?.installKind, UpdateInstallKind.macosDmg);

      // iOS -> null (falls back to external release page)
      final ios = selectUpdateAsset(
        assets,
        const UpdatePlatformEnvironment(os: 'ios', arch: 'arm64'),
      );
      expect(ios, isNull);
    });
  });

  group('AppUpdaterController end-to-end flows', () {
    late Directory tempDir;

    setUp(() async {
      tempDir = await Directory.systemTemp.createTemp('bryfo_updater_test_');
    });

    tearDown(() async {
      if (await tempDir.exists()) {
        await tempDir.delete(recursive: true);
      }
    });

    test('Android flow verifies SHA-256, handles unknown-apps permission, and resumes install', () async {
      final apkBytes = utf8.encode('FAKE-ANDROID-APK-PAYLOAD-0.5.0');
      final expectedDigest = sha256.convert(apkBytes).toString();
      final assets = [
        ReleaseAsset(
          name: 'Bryfo-0.5.0-android-arm64-v8a.apk',
          downloadUrl:
              'https://github.com/bryfo/bryfo/releases/download/v0.5.0/Bryfo-0.5.0-android-arm64-v8a.apk',
          sizeBytes: apkBytes.length,
        ),
        const ReleaseAsset(
          name: 'SHA256SUMS-android.txt',
          downloadUrl:
              'https://github.com/bryfo/bryfo/releases/download/v0.5.0/SHA256SUMS-android.txt',
          sizeBytes: 120,
        ),
      ];
      final bridge = _FakeMobileUpdaterBridge(canInstall: false);
      final store = WorkspaceStore.inMemory(onboardingCompleted: true);

      final container = ProviderContainer(
        overrides: [
          workspaceStoreProvider.overrideWithValue(store),
          appUpdaterProvider.overrideWith(
            () => AppUpdaterController(
              checker: UpdateChecker(
                fetchJson: (_) async => _releasePayloadJson('0.5.0', assets),
              ),
              mobileBridge: bridge,
              detectEnvironment: () async => const UpdatePlatformEnvironment(
                os: 'android',
                arch: 'arm64',
                androidAbis: ['arm64-v8a'],
              ),
              resolveUpdatesDir: () async => tempDir,
              fileDownloader: (uri, savePath, {required cancelToken, required onProgress}) async {
                onProgress(apkBytes.length ~/ 2, apkBytes.length);
                await File(savePath).writeAsBytes(apkBytes);
                onProgress(apkBytes.length, apkBytes.length);
              },
              textFetcher: (_) async =>
                  '$expectedDigest  Bryfo-0.5.0-android-arm64-v8a.apk\n',
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      final ctrl = container.read(appUpdaterProvider.notifier);
      await ctrl.checkForUpdates(currentVersion: '0.4.1', manual: true);
      expect(container.read(appUpdaterProvider).phase, AppUpdatePhase.available);

      final downloaded = await ctrl.downloadUpdate();
      expect(downloaded, isTrue);
      final ready = container.read(appUpdaterProvider);
      expect(ready.phase, AppUpdatePhase.readyToInstall);
      expect(ready.checksumVerified, isTrue);
      expect(ready.verifiedSha256, expectedDigest);
      expect(File(ready.downloadedFilePath!).existsSync(), isTrue);

      // First install attempt needs REQUEST_INSTALL_PACKAGES permission
      final firstInstall = await ctrl.installDownloadedUpdate();
      expect(firstInstall, isFalse);
      expect(
        container.read(appUpdaterProvider).phase,
        AppUpdatePhase.needsInstallPermission,
      );

      // User grants permission in Android Settings & returns to Bryfo
      await ctrl.openAndroidInstallPermissionSettings();
      expect(bridge.openedSettingsCount, 1);
      bridge.canInstall = true;
      await ctrl.resumeInstallIfPermissionGranted();

      expect(
        container.read(appUpdaterProvider).phase,
        AppUpdatePhase.installerLaunched,
      );
      expect(bridge.installedPaths.length, 2);
    });

    test('fails closed and deletes partial file on SHA-256 mismatch', () async {
      final tamperedBytes = utf8.encode('TAMPERED-PAYLOAD');
      const expectedDigest =
          '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef';
      final assets = [
        ReleaseAsset(
          name: 'Bryfo-0.5.0-win-x64-setup.exe',
          downloadUrl:
              'https://github.com/bryfo/bryfo/releases/download/v0.5.0/Bryfo-0.5.0-win-x64-setup.exe',
          sizeBytes: tamperedBytes.length,
        ),
        const ReleaseAsset(
          name: 'SHA256SUMS-desktop.txt',
          downloadUrl:
              'https://github.com/bryfo/bryfo/releases/download/v0.5.0/SHA256SUMS-desktop.txt',
          sizeBytes: 120,
        ),
      ];
      final store = WorkspaceStore.inMemory(onboardingCompleted: true);

      final container = ProviderContainer(
        overrides: [
          workspaceStoreProvider.overrideWithValue(store),
          appUpdaterProvider.overrideWith(
            () => AppUpdaterController(
              checker: UpdateChecker(
                fetchJson: (_) async => _releasePayloadJson('0.5.0', assets),
              ),
              detectEnvironment: () async => const UpdatePlatformEnvironment(
                os: 'windows',
                arch: 'x64',
                isWindowsInstalled: true,
              ),
              resolveUpdatesDir: () async => tempDir,
              fileDownloader: (uri, savePath, {required cancelToken, required onProgress}) async {
                await File(savePath).writeAsBytes(tamperedBytes);
              },
              textFetcher: (_) async =>
                  '$expectedDigest  Bryfo-0.5.0-win-x64-setup.exe\n',
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      final ctrl = container.read(appUpdaterProvider.notifier);
      await ctrl.checkForUpdates(currentVersion: '0.4.1', manual: true);
      final ok = await ctrl.downloadUpdate();

      expect(ok, isFalse);
      final st = container.read(appUpdaterProvider);
      expect(st.phase, AppUpdatePhase.error);
      expect(st.errorMessage, contains('SHA-256 integrity check failed'));
      expect(st.downloadedFilePath, isNull);
      // Both .part and final file must be absent
      expect(tempDir.listSync(), isEmpty);
    });

    test('Linux AppImage atomically replaces binary, stops sidecar first, launches, then exits', () async {
      final appImageFile = File(p.join(tempDir.path, 'Bryfo.AppImage'));
      await appImageFile.writeAsString('OLD-APPIMAGE');

      final newBytes = utf8.encode('NEW-APPIMAGE-0.5.0');
      final digest = sha256.convert(newBytes).toString();
      final assets = [
        ReleaseAsset(
          name: 'Bryfo-0.5.0-linux-x86_64.AppImage',
          downloadUrl:
              'https://github.com/bryfo/bryfo/releases/download/v0.5.0/Bryfo-0.5.0-linux-x86_64.AppImage',
          sizeBytes: newBytes.length,
        ),
        const ReleaseAsset(
          name: 'SHA256SUMS-desktop.txt',
          downloadUrl:
              'https://github.com/bryfo/bryfo/releases/download/v0.5.0/SHA256SUMS-desktop.txt',
          sizeBytes: 120,
        ),
      ];

      final events = <String>[];
      final store = WorkspaceStore.inMemory(onboardingCompleted: true);

      final container = ProviderContainer(
        overrides: [
          workspaceStoreProvider.overrideWithValue(store),
          appUpdaterProvider.overrideWith(
            () => AppUpdaterController(
              checker: UpdateChecker(
                fetchJson: (_) async => _releasePayloadJson('0.5.0', assets),
              ),
              detectEnvironment: () async => UpdatePlatformEnvironment(
                os: 'linux',
                arch: 'x64',
                appImagePath: appImageFile.path,
              ),
              resolveUpdatesDir: () async =>
                  Directory(p.join(tempDir.path, 'cache')),
              fileDownloader: (uri, savePath, {required cancelToken, required onProgress}) async {
                await File(savePath).writeAsBytes(newBytes);
              },
              textFetcher: (_) async =>
                  '$digest  Bryfo-0.5.0-linux-x86_64.AppImage\n',
              processStarter: (exe, args) async {
                events.add('launch:$exe');
              },
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      final ctrl = container.read(appUpdaterProvider.notifier);
      ctrl.setLifecycleHooks(
        onPrepareForRestart: () async => events.add('stop-sidecar'),
        onExitApp: () async => events.add('exit-app'),
      );

      await ctrl.checkForUpdates(currentVersion: '0.4.1', manual: true);
      expect(await ctrl.downloadUpdate(), isTrue);
      expect(await ctrl.installDownloadedUpdate(), isTrue);

      // Verify atomic binary swap and exact safe shutdown/relaunch ordering
      expect(await appImageFile.readAsString(), 'NEW-APPIMAGE-0.5.0');
      expect(events, [
        'stop-sidecar',
        'launch:${appImageFile.path}',
        'exit-app',
      ]);
    });

    test('respects autoCheckUpdates toggle, 12h throttle, and skipLatestVersion', () async {
      var fetchCount = 0;
      var currentTime = DateTime.utc(2026, 12, 29, 10, 0, 0);
      final assets = _sampleReleaseAssets();
      final store = WorkspaceStore.inMemory(onboardingCompleted: true);

      final container = ProviderContainer(
        overrides: [
          workspaceStoreProvider.overrideWithValue(store),
          appUpdaterProvider.overrideWith(
            () => AppUpdaterController(
              checker: UpdateChecker(
                fetchJson: (_) async {
                  fetchCount++;
                  return _releasePayloadJson('0.5.0', assets);
                },
              ),
              detectEnvironment: () async => const UpdatePlatformEnvironment(
                os: 'macos',
                arch: 'arm64',
              ),
              resolveUpdatesDir: () async => tempDir,
              now: () => currentTime,
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      final ctrl = container.read(appUpdaterProvider.notifier);

      // 1. Auto check runs once and surfaces prompt
      await ctrl.checkForUpdates(currentVersion: '0.4.1', manual: false);
      expect(fetchCount, 1);
      expect(container.read(appUpdaterProvider).shouldPromptUser, isTrue);

      // 2. Second auto check 1 hour later is throttled (within 12h window)
      currentTime = currentTime.add(const Duration(hours: 1));
      await ctrl.checkForUpdates(currentVersion: '0.4.1', manual: false);
      expect(fetchCount, 1);

      // 3. Skipping v0.5.0 persists setting and hides startup prompt after 13h
      await ctrl.skipLatestVersion();
      expect(store.settings.skippedUpdateVersion, '0.5.0');
      currentTime = currentTime.add(const Duration(hours: 13));
      await ctrl.checkForUpdates(currentVersion: '0.4.1', manual: false);
      expect(fetchCount, 2);
      expect(container.read(appUpdaterProvider).shouldPromptUser, isFalse);

      // 4. Manual check still shows update regardless of throttle or skip
      await ctrl.checkForUpdates(currentVersion: '0.4.1', manual: true);
      expect(fetchCount, 3);
      expect(container.read(appUpdaterProvider).phase, AppUpdatePhase.available);

      // 5. Turning off autoCheckUpdates prevents background checks
      await store.updateSettings(
        store.settings.copyWith(autoCheckUpdates: false),
      );
      currentTime = currentTime.add(const Duration(hours: 24));
      await ctrl.checkForUpdates(currentVersion: '0.4.1', manual: false);
      expect(fetchCount, 3);
    });

    testWidgets('AppUpdateDialog renders release notes, downloads, verifies SHA-256, and invokes installer', (tester) async {
      final apkBytes = utf8.encode('WIDGET-TEST-APK');
      final digest = sha256.convert(apkBytes).toString();
      final assets = [
        ReleaseAsset(
          name: 'Bryfo-0.5.0-android-arm64-v8a.apk',
          downloadUrl:
              'https://github.com/bryfo/bryfo/releases/download/v0.5.0/Bryfo-0.5.0-android-arm64-v8a.apk',
          sizeBytes: apkBytes.length,
        ),
        const ReleaseAsset(
          name: 'SHA256SUMS-android.txt',
          downloadUrl:
              'https://github.com/bryfo/bryfo/releases/download/v0.5.0/SHA256SUMS-android.txt',
          sizeBytes: 100,
        ),
      ];
      final bridge = _FakeMobileUpdaterBridge(canInstall: true);
      final store = WorkspaceStore.inMemory(onboardingCompleted: true);

      late ProviderContainer container;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            workspaceStoreProvider.overrideWithValue(store),
            appUpdaterProvider.overrideWith(
              () => AppUpdaterController(
                checker: UpdateChecker(
                  fetchJson: (_) async => _releasePayloadJson(
                    '0.5.0',
                    assets,
                    body: 'Added automatic in-app downloads!',
                  ),
                ),
                mobileBridge: bridge,
                detectEnvironment: () async => const UpdatePlatformEnvironment(
                  os: 'android',
                  arch: 'arm64',
                  androidAbis: ['arm64-v8a'],
                ),
                resolveUpdatesDir: () async => tempDir,
                fileDownloader: (uri, savePath, {required cancelToken, required onProgress}) async {
                  await File(savePath).writeAsBytes(apkBytes);
                },
                textFetcher: (_) async =>
                    '$digest  Bryfo-0.5.0-android-arm64-v8a.apk\n',
              ),
            ),
          ],
          child: Consumer(
            builder: (context, ref, _) {
              container = ProviderScope.containerOf(context);
              return MaterialApp(
                locale: const Locale('en'),
                theme: BryfoThemes.build(BryfoSkin.contrast, Brightness.light),
                home: const Scaffold(body: AppUpdateDialog()),
              );
            },
          ),
        ),
      );

      tester.view.physicalSize = const Size(800, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(() => tester.view.resetPhysicalSize());

      await tester.runAsync(() async {
        await container
            .read(appUpdaterProvider.notifier)
            .checkForUpdates(currentVersion: '0.4.1', manual: true);
      });
      await tester.pumpAndSettle();

      expect(find.text('Update Available: v0.5.0'), findsOneWidget);
      expect(find.text('Bryfo-0.5.0-android-arm64-v8a.apk'), findsOneWidget);
      expect(find.textContaining('Added automatic in-app downloads!'), findsOneWidget);

      await tester.tap(find.text('Download & Update'));
      for (var i = 0; i < 40; i++) {
        await tester.pump();
        if (container.read(appUpdaterProvider).phase ==
                AppUpdatePhase.installerLaunched ||
            container.read(appUpdaterProvider).phase == AppUpdatePhase.error) {
          break;
        }
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 25)),
        );
      }
      await tester.pumpAndSettle();

      expect(
        container.read(appUpdaterProvider).phase,
        AppUpdatePhase.installerLaunched,
        reason: container.read(appUpdaterProvider).errorMessage,
      );
      expect(find.text('SHA-256 verified'), findsOneWidget);
      expect(bridge.installedPaths, hasLength(1));
    });
  });
}
