import 'dart:convert';
import 'dart:math' as math;

import 'package:flutter_widget_from_html_core/flutter_widget_from_html_core.dart';
import 'package:html/dom.dart' as dom;
import 'package:html/parser.dart' as html_parser;
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// Supported inline formatting flags for [RichMailEditorController].
enum RichInlineFormat { bold, italic, underline, code }

/// Supported block-level formatting modes for a line in [RichMailEditorController].
enum RichBlockType { paragraph, bullet, blockquote, codeBlock }

/// Immutable inline formatting span stored over UTF-16 offsets of the plain text.
@immutable
class RichFormatSpan {
  const RichFormatSpan({
    required this.start,
    required this.end,
    this.bold = false,
    this.italic = false,
    this.underline = false,
    this.code = false,
    this.linkUrl,
  });

  final int start;
  final int end;
  final bool bold;
  final bool italic;
  final bool underline;
  final bool code;
  final String? linkUrl;

  bool get isEmpty => !bold && !italic && !underline && !code && linkUrl == null;

  bool hasFormat(RichInlineFormat format) => switch (format) {
        RichInlineFormat.bold => bold,
        RichInlineFormat.italic => italic,
        RichInlineFormat.underline => underline,
        RichInlineFormat.code => code,
      };

  RichFormatSpan withFormat(RichInlineFormat format, bool value) =>
      switch (format) {
        RichInlineFormat.bold => copyWith(bold: value),
        RichInlineFormat.italic => copyWith(italic: value),
        RichInlineFormat.underline => copyWith(underline: value),
        RichInlineFormat.code => copyWith(code: value),
      };

  RichFormatSpan copyWith({
    int? start,
    int? end,
    bool? bold,
    bool? italic,
    bool? underline,
    bool? code,
    String? linkUrl,
    bool clearLink = false,
  }) =>
      RichFormatSpan(
        start: start ?? this.start,
        end: end ?? this.end,
        bold: bold ?? this.bold,
        italic: italic ?? this.italic,
        underline: underline ?? this.underline,
        code: code ?? this.code,
        linkUrl: clearLink ? null : (linkUrl ?? this.linkUrl),
      );

  bool sameStyleAs(RichFormatSpan other) =>
      bold == other.bold &&
      italic == other.italic &&
      underline == other.underline &&
      code == other.code &&
      linkUrl == other.linkUrl;
}

/// Validates and normalizes link URLs before inserting or serializing HTML.
String? sanitizeRichLinkUrl(String? raw) {
  if (raw == null) return null;
  final trimmed = raw.trim();
  if (trimmed.isEmpty) return null;
  final uri = Uri.tryParse(trimmed);
  if (uri == null) return null;
  if (!uri.hasScheme) {
    final withHttps = Uri.tryParse('https://$trimmed');
    if (withHttps != null && withHttps.host.isNotEmpty) {
      return withHttps.toString();
    }
    return null;
  }
  final scheme = uri.scheme.toLowerCase();
  if (scheme == 'http' ||
      scheme == 'https' ||
      scheme == 'mailto' ||
      scheme == 'tel') {
    return trimmed;
  }
  return null;
}

/// Escapes text safely for HTML element bodies and attributes.
String _escapeHtml(String input) => const HtmlEscape().convert(input);

/// Escapes attribute values safely.
String _escapeAttr(String input) =>
    const HtmlEscape(HtmlEscapeMode.attribute).convert(input);

/// Backing [TextEditingController] that keeps inline/block styles visually
/// rendered in the native Flutter text field with zero third-party editor bugs.
class _RichMailTextController extends TextEditingController {
  _RichMailTextController(this.owner);

  final RichMailEditorController owner;

  @override
  TextSpan buildTextSpan({
    required BuildContext context,
    TextStyle? style,
    required bool withComposing,
  }) {
    final baseStyle = style ?? DefaultTextStyle.of(context).style;
    final c = context.bryfo;
    final content = value.text;
    if (content.isEmpty) {
      return TextSpan(style: baseStyle, text: '');
    }

    final lines = content.split('\n');
    final children = <InlineSpan>[];
    var offset = 0;

    for (var i = 0; i < lines.length; i++) {
      final line = lines[i];
      final lineStart = offset;
      final lineEnd = offset + line.length;
      final blockType = owner.blockTypeForLine(i);

      final lineBase = switch (blockType) {
        RichBlockType.blockquote => baseStyle.copyWith(
            color: c.muted,
            fontStyle: FontStyle.italic,
          ),
        RichBlockType.codeBlock => baseStyle.copyWith(
            fontFamily: 'monospace',
            fontFamilyFallback: BryfoTypography.monoFontFallback,
            backgroundColor: c.surfaceSecondary,
            fontSize: (baseStyle.fontSize ?? 13.5) - 0.5,
          ),
        RichBlockType.bullet || RichBlockType.paragraph => baseStyle,
      };

      if (line.isNotEmpty) {
        children.addAll(
          _buildStyledLineSpans(
            content,
            lineStart,
            lineEnd,
            lineBase,
            c,
          ),
        );
      }
      if (i < lines.length - 1) {
        children.add(TextSpan(text: '\n', style: lineBase));
      }
      offset = lineEnd + 1;
    }

    return TextSpan(style: baseStyle, children: children);
  }

  List<InlineSpan> _buildStyledLineSpans(
    String fullText,
    int lineStart,
    int lineEnd,
    TextStyle lineBase,
    BryfoColors c,
  ) {
    final segments = owner._segmentsInRange(lineStart, lineEnd);
    final spans = <InlineSpan>[];
    for (final seg in segments) {
      final text = fullText.substring(seg.start, seg.end);
      if (text.isEmpty) continue;
      TextStyle s = lineBase;
      if (seg.bold) s = s.copyWith(fontWeight: FontWeight.w700);
      if (seg.italic) s = s.copyWith(fontStyle: FontStyle.italic);
      final decorations = <TextDecoration>[
        if (seg.underline || seg.linkUrl != null) TextDecoration.underline,
      ];
      if (decorations.isNotEmpty) {
        s = s.copyWith(decoration: TextDecoration.combine(decorations));
      }
      if (seg.code) {
        s = s.copyWith(
          fontFamily: 'monospace',
          fontFamilyFallback: BryfoTypography.monoFontFallback,
          backgroundColor: c.surfaceSecondary,
        );
      }
      if (seg.linkUrl != null) {
        s = s.copyWith(
          color: c.accentSoftForeground,
          decorationColor: c.accentSoftForeground.withValues(alpha: 0.55),
        );
      }
      spans.add(TextSpan(text: text, style: s));
    }
    return spans;
  }
}

