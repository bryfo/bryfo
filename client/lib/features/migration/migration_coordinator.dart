import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:cookie_jar/cookie_jar.dart';
import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:path/path.dart' as p;

import '../../core/engine/local_engine_interface.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/network/bryfo_http_client.dart';
import '../../core/network/persistent_cookie_store.dart';
import '../../core/network/step_up_manager.dart';
import '../../core/storage/workspace_store.dart';

/// Lifecycle stages reported during a streaming Web/Self-Hosted -> Local migration.
enum MigrationStage {
  idle,
  verifyingSource,
  exporting,
  startingLocal,
  importing,
  done,
  cancelled,
  error,
}

/// Immutable progress snapshot emitted by [MigrationCoordinator.migrateToLocal].
@immutable
class MigrationProgress {
  const MigrationProgress({
    required this.stage,
    this.bytesTransferred = 0,
    this.totalBytes = -1,
    this.message,
    this.error,
    this.errorCode,
    this.summary,
  });

  final MigrationStage stage;
  final int bytesTransferred;

  /// Total byte count if known from response headers or temp file length, else `-1`.
  final int totalBytes;

  final String? message;
  final String? error;
  final String? errorCode;
  final MigrationRestoreSummary? summary;

  double? get fraction {
    if (totalBytes <= 0) return null;
    final ratio = bytesTransferred / totalBytes;
    if (ratio < 0) return 0;
    if (ratio > 1) return 1;
    return ratio;
  }
}

/// Factory hook allowing unit tests to inject mocked [BryfoApiClient] instances.
typedef MigrationClientFactory = Future<({BryfoApiClient client, bool ownsDio})>
    Function(WorkspaceConfig workspace);

/// Streaming encrypted migration coordinator for moving configuration and
/// (optionally) full mail history from Cloud/Self-Hosted to Local SQLite mode.
///
/// Guarantees:
/// - O(1) memory during export: streams chunks straight to a `0600` temp `.zip`.
/// - Ephemeral 32-byte cryptographically random vault passphrase per migration.
/// - Best-effort zeroization of the passphrase byte buffer and unconditional
///   deletion of the temp archive inside `finally`.
/// - Cancellable at any stage via [CancelToken].
class MigrationCoordinator {
  MigrationCoordinator({
    required this.workspaceStore,
    required this.cookieStore,
    required this.stepUpManager,
    this.localEngine,
    this.tempDirectoryOverride,
    this.clientFactory,
    this.onUntrustedCert,
  });

  final WorkspaceStore workspaceStore;
  final PersistentCookieStore cookieStore;
  final StepUpManager stepUpManager;
  final LocalEngineController? localEngine;
  final Directory? tempDirectoryOverride;
  final MigrationClientFactory? clientFactory;
  final void Function(PendingUntrustedCert cert)? onUntrustedCert;

  /// Generates a 32-byte CSPRNG passphrase encoded as base64url (43 ASCII chars).
  /// Returned as mutable UTF-8 bytes so callers can wipe it in `finally`.
  static Uint8List generateEphemeralPassphraseBytes() {
    final rng = Random.secure();
    final raw = Uint8List(32);
    for (var i = 0; i < raw.length; i++) {
      raw[i] = rng.nextInt(256);
    }
    final encoded = base64UrlEncode(raw).replaceAll('=', '');
    // Zero raw entropy buffer immediately after encoding.
    wipeBytes(raw);
    return Uint8List.fromList(utf8.encode(encoded));
  }

  /// Overwrites a mutable byte buffer with zeros.
  static void wipeBytes(Uint8List buffer) {
    for (var i = 0; i < buffer.length; i++) {
      buffer[i] = 0;
    }
  }

  Future<({BryfoApiClient client, bool ownsDio})> _openClient(
    WorkspaceConfig workspace,
  ) async {
    if (clientFactory != null) {
      return clientFactory!(workspace);
    }
    final CookieJar jar = await cookieStore.jarFor(workspace.id);
    final dio = createBryfoDio(
      workspace: workspace,
      workspaceStore: workspaceStore,
      cookieJar: jar,
      stepUpManager: stepUpManager,
      onUntrustedCert: onUntrustedCert,
      receiveTimeout: const Duration(minutes: 30),
      sendTimeout: const Duration(minutes: 30),
    );
    return (
      client: BryfoApiClient(
        dio: dio,
        baseUrl: workspace.baseUrl,
        workspaceId: workspace.id,
        stepUpManager: stepUpManager,
      ),
      ownsDio: true,
    );
  }

  Future<T> _withClient<T>(
    WorkspaceConfig workspace,
    Future<T> Function(BryfoApiClient client) fn,
  ) async {
    final opened = await _openClient(workspace);
    try {
      return await fn(opened.client);
    } finally {
      if (opened.ownsDio) {
        opened.client.dio.close(force: false);
      }
    }
  }

