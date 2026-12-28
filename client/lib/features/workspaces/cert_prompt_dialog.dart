import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/network/bryfo_http_client.dart';
import '../../core/theme/theme.dart';
import '../../shared/widgets/widgets.dart';

/// Displays a TOFU (Trust-On-First-Use) prompt for an untrusted self-hosted
/// TLS certificate. Returns `true` when the user chooses to trust it.
Future<bool> showCertPromptDialog(
  BuildContext context, {
  required PendingUntrustedCert cert,
  AppStrings? strings,
}) async {
  final result = await showDialog<bool>(
    context: context,
    barrierDismissible: false,
    builder: (ctx) => CertPromptDialog(cert: cert, strings: strings),
  );
  return result ?? false;
}

/// Modal presenting SHA-256 fingerprint, subject, issuer, and host:port for a
/// self-hosted server certificate before pinning it in `WorkspaceStore`.
class CertPromptDialog extends StatefulWidget {
  const CertPromptDialog({
    super.key,
    required this.cert,
    this.strings,
  });

  final PendingUntrustedCert cert;
  final AppStrings? strings;

  @override
  State<CertPromptDialog> createState() => _CertPromptDialogState();
}

class _CertPromptDialogState extends State<CertPromptDialog> {
  bool _copied = false;

  Future<void> _copyFingerprint(String formatted) async {
    await Clipboard.setData(ClipboardData(text: formatted));
    if (!mounted) return;
    setState(() => _copied = true);
    await Future<void>.delayed(const Duration(seconds: 2));
    if (mounted) setState(() => _copied = false);
  }

  String _formatDate(DateTime dt) {
    final u = dt.toUtc();
    final y = u.year.toString().padLeft(4, '0');
    final m = u.month.toString().padLeft(2, '0');
    final d = u.day.toString().padLeft(2, '0');
    return '$y-$m-$d UTC';
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = widget.strings ?? AppStrings.maybeOf(context);
    final cert = widget.cert;
    final formattedFp = formatFingerprintForDisplay(cert.sha256Fingerprint);

    return AlertDialog(
      titlePadding: const EdgeInsets.fromLTRB(20, 20, 20, 8),
      contentPadding: const EdgeInsets.fromLTRB(20, 8, 20, 16),
      actionsPadding: const EdgeInsets.fromLTRB(20, 0, 20, 16),
      title: Row(
        children: [
          Container(
            width: 30,
            height: 30,
            decoration: BoxDecoration(
              color: c.warningSoft,
              borderRadius: BorderRadius.circular(c.buttonRadius),
              border: Border.all(
                color: c.warning.withValues(alpha: 0.45),
                width: 1,
              ),
            ),
            child: Icon(
              Icons.gpp_maybe_outlined,
              size: 17,
              color: c.warningSoftForeground,
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              s.certTrustTitle,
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
        constraints: const BoxConstraints(maxWidth: 460),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                s.certTrustBody,
                style: TextStyle(fontSize: 12.5, height: 1.45, color: c.muted),
              ),
              const SizedBox(height: 12),
              BryfoSurfaceCard(
                secondary: true,
                padding: const EdgeInsets.all(12),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    _CertMetaRow(
                      label: s.isZh ? '主机' : 'Host',
                      value: cert.hostPort,
                      mono: true,
                    ),
                    const SizedBox(height: 8),
                    _CertMetaRow(
                      label: s.isZh ? '主体 (Subject)' : 'Subject',
                      value: cert.subject.isNotEmpty ? cert.subject : '—',
                    ),
                    const SizedBox(height: 8),
                    _CertMetaRow(
                      label: s.isZh ? '签发者 (Issuer)' : 'Issuer',
                      value: cert.issuer.isNotEmpty ? cert.issuer : '—',
                    ),
                    const SizedBox(height: 8),
                    _CertMetaRow(
                      label: s.isZh ? '有效期至' : 'Expires',
                      value: _formatDate(cert.expiresAt),
                      mono: true,
                    ),
                  ],
                ),
              ),
              const SizedBox(height: 12),
              Row(
                children: [
                  Expanded(
                    child: Text(
                      s.certFingerprintLabel,
                      style: TextStyle(
                        fontSize: 11.5,
                        fontWeight: FontWeight.w600,
                        color: c.foreground,
                      ),
                    ),
                  ),
                  BryfoButton(
                    variant: BryfoButtonVariant.ghost,
                    compact: true,
                    icon: _copied ? Icons.check_rounded : Icons.copy_rounded,
                    label: _copied ? s.copied : s.copy,
                    onPressed: () => _copyFingerprint(formattedFp),
                  ),
                ],
              ),
              const SizedBox(height: 4),
              Container(
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: c.surfaceSecondary,
                  borderRadius: BorderRadius.circular(c.buttonRadius),
                  border: Border.fromBorderSide(c.secondaryBorder()),
                ),
                child: SelectableText(
                  formattedFp,
                  style: BryfoTypography.monoMeta(
                    c,
                    fontSize: 11.5,
                    fontWeight: FontWeight.w500,
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
      actions: [
        BryfoButton(
          variant: BryfoButtonVariant.ghost,
          onPressed: () => Navigator.of(context).pop(false),
          label: s.certRejectAction,
        ),
        BryfoButton(
          variant: BryfoButtonVariant.primary,
          icon: Icons.verified_user_outlined,
          onPressed: () => Navigator.of(context).pop(true),
          label: s.certTrustAction,
        ),
      ],
    );
  }
}

class _CertMetaRow extends StatelessWidget {
  const _CertMetaRow({
    required this.label,
    required this.value,
    this.mono = false,
  });

  final String label;
  final String value;
  final bool mono;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: 96,
          child: Text(
            label,
            style: TextStyle(
              fontSize: 11.5,
              fontWeight: FontWeight.w500,
              color: c.muted,
            ),
          ),
        ),
        Expanded(
          child: SelectableText(
            value,
            style: mono
                ? BryfoTypography.monoMeta(c, fontSize: 11.5)
                : TextStyle(
                    fontSize: 12,
                    color: c.foreground,
                    height: 1.35,
                  ),
          ),
        ),
      ],
    );
  }
}
