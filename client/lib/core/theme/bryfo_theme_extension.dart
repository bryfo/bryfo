import 'dart:ui' show lerpDouble;

import 'package:material_ui/material_ui.dart';

import 'bryfo_design_system.dart';

/// Semantic design token extension for Bryfo's 5 skins x light/dark modes.
///
/// Mirrors the CSS custom properties in `web/src/styles/index.css` and usage
/// rules in `DESIGN.md`.
@immutable
class BryfoColors extends ThemeExtension<BryfoColors> {
  const BryfoColors({
    required this.background,
    required this.foreground,
    required this.surface,
    required this.surfaceSecondary,
    required this.surfaceTertiary,
    required this.overlay,
    required this.muted,
    required this.defaultFill,
    required this.accent,
    required this.accentForeground,
    required this.accentSoft,
    required this.accentSoftForeground,
    required this.danger,
    required this.dangerForeground,
    required this.dangerSoft,
    required this.dangerSoftForeground,
    required this.success,
    required this.successForeground,
    required this.successSoft,
    required this.successSoftForeground,
    required this.warning,
    required this.warningForeground,
    required this.warningSoft,
    required this.warningSoftForeground,
    required this.fieldBackground,
    required this.fieldBorder,
    required this.border,
    required this.separator,
    required this.focus,
    required this.activePillBg,
    required this.activePillBorder,
    required this.borderWidth,
    required this.radius,
    required this.buttonRadius,
    required this.cardRadius,
    required this.useHardShadow,
    required this.useGlassBlur,
    required this.glassBlur,
    required this.ambientGradientColors,
    required this.shadowColor,
    this.designSystem = BryfoDesignSystem.liquidGlass,
    this.liquidGlassMode = LiquidGlassMode.frosted,
    this.surfaceContainer = const Color(0xFFF0F1F4),
    this.surfaceContainerHigh = const Color(0xFFE6E8EE),
    this.tertiaryContainer = const Color(0xFFEAF2FF),
    this.onTertiaryContainer = const Color(0xFF1D4ED8),
    this.panelRadius = 22.0,
    this.fabRadius = 999.0,
    this.borderlessCards = false,
    this.useConnectedCards = false,
  });

  final Color background;
  final Color foreground;
  final Color surface;
  final Color surfaceSecondary;
  final Color surfaceTertiary;
  final Color overlay;
  final Color muted;
  final Color defaultFill;
  final Color accent;
  final Color accentForeground;
  final Color accentSoft;
  final Color accentSoftForeground;
  final Color danger;
  final Color dangerForeground;
  final Color dangerSoft;
  final Color dangerSoftForeground;
  final Color success;
  final Color successForeground;
  final Color successSoft;
  final Color successSoftForeground;
  final Color warning;
  final Color warningForeground;
  final Color warningSoft;
  final Color warningSoftForeground;
  final Color fieldBackground;
  final Color fieldBorder;
  final Color border;
  final Color separator;
  final Color focus;
  final Color activePillBg;
  final Color activePillBorder;

  /// Structural border width: `1.5` for `contrast`, `1.0` for all other skins.
  final double borderWidth;

  /// Base corner radius: `0.0` for `brutalism`, `10.0`-`12.0` otherwise.
  final double radius;

  /// Button corner radius: `0.0` for `brutalism`, `8.0` otherwise.
  final double buttonRadius;

  /// Card/dialog corner radius: `0.0` for `brutalism`, `12.0` otherwise.
  final double cardRadius;

  /// True for `brutalism` skin (4px hard offset shadow).
  final bool useHardShadow;

  /// True for `glass` skin (backdrop blur + radial ambient tint).
  final bool useGlassBlur;

  /// Backdrop blur sigma used when [useGlassBlur] is true.
  final double glassBlur;

  /// Ambient background gradient stop colors for `glass` (empty otherwise).
  final List<Color> ambientGradientColors;