/// Lightweight native Flutter rich mail editor controller supporting bold,
/// italic, underline, bullet lists, blockquotes, links, code blocks, clear
/// formatting, HTML preview toggle, and clean bidirectional HTML serialization.
class RichMailEditorController extends ChangeNotifier {
  RichMailEditorController({String? initialHtml}) {
    _textController = _RichMailTextController(this);
    _lastText = '';
    _textController.addListener(_onTextControllerChanged);
    if (initialHtml != null && initialHtml.isNotEmpty) {
      loadHtml(initialHtml);
    }
  }

  late final _RichMailTextController _textController;
  TextEditingController get textController => _textController;

  String _lastText = '';
  bool _suppressSync = false;
  List<RichFormatSpan> _spans = <RichFormatSpan>[];
  final Map<int, RichBlockType> _lineBlocks = <int, RichBlockType>{};

  bool _pendingBold = false;
  bool _pendingItalic = false;
  bool _pendingUnderline = false;
  bool _pendingCode = false;
  bool _htmlPreview = false;

  bool get htmlPreview => _htmlPreview;
  String get text => _textController.text;
  TextSelection get selection => _textController.selection;

  /// Active inline formats at the current caret or selection.
  Set<RichInlineFormat> get activeInlineFormats {
    final result = <RichInlineFormat>{};
    final sel = _textController.selection;
    if (!sel.isValid || sel.isCollapsed) {
      if (_pendingBold) result.add(RichInlineFormat.bold);
      if (_pendingItalic) result.add(RichInlineFormat.italic);
      if (_pendingUnderline) result.add(RichInlineFormat.underline);
      if (_pendingCode) result.add(RichInlineFormat.code);
      return result;
    }
    final start = math.min(sel.start, sel.end);
    final end = math.max(sel.start, sel.end);
    for (final format in RichInlineFormat.values) {
      if (_rangeHasFormat(start, end, format)) {
        result.add(format);
      }
    }
    return result;
  }

  /// Active block type on the line containing the selection anchor.
  RichBlockType get activeBlockType {
    final lineIdx = _lineIndexForOffset(
      _textController.selection.isValid
          ? math.max(0, _textController.selection.baseOffset)
          : _textController.text.length,
    );
    return blockTypeForLine(lineIdx);
  }

  RichBlockType blockTypeForLine(int lineIndex) =>
      _lineBlocks[lineIndex] ?? RichBlockType.paragraph;

  void _onTextControllerChanged() {
    if (_suppressSync) return;
    final nextText = _textController.text;
    if (nextText != _lastText) {
      _reconcileEdits(_lastText, nextText);
      _lastText = nextText;
    }
    notifyListeners();
  }

  void _reconcileEdits(String oldText, String newText) {
    // Compute minimal common prefix & suffix to shift spans and line blocks.
    var prefix = 0;
    final minLen = math.min(oldText.length, newText.length);
    while (prefix < minLen &&
        oldText.codeUnitAt(prefix) == newText.codeUnitAt(prefix)) {
      prefix++;
    }
    var oldSuffix = oldText.length;
    var newSuffix = newText.length;
    while (oldSuffix > prefix &&
        newSuffix > prefix &&
        oldText.codeUnitAt(oldSuffix - 1) ==
            newText.codeUnitAt(newSuffix - 1)) {
      oldSuffix--;
      newSuffix--;
    }

    final removedLen = oldSuffix - prefix;
    final insertedLen = newSuffix - prefix;
    final delta = insertedLen - removedLen;

    // Update inline spans.
    final nextSpans = <RichFormatSpan>[];
    for (final span in _spans) {
      var s = span.start;
      var e = span.end;
      if (e <= prefix) {
        nextSpans.add(span);
      } else if (s >= oldSuffix) {
        nextSpans.add(span.copyWith(start: s + delta, end: e + delta));
      } else {
        final newStart = s <= prefix ? s : prefix;
        final newEnd = e >= oldSuffix ? e + delta : prefix;
        if (newEnd > newStart) {
          nextSpans.add(span.copyWith(start: newStart, end: newEnd));
        }
      }
    }

    if (insertedLen > 0 &&
        (_pendingBold || _pendingItalic || _pendingUnderline || _pendingCode)) {
      nextSpans.add(
        RichFormatSpan(
          start: prefix,
          end: prefix + insertedLen,
          bold: _pendingBold,
          italic: _pendingItalic,
          underline: _pendingUnderline,
          code: _pendingCode,
        ),
      );
    }
    _spans = _normalizeSpans(nextSpans, newText.length);

    // Update line-based block types when newlines are inserted or removed.
    final oldNewlines = '\n'.allMatches(oldText.substring(prefix, oldSuffix)).length;
    final newNewlines = '\n'.allMatches(newText.substring(prefix, newSuffix)).length;
    final lineDelta = newNewlines - oldNewlines;
    if (lineDelta != 0) {
      final startLine = _lineIndexForOffset(prefix, text: oldText);
      final updated = <int, RichBlockType>{};
      final inherited = _lineBlocks[startLine] ?? RichBlockType.paragraph;
      for (final entry in _lineBlocks.entries) {
        if (entry.key <= startLine) {
          updated[entry.key] = entry.value;
        } else if (entry.key > startLine + oldNewlines) {
          final shifted = entry.key + lineDelta;
          if (shifted >= 0) updated[shifted] = entry.value;
        }
      }
      if (lineDelta > 0 && inherited != RichBlockType.paragraph) {
        for (var i = 1; i <= lineDelta; i++) {
          updated[startLine + i] = inherited;
        }
      }
      _lineBlocks
        ..clear()
        ..addAll(updated);
    }
  }

