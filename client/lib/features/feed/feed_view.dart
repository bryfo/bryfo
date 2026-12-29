import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_widget_from_html_core/flutter_widget_from_html_core.dart';
import 'package:intl/intl.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

Color _parseAccountColor(String hex, Color fallback) {
  final cleaned = hex.trim().replaceFirst('#', '');
  if (cleaned.length == 6) {
    final val = int.tryParse('FF$cleaned', radix: 16);
    if (val != null) return Color(val);
  }
  return fallback;
}

bool _isSafeFeedUrl(String? raw) {
  if (raw == null) return false;
  final uri = Uri.tryParse(raw.trim());
  if (uri == null) return false;
  final scheme = uri.scheme.toLowerCase();
  return scheme == 'http' || scheme == 'https' || scheme == 'mailto';
}

/// Magazine-style newsletter reading stream (`GET /api/v1/feed`).
class FeedView extends ConsumerStatefulWidget {
  const FeedView({
    super.key,
    this.scope,
    this.apiClient,
    this.onOpenThread,
    this.autoLoad = true,
  });

  final String? scope;
  final BryfoApiClient? apiClient;
  final ValueChanged<String>? onOpenThread;
  final bool autoLoad;

  @override
  ConsumerState<FeedView> createState() => _FeedViewState();
}

class _FeedViewState extends ConsumerState<FeedView> {
  static const int _pageSize = 20;

  final ScrollController _scrollController = ScrollController();
  final List<FeedItem> _items = <FeedItem>[];
  final Set<String> _busyThreadIds = <String>{};

  bool _unreadOnly = false;
  bool _loading = false;
  bool _loadingMore = false;
  bool _hasMore = false;
  String? _errorMessage;

  BryfoApiClient? get _api => widget.apiClient ?? ref.read(apiClientProvider);

