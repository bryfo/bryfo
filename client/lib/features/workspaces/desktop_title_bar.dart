import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/workspace_models.dart';
import '../../core/platform/desktop_window_manager.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// Height of the custom frameless desktop title bar.
const double kDesktopTitleBarHeight = 36.0;

/// Platform desktop window manager provider (overridden in desktop `main.dart`).
final desktopWindowManagerProvider = Provider<DesktopWindowManager?>((ref) {
  return null;
});

/// 36px custom frameless desktop title bar with native drag handle, macOS
/// traffic-light clearance (left) or Linux/Windows window controls (right),
/// brand mark, clickable active workspace pill, centered 3-design-system
/// hot-switcher, reload, and settings buttons.
class DesktopTitleBar extends ConsumerWidget implements PreferredSizeWidget {
  const DesktopTitleBar({
    super.key,
    this.workspace,
    this.windowManager,
    this.designSystem,
    this.onDesignSystemChanged,
    this.onOpenWorkspaceSwitcher,
    this.onReload,
    this.onOpenSettings,
    this.trailing,
    this.forceMacLayout,
    this.strings,
  });

  final WorkspaceConfig? workspace;
  final DesktopWindowManager? windowManager;
  final BryfoDesignSystem? designSystem;
  final ValueChanged<BryfoDesignSystem>? onDesignSystemChanged;
  final VoidCallback? onOpenWorkspaceSwitcher;
  final VoidCallback? onReload;
  final VoidCallback? onOpenSettings;
  final Widget? trailing;

  /// Optional override for tests to verify macOS vs Linux/Windows controls.
  final bool? forceMacLayout;
  final AppStrings? strings;

  @override
  Size get preferredSize => const Size.fromHeight(kDesktopTitleBarHeight);

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final c = context.bryfo;
    final s = strings ?? AppStrings.maybeOf(context);
    final active = workspace ?? ref.watch(activeWorkspaceProvider);
    final wm = windowManager ?? ref.watch(desktopWindowManagerProvider);
    final isMac = forceMacLayout ?? (!kIsWeb && Platform.isMacOS);

    return Material(
      color: c.background,
      child: SizedBox(
        height: kDesktopTitleBarHeight,
        child: LayoutBuilder(
          builder: (context, constraints) {
            final width = constraints.maxWidth;

            return Row(
              children: [
                if (isMac)
                  const SizedBox(width: 76)
                else
                  const SizedBox(width: 12),
                const BryfoLogo(size: 18),
                const SizedBox(width: 7),
                Text(
                  'Bryfo',
                  style: TextStyle(
                    fontSize: 12.5,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                    letterSpacing: -0.2,
                  ),
                ),
                if (active != null) ...[
                  const SizedBox(width: 10),
                  _ActiveWorkspacePill(
                    workspace: active,
                    onTap: onOpenWorkspaceSwitcher,
                    strings: s,
                    maxWidth: width < 820 ? 150 : 220,
                  ),
                ],
                // Draggable empty space filling remaining bar width
                Expanded(
                  child: GestureDetector(
                    behavior: HitTestBehavior.translucent,
                    onPanStart: (_) => wm?.startDragging(),
                    onDoubleTap: () => wm?.toggleMaximize(),
                    child: const SizedBox.expand(),
                  ),
                ),
                if (trailing != null) ...[
                  trailing!,
                  const SizedBox(width: 2),
                ],
                if (onReload != null)
                  _TitleBarIconButton(
                    icon: Icons.refresh_rounded,
                    tooltip: s.refresh,
                    onPressed: onReload,
                  ),
                if (onOpenSettings != null)
                  _TitleBarIconButton(
                    icon: Icons.settings_outlined,
                    tooltip: s.settingsTitle,
                    onPressed: onOpenSettings,
                  ),
                if (!isMac && wm != null) ...[
                  Container(
                    width: 1,
                    height: 14,
                    margin: const EdgeInsets.symmetric(horizontal: 4),
                    color: c.separator.withValues(alpha: 0.7),
                  ),
                  _TitleBarIconButton(
                    icon: Icons.remove_rounded,
                    tooltip: s.isZh ? '最小化' : 'Minimize',
                    onPressed: wm.minimize,
                  ),
                  _TitleBarIconButton(
                    icon: Icons.crop_square_rounded,
                    tooltip: s.isZh ? '最大化 / 还原' : 'Maximize / Restore',
                    iconSize: 13,
                    onPressed: wm.toggleMaximize,
                  ),
                  _TitleBarIconButton(
                    icon: Icons.close_rounded,
                    tooltip: s.close,
                    isClose: true,
                    onPressed: () {
                      if (wm.closeToTray) {
                        wm.hideToTray();
                      } else {
                        wm.quit();
                      }
                    },
                  ),
                ],
                const SizedBox(width: 6),
              ],
            );
          },
        ),
      ),
    );
  }
}

