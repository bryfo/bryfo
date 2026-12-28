import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/providers/core_providers.dart';
import '../../core/storage/workspace_store.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';
import '../auth/auth_controller.dart';
import 'migration_coordinator.dart';

/// Opens the multi-step encrypted Web/Self-Hosted -> Local migration wizard.
Future<MigrationRestoreSummary?> showMigrationDialog(
  BuildContext context, {
  WorkspaceConfig? initialSource,
  MigrationCoordinator? coordinator,
  VoidCallback? onOpenLocalWorkspace,
  AppStrings? strings,
}) {
  return showDialog<MigrationRestoreSummary>(
    context: context,
    barrierDismissible: false,
    builder: (ctx) => MigrationDialog(
      initialSource: initialSource,
      coordinator: coordinator,
      onOpenLocalWorkspace: onOpenLocalWorkspace,
      strings: strings,
    ),
  );
}

enum _WizardStep { configure, progress, summary }

/// Multi-step UI wizard for migrating configuration and/or mail history from
/// Bryfo Cloud or a Self-Hosted server into the local SQLite workspace.
class MigrationDialog extends ConsumerStatefulWidget {
  const MigrationDialog({
    super.key,
    this.initialSource,
    this.coordinator,
    this.onOpenLocalWorkspace,
    this.strings,
  });

  final WorkspaceConfig? initialSource;
  final MigrationCoordinator? coordinator;
  final VoidCallback? onOpenLocalWorkspace;
  final AppStrings? strings;

  @override
  ConsumerState<MigrationDialog> createState() => _MigrationDialogState();
}

class _MigrationDialogState extends ConsumerState<MigrationDialog> {
  final TextEditingController _stepUpController = TextEditingController();

  _WizardStep _step = _WizardStep.configure;
  WorkspaceConfig? _source;
  MigrationExportScope _scope = MigrationExportScope.configOnly;
  bool _includeCredentials = true;
  bool _useTotp = false;
  String? _error;
  CancelToken? _cancelToken;
  MigrationProgress _progress = const MigrationProgress(
    stage: MigrationStage.idle,
  );
  MigrationRestoreSummary? _summary;

  @override
  void initState() {
    super.initState();
    final remoteWorkspaces = ref
        .read(workspacesProvider)
        .where((w) => !w.isLocal)
        .toList(growable: false);
    if (widget.initialSource != null && !widget.initialSource!.isLocal) {
      _source = widget.initialSource;
    } else if (remoteWorkspaces.isNotEmpty) {
      _source = remoteWorkspaces.first;
    }
  }

  @override
  void dispose() {
    _cancelToken?.cancel('Dialog disposed');
    _stepUpController.dispose();
    super.dispose();
  }

  MigrationCoordinator _resolveCoordinator() {
    if (widget.coordinator != null) return widget.coordinator!;
    return MigrationCoordinator(
      workspaceStore: ref.read(workspaceStoreProvider),
      cookieStore: ref.read(persistentCookieStoreProvider),
      stepUpManager: ref.read(stepUpManagerProvider),
      localEngine: ref.read(localEngineControllerProvider),
      onUntrustedCert: ref.read(untrustedCertCallbackProvider),
    );
  }

