import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/network/api_error.dart';
import '../../../core/network/bryfo_api_client.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';

const List<String> _kAccountPalette = <String>[
  '#2563EB',
  '#0D9488',
  '#7C3AED',
  '#DB2777',
  '#EA580C',
  '#16A34A',
  '#4F46E5',
  '#475569',
];

Color _parseHexColor(String hex, Color fallback) {
  final cleaned = hex.trim().replaceFirst('#', '');
  if (cleaned.length == 6) {
    final value = int.tryParse('FF$cleaned', radix: 16);
    if (value != null) return Color(value);
  }
  if (cleaned.length == 8) {
    final value = int.tryParse(cleaned, radix: 16);
    if (value != null) return Color(value);
  }
  return fallback;
}

String _formatShortTime(String? iso, AppStrings s) {
  if (iso == null || iso.isEmpty) return s.isZh ? '尚未同步' : 'Never synced';
  final dt = DateTime.tryParse(iso)?.toLocal();
  if (dt == null) return iso;
  final now = DateTime.now();
  final diff = now.difference(dt);
  if (diff.inMinutes < 1) return s.isZh ? '刚刚' : 'Just now';
  if (diff.inHours < 1) {
    return s.isZh ? '${diff.inMinutes} 分钟前' : '${diff.inMinutes}m ago';
  }
  if (diff.inDays < 1) {
    return s.isZh ? '${diff.inHours} 小时前' : '${diff.inHours}h ago';
  }
  final y = dt.year.toString().padLeft(4, '0');
  final m = dt.month.toString().padLeft(2, '0');
  final d = dt.day.toString().padLeft(2, '0');
  return '$y-$m-$d';
}

/// Settings panel for connected mail accounts, presets/XOAUTH2 onboarding,
/// per-account profile editing, Dual-Impact disconnect confirmation, and
/// privacy alias providers (SimpleLogin / Addy.io).
class AccountsSettingsPanel extends StatefulWidget {
  const AccountsSettingsPanel({
    super.key,
    required this.apiClient,
    this.onAccountsChanged,
    this.onOpenUrl,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final VoidCallback? onAccountsChanged;
  final Future<bool> Function(Uri uri)? onOpenUrl;
  final AppStrings? strings;

  @override
  State<AccountsSettingsPanel> createState() => _AccountsSettingsPanelState();
}

class _AccountsSettingsPanelState extends State<AccountsSettingsPanel> {
  bool _loading = true;
  String? _error;
  List<MailAccount> _accounts = const [];
  List<ProviderPreset> _presets = const [];
  List<MailOAuthProviderInfo> _oauthProviders = const [];
  final Set<String> _busyAccountIds = <String>{};

  // Privacy alias provider state
  bool _aliasLoading = true;
  PrivacyAliasProviderView? _aliasProvider;
  List<PrivacyAlias> _aliases = const [];
  String _selectedAliasProvider = 'simplelogin';
  final TextEditingController _aliasEndpointCtrl = TextEditingController();
  final TextEditingController _aliasApiKeyCtrl = TextEditingController();
  bool _aliasSaving = false;
  String? _aliasError;
  String? _aliasMessage;

  @override
  void initState() {
    super.initState();
    _loadAll();
  }

  @override
  void didUpdateWidget(covariant AccountsSettingsPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.apiClient != widget.apiClient) {
      _loadAll();
    }
  }

  @override
  void dispose() {
    _aliasEndpointCtrl.dispose();
    _aliasApiKeyCtrl.dispose();
    super.dispose();
  }

  Future<void> _loadAll() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final results = await Future.wait<dynamic>([
        widget.apiClient.listAccounts(),
        widget.apiClient.listProviderPresets().catchError((_) => <ProviderPreset>[]),
        widget.apiClient
            .listMailOAuthProviders()
            .catchError((_) => <MailOAuthProviderInfo>[]),
      ]);
      if (!mounted) return;
      setState(() {
        _accounts = results[0] as List<MailAccount>;
        _presets = results[1] as List<ProviderPreset>;
        _oauthProviders = results[2] as List<MailOAuthProviderInfo>;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _formatError(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
    _loadAliases();
  }

  Future<void> _loadAliases() async {
    setState(() {
      _aliasLoading = true;
      _aliasError = null;
    });
    try {
      final view = await widget.apiClient.getAliasProvider();
      List<PrivacyAlias> aliases = const [];
      if (view.configured) {
        aliases = await widget.apiClient
            .listPrivacyAliases()
            .catchError((_) => <PrivacyAlias>[]);
      }
      if (!mounted) return;
      setState(() {
        _aliasProvider = view;
        _aliases = aliases;
        if (view.provider != null && view.provider!.isNotEmpty) {
          _selectedAliasProvider = view.provider!;
        }
        _aliasEndpointCtrl.text = view.endpoint ?? '';
        _aliasLoading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _aliasError = _formatError(e, widget.strings ?? AppStrings.maybeOf(context));
        _aliasLoading = false;
      });
    }
  }

  String _formatError(Object err, AppStrings s) {
    if (err is BryfoApiException) {
      return s.translateErrorCode(err.code, err.message);
    }
    return err.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
  }

  Future<void> _launchExternal(Uri uri) async {
    final opener = widget.onOpenUrl;
    if (opener != null) {
      await opener(uri);
      return;
    }
    await launchUrl(uri, mode: LaunchMode.externalApplication);
  }

  void _showSnack(String message, {bool isError = false}) {
    if (!mounted) return;
    final c = context.bryfo;
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text(message),
        backgroundColor: isError ? c.danger : null,
      ),
    );
  }

  Future<void> _syncAccount(MailAccount account, AppStrings s) async {
    setState(() => _busyAccountIds.add(account.id));
    try {
      await widget.apiClient.syncAccount(account.id);
      _showSnack(s.isZh ? '已触发同步：${account.email}' : 'Sync queued for ${account.email}');
      await _loadAll();
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    } finally {
      if (mounted) setState(() => _busyAccountIds.remove(account.id));
    }
  }

  Future<void> _backfillAccount(MailAccount account, AppStrings s) async {
    setState(() => _busyAccountIds.add(account.id));
    try {
      final resp = await widget.apiClient.backfillAccount(
        account.id,
        folderRole: 'inbox',
        asyncMode: true,
      );
      _showSnack(
        resp.queued
            ? (s.isZh ? '已加入历史回填队列' : 'History backfill queued')
            : (s.isZh
                ? '已拉取 ${resp.fetched ?? 0} 封历史邮件'
                : 'Fetched ${resp.fetched ?? 0} older messages'),
      );
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    } finally {
      if (mounted) setState(() => _busyAccountIds.remove(account.id));
    }
  }

  Future<void> _startOAuth(String providerId, AppStrings s) async {
    try {
      final authUrl = await widget.apiClient.startDesktopMailOAuth(providerId);
      final target = authUrl.isNotEmpty
          ? Uri.parse(authUrl)
          : Uri.parse(
              '${widget.apiClient.baseUrl}/api/v1/accounts/oauth/${Uri.encodeComponent(providerId)}/start?desktop=1',
            );
      await _launchExternal(target);
      _showSnack(
        s.isZh
            ? '已在系统浏览器中打开授权页面，完成后请刷新列表'
            : 'Authorization opened in your browser. Refresh after completing.',
      );
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    }
  }

  Future<void> _openAddAccountDialog(AppStrings s) async {
    final added = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => _AddAccountDialog(
        apiClient: widget.apiClient,
        presets: _presets,
        oauthProviders: _oauthProviders,
        strings: s,
        onOAuthStart: (provider) => _startOAuth(provider, s),
      ),
    );
    if (added == true) {
      widget.onAccountsChanged?.call();
      await _loadAll();
    }
  }