class _ActiveWorkspacePill extends StatelessWidget {
  const _ActiveWorkspacePill({
    required this.workspace,
    required this.onTap,
    required this.strings,
    this.maxWidth = 220,
  });

  final WorkspaceConfig workspace;
  final VoidCallback? onTap;
  final AppStrings strings;
  final double maxWidth;

  Color _dotColor(BryfoColors c) => switch (workspace.kind) {
        WorkspaceKind.local => c.success,
        WorkspaceKind.cloud => c.accent,
        WorkspaceKind.selfHosted => c.muted,
      };

  String _kindTag() => switch (workspace.kind) {
        WorkspaceKind.local => strings.isZh ? '本地' : 'Local',
        WorkspaceKind.cloud => strings.isZh ? '云端' : 'Cloud',
        WorkspaceKind.selfHosted => strings.isZh ? '自托管' : 'Self-hosted',
      };

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final pillRadius = switch (c.designSystem) {
      BryfoDesignSystem.md3e => 999.0,
      BryfoDesignSystem.miuix => 10.0,
      BryfoDesignSystem.liquidGlass => 999.0,
    };

    return Tooltip(
      message: '${workspace.name} · ${workspace.baseUrl}',
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(pillRadius),
          child: Container(
            height: 24,
            constraints: BoxConstraints(maxWidth: maxWidth),
            padding: const EdgeInsets.symmetric(horizontal: 9),
            decoration: BoxDecoration(
              color: c.surface,
              borderRadius: BorderRadius.circular(pillRadius),
              border: c.designSystem == BryfoDesignSystem.liquidGlass
                  ? Border.all(
                      color: c.border.withValues(alpha: 0.65),
                      width: 0.8,
                    )
                  : null,
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                BryfoStatusDot(color: _dotColor(c), size: 6),
                const SizedBox(width: 6),
                Flexible(
                  child: Text(
                    workspace.name,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 11.5,
                      fontWeight: FontWeight.w500,
                      color: c.foreground,
                    ),
                  ),
                ),
                const SizedBox(width: 5),
                Text(
                  _kindTag(),
                  style: BryfoTypography.metaCaption(c),
                ),
                const SizedBox(width: 2),
                Icon(
                  Icons.unfold_more_rounded,
                  size: 13,
                  color: c.muted,
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _TitleBarIconButton extends StatelessWidget {
  const _TitleBarIconButton({
    required this.icon,
    required this.tooltip,
    required this.onPressed,
    this.iconSize = 15,
    this.isClose = false,
  });

  final IconData icon;
  final String tooltip;
  final VoidCallback? onPressed;
  final double iconSize;
  final bool isClose;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Tooltip(
      message: tooltip,
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          onTap: onPressed,
          hoverColor: isClose ? c.danger.withValues(alpha: 0.16) : null,
          borderRadius: BorderRadius.circular(8),
          child: SizedBox(
            width: 30,
            height: 26,
            child: Icon(
              icon,
              size: iconSize,
              color: isClose ? c.foreground : c.muted,
            ),
          ),
        ),
      ),
    );
  }
}
