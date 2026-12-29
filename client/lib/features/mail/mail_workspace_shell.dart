import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../app/shortcuts.dart';
import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';
import 'state/mail_providers.dart';
import 'state/mail_state.dart';
import 'widgets/mail_sidebar.dart';
import 'widgets/thread_list_pane.dart';
import 'widgets/thread_view_pane.dart';

/// Adaptive 3-pane (plus optional 4th AI sidebar) mail workspace shell.
///
/// Breakpoints:
/// - `< 700px` (Mobile): Sidebar in `Drawer`, `ThreadListPane` -> pushes
///   `ThreadViewPane` with native back gesture, <= 3 header icon buttons
/// - `700..1099px` (Tablet): Collapsible Sidebar drawer + 2-pane List + Reading
/// - `>= 1100px` (Desktop): Resizable 3-pane (Sidebar 228px + divider +
///   ThreadList 320..460px + divider + Reading Pane + optional AI Sidebar 340..420px)
class MailWorkspaceShell extends ConsumerStatefulWidget {
  const MailWorkspaceShell({
    super.key,
    this.onOpenCompose,
    this.onOpenSettings,
    this.onOpenSwitcher,
    this.onOpenMigration,
    this.onOpenSubscriptions,
    this.onOpenAdminWeb,
    this.onOpenBillingWeb,
    this.onLogout,
    this.aiSidebarBuilder,
    this.feedViewBuilder,
    this.digestsViewBuilder,
    this.screenerViewBuilder,
    this.topBarBuilder,
    this.workspaceRailBuilder,
    this.isAdmin = false,
    this.isCloudBilling = false,
    this.isRemoteWorkspace = false,
    this.onSwitchWorkspaceIndex,
  });

  final void Function({
    Draft? draft,
    MessageDetail? replyTo,
    bool replyAll,
    bool forward,
  })? onOpenCompose;
  final VoidCallback? onOpenSettings;
  final VoidCallback? onOpenSwitcher;
  final VoidCallback? onOpenMigration;
  final VoidCallback? onOpenSubscriptions;
  final VoidCallback? onOpenAdminWeb;
  final VoidCallback? onOpenBillingWeb;
  final VoidCallback? onLogout;

  final Widget Function(BuildContext context, ThreadDetail? activeThread, VoidCallback onClose)?
      aiSidebarBuilder;
  final WidgetBuilder? feedViewBuilder;
  final WidgetBuilder? digestsViewBuilder;
  final WidgetBuilder? screenerViewBuilder;
  final WidgetBuilder? topBarBuilder;
  final WidgetBuilder? workspaceRailBuilder;

  final bool isAdmin;
  final bool isCloudBilling;
  final bool isRemoteWorkspace;
  final ValueChanged<int>? onSwitchWorkspaceIndex;

  @override
  ConsumerState<MailWorkspaceShell> createState() => _MailWorkspaceShellState();
}

class _MailWorkspaceShellState extends ConsumerState<MailWorkspaceShell> {
  final GlobalKey<ScaffoldState> _scaffoldKey = GlobalKey<ScaffoldState>();
  final FocusNode _searchFocusNode = FocusNode();

