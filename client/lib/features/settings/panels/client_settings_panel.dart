import 'dart:async';

import 'package:flutter/foundation.dart' show defaultTargetPlatform;
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../../core/engine/local_engine_interface.dart';
import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/platform/app_updater.dart';
import '../../../core/platform/update_checker.dart';
import '../../../core/providers/core_providers.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';
import '../../updates/update_dialog.dart';

/// Client appearance, local SQLite engine controls, desktop tray hibernation,
/// mobile background sync, self-hosted TOFU cert pins, migration & updater.
class ClientSettingsPanel extends ConsumerStatefulWidget {
  const ClientSettingsPanel({
    super.key,
    this.localEngine,
    this.onOpenMigration,
    this.onReopenOnboarding,
    this.onScheduleMobileSync,
    this.onRequestMobileNotificationPerm,
    this.onCheckUpdates,
    this.onOpenUrl,
    this.currentVersion = '0.4.2',
    this.platformOverride,
    this.strings,
  });

  final LocalEngineController? localEngine;
  final VoidCallback? onOpenMigration;
  final VoidCallback? onReopenOnboarding;
  final Future<void> Function(int intervalMinutes, bool wifiOnly)?
      onScheduleMobileSync;
  final Future<bool> Function()? onRequestMobileNotificationPerm;
  final Future<UpdateCheckResult> Function()? onCheckUpdates;
  final Future<bool> Function(Uri uri)? onOpenUrl;
  final String currentVersion;
  final TargetPlatform? platformOverride;
  final AppStrings? strings;

  @override
  ConsumerState<ClientSettingsPanel> createState() =>
      _ClientSettingsPanelState();
}

class _ClientSettingsPanelState extends ConsumerState<ClientSettingsPanel> {
  final TextEditingController _portCtrl = TextEditingController();
  bool _engineBusy = false;
  bool _checkingUpdates = false;
  UpdateCheckResult? _updateResult;

  @override
  void initState() {
    super.initState();
    final port = ref.read(clientSettingsProvider).localPort;
    _portCtrl.text = '$port';
  }

  @override
  void dispose() {
    _portCtrl.dispose();
    super.dispose();
  }

  bool get _isDesktop {
    final p = widget.platformOverride ?? defaultTargetPlatform;
    return p == TargetPlatform.linux ||
        p == TargetPlatform.macOS ||
        p == TargetPlatform.windows;
  }

  bool get _isMobile {
    final p = widget.platformOverride ?? defaultTargetPlatform;
    return p == TargetPlatform.android || p == TargetPlatform.iOS;
  }

