import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';

/// Displays a floating undo banner using the active [ScaffoldMessenger].
ScaffoldFeatureController<SnackBar, SnackBarClosedReason> showBryfoUndoBanner(
  BuildContext context, {
  required String message,
  required VoidCallback onUndo,
  String? undoLabel,
  Duration duration = const Duration(seconds: 5),
}) {
  return showBryfoUndoBannerOnMessenger(
    ScaffoldMessenger.of(context),
    colors: context.bryfo,
    strings: AppStrings.maybeOf(context),
    message: message,
    onUndo: onUndo,
    undoLabel: undoLabel,
    duration: duration,
  );
}

/// Displays a floating undo banner directly on a pre-captured [ScaffoldMessengerState],
/// useful when the triggering widget may unmount immediately after an optimistic mutation
/// (e.g. archiving a thread from mobile reading view).
ScaffoldFeatureController<SnackBar, SnackBarClosedReason>
    showBryfoUndoBannerOnMessenger(
  ScaffoldMessengerState messenger, {
  required BryfoColors colors,
  required AppStrings strings,
  required String message,
  required VoidCallback onUndo,
  String? undoLabel,
  Duration duration = const Duration(seconds: 5),
}) {
  messenger.hideCurrentSnackBar();

  return messenger.showSnackBar(
    SnackBar(
      duration: duration,
      behavior: SnackBarBehavior.floating,
      elevation: colors.useHardShadow ? 0 : 4,
      backgroundColor: colors.overlay,
      margin: const EdgeInsets.symmetric(horizontal: 16, vertical: 14),
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(colors.radius),
        side: BorderSide(color: colors.border, width: colors.borderWidth),
      ),
      content: Text(
        message,
        style: TextStyle(fontSize: 13, color: colors.foreground),
      ),
      action: SnackBarAction(
        label: undoLabel ?? strings.undo,
        textColor: colors.accentSoftForeground,
        onPressed: onUndo,
      ),
    ),
  );
}

/// Reusable inline undo toast surface suitable for positioned overlays.
class UndoToastOverlay extends StatelessWidget {
  const UndoToastOverlay({
    super.key,
    required this.message,
    this.actionLabel,
    this.onAction,
    this.onDismiss,
    this.icon,
  });

  final String message;
  final String? actionLabel;
  final VoidCallback? onAction;
  final VoidCallback? onDismiss;
  final IconData? icon;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);

    return Material(
      color: Colors.transparent,
      child: Container(
        constraints: const BoxConstraints(maxWidth: 440),
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
        decoration: BoxDecoration(
          color: c.overlay,
          borderRadius: BorderRadius.circular(c.radius),
          border: Border.all(color: c.border, width: c.borderWidth),
          boxShadow: c.overlayShadows,
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            if (icon != null) ...[
              Icon(icon, size: 16, color: c.accentSoftForeground),
              const SizedBox(width: 8),
            ],
            Flexible(
              child: Text(
                message,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 13,
                  fontWeight: FontWeight.w500,
                  color: c.foreground,
                ),
              ),
            ),
            if (onAction != null) ...[
              const SizedBox(width: 12),
              TextButton(
                onPressed: onAction,
                style: TextButton.styleFrom(
                  foregroundColor: c.accentSoftForeground,
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 4,
                  ),
                  minimumSize: const Size(0, 28),
                ),
                child: Text(
                  actionLabel ?? s.undo,
                  style: const TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
            ],
            if (onDismiss != null) ...[
              const SizedBox(width: 4),
              InkWell(
                onTap: onDismiss,
                borderRadius: BorderRadius.circular(4),
                child: Padding(
                  padding: const EdgeInsets.all(4),
                  child: Icon(Icons.close_rounded, size: 14, color: c.muted),
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
