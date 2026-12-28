import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../core/engine/local_engine_interface.dart';
import '../../core/models/models.dart';
import '../../core/network/api_error.dart';
import '../../core/network/bryfo_api_client.dart';
import '../../core/network/bryfo_http_client.dart';
import '../../core/platform/platform.dart';
import '../../core/providers/core_providers.dart';

/// Platform-specific local SQLite engine controller (Desktop sidecar or Mobile AAR).
///
/// Defaults to `null`; Wave 3 `main.dart` overrides this in `ProviderScope`.
final localEngineControllerProvider = Provider<LocalEngineController?>((ref) {
  return null;
});

/// Shared single-use PKCE S256 OAuth coordinator for `bryfo://` deep links.
final desktopOAuthCoordinatorProvider = Provider<DesktopOAuthCoordinator>((ref) {
  return DesktopOAuthCoordinator();
});

/// High-level authentication and local-engine startup state machine.
enum AuthStatus {
  checking,
  authenticated,
  unauthenticated,
  requiresTotp,
  engineStarting,
  engineError,
}

/// Immutable snapshot driving the onboarding/auth/workspace shell gates.
@immutable
class AuthSessionState {
  const AuthSessionState({
    required this.status,
    this.user,
    this.tempToken,
    this.providers,
    this.errorMessage,
    this.errorCode,
    this.engineLogs = const [],
    this.isBusy = false,
  });

  const AuthSessionState.checking({
    AuthProvidersInfo? providers,
  }) : this(
          status: AuthStatus.checking,
          providers: providers,
        );

  const AuthSessionState.authenticated(
    User user, {
    AuthProvidersInfo? providers,
  }) : this(
          status: AuthStatus.authenticated,
          user: user,
          providers: providers,
        );

  const AuthSessionState.unauthenticated({
    AuthProvidersInfo? providers,
    String? errorMessage,
    String? errorCode,
    bool isBusy = false,
  }) : this(
          status: AuthStatus.unauthenticated,
          providers: providers,
          errorMessage: errorMessage,
          errorCode: errorCode,
          isBusy: isBusy,
        );

  const AuthSessionState.requiresTotp(
    String tempToken, {
    AuthProvidersInfo? providers,
    String? errorMessage,
    String? errorCode,
    bool isBusy = false,
  }) : this(
          status: AuthStatus.requiresTotp,
          tempToken: tempToken,
          providers: providers,
          errorMessage: errorMessage,
          errorCode: errorCode,
          isBusy: isBusy,
        );

  const AuthSessionState.engineStarting({
    AuthProvidersInfo? providers,
  }) : this(
          status: AuthStatus.engineStarting,
          providers: providers,
        );

  const AuthSessionState.engineError(
    String errorMessage, {
    List<String> recentLogs = const [],
    AuthProvidersInfo? providers,
    String? errorCode,
  }) : this(
          status: AuthStatus.engineError,
          errorMessage: errorMessage,
          errorCode: errorCode,
          engineLogs: recentLogs,
          providers: providers,
        );

  final AuthStatus status;
  final User? user;
  final String? tempToken;
  final AuthProvidersInfo? providers;
  final String? errorMessage;
  final String? errorCode;
  final List<String> engineLogs;
  final bool isBusy;

  bool get isChecking => status == AuthStatus.checking;
  bool get isAuthenticated => status == AuthStatus.authenticated && user != null;
  bool get isUnauthenticated => status == AuthStatus.unauthenticated;
  bool get isRequiresTotp => status == AuthStatus.requiresTotp;
  bool get isEngineStarting => status == AuthStatus.engineStarting;
  bool get isEngineError => status == AuthStatus.engineError;

  static const Object _unset = Object();

