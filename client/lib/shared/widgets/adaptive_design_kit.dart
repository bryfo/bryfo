import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';

// ---------------------------------------------------------------------------
// Connected Card & Continuous Squircle Geometry Helpers
// ---------------------------------------------------------------------------

/// Computes stacked card corner radii tuned for the active [system].
///
/// - [BryfoDesignSystem.md3e]: Connected card stack (`outer` on exposed ends,
///   `inner` between adjacent cards).
/// - [BryfoDesignSystem.miuix]: Uniform `20dp` squircle corners.
/// - [BryfoDesignSystem.liquidGlass]: Uniform `22dp` crisp corners.
BorderRadius bryfoConnectedCardRadius({
  required BryfoDesignSystem system,
  required int index,
  required int count,
  double outer = 24.0,
  double inner = 8.0,
}) {
  return switch (system) {
    BryfoDesignSystem.md3e => count <= 1
        ? BorderRadius.circular(outer)
        : index <= 0
            ? BorderRadius.vertical(
                top: Radius.circular(outer),
                bottom: Radius.circular(inner),
              )
            : index >= count - 1
                ? BorderRadius.vertical(
                    top: Radius.circular(inner),
                    bottom: Radius.circular(outer),
                  )
                : BorderRadius.circular(inner),
    BryfoDesignSystem.miuix => BorderRadius.circular(20.0),
    BryfoDesignSystem.liquidGlass => BorderRadius.circular(22.0),
  };
}

/// Returns an Apple / HyperOS continuous-curvature squircle [ShapeBorder].
ShapeBorder bryfoSquircleShape(
  double radius, {
  BorderSide side = BorderSide.none,
}) {
  return ContinuousRectangleBorder(
    borderRadius: BorderRadius.circular(radius * 1.15),
    side: side,
  );
}

// ---------------------------------------------------------------------------
// 1. LiquidGlassSurface — Floating Optical Chrome Primitive
// ---------------------------------------------------------------------------

/// Restrained optical glass container reserved strictly for floating chrome
/// (bottom navigation pill, compose orb, reading floating toolbar, popovers).
///
/// Falls back cleanly to a Gaussian blur via
/// [LiquidGlassShaderProgram.createBackdropFilter] on Skia and widget tests,
/// and guards against unbounded constraints inside rows, wraps, or overlays.
class LiquidGlassSurface extends StatelessWidget {
  const LiquidGlassSurface({
    super.key,
    required this.child,
    this.radius = 22.0,
    this.padding,
    this.tintColor,
    this.tintAlpha = 0.0,
    this.blurSigma,
    this.elevated = true,
    this.constraints,
  });

  final Widget child;
  final double radius;
  final EdgeInsetsGeometry? padding;
  final Color? tintColor;
  final double tintAlpha;
  final double? blurSigma;
  final bool elevated;
  final BoxConstraints? constraints;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final mode = c.liquidGlassMode;
    final borderRadius = BorderRadius.circular(radius);
    final effectiveSigma = blurSigma ?? _defaultSigma(mode, isDark);
    final clampedTint =
        tintColor == null ? 0.0 : tintAlpha.clamp(0.0, 1.0);

    final shadows = elevated
        ? _buildShadows(
            isDark: isDark,
            mode: mode,
            tintColor: tintColor,
            tintAlpha: clampedTint,
          )
        : null;

    Widget content = LayoutBuilder(
      builder: (context, boxConstraints) {
        final liveSize = boxConstraints.hasBoundedWidth &&
                boxConstraints.hasBoundedHeight &&
                boxConstraints.biggest.isFinite &&
                boxConstraints.biggest.width > 0 &&
                boxConstraints.biggest.height > 0
            ? boxConstraints.biggest
            : const Size(240, 56);

        final filter = LiquidGlassShaderProgram.createBackdropFilter(
          size: liveSize,
          radius: radius,
          isDark: isDark,
          mode: mode,
          tintColor: tintColor,
          tintAlpha: clampedTint,
          fallbackSigma: effectiveSigma,
        );

        final fillGradient = _buildSurfaceGradient(
          isDark: isDark,
          mode: mode,
          tintColor: tintColor,
          tintAlpha: clampedTint,
        );

        return ClipRRect(
          borderRadius: borderRadius,
          child: BackdropFilter(
            filter: filter,
            child: CustomPaint(
              foregroundPainter: _SpecularRimPainter(
                radius: radius,
                isDark: isDark,
                mode: mode,
                tinted: tintColor != null && clampedTint > 0.2,
              ),
              child: DecoratedBox(
                decoration: BoxDecoration(
                  borderRadius: borderRadius,
                  gradient: fillGradient,
                ),
                child: padding != null
                    ? Padding(padding: padding!, child: child)
                    : child,
              ),
            ),
          ),
        );
      },
    );

    if (shadows != null || constraints != null) {
      content = Container(
        constraints: constraints,
        decoration: BoxDecoration(
          borderRadius: borderRadius,
          boxShadow: shadows,
        ),
        child: content,
      );
    }

