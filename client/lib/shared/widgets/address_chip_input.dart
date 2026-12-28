import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';

final RegExp _simpleEmailRe = RegExp(r'^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$');
final RegExp _rfc5322AngleRe = RegExp(
  r'^(?:(?:"((?:\\.|[^"\\])*)"|([^<>"]*?))\s*)?<\s*([^\s@<>]+@[^\s@<>]+\.[^\s@<>]+)\s*>$',
);
final RegExp _splitWhitespaceAddrRe = RegExp(r'[,;，；\s]+');

/// Primitive suggestion model keeping [AddressChipInput] decoupled from `core/models`.
@immutable
class AddressSuggestion {
  const AddressSuggestion({required this.email, this.displayName = ''});

  final String email;
  final String displayName;

  String toFormattedAddress() {
    final name = displayName.trim();
    final trimmedEmail = email.trim();
    if (name.isEmpty || name.toLowerCase() == trimmedEmail.toLowerCase()) {
      return trimmedEmail;
    }
    final needsQuotes = RegExp(r'[,;<>"]').hasMatch(name);
    final safeName = needsQuotes ? '"${name.replaceAll('"', '\\"')}"' : name;
    return '$safeName <$trimmedEmail>';
  }
}

/// Extracts the normalized lowercased email address from a raw or RFC 5322 token.
String extractEmailAddress(String token) {
  final trimmed = token.trim();
  final match = _rfc5322AngleRe.firstMatch(trimmed);
  if (match != null) {
    return match.group(3)!.trim().toLowerCase();
  }
  return trimmed.toLowerCase();
}

/// Parses a single address token into display label, email, and validity flag.
({String label, String email, bool valid}) formatChipLabel(String token) {
  final trimmed = token.trim();
  final match = _rfc5322AngleRe.firstMatch(trimmed);
  if (match != null) {
    final quoted = match.group(1);
    final unquoted = match.group(2);
    final rawName =
        quoted != null ? quoted.replaceAll(r'\"', '"') : (unquoted ?? '');
    final displayName = rawName.trim();
    final email = match.group(3)!.trim();
    return (
      label: displayName.isNotEmpty ? displayName : email,
      email: email,
      valid: _simpleEmailRe.hasMatch(email),
    );
  }
  return (
    label: trimmed,
    email: trimmed,
    valid: _simpleEmailRe.hasMatch(trimmed),
  );
}