  int _lineIndexForOffset(int offset, {String? text}) {
    final src = text ?? _textController.text;
    final clamped = offset.clamp(0, src.length);
    var count = 0;
    for (var i = 0; i < clamped; i++) {
      if (src.codeUnitAt(i) == 0x0A) count++;
    }
    return count;
  }

  ({int startLine, int endLine}) _selectedLineRange() {
    final src = _textController.text;
    final sel = _textController.selection;
    if (!sel.isValid) {
      final lastLine = _lineIndexForOffset(src.length);
      return (startLine: lastLine, endLine: lastLine);
    }
    final start = math.min(sel.start, sel.end).clamp(0, src.length);
    final end = math.max(sel.start, sel.end).clamp(0, src.length);
    final startLine = _lineIndexForOffset(start);
    final endLine = _lineIndexForOffset(end > start && end > 0 && src.codeUnitAt(end - 1) == 0x0A ? end - 1 : end);
    return (startLine: startLine, endLine: endLine);
  }

  bool _rangeHasFormat(int start, int end, RichInlineFormat format) {
    if (start >= end) return false;
    final segs = _segmentsInRange(start, end);
    return segs.isNotEmpty && segs.every((s) => s.hasFormat(format));
  }

  /// Splits `[rangeStart, rangeEnd)` into contiguous style-uniform segments.
  List<RichFormatSpan> _segmentsInRange(int rangeStart, int rangeEnd) {
    if (rangeStart >= rangeEnd) return const [];
    final points = <int>{rangeStart, rangeEnd};
    for (final span in _spans) {
      if (span.end <= rangeStart || span.start >= rangeEnd) continue;
      points.add(math.max(rangeStart, span.start));
      points.add(math.min(rangeEnd, span.end));
    }
    final sorted = points.toList()..sort();
    final out = <RichFormatSpan>[];
    for (var i = 0; i < sorted.length - 1; i++) {
      final segStart = sorted[i];
      final segEnd = sorted[i + 1];
      if (segStart >= segEnd) continue;
      var bold = false;
      var italic = false;
      var underline = false;
      var code = false;
      String? linkUrl;
      for (final span in _spans) {
        if (span.start <= segStart && span.end >= segEnd) {
          bold = bold || span.bold;
          italic = italic || span.italic;
          underline = underline || span.underline;
          code = code || span.code;
          linkUrl ??= span.linkUrl;
        }
      }
      out.add(
        RichFormatSpan(
          start: segStart,
          end: segEnd,
          bold: bold,
          italic: italic,
          underline: underline,
          code: code,
          linkUrl: linkUrl,
        ),
      );
    }
    return out;
  }

  List<RichFormatSpan> _normalizeSpans(
    List<RichFormatSpan> input,
    int maxLength,
  ) {
    final cleaned = input
        .where((s) => !s.isEmpty && s.end > 0 && s.start < maxLength)
        .map(
          (s) => s.copyWith(
            start: s.start.clamp(0, maxLength),
            end: s.end.clamp(0, maxLength),
          ),
        )
        .where((s) => s.end > s.start)
        .toList();
    if (cleaned.isEmpty) return <RichFormatSpan>[];

    // Flatten overlapping spans cleanly via boundary sweep.
    final points = <int>{};
    for (final s in cleaned) {
      points.add(s.start);
      points.add(s.end);
    }
    final sorted = points.toList()..sort();
    final merged = <RichFormatSpan>[];
    for (var i = 0; i < sorted.length - 1; i++) {
      final a = sorted[i];
      final b = sorted[i + 1];
      if (a >= b) continue;
      var bold = false;
      var italic = false;
      var underline = false;
      var code = false;
      String? linkUrl;
      for (final s in cleaned) {
        if (s.start <= a && s.end >= b) {
          bold = bold || s.bold;
          italic = italic || s.italic;
          underline = underline || s.underline;
          code = code || s.code;
          linkUrl ??= s.linkUrl;
        }
      }
      final next = RichFormatSpan(
        start: a,
        end: b,
        bold: bold,
        italic: italic,
        underline: underline,
        code: code,
        linkUrl: linkUrl,
      );
      if (next.isEmpty) continue;
      if (merged.isNotEmpty &&
          merged.last.end == next.start &&
          merged.last.sameStyleAs(next)) {
        merged[merged.length - 1] = merged.last.copyWith(end: next.end);
      } else {
        merged.add(next);
      }
    }
    return merged;
  }

  void _applyInlineFormat(
    int start,
    int end,
    RichInlineFormat format,
    bool value,
  ) {
    final next = <RichFormatSpan>[];
    final clampedStart = start.clamp(0, _textController.text.length);
    final clampedEnd = end.clamp(0, _textController.text.length);
    if (clampedStart >= clampedEnd) return;

    final existingSegs = _segmentsInRange(clampedStart, clampedEnd);
    for (final span in _spans) {
      if (span.end <= clampedStart || span.start >= clampedEnd) {
        next.add(span);
      } else {
        if (span.start < clampedStart) {
          next.add(span.copyWith(end: clampedStart));
        }
        if (span.end > clampedEnd) {
          next.add(span.copyWith(start: clampedEnd));
        }
      }
    }
    for (final seg in existingSegs) {
      final updated = seg.withFormat(format, value);
      if (!updated.isEmpty) next.add(updated);
    }
    _spans = _normalizeSpans(next, _textController.text.length);
    notifyListeners();
  }

  /// Toggles bold styling on the selection or pending typing state.
  void toggleBold() => _toggleInline(RichInlineFormat.bold);

  /// Toggles italic styling on the selection or pending typing state.
  void toggleItalic() => _toggleInline(RichInlineFormat.italic);

  /// Toggles underline styling on the selection or pending typing state.
  void toggleUnderline() => _toggleInline(RichInlineFormat.underline);

