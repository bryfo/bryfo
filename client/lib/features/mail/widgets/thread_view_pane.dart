import 'dart:async';

import 'package:intl/intl.dart';
import 'package:material_ui/material_ui.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/network/bryfo_api_client.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';
import 'attachment_preview_dialog.dart';
import 'mail_body_renderer.dart';
import 'mail_sidebar.dart';

/// Reading pane obeying `DESIGN.md`:
/// - Container-width responsive single-row toolbar (`LayoutBuilder`, NOT viewport width)
/// - Multi-message folding: earlier read messages collapsed to single-line summary strips;
///   unread & latest message expanded; Expand/Collapse All button under subject
/// - BIMI `SenderAvatar`, From/To/Cc disclosure, SPF/DKIM/DMARC badge, tracker/remote
///   image banner with "Show images" & "Trust sender", RFC 8058 Unsubscribe, Raw Source modal
/// - Calendar Invite Card with Accept / Tentative / Decline RSVP
/// - Attachments strip opening `AttachmentPreviewDialog`
/// - Collapsible Thread Private Notes (CRUD)
/// - AI Pre-Draft review card (auto-collapses when inline reply opens!)
/// - Compact inline quick reply bar at bottom
class ThreadViewPane extends StatefulWidget {
  const ThreadViewPane({
    super.key,
    required this.detail,
    required this.loading,
    required this.error,
    required this.notes,
    required this.labels,
    required this.folders,
    required this.isSenderTrusted,
    required this.apiClient,
    required this.onArchive,
    required this.onTrash,
    required this.onDeletePermanent,
    required this.onMarkRead,
    required this.onToggleStar,
    required this.onMarkSpam,
    required this.onSnooze,
    required this.onSetFollowup,
    required this.onToggleLabel,
    required this.onMoveToFolder,
    required this.onTrustSender,
    required this.onUnsubscribe,
    required this.onRsvp,
    required this.onCreateNote,
    required this.onUpdateNote,
    required this.onDeleteNote,
    required this.onSendQuickReply,
    required this.onDeleteDraft,
    this.isTrashOrSpam = false,
    this.showBackButton = false,
    this.onBack,
    this.onOpenCompose,
    this.onToggleAiSidebar,
    this.aiSidebarOpen = false,
    this.baseUrl = '',
    this.sandboxWidgetBuilder,
  });

  final ThreadDetail? detail;
  final bool loading;
  final String? error;
  final List<Note> notes;
  final List<Label> labels;
  final List<CustomFolder> folders;
  final bool Function(String email) isSenderTrusted;
  final BryfoApiClient? apiClient;

  final Future<VoidCallback?> Function(List<String> ids) onArchive;
  final Future<VoidCallback?> Function(List<String> ids) onTrash;
  final Future<bool> Function(String id) onDeletePermanent;
  final Future<VoidCallback?> Function(List<String> ids, bool read) onMarkRead;
  final Future<VoidCallback?> Function(List<String> ids, bool starred) onToggleStar;
  final Future<VoidCallback?> Function(List<String> ids, {bool notSpam}) onMarkSpam;
  final Future<VoidCallback?> Function(String id, DateTime? until) onSnooze;
  final Future<void> Function(String id, DateTime? followupAt) onSetFollowup;
  final Future<void> Function(String threadId, String labelId) onToggleLabel;
  final Future<bool> Function(List<String> ids, String folderId) onMoveToFolder;
  final Future<void> Function(String senderEmail) onTrustSender;
  final Future<UnsubscribeResult?> Function(String threadId) onUnsubscribe;
  final Future<String?> Function(String messageId, String status) onRsvp;
  final Future<Note?> Function(String threadId, String content) onCreateNote;
  final Future<Note?> Function(String noteId, String content) onUpdateNote;
  final Future<void> Function(String noteId) onDeleteNote;
  final Future<SendEmailResponse?> Function({
    required MessageDetail targetMessage,
    required String text,
    bool replyAll,
    String? draftId,
  }) onSendQuickReply;
  final Future<void> Function(String draftId) onDeleteDraft;

  final bool isTrashOrSpam;
  final bool showBackButton;
  final VoidCallback? onBack;
  final void Function({
    Draft? draft,
    MessageDetail? replyTo,
    bool replyAll,
    bool forward,
  })? onOpenCompose;
  final VoidCallback? onToggleAiSidebar;
  final bool aiSidebarOpen;
  final String baseUrl;
  final Widget Function(BuildContext context, String documentHtml)?
      sandboxWidgetBuilder;

  @override
  State<ThreadViewPane> createState() => _ThreadViewPaneState();
}

class _ThreadViewPaneState extends State<ThreadViewPane> {
  final Set<String> _expandedMessageIds = <String>{};
  final Set<String> _allowImagesMessageIds = <String>{};
  final Map<String, ({int blocked, int trackers})> _blockedInfoByMessage = {};
  final ScrollController _scrollController = ScrollController();
  final TextEditingController _replyController = TextEditingController();
  final TextEditingController _noteController = TextEditingController();

  String? _loadedThreadId;
  bool _replyOpen = false;
  bool _replyAll = false;
  bool _sendingReply = false;
  bool _notesExpanded = false;
  bool _savingNote = false;
  String? _editingNoteId;
  bool _predraftDismissedForReply = false;

  @override
  void initState() {
    super.initState();
    _syncExpandedDefaults();
  }

  @override
  void didUpdateWidget(covariant ThreadViewPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    final nextId = widget.detail?.thread.id;
    if (nextId != _loadedThreadId) {
      _syncExpandedDefaults();
      _replyOpen = false;
      _replyAll = false;
      _replyController.clear();
      _predraftDismissedForReply = false;
      _editingNoteId = null;
      _noteController.clear();
      _blockedInfoByMessage.clear();
      _allowImagesMessageIds.clear();
    }
  }

  @override
  void dispose() {
    _scrollController.dispose();
    _replyController.dispose();
    _noteController.dispose();
    super.dispose();
  }

  void _syncExpandedDefaults() {
    _loadedThreadId = widget.detail?.thread.id;
    _expandedMessageIds.clear();
    final msgs = widget.detail?.messages ?? const <MessageDetail>[];
    if (msgs.isEmpty) return;

    // DESIGN.md rule: earlier read messages collapsed by default;
    // unread messages & the latest message stay expanded.
    for (var i = 0; i < msgs.length; i++) {
      final m = msgs[i];
      if (!m.isRead || i == msgs.length - 1) {
        _expandedMessageIds.add(m.id);
      }
    }
  }

  bool get _allExpanded {
    final msgs = widget.detail?.messages ?? const <MessageDetail>[];
    return msgs.isNotEmpty &&
        msgs.every((m) => _expandedMessageIds.contains(m.id));
  }

  void _toggleExpandAll() {
    final msgs = widget.detail?.messages ?? const <MessageDetail>[];
    setState(() {
      if (_allExpanded) {
        _expandedMessageIds
          ..clear()
          ..add(msgs.last.id);
      } else {
        _expandedMessageIds.addAll(msgs.map((m) => m.id));
      }
    });
  }

