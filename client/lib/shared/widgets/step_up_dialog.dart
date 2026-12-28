import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';
import 'bryfo_primitives.dart';

/// Shows the reusable Step-Up verification dialog and returns the minted
/// session-bound `X-Bryfo-Step-Up` token, or `null` if cancelled.
Future<String?> showStepUpDialog(
  BuildContext context, {
  required bool hasTotp,
  required bool hasPassword,
  required bool hasOidc,
  required Future<String?> Function({String? password, String? totpCode})
      onSubmit,
  String? title,
  String? subtitle,
  AppStrings? strings,
}) {
  return showDialog<String>(
    context: context,
    barrierDismissible: false,
    builder: (ctx) => StepUpDialog(
      hasTotp: hasTotp,
      hasPassword: hasPassword,
      hasOidc: hasOidc,
      onSubmit: onSubmit,
      title: title,
      subtitle: subtitle,
      strings: strings,
    ),
  );
}

/// Reusable Step-Up verification modal supporting TOTP, local password, and
/// OIDC guidance.
class StepUpDialog extends StatefulWidget {
  const StepUpDialog({
    super.key,
    required this.hasTotp,
    required this.hasPassword,
    required this.hasOidc,
    required this.onSubmit,
    this.title,
    this.subtitle,
    this.strings,
  });

  final bool hasTotp;
  final bool hasPassword;
  final bool hasOidc;
  final Future<String?> Function({String? password, String? totpCode})
      onSubmit;
  final String? title;
  final String? subtitle;
  final AppStrings? strings;

  @override
  State<StepUpDialog> createState() => _StepUpDialogState();
}

class _StepUpDialogState extends State<StepUpDialog> {
  final TextEditingController _inputController = TextEditingController();
  late bool _useTotp;
  bool _submitting = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _useTotp = widget.hasTotp;
  }

  @override
  void dispose() {
    _inputController.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final value = _inputController.text.trim();
    if ((widget.hasTotp || widget.hasPassword) && value.isEmpty) {
      setState(() => _error = s.stepUpFailed);
      return;
    }

    setState(() {
      _submitting = true;
      _error = null;
    });

    try {
      final token = await widget.onSubmit(
        password: _useTotp ? null : (widget.hasPassword ? value : null),
        totpCode: _useTotp ? value : null,
      );
      if (!mounted) return;
      if (token != null && token.isNotEmpty) {
        Navigator.of(context).pop(token);
      } else {
        setState(() {
          _submitting = false;
          _error = s.stepUpFailed;
        });
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _submitting = false;
        _error = e.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final hasAnyCredential = widget.hasTotp || widget.hasPassword;

    return AlertDialog(
      titlePadding: const EdgeInsets.fromLTRB(20, 20, 20, 8),
      contentPadding: const EdgeInsets.fromLTRB(20, 8, 20, 16),
      actionsPadding: const EdgeInsets.fromLTRB(20, 0, 20, 16),
      title: Row(
        children: [
          Icon(Icons.shield_outlined, size: 18, color: c.accentSoftForeground),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              widget.title ?? s.stepUpTitle,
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
        constraints: const BoxConstraints(maxWidth: 380),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              widget.subtitle ?? s.stepUpSubtitle,
              style: TextStyle(fontSize: 12.5, height: 1.45, color: c.muted),
            ),
            const SizedBox(height: 14),
            if (hasAnyCredential) ...[
              TextField(
                controller: _inputController,
                autofocus: true,
                obscureText: !_useTotp,
                keyboardType:
                    _useTotp ? TextInputType.text : TextInputType.visiblePassword,
                enabled: !_submitting,
                style: _useTotp
                    ? BryfoTypography.monoMeta(
                        c,
                        fontSize: 14,
                        fontWeight: FontWeight.w600,
                      )
                    : TextStyle(fontSize: 13.5, color: c.foreground),
                decoration: InputDecoration(
                  labelText: _useTotp ? s.totpCodeLabel : s.passwordLabel,
                  hintText: _useTotp ? s.stepUpTotpHint : s.stepUpPasswordHint,
                ),
                onSubmitted: (_) => _submit(),
              ),
              if (widget.hasTotp && widget.hasPassword) ...[
                const SizedBox(height: 8),
                Align(
                  alignment: Alignment.centerLeft,
                  child: BryfoButton(
                    variant: BryfoButtonVariant.ghost,
                    compact: true,
                    onPressed: _submitting
                        ? null
                        : () {
                            setState(() {
                              _useTotp = !_useTotp;
                              _inputController.clear();
                              _error = null;
                            });
                          },
                    label: _useTotp ? s.passwordLabel : s.totpCodeLabel,
                  ),
                ),
              ],
            ] else if (widget.hasOidc) ...[
              Container(
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: c.surfaceSecondary,
                  borderRadius: BorderRadius.circular(c.radius),
                  border: Border.fromBorderSide(c.secondaryBorder()),
                ),
                child: Text(
                  s.stepUpOidcNote,
                  style: TextStyle(fontSize: 12, height: 1.45, color: c.muted),
                ),
              ),
            ],
            if (_error != null) ...[
              const SizedBox(height: 10),
              BryfoErrorBanner(message: _error!),
            ],
          ],
        ),
      ),
      actions: [
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          onPressed: _submitting ? null : () => Navigator.of(context).pop(null),
          label: s.cancel,
        ),
        BryfoButton(
          variant: BryfoButtonVariant.primary,
          loading: _submitting,
          onPressed: _submit,
          label: s.stepUpVerify,
        ),
      ],
    );
  }
}