  void _toggleInline(RichInlineFormat format) {
    final sel = _textController.selection;
    if (!sel.isValid || sel.isCollapsed) {
      switch (format) {
        case RichInlineFormat.bold:
          _pendingBold = !_pendingBold;
        case RichInlineFormat.italic:
          _pendingItalic = !_pendingItalic;
        case RichInlineFormat.underline:
          _pendingUnderline = !_pendingUnderline;
        case RichInlineFormat.code:
          _pendingCode = !_pendingCode;
      }
      notifyListeners();
      return;
    }
    final start = math.min(sel.start, sel.end);
    final end = math.max(sel.start, sel.end);
    final enable = !_rangeHasFormat(start, end, format);
    _applyInlineFormat(start, end, format, enable);
  }

  /// Applies inline formatting explicitly over `[start, end)` (useful for tests/assist).
  void applyFormatRange(
    int start,
    int end,
    RichInlineFormat format, {
    bool enabled = true,
  }) =>
      _applyInlineFormat(start, end, format, enabled);

  /// Toggles bullet list formatting on the selected line(s).
  void toggleBulletList() => _toggleBlockType(RichBlockType.bullet);

  /// Toggles blockquote formatting on the selected line(s).
  void toggleBlockquote() => _toggleBlockType(RichBlockType.blockquote);

  /// Toggles code block formatting on the selected line(s).
  void toggleCodeBlock() => _toggleBlockType(RichBlockType.codeBlock);

  void _toggleBlockType(RichBlockType type) {
    final range = _selectedLineRange();
    var allMatch = true;
    for (var line = range.startLine; line <= range.endLine; line++) {
      if (blockTypeForLine(line) != type) {
        allMatch = false;
        break;
      }
    }
    for (var line = range.startLine; line <= range.endLine; line++) {
      if (allMatch) {
        _lineBlocks.remove(line);
      } else {
        _lineBlocks[line] = type;
      }
    }
    notifyListeners();
  }

  /// Sets block formatting on a single 0-indexed line.
  void setLineBlockType(int lineIndex, RichBlockType type) {
    if (lineIndex < 0) return;
    if (type == RichBlockType.paragraph) {
      _lineBlocks.remove(lineIndex);
    } else {
      _lineBlocks[lineIndex] = type;
    }
    notifyListeners();
  }

  /// Inserts or applies a sanitized hyperlink to the active selection.
  ///
  /// Returns `false` if [rawUrl] uses a disallowed or invalid URL scheme.
  bool insertLink(String rawUrl, {String? label}) {
    final safeUrl = sanitizeRichLinkUrl(rawUrl);
    if (safeUrl == null) return false;

    final currentText = _textController.text;
    final sel = _textController.selection;
    final hasSelection = sel.isValid && !sel.isCollapsed;

    if (hasSelection) {
      final start = math.min(sel.start, sel.end).clamp(0, currentText.length);
      final end = math.max(sel.start, sel.end).clamp(0, currentText.length);
      _applyLinkRange(start, end, safeUrl);
      return true;
    }

    final insertText =
        (label != null && label.trim().isNotEmpty) ? label.trim() : safeUrl;
    final insertAt = sel.isValid
        ? sel.baseOffset.clamp(0, currentText.length)
        : currentText.length;

    _suppressSync = true;
    final nextText = currentText.replaceRange(insertAt, insertAt, insertText);
    _textController.value = TextEditingValue(
      text: nextText,
      selection: TextSelection.collapsed(offset: insertAt + insertText.length),
    );
    _suppressSync = false;

    _reconcileEdits(_lastText, nextText);
    _lastText = nextText;
    _applyLinkRange(insertAt, insertAt + insertText.length, safeUrl);
    return true;
  }

  void _applyLinkRange(int start, int end, String safeUrl) {
    final next = <RichFormatSpan>[];
    final segs = _segmentsInRange(start, end);
    for (final span in _spans) {
      if (span.end <= start || span.start >= end) {
        next.add(span);
      } else {
        if (span.start < start) next.add(span.copyWith(end: start));
        if (span.end > end) next.add(span.copyWith(start: end));
      }
    }
    for (final seg in segs) {
      next.add(seg.copyWith(linkUrl: safeUrl));
    }
    _spans = _normalizeSpans(next, _textController.text.length);
    notifyListeners();
  }

  /// Clears inline formatting on the selection (or everything if empty) and
  /// resets block formatting on the active line(s).
  void clearFormatting() {
    _pendingBold = false;
    _pendingItalic = false;
    _pendingUnderline = false;
    _pendingCode = false;

    final sel = _textController.selection;
    if (sel.isValid && !sel.isCollapsed) {
      final start = math.min(sel.start, sel.end);
      final end = math.max(sel.start, sel.end);
      final next = <RichFormatSpan>[];
      for (final span in _spans) {
        if (span.end <= start || span.start >= end) {
          next.add(span);
        } else {
          if (span.start < start) next.add(span.copyWith(end: start));
          if (span.end > end) next.add(span.copyWith(start: end));
        }
      }
      _spans = _normalizeSpans(next, _textController.text.length);
    } else {
      _spans = <RichFormatSpan>[];
    }

    final range = _selectedLineRange();
    for (var line = range.startLine; line <= range.endLine; line++) {
      _lineBlocks.remove(line);
    }
    notifyListeners();
  }

  /// Toggles between the native rich composer and sanitized HTML preview.
  void toggleHtmlPreview() {
    _htmlPreview = !_htmlPreview;
    notifyListeners();
  }

  void setHtmlPreview(bool enabled) {
    if (_htmlPreview == enabled) return;
    _htmlPreview = enabled;
    notifyListeners();
  }

  /// Clears all text, spans, and block metadata.
  void clear() {
    _suppressSync = true;
    _textController.clear();
    _suppressSync = false;
    _lastText = '';
    _spans = <RichFormatSpan>[];
    _lineBlocks.clear();
    _pendingBold = false;
    _pendingItalic = false;
    _pendingUnderline = false;
    _pendingCode = false;
    notifyListeners();
  }