  Future<void> _startMigration() async {
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final source = _source;
    if (source == null) {
      setState(
        () => _error = s.isZh
            ? '请先连接一个云端或自托管工作区作为迁移来源。'
            : 'Connect a Cloud or Self-Hosted workspace as the migration source first.',
      );
      return;
    }

    final secret = _stepUpController.text.trim();
    final hasCachedStepUp =
        ref.read(stepUpManagerProvider).getToken(source.id) != null;
    if (!hasCachedStepUp && secret.isEmpty) {
      setState(
        () => _error = _useTotp ? s.stepUpTotpHint : s.stepUpPasswordHint,
      );
      return;
    }

    final cancelToken = CancelToken();
    setState(() {
      _error = null;
      _cancelToken = cancelToken;
      _step = _WizardStep.progress;
      _progress = const MigrationProgress(
        stage: MigrationStage.verifyingSource,
      );
    });

    try {
      final coordinator = _resolveCoordinator();
      final result = await coordinator.migrateToLocal(
        sourceWorkspace: source,
        scope: _scope,
        includeCredentials: _includeCredentials,
        stepUpPassword: _useTotp ? null : (secret.isEmpty ? null : secret),
        stepUpTotpCode: _useTotp ? (secret.isEmpty ? null : secret) : null,
        preferredLocalPort: ref.read(clientSettingsProvider).localPort,
        cancelToken: cancelToken,
        onProgress: (p) {
          if (!mounted) return;
          setState(() => _progress = p);
        },
      );
      if (!mounted) return;
      _stepUpController.clear();
      setState(() {
        _summary = result;
        _step = _WizardStep.summary;
        _cancelToken = null;
      });
    } on DioException catch (err) {
      if (!mounted) return;
      if (err.type == DioExceptionType.cancel || cancelToken.isCancelled) {
        setState(() {
          _step = _WizardStep.configure;
          _cancelToken = null;
          _error = s.isZh ? '迁移已取消，临时文件已清理。' : 'Migration cancelled and temporary files cleaned up.';
        });
        return;
      }
      final apiErr = BryfoApiException.fromDioException(err);
      setState(() {
        _step = _WizardStep.configure;
        _cancelToken = null;
        _error = s.translateErrorCode(apiErr.code, apiErr.message);
      });
    } on BryfoApiException catch (err) {
      if (!mounted) return;
      setState(() {
        _step = _WizardStep.configure;
        _cancelToken = null;
        _error = s.translateErrorCode(err.code, err.message);
      });
    } catch (err) {
      if (!mounted) return;
      setState(() {
        _step = _WizardStep.configure;
        _cancelToken = null;
        _error = err.toString();
      });
    }
  }

  void _cancelRunning() {
    _cancelToken?.cancel('Cancelled by user');
  }

  Future<void> _openLocalWorkspace() async {
    final store = ref.read(workspaceStoreProvider);
    final local = store.getWorkspaceById(WorkspaceStore.localWorkspaceId);
    if (local != null) {
      await store.setActiveWorkspace(local.id);
    }
    if (!mounted) return;
    Navigator.of(context).pop(_summary);
    widget.onOpenLocalWorkspace?.call();
  }

  String _formatBytes(int bytes) {
    if (bytes < 1024) return '$bytes B';
    if (bytes < 1024 * 1024) return '${(bytes / 1024).toStringAsFixed(1)} KB';
    return '${(bytes / (1024 * 1024)).toStringAsFixed(2)} MB';
  }

  String _stageLabel(AppStrings s, MigrationStage stage) => switch (stage) {
        MigrationStage.idle => s.loading,
        MigrationStage.verifyingSource =>
          s.isZh ? '正在校验源工作区身份…' : 'Verifying source session…',
        MigrationStage.exporting => s.migrationStageExport,
        MigrationStage.startingLocal => s.engineStarting,
        MigrationStage.importing => s.migrationStageImport,
        MigrationStage.done => s.migrationComplete,
        MigrationStage.cancelled => s.cancel,
        MigrationStage.error => s.errorTitle,
      };

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final remoteWorkspaces = ref
        .watch(workspacesProvider)
        .where((w) => !w.isLocal)
        .toList(growable: false);

