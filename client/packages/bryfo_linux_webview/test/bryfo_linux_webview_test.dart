import 'package:bryfo_linux_webview/bryfo_linux_webview.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('dev.bryfo.linux_webview');

  tearDown(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, null);
  });

  test('isAvailable returns platform value and falls back to false on error',
      () async {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, (call) async {
      expect(call.method, 'isAvailable');
      return true;
    });
    expect(await BryfoLinuxWebview.isAvailable(), isTrue);

    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, (_) async {
      throw PlatformException(code: 'UNAVAILABLE');
    });
    expect(await BryfoLinuxWebview.isAvailable(), isFalse);
  });

  test('openHtmlViewer sends expected sanitized payload over method channel',
      () async {
    MethodCall? captured;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, (call) async {
      captured = call;
      return true;
    });

    final ok = await BryfoLinuxWebview.openHtmlViewer(
      title: 'Welcome Email',
      htmlContent: '<html><head></head><body>Hello</body></html>',
      baseUrl: 'https://mail.example.com/',
      isDark: true,
      headers: const {'X-Test': '1'},
    );

    expect(ok, isTrue);
    expect(captured?.method, 'openHtmlViewer');
    final args = captured?.arguments as Map<Object?, Object?>;
    expect(args['title'], 'Welcome Email');
    expect(args['html'], '<html><head></head><body>Hello</body></html>');
    expect(args['baseUrl'], 'https://mail.example.com/');
    expect(args['isDark'], isTrue);
    expect(args['headers'], {'X-Test': '1'});
  });
}