  /// Loads clean HTML into the editor, replacing existing content.
  void loadHtml(String html) {
    final parsed = _parseHtmlToDoc(html);
    _suppressSync = true;
    _textController.value = TextEditingValue(
      text: parsed.text,
      selection: TextSelection.collapsed(offset: parsed.text.length),
    );
    _suppressSync = false;
    _lastText = parsed.text;
    _spans = _normalizeSpans(parsed.spans, parsed.text.length);
    _lineBlocks
      ..clear()
      ..addAll(parsed.blocks);
    _pendingBold = false;
    _pendingItalic = false;
    _pendingUnderline = false;
    _pendingCode = false;
    notifyListeners();
  }

  /// Appends parsed HTML on a new line below existing content (e.g. templates/signatures).
  void appendHtml(String html) {
    final trimmed = html.trim();
    if (trimmed.isEmpty) return;
    if (_textController.text.trim().isEmpty) {
      loadHtml(trimmed);
      return;
    }
    final parsed = _parseHtmlToDoc(trimmed);
    if (parsed.text.isEmpty) return;

    final separator = _textController.text.endsWith('\n') ? '\n' : '\n\n';
    final baseOffset = _textController.text.length + separator.length;
    final baseLine = _lineIndexForOffset(_textController.text.length) +
        '\n'.allMatches(separator).length;
    final combined = '${_textController.text}$separator${parsed.text}';

    _suppressSync = true;
    _textController.value = TextEditingValue(
      text: combined,
      selection: TextSelection.collapsed(offset: combined.length),
    );
    _suppressSync = false;
    _lastText = combined;

    final shiftedSpans = parsed.spans
        .map((s) => s.copyWith(start: s.start + baseOffset, end: s.end + baseOffset))
        .toList();
    _spans = _normalizeSpans([..._spans, ...shiftedSpans], combined.length);
    for (final entry in parsed.blocks.entries) {
      _lineBlocks[entry.key + baseLine] = entry.value;
    }
    notifyListeners();
  }

  /// Replaces or inserts plain text at the current cursor/end.
  void insertPlainText(String value) {
    final currentText = _textController.text;
    final sel = _textController.selection;
    final start = sel.isValid ? math.min(sel.start, sel.end) : currentText.length;
    final end = sel.isValid ? math.max(sel.start, sel.end) : currentText.length;
    final nextText = currentText.replaceRange(start, end, value);
    _suppressSync = true;
    _textController.value = TextEditingValue(
      text: nextText,
      selection: TextSelection.collapsed(offset: start + value.length),
    );
    _suppressSync = false;
    _reconcileEdits(_lastText, nextText);
    _lastText = nextText;
    notifyListeners();
  }

  /// Returns plain text representation suitable for `body_text`.
  String toPlainText() {
    final content = _textController.text;
    if (content.isEmpty) return '';
    final lines = content.split('\n');
    final out = <String>[];
    for (var i = 0; i < lines.length; i++) {
      final line = lines[i];
      switch (blockTypeForLine(i)) {
        case RichBlockType.bullet:
          out.add('• $line');
        case RichBlockType.blockquote:
          out.add('> $line');
        case RichBlockType.codeBlock:
        case RichBlockType.paragraph:
          out.add(line);
      }
    }
    return out.join('\n').trimRight();
  }

  /// Serializes editor state into clean, escaped semantic HTML for `body_html`.
  String toCleanHtml() {
    final content = _textController.text;
    if (content.trim().isEmpty) return '';

    final lines = content.split('\n');
    final html = StringBuffer();
    var offset = 0;
    var i = 0;

    while (i < lines.length) {
      final blockType = blockTypeForLine(i);
      if (blockType == RichBlockType.bullet) {
        html.write('<ul>');
        while (i < lines.length && blockTypeForLine(i) == RichBlockType.bullet) {
          final line = lines[i];
          html.write('<li>');
          html.write(_renderLineHtml(content, offset, offset + line.length));
          html.write('</li>');
          offset += line.length + 1;
          i++;
        }
        html.write('</ul>');
      } else if (blockType == RichBlockType.blockquote) {
        html.write('<blockquote>');
        final bqLines = <String>[];
        while (
            i < lines.length && blockTypeForLine(i) == RichBlockType.blockquote) {
          final line = lines[i];
          bqLines.add(_renderLineHtml(content, offset, offset + line.length));
          offset += line.length + 1;
          i++;
        }
        html.write(bqLines.join('<br>'));
        html.write('</blockquote>');
      } else if (blockType == RichBlockType.codeBlock) {
        html.write('<pre><code>');
        final codeLines = <String>[];
        while (
            i < lines.length && blockTypeForLine(i) == RichBlockType.codeBlock) {
          final line = lines[i];
          codeLines.add(_escapeHtml(line));
          offset += line.length + 1;
          i++;
        }
        html.write(codeLines.join('\n'));
        html.write('</code></pre>');
      } else {
        final line = lines[i];
        if (line.isEmpty) {
          html.write('<p><br></p>');
        } else {
          html.write('<p>');
          html.write(_renderLineHtml(content, offset, offset + line.length));
          html.write('</p>');
        }
        offset += line.length + 1;
        i++;
      }
    }

    return html.toString();
  }

  String _renderLineHtml(String fullText, int start, int end) {
    if (start >= end) return '';
    final segments = _segmentsInRange(start, end);
    final buf = StringBuffer();
    for (final seg in segments) {
      var chunk = _escapeHtml(fullText.substring(seg.start, seg.end));
      if (seg.code) chunk = '<code>$chunk</code>';
      if (seg.underline) chunk = '<u>$chunk</u>';
      if (seg.italic) chunk = '<em>$chunk</em>';
      if (seg.bold) chunk = '<strong>$chunk</strong>';
      final safeHref = sanitizeRichLinkUrl(seg.linkUrl);
      if (safeHref != null) {
        chunk =
            '<a href="${_escapeAttr(safeHref)}" rel="noopener noreferrer">$chunk</a>';
      }
      buf.write(chunk);
    }
    return buf.toString();
  }

