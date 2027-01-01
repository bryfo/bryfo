import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/services.dart';
import 'package:intl/intl.dart';
import 'package:material_ui/material_ui.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';
import '../state/mail_state.dart';
import 'mail_sidebar.dart';

/// Formats an ISO-8601 timestamp into a compact list-row string (`tabular-nums`).
String formatMailTimestamp(String iso, {DateTime? now}) {
  final parsed = DateTime.tryParse(iso);
  if (parsed == null) return '';
  final local = parsed.toLocal();
  final ref = (now ?? DateTime.now()).toLocal();
  final sameDay = local.year == ref.year &&
      local.month == ref.month &&
      local.day == ref.day;
  if (sameDay) {
    return DateFormat('HH:mm').format(local);
  }
  if (local.year == ref.year) {
    return DateFormat('MM/dd').format(local);
  }
  return DateFormat('yyyy/MM/dd').format(local);
}

/// Returns the account localpart before `@` for compact multi-account badges.
String accountLocalPart(String email) {
  final trimmed = email.trim();
  if (trimmed.isEmpty) return '';
  final at = trimmed.indexOf('@');
  return at > 0 ? trimmed.substring(0, at) : trimmed;
}

/// High-density 120Hz thread list pane obeying every `DESIGN.md` rule:
/// - Inline search bar with trailing Semantic Search toggle
/// - Quick filter pills & Inbox AI category tabs expand when search is focused/active
/// - Selected thread marked with 3px left accent vertical bar + `activePillBg`
/// - Multi-account 6px color dot + localpart before `@` beside timestamp
/// - Inline `OtpButton` pill (strictly hidden on Spam & Trash)
/// - Custom labels capped at max 2 per row + `+N` overflow badge
/// - Warning color ONLY for overdue `followupTriggered == true`
/// - Mobile swipe-to-reveal action buttons (tap to act, single open row, undo toast)
/// - Desktop multi-select batch toolbar & right-click context menu
/// - Pull-to-refresh & infinite scroll pagination
class ThreadListPane extends StatefulWidget {
  const ThreadListPane({
    super.key,
    required this.state,
    required this.onSelectThread,
    required this.onToggleMultiSelect,
    required this.onSelectAllVisible,
    required this.onClearMultiSelect,
    required this.onSearchChanged,
    required this.onSearchSubmitted,
    required this.onToggleSemanticSearch,
    required this.onToggleQuickFilter,
    required this.onClearQuickFilters,
    required this.onSelectCategory,
    required this.onRefresh,
    required this.onLoadMore,
    required this.onArchive,
    required this.onTrash,
    required this.onMarkRead,
    required this.onToggleStar,
    required this.onMarkSpam,
    this.onCancelScheduled,
    this.onOpenDraft,
    this.searchFocusNode,
    this.leadingHeaderWidget,
    this.headerTitle,
    this.trailingHeaderActions,
    this.showAccountIndicator = true,
  });

  final MailWorkspaceState state;
  final ValueChanged<String> onSelectThread;
  final ValueChanged<String> onToggleMultiSelect;
  final VoidCallback onSelectAllVisible;
  final VoidCallback onClearMultiSelect;
  final ValueChanged<String> onSearchChanged;
  final VoidCallback onSearchSubmitted;
  final VoidCallback onToggleSemanticSearch;
  final void Function({bool? unreadOnly, bool? hasAttachment, bool? starredOnly})
      onToggleQuickFilter;
  final VoidCallback onClearQuickFilters;
  final ValueChanged<String> onSelectCategory;
  final Future<void> Function() onRefresh;
  final Future<void> Function() onLoadMore;
  final Future<VoidCallback?> Function(List<String> ids) onArchive;
  final Future<VoidCallback?> Function(List<String> ids) onTrash;
  final Future<VoidCallback?> Function(List<String> ids, bool read) onMarkRead;
  final Future<VoidCallback?> Function(List<String> ids, bool starred) onToggleStar;
  final Future<VoidCallback?> Function(List<String> ids, {bool notSpam}) onMarkSpam;
  final Future<void> Function(String messageId)? onCancelScheduled;
  final ValueChanged<Draft>? onOpenDraft;

  final FocusNode? searchFocusNode;
  final Widget? leadingHeaderWidget;
  final String? headerTitle;
  final List<Widget>? trailingHeaderActions;
  final bool showAccountIndicator;

  @override
  State<ThreadListPane> createState() => _ThreadListPaneState();
}

class _ThreadListPaneState extends State<ThreadListPane> {
  final ScrollController _scrollController = ScrollController();
  final ValueNotifier<String?> _openSwipeId = ValueNotifier<String?>(null);
  late final TextEditingController _searchController;
  late final FocusNode _searchFocus;
  bool _ownsFocusNode = false;
  bool _searchFocused = false;

  @override
  void initState() {
    super.initState();
    _searchController = TextEditingController(text: widget.state.searchQuery);
    if (widget.searchFocusNode != null) {
      _searchFocus = widget.searchFocusNode!;
    } else {
      _searchFocus = FocusNode();
      _ownsFocusNode = true;
    }
    _searchFocus.addListener(_onFocusChanged);
    _scrollController.addListener(_onScroll);
  }

