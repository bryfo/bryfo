import 'dart:convert';
import 'dart:io';

import 'package:path/path.dart' as p;
import 'package:path_provider/path_provider.dart';
import 'package:sqlite3/sqlite3.dart';

import '../models/mail_models.dart';

/// Fast local SQLite UI cache stored strictly in `bryfo_ui_cache.db`.
///
/// Never touches the embedded Go local engine's `bryfo.db`.
/// Every table is partitioned by `workspace_id` for strict multi-workspace isolation.
class LocalCacheDb {
  LocalCacheDb._(this._db);

  static const String cacheFileName = 'bryfo_ui_cache.db';

  final Database _db;

  /// Opens the on-disk UI cache database inside application support storage.
  static Future<LocalCacheDb> open({Directory? directory}) async {
    final dir = directory ?? await getApplicationSupportDirectory();
    await dir.create(recursive: true);
    final dbPath = p.join(dir.path, cacheFileName);
    final db = sqlite3.open(dbPath);
    final cache = LocalCacheDb._(db);
    cache._initSchema();
    return cache;
  }

  /// Opens an in-memory cache database (for unit tests).
  static LocalCacheDb inMemory() {
    final db = sqlite3.openInMemory();
    final cache = LocalCacheDb._(db);
    cache._initSchema();
    return cache;
  }

  void _initSchema() {
    _db.execute('PRAGMA journal_mode = WAL;');
    _db.execute('PRAGMA synchronous = NORMAL;');
    _db.execute('''
      CREATE TABLE IF NOT EXISTS cached_threads (
        workspace_id TEXT NOT NULL,
        scope TEXT NOT NULL,
        folder TEXT NOT NULL,
        thread_id TEXT NOT NULL,
        last_message_at TEXT NOT NULL,
        payload_json TEXT NOT NULL,
        updated_at INTEGER NOT NULL,
        PRIMARY KEY (workspace_id, scope, folder, thread_id)
      );
      CREATE INDEX IF NOT EXISTS idx_cached_threads_lookup
        ON cached_threads (workspace_id, scope, folder, last_message_at DESC);

      CREATE TABLE IF NOT EXISTS cached_folders (
        workspace_id TEXT NOT NULL,
        folder_id TEXT NOT NULL,
        payload_json TEXT NOT NULL,
        updated_at INTEGER NOT NULL,
        PRIMARY KEY (workspace_id, folder_id)
      );

      CREATE TABLE IF NOT EXISTS cached_accounts (
        workspace_id TEXT NOT NULL,
        account_id TEXT NOT NULL,
        payload_json TEXT NOT NULL,
        updated_at INTEGER NOT NULL,
        PRIMARY KEY (workspace_id, account_id)
      );

      CREATE TABLE IF NOT EXISTS cached_labels (
        workspace_id TEXT NOT NULL,
        label_id TEXT NOT NULL,
        payload_json TEXT NOT NULL,
        updated_at INTEGER NOT NULL,
        PRIMARY KEY (workspace_id, label_id)
      );

      CREATE TABLE IF NOT EXISTS cached_unread (
        workspace_id TEXT NOT NULL,
        scope TEXT NOT NULL,
        payload_json TEXT NOT NULL,
        updated_at INTEGER NOT NULL,
        PRIMARY KEY (workspace_id, scope)
      );

      CREATE TABLE IF NOT EXISTS offline_drafts (
        workspace_id TEXT NOT NULL,
        draft_id TEXT NOT NULL,
        payload_json TEXT NOT NULL,
        updated_at INTEGER NOT NULL,
        PRIMARY KEY (workspace_id, draft_id)
      );
    ''');
  }

  int _nowMs() => DateTime.now().millisecondsSinceEpoch;

  // --- Threads ---

  void upsertThreads(
    String workspaceId, {
    required String scope,
    required String folder,
    required List<ThreadSummary> threads,
    bool replaceFolder = false,
  }) {
    final now = _nowMs();
    _db.execute('BEGIN');
    try {
      if (replaceFolder) {
        _db.execute(
          'DELETE FROM cached_threads WHERE workspace_id = ? AND scope = ? AND folder = ?',
          [workspaceId, scope, folder],
        );
      }
      final stmt = _db.prepare('''
        INSERT INTO cached_threads
          (workspace_id, scope, folder, thread_id, last_message_at, payload_json, updated_at)
        VALUES (?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT (workspace_id, scope, folder, thread_id) DO UPDATE SET
          last_message_at = excluded.last_message_at,
          payload_json = excluded.payload_json,
          updated_at = excluded.updated_at
      ''');
      try {
        for (final t in threads) {
          stmt.execute([
            workspaceId,
            scope,
            folder,
            t.id,
            t.lastMessageAt,
            jsonEncode(t.toJson()),
            now,
          ]);
        }
      } finally {
        stmt.close();
      }
      _db.execute('COMMIT');
    } catch (_) {
      _db.execute('ROLLBACK');
      rethrow;
    }
  }