  @override
  void initState() {
    super.initState();
    _scrollController.addListener(_onScroll);
    if (widget.autoLoad) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) unawaited(_load(reset: true));
      });
    }
  }

  @override
  void didUpdateWidget(covariant FeedView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.scope != widget.scope && widget.autoLoad) {
      unawaited(_load(reset: true));
    }
  }

  @override
  void dispose() {
    _scrollController.removeListener(_onScroll);
    _scrollController.dispose();
    super.dispose();
  }

  void _onScroll() {
    if (!_hasMore || _loading || _loadingMore) return;
    if (!_scrollController.hasClients) return;
    final pos = _scrollController.position;
    if (pos.pixels >= pos.maxScrollExtent - 280) {
      unawaited(_load(reset: false));
    }
  }

  Future<void> _load({required bool reset}) async {
    final api = _api;
    if (api == null) return;
    if (reset) {
      setState(() {
        _loading = true;
        _errorMessage = null;
      });
    } else {
      setState(() => _loadingMore = true);
    }

    try {
      final offset = reset ? 0 : _items.length;
      final page = await api.listFeed(
        scope: widget.scope,
        unreadOnly: _unreadOnly,
        limit: _pageSize,
        offset: offset,
      );
      if (!mounted) return;
      setState(() {
        if (reset) _items.clear();
        _items.addAll(page.items);
        _hasMore = page.hasMore;
      });
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      final s = AppStrings.maybeOf(context);
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) {
        setState(() {
          _loading = false;
          _loadingMore = false;
        });
      }
    }
  }

  Future<void> _toggleRead(FeedItem item) async {
    final api = _api;
    if (api == null || _busyThreadIds.contains(item.threadId)) return;
    final s = AppStrings.maybeOf(context);
    final nextRead = !item.isRead;

    setState(() => _busyThreadIds.add(item.threadId));
    try {
      await api.batchUpdateThreads(
        threadIds: <String>[item.threadId],
        action: nextRead ? 'mark_read' : 'mark_unread',
      );
      if (!mounted) return;
      setState(() {
        final idx = _items.indexWhere((e) => e.threadId == item.threadId);
        if (idx >= 0) {
          if (_unreadOnly && nextRead) {
            _items.removeAt(idx);
          } else {
            _items[idx] = _items[idx].copyWith(isRead: nextRead);
          }
        }
      });
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _busyThreadIds.remove(item.threadId));
    }
  }

  Future<void> _archive(FeedItem item) async {
    final api = _api;
    if (api == null || _busyThreadIds.contains(item.threadId)) return;
    final s = AppStrings.maybeOf(context);

    setState(() => _busyThreadIds.add(item.threadId));
    try {
      await api.batchUpdateThreads(
        threadIds: <String>[item.threadId],
        action: 'archive',
      );
      if (!mounted) return;
      final removedIndex = _items.indexWhere((e) => e.threadId == item.threadId);
      setState(() => _items.removeWhere((e) => e.threadId == item.threadId));
      showBryfoUndoBanner(
        context,
        message: s.threadArchivedUndo,
        onUndo: () {
          if (mounted && !_items.any((e) => e.threadId == item.threadId)) {
            setState(() {
              final insertAt = removedIndex >= 0 && removedIndex <= _items.length
                  ? removedIndex
                  : 0;
              _items.insert(insertAt, item);
            });
          }
          unawaited(() async {
            try {
              await api.batchUpdateThreads(
                threadIds: <String>[item.threadId],
                action: 'inbox',
              );
            } catch (_) {
              // Re-sync below on failure.
            } finally {
              if (mounted) {
                unawaited(_load(reset: true));
              }
            }
          }());
        },
      );
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _busyThreadIds.remove(item.threadId));
    }
  }

  Future<void> _unsubscribe(FeedItem item) async {
    final api = _api;
    if (api == null || _busyThreadIds.contains(item.threadId)) return;
    final s = AppStrings.maybeOf(context);
    final messenger = ScaffoldMessenger.maybeOf(context);

    setState(() => _busyThreadIds.add(item.threadId));
    try {
      final res = await api.unsubscribeThread(item.threadId);
      if (!mounted) return;
      if (res.executed) {
        messenger?.showSnackBar(
          SnackBar(
            behavior: SnackBarBehavior.floating,
            content: Text(s.unsubscribed),
          ),
        );
      } else if (res.url != null && _isSafeFeedUrl(res.url)) {
        await launchUrl(
          Uri.parse(res.url!),
          mode: LaunchMode.externalApplication,
        );
      } else {
        messenger?.showSnackBar(
          SnackBar(
            behavior: SnackBarBehavior.floating,
            content: Text(
              res.message.isNotEmpty ? res.message : s.unsubscribed,
            ),
          ),
        );
      }
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _busyThreadIds.remove(item.threadId));
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);

    return Container(
      color: c.background,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Header
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
            decoration: BoxDecoration(
              color: c.surface,
              border: Border(bottom: BorderSide(color: c.separator, width: 1)),
            ),
            child: Row(
              children: [
                Icon(Icons.rss_feed_rounded, size: 19, color: c.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Row(
                    children: [
                      Flexible(
                        child: Text(
                          s.feedTitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 15,
                            fontWeight: FontWeight.w600,
                            color: c.foreground,
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Text(
                        '${_items.length}',
                        style: BryfoTypography.metaCaption(c),
                      ),
                    ],
                  ),
                ),
                FilterChip(
                  selected: _unreadOnly,
                  label: Text(
                    s.isZh ? '仅未读' : 'Unread only',
                    style: const TextStyle(fontSize: 12),
                  ),
                  selectedColor: c.activePillBg,
                  backgroundColor: c.surfaceSecondary,
                  checkmarkColor: c.accentSoftForeground,
                  side: BorderSide(
                    color: _unreadOnly ? c.activePillBorder : c.border,
                    width: 1,
                  ),
                  visualDensity: VisualDensity.compact,
                  onSelected: (val) {
                    setState(() => _unreadOnly = val);
                    unawaited(_load(reset: true));
                  },
                ),
                const SizedBox(width: 6),
                IconButton(
                  tooltip: s.refresh,
                  onPressed: _loading ? null : () => _load(reset: true),
                  icon: Icon(Icons.refresh_rounded, size: 18, color: c.muted),
                  visualDensity: VisualDensity.compact,
                ),
              ],
            ),
          ),

          if (_errorMessage != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
              child: BryfoErrorBanner(
                message: _errorMessage!,
                onRetry: () => _load(reset: true),
                retryLabel: s.retry,
                onDismiss: () => setState(() => _errorMessage = null),
              ),
            ),

          // Body
          Expanded(
            child: _loading && _items.isEmpty
                ? Center(
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: c.accent,
                    ),
                  )
                : _items.isEmpty
                    ? BryfoEmptyState(
                        icon: Icons.rss_feed_rounded,
                        title: s.feedEmpty,
                      )
                    : ListView.separated(
                        controller: _scrollController,
                        padding: const EdgeInsets.all(16),
                        itemCount: _items.length + (_loadingMore ? 1 : 0),
                        separatorBuilder: (_, _) => const SizedBox(height: 14),
                        itemBuilder: (context, index) {
                          if (index >= _items.length) {
                            return const Padding(
                              padding: EdgeInsets.symmetric(vertical: 16),
                              child: Center(
                                child: CircularProgressIndicator(strokeWidth: 2),
                              ),
                            );
                          }
                          final item = _items[index];
                          return _FeedMagazineCard(
                            item: item,
                            busy: _busyThreadIds.contains(item.threadId),
                            onToggleRead: () => _toggleRead(item),
                            onArchive: () => _archive(item),
                            onUnsubscribe: item.listUnsubscribeUrl.isNotEmpty
                                ? () => _unsubscribe(item)
                                : null,
                            onOpenThread: widget.onOpenThread != null
                                ? () => widget.onOpenThread!(item.threadId)
                                : null,
                          );
                        },
                      ),
          ),
        ],
      ),
    );
  }
}

