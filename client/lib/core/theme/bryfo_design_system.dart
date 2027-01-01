import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

/// Flagship hot-switchable design systems supported by Bryfo.
///
/// Orthogonal to legacy [BryfoSkin] so existing skin callers and tests remain
/// 100% intact while users hot-switch between `Liquid Glass`, `MIUIX`, and
/// `MD3E`.
enum BryfoDesignSystem {
  liquidGlass('liquid_glass'),
  miuix('miuix'),
  md3e('md3e');

  const BryfoDesignSystem(this.key);

  /// Stable persistence and telemetry identifier.
  final String key;

  /// Default flagship design system.
  static const BryfoDesignSystem defaultSystem = BryfoDesignSystem.liquidGlass;

  /// Parses a persisted or remote design system key, falling back to
  /// [liquidGlass].
  static BryfoDesignSystem fromKey(String? raw) {
    final normalized = raw?.trim().toLowerCase();
    return switch (normalized) {
      'liquid_glass' || 'liquid-glass' || 'liquid' =>
        BryfoDesignSystem.liquidGlass,
      'miuix' || 'hyperos' => BryfoDesignSystem.miuix,
      'md3e' || 'm3e' || 'material3' => BryfoDesignSystem.md3e,
      _ => BryfoDesignSystem.liquidGlass,
    };
  }
}

/// Optical rendering profile for the [BryfoDesignSystem.liquidGlass] shader.
enum LiquidGlassMode {
  /// Restrained calm macOS Tahoe / iOS 26 frost (default).
  frosted('frosted'),

  /// Balanced frost + perimeter lens refraction + subtle chromatic split.
  hybrid('hybrid'),

  /// Luminous refractive glass with visible bezel dispersion and specular rim.
  liquid('liquid');

  const LiquidGlassMode(this.key);

  /// Stable persistence key.
  final String key;

  /// Default optical mode.
  static const LiquidGlassMode defaultMode = LiquidGlassMode.frosted;

  /// Parses a persisted mode identifier, falling back to [frosted].
  static LiquidGlassMode fromKey(String? raw) {
    final normalized = raw?.trim().toLowerCase();
    return switch (normalized) {
      'frosted' => LiquidGlassMode.frosted,
      'hybrid' => LiquidGlassMode.hybrid,
      'liquid' => LiquidGlassMode.liquid,
      _ => LiquidGlassMode.frosted,
    };
  }
}

/// Authentic motion curves, durations, and spring physics per design system.
abstract final class BryfoMotion {
  /// Liquid Glass — smooth Apple deceleration curve.
  static const Curve liquidGlassCurve = Cubic(0.23, 1.0, 0.32, 1.0);
  static const Duration liquidGlassDuration = Duration(milliseconds: 220);

  /// MIUIX — HyperOS Folme spring feel.
  static const Curve miuixCurve = Cubic(0.22, 1.06, 0.36, 1.0);
  static const Duration miuixDuration = Duration(milliseconds: 240);
  static const SpringDescription miuixSpring = SpringDescription(
    mass: 1.0,
    stiffness: 360.0,
    damping: 28.0,
  );

  /// MD3E — Material 3 Expressive Fast Spatial spring & curve.
  static const Curve md3eCurve = Cubic(0.34, 1.42, 0.64, 1.0);
  static const Duration md3eDuration = Duration(milliseconds: 280);
  static final SpringDescription md3eSpatialSpring = SpringDescription(
    mass: 1.0,
    stiffness: 800.0,
    damping: 0.6 * 2.0 * math.sqrt(800.0),
  );

  /// Returns the signature easing curve for [system].
  static Curve curveFor(BryfoDesignSystem system) => switch (system) {
        BryfoDesignSystem.liquidGlass => liquidGlassCurve,
        BryfoDesignSystem.miuix => miuixCurve,
        BryfoDesignSystem.md3e => md3eCurve,
      };

  /// Returns the signature transition duration for [system].
  static Duration durationFor(BryfoDesignSystem system) => switch (system) {
        BryfoDesignSystem.liquidGlass => liquidGlassDuration,
        BryfoDesignSystem.miuix => miuixDuration,
        BryfoDesignSystem.md3e => md3eDuration,
      };

  /// Returns the optional physics spring description for [system].
  static SpringDescription? springFor(BryfoDesignSystem system) =>
      switch (system) {
        BryfoDesignSystem.liquidGlass => null,
        BryfoDesignSystem.miuix => miuixSpring,
        BryfoDesignSystem.md3e => md3eSpatialSpring,
      };
}
