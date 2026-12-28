import 'dart:async';
import 'dart:io' show Platform;

import 'package:bryfo_linux_webview/bryfo_linux_webview.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_inappwebview/flutter_inappwebview.dart';
import 'package:flutter_widget_from_html_core/flutter_widget_from_html_core.dart';
import 'package:html/dom.dart' as dom;
import 'package:html/parser.dart' as html_parser;
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../../core/l10n/l10n.dart';
import '../../../core/models/models.dart';
import '../../../core/theme/theme.dart';

/// Viewing engine mode for an email body.
enum MailBodyViewMode {
  /// L1 fast native rendering via `HtmlWidget` synced with active skin colors.
  nativeClean,

  /// L2 sandboxed WebView rendering (JS strictly disabled, color-scheme synced).
  sandboxedHtml,
}

/// Result of sanitizing and preparing raw email HTML for L1/L2 rendering.
@immutable
class MailHtmlSanitizeResult {
  const MailHtmlSanitizeResult({
    required this.html,
    required this.blockedImageCount,
    required this.trackingPixelCount,
    required this.hasExternalImages,
  });

  final String html;
  final int blockedImageCount;
  final int trackingPixelCount;
  final bool hasExternalImages;
}

/// Pure, unit-tested complexity analyzer & sanitizer for Bryfo's dual-layer
/// HTML mail rendering engine.
abstract final class MailBodyComplexityAnalyzer {
  static final RegExp _complexCssRe = RegExp(
    r'(@media|mso-|display\s*:\s*(flex|grid|table|inline-block)|position\s*:\s*(absolute|fixed)|border-collapse|background-color\s*:|max-width\s*:)',
    caseSensitive: false,
  );
  static final RegExp _styleTagRe =
      RegExp(r'<style\b[^>]*>([\s\S]*?)</style>', caseSensitive: false);
  static final RegExp _inlineStyleRe =
      RegExp(r'\bstyle\s*=', caseSensitive: false);
  static final RegExp _tableTagRe =
      RegExp(r'<table\b[^>]*>', caseSensitive: false);
  static final RegExp _layoutTableAttrRe = RegExp(
    r'<table\b[^>]*(role\s*=\s*["' "'" r']?presentation|cellpadding|cellspacing|bgcolor|width\s*=)',
    caseSensitive: false,
  );
  static final RegExp _cssUrlRe = RegExp(
    r'url\s*\(\s*["' "'" r']?\s*https?://[^)]+\)',
    caseSensitive: false,
  );
  static final RegExp _safeDataImageRe = RegExp(
    r'^data:image/(png|jpeg|jpg|gif|webp);base64,[A-Za-z0-9+/=\s]+$',
    caseSensitive: false,
  );

  /// Returns `true` when [html] should be routed to the L2 sandboxed WebView
  /// (complex commercial newsletters, multi-column layout tables, rich CSS),
  /// or `false` when the fast L1 native `HtmlWidget` should be used.
  static bool shouldUseSandboxWebView(String html) {
    final trimmed = html.trim();
    if (trimmed.isEmpty) return false;

    final lower = trimmed.toLowerCase();

    // Full newsletter/marketing HTML document boilerplate with style/tables.
    final hasStyleBlock = _styleTagRe.hasMatch(lower);
    if (hasStyleBlock) {
      final styleMatches = _styleTagRe.allMatches(lower);
      for (final m in styleMatches) {
        final css = (m.group(1) ?? '').trim();
        if (css.length > 60 || _complexCssRe.hasMatch(css) || css.contains('{')) {
          return true;
        }
      }
    }

    // Nested or layout-attributed tables.
    final tableCount = _tableTagRe.allMatches(lower).length;
    if (tableCount >= 2 || _layoutTableAttrRe.hasMatch(lower)) {
      return true;
    }

    if (tableCount == 1) {
      final tdMatches = RegExp(r'<td\b', caseSensitive: false)
          .allMatches(lower)
          .length;
      final trMatches = RegExp(r'<tr\b', caseSensitive: false)
          .allMatches(lower)
          .length;
      if (tdMatches >= 4 && trMatches >= 2) {
        return true;
      }
    }

    // Microsoft Outlook conditional comments or marketing template markers.
    if (lower.contains('<!--[if') || lower.contains('mso-table')) {
      return true;
    }

    // Heavy inline CSS usage typical of transactional/newsletter templates.
    final inlineStyles = _inlineStyleRe.allMatches(lower).length;
    if (inlineStyles >= 5) return true;
    if (inlineStyles >= 2 && _complexCssRe.hasMatch(lower)) return true;

    return false;
  }

