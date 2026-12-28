import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// AI Briefs (Morning / Evening digests) view.
class DigestsView extends ConsumerStatefulWidget {
  const DigestsView({
    super.key,
    this.apiClient,
    this.onOpenThread,
    this.autoLoad = true,
  });

  final BryfoApiClient? apiClient;
  final ValueChanged<String>? onOpenThread;
  final bool autoLoad;

  @override
  ConsumerState<DigestsView> createState() => _DigestsViewState();
}

class _DigestsViewState extends ConsumerState<DigestsView> {
  List<AIDigest> _digests = const [];
  final Set<String> _archivingIds = <String>{};
  bool _loading = false;
  bool _generating = false;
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
      final res = await api.listDigests();
      if (!mounted) return;
      setState(() => _digests = res.digests);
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

  Future<void> _generateNow() async {
    final api = _api;
    if (api == null || _generating) return;
    final s = AppStrings.maybeOf(context);
    setState(() {
      _generating = true;
      _errorMessage = null;
    });
    try {
      final digest = await api.generateDigest();
      if (!mounted) return;
      setState(() {
        _digests = <AIDigest>[
          digest,
          ..._digests.where((d) => d.id != digest.id),
        ];
      });
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _generating = false);
    }
  }

  Future<void> _archiveLowPriority(AIDigest digest) async {
    final api = _api;
    if (api == null || _archivingIds.contains(digest.id)) return;
    final s = AppStrings.maybeOf(context);
    final messenger = ScaffoldMessenger.maybeOf(context);

    setState(() {
      _archivingIds.add(digest.id);
      _errorMessage = null;
    });
    try {
      final count = await api.archiveDigestLowPriority(digest.id);
      if (!mounted) return;
      messenger?.showSnackBar(
        SnackBar(
          behavior: SnackBarBehavior.floating,
          content: Text(
            s.isZh
                ? '已归档 $count 封低优先级邮件'
                : 'Archived $count low-priority threads',
          ),
        ),
      );
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _archivingIds.remove(digest.id));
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
                Icon(Icons.auto_awesome_mosaic_outlined, size: 19, color: c.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    s.digestsTitle,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 15,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                ),
                BryfoButton(
                  onPressed: _generating ? null : _generateNow,
                  loading: _generating,
                  icon: Icons.auto_awesome_rounded,
                  label: s.digestsGenerate,
                  variant: BryfoButtonVariant.primary,
                  compact: true,
                ),
              ],
            ),
          ),

          if (_errorMessage != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
              child: BryfoErrorBanner(
                message: _errorMessage!,
                onRetry: _load,
                retryLabel: s.retry,
                onDismiss: () => setState(() => _errorMessage = null),
              ),
            ),

          Expanded(
            child: _loading && _digests.isEmpty
                ? Center(
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: c.accent,
                    ),
                  )
                : _digests.isEmpty
                    ? BryfoEmptyState(
                        icon: Icons.auto_awesome_outlined,
                        title: s.digestsEmpty,
                        action: BryfoButton(
                          onPressed: _generating ? null : _generateNow,
                          loading: _generating,
                          label: s.digestsGenerate,
                          variant: BryfoButtonVariant.primary,
                        ),
                      )
                    : ListView.separated(
                        padding: const EdgeInsets.all(16),
                        itemCount: _digests.length,
                        separatorBuilder: (_, _) => const SizedBox(height: 14),
                        itemBuilder: (context, index) {
                          final digest = _digests[index];
                          return _DigestCard(
                            digest: digest,
                            archiving: _archivingIds.contains(digest.id),
                            onArchiveLowPriority: () =>
                                _archiveLowPriority(digest),
                            onOpenThread: widget.onOpenThread,
                          );
                        },
                      ),
          ),
        ],
      ),
    );
  }
}

class _DigestCard extends StatelessWidget {
  const _DigestCard({
    required this.digest,
    required this.archiving,
    required this.onArchiveLowPriority,
    this.onOpenThread,
  });

  final AIDigest digest;
  final bool archiving;
  final VoidCallback onArchiveLowPriority;
  final ValueChanged<String>? onOpenThread;

