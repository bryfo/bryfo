import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/cache/local_cache_db.dart';
import '../../../core/models/models.dart';
import '../../../core/network/bryfo_api_client.dart';
import '../../../core/network/bryfo_sse_client.dart';
import '../../../core/providers/core_providers.dart';
import 'mail_state.dart';

/// Page size used when querying `GET /api/v1/threads`.
const int kMailThreadPageSize = 50;

/// Riverpod v3 controller managing the entire mail workspace state:
/// - 0ms cache-first startup from [LocalCacheDb]
/// - Parallel live hydration from [BryfoApiClient]
/// - Real-time SSE updates via [BryfoSseClient] without scroll resets
/// - Optimistic mutations with undo callbacks
class MailController extends Notifier<MailWorkspaceState> {
  StreamSubscription<SSEEvent>? _sseSub;
  Timer? _searchDebounce;
  bool _initialized = false;
  int _listRequestSeq = 0;
  int _threadRequestSeq = 0;

  @override
  MailWorkspaceState build() {
    final sse = ref.watch(sseClientProvider);
    ref.onDispose(() {
      _sseSub?.cancel();
      _sseSub = null;
      _searchDebounce?.cancel();
      _searchDebounce = null;
    });

    if (sse != null) {
      _attachSse(sse);
    }

    // Reload whenever active workspace changes.
    ref.watch(activeWorkspaceProvider);

    return const MailWorkspaceState();
  }

  BryfoApiClient? get _api => ref.read(apiClientProvider);
  LocalCacheDb? get _cache {
    try {
      return ref.read(localCacheDbProvider);
    } catch (_) {
      return null;
    }
  }

  String? get _workspaceId => ref.read(activeWorkspaceProvider)?.id;

  void _attachSse(BryfoSseClient sse) {
    _sseSub?.cancel();
    _sseSub = sse.events.listen(_handleSseEvent);
    sse.connect();
  }

  void _handleSseEvent(SSEEvent event) {
    switch (event.event) {
      case 'mail.new':
      case 'mail.otp':
        unawaited(_silentRefreshListAndUnread());
      case 'thread.updated':
        unawaited(_silentRefreshListAndUnread());
        final selected = state.selectedThreadId;
        if (selected != null && _eventMatchesThread(event.data, selected)) {
          unawaited(_refreshActiveThreadSilent(selected));
        }
      case 'ai.classified':
        unawaited(_silentRefreshThreadsOnly());
      case 'account.sync_status':
        _applySyncStatusEvent(event.data);
      case 'ai.digest_ready':
        state = state.copyWith(digestReadySignal: state.digestReadySignal + 1);
      case 'mcp.pending_action':
        unawaited(_refreshMcpPendingCount());
      default:
        break;
    }
  }

  bool _eventMatchesThread(String raw, String threadId) {
    try {
      final decoded = jsonDecode(raw);
      if (decoded is Map) {
        final id = decoded['thread_id'] ?? decoded['id'];
        return id?.toString() == threadId;
      }
    } catch (_) {}
    return false;
  }

  void _applySyncStatusEvent(String raw) {
    try {
      final decoded = jsonDecode(raw);
      if (decoded is Map) {
        final accountId = decoded['account_id']?.toString();
        final status = decoded['sync_status']?.toString() ??
            decoded['status']?.toString();
        if (accountId != null && status != null) {
          final lastError = decoded['last_error']?.toString();
          final lastSyncAt = decoded['last_sync_at']?.toString();
          final nextAccounts = state.accounts.map((a) {
            if (a.id != accountId) return a;
            return a.copyWith(
              syncStatus: status,
              lastError: lastError ?? a.lastError,
              lastSyncAt: lastSyncAt ?? a.lastSyncAt,
            );
          }).toList(growable: false);
          state = state.copyWith(accounts: nextAccounts);
          return;
        }
      }
    } catch (_) {}
    unawaited(_refreshAccountsOnly());
  }

  // =========================================================================
  // 0ms Cache-First Startup & Refresh
  // =========================================================================

  /// Hydrates cached data immediately (0ms first frame), then fetches live
  /// data in parallel and updates the SQLite UI cache.
  Future<void> loadInitial({bool force = false}) async {
    if (_initialized && !force) return;
    _initialized = true;

    _hydrateFromCache(state.activeTarget, state.apiScope);
    await refreshAll(showLoading: state.threads.isEmpty);
  }

  void _hydrateFromCache(MailNavTarget target, String scope) {
    final cache = _cache;
    final wsId = _workspaceId;
    if (cache == null || wsId == null) return;

    final cachedAccounts = cache.getAccounts(wsId);
    final cachedFolders = cache.getFolders(wsId);
    final cachedLabels = cache.getLabels(wsId);
    final cachedUnread = cache.getUnread(wsId, scope);
    final cachedThreads = target.isSpecialView
        ? const <ThreadSummary>[]
        : cache.getThreads(
            wsId,
            scope: scope,
            folder: target.cacheKey,
            limit: kMailThreadPageSize,
          );

    state = state.copyWith(
      accounts: cachedAccounts.isNotEmpty ? cachedAccounts : state.accounts,
      folders: cachedFolders.isNotEmpty ? cachedFolders : state.folders,
      labels: cachedLabels.isNotEmpty ? cachedLabels : state.labels,
      unreadSummary: cachedUnread ?? state.unreadSummary,
      threads: cachedThreads.isNotEmpty ? cachedThreads : state.threads,
      clearError: true,
    );
  }

