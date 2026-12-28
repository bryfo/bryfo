import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// First-Time Sender Screener queue & decided rules view.
class ScreenerView extends ConsumerStatefulWidget {
  const ScreenerView({
    super.key,
    this.apiClient,
    this.onOpenSubscriptions,
    this.autoLoad = true,
  });

  final BryfoApiClient? apiClient;
  final VoidCallback? onOpenSubscriptions;
  final bool autoLoad;

  @override
  ConsumerState<ScreenerView> createState() => _ScreenerViewState();
}

class _ScreenerViewState extends ConsumerState<ScreenerView> {
  bool _enabled = false;
  List<ScreenerSender> _pending = const [];
  List<ScreenerRule> _rules = const [];
  int _selectedTab = 0; // 0 = Pending, 1 = Rules
  bool _loading = false;
  bool _updatingToggle = false;
  final Set<String> _busyKeys = <String>{};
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
      final summary = await api.getScreener();
      if (!mounted) return;
      setState(() {
        _enabled = summary.enabled;
        _pending = summary.pending;
        _rules = summary.rules;
      });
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

  Future<void> _toggleEnabled(bool value) async {
    final api = _api;
    if (api == null || _updatingToggle) return;
    final prev = _enabled;
    setState(() {
      _enabled = value;
      _updatingToggle = true;
      _errorMessage = null;
    });
    try {
      final updated = await api.updateScreenerSettings(enabled: value);
      if (!mounted) return;
      setState(() => _enabled = updated);
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      final s = AppStrings.maybeOf(context);
      setState(() {
        _enabled = prev;
        _errorMessage = s.translateErrorCode(e.code, e.message);
      });
    } finally {
      if (mounted) setState(() => _updatingToggle = false);
    }
  }

