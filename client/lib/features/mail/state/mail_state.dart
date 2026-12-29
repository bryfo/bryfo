import 'package:flutter/foundation.dart';

import '../../../core/models/models.dart';

/// All built-in and dynamic navigation destinations inside the mail workspace.
enum MailNavTargetKind {
  inbox,
  starred,
  drafts,
  scheduled,
  snoozed,
  awaiting,
  screener,
  feed,
  digests,
  sent,
  archive,
  spam,
  trash,
  customFolder,
  label,
}

/// Immutable navigation target for the mail workspace sidebar and thread list.
@immutable
class MailNavTarget {
  const MailNavTarget._(
    this.kind, {
    this.folderId,
    this.labelId,
  });

  const MailNavTarget.inbox() : this._(MailNavTargetKind.inbox);
  const MailNavTarget.starred() : this._(MailNavTargetKind.starred);
  const MailNavTarget.drafts() : this._(MailNavTargetKind.drafts);
  const MailNavTarget.scheduled() : this._(MailNavTargetKind.scheduled);
  const MailNavTarget.snoozed() : this._(MailNavTargetKind.snoozed);
  const MailNavTarget.awaiting() : this._(MailNavTargetKind.awaiting);
  const MailNavTarget.screener() : this._(MailNavTargetKind.screener);
  const MailNavTarget.feed() : this._(MailNavTargetKind.feed);
  const MailNavTarget.digests() : this._(MailNavTargetKind.digests);
  const MailNavTarget.sent() : this._(MailNavTargetKind.sent);
  const MailNavTarget.archive() : this._(MailNavTargetKind.archive);
  const MailNavTarget.spam() : this._(MailNavTargetKind.spam);
  const MailNavTarget.trash() : this._(MailNavTargetKind.trash);

  const MailNavTarget.customFolder(String folderId)
      : this._(MailNavTargetKind.customFolder, folderId: folderId);

  const MailNavTarget.label(String labelId)
      : this._(MailNavTargetKind.label, labelId: labelId);

  final MailNavTargetKind kind;
  final String? folderId;
  final String? labelId;

  /// Wire value passed to `GET /api/v1/threads?folder=...`.
  String get apiFolderRole => switch (kind) {
        MailNavTargetKind.inbox => 'inbox',
        MailNavTargetKind.starred => 'starred',
        MailNavTargetKind.drafts => 'drafts',
        MailNavTargetKind.scheduled => 'scheduled',
        MailNavTargetKind.snoozed => 'snoozed',
        MailNavTargetKind.awaiting => 'awaiting',
        MailNavTargetKind.screener => 'screener',
        MailNavTargetKind.feed => 'feed',
        MailNavTargetKind.digests => 'digests',
        MailNavTargetKind.sent => 'sent',
        MailNavTargetKind.archive => 'archive',
        MailNavTargetKind.spam => 'spam',
        MailNavTargetKind.trash => 'trash',
        MailNavTargetKind.customFolder => 'custom',
        MailNavTargetKind.label => 'all',
      };

  /// Stable cache partition key for [LocalCacheDb].
  String get cacheKey => switch (kind) {
        MailNavTargetKind.customFolder => 'folder:${folderId ?? ''}',
        MailNavTargetKind.label => 'label:${labelId ?? ''}',
        _ => apiFolderRole,
      };

  bool get isInbox => kind == MailNavTargetKind.inbox;
  bool get isArchive => kind == MailNavTargetKind.archive;
  bool get isSpam => kind == MailNavTargetKind.spam;
  bool get isTrash => kind == MailNavTargetKind.trash;
  bool get isDrafts => kind == MailNavTargetKind.drafts;
  bool get isScheduled => kind == MailNavTargetKind.scheduled;
  bool get isScreener => kind == MailNavTargetKind.screener;
  bool get isFeed => kind == MailNavTargetKind.feed;
  bool get isDigests => kind == MailNavTargetKind.digests;

  /// True for views rendered by dedicated feature widgets rather than the
  /// standard thread list / reading pane.
  bool get isSpecialView => isScreener || isFeed || isDigests;

  /// Strictly disables inline OTP copy pills in Spam and Trash (`DESIGN.md`).
  bool get allowsOtpPill => !isSpam && !isTrash;

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is MailNavTarget &&
          kind == other.kind &&
          folderId == other.folderId &&
          labelId == other.labelId;

