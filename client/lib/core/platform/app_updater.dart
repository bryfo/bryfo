import 'dart:async';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:path/path.dart' as p;
import 'package:path_provider/path_provider.dart';

import '../providers/core_providers.dart';
import 'mobile_updater_bridge.dart';
import 'update_checker.dart';

/// Lifecycle phase of an in-app client update check / download / install flow.
enum AppUpdatePhase {
  idle,
  checking,
  upToDate,
  available,
  downloading,
  verifying,
  readyToInstall,
  needsInstallPermission,
  installing,
  installerLaunched,
  error,
}

/// Immutable state exposed by [AppUpdaterController].
@immutable
class AppUpdateState {
  const AppUpdateState({
    this.phase = AppUpdatePhase.idle,
    this.currentVersion = '',
    this.latestVersion,
    this.releaseUrl,
    this.notes,
    this.selectedAsset,
    this.checksumAsset,
    this.installKind = UpdateInstallKind.externalReleasePage,
    this.receivedBytes = 0,
    this.totalBytes = 0,
    this.bytesPerSecond = 0,
    this.downloadedFilePath,
    this.verifiedSha256,
    this.checksumVerified = false,
    this.statusDetail,
    this.errorMessage,
    this.dismissedBanner = false,
    this.isManualCheck = false,
  });

  final AppUpdatePhase phase;
  final String currentVersion;
  final String? latestVersion;
  final String? releaseUrl;
  final String? notes;
  final ReleaseAsset? selectedAsset;
  final ReleaseAsset? checksumAsset;
  final UpdateInstallKind installKind;
  final int receivedBytes;
  final int totalBytes;
  final double bytesPerSecond;
  final String? downloadedFilePath;
  final String? verifiedSha256;
  final bool checksumVerified;
  final String? statusDetail;
  final String? errorMessage;
  final bool dismissedBanner;
  final bool isManualCheck;

  bool get hasUpdate =>
      latestVersion != null &&
      phase != AppUpdatePhase.idle &&
      phase != AppUpdatePhase.checking &&
      phase != AppUpdatePhase.upToDate;

  bool get canDownloadInApp =>
      selectedAsset != null &&
      installKind != UpdateInstallKind.externalReleasePage;

  bool get isBusy =>
      phase == AppUpdatePhase.checking ||
      phase == AppUpdatePhase.downloading ||
      phase == AppUpdatePhase.verifying ||
      phase == AppUpdatePhase.installing;

  double? get progress {
    if (phase == AppUpdatePhase.verifying ||
        phase == AppUpdatePhase.readyToInstall ||
        phase == AppUpdatePhase.installing ||
        phase == AppUpdatePhase.installerLaunched) {
      return 1.0;
    }
    if (totalBytes <= 0) return null;
    return (receivedBytes / totalBytes).clamp(0.0, 1.0);
  }

  /// True when an automatic startup check discovered a non-skipped update that
  /// should surface the in-app update dialog or banner.
  bool get shouldPromptUser =>
      !dismissedBanner &&
      (phase == AppUpdatePhase.available ||
          phase == AppUpdatePhase.readyToInstall);

  AppUpdateState copyWith({
    AppUpdatePhase? phase,
    String? currentVersion,
    String? latestVersion,
    String? releaseUrl,
    String? notes,
    ReleaseAsset? selectedAsset,
    bool clearSelectedAsset = false,
    ReleaseAsset? checksumAsset,
    bool clearChecksumAsset = false,
    UpdateInstallKind? installKind,
    int? receivedBytes,
    int? totalBytes,
    double? bytesPerSecond,
    String? downloadedFilePath,
    bool clearDownloadedFile = false,
    String? verifiedSha256,
    bool clearVerifiedSha256 = false,
    bool? checksumVerified,
    String? statusDetail,
    bool clearStatusDetail = false,
    String? errorMessage,
    bool clearErrorMessage = false,
    bool? dismissedBanner,
    bool? isManualCheck,
  }) {
    return AppUpdateState(
      phase: phase ?? this.phase,
      currentVersion: currentVersion ?? this.currentVersion,
      latestVersion: latestVersion ?? this.latestVersion,
      releaseUrl: releaseUrl ?? this.releaseUrl,
      notes: notes ?? this.notes,
      selectedAsset: clearSelectedAsset
          ? null
          : (selectedAsset ?? this.selectedAsset),
      checksumAsset: clearChecksumAsset
          ? null
          : (checksumAsset ?? this.checksumAsset),
      installKind: installKind ?? this.installKind,
      receivedBytes: receivedBytes ?? this.receivedBytes,
      totalBytes: totalBytes ?? this.totalBytes,
      bytesPerSecond: bytesPerSecond ?? this.bytesPerSecond,
      downloadedFilePath: clearDownloadedFile
          ? null
          : (downloadedFilePath ?? this.downloadedFilePath),
      verifiedSha256: clearVerifiedSha256
          ? null
          : (verifiedSha256 ?? this.verifiedSha256),
      checksumVerified: checksumVerified ?? this.checksumVerified,
      statusDetail: clearStatusDetail
          ? null
          : (statusDetail ?? this.statusDetail),
      errorMessage: clearErrorMessage
          ? null
          : (errorMessage ?? this.errorMessage),
      dismissedBanner: dismissedBanner ?? this.dismissedBanner,
      isManualCheck: isManualCheck ?? this.isManualCheck,
    );
  }
}

