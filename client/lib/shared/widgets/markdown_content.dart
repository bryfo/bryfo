import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_markdown_plus/flutter_markdown_plus.dart';
// Transitive dependency re-exposed by flutter_markdown_plus's builder API.
// ignore: depend_on_referenced_packages
import 'package:markdown/markdown.dart' as md;
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';

/// Returns true only for safe navigable schemes allowed in rendered Markdown.
bool isSafeMarkdownHref(String? href) {
  if (href == null) return false;
  final trimmed = href.trim();
  if (trimmed.isEmpty) return false;
  if (trimmed.startsWith('#') ||
      (trimmed.startsWith('/') && !trimmed.startsWith('//'))) {
    return true;
  }
  return RegExp(r'^(?:https?:|mailto:|tel:)', caseSensitive: false)
      .hasMatch(trimmed);
}

/// Unified Markdown renderer for AI summaries and streaming chat responses.
///
/// Mirrors `web/src/components/ui/MarkdownContent.tsx` with skin-matched
/// typography, selectable prose, safe link filtering, and copyable code blocks.
class MarkdownContent extends StatelessWidget {
  const MarkdownContent({
    super.key,
    required this.content,
    this.compact = false,
    this.selectable = true,
    this.onTapLink,
    this.strings,
  });

  final String content;
  final bool compact;
  final bool selectable;
  final void Function(String url)? onTapLink;
  final AppStrings? strings;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = strings ?? AppStrings.maybeOf(context);
    final baseTheme = Theme.of(context);
    final bodySize = compact ? 12.5 : 13.5;

    final styleSheet = MarkdownStyleSheet.fromMaterialUiTheme(baseTheme).copyWith(
      p: TextStyle(fontSize: bodySize, height: 1.55, color: c.foreground),
      h1: TextStyle(
        fontSize: compact ? 16 : 18,
        height: 1.35,
        fontWeight: FontWeight.w700,
        color: c.foreground,
      ),
      h2: TextStyle(
        fontSize: compact ? 14.5 : 16,
        height: 1.35,
        fontWeight: FontWeight.w600,
        color: c.foreground,
      ),
      h3: TextStyle(
        fontSize: compact ? 13.5 : 14.5,
        height: 1.35,
        fontWeight: FontWeight.w600,
        color: c.foreground,
      ),
      strong: TextStyle(fontWeight: FontWeight.w600, color: c.foreground),
      em: TextStyle(fontStyle: FontStyle.italic, color: c.foreground),
      a: TextStyle(
        color: c.accentSoftForeground,
        decoration: TextDecoration.underline,
        decorationColor: c.accentSoftForeground.withValues(alpha: 0.45),
      ),
      listBullet: TextStyle(fontSize: bodySize, color: c.muted),
      code: BryfoTypography.monoMeta(
        c,
        fontSize: compact ? 11.5 : 12.0,
        fontWeight: FontWeight.w500,
        color: c.foreground,
      ).copyWith(backgroundColor: c.surfaceSecondary),
      codeblockPadding: EdgeInsets.zero,
      codeblockDecoration: const BoxDecoration(),
      blockquote: TextStyle(
        fontSize: bodySize,
        height: 1.5,
        color: c.muted,
      ),
      blockquotePadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
      blockquoteDecoration: BoxDecoration(
        color: c.surfaceSecondary,
        border: Border(
          left: BorderSide(color: c.accent, width: 3),
        ),
      ),
      horizontalRuleDecoration: BoxDecoration(
        border: Border(top: BorderSide(color: c.separator, width: 1)),
      ),
      tableHead: TextStyle(
        fontSize: 12,
        fontWeight: FontWeight.w600,
        color: c.foreground,
      ),
      tableBody: TextStyle(fontSize: 12, color: c.foreground),
      tableBorder: TableBorder.all(color: c.border, width: 1),
      tableCellsPadding:
          const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
      blockSpacing: compact ? 8 : 10,
    );

