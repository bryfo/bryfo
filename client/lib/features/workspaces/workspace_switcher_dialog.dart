import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/bryfo_http_client.dart';
import '../../core/network/server_discovery.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';
import '../migration/migration_dialog.dart';
import 'cert_prompt_dialog.dart';
import 'workspace_rail.dart';

/// Opens the multi-workspace switcher modal listing connected workspaces,
/// 1-click Cloud/Local launchers, an inline Add Self-Hosted form with probe,
/// and the "Migrate from Cloud / Self-Hosted to Local…" wizard entry.
Future<WorkspaceConfig?> showWorkspaceSwitcherDialog(
  BuildContext context, {
  Map<String, int>? unreadCounts,
  ValueChanged<WorkspaceConfig>? onWorkspaceActivated,
  VoidCallback? onOpenMigration,
  ServerDiscoveryService? discoveryService,
  AppStrings? strings,
}) {
  return showDialog<WorkspaceConfig>(
    context: context,
    builder: (ctx) => WorkspaceSwitcherDialog(
      unreadCounts: unreadCounts,
      onWorkspaceActivated: onWorkspaceActivated,
      onOpenMigration: onOpenMigration,
      discoveryService: discoveryService,
      strings: strings,
    ),
  );
}

/// Modal dialog for managing and switching between Local, Cloud, and
/// Self-Hosted Bryfo workspaces.
class WorkspaceSwitcherDialog extends ConsumerStatefulWidget {
  const WorkspaceSwitcherDialog({
    super.key,
    this.unreadCounts,
    this.onWorkspaceActivated,
    this.onOpenMigration,
    this.discoveryService,
    this.strings,
  });

  final Map<String, int>? unreadCounts;
  final ValueChanged<WorkspaceConfig>? onWorkspaceActivated;
  final VoidCallback? onOpenMigration;
  final ServerDiscoveryService? discoveryService;
  final AppStrings? strings;

  @override
  ConsumerState<WorkspaceSwitcherDialog> createState() =>
      _WorkspaceSwitcherDialogState();
}