    return content;
  }

  static double _defaultSigma(LiquidGlassMode mode, bool isDark) =>
      switch (mode) {
        LiquidGlassMode.frosted => isDark ? 24.0 : 20.0,
        LiquidGlassMode.hybrid => isDark ? 18.0 : 14.0,
        LiquidGlassMode.liquid => isDark ? 12.0 : 9.0,
      };

  static LinearGradient _buildSurfaceGradient({
    required bool isDark,
    required LiquidGlassMode mode,
    Color? tintColor,
    required double tintAlpha,
  }) {
    final (topAlpha, bottomAlpha) = switch (mode) {
      LiquidGlassMode.frosted => isDark ? (0.72, 0.64) : (0.78, 0.68),
      LiquidGlassMode.hybrid => isDark ? (0.58, 0.48) : (0.62, 0.50),
      LiquidGlassMode.liquid => isDark ? (0.40, 0.30) : (0.44, 0.30),
    };

    final baseTop = isDark
        ? const Color(0xFF1F232F).withValues(alpha: topAlpha)
        : Colors.white.withValues(alpha: topAlpha);
    final baseBottom = isDark
        ? const Color(0xFF151822).withValues(alpha: bottomAlpha)
        : const Color(0xFFF6F8FC).withValues(alpha: bottomAlpha);

    if (tintColor != null && tintAlpha > 0.0) {
      final topTint = tintColor.withValues(alpha: math.min(1.0, tintAlpha + 0.06));
      final bottomTint =
          tintColor.withValues(alpha: math.max(0.0, tintAlpha - 0.06));
      return LinearGradient(
        begin: Alignment.topLeft,
        end: Alignment.bottomRight,
        colors: <Color>[
          Color.alphaBlend(topTint, baseTop),
          Color.alphaBlend(bottomTint, baseBottom),
        ],
      );
    }

    return LinearGradient(
      begin: Alignment.topLeft,
      end: Alignment.bottomRight,
      colors: <Color>[baseTop, baseBottom],
    );
  }

  static List<BoxShadow> _buildShadows({
    required bool isDark,
    required LiquidGlassMode mode,
    Color? tintColor,
    required double tintAlpha,
  }) {
    if (tintColor != null && tintAlpha > 0.4) {
      return <BoxShadow>[
        BoxShadow(
          color: tintColor.withValues(alpha: isDark ? 0.34 : 0.28),
          blurRadius: 18,
          offset: const Offset(0, 7),
        ),
        BoxShadow(
          color: Colors.black.withValues(alpha: isDark ? 0.36 : 0.10),
          blurRadius: 8,
          offset: const Offset(0, 2),
        ),
      ];
    }

    final primaryAlpha = switch (mode) {
      LiquidGlassMode.frosted => isDark ? 0.42 : 0.10,
      LiquidGlassMode.hybrid => isDark ? 0.48 : 0.12,
      LiquidGlassMode.liquid => isDark ? 0.52 : 0.14,
    };

    return <BoxShadow>[
      BoxShadow(
        color: Colors.black.withValues(alpha: primaryAlpha),
        blurRadius: 24,
        offset: const Offset(0, 8),
      ),
      BoxShadow(
        color: Colors.black.withValues(alpha: isDark ? 0.24 : 0.05),
        blurRadius: 4,
        offset: const Offset(0, 1),
      ),
    ];
  }
}

class _SpecularRimPainter extends CustomPainter {
  const _SpecularRimPainter({
    required this.radius,
    required this.isDark,
    required this.mode,
    required this.tinted,
  });

  final double radius;
  final bool isDark;
  final LiquidGlassMode mode;
  final bool tinted;

  @override
  void paint(Canvas canvas, Size size) {
    if (size.width <= 1 || size.height <= 1) return;
    final maxR = math.min(size.width, size.height) * 0.5;
    final clampedR = radius.clamp(0.0, maxR);
    final rect = Offset.zero & size;
    final rrect = RRect.fromRectAndRadius(
      rect.deflate(0.5),
      Radius.circular(math.max(0.0, clampedR - 0.5)),
    );

    final (topSpec, midSpec, bottomSpec) = switch ((mode, isDark, tinted)) {
      (_, _, true) => (0.48, 0.18, 0.12),
      (LiquidGlassMode.frosted, false, false) => (0.86, 0.30, 0.18),
      (LiquidGlassMode.frosted, true, false) => (0.24, 0.09, 0.05),
      (LiquidGlassMode.hybrid, false, false) => (0.94, 0.36, 0.24),
      (LiquidGlassMode.hybrid, true, false) => (0.34, 0.13, 0.09),
      (LiquidGlassMode.liquid, false, false) => (1.00, 0.44, 0.32),
      (LiquidGlassMode.liquid, true, false) => (0.44, 0.18, 0.14),
    };

    final rimPaint = Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.0
      ..shader = LinearGradient(
        begin: Alignment.topLeft,
        end: Alignment.bottomRight,
        colors: <Color>[
          Colors.white.withValues(alpha: topSpec),
          Colors.white.withValues(alpha: midSpec),
          Colors.white.withValues(alpha: bottomSpec),
        ],
        stops: const <double>[0.0, 0.45, 1.0],
      ).createShader(rect);

    canvas.drawRRect(rrect, rimPaint);

    // Whisper-quiet dark outer hairline in light mode so frosted pills stay
    // crisp against pure white surfaces.
    if (!isDark && !tinted) {
      final outerPaint = Paint()
        ..style = PaintingStyle.stroke
        ..strokeWidth = 0.6
        ..color = const Color(0xFF0F172A).withValues(alpha: 0.08);
      canvas.drawRRect(
        RRect.fromRectAndRadius(rect.deflate(0.3), Radius.circular(clampedR)),
        outerPaint,
      );
    }
  }

  @override
  bool shouldRepaint(covariant _SpecularRimPainter oldDelegate) {
    return oldDelegate.radius != radius ||
        oldDelegate.isDark != isDark ||
        oldDelegate.mode != mode ||
        oldDelegate.tinted != tinted;
  }
}

// ---------------------------------------------------------------------------
// 2. BryfoDesignSwitcherBar — Live 3-System Hot-Switcher Pill
// ---------------------------------------------------------------------------

/// Compact live switcher pill toggling between `Liquid Glass`, `MIUIX`, and
/// `MD3E` with design-system-native track and active indicator styling.
class BryfoDesignSwitcherBar extends StatelessWidget {
  const BryfoDesignSwitcherBar({
    super.key,
    required this.value,
    required this.onChanged,
    this.compact = false,
    this.strings,
  });