  /// Shadow color used for overlays / hard offset shadows.
  final Color shadowColor;

  /// Active flagship design system token identity.
  final BryfoDesignSystem designSystem;

  /// Active optical profile when [designSystem] is [BryfoDesignSystem.liquidGlass].
  final LiquidGlassMode liquidGlassMode;

  /// Tonal container surface used for grouped lists, pills, and cards.
  final Color surfaceContainer;

  /// Elevated tonal container surface for pressed/selected states.
  final Color surfaceContainerHigh;

  /// Expressive tertiary container fill (used prominently in MD3E).
  final Color tertiaryContainer;

  /// Foreground color rendered atop [tertiaryContainer].
  final Color onTertiaryContainer;

  /// Outer workspace panel/sheet corner radius.
  final double panelRadius;

  /// Floating action button corner radius (`999` pill vs `18` squircle).
  final double fabRadius;

  /// When true, cards rely on tonal separation instead of hairline strokes.
  final bool borderlessCards;

  /// When true, grouped cards share connected inner radii (MD3E style).
  final bool useConnectedCards;

  /// Returns a semantic border matching the current skin's structural stroke.
  BorderSide structuralBorder([Color? color]) =>
      BorderSide(color: color ?? border, width: borderWidth);

  /// Secondary surface border: softened `1px` outline even in `contrast` skin
  /// to prevent nested heavy borders (`DESIGN.md` rule).
  BorderSide secondaryBorder() => BorderSide(
        color: borderWidth > 1.0 ? border.withValues(alpha: 0.32) : border,
        width: 1.0,
      );

  /// Optional hard-offset box shadow for `brutalism`, empty list otherwise.
  List<BoxShadow> get overlayShadows {
    if (useHardShadow) {
      return [
        BoxShadow(
          color: shadowColor,
          offset: const Offset(4, 4),
          blurRadius: 0,
          spreadRadius: 0,
        ),
      ];
    }
    return const [];
  }

  /// Resolves a contrast-safe custom label tag style (`.bryfo-label-tag`).
  ({Color background, Color border, Color foreground}) labelTagColors(
    Color tone,
    Brightness brightness,
  ) {
    final isDark = brightness == Brightness.dark;
    final opaqueSurface = Color.alphaBlend(surface, background);
    return (
      background: Color.lerp(opaqueSurface, tone, isDark ? 0.18 : 0.12)!,
      border: tone.withValues(alpha: isDark ? 0.36 : 0.28),
      foreground: Color.lerp(foreground, tone, isDark ? 0.58 : 0.48)!,
    );
  }