  @override
  void didUpdateWidget(covariant ThreadListPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.state.searchQuery != _searchController.text &&
        !_searchFocus.hasFocus) {
      _searchController.text = widget.state.searchQuery;
    }
    if ((widget.state.isMultiSelecting ||
            oldWidget.state.activeTarget != widget.state.activeTarget) &&
        _openSwipeId.value != null) {
      _openSwipeId.value = null;
    }
  }

  @override
  void dispose() {
    _openSwipeId.dispose();
    _searchFocus.removeListener(_onFocusChanged);
    if (_ownsFocusNode) _searchFocus.dispose();
    _searchController.dispose();
    _scrollController.removeListener(_onScroll);
    _scrollController.dispose();
    super.dispose();
  }

  void _onFocusChanged() {
    if (mounted) {
      setState(() => _searchFocused = _searchFocus.hasFocus);
    }
  }

  void _onScroll() {
    if (!_scrollController.hasClients) return;
    final pos = _scrollController.position;
    if (pos.pixels >= pos.maxScrollExtent - 280) {
      unawaited(widget.onLoadMore());
    }
  }

  Future<void> _runWithUndo(
    BuildContext context,
    Future<VoidCallback?> Function() op,
    String message,
  ) async {
    final messenger = ScaffoldMessenger.maybeOf(context);
    final colors = context.bryfo;
    final strings = AppStrings.maybeOf(context);
    final undo = await op();
    if (undo == null || messenger == null) return;
    showBryfoUndoBannerOnMessenger(
      messenger,
      colors: colors,
      strings: strings,
      message: message,
      onUndo: undo,
    );
  }

  Future<void> _showContextMenu(
    BuildContext context,
    Offset globalPos,
    ThreadSummary thread,
  ) async {
    final s = AppStrings.maybeOf(context);
    final c = context.bryfo;
    final overlay = Overlay.of(context).context.findRenderObject() as RenderBox?;
    if (overlay == null) return;

    final selected = await showMenu<String>(
      context: context,
      position: RelativeRect.fromRect(
        globalPos & const Size(1, 1),
        Offset.zero & overlay.size,
      ),
      items: [
        PopupMenuItem(
          value: 'read',
          child: Text(thread.isUnread ? s.markRead : s.markUnread),
        ),
        PopupMenuItem(
          value: 'star',
          child: Text(thread.isStarred ? s.unstar : s.star),
        ),
        PopupMenuItem(value: 'archive', child: Text(s.archive)),
        PopupMenuItem(
          value: 'spam',
          child: Text(widget.state.activeTarget.isSpam ? s.notSpam : s.markSpam),
        ),
        PopupMenuItem(
          value: 'trash',
          child: Text(s.moveToTrash, style: TextStyle(color: c.danger)),
        ),
      ],
    );
    if (!context.mounted || selected == null) return;
    switch (selected) {
      case 'read':
        await widget.onMarkRead([thread.id], thread.isUnread);
      case 'star':
        await widget.onToggleStar([thread.id], !thread.isStarred);
      case 'archive':
        await _runWithUndo(
          context,
          () => widget.onArchive([thread.id]),
          s.threadArchivedUndo,
        );
      case 'spam':
        final notSpam = widget.state.activeTarget.isSpam;
        await _runWithUndo(
          context,
          () => widget.onMarkSpam([thread.id], notSpam: notSpam),
          s.threadSpamUndo,
        );
      case 'trash':
        await _runWithUndo(
          context,
          () => widget.onTrash([thread.id]),
          s.threadTrashedUndo,
        );
    }
  }

  String _categoryLabel(AppStrings s, String category) => switch (category) {
        MailAiCategories.primary => s.folderPrimary,
        MailAiCategories.updates => s.folderUpdates,
        MailAiCategories.newsletters => s.folderNewsletters,
        MailAiCategories.promotions => s.folderPromotions,
        MailAiCategories.social => s.folderSocial,
        _ => s.isZh ? '全部' : 'All',
      };

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final st = widget.state;
    final threads = st.visibleThreads;
    final isMobile = MediaQuery.sizeOf(context).width < 700;
    final system = c.designSystem;
    final isMd3e = c.useConnectedCards;
    final isMiuix = system == BryfoDesignSystem.miuix;
    final isLiquidGlass = system == BryfoDesignSystem.liquidGlass;
    final outerCanvas = (isMd3e || isMiuix) ? c.background : c.surface;
    final quickSegmentValue = st.quickFilters.unreadOnly
        ? 'unread'
        : (st.quickFilters.starredOnly
            ? 'starred'
            : (st.quickFilters.hasAttachment ? 'attachment' : 'all'));
    final expandFilters = _searchFocused ||
        st.searchQuery.trim().isNotEmpty ||
        st.quickFilters.hasAttachment ||
        (st.activeTarget.isInbox && st.aiCategory != MailAiCategories.all);

    return Container(
      color: outerCanvas,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Compact Header + Search Row (or Batch Toolbar when multi-selecting)
          if (st.isMultiSelecting)
            _BatchToolbar(
              count: st.multiSelectedIds.length,
              onSelectAll: widget.onSelectAllVisible,
              onClear: widget.onClearMultiSelect,
              onMarkRead: () =>
                  widget.onMarkRead(st.multiSelectedIds.toList(), true),
              onArchive: () => _runWithUndo(
                context,
                () => widget.onArchive(st.multiSelectedIds.toList()),
                s.threadArchivedUndo,
              ),
              onTrash: () => _runWithUndo(
                context,
                () => widget.onTrash(st.multiSelectedIds.toList()),
                s.threadTrashedUndo,
              ),
            )
          else
            Padding(
              padding: const EdgeInsets.fromLTRB(10, 8, 10, 6),
              child: Row(
                children: [
                  ?widget.leadingHeaderWidget,
                  if (widget.headerTitle != null) ...[
                    Expanded(
                      child: Text(
                        widget.headerTitle!,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: isMiuix ? 17 : 15,
                          fontWeight: isMiuix ? FontWeight.w700 : FontWeight.w600,
                          color: c.foreground,
                        ),
                      ),
                    ),
                    ...?widget.trailingHeaderActions,
                  ],
                ],
              ),
            ),

          // Borderless pill search bar with trailing Semantic Search toggle
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 2, 10, 8),
            child: BryfoSearchField(
              controller: _searchController,
              focusNode: _searchFocus,
              hintText: s.searchPlaceholder,
              onChanged: widget.onSearchChanged,
              onSubmitted: (_) => widget.onSearchSubmitted(),
              trailing: Tooltip(
                message: s.semanticSearch,
                child: InkWell(
                  onTap: widget.onToggleSemanticSearch,
                  borderRadius: BorderRadius.circular(999),
                  child: AnimatedContainer(
                    duration: BryfoMotion.durationFor(system),
                    curve: BryfoMotion.curveFor(system),
                    padding: const EdgeInsets.symmetric(
                      horizontal: 7,
                      vertical: 5,
                    ),
                    decoration: BoxDecoration(
                      color: st.semanticSearch
                          ? (isMd3e ? c.tertiaryContainer : c.accentSoft)
                          : Colors.transparent,
                      borderRadius: BorderRadius.circular(999),
                    ),
                    child: Icon(
                      Icons.auto_awesome_rounded,
                      size: 16,
                      color: st.semanticSearch
                          ? (isMd3e
                              ? c.onTertiaryContainer
                              : c.accentSoftForeground)
                          : c.muted,
                    ),
                  ),
                ),
              ),
            ),
          ),

          // Native adaptive quick filter segmented strip
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 0, 10, 8),
            child: SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: BryfoAdaptiveSegmented<String>(
                compact: true,
                value: quickSegmentValue,
                onChanged: (next) {
                  switch (next) {
                    case 'all':
                      widget.onClearQuickFilters();
                    case 'unread':
                      widget.onToggleQuickFilter(
                        unreadOnly: true,
                        starredOnly: false,
                        hasAttachment: false,
                      );
                    case 'starred':
                      widget.onToggleQuickFilter(
                        unreadOnly: false,
                        starredOnly: true,
                        hasAttachment: false,
                      );
                  }
                },
                options: <BryfoSegmentOption<String>>[
                  BryfoSegmentOption<String>(
                    value: 'all',
                    label: s.isZh ? '全部' : 'All',
                  ),
                  BryfoSegmentOption<String>(
                    value: 'unread',
                    label: s.filterUnread,
                  ),
                  BryfoSegmentOption<String>(
                    value: 'starred',
                    label: s.filterStarred,
                  ),
                ],
              ),
            ),
          ),

          // Expandable Inbox AI category tabs + attachment filter when search active
          AnimatedSize(
            duration: BryfoMotion.durationFor(system),
            curve: BryfoMotion.curveFor(system),
            alignment: Alignment.topCenter,
            child: expandFilters
                ? Padding(
                    padding: const EdgeInsets.fromLTRB(10, 0, 10, 8),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        if (st.activeTarget.isInbox)
                          SingleChildScrollView(
                            scrollDirection: Axis.horizontal,
                            padding: const EdgeInsets.only(bottom: 6),
                            child: Row(
                              children: [
                                for (final cat in MailAiCategories.ordered)
                                  Padding(
                                    padding: const EdgeInsets.only(right: 6),
                                    child: _FilterPill(
                                      label: _categoryLabel(s, cat),
                                      selected: st.aiCategory == cat,
                                      onTap: () => widget.onSelectCategory(cat),
                                    ),
                                  ),
                              ],
                            ),
                          ),
                        SingleChildScrollView(
                          scrollDirection: Axis.horizontal,
                          child: Row(
                            children: [
                              _FilterPill(
                                label: s.filterHasAttachments,
                                selected: st.quickFilters.hasAttachment,
                                onTap: () => widget.onToggleQuickFilter(
                                  hasAttachment: !st.quickFilters.hasAttachment,
                                ),
                              ),
                              if (st.quickFilters.hasAny) ...[
                                const SizedBox(width: 6),
                                InkWell(
                                  onTap: widget.onClearQuickFilters,
                                  borderRadius: BorderRadius.circular(999),
                                  child: Padding(
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: 6,
                                      vertical: 3,
                                    ),
                                    child: Text(
                                      s.clear,
                                      style: TextStyle(
                                        fontSize: BryfoTypography.minFontSize,
                                        color: c.muted,
                                      ),
                                    ),
                                  ),
                                ),
                              ],
                            ],
                          ),
                        ),
                      ],
                    ),
                  )
                : const SizedBox.shrink(),
          ),

          if (st.error != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(10, 0, 10, 6),
              child: BryfoErrorBanner(
                message: st.error!,
                onRetry: widget.onRefresh,
                retryLabel: s.retry,
              ),
            ),

          if (isLiquidGlass && c.borderWidth > 1.0)
            Divider(color: c.separator, height: 1),

          // Scheduled messages strip when viewing Scheduled folder
          if (st.activeTarget.isScheduled && st.scheduledMessages.isNotEmpty)
            _ScheduledListBanner(
              items: st.scheduledMessages,
              onCancel: widget.onCancelScheduled,
            ),

          // Drafts quick strip when viewing Drafts folder
          if (st.activeTarget.isDrafts && st.drafts.isNotEmpty)
            _DraftsStrip(
              drafts: st.drafts,
              onOpenDraft: widget.onOpenDraft,
            ),

          // Thread list body
          Expanded(
            child: st.loading && threads.isEmpty
                ? const Center(child: CircularProgressIndicator())
                : RefreshIndicator(
                    onRefresh: widget.onRefresh,
                    color: c.accent,
                    child: threads.isEmpty
                        ? ListView(
                            physics: const AlwaysScrollableScrollPhysics(),
                            padding: EdgeInsets.only(bottom: isMobile ? 104 : 16),
                            children: [
                              const SizedBox(height: 64),
                              BryfoEmptyState(
                                icon: Icons.inbox_outlined,
                                title: st.searchQuery.trim().isNotEmpty
                                    ? s.noResults
                                    : s.emptyFolderTitle,
                                subtitle: s.emptyFolderSubtitle,
                              ),
                            ],
                          )
                        : NotificationListener<ScrollStartNotification>(
                            onNotification: (notification) {
                              if (notification.dragDetails != null &&
                                  _openSwipeId.value != null) {
                                _openSwipeId.value = null;
                              }
                              return false;
                            },
                            child: ListView.separated(
                              controller: _scrollController,
                              physics: const AlwaysScrollableScrollPhysics(),
                              padding: EdgeInsets.fromLTRB(
                                0,
                                isMd3e || isMiuix ? 2 : 0,
                                0,
                                isMobile ? 104 : 14,
                              ),
                              itemCount:
                                  threads.length + (st.loadingMore ? 1 : 0),
                              separatorBuilder: (_, index) {
                                if (isMd3e) {
                                  return const SizedBox(height: 3);
                                }
                                if (index >= threads.length - 1) {
                                  return const SizedBox.shrink();
                                }
                                return Container(
                                  margin: EdgeInsets.symmetric(
                                    horizontal: isMiuix || isLiquidGlass ? 10 : 0,
                                  ),
                                  color: c.surface,
                                  child: Divider(
                                    color: c.separator,
                                    height: 0.5,
                                    thickness: 0.5,
                                    indent: 64,
                                    endIndent: 12,
                                  ),
                                );
                              },
                              itemBuilder: (context, index) {
                                if (index >= threads.length) {
                                  return const Padding(
                                    padding: EdgeInsets.all(16),
                                    child: Center(
                                      child: SizedBox.square(
                                        dimension: 20,
                                        child: CircularProgressIndicator(
                                          strokeWidth: 2,
                                        ),
                                      ),
                                    ),
                                  );
                                }
                                final thread = threads[index];
                                final isTrashOrSpam =
                                    st.activeTarget.isTrash ||
                                        st.activeTarget.isSpam;
                                final sheetRadius = isMiuix ? 20.0 : 22.0;
                                final BorderRadius itemRadius;
                                if (isMd3e) {
                                  itemRadius = bryfoConnectedCardRadius(
                                    system: system,
                                    index: index,
                                    count: threads.length,
                                  );
                                } else if (threads.length == 1) {
                                  itemRadius = BorderRadius.circular(sheetRadius);
                                } else if (index == 0) {
                                  itemRadius = BorderRadius.vertical(
                                    top: Radius.circular(sheetRadius),
                                  );
                                } else if (index == threads.length - 1) {
                                  itemRadius = BorderRadius.vertical(
                                    bottom: Radius.circular(sheetRadius),
                                  );
                                } else {
                                  itemRadius = BorderRadius.zero;
                                }

                                return _ThreadListRow(
                                  key: ValueKey<String>(thread.id),
                                  thread: thread,
                                  openSwipeId: _openSwipeId,
                                  selected: thread.id == st.selectedThreadId,
                                  multiSelected:
                                      st.multiSelectedIds.contains(thread.id),
                                  showCheckbox: st.isMultiSelecting,
                                  showAccountBadge:
                                      widget.showAccountIndicator &&
                                          st.accounts.length > 1,
                                  allowOtpPill: st.activeTarget.allowsOtpPill,
                                  itemRadius: itemRadius,
                                  horizontalMargin:
                                      (isMd3e || isMiuix || isLiquidGlass)
                                          ? 10.0
                                          : 0.0,
                                  onTap: () {
                                    if (_openSwipeId.value != null) {
                                      _openSwipeId.value = null;
                                      return;
                                    }
                                    if (st.isMultiSelecting) {
                                      widget.onToggleMultiSelect(thread.id);
                                    } else {
                                      widget.onSelectThread(thread.id);
                                    }
                                  },
                                  onLongPress: () {
                                    _openSwipeId.value = null;
                                    widget.onToggleMultiSelect(thread.id);
                                  },
                                  onToggleMultiSelect: () {
                                    _openSwipeId.value = null;
                                    widget.onToggleMultiSelect(thread.id);
                                  },
                                  onToggleStar: () => widget.onToggleStar(
                                    [thread.id],
                                    !thread.isStarred,
                                  ),
                                  onOtpCopied: () {
                                    if (thread.isUnread) {
                                      unawaited(
                                        widget.onMarkRead([thread.id], true),
                                      );
                                    }
                                    showBryfoUndoBanner(
                                      context,
                                      message: s.otpCopiedToast(
                                        thread.otpCode ?? '',
                                      ),
                                      onUndo: () {},
                                      undoLabel: s.done,
                                      duration: const Duration(seconds: 2),
                                    );
                                  },
                                  onSecondaryTapDown: (details) =>
                                      _showContextMenu(
                                    context,
                                    details.globalPosition,
                                    thread,
                                  ),
                                  onSwipeArchive:
                                      (isTrashOrSpam || st.activeTarget.isArchive)
                                          ? null
                                          : () => _runWithUndo(
                                                context,
                                                () => widget
                                                    .onArchive([thread.id]),
                                                s.threadArchivedUndo,
                                              ),
                                  onSwipeTrash: isTrashOrSpam
                                      ? null
                                      : () => _runWithUndo(
                                            context,
                                            () => widget.onTrash([thread.id]),
                                            s.threadTrashedUndo,
                                          ),
                                  onSwipeToggleRead: () async {
                                    await widget.onMarkRead(
                                      [thread.id],
                                      thread.isUnread,
                                    );
                                  },
                                );
                              },
                            ),
                          ),
                  ),
          ),
        ],
      ),
    );
  }
}