  void _openInlineReply({bool replyAll = false}) {
    setState(() {
      _replyOpen = true;
      _replyAll = replyAll;
      // DESIGN.md rule: automatically collapse AI pre-draft card when inline reply opens.
      _predraftDismissedForReply = true;
    });
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (_scrollController.hasClients) {
        _scrollController.animateTo(
          _scrollController.position.maxScrollExtent,
          duration: const Duration(milliseconds: 220),
          curve: Curves.easeOutCubic,
        );
      }
    });
  }

  Future<void> _submitQuickReply(MessageDetail latest) async {
    final text = _replyController.text.trim();
    if (text.isEmpty || _sendingReply) return;
    setState(() => _sendingReply = true);
    try {
      final res = await widget.onSendQuickReply(
        targetMessage: latest,
        text: text,
        replyAll: _replyAll,
      );
      if (mounted && res != null) {
        final s = AppStrings.maybeOf(context);
        _replyController.clear();
        setState(() => _replyOpen = false);
        showBryfoUndoBanner(
          context,
          message: s.sentSuccess,
          onUndo: () {},
          undoLabel: s.done,
          duration: const Duration(seconds: 2),
        );
      }
    } finally {
      if (mounted) setState(() => _sendingReply = false);
    }
  }

  Future<void> _runUndoAction(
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

  Future<void> _showRawSourceModal(MessageDetail message) async {
    final api = widget.apiClient;
    final s = AppStrings.maybeOf(context);
    if (api == null) return;
    await showDialog<void>(
      context: context,
      builder: (ctx) => _RawSourceDialog(
        messageId: message.id,
        apiClient: api,
        title: s.viewRawSource,
      ),
    );
  }

  Future<void> _showSnoozeMenu(String threadId) async {
    final s = AppStrings.maybeOf(context);
    final now = DateTime.now();
    final choice = await showDialog<DateTime?>(
      context: context,
      builder: (ctx) => SimpleDialog(
        title: Text(s.snooze),
        children: [
          SimpleDialogOption(
            onPressed: () => Navigator.pop(ctx, now.add(const Duration(hours: 3))),
            child: Text(s.snoozeLaterToday),
          ),
          SimpleDialogOption(
            onPressed: () => Navigator.pop(
              ctx,
              DateTime(now.year, now.month, now.day + 1, 9, 0),
            ),
            child: Text(s.snoozeTomorrow),
          ),
          SimpleDialogOption(
            onPressed: () => Navigator.pop(
              ctx,
              now.add(const Duration(days: 7)),
            ),
            child: Text(s.snoozeNextWeek),
          ),
          SimpleDialogOption(
            onPressed: () => Navigator.pop(ctx, null),
            child: Text(s.clearSnooze),
          ),
        ],
      ),
    );
    if (!mounted) return;
    if (choice != null) {
      await _runUndoAction(
        () => widget.onSnooze(threadId, choice),
        s.snoozedBadge,
      );
    }
  }

  Future<void> _showFollowupDialog(String threadId) async {
    final s = AppStrings.maybeOf(context);
    final now = DateTime.now();
    final choice = await showDialog<DateTime?>(
      context: context,
      builder: (ctx) => SimpleDialog(
        title: Text(s.followUp),
        children: [
          SimpleDialogOption(
            onPressed: () => Navigator.pop(ctx, now.add(const Duration(days: 2))),
            child: Text(s.followUp2Days),
          ),
          SimpleDialogOption(
            onPressed: () => Navigator.pop(ctx, now.add(const Duration(days: 3))),
            child: Text(s.followUp3Days),
          ),
          SimpleDialogOption(
            onPressed: () => Navigator.pop(ctx, now.add(const Duration(days: 7))),
            child: Text(s.followUp1Week),
          ),
        ],
      ),
    );
    if (!mounted || choice == null) return;
    await widget.onSetFollowup(threadId, choice);
  }

  Future<void> _showLabelPicker(ThreadSummary thread) async {
    final s = AppStrings.maybeOf(context);
    await showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(s.sectionLabels),
        content: widget.labels.isEmpty
            ? Text(s.noResults)
            : Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  for (final label in widget.labels)
                    CheckboxListTile(
                      value: thread.labels.any((l) => l.id == label.id),
                      title: Text(label.name),
                      secondary: BryfoStatusDot(
                        color: parseMailHexColor(label.colorHex, ctx.bryfo.accent),
                        size: 9,
                      ),
                      onChanged: (_) async {
                        await widget.onToggleLabel(thread.id, label.id);
                        if (ctx.mounted) Navigator.pop(ctx);
                      },
                    ),
                ],
              ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: Text(s.close),
          ),
        ],
      ),
    );
  }

  Future<void> _showMoveFolderPicker(ThreadSummary thread) async {
    final s = AppStrings.maybeOf(context);
    final customFolders =
        widget.folders.where((f) => f.role == 'custom').toList(growable: false);
    await showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(s.isZh ? '移动到文件夹' : 'Move to Folder'),
        content: customFolders.isEmpty
            ? Text(s.noResults)
            : Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  for (final folder in customFolders)
                    ListTile(
                      leading: const Icon(Icons.folder_outlined, size: 18),
                      title: Text(folder.displayName),
                      onTap: () async {
                        Navigator.pop(ctx);
                        await widget.onMoveToFolder([thread.id], folder.id);
                      },
                    ),
                ],
              ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: Text(s.close),
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);

    if (widget.loading && widget.detail == null) {
      return const ColoredBox(
        color: Colors.transparent,
        child: Center(child: CircularProgressIndicator()),
      );
    }

    if (widget.error != null && widget.detail == null) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: BryfoErrorBanner(message: widget.error!),
        ),
      );
    }

    final detail = widget.detail;
    if (detail == null) {
      return ColoredBox(
        color: c.surface,
        child: BryfoEmptyState(
          icon: Icons.mark_email_read_outlined,
          title: s.selectThreadHint,
        ),
      );
    }

    final thread = detail.thread;
    final messages = detail.messages;
    final latestMsg = messages.isNotEmpty ? messages.last : null;
    final aiPredraft = detail.drafts
        .where((d) => d.isAiPredraft == true)
        .firstOrNull;
    final showPredraft =
        aiPredraft != null && !_predraftDismissedForReply && !_replyOpen;
    final system = c.designSystem;
    final isLiquidGlass = system == BryfoDesignSystem.liquidGlass;
    final isMiuix = system == BryfoDesignSystem.miuix;

    final listBody = ListView(
      controller: _scrollController,
      padding: EdgeInsets.fromLTRB(
        18,
        isLiquidGlass ? 68 : 16,
        18,
        isLiquidGlass ? (_replyOpen ? 240 : 88) : 24,
      ),
      children: [
        // Subject + Expand/Collapse all + Labels row
        Text(
          thread.subject.isNotEmpty
              ? thread.subject
              : (s.isZh ? '(无主题)' : '(No subject)'),
          style: TextStyle(
            fontSize: 18,
            fontWeight: FontWeight.w600,
            height: 1.35,
            color: c.foreground,
          ),
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 6,
          runSpacing: 6,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            if (messages.length > 1)
              InkWell(
                onTap: _toggleExpandAll,
                borderRadius: BorderRadius.circular(999),
                child: Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 6,
                    vertical: 3,
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(
                        _allExpanded
                            ? Icons.unfold_less_rounded
                            : Icons.unfold_more_rounded,
                        size: 15,
                        color: c.muted,
                      ),
                      const SizedBox(width: 4),
                      Text(
                        _allExpanded
                            ? s.collapseOlderMessages
                            : s.expandAllMessages,
                        style: TextStyle(
                          fontSize: BryfoTypography.minFontSize,
                          fontWeight: FontWeight.w500,
                          color: c.muted,
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            for (final label in thread.labels)
              BryfoTagPill(
                label: label.name,
                tone: parseMailHexColor(label.colorHex, c.muted),
              ),
            if (thread.followupTriggered == true)
              BryfoTagPill(
                label: s.overdueBadge,
                tone: c.warning,
              ),
          ],
        ),

        const SizedBox(height: 14),

        // Messages list (collapsed read history vs expanded unread/latest)
        for (var i = 0; i < messages.length; i++) ...[
          _buildMessageItem(
            context,
            messages[i],
            thread: thread,
            expanded: _expandedMessageIds.contains(messages[i].id),
            isLatest: i == messages.length - 1,
            s: s,
          ),
          const SizedBox(height: 10),
        ],

        // AI Pre-Draft card (auto-collapses when inline reply opens)
        if (showPredraft) ...[
          const SizedBox(height: 4),
          _AiPredraftCard(
            draft: aiPredraft,
            onEdit: () {
              widget.onOpenCompose?.call(draft: aiPredraft);
            },
            onSend: latestMsg == null
                ? null
                : () async {
                    await widget.onSendQuickReply(
                      targetMessage: latestMsg,
                      text: aiPredraft.bodyText.isNotEmpty
                          ? aiPredraft.bodyText
                          : aiPredraft.bodyHtml,
                      draftId: aiPredraft.id,
                    );
                  },
            onDiscard: () => widget.onDeleteDraft(aiPredraft.id),
          ),
          const SizedBox(height: 10),
        ],

        // Collapsible Private Notes section
        _buildNotesSection(context, thread, s),
      ],
    );

    if (isLiquidGlass) {
      return ColoredBox(
        color: c.surface,
        child: Stack(
          children: [
            Positioned.fill(child: listBody),
            // Soft top fade scrim behind the floating Liquid Glass action bar
            Positioned(
              top: 0,
              left: 0,
              right: 0,
              child: IgnorePointer(
                child: Container(
                  height: 76,
                  decoration: BoxDecoration(
                    gradient: LinearGradient(
                      begin: Alignment.topCenter,
                      end: Alignment.bottomCenter,
                      colors: <Color>[
                        c.surface.withValues(alpha: 0.92),
                        c.surface.withValues(alpha: 0.62),
                        c.surface.withValues(alpha: 0.0),
                      ],
                      stops: const <double>[0.0, 0.58, 1.0],
                    ),
                  ),
                ),
              ),
            ),
            // Floating frosted top action bar
            Positioned(
              top: 0,
              left: 0,
              right: 0,
              child: SafeArea(
                bottom: false,
                child: LayoutBuilder(
                  builder: (context, constraints) =>
                      _buildToolbar(context, constraints.maxWidth, thread, s),
                ),
              ),
            ),
            // Bottom fade scrim + floating frosted reply capsule
            if (latestMsg != null) ...[
              Positioned(
                bottom: 0,
                left: 0,
                right: 0,
                child: IgnorePointer(
                  child: Container(
                    height: _replyOpen ? 160 : 94,
                    decoration: BoxDecoration(
                      gradient: LinearGradient(
                        begin: Alignment.bottomCenter,
                        end: Alignment.topCenter,
                        colors: <Color>[
                          c.surface.withValues(alpha: 0.96),
                          c.surface.withValues(alpha: 0.72),
                          c.surface.withValues(alpha: 0.0),
                        ],
                        stops: const <double>[0.0, 0.52, 1.0],
                      ),
                    ),
                  ),
                ),
              ),
              Positioned(
                bottom: 0,
                left: 0,
                right: 0,
                child: SafeArea(
                  top: false,
                  child: _buildReplyDock(context, latestMsg, s),
                ),
              ),
            ],
          ],
        ),
      );
    }

    return ColoredBox(
      color: c.surface,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Container-width responsive single-row toolbar (DESIGN.md rule)
          LayoutBuilder(
            builder: (context, constraints) =>
                _buildToolbar(context, constraints.maxWidth, thread, s),
          ),
          if (!isMiuix && system != BryfoDesignSystem.md3e)
            Divider(color: c.separator, height: 1),

          // Scrollable reading area
          Expanded(child: listBody),

          // Compact inline quick reply bar at bottom
          if (latestMsg != null) _buildReplyDock(context, latestMsg, s),
        ],
      ),
    );
  }

  Widget _buildToolbar(
    BuildContext context,
    double containerWidth,
    ThreadSummary thread,
    AppStrings s,
  ) {
    final c = context.bryfo;
    final system = c.designSystem;
    final isLiquidGlass = system == BryfoDesignSystem.liquidGlass;
    final isMiuix = system == BryfoDesignSystem.miuix;
    final isMd3e = system == BryfoDesignSystem.md3e;
    final showSecondaryInline = containerWidth >= 560;
    final showTertiaryInline = containerWidth >= 700;
    final showAiLabel = containerWidth >= 560 && !isLiquidGlass;

    final actions = <BryfoToolbarAction>[
      BryfoToolbarAction(
        icon: Icons.archive_outlined,
        tooltip: s.archive,
        onPressed: () => _runUndoAction(
          () => widget.onArchive([thread.id]),
          s.threadArchivedUndo,
        ),
      ),
      BryfoToolbarAction(
        icon: widget.isTrashOrSpam
            ? Icons.delete_forever_outlined
            : Icons.delete_outline_rounded,
        tooltip: widget.isTrashOrSpam ? s.deleteForever : s.moveToTrash,
        destructive: widget.isTrashOrSpam,
        onPressed: () async {
          if (widget.isTrashOrSpam) {
            await widget.onDeletePermanent(thread.id);
          } else {
            await _runUndoAction(
              () => widget.onTrash([thread.id]),
              s.threadTrashedUndo,
            );
          }
        },
      ),
      BryfoToolbarAction(
        icon: thread.isUnread
            ? Icons.mark_email_read_outlined
            : Icons.mark_email_unread_outlined,
        tooltip: thread.isUnread ? s.markRead : s.markUnread,
        onPressed: () => widget.onMarkRead([thread.id], thread.isUnread),
      ),
      BryfoToolbarAction(
        icon:
            thread.isStarred ? Icons.star_rounded : Icons.star_outline_rounded,
        tooltip: thread.isStarred ? s.unstar : s.star,
        active: thread.isStarred,
        onPressed: () => widget.onToggleStar([thread.id], !thread.isStarred),
      ),
      if (showSecondaryInline) ...[
        BryfoToolbarAction(
          icon: Icons.snooze_outlined,
          tooltip: s.snooze,
          onPressed: () => _showSnoozeMenu(thread.id),
        ),
        BryfoToolbarAction(
          icon: Icons.label_outline_rounded,
          tooltip: s.sectionLabels,
          onPressed: () => _showLabelPicker(thread),
        ),
      ],
      if (showTertiaryInline) ...[
        BryfoToolbarAction(
          icon: Icons.alarm_outlined,
          tooltip: s.followUp,
          onPressed: () => _showFollowupDialog(thread.id),
        ),
        BryfoToolbarAction(
          icon: Icons.drive_file_move_outlined,
          tooltip: s.isZh ? '移动' : 'Move',
          onPressed: () => _showMoveFolderPicker(thread),
        ),
        BryfoToolbarAction(
          icon: Icons.report_gmailerrorred_outlined,
          tooltip: s.markSpam,
          onPressed: () => _runUndoAction(
            () => widget.onMarkSpam([thread.id]),
            s.threadSpamUndo,
          ),
        ),
      ],
    ];

    Widget buildOverflowButton() {
      final menu = PopupMenuButton<String>(
        tooltip: s.more,
        icon: Icon(
          Icons.more_horiz_rounded,
          size: 19,
          color: c.foreground,
        ),
        padding: EdgeInsets.zero,
        constraints: const BoxConstraints(minWidth: 36, minHeight: 36),
        onSelected: (action) {
          switch (action) {
            case 'snooze':
              _showSnoozeMenu(thread.id);
            case 'labels':
              _showLabelPicker(thread);
            case 'followup':
              _showFollowupDialog(thread.id);
            case 'move':
              _showMoveFolderPicker(thread);
            case 'spam':
              _runUndoAction(
                () => widget.onMarkSpam([thread.id]),
                s.threadSpamUndo,
              );
            case 'notes':
              setState(() => _notesExpanded = !_notesExpanded);
            case 'unsubscribe':
              unawaited(_handleUnsubscribe(thread));
          }
        },
        itemBuilder: (_) => [
          if (!showSecondaryInline) ...[
            PopupMenuItem(value: 'snooze', child: Text(s.snooze)),
            PopupMenuItem(value: 'labels', child: Text(s.sectionLabels)),
          ],
          if (!showTertiaryInline) ...[
            PopupMenuItem(value: 'followup', child: Text(s.followUp)),
            PopupMenuItem(
              value: 'move',
              child: Text(s.isZh ? '移动到文件夹' : 'Move to Folder'),
            ),
            PopupMenuItem(value: 'spam', child: Text(s.markSpam)),
          ],
          PopupMenuItem(value: 'notes', child: Text(s.notesTitle)),
          PopupMenuItem(value: 'unsubscribe', child: Text(s.unsubscribe)),
        ],
      );

      if (isLiquidGlass) {
        return LiquidGlassSurface(
          radius: 999,
          elevated: true,
          child: SizedBox(width: 40, height: 40, child: menu),
        );
      }
      if (isMiuix) {
        return Container(
          width: 38,
          height: 38,
          alignment: Alignment.center,
          decoration: ShapeDecoration(
            color: c.surfaceContainer,
            shape: bryfoSquircleShape(12),
          ),
          child: menu,
        );
      }
      return Container(
        width: 40,
        height: 40,
        alignment: Alignment.center,
        decoration: BoxDecoration(
          color: c.surfaceContainer,
          borderRadius: BorderRadius.circular(999),
        ),
        child: menu,
      );
    }

    Widget? buildBackButton() {
      if (!widget.showBackButton) return null;
      final btn = IconButton(
        tooltip: s.back,
        icon: const Icon(Icons.arrow_back_rounded, size: 19),
        padding: EdgeInsets.zero,
        constraints: const BoxConstraints(minWidth: 38, minHeight: 38),
        onPressed: widget.onBack,
      );
      if (isLiquidGlass) {
        return LiquidGlassSurface(
          radius: 999,
          elevated: true,
          child: SizedBox(width: 40, height: 40, child: btn),
        );
      }
      if (isMiuix) {
        return Container(
          width: 38,
          height: 38,
          decoration: ShapeDecoration(
            color: c.surfaceContainer,
            shape: bryfoSquircleShape(12),
          ),
          child: btn,
        );
      }
      return Container(
        width: 40,
        height: 40,
        decoration: BoxDecoration(
          color: c.surfaceContainer,
          borderRadius: BorderRadius.circular(999),
        ),
        child: btn,
      );
    }

    Widget? buildAiToggle() {
      if (widget.onToggleAiSidebar == null) return null;
      final icon = widget.aiSidebarOpen
          ? Icons.auto_awesome_rounded
          : Icons.auto_awesome_outlined;

      if (isLiquidGlass) {
        return Tooltip(
          message: s.aiAssistantTitle,
          child: GestureDetector(
            onTap: widget.onToggleAiSidebar,
            child: LiquidGlassSurface(
              radius: 999,
              elevated: true,
              tintColor: widget.aiSidebarOpen ? c.accent : null,
              tintAlpha: widget.aiSidebarOpen ? 0.22 : 0.0,
              child: SizedBox(
                width: 40,
                height: 40,
                child: Icon(
                  icon,
                  size: 19,
                  color: widget.aiSidebarOpen
                      ? c.accent
                      : c.accentSoftForeground,
                ),
              ),
            ),
          ),
        );
      }

      if (isMd3e) {
        return Tooltip(
          message: s.aiAssistantTitle,
          child: Material(
            color: widget.aiSidebarOpen ? c.accent : c.tertiaryContainer,
            borderRadius: BorderRadius.circular(999),
            clipBehavior: Clip.antiAlias,
            child: InkWell(
              onTap: widget.onToggleAiSidebar,
              borderRadius: BorderRadius.circular(999),
              child: Container(
                height: 40,
                padding: EdgeInsets.symmetric(
                  horizontal: showAiLabel ? 14 : 10,
                ),
                alignment: Alignment.center,
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(
                      icon,
                      size: 18,
                      color: widget.aiSidebarOpen
                          ? c.accentForeground
                          : c.onTertiaryContainer,
                    ),
                    if (showAiLabel) ...[
                      const SizedBox(width: 6),
                      Text(
                        s.isZh ? 'AI 助手' : 'AI',
                        maxLines: 1,
                        style: TextStyle(
                          fontSize: 12.5,
                          fontWeight: FontWeight.w700,
                          color: widget.aiSidebarOpen
                              ? c.accentForeground
                              : c.onTertiaryContainer,
                        ),
                      ),
                    ],
                  ],
                ),
              ),
            ),
          ),
        );
      }

      // MIUIX: calm #EAF2FF (accentSoft) pill button
      return Tooltip(
        message: s.aiAssistantTitle,
        child: Material(
          color: widget.aiSidebarOpen ? c.accent : c.accentSoft,
          borderRadius: BorderRadius.circular(999),
          clipBehavior: Clip.antiAlias,
          child: InkWell(
            onTap: widget.onToggleAiSidebar,
            borderRadius: BorderRadius.circular(999),
            child: Container(
              height: 38,
              padding: EdgeInsets.symmetric(horizontal: showAiLabel ? 12 : 10),
              alignment: Alignment.center,
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(
                    icon,
                    size: 18,
                    color: widget.aiSidebarOpen
                        ? c.accentForeground
                        : c.accentSoftForeground,
                  ),
                  if (showAiLabel) ...[
                    const SizedBox(width: 5),
                    Text(
                      s.isZh ? 'AI 助手' : 'AI',
                      maxLines: 1,
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: FontWeight.w600,
                        color: widget.aiSidebarOpen
                            ? c.accentForeground
                            : c.accentSoftForeground,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      );
    }

    final backButton = buildBackButton();
    final aiToggle = buildAiToggle();

    return Padding(
      padding: EdgeInsets.fromLTRB(
        12,
        isLiquidGlass ? 10 : 8,
        12,
        isLiquidGlass ? 6 : 8,
      ),
      child: Row(
        children: [
          if (backButton != null) ...[
            backButton,
            const SizedBox(width: 8),
          ],
          Flexible(
            child: SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: BryfoAdaptiveActionBar(
                actions: actions,
                trailing: [buildOverflowButton()],
              ),
            ),
          ),
          const SizedBox(width: 8),
          ?aiToggle,
        ],
      ),
    );
  }

  Future<void> _handleUnsubscribe(ThreadSummary thread) async {
    final s = AppStrings.maybeOf(context);
    final res = await widget.onUnsubscribe(thread.id);
    if (!mounted || res == null) return;
    showBryfoUndoBanner(
      context,
      message: res.message.isNotEmpty ? res.message : s.unsubscribed,
      onUndo: () {},
      undoLabel: s.done,
      duration: const Duration(seconds: 3),
    );
  }

  Widget _buildMessageItem(
    BuildContext context,
    MessageDetail message, {
    required ThreadSummary thread,
    required bool expanded,
    required bool isLatest,
    required AppStrings s,
  }) {
    final c = context.bryfo;
    final senderName = message.fromName.isNotEmpty
        ? message.fromName
        : message.fromEmail;
    final domain = extractSenderDomain(message.fromEmail);
    final bimiUrl = (widget.apiClient != null && domain.isNotEmpty)
        ? widget.apiClient!.buildBimiUrl(domain)
        : null;
    final timeStr = _formatFullTimestamp(message.sentAt);

    if (!expanded) {
      // Single-line collapsed summary strip for earlier read messages
      final snippet = message.bodyText.replaceAll(RegExp(r'\s+'), ' ').trim();
      return BryfoSurfaceCard(
        secondary: true,
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
        onTap: () => setState(() => _expandedMessageIds.add(message.id)),
        child: Row(
          children: [
            SenderAvatar(
              name: senderName,
              email: message.fromEmail,
              imageUrl: bimiUrl,
              size: 26,
            ),
            const SizedBox(width: 10),
            Text(
              senderName,
              style: TextStyle(
                fontSize: 12.5,
                fontWeight: FontWeight.w600,
                color: c.foreground,
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                snippet,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: BryfoTypography.threadSnippet(c),
              ),
            ),
            const SizedBox(width: 10),
            Text(timeStr, style: BryfoTypography.metaCaption(c)),
          ],
        ),
      );
    }

    final trusted = widget.isSenderTrusted(message.fromEmail);
    final allowRemote =
        trusted || _allowImagesMessageIds.contains(message.id);
    final blockedInfo = _blockedInfoByMessage[message.id];
    final nonInlineAttachments = message.attachments
        .where((a) => !a.isInline)
        .toList(growable: false);
    final hasUnsub = (message.listUnsubscribeUrl?.isNotEmpty ?? false) ||
        message.listUnsubscribePost == true;

    return BryfoSurfaceCard(
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Header
          InkWell(
            onTap: isLatest
                ? null
                : () => setState(() => _expandedMessageIds.remove(message.id)),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SenderAvatar(
                  name: senderName,
                  email: message.fromEmail,
                  imageUrl: bimiUrl,
                  size: 36,
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Wrap(
                        spacing: 6,
                        crossAxisAlignment: WrapCrossAlignment.center,
                        children: [
                          Text(
                            senderName,
                            style: TextStyle(
                              fontSize: 13.5,
                              fontWeight: FontWeight.w600,
                              color: c.foreground,
                            ),
                          ),
                          if (message.fromName.isNotEmpty)
                            Text(
                              '<${message.fromEmail}>',
                              style: BryfoTypography.metaCaption(c),
                            ),
                          if (message.authResults != null)
                            _AuthResultsBadge(auth: message.authResults!),
                        ],
                      ),
                      const SizedBox(height: 2),
                      Text(
                        _formatRecipientsLine(message, s),
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(fontSize: 11.5, color: c.muted),
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 8),
                Column(
                  crossAxisAlignment: CrossAxisAlignment.end,
                  children: [
                    Text(timeStr, style: BryfoTypography.metaCaption(c)),
                    const SizedBox(height: 2),
                    Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        if (hasUnsub)
                          TextButton(
                            onPressed: () => _handleUnsubscribe(thread),
                            style: TextButton.styleFrom(
                              padding: const EdgeInsets.symmetric(horizontal: 6),
                              minimumSize: const Size(0, 24),
                            ),
                            child: Text(
                              s.unsubscribe,
                              style: const TextStyle(
                                fontSize: BryfoTypography.minFontSize,
                              ),
                            ),
                          ),
                        PopupMenuButton<String>(
                          tooltip: s.more,
                          padding: EdgeInsets.zero,
                          iconSize: 17,
                          icon: Icon(Icons.more_vert_rounded, size: 17, color: c.muted),
                          onSelected: (v) {
                            if (v == 'raw') {
                              _showRawSourceModal(message);
                            } else if (v == 'forward') {
                              widget.onOpenCompose?.call(
                                replyTo: message,
                                forward: true,
                              );
                            } else if (v == 'reply_all') {
                              widget.onOpenCompose?.call(
                                replyTo: message,
                                replyAll: true,
                              );
                            }
                          },
                          itemBuilder: (_) => [
                            PopupMenuItem(value: 'reply_all', child: Text(s.replyAll)),
                            PopupMenuItem(value: 'forward', child: Text(s.forward)),
                            PopupMenuItem(value: 'raw', child: Text(s.viewRawSource)),
                          ],
                        ),
                      ],
                    ),
                  ],
                ),
              ],
            ),
          ),

          // Remote images / tracking pixel warning banner
          if (!allowRemote &&
              blockedInfo != null &&
              (blockedInfo.blocked > 0 || blockedInfo.trackers > 0)) ...[
            const SizedBox(height: 10),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
              decoration: BoxDecoration(
                color: blockedInfo.trackers > 0
                    ? c.warningSoft
                    : c.surfaceSecondary,
                borderRadius: BorderRadius.circular(c.radius),
                border: Border.all(
                  color: blockedInfo.trackers > 0
                      ? c.warning.withValues(alpha: 0.45)
                      : c.border.withValues(alpha: 0.35),
                  width: 1.0,
                ),
              ),
              child: Wrap(
                spacing: 8,
                runSpacing: 4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Icon(
                    Icons.privacy_tip_outlined,
                    size: 15,
                    color: blockedInfo.trackers > 0
                        ? c.warningSoftForeground
                        : c.muted,
                  ),
                  Text(
                    blockedInfo.trackers > 0
                        ? s.trackingPixelCount(blockedInfo.trackers)
                        : s.trackingPixelBlocked,
                    style: TextStyle(
                      fontSize: 12,
                      color: blockedInfo.trackers > 0
                          ? c.warningSoftForeground
                          : c.foreground,
                    ),
                  ),
                  TextButton(
                    onPressed: () => setState(
                      () => _allowImagesMessageIds.add(message.id),
                    ),
                    style: TextButton.styleFrom(
                      minimumSize: const Size(0, 26),
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 2,
                      ),
                      tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                      visualDensity: VisualDensity.compact,
                    ),
                    child: Text(
                      s.showRemoteImages,
                      style: const TextStyle(fontSize: 12),
                    ),
                  ),
                  TextButton(
                    onPressed: () => widget.onTrustSender(message.fromEmail),
                    style: TextButton.styleFrom(
                      minimumSize: const Size(0, 26),
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 2,
                      ),
                      tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                      visualDensity: VisualDensity.compact,
                    ),
                    child: Text(
                      s.trustSender,
                      style: const TextStyle(fontSize: 12),
                    ),
                  ),
                ],
              ),
            ),
          ],

          // Calendar Invite Card
          if (message.calendarEvent != null) ...[
            const SizedBox(height: 12),
            _CalendarInviteCard(
              event: message.calendarEvent!,
              onRsvp: (status) => widget.onRsvp(message.id, status),
            ),
          ],

          const SizedBox(height: 12),

          // Dual-Layer HTML Body Renderer
          MailBodyRenderer(
            html: message.bodyHtml,
            plainText: message.bodyText,
            baseUrl: widget.baseUrl.isNotEmpty
                ? widget.baseUrl
                : (widget.apiClient?.baseUrl ?? ''),
            attachments: message.attachments,
            allowRemoteImages: allowRemote,
            title: message.subject,
            sandboxWidgetBuilder: widget.sandboxWidgetBuilder,
            onBlockedInfo: (blocked, trackers) {
              final prev = _blockedInfoByMessage[message.id];
              if (prev == null ||
                  prev.blocked != blocked ||
                  prev.trackers != trackers) {
                setState(() {
                  _blockedInfoByMessage[message.id] = (
                    blocked: blocked,
                    trackers: trackers,
                  );
                });
              }
            },
          ),

          // Attachments strip
          if (nonInlineAttachments.isNotEmpty) ...[
            const SizedBox(height: 14),
            Divider(color: c.separator, height: 1),
            const SizedBox(height: 10),
            Text(
              '${s.attachmentsTitle} (${nonInlineAttachments.length})',
              style: BryfoTypography.metaCaption(c),
            ),
            const SizedBox(height: 6),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final att in nonInlineAttachments)
                  _AttachmentChip(
                    attachment: att,
                    onTap: () => AttachmentPreviewDialog.show(
                      context,
                      attachment: att,
                      apiClient: widget.apiClient,
                    ),
                  ),
              ],
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildNotesSection(
    BuildContext context,
    ThreadSummary thread,
    AppStrings s,
  ) {
    final c = context.bryfo;
    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          InkWell(
            onTap: () => setState(() => _notesExpanded = !_notesExpanded),
            child: Row(
              children: [
                Icon(Icons.sticky_note_2_outlined, size: 15, color: c.muted),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    '${s.notesTitle}${widget.notes.isNotEmpty ? ' (${widget.notes.length})' : ''}',
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                ),
                Icon(
                  _notesExpanded
                      ? Icons.keyboard_arrow_up_rounded
                      : Icons.keyboard_arrow_down_rounded,
                  size: 18,
                  color: c.muted,
                ),
              ],
            ),
          ),
          if (_notesExpanded) ...[
            const SizedBox(height: 8),
            for (final note in widget.notes)
              Padding(
                padding: const EdgeInsets.only(bottom: 6),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(
                      child: Text(
                        note.content,
                        style: TextStyle(fontSize: 12.5, color: c.foreground),
                      ),
                    ),
                    IconButton(
                      tooltip: s.edit,
                      icon: Icon(Icons.edit_outlined, size: 15, color: c.muted),
                      visualDensity: VisualDensity.compact,
                      onPressed: () {
                        setState(() {
                          _editingNoteId = note.id;
                          _noteController.text = note.content;
                        });
                      },
                    ),
                    IconButton(
                      tooltip: s.delete,
                      icon: Icon(Icons.delete_outline_rounded, size: 15, color: c.muted),
                      visualDensity: VisualDensity.compact,
                      onPressed: () => widget.onDeleteNote(note.id),
                    ),
                  ],
                ),
              ),
            Row(
              children: [
                Expanded(
                  child: TextField(
                    controller: _noteController,
                    maxLines: 2,
                    minLines: 1,
                    style: TextStyle(fontSize: 12.5, color: c.foreground),
                    decoration: InputDecoration(
                      hintText: s.notesPlaceholder,
                      contentPadding: const EdgeInsets.symmetric(
                        horizontal: 10,
                        vertical: 8,
                      ),
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                BryfoButton(
                  label: _editingNoteId != null ? s.save : s.add,
                  compact: true,
                  loading: _savingNote,
                  variant: BryfoButtonVariant.secondary,
                  onPressed: _savingNote
                      ? null
                      : () async {
                          final text = _noteController.text.trim();
                          if (text.isEmpty) return;
                          setState(() => _savingNote = true);
                          try {
                            if (_editingNoteId != null) {
                              await widget.onUpdateNote(_editingNoteId!, text);
                            } else {
                              await widget.onCreateNote(thread.id, text);
                            }
                            if (mounted) {
                              setState(() {
                                _editingNoteId = null;
                                _noteController.clear();
                              });
                            }
                          } finally {
                            if (mounted) setState(() => _savingNote = false);
                          }
                        },
                ),
              ],
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildReplyDock(
    BuildContext context,
    MessageDetail latestMsg,
    AppStrings s,
  ) {
    final c = context.bryfo;
    final system = c.designSystem;
    final isLiquidGlass = system == BryfoDesignSystem.liquidGlass;
    final isMd3e = system == BryfoDesignSystem.md3e;
    final isMiuix = system == BryfoDesignSystem.miuix;

    if (!_replyOpen) {
      final Color pillBg = isMd3e
          ? c.surfaceContainerHigh
          : c.surfaceContainer;

      final Widget capsuleInner = Row(
        children: [
          Expanded(
            child: InkWell(
              onTap: () => _openInlineReply(replyAll: false),
              borderRadius: BorderRadius.circular(999),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 14,
                  vertical: 11,
                ),
                child: Row(
                  children: [
                    Icon(Icons.reply_rounded, size: 18, color: c.muted),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        s.reply,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 13.5,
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
          IconButton(
            tooltip: s.replyAll,
            icon: Icon(Icons.reply_all_rounded, size: 18, color: c.muted),
            visualDensity: VisualDensity.compact,
            onPressed: () => _openInlineReply(replyAll: true),
          ),
          IconButton(
            tooltip: s.forward,
            icon: Icon(Icons.forward_rounded, size: 18, color: c.muted),
            visualDensity: VisualDensity.compact,
            onPressed: () => widget.onOpenCompose?.call(
              replyTo: latestMsg,
              forward: true,
            ),
          ),
          const SizedBox(width: 4),
        ],
      );

      final Widget sendButton = Semantics(
        button: true,
        label: s.send,
        child: Tooltip(
          message: s.send,
          excludeFromSemantics: true,
          child: Material(
            color: c.accent,
            shape: const CircleBorder(),
            clipBehavior: Clip.antiAlias,
            child: InkWell(
              onTap: () => _openInlineReply(replyAll: false),
              customBorder: const CircleBorder(),
              child: SizedBox(
                width: 44,
                height: 44,
                child: Icon(
                  Icons.send_rounded,
                  size: 18,
                  color: c.accentForeground,
                ),
              ),
            ),
          ),
        ),
      );

      return Padding(
        padding: EdgeInsets.fromLTRB(
          14,
          isLiquidGlass ? 6 : 8,
          14,
          isLiquidGlass ? 12 : 12,
        ),
        child: Row(
          children: [
            Expanded(
              child: isLiquidGlass
                  ? LiquidGlassSurface(
                      radius: 999,
                      elevated: true,
                      child: SizedBox(height: 46, child: capsuleInner),
                    )
                  : Container(
                      height: 46,
                      decoration: BoxDecoration(
                        color: pillBg,
                        borderRadius: BorderRadius.circular(999),
                      ),
                      child: capsuleInner,
                    ),
            ),
            const SizedBox(width: 8),
            sendButton,
          ],
        ),
      );
    }

    final Widget composerBody = Padding(
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            children: [
              Text(
                _replyAll ? s.replyAll : s.reply,
                style: TextStyle(
                  fontSize: 12.5,
                  fontWeight: FontWeight.w600,
                  color: c.foreground,
                ),
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  latestMsg.fromEmail,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: BryfoTypography.metaCaption(c),
                ),
              ),
              IconButton(
                tooltip: s.isZh ? '展开完整写信' : 'Pop out compose',
                icon: const Icon(Icons.open_in_full_rounded, size: 15),
                visualDensity: VisualDensity.compact,
                onPressed: () => widget.onOpenCompose?.call(
                  replyTo: latestMsg,
                  replyAll: _replyAll,
                ),
              ),
              IconButton(
                tooltip: s.close,
                icon: const Icon(Icons.close_rounded, size: 16),
                visualDensity: VisualDensity.compact,
                onPressed: () => setState(() => _replyOpen = false),
              ),
            ],
          ),
          const SizedBox(height: 6),
          TextField(
            controller: _replyController,
            autofocus: true,
            minLines: 3,
            maxLines: 6,
            style: TextStyle(fontSize: 13.5, color: c.foreground),
            decoration: InputDecoration(
              hintText: s.bodyPlaceholder,
              filled: true,
              fillColor: isMd3e
                  ? c.surfaceContainerHigh
                  : (isLiquidGlass
                      ? c.surface.withValues(alpha: 0.65)
                      : c.surface),
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(16),
                borderSide: BorderSide.none,
              ),
              enabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(16),
                borderSide: BorderSide.none,
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(16),
                borderSide: BorderSide(color: c.accent, width: 1.2),
              ),
              contentPadding: const EdgeInsets.symmetric(
                horizontal: 12,
                vertical: 10,
              ),
            ),
          ),
          const SizedBox(height: 10),
          Row(
            children: [
              BryfoButton(
                onPressed:
                    _sendingReply ? null : () => _submitQuickReply(latestMsg),
                loading: _sendingReply,
                icon: Icons.send_rounded,
                label: s.send,
                variant: BryfoButtonVariant.primary,
                compact: true,
              ),
              const SizedBox(width: 8),
              BryfoButton(
                onPressed: () => setState(() => _replyAll = !_replyAll),
                label: _replyAll ? s.reply : s.replyAll,
                variant: BryfoButtonVariant.ghost,
                compact: true,
              ),
            ],
          ),
        ],
      ),
    );

    if (isLiquidGlass) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(14, 0, 14, 12),
        child: LiquidGlassSurface(
          radius: 22,
          elevated: true,
          child: composerBody,
        ),
      );
    }

    return Padding(
      padding: const EdgeInsets.fromLTRB(14, 4, 14, 12),
      child: Container(
        decoration: isMiuix
            ? ShapeDecoration(
                color: c.surfaceContainer,
                shape: bryfoSquircleShape(20),
              )
            : BoxDecoration(
                color: c.surfaceContainer,
                borderRadius: BorderRadius.circular(24),
              ),
        child: composerBody,
      ),
    );
  }

  static String _formatRecipientsLine(MessageDetail msg, AppStrings s) {
    final parts = <String>[];
    if (msg.to.isNotEmpty) {
      final to = msg.to
          .map((a) => a.name.isNotEmpty ? a.name : a.email)
          .join(', ');
      parts.add('${s.toLabel}: $to');
    }
    if (msg.cc.isNotEmpty) {
      final cc = msg.cc
          .map((a) => a.name.isNotEmpty ? a.name : a.email)
          .join(', ');
      parts.add('${s.ccLabel}: $cc');
    }
    return parts.join(' · ');
  }

  static String _formatFullTimestamp(String iso) {
    final dt = DateTime.tryParse(iso)?.toLocal();
    if (dt == null) return iso;
    return DateFormat('yyyy-MM-dd HH:mm').format(dt);
  }
}

