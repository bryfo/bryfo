import 'dart:async';
import 'dart:convert';
import 'dart:math' as math;

import 'package:file_picker/file_picker.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_widget_from_html_core/flutter_widget_from_html_core.dart';
import 'package:intl/intl.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/providers/core_providers.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';
import 'rich_mail_editor.dart';

/// Supported compose entry modes.
enum ComposeMode { newEmail, reply, replyAll, forward, draft }

/// Immutable initialization payload for [ComposeModal].
@immutable
class ComposeInitialData {
  const ComposeInitialData({
    this.mode = ComposeMode.newEmail,
    this.accountId,
    this.fromAlias,
    this.to = const <String>[],
    this.cc = const <String>[],
    this.bcc = const <String>[],
    this.subject = '',
    this.bodyHtml = '',
    this.quotedHtml,
    this.inReplyTo,
    this.references,
    this.threadId,
    this.draftId,
    this.attachments = const <UploadedBlob>[],
  });

  final ComposeMode mode;
  final String? accountId;
  final String? fromAlias;
  final List<String> to;
  final List<String> cc;
  final List<String> bcc;
  final String subject;
  final String bodyHtml;
  final String? quotedHtml;
  final String? inReplyTo;
  final List<String>? references;
  final String? threadId;
  final String? draftId;
  final List<UploadedBlob> attachments;

  factory ComposeInitialData.newEmail({String? accountId, String? to}) =>
      ComposeInitialData(
        mode: ComposeMode.newEmail,
        accountId: accountId,
        to: to != null && to.trim().isNotEmpty ? <String>[to.trim()] : const [],
      );

  factory ComposeInitialData.reply({
    required MessageDetail original,
    required String accountId,
    bool replyAll = false,
    String? selfEmail,
  }) {
    final normalizedSelf = selfEmail?.trim().toLowerCase() ?? '';
    final replyToTarget =
        (original.replyTo != null && original.replyTo!.isNotEmpty)
            ? original.replyTo!.map(_formatAddr).toList()
            : <String>[
                _formatAddr(
                  Address(name: original.fromName, email: original.fromEmail),
                ),
              ];

    final ccList = <String>[];
    if (replyAll) {
      final seen = replyToTarget.map(extractEmailAddress).toSet();
      if (normalizedSelf.isNotEmpty) seen.add(normalizedSelf);
      for (final addr in <Address>[...original.to, ...original.cc]) {
        final key = addr.email.trim().toLowerCase();
        if (key.isEmpty || seen.contains(key)) continue;
        seen.add(key);
        ccList.add(_formatAddr(addr));
      }
    }

    final rawSubj = original.subject.trim();
    final subj = RegExp(r'^re:', caseSensitive: false).hasMatch(rawSubj)
        ? rawSubj
        : 'Re: $rawSubj';

    final refs = <String>[
      ...original.references,
      if (original.rfcMessageId.trim().isNotEmpty &&
          !original.references.contains(original.rfcMessageId.trim()))
        original.rfcMessageId.trim(),
    ];

    final escapedHeader = const HtmlEscape().convert(
      '${original.fromName.isNotEmpty ? "${original.fromName} <${original.fromEmail}>" : original.fromEmail} · ${original.sentAt}',
    );
    final quoted = original.bodyHtml.trim().isNotEmpty
        ? '<div><p><em>$escapedHeader</em></p><blockquote>${original.bodyHtml}</blockquote></div>'
        : '<div><p><em>$escapedHeader</em></p><blockquote>${const HtmlEscape().convert(original.bodyText).replaceAll('\n', '<br>')}</blockquote></div>';

    return ComposeInitialData(
      mode: replyAll ? ComposeMode.replyAll : ComposeMode.reply,
      accountId: accountId,
      to: replyToTarget,
      cc: ccList,
      subject: subj,
      quotedHtml: quoted,
      inReplyTo: original.rfcMessageId.isNotEmpty ? original.rfcMessageId : null,
      references: refs.isEmpty ? null : refs,
      threadId: original.threadId.isNotEmpty ? original.threadId : null,
    );
  }

  factory ComposeInitialData.forward({
    required MessageDetail original,
    required String accountId,
  }) {
    final rawSubj = original.subject.trim();
    final subj = RegExp(r'^fwd?:', caseSensitive: false).hasMatch(rawSubj)
        ? rawSubj
        : 'Fwd: $rawSubj';
    final esc = const HtmlEscape().convert;
    final header =
        '---------- Forwarded message ---------<br>'
        'From: ${esc(original.fromName.isNotEmpty ? "${original.fromName} <${original.fromEmail}>" : original.fromEmail)}<br>'
        'Date: ${esc(original.sentAt)}<br>'
        'Subject: ${esc(original.subject)}';
    final body = original.bodyHtml.trim().isNotEmpty
        ? original.bodyHtml
        : esc(original.bodyText).replaceAll('\n', '<br>');
    return ComposeInitialData(
      mode: ComposeMode.forward,
      accountId: accountId,
      subject: subj,
      quotedHtml: '<div><p>$header</p>$body</div>',
      threadId: original.threadId.isNotEmpty ? original.threadId : null,
    );
  }

  factory ComposeInitialData.fromDraft(Draft draft) => ComposeInitialData(
        mode: ComposeMode.draft,
        accountId: draft.accountId,
        fromAlias: draft.fromAlias,
        to: draft.to.map(_formatAddr).toList(),
        cc: draft.cc.map(_formatAddr).toList(),
        bcc: draft.bcc.map(_formatAddr).toList(),
        subject: draft.subject,
        bodyHtml: draft.bodyHtml.isNotEmpty
            ? draft.bodyHtml
            : const HtmlEscape()
                .convert(draft.bodyText)
                .replaceAll('\n', '<br>'),
        inReplyTo: draft.inReplyTo,
        references: draft.references,
        threadId: draft.threadId.isNotEmpty ? draft.threadId : null,
        draftId: draft.id,
        attachments: (draft.attachments ?? const <AttachmentMeta>[])
            .map(
              (a) => UploadedBlob(
                id: a.id,
                filename: a.filename,
                contentType: a.contentType,
                sizeBytes: a.sizeBytes,
              ),
            )
            .toList(),
      );

