import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:path/path.dart' as p;
import 'package:path_provider/path_provider.dart';

import 'app/app.dart';
import 'core/cache/local_cache_db.dart';
import 'core/engine/desktop_sidecar_engine.dart';
import 'core/engine/local_engine_interface.dart';
import 'core/engine/mobile_engine_bridge.dart';
import 'core/engine/mobile_local_engine_controller.dart';
import 'core/network/persistent_cookie_store.dart';
import 'core/platform/platform.dart';
import 'core/providers/core_providers.dart';
import 'core/storage/workspace_store.dart';
import 'features/auth/auth_controller.dart';
import 'features/workspaces/workspaces.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();

  final supportDir = await getApplicationSupportDirectory();
  await supportDir.create(recursive: true);

  final workspaceStore = await WorkspaceStore.load();
  final localCacheDb = await LocalCacheDb.open(directory: supportDir);
  final cookieStore = PersistentCookieStore(
    baseDirectory: Directory(p.join(supportDir.path, 'cookies')),
  );

  final isDesktop =
      !kIsWeb && (Platform.isLinux || Platform.isMacOS || Platform.isWindows);
  final isMobile = !kIsWeb && (Platform.isAndroid || Platform.isIOS);

  final desktopCallbacks = DesktopPlatformCallbacks();
  LocalEngineController? localEngine;
  DesktopWindowManager? desktopWindowManager;
  DesktopTrayManager? desktopTrayManager;
  DesktopNotifier? desktopNotifier;
  MobileBackgroundBridge? mobileBackgroundBridge;

  if (isDesktop) {
    final localDataDir = p.join(supportDir.path, 'local-data');
    localEngine = DesktopSidecarEngine(dataDir: localDataDir);
    desktopWindowManager = DesktopWindowManager(
      closeToTray: workspaceStore.settings.minimizeToTray,
      hibernateAfterMinutes: workspaceStore.settings.trayHibernateAfterMinutes,
      onHibernate: () => desktopCallbacks.onHibernate?.call(),
      onWakeFromTray: () => desktopCallbacks.onWakeFromTray?.call(),
      onBeforeQuit: () async {
        if (localEngine != null && localEngine.isRunning) {
          try {
            await localEngine.stop();
          } catch (_) {}
        }
      },
    );
    await desktopWindowManager.initialize();
    desktopTrayManager = DesktopTrayManager(
      onOpen: () => desktopCallbacks.onOpenApp?.call(),
      onSelectWorkspace: (id) => desktopCallbacks.onSelectWorkspace?.call(id),
      onSwitchMode: () => desktopCallbacks.onSwitchMode?.call(),
      onOpenSettings: () => desktopCallbacks.onOpenSettings?.call(),
      onQuit: () => desktopCallbacks.onQuit?.call(),
    );
    desktopNotifier = DesktopNotifier(
      onNotificationTap: (threadId) =>
          desktopCallbacks.onNotificationTap?.call(threadId),
    );
  } else if (isMobile) {
    localEngine = MobileLocalEngineController(
      dataDir: p.join(supportDir.path, 'bryfo-local'),
    );
    mobileBackgroundBridge = MobileBackgroundBridge();
  }

  runApp(
    ProviderScope(
      overrides: [
        workspaceStoreProvider.overrideWithValue(workspaceStore),
        localCacheDbProvider.overrideWithValue(localCacheDb),
        persistentCookieStoreProvider.overrideWithValue(cookieStore),
        localEngineControllerProvider.overrideWithValue(localEngine),
        desktopPlatformCallbacksProvider.overrideWithValue(desktopCallbacks),
        desktopWindowManagerProvider.overrideWithValue(desktopWindowManager),
        desktopTrayManagerProvider.overrideWithValue(desktopTrayManager),
        desktopNotifierProvider.overrideWithValue(desktopNotifier),
        mobileBackgroundBridgeProvider.overrideWithValue(mobileBackgroundBridge),
      ],
      child: const BryfoApp(),
    ),
  );
}
