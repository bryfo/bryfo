import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:path/path.dart' as p;

import 'mobile_updater_bridge.dart';

/// Supported platform installation strategies for in-app downloaded updates.
enum UpdateInstallKind {
  androidApk,
  linuxAppImage,
  linuxDeb,
  linuxTarGz,
  windowsInstaller,
  windowsPortable,
  macosDmg,
  macosZip,
  externalReleasePage,
}

/// Snapshot of runtime OS, CPU architecture, and installation packaging used to
/// match the exact GitHub Release artifact for this device.
class UpdatePlatformEnvironment {
  const UpdatePlatformEnvironment({
    required this.os,
    required this.arch,
    this.androidAbis = const <String>[],
    this.appImagePath,
    this.executablePath,
    this.isDebInstalled = false,
    this.isWindowsInstalled = false,
  });

  /// Lowercase OS name: `android`, `ios`, `linux`, `macos`, `windows`.
  final String os;

  /// Normalized CPU arch: `arm64`, `x64`, or `''`.
  final String arch;

  /// Ordered `Build.SUPPORTED_ABIS` on Android (primary ABI first).
  final List<String> androidAbis;

  /// `APPIMAGE` environment variable path when running inside a Linux AppImage.
  final String? appImagePath;

  /// Resolved path of the current binary (`Platform.resolvedExecutable`).
  final String? executablePath;

  /// True when installed via Bryfo's official Debian `.deb` (`/opt/bryfo/`).
  final bool isDebInstalled;

  /// True when installed via Bryfo's Inno Setup Windows installer (`unins000.exe`).
  final bool isWindowsInstalled;

  static Future<UpdatePlatformEnvironment> detect({
    MobileUpdaterBridge? mobileBridge,
  }) async {
    final os = Platform.operatingSystem.toLowerCase();
    final arch = detectNormalizedArch(Platform.version);
    final execPath = Platform.resolvedExecutable;

    if (os == 'android') {
      final abis = await (mobileBridge ?? MobileUpdaterBridge())
          .getSupportedAbis();
      return UpdatePlatformEnvironment(
        os: os,
        arch: abis.isNotEmpty && abis.first == 'arm64-v8a' ? 'arm64' : arch,
        androidAbis: abis,
        executablePath: execPath,
      );
    }

    if (os == 'linux') {
      final appImage = Platform.environment['APPIMAGE']?.trim();
      final isDeb = execPath.startsWith('/opt/bryfo/') ||
          File('/opt/bryfo/bryfo_client').existsSync();
      return UpdatePlatformEnvironment(
        os: os,
        arch: arch,
        appImagePath:
            (appImage != null && appImage.isNotEmpty) ? appImage : null,
        executablePath: execPath,
        isDebInstalled: isDeb && (appImage == null || appImage.isEmpty),
      );
    }

    if (os == 'windows') {
      final execDir = p.dirname(execPath);
      final hasUninstaller = File(p.join(execDir, 'unins000.exe')).existsSync();
      return UpdatePlatformEnvironment(
        os: os,
        arch: arch,
        executablePath: execPath,
        isWindowsInstalled: hasUninstaller,
      );
    }

    return UpdatePlatformEnvironment(
      os: os,
      arch: arch,
      executablePath: execPath,
    );
  }

  /// Normalizes Dart's `Platform.version` architecture string into `arm64`/`x64`.
  static String detectNormalizedArch(String platformVersion) {
    final lower = platformVersion.toLowerCase();
    if (lower.contains('arm64') || lower.contains('aarch64')) {
      return 'arm64';
    }
    if (lower.contains('x64') ||
        lower.contains('x86_64') ||
        lower.contains('amd64')) {
      return 'x64';
    }
    return '';
  }
}

/// Matched installer artifact and optional `SHA256SUMS-*.txt` companion asset.
class SelectedUpdateAsset {
  const SelectedUpdateAsset({
    required this.asset,
    required this.installKind,
    this.checksumAsset,
  });

  final ReleaseAsset asset;
  final UpdateInstallKind installKind;
  final ReleaseAsset? checksumAsset;
}

/// Trusted HTTPS hosts permitted for GitHub Releases artifact downloads.
const Set<String> kAllowedUpdateDownloadHosts = <String>{
  'github.com',
  'api.github.com',
  'objects.githubusercontent.com',
  'release-assets.githubusercontent.com',
  'github-releases.githubusercontent.com',
  'codeload.github.com',
};

