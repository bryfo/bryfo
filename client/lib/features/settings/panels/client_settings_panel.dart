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

/// Grouped native client settings panel featuring:
/// - Top-level live **Design System Picker** (`Liquid Glass` / `MIUIX` / `MD3E`)
///   plus **Liquid Glass Mode** selector (`Frosted` / `Hybrid` / `Clear`)
/// - Adaptive theme mode, language, classic skin swatches & workspace rail controls
/// - Updates, migration wizard, onboarding guide, and mobile background sync
/// - Progressive disclosure **Advanced & Local Engine** group for local SQLite
///   port, engine lifecycle, desktop tray hibernation, and TOFU TLS cert pins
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
    this.initiallyExpandAdvanced = true,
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

  /// Controls whether the collapsible **Advanced & Local Engine** section
  /// starts expanded. [SettingsScreen] passes `false` for calm progressive
  /// disclosure in the main settings modal, while standalone callers and
  /// direct panel tests default to `true`.
  final bool initiallyExpandAdvanced;

  @override
  ConsumerState<ClientSettingsPanel> createState() =>
      _ClientSettingsPanelState();
}

class _ClientSettingsPanelState extends ConsumerState<ClientSettingsPanel> {
  final TextEditingController _portCtrl = TextEditingController();
  late bool _advancedExpanded;
  bool _engineBusy = false;
  bool _checkingUpdates = false;
  UpdateCheckResult? _updateResult;

