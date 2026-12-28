/// <reference types="vite-plugin-pwa/client" />
import { lazy, startTransition, Suspense, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useNavigate, useSearchParams } from 'react-router';
import { useInfiniteQuery, useQuery, useQueryClient, type InfiniteData } from '@tanstack/react-query';
import { Button, Chip, CloseButton, Kbd, Modal, Spinner, toast } from '@heroui/react';
import { Group, Panel, useDefaultLayout } from 'react-resizable-panels';
import { api, ApiError, clearStepUpToken, subscribeEvents, type SSEConnectionState } from '@/lib/api/client';
import {
  getDesktopBridge,
  registerMobileBackHandler,
  sendDesktopNotification,
  setDesktopUnreadBadge,
  syncNativeAppearance,
} from '@/lib/desktop/bridge';
import { useAppTheme } from '@/lib/theme';
import { useDirtyGuard } from '@/lib/pwa/dirtyGuard';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { copyText } from '@/lib/clipboard';
import { mailUxApi } from '@/lib/api/mailUx';
import type { AICategory, Draft, FolderKey, SearchHit, ThreadSummary, User } from '@/lib/api/types';
import type { UndoQueuedPayload } from '@/components/ComposeModal';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import type { SettingsTab } from '@/components/SettingsModal';
import { Sidebar } from '@/components/Sidebar';
import { ThreadList, type BackfillNotice } from '@/components/ThreadList';
import { ThreadView, type ComposePrefill } from '@/components/ThreadView';
import { UndoToast, type UndoToastItem } from '@/components/UndoToast';
import { ResizableHandle } from '@/components/ui/MotionPrimitives';

// [5.2 P1] 按需懒加载重型弹窗与抽屉，大幅瘦身首屏主包
const AuthPage = lazy(() =>
  import('@/components/AuthPage').then((mod) => ({ default: mod.AuthPage })),
);
const MCPApprovalModal = lazy(() =>
  import('@/components/MCPApprovalModal').then((mod) => ({ default: mod.MCPApprovalModal })),
);
const SettingsModal = lazy(() =>
  import('@/components/SettingsModal').then((mod) => ({ default: mod.SettingsModal })),
);
const AISidebar = lazy(() =>
  import('@/components/AISidebar').then((mod) => ({ default: mod.AISidebar })),
);
const ComposeModal = lazy(() =>
  import('@/components/ComposeModal').then((mod) => ({ default: mod.ComposeModal })),
);
const CommandPalette = lazy(() =>
  import('@/components/CommandPalette').then((mod) => ({ default: mod.CommandPalette })),
);
const AddAccountModal = lazy(() =>
  import('@/components/AddAccountModal').then((mod) => ({ default: mod.AddAccountModal })),
);
const SubscriptionsModal = lazy(() =>
  import('@/components/SubscriptionsModal').then((mod) => ({ default: mod.SubscriptionsModal })),
);
const FeedView = lazy(() =>
  import('@/components/FeedView').then((mod) => ({ default: mod.FeedView })),
);
const DigestsView = lazy(() =>
  import('@/components/DigestsView').then((mod) => ({ default: mod.DigestsView })),
);

const THREAD_PAGE_SIZE = 50;

const VALID_FOLDERS = new Set<FolderKey>([
  'inbox',
  'screener',
  'feed',
  'digests',
  'snoozed',
  'awaiting',
  'starred',
  'sent',
  'drafts',
  'archive',
  'spam',
  'trash',
  'all',
]);

const VALID_CATEGORIES = new Set<AICategory>([
  'all',
  'primary',
  'updates',
  'newsletters',
  'promotions',
  'social',
]);

const VALID_SETTINGS_TABS = new Set<SettingsTab>([
  'accounts',
  'rules',
  'labels',
  'contacts',
  'templates',
  'drafts',
  'my_ai',
  'personal_privacy',
  'security',
  'mcp',
]);

interface UrlNavState {
  folder: FolderKey;
  folderId: string;
  account: string;
  thread: string | null;
  q: string;
  category: AICategory;
  label: string | null;
}

function readUrlNavState(
  search = window.location.search,
  pathname = window.location.pathname,
): UrlNavState {
  const sp = new URLSearchParams(search);
  const rawFolder = sp.get('folder') as FolderKey | null;
  const rawCat = sp.get('category') as AICategory | null;
  const rawThread = sp.get('thread') || sp.get('thread_id');
  const folderId = sp.get('folder_id') || '';

  // Also support /threads/<id> deep links
  let threadFromPath: string | null = null;
  const pathMatch = pathname.match(/^\/threads\/([0-9a-f-]{8,})$/i);
  if (pathMatch) {
    threadFromPath = pathMatch[1];
  }

  return {
    folder: rawFolder && VALID_FOLDERS.has(rawFolder) ? rawFolder : folderId ? 'all' : 'inbox',
    folderId,
    account: sp.get('account') || 'all',
    thread: rawThread || threadFromPath || null,
    q: sp.get('q') || '',
    category: rawCat && VALID_CATEGORIES.has(rawCat) ? rawCat : 'all',
    label: sp.get('label') || null,
  };
}

function buildUrlSearch(state: UrlNavState): string {
  const sp = new URLSearchParams();
  if (state.folderId) {
    sp.set('folder_id', state.folderId);
  } else if (state.folder !== 'inbox') {
    sp.set('folder', state.folder);
  }
  if (state.account && state.account !== 'all') sp.set('account', state.account);
  if (state.thread) sp.set('thread', state.thread);
  if (state.q.trim()) sp.set('q', state.q);
  if (!state.folderId && state.folder === 'inbox' && state.category !== 'all') {
    sp.set('category', state.category);
  }
  if (state.label) sp.set('label', state.label);
  const qs = sp.toString();
  return qs ? `?${qs}` : '';
}

function extractThreadIdFromUrl(rawUrl: string): { threadId: string | null; openMcp?: boolean } {
  try {
    const parsed = new URL(rawUrl, window.location.origin);
    if (
      parsed.searchParams.get('mcp_approval') === '1' ||
      parsed.searchParams.get('mcp') === '1'
    ) {
      return { threadId: null, openMcp: true };
    }
    const qThread = parsed.searchParams.get('thread') || parsed.searchParams.get('thread_id');
    if (qThread) return { threadId: qThread };
    const m = parsed.pathname.match(/^\/threads\/([0-9a-f-]{8,})$/i);
    if (m) return { threadId: m[1] };
    return { threadId: null };
  } catch {
    return { threadId: null };
  }
}