  /// Refreshes accounts, folders, labels, unread summary, trusted senders,
  /// pending MCP actions, and active thread list in parallel.
  Future<void> refreshAll({bool showLoading = false}) async {
    final api = _api;
    if (api == null) return;
    final wsId = _workspaceId;
    final cache = _cache;
    final target = state.activeTarget;
    final scope = state.apiScope;

    if (showLoading) {
      state = state.copyWith(loading: true, clearError: true);
    } else {
      state = state.copyWith(refreshing: true, clearError: true);
    }

    final seq = ++_listRequestSeq;
    try {
      final results = await Future.wait<dynamic>([
        api.listAccounts(),
        api.listFolders(),
        api.listLabels(),
        api.unreadSummary(scope: scope == 'all' ? null : scope),
        api.listTrustedSenders().catchError((_) => const <TrustedSender>[]),
        api.listMcpPending().catchError((_) => const <MCPPendingAction>[]),
        if (!target.isSpecialView)
          _fetchThreads(api, target: target, scope: scope, offset: 0)
        else
          Future<List<ThreadSummary>>.value(const []),
        if (target.isScheduled)
          api.listScheduledMessages().catchError((_) => const <ScheduledMessage>[])
        else
          Future<List<ScheduledMessage>>.value(state.scheduledMessages),
        if (target.isDrafts)
          api.listDrafts().catchError((_) => const <Draft>[])
        else
          Future<List<Draft>>.value(state.drafts),
      ]);

      final accounts = results[0] as List<MailAccount>;
      final folders = results[1] as List<CustomFolder>;
      final labels = results[2] as List<Label>;
      final unread = results[3] as UnreadSummary;
      final trusted = (results[4] as List<TrustedSender>)
          .map((e) => e.senderPattern.trim().toLowerCase())
          .where((e) => e.isNotEmpty)
          .toSet();
      final pendingMcp = results[5] as List<MCPPendingAction>;
      final threads = results[6] as List<ThreadSummary>;
      final scheduled = results[7] as List<ScheduledMessage>;
      final drafts = results[8] as List<Draft>;

      if (wsId != null && cache != null) {
        cache.upsertAccounts(wsId, accounts);
        cache.upsertFolders(wsId, folders);
        cache.upsertLabels(wsId, labels);
        cache.upsertUnread(wsId, scope, unread);
        if (!target.isSpecialView && state.searchQuery.trim().isEmpty) {
          cache.upsertThreads(
            wsId,
            scope: scope,
            folder: target.cacheKey,
            threads: threads,
            replaceFolder: true,
          );
        }
      }

      if (seq != _listRequestSeq) return;

      state = state.copyWith(
        accounts: accounts,
        folders: folders,
        labels: labels,
        unreadSummary: unread,
        trustedSenders: trusted,
        mcpPendingCount:
            pendingMcp.where((a) => a.status == 'pending').length,
        threads: target.isSpecialView ? state.threads : threads,
        hasMore: !target.isSpecialView && threads.length >= kMailThreadPageSize,
        scheduledMessages: scheduled,
        drafts: drafts,
        loading: false,
        refreshing: false,
        clearError: true,
      );
    } catch (err) {
      if (seq != _listRequestSeq) return;
      state = state.copyWith(
        loading: false,
        refreshing: false,
        error: err.toString(),
      );
    }
  }

  Future<void> refresh() => refreshAll(showLoading: false);

  Future<List<ThreadSummary>> _fetchThreads(
    BryfoApiClient api, {
    required MailNavTarget target,
    required String scope,
    required int offset,
  }) {
    final query = state.searchQuery.trim();
    return api.listThreads(
      scope: scope,
      folder: target.apiFolderRole,
      folderId: target.folderId,
      labelId: target.labelId,
      category: target.isInbox && state.aiCategory != MailAiCategories.all
          ? state.aiCategory
          : null,
      query: query.isNotEmpty ? query : null,
      limit: kMailThreadPageSize,
      offset: offset,
    );
  }

  Future<void> _silentRefreshListAndUnread() async {
    final api = _api;
    if (api == null) return;
    final target = state.activeTarget;
    final scope = state.apiScope;
    try {
      final unreadFuture = api.unreadSummary(
        scope: scope == 'all' ? null : scope,
      );
      if (target.isSpecialView) {
        final unread = await unreadFuture;
        state = state.copyWith(unreadSummary: unread);
        final wsId = _workspaceId;
        if (wsId != null) _cache?.upsertUnread(wsId, scope, unread);
        return;
      }
      final seq = ++_listRequestSeq;
      final res = await Future.wait<dynamic>([
        _fetchThreads(api, target: target, scope: scope, offset: 0),
        unreadFuture,
      ]);
      if (seq != _listRequestSeq) return;
      final threads = res[0] as List<ThreadSummary>;
      final unread = res[1] as UnreadSummary;
      state = state.copyWith(
        threads: threads,
        hasMore: threads.length >= kMailThreadPageSize,
        unreadSummary: unread,
      );
      final wsId = _workspaceId;
      final cache = _cache;
      if (wsId != null && cache != null) {
        cache.upsertUnread(wsId, scope, unread);
        if (state.searchQuery.trim().isEmpty) {
          cache.upsertThreads(
            wsId,
            scope: scope,
            folder: target.cacheKey,
            threads: threads,
            replaceFolder: true,
          );
        }
      }
    } catch (_) {
      // Silent SSE refresh never disrupts user reading state.
    }
  }