  static String _formatAddr(Address addr) {
    final email = addr.email.trim();
    final name = addr.name.trim();
    if (name.isEmpty || name.toLowerCase() == email.toLowerCase()) {
      return email;
    }
    return '$name <$email>';
  }
}

/// Opens [ComposeModal] as a floating dialog on desktop (`>= 700px`) or a
/// full-screen route on mobile (`< 700px`).
Future<SendEmailResponse?> showComposeModal(
  BuildContext context, {
  ComposeInitialData? initial,
  List<MailAccount>? accounts,
  BryfoApiClient? apiClient,
  ValueChanged<SendEmailResponse>? onSent,
  VoidCallback? onDraftSaved,
}) {
  final width = MediaQuery.sizeOf(context).width;
  final isDesktop = width >= 700;

  if (!isDesktop) {
    return Navigator.of(context).push<SendEmailResponse>(
      MaterialPageRoute<SendEmailResponse>(
        fullscreenDialog: true,
        builder: (routeCtx) => ComposeModal(
          initial: initial,
          accounts: accounts,
          apiClient: apiClient,
          fullScreen: true,
          onSent: (res) {
            onSent?.call(res);
          },
          onDraftSaved: onDraftSaved,
          onClose: () => Navigator.of(routeCtx).pop(),
          onSentClose: (res) => Navigator.of(routeCtx).pop(res),
        ),
      ),
    );
  }

  return showDialog<SendEmailResponse>(
    context: context,
    barrierDismissible: false,
    builder: (dialogCtx) {
      final c = dialogCtx.bryfo;
      return Dialog(
        backgroundColor: Colors.transparent,
        insetPadding: const EdgeInsets.all(24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(
            maxWidth: 760,
            maxHeight: 720,
            minWidth: 520,
          ),
          child: Container(
            decoration: BoxDecoration(
              color: c.surface,
              borderRadius: BorderRadius.circular(c.cardRadius),
              border: Border.all(color: c.border, width: c.borderWidth),
              boxShadow: c.overlayShadows,
            ),
            clipBehavior: Clip.antiAlias,
            child: ComposeModal(
              initial: initial,
              accounts: accounts,
              apiClient: apiClient,
              fullScreen: false,
              onSent: onSent,
              onDraftSaved: onDraftSaved,
              onClose: () => Navigator.of(dialogCtx).pop(),
              onSentClose: (res) => Navigator.of(dialogCtx).pop(res),
            ),
          ),
        ),
      );
    },
  );
}

/// Full-featured native email composer supporting New, Reply, Reply All,
/// Forward, and Draft resume modes.
class ComposeModal extends ConsumerStatefulWidget {
  const ComposeModal({
    super.key,
    this.initial,
    this.accounts,
    this.apiClient,
    this.fullScreen = false,
    this.autoSaveDelay = const Duration(milliseconds: 2500),
    this.onSent,
    this.onDraftSaved,
    this.onClose,
    this.onSentClose,
  });

  final ComposeInitialData? initial;
  final List<MailAccount>? accounts;
  final BryfoApiClient? apiClient;
  final bool fullScreen;
  final Duration autoSaveDelay;
  final ValueChanged<SendEmailResponse>? onSent;
  final VoidCallback? onDraftSaved;
  final VoidCallback? onClose;
  final ValueChanged<SendEmailResponse>? onSentClose;

  @override
  ConsumerState<ComposeModal> createState() => _ComposeModalState();
}

class _ComposeModalState extends ConsumerState<ComposeModal> {
  late final RichMailEditorController _editorController;
  late final TextEditingController _subjectController;
  late final ComposeInitialData _initial;

  List<MailAccount> _accounts = const [];
  String? _selectedAccountId;
  String? _selectedFromAlias;
  List<String> _to = const [];
  List<String> _cc = const [];
  List<String> _bcc = const [];
  bool _showCcBcc = false;
  bool _showQuoted = false;
  bool _signatureApplied = false;

  List<AddressSuggestion> _contactSuggestions = const [];
  Timer? _contactTimer;
  Timer? _autoSaveTimer;

  List<UploadedBlob> _attachments = <UploadedBlob>[];
  String? _draftId;
  DateTime? _scheduledAt;
  Duration? _followupPreset;

  bool _loadingAccounts = false;
  bool _uploading = false;
  bool _sending = false;
  bool _savingDraft = false;
  bool _generatingAlias = false;
  bool _runningAiAssist = false;
  bool _dirty = false;
  bool _sentOrDiscarded = false;
  String? _statusMessage;
  String? _errorMessage;
  bool _aliasAvailable = false;

  BryfoApiClient? get _api => widget.apiClient ?? ref.read(apiClientProvider);

  @override
  void initState() {
    super.initState();
    _initial = widget.initial ?? const ComposeInitialData();
    _editorController = RichMailEditorController(initialHtml: _initial.bodyHtml);
    _subjectController = TextEditingController(text: _initial.subject);
    _to = List<String>.from(_initial.to);
    _cc = List<String>.from(_initial.cc);
    _bcc = List<String>.from(_initial.bcc);
    _showCcBcc = _cc.isNotEmpty || _bcc.isNotEmpty;
    _attachments = List<UploadedBlob>.from(_initial.attachments);
    _draftId = _initial.draftId;
    _selectedAccountId = _initial.accountId;
    _selectedFromAlias = _initial.fromAlias;

    _editorController.addListener(_markDirty);
    _subjectController.addListener(_markDirty);

    if (widget.accounts != null) {
      _accounts = widget.accounts!;
      _ensureSelectedAccount();
      _maybeAppendSignature();
    } else {
      unawaited(_loadInitialMetadata());
    }
  }

  @override
  void dispose() {
    _contactTimer?.cancel();
    _autoSaveTimer?.cancel();
    _editorController.removeListener(_markDirty);
    _subjectController.removeListener(_markDirty);
    _editorController.dispose();
    _subjectController.dispose();
    super.dispose();
  }

