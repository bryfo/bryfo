import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/engine/local_engine_interface.dart';
import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/network/step_up_manager.dart';
import '../../core/platform/update_checker.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';
import 'panels/account_security_panel.dart';
import 'panels/accounts_panel.dart';
import 'panels/client_settings_panel.dart';
import 'panels/labels_templates_contacts_panel.dart';
import 'panels/my_ai_and_privacy_panel.dart';
import 'panels/rules_and_privacy_panel.dart';

/// Identifiers for all panels in the Bryfo Settings Center.
enum SettingsTab {
  accounts,
  labels,
  contacts,
  templates,
  drafts,
  rules,
  ai,
  privacy,
  security,
  client,
}

/// Opens the responsive [SettingsScreen] modally on desktop (`>= 760px`) or as
/// a full-screen route on mobile (`< 760px`).
Future<void> showSettingsScreen(
  BuildContext context, {
  SettingsTab initialTab = SettingsTab.accounts,
  BryfoApiClient? apiClientOverride,
  StepUpManager? stepUpManagerOverride,
  User? currentUser,
  ValueChanged<Draft>? onResumeDraft,
  VoidCallback? onOpenMigration,
  VoidCallback? onReopenOnboarding,
  VoidCallback? onOpenAdminWeb,
  VoidCallback? onOpenBillingWeb,
  VoidCallback? onOpenSubscriptions,
  LocalEngineController? localEngine,
  Future<void> Function(int intervalMinutes, bool wifiOnly)?
      onScheduleMobileSync,
  Future<bool> Function()? onRequestMobileNotificationPerm,
  Future<UpdateCheckResult> Function()? onCheckUpdates,
  Future<bool> Function(Uri uri)? onOpenUrl,
  VoidCallback? onAccountsChanged,
  ValueChanged<User>? onUserUpdated,
  VoidCallback? onAccountDeleted,
  String currentVersion = '0.4.2',
  bool isAdmin = false,
  TargetPlatform? platformOverride,
}) {
  final width = MediaQuery.sizeOf(context).width;
  final screen = SettingsScreen(
    initialTab: initialTab,
    apiClientOverride: apiClientOverride,
    stepUpManagerOverride: stepUpManagerOverride,
    currentUser: currentUser,
    onResumeDraft: onResumeDraft,
    onOpenMigration: onOpenMigration,
    onReopenOnboarding: onReopenOnboarding,
    onOpenAdminWeb: onOpenAdminWeb,
    onOpenBillingWeb: onOpenBillingWeb,
    onOpenSubscriptions: onOpenSubscriptions,
    localEngine: localEngine,
    onScheduleMobileSync: onScheduleMobileSync,
    onRequestMobileNotificationPerm: onRequestMobileNotificationPerm,
    onCheckUpdates: onCheckUpdates,
    onOpenUrl: onOpenUrl,
    onAccountsChanged: onAccountsChanged,
    onUserUpdated: onUserUpdated,
    onAccountDeleted: onAccountDeleted,
    currentVersion: currentVersion,
    isAdmin: isAdmin,
    platformOverride: platformOverride,
  );

  if (width >= 760) {
    return showDialog<void>(
      context: context,
      barrierColor: Colors.black54,
      builder: (ctx) {
        final c = ctx.bryfo;
        final isDark = Theme.of(ctx).brightness == Brightness.dark;
        final ShapeBorder shape = switch (c.designSystem) {
          BryfoDesignSystem.liquidGlass => RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(22),
              side: BorderSide(color: c.border, width: 1.0),
            ),
          BryfoDesignSystem.miuix => bryfoSquircleShape(26),
          BryfoDesignSystem.md3e => RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(28),
            ),
        };
        final List<BoxShadow> shadows = switch (c.designSystem) {
          BryfoDesignSystem.liquidGlass => <BoxShadow>[
              BoxShadow(
                color: Colors.black.withValues(alpha: isDark ? 0.46 : 0.12),
                blurRadius: 30,
                offset: const Offset(0, 12),
              ),
              BoxShadow(
                color: Colors.black.withValues(alpha: isDark ? 0.24 : 0.04),
                blurRadius: 6,
                offset: const Offset(0, 2),
              ),
            ],
          BryfoDesignSystem.miuix => <BoxShadow>[
              BoxShadow(
                color: Colors.black.withValues(alpha: isDark ? 0.56 : 0.16),
                blurRadius: 36,
                offset: const Offset(0, 16),
              ),
            ],
          BryfoDesignSystem.md3e => <BoxShadow>[
              BoxShadow(
                color: c.shadowColor.withValues(alpha: isDark ? 0.48 : 0.18),
                blurRadius: 28,
                offset: const Offset(0, 12),
              ),
            ],
        };
        final modalBg = switch (c.designSystem) {
          BryfoDesignSystem.liquidGlass => c.background,
          BryfoDesignSystem.miuix => c.background,
          BryfoDesignSystem.md3e => c.surfaceSecondary,
        };
        return Dialog(
          backgroundColor: Colors.transparent,
          elevation: 0,
          insetPadding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 1080, maxHeight: 740),
            child: DecoratedBox(
              decoration: ShapeDecoration(
                color: modalBg,
                shape: shape,
                shadows: shadows,
              ),
              child: ClipPath(
                clipper: ShapeBorderClipper(shape: shape),
                child: screen,
              ),
            ),
          ),
        );
      },
    );
  }

  return Navigator.of(context).push<void>(
    MaterialPageRoute<void>(builder: (_) => screen),
  );
}