  Future<void> _openEditProfileDialog(MailAccount account, AppStrings s) async {
    final updated = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => _EditAccountProfileDialog(
        apiClient: widget.apiClient,
        account: account,
        strings: s,
      ),
    );
    if (updated == true) {
      widget.onAccountsChanged?.call();
      await _loadAll();
    }
  }

  Future<void> _confirmDisconnect(MailAccount account, AppStrings s) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) {
        final c = ctx.bryfo;
        return AlertDialog(
          title: Row(
            children: [
              Icon(Icons.link_off_rounded, size: 18, color: c.danger),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  s.isZh ? '断开邮箱账号' : 'Disconnect mail account',
                  style: TextStyle(
                    fontSize: 15,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
              ),
            ],
          ),
          content: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 440),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  s.isZh
                      ? '确定要将 ${account.email} 从 Bryfo 移除吗？请核对以下双向影响：'
                      : 'Remove ${account.email} from Bryfo? Review the impact below:',
                  style: TextStyle(fontSize: 12.5, height: 1.45, color: c.muted),
                ),
                const SizedBox(height: 12),
                _DualImpactChecklist(
                  removedTitle: s.isZh ? '将从 Bryfo 移除' : 'Erased from Bryfo',
                  removedItems: s.isZh
                      ? const [
                          '已加密存储的 IMAP/SMTP 凭证或 OAuth 授权令牌',
                          '该账号在 Bryfo 中同步的邮件索引、缓存附件与草稿',
                          '针对该账号的实时同步任务与标签关联',
                        ]
                      : const [
                          'Encrypted IMAP/SMTP credentials or OAuth tokens',
                          'Synced mail index, cached attachments, and drafts in Bryfo',
                          'Active sync tasks and label associations for this account',
                        ],
                  preservedTitle: s.isZh
                      ? '原邮箱服务器完全不受影响'
                      : 'Completely unaffected on provider server',
                  preservedItems: s.isZh
                      ? const [
                          '原邮箱中的所有邮件、文件夹与附件均完整保留',
                          '不会修改原邮箱密码或注销原邮箱账号',
                          '随时可以重新连接该邮箱账号',
                        ]
                      : const [
                          'All messages, folders, and attachments remain intact',
                          'Your mail provider password and account are untouched',
                          'You can reconnect this mailbox at any time',
                        ],
                ),
              ],
            ),
          ),
          actions: [
            BryfoButton(
              variant: BryfoButtonVariant.ghost,
              onPressed: () => Navigator.of(ctx).pop(false),
              label: s.cancel,
            ),
            BryfoButton(
              variant: BryfoButtonVariant.danger,
              icon: Icons.link_off_rounded,
              onPressed: () => Navigator.of(ctx).pop(true),
              label: s.isZh ? '确认断开' : 'Disconnect',
            ),
          ],
        );
      },
    );

    if (confirmed != true) return;
    setState(() => _busyAccountIds.add(account.id));
    try {
      await widget.apiClient.deleteAccount(account.id);
      _showSnack(
        s.isZh ? '已断开 ${account.email}' : 'Disconnected ${account.email}',
      );
      widget.onAccountsChanged?.call();
      await _loadAll();
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    } finally {
      if (mounted) setState(() => _busyAccountIds.remove(account.id));
    }
  }

  Future<void> _saveAliasProvider(AppStrings s) async {
    setState(() {
      _aliasSaving = true;
      _aliasError = null;
      _aliasMessage = null;
    });
    try {
      final view = await widget.apiClient.saveAliasProvider(
        provider: _selectedAliasProvider,
        endpoint: _aliasEndpointCtrl.text.trim().isEmpty
            ? null
            : _aliasEndpointCtrl.text.trim(),
        apiKey: _aliasApiKeyCtrl.text.trim().isEmpty
            ? null
            : _aliasApiKeyCtrl.text.trim(),
      );
      _aliasApiKeyCtrl.clear();
      if (!mounted) return;
      setState(() {
        _aliasProvider = view;
        _aliasSaving = false;
        _aliasMessage = s.isZh ? '隐私别名服务已保存' : 'Alias provider saved';
      });
      await _loadAliases();
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _aliasSaving = false;
        _aliasError = _formatError(e, s);
      });
    }
  }

  Future<void> _createAlias(AppStrings s) async {
    final noteCtrl = TextEditingController();
    final created = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(s.isZh ? '创建隐私别名' : 'Create privacy alias'),
        content: TextField(
          controller: noteCtrl,
          autofocus: true,
          decoration: InputDecoration(
            labelText: s.isZh ? '备注用途（可选）' : 'Note (optional)',
            hintText: s.isZh ? '例如：购物网站注册' : 'e.g., Shopping newsletters',
          ),
        ),
        actions: [
          BryfoButton(
            variant: BryfoButtonVariant.ghost,
            onPressed: () => Navigator.of(ctx).pop(false),
            label: s.cancel,
          ),
          BryfoButton(
            variant: BryfoButtonVariant.primary,
            onPressed: () => Navigator.of(ctx).pop(true),
            label: s.create,
          ),
        ],
      ),
    );
    if (created != true) return;
    try {
      final alias = await widget.apiClient.createPrivacyAlias(
        note: noteCtrl.text.trim().isEmpty ? null : noteCtrl.text.trim(),
      );
      await Clipboard.setData(ClipboardData(text: alias.email));
      _showSnack(
        s.isZh
            ? '已创建并复制别名：${alias.email}'
            : 'Created & copied alias: ${alias.email}',
      );
      await _loadAliases();
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    } finally {
      noteCtrl.dispose();
    }
  }

  Future<void> _toggleAlias(PrivacyAlias alias, bool enabled, AppStrings s) async {
    try {
      final updated = await widget.apiClient.updatePrivacyAlias(
        alias.id,
        enabled: enabled,
      );
      if (!mounted) return;
      setState(() {
        _aliases = _aliases
            .map((a) => a.id == updated.id ? updated : a)
            .toList(growable: false);
      });
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        Wrap(
          alignment: WrapAlignment.spaceBetween,
          crossAxisAlignment: WrapCrossAlignment.center,
          spacing: 12,
          runSpacing: 8,
          children: [
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  s.isZh ? '邮箱账号' : 'Mail Accounts',
                  style: TextStyle(
                    fontSize: 18,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 2),
                Text(
                  s.isZh
                      ? '管理已连接的 IMAP/SMTP 与 XOAUTH2 邮箱及隐私别名服务。'
                      : 'Manage connected IMAP/SMTP and XOAUTH2 mailboxes and privacy aliases.',
                  style: TextStyle(fontSize: 12.5, color: c.muted),
                ),
              ],
            ),
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                BryfoButton(
                  variant: BryfoButtonVariant.ghost,
                  compact: true,
                  icon: Icons.refresh_rounded,
                  onPressed: _loading ? null : _loadAll,
                  label: s.refresh,
                ),
                const SizedBox(width: 8),
                BryfoButton(
                  variant: BryfoButtonVariant.primary,
                  compact: true,
                  icon: Icons.add_rounded,
                  onPressed: () => _openAddAccountDialog(s),
                  label: s.addMailAccount,
                ),
              ],
            ),
          ],
        ),
        const SizedBox(height: 16),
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
        else if (_accounts.isEmpty)
          BryfoSurfaceCard(
            secondary: true,
            child: BryfoEmptyState(
              icon: Icons.mark_email_read_outlined,
              title: s.isZh ? '尚未连接邮箱账号' : 'No mail accounts connected',
              subtitle: s.isZh
                  ? '支持 Gmail / Outlook XOAUTH2 或任意标准 IMAP/SMTP 邮箱。'
                  : 'Connect Gmail / Outlook via XOAUTH2 or any standard IMAP/SMTP mailbox.',
              action: BryfoButton(
                variant: BryfoButtonVariant.primary,
                icon: Icons.add_rounded,
                onPressed: () => _openAddAccountDialog(s),
                label: s.addMailAccount,
              ),
            ),
          )
        else
          for (final account in _accounts) ...[
            _buildAccountCard(account, c, s),
            const SizedBox(height: 10),
          ],
        const SizedBox(height: 20),
        _buildAliasSection(c, s),
      ],
    );
  }

  Widget _buildAccountCard(MailAccount account, BryfoColors c, AppStrings s) {
    final busy = _busyAccountIds.contains(account.id);
    final dotColor = _parseHexColor(account.colorHex, c.accent);
    final hasError =
        account.syncStatus == 'error' || account.syncStatus == 'auth_required';
    final statusLabel = switch (account.syncStatus) {
      'syncing' => s.isZh ? '同步中' : 'Syncing',
      'error' => s.isZh ? '同步异常' : 'Sync error',
      'auth_required' => s.isZh ? '需重新授权' : 'Re-auth required',
      'paused' => s.isZh ? '已暂停' : 'Paused',
      _ => s.isZh ? '正常' : 'Connected',
    };
    final statusTone = switch (account.syncStatus) {
      'error' || 'auth_required' => c.danger,
      'syncing' => c.accent,
      'paused' => c.warning,
      _ => c.success,
    };

    return BryfoSurfaceCard(
      secondary: true,
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              BryfoStatusDot(color: dotColor, size: 10),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Flexible(
                          child: Text(
                            account.displayName.isNotEmpty
                                ? account.displayName
                                : account.email,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 13.5,
                              fontWeight: FontWeight.w600,
                              color: c.foreground,
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                        BryfoTagPill(label: statusLabel, tone: statusTone),
                      ],
                    ),
                    const SizedBox(height: 2),
                    Text(
                      account.email,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                ),
              ),
              Text(
                _formatShortTime(account.lastSyncAt, s),
                style: BryfoTypography.metaCaption(c),
              ),
            ],
          ),
          if (hasError &&
              account.lastError != null &&
              account.lastError!.trim().isNotEmpty) ...[
            const SizedBox(height: 10),
            BryfoErrorBanner(
              message: account.lastError!,
              title: s.isZh ? '最近同步错误' : 'Last sync error',
            ),
          ],
          const SizedBox(height: 10),
          Wrap(
            spacing: 6,
            runSpacing: 6,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              BryfoTagPill(
                label: '${account.imapHost}:${account.imapPort}',
              ),
              if (account.undoSendSeconds != null)
                BryfoTagPill(
                  label: s.isZh
                      ? '撤回发送 ${account.undoSendSeconds}s'
                      : 'Undo ${account.undoSendSeconds}s',
                ),
              if (account.authType == 'oauth' || account.authType == 'xoauth2')
                const BryfoTagPill(label: 'XOAUTH2'),
            ],
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 6,
            children: [
              BryfoButton(
                compact: true,
                variant: BryfoButtonVariant.secondary,
                icon: Icons.sync_rounded,
                loading: busy,
                onPressed: busy ? null : () => _syncAccount(account, s),
                label: s.isZh ? '立即同步' : 'Sync',
              ),
              BryfoButton(
                compact: true,
                variant: BryfoButtonVariant.ghost,
                icon: Icons.history_rounded,
                onPressed: busy ? null : () => _backfillAccount(account, s),
                label: s.isZh ? '历史回填' : 'Backfill history',
              ),
              BryfoButton(
                compact: true,
                variant: BryfoButtonVariant.ghost,
                icon: Icons.edit_outlined,
                onPressed: busy
                    ? null
                    : () => _openEditProfileDialog(account, s),
                label: s.isZh ? '发件资料与签名' : 'Edit profile',
              ),
              BryfoButton(
                compact: true,
                variant: BryfoButtonVariant.ghost,
                icon: Icons.link_off_rounded,
                onPressed: busy ? null : () => _confirmDisconnect(account, s),
                label: s.isZh ? '断开连接' : 'Disconnect',
              ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildAliasSection(BryfoColors c, AppStrings s) {
    final configured = _aliasProvider?.configured ?? false;
    return BryfoSurfaceCard(
      padding: const EdgeInsets.all(16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(Icons.alternate_email_rounded, size: 18, color: c.accent),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  s.isZh ? '隐私邮箱别名服务' : 'Privacy Alias Provider',
                  style: TextStyle(
                    fontSize: 14.5,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
              ),
              if (configured)
                BryfoTagPill(
                  label: s.enabled,
                  tone: c.success,
                ),
            ],
          ),
          const SizedBox(height: 4),
          Text(
            s.isZh
                ? '连接 SimpleLogin 或 Addy.io，一键生成一次性转发别名保护真实邮箱。'
                : 'Connect SimpleLogin or Addy.io to generate disposable forwarding aliases.',
            style: TextStyle(fontSize: 12, color: c.muted),
          ),
          const SizedBox(height: 12),
          if (_aliasError != null) ...[
            BryfoErrorBanner(message: _aliasError!),
            const SizedBox(height: 10),
          ],
          if (_aliasMessage != null) ...[
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
              decoration: BoxDecoration(
                color: c.successSoft,
                borderRadius: BorderRadius.circular(c.radius),
              ),
              child: Text(
                _aliasMessage!,
                style: TextStyle(fontSize: 12, color: c.successSoftForeground),
              ),
            ),
            const SizedBox(height: 10),
          ],
          if (_aliasLoading)
            const Padding(
              padding: EdgeInsets.symmetric(vertical: 12),
              child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
            )
          else ...[
            Wrap(
              spacing: 10,
              runSpacing: 10,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                SizedBox(
                  width: 210,
                  child: DropdownButtonFormField<String>(
                    isExpanded: true,
                    initialValue: _selectedAliasProvider,
                    decoration: InputDecoration(
                      labelText: s.isZh ? '服务商' : 'Provider',
                    ),
                    items: const [
                      DropdownMenuItem(
                        value: 'simplelogin',
                        child: Text('SimpleLogin'),
                      ),
                      DropdownMenuItem(
                        value: 'addy',
                        child: Text('Addy.io'),
                      ),
                    ],
                    onChanged: (v) {
                      if (v != null) setState(() => _selectedAliasProvider = v);
                    },
                  ),
                ),
                SizedBox(
                  width: 240,
                  child: TextField(
                    controller: _aliasEndpointCtrl,
                    decoration: InputDecoration(
                      labelText: s.isZh ? '自定义实例地址（可选）' : 'Endpoint (optional)',
                      hintText: _selectedAliasProvider == 'addy'
                          ? 'https://app.addy.io'
                          : 'https://app.simplelogin.io',
                    ),
                  ),
                ),
                SizedBox(
                  width: 240,
                  child: TextField(
                    controller: _aliasApiKeyCtrl,
                    obscureText: true,
                    decoration: InputDecoration(
                      labelText: 'API Key',
                      hintText: (_aliasProvider?.hasApiKey ?? false)
                          ? (s.isZh ? '已配置，留空保持不变' : 'Configured (leave blank to keep)')
                          : (s.isZh ? '输入 API Key' : 'Enter API Key'),
                    ),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 12),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                BryfoButton(
                  variant: BryfoButtonVariant.primary,
                  compact: true,
                  loading: _aliasSaving,
                  onPressed: _aliasSaving ? null : () => _saveAliasProvider(s),
                  label: s.save,
                ),
                if (configured)
                  BryfoButton(
                    variant: BryfoButtonVariant.secondary,
                    compact: true,
                    icon: Icons.add_rounded,
                    onPressed: () => _createAlias(s),
                    label: s.isZh ? '新建别名' : 'New alias',
                  ),
              ],
            ),
            if (configured && _aliases.isNotEmpty) ...[
              const SizedBox(height: 14),
              const Divider(height: 1),
              const SizedBox(height: 8),
              for (final alias in _aliases)
                Padding(
                  padding: const EdgeInsets.symmetric(vertical: 4),
                  child: Row(
                    children: [
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              alias.email,
                              style: BryfoTypography.monoMeta(c, fontSize: 12),
                            ),
                            if (alias.note.isNotEmpty)
                              Text(
                                alias.note,
                                style: BryfoTypography.metaCaption(c),
                              ),
                          ],
                        ),
                      ),
                      Text(
                        '${alias.forwardCount}↗ / ${alias.blockCount}⊘',
                        style: BryfoTypography.metaCaption(c),
                      ),
                      const SizedBox(width: 6),
                      IconButton(
                        tooltip: s.copy,
                        iconSize: 16,
                        visualDensity: VisualDensity.compact,
                        onPressed: () async {
                          await Clipboard.setData(
                            ClipboardData(text: alias.email),
                          );
                          _showSnack(s.copied);
                        },
                        icon: const Icon(Icons.copy_rounded),
                      ),
                      Switch(
                        value: alias.enabled,
                        onChanged: (v) => _toggleAlias(alias, v, s),
                      ),
                    ],
                  ),
                ),
            ],
          ],
        ],
      ),
    );
  }
}