/// Returns true only for HTTPS URLs targeting trusted GitHub release hosts.
bool isAllowedUpdateDownloadUri(Uri uri) {
  if (uri.scheme.toLowerCase() != 'https') return false;
  final host = uri.host.toLowerCase();
  if (host.isEmpty) return false;
  return kAllowedUpdateDownloadHosts.contains(host);
}

/// Parses standard `sha256sum` text (`<64-hex>  <filename>`) into a map of
/// `filename -> lowercase hex digest`.
Map<String, String> parseSha256Sums(String content) {
  final result = <String, String>{};
  final linePattern = RegExp(r'^([0-9a-fA-F]{64})\s+\*?(.+)$');
  for (final rawLine in const LineSplitter().convert(content)) {
    final line = rawLine.trim();
    if (line.isEmpty || line.startsWith('#')) continue;
    final match = linePattern.firstMatch(line);
    if (match == null) continue;
    final digest = match.group(1)!.toLowerCase();
    final filename = p.basename(match.group(2)!.trim());
    if (filename.isNotEmpty) {
      result[filename] = digest;
    }
  }
  return result;
}

/// Selects the best release artifact and checksum manifest for [env].
///
/// Returns `null` on iOS or when no compatible artifact exists in [assets].
SelectedUpdateAsset? selectUpdateAsset(
  List<ReleaseAsset> assets,
  UpdatePlatformEnvironment env,
) {
  if (assets.isEmpty) return null;

  ReleaseAsset? findByName(bool Function(String lowerName) predicate) {
    for (final a in assets) {
      if (predicate(a.name.toLowerCase())) return a;
    }
    return null;
  }

  final androidSums = findByName((n) => n == 'sha256sums-android.txt');
  final desktopSums = findByName((n) => n == 'sha256sums-desktop.txt');

  switch (env.os) {
    case 'android':
      final primaryAbi =
          env.androidAbis.isNotEmpty ? env.androidAbis.first.toLowerCase() : '';
      final preferArm64 = primaryAbi == 'arm64-v8a' ||
          (primaryAbi.isEmpty && env.arch == 'arm64');
      final arm64Apk = findByName(
        (n) => n.endsWith('.apk') && n.contains('arm64-v8a'),
      );
      final universalApk = findByName(
        (n) => n.endsWith('.apk') && n.contains('universal'),
      );
      final anyApk = findByName((n) => n.endsWith('.apk'));
      final chosen = preferArm64
          ? (arm64Apk ?? universalApk ?? anyApk)
          : (universalApk ?? anyApk ?? arm64Apk);
      if (chosen == null) return null;
      return SelectedUpdateAsset(
        asset: chosen,
        installKind: UpdateInstallKind.androidApk,
        checksumAsset: androidSums,
      );

    case 'linux':
      final isArm64 = env.arch == 'arm64';
      final appImage = findByName(
        (n) =>
            n.endsWith('.appimage') &&
            (isArm64
                ? (n.contains('aarch64') || n.contains('arm64'))
                : (n.contains('x86_64') || n.contains('amd64') || n.contains('x64'))),
      );
      final deb = findByName(
        (n) =>
            n.endsWith('.deb') &&
            (isArm64
                ? (n.contains('arm64') || n.contains('aarch64'))
                : (n.contains('amd64') || n.contains('x86_64') || n.contains('x64'))),
      );
      final tarGz = findByName(
        (n) =>
            n.endsWith('.tar.gz') &&
            n.contains('linux') &&
            (isArm64
                ? (n.contains('arm64') || n.contains('aarch64'))
                : (n.contains('x64') || n.contains('x86_64') || n.contains('amd64'))),
      );

      if (env.appImagePath != null && env.appImagePath!.isNotEmpty) {
        if (appImage != null) {
          return SelectedUpdateAsset(
            asset: appImage,
            installKind: UpdateInstallKind.linuxAppImage,
            checksumAsset: desktopSums,
          );
        }
      }
      if (env.isDebInstalled && deb != null) {
        return SelectedUpdateAsset(
          asset: deb,
          installKind: UpdateInstallKind.linuxDeb,
          checksumAsset: desktopSums,
        );
      }
      if (appImage != null) {
        return SelectedUpdateAsset(
          asset: appImage,
          installKind: UpdateInstallKind.linuxAppImage,
          checksumAsset: desktopSums,
        );
      }
      if (deb != null) {
        return SelectedUpdateAsset(
          asset: deb,
          installKind: UpdateInstallKind.linuxDeb,
          checksumAsset: desktopSums,
        );
      }
      if (tarGz != null) {
        return SelectedUpdateAsset(
          asset: tarGz,
          installKind: UpdateInstallKind.linuxTarGz,
          checksumAsset: desktopSums,
        );
      }
      return null;

    case 'windows':
      final setupExe = findByName(
        (n) => n.endsWith('.exe') && (n.contains('setup') || n.contains('win')),
      );
      final portableZip = findByName(
        (n) => n.endsWith('.zip') && n.contains('win'),
      );
      // Prefer Inno Setup installer for seamless upgrades; fall back to portable zip.
      if (setupExe != null) {
        return SelectedUpdateAsset(
          asset: setupExe,
          installKind: UpdateInstallKind.windowsInstaller,
          checksumAsset: desktopSums,
        );
      }
      if (portableZip != null) {
        return SelectedUpdateAsset(
          asset: portableZip,
          installKind: UpdateInstallKind.windowsPortable,
          checksumAsset: desktopSums,
        );
      }
      return null;

    case 'macos':
      final dmg = findByName((n) => n.endsWith('.dmg'));
      final macZip = findByName(
        (n) => n.endsWith('.zip') && (n.contains('mac') || n.contains('darwin')),
      );
      if (dmg != null) {
        return SelectedUpdateAsset(
          asset: dmg,
          installKind: UpdateInstallKind.macosDmg,
          checksumAsset: desktopSums,
        );
      }
      if (macZip != null) {
        return SelectedUpdateAsset(
          asset: macZip,
          installKind: UpdateInstallKind.macosZip,
          checksumAsset: desktopSums,
        );
      }
      return null;

    case 'ios':
    default:
      return null;
  }
}