/// Complete responsive Settings Center for Bryfo's 5-platform Flutter client.
///
/// - Desktop (`>= 760px`): 2-column layout with a 228px grouped navigation rail.
/// - Mobile (`< 760px`): Categorized menu pushing individual panel routes.
class SettingsScreen extends ConsumerStatefulWidget {
  const SettingsScreen({
    super.key,
    this.initialTab = SettingsTab.accounts,
    this.apiClientOverride,
    this.stepUpManagerOverride,
    this.currentUser,
    this.onResumeDraft,
    this.onOpenMigration,
    this.onReopenOnboarding,
    this.onOpenAdminWeb,
    this.onOpenBillingWeb,
    this.onOpenSubscriptions,
    this.localEngine,
    this.onScheduleMobileSync,
    this.onRequestMobileNotificationPerm,
    this.onCheckUpdates,
    this.onOpenUrl,
    this.onAccountsChanged,
    this.onUserUpdated,
    this.onAccountDeleted,
    this.currentVersion = '0.4.2',
    this.isAdmin = false,
    this.platformOverride,
    this.strings,
  });

  final SettingsTab initialTab;
  final BryfoApiClient? apiClientOverride;
  final StepUpManager? stepUpManagerOverride;
  final User? currentUser;
  final ValueChanged<Draft>? onResumeDraft;
  final VoidCallback? onOpenMigration;
  final VoidCallback? onReopenOnboarding;
  final VoidCallback? onOpenAdminWeb;
  final VoidCallback? onOpenBillingWeb;
  final VoidCallback? onOpenSubscriptions;
  final LocalEngineController? localEngine;
  final Future<void> Function(int intervalMinutes, bool wifiOnly)?
      onScheduleMobileSync;
  final Future<bool> Function()? onRequestMobileNotificationPerm;
  final Future<UpdateCheckResult> Function()? onCheckUpdates;
  final Future<bool> Function(Uri uri)? onOpenUrl;
  final VoidCallback? onAccountsChanged;
  final ValueChanged<User>? onUserUpdated;
  final VoidCallback? onAccountDeleted;
  final String currentVersion;
  final bool isAdmin;
  final TargetPlatform? platformOverride;
  final AppStrings? strings;

  @override
  ConsumerState<SettingsScreen> createState() => _SettingsScreenState();
}

class _NavItem {
  const _NavItem({
    required this.tab,
    required this.icon,
    required this.label,
  });

  final SettingsTab tab;
  final IconData icon;
  final String label;
}

class _NavGroup {
  const _NavGroup({required this.title, required this.items});

  final String title;
  final List<_NavItem> items;
}

class _SettingsScreenState extends ConsumerState<SettingsScreen> {
  late SettingsTab _activeTab;

  @override
  void initState() {
    super.initState();
    _activeTab = widget.initialTab;
  }

