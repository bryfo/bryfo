import 'package:material_ui/material_ui.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/network/api_error.dart';
import '../../../core/network/bryfo_api_client.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';

const List<String> _kConditionFields = <String>[
  'from',
  'to',
  'subject',
  'body',
  'has_attachment',
];

const List<String> _kConditionOperators = <String>[
  'contains',
  'equals',
  'ends_with',
  'regex',
  'starts_with',
  'not_contains',
  'is_true',
  'is_false',
];

const List<String> _kActionTypes = <String>[
  'archive',
  'mark_read',
  'star',
  'trash',
  'spam',
  'apply_label',
  'move_folder',
  'set_category',
  'skip_ai',
];

bool _actionNeedsValue(String type) =>
    type == 'apply_label' ||
    type == 'add_label' ||
    type == 'move_folder' ||
    type == 'set_category';

bool _operatorNeedsValue(String op) => op != 'is_true' && op != 'is_false';

/// Visual Mail Rule Editor (with AI plain-language rule generation) and
/// Trusted Senders remote-image whitelist.
class RulesAndPrivacyPanel extends StatefulWidget {
  const RulesAndPrivacyPanel({
    super.key,
    required this.apiClient,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final AppStrings? strings;

  @override
  State<RulesAndPrivacyPanel> createState() => _RulesAndPrivacyPanelState();
}

class _RulesAndPrivacyPanelState extends State<RulesAndPrivacyPanel> {
  bool _loading = true;
  String? _error;
  List<MailRule> _rules = const [];
  List<TrustedSender> _trusted = const [];
  final TextEditingController _aiPromptCtrl = TextEditingController();
  final TextEditingController _trustedCtrl = TextEditingController();
  bool _aiGenerating = false;
  bool _addingTrusted = false;

  @override
  void initState() {
    super.initState();
    _loadAll();
  }

  @override
  void didUpdateWidget(covariant RulesAndPrivacyPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.apiClient != widget.apiClient) {
      _loadAll();
    }
  }

  @override
  void dispose() {
    _aiPromptCtrl.dispose();
    _trustedCtrl.dispose();
    super.dispose();
  }

  String _formatError(Object err, AppStrings s) {
    if (err is BryfoApiException) {
      return s.translateErrorCode(err.code, err.message);
    }
    return err.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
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

  Future<void> _loadAll() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final results = await Future.wait<dynamic>([
        widget.apiClient.listRules(),
        widget.apiClient.listTrustedSenders(),
      ]);
      if (!mounted) return;
      setState(() {
        _rules = results[0] as List<MailRule>;
        _trusted = results[1] as List<TrustedSender>;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _formatError(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
  }

  Future<void> _openRuleEditor({
    MailRule? existing,
    MailRuleInput? prefill,
    required AppStrings s,
  }) async {
    final saved = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => _RuleEditorDialog(
        apiClient: widget.apiClient,
        existing: existing,
        prefill: prefill,
        strings: s,
      ),
    );
    if (saved == true) {
      await _loadAll();
    }
  }

  Future<void> _generateWithAI(AppStrings s) async {
    final prompt = _aiPromptCtrl.text.trim();
    if (prompt.isEmpty) return;
    setState(() => _aiGenerating = true);
    try {
      final generated = await widget.apiClient.generateMailRule(prompt);
      if (!mounted) return;
      setState(() => _aiGenerating = false);
      _aiPromptCtrl.clear();
      await _openRuleEditor(prefill: generated, s: s);
    } catch (e) {
      if (!mounted) return;
      setState(() => _aiGenerating = false);
      _showSnack(_formatError(e, s), isError: true);
    }
  }

  Future<void> _toggleRule(MailRule rule, bool enabled, AppStrings s) async {
    try {
      final updated = await widget.apiClient.updateRule(
        rule.id,
        MailRuleInput(
          name: rule.name,
          priority: rule.priority,
          enabled: enabled,
          matchMode: rule.matchMode,
          conditions: rule.conditions,
          actions: rule.actions,
        ),
      );
      if (!mounted) return;
      setState(() {
        _rules = _rules
            .map((r) => r.id == updated.id ? updated : r)
            .toList(growable: false);
      });
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    }
  }

  Future<void> _deleteRule(MailRule rule, AppStrings s) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(s.isZh ? '删除邮件规则' : 'Delete mail rule'),
        content: Text(
          s.isZh ? '确定删除规则“${rule.name}”吗？' : 'Delete rule "${rule.name}"?',
        ),
        actions: [
          BryfoButton(
            variant: BryfoButtonVariant.ghost,
            onPressed: () => Navigator.of(ctx).pop(false),
            label: s.cancel,
          ),
          BryfoButton(
            variant: BryfoButtonVariant.danger,
            onPressed: () => Navigator.of(ctx).pop(true),
            label: s.delete,
          ),
        ],
      ),
    );
    if (confirmed != true) return;
    try {
      await widget.apiClient.deleteRule(rule.id);
      await _loadAll();
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    }
  }

