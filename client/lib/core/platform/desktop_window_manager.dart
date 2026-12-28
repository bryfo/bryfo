import 'dart:async';
import 'dart:io';
import 'dart:ui';

import 'package:flutter/foundation.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:window_manager/window_manager.dart';

/// Persisted window geometry snapshot.
class DesktopWindowBounds {
  const DesktopWindowBounds({
    required this.x,
    required this.y,
    required this.width,
    required this.height,
    this.isMaximized = false,
  });

  final double x;
  final double y;
  final double width;
  final double height;
  final bool isMaximized;

  Map<String, Object> toPrefs() => {
        'x': x,
        'y': y,
        'width': width,
        'height': height,
        'isMaximized': isMaximized,
      };
}

/// Manages desktop window sizing, custom hidden titlebar, bounds persistence,
/// close-to-tray behavior, and configurable tray hibernation.
class DesktopWindowManager {
  DesktopWindowManager({
    this.defaultSize = const Size(1280, 820),
    this.minimumSize = const Size(960, 620),
    this.closeToTray = true,
    this.hibernateAfterMinutes = 5,
    this.onHibernate,
    this.onWakeFromTray,
    this.onVisibilityChanged,
    this.onBeforeQuit,
  });

  static const String _prefX = 'bryfo.window.x';
  static const String _prefY = 'bryfo.window.y';
  static const String _prefW = 'bryfo.window.width';
  static const String _prefH = 'bryfo.window.height';
  static const String _prefMax = 'bryfo.window.maximized';

  static bool get isSupported =>
      !kIsWeb && (Platform.isLinux || Platform.isMacOS || Platform.isWindows);

  final Size defaultSize;
  final Size minimumSize;

  /// When true, clicking the window close button hides the window to the tray
  /// instead of terminating the process.
  bool closeToTray;

  /// Minutes hidden in tray before invoking [onHibernate]. Set `0` to disable.
  int hibernateAfterMinutes;

  final FutureOr<void> Function()? onHibernate;
  final FutureOr<void> Function()? onWakeFromTray;
  final ValueChanged<bool>? onVisibilityChanged;
  final FutureOr<void> Function()? onBeforeQuit;

  Window? _window;
  ListenerId? _listenerId;
  SharedPreferences? _prefs;
  Timer? _hibernateTimer;
  Timer? _boundsSaveDebounce;
  bool _quitting = false;
  bool _hibernated = false;
  bool _initialized = false;

  bool get isInitialized => _initialized;
  bool get isHibernated => _hibernated;

  /// Initializes native window properties and registers lifecycle listeners.
  Future<void> initialize({String title = 'Bryfo'}) async {
    if (!isSupported || _initialized) return;

    final window = WindowManager.instance.getCurrent();
    if (window == null) return;
    _window = window;

    _prefs = await SharedPreferences.getInstance();

    window.title = title;
    window.minimumSize = minimumSize.toNative();
    window.titleBarStyle = TitleBarStyle.hidden;
    if (Platform.isMacOS) {
      window.setContentUnderTitleBar(true);
    }

    final restored = _loadPersistedBounds();
    if (restored != null) {
      window.bounds = Rect.fromLTWH(
        restored.x,
        restored.y,
        restored.width.clamp(minimumSize.width, 8192),
        restored.height.clamp(minimumSize.height, 8192),
      ).toNative();
      if (restored.isMaximized) {
        window.maximize();
      }
    } else {
      window.setSize(defaultSize.toNative(), false);
      window.center();
    }

    _listenerId = window.addListener(_handleWindowEvent);
    _initialized = true;
  }

  DesktopWindowBounds? _loadPersistedBounds() {
    final prefs = _prefs;
    if (prefs == null) return null;
    final x = prefs.getDouble(_prefX);
    final y = prefs.getDouble(_prefY);
    final w = prefs.getDouble(_prefW);
    final h = prefs.getDouble(_prefH);
    if (x == null || y == null || w == null || h == null) return null;
    if (w < minimumSize.width || h < minimumSize.height) return null;
    return DesktopWindowBounds(
      x: x,
      y: y,
      width: w,
      height: h,
      isMaximized: prefs.getBool(_prefMax) ?? false,
    );
  }

