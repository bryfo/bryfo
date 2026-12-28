import 'dart:io';

import 'package:cookie_jar/cookie_jar.dart';
import 'package:crypto/crypto.dart';
import 'package:dio/dio.dart';
import 'package:dio/io.dart';
import 'package:dio_cookie_manager/dio_cookie_manager.dart';
import 'package:flutter/foundation.dart';

import '../models/workspace_models.dart';
import '../storage/workspace_store.dart';
import 'api_error.dart';
import 'step_up_manager.dart';

/// Metadata for an untrusted TLS certificate encountered on a self-hosted server.
@immutable
class PendingUntrustedCert {
  const PendingUntrustedCert({
    required this.hostPort,
    required this.sha256Fingerprint,
    required this.subject,
    required this.issuer,
    required this.expiresAt,
  });

  final String hostPort;
  final String sha256Fingerprint;
  final String subject;
  final String issuer;
  final DateTime expiresAt;
}

/// Returns true for loopback hosts that must ALWAYS bypass system HTTP proxies.
bool isLoopbackHost(String rawHost) {
  var host = rawHost.trim().toLowerCase();
  if (host.startsWith('[') && host.endsWith(']')) {
    host = host.substring(1, host.length - 1);
  }
  if (host == 'localhost' || host.endsWith('.localhost')) {
    return true;
  }
  if (host == '0.0.0.0' || host == '::') {
    return true;
  }
  final parsed = InternetAddress.tryParse(host);
  if (parsed != null) {
    return parsed.isLoopback;
  }
  return false;
}

/// Proxy resolver that guarantees loopback traffic NEVER routes via system proxies.
String resolveBryfoProxy(Uri uri) {
  if (isLoopbackHost(uri.host)) {
    return 'DIRECT';
  }
  return HttpClient.findProxyFromEnvironment(uri);
}

/// Computes lowercase colon-free SHA-256 hex fingerprint of an X.509 certificate.
String computeCertificateSha256(X509Certificate cert) {
  final digest = sha256.convert(cert.der);
  return digest.toString().toLowerCase();
}

/// Formats a fingerprint with colons for display in TOFU trust dialogs.
String formatFingerprintForDisplay(String rawHex) {
  final clean = TrustedCertPin.normalizeFingerprint(rawHex).toUpperCase();
  final buf = StringBuffer();
  for (var i = 0; i < clean.length; i += 2) {
    if (i > 0) buf.write(':');
    final end = (i + 2 <= clean.length) ? i + 2 : clean.length;
    buf.write(clean.substring(i, end));
  }
  return buf.toString();
}

/// Builds a configured [Dio] instance bound to a specific [WorkspaceConfig].
Dio createBryfoDio({
  required WorkspaceConfig workspace,
  required WorkspaceStore workspaceStore,
  required CookieJar cookieJar,
  required StepUpManager stepUpManager,
  String Function()? localeProvider,
  String Function()? timezoneProvider,
  void Function(PendingUntrustedCert cert)? onUntrustedCert,
  Duration connectTimeout = const Duration(seconds: 15),
  Duration receiveTimeout = const Duration(seconds: 30),
  Duration sendTimeout = const Duration(seconds: 30),
}) {
  final normalizedBase = workspace.baseUrl.endsWith('/')
      ? workspace.baseUrl.substring(0, workspace.baseUrl.length - 1)
      : workspace.baseUrl;

  final dio = Dio(
    BaseOptions(
      baseUrl: '$normalizedBase/api/v1',
      connectTimeout: connectTimeout,
      receiveTimeout: receiveTimeout,
      sendTimeout: sendTimeout,
      contentType: Headers.jsonContentType,
      responseType: ResponseType.json,
    ),
  );

  // Persistent per-workspace cookie management (immediate flush on saveFromResponse).
  dio.interceptors.add(CookieManager(cookieJar));

  // Request/error interceptor for locale, timezone, Step-Up header, and error mapping.
  dio.interceptors.add(
    InterceptorsWrapper(
      onRequest: (options, handler) {
        final lang = localeProvider?.call();
        if (lang != null && lang.isNotEmpty) {
          options.headers.putIfAbsent('Accept-Language', () => lang);
        } else {
          options.headers.putIfAbsent(
            'Accept-Language',
            () => PlatformDispatcher.instance.locale.toLanguageTag(),
          );
        }

        final tz = timezoneProvider?.call();
        if (tz != null && tz.isNotEmpty) {
          options.headers.putIfAbsent('X-Bryfo-Timezone', () => tz);
        }

        final stepUp = stepUpManager.getToken(workspace.id);
        if (stepUp != null && StepUpManager.shouldAttachHeader(options.path)) {
          options.headers['X-Bryfo-Step-Up'] = stepUp;
        }

        // Remove forced JSON content-type for FormData uploads.
        if (options.data is FormData) {
          options.headers.remove(Headers.contentTypeHeader);
        }

        handler.next(options);
      },
      onError: (err, handler) {
        final apiErr = BryfoApiException.fromDioException(err);
        if (apiErr.isUnauthorized || apiErr.isStepUpRequired) {
          stepUpManager.clear(workspace.id);
        }
        handler.next(
          DioException(
            requestOptions: err.requestOptions,
            response: err.response,
            type: err.type,
            error: apiErr,
            message: apiErr.message,
          ),
        );
      },
    ),
  );

  // Configure IOHttpClientAdapter for loopback proxy bypass and self-hosted TOFU TLS.
  dio.httpClientAdapter = IOHttpClientAdapter(
    createHttpClient: () {
      final client = HttpClient();
      client.findProxy = resolveBryfoProxy;
      client.badCertificateCallback = (cert, host, port) {
        // NEVER weaken TLS validation for Bryfo Cloud or local workspaces.
        if (workspace.kind != WorkspaceKind.selfHosted) {
          return false;
        }
        final hostPort = TrustedCertPin.normalizeHostPort(host, port);
        final fingerprint = computeCertificateSha256(cert);
        if (workspaceStore.isCertTrusted(hostPort, fingerprint)) {
          return true;
        }
        onUntrustedCert?.call(
          PendingUntrustedCert(
            hostPort: hostPort,
            sha256Fingerprint: fingerprint,
            subject: cert.subject,
            issuer: cert.issuer,
            expiresAt: cert.endValidity.toUtc(),
          ),
        );
        return false;
      };
      return client;
    },
  );

  return dio;
}
