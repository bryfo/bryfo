import 'dart:async';
import 'dart:convert';
import 'dart:math';
import 'dart:typed_data';

import 'package:dio/dio.dart';

import '../models/ai_models.dart';
import 'api_error.dart';

enum SSEConnectionState {
  disconnected,
  connecting,
  connected,
  reconnecting,
  paused,
}

/// Incremental line-buffered Server-Sent Events parser compliant with the
/// W3C EventSource wire format (`event:`, `data:`, `id:`, `retry:`, comments).
///
/// Correctly handles arbitrary TCP chunk splits, CRLF/LF/CR endings, and
/// multi-line `data:` blocks.
class SseLineParser {
  final StringBuffer _lineBuffer = StringBuffer();
  String _currentEvent = 'message';
  String? _currentId;
  final List<String> _dataLines = [];
  bool _sawCarriageReturn = false;

  /// Last parsed `id:` value across events (used for `Last-Event-ID`).
  String? lastEventId;

  /// Feeds raw decoded text chunk and returns any completed [SSEEvent]s.
  List<SSEEvent> addChunk(String chunk) {
    final events = <SSEEvent>[];
    for (var i = 0; i < chunk.length; i++) {
      final code = chunk.codeUnitAt(i);
      if (_sawCarriageReturn) {
        _sawCarriageReturn = false;
        if (code == 0x0A) {
          // Swallow LF that completes a CRLF pair.
          continue;
        }
      }
      if (code == 0x0D) {
        _sawCarriageReturn = true;
        final ev = _processLine(_lineBuffer.toString());
        _lineBuffer.clear();
        if (ev != null) events.add(ev);
      } else if (code == 0x0A) {
        final ev = _processLine(_lineBuffer.toString());
        _lineBuffer.clear();
        if (ev != null) events.add(ev);
      } else {
        _lineBuffer.writeCharCode(code);
      }
    }
    return events;
  }

  /// Flushes any trailing buffered event at EOF.
  List<SSEEvent> flush() {
    final events = <SSEEvent>[];
    if (_lineBuffer.isNotEmpty) {
      final ev = _processLine(_lineBuffer.toString());
      _lineBuffer.clear();
      if (ev != null) events.add(ev);
    }
    final trailing = _dispatch();
    if (trailing != null) events.add(trailing);
    return events;
  }

  SSEEvent? _processLine(String line) {
    if (line.isEmpty) {
      return _dispatch();
    }
    if (line.startsWith(':')) {
      // Comment / keepalive line.
      return null;
    }
    final colonIdx = line.indexOf(':');
    String field;
    String value;
    if (colonIdx < 0) {
      field = line;
      value = '';
    } else {
      field = line.substring(0, colonIdx);
      value = line.substring(colonIdx + 1);
      if (value.startsWith(' ')) {
        value = value.substring(1);
      }
    }

    switch (field) {
      case 'event':
        _currentEvent = value.isEmpty ? 'message' : value;
      case 'data':
        _dataLines.add(value);
      case 'id':
        if (!value.contains('\u0000')) {
          _currentId = value;
          lastEventId = value;
        }
      default:
        break;
    }
    return null;
  }

  SSEEvent? _dispatch() {
    if (_dataLines.isEmpty && _currentEvent == 'message' && _currentId == null) {
      return null;
    }
    final event = _dataLines.isEmpty
        ? null
        : SSEEvent(
            event: _currentEvent,
            data: _dataLines.join('\n'),
            id: _currentId,
          );
    _currentEvent = 'message';
    _currentId = null;
    _dataLines.clear();
    return event;
  }
}

/// Pure Dart streaming SSE client backed by [Dio] (`ResponseType.stream`).
///
/// Supports:
/// - `GET /api/v1/events` with `Last-Event-ID` & exponential backoff (1s..30s)
/// - `pause()` / `resume()` for desktop tray hibernation & mobile backgrounding
/// - `POST /api/v1/ai/conversations/{id}/messages` streaming chat helper
class BryfoSseClient {
  BryfoSseClient(this._dio);

  static const Duration minBackoff = Duration(seconds: 1);
  static const Duration maxBackoff = Duration(seconds: 30);

  final Dio _dio;
  final StreamController<SSEEvent> _eventController =
      StreamController<SSEEvent>.broadcast();
  final StreamController<SSEConnectionState> _statusController =
      StreamController<SSEConnectionState>.broadcast();

  CancelToken? _cancelToken;
  Timer? _reconnectTimer;
  String? _lastEventId;
  int _attempt = 0;
  bool _running = false;
  bool _paused = false;
  bool _disposed = false;
  SSEConnectionState _state = SSEConnectionState.disconnected;

  Stream<SSEEvent> get events => _eventController.stream;
  Stream<SSEConnectionState> get statusStream => _statusController.stream;
  SSEConnectionState get status => _state;
  String? get lastEventId => _lastEventId;

  void _setState(SSEConnectionState next) {
    if (_state == next || _disposed) return;
    _state = next;
    if (!_statusController.isClosed) {
      _statusController.add(next);
    }
  }

  /// Computes bounded exponential backoff delay (1s, 2s, 4s, ..., capped at 30s).
  static Duration computeBackoff(int attempt) {
    final factor = pow(2, attempt.clamp(0, 5)).toInt();
    final seconds = min(maxBackoff.inSeconds, max(minBackoff.inSeconds, factor));
    return Duration(seconds: seconds);
  }

  /// Starts listening to `/events` with automatic reconnect.
  void connect({String path = '/events'}) {
    if (_disposed || (_running && !_paused)) return;
    _running = true;
    _paused = false;
    unawaited(_openLoop(path));
  }