  Future<void> _silentRefreshThreadsOnly() async {
    final api = _api;
    if (api == null || state.activeTarget.isSpecialView) return;
    final target = state.activeTarget;
    final scope = state.apiScope;
    final seq = ++_listRequestSeq;
    try {
      final threads =
          await _fetchThreads(api, target: target, scope: scope, offset: 0);
      if (seq != _listRequestSeq) return;
      state = state.copyWith(
        threads: threads,
        hasMore: threads.length >= kMailThreadPageSize,
      );
    } catch (_) {}
  }

  Future<void> _refreshAccountsOnly() async {
    final api = _api;
    if (api == null) return;
    try {
      final accounts = await api.listAccounts();
      state = state.copyWith(accounts: accounts);
      final wsId = _workspaceId;
      if (wsId != null) _cache?.upsertAccounts(wsId, accounts);
    } catch (_) {}
  }

  Future<void> _refreshMcpPendingCount() async {
    final api = _api;
    if (api == null) return;
    try {
      final pending = await api.listMcpPending();
      state = state.copyWith(
        mcpPendingCount: pending.where((a) => a.status == 'pending').length,
      );
    } catch (_) {}
  }

  Future<void> _refreshUnreadOnly() async {
    final api = _api;
    if (api == null) return;
    final scope = state.apiScope;
    try {
      final unread =
          await api.unreadSummary(scope: scope == 'all' ? null : scope);
      state = state.copyWith(unreadSummary: unread);
      final wsId = _workspaceId;
      if (wsId != null) _cache?.upsertUnread(wsId, scope, unread);
    } catch (_) {}
  }

  Future<void> loadMore() async {
    final api = _api;
    if (api == null ||
        state.loading ||
        state.loadingMore ||
        !state.hasMore ||
        state.activeTarget.isSpecialView) {
      return;
    }

    state = state.copyWith(loadingMore: true);
    final seq = _listRequestSeq;
    try {
      final next = await _fetchThreads(
        api,
        target: state.activeTarget,
        scope: state.apiScope,
        offset: state.threads.length,
      );
      if (seq != _listRequestSeq) return;

      final existingIds = state.threads.map((t) => t.id).toSet();
      final merged = <ThreadSummary>[
        ...state.threads,
        ...next.where((t) => existingIds.add(t.id)),
      ];
      state = state.copyWith(
        threads: merged,
        hasMore: next.length >= kMailThreadPageSize,
        loadingMore: false,
      );
    } catch (_) {
      if (seq == _listRequestSeq) {
        state = state.copyWith(loadingMore: false);
      }
    }
  }

  // =========================================================================
  // Navigation, Filters & Search
  // =========================================================================

  Future<void> selectTarget(MailNavTarget target) async {
    if (state.activeTarget == target) {
      unawaited(_silentRefreshListAndUnread());
      return;
    }

    final cache = _cache;
    final wsId = _workspaceId;
    final cached = (!target.isSpecialView && cache != null && wsId != null)
        ? cache.getThreads(
            wsId,
            scope: state.apiScope,
            folder: target.cacheKey,
            limit: kMailThreadPageSize,
          )
        : const <ThreadSummary>[];

    state = state.copyWith(
      activeTarget: target,
      aiCategory: target.isInbox ? state.aiCategory : MailAiCategories.all,
      threads: cached,
      hasMore: cached.length >= kMailThreadPageSize,
      loading: !target.isSpecialView && cached.isEmpty,
      multiSelectedIds: const <String>{},
      clearSelectedThreadId: target.isSpecialView,
      clearActiveThread: target.isSpecialView,
      clearError: true,
    );

    if (!target.isSpecialView) {
      await _reloadThreads(showLoading: cached.isEmpty);
    }
    if (target.isScheduled) {
      await _loadScheduled();
    } else if (target.isDrafts) {
      await _loadDrafts();
    }
  }

  Future<void> selectCategory(String category) async {
    if (state.aiCategory == category) return;
    state = state.copyWith(
      aiCategory: category,
      multiSelectedIds: const <String>{},
    );
    await _reloadThreads(showLoading: true);
  }

  Future<void> selectAccount(String? accountId) async {
    final normalized =
        (accountId == null || accountId.isEmpty || accountId == 'all')
            ? null
            : accountId;
    if (state.accountFilter == normalized) return;

    state = state.copyWith(
      accountFilter: normalized,
      clearAccountFilter: normalized == null,
      multiSelectedIds: const <String>{},
    );
    _hydrateFromCache(state.activeTarget, state.apiScope);
    await refreshAll(showLoading: state.threads.isEmpty);
  }

