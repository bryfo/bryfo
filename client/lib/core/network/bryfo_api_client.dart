import 'dart:io';
import 'dart:typed_data';

import 'package:dio/dio.dart';

import '../models/models.dart';
import 'api_error.dart';
import 'step_up_manager.dart';

/// Complete typed client for all non-admin Bryfo backend HTTP endpoints.
class BryfoApiClient {
  BryfoApiClient({
    required this._dio,
    required String baseUrl,
    required this._workspaceId,
    required this._stepUpManager,
  })  : _baseUrl = baseUrl.endsWith('/')
            ? baseUrl.substring(0, baseUrl.length - 1)
            : baseUrl;

  final Dio _dio;
  final String _baseUrl;
  final String _workspaceId;
  final StepUpManager _stepUpManager;

  Dio get dio => _dio;
  String get baseUrl => _baseUrl;
  String get workspaceId => _workspaceId;

  Future<T> _call<T>(Future<T> Function() fn) async {
    try {
      return await fn();
    } on DioException catch (err) {
      throw BryfoApiException.fromDioException(err);
    }
  }

  Map<String, dynamic> _asMap(dynamic data) {
    if (data is Map<String, dynamic>) return data;
    if (data is Map) {
      return data.map((k, v) => MapEntry(k.toString(), v));
    }
    return const {};
  }

  List<T> _asList<T>(dynamic raw, T Function(Map<String, dynamic>) parser) {
    if (raw is! List) return const [];
    return raw
        .whereType<Map>()
        .map((e) => parser(e.map((k, v) => MapEntry(k.toString(), v))))
        .toList(growable: false);
  }

  // =========================================================================
  // URL Helpers
  // =========================================================================

  String buildProxyImageUrl(String rawUrl) =>
      '$_baseUrl/api/v1/proxy/image?url=${Uri.encodeQueryComponent(rawUrl)}';

  String buildAttachmentUrl(
    String attachmentId, {
    bool preview = false,
    bool download = false,
  }) {
    final base = '$_baseUrl/api/v1/attachments/${Uri.encodeComponent(attachmentId)}';
    if (preview) return '$base?preview=1';
    if (download) return '$base?download=1';
    return base;
  }

  String buildBimiUrl(String domain) =>
      '$_baseUrl/api/v1/bimi/${Uri.encodeComponent(domain)}';

  String buildExportArchiveUrl({MigrationExportScope? scope}) => scope != null
      ? '$_baseUrl/api/v1/account/export?scope=${Uri.encodeQueryComponent(scope.wireValue)}'
      : '$_baseUrl/api/v1/account/export';

  // =========================================================================
  // Auth, Cloud Auth, Security, Passkeys & Step-Up
  // =========================================================================

  Future<AuthProvidersInfo> authProviders() => _call(() async {
        final r = await _dio.get<dynamic>('/auth/providers');
        return AuthProvidersInfo.fromJson(_asMap(r.data));
      });

  Future<User> me() => _call(() async {
        final r = await _dio.get<dynamic>('/auth/me');
        return User.fromJson(_asMap(_asMap(r.data)['user']));
      });