    return MarkdownBody(
      data: content,
      selectable: selectable,
      softLineBreak: true,
      extensionSet: md.ExtensionSet.gitHubFlavored,
      styleSheet: styleSheet,
      builders: <String, MarkdownElementBuilder>{
        'pre': _BryfoCodeBlockBuilder(colors: c, strings: s),
      },
      onTapLink: (_, href, _) {
        if (href == null || !isSafeMarkdownHref(href)) return;
        onTapLink?.call(href.trim());
      },
    );
  }
}

class _BryfoCodeBlockBuilder extends MarkdownElementBuilder {
  _BryfoCodeBlockBuilder({required this.colors, required this.strings});

  final BryfoColors colors;
  final AppStrings strings;

  @override
  bool isBlockElement() => true;

  @override
  Widget? visitElementAfterWithContext(
    BuildContext context,
    md.Element element,
    TextStyle? preferredStyle,
    TextStyle? parentStyle,
  ) {
    String language = '';
    final children = element.children;
    if (children != null) {
      for (final child in children) {
        if (child is md.Element && child.tag == 'code') {
          final cls = child.attributes['class'] ?? '';
          final match = RegExp(r'language-([\w+-]+)').firstMatch(cls);
          if (match != null) {
            language = match.group(1)!;
            break;
          }
        }
      }
    }
    final rawCode = element.textContent.replaceFirst(RegExp(r'\n$'), '');
    return _CopyableCodeBlock(
      code: rawCode,
      language: language,
      colors: colors,
      strings: strings,
    );
  }
}

class _CopyableCodeBlock extends StatefulWidget {
  const _CopyableCodeBlock({
    required this.code,
    required this.language,
    required this.colors,
    required this.strings,
  });

  final String code;
  final String language;
  final BryfoColors colors;
  final AppStrings strings;

  @override
  State<_CopyableCodeBlock> createState() => _CopyableCodeBlockState();
}

class _CopyableCodeBlockState extends State<_CopyableCodeBlock> {
  bool _copied = false;
  Timer? _timer;

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _copy() async {
    await Clipboard.setData(ClipboardData(text: widget.code));
    if (!mounted) return;
    setState(() => _copied = true);
    _timer?.cancel();
    _timer = Timer(const Duration(milliseconds: 1800), () {
      if (mounted) setState(() => _copied = false);
    });
  }

  @override
  Widget build(BuildContext context) {
    final c = widget.colors;
    final s = widget.strings;
    final radius = BorderRadius.circular(c.radius);

    return Container(
      margin: const EdgeInsets.symmetric(vertical: 6),
      clipBehavior: Clip.antiAlias,
      decoration: BoxDecoration(
        color: c.surfaceSecondary,
        borderRadius: radius,
        border: Border.all(
          color: c.borderWidth > 1.0 ? c.border.withValues(alpha: 0.4) : c.border,
          width: 1.0,
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
            decoration: BoxDecoration(
              color: c.defaultFill.withValues(alpha: 0.55),
              border: Border(bottom: BorderSide(color: c.separator, width: 1)),
            ),
            child: Row(
              children: [
                Text(
                  widget.language.isEmpty ? 'CODE' : widget.language.toUpperCase(),
                  style: BryfoTypography.monoMeta(
                    c,
                    fontSize: 11,
                    fontWeight: FontWeight.w500,
                    color: c.muted,
                  ),
                ),
                const Spacer(),
                Tooltip(
                  message: _copied ? s.copied : s.copyCode,
                  child: InkWell(
                    onTap: _copy,
                    borderRadius: BorderRadius.circular(4),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 6,
                        vertical: 2,
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(
                            _copied ? Icons.check_rounded : Icons.copy_rounded,
                            size: 13,
                            color: _copied ? c.successSoftForeground : c.muted,
                          ),
                          const SizedBox(width: 4),
                          Text(
                            _copied ? s.copied : s.copy,
                            style: TextStyle(
                              fontSize: 11,
                              fontWeight: FontWeight.w500,
                              color:
                                  _copied ? c.successSoftForeground : c.muted,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ],
            ),
          ),
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            padding: const EdgeInsets.all(12),
            child: SelectableText(
              widget.code,
              style: BryfoTypography.monoMeta(
                c,
                fontSize: 12,
                fontWeight: FontWeight.w400,
                color: c.foreground,
              ).copyWith(height: 1.5),
            ),
          ),
        ],
      ),
    );
  }
}