  void setSearchQuery(String query) {
    if (state.searchQuery == query) return;
    state = state.copyWith(searchQuery: query);
    _searchDebounce?.cancel();
    _searchDebounce = Timer(const Duration(milliseconds: 280), () {
      if (state.semanticSearch && query.trim().isNotEmpty) {
        unawaited(_runSemanticSearch(query.trim()));
      } else {
        state = state.copyWith(semanticHits: const []);
        unawaited(_reloadThreads(showLoading: false));
      }
    });
  }

  Future<void> submitSearchNow() async {
    _searchDebounce?.cancel();
    final q = state.searchQuery.trim();
    if (state.semanticSearch && q.isNotEmpty) {
      await _runSemanticSearch(q);
    } else {
      state = state.copyWith(semanticHits: const []);
      await _reloadThreads(showLoading: true);
    }
  }

  void toggleSemanticSearch([bool? value]) {
    final next = value ?? !state.semanticSearch;
    if (state.semanticSearch == next) return;
    state = state.copyWith(semanticSearch: next);
    final q = state.searchQuery.trim();
    if (q.isNotEmpty) {
      if (next) {
        unawaited(_runSemanticSearch(q));
      } else {
        state = state.copyWith(semanticHits: const []);
        unawaited(_reloadThreads(showLoading: true));
      }
    }
  }

  void toggleQuickFilter({
    bool? unreadOnly,
    bool? hasAttachment,
    bool? starredOnly,
  }) {
    final current = state.quickFilters;
    state = state.copyWith(
      quickFilters: current.copyWith(
        unreadOnly: unreadOnly ?? current.unreadOnly,
        hasAttachment: hasAttachment ?? current.hasAttachment,
        starredOnly: starredOnly ?? current.starredOnly,
      ),
    );
  }

  void clearQuickFilters() {
    state = state.copyWith(quickFilters: const MailQuickFilters());
  }

  Future<void> _reloadThreads({bool showLoading = false}) async {
    final api = _api;
    if (api == null || state.activeTarget.isSpecialView) return;
    final target = state.activeTarget;
    final scope = state.apiScope;
    final seq = ++_listRequestSeq;

    if (showLoading) {
      state = state.copyWith(loading: true, clearError: true);
    }

    try {
      final threads =
          await _fetchThreads(api, target: target, scope: scope, offset: 0);
      if (seq != _listRequestSeq) return;
      state = state.copyWith(
        threads: threads,
        hasMore: threads.length >= kMailThreadPageSize,
        loading: false,
        refreshing: false,
        clearError: true,
      );
      final wsId = _workspaceId;
      final cache = _cache;
      if (wsId != null && cache != null && state.searchQuery.trim().isEmpty) {
        cache.upsertThreads(
          wsId,
          scope: scope,
          folder: target.cacheKey,
          threads: threads,
          replaceFolder: true,
        );
      }
    } catch (err) {
      if (seq != _listRequestSeq) return;
      state = state.copyWith(
        loading: false,
        refreshing: false,
        error: err.toString(),
      );
    }
  }

  Future<void> _runSemanticSearch(String query) async {
    final api = _api;
    if (api == null) return;
    final seq = ++_listRequestSeq;
    state = state.copyWith(loading: true, clearError: true);
    try {
      final hits = await api.hybridSearch(
        query: query,
        limit: 30,
        accountId: state.accountFilter,
      );
      if (seq != _listRequestSeq) return;
      // Also run standard query so thread cards render consistently.
      final matchingThreads = await api.listThreads(
        scope: state.apiScope,
        folder: 'all',
        query: query,
        limit: 30,
      );
      if (seq != _listRequestSeq) return;
      state = state.copyWith(
        semanticHits: hits,
        threads: matchingThreads,
        hasMore: false,
        loading: false,
      );
    } catch (err) {
      if (seq != _listRequestSeq) return;
      state = state.copyWith(loading: false, error: err.toString());
    }
  }

  Future<void> _loadScheduled() async {
    final api = _api;
    if (api == null) return;
    try {
      final items = await api.listScheduledMessages();
      state = state.copyWith(scheduledMessages: items);
    } catch (_) {}
  }

  Future<void> _loadDrafts() async {
    final api = _api;
    if (api == null) return;
    try {
      final items = await api.listDrafts();
      state = state.copyWith(drafts: items);
    } catch (_) {}
  }

  // =========================================================================
  // Selection & Active Thread Reading
  // =========================================================================

  Future<void> selectThread(String? threadId, {bool autoMarkRead = true}) async {
    if (threadId == null || threadId.isEmpty) {
      state = state.copyWith(
        clearSelectedThreadId: true,
        clearActiveThread: true,
        threadNotes: const [],
        clearThreadError: true,
      );
      return;
    }

    final seq = ++_threadRequestSeq;
    state = state.copyWith(
      selectedThreadId: threadId,
      loadingThread: true,
      loadingNotes: true,
      clearThreadError: true,
      threadNotes: const [],
    );

    final api = _api;
    if (api == null) {
      state = state.copyWith(loadingThread: false, loadingNotes: false);
      return;
    }

    try {
      final results = await Future.wait<dynamic>([
        api.getThread(threadId),
        api.listThreadNotes(threadId).catchError((_) => const <Note>[]),
      ]);
      if (seq != _threadRequestSeq) return;
      final detail = results[0] as ThreadDetail;
      final notes = results[1] as List<Note>;

      state = state.copyWith(
        activeThread: detail,
        threadNotes: notes,
        loadingThread: false,
        loadingNotes: false,
        clearThreadError: true,
      );

      if (autoMarkRead && detail.thread.isUnread) {
        unawaited(markRead([threadId], true));
      }
    } catch (err) {
      if (seq != _threadRequestSeq) return;
      state = state.copyWith(
        loadingThread: false,
        loadingNotes: false,
        threadError: err.toString(),
      );
    }
  }

