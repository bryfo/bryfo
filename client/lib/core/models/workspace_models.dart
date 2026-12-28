import 'package:flutter/foundation.dart';

import 'auth_models.dart';

/// Deployment kind for a configured workspace.
enum WorkspaceKind {
  cloud('cloud'),
  selfHosted('self_hosted'),
  local('local');

  const WorkspaceKind(this.wireValue);
  final String wireValue;

  static WorkspaceKind fromWire(String? raw) {
    switch (raw) {
      case 'cloud':
        return WorkspaceKind.cloud;
      case 'self_hosted':
      case 'selfHosted':
        return WorkspaceKind.selfHosted;
      case 'local':
        return WorkspaceKind.local;
      default:
        return WorkspaceKind.selfHosted;
    }
  }
}

/// Persisted workspace entry representing a Bryfo Cloud, self-hosted, or local server.
@immutable
class WorkspaceConfig {
  const WorkspaceConfig({
    required this.id,
    required this.name,
    required this.kind,
    required this.baseUrl,
    this.userEmail,
    this.userDisplayName,
    this.serverVersion,
    this.lastConnectedAt,
    required this.createdAt,
  });

  final String id;
  final String name;
  final WorkspaceKind kind;
  final String baseUrl;
  final String? userEmail;
  final String? userDisplayName;
  final String? serverVersion;
  final DateTime? lastConnectedAt;
  final DateTime createdAt;

  Uri get baseUri => Uri.parse(baseUrl);

  bool get isCloud => kind == WorkspaceKind.cloud;
  bool get isSelfHosted => kind == WorkspaceKind.selfHosted;
  bool get isLocal => kind == WorkspaceKind.local;

  factory WorkspaceConfig.fromJson(Map<String, dynamic> json) {
    return WorkspaceConfig(
      id: json['id'] as String? ?? '',
      name: json['name'] as String? ?? 'Bryfo',
      kind: WorkspaceKind.fromWire(json['kind'] as String?),
      baseUrl: json['base_url'] as String? ?? json['baseUrl'] as String? ?? '',
      userEmail: json['user_email'] as String?,
      userDisplayName: json['user_display_name'] as String?,
      serverVersion: json['server_version'] as String?,
      lastConnectedAt: json['last_connected_at'] != null
          ? DateTime.tryParse(json['last_connected_at'] as String)
          : null,
      createdAt: json['created_at'] != null
          ? DateTime.tryParse(json['created_at'] as String) ??
              DateTime.fromMillisecondsSinceEpoch(0, isUtc: true)
          : DateTime.fromMillisecondsSinceEpoch(0, isUtc: true),
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'id': id,
      'name': name,
      'kind': kind.wireValue,
      'base_url': baseUrl,
      if (userEmail != null) 'user_email': userEmail,
      if (userDisplayName != null) 'user_display_name': userDisplayName,
      if (serverVersion != null) 'server_version': serverVersion,
      if (lastConnectedAt != null)
        'last_connected_at': lastConnectedAt!.toUtc().toIso8601String(),
      'created_at': createdAt.toUtc().toIso8601String(),
    };
  }

