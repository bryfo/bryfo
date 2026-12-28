/// Visual skins supported by the Bryfo workspace, matching `web/src/styles/index.css`.
///
/// Serialization keys match the web client and backend preferences verbatim:
/// `'contrast'` (default), `'default'`, `'glass'`, `'mouve'`, `'brutalism'`.
enum BryfoSkin {
  contrast('contrast'),
  standard('default'),
  glass('glass'),
  mouve('mouve'),
  brutalism('brutalism');

  const BryfoSkin(this.key);

  /// Wire/storage identifier matching `html[data-skin="..."]`.
  final String key;

  /// Default Bryfo skin (WCAG AAA high contrast with 1.5px structural borders).
  static const BryfoSkin defaultSkin = BryfoSkin.contrast;

  /// Parses a persisted or remote skin identifier, falling back to [contrast].
  static BryfoSkin fromKey(String? raw) {
    final normalized = raw?.trim().toLowerCase();
    return switch (normalized) {
      'contrast' => BryfoSkin.contrast,
      'default' || 'standard' => BryfoSkin.standard,
      'glass' => BryfoSkin.glass,
      'mouve' => BryfoSkin.mouve,
      'brutalism' => BryfoSkin.brutalism,
      _ => BryfoSkin.contrast,
    };
  }
}
