import 'dart:async';

/// Lifecycle states shared by both desktop sidecar and mobile in-process engines.
enum LocalEngineState {
  stopped,
  starting,
  running,
  paused,
  error,
}

/// Immutable snapshot describing the current state of the local Bryfo engine.
class LocalEngineSnapshot {
  const LocalEngineSnapshot({
    required this.state,
    this.port,
    this.url,
    this.mcpUrl,
    this.dataDir,
    this.binaryPath,
    this.error,
    this.paused = false,
  });

  const LocalEngineSnapshot.stopped({
    this.dataDir,
    this.binaryPath,
  })  : state = LocalEngineState.stopped,
        port = null,
        url = null,
        mcpUrl = null,
        error = null,
        paused = false;

  final LocalEngineState state;
  final int? port;
  final String? url;
  final String? mcpUrl;
  final String? dataDir;
  final String? binaryPath;
  final String? error;
  final bool paused;

  bool get isRunning =>
      state == LocalEngineState.running || state == LocalEngineState.paused;

  static const Object _unset = Object();

  LocalEngineSnapshot copyWith({
    LocalEngineState? state,
    Object? port = _unset,
    Object? url = _unset,
    Object? mcpUrl = _unset,
    Object? dataDir = _unset,
    Object? binaryPath = _unset,
    Object? error = _unset,
    bool? paused,
  }) {
    return LocalEngineSnapshot(
      state: state ?? this.state,
      port: identical(port, _unset) ? this.port : port as int?,
      url: identical(url, _unset) ? this.url : url as String?,
      mcpUrl: identical(mcpUrl, _unset) ? this.mcpUrl : mcpUrl as String?,
      dataDir: identical(dataDir, _unset) ? this.dataDir : dataDir as String?,
      binaryPath: identical(binaryPath, _unset)
          ? this.binaryPath
          : binaryPath as String?,
      error: identical(error, _unset) ? this.error : error as String?,
      paused: paused ?? this.paused,
    );
  }

  @override
  bool operator ==(Object other) {
    if (identical(this, other)) return true;
    return other is LocalEngineSnapshot &&
        other.state == state &&
        other.port == port &&
        other.url == url &&
        other.mcpUrl == mcpUrl &&
        other.dataDir == dataDir &&
        other.binaryPath == binaryPath &&
        other.error == error &&
        other.paused == paused;
  }

  @override
  int get hashCode => Object.hash(
        state,
        port,
        url,
        mcpUrl,
        dataDir,
        binaryPath,
        error,
        paused,
      );

  @override
  String toString() =>
      'LocalEngineSnapshot(state: $state, port: $port, url: $url, '
      'paused: $paused, error: $error)';
}

/// Result of exchanging the loopback boot token for an authenticated session cookie.
class LocalBootstrapResult {
  const LocalBootstrapResult({
    required this.baseUrl,
    required this.sessionCookieValue,
    required this.rawSetCookieHeader,
  });

  final String baseUrl;
  final String sessionCookieValue;
  final String rawSetCookieHeader;

  @override
  String toString() =>
      'LocalBootstrapResult(baseUrl: $baseUrl, sessionCookieLen: ${sessionCookieValue.length})';
}

/// Shared contract implemented by both desktop Go sidecar and mobile AAR engines.
abstract class LocalEngineController {
  LocalEngineSnapshot get currentStatus;

  Stream<LocalEngineSnapshot> get statusStream;

  bool get isRunning;

  Future<LocalEngineSnapshot> start({int preferredPort = 18470});

  Future<LocalEngineSnapshot> restart({int preferredPort = 18470});

  Future<LocalEngineSnapshot> stop();

  Future<void> pause();

  Future<void> resume();

  Future<void> trimMemory();

  Future<int> syncNow();

  Future<LocalBootstrapResult> bootstrapSessionCookie();

  Future<List<String>> getRecentLogs();

  Future<void> dispose();
}
