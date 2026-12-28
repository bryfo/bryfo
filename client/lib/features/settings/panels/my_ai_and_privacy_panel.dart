import 'package:material_ui/material_ui.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/network/api_error.dart';
import '../../../core/network/bryfo_api_client.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';

String _formatAiError(Object err, AppStrings s) {
  if (err is BryfoApiException) {
    if (err.code == 'BYOK_SSRF_BLOCKED') {
      return s.isZh
          ? 'BYOK 地址被安全策略拦截（BYOK_SSRF_BLOCKED）：个人自定义 API 必须使用公网可访问的 HTTPS/HTTP 地址，禁止指向本机、局域网或云元数据 IP。'
          : 'Endpoint blocked by SSRF policy (BYOK_SSRF_BLOCKED): Personal BYOK endpoints must resolve to public IP addresses. Localhost, LAN, and cloud metadata addresses are strictly blocked.';
    }
    if (err.code == 'API_KEY_REQUIRED_ON_ORIGIN_CHANGE') {
      return s.isZh
          ? '修改了 API 地址域名，出于安全考虑请重新输入对应的 API Key。'
          : 'API endpoint origin changed. Please re-enter the API Key for security.';
    }
    return s.translateErrorCode(err.code, err.message);
  }
  return err.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
}

// =============================================================================
// 1. My AI Settings Panel
// =============================================================================

