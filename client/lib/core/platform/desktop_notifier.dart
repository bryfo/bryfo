import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:local_notifier/local_notifier.dart';

/// Callback fired when a user clicks a native notification.
typedef NotificationTapCallback = void Function(String? threadId);

/// Wraps `local_notifier` for desktop mail and OTP notifications.
class DesktopNotifier {
  DesktopNotifier({this.onNotificationTap});

  static bool get isSupported =>
      !kIsWeb && (Platform.isLinux || Platform.isMacOS || Platform.isWindows);

  final NotificationTapCallback? onNotificationTap;
  bool _initialized = false;

  bool get isInitialized => _initialized;

  Future<void> initialize({String appName = 'Bryfo'}) async {
    if (!isSupported || _initialized) return;
    try {
      await localNotifier.setup(appName: appName);
      _initialized = true;
    } catch (err) {
      debugPrint('[DesktopNotifier] Failed to initialize notifications: $err');
    }
  }

  /// Displays a standard mail notification. Clicking invokes [onNotificationTap].
  Future<void> showMailNotification({
    required String title,
    required String body,
    String? threadId,
    String? subtitle,
    bool silent = false,
  }) async {
    if (!isSupported || !_initialized) return;
    try {
      final notification = LocalNotification(
        identifier: threadId != null
            ? 'bryfo-mail-$threadId-${DateTime.now().millisecondsSinceEpoch}'
            : null,
        title: title,
        subtitle: subtitle,
        body: body,
        silent: silent,
      );
      notification.onClick = () {
        onNotificationTap?.call(threadId);
      };
      notification.onClose = (_) {
        localNotifier.removeListener(notification);
      };
      await notification.show();
    } catch (err) {
      debugPrint('[DesktopNotifier] Failed to show notification: $err');
    }
  }

  /// Displays a high-signal OTP notification with the extracted verification code.
  Future<void> showOtpNotification({
    required String sender,
    required String otpCode,
    String? threadId,
  }) async {
    await showMailNotification(
      title: 'Verification Code: $otpCode',
      subtitle: sender,
      body: 'From $sender — click to open the message.',
      threadId: threadId,
      silent: false,
    );
  }
}
