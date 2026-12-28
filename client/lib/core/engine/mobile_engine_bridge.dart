import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';

/// Snapshot of the embedded Go/SQLite `mobilecore` engine status returned by
/// native Android/iOS platform channels.
class MobileEngineStatusData {
  const MobileEngineStatusData({
    required this.state,
    required this.port,
    this.url,
    this.error,
    this.paused = false,
    this.running = false,
  });

  final String state;
  final int port;
  final String? url;
  final String? error;
  final bool paused;
  final bool running;

  factory MobileEngineStatusData.fromMap(Map<Object?, Object?> map) {
    final state = (map['state'] as String?) ?? 'stopped';
    final rawPort = map['port'];
    final port = rawPort is int
        ? rawPort
        : (rawPort is num ? rawPort.toInt() : 0);
    final url = map['url'] as String?;
    final error = map['error'] as String?;
    final paused = map['paused'] as bool? ?? false;
    final running = map['running'] as bool? ?? (state == 'running' && !paused);
    return MobileEngineStatusData(
      state: state,
      port: port,
      url: url,
      error: error,
      paused: paused,
      running: running,
    );
  }

  Map<String, Object?> toMap() => <String, Object?>{
    'state': state,
    'port': port,
    'url': url,
    'error': error,
    'paused': paused,
    'running': running,
  };
}

/// Result of exchanging the loopback-only boot token for an `HttpOnly`
/// `bryfo_session` cookie.
class MobileBootstrapData {
  const MobileBootstrapData({
    required this.baseUrl,
    required this.setCookie,
    required this.cookieValue,
  });

  final String baseUrl;
  final String setCookie;
  final String cookieValue;

  factory MobileBootstrapData.fromMap(Map<Object?, Object?> map) {
    final baseUrl = map['baseUrl'] as String? ?? '';
    final setCookie = map['setCookie'] as String? ?? '';
    final cookieValue = map['cookieValue'] as String? ?? '';
    if (baseUrl.isEmpty || setCookie.isEmpty) {
      throw const FormatException(
        'Invalid bootstrapSessionCookie response: missing baseUrl or setCookie',
      );
    }
    return MobileBootstrapData(
      baseUrl: baseUrl,
      setCookie: setCookie,
      cookieValue: cookieValue,
    );
  }
}

/// Structured event streamed from `dev.bryfo.mobile/engine_events`.
class MobileEngineEvent {
  const MobileEngineEvent({required this.kind, required this.payload});

  final String kind;
  final String payload;

  factory MobileEngineEvent.fromDynamic(Object? raw) {
    if (raw is Map<Object?, Object?>) {
      final kind = raw['kind'] as String? ?? '';
      final payload = raw['payload'] as String? ?? '{}';
      return MobileEngineEvent(kind: kind, payload: payload);
    }
    throw FormatException('Unexpected engine event payload: $raw');
  }

  /// Decodes [payload] as a JSON object map, returning `null` if invalid.
  Map<String, dynamic>? tryParsePayloadMap() {
    try {
      final decoded = jsonDecode(payload);
      if (decoded is Map<String, dynamic>) {
        return decoded;
      }
      return null;
    } on FormatException {
      return null;
    }
  }
}

/// Dart bridge to the native Android/iOS embedded `mobilecore` engine host.
class MobileEngineBridge {
  MobileEngineBridge({
    MethodChannel? methodChannel,
    EventChannel? eventChannel,
  }) : _methodChannel = methodChannel ?? const MethodChannel(defaultMethodChannelName),
       _eventChannel = eventChannel ?? const EventChannel(defaultEventChannelName);

  static const String defaultMethodChannelName = 'dev.bryfo.mobile/local_engine';
  static const String defaultEventChannelName = 'dev.bryfo.mobile/engine_events';
  static const int defaultPreferredPort = 18470;

  final MethodChannel _methodChannel;
  final EventChannel _eventChannel;
  Stream<MobileEngineEvent>? _eventsStream;

