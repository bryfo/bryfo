import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// Maximum senders allowed in a single bulk unsubscribe request (backend limit).
const int maxBulkUnsubscribeCount = 20;

/// Opens [SubscriptionsDialog] for auditing mailing lists and bulk unsubscribe.
Future<void> showSubscriptionsDialog(
  BuildContext context, {
  BryfoApiClient? apiClient,
  ValueChanged<String>? onOpenThread,
}) {
  return showDialog<void>(
    context: context,
    builder: (dialogCtx) => Dialog(
      backgroundColor: Colors.transparent,
      insetPadding: const EdgeInsets.all(20),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 680, maxHeight: 680),
        child: SubscriptionsDialog(
          apiClient: apiClient,
          onOpenThread: onOpenThread,
          onClose: () => Navigator.of(dialogCtx).pop(),
        ),
      ),
    ),
  );
}

/// Subscription audit & bulk RFC 8058 unsubscribe dialog (capped at 20 senders).
class SubscriptionsDialog extends ConsumerStatefulWidget {
  const SubscriptionsDialog({
    super.key,
    this.apiClient,
    this.onOpenThread,
    this.onClose,
    this.autoLoad = true,
  });

  final BryfoApiClient? apiClient;
  final ValueChanged<String>? onOpenThread;
  final VoidCallback? onClose;
  final bool autoLoad;

  @override
  ConsumerState<SubscriptionsDialog> createState() =>
      _SubscriptionsDialogState();
}

class _SubscriptionsDialogState extends ConsumerState<SubscriptionsDialog> {
  List<SubscriptionSender> _senders = const [];
  final Set<String> _selectedEmails = <String>{};
  bool _archiveExisting = true;
  bool _loading = false;
  bool _running = false;
  BulkUnsubscribeResult? _result;
  String? _errorMessage;

  BryfoApiClient? get _api => widget.apiClient ?? ref.read(apiClientProvider);

