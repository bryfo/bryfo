import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/network/bryfo_sse_client.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// Embeddable AI Assistant sidebar (desktop 4th pane or mobile sheet/route).
///
/// Supports multi-conversation management, thread quick actions, inbox
/// classification, SSE streaming responses with stop/cancel, and clean
/// `MarkdownContent` rendering obeying `DESIGN.md`.
class AISidebarPanel extends ConsumerStatefulWidget {
  const AISidebarPanel({
    super.key,
    this.activeThreadId,
    this.activeThreadSubject,
    this.apiClient,
    this.sseClient,
    this.onClose,
    this.onOpenMcpApprovals,
    this.onDraftReply,
    this.autoLoad = true,
  });

  final String? activeThreadId;
  final String? activeThreadSubject;
  final BryfoApiClient? apiClient;
  final BryfoSseClient? sseClient;
  final VoidCallback? onClose;
  final VoidCallback? onOpenMcpApprovals;
  final ValueChanged<String>? onDraftReply;
  final bool autoLoad;

  @override
  ConsumerState<AISidebarPanel> createState() => _AISidebarPanelState();
}

class _AISidebarPanelState extends ConsumerState<AISidebarPanel> {
  final TextEditingController _inputController = TextEditingController();
  final ScrollController _scrollController = ScrollController();
  final FocusNode _inputFocus = FocusNode();

  AIStatus? _status;
  List<AIConversation> _conversations = const [];
  String? _activeConversationId;
  List<AIMessage> _messages = <AIMessage>[];

  bool _loading = false;
  bool _loadingMessages = false;
  bool _streaming = false;
  bool _classifying = false;
  String? _classifyStatus;
  String _streamingBuffer = '';
  CancelToken? _streamCancelToken;
  StreamSubscription<AIChatStreamChunk>? _streamSub;
  String? _errorMessage;

  BryfoApiClient? get _api => widget.apiClient ?? ref.read(apiClientProvider);
  BryfoSseClient? get _sse => widget.sseClient ?? ref.read(sseClientProvider);

