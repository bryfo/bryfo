import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';

/// Thrown when the encrypted local master key cannot be safely unlocked.
///
/// Callers must surface an actionable recovery/unlock error rather than
/// silently regenerating a key and destroying existing encrypted data.
class SecureKeyStoreException implements Exception {
  const SecureKeyStoreException(this.message, {this.cause});

  final String message;
  final Object? cause;

  @override
  String toString() => 'SecureKeyStoreException: $message';
}

/// Abstract adapter over platform secure storage to enable clean unit testing.
abstract class SecureStorageAdapter {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
}

class FlutterSecureStorageAdapter implements SecureStorageAdapter {
  FlutterSecureStorageAdapter([FlutterSecureStorage? storage])
      : _storage = storage ?? const FlutterSecureStorage();

  final FlutterSecureStorage _storage;

  @override
  Future<String?> read(String key) => _storage.read(key: key);

  @override
  Future<void> write(String key, String value) =>
      _storage.write(key: key, value: value);

  @override
  Future<void> delete(String key) => _storage.delete(key: key);
}

/// Manages OS-keystore-backed secrets including the fail-closed local SQLite
/// master encryption key (`master.key.enc`) and per-workspace secret slots.
class SecureKeyStore {
  SecureKeyStore({
    SecureStorageAdapter? adapter,
    this._masterKeySentinelFile,
  })  : _adapter = adapter ?? FlutterSecureStorageAdapter();

  static const String masterKeyStorageSlot = 'master.key.enc';

  final SecureStorageAdapter _adapter;

  /// Optional marker file alongside `bryfo.db` confirming a master key has
  /// previously been created. When present, missing/unreadable keystore entries
  /// fail closed instead of regenerating a new key.
  final File? _masterKeySentinelFile;

  /// Reads an existing master key or creates a fresh 32-byte key on first run.
  ///
  /// **Fail-closed invariant**:
  /// - If reading from OS secure storage throws, rethrows [SecureKeyStoreException].
  /// - If the sentinel file exists (indicating an existing encrypted database)
  ///   but the keystore slot is missing or empty, throws [SecureKeyStoreException]
  ///   instead of silently overwriting/regenerating the key.
  /// - If an existing value is malformed (not valid 32-byte base64), throws.
  Future<String> getOrCreateMasterKey({File? sentinelFileOverride}) async {
    final sentinel = sentinelFileOverride ?? _masterKeySentinelFile;
    String? existing;
    try {
      existing = await _adapter.read(masterKeyStorageSlot);
    } catch (err) {
      throw SecureKeyStoreException(
        'Failed to unlock master key from OS keystore',
        cause: err,
      );
    }

    if (existing != null && existing.isNotEmpty) {
      try {
        final decoded = base64Decode(existing);
        if (decoded.length != 32) {
          throw const SecureKeyStoreException(
            'Stored master key has invalid length',
          );
        }
      } on SecureKeyStoreException {
        rethrow;
      } catch (err) {
        throw SecureKeyStoreException(
          'Stored master key is corrupted and cannot be decoded',
          cause: err,
        );
      }
      return existing;
    }

    // Fail closed if a previously initialized encrypted DB marker exists.
    if (sentinel != null && await sentinel.exists()) {
      throw const SecureKeyStoreException(
        'Encrypted master key marker exists but keystore entry is missing; '
        'refusing to regenerate key to avoid data loss.',
      );
    }

    final rng = Random.secure();
    final bytes = List<int>.generate(32, (_) => rng.nextInt(256));
    final generated = base64Encode(bytes);
    try {
      await _adapter.write(masterKeyStorageSlot, generated);
      if (sentinel != null) {
        await sentinel.parent.create(recursive: true);
        await sentinel.writeAsString('v1', flush: true);
      }
    } catch (err) {
      throw SecureKeyStoreException(
        'Failed to persist newly generated master key',
        cause: err,
      );
    }
    return generated;
  }

  /// Reads the master key if present without generating one.
  Future<String?> readMasterKey() async {
    try {
      final value = await _adapter.read(masterKeyStorageSlot);
      if (value == null || value.isEmpty) return null;
      return value;
    } catch (err) {
      throw SecureKeyStoreException(
        'Failed to read master key from OS keystore',
        cause: err,
      );
    }
  }

  String _workspaceSlot(String workspaceId, String name) =>
      'ws.$workspaceId.$name';

  Future<String?> readWorkspaceSecret(String workspaceId, String name) =>
      _adapter.read(_workspaceSlot(workspaceId, name));

  Future<void> writeWorkspaceSecret(
    String workspaceId,
    String name,
    String value,
  ) =>
      _adapter.write(_workspaceSlot(workspaceId, name), value);

  Future<void> deleteWorkspaceSecret(String workspaceId, String name) =>
      _adapter.delete(_workspaceSlot(workspaceId, name));

  Future<String?> read(String key) => _adapter.read(key);
  Future<void> write(String key, String value) => _adapter.write(key, value);
  Future<void> delete(String key) => _adapter.delete(key);
}