  _ParsedRichDoc _parseHtmlToDoc(String rawHtml) {
    final fragment = html_parser.parseFragment(rawHtml);
    final textBuf = StringBuffer();
    final spans = <RichFormatSpan>[];
    final blocks = <int, RichBlockType>{};
    var currentLine = 0;

    void ensureLineBreak() {
      if (textBuf.isNotEmpty && !textBuf.toString().endsWith('\n')) {
        textBuf.write('\n');
        currentLine++;
      }
    }

    void writeText(
      String value, {
      required bool bold,
      required bool italic,
      required bool underline,
      required bool code,
      required String? linkUrl,
      required RichBlockType blockType,
    }) {
      if (value.isEmpty) return;
      final normalized = value.replaceAll('\r\n', '\n').replaceAll('\r', '\n');
      final parts = normalized.split('\n');
      for (var i = 0; i < parts.length; i++) {
        final part = parts[i];
        if (part.isNotEmpty) {
          final start = textBuf.length;
          textBuf.write(part);
          final end = textBuf.length;
          if (blockType != RichBlockType.paragraph) {
            blocks[currentLine] = blockType;
          }
          if (bold || italic || underline || code || linkUrl != null) {
            spans.add(
              RichFormatSpan(
                start: start,
                end: end,
                bold: bold,
                italic: italic,
                underline: underline,
                code: code,
                linkUrl: linkUrl,
              ),
            );
          }
        }
        if (i < parts.length - 1) {
          textBuf.write('\n');
          currentLine++;
          if (blockType != RichBlockType.paragraph) {
            blocks[currentLine] = blockType;
          }
        }
      }
    }

    void walk(
      dom.Node node, {
      bool bold = false,
      bool italic = false,
      bool underline = false,
      bool code = false,
      String? linkUrl,
      RichBlockType blockType = RichBlockType.paragraph,
    }) {
      if (node is dom.Text) {
        final raw = node.text;
        final cleaned = blockType == RichBlockType.codeBlock
            ? raw
            : raw.replaceAll(RegExp(r'\s+'), ' ');
        if (cleaned == ' ' &&
            (textBuf.isEmpty || textBuf.toString().endsWith('\n'))) {
          return;
        }
        writeText(
          cleaned,
          bold: bold,
          italic: italic,
          underline: underline,
          code: code,
          linkUrl: linkUrl,
          blockType: blockType,
        );
        return;
      }
      if (node is! dom.Element) return;
      final tag = node.localName?.toLowerCase() ?? '';
      // Strictly strip dangerous / non-content tags.
      if (tag == 'script' ||
          tag == 'style' ||
          tag == 'iframe' ||
          tag == 'object' ||
          tag == 'embed' ||
          tag == 'head') {
        return;
      }
      if (tag == 'br') {
        textBuf.write('\n');
        currentLine++;
        if (blockType != RichBlockType.paragraph) {
          blocks[currentLine] = blockType;
        }
        return;
      }

      var nextBold = bold || tag == 'strong' || tag == 'b';
      var nextItalic = italic || tag == 'em' || tag == 'i';
      var nextUnderline = underline || tag == 'u';
      var nextCode = code || tag == 'code';
      String? nextLink = linkUrl;
      if (tag == 'a') {
        nextLink = sanitizeRichLinkUrl(node.attributes['href']);
      }

      final isPre = tag == 'pre';
      final isBlockquote = tag == 'blockquote';
      final isListItem = tag == 'li';
      final isParagraph = tag == 'p' ||
          tag == 'div' ||
          tag == 'h1' ||
          tag == 'h2' ||
          tag == 'h3' ||
          tag == 'h4';
      if (tag == 'h1' || tag == 'h2' || tag == 'h3' || tag == 'h4') {
        nextBold = true;
      }

      final childBlock = isPre
          ? RichBlockType.codeBlock
          : isBlockquote
              ? RichBlockType.blockquote
              : isListItem
                  ? RichBlockType.bullet
                  : blockType;

      if (isPre || isBlockquote || isListItem || isParagraph) {
        ensureLineBreak();
        if (childBlock != RichBlockType.paragraph) {
          blocks[currentLine] = childBlock;
        }
      }

      for (final child in node.nodes) {
        walk(
          child,
          bold: nextBold,
          italic: nextItalic,
          underline: nextUnderline,
          code: isPre ? false : nextCode,
          linkUrl: nextLink,
          blockType: childBlock,
        );
      }

      if (isPre || isBlockquote || isListItem || isParagraph) {
        if (textBuf.isNotEmpty && !textBuf.toString().endsWith('\n')) {
          textBuf.write('\n');
          currentLine++;
        }
      }
    }

    for (final node in fragment.nodes) {
      walk(node);
    }

    var finalText = textBuf.toString();
    while (finalText.endsWith('\n')) {
      finalText = finalText.substring(0, finalText.length - 1);
    }
    return _ParsedRichDoc(
      text: finalText,
      spans: spans,
      blocks: blocks,
    );
  }

  @override
  void dispose() {
    _textController.removeListener(_onTextControllerChanged);
    _textController.dispose();
    super.dispose();
  }
}

class _ParsedRichDoc {
  const _ParsedRichDoc({
    required this.text,
    required this.spans,
    required this.blocks,
  });

  final String text;
  final List<RichFormatSpan> spans;
  final Map<int, RichBlockType> blocks;
}

/// Lightweight, cross-platform native Flutter rich email editor.
///
/// Features a full-width bottom-bordered formatting toolbar obeying `DESIGN.md`
/// and clean bidirectional HTML serialization via [RichMailEditorController].
class RichMailEditor extends StatelessWidget {
  const RichMailEditor({
    super.key,
    required this.controller,
    this.placeholder,
    this.minHeight = 200,
    this.maxHeight,
    this.autofocus = false,
    this.focusNode,
    this.enabled = true,
    this.trailingToolbarWidgets = const <Widget>[],
    this.onChanged,
  });