/// Callback invoked when desktop self-update needs to cleanly stop the local
/// Go sidecar and exit the current process.
typedef BeforeUpdateExitCallback = Future<void> Function();

/// Injectable process launcher for desktop installer / AppImage relaunch tests.
typedef DetachedProcessStarter = Future<void> Function(
  String executable,
  List<String> arguments,
);

/// Injectable file downloader for unit tests.
typedef UpdateFileDownloader = Future<void> Function(
  Uri uri,
  String savePath, {
  required CancelToken cancelToken,
  required void Function(int received, int total) onProgress,
});

/// Injectable text fetcher for `SHA256SUMS-*.txt`.
typedef UpdateTextFetcher = Future<String> Function(Uri uri);

/// Computes streaming SHA-256 hex digest of [file] in O(1) memory.
Future<String> computeFileSha256(File file) async {
  final digest = await sha256.bind(file.openRead()).first;
  return digest.toString().toLowerCase();
}

/// Formats byte counts cleanly (`12.4 MB`, `850 KB`, `512 B`).
String formatUpdateBytes(int bytes) {
  if (bytes < 1024) return '$bytes B';
  if (bytes < 1024 * 1024) {
    return '${(bytes / 1024).toStringAsFixed(1)} KB';
  }
  return '${(bytes / (1024 * 1024)).toStringAsFixed(1)} MB';
}

/// Cross-platform in-app update coordinator supporting:
/// - **Android**: ABI-aware APK download, SHA-256 verification, permission check
///   (`REQUEST_INSTALL_PACKAGES`), and native `FileProvider` install handoff.
/// - **Linux AppImage**: In-place atomic replacement of `$APPIMAGE`, `chmod +x`,
///   graceful sidecar shutdown, and detached relaunch.
/// - **Linux `.deb` / `.tar.gz`**: Download, SHA-256 verification, and opening
///   via system software installer / file manager.
/// - **Windows**: Inno Setup `setup.exe` download, SHA-256 verification,
///   graceful sidecar shutdown, and detached installer launch (or Explorer reveal
///   for portable `.zip`).
/// - **macOS**: Universal `.dmg` / `.zip` download, SHA-256 verification, and
///   native `open` mount/reveal.
/// - **iOS**: Graceful update notice with GitHub Release link.
class AppUpdaterController extends Notifier<AppUpdateState> {
  AppUpdaterController({
    UpdateChecker? checker,
    MobileUpdaterBridge? mobileBridge,
    this._detectEnvironment,
    this._resolveUpdatesDir,
    this._fileDownloader,
    this._textFetcher,
    this._processStarter,
    bool Function(Uri uri)? uriValidator,
    this._autoCheckInterval = const Duration(hours: 12),
    DateTime Function()? now,
  }) : _checker = checker ?? UpdateChecker(),
       _mobileBridge = mobileBridge ?? MobileUpdaterBridge(),
       _uriValidator = uriValidator ?? isAllowedUpdateDownloadUri,
       _now = now ?? DateTime.now;

  final UpdateChecker _checker;
  final MobileUpdaterBridge _mobileBridge;
  final Future<UpdatePlatformEnvironment> Function()? _detectEnvironment;
  final Future<Directory> Function()? _resolveUpdatesDir;
  final UpdateFileDownloader? _fileDownloader;
  final UpdateTextFetcher? _textFetcher;
  final DetachedProcessStarter? _processStarter;
  final bool Function(Uri uri) _uriValidator;
  final Duration _autoCheckInterval;
  final DateTime Function() _now;

