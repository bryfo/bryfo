import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/network/api_error.dart';
import '../../../core/network/bryfo_api_client.dart';
import '../../../core/network/step_up_manager.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';

String _formatSecErr(Object err, AppStrings s) {
  if (err is BryfoApiException) {
    return s.translateErrorCode(err.code, err.message);
  }
  return err.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
}

/// Account profile, password, TOTP 2FA (with QR code & recovery codes),
/// passkeys, active device sessions, MCP agent API tokens, and Danger Zone
/// account deletion with Step-Up verification and Dual-Impact Checklist.
class AccountSecurityPanel extends StatefulWidget {
  const AccountSecurityPanel({
    super.key,
    required this.apiClient,
    this.stepUpManager,
    this.currentUser,
    this.onUserUpdated,
    this.onAccountDeleted,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final StepUpManager? stepUpManager;
  final User? currentUser;
  final ValueChanged<User>? onUserUpdated;
  final VoidCallback? onAccountDeleted;
  final AppStrings? strings;

  @override
  State<AccountSecurityPanel> createState() => _AccountSecurityPanelState();
}

class _AccountSecurityPanelState extends State<AccountSecurityPanel> {
  bool _loading = true;
  String? _error;

  User? _user;
  List<PasskeyInfo> _passkeys = const [];
  List<UserSession> _sessions = const [];
  List<APIToken> _mcpTokens = const [];

  final TextEditingController _displayNameCtrl = TextEditingController();
  final TextEditingController _curPwdCtrl = TextEditingController();
  final TextEditingController _newPwdCtrl = TextEditingController();
  bool _savingProfile = false;
  bool _savingPwd = false;

  // TOTP staging
  TOTPSetupResponse? _pendingTotp;
  final TextEditingController _totpVerifyCtrl = TextEditingController();
  bool _totpBusy = false;

  @override
  void initState() {
    super.initState();
    _user = widget.currentUser;
    if (_user != null) {
      _displayNameCtrl.text = _user!.displayName;
    }
    _loadAll();
  }

  @override
  void didUpdateWidget(covariant AccountSecurityPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.apiClient != widget.apiClient) {
      _loadAll();
    }
  }

  @override
  void dispose() {
    _displayNameCtrl.dispose();
    _curPwdCtrl.dispose();
    _newPwdCtrl.dispose();
    _totpVerifyCtrl.dispose();
    super.dispose();
  }

  void _showSnack(String msg, {bool isError = false}) {
    if (!mounted) return;
    final c = context.bryfo;
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text(msg),
        backgroundColor: isError ? c.danger : null,
      ),
    );
  }

  Future<void> _loadAll() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final results = await Future.wait<dynamic>([
        widget.apiClient.me(),
        widget.apiClient.listPasskeys().catchError(
              (_) => const PasskeyListResponse(
                rpId: '',
                passkeyUserId: '',
                passkeys: [],
              ),
            ),
        widget.apiClient.listSessions().catchError((_) => <UserSession>[]),
        widget.apiClient.listApiTokens().catchError((_) => <APIToken>[]),
      ]);
      if (!mounted) return;
      final user = results[0] as User;
      setState(() {
        _user = user;
        _displayNameCtrl.text = user.displayName;
        _passkeys = (results[1] as PasskeyListResponse).passkeys;
        _sessions = results[2] as List<UserSession>;
        _mcpTokens = results[3] as List<APIToken>;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _formatSecErr(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
  }

  Future<bool> _ensureStepUp(AppStrings s, {String? subtitle}) async {
    final mgr = widget.stepUpManager;
    if (mgr != null && mgr.getStatus(widget.apiClient.workspaceId).verified) {
      return true;
    }
    final user = _user;
    final token = await showStepUpDialog(
      context,
      hasTotp: user?.totpEnabled ?? false,
      hasPassword: user?.hasPassword ?? true,
      hasOidc: user?.hasOidc ?? false,
      subtitle: subtitle,
      strings: s,
      onSubmit: ({password, totpCode}) async {
        final res = await widget.apiClient.verifyStepUp(
          password: password,
          totpCode: totpCode,
        );
        if (res.token.isNotEmpty) {
          widget.stepUpManager?.setToken(
            widget.apiClient.workspaceId,
            res.token,
            ttl: Duration(seconds: res.expiresIn),
          );
        }
        return res.token;
      },
    );
    return token != null && token.isNotEmpty;
  }

  Future<void> _saveProfile(AppStrings s) async {
    final name = _displayNameCtrl.text.trim();
    if (name.isEmpty) return;
    setState(() => _savingProfile = true);
    try {
      final updated = await widget.apiClient.updateProfile(displayName: name);
      if (!mounted) return;
      setState(() {
        _user = updated;
        _savingProfile = false;
      });
      widget.onUserUpdated?.call(updated);
      _showSnack(s.isZh ? '资料已更新' : 'Profile updated');
    } catch (e) {
      if (!mounted) return;
      setState(() => _savingProfile = false);
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _changePassword(AppStrings s) async {
    if (_curPwdCtrl.text.isEmpty || _newPwdCtrl.text.length < 8) {
      _showSnack(
        s.isZh ? '请输入当前密码与至少 8 位新密码' : 'Enter current password and new password (min 8 chars)',
        isError: true,
      );
      return;
    }
    setState(() => _savingPwd = true);
    try {
      await widget.apiClient.changePassword(
        currentPassword: _curPwdCtrl.text,
        newPassword: _newPwdCtrl.text,
      );
      _curPwdCtrl.clear();
      _newPwdCtrl.clear();
      if (!mounted) return;
      setState(() => _savingPwd = false);
      _showSnack(s.isZh ? '密码已修改' : 'Password updated');
    } catch (e) {
      if (!mounted) return;
      setState(() => _savingPwd = false);
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _startTotpSetup(AppStrings s) async {
    setState(() => _totpBusy = true);
    try {
      final setup = await widget.apiClient.setupTotp();
      if (!mounted) return;
      setState(() {
        _pendingTotp = setup;
        _totpBusy = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _totpBusy = false);
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _enableTotp(AppStrings s) async {
    final code = _totpVerifyCtrl.text.trim();
    if (code.length < 6) return;
    setState(() => _totpBusy = true);
    try {
      final recoveryCodes = await widget.apiClient.enableTotp(code);
      if (!mounted) return;
      _totpVerifyCtrl.clear();
      setState(() {
        _pendingTotp = null;
        _user = _user?.copyWith(totpEnabled: true);
        _totpBusy = false;
      });
      await _showRecoveryCodesDialog(recoveryCodes, s);
    } catch (e) {
      if (!mounted) return;
      setState(() => _totpBusy = false);
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _disableTotp(AppStrings s) async {
    final code = await showDialog<String>(
      context: context,
      builder: (ctx) => _SingleInputDialog(
        title: s.isZh ? '关闭双因素认证' : 'Disable 2FA',
        label: s.totpCodeLabel,
        hint: s.stepUpTotpHint,
        confirmLabel: s.isZh ? '关闭' : 'Disable',
        destructive: true,
        strings: s,
      ),
    );
    if (code == null || code.isEmpty) return;

    setState(() => _totpBusy = true);
    try {
      await widget.apiClient.disableTotp(code);
      if (!mounted) return;
      setState(() {
        _user = _user?.copyWith(totpEnabled: false);
        _totpBusy = false;
      });
      _showSnack(s.isZh ? '双因素认证已关闭' : '2FA disabled');
    } catch (e) {
      if (!mounted) return;
      setState(() => _totpBusy = false);
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _regenerateRecoveryCodes(AppStrings s) async {
    final ok = await _ensureStepUp(s);
    if (!ok) return;
    setState(() => _totpBusy = true);
    try {
      final codes = await widget.apiClient.regenerateRecoveryCodes();
      if (!mounted) return;
      setState(() => _totpBusy = false);
      await _showRecoveryCodesDialog(codes, s);
    } catch (e) {
      if (!mounted) return;
      setState(() => _totpBusy = false);
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _showRecoveryCodesDialog(List<String> codes, AppStrings s) async {
    await showDialog<void>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) {
        final c = ctx.bryfo;
        return AlertDialog(
          title: Text(s.recoveryCodesTitle),
          content: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 400),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  s.recoveryCodesSubtitle,
                  style: TextStyle(fontSize: 12.5, color: c.muted),
                ),
                const SizedBox(height: 12),
                BryfoSurfaceCard(
                  secondary: true,
                  padding: const EdgeInsets.all(12),
                  child: Wrap(
                    spacing: 12,
                    runSpacing: 8,
                    children: [
                      for (final code in codes)
                        SelectableText(
                          code,
                          style: BryfoTypography.monoMeta(c, fontSize: 13),
                        ),
                    ],
                  ),
                ),
              ],
            ),
          ),
          actions: [
            BryfoButton(
              variant: BryfoButtonVariant.secondary,
              icon: Icons.copy_rounded,
              onPressed: () async {
                await Clipboard.setData(ClipboardData(text: codes.join('\n')));
                _showSnack(s.copied);
              },
              label: s.copy,
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              onPressed: () => Navigator.of(ctx).pop(),
              label: s.done,
            ),
          ],
        );
      },
    );
  }

  Future<void> _renamePasskey(PasskeyInfo pk, AppStrings s) async {
    final name = await showDialog<String>(
      context: context,
      builder: (ctx) => _SingleInputDialog(
        title: s.isZh ? '重命名通行密钥' : 'Rename passkey',
        initialValue: pk.name,
        confirmLabel: s.save,
        strings: s,
      ),
    );
    if (name == null || name.isEmpty) return;
    try {
      final updated = await widget.apiClient.renamePasskey(pk.id, name);
      if (!mounted) return;
      setState(() {
        _passkeys = _passkeys
            .map((p) => p.id == updated.id ? updated : p)
            .toList(growable: false);
      });
    } catch (e) {
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _deletePasskey(PasskeyInfo pk, AppStrings s) async {
    final ok = await _ensureStepUp(s);
    if (!ok) return;
    try {
      await widget.apiClient.deletePasskey(pk.id);
      if (!mounted) return;
      setState(() {
        _passkeys =
            _passkeys.where((p) => p.id != pk.id).toList(growable: false);
      });
    } catch (e) {
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _revokeSession(UserSession session, AppStrings s) async {
    try {
      await widget.apiClient.revokeSession(session.sessionIdHash);
      if (!mounted) return;
      setState(() {
        _sessions = _sessions
            .where((x) => x.sessionIdHash != session.sessionIdHash)
            .toList(growable: false);
      });
    } catch (e) {
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _createMcpToken(AppStrings s) async {
    final ok = await _ensureStepUp(s);
    if (!ok || !mounted) return;

    final created = await showDialog<({String name, String scope, bool privacy})>(
      context: context,
      builder: (ctx) => _CreateMcpTokenDialog(strings: s),
    );
    if (created == null || created.name.isEmpty) return;

    try {
      final res = await widget.apiClient.createApiToken(
        name: created.name,
        scope: created.scope,
        applyPrivacyFilter: created.privacy,
      );
      if (!mounted) return;
      setState(() {
        _mcpTokens = [res.record, ..._mcpTokens];
      });
      await showDialog<void>(
        context: context,
        barrierDismissible: false,
        builder: (ctx) {
          final c = ctx.bryfo;
          return AlertDialog(
            title: Text(s.mcpTokenCreated),
            content: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 440),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    s.isZh
                        ? '该令牌仅显示一次，请立即妥善保存：'
                        : 'This raw token is shown only once. Copy and store it securely:',
                    style: TextStyle(fontSize: 12.5, color: c.muted),
                  ),
                  const SizedBox(height: 10),
                  BryfoSurfaceCard(
                    secondary: true,
                    padding: const EdgeInsets.all(10),
                    child: SelectableText(
                      res.token,
                      style: BryfoTypography.monoMeta(c, fontSize: 12.5),
                    ),
                  ),
                ],
              ),
            ),
            actions: [
              BryfoButton(
                variant: BryfoButtonVariant.secondary,
                icon: Icons.copy_rounded,
                onPressed: () async {
                  await Clipboard.setData(ClipboardData(text: res.token));
                  _showSnack(s.copied);
                },
                label: s.copy,
              ),
              BryfoButton(
                variant: BryfoButtonVariant.primary,
                onPressed: () => Navigator.of(ctx).pop(),
                label: s.done,
              ),
            ],
          );
        },
      );
    } catch (e) {
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _toggleMcpPrivacy(
    APIToken token,
    bool enabled,
    AppStrings s,
  ) async {
    final ok = await _ensureStepUp(s);
    if (!ok) return;
    try {
      await widget.apiClient.updateApiToken(
        token.id,
        applyPrivacyFilter: enabled,
      );
      if (!mounted) return;
      setState(() {
        _mcpTokens = _mcpTokens
            .map((t) => t.id == token.id
                ? t.copyWith(applyPrivacyFilter: enabled)
                : t)
            .toList(growable: false);
      });
    } catch (e) {
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _revokeMcpToken(APIToken token, AppStrings s) async {
    final ok = await _ensureStepUp(s);
    if (!ok) return;
    try {
      await widget.apiClient.revokeApiToken(token.id);
      if (!mounted) return;
      setState(() {
        _mcpTokens =
            _mcpTokens.where((t) => t.id != token.id).toList(growable: false);
      });
    } catch (e) {
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  Future<void> _confirmDeleteAccount(AppStrings s) async {
    final email = _user?.email ?? '';
    final phrase = await showDialog<String>(
      context: context,
      builder: (ctx) => _DeleteAccountDialog(email: email, strings: s),
    );
    if (phrase == null || phrase.isEmpty) return;

    final ok = await _ensureStepUp(s);
    if (!ok) return;

    try {
      await widget.apiClient.deleteMyAccount(confirmation: phrase);
      widget.onAccountDeleted?.call();
    } catch (e) {
      _showSnack(_formatSecErr(e, s), isError: true);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final user = _user;
    final showPassword = user?.hasPassword ?? true;

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        Text(
          s.isZh ? '账号安全、设备与 MCP' : 'Security, Devices & MCP',
          style: TextStyle(
            fontSize: 18,
            fontWeight: FontWeight.w600,
            color: c.foreground,
          ),
        ),
        const SizedBox(height: 2),
        Text(
          s.isZh
              ? '敏感操作均受二次验证（Step-Up）与 10 分钟会话令牌保护。'
              : 'Privileged actions are protected by Step-Up verification.',
          style: TextStyle(fontSize: 12.5, color: c.muted),
        ),
        const SizedBox(height: 14),
        if (_error != null) ...[
          BryfoErrorBanner(
            message: _error!,
            onRetry: _loadAll,
            retryLabel: s.retry,
          ),
          const SizedBox(height: 12),
        ],
        if (_loading)
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 32),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          )
        else ...[
          // 1. Profile
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  s.isZh ? '个人资料' : 'Profile',
                  style: TextStyle(
                    fontSize: 14,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 10),
                Row(
                  children: [
                    Expanded(
                      child: TextField(
                        controller: _displayNameCtrl,
                        decoration: InputDecoration(
                          labelText: s.isZh ? '显示名称' : 'Display name',
                        ),
                      ),
                    ),
                    const SizedBox(width: 8),
                    BryfoButton(
                      variant: BryfoButtonVariant.primary,
                      loading: _savingProfile,
                      onPressed: _savingProfile ? null : () => _saveProfile(s),
                      label: s.save,
                    ),
                  ],
                ),
                if (user != null) ...[
                  const SizedBox(height: 6),
                  Text(user.email, style: BryfoTypography.metaCaption(c)),
                ],
              ],
            ),
          ),
          if (showPassword) ...[
            const SizedBox(height: 12),
            BryfoSurfaceCard(
              secondary: true,
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    s.isZh ? '修改密码' : 'Change Password',
                    style: TextStyle(
                      fontSize: 14,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                  const SizedBox(height: 10),
                  Wrap(
                    spacing: 10,
                    runSpacing: 10,
                    children: [
                      SizedBox(
                        width: 220,
                        child: TextField(
                          controller: _curPwdCtrl,
                          obscureText: true,
                          decoration: InputDecoration(
                            labelText: s.isZh ? '当前密码' : 'Current password',
                          ),
                        ),
                      ),
                      SizedBox(
                        width: 220,
                        child: TextField(
                          controller: _newPwdCtrl,
                          obscureText: true,
                          decoration: InputDecoration(
                            labelText: s.isZh ? '新密码（至少 8 位）' : 'New password (min 8 chars)',
                          ),
                        ),
                      ),
                      BryfoButton(
                        variant: BryfoButtonVariant.secondary,
                        loading: _savingPwd,
                        onPressed:
                            _savingPwd ? null : () => _changePassword(s),
                        label: s.isZh ? '更新密码' : 'Update password',
                      ),
                    ],
                  ),
                ],
              ),
            ),
          ],
          const SizedBox(height: 12),
          // 2. TOTP 2FA
          _buildTotpCard(c, s, user),
          const SizedBox(height: 12),
          // 3. Passkeys
          _buildPasskeysCard(c, s),
          const SizedBox(height: 12),
          // 4. Sessions
          _buildSessionsCard(c, s),
          const SizedBox(height: 12),
          // 5. MCP Tokens
          _buildMcpTokensCard(c, s),
          const SizedBox(height: 16),
          // 6. Danger Zone
          BryfoSurfaceCard(
            borderColor: c.danger.withValues(alpha: 0.6),
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  s.isZh ? '危险区域' : 'Danger Zone',
                  style: TextStyle(
                    fontSize: 14,
                    fontWeight: FontWeight.w600,
                    color: c.danger,
                  ),
                ),
                const SizedBox(height: 4),
                Text(
                  s.isZh
                      ? '永久注销你的 Bryfo 账号及所有关联数据（原邮箱服务器上的邮件不受影响）。'
                      : 'Permanently delete your Bryfo account and synced data (provider mail servers are unaffected).',
                  style: TextStyle(fontSize: 12, color: c.muted),
                ),
                const SizedBox(height: 10),
                Align(
                  alignment: Alignment.centerLeft,
                  child: BryfoButton(
                    variant: BryfoButtonVariant.danger,
                    icon: Icons.delete_forever_rounded,
                    onPressed: () => _confirmDeleteAccount(s),
                    label: s.deleteAccountTitle,
                  ),
                ),
              ],
            ),
          ),
        ],
      ],
    );
  }

  Widget _buildTotpCard(BryfoColors c, AppStrings s, User? user) {
    final enabled = user?.totpEnabled ?? false;
    final pending = _pendingTotp;

    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(Icons.phonelink_lock_rounded, size: 18, color: c.accent),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  s.totpTitle,
                  style: TextStyle(
                    fontSize: 14,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
              ),
              BryfoTagPill(
                label: enabled ? s.enabled : s.disabled,
                tone: enabled ? c.success : c.muted,
              ),
            ],
          ),
          const SizedBox(height: 6),
          if (!enabled && pending == null) ...[
            Text(
              s.totpSubtitle,
              style: TextStyle(fontSize: 12, color: c.muted),
            ),
            const SizedBox(height: 10),
            Align(
              alignment: Alignment.centerLeft,
              child: BryfoButton(
                variant: BryfoButtonVariant.primary,
                compact: true,
                loading: _totpBusy,
                onPressed: _totpBusy ? null : () => _startTotpSetup(s),
                label: s.isZh ? '开启双因素认证' : 'Set up 2FA',
              ),
            ),
          ] else if (!enabled && pending != null) ...[
            const SizedBox(height: 8),
            Wrap(
              spacing: 16,
              runSpacing: 12,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                Container(
                  color: Colors.white,
                  padding: const EdgeInsets.all(8),
                  child: QrImageView(
                    data: pending.otpauthUrl,
                    version: QrVersions.auto,
                    size: 140,
                  ),
                ),
                ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 300),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        s.isZh ? '手动密钥' : 'Secret key',
                        style: BryfoTypography.metaCaption(c),
                      ),
                      const SizedBox(height: 4),
                      Row(
                        children: [
                          Expanded(
                            child: SelectableText(
                              pending.secret,
                              style: BryfoTypography.monoMeta(c, fontSize: 12),
                            ),
                          ),
                          IconButton(
                            tooltip: s.copy,
                            iconSize: 16,
                            onPressed: () async {
                              await Clipboard.setData(
                                ClipboardData(text: pending.secret),
                              );
                              _showSnack(s.copied);
                            },
                            icon: const Icon(Icons.copy_rounded),
                          ),
                        ],
                      ),
                      const SizedBox(height: 10),
                      Row(
                        children: [
                          Expanded(
                            child: TextField(
                              controller: _totpVerifyCtrl,
                              decoration: InputDecoration(
                                labelText: s.totpCodeLabel,
                                hintText: '123456',
                              ),
                              onSubmitted: (_) => _enableTotp(s),
                            ),
                          ),
                          const SizedBox(width: 8),
                          BryfoButton(
                            variant: BryfoButtonVariant.primary,
                            loading: _totpBusy,
                            onPressed: _totpBusy ? null : () => _enableTotp(s),
                            label: s.totpVerify,
                          ),
                        ],
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ] else ...[
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                BryfoButton(
                  variant: BryfoButtonVariant.secondary,
                  compact: true,
                  loading: _totpBusy,
                  onPressed:
                      _totpBusy ? null : () => _regenerateRecoveryCodes(s),
                  label: s.recoveryCodesRegenerate,
                ),
                BryfoButton(
                  variant: BryfoButtonVariant.danger,
                  compact: true,
                  loading: _totpBusy,
                  onPressed: _totpBusy ? null : () => _disableTotp(s),
                  label: s.isZh ? '关闭 2FA' : 'Disable 2FA',
                ),
              ],
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildPasskeysCard(BryfoColors c, AppStrings s) {
    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            s.passkeysTitle,
            style: TextStyle(
              fontSize: 14,
              fontWeight: FontWeight.w600,
              color: c.foreground,
            ),
          ),
          const SizedBox(height: 8),
          if (_passkeys.isEmpty)
            Text(
              s.passkeysEmpty,
              style: TextStyle(fontSize: 12.5, color: c.muted),
            )
          else
            for (final pk in _passkeys)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Row(
                  children: [
                    Icon(Icons.fingerprint_rounded, size: 18, color: c.muted),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Wrap(
                            spacing: 6,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              Text(
                                pk.name.isNotEmpty
                                    ? pk.name
                                    : (pk.providerName.isNotEmpty
                                        ? pk.providerName
                                        : 'Passkey'),
                                style: TextStyle(
                                  fontSize: 13,
                                  fontWeight: FontWeight.w600,
                                  color: c.foreground,
                                ),
                              ),
                              if (pk.cloneWarning)
                                BryfoTagPill(
                                  label: s.passkeyCloneWarning,
                                  tone: c.danger,
                                ),
                            ],
                          ),
                          Text(
                            pk.lastUsedAt ?? pk.createdAt,
                            style: BryfoTypography.metaCaption(c),
                          ),
                        ],
                      ),
                    ),
                    IconButton(
                      tooltip: s.edit,
                      iconSize: 18,
                      onPressed: () => _renamePasskey(pk, s),
                      icon: const Icon(Icons.edit_outlined),
                    ),
                    IconButton(
                      tooltip: s.delete,
                      iconSize: 18,
                      onPressed: () => _deletePasskey(pk, s),
                      icon: Icon(Icons.delete_outline_rounded, color: c.danger),
                    ),
                  ],
                ),
              ),
        ],
      ),
    );
  }

  Widget _buildSessionsCard(BryfoColors c, AppStrings s) {
    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            s.activeSessionsTitle,
            style: TextStyle(
              fontSize: 14,
              fontWeight: FontWeight.w600,
              color: c.foreground,
            ),
          ),
          const SizedBox(height: 8),
          if (_sessions.isEmpty)
            Text(
              s.noResults,
              style: TextStyle(fontSize: 12.5, color: c.muted),
            )
          else
            for (final sess in _sessions)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Row(
                  children: [
                    Icon(Icons.devices_rounded, size: 18, color: c.muted),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Wrap(
                            spacing: 6,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              Text(
                                sess.userAgent.isNotEmpty
                                    ? sess.userAgent
                                    : sess.loginMethod,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(
                                  fontSize: 12.5,
                                  fontWeight: FontWeight.w600,
                                  color: c.foreground,
                                ),
                              ),
                              if (sess.isCurrent)
                                BryfoTagPill(
                                  label: s.activeSessionsCurrent,
                                  tone: c.success,
                                ),
                            ],
                          ),
                          Text(
                            '${sess.lastUsedIp.isNotEmpty ? sess.lastUsedIp : sess.ipAddress} · ${sess.lastActiveAt}',
                            style: BryfoTypography.metaCaption(c),
                          ),
                        ],
                      ),
                    ),
                    if (!sess.isCurrent)
                      BryfoButton(
                        compact: true,
                        variant: BryfoButtonVariant.ghost,
                        onPressed: () => _revokeSession(sess, s),
                        label: s.activeSessionsRevoke,
                      ),
                  ],
                ),
              ),
        ],
      ),
    );
  }

  Widget _buildMcpTokensCard(BryfoColors c, AppStrings s) {
    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(Icons.hub_outlined, size: 18, color: c.accent),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  s.isZh ? 'MCP 智能体访问令牌' : 'MCP Agent API Tokens',
                  style: TextStyle(
                    fontSize: 14,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
              ),
              BryfoButton(
                compact: true,
                variant: BryfoButtonVariant.primary,
                icon: Icons.add_rounded,
                onPressed: () => _createMcpToken(s),
                label: s.create,
              ),
            ],
          ),
          const SizedBox(height: 8),
          if (_mcpTokens.isEmpty)
            Text(
              s.isZh ? '尚未创建 MCP 访问令牌。' : 'No MCP API tokens yet.',
              style: TextStyle(fontSize: 12.5, color: c.muted),
            )
          else
            for (final token in _mcpTokens)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 5),
                child: Wrap(
                  spacing: 8,
                  runSpacing: 6,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Text(
                              token.name,
                              style: TextStyle(
                                fontSize: 13,
                                fontWeight: FontWeight.w600,
                                color: c.foreground,
                              ),
                            ),
                            const SizedBox(width: 6),
                            BryfoTagPill(label: token.scope),
                          ],
                        ),
                        Text(
                          '${token.tokenPrefix}…',
                          style: BryfoTypography.monoMeta(c),
                        ),
                      ],
                    ),
                    Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(
                          s.isZh ? '隐私过滤' : 'Privacy',
                          style: BryfoTypography.metaCaption(c),
                        ),
                        Switch(
                          value: token.applyPrivacyFilter ?? true,
                          onChanged: (v) => _toggleMcpPrivacy(token, v, s),
                        ),
                      ],
                    ),
                    BryfoButton(
                      compact: true,
                      variant: BryfoButtonVariant.ghost,
                      onPressed: () => _revokeMcpToken(token, s),
                      label: s.activeSessionsRevoke,
                    ),
                  ],
                ),
              ),
        ],
      ),
    );
  }
}