  List<_NavGroup> _groups(AppStrings s, bool hasApi) {
    return [
      if (hasApi)
        _NavGroup(
          title: s.isZh ? '邮件与 AI' : 'Mail & AI',
          items: [
            _NavItem(
              tab: SettingsTab.accounts,
              icon: Icons.mark_email_read_outlined,
              label: s.settingsTabAccounts,
            ),
            _NavItem(
              tab: SettingsTab.labels,
              icon: Icons.label_outline_rounded,
              label: s.manageLabels,
            ),
            _NavItem(
              tab: SettingsTab.contacts,
              icon: Icons.people_outline_rounded,
              label: s.isZh ? '联系人' : 'Contacts',
            ),
            _NavItem(
              tab: SettingsTab.templates,
              icon: Icons.article_outlined,
              label: s.settingsTabTemplates,
            ),
            _NavItem(
              tab: SettingsTab.drafts,
              icon: Icons.drafts_outlined,
              label: s.isZh ? '草稿与定时' : 'Drafts & Scheduled',
            ),
            _NavItem(
              tab: SettingsTab.rules,
              icon: Icons.rule_rounded,
              label: s.settingsTabRules,
            ),
            _NavItem(
              tab: SettingsTab.ai,
              icon: Icons.auto_awesome_outlined,
              label: s.settingsTabAi,
            ),
          ],
        ),
      if (hasApi)
        _NavGroup(
          title: s.isZh ? '账号与安全' : 'Account & Security',
          items: [
            _NavItem(
              tab: SettingsTab.privacy,
              icon: Icons.privacy_tip_outlined,
              label: s.settingsTabPrivacy,
            ),
            _NavItem(
              tab: SettingsTab.security,
              icon: Icons.shield_outlined,
              label: s.isZh ? '安全、设备与 MCP' : 'Security & MCP',
            ),
          ],
        ),
      _NavGroup(
        title: s.isZh ? '应用与本地引擎' : 'App & Local Engine',
        items: [
          _NavItem(
            tab: SettingsTab.client,
            icon: Icons.tune_rounded,
            label: s.settingsTabClient,
          ),
        ],
      ),
    ];
  }

  Widget _buildPanel(
    SettingsTab tab,
    BryfoApiClient? apiClient,
    StepUpManager? stepUpManager,
    AppStrings s,
  ) {
    if (tab == SettingsTab.client || apiClient == null) {
      return ClientSettingsPanel(
        localEngine: widget.localEngine,
        onOpenMigration: widget.onOpenMigration,
        onReopenOnboarding: widget.onReopenOnboarding,
        onScheduleMobileSync: widget.onScheduleMobileSync,
        onRequestMobileNotificationPerm: widget.onRequestMobileNotificationPerm,
        onCheckUpdates: widget.onCheckUpdates,
        onOpenUrl: widget.onOpenUrl,
        currentVersion: widget.currentVersion,
        platformOverride: widget.platformOverride,
        strings: s,
        initiallyExpandAdvanced: false,
      );
    }

    return switch (tab) {
      SettingsTab.accounts => AccountsSettingsPanel(
          apiClient: apiClient,
          onAccountsChanged: widget.onAccountsChanged,
          onOpenUrl: widget.onOpenUrl,
          strings: s,
        ),
      SettingsTab.labels => LabelsSettingsPanel(
          apiClient: apiClient,
          strings: s,
        ),
      SettingsTab.contacts => ContactsSettingsPanel(
          apiClient: apiClient,
          strings: s,
        ),
      SettingsTab.templates => TemplatesSettingsPanel(
          apiClient: apiClient,
          strings: s,
        ),
      SettingsTab.drafts => DraftsAndScheduledPanel(
          apiClient: apiClient,
          onResumeDraft: widget.onResumeDraft,
          strings: s,
        ),
      SettingsTab.rules => RulesAndPrivacyPanel(
          apiClient: apiClient,
          strings: s,
        ),
      SettingsTab.ai => MyAISettingsPanel(
          apiClient: apiClient,
          strings: s,
        ),
      SettingsTab.privacy => PersonalPrivacyPanel(
          apiClient: apiClient,
          strings: s,
        ),
      SettingsTab.security => AccountSecurityPanel(
          apiClient: apiClient,
          stepUpManager: stepUpManager,
          currentUser: widget.currentUser,
          onUserUpdated: widget.onUserUpdated,
          onAccountDeleted: widget.onAccountDeleted,
          strings: s,
        ),
      SettingsTab.client => const SizedBox.shrink(),
    };
  }