  void _showSnack(String msg, {bool isError = false}) {
    if (!mounted) return;
    final c = context.bryfo;
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text(msg),
        backgroundColor: isError ? c.danger : null,
      ),
    );
  }

  Future<void> _openExternal(Uri uri) async {
    final opener = widget.onOpenUrl;
    if (opener != null) {
      await opener(uri);
      return;
    }
    await launchUrl(uri, mode: LaunchMode.externalApplication);
  }

  Future<void> _runEngineAction(
    Future<Object?> Function(LocalEngineController engine) action,
    AppStrings s,
  ) async {
    final engine = widget.localEngine;
    if (engine == null) return;
    setState(() => _engineBusy = true);
    try {
      await action(engine);
    } catch (e) {
      _showSnack(e.toString(), isError: true);
    } finally {
      if (mounted) setState(() => _engineBusy = false);
    }
  }

  Future<void> _showLogsDialog(AppStrings s) async {
    final engine = widget.localEngine;
    if (engine == null) return;
    final logs = await engine.getRecentLogs();
    if (!mounted) return;
    await showDialog<void>(
      context: context,
      builder: (ctx) {
        final c = ctx.bryfo;
        return AlertDialog(
          title: Text(s.isZh ? '本地引擎最近日志' : 'Recent Engine Logs'),
          content: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 640, maxHeight: 420),
            child: Container(
              width: double.maxFinite,
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: c.surfaceSecondary,
                borderRadius: BorderRadius.circular(c.radius),
              ),
              child: logs.isEmpty
                  ? Text(
                      s.isZh ? '暂无日志记录。' : 'No recent logs.',
                      style: BryfoTypography.metaCaption(c),
                    )
                  : SingleChildScrollView(
                      child: SelectableText(
                        logs.join('\n'),
                        style: BryfoTypography.monoMeta(c, fontSize: 11.5),
                      ),
                    ),
            ),
          ),
          actions: [
            BryfoButton(
              variant: BryfoButtonVariant.secondary,
              icon: Icons.copy_rounded,
              onPressed: logs.isEmpty
                  ? null
                  : () async {
                      await Clipboard.setData(
                        ClipboardData(text: logs.join('\n')),
                      );
                      _showSnack(s.copied);
                    },
              label: s.copy,
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              onPressed: () => Navigator.of(ctx).pop(),
              label: s.close,
            ),
          ],
        );
      },
    );
  }

  Future<void> _checkUpdates(AppStrings s) async {
    if (widget.onCheckUpdates == null) {
      await ref
          .read(appUpdaterProvider.notifier)
          .checkForUpdates(currentVersion: widget.currentVersion, manual: true);
      if (!mounted) return;
      final st = ref.read(appUpdaterProvider);
      if (st.phase == AppUpdatePhase.available ||
          st.phase == AppUpdatePhase.readyToInstall) {
        unawaited(
          showAppUpdateDialog(context, onOpenUrl: widget.onOpenUrl),
        );
      }
      return;
    }

    setState(() => _checkingUpdates = true);
    try {
      final result = await widget.onCheckUpdates!();
      if (!mounted) return;
      setState(() {
        _updateResult = result;
        _checkingUpdates = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _updateResult = UpdateCheckResult(
          status: UpdateCheckStatus.error,
          currentVersion: widget.currentVersion,
          errorMessage: e.toString(),
        );
        _checkingUpdates = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final settings = ref.watch(clientSettingsProvider);
    final settingsNotifier = ref.read(clientSettingsProvider.notifier);
    final store = ref.watch(workspaceStoreProvider);
    final trustedCerts = store.trustedCerts.values.toList(growable: false);

    final themeMode = switch (settings.themeMode) {
      'light' => ThemeMode.light,
      'dark' => ThemeMode.dark,
      _ => ThemeMode.system,
    };
    final skin = BryfoSkin.fromKey(settings.skin);

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        Text(
          s.settingsTabClient,
          style: TextStyle(
            fontSize: 18,
            fontWeight: FontWeight.w600,
            color: c.foreground,
          ),
        ),
        const SizedBox(height: 2),
        Text(
          s.isZh
              ? '外观皮肤、本地 SQLite 引擎、系统托盘休眠、移动端同步与更新检查。'
              : 'Appearance, local SQLite engine, tray hibernation, mobile sync, and updates.',
          style: TextStyle(fontSize: 12.5, color: c.muted),
        ),
        const SizedBox(height: 16),

        // 1. Appearance & Rail Visibility
        BryfoSurfaceCard(
          secondary: true,
          padding: const EdgeInsets.all(14),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                s.settingsAppearance,
                style: TextStyle(
                  fontSize: 14,
                  fontWeight: FontWeight.w600,
                  color: c.foreground,
                ),
              ),
              const SizedBox(height: 10),
              ThemeSkinPicker(
                themeMode: themeMode,
                skin: skin,
                langCode: settings.lang == 'system' ? s.langCode : settings.lang,
                strings: s,
                onThemeModeChanged: (mode) {
                  final wire = switch (mode) {
                    ThemeMode.light => 'light',
                    ThemeMode.dark => 'dark',
                    ThemeMode.system => 'system',
                  };
                  settingsNotifier.updateWith((st) => st.copyWith(themeMode: wire));
                },
                onSkinChanged: (nextSkin) {
                  settingsNotifier
                      .updateWith((st) => st.copyWith(skin: nextSkin.key));
                },
                onLangCodeChanged: (code) {
                  settingsNotifier.updateWith((st) => st.copyWith(lang: code));
                },
              ),
              const SizedBox(height: 14),
              const Divider(height: 1),
              const SizedBox(height: 12),
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text(
                    s.isZh ? '工作区侧栏显示' : 'Workspace Rail visibility',
                    style: TextStyle(fontSize: 13, color: c.foreground),
                  ),
                  SegmentedButton<String>(
                    showSelectedIcon: false,
                    segments: [
                      ButtonSegment(
                        value: 'auto',
                        label: Text(s.isZh ? '自动' : 'Auto'),
                      ),
                      ButtonSegment(
                        value: 'always',
                        label: Text(s.isZh ? '始终显示' : 'Always'),
                      ),
                    ],
                    selected: <String>{settings.railMode},
                    onSelectionChanged: (sel) {
                      if (sel.isNotEmpty) {
                        settingsNotifier.updateWith(
                          (st) => st.copyWith(railMode: sel.first),
                        );
                      }
                    },
                  ),
                ],
              ),
            ],
          ),
        ),
        const SizedBox(height: 12),

        // 2. Local SQLite Engine Card
        _buildLocalEngineCard(c, s, settings, settingsNotifier),
        const SizedBox(height: 12),

        // 3. Desktop Tray & Hibernation
        if (_isDesktop) ...[
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.all(14),
            child: Material(
              type: MaterialType.transparency,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    s.isZh ? '桌面端行为' : 'Desktop Behavior',
                    style: TextStyle(
                      fontSize: 14,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                  const SizedBox(height: 6),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: Text(
                      s.isZh ? '关闭窗口时最小化到系统托盘' : 'Minimize to system tray on close',
                      style: TextStyle(fontSize: 13, color: c.foreground),
                    ),
                    value: settings.minimizeToTray,
                    onChanged: (v) => settingsNotifier.updateWith(
                      (st) => st.copyWith(minimizeToTray: v),
                    ),
                  ),
                  const SizedBox(height: 8),
                  DropdownButtonFormField<int>(
                    isExpanded: true,
                    initialValue: const [0, 1, 5, 15, 30]
                            .contains(settings.trayHibernateAfterMinutes)
                        ? settings.trayHibernateAfterMinutes
                        : 5,
                    decoration: InputDecoration(
                      labelText: s.clientTrayHibernation,
                      helperText: s.clientTrayHibernationDesc,
                    ),
                    items: [
                      DropdownMenuItem(
                        value: 0,
                        child: Text(s.isZh ? '关闭' : 'Off'),
                      ),
                      DropdownMenuItem(
                        value: 1,
                        child: Text(s.isZh ? '1 分钟' : '1 min'),
                      ),
                      DropdownMenuItem(
                        value: 5,
                        child: Text(s.isZh ? '5 分钟（推荐）' : '5 min (Recommended)'),
                      ),
                      DropdownMenuItem(
                        value: 15,
                        child: Text(s.isZh ? '15 分钟' : '15 min'),
                      ),
                      DropdownMenuItem(
                        value: 30,
                        child: Text(s.isZh ? '30 分钟' : '30 min'),
                      ),
                    ],
                    onChanged: (v) {
                      if (v != null) {
                        settingsNotifier.updateWith(
                          (st) => st.copyWith(trayHibernateAfterMinutes: v),
                        );
                      }
                    },
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 12),
        ],

        // 4. Mobile Background Sync
        if (_isMobile) ...[
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.all(14),
            child: Material(
              type: MaterialType.transparency,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    s.clientBackgroundSync,
                    style: TextStyle(
                      fontSize: 14,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                  const SizedBox(height: 4),
                  Text(
                    s.clientBackgroundSyncDesc,
                    style: TextStyle(fontSize: 12, color: c.muted),
                  ),
                  const SizedBox(height: 10),
                  DropdownButtonFormField<int>(
                    isExpanded: true,
                    initialValue: const [0, 15, 30, 60]
                            .contains(settings.syncIntervalMinutes)
                        ? settings.syncIntervalMinutes
                        : 15,
                    decoration: InputDecoration(
                      labelText: s.isZh ? '后台同步间隔' : 'Sync interval',
                    ),
                    items: [
                      DropdownMenuItem(
                        value: 0,
                        child: Text(s.isZh ? '关闭' : 'Off'),
                      ),
                      DropdownMenuItem(
                        value: 15,
                        child: Text(s.isZh ? '15 分钟' : '15 min'),
                      ),
                      DropdownMenuItem(
                        value: 30,
                        child: Text(s.isZh ? '30 分钟' : '30 min'),
                      ),
                      DropdownMenuItem(
                        value: 60,
                        child: Text(s.isZh ? '60 分钟' : '60 min'),
                      ),
                    ],
                    onChanged: (v) async {
                      if (v == null) return;
                      await settingsNotifier.updateWith(
                        (st) => st.copyWith(syncIntervalMinutes: v),
                      );
                      await widget.onScheduleMobileSync?.call(
                        v,
                        settings.wifiOnlySync,
                      );
                    },
                  ),
                  const SizedBox(height: 6),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: Text(
                      s.isZh ? '仅在 Wi-Fi 下后台同步' : 'Sync on Wi-Fi only',
                      style: TextStyle(fontSize: 13, color: c.foreground),
                    ),
                    value: settings.wifiOnlySync,
                    onChanged: (v) async {
                      await settingsNotifier.updateWith(
                        (st) => st.copyWith(wifiOnlySync: v),
                      );
                      await widget.onScheduleMobileSync?.call(
                        settings.syncIntervalMinutes,
                        v,
                      );
                    },
                  ),
                  if (widget.onRequestMobileNotificationPerm != null) ...[
                    const SizedBox(height: 6),
                    Align(
                      alignment: Alignment.centerLeft,
                      child: BryfoButton(
                        compact: true,
                        variant: BryfoButtonVariant.secondary,
                        icon: Icons.notifications_outlined,
                        onPressed: () async {
                          final granted =
                              await widget.onRequestMobileNotificationPerm!();
                          _showSnack(
                            granted
                                ? (s.isZh ? '通知权限已开启' : 'Notifications enabled')
                                : (s.isZh ? '未授予通知权限' : 'Notification permission denied'),
                            isError: !granted,
                          );
                        },
                        label: s.isZh ? '请求通知权限' : 'Notification permission',
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
          const SizedBox(height: 12),
        ],

        // 5. Self-Hosted Trusted TLS Certificates
        BryfoSurfaceCard(
          secondary: true,
          padding: const EdgeInsets.all(14),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                s.isZh ? '自建服务器受信任 TLS 证书' : 'Self-Hosted Trusted TLS Certificates',
                style: TextStyle(
                  fontSize: 14,
                  fontWeight: FontWeight.w600,
                  color: c.foreground,
                ),
              ),
              const SizedBox(height: 8),
              if (trustedCerts.isEmpty)
                Text(
                  s.isZh ? '暂无已固定（TOFU）的证书。' : 'No pinned TLS certificates.',
                  style: TextStyle(fontSize: 12.5, color: c.muted),
                )
              else
                for (final pin in trustedCerts)
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 4),
                    child: Row(
                      children: [
                        Icon(Icons.verified_user_outlined,
                            size: 16, color: c.success),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                pin.hostPort,
                                style: TextStyle(
                                  fontSize: 13,
                                  fontWeight: FontWeight.w600,
                                  color: c.foreground,
                                ),
                              ),
                              Text(
                                pin.sha256Fingerprint,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: BryfoTypography.monoMeta(c),
                              ),
                            ],
                          ),
                        ),
                        BryfoButton(
                          compact: true,
                          variant: BryfoButtonVariant.ghost,
                          onPressed: () =>
                              store.removeTrustedCert(pin.hostPort),
                          label: s.remove,
                        ),
                      ],
                    ),
                  ),
            ],
          ),
        ),
        const SizedBox(height: 12),

        // 6. Tools & Updates
        BryfoSurfaceCard(
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                s.isZh ? '工具与更新' : 'Tools & Updates',
                style: TextStyle(
                  fontSize: 14,
                  fontWeight: FontWeight.w600,
                  color: c.foreground,
                ),
              ),
              const SizedBox(height: 6),
              Material(
                type: MaterialType.transparency,
                child: SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  dense: true,
                  title: Text(
                    s.isZh ? '启动时自动检查更新' : 'Check for updates automatically',
                    style: TextStyle(fontSize: 13, color: c.foreground),
                  ),
                  subtitle: Text(
                    s.isZh
                        ? '发现新版本时支持应用内下载、SHA-256 校验与一键安装'
                        : 'Supports in-app download, SHA-256 verification, and native installation',
                    style: BryfoTypography.metaCaption(c),
                  ),
                  value: settings.autoCheckUpdates,
                  onChanged: (v) => unawaited(
                    settingsNotifier.updateWith(
                      (st) => st.copyWith(autoCheckUpdates: v),
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 8),
              Builder(
                builder: (context) {
                  final updaterState = ref.watch(appUpdaterProvider);
                  final checking = _checkingUpdates ||
                      updaterState.phase == AppUpdatePhase.checking;
                  return Wrap(
                    spacing: 8,
                    runSpacing: 8,
                    children: [
                      if (widget.onOpenMigration != null)
                        BryfoButton(
                          variant: BryfoButtonVariant.secondary,
                          icon: Icons.swap_horiz_rounded,
                          onPressed: widget.onOpenMigration,
                          label: s.isZh
                              ? '从云端 / 自建迁移到本地…'
                              : 'Migrate from Cloud / Self-Hosted to Local…',
                        ),
                      if (widget.onReopenOnboarding != null)
                        BryfoButton(
                          variant: BryfoButtonVariant.ghost,
                          icon: Icons.explore_outlined,
                          onPressed: widget.onReopenOnboarding,
                          label: s.isZh ? '重新打开模式引导' : 'Reopen Mode Setup Guide',
                        ),
                      BryfoButton(
                        variant: BryfoButtonVariant.secondary,
                        icon: Icons.system_update_alt_rounded,
                        loading: checking,
                        onPressed: checking ? null : () => _checkUpdates(s),
                        label: s.clientCheckUpdates,
                      ),
                    ],
                  );
                },
              ),
              const SizedBox(height: 10),
              Text(
                '${s.clientVersionLabel}: v${widget.currentVersion}',
                style: BryfoTypography.metaCaption(c),
              ),
              if (widget.onCheckUpdates != null && _updateResult != null) ...[
                const SizedBox(height: 8),
                _buildUpdateBanner(_updateResult!, c, s),
              ] else if (widget.onCheckUpdates == null) ...[
                const SizedBox(height: 8),
                AppUpdateStatusCard(onOpenUrl: widget.onOpenUrl),
              ],
            ],
          ),
        ),
      ],
    );
  }

  Widget _buildLocalEngineCard(
    BryfoColors c,
    AppStrings s,
    ClientSettings settings,
    ClientSettingsNotifier settingsNotifier,
  ) {
    final engine = widget.localEngine;
    Widget buildBody(LocalEngineSnapshot snap) {
      final (label, tone) = switch (snap.state) {
        LocalEngineState.running => (s.engineReady, c.success),
        LocalEngineState.paused => (s.engineHibernating, c.warning),
        LocalEngineState.starting => (s.engineStarting, c.accent),
        LocalEngineState.error => (s.engineError, c.danger),
        LocalEngineState.stopped => (s.isZh ? '已停止' : 'Stopped', c.muted),
      };

      final mcpUrl = snap.mcpUrl ?? 'http://127.0.0.1:${settings.localPort}/mcp';

      return BryfoSurfaceCard(
        secondary: true,
        padding: const EdgeInsets.all(14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Icon(Icons.storage_rounded, size: 18, color: c.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    s.isZh ? '本地 SQLite 引擎' : 'Local SQLite Engine',
                    style: TextStyle(
                      fontSize: 14,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                ),
                BryfoTagPill(label: label, tone: tone),
              ],
            ),
            if (snap.error != null && snap.error!.isNotEmpty) ...[
              const SizedBox(height: 8),
              BryfoErrorBanner(message: snap.error!),
            ],
            const SizedBox(height: 12),
            Wrap(
              spacing: 10,
              runSpacing: 10,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                SizedBox(
                  width: 150,
                  child: TextField(
                    controller: _portCtrl,
                    keyboardType: TextInputType.number,
                    decoration: InputDecoration(
                      labelText: s.clientLocalPort,
                      hintText: '18470',
                    ),
                    onSubmitted: (raw) {
                      final parsed = int.tryParse(raw.trim());
                      if (parsed != null && parsed >= 1024 && parsed <= 65535) {
                        settingsNotifier
                            .updateWith((st) => st.copyWith(localPort: parsed));
                      }
                    },
                  ),
                ),
                BryfoButton(
                  compact: true,
                  variant: BryfoButtonVariant.secondary,
                  icon: Icons.copy_rounded,
                  onPressed: () async {
                    await Clipboard.setData(ClipboardData(text: mcpUrl));
                    _showSnack(s.copied);
                  },
                  label: s.isZh ? '复制 MCP URL' : 'Copy MCP URL',
                ),
              ],
            ),
            const SizedBox(height: 6),
            Text(
              '${s.clientMcpEndpoint}: $mcpUrl',
              style: BryfoTypography.monoMeta(c),
            ),
            const SizedBox(height: 10),
            Wrap(
              spacing: 8,
              runSpacing: 6,
              children: [
                if (engine != null) ...[
                  if (!snap.isRunning)
                    BryfoButton(
                      compact: true,
                      variant: BryfoButtonVariant.primary,
                      icon: Icons.play_arrow_rounded,
                      loading: _engineBusy,
                      onPressed: _engineBusy
                          ? null
                          : () => _runEngineAction(
                                (e) => e.start(
                                  preferredPort:
                                      int.tryParse(_portCtrl.text.trim()) ??
                                          settings.localPort,
                                ),
                                s,
                              ),
                      label: s.isZh ? '启动' : 'Start',
                    ),
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.secondary,
                    icon: Icons.restart_alt_rounded,
                    loading: _engineBusy,
                    onPressed: _engineBusy
                        ? null
                        : () => _runEngineAction(
                              (e) => e.restart(
                                preferredPort:
                                    int.tryParse(_portCtrl.text.trim()) ??
                                        settings.localPort,
                              ),
                              s,
                            ),
                    label: s.engineRestart,
                  ),
                  if (snap.isRunning)
                    BryfoButton(
                      compact: true,
                      variant: BryfoButtonVariant.ghost,
                      icon: Icons.stop_rounded,
                      loading: _engineBusy,
                      onPressed: _engineBusy
                          ? null
                          : () => _runEngineAction((e) => e.stop(), s),
                      label: s.isZh ? '停止' : 'Stop',
                    ),
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.ghost,
                    icon: Icons.receipt_long_outlined,
                    onPressed: () => _showLogsDialog(s),
                    label: s.isZh ? '查看最近日志' : 'View Recent Logs',
                  ),
                ],
                if (snap.dataDir != null && snap.dataDir!.isNotEmpty)
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.ghost,
                    icon: Icons.folder_open_outlined,
                    onPressed: () => _openExternal(Uri.file(snap.dataDir!)),
                    label: s.clientOpenDataFolder,
                  ),
              ],
            ),
          ],
        ),
      );
    }

    if (engine == null) {
      return buildBody(const LocalEngineSnapshot.stopped());
    }

    return StreamBuilder<LocalEngineSnapshot>(
      initialData: engine.currentStatus,
      stream: engine.statusStream,
      builder: (context, snapshot) =>
          buildBody(snapshot.data ?? engine.currentStatus),
    );
  }

  Widget _buildUpdateBanner(
    UpdateCheckResult result,
    BryfoColors c,
    AppStrings s,
  ) {
    if (result.status == UpdateCheckStatus.upToDate) {
      return Container(
        padding: const EdgeInsets.all(10),
        decoration: BoxDecoration(
          color: c.successSoft,
          borderRadius: BorderRadius.circular(c.radius),
        ),
        child: Text(
          s.clientUpToDate,
          style: TextStyle(fontSize: 12, color: c.successSoftForeground),
        ),
      );
    }
    if (result.status == UpdateCheckStatus.error) {
      return BryfoErrorBanner(
        message: result.errorMessage ?? s.unknownError,
      );
    }
    return Container(
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: c.accentSoft,
        borderRadius: BorderRadius.circular(c.radius),
      ),
      child: Row(
        children: [
          Expanded(
            child: Text(
              s.isZh
                  ? '发现新版本 v${result.latestVersion}'
                  : 'New version available: v${result.latestVersion}',
              style: TextStyle(
                fontSize: 12.5,
                fontWeight: FontWeight.w600,
                color: c.accentSoftForeground,
              ),
            ),
          ),
          if (result.releaseUrl != null)
            BryfoButton(
              compact: true,
              variant: BryfoButtonVariant.primary,
              onPressed: () => _openExternal(Uri.parse(result.releaseUrl!)),
              label: s.isZh ? '查看更新说明' : 'Release notes',
            ),
        ],
      ),
    );
  }
}