  final BryfoDesignSystem value;
  final ValueChanged<BryfoDesignSystem> onChanged;
  final bool compact;
  final AppStrings? strings;

  @override
  Widget build(BuildContext context) {
    final s = strings ?? AppStrings.maybeOf(context);
    return BryfoAdaptiveSegmented<BryfoDesignSystem>(
      compact: compact,
      value: value,
      onChanged: onChanged,
      options: <BryfoSegmentOption<BryfoDesignSystem>>[
        BryfoSegmentOption<BryfoDesignSystem>(
          value: BryfoDesignSystem.liquidGlass,
          label: s.designLiquidGlass,
          tooltip: s.designLiquidGlassDesc,
        ),
        BryfoSegmentOption<BryfoDesignSystem>(
          value: BryfoDesignSystem.miuix,
          label: s.designMiuix,
          tooltip: s.designMiuixDesc,
        ),
        BryfoSegmentOption<BryfoDesignSystem>(
          value: BryfoDesignSystem.md3e,
          label: s.designMd3e,
          tooltip: s.designMd3eDesc,
        ),
      ],
    );
  }
}

// ---------------------------------------------------------------------------
// 3. BryfoAdaptiveSwitch — Native Morphing Toggle
// ---------------------------------------------------------------------------

/// Toggle switch that morphs genuinely across the 3 flagship design systems:
/// - [BryfoDesignSystem.liquidGlass]: Sleek `46×26` translucent capsule.
/// - [BryfoDesignSystem.miuix]: HyperOS `48×28` SuperSwitch with Folme spring.
/// - [BryfoDesignSystem.md3e]: Android 16 `52×32` outlined switch with
///   oversized `24dp` thumb carrying a crisp checkmark when active.
class BryfoAdaptiveSwitch extends StatelessWidget {
  const BryfoAdaptiveSwitch({
    super.key,
    required this.value,
    required this.onChanged,
    this.semanticLabel,
  });

  final bool value;
  final ValueChanged<bool>? onChanged;
  final String? semanticLabel;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final enabled = onChanged != null;
    final system = c.designSystem;
    final duration = BryfoMotion.durationFor(system);
    final curve = BryfoMotion.curveFor(system);

    final (
      double trackW,
      double trackH,
      double thumbSize,
      double pad,
      Color trackColor,
      Border? trackBorder,
      Color thumbColor,
      List<BoxShadow>? thumbShadow,
      bool showCheck,
    ) = switch (system) {
      BryfoDesignSystem.liquidGlass => (
          46.0,
          26.0,
          20.0,
          3.0,
          value
              ? c.accent.withValues(alpha: isDark ? 0.90 : 0.92)
              : (isDark
                  ? Colors.white.withValues(alpha: 0.14)
                  : const Color(0x1F0F172A)),
          Border.all(
            color: value
                ? Colors.white.withValues(alpha: isDark ? 0.24 : 0.28)
                : (isDark
                    ? Colors.white.withValues(alpha: 0.16)
                    : const Color(0x1F0F172A)),
            width: 0.8,
          ),
          Colors.white,
          <BoxShadow>[
            BoxShadow(
              color: Colors.black.withValues(alpha: isDark ? 0.35 : 0.18),
              blurRadius: 4,
              offset: const Offset(0, 1),
            ),
          ],
          false,
        ),
      BryfoDesignSystem.miuix => (
          48.0,
          28.0,
          22.0,
          3.0,
          value
              ? c.accent
              : (isDark ? const Color(0xFF3A3A3D) : const Color(0xFFD8D8DC)),
          null,
          Colors.white,
          <BoxShadow>[
            BoxShadow(
              color: Colors.black.withValues(alpha: isDark ? 0.32 : 0.16),
              blurRadius: 3,
              offset: const Offset(0, 1),
            ),
          ],
          false,
        ),
      BryfoDesignSystem.md3e => (
          52.0,
          32.0,
          value ? 24.0 : 16.0,
          value ? 4.0 : 6.0,
          value ? c.accent : c.surfaceContainerHigh,
          value
              ? null
              : Border.all(
                  color: isDark
                      ? const Color(0xFF7B8196)
                      : const Color(0xFF6B7085),
                  width: 2.0,
                ),
          value
              ? c.accentForeground
              : (isDark
                  ? const Color(0xFFA8AEC2)
                  : const Color(0xFF555B6E)),
          null,
          value,
        ),
    };

    Widget control = AnimatedContainer(
      duration: duration,
      curve: Curves.easeOutCubic,
      width: trackW,
      height: trackH,
      padding: EdgeInsets.symmetric(horizontal: pad),
      decoration: BoxDecoration(
        color: trackColor,
        borderRadius: BorderRadius.circular(999),
        border: trackBorder,
      ),
      child: AnimatedAlign(
        duration: duration,
        curve: curve,
        alignment: value ? Alignment.centerRight : Alignment.centerLeft,
        child: AnimatedContainer(
          duration: duration,
          curve: Curves.easeOutCubic,
          width: thumbSize,
          height: thumbSize,
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: thumbColor,
            shape: BoxShape.circle,
            boxShadow: thumbShadow,
          ),
          child: showCheck
              ? Icon(
                  Icons.check_rounded,
                  size: 14,
                  color: c.accent,
                )
              : null,
        ),
      ),
    );

    if (!enabled) {
      control = Opacity(opacity: 0.45, child: control);
    }

    return Semantics(
      toggled: value,
      enabled: enabled,
      button: true,
      label: semanticLabel,
      child: InkWell(
        onTap: enabled ? () => onChanged!(!value) : null,
        borderRadius: BorderRadius.circular(999),
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: 4, horizontal: 2),
          child: control,
        ),
      ),
    );
  }
}