  /// Strips dangerous scripts/handlers/URIs, rewrites `cid:` images to
  /// authenticated attachment preview URLs, and blocks or proxies external
  /// remote images and tracking pixels.
  static MailHtmlSanitizeResult sanitizeAndPrepareHtml(
    String rawHtml, {
    required String baseUrl,
    List<AttachmentMeta> attachments = const [],
    bool allowRemoteImages = false,
  }) {
    if (rawHtml.trim().isEmpty) {
      return const MailHtmlSanitizeResult(
        html: '',
        blockedImageCount: 0,
        trackingPixelCount: 0,
        hasExternalImages: false,
      );
    }

    final cleanBase = baseUrl.endsWith('/')
        ? baseUrl.substring(0, baseUrl.length - 1)
        : baseUrl;

    final cidMap = <String, String>{};
    for (final att in attachments) {
      final cid = (att.contentId ?? '').trim();
      if (cid.isEmpty) continue;
      final normalized = cid.replaceAll(RegExp(r'^<|>$'), '').toLowerCase();
      cidMap[normalized] =
          '$cleanBase/api/v1/attachments/${Uri.encodeComponent(att.id)}?preview=1';
    }

    final fragment = html_parser.parseFragment(rawHtml);

    // 1. Remove active/executable elements completely.
    const blockedTags = <String>[
      'script',
      'noscript',
      'object',
      'embed',
      'applet',
      'iframe',
      'frame',
      'frameset',
      'form',
      'input',
      'button',
      'textarea',
      'select',
      'base',
      'link',
      'meta',
      'svg',
    ];
    for (final tag in blockedTags) {
      for (final el in fragment.querySelectorAll(tag).toList()) {
        el.remove();
      }
    }

    var blockedImageCount = 0;
    var trackingPixelCount = 0;
    var hasExternalImages = false;

    void walk(dom.Node node) {
      for (final child in node.nodes.toList()) {
        if (child is dom.Element) {
          final tag = child.localName?.toLowerCase() ?? '';

          // Strip all inline event handlers (on*) and dangerous attributes.
          final attrsToRemove = <Object>[];
          child.attributes.forEach((key, value) {
            final k = key.toString().toLowerCase();
            if (k.startsWith('on') ||
                k == 'formaction' ||
                k == 'xlink:href' ||
                k == 'srcdoc') {
              attrsToRemove.add(key);
            } else if (k == 'style' && !allowRemoteImages) {
              if (_cssUrlRe.hasMatch(value)) {
                hasExternalImages = true;
                blockedImageCount++;
                final scrubbed = value.replaceAll(_cssUrlRe, 'none');
                child.attributes[key] = scrubbed;
              }
            } else if (k == 'style' &&
                value.toLowerCase().contains('expression(')) {
              attrsToRemove.add(key);
            }
          });
          for (final k in attrsToRemove) {
            child.attributes.remove(k);
          }

          if (tag == 'a') {
            final href = (child.attributes['href'] ?? '').trim();
            if (!_isSafeLinkUrl(href)) {
              child.attributes.remove('href');
            } else {
              child.attributes['rel'] = 'noopener noreferrer';
            }
          } else if (tag == 'img') {
            final src = (child.attributes['src'] ?? '').trim();
            child.attributes.remove('srcset');

            if (src.toLowerCase().startsWith('cid:')) {
              final cid = src
                  .substring(4)
                  .trim()
                  .replaceAll(RegExp(r'^<|>$'), '')
                  .toLowerCase();
              final resolved = cidMap[cid];
              if (resolved != null) {
                child.attributes['src'] = resolved;
              } else {
                child.remove();
                continue;
              }
            } else if (src.toLowerCase().startsWith('data:')) {
              if (!_safeDataImageRe.hasMatch(src)) {
                child.remove();
                continue;
              }
            } else if (_isHttpUrl(src)) {
              hasExternalImages = true;
              final isTracker = _looksLikeTrackingPixel(child, src);
              if (isTracker) trackingPixelCount++;

              if (allowRemoteImages && cleanBase.isNotEmpty) {
                child.attributes['src'] =
                    '$cleanBase/api/v1/proxy/image?url=${Uri.encodeQueryComponent(src)}';
              } else {
                blockedImageCount++;
                child.attributes.remove('src');
                child.attributes['data-bryfo-blocked-src'] = '1';
                // Hide blocked pixel spacers cleanly.
                if (isTracker) {
                  child.remove();
                  continue;
                }
              }
            } else if (src.isNotEmpty) {
              // Remove javascript:, file:, vbscript:, relative exploits.
              child.attributes.remove('src');
            }
          }

          walk(child);
        }
      }
    }

    walk(fragment);

    return MailHtmlSanitizeResult(
      html: fragment.outerHtml,
      blockedImageCount: blockedImageCount,
      trackingPixelCount: trackingPixelCount,
      hasExternalImages: hasExternalImages,
    );
  }

