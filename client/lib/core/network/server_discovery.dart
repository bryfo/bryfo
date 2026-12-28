import 'dart:io';

import 'package:dio/dio.dart';
import 'package:dio/io.dart';

import '../models/auth_models.dart';
import '../models/workspace_models.dart';
import '../storage/workspace_store.dart';
import 'api_error.dart';
import 'bryfo_http_client.dart';

/// Normalizes a user-entered server URL:
/// - Prepends `https://` when no scheme is supplied (or `http://` for loopback).
/// - Strips trailing slashes and any accidental `/api/v1` suffix.
String normalizeServerUrl(String raw) {
  var trimmed = raw.trim();
  if (trimmed.isEmpty) return '';

  if (!trimmed.startsWith('http://') && !trimmed.startsWith('https://')) {
    final hostPart = trimmed.split('/').first.split(':').first;
    final scheme = isLoopbackHost(hostPart) ? 'http' : 'https';
    trimmed = '$scheme://$trimmed';
  }

  final uri = Uri.tryParse(trimmed);
  if (uri == null || uri.host.isEmpty) {
    return trimmed.endsWith('/')
        ? trimmed.substring(0, trimmed.length - 1)
        : trimmed;
  }

  var path = uri.path;
  if (path.endsWith('/')) {
    path = path.substring(0, path.length - 1);
  }
  if (path.endsWith('/api/v1')) {
    path = path.substring(0, path.length - '/api/v1'.length);
  }
  final normalized = uri.replace(
    path: path,
    query: null,
    fragment: null,
  );
  final out = normalized.toString();
  return out.endsWith('/') ? out.substring(0, out.length - 1) : out;
}

/// Probes Bryfo servers using `GET /api/v1/auth/providers` and surfaces TOFU
/// certificate metadata when a self-hosted server uses an untrusted cert.
class ServerDiscoveryService {
  ServerDiscoveryService({
    this._workspaceStore,
    this.timeout = const Duration(seconds: 10),
  });

  final WorkspaceStore? _workspaceStore;
  final Duration timeout;

  Future<ServerDiscoveryResult> discover(
    String rawUrl, {
    bool allowTofuPrompt = true,
  }) async {
    final normalized = normalizeServerUrl(rawUrl);
    if (normalized.isEmpty) {
      return const ServerDiscoveryResult(
        normalizedUrl: '',
        reachable: false,
        error: 'Server URL is required',
        errorCode: 'INVALID_URL',
      );
    }

    final uri = Uri.tryParse(normalized);
    if (uri == null || uri.host.isEmpty) {
      return ServerDiscoveryResult(
        normalizedUrl: normalized,
        reachable: false,
        error: 'Invalid server URL',
        errorCode: 'INVALID_URL',
      );
    }

    PendingUntrustedCert? capturedCert;
    final dio = Dio(
      BaseOptions(
        baseUrl: '$normalized/api/v1',
        connectTimeout: timeout,
        receiveTimeout: timeout,
        responseType: ResponseType.json,
      ),
    );
    dio.httpClientAdapter = IOHttpClientAdapter(
      createHttpClient: () {
        final client = HttpClient();
        client.findProxy = resolveBryfoProxy;
        client.badCertificateCallback = (cert, host, port) {
          if (!allowTofuPrompt) return false;
          final hostPort = TrustedCertPin.normalizeHostPort(host, port);
          final fp = computeCertificateSha256(cert);
          if (_workspaceStore != null &&
              _workspaceStore.isCertTrusted(hostPort, fp)) {
            return true;
          }
          capturedCert = PendingUntrustedCert(
            hostPort: hostPort,
            sha256Fingerprint: fp,
            subject: cert.subject,
            issuer: cert.issuer,
            expiresAt: cert.endValidity.toUtc(),
          );
          return false;
        };
        return client;
      },
    );

    try {
      final resp = await dio.get<dynamic>('/auth/providers');
      if (resp.data is Map<String, dynamic>) {
        final info =
            AuthProvidersInfo.fromJson(resp.data as Map<String, dynamic>);
        return ServerDiscoveryResult(
          normalizedUrl: normalized,
          reachable: true,
          providers: info,
        );
      }
      return ServerDiscoveryResult(
        normalizedUrl: normalized,
        reachable: false,
        error: 'Unexpected response format from server',
        errorCode: 'INVALID_RESPONSE',
      );
    } on DioException catch (err) {
      if (capturedCert != null) {
        return ServerDiscoveryResult(
          normalizedUrl: normalized,
          reachable: false,
          error: 'TLS certificate is not trusted yet',
          errorCode: 'UNTRUSTED_CERT',
          untrustedCertHostPort: capturedCert!.hostPort,
          untrustedCertFingerprint: capturedCert!.sha256Fingerprint,
          untrustedCertSubject: capturedCert!.subject,
          untrustedCertIssuer: capturedCert!.issuer,
          untrustedCertExpiresAt: capturedCert!.expiresAt,
        );
      }
      final apiErr = BryfoApiException.fromDioException(err);
      return ServerDiscoveryResult(
        normalizedUrl: normalized,
        reachable: false,
        error: apiErr.message,
        errorCode: apiErr.code.isEmpty ? 'HTTP_${apiErr.statusCode}' : apiErr.code,
      );
    } finally {
      dio.close(force: true);
    }
  }
}
