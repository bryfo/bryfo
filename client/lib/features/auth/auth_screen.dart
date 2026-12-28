import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';
import 'auth_controller.dart';

enum _AuthTab { login, register, forgot }

/// Compact, 5-skin-aligned authentication screen obeying `DESIGN.md`:
/// - Top bar with clickable workspace switcher badge + `ThemeSkinPicker`
/// - Tabbed Sign In / Register + Forgot/Reset Password flow
/// - TOTP 2FA / Recovery Code challenge step
/// - OIDC SSO PKCE browser button (when enabled)
/// - Turnstile browser-completion handoff for register / forgot-password
/// - Maintenance banner & emergency read-only alerts from [AuthProvidersInfo]
class AuthScreen extends ConsumerStatefulWidget {
  const AuthScreen({
    super.key,
    this.onSwitchWorkspace,
    this.launchUrlOverride,
  });

  final VoidCallback? onSwitchWorkspace;
  final Future<bool> Function(Uri url)? launchUrlOverride;

  @override
  ConsumerState<AuthScreen> createState() => _AuthScreenState();
}

class _AuthScreenState extends ConsumerState<AuthScreen> {
  final TextEditingController _emailCtrl = TextEditingController();
  final TextEditingController _passwordCtrl = TextEditingController();
  final TextEditingController _confirmPasswordCtrl = TextEditingController();
  final TextEditingController _displayNameCtrl = TextEditingController();
  final TextEditingController _inviteCtrl = TextEditingController();
  final TextEditingController _verifyCodeCtrl = TextEditingController();
  final TextEditingController _totpCtrl = TextEditingController();
  final TextEditingController _resetCodeCtrl = TextEditingController();
  final TextEditingController _newPasswordCtrl = TextEditingController();

  _AuthTab _tab = _AuthTab.login;
  bool _obscurePassword = true;
  bool _useRecoveryCode = false;
  bool _resetCodeSent = false;
  String? _localNotice;
  String? _localError;

