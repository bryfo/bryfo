import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:app_links/app_links.dart';
import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';

/// Generated PKCE S256 OAuth session state with single-use validation and TTL.
class DesktopOAuthSession {
  const DesktopOAuthSession({
    required this.state,
    required this.codeVerifier,
    required this.codeChallenge,
    required this.createdAt,
    required this.expiresAt,
  });

  final String state;
  final String codeVerifier;
  final String codeChallenge;
  final DateTime createdAt;
  final DateTime expiresAt;

  String get codeChallengeMethod => 'S256';

  bool isExpired([DateTime? now]) =>
      (now ?? DateTime.now().toUtc()).isAfter(expiresAt);
}

/// Validated callback extracted from a `bryfo://` OAuth redirect URI.
class DesktopOAuthCallback {
  const DesktopOAuthCallback({
    required this.rawUri,
    required this.state,
    required this.codeVerifier,
    this.code,
    this.ticket,
    this.error,
    this.errorDescription,
  });

  final Uri rawUri;
  final String state;
  final String codeVerifier;
  final String? code;
  final String? ticket;
  final String? error;
  final String? errorDescription;

  bool get isError => error != null && error!.isNotEmpty;
}

/// Manages single-use PKCE S256 OAuth state tokens with a 10-minute TTL.
class DesktopOAuthCoordinator {
  DesktopOAuthCoordinator({
    this.ttl = const Duration(minutes: 10),
    DateTime Function()? clock,
  }) : _clock = clock ?? (() => DateTime.now().toUtc());

  final Duration ttl;
  final DateTime Function() _clock;
  final Map<String, DesktopOAuthSession> _pending = {};

  /// Computes RFC 7636 S256 code challenge (`BASE64URL-ENCODE(SHA256(verifier))`).
  static String deriveCodeChallenge(String codeVerifier) {
    final digest = sha256.convert(ascii.encode(codeVerifier));
    return base64UrlEncode(digest.bytes).replaceAll('=', '');
  }

  /// Generates a fresh cryptographic PKCE session and registers its state nonce.
  DesktopOAuthSession startSession({int verifierBytes = 32, int stateBytes = 24}) {
    _pruneExpired();
    final now = _clock();
    final state = _randomBase64Url(stateBytes);
    final verifier = _randomBase64Url(verifierBytes);
    final challenge = deriveCodeChallenge(verifier);

    final session = DesktopOAuthSession(
      state: state,
      codeVerifier: verifier,
      codeChallenge: challenge,
      createdAt: now,
      expiresAt: now.add(ttl),
    );
    _pending[state] = session;
    return session;
  }

  /// Validates and consumes the pending session for a `bryfo://` callback URI.
  ///
  /// Returns `null` if the URI is not an OAuth callback, the state nonce is
  /// unknown/already used (replay protection), or the session has expired.
  DesktopOAuthCallback? consumeCallback(Uri uri) {
    _pruneExpired();
    if (uri.scheme.toLowerCase() != 'bryfo') return null;

    final state = uri.queryParameters['state'];
    if (state == null || state.isEmpty) return null;

    final session = _pending.remove(state);
    if (session == null) return null;
    if (session.isExpired(_clock())) return null;

    return DesktopOAuthCallback(
      rawUri: uri,
      state: state,
      codeVerifier: session.codeVerifier,
      code: uri.queryParameters['code'],
      ticket: uri.queryParameters['ticket'],
      error: uri.queryParameters['error'],
      errorDescription: uri.queryParameters['error_description'],
    );
  }

  int get pendingCount {
    _pruneExpired();
    return _pending.length;
  }

  void clear() => _pending.clear();

  void _pruneExpired() {
    final now = _clock();
    _pending.removeWhere((_, session) => session.isExpired(now));
  }

  static String _randomBase64Url(int byteLength) {
    final rng = Random.secure();
    final bytes = List<int>.generate(byteLength, (_) => rng.nextInt(256));
    return base64UrlEncode(bytes).replaceAll('=', '');
  }
}

/// Subscribes to `bryfo://` deep links via `app_links` and dispatches OAuth callbacks.
class DeepLinkHandler {
  DeepLinkHandler({
    DesktopOAuthCoordinator? oauthCoordinator,
    AppLinks? appLinks,
    this.onOAuthCallback,
    this.onUnhandledUri,
  })  : oauthCoordinator = oauthCoordinator ?? DesktopOAuthCoordinator(),
        _appLinks = appLinks ?? AppLinks();

  final DesktopOAuthCoordinator oauthCoordinator;
  final AppLinks _appLinks;
  final ValueChanged<DesktopOAuthCallback>? onOAuthCallback;
  final ValueChanged<Uri>? onUnhandledUri;

  StreamSubscription<Uri>? _subscription;
  bool _initialized = false;

  Future<void> initialize() async {
    if (_initialized) return;
    _initialized = true;

    try {
      final initial = await _appLinks.getInitialLink();
      if (initial != null) {
        handleUri(initial);
      }
    } catch (err) {
      debugPrint('[DeepLinkHandler] Failed to read initial link: $err');
    }

    _subscription = _appLinks.uriLinkStream.listen(
      handleUri,
      onError: (Object err) {
        debugPrint('[DeepLinkHandler] Link stream error: $err');
      },
    );
  }

  /// Manually routes a deep link URI (useful for tests or single-instance forwarding).
  bool handleUri(Uri uri) {
    if (uri.scheme.toLowerCase() != 'bryfo') {
      onUnhandledUri?.call(uri);
      return false;
    }

    final callback = oauthCoordinator.consumeCallback(uri);
    if (callback != null) {
      onOAuthCallback?.call(callback);
      return true;
    }

    onUnhandledUri?.call(uri);
    return false;
  }

  Future<void> dispose() async {
    await _subscription?.cancel();
    _subscription = null;
    _initialized = false;
  }
}