class _ThreadListRow extends StatelessWidget {
  const _ThreadListRow({
    super.key,
    required this.thread,
    required this.openSwipeId,
    required this.selected,
    required this.multiSelected,
    required this.showCheckbox,
    required this.showAccountBadge,
    required this.allowOtpPill,
    required this.itemRadius,
    required this.horizontalMargin,
    required this.onTap,
    required this.onLongPress,
    required this.onToggleMultiSelect,
    required this.onToggleStar,
    required this.onOtpCopied,
    required this.onSecondaryTapDown,
    required this.onSwipeArchive,
    required this.onSwipeTrash,
    required this.onSwipeToggleRead,
  });

  final ThreadSummary thread;
  final ValueNotifier<String?> openSwipeId;
  final bool selected;
  final bool multiSelected;
  final bool showCheckbox;
  final bool showAccountBadge;
  final bool allowOtpPill;
  final BorderRadius itemRadius;
  final double horizontalMargin;
  final VoidCallback onTap;
  final VoidCallback onLongPress;
  final VoidCallback onToggleMultiSelect;
  final VoidCallback onToggleStar;
  final VoidCallback onOtpCopied;
  final GestureTapDownCallback onSecondaryTapDown;
  final Future<void> Function()? onSwipeArchive;
  final Future<void> Function()? onSwipeTrash;
  final Future<void> Function() onSwipeToggleRead;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final system = c.designSystem;
    final isMd3e = c.useConnectedCards;
    final isMiuix = system == BryfoDesignSystem.miuix;
    final isLiquidGlass = system == BryfoDesignSystem.liquidGlass;
    final isActive = selected || multiSelected;