/// Status returned by [UpdateChecker.checkForUpdates].
enum UpdateCheckStatus {
  upToDate,
  updateAvailable,
  error,
}

/// Downloadable release asset metadata from GitHub Releases.
class ReleaseAsset {
  const ReleaseAsset({
    required this.name,
    required this.downloadUrl,
    required this.sizeBytes,
  });

  final String name;
  final String downloadUrl;
  final int sizeBytes;
}

/// Outcome of checking the latest Bryfo release on GitHub.
class UpdateCheckResult {
  const UpdateCheckResult({
    required this.status,
    required this.currentVersion,
    this.latestVersion,
    this.releaseUrl,
    this.notes,
    this.assets = const [],
    this.errorMessage,
  });

  final UpdateCheckStatus status;
  final String currentVersion;
  final String? latestVersion;
  final String? releaseUrl;
  final String? notes;
  final List<ReleaseAsset> assets;
  final String? errorMessage;

  bool get hasUpdate => status == UpdateCheckStatus.updateAvailable;
}

/// Parsed semantic version (`major.minor.patch[-prerelease][+build]`).
class SemVer implements Comparable<SemVer> {
  const SemVer({
    required this.major,
    required this.minor,
    required this.patch,
    this.preRelease = '',
  });

  final int major;
  final int minor;
  final int patch;
  final String preRelease;

  static final RegExp _pattern = RegExp(
    r'^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$',
  );

  static SemVer? tryParse(String raw) {
    final match = _pattern.firstMatch(raw.trim());
    if (match == null) return null;
    final major = int.tryParse(match.group(1)!);
    final minor = int.tryParse(match.group(2)!);
    final patch = int.tryParse(match.group(3)!);
    if (major == null || minor == null || patch == null) return null;
    return SemVer(
      major: major,
      minor: minor,
      patch: patch,
      preRelease: match.group(4) ?? '',
    );
  }