  void _pushMobilePanel(_NavItem item, BryfoApiClient? apiClient,
      StepUpManager? stepUpManager, AppStrings s) {
    Navigator.of(context).push<void>(
      MaterialPageRoute<void>(
        builder: (ctx) => Scaffold(
          appBar: AppBar(title: Text(item.label)),
          body: _buildPanel(item.tab, apiClient, stepUpManager, s),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final apiClient = widget.apiClientOverride ?? ref.watch(apiClientProvider);
    final stepUpManager =
        widget.stepUpManagerOverride ?? ref.watch(stepUpManagerProvider);
    final hasApi = apiClient != null;
    final groups = _groups(s, hasApi);
    final effectiveTab =
        hasApi ? _activeTab : SettingsTab.client;
    final showAdminLink =
        widget.onOpenAdminWeb != null && (widget.isAdmin || (widget.currentUser?.isAdmin ?? false));

    return LayoutBuilder(
      builder: (context, constraints) {
        final isDesktop = constraints.maxWidth >= 760;

        if (!isDesktop) {
          return Scaffold(
            backgroundColor: c.background,
            appBar: AppBar(title: Text(s.settingsTitle)),
            body: ListView(
              padding: const EdgeInsets.all(14),
              children: [
                for (final group in groups) ...[
                  Padding(
                    padding: const EdgeInsets.fromLTRB(8, 12, 8, 6),
                    child: Text(
                      group.title,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ),
                  BryfoSurfaceCard(
                    secondary: true,
                    padding: const EdgeInsets.symmetric(vertical: 4),
                    child: Material(
                      type: MaterialType.transparency,
                      child: Column(
                        children: [
                          for (var i = 0; i < group.items.length; i++) ...[
                            ListTile(
                              leading: Icon(group.items[i].icon,
                                  size: 20, color: c.foreground),
                              title: Text(
                                group.items[i].label,
                                style: TextStyle(
                                  fontSize: 13.5,
                                  fontWeight: FontWeight.w500,
                                  color: c.foreground,
                                ),
                              ),
                              trailing: Icon(Icons.chevron_right_rounded,
                                  size: 18, color: c.muted),
                              onTap: () => _pushMobilePanel(
                                group.items[i],
                                apiClient,
                                stepUpManager,
                                s,
                              ),
                            ),
                            if (i < group.items.length - 1)
                              Divider(height: 1, indent: 48, color: c.separator),
                          ],
                        ],
                      ),
                    ),
                  ),
                ],
                if (showAdminLink ||
                    widget.onOpenBillingWeb != null ||
                    widget.onOpenSubscriptions != null) ...[
                  const SizedBox(height: 14),
                  _buildExternalLinks(c, s, showAdminLink),
                ],
              ],
            ),
          );
        }

        // Desktop 2-column layout (228px left nav rail)
        final system = c.designSystem;
        final isMd3e = system == BryfoDesignSystem.md3e;
        final isMiuix = system == BryfoDesignSystem.miuix;
        final railBg = isMiuix
            ? c.background
            : isMd3e
                ? c.surfaceSecondary
                : c.surfaceSecondary;
        final contentBg = isMiuix ? c.background : c.surface;

        return Scaffold(
          backgroundColor: isMd3e ? c.surfaceSecondary : c.background,
          body: Row(
            children: [
              Container(
                width: 228,
                decoration: BoxDecoration(
                  color: railBg,
                  border: c.borderlessCards
                      ? null
                      : Border(
                          right: BorderSide(color: c.separator, width: 1),
                        ),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Padding(
                      padding: const EdgeInsets.fromLTRB(16, 16, 12, 10),
                      child: Row(
                        children: [
                          Expanded(
                            child: Text(
                              s.settingsTitle,
                              style: TextStyle(
                                fontSize: 16,
                                fontWeight: FontWeight.w600,
                                color: c.foreground,
                              ),
                            ),
                          ),
                          IconButton(
                            tooltip: s.close,
                            iconSize: 18,
                            visualDensity: VisualDensity.compact,
                            onPressed: () => Navigator.of(context).maybePop(),
                            icon: const Icon(Icons.close_rounded),
                          ),
                        ],
                      ),
                    ),
                    Expanded(
                      child: ListView(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 10,
                          vertical: 4,
                        ),
                        children: [
                          for (final group in groups) ...[
                            Padding(
                              padding:
                                  const EdgeInsets.fromLTRB(10, 12, 10, 4),
                              child: Text(
                                group.title,
                                style: BryfoTypography.metaCaption(c),
                              ),
                            ),
                            for (final item in group.items)
                              _DesktopNavTile(
                                item: item,
                                active: item.tab == effectiveTab,
                                onTap: () =>
                                    setState(() => _activeTab = item.tab),
                              ),
                          ],
                        ],
                      ),
                    ),
                    if (showAdminLink ||
                        widget.onOpenBillingWeb != null ||
                        widget.onOpenSubscriptions != null) ...[
                      Divider(height: 1, color: c.separator),
                      Padding(
                        padding: const EdgeInsets.all(10),
                        child: _buildExternalLinks(c, s, showAdminLink),
                      ),
                    ],
                  ],
                ),
              ),
              Expanded(
                child: Container(
                  color: contentBg,
                  child: _buildPanel(
                    effectiveTab,
                    apiClient,
                    stepUpManager,
                    s,
                  ),
                ),
              ),
            ],
          ),
        );
      },
    );
  }

  Widget _buildExternalLinks(
    BryfoColors c,
    AppStrings s,
    bool showAdminLink,
  ) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (widget.onOpenSubscriptions != null)
          BryfoButton(
            variant: BryfoButtonVariant.ghost,
            compact: true,
            icon: Icons.mark_email_unread_outlined,
            onPressed: widget.onOpenSubscriptions,
            label: s.subscriptionsTitle,
          ),
        if (widget.onOpenBillingWeb != null)
          BryfoButton(
            variant: BryfoButtonVariant.ghost,
            compact: true,
            icon: Icons.credit_card_outlined,
            onPressed: widget.onOpenBillingWeb,
            label: s.openBillingInBrowser,
          ),
        if (showAdminLink)
          BryfoButton(
            variant: BryfoButtonVariant.ghost,
            compact: true,
            icon: Icons.admin_panel_settings_outlined,
            onPressed: widget.onOpenAdminWeb,
            label: s.openAdminInBrowser,
          ),
      ],
    );
  }
}

