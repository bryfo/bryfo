import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';
import 'package:open_filex/open_filex.dart';
import 'package:path/path.dart' as p;
import 'package:path_provider/path_provider.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/network/bryfo_api_client.dart';
import '../../../core/theme/theme.dart';
import '../../../shared/widgets/widgets.dart';

/// Formats a byte count into a human-readable string (`tabular-nums`).
String formatAttachmentBytes(int bytes) {
  if (bytes < 1024) return '$bytes B';
  if (bytes < 1024 * 1024) return '${(bytes / 1024).toStringAsFixed(1)} KB';
  return '${(bytes / (1024 * 1024)).toStringAsFixed(1)} MB';
}

/// Returns true strictly for safe raster bitmap MIME types that may preview inline.
/// SVG, HTML, JS, XML, and PDF are NEVER rendered as active inline content.
bool isSafeRasterImageMime(String contentType, String filename) {
  final ct = contentType.trim().toLowerCase().split(';').first;
  if (ct == 'image/png' ||
      ct == 'image/jpeg' ||
      ct == 'image/jpg' ||
      ct == 'image/gif' ||
      ct == 'image/webp') {
    return true;
  }
  final lower = filename.toLowerCase();
  return lower.endsWith('.png') ||
      lower.endsWith('.jpg') ||
      lower.endsWith('.jpeg') ||
      lower.endsWith('.gif') ||
      lower.endsWith('.webp');
}

/// Returns true for safe plain-text / source / data previews displayed inside
/// a non-executing [SelectableText] viewer.
bool isSafeTextPreviewMime(String contentType, String filename) {
  final ct = contentType.trim().toLowerCase().split(';').first;
  if (ct.startsWith('text/') ||
      ct == 'application/json' ||
      ct == 'application/xml' ||
      ct == 'text/calendar') {
    return true;
  }
  final lower = filename.toLowerCase();
  for (final ext in const [
    '.txt',
    '.md',
    '.json',
    '.csv',
    '.log',
    '.xml',
    '.yaml',
    '.yml',
    '.ics',
    '.html',
    '.htm',
    '.svg',
  ]) {
    if (lower.endsWith(ext)) return true;
  }
  return false;
}

/// Safe modal previewer for email attachments.
///
/// - Raster images render via `InteractiveViewer` + `Image.memory`
/// - Text/code files render safely as inert `SelectableText`
/// - All other types (PDF, Office, binaries) offer Download & Open via `open_filex`
class AttachmentPreviewDialog extends StatefulWidget {
  const AttachmentPreviewDialog({
    super.key,
    required this.attachment,
    required this.apiClient,
  });

  final AttachmentMeta attachment;
  final BryfoApiClient? apiClient;

  static Future<void> show(
    BuildContext context, {
    required AttachmentMeta attachment,
    required BryfoApiClient? apiClient,
  }) {
    return showDialog<void>(
      context: context,
      builder: (_) => AttachmentPreviewDialog(
        attachment: attachment,
        apiClient: apiClient,
      ),
    );
  }

  @override
  State<AttachmentPreviewDialog> createState() =>
      _AttachmentPreviewDialogState();
}

class _AttachmentPreviewDialogState extends State<AttachmentPreviewDialog> {
  Uint8List? _bytes;
  bool _loading = false;
  bool _opening = false;
  String? _error;

  bool get _isImage => isSafeRasterImageMime(
        widget.attachment.contentType,
        widget.attachment.filename,
      );

  bool get _isText => isSafeTextPreviewMime(
        widget.attachment.contentType,
        widget.attachment.filename,
      );

  @override
  void initState() {
    super.initState();
    if (_isImage || _isText) {
      _loadBytes(preview: true);
    }
  }