  CancelToken? _activeCancelToken;
  UpdatePlatformEnvironment? _cachedEnv;
  BeforeUpdateExitCallback? _prepareForRestartCallback;
  BeforeUpdateExitCallback? _exitAppCallback;

  @override
  AppUpdateState build() {
    ref.onDispose(() {
      _activeCancelToken?.cancel('disposed');
    });
    return const AppUpdateState();
  }

  /// Registers root lifecycle hooks for desktop self-updating installers:
  /// - [onPrepareForRestart]: stops the embedded local sidecar (releasing
  ///   `bryfo.lock` / SQLite WAL and Windows file handles) before launching
  ///   the new installer/AppImage.
  /// - [onExitApp]: terminates the current process cleanly after the detached
  ///   installer/AppImage has been spawned.
  void setLifecycleHooks({
    BeforeUpdateExitCallback? onPrepareForRestart,
    BeforeUpdateExitCallback? onExitApp,
  }) {
    _prepareForRestartCallback = onPrepareForRestart;
    _exitAppCallback = onExitApp;
  }

  /// Checks GitHub Releases for a newer version.
  ///
  /// When [manual] is `false` (background startup check), respects
  /// `ClientSettings.autoCheckUpdates`, the 12-hour throttle, and
  /// `ClientSettings.skippedUpdateVersion`.
  Future<UpdateCheckResult?> checkForUpdates({
    required String currentVersion,
    bool manual = false,
    bool force = false,
  }) async {
    if (state.isBusy) return null;

    final settings = ref.read(clientSettingsProvider);
    final settingsNotifier = ref.read(clientSettingsProvider.notifier);

    if (!manual && !force) {
      if (!settings.autoCheckUpdates) return null;
      final lastRaw = settings.lastUpdateCheckAt;
      if (lastRaw != null && lastRaw.isNotEmpty) {
        final lastAt = DateTime.tryParse(lastRaw);
        if (lastAt != null &&
            _now().toUtc().difference(lastAt.toUtc()) < _autoCheckInterval) {
          return null;
        }
      }
    }

    state = state.copyWith(
      phase: AppUpdatePhase.checking,
      currentVersion: currentVersion,
      isManualCheck: manual,
      clearErrorMessage: true,
      clearStatusDetail: true,
    );

    final result = await _checker.checkForUpdates(
      currentVersion: currentVersion,
    );

    // Record last check timestamp (ignore storage errors gracefully).
    try {
      await settingsNotifier.updateWith(
        (s) => s.copyWith(
          lastUpdateCheckAt: _now().toUtc().toIso8601String(),
        ),
      );
    } catch (_) {}

    if (result.status == UpdateCheckStatus.error) {
      state = state.copyWith(
        phase: manual ? AppUpdatePhase.error : AppUpdatePhase.idle,
        currentVersion: currentVersion,
        errorMessage: manual ? result.errorMessage : null,
        isManualCheck: manual,
      );
      return result;
    }

    if (result.status == UpdateCheckStatus.upToDate) {
      state = AppUpdateState(
        phase: manual ? AppUpdatePhase.upToDate : AppUpdatePhase.idle,
        currentVersion: currentVersion,
        latestVersion: result.latestVersion,
        releaseUrl: result.releaseUrl,
        notes: result.notes,
        isManualCheck: manual,
      );
      return result;
    }

    final latest = result.latestVersion;
    final skipped = !manual &&
        latest != null &&
        settings.skippedUpdateVersion != null &&
        settings.skippedUpdateVersion!.trim() == latest.trim();

    final env = await _getEnvironment();
    final selected = selectUpdateAsset(result.assets, env);

    // Check whether this exact verified file is already cached locally.
    String? existingPath;
    String? existingSha;
    bool existingVerified = false;
    if (selected != null) {
      try {
        final dir = await _getUpdatesDir();
        final candidate = File(p.join(dir.path, p.basename(selected.asset.name)));
        if (await candidate.exists() &&
            (selected.asset.sizeBytes <= 0 ||
                await candidate.length() == selected.asset.sizeBytes)) {
          if (selected.checksumAsset != null) {
            final expected = await _fetchExpectedSha256(
              selected.checksumAsset!,
              selected.asset.name,
            );
            final actual = await computeFileSha256(candidate);
            if (expected != null && actual == expected) {
              existingPath = candidate.path;
              existingSha = actual;
              existingVerified = true;
            }
          } else {
            existingPath = candidate.path;
          }
        }
      } catch (_) {
        // Ignore cache probe issues and let user download cleanly.
      }
    }

    state = AppUpdateState(
      phase: existingPath != null
          ? AppUpdatePhase.readyToInstall
          : AppUpdatePhase.available,
      currentVersion: currentVersion,
      latestVersion: latest,
      releaseUrl: result.releaseUrl,
      notes: result.notes,
      selectedAsset: selected?.asset,
      checksumAsset: selected?.checksumAsset,
      installKind: selected?.installKind ?? UpdateInstallKind.externalReleasePage,
      receivedBytes: existingPath != null ? (selected?.asset.sizeBytes ?? 0) : 0,
      totalBytes: selected?.asset.sizeBytes ?? 0,
      downloadedFilePath: existingPath,
      verifiedSha256: existingSha,
      checksumVerified: existingVerified,
      dismissedBanner: skipped,
      isManualCheck: manual,
    );
    return result;
  }