  @override
  BryfoColors copyWith({
    Color? background,
    Color? foreground,
    Color? surface,
    Color? surfaceSecondary,
    Color? surfaceTertiary,
    Color? overlay,
    Color? muted,
    Color? defaultFill,
    Color? accent,
    Color? accentForeground,
    Color? accentSoft,
    Color? accentSoftForeground,
    Color? danger,
    Color? dangerForeground,
    Color? dangerSoft,
    Color? dangerSoftForeground,
    Color? success,
    Color? successForeground,
    Color? successSoft,
    Color? successSoftForeground,
    Color? warning,
    Color? warningForeground,
    Color? warningSoft,
    Color? warningSoftForeground,
    Color? fieldBackground,
    Color? fieldBorder,
    Color? border,
    Color? separator,
    Color? focus,
    Color? activePillBg,
    Color? activePillBorder,
    double? borderWidth,
    double? radius,
    double? buttonRadius,
    double? cardRadius,
    bool? useHardShadow,
    bool? useGlassBlur,
    double? glassBlur,
    List<Color>? ambientGradientColors,
    Color? shadowColor,
    BryfoDesignSystem? designSystem,
    LiquidGlassMode? liquidGlassMode,
    Color? surfaceContainer,
    Color? surfaceContainerHigh,
    Color? tertiaryContainer,
    Color? onTertiaryContainer,
    double? panelRadius,
    double? fabRadius,
    bool? borderlessCards,
    bool? useConnectedCards,
  }) {
    return BryfoColors(
      background: background ?? this.background,
      foreground: foreground ?? this.foreground,
      surface: surface ?? this.surface,
      surfaceSecondary: surfaceSecondary ?? this.surfaceSecondary,
      surfaceTertiary: surfaceTertiary ?? this.surfaceTertiary,
      overlay: overlay ?? this.overlay,
      muted: muted ?? this.muted,
      defaultFill: defaultFill ?? this.defaultFill,
      accent: accent ?? this.accent,
      accentForeground: accentForeground ?? this.accentForeground,
      accentSoft: accentSoft ?? this.accentSoft,
      accentSoftForeground: accentSoftForeground ?? this.accentSoftForeground,
      danger: danger ?? this.danger,
      dangerForeground: dangerForeground ?? this.dangerForeground,
      dangerSoft: dangerSoft ?? this.dangerSoft,
      dangerSoftForeground: dangerSoftForeground ?? this.dangerSoftForeground,
      success: success ?? this.success,
      successForeground: successForeground ?? this.successForeground,
      successSoft: successSoft ?? this.successSoft,
      successSoftForeground:
          successSoftForeground ?? this.successSoftForeground,
      warning: warning ?? this.warning,
      warningForeground: warningForeground ?? this.warningForeground,
      warningSoft: warningSoft ?? this.warningSoft,
      warningSoftForeground:
          warningSoftForeground ?? this.warningSoftForeground,
      fieldBackground: fieldBackground ?? this.fieldBackground,
      fieldBorder: fieldBorder ?? this.fieldBorder,
      border: border ?? this.border,
      separator: separator ?? this.separator,
      focus: focus ?? this.focus,
      activePillBg: activePillBg ?? this.activePillBg,
      activePillBorder: activePillBorder ?? this.activePillBorder,
      borderWidth: borderWidth ?? this.borderWidth,
      radius: radius ?? this.radius,
      buttonRadius: buttonRadius ?? this.buttonRadius,
      cardRadius: cardRadius ?? this.cardRadius,
      useHardShadow: useHardShadow ?? this.useHardShadow,
      useGlassBlur: useGlassBlur ?? this.useGlassBlur,
      glassBlur: glassBlur ?? this.glassBlur,
      ambientGradientColors:
          ambientGradientColors ?? this.ambientGradientColors,
      shadowColor: shadowColor ?? this.shadowColor,
      designSystem: designSystem ?? this.designSystem,
      liquidGlassMode: liquidGlassMode ?? this.liquidGlassMode,
      surfaceContainer: surfaceContainer ?? this.surfaceContainer,
      surfaceContainerHigh: surfaceContainerHigh ?? this.surfaceContainerHigh,
      tertiaryContainer: tertiaryContainer ?? this.tertiaryContainer,
      onTertiaryContainer: onTertiaryContainer ?? this.onTertiaryContainer,
      panelRadius: panelRadius ?? this.panelRadius,
      fabRadius: fabRadius ?? this.fabRadius,
      borderlessCards: borderlessCards ?? this.borderlessCards,
      useConnectedCards: useConnectedCards ?? this.useConnectedCards,
    );
  }