  void _schedulePersistBounds() {
    _boundsSaveDebounce?.cancel();
    _boundsSaveDebounce = Timer(const Duration(milliseconds: 400), () {
      unawaited(persistBounds());
    });
  }

  /// Saves the current window geometry and maximized state to [SharedPreferences].
  Future<void> persistBounds() async {
    final window = _window;
    final prefs = _prefs;
    if (window == null || prefs == null) return;
    try {
      final isMax = window.isMaximized;
      await prefs.setBool(_prefMax, isMax);
      if (!isMax && !window.isMinimized && !window.isFullScreen) {
        final rect = window.bounds.toRect();
        if (rect.width >= minimumSize.width &&
            rect.height >= minimumSize.height) {
          await prefs.setDouble(_prefX, rect.left);
          await prefs.setDouble(_prefY, rect.top);
          await prefs.setDouble(_prefW, rect.width);
          await prefs.setDouble(_prefH, rect.height);
        }
      }
    } catch (_) {
      // Ignore transient platform geometry errors during shutdown.
    }
  }

  void _handleWindowEvent(WindowEvent event) {
    switch (event) {
      case WindowCloseRequestedEvent(:final request):
        if (!_quitting && closeToTray) {
          request.cancel();
          unawaited(hideToTray());
        } else {
          unawaited(persistBounds());
        }
      case WindowMovedEvent():
      case WindowResizedEvent():
      case WindowMaximizedEvent():
      case WindowRestoredEvent():
        _schedulePersistBounds();
      default:
        break;
    }
  }

  /// Hides the window to the system tray and starts the hibernation timer.
  Future<void> hideToTray() async {
    await persistBounds();
    _window?.hide();
    onVisibilityChanged?.call(false);
    _startHibernateTimer();
  }

  /// Restores and focuses the window from the tray, waking from hibernation if needed.
  Future<void> showAndFocus() async {
    _cancelHibernateTimer();
    final window = _window;
    if (window != null) {
      if (window.isMinimized) {
        window.restore();
      }
      window.show();
      window.focus();
    }
    onVisibilityChanged?.call(true);
    if (_hibernated) {
      _hibernated = false;
      await onWakeFromTray?.call();
    }
  }

  /// Triggers a real application quit bypassing close-to-tray interception.
  Future<void> quit() async {
    _quitting = true;
    _cancelHibernateTimer();
    await persistBounds();
    await onBeforeQuit?.call();
    _window?.close();
  }

  void minimize() => _window?.minimize();

  void toggleMaximize() {
    final window = _window;
    if (window == null) return;
    if (window.isMaximized) {
      window.unmaximize();
    } else {
      window.maximize();
    }
  }

  void startDragging() => _window?.startDragging();

  void updateHibernateMinutes(int minutes) {
    hibernateAfterMinutes = minutes < 0 ? 0 : minutes;
    if (hibernateAfterMinutes == 0) {
      _cancelHibernateTimer();
    } else if (_window != null && !_window!.isVisible && !_hibernated) {
      _startHibernateTimer();
    }
  }

  void _startHibernateTimer() {
    _cancelHibernateTimer();
    if (hibernateAfterMinutes <= 0) return;
    _hibernateTimer = Timer(Duration(minutes: hibernateAfterMinutes), () {
      if (_quitting || _hibernated) return;
      _hibernated = true;
      unawaited(Future.sync(() => onHibernate?.call()));
    });
  }

  void _cancelHibernateTimer() {
    _hibernateTimer?.cancel();
    _hibernateTimer = null;
  }

  Future<void> dispose() async {
    _cancelHibernateTimer();
    _boundsSaveDebounce?.cancel();
    _boundsSaveDebounce = null;
    final id = _listenerId;
    _listenerId = null;
    if (id != null && _window != null) {
      _window!.removeListener(id);
    }
    _initialized = false;
  }
}