// ---------------------------------------------------------------------------
// 4. BryfoSegmentOption & BryfoAdaptiveSegmented — Shape-Morphing Segments
// ---------------------------------------------------------------------------

/// Option descriptor for [BryfoAdaptiveSegmented].
@immutable
class BryfoSegmentOption<T> {
  const BryfoSegmentOption({
    required this.value,
    required this.label,
    this.icon,
    this.tooltip,
  });

  final T value;
  final String label;
  final IconData? icon;
  final String? tooltip;
}

/// Segmented control that adapts authentically per [BryfoDesignSystem]:
/// - [BryfoDesignSystem.liquidGlass]: Quiet pill track with elevated active pill.
/// - [BryfoDesignSystem.miuix]: `14dp` soft container with `11dp` white pill.
/// - [BryfoDesignSystem.md3e]: Connected shape-morphing button group (`3dp` gap,
///   `999dp` outer / `8dp` inner corners, selected morphs to full `999dp` pill).
class BryfoAdaptiveSegmented<T> extends StatelessWidget {
  const BryfoAdaptiveSegmented({
    super.key,
    required this.options,
    required this.value,
    required this.onChanged,
    this.compact = true,
  });

  final List<BryfoSegmentOption<T>> options;
  final T value;
  final ValueChanged<T> onChanged;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final system = c.designSystem;
    final duration = BryfoMotion.durationFor(system);
    final curve = BryfoMotion.curveFor(system);
    final fontSize = compact ? 11.5 : 12.5;
    final height = compact ? 28.0 : 34.0;
    final hPad = compact ? 10.0 : 14.0;

    if (system == BryfoDesignSystem.md3e) {
      return Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          for (var i = 0; i < options.length; i++) ...[
            if (i > 0) const SizedBox(width: 3),
            _buildMd3eItem(
              c: c,
              option: options[i],
              index: i,
              count: options.length,
              selected: options[i].value == value,
              duration: duration,
              curve: curve,
              height: height,
              hPad: hPad,
              fontSize: fontSize,
            ),
          ],
        ],
      );
    }

    final isMiuix = system == BryfoDesignSystem.miuix;
    final trackRadius = isMiuix ? 14.0 : 999.0;
    final itemRadius = isMiuix ? 11.0 : 999.0;
    final trackColor = isMiuix
        ? c.surfaceContainer
        : (isDark
            ? Colors.white.withValues(alpha: 0.08)
            : Colors.black.withValues(alpha: 0.05));
    final activeBg = isMiuix
        ? c.surface
        : (isDark ? const Color(0xFF2B303E) : Colors.white);
    final activeFg = isMiuix ? c.accentSoftForeground : c.foreground;

    return Container(
      padding: const EdgeInsets.all(3),
      decoration: BoxDecoration(
        color: trackColor,
        borderRadius: BorderRadius.circular(trackRadius),
        border: isMiuix
            ? null
            : Border.all(
                color: isDark
                    ? Colors.white.withValues(alpha: 0.08)
                    : const Color(0x100F172A),
                width: 0.8,
              ),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          for (final opt in options)
            _buildPillItem(
              c: c,
              option: opt,
              selected: opt.value == value,
              duration: duration,
              curve: curve,
              itemRadius: itemRadius,
              activeBg: activeBg,
              activeFg: activeFg,
              height: height,
              hPad: hPad,
              fontSize: fontSize,
              isDark: isDark,
            ),
        ],
      ),
    );
  }

  Widget _buildPillItem({
    required BryfoColors c,
    required BryfoSegmentOption<T> option,
    required bool selected,
    required Duration duration,
    required Curve curve,
    required double itemRadius,
    required Color activeBg,
    required Color activeFg,
    required double height,
    required double hPad,
    required double fontSize,
    required bool isDark,
  }) {
    final radius = BorderRadius.circular(itemRadius);
    final fg = selected ? activeFg : c.muted;
    Widget item = Semantics(
      button: true,
      selected: selected,
      label: option.tooltip ?? option.label,
      child: InkWell(
        onTap: () => onChanged(option.value),
        borderRadius: radius,
        child: AnimatedContainer(
          duration: duration,
          curve: Curves.easeOutCubic,
          height: height,
          padding: EdgeInsets.symmetric(horizontal: hPad),
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: selected ? activeBg : Colors.transparent,
            borderRadius: radius,
            boxShadow: <BoxShadow>[
              BoxShadow(
                color: selected
                    ? Colors.black.withValues(alpha: isDark ? 0.30 : 0.08)
                    : Colors.transparent,
                blurRadius: 4,
                offset: const Offset(0, 1),
              ),
            ],
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (option.icon != null) ...[
                Icon(option.icon, size: compact ? 13 : 15, color: fg),
                const SizedBox(width: 4),
              ],
              Text(
                option.label,
                maxLines: 1,
                softWrap: false,
                style: TextStyle(
                  fontSize: fontSize,
                  fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
                  color: fg,
                  height: 1.1,
                ),
              ),
            ],
          ),
        ),
      ),
    );

    if (option.tooltip != null) {
      item = Tooltip(
        message: option.tooltip!,
        excludeFromSemantics: true,
        child: item,
      );
    }
    return item;
  }

  Widget _buildMd3eItem({
    required BryfoColors c,
    required BryfoSegmentOption<T> option,
    required int index,
    required int count,
    required bool selected,
    required Duration duration,
    required Curve curve,
    required double height,
    required double hPad,
    required double fontSize,
  }) {
    final BorderRadius radius;
    if (selected || count <= 1) {
      radius = BorderRadius.circular(999);
    } else if (index == 0) {
      radius = const BorderRadius.horizontal(
        left: Radius.circular(999),
        right: Radius.circular(8),
      );
    } else if (index == count - 1) {
      radius = const BorderRadius.horizontal(
        left: Radius.circular(8),
        right: Radius.circular(999),
      );
    } else {
      radius = BorderRadius.circular(8);
    }

    final fg = selected ? c.accentForeground : c.foreground;

    Widget item = Semantics(
      button: true,
      selected: selected,
      label: option.tooltip ?? option.label,
      child: InkWell(
        onTap: () => onChanged(option.value),
        borderRadius: radius,
        child: AnimatedContainer(
          duration: duration,
          curve: curve,
          height: height,
          padding: EdgeInsets.symmetric(horizontal: hPad),
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: selected ? c.accent : c.surfaceContainerHigh,
            borderRadius: radius,
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (option.icon != null) ...[
                Icon(option.icon, size: compact ? 13 : 15, color: fg),
                const SizedBox(width: 4),
              ],
              Text(
                option.label,
                maxLines: 1,
                softWrap: false,
                style: TextStyle(
                  fontSize: fontSize,
                  fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
                  color: fg,
                  height: 1.1,
                ),
              ),
            ],
          ),
        ),
      ),
    );

    if (option.tooltip != null) {
      item = Tooltip(
        message: option.tooltip!,
        excludeFromSemantics: true,
        child: item,
      );
    }
    return item;
  }
}