  @override
  void dispose() {
    _emailCtrl.dispose();
    _passwordCtrl.dispose();
    _confirmPasswordCtrl.dispose();
    _displayNameCtrl.dispose();
    _inviteCtrl.dispose();
    _verifyCodeCtrl.dispose();
    _totpCtrl.dispose();
    _resetCodeCtrl.dispose();
    _newPasswordCtrl.dispose();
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

  bool _canShowRegister(AuthProvidersInfo? providers) {
    if (providers == null) return true;
    if (providers.inviteAndOidcRegisterPaused) return false;
    return providers.openRegistration ||
        providers.deploymentMode == 'self_hosted';
  }

  Future<void> _openBrowserPath(String path) async {
    final ws = ref.read(activeWorkspaceProvider);
    if (ws == null) return;
    final cleanBase = ws.baseUrl.endsWith('/')
        ? ws.baseUrl.substring(0, ws.baseUrl.length - 1)
        : ws.baseUrl;
    final uri = Uri.parse('$cleanBase$path');
    if (widget.launchUrlOverride != null) {
      await widget.launchUrlOverride!(uri);
    } else {
      await launchUrl(uri, mode: LaunchMode.externalApplication);
    }
  }

  Future<void> _submitLogin(AppStrings s) async {
    setState(() {
      _localError = null;
      _localNotice = null;
    });
    final email = _emailCtrl.text.trim();
    final password = _passwordCtrl.text;
    if (email.isEmpty || password.isEmpty) {
      setState(() => _localError = s.translateErrorCode('INVALID_CREDENTIALS', ''));
      return;
    }
    await ref.read(authControllerProvider.notifier).loginWithPassword(
          email,
          password,
        );
  }

  Future<void> _submitTotp(AppStrings s) async {
    setState(() {
      _localError = null;
      _localNotice = null;
    });
    final code = _totpCtrl.text.trim();
    if (code.isEmpty) {
      setState(() => _localError = s.totpSubtitle);
      return;
    }
    final ok = await ref
        .read(authControllerProvider.notifier)
        .verifyTotpChallenge(code);
    if (ok && mounted) {
      _totpCtrl.clear();
    }
  }

  Future<void> _submitRegister(AppStrings s, AuthProvidersInfo? providers) async {
    setState(() {
      _localError = null;
      _localNotice = null;
    });
    final email = _emailCtrl.text.trim();
    final name = _displayNameCtrl.text.trim();
    final password = _passwordCtrl.text;
    final confirm = _confirmPasswordCtrl.text;

    if (email.isEmpty || password.isEmpty) {
      setState(
        () => _localError =
            s.isZh ? '请填写邮箱和密码。' : 'Email and password are required.',
      );
      return;
    }
    if (password != confirm) {
      setState(
        () => _localError =
            s.isZh ? '两次输入的密码不一致。' : 'Passwords do not match.',
      );
      return;
    }

    await ref.read(authControllerProvider.notifier).register(
          email: email,
          displayName: name.isNotEmpty ? name : email.split('@').first,
          password: password,
          inviteCode: _inviteCtrl.text.trim(),
          verificationCode: _verifyCodeCtrl.text.trim().isEmpty
              ? null
              : _verifyCodeCtrl.text.trim(),
        );
  }

  Future<void> _sendRegisterCode(AppStrings s) async {
    final email = _emailCtrl.text.trim();
    if (email.isEmpty) {
      setState(() => _localError = s.emailPlaceholder);
      return;
    }
    setState(() {
      _localError = null;
      _localNotice = null;
    });
    final ok = await ref
        .read(authControllerProvider.notifier)
        .sendVerificationCode(email: email, purpose: 'register');
    if (ok && mounted) {
      setState(
        () => _localNotice = s.isZh
            ? '验证码已发送，请查收邮箱。'
            : 'Verification code sent to your email.',
      );
    }
  }

  Future<void> _sendResetCode(AppStrings s) async {
    final email = _emailCtrl.text.trim();
    if (email.isEmpty) {
      setState(() => _localError = s.emailPlaceholder);
      return;
    }
    setState(() {
      _localError = null;
      _localNotice = null;
    });
    final ok = await ref
        .read(authControllerProvider.notifier)
        .forgotPassword(email: email);
    if (ok && mounted) {
      setState(() {
        _resetCodeSent = true;
        _localNotice = s.isZh
            ? '重置验证码已发送，请查收邮箱。'
            : 'Password reset code sent to your email.';
      });
    }
  }

  Future<void> _submitResetPassword(AppStrings s) async {
    final email = _emailCtrl.text.trim();
    final code = _resetCodeCtrl.text.trim();
    final nextPassword = _newPasswordCtrl.text;
    if (email.isEmpty || code.isEmpty || nextPassword.isEmpty) {
      setState(
        () => _localError = s.isZh
            ? '请填写邮箱、验证码和新密码。'
            : 'Email, code, and new password are required.',
      );
      return;
    }
    final ok = await ref.read(authControllerProvider.notifier).resetPassword(
          email: email,
          code: code,
          newPassword: nextPassword,
        );
    if (ok && mounted) {
      _resetCodeCtrl.clear();
      _newPasswordCtrl.clear();
      setState(() {
        _tab = _AuthTab.login;
        _resetCodeSent = false;
        _localError = null;
        _localNotice = s.isZh
            ? '密码已重置，请使用新密码登录。'
            : 'Password reset successfully. Sign in with your new password.';
      });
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

    final authState = ref.watch(authControllerProvider);
    final workspace = ref.watch(activeWorkspaceProvider);
    final providers = authState.providers;
    final showRegister = _canShowRegister(providers);

    final effectiveTab =
        (_tab == _AuthTab.register && !showRegister) ? _AuthTab.login : _tab;

    final displayError = _localError ??
        (authState.errorMessage != null && authState.errorMessage!.isNotEmpty
            ? s.translateErrorCode(authState.errorCode, authState.errorMessage!)
            : null);

    return Scaffold(
      backgroundColor: c.background,
      body: SafeArea(
        child: Column(
          children: [
            // Compact top bar with workspace badge & ThemeSkinPicker
            Container(
              height: 52,
              padding: const EdgeInsets.symmetric(horizontal: 14),
              decoration: BoxDecoration(
                color: c.surface,
                border: Border(
                  bottom: BorderSide(color: c.separator, width: 1.0),
                ),
              ),
              child: Row(
                children: [
                  const BryfoLogo(size: 24),
                  const SizedBox(width: 8),
                  if (workspace != null)
                    Flexible(
                      child: InkWell(
                        borderRadius: BorderRadius.circular(c.buttonRadius),
                        onTap: widget.onSwitchWorkspace,
                        child: Container(
                          height: 28,
                          padding: const EdgeInsets.symmetric(horizontal: 8),
                          decoration: BoxDecoration(
                            color: c.surfaceSecondary,
                            borderRadius: BorderRadius.circular(c.buttonRadius),
                            border: Border.fromBorderSide(c.secondaryBorder()),
                          ),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              BryfoStatusDot(
                                color: workspace.isLocal
                                    ? c.success
                                    : workspace.isCloud
                                        ? c.accent
                                        : c.muted,
                              ),
                              const SizedBox(width: 6),
                              Flexible(
                                child: Text(
                                  workspace.name,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: 12,
                                    fontWeight: FontWeight.w500,
                                    color: c.foreground,
                                  ),
                                ),
                              ),
                              const SizedBox(width: 2),
                              Icon(
                                Icons.unfold_more_rounded,
                                size: 14,
                                color: c.muted,
                              ),
                            ],
                          ),
                        ),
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
                            ref
                                .read(clientSettingsProvider.notifier)
                                .updateWith(
                                  (cur) => cur.copyWith(themeMode: mode.name),
                                );
                          },
                          skin: skin,
                          onSkinChanged: (nextSkin) {
                            ref
                                .read(clientSettingsProvider.notifier)
                                .updateWith(
                                  (cur) => cur.copyWith(skin: nextSkin.key),
                                );
                          },
                          langCode: lang,
                          onLangCodeChanged: (code) {
                            ref
                                .read(clientSettingsProvider.notifier)
                                .updateWith(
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
                ],
              ),
            ),
            Expanded(
              child: Center(
                child: SingleChildScrollView(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 16,
                    vertical: 24,
                  ),
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(maxWidth: 420),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        // Server status / maintenance alerts
                        if (providers?.maintenanceBanner != null &&
                            providers!.maintenanceBanner!.trim().isNotEmpty) ...[
                          _NoticeBanner(
                            icon: Icons.campaign_outlined,
                            message: providers.maintenanceBanner!.trim(),
                            isWarning: true,
                          ),
                          const SizedBox(height: 10),
                        ],
                        if (providers?.emergencyReadOnly == true) ...[
                          _NoticeBanner(
                            icon: Icons.lock_outline_rounded,
                            message: s.translateErrorCode(
                              'EMERGENCY_READ_ONLY',
                              '',
                            ),
                            isWarning: true,
                          ),
                          const SizedBox(height: 10),
                        ],
                        BryfoSurfaceCard(
                          padding: const EdgeInsets.all(22),
                          child: authState.isRequiresTotp
                              ? _buildTotpChallenge(c, s, authState, displayError)
                              : effectiveTab == _AuthTab.forgot
                                  ? _buildForgotPassword(
                                      c,
                                      s,
                                      authState,
                                      providers,
                                      displayError,
                                    )
                                  : _buildAuthTabs(
                                      c,
                                      s,
                                      authState,
                                      providers,
                                      effectiveTab,
                                      showRegister,
                                      displayError,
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

  Widget _buildTotpChallenge(
    BryfoColors c,
    AppStrings s,
    AuthSessionState authState,
    String? displayError,
  ) {
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Icon(
              Icons.phonelink_lock_outlined,
              size: 20,
              color: c.accentSoftForeground,
            ),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                s.totpTitle,
                style: TextStyle(
                  fontSize: 16,
                  fontWeight: FontWeight.w600,
                  color: c.foreground,
                ),
              ),
            ),
          ],
        ),
        const SizedBox(height: 6),
        Text(
          _useRecoveryCode
              ? (s.isZh ? '请输入单次使用的恢复码。' : 'Enter a single-use recovery code.')
              : s.totpSubtitle,
          style: TextStyle(fontSize: 12.5, color: c.muted),
        ),
        const SizedBox(height: 16),
        TextField(
          controller: _totpCtrl,
          autofocus: true,
          enabled: !authState.isBusy,
          keyboardType:
              _useRecoveryCode ? TextInputType.text : TextInputType.number,
          style: BryfoTypography.monoMeta(
            c,
            fontSize: 15,
            fontWeight: FontWeight.w600,
          ),
          decoration: InputDecoration(
            labelText: _useRecoveryCode ? s.recoveryCodeLabel : s.totpCodeLabel,
            hintText: _useRecoveryCode ? 'XXXX-XXXX' : '123456',
          ),
          onSubmitted: (_) => _submitTotp(s),
        ),
        if (displayError != null) ...[
          const SizedBox(height: 12),
          BryfoErrorBanner(message: displayError),
        ],
        const SizedBox(height: 14),
        BryfoButton(
          variant: BryfoButtonVariant.primary,
          fullWidth: true,
          loading: authState.isBusy,
          onPressed: () => _submitTotp(s),
          label: s.totpVerify,
        ),
        const SizedBox(height: 8),
        Row(
          mainAxisAlignment: MainAxisAlignment.spaceBetween,
          children: [
            Flexible(
              child: BryfoButton(
                variant: BryfoButtonVariant.ghost,
                compact: true,
                onPressed: authState.isBusy
                    ? null
                    : () {
                        setState(() {
                          _useRecoveryCode = !_useRecoveryCode;
                          _totpCtrl.clear();
                        });
                      },
                label: _useRecoveryCode
                    ? s.totpUseAppCode
                    : s.totpUseRecoveryCode,
              ),
            ),
            BryfoButton(
              variant: BryfoButtonVariant.ghost,
              compact: true,
              onPressed: authState.isBusy
                  ? null
                  : () {
                      _totpCtrl.clear();
                      ref.read(authControllerProvider.notifier).cancelTotp();
                    },
              label: s.back,
            ),
          ],
        ),
      ],
    );
  }

  Widget _buildAuthTabs(
    BryfoColors c,
    AppStrings s,
    AuthSessionState authState,
    AuthProvidersInfo? providers,
    _AuthTab activeTab,
    bool showRegister,
    String? displayError,
  ) {
    final siteName = providers?.siteName?.isNotEmpty == true
        ? providers!.siteName!
        : s.appName;
    final hasTurnstile = providers?.turnstileSiteKey?.trim().isNotEmpty == true;

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          activeTab == _AuthTab.register
              ? s.registerTitle
              : (siteName == 'Bryfo' ? s.loginTitle : siteName),
          style: TextStyle(
            fontSize: 18,
            fontWeight: FontWeight.w700,
            color: c.foreground,
            letterSpacing: -0.3,
          ),
        ),
        const SizedBox(height: 4),
        Text(
          activeTab == _AuthTab.register ? s.registerSubtitle : s.loginSubtitle,
          style: TextStyle(fontSize: 12.5, color: c.muted),
        ),
        if (showRegister) ...[
          const SizedBox(height: 14),
          SegmentedButton<_AuthTab>(
            showSelectedIcon: false,
            segments: [
              ButtonSegment<_AuthTab>(
                value: _AuthTab.login,
                label: Text(s.signIn),
              ),
              ButtonSegment<_AuthTab>(
                value: _AuthTab.register,
                label: Text(s.signUp),
              ),
            ],
            selected: <_AuthTab>{activeTab},
            onSelectionChanged: (sel) {
              if (sel.isEmpty) return;
              ref.read(authControllerProvider.notifier).clearError();
              setState(() {
                _tab = sel.first;
                _localError = null;
                _localNotice = null;
              });
            },
          ),
        ],
        const SizedBox(height: 16),
        if (_localNotice != null) ...[
          _NoticeBanner(
            icon: Icons.check_circle_outline_rounded,
            message: _localNotice!,
            isWarning: false,
          ),
          const SizedBox(height: 12),
        ],
        if (activeTab == _AuthTab.register && hasTurnstile) ...[
          _TurnstileBrowserCard(
            message: s.isZh
                ? '此实例启用了 Cloudflare Turnstile 人机验证，请在浏览器中完成注册验证。'
                : 'This server requires Cloudflare Turnstile verification. Complete sign-up in your browser.',
            buttonLabel: s.isZh
                ? '在浏览器中完成验证'
                : 'Complete verification in browser',
            onOpen: () => _openBrowserPath('/register'),
          ),
          const SizedBox(height: 12),
        ],
        if (activeTab == _AuthTab.register) ...[
          TextField(
            controller: _displayNameCtrl,
            enabled: !authState.isBusy,
            decoration: InputDecoration(
              labelText: s.isZh ? '显示名称' : 'Display name',
              hintText: s.isZh ? '你的昵称' : 'Your name',
            ),
          ),
          const SizedBox(height: 10),
        ],
        TextField(
          controller: _emailCtrl,
          enabled: !authState.isBusy,
          keyboardType: TextInputType.emailAddress,
          autofillHints: const [AutofillHints.email],
          decoration: InputDecoration(
            labelText: s.emailLabel,
            hintText: s.emailPlaceholder,
          ),
        ),
        const SizedBox(height: 10),
        TextField(
          controller: _passwordCtrl,
          enabled: !authState.isBusy,
          obscureText: _obscurePassword,
          autofillHints: [
            activeTab == _AuthTab.register
                ? AutofillHints.newPassword
                : AutofillHints.password,
          ],
          decoration: InputDecoration(
            labelText: s.passwordLabel,
            hintText: s.passwordPlaceholder,
            suffixIcon: IconButton(
              icon: Icon(
                _obscurePassword
                    ? Icons.visibility_outlined
                    : Icons.visibility_off_outlined,
                size: 17,
                color: c.muted,
              ),
              onPressed: () =>
                  setState(() => _obscurePassword = !_obscurePassword),
            ),
          ),
          onSubmitted: (_) {
            if (activeTab == _AuthTab.login) _submitLogin(s);
          },
        ),
        if (activeTab == _AuthTab.register) ...[
          const SizedBox(height: 10),
          TextField(
            controller: _confirmPasswordCtrl,
            enabled: !authState.isBusy,
            obscureText: _obscurePassword,
            decoration: InputDecoration(
              labelText: s.confirmPasswordLabel,
              hintText: s.passwordPlaceholder,
            ),
          ),
          if (providers?.openRegistration != true) ...[
            const SizedBox(height: 10),
            TextField(
              controller: _inviteCtrl,
              enabled: !authState.isBusy,
              decoration: InputDecoration(
                labelText: s.inviteCodeLabel,
              ),
            ),
          ],
          if (providers?.requireEmailVerify == true) ...[
            const SizedBox(height: 10),
            Row(
              children: [
                Expanded(
                  child: TextField(
                    controller: _verifyCodeCtrl,
                    enabled: !authState.isBusy,
                    keyboardType: TextInputType.number,
                    style: BryfoTypography.monoMeta(c, fontSize: 13),
                    decoration: InputDecoration(
                      labelText: s.verificationCodeLabel,
                      hintText: '123456',
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                BryfoButton(
                  variant: BryfoButtonVariant.secondary,
                  onPressed:
                      authState.isBusy ? null : () => _sendRegisterCode(s),
                  label: s.sendVerificationCode,
                ),
              ],
            ),
          ],
        ],
        if (activeTab == _AuthTab.login &&
            providers?.systemSmtpConfigured == true) ...[
          const SizedBox(height: 4),
          Align(
            alignment: Alignment.centerRight,
            child: BryfoButton(
              variant: BryfoButtonVariant.ghost,
              compact: true,
              onPressed: authState.isBusy
                  ? null
                  : () {
                      ref.read(authControllerProvider.notifier).clearError();
                      setState(() {
                        _tab = _AuthTab.forgot;
                        _localError = null;
                        _localNotice = null;
                      });
                    },
              label: s.isZh ? '忘记密码？' : 'Forgot password?',
            ),
          ),
        ],
        if (displayError != null) ...[
          const SizedBox(height: 10),
          BryfoErrorBanner(message: displayError),
        ],
        const SizedBox(height: 14),
        BryfoButton(
          variant: BryfoButtonVariant.primary,
          fullWidth: true,
          loading: authState.isBusy,
          onPressed: activeTab == _AuthTab.login
              ? () => _submitLogin(s)
              : () => _submitRegister(s, providers),
          label: activeTab == _AuthTab.login ? s.signIn : s.signUp,
        ),
        if (activeTab == _AuthTab.login && providers?.oidcEnabled == true) ...[
          const SizedBox(height: 14),
          Row(
            children: [
              Expanded(child: Divider(color: c.separator, height: 1)),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 10),
                child: Text(
                  s.isZh ? '或' : 'OR',
                  style: BryfoTypography.metaCaption(c),
                ),
              ),
              Expanded(child: Divider(color: c.separator, height: 1)),
            ],
          ),
          const SizedBox(height: 12),
          BryfoButton(
            variant: BryfoButtonVariant.secondary,
            fullWidth: true,
            icon: Icons.open_in_browser_rounded,
            onPressed: authState.isBusy
                ? null
                : () {
                    ref.read(authControllerProvider.notifier).startOidcLogin(
                          launchUrlOverride: widget.launchUrlOverride,
                        );
                  },
            label: providers!.oidcProviderName.isNotEmpty
                ? (s.isZh
                    ? '使用 ${providers.oidcProviderName} 登录'
                    : 'Continue with ${providers.oidcProviderName}')
                : s.signInWithOidc,
          ),
        ],
      ],
    );
  }

  Widget _buildForgotPassword(
    BryfoColors c,
    AppStrings s,
    AuthSessionState authState,
    AuthProvidersInfo? providers,
    String? displayError,
  ) {
    final hasTurnstile = providers?.turnstileSiteKey?.trim().isNotEmpty == true;

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          s.isZh ? '重置密码' : 'Reset password',
          style: TextStyle(
            fontSize: 17,
            fontWeight: FontWeight.w700,
            color: c.foreground,
          ),
        ),
        const SizedBox(height: 4),
        Text(
          s.isZh
              ? '输入你的邮箱地址以接收 6 位重置验证码。'
              : 'Enter your email address to receive a 6-digit reset code.',
          style: TextStyle(fontSize: 12.5, color: c.muted),
        ),
        const SizedBox(height: 14),
        if (_localNotice != null) ...[
          _NoticeBanner(
            icon: Icons.check_circle_outline_rounded,
            message: _localNotice!,
            isWarning: false,
          ),
          const SizedBox(height: 10),
        ],
        if (hasTurnstile) ...[
          _TurnstileBrowserCard(
            message: s.isZh
                ? '此实例启用了人机验证，请在浏览器中完成密码重置。'
                : 'This server requires CAPTCHA verification. Reset your password in the browser.',
            buttonLabel: s.isZh
                ? '在浏览器中完成验证'
                : 'Complete verification in browser',
            onOpen: () => _openBrowserPath('/reset-password'),
          ),
          const SizedBox(height: 12),
        ],
        TextField(
          controller: _emailCtrl,
          enabled: !authState.isBusy,
          keyboardType: TextInputType.emailAddress,
          decoration: InputDecoration(
            labelText: s.emailLabel,
            hintText: s.emailPlaceholder,
          ),
        ),
        if (_resetCodeSent) ...[
          const SizedBox(height: 10),
          TextField(
            controller: _resetCodeCtrl,
            enabled: !authState.isBusy,
            keyboardType: TextInputType.number,
            style: BryfoTypography.monoMeta(c, fontSize: 13),
            decoration: InputDecoration(
              labelText: s.verificationCodeLabel,
              hintText: '123456',
            ),
          ),
          const SizedBox(height: 10),
          TextField(
            controller: _newPasswordCtrl,
            enabled: !authState.isBusy,
            obscureText: _obscurePassword,
            decoration: InputDecoration(
              labelText: s.isZh ? '新密码' : 'New password',
              hintText: s.passwordPlaceholder,
            ),
          ),
        ],
        if (displayError != null) ...[
          const SizedBox(height: 10),
          BryfoErrorBanner(message: displayError),
        ],
        const SizedBox(height: 14),
        BryfoButton(
          variant: BryfoButtonVariant.primary,
          fullWidth: true,
          loading: authState.isBusy,
          onPressed: _resetCodeSent
              ? () => _submitResetPassword(s)
              : () => _sendResetCode(s),
          label: _resetCodeSent
              ? (s.isZh ? '确认重置密码' : 'Reset password')
              : s.sendVerificationCode,
        ),
        const SizedBox(height: 8),
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          compact: true,
          onPressed: authState.isBusy
              ? null
              : () {
                  ref.read(authControllerProvider.notifier).clearError();
                  setState(() {
                    _tab = _AuthTab.login;
                    _resetCodeSent = false;
                    _localError = null;
                    _localNotice = null;
                  });
                },
          label: s.back,
        ),
      ],
    );
  }
}

