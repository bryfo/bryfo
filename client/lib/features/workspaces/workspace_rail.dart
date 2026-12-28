import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';

/// Fixed width of the vertical desktop workspace rail.
const double kWorkspaceRailWidth = 56.0;

/// Per-workspace unread badge counts surfaced in the rail and switcher dialog.
class WorkspaceUnreadCountsNotifier extends Notifier<Map<String, int>> {
  @override
  Map<String, int> build() => const {};

  void setCount(String workspaceId, int count) {
    final clamped = count < 0 ? 0 : count;
    if (state[workspaceId] == clamped) return;
    state = {...state, workspaceId: clamped};
  }

  void setCounts(Map<String, int> next) {
    state = Map.unmodifiable(next);
  }

  void clear(String workspaceId) {
    if (!state.containsKey(workspaceId)) return;
    final copy = Map<String, int>.from(state)..remove(workspaceId);
    state = Map.unmodifiable(copy);
  }
}

final workspaceUnreadCountsProvider =
    NotifierProvider<WorkspaceUnreadCountsNotifier, Map<String, int>>(
  WorkspaceUnreadCountsNotifier.new,
);

/// Determines whether the vertical workspace rail should be visible.
bool shouldShowWorkspaceRail(
  ClientSettings settings,
  List<WorkspaceConfig> workspaces,
) {
  return settings.railMode == 'always' || workspaces.length > 1;
}

/// 56px vertical desktop workspace rail displaying connected workspaces, active
/// 3px left accent indicator, tabular unread badges, quick Local launcher,
/// add/switch trigger, reload, and settings controls.
class WorkspaceRail extends ConsumerWidget {
  const WorkspaceRail({
    super.key,
    this.workspaces,
    this.activeWorkspaceId,
    this.unreadCounts,
    required this.onSelectWorkspace,
    required this.onOpenSwitcher,
    this.onQuickLocal,
    this.onReload,
    this.onOpenSettings,
    this.strings,
  });

  final List<WorkspaceConfig>? workspaces;
  final String? activeWorkspaceId;
  final Map<String, int>? unreadCounts;
  final ValueChanged<WorkspaceConfig> onSelectWorkspace;
  final VoidCallback onOpenSwitcher;
  final VoidCallback? onQuickLocal;
  final VoidCallback? onReload;
  final VoidCallback? onOpenSettings;
  final AppStrings? strings;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final c = context.bryfo;
    final s = strings ?? AppStrings.maybeOf(context);
    final watchedWorkspaces = ref.watch(workspacesProvider);
    final list = workspaces ?? watchedWorkspaces;
    final activeId = activeWorkspaceId ?? ref.watch(activeWorkspaceProvider)?.id;
    final watchedCounts = ref.watch(workspaceUnreadCountsProvider);
    final counts = unreadCounts ?? watchedCounts;
    final hasLocal = list.any((w) => w.isLocal);

    return Container(
      width: kWorkspaceRailWidth,
      decoration: BoxDecoration(
        color: c.surfaceSecondary,
        border: Border(
          right: BorderSide(color: c.separator, width: 1.0),
        ),
      ),
      child: Column(
        children: [
          const SizedBox(height: 8),
          Expanded(
            child: ListView.separated(
              padding: const EdgeInsets.symmetric(vertical: 4),
              itemCount: list.length,
              separatorBuilder: (_, _) => const SizedBox(height: 6),
              itemBuilder: (context, index) {
                final ws = list[index];
                final unread = counts[ws.id] ?? 0;
                return _RailWorkspaceTile(
                  workspace: ws,
                  selected: ws.id == activeId,
                  unreadCount: unread,
                  onTap: () => onSelectWorkspace(ws),
                );
              },
            ),
          ),
          Divider(color: c.separator, height: 1, indent: 12, endIndent: 12),
          const SizedBox(height: 6),
          if (!hasLocal && onQuickLocal != null) ...[
            _RailActionButton(
              icon: Icons.storage_outlined,
              tooltip: s.workspaceLocalTitle,
              onPressed: onQuickLocal,
            ),
            const SizedBox(height: 4),
          ],
          _RailActionButton(
            icon: Icons.add_rounded,
            tooltip: '${s.workspaceAdd} / ${s.workspaceSwitcher}',
            onPressed: onOpenSwitcher,
          ),
          if (onReload != null) ...[
            const SizedBox(height: 4),
            _RailActionButton(
              icon: Icons.refresh_rounded,
              tooltip: s.refresh,
              onPressed: onReload,
            ),
          ],
          if (onOpenSettings != null) ...[
            const SizedBox(height: 4),
            _RailActionButton(
              icon: Icons.settings_outlined,
              tooltip: s.settingsTitle,
              onPressed: onOpenSettings,
            ),
          ],
          const SizedBox(height: 10),
        ],
      ),
    );
  }
}