class _FeedMagazineCard extends StatelessWidget {
  const _FeedMagazineCard({
    required this.item,
    required this.busy,
    required this.onToggleRead,
    required this.onArchive,
    this.onUnsubscribe,
    this.onOpenThread,
  });

  final FeedItem item;
  final bool busy;
  final VoidCallback onToggleRead;
  final VoidCallback onArchive;
  final VoidCallback? onUnsubscribe;
  final VoidCallback? onOpenThread;

  String _formatDate(String raw) {
    final dt = DateTime.tryParse(raw)?.toLocal();
    if (dt == null) return raw;
    return DateFormat('MM-dd HH:mm').format(dt);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final localPart = item.accountEmail.contains('@')
        ? item.accountEmail.split('@').first
        : item.accountEmail;
    final accountColor = _parseAccountColor(item.accountColor, c.accent);
    final previewHtml = item.bodyHtml.trim().isNotEmpty
        ? item.bodyHtml
        : (item.bodyText.trim().isNotEmpty
            ? '<p>${item.bodyText.replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('\n', '<br>')}</p>'
            : '<p>${item.snippet}</p>');

    return BryfoSurfaceCard(
      padding: const EdgeInsets.all(16),
      borderColor: !item.isRead ? c.accent.withValues(alpha: 0.45) : null,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // Sender & account row (6px dot + localpart per `DESIGN.md`)
          Row(
            children: [
              SenderAvatar(
                name: item.fromName,
                email: item.fromEmail,
                size: 34,
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      item.fromName.isNotEmpty ? item.fromName : item.fromEmail,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 13,
                        fontWeight: FontWeight.w600,
                        color: c.foreground,
                      ),
                    ),
                    Text(
                      item.fromEmail,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              Column(
                crossAxisAlignment: CrossAxisAlignment.end,
                children: [
                  Text(
                    _formatDate(item.sentAt),
                    style: BryfoTypography.metaCaption(c),
                  ),
                  if (localPart.isNotEmpty)
                    Tooltip(
                      message: item.accountEmail,
                      child: Padding(
                        padding: const EdgeInsets.only(top: 2),
                        child: Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            BryfoStatusDot(color: accountColor, size: 6),
                            const SizedBox(width: 4),
                            Text(
                              localPart,
                              style: BryfoTypography.metaCaption(c),
                            ),
                          ],
                        ),
                      ),
                    ),
                ],
              ),
            ],
          ),
          const SizedBox(height: 12),

