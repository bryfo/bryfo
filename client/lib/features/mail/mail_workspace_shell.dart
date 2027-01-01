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

/// Adaptive mail workspace shell tuned across `Liquid Glass`, `MIUIX`, and
/// `MD3E`.
///
/// Breakpoints:
/// - `< 700px` (Mobile): Sidebar in `Drawer`, floating `BryfoAdaptiveBottomBar`
///   with detached Compose FAB on list/special views, pushed `ThreadViewPane`
///   with native back gesture.
/// - `700..1099px` (Tablet): Collapsible Sidebar drawer + floating 2-pane
///   List + Reading layout.
/// - `>= 1100px` (Desktop): Calm outer canvas with floating rounded panels.
///   Uses `232px` `MailSidebar` in Liquid Glass / MIUIX and morphs into an
///   expressive `88px` M3E Navigation Rail in `MD3E`, plus resizable ThreadList
///   (`320..460px`), Reading Pane, and optional AI Sidebar (`340..420px`).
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

  final Widget Function(
    BuildContext context,
    ThreadDetail? activeThread,
    VoidCallback onClose,
  )? aiSidebarBuilder;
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
        onSelected: () =>
            unawaited(ctrl.selectTarget(const MailNavTarget.inbox())),
      ),
      CommandPaletteAction(
        id: 'starred',
        label: s.folderStarred,
        icon: Icons.star_outline_rounded,
        onSelected: () =>
            unawaited(ctrl.selectTarget(const MailNavTarget.starred())),
      ),
      CommandPaletteAction(
        id: 'drafts',
        label: s.folderDrafts,
        icon: Icons.drafts_outlined,
        onSelected: () =>
            unawaited(ctrl.selectTarget(const MailNavTarget.drafts())),
      ),
      CommandPaletteAction(
        id: 'feed',
        label: s.folderFeed,
        icon: Icons.rss_feed_outlined,
        onSelected: () =>
            unawaited(ctrl.selectTarget(const MailNavTarget.feed())),
      ),
      CommandPaletteAction(
        id: 'digests',
        label: s.folderBriefs,
        icon: Icons.auto_awesome_outlined,
        onSelected: () =>
            unawaited(ctrl.selectTarget(const MailNavTarget.digests())),
      ),
      CommandPaletteAction(
        id: 'screener',
        label: s.folderScreener,
        icon: Icons.shield_outlined,
        onSelected: () =>
            unawaited(ctrl.selectTarget(const MailNavTarget.screener())),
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
          borderRadius:
              BorderRadius.vertical(top: Radius.circular(c.panelRadius)),
          side: c.designSystem == BryfoDesignSystem.liquidGlass
              ? BorderSide(color: c.border, width: c.borderWidth)
              : BorderSide.none,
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
            return _buildMobileLayout(context, st, ctrl, settings, s, c);
          }
          if (isTablet) {
            return _buildTabletLayout(context, st, ctrl, settings, s, c);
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
    BryfoColors c,
  ) {
    final showReader = _mobileReadingOpen &&
        st.selectedThreadId != null &&
        !st.activeTarget.isSpecialView;
    final canInterceptBack =
        showReader || st.isMultiSelecting || !st.activeTarget.isInbox;

    final activeTabId = st.activeTarget.isDigests
        ? 'digests'
        : (st.activeTarget.isFeed ? 'feed' : 'inbox');

    final mobileTrailing = <Widget>[
      if (widget.aiSidebarBuilder != null)
        IconButton(
          tooltip: s.aiAssistantTitle,
          icon: const Icon(Icons.auto_awesome_outlined, size: 20),
          onPressed: () => _openAiModalSheet(context, st.activeThread),
        ),
      IconButton(
        tooltip: s.refresh,
        icon: const Icon(Icons.refresh_rounded, size: 20),
        onPressed: () => unawaited(ctrl.refresh()),
      ),
    ];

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
        backgroundColor: c.background,
        drawer: Drawer(
          width: 288,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.horizontal(
              right: Radius.circular(c.panelRadius),
            ),
          ),
          clipBehavior: Clip.antiAlias,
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
          bottom: showReader,
          child: showReader
              ? _buildReadingPane(
                  st,
                  ctrl,
                  showBackButton: true,
                  useModalAiSheet: true,
                  onBack: () => setState(() => _mobileReadingOpen = false),
                )
              : Stack(
                  children: [
                    Positioned.fill(
                      child: st.activeTarget.isSpecialView
                          ? Column(
                              children: [
                                _MobileTopBar(
                                  title: _targetTitle(st, s),
                                  onOpenDrawer: () =>
                                      _scaffoldKey.currentState?.openDrawer(),
                                  trailing: mobileTrailing,
                                ),
                                Expanded(
                                  child: _buildSpecialView(context, st, s),
                                ),
                              ],
                            )
                          : ThreadListPane(
                              state: st,
                              searchFocusNode: _searchFocusNode,
                              headerTitle: _targetTitle(st, s),
                              leadingHeaderWidget: IconButton(
                                tooltip: s.isZh ? '菜单' : 'Menu',
                                icon: const Icon(Icons.menu_rounded, size: 20),
                                onPressed: () =>
                                    _scaffoldKey.currentState?.openDrawer(),
                              ),
                              trailingHeaderActions: mobileTrailing,
                              onSelectThread: (id) {
                                unawaited(ctrl.selectThread(id));
                                setState(() => _mobileReadingOpen = true);
                              },
                              onToggleMultiSelect: ctrl.toggleMultiSelect,
                              onSelectAllVisible: ctrl.selectAllVisible,
                              onClearMultiSelect: ctrl.clearMultiSelect,
                              onSearchChanged: ctrl.setSearchQuery,
                              onSearchSubmitted: () =>
                                  unawaited(ctrl.submitSearchNow()),
                              onToggleSemanticSearch: ctrl.toggleSemanticSearch,
                              onToggleQuickFilter: ctrl.toggleQuickFilter,
                              onClearQuickFilters: ctrl.clearQuickFilters,
                              onSelectCategory: (cat) =>
                                  unawaited(ctrl.selectCategory(cat)),
                              onRefresh: ctrl.refresh,
                              onLoadMore: ctrl.loadMore,
                              onArchive: ctrl.archiveThreads,
                              onTrash: ctrl.trashThreads,
                              onMarkRead: ctrl.markRead,
                              onToggleStar: ctrl.toggleStar,
                              onMarkSpam: ctrl.markSpam,
                              onOpenDraft: (d) =>
                                  widget.onOpenCompose?.call(draft: d),
                            ),
                    ),
                    // Pinned floating adaptive bottom dock + Compose FAB
                    Positioned(
                      left: 0,
                      right: 0,
                      bottom: 0,
                      child: BryfoAdaptiveBottomBar(
                        activeId: activeTabId,
                        composeTooltip: s.composeNew,
                        onCompose: widget.onOpenCompose != null
                            ? () => widget.onOpenCompose!()
                            : null,
                        onSelect: (id) {
                          switch (id) {
                            case 'inbox':
                              unawaited(
                                ctrl.selectTarget(const MailNavTarget.inbox()),
                              );
                            case 'digests':
                              unawaited(
                                ctrl.selectTarget(
                                  const MailNavTarget.digests(),
                                ),
                              );
                            case 'feed':
                              unawaited(
                                ctrl.selectTarget(const MailNavTarget.feed()),
                              );
                            case 'settings':
                              widget.onOpenSettings?.call();
                          }
                        },
                        items: [
                          BryfoNavTabItem(
                            id: 'inbox',
                            label: s.navShortInbox,
                            icon: Icons.inbox_outlined,
                            activeIcon: Icons.inbox_rounded,
                            badge: st.unreadSummary?.totalInbox ?? 0,
                          ),
                          BryfoNavTabItem(
                            id: 'digests',
                            label: s.navShortBrief,
                            icon: Icons.auto_awesome_outlined,
                            activeIcon: Icons.auto_awesome_rounded,
                          ),
                          BryfoNavTabItem(
                            id: 'feed',
                            label: s.navShortFeed,
                            icon: Icons.rss_feed_outlined,
                            activeIcon: Icons.rss_feed_rounded,
                          ),
                          BryfoNavTabItem(
                            id: 'settings',
                            label: s.navShortSettings,
                            icon: Icons.settings_outlined,
                            activeIcon: Icons.settings_rounded,
                          ),
                        ],
                      ),
                    ),
                  ],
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
    BryfoColors c,
  ) {
    return Scaffold(
      key: _scaffoldKey,
      backgroundColor: c.background,
      drawer: Drawer(
        width: 272,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.horizontal(
            right: Radius.circular(c.panelRadius),
          ),
        ),
        clipBehavior: Clip.antiAlias,
        child: SafeArea(
          child: _buildSidebar(
            st,
            ctrl,
            settings,
            onAfterNavigate: () => Navigator.of(context).pop(),
          ),
        ),
      ),
      body: ColoredBox(
        color: c.background,
        child: SafeArea(
          child: Padding(
            padding: const EdgeInsets.all(8),
            child: st.activeTarget.isSpecialView
                ? _FloatingPanel(
                    child: Column(
                      children: [
                        _MobileTopBar(
                          title: _targetTitle(st, s),
                          onOpenDrawer: () =>
                              _scaffoldKey.currentState?.openDrawer(),
                          trailing: [
                            IconButton(
                              tooltip: s.composeNew,
                              icon: const Icon(Icons.edit_outlined, size: 19),
                              onPressed: () => widget.onOpenCompose?.call(),
                            ),
                          ],
                        ),
                        Expanded(child: _buildSpecialView(context, st, s)),
                      ],
                    ),
                  )
                : Row(
                    children: [
                      SizedBox(
                        width: 330,
                        child: _FloatingPanel(
                          child: ThreadListPane(
                            state: st,
                            searchFocusNode: _searchFocusNode,
                            headerTitle: _targetTitle(st, s),
                            leadingHeaderWidget: IconButton(
                              tooltip: s.isZh ? '菜单' : 'Menu',
                              icon: const Icon(Icons.menu_rounded, size: 20),
                              onPressed: () =>
                                  _scaffoldKey.currentState?.openDrawer(),
                            ),
                            trailingHeaderActions: [
                              IconButton(
                                tooltip: s.composeNew,
                                icon: const Icon(Icons.edit_outlined, size: 19),
                                onPressed: () => widget.onOpenCompose?.call(),
                              ),
                            ],
                            onSelectThread: (id) =>
                                unawaited(ctrl.selectThread(id)),
                            onToggleMultiSelect: ctrl.toggleMultiSelect,
                            onSelectAllVisible: ctrl.selectAllVisible,
                            onClearMultiSelect: ctrl.clearMultiSelect,
                            onSearchChanged: ctrl.setSearchQuery,
                            onSearchSubmitted: () =>
                                unawaited(ctrl.submitSearchNow()),
                            onToggleSemanticSearch: ctrl.toggleSemanticSearch,
                            onToggleQuickFilter: ctrl.toggleQuickFilter,
                            onClearQuickFilters: ctrl.clearQuickFilters,
                            onSelectCategory: (cat) =>
                                unawaited(ctrl.selectCategory(cat)),
                            onRefresh: ctrl.refresh,
                            onLoadMore: ctrl.loadMore,
                            onArchive: ctrl.archiveThreads,
                            onTrash: ctrl.trashThreads,
                            onMarkRead: ctrl.markRead,
                            onToggleStar: ctrl.toggleStar,
                            onMarkSpam: ctrl.markSpam,
                            onOpenDraft: (d) =>
                                widget.onOpenCompose?.call(draft: d),
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: _FloatingPanel(
                          child: _buildReadingPane(
                            st,
                            ctrl,
                            showBackButton: false,
                            useModalAiSheet: true,
                          ),
                        ),
                      ),
                    ],
                  ),
          ),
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
    final isMd3e = c.designSystem == BryfoDesignSystem.md3e;

    return Scaffold(
      key: _scaffoldKey,
      backgroundColor: c.background,
      drawer: isMd3e
          ? Drawer(
              width: 276,
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.horizontal(
                  right: Radius.circular(c.panelRadius),
                ),
              ),
              clipBehavior: Clip.antiAlias,
              child: SafeArea(
                child: _buildSidebar(
                  st,
                  ctrl,
                  settings,
                  onAfterNavigate: () => Navigator.of(context).pop(),
                ),
              ),
            )
          : null,
      body: ColoredBox(
        color: c.background,
        child: Column(
          children: [
            if (widget.topBarBuilder != null) widget.topBarBuilder!(context),
            Expanded(
              child: Padding(
                padding: const EdgeInsets.fromLTRB(10, 4, 10, 10),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    if (widget.workspaceRailBuilder != null) ...[
                      SizedBox(
                        width: 56,
                        child: _FloatingPanel(
                          color: isMd3e ? c.surfaceSecondary : c.surface,
                          child: widget.workspaceRailBuilder!(context),
                        ),
                      ),
                      const SizedBox(width: 10),
                    ],

                    // Signature MD3E 88px Navigation Rail OR 232px full sidebar
                    if (isMd3e)
                      SizedBox(
                        width: 88,
                        child: _FloatingPanel(
                          color: c.surfaceSecondary,
                          radius: 28,
                          child: _Md3eNavigationRail(
                            state: st,
                            strings: s,
                            onSelectTarget: (target) =>
                                unawaited(ctrl.selectTarget(target)),
                            onSelectAccount: (id) =>
                                unawaited(ctrl.selectAccount(id)),
                            onCompose: widget.onOpenCompose != null
                                ? () => widget.onOpenCompose!()
                                : null,
                            onOpenAllFolders: () =>
                                _scaffoldKey.currentState?.openDrawer(),
                            onOpenSettings: widget.onOpenSettings,
                          ),
                        ),
                      )
                    else
                      SizedBox(
                        width: 232,
                        child: _FloatingPanel(
                          child: _buildSidebar(st, ctrl, settings),
                        ),
                      ),
                    const SizedBox(width: 10),

                    if (st.activeTarget.isSpecialView)
                      Expanded(
                        child: _FloatingPanel(
                          child: _buildSpecialView(context, st, s),
                        ),
                      )
                    else ...[
                      // Resizable ThreadList pane (320..460px)
                      SizedBox(
                        width: _listPaneWidth,
                        child: _FloatingPanel(
                          child: ThreadListPane(
                            state: st,
                            searchFocusNode: _searchFocusNode,
                            headerTitle: _targetTitle(st, s),
                            trailingHeaderActions: [
                              IconButton(
                                tooltip: s.refresh,
                                icon:
                                    const Icon(Icons.refresh_rounded, size: 18),
                                visualDensity: VisualDensity.compact,
                                onPressed: () => unawaited(ctrl.refresh()),
                              ),
                            ],
                            onSelectThread: (id) =>
                                unawaited(ctrl.selectThread(id)),
                            onToggleMultiSelect: ctrl.toggleMultiSelect,
                            onSelectAllVisible: ctrl.selectAllVisible,
                            onClearMultiSelect: ctrl.clearMultiSelect,
                            onSearchChanged: ctrl.setSearchQuery,
                            onSearchSubmitted: () =>
                                unawaited(ctrl.submitSearchNow()),
                            onToggleSemanticSearch: ctrl.toggleSemanticSearch,
                            onToggleQuickFilter: ctrl.toggleQuickFilter,
                            onClearQuickFilters: ctrl.clearQuickFilters,
                            onSelectCategory: (cat) =>
                                unawaited(ctrl.selectCategory(cat)),
                            onRefresh: ctrl.refresh,
                            onLoadMore: ctrl.loadMore,
                            onArchive: ctrl.archiveThreads,
                            onTrash: ctrl.trashThreads,
                            onMarkRead: ctrl.markRead,
                            onToggleStar: ctrl.toggleStar,
                            onMarkSpam: ctrl.markSpam,
                            onOpenDraft: (d) =>
                                widget.onOpenCompose?.call(draft: d),
                          ),
                        ),
                      ),

                      // Airy draggable gap between List & Reading pane
                      _PaneDivider(
                        onDragDelta: (dx) {
                          setState(() {
                            _listPaneWidth =
                                (_listPaneWidth + dx).clamp(320.0, 460.0);
                          });
                        },
                      ),

                      // Reading pane
                      Expanded(
                        child: _FloatingPanel(
                          child: _buildReadingPane(
                            st,
                            ctrl,
                            showBackButton: false,
                          ),
                        ),
                      ),

                      // Optional 4th AI Sidebar (340..420px)
                      if (_aiSidebarOpen &&
                          widget.aiSidebarBuilder != null) ...[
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
                          child: _FloatingPanel(
                            child: widget.aiSidebarBuilder!(
                              context,
                              st.activeThread,
                              () => setState(() => _aiSidebarOpen = false),
                            ),
                          ),
                        ),
                      ],
                    ],
                  ],
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Floating rounded workspace panel tailored to each design system:
/// - `liquidGlass`: Crisp rounded panel with subtle `1px` hairline border.
/// - `miuix`: Borderless continuous-curvature HyperOS squircle panel.
/// - `md3e`: Borderless tonal Material 3 Expressive rounded panel.
class _FloatingPanel extends StatelessWidget {
  const _FloatingPanel({
    required this.child,
    this.color,
    this.radius,
  });

  final Widget child;
  final Color? color;
  final double? radius;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final effectiveRadius = radius ?? c.panelRadius;

    final ShapeBorder shape = switch (c.designSystem) {
      BryfoDesignSystem.liquidGlass => RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(effectiveRadius),
          side: BorderSide(
            color: c.border.withValues(alpha: isDark ? 0.50 : 0.72),
            width: 1.0,
          ),
        ),
      BryfoDesignSystem.miuix => bryfoSquircleShape(effectiveRadius),
      BryfoDesignSystem.md3e => RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(effectiveRadius),
        ),
    };

    return Material(
      color: color ?? c.surface,
      shape: shape,
      clipBehavior: Clip.antiAlias,
      child: child,
    );
  }
}

/// Signature 88px Material 3 Expressive desktop Navigation Rail.
class _Md3eNavigationRail extends StatelessWidget {
  const _Md3eNavigationRail({
    required this.state,
    required this.strings,
    required this.onSelectTarget,
    required this.onSelectAccount,
    required this.onOpenAllFolders,
    this.onCompose,
    this.onOpenSettings,
  });

  final MailWorkspaceState state;
  final AppStrings strings;
  final ValueChanged<MailNavTarget> onSelectTarget;
  final ValueChanged<String?> onSelectAccount;
  final VoidCallback onOpenAllFolders;
  final VoidCallback? onCompose;
  final VoidCallback? onOpenSettings;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final unread = state.unreadSummary;
    final byRole = unread?.byRole ?? const <String, int>{};

    final destinations = <(
      MailNavTarget target,
      String label,
      IconData icon,
      IconData activeIcon,
      int badge,
    )>[
      (
        const MailNavTarget.inbox(),
        strings.navShortInbox,
        Icons.inbox_outlined,
        Icons.inbox_rounded,
        byRole['inbox'] ?? unread?.totalInbox ?? 0,
      ),
      (
        const MailNavTarget.awaiting(),
        strings.isZh ? '待回复' : 'Awaiting',
        Icons.reply_all_outlined,
        Icons.reply_all_rounded,
        unread?.awaitingCount ?? 0,
      ),
      (
        const MailNavTarget.digests(),
        strings.navShortBrief,
        Icons.auto_awesome_outlined,
        Icons.auto_awesome_rounded,
        0,
      ),
      (
        const MailNavTarget.feed(),
        strings.navShortFeed,
        Icons.rss_feed_outlined,
        Icons.rss_feed_rounded,
        0,
      ),
      (
        const MailNavTarget.screener(),
        strings.navShortScreener,
        Icons.shield_outlined,
        Icons.shield_rounded,
        unread?.screenerCount ?? 0,
      ),
    ];

    final accounts = state.accounts.take(3).toList(growable: false);

    return Column(
      children: [
        const SizedBox(height: 14),
        // Top 56x56 M3E Expressive rounded-square tertiaryContainer Compose FAB
        if (onCompose != null)
          BryfoAdaptiveFab(
            onPressed: onCompose,
            icon: Icons.edit_outlined,
            tooltip: strings.composeNew,
          ),
        const SizedBox(height: 14),

        // Stacked M3E destinations with 56x32 pill active indicator
        Expanded(
          child: SingleChildScrollView(
            padding: const EdgeInsets.symmetric(horizontal: 6),
            child: Column(
              children: [
                for (final dest in destinations)
                  _Md3eRailItem(
                    label: dest.$2,
                    icon: dest.$3,
                    activeIcon: dest.$4,
                    badge: dest.$5,
                    selected: state.activeTarget == dest.$1,
                    onTap: () => onSelectTarget(dest.$1),
                  ),
              ],
            ),
          ),
        ),

        // Bottom: Full folder/account drawer + account monograms + Settings
        const SizedBox(height: 6),
        Tooltip(
          message: strings.moreFolders,
          child: IconButton(
            onPressed: onOpenAllFolders,
            icon: Icon(Icons.menu_open_rounded, size: 20, color: c.muted),
          ),
        ),
        if (accounts.isNotEmpty) ...[
          const SizedBox(height: 4),
          Wrap(
            spacing: 4,
            runSpacing: 4,
            alignment: WrapAlignment.center,
            children: [
              for (final acc in accounts)
                _AccountMonogramBadge(
                  account: acc,
                  selected: state.accountFilter == acc.id,
                  onTap: () => onSelectAccount(
                    state.accountFilter == acc.id ? null : acc.id,
                  ),
                ),
            ],
          ),
          const SizedBox(height: 4),
        ],
        if (onOpenSettings != null)
          Tooltip(
            message: strings.settingsTitle,
            child: IconButton(
              onPressed: onOpenSettings,
              icon: Icon(Icons.settings_outlined, size: 20, color: c.muted),
            ),
          ),
        const SizedBox(height: 10),
      ],
    );
  }
}

class _Md3eRailItem extends StatelessWidget {
  const _Md3eRailItem({
    required this.label,
    required this.icon,
    required this.activeIcon,
    required this.badge,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final IconData icon;
  final IconData activeIcon;
  final int badge;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final duration = BryfoMotion.durationFor(BryfoDesignSystem.md3e);
    final curve = BryfoMotion.curveFor(BryfoDesignSystem.md3e);
    final fg = selected ? c.accentSoftForeground : c.muted;
    final badgeText = badge > 99 ? '99+' : '$badge';

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Semantics(
        button: true,
        selected: selected,
        label: label,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(18),
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: 4),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                AnimatedContainer(
                  duration: duration,
                  curve: curve,
                  width: 56,
                  height: 32,
                  alignment: Alignment.center,
                  decoration: BoxDecoration(
                    color: selected ? c.activePillBg : Colors.transparent,
                    borderRadius: BorderRadius.circular(999),
                  ),
                  child: Stack(
                    clipBehavior: Clip.none,
                    children: [
                      Icon(
                        selected ? activeIcon : icon,
                        size: 21,
                        color: fg,
                      ),
                      if (badge > 0)
                        Positioned(
                          top: -5,
                          right: -12,
                          child: Container(
                            constraints: const BoxConstraints(
                              minWidth: 16,
                              minHeight: 15,
                            ),
                            padding: const EdgeInsets.symmetric(horizontal: 4),
                            alignment: Alignment.center,
                            decoration: BoxDecoration(
                              color: c.danger,
                              borderRadius: BorderRadius.circular(999),
                            ),
                            child: Text(
                              badgeText,
                              maxLines: 1,
                              style: TextStyle(
                                fontSize: BryfoTypography.minFontSize,
                                fontWeight: FontWeight.w700,
                                color: c.dangerForeground,
                                height: 1.0,
                                fontFeatures: BryfoTypography.tabularNums,
                              ),
                            ),
                          ),
                        ),
                    ],
                  ),
                ),
                const SizedBox(height: 4),
                Text(
                  label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: BryfoTypography.minFontSize,
                    fontWeight: selected ? FontWeight.w700 : FontWeight.w500,
                    color: selected ? c.foreground : c.muted,
                    height: 1.05,
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _AccountMonogramBadge extends StatelessWidget {
  const _AccountMonogramBadge({
    required this.account,
    required this.selected,
    required this.onTap,
  });

  final MailAccount account;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final tone = parseMailHexColor(account.colorHex, c.accent);
    final raw = account.displayName.isNotEmpty
        ? account.displayName.trim()
        : account.email.trim();
    final letter = raw.isNotEmpty ? raw.characters.first.toUpperCase() : '?';

    return Tooltip(
      message: account.email,
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(999),
        child: Container(
          width: 24,
          height: 24,
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: selected ? tone : tone.withValues(alpha: 0.18),
            shape: BoxShape.circle,
            border: selected
                ? Border.all(color: c.foreground, width: 1.5)
                : null,
          ),
          child: Text(
            letter,
            style: TextStyle(
              fontSize: BryfoTypography.minFontSize,
              fontWeight: FontWeight.w700,
              color: selected ? Colors.white : tone,
              height: 1.0,
            ),
          ),
        ),
      ),
    );
  }
}

class _MobileTopBar extends StatelessWidget {
  const _MobileTopBar({
    required this.title,
    required this.onOpenDrawer,
    this.trailing = const <Widget>[],
  });

  final String title;
  final VoidCallback onOpenDrawer;
  final List<Widget> trailing;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    return Container(
      height: 50,
      padding: const EdgeInsets.symmetric(horizontal: 6),
      color: c.background,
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
                fontSize: 16,
                fontWeight: FontWeight.w600,
                color: c.foreground,
              ),
            ),
          ),
          ...trailing,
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
  bool _dragging = false;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final active = _hovered || _dragging;
    return MouseRegion(
      cursor: SystemMouseCursors.resizeColumn,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        behavior: HitTestBehavior.translucent,
        onHorizontalDragStart: (_) => setState(() => _dragging = true),
        onHorizontalDragEnd: (_) => setState(() => _dragging = false),
        onHorizontalDragCancel: () => setState(() => _dragging = false),
        onHorizontalDragUpdate: (details) => widget.onDragDelta(details.delta.dx),
        child: SizedBox(
          width: 10,
          child: Center(
            child: AnimatedContainer(
              duration: const Duration(milliseconds: 140),
              curve: Curves.easeOutCubic,
              width: active ? 4.0 : 2.0,
              height: active ? 44.0 : 0.0,
              decoration: BoxDecoration(
                color: active
                    ? c.accent.withValues(alpha: 0.72)
                    : Colors.transparent,
                borderRadius: BorderRadius.circular(999),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
