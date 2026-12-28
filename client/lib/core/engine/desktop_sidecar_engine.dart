import 'dart:async';
import 'dart:collection';
import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:path/path.dart' as p;
import 'package:path_provider/path_provider.dart';

import 'local_engine_interface.dart';

/// Minimal key-value secret store interface so keyring access can be unit-tested
/// without platform method channels.
abstract interface class SecretStorageAdapter {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
}

/// Production [SecretStorageAdapter] backed by OS Keychain / Credential Manager / libsecret.
class FlutterSecureStorageAdapter implements SecretStorageAdapter {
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

/// Thrown when the local master encryption key cannot be safely loaded or verified.
///
/// This error is strictly fail-closed: Bryfo never overwrites an existing key or
/// silently generates a replacement when keyring access fails.
class LocalEngineKeyError extends StateError {
  LocalEngineKeyError(super.message, {this.cause});

  final Object? cause;
}

/// Thrown when another live Bryfo desktop process holds `bryfo.lock` in `dataDir`.
class LocalEngineLockException implements Exception {
  LocalEngineLockException(this.message, {this.holderPid});

  final String message;
  final int? holderPid;

  @override
  String toString() => 'LocalEngineLockException: $message';
}

/// Thrown when no bundled or configured sidecar binary can be located.
class LocalEngineBinaryNotFoundException implements Exception {
  LocalEngineBinaryNotFoundException(this.searchedPaths);

  final List<String> searchedPaths;

  @override
  String toString() =>
      'LocalEngineBinaryNotFoundException: bryfo sidecar binary not found. '
      'Searched: ${searchedPaths.join(', ')}';
}

typedef PidLivenessChecker = Future<bool> Function(int pid);

/// Manages the local pure-Go `bryfo` sidecar process on Linux, macOS, and Windows.
class DesktopSidecarEngine implements LocalEngineController {
  DesktopSidecarEngine({
    String? dataDir,
    this._binaryPathOverride,
    SecretStorageAdapter? secretStorage,
    this.readyTimeout = const Duration(seconds: 25),
    this.shutdownHttpTimeout = const Duration(milliseconds: 1500),
    this.shutdownGraceTimeout = const Duration(seconds: 5),
    this.portProbeSpan = 20,
    this.maxLogBytes = 2 * 1024 * 1024,
    this.logRingCapacity = 200,
    this.autoRestartOnCrash = true,
    this.crashBackoffDelays = const [
      Duration(seconds: 1),
      Duration(seconds: 3),
      Duration(seconds: 6),
    ],
    this.crashWindow = const Duration(seconds: 60),
    PidLivenessChecker? pidLivenessChecker,
    String Function()? executablePathProvider,
    Map<String, String>? environmentProvider,
  })  : _configuredDataDir = dataDir,
        _secretStorage = secretStorage ?? FlutterSecureStorageAdapter(),
        _pidLivenessChecker = pidLivenessChecker ?? _defaultIsPidAlive,
        _executablePathProvider =
            executablePathProvider ?? (() => Platform.resolvedExecutable),
        _env = environmentProvider ?? Platform.environment;

  static const String _masterKeyStorageName = 'bryfo_local_master_key_v1';
  static const String _masterKeyMarkerFile = 'master.key.enc';
  static const String _lockFileName = 'bryfo.lock';
  static const String _logFileName = 'sidecar.log';
  static const int _masterKeyBytes = 32;
  static const int _bootTokenBytes = 32;
  static const Set<String> _sanitizedEnvAllowlist = {
    'PATH',
    'HOME',
    'USER',
    'LOGNAME',
    'USERPROFILE',
    'APPDATA',
    'LOCALAPPDATA',
    'TMPDIR',
    'TEMP',
    'TMP',
    'SystemRoot',
    'WINDIR',
    'COMSPEC',
    'PATHEXT',
    'SSL_CERT_FILE',
    'SSL_CERT_DIR',
    'XDG_DATA_HOME',
    'XDG_CONFIG_HOME',
    'XDG_CACHE_HOME',
    'LANG',
    'LC_ALL',
  };

  static final RegExp _masterKeyFormat = RegExp(r'^v[1-9]\d*:([A-Za-z0-9+/]+={0,2})$');

