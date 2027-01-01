import 'package:flutter/foundation.dart';

/// Persistent local client preferences stored in SharedPreferences.
@immutable
class ClientSettings {
  const ClientSettings({
    this.skin = 'contrast',
    this.designSystem = 'liquid_glass',
    this.liquidGlassMode = 'frosted',
    this.themeMode = 'system',
    this.lang = 'system',
    this.localPort = 18470,
    this.trayHibernateAfterMinutes = 5,
    this.minimizeToTray = true,
    this.railMode = 'auto',
    this.syncIntervalMinutes = 15,
    this.wifiOnlySync = false,
    this.defaultCloudUrl = 'https://app.bryfo.com',
    this.autoCheckUpdates = true,
    this.skippedUpdateVersion,
    this.lastUpdateCheckAt,
  });

  /// UI skin identifier: e.g. 'contrast', 'neutral', 'soft'.
  final String skin;

  /// Flagship design system identifier: 'liquid_glass' | 'miuix' | 'md3e'.
  final String designSystem;

  /// Liquid Glass optical mode: 'frosted' | 'hybrid' | 'liquid'.
  final String liquidGlassMode;

  /// Theme mode: 'system' | 'light' | 'dark'.
  final String themeMode;

  /// Language preference: 'system' | 'zh-CN' | 'en'.
  final String lang;

  /// Preferred loopback port for embedded local engine.
  final int localPort;

  /// Idle duration (minutes) before tray mode hibernates the embedded backend.
  final int trayHibernateAfterMinutes;

  /// Whether closing the desktop window minimizes to system tray.
  final bool minimizeToTray;

  /// Sidebar rail behavior: 'auto' | 'always'.
  final String railMode;

  /// Background mail sync interval in minutes.
  final int syncIntervalMinutes;

  /// Whether background sync should only run on Wi-Fi / unmetered networks.
  final bool wifiOnlySync;

  /// Default Bryfo Cloud origin URL.
  final String defaultCloudUrl;

  /// Whether to check GitHub Releases automatically on app startup.
  final bool autoCheckUpdates;

  /// Semantic version explicitly skipped by the user (e.g. `0.4.2`).
  final String? skippedUpdateVersion;

  /// ISO-8601 UTC timestamp of the last automatic update check.
  final String? lastUpdateCheckAt;

  factory ClientSettings.fromJson(Map<String, dynamic> json) {
    return ClientSettings(
      skin: json['skin'] as String? ?? 'contrast',
      designSystem: json['design_system'] as String? ??
          json['designSystem'] as String? ??
          'liquid_glass',
      liquidGlassMode: json['liquid_glass_mode'] as String? ??
          json['liquidGlassMode'] as String? ??
          'frosted',
      themeMode: json['theme_mode'] as String? ??
          json['themeMode'] as String? ??
          'system',
      lang: json['lang'] as String? ?? 'system',
      localPort: (json['local_port'] as num?)?.toInt() ??
          (json['localPort'] as num?)?.toInt() ??
          18470,
      trayHibernateAfterMinutes:
          (json['tray_hibernate_after_minutes'] as num?)?.toInt() ??
              (json['trayHibernateAfterMinutes'] as num?)?.toInt() ??
              5,
      minimizeToTray: json['minimize_to_tray'] as bool? ??
          json['minimizeToTray'] as bool? ??
          true,
      railMode: json['rail_mode'] as String? ??
          json['railMode'] as String? ??
          'auto',
      syncIntervalMinutes: (json['sync_interval_minutes'] as num?)?.toInt() ??
          (json['syncIntervalMinutes'] as num?)?.toInt() ??
          15,
      wifiOnlySync: json['wifi_only_sync'] as bool? ??
          json['wifiOnlySync'] as bool? ??
          false,
      defaultCloudUrl: json['default_cloud_url'] as String? ??
          json['defaultCloudUrl'] as String? ??
          'https://app.bryfo.com',
      autoCheckUpdates: json['auto_check_updates'] as bool? ??
          json['autoCheckUpdates'] as bool? ??
          true,
      skippedUpdateVersion: json['skipped_update_version'] as String? ??
          json['skippedUpdateVersion'] as String?,
      lastUpdateCheckAt: json['last_update_check_at'] as String? ??
          json['lastUpdateCheckAt'] as String?,
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'skin': skin,
      'design_system': designSystem,
      'liquid_glass_mode': liquidGlassMode,
      'theme_mode': themeMode,
      'lang': lang,
      'local_port': localPort,
      'tray_hibernate_after_minutes': trayHibernateAfterMinutes,
      'minimize_to_tray': minimizeToTray,
      'rail_mode': railMode,
      'sync_interval_minutes': syncIntervalMinutes,
      'wifi_only_sync': wifiOnlySync,
      'default_cloud_url': defaultCloudUrl,
      'auto_check_updates': autoCheckUpdates,
      if (skippedUpdateVersion != null && skippedUpdateVersion!.isNotEmpty)
        'skipped_update_version': skippedUpdateVersion,
      if (lastUpdateCheckAt != null && lastUpdateCheckAt!.isNotEmpty)
        'last_update_check_at': lastUpdateCheckAt,
    };
  }