  final RichMailEditorController controller;
  final String? placeholder;
  final double minHeight;
  final double? maxHeight;
  final bool autofocus;
  final FocusNode? focusNode;
  final bool enabled;
  final List<Widget> trailingToolbarWidgets;
  final ValueChanged<String>? onChanged;

  Future<void> _promptInsertLink(BuildContext context) async {
    final s = AppStrings.maybeOf(context);
    final urlCtrl = TextEditingController();
    final labelCtrl = TextEditingController();
    final sel = controller.selection;
    if (sel.isValid && !sel.isCollapsed) {
      final start = math.min(sel.start, sel.end);
      final end = math.max(sel.start, sel.end);
      labelCtrl.text = controller.text.substring(start, end);
    }
    String? error;

    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogCtx) {
        final c = dialogCtx.bryfo;
        return StatefulBuilder(
          builder: (ctx, setDialogState) => AlertDialog(
            backgroundColor: c.overlay,
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(c.cardRadius),
              side: BorderSide(color: c.border, width: c.borderWidth),
            ),
            title: Text(
              s.isZh ? '插入链接' : 'Insert link',
              style: TextStyle(
                fontSize: 15,
                fontWeight: FontWeight.w600,
                color: c.foreground,
              ),
            ),
            content: SizedBox(
              width: 360,
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  TextField(
                    controller: urlCtrl,
                    autofocus: true,
                    keyboardType: TextInputType.url,
                    style: TextStyle(fontSize: 13, color: c.foreground),
                    decoration: InputDecoration(
                      labelText: 'URL',
                      hintText: 'https://example.com',
                      errorText: error,
                      isDense: true,
                    ),
                    onSubmitted: (_) {
                      if (sanitizeRichLinkUrl(urlCtrl.text) == null) {
                        setDialogState(
                          () => error = s.isZh
                              ? '请输入有效的 http/https/mailto 链接'
                              : 'Enter a valid http, https, or mailto link',
                        );
                        return;
                      }
                      Navigator.of(dialogCtx).pop(true);
                    },
                  ),
                  const SizedBox(height: 12),
                  TextField(
                    controller: labelCtrl,
                    style: TextStyle(fontSize: 13, color: c.foreground),
                    decoration: InputDecoration(
                      labelText: s.isZh ? '显示文本（可选）' : 'Display text (optional)',
                      isDense: true,
                    ),
                  ),
                ],
              ),
            ),
            actions: [
              BryfoButton(
                onPressed: () => Navigator.of(dialogCtx).pop(false),
                label: s.cancel,
                variant: BryfoButtonVariant.ghost,
                compact: true,
              ),
              BryfoButton(
                onPressed: () {
                  if (sanitizeRichLinkUrl(urlCtrl.text) == null) {
                    setDialogState(
                      () => error = s.isZh
                          ? '请输入有效的 http/https/mailto 链接'
                          : 'Enter a valid http, https, or mailto link',
                    );
                    return;
                  }
                  Navigator.of(dialogCtx).pop(true);
                },
                label: s.insertLabelFallback(s),
                variant: BryfoButtonVariant.primary,
                compact: true,
              ),
            ],
          ),
        );
      },
    );

    if (confirmed == true) {
      controller.insertLink(urlCtrl.text, label: labelCtrl.text);
      onChanged?.call(controller.text);
    }
    urlCtrl.dispose();
    labelCtrl.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);

    return ListenableBuilder(
      listenable: controller,
      builder: (context, _) {
        final activeFormats = controller.activeInlineFormats;
        final activeBlock = controller.activeBlockType;
        final previewMode = controller.htmlPreview;

        return Container(
          decoration: BoxDecoration(
            color: c.surface,
            borderRadius: BorderRadius.circular(c.radius),
            border: Border.fromBorderSide(c.secondaryBorder()),
          ),
          clipBehavior: Clip.antiAlias,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              // Full-width bottom-bordered toolbar (`DESIGN.md` rule).
              Container(
                width: double.infinity,
                padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
                decoration: BoxDecoration(
                  color: c.surfaceSecondary,
                  border: Border(
                    bottom: BorderSide(color: c.separator, width: 1.0),
                  ),
                ),
                child: SingleChildScrollView(
                  scrollDirection: Axis.horizontal,
                  child: Row(
                    children: [
                      _ToolbarIconButton(
                        tooltip: s.isZh ? '加粗' : 'Bold',
                        icon: Icons.format_bold_rounded,
                        active: activeFormats.contains(RichInlineFormat.bold),
                        enabled: enabled && !previewMode,
                        onTap: controller.toggleBold,
                      ),
                      _ToolbarIconButton(
                        tooltip: s.isZh ? '斜体' : 'Italic',
                        icon: Icons.format_italic_rounded,
                        active: activeFormats.contains(RichInlineFormat.italic),
                        enabled: enabled && !previewMode,
                        onTap: controller.toggleItalic,
                      ),
                      _ToolbarIconButton(
                        tooltip: s.isZh ? '下划线' : 'Underline',
                        icon: Icons.format_underlined_rounded,
                        active:
                            activeFormats.contains(RichInlineFormat.underline),
                        enabled: enabled && !previewMode,
                        onTap: controller.toggleUnderline,
                      ),
                      _ToolbarDivider(color: c.separator),
                      _ToolbarIconButton(
                        tooltip: s.isZh ? '无序列表' : 'Bullet list',
                        icon: Icons.format_list_bulleted_rounded,
                        active: activeBlock == RichBlockType.bullet,
                        enabled: enabled && !previewMode,
                        onTap: controller.toggleBulletList,
                      ),
                      _ToolbarIconButton(
                        tooltip: s.isZh ? '引用' : 'Blockquote',
                        icon: Icons.format_quote_rounded,
                        active: activeBlock == RichBlockType.blockquote,
                        enabled: enabled && !previewMode,
                        onTap: controller.toggleBlockquote,
                      ),
                      _ToolbarIconButton(
                        tooltip: s.isZh ? '代码块' : 'Code block',
                        icon: Icons.code_rounded,
                        active: activeBlock == RichBlockType.codeBlock,
                        enabled: enabled && !previewMode,
                        onTap: controller.toggleCodeBlock,
                      ),
                      _ToolbarIconButton(
                        tooltip: s.isZh ? '插入链接' : 'Insert link',
                        icon: Icons.link_rounded,
                        active: false,
                        enabled: enabled && !previewMode,
                        onTap: () => _promptInsertLink(context),
                      ),
                      _ToolbarIconButton(
                        tooltip: s.isZh ? '清除格式' : 'Clear formatting',
                        icon: Icons.format_clear_rounded,
                        active: false,
                        enabled: enabled && !previewMode,
                        onTap: controller.clearFormatting,
                      ),
                      _ToolbarDivider(color: c.separator),
                      _ToolbarIconButton(
                        tooltip: s.isZh ? 'HTML 预览' : 'Toggle HTML preview',
                        icon: previewMode
                            ? Icons.edit_outlined
                            : Icons.preview_outlined,
                        active: previewMode,
                        enabled: true,
                        onTap: controller.toggleHtmlPreview,
                      ),
                      if (trailingToolbarWidgets.isNotEmpty) ...[
                        _ToolbarDivider(color: c.separator),
                        ...trailingToolbarWidgets,
                      ],
                    ],
                  ),
                ),
              ),
              // Editor / Preview Body.
              ConstrainedBox(
                constraints: BoxConstraints(
                  minHeight: minHeight,
                  maxHeight: maxHeight ?? double.infinity,
                ),
                child: previewMode
                    ? _HtmlPreviewPane(
                        html: controller.toCleanHtml(),
                        emptyHint: s.isZh ? '暂无正文内容' : 'Nothing to preview yet',
                      )
                    : SingleChildScrollView(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 12,
                          vertical: 10,
                        ),
                        child: TextField(
                          controller: controller.textController,
                          focusNode: focusNode,
                          enabled: enabled,
                          autofocus: autofocus,
                          maxLines: null,
                          minLines: (minHeight / 22).floor().clamp(4, 24),
                          keyboardType: TextInputType.multiline,
                          textInputAction: TextInputAction.newline,
                          style: TextStyle(
                            fontSize: 13.5,
                            height: 1.55,
                            color: c.foreground,
                          ),
                          decoration: InputDecoration(
                            isDense: true,
                            filled: false,
                            border: InputBorder.none,
                            enabledBorder: InputBorder.none,
                            focusedBorder: InputBorder.none,
                            disabledBorder: InputBorder.none,
                            contentPadding: EdgeInsets.zero,
                            hintText: placeholder ?? s.bodyPlaceholder,
                            hintStyle: TextStyle(
                              fontSize: 13.5,
                              color: c.muted,
                            ),
                          ),
                          onChanged: onChanged,
                        ),
                      ),
              ),
            ],
          ),
        );
      },
    );
  }
}