class _WorkspaceSwitcherDialogState
    extends ConsumerState<WorkspaceSwitcherDialog> {
  bool _showSelfHostedForm = false;
  final TextEditingController _urlController = TextEditingController();
  final TextEditingController _nameController = TextEditingController();
  bool _probing = false;
  ServerDiscoveryResult? _probeResult;

  @override
  void dispose() {
    _urlController.dispose();
    _nameController.dispose();
    super.dispose();
  }

  Future<void> _activate(WorkspaceConfig ws) async {
    await ref.read(workspacesProvider.notifier).setActive(ws.id);
    if (!mounted) return;
    Navigator.of(context).pop(ws);
    widget.onWorkspaceActivated?.call(ws);
  }

  Future<void> _launchCloud() async {
    final ws = await ref.read(workspacesProvider.notifier).upsertCloud();
    if (!mounted) return;
    Navigator.of(context).pop(ws);
    widget.onWorkspaceActivated?.call(ws);
  }

  Future<void> _launchLocal() async {
    final port = ref.read(clientSettingsProvider).localPort;
    final ws = await ref
        .read(workspacesProvider.notifier)
        .upsertLocal('http://127.0.0.1:$port');
    if (!mounted) return;
    Navigator.of(context).pop(ws);
    widget.onWorkspaceActivated?.call(ws);
  }

  Future<void> _probeSelfHosted() async {
    final raw = _urlController.text.trim();
    if (raw.isEmpty) return;

    setState(() {
      _probing = true;
      _probeResult = null;
    });

    final discovery = widget.discoveryService != null
        ? widget.discoveryService!
        : ref.read(serverDiscoveryProvider);
    final result = await discovery.discover(raw);
    if (!mounted) return;

    if (result.hasUntrustedCert) {
      setState(() => _probing = false);
      final trusted = await showCertPromptDialog(
        context,
        cert: PendingUntrustedCert(
          hostPort: result.untrustedCertHostPort!,
          sha256Fingerprint: result.untrustedCertFingerprint!,
          subject: result.untrustedCertSubject ?? '',
          issuer: result.untrustedCertIssuer ?? '',
          expiresAt: result.untrustedCertExpiresAt ?? DateTime.now().toUtc(),
        ),
        strings: widget.strings,
      );
      if (trusted && mounted) {
        await ref.read(workspaceStoreProvider).trustCert(
              hostPort: result.untrustedCertHostPort!,
              sha256Fingerprint: result.untrustedCertFingerprint!,
              subject: result.untrustedCertSubject,
              issuer: result.untrustedCertIssuer,
              expiresAt: result.untrustedCertExpiresAt,
            );
        await _probeSelfHosted();
      }
      return;
    }

    setState(() {
      _probing = false;
      _probeResult = result;
    });
  }

  Future<void> _addSelfHosted() async {
    final raw = _urlController.text.trim();
    if (raw.isEmpty) return;
    final normalized = _probeResult?.normalizedUrl.isNotEmpty == true
        ? _probeResult!.normalizedUrl
        : normalizeServerUrl(raw);
    final name = _nameController.text.trim().isNotEmpty
        ? _nameController.text.trim()
        : _probeResult?.providers?.siteName;
    final ws = await ref.read(workspacesProvider.notifier).addSelfHosted(
          baseUrl: normalized,
          name: name,
          serverVersion: _probeResult?.providers?.serverVersion,
        );
    if (!mounted) return;
    Navigator.of(context).pop(ws);
    widget.onWorkspaceActivated?.call(ws);
  }

  Future<void> _remove(WorkspaceConfig ws) async {
    await ref.read(workspacesProvider.notifier).removeWorkspace(ws.id);
  }

  void _openMigration() {
    Navigator.of(context).pop(null);
    if (widget.onOpenMigration != null) {
      widget.onOpenMigration!();
    } else {
      showMigrationDialog(context, strings: widget.strings);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final workspaces = ref.watch(workspacesProvider);
    final activeId = ref.watch(activeWorkspaceProvider)?.id;
    final watchedCounts = ref.watch(workspaceUnreadCountsProvider);
    final counts = widget.unreadCounts ?? watchedCounts;
    final hasCloud = workspaces.any((w) => w.isCloud);
    final hasLocal = workspaces.any((w) => w.isLocal);
    final hasRemote = workspaces.any((w) => !w.isLocal);

    return AlertDialog(
      titlePadding: const EdgeInsets.fromLTRB(20, 20, 20, 8),
      contentPadding: const EdgeInsets.fromLTRB(20, 8, 20, 12),
      actionsPadding: const EdgeInsets.fromLTRB(20, 0, 20, 16),
      title: Row(
        children: [
          Icon(Icons.workspaces_outlined, size: 18, color: c.foreground),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              s.workspaceSwitcher,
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
        constraints: const BoxConstraints(maxWidth: 460, maxHeight: 540),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (workspaces.isNotEmpty) ...[
                for (final ws in workspaces)
                  Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: _WorkspaceRow(
                      workspace: ws,
                      isActive: ws.id == activeId,
                      unreadCount: counts[ws.id] ?? 0,
                      onTap: () => _activate(ws),
                      onRemove: () => _remove(ws),
                      strings: s,
                    ),
                  ),
                const SizedBox(height: 6),
              ],
              if (!hasCloud || !hasLocal) ...[
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    if (!hasLocal)
                      BryfoButton(
                        variant: BryfoButtonVariant.secondary,
                        icon: Icons.storage_outlined,
                        label: s.workspaceLocalTitle,
                        onPressed: _launchLocal,
                      ),
                    if (!hasCloud)
                      BryfoButton(
                        variant: BryfoButtonVariant.secondary,
                        icon: Icons.cloud_outlined,
                        label: s.workspaceCloudTitle,
                        onPressed: _launchCloud,
                      ),
                  ],
                ),
                const SizedBox(height: 10),
              ],
              // Expandable Add Self-Hosted form
              BryfoSurfaceCard(
                secondary: true,
                padding: const EdgeInsets.all(12),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    InkWell(
                      onTap: () => setState(
                        () => _showSelfHostedForm = !_showSelfHostedForm,
                      ),
                      child: Row(
                        children: [
                          Icon(Icons.dns_outlined, size: 16, color: c.muted),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Text(
                              s.isZh
                                  ? '添加自托管实例'
                                  : 'Add self-hosted instance',
                              style: TextStyle(
                                fontSize: 12.5,
                                fontWeight: FontWeight.w600,
                                color: c.foreground,
                              ),
                            ),
                          ),
                          Icon(
                            _showSelfHostedForm
                                ? Icons.expand_less_rounded
                                : Icons.expand_more_rounded,
                            size: 18,
                            color: c.muted,
                          ),
                        ],
                      ),
                    ),
                    if (_showSelfHostedForm) ...[
                      const SizedBox(height: 10),
                      TextField(
                        controller: _urlController,
                        keyboardType: TextInputType.url,
                        decoration: InputDecoration(
                          labelText: s.workspaceServerUrl,
                          hintText: s.workspaceServerUrlHint,
                        ),
                      ),
                      const SizedBox(height: 8),
                      TextField(
                        controller: _nameController,
                        decoration: InputDecoration(
                          labelText: s.workspaceName,
                          hintText: s.isZh ? '可选' : 'Optional',
                        ),
                      ),
                      const SizedBox(height: 10),
                      Wrap(
                        spacing: 8,
                        runSpacing: 8,
                        children: [
                          BryfoButton(
                            variant: BryfoButtonVariant.secondary,
                            compact: true,
                            loading: _probing,
                            label: _probing ? s.workspaceProbing : s.workspaceProbe,
                            onPressed: _probing ? null : _probeSelfHosted,
                          ),
                          BryfoButton(
                            variant: BryfoButtonVariant.primary,
                            compact: true,
                            icon: Icons.add_rounded,
                            label: s.add,
                            onPressed: _addSelfHosted,
                          ),
                        ],
                      ),
                      if (_probeResult != null) ...[
                        const SizedBox(height: 8),
                        _ProbeStatusRow(result: _probeResult!, strings: s),
                      ],
                    ],
                  ],
                ),
              ),
              if (hasRemote) ...[
                const SizedBox(height: 10),
                BryfoButton(
                  variant: BryfoButtonVariant.ghost,
                  icon: Icons.drive_file_move_outlined,
                  label: s.isZh
                      ? '从云端 / 自托管迁移到本地…'
                      : 'Migrate from Cloud / Self-Hosted to Local…',
                  fullWidth: true,
                  onPressed: _openMigration,
                ),
              ],
            ],
          ),
        ),
      ),
      actions: [
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          onPressed: () => Navigator.of(context).pop(null),
          label: s.close,
        ),
      ],
    );
  }
}