  List<ThreadSummary> getThreads(
    String workspaceId, {
    required String scope,
    required String folder,
    int limit = 100,
    int offset = 0,
  }) {
    final rows = _db.select(
      '''
      SELECT payload_json FROM cached_threads
      WHERE workspace_id = ? AND scope = ? AND folder = ?
      ORDER BY last_message_at DESC
      LIMIT ? OFFSET ?
      ''',
      [workspaceId, scope, folder, limit, offset],
    );
    return rows
        .map((r) => ThreadSummary.fromJson(
              jsonDecode(r['payload_json'] as String) as Map<String, dynamic>,
            ))
        .toList(growable: false);
  }

  void deleteThread(String workspaceId, String threadId) {
    _db.execute(
      'DELETE FROM cached_threads WHERE workspace_id = ? AND thread_id = ?',
      [workspaceId, threadId],
    );
  }

  // --- Folders ---

  void upsertFolders(
    String workspaceId,
    List<CustomFolder> folders, {
    bool replaceAll = true,
  }) {
    final now = _nowMs();
    _db.execute('BEGIN');
    try {
      if (replaceAll) {
        _db.execute(
          'DELETE FROM cached_folders WHERE workspace_id = ?',
          [workspaceId],
        );
      }
      final stmt = _db.prepare('''
        INSERT INTO cached_folders (workspace_id, folder_id, payload_json, updated_at)
        VALUES (?, ?, ?, ?)
        ON CONFLICT (workspace_id, folder_id) DO UPDATE SET
          payload_json = excluded.payload_json,
          updated_at = excluded.updated_at
      ''');
      try {
        for (final f in folders) {
          stmt.execute([workspaceId, f.id, jsonEncode(f.toJson()), now]);
        }
      } finally {
        stmt.close();
      }
      _db.execute('COMMIT');
    } catch (_) {
      _db.execute('ROLLBACK');
      rethrow;
    }
  }

  List<CustomFolder> getFolders(String workspaceId) {
    final rows = _db.select(
      'SELECT payload_json FROM cached_folders WHERE workspace_id = ?',
      [workspaceId],
    );
    return rows
        .map((r) => CustomFolder.fromJson(
              jsonDecode(r['payload_json'] as String) as Map<String, dynamic>,
            ))
        .toList(growable: false);
  }

  // --- Accounts ---

  void upsertAccounts(
    String workspaceId,
    List<MailAccount> accounts, {
    bool replaceAll = true,
  }) {
    final now = _nowMs();
    _db.execute('BEGIN');
    try {
      if (replaceAll) {
        _db.execute(
          'DELETE FROM cached_accounts WHERE workspace_id = ?',
          [workspaceId],
        );
      }
      final stmt = _db.prepare('''
        INSERT INTO cached_accounts (workspace_id, account_id, payload_json, updated_at)
        VALUES (?, ?, ?, ?)
        ON CONFLICT (workspace_id, account_id) DO UPDATE SET
          payload_json = excluded.payload_json,
          updated_at = excluded.updated_at
      ''');
      try {
        for (final a in accounts) {
          stmt.execute([workspaceId, a.id, jsonEncode(a.toJson()), now]);
        }
      } finally {
        stmt.close();
      }
      _db.execute('COMMIT');
    } catch (_) {
      _db.execute('ROLLBACK');
      rethrow;
    }
  }

  List<MailAccount> getAccounts(String workspaceId) {
    final rows = _db.select(
      'SELECT payload_json FROM cached_accounts WHERE workspace_id = ?',
      [workspaceId],
    );
    return rows
        .map((r) => MailAccount.fromJson(
              jsonDecode(r['payload_json'] as String) as Map<String, dynamic>,
            ))
        .toList(growable: false);
  }

  // --- Labels ---