  Future<void> _addTrustedSender(AppStrings s) async {
    final pattern = _trustedCtrl.text.trim();
    if (pattern.isEmpty) return;
    setState(() => _addingTrusted = true);
    try {
      final created = await widget.apiClient.addTrustedSender(pattern);
      if (!mounted) return;
      _trustedCtrl.clear();
      setState(() {
        _trusted = [..._trusted, created];
        _addingTrusted = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _addingTrusted = false);
      _showSnack(_formatError(e, s), isError: true);
    }
  }

  Future<void> _removeTrustedSender(TrustedSender item, AppStrings s) async {
    try {
      await widget.apiClient.deleteTrustedSender(id: item.id);
      if (!mounted) return;
      setState(() {
        _trusted = _trusted.where((t) => t.id != item.id).toList(growable: false);
      });
    } catch (e) {
      _showSnack(_formatError(e, s), isError: true);
    }
  }

  String _ruleSummary(MailRule rule, AppStrings s) {
    final condText = rule.conditions.map((cond) {
      if (!_operatorNeedsValue(cond.operator)) {
        return '${cond.field} ${cond.operator}';
      }
      return '${cond.field} ${cond.operator} "${cond.value}"';
    }).join(rule.matchMode == 'any' ? ' OR ' : ' AND ');
    final actText = rule.actions.map((a) {
      if (a.value != null && a.value!.isNotEmpty) {
        return '${a.type}(${a.value})';
      }
      return a.type;
    }).join(', ');
    if (s.isZh) {
      return '当 $condText → $actText';
    }
    return 'IF $condText → $actText';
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
                  s.isZh ? '邮件规则与信任发件人' : 'Mail Rules & Trusted Senders',
                  style: TextStyle(
                    fontSize: 18,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 2),
                Text(
                  s.isZh
                      ? '自动归档、加标签与分类收件，也可通过自然语言让 AI 生成规则。'
                      : 'Automate triage with visual rules or generate them with AI.',
                  style: TextStyle(fontSize: 12.5, color: c.muted),
                ),
              ],
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              compact: true,
              icon: Icons.add_rounded,
              onPressed: () => _openRuleEditor(s: s),
              label: s.isZh ? '新建规则' : 'New rule',
            ),
          ],
        ),
        const SizedBox(height: 14),
        // AI Rule Generator Card
        BryfoSurfaceCard(
          secondary: true,
          padding: const EdgeInsets.all(14),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Icon(Icons.auto_awesome_rounded, size: 16, color: c.accent),
                  const SizedBox(width: 6),
                  Text(
                    s.isZh ? 'AI 生成规则' : 'AI Generate Rule',
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 8),
              Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _aiPromptCtrl,
                      decoration: InputDecoration(
                        hintText: s.isZh
                            ? '例如：将来自 github.com 且主题包含 Dependabot 的邮件自动归档并标为已读'
                            : 'e.g., Archive and mark read emails from github.com with subject Dependabot',
                      ),
                      onSubmitted: (_) => _generateWithAI(s),
                    ),
                  ),
                  const SizedBox(width: 8),
                  BryfoButton(
                    variant: BryfoButtonVariant.primary,
                    icon: Icons.auto_awesome_rounded,
                    loading: _aiGenerating,
                    onPressed: _aiGenerating ? null : () => _generateWithAI(s),
                    label: s.isZh ? '生成' : 'Generate',
                  ),
                ],
              ),
            ],
          ),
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
            padding: EdgeInsets.symmetric(vertical: 28),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          )
        else if (_rules.isEmpty)
          BryfoSurfaceCard(
            secondary: true,
            child: BryfoEmptyState(
              icon: Icons.rule_rounded,
              title: s.isZh ? '暂无自动化规则' : 'No mail rules yet',
              subtitle: s.isZh
                  ? '点击“新建规则”或输入一句话使用 AI 自动创建。'
                  : 'Click "New rule" or describe what you want in the AI box above.',
            ),
          )
        else
          for (final rule in _rules) ...[
            BryfoSurfaceCard(
              secondary: true,
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Switch(
                    value: rule.enabled,
                    onChanged: (v) => _toggleRule(rule, v, s),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Wrap(
                          spacing: 6,
                          runSpacing: 4,
                          crossAxisAlignment: WrapCrossAlignment.center,
                          children: [
                            Text(
                              rule.name,
                              style: TextStyle(
                                fontSize: 13.5,
                                fontWeight: FontWeight.w600,
                                color: c.foreground,
                              ),
                            ),
                            BryfoTagPill(
                              label: rule.matchMode.toUpperCase(),
                            ),
                            BryfoTagPill(
                              label: 'P${rule.priority}',
                            ),
                          ],
                        ),
                        const SizedBox(height: 4),
                        Text(
                          _ruleSummary(rule, s),
                          style: BryfoTypography.metaCaption(c),
                        ),
                      ],
                    ),
                  ),
                  IconButton(
                    tooltip: s.edit,
                    iconSize: 18,
                    onPressed: () => _openRuleEditor(existing: rule, s: s),
                    icon: const Icon(Icons.edit_outlined),
                  ),
                  IconButton(
                    tooltip: s.delete,
                    iconSize: 18,
                    onPressed: () => _deleteRule(rule, s),
                    icon: Icon(Icons.delete_outline_rounded, color: c.danger),
                  ),
                ],
              ),
            ),
            const SizedBox(height: 8),
          ],
        const SizedBox(height: 20),
        // Trusted Senders Whitelist
        BryfoSurfaceCard(
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Icon(Icons.verified_user_outlined, size: 18, color: c.accent),
                  const SizedBox(width: 8),
                  Text(
                    s.isZh ? '信任发件人白名单' : 'Trusted Senders Whitelist',
                    style: TextStyle(
                      fontSize: 14.5,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 4),
              Text(
                s.isZh
                    ? '列表中的发件人或域名可自动通过代理加载远程图片。'
                    : 'Allow remote images via proxy automatically for matching senders or domains.',
                style: TextStyle(fontSize: 12, color: c.muted),
              ),
              const SizedBox(height: 12),
              Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _trustedCtrl,
                      decoration: InputDecoration(
                        hintText: s.isZh
                            ? '例如：news@example.com 或 @example.com'
                            : 'e.g., news@example.com or @example.com',
                      ),
                      onSubmitted: (_) => _addTrustedSender(s),
                    ),
                  ),
                  const SizedBox(width: 8),
                  BryfoButton(
                    variant: BryfoButtonVariant.secondary,
                    loading: _addingTrusted,
                    onPressed: _addingTrusted ? null : () => _addTrustedSender(s),
                    label: s.add,
                  ),
                ],
              ),
              if (_trusted.isNotEmpty) ...[
                const SizedBox(height: 12),
                Wrap(
                  spacing: 6,
                  runSpacing: 6,
                  children: [
                    for (final item in _trusted)
                      BryfoTagPill(
                        label: item.senderPattern,
                        tone: c.success,
                        onRemove: () => _removeTrustedSender(item, s),
                      ),
                  ],
                ),
              ],
            ],
          ),
        ),
      ],
    );
  }
}