  @override
  void initState() {
    super.initState();
    _inputFocus.onKeyEvent = _handleComposerKeyEvent;
    if (widget.autoLoad) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) unawaited(_bootstrap());
      });
    }
  }

  @override
  void dispose() {
    _streamCancelToken?.cancel('disposed');
    unawaited(_streamSub?.cancel());
    _inputFocus.dispose();
    _inputController.dispose();
    _scrollController.dispose();
    super.dispose();
  }

  KeyEventResult _handleComposerKeyEvent(FocusNode node, KeyEvent event) {
    if (event is KeyDownEvent &&
        event.logicalKey == LogicalKeyboardKey.enter &&
        !HardwareKeyboard.instance.isShiftPressed &&
        !HardwareKeyboard.instance.isControlPressed &&
        !HardwareKeyboard.instance.isMetaPressed) {
      if (!_streaming && _inputController.text.trim().isNotEmpty) {
        unawaited(_sendMessage(_inputController.text.trim()));
        return KeyEventResult.handled;
      }
    }
    return KeyEventResult.ignored;
  }

  Future<void> _bootstrap() async {
    final api = _api;
    if (api == null) return;
    setState(() {
      _loading = true;
      _errorMessage = null;
    });
    try {
      final results = await Future.wait<dynamic>([
        api.aiStatus(),
        api.listConversations(),
      ]);
      if (!mounted) return;
      final status = results[0] as AIStatus;
      final convs = results[1] as List<AIConversation>;
      setState(() {
        _status = status;
        _conversations = convs;
        if (_activeConversationId == null && convs.isNotEmpty) {
          _activeConversationId = convs.first.id;
        }
      });
      if (_activeConversationId != null) {
        await _loadConversation(_activeConversationId!);
      }
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      final s = AppStrings.maybeOf(context);
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _loadConversation(String id) async {
    final api = _api;
    if (api == null) return;
    setState(() {
      _loadingMessages = true;
      _errorMessage = null;
    });
    try {
      final res = await api.getConversation(id);
      if (!mounted) return;
      setState(() {
        _activeConversationId = res.conversation.id;
        _messages = List<AIMessage>.from(res.messages);
      });
      _scrollToBottom();
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      final s = AppStrings.maybeOf(context);
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _loadingMessages = false);
    }
  }

  Future<AIConversation?> _createNewConversation({String? title}) async {
    final api = _api;
    if (api == null) return null;
    final s = AppStrings.maybeOf(context);
    try {
      final conv = await api.createConversation(
        title: title,
        contextThreadId: widget.activeThreadId,
      );
      if (!mounted) return conv;
      setState(() {
        _conversations = <AIConversation>[conv, ..._conversations];
        _activeConversationId = conv.id;
        _messages = <AIMessage>[];
        _streamingBuffer = '';
        _errorMessage = null;
      });
      return conv;
    } on BryfoApiException catch (e) {
      if (!mounted) return null;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
      return null;
    }
  }

  Future<void> _deleteActiveConversation() async {
    final id = _activeConversationId;
    final api = _api;
    if (id == null || api == null) return;
    final s = AppStrings.maybeOf(context);

    final confirm = await showDialog<bool>(
      context: context,
      builder: (dialogCtx) {
        final c = dialogCtx.bryfo;
        return AlertDialog(
          backgroundColor: c.overlay,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(c.cardRadius),
            side: BorderSide(color: c.border, width: c.borderWidth),
          ),
          title: Text(
            s.aiClearConversation,
            style: TextStyle(
              fontSize: 15,
              fontWeight: FontWeight.w600,
              color: c.foreground,
            ),
          ),
          content: Text(
            s.isZh ? '确定删除当前 AI 对话吗？' : 'Delete this AI conversation?',
            style: TextStyle(fontSize: 13, color: c.muted),
          ),
          actions: [
            BryfoButton(
              onPressed: () => Navigator.of(dialogCtx).pop(false),
              label: s.cancel,
              variant: BryfoButtonVariant.ghost,
              compact: true,
            ),
            BryfoButton(
              onPressed: () => Navigator.of(dialogCtx).pop(true),
              label: s.delete,
              variant: BryfoButtonVariant.danger,
              compact: true,
            ),
          ],
        );
      },
    );
    if (confirm != true) return;

    try {
      await api.deleteConversation(id);
      if (!mounted) return;
      final remaining = _conversations.where((c) => c.id != id).toList();
      setState(() {
        _conversations = remaining;
        _activeConversationId = remaining.isNotEmpty ? remaining.first.id : null;
        _messages = <AIMessage>[];
      });
      if (_activeConversationId != null) {
        await _loadConversation(_activeConversationId!);
      }
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    }
  }

  void _stopStreaming() {
    _streamCancelToken?.cancel('user_stopped');
    unawaited(_streamSub?.cancel());
    _streamSub = null;
    if (!mounted) return;
    setState(() {
      if (_streamingBuffer.isNotEmpty) {
        _messages.add(
          AIMessage(
            id: 'local-asst-${DateTime.now().microsecondsSinceEpoch}',
            role: 'assistant',
            content: _streamingBuffer,
            createdAt: DateTime.now().toUtc().toIso8601String(),
          ),
        );
      }
      _streaming = false;
      _streamingBuffer = '';
    });
  }

  Future<void> _sendMessage(String text) async {
    final trimmed = text.trim();
    if (trimmed.isEmpty || _streaming) return;
    final sse = _sse;
    final s = AppStrings.maybeOf(context);
    if (sse == null) {
      setState(() => _errorMessage = s.unknownError);
      return;
    }

    _inputController.clear();
    setState(() => _errorMessage = null);

    var convId = _activeConversationId;
    if (convId == null || convId.isEmpty) {
      final created = await _createNewConversation(
        title: trimmed.length > 36 ? '${trimmed.substring(0, 36)}…' : trimmed,
      );
      if (created == null || !mounted) return;
      convId = created.id;
    }

    final userMsg = AIMessage(
      id: 'local-user-${DateTime.now().microsecondsSinceEpoch}',
      role: 'user',
      content: trimmed,
      createdAt: DateTime.now().toUtc().toIso8601String(),
    );

    final cancelToken = CancelToken();
    _streamCancelToken = cancelToken;

    setState(() {
      _messages.add(userMsg);
      _streaming = true;
      _streamingBuffer = '';
    });
    _scrollToBottom();

    try {
      final stream = sse.streamAIChat(
        conversationId: convId,
        content: trimmed,
        contextThreadId: widget.activeThreadId,
        cancelToken: cancelToken,
      );

      final completer = Completer<void>();
      _streamSub = stream.listen(
        (chunk) {
          if (!mounted) return;
          if (chunk.error != null && chunk.error!.isNotEmpty) {
            final errCode = chunk.data['code'] as String?;
            setState(() {
              _errorMessage = s.translateErrorCode(errCode, chunk.error!);
            });
            return;
          }
          if (chunk.delta != null && chunk.delta!.isNotEmpty) {
            setState(() {
              _streamingBuffer += chunk.delta!;
            });
            _scrollToBottom();
          }
          if (chunk.done && !completer.isCompleted) {
            completer.complete();
          }
        },
        onError: (Object err) {
          if (!completer.isCompleted) completer.completeError(err);
        },
        onDone: () {
          if (!completer.isCompleted) completer.complete();
        },
        cancelOnError: true,
      );

      await completer.future;
      if (!mounted) return;
      setState(() {
        if (_streamingBuffer.isNotEmpty) {
          _messages.add(
            AIMessage(
              id: 'local-asst-${DateTime.now().microsecondsSinceEpoch}',
              role: 'assistant',
              content: _streamingBuffer,
              createdAt: DateTime.now().toUtc().toIso8601String(),
            ),
          );
        }
        _streaming = false;
        _streamingBuffer = '';
      });
      _scrollToBottom();
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _streaming = false;
        _streamingBuffer = '';
        _errorMessage = s.translateErrorCode(e.code, e.message);
      });
    } catch (e) {
      if (!mounted || cancelToken.isCancelled) return;
      setState(() {
        _streaming = false;
        _streamingBuffer = '';
        _errorMessage = e.toString();
      });
    } finally {
      _streamSub = null;
      _streamCancelToken = null;
    }
  }

  Future<void> _summarizeActiveThread() async {
    final threadId = widget.activeThreadId;
    final api = _api;
    if (threadId == null || api == null || _streaming) return;
    final s = AppStrings.maybeOf(context);

    setState(() {
      _messages.add(
        AIMessage(
          id: 'local-user-${DateTime.now().microsecondsSinceEpoch}',
          role: 'user',
          content: s.aiSummarizeThread,
          createdAt: DateTime.now().toUtc().toIso8601String(),
        ),
      );
      _streaming = true;
      _errorMessage = null;
    });
    _scrollToBottom();

    try {
      final summary = await api.summarizeThread(threadId);
      if (!mounted) return;
      setState(() {
        _messages.add(
          AIMessage(
            id: 'local-summary-${DateTime.now().microsecondsSinceEpoch}',
            role: 'assistant',
            content: summary,
            createdAt: DateTime.now().toUtc().toIso8601String(),
          ),
        );
      });
      _scrollToBottom();
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _streaming = false);
    }
  }

  Future<void> _classifyInbox() async {
    final api = _api;
    if (api == null || _classifying) return;
    final s = AppStrings.maybeOf(context);
    setState(() {
      _classifying = true;
      _classifyStatus = s.isZh ? '正在排队分类…' : 'Queueing classification…';
      _errorMessage = null;
    });
    try {
      final queued = await api.classifyHistory();
      if (!mounted) return;
      setState(() {
        _classifyStatus = s.isZh
            ? '已提交 $queued 封邮件进行智能分类'
            : 'Queued $queued emails for classification';
      });
      // Refresh AI status snapshot cleanly.
      try {
        final nextStatus = await api.aiStatus();
        if (mounted) setState(() => _status = nextStatus);
      } catch (_) {
        // Ignore follow-up status error.
      }
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _classifyStatus = null;
        _errorMessage = s.translateErrorCode(e.code, e.message);
      });
    } finally {
      if (mounted) setState(() => _classifying = false);
    }
  }

  void _scrollToBottom() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!_scrollController.hasClients) return;
      _scrollController.animateTo(
        _scrollController.position.maxScrollExtent,
        duration: const Duration(milliseconds: 180),
        curve: Curves.easeOut,
      );
    });
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final clsStats = _status?.classification;

    return Container(
      decoration: BoxDecoration(
        color: c.surface,
        border: Border(left: BorderSide(color: c.border, width: c.borderWidth)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Header
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
            decoration: BoxDecoration(
              color: c.surfaceSecondary,
              border: Border(bottom: BorderSide(color: c.separator, width: 1)),
            ),
            child: Row(
              children: [
                Icon(Icons.auto_awesome_rounded, size: 17, color: c.accent),
                const SizedBox(width: 6),
                Expanded(
                  child: _conversations.isEmpty
                      ? Text(
                          s.aiAssistantTitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 13,
                            fontWeight: FontWeight.w600,
                            color: c.foreground,
                          ),
                        )
                      : DropdownButtonHideUnderline(
                          child: DropdownButton<String>(
                            value: _activeConversationId,
                            isDense: true,
                            isExpanded: true,
                            dropdownColor: c.overlay,
                            style: TextStyle(
                              fontSize: 12.5,
                              fontWeight: FontWeight.w600,
                              color: c.foreground,
                            ),
                            items: _conversations
                                .map(
                                  (conv) => DropdownMenuItem<String>(
                                    value: conv.id,
                                    child: Text(
                                      conv.title.isEmpty
                                          ? (s.isZh ? '新对话' : 'New chat')
                                          : conv.title,
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                    ),
                                  ),
                                )
                                .toList(),
                            onChanged: (nextId) {
                              if (nextId == null ||
                                  nextId == _activeConversationId) {
                                return;
                              }
                              unawaited(_loadConversation(nextId));
                            },
                          ),
                        ),
                ),
                IconButton(
                  tooltip: s.isZh ? '新建对话' : 'New conversation',
                  onPressed: () => _createNewConversation(),
                  icon: Icon(
                    Icons.add_comment_outlined,
                    size: 17,
                    color: c.foreground,
                  ),
                  visualDensity: VisualDensity.compact,
                ),
                if (_activeConversationId != null)
                  IconButton(
                    tooltip: s.aiClearConversation,
                    onPressed: _deleteActiveConversation,
                    icon: Icon(
                      Icons.delete_outline_rounded,
                      size: 17,
                      color: c.muted,
                    ),
                    visualDensity: VisualDensity.compact,
                  ),
                if (widget.onOpenMcpApprovals != null)
                  IconButton(
                    tooltip: s.mcpApprovalTitle,
                    onPressed: widget.onOpenMcpApprovals,
                    icon: Icon(
                      Icons.verified_user_outlined,
                      size: 17,
                      color: c.muted,
                    ),
                    visualDensity: VisualDensity.compact,
                  ),
                if (widget.onClose != null)
                  IconButton(
                    tooltip: s.close,
                    onPressed: widget.onClose,
                    icon: Icon(
                      Icons.close_rounded,
                      size: 18,
                      color: c.foreground,
                    ),
                    visualDensity: VisualDensity.compact,
                  ),
              ],
            ),
          ),

          // Status & Classify Inbox bar
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: c.separator, width: 1)),
            ),
            child: Row(
              children: [
                if (_status != null) ...[
                  BryfoStatusDot(
                    color: _status!.configured ? c.success : c.warning,
                    size: 6,
                  ),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      _status!.mode == 'byok'
                          ? '${s.aiByokActive}${_status!.chatModel.isNotEmpty ? " · ${_status!.chatModel}" : ""}'
                          : (_status!.chatModel.isNotEmpty
                              ? _status!.chatModel
                              : s.aiAssistantTitle),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ),
                ] else
                  Expanded(
                    child: Text(
                      s.aiPrivacyActive,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ),
                BryfoButton(
                  onPressed: _classifying ? null : _classifyInbox,
                  loading: _classifying,
                  label: s.isZh ? '分类收件箱' : 'Classify Inbox',
                  icon: Icons.label_outline_rounded,
                  variant: BryfoButtonVariant.ghost,
                  compact: true,
                ),
              ],
            ),
          ),

          if (_classifyStatus != null || (clsStats?.running == true))
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
              color: c.surfaceSecondary,
              child: Row(
                children: [
                  if (_classifying || clsStats?.running == true) ...[
                    const SizedBox.square(
                      dimension: 12,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    ),
                    const SizedBox(width: 8),
                  ],
                  Expanded(
                    child: Text(
                      _classifyStatus ??
                          (s.isZh
                              ? '分类进度 ${clsStats!.done}/${clsStats.total}'
                              : 'Classifying ${clsStats!.done}/${clsStats.total}'),
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ),
                ],
              ),
            ),

          if (_errorMessage != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(10, 8, 10, 0),
              child: BryfoErrorBanner(
                message: _errorMessage!,
                onDismiss: () => setState(() => _errorMessage = null),
              ),
            ),

          // Contextual quick action chips
          if (widget.activeThreadId != null &&
              widget.activeThreadId!.isNotEmpty)
            Padding(
              padding: const EdgeInsets.fromLTRB(10, 8, 10, 4),
              child: Wrap(
                spacing: 6,
                runSpacing: 6,
                children: [
                  _QuickChip(
                    icon: Icons.summarize_outlined,
                    label: s.aiSummarizeThread,
                    onTap: _streaming ? null : _summarizeActiveThread,
                  ),
                  _QuickChip(
                    icon: Icons.checklist_rounded,
                    label: s.isZh ? '提取待办' : 'Extract action items',
                    onTap: _streaming
                        ? null
                        : () => _sendMessage(
                              s.isZh
                                  ? '请提取这封邮件往来中的所有待办事项、截止日期与负责人。'
                                  : 'Extract all action items, owners, and due dates from this thread.',
                            ),
                  ),
                  _QuickChip(
                    icon: Icons.reply_rounded,
                    label: s.isZh ? '起草回复' : 'Draft a reply',
                    onTap: _streaming
                        ? null
                        : () {
                            final prompt = s.isZh
                                ? '请为当前会话起草一封简洁专业的回复。'
                                : 'Draft a concise, professional reply to this thread.';
                            if (widget.onDraftReply != null) {
                              widget.onDraftReply!(prompt);
                            } else {
                              unawaited(_sendMessage(prompt));
                            }
                          },
                  ),
                ],
              ),
            ),

          // Message List
          Expanded(
            child: _loading || _loadingMessages
                ? Center(
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: c.accent,
                    ),
                  )
                : (_messages.isEmpty && !_streaming)
                    ? BryfoEmptyState(
                        icon: Icons.auto_awesome_outlined,
                        title: s.aiAssistantTitle,
                        subtitle: s.aiAskAnything,
                      )
                    : ListView.builder(
                        controller: _scrollController,
                        padding: const EdgeInsets.all(10),
                        itemCount: _messages.length + (_streaming ? 1 : 0),
                        itemBuilder: (context, index) {
                          if (index == _messages.length && _streaming) {
                            return _AssistantBubble(
                              content: _streamingBuffer,
                              streaming: true,
                            );
                          }
                          final msg = _messages[index];
                          if (msg.role == 'user') {
                            return _UserBubble(content: msg.content);
                          }
                          return _AssistantBubble(
                            content: msg.content,
                            streaming: false,
                          );
                        },
                      ),
          ),

          // Compact input composer
          Container(
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: c.surfaceSecondary,
              border: Border(top: BorderSide(color: c.separator, width: 1)),
            ),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.end,
              children: [
                Expanded(
                  child: Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 10,
                      vertical: 6,
                    ),
                    decoration: BoxDecoration(
                      color: c.fieldBackground,
                      borderRadius: BorderRadius.circular(c.buttonRadius),
                      border: Border.all(
                        color: c.fieldBorder,
                        width: c.borderWidth,
                      ),
                    ),
                    child: TextField(
                      controller: _inputController,
                      focusNode: _inputFocus,
                      minLines: 1,
                      maxLines: 5,
                      textInputAction: TextInputAction.newline,
                      style: TextStyle(fontSize: 13, color: c.foreground),
                      decoration: InputDecoration(
                        isDense: true,
                        filled: false,
                        border: InputBorder.none,
                        enabledBorder: InputBorder.none,
                        focusedBorder: InputBorder.none,
                        contentPadding: EdgeInsets.zero,
                        hintText: s.aiInputPlaceholder,
                        hintStyle: TextStyle(fontSize: 12.5, color: c.muted),
                      ),
                      onSubmitted: (val) {
                        if (!_streaming && val.trim().isNotEmpty) {
                          unawaited(_sendMessage(val.trim()));
                        }
                      },
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                if (_streaming)
                  BryfoButton(
                    onPressed: _stopStreaming,
                    label: s.isZh ? '停止' : 'Stop',
                    icon: Icons.stop_circle_outlined,
                    variant: BryfoButtonVariant.danger,
                    compact: true,
                  )
                else
                  BryfoButton(
                    onPressed: () {
                      final text = _inputController.text.trim();
                      if (text.isNotEmpty) unawaited(_sendMessage(text));
                    },
                    label: s.send,
                    icon: Icons.arrow_upward_rounded,
                    variant: BryfoButtonVariant.primary,
                    compact: true,
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _QuickChip extends StatelessWidget {
  const _QuickChip({
    required this.icon,
    required this.label,
    this.onTap,
  });

  final IconData icon;
  final String label;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Material(
      color: c.surfaceSecondary,
      borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 8),
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 8),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 5),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 8),
            border: Border.fromBorderSide(c.secondaryBorder()),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(icon, size: 13, color: c.accentSoftForeground),
              const SizedBox(width: 5),
              Text(
                label,
                style: TextStyle(
                  fontSize: 11.5,
                  fontWeight: FontWeight.w500,
                  color: c.foreground,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _UserBubble extends StatelessWidget {
  const _UserBubble({required this.content});

  final String content;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Align(
      alignment: Alignment.centerRight,
      child: Container(
        margin: const EdgeInsets.only(left: 28, bottom: 10),
        padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 8),
        decoration: BoxDecoration(
          color: c.accentSoft,
          borderRadius: BorderRadius.circular(c.radius),
          border: Border.all(
            color: c.accent.withValues(alpha: 0.28),
            width: 1.0,
          ),
        ),
        child: SelectableText(
          content,
          style: TextStyle(
            fontSize: 12.5,
            height: 1.45,
            color: c.foreground,
          ),
        ),
      ),
    );
  }
}

class _AssistantBubble extends StatelessWidget {
  const _AssistantBubble({required this.content, required this.streaming});

  final String content;
  final bool streaming;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Align(
      alignment: Alignment.centerLeft,
      child: Container(
        margin: const EdgeInsets.only(right: 14, bottom: 10),
        padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 9),
        decoration: BoxDecoration(
          color: c.surfaceSecondary,
          borderRadius: BorderRadius.circular(c.radius),
          border: Border.fromBorderSide(c.secondaryBorder()),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            if (content.isNotEmpty)
              MarkdownContent(content: content, compact: true),
            if (streaming) ...[
              if (content.isNotEmpty) const SizedBox(height: 4),
              const _BlinkingCursor(),
            ],
          ],
        ),
      ),
    );
  }
}

class _BlinkingCursor extends StatefulWidget {
  const _BlinkingCursor();

  @override
  State<_BlinkingCursor> createState() => _BlinkingCursorState();
}

class _BlinkingCursorState extends State<_BlinkingCursor>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller;

  @override
  void initState() {
    super.initState();
    _controller = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 700),
    )..repeat(reverse: true);
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return FadeTransition(
      opacity: _controller,
      child: Container(
        width: 7,
        height: 13,
        color: c.accent,
      ),
    );
  }
}