class _SingleInputDialog extends StatefulWidget {
  const _SingleInputDialog({
    required this.title,
    this.label,
    this.hint,
    this.initialValue = '',
    required this.confirmLabel,
    this.destructive = false,
    required this.strings,
  });

  final String title;
  final String? label;
  final String? hint;
  final String initialValue;
  final String confirmLabel;
  final bool destructive;
  final AppStrings strings;

  @override
  State<_SingleInputDialog> createState() => _SingleInputDialogState();
}

class _SingleInputDialogState extends State<_SingleInputDialog> {
  late final TextEditingController _ctrl =
      TextEditingController(text: widget.initialValue);

  @override
  void dispose() {
    _ctrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.strings;
    return AlertDialog(
      title: Text(widget.title),
      content: TextField(
        controller: _ctrl,
        autofocus: true,
        decoration: InputDecoration(
          labelText: widget.label,
          hintText: widget.hint,
        ),
      ),
      actions: [
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          onPressed: () => Navigator.of(context).pop(),
          label: s.cancel,
        ),
        BryfoButton(
          variant: widget.destructive
              ? BryfoButtonVariant.danger
              : BryfoButtonVariant.primary,
          onPressed: () => Navigator.of(context).pop(_ctrl.text.trim()),
          label: widget.confirmLabel,
        ),
      ],
    );
  }
}