  void upsertLabels(
    String workspaceId,
    List<Label> labels, {
    bool replaceAll = true,
  }) {
    final now = _nowMs();
    _db.execute('BEGIN');
    try {
      if (replaceAll) {
        _db.execute(
          'DELETE FROM cached_labels WHERE workspace_id = ?',
          [workspaceId],
        );
      }
      final stmt = _db.prepare('''
        INSERT INTO cached_labels (workspace_id, label_id, payload_json, updated_at)
        VALUES (?, ?, ?, ?)
        ON CONFLICT (workspace_id, label_id) DO UPDATE SET
          payload_json = excluded.payload_json,
          updated_at = excluded.updated_at
      ''');
      try {
        for (final l in labels) {
          stmt.execute([workspaceId, l.id, jsonEncode(l.toJson()), now]);
        }
      } finally {
        stmt.close();
      }
      _db.execute('COMMIT');
    } catch (_) {
      _db.execute('ROLLBACK');
      rethrow;
    }
  }

  List<Label> getLabels(String workspaceId) {
    final rows = _db.select(
      'SELECT payload_json FROM cached_labels WHERE workspace_id = ?',
      [workspaceId],
    );
    return rows
        .map((r) => Label.fromJson(
              jsonDecode(r['payload_json'] as String) as Map<String, dynamic>,
            ))
        .toList(growable: false);
  }

  // --- Unread Summary ---

  void upsertUnread(
    String workspaceId,
    String scope,
    UnreadSummary summary,
  ) {
    _db.execute(
      '''
      INSERT INTO cached_unread (workspace_id, scope, payload_json, updated_at)
      VALUES (?, ?, ?, ?)
      ON CONFLICT (workspace_id, scope) DO UPDATE SET
        payload_json = excluded.payload_json,
        updated_at = excluded.updated_at
      ''',
      [workspaceId, scope, jsonEncode(summary.toJson()), _nowMs()],
    );
  }

  UnreadSummary? getUnread(String workspaceId, String scope) {
    final rows = _db.select(
      'SELECT payload_json FROM cached_unread WHERE workspace_id = ? AND scope = ? LIMIT 1',
      [workspaceId, scope],
    );
    if (rows.isEmpty) return null;
    return UnreadSummary.fromJson(
      jsonDecode(rows.first['payload_json'] as String) as Map<String, dynamic>,
    );
  }

  // --- Offline Drafts ---

  void upsertOfflineDraft(String workspaceId, Draft draft) {
    _db.execute(
      '''
      INSERT INTO offline_drafts (workspace_id, draft_id, payload_json, updated_at)
      VALUES (?, ?, ?, ?)
      ON CONFLICT (workspace_id, draft_id) DO UPDATE SET
        payload_json = excluded.payload_json,
        updated_at = excluded.updated_at
      ''',
      [workspaceId, draft.id, jsonEncode(draft.toJson()), _nowMs()],
    );
  }

  List<Draft> getOfflineDrafts(String workspaceId) {
    final rows = _db.select(
      'SELECT payload_json FROM offline_drafts WHERE workspace_id = ? ORDER BY updated_at DESC',
      [workspaceId],
    );
    return rows
        .map((r) => Draft.fromJson(
              jsonDecode(r['payload_json'] as String) as Map<String, dynamic>,
            ))
        .toList(growable: false);
  }

  void deleteOfflineDraft(String workspaceId, String draftId) {
    _db.execute(
      'DELETE FROM offline_drafts WHERE workspace_id = ? AND draft_id = ?',
      [workspaceId, draftId],
    );
  }

  // --- Pruning & Isolation ---

  /// Removes cached thread entries older than [maxAge].
  int pruneOldThreads(String workspaceId, Duration maxAge) {
    final cutoff = _nowMs() - maxAge.inMilliseconds;
    _db.execute(
      'DELETE FROM cached_threads WHERE workspace_id = ? AND updated_at < ?',
      [workspaceId, cutoff],
    );
    return _db.updatedRows;
  }

  /// Clears every cached record belonging strictly to [workspaceId].
  void clearWorkspace(String workspaceId) {
    _db.execute('BEGIN');
    try {
      for (final table in const [
        'cached_threads',
        'cached_folders',
        'cached_accounts',
        'cached_labels',
        'cached_unread',
        'offline_drafts',
      ]) {
        _db.execute(
          'DELETE FROM $table WHERE workspace_id = ?',
          [workspaceId],
        );
      }
      _db.execute('COMMIT');
    } catch (_) {
      _db.execute('ROLLBACK');
      rethrow;
    }
  }

  void close() {
    _db.close();
  }
}
