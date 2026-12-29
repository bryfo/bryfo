import 'dart:async';

import 'package:bryfo_client/core/l10n/l10n.dart';
import 'package:bryfo_client/core/models/models.dart';
import 'package:bryfo_client/core/network/api_error.dart';
import 'package:bryfo_client/core/network/bryfo_api_client.dart';
import 'package:bryfo_client/core/network/bryfo_sse_client.dart';
import 'package:bryfo_client/core/theme/theme.dart';
import 'package:bryfo_client/features/ai/ai.dart';
import 'package:bryfo_client/features/compose/compose.dart';
import 'package:bryfo_client/features/digests/digests.dart';
import 'package:bryfo_client/features/feed/feed.dart';
import 'package:bryfo_client/features/screener/screener.dart';
import 'package:bryfo_client/shared/widgets/widgets.dart';
import 'package:dio/dio.dart';
import 'package:flutter_localizations/flutter_localizations.dart'
    show GlobalWidgetsLocalizations;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:mocktail/mocktail.dart';

class _MockApiClient extends Mock implements BryfoApiClient {}

class _MockSseClient extends Mock implements BryfoSseClient {}

Widget _wrapTestApp(
  Widget child, {
  Locale locale = const Locale('en'),
  BryfoSkin skin = BryfoSkin.contrast,
  Brightness brightness = Brightness.light,
}) {
  return ProviderScope(
    child: MaterialApp(
      locale: locale,
      supportedLocales: const [Locale('en'), Locale('zh', 'CN')],
      localizationsDelegates: const [
        GlobalMaterialLocalizations.delegate,
        GlobalWidgetsLocalizations.delegate,
      ],
      theme: BryfoThemes.build(skin, brightness),
      home: Scaffold(body: child),
    ),
  );
}

MailAccount _sampleAccount() => const MailAccount(
      id: 'acc-1',
      userId: 'user-1',
      email: 'alice@example.com',
      displayName: 'Alice Example',
      providerPreset: 'generic',
      authType: 'password',
      imapHost: 'imap.example.com',
      imapPort: 993,
      imapSecurity: 'tls',
      smtpHost: 'smtp.example.com',
      smtpPort: 465,
      smtpSecurity: 'tls',
      username: 'alice@example.com',
      serverSavesSent: true,
      colorHex: '#2563eb',
      syncStatus: 'idle',
      sendAsAliases: ['alias@example.com'],
      undoSendSeconds: 5,
      createdAt: '2026-01-01T00:00:00Z',
    );

