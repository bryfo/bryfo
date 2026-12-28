import 'dart:ui' show ImageFilter;

import 'package:material_ui/material_ui.dart';

import '../../core/theme/theme.dart';

/// Semantic button variants aligned with Bryfo's `DESIGN.md`.
enum BryfoButtonVariant { primary, secondary, ghost, danger }

/// Layered surface container supporting `glass` blur, `brutalism` hard shadow,
/// and `contrast` softened secondary outlines.
class BryfoSurfaceCard extends StatelessWidget {
  const BryfoSurfaceCard({
    super.key,
    required this.child,
    this.padding = const EdgeInsets.all(14),
    this.secondary = false,
    this.radius,
    this.borderColor,
    this.onTap,
  });

  final Widget child;
  final EdgeInsetsGeometry padding;

  /// Uses `surfaceSecondary` and a softened `1px` border even in `contrast`
  /// skin to prevent nested thick borders.
  final bool secondary;

  final double? radius;
  final Color? borderColor;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final effectiveRadius = radius ?? c.cardRadius;
    final borderRadius = BorderRadius.circular(effectiveRadius);
    final side = secondary
        ? (borderColor != null
            ? BorderSide(color: borderColor!, width: 1.0)
            : c.secondaryBorder())
        : c.structuralBorder(borderColor);

    Widget content = Container(
      padding: padding,
      decoration: BoxDecoration(
        color: secondary ? c.surfaceSecondary : c.surface,
        borderRadius: borderRadius,
        border: Border.fromBorderSide(side),
        boxShadow: secondary ? const [] : c.overlayShadows,
      ),
      child: child,
    );

    if (onTap != null) {
      content = Material(
        color: Colors.transparent,
        child: InkWell(
          onTap: onTap,
          borderRadius: borderRadius,
          child: content,
        ),
      );
    }

    if (c.useGlassBlur && !secondary) {
      return ClipRRect(
        borderRadius: borderRadius,
        child: BackdropFilter(
          filter: ImageFilter.blur(sigmaX: c.glassBlur, sigmaY: c.glassBlur),
          child: content,
        ),
      );
    }

    return content;
  }
}

/// Unified Bryfo button primitive.
///
/// Crucially, [BryfoButtonVariant.ghost] NEVER renders a border, even in the
/// `contrast` skin (`DESIGN.md` rule).
class BryfoButton extends StatelessWidget {
  const BryfoButton({
    super.key,
    required this.onPressed,
    required this.label,
    this.icon,
    this.variant = BryfoButtonVariant.secondary,
    this.loading = false,
    this.compact = false,
    this.fullWidth = false,
  });

  final VoidCallback? onPressed;
  final String label;
  final IconData? icon;
  final BryfoButtonVariant variant;
  final bool loading;
  final bool compact;
  final bool fullWidth;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final enabled = onPressed != null && !loading;

    final Color bg;
    final Color fg;
    final BorderSide side;

    switch (variant) {
      case BryfoButtonVariant.primary:
        bg = enabled ? c.accent : c.defaultFill;
        fg = enabled ? c.accentForeground : c.muted;
        side = c.borderWidth > 1.0 && enabled
            ? BorderSide(color: c.border, width: c.borderWidth)
            : BorderSide.none;
      case BryfoButtonVariant.secondary:
        bg = enabled ? c.surface : c.surfaceSecondary;
        fg = enabled ? c.foreground : c.muted;
        side = BorderSide(color: c.border, width: c.borderWidth);
      case BryfoButtonVariant.ghost:
        bg = Colors.transparent;
        fg = enabled ? c.foreground : c.muted;
        side = BorderSide.none;
      case BryfoButtonVariant.danger:
        bg = enabled ? c.danger : c.defaultFill;
        fg = enabled ? c.dangerForeground : c.muted;
        side = c.borderWidth > 1.0 && enabled
            ? BorderSide(color: c.border, width: c.borderWidth)
            : BorderSide.none;
    }

    final padding = compact
        ? const EdgeInsets.symmetric(horizontal: 10, vertical: 6)
        : const EdgeInsets.symmetric(horizontal: 14, vertical: 9);
    final minHeight = compact ? 30.0 : 36.0;
    final shape = RoundedRectangleBorder(
      borderRadius: BorderRadius.circular(c.buttonRadius),
      side: side,
    );

    final child = Row(
      mainAxisSize: fullWidth ? MainAxisSize.max : MainAxisSize.min,
      mainAxisAlignment: MainAxisAlignment.center,
      children: [
        if (loading) ...[
          SizedBox.square(
            dimension: compact ? 13 : 14,
            child: CircularProgressIndicator(
              strokeWidth: 2,
              valueColor: AlwaysStoppedAnimation<Color>(fg),
            ),
          ),
          const SizedBox(width: 6),
        ] else if (icon != null) ...[
          Icon(icon, size: compact ? 14 : 16, color: fg),
          const SizedBox(width: 6),
        ],
        Flexible(
          child: Text(
            label,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: compact ? 12 : 13,
              fontWeight: FontWeight.w600,
              color: fg,
              height: 1.1,
            ),
          ),
        ),
      ],
    );

    return Material(
      color: bg,
      shape: shape,
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: enabled ? onPressed : null,
        customBorder: shape,
        child: ConstrainedBox(
          constraints: BoxConstraints(
            minHeight: minHeight,
            minWidth: fullWidth ? double.infinity : 0,
          ),
          child: Padding(padding: padding, child: child),
        ),
      ),
    );
  }
}