  /// Downloads the matched release artifact with real-time progress and
  /// fail-closed SHA-256 verification against `SHA256SUMS-*.txt`.
  Future<bool> downloadUpdate() async {
    final asset = state.selectedAsset;
    if (asset == null || !state.canDownloadInApp) {
      state = state.copyWith(
        phase: AppUpdatePhase.error,
        errorMessage: 'No downloadable package matched this platform.',
      );
      return false;
    }

    final downloadUri = Uri.tryParse(asset.downloadUrl);
    if (downloadUri == null || !_uriValidator(downloadUri)) {
      state = state.copyWith(
        phase: AppUpdatePhase.error,
        errorMessage: 'Blocked untrusted update download URL.',
      );
      return false;
    }

    final cancelToken = CancelToken();
    _activeCancelToken = cancelToken;

    final updatesDir = await _getUpdatesDir();
    final safeFilename = p.basename(asset.name);
    final finalPath = p.join(updatesDir.path, safeFilename);
    final partPath = '$finalPath.part';

    // Clean stale update files from earlier versions before starting.
    await _cleanupStaleDownloads(updatesDir, keepFileName: safeFilename);

    state = state.copyWith(
      phase: AppUpdatePhase.downloading,
      receivedBytes: 0,
      totalBytes: asset.sizeBytes,
      bytesPerSecond: 0,
      clearDownloadedFile: true,
      clearVerifiedSha256: true,
      checksumVerified: false,
      clearErrorMessage: true,
      clearStatusDetail: true,
    );

    final startWall = _now();
    var lastEmit = startWall;
    var lastBytes = 0;

    try {
      final downloader = _fileDownloader ?? _defaultDownloadFile;
      await downloader(
        downloadUri,
        partPath,
        cancelToken: cancelToken,
        onProgress: (received, total) {
          final nowWall = _now();
          final elapsedMs = nowWall.difference(lastEmit).inMilliseconds;
          final effectiveTotal = total > 0 ? total : asset.sizeBytes;
          if (elapsedMs >= 150 || received == effectiveTotal) {
            final deltaBytes = received - lastBytes;
            final speed = elapsedMs > 0
                ? (deltaBytes * 1000.0 / elapsedMs)
                : state.bytesPerSecond;
            lastEmit = nowWall;
            lastBytes = received;
            state = state.copyWith(
              phase: AppUpdatePhase.downloading,
              receivedBytes: received,
              totalBytes: effectiveTotal,
              bytesPerSecond: speed > 0 ? speed : state.bytesPerSecond,
            );
          }
        },
      );

      if (cancelToken.isCancelled) {
        await _safeDelete(partPath);
        return false;
      }

      // Verify SHA-256 digest before renaming into place.
      state = state.copyWith(
        phase: AppUpdatePhase.verifying,
        receivedBytes: asset.sizeBytes > 0 ? asset.sizeBytes : state.receivedBytes,
      );

      final partFile = File(partPath);
      if (!await partFile.exists() || await partFile.length() <= 0) {
        await _safeDelete(partPath);
        state = state.copyWith(
          phase: AppUpdatePhase.error,
          errorMessage: 'Downloaded file is empty.',
        );
        return false;
      }

      final actualSha = await computeFileSha256(partFile);
      var checksumVerified = false;

      final checksumAsset = state.checksumAsset;
      if (checksumAsset != null) {
        final expectedSha = await _fetchExpectedSha256(
          checksumAsset,
          safeFilename,
        );
        if (expectedSha == null) {
          await _safeDelete(partPath);
          state = state.copyWith(
            phase: AppUpdatePhase.error,
            errorMessage:
                'SHA-256 manifest did not contain an entry for $safeFilename.',
          );
          return false;
        }
        if (actualSha != expectedSha) {
          await _safeDelete(partPath);
          state = state.copyWith(
            phase: AppUpdatePhase.error,
            errorMessage:
                'SHA-256 integrity check failed (expected ${expectedSha.substring(0, 12)}…, got ${actualSha.substring(0, 12)}…).',
          );
          return false;
        }
        checksumVerified = true;
      }

      await _safeDelete(finalPath);
      await partFile.rename(finalPath);

      state = state.copyWith(
        phase: AppUpdatePhase.readyToInstall,
        downloadedFilePath: finalPath,
        verifiedSha256: actualSha,
        checksumVerified: checksumVerified,
        bytesPerSecond: 0,
        clearErrorMessage: true,
      );
      return true;
    } on DioException catch (e) {
      await _safeDelete(partPath);
      if (CancelToken.isCancel(e)) {
        state = state.copyWith(
          phase: AppUpdatePhase.available,
          receivedBytes: 0,
          bytesPerSecond: 0,
          clearErrorMessage: true,
        );
        return false;
      }
      state = state.copyWith(
        phase: AppUpdatePhase.error,
        errorMessage: e.message ?? e.toString(),
      );
      return false;
    } catch (e) {
      await _safeDelete(partPath);
      if (cancelToken.isCancelled) {
        state = state.copyWith(
          phase: AppUpdatePhase.available,
          receivedBytes: 0,
          bytesPerSecond: 0,
          clearErrorMessage: true,
        );
        return false;
      }
      state = state.copyWith(
        phase: AppUpdatePhase.error,
        errorMessage: e.toString(),
      );
      return false;
    } finally {
      if (identical(_activeCancelToken, cancelToken)) {
        _activeCancelToken = null;
      }
    }
  }