  final String? _configuredDataDir;
  final String? _binaryPathOverride;
  final SecretStorageAdapter _secretStorage;
  final Duration readyTimeout;
  final Duration shutdownHttpTimeout;
  final Duration shutdownGraceTimeout;
  final int portProbeSpan;
  final int maxLogBytes;
  final int logRingCapacity;
  final bool autoRestartOnCrash;
  final List<Duration> crashBackoffDelays;
  final Duration crashWindow;
  final PidLivenessChecker _pidLivenessChecker;
  final String Function() _executablePathProvider;
  final Map<String, String> _env;

  final StreamController<LocalEngineSnapshot> _statusController =
      StreamController<LocalEngineSnapshot>.broadcast();
  final ListQueue<String> _logRing = ListQueue<String>();
  final List<DateTime> _recentCrashTimes = <DateTime>[];

  LocalEngineSnapshot _status = const LocalEngineSnapshot.stopped();
  Process? _process;
  StreamSubscription<String>? _stdoutSub;
  StreamSubscription<String>? _stderrSub;
  File? _lockFile;
  File? _logFile;
  IOSink? _logSink;
  int _currentLogBytes = 0;
  String? _bootToken;
  String? _resolvedDataDir;
  String? _sessionCookieHeader;
  int _lastPreferredPort = 18470;
  bool _stopping = false;
  bool _disposed = false;
  Timer? _restartTimer;
  Future<void>? _activeLifecycleOp;

  @override
  LocalEngineSnapshot get currentStatus => _status;

  @override
  Stream<LocalEngineSnapshot> get statusStream => _statusController.stream;

  @override
  bool get isRunning => _status.isRunning;

  void _emit(LocalEngineSnapshot next) {
    _status = next;
    if (!_statusController.isClosed) {
      _statusController.add(next);
    }
  }

  /// Resolves the sidecar binary path using env override, bundle layout, and dev paths.
  String resolveBinaryPath({List<String>? outSearched}) {
    final exeName = Platform.isWindows ? 'bryfo.exe' : 'bryfo';
    final exeDir = p.dirname(_executablePathProvider());
    final cwd = Directory.current.path;

    final candidates = <String>[
      if (_binaryPathOverride != null && _binaryPathOverride.trim().isNotEmpty)
        _binaryPathOverride.trim(),
      if ((_env['BRYFO_LOCAL_BIN'] ?? '').trim().isNotEmpty)
        _env['BRYFO_LOCAL_BIN']!.trim(),
      p.join(exeDir, 'bin', exeName),
      p.join(exeDir, 'data', 'flutter_assets', 'assets', 'bin', exeName),
      p.join(exeDir, exeName),
      // macOS .app bundle Contents/Resources/bin/bryfo
      p.normalize(p.join(exeDir, '..', 'Resources', 'bin', exeName)),
      // Development checkout paths relative to client/ or repo root
      p.normalize(p.join(cwd, '..', 'backend', 'bin', exeName)),
      p.normalize(p.join(cwd, 'backend', 'bin', exeName)),
      p.normalize(p.join(cwd, 'build', 'sidecar', exeName)),
    ];

    outSearched?.addAll(candidates);

    for (final candidate in candidates) {
      final file = File(candidate);
      if (file.existsSync()) {
        return file.absolute.path;
      }
    }

    throw LocalEngineBinaryNotFoundException(candidates);
  }

  /// Resolves the persistent data directory for SQLite DB, blobs, lockfile, and logs.
  Future<String> resolveDataDir() async {
    if (_resolvedDataDir != null) return _resolvedDataDir!;
    if (_configuredDataDir != null && _configuredDataDir.trim().isNotEmpty) {
      _resolvedDataDir = p.normalize(Directory(_configuredDataDir).absolute.path);
    } else {
      final support = await getApplicationSupportDirectory();
      _resolvedDataDir = p.join(support.path, 'local-engine');
    }
    await Directory(_resolvedDataDir!).create(recursive: true);
    await Directory(p.join(_resolvedDataDir!, 'blobs')).create(recursive: true);
    await Directory(p.join(_resolvedDataDir!, 'logs')).create(recursive: true);
    return _resolvedDataDir!;
  }