  AuthSessionState copyWith({
    AuthStatus? status,
    Object? user = _unset,
    Object? tempToken = _unset,
    Object? providers = _unset,
    Object? errorMessage = _unset,
    Object? errorCode = _unset,
    List<String>? engineLogs,
    bool? isBusy,
  }) {
    return AuthSessionState(
      status: status ?? this.status,
      user: identical(user, _unset) ? this.user : user as User?,
      tempToken:
          identical(tempToken, _unset) ? this.tempToken : tempToken as String?,
      providers: identical(providers, _unset)
          ? this.providers
          : providers as AuthProvidersInfo?,
      errorMessage: identical(errorMessage, _unset)
          ? this.errorMessage
          : errorMessage as String?,
      errorCode:
          identical(errorCode, _unset) ? this.errorCode : errorCode as String?,
      engineLogs: engineLogs ?? this.engineLogs,
      isBusy: isBusy ?? this.isBusy,
    );
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is AuthSessionState &&
          runtimeType == other.runtimeType &&
          status == other.status &&
          user == other.user &&
          tempToken == other.tempToken &&
          providers == other.providers &&
          errorMessage == other.errorMessage &&
          errorCode == other.errorCode &&
          listEquals(engineLogs, other.engineLogs) &&
          isBusy == other.isBusy;

  @override
  int get hashCode => Object.hash(
        status,
        user,
        tempToken,
        providers,
        errorMessage,
        errorCode,
        Object.hashAll(engineLogs),
        isBusy,
      );
}

class _PendingOidcState {
  const _PendingOidcState({
    required this.session,
    required this.workspaceId,
  });

  final DesktopOAuthSession session;
  final String workspaceId;
}

/// Manages session initialization, local engine bootstrap, password/TOTP login,
/// registration, password reset, PKCE OIDC browser login, and logout.
class AuthController extends Notifier<AuthSessionState> {
  int _initSeq = 0;

  // In-memory only during a password->TOTP challenge; cleared immediately on
  // completion, cancel, logout, or workspace switch.
  String? _pendingEmail;
  String? _pendingPassword;
  bool _pendingTotpIsOidc = false;

  _PendingOidcState? _pendingOidc;

  @override
  AuthSessionState build() {
    return const AuthSessionState.checking();
  }

  /// Whether the active TOTP challenge originated from an OIDC desktop flow.
  bool get isOidcTotpChallenge => _pendingTotpIsOidc;

  void _clearPendingCredentials() {
    _pendingEmail = null;
    _pendingPassword = null;
    _pendingTotpIsOidc = false;
  }

  void clearError() {
    if (state.errorMessage == null && state.errorCode == null) return;
    state = state.copyWith(errorMessage: null, errorCode: null);
  }

  /// Creates a [BryfoApiClient] backed by the workspace's persisted cookie jar.
  ///
  /// Uses `activeDioProvider` when already initialized for the same workspace,
  /// otherwise builds a temporary client immediately so callers never stall on
  /// `activeCookieJarProvider`'s async emission.
  Future<({BryfoApiClient client, bool ownsDio})> _acquireClient(
    WorkspaceConfig workspace,
  ) async {
    final active = ref.read(activeWorkspaceProvider);
    final existing = ref.read(apiClientProvider);
    if (active != null &&
        active.id == workspace.id &&
        active.baseUrl == workspace.baseUrl &&
        existing != null) {
      return (client: existing, ownsDio: false);
    }

    final cookieJar =
        await ref.read(persistentCookieStoreProvider).jarFor(workspace.id);
    final dio = createBryfoDio(
      workspace: workspace,
      workspaceStore: ref.read(workspaceStoreProvider),
      cookieJar: cookieJar,
      stepUpManager: ref.read(stepUpManagerProvider),
      localeProvider: () {
        final lang = ref.read(clientSettingsProvider).lang;
        return lang == 'system' ? '' : lang;
      },
      onUntrustedCert: ref.read(untrustedCertCallbackProvider),
    );
    return (
      client: BryfoApiClient(
        dio: dio,
        baseUrl: workspace.baseUrl,
        workspaceId: workspace.id,
        stepUpManager: ref.read(stepUpManagerProvider),
      ),
      ownsDio: true,
    );
  }

  Future<T> _withClient<T>(
    WorkspaceConfig workspace,
    Future<T> Function(BryfoApiClient client) action,
  ) async {
    final acquired = await _acquireClient(workspace);
    try {
      return await action(acquired.client);
    } finally {
      if (acquired.ownsDio) {
        acquired.client.dio.close(force: false);
      }
    }
  }

