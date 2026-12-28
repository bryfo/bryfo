import '../models/auth_models.dart';

/// In-memory session-bound `X-Bryfo-Step-Up` token cache keyed by `workspaceId`.
///
/// Mirrors the backend 10-minute TTL and clears automatically on expiry or logout.
class StepUpManager {
  StepUpManager({DateTime Function()? clock}) : _clock = clock ?? DateTime.now;

  static const Duration defaultTtl = Duration(minutes: 10);

  final DateTime Function() _clock;
  final Map<String, _StepUpEntry> _tokens = {};

  void setToken(
    String workspaceId,
    String token, {
    Duration ttl = defaultTtl,
  }) {
    if (token.isEmpty) {
      _tokens.remove(workspaceId);
      return;
    }
    final expiresAt = _clock().toUtc().add(ttl);
    _tokens[workspaceId] = _StepUpEntry(token: token, expiresAt: expiresAt);
  }

  String? getToken(String workspaceId) {
    final entry = _tokens[workspaceId];
    if (entry == null) return null;
    if (!_clock().toUtc().isBefore(entry.expiresAt)) {
      _tokens.remove(workspaceId);
      return null;
    }
    return entry.token;
  }

  StepUpStatus getStatus(String workspaceId) {
    final entry = _tokens[workspaceId];
    final now = _clock().toUtc();
    if (entry == null || !now.isBefore(entry.expiresAt)) {
      _tokens.remove(workspaceId);
      return const StepUpStatus(verified: false);
    }
    return StepUpStatus(verified: true, expiresAt: entry.expiresAt);
  }

  void clear(String workspaceId) {
    _tokens.remove(workspaceId);
  }

  void clearAll() {
    _tokens.clear();
  }

  /// Returns true if [path] requires or honors `X-Bryfo-Step-Up`.
  static bool shouldAttachHeader(String path) {
    return path.startsWith('/admin') ||
        path == '/auth/totp/recovery-codes' ||
        path == '/auth/account/delete' ||
        path.startsWith('/auth/passkeys/') ||
        path == '/account/export' ||
        path.startsWith('/account/export?') ||
        path == '/account/restore' ||
        path == '/mcp/tokens' ||
        path.startsWith('/mcp/tokens/') ||
        path.startsWith('/mailserver/');
  }
}

class _StepUpEntry {
  const _StepUpEntry({
    required this.token,
    required this.expiresAt,
  });

  final String token;
  final DateTime expiresAt;
}
