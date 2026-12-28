import 'package:flutter/foundation.dart';

@immutable
class User {
  const User({
    required this.id,
    required this.email,
    required this.displayName,
    required this.role,
    required this.isActive,
    required this.totpEnabled,
    this.screenerEnabled = false,
    this.hasPassword,
    this.hasOidc,
    this.hasPasskeys,
    this.emailVerifiedAt,
    required this.createdAt,
  });

  final String id;
  final String email;
  final String displayName;
  final String role; // 'admin' | 'member'
  final bool isActive;
  final bool totpEnabled;
  final bool screenerEnabled;
  final bool? hasPassword;
  final bool? hasOidc;
  final bool? hasPasskeys;
  final String? emailVerifiedAt;
  final String createdAt;

  bool get isAdmin => role == 'admin';

  factory User.fromJson(Map<String, dynamic> json) {
    return User(
      id: json['id'] as String? ?? '',
      email: json['email'] as String? ?? '',
      displayName: json['display_name'] as String? ?? '',
      role: json['role'] as String? ?? 'member',
      isActive: json['is_active'] as bool? ?? true,
      totpEnabled: json['totp_enabled'] as bool? ?? false,
      screenerEnabled: json['screener_enabled'] as bool? ?? false,
      hasPassword: json['has_password'] as bool?,
      hasOidc: json['has_oidc'] as bool?,
      hasPasskeys: json['has_passkeys'] as bool?,
      emailVerifiedAt: json['email_verified_at'] as String?,
      createdAt: json['created_at'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'id': id,
      'email': email,
      'display_name': displayName,
      'role': role,
      'is_active': isActive,
      'totp_enabled': totpEnabled,
      'screener_enabled': screenerEnabled,
      if (hasPassword != null) 'has_password': hasPassword,
      if (hasOidc != null) 'has_oidc': hasOidc,
      if (hasPasskeys != null) 'has_passkeys': hasPasskeys,
      if (emailVerifiedAt != null) 'email_verified_at': emailVerifiedAt,
      'created_at': createdAt,
    };
  }

  User copyWith({
    String? id,
    String? email,
    String? displayName,
    String? role,
    bool? isActive,
    bool? totpEnabled,
    bool? screenerEnabled,
    bool? hasPassword,
    bool? hasOidc,
    bool? hasPasskeys,
    String? emailVerifiedAt,
    String? createdAt,
  }) {
    return User(
      id: id ?? this.id,
      email: email ?? this.email,
      displayName: displayName ?? this.displayName,
      role: role ?? this.role,
      isActive: isActive ?? this.isActive,
      totpEnabled: totpEnabled ?? this.totpEnabled,
      screenerEnabled: screenerEnabled ?? this.screenerEnabled,
      hasPassword: hasPassword ?? this.hasPassword,
      hasOidc: hasOidc ?? this.hasOidc,
      hasPasskeys: hasPasskeys ?? this.hasPasskeys,
      emailVerifiedAt: emailVerifiedAt ?? this.emailVerifiedAt,
      createdAt: createdAt ?? this.createdAt,
    );
  }
}

@immutable
class DesktopCapabilities {
  const DesktopCapabilities({
    this.oauthExchange = false,
    this.mailOauthDesktop = false,
    this.localBootstrap = false,
  });

  final bool oauthExchange;
  final bool mailOauthDesktop;
  final bool localBootstrap;

  factory DesktopCapabilities.fromJson(Map<String, dynamic> json) {
    return DesktopCapabilities(
      oauthExchange: json['oauth_exchange'] as bool? ?? false,
      mailOauthDesktop: json['mail_oauth_desktop'] as bool? ?? false,
      localBootstrap: json['local_bootstrap'] as bool? ?? false,
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'oauth_exchange': oauthExchange,
      'mail_oauth_desktop': mailOauthDesktop,
      'local_bootstrap': localBootstrap,
    };
  }

  DesktopCapabilities copyWith({
    bool? oauthExchange,
    bool? mailOauthDesktop,
    bool? localBootstrap,
  }) {
    return DesktopCapabilities(
      oauthExchange: oauthExchange ?? this.oauthExchange,
      mailOauthDesktop: mailOauthDesktop ?? this.mailOauthDesktop,
      localBootstrap: localBootstrap ?? this.localBootstrap,
    );
  }
}

@immutable
class AuthProvidersInfo {
  const AuthProvidersInfo({
    this.passwordEnabled = true,
    this.passkeysEnabled = false,
    required this.oidcEnabled,
    required this.oidcProviderName,
    this.siteName,
    this.serverVersion,
    this.desktopCapabilities,
    this.deploymentMode,
    this.billingEnabled = false,
    this.openRegistration = false,
    this.requireEmailVerify = false,
    this.turnstileSiteKey,
    this.systemSmtpConfigured = false,
    this.emergencyReadOnly = false,
    this.outboundSmtpPaused = false,
    this.mcpDisabled = false,
    this.aiDisabled = false,
    this.inviteAndOidcRegisterPaused = false,
    this.maintenanceBanner,
  });