  WorkspaceConfig copyWith({
    String? id,
    String? name,
    WorkspaceKind? kind,
    String? baseUrl,
    String? userEmail,
    bool clearUserEmail = false,
    String? userDisplayName,
    bool clearUserDisplayName = false,
    String? serverVersion,
    DateTime? lastConnectedAt,
    DateTime? createdAt,
  }) {
    return WorkspaceConfig(
      id: id ?? this.id,
      name: name ?? this.name,
      kind: kind ?? this.kind,
      baseUrl: baseUrl ?? this.baseUrl,
      userEmail: clearUserEmail ? null : (userEmail ?? this.userEmail),
      userDisplayName: clearUserDisplayName
          ? null
          : (userDisplayName ?? this.userDisplayName),
      serverVersion: serverVersion ?? this.serverVersion,
      lastConnectedAt: lastConnectedAt ?? this.lastConnectedAt,
      createdAt: createdAt ?? this.createdAt,
    );
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is WorkspaceConfig &&
          runtimeType == other.runtimeType &&
          id == other.id &&
          name == other.name &&
          kind == other.kind &&
          baseUrl == other.baseUrl &&
          userEmail == other.userEmail &&
          userDisplayName == other.userDisplayName &&
          serverVersion == other.serverVersion &&
          lastConnectedAt == other.lastConnectedAt &&
          createdAt == other.createdAt;

  @override
  int get hashCode => Object.hash(
        id,
        name,
        kind,
        baseUrl,
        userEmail,
        userDisplayName,
        serverVersion,
        lastConnectedAt,
        createdAt,
      );
}

/// TOFU (Trust-On-First-Use) TLS certificate pin for self-hosted servers only.
@immutable
class TrustedCertPin {
  const TrustedCertPin({
    required this.hostPort,
    required this.sha256Fingerprint,
    required this.trustedAt,
    this.subject,
    this.issuer,
    this.expiresAt,
  });

  /// Normalized `host:port` key (lowercased host).
  final String hostPort;

  /// Lowercase colon-free hex SHA-256 fingerprint of DER-encoded leaf cert.
  final String sha256Fingerprint;

  final DateTime trustedAt;
  final String? subject;
  final String? issuer;
  final DateTime? expiresAt;

  static String normalizeFingerprint(String raw) =>
      raw.replaceAll(':', '').trim().toLowerCase();

  static String normalizeHostPort(String host, int port) =>
      '${host.trim().toLowerCase()}:$port';

  factory TrustedCertPin.fromJson(Map<String, dynamic> json) {
    return TrustedCertPin(
      hostPort: (json['host_port'] as String? ?? '').toLowerCase(),
      sha256Fingerprint: normalizeFingerprint(
        json['sha256_fingerprint'] as String? ?? '',
      ),
      trustedAt: json['trusted_at'] != null
          ? DateTime.tryParse(json['trusted_at'] as String) ??
              DateTime.fromMillisecondsSinceEpoch(0, isUtc: true)
          : DateTime.fromMillisecondsSinceEpoch(0, isUtc: true),
      subject: json['subject'] as String?,
      issuer: json['issuer'] as String?,
      expiresAt: json['expires_at'] != null
          ? DateTime.tryParse(json['expires_at'] as String)
          : null,
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'host_port': hostPort.toLowerCase(),
      'sha256_fingerprint': normalizeFingerprint(sha256Fingerprint),
      'trusted_at': trustedAt.toUtc().toIso8601String(),
      if (subject != null) 'subject': subject,
      if (issuer != null) 'issuer': issuer,
      if (expiresAt != null) 'expires_at': expiresAt!.toUtc().toIso8601String(),
    };
  }

  TrustedCertPin copyWith({
    String? hostPort,
    String? sha256Fingerprint,
    DateTime? trustedAt,
    String? subject,
    String? issuer,
    DateTime? expiresAt,
  }) {
    return TrustedCertPin(
      hostPort: hostPort ?? this.hostPort,
      sha256Fingerprint: sha256Fingerprint ?? this.sha256Fingerprint,
      trustedAt: trustedAt ?? this.trustedAt,
      subject: subject ?? this.subject,
      issuer: issuer ?? this.issuer,
      expiresAt: expiresAt ?? this.expiresAt,
    );
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is TrustedCertPin &&
          runtimeType == other.runtimeType &&
          hostPort == other.hostPort &&
          sha256Fingerprint == other.sha256Fingerprint &&
          trustedAt == other.trustedAt &&
          subject == other.subject &&
          issuer == other.issuer &&
          expiresAt == other.expiresAt;

  @override
  int get hashCode => Object.hash(
        hostPort,
        sha256Fingerprint,
        trustedAt,
        subject,
        issuer,
        expiresAt,
      );
}

/// Result of probing a Bryfo server URL via `ServerDiscoveryService`.
@immutable
class ServerDiscoveryResult {
  const ServerDiscoveryResult({
    required this.normalizedUrl,
    required this.reachable,
    this.providers,
    this.error,
    this.errorCode,
    this.untrustedCertHostPort,
    this.untrustedCertFingerprint,
    this.untrustedCertSubject,
    this.untrustedCertIssuer,
    this.untrustedCertExpiresAt,
  });

