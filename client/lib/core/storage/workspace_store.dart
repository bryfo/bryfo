import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../models/workspace_models.dart';
import 'client_settings.dart';

/// Persists workspaces, active workspace, onboarding state, trusted TLS cert
/// pins (for self-hosted servers only), and [ClientSettings].
///
/// Uses [SharedPreferences] in production and offers [WorkspaceStore.inMemory]
/// for fast isolated unit tests.
class WorkspaceStore extends ChangeNotifier {
  WorkspaceStore._({
    required this._prefs,
    required this._workspaces,
    required this._activeWorkspaceId,
    required this._onboardingCompleted,
    required this._trustedCerts,
    required this._settings,
  });

  static const String _kWorkspacesKey = 'bryfo.workspaces.v1';
  static const String _kActiveWorkspaceKey = 'bryfo.active_workspace_id.v1';
  static const String _kOnboardingCompletedKey =
      'bryfo.onboarding_completed.v1';
  static const String _kTrustedCertsKey = 'bryfo.trusted_certs.v1';
  static const String _kSettingsKey = 'bryfo.client_settings.v1';

  static const String cloudWorkspaceId = 'cloud';
  static const String localWorkspaceId = 'local';

  final SharedPreferences? _prefs;
  List<WorkspaceConfig> _workspaces;
  String? _activeWorkspaceId;
  bool _onboardingCompleted;
  Map<String, TrustedCertPin> _trustedCerts;
  ClientSettings _settings;

  /// Loads persisted state from [SharedPreferences].
  static Future<WorkspaceStore> load([SharedPreferences? prefs]) async {
    final sp = prefs ?? await SharedPreferences.getInstance();

    final workspaces = <WorkspaceConfig>[];
    final rawWorkspaces = sp.getString(_kWorkspacesKey);
    if (rawWorkspaces != null && rawWorkspaces.isNotEmpty) {
      try {
        final decoded = jsonDecode(rawWorkspaces);
        if (decoded is List) {
          for (final item in decoded) {
            if (item is Map<String, dynamic>) {
              workspaces.add(WorkspaceConfig.fromJson(item));
            }
          }
        }
      } catch (_) {
        // Ignore corrupted workspace blob and start clean.
      }
    }

    final activeId = sp.getString(_kActiveWorkspaceKey);
    final onboardingCompleted = sp.getBool(_kOnboardingCompletedKey) ?? false;

    final trustedCerts = <String, TrustedCertPin>{};
    final rawCerts = sp.getString(_kTrustedCertsKey);
    if (rawCerts != null && rawCerts.isNotEmpty) {
      try {
        final decoded = jsonDecode(rawCerts);
        if (decoded is Map<String, dynamic>) {
          decoded.forEach((key, value) {
            if (value is Map<String, dynamic>) {
              final pin = TrustedCertPin.fromJson(value);
              trustedCerts[key.toLowerCase()] = pin;
            }
          });
        }
      } catch (_) {
        // Ignore corrupted cert pin blob.
      }
    }

    ClientSettings settings = const ClientSettings();
    final rawSettings = sp.getString(_kSettingsKey);
    if (rawSettings != null && rawSettings.isNotEmpty) {
      try {
        final decoded = jsonDecode(rawSettings);
        if (decoded is Map<String, dynamic>) {
          settings = ClientSettings.fromJson(decoded);
        }
      } catch (_) {
        // Fall back to defaults.
      }
    }

    return WorkspaceStore._(
      prefs: sp,
      workspaces: workspaces,
      activeWorkspaceId: activeId,
      onboardingCompleted: onboardingCompleted,
      trustedCerts: trustedCerts,
      settings: settings,
    );
  }

  /// Creates an isolated in-memory store for unit tests and previews.
  factory WorkspaceStore.inMemory({
    List<WorkspaceConfig>? workspaces,
    String? activeWorkspaceId,
    bool onboardingCompleted = false,
    Map<String, TrustedCertPin>? trustedCerts,
    ClientSettings settings = const ClientSettings(),
  }) {
    return WorkspaceStore._(
      prefs: null,
      workspaces: List<WorkspaceConfig>.from(workspaces ?? const []),
      activeWorkspaceId: activeWorkspaceId,
      onboardingCompleted: onboardingCompleted,
      trustedCerts: trustedCerts != null
          ? trustedCerts.map((k, v) => MapEntry(k.toLowerCase(), v))
          : <String, TrustedCertPin>{},
      settings: settings,
    );
  }

  List<WorkspaceConfig> get workspaces => List.unmodifiable(_workspaces);
  String? get activeWorkspaceId => _activeWorkspaceId;
  bool get onboardingCompleted => _onboardingCompleted;
  ClientSettings get settings => _settings;
  Map<String, TrustedCertPin> get trustedCerts =>
      Map.unmodifiable(_trustedCerts);