// ---------------------------------------------------------------------------
// 5. BryfoAdaptiveFab — Expressive Floating Action Button
// ---------------------------------------------------------------------------

/// Adaptive floating compose action button:
/// - [BryfoDesignSystem.liquidGlass]: `50×50` tinted [LiquidGlassSurface] orb.
/// - [BryfoDesignSystem.miuix]: `54×54` circular HyperOS FAB with Folme bounce.
/// - [BryfoDesignSystem.md3e]: `56×56` `18dp` rounded-square `tertiaryContainer`
///   FAB that morphs toward a circle (`28dp`) on press.
class BryfoAdaptiveFab extends StatefulWidget {
  const BryfoAdaptiveFab({
    super.key,
    required this.onPressed,
    this.icon = Icons.edit_outlined,
    this.tooltip,
    this.extendedLabel,
  });

  final VoidCallback? onPressed;
  final IconData icon;
  final String? tooltip;
  final String? extendedLabel;

  @override
  State<BryfoAdaptiveFab> createState() => _BryfoAdaptiveFabState();
}

class _BryfoAdaptiveFabState extends State<BryfoAdaptiveFab> {
  bool _pressed = false;

  void _setPressed(bool next) {
    if (_pressed == next) return;
    setState(() => _pressed = next);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final system = c.designSystem;
    final duration = BryfoMotion.durationFor(system);
    final curve = BryfoMotion.curveFor(system);
    final isExtended =
        widget.extendedLabel != null && widget.extendedLabel!.trim().isNotEmpty;
    final enabled = widget.onPressed != null;

    Widget contentRow(Color fg, {required double iconSize}) => Row(
          mainAxisSize: MainAxisSize.min,
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Icon(widget.icon, size: iconSize, color: fg),
            if (isExtended) ...[
              const SizedBox(width: 8),
              Text(
                widget.extendedLabel!,
                maxLines: 1,
                softWrap: false,
                style: TextStyle(
                  fontSize: 13.5,
                  fontWeight: FontWeight.w600,
                  color: fg,
                  height: 1.1,
                ),
              ),
            ],
          ],
        );

    Widget fab;
    switch (system) {
      case BryfoDesignSystem.liquidGlass:
        final tint = isDark ? const Color(0xFF2563EB) : c.accent;
        fab = AnimatedScale(
          scale: _pressed ? 0.92 : 1.0,
          duration: duration,
          curve: curve,
          child: LiquidGlassSurface(
            radius: 999,
            tintColor: tint,
            tintAlpha: 0.85,
            blurSigma: 18,
            padding: isExtended
                ? const EdgeInsets.symmetric(horizontal: 18)
                : EdgeInsets.zero,
            constraints: BoxConstraints(
              minWidth: 50,
              minHeight: 50,
              maxHeight: 50,
              maxWidth: isExtended ? 220 : 50,
            ),
            child: Center(
              widthFactor: 1.0,
              child: contentRow(Colors.white, iconSize: 22),
            ),
          ),
        );
      case BryfoDesignSystem.miuix:
        fab = AnimatedScale(
          scale: _pressed ? 0.90 : 1.0,
          duration: duration,
          curve: curve,
          child: Container(
            height: 54,
            width: isExtended ? null : 54,
            padding: isExtended
                ? const EdgeInsets.symmetric(horizontal: 20)
                : EdgeInsets.zero,
            alignment: Alignment.center,
            decoration: BoxDecoration(
              color: c.accent,
              borderRadius: BorderRadius.circular(999),
              boxShadow: <BoxShadow>[
                BoxShadow(
                  color: c.accent.withValues(alpha: isDark ? 0.36 : 0.30),
                  blurRadius: 16,
                  offset: const Offset(0, 6),
                ),
              ],
            ),
            child: contentRow(c.accentForeground, iconSize: 23),
          ),
        );
      case BryfoDesignSystem.md3e:
        final corner = _pressed ? 28.0 : 18.0;
        fab = AnimatedScale(
          scale: _pressed ? 0.95 : 1.0,
          duration: duration,
          curve: curve,
          child: AnimatedContainer(
            duration: duration,
            curve: curve,
            height: 56,
            width: isExtended ? null : 56,
            padding: isExtended
                ? const EdgeInsets.symmetric(horizontal: 20)
                : EdgeInsets.zero,
            alignment: Alignment.center,
            decoration: BoxDecoration(
              color: c.tertiaryContainer,
              borderRadius: BorderRadius.circular(corner),
              boxShadow: <BoxShadow>[
                BoxShadow(
                  color: c.shadowColor.withValues(alpha: isDark ? 0.45 : 0.16),
                  blurRadius: 14,
                  offset: const Offset(0, 6),
                ),
              ],
            ),
            child: contentRow(c.onTertiaryContainer, iconSize: 24),
          ),
        );
    }

