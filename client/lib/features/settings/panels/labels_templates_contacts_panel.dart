import 'package:material_ui/material_ui.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/network/api_error.dart';
import '../../../core/network/bryfo_api_client.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';

const List<String> _kLabelPalette = <String>[
  '#2563EB',
  '#0891B2',
  '#059669',
  '#D97706',
  '#DC2626',
  '#DB2777',
  '#7C3AED',
  '#475569',
];

Color _parseColor(String hex, Color fallback) {
  final cleaned = hex.trim().replaceFirst('#', '');
  if (cleaned.length == 6) {
    final parsed = int.tryParse('FF$cleaned', radix: 16);
    if (parsed != null) return Color(parsed);
  }
  return fallback;
}

String _fmtError(Object err, AppStrings s) {
  if (err is BryfoApiException) {
    return s.translateErrorCode(err.code, err.message);
  }
  return err.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
}

// =============================================================================
// 1. Labels Settings Panel
// =============================================================================

/// Custom labels list, creation with color palette, and deletion.
class LabelsSettingsPanel extends StatefulWidget {
  const LabelsSettingsPanel({
    super.key,
    required this.apiClient,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final AppStrings? strings;

  @override
  State<LabelsSettingsPanel> createState() => _LabelsSettingsPanelState();
}

class _LabelsSettingsPanelState extends State<LabelsSettingsPanel> {
  final TextEditingController _nameCtrl = TextEditingController();
  bool _loading = true;
  bool _creating = false;
  String? _error;
  String _selectedColor = _kLabelPalette.first;
  List<Label> _labels = const [];

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _nameCtrl.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final list = await widget.apiClient.listLabels();
      if (!mounted) return;
      setState(() {
        _labels = list;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _fmtError(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
  }

  Future<void> _create(AppStrings s) async {
    final name = _nameCtrl.text.trim();
    if (name.isEmpty) return;
    setState(() => _creating = true);
    try {
      final label = await widget.apiClient.createLabel(
        name: name,
        colorHex: _selectedColor,
      );
      if (!mounted) return;
      _nameCtrl.clear();
      setState(() {
        _labels = [..._labels, label];
        _creating = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _creating = false;
        _error = _fmtError(e, s);
      });
    }
  }

  Future<void> _delete(Label label, AppStrings s) async {
    try {
      await widget.apiClient.deleteLabel(label.id);
      if (!mounted) return;
      setState(() {
        _labels = _labels.where((l) => l.id != label.id).toList(growable: false);
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _error = _fmtError(e, s));
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        Text(
          s.manageLabels,
          style: TextStyle(
            fontSize: 18,
            fontWeight: FontWeight.w600,
            color: c.foreground,
          ),
        ),
        const SizedBox(height: 2),
        Text(
          s.isZh
              ? '创建彩色自定义标签，用于整理跨账号会话。'
              : 'Create color-coded labels to organize threads across accounts.',
          style: TextStyle(fontSize: 12.5, color: c.muted),
        ),
        const SizedBox(height: 14),
        BryfoSurfaceCard(
          secondary: true,
          padding: const EdgeInsets.all(14),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _nameCtrl,
                      decoration: InputDecoration(
                        labelText: s.isZh ? '新标签名称' : 'New label name',
                        hintText: s.isZh ? '例如：重要项目' : 'e.g., Projects',
                      ),
                      onSubmitted: (_) => _create(s),
                    ),
                  ),
                  const SizedBox(width: 8),
                  BryfoButton(
                    variant: BryfoButtonVariant.primary,
                    icon: Icons.add_rounded,
                    loading: _creating,
                    onPressed: _creating ? null : () => _create(s),
                    label: s.create,
                  ),
                ],
              ),
              const SizedBox(height: 10),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  for (final hex in _kLabelPalette)
                    InkWell(
                      onTap: () => setState(() => _selectedColor = hex),
                      borderRadius: BorderRadius.circular(14),
                      child: Container(
                        width: 24,
                        height: 24,
                        decoration: BoxDecoration(
                          color: _parseColor(hex, c.accent),
                          shape: BoxShape.circle,
                          border: Border.all(
                            color: _selectedColor == hex
                                ? c.focus
                                : Colors.transparent,
                            width: 2.5,
                          ),
                        ),
                      ),
                    ),
                ],
              ),
            ],
          ),
        ),
        const SizedBox(height: 14),
        if (_error != null) ...[
          BryfoErrorBanner(message: _error!, onRetry: _load, retryLabel: s.retry),
          const SizedBox(height: 12),
        ],
        if (_loading)
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 28),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          )
        else if (_labels.isEmpty)
          BryfoSurfaceCard(
            secondary: true,
            child: BryfoEmptyState(
              icon: Icons.label_outline_rounded,
              title: s.isZh ? '还没有自定义标签' : 'No labels yet',
            ),
          )
        else
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.all(8),
            child: Material(
              type: MaterialType.transparency,
              child: Column(
                children: [
                  for (final label in _labels)
                    ListTile(
                      dense: true,
                      leading: BryfoStatusDot(
                        color: _parseColor(label.colorHex, c.accent),
                        size: 10,
                      ),
                      title: BryfoTagPill(
                        label: label.name,
                        tone: _parseColor(label.colorHex, c.accent),
                      ),
                      subtitle: label.imapKeyword != null &&
                              label.imapKeyword!.isNotEmpty
                          ? Text(
                              label.imapKeyword!,
                              style: BryfoTypography.metaCaption(c),
                            )
                          : null,
                      trailing: IconButton(
                        tooltip: s.delete,
                        iconSize: 18,
                        onPressed: () => _delete(label, s),
                        icon: Icon(Icons.delete_outline_rounded, color: c.danger),
                      ),
                    ),
                ],
              ),
            ),
          ),
      ],
    );
  }
}