  WorkspaceConfig? get activeWorkspace {
    if (_activeWorkspaceId == null) return null;
    for (final w in _workspaces) {
      if (w.id == _activeWorkspaceId) return w;
    }
    return null;
  }

  WorkspaceConfig? getWorkspaceById(String id) {
    for (final w in _workspaces) {
      if (w.id == id) return w;
    }
    return null;
  }

  Future<void> _persistWorkspaces() async {
    final prefs = _prefs;
    if (prefs == null) return;
    final encoded = jsonEncode(
      _workspaces.map((w) => w.toJson()).toList(growable: false),
    );
    await prefs.setString(_kWorkspacesKey, encoded);
  }

  Future<void> _persistActiveId() async {
    final prefs = _prefs;
    if (prefs == null) return;
    if (_activeWorkspaceId == null) {
      await prefs.remove(_kActiveWorkspaceKey);
    } else {
      await prefs.setString(_kActiveWorkspaceKey, _activeWorkspaceId!);
    }
  }

  Future<void> _persistCerts() async {
    final prefs = _prefs;
    if (prefs == null) return;
    final encoded = jsonEncode(
      _trustedCerts.map((k, v) => MapEntry(k, v.toJson())),
    );
    await prefs.setString(_kTrustedCertsKey, encoded);
  }

  Future<void> _persistSettings() async {
    final prefs = _prefs;
    if (prefs == null) return;
    await prefs.setString(_kSettingsKey, jsonEncode(_settings.toJson()));
  }

  static String _normalizeUrl(String raw) {
    final trimmed = raw.trim();
    if (trimmed.isEmpty) return '';
    return trimmed.endsWith('/')
        ? trimmed.substring(0, trimmed.length - 1)
        : trimmed;
  }

  /// Creates or updates the official Bryfo Cloud workspace.
  Future<WorkspaceConfig> upsertCloudWorkspace({
    String? baseUrl,
    String name = 'Bryfo Cloud',
    String? userEmail,
    String? userDisplayName,
    String? serverVersion,
    bool activate = true,
  }) async {
    final resolvedUrl = _normalizeUrl(baseUrl ?? _settings.defaultCloudUrl);
    final now = DateTime.now().toUtc();
    final idx = _workspaces.indexWhere((w) => w.id == cloudWorkspaceId);
    final updated = idx >= 0
        ? _workspaces[idx].copyWith(
            name: name,
            kind: WorkspaceKind.cloud,
            baseUrl: resolvedUrl,
            userEmail: userEmail,
            userDisplayName: userDisplayName,
            serverVersion: serverVersion,
            lastConnectedAt: now,
          )
        : WorkspaceConfig(
            id: cloudWorkspaceId,
            name: name,
            kind: WorkspaceKind.cloud,
            baseUrl: resolvedUrl,
            userEmail: userEmail,
            userDisplayName: userDisplayName,
            serverVersion: serverVersion,
            lastConnectedAt: now,
            createdAt: now,
          );
    if (idx >= 0) {
      _workspaces[idx] = updated;
    } else {
      _workspaces.add(updated);
    }
    if (activate) {
      _activeWorkspaceId = updated.id;
      await _persistActiveId();
    }
    await _persistWorkspaces();
    notifyListeners();
    return updated;
  }

  /// Creates or updates the embedded local single-user workspace.
  Future<WorkspaceConfig> upsertLocalWorkspace(
    String url, {
    String name = 'Local',
    String? serverVersion,
    bool activate = true,
  }) async {
    final resolvedUrl = _normalizeUrl(url);
    final now = DateTime.now().toUtc();
    final idx = _workspaces.indexWhere((w) => w.id == localWorkspaceId);
    final updated = idx >= 0
        ? _workspaces[idx].copyWith(
            name: name,
            kind: WorkspaceKind.local,
            baseUrl: resolvedUrl,
            serverVersion: serverVersion,
            lastConnectedAt: now,
          )
        : WorkspaceConfig(
            id: localWorkspaceId,
            name: name,
            kind: WorkspaceKind.local,
            baseUrl: resolvedUrl,
            serverVersion: serverVersion,
            lastConnectedAt: now,
            createdAt: now,
          );
    if (idx >= 0) {
      _workspaces[idx] = updated;
    } else {
      _workspaces.add(updated);
    }
    if (activate) {
      _activeWorkspaceId = updated.id;
      await _persistActiveId();
    }
    await _persistWorkspaces();
    notifyListeners();
    return updated;
  }