  /// Pauses the persistent event stream (e.g. tray hibernate / app background).
  void pause() {
    if (!_running || _paused) return;
    _paused = true;
    _reconnectTimer?.cancel();
    _reconnectTimer = null;
    _cancelToken?.cancel('paused');
    _cancelToken = null;
    _setState(SSEConnectionState.paused);
  }

  /// Resumes the persistent event stream from the last received event ID.
  void resume({String path = '/events'}) {
    if (_disposed) return;
    if (!_running) {
      connect(path: path);
      return;
    }
    if (!_paused) return;
    _paused = false;
    unawaited(_openLoop(path));
  }

  Future<void> _openLoop(String path) async {
    while (_running && !_paused && !_disposed) {
      final token = CancelToken();
      _cancelToken = token;
      _setState(
        _attempt == 0
            ? SSEConnectionState.connecting
            : SSEConnectionState.reconnecting,
      );

      try {
        final headers = <String, dynamic>{
          'Accept': 'text/event-stream',
          'Cache-Control': 'no-cache',
          if (_lastEventId != null && _lastEventId!.isNotEmpty)
            'Last-Event-ID': _lastEventId!,
        };

        final response = await _dio.get<ResponseBody>(
          path,
          cancelToken: token,
          options: Options(
            responseType: ResponseType.stream,
            headers: headers,
            receiveTimeout: const Duration(hours: 24),
          ),
        );

        final body = response.data;
        if (body == null) {
          throw const BryfoApiException(
            statusCode: 0,
            code: 'EMPTY_STREAM',
            message: 'SSE response body is empty',
          );
        }

        _attempt = 0;
        _setState(SSEConnectionState.connected);

        final parser = SseLineParser();
        parser.lastEventId = _lastEventId;

        final decoder = const Utf8Decoder(allowMalformed: true);
        await for (final chunk in body.stream) {
          if (_disposed || _paused || !_running) break;
          final text = decoder.convert(chunk);
          final parsed = parser.addChunk(text);
          _lastEventId = parser.lastEventId;
          for (final ev in parsed) {
            if (!_eventController.isClosed) {
              _eventController.add(ev);
            }
          }
        }
        final trailing = parser.flush();
        _lastEventId = parser.lastEventId;
        for (final ev in trailing) {
          if (!_eventController.isClosed) {
            _eventController.add(ev);
          }
        }
      } on DioException catch (err) {
        if (CancelToken.isCancel(err) || _paused || !_running || _disposed) {
          break;
        }
        final apiErr = BryfoApiException.fromDioException(err);
        if (apiErr.isUnauthorized) {
          // Stop reconnecting on expired session.
          _running = false;
          _setState(SSEConnectionState.disconnected);
          break;
        }
      } catch (_) {
        if (_paused || !_running || _disposed) break;
      }

      if (!_running || _paused || _disposed) break;

      _setState(SSEConnectionState.reconnecting);
      final delay = computeBackoff(_attempt++);
      final completer = Completer<void>();
      _reconnectTimer = Timer(delay, () {
        if (!completer.isCompleted) completer.complete();
      });
      await completer.future;
    }

    if (!_paused && !_disposed && !_running) {
      _setState(SSEConnectionState.disconnected);
    }
  }

  /// Streams an AI conversation message from
  /// `POST /api/v1/ai/conversations/{convId}/messages`.
  Stream<AIChatStreamChunk> streamAIChat({
    required String conversationId,
    required String content,
    String? contextThreadId,
    CancelToken? cancelToken,
  }) async* {
    Response<ResponseBody> response;
    try {
      response = await _dio.post<ResponseBody>(
        '/ai/conversations/${Uri.encodeComponent(conversationId)}/messages',
        cancelToken: cancelToken,
        data: {
          'content': content,
          if (contextThreadId != null && contextThreadId.isNotEmpty)
            'context_thread_id': contextThreadId,
        },
        options: Options(
          responseType: ResponseType.stream,
          headers: const {
            'Accept': 'text/event-stream',
            'Cache-Control': 'no-cache',
          },
          receiveTimeout: const Duration(minutes: 5),
        ),
      );
    } on DioException catch (err) {
      throw BryfoApiException.fromDioException(err);
    }

    final body = response.data;
    if (body == null) return;

    final parser = SseLineParser();
    final decoder = const Utf8Decoder(allowMalformed: true);
    await for (final Uint8List chunk in body.stream) {
      final text = decoder.convert(chunk);
      for (final ev in parser.addChunk(text)) {
        yield _toChatChunk(ev);
      }
    }
    for (final ev in parser.flush()) {
      yield _toChatChunk(ev);
    }
  }

  AIChatStreamChunk _toChatChunk(SSEEvent ev) {
    Map<String, dynamic> payload;
    try {
      final decoded = jsonDecode(ev.data);
      payload = decoded is Map<String, dynamic>
          ? decoded
          : <String, dynamic>{'raw': ev.data};
    } catch (_) {
      payload = <String, dynamic>{'raw': ev.data};
    }
    final delta = payload['delta'] as String? ??
        payload['content'] as String? ??
        payload['text'] as String?;
    final err = ev.event == 'error'
        ? (payload['error'] as String? ?? payload['message'] as String? ?? ev.data)
        : null;
    final done = ev.event == 'done' || ev.data == '[DONE]';
    return AIChatStreamChunk(
      event: ev.event,
      data: payload,
      delta: delta,
      error: err,
      done: done,
    );
  }

  void disconnect() {
    _running = false;
    _paused = false;
    _reconnectTimer?.cancel();
    _reconnectTimer = null;
    _cancelToken?.cancel('disconnect');
    _cancelToken = null;
    _setState(SSEConnectionState.disconnected);
  }

  void dispose() {
    _disposed = true;
    disconnect();
    unawaited(_eventController.close());
    unawaited(_statusController.close());
  }
}