class _AuthResultsBadge extends StatelessWidget {
  const _AuthResultsBadge({required this.auth});

  final MessageAuthResults auth;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final vals = [auth.spf, auth.dkim, auth.dmarc]
        .whereType<String>()
        .map((v) => v.toLowerCase())
        .toList();
    if (vals.isEmpty) return const SizedBox.shrink();

    final failed = vals.any((v) => v.contains('fail') || v.contains('permerror'));
    final passed = vals.any((v) => v == 'pass') && !failed;
    final detail = [
      if (auth.spf != null) 'SPF: ${auth.spf}',
      if (auth.dkim != null) 'DKIM: ${auth.dkim}',
      if (auth.dmarc != null) 'DMARC: ${auth.dmarc}',
    ].join('\n');

    return Tooltip(
      message: detail,
      child: Icon(
        failed
            ? Icons.gpp_bad_outlined
            : (passed ? Icons.verified_user_outlined : Icons.security_outlined),
        size: 14,
        color: failed ? c.danger : (passed ? c.success : c.muted),
        semanticLabel: failed ? s.signatureInvalid : s.signatureValid,
      ),
    );
  }
}

class _CalendarInviteCard extends StatefulWidget {
  const _CalendarInviteCard({
    required this.event,
    required this.onRsvp,
  });