  /// Wraps sanitized HTML into a full sandboxed document with dark/light
  /// `color-scheme` and background strictly synced to [backgroundHex] /
  /// [foregroundHex] to avoid white flashes in dark mode (`DESIGN.md`).
  static String wrapSandboxDocument({
    required String sanitizedHtml,
    required String backgroundHex,
    required String foregroundHex,
    required String accentHex,
    required bool isDark,
  }) {
    final scheme = isDark ? 'dark' : 'light';
    return '''<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="$scheme">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src http: https: data:; style-src 'unsafe-inline'; font-src data:;">
<style>
  :root { color-scheme: $scheme; }
  html, body {
    margin: 0;
    padding: 12px 14px;
    background-color: $backgroundHex !important;
    color: $foregroundHex !important;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Noto Sans SC", Roboto, sans-serif;
    font-size: 14px;
    line-height: 1.55;
    word-wrap: break-word;
    overflow-wrap: anywhere;
  }
  a { color: $accentHex; }
  img { max-width: 100%; height: auto; }
  pre, code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; }
  blockquote {
    margin: 8px 0;
    padding-left: 12px;
    border-left: 3px solid ${isDark ? '#52525B' : '#D4D4D8'};
    opacity: 0.88;
  }
</style>
</head>
<body>$sanitizedHtml</body>
</html>''';
  }

  static bool _isHttpUrl(String value) {
    final lower = value.toLowerCase();
    return lower.startsWith('http://') || lower.startsWith('https://');
  }

  static bool _isSafeLinkUrl(String value) {
    if (value.isEmpty) return false;
    final lower = value.toLowerCase();
    if (lower.startsWith('https://') ||
        lower.startsWith('http://') ||
        lower.startsWith('mailto:') ||
        lower.startsWith('tel:')) {
      return true;
    }
    return false;
  }

  static bool _looksLikeTrackingPixel(dom.Element img, String src) {
    final w = int.tryParse((img.attributes['width'] ?? '').replaceAll('px', '').trim());
    final h = int.tryParse((img.attributes['height'] ?? '').replaceAll('px', '').trim());
    if ((w != null && w <= 3) || (h != null && h <= 3)) return true;

    final style = (img.attributes['style'] ?? '').toLowerCase();
    if (RegExp(r'\b(width|height)\s*:\s*[0-2](\.\d+)?px').hasMatch(style)) {
      return true;
    }
    if (style.contains('display:none') || style.contains('display: none')) {
      return true;
    }

    final lowerSrc = src.toLowerCase();
    return lowerSrc.contains('/open?') ||
        lowerSrc.contains('/track/') ||
        lowerSrc.contains('pixel.gif') ||
        lowerSrc.contains('spacer.gif') ||
        lowerSrc.contains('beacon');
  }
}