  final bool passwordEnabled;
  final bool passkeysEnabled;
  final bool oidcEnabled;
  final String oidcProviderName;
  final String? siteName;
  final String? serverVersion;
  final DesktopCapabilities? desktopCapabilities;
  final String? deploymentMode; // 'self_hosted' | 'cloud' | 'local'
  final bool billingEnabled;
  final bool openRegistration;
  final bool requireEmailVerify;
  final String? turnstileSiteKey;
  final bool systemSmtpConfigured;
  final bool emergencyReadOnly;
  final bool outboundSmtpPaused;
  final bool mcpDisabled;
  final bool aiDisabled;
  final bool inviteAndOidcRegisterPaused;
  final String? maintenanceBanner;

  factory AuthProvidersInfo.fromJson(Map<String, dynamic> json) {
    return AuthProvidersInfo(
      passwordEnabled: json['password_enabled'] as bool? ?? true,
      passkeysEnabled: json['passkeys_enabled'] as bool? ?? false,
      oidcEnabled: json['oidc_enabled'] as bool? ?? false,
      oidcProviderName: json['oidc_provider_name'] as String? ?? '',
      siteName: json['site_name'] as String?,
      serverVersion: json['server_version'] as String?,
      desktopCapabilities: json['desktop_capabilities'] is Map<String, dynamic>
          ? DesktopCapabilities.fromJson(
              json['desktop_capabilities'] as Map<String, dynamic>,
            )
          : null,
      deploymentMode: json['deployment_mode'] as String?,
      billingEnabled: json['billing_enabled'] as bool? ?? false,
      openRegistration: json['open_registration'] as bool? ?? false,
      requireEmailVerify: json['require_email_verify'] as bool? ?? false,
      turnstileSiteKey: json['turnstile_site_key'] as String?,
      systemSmtpConfigured: json['system_smtp_configured'] as bool? ?? false,
      emergencyReadOnly: json['emergency_read_only'] as bool? ?? false,
      outboundSmtpPaused: json['outbound_smtp_paused'] as bool? ?? false,
      mcpDisabled: json['mcp_disabled'] as bool? ?? false,
      aiDisabled: json['ai_disabled'] as bool? ?? false,
      inviteAndOidcRegisterPaused:
          json['invite_and_oidc_register_paused'] as bool? ?? false,
      maintenanceBanner: json['maintenance_banner'] as String?,
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'password_enabled': passwordEnabled,
      'passkeys_enabled': passkeysEnabled,
      'oidc_enabled': oidcEnabled,
      'oidc_provider_name': oidcProviderName,
      if (siteName != null) 'site_name': siteName,
      if (serverVersion != null) 'server_version': serverVersion,
      if (desktopCapabilities != null)
        'desktop_capabilities': desktopCapabilities!.toJson(),
      if (deploymentMode != null) 'deployment_mode': deploymentMode,
      'billing_enabled': billingEnabled,
      'open_registration': openRegistration,
      'require_email_verify': requireEmailVerify,
      if (turnstileSiteKey != null) 'turnstile_site_key': turnstileSiteKey,
      'system_smtp_configured': systemSmtpConfigured,
      'emergency_read_only': emergencyReadOnly,
      'outbound_smtp_paused': outboundSmtpPaused,
      'mcp_disabled': mcpDisabled,
      'ai_disabled': aiDisabled,
      'invite_and_oidc_register_paused': inviteAndOidcRegisterPaused,
      if (maintenanceBanner != null) 'maintenance_banner': maintenanceBanner,
    };
  }