  /// Initializes the currently active workspace session.
  ///
  /// - `local`: starts embedded engine if needed, exchanges boot token for
  ///   `bryfo_session`, persists cookie immediately, updates local port URL if
  ///   changed, then fetches `/auth/me`. Any failure moves cleanly to
  ///   [AuthStatus.engineError].
  /// - `cloud` / `selfHosted`: fetches `/auth/providers` and `/auth/me`.
  Future<void> initializeActiveWorkspace({
    bool forceEngineRestart = false,
  }) async {
    final seq = ++_initSeq;
    _clearPendingCredentials();
    _pendingOidc = null;

    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) {
      state = const AuthSessionState.unauthenticated();
      return;
    }

    if (workspace.isLocal) {
      await _initializeLocalWorkspace(
        workspace,
        seq: seq,
        forceRestart: forceEngineRestart,
      );
    } else {
      await _initializeRemoteWorkspace(workspace, seq: seq);
    }
  }

  /// Restarts the embedded local engine and re-runs local bootstrap.
  Future<void> retryLocalEngine() =>
      initializeActiveWorkspace(forceEngineRestart: true);

  Future<void> _initializeLocalWorkspace(
    WorkspaceConfig initialWorkspace, {
    required int seq,
    required bool forceRestart,
  }) async {
    state = const AuthSessionState.engineStarting();

    final engine = ref.read(localEngineControllerProvider);
    if (engine == null) {
      if (seq != _initSeq) return;
      state = const AuthSessionState.engineError(
        'Local engine controller is not available on this platform.',
        errorCode: 'LOCAL_ENGINE_UNAVAILABLE',
      );
      return;
    }

    try {
      final preferredPort = ref.read(clientSettingsProvider).localPort;
      if (forceRestart && engine.isRunning) {
        await engine.restart(preferredPort: preferredPort);
      } else if (!engine.isRunning) {
        await engine.start(preferredPort: preferredPort);
      } else if (engine.currentStatus.paused) {
        await engine.resume();
      }

      if (seq != _initSeq) return;

      final boot = await engine.bootstrapSessionCookie();
      if (seq != _initSeq) return;

      final bootUrl = boot.baseUrl.endsWith('/')
          ? boot.baseUrl.substring(0, boot.baseUrl.length - 1)
          : boot.baseUrl;
      final bootUri = Uri.tryParse(bootUrl);
      if (bootUri == null || bootUri.host.isEmpty) {
        throw StateError('Local engine returned invalid base URL: $bootUrl');
      }
      if (boot.sessionCookieValue.isEmpty) {
        throw StateError(
          'Local engine bootstrap did not return a bryfo_session cookie.',
        );
      }

      // Immediately persist the loopback session cookie before any API call.
      await ref.read(persistentCookieStoreProvider).setSessionCookie(
            initialWorkspace.id,
            bootUri,
            boot.sessionCookieValue,
            httpOnly: true,
            secure: bootUri.scheme == 'https',
          );

      WorkspaceConfig effectiveWorkspace = initialWorkspace;
      if (initialWorkspace.baseUrl != bootUrl) {
        effectiveWorkspace = await ref.read(workspaceStoreProvider).upsertLocalWorkspace(
              bootUrl,
              name: initialWorkspace.name,
              activate: true,
            );
      }

      // `PersistentCookieStore.setSessionCookie` mutates the cached jar in-place
      // and flushes to disk immediately, so do NOT invalidate `activeCookieJarProvider`
      // here (invalidating it races with `_withClient` and disposes `activeDioProvider`
      // mid-request).
      final result = await _withClient(effectiveWorkspace, (api) async {
        AuthProvidersInfo? providers;
        try {
          providers = await api.authProviders();
        } catch (_) {
          // Providers metadata is optional in local mode.
        }
        final user = await api.me();
        return (user: user, providers: providers);
      });

      if (seq != _initSeq) return;

      await _persistWorkspaceUser(
        effectiveWorkspace,
        result.user,
        providers: result.providers,
      );

      state = AuthSessionState.authenticated(
        result.user,
        providers: result.providers,
      );
    } catch (err) {
      if (seq != _initSeq) return;
      List<String> logs = const [];
      try {
        logs = await engine.getRecentLogs();
      } catch (_) {
        // Ignore log fetch errors while surfacing the primary failure.
      }
      if (seq != _initSeq) return;
      final code = err is BryfoApiException ? err.code : 'LOCAL_ENGINE_ERROR';
      final message = err is BryfoApiException
          ? err.message
          : err.toString().replaceFirst(RegExp(r'^Bad state:\s*'), '');
      state = AuthSessionState.engineError(
        message,
        errorCode: code,
        recentLogs: logs,
      );
    }
  }

