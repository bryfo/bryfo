import 'package:dio/dio.dart';

/// Structured error thrown by Bryfo API requests, mirroring the backend's
/// `{"code": "...", "error": "...", "details": {...}}` envelope.
class BryfoApiException implements Exception {
  const BryfoApiException({
    required this.statusCode,
    required this.code,
    required this.message,
    this.details,
  });

  final int statusCode;
  final String code;
  final String message;
  final Map<String, dynamic>? details;

  bool get isUnauthorized => statusCode == 401;
  bool get isForbidden => statusCode == 403;
  bool get isNotFound => statusCode == 404;
  bool get isRateLimited => statusCode == 429 || code == 'RATE_LIMITED';
  bool get isStepUpRequired =>
      statusCode == 403 &&
      (code == 'STEP_UP_REQUIRED' || code == 'STEP_UP_REAUTH_REQUIRED');
  bool get isPasskeyNotFound =>
      statusCode == 404 && code == 'PASSKEY_NOT_FOUND';
  bool get isInsufficientCredits =>
      statusCode == 402 || code == 'INSUFFICIENT_CREDITS';
  bool get isStorageQuotaExceeded => code == 'STORAGE_QUOTA_EXCEEDED';

  factory BryfoApiException.fromResponse(
    int statusCode,
    dynamic data, {
    String? fallbackMessage,
  }) {
    String code = '';
    String message = fallbackMessage ?? 'HTTP $statusCode';
    Map<String, dynamic>? details;

    if (data is Map) {
      final rawCode = data['code'];
      if (rawCode is String && rawCode.isNotEmpty) {
        code = rawCode;
      }
      final rawError = data['error'];
      if (rawError is String && rawError.isNotEmpty) {
        message = rawError;
      }
      final rawDetails = data['details'];
      if (rawDetails is Map) {
        details = rawDetails.map((k, v) => MapEntry(k.toString(), v));
      }
    } else if (data is String && data.trim().isNotEmpty) {
      message = data.trim();
    }

    return BryfoApiException(
      statusCode: statusCode,
      code: code,
      message: message,
      details: details,
    );
  }

  factory BryfoApiException.fromDioException(DioException error) {
    final existing = error.error;
    if (existing is BryfoApiException) {
      return existing;
    }

    final response = error.response;
    if (response != null) {
      return BryfoApiException.fromResponse(
        response.statusCode ?? 0,
        response.data,
        fallbackMessage: error.message,
      );
    }

    String code = 'NETWORK_ERROR';
    String message = error.message ?? 'Network request failed';
    switch (error.type) {
      case DioExceptionType.connectionTimeout:
      case DioExceptionType.sendTimeout:
      case DioExceptionType.receiveTimeout:
      case DioExceptionType.transformTimeout:
        code = 'TIMEOUT';
        message = 'Request timed out';
      case DioExceptionType.connectionError:
        code = 'CONNECTION_ERROR';
        message = error.message ?? 'Unable to connect to server';
      case DioExceptionType.badCertificate:
        code = 'BAD_CERTIFICATE';
        message = 'TLS certificate verification failed';
      case DioExceptionType.cancel:
        code = 'CANCELLED';
        message = 'Request was cancelled';
      case DioExceptionType.badResponse:
      case DioExceptionType.unknown:
        break;
    }
    return BryfoApiException(
      statusCode: 0,
      code: code,
      message: message,
    );
  }

  @override
  String toString() => code.isNotEmpty
      ? 'BryfoApiException($statusCode $code): $message'
      : 'BryfoApiException($statusCode): $message';
}