  /// Probes `127.0.0.1` for an available port in `[preferredPort, preferredPort + portProbeSpan]`.
  Future<int> findAvailablePort({int preferredPort = 18470}) async {
    final maxOffset = max(0, portProbeSpan);
    for (var offset = 0; offset <= maxOffset; offset++) {
      final candidate = preferredPort + offset;
      if (candidate <= 0 || candidate > 65535) continue;
      ServerSocket? socket;
      try {
        socket = await ServerSocket.bind(
          InternetAddress.loopbackIPv4,
          candidate,
          shared: false,
        );
        return candidate;
      } on SocketException {
        continue;
      } finally {
        await socket?.close();
      }
    }
    throw StateError(
      'No free loopback port found in range $preferredPort..${preferredPort + maxOffset}',
    );
  }

  /// Acquires an exclusive `bryfo.lock` in [dataDir], reclaiming stale locks when PID is dead.
  Future<File> acquireLock(String dataDir, {int? port}) async {
    final lockFile = File(p.join(dataDir, _lockFileName));
    final payload = jsonEncode({
      'pid': pid,
      'port': ?port,
      'startedAt': DateTime.now().toUtc().toIso8601String(),
    });

    for (var attempt = 0; attempt < 2; attempt++) {
      if (await lockFile.exists()) {
        final content = await lockFile.readAsString().catchError((_) => '');
        final existingPid = _parseLockPid(content);
        if (existingPid != null && existingPid != pid) {
          final alive = await _pidLivenessChecker(existingPid);
          if (alive) {
            throw LocalEngineLockException(
              'Another Bryfo local engine instance (PID $existingPid) already holds '
              '${lockFile.path}. Close it before launching a second instance.',
              holderPid: existingPid,
            );
          }
          _appendLog(
            '[desktop-engine] Reclaiming stale lockfile ${lockFile.path} from dead PID $existingPid',
          );
          await lockFile.delete().catchError((_) => lockFile);
        } else if (existingPid == null && content.trim().isNotEmpty) {
          _appendLog(
            '[desktop-engine] Reclaiming corrupt lockfile ${lockFile.path}',
          );
          await lockFile.delete().catchError((_) => lockFile);
        } else {
          // Empty or self-owned file: overwrite safely below.
          await lockFile.writeAsString(payload, flush: true);
          return lockFile;
        }
      }

      try {
        await lockFile.create(exclusive: true);
        await lockFile.writeAsString(payload, flush: true);
        return lockFile;
      } on FileSystemException {
        if (attempt == 1) {
          throw LocalEngineLockException(
            'Unable to acquire exclusive lockfile ${lockFile.path}',
          );
        }
      }
    }

    throw LocalEngineLockException(
      'Unable to acquire exclusive lockfile ${lockFile.path}',
    );
  }

  /// Releases `bryfo.lock` only if it still belongs to the current process.
  Future<void> releaseLock() async {
    final file = _lockFile;
    _lockFile = null;
    if (file == null) return;
    try {
      if (await file.exists()) {
        final content = await file.readAsString();
        final holderPid = _parseLockPid(content);
        if (holderPid == null || holderPid == pid) {
          await file.delete();
        }
      }
    } catch (_) {
      // Best-effort cleanup on shutdown.
    }
  }

  /// Loads or initializes the 256-bit `v1:<base64>` master encryption key.
  ///
  /// Fail-closed guarantees:
  /// - Never overwrites an existing key if keyring read throws or returns corrupt data.
  /// - Never generates a fresh key if `master.key.enc` or an existing `bryfo.db` is present
  ///   while the keyring entry is missing.
  Future<String> loadOrCreateMasterKey(String dataDir) async {
    final marker = File(p.join(dataDir, _masterKeyMarkerFile));
    final dbFile = File(p.join(dataDir, 'bryfo.db'));
    final markerExists = await marker.exists();
    final dbExists = await dbFile.exists();

    String? stored;
    try {
      stored = await _secretStorage.read(_masterKeyStorageName);
    } catch (err) {
      throw LocalEngineKeyError(
        'Failed to read Bryfo local master key from the OS keyring. '
        'Unlock your system keyring (Keychain / Credential Manager / libsecret) and restart Bryfo. '
        'The existing key was NOT overwritten.',
        cause: err,
      );
    }

    if (stored != null && stored.trim().isNotEmpty) {
      final candidate = stored.trim();
      if (!_isValidMasterKey(candidate)) {
        throw LocalEngineKeyError(
          'Stored Bryfo local master key in the OS keyring is malformed or corrupted. '
          'Refusing to overwrite it automatically. Restore your keyring backup or remove '
          '$_masterKeyStorageName manually only if you intend to reset local data.',
        );
      }
      if (!markerExists) {
        await _writeMasterKeyMarker(marker);
      }
      return candidate;
    }

    if (markerExists || dbExists) {
      throw LocalEngineKeyError(
        'Existing Bryfo local data was found ($dataDir), but the master encryption key '
        '($_masterKeyStorageName) is missing or inaccessible in the OS keyring. '
        'Refusing to generate a new key to avoid permanently losing access to encrypted credentials. '
        'Unlock or restore your OS keyring and try again.',
      );
    }

    final generated = _generateMasterKey();
    try {
      await _secretStorage.write(_masterKeyStorageName, generated);
    } catch (err) {
      throw LocalEngineKeyError(
        'Failed to persist the new Bryfo local master key to the OS keyring. '
        'Ensure your system keyring service is running and retry.',
        cause: err,
      );
    }
    await _writeMasterKeyMarker(marker);
    return generated;
  }