// =============================================================================
// 2. Contacts Settings Panel
// =============================================================================

/// Searchable contacts manager with add/edit/delete dialog.
class ContactsSettingsPanel extends StatefulWidget {
  const ContactsSettingsPanel({
    super.key,
    required this.apiClient,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final AppStrings? strings;

  @override
  State<ContactsSettingsPanel> createState() => _ContactsSettingsPanelState();
}

class _ContactsSettingsPanelState extends State<ContactsSettingsPanel> {
  final TextEditingController _searchCtrl = TextEditingController();
  bool _loading = true;
  String? _error;
  List<Contact> _contacts = const [];

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _searchCtrl.dispose();
    super.dispose();
  }

  Future<void> _load([String query = '']) async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final list = await widget.apiClient.listContacts(query: query, limit: 100);
      if (!mounted) return;
      setState(() {
        _contacts = list;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _fmtError(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
  }

  Future<void> _openEditor({Contact? existing, required AppStrings s}) async {
    final emailCtrl = TextEditingController(text: existing?.email ?? '');
    final nameCtrl = TextEditingController(text: existing?.displayName ?? '');
    final notesCtrl = TextEditingController(text: existing?.notes ?? '');

    final saved = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(
          existing != null
              ? (s.isZh ? '编辑联系人' : 'Edit contact')
              : (s.isZh ? '添加联系人' : 'Add contact'),
        ),
        content: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 400),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              TextField(
                controller: emailCtrl,
                enabled: existing == null,
                keyboardType: TextInputType.emailAddress,
                decoration: InputDecoration(labelText: s.emailLabel),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: nameCtrl,
                decoration: InputDecoration(
                  labelText: s.isZh ? '姓名' : 'Display name',
                ),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: notesCtrl,
                minLines: 2,
                maxLines: 4,
                decoration: InputDecoration(
                  labelText: s.isZh ? '备注' : 'Notes',
                ),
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
            variant: BryfoButtonVariant.primary,
            onPressed: () => Navigator.of(ctx).pop(true),
            label: s.save,
          ),
        ],
      ),
    );