void main() {
  setUpAll(() {
    registerFallbackValue(
      const SendEmailInput(
        accountId: 'acc-1',
        to: ['bob@example.com'],
        subject: 'Hi',
        bodyHtml: '<p>Hi</p>',
        bodyText: 'Hi',
      ),
    );
    registerFallbackValue(CancelToken());
  });

  group('RichMailEditorController', () {
    test('serializes bold, italic, underline and links cleanly', () {
      final ctrl = RichMailEditorController();
      addTearDown(ctrl.dispose);

      ctrl.insertPlainText('Hello Bryfo world');
      ctrl.textController.selection =
          const TextSelection(baseOffset: 0, extentOffset: 5);
      ctrl.toggleBold();
      ctrl.textController.selection =
          const TextSelection(baseOffset: 6, extentOffset: 11);
      ctrl.toggleItalic();
      ctrl.toggleUnderline();
      ctrl.textController.selection =
          const TextSelection(baseOffset: 12, extentOffset: 17);
      final inserted = ctrl.insertLink('https://example.com');

      expect(inserted, isTrue);
      final html = ctrl.toCleanHtml();
      expect(html, contains('<strong>Hello</strong>'));
      expect(html, contains('<em><u>Bryfo</u></em>'));
      expect(
        html,
        contains(
          '<a href="https://example.com" rel="noopener noreferrer">world</a>',
        ),
      );
    });

    test('rejects unsafe javascript link schemes', () {
      final ctrl = RichMailEditorController();
      addTearDown(ctrl.dispose);

      ctrl.insertPlainText('click me');
      expect(ctrl.insertLink('javascript:alert(1)'), isFalse);
      expect(ctrl.toCleanHtml(), isNot(contains('javascript:')));
    });

    test('handles bullet list, blockquote, code block and plain text export',
        () {
      final ctrl = RichMailEditorController();
      addTearDown(ctrl.dispose);

      ctrl.insertPlainText('Item A\nQuote B\nCode C');
      ctrl.setLineBlockType(0, RichBlockType.bullet);
      ctrl.setLineBlockType(1, RichBlockType.blockquote);
      ctrl.setLineBlockType(2, RichBlockType.codeBlock);

      final html = ctrl.toCleanHtml();
      expect(html, contains('<ul><li>Item A</li></ul>'));
      expect(html, contains('<blockquote>Quote B</blockquote>'));
      expect(html, contains('<pre><code>Code C</code></pre>'));

      final plain = ctrl.toPlainText();
      expect(plain, contains('• Item A'));
      expect(plain, contains('> Quote B'));
      expect(plain, contains('Code C'));
    });

    test('loadHtml strips script tags and preserves semantic formatting', () {
      final ctrl = RichMailEditorController();
      addTearDown(ctrl.dispose);

      ctrl.loadHtml(
        '<p>Hi <b>Team</b></p><script>alert(1)</script><blockquote>Note</blockquote>',
      );
      expect(ctrl.text, isNot(contains('alert')));
      expect(ctrl.toCleanHtml(), contains('<strong>Team</strong>'));
      expect(ctrl.toCleanHtml(), contains('<blockquote>Note</blockquote>'));

      ctrl.toggleHtmlPreview();
      expect(ctrl.htmlPreview, isTrue);
      ctrl.clearFormatting();
      expect(ctrl.toCleanHtml(), isNot(contains('<strong>')));
    });
  });

  group('ComposeModal', () {
    test('ComposeInitialData.reply formats subject and quoted block', () {
      const original = MessageDetail(
        id: 'msg-1',
        accountId: 'acc-1',
        threadId: 'thr-1',
        folderId: 'fld-1',
        rfcMessageId: '<id1@example.com>',
        inReplyTo: '',
        references: [],
        fromName: 'Bob',
        fromEmail: 'bob@example.com',
        to: [Address(name: 'Alice', email: 'alice@example.com')],
        cc: [Address(name: 'Carol', email: 'carol@example.com')],
        subject: 'Quarterly Plan',
        bodyText: 'Let us meet Tuesday.',
        bodyHtml: '<p>Let us meet Tuesday.</p>',
        isRead: true,
        isStarred: false,
        sentAt: '2026-12-20T10:00:00Z',
      );

      final reply = ComposeInitialData.reply(
        original: original,
        accountId: 'acc-1',
        replyAll: true,
        selfEmail: 'alice@example.com',
      );
      expect(reply.subject, 'Re: Quarterly Plan');
      expect(reply.to, ['Bob <bob@example.com>']);
      expect(reply.cc, ['Carol <carol@example.com>']);
      expect(reply.quotedHtml, contains('Let us meet Tuesday.'));
    });

    testWidgets('validates recipient required before calling sendEmail',
        (tester) async {
      final api = _MockApiClient();
      await tester.pumpWidget(
        _wrapTestApp(
          ComposeModal(
            apiClient: api,
            accounts: [_sampleAccount()],
          ),
        ),
      );
      await tester.pump();

      await tester.tap(find.text('Send'));
      await tester.pump();

      expect(find.text(AppStrings.en.recipientsRequired), findsOneWidget);
      verifyNever(() => api.sendEmail(any()));
    });

    testWidgets('sends email and shows Undo Send countdown action',
        (tester) async {
      final api = _MockApiClient();
      when(() => api.sendEmail(any())).thenAnswer(
        (_) async => const SendEmailResponse(
          ok: true,
          undoToken: 'tok-undo-1',
        ),
      );
      when(() => api.cancelUndoSend('tok-undo-1')).thenAnswer(
        (_) async => (ok: true, status: 'cancelled', draftId: 'draft-1'),
      );

      await tester.pumpWidget(
        _wrapTestApp(
          ComposeModal(
            apiClient: api,
            accounts: [_sampleAccount()],
            initial: ComposeInitialData.newEmail(
              accountId: 'acc-1',
              to: 'bob@example.com',
            ),
          ),
        ),
      );
      await tester.pump();

      await tester.tap(find.text('Send'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      verify(() => api.sendEmail(any())).called(1);
      expect(find.text(AppStrings.en.undo), findsOneWidget);

      await tester.tap(find.text(AppStrings.en.undo));
      await tester.pump();
      verify(() => api.cancelUndoSend('tok-undo-1')).called(1);
    });
  });

  group('AISidebarPanel & McpApprovalDialog', () {
    testWidgets('renders conversation, summarize quick action and streams SSE',
        (tester) async {
      final api = _MockApiClient();
      final sse = _MockSseClient();

      const conv = AIConversation(
        id: 'conv-1',
        title: 'Inbox Help',
        createdAt: '2026-12-20T09:00:00Z',
        updatedAt: '2026-12-20T09:00:00Z',
      );

      when(() => api.aiStatus()).thenAnswer(
        (_) async => const AIStatus(configured: true, chatModel: 'gpt-4.1'),
      );
      when(() => api.listConversations()).thenAnswer((_) async => [conv]);
      when(() => api.getConversation('conv-1')).thenAnswer(
        (_) async => (
          conversation: conv,
          messages: const <AIMessage>[
            AIMessage(
              id: 'm1',
              role: 'user',
              content: 'Hello AI',
              createdAt: '2026-12-20T09:00:00Z',
            ),
          ],
        ),
      );
      when(() => api.summarizeThread('thr-42'))
          .thenAnswer((_) async => '**Summary**: Budget approved.');
      when(
        () => sse.streamAIChat(
          conversationId: 'conv-1',
          content: any(named: 'content'),
          contextThreadId: any(named: 'contextThreadId'),
          cancelToken: any(named: 'cancelToken'),
        ),
      ).thenAnswer(
        (_) => Stream<AIChatStreamChunk>.fromIterable(const [
          AIChatStreamChunk(event: 'delta', data: {}, delta: 'Sure, '),
          AIChatStreamChunk(event: 'delta', data: {}, delta: 'all set!'),
          AIChatStreamChunk(event: 'done', data: {}, done: true),
        ]),
      );

      await tester.pumpWidget(
        _wrapTestApp(
          SizedBox(
            width: 360,
            height: 640,
            child: AISidebarPanel(
              activeThreadId: 'thr-42',
              apiClient: api,
              sseClient: sse,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Hello AI'), findsOneWidget);
      expect(find.text('gpt-4.1'), findsOneWidget);

      await tester.tap(find.text(AppStrings.en.aiSummarizeThread));
      await tester.pumpAndSettle();
      verify(() => api.summarizeThread('thr-42')).called(1);
      expect(find.textContaining('Budget approved'), findsOneWidget);

      await tester.enterText(find.byType(TextField), 'Draft status update');
      await tester.tap(find.text(AppStrings.en.send));
      await tester.pumpAndSettle();
      expect(find.textContaining('Sure, all set!'), findsOneWidget);
    });

    test('sanitizeMcpPayload masks secret keys recursively', () {
      final sanitized = sanitizeMcpPayload({
        'to': 'bob@example.com',
        'api_key': 'sk-secret',
        'nested': {'authorization': 'Bearer xyz', 'note': 'ok'},
      }) as Map<dynamic, dynamic>;

      expect(sanitized['to'], 'bob@example.com');
      expect(sanitized['api_key'], '***');
      expect((sanitized['nested'] as Map)['authorization'], '***');
      expect((sanitized['nested'] as Map)['note'], 'ok');
    });

    testWidgets('McpApprovalDialog lists and approves pending action',
        (tester) async {
      final api = _MockApiClient();
      const pending = MCPPendingAction(
        id: 'act-1',
        tokenId: 'tok-1',
        toolName: 'label_thread',
        payload: {'thread_id': 'thr-1', 'token': 'secret-val'},
        status: 'pending',
        expiresAt: '2026-12-28T16:00:00Z',
        createdAt: '2026-12-28T15:00:00Z',
      );
      when(() => api.listMcpPending()).thenAnswer((_) async => [pending]);
      when(() => api.approveMcpPending('act-1'))
          .thenAnswer((_) async => pending.copyWith(status: 'executed'));

      await tester.pumpWidget(
        _wrapTestApp(McpApprovalDialog(apiClient: api)),
      );
      await tester.pumpAndSettle();

      expect(find.text('label_thread'), findsOneWidget);
      expect(find.textContaining('***'), findsOneWidget);
      expect(find.textContaining('secret-val'), findsNothing);

      await tester.tap(find.text(AppStrings.en.mcpApprove));
      await tester.pumpAndSettle();
      verify(() => api.approveMcpPending('act-1')).called(1);
    });

    testWidgets('AISidebarPanel translates INSUFFICIENT_CREDITS errors',
        (tester) async {
      final api = _MockApiClient();
      final sse = _MockSseClient();
      when(() => api.aiStatus()).thenThrow(
        const BryfoApiException(
          statusCode: 402,
          code: 'INSUFFICIENT_CREDITS',
          message: 'raw backend msg',
        ),
      );
      when(() => api.listConversations()).thenAnswer((_) async => const []);

      await tester.pumpWidget(
        _wrapTestApp(
          SizedBox(
            width: 360,
            height: 600,
            child: AISidebarPanel(apiClient: api, sseClient: sse),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.textContaining('Insufficient AI credits'),
        findsOneWidget,
      );
    });
  });

  group('FeedView & DigestsView', () {
    testWidgets('FeedView renders card actions and opens full thread',
        (tester) async {
      final api = _MockApiClient();
      String? openedThread;
      const item = FeedItem(
        threadId: 'thr-feed-1',
        messageId: 'msg-feed-1',
        accountId: 'acc-1',
        accountEmail: 'alice@example.com',
        accountName: 'Alice',
        accountColor: '#2563eb',
        subject: 'Weekly Engineering Digest',
        fromName: 'Eng Newsletter',
        fromEmail: 'news@example.com',
        sentAt: '2026-12-28T08:00:00Z',
        isRead: false,
        isStarred: false,
        snippet: 'Latest updates',
        bodyHtml: '<p>Hello readers!</p>',
        bodyText: 'Hello readers!',
        listUnsubscribeUrl: 'https://example.com/unsub',
        listUnsubscribePost: true,
      );

      when(
        () => api.listFeed(
          scope: any(named: 'scope'),
          unreadOnly: any(named: 'unreadOnly'),
          limit: any(named: 'limit'),
          offset: any(named: 'offset'),
        ),
      ).thenAnswer(
        (_) async => const FeedPage(items: [item], hasMore: false),
      );
      when(
        () => api.batchUpdateThreads(
          threadIds: ['thr-feed-1'],
          action: 'mark_read',
        ),
      ).thenAnswer((_) async {});

      await tester.pumpWidget(
        _wrapTestApp(
          FeedView(
            apiClient: api,
            onOpenThread: (id) => openedThread = id,
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Weekly Engineering Digest'), findsOneWidget);
      expect(find.text('alice'), findsOneWidget);

      await tester.tap(find.text(AppStrings.en.markRead));
      await tester.pumpAndSettle();
      verify(
        () => api.batchUpdateThreads(
          threadIds: ['thr-feed-1'],
          action: 'mark_read',
        ),
      ).called(1);

      await tester.tap(find.text('Open thread'));
      expect(openedThread, 'thr-feed-1');
    });

    testWidgets('DigestsView groups highlights and archives low-priority',
        (tester) async {
      final api = _MockApiClient();
      String? openedThread;
      const digest = AIDigest(
        id: 'dig-1',
        periodLabel: 'Morning Brief',
        windowStart: '2026-12-27T18:00:00Z',
        windowEnd: '2026-12-28T08:00:00Z',
        threadCount: 2,
        summaryMarkdown: 'Two important updates today.',
        highlights: [
          AIDigestHighlight(
            threadId: 'thr-act',
            subject: 'Contract Signature Needed',
            fromName: 'Legal',
            fromEmail: 'legal@example.com',
            category: 'primary',
            actionNeeded: true,
            oneLiner: 'Please sign by Friday.',
          ),
          AIDigestHighlight(
            threadId: 'thr-upd',
            subject: 'Shipping Confirmation',
            fromName: 'Store',
            fromEmail: 'store@example.com',
            category: 'updates',
            actionNeeded: false,
            oneLiner: 'Your package shipped.',
          ),
        ],
        createdAt: '2026-12-28T08:00:00Z',
      );

      when(() => api.listDigests(limit: any(named: 'limit'))).thenAnswer(
        (_) async => (digests: const [digest], digestEnabled: true),
      );
      when(() => api.archiveDigestLowPriority('dig-1'))
          .thenAnswer((_) async => 1);

      await tester.pumpWidget(
        _wrapTestApp(
          DigestsView(
            apiClient: api,
            onOpenThread: (id) => openedThread = id,
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Morning Brief'), findsOneWidget);
      expect(find.text('Needs Action'), findsOneWidget);
      expect(find.text('Updates & Reads'), findsOneWidget);

      await tester.tap(find.text('Contract Signature Needed'));
      expect(openedThread, 'thr-act');

      await tester.tap(find.text('Archive Low-Priority Reads'));
      await tester.pumpAndSettle();
      verify(() => api.archiveDigestLowPriority('dig-1')).called(1);
    });
  });

  group('ScreenerView & SubscriptionsDialog', () {
    testWidgets('ScreenerView shows 4 decision buttons and deletes rules',
        (tester) async {
      final api = _MockApiClient();
      const summary = ScreenerSummary(
        enabled: true,
        pending: [
          ScreenerSender(
            senderEmail: 'new@vendor.example',
            senderName: 'New Vendor',
            threadCount: 2,
            latestSubject: 'Quick Intro',
            latestSnippet: 'Would love to connect',
            latestAt: '2026-12-28T07:00:00Z',
            latestThreadId: 'thr-new',
          ),
        ],
        rules: [
          ScreenerRule(
            id: 'rule-1',
            senderMatch: '@trusted.example',
            decision: 'allow',
            displayName: 'Trusted',
            sampleSubj: 'Welcome',
            updatedAt: '2026-12-27T00:00:00Z',
          ),
        ],
      );

      when(() => api.getScreener()).thenAnswer((_) async => summary);
      when(() => api.updateScreenerSettings(enabled: false))
          .thenAnswer((_) async => false);
      when(
        () => api.decideScreenerSender(
          senderMatch: '@vendor.example',
          decision: 'allow',
        ),
      ).thenAnswer((_) async => 2);
      when(() => api.deleteScreenerSender('rule-1')).thenAnswer((_) async {});

      await tester.pumpWidget(
        _wrapTestApp(ScreenerView(apiClient: api)),
      );
      await tester.pumpAndSettle();

      expect(find.text('Approve Address'), findsOneWidget);
      expect(find.text('Approve @vendor.example'), findsOneWidget);
      expect(find.text('Block Address'), findsOneWidget);
      expect(find.text('Block @vendor.example'), findsOneWidget);

      await tester.tap(find.text('Approve @vendor.example'));
      await tester.pumpAndSettle();
      verify(
        () => api.decideScreenerSender(
          senderMatch: '@vendor.example',
          decision: 'allow',
        ),
      ).called(1);

      await tester.tap(find.text('Decided Rules (1)'));
      await tester.pumpAndSettle();
      expect(find.text('@trusted.example'), findsOneWidget);

      await tester.tap(find.byIcon(Icons.delete_outline_rounded));
      await tester.pumpAndSettle();
      verify(() => api.deleteScreenerSender('rule-1')).called(1);
    });

    testWidgets('SubscriptionsDialog enforces 20-sender bulk cap',
        (tester) async {
      final api = _MockApiClient();
      final senders = List.generate(
        22,
        (i) => SubscriptionSender(
          senderEmail: 'list$i@example.com',
          senderName: 'List $i',
          totalMessages: 50 - i,
          unreadMessages: 25,
          readRatePct: 50,
          latestSentAt: '2026-12-28T00:00:00Z',
          latestThreadId: 'thr-$i',
          supportsOneClick: i.isEven,
          unsubscribeUrl: 'https://example.com/u/$i',
          alreadyUnsubscribed: false,
        ),
      );
      when(() => api.listSubscriptions()).thenAnswer((_) async => senders);
      when(
        () => api.bulkUnsubscribe(
          senderEmails: any(named: 'senderEmails'),
          archiveExisting: any(named: 'archiveExisting'),
        ),
      ).thenAnswer(
        (_) async => const BulkUnsubscribeResult(
          unsubscribedCount: 20,
          archivedThreads: 40,
        ),
      );

      await tester.pumpWidget(
        _wrapTestApp(
          SizedBox(
            width: 640,
            height: 700,
            child: SubscriptionsDialog(apiClient: api),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Scroll through and select the first 20 senders; confirm 21st is blocked.
      for (var i = 0; i < 20; i++) {
        await tester.scrollUntilVisible(
          find.text('List $i'),
          120,
          scrollable: find.byType(Scrollable).first,
        );
        await tester.pumpAndSettle();
        final row = find.ancestor(
          of: find.text('List $i'),
          matching: find.byType(BryfoSurfaceCard),
        );
        final checkbox = find.descendant(
          of: row,
          matching: find.byType(Checkbox),
        );
        await tester.tap(checkbox);
        await tester.pump();
      }

      expect(find.text('20 / 20'), findsOneWidget);
      expect(find.text('Bulk Unsubscribe (20)'), findsOneWidget);

      await tester.scrollUntilVisible(
        find.text('List 20'),
        120,
        scrollable: find.byType(Scrollable).first,
      );
      await tester.pumpAndSettle();
      final row20 = find.ancestor(
        of: find.text('List 20'),
        matching: find.byType(BryfoSurfaceCard),
      );
      final checkbox20 = tester.widget<Checkbox>(
        find.descendant(of: row20, matching: find.byType(Checkbox)),
      );
      expect(checkbox20.onChanged, isNull);

      await tester.tap(find.text('Bulk Unsubscribe (20)'));
      await tester.pumpAndSettle();
      verify(
        () => api.bulkUnsubscribe(
          senderEmails: any(
            named: 'senderEmails',
            that: hasLength(20),
          ),
          archiveExisting: true,
        ),
      ).called(1);
      expect(find.textContaining('20 unsubscribed'), findsOneWidget);
    });
  });
}