export function App() {
  const { t, i18n } = useTranslation(['mail', 'common']);
  const { skin, resolvedTheme } = useAppTheme();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const initialNav = useMemo(
    () => readUrlNavState(location.search, location.pathname),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  const [activeScope, setActiveScope] = useState<string>(initialNav.account);
  const [activeFolder, setActiveFolder] = useState<FolderKey>(initialNav.folder);
  const [activeFolderId, setActiveFolderId] = useState<string>(initialNav.folderId);
  const [activeCategory, setActiveCategory] = useState<AICategory>(initialNav.category);
  const [activeLabelId, setActiveLabelId] = useState<string | null>(initialNav.label);
  const [searchQuery, setSearchQuery] = useState<string>(initialNav.q);
  const [selectedThreadId, setSelectedThreadId] = useState<string | null>(initialNav.thread);
  const [checkedIds, setCheckedIds] = useState<Set<string>>(new Set());

  // Offline/online network state
  const [isOnline, setIsOnline] = useState(() =>
    typeof navigator !== 'undefined' ? navigator.onLine : true,
  );
  const [onlineRestoredNotice, setOnlineRestoredNotice] = useState(false);
  const wasOfflineRef = useRef(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);

  // Lazy modal/drawer mount flags (avoid loading chunks on first paint, preserve close transitions after first open)
  const [composeOpen, setComposeOpen] = useState(false);
  const [composeMounted, setComposeMounted] = useState(false);
  const [editingDraft, setEditingDraft] = useState<Draft | null>(null);
  const [composePrefill, setComposePrefill] = useState<ComposePrefill | null>(null);

  const [addAccountOpen, setAddAccountOpen] = useState(false);
  const [addAccountMounted, setAddAccountMounted] = useState(false);

  const [subscriptionsOpen, setSubscriptionsOpen] = useState(false);
  const [subscriptionsMounted, setSubscriptionsMounted] = useState(false);

  const [commandOpen, setCommandOpen] = useState(false);
  const [commandMounted, setCommandMounted] = useState(false);

  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsMounted, setSettingsMounted] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('accounts');

  const [aiSidebarOpen, setAiSidebarOpen] = useState(false);
  const [aiSidebarMounted, setAiSidebarMounted] = useState(false);

  const [mcpModalOpen, setMcpModalOpen] = useState(false);
  const [dismissThreadOverlaysSignal, setDismissThreadOverlaysSignal] = useState(0);
  const [dismissedBannerText, setDismissedBannerText] = useState<string | null>(null);
  const [desktopSidebarOpen, setDesktopSidebarOpen] = useState(true);
  const [mobileSidebarOpen, setMobileSidebarOpen] = useState(false);
  const [classifying, setClassifying] = useState(false);
  const [sseStatus, setSseStatus] = useState<SSEConnectionState>('connecting');

  // Backfill state
  const [backfilling, setBackfilling] = useState(false);
  const [backfillNotice, setBackfillNotice] = useState<BackfillNotice | null>(null);
  const [backfillQuotaError, setBackfillQuotaError] = useState<string | null>(null);

  // Undo Toast queue (send undo + archive/trash undo)
  const [undoItems, setUndoItems] = useState<UndoToastItem[]>([]);
  const recentOTPsRef = useRef<Map<string, number>>(new Map());
  const recentLocalActionsRef = useRef<Map<string, number>>(new Map());

  // URL routing sync refs
  const isSyncingFromUrlRef = useRef(false);
  const lastSyncedPathnameRef = useRef(location.pathname);
  const lastSyncedSearchRef = useRef(location.search);
  const prevNavRef = useRef<UrlNavState>(initialNav);

  const closeMobileOverlays = useCallback(() => {
    setMobileSidebarOpen(false);
    if (typeof window !== 'undefined' && window.innerWidth < 1024) {
      setAiSidebarOpen(false);
    }
  }, []);

  const dismissBlockingModals = useCallback(() => {
    closeMobileOverlays();
    setSettingsOpen(false);
    setComposeOpen(false);
    setCommandOpen(false);
    setAddAccountOpen(false);
    setSubscriptionsOpen(false);
    setShortcutsOpen(false);
    setDismissThreadOverlaysSignal((v) => v + 1);
  }, [closeMobileOverlays]);

  const openCompose = useCallback(
    (draft: Draft | null = null, prefill: ComposePrefill | null = null) => {
      closeMobileOverlays();
      setEditingDraft(draft);
      setComposePrefill(prefill);
      setComposeMounted(true);
      setComposeOpen(true);
    },
    [closeMobileOverlays],
  );

  const openSettings = useCallback(
    (tab: SettingsTab = 'accounts') => {
      closeMobileOverlays();
      setSettingsTab(tab);
      setSettingsMounted(true);
      setSettingsOpen(true);
    },
    [closeMobileOverlays],
  );

  const openAddAccount = useCallback(() => {
    closeMobileOverlays();
    setAddAccountMounted(true);
    setAddAccountOpen(true);
  }, [closeMobileOverlays]);

  const openSubscriptions = useCallback(() => {
    closeMobileOverlays();
    setSubscriptionsMounted(true);
    setSubscriptionsOpen(true);
  }, [closeMobileOverlays]);

  const toggleAISidebar = useCallback((force?: boolean) => {
    setAiSidebarMounted(true);
    setAiSidebarOpen((prev) => {
      const next = typeof force === 'boolean' ? force : !prev;
      if (next && typeof window !== 'undefined' && window.innerWidth < 1024) {
        setMobileSidebarOpen(false);
      }
      return next;
    });
  }, []);

  const toggleCommandPalette = useCallback(
    (force?: boolean) => {
      setCommandMounted(true);
      setCommandOpen((prev) => {
        const next = typeof force === 'boolean' ? force : !prev;
        if (next) closeMobileOverlays();
        return next;
      });
    },
    [closeMobileOverlays],
  );

  const openMcpModal = useCallback(() => {
    closeMobileOverlays();
    setMcpModalOpen(true);
  }, [closeMobileOverlays]);

  const handleMobileSidebarOpenChange = useCallback((open: boolean) => {
    setMobileSidebarOpen(open);
    if (open && typeof window !== 'undefined' && window.innerWidth < 1024) {
      setAiSidebarOpen(false);
    }
  }, []);

  // 读取邮箱 OAuth 回调提示、?mcp_approval=1 以及 ?settings=<tab> 弹窗参数
  useEffect(() => {
    const connected = searchParams.get('oauth_connected');
    const oauthErr = searchParams.get('oauth_error');
    const mcpApproval = searchParams.get('mcp_approval') === '1' || searchParams.get('mcp') === '1';
    const rawSettingsTab = searchParams.get('settings')?.trim() as SettingsTab | undefined;
    const validSettingsTab =
      rawSettingsTab && VALID_SETTINGS_TABS.has(rawSettingsTab) ? rawSettingsTab : null;
    if (!connected && !oauthErr && !mcpApproval && !rawSettingsTab) return;

    const nextSp = new URLSearchParams(searchParams);
    if (connected) {
      toast.success(t('mail:app.oauthConnected', { provider: connected }));
      nextSp.delete('oauth_connected');
    } else if (oauthErr) {
      const displayErr = /^[A-Z0-9_]+$/.test(oauthErr)
        ? t(`common:errors.${oauthErr}`, { defaultValue: oauthErr })
        : oauthErr;
      showErrorToast(null, t('mail:app.oauthFailed', { error: displayErr }));
      nextSp.delete('oauth_error');
    }
    if (mcpApproval) {
      dismissBlockingModals();
      setMcpModalOpen(true);
      nextSp.delete('mcp_approval');
      nextSp.delete('mcp');
    }
    if (rawSettingsTab !== undefined) {
      nextSp.delete('settings');
      if (validSettingsTab) {
        dismissBlockingModals();
        openSettings(validSettingsTab);
      }
    }
    const nextSearchStr = nextSp.toString() ? `?${nextSp.toString()}` : '';
    lastSyncedSearchRef.current = nextSearchStr;
    setSearchParams(nextSp, { replace: true });
  }, [searchParams, setSearchParams, dismissBlockingModals, openSettings, t]);

  // 桌面端深链回调监听（Google / Microsoft XOAUTH2 在系统浏览器授权完成后回到桌面端）
  useEffect(() => {
    const desktop = getDesktopBridge();
    if (!desktop) return;
    return desktop.onOAuthDone((payload) => {
      if (payload.kind !== 'mail') return;
      if (payload.status === 'ok') {
        toast.success(t('mail:app.oauthConnected', { provider: payload.provider || 'OAuth' }));
        setAddAccountOpen(false);
        void qc.invalidateQueries({ queryKey: ['accounts'] });
        void qc.invalidateQueries({ queryKey: ['folders'] });
        void qc.invalidateQueries({ queryKey: ['threads'] });
      } else if (payload.error) {
        const displayErr = /^[A-Z0-9_]+$/.test(payload.error)
          ? t(`common:errors.${payload.error}`, { defaultValue: payload.error })
          : payload.error;
        showErrorToast(null, t('mail:app.oauthFailed', { error: displayErr }));
      }
    });
  }, [qc, t]);

  // 响应外部 React Router / 软深链 URL 变化（?thread= 等）
  useEffect(() => {
    if (
      location.pathname === lastSyncedPathnameRef.current &&
      location.search === lastSyncedSearchRef.current
    ) {
      return;
    }
    lastSyncedPathnameRef.current = location.pathname;
    lastSyncedSearchRef.current = location.search;

    const next = readUrlNavState(location.search, location.pathname);
    isSyncingFromUrlRef.current = true;
    setActiveFolder(next.folder);
    setActiveFolderId(next.folderId);
    setActiveScope(next.account);
    setSelectedThreadId(next.thread);
    setSearchQuery(next.q);
    setActiveCategory(next.category);
    setActiveLabelId(next.label);
    setCheckedIds(new Set());
  }, [location.pathname, location.search]);

  // [5.6 P2] 双向同步本地导航状态与 React Router URL / 浏览器历史栈
  useEffect(() => {
    const nextState: UrlNavState = {
      folder: activeFolder,
      folderId: activeFolderId,
      account: activeScope,
      thread: selectedThreadId,
      q: searchQuery,
      category: activeCategory,
      label: activeLabelId,
    };
    const prev = prevNavRef.current;
    prevNavRef.current = nextState;

    if (isSyncingFromUrlRef.current) {
      isSyncingFromUrlRef.current = false;
      return;
    }

    const nextSearch = buildUrlSearch(nextState);
    const basePath = location.pathname.startsWith('/mail') ? '/mail' : '/';
    if (location.pathname === basePath && location.search === nextSearch) {
      lastSyncedPathnameRef.current = basePath;
      lastSyncedSearchRef.current = nextSearch;
      return;
    }

    const onlyQueryChanged =
      prev.folder === nextState.folder &&
      prev.folderId === nextState.folderId &&
      prev.account === nextState.account &&
      prev.thread === nextState.thread &&
      prev.category === nextState.category &&
      prev.label === nextState.label &&
      prev.q !== nextState.q;

    lastSyncedPathnameRef.current = basePath;
    lastSyncedSearchRef.current = nextSearch;
    navigate({ pathname: basePath, search: nextSearch }, { replace: onlyQueryChanged });
  }, [
    activeFolder,
    activeFolderId,
    activeScope,
    selectedThreadId,
    searchQuery,
    activeCategory,
    activeLabelId,
    location.pathname,
    location.search,
    navigate,
  ]);

  // Reset backfill notice when switching folder/account
  useEffect(() => {
    setBackfillNotice(null);
    setBackfillQuotaError(null);
  }, [activeFolder, activeFolderId, activeScope]);

  // Protect open compose draft from accidental immediate reload during update prompt
  useDirtyGuard(composeOpen);

  // Track browser online / offline connectivity status
  useEffect(() => {
    if (typeof window === 'undefined') return;
    let restoreTimer: number | null = null;
    const handleOffline = () => {
      wasOfflineRef.current = true;
      setIsOnline(false);
      setOnlineRestoredNotice(false);
      if (restoreTimer !== null) window.clearTimeout(restoreTimer);
    };
    const handleOnline = () => {
      setIsOnline(true);
      if (wasOfflineRef.current) {
        wasOfflineRef.current = false;
        setOnlineRestoredNotice(true);
        restoreTimer = window.setTimeout(() => setOnlineRestoredNotice(false), 4000);
      }
    };
    window.addEventListener('offline', handleOffline);
    window.addEventListener('online', handleOnline);
    return () => {
      window.removeEventListener('offline', handleOffline);
      window.removeEventListener('online', handleOnline);
      if (restoreTimer !== null) window.clearTimeout(restoreTimer);
    };
  }, []);

  // [5.5 P2] 监听 Service Worker 推送通知点击消息，自动关闭遮挡弹层并免刷软跳转定位目标会话
  useEffect(() => {
    if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return;
    const onSwMessage = (ev: MessageEvent) => {
      const data = ev.data as { type?: string; url?: string; threadId?: string } | null;
      if (!data || data.type !== 'OPEN_THREAD') return;

      dismissBlockingModals();

      const parsed = data.url ? extractThreadIdFromUrl(data.url) : { threadId: null };
      if (parsed.openMcp) {
        setMcpModalOpen(true);
        void qc.invalidateQueries({ queryKey: ['mcp', 'pending'] });
        return;
      }

      const targetThreadId = data.threadId || parsed.threadId;
      if (targetThreadId) {
        setMcpModalOpen(false);
        setSelectedThreadId(targetThreadId);
        void qc.invalidateQueries({ queryKey: ['threads'] }, { cancelRefetch: false });
        void qc.invalidateQueries({ queryKey: ['thread', targetThreadId] });
      }
    };
    navigator.serviceWorker.addEventListener('message', onSwMessage);
    return () => navigator.serviceWorker.removeEventListener('message', onSwMessage);
  }, [dismissBlockingModals, qc]);

  const meQuery = useQuery({
    queryKey: ['auth', 'me'],
    queryFn: api.me,
    retry: false,
  });
  const user: User | null = meQuery.data?.user ?? null;

  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    staleTime: 60_000,
    retry: false,
  });
  const isLocalMode =
    providersQuery.data?.deployment_mode === 'local' || Boolean(getDesktopBridge()?.isLocalWorkspace);
  const billingEnabled = providersQuery.data?.billing_enabled === true && !isLocalMode;
  const emergencyReadOnly = providersQuery.data?.emergency_read_only === true;
  const maintenanceBanner = providersQuery.data?.maintenance_banner?.trim() || '';

  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: api.listAccounts,
    enabled: !!user,
  });
  const presetsQuery = useQuery({
    queryKey: ['accounts', 'presets'],
    queryFn: api.presets,
    enabled: !!user && addAccountOpen,
  });
  const unreadQuery = useQuery({
    queryKey: ['unread', activeScope],
    queryFn: () => api.unreadSummary(activeScope),
    enabled: !!user,
  });

  useEffect(() => {
    if (!user) {
      setDesktopUnreadBadge(0);
      return;
    }
    if (unreadQuery.data) {
      setDesktopUnreadBadge(unreadQuery.data.total_inbox);
    }
  }, [user, unreadQuery.data]);
  const labelsQuery = useQuery({
    queryKey: ['labels'],
    queryFn: api.listLabels,
    enabled: !!user,
  });
  const foldersQuery = useQuery({
    queryKey: ['folders'],
    queryFn: () => api.listFolders(),
    enabled: !!user,
  });
  const templatesQuery = useQuery({
    queryKey: ['templates'],
    queryFn: api.listTemplates,
    enabled: !!user,
  });
  const draftsQuery = useQuery({
    queryKey: ['drafts'],
    queryFn: api.listDrafts,
    enabled: !!user,
    staleTime: 15_000,
  });
  const mcpPendingQuery = useQuery({
    queryKey: ['mcp', 'pending'],
    queryFn: api.listMCPPending,
    enabled: !!user,
  });
  const aiStatusQuery = useQuery({
    queryKey: ['ai', 'status'],
    queryFn: api.aiStatus,
    enabled: !!user,
    refetchInterval: (query) => (query.state.data?.classification?.running ? 3000 : false),
  });

  // 使用 useDeferredValue 让侧边栏高亮滑动在 Frame 0 零阻塞完成，列表与正文切换以可中断过渡渲染
  const deferredScope = useDeferredValue(activeScope);
  const deferredFolder = useDeferredValue(activeFolder);
  const deferredFolderId = useDeferredValue(activeFolderId);
  const deferredCategory = useDeferredValue(activeCategory);
  const deferredLabelId = useDeferredValue(activeLabelId);

  // [1.3 P0] 分页无限加载会话列表（移除 60 条硬上限；带 15s staleTime 让反复切换文件夹命中缓存零闪屏）
  const threadsQuery = useInfiniteQuery({
    queryKey: [
      'threads',
      deferredScope,
      deferredFolder,
      deferredFolderId,
      deferredCategory,
      deferredLabelId,
      searchQuery,
    ],
    initialPageParam: 0,
    staleTime: 15_000,
    queryFn: ({ pageParam }) =>
      api.listThreads({
        scope: deferredScope,
        folder: deferredFolderId ? 'all' : deferredFolder,
        folder_id: deferredFolderId || undefined,
        category: !deferredFolderId && deferredFolder === 'inbox' ? deferredCategory : undefined,
        label_id: deferredLabelId ?? undefined,
        q: searchQuery || undefined,
        limit: THREAD_PAGE_SIZE,
        offset: pageParam,
      }),
    getNextPageParam: (lastPage, allPages) => {
      const pageThreads = lastPage?.threads ?? [];
      if (pageThreads.length < THREAD_PAGE_SIZE) return undefined;
      return allPages.reduce((sum, page) => sum + (page?.threads ?? []).length, 0);
    },
    enabled: !!user && deferredFolder !== 'feed' && deferredFolder !== 'digests',
  });

  const threadDetailQuery = useQuery({
    queryKey: ['thread', selectedThreadId],
    queryFn: () => api.getThread(selectedThreadId!),
    staleTime: 15_000,
    enabled: !!user && !!selectedThreadId,
  });

  const refreshAll = useCallback(() => {
    void qc.invalidateQueries({ queryKey: ['accounts'] });
    void qc.invalidateQueries({ queryKey: ['unread'] });
    void qc.invalidateQueries({ queryKey: ['threads'] }, { cancelRefetch: false });
    void qc.invalidateQueries({ queryKey: ['ai', 'search'] });
    void qc.invalidateQueries({ queryKey: ['feed'] });
    void qc.invalidateQueries({ queryKey: ['labels'] });
    void qc.invalidateQueries({ queryKey: ['folders'] });
    void qc.invalidateQueries({ queryKey: ['templates'] });
    void qc.invalidateQueries({ queryKey: ['drafts'] });
    void qc.invalidateQueries({ queryKey: ['scheduled'] });
    void qc.invalidateQueries({ queryKey: ['mcp', 'pending'] });
    void qc.invalidateQueries({ queryKey: ['screener'] });
    if (selectedThreadId) {
      void qc.invalidateQueries({ queryKey: ['thread', selectedThreadId] });
    }
  }, [qc, selectedThreadId]);

  const updateReadCaches = useCallback((threadIds: string[], unread: boolean) => {
    const unreadCount = unread ? 1 : 0;
    const mapThread = (thread: ThreadSummary) =>
      typeof thread === 'object' && thread !== null && threadIds.includes(thread.id)
        ? { ...thread, unread_count: unread ? Math.max(thread.unread_count, 1) : 0 }
        : thread;
    qc.setQueriesData<InfiniteData<{ threads: ThreadSummary[] }> | { threads: ThreadSummary[] }>(
      { queryKey: ['threads'] },
      (data) => {
        if (!data || typeof data !== 'object') return data;
        if ('pages' in data && Array.isArray(data.pages)) {
          return {
            ...data,
            pages: data.pages.map((page) => ({
              ...page,
              threads: Array.isArray(page.threads) ? page.threads.map(mapThread) : page.threads,
            })),
          };
        }
        if ('threads' in data && Array.isArray(data.threads)) {
          return {
            ...data,
            threads: data.threads.map(mapThread),
          };
        }
        return data;
      },
    );
    qc.setQueriesData<{ hits: SearchHit[] }>({ queryKey: ['ai', 'search'] }, (data) =>
      data && Array.isArray(data.hits)
        ? {
            ...data,
            hits: data.hits.map((hit) =>
              threadIds.includes(hit.thread_id) && hit.otp_code
                ? { ...hit, unread_count: unreadCount }
                : hit,
            ),
          }
        : data,
    );
  }, [qc]);

  const copyOTP = useCallback(async (threadId: string, code: string, unread: boolean) => {
    try {
      await copyText(code);
    } catch {
      toast.danger(t('mail:otp.copyFailed'));
      return false;
    }
    if (unread) {
      void api.batchUpdateThreads([threadId], 'mark_read').then(() => {
        updateReadCaches([threadId], false);
        refreshAll();
      }).catch((error: unknown) => {
        console.error('mark_read after copying OTP', { threadId, error });
        toast.danger(t('mail:otp.markReadFailed'));
      });
    }
    return true;
  }, [refreshAll, t, updateReadCaches]);

  const pushUndoItem = useCallback((item: UndoToastItem) => {
    setUndoItems((prev) => [...prev.slice(-2), item]);
  }, []);

  const handleDismissUndo = useCallback((id: string) => {
    setUndoItems((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const handleUndoExpired = useCallback(
    (item: UndoToastItem) => {
      setUndoItems((prev) => prev.filter((x) => x.id !== item.id));
      if (item.kind === 'send') {
        refreshAll();
      }
    },
    [refreshAll],
  );

  const handleUndoQueued = useCallback(
    (payload: UndoQueuedPayload) => {
      const expiresMs = new Date(payload.undoExpiresAt).getTime();
      const now = Date.now();
      const effectiveExpires = Number.isNaN(expiresMs) || expiresMs <= now ? now + 8000 : expiresMs;
      const totalMs = Math.max(1000, effectiveExpires - now);
      pushUndoItem({
        id: `send:${payload.undoToken}`,
        kind: 'send',
        undoToken: payload.undoToken,
        expiresAt: effectiveExpires,
        totalMs,
        draftId: payload.draftId,
        subject: payload.subject,
      });
    },
    [pushUndoItem],
  );

  const handleCancelUndoSend = useCallback(
    async (item: Extract<UndoToastItem, { kind: 'send' }>) => {
      try {
        const res = await mailUxApi.cancelUndoSend(item.undoToken);
        setUndoItems((prev) => prev.filter((x) => x.id !== item.id));
        const draftId = res.draft_id || item.draftId;
        toast.success(t('mail:app.sendUndone'));
        refreshAll();
        if (draftId) {
          try {
            const draftsRes = await api.listDrafts();
            const found = draftsRes.drafts.find((d) => d.id === draftId);
            if (found) {
              openCompose(found, null);
            }
          } catch {
            // Draft still saved in drafts folder
          }
        }
      } catch (err) {
        setUndoItems((prev) => prev.filter((x) => x.id !== item.id));
        toast.warning(err instanceof Error ? err.message : t('mail:app.undoExpired'));
        refreshAll();
      }
    },
    [openCompose, refreshAll, t],
  );

  // [4.1 P0 + 5.3 P1 + 2.8 前端侧] SSE 实时监听（含 ai.classify_progress、断线重连补拉、外部/AI 归档撤销提示）
  useEffect(() => {
    if (!user) return;
    return subscribeEvents(
      (type, rawData) => {
        if (type === 'billing.updated') {
          void qc.invalidateQueries({ queryKey: ['billing'] });
          void qc.invalidateQueries({ queryKey: ['my-ai-config'] });
          return;
        }
        if (type === 'billing.expiry_notice') {
          const ev = (rawData && typeof rawData === 'object' ? rawData : {}) as {
            plan_id?: string;
            days_left?: number;
          };
          void qc.invalidateQueries({ queryKey: ['billing'] });
          toast.warning(
            t('mail:app.billingExpiryNoticeToast', {
              plan: (ev.plan_id || 'pro').toUpperCase(),
              days: ev.days_left ?? 1,
            }),
            billingEnabled
              ? {
                  actionProps: {
                    children: t('mail:billingUpgrade.upgradeOrTopUpCta'),
                    onPress: () => navigate('/billing'),
                  },
                }
              : undefined,
          );
          return;
        }
        if (type === 'ai.reindex_progress') {
          void qc.invalidateQueries({ queryKey: ['admin', 'ai', 'embeddings'] });
          void qc.invalidateQueries({ queryKey: ['ai', 'status'] });
          return;
        }
        if (type === 'ai.classify_progress' || type === 'ai.classified') {
          void qc.invalidateQueries({ queryKey: ['ai', 'status'] });
          void qc.invalidateQueries({ queryKey: ['threads'] }, { cancelRefetch: false });
          return;
        }
        if (type === 'ai.digest_ready') {
          void qc.invalidateQueries({ queryKey: ['ai', 'digests'] });
          return;
        }
        if (type === 'mcp.pending_action') {
          void qc.invalidateQueries({ queryKey: ['mcp', 'pending'] });
          sendDesktopNotification({
            title: 'Bryfo',
            body: t('mail:app.mcpPendingToast'),
            tag: 'mcp-pending',
            url: '/mail?mcp_approval=1',
          });
          toast.warning(t('mail:app.mcpPendingToast'), {
            actionProps: {
              children: t('mail:app.mcpReviewBtn'),
              onPress: openMcpModal,
            },
          });
          return;
        }
        if (type === 'mail.new') {
          const envelope = rawData as {
            payload?: { count?: unknown; imported?: unknown; backfill?: unknown; thread_id?: unknown };
            count?: unknown;
            imported?: unknown;
            backfill?: unknown;
            thread_id?: unknown;
          } | null;
          const ev = envelope?.payload ?? envelope ?? {};
          const count = typeof ev.count === 'number' ? ev.count : 0;
          if (!ev.imported && !ev.backfill && (count > 0 || typeof ev.thread_id === 'string')) {
            const targetUrl =
              typeof ev.thread_id === 'string' && ev.thread_id
                ? `/mail?thread=${encodeURIComponent(ev.thread_id)}`
                : '/mail';
            sendDesktopNotification({
              title: 'Bryfo',
              body:
                count > 1
                  ? t('mail:app.newMailNotifyCount', { count })
                  : t('mail:app.newMailNotifySingle'),
              tag: typeof ev.thread_id === 'string' ? `mail-${ev.thread_id}` : 'mail-new',
              url: targetUrl,
            });
          }
          refreshAll();
          return;
        }
        if (type === 'mail.otp') {
          const envelope = rawData as { payload?: { thread_id?: unknown; otp_code?: unknown } } | null;
          const { thread_id: threadId, otp_code: code } = envelope?.payload ?? {};
          if (typeof threadId !== 'string' || typeof code !== 'string' || !/^[A-Z0-9]{4,8}$/.test(code)) return;
          const now = Date.now();
          const recent = recentOTPsRef.current;
          for (const [key, seenAt] of recent) {
            if (now - seenAt >= 15 * 60_000) recent.delete(key);
          }
          const key = `${user.id}:${threadId}:${code}`;
          if (recent.has(key)) return;
          recent.set(key, now);
          void qc.invalidateQueries({ queryKey: ['threads'] }, { cancelRefetch: false });
          void qc.invalidateQueries({ queryKey: ['ai', 'search'] });
          sendDesktopNotification({
            title: t('mail:otp.arrived'),
            body: code,
            tag: `mail-otp-${threadId}`,
            url: `/mail?thread=${encodeURIComponent(threadId)}`,
          });
          const id = toast(t('mail:otp.arrived'), {
            description: code,
            timeout: 10_000,
            actionProps: {
              children: t('mail:otp.copy'),
              onPress: async () => {
                if (await copyOTP(threadId, code, true)) {
                  toast.close(id);
                  toast.success(t('mail:otp.copied'));
                }
              },
            },
          });
          return;
        }
        if (type === 'mail.send_failed') {
          const ev = (rawData && typeof rawData === 'object' ? rawData : {}) as {
            draft_id?: string;
            message_id?: string;
            thread_id?: string;
            subject?: string;
            error?: string;
          };
          const subj = ev.subject?.trim() || t('mail:ai.noSubject');
          const reason = ev.error?.trim() || t('mail:compose.sendFailed');
          const targetDraftId = ev.draft_id || ev.message_id;
          toast.danger(t('mail:app.sendFailedToast', { subject: subj, error: reason }), {
            actionProps: targetDraftId
              ? {
                  children: t('mail:threadView.resumeFailedDraftBtn'),
                  onPress: () => {
                    void api
                      .listDrafts()
                      .then((res) => {
                        qc.setQueryData(['drafts'], res);
                        const found = res.drafts.find((d) => d.id === targetDraftId);
                        if (found) {
                          openCompose(found, null);
                        }
                      })
                      .catch(() => {
                        // ignore
                      });
                  },
                }
              : undefined,
          });
          refreshAll();
          return;
        }
        if (type === 'thread.updated' && rawData && typeof rawData === 'object') {
          const ev = rawData as { payload?: { thread_ids?: string[]; action?: string } } & { thread_ids?: string[]; action?: string };
          const threadUpdate = ev.payload ?? ev;
          if (Array.isArray(threadUpdate.thread_ids) && (threadUpdate.action === 'mark_read' || threadUpdate.action === 'mark_unread')) {
            updateReadCaches(threadUpdate.thread_ids, threadUpdate.action === 'mark_unread');
          }
          if (
            (threadUpdate.action === 'archive' || threadUpdate.action === 'trash') &&
            Array.isArray(threadUpdate.thread_ids) &&
            threadUpdate.thread_ids.length > 0
          ) {
            const actionKey = `${threadUpdate.action}:${threadUpdate.thread_ids.toSorted().join(',')}`;
            const localTs = recentLocalActionsRef.current.get(actionKey);
            const isLocalEcho = localTs !== undefined && Date.now() - localTs < 4000;
            if (!isLocalEcho) {
              const targetIds = [...threadUpdate.thread_ids];
              pushUndoItem({
                id: `ext:${actionKey}:${Date.now()}`,
                kind: 'action',
                label:
                  threadUpdate.action === 'archive'
                    ? t('mail:app.extArchivedLabel', { count: targetIds.length })
                    : t('mail:app.extTrashedLabel', { count: targetIds.length }),
                expiresAt: Date.now() + 8000,
                totalMs: 8000,
                onUndo: async () => {
                  await api.batchUpdateThreads(targetIds, 'inbox');
                  toast.success(t('mail:app.undoArchiveRestored'));
                  refreshAll();
                },
              });
            }
          }
        }
        refreshAll();
      },
      {
        onReconnect: () => {
          toast(t('mail:app.sseReconnected'));
          refreshAll();
        },
        onStatusChange: setSseStatus,
      },
    );
  }, [user, qc, refreshAll, pushUndoItem, openCompose, openMcpModal, copyOTP, updateReadCaches, t]);

  // 合并分页并按 thread.id 去重
  const threads = useMemo(() => {
    const pages = threadsQuery.data?.pages ?? [];
    const seen = new Set<string>();
    const merged: ThreadSummary[] = [];
    for (const p of pages) {
      for (const t of p?.threads ?? []) {
        if (!seen.has(t.id)) {
          seen.add(t.id);
          merged.push(t);
        }
      }
    }
    return merged;
  }, [threadsQuery.data]);

  const pendingApprovalCount = (mcpPendingQuery.data?.actions ?? []).filter(
    (a) => a.status === 'pending',
  ).length;

  const handleBatchAction = useCallback(
    async (ids: string[], action: string) => {
      if (ids.length === 0) return;

      // Record local action key to suppress duplicate SSE undo toast
      if (action === 'archive' || action === 'trash' || action === 'spam') {
        const key = `${action}:${ids.toSorted().join(',')}`;
        recentLocalActionsRef.current.set(key, Date.now());
      }

      await api.batchUpdateThreads(ids, action);
      setCheckedIds(new Set());
      if (
        (action === 'archive' || action === 'trash' || action === 'spam' || action === 'delete') &&
        selectedThreadId &&
        ids.includes(selectedThreadId)
      ) {
        setSelectedThreadId(null);
      }

      if (action === 'archive' || action === 'trash' || action === 'spam') {
        const targetIds = [...ids];
        const actionLabel =
          action === 'archive'
            ? t('mail:app.archivedLabel', { count: targetIds.length })
            : action === 'trash'
              ? t('mail:app.trashedLabel', { count: targetIds.length })
              : t('mail:app.spammedLabel', { count: targetIds.length });
        pushUndoItem({
          id: `local:${action}:${Date.now()}`,
          kind: 'action',
          label: actionLabel,
          expiresAt: Date.now() + 7000,
          totalMs: 7000,
          onUndo: async () => {
            await api.batchUpdateThreads(targetIds, 'inbox');
            toast.success(t('mail:app.undoActionRestored'));
            refreshAll();
          },
        });
      }

      refreshAll();
    },
    [refreshAll, selectedThreadId, pushUndoItem, t],
  );

  const handlePermanentDeleteThread = useCallback(
    async (threadId: string) => {
      await mailUxApi.deleteThreadPermanent(threadId);
      if (selectedThreadId === threadId) {
        setSelectedThreadId(null);
      }
      setCheckedIds((prev) => {
        if (!prev.has(threadId)) return prev;
        const next = new Set(prev);
        next.delete(threadId);
        return next;
      });
      toast.success(t('mail:app.permDeletedOne'));
      refreshAll();
    },
    [refreshAll, selectedThreadId, t],
  );

  const handlePermanentDeleteBatch = useCallback(
    async (ids: string[]) => {
      if (ids.length === 0) return;
      if (ids.length === 1) {
        await handlePermanentDeleteThread(ids[0]);
        return;
      }
      await api.batchUpdateThreads(ids, 'delete');
      setCheckedIds(new Set());
      if (selectedThreadId && ids.includes(selectedThreadId)) {
        setSelectedThreadId(null);
      }
      toast.success(t('mail:app.permDeletedMany', { count: ids.length }));
      refreshAll();
    },
    [handlePermanentDeleteThread, refreshAll, selectedThreadId, t],
  );

  const handleSnoozeThread = useCallback(
    async (threadId: string, until: string | null) => {
      await api.snoozeThread(threadId, until);
      if (until && selectedThreadId === threadId && activeFolder === 'inbox') {
        setSelectedThreadId(null);
      }
      toast.success(until ? t('mail:app.snoozedToast') : t('mail:app.unsnoozedToast'));
      refreshAll();
    },
    [activeFolder, refreshAll, selectedThreadId, t],
  );

  const handleSetFollowup = useCallback(
    async (threadId: string, followupAt: string | null) => {
      await mailUxApi.setThreadFollowup(threadId, followupAt);
      toast.success(
        followupAt
          ? t('mail:threadView.followupSetToast')
          : t('mail:threadView.followupClearedToast'),
      );
      refreshAll();
    },
    [refreshAll, t],
  );

  const handleToggleLabel = useCallback(
    async (threadId: string, labelId: string, hasLabel: boolean) => {
      if (hasLabel) {
        await api.removeThreadLabel(threadId, labelId);
      } else {
        await api.addThreadLabel(threadId, labelId);
      }
      refreshAll();
    },
    [refreshAll],
  );

  const handleSelectThread = useCallback(
    (th: ThreadSummary) => {
      setSelectedThreadId(th.id);
      if (th.unread_count > 0) {
        void api.batchUpdateThreads([th.id], 'mark_read').then(refreshAll);
      }
      if (activeFolder === 'drafts') {
        const cachedDrafts = qc.getQueryData<{ drafts: Draft[] }>(['drafts'])?.drafts ?? [];
        const matched =
          cachedDrafts.find((d) => d.thread_id === th.id && d.send_status === 'failed') ??
          cachedDrafts.find((d) => d.thread_id === th.id);
        if (matched) {
          openCompose(matched, null);
        } else {
          void api
            .listDrafts()
            .then((res) => {
              qc.setQueryData(['drafts'], res);
              const found =
                res.drafts.find((d) => d.thread_id === th.id && d.send_status === 'failed') ??
                res.drafts.find((d) => d.thread_id === th.id);
              if (found) {
                openCompose(found, null);
              }
            })
            .catch(() => {
              // ThreadView remains selected for reading
            });
        }
      }
    },
    [activeFolder, openCompose, qc, refreshAll],
  );

  const handleSelectThreadById = useCallback((threadId: string) => {
    setSelectedThreadId(threadId);
  }, []);

  const handleToggleSidebar = useCallback(() => {
    if (window.matchMedia('(min-width: 768px)').matches) {
      setDesktopSidebarOpen((v) => !v);
    } else {
      setMobileSidebarOpen((v) => !v);
    }
  }, []);

  const handleTriggerClassify = useCallback(async () => {
    setClassifying(true);
    try {
      const res = await api.classifyHistory(false);
      await qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      if (res.queued === 0) {
        toast(t('mail:app.classifyEmpty'));
      } else {
        toast.success(t('mail:app.classifyStarted', { count: res.queued }));
      }
      } catch (err) {
        showErrorToast(err, t('mail:app.classifyFailed'));
      } finally {
      setClassifying(false);
    }
  }, [qc, t]);

  const accounts = accountsQuery.data?.accounts ?? [];
  const labels = labelsQuery.data?.labels ?? [];
  const customFolders = foldersQuery.data?.folders ?? [];
  const templates = templatesQuery.data?.templates ?? [];
  const drafts = draftsQuery.data?.drafts ?? [];

  const backfillAccountId =
    activeScope !== 'all' ? activeScope : accounts.length === 1 ? accounts[0].id : null;

  const handleBackfill = useCallback(
    async (folderRole: string) => {
      if (!backfillAccountId || backfilling) return;
      setBackfilling(true);
      setBackfillQuotaError(null);
      try {
        const res = await mailUxApi.backfillAccountRole(backfillAccountId, folderRole, false);
        const fetched = res.fetched ?? 0;
        const hasMore = Boolean(res.has_more);
        setBackfillNotice({ fetched, hasMore, folderRole: res.folder_role ?? folderRole });
        toast.success(
          fetched > 0
            ? hasMore
              ? t('mail:app.backfillFetchedMore', { count: fetched })
              : t('mail:app.backfillFetchedDone', { count: fetched })
            : hasMore
              ? t('mail:app.backfillNoneMore')
              : t('mail:app.backfillNoneDone'),
        );
        refreshAll();
      } catch (err) {
        if (err instanceof ApiError && err.code === 'BACKFILL_QUOTA_EXCEEDED') {
          setBackfillQuotaError(err.message);
          toast.warning(err.message, {
            actionProps: billingEnabled
              ? {
                  children: t('mail:billingUpgrade.upgradeOrTopUpCta'),
                  onPress: () => navigate('/billing'),
                }
              : undefined,
          });
        } else {
          showErrorToast(err, t('mail:app.backfillFailed'));
        }
      } finally {
        setBackfilling(false);
      }
    },
    [backfillAccountId, backfilling, billingEnabled, navigate, refreshAll, t],
  );

  // 全局快捷键（⌘K 命令面板 · ⌘B 侧边栏 · ⌘J AI 助手 · C 写信 · J/K 切换 · E 归档 · S 星标）
  useEffect(() => {
    if (!user) return;
    function onKeyDown(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        toggleCommandPalette();
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'j') {
        e.preventDefault();
        toggleAISidebar();
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'b') {
        e.preventDefault();
        handleToggleSidebar();
        return;
      }

      const tag = (e.target as HTMLElement | null)?.tagName;
      const editable = (e.target as HTMLElement | null)?.isContentEditable;
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || editable) return;
      if (composeOpen || addAccountOpen || subscriptionsOpen || commandOpen || settingsOpen || mcpModalOpen) return;

      if (e.key === '?') {
        e.preventDefault();
        setShortcutsOpen((v) => !v);
        return;
      }
      if (shortcutsOpen) return;

      const key = e.key.toLowerCase();
      if (key === 'c') {
        e.preventDefault();
        openCompose(null, null);
      } else if (key === '/') {
        e.preventDefault();
        document.getElementById('bryfo-search-input')?.focus();
      } else if (key === 'j' || key === 'k') {
        if (activeFolder === 'feed' || activeFolder === 'digests') return;
        if (threads.length === 0) return;
        e.preventDefault();
        const idx = threads.findIndex((t) => t.id === selectedThreadId);
        const nextIdx =
          key === 'j'
            ? Math.min(threads.length - 1, idx + 1)
            : Math.max(0, idx <= 0 ? 0 : idx - 1);
        handleSelectThread(threads[nextIdx]);
      } else if (key === 'e' && selectedThreadId) {
        e.preventDefault();
        void handleBatchAction([selectedThreadId], 'archive');
      } else if (key === 's' && selectedThreadId) {
        e.preventDefault();
        const cur = threads.find((t) => t.id === selectedThreadId);
        void handleBatchAction([selectedThreadId], cur?.is_starred ? 'unstar' : 'star');
      }
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    user,
    activeFolder,
    threads,
    selectedThreadId,
    composeOpen,
    addAccountOpen,
    subscriptionsOpen,
    commandOpen,
    settingsOpen,
    mcpModalOpen,
    shortcutsOpen,
    handleToggleSidebar,
    handleSelectThread,
    handleBatchAction,
    openCompose,
    toggleAISidebar,
    toggleCommandPalette,
  ]);

  const [isDesktop, setIsDesktop] = useState(() =>
    typeof window !== 'undefined' ? window.matchMedia('(min-width: 1024px)').matches : true,
  );

  useEffect(() => {
    const mq = window.matchMedia('(min-width: 1024px)');
    const onChange = () => setIsDesktop(mq.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);

  const activeLang = i18n.resolvedLanguage || i18n.language || 'en';
  useEffect(() => {
    syncNativeAppearance({ skin, resolvedTheme, lang: activeLang });
  }, [skin, resolvedTheme, activeLang]);

  const mobileBackHandlerRef = useRef<() => boolean>(() => false);
  mobileBackHandlerRef.current = () => {
    if (composeOpen) {
      setComposeOpen(false);
      setEditingDraft(null);
      setComposePrefill(null);
      return true;
    }
    if (settingsOpen) {
      setSettingsOpen(false);
      return true;
    }
    if (addAccountOpen) {
      setAddAccountOpen(false);
      return true;
    }
    if (aiSidebarOpen) {
      setAiSidebarOpen(false);
      return true;
    }
    if (mobileSidebarOpen) {
      setMobileSidebarOpen(false);
      return true;
    }
    if (commandOpen) {
      setCommandOpen(false);
      return true;
    }
    if (subscriptionsOpen) {
      setSubscriptionsOpen(false);
      return true;
    }
    if (mcpModalOpen) {
      setMcpModalOpen(false);
      return true;
    }
    if (shortcutsOpen) {
      setShortcutsOpen(false);
      return true;
    }
    if (!isDesktop && selectedThreadId) {
      setSelectedThreadId(null);
      return true;
    }
    return false;
  };

  useEffect(() => {
    return registerMobileBackHandler(() => mobileBackHandlerRef.current());
  }, []);

  const layoutMain = useDefaultLayout({
    id: 'bryfo-workspace-main-v1',
    panelIds: ['thread-list', 'thread-view'],
    storage: typeof window !== 'undefined' ? window.localStorage : undefined,
  });

  const layoutWithAI = useDefaultLayout({
    id: 'bryfo-workspace-ai-v1',
    panelIds: ['thread-list', 'thread-view', 'ai-sidebar'],
    storage: typeof window !== 'undefined' ? window.localStorage : undefined,
  });

  const selectedThreadIndex = selectedThreadId
    ? threads.findIndex((t) => t.id === selectedThreadId)
    : -1;

  const handleSelectPrevThread = useCallback(() => {
    if (selectedThreadIndex > 0) {
      handleSelectThread(threads[selectedThreadIndex - 1]);
    }
  }, [handleSelectThread, selectedThreadIndex, threads]);

  const handleSelectNextThread = useCallback(() => {
    if (selectedThreadIndex >= 0 && selectedThreadIndex < threads.length - 1) {
      handleSelectThread(threads[selectedThreadIndex + 1]);
    }
  }, [handleSelectThread, selectedThreadIndex, threads]);

  const handleFilterBySender = useCallback((email: string) => {
    setSearchQuery(`from:${email}`);
  }, []);

  const handleToggleDesktopSidebar = useCallback(() => {
    setDesktopSidebarOpen((v) => !v);
  }, []);

  const handleSelectScope = useCallback(
    (scope: string) => {
      setActiveScope(scope);
      if (activeFolderId && scope !== 'all') {
        const curFolder = customFolders.find((f) => f.id === activeFolderId);
        if (curFolder && curFolder.account_id !== scope) {
          setActiveFolderId('');
          setActiveFolder('inbox');
        }
      }
      startTransition(() => {
        setSelectedThreadId(null);
        setCheckedIds(new Set());
      });
    },
    [activeFolderId, customFolders],
  );

  const handleSelectFolder = useCallback((folder: FolderKey) => {
    setActiveFolderId('');
    setActiveFolder(folder);
    startTransition(() => {
      setSelectedThreadId(null);
      setCheckedIds(new Set());
    });
  }, []);

  const handleSelectCustomFolder = useCallback((folderId: string) => {
    setActiveFolderId(folderId);
    if (folderId) {
      setActiveLabelId(null);
      setActiveFolder('all');
    }
    startTransition(() => {
      setSelectedThreadId(null);
      setCheckedIds(new Set());
    });
  }, []);

  const handleSelectLabel = useCallback((labelId: string | null) => {
    if (labelId) {
      setActiveFolderId('');
    }
    setActiveLabelId(labelId);
    startTransition(() => {
      setSelectedThreadId(null);
    });
  }, []);

  const handleComposeEmpty = useCallback(() => openCompose(null, null), [openCompose]);
  const handleOpenComposeMailto = useCallback(
    (mailtoUri: string, accountId?: string) => {
      const stripped = mailtoUri.replace(/^mailto:/i, '');
      const qIdx = stripped.indexOf('?');
      const addr = (qIdx >= 0 ? stripped.slice(0, qIdx) : stripped).trim();
      const sp = new URLSearchParams(qIdx >= 0 ? stripped.slice(qIdx + 1) : '');
      openCompose(null, {
        account_id: accountId,
        to: addr ? [decodeURIComponent(addr)] : [],
        subject: sp.get('subject') || undefined,
        body_text: sp.get('body') || undefined,
      });
    },
    [openCompose],
  );
  const handleSyncAccount = useCallback((id: string) => {
    void api.syncAccount(id).then(refreshAll).catch((err) => showErrorToast(err));
  }, [refreshAll]);
  const handleToggleAINoArg = useCallback(() => toggleAISidebar(), [toggleAISidebar]);
  const handleOpenMCPApprovals = openMcpModal;
  const handleOpenSettingsAccounts = useCallback(() => openSettings('accounts'), [openSettings]);
  const handleOpenAccount = useCallback(() => navigate('/account'), [navigate]);
  const handleOpenBilling = useCallback(() => navigate('/account/subscription'), [navigate]);
  const handleOpenAdmin = useCallback(() => navigate('/admin'), [navigate]);
  const handleLogout = useCallback(() => {
    void api
      .logout()
      .catch(() => {
        // 即使网络异常或会话已失效，前端仍清理本地登录态并跳转登录页
      })
      .finally(() => {
        clearStepUpToken();
        // 先更新活跃的 ['auth', 'me'] 缓存通知已挂载的 meQuery 观察者，再移除其余业务缓存，
        // 避免 TanStack Query v5 qc.clear() 拆除观察者导致点击退出后停留在收件箱
        qc.setQueryData(['auth', 'me'], null);
        qc.removeQueries({
          predicate: (query) => !(query.queryKey[0] === 'auth' && query.queryKey[1] === 'me'),
        });
        setSelectedThreadId(null);
        setCheckedIds(new Set());
        setMobileSidebarOpen(false);
        setSettingsOpen(false);
        navigate('/auth/login', { replace: true });
      });
  }, [qc, navigate]);

  if (meQuery.isLoading) {
    return (
      <div className="flex h-screen items-center justify-center bg-background">
        <Spinner size="md" />
      </div>
    );
  }

  if (!user) {
    return (
      <Suspense
        fallback={
          <div className="flex h-screen items-center justify-center bg-background">
            <Spinner size="md" />
          </div>
        }
      >
        <AuthPage
          onSuccess={(u) => {
            qc.setQueryData(['auth', 'me'], { user: u });
          }}
        />
      </Suspense>
    );
  }

  const syncingAccounts = accounts.filter((a) => a.sync_status === 'syncing');
  const syncingText =
    syncingAccounts.length > 0
      ? t('common:app.syncingAccounts', {
          emails: syncingAccounts.map((a) => a.email).join(', '),
        })
      : null;

  const threadListNode = (
    <ThreadList
      resizable={isDesktop}
      threads={threads}
      threadsManagedByParent
      loading={threadsQuery.isFetching && !threadsQuery.isFetchingNextPage}
      hasMore={Boolean(threadsQuery.hasNextPage)}
      loadingMore={threadsQuery.isFetchingNextPage}
      syncingText={syncingText}
      sseStatus={sseStatus}
      activeFolder={activeFolder}
      folderId={activeFolderId || undefined}
      customFolders={customFolders}
      accounts={accounts}
      activeCategory={activeCategory}
      activeScope={activeScope}
      selectedThreadId={selectedThreadId}
      checkedIds={checkedIds}
      searchQuery={searchQuery}
      showAccountBadge={activeScope === 'all' && accounts.length > 1}
      pendingApprovalCount={pendingApprovalCount}
      aiSidebarOpen={aiSidebarOpen}
      desktopSidebarOpen={desktopSidebarOpen}
      aiStatus={aiStatusQuery.data}
      isAdmin={user.role === 'admin' && !isLocalMode}
      billingEnabled={billingEnabled}
      classifying={classifying}
      backfilling={backfilling}
      backfillNotice={backfillNotice}
      backfillQuotaError={backfillQuotaError}
      onDismissBackfillQuotaError={() => setBackfillQuotaError(null)}
      onOpenBilling={billingEnabled ? handleOpenBilling : undefined}
      onCategoryChange={(cat) => {
        setActiveCategory(cat);
        setSelectedThreadId(null);
      }}
      onSearchChange={setSearchQuery}
      onSelectThread={handleSelectThread}
      onSelectThreadById={handleSelectThreadById}
      onCopyOTP={copyOTP}
      onToggleCheck={(id) =>
        setCheckedIds((prev) => {
          const next = new Set(prev);
          if (next.has(id)) next.delete(id);
          else next.add(id);
          return next;
        })
      }
      onClearChecked={() => setCheckedIds(new Set())}
      onBatchAction={(ids, action) => void handleBatchAction(ids, action)}
      onPermanentDeleteBatch={handlePermanentDeleteBatch}
      onQuickSnooze={(id) => {
        const d = new Date();
        d.setDate(d.getDate() + 1);
        d.setHours(9, 0, 0, 0);
        void handleSnoozeThread(id, d.toISOString());
      }}
      onLoadMore={() => {
        if (threadsQuery.hasNextPage && !threadsQuery.isFetchingNextPage) {
          void threadsQuery.fetchNextPage();
        }
      }}
      onBackfill={backfillAccountId ? (role) => void handleBackfill(role) : undefined}
      onRefresh={() => {
        void Promise.all(accounts.map((acc) => api.syncAccount(acc.id)))
          .then(refreshAll)
          .catch((err) => showErrorToast(err));
      }}
      onOpenCommand={() => toggleCommandPalette(true)}
      onToggleSidebar={handleToggleSidebar}
      onToggleAI={() => toggleAISidebar()}
      onOpenMCPApprovals={openMcpModal}
      onOpenAISettings={() => (user.role === 'admin' && !isLocalMode ? navigate('/admin/ai') : openSettings('my_ai'))}
      onOpenBYOKSettings={() => openSettings('my_ai')}
      onTriggerClassify={() => void handleTriggerClassify()}
      onCompose={() => openCompose(null, null)}
      onAddAccount={openAddAccount}
      onOpenSettings={handleOpenSettingsAccounts}
      screenerCount={unreadQuery.data?.screener_count ?? 0}
      onOpenScreener={() => handleSelectFolder('screener')}
      onOpenRulesSettings={() => openSettings('rules')}
    />
  );

  const threadViewNode = (
    <ThreadView
      detail={threadDetailQuery.data ?? null}
      loading={threadDetailQuery.isLoading && !!selectedThreadId}
      accounts={accounts}
      labels={labels}
      templates={templates}
      drafts={drafts}
      billingEnabled={billingEnabled}
      backfillQuotaError={backfillQuotaError}
      onDismissBackfillQuotaError={() => setBackfillQuotaError(null)}
      onOpenBilling={billingEnabled ? handleOpenBilling : undefined}
      desktopSidebarOpen={desktopSidebarOpen}
      dismissOverlaysSignal={dismissThreadOverlaysSignal}
      threadIndex={selectedThreadIndex}
      threadTotal={threads.length}
      onSelectPrevThread={selectedThreadIndex > 0 ? handleSelectPrevThread : undefined}
      onSelectNextThread={
        selectedThreadIndex >= 0 && selectedThreadIndex < threads.length - 1
          ? handleSelectNextThread
          : undefined
      }
      onFilterBySender={handleFilterBySender}
      onToggleSidebar={handleToggleSidebar}
      onBack={() => setSelectedThreadId(null)}
      onAction={(action) => {
        if (selectedThreadId) {
          void handleBatchAction([selectedThreadId], action);
        }
      }}
      onPermanentDelete={handlePermanentDeleteThread}
      onSnooze={handleSnoozeThread}
      onSetFollowup={handleSetFollowup}
      onToggleLabel={handleToggleLabel}
      onAskAI={() => toggleAISidebar(true)}
      onOpenComposePrefill={(prefill) => openCompose(null, prefill)}
      onOpenDraft={(draft) => openCompose(draft, null)}
      onReplySend={async (payload) => {
        const res = await api.sendEmail(payload);
        if (res.status === 'queued' && res.undo_token && res.undo_expires_at) {
          handleUndoQueued({
            undoToken: res.undo_token,
            undoExpiresAt: res.undo_expires_at,
            draftId: res.draft_id,
            subject: payload.subject,
          });
        } else {
          toast.success(t('mail:app.replySent'));
        }
        refreshAll();
        return res;
      }}
    />
  );

  const aiSidebarNode = aiSidebarMounted ? (
    <ErrorBoundary variant="inline" onReset={() => setAiSidebarOpen(false)}>
      <Suspense
        fallback={
          <div className="flex h-full items-center justify-center bg-background">
            <Spinner size="sm" />
          </div>
        }
      >
        <AISidebar
          open={aiSidebarOpen}
          embedded={isDesktop}
          selectedThreadId={selectedThreadId}
          selectedThreadSubject={threadDetailQuery.data?.thread.subject}
          isAdmin={user.role === 'admin' && !isLocalMode}
          billingEnabled={billingEnabled}
          onClose={() => setAiSidebarOpen(false)}
          onOpenAISettings={() => (user.role === 'admin' && !isLocalMode ? navigate('/admin/ai') : openSettings('my_ai'))}
          onOpenBYOKSettings={() => openSettings('my_ai')}
          onOpenBilling={billingEnabled ? handleOpenBilling : undefined}
        />
      </Suspense>
    </ErrorBoundary>
  ) : null;

  const shortcutItems = [
    { keys: ['⌘', 'K'], label: t('common:shortcuts.commandPalette') },
    { keys: ['⌘', 'J'], label: t('common:shortcuts.toggleAI') },
    { keys: ['⌘', 'B'], label: t('common:shortcuts.toggleSidebar') },
    { keys: ['C'], label: t('common:shortcuts.compose') },
    { keys: ['/'], label: t('common:shortcuts.focusSearch') },
    { keys: ['J', 'K'], label: t('common:shortcuts.nextPrevThread') },
    { keys: ['E'], label: t('common:shortcuts.archiveThread') },
    { keys: ['S'], label: t('common:shortcuts.starThread') },
    { keys: ['⌘', '↵'], label: t('common:shortcuts.sendReply') },
    { keys: ['?'], label: t('common:shortcuts.openHelp') },
  ];

  return (
    <div
      data-network-status={isOnline ? 'online' : 'offline'}
      className="bryfo-safe-area-shell flex h-dvh w-screen flex-col overflow-hidden bg-background text-foreground"
    >
      <a
        href="#main-content"
        className="no-print sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-[100020] focus:rounded-xl focus:border focus:border-border focus:bg-surface focus:px-3 focus:py-2 focus:text-xs focus:font-semibold focus:text-foreground focus:shadow-surface"
      >
        {t('common:a11y.skipToMain')}
      </a>

      {emergencyReadOnly && (
        <div
          role="alert"
          className="no-print flex flex-wrap items-center justify-between gap-2 border-b border-danger/30 bg-danger/10 px-4 py-2 text-xs text-danger"
        >
          <div className="flex flex-wrap items-center gap-2">
            <Chip size="sm" variant="soft" color="danger">
              {t('mail:app.emergencyReadOnlyBadge')}
            </Chip>
            <span className="font-medium">{t('mail:app.emergencyReadOnlyBanner')}</span>
          </div>
          {user.role === 'admin' && !isLocalMode && (
            <Button
              size="sm"
              variant="danger-soft"
              className="h-6 px-2.5 text-[11px]"
              onPress={() => navigate('/admin/security')}
            >
              {t('mail:app.manageSecurityPolicy')}
            </Button>
          )}
        </div>
      )}

      {maintenanceBanner && dismissedBannerText !== maintenanceBanner && (
        <div
          role="status"
          aria-live="polite"
          className="no-print flex flex-wrap items-center justify-between gap-2 border-b border-accent/30 bg-accent/10 px-4 py-2 text-xs text-foreground"
        >
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            <Chip size="sm" variant="soft" color="accent">
              {t('mail:app.maintenanceBannerBadge')}
            </Chip>
            <span className="font-medium break-words">{maintenanceBanner}</span>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {user.role === 'admin' && !isLocalMode && (
              <Button
                size="sm"
                variant="secondary"
                className="h-6 px-2.5 text-[11px]"
                onPress={() => navigate('/admin/security')}
              >
                {t('mail:app.manageSecurityPolicy')}
              </Button>
            )}
            <CloseButton
              aria-label={t('common:close')}
              onPress={() => setDismissedBannerText(maintenanceBanner)}
            />
          </div>
        </div>
      )}

      {(!isOnline || onlineRestoredNotice) && (
        <div
          role="status"
          aria-live="polite"
          className="no-print flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-secondary px-4 py-1.5 text-xs"
        >
          <div className="flex flex-wrap items-center gap-2">
            {!isOnline && (
              <>
                <Chip size="sm" variant="soft" color="warning">
                  {t('common:pwa.networkOffline')}
                </Chip>
                <span className="text-warning">{t('common:pwa.offlineBanner')}</span>
              </>
            )}
            {isOnline && onlineRestoredNotice && (
              <Chip size="sm" variant="soft" color="success">
                {t('common:pwa.onlineRestored')}
              </Chip>
            )}
          </div>
        </div>
      )}

      <div className="flex min-h-0 flex-1 overflow-hidden">
        <Sidebar
          user={user}
          accounts={accounts}
          unread={unreadQuery.data}
          labels={labels}
          customFolders={customFolders}
          activeScope={activeScope}
          activeFolder={activeFolder}
          activeFolderId={activeFolderId}
          activeLabelId={activeLabelId}
          pendingApprovalCount={pendingApprovalCount}
          aiSidebarOpen={aiSidebarOpen}
          desktopOpen={desktopSidebarOpen}
          mobileOpen={mobileSidebarOpen}
          onToggleDesktop={handleToggleDesktopSidebar}
          onMobileOpenChange={handleMobileSidebarOpenChange}
          onSelectScope={handleSelectScope}
          onSelectFolder={handleSelectFolder}
          onSelectCustomFolder={handleSelectCustomFolder}
          onSelectLabel={handleSelectLabel}
          onCompose={handleComposeEmpty}
          onAddAccount={openAddAccount}
          onSyncAccount={handleSyncAccount}
          onToggleAI={handleToggleAINoArg}
          onOpenMCPApprovals={handleOpenMCPApprovals}
          onOpenSubscriptions={openSubscriptions}
          onOpenSettings={handleOpenSettingsAccounts}
          isLocalMode={isLocalMode}
          onOpenAccount={handleOpenAccount}
          onOpenBilling={billingEnabled ? handleOpenBilling : undefined}
          onOpenAdmin={user.role === 'admin' && !isLocalMode ? handleOpenAdmin : undefined}
          onLogout={isLocalMode ? undefined : handleLogout}
        />

        <main id="main-content" tabIndex={-1} className="flex h-full min-w-0 flex-1 outline-none">
          {activeFolder === 'feed' || activeFolder === 'digests' ? (
            <div className="flex h-full min-w-0 flex-1 overflow-hidden">
              {selectedThreadId ? (
                <div className="flex h-full min-w-0 flex-1 overflow-hidden">{threadViewNode}</div>
              ) : (
                <ErrorBoundary
                  variant="inline"
                  resetKey={`${activeFolder}:${activeScope}`}
                  onReset={() => handleSelectFolder('inbox')}
                >
                  <Suspense
                    fallback={
                      <div className="flex h-full min-w-0 flex-1 items-center justify-center bg-background">
                        <Spinner size="md" />
                      </div>
                    }
                  >
                    {activeFolder === 'feed' ? (
                      <FeedView
                        activeScope={activeScope}
                        desktopSidebarOpen={desktopSidebarOpen}
                        onToggleSidebar={handleToggleSidebar}
                        onOpenThread={handleSelectThreadById}
                        onOpenComposeMailto={handleOpenComposeMailto}
                        onChanged={refreshAll}
                      />
                    ) : (
                      <DigestsView
                        desktopSidebarOpen={desktopSidebarOpen}
                        billingEnabled={billingEnabled}
                        onToggleSidebar={handleToggleSidebar}
                        onOpenThread={handleSelectThreadById}
                        onOpenAISettings={() => openSettings('my_ai')}
                        onOpenBilling={billingEnabled ? handleOpenBilling : undefined}
                        onChanged={refreshAll}
                      />
                    )}
                  </Suspense>
                </ErrorBoundary>
              )}

              {isDesktop ? (
                aiSidebarOpen && (
                  <div className="no-print h-full w-[372px] shrink-0 overflow-hidden border-l border-border">
                    {aiSidebarNode}
                  </div>
                )
              ) : (
                aiSidebarNode
              )}
            </div>
          ) : isDesktop ? (
            <Group
              key={aiSidebarOpen ? 'ws-ai' : 'ws-main'}
              orientation="horizontal"
              defaultLayout={aiSidebarOpen ? layoutWithAI.defaultLayout : layoutMain.defaultLayout}
              onLayoutChanged={
                aiSidebarOpen ? layoutWithAI.onLayoutChanged : layoutMain.onLayoutChanged
              }
              className="h-full min-w-0 flex-1"
            >
              <Panel
                id="thread-list"
                defaultSize={360}
                minSize={270}
                maxSize={540}
                style={{ overflow: 'hidden' }}
                className="no-print h-full min-w-0"
              >
                {threadListNode}
              </Panel>
              <ResizableHandle ariaLabel={t('common:app.resizeThreadList')} className="no-print" />
              <Panel id="thread-view" minSize={380} style={{ overflow: 'hidden' }} className="h-full min-w-0">
                {threadViewNode}
              </Panel>
              {aiSidebarOpen && (
                <>
                  <ResizableHandle ariaLabel={t('common:app.resizeAiSidebar')} className="no-print" />
                  <Panel
                    id="ai-sidebar"
                    defaultSize={372}
                    minSize={300}
                    maxSize={580}
                    style={{ overflow: 'hidden' }}
                    className="no-print h-full min-w-0"
                  >
                    {aiSidebarNode}
                  </Panel>
                </>
              )}
            </Group>
          ) : (
            <>
              {threadListNode}
              {threadViewNode}
              {aiSidebarNode}
            </>
          )}
        </main>
      </div>

      {composeMounted && (
        <ErrorBoundary variant="inline" resetKey={String(composeOpen)}>
          <Suspense fallback={null}>
            <ComposeModal
              isOpen={composeOpen}
              accounts={accounts}
              templates={templates}
              defaultAccountId={activeScope !== 'all' ? activeScope : accounts[0]?.id}
              initialDraft={editingDraft}
              initialPrefill={composePrefill}
              billingEnabled={billingEnabled}
              onOpenChange={(open) => {
                setComposeOpen(open);
                if (!open) {
                  setEditingDraft(null);
                  setComposePrefill(null);
                }
              }}
              onSentOrSaved={refreshAll}
              onUndoQueued={handleUndoQueued}
              onOpenBilling={billingEnabled ? handleOpenBilling : undefined}
            />
          </Suspense>
        </ErrorBoundary>
      )}

      {addAccountMounted && (
        <ErrorBoundary variant="inline" resetKey={String(addAccountOpen)}>
          <Suspense fallback={null}>
            <AddAccountModal
              isOpen={addAccountOpen}
              presets={presetsQuery.data?.presets ?? []}
              billingEnabled={billingEnabled}
              onOpenChange={setAddAccountOpen}
              onAdded={refreshAll}
              onOpenBilling={billingEnabled ? handleOpenBilling : undefined}
            />
          </Suspense>
        </ErrorBoundary>
      )}

      {subscriptionsMounted && (
        <ErrorBoundary variant="inline" resetKey={String(subscriptionsOpen)}>
          <Suspense fallback={null}>
            <SubscriptionsModal
              isOpen={subscriptionsOpen}
              onOpenChange={setSubscriptionsOpen}
              onChanged={refreshAll}
              onOpenComposeMailto={(mailtoUri) => handleOpenComposeMailto(mailtoUri)}
            />
          </Suspense>
        </ErrorBoundary>
      )}

      {commandMounted && (
        <ErrorBoundary variant="inline" resetKey={String(commandOpen)}>
          <Suspense fallback={null}>
            <CommandPalette
              isOpen={commandOpen}
              accounts={accounts}
              isLocalMode={isLocalMode}
              onOpenChange={setCommandOpen}
              onSelectScope={handleSelectScope}
              onSelectFolder={handleSelectFolder}
              onCompose={() => openCompose(null, null)}
              onToggleAI={() => toggleAISidebar()}
              onOpenMCPApprovals={openMcpModal}
              onOpenSubscriptions={openSubscriptions}
              onAddAccount={openAddAccount}
              onOpenSettings={(tab) => openSettings(tab ?? 'accounts')}
              onOpenAccount={handleOpenAccount}
              onOpenShortcuts={() => setShortcutsOpen(true)}
            />
          </Suspense>
        </ErrorBoundary>
      )}

      {mcpModalOpen && (
        <ErrorBoundary variant="inline" resetKey="mcp-modal">
          <Suspense fallback={null}>
            <MCPApprovalModal
              isOpen={mcpModalOpen}
              onOpenChange={setMcpModalOpen}
              onDecided={refreshAll}
            />
          </Suspense>
        </ErrorBoundary>
      )}

      {settingsMounted && (
        <ErrorBoundary variant="inline" resetKey={String(settingsOpen)}>
          <Suspense fallback={null}>
            <SettingsModal
              isOpen={settingsOpen}
              user={user}
              accounts={accounts}
              labels={labels}
              initialTab={settingsTab}
              onOpenChange={setSettingsOpen}
              onAddAccount={openAddAccount}
              onOpenDraft={(d) => openCompose(d, null)}
              onOpenMCPApprovals={openMcpModal}
              onChanged={refreshAll}
            />
          </Suspense>
        </ErrorBoundary>
      )}

      <UndoToast
        items={undoItems}
        onCancelSend={handleCancelUndoSend}
        onDismiss={handleDismissUndo}
        onExpired={handleUndoExpired}
      />

      <Modal.Backdrop isOpen={shortcutsOpen} variant="opaque" onOpenChange={setShortcutsOpen}>
        <Modal.Container size="md">
          <Modal.Dialog aria-label={t('common:shortcuts.title')} className="space-y-4 p-5">
            <div className="flex items-start justify-between gap-2">
              <div>
                <h3 className="text-base font-semibold text-foreground">
                  {t('common:shortcuts.title')}
                </h3>
                <p className="mt-0.5 text-xs text-muted">{t('common:shortcuts.subtitle')}</p>
              </div>
              <CloseButton onPress={() => setShortcutsOpen(false)} />
            </div>

            <div className="divide-y divide-border/60 rounded-2xl border border-border bg-surface-secondary px-3.5 py-1">
              {shortcutItems.map((item) => (
                <div
                  key={item.label}
                  className="flex items-center justify-between gap-3 py-2 text-xs"
                >
                  <span className="text-foreground">{item.label}</span>
                  <span className="flex shrink-0 items-center gap-1">
                    {item.keys.map((k, idx) => (
                      <Kbd key={`${k}-${idx}`} className="text-[11px]">
                        {k}
                      </Kbd>
                    ))}
                  </span>
                </div>
              ))}
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}