    if (saved == true && emailCtrl.text.trim().isNotEmpty) {
      try {
        await widget.apiClient.upsertContact(
          email: emailCtrl.text.trim(),
          displayName: nameCtrl.text.trim(),
          notes: notesCtrl.text.trim(),
        );
        await _load(_searchCtrl.text.trim());
      } catch (e) {
        if (mounted) setState(() => _error = _fmtError(e, s));
      }
    }
    emailCtrl.dispose();
    nameCtrl.dispose();
    notesCtrl.dispose();
  }

  Future<void> _delete(Contact contact, AppStrings s) async {
    try {
      await widget.apiClient.deleteContact(contact.id);
      if (!mounted) return;
      setState(() {
        _contacts =
            _contacts.where((c) => c.id != contact.id).toList(growable: false);
      });
    } catch (e) {
      if (mounted) setState(() => _error = _fmtError(e, s));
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
                  s.isZh ? '联系人' : 'Contacts',
                  style: TextStyle(
                    fontSize: 18,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 2),
                Text(
                  s.isZh
                      ? '管理常用联系人及其备注，便于写信自动补全。'
                      : 'Manage contacts and notes used for compose autocomplete.',
                  style: TextStyle(fontSize: 12.5, color: c.muted),
                ),
              ],
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              compact: true,
              icon: Icons.person_add_alt_1_rounded,
              onPressed: () => _openEditor(s: s),
              label: s.isZh ? '添加联系人' : 'Add contact',
            ),
          ],
        ),
        const SizedBox(height: 14),
        Row(
          children: [
            Expanded(
              child: TextField(
                controller: _searchCtrl,
                decoration: InputDecoration(
                  prefixIcon: const Icon(Icons.search_rounded, size: 18),
                  hintText: s.isZh ? '搜索姓名或邮箱…' : 'Search name or email…',
                ),
                onSubmitted: (v) => _load(v.trim()),
              ),
            ),
            const SizedBox(width: 8),
            BryfoButton(
              variant: BryfoButtonVariant.secondary,
              onPressed: () => _load(_searchCtrl.text.trim()),
              label: s.search,
            ),
          ],
        ),
        const SizedBox(height: 14),
        if (_error != null) ...[
          BryfoErrorBanner(
            message: _error!,
            onRetry: () => _load(_searchCtrl.text.trim()),
            retryLabel: s.retry,
          ),
          const SizedBox(height: 12),
        ],
        if (_loading)
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 28),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          )
        else if (_contacts.isEmpty)
          BryfoSurfaceCard(
            secondary: true,
            child: BryfoEmptyState(
              icon: Icons.people_outline_rounded,
              title: s.isZh ? '未找到联系人' : 'No contacts found',
            ),
          )
        else
          BryfoSurfaceCard(
            secondary: true,
            padding: const EdgeInsets.all(6),
            child: Material(
              type: MaterialType.transparency,
              child: Column(
                children: [
                  for (final contact in _contacts)
                    ListTile(
                      dense: true,
                      leading: SenderAvatar(
                        name: contact.displayName,
                        email: contact.email,
                        size: 32,
                      ),
                      title: Text(
                        contact.displayName.isNotEmpty
                            ? contact.displayName
                            : contact.email,
                        style: TextStyle(
                          fontSize: 13,
                          fontWeight: FontWeight.w600,
                          color: c.foreground,
                        ),
                      ),
                      subtitle: Text(
                        contact.notes.isNotEmpty
                            ? '${contact.email} · ${contact.notes}'
                            : contact.email,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: BryfoTypography.metaCaption(c),
                      ),
                      trailing: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          IconButton(
                            tooltip: s.edit,
                            iconSize: 18,
                            onPressed: () => _openEditor(existing: contact, s: s),
                            icon: const Icon(Icons.edit_outlined),
                          ),
                          IconButton(
                            tooltip: s.delete,
                            iconSize: 18,
                            onPressed: () => _delete(contact, s),
                            icon: Icon(
                              Icons.delete_outline_rounded,
                              color: c.danger,
                            ),
                          ),
                        ],
                      ),
                    ),
                ],
              ),
            ),
          ),
      ],
    );
  }
}

// =============================================================================
// 3. Templates Settings Panel
// =============================================================================