  static bool _isValidMasterKey(String value) {
    final match = _masterKeyFormat.firstMatch(value);
    if (match == null) return false;
    try {
      final decoded = base64Decode(match.group(1)!);
      return decoded.length == _masterKeyBytes;
    } catch (_) {
      return false;
    }
  }

  static String _generateMasterKey() {
    final rng = Random.secure();
    final bytes = List<int>.generate(_masterKeyBytes, (_) => rng.nextInt(256));
    return 'v1:${base64Encode(bytes)}';
  }

  static String _generateBootToken() {
    final rng = Random.secure();
    final bytes = List<int>.generate(_bootTokenBytes, (_) => rng.nextInt(256));
    return base64UrlEncode(bytes).replaceAll('=', '');
  }

  Future<void> _writeMasterKeyMarker(File marker) async {
    final meta = jsonEncode({
      'storageKey': _masterKeyStorageName,
      'format': 'v1:base64-256bit',
      'createdAt': DateTime.now().toUtc().toIso8601String(),
    });
    await marker.writeAsString(meta, flush: true);
    if (!Platform.isWindows) {
      await Process.run('chmod', ['600', marker.path]).catchError(
        (_) => ProcessResult(0, 0, '', ''),
      );
    }
  }

  Map<String, String> buildSanitizedEnvironment({
    required int port,
    required String dataDir,
    required String masterKey,
    required String bootToken,
  }) {
    final clean = <String, String>{};
    for (final key in _sanitizedEnvAllowlist) {
      final val = _env[key];
      if (val != null) {
        clean[key] = val;
      }
    }

    final normalizedDataDir = p.normalize(dataDir);
    final dbPath = p.join(normalizedDataDir, 'bryfo.db').replaceAll('\\', '/');
    final blobDir = p.join(normalizedDataDir, 'blobs');

    clean.addAll({
      'DEPLOYMENT_MODE': 'local',
      'APP_MODE': 'all',
      'LISTEN_ADDR': '127.0.0.1:$port',
      'APP_PUBLIC_URL': 'http://127.0.0.1:$port',
      'DATABASE_URL': 'sqlite://$dbPath',
      'BLOB_DIR': blobDir,
      'WEB_DIST_DIR': '',
      'AUTO_MIGRATE': 'true',
      'STORAGE_BACKEND': 'local',
      'CREDENTIALS_ENCRYPTION_KEYS': masterKey,
      'BRYFO_LOCAL_BOOT_TOKEN': bootToken,
      'BRYFO_WATCH_STDIN_EOF': '1',
    });
    return clean;
  }

  @override
  Future<LocalEngineSnapshot> start({int preferredPort = 18470}) async {
    if (_disposed) {
      throw StateError('DesktopSidecarEngine has been disposed');
    }
    if (_process != null && _status.isRunning) {
      return _status;
    }

    _restartTimer?.cancel();
    _restartTimer = null;
    _stopping = false;
    _lastPreferredPort = preferredPort;

    return _runSerialized(() => _startInternal(preferredPort: preferredPort));
  }