  final CalendarEventMeta event;
  final Future<String?> Function(String status) onRsvp;

  @override
  State<_CalendarInviteCard> createState() => _CalendarInviteCardState();
}

class _CalendarInviteCardState extends State<_CalendarInviteCard> {
  String? _busy;
  String? _responded;

  Future<void> _respond(String status) async {
    setState(() => _busy = status);
    try {
      final res = await widget.onRsvp(status);
      if (mounted && res != null) {
        setState(() => _responded = res);
      }
    } finally {
      if (mounted) setState(() => _busy = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final ev = widget.event;
    final start = ev.startAt != null ? DateTime.tryParse(ev.startAt!)?.toLocal() : null;
    final end = ev.endAt != null ? DateTime.tryParse(ev.endAt!)?.toLocal() : null;
    final fmt = DateFormat('yyyy-MM-dd HH:mm');
    final timeLine = start != null
        ? (end != null ? '${fmt.format(start)} – ${DateFormat('HH:mm').format(end)}' : fmt.format(start))
        : '';

    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.all(12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.event_outlined, size: 17, color: c.accentSoftForeground),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  ev.summary.isNotEmpty ? ev.summary : s.icsEventTitle,
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
              ),
              if (_responded != null)
                BryfoTagPill(label: _responded!, tone: c.success),
            ],
          ),
          if (timeLine.isNotEmpty) ...[
            const SizedBox(height: 6),
            Text(timeLine, style: BryfoTypography.metaCaption(c, color: c.foreground)),
          ],
          if (ev.location != null && ev.location!.isNotEmpty) ...[
            const SizedBox(height: 4),
            Text(ev.location!, style: TextStyle(fontSize: 12, color: c.muted)),
          ],
          if (ev.organizer != null && ev.organizer!.isNotEmpty) ...[
            const SizedBox(height: 4),
            Text(
              '${ev.organizerCn ?? ev.organizer}',
              style: TextStyle(fontSize: 12, color: c.muted),
            ),
          ],
          if (ev.attendees != null && ev.attendees!.isNotEmpty) ...[
            const SizedBox(height: 6),
            Wrap(
              spacing: 6,
              runSpacing: 4,
              children: [
                for (final att in ev.attendees!.take(6))
                  BryfoTagPill(label: att.name?.isNotEmpty == true ? att.name! : att.email),
              ],
            ),
          ],
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 6,
            children: [
              BryfoButton(
                label: s.icsAccept,
                compact: true,
                loading: _busy == 'accepted',
                variant: _responded == 'accepted'
                    ? BryfoButtonVariant.primary
                    : BryfoButtonVariant.secondary,
                onPressed: _busy != null ? null : () => _respond('accepted'),
              ),
              BryfoButton(
                label: s.icsTentative,
                compact: true,
                loading: _busy == 'tentative',
                variant: BryfoButtonVariant.secondary,
                onPressed: _busy != null ? null : () => _respond('tentative'),
              ),
              BryfoButton(
                label: s.icsDecline,
                compact: true,
                loading: _busy == 'declined',
                variant: BryfoButtonVariant.ghost,
                onPressed: _busy != null ? null : () => _respond('declined'),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _AttachmentChip extends StatelessWidget {
  const _AttachmentChip({
    required this.attachment,
    required this.onTap,
  });

  final AttachmentMeta attachment;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Material(
      color: c.surfaceSecondary,
      borderRadius: BorderRadius.circular(c.buttonRadius),
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(c.buttonRadius),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(c.buttonRadius),
            border: Border.fromBorderSide(c.secondaryBorder()),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                attachment.storedRemotely == true
                    ? Icons.cloud_download_outlined
                    : Icons.insert_drive_file_outlined,
                size: 16,
                color: c.muted,
              ),
              const SizedBox(width: 7),
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 190),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      attachment.filename,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: FontWeight.w500,
                        color: c.foreground,
                      ),
                    ),
                    Text(
                      formatAttachmentBytes(attachment.sizeBytes),
                      style: BryfoTypography.metaCaption(c),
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
}

class _AiPredraftCard extends StatelessWidget {
  const _AiPredraftCard({
    required this.draft,
    required this.onEdit,
    required this.onSend,
    required this.onDiscard,
  });

