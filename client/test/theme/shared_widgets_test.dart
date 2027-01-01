import 'package:bryfo_client/core/l10n/l10n.dart';
import 'package:bryfo_client/core/theme/theme.dart';
import 'package:bryfo_client/shared/widgets/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

Widget _wrap(
  Widget child, {
  BryfoSkin skin = BryfoSkin.contrast,
  Brightness brightness = Brightness.light,
}) {
  return MaterialApp(
    theme: BryfoThemes.build(skin, brightness),
    home: Scaffold(body: Center(child: child)),
  );
}

Widget _wrapSystem(
  Widget child, {
  required BryfoDesignSystem system,
  LiquidGlassMode glassMode = LiquidGlassMode.frosted,
  Brightness brightness = Brightness.light,
  Locale locale = const Locale('en'),
}) {
  return MaterialApp(
    locale: locale,
    theme: BryfoThemes.buildForDesignSystem(
      system,
      brightness,
      liquidGlassMode: glassMode,
    ),
    home: Scaffold(body: Center(child: child)),
  );
}

void main() {
  group('initialsOf', () {
    test('extracts CJK and Latin initials and strips annotations', () {
      expect(initialsOf('张三', 'zhang@example.com'), '张三');
      expect(initialsOf('李明（订阅）', 'li@example.com'), '李明');
      expect(initialsOf('Alice Bob (via GitHub)', 'ab@example.com'), 'AB');
      expect(initialsOf('Cloudflare [Alerts]', 'alerts@example.com'), 'CL');
      expect(initialsOf('', 'support@example.com'), 'SU');
      expect(initialsOf('', ''), '?');
    });
  });

  group('Address parsing helpers', () {
    test('parses quoted RFC 5322 addresses and deduplicates', () {
      final parsed = parseAddressInput(
        '"Doe, Jane" <jane@example.com>, bob@example.com; 测试@example.com',
      );
      expect(parsed.length, 3);
      expect(extractEmailAddress(parsed[0]), 'jane@example.com');
      expect(formatChipLabel(parsed[0]).label, 'Doe, Jane');
      expect(formatChipLabel(parsed[0]).valid, isTrue);
      expect(formatChipLabel('not-an-email').valid, isFalse);

      final merged = mergeAddressLists(
        <String>['jane@example.com'],
        '"Jane" <JANE@example.com>, alice@example.com',
      );
      expect(merged, <String>['jane@example.com', 'alice@example.com']);
    });
  });

  group('SenderAvatar', () {
    testWidgets('renders cleaned initials fallback without imageUrl',
        (tester) async {
      await tester.pumpWidget(
        _wrap(
          const SenderAvatar(
            name: 'GitHub (via Notifications)',
            email: 'noreply@example.com',
          ),
        ),
      );

      expect(find.text('GI'), findsOneWidget);
    });
  });

  group('OtpButton', () {
    testWidgets('copies code and toggles check icon feedback', (tester) async {
      String? copiedCode;
      await tester.pumpWidget(
        _wrap(
          OtpButton(
            code: '482910',
            unread: true,
            onCopy: (code) async {
              copiedCode = code;
              return true;
            },
          ),
        ),
      );

      expect(find.text('482910'), findsOneWidget);
      expect(find.byIcon(Icons.copy_rounded), findsOneWidget);

      await tester.tap(find.text('482910'));
      await tester.pump();

      expect(copiedCode, '482910');
      expect(find.byIcon(Icons.check_rounded), findsOneWidget);

      // Advance past feedback timer and verify reset.
      await tester.pump(const Duration(milliseconds: 1900));
      expect(find.byIcon(Icons.copy_rounded), findsOneWidget);
    });
  });

  group('AddressChipInput', () {
    testWidgets('adds chips on submit, picks suggestion, and removes chips',
        (tester) async {
      var values = <String>['alice@example.com'];

      await tester.pumpWidget(
        _wrap(
          StatefulBuilder(
            builder: (context, setState) {
              return SizedBox(
                width: 420,
                child: AddressChipInput(
                  label: 'To',
                  values: values,
                  suggestions: const [
                    AddressSuggestion(
                      displayName: 'Bob Smith',
                      email: 'bob@example.com',
                    ),
                  ],
                  onChanged: (next) => setState(() => values = next),
                ),
              );
            },
          ),
        ),
      );

      expect(find.text('alice@example.com'), findsOneWidget);

      // Enter text to reveal autocomplete suggestion.
      await tester.enterText(find.byType(TextField), 'bob');
      await tester.pump();
      expect(find.text('Bob Smith'), findsOneWidget);

      await tester.tap(find.text('Bob Smith'));
      await tester.pump();
      expect(values.length, 2);
      expect(find.text('Bob Smith'), findsOneWidget);

      // Remove first chip.
      await tester.tap(find.byIcon(Icons.close_rounded).first);
      await tester.pump();
      expect(values.length, 1);
      expect(find.text('alice@example.com'), findsNothing);
    });
  });

  group('BryfoButton', () {
    testWidgets('ghost button has NO border even in contrast skin',
        (tester) async {
      await tester.pumpWidget(
        _wrap(
          BryfoButton(
            variant: BryfoButtonVariant.ghost,
            label: 'Cancel',
            onPressed: () {},
          ),
          skin: BryfoSkin.contrast,
        ),
      );

      final material = tester.widget<Material>(
        find
            .ancestor(
              of: find.text('Cancel'),
              matching: find.byType(Material),
            )
            .first,
      );
      final shape = material.shape as RoundedRectangleBorder;
      expect(shape.side, BorderSide.none);
      expect(material.color, Colors.transparent);
    });

    testWidgets('secondary button preserves 1.5px border in contrast skin',
        (tester) async {
      await tester.pumpWidget(
        _wrap(
          BryfoButton(
            variant: BryfoButtonVariant.secondary,
            label: 'Save',
            onPressed: () {},
          ),
          skin: BryfoSkin.contrast,
        ),
      );

      final material = tester.widget<Material>(
        find
            .ancestor(
              of: find.text('Save'),
              matching: find.byType(Material),
            )
            .first,
      );
      final shape = material.shape as RoundedRectangleBorder;
      expect(shape.side.width, 1.5);
    });
  });

  group('BryfoLogo', () {
    testWidgets('renders cleanly with vector fallback', (tester) async {
      await tester.pumpWidget(_wrap(const BryfoLogo(size: 40, useVectorFallback: true)));
      expect(find.byType(BryfoLogo), findsOneWidget);
      expect(find.byType(CustomPaint), findsWidgets);
    });
  });

  group('MarkdownContent', () {
    testWidgets('renders fenced code block with language header and copy action',
        (tester) async {
      expect(isSafeMarkdownHref('https://example.com'), isTrue);
      expect(isSafeMarkdownHref('mailto:hi@example.com'), isTrue);
      expect(isSafeMarkdownHref('javascript:alert(1)'), isFalse);

      await tester.pumpWidget(
        _wrap(
          const SizedBox(
            width: 360,
            child: MarkdownContent(
              content: 'Hello **Bryfo**\n\n```dart\nprint(1);\n```',
            ),
          ),
        ),
      );

      expect(find.text('DART'), findsOneWidget);
      expect(find.text('print(1);'), findsOneWidget);
      expect(find.byIcon(Icons.copy_rounded), findsOneWidget);
    });
  });

  group('StepUpDialog', () {
    testWidgets('shows error on null token and pops with valid token',
        (tester) async {
      String? result;
      var attempt = 0;

      await tester.pumpWidget(
        MaterialApp(
          theme: BryfoThemes.build(BryfoSkin.contrast, Brightness.light),
          home: Builder(
            builder: (context) => ElevatedButton(
              onPressed: () async {
                result = await showStepUpDialog(
                  context,
                  hasTotp: true,
                  hasPassword: false,
                  hasOidc: false,
                  strings: AppStrings.en,
                  onSubmit: ({password, totpCode}) async {
                    attempt += 1;
                    if (attempt == 1) return null;
                    return totpCode == '123456' ? 'step-tok-ok' : null;
                  },
                );
              },
              child: const Text('Open'),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      await tester.enterText(find.byType(TextField), '000000');
      await tester.tap(find.text(AppStrings.en.stepUpVerify));
      await tester.pumpAndSettle();
      expect(find.text(AppStrings.en.stepUpFailed), findsOneWidget);

      await tester.enterText(find.byType(TextField), '123456');
      await tester.tap(find.text(AppStrings.en.stepUpVerify));
      await tester.pumpAndSettle();
      expect(result, 'step-tok-ok');
    });
  });

  group('ThemeSkinPicker', () {
    testWidgets('switches skin and language callbacks', (tester) async {
      final semantics = tester.ensureSemantics();
      try {
        BryfoSkin? pickedSkin;
        String? pickedLang;

        await tester.pumpWidget(
          _wrap(
            ThemeSkinPicker(
              themeMode: ThemeMode.light,
              onThemeModeChanged: (_) {},
              skin: BryfoSkin.contrast,
              onSkinChanged: (s) => pickedSkin = s,
              langCode: 'zh',
              onLangCodeChanged: (l) => pickedLang = l,
            ),
          ),
        );

        await tester.tap(find.text('EN'));
        expect(pickedLang, 'en');

        await tester.tap(find.bySemanticsLabel(AppStrings.zh.skinMouve));
        expect(pickedSkin, BryfoSkin.mouve);
      } finally {
        semantics.dispose();
      }
    });
  });

  group('AppStrings bilingual coverage & error translation', () {
    test('translates all key machine error codes in zh and en', () {
      const codes = <String>[
        'INSUFFICIENT_CREDITS',
        'STORAGE_QUOTA_EXCEEDED',
        'BYOK_SSRF_BLOCKED',
        'EMAIL_NOT_VERIFIED',
        'STEP_UP_REQUIRED',
        'STEP_UP_REAUTH_REQUIRED',
        'RATE_LIMITED',
        'TURNSTILE_FAILED',
        'PASSKEY_NOT_FOUND',
        'PASSKEY_OWNERSHIP_MISMATCH',
        'EMERGENCY_READ_ONLY',
        'OUTBOUND_SMTP_PAUSED',
        'AI_DISABLED',
        'MCP_DISABLED',
      ];

      for (final code in codes) {
        final zh = AppStrings.zh.translateErrorCode(code, 'FALLBACK');
        final en = AppStrings.en.translateErrorCode(code, 'FALLBACK');
        expect(zh, isNot('FALLBACK'), reason: 'zh missing $code');
        expect(en, isNot('FALLBACK'), reason: 'en missing $code');
        expect(zh, isNot(en));
      }

      expect(
        AppStrings.en.translateErrorCode('SOME_UNKNOWN', 'Custom fallback'),
        'Custom fallback',
      );
      expect(AppStrings.forLangCode('en-US'), AppStrings.en);
      expect(AppStrings.forLangCode('zh-CN'), AppStrings.zh);
      expect(AppStrings.of(const Locale('en')).skinStandard, 'Default');
      expect(AppStrings.of(const Locale('zh')).skinNameByKey('glass'), '毛玻璃');
    });
  });

  group('Adaptive 3-Design-System widgets', () {
    testWidgets('LiquidGlassSurface renders across all modes and tint states',
        (tester) async {
      for (final mode in LiquidGlassMode.values) {
        await tester.pumpWidget(
          _wrapSystem(
            LiquidGlassSurface(
              padding: const EdgeInsets.all(12),
              tintColor: mode == LiquidGlassMode.liquid
                  ? const Color(0xFF2563EB)
                  : null,
              tintAlpha: mode == LiquidGlassMode.liquid ? 0.5 : 0.0,
              child: Text('Glass ${mode.key}'),
            ),
            system: BryfoDesignSystem.liquidGlass,
            glassMode: mode,
          ),
        );
        expect(find.text('Glass ${mode.key}'), findsOneWidget);
      }

      // Guard inside unbounded Row width.
      await tester.pumpWidget(
        _wrapSystem(
          const Row(
            children: [
              LiquidGlassSurface(
                padding: EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                child: Text('Row Glass'),
              ),
            ],
          ),
          system: BryfoDesignSystem.liquidGlass,
        ),
      );
      expect(find.text('Row Glass'), findsOneWidget);
    });

    testWidgets('BryfoDesignSwitcherBar switches liquidGlass -> miuix -> md3e',
        (tester) async {
      var active = BryfoDesignSystem.liquidGlass;
      await tester.pumpWidget(
        MaterialApp(
          theme: BryfoThemes.buildForDesignSystem(active, Brightness.light),
          home: StatefulBuilder(
            builder: (context, setState) {
              return Scaffold(
                body: Center(
                  child: BryfoDesignSwitcherBar(
                    value: active,
                    strings: AppStrings.en,
                    onChanged: (next) => setState(() => active = next),
                  ),
                ),
              );
            },
          ),
        ),
      );

      await tester.tap(find.text(AppStrings.en.designMiuix));
      await tester.pumpAndSettle();
      expect(active, BryfoDesignSystem.miuix);

      await tester.tap(find.text(AppStrings.en.designMd3e));
      await tester.pumpAndSettle();
      expect(active, BryfoDesignSystem.md3e);

      await tester.tap(find.text(AppStrings.en.designLiquidGlass));
      await tester.pumpAndSettle();
      expect(active, BryfoDesignSystem.liquidGlass);
    });

    testWidgets(
        'BryfoAdaptiveSwitch shows checkmark only when checked in MD3E and toggles',
        (tester) async {
      // Checked MD3E -> shows checkmark
      await tester.pumpWidget(
        _wrapSystem(
          BryfoAdaptiveSwitch(value: true, onChanged: (_) {}),
          system: BryfoDesignSystem.md3e,
        ),
      );
      expect(find.byIcon(Icons.check_rounded), findsOneWidget);

      // Unchecked MD3E -> no checkmark
      await tester.pumpWidget(
        _wrapSystem(
          BryfoAdaptiveSwitch(value: false, onChanged: (_) {}),
          system: BryfoDesignSystem.md3e,
        ),
      );
      expect(find.byIcon(Icons.check_rounded), findsNothing);

      // Checked Liquid Glass & MIUIX -> no checkmark
      for (final sys in const [
        BryfoDesignSystem.liquidGlass,
        BryfoDesignSystem.miuix,
      ]) {
        await tester.pumpWidget(
          _wrapSystem(
            BryfoAdaptiveSwitch(
              key: ValueKey('switch_${sys.key}'),
              value: true,
              onChanged: (_) {},
            ),
            system: sys,
          ),
        );
        await tester.pumpAndSettle();
        expect(find.byIcon(Icons.check_rounded), findsNothing);
      }

      // Toggle callback + disabled behavior
      bool? nextValue;
      await tester.pumpWidget(
        _wrapSystem(
          BryfoAdaptiveSwitch(
            value: false,
            onChanged: (v) => nextValue = v,
          ),
          system: BryfoDesignSystem.miuix,
        ),
      );
      await tester.tap(find.byType(BryfoAdaptiveSwitch));
      expect(nextValue, isTrue);

      await tester.pumpWidget(
        _wrapSystem(
          const BryfoAdaptiveSwitch(value: false, onChanged: null),
          system: BryfoDesignSystem.miuix,
        ),
      );
      await tester.tap(find.byType(BryfoAdaptiveSwitch));
      expect(nextValue, isTrue);
    });

    testWidgets('BryfoAdaptiveSegmented adapts across all 3 systems',
        (tester) async {
      for (final sys in BryfoDesignSystem.values) {
        String selected = 'a';
        await tester.pumpWidget(
          _wrapSystem(
            StatefulBuilder(
              key: ValueKey('seg_${sys.key}'),
              builder: (context, setState) => BryfoAdaptiveSegmented<String>(
                value: selected,
                onChanged: (v) => setState(() => selected = v),
                options: const [
                  BryfoSegmentOption<String>(value: 'a', label: 'Alpha'),
                  BryfoSegmentOption<String>(value: 'b', label: 'Beta'),
                  BryfoSegmentOption<String>(value: 'c', label: 'Gamma'),
                ],
              ),
            ),
            system: sys,
          ),
        );
        await tester.pumpAndSettle();

        await tester.tap(find.text('Beta'));
        await tester.pumpAndSettle();
        expect(selected, 'b', reason: 'failed on ${sys.key}');
      }
    });

    testWidgets('BryfoAdaptiveFab handles tap and extended label across systems',
        (tester) async {
      for (final sys in BryfoDesignSystem.values) {
        var tapped = 0;
        await tester.pumpWidget(
          _wrapSystem(
            BryfoAdaptiveFab(
              extendedLabel: 'Compose',
              tooltip: 'New message',
              onPressed: () => tapped++,
            ),
            system: sys,
          ),
        );

        expect(find.text('Compose'), findsOneWidget);
        await tester.tap(find.byType(BryfoAdaptiveFab));
        await tester.pumpAndSettle();
        expect(tapped, 1, reason: 'FAB tap failed on ${sys.key}');
      }
    });

    testWidgets(
        'BryfoAdaptiveBottomBar renders 4 tabs, 99+ badge, and fires tab/compose callbacks',
        (tester) async {
      final items = const <BryfoNavTabItem>[
        BryfoNavTabItem(
          id: 'inbox',
          label: 'Inbox',
          icon: Icons.inbox_outlined,
          activeIcon: Icons.inbox_rounded,
          badge: 120,
        ),
        BryfoNavTabItem(
          id: 'brief',
          label: 'Brief',
          icon: Icons.auto_awesome_outlined,
          activeIcon: Icons.auto_awesome_rounded,
        ),
        BryfoNavTabItem(
          id: 'feed',
          label: 'Feed',
          icon: Icons.rss_feed_outlined,
          activeIcon: Icons.rss_feed_rounded,
        ),
        BryfoNavTabItem(
          id: 'settings',
          label: 'Settings',
          icon: Icons.settings_outlined,
          activeIcon: Icons.settings_rounded,
        ),
      ];

      for (final sys in BryfoDesignSystem.values) {
        String activeId = 'inbox';
        var composeCount = 0;

        await tester.pumpWidget(
          _wrapSystem(
            SizedBox(
              width: 390,
              child: StatefulBuilder(
                builder: (context, setState) => BryfoAdaptiveBottomBar(
                  items: items,
                  activeId: activeId,
                  onSelect: (id) => setState(() => activeId = id),
                  onCompose: () => composeCount++,
                  composeTooltip: 'Compose mail',
                ),
              ),
            ),
            system: sys,
          ),
        );

        expect(find.text('99+'), findsOneWidget);
        await tester.tap(find.byIcon(Icons.rss_feed_outlined));
        await tester.pumpAndSettle();
        expect(activeId, 'feed', reason: 'tab switch failed on ${sys.key}');

        await tester.tap(find.byType(BryfoAdaptiveFab));
        await tester.pumpAndSettle();
        expect(composeCount, 1, reason: 'compose FAB failed on ${sys.key}');
      }
    });

    testWidgets('BryfoAdaptiveActionBar fires actions across all 3 systems',
        (tester) async {
      for (final sys in BryfoDesignSystem.values) {
        var archived = false;
        var deleted = false;
        await tester.pumpWidget(
          _wrapSystem(
            BryfoAdaptiveActionBar(
              actions: [
                BryfoToolbarAction(
                  icon: Icons.archive_outlined,
                  tooltip: 'Archive',
                  active: true,
                  onPressed: () => archived = true,
                ),
                BryfoToolbarAction(
                  icon: Icons.delete_outline,
                  tooltip: 'Delete',
                  destructive: true,
                  onPressed: () => deleted = true,
                ),
              ],
            ),
            system: sys,
          ),
        );

        await tester.tap(find.byIcon(Icons.archive_outlined));
        await tester.tap(find.byIcon(Icons.delete_outline));
        expect(archived, isTrue, reason: 'archive failed on ${sys.key}');
        expect(deleted, isTrue, reason: 'delete failed on ${sys.key}');
      }
    });

    testWidgets(
        'DesignSystemPicker switches selection in both wide row and narrow column layouts',
        (tester) async {
      var selected = BryfoDesignSystem.liquidGlass;
      // Wide row layout
      await tester.pumpWidget(
        _wrapSystem(
          SizedBox(
            width: 560,
            child: StatefulBuilder(
              builder: (context, setState) => DesignSystemPicker(
                value: selected,
                strings: AppStrings.en,
                onChanged: (next) => setState(() => selected = next),
              ),
            ),
          ),
          system: BryfoDesignSystem.liquidGlass,
        ),
      );
      await tester.tap(find.text(AppStrings.en.designMiuix));
      await tester.pumpAndSettle();
      expect(selected, BryfoDesignSystem.miuix);

      // Narrow column layout
      await tester.pumpWidget(
        _wrapSystem(
          SizedBox(
            width: 280,
            child: StatefulBuilder(
              builder: (context, setState) => DesignSystemPicker(
                value: selected,
                strings: AppStrings.en,
                onChanged: (next) => setState(() => selected = next),
              ),
            ),
          ),
          system: BryfoDesignSystem.miuix,
        ),
      );
      await tester.tap(find.text(AppStrings.en.designMd3e));
      await tester.pumpAndSettle();
      expect(selected, BryfoDesignSystem.md3e);
    });

    testWidgets('LiquidGlassModePicker switches frosted -> hybrid -> liquid',
        (tester) async {
      var mode = LiquidGlassMode.frosted;
      await tester.pumpWidget(
        _wrapSystem(
          SizedBox(
            width: 420,
            child: StatefulBuilder(
              builder: (context, setState) => LiquidGlassModePicker(
                value: mode,
                strings: AppStrings.en,
                onChanged: (next) => setState(() => mode = next),
              ),
            ),
          ),
          system: BryfoDesignSystem.liquidGlass,
        ),
      );

      await tester.tap(find.text(AppStrings.en.liquidGlassModeHybrid));
      await tester.pumpAndSettle();
      expect(mode, LiquidGlassMode.hybrid);

      await tester.tap(find.text(AppStrings.en.liquidGlassModeLiquid));
      await tester.pumpAndSettle();
      expect(mode, LiquidGlassMode.liquid);
    });
  });
}