class _RailWorkspaceTile extends StatelessWidget {
  const _RailWorkspaceTile({
    required this.workspace,
    required this.selected,
    required this.unreadCount,
    required this.onTap,
  });

  final WorkspaceConfig workspace;
  final bool selected;
  final int unreadCount;
  final VoidCallback onTap;

  IconData _kindIcon() => switch (workspace.kind) {
        WorkspaceKind.local => Icons.storage_rounded,
        WorkspaceKind.cloud => Icons.cloud_outlined,
        WorkspaceKind.selfHosted => Icons.dns_outlined,
      };

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final badgeText = unreadCount > 99 ? '99+' : '$unreadCount';
    final kindLabel = switch (workspace.kind) {
      WorkspaceKind.local => 'Local',
      WorkspaceKind.cloud => 'Cloud',
      WorkspaceKind.selfHosted => 'Self-hosted',
    };

    return Tooltip(
      message: '${workspace.name} ($kindLabel)\n${workspace.baseUrl}',
      waitDuration: const Duration(milliseconds: 250),
      child: SizedBox(
        height: 42,
        child: Stack(
          alignment: Alignment.center,
          children: [
            // Active 3px left accent indicator bar (DESIGN.md rule)
            if (selected)
              Positioned(
                left: 0,
                top: 7,
                bottom: 7,
                child: Container(
                  width: 3,
                  decoration: BoxDecoration(
                    color: c.accent,
                    borderRadius: const BorderRadius.horizontal(
                      right: Radius.circular(2),
                    ),
                  ),
                ),
              ),
            Material(
              color: Colors.transparent,
              child: InkWell(
                onTap: onTap,
                borderRadius: BorderRadius.circular(c.buttonRadius),
                child: Container(
                  width: 36,
                  height: 36,
                  decoration: BoxDecoration(
                    color: selected ? c.activePillBg : c.surface,
                    borderRadius: BorderRadius.circular(c.buttonRadius),
                    border: Border.all(
                      color: selected
                          ? c.activePillBorder
                          : c.border.withValues(alpha: c.borderWidth > 1 ? 0.3 : 0.7),
                      width: 1.0,
                    ),
                  ),
                  child: Icon(
                    _kindIcon(),
                    size: 18,
                    color: selected ? c.accentSoftForeground : c.muted,
                  ),
                ),
              ),
            ),
            if (unreadCount > 0)
              Positioned(
                right: 4,
                top: 1,
                child: Container(
                  constraints: const BoxConstraints(minWidth: 17, minHeight: 16),
                  padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 1),
                  alignment: Alignment.center,
                  decoration: BoxDecoration(
                    color: c.accent,
                    borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 9),
                    border: Border.all(color: c.surfaceSecondary, width: 1.5),
                  ),
                  child: Text(
                    badgeText,
                    style: const TextStyle(
                      fontSize: BryfoTypography.minFontSize,
                      height: 1.0,
                      fontWeight: FontWeight.w700,
                      fontFeatures: BryfoTypography.tabularNums,
                    ).copyWith(color: c.accentForeground),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _RailActionButton extends StatelessWidget {
  const _RailActionButton({
    required this.icon,
    required this.tooltip,
    required this.onPressed,
  });

  final IconData icon;
  final String tooltip;
  final VoidCallback? onPressed;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Tooltip(
      message: tooltip,
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          onTap: onPressed,
          borderRadius: BorderRadius.circular(c.buttonRadius),
          child: SizedBox(
            width: 36,
            height: 34,
            child: Icon(icon, size: 18, color: c.muted),
          ),
        ),
      ),
    );
  }
}