  @override
  void initState() {
    super.initState();
    _advancedExpanded = widget.initiallyExpandAdvanced;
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
    final designSystem = BryfoDesignSystem.fromKey(settings.designSystem);
    final glassMode = LiquidGlassMode.fromKey(settings.liquidGlassMode);

    final isMd3e = c.designSystem == BryfoDesignSystem.md3e;
    final effectiveLang = settings.lang == 'system' ? s.langCode : settings.lang;
    final normalizedLang = effectiveLang.toLowerCase().startsWith('en')
        ? 'en'
        : effectiveLang.toLowerCase().startsWith('zh')
            ? 'zh-CN'
            : 'system';
    final selectedLangSegment = settings.lang == 'system'
        ? 'system'
        : normalizedLang;

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        Text(
          s.settingsTabClient,
          style: TextStyle(
            fontSize: 18,
            fontWeight: FontWeight.w700,
            color: c.foreground,
            letterSpacing: -0.3,
          ),
        ),
        const SizedBox(height: 2),
        Text(
          s.designSystemSubtitle,
          style: TextStyle(fontSize: 12.5, color: c.muted),
        ),
        const SizedBox(height: 16),

        // 1. Top-level Appearance & Design System Section
        _SettingsGroupCard(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                s.designSystemTitle,
                style: TextStyle(
                  fontSize: 14,
                  fontWeight: FontWeight.w700,
                  color: c.foreground,
                ),
              ),
              const SizedBox(height: 2),
              Text(
                s.designSystemSubtitle,
                style: TextStyle(fontSize: 12, color: c.muted),
              ),
              const SizedBox(height: 12),
              DesignSystemPicker(
                value: designSystem,
                strings: s,
                onChanged: (next) {
                  unawaited(
                    settingsNotifier.updateWith(
                      (cur) => cur.copyWith(designSystem: next.key),
                    ),
                  );
                },
              ),
              AnimatedSize(
                duration: BryfoMotion.durationFor(c.designSystem),
                curve: BryfoMotion.curveFor(c.designSystem),
                child: designSystem == BryfoDesignSystem.liquidGlass
                    ? Padding(
                        padding: const EdgeInsets.only(top: 14),
                        child: Column(
                          children: [
                            Divider(height: 1, color: c.separator),
                            const SizedBox(height: 12),
                            LiquidGlassModePicker(
                              value: glassMode,
                              strings: s,
                              onChanged: (next) {
                                unawaited(
                                  settingsNotifier.updateWith(
                                    (cur) =>
                                        cur.copyWith(liquidGlassMode: next.key),
                                  ),
                                );
                              },
                            ),
                          ],
                        ),
                      )
                    : const SizedBox.shrink(),
              ),
              const SizedBox(height: 14),
              Divider(height: 1, color: c.separator),
              const SizedBox(height: 12),
              // Theme Mode row
              Wrap(
                alignment: WrapAlignment.spaceBetween,
                crossAxisAlignment: WrapCrossAlignment.center,
                spacing: 10,
                runSpacing: 8,
                children: [
                  Text(
                    s.themeModeLabel,
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w500,
                      color: c.foreground,
                    ),
                  ),
                  BryfoAdaptiveSegmented<ThemeMode>(
                    compact: true,
                    value: themeMode,
                    onChanged: (mode) {
                      final wire = switch (mode) {
                        ThemeMode.light => 'light',
                        ThemeMode.dark => 'dark',
                        ThemeMode.system => 'system',
                      };
                      unawaited(
                        settingsNotifier.updateWith(
                          (st) => st.copyWith(themeMode: wire),
                        ),
                      );
                    },
                    options: <BryfoSegmentOption<ThemeMode>>[
                      BryfoSegmentOption<ThemeMode>(
                        value: ThemeMode.system,
                        label: s.themeSystem,
                      ),
                      BryfoSegmentOption<ThemeMode>(
                        value: ThemeMode.light,
                        label: s.themeLight,
                      ),
                      BryfoSegmentOption<ThemeMode>(
                        value: ThemeMode.dark,
                        label: s.themeDark,
                      ),
                    ],
                  ),
                ],
              ),
              const SizedBox(height: 12),
              // Language row
              Wrap(
                alignment: WrapAlignment.spaceBetween,
                crossAxisAlignment: WrapCrossAlignment.center,
                spacing: 10,
                runSpacing: 8,
                children: [
                  Text(
                    s.languageLabel,
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w500,
                      color: c.foreground,
                    ),
                  ),
                  BryfoAdaptiveSegmented<String>(
                    compact: true,
                    value: selectedLangSegment,
                    onChanged: (code) {
                      unawaited(
                        settingsNotifier.updateWith(
                          (st) => st.copyWith(lang: code),
                        ),
                      );
                    },
                    options: <BryfoSegmentOption<String>>[
                      BryfoSegmentOption<String>(
                        value: 'system',
                        label: s.themeSystem,
                      ),
                      const BryfoSegmentOption<String>(
                        value: 'zh-CN',
                        label: '中文',
                      ),
                      const BryfoSegmentOption<String>(
                        value: 'en',
                        label: 'English',
                      ),
                    ],
                  ),
                ],
              ),
              const SizedBox(height: 12),
              // Workspace Rail visibility
              Wrap(
                alignment: WrapAlignment.spaceBetween,
                crossAxisAlignment: WrapCrossAlignment.center,
                spacing: 10,
                runSpacing: 8,
                children: [
                  Text(
                    s.isZh ? '工作区侧栏显示' : 'Workspace Rail visibility',
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w500,
                      color: c.foreground,
                    ),
                  ),
                  BryfoAdaptiveSegmented<String>(
                    compact: true,
                    value: settings.railMode,
                    onChanged: (mode) {
                      unawaited(
                        settingsNotifier.updateWith(
                          (st) => st.copyWith(railMode: mode),
                        ),
                      );
                    },
                    options: <BryfoSegmentOption<String>>[
                      BryfoSegmentOption<String>(
                        value: 'auto',
                        label: s.isZh ? '自动' : 'Auto',
                      ),
                      BryfoSegmentOption<String>(
                        value: 'always',
                        label: s.isZh ? '始终显示' : 'Always',
                      ),
                    ],
                  ),
                ],
              ),
              const SizedBox(height: 12),
              Divider(height: 1, color: c.separator),
              const SizedBox(height: 10),
              // Legacy classic skin swatches (kept accessible for compatibility)
              Wrap(
                alignment: WrapAlignment.spaceBetween,
                crossAxisAlignment: WrapCrossAlignment.center,
                spacing: 10,
                runSpacing: 8,
                children: [
                  Text(
                    s.skinLabel,
                    style: TextStyle(
                      fontSize: 12.5,
                      color: c.muted,
                    ),
                  ),
                  ThemeSkinPicker(
                    compact: true,
                    themeMode: themeMode,
                    skin: skin,
                    langCode: effectiveLang,
                    strings: s,
                    onThemeModeChanged: (mode) {
                      final wire = switch (mode) {
                        ThemeMode.light => 'light',
                        ThemeMode.dark => 'dark',
                        ThemeMode.system => 'system',
                      };
                      unawaited(
                        settingsNotifier.updateWith(
                          (st) => st.copyWith(themeMode: wire),
                        ),
                      );
                    },
                    onSkinChanged: (nextSkin) {
                      unawaited(
                        settingsNotifier.updateWith(
                          (st) => st.copyWith(skin: nextSkin.key),
                        ),
                      );
                    },
                    onLangCodeChanged: (code) {
                      unawaited(
                        settingsNotifier.updateWith(
                          (st) => st.copyWith(lang: code),
                        ),
                      );
                    },
                  ),
                ],
              ),
            ],
          ),
        ),
        const SizedBox(height: 12),

        // 2. Mobile Background Sync (stays top-level on mobile devices)
        if (_isMobile) ...[
          _SettingsGroupCard(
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
                  const SizedBox(height: 12),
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
                  const SizedBox(height: 10),
                  _AdaptiveSwitchRow(
                    title: s.isZh
                        ? '仅在 Wi-Fi 下后台同步'
                        : 'Sync on Wi-Fi only',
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
                    const SizedBox(height: 8),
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
                                ? (s.isZh
                                    ? '通知权限已开启'
                                    : 'Notifications enabled')
                                : (s.isZh
                                    ? '未授予通知权限'
                                    : 'Notification permission denied'),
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

        // 3. Tools & Updates (top-level frequent controls)
        _SettingsGroupCard(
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
              const SizedBox(height: 8),
              _AdaptiveSwitchRow(
                title: s.isZh
                    ? '启动时自动检查更新'
                    : 'Check for updates automatically',
                subtitle: s.isZh
                    ? '发现新版本时支持应用内下载、SHA-256 校验与一键安装'
                    : 'Supports in-app download, SHA-256 verification, and native installation',
                value: settings.autoCheckUpdates,
                onChanged: (v) => unawaited(
                  settingsNotifier.updateWith(
                    (st) => st.copyWith(autoCheckUpdates: v),
                  ),
                ),
              ),
              const SizedBox(height: 10),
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
                          label: s.isZh
                              ? '重新打开模式引导'
                              : 'Reopen Mode Setup Guide',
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
        const SizedBox(height: 12),

        // 4. Progressive Disclosure: Advanced & Local Engine
        _SettingsGroupCard(
          padding: EdgeInsets.zero,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              InkWell(
                borderRadius: BorderRadius.circular(isMd3e ? 24 : 20),
                onTap: () =>
                    setState(() => _advancedExpanded = !_advancedExpanded),
                child: Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 16,
                    vertical: 14,
                  ),
                  child: Row(
                    children: [
                      Container(
                        width: 34,
                        height: 34,
                        decoration: ShapeDecoration(
                          color: c.surfaceContainer,
                          shape: c.designSystem == BryfoDesignSystem.miuix
                              ? bryfoSquircleShape(10)
                              : RoundedRectangleBorder(
                                  borderRadius: BorderRadius.circular(
                                    isMd3e ? 12 : 10,
                                  ),
                                ),
                        ),
                        child: Icon(
                          Icons.tune_rounded,
                          size: 18,
                          color: c.muted,
                        ),
                      ),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              s.advancedEngineTitle,
                              style: TextStyle(
                                fontSize: 14,
                                fontWeight: FontWeight.w600,
                                color: c.foreground,
                              ),
                            ),
                            const SizedBox(height: 2),
                            Text(
                              s.advancedEngineSubtitle,
                              style: TextStyle(
                                fontSize: 12,
                                color: c.muted,
                              ),
                            ),
                          ],
                        ),
                      ),
                      AnimatedRotation(
                        turns: _advancedExpanded ? 0.5 : 0.0,
                        duration: BryfoMotion.durationFor(c.designSystem),
                        curve: BryfoMotion.curveFor(c.designSystem),
                        child: Icon(
                          Icons.expand_more_rounded,
                          size: 20,
                          color: c.muted,
                        ),
                      ),
                    ],
                  ),
                ),
              ),
              AnimatedSize(
                duration: BryfoMotion.durationFor(c.designSystem),
                curve: BryfoMotion.curveFor(c.designSystem),
                alignment: Alignment.topCenter,
                child: _advancedExpanded
                    ? Padding(
                        padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            Divider(height: 1, color: c.separator),
                            const SizedBox(height: 14),
                            // Local SQLite Engine
                            _buildLocalEngineSection(
                              c,
                              s,
                              settings,
                              settingsNotifier,
                            ),
                            // Desktop Tray & Hibernation
                            if (_isDesktop) ...[
                              const SizedBox(height: 16),
                              Divider(height: 1, color: c.separator),
                              const SizedBox(height: 14),
                              Material(
                                type: MaterialType.transparency,
                                child: Column(
                                  crossAxisAlignment:
                                      CrossAxisAlignment.stretch,
                                  children: [
                                    Text(
                                      s.isZh ? '桌面端行为' : 'Desktop Behavior',
                                      style: TextStyle(
                                        fontSize: 14,
                                        fontWeight: FontWeight.w600,
                                        color: c.foreground,
                                      ),
                                    ),
                                    const SizedBox(height: 8),
                                    _AdaptiveSwitchRow(
                                      title: s.isZh
                                          ? '关闭窗口时最小化到系统托盘'
                                          : 'Minimize to system tray on close',
                                      value: settings.minimizeToTray,
                                      onChanged: (v) =>
                                          settingsNotifier.updateWith(
                                        (st) =>
                                            st.copyWith(minimizeToTray: v),
                                      ),
                                    ),
                                    const SizedBox(height: 10),
                                    DropdownButtonFormField<int>(
                                      isExpanded: true,
                                      initialValue: const [0, 1, 5, 15, 30]
                                              .contains(settings
                                                  .trayHibernateAfterMinutes)
                                          ? settings.trayHibernateAfterMinutes
                                          : 5,
                                      decoration: InputDecoration(
                                        labelText: s.clientTrayHibernation,
                                        helperText:
                                            s.clientTrayHibernationDesc,
                                      ),
                                      items: [
                                        DropdownMenuItem(
                                          value: 0,
                                          child:
                                              Text(s.isZh ? '关闭' : 'Off'),
                                        ),
                                        DropdownMenuItem(
                                          value: 1,
                                          child: Text(
                                            s.isZh ? '1 分钟' : '1 min',
                                          ),
                                        ),
                                        DropdownMenuItem(
                                          value: 5,
                                          child: Text(
                                            s.isZh
                                                ? '5 分钟（推荐）'
                                                : '5 min (Recommended)',
                                          ),
                                        ),
                                        DropdownMenuItem(
                                          value: 15,
                                          child: Text(
                                            s.isZh ? '15 分钟' : '15 min',
                                          ),
                                        ),
                                        DropdownMenuItem(
                                          value: 30,
                                          child: Text(
                                            s.isZh ? '30 分钟' : '30 min',
                                          ),
                                        ),
                                      ],
                                      onChanged: (v) {
                                        if (v != null) {
                                          settingsNotifier.updateWith(
                                            (st) => st.copyWith(
                                              trayHibernateAfterMinutes: v,
                                            ),
                                          );
                                        }
                                      },
                                    ),
                                  ],
                                ),
                              ),
                            ],
                            // Self-Hosted Trusted TLS Certificates
                            const SizedBox(height: 16),
                            Divider(height: 1, color: c.separator),
                            const SizedBox(height: 14),
                            Text(
                              s.isZh
                                  ? '自建服务器受信任 TLS 证书'
                                  : 'Self-Hosted Trusted TLS Certificates',
                              style: TextStyle(
                                fontSize: 14,
                                fontWeight: FontWeight.w600,
                                color: c.foreground,
                              ),
                            ),
                            const SizedBox(height: 8),
                            if (trustedCerts.isEmpty)
                              Text(
                                s.isZh
                                    ? '暂无已固定（TOFU）的证书。'
                                    : 'No pinned TLS certificates.',
                                style:
                                    TextStyle(fontSize: 12.5, color: c.muted),
                              )
                            else
                              for (final pin in trustedCerts)
                                Padding(
                                  padding:
                                      const EdgeInsets.symmetric(vertical: 4),
                                  child: Row(
                                    children: [
                                      Icon(
                                        Icons.verified_user_outlined,
                                        size: 16,
                                        color: c.success,
                                      ),
                                      const SizedBox(width: 8),
                                      Expanded(
                                        child: Column(
                                          crossAxisAlignment:
                                              CrossAxisAlignment.start,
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
                                              style:
                                                  BryfoTypography.monoMeta(c),
                                            ),
                                          ],
                                        ),
                                      ),
                                      BryfoButton(
                                        compact: true,
                                        variant: BryfoButtonVariant.ghost,
                                        onPressed: () => store
                                            .removeTrustedCert(pin.hostPort),
                                        label: s.remove,
                                      ),
                                    ],
                                  ),
                                ),
                          ],
                        ),
                      )
                    : const SizedBox.shrink(),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _buildLocalEngineSection(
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

      final mcpUrl =
          snap.mcpUrl ?? 'http://127.0.0.1:${settings.localPort}/mcp';

      return Column(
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

class _SettingsGroupCard extends StatelessWidget {
  const _SettingsGroupCard({
    required this.child,
    this.padding = const EdgeInsets.all(16),
  });

  final Widget child;
  final EdgeInsetsGeometry padding;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final system = c.designSystem;
    final isDark = Theme.of(context).brightness == Brightness.dark;

    final ShapeBorder shape = switch (system) {
      BryfoDesignSystem.liquidGlass => RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(20),
          side: BorderSide(color: c.border, width: 1.0),
        ),
      BryfoDesignSystem.miuix => bryfoSquircleShape(20),
      BryfoDesignSystem.md3e => RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(24),
        ),
    };

    final Color bg = switch (system) {
      BryfoDesignSystem.liquidGlass => c.surfaceSecondary,
      BryfoDesignSystem.miuix => c.surface,
      BryfoDesignSystem.md3e => c.surfaceContainer,
    };

    final List<BoxShadow> shadows = switch (system) {
      BryfoDesignSystem.miuix => isDark
          ? const <BoxShadow>[]
          : <BoxShadow>[
              BoxShadow(
                color: Colors.black.withValues(alpha: 0.03),
                blurRadius: 8,
                offset: const Offset(0, 2),
              ),
            ],
      _ => const <BoxShadow>[],
    };

    return DecoratedBox(
      decoration: ShapeDecoration(
        color: bg,
        shape: shape,
        shadows: shadows,
      ),
      child: Material(
        color: Colors.transparent,
        shape: shape,
        clipBehavior: Clip.antiAlias,
        child: Padding(padding: padding, child: child),
      ),
    );
  }
}

class _AdaptiveSwitchRow extends StatelessWidget {
  const _AdaptiveSwitchRow({
    required this.title,
    this.subtitle,
    required this.value,
    required this.onChanged,
  });

  final String title;
  final String? subtitle;
  final bool value;
  final ValueChanged<bool> onChanged;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return InkWell(
      borderRadius: BorderRadius.circular(12),
      onTap: () => onChanged(!value),
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: 4),
        child: Row(
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    title,
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w500,
                      color: c.foreground,
                    ),
                  ),
                  if (subtitle != null && subtitle!.isNotEmpty) ...[
                    const SizedBox(height: 2),
                    Text(
                      subtitle!,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                ],
              ),
            ),
            const SizedBox(width: 12),
            BryfoAdaptiveSwitch(
              value: value,
              semanticLabel: title,
              onChanged: onChanged,
            ),
          ],
        ),
      ),
    );
  }
}
