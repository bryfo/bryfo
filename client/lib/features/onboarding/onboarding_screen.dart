import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/bryfo_http_client.dart';
import '../../core/network/server_discovery.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';
import '../workspaces/cert_prompt_dialog.dart';

/// First-run (or reopened) 3-mode workspace selector:
/// 1. Standalone Local Mode (SQLite, `local-first`)
/// 2. Bryfo Official Cloud (`app.bryfo.com`)
/// 3. Expandable Self-Hosted Instance (NAS / Docker) with live probe & TOFU TLS
class OnboardingScreen extends ConsumerStatefulWidget {
  const OnboardingScreen({
    super.key,
    this.canDismiss = false,
    this.onDismiss,
    this.onWorkspaceSelected,
    this.discoveryService,
  });

  final bool canDismiss;
  final VoidCallback? onDismiss;
  final ValueChanged<WorkspaceConfig>? onWorkspaceSelected;
  final ServerDiscoveryService? discoveryService;

  @override
  ConsumerState<OnboardingScreen> createState() => _OnboardingScreenState();
}

class _OnboardingScreenState extends ConsumerState<OnboardingScreen> {
  final TextEditingController _urlController = TextEditingController();
  final TextEditingController _nameController = TextEditingController();

  bool _selfHostedExpanded = false;
  bool _probing = false;
  bool _busy = false;
  ServerDiscoveryResult? _probeResult;
  String? _formError;

  @override
  void dispose() {
    _urlController.dispose();
    _nameController.dispose();
    super.dispose();
  }

  ThemeMode _parseThemeMode(String raw) => switch (raw) {
        'light' => ThemeMode.light,
        'dark' => ThemeMode.dark,
        _ => ThemeMode.system,
      };

  String _effectiveLang(ClientSettings settings, BuildContext context) {
    if (settings.lang == 'system') {
      return Localizations.maybeLocaleOf(context)?.languageCode ?? 'zh';
    }
    return settings.lang;
  }