/// Converts a Flutter [Color] to `#RRGGBB` CSS hex string.
String colorToCssHex(Color color) {
  final argb = color.toARGB32();
  final rgb = argb & 0x00FFFFFF;
  return '#${rgb.toRadixString(16).padLeft(6, '0')}';
}

/// Dual-layer HTML mail body renderer supporting L1 native `HtmlWidget` and
/// L2 sandboxed WebView (InAppWebView on mobile/macOS/Windows, WebKitGTK 4.1
/// launcher on Linux).
class MailBodyRenderer extends StatefulWidget {
  const MailBodyRenderer({
    super.key,
    required this.html,
    required this.plainText,
    required this.baseUrl,
    this.attachments = const [],
    this.allowRemoteImages = false,
    this.authHeaders = const {},
    this.title = 'Email',
    this.initialMode,
    this.onBlockedInfo,
    this.onLinkTap,
    this.linuxWebviewAvailableOverride,
    this.sandboxWidgetBuilder,
  });

  final String html;
  final String plainText;
  final String baseUrl;
  final List<AttachmentMeta> attachments;
  final bool allowRemoteImages;
  final Map<String, String> authHeaders;
  final String title;
  final MailBodyViewMode? initialMode;
  final void Function(int blockedImages, int trackingPixels)? onBlockedInfo;
  final Future<void> Function(String url)? onLinkTap;

  /// Optional test override for Linux WebKitGTK availability.
  final bool? linuxWebviewAvailableOverride;

  /// Optional test override builder for the L2 sandboxed view.
  final Widget Function(BuildContext context, String documentHtml)?
      sandboxWidgetBuilder;

  @override
  State<MailBodyRenderer> createState() => _MailBodyRendererState();
}

class _MailBodyRendererState extends State<MailBodyRenderer> {
  late MailBodyViewMode _mode;
  late bool _recommendedSandbox;
  late MailHtmlSanitizeResult _prepared;
  bool _linuxWebviewAvailable = false;
  double _webviewHeight = 360;

  @override
  void initState() {
    super.initState();
    _recompute();
    _mode = widget.initialMode ??
        (_recommendedSandbox
            ? MailBodyViewMode.sandboxedHtml
            : MailBodyViewMode.nativeClean);
    _checkLinuxWebview();
  }

