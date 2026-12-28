import 'package:bryfo_client/app/shortcuts.dart';
import 'package:bryfo_client/core/models/models.dart';
import 'package:bryfo_client/core/theme/theme.dart';
import 'package:bryfo_client/features/mail/mail.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

Widget _wrapTestApp(
  Widget child, {
  Brightness brightness = Brightness.light,
  BryfoSkin skin = BryfoSkin.contrast,
  Locale locale = const Locale('en'),
}) {
  return MaterialApp(
    locale: locale,
    theme: BryfoThemes.build(skin, brightness),
    home: Scaffold(body: child),
  );
}

ThreadSummary _sampleThread({
  String id = 't1',
  String? otpCode,
  int unreadCount = 1,
  List<Label> labels = const [],
  String accountEmail = 'alice@example.com',
  String accountColor = '#2563EB',
  bool? followupTriggered,
  String? snoozedUntil,
}) {
  return ThreadSummary(
    id: id,
    otpCode: otpCode,
    accountId: 'acc1',
    accountEmail: accountEmail,
    accountName: 'Alice',
    accountColor: accountColor,
    subject: 'Quarterly Update',
    snippet: 'Here is the summary for Q4.',
    participants: const [Address(name: 'Bob', email: 'bob@example.com')],
    primarySender: 'Bob',
    messageCount: 2,
    unreadCount: unreadCount,
    isStarred: false,
    hasAttachments: false,
    primaryRole: 'inbox',
    labels: labels,
    followupTriggered: followupTriggered,
    snoozedUntil: snoozedUntil,
    lastMessageAt: '2026-12-28T10:30:00Z',
  );
}

MailAccount _sampleAccount(String id, String email) => MailAccount(
      id: id,
      userId: 'u1',
      email: email,
      displayName: email.split('@').first,
      providerPreset: 'custom',
      authType: 'password',
      imapHost: 'imap.example.com',
      imapPort: 993,
      imapSecurity: 'tls',
      smtpHost: 'smtp.example.com',
      smtpPort: 465,
      smtpSecurity: 'tls',
      username: email,
      serverSavesSent: true,
      colorHex: '#2563EB',
      syncStatus: 'idle',
      createdAt: '2026-01-01T00:00:00Z',
    );

