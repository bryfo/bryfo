import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../core/l10n/l10n.dart';
import '../../core/platform/app_updater.dart';
import '../../core/platform/update_checker.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// Opens the in-app update dialog displaying release notes, live download
/// progress, SHA-256 integrity status, and native install controls.
Future<void> showAppUpdateDialog(
  BuildContext context, {
  Future<bool> Function(Uri uri)? onOpenUrl,
}) {
  return showDialog<void>(
    context: context,
    barrierDismissible: true,
    builder: (ctx) => AppUpdateDialog(onOpenUrl: onOpenUrl),
  );
}

/// Modal dialog for inspecting, downloading, verifying, and installing a
/// newer Bryfo release directly inside the client.
class AppUpdateDialog extends ConsumerWidget {
  const AppUpdateDialog({
    super.key,
    this.onOpenUrl,
  });

  final Future<bool> Function(Uri uri)? onOpenUrl;

  Future<void> _openExternal(String url) async {
    final uri = Uri.tryParse(url);
    if (uri == null) return;
    if (onOpenUrl != null) {
      await onOpenUrl!(uri);
      return;
    }
    await launchUrl(uri, mode: LaunchMode.externalApplication);
  }

  Future<void> _downloadAndProceed(
    AppUpdaterController ctrl,
    UpdateInstallKind kind,
  ) async {
    final ok = await ctrl.downloadUpdate();
    if (!ok) return;
    // Non-destructive handoffs (Android system installer dialog, macOS DMG mount,
    // Linux .deb Software Center) open immediately after SHA-256 verification.
    // App-terminating desktop replacements (Linux AppImage / Windows setup.exe)
    // pause at `readyToInstall` so the user clicks "Install & Restart" safely.
    if (kind == UpdateInstallKind.androidApk ||
        kind == UpdateInstallKind.macosDmg ||
        kind == UpdateInstallKind.macosZip ||
        kind == UpdateInstallKind.linuxDeb) {
      await ctrl.installDownloadedUpdate();
    }
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final st = ref.watch(appUpdaterProvider);
    final ctrl = ref.read(appUpdaterProvider.notifier);

    final latest = st.latestVersion ?? '';
    final asset = st.selectedAsset;
    final isDownloading = st.phase == AppUpdatePhase.downloading;
    final isVerifying = st.phase == AppUpdatePhase.verifying;
    final isInstalling = st.phase == AppUpdatePhase.installing;

    return Dialog(
      backgroundColor: c.overlay,
      insetPadding: const EdgeInsets.all(20),
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(c.cardRadius),
        side: c.structuralBorder(),
      ),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 500),
        child: Padding(
          padding: const EdgeInsets.all(20),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Header
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Container(
                    width: 36,
                    height: 36,
                    decoration: BoxDecoration(
                      color: c.accentSoft,
                      borderRadius: BorderRadius.circular(c.radius),
                    ),
                    child: Icon(
                      Icons.system_update_alt_rounded,
                      size: 20,
                      color: c.accentSoftForeground,
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          s.isZh
                              ? '发现新版本 v$latest'
                              : 'Update Available: v$latest',
                          style: TextStyle(
                            fontSize: 15,
                            fontWeight: FontWeight.w700,
                            color: c.foreground,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          st.currentVersion.isNotEmpty
                              ? 'v${st.currentVersion} → v$latest'
                              : 'v$latest',
                          style: BryfoTypography.metaCaption(c),
                        ),
                      ],
                    ),
                  ),
                  IconButton(
                    tooltip: s.close,
                    onPressed: isInstalling
                        ? null
                        : () {
                            ctrl.dismissPromptForSession();
                            Navigator.of(context).pop();
                          },
                    icon: Icon(Icons.close_rounded, size: 18, color: c.muted),
                    visualDensity: VisualDensity.compact,
                  ),
                ],
              ),

              if (asset != null) ...[
                const SizedBox(height: 12),
                Container(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 12,
                    vertical: 9,
                  ),
                  decoration: BoxDecoration(
                    color: c.surfaceSecondary,
                    borderRadius: BorderRadius.circular(c.radius),
                    border: Border.fromBorderSide(c.secondaryBorder()),
                  ),
                  child: Row(
                    children: [
                      Icon(
                        _iconForInstallKind(st.installKind),
                        size: 16,
                        color: c.accent,
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              asset.name,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(
                                fontSize: 12.5,
                                fontWeight: FontWeight.w600,
                                color: c.foreground,
                              ),
                            ),
                            Text(
                              _subtitleForAsset(asset, st.installKind, s),
                              style: BryfoTypography.metaCaption(c),
                            ),
                          ],
                        ),
                      ),
                      if (st.checksumAsset != null)
                        BryfoTagPill(
                          label: st.checksumVerified
                              ? (s.isZh ? 'SHA-256 已校验' : 'SHA-256 verified')
                              : 'SHA-256',
                          tone: st.checksumVerified ? c.success : c.muted,
                        ),
                    ],
                  ),
                ),
              ],

              // Release notes
              if (st.notes != null && st.notes!.trim().isNotEmpty) ...[
                const SizedBox(height: 12),
                Text(
                  s.isZh ? '更新内容' : 'Release Notes',
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: c.muted,
                  ),
                ),
                const SizedBox(height: 6),
                ConstrainedBox(
                  constraints: const BoxConstraints(maxHeight: 200),
                  child: Container(
                    padding: const EdgeInsets.all(10),
                    decoration: BoxDecoration(
                      color: c.surfaceSecondary,
                      borderRadius: BorderRadius.circular(c.radius),
                      border: Border.fromBorderSide(c.secondaryBorder()),
                    ),
                    child: SingleChildScrollView(
                      child: MarkdownContent(content: st.notes!.trim()),
                    ),
                  ),
                ),
              ],

              // Dynamic transfer / verify / install status section
              const SizedBox(height: 14),
              _buildPhaseStatus(st, c, s),

              const SizedBox(height: 16),

              // Footer actions
              Wrap(
                alignment: WrapAlignment.spaceBetween,
                crossAxisAlignment: WrapCrossAlignment.center,
                spacing: 8,
                runSpacing: 8,
                children: [
                  Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (!isDownloading && !isVerifying && !isInstalling)
                        BryfoButton(
                          compact: true,
                          variant: BryfoButtonVariant.ghost,
                          onPressed: () async {
                            await ctrl.skipLatestVersion();
                            if (context.mounted) Navigator.of(context).pop();
                          },
                          label: s.isZh ? '跳过此版本' : 'Skip version',
                        ),
                      if (st.releaseUrl != null && st.releaseUrl!.isNotEmpty)
                        BryfoButton(
                          compact: true,
                          variant: BryfoButtonVariant.ghost,
                          icon: Icons.open_in_new_rounded,
                          onPressed: () => _openExternal(st.releaseUrl!),
                          label: s.isZh ? '发布页' : 'Release page',
                        ),
                    ],
                  ),
                  Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (isDownloading)
                        BryfoButton(
                          compact: true,
                          variant: BryfoButtonVariant.secondary,
                          onPressed: ctrl.cancelDownload,
                          label: s.cancel,
                        )
                      else if (!isInstalling)
                        BryfoButton(
                          compact: true,
                          variant: BryfoButtonVariant.ghost,
                          onPressed: () {
                            ctrl.dismissPromptForSession();
                            Navigator.of(context).pop();
                          },
                          label: s.isZh ? '稍后' : 'Later',
                        ),
                      const SizedBox(width: 8),
                      _buildPrimaryButton(st, ctrl, s),
                    ],
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildPhaseStatus(AppUpdateState st, BryfoColors c, AppStrings s) {
    switch (st.phase) {
      case AppUpdatePhase.downloading:
        final pct = st.progress != null
            ? '${(st.progress! * 100).toStringAsFixed(0)}%'
            : '';
        final transferred = st.totalBytes > 0
            ? '${formatUpdateBytes(st.receivedBytes)} / ${formatUpdateBytes(st.totalBytes)}'
            : formatUpdateBytes(st.receivedBytes);
        final speed = st.bytesPerSecond > 0
            ? ' · ${formatUpdateBytes(st.bytesPerSecond.round())}/s'
            : '';
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            ClipRRect(
              borderRadius: BorderRadius.circular(4),
              child: LinearProgressIndicator(
                value: st.progress,
                minHeight: 6,
                backgroundColor: c.surfaceTertiary,
                valueColor: AlwaysStoppedAnimation<Color>(c.accent),
              ),
            ),
            const SizedBox(height: 6),
            Row(
              mainAxisAlignment: MainAxisAlignment.spaceBetween,
              children: [
                Text(
                  s.isZh ? '正在下载更新包…' : 'Downloading update…',
                  style: TextStyle(fontSize: 12, color: c.foreground),
                ),
                Text(
                  '$pct  $transferred$speed',
                  style: BryfoTypography.metaCaption(c),
                ),
              ],
            ),
          ],
        );

      case AppUpdatePhase.verifying:
        return Row(
          children: [
            SizedBox(
              width: 14,
              height: 14,
              child: CircularProgressIndicator(strokeWidth: 2, color: c.accent),
            ),
            const SizedBox(width: 8),
            Text(
              s.isZh
                  ? '正在校验 SHA-256 文件完整性…'
                  : 'Verifying SHA-256 checksum…',
              style: TextStyle(fontSize: 12.5, color: c.foreground),
            ),
          ],
        );

      case AppUpdatePhase.readyToInstall:
        return Container(
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(
            color: c.successSoft,
            borderRadius: BorderRadius.circular(c.radius),
          ),
          child: Row(
            children: [
              Icon(
                Icons.verified_outlined,
                size: 16,
                color: c.successSoftForeground,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  st.checksumVerified
                      ? (s.isZh
                          ? '更新包已下载并通过 SHA-256 完整性校验，可立即安装。'
                          : 'Package downloaded and SHA-256 verified. Ready to install.')
                      : (s.isZh
                          ? '更新包已下载完成，可立即安装。'
                          : 'Package downloaded and ready to install.'),
                  style: TextStyle(
                    fontSize: 12,
                    color: c.successSoftForeground,
                  ),
                ),
              ),
            ],
          ),
        );

      case AppUpdatePhase.needsInstallPermission:
        return Container(
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(
            color: c.warningSoft,
            borderRadius: BorderRadius.circular(c.radius),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Icon(
                Icons.security_rounded,
                size: 16,
                color: c.warningSoftForeground,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  s.isZh
                      ? 'Android 需要允许 Bryfo「安装未知应用」权限后才能直接升级。开启后返回应用将自动继续安装。'
                      : 'Android requires enabling "Install unknown apps" for Bryfo. Return to Bryfo after enabling to resume installation automatically.',
                  style: TextStyle(
                    fontSize: 12,
                    color: c.warningSoftForeground,
                  ),
                ),
              ),
            ],
          ),
        );

      case AppUpdatePhase.installing:
        return Row(
          children: [
            SizedBox(
              width: 14,
              height: 14,
              child: CircularProgressIndicator(strokeWidth: 2, color: c.accent),
            ),
            const SizedBox(width: 8),
            Text(
              s.isZh ? '正在启动安装程序…' : 'Launching installer…',
              style: TextStyle(fontSize: 12.5, color: c.foreground),
            ),
          ],
        );

      case AppUpdatePhase.installerLaunched:
        return Container(
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(
            color: c.successSoft,
            borderRadius: BorderRadius.circular(c.radius),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Icon(
                Icons.check_circle_outline_rounded,
                size: 16,
                color: c.successSoftForeground,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  _launchedHint(st.installKind, st.statusDetail, s),
                  style: TextStyle(
                    fontSize: 12,
                    color: c.successSoftForeground,
                  ),
                ),
              ),
            ],
          ),
        );

      case AppUpdatePhase.error:
        return BryfoErrorBanner(
          message: st.errorMessage ?? s.unknownError,
        );

      case AppUpdatePhase.idle:
      case AppUpdatePhase.checking:
      case AppUpdatePhase.upToDate:
      case AppUpdatePhase.available:
        return const SizedBox.shrink();
    }
  }

  Widget _buildPrimaryButton(
    AppUpdateState st,
    AppUpdaterController ctrl,
    AppStrings s,
  ) {
    if (!st.canDownloadInApp) {
      return BryfoButton(
        compact: true,
        variant: BryfoButtonVariant.primary,
        icon: Icons.open_in_new_rounded,
        onPressed: st.releaseUrl == null
            ? null
            : () => _openExternal(st.releaseUrl!),
        label: s.isZh ? '前往下载页' : 'Open Release Page',
      );
    }

    switch (st.phase) {
      case AppUpdatePhase.downloading:
      case AppUpdatePhase.verifying:
      case AppUpdatePhase.installing:
        return BryfoButton(
          compact: true,
          variant: BryfoButtonVariant.primary,
          loading: true,
          onPressed: null,
          label: st.phase == AppUpdatePhase.verifying
              ? (s.isZh ? '校验中…' : 'Verifying…')
              : (s.isZh ? '处理中…' : 'Working…'),
        );

      case AppUpdatePhase.readyToInstall:
        final restartsApp = st.installKind == UpdateInstallKind.linuxAppImage ||
            st.installKind == UpdateInstallKind.windowsInstaller;
        return BryfoButton(
          compact: true,
          variant: BryfoButtonVariant.primary,
          icon: restartsApp
              ? Icons.restart_alt_rounded
              : Icons.install_mobile_rounded,
          onPressed: () => unawaited(ctrl.installDownloadedUpdate()),
          label: restartsApp
              ? (s.isZh ? '立即安装并重启' : 'Install & Restart')
              : (s.isZh ? '立即安装' : 'Install Now'),
        );

      case AppUpdatePhase.needsInstallPermission:
        return BryfoButton(
          compact: true,
          variant: BryfoButtonVariant.primary,
          icon: Icons.settings_outlined,
          onPressed: () => unawaited(ctrl.openAndroidInstallPermissionSettings()),
          label: s.isZh ? '前往开启安装权限' : 'Allow Unknown Apps',
        );

      case AppUpdatePhase.installerLaunched:
        return BryfoButton(
          compact: true,
          variant: BryfoButtonVariant.primary,
          icon: Icons.install_desktop_rounded,
          onPressed: () => unawaited(ctrl.installDownloadedUpdate()),
          label: s.isZh ? '重新打开安装程序' : 'Reopen Installer',
        );

      case AppUpdatePhase.error:
        return BryfoButton(
          compact: true,
          variant: BryfoButtonVariant.primary,
          icon: Icons.refresh_rounded,
          onPressed: () =>
              unawaited(_downloadAndProceed(ctrl, st.installKind)),
          label: s.retry,
        );

      case AppUpdatePhase.idle:
      case AppUpdatePhase.checking:
      case AppUpdatePhase.upToDate:
      case AppUpdatePhase.available:
        return BryfoButton(
          compact: true,
          variant: BryfoButtonVariant.primary,
          icon: Icons.download_rounded,
          onPressed: () => unawaited(_downloadAndProceed(ctrl, st.installKind)),
          label: s.isZh ? '下载并更新' : 'Download & Update',
        );
    }
  }

  static IconData _iconForInstallKind(UpdateInstallKind kind) => switch (kind) {
    UpdateInstallKind.androidApk => Icons.android_rounded,
    UpdateInstallKind.linuxAppImage ||
    UpdateInstallKind.linuxDeb ||
    UpdateInstallKind.linuxTarGz => Icons.terminal_rounded,
    UpdateInstallKind.windowsInstaller ||
    UpdateInstallKind.windowsPortable => Icons.desktop_windows_outlined,
    UpdateInstallKind.macosDmg ||
    UpdateInstallKind.macosZip => Icons.laptop_mac_rounded,
    UpdateInstallKind.externalReleasePage => Icons.open_in_new_rounded,
  };

  static String _subtitleForAsset(
    ReleaseAsset asset,
    UpdateInstallKind kind,
    AppStrings s,
  ) {
    final sizeText =
        asset.sizeBytes > 0 ? '${formatUpdateBytes(asset.sizeBytes)} · ' : '';
    final modeText = switch (kind) {
      UpdateInstallKind.androidApk =>
        s.isZh ? '应用内下载并调起系统安装器' : 'In-app APK download & native installer',
      UpdateInstallKind.linuxAppImage =>
        s.isZh ? '下载后自动替换 AppImage 并重启' : 'Atomic AppImage replace & relaunch',
      UpdateInstallKind.linuxDeb =>
        s.isZh ? '下载后打开系统软件包安装器' : 'Download & open system package installer',
      UpdateInstallKind.linuxTarGz =>
        s.isZh ? '下载并定位压缩包目录' : 'Download & reveal archive folder',
      UpdateInstallKind.windowsInstaller =>
        s.isZh ? '下载后自动启动安装向导' : 'Download & launch Setup installer',
      UpdateInstallKind.windowsPortable =>
        s.isZh ? '下载并在资源管理器中定位' : 'Download & reveal in Explorer',
      UpdateInstallKind.macosDmg =>
        s.isZh ? '下载并自动挂载 DMG 镜像' : 'Download & mount macOS DMG',
      UpdateInstallKind.macosZip =>
        s.isZh ? '下载并在访达中打开' : 'Download & open in Finder',
      UpdateInstallKind.externalReleasePage =>
        s.isZh ? '前往发布页手动下载' : 'Download from release page',
    };
    return '$sizeText$modeText';
  }

  static String _launchedHint(
    UpdateInstallKind kind,
    String? path,
    AppStrings s,
  ) {
    return switch (kind) {
      UpdateInstallKind.androidApk => s.isZh
          ? '已调起 Android 系统安装器，请按系统提示确认覆盖安装。'
          : 'Android package installer opened. Confirm the prompt to complete the update.',
      UpdateInstallKind.macosDmg => s.isZh
          ? '已挂载 DMG 镜像，请将 Bryfo 拖入 Applications 文件夹替换旧版本后重新打开。'
          : 'DMG mounted. Drag Bryfo into Applications to replace the previous version.',
      UpdateInstallKind.linuxDeb => s.isZh
          ? '已打开 .deb 安装包${path != null ? '（$path）' : ''}，按系统安装器提示完成升级。'
          : 'Opened .deb package${path != null ? ' ($path)' : ''}. Follow your system installer to finish.',
      UpdateInstallKind.linuxAppImage => s.isZh
          ? '更新包已准备就绪${path != null ? '：$path' : ''}。'
          : 'Updated AppImage ready${path != null ? ': $path' : ''}.',
      UpdateInstallKind.windowsInstaller => s.isZh
          ? '已启动 Windows 安装向导，请按提示完成升级。'
          : 'Windows installer launched. Follow the setup wizard to finish.',
      _ => s.isZh
          ? '更新包已保存${path != null ? '：$path' : ''}。'
          : 'Update package saved${path != null ? ': $path' : ''}.',
    };
  }
}