  Future<void> _loadInitialMetadata() async {
    final api = _api;
    if (api == null) return;
    setState(() => _loadingAccounts = true);
    try {
      final fetched = await api.listAccounts();
      if (!mounted) return;
      setState(() {
        _accounts = fetched;
        _ensureSelectedAccount();
        _maybeAppendSignature();
      });
    } catch (_) {
      // Surface inline only if send fails or user triggers retry.
    } finally {
      if (mounted) setState(() => _loadingAccounts = false);
    }

    try {
      final aliasView = await api.getAliasProvider();
      if (mounted) {
        setState(() => _aliasAvailable = aliasView.configured);
      }
    } catch (_) {
      // Optional capability.
    }
  }

  void _ensureSelectedAccount() {
    if (_accounts.isEmpty) return;
    if (_selectedAccountId != null &&
        _accounts.any((a) => a.id == _selectedAccountId)) {
      return;
    }
    _selectedAccountId = _accounts.first.id;
  }

  MailAccount? get _activeAccount {
    for (final acc in _accounts) {
      if (acc.id == _selectedAccountId) return acc;
    }
    return _accounts.isNotEmpty ? _accounts.first : null;
  }

  void _maybeAppendSignature() {
    if (_signatureApplied || _initial.mode == ComposeMode.draft) return;
    final acc = _activeAccount;
    final sigHtml = acc?.signatureHtml?.trim() ?? '';
    final sigText = acc?.signatureText?.trim() ?? '';
    if (sigHtml.isNotEmpty) {
      _editorController.appendHtml(sigHtml);
      _signatureApplied = true;
    } else if (sigText.isNotEmpty) {
      _editorController.appendHtml(
        '<p>${const HtmlEscape().convert(sigText).replaceAll('\n', '<br>')}</p>',
      );
      _signatureApplied = true;
    }
  }

  void _markDirty() {
    if (_sentOrDiscarded) return;
    _dirty = true;
    _scheduleAutoSave();
  }

  void _scheduleAutoSave() {
    if (_sentOrDiscarded || _api == null || _selectedAccountId == null) return;
    _autoSaveTimer?.cancel();
    _autoSaveTimer = Timer(widget.autoSaveDelay, () {
      if (mounted && _dirty && !_sending && !_sentOrDiscarded) {
        unawaited(_saveDraft(silent: true));
      }
    });
  }

  void _onContactQueryChanged(String query) {
    _contactTimer?.cancel();
    final trimmed = query.trim();
    if (trimmed.isEmpty || _api == null) return;
    _contactTimer = Timer(const Duration(milliseconds: 220), () async {
      try {
        final contacts = await _api!.listContacts(query: trimmed, limit: 8);
        if (!mounted) return;
        setState(() {
          _contactSuggestions = contacts
              .map(
                (c) => AddressSuggestion(
                  email: c.email,
                  displayName: c.displayName,
                ),
              )
              .toList(growable: false);
        });
      } catch (_) {
        // Ignore transient autocomplete errors.
      }
    });
  }

  String _composeFullBodyHtml() {
    final mainHtml = _editorController.toCleanHtml();
    final quoted = _initial.quotedHtml?.trim() ?? '';
    if (quoted.isEmpty) return mainHtml;
    return '$mainHtml$quoted';
  }

  String _composeFullBodyText() {
    final mainText = _editorController.toPlainText();
    final quoted = _initial.quotedHtml?.trim() ?? '';
    if (quoted.isEmpty) return mainText;
    final plainQuoted = quoted
        .replaceAll(RegExp(r'<br\s*/?>', caseSensitive: false), '\n')
        .replaceAll(RegExp(r'<[^>]+>'), '');
    return '$mainText\n\n$plainQuoted';
  }

  String? _computeFollowupIso() {
    final preset = _followupPreset;
    if (preset == null) return null;
    return DateTime.now().toUtc().add(preset).toIso8601String();
  }