/// Reusable email templates CRUD panel.
class TemplatesSettingsPanel extends StatefulWidget {
  const TemplatesSettingsPanel({
    super.key,
    required this.apiClient,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final AppStrings? strings;

  @override
  State<TemplatesSettingsPanel> createState() => _TemplatesSettingsPanelState();
}

class _TemplatesSettingsPanelState extends State<TemplatesSettingsPanel> {
  bool _loading = true;
  String? _error;
  List<Template> _templates = const [];

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final list = await widget.apiClient.listTemplates();
      if (!mounted) return;
      setState(() {
        _templates = list;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _fmtError(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
  }

  Future<void> _openEditor({Template? existing, required AppStrings s}) async {
    final nameCtrl = TextEditingController(text: existing?.name ?? '');
    final subjCtrl = TextEditingController(text: existing?.subject ?? '');
    final bodyCtrl = TextEditingController(text: existing?.bodyHtml ?? '');

    final saved = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(
          existing != null
              ? (s.isZh ? '编辑模板' : 'Edit template')
              : (s.isZh ? '新建模板' : 'New template'),
        ),
        content: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 500),
          child: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextField(
                  controller: nameCtrl,
                  decoration: InputDecoration(
                    labelText: s.isZh ? '模板名称' : 'Template name',
                  ),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: subjCtrl,
                  decoration: InputDecoration(labelText: s.subjectLabel),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: bodyCtrl,
                  minLines: 5,
                  maxLines: 10,
                  decoration: InputDecoration(
                    labelText: s.isZh ? '正文（支持 HTML）' : 'Body (HTML supported)',
                  ),
                ),
              ],
            ),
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
            label: s.save,
          ),
        ],
      ),
    );

    if (saved == true && nameCtrl.text.trim().isNotEmpty) {
      try {
        if (existing != null) {
          await widget.apiClient.updateTemplate(
            existing.id,
            name: nameCtrl.text.trim(),
            subject: subjCtrl.text.trim(),
            bodyHtml: bodyCtrl.text,
          );
        } else {
          await widget.apiClient.createTemplate(
            name: nameCtrl.text.trim(),
            subject: subjCtrl.text.trim(),
            bodyHtml: bodyCtrl.text,
          );
        }
        await _load();
      } catch (e) {
        if (mounted) setState(() => _error = _fmtError(e, s));
      }
    }
    nameCtrl.dispose();
    subjCtrl.dispose();
    bodyCtrl.dispose();
  }

  Future<void> _delete(Template tpl, AppStrings s) async {
    try {
      await widget.apiClient.deleteTemplate(tpl.id);
      if (!mounted) return;
      setState(() {
        _templates =
            _templates.where((t) => t.id != tpl.id).toList(growable: false);
      });
    } catch (e) {
      if (mounted) setState(() => _error = _fmtError(e, s));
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
                  s.templatesLabel,
                  style: TextStyle(
                    fontSize: 18,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
                const SizedBox(height: 2),
                Text(
                  s.isZh
                      ? '创建可复用的回复与外发邮件模板。'
                      : 'Create reusable email templates for quick replies.',
                  style: TextStyle(fontSize: 12.5, color: c.muted),
                ),
              ],
            ),
            BryfoButton(
              variant: BryfoButtonVariant.primary,
              compact: true,
              icon: Icons.add_rounded,
              onPressed: () => _openEditor(s: s),
              label: s.isZh ? '新建模板' : 'New template',
            ),
          ],
        ),
        const SizedBox(height: 14),
        if (_error != null) ...[
          BryfoErrorBanner(message: _error!, onRetry: _load, retryLabel: s.retry),
          const SizedBox(height: 12),
        ],
        if (_loading)
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 28),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          )
        else if (_templates.isEmpty)
          BryfoSurfaceCard(
            secondary: true,
            child: BryfoEmptyState(
              icon: Icons.article_outlined,
              title: s.isZh ? '暂无邮件模板' : 'No templates yet',
            ),
          )
        else
          for (final tpl in _templates) ...[
            BryfoSurfaceCard(
              secondary: true,
              padding: const EdgeInsets.all(14),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          tpl.name,
                          style: TextStyle(
                            fontSize: 13.5,
                            fontWeight: FontWeight.w600,
                            color: c.foreground,
                          ),
                        ),
                        if (tpl.subject.isNotEmpty) ...[
                          const SizedBox(height: 2),
                          Text(
                            tpl.subject,
                            style: TextStyle(fontSize: 12, color: c.muted),
                          ),
                        ],
                        const SizedBox(height: 4),
                        Text(
                          tpl.bodyHtml.replaceAll(RegExp(r'<[^>]+>'), ' ').trim(),
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: BryfoTypography.metaCaption(c),
                        ),
                      ],
                    ),
                  ),
                  IconButton(
                    tooltip: s.edit,
                    iconSize: 18,
                    onPressed: () => _openEditor(existing: tpl, s: s),
                    icon: const Icon(Icons.edit_outlined),
                  ),
                  IconButton(
                    tooltip: s.delete,
                    iconSize: 18,
                    onPressed: () => _delete(tpl, s),
                    icon: Icon(Icons.delete_outline_rounded, color: c.danger),
                  ),
                ],
              ),
            ),
            const SizedBox(height: 8),
          ],
      ],
    );
  }
}