  Future<LocalEngineSnapshot> _startInternal({
    required int preferredPort,
  }) async {
    final dataDir = await resolveDataDir();
    await _openLogFile(dataDir);

    String binaryPath;
    try {
      binaryPath = resolveBinaryPath();
    } catch (err) {
      _appendLog('[desktop-engine] $err');
      final snap = LocalEngineSnapshot(
        state: LocalEngineState.error,
        dataDir: dataDir,
        error: err.toString(),
      );
      _emit(snap);
      rethrow;
    }

    _emit(LocalEngineSnapshot(
      state: LocalEngineState.starting,
      dataDir: dataDir,
      binaryPath: binaryPath,
    ));

    String masterKey;
    try {
      masterKey = await loadOrCreateMasterKey(dataDir);
    } catch (err) {
      _appendLog('[desktop-engine] Master key error: $err');
      _emit(LocalEngineSnapshot(
        state: LocalEngineState.error,
        dataDir: dataDir,
        binaryPath: binaryPath,
        error: err.toString(),
      ));
      rethrow;
    }

    File? acquiredLock;
    try {
      final port = await findAvailablePort(preferredPort: preferredPort);
      acquiredLock = await acquireLock(dataDir, port: port);
      _lockFile = acquiredLock;

      final bootToken = _generateBootToken();
      _bootToken = bootToken;
      _sessionCookieHeader = null;

      final childEnv = buildSanitizedEnvironment(
        port: port,
        dataDir: dataDir,
        masterKey: masterKey,
        bootToken: bootToken,
      );

      final url = 'http://127.0.0.1:$port';
      final mcpUrl = '$url/mcp';

      _appendLog(
        '[desktop-engine] Starting sidecar: $binaryPath on $url (dataDir=$dataDir)',
      );

      final proc = await Process.start(
        binaryPath,
        const <String>[],
        workingDirectory: dataDir,
        environment: childEnv,
        includeParentEnvironment: false,
      );
      _process = proc;

      _stdoutSub = proc.stdout
          .transform(const Utf8Decoder(allowMalformed: true))
          .transform(const LineSplitter())
          .listen((line) => _appendLog('[sidecar:out] $line'));
      _stderrSub = proc.stderr
          .transform(const Utf8Decoder(allowMalformed: true))
          .transform(const LineSplitter())
          .listen((line) => _appendLog('[sidecar:err] $line'));

      final exitedEarly = Completer<int>();
      unawaited(proc.exitCode.then((code) {
        if (!exitedEarly.isCompleted) exitedEarly.complete(code);
        _onProcessExit(proc, code);
      }));

      await _waitForReady(
        url: url,
        exitedEarly: exitedEarly.future,
        timeout: readyTimeout,
      );

      final runningSnap = LocalEngineSnapshot(
        state: LocalEngineState.running,
        port: port,
        url: url,
        mcpUrl: mcpUrl,
        dataDir: dataDir,
        binaryPath: binaryPath,
        paused: false,
      );
      _emit(runningSnap);
      return runningSnap;
    } catch (err) {
      _appendLog('[desktop-engine] Failed to start sidecar: $err');
      await _forceTerminateCurrentProcess();
      await releaseLock();
      _bootToken = null;
      _sessionCookieHeader = null;
      _emit(LocalEngineSnapshot(
        state: LocalEngineState.error,
        dataDir: dataDir,
        binaryPath: binaryPath,
        error: err.toString(),
      ));
      rethrow;
    }
  }

