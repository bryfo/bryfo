import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:bryfo_client/core/storage/client_settings.dart';
import 'package:bryfo_client/core/theme/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

double _linearize(double channel) {
  return channel <= 0.03928
      ? channel / 12.92
      : math.pow((channel + 0.055) / 1.055, 2.4).toDouble();
}

double _relativeLuminance(Color color) {
  final r = _linearize(color.r);
  final g = _linearize(color.g);
  final b = _linearize(color.b);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

double _contrastRatio(Color fg, Color bg) {
  final l1 = _relativeLuminance(fg);
  final l2 = _relativeLuminance(bg);
  final bright = math.max(l1, l2);
  final dark = math.min(l1, l2);
  return (bright + 0.05) / (dark + 0.05);
}

void main() {
  group('BryfoSkin serialization', () {
    test('defaultSkin is contrast', () {
      expect(BryfoSkin.defaultSkin, BryfoSkin.contrast);
    });

    test('round-trips all 5 keys including standard -> default', () {
      expect(BryfoSkin.contrast.key, 'contrast');
      expect(BryfoSkin.standard.key, 'default');
      expect(BryfoSkin.glass.key, 'glass');
      expect(BryfoSkin.mouve.key, 'mouve');
      expect(BryfoSkin.brutalism.key, 'brutalism');

      for (final skin in BryfoSkin.values) {
        expect(BryfoSkin.fromKey(skin.key), skin);
      }
      expect(BryfoSkin.fromKey('standard'), BryfoSkin.standard);
      expect(BryfoSkin.fromKey(null), BryfoSkin.contrast);
      expect(BryfoSkin.fromKey('unknown-skin'), BryfoSkin.contrast);
    });
  });

  group('BryfoThemes WCAG contrast & structural invariants', () {
    for (final skin in BryfoSkin.values) {
      for (final brightness in Brightness.values) {
        final label = '${skin.key}/${brightness.name}';

        test('$label passes WCAG contrast thresholds', () {
          final c = BryfoThemes.colorsFor(skin, brightness);
          // Alpha-composite translucent surfaces (glass skin) over background.
          final compositedSurface = Color.alphaBlend(c.surface, c.background);

          final fgBgRatio = _contrastRatio(c.foreground, c.background);
          final fgSurfaceRatio =
              _contrastRatio(c.foreground, compositedSurface);
          final mutedSurfaceRatio = _contrastRatio(c.muted, compositedSurface);
          final accentRatio = _contrastRatio(c.accentForeground, c.accent);
          final dangerRatio = _contrastRatio(c.dangerForeground, c.danger);
          final successRatio = _contrastRatio(c.successForeground, c.success);
          final warningRatio = _contrastRatio(c.warningForeground, c.warning);

          final minFg = skin == BryfoSkin.contrast ? 7.0 : 4.5;
          expect(fgBgRatio, greaterThanOrEqualTo(minFg),
              reason: '$label foreground/background ratio was $fgBgRatio');
          expect(fgSurfaceRatio, greaterThanOrEqualTo(minFg),
              reason: '$label foreground/surface ratio was $fgSurfaceRatio');
          expect(mutedSurfaceRatio, greaterThanOrEqualTo(4.5),
              reason: '$label muted/surface ratio was $mutedSurfaceRatio');
          expect(accentRatio, greaterThanOrEqualTo(4.5),
              reason: '$label accentForeground/accent ratio was $accentRatio');
          expect(dangerRatio, greaterThanOrEqualTo(4.5),
              reason: '$label dangerForeground/danger ratio was $dangerRatio');
          expect(successRatio, greaterThanOrEqualTo(4.5),
              reason: '$label successForeground/success ratio was $successRatio');
          expect(warningRatio, greaterThanOrEqualTo(4.5),
              reason: '$label warningForeground/warning ratio was $warningRatio');
        });

        test('$label enforces >= 11px minimum across all TextTheme styles', () {
          final theme = BryfoThemes.build(skin, brightness);
          final tt = theme.textTheme;
          final styles = <String, TextStyle?>{
            'displayLarge': tt.displayLarge,
            'displayMedium': tt.displayMedium,
            'displaySmall': tt.displaySmall,
            'headlineLarge': tt.headlineLarge,
            'headlineMedium': tt.headlineMedium,
            'headlineSmall': tt.headlineSmall,
            'titleLarge': tt.titleLarge,
            'titleMedium': tt.titleMedium,
            'titleSmall': tt.titleSmall,
            'bodyLarge': tt.bodyLarge,
            'bodyMedium': tt.bodyMedium,
            'bodySmall': tt.bodySmall,
            'labelLarge': tt.labelLarge,
            'labelMedium': tt.labelMedium,
            'labelSmall': tt.labelSmall,
          };

          for (final entry in styles.entries) {
            expect(entry.value?.fontSize, isNotNull,
                reason: '$label ${entry.key} missing fontSize');
            expect(entry.value!.fontSize!, greaterThanOrEqualTo(11.0),
                reason:
                    '$label ${entry.key} fontSize ${entry.value!.fontSize} < 11');
          }
        });
      }
    }

    test('brutalism uses 0px radii and hard offset shadow', () {
      for (final b in Brightness.values) {
        final c = BryfoThemes.colorsFor(BryfoSkin.brutalism, b);
        expect(c.radius, 0.0);
        expect(c.buttonRadius, 0.0);
        expect(c.cardRadius, 0.0);
        expect(c.useHardShadow, isTrue);
        expect(c.overlayShadows, isNotEmpty);
        expect(c.overlayShadows.first.offset, const Offset(4, 4));
      }
    });

    test('contrast uses 1.5px border width while others use 1.0px', () {
      for (final skin in BryfoSkin.values) {
        for (final b in Brightness.values) {
          final c = BryfoThemes.colorsFor(skin, b);
          expect(c.borderWidth, skin == BryfoSkin.contrast ? 1.5 : 1.0);
        }
      }
    });

    test('glass enables blur and ambient gradient colors', () {
      for (final b in Brightness.values) {
        final c = BryfoThemes.colorsFor(BryfoSkin.glass, b);
        expect(c.useGlassBlur, isTrue);
        expect(c.ambientGradientColors, isNotEmpty);
        expect(c.glassBlur, greaterThan(0));
      }
    });

    test('BryfoColors.lerp interpolates cleanly', () {
      final a = BryfoThemes.colorsFor(BryfoSkin.contrast, Brightness.light);
      final b = BryfoThemes.colorsFor(BryfoSkin.mouve, Brightness.dark);
      final mid = a.lerp(b, 0.5);
      expect(mid.borderWidth, closeTo(1.25, 0.001));
      expect(a.lerp(b, 0.0).accent, a.accent);
      expect(a.lerp(b, 1.0).accent, b.accent);
    });
  });

  group('BuildContext Bryfo extensions', () {
    testWidgets('context.bryfo and context.isDark reflect active theme',
        (tester) async {
      late BryfoColors capturedColors;
      late bool capturedDark;

      await tester.pumpWidget(
        MaterialApp(
          theme: BryfoThemes.build(BryfoSkin.mouve, Brightness.dark),
          home: Builder(
            builder: (ctx) {
              capturedColors = ctx.bryfo;
              capturedDark = ctx.isDark;
              return const SizedBox.shrink();
            },
          ),
        ),
      );

      final expected = BryfoThemes.colorsFor(BryfoSkin.mouve, Brightness.dark);
      expect(capturedColors.accent, expected.accent);
      expect(capturedDark, isTrue);
    });
  });

  group('BryfoDesignSystem & LiquidGlassMode parsing', () {
    test('BryfoDesignSystem.fromKey supports aliases and safe fallback', () {
      expect(BryfoDesignSystem.defaultSystem, BryfoDesignSystem.liquidGlass);
      expect(BryfoDesignSystem.fromKey('liquid_glass'), BryfoDesignSystem.liquidGlass);
      expect(BryfoDesignSystem.fromKey('liquid-glass'), BryfoDesignSystem.liquidGlass);
      expect(BryfoDesignSystem.fromKey('liquid'), BryfoDesignSystem.liquidGlass);
      expect(BryfoDesignSystem.fromKey(' LIQUID-GLASS '), BryfoDesignSystem.liquidGlass);
      expect(BryfoDesignSystem.fromKey('miuix'), BryfoDesignSystem.miuix);
      expect(BryfoDesignSystem.fromKey('hyperos'), BryfoDesignSystem.miuix);
      expect(BryfoDesignSystem.fromKey('md3e'), BryfoDesignSystem.md3e);
      expect(BryfoDesignSystem.fromKey('m3e'), BryfoDesignSystem.md3e);
      expect(BryfoDesignSystem.fromKey('material3'), BryfoDesignSystem.md3e);
      expect(BryfoDesignSystem.fromKey(null), BryfoDesignSystem.liquidGlass);
      expect(BryfoDesignSystem.fromKey('unknown-system'), BryfoDesignSystem.liquidGlass);
    });

    test('LiquidGlassMode.fromKey round-trips and falls back to frosted', () {
      expect(LiquidGlassMode.defaultMode, LiquidGlassMode.frosted);
      for (final mode in LiquidGlassMode.values) {
        expect(LiquidGlassMode.fromKey(mode.key), mode);
      }
      expect(LiquidGlassMode.fromKey(' HYBRID '), LiquidGlassMode.hybrid);
      expect(LiquidGlassMode.fromKey(null), LiquidGlassMode.frosted);
      expect(LiquidGlassMode.fromKey('invalid'), LiquidGlassMode.frosted);
    });

    test('BryfoMotion exposes distinct curves, durations, and springs', () {
      for (final system in BryfoDesignSystem.values) {
        expect(BryfoMotion.curveFor(system), isA<Curve>());
        expect(
          BryfoMotion.durationFor(system).inMilliseconds,
          greaterThan(0),
        );
      }
      expect(BryfoMotion.springFor(BryfoDesignSystem.liquidGlass), isNull);
      expect(BryfoMotion.springFor(BryfoDesignSystem.miuix), isNotNull);
      expect(BryfoMotion.springFor(BryfoDesignSystem.md3e), isNotNull);
    });
  });

  group('BryfoThemes.buildForDesignSystem (3 systems × light/dark)', () {
    for (final system in BryfoDesignSystem.values) {
      for (final brightness in Brightness.values) {
        final label = '${system.key}/${brightness.name}';

        test('$label exposes signature geometry and passes WCAG AA contrast', () {
          final theme = BryfoThemes.buildForDesignSystem(system, brightness);
          final c = theme.extension<BryfoColors>()!;
          expect(c.designSystem, system);

          switch (system) {
            case BryfoDesignSystem.liquidGlass:
              expect(c.borderlessCards, isFalse);
              expect(c.useConnectedCards, isFalse);
              expect(c.useGlassBlur, isTrue);
              expect(c.fabRadius, 999.0);
              expect(c.panelRadius, 22.0);
              expect(c.cardRadius, 20.0);
            case BryfoDesignSystem.miuix:
              expect(c.borderlessCards, isTrue);
              expect(c.useConnectedCards, isFalse);
              expect(c.useGlassBlur, isFalse);
              expect(c.fabRadius, 999.0);
              expect(c.panelRadius, 22.0);
              expect(c.cardRadius, 20.0);
            case BryfoDesignSystem.md3e:
              expect(c.borderlessCards, isTrue);
              expect(c.useConnectedCards, isTrue);
              expect(c.useGlassBlur, isFalse);
              expect(c.fabRadius, 18.0);
              expect(c.panelRadius, 28.0);
              expect(c.cardRadius, 24.0);
          }

          final compositedSurface = Color.alphaBlend(c.surface, c.background);
          expect(
            _contrastRatio(c.foreground, c.background),
            greaterThanOrEqualTo(4.5),
            reason: '$label foreground/background contrast failed',
          );
          expect(
            _contrastRatio(c.foreground, compositedSurface),
            greaterThanOrEqualTo(4.5),
            reason: '$label foreground/surface contrast failed',
          );
          expect(
            _contrastRatio(c.muted, compositedSurface),
            greaterThanOrEqualTo(4.5),
            reason: '$label muted/surface contrast failed',
          );
          expect(
            _contrastRatio(c.accentForeground, c.accent),
            greaterThanOrEqualTo(4.5),
            reason: '$label accentForeground/accent contrast failed',
          );
          expect(
            _contrastRatio(c.dangerForeground, c.danger),
            greaterThanOrEqualTo(4.5),
            reason: '$label dangerForeground/danger contrast failed',
          );
          expect(
            _contrastRatio(c.successForeground, c.success),
            greaterThanOrEqualTo(4.5),
            reason: '$label successForeground/success contrast failed',
          );
          expect(
            _contrastRatio(c.warningForeground, c.warning),
            greaterThanOrEqualTo(4.5),
            reason: '$label warningForeground/warning contrast failed',
          );
          expect(
            _contrastRatio(c.accentSoftForeground, c.accentSoft),
            greaterThanOrEqualTo(4.5),
            reason: '$label accentSoft pair contrast failed',
          );

          final tt = theme.textTheme;
          for (final style in <TextStyle?>[
            tt.displayLarge,
            tt.headlineMedium,
            tt.titleMedium,
            tt.bodyMedium,
            tt.bodySmall,
            tt.labelLarge,
            tt.labelSmall,
          ]) {
            expect(style?.fontSize ?? 0, greaterThanOrEqualTo(11.0));
          }
        });
      }
    }

    test('propagates liquidGlassMode into Liquid Glass ThemeData', () {
      for (final mode in LiquidGlassMode.values) {
        final theme = BryfoThemes.buildForDesignSystem(
          BryfoDesignSystem.liquidGlass,
          Brightness.light,
          liquidGlassMode: mode,
        );
        expect(theme.extension<BryfoColors>()!.liquidGlassMode, mode);
      }
    });
  });

  group('LiquidGlassShaderProgram headless safety', () {
    test('ensureLoaded and createBackdropFilter fall back cleanly without throwing',
        () async {
      await expectLater(LiquidGlassShaderProgram.ensureLoaded(), completes);

      for (final mode in LiquidGlassMode.values) {
        final filter = LiquidGlassShaderProgram.createBackdropFilter(
          size: const Size(240, 56),
          radius: 22,
          isDark: false,
          mode: mode,
          tintColor: const Color(0xFF2563EB),
          tintAlpha: 0.4,
          fallbackSigma: 18,
        );
        expect(filter, isA<ui.ImageFilter>());
      }

      // Degenerate zero size must also safely return an ImageFilter fallback.
      final zeroFilter = LiquidGlassShaderProgram.createBackdropFilter(
        size: Size.zero,
        radius: 22,
        isDark: true,
        mode: LiquidGlassMode.liquid,
      );
      expect(zeroFilter, isA<ui.ImageFilter>());
    });
  });

  group('ClientSettings designSystem & liquidGlassMode serialization', () {
    test('round-trips snake_case JSON and supports camelCase + legacy JSON', () {
      const original = ClientSettings(
        designSystem: 'md3e',
        liquidGlassMode: 'hybrid',
      );
      final encoded = original.toJson();
      expect(encoded['design_system'], 'md3e');
      expect(encoded['liquid_glass_mode'], 'hybrid');

      final decodedSnake = ClientSettings.fromJson(encoded);
      expect(decodedSnake, original);
      expect(decodedSnake.designSystem, 'md3e');
      expect(decodedSnake.liquidGlassMode, 'hybrid');

      final decodedCamel = ClientSettings.fromJson(const <String, dynamic>{
        'designSystem': 'miuix',
        'liquidGlassMode': 'liquid',
      });
      expect(decodedCamel.designSystem, 'miuix');
      expect(decodedCamel.liquidGlassMode, 'liquid');

      // Legacy JSON without new keys falls back cleanly to defaults.
      final decodedLegacy = ClientSettings.fromJson(const <String, dynamic>{
        'skin': 'contrast',
        'theme_mode': 'dark',
      });
      expect(decodedLegacy.designSystem, 'liquid_glass');
      expect(decodedLegacy.liquidGlassMode, 'frosted');
      expect(decodedLegacy.themeMode, 'dark');

      final copied = decodedLegacy.copyWith(
        designSystem: 'miuix',
        liquidGlassMode: 'liquid',
      );
      expect(copied.designSystem, 'miuix');
      expect(copied.liquidGlassMode, 'liquid');
      expect(copied, isNot(decodedLegacy));
    });
  });
}
