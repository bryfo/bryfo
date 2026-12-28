import 'package:material_ui/material_ui.dart';

import '../../core/theme/theme.dart';

const int _maxFailedUrls = 500;
const Duration _failedUrlTtl = Duration(minutes: 5);
final Map<String, DateTime> _failedAvatarUrls = <String, DateTime>{};

bool _hasFailedUrl(String url) {
  final ts = _failedAvatarUrls[url];
  if (ts == null) return false;
  if (DateTime.now().difference(ts) > _failedUrlTtl) {
    _failedAvatarUrls.remove(url);
    return false;
  }
  return true;
}

void _recordFailedUrl(String url) {
  if (url.isEmpty) return;
  if (_failedAvatarUrls.length >= _maxFailedUrls &&
      !_failedAvatarUrls.containsKey(url)) {
    _failedAvatarUrls.remove(_failedAvatarUrls.keys.first);
  }
  _failedAvatarUrls[url] = DateTime.now();
}

/// Extracts a valid lowercased domain part from an email address, or empty string.
String extractSenderDomain(String? email) {
  if (email == null || email.isEmpty) return '';
  final idx = email.lastIndexOf('@');
  if (idx < 0) return '';
  final domain = email.substring(idx + 1).trim().toLowerCase();
  if (!domain.contains('.') || domain.contains(' ')) return '';
  return domain;
}

final RegExp _annotNoiseRe = RegExp(
  r'\([^)]*\)|（[^）]*）|\[[^\]]*\]|<[^>]*>',
);
final RegExp _wordTokenRe = RegExp(r'[\p{L}\p{N}]+', unicode: true);

/// Computes cleaned 2-char CJK or 2-letter Latin initials matching `web/src/lib/utils.ts`.
///
/// Strips parenthetical/bracketed suffixes such as `(via GitHub)` or `（订阅）`
/// before extracting up to two characters.
String initialsOf(String name, String email) {
  final rawName = name.trim();
  final cleanedName = rawName.replaceAll(_annotNoiseRe, ' ').trim();
  final base = cleanedName.isNotEmpty
      ? cleanedName
      : (rawName.isNotEmpty ? rawName : email.trim().split('@').first);

  final matches = _wordTokenRe.allMatches(base).map((m) => m.group(0)!).toList();
  if (matches.length >= 2) {
    final first = matches[0].characters.firstOrNull ?? '';
    final second = matches[1].characters.firstOrNull ?? '';
    return (first + second).toUpperCase();
  }
  if (matches.length == 1) {
    final token = matches[0];
    final two = token.characters.take(2).toString();
    return two.toUpperCase();
  }
  final fallbackSource = name.trim().isNotEmpty ? name.trim() : email.trim();
  final fallback = fallbackSource.characters.firstOrNull;
  return (fallback ?? '?').toUpperCase();
}

/// Deterministic tonal avatar palette (background, foreground) per brightness.
const List<(Color lightBg, Color lightFg, Color darkBg, Color darkFg)>
    _tonalPalettes = <(Color, Color, Color, Color)>[
  (Color(0xFFE0ECFF), Color(0xFF14428A), Color(0xFF1C2D4D), Color(0xFFBAD5FF)),
  (Color(0xFFE1F5EC), Color(0xFF0E5A3A), Color(0xFF163529), Color(0xFF9EE7C5)),
  (Color(0xFFF3E8FF), Color(0xFF562394), Color(0xFF2D1E42), Color(0xFFD9BCFF)),
  (Color(0xFFFFEFE0), Color(0xFF7D3B06), Color(0xFF3E2613), Color(0xFFFFC999)),
  (Color(0xFFE2F3F7), Color(0xFF0F5363), Color(0xFF16333B), Color(0xFFA0DFEC)),
  (Color(0xFFFCE7F0), Color(0xFF7C1F48), Color(0xFF3D1B2B), Color(0xFFF9B8D4)),
  (Color(0xFFECEEF8), Color(0xFF2F3878), Color(0xFF222645), Color(0xFFC2C9F5)),
  (Color(0xFFF0F4E1), Color(0xFF3F5411), Color(0xFF293216), Color(0xFFCFE09C)),
];

