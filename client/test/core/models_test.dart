import 'package:bryfo_client/core/models/models.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  group('Workspace & Client models', () {
    test('ClientSettings defaults match specification', () {
      const s = ClientSettings();
      expect(s.skin, 'contrast');
      expect(s.themeMode, 'system');
      expect(s.lang, 'system');
      expect(s.localPort, 18470);
      expect(s.trayHibernateAfterMinutes, 5);
      expect(s.minimizeToTray, true);
      expect(s.railMode, 'auto');
      expect(s.syncIntervalMinutes, 15);
      expect(s.wifiOnlySync, false);
      expect(s.defaultCloudUrl, 'https://app.bryfo.com');

      final roundTripped = ClientSettings.fromJson(s.toJson());
      expect(roundTripped, s);
    });

    test('WorkspaceConfig round-trips exact wire keys', () {
      final now = DateTime.utc(2026, 12, 28, 12, 0, 0);
      final ws = WorkspaceConfig(
        id: 'sh_1',
        name: 'Team Mail',
        kind: WorkspaceKind.selfHosted,
        baseUrl: 'https://mail.example.com',
        userEmail: 'alice@example.com',
        userDisplayName: 'Alice',
        serverVersion: '0.4.0',
        lastConnectedAt: now,
        createdAt: now,
      );
      final json = ws.toJson();
      expect(json['kind'], 'self_hosted');
      expect(json['base_url'], 'https://mail.example.com');
      expect(json['user_email'], 'alice@example.com');
      expect(json['server_version'], '0.4.0');

      final restored = WorkspaceConfig.fromJson(json);
      expect(restored, ws);
      expect(restored.isSelfHosted, true);
      expect(restored.isCloud, false);
    });

    test('TrustedCertPin normalizes hostPort and fingerprint', () {
      final pin = TrustedCertPin.fromJson({
        'host_port': 'Mail.Example.COM:443',
        'sha256_fingerprint': 'AA:BB:CC:DD',
        'trusted_at': '2026-12-28T00:00:00Z',
      });
      expect(pin.hostPort, 'mail.example.com:443');
      expect(pin.sha256Fingerprint, 'aabbccdd');
      expect(TrustedCertPin.fromJson(pin.toJson()), pin);
    });
  });

  group('Auth & Security models', () {
    test('AuthProvidersInfo & User & PasskeyInfo round-trip', () {
      final providersJson = {
        'password_enabled': true,
        'passkeys_enabled': true,
        'oidc_enabled': true,
        'oidc_provider_name': 'Authentik',
        'site_name': 'Bryfo Cloud',
        'server_version': '0.4.0',
        'desktop_capabilities': {
          'oauth_exchange': true,
          'mail_oauth_desktop': true,
          'local_bootstrap': false,
        },
        'deployment_mode': 'cloud',
        'billing_enabled': true,
        'open_registration': true,
        'require_email_verify': true,
        'turnstile_site_key': '0xSITEKEY',
        'system_smtp_configured': true,
        'emergency_read_only': false,
        'outbound_smtp_paused': false,
        'mcp_disabled': false,
        'ai_disabled': false,
        'invite_and_oidc_register_paused': false,
        'maintenance_banner': 'Scheduled maintenance',
      };
      final info = AuthProvidersInfo.fromJson(providersJson);
      expect(info.toJson(), providersJson);

      final user = User.fromJson({
        'id': 'u-1',
        'email': 'alice@example.com',
        'display_name': 'Alice',
        'role': 'admin',
        'is_active': true,
        'totp_enabled': true,
        'screener_enabled': true,
        'has_password': true,
        'has_oidc': false,
        'has_passkeys': true,
        'email_verified_at': '2026-01-01T00:00:00Z',
        'created_at': '2026-01-01T00:00:00Z',
      });
      expect(user.isAdmin, true);
      expect(user.toJson()['display_name'], 'Alice');
      expect(user.toJson()['totp_enabled'], true);

      final pk = PasskeyInfo.fromJson({
        'id': 'pk-1',
        'credential_id': 'cred123',
        'name': 'MacBook Touch ID',
        'aaguid': '00000000-0000-0000-0000-000000000000',
        'provider_name': 'iCloud Keychain',
        'transports': ['internal', 'hybrid'],
        'backup_eligible': true,
        'backup_state': true,
        'clone_warning': false,
        'created_at': '2026-01-01T00:00:00Z',
      });
      expect(pk.toJson()['backup_eligible'], true);
      expect(pk.toJson()['transports'], ['internal', 'hybrid']);
    });
  });

  group('Mail Core & UX models', () {
    test('ThreadSummary preserves all UX fields verbatim', () {
      final raw = {
        'otp_code': '482910',
        'id': 'th-1',
        'account_id': 'acc-1',
        'account_email': 'alice@example.com',
        'account_name': 'Alice Work',
        'account_color': '#2563eb',
        'subject': 'Your login code',
        'snippet': 'Use 482910 to sign in',
        'participants': [
          {'name': 'Security', 'email': 'noreply@example.com'},
        ],
        'primary_sender': 'Security',
        'message_count': 2,
        'unread_count': 1,
        'is_starred': true,
        'has_attachments': false,
        'primary_role': 'inbox',
        'ai_category': 'primary',
        'snoozed_until': '2026-12-29T08:00:00Z',
        'followup_at': '2026-12-30T09:00:00Z',
        'followup_triggered': false,
        'screener_status': 'approved',
        'labels': [
          {'id': 'lbl-1', 'name': 'Urgent', 'color_hex': '#ef4444'},
        ],
        'last_message_at': '2026-12-28T10:00:00Z',
      };
      final t = ThreadSummary.fromJson(raw);
      expect(t.otpCode, '482910');
      expect(t.aiCategory, 'primary');
      expect(t.snoozedUntil, '2026-12-29T08:00:00Z');
      expect(t.followupAt, '2026-12-30T09:00:00Z');
      expect(t.followupTriggered, false);
      expect(t.screenerStatus, 'approved');
      expect(t.labels.single.name, 'Urgent');
      expect(t.accountColor, '#2563eb');
      expect(t.accountEmail, 'alice@example.com');
      expect(t.accountName, 'Alice Work');
      expect(t.toJson(), raw);
    });

    test('MessageDetail, CalendarEventMeta & MailRule round-trip', () {
      final msg = MessageDetail.fromJson({
        'id': 'm-1',
        'account_id': 'acc-1',
        'thread_id': 'th-1',
        'folder_id': 'f-1',
        'rfc_message_id': '<abc@example.com>',
        'in_reply_to': '',
        'references': ['<prev@example.com>'],
        'from_name': 'Bob',
        'from_email': 'bob@example.com',
        'to': [
          {'name': 'Alice', 'email': 'alice@example.com'},
        ],
        'cc': <Map<String, dynamic>>[],
        'subject': 'Standup',
        'body_text': 'Join us',
        'body_html': '<p>Join us</p>',
        'is_read': true,
        'is_starred': false,
        'sent_at': '2026-12-28T10:00:00Z',
        'auth_results': {'spf': 'pass', 'dkim': 'pass', 'dmarc': 'pass'},
        'calendar_event': {
          'uid': 'evt-1',
          'summary': 'Daily Standup',
          'start_at': '2026-12-29T09:00:00Z',
          'attendees': [
            {'name': 'Alice', 'email': 'alice@example.com', 'status': 'ACCEPTED'},
          ],
        },
        'attachments': [
          {
            'id': 'att-1',
            'message_id': 'm-1',
            'filename': 'agenda.pdf',
            'content_type': 'application/pdf',
            'size_bytes': 12345,
            'is_inline': false,
            'stored_remotely': true,
          },
        ],
      });
      expect(msg.authResults?.dkim, 'pass');
      expect(msg.calendarEvent?.attendees?.single.status, 'ACCEPTED');
      expect(msg.attachments.single.storedRemotely, true);
      expect(MessageDetail.fromJson(msg.toJson()).id, 'm-1');

      final rule = MailRule.fromJson({
        'id': 'r-1',
        'user_id': 'u-1',
        'name': 'Archive Newsletters',
        'priority': 10,
        'enabled': true,
        'match_mode': 'all',
        'conditions': [
          {'field': 'from', 'operator': 'contains', 'value': 'newsletter'},
        ],
        'actions': [
          {'type': 'archive'},
          {'type': 'add_label', 'value': 'Reading'},
        ],
        'created_at': '2026-12-28T00:00:00Z',
        'updated_at': '2026-12-28T00:00:00Z',
      });
      expect(rule.conditions.single.operator, 'contains');
      expect(rule.actions.last.value, 'Reading');
      expect(MailRule.fromJson(rule.toJson()).name, 'Archive Newsletters');
    });

    test('FeedPage, PrivacyTryItResult, UserPrivacyOverlay round-trip', () {
      final page = FeedPage.fromJson({
        'items': [
          {
            'thread_id': 't-1',
            'message_id': 'm-1',
            'account_id': 'a-1',
            'account_email': 'me@example.com',
            'account_name': 'Me',
            'account_color': '#0ea5e9',
            'subject': 'Weekly Digest',
            'from_name': 'Editor',
            'from_email': 'editor@example.com',
            'sent_at': '2026-12-28T08:00:00Z',
            'is_read': false,
            'is_starred': false,
            'snippet': 'Top stories',
            'body_html': '<p>Top stories</p>',
            'body_text': 'Top stories',
            'list_unsubscribe_url': 'https://example.com/unsub',
            'list_unsubscribe_post': true,
            'attachments': <Map<String, dynamic>>[],
          },
        ],
      }, offset: 0, limit: 1);
      expect(page.items.length, 1);
      expect(page.hasMore, true);

      final privacyRes = PrivacyTryItResult.fromJson({
        'hits': [
          {
            'kind': 'EMAIL',
            'rule_id': 'builtin_email',
            'rule_name': 'Email',
            'start': 0,
            'end': 17,
            'original': 'alice@example.com',
            'surrogate': 'user_1@mask.local',
            'high_risk': false,
          },
        ],
        'masked_text': 'user_1@mask.local',
        'restored_text': 'alice@example.com',
        'summary_by_kind': {'EMAIL': 1},
      });
      expect(privacyRes.summaryByKind['EMAIL'], 1);

      const overlay = UserPrivacyOverlay(
        enabled: true,
        mode: 'placeholder',
        allowlist: ['support@example.com'],
        customRules: [
          PrivacyRule(
            id: 'c1',
            name: 'Ticket ID',
            kind: 'CUSTOM',
            pattern: r'TK-\d+',
            highRisk: true,
          ),
        ],
      );
      expect(
        UserPrivacyOverlay.fromJson(overlay.toJson()).customRules.single.id,
        'c1',
      );
    });
  });

  group('AI & MCP models', () {
    test('AIDigest, UserAIConfig, APIToken, MCPPendingAction, HybridSearchHit',
        () {
      final digest = AIDigest.fromJson({
        'id': 'd-1',
        'period_label': 'Morning Brief',
        'window_start': '2026-12-28T00:00:00Z',
        'window_end': '2026-12-28T12:00:00Z',
        'thread_count': 4,
        'summary_markdown': '## Highlights',
        'highlights': [
          {
            'thread_id': 'th-1',
            'subject': 'Invoice',
            'from_name': 'Billing',
            'from_email': 'billing@example.com',
            'category': 'updates',
            'action_needed': true,
            'one_liner': 'Due Friday',
          },
        ],
        'created_at': '2026-12-28T12:00:00Z',
      });
      expect(digest.highlights.single.actionNeeded, true);
      expect(AIDigest.fromJson(digest.toJson()).periodLabel, 'Morning Brief');

      final cfg = UserAIConfig.fromJson({
        'user_id': 'u-1',
        'mode': 'byok',
        'site_chat_model': 'gpt-4o-mini',
        'byok_base_url': 'https://api.openai.com/v1',
        'byok_has_api_key': true,
        'byok_chat_model': 'gpt-4o',
        'byok_classify_model': 'gpt-4o-mini',
        'byok_user_agent': 'bryfo',
        'allow_byok': true,
        'writing_style_enabled': true,
        'writing_style_profile': 'Concise and friendly',
        'auto_predraft_enabled': true,
        'digest_enabled': true,
        'updated_at': '2026-12-28T12:00:00Z',
      });
      expect(cfg.byokHasApiKey, true);
      expect(cfg.autoPredraftEnabled, true);

      final hit = HybridSearchHit.fromJson({
        'thread_id': 'th-2',
        'message_id': 'm-2',
        'account_id': 'a-1',
        'account_email': 'alice@example.com',
        'subject': 'Contract',
        'from_name': 'Legal',
        'from_email': 'legal@example.com',
        'snippet': 'Signed copy attached',
        'sent_at': '2026-12-27T10:00:00Z',
        'score': 0.91,
        'match_source': 'hybrid',
      });
      expect(hit.matchSource, 'hybrid');
      expect(hit.score, closeTo(0.91, 1e-6));

      final sse = SSEEvent(event: 'mail.new', data: '{"thread_id":"th-1"}', id: '42');
      expect(sse.jsonData?['thread_id'], 'th-1');
    });
  });
}