  @override
  BryfoColors lerp(covariant BryfoColors? other, double t) {
    if (other == null) return this;
    final lerpAmbient = t < 0.5
        ? ambientGradientColors
        : other.ambientGradientColors;
    return BryfoColors(
      background: Color.lerp(background, other.background, t)!,
      foreground: Color.lerp(foreground, other.foreground, t)!,
      surface: Color.lerp(surface, other.surface, t)!,
      surfaceSecondary:
          Color.lerp(surfaceSecondary, other.surfaceSecondary, t)!,
      surfaceTertiary: Color.lerp(surfaceTertiary, other.surfaceTertiary, t)!,
      overlay: Color.lerp(overlay, other.overlay, t)!,
      muted: Color.lerp(muted, other.muted, t)!,
      defaultFill: Color.lerp(defaultFill, other.defaultFill, t)!,
      accent: Color.lerp(accent, other.accent, t)!,
      accentForeground:
          Color.lerp(accentForeground, other.accentForeground, t)!,
      accentSoft: Color.lerp(accentSoft, other.accentSoft, t)!,
      accentSoftForeground:
          Color.lerp(accentSoftForeground, other.accentSoftForeground, t)!,
      danger: Color.lerp(danger, other.danger, t)!,
      dangerForeground:
          Color.lerp(dangerForeground, other.dangerForeground, t)!,
      dangerSoft: Color.lerp(dangerSoft, other.dangerSoft, t)!,
      dangerSoftForeground:
          Color.lerp(dangerSoftForeground, other.dangerSoftForeground, t)!,
      success: Color.lerp(success, other.success, t)!,
      successForeground:
          Color.lerp(successForeground, other.successForeground, t)!,
      successSoft: Color.lerp(successSoft, other.successSoft, t)!,
      successSoftForeground:
          Color.lerp(successSoftForeground, other.successSoftForeground, t)!,
      warning: Color.lerp(warning, other.warning, t)!,
      warningForeground:
          Color.lerp(warningForeground, other.warningForeground, t)!,
      warningSoft: Color.lerp(warningSoft, other.warningSoft, t)!,
      warningSoftForeground:
          Color.lerp(warningSoftForeground, other.warningSoftForeground, t)!,
      fieldBackground: Color.lerp(fieldBackground, other.fieldBackground, t)!,
      fieldBorder: Color.lerp(fieldBorder, other.fieldBorder, t)!,
      border: Color.lerp(border, other.border, t)!,
      separator: Color.lerp(separator, other.separator, t)!,
      focus: Color.lerp(focus, other.focus, t)!,
      activePillBg: Color.lerp(activePillBg, other.activePillBg, t)!,
      activePillBorder:
          Color.lerp(activePillBorder, other.activePillBorder, t)!,
      borderWidth: lerpDouble(borderWidth, other.borderWidth, t)!,
      radius: lerpDouble(radius, other.radius, t)!,
      buttonRadius: lerpDouble(buttonRadius, other.buttonRadius, t)!,
      cardRadius: lerpDouble(cardRadius, other.cardRadius, t)!,
      useHardShadow: t < 0.5 ? useHardShadow : other.useHardShadow,
      useGlassBlur: t < 0.5 ? useGlassBlur : other.useGlassBlur,
      glassBlur: lerpDouble(glassBlur, other.glassBlur, t)!,
      ambientGradientColors: lerpAmbient,
      shadowColor: Color.lerp(shadowColor, other.shadowColor, t)!,
      designSystem: t < 0.5 ? designSystem : other.designSystem,
      liquidGlassMode: t < 0.5 ? liquidGlassMode : other.liquidGlassMode,
      surfaceContainer:
          Color.lerp(surfaceContainer, other.surfaceContainer, t)!,
      surfaceContainerHigh:
          Color.lerp(surfaceContainerHigh, other.surfaceContainerHigh, t)!,
      tertiaryContainer:
          Color.lerp(tertiaryContainer, other.tertiaryContainer, t)!,
      onTertiaryContainer:
          Color.lerp(onTertiaryContainer, other.onTertiaryContainer, t)!,
      panelRadius: lerpDouble(panelRadius, other.panelRadius, t)!,
      fabRadius: lerpDouble(fabRadius, other.fabRadius, t)!,
      borderlessCards: t < 0.5 ? borderlessCards : other.borderlessCards,
      useConnectedCards: t < 0.5 ? useConnectedCards : other.useConnectedCards,
    );
  }
}