  Future<void> _generatePrivacyAlias() async {
    final api = _api;
    if (api == null || _generatingAlias) return;
    final s = AppStrings.maybeOf(context);
    setState(() {
      _generatingAlias = true;
      _errorMessage = null;
    });
    try {
      final alias = await api.createPrivacyAlias(
        note: _subjectController.text.trim().isNotEmpty
            ? _subjectController.text.trim()
            : 'Compose alias',
      );
      if (!mounted) return;
      setState(() {
        _selectedFromAlias = alias.email;
        _statusMessage = s.isZh
            ? '已生成隐私别名：${alias.email}'
            : 'Generated privacy alias: ${alias.email}';
      });
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _generatingAlias = false);
    }
  }

  Future<void> _pickAndUploadAttachment() async {
    final api = _api;
    if (api == null || _uploading) return;
    final s = AppStrings.maybeOf(context);
    final files = await FilePicker.pickFiles();
    if (files.isEmpty) return;

    setState(() {
      _uploading = true;
      _errorMessage = null;
    });
    try {
      for (final file in files) {
        final localPath = file.path;
        UploadedBlob blob;
        if (localPath != null && localPath.isNotEmpty) {
          blob = await api.uploadAttachment(
            filePath: localPath,
            filename: file.name,
          );
        } else {
          final bytes = await file.xFile.readAsBytes();
          blob = await api.uploadAttachmentBytes(
            bytes: bytes,
            filename: file.name,
          );
        }
        if (!mounted) return;
        setState(() {
          _attachments.add(blob);
          _markDirty();
        });
      }
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _uploading = false);
    }
  }

  Future<void> _openTemplatePicker() async {
    final api = _api;
    if (api == null) return;
    final s = AppStrings.maybeOf(context);
    List<Template> templates;
    try {
      templates = await api.listTemplates();
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
      return;
    }
    if (!mounted) return;

    final chosen = await showModalBottomSheet<Template>(
      context: context,
      backgroundColor: context.bryfo.overlay,
      builder: (sheetCtx) {
        final c = sheetCtx.bryfo;
        if (templates.isEmpty) {
          return SafeArea(
            child: Padding(
              padding: const EdgeInsets.all(24),
              child: BryfoEmptyState(
                icon: Icons.description_outlined,
                title: s.isZh ? '暂无邮件模板' : 'No templates yet',
                subtitle: s.isZh
                    ? '可在设置 → 模板中创建常用回复模板。'
                    : 'Create reusable templates in Settings → Templates.',
              ),
            ),
          );
        }
        return SafeArea(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxHeight: 380),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(16, 14, 16, 8),
                  child: Text(
                    s.templatesLabel,
                    style: TextStyle(
                      fontSize: 14,
                      fontWeight: FontWeight.w600,
                      color: c.foreground,
                    ),
                  ),
                ),
                Divider(height: 1, color: c.separator),
                Flexible(
                  child: ListView.separated(
                    shrinkWrap: true,
                    itemCount: templates.length,
                    separatorBuilder: (_, _) =>
                        Divider(height: 1, color: c.separator),
                    itemBuilder: (_, idx) {
                      final t = templates[idx];
                      return ListTile(
                        dense: true,
                        leading: Icon(
                          Icons.description_outlined,
                          size: 18,
                          color: c.muted,
                        ),
                        title: Text(
                          t.name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 13,
                            fontWeight: FontWeight.w500,
                            color: c.foreground,
                          ),
                        ),
                        subtitle: t.subject.isNotEmpty
                            ? Text(
                                t.subject,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(fontSize: 12, color: c.muted),
                              )
                            : null,
                        onTap: () => Navigator.of(sheetCtx).pop(t),
                      );
                    },
                  ),
                ),
              ],
            ),
          ),
        );
      },
    );

    if (chosen == null || !mounted) return;
    if (_subjectController.text.trim().isEmpty && chosen.subject.isNotEmpty) {
      _subjectController.text = chosen.subject;
    }
    _editorController.appendHtml(chosen.bodyHtml);
    _markDirty();
  }

  Future<void> _runAiAssist(String instruction) async {
    final api = _api;
    if (api == null || _runningAiAssist) return;
    final s = AppStrings.maybeOf(context);
    setState(() {
      _runningAiAssist = true;
      _errorMessage = null;
    });
    try {
      final result = await api.composeAssist(
        instruction: instruction,
        draftText: _editorController.toPlainText().trim().isNotEmpty
            ? _editorController.toPlainText()
            : null,
        contextThreadId: _initial.threadId,
      );
      if (!mounted) return;
      if (_subjectController.text.trim().isEmpty &&
          result.subject.trim().isNotEmpty) {
        _subjectController.text = result.subject.trim();
      }
      if (result.bodyHtml.trim().isNotEmpty) {
        _editorController.loadHtml(result.bodyHtml);
      } else if (result.bodyText.trim().isNotEmpty) {
        _editorController.clear();
        _editorController.insertPlainText(result.bodyText);
      }
      setState(() {
        _statusMessage = s.isZh ? '已应用 AI 写作建议' : 'AI draft applied';
        _markDirty();
      });
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _runningAiAssist = false);
    }
  }

  Future<void> _pickScheduleTime() async {
    final now = DateTime.now();
    final initialDate = _scheduledAt ?? now.add(const Duration(hours: 2));
    final pickedDate = await showDatePicker(
      context: context,
      initialDate: initialDate.isBefore(now) ? now : initialDate,
      firstDate: now,
      lastDate: now.add(const Duration(days: 365)),
    );
    if (pickedDate == null || !mounted) return;
    final pickedTime = await showTimePicker(
      context: context,
      initialTime: TimeOfDay.fromDateTime(initialDate),
    );
    if (pickedTime == null || !mounted) return;
    final combined = DateTime(
      pickedDate.year,
      pickedDate.month,
      pickedDate.day,
      pickedTime.hour,
      pickedTime.minute,
    );
    setState(() => _scheduledAt = combined);
  }

  Future<void> _saveDraft({bool silent = false}) async {
    final api = _api;
    final accountId = _selectedAccountId;
    if (api == null || accountId == null || _savingDraft || _sentOrDiscarded) {
      return;
    }
    final s = AppStrings.maybeOf(context);
    setState(() {
      _savingDraft = true;
      if (!silent) _errorMessage = null;
    });
    try {
      final attachmentIds = _attachments.map((e) => e.id).toList();
      final Draft saved;
      if (_draftId != null && _draftId!.isNotEmpty) {
        saved = await api.updateDraft(
          _draftId!,
          accountId: accountId,
          fromAlias: _selectedFromAlias,
          threadId: _initial.threadId,
          to: _to,
          cc: _cc.isEmpty ? null : _cc,
          bcc: _bcc.isEmpty ? null : _bcc,
          subject: _subjectController.text,
          bodyHtml: _composeFullBodyHtml(),
          bodyText: _composeFullBodyText(),
          inReplyTo: _initial.inReplyTo,
          references: _initial.references,
          attachmentIds: attachmentIds.isEmpty ? null : attachmentIds,
        );
      } else {
        saved = await api.createDraft(
          accountId: accountId,
          fromAlias: _selectedFromAlias,
          threadId: _initial.threadId,
          to: _to,
          cc: _cc.isEmpty ? null : _cc,
          bcc: _bcc.isEmpty ? null : _bcc,
          subject: _subjectController.text,
          bodyHtml: _composeFullBodyHtml(),
          bodyText: _composeFullBodyText(),
          inReplyTo: _initial.inReplyTo,
          references: _initial.references,
          attachmentIds: attachmentIds.isEmpty ? null : attachmentIds,
        );
      }
      if (!mounted) return;
      _draftId = saved.id;
      _dirty = false;
      widget.onDraftSaved?.call();
      if (!silent) {
        setState(() => _statusMessage = s.draftSaved);
      }
    } on BryfoApiException catch (e) {
      if (!mounted || silent) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted || silent) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _savingDraft = false);
    }
  }

  Future<void> _discardDraft() async {
    final s = AppStrings.maybeOf(context);
    if (_dirty || (_draftId != null && _draftId!.isNotEmpty)) {
      final confirm = await showDialog<bool>(
        context: context,
        builder: (dialogCtx) {
          final c = dialogCtx.bryfo;
          return AlertDialog(
            backgroundColor: c.overlay,
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(c.cardRadius),
              side: BorderSide(color: c.border, width: c.borderWidth),
            ),
            title: Text(
              s.discardDraft,
              style: TextStyle(
                fontSize: 15,
                fontWeight: FontWeight.w600,
                color: c.foreground,
              ),
            ),
            content: Text(
              s.discardDraftConfirm,
              style: TextStyle(fontSize: 13, color: c.muted),
            ),
            actions: [
              BryfoButton(
                onPressed: () => Navigator.of(dialogCtx).pop(false),
                label: s.cancel,
                variant: BryfoButtonVariant.ghost,
                compact: true,
              ),
              BryfoButton(
                onPressed: () => Navigator.of(dialogCtx).pop(true),
                label: s.discardDraft,
                variant: BryfoButtonVariant.danger,
                compact: true,
              ),
            ],
          );
        },
      );
      if (confirm != true) return;
    }

    _autoSaveTimer?.cancel();
    _sentOrDiscarded = true;
    final api = _api;
    if (api != null && _draftId != null && _draftId!.isNotEmpty) {
      try {
        await api.deleteDraft(_draftId!);
        widget.onDraftSaved?.call();
      } catch (_) {
        // Ignore delete failure on dismiss.
      }
    }
    if (mounted) widget.onClose?.call();
  }

  bool _validateBeforeSend() {
    final s = AppStrings.maybeOf(context);
    if (_selectedAccountId == null || _selectedAccountId!.isEmpty) {
      setState(
        () => _errorMessage = s.isZh
            ? '请先选择发件账号'
            : 'Please select a sending account first.',
      );
      return false;
    }
    if (_to.isEmpty) {
      setState(() => _errorMessage = s.recipientsRequired);
      return false;
    }
    final allAddrs = <String>[..._to, ..._cc, ..._bcc];
    for (final raw in allAddrs) {
      if (!formatChipLabel(raw).valid) {
        setState(() => _errorMessage = '${s.invalidEmailAddress}: $raw');
        return false;
      }
    }
    return true;
  }

  Future<void> _send() async {
    if (_sending) return;
    final api = _api;
    if (api == null) return;
    if (!_validateBeforeSend()) return;

    final s = AppStrings.maybeOf(context);
    final messenger = ScaffoldMessenger.maybeOf(context);
    _autoSaveTimer?.cancel();
    setState(() {
      _sending = true;
      _errorMessage = null;
    });

    try {
      final undoSecs = _activeAccount?.undoSendSeconds ?? 5;
      final res = await api.sendEmail(
        SendEmailInput(
          accountId: _selectedAccountId!,
          fromAlias: _selectedFromAlias,
          to: _to,
          cc: _cc.isEmpty ? null : _cc,
          bcc: _bcc.isEmpty ? null : _bcc,
          subject: _subjectController.text.trim(),
          bodyHtml: _composeFullBodyHtml(),
          bodyText: _composeFullBodyText(),
          inReplyTo: _initial.inReplyTo,
          references: _initial.references,
          attachmentIds: _attachments.isEmpty
              ? null
              : _attachments.map((a) => a.id).toList(),
          draftId: _draftId,
          scheduledAt: _scheduledAt?.toUtc().toIso8601String(),
          followupAt: _computeFollowupIso(),
          undoSeconds: _scheduledAt == null ? undoSecs : null,
        ),
      );
      _sentOrDiscarded = true;
      widget.onSent?.call(res);

      if (mounted && messenger != null) {
        final token = res.undoToken;
        if (token != null && token.isNotEmpty) {
          _showUndoSendSnackBar(
            context,
            messenger: messenger,
            api: api,
            undoToken: token,
            seconds: undoSecs.clamp(3, 30),
          );
        } else {
          messenger.showSnackBar(
            SnackBar(
              behavior: SnackBarBehavior.floating,
              content: Text(
                res.scheduled == true
                    ? (s.isZh ? '已排期发送' : 'Message scheduled')
                    : s.sentSuccess,
              ),
            ),
          );
        }
      }

      if (mounted) {
        if (widget.onSentClose != null) {
          widget.onSentClose!(res);
        } else {
          widget.onClose?.call();
        }
      }
    } on BryfoApiException catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = s.translateErrorCode(e.code, e.message));
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorMessage = e.toString());
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  void _showUndoSendSnackBar(
    BuildContext context, {
    required ScaffoldMessengerState messenger,
    required BryfoApiClient api,
    required String undoToken,
    required int seconds,
  }) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    messenger.hideCurrentSnackBar();
    messenger.showSnackBar(
      SnackBar(
        duration: Duration(seconds: seconds),
        behavior: SnackBarBehavior.floating,
        backgroundColor: c.overlay,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(c.radius),
          side: BorderSide(color: c.border, width: c.borderWidth),
        ),
        content: _UndoCountdownLabel(
          seconds: seconds,
          message: s.undoSendToast,
          color: c.foreground,
        ),
        action: SnackBarAction(
          label: s.undo,
          textColor: c.accentSoftForeground,
          onPressed: () {
            unawaited(() async {
              try {
                await api.cancelUndoSend(undoToken);
                messenger.showSnackBar(
                  SnackBar(
                    behavior: SnackBarBehavior.floating,
                    content: Text(
                      s.isZh ? '已撤回发送并存回草稿' : 'Send cancelled; saved to drafts',
                    ),
                  ),
                );
              } catch (_) {
                // Window expired or network failure.
              }
            }());
          },
        ),
      ),
    );
  }

  String _formatBytes(int bytes) {
    if (bytes < 1024) return '$bytes B';
    if (bytes < 1024 * 1024) {
      return '${(bytes / 1024).toStringAsFixed(1)} KB';
    }
    return '${(bytes / (1024 * 1024)).toStringAsFixed(1)} MB';
  }

  String _titleForMode(AppStrings s) => switch (_initial.mode) {
        ComposeMode.newEmail => s.composeNew,
        ComposeMode.reply => s.reply,
        ComposeMode.replyAll => s.replyAll,
        ComposeMode.forward => s.forward,
        ComposeMode.draft => s.composeTitle,
      };

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final acc = _activeAccount;
    final aliases = acc?.sendAsAliases ?? const <String>[];
    final fromOptions = <({String? alias, String label})>[
      if (acc != null)
        (
          alias: null,
          label: acc.displayName.isNotEmpty
              ? '${acc.displayName} <${acc.email}>'
              : acc.email,
        ),
      for (final a in aliases) (alias: a, label: a),
      if (_selectedFromAlias != null &&
          _selectedFromAlias!.isNotEmpty &&
          !aliases.contains(_selectedFromAlias))
        (alias: _selectedFromAlias, label: _selectedFromAlias!),
    ];

    final body = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // Top Header Bar
        Container(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
          decoration: BoxDecoration(
            color: c.surfaceSecondary,
            border: Border(bottom: BorderSide(color: c.separator, width: 1)),
          ),
          child: Row(
            children: [
              Icon(Icons.edit_note_rounded, size: 20, color: c.accent),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  _titleForMode(s),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 14,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
              ),
              if (_savingDraft) ...[
                Text(
                  s.isZh ? '保存中…' : 'Saving…',
                  style: BryfoTypography.metaCaption(c),
                ),
                const SizedBox(width: 8),
              ],
              IconButton(
                tooltip: s.discardDraft,
                onPressed: _discardDraft,
                icon: Icon(Icons.delete_outline_rounded, size: 18, color: c.muted),
                visualDensity: VisualDensity.compact,
              ),
              IconButton(
                tooltip: s.close,
                onPressed: () {
                  if (_dirty && !_sentOrDiscarded) {
                    unawaited(_saveDraft(silent: true));
                  }
                  widget.onClose?.call();
                },
                icon: Icon(Icons.close_rounded, size: 19, color: c.foreground),
                visualDensity: VisualDensity.compact,
              ),
            ],
          ),
        ),

        // Scrollable form body
        Expanded(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (_errorMessage != null) ...[
                  BryfoErrorBanner(
                    message: _errorMessage!,
                    onDismiss: () => setState(() => _errorMessage = null),
                  ),
                  const SizedBox(height: 10),
                ],
                if (_statusMessage != null) ...[
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 12,
                      vertical: 7,
                    ),
                    decoration: BoxDecoration(
                      color: c.successSoft,
                      borderRadius: BorderRadius.circular(c.radius),
                      border: Border.all(
                        color: c.success.withValues(alpha: 0.4),
                      ),
                    ),
                    child: Row(
                      children: [
                        Icon(
                          Icons.check_circle_outline_rounded,
                          size: 15,
                          color: c.successSoftForeground,
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            _statusMessage!,
                            style: TextStyle(
                              fontSize: 12,
                              color: c.successSoftForeground,
                            ),
                          ),
                        ),
                        InkWell(
                          onTap: () => setState(() => _statusMessage = null),
                          child: Icon(
                            Icons.close_rounded,
                            size: 14,
                            color: c.successSoftForeground,
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(height: 10),
                ],

                // Compact inline-label From row
                Container(
                  padding:
                      const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                  decoration: BoxDecoration(
                    color: c.fieldBackground,
                    borderRadius: BorderRadius.circular(c.buttonRadius),
                    border: Border.all(
                      color: c.fieldBorder,
                      width: c.borderWidth,
                    ),
                  ),
                  child: Row(
                    children: [
                      SizedBox(
                        width: 48,
                        child: Text(
                          s.fromLabel,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 12,
                            fontWeight: FontWeight.w500,
                            color: c.muted,
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: _loadingAccounts
                            ? Text(
                                s.loading,
                                style: TextStyle(fontSize: 12.5, color: c.muted),
                              )
                            : Wrap(
                                spacing: 8,
                                runSpacing: 4,
                                crossAxisAlignment: WrapCrossAlignment.center,
                                children: [
                                  if (_accounts.length > 1)
                                    ConstrainedBox(
                                      constraints:
                                          const BoxConstraints(maxWidth: 260),
                                      child: DropdownButtonHideUnderline(
                                        child: DropdownButton<String>(
                                          value: _selectedAccountId,
                                          isDense: true,
                                          isExpanded: true,
                                          dropdownColor: c.overlay,
                                          style: TextStyle(
                                            fontSize: 12.5,
                                            color: c.foreground,
                                          ),
                                          items: _accounts
                                              .map(
                                                (a) => DropdownMenuItem<String>(
                                                  value: a.id,
                                                  child: Text(
                                                    a.email,
                                                    maxLines: 1,
                                                    overflow:
                                                        TextOverflow.ellipsis,
                                                  ),
                                                ),
                                              )
                                              .toList(),
                                          onChanged: (nextId) {
                                            if (nextId == null) return;
                                            setState(() {
                                              _selectedAccountId = nextId;
                                              _selectedFromAlias = null;
                                            });
                                          },
                                        ),
                                      ),
                                    ),
                                  if (fromOptions.length > 1 ||
                                      (_accounts.length <= 1 &&
                                          fromOptions.isNotEmpty))
                                    ConstrainedBox(
                                      constraints:
                                          const BoxConstraints(maxWidth: 320),
                                      child: DropdownButtonHideUnderline(
                                        child: DropdownButton<String>(
                                          value: _selectedFromAlias ?? '',
                                          isDense: true,
                                          isExpanded: true,
                                          dropdownColor: c.overlay,
                                          style: TextStyle(
                                            fontSize: 12.5,
                                            color: c.foreground,
                                          ),
                                          items: fromOptions
                                              .map(
                                                (opt) =>
                                                    DropdownMenuItem<String>(
                                                  value: opt.alias ?? '',
                                                  child: Text(
                                                    opt.label,
                                                    maxLines: 1,
                                                    overflow:
                                                        TextOverflow.ellipsis,
                                                  ),
                                                ),
                                              )
                                              .toList(),
                                          onChanged: (val) {
                                            setState(() {
                                              _selectedFromAlias =
                                                  (val == null || val.isEmpty)
                                                      ? null
                                                      : val;
                                            });
                                          },
                                        ),
                                      ),
                                    ),
                                ],
                              ),
                      ),
                      if (_aliasAvailable)
                        Tooltip(
                          message: s.privacyAliasLabel,
                          child: BryfoButton(
                            onPressed: _generatingAlias
                                ? null
                                : _generatePrivacyAlias,
                            label: s.isZh ? '别名' : 'Alias',
                            icon: Icons.masks_outlined,
                            variant: BryfoButtonVariant.ghost,
                            compact: true,
                            loading: _generatingAlias,
                          ),
                        ),
                    ],
                  ),
                ),
                const SizedBox(height: 8),

                // To row
                AddressChipInput(
                  label: s.toLabel,
                  inlineLabel: true,
                  values: _to,
                  suggestions: _contactSuggestions,
                  onQueryChanged: _onContactQueryChanged,
                  onChanged: (next) {
                    setState(() {
                      _to = next;
                      _markDirty();
                    });
                  },
                  trailing: InkWell(
                    onTap: () => setState(() => _showCcBcc = !_showCcBcc),
                    borderRadius: BorderRadius.circular(4),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 6,
                        vertical: 4,
                      ),
                      child: Text(
                        _showCcBcc ? (s.isZh ? '隐藏' : 'Hide') : 'Cc / Bcc',
                        style: TextStyle(
                          fontSize: 11.5,
                          fontWeight: FontWeight.w500,
                          color: c.muted,
                        ),
                      ),
                    ),
                  ),
                ),
                if (_showCcBcc) ...[
                  const SizedBox(height: 8),
                  AddressChipInput(
                    label: s.ccLabel,
                    inlineLabel: true,
                    values: _cc,
                    suggestions: _contactSuggestions,
                    onQueryChanged: _onContactQueryChanged,
                    onChanged: (next) {
                      setState(() {
                        _cc = next;
                        _markDirty();
                      });
                    },
                  ),
                  const SizedBox(height: 8),
                  AddressChipInput(
                    label: s.bccLabel,
                    inlineLabel: true,
                    values: _bcc,
                    suggestions: _contactSuggestions,
                    onQueryChanged: _onContactQueryChanged,
                    onChanged: (next) {
                      setState(() {
                        _bcc = next;
                        _markDirty();
                      });
                    },
                  ),
                ],
                const SizedBox(height: 8),

                // Subject row (compact inlineLabel)
                Container(
                  padding:
                      const EdgeInsets.symmetric(horizontal: 10, vertical: 2),
                  decoration: BoxDecoration(
                    color: c.fieldBackground,
                    borderRadius: BorderRadius.circular(c.buttonRadius),
                    border: Border.all(
                      color: c.fieldBorder,
                      width: c.borderWidth,
                    ),
                  ),
                  child: Row(
                    children: [
                      SizedBox(
                        width: 48,
                        child: Text(
                          s.subjectLabel,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 12,
                            fontWeight: FontWeight.w500,
                            color: c.muted,
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: TextField(
                          controller: _subjectController,
                          style: TextStyle(
                            fontSize: 13.5,
                            fontWeight: FontWeight.w500,
                            color: c.foreground,
                          ),
                          decoration: InputDecoration(
                            isDense: true,
                            filled: false,
                            border: InputBorder.none,
                            enabledBorder: InputBorder.none,
                            focusedBorder: InputBorder.none,
                            contentPadding:
                                const EdgeInsets.symmetric(vertical: 9),
                            hintText: s.subjectPlaceholder,
                            hintStyle: TextStyle(fontSize: 13, color: c.muted),
                          ),
                        ),
                      ),
                    ],
                  ),
                ),

                // Active scheduling / follow-up chips
                if (_scheduledAt != null || _followupPreset != null) ...[
                  const SizedBox(height: 8),
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: [
                      if (_scheduledAt != null)
                        BryfoTagPill(
                          leading: Icon(
                            Icons.schedule_send_outlined,
                            size: 12,
                            color: c.muted,
                          ),
                          label:
                              '${s.isZh ? "定时" : "Scheduled"}: ${DateFormat('MM-dd HH:mm').format(_scheduledAt!)}',
                          onRemove: () => setState(() => _scheduledAt = null),
                        ),
                      if (_followupPreset != null)
                        BryfoTagPill(
                          leading: Icon(
                            Icons.notifications_active_outlined,
                            size: 12,
                            color: c.muted,
                          ),
                          label:
                              '${s.isZh ? "跟进提醒" : "Follow-up"}: ${_followupPreset!.inDays}d',
                          onRemove: () =>
                              setState(() => _followupPreset = null),
                        ),
                    ],
                  ),
                ],

                // Uploaded attachments chip list
                if (_attachments.isNotEmpty || _uploading) ...[
                  const SizedBox(height: 8),
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      for (final att in _attachments)
                        BryfoTagPill(
                          leading: Icon(
                            Icons.attach_file_rounded,
                            size: 12,
                            color: c.muted,
                          ),
                          label:
                              '${att.filename} (${_formatBytes(att.sizeBytes)})',
                          onRemove: () {
                            setState(() {
                              _attachments.removeWhere((a) => a.id == att.id);
                              _markDirty();
                            });
                          },
                        ),
                      if (_uploading)
                        Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            const SizedBox.square(
                              dimension: 13,
                              child: CircularProgressIndicator(strokeWidth: 2),
                            ),
                            const SizedBox(width: 6),
                            Text(
                              s.isZh ? '上传中…' : 'Uploading…',
                              style: BryfoTypography.metaCaption(c),
                            ),
                          ],
                        ),
                    ],
                  ),
                ],

                const SizedBox(height: 10),

                // Rich Mail Editor
                RichMailEditor(
                  controller: _editorController,
                  minHeight: widget.fullScreen ? 220 : 190,
                  maxHeight: widget.fullScreen ? 420 : 320,
                  onChanged: (_) => _markDirty(),
                ),

                // Collapsible quoted original message
                if (_initial.quotedHtml != null &&
                    _initial.quotedHtml!.trim().isNotEmpty) ...[
                  const SizedBox(height: 8),
                  Align(
                    alignment: Alignment.centerLeft,
                    child: TextButton.icon(
                      onPressed: () =>
                          setState(() => _showQuoted = !_showQuoted),
                      style: TextButton.styleFrom(
                        foregroundColor: c.muted,
                        padding: const EdgeInsets.symmetric(
                          horizontal: 8,
                          vertical: 4,
                        ),
                        minimumSize: const Size(0, 28),
                      ),
                      icon: Icon(
                        _showQuoted
                            ? Icons.unfold_less_rounded
                            : Icons.more_horiz_rounded,
                        size: 16,
                      ),
                      label: Text(
                        _showQuoted
                            ? (s.isZh ? '隐藏引用原文' : 'Hide quoted text')
                            : (s.isZh ? '显示引用原文' : 'Show quoted text'),
                        style: const TextStyle(fontSize: 12),
                      ),
                    ),
                  ),
                  if (_showQuoted)
                    Container(
                      padding: const EdgeInsets.all(10),
                      decoration: BoxDecoration(
                        color: c.surfaceSecondary,
                        borderRadius: BorderRadius.circular(c.radius),
                        border: Border.fromBorderSide(c.secondaryBorder()),
                      ),
                      child: HtmlWidget(
                        _initial.quotedHtml!,
                        textStyle: TextStyle(fontSize: 12.5, color: c.muted),
                      ),
                    ),
                ],
              ],
            ),
          ),
        ),

        // Bottom Compose Action Toolbar
        Container(
          width: double.infinity,
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
          decoration: BoxDecoration(
            color: c.surfaceSecondary,
            border: Border(top: BorderSide(color: c.separator, width: 1)),
          ),
          child: Wrap(
            spacing: 6,
            runSpacing: 6,
            alignment: WrapAlignment.spaceBetween,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  BryfoButton(
                    onPressed: _sending ? null : _send,
                    loading: _sending,
                    icon: _scheduledAt != null
                        ? Icons.schedule_send_rounded
                        : Icons.send_rounded,
                    label: _scheduledAt != null
                        ? s.scheduleSend
                        : (_sending ? s.sending : s.send),
                    variant: BryfoButtonVariant.primary,
                    compact: true,
                  ),
                  const SizedBox(width: 6),
                  BryfoButton(
                    onPressed: _savingDraft ? null : () => _saveDraft(),
                    label: s.saveDraft,
                    variant: BryfoButtonVariant.ghost,
                    compact: true,
                  ),
                ],
              ),
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  // AI Compose Assist menu
                  PopupMenuButton<String>(
                    tooltip: s.aiComposeAssist,
                    enabled: !_runningAiAssist,
                    color: c.overlay,
                    icon: _runningAiAssist
                        ? const SizedBox.square(
                            dimension: 16,
                            child: CircularProgressIndicator(strokeWidth: 2),
                          )
                        : Icon(
                            Icons.auto_awesome_rounded,
                            size: 18,
                            color: c.accent,
                          ),
                    onSelected: _runAiAssist,
                    itemBuilder: (_) => [
                      PopupMenuItem(
                        value: 'Draft a clear, helpful reply based on context.',
                        child: Text(s.isZh ? 'AI 起草' : 'Draft'),
                      ),
                      PopupMenuItem(
                        value: 'Polish grammar, clarity, and flow.',
                        child: Text(s.aiDraftPolish),
                      ),
                      PopupMenuItem(
                        value: 'Make the message much shorter and concise.',
                        child: Text(s.aiDraftShorter),
                      ),
                      PopupMenuItem(
                        value: 'Rewrite in a formal, professional tone.',
                        child: Text(s.aiDraftFormal),
                      ),
                      PopupMenuItem(
                        value: 'Rewrite in a warm, friendly tone.',
                        child: Text(s.isZh ? '更友好' : 'Friendly'),
                      ),
                    ],
                  ),
                  // Attachment picker
                  IconButton(
                    tooltip: s.attachFile,
                    onPressed: _uploading ? null : _pickAndUploadAttachment,
                    icon: Icon(
                      Icons.attach_file_rounded,
                      size: 18,
                      color: c.foreground,
                    ),
                    visualDensity: VisualDensity.compact,
                  ),
                  // Templates picker
                  IconButton(
                    tooltip: s.templatesLabel,
                    onPressed: _openTemplatePicker,
                    icon: Icon(
                      Icons.description_outlined,
                      size: 18,
                      color: c.foreground,
                    ),
                    visualDensity: VisualDensity.compact,
                  ),
                  // Follow-up reminder preset menu
                  PopupMenuButton<Duration?>(
                    tooltip: s.followUp,
                    color: c.overlay,
                    icon: Icon(
                      Icons.notifications_none_rounded,
                      size: 18,
                      color: _followupPreset != null
                          ? c.accentSoftForeground
                          : c.foreground,
                    ),
                    onSelected: (d) => setState(() => _followupPreset = d),
                    itemBuilder: (_) => [
                      PopupMenuItem(
                        value: const Duration(days: 1),
                        child: Text(s.isZh ? '1 天后提醒' : 'Follow up in 1 day'),
                      ),
                      PopupMenuItem(
                        value: const Duration(days: 3),
                        child: Text(s.followUp3Days),
                      ),
                      PopupMenuItem(
                        value: const Duration(days: 7),
                        child: Text(s.followUp1Week),
                      ),
                      if (_followupPreset != null)
                        PopupMenuItem(
                          value: null,
                          child: Text(s.clear),
                        ),
                    ],
                  ),
                  // Schedule send picker
                  IconButton(
                    tooltip: s.scheduleSend,
                    onPressed: _pickScheduleTime,
                    icon: Icon(
                      Icons.schedule_send_outlined,
                      size: 18,
                      color: _scheduledAt != null
                          ? c.accentSoftForeground
                          : c.foreground,
                    ),
                    visualDensity: VisualDensity.compact,
                  ),
                ],
              ),
            ],
          ),
        ),
      ],
    );

    if (widget.fullScreen) {
      return Scaffold(
        backgroundColor: c.surface,
        body: SafeArea(child: body),
      );
    }

    return Material(color: c.surface, child: body);
  }
}

class _UndoCountdownLabel extends StatefulWidget {
  const _UndoCountdownLabel({
    required this.seconds,
    required this.message,
    required this.color,
  });

  final int seconds;
  final String message;
  final Color color;

  @override
  State<_UndoCountdownLabel> createState() => _UndoCountdownLabelState();
}

class _UndoCountdownLabelState extends State<_UndoCountdownLabel> {
  late int _remaining;
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    _remaining = widget.seconds;
    _timer = Timer.periodic(const Duration(seconds: 1), (t) {
      if (!mounted) {
        t.cancel();
        return;
      }
      setState(() {
        _remaining = math.max(0, _remaining - 1);
      });
      if (_remaining == 0) t.cancel();
    });
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Text(
      '${widget.message} (${_remaining}s)',
      style: TextStyle(
        fontSize: 13,
        color: widget.color,
        fontFeatures: BryfoTypography.tabularNums,
      ),
    );
  }
}