          // Subject
          Text(
            item.subject.isNotEmpty
                ? item.subject
                : (s.isZh ? '(无主题)' : '(No subject)'),
            style: TextStyle(
              fontSize: 16,
              height: 1.35,
              fontWeight: item.isRead ? FontWeight.w500 : FontWeight.w700,
              color: c.foreground,
            ),
          ),
          const SizedBox(height: 10),

          // Clean HTML body preview synced to active skin light/dark
          ConstrainedBox(
            constraints: const BoxConstraints(maxHeight: 280),
            child: ClipRect(
              child: SingleChildScrollView(
                physics: const NeverScrollableScrollPhysics(),
                child: HtmlWidget(
                  previewHtml,
                  textStyle: TextStyle(
                    fontSize: 13.5,
                    height: 1.55,
                    color: c.foreground,
                  ),
                  customStylesBuilder: (el) {
                    final tag = el.localName;
                    if (tag == 'a') {
                      return <String, String>{
                        'color':
                            '#${c.accentSoftForeground.toARGB32().toRadixString(16).substring(2)}',
                      };
                    }
                    if (tag == 'body' || tag == 'html' || tag == 'div') {
                      return <String, String>{'background-color': 'transparent'};
                    }
                    return null;
                  },
                  onTapUrl: (url) async {
                    if (!_isSafeFeedUrl(url)) return false;
                    final uri = Uri.tryParse(url);
                    if (uri != null) {
                      await launchUrl(
                        uri,
                        mode: LaunchMode.externalApplication,
                      );
                    }
                    return true;
                  },
                ),
              ),
            ),
          ),

          const SizedBox(height: 12),
          Divider(height: 1, color: c.separator),
          const SizedBox(height: 8),

          // Inline Action Row
          Wrap(
            spacing: 6,
            runSpacing: 6,
            alignment: WrapAlignment.spaceBetween,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  BryfoButton(
                    onPressed: busy ? null : onToggleRead,
                    label: item.isRead ? s.markUnread : s.markRead,
                    icon: item.isRead
                        ? Icons.mark_email_unread_outlined
                        : Icons.mark_email_read_outlined,
                    variant: BryfoButtonVariant.ghost,
                    compact: true,
                  ),
                  BryfoButton(
                    onPressed: busy ? null : onArchive,
                    label: s.archive,
                    icon: Icons.archive_outlined,
                    variant: BryfoButtonVariant.ghost,
                    compact: true,
                  ),
                  if (onUnsubscribe != null)
                    BryfoButton(
                      onPressed: busy ? null : onUnsubscribe,
                      label: item.listUnsubscribePost
                          ? (s.isZh ? '一键退订' : 'One-click Unsubscribe')
                          : s.unsubscribe,
                      icon: Icons.unsubscribe_outlined,
                      variant: BryfoButtonVariant.ghost,
                      compact: true,
                    ),
                ],
              ),
              if (onOpenThread != null)
                BryfoButton(
                  onPressed: onOpenThread,
                  label: s.isZh ? '打开完整会话' : 'Open thread',
                  icon: Icons.open_in_new_rounded,
                  variant: BryfoButtonVariant.secondary,
                  compact: true,
                ),
            ],
          ),
        ],
      ),
    );
  }
}
