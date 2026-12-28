import 'dart:io';

import 'package:cookie_jar/cookie_jar.dart';
import 'package:path/path.dart' as p;
import 'package:path_provider/path_provider.dart';

/// Per-workspace persistent cookie jar backed by a private directory:
/// `<appSupportDir>/cookies/<workspaceId>/`.
///
/// Uses `PersistCookieJar(persistSession: true, ignoreExpires: false)` so
/// session cookies like `bryfo_session` are immediately flushed to disk inside
/// `saveFromResponse`, surviving process kills on Android/iOS/desktop.
class PersistentCookieStore {
  PersistentCookieStore({Directory? baseDirectory})
      : _baseDirectoryOverride = baseDirectory;

  static const String sessionCookieName = 'bryfo_session';

  final Directory? _baseDirectoryOverride;
  final Map<String, PersistCookieJar> _jars = {};

  Future<Directory> _resolveRootDir() async {
    if (_baseDirectoryOverride != null) {
      await _baseDirectoryOverride.create(recursive: true);
      return _baseDirectoryOverride;
    }
    final appSupport = await getApplicationSupportDirectory();
    final dir = Directory(p.join(appSupport.path, 'cookies'));
    await dir.create(recursive: true);
    return dir;
  }

  String _sanitizeWorkspaceId(String workspaceId) {
    final cleaned = workspaceId.replaceAll(RegExp(r'[^a-zA-Z0-9._-]'), '_');
    return cleaned.isEmpty ? 'default' : cleaned;
  }

  Future<Directory> workspaceDir(String workspaceId) async {
    final root = await _resolveRootDir();
    final dir = Directory(p.join(root.path, _sanitizeWorkspaceId(workspaceId)));
    await dir.create(recursive: true);
    return dir;
  }

  /// Returns (and lazily initializes) the [PersistCookieJar] for [workspaceId].
  Future<PersistCookieJar> jarFor(String workspaceId) async {
    final cached = _jars[workspaceId];
    if (cached != null) return cached;
    final dir = await workspaceDir(workspaceId);
    final storage = FileStorage(dir.path);
    final jar = PersistCookieJar(
      persistSession: true,
      ignoreExpires: false,
      storage: storage,
    );
    _jars[workspaceId] = jar;
    return jar;
  }

  /// Explicitly writes the `bryfo_session` cookie for [uri] and flushes to disk.
  Future<void> setSessionCookie(
    String workspaceId,
    Uri uri,
    String sessionId, {
    bool httpOnly = true,
    bool? secure,
  }) async {
    final jar = await jarFor(workspaceId);
    final cookie = Cookie(sessionCookieName, sessionId)
      ..path = '/'
      ..httpOnly = httpOnly
      ..secure = secure ?? (uri.scheme == 'https');
    await jar.saveFromResponse(uri, [cookie]);
  }

  /// Reads the current `bryfo_session` cookie value for [uri], if present.
  Future<String?> getSessionCookie(String workspaceId, Uri uri) async {
    final jar = await jarFor(workspaceId);
    final cookies = await jar.loadForRequest(uri);
    for (final c in cookies) {
      if (c.name == sessionCookieName && c.value.isNotEmpty) {
        return c.value;
      }
    }
    return null;
  }

  /// Returns all cookies matching [uri] for [workspaceId].
  Future<List<Cookie>> readAllCookies(String workspaceId, Uri uri) async {
    final jar = await jarFor(workspaceId);
    return jar.loadForRequest(uri);
  }

  /// Deletes all persisted cookies for [workspaceId] both in memory and on disk.
  Future<void> clearWorkspaceCookies(String workspaceId) async {
    final existing = _jars.remove(workspaceId);
    if (existing != null) {
      try {
        await existing.deleteAll();
      } catch (_) {
        // Proceed with directory cleanup below.
      }
    }
    final dir = await workspaceDir(workspaceId);
    if (await dir.exists()) {
      await dir.delete(recursive: true);
    }
  }
}