class _RuleEditorDialog extends StatefulWidget {
  const _RuleEditorDialog({
    required this.apiClient,
    this.existing,
    this.prefill,
    required this.strings,
  });

  final BryfoApiClient apiClient;
  final MailRule? existing;
  final MailRuleInput? prefill;
  final AppStrings strings;

  @override
  State<_RuleEditorDialog> createState() => _RuleEditorDialogState();
}

class _RuleEditorDialogState extends State<_RuleEditorDialog> {
  late final TextEditingController _nameCtrl;
  late final TextEditingController _priorityCtrl;
  late bool _enabled;
  late String _matchMode;
  late List<MailRuleCondition> _conditions;
  late List<MailRuleAction> _actions;
  bool _saving = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    final src = widget.existing;
    final pf = widget.prefill;
    _nameCtrl = TextEditingController(text: src?.name ?? pf?.name ?? '');
    _priorityCtrl = TextEditingController(
      text: '${src?.priority ?? pf?.priority ?? 10}',
    );
    _enabled = src?.enabled ?? pf?.enabled ?? true;
    _matchMode = (src?.matchMode ?? pf?.matchMode ?? 'all') == 'any'
        ? 'any'
        : 'all';
    _conditions = List<MailRuleCondition>.from(
      src?.conditions ??
          pf?.conditions ??
          const [
            MailRuleCondition(field: 'from', operator: 'contains', value: ''),
          ],
    );
    if (_conditions.isEmpty) {
      _conditions.add(
        const MailRuleCondition(field: 'from', operator: 'contains', value: ''),
      );
    }
    _actions = List<MailRuleAction>.from(
      src?.actions ?? pf?.actions ?? const [MailRuleAction(type: 'archive')],
    );
    if (_actions.isEmpty) {
      _actions.add(const MailRuleAction(type: 'archive'));
    }
  }

  @override
  void dispose() {
    _nameCtrl.dispose();
    _priorityCtrl.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final s = widget.strings;
    final name = _nameCtrl.text.trim();
    if (name.isEmpty) {
      setState(() => _error = s.isZh ? '请输入规则名称' : 'Please enter a rule name');
      return;
    }

    setState(() {
      _saving = true;
      _error = null;
    });

    final input = MailRuleInput(
      name: name,
      priority: int.tryParse(_priorityCtrl.text.trim()) ?? 0,
      enabled: _enabled,
      matchMode: _matchMode,
      conditions: _conditions,
      actions: _actions,
    );

    try {
      if (widget.existing != null) {
        await widget.apiClient.updateRule(widget.existing!.id, input);
      } else {
        await widget.apiClient.createRule(input);
      }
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
        widget.existing != null
            ? (s.isZh ? '编辑邮件规则' : 'Edit mail rule')
            : (s.isZh ? '新建邮件规则' : 'Create mail rule'),
        style: TextStyle(
          fontSize: 15.5,
          fontWeight: FontWeight.w600,
          color: c.foreground,
        ),
      ),
      content: SizedBox(
        width: 580,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxHeight: 580),
          child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    flex: 3,
                    child: TextField(
                      controller: _nameCtrl,
                      decoration: InputDecoration(
                        labelText: s.isZh ? '规则名称' : 'Rule name',
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: TextField(
                      controller: _priorityCtrl,
                      keyboardType: TextInputType.number,
                      decoration: InputDecoration(
                        labelText: s.isZh ? '优先级' : 'Priority',
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 10),
              Wrap(
                spacing: 12,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Switch(
                        value: _enabled,
                        onChanged: (v) => setState(() => _enabled = v),
                      ),
                      Text(
                        _enabled ? s.enabled : s.disabled,
                        style: TextStyle(fontSize: 12.5, color: c.foreground),
                      ),
                    ],
                  ),
                  SegmentedButton<String>(
                    showSelectedIcon: false,
                    segments: [
                      ButtonSegment(
                        value: 'all',
                        label: Text(s.isZh ? '满足全部 (ALL)' : 'Match ALL'),
                      ),
                      ButtonSegment(
                        value: 'any',
                        label: Text(s.isZh ? '满足任一 (ANY)' : 'Match ANY'),
                      ),
                    ],
                    selected: <String>{_matchMode},
                    onSelectionChanged: (sel) {
                      if (sel.isNotEmpty) {
                        setState(() => _matchMode = sel.first);
                      }
                    },
                  ),
                ],
              ),
              const SizedBox(height: 14),
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text(
                    s.isZh ? '匹配条件' : 'Conditions',
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.ghost,
                    icon: Icons.add_rounded,
                    onPressed: () {
                      setState(() {
                        _conditions.add(
                          const MailRuleCondition(
                            field: 'subject',
                            operator: 'contains',
                            value: '',
                          ),
                        );
                      });
                    },
                    label: s.isZh ? '添加条件' : 'Add condition',
                  ),
                ],
              ),
              const SizedBox(height: 6),
              for (var i = 0; i < _conditions.length; i++) ...[
                _buildConditionRow(i, c, s),
                const SizedBox(height: 8),
              ],
              const SizedBox(height: 10),
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text(
                    s.isZh ? '执行动作' : 'Actions',
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                  BryfoButton(
                    compact: true,
                    variant: BryfoButtonVariant.ghost,
                    icon: Icons.add_rounded,
                    onPressed: () {
                      setState(() {
                        _actions.add(const MailRuleAction(type: 'mark_read'));
                      });
                    },
                    label: s.isZh ? '添加动作' : 'Add action',
                  ),
                ],
              ),
              const SizedBox(height: 6),
              for (var i = 0; i < _actions.length; i++) ...[
                _buildActionRow(i, c, s),
                const SizedBox(height: 8),
              ],
              if (_error != null) ...[
                const SizedBox(height: 8),
                BryfoErrorBanner(message: _error!),
              ],
            ],
          ),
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

  Widget _buildConditionRow(int index, BryfoColors c, AppStrings s) {
    final cond = _conditions[index];
    final fields = _kConditionFields.contains(cond.field)
        ? _kConditionFields
        : [..._kConditionFields, cond.field];
    final ops = _kConditionOperators.contains(cond.operator)
        ? _kConditionOperators
        : [..._kConditionOperators, cond.operator];
    final needsValue = _operatorNeedsValue(cond.operator);

    return Wrap(
      spacing: 6,
      runSpacing: 6,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        SizedBox(
          width: 150,
          child: DropdownButtonFormField<String>(
            isExpanded: true,
            initialValue: cond.field,
            decoration: InputDecoration(
              labelText: s.isZh ? '字段' : 'Field',
            ),
            items: [
              for (final f in fields) DropdownMenuItem(value: f, child: Text(f)),
            ],
            onChanged: (v) {
              if (v == null) return;
              setState(() => _conditions[index] = cond.copyWith(field: v));
            },
          ),
        ),
        SizedBox(
          width: 150,
          child: DropdownButtonFormField<String>(
            isExpanded: true,
            initialValue: cond.operator,
            decoration: InputDecoration(
              labelText: s.isZh ? '运算符' : 'Operator',
            ),
            items: [
              for (final op in ops) DropdownMenuItem(value: op, child: Text(op)),
            ],
            onChanged: (v) {
              if (v == null) return;
              setState(() => _conditions[index] = cond.copyWith(operator: v));
            },
          ),
        ),
        if (needsValue)
          SizedBox(
            width: 180,
            child: TextFormField(
              key: ValueKey('cond_val_${index}_${cond.field}_${cond.operator}'),
              initialValue: cond.value,
              decoration: InputDecoration(
                labelText: s.isZh ? '匹配值' : 'Value',
              ),
              onChanged: (v) {
                _conditions[index] = cond.copyWith(value: v);
              },
            ),
          ),
        if (_conditions.length > 1)
          IconButton(
            iconSize: 18,
            onPressed: () => setState(() => _conditions.removeAt(index)),
            icon: Icon(Icons.close_rounded, color: c.muted),
          ),
      ],
    );
  }

  Widget _buildActionRow(int index, BryfoColors c, AppStrings s) {
    final action = _actions[index];
    final types = _kActionTypes.contains(action.type)
        ? _kActionTypes
        : [..._kActionTypes, action.type];
    final needsValue = _actionNeedsValue(action.type);

    return Wrap(
      spacing: 6,
      runSpacing: 6,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        SizedBox(
          width: 176,
          child: DropdownButtonFormField<String>(
            isExpanded: true,
            initialValue: action.type,
            decoration: InputDecoration(
              labelText: s.isZh ? '动作' : 'Action',
            ),
            items: [
              for (final t in types) DropdownMenuItem(value: t, child: Text(t)),
            ],
            onChanged: (v) {
              if (v == null) return;
              setState(() => _actions[index] = action.copyWith(type: v));
            },
          ),
        ),
        if (needsValue)
          SizedBox(
            width: 220,
            child: TextFormField(
              key: ValueKey('act_val_${index}_${action.type}'),
              initialValue: action.value ?? '',
              decoration: InputDecoration(
                labelText: s.isZh ? '参数（标签/文件夹/分类）' : 'Value (label/folder/category)',
              ),
              onChanged: (v) {
                _actions[index] = action.copyWith(value: v);
              },
            ),
          ),
        if (_actions.length > 1)
          IconButton(
            iconSize: 18,
            onPressed: () => setState(() => _actions.removeAt(index)),
            icon: Icon(Icons.close_rounded, color: c.muted),
          ),
      ],
    );
  }
}