class _DualImpactChecklist extends StatelessWidget {
  const _DualImpactChecklist({
    required this.removedTitle,
    required this.removedItems,
    required this.preservedTitle,
    required this.preservedItems,
  });

  final String removedTitle;
  final List<String> removedItems;
  final String preservedTitle;
  final List<String> preservedItems;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(
            color: c.dangerSoft,
            borderRadius: BorderRadius.circular(c.radius),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Icon(
                    Icons.delete_outline_rounded,
                    size: 15,
                    color: c.dangerSoftForeground,
                  ),
                  const SizedBox(width: 6),
                  Text(
                    removedTitle,
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: FontWeight.w600,
                      color: c.dangerSoftForeground,
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              for (final item in removedItems)
                Padding(
                  padding: const EdgeInsets.only(bottom: 3),
                  child: Text(
                    '• $item',
                    style: TextStyle(
                      fontSize: 11.5,
                      height: 1.4,
                      color: c.dangerSoftForeground,
                    ),
                  ),
                ),
            ],
          ),
        ),
        const SizedBox(height: 8),
        Container(
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(
            color: c.successSoft,
            borderRadius: BorderRadius.circular(c.radius),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Icon(
                    Icons.verified_user_outlined,
                    size: 15,
                    color: c.successSoftForeground,
                  ),
                  const SizedBox(width: 6),
                  Text(
                    preservedTitle,
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: FontWeight.w600,
                      color: c.successSoftForeground,
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              for (final item in preservedItems)
                Padding(
                  padding: const EdgeInsets.only(bottom: 3),
                  child: Text(
                    '• $item',
                    style: TextStyle(
                      fontSize: 11.5,
                      height: 1.4,
                      color: c.successSoftForeground,
                    ),
                  ),
                ),
            ],
          ),
        ),
      ],
    );
  }
}