  /// Adds (or updates if [id] matches) a self-hosted workspace.
  Future<WorkspaceConfig> addSelfHostedWorkspace({
    String? id,
    required String baseUrl,
    String? name,
    String? userEmail,
    String? userDisplayName,
    String? serverVersion,
    bool activate = true,
  }) async {
    final resolvedUrl = _normalizeUrl(baseUrl);
    final uri = Uri.tryParse(resolvedUrl);
    final fallbackName =
        (uri != null && uri.host.isNotEmpty) ? uri.host : 'Self-Hosted';
    final now = DateTime.now().toUtc();
    final resolvedId = id ?? 'sh_${now.microsecondsSinceEpoch}';
    final idx = _workspaces.indexWhere((w) => w.id == resolvedId);
    final workspace = idx >= 0
        ? _workspaces[idx].copyWith(
            name: name ?? _workspaces[idx].name,
            kind: WorkspaceKind.selfHosted,
            baseUrl: resolvedUrl,
            userEmail: userEmail,
            userDisplayName: userDisplayName,
            serverVersion: serverVersion,
            lastConnectedAt: now,
          )
        : WorkspaceConfig(
            id: resolvedId,
            name: (name != null && name.trim().isNotEmpty)
                ? name.trim()
                : fallbackName,
            kind: WorkspaceKind.selfHosted,
            baseUrl: resolvedUrl,
            userEmail: userEmail,
            userDisplayName: userDisplayName,
            serverVersion: serverVersion,
            lastConnectedAt: now,
            createdAt: now,
          );
    if (idx >= 0) {
      _workspaces[idx] = workspace;
    } else {
      _workspaces.add(workspace);
    }
    if (activate) {
      _activeWorkspaceId = workspace.id;
      await _persistActiveId();
    }
    await _persistWorkspaces();
    notifyListeners();
    return workspace;
  }

  /// Updates an existing workspace record in place.
  Future<void> updateWorkspace(WorkspaceConfig workspace) async {
    final idx = _workspaces.indexWhere((w) => w.id == workspace.id);
    if (idx < 0) return;
    _workspaces[idx] = workspace;
    await _persistWorkspaces();
    notifyListeners();
  }

  /// Removes a workspace and updates [activeWorkspaceId] if it was removed.
  Future<void> removeWorkspace(String id) async {
    _workspaces.removeWhere((w) => w.id == id);
    if (_activeWorkspaceId == id) {
      _activeWorkspaceId = _workspaces.isNotEmpty ? _workspaces.first.id : null;
      await _persistActiveId();
    }
    await _persistWorkspaces();
    notifyListeners();
  }

  /// Switches the active workspace.
  Future<void> setActiveWorkspace(String? id) async {
    if (id != null && !_workspaces.any((w) => w.id == id)) return;
    _activeWorkspaceId = id;
    await _persistActiveId();
    notifyListeners();
  }

  /// Marks onboarding complete or incomplete.
  Future<void> setOnboardingCompleted(bool completed) async {
    _onboardingCompleted = completed;
    final prefs = _prefs;
    if (prefs != null) {
      await prefs.setBool(_kOnboardingCompletedKey, completed);
    }
    notifyListeners();
  }

  /// Persists updated [ClientSettings].
  Future<void> updateSettings(ClientSettings next) async {
    _settings = next;
    await _persistSettings();
    notifyListeners();
  }

  /// Stores a TOFU certificate pin for a self-hosted `host:port`.
  Future<void> trustCert({
    required String hostPort,
    required String sha256Fingerprint,
    String? subject,
    String? issuer,
    DateTime? expiresAt,
  }) async {
    final key = hostPort.trim().toLowerCase();
    final pin = TrustedCertPin(
      hostPort: key,
      sha256Fingerprint: TrustedCertPin.normalizeFingerprint(sha256Fingerprint),
      trustedAt: DateTime.now().toUtc(),
      subject: subject,
      issuer: issuer,
      expiresAt: expiresAt,
    );
    _trustedCerts[key] = pin;
    await _persistCerts();
    notifyListeners();
  }

  /// Removes a previously trusted TOFU certificate pin.
  Future<void> removeTrustedCert(String hostPort) async {
    final key = hostPort.trim().toLowerCase();
    if (_trustedCerts.remove(key) != null) {
      await _persistCerts();
      notifyListeners();
    }
  }

  /// Returns the pinned cert entry for [hostPort], if present.
  TrustedCertPin? getTrustedCert(String hostPort) =>
      _trustedCerts[hostPort.trim().toLowerCase()];

  /// Returns true iff [sha256Fingerprint] exactly matches the pinned cert for [hostPort].
  bool isCertTrusted(String hostPort, String sha256Fingerprint) {
    final pin = _trustedCerts[hostPort.trim().toLowerCase()];
    if (pin == null) return false;
    return pin.sha256Fingerprint ==
        TrustedCertPin.normalizeFingerprint(sha256Fingerprint);
  }
}