  /// Cancels an active download and cleans up the partial file.
  void cancelDownload() {
    final token = _activeCancelToken;
    if (token != null && !token.isCancelled) {
      token.cancel('User cancelled update download');
    }
    state = state.copyWith(
      phase: AppUpdatePhase.available,
      receivedBytes: 0,
      bytesPerSecond: 0,
      clearErrorMessage: true,
    );
  }

  /// Installs or applies the verified downloaded package using the native
  /// mechanism for the active platform.
  Future<bool> installDownloadedUpdate({
    BeforeUpdateExitCallback? onPrepareForRestart,
    BeforeUpdateExitCallback? onExitApp,
  }) async {
    final filePath = state.downloadedFilePath;
    if (filePath == null || filePath.isEmpty || !File(filePath).existsSync()) {
      state = state.copyWith(
        phase: AppUpdatePhase.error,
        errorMessage: 'Downloaded installer file is missing. Please download again.',
        clearDownloadedFile: true,
      );
      return false;
    }

    final prepareRestart = onPrepareForRestart ?? _prepareForRestartCallback;
    final exitApp = onExitApp ?? _exitAppCallback;
    final starter = _processStarter ?? _defaultStartDetached;
    final env = await _getEnvironment();

    state = state.copyWith(
      phase: AppUpdatePhase.installing,
      clearErrorMessage: true,
      clearStatusDetail: true,
    );

    try {
      switch (state.installKind) {
        case UpdateInstallKind.androidApk:
          final res = await _mobileBridge.installApk(filePath);
          if (res == MobileApkInstallResult.needsPermission) {
            state = state.copyWith(
              phase: AppUpdatePhase.needsInstallPermission,
            );
            return false;
          }
          state = state.copyWith(
            phase: AppUpdatePhase.installerLaunched,
            statusDetail: filePath,
          );
          return true;

        case UpdateInstallKind.linuxAppImage:
          return await _applyLinuxAppImageUpdate(
            downloadedPath: filePath,
            env: env,
            starter: starter,
            prepareRestart: prepareRestart,
            exitApp: exitApp,
          );

        case UpdateInstallKind.linuxDeb:
          await starter('xdg-open', <String>[filePath]);
          state = state.copyWith(
            phase: AppUpdatePhase.installerLaunched,
            statusDetail: filePath,
          );
          return true;

        case UpdateInstallKind.linuxTarGz:
          await starter('xdg-open', <String>[p.dirname(filePath)]);
          state = state.copyWith(
            phase: AppUpdatePhase.installerLaunched,
            statusDetail: filePath,
          );
          return true;

        case UpdateInstallKind.windowsInstaller:
          if (prepareRestart != null) {
            await prepareRestart();
          }
          await starter(filePath, const <String>[]);
          state = state.copyWith(
            phase: AppUpdatePhase.installerLaunched,
            statusDetail: filePath,
          );
          if (exitApp != null) {
            await exitApp();
          }
          return true;

        case UpdateInstallKind.windowsPortable:
          await starter('explorer.exe', <String>['/select,$filePath']);
          state = state.copyWith(
            phase: AppUpdatePhase.installerLaunched,
            statusDetail: filePath,
          );
          return true;

        case UpdateInstallKind.macosDmg:
        case UpdateInstallKind.macosZip:
          await starter('open', <String>[filePath]);
          state = state.copyWith(
            phase: AppUpdatePhase.installerLaunched,
            statusDetail: filePath,
          );
          return true;

        case UpdateInstallKind.externalReleasePage:
          state = state.copyWith(
            phase: AppUpdatePhase.error,
            errorMessage: 'In-app installation is not supported on this platform.',
          );
          return false;
      }
    } catch (e) {
      state = state.copyWith(
        phase: AppUpdatePhase.error,
        errorMessage: e.toString(),
      );
      return false;
    }
  }

