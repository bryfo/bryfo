import 'package:flutter/services.dart';

/// Result returned when handing a verified APK off to Android's package installer.
enum MobileApkInstallResult {
  launched,
  needsPermission,
}

/// Dart bridge to Android's native `FileProvider` + package installer channel.
class MobileUpdaterBridge {
  MobileUpdaterBridge({MethodChannel? methodChannel})
    : _methodChannel =
          methodChannel ?? const MethodChannel(defaultMethodChannelName);

  static const String defaultMethodChannelName = 'dev.bryfo.mobile/updater';

  final MethodChannel _methodChannel;

  /// Returns Android `Build.SUPPORTED_ABIS` in priority order (e.g. `['arm64-v8a', ...]`).
  Future<List<String>> getSupportedAbis() async {
    try {
      final abis = await _methodChannel.invokeListMethod<String>(
        'getSupportedAbis',
      );
      return abis ?? const <String>[];
    } on MissingPluginException {
      return const <String>[];
    }
  }

  /// Whether Android currently grants `REQUEST_INSTALL_PACKAGES` to Bryfo.
  Future<bool> canRequestPackageInstalls() async {
    try {
      final allowed = await _methodChannel.invokeMethod<bool>(
        'canRequestPackageInstalls',
      );
      return allowed ?? false;
    } on MissingPluginException {
      return false;
    }
  }

  /// Opens Android's "Install unknown apps" toggle directly for Bryfo.
  Future<bool> openInstallUnknownAppsSettings() async {
    try {
      final opened = await _methodChannel.invokeMethod<bool>(
        'openInstallUnknownAppsSettings',
      );
      return opened ?? false;
    } on MissingPluginException {
      return false;
    }
  }

  /// Launches Android's system package installer for a verified APK inside the
  /// dedicated `bryfo-updates/` cache folder.
  Future<MobileApkInstallResult> installApk(String filePath) async {
    final res = await _methodChannel.invokeMethod<String>(
      'installApk',
      <String, Object?>{'path': filePath},
    );
    if (res == 'needs_permission') {
      return MobileApkInstallResult.needsPermission;
    }
    return MobileApkInstallResult.launched;
  }
}
