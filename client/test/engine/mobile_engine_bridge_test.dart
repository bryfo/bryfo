import 'dart:async';

import 'package:bryfo_client/core/engine/mobile_engine_bridge.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  const engineChannel = MethodChannel(MobileEngineBridge.defaultMethodChannelName);
  const eventChannel = EventChannel(MobileEngineBridge.defaultEventChannelName);
  const backgroundChannel = MethodChannel(
    MobileBackgroundBridge.defaultMethodChannelName,
  );

  final messenger =
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;

  late List<MethodCall> recordedEngineCalls;
  late List<MethodCall> recordedBackgroundCalls;
  late MobileEngineBridge engineBridge;
  late MobileBackgroundBridge backgroundBridge;

  Map<String, Object?> statusPayload({
    String state = 'running',
    int port = 18470,
    String? url = 'http://127.0.0.1:18470',
    String? error,
    bool paused = false,
    bool running = true,
  }) => <String, Object?>{
    'state': state,
    'port': port,
    'url': url,
    'error': error,
    'paused': paused,
    'running': running,
  };

  setUp(() {
    recordedEngineCalls = <MethodCall>[];
    recordedBackgroundCalls = <MethodCall>[];
    engineBridge = MobileEngineBridge();
    backgroundBridge = MobileBackgroundBridge();

    messenger.setMockMethodCallHandler(engineChannel, (call) async {
      recordedEngineCalls.add(call);
      switch (call.method) {
        case 'start':
          final args = call.arguments as Map<Object?, Object?>;
          final port = args['preferredPort'] as int;
          return statusPayload(port: port, url: 'http://127.0.0.1:$port');
        case 'restart':
          final args = call.arguments as Map<Object?, Object?>;
          final port = args['preferredPort'] as int;
          return statusPayload(port: port, url: 'http://127.0.0.1:$port');
        case 'stop':
          return statusPayload(
            state: 'stopped',
            port: 0,
            url: null,
            running: false,
          );
        case 'pause':
          return statusPayload(
            state: 'paused',
            paused: true,
            running: false,
          );
        case 'resume':
          return statusPayload();
        case 'trimMemory':
          return null;
        case 'syncNow':
          return 7;
        case 'getStatus':
          return statusPayload();
        case 'bootstrapSessionCookie':
          return <String, Object?>{
            'baseUrl': 'http://127.0.0.1:18470',
            'setCookie': 'bryfo_session=abc123; Path=/; HttpOnly; SameSite=Lax',
            'cookieValue': 'abc123',
          };
        case 'getRecentLogs':
          return <String>['[INFO] engine started', '[INFO] sync complete'];
        default:
          throw MissingPluginException('Unexpected method ${call.method}');
      }
    });

    messenger.setMockMethodCallHandler(backgroundChannel, (call) async {
      recordedBackgroundCalls.add(call);
      switch (call.method) {
        case 'scheduleSync':
        case 'cancelSync':
        case 'showNotification':
          return null;
        case 'requestNotificationPermission':
          return true;
        case 'getInitialTargetUrl':
          return '/?thread=thr_42';
        default:
          throw MissingPluginException('Unexpected method ${call.method}');
      }
    });
  });

  tearDown(() {
    messenger.setMockMethodCallHandler(engineChannel, null);
    messenger.setMockMethodCallHandler(backgroundChannel, null);
    messenger.setMockStreamHandler(eventChannel, null);
  });

  group('MobileEngineBridge', () {
    test('start, restart, pause, resume, stop, and getStatus parse status', () async {
      final started = await engineBridge.start(preferredPort: 19001);
      expect(started.state, 'running');
      expect(started.port, 19001);
      expect(started.url, 'http://127.0.0.1:19001');
      expect(started.running, isTrue);
      expect(started.paused, isFalse);

      final restarted = await engineBridge.restart(preferredPort: 19002);
      expect(restarted.port, 19002);

      final paused = await engineBridge.pause();
      expect(paused.state, 'paused');
      expect(paused.paused, isTrue);
      expect(paused.running, isFalse);

      final resumed = await engineBridge.resume();
      expect(resumed.state, 'running');
      expect(resumed.running, isTrue);

      final status = await engineBridge.getStatus();
      expect(status.toMap()['port'], 18470);

      final stopped = await engineBridge.stop();
      expect(stopped.state, 'stopped');
      expect(stopped.port, 0);
      expect(stopped.url, isNull);
      expect(stopped.running, isFalse);

      expect(
        recordedEngineCalls.map((c) => c.method).toList(),
        <String>['start', 'restart', 'pause', 'resume', 'getStatus', 'stop'],
      );
    });

    test('trimMemory, syncNow, bootstrapSessionCookie, and getRecentLogs', () async {
      await engineBridge.trimMemory();
      expect(await engineBridge.syncNow(), 7);

      final bootstrap = await engineBridge.bootstrapSessionCookie();
      expect(bootstrap.baseUrl, 'http://127.0.0.1:18470');
      expect(bootstrap.setCookie, startsWith('bryfo_session=abc123;'));
      expect(bootstrap.cookieValue, 'abc123');

      final logs = await engineBridge.getRecentLogs();
      expect(logs, <String>['[INFO] engine started', '[INFO] sync complete']);
    });

    test('propagates PlatformException from native engine', () async {
      messenger.setMockMethodCallHandler(engineChannel, (call) async {
        throw PlatformException(
          code: 'ENGINE_START_FAILED',
          message: 'keystore locked',
        );
      });

      await expectLater(
        engineBridge.start(),
        throwsA(
          isA<PlatformException>()
              .having((e) => e.code, 'code', 'ENGINE_START_FAILED')
              .having((e) => e.message, 'message', 'keystore locked'),
        ),
      );
    });

    test('throws FormatException on null status or malformed bootstrap', () async {
      messenger.setMockMethodCallHandler(engineChannel, (call) async {
        if (call.method == 'getStatus') return null;
        if (call.method == 'bootstrapSessionCookie') {
          return <String, Object?>{'baseUrl': '', 'setCookie': ''};
        }
        return null;
      });

      await expectLater(engineBridge.getStatus(), throwsFormatException);
      await expectLater(
        engineBridge.bootstrapSessionCookie(),
        throwsFormatException,
      );
    });

    test('streams and parses engine events from EventChannel', () async {
      final received = <MobileEngineEvent>[];
      final completer = Completer<void>();

      messenger.setMockStreamHandler(
        eventChannel,
        MockStreamHandler.inline(
          onListen: (arguments, events) {
            events.success(<String, Object?>{
              'kind': 'mail.otp',
              'payload': '{"otp_code":"654321","from_email":"auth@example.com"}',
            });
            events.success(<String, Object?>{
              'kind': 'engine.status',
              'payload': '{"state":"running","port":18470}',
            });
          },
        ),
      );

      final sub = engineBridge.eventsStream.listen((event) {
        received.add(event);
        if (received.length == 2 && !completer.isCompleted) {
          completer.complete();
        }
      });

      await completer.future.timeout(const Duration(seconds: 2));
      await sub.cancel();

      expect(received, hasLength(2));
      expect(received[0].kind, 'mail.otp');
      expect(received[0].tryParsePayloadMap()?['otp_code'], '654321');
      expect(received[1].kind, 'engine.status');
      expect(received[1].tryParsePayloadMap()?['port'], 18470);
    });

    test('tryParsePayloadMap returns null for invalid JSON', () {
      const event = MobileEngineEvent(kind: 'mail.new', payload: 'not-json');
      expect(event.tryParsePayloadMap(), isNull);
    });
  });

  group('MobileBackgroundBridge', () {
    test('invokes sync, permission, notification, and initial url methods', () async {
      await backgroundBridge.scheduleSync(intervalMinutes: 30, wifiOnly: false);
      await backgroundBridge.cancelSync();
      expect(await backgroundBridge.requestNotificationPermission(), isTrue);
      await backgroundBridge.showNotification(
        title: 'Security',
        body: 'Your code is 123456',
        url: '/?thread=t1',
        otpCode: '123456',
      );
      expect(await backgroundBridge.getInitialTargetUrl(), '/?thread=thr_42');

      expect(
        recordedBackgroundCalls.map((c) => c.method).toList(),
        <String>[
          'scheduleSync',
          'cancelSync',
          'requestNotificationPermission',
          'showNotification',
          'getInitialTargetUrl',
        ],
      );
      expect(
        recordedBackgroundCalls[0].arguments,
        <String, Object?>{'intervalMinutes': 30, 'wifiOnly': false},
      );
      expect(
        recordedBackgroundCalls[3].arguments,
        <String, Object?>{
          'title': 'Security',
          'body': 'Your code is 123456',
          'url': '/?thread=t1',
          'otpCode': '123456',
        },
      );
    });
  });
}
