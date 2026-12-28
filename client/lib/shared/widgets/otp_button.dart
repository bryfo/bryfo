import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';

/// Compact inline OTP copy pill matching `web/src/components/OTPButton.tsx`.
///
/// Uses secondary high-contrast outlined styling (`>= 11px` mono `tabular-nums`)
/// rather than solid accent or warning yellow (`DESIGN.md` rule).
class OtpButton extends StatefulWidget {
  const OtpButton({
    super.key,
    required this.code,
    this.unread = false,
    this.onCopy,
    this.strings,
  });

  final String code;
  final bool unread;

  /// Optional override copy handler; returns true when copy succeeded.
  /// When omitted, writes [code] directly to the system clipboard.
  final Future<bool> Function(String code)? onCopy;

  final AppStrings? strings;

  @override
  State<OtpButton> createState() => _OtpButtonState();
}

class _OtpButtonState extends State<OtpButton> {
  bool _copied = false;
  Timer? _resetTimer;

  @override
  void dispose() {
    _resetTimer?.cancel();
    super.dispose();
  }

  Future<void> _handleTap() async {
    bool ok = false;
    if (widget.onCopy != null) {
      ok = await widget.onCopy!(widget.code);
    } else {
      await Clipboard.setData(ClipboardData(text: widget.code));
      ok = true;
    }
    if (!ok || !mounted) return;

    setState(() => _copied = true);
    _resetTimer?.cancel();
    _resetTimer = Timer(const Duration(milliseconds: 1800), () {
      if (mounted) setState(() => _copied = false);
    });
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);

    final Color bg;
    final Color borderColor;
    final Color fg;

    if (_copied) {
      bg = c.successSoft;
      borderColor = c.success.withValues(alpha: 0.55);
      fg = c.successSoftForeground;
    } else if (widget.unread) {
      bg = c.accentSoft;
      borderColor = c.accent.withValues(alpha: 0.65);
      fg = c.accentSoftForeground;
    } else {
      bg = c.surfaceSecondary;
      borderColor = c.border;
      fg = c.foreground;
    }

    final radius = BorderRadius.circular(c.useHardShadow ? 0.0 : 6.0);

    return Semantics(
      button: true,
      label: _copied ? s.codeCopied : s.otpCopyAria(widget.code),
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          onTap: _handleTap,
          borderRadius: radius,
          child: AnimatedContainer(
            duration: const Duration(milliseconds: 150),
            height: 22,
            padding: const EdgeInsets.symmetric(horizontal: 6),
            decoration: BoxDecoration(
              color: bg,
              borderRadius: radius,
              border: Border.all(
                color: borderColor,
                width: c.borderWidth > 1.0 ? 1.2 : 1.0,
              ),
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Icon(
                  _copied ? Icons.check_rounded : Icons.copy_rounded,
                  size: 12,
                  color: fg,
                ),
                const SizedBox(width: 4),
                Text(
                  widget.code,
                  style: BryfoTypography.monoMeta(
                    c,
                    fontSize: 11.0,
                    fontWeight: FontWeight.w600,
                    color: fg,
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