  /// Opens Android's "Install unknown apps" system settings screen for Bryfo.
  Future<bool> openAndroidInstallPermissionSettings() {
    return _mobileBridge.openInstallUnknownAppsSettings();
  }

  /// Called on `AppLifecycleState.resumed` to automatically resume Android APK
  /// installation once the user returns from granting unknown-apps permission.
  Future<void> resumeInstallIfPermissionGranted() async {
    if (state.phase != AppUpdatePhase.needsInstallPermission) return;
    if (state.installKind != UpdateInstallKind.androidApk) return;
    final allowed = await _mobileBridge.canRequestPackageInstalls();
    if (allowed) {
      await installDownloadedUpdate();
    }
  }

  /// Persists the currently advertised version as skipped so startup checks
  /// stop prompting until a newer release arrives.
  Future<void> skipLatestVersion() async {
    final latest = state.latestVersion;
    if (latest != null && latest.isNotEmpty) {
      await ref.read(clientSettingsProvider.notifier).updateWith(
            (s) => s.copyWith(skippedUpdateVersion: latest),
          );
    }
    state = state.copyWith(dismissedBanner: true);
  }

  /// Dismisses the startup prompt for this session without skipping the version.
  void dismissPromptForSession() {
    state = state.copyWith(dismissedBanner: true);
  }

  Future<bool> _applyLinuxAppImageUpdate({
    required String downloadedPath,
    required UpdatePlatformEnvironment env,
    required DetachedProcessStarter starter,
    required BeforeUpdateExitCallback? prepareRestart,
    required BeforeUpdateExitCallback? exitApp,
  }) async {
    // Ensure downloaded AppImage is executable.
    try {
      await Process.run('chmod', <String>['+x', downloadedPath]);
    } catch (_) {}

    final currentAppImage = env.appImagePath;
    if (currentAppImage != null && currentAppImage.isNotEmpty) {
      final stagedPath = '$currentAppImage.bryfo-update.new';
      try {
        // Stage next to current AppImage so rename() is atomic on the same FS.
        await File(downloadedPath).copy(stagedPath);
        try {
          await Process.run('chmod', <String>['+x', stagedPath]);
        } catch (_) {}
        await File(stagedPath).rename(currentAppImage);
        await _safeDelete(downloadedPath);

        // Stop local Go sidecar cleanly BEFORE spawning the updated AppImage
        // so `bryfo.lock` and SQLite WAL are released for the new process.
        if (prepareRestart != null) {
          await prepareRestart();
        }
        await starter(currentAppImage, const <String>[]);
        state = state.copyWith(
          phase: AppUpdatePhase.installerLaunched,
          statusDetail: currentAppImage,
        );
        if (exitApp != null) {
          await exitApp();
        }
        return true;
      } catch (_) {
        await _safeDelete(stagedPath);
        // Fall back to revealing downloaded AppImage when target dir is read-only.
      }
    }

    await starter('xdg-open', <String>[p.dirname(downloadedPath)]);
    state = state.copyWith(
      phase: AppUpdatePhase.installerLaunched,
      statusDetail: downloadedPath,
    );
    return true;
  }