  Future<void> _refreshActiveThreadSilent(String threadId) async {
    final api = _api;
    if (api == null) return;
    final seq = ++_threadRequestSeq;
    try {
      final detail = await api.getThread(threadId);
      if (seq != _threadRequestSeq || state.selectedThreadId != threadId) {
        return;
      }
      state = state.copyWith(activeThread: detail);
    } catch (_) {}
  }

  void selectNextThread() {
    final list = state.visibleThreads;
    if (list.isEmpty) return;
    final idx = list.indexWhere((t) => t.id == state.selectedThreadId);
    final nextIdx = idx < 0 ? 0 : (idx + 1).clamp(0, list.length - 1);
    unawaited(selectThread(list[nextIdx].id));
  }

  void selectPreviousThread() {
    final list = state.visibleThreads;
    if (list.isEmpty) return;
    final idx = list.indexWhere((t) => t.id == state.selectedThreadId);
    final prevIdx = idx <= 0 ? 0 : idx - 1;
    unawaited(selectThread(list[prevIdx].id));
  }

  void toggleMultiSelect(String threadId) {
    final next = Set<String>.from(state.multiSelectedIds);
    if (!next.add(threadId)) {
      next.remove(threadId);
    }
    state = state.copyWith(multiSelectedIds: next);
  }

  void selectAllVisible() {
    state = state.copyWith(
      multiSelectedIds: state.visibleThreads.map((t) => t.id).toSet(),
    );
  }

  void clearMultiSelect() {
    state = state.copyWith(multiSelectedIds: const <String>{});
  }

  // =========================================================================
  // Optimistic Mutations with Undo Support
  // =========================================================================

  List<String> _targetIds(List<String> ids) =>
      ids.where((id) => id.isNotEmpty).toSet().toList(growable: false);

  void _patchThreadsInState(
    Set<String> ids,
    ThreadSummary Function(ThreadSummary t) updater,
  ) {
    final nextList = state.threads
        .map((t) => ids.contains(t.id) ? updater(t) : t)
        .toList(growable: false);
    final active = state.activeThread;
    final nextActive = (active != null && ids.contains(active.thread.id))
        ? active.copyWith(thread: updater(active.thread))
        : active;
    state = state.copyWith(threads: nextList, activeThread: nextActive);
  }

  Future<VoidCallback?> markRead(List<String> threadIds, bool read) async {
    final ids = _targetIds(threadIds);
    if (ids.isEmpty) return null;
    final idSet = ids.toSet();
    final previous = state.threads
        .where((t) => idSet.contains(t.id))
        .toList(growable: false);

    _patchThreadsInState(
      idSet,
      (t) => t.copyWith(unreadCount: read ? 0 : (t.unreadCount > 0 ? t.unreadCount : 1)),
    );

    final api = _api;
    if (api == null) return null;

    try {
      await api.batchUpdateThreads(
        threadIds: ids,
        action: read ? 'mark_read' : 'mark_unread',
      );
      unawaited(_refreshUnreadOnly());
      return () => unawaited(markRead(ids, !read));
    } catch (_) {
      // Roll back optimistic state on error.
      final byId = {for (final t in previous) t.id: t};
      state = state.copyWith(
        threads: state.threads
            .map((t) => byId[t.id] ?? t)
            .toList(growable: false),
      );
      return null;
    }
  }

  Future<VoidCallback?> toggleStar(List<String> threadIds, bool starred) async {
    final ids = _targetIds(threadIds);
    if (ids.isEmpty) return null;
    final idSet = ids.toSet();
    final previous = state.threads
        .where((t) => idSet.contains(t.id))
        .toList(growable: false);

    _patchThreadsInState(idSet, (t) => t.copyWith(isStarred: starred));

    final api = _api;
    if (api == null) return null;

    try {
      await api.batchUpdateThreads(
        threadIds: ids,
        action: starred ? 'star' : 'unstar',
      );
      return () => unawaited(toggleStar(ids, !starred));
    } catch (_) {
      final byId = {for (final t in previous) t.id: t};
      state = state.copyWith(
        threads: state.threads
            .map((t) => byId[t.id] ?? t)
            .toList(growable: false),
      );
      return null;
    }
  }

  /// Maps the active view to the canonical backend `PATCH /threads/batch`
  /// restore action (`inbox`, `archive`, `spam`, `trash`).
  String _restoreActionForTarget(MailNavTarget target) {
    if (target.isArchive) return 'archive';
    if (target.isSpam) return 'spam';
    if (target.isTrash) return 'trash';
    return 'inbox';
  }

