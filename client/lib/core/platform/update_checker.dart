import 'dart:async';
import 'dart:convert';
import 'dart:io';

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
      req.headers.set(HttpHeaders.userAgentHeader, 'Bryfo-Desktop-Updater');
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