  Future<void> _decide({
    required ScreenerSender sender,
    required String matchTarget,
    required String decision,
  }) async {
    final api = _api;
    if (api == null || _busyKeys.contains(sender.senderEmail)) return;
    final s = AppStrings.maybeOf(context);
    setState(() {
      _busyKeys.add(sender.senderEmail);
      _errorMessage = null;
    });
    try {
      await api.decideScreenerSender(
        senderMatch: matchTarget,
        decision: decision,
      );
      if (!mounted) return;
      await _load();
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _busyKeys.remove(sender.senderEmail));
    }
  }

  Future<void> _deleteRule(ScreenerRule rule) async {
    final api = _api;
    if (api == null || _busyKeys.contains(rule.id)) return;
    final s = AppStrings.maybeOf(context);
    setState(() {
      _busyKeys.add(rule.id);
      _errorMessage = null;
    });
    try {
      await api.deleteScreenerSender(rule.id);
      if (!mounted) return;
      setState(() {
        _rules = _rules.where((r) => r.id != rule.id).toList();
      });
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _busyKeys.remove(rule.id));
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final allowedRules =
        _rules.where((r) => r.decision == 'allow').toList();
    final blockedRules =
        _rules.where((r) => r.decision != 'allow').toList();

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
                Icon(Icons.shield_outlined, size: 19, color: c.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    s.screenerTitle,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 15,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                ),
                if (widget.onOpenSubscriptions != null)
                  BryfoButton(
                    onPressed: widget.onOpenSubscriptions,
                    icon: Icons.mark_email_read_outlined,
                    label: s.subscriptionsTitle,
                    variant: BryfoButtonVariant.secondary,
                    compact: true,
                  ),
                const SizedBox(width: 6),
                IconButton(
                  tooltip: s.refresh,
                  onPressed: _loading ? null : _load,
                  icon: Icon(Icons.refresh_rounded, size: 18, color: c.muted),
                  visualDensity: VisualDensity.compact,
                ),
              ],
            ),
          ),

          Expanded(
            child: ListView(
              padding: const EdgeInsets.all(16),
              children: [
                if (_errorMessage != null) ...[
                  BryfoErrorBanner(
                    message: _errorMessage!,
                    onRetry: _load,
                    retryLabel: s.retry,
                    onDismiss: () => setState(() => _errorMessage = null),
                  ),
                  const SizedBox(height: 12),
                ],

                // Enable/disable toggle card
                BryfoSurfaceCard(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 14,
                    vertical: 12,
                  ),
                  child: Row(
                    children: [
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              s.isZh ? '启用首次发件人筛选' : 'Enable First-Time Sender Screener',
                              style: TextStyle(
                                fontSize: 13.5,
                                fontWeight: FontWeight.w600,
                                color: c.foreground,
                              ),
                            ),
                            const SizedBox(height: 2),
                            Text(
                              s.isZh
                                  ? '陌生发件人首封邮件将先进入待审队列，经你放行后再进入收件箱。'
                                  : 'Hold emails from unknown senders here until you approve or block them.',
                              style: TextStyle(fontSize: 12, color: c.muted),
                            ),
                          ],
                        ),
                      ),
                      const SizedBox(width: 12),
                      Switch(
                        value: _enabled,
                        onChanged: _updatingToggle ? null : _toggleEnabled,
                      ),
                    ],
                  ),
                ),

                const SizedBox(height: 14),

                // Tabs
                Row(
                  children: [
                    _ScreenerTabButton(
                      label: s.isZh
                          ? '待审 (${_pending.length})'
                          : 'Pending (${_pending.length})',
                      selected: _selectedTab == 0,
                      onTap: () => setState(() => _selectedTab = 0),
                    ),
                    const SizedBox(width: 8),
                    _ScreenerTabButton(
                      label: s.isZh
                          ? '已决定规则 (${_rules.length})'
                          : 'Decided Rules (${_rules.length})',
                      selected: _selectedTab == 1,
                      onTap: () => setState(() => _selectedTab = 1),
                    ),
                  ],
                ),

                const SizedBox(height: 12),

                if (_loading && _pending.isEmpty && _rules.isEmpty)
                  const Padding(
                    padding: EdgeInsets.all(36),
                    child: Center(
                      child: CircularProgressIndicator(strokeWidth: 2),
                    ),
                  )
                else if (_selectedTab == 0)
                  _pending.isEmpty
                      ? BryfoEmptyState(
                          icon: Icons.check_circle_outline_rounded,
                          title: s.screenerEmpty,
                        )
                      : Column(
                          children: [
                            for (var i = 0; i < _pending.length; i++) ...[
                              if (i > 0) const SizedBox(height: 10),
                              _PendingSenderCard(
                                sender: _pending[i],
                                busy:
                                    _busyKeys.contains(_pending[i].senderEmail),
                                onDecision: (match, decision) => _decide(
                                  sender: _pending[i],
                                  matchTarget: match,
                                  decision: decision,
                                ),
                              ),
                            ],
                          ],
                        )
                else if (_rules.isEmpty)
                  BryfoEmptyState(
                    icon: Icons.rule_outlined,
                    title: s.isZh ? '暂无已决定规则' : 'No rules decided yet',
                  )
                else
                  Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      if (allowedRules.isNotEmpty) ...[
                        Text(
                          s.isZh ? '已放行' : 'Approved',
                          style: TextStyle(
                            fontSize: 12,
                            fontWeight: FontWeight.w600,
                            color: c.successSoftForeground,
                          ),
                        ),
                        const SizedBox(height: 6),
                        for (final r in allowedRules) ...[
                          _RuleRow(
                            rule: r,
                            busy: _busyKeys.contains(r.id),
                            onDelete: () => _deleteRule(r),
                          ),
                          const SizedBox(height: 8),
                        ],
                      ],
                      if (blockedRules.isNotEmpty) ...[
                        const SizedBox(height: 6),
                        Text(
                          s.isZh ? '已拦截' : 'Blocked',
                          style: TextStyle(
                            fontSize: 12,
                            fontWeight: FontWeight.w600,
                            color: c.dangerSoftForeground,
                          ),
                        ),
                        const SizedBox(height: 6),
                        for (final r in blockedRules) ...[
                          _RuleRow(
                            rule: r,
                            busy: _busyKeys.contains(r.id),
                            onDelete: () => _deleteRule(r),
                          ),
                          const SizedBox(height: 8),
                        ],
                      ],
                    ],
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _ScreenerTabButton extends StatelessWidget {
  const _ScreenerTabButton({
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
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 7),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(c.buttonRadius),
            border: Border.all(
              color: selected ? c.activePillBorder : c.border,
              width: 1,
            ),
          ),
          child: Text(
            label,
            style: TextStyle(
              fontSize: 12.5,
              fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
              color: selected ? c.accentSoftForeground : c.foreground,
              fontFeatures: BryfoTypography.tabularNums,
            ),
          ),
        ),
      ),
    );
  }
}