  String _formatDate(String raw) {
    final dt = DateTime.tryParse(raw)?.toLocal();
    if (dt == null) return raw;
    return DateFormat('yyyy-MM-dd HH:mm').format(dt);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final labelLower = digest.periodLabel.toLowerCase();
    final isMorning = labelLower.contains('morning') || labelLower.contains('早');
    final periodText = digest.periodLabel.isNotEmpty
        ? digest.periodLabel
        : (isMorning
            ? (s.isZh ? '晨报' : 'Morning')
            : (s.isZh ? '晚报' : 'Evening'));

    final needsAction =
        digest.highlights.where((h) => h.actionNeeded).toList();
    final updates =
        digest.highlights.where((h) => !h.actionNeeded).toList();

    return BryfoSurfaceCard(
      padding: const EdgeInsets.all(16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              BryfoTagPill(
                label: periodText,
                tone: isMorning ? c.accent : c.muted,
                leading: Icon(
                  isMorning ? Icons.wb_sunny_outlined : Icons.nights_stay_outlined,
                  size: 12,
                  color: c.muted,
                ),
              ),
              const SizedBox(width: 8),
              Text(
                _formatDate(digest.createdAt),
                style: BryfoTypography.metaCaption(c),
              ),
              const Spacer(),
              Text(
                s.isZh
                    ? '${digest.threadCount} 个会话'
                    : '${digest.threadCount} threads',
                style: BryfoTypography.metaCaption(c),
              ),
            ],
          ),
          if (digest.summaryMarkdown.trim().isNotEmpty) ...[
            const SizedBox(height: 12),
            MarkdownContent(content: digest.summaryMarkdown, compact: true),
          ],
          if (needsAction.isNotEmpty) ...[
            const SizedBox(height: 14),
            Text(
              s.isZh ? '需要处理' : 'Needs Action',
              style: TextStyle(
                fontSize: 12,
                fontWeight: FontWeight.w600,
                color: c.warningSoftForeground,
              ),
            ),
            const SizedBox(height: 6),
            for (final h in needsAction)
              _HighlightRow(
                highlight: h,
                needsAction: true,
                onTap: onOpenThread != null
                    ? () => onOpenThread!(h.threadId)
                    : null,
              ),
          ],
          if (updates.isNotEmpty) ...[
            const SizedBox(height: 12),
            Text(
              s.isZh ? '动态与阅读' : 'Updates & Reads',
              style: TextStyle(
                fontSize: 12,
                fontWeight: FontWeight.w600,
                color: c.muted,
              ),
            ),
            const SizedBox(height: 6),
            for (final h in updates)
              _HighlightRow(
                highlight: h,
                needsAction: false,
                onTap: onOpenThread != null
                    ? () => onOpenThread!(h.threadId)
                    : null,
              ),
          ],
          if (updates.isNotEmpty) ...[
            const SizedBox(height: 12),
            Divider(height: 1, color: c.separator),
            const SizedBox(height: 8),
            Align(
              alignment: Alignment.centerRight,
              child: BryfoButton(
                onPressed: archiving ? null : onArchiveLowPriority,
                loading: archiving,
                icon: Icons.archive_outlined,
                label: s.isZh
                    ? '一键归档低优先级阅读'
                    : 'Archive Low-Priority Reads',
                variant: BryfoButtonVariant.secondary,
                compact: true,
              ),
            ),
          ],
        ],
      ),
    );
  }
}

class _HighlightRow extends StatelessWidget {
  const _HighlightRow({
    required this.highlight,
    required this.needsAction,
    this.onTap,
  });

  final AIDigestHighlight highlight;
  final bool needsAction;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Padding(
      padding: const EdgeInsets.only(bottom: 6),
      child: Material(
        color: c.surfaceSecondary,
        borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 8),
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 8),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
            decoration: BoxDecoration(
              borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 8),
              border: Border.fromBorderSide(c.secondaryBorder()),
            ),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Padding(
                  padding: const EdgeInsets.only(top: 5),
                  child: BryfoStatusDot(
                    color: needsAction ? c.warning : c.muted,
                    size: 6,
                  ),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        highlight.subject,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 13,
                          fontWeight: FontWeight.w600,
                          color: c.foreground,
                        ),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        highlight.oneLiner.isNotEmpty
                            ? highlight.oneLiner
                            : highlight.fromName,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(fontSize: 12, color: c.muted),
                      ),
                    ],
                  ),
                ),
                if (onTap != null)
                  Icon(
                    Icons.chevron_right_rounded,
                    size: 16,
                    color: c.muted,
                  ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