List<String> _splitTopLevelDelimiters(String raw) {
  final out = <String>[];
  final buf = StringBuffer();
  var inQuotes = false;
  for (var i = 0; i < raw.length; i++) {
    final ch = raw[i];
    if (ch == '"' && (i == 0 || raw[i - 1] != r'\')) {
      inQuotes = !inQuotes;
      buf.write(ch);
      continue;
    }
    if (!inQuotes &&
        (ch == ',' ||
            ch == ';' ||
            ch == '，' ||
            ch == '；' ||
            ch == '\n' ||
            ch == '\r')) {
      final segment = buf.toString().trim();
      if (segment.isNotEmpty) out.add(segment);
      buf.clear();
      continue;
    }
    buf.write(ch);
  }
  final tail = buf.toString().trim();
  if (tail.isNotEmpty) out.add(tail);
  return out;
}

/// Splits pasted or typed text into email address tokens.
List<String> parseAddressInput(String raw) {
  final chunks = _splitTopLevelDelimiters(raw);
  final out = <String>[];
  for (final chunk in chunks) {
    if (_rfc5322AngleRe.hasMatch(chunk)) {
      out.add(chunk);
    } else {
      final parts = chunk
          .split(_splitWhitespaceAddrRe)
          .map((s) => s.trim())
          .where((s) => s.isNotEmpty);
      for (final part in parts) {
        out.add(part);
      }
    }
  }
  return out;
}

/// Merges new raw address tokens into [existing], deduplicating by email address.
List<String> mergeAddressLists(List<String> existing, String incomingRaw) {
  final parsed = parseAddressInput(incomingRaw);
  if (parsed.isEmpty) return existing;
  final seen = existing.map(extractEmailAddress).toSet();
  final next = List<String>.from(existing);
  for (final item in parsed) {
    final key = extractEmailAddress(item);
    if (key.isEmpty || seen.contains(key)) continue;
    seen.add(key);
    next.add(item);
  }
  return next;
}

/// Compact recipient chip input matching `web/src/components/AddressChipInput.tsx`.
class AddressChipInput extends StatefulWidget {
  const AddressChipInput({
    super.key,
    required this.values,
    required this.onChanged,
    this.label,
    this.inlineLabel = true,
    this.labelWidth = 48,
    this.placeholder,
    this.suggestions = const <AddressSuggestion>[],
    this.onQueryChanged,
    this.trailing,
    this.enabled = true,
    this.strings,
  });

  final List<String> values;
  final ValueChanged<List<String>> onChanged;
  final String? label;
  final bool inlineLabel;
  final double labelWidth;
  final String? placeholder;
  final List<AddressSuggestion> suggestions;
  final ValueChanged<String>? onQueryChanged;
  final Widget? trailing;
  final bool enabled;
  final AppStrings? strings;

  @override
  State<AddressChipInput> createState() => _AddressChipInputState();
}

class _AddressChipInputState extends State<AddressChipInput> {
  final TextEditingController _controller = TextEditingController();
  final FocusNode _focusNode = FocusNode();
  bool _hasFocus = false;

  @override
  void initState() {
    super.initState();
    _focusNode.addListener(_onFocusChange);
  }

  @override
  void dispose() {
    _focusNode.removeListener(_onFocusChange);
    _focusNode.dispose();
    _controller.dispose();
    super.dispose();
  }

  void _onFocusChange() {
    if (!mounted) return;
    setState(() => _hasFocus = _focusNode.hasFocus);
    if (!_focusNode.hasFocus) {
      _commitDraft(_controller.text);
    }
  }

  void _commitDraft(String raw) {
    final trimmed = raw.trim();
    if (trimmed.isEmpty) return;
    final next = mergeAddressLists(widget.values, trimmed);
    _controller.clear();
    widget.onQueryChanged?.call('');
    if (next.length != widget.values.length) {
      widget.onChanged(next);
    }
  }

  void _handleTextChanged(String text) {
    widget.onQueryChanged?.call(text);
    // Commit on delimiter characters including trailing space if it looks like an email.
    if (text.contains(',') ||
        text.contains(';') ||
        text.contains('，') ||
        text.contains('；') ||
        text.contains('\n')) {
      _commitDraft(text);
      return;
    }
    if (text.endsWith(' ') && text.trim().contains('@')) {
      _commitDraft(text);
      return;
    }
    if (widget.suggestions.isNotEmpty) {
      setState(() {});
    }
  }

  void _removeAt(int index) {
    final next = List<String>.from(widget.values)..removeAt(index);
    widget.onChanged(next);
  }

  void _selectSuggestion(AddressSuggestion suggestion) {
    final next = mergeAddressLists(
      widget.values,
      suggestion.toFormattedAddress(),
    );
    _controller.clear();
    widget.onQueryChanged?.call('');
    widget.onChanged(next);
    _focusNode.requestFocus();
  }

  List<AddressSuggestion> _filteredSuggestions() {
    final query = _controller.text.trim().toLowerCase();
    if (query.isEmpty || widget.suggestions.isEmpty) return const [];
    final existing = widget.values.map(extractEmailAddress).toSet();
    return widget.suggestions
        .where((item) {
          final email = item.email.trim().toLowerCase();
          if (existing.contains(email)) return false;
          return email.contains(query) ||
              item.displayName.toLowerCase().contains(query);
        })
        .take(5)
        .toList();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final matches = _hasFocus ? _filteredSuggestions() : const [];

    final labelWidget = widget.label == null
        ? null
        : Text(
            widget.label!,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: 12,
              fontWeight: FontWeight.w500,
              color: c.muted,
            ),
          );

    final chipWrap = Wrap(
      spacing: 6,
      runSpacing: 6,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        for (var i = 0; i < widget.values.length; i++)
          _AddressChip(
            token: widget.values[i],
            onRemove: widget.enabled ? () => _removeAt(i) : null,
          ),
        ConstrainedBox(
          constraints: const BoxConstraints(minWidth: 120, maxWidth: 280),
          child: IntrinsicWidth(
            child: TextField(
              controller: _controller,
              focusNode: _focusNode,
              enabled: widget.enabled,
              keyboardType: TextInputType.emailAddress,
              textInputAction: TextInputAction.done,
              style: TextStyle(fontSize: 13, color: c.foreground),
              decoration: InputDecoration(
                isDense: true,
                filled: false,
                hintText: widget.values.isEmpty
                    ? (widget.placeholder ?? s.addRecipientHint)
                    : null,
                hintStyle: TextStyle(fontSize: 13, color: c.muted),
                contentPadding: const EdgeInsets.symmetric(vertical: 6),
                border: InputBorder.none,
                enabledBorder: InputBorder.none,
                focusedBorder: InputBorder.none,
                disabledBorder: InputBorder.none,
              ),
              onChanged: _handleTextChanged,
              onSubmitted: (val) {
                _commitDraft(val);
                if (widget.enabled) _focusNode.requestFocus();
              },
            ),
          ),
        ),
      ],
    );

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        GestureDetector(
          behavior: HitTestBehavior.translucent,
          onTap: widget.enabled ? _focusNode.requestFocus : null,
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
            decoration: BoxDecoration(
              color: c.fieldBackground,
              borderRadius: BorderRadius.circular(c.buttonRadius),
              border: Border.all(
                color: _hasFocus ? c.focus : c.fieldBorder,
                width: _hasFocus && c.borderWidth < 1.5 ? 1.5 : c.borderWidth,
              ),
            ),
            child: widget.inlineLabel && labelWidget != null
                ? Row(
                    crossAxisAlignment: CrossAxisAlignment.center,
                    children: [
                      SizedBox(width: widget.labelWidth, child: labelWidget),
                      const SizedBox(width: 8),
                      Expanded(child: chipWrap),
                      if (widget.trailing != null) ...[
                        const SizedBox(width: 6),
                        widget.trailing!,
                      ],
                    ],
                  )
                : Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      if (labelWidget != null) ...[
                        Row(
                          children: [
                            Expanded(child: labelWidget),
                            ?widget.trailing,
                          ],
                        ),
                        const SizedBox(height: 6),
                      ],
                      chipWrap,
                    ],
                  ),
          ),
        ),
        if (matches.isNotEmpty)
          Container(
            margin: const EdgeInsets.only(top: 4),
            decoration: BoxDecoration(
              color: c.overlay,
              borderRadius: BorderRadius.circular(c.radius),
              border: Border.all(color: c.border, width: c.borderWidth),
              boxShadow: c.overlayShadows,
            ),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                for (var i = 0; i < matches.length; i++) ...[
                  if (i > 0)
                    Divider(height: 1, thickness: 1, color: c.separator),
                  InkWell(
                    onTap: () => _selectSuggestion(matches[i]),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 12,
                        vertical: 8,
                      ),
                      child: Row(
                        children: [
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                if (matches[i].displayName.trim().isNotEmpty)
                                  Text(
                                    matches[i].displayName,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: TextStyle(
                                      fontSize: 13,
                                      fontWeight: FontWeight.w500,
                                      color: c.foreground,
                                    ),
                                  ),
                                Text(
                                  matches[i].email,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: 12,
                                    color: c.muted,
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
              ],
            ),
          ),
      ],
    );
  }
}