  Future<void> _initializeRemoteWorkspace(
    WorkspaceConfig workspace, {
    required int seq,
  }) async {
    state = AuthSessionState.checking(providers: state.providers);

    try {
      final result = await _withClient(workspace, (api) async {
        AuthProvidersInfo? providers;
        String? providerErr;
        String? providerErrCode;
        try {
          providers = await api.authProviders();
        } on BryfoApiException catch (e) {
          providerErr = e.message;
          providerErrCode = e.code;
        }

        try {
          final user = await api.me();
          return (
            user: user,
            providers: providers,
            error: null,
            errorCode: null,
          );
        } on BryfoApiException catch (e) {
          if (e.isUnauthorized) {
            return (
              user: null,
              providers: providers,
              error: null,
              errorCode: null,
            );
          }
          return (
            user: null,
            providers: providers,
            error: e.message.isNotEmpty ? e.message : providerErr,
            errorCode: e.code.isNotEmpty ? e.code : providerErrCode,
          );
        }
      });

      if (seq != _initSeq) return;

      if (result.user != null) {
        await _persistWorkspaceUser(
          workspace,
          result.user!,
          providers: result.providers,
        );
        state = AuthSessionState.authenticated(
          result.user!,
          providers: result.providers,
        );
      } else {
        if (result.providers?.serverVersion != null &&
            result.providers!.serverVersion != workspace.serverVersion) {
          await ref.read(workspaceStoreProvider).updateWorkspace(
                workspace.copyWith(
                  serverVersion: result.providers!.serverVersion,
                ),
              );
        }
        state = AuthSessionState.unauthenticated(
          providers: result.providers,
          errorMessage: result.error,
          errorCode: result.errorCode,
        );
      }
    } catch (err) {
      if (seq != _initSeq) return;
      state = AuthSessionState.unauthenticated(
        errorMessage: err.toString(),
        errorCode: 'NETWORK_ERROR',
      );
    }
  }