  Future<UpdatePlatformEnvironment> _getEnvironment() async {
    return _cachedEnv ??= await (_detectEnvironment != null
        ? _detectEnvironment()
        : UpdatePlatformEnvironment.detect(mobileBridge: _mobileBridge));
  }

  Future<Directory> _getUpdatesDir() async {
    if (_resolveUpdatesDir != null) {
      final dir = await _resolveUpdatesDir();
      await dir.create(recursive: true);
      return dir;
    }
    final base = await getTemporaryDirectory();
    final dir = Directory(p.join(base.path, 'bryfo-updates'));
    await dir.create(recursive: true);
    return dir;
  }

  Future<String?> _fetchExpectedSha256(
    ReleaseAsset checksumAsset,
    String targetFilename,
  ) async {
    final uri = Uri.tryParse(checksumAsset.downloadUrl);
    if (uri == null || !_uriValidator(uri)) {
      throw const FormatException('Blocked untrusted checksum manifest URL.');
    }
    final text = _textFetcher != null
        ? await _textFetcher(uri)
        : await _defaultFetchText(uri);
    final map = parseSha256Sums(text);
    return map[p.basename(targetFilename)];
  }

  Future<void> _defaultDownloadFile(
    Uri uri,
    String savePath, {
    required CancelToken cancelToken,
    required void Function(int received, int total) onProgress,
  }) async {
    final dio = Dio(
      BaseOptions(
        connectTimeout: const Duration(seconds: 20),
        receiveTimeout: const Duration(minutes: 10),
        followRedirects: true,
        maxRedirects: 5,
        headers: const <String, Object?>{
          HttpHeaders.userAgentHeader: 'Bryfo-Client-Updater',
        },
      ),
    );
    try {
      final resp = await dio.downloadUri(
        uri,
        savePath,
        cancelToken: cancelToken,
        deleteOnError: true,
        onReceiveProgress: onProgress,
      );
      final finalUri = resp.realUri;
      if (!_uriValidator(finalUri)) {
        await _safeDelete(savePath);
        throw FormatException(
          'Redirected update download host is not trusted: ${finalUri.host}',
        );
      }
    } finally {
      dio.close(force: false);
    }
  }

  Future<String> _defaultFetchText(Uri uri) async {
    final dio = Dio(
      BaseOptions(
        connectTimeout: const Duration(seconds: 15),
        receiveTimeout: const Duration(seconds: 30),
        responseType: ResponseType.plain,
        followRedirects: true,
        maxRedirects: 5,
        headers: const <String, Object?>{
          HttpHeaders.userAgentHeader: 'Bryfo-Client-Updater',
        },
      ),
    );
    try {
      final resp = await dio.getUri<String>(uri);
      final finalUri = resp.realUri;
      if (!_uriValidator(finalUri)) {
        throw FormatException(
          'Redirected checksum host is not trusted: ${finalUri.host}',
        );
      }
      return resp.data ?? '';
    } finally {
      dio.close(force: false);
    }
  }

  Future<void> _defaultStartDetached(
    String executable,
    List<String> arguments,
  ) async {
    await Process.start(
      executable,
      arguments,
      mode: ProcessStartMode.detached,
    );
  }

  Future<void> _cleanupStaleDownloads(
    Directory updatesDir, {
    required String keepFileName,
  }) async {
    try {
      await for (final entity in updatesDir.list()) {
        if (entity is File) {
          final name = p.basename(entity.path);
          if (name != keepFileName && name != '$keepFileName.part') {
            await _safeDelete(entity.path);
          }
        }
      }
    } catch (_) {}
  }

  Future<void> _safeDelete(String path) async {
    try {
      final f = File(path);
      if (await f.exists()) {
        await f.delete();
      }
    } catch (_) {}
  }
}

/// Global Riverpod provider driving automatic startup checks, Settings update
/// UI, streaming downloads, SHA-256 verification, and native installation.
final appUpdaterProvider =
    NotifierProvider<AppUpdaterController, AppUpdateState>(
  AppUpdaterController.new,
);