/// Contrast-safe custom label tag pill (`.bryfo-label-tag`).
class BryfoTagPill extends StatelessWidget {
  const BryfoTagPill({
    super.key,
    required this.label,
    this.tone,
    this.leading,
    this.onRemove,
  });

  final String label;

  /// Optional label tone color; blended cleanly with surface/foreground to
  /// preserve >= 4.5:1 text contrast in both light and dark modes.
  final Color? tone;
  final Widget? leading;
  final VoidCallback? onRemove;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final brightness = Theme.of(context).brightness;
    final styled = c.labelTagColors(tone ?? c.muted, brightness);
    final radius = BorderRadius.circular(c.useHardShadow ? 0.0 : 6.0);

    return Container(
      padding: EdgeInsets.only(
        left: 7,
        right: onRemove != null ? 4 : 7,
        top: 2,
        bottom: 2,
      ),
      decoration: BoxDecoration(
        color: styled.background,
        borderRadius: radius,
        border: Border.all(color: styled.border, width: 1.0),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (leading != null) ...[
            leading!,
            const SizedBox(width: 4),
          ],
          Flexible(
            child: Text(
              label,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontSize: BryfoTypography.minFontSize,
                fontWeight: FontWeight.w500,
                height: 1.2,
                color: styled.foreground,
              ),
            ),
          ),
          if (onRemove != null) ...[
            const SizedBox(width: 2),
            InkWell(
              onTap: onRemove,
              borderRadius: BorderRadius.circular(4),
              child: Icon(
                Icons.close_rounded,
                size: 12,
                color: styled.foreground,
              ),
            ),
          ],
        ],
      ),
    );
  }
}

/// 6px circular status/account indicator dot (`DESIGN.md` rule).
class BryfoStatusDot extends StatelessWidget {
  const BryfoStatusDot({
    super.key,
    required this.color,
    this.size = 6.0,
    this.semanticLabel,
  });

  final Color color;
  final double size;
  final String? semanticLabel;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      label: semanticLabel,
      child: Container(
        width: size,
        height: size,
        decoration: BoxDecoration(color: color, shape: BoxShape.circle),
      ),
    );
  }
}

/// Clean centered empty state with icon, title, subtitle, and optional action.
class BryfoEmptyState extends StatelessWidget {
  const BryfoEmptyState({
    super.key,
    required this.icon,
    required this.title,
    this.subtitle,
    this.action,
  });

  final IconData icon;
  final String title;
  final String? subtitle;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 340),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Container(
                width: 44,
                height: 44,
                decoration: BoxDecoration(
                  color: c.surfaceSecondary,
                  borderRadius: BorderRadius.circular(c.radius),
                  border: Border.fromBorderSide(c.secondaryBorder()),
                ),
                child: Icon(icon, size: 22, color: c.muted),
              ),
              const SizedBox(height: 12),
              Text(
                title,
                textAlign: TextAlign.center,
                style: TextStyle(
                  fontSize: 14,
                  fontWeight: FontWeight.w600,
                  color: c.foreground,
                ),
              ),
              if (subtitle != null && subtitle!.trim().isNotEmpty) ...[
                const SizedBox(height: 4),
                Text(
                  subtitle!,
                  textAlign: TextAlign.center,
                  style: TextStyle(
                    fontSize: 12.5,
                    height: 1.45,
                    color: c.muted,
                  ),
                ),
              ],
              if (action != null) ...[
                const SizedBox(height: 14),
                action!,
              ],
            ],
          ),
        ),
      ),
    );
  }
}

/// High-contrast semantic error banner with optional retry/dismiss actions.
class BryfoErrorBanner extends StatelessWidget {
  const BryfoErrorBanner({
    super.key,
    required this.message,
    this.title,
    this.onRetry,
    this.retryLabel,
    this.onDismiss,
  });

  final String message;
  final String? title;
  final VoidCallback? onRetry;
  final String? retryLabel;
  final VoidCallback? onDismiss;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      decoration: BoxDecoration(
        color: c.dangerSoft,
        borderRadius: BorderRadius.circular(c.radius),
        border: Border.all(color: c.danger.withValues(alpha: 0.6), width: 1.0),
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Icon(
            Icons.error_outline_rounded,
            size: 16,
            color: c.dangerSoftForeground,
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                if (title != null && title!.isNotEmpty) ...[
                  Text(
                    title!,
                    style: TextStyle(
                      fontSize: 12.5,
                      fontWeight: FontWeight.w600,
                      color: c.dangerSoftForeground,
                    ),
                  ),
                  const SizedBox(height: 2),
                ],
                Text(
                  message,
                  style: TextStyle(
                    fontSize: 12,
                    height: 1.4,
                    color: c.dangerSoftForeground,
                  ),
                ),
              ],
            ),
          ),
          if (onRetry != null) ...[
            const SizedBox(width: 8),
            BryfoButton(
              onPressed: onRetry,
              label: retryLabel ?? 'Retry',
              compact: true,
              variant: BryfoButtonVariant.ghost,
            ),
          ],
          if (onDismiss != null) ...[
            const SizedBox(width: 4),
            InkWell(
              onTap: onDismiss,
              borderRadius: BorderRadius.circular(4),
              child: Padding(
                padding: const EdgeInsets.all(2),
                child: Icon(
                  Icons.close_rounded,
                  size: 14,
                  color: c.dangerSoftForeground,
                ),
              ),
            ),
          ],
        ],
      ),
    );
  }
}