class _PendingSenderCard extends StatelessWidget {
  const _PendingSenderCard({
    required this.sender,
    required this.busy,
    required this.onDecision,
  });

  final ScreenerSender sender;
  final bool busy;
  final void Function(String matchTarget, String decision) onDecision;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final domain = extractSenderDomain(sender.senderEmail);
    final domainMatch = domain.isNotEmpty ? '@$domain' : sender.senderEmail;

    return BryfoSurfaceCard(
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              SenderAvatar(
                name: sender.senderName,
                email: sender.senderEmail,
                size: 36,
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      sender.senderName.isNotEmpty
                          ? sender.senderName
                          : sender.senderEmail,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 13.5,
                        fontWeight: FontWeight.w600,
                        color: c.foreground,
                      ),
                    ),
                    Text(
                      sender.senderEmail,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                ),
              ),
              BryfoTagPill(
                label: s.isZh
                    ? '${sender.threadCount} 封'
                    : '${sender.threadCount}',
              ),
            ],
          ),
          if (sender.latestSubject.isNotEmpty) ...[
            const SizedBox(height: 10),
            Text(
              sender.latestSubject,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontSize: 13,
                fontWeight: FontWeight.w500,
                color: c.foreground,
              ),
            ),
          ],
          if (sender.latestSnippet.isNotEmpty) ...[
            const SizedBox(height: 3),
            Text(
              sender.latestSnippet,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 12, color: c.muted),
            ),
          ],
          const SizedBox(height: 12),
          Wrap(
            spacing: 6,
            runSpacing: 6,
            children: [
              BryfoButton(
                onPressed:
                    busy ? null : () => onDecision(sender.senderEmail, 'allow'),
                label: s.isZh ? '放行地址' : 'Approve Address',
                icon: Icons.check_rounded,
                variant: BryfoButtonVariant.primary,
                compact: true,
              ),
              if (domain.isNotEmpty)
                BryfoButton(
                  onPressed:
                      busy ? null : () => onDecision(domainMatch, 'allow'),
                  label: s.isZh ? '放行 $domainMatch' : 'Approve $domainMatch',
                  variant: BryfoButtonVariant.secondary,
                  compact: true,
                ),
              BryfoButton(
                onPressed:
                    busy ? null : () => onDecision(sender.senderEmail, 'block'),
                label: s.isZh ? '拦截地址' : 'Block Address',
                icon: Icons.block_rounded,
                variant: BryfoButtonVariant.danger,
                compact: true,
              ),
              if (domain.isNotEmpty)
                BryfoButton(
                  onPressed:
                      busy ? null : () => onDecision(domainMatch, 'block'),
                  label: s.isZh ? '拦截 $domainMatch' : 'Block $domainMatch',
                  variant: BryfoButtonVariant.ghost,
                  compact: true,
                ),
            ],
          ),
        ],
      ),
    );
  }
}

class _RuleRow extends StatelessWidget {
  const _RuleRow({
    required this.rule,
    required this.busy,
    required this.onDelete,
  });

  final ScreenerRule rule;
  final bool busy;
  final VoidCallback onDelete;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final isAllow = rule.decision == 'allow';

    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      child: Row(
        children: [
          BryfoTagPill(
            label: isAllow
                ? (s.isZh ? '放行' : 'Allow')
                : (s.isZh ? '拦截' : 'Block'),
            tone: isAllow ? c.success : c.danger,
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  rule.senderMatch,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: BryfoTypography.monoMeta(
                    c,
                    fontSize: 12,
                    fontWeight: FontWeight.w500,
                  ),
                ),
                if (rule.sampleSubj.isNotEmpty)
                  Text(
                    rule.sampleSubj,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: BryfoTypography.metaCaption(c),
                  ),
              ],
            ),
          ),
          IconButton(
            tooltip: s.delete,
            onPressed: busy ? null : onDelete,
            icon: Icon(Icons.delete_outline_rounded, size: 17, color: c.muted),
            visualDensity: VisualDensity.compact,
          ),
        ],
      ),
    );
  }
}
