import 'dart:io';

import 'package:bryfo_client/core/network/api_error.dart';
import 'package:bryfo_client/core/network/bryfo_http_client.dart';
import 'package:bryfo_client/core/network/bryfo_sse_client.dart';
import 'package:bryfo_client/core/network/persistent_cookie_store.dart';
import 'package:bryfo_client/core/network/server_discovery.dart';
import 'package:bryfo_client/core/network/step_up_manager.dart';
import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  group('BryfoApiException', () {
    test('parses structured backend error envelope', () {
      final err = BryfoApiException.fromResponse(403, {
        'code': 'STEP_UP_REQUIRED',
        'error': 'security re-verification required',
        'details': {'ttl': 600},
      });
      expect(err.statusCode, 403);
      expect(err.code, 'STEP_UP_REQUIRED');
      expect(err.message, 'security re-verification required');
      expect(err.details?['ttl'], 600);
      expect(err.isStepUpRequired, true);
      expect(err.isUnauthorized, false);
    });

    test('identifies PASSKEY_NOT_FOUND and INSUFFICIENT_CREDITS', () {
      final passkey = BryfoApiException.fromResponse(404, {
        'code': 'PASSKEY_NOT_FOUND',
        'error': 'not found',
      });
      expect(passkey.isPasskeyNotFound, true);

      final billing = BryfoApiException.fromResponse(402, {
        'code': 'INSUFFICIENT_CREDITS',
        'error': 'insufficient credits',
      });
      expect(billing.isInsufficientCredits, true);
    });

    test('maps Dio timeout to TIMEOUT exception', () {
      final dioErr = DioException(
        requestOptions: RequestOptions(path: '/test'),
        type: DioExceptionType.receiveTimeout,
      );
      final apiErr = BryfoApiException.fromDioException(dioErr);
      expect(apiErr.code, 'TIMEOUT');
      expect(apiErr.statusCode, 0);
    });
  });

  group('Loopback proxy bypass', () {
    test('detects all loopback variants', () {
      expect(isLoopbackHost('localhost'), true);
      expect(isLoopbackHost('app.localhost'), true);
      expect(isLoopbackHost('127.0.0.1'), true);
      expect(isLoopbackHost('127.42.0.1'), true);
      expect(isLoopbackHost('::1'), true);
      expect(isLoopbackHost('[::1]'), true);
      expect(isLoopbackHost('app.bryfo.com'), false);
      expect(isLoopbackHost('192.168.1.10'), false);
      expect(isLoopbackHost('mail.example.com'), false);
    });

    test('forces DIRECT for loopback URIs', () {
      expect(resolveBryfoProxy(Uri.parse('http://127.0.0.1:18470/api/v1')), 'DIRECT');
      expect(resolveBryfoProxy(Uri.parse('http://localhost:8080/healthz')), 'DIRECT');
      expect(resolveBryfoProxy(Uri.parse('http://[::1]:18470/api/v1')), 'DIRECT');
    });
  });

  group('normalizeServerUrl', () {
    test('prepends https, strips trailing slash and /api/v1', () {
      expect(normalizeServerUrl('mail.example.com'), 'https://mail.example.com');
      expect(
        normalizeServerUrl('https://mail.example.com/'),
        'https://mail.example.com',
      );
      expect(
        normalizeServerUrl('https://mail.example.com/api/v1/'),
        'https://mail.example.com',
      );
      expect(
        normalizeServerUrl('127.0.0.1:18470'),
        'http://127.0.0.1:18470',
      );
      expect(
        normalizeServerUrl('http://lan.example:8080/'),
        'http://lan.example:8080',
      );
      expect(normalizeServerUrl('   '), '');
    });
  });

  group('StepUpManager', () {
    test('tracks TTL per workspace and clears on expiry', () {
      var now = DateTime.utc(2026, 12, 28, 12, 0, 0);
      final mgr = StepUpManager(clock: () => now);

      mgr.setToken('ws-a', 'tok-a', ttl: const Duration(minutes: 10));
      mgr.setToken('ws-b', 'tok-b', ttl: const Duration(minutes: 2));

      expect(mgr.getToken('ws-a'), 'tok-a');
      expect(mgr.getToken('ws-b'), 'tok-b');
      expect(mgr.getStatus('ws-a').isActiveAt(now), true);

      now = now.add(const Duration(minutes: 3));
      expect(mgr.getToken('ws-a'), 'tok-a');
      expect(mgr.getToken('ws-b'), isNull);

      mgr.clear('ws-a');
      expect(mgr.getToken('ws-a'), isNull);

      expect(StepUpManager.shouldAttachHeader('/auth/account/delete'), true);
      expect(StepUpManager.shouldAttachHeader('/mcp/tokens'), true);
      expect(StepUpManager.shouldAttachHeader('/auth/passkeys/register/begin'), true);
      expect(StepUpManager.shouldAttachHeader('/threads'), false);
    });
  });

  group('PersistentCookieStore', () {
    late Directory tmpDir;

    setUp(() async {
      tmpDir = await Directory.systemTemp.createTemp('bryfo_cookie_test_');
    });

    tearDown(() async {
      if (await tmpDir.exists()) {
        await tmpDir.delete(recursive: true);
      }
    });

    test('persists session cookie to disk across store instances', () async {
      final uri = Uri.parse('https://app.bryfo.com/api/v1/auth/me');
      final store1 = PersistentCookieStore(baseDirectory: tmpDir);
      await store1.setSessionCookie('cloud', uri, 'sess-abc-123');
      expect(await store1.getSessionCookie('cloud', uri), 'sess-abc-123');

      // Simulate cold app restart with a fresh PersistentCookieStore instance.
      final store2 = PersistentCookieStore(baseDirectory: tmpDir);
      expect(await store2.getSessionCookie('cloud', uri), 'sess-abc-123');

      // Workspace isolation check.
      expect(await store2.getSessionCookie('other', uri), isNull);

      await store2.clearWorkspaceCookies('cloud');
      expect(await store2.getSessionCookie('cloud', uri), isNull);
    });
  });

  group('SseLineParser & backoff', () {
    test('handles multi-chunk line buffering, CRLF, multi-line data and id', () {
      final parser = SseLineParser();

      final e1 = parser.addChunk(': keepalive\r\n');
      expect(e1, isEmpty);

      final e2 = parser.addChunk('id: 10\nevent: mail.');
      expect(e2, isEmpty);

      final e3 = parser.addChunk('new\ndata: {"a":1}\r\ndata: {"b":2}\r\n\r\n');
      expect(e3.length, 1);
      expect(e3.first.id, '10');
      expect(e3.first.event, 'mail.new');
      expect(e3.first.data, '{"a":1}\n{"b":2}');
      expect(parser.lastEventId, '10');

      final e4 = parser.addChunk('event: done\ndata: [DONE]\n');
      expect(e4, isEmpty);
      final flushed = parser.flush();
      expect(flushed.length, 1);
      expect(flushed.first.event, 'done');
      expect(flushed.first.data, '[DONE]');
    });

    test('computes exponential backoff bounded between 1s and 30s', () {
      expect(BryfoSseClient.computeBackoff(0), const Duration(seconds: 1));
      expect(BryfoSseClient.computeBackoff(1), const Duration(seconds: 2));
      expect(BryfoSseClient.computeBackoff(2), const Duration(seconds: 4));
      expect(BryfoSseClient.computeBackoff(3), const Duration(seconds: 8));
      expect(BryfoSseClient.computeBackoff(4), const Duration(seconds: 16));
      expect(BryfoSseClient.computeBackoff(5), const Duration(seconds: 30));
      expect(BryfoSseClient.computeBackoff(10), const Duration(seconds: 30));
    });
  });
}