// =============================================================================
// 4. Drafts & Scheduled Messages Panel
// =============================================================================

/// Tabbed view of all Drafts (Resume / Delete) and Scheduled Messages
/// (Cancel schedule / Delete).
class DraftsAndScheduledPanel extends StatefulWidget {
  const DraftsAndScheduledPanel({
    super.key,
    required this.apiClient,
    this.onResumeDraft,
    this.strings,
  });

  final BryfoApiClient apiClient;
  final ValueChanged<Draft>? onResumeDraft;
  final AppStrings? strings;

  @override
  State<DraftsAndScheduledPanel> createState() =>
      _DraftsAndScheduledPanelState();
}

class _DraftsAndScheduledPanelState extends State<DraftsAndScheduledPanel> {
  bool _loading = true;
  String? _error;
  List<Draft> _drafts = const [];
  List<ScheduledMessage> _scheduled = const [];

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final results = await Future.wait<dynamic>([
        widget.apiClient.listDrafts(),
        widget.apiClient.listScheduledMessages(),
      ]);
      if (!mounted) return;
      setState(() {
        _drafts = results[0] as List<Draft>;
        _scheduled = results[1] as List<ScheduledMessage>;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _fmtError(e, widget.strings ?? AppStrings.maybeOf(context));
        _loading = false;
      });
    }
  }

  Future<void> _deleteDraft(Draft draft, AppStrings s) async {
    try {
      await widget.apiClient.deleteDraft(draft.id);
      if (!mounted) return;
      setState(() {
        _drafts = _drafts.where((d) => d.id != draft.id).toList(growable: false);
      });
    } catch (e) {
      if (mounted) setState(() => _error = _fmtError(e, s));
    }
  }

  Future<void> _cancelScheduled(ScheduledMessage msg, AppStrings s) async {
    try {
      await widget.apiClient.cancelScheduledMessage(msg.id);
      await _load();
    } catch (e) {
      if (mounted) setState(() => _error = _fmtError(e, s));
    }
  }

  Future<void> _deleteScheduled(ScheduledMessage msg, AppStrings s) async {
    try {
      await widget.apiClient.cancelScheduledMessage(msg.id);
      await widget.apiClient.deleteDraft(msg.id).catchError((_) {});
      await _load();
    } catch (e) {
      if (mounted) setState(() => _error = _fmtError(e, s));
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);

    return DefaultTabController(
      length: 2,
      child: Padding(
        padding: const EdgeInsets.all(20),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        s.isZh ? '草稿与定时发送' : 'Drafts & Scheduled',
                        style: TextStyle(
                          fontSize: 18,
                          fontWeight: FontWeight.w600,
                          color: c.foreground,
                        ),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        s.isZh
                            ? '继续编辑未发送草稿，或取消/删除已排期邮件。'
                            : 'Resume unsent drafts or manage scheduled deliveries.',
                        style: TextStyle(fontSize: 12.5, color: c.muted),
                      ),
                    ],
                  ),
                ),
                BryfoButton(
                  variant: BryfoButtonVariant.ghost,
                  compact: true,
                  icon: Icons.refresh_rounded,
                  onPressed: _load,
                  label: s.refresh,
                ),
              ],
            ),
            const SizedBox(height: 12),
            TabBar(
              isScrollable: true,
              tabAlignment: TabAlignment.start,
              tabs: [
                Tab(text: '${s.folderDrafts} (${_drafts.length})'),
                Tab(text: '${s.folderScheduled} (${_scheduled.length})'),
              ],
            ),
            const SizedBox(height: 12),
            if (_error != null) ...[
              BryfoErrorBanner(
                message: _error!,
                onRetry: _load,
                retryLabel: s.retry,
              ),
              const SizedBox(height: 12),
            ],
            Expanded(
              child: _loading
                  ? const Center(
                      child: CircularProgressIndicator(strokeWidth: 2),
                    )
                  : TabBarView(
                      children: [
                        _buildDraftsList(c, s),
                        _buildScheduledList(c, s),
                      ],
                    ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildDraftsList(BryfoColors c, AppStrings s) {
    if (_drafts.isEmpty) {
      return BryfoEmptyState(
        icon: Icons.drafts_outlined,
        title: s.isZh ? '暂无草稿' : 'No drafts',
      );
    }
    return ListView.separated(
      itemCount: _drafts.length,
      separatorBuilder: (_, _) => const SizedBox(height: 8),
      itemBuilder: (ctx, i) {
        final d = _drafts[i];
        return BryfoSurfaceCard(
          secondary: true,
          padding: const EdgeInsets.all(14),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      d.subject.isNotEmpty
                          ? d.subject
                          : (s.isZh ? '(无主题)' : '(No subject)'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 13.5,
                        fontWeight: FontWeight.w600,
                        color: c.foreground,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      d.to.isNotEmpty
                          ? d.to.map((a) => a.email).join(', ')
                          : (s.isZh ? '无收件人' : 'No recipients'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                ),
              ),
              if (widget.onResumeDraft != null)
                BryfoButton(
                  compact: true,
                  variant: BryfoButtonVariant.secondary,
                  onPressed: () => widget.onResumeDraft!(d),
                  label: s.isZh ? '继续编辑' : 'Resume',
                ),
              const SizedBox(width: 4),
              IconButton(
                tooltip: s.delete,
                iconSize: 18,
                onPressed: () => _deleteDraft(d, s),
                icon: Icon(Icons.delete_outline_rounded, color: c.danger),
              ),
            ],
          ),
        );
      },
    );
  }

  Widget _buildScheduledList(BryfoColors c, AppStrings s) {
    if (_scheduled.isEmpty) {
      return BryfoEmptyState(
        icon: Icons.schedule_send_outlined,
        title: s.isZh ? '暂无定时发送邮件' : 'No scheduled messages',
      );
    }
    return ListView.separated(
      itemCount: _scheduled.length,
      separatorBuilder: (_, _) => const SizedBox(height: 8),
      itemBuilder: (ctx, i) {
        final msg = _scheduled[i];
        return BryfoSurfaceCard(
          secondary: true,
          padding: const EdgeInsets.all(14),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      msg.subject.isNotEmpty
                          ? msg.subject
                          : (s.isZh ? '(无主题)' : '(No subject)'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 13.5,
                        fontWeight: FontWeight.w600,
                        color: c.foreground,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      '${msg.to.map((a) => a.email).join(', ')} · ${msg.scheduledSendAt ?? ''}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: BryfoTypography.metaCaption(c),
                    ),
                  ],
                ),
              ),
              BryfoButton(
                compact: true,
                variant: BryfoButtonVariant.secondary,
                onPressed: () => _cancelScheduled(msg, s),
                label: s.isZh ? '取消排期' : 'Cancel schedule',
              ),
              const SizedBox(width: 4),
              IconButton(
                tooltip: s.delete,
                iconSize: 18,
                onPressed: () => _deleteScheduled(msg, s),
                icon: Icon(Icons.delete_outline_rounded, color: c.danger),
              ),
            ],
          ),
        );
      },
    );
  }
}