class _AddAccountDialog extends StatefulWidget {
  const _AddAccountDialog({
    required this.apiClient,
    required this.presets,
    required this.oauthProviders,
    required this.strings,
    required this.onOAuthStart,
  });

  final BryfoApiClient apiClient;
  final List<ProviderPreset> presets;
  final List<MailOAuthProviderInfo> oauthProviders;
  final AppStrings strings;
  final ValueChanged<String> onOAuthStart;

  @override
  State<_AddAccountDialog> createState() => _AddAccountDialogState();
}

class _AddAccountDialogState extends State<_AddAccountDialog> {
  final _emailCtrl = TextEditingController();
  final _nameCtrl = TextEditingController();
  final _imapHostCtrl = TextEditingController();
  final _imapPortCtrl = TextEditingController(text: '993');
  final _smtpHostCtrl = TextEditingController();
  final _smtpPortCtrl = TextEditingController(text: '465');
  final _userCtrl = TextEditingController();
  final _passCtrl = TextEditingController();

  String _presetId = 'custom';
  String _imapSec = 'tls';
  String _smtpSec = 'tls';
  bool _serverSavesSent = true;
  String _colorHex = _kAccountPalette.first;
  bool _saving = false;
  String? _error;

  @override
  void dispose() {
    _emailCtrl.dispose();
    _nameCtrl.dispose();
    _imapHostCtrl.dispose();
    _imapPortCtrl.dispose();
    _smtpHostCtrl.dispose();
    _smtpPortCtrl.dispose();
    _userCtrl.dispose();
    _passCtrl.dispose();
    super.dispose();
  }