class _CreateMcpTokenDialog extends StatefulWidget {
  const _CreateMcpTokenDialog({required this.strings});

  final AppStrings strings;

  @override
  State<_CreateMcpTokenDialog> createState() => _CreateMcpTokenDialogState();
}

class _CreateMcpTokenDialogState extends State<_CreateMcpTokenDialog> {
  final TextEditingController _nameCtrl = TextEditingController();
  String _scope = 'confirm_write';
  bool _applyPrivacy = true;

  @override
  void dispose() {
    _nameCtrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.strings;
    return AlertDialog(
      title: Text(s.isZh ? '创建 MCP 访问令牌' : 'Create MCP API Token'),
      content: SizedBox(
        width: 420,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: _nameCtrl,
              autofocus: true,
              decoration: InputDecoration(
                labelText: s.isZh ? '令牌名称' : 'Token name',
                hintText: 'Claude Desktop / Cursor',
              ),
            ),
            const SizedBox(height: 10),
            DropdownButtonFormField<String>(
              isExpanded: true,
              initialValue: _scope,
              decoration: InputDecoration(
                labelText: s.isZh ? '权限范围' : 'Scope',
              ),
              items: const [
                DropdownMenuItem(value: 'read_only', child: Text('read_only')),
                DropdownMenuItem(value: 'draft_only', child: Text('draft_only')),
                DropdownMenuItem(
                    value: 'confirm_write', child: Text('confirm_write')),
                DropdownMenuItem(value: 'full', child: Text('full')),
              ],
              onChanged: (v) {
                if (v != null) setState(() => _scope = v);
              },
            ),
            const SizedBox(height: 8),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: Text(s.mcpPrivacyFilterLabel),
              value: _applyPrivacy,
              onChanged: (v) => setState(() => _applyPrivacy = v),
            ),
          ],
        ),
      ),
      actions: [
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          onPressed: () => Navigator.of(context).pop(),
          label: s.cancel,
        ),
        BryfoButton(
          variant: BryfoButtonVariant.primary,
          onPressed: () => Navigator.of(context).pop((
            name: _nameCtrl.text.trim(),
            scope: _scope,
            privacy: _applyPrivacy,
          )),
          label: s.create,
        ),
      ],
    );
  }
}

