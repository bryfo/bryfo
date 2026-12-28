import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:tray_manager/tray_manager.dart';

/// Workspace entry displayed as a radio option in the desktop tray menu.
class TrayWorkspaceItem {
  const TrayWorkspaceItem({
    required this.id,
    required this.label,
    required this.isActive,
  });

  final String id;
  final String label;
  final bool isActive;
}

/// Localized labels for the desktop system tray context menu.
class TrayMenuLabels {
  const TrayMenuLabels({
    this.openBryfo = 'Open Bryfo',
    this.switchMode = 'Switch Mode',
    this.settings = 'Settings',
    this.quit = 'Quit Bryfo',
  });

  final String openBryfo;
  final String switchMode;
  final String settings;
  final String quit;

  String openWithUnread(int count) =>
      count > 0 ? '$openBryfo ($count)' : openBryfo;
}

/// Manages the native system tray icon and context menu on desktop platforms.
///
/// Degrades gracefully on headless or trayless Linux sessions without throwing.
class DesktopTrayManager {
  DesktopTrayManager({
    this.onOpen,
    this.onSelectWorkspace,
    this.onSwitchMode,
    this.onOpenSettings,
    this.onQuit,
  });

  static bool get isSupported =>
      !kIsWeb && (Platform.isLinux || Platform.isMacOS || Platform.isWindows);

  final VoidCallback? onOpen;
  final ValueChanged<String>? onSelectWorkspace;
  final VoidCallback? onSwitchMode;
  final VoidCallback? onOpenSettings;
  final VoidCallback? onQuit;

  TrayIcon? _trayIcon;
  Image? _icon;
  Menu? _menu;
  ListenerId? _trayListenerId;
  ListenerId? _menuListenerId;

  int _unreadCount = 0;
  List<TrayWorkspaceItem> _workspaces = const [];
  TrayMenuLabels _labels = const TrayMenuLabels();
  final Map<MenuItemId, VoidCallback> _menuActions = {};
  bool _initialized = false;

  bool get isInitialized => _initialized;

  /// Initializes the tray icon if supported by the current desktop environment.
  /// Returns `true` when active, or `false` when unavailable (e.g. headless Linux).
  Future<bool> initialize({
    int unreadCount = 0,
    List<TrayWorkspaceItem> workspaces = const [],
    TrayMenuLabels labels = const TrayMenuLabels(),
    String tooltip = 'Bryfo',
  }) async {
    if (!isSupported) return false;
    if (_initialized) {
      await updateMenu(
        unreadCount: unreadCount,
        workspaces: workspaces,
        labels: labels,
        tooltip: tooltip,
      );
      return true;
    }

    _unreadCount = unreadCount;
    _workspaces = List<TrayWorkspaceItem>.unmodifiable(workspaces);
    _labels = labels;

    try {
      if (!TrayManager.instance.isSupported()) {
        return false;
      }

      final trayIcon = TrayIcon.create();
      if (trayIcon == null) {
        return false;
      }

      final assetPath = _resolveIconAssetPath();
      final icon = ImageAsset.fromAsset(assetPath) ?? Image.fromFile(assetPath);
      if (icon != null) {
        trayIcon
          ..isIconTemplate = Platform.isMacOS
          ..icon = icon;
        _icon = icon;
      }

      trayIcon.setTooltip(tooltip);
      if (Platform.isLinux) {
        trayIcon.setContextMenuTrigger(ContextMenuTrigger.rightClicked);
      }

      _trayListenerId = trayIcon.addListener((event) {
        switch (event) {
          case TrayIconClickedEvent():
          case TrayIconDoubleClickedEvent():
            onOpen?.call();
          case TrayIconRightClickedEvent():
            if (!Platform.isLinux) {
              trayIcon.openContextMenu();
            }
        }
      });

      trayIcon.setVisible(true);
      _trayIcon = trayIcon;
      _initialized = true;

      _rebuildMenu();
      return true;
    } catch (err) {
      debugPrint('[DesktopTrayManager] Tray unavailable, degrading cleanly: $err');
      await dispose();
      return false;
    }
  }

  String _resolveIconAssetPath() {
    if (Platform.isMacOS) {
      return 'assets/tray/trayTemplate.png';
    }
    return 'assets/tray/tray.png';
  }

  /// Updates unread count badge label, workspace radio list, and tooltip.
  Future<void> updateMenu({
    int? unreadCount,
    List<TrayWorkspaceItem>? workspaces,
    TrayMenuLabels? labels,
    String? tooltip,
  }) async {
    if (!_initialized || _trayIcon == null) return;
    if (unreadCount != null) _unreadCount = unreadCount;
    if (workspaces != null) {
      _workspaces = List<TrayWorkspaceItem>.unmodifiable(workspaces);
    }
    if (labels != null) _labels = labels;
    if (tooltip != null) _trayIcon!.setTooltip(tooltip);
    _rebuildMenu();
  }

  void _rebuildMenu() {
    final trayIcon = _trayIcon;
    if (trayIcon == null) return;

    final prevMenu = _menu;
    final prevListener = _menuListenerId;
    if (prevMenu != null && prevListener != null) {
      prevMenu.removeListener(prevListener);
    }

    final menu = Menu.create();
    if (menu == null) return;
    _menuActions.clear();

    void addAction(String label, VoidCallback action) {
      final item = MenuItem.createWithLabelAndType(label, MenuItemType.normal);
      if (item == null) return;
      _menuActions[item.id] = action;
      menu.addItem(item);
    }

    addAction(_labels.openWithUnread(_unreadCount), () => onOpen?.call());

    if (_workspaces.isNotEmpty) {
      menu.addSeparator();
      for (final ws in _workspaces) {
        final item = MenuItem.createWithLabelAndType(ws.label, MenuItemType.radio);
        if (item == null) continue;
        item.state =
            ws.isActive ? MenuItemState.checked : MenuItemState.unchecked;
        final id = ws.id;
        _menuActions[item.id] = () => onSelectWorkspace?.call(id);
        menu.addItem(item);
      }
    }

    menu.addSeparator();
    addAction(_labels.switchMode, () => onSwitchMode?.call());
    addAction(_labels.settings, () => onOpenSettings?.call());
    menu.addSeparator();
    addAction(_labels.quit, () => onQuit?.call());

    _menuListenerId = menu.addListener((event) {
      if (event is MenuItemClickedEvent) {
        _menuActions[event.itemId]?.call();
      }
    });

    trayIcon.setContextMenu(menu);
    _menu = menu;
    prevMenu?.dispose();
  }

  Future<void> dispose() async {
    final trayIcon = _trayIcon;
    final trayListenerId = _trayListenerId;
    _trayIcon = null;
    _trayListenerId = null;

    if (trayIcon != null && trayListenerId != null) {
      trayIcon.removeListener(trayListenerId);
    }

    final menu = _menu;
    final menuListenerId = _menuListenerId;
    _menu = null;
    _menuListenerId = null;
    if (menu != null && menuListenerId != null) {
      menu.removeListener(menuListenerId);
    }

    _menuActions.clear();
    menu?.dispose();
    _icon?.dispose();
    _icon = null;
    trayIcon?.dispose();
    _initialized = false;
  }
}