  void _applyPreset(ProviderPreset preset) {
    setState(() {
      _presetId = preset.id;
      _imapHostCtrl.text = preset.imapHost;
      _imapPortCtrl.text = '${preset.imapPort}';
      _imapSec = preset.imapSecurity;
      _smtpHostCtrl.text = preset.smtpHost;
      _smtpPortCtrl.text = '${preset.smtpPort}';
      _smtpSec = preset.smtpSecurity;
      _serverSavesSent = preset.serverSavesSent;
      _colorHex = preset.defaultColor;
    });
  }

  Future<void> _submit() async {
    final s = widget.strings;
    final email = _emailCtrl.text.trim();
    final imapHost = _imapHostCtrl.text.trim();
    final smtpHost = _smtpHostCtrl.text.trim();
    final password = _passCtrl.text;
    if (email.isEmpty || imapHost.isEmpty || smtpHost.isEmpty || password.isEmpty) {
      setState(() {
        _error = s.isZh
            ? '请填写邮箱地址、IMAP/SMTP 主机与密码/授权码'
            : 'Please fill in email, IMAP/SMTP hosts, and password/app token';
      });
      return;
    }

    setState(() {
      _saving = true;
      _error = null;
    });

    try {
      await widget.apiClient.addAccount(
        email: email,
        displayName: _nameCtrl.text.trim().isNotEmpty
            ? _nameCtrl.text.trim()
            : email.split('@').first,
        providerPreset: _presetId,
        imapHost: imapHost,
        imapPort: int.tryParse(_imapPortCtrl.text.trim()) ?? 993,
        imapSecurity: _imapSec,
        smtpHost: smtpHost,
        smtpPort: int.tryParse(_smtpPortCtrl.text.trim()) ?? 465,
        smtpSecurity: _smtpSec,
        username: _userCtrl.text.trim().isNotEmpty
            ? _userCtrl.text.trim()
            : email,
        password: password,
        serverSavesSent: _serverSavesSent,
        colorHex: _colorHex,
      );
      if (!mounted) return;
      Navigator.of(context).pop(true);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = e is BryfoApiException
            ? s.translateErrorCode(e.code, e.message)
            : e.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings;
    final enabledOAuth =
        widget.oauthProviders.where((p) => p.enabled).toList(growable: false);

    return AlertDialog(
      title: Text(
        s.addMailAccount,
        style: TextStyle(
          fontSize: 16,
          fontWeight: FontWeight.w600,
          color: c.foreground,
        ),
      ),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 520, maxHeight: 560),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (enabledOAuth.isNotEmpty) ...[
                Text(
                  s.isZh ? '一键 OAuth 授权连接' : 'One-click OAuth sign-in',
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: c.muted,
                  ),
                ),
                const SizedBox(height: 8),
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    for (final p in enabledOAuth)
                      BryfoButton(
                        variant: BryfoButtonVariant.secondary,
                        icon: Icons.open_in_browser_rounded,
                        onPressed: () {
                          Navigator.of(context).pop(false);
                          widget.onOAuthStart(p.id);
                        },
                        label: s.isZh ? '使用 ${p.name} 登录' : 'Connect ${p.name}',
                      ),
                  ],
                ),
                const SizedBox(height: 14),
                const Divider(height: 1),
                const SizedBox(height: 14),
              ],
              if (widget.presets.isNotEmpty) ...[
                Text(
                  s.isZh ? '常用邮箱预设' : 'Provider presets',
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: c.muted,
                  ),
                ),
                const SizedBox(height: 8),
                Wrap(
                  spacing: 6,
                  runSpacing: 6,
                  children: [
                    for (final preset in widget.presets)
                      ChoiceChip(
                        label: Text(preset.name),
                        selected: _presetId == preset.id,
                        onSelected: (_) => _applyPreset(preset),
                      ),
                  ],
                ),
                const SizedBox(height: 14),
              ],
              TextField(
                controller: _emailCtrl,
                keyboardType: TextInputType.emailAddress,
                decoration: InputDecoration(labelText: s.emailLabel),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: _nameCtrl,
                decoration: InputDecoration(
                  labelText: s.isZh ? '显示名称' : 'Display name',
                ),
              ),
              const SizedBox(height: 10),
              Row(
                children: [
                  Expanded(
                    flex: 3,
                    child: TextField(
                      controller: _imapHostCtrl,
                      decoration: const InputDecoration(labelText: 'IMAP Host'),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: TextField(
                      controller: _imapPortCtrl,
                      keyboardType: TextInputType.number,
                      decoration: const InputDecoration(labelText: 'Port'),
                    ),
                  ),
                  const SizedBox(width: 8),
                  SizedBox(
                    width: 120,
                    child: DropdownButtonFormField<String>(
                      isExpanded: true,
                      initialValue: _imapSec,
                      decoration: const InputDecoration(labelText: 'TLS'),
                      items: const [
                        DropdownMenuItem(value: 'tls', child: Text('TLS')),
                        DropdownMenuItem(
                          value: 'starttls',
                          child: Text('STARTTLS'),
                        ),
                      ],
                      onChanged: (v) {
                        if (v != null) setState(() => _imapSec = v);
                      },
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 10),
              Row(
                children: [
                  Expanded(
                    flex: 3,
                    child: TextField(
                      controller: _smtpHostCtrl,
                      decoration: const InputDecoration(labelText: 'SMTP Host'),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: TextField(
                      controller: _smtpPortCtrl,
                      keyboardType: TextInputType.number,
                      decoration: const InputDecoration(labelText: 'Port'),
                    ),
                  ),
                  const SizedBox(width: 8),
                  SizedBox(
                    width: 120,
                    child: DropdownButtonFormField<String>(
                      isExpanded: true,
                      initialValue: _smtpSec,
                      decoration: const InputDecoration(labelText: 'TLS'),
                      items: const [
                        DropdownMenuItem(value: 'tls', child: Text('TLS')),
                        DropdownMenuItem(
                          value: 'starttls',
                          child: Text('STARTTLS'),
                        ),
                      ],
                      onChanged: (v) {
                        if (v != null) setState(() => _smtpSec = v);
                      },
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 10),
              TextField(
                controller: _userCtrl,
                decoration: InputDecoration(
                  labelText: s.isZh ? '登录用户名（留空同邮箱）' : 'Username (defaults to email)',
                ),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: _passCtrl,
                obscureText: true,
                decoration: InputDecoration(
                  labelText: s.isZh ? '密码 / 应用专用授权码' : 'Password / App password',
                ),
              ),
              const SizedBox(height: 10),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: Text(
                  s.isZh ? '服务器自动保存已发送邮件' : 'Server saves sent messages',
                  style: TextStyle(fontSize: 13, color: c.foreground),
                ),
                value: _serverSavesSent,
                onChanged: (v) => setState(() => _serverSavesSent = v),
              ),
              const SizedBox(height: 6),
              Text(
                s.isZh ? '账号标识颜色' : 'Account color',
                style: TextStyle(fontSize: 12, color: c.muted),
              ),
              const SizedBox(height: 6),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  for (final hex in _kAccountPalette)
                    InkWell(
                      onTap: () => setState(() => _colorHex = hex),
                      borderRadius: BorderRadius.circular(14),
                      child: Container(
                        width: 26,
                        height: 26,
                        decoration: BoxDecoration(
                          color: _parseHexColor(hex, c.accent),
                          shape: BoxShape.circle,
                          border: Border.all(
                            color: _colorHex.toUpperCase() == hex.toUpperCase()
                                ? c.focus
                                : Colors.transparent,
                            width: 2.5,
                          ),
                        ),
                      ),
                    ),
                ],
              ),
              if (_error != null) ...[
                const SizedBox(height: 12),
                BryfoErrorBanner(message: _error!),
              ],
            ],
          ),
        ),
      ),
      actions: [
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          onPressed: _saving ? null : () => Navigator.of(context).pop(false),
          label: s.cancel,
        ),
        BryfoButton(
          variant: BryfoButtonVariant.primary,
          loading: _saving,
          onPressed: _saving ? null : _submit,
          label: s.add,
        ),
      ],
    );
  }
}