void main() {
  group('MailNavTarget', () {
    test('allowsOtpPill is false strictly for spam and trash', () {
      expect(const MailNavTarget.inbox().allowsOtpPill, isTrue);
      expect(const MailNavTarget.starred().allowsOtpPill, isTrue);
      expect(const MailNavTarget.archive().allowsOtpPill, isTrue);
      expect(const MailNavTarget.sent().allowsOtpPill, isTrue);
      expect(const MailNavTarget.spam().allowsOtpPill, isFalse);
      expect(const MailNavTarget.trash().allowsOtpPill, isFalse);
    });
  });

  group('MailBodyComplexityAnalyzer', () {
    test('routes plain and simple conversational HTML to L1 native renderer', () {
      expect(MailBodyComplexityAnalyzer.shouldUseSandboxWebView(''), isFalse);
      expect(
        MailBodyComplexityAnalyzer.shouldUseSandboxWebView(
          '<p>Hi there,</p><p>Please check <a href="https://example.com">the doc</a>.</p>'
          '<ul><li>Item 1</li><li><b>Item 2</b></li></ul>'
          '<blockquote>Quoted text</blockquote>',
        ),
        isFalse,
      );
      expect(
        MailBodyComplexityAnalyzer.shouldUseSandboxWebView(
          '<div><code>print("hello")</code><pre>line1\nline2</pre></div>',
        ),
        isFalse,
      );
    });

    test('routes newsletters, style tags, and layout tables to L2 WebView', () {
      expect(
        MailBodyComplexityAnalyzer.shouldUseSandboxWebView(
          '<style>.hero { background-color: #fff; max-width: 600px; }</style>'
          '<p>Newsletter</p>',
        ),
        isTrue,
      );
      expect(
        MailBodyComplexityAnalyzer.shouldUseSandboxWebView(
          '<table role="presentation" cellpadding="0"><tr><td>Col1</td><td>Col2</td></tr></table>',
        ),
        isTrue,
      );
      expect(
        MailBodyComplexityAnalyzer.shouldUseSandboxWebView(
          '<table><tr><td>A</td><td>B</td></tr><tr><td>C</td><td>D</td></tr></table>',
        ),
        isTrue,
      );
      expect(
        MailBodyComplexityAnalyzer.shouldUseSandboxWebView(
          '<div style="color:red">1</div>'
          '<div style="color:blue">2</div>'
          '<div style="color:green">3</div>'
          '<div style="color:black">4</div>'
          '<div style="color:gray">5</div>',
        ),
        isTrue,
      );
    });

    test('strips scripts, handlers, unsafe URIs, rewrites CID, blocks/proxies remote images', () {
      const html = '''
        <div>
          <script>alert('xss')</script>
          <p onclick="evil()">Hello</p>
          <a href="javascript:alert(1)">Bad Link</a>
          <a href="https://example.com/ok">Good Link</a>
          <img src="cid:logo123" alt="logo">
          <img src="https://tracker.example.com/open?id=1" width="1" height="1">
          <img src="https://cdn.example.com/photo.png" width="400" height="300">
        </div>
      ''';

      const attachments = [
        AttachmentMeta(
          id: 'att-42',
          messageId: 'm1',
          filename: 'logo.png',
          contentType: 'image/png',
          sizeBytes: 1200,
          contentId: '<logo123>',
          isInline: true,
        ),
      ];

      final blocked = MailBodyComplexityAnalyzer.sanitizeAndPrepareHtml(
        html,
        baseUrl: 'https://mail.example.com',
        attachments: attachments,
        allowRemoteImages: false,
      );

      expect(blocked.html, isNot(contains('<script')));
      expect(blocked.html, isNot(contains('onclick')));
      expect(blocked.html, isNot(contains('javascript:')));
      expect(blocked.html, contains('rel="noopener noreferrer"'));
      expect(
        blocked.html,
        contains('https://mail.example.com/api/v1/attachments/att-42?preview=1'),
      );
      expect(blocked.hasExternalImages, isTrue);
      expect(blocked.trackingPixelCount, 1);
      expect(blocked.blockedImageCount, 2);
      expect(blocked.html, isNot(contains('cdn.example.com/photo.png')));

      final allowed = MailBodyComplexityAnalyzer.sanitizeAndPrepareHtml(
        html,
        baseUrl: 'https://mail.example.com',
        attachments: attachments,
        allowRemoteImages: true,
      );
      expect(
        allowed.html,
        contains(
          'https://mail.example.com/api/v1/proxy/image?url=https%3A%2F%2Fcdn.example.com%2Fphoto.png',
        ),
      );
    });

    test('wrapSandboxDocument syncs color-scheme and surface background', () {
      final darkDoc = MailBodyComplexityAnalyzer.wrapSandboxDocument(
        sanitizedHtml: '<p>Hi</p>',
        backgroundHex: '#09090b',
        foregroundHex: '#ffffff',
        accentHex: '#7ab8ff',
        isDark: true,
      );
      expect(darkDoc, contains('color-scheme" content="dark"'));
      expect(darkDoc, contains('background-color: #09090b !important'));
      expect(darkDoc, contains('color: #ffffff !important'));
    });
  });

  group('ThreadListPane', () {
    testWidgets('shows OTP pill on Inbox and hides it on Spam and Trash', (tester) async {
      final thread = _sampleThread(otpCode: '482910');

      Widget buildFor(MailNavTarget target) => _wrapTestApp(
            ThreadListPane(
              state: MailWorkspaceState(
                activeTarget: target,
                threads: [thread],
                accounts: [_sampleAccount('acc1', 'alice@example.com')],
              ),
              onSelectThread: (_) {},
              onToggleMultiSelect: (_) {},
              onSelectAllVisible: () {},
              onClearMultiSelect: () {},
              onSearchChanged: (_) {},
              onSearchSubmitted: () {},
              onToggleSemanticSearch: () {},
              onToggleQuickFilter: ({unreadOnly, hasAttachment, starredOnly}) {},
              onClearQuickFilters: () {},
              onSelectCategory: (_) {},
              onRefresh: () async {},
              onLoadMore: () async {},
              onArchive: (_) async => null,
              onTrash: (_) async => null,
              onMarkRead: (_, _) async => null,
              onToggleStar: (_, _) async => null,
              onMarkSpam: (_, {notSpam = false}) async => null,
            ),
          );

      await tester.pumpWidget(buildFor(const MailNavTarget.inbox()));
      await tester.pumpAndSettle();
      expect(find.text('482910'), findsOneWidget);

      await tester.pumpWidget(buildFor(const MailNavTarget.spam()));
      await tester.pumpAndSettle();
      expect(find.text('482910'), findsNothing);

      await tester.pumpWidget(buildFor(const MailNavTarget.trash()));
      await tester.pumpAndSettle();
      expect(find.text('482910'), findsNothing);
    });

    testWidgets('caps custom labels at max 2 per row with +N badge and shows account prefix', (tester) async {
      final thread = _sampleThread(
        accountEmail: 'work@example.com',
        labels: const [
          Label(id: 'l1', name: 'VIP', colorHex: '#2563EB'),
          Label(id: 'l2', name: 'Finance', colorHex: '#16A34A'),
          Label(id: 'l3', name: 'Q4', colorHex: '#D97706'),
          Label(id: 'l4', name: 'Review', colorHex: '#DC2626'),
        ],
      );

      await tester.pumpWidget(
        _wrapTestApp(
          ThreadListPane(
            state: MailWorkspaceState(
              activeTarget: const MailNavTarget.inbox(),
              threads: [thread],
              accounts: [
                _sampleAccount('acc1', 'work@example.com'),
                _sampleAccount('acc2', 'home@example.com'),
              ],
            ),
            onSelectThread: (_) {},
            onToggleMultiSelect: (_) {},
            onSelectAllVisible: () {},
            onClearMultiSelect: () {},
            onSearchChanged: (_) {},
            onSearchSubmitted: () {},
            onToggleSemanticSearch: () {},
            onToggleQuickFilter: ({unreadOnly, hasAttachment, starredOnly}) {},
            onClearQuickFilters: () {},
            onSelectCategory: (_) {},
            onRefresh: () async {},
            onLoadMore: () async {},
            onArchive: (_) async => null,
            onTrash: (_) async => null,
            onMarkRead: (_, _) async => null,
            onToggleStar: (_, _) async => null,
            onMarkSpam: (_, {notSpam = false}) async => null,
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('VIP'), findsOneWidget);
      expect(find.text('Finance'), findsOneWidget);
      expect(find.text('Q4'), findsNothing);
      expect(find.text('Review'), findsNothing);
      expect(find.text('+2'), findsOneWidget);
      expect(find.text('work'), findsOneWidget);
    });

    testWidgets('supports horizontal swipe gestures to archive and toggle read', (tester) async {
      final archived = <List<String>>[];
      final markedRead = <(List<String>, bool)>[];
      final thread = _sampleThread(id: 't-swipe', unreadCount: 1);

      await tester.pumpWidget(
        _wrapTestApp(
          SizedBox(
            width: 380,
            height: 400,
            child: ThreadListPane(
              state: MailWorkspaceState(
                activeTarget: const MailNavTarget.inbox(),
                threads: [thread],
              ),
              onSelectThread: (_) {},
              onToggleMultiSelect: (_) {},
              onSelectAllVisible: () {},
              onClearMultiSelect: () {},
              onSearchChanged: (_) {},
              onSearchSubmitted: () {},
              onToggleSemanticSearch: () {},
              onToggleQuickFilter: ({unreadOnly, hasAttachment, starredOnly}) {},
              onClearQuickFilters: () {},
              onSelectCategory: (_) {},
              onRefresh: () async {},
              onLoadMore: () async {},
              onArchive: (ids) async {
                archived.add(ids);
                return () {};
              },
              onTrash: (_) async => null,
              onMarkRead: (ids, read) async {
                markedRead.add((ids, read));
                return null;
              },
              onToggleStar: (_, _) async => null,
              onMarkSpam: (_, {notSpam = false}) async => null,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Left swipe -> Archive
      await tester.drag(find.text('Quarterly Update'), const Offset(-260, 0));
      await tester.pumpAndSettle();
      expect(archived, [
        ['t-swipe'],
      ]);

      // Right swipe -> Toggle Read
      await tester.drag(find.text('Quarterly Update'), const Offset(260, 0));
      await tester.pumpAndSettle();
      expect(markedRead, hasLength(1));
      expect(markedRead.single.$1, ['t-swipe']);
      expect(markedRead.single.$2, isTrue);
    });
  });

  group('ThreadViewPane', () {
    testWidgets('folds earlier read messages, collapses AI pre-draft on reply, and handles narrow toolbar', (tester) async {
      String? rsvpStatus;
      final detail = ThreadDetail(
        thread: _sampleThread(id: 't-view', unreadCount: 0),
        messages: const [
          MessageDetail(
            id: 'm1',
            accountId: 'acc1',
            threadId: 't-view',
            folderId: 'f1',
            rfcMessageId: '<m1@example.com>',
            inReplyTo: '',
            references: [],
            fromName: 'Alice',
            fromEmail: 'alice@example.com',
            to: [Address(name: 'Bob', email: 'bob@example.com')],
            cc: [],
            subject: 'Quarterly Update',
            bodyText: 'Old read message content',
            bodyHtml: '',
            isRead: true,
            isStarred: false,
            sentAt: '2026-12-27T09:00:00Z',
          ),
          MessageDetail(
            id: 'm2',
            accountId: 'acc1',
            threadId: 't-view',
            folderId: 'f1',
            rfcMessageId: '<m2@example.com>',
            inReplyTo: '<m1@example.com>',
            references: ['<m1@example.com>'],
            fromName: 'Bob',
            fromEmail: 'bob@example.com',
            to: [Address(name: 'Alice', email: 'alice@example.com')],
            cc: [],
            subject: 'Quarterly Update',
            bodyText: 'Latest message content visible',
            bodyHtml: '',
            isRead: true,
            isStarred: false,
            sentAt: '2026-12-28T10:30:00Z',
            calendarEvent: CalendarEventMeta(
              uid: 'evt-1',
              summary: 'Q4 Review Meeting',
              startAt: '2026-12-29T15:00:00Z',
              endAt: '2026-12-29T16:00:00Z',
              location: 'Room 301',
            ),
          ),
        ],
        drafts: const [
          Draft(
            id: 'd-ai',
            accountId: 'acc1',
            threadId: 't-view',
            subject: 'Re: Quarterly Update',
            bodyHtml: '<p>Sounds great, count me in!</p>',
            bodyText: 'Sounds great, count me in!',
            isAiPredraft: true,
            updatedAt: '2026-12-28T10:35:00Z',
          ),
        ],
      );

      // Narrow container width (440px) simulates 4th AI sidebar squeezing reading pane.
      await tester.pumpWidget(
        _wrapTestApp(
          SizedBox(
            width: 440,
            height: 760,
            child: ThreadViewPane(
              detail: detail,
              loading: false,
              error: null,
              notes: const [],
              labels: const [],
              folders: const [],
              isSenderTrusted: (_) => false,
              apiClient: null,
              onArchive: (_) async => null,
              onTrash: (_) async => null,
              onDeletePermanent: (_) async => true,
              onMarkRead: (_, _) async => null,
              onToggleStar: (_, _) async => null,
              onMarkSpam: (_, {notSpam = false}) async => null,
              onSnooze: (_, _) async => null,
              onSetFollowup: (_, _) async {},
              onToggleLabel: (_, _) async {},
              onMoveToFolder: (_, _) async => true,
              onTrustSender: (_) async {},
              onUnsubscribe: (_) async => null,
              onRsvp: (_, status) async {
                rsvpStatus = status;
                return status;
              },
              onCreateNote: (_, _) async => null,
              onUpdateNote: (_, _) async => null,
              onDeleteNote: (_) async {},
              onSendQuickReply: ({required targetMessage, required text, replyAll = false, draftId}) async => null,
              onDeleteDraft: (_) async {},
              onToggleAiSidebar: () {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Toolbar folds snooze/followUp/move/spam at narrow width (no overflow exception)
      expect(tester.takeException(), isNull);
      expect(find.byIcon(Icons.snooze_outlined), findsNothing);
      expect(find.byIcon(Icons.more_horiz_rounded), findsWidgets);

      // Latest message visible; earlier read message collapsed (only snippet strip shown)
      expect(
        find.textContaining('Latest message content visible', findRichText: true),
        findsOneWidget,
      );
      expect(find.text('AI Pre-Draft'), findsOneWidget);
      expect(find.text('Q4 Review Meeting'), findsOneWidget);

      // Expand all reveals full earlier message body via HtmlWidget
      await tester.tap(find.text('Expand all'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('Old read message content', findRichText: true),
        findsWidgets,
      );

      // Clicking Accept calls RSVP callback
      await tester.tap(find.text('Accept'));
      await tester.pumpAndSettle();
      expect(rsvpStatus, 'accepted');

      // Opening inline reply automatically collapses AI Pre-Draft card
      await tester.tap(find.text('Reply'));
      await tester.pumpAndSettle();
      expect(find.text('AI Pre-Draft'), findsNothing);
      expect(find.text('Send'), findsOneWidget);
    });
  });

  group('CommandPaletteDialog', () {
    testWidgets('filters commands and executes selected item via Enter key', (tester) async {
      var composed = false;
      var searched = false;

      await tester.pumpWidget(
        _wrapTestApp(
          CommandPaletteDialog(
            actions: [
              CommandPaletteAction(
                id: 'compose',
                label: 'Compose Mail',
                shortcut: 'C',
                onSelected: () => composed = true,
              ),
              CommandPaletteAction(
                id: 'search',
                label: 'Search Inbox',
                shortcut: '/',
                onSelected: () => searched = true,
              ),
            ],
          ),
        ),
      );
      await tester.pumpAndSettle();

      await tester.enterText(find.byType(TextField), 'search');
      await tester.pumpAndSettle();

      expect(find.text('Search Inbox'), findsOneWidget);
      expect(find.text('Compose Mail'), findsNothing);

      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(searched, isTrue);
      expect(composed, isFalse);
    });
  });
}