int _stableHash(String input) {
  var hash = 0x811c9dc5;
  for (final codeUnit in input.codeUnits) {
    hash ^= codeUnit;
    hash = (hash * 0x01000193) & 0x7fffffff;
  }
  return hash;
}

/// Unified sender avatar matching `web/src/components/SenderAvatar.tsx`.
///
/// Renders a BIMI/remote image when [imageUrl] is provided and loads cleanly,
/// otherwise falls back to a deterministic tonal circle (or square in
/// `brutalism` skin) displaying cleaned 2-char CJK or Latin initials.
class SenderAvatar extends StatefulWidget {
  const SenderAvatar({
    super.key,
    this.name = '',
    this.email = '',
    this.imageUrl,
    this.imageHeaders,
    this.size = 36,
    this.roundedSquare = false,
  });

  final String name;
  final String email;
  final String? imageUrl;
  final Map<String, String>? imageHeaders;
  final double size;
  final bool roundedSquare;

  @override
  State<SenderAvatar> createState() => _SenderAvatarState();
}

class _SenderAvatarState extends State<SenderAvatar> {
  late bool _imageFailed;

  @override
  void initState() {
    super.initState();
    _imageFailed = _shouldSkipImage(widget.imageUrl);
  }

  @override
  void didUpdateWidget(covariant SenderAvatar oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.imageUrl != widget.imageUrl) {
      _imageFailed = _shouldSkipImage(widget.imageUrl);
    }
  }

  bool _shouldSkipImage(String? url) {
    if (url == null || url.trim().isEmpty) return true;
    return _hasFailedUrl(url.trim());
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final isDark = context.isDark;
    final key = (widget.email.trim().isNotEmpty
            ? widget.email.trim()
            : widget.name.trim())
        .toLowerCase();
    final palette = _tonalPalettes[_stableHash(key) % _tonalPalettes.length];
    final bg = isDark ? palette.$3 : palette.$1;
    final fg = isDark ? palette.$4 : palette.$2;

    final BorderRadius borderRadius = c.useHardShadow
        ? BorderRadius.zero
        : (widget.roundedSquare
            ? BorderRadius.circular(widget.size * 0.28)
            : BorderRadius.circular(widget.size / 2));

    final initials = initialsOf(widget.name, widget.email);
    final fontSize = (widget.size * 0.36).clamp(11.0, 18.0);

    final fallback = Center(
      child: Text(
        initials,
        maxLines: 1,
        style: TextStyle(
          fontSize: fontSize,
          height: 1.0,
          fontWeight: FontWeight.w600,
          color: fg,
          letterSpacing: 0.2,
        ),
      ),
    );

    final url = widget.imageUrl?.trim();
    final showImage = url != null && url.isNotEmpty && !_imageFailed;

    return Container(
      width: widget.size,
      height: widget.size,
      clipBehavior: Clip.antiAlias,
      decoration: BoxDecoration(
        color: showImage ? Colors.white : bg,
        borderRadius: borderRadius,
        border: c.borderWidth > 1.0
            ? Border.all(
                color: c.border.withValues(alpha: isDark ? 0.35 : 0.22),
                width: 1.0,
              )
            : null,
      ),
      child: showImage
          ? Padding(
              padding: const EdgeInsets.all(2),
              child: Image.network(
                url,
                headers: widget.imageHeaders,
                fit: BoxFit.contain,
                filterQuality: FilterQuality.medium,
                errorBuilder: (_, _, _) {
                  _recordFailedUrl(url);
                  if (mounted && !_imageFailed) {
                    WidgetsBinding.instance.addPostFrameCallback((_) {
                      if (mounted) setState(() => _imageFailed = true);
                    });
                  }
                  return fallback;
                },
                loadingBuilder: (context, child, loadingProgress) {
                  if (loadingProgress == null) return child;
                  return fallback;
                },
              ),
            )
          : fallback,
    );
  }
}
