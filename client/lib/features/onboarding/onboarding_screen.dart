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

/// First-run (or reopened) 3-mode workspace selector with a live
/// 3-Design-System switcher (`Liquid Glass` / `MIUIX` / `MD3E`):
/// 1. Standalone Local Mode (`local-first`)
/// 2. Bryfo Official Cloud (`app.bryfo.com`)
/// 3. Expandable Self-Hosted Instance (`NAS / Docker`) with live probe & TOFU TLS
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

  Brightness _effectiveBrightness(ThemeMode mode, BuildContext context) {
    return switch (mode) {
      ThemeMode.light => Brightness.light,
      ThemeMode.dark => Brightness.dark,
      ThemeMode.system => MediaQuery.maybePlatformBrightnessOf(context) ??
          Theme.of(context).brightness,
    };
  }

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
    final settings = ref.watch(clientSettingsProvider);
    final settingsNotifier = ref.read(clientSettingsProvider.notifier);
    final lang = _effectiveLang(settings, context);
    final s = AppStrings.forLangCode(lang);
    final themeMode = _parseThemeMode(settings.themeMode);
    final designSystem = BryfoDesignSystem.fromKey(settings.designSystem);
    final glassMode = LiquidGlassMode.fromKey(settings.liquidGlassMode);
    final brightness = _effectiveBrightness(themeMode, context);

    final liveTheme = BryfoThemes.buildForDesignSystem(
      designSystem,
      brightness,
      liquidGlassMode: glassMode,
    );

    return AnimatedTheme(
      data: liveTheme,
      duration: BryfoMotion.durationFor(designSystem),
      curve: BryfoMotion.curveFor(designSystem),
      child: Builder(
        builder: (themedCtx) {
          final c = themedCtx.bryfo;
          final isDark = brightness == Brightness.dark;
          final isMd3e = designSystem == BryfoDesignSystem.md3e;
          final isGlass = designSystem == BryfoDesignSystem.liquidGlass;
          final cardGap = isMd3e ? 4.0 : 10.0;

          final bodyContent = Column(
            children: [
              // Clean minimal top bar
              Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 16,
                  vertical: 8,
                ),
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
                    const Spacer(),
                    BryfoAdaptiveSegmented<ThemeMode>(
                      compact: true,
                      value: themeMode,
                      onChanged: (mode) {
                        settingsNotifier.updateWith(
                          (cur) => cur.copyWith(themeMode: mode.name),
                        );
                      },
                      options: [
                        BryfoSegmentOption<ThemeMode>(
                          value: ThemeMode.light,
                          label: '',
                          icon: Icons.light_mode_outlined,
                          tooltip: s.themeLight,
                        ),
                        BryfoSegmentOption<ThemeMode>(
                          value: ThemeMode.dark,
                          label: '',
                          icon: Icons.dark_mode_outlined,
                          tooltip: s.themeDark,
                        ),
                        BryfoSegmentOption<ThemeMode>(
                          value: ThemeMode.system,
                          label: '',
                          icon: Icons.desktop_windows_outlined,
                          tooltip: s.themeSystem,
                        ),
                      ],
                    ),
                    const SizedBox(width: 8),
                    _LangToggleButton(
                      isZh: s.isZh,
                      tooltip: s.languageLabel,
                      onTap: () {
                        settingsNotifier.updateWith(
                          (cur) => cur.copyWith(
                            lang: s.isZh ? 'en' : 'zh-CN',
                          ),
                        );
                      },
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
              if (isGlass) Divider(color: c.separator, height: 1),
              Expanded(
                child: Center(
                  child: SingleChildScrollView(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 20,
                      vertical: 16,
                    ),
                    child: ConstrainedBox(
                      constraints: const BoxConstraints(maxWidth: 640),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Text(
                            s.onboardingHeroTitle,
                            textAlign: TextAlign.center,
                            style: TextStyle(
                              fontSize: isMd3e ? 24 : 22,
                              fontWeight: FontWeight.w700,
                              color: c.foreground,
                              letterSpacing: -0.5,
                              height: 1.15,
                            ),
                          ),
                          const SizedBox(height: 5),
                          Text(
                            s.onboardingHeroSubtitle,
                            textAlign: TextAlign.center,
                            style: TextStyle(
                              fontSize: 13,
                              color: c.muted,
                              height: 1.35,
                            ),
                          ),
                          const SizedBox(height: 18),
                          // Mode 1: Local
                          _NativeModeCard(
                            index: 0,
                            count: 3,
                            icon: Icons.devices_rounded,
                            iconColor: c.successSoftForeground,
                            iconBg: c.successSoft,
                            title: s.workspaceLocalTitle,
                            tag: 'local-first',
                            tagTone: c.success,
                            description: s.onboardingLocalDesc,
                            actionLabel:
                                s.isZh ? '进入本地模式' : 'Start Local Mode',
                            actionVariant: BryfoButtonVariant.primary,
                            loading: _busy,
                            onTap: _selectLocal,
                          ),
                          SizedBox(height: cardGap),
                          // Mode 2: Official Cloud
                          _NativeModeCard(
                            index: 1,
                            count: 3,
                            icon: Icons.cloud_outlined,
                            iconColor: c.accentSoftForeground,
                            iconBg: c.accentSoft,
                            title: s.workspaceCloudTitle,
                            tag: 'app.bryfo.com',
                            tagTone: c.accent,
                            description: s.onboardingCloudDesc,
                            actionLabel:
                                s.isZh ? '连接官方云端' : 'Connect to Cloud',
                            actionVariant: BryfoButtonVariant.secondary,
                            loading: _busy,
                            onTap: _selectCloud,
                          ),
                          SizedBox(height: cardGap),
                          // Mode 3: Expandable Self-Hosted
                          _NativeSurfaceContainer(
                            index: 2,
                            count: 3,
                            padding: const EdgeInsets.all(14),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                InkWell(
                                  borderRadius:
                                      BorderRadius.circular(c.buttonRadius),
                                  onTap: () => setState(
                                    () => _selfHostedExpanded =
                                        !_selfHostedExpanded,
                                  ),
                                  child: Row(
                                    children: [
                                      _ModeIconBadge(
                                        icon: Icons.dns_outlined,
                                        color: c.foreground,
                                        background: c.surfaceContainer,
                                      ),
                                      const SizedBox(width: 12),
                                      Expanded(
                                        child: Column(
                                          crossAxisAlignment:
                                              CrossAxisAlignment.start,
                                          children: [
                                            Wrap(
                                              spacing: 8,
                                              runSpacing: 4,
                                              crossAxisAlignment:
                                                  WrapCrossAlignment.center,
                                              children: [
                                                Text(
                                                  s.workspaceSelfHostedTitle,
                                                  style: TextStyle(
                                                    fontSize: 14.5,
                                                    fontWeight: FontWeight.w600,
                                                    color: c.foreground,
                                                  ),
                                                ),
                                                const BryfoTagPill(
                                                  label: 'NAS / Docker',
                                                ),
                                              ],
                                            ),
                                            const SizedBox(height: 2),
                                            Text(
                                              s.onboardingSelfHostedDesc,
                                              style: TextStyle(
                                                fontSize: 12.2,
                                                color: c.muted,
                                                height: 1.35,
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
                                  duration:
                                      BryfoMotion.durationFor(designSystem),
                                  curve: BryfoMotion.curveFor(designSystem),
                                  child: _selfHostedExpanded
                                      ? Padding(
                                          padding:
                                              const EdgeInsets.only(top: 14),
                                          child: Column(
                                            crossAxisAlignment:
                                                CrossAxisAlignment.stretch,
                                            children: [
                                              Divider(
                                                color: c.separator,
                                                height: 1,
                                              ),
                                              const SizedBox(height: 14),
                                              TextField(
                                                controller: _urlController,
                                                keyboardType:
                                                    TextInputType.url,
                                                decoration: InputDecoration(
                                                  labelText:
                                                      s.workspaceServerUrl,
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
                                                    variant: BryfoButtonVariant
                                                        .primary,
                                                    icon: Icons
                                                        .arrow_forward_rounded,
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
          );

          return Scaffold(
            backgroundColor: c.background,
            body: DecoratedBox(
              decoration: isGlass
                  ? BoxDecoration(
                      gradient: RadialGradient(
                        center: const Alignment(-0.5, -0.7),
                        radius: 1.35,
                        colors: <Color>[
                          isDark
                              ? const Color(0xFF1A2540).withValues(alpha: 0.45)
                              : const Color(0xFFE0EBFF).withValues(alpha: 0.65),
                          c.background,
                        ],
                      ),
                    )
                  : BoxDecoration(color: c.background),
              child: SafeArea(child: bodyContent),
            ),
          );
        },
      ),
    );
  }
}

class _LangToggleButton extends StatelessWidget {
  const _LangToggleButton({
    required this.isZh,
    required this.tooltip,
    required this.onTap,
  });

  final bool isZh;
  final String tooltip;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final radius = switch (c.designSystem) {
      BryfoDesignSystem.liquidGlass => 999.0,
      BryfoDesignSystem.miuix => 12.0,
      BryfoDesignSystem.md3e => 999.0,
    };
    return Tooltip(
      message: tooltip,
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(radius),
        child: Container(
          height: 30,
          padding: const EdgeInsets.symmetric(horizontal: 10),
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: c.surfaceContainer,
            borderRadius: BorderRadius.circular(radius),
            border: c.borderlessCards
                ? null
                : Border.all(color: c.border, width: 0.8),
          ),
          child: Text(
            isZh ? 'EN' : '中',
            style: TextStyle(
              fontSize: 11.5,
              fontWeight: FontWeight.w600,
              color: c.foreground,
            ),
          ),
        ),
      ),
    );
  }
}

class _NativeSurfaceContainer extends StatelessWidget {
  const _NativeSurfaceContainer({
    required this.index,
    required this.count,
    required this.padding,
    required this.child,
    this.onTap,
  });

  final int index;
  final int count;
  final EdgeInsetsGeometry padding;
  final Widget child;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final system = c.designSystem;
    final duration = BryfoMotion.durationFor(system);
    final curve = BryfoMotion.curveFor(system);

    final ShapeBorder shape = switch (system) {
      BryfoDesignSystem.liquidGlass => RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(22),
          side: BorderSide(color: c.border, width: 1.0),
        ),
      BryfoDesignSystem.miuix => bryfoSquircleShape(20),
      BryfoDesignSystem.md3e => RoundedRectangleBorder(
          borderRadius: bryfoConnectedCardRadius(
            system: system,
            index: index,
            count: count,
            outer: 24,
            inner: 8,
          ),
        ),
    };

    final shadows = switch (system) {
      BryfoDesignSystem.liquidGlass => <BoxShadow>[
          BoxShadow(
            color: Colors.black.withValues(alpha: isDark ? 0.24 : 0.04),
            blurRadius: 14,
            offset: const Offset(0, 4),
          ),
        ],
      BryfoDesignSystem.miuix => isDark
          ? const <BoxShadow>[]
          : <BoxShadow>[
              BoxShadow(
                color: Colors.black.withValues(alpha: 0.03),
                blurRadius: 10,
                offset: const Offset(0, 2),
              ),
            ],
      BryfoDesignSystem.md3e => const <BoxShadow>[],
    };

    final fillColor = system == BryfoDesignSystem.md3e
        ? (index == 0 ? c.surface : c.surfaceContainer.withValues(alpha: 0.85))
        : c.surface;

    final inner = Padding(padding: padding, child: child);

    return AnimatedContainer(
      duration: duration,
      curve: curve,
      decoration: ShapeDecoration(
        color: fillColor,
        shape: shape,
        shadows: shadows,
      ),
      child: Material(
        color: Colors.transparent,
        shape: shape,
        clipBehavior: Clip.antiAlias,
        child: onTap == null ? inner : InkWell(onTap: onTap, child: inner),
      ),
    );
  }
}

class _ModeIconBadge extends StatelessWidget {
  const _ModeIconBadge({
    required this.icon,
    required this.color,
    required this.background,
  });

  final IconData icon;
  final Color color;
  final Color background;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final ShapeBorder shape = switch (c.designSystem) {
      BryfoDesignSystem.liquidGlass => RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(13),
        ),
      BryfoDesignSystem.miuix => bryfoSquircleShape(13),
      BryfoDesignSystem.md3e => RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(16),
        ),
    };
    return Container(
      width: 40,
      height: 40,
      decoration: ShapeDecoration(
        color: background,
        shape: shape,
      ),
      child: Icon(icon, size: 20, color: color),
    );
  }
}

class _NativeModeCard extends StatelessWidget {
  const _NativeModeCard({
    required this.index,
    required this.count,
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

  final int index;
  final int count;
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
    return _NativeSurfaceContainer(
      index: index,
      count: count,
      padding: const EdgeInsets.all(14),
      onTap: loading ? null : onTap,
      child: LayoutBuilder(
        builder: (context, constraints) {
          final wide = constraints.maxWidth >= 460;
          final header = Column(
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
              const SizedBox(height: 3),
              Text(
                description,
                style: TextStyle(
                  fontSize: 12.2,
                  height: 1.4,
                  color: c.muted,
                ),
              ),
            ],
          );

          final cta = BryfoButton(
            variant: actionVariant,
            compact: true,
            loading: loading,
            onPressed: loading ? null : onTap,
            label: actionLabel,
            icon: Icons.arrow_forward_rounded,
          );

          if (wide) {
            return Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                _ModeIconBadge(
                  icon: icon,
                  color: iconColor,
                  background: iconBg,
                ),
                const SizedBox(width: 12),
                Expanded(child: header),
                const SizedBox(width: 12),
                cta,
              ],
            );
          }

          return Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _ModeIconBadge(
                icon: icon,
                color: iconColor,
                background: iconBg,
              ),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    header,
                    const SizedBox(height: 10),
                    cta,
                  ],
                ),
              ),
            ],
          );
        },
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