/// Compact inline update status banner rendered inside Client Settings,
/// sharing live download/verify/install state with [AppUpdateDialog].
class AppUpdateStatusCard extends ConsumerWidget {
  const AppUpdateStatusCard({
    super.key,
    this.onOpenUrl,
  });

  final Future<bool> Function(Uri uri)? onOpenUrl;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final st = ref.watch(appUpdaterProvider);
    final ctrl = ref.read(appUpdaterProvider.notifier);

    if (st.phase == AppUpdatePhase.idle || st.phase == AppUpdatePhase.checking) {
      return const SizedBox.shrink();
    }

    if (st.phase == AppUpdatePhase.upToDate) {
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

    if (st.phase == AppUpdatePhase.error && st.latestVersion == null) {
      return BryfoErrorBanner(
        message: st.errorMessage ?? s.unknownError,
      );
    }

    final latest = st.latestVersion ?? '';
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: c.accentSoft,
        borderRadius: BorderRadius.circular(c.radius),
        border: Border.all(color: c.accent.withValues(alpha: 0.25)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(
                Icons.system_update_alt_rounded,
                size: 16,
                color: c.accentSoftForeground,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  s.isZh
                      ? '发现新版本 v$latest'
                      : 'New version available: v$latest',
                  style: TextStyle(
                    fontSize: 12.5,
                    fontWeight: FontWeight.w600,
                    color: c.accentSoftForeground,
                  ),
                ),
              ),
              BryfoButton(
                compact: true,
                variant: BryfoButtonVariant.ghost,
                onPressed: () =>
                    showAppUpdateDialog(context, onOpenUrl: onOpenUrl),
                label: s.isZh ? '更新详情' : 'Details',
              ),
            ],
          ),
          if (st.selectedAsset != null) ...[
            const SizedBox(height: 4),
            Text(
              '${st.selectedAsset!.name}${st.selectedAsset!.sizeBytes > 0 ? ' · ${formatUpdateBytes(st.selectedAsset!.sizeBytes)}' : ''}',
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: BryfoTypography.metaCaption(c),
            ),
          ],
          if (st.phase == AppUpdatePhase.downloading) ...[
            const SizedBox(height: 8),
            ClipRRect(
              borderRadius: BorderRadius.circular(4),
              child: LinearProgressIndicator(
                value: st.progress,
                minHeight: 5,
                backgroundColor: c.surface,
                valueColor: AlwaysStoppedAnimation<Color>(c.accent),
              ),
            ),
            const SizedBox(height: 6),
            Row(
              mainAxisAlignment: MainAxisAlignment.spaceBetween,
              children: [
                Text(
                  '${st.progress != null ? '${(st.progress! * 100).toStringAsFixed(0)}% · ' : ''}${formatUpdateBytes(st.receivedBytes)}${st.totalBytes > 0 ? ' / ${formatUpdateBytes(st.totalBytes)}' : ''}',
                  style: BryfoTypography.metaCaption(c),
                ),
                BryfoButton(
                  compact: true,
                  variant: BryfoButtonVariant.ghost,
                  onPressed: ctrl.cancelDownload,
                  label: s.cancel,
                ),
              ],
            ),
          ] else if (st.phase == AppUpdatePhase.verifying) ...[
            const SizedBox(height: 8),
            Text(
              s.isZh ? '正在校验 SHA-256 完整性…' : 'Verifying SHA-256…',
              style: TextStyle(fontSize: 12, color: c.accentSoftForeground),
            ),
          ] else if (st.phase == AppUpdatePhase.error &&
              st.errorMessage != null) ...[
            const SizedBox(height: 8),
            BryfoErrorBanner(message: st.errorMessage!),
          ],
          if (st.phase != AppUpdatePhase.downloading &&
              st.phase != AppUpdatePhase.verifying) ...[
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 6,
              children: [
                if (st.phase == AppUpdatePhase.readyToInstall)
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.primary,
                    icon: Icons.install_desktop_rounded,
                    onPressed: () =>
                        unawaited(ctrl.installDownloadedUpdate()),
                    label: (st.installKind == UpdateInstallKind.linuxAppImage ||
                            st.installKind ==
                                UpdateInstallKind.windowsInstaller)
                        ? (s.isZh ? '立即安装并重启' : 'Install & Restart')
                        : (s.isZh ? '立即安装' : 'Install Now'),
                  )
                else if (st.phase == AppUpdatePhase.needsInstallPermission)
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.primary,
                    icon: Icons.settings_outlined,
                    onPressed: () => unawaited(
                      ctrl.openAndroidInstallPermissionSettings(),
                    ),
                    label: s.isZh ? '前往开启安装权限' : 'Allow Unknown Apps',
                  )
                else if (st.canDownloadInApp)
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.primary,
                    icon: Icons.download_rounded,
                    onPressed: () => showAppUpdateDialog(
                      context,
                      onOpenUrl: onOpenUrl,
                    ),
                    label: s.isZh ? '下载并更新' : 'Download & Update',
                  )
                else if (st.releaseUrl != null)
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.primary,
                    onPressed: () async {
                      final uri = Uri.tryParse(st.releaseUrl!);
                      if (uri == null) return;
                      if (onOpenUrl != null) {
                        await onOpenUrl!(uri);
                      } else {
                        await launchUrl(
                          uri,
                          mode: LaunchMode.externalApplication,
                        );
                      }
                    },
                    label: s.isZh ? '前往下载页' : 'Release notes',
                  ),
              ],
            ),
          ],
        ],
      ),
    );
  }
}