  void _onProcessExit(Process proc, int exitCode) {
    if (!identical(_process, proc)) return;
    _process = null;
    _stdoutSub?.cancel();
    _stderrSub?.cancel();
    _stdoutSub = null;
    _stderrSub = null;
    _sessionCookieHeader = null;

    _appendLog('[desktop-engine] Sidecar exited with code $exitCode');

    if (_stopping || _disposed) {
      return;
    }

    unawaited(releaseLock());

    final now = DateTime.now();
    _recentCrashTimes.removeWhere((t) => now.difference(t) > crashWindow);
    _recentCrashTimes.add(now);

    if (autoRestartOnCrash &&
        _recentCrashTimes.length <= crashBackoffDelays.length) {
      final delay = crashBackoffDelays[_recentCrashTimes.length - 1];
      _appendLog(
        '[desktop-engine] Scheduling auto-restart #${_recentCrashTimes.length} '
        'in ${delay.inSeconds}s',
      );
      _emit(_status.copyWith(
        state: LocalEngineState.starting,
        error: 'Sidecar exited unexpectedly (code $exitCode); restarting...',
      ));
      _restartTimer?.cancel();
      _restartTimer = Timer(delay, () {
        if (_stopping || _disposed) return;
        unawaited(
          _runSerialized(() => _startInternal(preferredPort: _lastPreferredPort))
              .catchError((Object err) {
            _appendLog('[desktop-engine] Auto-restart failed: $err');
            return _status;
          }),
        );
      });
    } else {
      _emit(_status.copyWith(
        state: LocalEngineState.error,
        port: null,
        url: null,
        mcpUrl: null,
        error: 'Sidecar exited unexpectedly (code $exitCode). '
            'Check logs/sidecar.log for details.',
      ));
    }
  }

  HttpClient _createLoopbackHttpClient(Duration timeout) {
    final client = HttpClient();
    client.findProxy = (_) => 'DIRECT';
    client.connectionTimeout = timeout;
    return client;
  }

  Future<void> _waitForReady({
    required String url,
    required Future<int> exitedEarly,
    required Duration timeout,
  }) async {
    final readyUri = Uri.parse('$url/readyz');
    final deadline = DateTime.now().add(timeout);
    int? earlyCode;
    unawaited(exitedEarly.then((c) => earlyCode = c));

    while (DateTime.now().isBefore(deadline)) {
      if (earlyCode != null) {
        throw StateError('Bryfo sidecar exited early with code $earlyCode');
      }

      final client = _createLoopbackHttpClient(const Duration(seconds: 2));
      try {
        final req = await client.getUrl(readyUri).timeout(const Duration(seconds: 2));
        final resp = await req.close().timeout(const Duration(seconds: 2));
        await resp.drain<void>();
        if (resp.statusCode == HttpStatus.ok) {
          return;
        }
      } catch (_) {
        // Not ready yet; retry until deadline.
      } finally {
        client.close(force: true);
      }

      await Future<void>.delayed(const Duration(milliseconds: 120));
    }

    throw TimeoutException(
      'Timed out after ${timeout.inSeconds}s waiting for $readyUri',
      timeout,
    );
  }

  @override
  Future<LocalBootstrapResult> bootstrapSessionCookie() async {
    final baseUrl = _status.url;
    final bootToken = _bootToken;
    if (baseUrl == null || bootToken == null || !_status.isRunning) {
      throw StateError('Local engine is not running; cannot bootstrap session cookie');
    }

    final uri = Uri.parse('$baseUrl/api/v1/auth/local/bootstrap');
    final client = _createLoopbackHttpClient(const Duration(seconds: 5));
    try {
      final payload = utf8.encode('{}');
      final req = await client.postUrl(uri).timeout(const Duration(seconds: 5));
      req.headers.set('X-Bryfo-Local-Boot', bootToken);
      req.headers.contentType = ContentType.json;
      req.contentLength = payload.length;
      req.add(payload);
      final resp = await req.close().timeout(const Duration(seconds: 5));
      final body = await utf8.decoder.bind(resp).join();

      if (resp.statusCode < 200 || resp.statusCode >= 300) {
        throw StateError(
          'Local session bootstrap failed with HTTP ${resp.statusCode}: $body',
        );
      }

      final setCookieHeaders = resp.headers[HttpHeaders.setCookieHeader] ?? const [];
      String? rawHeader;
      String? cookieValue;
      for (final header in setCookieHeaders) {
        final parsed = Cookie.fromSetCookieValue(header);
        if (parsed.name == 'bryfo_session') {
          rawHeader = header;
          cookieValue = parsed.value;
          break;
        }
      }
      if (cookieValue == null || rawHeader == null) {
        throw StateError(
          'Local session bootstrap succeeded but bryfo_session cookie was absent',
        );
      }

      _sessionCookieHeader = 'bryfo_session=$cookieValue';
      return LocalBootstrapResult(
        baseUrl: baseUrl,
        sessionCookieValue: cookieValue,
        rawSetCookieHeader: rawHeader,
      );
    } finally {
      client.close(force: true);
    }
  }