  Future<void> _selectLocal() async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _formError = null;
    });
    try {
      final port = ref.read(clientSettingsProvider).localPort;
      final store = ref.read(workspaceStoreProvider);
      final ws = await ref
          .read(workspacesProvider.notifier)
          .upsertLocal('http://127.0.0.1:$port', activate: true);
      await store.setOnboardingCompleted(true);
      if (!mounted) return;
      widget.onWorkspaceSelected?.call(ws);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _selectCloud() async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _formError = null;
    });
    try {
      final cloudUrl = ref.read(clientSettingsProvider).defaultCloudUrl;
      final store = ref.read(workspaceStoreProvider);
      final ws = await ref
          .read(workspacesProvider.notifier)
          .upsertCloud(baseUrl: cloudUrl, activate: true);
      await store.setOnboardingCompleted(true);
      if (!mounted) return;
      widget.onWorkspaceSelected?.call(ws);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _probeSelfHosted() async {
    final s = AppStrings.forLangCode(
      _effectiveLang(ref.read(clientSettingsProvider), context),
    );
    final raw = _urlController.text.trim();
    if (raw.isEmpty) {
      setState(() => _formError = s.workspaceServerUrlHint);
      return;
    }

    setState(() {
      _probing = true;
      _formError = null;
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
        strings: s,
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

  Future<void> _connectSelfHosted() async {
    if (_busy) return;
    final s = AppStrings.forLangCode(
      _effectiveLang(ref.read(clientSettingsProvider), context),
    );
    final raw = _urlController.text.trim();
    if (raw.isEmpty) {
      setState(() => _formError = s.workspaceServerUrlHint);
      return;
    }
    setState(() {
      _busy = true;
      _formError = null;
    });
    try {
      final normalized = _probeResult?.normalizedUrl.isNotEmpty == true
          ? _probeResult!.normalizedUrl
          : normalizeServerUrl(raw);
      final displayName = _nameController.text.trim().isNotEmpty
          ? _nameController.text.trim()
          : _probeResult?.providers?.siteName;
      final store = ref.read(workspaceStoreProvider);
      final ws = await ref.read(workspacesProvider.notifier).addSelfHosted(
            baseUrl: normalized,
            name: displayName,
            serverVersion: _probeResult?.providers?.serverVersion,
            activate: true,
          );
      await store.setOnboardingCompleted(true);
      if (!mounted) return;
      widget.onWorkspaceSelected?.call(ws);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final settings = ref.watch(clientSettingsProvider);
    final lang = _effectiveLang(settings, context);
    final s = AppStrings.forLangCode(lang);
    final skin = BryfoSkin.fromKey(settings.skin);
    final themeMode = _parseThemeMode(settings.themeMode);

    return Scaffold(
      backgroundColor: c.background,
      body: SafeArea(
        child: Column(
          children: [
            // Compact top bar
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
              child: Row(
                children: [
                  const BryfoLogo(size: 26),
                  const SizedBox(width: 8),
                  Text(
                    s.appName,
                    style: TextStyle(
                      fontSize: 15,
                      fontWeight: FontWeight.w700,
                      color: c.foreground,
                      letterSpacing: -0.3,
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Align(
                      alignment: Alignment.centerRight,
                      child: SingleChildScrollView(
                        scrollDirection: Axis.horizontal,
                        child: ThemeSkinPicker(
                          compact: true,
                          themeMode: themeMode,
                          onThemeModeChanged: (mode) {
                            ref.read(clientSettingsProvider.notifier).updateWith(
                                  (cur) => cur.copyWith(themeMode: mode.name),
                                );
                          },
                          skin: skin,
                          onSkinChanged: (nextSkin) {
                            ref.read(clientSettingsProvider.notifier).updateWith(
                                  (cur) => cur.copyWith(skin: nextSkin.key),
                                );
                          },
                          langCode: lang,
                          onLangCodeChanged: (code) {
                            ref.read(clientSettingsProvider.notifier).updateWith(
                                  (cur) => cur.copyWith(
                                    lang: code == 'zh' ? 'zh-CN' : 'en',
                                  ),
                                );
                          },
                          strings: s,
                        ),
                      ),
                    ),
                  ),
                  if (widget.canDismiss) ...[
                    const SizedBox(width: 6),
                    IconButton(
                      icon: const Icon(Icons.close_rounded, size: 18),
                      tooltip: s.close,
                      onPressed: widget.onDismiss,
                    ),
                  ],
                ],
              ),
            ),
            Divider(color: c.separator, height: 1),
            Expanded(
              child: Center(
                child: SingleChildScrollView(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 20,
                    vertical: 28,
                  ),
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(maxWidth: 640),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Text(
                          s.onboardingTitle,
                          textAlign: TextAlign.center,
                          style: TextStyle(
                            fontSize: 22,
                            fontWeight: FontWeight.w700,
                            color: c.foreground,
                            letterSpacing: -0.4,
                          ),
                        ),
                        const SizedBox(height: 6),
                        Text(
                          s.onboardingSubtitle,
                          textAlign: TextAlign.center,
                          style: TextStyle(
                            fontSize: 13,
                            color: c.muted,
                          ),
                        ),
                        const SizedBox(height: 24),
                        // Card 1: Standalone Local Mode
                        _ModeCard(
                          icon: Icons.storage_rounded,
                          iconColor: c.successSoftForeground,
                          iconBg: c.successSoft,
                          title: s.workspaceLocalTitle,
                          tag: 'local-first',
                          tagTone: c.success,
                          description: s.isZh
                              ? '零 Docker / PostgreSQL / Redis，100% 本地 SQLite 引擎并内置 MCP 接口，数据只留在本机。'
                              : 'Zero Docker, PostgreSQL, or Redis. 100% local SQLite engine with built-in MCP — data stays on this device.',
                          actionLabel: s.isZh ? '进入本地模式' : 'Start Local Mode',
                          actionVariant: BryfoButtonVariant.primary,
                          loading: _busy,
                          onTap: _selectLocal,
                        ),
                        const SizedBox(height: 12),
                        // Card 2: Bryfo Official Cloud
                        _ModeCard(
                          icon: Icons.cloud_outlined,
                          iconColor: c.accentSoftForeground,
                          iconBg: c.accentSoft,
                          title: s.workspaceCloudTitle,
                          tag: 'app.bryfo.com',
                          tagTone: c.accent,
                          description: s.workspaceCloudDesc,
                          actionLabel: s.isZh ? '连接官方云端' : 'Connect to Cloud',
                          actionVariant: BryfoButtonVariant.secondary,
                          loading: _busy,
                          onTap: _selectCloud,
                        ),
                        const SizedBox(height: 12),
                        // Expandable Card 3: Self-Hosted Instance
                        BryfoSurfaceCard(
                          padding: const EdgeInsets.all(16),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              InkWell(
                                borderRadius: BorderRadius.circular(c.buttonRadius),
                                onTap: () => setState(
                                  () => _selfHostedExpanded =
                                      !_selfHostedExpanded,
                                ),
                                child: Row(
                                  children: [
                                    Container(
                                      width: 40,
                                      height: 40,
                                      decoration: BoxDecoration(
                                        color: c.surfaceSecondary,
                                        borderRadius:
                                            BorderRadius.circular(c.buttonRadius),
                                        border: Border.fromBorderSide(
                                          c.secondaryBorder(),
                                        ),
                                      ),
                                      child: Icon(
                                        Icons.dns_outlined,
                                        size: 20,
                                        color: c.foreground,
                                      ),
                                    ),
                                    const SizedBox(width: 12),
                                    Expanded(
                                      child: Column(
                                        crossAxisAlignment:
                                            CrossAxisAlignment.start,
                                        children: [
                                          Row(
                                            children: [
                                              Flexible(
                                                child: Text(
                                                  s.workspaceSelfHostedTitle,
                                                  style: TextStyle(
                                                    fontSize: 14.5,
                                                    fontWeight: FontWeight.w600,
                                                    color: c.foreground,
                                                  ),
                                                ),
                                              ),
                                              const SizedBox(width: 8),
                                              const BryfoTagPill(
                                                label: 'NAS / Docker',
                                              ),
                                            ],
                                          ),
                                          const SizedBox(height: 2),
                                          Text(
                                            s.workspaceSelfHostedDesc,
                                            style: TextStyle(
                                              fontSize: 12,
                                              color: c.muted,
                                            ),
                                          ),
                                        ],
                                      ),
                                    ),
                                    Icon(
                                      _selfHostedExpanded
                                          ? Icons.expand_less_rounded
                                          : Icons.expand_more_rounded,
                                      size: 20,
                                      color: c.muted,
                                    ),
                                  ],
                                ),
                              ),
                              AnimatedSize(
                                duration: const Duration(milliseconds: 200),
                                curve: Curves.easeOutCubic,
                                child: _selfHostedExpanded
                                    ? Padding(
                                        padding: const EdgeInsets.only(top: 14),
                                        child: Column(
                                          crossAxisAlignment:
                                              CrossAxisAlignment.stretch,
                                          children: [
                                            Divider(color: c.separator, height: 1),
                                            const SizedBox(height: 14),
                                            TextField(
                                              controller: _urlController,
                                              keyboardType: TextInputType.url,
                                              decoration: InputDecoration(
                                                labelText: s.workspaceServerUrl,
                                                hintText:
                                                    s.workspaceServerUrlHint,
                                              ),
                                              onSubmitted: (_) =>
                                                  _probeSelfHosted(),
                                            ),
                                            const SizedBox(height: 10),
                                            TextField(
                                              controller: _nameController,
                                              decoration: InputDecoration(
                                                labelText: s.workspaceName,
                                                hintText: s.isZh
                                                    ? '可选，例如：家庭 NAS'
                                                    : 'Optional, e.g. Home NAS',
                                              ),
                                            ),
                                            if (_formError != null) ...[
                                              const SizedBox(height: 10),
                                              BryfoErrorBanner(
                                                message: _formError!,
                                              ),
                                            ],
                                            if (_probeResult != null) ...[
                                              const SizedBox(height: 10),
                                              _OnboardingProbeBadge(
                                                result: _probeResult!,
                                                strings: s,
                                              ),
                                            ],
                                            const SizedBox(height: 12),
                                            Wrap(
                                              spacing: 8,
                                              runSpacing: 8,
                                              children: [
                                                BryfoButton(
                                                  variant: BryfoButtonVariant
                                                      .secondary,
                                                  icon: Icons.radar_rounded,
                                                  loading: _probing,
                                                  label: _probing
                                                      ? s.workspaceProbing
                                                      : s.workspaceProbe,
                                                  onPressed: _probing
                                                      ? null
                                                      : _probeSelfHosted,
                                                ),
                                                BryfoButton(
                                                  variant:
                                                      BryfoButtonVariant.primary,
                                                  icon:
                                                      Icons.arrow_forward_rounded,
                                                  loading: _busy,
                                                  label: s.isZh
                                                      ? '连接并继续'
                                                      : 'Connect & continue',
                                                  onPressed: _busy
                                                      ? null
                                                      : _connectSelfHosted,
                                                ),
                                              ],
                                            ),
                                          ],
                                        ),
                                      )
                                    : const SizedBox.shrink(),
                              ),
                            ],
                          ),
                        ),
                      ],
                    ),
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

class _ModeCard extends StatelessWidget {
  const _ModeCard({
    required this.icon,
    required this.iconColor,
    required this.iconBg,
    required this.title,
    required this.tag,
    required this.tagTone,
    required this.description,
    required this.actionLabel,
    required this.actionVariant,
    required this.loading,
    required this.onTap,
  });

  final IconData icon;
  final Color iconColor;
  final Color iconBg;
  final String title;
  final String tag;
  final Color tagTone;
  final String description;
  final String actionLabel;
  final BryfoButtonVariant actionVariant;
  final bool loading;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return BryfoSurfaceCard(
      padding: const EdgeInsets.all(16),
      onTap: loading ? null : onTap,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Container(
            width: 40,
            height: 40,
            decoration: BoxDecoration(
              color: iconBg,
              borderRadius: BorderRadius.circular(c.buttonRadius),
              border: Border.all(
                color: tagTone.withValues(alpha: 0.35),
                width: 1,
              ),
            ),
            child: Icon(icon, size: 20, color: iconColor),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Wrap(
                  spacing: 8,
                  runSpacing: 4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Text(
                      title,
                      style: TextStyle(
                        fontSize: 14.5,
                        fontWeight: FontWeight.w600,
                        color: c.foreground,
                      ),
                    ),
                    BryfoTagPill(label: tag, tone: tagTone),
                  ],
                ),
                const SizedBox(height: 4),
                Text(
                  description,
                  style: TextStyle(
                    fontSize: 12.2,
                    height: 1.45,
                    color: c.muted,
                  ),
                ),
                const SizedBox(height: 12),
                BryfoButton(
                  variant: actionVariant,
                  compact: true,
                  loading: loading,
                  onPressed: loading ? null : onTap,
                  label: actionLabel,
                  icon: Icons.arrow_forward_rounded,
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _OnboardingProbeBadge extends StatelessWidget {
  const _OnboardingProbeBadge({
    required this.result,
    required this.strings,
  });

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
    final hasDesktopOAuth = info?.desktopCapabilities?.oauthExchange == true;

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
            Icons.verified_outlined,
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
          if (info?.deploymentMode != null && info!.deploymentMode!.isNotEmpty)
            BryfoTagPill(label: info.deploymentMode!, tone: c.success),
          if (info?.serverVersion != null && info!.serverVersion!.isNotEmpty)
            Text(
              'v${info.serverVersion}',
              style: BryfoTypography.monoMeta(
                c,
                color: c.successSoftForeground,
              ),
            ),
          BryfoTagPill(
            label: hasDesktopOAuth
                ? (strings.isZh ? '支持桌面 OAuth' : 'Desktop OAuth')
                : (strings.isZh ? '密码登录' : 'Password Login'),
            tone: c.success,
          ),
        ],
      ),
    );
  }
}
