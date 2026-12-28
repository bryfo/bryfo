import 'package:material_ui/material_ui.dart';

import 'bryfo_skin.dart';
import 'bryfo_theme_extension.dart';

/// Typography helpers enforcing Bryfo's >= 11px minimum and `tabular-nums` rules.
abstract final class BryfoTypography {
  /// Minimum allowed font size across the entire Bryfo client.
  static const double minFontSize = 11.0;

  /// Monospace fallback stack aligned with `Geist Mono Variable`.
  static const List<String> monoFontFallback = <String>[
    'Geist Mono',
    'SFMono-Regular',
    'Menlo',
    'Consolas',
    'Liberation Mono',
    'monospace',
  ];

  /// Enables aligned tabular digits for counters, sizes, OTPs, and timestamps.
  static const List<FontFeature> tabularNums = <FontFeature>[
    FontFeature.tabularFigures(),
  ];

  /// Unread thread subject: 13px semibold in `--foreground`.
  static TextStyle threadSubjectUnread(BryfoColors c) => TextStyle(
        fontSize: 13.0,
        height: 1.35,
        fontWeight: FontWeight.w600,
        color: c.foreground,
      );

  /// Read thread subject: 13px regular in `--foreground`.
  static TextStyle threadSubjectRead(BryfoColors c) => TextStyle(
        fontSize: 13.0,
        height: 1.35,
        fontWeight: FontWeight.w400,
        color: c.foreground,
      );

  /// Thread snippet preview: 12px regular in `--muted`.
  static TextStyle threadSnippet(BryfoColors c) => TextStyle(
        fontSize: 12.0,
        height: 1.4,
        fontWeight: FontWeight.w400,
        color: c.muted,
      );

  /// Metadata caption (timestamps, byte counts, shortcuts): 11px tabular-nums.
  static TextStyle metaCaption(BryfoColors c, {Color? color}) => TextStyle(
        fontSize: minFontSize,
        height: 1.25,
        fontWeight: FontWeight.w500,
        color: color ?? c.muted,
        fontFeatures: tabularNums,
      );

  /// Monospace tabular style for OTP pills, fingerprints, and code badges.
  static TextStyle monoMeta(
    BryfoColors c, {
    double fontSize = minFontSize,
    FontWeight fontWeight = FontWeight.w600,
    Color? color,
  }) =>
      TextStyle(
        fontFamily: 'monospace',
        fontFamilyFallback: monoFontFallback,
        fontSize: fontSize < minFontSize ? minFontSize : fontSize,
        height: 1.2,
        fontWeight: fontWeight,
        color: color ?? c.foreground,
        fontFeatures: tabularNums,
      );
}

/// Builds complete Material 3 [ThemeData] for all 5 Bryfo skins x light/dark.
abstract final class BryfoThemes {
  /// Returns the exact [BryfoColors] token set for [skin] and [brightness].
  static BryfoColors colorsFor(BryfoSkin skin, Brightness brightness) {
    final isDark = brightness == Brightness.dark;
    return switch ((skin, isDark)) {
      (BryfoSkin.contrast, false) => _contrastLight,
      (BryfoSkin.contrast, true) => _contrastDark,
      (BryfoSkin.standard, false) => _standardLight,
      (BryfoSkin.standard, true) => _standardDark,
      (BryfoSkin.glass, false) => _glassLight,
      (BryfoSkin.glass, true) => _glassDark,
      (BryfoSkin.mouve, false) => _mouveLight,
      (BryfoSkin.mouve, true) => _mouveDark,
      (BryfoSkin.brutalism, false) => _brutalismLight,
      (BryfoSkin.brutalism, true) => _brutalismDark,
    };
  }

  /// Convenience swatch color representing each skin in the skin picker.
  static Color swatchColor(BryfoSkin skin, Brightness brightness) {
    final c = colorsFor(skin, brightness);
    return c.accent;
  }