  AuthProvidersInfo copyWith({
    bool? passwordEnabled,
    bool? passkeysEnabled,
    bool? oidcEnabled,
    String? oidcProviderName,
    String? siteName,
    String? serverVersion,
    DesktopCapabilities? desktopCapabilities,
    String? deploymentMode,
    bool? billingEnabled,
    bool? openRegistration,
    bool? requireEmailVerify,
    String? turnstileSiteKey,
    bool? systemSmtpConfigured,
    bool? emergencyReadOnly,
    bool? outboundSmtpPaused,
    bool? mcpDisabled,
    bool? aiDisabled,
    bool? inviteAndOidcRegisterPaused,
    String? maintenanceBanner,
  }) {
    return AuthProvidersInfo(
      passwordEnabled: passwordEnabled ?? this.passwordEnabled,
      passkeysEnabled: passkeysEnabled ?? this.passkeysEnabled,
      oidcEnabled: oidcEnabled ?? this.oidcEnabled,
      oidcProviderName: oidcProviderName ?? this.oidcProviderName,
      siteName: siteName ?? this.siteName,
      serverVersion: serverVersion ?? this.serverVersion,
      desktopCapabilities: desktopCapabilities ?? this.desktopCapabilities,
      deploymentMode: deploymentMode ?? this.deploymentMode,
      billingEnabled: billingEnabled ?? this.billingEnabled,
      openRegistration: openRegistration ?? this.openRegistration,
      requireEmailVerify: requireEmailVerify ?? this.requireEmailVerify,
      turnstileSiteKey: turnstileSiteKey ?? this.turnstileSiteKey,
      systemSmtpConfigured: systemSmtpConfigured ?? this.systemSmtpConfigured,
      emergencyReadOnly: emergencyReadOnly ?? this.emergencyReadOnly,
      outboundSmtpPaused: outboundSmtpPaused ?? this.outboundSmtpPaused,
      mcpDisabled: mcpDisabled ?? this.mcpDisabled,
      aiDisabled: aiDisabled ?? this.aiDisabled,
      inviteAndOidcRegisterPaused:
          inviteAndOidcRegisterPaused ?? this.inviteAndOidcRegisterPaused,
      maintenanceBanner: maintenanceBanner ?? this.maintenanceBanner,
    );
  }
}

@immutable
class UserSession {
  const UserSession({
    required this.sessionIdHash,
    required this.userId,
    required this.ipAddress,
    required this.lastUsedIp,
    required this.userAgent,
    required this.loginMethod,
    required this.createdAt,
    required this.lastActiveAt,
    required this.expiresAt,
    required this.isCurrent,
  });

  final String sessionIdHash;
  final String userId;
  final String ipAddress;
  final String lastUsedIp;
  final String userAgent;
  final String loginMethod;
  final String createdAt;
  final String lastActiveAt;
  final String expiresAt;
  final bool isCurrent;

  factory UserSession.fromJson(Map<String, dynamic> json) {
    return UserSession(
      sessionIdHash: json['session_id_hash'] as String? ?? '',
      userId: json['user_id'] as String? ?? '',
      ipAddress: json['ip_address'] as String? ?? '',
      lastUsedIp: json['last_used_ip'] as String? ?? '',
      userAgent: json['user_agent'] as String? ?? '',
      loginMethod: json['login_method'] as String? ?? '',
      createdAt: json['created_at'] as String? ?? '',
      lastActiveAt: json['last_active_at'] as String? ?? '',
      expiresAt: json['expires_at'] as String? ?? '',
      isCurrent: json['is_current'] as bool? ?? false,
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'session_id_hash': sessionIdHash,
      'user_id': userId,
      'ip_address': ipAddress,
      'last_used_ip': lastUsedIp,
      'user_agent': userAgent,
      'login_method': loginMethod,
      'created_at': createdAt,
      'last_active_at': lastActiveAt,
      'expires_at': expiresAt,
      'is_current': isCurrent,
    };
  }

  UserSession copyWith({
    String? sessionIdHash,
    String? userId,
    String? ipAddress,
    String? lastUsedIp,
    String? userAgent,
    String? loginMethod,
    String? createdAt,
    String? lastActiveAt,
    String? expiresAt,
    bool? isCurrent,
  }) {
    return UserSession(
      sessionIdHash: sessionIdHash ?? this.sessionIdHash,
      userId: userId ?? this.userId,
      ipAddress: ipAddress ?? this.ipAddress,
      lastUsedIp: lastUsedIp ?? this.lastUsedIp,
      userAgent: userAgent ?? this.userAgent,
      loginMethod: loginMethod ?? this.loginMethod,
      createdAt: createdAt ?? this.createdAt,
      lastActiveAt: lastActiveAt ?? this.lastActiveAt,
      expiresAt: expiresAt ?? this.expiresAt,
      isCurrent: isCurrent ?? this.isCurrent,
    );
  }
}

@immutable
class TOTPSetupResponse {
  const TOTPSetupResponse({
    required this.secret,
    required this.otpauthUrl,
  });

  final String secret;
  final String otpauthUrl;

  factory TOTPSetupResponse.fromJson(Map<String, dynamic> json) {
    return TOTPSetupResponse(
      secret: json['secret'] as String? ?? '',
      otpauthUrl: json['otpauth_url'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'secret': secret,
      'otpauth_url': otpauthUrl,
    };
  }

  TOTPSetupResponse copyWith({
    String? secret,
    String? otpauthUrl,
  }) {
    return TOTPSetupResponse(
      secret: secret ?? this.secret,
      otpauthUrl: otpauthUrl ?? this.otpauthUrl,
    );
  }
}

@immutable
class PasskeyInfo {
  const PasskeyInfo({
    required this.id,
    required this.credentialId,
    required this.name,
    this.aaguid = '',
    this.providerName = '',
    this.transports = const [],
    this.backupEligible = false,
    this.backupState = false,
    this.cloneWarning = false,
    this.lastUsedAt,
    required this.createdAt,
  });