class _TurnstileBrowserCard extends StatelessWidget {
  const _TurnstileBrowserCard({
    required this.message,
    required this.buttonLabel,
    required this.onOpen,
  });

  final String message;
  final String buttonLabel;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Container(
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: c.surfaceSecondary,
        borderRadius: BorderRadius.circular(c.buttonRadius),
        border: Border.fromBorderSide(c.secondaryBorder()),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Icon(Icons.verified_user_outlined, size: 15, color: c.muted),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  message,
                  style: TextStyle(fontSize: 11.5, height: 1.4, color: c.muted),
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          BryfoButton(
            variant: BryfoButtonVariant.secondary,
            compact: true,
            icon: Icons.open_in_browser_rounded,
            label: buttonLabel,
            onPressed: onOpen,
          ),
        ],
      ),
    );
  }
}

class _NoticeBanner extends StatelessWidget {
  const _NoticeBanner({
    required this.icon,
    required this.message,
    required this.isWarning,
  });

  final IconData icon;
  final String message;
  final bool isWarning;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final bg = isWarning ? c.warningSoft : c.successSoft;
    final fg = isWarning ? c.warningSoftForeground : c.successSoftForeground;
    final stroke = isWarning ? c.warning : c.success;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(c.buttonRadius),
        border: Border.all(color: stroke.withValues(alpha: 0.45), width: 1),
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Icon(icon, size: 15, color: fg),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              message,
              style: TextStyle(fontSize: 12, height: 1.4, color: fg),
            ),
          ),
        ],
      ),
    );
  }
}