  @override
  Future<LocalEngineSnapshot> restart({int preferredPort = 18470}) async {
    await stop();
    return start(preferredPort: preferredPort);
  }

  @override
  Future<LocalEngineSnapshot> stop() async {
    _restartTimer?.cancel();
    _restartTimer = null;
    _stopping = true;
    _recentCrashTimes.clear();

    return _runSerialized(() async {
      final proc = _process;
      final baseUrl = _status.url;
      final bootToken = _bootToken;

      if (proc != null) {
        // Stage 1: graceful HTTP shutdown endpoint (1.5s budget)
        if (baseUrl != null && bootToken != null) {
          final client = _createLoopbackHttpClient(shutdownHttpTimeout);
          try {
            final uri = Uri.parse('$baseUrl/api/v1/auth/local/shutdown');
            final req = await client.postUrl(uri).timeout(shutdownHttpTimeout);
            req.headers.set('X-Bryfo-Local-Boot', bootToken);
            final resp = await req.close().timeout(shutdownHttpTimeout);
            await resp.drain<void>();
          } catch (_) {
            // Proceed to stdin EOF and signal escalation.
          } finally {
            client.close(force: true);
          }
        }

        // Stage 2: close stdin so BRYFO_WATCH_STDIN_EOF=1 triggers shutdown
        try {
          await proc.stdin.close();
        } catch (_) {
          // Process may have already exited.
        }

        var exited = await _waitForExit(proc, const Duration(milliseconds: 500));

        // Stage 3: SIGTERM (5s) -> SIGKILL
        if (!exited) {
          proc.kill(ProcessSignal.sigterm);
          exited = await _waitForExit(proc, shutdownGraceTimeout);
        }
        if (!exited) {
          _appendLog('[desktop-engine] Sidecar did not exit on SIGTERM; sending SIGKILL');
          proc.kill(ProcessSignal.sigkill);
          await _waitForExit(proc, const Duration(seconds: 2));
        }
      }

      _process = null;
      await _stdoutSub?.cancel();
      await _stderrSub?.cancel();
      _stdoutSub = null;
      _stderrSub = null;
      _bootToken = null;
      _sessionCookieHeader = null;

      await releaseLock();
      final stopped = LocalEngineSnapshot.stopped(
        dataDir: _resolvedDataDir,
        binaryPath: _status.binaryPath,
      );
      _emit(stopped);
      await _closeLogFile();
      return stopped;
    });
  }

  Future<void> _forceTerminateCurrentProcess() async {
    final proc = _process;
    _process = null;
    if (proc == null) return;
    try {
      await proc.stdin.close();
    } catch (_) {}
    proc.kill(ProcessSignal.sigterm);
    final exited = await _waitForExit(proc, const Duration(seconds: 2));
    if (!exited) {
      proc.kill(ProcessSignal.sigkill);
      await _waitForExit(proc, const Duration(seconds: 1));
    }
    await _stdoutSub?.cancel();
    await _stderrSub?.cancel();
    _stdoutSub = null;
    _stderrSub = null;
  }

  Future<bool> _waitForExit(Process proc, Duration timeout) async {
    try {
      await proc.exitCode.timeout(timeout);
      return true;
    } on TimeoutException {
      return false;
    }
  }

  @override
  Future<void> pause() async {
    if (!_status.isRunning || _status.paused) return;
    _emit(_status.copyWith(state: LocalEngineState.paused, paused: true));
  }

  @override
  Future<void> resume() async {
    if (!_status.isRunning || !_status.paused) return;
    _emit(_status.copyWith(state: LocalEngineState.running, paused: false));
  }

  @override
  Future<void> trimMemory() async {
    // Desktop Go runtime manages its own heap; flush buffered logs on hibernation.
    try {
      await _logSink?.flush();
    } catch (_) {}
  }