  Future<void> _loadBytes({required bool preview}) async {
    final api = widget.apiClient;
    if (api == null) return;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final data = await api.downloadAttachmentBytes(
        widget.attachment.id,
        preview: preview,
        download: !preview,
      );
      if (mounted) {
        setState(() {
          _bytes = data;
          _loading = false;
        });
      }
    } catch (err) {
      if (mounted) {
        setState(() {
          _error = err.toString();
          _loading = false;
        });
      }
    }
  }

  Future<void> _downloadAndOpen() async {
    final api = widget.apiClient;
    if (api == null) return;
    setState(() {
      _opening = true;
      _error = null;
    });
    try {
      final data = _bytes ??
          await api.downloadAttachmentBytes(
            widget.attachment.id,
            download: true,
          );
      final tempDir = await getTemporaryDirectory();
      final safeName = widget.attachment.filename
          .replaceAll(RegExp(r'[/\\:*?"<>|]'), '_')
          .trim();
      final file = File(
        p.join(
          tempDir.path,
          safeName.isNotEmpty ? safeName : 'attachment_${widget.attachment.id}',
        ),
      );
      await file.writeAsBytes(data, flush: true);
      await OpenFilex.open(file.path);
    } catch (err) {
      if (mounted) {
        setState(() => _error = err.toString());
      }
    } finally {
      if (mounted) setState(() => _opening = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final att = widget.attachment;

    return Dialog(
      insetPadding: const EdgeInsets.all(24),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 780, maxHeight: 620),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            // Header
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 12, 10, 12),
              child: Row(
                children: [
                  Icon(Icons.attach_file_rounded, size: 18, color: c.muted),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          att.filename,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 14,
                            fontWeight: FontWeight.w600,
                            color: c.foreground,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Row(
                          children: [
                            Text(
                              '${formatAttachmentBytes(att.sizeBytes)} · ${att.contentType}',
                              style: BryfoTypography.metaCaption(c),
                            ),
                            if (att.storedRemotely == true) ...[
                              const SizedBox(width: 8),
                              BryfoTagPill(label: s.attachmentRemoteHint),
                            ],
                          ],
                        ),
                      ],
                    ),
                  ),
                  BryfoButton(
                    onPressed: _opening ? null : _downloadAndOpen,
                    loading: _opening,
                    icon: Icons.download_rounded,
                    label: s.attachmentDownload,
                    compact: true,
                    variant: BryfoButtonVariant.secondary,
                  ),
                  const SizedBox(width: 6),
                  IconButton(
                    tooltip: s.close,
                    icon: const Icon(Icons.close_rounded, size: 18),
                    onPressed: () => Navigator.pop(context),
                  ),
                ],
              ),
            ),
            Divider(color: c.separator, height: 1),

            // Body
            Expanded(
              child: _buildBody(context, s),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildBody(BuildContext context, AppStrings s) {
    final c = context.bryfo;
    if (_loading) {
      return const Center(child: CircularProgressIndicator());
    }
    if (_error != null) {
      return Padding(
        padding: const EdgeInsets.all(20),
        child: BryfoErrorBanner(
          message: _error!,
          onRetry: () => _loadBytes(preview: _isImage || _isText),
          retryLabel: s.retry,
        ),
      );
    }
    if (_isImage && _bytes != null) {
      return ColoredBox(
        color: c.surfaceSecondary,
        child: InteractiveViewer(
          minScale: 0.5,
          maxScale: 4.0,
          child: Center(
            child: Image.memory(_bytes!, fit: BoxFit.contain),
          ),
        ),
      );
    }
    if (_isText && _bytes != null) {
      final decoded = utf8.decode(
        _bytes!.length > 512 * 1024 ? _bytes!.sublist(0, 512 * 1024) : _bytes!,
        allowMalformed: true,
      );
      return SingleChildScrollView(
        padding: const EdgeInsets.all(16),
        child: SelectableText(
          decoded,
          style: BryfoTypography.monoMeta(
            c,
            fontSize: 12,
            fontWeight: FontWeight.w400,
          ),
        ),
      );
    }
    return BryfoEmptyState(
      icon: Icons.insert_drive_file_outlined,
      title: widget.attachment.filename,
      subtitle: s.isZh
          ? '此文件类型不支持内联预览，请下载并使用系统应用打开。'
          : 'Inline preview is not available for this file type. Download to open natively.',
      action: BryfoButton(
        onPressed: _opening ? null : _downloadAndOpen,
        loading: _opening,
        icon: Icons.open_in_new_rounded,
        label: s.attachmentDownload,
        variant: BryfoButtonVariant.primary,
      ),
    );
  }
}
