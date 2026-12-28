import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// Actionable error screen shown whenever the embedded local SQLite engine
/// fails to start, crashes, or cannot complete loopback bootstrap.
class LocalEngineErrorView extends StatefulWidget {
  const LocalEngineErrorView({
    super.key,
    required this.errorMessage,
    this.recentLogs = const [],
    this.onRetry,
    this.onSwitchWorkspace,
    this.onLoadLogs,
    this.retrying = false,
    this.strings,
  });

  final String errorMessage;
  final List<String> recentLogs;
  final VoidCallback? onRetry;
  final VoidCallback? onSwitchWorkspace;
  final Future<List<String>> Function()? onLoadLogs;
  final bool retrying;
  final AppStrings? strings;

  @override
  State<LocalEngineErrorView> createState() => _LocalEngineErrorViewState();
}

class _LocalEngineErrorViewState extends State<LocalEngineErrorView> {
  bool _showLogs = false;
  bool _loadingLogs = false;
  List<String>? _fetchedLogs;

  Future<void> _toggleLogs() async {
    final next = !_showLogs;
    setState(() => _showLogs = next);
    if (next && widget.onLoadLogs != null) {
      setState(() => _loadingLogs = true);
      try {
        final logs = await widget.onLoadLogs!();
        if (mounted) {
          setState(() {
            _fetchedLogs = logs;
            _loadingLogs = false;
          });
        }
      } catch (_) {
        if (mounted) setState(() => _loadingLogs = false);
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final logs = _fetchedLogs ?? widget.recentLogs;

    return Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 520),
          child: BryfoSurfaceCard(
            padding: const EdgeInsets.all(24),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Row(
                  children: [
                    Container(
                      width: 40,
                      height: 40,
                      decoration: BoxDecoration(
                        color: c.dangerSoft,
                        borderRadius: BorderRadius.circular(c.radius),
                        border: Border.all(
                          color: c.danger.withValues(alpha: 0.45),
                          width: 1,
                        ),
                      ),
                      child: Icon(
                        Icons.storage_rounded,
                        size: 20,
                        color: c.dangerSoftForeground,
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            s.engineError,
                            style: TextStyle(
                              fontSize: 16,
                              fontWeight: FontWeight.w600,
                              color: c.foreground,
                            ),
                          ),
                          const SizedBox(height: 2),
                          Text(
                            s.isZh
                                ? '本地 SQLite 引擎未能完成启动，请重试或查看诊断日志。'
                                : 'The local SQLite engine did not finish starting. Retry or inspect recent logs.',
                            style: TextStyle(fontSize: 12, color: c.muted),
                          ),
                        ],
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 16),
                BryfoErrorBanner(
                  message: widget.errorMessage.trim().isNotEmpty
                      ? widget.errorMessage.trim()
                      : s.unknownError,
                ),
                const SizedBox(height: 16),
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    if (widget.onRetry != null)
                      BryfoButton(
                        variant: BryfoButtonVariant.primary,
                        icon: Icons.refresh_rounded,
                        loading: widget.retrying,
                        onPressed: widget.onRetry,
                        label: s.isZh ? '重试启动引擎' : 'Retry engine',
                      ),
                    BryfoButton(
                      variant: BryfoButtonVariant.secondary,
                      icon: _showLogs
                          ? Icons.expand_less_rounded
                          : Icons.article_outlined,
                      onPressed: _toggleLogs,
                      label: s.isZh ? '查看日志' : 'View logs',
                    ),
                    if (widget.onSwitchWorkspace != null)
                      BryfoButton(
                        variant: BryfoButtonVariant.ghost,
                        icon: Icons.swap_horiz_rounded,
                        onPressed: widget.onSwitchWorkspace,
                        label: s.workspaceSwitcher,
                      ),
                  ],
                ),
                if (_showLogs) ...[
                  const SizedBox(height: 14),
                  Container(
                    constraints: const BoxConstraints(maxHeight: 220),
                    padding: const EdgeInsets.all(10),
                    decoration: BoxDecoration(
                      color: c.surfaceSecondary,
                      borderRadius: BorderRadius.circular(c.buttonRadius),
                      border: Border.fromBorderSide(c.secondaryBorder()),
                    ),
                    child: _loadingLogs
                        ? const Center(
                            child: Padding(
                              padding: EdgeInsets.all(12),
                              child: SizedBox.square(
                                dimension: 18,
                                child: CircularProgressIndicator(strokeWidth: 2),
                              ),
                            ),
                          )
                        : logs.isEmpty
                            ? Text(
                                s.isZh ? '暂无引擎日志。' : 'No engine logs available.',
                                style: BryfoTypography.monoMeta(
                                  c,
                                  fontSize: 11.5,
                                  color: c.muted,
                                  fontWeight: FontWeight.w400,
                                ),
                              )
                            : SingleChildScrollView(
                                child: SelectableText(
                                  logs.join('\n'),
                                  style: BryfoTypography.monoMeta(
                                    c,
                                    fontSize: 11,
                                    fontWeight: FontWeight.w400,
                                  ),
                                ),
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
}