  @override
  int get hashCode => Object.hash(kind, folderId, labelId);

  @override
  String toString() => switch (kind) {
        MailNavTargetKind.customFolder => 'MailNavTarget.customFolder($folderId)',
        MailNavTargetKind.label => 'MailNavTarget.label($labelId)',
        _ => 'MailNavTarget.${kind.name}',
      };
}

/// Supported AI classification tabs on Inbox.
abstract final class MailAiCategories {
  static const String all = 'all';
  static const String primary = 'primary';
  static const String updates = 'updates';
  static const String newsletters = 'newsletters';
  static const String promotions = 'promotions';
  static const String social = 'social';

  static const List<String> ordered = <String>[
    all,
    primary,
    updates,
    newsletters,
    promotions,
    social,
  ];
}

/// Client-side quick filter toggles shown when search is focused/active.
@immutable
class MailQuickFilters {
  const MailQuickFilters({
    this.unreadOnly = false,
    this.hasAttachment = false,
    this.starredOnly = false,
  });

  final bool unreadOnly;
  final bool hasAttachment;
  final bool starredOnly;

  bool get hasAny => unreadOnly || hasAttachment || starredOnly;

  MailQuickFilters copyWith({
    bool? unreadOnly,
    bool? hasAttachment,
    bool? starredOnly,
  }) =>
      MailQuickFilters(
        unreadOnly: unreadOnly ?? this.unreadOnly,
        hasAttachment: hasAttachment ?? this.hasAttachment,
        starredOnly: starredOnly ?? this.starredOnly,
      );

  bool matches(ThreadSummary thread) {
    if (unreadOnly && !thread.isUnread) return false;
    if (hasAttachment && !thread.hasAttachments) return false;
    if (starredOnly && !thread.isStarred) return false;
    return true;
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is MailQuickFilters &&
          unreadOnly == other.unreadOnly &&
          hasAttachment == other.hasAttachment &&
          starredOnly == other.starredOnly;

  @override
  int get hashCode => Object.hash(unreadOnly, hasAttachment, starredOnly);
}

/// Full reactive state for the Bryfo mail workspace.
@immutable
class MailWorkspaceState {
  const MailWorkspaceState({
    this.activeTarget = const MailNavTarget.inbox(),
    this.aiCategory = MailAiCategories.all,
    this.accountFilter,
    this.searchQuery = '',
    this.semanticSearch = false,
    this.quickFilters = const MailQuickFilters(),
    this.threads = const <ThreadSummary>[],
    this.hasMore = false,
    this.loading = false,
    this.loadingMore = false,
    this.refreshing = false,
    this.error,
    this.selectedThreadId,
    this.multiSelectedIds = const <String>{},
    this.activeThread,
    this.loadingThread = false,
    this.threadError,
    this.threadNotes = const <Note>[],
    this.loadingNotes = false,
    this.accounts = const <MailAccount>[],
    this.folders = const <CustomFolder>[],
    this.labels = const <Label>[],
    this.unreadSummary,
    this.trustedSenders = const <String>{},
    this.semanticHits = const <HybridSearchHit>[],
    this.scheduledMessages = const <ScheduledMessage>[],
    this.drafts = const <Draft>[],
    this.mcpPendingCount = 0,
    this.digestReadySignal = 0,
  });

  final MailNavTarget activeTarget;
  final String aiCategory;
  final String? accountFilter; // null = all accounts
  final String searchQuery;
  final bool semanticSearch;
  final MailQuickFilters quickFilters;

  final List<ThreadSummary> threads;
  final bool hasMore;
  final bool loading;
  final bool loadingMore;
  final bool refreshing;
  final String? error;

  final String? selectedThreadId;
  final Set<String> multiSelectedIds;

  final ThreadDetail? activeThread;
  final bool loadingThread;
  final String? threadError;

  final List<Note> threadNotes;
  final bool loadingNotes;

  final List<MailAccount> accounts;
  final List<CustomFolder> folders;
  final List<Label> labels;
  final UnreadSummary? unreadSummary;
  final Set<String> trustedSenders;

  final List<HybridSearchHit> semanticHits;
  final List<ScheduledMessage> scheduledMessages;
  final List<Draft> drafts;
  final int mcpPendingCount;
  final int digestReadySignal;

  /// Current API scope string (`'all'` or specific account ID).
  String get apiScope =>
      (accountFilter == null || accountFilter!.isEmpty) ? 'all' : accountFilter!;