  Future<({User? user, bool totpRequired, String? challengeToken})> login({
    required String email,
    required String password,
    String? totpCode,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/auth/login',
          data: {
            'email': email,
            'password': password,
            if (totpCode != null && totpCode.isNotEmpty) 'totp_code': totpCode,
          },
        );
        final m = _asMap(r.data);
        final userMap = m['user'];
        return (
          user: userMap is Map
              ? User.fromJson(
                  userMap.map((k, v) => MapEntry(k.toString(), v)),
                )
              : null,
          totpRequired: m['totp_required'] as bool? ?? false,
          challengeToken: m['challenge_token'] as String?,
        );
      });

  Future<User> register({
    required String email,
    required String displayName,
    required String password,
    String inviteCode = '',
    String? verificationCode,
    String? turnstileToken,
    bool? tosAccepted,
    String? tosVersion,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/auth/register',
          data: {
            'email': email,
            'display_name': displayName,
            'password': password,
            if (inviteCode.isNotEmpty) 'invite_code': inviteCode,
            if (verificationCode != null && verificationCode.isNotEmpty)
              'verification_code': verificationCode,
            if (turnstileToken != null && turnstileToken.isNotEmpty)
              'turnstile_token': turnstileToken,
            'tos_accepted': ?tosAccepted,
            'tos_version': ?tosVersion,
          },
        );
        return User.fromJson(_asMap(_asMap(r.data)['user']));
      });

  Future<void> sendVerificationCode({
    required String email,
    String purpose = 'register',
    String? turnstileToken,
  }) =>
      _call(() async {
        await _dio.post<dynamic>(
          '/auth/send-code',
          data: {
            'email': email,
            'purpose': purpose,
            if (turnstileToken != null && turnstileToken.isNotEmpty)
              'turnstile_token': turnstileToken,
          },
        );
      });

  Future<void> forgotPassword({
    required String email,
    String? turnstileToken,
  }) =>
      _call(() async {
        await _dio.post<dynamic>(
          '/auth/forgot-password',
          data: {
            'email': email,
            if (turnstileToken != null && turnstileToken.isNotEmpty)
              'turnstile_token': turnstileToken,
          },
        );
      });

  Future<void> resetPassword({
    required String email,
    required String code,
    required String newPassword,
  }) =>
      _call(() async {
        await _dio.post<dynamic>(
          '/auth/reset-password',
          data: {
            'email': email,
            'code': code,
            'new_password': newPassword,
          },
        );
      });

  Future<void> logout() => _call(() async {
        try {
          await _dio.post<dynamic>('/auth/logout');
        } finally {
          _stepUpManager.clear(_workspaceId);
        }
      });

  Future<User> completeOidcTotp({
    required String challengeToken,
    required String totpCode,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/auth/oidc/totp',
          data: {
            'challenge_token': challengeToken,
            'totp_code': totpCode,
          },
        );
        return User.fromJson(_asMap(_asMap(r.data)['user']));
      });

  Future<({User? user, bool totpRequired, String? challengeToken})>
      exchangeDesktopOauth({
    required String ticket,
    required String codeVerifier,
  }) =>
          _call(() async {
            final r = await _dio.post<dynamic>(
              '/auth/desktop/exchange',
              data: {
                'ticket': ticket,
                'code_verifier': codeVerifier,
              },
            );
            final m = _asMap(r.data);
            final userMap = m['user'];
            return (
              user: userMap is Map
                  ? User.fromJson(
                      userMap.map((k, v) => MapEntry(k.toString(), v)),
                    )
                  : null,
              totpRequired: m['totp_required'] as bool? ?? false,
              challengeToken: m['challenge_token'] as String?,
            );
          });

  Future<void> localBootstrap(String bootToken) => _call(() async {
        await _dio.post<dynamic>(
          '/auth/local/bootstrap',
          options: Options(headers: {'X-Bryfo-Local-Boot': bootToken}),
          data: {'boot_token': bootToken},
        );
      });

  Future<void> localShutdown(String bootToken) => _call(() async {
        await _dio.post<dynamic>(
          '/auth/local/shutdown',
          options: Options(headers: {'X-Bryfo-Local-Boot': bootToken}),
        );
      });

  Future<User> updateProfile({required String displayName}) => _call(() async {
        final r = await _dio.patch<dynamic>(
          '/auth/profile',
          data: {'display_name': displayName},
        );
        return User.fromJson(_asMap(_asMap(r.data)['user']));
      });

  Future<void> changePassword({
    required String currentPassword,
    required String newPassword,
  }) =>
      _call(() async {
        await _dio.patch<dynamic>(
          '/auth/password',
          data: {
            'current_password': currentPassword,
            'new_password': newPassword,
          },
        );
      });

  Future<TOTPSetupResponse> setupTotp() => _call(() async {
        final r = await _dio.post<dynamic>('/auth/totp/setup');
        return TOTPSetupResponse.fromJson(_asMap(r.data));
      });

  Future<List<String>> enableTotp(String code) => _call(() async {
        final r = await _dio.post<dynamic>(
          '/auth/totp/enable',
          data: {'code': code},
        );
        final raw = _asMap(r.data)['recovery_codes'];
        if (raw is List) {
          return raw.map((e) => e.toString()).toList(growable: false);
        }
        return const [];
      });

  Future<void> disableTotp(String code) => _call(() async {
        await _dio.post<dynamic>(
          '/auth/totp/disable',
          data: {'code': code},
        );
      });

  Future<List<String>> regenerateRecoveryCodes({
    String? password,
    String? totpCode,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/auth/totp/recovery-codes',
          data: {
            if (password != null && password.isNotEmpty) 'password': password,
            if (totpCode != null && totpCode.isNotEmpty) 'totp_code': totpCode,
          },
        );
        final raw = _asMap(r.data)['recovery_codes'];
        if (raw is List) {
          return raw.map((e) => e.toString()).toList(growable: false);
        }
        return const [];
      });

  Future<({String token, int expiresIn})> verifyStepUp({
    String? password,
    String? totpCode,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/auth/step-up',
          data: {
            if (password != null && password.isNotEmpty) 'password': password,
            if (totpCode != null && totpCode.isNotEmpty) 'totp_code': totpCode,
          },
        );
        final m = _asMap(r.data);
        final token = m['token'] as String? ?? '';
        final ttl = (m['expires_in'] as num?)?.toInt() ?? 600;
        if (token.isNotEmpty) {
          _stepUpManager.setToken(
            _workspaceId,
            token,
            ttl: Duration(seconds: ttl),
          );
        }
        return (token: token, expiresIn: ttl);
      });

  Future<PasskeyListResponse> listPasskeys() => _call(() async {
        final r = await _dio.get<dynamic>('/auth/passkeys');
        return PasskeyListResponse.fromJson(_asMap(r.data));
      });

  Future<PasskeyInfo> renamePasskey(String id, String name) => _call(() async {
        final r = await _dio.patch<dynamic>(
          '/auth/passkeys/${Uri.encodeComponent(id)}',
          data: {'name': name},
        );
        return PasskeyInfo.fromJson(_asMap(_asMap(r.data)['passkey']));
      });

  Future<void> deletePasskey(String id) => _call(() async {
        await _dio.delete<dynamic>(
          '/auth/passkeys/${Uri.encodeComponent(id)}',
        );
      });

  Future<List<UserSession>> listSessions() => _call(() async {
        final r = await _dio.get<dynamic>('/security/sessions');
        return _asList(_asMap(r.data)['sessions'], UserSession.fromJson);
      });

  Future<void> revokeSession(String hash) => _call(() async {
        await _dio.delete<dynamic>(
          '/security/sessions/${Uri.encodeComponent(hash)}',
        );
      });

  // =========================================================================
  // Accounts, Presets & XOAUTH2
  // =========================================================================

  Future<List<ProviderPreset>> listProviderPresets() => _call(() async {
        final r = await _dio.get<dynamic>('/accounts/presets');
        return _asList(_asMap(r.data)['presets'], ProviderPreset.fromJson);
      });

  Future<List<MailOAuthProviderInfo>> listMailOAuthProviders() =>
      _call(() async {
        final r = await _dio.get<dynamic>('/accounts/oauth/providers');
        return _asList(
          _asMap(r.data)['providers'],
          MailOAuthProviderInfo.fromJson,
        );
      });

  Future<String> startDesktopMailOAuth(String provider) => _call(() async {
        final r = await _dio.get<dynamic>(
          '/accounts/oauth/${Uri.encodeComponent(provider)}/start',
          queryParameters: const {'client': 'desktop'},
        );
        return _asMap(r.data)['auth_url'] as String? ?? '';
      });

  Future<List<MailAccount>> listAccounts() => _call(() async {
        final r = await _dio.get<dynamic>('/accounts');
        return _asList(_asMap(r.data)['accounts'], MailAccount.fromJson);
      });

  Future<MailAccount> addAccount({
    required String email,
    required String displayName,
    required String providerPreset,
    required String imapHost,
    required int imapPort,
    required String imapSecurity,
    required String smtpHost,
    required int smtpPort,
    required String smtpSecurity,
    required String username,
    required String password,
    bool? serverSavesSent,
    required String colorHex,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/accounts',
          data: {
            'email': email,
            'display_name': displayName,
            'provider_preset': providerPreset,
            'imap_host': imapHost,
            'imap_port': imapPort,
            'imap_security': imapSecurity,
            'smtp_host': smtpHost,
            'smtp_port': smtpPort,
            'smtp_security': smtpSecurity,
            'username': username,
            'password': password,
            'server_saves_sent': ?serverSavesSent,
            'color_hex': colorHex,
          },
        );
        return MailAccount.fromJson(_asMap(_asMap(r.data)['account']));
      });

  Future<MailAccount> updateAccount(
    String id, {
    String? displayName,
    String? colorHex,
    String? password,
    bool? serverSavesSent,
    bool? paused,
  }) =>
      _call(() async {
        final r = await _dio.patch<dynamic>(
          '/accounts/${Uri.encodeComponent(id)}',
          data: {
            'display_name': ?displayName,
            'color_hex': ?colorHex,
            'password': ?password,
            'server_saves_sent': ?serverSavesSent,
            'paused': ?paused,
          },
        );
        return MailAccount.fromJson(_asMap(_asMap(r.data)['account']));
      });

  Future<MailAccount> updateAccountProfile(
    String id, {
    String? signatureHtml,
    String? signatureText,
    List<String>? sendAsAliases,
    int? undoSendSeconds,
  }) =>
      _call(() async {
        final r = await _dio.patch<dynamic>(
          '/accounts/${Uri.encodeComponent(id)}/profile',
          data: {
            'signature_html': ?signatureHtml,
            'signature_text': ?signatureText,
            'send_as_aliases': ?sendAsAliases,
            'undo_send_seconds': ?undoSendSeconds,
          },
        );
        return MailAccount.fromJson(_asMap(_asMap(r.data)['account']));
      });

  Future<void> deleteAccount(String id) => _call(() async {
        await _dio.delete<dynamic>('/accounts/${Uri.encodeComponent(id)}');
      });

  Future<bool> syncAccount(String id) => _call(() async {
        final r = await _dio.post<dynamic>(
          '/accounts/${Uri.encodeComponent(id)}/sync',
        );
        return _asMap(r.data)['queued'] as bool? ?? false;
      });

  Future<BackfillResponse> backfillAccount(
    String id, {
    String folderRole = 'inbox',
    bool asyncMode = false,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/accounts/${Uri.encodeComponent(id)}/backfill',
          data: {'folder_role': folderRole, 'async': asyncMode},
        );
        return BackfillResponse.fromJson(_asMap(r.data));
      });

  // =========================================================================
  // Folders, Unread & Threads
  // =========================================================================

  Future<List<CustomFolder>> listFolders({String? accountId}) =>
      _call(() async {
        final r = await _dio.get<dynamic>(
          '/folders',
          queryParameters: {
            if (accountId != null && accountId.isNotEmpty)
              'account_id': accountId,
          },
        );
        return _asList(_asMap(r.data)['folders'], CustomFolder.fromJson);
      });

  Future<CustomFolder> createFolder({
    required String accountId,
    required String name,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/folders',
          data: {'account_id': accountId, 'name': name},
        );
        return CustomFolder.fromJson(_asMap(_asMap(r.data)['folder']));
      });

  Future<CustomFolder> renameFolder(String id, String name) => _call(() async {
        final r = await _dio.patch<dynamic>(
          '/folders/${Uri.encodeComponent(id)}',
          data: {'name': name},
        );
        return CustomFolder.fromJson(_asMap(_asMap(r.data)['folder']));
      });

  Future<void> deleteFolder(String id) => _call(() async {
        await _dio.delete<dynamic>('/folders/${Uri.encodeComponent(id)}');
      });

  Future<void> moveThreadsToFolder({
    required List<String> threadIds,
    required String folderId,
  }) =>
      _call(() async {
        await _dio.post<dynamic>(
          '/threads/move-folder',
          data: {'thread_ids': threadIds, 'folder_id': folderId},
        );
      });

  Future<UnreadSummary> unreadSummary({String? scope}) => _call(() async {
        final r = await _dio.get<dynamic>(
          '/unread',
          queryParameters: {
            if (scope != null && scope.isNotEmpty && scope != 'all')
              'scope': scope,
          },
        );
        return UnreadSummary.fromJson(_asMap(r.data));
      });

  Future<List<ThreadSummary>> listThreads({
    String scope = 'all',
    String folder = 'inbox',
    String? folderId,
    String? category,
    String? labelId,
    String? query,
    int limit = 50,
    int offset = 0,
  }) =>
      _call(() async {
        final r = await _dio.get<dynamic>(
          '/threads',
          queryParameters: {
            'scope': scope,
            'folder': folder,
            if (folderId != null && folderId.isNotEmpty) 'folder_id': folderId,
            if (category != null && category.isNotEmpty && category != 'all')
              'category': category,
            if (labelId != null && labelId.isNotEmpty) 'label_id': labelId,
            if (query != null && query.isNotEmpty) 'q': query,
            'limit': limit,
            'offset': offset,
          },
        );
        return _asList(_asMap(r.data)['threads'], ThreadSummary.fromJson);
      });

  Future<ThreadDetail> getThread(String id) => _call(() async {
        final r = await _dio.get<dynamic>('/threads/${Uri.encodeComponent(id)}');
        return ThreadDetail.fromJson(_asMap(r.data));
      });

  Future<void> batchUpdateThreads({
    required List<String> threadIds,
    required String action,
  }) =>
      _call(() async {
        await _dio.patch<dynamic>(
          '/threads/batch',
          data: {'thread_ids': threadIds, 'action': action},
        );
      });

  Future<void> snoozeThread(String id, String? until) => _call(() async {
        await _dio.post<dynamic>(
          '/threads/${Uri.encodeComponent(id)}/snooze',
          data: {'until': until},
        );
      });

  Future<String?> setThreadFollowup(String id, String? followupAt) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/threads/${Uri.encodeComponent(id)}/followup',
          data: {'followup_at': followupAt},
        );
        return _asMap(r.data)['followup_at'] as String?;
      });

  Future<void> addThreadLabel(String threadId, String labelId) =>
      _call(() async {
        await _dio.post<dynamic>(
          '/threads/${Uri.encodeComponent(threadId)}/labels/${Uri.encodeComponent(labelId)}',
        );
      });

  Future<void> removeThreadLabel(String threadId, String labelId) =>
      _call(() async {
        await _dio.delete<dynamic>(
          '/threads/${Uri.encodeComponent(threadId)}/labels/${Uri.encodeComponent(labelId)}',
        );
      });

  Future<void> deleteThreadPermanent(String threadId) => _call(() async {
        await _dio.delete<dynamic>(
          '/threads/${Uri.encodeComponent(threadId)}',
        );
      });

  Future<UnsubscribeResult> unsubscribeThread(String threadId) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/threads/${Uri.encodeComponent(threadId)}/unsubscribe',
        );
        return UnsubscribeResult.fromJson(_asMap(r.data));
      });

  Future<List<Note>> listThreadNotes(String threadId) => _call(() async {
        final r = await _dio.get<dynamic>(
          '/threads/${Uri.encodeComponent(threadId)}/notes',
        );
        return _asList(_asMap(r.data)['notes'], Note.fromJson);
      });

  Future<Note> createNote(
    String threadId, {
    required String content,
    String? color,
    bool? isPinned,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/threads/${Uri.encodeComponent(threadId)}/notes',
          data: {
            'content': content,
            'color': ?color,
            'is_pinned': ?isPinned,
          },
        );
        return Note.fromJson(_asMap(_asMap(r.data)['note']));
      });

  Future<Note> updateNote(
    String noteId, {
    required String content,
    String? color,
    bool? isPinned,
  }) =>
      _call(() async {
        final r = await _dio.patch<dynamic>(
          '/notes/${Uri.encodeComponent(noteId)}',
          data: {
            'content': content,
            'color': ?color,
            'is_pinned': ?isPinned,
          },
        );
        return Note.fromJson(_asMap(_asMap(r.data)['note']));
      });

  Future<void> deleteNote(String noteId) => _call(() async {
        await _dio.delete<dynamic>('/notes/${Uri.encodeComponent(noteId)}');
      });

  // =========================================================================
  // Messages, Sending, Scheduled, Drafts & Attachments
  // =========================================================================

  Future<String> getRawMessage(String messageId) => _call(() async {
        final r = await _dio.get<String>(
          '/messages/${Uri.encodeComponent(messageId)}/raw',
          options: Options(responseType: ResponseType.plain),
        );
        return r.data ?? '';
      });

  Future<String> rsvpMessage(String messageId, String status) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/messages/${Uri.encodeComponent(messageId)}/rsvp',
          data: {'status': status},
        );
        return _asMap(r.data)['status'] as String? ?? status;
      });

  Future<SendEmailResponse> sendEmail(SendEmailInput input) => _call(() async {
        final r = await _dio.post<dynamic>(
          '/messages/send',
          data: input.toJson(),
        );
        return SendEmailResponse.fromJson(_asMap(r.data));
      });

  Future<({bool ok, String status, String draftId})> cancelUndoSend(
    String undoToken,
  ) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/send/cancel/${Uri.encodeComponent(undoToken)}',
        );
        final m = _asMap(r.data);
        return (
          ok: m['ok'] as bool? ?? false,
          status: m['status'] as String? ?? '',
          draftId: m['draft_id'] as String? ?? '',
        );
      });

  Future<List<ScheduledMessage>> listScheduledMessages() => _call(() async {
        final r = await _dio.get<dynamic>('/messages/scheduled');
        return _asList(_asMap(r.data)['scheduled'], ScheduledMessage.fromJson);
      });

  Future<void> cancelScheduledMessage(String messageId) => _call(() async {
        await _dio.post<dynamic>(
          '/messages/${Uri.encodeComponent(messageId)}/cancel-schedule',
        );
      });

  Future<List<Draft>> listDrafts() => _call(() async {
        final r = await _dio.get<dynamic>('/drafts');
        return _asList(_asMap(r.data)['drafts'], Draft.fromJson);
      });

  Future<Draft> createDraft({
    required String accountId,
    String? fromAlias,
    String? threadId,
    required List<String> to,
    List<String>? cc,
    List<String>? bcc,
    required String subject,
    required String bodyHtml,
    required String bodyText,
    String? inReplyTo,
    List<String>? references,
    List<String>? attachmentIds,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/drafts',
          data: {
            'account_id': accountId,
            'from_alias': ?fromAlias,
            'thread_id': ?threadId,
            'to': to,
            'cc': ?cc,
            'bcc': ?bcc,
            'subject': subject,
            'body_html': bodyHtml,
            'body_text': bodyText,
            'in_reply_to': ?inReplyTo,
            'references': ?references,
            'attachment_ids': ?attachmentIds,
          },
        );
        return Draft.fromJson(_asMap(_asMap(r.data)['draft']));
      });

  Future<Draft> updateDraft(
    String id, {
    required String accountId,
    String? fromAlias,
    String? threadId,
    required List<String> to,
    List<String>? cc,
    List<String>? bcc,
    required String subject,
    required String bodyHtml,
    required String bodyText,
    String? inReplyTo,
    List<String>? references,
    List<String>? attachmentIds,
  }) =>
      _call(() async {
        final r = await _dio.patch<dynamic>(
          '/drafts/${Uri.encodeComponent(id)}',
          data: {
            'account_id': accountId,
            'from_alias': ?fromAlias,
            'thread_id': ?threadId,
            'to': to,
            'cc': ?cc,
            'bcc': ?bcc,
            'subject': subject,
            'body_html': bodyHtml,
            'body_text': bodyText,
            'in_reply_to': ?inReplyTo,
            'references': ?references,
            'attachment_ids': ?attachmentIds,
          },
        );
        return Draft.fromJson(_asMap(_asMap(r.data)['draft']));
      });

  Future<void> deleteDraft(String id) => _call(() async {
        await _dio.delete<dynamic>('/drafts/${Uri.encodeComponent(id)}');
      });

  Future<UploadedBlob> uploadAttachment({
    required String filePath,
    String? filename,
  }) =>
      _call(() async {
        final form = FormData.fromMap({
          'file': await MultipartFile.fromFile(filePath, filename: filename),
        });
        final r = await _dio.post<dynamic>('/attachments', data: form);
        return UploadedBlob.fromJson(_asMap(_asMap(r.data)['attachment']));
      });

  Future<UploadedBlob> uploadAttachmentBytes({
    required Uint8List bytes,
    required String filename,
  }) =>
      _call(() async {
        final form = FormData.fromMap({
          'file': MultipartFile.fromBytes(bytes, filename: filename),
        });
        final r = await _dio.post<dynamic>('/attachments', data: form);
        return UploadedBlob.fromJson(_asMap(_asMap(r.data)['attachment']));
      });

  Future<Uint8List> downloadAttachmentBytes(
    String id, {
    bool preview = false,
    bool download = false,
  }) =>
      _call(() async {
        final r = await _dio.get<List<int>>(
          '/attachments/${Uri.encodeComponent(id)}',
          queryParameters: {
            if (preview) 'preview': '1',
            if (download) 'download': '1',
          },
          options: Options(responseType: ResponseType.bytes),
        );
        return Uint8List.fromList(r.data ?? const []);
      });

  // =========================================================================
  // Labels, Templates, Contacts, Rules & Trusted Senders
  // =========================================================================

  Future<List<Label>> listLabels() => _call(() async {
        final r = await _dio.get<dynamic>('/labels');
        return _asList(_asMap(r.data)['labels'], Label.fromJson);
      });

  Future<Label> createLabel({
    required String name,
    required String colorHex,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/labels',
          data: {'name': name, 'color_hex': colorHex},
        );
        return Label.fromJson(_asMap(_asMap(r.data)['label']));
      });

  Future<void> deleteLabel(String id) => _call(() async {
        await _dio.delete<dynamic>('/labels/${Uri.encodeComponent(id)}');
      });

  Future<List<Template>> listTemplates() => _call(() async {
        final r = await _dio.get<dynamic>('/templates');
        return _asList(_asMap(r.data)['templates'], Template.fromJson);
      });

  Future<Template> createTemplate({
    required String name,
    required String subject,
    required String bodyHtml,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/templates',
          data: {'name': name, 'subject': subject, 'body_html': bodyHtml},
        );
        return Template.fromJson(_asMap(_asMap(r.data)['template']));
      });

  Future<Template> updateTemplate(
    String id, {
    required String name,
    required String subject,
    required String bodyHtml,
  }) =>
      _call(() async {
        final r = await _dio.patch<dynamic>(
          '/templates/${Uri.encodeComponent(id)}',
          data: {'name': name, 'subject': subject, 'body_html': bodyHtml},
        );
        return Template.fromJson(_asMap(_asMap(r.data)['template']));
      });

  Future<void> deleteTemplate(String id) => _call(() async {
        await _dio.delete<dynamic>('/templates/${Uri.encodeComponent(id)}');
      });

  Future<List<Contact>> listContacts({String query = '', int limit = 50}) =>
      _call(() async {
        final r = await _dio.get<dynamic>(
          '/contacts',
          queryParameters: {
            if (query.isNotEmpty) 'q': query,
            'limit': limit,
          },
        );
        return _asList(_asMap(r.data)['contacts'], Contact.fromJson);
      });

  Future<Contact> upsertContact({
    required String email,
    String? displayName,
    String? notes,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/contacts',
          data: {
            'email': email,
            'display_name': ?displayName,
            'notes': ?notes,
          },
        );
        return Contact.fromJson(_asMap(_asMap(r.data)['contact']));
      });

  Future<void> deleteContact(String id) => _call(() async {
        await _dio.delete<dynamic>('/contacts/${Uri.encodeComponent(id)}');
      });

  Future<List<MailRule>> listRules() => _call(() async {
        final r = await _dio.get<dynamic>('/rules');
        return _asList(_asMap(r.data)['rules'], MailRule.fromJson);
      });

  Future<MailRule> createRule(MailRuleInput input) => _call(() async {
        final r = await _dio.post<dynamic>('/rules', data: input.toJson());
        return MailRule.fromJson(_asMap(_asMap(r.data)['rule']));
      });

  Future<MailRule> updateRule(String id, MailRuleInput input) =>
      _call(() async {
        final r = await _dio.patch<dynamic>(
          '/rules/${Uri.encodeComponent(id)}',
          data: input.toJson(),
        );
        return MailRule.fromJson(_asMap(_asMap(r.data)['rule']));
      });

  Future<void> deleteRule(String id) => _call(() async {
        await _dio.delete<dynamic>('/rules/${Uri.encodeComponent(id)}');
      });

  Future<List<TrustedSender>> listTrustedSenders() => _call(() async {
        final r = await _dio.get<dynamic>('/privacy/trusted-senders');
        return _asList(
          _asMap(r.data)['trusted_senders'],
          TrustedSender.fromJson,
        );
      });

  Future<TrustedSender> addTrustedSender(String senderPattern) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/privacy/trusted-senders',
          data: {'sender_pattern': senderPattern},
        );
        return TrustedSender.fromJson(
          _asMap(_asMap(r.data)['trusted_sender']),
        );
      });

  Future<void> deleteTrustedSender({String? id, String? senderPattern}) =>
      _call(() async {
        if (id != null && id.isNotEmpty) {
          await _dio.delete<dynamic>(
            '/privacy/trusted-senders/${Uri.encodeComponent(id)}',
          );
          return;
        }
        await _dio.delete<dynamic>(
          '/privacy/trusted-senders',
          queryParameters: {
            'sender_pattern': ?senderPattern,
          },
        );
      });

  // =========================================================================
  // Privacy Aliases, Screener, Subscriptions, Feed & Push Preferences
  // =========================================================================

  Future<PrivacyAliasProviderView> getAliasProvider() => _call(() async {
        final r = await _dio.get<dynamic>('/aliases/provider');
        return PrivacyAliasProviderView.fromJson(_asMap(r.data));
      });

  Future<PrivacyAliasProviderView> saveAliasProvider({
    required String provider,
    String? endpoint,
    String? apiKey,
  }) =>
      _call(() async {
        final r = await _dio.put<dynamic>(
          '/aliases/provider',
          data: {
            'provider': provider,
            'endpoint': ?endpoint,
            'api_key': ?apiKey,
          },
        );
        return PrivacyAliasProviderView.fromJson(_asMap(r.data));
      });

  Future<List<PrivacyAlias>> listPrivacyAliases() => _call(() async {
        final r = await _dio.get<dynamic>('/aliases');
        return _asList(_asMap(r.data)['aliases'], PrivacyAlias.fromJson);
      });

  Future<PrivacyAlias> createPrivacyAlias({
    String? note,
    String? description,
    String? prefix,
    String? domain,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/aliases',
          data: {
            'note': ?note,
            'description': ?description,
            'prefix': ?prefix,
            'domain': ?domain,
          },
        );
        return PrivacyAlias.fromJson(_asMap(_asMap(r.data)['alias']));
      });

  Future<PrivacyAlias> updatePrivacyAlias(
    String id, {
    bool? enabled,
    String? note,
  }) =>
      _call(() async {
        final r = await _dio.patch<dynamic>(
          '/aliases/${Uri.encodeComponent(id)}',
          data: {
            'enabled': ?enabled,
            'note': ?note,
          },
        );
        return PrivacyAlias.fromJson(_asMap(_asMap(r.data)['alias']));
      });

  Future<ScreenerSummary> getScreener() => _call(() async {
        final r = await _dio.get<dynamic>('/screener');
        return ScreenerSummary.fromJson(_asMap(r.data));
      });

  Future<bool> updateScreenerSettings({required bool enabled}) =>
      _call(() async {
        final r = await _dio.put<dynamic>(
          '/screener/settings',
          data: {'enabled': enabled},
        );
        return _asMap(r.data)['enabled'] as bool? ?? enabled;
      });

  Future<int> decideScreenerSender({
    required String senderMatch,
    required String decision,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/screener/decide',
          data: {'sender_match': senderMatch, 'decision': decision},
        );
        return (_asMap(r.data)['affected_threads'] as num?)?.toInt() ?? 0;
      });

  Future<void> deleteScreenerSender(String id) => _call(() async {
        await _dio.delete<dynamic>(
          '/screener/senders/${Uri.encodeComponent(id)}',
        );
      });

  Future<List<SubscriptionSender>> listSubscriptions() => _call(() async {
        final r = await _dio.get<dynamic>('/subscriptions');
        return _asList(
          _asMap(r.data)['subscriptions'],
          SubscriptionSender.fromJson,
        );
      });

  Future<BulkUnsubscribeResult> bulkUnsubscribe({
    required List<String> senderEmails,
    bool archiveExisting = false,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/subscriptions/bulk-unsubscribe',
          data: {
            'sender_emails': senderEmails,
            'archive_existing': archiveExisting,
          },
        );
        return BulkUnsubscribeResult.fromJson(_asMap(r.data));
      });

  Future<FeedPage> listFeed({
    String? scope,
    bool unreadOnly = false,
    int limit = 30,
    int offset = 0,
  }) =>
      _call(() async {
        final r = await _dio.get<dynamic>(
          '/feed',
          queryParameters: {
            if (scope != null && scope.isNotEmpty) 'scope': scope,
            if (unreadOnly) 'unread_only': 'true',
            'limit': limit,
            'offset': offset,
          },
        );
        return FeedPage.fromJson(_asMap(r.data), offset: offset, limit: limit);
      });

  Future<PushPreferences> getPushPreferences() => _call(() async {
        final r = await _dio.get<dynamic>('/push/preferences');
        return PushPreferences.fromJson(_asMap(_asMap(r.data)['preferences']));
      });

  Future<PushPreferences> savePushPreferences(
    Map<String, dynamic> preferences,
  ) =>
      _call(() async {
        final r = await _dio.put<dynamic>(
          '/push/preferences',
          data: preferences,
        );
        return PushPreferences.fromJson(_asMap(_asMap(r.data)['preferences']));
      });

  // =========================================================================
  // AI, Digests, Personal Privacy Overlay & BYOK
  // =========================================================================

  Future<AIStatus> aiStatus() => _call(() async {
        final r = await _dio.get<dynamic>('/ai/status');
        return AIStatus.fromJson(_asMap(r.data));
      });

  Future<int> classifyHistory({bool force = false}) => _call(() async {
        final r = await _dio.post<dynamic>(
          '/ai/classify',
          data: {'force': force},
        );
        return (_asMap(r.data)['queued'] as num?)?.toInt() ?? 0;
      });

  Future<List<HybridSearchHit>> hybridSearch({
    required String query,
    int limit = 10,
    String? accountId,
  }) =>
      _call(() async {
        final r = await _dio.get<dynamic>(
          '/ai/search',
          queryParameters: {
            'q': query,
            'limit': limit,
            if (accountId != null &&
                accountId.isNotEmpty &&
                accountId != 'all')
              'account_id': accountId,
          },
        );
        return _asList(_asMap(r.data)['hits'], HybridSearchHit.fromJson);
      });

  Future<List<AIConversation>> listConversations() => _call(() async {
        final r = await _dio.get<dynamic>('/ai/conversations');
        return _asList(
          _asMap(r.data)['conversations'],
          AIConversation.fromJson,
        );
      });

  Future<AIConversation> createConversation({
    String? title,
    String? contextThreadId,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/ai/conversations',
          data: {
            'title': ?title,
            'context_thread_id': ?contextThreadId,
          },
        );
        return AIConversation.fromJson(
          _asMap(_asMap(r.data)['conversation']),
        );
      });

  Future<({AIConversation conversation, List<AIMessage> messages})>
      getConversation(String id) => _call(() async {
            final r = await _dio.get<dynamic>(
              '/ai/conversations/${Uri.encodeComponent(id)}',
            );
            final m = _asMap(r.data);
            return (
              conversation: AIConversation.fromJson(_asMap(m['conversation'])),
              messages: _asList(m['messages'], AIMessage.fromJson),
            );
          });

  Future<void> deleteConversation(String id) => _call(() async {
        await _dio.delete<dynamic>(
          '/ai/conversations/${Uri.encodeComponent(id)}',
        );
      });

  Future<String> summarizeThread(String threadId) => _call(() async {
        final r = await _dio.post<dynamic>(
          '/ai/summarize/${Uri.encodeComponent(threadId)}',
        );
        return _asMap(r.data)['summary'] as String? ?? '';
      });

  Future<ComposeAssistResult> composeAssist({
    required String instruction,
    String? draftText,
    String? contextThreadId,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/ai/compose',
          data: {
            'instruction': instruction,
            'draft_text': ?draftText,
            'context_thread_id': ?contextThreadId,
          },
        );
        return ComposeAssistResult.fromJson(_asMap(r.data));
      });

  Future<({UserAIConfig config, List<AIModelOption> siteModels})>
      getMyAIConfig() => _call(() async {
            final r = await _dio.get<dynamic>('/ai/my-config');
            final m = _asMap(r.data);
            return (
              config: UserAIConfig.fromJson(_asMap(m['config'])),
              siteModels: _asList(m['site_models'], AIModelOption.fromJson),
            );
          });

  Future<UserAIConfig> saveMyAIConfig(UserAIConfigUpdate update) =>
      _call(() async {
        final r = await _dio.put<dynamic>(
          '/ai/my-config',
          data: update.toJson(),
        );
        return UserAIConfig.fromJson(_asMap(_asMap(r.data)['config']));
      });

  Future<Map<String, dynamic>> probeMyBYOKModels({
    required String baseUrl,
    String? apiKey,
    String? userAgent,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/ai/my-config/probe',
          data: {
            'base_url': baseUrl,
            if (apiKey != null && apiKey.isNotEmpty) 'api_key': apiKey,
            if (userAgent != null && userAgent.isNotEmpty)
              'user_agent': userAgent,
          },
        );
        return _asMap(r.data);
      });

  Future<({String profile, int sampleCount, bool enabled})>
      learnMyWritingStyle() => _call(() async {
            final r = await _dio.post<dynamic>('/ai/my-style/learn');
            final m = _asMap(r.data);
            return (
              profile: m['writing_style_profile'] as String? ?? '',
              sampleCount: (m['sample_count'] as num?)?.toInt() ?? 0,
              enabled: m['writing_style_enabled'] as bool? ?? true,
            );
          });

  Future<MailRuleInput> generateMailRule(String prompt) => _call(() async {
        final r = await _dio.post<dynamic>(
          '/ai/rules/generate',
          data: {'prompt': prompt},
        );
        final ruleMap = _asMap(_asMap(r.data)['rule']);
        return MailRuleInput(
          name: ruleMap['name'] as String? ?? '',
          priority: (ruleMap['priority'] as num?)?.toInt(),
          enabled: ruleMap['enabled'] as bool?,
          matchMode: ruleMap['match_mode'] as String? ?? 'all',
          conditions: _asList(ruleMap['conditions'], MailRuleCondition.fromJson),
          actions: _asList(ruleMap['actions'], MailRuleAction.fromJson),
        );
      });

  Future<({List<AIDigest> digests, bool digestEnabled})> listDigests({
    int limit = 20,
  }) =>
      _call(() async {
        final r = await _dio.get<dynamic>(
          '/ai/digests',
          queryParameters: {'limit': limit},
        );
        final m = _asMap(r.data);
        return (
          digests: _asList(m['digests'], AIDigest.fromJson),
          digestEnabled: m['digest_enabled'] as bool? ?? false,
        );
      });

  Future<AIDigest> generateDigest() => _call(() async {
        final r = await _dio.post<dynamic>('/ai/digests/generate');
        return AIDigest.fromJson(_asMap(_asMap(r.data)['digest']));
      });

  Future<int> archiveDigestLowPriority(String digestId) => _call(() async {
        final r = await _dio.post<dynamic>(
          '/ai/digests/${Uri.encodeComponent(digestId)}/archive-low-priority',
        );
        return (_asMap(r.data)['archived_threads'] as num?)?.toInt() ?? 0;
      });

  Future<
      ({
        UserPrivacyOverlay config,
        bool allowPersonalPrivacy,
        bool billingEnabled,
      })> getMyPrivacyConfig() => _call(() async {
        final r = await _dio.get<dynamic>('/privacy/my-config');
        final m = _asMap(r.data);
        return (
          config: UserPrivacyOverlay.fromJson(_asMap(m['config'])),
          allowPersonalPrivacy:
              m['allow_personal_privacy'] as bool? ?? true,
          billingEnabled: m['billing_enabled'] as bool? ?? false,
        );
      });

  Future<UserPrivacyOverlay> saveMyPrivacyConfig(UserPrivacyOverlay overlay) =>
      _call(() async {
        final r = await _dio.put<dynamic>(
          '/privacy/my-config',
          data: overlay.toJson(),
        );
        return UserPrivacyOverlay.fromJson(_asMap(_asMap(r.data)['config']));
      });

  Future<PrivacyTryItResult> testMyPrivacyFilter({
    required String text,
    UserPrivacyOverlay? overlay,
    bool highRiskOnly = false,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/privacy/test',
          data: {
            'text': text,
            if (overlay != null) 'overlay': overlay.toJson(),
            'high_risk_only': highRiskOnly,
          },
        );
        return PrivacyTryItResult.fromJson(_asMap(r.data));
      });

  // =========================================================================
  // MCP Tokens & Pending Write Approvals
  // =========================================================================

  Future<List<APIToken>> listApiTokens() => _call(() async {
        final r = await _dio.get<dynamic>('/mcp/tokens');
        return _asList(_asMap(r.data)['tokens'], APIToken.fromJson);
      });

  Future<({String token, APIToken record})> createApiToken({
    required String name,
    required String scope,
    List<String>? allowedAccountIds,
    bool? applyPrivacyFilter,
    int? expiresInDays,
  }) =>
      _call(() async {
        final r = await _dio.post<dynamic>(
          '/mcp/tokens',
          data: {
            'name': name,
            'scope': scope,
            'allowed_account_ids': ?allowedAccountIds,
            'apply_privacy_filter': ?applyPrivacyFilter,
            'expires_in_days': ?expiresInDays,
          },
        );
        final m = _asMap(r.data);
        return (
          token: m['token'] as String? ?? '',
          record: APIToken.fromJson(_asMap(m['record'])),
        );
      });

  Future<void> updateApiToken(
    String id, {
    required bool applyPrivacyFilter,
  }) =>
      _call(() async {
        await _dio.patch<dynamic>(
          '/mcp/tokens/${Uri.encodeComponent(id)}',
          data: {'apply_privacy_filter': applyPrivacyFilter},
        );
      });

  Future<void> revokeApiToken(String id) => _call(() async {
        await _dio.delete<dynamic>('/mcp/tokens/${Uri.encodeComponent(id)}');
      });

  Future<List<MCPPendingAction>> listMcpPending() => _call(() async {
        final r = await _dio.get<dynamic>('/mcp/pending');
        return _asList(_asMap(r.data)['actions'], MCPPendingAction.fromJson);
      });

  Future<MCPPendingAction> approveMcpPending(String id) => _call(() async {
        final r = await _dio.post<dynamic>(
          '/mcp/pending/${Uri.encodeComponent(id)}/approve',
        );
        return MCPPendingAction.fromJson(_asMap(_asMap(r.data)['action']));
      });

  Future<void> rejectMcpPending(String id) => _call(() async {
        await _dio.post<dynamic>(
          '/mcp/pending/${Uri.encodeComponent(id)}/reject',
        );
      });

  // =========================================================================
  // GDPR Export, Restore, Import & Account Deletion
  // =========================================================================

  Future<void> deleteMyAccount({required String confirmation}) =>
      _call(() async {
        await _dio.post<dynamic>(
          '/auth/account/delete',
          data: {'confirmation': confirmation},
        );
      });

  Future<void> exportAccountArchiveToFile({
    required File destination,
    MigrationExportScope scope = MigrationExportScope.full,
    bool includeCredentials = false,
    String? passphrase,
    ProgressCallback? onReceiveProgress,
  }) =>
      _call(() async {
        final response = await _dio.post<ResponseBody>(
          '/account/export',
          data: {
            'scope': scope.wireValue,
            'include_credentials': includeCredentials,
            if (passphrase != null && passphrase.isNotEmpty)
              'passphrase': passphrase,
          },
          options: Options(
            responseType: ResponseType.stream,
            receiveTimeout: const Duration(minutes: 30),
          ),
          onReceiveProgress: onReceiveProgress,
        );
        final body = response.data;
        if (body == null) return;
        await destination.parent.create(recursive: true);
        final sink = destination.openWrite();
        try {
          await for (final chunk in body.stream) {
            sink.add(chunk);
          }
          await sink.flush();
        } finally {
          await sink.close();
        }
      });

  Future<MigrationRestoreSummary> restoreAccountArchive({
    required String filePath,
    String? filename,
    bool restoreConfig = true,
    bool restoreMail = true,
    String? passphrase,
    bool skipCredentials = false,
    ProgressCallback? onSendProgress,
  }) =>
      _call(() async {
        final form = FormData.fromMap({
          'file': await MultipartFile.fromFile(filePath, filename: filename),
          'restore_config': restoreConfig ? 'true' : 'false',
          'restore_mail': restoreMail ? 'true' : 'false',
          if (passphrase != null && passphrase.isNotEmpty)
            'passphrase': passphrase,
          if (skipCredentials) 'skip_credentials': 'true',
        });
        final r = await _dio.post<dynamic>(
          '/account/restore',
          data: form,
          options: Options(
            sendTimeout: const Duration(minutes: 30),
            receiveTimeout: const Duration(minutes: 30),
          ),
          onSendProgress: onSendProgress,
        );
        return MigrationRestoreSummary.fromJson(
          _asMap(_asMap(r.data)['result']),
        );
      });

  Future<AccountImportResult> importMailArchive({
    required String accountId,
    required String filePath,
    String? filename,
    ProgressCallback? onSendProgress,
  }) =>
      _call(() async {
        final form = FormData.fromMap({
          'account_id': accountId,
          'file': await MultipartFile.fromFile(filePath, filename: filename),
        });
        final r = await _dio.post<dynamic>(
          '/account/import',
          data: form,
          options: Options(
            sendTimeout: const Duration(minutes: 30),
            receiveTimeout: const Duration(minutes: 30),
          ),
          onSendProgress: onSendProgress,
        );
        return AccountImportResult.fromJson(_asMap(_asMap(r.data)['result']));
      });
}