  Future<VoidCallback?> _removeAndBatch(
    List<String> threadIds, {
    required String action,
    required String undoAction,
  }) async {
    final ids = _targetIds(threadIds);
    if (ids.isEmpty) return null;
    final idSet = ids.toSet();

    final originTarget = state.activeTarget;
    final prevThreads = state.threads;
    final prevSelected = state.selectedThreadId;
    final prevActive = state.activeThread;

    final nextList =
        state.threads.where((t) => !idSet.contains(t.id)).toList(growable: false);
    final clearedSelection =
        prevSelected != null && idSet.contains(prevSelected);

    state = state.copyWith(
      threads: nextList,
      multiSelectedIds:
          state.multiSelectedIds.difference(idSet),
      clearSelectedThreadId: clearedSelection,
      clearActiveThread: clearedSelection,
    );

    final api = _api;
    if (api == null) return null;

    try {
      await api.batchUpdateThreads(threadIds: ids, action: action);
      unawaited(_refreshUnreadOnly());
      return () {
        // Optimistically restore removed rows right away if still in the same view.
        if (state.activeTarget == originTarget) {
          state = state.copyWith(
            threads: prevThreads,
            selectedThreadId: prevSelected,
            activeThread: prevActive,
          );
        }
        unawaited(() async {
          try {
            await api.batchUpdateThreads(threadIds: ids, action: undoAction);
          } catch (_) {
            // Reconcile truth from server below if undo failed.
          } finally {
            await _silentRefreshListAndUnread();
          }
        }());
      };
    } catch (_) {
      state = state.copyWith(
        threads: prevThreads,
        selectedThreadId: prevSelected,
        activeThread: prevActive,
      );
      return null;
    }
  }

  Future<VoidCallback?> archiveThreads(List<String> ids) => _removeAndBatch(
        ids,
        action: 'archive',
        undoAction: _restoreActionForTarget(state.activeTarget),
      );

  Future<VoidCallback?> trashThreads(List<String> ids) => _removeAndBatch(
        ids,
        action: 'trash',
        undoAction: _restoreActionForTarget(state.activeTarget),
      );

  Future<VoidCallback?> markSpam(List<String> ids, {bool notSpam = false}) =>
      _removeAndBatch(
        ids,
        action: notSpam ? 'inbox' : 'spam',
        undoAction: notSpam ? 'spam' : _restoreActionForTarget(state.activeTarget),
      );

  Future<bool> deleteThreadPermanent(String threadId) async {
    final api = _api;
    if (api == null) return false;
    final prevThreads = state.threads;
    final prevSelected = state.selectedThreadId;
    final prevActive = state.activeThread;

    state = state.copyWith(
      threads: state.threads.where((t) => t.id != threadId).toList(growable: false),
      multiSelectedIds: Set<String>.from(state.multiSelectedIds)..remove(threadId),
      clearSelectedThreadId: prevSelected == threadId,
      clearActiveThread: prevSelected == threadId,
    );

    try {
      await api.deleteThreadPermanent(threadId);
      final wsId = _workspaceId;
      if (wsId != null) _cache?.deleteThread(wsId, threadId);
      unawaited(_refreshUnreadOnly());
      return true;
    } catch (_) {
      state = state.copyWith(
        threads: prevThreads,
        selectedThreadId: prevSelected,
        activeThread: prevActive,
      );
      return false;
    }
  }

  Future<VoidCallback?> snoozeThread(String threadId, DateTime? until) async {
    final api = _api;
    if (api == null) return null;
    final originTarget = state.activeTarget;
    final untilIso = until?.toUtc().toIso8601String();
    final prevList = state.threads;
    final prevSelected = state.selectedThreadId;
    final prevActive = state.activeThread;

    if (untilIso != null && state.activeTarget.isInbox) {
      state = state.copyWith(
        threads: state.threads.where((t) => t.id != threadId).toList(growable: false),
        clearSelectedThreadId: prevSelected == threadId,
        clearActiveThread: prevSelected == threadId,
      );
    } else {
      _patchThreadsInState(
        {threadId},
        (t) => untilIso == null
            ? t.copyWith(clearSnoozedUntil: true)
            : t.copyWith(snoozedUntil: untilIso),
      );
    }

    try {
      await api.snoozeThread(threadId, untilIso);
      unawaited(_refreshUnreadOnly());
      return () {
        if (state.activeTarget == originTarget) {
          state = state.copyWith(
            threads: prevList,
            selectedThreadId: prevSelected,
            activeThread: prevActive,
          );
        }
        unawaited(() async {
          try {
            await api.snoozeThread(threadId, null);
          } catch (_) {
            // Reconcile below.
          } finally {
            await _silentRefreshListAndUnread();
          }
        }());
      };
    } catch (_) {
      state = state.copyWith(
        threads: prevList,
        selectedThreadId: prevSelected,
        activeThread: prevActive,
      );
      return null;
    }
  }

  Future<void> setFollowup(String threadId, DateTime? followupAt) async {
    final api = _api;
    if (api == null) return;
    final iso = followupAt?.toUtc().toIso8601String();
    _patchThreadsInState(
      {threadId},
      (t) => iso == null
          ? t.copyWith(clearFollowupAt: true, followupTriggered: false)
          : t.copyWith(followupAt: iso, followupTriggered: false),
    );
    try {
      await api.setThreadFollowup(threadId, iso);
      unawaited(_refreshUnreadOnly());
    } catch (_) {
      unawaited(_silentRefreshListAndUnread());
    }
  }