  double _listPaneWidth = 360.0;
  double _aiSidebarWidth = 360.0;
  bool _aiSidebarOpen = false;
  bool _mobileReadingOpen = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      unawaited(ref.read(mailControllerProvider.notifier).loadInitial());
    });
  }

  @override
  void dispose() {
    _searchFocusNode.dispose();
    super.dispose();
  }

  String _targetTitle(MailWorkspaceState st, AppStrings s) {
    final t = st.activeTarget;
    return switch (t.kind) {
      MailNavTargetKind.inbox => s.folderInbox,
      MailNavTargetKind.starred => s.folderStarred,
      MailNavTargetKind.drafts => s.folderDrafts,
      MailNavTargetKind.scheduled => s.folderScheduled,
      MailNavTargetKind.snoozed => s.folderSnoozed,
      MailNavTargetKind.awaiting => s.folderAwaitingReply,
      MailNavTargetKind.screener => s.folderScreener,
      MailNavTargetKind.feed => s.folderFeed,
      MailNavTargetKind.digests => s.folderBriefs,
      MailNavTargetKind.sent => s.folderSent,
      MailNavTargetKind.archive => s.folderArchive,
      MailNavTargetKind.spam => s.folderSpam,
      MailNavTargetKind.trash => s.folderTrash,
      MailNavTargetKind.customFolder =>
        st.folderById(t.folderId ?? '')?.displayName ?? s.sectionCustomFolders,
      MailNavTargetKind.label =>
        st.labelById(t.labelId ?? '')?.name ?? s.sectionLabels,
    };
  }

  ThemeMode _parseThemeMode(String raw) => switch (raw.toLowerCase()) {
        'light' => ThemeMode.light,
        'dark' => ThemeMode.dark,
        _ => ThemeMode.system,
      };

  String _themeModeToWire(ThemeMode mode) => switch (mode) {
        ThemeMode.light => 'light',
        ThemeMode.dark => 'dark',
        ThemeMode.system => 'system',
      };

  List<CommandPaletteAction> _buildCommandActions(
    BuildContext context,
    MailWorkspaceState st,
    MailController ctrl,
    AppStrings s,
  ) {
    return [
      CommandPaletteAction(
        id: 'compose',
        label: s.composeNew,
        shortcut: 'C',
        icon: Icons.edit_outlined,
        keywords: const ['new', 'email', 'write', '写信'],
        onSelected: () => widget.onOpenCompose?.call(),
      ),
      CommandPaletteAction(
        id: 'search',
        label: s.search,
        shortcut: '/',
        icon: Icons.search_rounded,
        keywords: const ['find', 'filter', '搜索'],
        onSelected: () => _searchFocusNode.requestFocus(),
      ),
      CommandPaletteAction(
        id: 'inbox',
        label: s.folderInbox,
        icon: Icons.inbox_outlined,
        keywords: const ['inbox', '收件箱'],
        onSelected: () => unawaited(ctrl.selectTarget(const MailNavTarget.inbox())),
      ),
      CommandPaletteAction(
        id: 'starred',
        label: s.folderStarred,
        icon: Icons.star_outline_rounded,
        onSelected: () => unawaited(ctrl.selectTarget(const MailNavTarget.starred())),
      ),
      CommandPaletteAction(
        id: 'drafts',
        label: s.folderDrafts,
        icon: Icons.drafts_outlined,
        onSelected: () => unawaited(ctrl.selectTarget(const MailNavTarget.drafts())),
      ),
      CommandPaletteAction(
        id: 'feed',
        label: s.folderFeed,
        icon: Icons.rss_feed_outlined,
        onSelected: () => unawaited(ctrl.selectTarget(const MailNavTarget.feed())),
      ),
      CommandPaletteAction(
        id: 'digests',
        label: s.folderBriefs,
        icon: Icons.auto_awesome_outlined,
        onSelected: () => unawaited(ctrl.selectTarget(const MailNavTarget.digests())),
      ),
      CommandPaletteAction(
        id: 'screener',
        label: s.folderScreener,
        icon: Icons.shield_outlined,
        onSelected: () => unawaited(ctrl.selectTarget(const MailNavTarget.screener())),
      ),
      if (widget.aiSidebarBuilder != null)
        CommandPaletteAction(
          id: 'ai',
          label: s.aiAssistantTitle,
          icon: Icons.auto_awesome_rounded,
          onSelected: () => setState(() => _aiSidebarOpen = !_aiSidebarOpen),
        ),
      if (widget.onOpenSettings != null)
        CommandPaletteAction(
          id: 'settings',
          label: s.settingsTitle,
          icon: Icons.settings_outlined,
          onSelected: widget.onOpenSettings!,
        ),
      if (widget.onOpenSwitcher != null)
        CommandPaletteAction(
          id: 'switcher',
          label: s.workspaceSwitcher,
          shortcut: '⌘⇧M',
          icon: Icons.swap_horiz_rounded,
          onSelected: widget.onOpenSwitcher!,
        ),
      if (widget.onOpenMigration != null)
        CommandPaletteAction(
          id: 'migration',
          label: s.migrationTitle,
          icon: Icons.sync_alt_rounded,
          onSelected: widget.onOpenMigration!,
        ),
      if (st.selectedThreadId != null)
        CommandPaletteAction(
          id: 'archive',
          label: s.archive,
          shortcut: 'E',
          icon: Icons.archive_outlined,
          onSelected: () {
            final id = st.selectedThreadId;
            if (id != null) {
              unawaited(ctrl.archiveThreads([id]));
            }
          },
        ),
    ];
  }

  Widget _buildSidebar(
    MailWorkspaceState st,
    MailController ctrl,
    ClientSettings settings, {
    VoidCallback? onAfterNavigate,
  }) {
    final settingsNotifier = ref.read(clientSettingsProvider.notifier);
    return MailSidebar(
      state: st,
      onSelectTarget: (target) {
        unawaited(ctrl.selectTarget(target));
        if (_mobileReadingOpen) {
          setState(() => _mobileReadingOpen = false);
        }
      },
      onSelectAccount: (id) => unawaited(ctrl.selectAccount(id)),
      onSyncAccount: (id) => unawaited(ctrl.syncAccount(id)),
      onCompose: () => widget.onOpenCompose?.call(),
      onCreateFolder: (accountId, name) async {
        await ctrl.createCustomFolder(accountId: accountId, name: name);
      },
      onRenameFolder: (folderId, name) async {
        await ctrl.renameCustomFolder(folderId, name);
      },
      onDeleteFolder: (folderId) => ctrl.deleteCustomFolder(folderId),
      onCreateLabel: (name, colorHex) async {
        await ctrl.createLabel(name: name, colorHex: colorHex);
      },
      onDeleteLabel: (labelId) => ctrl.deleteLabel(labelId),
      themeMode: _parseThemeMode(settings.themeMode),
      onThemeModeChanged: (mode) {
        unawaited(
          settingsNotifier.updateWith(
            (s) => s.copyWith(themeMode: _themeModeToWire(mode)),
          ),
        );
      },
      skin: BryfoSkin.fromKey(settings.skin),
      onSkinChanged: (skin) {
        unawaited(
          settingsNotifier.updateWith((s) => s.copyWith(skin: skin.key)),
        );
      },
      langCode: settings.lang == 'system'
          ? Localizations.localeOf(context).languageCode
          : settings.lang,
      onLangCodeChanged: (code) {
        unawaited(
          settingsNotifier.updateWith((s) => s.copyWith(lang: code)),
        );
      },
      onOpenSettings: widget.onOpenSettings,
      onOpenSwitcher: widget.onOpenSwitcher,
      onOpenSubscriptions: widget.onOpenSubscriptions,
      onOpenAdminWeb: widget.onOpenAdminWeb,
      onOpenBillingWeb: widget.onOpenBillingWeb,
      onLogout: widget.onLogout,
      showAdminLink: widget.isRemoteWorkspace && widget.isAdmin,
      showBillingLink: widget.isCloudBilling,
      onAfterNavigate: onAfterNavigate,
    );
  }

  Widget _buildSpecialView(
    BuildContext context,
    MailWorkspaceState st,
    AppStrings s,
  ) {
    if (st.activeTarget.isScreener && widget.screenerViewBuilder != null) {
      return widget.screenerViewBuilder!(context);
    }
    if (st.activeTarget.isFeed && widget.feedViewBuilder != null) {
      return widget.feedViewBuilder!(context);
    }
    if (st.activeTarget.isDigests && widget.digestsViewBuilder != null) {
      return widget.digestsViewBuilder!(context);
    }
    return BryfoEmptyState(
      icon: st.activeTarget.isFeed
          ? Icons.rss_feed_outlined
          : (st.activeTarget.isDigests
              ? Icons.auto_awesome_outlined
              : Icons.shield_outlined),
      title: _targetTitle(st, s),
    );
  }

  void _openAiModalSheet(BuildContext context, ThreadDetail? activeThread) {
    final builder = widget.aiSidebarBuilder;
    if (builder == null) return;
    final c = context.bryfo;
    unawaited(
      showModalBottomSheet<void>(
        context: context,
        isScrollControlled: true,
        backgroundColor: c.surface,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.vertical(top: Radius.circular(c.radius + 4)),
          side: BorderSide(color: c.border, width: c.borderWidth),
        ),
        builder: (sheetCtx) => SafeArea(
          top: false,
          child: SizedBox(
            height: MediaQuery.sizeOf(sheetCtx).height * 0.86,
            child: Column(
              children: [
                Padding(
                  padding: const EdgeInsets.only(top: 8, bottom: 4),
                  child: Container(
                    width: 36,
                    height: 4,
                    decoration: BoxDecoration(
                      color: c.border.withValues(alpha: 0.6),
                      borderRadius: BorderRadius.circular(2),
                    ),
                  ),
                ),
                Expanded(
                  child: builder(
                    sheetCtx,
                    activeThread,
                    () => Navigator.of(sheetCtx).pop(),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _buildReadingPane(
    MailWorkspaceState st,
    MailController ctrl, {
    required bool showBackButton,
    VoidCallback? onBack,
    bool useModalAiSheet = false,
  }) {
    final api = ref.watch(apiClientProvider);
    final ws = ref.watch(activeWorkspaceProvider);
    return ThreadViewPane(
      detail: st.activeThread,
      loading: st.loadingThread,
      error: st.threadError,
      notes: st.threadNotes,
      labels: st.labels,
      folders: st.folders,
      isSenderTrusted: st.isSenderTrusted,
      apiClient: api,
      baseUrl: ws?.baseUrl ?? '',
      isTrashOrSpam: st.activeTarget.isTrash || st.activeTarget.isSpam,
      showBackButton: showBackButton,
      onBack: onBack,
      onArchive: ctrl.archiveThreads,
      onTrash: ctrl.trashThreads,
      onDeletePermanent: ctrl.deleteThreadPermanent,
      onMarkRead: ctrl.markRead,
      onToggleStar: ctrl.toggleStar,
      onMarkSpam: ctrl.markSpam,
      onSnooze: ctrl.snoozeThread,
      onSetFollowup: ctrl.setFollowup,
      onToggleLabel: ctrl.toggleLabel,
      onMoveToFolder: ctrl.moveToFolder,
      onTrustSender: ctrl.trustSender,
      onUnsubscribe: ctrl.unsubscribeThread,
      onRsvp: ctrl.rsvpCalendar,
      onCreateNote: ctrl.createNote,
      onUpdateNote: ctrl.updateNote,
      onDeleteNote: ctrl.deleteNote,
      onSendQuickReply: ctrl.sendQuickReply,
      onDeleteDraft: ctrl.deleteDraft,
      onOpenCompose: widget.onOpenCompose,
      onToggleAiSidebar: widget.aiSidebarBuilder != null
          ? (useModalAiSheet
              ? () => _openAiModalSheet(context, st.activeThread)
              : () => setState(() => _aiSidebarOpen = !_aiSidebarOpen))
          : null,
      aiSidebarOpen: !useModalAiSheet && _aiSidebarOpen,
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final st = ref.watch(mailControllerProvider);
    final ctrl = ref.read(mailControllerProvider.notifier);
    final settings = ref.watch(clientSettingsProvider);

    return BryfoShortcuts(
      onNextThread: ctrl.selectNextThread,
      onPreviousThread: ctrl.selectPreviousThread,
      onArchive: () {
        final id = st.selectedThreadId;
        if (id != null) unawaited(ctrl.archiveThreads([id]));
      },
      onStar: () {
        final id = st.selectedThreadId;
        if (id == null) return;
        final cur = st.threads.where((t) => t.id == id).firstOrNull;
        unawaited(ctrl.toggleStar([id], !(cur?.isStarred ?? false)));
      },
      onTrash: () {
        final id = st.selectedThreadId;
        if (id != null) unawaited(ctrl.trashThreads([id]));
      },
      onReply: () {
        final msgs = st.activeThread?.messages;
        if (msgs != null && msgs.isNotEmpty) {
          widget.onOpenCompose?.call(replyTo: msgs.last);
        }
      },
      onReplyAll: () {
        final msgs = st.activeThread?.messages;
        if (msgs != null && msgs.isNotEmpty) {
          widget.onOpenCompose?.call(replyTo: msgs.last, replyAll: true);
        }
      },
      onForward: () {
        final msgs = st.activeThread?.messages;
        if (msgs != null && msgs.isNotEmpty) {
          widget.onOpenCompose?.call(replyTo: msgs.last, forward: true);
        }
      },
      onCompose: () => widget.onOpenCompose?.call(),
      onFocusSearch: () => _searchFocusNode.requestFocus(),
      onOpenCommandPalette: () => CommandPaletteDialog.show(
        context,
        actions: _buildCommandActions(context, st, ctrl, s),
      ),
      onOpenWorkspaceSwitcher: widget.onOpenSwitcher,
      onSwitchWorkspaceIndex: widget.onSwitchWorkspaceIndex,
      child: LayoutBuilder(
        builder: (context, constraints) {
          final width = constraints.maxWidth;
          final isMobile = width < 700;
          final isTablet = width >= 700 && width < 1100;

          if (isMobile) {
            return _buildMobileLayout(context, st, ctrl, settings, s);
          }
          if (isTablet) {
            return _buildTabletLayout(context, st, ctrl, settings, s);
          }
          return _buildDesktopLayout(context, st, ctrl, settings, s, c);
        },
      ),
    );
  }

  Widget _buildMobileLayout(
    BuildContext context,
    MailWorkspaceState st,
    MailController ctrl,
    ClientSettings settings,
    AppStrings s,
  ) {
    final showReader = _mobileReadingOpen && st.selectedThreadId != null && !st.activeTarget.isSpecialView;
    final canInterceptBack =
        showReader || st.isMultiSelecting || !st.activeTarget.isInbox;

    return PopScope(
      canPop: !canInterceptBack,
      onPopInvokedWithResult: (didPop, _) {
        if (didPop) return;
        if (showReader) {
          setState(() => _mobileReadingOpen = false);
        } else if (st.isMultiSelecting) {
          ctrl.clearMultiSelect();
        } else if (!st.activeTarget.isInbox) {
          unawaited(ctrl.selectTarget(const MailNavTarget.inbox()));
        }
      },
      child: Scaffold(
        key: _scaffoldKey,
        drawer: Drawer(
          width: 280,
          child: SafeArea(
            child: _buildSidebar(
              st,
              ctrl,
              settings,
              onAfterNavigate: () => Navigator.of(context).pop(),
            ),
          ),
        ),
        body: SafeArea(
          child: showReader
              ? _buildReadingPane(
                  st,
                  ctrl,
                  showBackButton: true,
                  useModalAiSheet: true,
                  onBack: () => setState(() => _mobileReadingOpen = false),
                )
              : st.activeTarget.isSpecialView
                  ? Column(
                      children: [
                        _MobileTopBar(
                          title: _targetTitle(st, s),
                          onOpenDrawer: () => _scaffoldKey.currentState?.openDrawer(),
                          onCompose: () => widget.onOpenCompose?.call(),
                        ),
                        Expanded(child: _buildSpecialView(context, st, s)),
                      ],
                    )
                  : ThreadListPane(
                      state: st,
                      searchFocusNode: _searchFocusNode,
                      headerTitle: _targetTitle(st, s),
                      // <= 3 icon buttons on mobile top bar (DESIGN.md rule)
                      leadingHeaderWidget: IconButton(
                        tooltip: s.isZh ? '菜单' : 'Menu',
                        icon: const Icon(Icons.menu_rounded, size: 20),
                        onPressed: () => _scaffoldKey.currentState?.openDrawer(),
                      ),
                      trailingHeaderActions: [
                        IconButton(
                          tooltip: s.composeNew,
                          icon: const Icon(Icons.edit_outlined, size: 20),
                          onPressed: () => widget.onOpenCompose?.call(),
                        ),
                      ],
                      onSelectThread: (id) {
                        unawaited(ctrl.selectThread(id));
                        setState(() => _mobileReadingOpen = true);
                      },
                      onToggleMultiSelect: ctrl.toggleMultiSelect,
                      onSelectAllVisible: ctrl.selectAllVisible,
                      onClearMultiSelect: ctrl.clearMultiSelect,
                      onSearchChanged: ctrl.setSearchQuery,
                      onSearchSubmitted: () => unawaited(ctrl.submitSearchNow()),
                      onToggleSemanticSearch: ctrl.toggleSemanticSearch,
                      onToggleQuickFilter: ctrl.toggleQuickFilter,
                      onClearQuickFilters: ctrl.clearQuickFilters,
                      onSelectCategory: (c) => unawaited(ctrl.selectCategory(c)),
                      onRefresh: ctrl.refresh,
                      onLoadMore: ctrl.loadMore,
                      onArchive: ctrl.archiveThreads,
                      onTrash: ctrl.trashThreads,
                      onMarkRead: ctrl.markRead,
                      onToggleStar: ctrl.toggleStar,
                      onMarkSpam: ctrl.markSpam,
                      onOpenDraft: (d) => widget.onOpenCompose?.call(draft: d),
                    ),
        ),
      ),
    );
  }

  Widget _buildTabletLayout(
    BuildContext context,
    MailWorkspaceState st,
    MailController ctrl,
    ClientSettings settings,
    AppStrings s,
  ) {
    final c = context.bryfo;
    return Scaffold(
      key: _scaffoldKey,
      drawer: Drawer(
        width: 260,
        child: SafeArea(
          child: _buildSidebar(
            st,
            ctrl,
            settings,
            onAfterNavigate: () => Navigator.of(context).pop(),
          ),
        ),
      ),
      body: SafeArea(
        child: st.activeTarget.isSpecialView
            ? Column(
                children: [
                  _MobileTopBar(
                    title: _targetTitle(st, s),
                    onOpenDrawer: () => _scaffoldKey.currentState?.openDrawer(),
                    onCompose: () => widget.onOpenCompose?.call(),
                  ),
                  Expanded(child: _buildSpecialView(context, st, s)),
                ],
              )
            : Row(
                children: [
                  SizedBox(
                    width: 330,
                    child: ThreadListPane(
                      state: st,
                      searchFocusNode: _searchFocusNode,
                      headerTitle: _targetTitle(st, s),
                      leadingHeaderWidget: IconButton(
                        tooltip: s.isZh ? '菜单' : 'Menu',
                        icon: const Icon(Icons.menu_rounded, size: 20),
                        onPressed: () => _scaffoldKey.currentState?.openDrawer(),
                      ),
                      trailingHeaderActions: [
                        IconButton(
                          tooltip: s.composeNew,
                          icon: const Icon(Icons.edit_outlined, size: 19),
                          onPressed: () => widget.onOpenCompose?.call(),
                        ),
                      ],
                      onSelectThread: (id) => unawaited(ctrl.selectThread(id)),
                      onToggleMultiSelect: ctrl.toggleMultiSelect,
                      onSelectAllVisible: ctrl.selectAllVisible,
                      onClearMultiSelect: ctrl.clearMultiSelect,
                      onSearchChanged: ctrl.setSearchQuery,
                      onSearchSubmitted: () => unawaited(ctrl.submitSearchNow()),
                      onToggleSemanticSearch: ctrl.toggleSemanticSearch,
                      onToggleQuickFilter: ctrl.toggleQuickFilter,
                      onClearQuickFilters: ctrl.clearQuickFilters,
                      onSelectCategory: (cat) => unawaited(ctrl.selectCategory(cat)),
                      onRefresh: ctrl.refresh,
                      onLoadMore: ctrl.loadMore,
                      onArchive: ctrl.archiveThreads,
                      onTrash: ctrl.trashThreads,
                      onMarkRead: ctrl.markRead,
                      onToggleStar: ctrl.toggleStar,
                      onMarkSpam: ctrl.markSpam,
                      onOpenDraft: (d) => widget.onOpenCompose?.call(draft: d),
                    ),
                  ),
                  VerticalDivider(width: 1, thickness: 1, color: c.separator),
                  Expanded(
                    child: _buildReadingPane(
                      st,
                      ctrl,
                      showBackButton: false,
                      useModalAiSheet: true,
                    ),
                  ),
                ],
              ),
      ),
    );
  }

  Widget _buildDesktopLayout(
    BuildContext context,
    MailWorkspaceState st,
    MailController ctrl,
    ClientSettings settings,
    AppStrings s,
    BryfoColors c,
  ) {
    return Scaffold(
      body: Column(
        children: [
          if (widget.topBarBuilder != null) widget.topBarBuilder!(context),
          Expanded(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (widget.workspaceRailBuilder != null) ...[
                  SizedBox(
                    width: 56,
                    child: widget.workspaceRailBuilder!(context),
                  ),
                  VerticalDivider(width: 1, thickness: 1, color: c.separator),
                ],

                // Fixed 228px sidebar
                SizedBox(
                  width: 228,
                  child: _buildSidebar(st, ctrl, settings),
                ),
                VerticalDivider(width: 1, thickness: 1, color: c.separator),

                if (st.activeTarget.isSpecialView)
                  Expanded(child: _buildSpecialView(context, st, s))
                else ...[
                  // Resizable ThreadList pane (320..460px)
                  SizedBox(
                    width: _listPaneWidth,
                    child: ThreadListPane(
                      state: st,
                      searchFocusNode: _searchFocusNode,
                      headerTitle: _targetTitle(st, s),
                      trailingHeaderActions: [
                        IconButton(
                          tooltip: s.refresh,
                          icon: const Icon(Icons.refresh_rounded, size: 18),
                          visualDensity: VisualDensity.compact,
                          onPressed: () => unawaited(ctrl.refresh()),
                        ),
                      ],
                      onSelectThread: (id) => unawaited(ctrl.selectThread(id)),
                      onToggleMultiSelect: ctrl.toggleMultiSelect,
                      onSelectAllVisible: ctrl.selectAllVisible,
                      onClearMultiSelect: ctrl.clearMultiSelect,
                      onSearchChanged: ctrl.setSearchQuery,
                      onSearchSubmitted: () => unawaited(ctrl.submitSearchNow()),
                      onToggleSemanticSearch: ctrl.toggleSemanticSearch,
                      onToggleQuickFilter: ctrl.toggleQuickFilter,
                      onClearQuickFilters: ctrl.clearQuickFilters,
                      onSelectCategory: (cat) => unawaited(ctrl.selectCategory(cat)),
                      onRefresh: ctrl.refresh,
                      onLoadMore: ctrl.loadMore,
                      onArchive: ctrl.archiveThreads,
                      onTrash: ctrl.trashThreads,
                      onMarkRead: ctrl.markRead,
                      onToggleStar: ctrl.toggleStar,
                      onMarkSpam: ctrl.markSpam,
                      onOpenDraft: (d) => widget.onOpenCompose?.call(draft: d),
                    ),
                  ),

                  // Draggable splitter between List & Reading pane
                  _PaneDivider(
                    onDragDelta: (dx) {
                      setState(() {
                        _listPaneWidth = (_listPaneWidth + dx).clamp(320.0, 460.0);
                      });
                    },
                  ),

                  // Reading pane
                  Expanded(
                    child: _buildReadingPane(
                      st,
                      ctrl,
                      showBackButton: false,
                    ),
                  ),

                  // Optional 4th AI Sidebar (340..420px)
                  if (_aiSidebarOpen && widget.aiSidebarBuilder != null) ...[
                    _PaneDivider(
                      onDragDelta: (dx) {
                        setState(() {
                          _aiSidebarWidth =
                              (_aiSidebarWidth - dx).clamp(340.0, 420.0);
                        });
                      },
                    ),
                    SizedBox(
                      width: _aiSidebarWidth,
                      child: widget.aiSidebarBuilder!(
                        context,
                        st.activeThread,
                        () => setState(() => _aiSidebarOpen = false),
                      ),
                    ),
                  ],
                ],
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _MobileTopBar extends StatelessWidget {
  const _MobileTopBar({
    required this.title,
    required this.onOpenDrawer,
    required this.onCompose,
  });

  final String title;
  final VoidCallback onOpenDrawer;
  final VoidCallback onCompose;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    return Container(
      height: 48,
      padding: const EdgeInsets.symmetric(horizontal: 6),
      decoration: BoxDecoration(
        color: c.surface,
        border: Border(bottom: BorderSide(color: c.separator, width: 1)),
      ),
      child: Row(
        children: [
          IconButton(
            tooltip: s.isZh ? '菜单' : 'Menu',
            icon: const Icon(Icons.menu_rounded, size: 20),
            onPressed: onOpenDrawer,
          ),
          Expanded(
            child: Text(
              title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontSize: 15,
                fontWeight: FontWeight.w600,
                color: c.foreground,
              ),
            ),
          ),
          IconButton(
            tooltip: s.composeNew,
            icon: const Icon(Icons.edit_outlined, size: 20),
            onPressed: onCompose,
          ),
        ],
      ),
    );
  }
}

class _PaneDivider extends StatefulWidget {
  const _PaneDivider({required this.onDragDelta});

  final ValueChanged<double> onDragDelta;

  @override
  State<_PaneDivider> createState() => _PaneDividerState();
}

class _PaneDividerState extends State<_PaneDivider> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return MouseRegion(
      cursor: SystemMouseCursors.resizeColumn,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        behavior: HitTestBehavior.translucent,
        onHorizontalDragUpdate: (details) => widget.onDragDelta(details.delta.dx),
        child: SizedBox(
          width: 5,
          child: Center(
            child: Container(
              width: _hovered ? 2.0 : 1.0,
              color: _hovered ? c.accent : c.separator,
            ),
          ),
        ),
      ),
    );
  }
}
