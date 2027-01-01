import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';
import 'adaptive_design_kit.dart';

/// Compact appearance control: light/dark/system mode + 5 circular skin
/// swatches + ZH/EN language toggle.
class ThemeSkinPicker extends StatelessWidget {
  const ThemeSkinPicker({
    super.key,
    required this.themeMode,
    required this.onThemeModeChanged,
    required this.skin,
    required this.onSkinChanged,
    required this.langCode,
    required this.onLangCodeChanged,
    this.compact = false,
    this.strings,
  });

  final ThemeMode themeMode;
  final ValueChanged<ThemeMode> onThemeModeChanged;
  final BryfoSkin skin;
  final ValueChanged<BryfoSkin> onSkinChanged;
  final String langCode;
  final ValueChanged<String> onLangCodeChanged;
  final bool compact;
  final AppStrings? strings;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = strings ?? AppStrings.forLangCode(langCode);
    final brightness = Theme.of(context).brightness;
    final isZh = langCode.toLowerCase().startsWith('zh');

    return Wrap(
      spacing: compact ? 6 : 10,
      runSpacing: 8,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        _ThemeModeSegmentedPill(
          themeMode: themeMode,
          onChanged: onThemeModeChanged,
          compact: compact,
          strings: s,
        ),
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            for (final candidate in BryfoSkin.values)
              Padding(
                padding: EdgeInsets.symmetric(horizontal: compact ? 2 : 3),
                child: _SkinSwatch(
                  skin: candidate,
                  selected: candidate == skin,
                  label: s.skinNameByKey(candidate.key),
                  brightness: brightness,
                  compact: compact,
                  onTap: () => onSkinChanged(candidate),
                ),
              ),
          ],
        ),
        Tooltip(
          message: s.languageLabel,
          child: InkWell(
            onTap: () => onLangCodeChanged(isZh ? 'en' : 'zh'),
            borderRadius: BorderRadius.circular(c.buttonRadius),
            child: Container(
              height: compact ? 28 : 30,
              padding: EdgeInsets.symmetric(horizontal: compact ? 7 : 9),
              decoration: BoxDecoration(
                color: c.surfaceSecondary,
                borderRadius: BorderRadius.circular(c.buttonRadius),
                border: Border.all(
                  color: c.border,
                  width: c.borderWidth,
                ),
              ),
              child: Center(
                widthFactor: 1,
                child: Text(
                  isZh ? 'EN' : '中',
                  style: TextStyle(
                    fontSize: 11.5,
                    fontWeight: FontWeight.w600,
                    color: c.foreground,
                  ),
                ),
              ),
            ),
          ),
        ),
      ],
    );
  }
}

class _ThemeModeSegmentedPill extends StatelessWidget {
  const _ThemeModeSegmentedPill({
    required this.themeMode,
    required this.onChanged,
    required this.compact,
    required this.strings,
  });

  final ThemeMode themeMode;
  final ValueChanged<ThemeMode> onChanged;
  final bool compact;
  final AppStrings strings;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isSharp = c.buttonRadius == 0;
    final radius = isSharp ? 0.0 : (compact ? 14.0 : 16.0);
    final itemRadius = isSharp ? 0.0 : (compact ? 11.0 : 13.0);
    final itemSize = compact ? 26.0 : 28.0;

    final entries = <(ThemeMode, IconData, String)>[
      (ThemeMode.light, Icons.light_mode_outlined, strings.themeLight),
      (ThemeMode.dark, Icons.dark_mode_outlined, strings.themeDark),
      (ThemeMode.system, Icons.desktop_windows_outlined, strings.themeSystem),
    ];