  @override
  Future<int> syncNow() async {
    final baseUrl = _status.url;
    final cookie = _sessionCookieHeader;
    if (baseUrl == null || cookie == null || !_status.isRunning) {
      return 0;
    }
    final client = _createLoopbackHttpClient(const Duration(seconds: 15));
    try {
      final uri = Uri.parse('$baseUrl/api/v1/mail/sync');
      final payload = utf8.encode('{}');
      final req = await client.postUrl(uri).timeout(const Duration(seconds: 15));
      req.headers.set(HttpHeaders.cookieHeader, cookie);
      req.headers.contentType = ContentType.json;
      req.contentLength = payload.length;
      req.add(payload);
      final resp = await req.close().timeout(const Duration(seconds: 15));
      final body = await utf8.decoder.bind(resp).join();
      if (resp.statusCode >= 200 && resp.statusCode < 300) {
        final decoded = jsonDecode(body);
        if (decoded is Map<String, dynamic>) {
          final count = decoded['synced'] ?? decoded['count'] ?? 0;
          if (count is num) return count.toInt();
        }
      }
      return 0;
    } catch (_) {
      return 0;
    } finally {
      client.close(force: true);
    }
  }

  @override
  Future<List<String>> getRecentLogs() async => List<String>.unmodifiable(_logRing);

  @override
  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    await stop();
    await _closeLogFile();
    await _statusController.close();
  }

  Future<T> _runSerialized<T>(Future<T> Function() fn) async {
    while (_activeLifecycleOp != null) {
      await _activeLifecycleOp;
    }
    final completer = Completer<void>();
    _activeLifecycleOp = completer.future;
    try {
      return await fn();
    } finally {
      _activeLifecycleOp = null;
      completer.complete();
    }
  }

  Future<void> _openLogFile(String dataDir) async {
    await _closeLogFile();
    final logsDir = Directory(p.join(dataDir, 'logs'));
    await logsDir.create(recursive: true);
    final file = File(p.join(logsDir.path, _logFileName));
    _logFile = file;
    _currentLogBytes = await file.exists() ? await file.length() : 0;
    if (_currentLogBytes >= maxLogBytes) {
      await _rotateLogFile();
    }
    _logSink = file.openWrite(mode: FileMode.append);
  }

  Future<void> _closeLogFile() async {
    final sink = _logSink;
    _logSink = null;
    if (sink != null) {
      await sink.flush().catchError((_) {});
      await sink.close().catchError((_) {});
    }
  }

  Future<void> _rotateLogFile() async {
    final file = _logFile;
    if (file == null) return;
    await _closeLogFile();
    final backup = File('${file.path}.1');
    if (await backup.exists()) {
      await backup.delete().catchError((_) => backup);
    }
    if (await file.exists()) {
      await file.rename(backup.path).catchError((_) => file);
    }
    _currentLogBytes = 0;
    _logSink = file.openWrite(mode: FileMode.write);
  }

  void _appendLog(String rawLine) {
    final stamped = '${DateTime.now().toUtc().toIso8601String()} $rawLine';
    if (_logRing.length >= logRingCapacity) {
      _logRing.removeFirst();
    }
    _logRing.addLast(stamped);

    final sink = _logSink;
    if (sink != null) {
      final lineBytes = utf8.encode('$stamped\n').length;
      if (_currentLogBytes + lineBytes > maxLogBytes) {
        unawaited(_rotateLogFile().then((_) {
          _logSink?.writeln(stamped);
          _currentLogBytes += lineBytes;
        }));
      } else {
        sink.writeln(stamped);
        _currentLogBytes += lineBytes;
      }
    }
  }

  static int? _parseLockPid(String raw) {
    final trimmed = raw.trim();
    if (trimmed.isEmpty) return null;
    final direct = int.tryParse(trimmed);
    if (direct != null && direct > 0) return direct;
    try {
      final decoded = jsonDecode(trimmed);
      if (decoded is Map<String, dynamic>) {
        final pidVal = decoded['pid'];
        if (pidVal is num && pidVal.toInt() > 0) {
          return pidVal.toInt();
        }
      }
    } catch (_) {}
    return null;
  }

  static Future<bool> _defaultIsPidAlive(int targetPid) async {
    if (targetPid <= 0) return false;
    if (targetPid == pid) return true;
    try {
      if (Platform.isWindows) {
        final res = await Process.run(
          'tasklist',
          ['/FI', 'PID eq $targetPid', '/NH'],
          runInShell: false,
        );
        if (res.exitCode != 0) return false;
        final out = res.stdout.toString();
        return out.contains('$targetPid');
      } else {
        final res = await Process.run(
          'kill',
          ['-0', '$targetPid'],
          runInShell: false,
        );
        return res.exitCode == 0;
      }
    } catch (_) {
      return false;
    }
  }
}