class _AddressChip extends StatelessWidget {
  const _AddressChip({required this.token, this.onRemove});

  final String token;
  final VoidCallback? onRemove;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final parsed = formatChipLabel(token);
    final bg = parsed.valid ? c.surfaceSecondary : c.dangerSoft;
    final bd = parsed.valid ? c.border : c.danger;
    final fg = parsed.valid ? c.foreground : c.dangerSoftForeground;

    return Tooltip(
      message: parsed.email,
      child: Container(
        constraints: const BoxConstraints(maxWidth: 220),
        padding: const EdgeInsets.only(left: 8, right: 4, top: 3, bottom: 3),
        decoration: BoxDecoration(
          color: bg,
          borderRadius: BorderRadius.circular(c.useHardShadow ? 0.0 : 6.0),
          border: Border.all(color: bd, width: 1.0),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Flexible(
              child: Text(
                parsed.label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: FontWeight.w500,
                  color: fg,
                ),
              ),
            ),
            if (onRemove != null) ...[
              const SizedBox(width: 4),
              InkWell(
                onTap: onRemove,
                borderRadius: BorderRadius.circular(4),
                child: Padding(
                  padding: const EdgeInsets.all(2),
                  child: Icon(
                    Icons.close_rounded,
                    size: 13,
                    color: parsed.valid ? c.muted : fg,
                  ),
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