extension on AppStrings {
  String insertLabelFallback(AppStrings s) => s.isZh ? '插入' : 'Insert';
}

class _ToolbarDivider extends StatelessWidget {
  const _ToolbarDivider({required this.color});

  final Color color;

  @override
  Widget build(BuildContext context) {
    return Container(
      width: 1,
      height: 16,
      margin: const EdgeInsets.symmetric(horizontal: 5),
      color: color,
    );
  }
}

class _ToolbarIconButton extends StatelessWidget {
  const _ToolbarIconButton({
    required this.tooltip,
    required this.icon,
    required this.active,
    required this.enabled,
    required this.onTap,
  });

  final String tooltip;
  final IconData icon;
  final bool active;
  final bool enabled;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final fg = !enabled
        ? c.muted.withValues(alpha: 0.45)
        : (active ? c.accentSoftForeground : c.foreground);

    return Tooltip(
      message: tooltip,
      child: Material(
        color: active ? c.activePillBg : Colors.transparent,
        borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 6),
        child: InkWell(
          onTap: enabled ? onTap : null,
          borderRadius: BorderRadius.circular(c.useHardShadow ? 0 : 6),
          child: Padding(
            padding: const EdgeInsets.all(6),
            child: Icon(icon, size: 17, color: fg),
          ),
        ),
      ),
    );
  }
}

class _HtmlPreviewPane extends StatelessWidget {
  const _HtmlPreviewPane({required this.html, required this.emptyHint});

  final String html;
  final String emptyHint;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    if (html.trim().isEmpty) {
      return Padding(
        padding: const EdgeInsets.all(14),
        child: Text(
          emptyHint,
          style: TextStyle(fontSize: 13, color: c.muted),
        ),
      );
    }

    return SingleChildScrollView(
      padding: const EdgeInsets.all(14),
      child: HtmlWidget(
        html,
        textStyle: TextStyle(
          fontSize: 13.5,
          height: 1.55,
          color: c.foreground,
        ),
        customStylesBuilder: (element) {
          final tag = element.localName;
          if (tag == 'a') {
            return <String, String>{
              'color':
                  '#${c.accentSoftForeground.toARGB32().toRadixString(16).substring(2)}',
            };
          }
          if (tag == 'blockquote') {
            final borderHex =
                '#${c.accent.toARGB32().toRadixString(16).substring(2)}';
            return <String, String>{
              'margin': '6px 0',
              'padding': '4px 10px',
              'border-left': '3px solid $borderHex',
            };
          }
          if (tag == 'pre' || tag == 'code') {
            final bgHex =
                '#${c.surfaceSecondary.toARGB32().toRadixString(16).substring(2)}';
            return <String, String>{
              'background-color': bgHex,
              'font-family': 'monospace',
            };
          }
          return null;
        },
        onTapUrl: (url) async {
          final safe = sanitizeRichLinkUrl(url);
          if (safe == null) return false;
          final uri = Uri.tryParse(safe);
          if (uri != null) {
            await launchUrl(uri, mode: LaunchMode.externalApplication);
          }
          return true;
        },
      ),
    );
  }
}