  /// Builds a fully configured [ThemeData] for the given [skin] and [brightness].
  static ThemeData build(BryfoSkin skin, Brightness brightness) {
    final c = colorsFor(skin, brightness);
    final isDark = brightness == Brightness.dark;

    final colorScheme = ColorScheme(
      brightness: brightness,
      primary: c.accent,
      onPrimary: c.accentForeground,
      primaryContainer: c.accentSoft,
      onPrimaryContainer: c.accentSoftForeground,
      secondary: c.surfaceSecondary,
      onSecondary: c.foreground,
      secondaryContainer: c.surfaceTertiary,
      onSecondaryContainer: c.foreground,
      tertiary: c.success,
      onTertiary: c.successForeground,
      error: c.danger,
      onError: c.dangerForeground,
      errorContainer: c.dangerSoft,
      onErrorContainer: c.dangerSoftForeground,
      surface: c.surface,
      onSurface: c.foreground,
      onSurfaceVariant: c.muted,
      outline: c.border,
      outlineVariant: c.separator,
      shadow: c.shadowColor,
      scrim: Colors.black.withValues(alpha: isDark ? 0.6 : 0.45),
      inverseSurface: c.foreground,
      onInverseSurface: c.background,
      inversePrimary: c.accent,
      surfaceContainerLowest: c.background,
      surfaceContainerLow: c.surface,
      surfaceContainer: c.surfaceSecondary,
      surfaceContainerHigh: c.surfaceTertiary,
      surfaceContainerHighest: c.defaultFill,
    );

    final baseText =
        (isDark ? Typography.material2021().white : Typography.material2021().black)
            .apply(bodyColor: c.foreground, displayColor: c.foreground);

    TextStyle clampStyle(TextStyle? style, double fallbackSize) {
      final s = style ?? TextStyle(fontSize: fallbackSize, color: c.foreground);
      final rawSize = s.fontSize ?? fallbackSize;
      return s.copyWith(
        fontSize: rawSize < BryfoTypography.minFontSize
            ? BryfoTypography.minFontSize
            : rawSize,
      );
    }

    final textTheme = baseText.copyWith(
      displayLarge: clampStyle(baseText.displayLarge, 32),
      displayMedium: clampStyle(baseText.displayMedium, 28),
      displaySmall: clampStyle(baseText.displaySmall, 24),
      headlineLarge: clampStyle(baseText.headlineLarge, 22),
      headlineMedium: clampStyle(baseText.headlineMedium, 20),
      headlineSmall: clampStyle(baseText.headlineSmall, 18),
      titleLarge: clampStyle(baseText.titleLarge, 17).copyWith(fontWeight: FontWeight.w600),
      titleMedium: clampStyle(baseText.titleMedium, 15).copyWith(fontWeight: FontWeight.w600),
      titleSmall: clampStyle(baseText.titleSmall, 13).copyWith(fontWeight: FontWeight.w600),
      bodyLarge: clampStyle(baseText.bodyLarge, 14),
      bodyMedium: clampStyle(baseText.bodyMedium, 13),
      bodySmall: clampStyle(baseText.bodySmall, 12).copyWith(color: c.muted),
      labelLarge: clampStyle(baseText.labelLarge, 13).copyWith(fontWeight: FontWeight.w600),
      labelMedium: clampStyle(baseText.labelMedium, 12).copyWith(fontWeight: FontWeight.w500),
      labelSmall: clampStyle(baseText.labelSmall, 11).copyWith(
        fontSize: 11.0,
        color: c.muted,
        fontFeatures: BryfoTypography.tabularNums,
      ),
    );

    final fieldRadius = BorderRadius.circular(c.buttonRadius);
    final cardRadius = BorderRadius.circular(c.cardRadius);
    final buttonShape = RoundedRectangleBorder(
      borderRadius: BorderRadius.circular(c.buttonRadius),
    );

    return ThemeData(
      useMaterial3: true,
      brightness: brightness,
      colorScheme: colorScheme,
      scaffoldBackgroundColor: c.background,
      canvasColor: c.surface,
      cardColor: c.surface,
      dividerColor: c.separator,
      focusColor: c.focus.withValues(alpha: 0.16),
      hoverColor: c.defaultFill.withValues(alpha: 0.55),
      splashFactory: InkRipple.splashFactory,
      splashColor: c.accent.withValues(alpha: 0.08),
      highlightColor: c.accent.withValues(alpha: 0.05),
      textTheme: textTheme,
      primaryTextTheme: textTheme,
      extensions: <ThemeExtension<dynamic>>[c],
      appBarTheme: AppBarTheme(
        backgroundColor: c.surface,
        foregroundColor: c.foreground,
        elevation: 0,
        scrolledUnderElevation: 0,
        surfaceTintColor: Colors.transparent,
        titleTextStyle: textTheme.titleMedium,
        iconTheme: IconThemeData(color: c.foreground, size: 20),
        shape: Border(
          bottom: BorderSide(color: c.separator, width: c.borderWidth),
        ),
      ),
      cardTheme: CardThemeData(
        color: c.surface,
        elevation: 0,
        surfaceTintColor: Colors.transparent,
        margin: EdgeInsets.zero,
        shape: RoundedRectangleBorder(
          borderRadius: cardRadius,
          side: BorderSide(color: c.border, width: c.borderWidth),
        ),
      ),
      dialogTheme: DialogThemeData(
        backgroundColor: c.overlay,
        surfaceTintColor: Colors.transparent,
        elevation: 0,
        shape: RoundedRectangleBorder(
          borderRadius: cardRadius,
          side: BorderSide(color: c.border, width: c.borderWidth),
        ),
        titleTextStyle: textTheme.titleMedium,
        contentTextStyle: textTheme.bodyMedium,
      ),
      popupMenuTheme: PopupMenuThemeData(
        color: c.overlay,
        surfaceTintColor: Colors.transparent,
        elevation: c.useHardShadow ? 0 : 4,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(c.radius),
          side: BorderSide(color: c.border, width: c.borderWidth),
        ),
        textStyle: textTheme.bodyMedium,
      ),
      dividerTheme: DividerThemeData(
        color: c.separator,
        thickness: c.borderWidth > 1.0 ? 1.0 : 1.0,
        space: 1.0,
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: c.fieldBackground,
        isDense: true,
        contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
        hintStyle: textTheme.bodyMedium?.copyWith(color: c.muted),
        labelStyle: textTheme.bodyMedium?.copyWith(color: c.muted),
        errorStyle: TextStyle(
          fontSize: BryfoTypography.minFontSize,
          color: c.danger,
        ),
        border: OutlineInputBorder(
          borderRadius: fieldRadius,
          borderSide: BorderSide(color: c.fieldBorder, width: c.borderWidth),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: fieldRadius,
          borderSide: BorderSide(color: c.fieldBorder, width: c.borderWidth),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: fieldRadius,
          borderSide: BorderSide(
            color: c.focus,
            width: c.borderWidth > 1.5 ? c.borderWidth : 1.5,
          ),
        ),
        errorBorder: OutlineInputBorder(
          borderRadius: fieldRadius,
          borderSide: BorderSide(color: c.danger, width: c.borderWidth),
        ),
        focusedErrorBorder: OutlineInputBorder(
          borderRadius: fieldRadius,
          borderSide: BorderSide(color: c.danger, width: 1.5),
        ),
        disabledBorder: OutlineInputBorder(
          borderRadius: fieldRadius,
          borderSide: BorderSide(
            color: c.fieldBorder.withValues(alpha: 0.45),
            width: c.borderWidth,
          ),
        ),
      ),
      filledButtonTheme: FilledButtonThemeData(
        style: FilledButton.styleFrom(
          backgroundColor: c.accent,
          foregroundColor: c.accentForeground,
          disabledBackgroundColor: c.defaultFill,
          disabledForegroundColor: c.muted,
          elevation: 0,
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
          minimumSize: const Size(0, 36),
          textStyle: textTheme.labelLarge,
          shape: buttonShape.copyWith(
            side: BorderSide(
              color: skin == BryfoSkin.contrast ? c.border : Colors.transparent,
              width: skin == BryfoSkin.contrast ? c.borderWidth : 0,
            ),
          ),
        ),
      ),
      outlinedButtonTheme: OutlinedButtonThemeData(
        style: OutlinedButton.styleFrom(
          foregroundColor: c.foreground,
          backgroundColor: c.surface,
          side: BorderSide(color: c.border, width: c.borderWidth),
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
          minimumSize: const Size(0, 36),
          textStyle: textTheme.labelLarge,
          shape: buttonShape,
        ),
      ),
      textButtonTheme: TextButtonThemeData(
        style: TextButton.styleFrom(
          foregroundColor: c.foreground,
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
          minimumSize: const Size(0, 34),
          textStyle: textTheme.labelLarge,
          shape: buttonShape,
        ),
      ),
      iconButtonTheme: IconButtonThemeData(
        style: IconButton.styleFrom(
          foregroundColor: c.foreground,
          shape: buttonShape,
          // Ghost icon buttons NEVER draw a border, even in contrast skin.
          side: BorderSide.none,
        ),
      ),
      scrollbarTheme: ScrollbarThemeData(
        thumbColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.hovered) ||
              states.contains(WidgetState.dragged)) {
            return c.foreground.withValues(alpha: 0.32);
          }
          return c.foreground.withValues(alpha: 0.16);
        }),
        thickness: WidgetStateProperty.all(6.0),
        radius: Radius.circular(skin == BryfoSkin.brutalism ? 0.0 : 4.0),
        crossAxisMargin: 2.0,
      ),
      tooltipTheme: TooltipThemeData(
        waitDuration: const Duration(milliseconds: 280),
        decoration: BoxDecoration(
          color: c.overlay,
          borderRadius: BorderRadius.circular(c.buttonRadius),
          border: Border.all(color: c.border, width: c.borderWidth),
          boxShadow: c.overlayShadows,
        ),
        textStyle: TextStyle(
          fontSize: BryfoTypography.minFontSize,
          color: c.foreground,
          fontWeight: FontWeight.w500,
        ),
      ),
      snackBarTheme: SnackBarThemeData(
        backgroundColor: c.overlay,
        contentTextStyle: textTheme.bodyMedium?.copyWith(color: c.foreground),
        actionTextColor: c.accentSoftForeground,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(c.radius),
          side: BorderSide(color: c.border, width: c.borderWidth),
        ),
        behavior: SnackBarBehavior.floating,
      ),
      segmentedButtonTheme: SegmentedButtonThemeData(
        style: ButtonStyle(
          textStyle: WidgetStateProperty.all(
            const TextStyle(fontSize: 12, fontWeight: FontWeight.w500),
          ),
          shape: WidgetStateProperty.all(buttonShape),
          side: WidgetStateProperty.all(
            BorderSide(color: c.border, width: c.borderWidth),
          ),
          backgroundColor: WidgetStateProperty.resolveWith((states) {
            if (states.contains(WidgetState.selected)) return c.activePillBg;
            return c.surfaceSecondary;
          }),
          foregroundColor: WidgetStateProperty.resolveWith((states) {
            if (states.contains(WidgetState.selected)) return c.foreground;
            return c.muted;
          }),
        ),
      ),
      checkboxTheme: CheckboxThemeData(
        shape: RoundedRectangleBorder(
          borderRadius:
              BorderRadius.circular(skin == BryfoSkin.brutalism ? 0.0 : 4.0),
        ),
        side: BorderSide(color: c.fieldBorder, width: c.borderWidth),
        fillColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) return c.accent;
          return Colors.transparent;
        }),
        checkColor: WidgetStateProperty.all(c.accentForeground),
      ),
      switchTheme: SwitchThemeData(
        thumbColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) return c.accentForeground;
          return c.foreground;
        }),
        trackColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) return c.accent;
          return c.defaultFill;
        }),
        trackOutlineColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) return c.accent;
          return c.border;
        }),
        trackOutlineWidth: WidgetStateProperty.all(c.borderWidth),
      ),
      progressIndicatorTheme: ProgressIndicatorThemeData(
        color: c.accent,
        linearTrackColor: c.defaultFill,
      ),
    );
  }

  // ---------------------------------------------------------------------------
  // 1. High Contrast (default) — WCAG AAA >= 7:1 foreground + 1.5px borders
  // ---------------------------------------------------------------------------
  static const BryfoColors _contrastLight = BryfoColors(
    background: Color(0xFFFFFFFF),
    foreground: Color(0xFF000000),
    surface: Color(0xFFFFFFFF),
    surfaceSecondary: Color(0xFFF4F4F6),
    surfaceTertiary: Color(0xFFE8E8ED),
    overlay: Color(0xFFFFFFFF),
    muted: Color(0xFF3F3F46),
    defaultFill: Color(0xFFE4E4E7),
    accent: Color(0xFF0038A8),
    accentForeground: Color(0xFFFFFFFF),
    accentSoft: Color(0x1F0038A8),
    accentSoftForeground: Color(0xFF002B80),
    danger: Color(0xFFA8001A),
    dangerForeground: Color(0xFFFFFFFF),
    dangerSoft: Color(0x1CA8001A),
    dangerSoftForeground: Color(0xFF8A0014),
    success: Color(0xFF005A2B),
    successForeground: Color(0xFFFFFFFF),
    successSoft: Color(0x1C005A2B),
    successSoftForeground: Color(0xFF004D24),
    warning: Color(0xFF7A4100),
    warningForeground: Color(0xFFFFFFFF),
    warningSoft: Color(0x1C7A4100),
    warningSoftForeground: Color(0xFF663600),
    fieldBackground: Color(0xFFFFFFFF),
    fieldBorder: Color(0xFF18181B),
    border: Color(0xFF18181B),
    separator: Color(0xFF3F3F46),
    focus: Color(0xFF0038A8),
    activePillBg: Color(0x1A0038A8),
    activePillBorder: Color(0x990038A8),
    borderWidth: 1.5,
    radius: 10.0,
    buttonRadius: 8.0,
    cardRadius: 12.0,
    useHardShadow: false,
    useGlassBlur: false,
    glassBlur: 0.0,
    ambientGradientColors: <Color>[],
    shadowColor: Color(0xFF000000),
  );

  static const BryfoColors _contrastDark = BryfoColors(
    background: Color(0xFF000000),
    foreground: Color(0xFFFFFFFF),
    surface: Color(0xFF09090B),
    surfaceSecondary: Color(0xFF141418),
    surfaceTertiary: Color(0xFF1F1F26),
    overlay: Color(0xFF09090B),
    muted: Color(0xFFD4D4D8),
    defaultFill: Color(0xFF27272A),
    accent: Color(0xFF7AB8FF),
    accentForeground: Color(0xFF000000),
    accentSoft: Color(0x297AB8FF),
    accentSoftForeground: Color(0xFFBAE0FF),
    danger: Color(0xFFFF7A8A),
    dangerForeground: Color(0xFF000000),
    dangerSoft: Color(0x29FF7A8A),
    dangerSoftForeground: Color(0xFFFFB3BC),
    success: Color(0xFF4ADE80),
    successForeground: Color(0xFF000000),
    successSoft: Color(0x294ADE80),
    successSoftForeground: Color(0xFFBBF7D0),
    warning: Color(0xFFFBBF24),
    warningForeground: Color(0xFF000000),
    warningSoft: Color(0x29FBBF24),
    warningSoftForeground: Color(0xFFFDE68A),
    fieldBackground: Color(0xFF09090B),
    fieldBorder: Color(0xFFF4F4F5),
    border: Color(0xFFE4E4E7),
    separator: Color(0xFFA1A1AA),
    focus: Color(0xFF7AB8FF),
    activePillBg: Color(0x247AB8FF),
    activePillBorder: Color(0x997AB8FF),
    borderWidth: 1.5,
    radius: 10.0,
    buttonRadius: 8.0,
    cardRadius: 12.0,
    useHardShadow: false,
    useGlassBlur: false,
    glassBlur: 0.0,
    ambientGradientColors: <Color>[],
    shadowColor: Color(0xFFFFFFFF),
  );

  // ---------------------------------------------------------------------------
  // 2. Default (standard) — HeroUI default + index.css contrast enhancements
  // ---------------------------------------------------------------------------
  static const BryfoColors _standardLight = BryfoColors(
    background: Color(0xFFF5F5F5),
    foreground: Color(0xFF18181B),
    surface: Color(0xFFFFFFFF),
    surfaceSecondary: Color(0xFFEFEFF0),
    surfaceTertiary: Color(0xFFEAEAEB),
    overlay: Color(0xFFFFFFFF),
    muted: Color(0xFF535960),
    defaultFill: Color(0xFFEBEBEC),
    accent: Color(0xFF0058CB),
    accentForeground: Color(0xFFFFFFFF),
    accentSoft: Color(0x1F0058CB),
    accentSoftForeground: Color(0xFF00399A),
    danger: Color(0xFFC81E2B),
    dangerForeground: Color(0xFFFFFFFF),
    dangerSoft: Color(0x1EC81E2B),
    dangerSoftForeground: Color(0xFF91111C),
    success: Color(0xFF006224),
    successForeground: Color(0xFFFFFFFF),
    successSoft: Color(0x1E006224),
    successSoftForeground: Color(0xFF004B1B),
    warning: Color(0xFF813E00),
    warningForeground: Color(0xFFFFFFFF),
    warningSoft: Color(0x1E813E00),
    warningSoftForeground: Color(0xFF663100),
    fieldBackground: Color(0xFFFFFFFF),
    fieldBorder: Color(0xFFD4D4D8),
    border: Color(0xFFDEDEE0),
    separator: Color(0xFFE4E4E7),
    focus: Color(0xFF0058CB),
    activePillBg: Color(0x1A0058CB),
    activePillBorder: Color(0x3D0058CB),
    borderWidth: 1.0,
    radius: 10.0,
    buttonRadius: 8.0,
    cardRadius: 12.0,
    useHardShadow: false,
    useGlassBlur: false,
    glassBlur: 0.0,
    ambientGradientColors: <Color>[],
    shadowColor: Color(0x1A000000),
  );

  static const BryfoColors _standardDark = BryfoColors(
    background: Color(0xFF060607),
    foreground: Color(0xFFFCFCFC),
    surface: Color(0xFF18181B),
    surfaceSecondary: Color(0xFF232325),
    surfaceTertiary: Color(0xFF262728),
    overlay: Color(0xFF18181B),
    muted: Color(0xFFA0A5AC),
    defaultFill: Color(0xFF27272A),
    accent: Color(0xFF61ACFD),
    accentForeground: Color(0xFF060C13),
    accentSoft: Color(0x1F61ACFD),
    accentSoftForeground: Color(0xFFA3D2FF),
    danger: Color(0xFFFF6B6E),
    dangerForeground: Color(0xFF160405),
    dangerSoft: Color(0x26FF6B6E),
    dangerSoftForeground: Color(0xFFFFB4B6),
    success: Color(0xFF17C964),
    successForeground: Color(0xFF04140A),
    successSoft: Color(0x1F17C964),
    successSoftForeground: Color(0xFF7AEFA8),
    warning: Color(0xFFF7B750),
    warningForeground: Color(0xFF181002),
    warningSoft: Color(0x1FF7B750),
    warningSoftForeground: Color(0xFFFAD796),
    fieldBackground: Color(0xFF18181B),
    fieldBorder: Color(0xFF34343A),
    border: Color(0xFF28282C),
    separator: Color(0xFF212124),
    focus: Color(0xFF61ACFD),
    activePillBg: Color(0x1F61ACFD),
    activePillBorder: Color(0x4061ACFD),
    borderWidth: 1.0,
    radius: 10.0,
    buttonRadius: 8.0,
    cardRadius: 12.0,
    useHardShadow: false,
    useGlassBlur: false,
    glassBlur: 0.0,
    ambientGradientColors: <Color>[],
    shadowColor: Color(0x4D000000),
  );

  // ---------------------------------------------------------------------------
  // 3. Glass — Translucent layered panes + radial ambient gradient + blur
  // ---------------------------------------------------------------------------
  static const BryfoColors _glassLight = BryfoColors(
    background: Color(0xFFF3F4F7),
    foreground: Color(0xFF18181B),
    surface: Color(0xC7FFFFFF),
    surfaceSecondary: Color(0x99F5F6F9),
    surfaceTertiary: Color(0xB3ECEEF2),
    overlay: Color(0xD6FFFFFF),
    muted: Color(0xFF4F565E),
    defaultFill: Color(0x0F000000),
    accent: Color(0xFF283A4C),
    accentForeground: Color(0xFFFFFFFF),
    accentSoft: Color(0x1A283A4C),
    accentSoftForeground: Color(0xFF1D2C3A),
    danger: Color(0xFFC81E2B),
    dangerForeground: Color(0xFFFFFFFF),
    dangerSoft: Color(0x1EC81E2B),
    dangerSoftForeground: Color(0xFF91111C),
    success: Color(0xFF006224),
    successForeground: Color(0xFFFFFFFF),
    successSoft: Color(0x1E006224),
    successSoftForeground: Color(0xFF004B1B),
    warning: Color(0xFF813E00),
    warningForeground: Color(0xFFFFFFFF),
    warningSoft: Color(0x1E813E00),
    warningSoftForeground: Color(0xFF663100),
    fieldBackground: Color(0x0D0A1526),
    fieldBorder: Color(0x1F000000),
    border: Color(0x17000000),
    separator: Color(0x17000000),
    focus: Color(0xFF283A4C),
    activePillBg: Color(0x1C283A4C),
    activePillBorder: Color(0x3D283A4C),
    borderWidth: 1.0,
    radius: 12.0,
    buttonRadius: 8.0,
    cardRadius: 12.0,
    useHardShadow: false,
    useGlassBlur: true,
    glassBlur: 18.0,
    ambientGradientColors: <Color>[
      Color(0x29589AED),
      Color(0x244ECCD3),
    ],
    shadowColor: Color(0x14000000),
  );

  static const BryfoColors _glassDark = BryfoColors(
    background: Color(0xFF080A0C),
    foreground: Color(0xFFFCFCFC),
    surface: Color(0x14FFFFFF),
    surfaceSecondary: Color(0x1AFFFFFF),
    surfaceTertiary: Color(0x1FFFFFFF),
    overlay: Color(0xD1131619),
    muted: Color(0xFFA8AFB5),
    defaultFill: Color(0x14FFFFFF),
    accent: Color(0xFFABD8F3),
    accentForeground: Color(0xFF090E11),
    accentSoft: Color(0x24ABD8F3),
    accentSoftForeground: Color(0xFFCDE9F9),
    danger: Color(0xFFFF6B6E),
    dangerForeground: Color(0xFF160405),
    dangerSoft: Color(0x24FF6B6E),
    dangerSoftForeground: Color(0xFFFFB4B6),
    success: Color(0xFF17C964),
    successForeground: Color(0xFF04140A),
    successSoft: Color(0x2417C964),
    successSoftForeground: Color(0xFF7AEFA8),
    warning: Color(0xFFF7B750),
    warningForeground: Color(0xFF181002),
    warningSoft: Color(0x24F7B750),
    warningSoftForeground: Color(0xFFFAD796),
    fieldBackground: Color(0x12FFFFFF),
    fieldBorder: Color(0x1FFFFFFF),
    border: Color(0x1CFFFFFF),
    separator: Color(0x1CFFFFFF),
    focus: Color(0xFFABD8F3),
    activePillBg: Color(0x24ABD8F3),
    activePillBorder: Color(0x47ABD8F3),
    borderWidth: 1.0,
    radius: 12.0,
    buttonRadius: 8.0,
    cardRadius: 12.0,
    useHardShadow: false,
    useGlassBlur: true,
    glassBlur: 28.0,
    ambientGradientColors: <Color>[
      Color(0x380059A2),
      Color(0x29006662),
    ],
    shadowColor: Color(0x52000000),
  );

  // ---------------------------------------------------------------------------
  // 4. Mouve — Soft lavender tactile palette
  // ---------------------------------------------------------------------------
  static const BryfoColors _mouveLight = BryfoColors(
    background: Color(0xFFF1EEF7),
    foreground: Color(0xFF23202A),
    surface: Color(0xFFF8F7FD),
    surfaceSecondary: Color(0xFFEFEDF6),
    surfaceTertiary: Color(0xFFEBE7F3),
    overlay: Color(0xFFF9F7FD),
    muted: Color(0xFF585264),
    defaultFill: Color(0xFFE4E1EB),
    accent: Color(0xFF763EBD),
    accentForeground: Color(0xFFFCFCFC),
    accentSoft: Color(0x1F763EBD),
    accentSoftForeground: Color(0xFF4F2487),
    danger: Color(0xFFC81E2B),
    dangerForeground: Color(0xFFFFFFFF),
    dangerSoft: Color(0x1EC81E2B),
    dangerSoftForeground: Color(0xFF91111C),
    success: Color(0xFF006224),
    successForeground: Color(0xFFFFFFFF),
    successSoft: Color(0x1E006224),
    successSoftForeground: Color(0xFF004B1B),
    warning: Color(0xFF813E00),
    warningForeground: Color(0xFFFFFFFF),
    warningSoft: Color(0x1E813E00),
    warningSoftForeground: Color(0xFF663100),
    fieldBackground: Color(0xFFF6F5F9),
    fieldBorder: Color(0xFFD8D3E1),
    border: Color(0xFFD9D5E1),
    separator: Color(0xFFE4E1EA),
    focus: Color(0xFF763EBD),
    activePillBg: Color(0x1C763EBD),
    activePillBorder: Color(0x42763EBD),
    borderWidth: 1.0,
    radius: 10.0,
    buttonRadius: 8.0,
    cardRadius: 12.0,
    useHardShadow: false,
    useGlassBlur: false,
    glassBlur: 0.0,
    ambientGradientColors: <Color>[],
    shadowColor: Color(0x1F23202A),
  );

  static const BryfoColors _mouveDark = BryfoColors(
    background: Color(0xFF0F0B15),
    foreground: Color(0xFFFAFAFC),
    surface: Color(0xFF18151F),
    surfaceSecondary: Color(0xFF211D27),
    surfaceTertiary: Color(0xFF28242F),
    overlay: Color(0xFF1A1621),
    muted: Color(0xFF9A95A4),
    defaultFill: Color(0xFF26222D),
    accent: Color(0xFFAE84F2),
    accentForeground: Color(0xFF0C0912),
    accentSoft: Color(0x24AE84F2),
    accentSoftForeground: Color(0xFFD4BCFA),
    danger: Color(0xFFFF6B6E),
    dangerForeground: Color(0xFF160405),
    dangerSoft: Color(0x24FF6B6E),
    dangerSoftForeground: Color(0xFFFFB4B6),
    success: Color(0xFF17C964),
    successForeground: Color(0xFF04140A),
    successSoft: Color(0x2417C964),
    successSoftForeground: Color(0xFF7AEFA8),
    warning: Color(0xFFF7B750),
    warningForeground: Color(0xFF181002),
    warningSoft: Color(0x24F7B750),
    warningSoftForeground: Color(0xFFFAD796),
    fieldBackground: Color(0xFF1D1A23),
    fieldBorder: Color(0xFF373341),
    border: Color(0xFF2F2B37),
    separator: Color(0xFF2A2731),
    focus: Color(0xFFAE84F2),
    activePillBg: Color(0x24AE84F2),
    activePillBorder: Color(0x47AE84F2),
    borderWidth: 1.0,
    radius: 10.0,
    buttonRadius: 8.0,
    cardRadius: 12.0,
    useHardShadow: false,
    useGlassBlur: false,
    glassBlur: 0.0,
    ambientGradientColors: <Color>[],
    shadowColor: Color(0x66000000),
  );

  // ---------------------------------------------------------------------------
  // 5. Brutalism — Zero-radius stark monochrome + hard 4px offset shadow
  // ---------------------------------------------------------------------------
  static const BryfoColors _brutalismLight = BryfoColors(
    background: Color(0xFFF5F5F5),
    foreground: Color(0xFF18181B),
    surface: Color(0xFFFFFFFF),
    surfaceSecondary: Color(0xFFF4F4F0),
    surfaceTertiary: Color(0xFFEAEAE4),
    overlay: Color(0xFFFFFFFF),
    muted: Color(0xFF555555),
    defaultFill: Color(0xFFEBEBE6),
    accent: Color(0xFF090909),
    accentForeground: Color(0xFFFCFCFC),
    accentSoft: Color(0x14090909),
    accentSoftForeground: Color(0xFF090909),
    danger: Color(0xFFC81E2B),
    dangerForeground: Color(0xFFFFFFFF),
    dangerSoft: Color(0x1EC81E2B),
    dangerSoftForeground: Color(0xFF91111C),
    success: Color(0xFF006224),
    successForeground: Color(0xFFFFFFFF),
    successSoft: Color(0x1E006224),
    successSoftForeground: Color(0xFF004B1B),
    warning: Color(0xFF813E00),
    warningForeground: Color(0xFFFFFFFF),
    warningSoft: Color(0x1E813E00),
    warningSoftForeground: Color(0xFF663100),
    fieldBackground: Color(0xFFFFFFFF),
    fieldBorder: Color(0x40161616),
    border: Color(0x40161616),
    separator: Color(0x33161616),
    focus: Color(0xFF090909),
    activePillBg: Color(0x14090909),
    activePillBorder: Color(0x52161616),
    borderWidth: 1.0,
    radius: 0.0,
    buttonRadius: 0.0,
    cardRadius: 0.0,
    useHardShadow: true,
    useGlassBlur: false,
    glassBlur: 0.0,
    ambientGradientColors: <Color>[],
    shadowColor: Color(0xD9090909),
  );

  static const BryfoColors _brutalismDark = BryfoColors(
    background: Color(0xFF060607),
    foreground: Color(0xFFFCFCFC),
    surface: Color(0xFF18181B),
    surfaceSecondary: Color(0xFF1F1F23),
    surfaceTertiary: Color(0xFF27272C),
    overlay: Color(0xFF18181B),
    muted: Color(0xFFA0A5AC),
    defaultFill: Color(0xFF27272A),
    accent: Color(0xFFF8F8F8),
    accentForeground: Color(0xFF060606),
    accentSoft: Color(0x1FF8F8F8),
    accentSoftForeground: Color(0xFFF8F8F8),
    danger: Color(0xFFFF6B6E),
    dangerForeground: Color(0xFF160405),
    dangerSoft: Color(0x24FF6B6E),
    dangerSoftForeground: Color(0xFFFFB4B6),
    success: Color(0xFF17C964),
    successForeground: Color(0xFF04140A),
    successSoft: Color(0x2417C964),
    successSoftForeground: Color(0xFF7AEFA8),
    warning: Color(0xFFF7B750),
    warningForeground: Color(0xFF181002),
    warningSoft: Color(0x24F7B750),
    warningSoftForeground: Color(0xFFFAD796),
    fieldBackground: Color(0xFF18181B),
    fieldBorder: Color(0x47EEEEEE),
    border: Color(0x47EEEEEE),
    separator: Color(0x38EEEEEE),
    focus: Color(0xFFF8F8F8),
    activePillBg: Color(0x1FF8F8F8),
    activePillBorder: Color(0x52EEEEEE),
    borderWidth: 1.0,
    radius: 0.0,
    buttonRadius: 0.0,
    cardRadius: 0.0,
    useHardShadow: true,
    useGlassBlur: false,
    glassBlur: 0.0,
    ambientGradientColors: <Color>[],
    shadowColor: Color(0x47EEEEEE),
  );
}

/// Convenience accessors for Bryfo theme tokens on [BuildContext].
extension BryfoThemeContext on BuildContext {
  BryfoColors get bryfo {
    final theme = Theme.of(this);
    return theme.extension<BryfoColors>() ??
        BryfoThemes.colorsFor(BryfoSkin.defaultSkin, theme.brightness);
  }

  bool get isDark => Theme.of(this).brightness == Brightness.dark;
}