  ClientSettings copyWith({
    String? skin,
    String? designSystem,
    String? liquidGlassMode,
    String? themeMode,
    String? lang,
    int? localPort,
    int? trayHibernateAfterMinutes,
    bool? minimizeToTray,
    String? railMode,
    int? syncIntervalMinutes,
    bool? wifiOnlySync,
    String? defaultCloudUrl,
    bool? autoCheckUpdates,
    String? skippedUpdateVersion,
    bool clearSkippedUpdateVersion = false,
    String? lastUpdateCheckAt,
  }) {
    return ClientSettings(
      skin: skin ?? this.skin,
      designSystem: designSystem ?? this.designSystem,
      liquidGlassMode: liquidGlassMode ?? this.liquidGlassMode,
      themeMode: themeMode ?? this.themeMode,
      lang: lang ?? this.lang,
      localPort: localPort ?? this.localPort,
      trayHibernateAfterMinutes:
          trayHibernateAfterMinutes ?? this.trayHibernateAfterMinutes,
      minimizeToTray: minimizeToTray ?? this.minimizeToTray,
      railMode: railMode ?? this.railMode,
      syncIntervalMinutes: syncIntervalMinutes ?? this.syncIntervalMinutes,
      wifiOnlySync: wifiOnlySync ?? this.wifiOnlySync,
      defaultCloudUrl: defaultCloudUrl ?? this.defaultCloudUrl,
      autoCheckUpdates: autoCheckUpdates ?? this.autoCheckUpdates,
      skippedUpdateVersion: clearSkippedUpdateVersion
          ? null
          : (skippedUpdateVersion ?? this.skippedUpdateVersion),
      lastUpdateCheckAt: lastUpdateCheckAt ?? this.lastUpdateCheckAt,
    );
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is ClientSettings &&
          runtimeType == other.runtimeType &&
          skin == other.skin &&
          designSystem == other.designSystem &&
          liquidGlassMode == other.liquidGlassMode &&
          themeMode == other.themeMode &&
          lang == other.lang &&
          localPort == other.localPort &&
          trayHibernateAfterMinutes == other.trayHibernateAfterMinutes &&
          minimizeToTray == other.minimizeToTray &&
          railMode == other.railMode &&
          syncIntervalMinutes == other.syncIntervalMinutes &&
          wifiOnlySync == other.wifiOnlySync &&
          defaultCloudUrl == other.defaultCloudUrl &&
          autoCheckUpdates == other.autoCheckUpdates &&
          skippedUpdateVersion == other.skippedUpdateVersion &&
          lastUpdateCheckAt == other.lastUpdateCheckAt;

  @override
  int get hashCode => Object.hash(
        skin,
        designSystem,
        liquidGlassMode,
        themeMode,
        lang,
        localPort,
        trayHibernateAfterMinutes,
        minimizeToTray,
        railMode,
        syncIntervalMinutes,
        wifiOnlySync,
        defaultCloudUrl,
        autoCheckUpdates,
        skippedUpdateVersion,
        lastUpdateCheckAt,
      );
}