class _DesktopNavTile extends StatelessWidget {
  const _DesktopNavTile({
    required this.item,
    required this.active,
    required this.onTap,
  });

  final _NavItem item;
  final bool active;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final system = c.designSystem;
    final isMd3e = system == BryfoDesignSystem.md3e;
    final isMiuix = system == BryfoDesignSystem.miuix;
    final radius = BorderRadius.circular(
      isMd3e ? 999.0 : (isMiuix ? 12.0 : 10.0),
    );
    final duration = BryfoMotion.durationFor(system);
    final curve = BryfoMotion.curveFor(system);

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 1.5),
      child: Material(
        color: active ? c.activePillBg : Colors.transparent,
        shape: RoundedRectangleBorder(
          borderRadius: radius,
          side: active && !c.borderlessCards
              ? BorderSide(color: c.activePillBorder, width: 1.0)
              : BorderSide.none,
        ),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          borderRadius: radius,
          child: SizedBox(
            height: isMd3e ? 40 : 36,
            child: Row(
              children: [
                if (!isMd3e)
                  AnimatedContainer(
                    duration: duration,
                    curve: curve,
                    width: 3,
                    height: active ? 18 : 0,
                    decoration: BoxDecoration(
                      color: c.accent,
                      borderRadius: BorderRadius.circular(2),
                    ),
                  ),
                SizedBox(width: isMd3e ? 14 : 9),
                Icon(
                  item.icon,
                  size: isMd3e ? 18 : 16,
                  color: active ? c.accentSoftForeground : c.muted,
                ),
                const SizedBox(width: 9),
                Expanded(
                  child: Text(
                    item.label,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: active ? FontWeight.w600 : FontWeight.w400,
                      color: active
                          ? (isMd3e ? c.accentSoftForeground : c.foreground)
                          : c.foreground.withValues(alpha: 0.85),
                    ),
                  ),
                ),
                const SizedBox(width: 10),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
