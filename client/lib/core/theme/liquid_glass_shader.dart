import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:material_ui/material_ui.dart';

import 'bryfo_design_system.dart';

/// Cached loader and filter factory for `shaders/liquid_glass.frag`.
///
/// Gracefully falls back to a clamped Gaussian [ui.ImageFilter.blur] on
/// non-Impeller backends, widget tests without asset bundles, or tiny surfaces.
class LiquidGlassShaderProgram {
  LiquidGlassShaderProgram._();

  /// Registered Flutter shader asset key (declared in `pubspec.yaml`).
  static const String assetPath = 'shaders/liquid_glass.frag';

  static ui.FragmentProgram? _program;
  static bool _loadAttempted = false;
  static Future<void>? _loadingFuture;

  /// Whether the active graphics backend supports [ui.ImageFilter.shader].
  static bool get isSupported => ui.ImageFilter.isShaderFilterSupported;

  /// Whether `shaders/liquid_glass.frag` has been compiled and cached.
  static bool get isReady => _program != null;

  /// Safely loads and caches the fragment shader program once.
  ///
  /// Never throws in widget tests or platforms lacking shader bundle support.
  static Future<void> ensureLoaded() {
    if (_program != null || _loadAttempted) {
      return _loadingFuture ?? Future<void>.value();
    }
    _loadAttempted = true;
    final future = _loadInternal();
    _loadingFuture = future;
    return future;
  }

  static Future<void> _loadInternal() async {
    try {
      _program = await ui.FragmentProgram.fromAsset(assetPath);
    } catch (_) {
      _program = null;
    }
  }

  /// Creates an optical Liquid Glass backdrop [ui.ImageFilter] for [size].
  ///
  /// Uniform float indices match `shaders/liquid_glass.frag` 1:1:
  /// - 0, 1: `uSize` (`size.width`, `size.height`)
  /// - 2: `uRadius` (clamped corner radius in px)
  /// - 3: `uDark` (`0.0` light, `1.0` dark)
  /// - 4: `uMode` (`0.0` frosted, `1.0` hybrid, `2.0` liquid)
  /// - 5, 6, 7: `uTintR`, `uTintG`, `uTintB`
  /// - 8: `uTintAlpha`
  static ui.ImageFilter createBackdropFilter({
    required Size size,
    required double radius,
    required bool isDark,
    required LiquidGlassMode mode,
    Color? tintColor,
    double tintAlpha = 0.0,
    double fallbackSigma = 20.0,
  }) {
    final program = _program;
    if (isSupported &&
        program != null &&
        size.isFinite &&
        size.width > 1.0 &&
        size.height > 1.0) {
      try {
        final shader = program.fragmentShader();
        final maxRadius = math.min(size.width, size.height) * 0.5;
        final clampedRadius = radius.clamp(0.0, maxRadius);
        final effectiveTintAlpha =
            tintColor == null ? 0.0 : tintAlpha.clamp(0.0, 1.0);

        shader
          ..setFloat(0, size.width)
          ..setFloat(1, size.height)
          ..setFloat(2, clampedRadius)
          ..setFloat(3, isDark ? 1.0 : 0.0)
          ..setFloat(4, mode.index.toDouble())
          ..setFloat(5, tintColor?.r ?? 0.0)
          ..setFloat(6, tintColor?.g ?? 0.0)
          ..setFloat(7, tintColor?.b ?? 0.0)
          ..setFloat(8, effectiveTintAlpha);

        return ui.ImageFilter.shader(
          shader,
          filterQuality: FilterQuality.medium,
        );
      } catch (_) {
        // Fall through to Gaussian blur fallback.
      }
    }

    return ui.ImageFilter.blur(
      sigmaX: fallbackSigma,
      sigmaY: fallbackSigma,
      tileMode: TileMode.clamp,
    );
  }
}
