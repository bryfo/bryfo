import 'dart:async';
import 'dart:convert';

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

final RegExp _sensitiveKeyRe = RegExp(
  r'(password|passwd|secret|token|api[_-]?key|authorization|cookie|private[_-]?key)',
  caseSensitive: false,
);

/// Recursively sanitizes MCP payload JSON before displaying to the user.
dynamic sanitizeMcpPayload(dynamic value) {
  if (value is Map) {
    return value.map((k, v) {
      final key = k.toString();
      if (_sensitiveKeyRe.hasMatch(key)) {
        return MapEntry(key, '***');
      }
      return MapEntry(key, sanitizeMcpPayload(v));
    });
  }
  if (value is List) {
    return value.map(sanitizeMcpPayload).toList();
  }
  return value;
}

/// Opens [McpApprovalDialog] listing pending external MCP write requests.
Future<void> showMcpApprovalDialog(
  BuildContext context, {
  BryfoApiClient? apiClient,
}) {
  return showDialog<void>(
    context: context,
    builder: (dialogCtx) => Dialog(
      backgroundColor: Colors.transparent,
      insetPadding: const EdgeInsets.all(20),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 620, maxHeight: 600),
        child: McpApprovalDialog(
          apiClient: apiClient,
          onClose: () => Navigator.of(dialogCtx).pop(),
        ),
      ),
    ),
  );
}

/// Human-in-the-loop approval modal for external MCP `confirm_write` actions.
class McpApprovalDialog extends ConsumerStatefulWidget {
  const McpApprovalDialog({
    super.key,
    this.apiClient,
    this.onClose,
    this.autoLoad = true,
  });

  final BryfoApiClient? apiClient;
  final VoidCallback? onClose;
  final bool autoLoad;

  @override
  ConsumerState<McpApprovalDialog> createState() => _McpApprovalDialogState();
}

class _McpApprovalDialogState extends ConsumerState<McpApprovalDialog> {
  List<MCPPendingAction> _actions = const [];
  final Set<String> _busyIds = <String>{};
  bool _loading = false;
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
      final list = await api.listMcpPending();
      if (!mounted) return;
      setState(() => _actions = list);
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

  bool _isHighRiskTool(String toolName) {
    final lower = toolName.toLowerCase();
    return lower.contains('send') ||
        lower.contains('delete') ||
        lower.contains('trash') ||
        lower.contains('unsubscribe');
  }