  /// Verifies the source workspace has a live authenticated session.
  Future<User> inspectSource(WorkspaceConfig source) async {
    if (source.isLocal) {
      throw const BryfoApiException(
        statusCode: 400,
        code: 'INVALID_SOURCE',
        message: 'Source workspace must be Cloud or Self-Hosted.',
      );
    }
    return _withClient(source, (api) => api.me());
  }

  /// Ensures a restricted (`0600` on POSIX) temp file path for the archive.
  Future<File> _createPrivateTempFile() async {
    final baseDir = tempDirectoryOverride ?? Directory.systemTemp;
    await baseDir.create(recursive: true);
    final fileName =
        'bryfo_migration_${DateTime.now().toUtc().microsecondsSinceEpoch}.zip';
    final file = File(p.join(baseDir.path, fileName));
    await file.create(exclusive: true);
    if (!kIsWeb && (Platform.isLinux || Platform.isMacOS)) {
      try {
        await Process.run('chmod', ['600', file.path]);
      } catch (_) {
        // Best effort if chmod is unavailable in restricted sandbox.
      }
    }
    return file;
  }

  /// Executes the end-to-end encrypted streaming migration into the local
  /// SQLite workspace.
  Future<MigrationRestoreSummary> migrateToLocal({
    required WorkspaceConfig sourceWorkspace,
    MigrationExportScope scope = MigrationExportScope.full,
    bool includeCredentials = true,
    String? stepUpPassword,
    String? stepUpTotpCode,
    String? localStepUpPassword,
    String? localStepUpTotpCode,
    int preferredLocalPort = 18470,
    CancelToken? cancelToken,
    ValueChanged<MigrationProgress>? onProgress,
  }) async {
    final token = cancelToken ?? CancelToken();
    final passphraseBytes = generateEphemeralPassphraseBytes();
    File? tempFile;

    void emit(MigrationProgress p) {
      onProgress?.call(p);
    }

    try {
      // 1. Verify source session & Step-Up token.
      emit(const MigrationProgress(stage: MigrationStage.verifyingSource));
      _throwIfCancelled(token);

      await _withClient(sourceWorkspace, (sourceApi) async {
        // Ensure source session is valid before asking for export.
        await sourceApi.me();
        _throwIfCancelled(token);

        final hasCreds =
            (stepUpPassword != null && stepUpPassword.trim().isNotEmpty) ||
                (stepUpTotpCode != null && stepUpTotpCode.trim().isNotEmpty);
        final cachedStepUp = stepUpManager.getToken(sourceWorkspace.id);
        if (hasCreds || cachedStepUp == null) {
          await sourceApi.verifyStepUp(
            password: stepUpPassword?.trim(),
            totpCode: stepUpTotpCode?.trim(),
          );
        }
      });

      _throwIfCancelled(token);

      // 2. Stream encrypted archive directly to a 0600 temp file (O(1) RAM).
      tempFile = await _createPrivateTempFile();
      emit(const MigrationProgress(stage: MigrationStage.exporting));

      final passphrase = includeCredentials ? utf8.decode(passphraseBytes) : '';
      var exportedBytes = 0;

      await _withClient(sourceWorkspace, (sourceApi) async {
        final response = await sourceApi.dio.post<ResponseBody>(
          '/account/export',
          data: {
            'scope': scope.wireValue,
            'include_credentials': includeCredentials,
            if (passphrase.isNotEmpty) 'passphrase': passphrase,
          },
          options: Options(
            responseType: ResponseType.stream,
            receiveTimeout: const Duration(minutes: 30),
          ),
          cancelToken: token,
        );

        final contentLengthHeader =
            response.headers.value(Headers.contentLengthHeader);
        final totalBytes = int.tryParse(contentLengthHeader ?? '') ?? -1;

        final body = response.data;
        if (body == null) {
          throw const BryfoApiException(
            statusCode: 500,
            code: 'EMPTY_EXPORT_STREAM',
            message: 'Source server returned an empty export stream.',
          );
        }

        final sink = tempFile!.openWrite();
        try {
          await for (final chunk in body.stream) {
            _throwIfCancelled(token);
            sink.add(chunk);
            exportedBytes += chunk.length;
            emit(
              MigrationProgress(
                stage: MigrationStage.exporting,
                bytesTransferred: exportedBytes,
                totalBytes: totalBytes,
              ),
            );
          }
          await sink.flush();
        } finally {
          await sink.close();
        }
      });

      _throwIfCancelled(token);

      // 3. Ensure embedded local SQLite engine is running & bootstrapped.
      emit(
        MigrationProgress(
          stage: MigrationStage.startingLocal,
          bytesTransferred: exportedBytes,
          totalBytes: exportedBytes,
        ),
      );

      final localWorkspace = await _ensureLocalWorkspaceReady(
        preferredPort: preferredLocalPort,
      );
      _throwIfCancelled(token);

      // 4. Stream multipart upload into local `/account/restore`.
      final fileSize = await tempFile.length();
      emit(
        MigrationProgress(
          stage: MigrationStage.importing,
          bytesTransferred: 0,
          totalBytes: fileSize,
        ),
      );

      final summary = await _withClient(localWorkspace, (localApi) async {
        // Local backend also enforces X-Bryfo-Step-Up on /account/restore.
        if (stepUpManager.getToken(localWorkspace.id) == null) {
          try {
            await localApi.verifyStepUp(
              password: localStepUpPassword?.trim(),
              totpCode: localStepUpTotpCode?.trim(),
            );
          } on BryfoApiException {
            // Re-throw only if the server actually rejects /restore below; some
            // local builds/tests allow fresh-session step-up or pre-cached token.
          }
        }

        final form = FormData.fromMap({
          'file': await MultipartFile.fromFile(
            tempFile!.path,
            filename: scope == MigrationExportScope.configOnly
                ? 'bryfo-config.zip'
                : 'bryfo-full.zip',
          ),
          'restore_config': 'true',
          'restore_mail':
              scope == MigrationExportScope.full ? 'true' : 'false',
          if (passphrase.isNotEmpty) 'passphrase': passphrase,
          if (!includeCredentials) 'skip_credentials': 'true',
        });

        final resp = await localApi.dio.post<dynamic>(
          '/account/restore',
          data: form,
          options: Options(
            sendTimeout: const Duration(minutes: 30),
            receiveTimeout: const Duration(minutes: 30),
          ),
          cancelToken: token,
          onSendProgress: (sent, total) {
            emit(
              MigrationProgress(
                stage: MigrationStage.importing,
                bytesTransferred: sent,
                totalBytes: total > 0 ? total : fileSize,
              ),
            );
          },
        );

        final dataMap = resp.data is Map
            ? (resp.data as Map).map((k, v) => MapEntry(k.toString(), v))
            : const <String, dynamic>{};
        final resultMap = dataMap['result'] is Map
            ? (dataMap['result'] as Map).map((k, v) => MapEntry(k.toString(), v))
            : dataMap;
        return MigrationRestoreSummary.fromJson(resultMap);
      });

      emit(
        MigrationProgress(
          stage: MigrationStage.done,
          bytesTransferred: fileSize,
          totalBytes: fileSize,
          summary: summary,
        ),
      );
      return summary;
    } on DioException catch (err) {
      if (err.type == DioExceptionType.cancel || token.isCancelled) {
        emit(const MigrationProgress(stage: MigrationStage.cancelled));
        rethrow;
      }
      final apiErr = BryfoApiException.fromDioException(err);
      emit(
        MigrationProgress(
          stage: MigrationStage.error,
          error: apiErr.message,
          errorCode: apiErr.code,
        ),
      );
      throw apiErr;
    } on BryfoApiException catch (err) {
      emit(
        MigrationProgress(
          stage: MigrationStage.error,
          error: err.message,
          errorCode: err.code,
        ),
      );
      rethrow;
    } catch (err) {
      if (token.isCancelled) {
        emit(const MigrationProgress(stage: MigrationStage.cancelled));
      } else {
        emit(
          MigrationProgress(
            stage: MigrationStage.error,
            error: err.toString(),
            errorCode: 'MIGRATION_ERROR',
          ),
        );
      }
      rethrow;
    } finally {
      // Zero ephemeral passphrase bytes and ALWAYS delete temp archive.
      wipeBytes(passphraseBytes);
      if (tempFile != null) {
        try {
          if (await tempFile.exists()) {
            await tempFile.delete();
          }
        } catch (_) {
          // Best effort cleanup; temp dir OS sweep handles leftovers.
        }
      }
    }
  }