  Future<void> toggleLabel(String threadId, String labelId) async {
    final api = _api;
    if (api == null) return;
    final label = state.labelById(labelId);
    final thread = state.threads.where((t) => t.id == threadId).firstOrNull ??
        state.activeThread?.thread;
    if (thread == null || label == null) return;

    final hasLabel = thread.labels.any((l) => l.id == labelId);
    final nextLabels = hasLabel
        ? thread.labels.where((l) => l.id != labelId).toList(growable: false)
        : <Label>[...thread.labels, label];

    _patchThreadsInState({threadId}, (t) => t.copyWith(labels: nextLabels));

    try {
      if (hasLabel) {
        await api.removeThreadLabel(threadId, labelId);
      } else {
        await api.addThreadLabel(threadId, labelId);
      }
    } catch (_) {
      _patchThreadsInState({threadId}, (t) => t.copyWith(labels: thread.labels));
    }
  }

  Future<bool> moveToFolder(List<String> threadIds, String folderId) async {
    final api = _api;
    final ids = _targetIds(threadIds);
    if (api == null || ids.isEmpty) return false;
    final idSet = ids.toSet();
    final prevThreads = state.threads;
    state = state.copyWith(
      threads: state.threads.where((t) => !idSet.contains(t.id)).toList(growable: false),
      multiSelectedIds: state.multiSelectedIds.difference(idSet),
    );
    try {
      await api.moveThreadsToFolder(threadIds: ids, folderId: folderId);
      unawaited(_refreshUnreadOnly());
      return true;
    } catch (_) {
      state = state.copyWith(threads: prevThreads);
      return false;
    }
  }

  Future<UnsubscribeResult?> unsubscribeThread(String threadId) async {
    final api = _api;
    if (api == null) return null;
    return api.unsubscribeThread(threadId);
  }

  Future<String?> rsvpCalendar(String messageId, String status) async {
    final api = _api;
    if (api == null) return null;
    final updated = await api.rsvpMessage(messageId, status);
    final active = state.activeThread;
    if (active != null) {
      unawaited(_refreshActiveThreadSilent(active.thread.id));
    }
    return updated;
  }

  // =========================================================================
  // Notes
  // =========================================================================

  Future<Note?> createNote(String threadId, String content, {String color = 'yellow'}) async {
    final api = _api;
    if (api == null || content.trim().isEmpty) return null;
    final note = await api.createNote(threadId, content: content.trim(), color: color);
    if (state.selectedThreadId == threadId) {
      state = state.copyWith(threadNotes: <Note>[note, ...state.threadNotes]);
    }
    return note;
  }

  Future<Note?> updateNote(String noteId, String content, {String? color, bool? isPinned}) async {
    final api = _api;
    if (api == null || content.trim().isEmpty) return null;
    final note = await api.updateNote(
      noteId,
      content: content.trim(),
      color: color,
      isPinned: isPinned,
    );
    state = state.copyWith(
      threadNotes: state.threadNotes
          .map((n) => n.id == noteId ? note : n)
          .toList(growable: false),
    );
    return note;
  }

  Future<void> deleteNote(String noteId) async {
    final api = _api;
    if (api == null) return;
    final prev = state.threadNotes;
    state = state.copyWith(
      threadNotes: state.threadNotes.where((n) => n.id != noteId).toList(growable: false),
    );
    try {
      await api.deleteNote(noteId);
    } catch (_) {
      state = state.copyWith(threadNotes: prev);
    }
  }

  // =========================================================================
  // Trusted Senders, Accounts, Folders & Labels
  // =========================================================================

  Future<void> trustSender(String senderEmail) async {
    final api = _api;
    final pattern = senderEmail.trim().toLowerCase();
    if (api == null || pattern.isEmpty) return;
    state = state.copyWith(
      trustedSenders: <String>{...state.trustedSenders, pattern},
    );
    try {
      await api.addTrustedSender(pattern);
    } catch (_) {
      final next = Set<String>.from(state.trustedSenders)..remove(pattern);
      state = state.copyWith(trustedSenders: next);
    }
  }

  Future<void> syncAccount(String accountId) async {
    final api = _api;
    if (api == null) return;
    state = state.copyWith(
      accounts: state.accounts
          .map((a) => a.id == accountId ? a.copyWith(syncStatus: 'syncing') : a)
          .toList(growable: false),
    );
    try {
      await api.syncAccount(accountId);
    } catch (_) {
      unawaited(_refreshAccountsOnly());
    }
  }

  Future<CustomFolder?> createCustomFolder({
    required String accountId,
    required String name,
  }) async {
    final api = _api;
    if (api == null || name.trim().isEmpty) return null;
    final folder = await api.createFolder(accountId: accountId, name: name.trim());
    final next = <CustomFolder>[...state.folders, folder];
    state = state.copyWith(folders: next);
    final wsId = _workspaceId;
    if (wsId != null) _cache?.upsertFolders(wsId, next);
    return folder;
  }