  final Draft draft;
  final VoidCallback onEdit;
  final VoidCallback? onSend;
  final VoidCallback onDiscard;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final system = c.designSystem;
    final isLiquidGlass = system == BryfoDesignSystem.liquidGlass;
    final isMiuix = system == BryfoDesignSystem.miuix;
    final isMd3e = system == BryfoDesignSystem.md3e;
    final preview = draft.bodyText.trim().isNotEmpty
        ? draft.bodyText.trim()
        : draft.bodyHtml.replaceAll(RegExp(r'<[^>]+>'), ' ').trim();

    final Color headerColor = isMd3e
        ? c.onTertiaryContainer
        : c.accentSoftForeground;

    final Decoration decoration = isMd3e
        ? BoxDecoration(
            color: c.tertiaryContainer,
            borderRadius: BorderRadius.circular(24),
          )
        : (isMiuix
            ? ShapeDecoration(
                color: c.accentSoft,
                shape: bryfoSquircleShape(18),
              )
            : BoxDecoration(
                color: c.accent.withValues(alpha: 0.055),
                borderRadius: BorderRadius.circular(16),
                border: Border.all(
                  color: c.accent.withValues(alpha: 0.12),
                  width: 1.0,
                ),
              ));

    return Container(
      padding: EdgeInsets.all(isMd3e ? 16 : (isLiquidGlass ? 13 : 14)),
      decoration: decoration,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(
                Icons.auto_awesome_rounded,
                size: 16,
                color: headerColor,
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  s.isZh ? 'AI 预拟草稿' : 'AI Pre-Draft',
                  style: TextStyle(
                    fontSize: isMd3e ? 13 : 12,
                    fontWeight: isMd3e ? FontWeight.w700 : FontWeight.w600,
                    color: headerColor,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Text(
            preview,
            maxLines: 4,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: 12.5,
              height: 1.45,
              color: isMd3e ? c.onTertiaryContainer : c.foreground,
            ),
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 6,
            children: [
              if (onSend != null)
                BryfoButton(
                  onPressed: onSend,
                  label: s.send,
                  icon: Icons.send_rounded,
                  compact: true,
                  variant: BryfoButtonVariant.primary,
                ),
              BryfoButton(
                onPressed: onEdit,
                label: s.edit,
                compact: true,
                variant: BryfoButtonVariant.secondary,
              ),
              BryfoButton(
                onPressed: onDiscard,
                label: s.discardDraft,
                compact: true,
                variant: BryfoButtonVariant.ghost,
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _RawSourceDialog extends StatefulWidget {
  const _RawSourceDialog({
    required this.messageId,
    required this.apiClient,
    required this.title,
  });

  final String messageId;
  final BryfoApiClient apiClient;
  final String title;

  @override
  State<_RawSourceDialog> createState() => _RawSourceDialogState();
}

class _RawSourceDialogState extends State<_RawSourceDialog> {
  String? _raw;
  String? _error;

  @override
  void initState() {
    super.initState();
    widget.apiClient.getRawMessage(widget.messageId).then((raw) {
      if (mounted) setState(() => _raw = raw);
    }).catchError((Object err) {
      if (mounted) setState(() => _error = err.toString());
    });
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    return Dialog(
      insetPadding: const EdgeInsets.all(24),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 820, maxHeight: 620),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 12, 8, 12),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      widget.title,
                      style: TextStyle(
                        fontSize: 15,
                        fontWeight: FontWeight.w600,
                        color: c.foreground,
                      ),
                    ),
                  ),
                  IconButton(
                    tooltip: s.close,
                    icon: const Icon(Icons.close_rounded, size: 18),
                    onPressed: () => Navigator.pop(context),
                  ),
                ],
              ),
            ),
            Divider(color: c.separator, height: 1),
            Expanded(
              child: _error != null
                  ? Padding(
                      padding: const EdgeInsets.all(16),
                      child: BryfoErrorBanner(message: _error!),
                    )
                  : _raw == null
                      ? const Center(child: CircularProgressIndicator())
                      : SingleChildScrollView(
                          padding: const EdgeInsets.all(14),
                          child: SelectableText(
                            _raw!,
                            style: BryfoTypography.monoMeta(
                              c,
                              fontSize: 11.5,
                              fontWeight: FontWeight.w400,
                            ),
                          ),
                        ),
            ),
          ],
        ),
      ),
    );
  }
}