  @override
  void didUpdateWidget(covariant MailBodyRenderer oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.html != widget.html ||
        oldWidget.allowRemoteImages != widget.allowRemoteImages ||
        oldWidget.baseUrl != widget.baseUrl ||
        oldWidget.attachments != widget.attachments) {
      _recompute();
    }
  }

  void _checkLinuxWebview() {
    if (widget.linuxWebviewAvailableOverride != null) {
      _linuxWebviewAvailable = widget.linuxWebviewAvailableOverride!;
      return;
    }
    if (!kIsWeb && Platform.isLinux) {
      unawaited(
        BryfoLinuxWebview.isAvailable().then((ok) {
          if (mounted && ok != _linuxWebviewAvailable) {
            setState(() => _linuxWebviewAvailable = ok);
          }
        }),
      );
    }
  }

  void _recompute() {
    final sourceHtml = widget.html.trim().isNotEmpty
        ? widget.html
        : _plainTextToHtml(widget.plainText);
    _recommendedSandbox =
        MailBodyComplexityAnalyzer.shouldUseSandboxWebView(widget.html);
    _prepared = MailBodyComplexityAnalyzer.sanitizeAndPrepareHtml(
      sourceHtml,
      baseUrl: widget.baseUrl,
      attachments: widget.attachments,
      allowRemoteImages: widget.allowRemoteImages,
    );
    if (widget.onBlockedInfo != null) {
      final b = _prepared.blockedImageCount;
      final t = _prepared.trackingPixelCount;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) widget.onBlockedInfo?.call(b, t);
      });
    }
  }

  static String _plainTextToHtml(String text) {
    if (text.trim().isEmpty) return '';
    final escaped = text
        .replaceAll('&', '&amp;')
        .replaceAll('<', '&lt;')
        .replaceAll('>', '&gt;');
    final linked = escaped.replaceAllMapped(
      RegExp(r'https?://[^\s<>"]+', caseSensitive: false),
      (m) {
        final url = m.group(0)!;
        return '<a href="$url">$url</a>';
      },
    );
    return '<div style="white-space:pre-wrap">${linked.replaceAll('\n', '<br>')}</div>';
  }

  Future<bool> _handleLinkTap(String url) async {
    if (widget.onLinkTap != null) {
      await widget.onLinkTap!(url);
      return true;
    }
    final uri = Uri.tryParse(url);
    if (uri == null) return false;
    final scheme = uri.scheme.toLowerCase();
    if (scheme != 'http' && scheme != 'https' && scheme != 'mailto' && scheme != 'tel') {
      return false;
    }
    try {
      return await launchUrl(uri, mode: LaunchMode.externalApplication);
    } catch (_) {
      return false;
    }
  }

  String _sandboxDoc(BuildContext context) {
    final c = context.bryfo;
    final isDark = context.isDark;
    return MailBodyComplexityAnalyzer.wrapSandboxDocument(
      sanitizedHtml: _prepared.html,
      backgroundHex: colorToCssHex(
        Color.alphaBlend(c.surface, c.background),
      ),
      foregroundHex: colorToCssHex(c.foreground),
      accentHex: colorToCssHex(c.accent),
      isDark: isDark,
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final isLinux = !kIsWeb && Platform.isLinux;
    final hasHtml = widget.html.trim().isNotEmpty;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (hasHtml)
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: Wrap(
              spacing: 8,
              runSpacing: 6,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                _ViewModeToggle(
                  mode: _mode,
                  onChanged: (next) => setState(() => _mode = next),
                  nativeLabel: s.viewModeNative,
                  originalLabel: s.viewModeOriginalHtml,
                ),
                if (isLinux && _linuxWebviewAvailable)
                  OutlinedButton.icon(
                    onPressed: () {
                      unawaited(
                        BryfoLinuxWebview.openHtmlViewer(
                          title: widget.title,
                          htmlContent: _sandboxDoc(context),
                          baseUrl: widget.baseUrl,
                          isDark: context.isDark,
                          headers: widget.authHeaders,
                        ),
                      );
                    },
                    icon: const Icon(Icons.open_in_new_rounded, size: 14),
                    label: Text(
                      s.isZh ? '在 WebKitGTK 沙箱中打开' : 'Open in WebKitGTK Sandbox',
                      style: const TextStyle(fontSize: 12),
                    ),
                    style: OutlinedButton.styleFrom(
                      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                      minimumSize: const Size(0, 28),
                    ),
                  ),
              ],
            ),
          ),
        if (_prepared.html.trim().isEmpty)
          Text(
            s.isZh ? '(无正文内容)' : '(No message body)',
            style: TextStyle(fontSize: 13, color: c.muted, fontStyle: FontStyle.italic),
          )
        else if (_mode == MailBodyViewMode.sandboxedHtml &&
            (widget.sandboxWidgetBuilder != null || !isLinux))
          _buildSandboxView(context)
        else
          _buildNativeL1(context),
      ],
    );
  }

  Widget _buildNativeL1(BuildContext context) {
    final c = context.bryfo;
    return SelectionArea(
      child: DefaultTextStyle(
        style: TextStyle(
          fontSize: 13.5,
          height: 1.55,
          color: c.foreground,
        ),
        child: HtmlWidget(
          _prepared.html,
          baseUrl: widget.baseUrl.isNotEmpty ? Uri.tryParse(widget.baseUrl) : null,
          textStyle: TextStyle(
            fontSize: 13.5,
            height: 1.55,
            color: c.foreground,
          ),
          onTapUrl: _handleLinkTap,
          customStylesBuilder: (element) {
            final tag = element.localName?.toLowerCase();
            if (tag == 'a') {
              return <String, String>{
                'color': colorToCssHex(c.accentSoftForeground),
              };
            }
            if (tag == 'blockquote') {
              return <String, String>{
                'border-left': '3px solid ${colorToCssHex(c.border)}',
                'padding-left': '12px',
                'margin': '8px 0',
                'color': colorToCssHex(c.muted),
              };
            }
            if (tag == 'pre' || tag == 'code') {
              return <String, String>{
                'font-family': 'monospace',
                'background-color': colorToCssHex(c.surfaceSecondary),
              };
            }
            return null;
          },
          renderMode: RenderMode.column,
        ),
      ),
    );
  }

  Widget _buildSandboxView(BuildContext context) {
    final c = context.bryfo;
    final doc = _sandboxDoc(context);

    if (widget.sandboxWidgetBuilder != null) {
      return widget.sandboxWidgetBuilder!(context, doc);
    }

    final surfaceColor = Color.alphaBlend(c.surface, c.background);

    return Container(
      decoration: BoxDecoration(
        color: surfaceColor,
        borderRadius: BorderRadius.circular(c.radius),
        border: Border.fromBorderSide(c.secondaryBorder()),
      ),
      clipBehavior: Clip.antiAlias,
      child: SizedBox(
        height: _webviewHeight,
        child: InAppWebView(
          initialData: InAppWebViewInitialData(
            data: doc,
            baseUrl: widget.baseUrl.isNotEmpty
                ? WebUri(widget.baseUrl)
                : null,
            mimeType: 'text/html',
            encoding: 'utf-8',
          ),
          initialSettings: InAppWebViewSettings(
            javaScriptEnabled: false,
            javaScriptCanOpenWindowsAutomatically: false,
            transparentBackground: true,
            supportMultipleWindows: false,
            useShouldOverrideUrlLoading: true,
            allowsLinkPreview: false,
            mediaPlaybackRequiresUserGesture: true,
            allowFileAccess: false,
            allowContentAccess: false,
            allowUniversalAccessFromFileURLs: false,
            allowFileAccessFromFileURLs: false,
            isInspectable: false,
          ),
          shouldOverrideUrlLoading: (controller, action) async {
            final uri = action.request.url;
            if (uri != null) {
              final raw = uri.toString();
              if (raw.startsWith('http://') ||
                  raw.startsWith('https://') ||
                  raw.startsWith('mailto:') ||
                  raw.startsWith('tel:')) {
                await _handleLinkTap(raw);
                return NavigationActionPolicy.CANCEL;
              }
            }
            return NavigationActionPolicy.ALLOW;
          },
          onContentSizeChanged: (controller, oldSize, newSize) {
            if (!mounted) return;
            final target = newSize.height.clamp(120.0, 2400.0);
            if ((target - _webviewHeight).abs() > 16) {
              setState(() => _webviewHeight = target);
            }
          },
        ),
      ),
    );
  }
}