  @override
  void initState() {
    super.initState();
    if (widget.autoLoad) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) unawaited(_load());
      });
    }
  }

  Future<void> _load() async {
    final api = _api;
    if (api == null) return;
    setState(() {
      _loading = true;
      _errorMessage = null;
    });
    try {
      final list = List<SubscriptionSender>.from(await api.listSubscriptions());
      list.sort((a, b) => b.totalMessages.compareTo(a.totalMessages));
      if (!mounted) return;
      setState(() => _senders = list);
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

  void _toggleSelection(String email, bool selected) {
    setState(() {
      if (selected) {
        if (_selectedEmails.length >= maxBulkUnsubscribeCount) return;
        _selectedEmails.add(email);
      } else {
        _selectedEmails.remove(email);
      }
    });
  }

  Future<void> _executeBulkUnsubscribe() async {
    final api = _api;
    if (api == null || _selectedEmails.isEmpty || _running) return;
    final s = AppStrings.maybeOf(context);
    setState(() {
      _running = true;
      _errorMessage = null;
    });
    try {
      final res = await api.bulkUnsubscribe(
        senderEmails: _selectedEmails.take(maxBulkUnsubscribeCount).toList(),
        archiveExisting: _archiveExisting,
      );
      if (!mounted) return;
      setState(() {
        _result = res;
        _selectedEmails.clear();
      });
      await _load();
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _running = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final atCap = _selectedEmails.length >= maxBulkUnsubscribeCount;

    return Container(
      decoration: BoxDecoration(
        color: c.surface,
        borderRadius: BorderRadius.circular(c.cardRadius),
        border: Border.all(color: c.border, width: c.borderWidth),
        boxShadow: c.overlayShadows,
      ),
      clipBehavior: Clip.antiAlias,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Header
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 11),
            decoration: BoxDecoration(
              color: c.surfaceSecondary,
              border: Border(bottom: BorderSide(color: c.separator, width: 1)),
            ),
            child: Row(
              children: [
                Icon(Icons.subscriptions_outlined, size: 19, color: c.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    s.subscriptionsTitle,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 14,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                ),
                Text(
                  '${_selectedEmails.length} / $maxBulkUnsubscribeCount',
                  style: BryfoTypography.metaCaption(
                    c,
                    color: atCap ? c.warningSoftForeground : c.muted,
                  ),
                ),
                const SizedBox(width: 8),
                IconButton(
                  tooltip: s.refresh,
                  onPressed: _loading ? null : _load,
                  icon: Icon(Icons.refresh_rounded, size: 18, color: c.muted),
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

          if (_errorMessage != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(14, 10, 14, 0),
              child: BryfoErrorBanner(
                message: _errorMessage!,
                onRetry: _load,
                retryLabel: s.retry,
              ),
            ),

          if (_result != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(14, 10, 14, 0),
              child: _ResultReportCard(result: _result!),
            ),

          if (atCap)
            Padding(
              padding: const EdgeInsets.fromLTRB(14, 8, 14, 0),
              child: Text(
                s.isZh
                    ? '单次批量退订上限为 $maxBulkUnsubscribeCount 个发件人。'
                    : 'Maximum $maxBulkUnsubscribeCount senders per bulk unsubscribe batch.',
                style: BryfoTypography.metaCaption(
                  c,
                  color: c.warningSoftForeground,
                ),
              ),
            ),

          // Senders List
          Expanded(
            child: _loading && _senders.isEmpty
                ? const Center(
                    child: CircularProgressIndicator(strokeWidth: 2),
                  )
                : _senders.isEmpty
                    ? BryfoEmptyState(
                        icon: Icons.mark_email_read_outlined,
                        title: s.subscriptionsEmpty,
                      )
                    : ListView.separated(
                        padding: const EdgeInsets.all(14),
                        itemCount: _senders.length,
                        separatorBuilder: (_, _) => const SizedBox(height: 8),
                        itemBuilder: (context, index) {
                          final sender = _senders[index];
                          final selected =
                              _selectedEmails.contains(sender.senderEmail);
                          final disabled = sender.alreadyUnsubscribed ||
                              (!selected && atCap);
                          final unreadPct = sender.totalMessages > 0
                              ? ((sender.unreadMessages /
                                          sender.totalMessages) *
                                      100)
                                  .round()
                              : 0;

                          return BryfoSurfaceCard(
                            secondary: true,
                            padding: const EdgeInsets.symmetric(
                              horizontal: 10,
                              vertical: 8,
                            ),
                            child: Row(
                              children: [
                                Checkbox(
                                  value: selected,
                                  onChanged: disabled
                                      ? null
                                      : (val) => _toggleSelection(
                                            sender.senderEmail,
                                            val ?? false,
                                          ),
                                ),
                                SenderAvatar(
                                  name: sender.senderName,
                                  email: sender.senderEmail,
                                  size: 32,
                                ),
                                const SizedBox(width: 10),
                                Expanded(
                                  child: Column(
                                    crossAxisAlignment:
                                        CrossAxisAlignment.start,
                                    children: [
                                      Text(
                                        sender.senderName.isNotEmpty
                                            ? sender.senderName
                                            : sender.senderEmail,
                                        maxLines: 1,
                                        overflow: TextOverflow.ellipsis,
                                        style: TextStyle(
                                          fontSize: 13,
                                          fontWeight: FontWeight.w600,
                                          color: sender.alreadyUnsubscribed
                                              ? c.muted
                                              : c.foreground,
                                        ),
                                      ),
                                      Text(
                                        sender.senderEmail,
                                        maxLines: 1,
                                        overflow: TextOverflow.ellipsis,
                                        style: BryfoTypography.metaCaption(c),
                                      ),
                                      const SizedBox(height: 4),
                                      Wrap(
                                        spacing: 6,
                                        runSpacing: 4,
                                        children: [
                                          BryfoTagPill(
                                            label: s.isZh
                                                ? '${sender.totalMessages} 封'
                                                : '${sender.totalMessages} msgs',
                                          ),
                                          BryfoTagPill(
                                            label: s.isZh
                                                ? '未读 $unreadPct%'
                                                : '$unreadPct% unread',
                                          ),
                                          if (sender.supportsOneClick)
                                            BryfoTagPill(
                                              label: 'RFC 8058',
                                              tone: c.success,
                                            ),
                                          if (sender.alreadyUnsubscribed)
                                            BryfoTagPill(
                                              label: s.unsubscribed,
                                            ),
                                        ],
                                      ),
                                    ],
                                  ),
                                ),
                                if (widget.onOpenThread != null &&
                                    sender.latestThreadId.isNotEmpty)
                                  IconButton(
                                    tooltip: s.isZh ? '查看最新邮件' : 'View latest',
                                    onPressed: () => widget
                                        .onOpenThread!(sender.latestThreadId),
                                    icon: Icon(
                                      Icons.open_in_new_rounded,
                                      size: 16,
                                      color: c.muted,
                                    ),
                                    visualDensity: VisualDensity.compact,
                                  ),
                              ],
                            ),
                          );
                        },
                      ),
          ),

          // Footer execution bar
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
            decoration: BoxDecoration(
              color: c.surfaceSecondary,
              border: Border(top: BorderSide(color: c.separator, width: 1)),
            ),
            child: Wrap(
              spacing: 10,
              runSpacing: 8,
              alignment: WrapAlignment.spaceBetween,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Checkbox(
                      value: _archiveExisting,
                      onChanged: (v) =>
                          setState(() => _archiveExisting = v ?? true),
                    ),
                    Flexible(
                      child: Text(
                        s.isZh
                            ? '同时归档收件箱中的已有邮件'
                            : 'Also archive existing inbox emails',
                        style: TextStyle(fontSize: 12.5, color: c.foreground),
                      ),
                    ),
                  ],
                ),
                BryfoButton(
                  onPressed: (_selectedEmails.isEmpty || _running)
                      ? null
                      : _executeBulkUnsubscribe,
                  loading: _running,
                  icon: Icons.unsubscribe_outlined,
                  label: s.isZh
                      ? '批量退订 (${_selectedEmails.length})'
                      : 'Bulk Unsubscribe (${_selectedEmails.length})',
                  variant: BryfoButtonVariant.danger,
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

class _ResultReportCard extends StatelessWidget {
  const _ResultReportCard({required this.result});

  final BulkUnsubscribeResult result;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.all(12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            s.isZh
                ? '退订完成：成功 ${result.unsubscribedCount} 个 · 归档 ${result.archivedThreads} 个会话 · 待手动 ${result.manualRequired.length} · 失败 ${result.failed.length}'
                : 'Done: ${result.unsubscribedCount} unsubscribed · ${result.archivedThreads} archived · ${result.manualRequired.length} manual · ${result.failed.length} failed',
            style: TextStyle(
              fontSize: 12.5,
              fontWeight: FontWeight.w600,
              color: c.foreground,
              fontFeatures: BryfoTypography.tabularNums,
            ),
          ),
          if (result.manualRequired.isNotEmpty) ...[
            const SizedBox(height: 6),
            for (final m in result.manualRequired)
              Padding(
                padding: const EdgeInsets.only(top: 3),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        '${m.senderEmail} (${m.method})',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: BryfoTypography.metaCaption(c),
                      ),
                    ),
                    if (m.target.startsWith('http://') ||
                        m.target.startsWith('https://') ||
                        m.target.startsWith('mailto:'))
                      BryfoButton(
                        onPressed: () {
                          final uri = Uri.tryParse(m.target);
                          if (uri != null) {
                            launchUrl(
                              uri,
                              mode: LaunchMode.externalApplication,
                            );
                          }
                        },
                        label: s.openInBrowser,
                        variant: BryfoButtonVariant.ghost,
                        compact: true,
                      ),
                  ],
                ),
              ),
          ],
          if (result.failed.isNotEmpty) ...[
            const SizedBox(height: 6),
            for (final f in result.failed)
              Text(
                '${f.senderEmail}: ${f.error}',
                style: BryfoTypography.metaCaption(
                  c,
                  color: c.dangerSoftForeground,
                ),
              ),
          ],
        ],
      ),
    );
  }
}