class _EditAccountProfileDialog extends StatefulWidget {
  const _EditAccountProfileDialog({
    required this.apiClient,
    required this.account,
    required this.strings,
  });

  final BryfoApiClient apiClient;
  final MailAccount account;
  final AppStrings strings;

  @override
  State<_EditAccountProfileDialog> createState() =>
      _EditAccountProfileDialogState();
}

class _EditAccountProfileDialogState extends State<_EditAccountProfileDialog> {
  late final TextEditingController _nameCtrl;
  late final TextEditingController _sigCtrl;
  late final TextEditingController _aliasesCtrl;
  late int _undoSeconds;
  bool _saving = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _nameCtrl = TextEditingController(text: widget.account.displayName);
    _sigCtrl = TextEditingController(text: widget.account.signatureHtml ?? '');
    _aliasesCtrl = TextEditingController(
      text: (widget.account.sendAsAliases ?? const []).join(', '),
    );
    _undoSeconds = (widget.account.undoSendSeconds ?? 5).clamp(0, 30);
  }

  @override
  void dispose() {
    _nameCtrl.dispose();
    _sigCtrl.dispose();
    _aliasesCtrl.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final s = widget.strings;
    setState(() {
      _saving = true;
      _error = null;
    });
    try {
      await widget.apiClient.updateAccount(
        widget.account.id,
        displayName: _nameCtrl.text.trim(),
      );
      final aliases = _aliasesCtrl.text
          .split(',')
          .map((e) => e.trim())
          .where((e) => e.isNotEmpty)
          .toList(growable: false);
      await widget.apiClient.updateAccountProfile(
        widget.account.id,
        signatureHtml: _sigCtrl.text,
        sendAsAliases: aliases,
        undoSendSeconds: _undoSeconds,
      );
      if (!mounted) return;
      Navigator.of(context).pop(true);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = e is BryfoApiException
            ? s.translateErrorCode(e.code, e.message)
            : e.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings;
    return AlertDialog(
      title: Text(
        s.isZh ? '编辑发件资料与签名' : 'Edit account profile',
        style: TextStyle(
          fontSize: 15.5,
          fontWeight: FontWeight.w600,
          color: c.foreground,
        ),
      ),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 460),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                widget.account.email,
                style: BryfoTypography.metaCaption(c),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: _nameCtrl,
                decoration: InputDecoration(
                  labelText: s.isZh ? '显示名称' : 'Display name',
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: _sigCtrl,
                minLines: 3,
                maxLines: 6,
                style: BryfoTypography.monoMeta(c, fontSize: 12),
                decoration: InputDecoration(
                  labelText: s.isZh ? 'HTML 签名' : 'HTML signature',
                  hintText: '<p>Best regards,<br/>Alex</p>',
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: _aliasesCtrl,
                decoration: InputDecoration(
                  labelText: s.isZh ? '发件别名（逗号分隔）' : 'Send-as aliases (comma-separated)',
                  hintText: 'alias1@example.com, alias2@example.com',
                ),
              ),
              const SizedBox(height: 14),
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text(
                    s.isZh ? '撤回发送延迟' : 'Undo-send delay',
                    style: TextStyle(fontSize: 13, color: c.foreground),
                  ),
                  Text(
                    '${_undoSeconds}s',
                    style: BryfoTypography.monoMeta(c, fontSize: 12.5),
                  ),
                ],
              ),
              Slider(
                value: _undoSeconds.toDouble(),
                min: 0,
                max: 30,
                divisions: 30,
                label: '${_undoSeconds}s',
                onChanged: (v) => setState(() => _undoSeconds = v.round()),
              ),
              if (_error != null) ...[
                const SizedBox(height: 8),
                BryfoErrorBanner(message: _error!),
              ],
            ],
          ),
        ),
      ),
      actions: [
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          onPressed: _saving ? null : () => Navigator.of(context).pop(false),
          label: s.cancel,
        ),
        BryfoButton(
          variant: BryfoButtonVariant.primary,
          loading: _saving,
          onPressed: _saving ? null : _save,
          label: s.save,
        ),
      ],
    );
  }
}
