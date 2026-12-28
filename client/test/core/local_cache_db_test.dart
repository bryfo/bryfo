import 'package:bryfo_client/core/cache/local_cache_db.dart';
import 'package:bryfo_client/core/models/models.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  late LocalCacheDb db;

  setUp(() {
    db = LocalCacheDb.inMemory();
  });

  tearDown(() {
    db.close();
  });

  ThreadSummary makeThread(String id, String lastAt, {String subject = 'Hi'}) {
    return ThreadSummary(
      id: id,
      accountId: 'acc-1',
      accountEmail: 'alice@example.com',
      accountName: 'Alice',
      accountColor: '#2563eb',
      subject: subject,
      snippet: 'Preview for $id',
      participants: const [Address(name: 'Bob', email: 'bob@example.com')],
      primarySender: 'Bob',
      messageCount: 1,
      unreadCount: 1,
      isStarred: false,
      hasAttachments: false,
      primaryRole: 'inbox',
      lastMessageAt: lastAt,
    );
  }

  test('upserts and queries threads ordered by last_message_at DESC', () {
    db.upsertThreads(
      'ws-1',
      scope: 'all',
      folder: 'inbox',
      threads: [
        makeThread('t-1', '2026-12-28T08:00:00Z'),
        makeThread('t-2', '2026-12-28T10:00:00Z'),
      ],
    );

    final list = db.getThreads('ws-1', scope: 'all', folder: 'inbox');
    expect(list.map((e) => e.id).toList(), ['t-2', 't-1']);

    // Replace folder removes stale threads
    db.upsertThreads(
      'ws-1',
      scope: 'all',
      folder: 'inbox',
      threads: [makeThread('t-3', '2026-12-28T12:00:00Z')],
      replaceFolder: true,
    );
    final replaced = db.getThreads('ws-1', scope: 'all', folder: 'inbox');
    expect(replaced.map((e) => e.id).toList(), ['t-3']);
  });

  test('isolates workspaces across all tables and clearWorkspace', () {
    db.upsertThreads(
      'ws-1',
      scope: 'all',
      folder: 'inbox',
      threads: [makeThread('t-1', '2026-12-28T08:00:00Z')],
    );
    db.upsertThreads(
      'ws-2',
      scope: 'all',
      folder: 'inbox',
      threads: [makeThread('t-2', '2026-12-28T09:00:00Z')],
    );
    db.upsertFolders('ws-1', const [
      CustomFolder(
        id: 'f-1',
        accountId: 'acc-1',
        remotePath: 'INBOX',
        displayName: 'Inbox',
        role: 'inbox',
        unreadCount: 3,
        totalCount: 10,
      ),
    ]);
    db.upsertLabels('ws-1', const [
      Label(id: 'l-1', name: 'Work', colorHex: '#3b82f6'),
    ]);
    db.upsertAccounts('ws-1', const [
      MailAccount(
        id: 'acc-1',
        userId: 'u-1',
        email: 'alice@example.com',
        displayName: 'Alice',
        providerPreset: 'custom',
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
        createdAt: '2026-12-28T00:00:00Z',
      ),
    ]);
    db.upsertUnread(
      'ws-1',
      'all',
      const UnreadSummary(totalInbox: 3, byAccount: {'acc-1': 3}),
    );
    db.upsertOfflineDraft(
      'ws-1',
      const Draft(
        id: 'd-1',
        accountId: 'acc-1',
        threadId: '',
        subject: 'Offline',
        bodyHtml: '<p>Saved offline</p>',
        bodyText: 'Saved offline',
        updatedAt: '2026-12-28T10:00:00Z',
      ),
    );

    expect(db.getFolders('ws-1').single.displayName, 'Inbox');
    expect(db.getFolders('ws-2'), isEmpty);
    expect(db.getLabels('ws-1').single.name, 'Work');
    expect(db.getAccounts('ws-1').single.email, 'alice@example.com');
    expect(db.getUnread('ws-1', 'all')?.totalInbox, 3);
    expect(db.getUnread('ws-2', 'all'), isNull);
    expect(db.getOfflineDrafts('ws-1').single.subject, 'Offline');

    db.clearWorkspace('ws-1');
    expect(db.getThreads('ws-1', scope: 'all', folder: 'inbox'), isEmpty);
    expect(db.getFolders('ws-1'), isEmpty);
    expect(db.getLabels('ws-1'), isEmpty);
    expect(db.getAccounts('ws-1'), isEmpty);
    expect(db.getUnread('ws-1', 'all'), isNull);
    expect(db.getOfflineDrafts('ws-1'), isEmpty);

    // ws-2 must remain untouched.
    expect(db.getThreads('ws-2', scope: 'all', folder: 'inbox').single.id, 't-2');
  });
}