    final sender = thread.primarySender.isNotEmpty
        ? thread.primarySender
        : (thread.participants.isNotEmpty
            ? (thread.participants.first.name.isNotEmpty
                ? thread.participants.first.name
                : thread.participants.first.email)
            : '');
    final senderEmail =
        thread.participants.isNotEmpty ? thread.participants.first.email : '';
    final timeStr = formatMailTimestamp(thread.lastMessageAt);
    final accountColor = parseMailHexColor(thread.accountColor, c.accent);
    final localPrefix = accountLocalPart(thread.accountEmail);

    final showOtp =
        allowOtpPill && thread.otpCode != null && thread.otpCode!.trim().isNotEmpty;

    final visibleLabels = thread.labels.take(2).toList(growable: false);
    final extraLabels = thread.labels.length > 2 ? thread.labels.length - 2 : 0;

    final isOverdue = thread.followupTriggered == true;
    final hasFollowup = thread.followupAt != null && thread.followupAt!.isNotEmpty;
    final isSnoozed = thread.snoozedUntil != null && thread.snoozedUntil!.isNotEmpty;

    final Color activeHighlight = isMd3e
        ? Color.alphaBlend(c.accentSoft.withValues(alpha: 0.78), c.surface)
        : (isMiuix
            ? Color.alphaBlend(c.accentSoft, c.surface)
            : Color.alphaBlend(c.activePillBg, c.surface));
    final Color cardBg = isMd3e && isActive ? activeHighlight : c.surface;
    final BorderRadius innerHighlightRadius = isMiuix
        ? BorderRadius.circular(14)
        : (isLiquidGlass ? BorderRadius.circular(14) : BorderRadius.zero);