    if (!enabled) {
      fab = Opacity(opacity: 0.48, child: fab);
    }

    Widget interactive = Semantics(
      button: true,
      enabled: enabled,
      label: widget.tooltip ?? widget.extendedLabel,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTapDown: enabled ? (_) => _setPressed(true) : null,
        onTapUp: enabled ? (_) => _setPressed(false) : null,
        onTapCancel: enabled ? () => _setPressed(false) : null,
        onTap: enabled ? widget.onPressed : null,
        child: fab,
      ),
    );

    if (widget.tooltip != null) {
      interactive = Tooltip(
        message: widget.tooltip!,
        excludeFromSemantics: true,
        child: interactive,
      );
    }

    return interactive;
  }
}

// ---------------------------------------------------------------------------
// 6. BryfoNavTabItem & BryfoAdaptiveBottomBar — Floating Mobile Dock
// ---------------------------------------------------------------------------

/// Navigation destination descriptor for [BryfoAdaptiveBottomBar].
@immutable
class BryfoNavTabItem {
  const BryfoNavTabItem({
    required this.id,
    required this.label,
    required this.icon,
    required this.activeIcon,
    this.badge = 0,
  });

  final String id;
  final String label;
  final IconData icon;
  final IconData activeIcon;
  final int badge;
}

/// Floating mobile bottom navigation bar paired with a detached Compose FAB.
///
/// - [BryfoDesignSystem.liquidGlass]: Frosted pill bar with lens active state.
/// - [BryfoDesignSystem.miuix]: Elevated white/OLED capsule dock with soft
///   HyperOS blue active pill.
/// - [BryfoDesignSystem.md3e]: Vibrant `primaryContainer` floating toolbar
///   where the active tab expands into a solid `accent` pill with label.
class BryfoAdaptiveBottomBar extends StatelessWidget {
  const BryfoAdaptiveBottomBar({
    super.key,
    required this.items,
    required this.activeId,
    required this.onSelect,
    this.onCompose,
    this.composeTooltip,
  });

  final List<BryfoNavTabItem> items;
  final String activeId;
  final ValueChanged<String> onSelect;
  final VoidCallback? onCompose;
  final String? composeTooltip;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final system = c.designSystem;
    final duration = BryfoMotion.durationFor(system);
    final curve = BryfoMotion.curveFor(system);

    final Widget bar = switch (system) {
      BryfoDesignSystem.liquidGlass => LiquidGlassSurface(
          radius: 30,
          elevated: true,
          padding: const EdgeInsets.all(4),
          child: SizedBox(
            height: 52,
            child: Row(
              children: [
                for (final item in items)
                  Expanded(
                    child: _buildGlassTab(
                      c: c,
                      item: item,
                      active: item.id == activeId,
                      isDark: isDark,
                      duration: duration,
                      curve: curve,
                    ),
                  ),
              ],
            ),
          ),
        ),
      BryfoDesignSystem.miuix => Container(
          height: 60,
          padding: const EdgeInsets.all(4),
          decoration: BoxDecoration(
            color: c.surface,
            borderRadius: BorderRadius.circular(28),
            border: isDark
                ? Border.all(
                    color: Colors.white.withValues(alpha: 0.08),
                    width: 0.8,
                  )
                : null,
            boxShadow: <BoxShadow>[
              BoxShadow(
                color: Colors.black.withValues(alpha: isDark ? 0.45 : 0.09),
                blurRadius: 22,
                offset: const Offset(0, 8),
              ),
              BoxShadow(
                color: Colors.black.withValues(alpha: isDark ? 0.25 : 0.04),
                blurRadius: 4,
                offset: const Offset(0, 1),
              ),
            ],
          ),
          child: Row(
            children: [
              for (final item in items)
                Expanded(
                  child: _buildMiuixTab(
                    c: c,
                    item: item,
                    active: item.id == activeId,
                    duration: duration,
                    curve: curve,
                  ),
                ),
            ],
          ),
        ),
      BryfoDesignSystem.md3e => Container(
          height: 58,
          padding: const EdgeInsets.all(5),
          decoration: BoxDecoration(
            color: c.accentSoft,
            borderRadius: BorderRadius.circular(999),
            boxShadow: <BoxShadow>[
              BoxShadow(
                color: c.shadowColor.withValues(alpha: isDark ? 0.46 : 0.14),
                blurRadius: 18,
                offset: const Offset(0, 6),
              ),
            ],
          ),
          child: Row(
            children: [
              for (final item in items)
                Expanded(
                  flex: item.id == activeId ? 2 : 1,
                  child: _buildMd3eTab(
                    c: c,
                    item: item,
                    active: item.id == activeId,
                    duration: duration,
                    curve: curve,
                  ),
                ),
            ],
          ),
        ),
    };

