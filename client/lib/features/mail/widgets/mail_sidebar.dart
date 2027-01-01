import 'package:material_ui/material_ui.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';
import '../state/mail_state.dart';

/// Parses a `#RRGGBB` hex string into a [Color], falling back to [fallback].
Color parseMailHexColor(String? raw, Color fallback) {
  if (raw == null) return fallback;
  final hex = raw.trim().replaceFirst('#', '');
  if (hex.length == 6) {
    final parsed = int.tryParse('FF$hex', radix: 16);
    if (parsed != null) return Color(parsed);
  } else if (hex.length == 8) {
    final parsed = int.tryParse(hex, radix: 16);
    if (parsed != null) return Color(parsed);
  }
  return fallback;
}

/// Adaptive mail workspace sidebar tuned across `Liquid Glass`, `MIUIX`, and
/// `MD3E`.
///
/// Keeps high-frequency destinations immediately reachable (Inbox, Awaiting
/// Reply, AI Briefs, The Feed, Screener) while tucking secondary system folders
/// inside a collapsible disclosure toggle for calm, native-app density.
class MailSidebar extends StatefulWidget {
  const MailSidebar({
    super.key,
    required this.state,
    required this.onSelectTarget,
    required this.onSelectAccount,
    required this.onSyncAccount,
    required this.onCompose,
    required this.onCreateFolder,
    required this.onRenameFolder,
    required this.onDeleteFolder,
    required this.onCreateLabel,
    required this.onDeleteLabel,
    required this.themeMode,
    required this.onThemeModeChanged,
    required this.skin,
    required this.onSkinChanged,
    required this.langCode,
    required this.onLangCodeChanged,
    this.designSystem,
    this.onDesignSystemChanged,
    this.onOpenSettings,
    this.onOpenSwitcher,
    this.onOpenSubscriptions,
    this.onOpenAdminWeb,
    this.onOpenBillingWeb,
    this.onLogout,
    this.showAdminLink = false,
    this.showBillingLink = false,
    this.onAfterNavigate,
  });

  final MailWorkspaceState state;
  final ValueChanged<MailNavTarget> onSelectTarget;
  final ValueChanged<String?> onSelectAccount;
  final ValueChanged<String> onSyncAccount;
  final VoidCallback onCompose;
  final Future<void> Function(String accountId, String name) onCreateFolder;
  final Future<void> Function(String folderId, String name) onRenameFolder;
  final Future<void> Function(String folderId) onDeleteFolder;
  final Future<void> Function(String name, String colorHex) onCreateLabel;
  final Future<void> Function(String labelId) onDeleteLabel;

  final ThemeMode themeMode;
  final ValueChanged<ThemeMode> onThemeModeChanged;
  final BryfoSkin skin;
  final ValueChanged<BryfoSkin> onSkinChanged;
  final String langCode;
  final ValueChanged<String> onLangCodeChanged;

  final BryfoDesignSystem? designSystem;
  final ValueChanged<BryfoDesignSystem>? onDesignSystemChanged;

  final VoidCallback? onOpenSettings;
  final VoidCallback? onOpenSwitcher;
  final VoidCallback? onOpenSubscriptions;
  final VoidCallback? onOpenAdminWeb;
  final VoidCallback? onOpenBillingWeb;
  final VoidCallback? onLogout;
  final bool showAdminLink;
  final bool showBillingLink;
  final VoidCallback? onAfterNavigate;

  @override
  State<MailSidebar> createState() => _MailSidebarState();
}

class _MailSidebarState extends State<MailSidebar> {
  static const List<String> _labelSwatches = <String>[
    '#2563EB',
    '#16A34A',
    '#D97706',
    '#DC2626',
    '#7C3AED',
    '#0891B2',
    '#DB2777',
    '#52525B',
  ];

  bool _moreFoldersExpanded = false;

  static bool _isSecondaryTarget(MailNavTarget target) =>
      switch (target.kind) {
        MailNavTargetKind.starred ||
        MailNavTargetKind.drafts ||
        MailNavTargetKind.scheduled ||
        MailNavTargetKind.snoozed ||
        MailNavTargetKind.sent ||
        MailNavTargetKind.archive ||
        MailNavTargetKind.spam ||
        MailNavTargetKind.trash =>
          true,
        _ => false,
      };