  Future<CustomFolder?> renameCustomFolder(String folderId, String name) async {
    final api = _api;
    if (api == null || name.trim().isEmpty) return null;
    final updated = await api.renameFolder(folderId, name.trim());
    final next = state.folders
        .map((f) => f.id == folderId ? updated : f)
        .toList(growable: false);
    state = state.copyWith(folders: next);
    final wsId = _workspaceId;
    if (wsId != null) _cache?.upsertFolders(wsId, next);
    return updated;
  }

  Future<void> deleteCustomFolder(String folderId) async {
    final api = _api;
    if (api == null) return;
    await api.deleteFolder(folderId);
    final next = state.folders.where((f) => f.id != folderId).toList(growable: false);
    final viewingDeleted = state.activeTarget == MailNavTarget.customFolder(folderId);
    state = state.copyWith(
      folders: next,
      activeTarget: viewingDeleted ? const MailNavTarget.inbox() : state.activeTarget,
    );
    final wsId = _workspaceId;
    if (wsId != null) _cache?.upsertFolders(wsId, next);
    if (viewingDeleted) {
      unawaited(_reloadThreads(showLoading: true));
    }
  }

  Future<Label?> createLabel({
    required String name,
    required String colorHex,
  }) async {
    final api = _api;
    if (api == null || name.trim().isEmpty) return null;
    final label = await api.createLabel(name: name.trim(), colorHex: colorHex);
    final next = <Label>[...state.labels, label];
    state = state.copyWith(labels: next);
    final wsId = _workspaceId;
    if (wsId != null) _cache?.upsertLabels(wsId, next);
    return label;
  }

  Future<void> deleteLabel(String labelId) async {
    final api = _api;
    if (api == null) return;
    await api.deleteLabel(labelId);
    final next = state.labels.where((l) => l.id != labelId).toList(growable: false);
    final viewingDeleted = state.activeTarget == MailNavTarget.label(labelId);
    state = state.copyWith(
      labels: next,
      activeTarget: viewingDeleted ? const MailNavTarget.inbox() : state.activeTarget,
    );
    final wsId = _workspaceId;
    if (wsId != null) _cache?.upsertLabels(wsId, next);
    if (viewingDeleted) {
      unawaited(_reloadThreads(showLoading: true));
    }
  }

  Future<void> deleteDraft(String draftId) async {
    final api = _api;
    if (api == null) return;
    await api.deleteDraft(draftId);
    state = state.copyWith(
      drafts: state.drafts.where((d) => d.id != draftId).toList(growable: false),
    );
    final active = state.activeThread;
    if (active != null) {
      state = state.copyWith(
        activeThread: active.copyWith(
          drafts: active.drafts.where((d) => d.id != draftId).toList(growable: false),
        ),
      );
    }
  }

  Future<SendEmailResponse?> sendQuickReply({
    required MessageDetail targetMessage,
    required String text,
    bool replyAll = false,
    String? draftId,
  }) async {
    final api = _api;
    if (api == null || text.trim().isEmpty) return null;

    final account = state.accountById(targetMessage.accountId);
    final myEmail = (account?.email ?? '').toLowerCase();

    final toList = <String>[
      if (targetMessage.replyTo != null && targetMessage.replyTo!.isNotEmpty)
        ...targetMessage.replyTo!.map((a) => a.email)
      else if (targetMessage.fromEmail.isNotEmpty)
        targetMessage.fromEmail,
    ].where((e) => e.isNotEmpty).toSet().toList();

    final ccList = replyAll
        ? <String>[
            ...targetMessage.to.map((a) => a.email),
            ...targetMessage.cc.map((a) => a.email),
          ]
            .where((e) =>
                e.isNotEmpty &&
                e.toLowerCase() != myEmail &&
                !toList.any((t) => t.toLowerCase() == e.toLowerCase()))
            .toSet()
            .toList()
        : null;

    final rawSubj = targetMessage.subject.trim();
    final subj = rawSubj.toLowerCase().startsWith('re:') ? rawSubj : 'Re: $rawSubj';

    final escapedHtml = const HtmlEscape()
        .convert(text.trim())
        .replaceAll('\n', '<br>');

    final refs = <String>{
      ...targetMessage.references,
      if (targetMessage.rfcMessageId.isNotEmpty) targetMessage.rfcMessageId,
    }.toList(growable: false);

    final res = await api.sendEmail(
      SendEmailInput(
        accountId: targetMessage.accountId,
        to: toList,
        cc: (ccList != null && ccList.isNotEmpty) ? ccList : null,
        subject: subj,
        bodyHtml: '<p>$escapedHtml</p>',
        bodyText: text.trim(),
        inReplyTo: targetMessage.rfcMessageId.isNotEmpty
            ? targetMessage.rfcMessageId
            : null,
        references: refs.isNotEmpty ? refs : null,
        draftId: draftId,
      ),
    );

    unawaited(_refreshActiveThreadSilent(targetMessage.threadId));
    unawaited(_silentRefreshListAndUnread());
    return res;
  }
}

/// Primary reactive provider for the Bryfo mail workspace.
final mailControllerProvider =
    NotifierProvider<MailController, MailWorkspaceState>(
  MailController.new,
);