  /// Refreshes server capability metadata (`/auth/providers`).
  Future<void> refreshProviders() async {
    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) return;
    try {
      final providers = await _withClient(workspace, (api) => api.authProviders());
      state = state.copyWith(providers: providers);
    } catch (_) {
      // Keep previous providers snapshot on transient failure.
    }
  }

  /// Signs in with email + password (and optional TOTP/recovery code).
  Future<bool> loginWithPassword(
    String email,
    String password, {
    String? totpCode,
  }) async {
    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) return false;

    state = state.copyWith(
      isBusy: true,
      errorMessage: null,
      errorCode: null,
    );

    try {
      final res = await _withClient(
        workspace,
        (api) => api.login(
          email: email.trim(),
          password: password,
          totpCode: totpCode?.trim(),
        ),
      );

      if (res.totpRequired) {
        _pendingEmail = email.trim();
        _pendingPassword = password;
        _pendingTotpIsOidc = false;
        state = AuthSessionState.requiresTotp(
          res.challengeToken ?? 'password_totp',
          providers: state.providers,
        );
        return false;
      }

      final user = res.user;
      if (user == null) {
        state = AuthSessionState.unauthenticated(
          providers: state.providers,
          errorCode: 'INVALID_RESPONSE',
          errorMessage: 'Server did not return a user profile.',
        );
        return false;
      }

      _clearPendingCredentials();
      await _persistWorkspaceUser(workspace, user, providers: state.providers);
      state = AuthSessionState.authenticated(user, providers: state.providers);
      return true;
    } on BryfoApiException catch (err) {
      if (state.isRequiresTotp) {
        state = state.copyWith(
          isBusy: false,
          errorMessage: err.message,
          errorCode: err.code,
        );
      } else {
        state = AuthSessionState.unauthenticated(
          providers: state.providers,
          errorMessage: err.message,
          errorCode: err.code,
        );
      }
      return false;
    } catch (err) {
      state = state.copyWith(
        isBusy: false,
        errorMessage: err.toString(),
        errorCode: 'NETWORK_ERROR',
      );
      return false;
    }
  }

  /// Submits a 6-digit TOTP or recovery code for the active challenge.
  Future<bool> verifyTotpChallenge(String code) async {
    final trimmed = code.trim();
    if (trimmed.isEmpty) return false;
    if (_pendingTotpIsOidc) {
      final token = state.tempToken ?? '';
      return completeOidcTotp(token, trimmed);
    }
    if (_pendingEmail != null && _pendingPassword != null) {
      return loginWithPassword(
        _pendingEmail!,
        _pendingPassword!,
        totpCode: trimmed,
      );
    }
    final token = state.tempToken;
    if (token != null && token.isNotEmpty) {
      return completeOidcTotp(token, trimmed);
    }
    return false;
  }

  /// Completes an OIDC desktop/web TOTP challenge using `POST /auth/oidc/totp`.
  Future<bool> completeOidcTotp(String tempToken, String code) async {
    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) return false;

    state = state.copyWith(
      isBusy: true,
      errorMessage: null,
      errorCode: null,
    );

    try {
      final user = await _withClient(
        workspace,
        (api) => api.completeOidcTotp(
          challengeToken: tempToken,
          totpCode: code.trim(),
        ),
      );
      _clearPendingCredentials();
      await _persistWorkspaceUser(workspace, user, providers: state.providers);
      state = AuthSessionState.authenticated(user, providers: state.providers);
      return true;
    } on BryfoApiException catch (err) {
      state = AuthSessionState.requiresTotp(
        tempToken,
        providers: state.providers,
        errorMessage: err.message,
        errorCode: err.code,
      );
      return false;
    } catch (err) {
      state = AuthSessionState.requiresTotp(
        tempToken,
        providers: state.providers,
        errorMessage: err.toString(),
        errorCode: 'NETWORK_ERROR',
      );
      return false;
    }
  }

  /// Cancels any pending TOTP challenge and returns to the sign-in form.
  void cancelTotp() {
    _clearPendingCredentials();
    state = AuthSessionState.unauthenticated(providers: state.providers);
  }

  /// Registers a new user account on the active workspace.
  Future<bool> register({
    required String email,
    required String displayName,
    required String password,
    String inviteCode = '',
    String? verificationCode,
    String? turnstileToken,
    bool? tosAccepted,
    String? tosVersion,
  }) async {
    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) return false;

    state = state.copyWith(
      isBusy: true,
      errorMessage: null,
      errorCode: null,
    );

    try {
      final user = await _withClient(
        workspace,
        (api) => api.register(
          email: email.trim(),
          displayName: displayName.trim(),
          password: password,
          inviteCode: inviteCode.trim(),
          verificationCode: verificationCode?.trim(),
          turnstileToken: turnstileToken,
          tosAccepted: tosAccepted,
          tosVersion: tosVersion,
        ),
      );
      _clearPendingCredentials();
      await _persistWorkspaceUser(workspace, user, providers: state.providers);
      state = AuthSessionState.authenticated(user, providers: state.providers);
      return true;
    } on BryfoApiException catch (err) {
      state = AuthSessionState.unauthenticated(
        providers: state.providers,
        errorMessage: err.message,
        errorCode: err.code,
      );
      return false;
    } catch (err) {
      state = AuthSessionState.unauthenticated(
        providers: state.providers,
        errorMessage: err.toString(),
        errorCode: 'NETWORK_ERROR',
      );
      return false;
    }
  }

  /// Sends a 6-digit email verification code for registration or password reset.
  Future<bool> sendVerificationCode({
    required String email,
    String purpose = 'register',
    String? turnstileToken,
  }) async {
    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) return false;

    state = state.copyWith(isBusy: true, errorMessage: null, errorCode: null);
    try {
      await _withClient(
        workspace,
        (api) => api.sendVerificationCode(
          email: email.trim(),
          purpose: purpose,
          turnstileToken: turnstileToken,
        ),
      );
      state = state.copyWith(isBusy: false);
      return true;
    } on BryfoApiException catch (err) {
      state = state.copyWith(
        isBusy: false,
        errorMessage: err.message,
        errorCode: err.code,
      );
      return false;
    } catch (err) {
      state = state.copyWith(
        isBusy: false,
        errorMessage: err.toString(),
        errorCode: 'NETWORK_ERROR',
      );
      return false;
    }
  }

  /// Requests a password reset code via `POST /api/v1/auth/forgot-password`.
  Future<bool> forgotPassword({
    required String email,
    String? turnstileToken,
  }) async {
    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) return false;

    state = state.copyWith(isBusy: true, errorMessage: null, errorCode: null);
    try {
      await _withClient(
        workspace,
        (api) => api.forgotPassword(
          email: email.trim(),
          turnstileToken: turnstileToken,
        ),
      );
      state = state.copyWith(isBusy: false);
      return true;
    } on BryfoApiException catch (err) {
      state = state.copyWith(
        isBusy: false,
        errorMessage: err.message,
        errorCode: err.code,
      );
      return false;
    } catch (err) {
      state = state.copyWith(
        isBusy: false,
        errorMessage: err.toString(),
        errorCode: 'NETWORK_ERROR',
      );
      return false;
    }
  }

  /// Completes a password reset with the emailed 6-digit code.
  Future<bool> resetPassword({
    required String email,
    required String code,
    required String newPassword,
  }) async {
    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) return false;

    state = state.copyWith(isBusy: true, errorMessage: null, errorCode: null);
    try {
      await _withClient(
        workspace,
        (api) => api.resetPassword(
          email: email.trim(),
          code: code.trim(),
          newPassword: newPassword,
        ),
      );
      state = state.copyWith(isBusy: false);
      return true;
    } on BryfoApiException catch (err) {
      state = state.copyWith(
        isBusy: false,
        errorMessage: err.message,
        errorCode: err.code,
      );
      return false;
    } catch (err) {
      state = state.copyWith(
        isBusy: false,
        errorMessage: err.toString(),
        errorCode: 'NETWORK_ERROR',
      );
      return false;
    }
  }

  /// Builds the PKCE S256 desktop OIDC authorization URL and launches the
  /// system browser. Completion arrives on `bryfo://oidc-callback?ticket=...`.
  Future<Uri?> startOidcLogin({
    Future<bool> Function(Uri url)? launchUrlOverride,
  }) async {
    final workspace = ref.read(activeWorkspaceProvider);
    if (workspace == null) return null;

    final coordinator = ref.read(desktopOAuthCoordinatorProvider);
    final session = coordinator.startSession();
    _pendingOidc = _PendingOidcState(
      session: session,
      workspaceId: workspace.id,
    );

    final baseUri = Uri.parse(workspace.baseUrl);
    final cleanPath = baseUri.path.endsWith('/')
        ? baseUri.path.substring(0, baseUri.path.length - 1)
        : baseUri.path;
    final authUri = baseUri.replace(
      path: '$cleanPath/api/v1/auth/oidc/start',
      queryParameters: {
        'client': 'desktop',
        'desktop': '1',
        'code_challenge': session.codeChallenge,
        'code_challenge_method': session.codeChallengeMethod,
        'state': session.state,
      },
    );

    try {
      final launched = launchUrlOverride != null
          ? await launchUrlOverride(authUri)
          : await launchUrl(authUri, mode: LaunchMode.externalApplication);
      if (!launched) {
        _pendingOidc = null;
        state = state.copyWith(
          errorCode: 'BROWSER_LAUNCH_FAILED',
          errorMessage: 'Could not open system browser for SSO sign-in.',
        );
        return null;
      }
      return authUri;
    } catch (err) {
      _pendingOidc = null;
      state = state.copyWith(
        errorCode: 'BROWSER_LAUNCH_FAILED',
        errorMessage: err.toString(),
      );
      return null;
    }
  }

  /// Handles an incoming `bryfo://` OIDC callback URI and exchanges the ticket
  /// using the single-use PKCE `code_verifier`.
  Future<bool> handleOidcCallbackUri(Uri uri) async {
    if (uri.scheme.toLowerCase() != 'bryfo') return false;

    final errorParam = uri.queryParameters['error'];
    if (errorParam != null && errorParam.isNotEmpty) {
      _pendingOidc = null;
      state = AuthSessionState.unauthenticated(
        providers: state.providers,
        errorCode: errorParam.toUpperCase(),
        errorMessage: uri.queryParameters['error_description'] ?? errorParam,
      );
      return false;
    }

    final coordinator = ref.read(desktopOAuthCoordinatorProvider);
    final matched = coordinator.consumeCallback(uri);

    String? ticket;
    String? verifier;
    String? targetWorkspaceId;

    if (matched != null) {
      ticket = matched.ticket ?? matched.code;
      verifier = matched.codeVerifier;
      targetWorkspaceId = _pendingOidc?.workspaceId;
      _pendingOidc = null;
    } else if (_pendingOidc != null &&
        !_pendingOidc!.session.isExpired() &&
        (uri.host == 'oidc-callback' ||
            uri.path.contains('oidc-callback') ||
            uri.queryParameters.containsKey('ticket'))) {
      // Backend returns `bryfo://oidc-callback?ticket=...` without repeating
      // `state`; bind strictly to the single active in-memory PKCE session.
      final pending = _pendingOidc!;
      _pendingOidc = null;
      coordinator.clear();
      ticket = uri.queryParameters['ticket'] ?? uri.queryParameters['code'];
      verifier = pending.session.codeVerifier;
      targetWorkspaceId = pending.workspaceId;
    }

    if (ticket == null || ticket.isEmpty || verifier == null || verifier.isEmpty) {
      return false;
    }

    final active = ref.read(activeWorkspaceProvider);
    final workspace = (targetWorkspaceId != null
            ? ref.read(workspaceStoreProvider).getWorkspaceById(targetWorkspaceId)
            : null) ??
        active;
    if (workspace == null) return false;

    state = state.copyWith(isBusy: true, errorMessage: null, errorCode: null);
    try {
      final res = await _withClient(
        workspace,
        (api) => api.exchangeDesktopOauth(
          ticket: ticket!,
          codeVerifier: verifier!,
        ),
      );
      if (res.totpRequired && res.challengeToken != null) {
        _pendingEmail = null;
        _pendingPassword = null;
        _pendingTotpIsOidc = true;
        state = AuthSessionState.requiresTotp(
          res.challengeToken!,
          providers: state.providers,
        );
        return false;
      }
      if (res.user == null) {
        state = AuthSessionState.unauthenticated(
          providers: state.providers,
          errorCode: 'INVALID_RESPONSE',
          errorMessage: 'OIDC exchange returned no user profile.',
        );
        return false;
      }
      _clearPendingCredentials();
      await _persistWorkspaceUser(
        workspace,
        res.user!,
        providers: state.providers,
      );
      state = AuthSessionState.authenticated(
        res.user!,
        providers: state.providers,
      );
      return true;
    } on BryfoApiException catch (err) {
      state = AuthSessionState.unauthenticated(
        providers: state.providers,
        errorMessage: err.message,
        errorCode: err.code,
      );
      return false;
    } catch (err) {
      state = AuthSessionState.unauthenticated(
        providers: state.providers,
        errorMessage: err.toString(),
        errorCode: 'NETWORK_ERROR',
      );
      return false;
    }
  }

  /// Signs out of the active workspace and clears cookies, Step-Up tokens,
  /// and cached mail data for that workspace.
  Future<void> logout() async {
    _initSeq++;
    _clearPendingCredentials();
    _pendingOidc = null;

    final workspace = ref.read(activeWorkspaceProvider);
    final previousProviders = state.providers;

    if (workspace != null) {
      try {
        await _withClient(workspace, (api) => api.logout());
      } catch (_) {
        // Always complete local cleanup even if server is offline.
      }
      ref.read(stepUpManagerProvider).clear(workspace.id);
      ref.read(localCacheDbProvider).clearWorkspace(workspace.id);
      await ref
          .read(persistentCookieStoreProvider)
          .clearWorkspaceCookies(workspace.id);
      ref.invalidate(activeCookieJarProvider);
    }

    state = AuthSessionState.unauthenticated(providers: previousProviders);
  }

  Future<void> _persistWorkspaceUser(
    WorkspaceConfig workspace,
    User user, {
    AuthProvidersInfo? providers,
  }) async {
    final nextVersion = providers?.serverVersion ?? workspace.serverVersion;
    final store = ref.read(workspaceStoreProvider);
    await store.updateWorkspace(
      workspace.copyWith(
        userEmail: user.email,
        userDisplayName: user.displayName,
        serverVersion: nextVersion,
        lastConnectedAt: DateTime.now().toUtc(),
      ),
    );
  }
}

final authControllerProvider =
    NotifierProvider<AuthController, AuthSessionState>(
  AuthController.new,
);
