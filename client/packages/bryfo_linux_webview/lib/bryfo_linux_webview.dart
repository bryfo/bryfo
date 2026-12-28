import 'package:flutter/services.dart';

/// Platform bridge to Linux WebKitGTK 4.1 sandboxed HTML mail viewer.
class BryfoLinuxWebview {
  static const MethodChannel _channel = MethodChannel('dev.bryfo.linux_webview');

  /// Returns whether WebKitGTK 4.1 runtime is available on the host Linux system.
  static Future<bool> isAvailable() async {
    try {
      final res = await _channel.invokeMethod<bool>('isAvailable');
      return res ?? false;
    } catch (_) {
      return false;
    }
  }

  /// Opens a sandboxed WebKitGTK 4.1 viewer window for complex HTML mail content
  /// (JS disabled, external links intercepted via system browser, dark/light synced).
  static Future<bool> openHtmlViewer({
    required String title,
    required String htmlContent,
    required String baseUrl,
    required bool isDark,
    Map<String, String> headers = const {},
  }) async {
    try {
      final res = await _channel.invokeMethod<bool>('openHtmlViewer', {
        'title': title,
        'html': htmlContent,
        'baseUrl': baseUrl,
        'isDark': isDark,
        'headers': headers,
      });
      return res ?? false;
    } catch (_) {
      return false;
    }
  }
}
