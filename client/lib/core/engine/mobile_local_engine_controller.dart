import 'dart:async';

import 'local_engine_interface.dart';
import 'mobile_engine_bridge.dart';

/// Adapts [MobileEngineBridge] (Android `mobilecore.aar` / iOS `xcframework`)
/// to the unified [LocalEngineController] interface shared with Desktop.
class MobileLocalEngineController implements LocalEngineController {
  MobileLocalEngineController({
    MobileEngineBridge? bridge,
    this.dataDir,
  }) : _bridge = bridge ?? MobileEngineBridge() {
    _eventsSub = _bridge.eventsStream.listen(
      _handleEngineEvent,
      onError: (_) {},
    );
  }

  final MobileEngineBridge _bridge;
  final String? dataDir;
  final StreamController<LocalEngineSnapshot> _statusController =
      StreamController<LocalEngineSnapshot>.broadcast();
  StreamSubscription<MobileEngineEvent>? _eventsSub;

  LocalEngineSnapshot _current = const LocalEngineSnapshot(
    state: LocalEngineState.stopped,
  );

  @override
  LocalEngineSnapshot get currentStatus => _current;

  @override
  Stream<LocalEngineSnapshot> get statusStream => _statusController.stream;

  @override
  bool get isRunning =>
      _current.state == LocalEngineState.running && !_current.paused;

  /// Raw domain event stream from the native `mobilecore` engine
  /// (`mail.new`, `mail.otp`, `app.target_url`, etc.).
  Stream<MobileEngineEvent> get rawEvents => _bridge.eventsStream;

  void _emit(LocalEngineSnapshot next) {
    _current = next;
    if (!_statusController.isClosed) {
      _statusController.add(next);
    }
  }

  LocalEngineSnapshot _mapStatus(MobileEngineStatusData data) {
    final parsedState = switch (data.state.toLowerCase()) {
      'running' =>
        data.paused ? LocalEngineState.paused : LocalEngineState.running,
      'starting' => LocalEngineState.starting,
      'paused' => LocalEngineState.paused,
      'error' => LocalEngineState.error,
      _ => LocalEngineState.stopped,
    };
    final normalizedUrl = data.url?.trim().replaceFirst(RegExp(r'/+$'), '');
    return LocalEngineSnapshot(
      state: parsedState,
      port: data.port,
      url: (normalizedUrl != null && normalizedUrl.isNotEmpty)
          ? normalizedUrl
          : null,
      mcpUrl: (normalizedUrl != null && normalizedUrl.isNotEmpty)
          ? '$normalizedUrl/mcp'
          : null,
      dataDir: dataDir,
      error: data.error,
      paused: data.paused,
    );
  }

  void _handleEngineEvent(MobileEngineEvent evt) {
    if (evt.kind == 'engine.status') {
      final map = evt.tryParsePayloadMap();
      if (map != null) {
        _emit(_mapStatus(MobileEngineStatusData.fromMap(map)));
      }
    } else if (evt.kind == 'engine.paused') {
      _emit(_current.copyWith(state: LocalEngineState.paused, paused: true));
    } else if (evt.kind == 'engine.resumed') {
      _emit(_current.copyWith(state: LocalEngineState.running, paused: false));
    } else if (evt.kind == 'engine.error') {
      final map = evt.tryParsePayloadMap();
      final msg = map?['error']?.toString() ?? evt.payload;
      _emit(
        _current.copyWith(
          state: LocalEngineState.error,
          error: msg,
          paused: false,
        ),
      );
    }
  }

  @override
  Future<LocalEngineSnapshot> start({int preferredPort = 18470}) async {
    _emit(
      _current.copyWith(
        state: LocalEngineState.starting,
        port: preferredPort,
        error: null,
      ),
    );
    try {
      final status = await _bridge.start(preferredPort: preferredPort);
      final snap = _mapStatus(status);
      _emit(snap);
      return snap;
    } catch (err) {
      final snap = LocalEngineSnapshot(
        state: LocalEngineState.error,
        dataDir: dataDir,
        error: err.toString(),
      );
      _emit(snap);
      rethrow;
    }
  }

  @override
  Future<LocalEngineSnapshot> restart({int preferredPort = 18470}) async {
    _emit(
      _current.copyWith(
        state: LocalEngineState.starting,
        port: preferredPort,
        error: null,
      ),
    );
    try {
      final status = await _bridge.restart(preferredPort: preferredPort);
      final snap = _mapStatus(status);
      _emit(snap);
      return snap;
    } catch (err) {
      final snap = LocalEngineSnapshot(
        state: LocalEngineState.error,
        dataDir: dataDir,
        error: err.toString(),
      );
      _emit(snap);
      rethrow;
    }
  }

  @override
  Future<LocalEngineSnapshot> stop() async {
    final status = await _bridge.stop();
    final snap = _mapStatus(status);
    _emit(snap);
    return snap;
  }

  @override
  Future<void> pause() async {
    final status = await _bridge.pause();
    _emit(_mapStatus(status));
  }

  @override
  Future<void> resume() async {
    final status = await _bridge.resume();
    _emit(_mapStatus(status));
  }

  @override
  Future<void> trimMemory() => _bridge.trimMemory();

  @override
  Future<int> syncNow() => _bridge.syncNow();

  @override
  Future<LocalBootstrapResult> bootstrapSessionCookie() async {
    final data = await _bridge.bootstrapSessionCookie();
    final value = data.cookieValue.isNotEmpty
        ? data.cookieValue
        : _extractSessionValue(data.setCookie);
    return LocalBootstrapResult(
      baseUrl: data.baseUrl,
      sessionCookieValue: value,
      rawSetCookieHeader: data.setCookie,
    );
  }

  String _extractSessionValue(String setCookie) {
    final first = setCookie.split(';').first.trim();
    final eq = first.indexOf('=');
    if (eq > 0 && first.substring(0, eq).trim() == 'bryfo_session') {
      return first.substring(eq + 1).trim();
    }
    return '';
  }

  @override
  Future<List<String>> getRecentLogs() => _bridge.getRecentLogs();

  @override
  Future<void> dispose() async {
    await _eventsSub?.cancel();
    _eventsSub = null;
    await _statusController.close();
  }
}