  /// Broadcast stream of domain and lifecycle events emitted by `mobilecore`
  /// (`mail.new`, `mail.otp`, `engine.status`, `engine.paused`, `engine.resumed`,
  /// `app.target_url`, etc.).
  Stream<MobileEngineEvent> get eventsStream => _eventsStream ??= _eventChannel
      .receiveBroadcastStream()
      .map(MobileEngineEvent.fromDynamic)
      .asBroadcastStream();

  Future<MobileEngineStatusData> start({
    int preferredPort = defaultPreferredPort,
  }) async {
    final result = await _methodChannel.invokeMapMethod<Object?, Object?>(
      'start',
      <String, Object?>{'preferredPort': preferredPort},
    );
    return _requireStatus(result, 'start');
  }

  Future<MobileEngineStatusData> restart({
    int preferredPort = defaultPreferredPort,
  }) async {
    final result = await _methodChannel.invokeMapMethod<Object?, Object?>(
      'restart',
      <String, Object?>{'preferredPort': preferredPort},
    );
    return _requireStatus(result, 'restart');
  }

  Future<MobileEngineStatusData> stop() async {
    final result = await _methodChannel.invokeMapMethod<Object?, Object?>('stop');
    return _requireStatus(result, 'stop');
  }

  Future<MobileEngineStatusData> pause() async {
    final result = await _methodChannel.invokeMapMethod<Object?, Object?>('pause');
    return _requireStatus(result, 'pause');
  }

  Future<MobileEngineStatusData> resume() async {
    final result = await _methodChannel.invokeMapMethod<Object?, Object?>('resume');
    return _requireStatus(result, 'resume');
  }

  Future<void> trimMemory() => _methodChannel.invokeMethod<void>('trimMemory');

  Future<int> syncNow() async {
    final synced = await _methodChannel.invokeMethod<int>('syncNow');
    return synced ?? 0;
  }

  Future<MobileEngineStatusData> getStatus() async {
    final result = await _methodChannel.invokeMapMethod<Object?, Object?>(
      'getStatus',
    );
    return _requireStatus(result, 'getStatus');
  }

  Future<MobileBootstrapData> bootstrapSessionCookie() async {
    final result = await _methodChannel.invokeMapMethod<Object?, Object?>(
      'bootstrapSessionCookie',
    );
    if (result == null) {
      throw const FormatException('bootstrapSessionCookie returned null');
    }
    return MobileBootstrapData.fromMap(result);
  }

  Future<List<String>> getRecentLogs() async {
    final logs = await _methodChannel.invokeListMethod<String>('getRecentLogs');
    return logs ?? const <String>[];
  }

  MobileEngineStatusData _requireStatus(
    Map<Object?, Object?>? result,
    String method,
  ) {
    if (result == null) {
      throw FormatException('$method returned null status map');
    }
    return MobileEngineStatusData.fromMap(result);
  }
}

/// Dart bridge to native Android WorkManager sync and local notifications
/// (with iOS `UNUserNotificationCenter` counterparts).
class MobileBackgroundBridge {
  MobileBackgroundBridge({MethodChannel? methodChannel})
    : _methodChannel =
          methodChannel ?? const MethodChannel(defaultMethodChannelName);

  static const String defaultMethodChannelName = 'dev.bryfo.mobile/background';

  final MethodChannel _methodChannel;

  Future<void> scheduleSync({
    required int intervalMinutes,
    bool wifiOnly = true,
  }) {
    return _methodChannel.invokeMethod<void>(
      'scheduleSync',
      <String, Object?>{
        'intervalMinutes': intervalMinutes,
        'wifiOnly': wifiOnly,
      },
    );
  }

  Future<void> cancelSync() => _methodChannel.invokeMethod<void>('cancelSync');

  Future<bool> requestNotificationPermission() async {
    final granted = await _methodChannel.invokeMethod<bool>(
      'requestNotificationPermission',
    );
    return granted ?? false;
  }

  Future<void> showNotification({
    required String title,
    required String body,
    String? url,
    String? otpCode,
  }) {
    return _methodChannel.invokeMethod<void>(
      'showNotification',
      <String, Object?>{
        'title': title,
        'body': body,
        'url': ?url,
        'otpCode': ?otpCode,
      },
    );
  }

  Future<String?> getInitialTargetUrl() =>
      _methodChannel.invokeMethod<String>('getInitialTargetUrl');
}