    final Widget avatarWidget = showCheckbox
        ? SizedBox.square(
            dimension: 32,
            child: Checkbox(
              value: multiSelected,
              onChanged: (_) => onToggleMultiSelect(),
            ),
          )
        : GestureDetector(
            onTap: onToggleMultiSelect,
            child: isMd3e
                ? ClipRRect(
                    borderRadius: BorderRadius.circular(12),
                    child: SenderAvatar(
                      name: sender,
                      email: senderEmail,
                      size: 36,
                      roundedSquare: true,
                    ),
                  )
                : SenderAvatar(
                    name: sender,
                    email: senderEmail,
                    size: 34,
                  ),
          );

    final rowContent = GestureDetector(
      onSecondaryTapDown: onSecondaryTapDown,
      child: Material(
        color: cardBg,
        child: InkWell(
          onTap: onTap,
          onLongPress: onLongPress,
          borderRadius: isMd3e ? itemRadius : innerHighlightRadius,
          child: Stack(
            children: [
              if (isActive && !isMd3e)
                Positioned.fill(
                  child: Padding(
                    padding: EdgeInsets.symmetric(
                      horizontal: isMiuix ? 6 : 4,
                      vertical: 2,
                    ),
                    child: DecoratedBox(
                      decoration: BoxDecoration(
                        color: activeHighlight,
                        borderRadius: innerHighlightRadius,
                      ),
                    ),
                  ),
                ),
              if (selected && isLiquidGlass && c.borderWidth > 1.0)
                Positioned(
                  left: 0,
                  top: 6,
                  bottom: 6,
                  width: 3,
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: c.accent,
                      borderRadius: BorderRadius.circular(999),
                    ),
                  ),
                ),
              Padding(
                padding: EdgeInsets.fromLTRB(
                  12,
                  isMd3e ? 11 : 10,
                  10,
                  isMd3e ? 11 : 10,
                ),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    // Avatar or checkbox
                    Padding(
                      padding: const EdgeInsets.only(top: 2, right: 10),
                      child: avatarWidget,
                    ),

                    // Main metadata column
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          // Row 1: Sender (+ count) | Account dot+prefix + Timestamp
                          Row(
                            children: [
                              if (thread.isUnread) ...[
                                BryfoStatusDot(color: c.accent, size: 6),
                                const SizedBox(width: 5),
                              ],
                              Expanded(
                                child: Text.rich(
                                  TextSpan(
                                    children: [
                                      TextSpan(
                                        text: sender,
                                        style: TextStyle(
                                          fontSize: 13,
                                          fontWeight: thread.isUnread
                                              ? FontWeight.w600
                                              : FontWeight.w400,
                                          color: c.foreground,
                                        ),
                                      ),
                                      if (thread.messageCount > 1)
                                        TextSpan(
                                          text: ' ${thread.messageCount}',
                                          style: BryfoTypography.metaCaption(c),
                                        ),
                                    ],
                                  ),
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                ),
                              ),
                              if (showAccountBadge && localPrefix.isNotEmpty) ...[
                                const SizedBox(width: 6),
                                Tooltip(
                                  message: thread.accountEmail,
                                  child: Row(
                                    mainAxisSize: MainAxisSize.min,
                                    children: [
                                      BryfoStatusDot(color: accountColor, size: 6),
                                      const SizedBox(width: 3),
                                      ConstrainedBox(
                                        constraints: const BoxConstraints(maxWidth: 68),
                                        child: Text(
                                          localPrefix,
                                          maxLines: 1,
                                          overflow: TextOverflow.ellipsis,
                                          style: BryfoTypography.metaCaption(c),
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                              ],
                              const SizedBox(width: 6),
                              Text(
                                timeStr,
                                style: BryfoTypography.metaCaption(
                                  c,
                                  color: thread.isUnread ? c.foreground : c.muted,
                                ),
                              ),
                            ],
                          ),

                          const SizedBox(height: 2),

                          // Row 2: Subject + star toggle
                          Row(
                            children: [
                              Expanded(
                                child: Text(
                                  thread.subject.isNotEmpty
                                      ? thread.subject
                                      : (s.isZh ? '(无主题)' : '(No subject)'),
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: thread.isUnread
                                      ? BryfoTypography.threadSubjectUnread(c)
                                      : BryfoTypography.threadSubjectRead(c),
                                ),
                              ),
                              if (thread.hasAttachments) ...[
                                const SizedBox(width: 4),
                                Icon(
                                  Icons.attach_file_rounded,
                                  size: 13,
                                  color: c.muted,
                                ),
                              ],
                              const SizedBox(width: 2),
                              InkWell(
                                onTap: onToggleStar,
                                borderRadius: BorderRadius.circular(4),
                                child: Padding(
                                  padding: const EdgeInsets.all(2),
                                  child: Icon(
                                    thread.isStarred
                                        ? Icons.star_rounded
                                        : Icons.star_outline_rounded,
                                    size: 15,
                                    color: thread.isStarred
                                        ? c.warning
                                        : c.muted.withValues(alpha: 0.7),
                                  ),
                                ),
                              ),
                            ],
                          ),

                          const SizedBox(height: 1),

                          // Row 3: Snippet
                          if (thread.snippet.trim().isNotEmpty)
                            Text(
                              thread.snippet.trim(),
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: BryfoTypography.threadSnippet(c),
                            ),

                          // Optional Row 4: OTP pill, overdue/snoozed badge, max 2 labels + +N
                          if (showOtp ||
                              isOverdue ||
                              hasFollowup ||
                              isSnoozed ||
                              visibleLabels.isNotEmpty) ...[
                            const SizedBox(height: 5),
                            Wrap(
                              spacing: 5,
                              runSpacing: 4,
                              crossAxisAlignment: WrapCrossAlignment.center,
                              children: [
                                if (showOtp)
                                  OtpButton(
                                    code: thread.otpCode!.trim(),
                                    unread: thread.isUnread,
                                    strings: s,
                                    onCopy: (code) async {
                                      await Clipboard.setData(
                                        ClipboardData(text: code),
                                      );
                                      onOtpCopied();
                                      return true;
                                    },
                                  ),
                                if (isOverdue)
                                  BryfoTagPill(
                                    label: s.overdueBadge,
                                    tone: c.warning,
                                  )
                                else if (hasFollowup)
                                  BryfoTagPill(
                                    label: s.awaitingReplyBadge,
                                  )
                                else if (isSnoozed)
                                  BryfoTagPill(
                                    label: s.snoozedBadge,
                                  ),
                                for (final label in visibleLabels)
                                  BryfoTagPill(
                                    label: label.name,
                                    tone: parseMailHexColor(
                                      label.colorHex,
                                      c.muted,
                                    ),
                                  ),
                                if (extraLabels > 0)
                                  BryfoTagPill(label: '+$extraLabels'),
                              ],
                            ),
                          ],
                        ],
                      ),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );

    if (showCheckbox) {
      return Padding(
        padding: EdgeInsets.symmetric(horizontal: horizontalMargin),
        child: ClipRRect(
          borderRadius: itemRadius,
          child: rowContent,
        ),
      );
    }

    final rightActions = <_SwipeAction>[
      if (onSwipeArchive != null)
        _SwipeAction(
          icon: Icons.archive_outlined,
          label: s.archive,
          semanticsLabel: s.archive,
          backgroundColor: c.accent,
          foregroundColor: c.accentForeground,
          onPressed: onSwipeArchive!,
        ),
      if (onSwipeTrash != null)
        _SwipeAction(
          icon: Icons.delete_outline_rounded,
          label: s.delete,
          semanticsLabel: s.moveToTrash,
          backgroundColor: c.danger,
          foregroundColor: c.dangerForeground,
          onPressed: onSwipeTrash!,
        ),
    ];

    final leftActions = <_SwipeAction>[
      _SwipeAction(
        icon: thread.isUnread
            ? Icons.mark_email_read_outlined
            : Icons.mark_email_unread_outlined,
        label: s.isZh
            ? (thread.isUnread ? '标为已读' : '标为未读')
            : (thread.isUnread ? 'Read' : 'Unread'),
        semanticsLabel: thread.isUnread ? s.markRead : s.markUnread,
        backgroundColor: c.accent,
        foregroundColor: c.accentForeground,
        onPressed: onSwipeToggleRead,
      ),
    ];

    return Padding(
      padding: EdgeInsets.symmetric(horizontal: horizontalMargin),
      child: ClipRRect(
        borderRadius: itemRadius,
        child: _SwipeableThreadRow(
          key: ValueKey<String>('swipe_${thread.id}'),
          rowId: thread.id,
          openRowId: openSwipeId,
          surfaceColor: cardBg,
          actionPillRadius: isLiquidGlass ? 16.0 : 14.0,
          rightActions: rightActions,
          leftActions: leftActions,
          child: rowContent,
        ),
      ),
    );
  }
}

class _SwipeAction {
  const _SwipeAction({
    required this.icon,
    required this.label,
    required this.semanticsLabel,
    required this.backgroundColor,
    required this.foregroundColor,
    required this.onPressed,
  });

  final IconData icon;
  final String label;
  final String semanticsLabel;
  final Color backgroundColor;
  final Color foregroundColor;
  final Future<void> Function() onPressed;
}

/// Swipe-to-reveal action drawer replacing auto-dismissing swipes.
///
/// Behavior:
/// 1. Swiping left reveals right-side action buttons (Archive / Delete); swiping
///    right reveals left-side actions (Read / Unread) and snaps open so buttons
///    stay visible until the user explicitly taps one.
/// 2. Never executes any destructive or state-changing action on drag release.
/// 3. Ignores drags starting within 36px of the left/right screen edges (when
///    closed) so Android system edge-back & drawer gestures never collide.
/// 4. Coordinates via [openRowId] so at most one row stays open at a time and
///    scrolling or tapping elsewhere smoothly closes any open drawer.
class _SwipeableThreadRow extends StatefulWidget {
  const _SwipeableThreadRow({
    super.key,
    required this.rowId,
    required this.openRowId,
    required this.child,
    required this.rightActions,
    required this.leftActions,
    required this.surfaceColor,
    this.actionPillRadius = 14.0,
  });

  final String rowId;
  final ValueNotifier<String?> openRowId;
  final Widget child;
  final List<_SwipeAction> rightActions;
  final List<_SwipeAction> leftActions;
  final Color surfaceColor;
  final double actionPillRadius;

  @override
  State<_SwipeableThreadRow> createState() => _SwipeableThreadRowState();
}

class _SwipeableThreadRowState extends State<_SwipeableThreadRow>
    with SingleTickerProviderStateMixin {
  static const double _kEdgeGuardPx = 36.0;
  static const double _kDeadzonePx = 14.0;
  static const double _kActionWidthPx = 76.0;
  static const double _kSingleLeftActionWidthPx = 84.0;
  static const double _kMaxRubberBandPx = 28.0;

  late final AnimationController _snapController;
  Animation<double>? _snapAnimation;

  double _visualOffset = 0.0;
  double _dragStartOffset = 0.0;
  double _dragAccumulatedDx = 0.0;
  bool _ignoredGesture = false;
  bool _isDragging = false;

  double get _rightTrayWidth => widget.rightActions.length * _kActionWidthPx;
  double get _leftTrayWidth => widget.leftActions.isEmpty
      ? 0.0
      : (widget.leftActions.length == 1
          ? _kSingleLeftActionWidthPx
          : widget.leftActions.length * _kActionWidthPx);

  bool get _isOpen => _visualOffset.abs() > 1.0 && !_isDragging;

  @override
  void initState() {
    super.initState();
    _snapController = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 210),
    )..addListener(() {
        final anim = _snapAnimation;
        if (anim != null && mounted) {
          setState(() => _visualOffset = anim.value);
        }
      });
    widget.openRowId.addListener(_onExternalOpenChanged);
  }

  @override
  void didUpdateWidget(covariant _SwipeableThreadRow oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.openRowId != widget.openRowId) {
      oldWidget.openRowId.removeListener(_onExternalOpenChanged);
      widget.openRowId.addListener(_onExternalOpenChanged);
    }
    // Clamp if actions changed (e.g., folder switched while open).
    if (_visualOffset < -_rightTrayWidth && !_isDragging) {
      _animateTo(_rightTrayWidth > 0 ? -_rightTrayWidth : 0.0);
    } else if (_visualOffset > _leftTrayWidth && !_isDragging) {
      _animateTo(_leftTrayWidth > 0 ? _leftTrayWidth : 0.0);
    }
  }

  @override
  void dispose() {
    widget.openRowId.removeListener(_onExternalOpenChanged);
    if (widget.openRowId.value == widget.rowId) {
      widget.openRowId.value = null;
    }
    _snapController.dispose();
    super.dispose();
  }

  void _onExternalOpenChanged() {
    if (!mounted) return;
    if (widget.openRowId.value != widget.rowId &&
        (_visualOffset.abs() > 0.5 || _snapController.isAnimating)) {
      _animateTo(0.0);
    }
  }

  void _animateTo(double target) {
    final start = _visualOffset;
    if ((start - target).abs() < 0.5) {
      if (_visualOffset != target && mounted) {
        setState(() => _visualOffset = target);
      }
      return;
    }
    _snapAnimation = Tween<double>(begin: start, end: target).animate(
      CurvedAnimation(parent: _snapController, curve: Curves.easeOutCubic),
    );
    _snapController.forward(from: 0.0);
  }

  void _close() {
    if (widget.openRowId.value == widget.rowId) {
      widget.openRowId.value = null;
    }
    _animateTo(0.0);
  }

  void _invokeAction(_SwipeAction action) {
    HapticFeedback.lightImpact();
    _close();
    unawaited(action.onPressed());
  }

  void _handleDragStart(DragStartDetails details) {
    _snapController.stop();
    final screenWidth = MediaQuery.sizeOf(context).width;
    final gx = details.globalPosition.dx;
    final startingClosed = _visualOffset.abs() < 1.0;
    _ignoredGesture = startingClosed &&
        (gx < _kEdgeGuardPx || gx > (screenWidth - _kEdgeGuardPx));
    _dragStartOffset = _visualOffset;
    _dragAccumulatedDx = 0.0;
    if (!_ignoredGesture) {
      setState(() => _isDragging = true);
    }
  }

  void _handleDragUpdate(DragUpdateDetails details) {
    if (_ignoredGesture) return;
    _dragAccumulatedDx += details.delta.dx;

    double rawTarget;
    if (_dragStartOffset.abs() < 1.0) {
      // Require an intentional horizontal deadzone when starting from closed.
      if (_dragAccumulatedDx.abs() <= _kDeadzonePx) {
        if (_visualOffset != 0.0) {
          setState(() => _visualOffset = 0.0);
        }
        return;
      }
      rawTarget = _dragAccumulatedDx > 0
          ? _dragAccumulatedDx - _kDeadzonePx
          : _dragAccumulatedDx + _kDeadzonePx;
    } else {
      rawTarget = _dragStartOffset + _dragAccumulatedDx;
    }

    // Enforce available directions & soft rubber-band resistance past tray width.
    double clamped;
    if (rawTarget < 0) {
      if (_rightTrayWidth <= 0) {
        clamped = 0.0;
      } else if (-rawTarget <= _rightTrayWidth) {
        clamped = rawTarget;
      } else {
        final extra = (-rawTarget - _rightTrayWidth) * 0.22;
        clamped = -(_rightTrayWidth + math.min(extra, _kMaxRubberBandPx));
      }
    } else if (rawTarget > 0) {
      if (_leftTrayWidth <= 0) {
        clamped = 0.0;
      } else if (rawTarget <= _leftTrayWidth) {
        clamped = rawTarget;
      } else {
        final extra = (rawTarget - _leftTrayWidth) * 0.22;
        clamped = _leftTrayWidth + math.min(extra, _kMaxRubberBandPx);
      }
    } else {
      clamped = 0.0;
    }

    if (clamped.abs() > 1.0 && widget.openRowId.value != widget.rowId) {
      widget.openRowId.value = widget.rowId;
    }
    if (clamped != _visualOffset) {
      setState(() => _visualOffset = clamped);
    }
  }

  void _handleDragEnd(DragEndDetails details) {
    if (_ignoredGesture) {
      _ignoredGesture = false;
      return;
    }
    final velocity = details.primaryVelocity ?? 0.0;
    final wasClosed = _dragStartOffset.abs() < 1.0;
    double target = 0.0;

    if (_visualOffset < 0 && _rightTrayWidth > 0) {
      final flickClosing = !wasClosed && velocity > 300;
      final shouldOpen = !flickClosing &&
          ((-_visualOffset >= _rightTrayWidth * 0.42) ||
              (velocity < -450 && -_visualOffset >= 24.0));
      target = shouldOpen ? -_rightTrayWidth : 0.0;
    } else if (_visualOffset > 0 && _leftTrayWidth > 0) {
      final flickClosing = !wasClosed && velocity < -300;
      final shouldOpen = !flickClosing &&
          ((_visualOffset >= _leftTrayWidth * 0.42) ||
              (velocity > 450 && _visualOffset >= 24.0));
      target = shouldOpen ? _leftTrayWidth : 0.0;
    }

    setState(() => _isDragging = false);
    if (target != 0.0) {
      if (wasClosed) {
        HapticFeedback.selectionClick();
      }
      widget.openRowId.value = widget.rowId;
    } else if (widget.openRowId.value == widget.rowId) {
      widget.openRowId.value = null;
    }
    _animateTo(target);
  }

  void _handleDragCancel() {
    _ignoredGesture = false;
    setState(() => _isDragging = false);
    final double target;
    if (_visualOffset < -_rightTrayWidth * 0.5 && _rightTrayWidth > 0) {
      target = -_rightTrayWidth;
    } else if (_visualOffset > _leftTrayWidth * 0.5 && _leftTrayWidth > 0) {
      target = _leftTrayWidth;
    } else {
      target = 0.0;
      if (widget.openRowId.value == widget.rowId) {
        widget.openRowId.value = null;
      }
    }
    _animateTo(target);
  }

  @override
  Widget build(BuildContext context) {
    final showRightTray = _visualOffset < -0.5 && _rightTrayWidth > 0;
    final showLeftTray = _visualOffset > 0.5 && _leftTrayWidth > 0;

    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onHorizontalDragStart: _handleDragStart,
      onHorizontalDragUpdate: _handleDragUpdate,
      onHorizontalDragEnd: _handleDragEnd,
      onHorizontalDragCancel: _handleDragCancel,
      child: ClipRect(
        child: ColoredBox(
          color: widget.surfaceColor,
          child: Stack(
            children: [
              if (showRightTray)
                Positioned(
                  right: 0,
                  top: 0,
                  bottom: 0,
                  width: math.max(_rightTrayWidth, -_visualOffset),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 4,
                      vertical: 4,
                    ),
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        for (var i = 0; i < widget.rightActions.length; i++) ...[
                          if (i > 0) const SizedBox(width: 4),
                          Expanded(
                            child: _SwipeActionButton(
                              action: widget.rightActions[i],
                              radius: widget.actionPillRadius,
                              onTap: () =>
                                  _invokeAction(widget.rightActions[i]),
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                ),
              if (showLeftTray)
                Positioned(
                  left: 0,
                  top: 0,
                  bottom: 0,
                  width: math.max(_leftTrayWidth, _visualOffset),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 4,
                      vertical: 4,
                    ),
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        for (var i = 0; i < widget.leftActions.length; i++) ...[
                          if (i > 0) const SizedBox(width: 4),
                          Expanded(
                            child: _SwipeActionButton(
                              action: widget.leftActions[i],
                              radius: widget.actionPillRadius,
                              onTap: () => _invokeAction(widget.leftActions[i]),
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                ),
              Transform.translate(
                offset: Offset(_visualOffset, 0),
                child: GestureDetector(
                  behavior: HitTestBehavior.opaque,
                  onTap: _isOpen ? _close : null,
                  child: AbsorbPointer(
                    absorbing: _isOpen || _isDragging,
                    child: ColoredBox(
                      color: widget.surfaceColor,
                      child: widget.child,
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _SwipeActionButton extends StatelessWidget {
  const _SwipeActionButton({
    required this.action,
    required this.radius,
    required this.onTap,
  });

  final _SwipeAction action;
  final double radius;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final borderRadius = BorderRadius.circular(radius);
    return Semantics(
      button: true,
      label: action.semanticsLabel,
      child: Material(
        color: action.backgroundColor,
        borderRadius: borderRadius,
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          borderRadius: borderRadius,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 6),
            child: Column(
              mainAxisAlignment: MainAxisAlignment.center,
              children: [
                Icon(action.icon, color: action.foregroundColor, size: 20),
                const SizedBox(height: 4),
                Text(
                  action.label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: BryfoTypography.minFontSize,
                    fontWeight: FontWeight.w600,
                    color: action.foregroundColor,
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

class _FilterPill extends StatelessWidget {
  const _FilterPill({
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Material(
      color: selected ? c.activePillBg : c.surfaceSecondary,
      borderRadius: BorderRadius.circular(c.buttonRadius),
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(c.buttonRadius),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 4),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(c.buttonRadius),
            border: Border.all(
              color: selected ? c.activePillBorder : c.border.withValues(alpha: 0.35),
              width: 1.0,
            ),
          ),
          child: Text(
            label,
            style: TextStyle(
              fontSize: BryfoTypography.minFontSize,
              fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
              color: selected ? c.foreground : c.muted,
            ),
          ),
        ),
      ),
    );
  }
}

class _BatchToolbar extends StatelessWidget {
  const _BatchToolbar({
    required this.count,
    required this.onSelectAll,
    required this.onClear,
    required this.onMarkRead,
    required this.onArchive,
    required this.onTrash,
  });

  final int count;
  final VoidCallback onSelectAll;
  final VoidCallback onClear;
  final VoidCallback onMarkRead;
  final VoidCallback onArchive;
  final VoidCallback onTrash;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    return Container(
      height: 44,
      padding: const EdgeInsets.symmetric(horizontal: 8),
      color: c.surfaceSecondary,
      child: Row(
        children: [
          IconButton(
            tooltip: s.clear,
            icon: const Icon(Icons.close_rounded, size: 18),
            onPressed: onClear,
          ),
          Text(
            s.isZh ? '已选 $count 项' : '$count selected',
            style: TextStyle(
              fontSize: 13,
              fontWeight: FontWeight.w600,
              color: c.foreground,
              fontFeatures: BryfoTypography.tabularNums,
            ),
          ),
          const Spacer(),
          IconButton(
            tooltip: s.selectAll,
            icon: const Icon(Icons.select_all_rounded, size: 18),
            onPressed: onSelectAll,
          ),
          IconButton(
            tooltip: s.markRead,
            icon: const Icon(Icons.mark_email_read_outlined, size: 18),
            onPressed: onMarkRead,
          ),
          IconButton(
            tooltip: s.archive,
            icon: const Icon(Icons.archive_outlined, size: 18),
            onPressed: onArchive,
          ),
          IconButton(
            tooltip: s.moveToTrash,
            icon: Icon(Icons.delete_outline_rounded, size: 18, color: c.danger),
            onPressed: onTrash,
          ),
        ],
      ),
    );
  }
}

class _ScheduledListBanner extends StatelessWidget {
  const _ScheduledListBanner({
    required this.items,
    this.onCancel,
  });

  final List<ScheduledMessage> items;
  final Future<void> Function(String messageId)? onCancel;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    return Container(
      color: c.surfaceSecondary,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            s.folderScheduled,
            style: TextStyle(
              fontSize: BryfoTypography.minFontSize,
              fontWeight: FontWeight.w600,
              color: c.muted,
            ),
          ),
          const SizedBox(height: 4),
          for (final m in items.take(5))
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 3),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      m.subject.isNotEmpty ? m.subject : '(No subject)',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 12.5, color: c.foreground),
                    ),
                  ),
                  if (m.scheduledSendAt != null) ...[
                    const SizedBox(width: 8),
                    Text(
                      formatMailTimestamp(m.scheduledSendAt!),
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                  if (onCancel != null) ...[
                    const SizedBox(width: 6),
                    TextButton(
                      onPressed: () => onCancel!(m.id),
                      style: TextButton.styleFrom(
                        minimumSize: const Size(0, 24),
                        padding: const EdgeInsets.symmetric(horizontal: 6),
                      ),
                      child: Text(
                        s.cancel,
                        style: const TextStyle(fontSize: BryfoTypography.minFontSize),
                      ),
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

class _DraftsStrip extends StatelessWidget {
  const _DraftsStrip({
    required this.drafts,
    this.onOpenDraft,
  });

  final List<Draft> drafts;
  final ValueChanged<Draft>? onOpenDraft;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    return Container(
      color: c.surfaceSecondary,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final d in drafts.take(8))
            InkWell(
              onTap: onOpenDraft != null ? () => onOpenDraft!(d) : null,
              borderRadius: BorderRadius.circular(6),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 5, horizontal: 4),
                child: Row(
                  children: [
                    Icon(Icons.edit_note_rounded, size: 16, color: c.muted),
                    const SizedBox(width: 6),
                    Expanded(
                      child: Text(
                        d.subject.isNotEmpty
                            ? d.subject
                            : (s.isZh ? '(无主题草稿)' : '(Untitled draft)'),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(fontSize: 12.5, color: c.foreground),
                      ),
                    ),
                    const SizedBox(width: 8),
                    Text(
                      formatMailTimestamp(d.updatedAt),
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }
}