class _ViewModeToggle extends StatelessWidget {
  const _ViewModeToggle({
    required this.mode,
    required this.onChanged,
    required this.nativeLabel,
    required this.originalLabel,
  });

  final MailBodyViewMode mode;
  final ValueChanged<MailBodyViewMode> onChanged;
  final String nativeLabel;
  final String originalLabel;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Container(
      padding: const EdgeInsets.all(2),
      decoration: BoxDecoration(
        color: c.surfaceSecondary,
        borderRadius: BorderRadius.circular(c.buttonRadius),
        border: Border.fromBorderSide(c.secondaryBorder()),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          _ModeChip(
            label: nativeLabel,
            selected: mode == MailBodyViewMode.nativeClean,
            onTap: () => onChanged(MailBodyViewMode.nativeClean),
          ),
          _ModeChip(
            label: originalLabel,
            selected: mode == MailBodyViewMode.sandboxedHtml,
            onTap: () => onChanged(MailBodyViewMode.sandboxedHtml),
          ),
        ],
      ),
    );
  }
}

class _ModeChip extends StatelessWidget {
  const _ModeChip({
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    return Material(
      color: selected ? c.activePillBg : Colors.transparent,
      borderRadius: BorderRadius.circular((c.buttonRadius - 2).clamp(0, 8)),
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular((c.buttonRadius - 2).clamp(0, 8)),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
          child: Text(
            label,
            style: TextStyle(
              fontSize: BryfoTypography.minFontSize,
              fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
              color: selected ? c.foreground : c.muted,
            ),
          ),
        ),
      ),
    );
  }
}