  /// Threads after applying active client-side quick filters.
  List<ThreadSummary> get visibleThreads {
    if (!quickFilters.hasAny) return threads;
    return threads.where(quickFilters.matches).toList(growable: false);
  }

  bool get isMultiSelecting => multiSelectedIds.isNotEmpty;

  MailAccount? accountById(String accountId) {
    for (final a in accounts) {
      if (a.id == accountId) return a;
    }
    return null;
  }

  CustomFolder? folderById(String folderId) {
    for (final f in folders) {
      if (f.id == folderId) return f;
    }
    return null;
  }

  Label? labelById(String labelId) {
    for (final l in labels) {
      if (l.id == labelId) return l;
    }
    return null;
  }

  /// Checks exact sender email or `@domain` wildcard pattern membership.
  bool isSenderTrusted(String email) {
    final normalized = email.trim().toLowerCase();
    if (normalized.isEmpty) return false;
    if (trustedSenders.contains(normalized)) return true;
    final at = normalized.lastIndexOf('@');
    if (at >= 0) {
      final domain = normalized.substring(at + 1);
      if (trustedSenders.contains(domain) ||
          trustedSenders.contains('@$domain')) {
        return true;
      }
    }
    return false;
  }

  MailWorkspaceState copyWith({
    MailNavTarget? activeTarget,
    String? aiCategory,
    String? accountFilter,
    bool clearAccountFilter = false,
    String? searchQuery,
    bool? semanticSearch,
    MailQuickFilters? quickFilters,
    List<ThreadSummary>? threads,
    bool? hasMore,
    bool? loading,
    bool? loadingMore,
    bool? refreshing,
    String? error,
    bool clearError = false,
    String? selectedThreadId,
    bool clearSelectedThreadId = false,
    Set<String>? multiSelectedIds,
    ThreadDetail? activeThread,
    bool clearActiveThread = false,
    bool? loadingThread,
    String? threadError,
    bool clearThreadError = false,
    List<Note>? threadNotes,
    bool? loadingNotes,
    List<MailAccount>? accounts,
    List<CustomFolder>? folders,
    List<Label>? labels,
    UnreadSummary? unreadSummary,
    Set<String>? trustedSenders,
    List<HybridSearchHit>? semanticHits,
    List<ScheduledMessage>? scheduledMessages,
    List<Draft>? drafts,
    int? mcpPendingCount,
    int? digestReadySignal,
  }) =>
      MailWorkspaceState(
        activeTarget: activeTarget ?? this.activeTarget,
        aiCategory: aiCategory ?? this.aiCategory,
        accountFilter: clearAccountFilter
            ? null
            : (accountFilter ?? this.accountFilter),
        searchQuery: searchQuery ?? this.searchQuery,
        semanticSearch: semanticSearch ?? this.semanticSearch,
        quickFilters: quickFilters ?? this.quickFilters,
        threads: threads ?? this.threads,
        hasMore: hasMore ?? this.hasMore,
        loading: loading ?? this.loading,
        loadingMore: loadingMore ?? this.loadingMore,
        refreshing: refreshing ?? this.refreshing,
        error: clearError ? null : (error ?? this.error),
        selectedThreadId: clearSelectedThreadId
            ? null
            : (selectedThreadId ?? this.selectedThreadId),
        multiSelectedIds: multiSelectedIds ?? this.multiSelectedIds,
        activeThread:
            clearActiveThread ? null : (activeThread ?? this.activeThread),
        loadingThread: loadingThread ?? this.loadingThread,
        threadError:
            clearThreadError ? null : (threadError ?? this.threadError),
        threadNotes: threadNotes ?? this.threadNotes,
        loadingNotes: loadingNotes ?? this.loadingNotes,
        accounts: accounts ?? this.accounts,
        folders: folders ?? this.folders,
        labels: labels ?? this.labels,
        unreadSummary: unreadSummary ?? this.unreadSummary,
        trustedSenders: trustedSenders ?? this.trustedSenders,
        semanticHits: semanticHits ?? this.semanticHits,
        scheduledMessages: scheduledMessages ?? this.scheduledMessages,
        drafts: drafts ?? this.drafts,
        mcpPendingCount: mcpPendingCount ?? this.mcpPendingCount,
        digestReadySignal: digestReadySignal ?? this.digestReadySignal,
      );
}