/// Personal AI provider configuration (Site AI vs BYOK), live model probing,
/// auto-predraft & digest toggles, and personal writing style extraction.
class MyAISettingsPanel extends StatefulWidget {
  const MyAISettingsPanel({
    super.key,
    required this.apiClient,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final AppStrings? strings;

  @override
  State<MyAISettingsPanel> createState() => _MyAISettingsPanelState();
}

class _MyAISettingsPanelState extends State<MyAISettingsPanel> {
  bool _loading = true;
  bool _saving = false;
  bool _probing = false;
  bool _learningStyle = false;
  String? _error;
  String? _statusMsg;

  UserAIConfig _config = const UserAIConfig();
  List<AIModelOption> _siteModels = const [];
  List<String> _probedModels = const [];

  String _mode = 'site';
  String _siteChatModel = '';
  String _byokChatModel = '';
  String _byokClassifyModel = '';
  bool _autoPredraft = false;
  bool _digestEnabled = false;
  bool _styleEnabled = false;
  String _styleProfile = '';
  int? _styleSamples;

  final TextEditingController _baseUrlCtrl = TextEditingController();
  final TextEditingController _apiKeyCtrl = TextEditingController();
  final TextEditingController _userAgentCtrl = TextEditingController();
  final TextEditingController _customChatModelCtrl = TextEditingController();
  final TextEditingController _customClassifyModelCtrl = TextEditingController();

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(covariant MyAISettingsPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.apiClient != widget.apiClient) {
      _load();
    }
  }

  @override
  void dispose() {
    _baseUrlCtrl.dispose();
    _apiKeyCtrl.dispose();
    _userAgentCtrl.dispose();
    _customChatModelCtrl.dispose();
    _customClassifyModelCtrl.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
      _statusMsg = null;
    });
    try {
      final res = await widget.apiClient.getMyAIConfig();
      if (!mounted) return;
      final cfg = res.config;
      setState(() {
        _config = cfg;
        _siteModels = res.siteModels;
        _mode = cfg.mode == 'byok' ? 'byok' : 'site';
        _siteChatModel = cfg.siteChatModel;
        _byokChatModel = cfg.byokChatModel;
        _byokClassifyModel = cfg.byokClassifyModel;
        _autoPredraft = cfg.autoPredraftEnabled;
        _digestEnabled = cfg.digestEnabled;
        _styleEnabled = cfg.writingStyleEnabled;
        _styleProfile = cfg.writingStyleProfile;
        _baseUrlCtrl.text = cfg.byokBaseUrl;
        _userAgentCtrl.text = cfg.byokUserAgent;
        _customChatModelCtrl.text = cfg.byokChatModel;
        _customClassifyModelCtrl.text = cfg.byokClassifyModel;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _formatAiError(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
  }

  Future<void> _probeModels(AppStrings s) async {
    final baseUrl = _baseUrlCtrl.text.trim();
    if (baseUrl.isEmpty) {
      setState(() {
        _error = s.isZh ? '请先输入 API Base URL' : 'Enter an API Base URL first';
      });
      return;
    }
    setState(() {
      _probing = true;
      _error = null;
      _statusMsg = null;
    });
    try {
      final result = await widget.apiClient.probeMyBYOKModels(
        baseUrl: baseUrl,
        apiKey: _apiKeyCtrl.text.trim().isEmpty ? null : _apiKeyCtrl.text.trim(),
        userAgent: _userAgentCtrl.text.trim().isEmpty
            ? null
            : _userAgentCtrl.text.trim(),
      );
      final rawModels = result['models'];
      final parsed = <String>[];
      if (rawModels is List) {
        for (final item in rawModels) {
          if (item is String && item.isNotEmpty) {
            parsed.add(item);
          } else if (item is Map && item['id'] != null) {
            parsed.add(item['id'].toString());
          }
        }
      }
      if (!mounted) return;
      setState(() {
        _probedModels = parsed;
        if (parsed.isNotEmpty && _byokChatModel.isEmpty) {
          _byokChatModel = parsed.first;
          _customChatModelCtrl.text = parsed.first;
        }
        if (parsed.isNotEmpty && _byokClassifyModel.isEmpty) {
          _byokClassifyModel = parsed.first;
          _customClassifyModelCtrl.text = parsed.first;
        }
        _probing = false;
        _statusMsg = s.isZh
            ? '探测成功，共发现 ${parsed.length} 个可用模型'
            : 'Probe succeeded: ${parsed.length} models discovered';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _probing = false;
        _error = _formatAiError(e, s);
      });
    }
  }

  Future<void> _save(AppStrings s) async {
    setState(() {
      _saving = true;
      _error = null;
      _statusMsg = null;
    });
    try {
      final chatModel = _customChatModelCtrl.text.trim().isNotEmpty
          ? _customChatModelCtrl.text.trim()
          : _byokChatModel;
      final classifyModel = _customClassifyModelCtrl.text.trim().isNotEmpty
          ? _customClassifyModelCtrl.text.trim()
          : _byokClassifyModel;

      final saved = await widget.apiClient.saveMyAIConfig(
        UserAIConfigUpdate(
          mode: _mode,
          siteChatModel: _siteChatModel,
          byokBaseUrl: _baseUrlCtrl.text.trim(),
          byokApiKey:
              _apiKeyCtrl.text.trim().isEmpty ? null : _apiKeyCtrl.text.trim(),
          byokChatModel: chatModel,
          byokClassifyModel: classifyModel,
          byokUserAgent: _userAgentCtrl.text.trim(),
          autoPredraftEnabled: _autoPredraft,
          digestEnabled: _digestEnabled,
          writingStyleEnabled: _styleEnabled,
        ),
      );
      _apiKeyCtrl.clear();
      if (!mounted) return;
      setState(() {
        _config = saved;
        _byokChatModel = saved.byokChatModel;
        _byokClassifyModel = saved.byokClassifyModel;
        _saving = false;
        _statusMsg = s.isZh ? 'AI 配置已保存' : 'AI settings saved';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = _formatAiError(e, s);
      });
    }
  }

  Future<void> _learnStyle(AppStrings s) async {
    setState(() {
      _learningStyle = true;
      _error = null;
      _statusMsg = null;
    });
    try {
      final res = await widget.apiClient.learnMyWritingStyle();
      if (!mounted) return;
      setState(() {
        _styleProfile = res.profile;
        _styleSamples = res.sampleCount;
        _styleEnabled = res.enabled;
        _learningStyle = false;
        _statusMsg = s.isZh
            ? '已从 ${res.sampleCount} 封已发邮件中学习你的写作风格'
            : 'Learned writing style from ${res.sampleCount} sent messages';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _learningStyle = false;
        _error = _formatAiError(e, s);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);

    final byokChoices = <String>{
      ..._probedModels,
      if (_byokChatModel.isNotEmpty) _byokChatModel,
      if (_byokClassifyModel.isNotEmpty) _byokClassifyModel,
    }.toList(growable: false);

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
                  s.isZh ? '我的 AI 模型与风格' : 'My AI & Style',
                  style: TextStyle(
                    fontSize: 18,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 2),
                Text(
                  s.isZh
                      ? '选择站点托管模型或配置个人 OpenAI 兼容 BYOK 密钥。'
                      : 'Use site-provided AI models or bring your own OpenAI-compatible API key.',
                  style: TextStyle(fontSize: 12.5, color: c.muted),
                ),
              ],
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              loading: _saving,
              onPressed: _loading || _saving ? null : () => _save(s),
              label: s.save,
            ),
          ],
        ),
        const SizedBox(height: 14),
        if (_error != null) ...[
          BryfoErrorBanner(message: _error!),
          const SizedBox(height: 12),
        ],
        if (_statusMsg != null) ...[
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
            decoration: BoxDecoration(
              color: c.successSoft,
              borderRadius: BorderRadius.circular(c.radius),
            ),
            child: Text(
              _statusMsg!,
              style: TextStyle(fontSize: 12, color: c.successSoftForeground),
            ),
          ),
          const SizedBox(height: 12),
        ],
        if (_loading)
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 32),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          )
        else ...[
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  s.isZh ? 'AI 服务模式' : 'AI Provider Mode',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 10),
                SegmentedButton<String>(
                  showSelectedIcon: false,
                  segments: [
                    ButtonSegment(
                      value: 'site',
                      icon: const Icon(Icons.cloud_outlined, size: 15),
                      label: Text(s.isZh ? '站点模型' : 'Site AI'),
                    ),
                    if (_config.allowByok)
                      ButtonSegment(
                        value: 'byok',
                        icon: const Icon(Icons.key_rounded, size: 15),
                        label: Text(s.isZh ? '个人密钥 (BYOK)' : 'Personal BYOK'),
                      ),
                  ],
                  selected: <String>{_mode},
                  onSelectionChanged: (sel) {
                    if (sel.isNotEmpty) setState(() => _mode = sel.first);
                  },
                ),
                const SizedBox(height: 14),
                if (_mode == 'site') ...[
                  if (_siteModels.isNotEmpty)
                    DropdownButtonFormField<String>(
                      isExpanded: true,
                      initialValue: _siteModels
                              .any((m) => m.modelId == _siteChatModel)
                          ? _siteChatModel
                          : _siteModels.first.modelId,
                      decoration: InputDecoration(
                        labelText: s.isZh ? '对话与总结模型' : 'Chat model',
                      ),
                      items: [
                        for (final m in _siteModels)
                          DropdownMenuItem(
                            value: m.modelId,
                            child: Text(
                              m.displayName.isNotEmpty
                                  ? m.displayName
                                  : m.modelId,
                            ),
                          ),
                      ],
                      onChanged: (v) {
                        if (v != null) setState(() => _siteChatModel = v);
                      },
                    )
                  else
                    Text(
                      s.isZh
                          ? '当前使用站点默认模型。'
                          : 'Using the site default AI model.',
                      style: TextStyle(fontSize: 12.5, color: c.muted),
                    ),
                ] else ...[
                  TextField(
                    controller: _baseUrlCtrl,
                    decoration: InputDecoration(
                      labelText: 'BYOK Base URL',
                      hintText: 'https://api.openai.com/v1',
                      helperText: s.isZh
                          ? '仅允许公网地址（禁止内网/回环 IP）'
                          : 'Public endpoints only (SSRF protected)',
                    ),
                  ),
                  const SizedBox(height: 10),
                  TextField(
                    controller: _apiKeyCtrl,
                    obscureText: true,
                    decoration: InputDecoration(
                      labelText: 'API Key',
                      hintText: _config.byokHasApiKey
                          ? (s.isZh
                              ? '已保存密钥（留空保持不变，变更域名时需重填）'
                              : 'Key saved (leave blank unless origin changed)')
                          : 'sk-...',
                    ),
                  ),
                  const SizedBox(height: 10),
                  TextField(
                    controller: _userAgentCtrl,
                    decoration: InputDecoration(
                      labelText: s.isZh ? '自定义 User-Agent（可选）' : 'Custom User-Agent (optional)',
                    ),
                  ),
                  const SizedBox(height: 12),
                  Align(
                    alignment: Alignment.centerLeft,
                    child: BryfoButton(
                      variant: BryfoButtonVariant.secondary,
                      icon: Icons.radar_rounded,
                      loading: _probing,
                      onPressed: _probing ? null : () => _probeModels(s),
                      label: s.isZh ? '探测可用模型' : 'Probe Models',
                    ),
                  ),
                  const SizedBox(height: 12),
                  if (byokChoices.isNotEmpty) ...[
                    DropdownButtonFormField<String>(
                      isExpanded: true,
                      initialValue: byokChoices.contains(_byokChatModel)
                          ? _byokChatModel
                          : byokChoices.first,
                      decoration: InputDecoration(
                        labelText: s.isZh ? '对话与草稿模型' : 'Chat & compose model',
                      ),
                      items: [
                        for (final id in byokChoices)
                          DropdownMenuItem(value: id, child: Text(id)),
                      ],
                      onChanged: (v) {
                        if (v != null) {
                          setState(() {
                            _byokChatModel = v;
                            _customChatModelCtrl.text = v;
                          });
                        }
                      },
                    ),
                    const SizedBox(height: 10),
                    DropdownButtonFormField<String>(
                      isExpanded: true,
                      initialValue: byokChoices.contains(_byokClassifyModel)
                          ? _byokClassifyModel
                          : byokChoices.first,
                      decoration: InputDecoration(
                        labelText: s.isZh ? '分类与摘要模型' : 'Classify & summary model',
                      ),
                      items: [
                        for (final id in byokChoices)
                          DropdownMenuItem(value: id, child: Text(id)),
                      ],
                      onChanged: (v) {
                        if (v != null) {
                          setState(() {
                            _byokClassifyModel = v;
                            _customClassifyModelCtrl.text = v;
                          });
                        }
                      },
                    ),
                  ] else ...[
                    TextField(
                      controller: _customChatModelCtrl,
                      decoration: InputDecoration(
                        labelText: s.isZh ? '对话模型 ID' : 'Chat model ID',
                        hintText: 'gpt-4o-mini',
                      ),
                    ),
                    const SizedBox(height: 10),
                    TextField(
                      controller: _customClassifyModelCtrl,
                      decoration: InputDecoration(
                        labelText: s.isZh ? '分类模型 ID' : 'Classify model ID',
                        hintText: 'gpt-4o-mini',
                      ),
                    ),
                  ],
                ],
              ],
            ),
          ),
          const SizedBox(height: 14),
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
            child: Material(
              type: MaterialType.transparency,
              child: Column(
                children: [
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: Text(
                      s.isZh ? '自动生成预拟回复草稿' : 'Auto pre-draft replies',
                      style: TextStyle(fontSize: 13.5, color: c.foreground),
                    ),
                    subtitle: Text(
                      s.isZh
                          ? '针对重要待回复邮件提前生成草稿建议。'
                          : 'Automatically prepare reply drafts for important incoming threads.',
                      style: TextStyle(fontSize: 12, color: c.muted),
                    ),
                    value: _autoPredraft,
                    onChanged: (v) => setState(() => _autoPredraft = v),
                  ),
                  const Divider(height: 1),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: Text(
                      s.isZh ? '启用每日 AI 简报' : 'Enable daily AI digest',
                      style: TextStyle(fontSize: 13.5, color: c.foreground),
                    ),
                    value: _digestEnabled,
                    onChanged: (v) => setState(() => _digestEnabled = v),
                  ),
                  const Divider(height: 1),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: Text(
                      s.isZh ? '在写信时套用个人语气风格' : 'Apply personal writing style',
                      style: TextStyle(fontSize: 13.5, color: c.foreground),
                    ),
                    value: _styleEnabled,
                    onChanged: (v) => setState(() => _styleEnabled = v),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 14),
          BryfoSurfaceCard(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Row(
                  children: [
                    Icon(Icons.record_voice_over_outlined,
                        size: 18, color: c.accent),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        s.isZh ? '个人写作风格画像' : 'Writing Style Profile',
                        style: TextStyle(
                          fontSize: 14,
                          fontWeight: FontWeight.w600,
                          color: c.foreground,
                        ),
                      ),
                    ),
                    BryfoButton(
                      compact: true,
                      variant: BryfoButtonVariant.secondary,
                      icon: Icons.auto_awesome_rounded,
                      loading: _learningStyle,
                      onPressed:
                          _learningStyle ? null : () => _learnStyle(s),
                      label: s.isZh ? '学习我的写作风格' : 'Learn My Writing Style',
                    ),
                  ],
                ),
                const SizedBox(height: 10),
                if (_styleSamples != null)
                  Padding(
                    padding: const EdgeInsets.only(bottom: 6),
                    child: BryfoTagPill(
                      label: s.isZh
                          ? '已分析 $_styleSamples 封样本'
                          : 'Analyzed $_styleSamples samples',
                      tone: c.success,
                    ),
                  ),
                Text(
                  _styleProfile.isNotEmpty
                      ? _styleProfile
                      : (s.isZh
                          ? '尚未生成风格画像。点击右上角按钮即可从历史已发送邮件提取你的语气特征。'
                          : 'No style profile yet. Click above to extract your voice from sent messages.'),
                  style: TextStyle(
                    fontSize: 12.5,
                    height: 1.5,
                    color: _styleProfile.isNotEmpty ? c.foreground : c.muted,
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

// =============================================================================
// 2. Personal Privacy Panel
// =============================================================================

const List<({String id, String labelZh, String labelEn})> _kBuiltinPiiKinds = [
  (id: 'EMAIL', labelZh: '邮箱地址 (EMAIL)', labelEn: 'Email addresses (EMAIL)'),
  (id: 'PHONE', labelZh: '手机号 (PHONE)', labelEn: 'Phone numbers (PHONE)'),
  (id: 'ID_CARD', labelZh: '身份证号 (ID_CARD)', labelEn: 'National ID (ID_CARD)'),
  (id: 'BANK_CARD', labelZh: '银行卡号 (BANK_CARD)', labelEn: 'Bank cards (BANK_CARD)'),
  (id: 'OTP', labelZh: '验证码 (OTP)', labelEn: 'One-time codes (OTP)'),
  (id: 'SECRET', labelZh: '密钥与令牌 (SECRET)', labelEn: 'Secrets & tokens (SECRET)'),
  (id: 'IP', labelZh: 'IP 地址 (IP)', labelEn: 'IP addresses (IP)'),
];

/// Personal PII Redaction Rules overlay and live "Test PII Filter" sandbox.
class PersonalPrivacyPanel extends StatefulWidget {
  const PersonalPrivacyPanel({
    super.key,
    required this.apiClient,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final AppStrings? strings;

  @override
  State<PersonalPrivacyPanel> createState() => _PersonalPrivacyPanelState();
}

class _PersonalPrivacyPanelState extends State<PersonalPrivacyPanel> {
  bool _loading = true;
  bool _saving = false;
  bool _testing = false;
  bool _allowPersonal = true;
  String? _error;
  String? _savedMsg;

  bool _enabled = true;
  String _mode = '';
  List<String> _allowlist = const [];
  List<PrivacyRule> _customRules = const [];
  final Set<String> _disabledBuiltins = <String>{};

  final TextEditingController _allowCtrl = TextEditingController();
  final TextEditingController _ruleNameCtrl = TextEditingController();
  final TextEditingController _rulePatternCtrl = TextEditingController();
  final TextEditingController _sandboxCtrl = TextEditingController(
    text: 'Contact alice@example.com or 13800138000, OTP is 482910.',
  );
  PrivacyTryItResult? _testResult;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _allowCtrl.dispose();
    _ruleNameCtrl.dispose();
    _rulePatternCtrl.dispose();
    _sandboxCtrl.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final res = await widget.apiClient.getMyPrivacyConfig();
      if (!mounted) return;
      final cfg = res.config;
      _disabledBuiltins.clear();
      final userCustom = <PrivacyRule>[];
      for (final r in cfg.customRules) {
        if (r.builtin && !r.enabled) {
          _disabledBuiltins.add(r.kind);
        } else if (!r.builtin) {
          userCustom.add(r);
        }
      }
      setState(() {
        _allowPersonal = res.allowPersonalPrivacy;
        _enabled = cfg.enabled;
        _mode = cfg.mode;
        _allowlist = List<String>.from(cfg.allowlist);
        _customRules = userCustom;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _formatAiError(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
  }

  UserPrivacyOverlay _buildOverlay() {
    final rules = <PrivacyRule>[
      for (final cat in _kBuiltinPiiKinds)
        if (_disabledBuiltins.contains(cat.id))
          PrivacyRule(
            id: 'builtin_${cat.id.toLowerCase()}',
            name: cat.labelEn,
            kind: cat.id,
            pattern: '',
            builtin: true,
            enabled: false,
          ),
      ..._customRules,
    ];
    return UserPrivacyOverlay(
      enabled: _enabled,
      mode: _mode,
      allowlist: _allowlist,
      customRules: rules,
    );
  }

  Future<void> _save(AppStrings s) async {
    setState(() {
      _saving = true;
      _error = null;
      _savedMsg = null;
    });
    try {
      await widget.apiClient.saveMyPrivacyConfig(_buildOverlay());
      if (!mounted) return;
      setState(() {
        _saving = false;
        _savedMsg = s.isZh ? '个人隐私脱敏规则已保存' : 'Personal privacy rules saved';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = _formatAiError(e, s);
      });
    }
  }

  Future<void> _runTest(AppStrings s) async {
    final sample = _sandboxCtrl.text.trim();
    if (sample.isEmpty) return;
    setState(() {
      _testing = true;
      _error = null;
    });
    try {
      final result = await widget.apiClient.testMyPrivacyFilter(
        text: sample,
        overlay: _buildOverlay(),
      );
      if (!mounted) return;
      setState(() {
        _testResult = result;
        _testing = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _testing = false;
        _error = _formatAiError(e, s);
      });
    }
  }

  void _addAllowlistTerm() {
    final term = _allowCtrl.text.trim();
    if (term.isEmpty || _allowlist.contains(term)) return;
    setState(() {
      _allowlist = [..._allowlist, term];
      _allowCtrl.clear();
    });
  }

  void _addCustomRule(AppStrings s) {
    final name = _ruleNameCtrl.text.trim();
    final pattern = _rulePatternCtrl.text.trim();
    if (name.isEmpty || pattern.isEmpty) return;
    final id = 'custom_${DateTime.now().microsecondsSinceEpoch}';
    setState(() {
      _customRules = [
        ..._customRules,
        PrivacyRule(
          id: id,
          name: name,
          kind: 'CUSTOM',
          pattern: pattern,
          builtin: false,
          enabled: true,
        ),
      ];
      _ruleNameCtrl.clear();
      _rulePatternCtrl.clear();
    });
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
                  s.privacyOverlayTitle,
                  style: TextStyle(
                    fontSize: 18,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 2),
                Text(
                  s.isZh
                      ? '在调用云端 AI 之前自动双向脱敏与还原敏感字段。'
                      : 'Redact sensitive data before sending prompts to site AI and restore locally.',
                  style: TextStyle(fontSize: 12.5, color: c.muted),
                ),
              ],
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              loading: _saving,
              onPressed: !_allowPersonal || _loading || _saving
                  ? null
                  : () => _save(s),
              label: s.save,
            ),
          ],
        ),
        const SizedBox(height: 14),
        if (_error != null) ...[
          BryfoErrorBanner(message: _error!),
          const SizedBox(height: 12),
        ],
        if (_savedMsg != null) ...[
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
            decoration: BoxDecoration(
              color: c.successSoft,
              borderRadius: BorderRadius.circular(c.radius),
            ),
            child: Text(
              _savedMsg!,
              style: TextStyle(fontSize: 12, color: c.successSoftForeground),
            ),
          ),
          const SizedBox(height: 12),
        ],
        if (_loading)
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 32),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          )
        else ...[
          if (!_allowPersonal)
            BryfoErrorBanner(
              message: s.isZh
                  ? '管理员已禁用个人隐私规则覆盖，当前仅使用站点默认策略。'
                  : 'Personal privacy overlays are disabled by your workspace admin.',
            ),
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.all(14),
            child: Material(
              type: MaterialType.transparency,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: Text(
                      s.isZh ? '启用双向 PII 隐私保护' : 'Enable bidirectional PII filter',
                      style: TextStyle(fontSize: 13.5, color: c.foreground),
                    ),
                    value: _enabled,
                    onChanged: _allowPersonal
                        ? (v) => setState(() => _enabled = v)
                        : null,
                  ),
                  const SizedBox(height: 8),
                  DropdownButtonFormField<String>(
                    isExpanded: true,
                    initialValue: _mode,
                  decoration: InputDecoration(
                    labelText: s.isZh ? '脱敏模式' : 'Redaction mode',
                  ),
                  items: [
                    DropdownMenuItem(
                      value: '',
                      child: Text(s.isZh ? '继承站点默认' : 'Inherit site default'),
                    ),
                    DropdownMenuItem(
                      value: 'obfuscate',
                      child: Text(s.isZh ? '拟真混淆替换' : 'Obfuscate'),
                    ),
                    DropdownMenuItem(
                      value: 'placeholder',
                      child: Text(s.isZh ? '占位符替换 ([EMAIL_1])' : 'Placeholders ([EMAIL_1])'),
                    ),
                  ],
                  onChanged: _allowPersonal
                      ? (v) => setState(() => _mode = v ?? '')
                      : null,
                ),
                const SizedBox(height: 12),
                Text(
                  s.isZh ? '内置敏感字段检测' : 'Built-in PII categories',
                  style: TextStyle(
                    fontSize: 12.5,
                    fontWeight: FontWeight.w600,
                    color: c.muted,
                  ),
                ),
                const SizedBox(height: 6),
                Wrap(
                  spacing: 6,
                  runSpacing: 6,
                  children: [
                    for (final cat in _kBuiltinPiiKinds)
                      FilterChip(
                        label: Text(s.isZh ? cat.labelZh : cat.labelEn),
                        selected: !_disabledBuiltins.contains(cat.id),
                        onSelected: _allowPersonal
                            ? (sel) {
                                setState(() {
                                  if (sel) {
                                    _disabledBuiltins.remove(cat.id);
                                  } else {
                                    _disabledBuiltins.add(cat.id);
                                  }
                                });
                              }
                            : null,
                      ),
                  ],
                ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 14),
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  s.isZh ? '豁免白名单' : 'Allowlist (never redact)',
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 8),
                Row(
                  children: [
                    Expanded(
                      child: TextField(
                        controller: _allowCtrl,
                        decoration: InputDecoration(
                          hintText: s.isZh
                              ? '例如：company.example 或产品代号'
                              : 'e.g., company.example or project name',
                        ),
                        onSubmitted: (_) => _addAllowlistTerm(),
                      ),
                    ),
                    const SizedBox(width: 8),
                    BryfoButton(
                      variant: BryfoButtonVariant.secondary,
                      onPressed: _addAllowlistTerm,
                      label: s.add,
                    ),
                  ],
                ),
                if (_allowlist.isNotEmpty) ...[
                  const SizedBox(height: 8),
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: [
                      for (final term in _allowlist)
                        BryfoTagPill(
                          label: term,
                          onRemove: () => setState(() {
                            _allowlist = _allowlist
                                .where((t) => t != term)
                                .toList(growable: false);
                          }),
                        ),
                    ],
                  ),
                ],
                const SizedBox(height: 14),
                const Divider(height: 1),
                const SizedBox(height: 12),
                Text(
                  s.isZh ? '自定义正则规则' : 'Custom regex rules',
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 8),
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    SizedBox(
                      width: 160,
                      child: TextField(
                        controller: _ruleNameCtrl,
                        decoration: InputDecoration(
                          labelText: s.isZh ? '名称' : 'Name',
                        ),
                      ),
                    ),
                    SizedBox(
                      width: 240,
                      child: TextField(
                        controller: _rulePatternCtrl,
                        style: BryfoTypography.monoMeta(c, fontSize: 12),
                        decoration: InputDecoration(
                          labelText: s.isZh ? '正则表达式 (RE2)' : 'Regex pattern (RE2)',
                          hintText: r'PRJ-\d{4}',
                        ),
                      ),
                    ),
                    BryfoButton(
                      variant: BryfoButtonVariant.secondary,
                      onPressed: () => _addCustomRule(s),
                      label: s.add,
                    ),
                  ],
                ),
                if (_customRules.isNotEmpty) ...[
                  const SizedBox(height: 10),
                  for (final rule in _customRules)
                    Padding(
                      padding: const EdgeInsets.symmetric(vertical: 3),
                      child: Row(
                        children: [
                          Switch(
                            value: rule.enabled,
                            onChanged: (v) {
                              setState(() {
                                _customRules = _customRules
                                    .map((r) => r.id == rule.id
                                        ? r.copyWith(enabled: v)
                                        : r)
                                    .toList(growable: false);
                              });
                            },
                          ),
                          const SizedBox(width: 6),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(
                                  rule.name,
                                  style: TextStyle(
                                    fontSize: 12.5,
                                    fontWeight: FontWeight.w600,
                                    color: c.foreground,
                                  ),
                                ),
                                Text(
                                  rule.pattern,
                                  style: BryfoTypography.monoMeta(c),
                                ),
                              ],
                            ),
                          ),
                          IconButton(
                            tooltip: s.delete,
                            iconSize: 18,
                            onPressed: () => setState(() {
                              _customRules = _customRules
                                  .where((r) => r.id != rule.id)
                                  .toList(growable: false);
                            }),
                            icon: Icon(Icons.delete_outline_rounded,
                                color: c.danger),
                          ),
                        ],
                      ),
                    ),
                ],
              ],
            ),
          ),
          const SizedBox(height: 14),
          // Live Test PII Filter Sandbox
          BryfoSurfaceCard(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Row(
                  children: [
                    Icon(Icons.science_outlined, size: 18, color: c.accent),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        s.isZh ? '脱敏效果实时演练' : 'Test PII Filter',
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
                      icon: Icons.play_arrow_rounded,
                      loading: _testing,
                      onPressed: _testing ? null : () => _runTest(s),
                      label: s.isZh ? '运行测试' : 'Run test',
                    ),
                  ],
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: _sandboxCtrl,
                  minLines: 2,
                  maxLines: 5,
                  decoration: InputDecoration(
                    labelText: s.isZh ? '测试文本' : 'Sample text',
                  ),
                ),
                if (_testResult != null) ...[
                  const SizedBox(height: 12),
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: [
                      for (final hit in _testResult!.hits)
                        BryfoTagPill(
                          label: '${hit.kind}: ${hit.original} → ${hit.surrogate}',
                          tone: hit.highRisk ? c.danger : c.warning,
                        ),
                    ],
                  ),
                  const SizedBox(height: 10),
                  BryfoSurfaceCard(
                    secondary: true,
                    padding: const EdgeInsets.all(10),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          s.isZh ? '脱敏后（发送给 AI）' : 'Masked output',
                          style: BryfoTypography.metaCaption(c),
                        ),
                        const SizedBox(height: 4),
                        SelectableText(
                          _testResult!.maskedText,
                          style: BryfoTypography.monoMeta(c, fontSize: 12),
                        ),
                        const SizedBox(height: 8),
                        Text(
                          s.isZh ? '本地还原结果' : 'Restored output',
                          style: BryfoTypography.metaCaption(c),
                        ),
                        const SizedBox(height: 4),
                        SelectableText(
                          _testResult!.restoredText,
                          style: TextStyle(fontSize: 12.5, color: c.foreground),
                        ),
                      ],
                    ),
                  ),
                ],
              ],
            ),
          ),
        ],
      ],
    );
  }
}