  final String id;
  final String credentialId;
  final String name;
  final String aaguid;
  final String providerName;
  final List<String> transports;
  final bool backupEligible;
  final bool backupState;
  final bool cloneWarning;
  final String? lastUsedAt;
  final String createdAt;

  factory PasskeyInfo.fromJson(Map<String, dynamic> json) {
    return PasskeyInfo(
      id: json['id'] as String? ?? '',
      credentialId: json['credential_id'] as String? ?? '',
      name: json['name'] as String? ?? '',
      aaguid: json['aaguid'] as String? ?? '',
      providerName: json['provider_name'] as String? ?? '',
      transports: (json['transports'] as List<dynamic>?)
              ?.map((e) => e.toString())
              .toList(growable: false) ??
          const [],
      backupEligible: json['backup_eligible'] as bool? ?? false,
      backupState: json['backup_state'] as bool? ?? false,
      cloneWarning: json['clone_warning'] as bool? ?? false,
      lastUsedAt: json['last_used_at'] as String?,
      createdAt: json['created_at'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'id': id,
      'credential_id': credentialId,
      'name': name,
      'aaguid': aaguid,
      'provider_name': providerName,
      'transports': transports,
      'backup_eligible': backupEligible,
      'backup_state': backupState,
      'clone_warning': cloneWarning,
      if (lastUsedAt != null) 'last_used_at': lastUsedAt,
      'created_at': createdAt,
    };
  }

  PasskeyInfo copyWith({
    String? id,
    String? credentialId,
    String? name,
    String? aaguid,
    String? providerName,
    List<String>? transports,
    bool? backupEligible,
    bool? backupState,
    bool? cloneWarning,
    String? lastUsedAt,
    String? createdAt,
  }) {
    return PasskeyInfo(
      id: id ?? this.id,
      credentialId: credentialId ?? this.credentialId,
      name: name ?? this.name,
      aaguid: aaguid ?? this.aaguid,
      providerName: providerName ?? this.providerName,
      transports: transports ?? this.transports,
      backupEligible: backupEligible ?? this.backupEligible,
      backupState: backupState ?? this.backupState,
      cloneWarning: cloneWarning ?? this.cloneWarning,
      lastUsedAt: lastUsedAt ?? this.lastUsedAt,
      createdAt: createdAt ?? this.createdAt,
    );
  }
}

@immutable
class PasskeyListResponse {
  const PasskeyListResponse({
    required this.rpId,
    required this.passkeyUserId,
    required this.passkeys,
  });

  final String rpId;
  final String passkeyUserId;
  final List<PasskeyInfo> passkeys;

  factory PasskeyListResponse.fromJson(Map<String, dynamic> json) {
    return PasskeyListResponse(
      rpId: json['rp_id'] as String? ?? '',
      passkeyUserId: json['passkey_user_id'] as String? ?? '',
      passkeys: (json['passkeys'] as List<dynamic>?)
              ?.whereType<Map<String, dynamic>>()
              .map(PasskeyInfo.fromJson)
              .toList(growable: false) ??
          const [],
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'rp_id': rpId,
      'passkey_user_id': passkeyUserId,
      'passkeys': passkeys.map((e) => e.toJson()).toList(growable: false),
    };
  }

  PasskeyListResponse copyWith({
    String? rpId,
    String? passkeyUserId,
    List<PasskeyInfo>? passkeys,
  }) {
    return PasskeyListResponse(
      rpId: rpId ?? this.rpId,
      passkeyUserId: passkeyUserId ?? this.passkeyUserId,
      passkeys: passkeys ?? this.passkeys,
    );
  }
}

@immutable
class StepUpStatus {
  const StepUpStatus({
    required this.verified,
    this.expiresAt,
  });

  final bool verified;
  final DateTime? expiresAt;

  bool isActiveAt(DateTime now) =>
      verified && expiresAt != null && expiresAt!.isAfter(now);

  Duration remainingAt(DateTime now) {
    if (!isActiveAt(now)) return Duration.zero;
    return expiresAt!.difference(now);
  }

  factory StepUpStatus.fromJson(Map<String, dynamic> json) {
    return StepUpStatus(
      verified: json['verified'] as bool? ?? false,
      expiresAt: json['expires_at'] != null
          ? DateTime.tryParse(json['expires_at'] as String)
          : null,
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'verified': verified,
      if (expiresAt != null) 'expires_at': expiresAt!.toUtc().toIso8601String(),
    };
  }

  StepUpStatus copyWith({
    bool? verified,
    DateTime? expiresAt,
  }) {
    return StepUpStatus(
      verified: verified ?? this.verified,
      expiresAt: expiresAt ?? this.expiresAt,
    );
  }
}