    return AlertDialog(
      titlePadding: const EdgeInsets.fromLTRB(20, 20, 20, 8),
      contentPadding: const EdgeInsets.fromLTRB(20, 8, 20, 16),
      actionsPadding: const EdgeInsets.fromLTRB(20, 0, 20, 16),
      title: Row(
        children: [
          Icon(
            Icons.drive_file_move_outlined,
            size: 19,
            color: c.accentSoftForeground,
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              s.migrationTitle,
              style: TextStyle(
                fontSize: 15.5,
                fontWeight: FontWeight.w600,
                color: c.foreground,
              ),
            ),
          ),
        ],
      ),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 480),
        child: SingleChildScrollView(
          child: switch (_step) {
            _WizardStep.configure => _buildConfigureStep(c, s, remoteWorkspaces),
            _WizardStep.progress => _buildProgressStep(c, s),
            _WizardStep.summary => _buildSummaryStep(c, s),
          },
        ),
      ),
      actions: switch (_step) {
        _WizardStep.configure => [
            BryfoButton(
              variant: BryfoButtonVariant.ghost,
              onPressed: () => Navigator.of(context).pop(null),
              label: s.cancel,
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              icon: Icons.play_arrow_rounded,
              onPressed: remoteWorkspaces.isEmpty ? null : _startMigration,
              label: s.migrationStart,
            ),
          ],
        _WizardStep.progress => [
            BryfoButton(
              variant: BryfoButtonVariant.ghost,
              onPressed: _cancelRunning,
              label: s.cancel,
            ),
          ],
        _WizardStep.summary => [
            BryfoButton(
              variant: BryfoButtonVariant.ghost,
              onPressed: () => Navigator.of(context).pop(_summary),
              label: s.close,
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              icon: Icons.storage_rounded,
              onPressed: _openLocalWorkspace,
              label: s.isZh ? '打开本地工作区' : 'Open local workspace',
            ),
          ],
      },
    );
  }

  Widget _buildConfigureStep(
    BryfoColors c,
    AppStrings s,
    List<WorkspaceConfig> remoteWorkspaces,
  ) {
    if (remoteWorkspaces.isEmpty) {
      return BryfoEmptyState(
        icon: Icons.cloud_off_outlined,
        title: s.isZh ? '没有可迁移的远端工作区' : 'No remote workspace available',
        subtitle: s.isZh
            ? '请先添加并登录一个 Bryfo 云端或自托管工作区，再执行迁移。'
            : 'Add and sign in to a Bryfo Cloud or Self-Hosted workspace first.',
      );
    }

    final activeSource = remoteWorkspaces.any((w) => w.id == _source?.id)
        ? _source!
        : remoteWorkspaces.first;
    final hasCachedStepUp =
        ref.read(stepUpManagerProvider).getToken(activeSource.id) != null;

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          s.migrationSubtitle,
          style: TextStyle(fontSize: 12.5, height: 1.45, color: c.muted),
        ),
        const SizedBox(height: 14),
        Text(
          s.isZh ? '迁移来源' : 'Source workspace',
          style: TextStyle(
            fontSize: 12,
            fontWeight: FontWeight.w600,
            color: c.foreground,
          ),
        ),
        const SizedBox(height: 6),
        DropdownButtonFormField<String>(
          initialValue: activeSource.id,
          isExpanded: true,
          decoration: const InputDecoration(),
          items: [
            for (final ws in remoteWorkspaces)
              DropdownMenuItem<String>(
                value: ws.id,
                child: Text(
                  '${ws.name} (${ws.baseUrl})',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(fontSize: 12.5, color: c.foreground),
                ),
              ),
          ],
          onChanged: (id) {
            if (id == null) return;
            final found = remoteWorkspaces.where((w) => w.id == id).firstOrNull;
            if (found != null) setState(() => _source = found);
          },
        ),
        const SizedBox(height: 14),
        Text(
          s.migrationModeLabel,
          style: TextStyle(
            fontSize: 12,
            fontWeight: FontWeight.w600,
            color: c.foreground,
          ),
        ),
        const SizedBox(height: 6),
        _ScopeOptionCard(
          title: s.migrationModeConfigOnly,
          description: s.migrationModeConfigOnlyDesc,
          selected: _scope == MigrationExportScope.configOnly,
          onTap: () => setState(() => _scope = MigrationExportScope.configOnly),
        ),
        const SizedBox(height: 8),
        _ScopeOptionCard(
          title: s.migrationModeFull,
          description: s.migrationModeFullDesc,
          selected: _scope == MigrationExportScope.full,
          onTap: () => setState(() => _scope = MigrationExportScope.full),
        ),
        const SizedBox(height: 10),
        InkWell(
          borderRadius: BorderRadius.circular(c.buttonRadius),
          onTap: () =>
              setState(() => _includeCredentials = !_includeCredentials),
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: 4),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Checkbox(
                  value: _includeCredentials,
                  onChanged: (v) =>
                      setState(() => _includeCredentials = v ?? true),
                ),
                const SizedBox(width: 4),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      const SizedBox(height: 6),
                      Text(
                        s.isZh
                            ? '包含加密凭证库（IMAP/SMTP/AI 密钥）'
                            : 'Include encrypted credentials vault (IMAP/SMTP/AI keys)',
                        style: TextStyle(
                          fontSize: 12.5,
                          fontWeight: FontWeight.w500,
                          color: c.foreground,
                        ),
                      ),
                      Text(
                        s.isZh
                            ? '客户端会生成一次性 32 字节随机口令加密传输，完成后立即销毁。'
                            : 'Encrypted in transit with a one-time 32-byte random passphrase wiped after import.',
                        style: TextStyle(fontSize: 11.5, color: c.muted),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 10),
        Row(
          children: [
            Expanded(
              child: Text(
                hasCachedStepUp
                    ? (s.isZh
                        ? '安全验证（已缓存，可选填）'
                        : 'Step-Up verification (cached, optional)')
                    : s.stepUpTitle,
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: FontWeight.w600,
                  color: c.foreground,
                ),
              ),
            ),
            BryfoButton(
              variant: BryfoButtonVariant.ghost,
              compact: true,
              label: _useTotp ? s.passwordLabel : s.totpCodeLabel,
              onPressed: () {
                setState(() {
                  _useTotp = !_useTotp;
                  _stepUpController.clear();
                });
              },
            ),
          ],
        ),
        const SizedBox(height: 4),
        TextField(
          controller: _stepUpController,
          obscureText: !_useTotp,
          style: _useTotp
              ? BryfoTypography.monoMeta(c, fontSize: 13)
              : TextStyle(fontSize: 13, color: c.foreground),
          decoration: InputDecoration(
            hintText: _useTotp ? s.stepUpTotpHint : s.stepUpPasswordHint,
          ),
        ),
        if (_error != null) ...[
          const SizedBox(height: 12),
          BryfoErrorBanner(message: _error!),
        ],
      ],
    );
  }

  Widget _buildProgressStep(BryfoColors c, AppStrings s) {
    final stage = _progress.stage;
    final fraction = _progress.fraction;

    const orderedStages = [
      MigrationStage.verifyingSource,
      MigrationStage.exporting,
      MigrationStage.startingLocal,
      MigrationStage.importing,
    ];
    final currentIdx = orderedStages.indexOf(stage);

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          _stageLabel(s, stage),
          style: TextStyle(
            fontSize: 13.5,
            fontWeight: FontWeight.w600,
            color: c.foreground,
          ),
        ),
        const SizedBox(height: 12),
        ClipRRect(
          borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 4),
          child: LinearProgressIndicator(
            value: fraction,
            minHeight: 8,
          ),
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            Expanded(
              child: Text(
                _progress.bytesTransferred > 0
                    ? _progress.totalBytes > 0
                        ? '${_formatBytes(_progress.bytesTransferred)} / ${_formatBytes(_progress.totalBytes)}'
                        : _formatBytes(_progress.bytesTransferred)
                    : s.loading,
                style: BryfoTypography.metaCaption(c),
              ),
            ),
            if (fraction != null)
              Text(
                '${(fraction * 100).round()}%',
                style: BryfoTypography.metaCaption(c, color: c.foreground),
              ),
          ],
        ),
        const SizedBox(height: 14),
        BryfoSurfaceCard(
          secondary: true,
          padding: const EdgeInsets.all(12),
          child: Column(
            children: [
              for (var i = 0; i < orderedStages.length; i++)
                Padding(
                  padding: const EdgeInsets.symmetric(vertical: 3),
                  child: Row(
                    children: [
                      Icon(
                        i < currentIdx
                            ? Icons.check_circle_rounded
                            : i == currentIdx
                                ? Icons.radio_button_checked_rounded
                                : Icons.radio_button_unchecked_rounded,
                        size: 15,
                        color: i < currentIdx
                            ? c.success
                            : i == currentIdx
                                ? c.accent
                                : c.muted,
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          _stageLabel(s, orderedStages[i]),
                          style: TextStyle(
                            fontSize: 12,
                            fontWeight: i == currentIdx
                                ? FontWeight.w600
                                : FontWeight.w400,
                            color: i <= currentIdx ? c.foreground : c.muted,
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _buildSummaryStep(BryfoColors c, AppStrings s) {
    final sum = _summary;
    if (sum == null) return const SizedBox.shrink();

    final accountsTotal = sum.accountsCreated + sum.accountsUpdated;

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Icon(Icons.check_circle_rounded, size: 22, color: c.success),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                s.migrationComplete,
                style: TextStyle(
                  fontSize: 14.5,
                  fontWeight: FontWeight.w600,
                  color: c.foreground,
                ),
              ),
            ),
          ],
        ),
        const SizedBox(height: 6),
        Text(
          s.migrationSummaryCounts(
            accountsTotal,
            sum.messagesImported,
            sum.labelsRestored,
          ),
          style: TextStyle(fontSize: 12.5, color: c.muted),
        ),
        const SizedBox(height: 12),
        BryfoSurfaceCard(
          secondary: true,
          padding: const EdgeInsets.all(12),
          child: Wrap(
            spacing: 16,
            runSpacing: 10,
            children: [
              _SummaryStat(
                label: s.isZh ? '新建/更新账号' : 'Accounts',
                value: '${sum.accountsCreated} / ${sum.accountsUpdated}',
              ),
              _SummaryStat(
                label: s.isZh ? '已恢复凭证' : 'Credentials',
                value: '${sum.accountsCredentialsRestored}',
              ),
              _SummaryStat(
                label: s.sectionLabels,
                value: '${sum.labelsRestored}',
              ),
              _SummaryStat(
                label: s.isZh ? '规则' : 'Rules',
                value: '${sum.rulesRestored}',
              ),
              _SummaryStat(
                label: s.templatesLabel,
                value: '${sum.templatesRestored}',
              ),
              _SummaryStat(
                label: s.isZh ? '联系人' : 'Contacts',
                value: '${sum.contactsRestored}',
              ),
              _SummaryStat(
                label: s.notesTitle,
                value: '${sum.notesRestored}',
              ),
              if (sum.messagesImported > 0 ||
                  sum.messagesSkipped > 0 ||
                  sum.messagesFailed > 0)
                _SummaryStat(
                  label: s.isZh ? '邮件导入/跳过/失败' : 'Mail (ok/skip/fail)',
                  value:
                      '${sum.messagesImported}/${sum.messagesSkipped}/${sum.messagesFailed}',
                ),
            ],
          ),
        ),
        if (sum.authRequiredAccounts.isNotEmpty) ...[
          const SizedBox(height: 12),
          Container(
            padding: const EdgeInsets.all(12),
            decoration: BoxDecoration(
              color: c.warningSoft,
              borderRadius: BorderRadius.circular(c.radius),
              border: Border.all(
                color: c.warning.withValues(alpha: 0.45),
                width: 1,
              ),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Icon(
                      Icons.warning_amber_rounded,
                      size: 16,
                      color: c.warningSoftForeground,
                    ),
                    const SizedBox(width: 6),
                    Expanded(
                      child: Text(
                        s.migrationAuthRequiredTitle,
                        style: TextStyle(
                          fontSize: 12.5,
                          fontWeight: FontWeight.w600,
                          color: c.warningSoftForeground,
                        ),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 4),
                Text(
                  s.migrationAuthRequiredDesc,
                  style: TextStyle(
                    fontSize: 11.5,
                    color: c.warningSoftForeground,
                  ),
                ),
                const SizedBox(height: 6),
                for (final acct in sum.authRequiredAccounts)
                  Text(
                    '• $acct',
                    style: BryfoTypography.monoMeta(
                      c,
                      fontSize: 11.5,
                      color: c.warningSoftForeground,
                    ),
                  ),
              ],
            ),
          ),
        ],
      ],
    );
  }
}

class _ScopeOptionCard extends StatelessWidget {
  const _ScopeOptionCard({
    required this.title,
    required this.description,
    required this.selected,
    required this.onTap,
  });

  final String title;
  final String description;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Material(
      color: Colors.transparent,
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(c.radius),
        child: Container(
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(
            color: selected ? c.activePillBg : c.surfaceSecondary,
            borderRadius: BorderRadius.circular(c.radius),
            border: Border.all(
              color: selected ? c.activePillBorder : c.border,
              width: selected ? 1.5 : 1.0,
            ),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Icon(
                selected
                    ? Icons.radio_button_checked_rounded
                    : Icons.radio_button_unchecked_rounded,
                size: 16,
                color: selected ? c.accent : c.muted,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: FontWeight.w600,
                        color: c.foreground,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      description,
                      style: TextStyle(fontSize: 11.5, color: c.muted),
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

class _SummaryStat extends StatelessWidget {
  const _SummaryStat({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return SizedBox(
      width: 124,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            value,
            style: TextStyle(
              fontSize: 15,
              fontWeight: FontWeight.w700,
              color: c.foreground,
              fontFeatures: BryfoTypography.tabularNums,
            ),
          ),
          Text(
            label,
            style: BryfoTypography.metaCaption(c),
          ),
        ],
      ),
    );
  }
}