class _WorkspaceRow extends StatelessWidget {
  const _WorkspaceRow({
    required this.workspace,
    required this.isActive,
    required this.unreadCount,
    required this.onTap,
    required this.onRemove,
    required this.strings,
  });

  final WorkspaceConfig workspace;
  final bool isActive;
  final int unreadCount;
  final VoidCallback onTap;
  final VoidCallback onRemove;
  final AppStrings strings;

  IconData _icon() => switch (workspace.kind) {
        WorkspaceKind.local => Icons.storage_rounded,
        WorkspaceKind.cloud => Icons.cloud_outlined,
        WorkspaceKind.selfHosted => Icons.dns_outlined,
      };

  String _kindLabel() => switch (workspace.kind) {
        WorkspaceKind.local => strings.isZh ? '本地' : 'Local',
        WorkspaceKind.cloud => strings.isZh ? '云端' : 'Cloud',
        WorkspaceKind.selfHosted => strings.isZh ? '自托管' : 'Self-hosted',
      };

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Material(
      color: Colors.transparent,
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(c.radius),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
          decoration: BoxDecoration(
            color: isActive ? c.activePillBg : c.surfaceSecondary,
            borderRadius: BorderRadius.circular(c.radius),
            border: Border.all(
              color: isActive
                  ? c.activePillBorder
                  : c.border.withValues(alpha: c.borderWidth > 1 ? 0.32 : 1.0),
              width: isActive ? 1.5 : 1.0,
            ),
          ),
          child: Row(
            children: [
              Icon(
                _icon(),
                size: 18,
                color: isActive ? c.accentSoftForeground : c.muted,
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Flexible(
                          child: Text(
                            workspace.name,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 13,
                              fontWeight: FontWeight.w600,
                              color: c.foreground,
                            ),
                          ),
                        ),
                        const SizedBox(width: 6),
                        BryfoTagPill(label: _kindLabel()),
                        if (isActive) ...[
                          const SizedBox(width: 6),
                          BryfoTagPill(
                            label: strings.workspaceActive,
                            tone: c.accent,
                          ),
                        ],
                      ],
                    ),
                    const SizedBox(height: 2),
                    Text(
                      workspace.userEmail?.isNotEmpty == true
                          ? '${workspace.userEmail} · ${workspace.baseUrl}'
                          : workspace.baseUrl,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                ),
              ),
              if (unreadCount > 0) ...[
                const SizedBox(width: 8),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                  decoration: BoxDecoration(
                    color: c.accent,
                    borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 8),
                  ),
                  child: Text(
                    unreadCount > 99 ? '99+' : '$unreadCount',
                    style: const TextStyle(
                      fontSize: BryfoTypography.minFontSize,
                      fontWeight: FontWeight.w700,
                      fontFeatures: BryfoTypography.tabularNums,
                    ).copyWith(color: c.accentForeground),
                  ),
                ),
              ],
              const SizedBox(width: 4),
              IconButton(
                icon: Icon(Icons.delete_outline_rounded, size: 16, color: c.muted),
                tooltip: strings.workspaceRemove,
                visualDensity: VisualDensity.compact,
                onPressed: onRemove,
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _ProbeStatusRow extends StatelessWidget {
  const _ProbeStatusRow({required this.result, required this.strings});

  final ServerDiscoveryResult result;
  final AppStrings strings;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    if (!result.reachable) {
      return BryfoErrorBanner(
        message: result.error ?? strings.workspaceProbeFailed,
      );
    }
    final info = result.providers;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
      decoration: BoxDecoration(
        color: c.successSoft,
        borderRadius: BorderRadius.circular(c.buttonRadius),
        border: Border.all(color: c.success.withValues(alpha: 0.45), width: 1),
      ),
      child: Wrap(
        spacing: 8,
        runSpacing: 4,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          Icon(
            Icons.check_circle_outline_rounded,
            size: 15,
            color: c.successSoftForeground,
          ),
          Text(
            info?.siteName?.isNotEmpty == true
                ? info!.siteName!
                : strings.workspaceProbeOk,
            style: TextStyle(
              fontSize: 12,
              fontWeight: FontWeight.w600,
              color: c.successSoftForeground,
            ),
          ),
          if (info?.deploymentMode != null)
            BryfoTagPill(label: info!.deploymentMode!, tone: c.success),
          if (info?.serverVersion != null && info!.serverVersion!.isNotEmpty)
            Text(
              'v${info.serverVersion}',
              style: BryfoTypography.monoMeta(
                c,
                color: c.successSoftForeground,
              ),
            ),
          BryfoTagPill(
            label: info?.desktopCapabilities?.oauthExchange == true
                ? 'OAuth PKCE'
                : 'Web Login',
            tone: c.success,
          ),
        ],
      ),
    );
  }
}