  Future<WorkspaceConfig> _ensureLocalWorkspaceReady({
    required int preferredPort,
  }) async {
    final engine = localEngine;
    if (engine != null) {
      if (!engine.isRunning) {
        await engine.start(preferredPort: preferredPort);
      } else if (engine.currentStatus.paused) {
        await engine.resume();
      }
      final boot = await engine.bootstrapSessionCookie();
      final bootUrl = boot.baseUrl.endsWith('/')
          ? boot.baseUrl.substring(0, boot.baseUrl.length - 1)
          : boot.baseUrl;
      final bootUri = Uri.parse(bootUrl);
      await cookieStore.setSessionCookie(
        WorkspaceStore.localWorkspaceId,
        bootUri,
        boot.sessionCookieValue,
        httpOnly: true,
        secure: bootUri.scheme == 'https',
      );
      return workspaceStore.upsertLocalWorkspace(bootUrl, activate: false);
    }

    final existingLocal = workspaceStore.getWorkspaceById(
      WorkspaceStore.localWorkspaceId,
    );
    if (existingLocal != null) {
      return existingLocal;
    }
    throw const BryfoApiException(
      statusCode: 503,
      code: 'LOCAL_ENGINE_UNAVAILABLE',
      message: 'Local SQLite engine is not available on this platform.',
    );
  }

  void _throwIfCancelled(CancelToken token) {
    if (token.isCancelled) {
      throw DioException.requestCancelled(
        requestOptions: RequestOptions(path: '/account/export'),
        reason: 'Migration cancelled by user',
      );
    }
  }
}