    return SafeArea(
      top: false,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(14, 6, 14, 10),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.center,
          children: [
            Expanded(child: bar),
            if (onCompose != null) ...[
              SizedBox(width: system == BryfoDesignSystem.md3e ? 12 : 10),
              BryfoAdaptiveFab(
                onPressed: onCompose,
                tooltip: composeTooltip,
              ),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildGlassTab({
    required BryfoColors c,
    required BryfoNavTabItem item,
    required bool active,
    required bool isDark,
    required Duration duration,
    required Curve curve,
  }) {
    final fg = active ? c.foreground : c.muted;
    return Semantics(
      button: true,
      selected: active,
      label: item.label,
      child: InkWell(
        onTap: () => onSelect(item.id),
        borderRadius: BorderRadius.circular(26),
        child: AnimatedContainer(
          duration: duration,
          curve: curve,
          decoration: BoxDecoration(
            color: active
                ? (isDark
                    ? Colors.white.withValues(alpha: 0.16)
                    : Colors.black.withValues(alpha: 0.065))
                : Colors.transparent,
            borderRadius: BorderRadius.circular(26),
            border: active
                ? Border.all(
                    color: isDark
                        ? Colors.white.withValues(alpha: 0.14)
                        : Colors.white.withValues(alpha: 0.65),
                    width: 0.7,
                  )
                : null,
          ),
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              _BadgeIcon(
                icon: active ? item.activeIcon : item.icon,
                color: fg,
                size: 20,
                badge: item.badge,
                dangerBg: c.danger,
                dangerFg: c.dangerForeground,
              ),
              const SizedBox(height: 2),
              Text(
                item.label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: BryfoTypography.minFontSize,
                  fontWeight: active ? FontWeight.w600 : FontWeight.w500,
                  color: fg,
                  height: 1.05,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildMiuixTab({
    required BryfoColors c,
    required BryfoNavTabItem item,
    required bool active,
    required Duration duration,
    required Curve curve,
  }) {
    final fg = active ? c.accentSoftForeground : c.muted;
    return Semantics(
      button: true,
      selected: active,
      label: item.label,
      child: InkWell(
        onTap: () => onSelect(item.id),
        borderRadius: BorderRadius.circular(22),
        child: AnimatedContainer(
          duration: duration,
          curve: curve,
          decoration: BoxDecoration(
            color: active ? c.accentSoft : Colors.transparent,
            borderRadius: BorderRadius.circular(22),
          ),
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              _BadgeIcon(
                icon: active ? item.activeIcon : item.icon,
                color: fg,
                size: 21,
                badge: item.badge,
                dangerBg: c.danger,
                dangerFg: c.dangerForeground,
              ),
              const SizedBox(height: 2),
              Text(
                item.label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: BryfoTypography.minFontSize,
                  fontWeight: active ? FontWeight.w600 : FontWeight.w500,
                  color: fg,
                  height: 1.05,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildMd3eTab({
    required BryfoColors c,
    required BryfoNavTabItem item,
    required bool active,
    required Duration duration,
    required Curve curve,
  }) {
    final fg = active ? c.accentForeground : c.accentSoftForeground;
    return Semantics(
      button: true,
      selected: active,
      label: item.label,
      child: InkWell(
        onTap: () => onSelect(item.id),
        borderRadius: BorderRadius.circular(999),
        child: AnimatedContainer(
          duration: duration,
          curve: curve,
          height: double.infinity,
          padding: EdgeInsets.symmetric(horizontal: active ? 12 : 4),
          decoration: BoxDecoration(
            color: active ? c.accent : Colors.transparent,
            borderRadius: BorderRadius.circular(999),
          ),
          child: Row(
            mainAxisAlignment: MainAxisAlignment.center,
            mainAxisSize: MainAxisSize.min,
            children: [
              _BadgeIcon(
                icon: active ? item.activeIcon : item.icon,
                color: fg,
                size: 21,
                badge: item.badge,
                dangerBg: c.danger,
                dangerFg: c.dangerForeground,
              ),
              if (active) ...[
                const SizedBox(width: 6),
                Flexible(
                  child: Text(
                    item.label,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 12.5,
                      fontWeight: FontWeight.w700,
                      color: fg,
                      height: 1.1,
                    ),
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}

class _BadgeIcon extends StatelessWidget {
  const _BadgeIcon({
    required this.icon,
    required this.color,
    required this.size,
    required this.badge,
    required this.dangerBg,
    required this.dangerFg,
  });

  final IconData icon;
  final Color color;
  final double size;
  final int badge;
  final Color dangerBg;
  final Color dangerFg;

  @override
  Widget build(BuildContext context) {
    if (badge <= 0) {
      return Icon(icon, size: size, color: color);
    }

    final display = badge > 99 ? '99+' : '$badge';
    return Stack(
      clipBehavior: Clip.none,
      children: [
        Icon(icon, size: size, color: color),
        Positioned(
          top: -5,
          right: -10,
          child: Container(
            constraints: const BoxConstraints(minWidth: 16, minHeight: 16),
            padding: const EdgeInsets.symmetric(horizontal: 4),
            alignment: Alignment.center,
            decoration: BoxDecoration(
              color: dangerBg,
              borderRadius: BorderRadius.circular(999),
            ),
            child: Text(
              display,
              maxLines: 1,
              style: TextStyle(
                fontSize: BryfoTypography.minFontSize,
                fontWeight: FontWeight.w700,
                color: dangerFg,
                height: 1.0,
                fontFeatures: BryfoTypography.tabularNums,
              ),
            ),
          ),
        ),
      ],
    );
  }
}

// ---------------------------------------------------------------------------
// 7. BryfoToolbarAction & BryfoAdaptiveActionBar — Reading Floating Toolbar
// ---------------------------------------------------------------------------

/// Action item descriptor for [BryfoAdaptiveActionBar].
@immutable
class BryfoToolbarAction {
  const BryfoToolbarAction({
    required this.icon,
    required this.tooltip,
    required this.onPressed,
    this.active = false,
    this.destructive = false,
  });

  final IconData icon;
  final String tooltip;
  final VoidCallback? onPressed;
  final bool active;
  final bool destructive;
}

/// Adaptive reading toolbar action cluster:
/// - [BryfoDesignSystem.liquidGlass]: Compact floating [LiquidGlassSurface]
///   pill housing icon buttons with hairline dividers.
/// - [BryfoDesignSystem.miuix]: Borderless `12dp` rounded `surfaceContainer`
///   icon buttons spaced neatly in a row.
/// - [BryfoDesignSystem.md3e]: Floating pill toolbar containing `3dp`-gap
///   connected shape-morphing buttons.
class BryfoAdaptiveActionBar extends StatelessWidget {
  const BryfoAdaptiveActionBar({
    super.key,
    required this.actions,
    this.trailing = const <Widget>[],
  });

  final List<BryfoToolbarAction> actions;
  final List<Widget> trailing;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final system = c.designSystem;
    final duration = BryfoMotion.durationFor(system);
    final curve = BryfoMotion.curveFor(system);

    final Widget cluster = switch (system) {
      BryfoDesignSystem.liquidGlass => LiquidGlassSurface(
          radius: 999,
          elevated: true,
          padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 3),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              for (var i = 0; i < actions.length; i++) ...[
                if (i > 0)
                  Container(
                    width: 1,
                    height: 16,
                    margin: const EdgeInsets.symmetric(horizontal: 1),
                    color: c.separator,
                  ),
                _buildGlassButton(c, actions[i], duration, curve),
              ],
            ],
          ),
        ),
      BryfoDesignSystem.miuix => Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            for (var i = 0; i < actions.length; i++) ...[
              if (i > 0) const SizedBox(width: 6),
              _buildMiuixButton(c, actions[i], duration, curve),
            ],
          ],
        ),
      BryfoDesignSystem.md3e => Container(
          padding: const EdgeInsets.all(4),
          decoration: BoxDecoration(
            color: c.surfaceContainer,
            borderRadius: BorderRadius.circular(999),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              for (var i = 0; i < actions.length; i++) ...[
                if (i > 0) const SizedBox(width: 3),
                _buildMd3eButton(
                  c: c,
                  action: actions[i],
                  index: i,
                  count: actions.length,
                  duration: duration,
                  curve: curve,
                ),
              ],
            ],
          ),
        ),
    };

    if (trailing.isEmpty) return cluster;

    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        cluster,
        const SizedBox(width: 6),
        ...trailing,
      ],
    );
  }

  Widget _buildGlassButton(
    BryfoColors c,
    BryfoToolbarAction action,
    Duration duration,
    Curve curve,
  ) {
    final enabled = action.onPressed != null;
    final bg = action.active ? c.accentSoft : Colors.transparent;
    final fg = !enabled
        ? c.muted.withValues(alpha: 0.45)
        : action.active
            ? c.accentSoftForeground
            : action.destructive
                ? c.danger
                : c.foreground;

    return _wrapAction(
      action: action,
      radius: BorderRadius.circular(999),
      child: AnimatedContainer(
        duration: duration,
        curve: curve,
        width: 36,
        height: 36,
        alignment: Alignment.center,
        decoration: BoxDecoration(
          color: bg,
          borderRadius: BorderRadius.circular(999),
        ),
        child: Icon(action.icon, size: 19, color: fg),
      ),
    );
  }

  Widget _buildMiuixButton(
    BryfoColors c,
    BryfoToolbarAction action,
    Duration duration,
    Curve curve,
  ) {
    final enabled = action.onPressed != null;
    final bg = action.active
        ? c.accentSoft
        : action.destructive
            ? c.dangerSoft
            : c.surfaceContainer;
    final fg = !enabled
        ? c.muted.withValues(alpha: 0.45)
        : action.active
            ? c.accentSoftForeground
            : action.destructive
                ? c.dangerSoftForeground
                : c.foreground;
    final shape = ContinuousRectangleBorder(
      borderRadius: BorderRadius.circular(12.0 * 1.15),
    );

    return _wrapAction(
      action: action,
      radius: BorderRadius.circular(12),
      child: AnimatedContainer(
        duration: duration,
        curve: curve,
        width: 38,
        height: 38,
        alignment: Alignment.center,
        decoration: ShapeDecoration(
          color: bg,
          shape: shape,
        ),
        child: Icon(action.icon, size: 19, color: fg),
      ),
    );
  }

  Widget _buildMd3eButton({
    required BryfoColors c,
    required BryfoToolbarAction action,
    required int index,
    required int count,
    required Duration duration,
    required Curve curve,
  }) {
    final enabled = action.onPressed != null;
    final BorderRadius radius;
    if (action.active || count <= 1) {
      radius = BorderRadius.circular(999);
    } else if (index == 0) {
      radius = const BorderRadius.horizontal(
        left: Radius.circular(999),
        right: Radius.circular(8),
      );
    } else if (index == count - 1) {
      radius = const BorderRadius.horizontal(
        left: Radius.circular(8),
        right: Radius.circular(999),
      );
    } else {
      radius = BorderRadius.circular(8);
    }

    final bg = action.active
        ? c.accent
        : action.destructive
            ? c.dangerSoft
            : c.surfaceContainerHigh;
    final fg = !enabled
        ? c.muted.withValues(alpha: 0.45)
        : action.active
            ? c.accentForeground
            : action.destructive
                ? c.dangerSoftForeground
                : c.foreground;

    return _wrapAction(
      action: action,
      radius: radius,
      child: AnimatedContainer(
        duration: duration,
        curve: curve,
        width: 38,
        height: 36,
        alignment: Alignment.center,
        decoration: BoxDecoration(
          color: bg,
          borderRadius: radius,
        ),
        child: Icon(action.icon, size: 19, color: fg),
      ),
    );
  }

  Widget _wrapAction({
    required BryfoToolbarAction action,
    required BorderRadius radius,
    required Widget child,
  }) {
    return Semantics(
      button: true,
      enabled: action.onPressed != null,
      label: action.tooltip,
      child: Tooltip(
        message: action.tooltip,
        excludeFromSemantics: true,
        child: InkWell(
          onTap: action.onPressed,
          borderRadius: radius,
          child: child,
        ),
      ),
    );
  }
}