  @override
  void initState() {
    super.initState();
    _moreFoldersExpanded = _isSecondaryTarget(widget.state.activeTarget);
  }

  @override
  void didUpdateWidget(covariant MailSidebar oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.state.activeTarget != oldWidget.state.activeTarget &&
        _isSecondaryTarget(widget.state.activeTarget) &&
        !_moreFoldersExpanded) {
      _moreFoldersExpanded = true;
    }
  }

  void _nav(MailNavTarget target) {
    widget.onSelectTarget(target);
    widget.onAfterNavigate?.call();
  }

  Future<void> _showCreateFolderDialog(BuildContext context) async {
    final s = AppStrings.maybeOf(context);
    if (widget.state.accounts.isEmpty) return;
    var selectedAccountId =
        widget.state.accountFilter ?? widget.state.accounts.first.id;
    final ctrl = TextEditingController();

    final result = await showDialog<({String accountId, String name})>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setLocal) => AlertDialog(
          title: Text(s.isZh ? '新建文件夹' : 'New Folder'),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              TextField(
                controller: ctrl,
                autofocus: true,
                decoration: InputDecoration(
                  hintText: s.isZh ? '文件夹名称' : 'Folder name',
                ),
                onSubmitted: (v) {
                  if (v.trim().isNotEmpty) {
                    Navigator.pop(
                      ctx,
                      (accountId: selectedAccountId, name: v.trim()),
                    );
                  }
                },
              ),
              if (widget.state.accounts.length > 1) ...[
                const SizedBox(height: 12),
                DropdownButtonFormField<String>(
                  initialValue: selectedAccountId,
                  decoration: InputDecoration(
                    labelText: s.sectionAccounts,
                  ),
                  items: widget.state.accounts
                      .map(
                        (a) => DropdownMenuItem(
                          value: a.id,
                          child: Text(
                            a.email,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                      )
                      .toList(growable: false),
                  onChanged: (v) {
                    if (v != null) setLocal(() => selectedAccountId = v);
                  },
                ),
              ],
            ],
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: Text(s.cancel),
            ),
            FilledButton(
              onPressed: () {
                final name = ctrl.text.trim();
                if (name.isEmpty) return;
                Navigator.pop(ctx, (accountId: selectedAccountId, name: name));
              },
              child: Text(s.create),
            ),
          ],
        ),
      ),
    );
    ctrl.dispose();
    if (result != null) {
      await widget.onCreateFolder(result.accountId, result.name);
    }
  }

  Future<void> _showRenameFolderDialog(
    BuildContext context,
    CustomFolder folder,
  ) async {
    final s = AppStrings.maybeOf(context);
    final ctrl = TextEditingController(text: folder.displayName);
    final nextName = await showDialog<String>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(s.isZh ? '重命名文件夹' : 'Rename Folder'),
        content: TextField(
          controller: ctrl,
          autofocus: true,
          decoration: InputDecoration(
            hintText: s.isZh ? '文件夹名称' : 'Folder name',
          ),
          onSubmitted: (v) {
            if (v.trim().isNotEmpty) Navigator.pop(ctx, v.trim());
          },
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: Text(s.cancel),
          ),
          FilledButton(
            onPressed: () {
              final v = ctrl.text.trim();
              if (v.isEmpty) return;
              Navigator.pop(ctx, v);
            },
            child: Text(s.save),
          ),
        ],
      ),
    );
    ctrl.dispose();
    if (nextName != null && nextName != folder.displayName) {
      await widget.onRenameFolder(folder.id, nextName);
    }
  }

  Future<void> _showCreateLabelDialog(BuildContext context) async {
    final s = AppStrings.maybeOf(context);
    final ctrl = TextEditingController();
    var colorHex = _labelSwatches.first;

    final result = await showDialog<({String name, String colorHex})>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setLocal) => AlertDialog(
          title: Text(s.isZh ? '新建标签' : 'New Label'),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              TextField(
                controller: ctrl,
                autofocus: true,
                decoration: InputDecoration(
                  hintText: s.isZh ? '标签名称' : 'Label name',
                ),
                onSubmitted: (v) {
                  if (v.trim().isNotEmpty) {
                    Navigator.pop(ctx, (name: v.trim(), colorHex: colorHex));
                  }
                },
              ),
              const SizedBox(height: 12),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  for (final hex in _labelSwatches)
                    InkWell(
                      onTap: () => setLocal(() => colorHex = hex),
                      borderRadius: BorderRadius.circular(12),
                      child: Container(
                        width: 24,
                        height: 24,
                        decoration: BoxDecoration(
                          color: parseMailHexColor(hex, Colors.blue),
                          shape: BoxShape.circle,
                          border: colorHex == hex
                              ? Border.all(
                                  color: ctx.bryfo.foreground,
                                  width: 2,
                                )
                              : null,
                        ),
                      ),
                    ),
                ],
              ),
            ],
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: Text(s.cancel),
            ),
            FilledButton(
              onPressed: () {
                final name = ctrl.text.trim();
                if (name.isEmpty) return;
                Navigator.pop(ctx, (name: name, colorHex: colorHex));
              },
              child: Text(s.create),
            ),
          ],
        ),
      ),
    );
    ctrl.dispose();
    if (result != null) {
      await widget.onCreateLabel(result.name, result.colorHex);
    }
  }

  Widget _buildComposeButton(BryfoColors c, AppStrings s) {
    void onTap() {
      widget.onAfterNavigate?.call();
      widget.onCompose();
    }

    final (
      double height,
      double radius,
      Color bg,
      Color fg,
      FontWeight weight,
    ) = switch (c.designSystem) {
      BryfoDesignSystem.liquidGlass => (
          40.0,
          999.0,
          c.accent,
          Colors.white,
          FontWeight.w600,
        ),
      BryfoDesignSystem.miuix => (
          42.0,
          15.0,
          c.accent,
          c.accentForeground,
          FontWeight.w600,
        ),
      BryfoDesignSystem.md3e => (
          46.0,
          18.0,
          c.accentSoft,
          c.accentSoftForeground,
          FontWeight.w700,
        ),
    };

    final shape = c.designSystem == BryfoDesignSystem.miuix
        ? bryfoSquircleShape(radius)
        : RoundedRectangleBorder(borderRadius: BorderRadius.circular(radius));

    return Material(
      color: bg,
      shape: shape,
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        customBorder: shape,
        child: SizedBox(
          height: height,
          child: Row(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              Icon(Icons.edit_outlined, size: 17, color: fg),
              const SizedBox(width: 8),
              Flexible(
                child: Text(
                  s.composeNew,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: weight,
                    color: fg,
                    height: 1.1,
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final st = widget.state;
    final unread = st.unreadSummary;
    final byRole = unread?.byRole ?? const <String, int>{};
    final totalByRole = unread?.totalByRole ?? const <String, int>{};
    final duration = BryfoMotion.durationFor(c.designSystem);
    final curve = BryfoMotion.curveFor(c.designSystem);
    final customFolders =
        st.folders.where((f) => f.role == 'custom').toList(growable: false);

    return Material(
      color: c.surface,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Top adaptive Compose CTA
          Padding(
            padding: const EdgeInsets.fromLTRB(12, 12, 12, 8),
            child: _buildComposeButton(c, s),
          ),

          // Scrollable navigation sections
          Expanded(
            child: ListView(
              padding: const EdgeInsets.fromLTRB(8, 4, 8, 12),
              children: [
                // 5 high-frequency primary destinations
                _SidebarNavRow(
                  leading: Icon(
                    st.activeTarget == const MailNavTarget.inbox()
                        ? Icons.inbox_rounded
                        : Icons.inbox_outlined,
                    size: 17,
                  ),
                  label: s.folderInbox,
                  count: byRole['inbox'] ?? unread?.totalInbox ?? 0,
                  selected: st.activeTarget == const MailNavTarget.inbox(),
                  onTap: () => _nav(const MailNavTarget.inbox()),
                ),
                _SidebarNavRow(
                  leading: const Icon(Icons.reply_all_outlined, size: 17),
                  label: s.folderAwaitingReply,
                  count: unread?.awaitingCount ?? 0,
                  hasWarningDot: (unread?.followupDueCount ?? 0) > 0,
                  selected: st.activeTarget == const MailNavTarget.awaiting(),
                  onTap: () => _nav(const MailNavTarget.awaiting()),
                ),
                _SidebarNavRow(
                  leading: Icon(
                    st.activeTarget == const MailNavTarget.digests()
                        ? Icons.auto_awesome_rounded
                        : Icons.auto_awesome_outlined,
                    size: 17,
                  ),
                  label: s.folderBriefs,
                  selected: st.activeTarget == const MailNavTarget.digests(),
                  onTap: () => _nav(const MailNavTarget.digests()),
                ),
                _SidebarNavRow(
                  leading: Icon(
                    st.activeTarget == const MailNavTarget.feed()
                        ? Icons.rss_feed_rounded
                        : Icons.rss_feed_outlined,
                    size: 17,
                  ),
                  label: s.folderFeed,
                  selected: st.activeTarget == const MailNavTarget.feed(),
                  onTap: () => _nav(const MailNavTarget.feed()),
                ),
                _SidebarNavRow(
                  leading: const Icon(Icons.shield_outlined, size: 17),
                  label: s.folderScreener,
                  count: unread?.screenerCount ?? 0,
                  selected: st.activeTarget == const MailNavTarget.screener(),
                  onTap: () => _nav(const MailNavTarget.screener()),
                ),

                const SizedBox(height: 6),

                // Collapsible secondary system folders disclosure
                _DisclosureHeader(
                  label: s.moreFolders,
                  expanded: _moreFoldersExpanded,
                  onTap: () => setState(
                    () => _moreFoldersExpanded = !_moreFoldersExpanded,
                  ),
                ),
                AnimatedSize(
                  duration: duration,
                  curve: curve,
                  alignment: Alignment.topCenter,
                  child: _moreFoldersExpanded
                      ? Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            _SidebarNavRow(
                              leading: const Icon(
                                Icons.star_outline_rounded,
                                size: 16,
                              ),
                              label: s.folderStarred,
                              count: totalByRole['starred'] ??
                                  byRole['starred'] ??
                                  0,
                              selected: st.activeTarget ==
                                  const MailNavTarget.starred(),
                              onTap: () => _nav(const MailNavTarget.starred()),
                            ),
                            _SidebarNavRow(
                              leading:
                                  const Icon(Icons.drafts_outlined, size: 16),
                              label: s.folderDrafts,
                              count: totalByRole['drafts'] ?? st.drafts.length,
                              selected: st.activeTarget ==
                                  const MailNavTarget.drafts(),
                              onTap: () => _nav(const MailNavTarget.drafts()),
                            ),
                            _SidebarNavRow(
                              leading: const Icon(
                                Icons.schedule_send_outlined,
                                size: 16,
                              ),
                              label: s.folderScheduled,
                              count: totalByRole['scheduled'] ??
                                  st.scheduledMessages.length,
                              selected: st.activeTarget ==
                                  const MailNavTarget.scheduled(),
                              onTap: () =>
                                  _nav(const MailNavTarget.scheduled()),
                            ),
                            _SidebarNavRow(
                              leading:
                                  const Icon(Icons.snooze_outlined, size: 16),
                              label: s.folderSnoozed,
                              count: totalByRole['snoozed'] ?? 0,
                              selected: st.activeTarget ==
                                  const MailNavTarget.snoozed(),
                              onTap: () => _nav(const MailNavTarget.snoozed()),
                            ),
                            _SidebarNavRow(
                              leading:
                                  const Icon(Icons.send_outlined, size: 16),
                              label: s.folderSent,
                              selected:
                                  st.activeTarget == const MailNavTarget.sent(),
                              onTap: () => _nav(const MailNavTarget.sent()),
                            ),
                            _SidebarNavRow(
                              leading:
                                  const Icon(Icons.archive_outlined, size: 16),
                              label: s.folderArchive,
                              selected: st.activeTarget ==
                                  const MailNavTarget.archive(),
                              onTap: () => _nav(const MailNavTarget.archive()),
                            ),
                            _SidebarNavRow(
                              leading: const Icon(
                                Icons.report_gmailerrorred_outlined,
                                size: 16,
                              ),
                              label: s.folderSpam,
                              count: byRole['spam'] ?? 0,
                              selected:
                                  st.activeTarget == const MailNavTarget.spam(),
                              onTap: () => _nav(const MailNavTarget.spam()),
                            ),
                            _SidebarNavRow(
                              leading: const Icon(
                                Icons.delete_outline_rounded,
                                size: 16,
                              ),
                              label: s.folderTrash,
                              count: byRole['trash'] ?? 0,
                              selected: st.activeTarget ==
                                  const MailNavTarget.trash(),
                              onTap: () => _nav(const MailNavTarget.trash()),
                            ),
                          ],
                        )
                      : const SizedBox.shrink(),
                ),

                // Accounts section
                const SizedBox(height: 10),
                _SectionHeader(label: s.sectionAccounts),
                _SidebarNavRow(
                  leading: Icon(
                    Icons.all_inbox_outlined,
                    size: 16,
                    color: st.accountFilter == null
                        ? c.accentSoftForeground
                        : c.muted,
                  ),
                  label: s.allAccounts,
                  count: unread?.totalInbox ?? 0,
                  selected: st.accountFilter == null,
                  onTap: () => widget.onSelectAccount(null),
                ),
                for (final account in st.accounts)
                  _AccountRow(
                    account: account,
                    unreadCount: unread?.byAccount[account.id] ?? 0,
                    selected: st.accountFilter == account.id,
                    onTap: () => widget.onSelectAccount(account.id),
                    onSync: () => widget.onSyncAccount(account.id),
                  ),

                // Custom folders
                const SizedBox(height: 10),
                _SectionHeader(
                  label: s.sectionCustomFolders,
                  trailing: IconButton(
                    tooltip: s.isZh ? '新建文件夹' : 'New Folder',
                    visualDensity: VisualDensity.compact,
                    constraints:
                        const BoxConstraints.tightFor(width: 24, height: 24),
                    padding: EdgeInsets.zero,
                    icon: Icon(Icons.add_rounded, size: 16, color: c.muted),
                    onPressed: st.accounts.isEmpty
                        ? null
                        : () => _showCreateFolderDialog(context),
                  ),
                ),
                for (final folder in customFolders)
                  _SidebarNavRow(
                    leading: const Icon(Icons.folder_outlined, size: 15),
                    label: folder.displayName,
                    count: folder.unreadCount,
                    selected: st.activeTarget ==
                        MailNavTarget.customFolder(folder.id),
                    onTap: () => _nav(MailNavTarget.customFolder(folder.id)),
                    trailingAction: PopupMenuButton<String>(
                      tooltip: s.more,
                      padding: EdgeInsets.zero,
                      iconSize: 15,
                      icon: Icon(
                        Icons.more_horiz_rounded,
                        size: 15,
                        color: c.muted,
                      ),
                      onSelected: (action) {
                        if (action == 'rename') {
                          _showRenameFolderDialog(context, folder);
                        } else if (action == 'delete') {
                          widget.onDeleteFolder(folder.id);
                        }
                      },
                      itemBuilder: (_) => [
                        PopupMenuItem(
                          value: 'rename',
                          child: Text(s.isZh ? '重命名' : 'Rename'),
                        ),
                        PopupMenuItem(
                          value: 'delete',
                          child: Text(
                            s.delete,
                            style: TextStyle(color: c.danger),
                          ),
                        ),
                      ],
                    ),
                  ),

                // Custom labels
                const SizedBox(height: 10),
                _SectionHeader(
                  label: s.sectionLabels,
                  trailing: IconButton(
                    tooltip: s.isZh ? '新建标签' : 'New Label',
                    visualDensity: VisualDensity.compact,
                    constraints:
                        const BoxConstraints.tightFor(width: 24, height: 24),
                    padding: EdgeInsets.zero,
                    icon: Icon(Icons.add_rounded, size: 16, color: c.muted),
                    onPressed: () => _showCreateLabelDialog(context),
                  ),
                ),
                for (final label in st.labels)
                  _SidebarNavRow(
                    leading: BryfoStatusDot(
                      color: parseMailHexColor(label.colorHex, c.accent),
                      size: 8,
                    ),
                    label: label.name,
                    selected: st.activeTarget == MailNavTarget.label(label.id),
                    onTap: () => _nav(MailNavTarget.label(label.id)),
                    trailingAction: IconButton(
                      tooltip: s.delete,
                      padding: EdgeInsets.zero,
                      constraints:
                          const BoxConstraints.tightFor(width: 22, height: 22),
                      icon: Icon(Icons.close_rounded, size: 13, color: c.muted),
                      onPressed: () => widget.onDeleteLabel(label.id),
                    ),
                  ),
              ],
            ),
          ),

          // Clean compact native footer
          Divider(
            color: c.separator.withValues(alpha: 0.55),
            height: 1,
            indent: 12,
            endIndent: 12,
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 8, 10, 10),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                Row(
                  children: [
                    if (widget.onOpenSettings != null)
                      _FooterAction(
                        icon: Icons.settings_outlined,
                        label: s.navShortSettings,
                        onTap: () {
                          widget.onAfterNavigate?.call();
                          widget.onOpenSettings!();
                        },
                      ),
                    if (widget.onOpenSwitcher != null)
                      _FooterAction(
                        icon: Icons.swap_horiz_rounded,
                        label: s.isZh ? '工作区' : 'Workspace',
                        onTap: () {
                          widget.onAfterNavigate?.call();
                          widget.onOpenSwitcher!();
                        },
                      ),
                  ],
                ),
                if (widget.onOpenSubscriptions != null ||
                    (widget.showAdminLink && widget.onOpenAdminWeb != null) ||
                    (widget.showBillingLink &&
                        widget.onOpenBillingWeb != null) ||
                    widget.onLogout != null) ...[
                  const SizedBox(height: 2),
                  Wrap(
                    spacing: 2,
                    runSpacing: 2,
                    children: [
                      if (widget.onOpenSubscriptions != null)
                        _FooterAction(
                          icon: Icons.unsubscribe_outlined,
                          label: s.subscriptionsTitle,
                          onTap: () {
                            widget.onAfterNavigate?.call();
                            widget.onOpenSubscriptions!();
                          },
                        ),
                      if (widget.showAdminLink && widget.onOpenAdminWeb != null)
                        _FooterAction(
                          icon: Icons.admin_panel_settings_outlined,
                          label: s.openAdminInBrowser,
                          onTap: () {
                            widget.onAfterNavigate?.call();
                            widget.onOpenAdminWeb!();
                          },
                        ),
                      if (widget.showBillingLink &&
                          widget.onOpenBillingWeb != null)
                        _FooterAction(
                          icon: Icons.credit_card_outlined,
                          label: s.openBillingInBrowser,
                          onTap: () {
                            widget.onAfterNavigate?.call();
                            widget.onOpenBillingWeb!();
                          },
                        ),
                      if (widget.onLogout != null)
                        _FooterAction(
                          icon: Icons.logout_rounded,
                          label: s.logout,
                          onTap: () {
                            widget.onAfterNavigate?.call();
                            widget.onLogout!();
                          },
                        ),
                    ],
                  ),
                ],
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _DisclosureHeader extends StatelessWidget {
  const _DisclosureHeader({
    required this.label,
    required this.expanded,
    required this.onTap,
  });

  final String label;
  final bool expanded;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final radius = switch (c.designSystem) {
      BryfoDesignSystem.md3e => 999.0,
      BryfoDesignSystem.miuix => 12.0,
      BryfoDesignSystem.liquidGlass => 10.0,
    };

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 1),
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(radius),
          child: SizedBox(
            height: 32,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 10),
              child: Row(
                children: [
                  AnimatedRotation(
                    turns: expanded ? 0.25 : 0.0,
                    duration: BryfoMotion.durationFor(c.designSystem),
                    curve: BryfoMotion.curveFor(c.designSystem),
                    child: Icon(
                      Icons.chevron_right_rounded,
                      size: 16,
                      color: c.muted,
                    ),
                  ),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      label,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: FontWeight.w500,
                        color: c.muted,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _SectionHeader extends StatelessWidget {
  const _SectionHeader({required this.label, this.trailing});

  final String label;
  final Widget? trailing;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Padding(
      padding: const EdgeInsets.fromLTRB(10, 6, 4, 4),
      child: Row(
        children: [
          Expanded(
            child: Text(
              label,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontSize: BryfoTypography.minFontSize,
                fontWeight: FontWeight.w600,
                letterSpacing: 0.25,
                color: c.muted,
              ),
            ),
          ),
          ?trailing,
        ],
      ),
    );
  }
}

class _SidebarNavRow extends StatelessWidget {
  const _SidebarNavRow({
    required this.leading,
    required this.label,
    required this.selected,
    required this.onTap,
    this.count = 0,
    this.hasWarningDot = false,
    this.trailingAction,
  });

  final Widget leading;
  final String label;
  final bool selected;
  final VoidCallback onTap;
  final int count;
  final bool hasWarningDot;
  final Widget? trailingAction;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final system = c.designSystem;
    final (double rowHeight, double radius, Color activeBg, Color activeBorder) =
        switch (system) {
      BryfoDesignSystem.md3e => (
          36.0,
          999.0,
          c.activePillBg,
          Colors.transparent,
        ),
      BryfoDesignSystem.miuix => (
          35.0,
          14.0,
          c.accentSoft,
          Colors.transparent,
        ),
      BryfoDesignSystem.liquidGlass => (
          34.0,
          12.0,
          c.activePillBg,
          c.activePillBorder,
        ),
    };

    final activeFg = switch (system) {
      BryfoDesignSystem.md3e => c.accentSoftForeground,
      BryfoDesignSystem.miuix => c.accentSoftForeground,
      BryfoDesignSystem.liquidGlass => c.foreground,
    };
    final fg = selected ? activeFg : c.muted;

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 1.5),
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(radius),
          child: AnimatedContainer(
            duration: BryfoMotion.durationFor(system),
            curve: BryfoMotion.curveFor(system),
            height: rowHeight,
            padding: const EdgeInsets.symmetric(horizontal: 10),
            decoration: BoxDecoration(
              color: selected ? activeBg : Colors.transparent,
              borderRadius: BorderRadius.circular(radius),
              border: Border.all(
                color: selected ? activeBorder : Colors.transparent,
                width: 1.0,
              ),
            ),
            child: IconTheme(
              data: IconThemeData(size: 16, color: fg),
              child: Row(
                children: [
                  SizedBox(width: 18, child: Center(child: leading)),
                  const SizedBox(width: 9),
                  Expanded(
                    child: Text(
                      label,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 13,
                        fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
                        color: selected
                            ? activeFg
                            : c.foreground.withValues(alpha: 0.88),
                      ),
                    ),
                  ),
                  if (hasWarningDot) ...[
                    BryfoStatusDot(color: c.warning, size: 6),
                    const SizedBox(width: 6),
                  ],
                  if (count > 0)
                    Text(
                      '$count',
                      style: BryfoTypography.metaCaption(
                        c,
                        color: selected ? activeFg : c.muted,
                      ),
                    ),
                  ?trailingAction,
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _AccountRow extends StatelessWidget {
  const _AccountRow({
    required this.account,
    required this.unreadCount,
    required this.selected,
    required this.onTap,
    required this.onSync,
  });

  final MailAccount account;
  final int unreadCount;
  final bool selected;
  final VoidCallback onTap;
  final VoidCallback onSync;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final dotColor = parseMailHexColor(account.colorHex, c.accent);
    final isSyncing = account.syncStatus == 'syncing';
    final hasError =
        account.syncStatus == 'error' || account.syncStatus == 'auth_required';

    return Tooltip(
      message: hasError && (account.lastError?.isNotEmpty ?? false)
          ? '${account.email}\n${account.lastError}'
          : account.email,
      child: _SidebarNavRow(
        leading: BryfoStatusDot(color: dotColor, size: 7),
        label: account.displayName.isNotEmpty
            ? account.displayName
            : account.email.split('@').first,
        count: unreadCount,
        selected: selected,
        onTap: onTap,
        trailingAction: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            if (hasError)
              Padding(
                padding: const EdgeInsets.only(left: 4),
                child:
                    Icon(Icons.error_outline_rounded, size: 14, color: c.danger),
              ),
            const SizedBox(width: 2),
            InkWell(
              onTap: isSyncing ? null : onSync,
              borderRadius: BorderRadius.circular(4),
              child: Padding(
                padding: const EdgeInsets.all(3),
                child: isSyncing
                    ? SizedBox.square(
                        dimension: 12,
                        child: CircularProgressIndicator(
                          strokeWidth: 1.6,
                          color: c.muted,
                        ),
                      )
                    : Icon(Icons.sync_rounded, size: 13, color: c.muted),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _FooterAction extends StatelessWidget {
  const _FooterAction({
    required this.icon,
    required this.label,
    required this.onTap,
  });

  final IconData icon;
  final String label;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return InkWell(
      onTap: onTap,
      borderRadius: BorderRadius.circular(8),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(icon, size: 14, color: c.muted),
            const SizedBox(width: 4),
            Text(
              label,
              style: TextStyle(
                fontSize: BryfoTypography.minFontSize,
                fontWeight: FontWeight.w500,
                color: c.muted,
              ),
            ),
          ],
        ),
      ),
    );
  }
}