  final String normalizedUrl;
  final bool reachable;
  final AuthProvidersInfo? providers;
  final String? error;
  final String? errorCode;
  final String? untrustedCertHostPort;
  final String? untrustedCertFingerprint;
  final String? untrustedCertSubject;
  final String? untrustedCertIssuer;
  final DateTime? untrustedCertExpiresAt;

  bool get hasUntrustedCert =>
      untrustedCertHostPort != null && untrustedCertFingerprint != null;

  factory ServerDiscoveryResult.fromJson(Map<String, dynamic> json) {
    return ServerDiscoveryResult(
      normalizedUrl: json['normalized_url'] as String? ?? '',
      reachable: json['reachable'] as bool? ?? false,
      providers: json['providers'] is Map<String, dynamic>
          ? AuthProvidersInfo.fromJson(
              json['providers'] as Map<String, dynamic>,
            )
          : null,
      error: json['error'] as String?,
      errorCode: json['error_code'] as String?,
      untrustedCertHostPort: json['untrusted_cert_host_port'] as String?,
      untrustedCertFingerprint: json['untrusted_cert_fingerprint'] as String?,
      untrustedCertSubject: json['untrusted_cert_subject'] as String?,
      untrustedCertIssuer: json['untrusted_cert_issuer'] as String?,
      untrustedCertExpiresAt: json['untrusted_cert_expires_at'] != null
          ? DateTime.tryParse(json['untrusted_cert_expires_at'] as String)
          : null,
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'normalized_url': normalizedUrl,
      'reachable': reachable,
      if (providers != null) 'providers': providers!.toJson(),
      if (error != null) 'error': error,
      if (errorCode != null) 'error_code': errorCode,
      if (untrustedCertHostPort != null)
        'untrusted_cert_host_port': untrustedCertHostPort,
      if (untrustedCertFingerprint != null)
        'untrusted_cert_fingerprint': untrustedCertFingerprint,
      if (untrustedCertSubject != null)
        'untrusted_cert_subject': untrustedCertSubject,
      if (untrustedCertIssuer != null)
        'untrusted_cert_issuer': untrustedCertIssuer,
      if (untrustedCertExpiresAt != null)
        'untrusted_cert_expires_at':
            untrustedCertExpiresAt!.toUtc().toIso8601String(),
    };
  }

  ServerDiscoveryResult copyWith({
    String? normalizedUrl,
    bool? reachable,
    AuthProvidersInfo? providers,
    String? error,
    String? errorCode,
    String? untrustedCertHostPort,
    String? untrustedCertFingerprint,
    String? untrustedCertSubject,
    String? untrustedCertIssuer,
    DateTime? untrustedCertExpiresAt,
  }) {
    return ServerDiscoveryResult(
      normalizedUrl: normalizedUrl ?? this.normalizedUrl,
      reachable: reachable ?? this.reachable,
      providers: providers ?? this.providers,
      error: error ?? this.error,
      errorCode: errorCode ?? this.errorCode,
      untrustedCertHostPort:
          untrustedCertHostPort ?? this.untrustedCertHostPort,
      untrustedCertFingerprint:
          untrustedCertFingerprint ?? this.untrustedCertFingerprint,
      untrustedCertSubject: untrustedCertSubject ?? this.untrustedCertSubject,
      untrustedCertIssuer: untrustedCertIssuer ?? this.untrustedCertIssuer,
      untrustedCertExpiresAt:
          untrustedCertExpiresAt ?? this.untrustedCertExpiresAt,
    );
  }
}