  @override
  int compareTo(SemVer other) {
    if (major != other.major) return major.compareTo(other.major);
    if (minor != other.minor) return minor.compareTo(other.minor);
    if (patch != other.patch) return patch.compareTo(other.patch);
    if (preRelease == other.preRelease) return 0;
    if (preRelease.isEmpty) return 1;
    if (other.preRelease.isEmpty) return -1;

    final aParts = preRelease.split('.');
    final bParts = other.preRelease.split('.');
    final len = aParts.length < bParts.length ? aParts.length : bParts.length;
    for (var i = 0; i < len; i++) {
      final a = aParts[i];
      final b = bParts[i];
      if (a == b) continue;
      final aNum = int.tryParse(a);
      final bNum = int.tryParse(b);
      if (aNum != null && bNum != null) {
        return aNum.compareTo(bNum);
      }
      if (aNum != null) return -1;
      if (bNum != null) return 1;
      return a.compareTo(b);
    }
    return aParts.length.compareTo(bParts.length);
  }

  @override
  String toString() =>
      preRelease.isEmpty ? '$major.$minor.$patch' : '$major.$minor.$patch-$preRelease';
}

/// Checks GitHub Releases API for newer versions of Bryfo.
class UpdateChecker {
  UpdateChecker({
    this.endpoint = 'https://api.github.com/repos/bryfo/bryfo/releases/latest',
    this.timeout = const Duration(seconds: 10),
    this._fetchJson,
  });

  final String endpoint;
  final Duration timeout;
  final Future<String> Function(Uri uri)? _fetchJson;

  Future<UpdateCheckResult> checkForUpdates({
    required String currentVersion,
  }) async {
    final currentParsed = SemVer.tryParse(currentVersion);
    if (currentParsed == null) {
      return UpdateCheckResult(
        status: UpdateCheckStatus.error,
        currentVersion: currentVersion,
        errorMessage: 'Invalid current version: $currentVersion',
      );
    }

    try {
      final uri = Uri.parse(endpoint);
      final rawJson = _fetchJson != null
          ? await _fetchJson(uri).timeout(timeout)
          : await _defaultGet(uri);

      final decoded = jsonDecode(rawJson);
      if (decoded is! Map<String, dynamic>) {
        return UpdateCheckResult(
          status: UpdateCheckStatus.error,
          currentVersion: currentVersion,
          errorMessage: 'Unexpected release payload format',
        );
      }

      final tagName = (decoded['tag_name'] as String?)?.trim() ?? '';
      final latestParsed = SemVer.tryParse(tagName);
      if (latestParsed == null) {
        return UpdateCheckResult(
          status: UpdateCheckStatus.error,
          currentVersion: currentVersion,
          errorMessage: 'Unparseable latest release tag: $tagName',
        );
      }

      final releaseUrl = decoded['html_url'] as String?;
      final notes = decoded['body'] as String?;
      final rawAssets = decoded['assets'];
      final assets = <ReleaseAsset>[];
      if (rawAssets is List) {
        for (final entry in rawAssets) {
          if (entry is Map<String, dynamic>) {
            final name = entry['name'] as String?;
            final url = entry['browser_download_url'] as String?;
            final size = entry['size'] as num?;
            if (name != null && url != null) {
              assets.add(ReleaseAsset(
                name: name,
                downloadUrl: url,
                sizeBytes: size?.toInt() ?? 0,
              ));
            }
          }
        }
      }

      final status = latestParsed.compareTo(currentParsed) > 0
          ? UpdateCheckStatus.updateAvailable
          : UpdateCheckStatus.upToDate;

      return UpdateCheckResult(
        status: status,
        currentVersion: currentVersion,
        latestVersion: latestParsed.toString(),
        releaseUrl: releaseUrl,
        notes: notes,
        assets: assets,
      );
    } catch (err) {
      return UpdateCheckResult(
        status: UpdateCheckStatus.error,
        currentVersion: currentVersion,
        errorMessage: err.toString(),
      );
    }
  }

  Future<String> _defaultGet(Uri uri) async {
    final client = HttpClient();
    client.connectionTimeout = timeout;
    try {
      final req = await client.getUrl(uri).timeout(timeout);
      req.headers.set(HttpHeaders.acceptHeader, 'application/vnd.github+json');
      req.headers.set(HttpHeaders.userAgentHeader, 'Bryfo-Client-Updater');
      final resp = await req.close().timeout(timeout);
      final body = await utf8.decoder.bind(resp).join();
      if (resp.statusCode < 200 || resp.statusCode >= 300) {
        throw HttpException(
          'GitHub Releases returned HTTP ${resp.statusCode}',
          uri: uri,
        );
      }
      return body;
    } finally {
      client.close(force: true);
    }
  }
}
