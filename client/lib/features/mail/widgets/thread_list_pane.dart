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
/// - Mobile `Dismissible` swipe actions with haptics + undo toast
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
  }

  @override
  void dispose() {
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
    final expandFilters = _searchFocused ||
        st.searchQuery.trim().isNotEmpty ||
        st.quickFilters.hasAny ||
        (st.activeTarget.isInbox && st.aiCategory != MailAiCategories.all);

    return Container(
      color: c.surface,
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
                          fontSize: 15,
                          fontWeight: FontWeight.w600,
                          color: c.foreground,
                        ),
                      ),
                    ),
                    ...?widget.trailingHeaderActions,
                  ],
                ],
              ),
            ),

          // Inline search bar with trailing Semantic Search toggle
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 2, 10, 6),
            child: TextField(
              controller: _searchController,
              focusNode: _searchFocus,
              onChanged: widget.onSearchChanged,
              onSubmitted: (_) => widget.onSearchSubmitted(),
              style: TextStyle(fontSize: 13, color: c.foreground),
              decoration: InputDecoration(
                hintText: s.searchPlaceholder,
                prefixIcon: Icon(Icons.search_rounded, size: 17, color: c.muted),
                prefixIconConstraints: const BoxConstraints(minWidth: 34, minHeight: 34),
                suffixIcon: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    if (st.searchQuery.isNotEmpty)
                      IconButton(
                        tooltip: s.clear,
                        icon: Icon(Icons.close_rounded, size: 15, color: c.muted),
                        visualDensity: VisualDensity.compact,
                        onPressed: () {
                          _searchController.clear();
                          widget.onSearchChanged('');
                        },
                      ),
                    Tooltip(
                      message: s.semanticSearch,
                      child: InkWell(
                        onTap: widget.onToggleSemanticSearch,
                        borderRadius: BorderRadius.circular(6),
                        child: Container(
                          margin: const EdgeInsets.only(right: 6),
                          padding: const EdgeInsets.symmetric(
                            horizontal: 6,
                            vertical: 4,
                          ),
                          decoration: BoxDecoration(
                            color: st.semanticSearch
                                ? c.activePillBg
                                : Colors.transparent,
                            borderRadius: BorderRadius.circular(6),
                            border: st.semanticSearch
                                ? Border.all(color: c.activePillBorder, width: 1)
                                : null,
                          ),
                          child: Icon(
                            Icons.auto_awesome_rounded,
                            size: 15,
                            color: st.semanticSearch
                                ? c.accentSoftForeground
                                : c.muted,
                          ),
                        ),
                      ),
                    ),
                  ],
                ),
                suffixIconConstraints: const BoxConstraints(minHeight: 32),
                contentPadding: const EdgeInsets.symmetric(
                  horizontal: 10,
                  vertical: 8,
                ),
              ),
            ),
          ),

          // Expandable quick filters + Inbox AI category tabs
          AnimatedSize(
            duration: const Duration(milliseconds: 160),
            curve: Curves.easeOutCubic,
            alignment: Alignment.topCenter,
            child: expandFilters
                ? Padding(
                    padding: const EdgeInsets.fromLTRB(10, 0, 10, 6),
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
                                label: s.filterUnread,
                                selected: st.quickFilters.unreadOnly,
                                onTap: () => widget.onToggleQuickFilter(
                                  unreadOnly: !st.quickFilters.unreadOnly,
                                ),
                              ),
                              const SizedBox(width: 6),
                              _FilterPill(
                                label: s.filterHasAttachments,
                                selected: st.quickFilters.hasAttachment,
                                onTap: () => widget.onToggleQuickFilter(
                                  hasAttachment: !st.quickFilters.hasAttachment,
                                ),
                              ),
                              const SizedBox(width: 6),
                              _FilterPill(
                                label: s.filterStarred,
                                selected: st.quickFilters.starredOnly,
                                onTap: () => widget.onToggleQuickFilter(
                                  starredOnly: !st.quickFilters.starredOnly,
                                ),
                              ),
                              if (st.quickFilters.hasAny) ...[
                                const SizedBox(width: 6),
                                InkWell(
                                  onTap: widget.onClearQuickFilters,
                                  child: Padding(
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: 4,
                                      vertical: 2,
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
                        : ListView.separated(
                            controller: _scrollController,
                            physics: const AlwaysScrollableScrollPhysics(),
                            itemCount: threads.length + (st.loadingMore ? 1 : 0),
                            separatorBuilder: (_, _) =>
                                Divider(color: c.separator, height: 1),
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
                              return _ThreadListRow(
                                key: ValueKey<String>(thread.id),
                                thread: thread,
                                selected: thread.id == st.selectedThreadId,
                                multiSelected:
                                    st.multiSelectedIds.contains(thread.id),
                                showCheckbox: st.isMultiSelecting,
                                showAccountBadge: widget.showAccountIndicator &&
                                    st.accounts.length > 1,
                                allowOtpPill: st.activeTarget.allowsOtpPill,
                                onTap: () {
                                  if (st.isMultiSelecting) {
                                    widget.onToggleMultiSelect(thread.id);
                                  } else {
                                    widget.onSelectThread(thread.id);
                                  }
                                },
                                onLongPress: () =>
                                    widget.onToggleMultiSelect(thread.id),
                                onToggleMultiSelect: () =>
                                    widget.onToggleMultiSelect(thread.id),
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
                                swipeLeftIsTrash: st.activeTarget.isArchive,
                                onSwipeArchive: (st.activeTarget.isTrash ||
                                        st.activeTarget.isSpam)
                                    ? null
                                    : () async {
                                        if (st.activeTarget.isArchive) {
                                          await _runWithUndo(
                                            context,
                                            () => widget.onTrash([thread.id]),
                                            s.threadTrashedUndo,
                                          );
                                        } else {
                                          await _runWithUndo(
                                            context,
                                            () => widget.onArchive([thread.id]),
                                            s.threadArchivedUndo,
                                          );
                                        }
                                      },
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
        ],
      ),
    );
  }
}

class _ThreadListRow extends StatelessWidget {
  const _ThreadListRow({
    super.key,
    required this.thread,
    required this.selected,
    required this.multiSelected,
    required this.showCheckbox,
    required this.showAccountBadge,
    required this.allowOtpPill,
    required this.onTap,
    required this.onLongPress,
    required this.onToggleMultiSelect,
    required this.onToggleStar,
    required this.onOtpCopied,
    required this.onSecondaryTapDown,
    required this.swipeLeftIsTrash,
    required this.onSwipeArchive,
    required this.onSwipeToggleRead,
  });

  final ThreadSummary thread;
  final bool selected;
  final bool multiSelected;
  final bool showCheckbox;
  final bool showAccountBadge;
  final bool allowOtpPill;
  final VoidCallback onTap;
  final VoidCallback onLongPress;
  final VoidCallback onToggleMultiSelect;
  final VoidCallback onToggleStar;
  final VoidCallback onOtpCopied;
  final GestureTapDownCallback onSecondaryTapDown;
  final bool swipeLeftIsTrash;
  final Future<void> Function()? onSwipeArchive;
  final Future<void> Function() onSwipeToggleRead;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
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

    final rowContent = GestureDetector(
      onSecondaryTapDown: onSecondaryTapDown,
      child: Material(
        color: (selected || multiSelected) ? c.activePillBg : Colors.transparent,
        child: InkWell(
          onTap: onTap,
          onLongPress: onLongPress,
          child: Stack(
            children: [
              if (selected)
                Positioned(
                  left: 0,
                  top: 0,
                  bottom: 0,
                  width: 3,
                  child: ColoredBox(color: c.accent),
                ),
              Padding(
                padding: const EdgeInsets.fromLTRB(12, 9, 10, 9),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    // Avatar or checkbox
                    Padding(
                      padding: const EdgeInsets.only(top: 2, right: 10),
                      child: showCheckbox
                          ? SizedBox.square(
                              dimension: 32,
                              child: Checkbox(
                                value: multiSelected,
                                onChanged: (_) => onToggleMultiSelect(),
                              ),
                            )
                          : GestureDetector(
                              onTap: onToggleMultiSelect,
                              child: SenderAvatar(
                                name: sender,
                                email: senderEmail,
                                size: 32,
                              ),
                            ),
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
      return rowContent;
    }

    return _SwipeableThreadRow(
      key: ValueKey<String>('swipe_${thread.id}'),
      onSwipeLeft: onSwipeArchive,
      onSwipeRight: onSwipeToggleRead,
      leftIcon: swipeLeftIsTrash
          ? Icons.delete_outline_rounded
          : Icons.archive_outlined,
      leftLabel: swipeLeftIsTrash ? s.moveToTrash : s.archive,
      leftArmedColor: swipeLeftIsTrash ? c.danger : c.accent,
      leftArmedForeground: swipeLeftIsTrash ? c.dangerForeground : c.accentForeground,
      rightIcon: thread.isUnread
          ? Icons.mark_email_read_outlined
          : Icons.mark_email_unread_outlined,
      rightLabel: thread.isUnread ? s.markRead : s.markUnread,
      rightArmedColor: c.accent,
      rightArmedForeground: c.accentForeground,
      child: rowContent,
    );
  }
}

/// Intentional swipe-to-act container replacing Flutter's hair-trigger [Dismissible].
///
/// Guards against accidental mobile triggers:
/// 1. Ignores drags starting within 36px of the left/right viewport edges so OS
///    edge-back gestures and drawer drags never misfire mail actions.
/// 2. Requires a 24px horizontal deadzone before the row begins moving.
/// 3. Commits strictly on deliberate drag distance (`>= max(120px, 42% width)`),
///    never on fast diagonal scroll flicks (zero fling-velocity trigger).
/// 4. Provides a clear haptic + visual detent when crossing the commit threshold.
class _SwipeableThreadRow extends StatefulWidget {
  const _SwipeableThreadRow({
    super.key,
    required this.child,
    required this.leftIcon,
    required this.leftLabel,
    required this.leftArmedColor,
    required this.leftArmedForeground,
    required this.rightIcon,
    required this.rightLabel,
    required this.rightArmedColor,
    required this.rightArmedForeground,
    this.onSwipeLeft,
    this.onSwipeRight,
  });

  final Widget child;
  final IconData leftIcon;
  final String leftLabel;
  final Color leftArmedColor;
  final Color leftArmedForeground;
  final IconData rightIcon;
  final String rightLabel;
  final Color rightArmedColor;
  final Color rightArmedForeground;
  final Future<void> Function()? onSwipeLeft;
  final Future<void> Function()? onSwipeRight;

  @override
  State<_SwipeableThreadRow> createState() => _SwipeableThreadRowState();
}

class _SwipeableThreadRowState extends State<_SwipeableThreadRow>
    with SingleTickerProviderStateMixin {
  static const double _kEdgeGuardPx = 36.0;
  static const double _kDeadzonePx = 24.0;
  static const double _kMinCommitPx = 120.0;
  static const double _kCommitFraction = 0.42;

  late final AnimationController _snapController;
  Animation<double>? _snapAnimation;

  double _rawDx = 0.0;
  double _visualOffset = 0.0;
  double _rowWidth = 360.0;
  bool _ignoredGesture = false;
  bool _armed = false;

  @override
  void initState() {
    super.initState();
    _snapController = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 200),
    )..addListener(() {
        final anim = _snapAnimation;
        if (anim != null && mounted) {
          setState(() => _visualOffset = anim.value);
        }
      });
  }

  @override
  void dispose() {
    _snapController.dispose();
    super.dispose();
  }

  double get _commitThreshold =>
      math.max(_kMinCommitPx, _rowWidth * _kCommitFraction);

  void _animateBackToZero() {
    final start = _visualOffset;
    if (start == 0.0) return;
    _snapAnimation = Tween<double>(begin: start, end: 0.0).animate(
      CurvedAnimation(parent: _snapController, curve: Curves.easeOutCubic),
    );
    _snapController.forward(from: 0.0);
  }

  void _handleDragStart(DragStartDetails details) {
    _snapController.stop();
    final screenWidth = MediaQuery.sizeOf(context).width;
    final gx = details.globalPosition.dx;
    _ignoredGesture =
        gx < _kEdgeGuardPx || gx > (screenWidth - _kEdgeGuardPx);
    _rawDx = 0.0;
    _armed = false;
  }

  void _handleDragUpdate(DragUpdateDetails details) {
    if (_ignoredGesture) return;
    _rawDx += details.delta.dx;

    final absRaw = _rawDx.abs();
    if (absRaw <= _kDeadzonePx) {
      if (_visualOffset != 0.0 || _armed) {
        setState(() {
          _visualOffset = 0.0;
          _armed = false;
        });
      }
      return;
    }

    final isLeft = _rawDx < 0;
    if (isLeft && widget.onSwipeLeft == null) {
      if (_visualOffset != 0.0) {
        setState(() {
          _visualOffset = 0.0;
          _armed = false;
        });
      }
      return;
    }
    if (!isLeft && widget.onSwipeRight == null) {
      if (_visualOffset != 0.0) {
        setState(() {
          _visualOffset = 0.0;
          _armed = false;
        });
      }
      return;
    }

    final effectiveAbs = absRaw - _kDeadzonePx;
    final threshold = _commitThreshold;
    final nextArmed = effectiveAbs >= threshold;
    if (nextArmed != _armed) {
      if (nextArmed) {
        HapticFeedback.mediumImpact();
      } else {
        HapticFeedback.selectionClick();
      }
    }

    // Soft rubber-band resistance beyond the commit threshold.
    final dampedAbs = effectiveAbs <= threshold
        ? effectiveAbs * 0.85
        : (threshold * 0.85) + (effectiveAbs - threshold) * 0.28;
    final maxVisual = math.min(_rowWidth * 0.55, threshold + 40.0);
    final nextOffset =
        (isLeft ? -1.0 : 1.0) * math.min(dampedAbs, maxVisual);

    setState(() {
      _armed = nextArmed;
      _visualOffset = nextOffset;
    });
  }

  void _handleDragEnd(DragEndDetails details) {
    if (_ignoredGesture) {
      _ignoredGesture = false;
      return;
    }
    // Deliberately ignore `details.primaryVelocity`: only commit when the user
    // dragged past the commit threshold and released while armed.
    final shouldCommit = _armed;
    final isLeft = _rawDx < 0;
    _rawDx = 0.0;
    _armed = false;
    _animateBackToZero();

    if (!shouldCommit) return;
    if (isLeft) {
      final cb = widget.onSwipeLeft;
      if (cb != null) unawaited(cb());
    } else {
      final cb = widget.onSwipeRight;
      if (cb != null) unawaited(cb());
    }
  }

  void _handleDragCancel() {
    _ignoredGesture = false;
    _rawDx = 0.0;
    _armed = false;
    _animateBackToZero();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isSwiping = _visualOffset.abs() > 0.5;
    final isLeft = _visualOffset < 0;

    return LayoutBuilder(
      builder: (context, constraints) {
        if (constraints.maxWidth.isFinite && constraints.maxWidth > 0) {
          _rowWidth = constraints.maxWidth;
        }

        final bgColor = _armed
            ? (isLeft ? widget.leftArmedColor : widget.rightArmedColor)
            : c.surfaceTertiary;
        final fgColor = _armed
            ? (isLeft
                ? widget.leftArmedForeground
                : widget.rightArmedForeground)
            : c.muted;

        return GestureDetector(
          behavior: HitTestBehavior.opaque,
          onHorizontalDragStart: _handleDragStart,
          onHorizontalDragUpdate: _handleDragUpdate,
          onHorizontalDragEnd: _handleDragEnd,
          onHorizontalDragCancel: _handleDragCancel,
          child: Stack(
            children: [
              if (isSwiping)
                Positioned.fill(
                  child: AnimatedContainer(
                    duration: const Duration(milliseconds: 120),
                    color: bgColor,
                    alignment:
                        isLeft ? Alignment.centerRight : Alignment.centerLeft,
                    padding: const EdgeInsets.symmetric(horizontal: 20),
                    child: AnimatedScale(
                      scale: _armed ? 1.08 : 0.94,
                      duration: const Duration(milliseconds: 120),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          if (!isLeft) ...[
                            Icon(widget.rightIcon, color: fgColor, size: 19),
                            const SizedBox(width: 6),
                            Text(
                              widget.rightLabel,
                              style: TextStyle(
                                fontSize: 12,
                                fontWeight: FontWeight.w600,
                                color: fgColor,
                              ),
                            ),
                          ] else ...[
                            Text(
                              widget.leftLabel,
                              style: TextStyle(
                                fontSize: 12,
                                fontWeight: FontWeight.w600,
                                color: fgColor,
                              ),
                            ),
                            const SizedBox(width: 6),
                            Icon(widget.leftIcon, color: fgColor, size: 19),
                          ],
                        ],
                      ),
                    ),
                  ),
                ),
              Transform.translate(
                offset: Offset(_visualOffset, 0),
                child: ColoredBox(
                  color: c.surface,
                  child: widget.child,
                ),
              ),
            ],
          ),
        );
      },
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