    return Container(
      padding: const EdgeInsets.all(2),
      decoration: BoxDecoration(
        color: c.surfaceSecondary,
        borderRadius: BorderRadius.circular(radius),
        border: Border.all(color: c.border, width: c.borderWidth),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          for (final (mode, icon, label) in entries)
            Semantics(
              button: true,
              selected: themeMode == mode,
              label: label,
              child: Tooltip(
                message: label,
                excludeFromSemantics: true,
                child: InkWell(
                  onTap: () => onChanged(mode),
                  borderRadius: BorderRadius.circular(itemRadius),
                  child: AnimatedContainer(
                    duration: const Duration(milliseconds: 140),
                    width: itemSize,
                    height: compact ? 24 : 26,
                    alignment: Alignment.center,
                    decoration: BoxDecoration(
                      color: themeMode == mode ? c.surface : Colors.transparent,
                      borderRadius: BorderRadius.circular(itemRadius),
                      boxShadow: themeMode == mode && !isSharp
                          ? [
                              BoxShadow(
                                color: Colors.black.withValues(alpha: 0.08),
                                blurRadius: 2,
                                offset: const Offset(0, 1),
                              ),
                            ]
                          : null,
                    ),
                    child: Icon(
                      icon,
                      size: compact ? 14 : 15,
                      color: themeMode == mode ? c.foreground : c.muted,
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}
class _SkinSwatch extends StatelessWidget {
  const _SkinSwatch({
    required this.skin,
    required this.selected,
    required this.label,
    required this.brightness,
    required this.onTap,
    this.compact = false,
  });

  final BryfoSkin skin;
  final bool selected;
  final String label;
  final Brightness brightness;
  final VoidCallback onTap;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final swatch = BryfoThemes.colorsFor(skin, brightness);
    final isBrutalism = skin == BryfoSkin.brutalism;
    final size = compact ? 22.0 : 24.0;

    return Semantics(
      button: true,
      selected: selected,
      label: label,
      child: Tooltip(
        message: label,
        excludeFromSemantics: true,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(isBrutalism ? 0 : 12),
          child: Container(
            width: size,
            height: size,
            padding: const EdgeInsets.all(2),
            decoration: BoxDecoration(
              shape: isBrutalism ? BoxShape.rectangle : BoxShape.circle,
              border: Border.all(
                color: selected ? c.focus : c.border.withValues(alpha: 0.45),
                width: selected ? 2.0 : 1.0,
              ),
            ),
            child: DecoratedBox(
              decoration: BoxDecoration(
                shape: isBrutalism ? BoxShape.rectangle : BoxShape.circle,
                color: swatch.accent,
                border: Border.all(
                  color: swatch.background.withValues(alpha: 0.5),
                  width: 0.5,
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Visual 3-card selector for switching between `Liquid Glass`, `MIUIX`, and
/// `MD3E` with miniature live preview swatches built from real theme tokens.
class DesignSystemPicker extends StatelessWidget {
  const DesignSystemPicker({
    super.key,
    required this.value,
    required this.onChanged,
    this.strings,
    this.compact = false,
  });

  final BryfoDesignSystem value;
  final ValueChanged<BryfoDesignSystem> onChanged;
  final AppStrings? strings;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final s = strings ?? AppStrings.maybeOf(context);
    final entries = <(BryfoDesignSystem, String, String)>[
      (
        BryfoDesignSystem.liquidGlass,
        s.designLiquidGlass,
        s.designLiquidGlassDesc,
      ),
      (
        BryfoDesignSystem.miuix,
        s.designMiuix,
        s.designMiuixDesc,
      ),
      (
        BryfoDesignSystem.md3e,
        s.designMd3e,
        s.designMd3eDesc,
      ),
    ];

    return LayoutBuilder(
      builder: (context, constraints) {
        final useRow =
            constraints.hasBoundedWidth && constraints.maxWidth >= 340;
        if (useRow) {
          return IntrinsicHeight(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                for (var i = 0; i < entries.length; i++) ...[
                  if (i > 0) SizedBox(width: compact ? 8 : 10),
                  Expanded(
                    child: _DesignSystemCard(
                      system: entries[i].$1,
                      title: entries[i].$2,
                      subtitle: entries[i].$3,
                      selected: value == entries[i].$1,
                      compact: compact,
                      onTap: () => onChanged(entries[i].$1),
                    ),
                  ),
                ],
              ],
            ),
          );
        }

        return Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            for (var i = 0; i < entries.length; i++) ...[
              if (i > 0) const SizedBox(height: 8),
              _DesignSystemCard(
                system: entries[i].$1,
                title: entries[i].$2,
                subtitle: entries[i].$3,
                selected: value == entries[i].$1,
                compact: compact,
                onTap: () => onChanged(entries[i].$1),
              ),
            ],
          ],
        );
      },
    );
  }
}

class _DesignSystemCard extends StatelessWidget {
  const _DesignSystemCard({
    required this.system,
    required this.title,
    required this.subtitle,
    required this.selected,
    required this.compact,
    required this.onTap,
  });

  final BryfoDesignSystem system;
  final String title;
  final String subtitle;
  final bool selected;
  final bool compact;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final brightness = Theme.of(context).brightness;
    final preview = BryfoThemes.colorsForDesignSystem(system, brightness);
    final duration = BryfoMotion.durationFor(c.designSystem);
    final curve = BryfoMotion.curveFor(c.designSystem);
    final radius = switch (system) {
      BryfoDesignSystem.liquidGlass => 18.0,
      BryfoDesignSystem.miuix => 18.0,
      BryfoDesignSystem.md3e => 22.0,
    };

    return Semantics(
      button: true,
      selected: selected,
      label: '$title, $subtitle',
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(radius),
        child: AnimatedContainer(
          duration: duration,
          curve: curve,
          padding: EdgeInsets.all(compact ? 8 : 10),
          decoration: BoxDecoration(
            color: selected ? c.accentSoft.withValues(alpha: 0.45) : c.surface,
            borderRadius: BorderRadius.circular(radius),
            border: Border.all(
              color: selected ? c.accent : c.border,
              width: selected ? 2.0 : 1.0,
            ),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              _MiniSystemPreview(
                system: system,
                colors: preview,
                brightness: brightness,
                height: compact ? 50 : 62,
              ),
              SizedBox(height: compact ? 7 : 9),
              Row(
                children: [
                  Expanded(
                    child: Text(
                      title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: compact ? 12 : 13,
                        fontWeight: FontWeight.w700,
                        color: c.foreground,
                        height: 1.15,
                      ),
                    ),
                  ),
                  if (selected)
                    Container(
                      width: 18,
                      height: 18,
                      decoration: BoxDecoration(
                        color: c.accent,
                        shape: BoxShape.circle,
                      ),
                      child: Icon(
                        Icons.check_rounded,
                        size: 12,
                        color: c.accentForeground,
                      ),
                    ),
                ],
              ),
              if (!compact) ...[
                const SizedBox(height: 3),
                Text(
                  subtitle,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: BryfoTypography.minFontSize,
                    color: c.muted,
                    height: 1.25,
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

class _MiniSystemPreview extends StatelessWidget {
  const _MiniSystemPreview({
    required this.system,
    required this.colors,
    required this.brightness,
    required this.height,
  });

  final BryfoDesignSystem system;
  final BryfoColors colors;
  final Brightness brightness;
  final double height;

  @override
  Widget build(BuildContext context) {
    final isDark = brightness == Brightness.dark;

    return Container(
      height: height,
      width: double.infinity,
      padding: const EdgeInsets.all(6),
      decoration: BoxDecoration(
        color: colors.background,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(
          color: colors.border.withValues(alpha: isDark ? 0.6 : 0.4),
          width: 0.6,
        ),
      ),
      child: switch (system) {
        BryfoDesignSystem.liquidGlass => _buildLiquidGlass(isDark),
        BryfoDesignSystem.miuix => _buildMiuix(),
        BryfoDesignSystem.md3e => _buildMd3e(),
      },
    );
  }

  Widget _buildLiquidGlass(bool isDark) {
    return Stack(
      children: [
        Positioned(
          top: 2,
          left: 2,
          right: 2,
          child: Container(
            height: 22,
            padding: const EdgeInsets.symmetric(horizontal: 6),
            decoration: BoxDecoration(
              color: colors.surface,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: colors.border, width: 0.5),
            ),
            child: Row(
              children: [
                Container(
                  width: 10,
                  height: 10,
                  decoration: BoxDecoration(
                    color: colors.accentSoft,
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 4),
                Expanded(
                  child: Container(
                    height: 4,
                    decoration: BoxDecoration(
                      color: colors.muted.withValues(alpha: 0.35),
                      borderRadius: BorderRadius.circular(2),
                    ),
                  ),
                ),
              ],
            ),
          ),
        ),
        Positioned(
          left: 2,
          right: 2,
          bottom: 1,
          child: Row(
            children: [
              Expanded(
                child: Container(
                  height: 14,
                  decoration: BoxDecoration(
                    color: isDark
                        ? Colors.white.withValues(alpha: 0.16)
                        : Colors.white.withValues(alpha: 0.85),
                    borderRadius: BorderRadius.circular(999),
                    border: Border.all(
                      color: isDark
                          ? Colors.white.withValues(alpha: 0.25)
                          : const Color(0x180F172A),
                      width: 0.7,
                    ),
                  ),
                ),
              ),
              const SizedBox(width: 4),
              Container(
                width: 14,
                height: 14,
                decoration: BoxDecoration(
                  color: colors.accent,
                  shape: BoxShape.circle,
                ),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _buildMiuix() {
    return Column(
      mainAxisAlignment: MainAxisAlignment.spaceBetween,
      children: [
        Expanded(
          child: Container(
            width: double.infinity,
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
            decoration: ShapeDecoration(
              color: colors.surface,
              shape: ContinuousRectangleBorder(
                borderRadius: BorderRadius.circular(11),
              ),
            ),
            child: Row(
              children: [
                Container(
                  width: 18,
                  height: 8,
                  decoration: BoxDecoration(
                    color: colors.accentSoft,
                    borderRadius: BorderRadius.circular(999),
                  ),
                ),
                const SizedBox(width: 4),
                Expanded(
                  child: Container(
                    height: 4,
                    decoration: BoxDecoration(
                      color: colors.muted.withValues(alpha: 0.30),
                      borderRadius: BorderRadius.circular(2),
                    ),
                  ),
                ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 5),
        Row(
          children: [
            Expanded(
              child: Container(
                height: 13,
                padding: const EdgeInsets.all(2),
                decoration: BoxDecoration(
                  color: colors.surface,
                  borderRadius: BorderRadius.circular(999),
                ),
                child: Align(
                  alignment: Alignment.centerLeft,
                  child: Container(
                    width: 22,
                    decoration: BoxDecoration(
                      color: colors.accentSoft,
                      borderRadius: BorderRadius.circular(999),
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(width: 4),
            Container(
              width: 13,
              height: 13,
              decoration: BoxDecoration(
                color: colors.accent,
                shape: BoxShape.circle,
              ),
            ),
          ],
        ),
      ],
    );
  }

  Widget _buildMd3e() {
    return Column(
      mainAxisAlignment: MainAxisAlignment.spaceBetween,
      children: [
        Expanded(
          child: Column(
            children: [
              Expanded(
                child: Container(
                  width: double.infinity,
                  decoration: BoxDecoration(
                    color: colors.surface,
                    borderRadius: const BorderRadius.vertical(
                      top: Radius.circular(8),
                      bottom: Radius.circular(3),
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 2),
              Expanded(
                child: Container(
                  width: double.infinity,
                  decoration: BoxDecoration(
                    color: colors.surfaceContainerHigh,
                    borderRadius: const BorderRadius.vertical(
                      top: Radius.circular(3),
                      bottom: Radius.circular(8),
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
        const SizedBox(height: 5),
        Row(
          children: [
            Expanded(
              child: Container(
                height: 13,
                padding: const EdgeInsets.all(2),
                decoration: BoxDecoration(
                  color: colors.accentSoft,
                  borderRadius: BorderRadius.circular(999),
                ),
                child: Align(
                  alignment: Alignment.centerLeft,
                  child: Container(
                    width: 24,
                    decoration: BoxDecoration(
                      color: colors.accent,
                      borderRadius: BorderRadius.circular(999),
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(width: 4),
            Container(
              width: 14,
              height: 14,
              decoration: BoxDecoration(
                color: colors.tertiaryContainer,
                borderRadius: BorderRadius.circular(5),
              ),
            ),
          ],
        ),
      ],
    );
  }
}

/// Optical profile picker (`Frosted` / `Hybrid` / `Clear`) displayed when
/// [BryfoDesignSystem.liquidGlass] is active.
class LiquidGlassModePicker extends StatelessWidget {
  const LiquidGlassModePicker({
    super.key,
    required this.value,
    required this.onChanged,
    this.strings,
    this.compact = true,
  });

  final LiquidGlassMode value;
  final ValueChanged<LiquidGlassMode> onChanged;
  final AppStrings? strings;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = strings ?? AppStrings.maybeOf(context);

    return Row(
      mainAxisAlignment: MainAxisAlignment.spaceBetween,
      mainAxisSize: MainAxisSize.max,
      children: [
        Flexible(
          child: Text(
            s.liquidGlassModeTitle,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: compact ? 12.5 : 13.5,
              fontWeight: FontWeight.w500,
              color: c.foreground,
            ),
          ),
        ),
        const SizedBox(width: 10),
        BryfoAdaptiveSegmented<LiquidGlassMode>(
          compact: compact,
          value: value,
          onChanged: onChanged,
          options: <BryfoSegmentOption<LiquidGlassMode>>[
            BryfoSegmentOption<LiquidGlassMode>(
              value: LiquidGlassMode.frosted,
              label: s.liquidGlassModeFrosted,
            ),
            BryfoSegmentOption<LiquidGlassMode>(
              value: LiquidGlassMode.hybrid,
              label: s.liquidGlassModeHybrid,
            ),
            BryfoSegmentOption<LiquidGlassMode>(
              value: LiquidGlassMode.liquid,
              label: s.liquidGlassModeLiquid,
            ),
          ],
        ),
      ],
    );
  }
}