  Future<void> _approve(MCPPendingAction action) async {
    final api = _api;
    if (api == null || _busyIds.contains(action.id)) return;
    final s = AppStrings.maybeOf(context);

    if (_isHighRiskTool(action.toolName)) {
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
              s.isZh ? '确认执行高风险操作' : 'Confirm sensitive action',
              style: TextStyle(
                fontSize: 15,
                fontWeight: FontWeight.w600,
                color: c.foreground,
              ),
            ),
            content: Text(
              s.isZh
                  ? '即将允许外部 Agent 执行 ${action.toolName}。请核对参数后确认。'
                  : 'Approve external agent call to ${action.toolName}? Please review parameters carefully.',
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
                label: s.mcpApprove,
                variant: BryfoButtonVariant.primary,
                compact: true,
              ),
            ],
          );
        },
      );
      if (confirm != true) return;
    }

    setState(() {
      _busyIds.add(action.id);
      _errorMessage = null;
    });
    try {
      await api.approveMcpPending(action.id);
      if (!mounted) return;
      setState(() {
        _actions = _actions.where((a) => a.id != action.id).toList();
      });
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _busyIds.remove(action.id));
    }
  }

  Future<void> _reject(MCPPendingAction action) async {
    final api = _api;
    if (api == null || _busyIds.contains(action.id)) return;
    final s = AppStrings.maybeOf(context);
    setState(() {
      _busyIds.add(action.id);
      _errorMessage = null;
    });
    try {
      await api.rejectMcpPending(action.id);
      if (!mounted) return;
      setState(() {
        _actions = _actions.where((a) => a.id != action.id).toList();
      });
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } finally {
      if (mounted) setState(() => _busyIds.remove(action.id));
    }
  }

  String _formatTimestamp(String raw) {
    final dt = DateTime.tryParse(raw)?.toLocal();
    if (dt == null) return raw;
    return DateFormat('MM-dd HH:mm').format(dt);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);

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
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 11),
            decoration: BoxDecoration(
              color: c.surfaceSecondary,
              border: Border(bottom: BorderSide(color: c.separator, width: 1)),
            ),
            child: Row(
              children: [
                Icon(Icons.verified_user_outlined, size: 19, color: c.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        s.mcpApprovalTitle,
                        style: TextStyle(
                          fontSize: 14,
                          fontWeight: FontWeight.w600,
                          color: c.foreground,
                        ),
                      ),
                      Text(
                        s.mcpApprovalSubtitle,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: BryfoTypography.metaCaption(c),
                      ),
                    ],
                  ),
                ),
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
          Flexible(
            child: _loading
                ? const Padding(
                    padding: EdgeInsets.all(36),
                    child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
                  )
                : _actions.isEmpty
                    ? Padding(
                        padding: const EdgeInsets.all(24),
                        child: BryfoEmptyState(
                          icon: Icons.verified_user_outlined,
                          title: s.mcpPendingEmpty,
                        ),
                      )
                    : ListView.separated(
                        padding: const EdgeInsets.all(14),
                        shrinkWrap: true,
                        itemCount: _actions.length,
                        separatorBuilder: (_, _) => const SizedBox(height: 10),
                        itemBuilder: (context, index) {
                          final action = _actions[index];
                          final busy = _busyIds.contains(action.id);
                          final prettyPayload =
                              const JsonEncoder.withIndent('  ')
                                  .convert(sanitizeMcpPayload(action.payload));
                          return BryfoSurfaceCard(
                            secondary: true,
                            padding: const EdgeInsets.all(12),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Row(
                                  children: [
                                    BryfoTagPill(
                                      label: action.toolName,
                                      tone: _isHighRiskTool(action.toolName)
                                          ? c.warning
                                          : c.accent,
                                    ),
                                    const Spacer(),
                                    Text(
                                      _formatTimestamp(action.createdAt),
                                      style: BryfoTypography.metaCaption(c),
                                    ),
                                  ],
                                ),
                                const SizedBox(height: 8),
                                Container(
                                  width: double.infinity,
                                  padding: const EdgeInsets.all(10),
                                  decoration: BoxDecoration(
                                    color: c.surface,
                                    borderRadius: BorderRadius.circular(
                                      c.useHardShadow ? 0 : 6,
                                    ),
                                    border: Border.all(
                                      color: c.separator,
                                      width: 1,
                                    ),
                                  ),
                                  child: SelectableText(
                                    prettyPayload,
                                    style: BryfoTypography.monoMeta(
                                      c,
                                      fontSize: 11.5,
                                      fontWeight: FontWeight.w400,
                                    ).copyWith(height: 1.4),
                                  ),
                                ),
                                const SizedBox(height: 10),
                                Row(
                                  mainAxisAlignment: MainAxisAlignment.end,
                                  children: [
                                    BryfoButton(
                                      onPressed:
                                          busy ? null : () => _reject(action),
                                      label: s.mcpReject,
                                      variant: BryfoButtonVariant.ghost,
                                      compact: true,
                                    ),
                                    const SizedBox(width: 8),
                                    BryfoButton(
                                      onPressed:
                                          busy ? null : () => _approve(action),
                                      loading: busy,
                                      label: s.mcpApprove,
                                      variant: BryfoButtonVariant.primary,
                                      compact: true,
                                    ),
                                  ],
                                ),
                              ],
                            ),
                          );
                        },
                      ),
          ),
        ],
      ),
    );
  }
}