class _DeleteAccountDialog extends StatefulWidget {
  const _DeleteAccountDialog({
    required this.email,
    required this.strings,
  });

  final String email;
  final AppStrings strings;

  @override
  State<_DeleteAccountDialog> createState() => _DeleteAccountDialogState();
}

class _DeleteAccountDialogState extends State<_DeleteAccountDialog> {
  final TextEditingController _phraseCtrl = TextEditingController();

  @override
  void dispose() {
    _phraseCtrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings;
    final typed = _phraseCtrl.text.trim();
    final matches = typed == 'DELETE' ||
        (widget.email.isNotEmpty &&
            typed.toLowerCase() == widget.email.toLowerCase());

    return AlertDialog(
      title: Row(
        children: [
          Icon(Icons.warning_amber_rounded, size: 20, color: c.danger),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              s.deleteAccountTitle,
              style: TextStyle(
                fontSize: 15.5,
                fontWeight: FontWeight.w600,
                color: c.danger,
              ),
            ),
          ),
        ],
      ),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                s.deleteAccountSubtitle,
                style: TextStyle(fontSize: 12.5, color: c.muted),
              ),
              const SizedBox(height: 12),
              Container(
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: c.dangerSoft,
                  borderRadius: BorderRadius.circular(c.radius),
                ),
                child: Text(
                  s.deleteAccountCloudCheck,
                  style: TextStyle(
                    fontSize: 12,
                    height: 1.45,
                    color: c.dangerSoftForeground,
                  ),
                ),
              ),
              const SizedBox(height: 8),
              Container(
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: c.successSoft,
                  borderRadius: BorderRadius.circular(c.radius),
                ),
                child: Text(
                  s.deleteAccountLocalCheck,
                  style: TextStyle(
                    fontSize: 12,
                    height: 1.45,
                    color: c.successSoftForeground,
                  ),
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: _phraseCtrl,
                decoration: InputDecoration(
                  labelText: s.isZh
                      ? '输入 DELETE 或邮箱以确认'
                      : 'Type DELETE or your email to confirm',
                  hintText: widget.email.isNotEmpty ? widget.email : 'DELETE',
                ),
                onChanged: (_) => setState(() {}),
              ),
            ],
          ),
        ),
      ),
      actions: [
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          onPressed: () => Navigator.of(context).pop(),
          label: s.cancel,
        ),
        BryfoButton(
          variant: BryfoButtonVariant.danger,
          onPressed: matches ? () => Navigator.of(context).pop(typed) : null,
          label: s.deleteAccountConfirm,
        ),
      ],
    );
  }
}
