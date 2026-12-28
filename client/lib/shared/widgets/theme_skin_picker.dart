import 'package:material_ui/material_ui.dart';

import '../../core/l10n/l10n.dart';
import '../../core/theme/theme.dart';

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
