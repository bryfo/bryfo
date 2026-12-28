import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Archive,
  ArrowRotateLeft,
  ArrowsRotateRight,
  Bars,
  Clock,
  ClockArrowRotateLeft,
  Envelope,
  EnvelopeOpen,
  FolderArrowRight,
  FolderOpen,
  Gear,
  LayoutSideContentLeft,
  MagicWand,
  Paperclip,
  PencilToLine,
  ShieldExclamation,
  Sparkles,
  SquareExclamation,
  Star,
  StarFill,
  TrashBin,
  Tray,
  Xmark,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Checkbox,
  Chip,
  Description,
  Dropdown,
  Kbd,
  Label as HeroLabel,
  SearchField,
  Separator,
  Spinner,
  Tooltip,
  toast,
} from '@heroui/react';
import { useReducedMotion } from 'motion/react';
import { api, ApiError, type SSEConnectionState } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type {
  AICategory,
  AIStatus,
  CustomFolder,
  FolderKey,
  MailAccount,
  ThreadSummary,
} from '@/lib/api/types';
import { cn, formatRelativeTime, formatShortAccountPrefix } from '@/lib/utils';
import {
  AnimatedNumber,
  FloatingContextMenu,
  type ContextMenuItem,
} from '@/components/ui/MotionPrimitives';
import { ActionBar } from './ActionBar';
import { ErrorBoundary } from './ErrorBoundary';
import { ScreenerBannerAndView, ScreenerInboxBanner } from './ScreenerBannerAndView';
import { SenderAvatar } from './SenderAvatar';
import { OTPButton } from './OTPButton';

const AddAccountModal = lazy(() =>
  import('./AddAccountModal').then((mod) => ({ default: mod.AddAccountModal })),
);
const OnboardingCard = lazy(() =>
  import('./OnboardingCard').then((mod) => ({ default: mod.OnboardingCard })),
);

const CATEGORIES: { key: AICategory; labelKey: string }[] = [
  { key: 'all', labelKey: 'mail:threadList.categories.all' },
  { key: 'primary', labelKey: 'mail:threadList.categories.primary' },
  { key: 'updates', labelKey: 'mail:threadList.categories.updates' },
  { key: 'newsletters', labelKey: 'mail:threadList.categories.newsletters' },
  { key: 'promotions', labelKey: 'mail:threadList.categories.promotions' },
  { key: 'social', labelKey: 'mail:threadList.categories.social' },
];

const QUICK_FILTERS = [
  { labelKey: 'mail:threadList.filters.unread', token: 'is:unread', focusOnly: false },
  { labelKey: 'mail:threadList.filters.hasAttachment', token: 'has:attachment', focusOnly: false },
  { labelKey: 'mail:threadList.filters.starred', token: 'is:starred', focusOnly: false },
  { labelKey: 'mail:threadList.filters.sender', token: 'from:', focusOnly: true },
] as const;

const FOLDER_BACKFILL_ROLE: Record<FolderKey, { role: string; labelKey: string }> = {
  inbox: { role: 'inbox', labelKey: 'mail:threadList.backfillFolders.inbox' },
  screener: { role: 'inbox', labelKey: 'mail:threadList.backfillFolders.screener' },
  feed: { role: 'inbox', labelKey: 'mail:threadList.backfillFolders.inbox' },
  digests: { role: 'inbox', labelKey: 'mail:threadList.backfillFolders.inbox' },
  awaiting: { role: 'sent', labelKey: 'mail:threadList.backfillFolders.awaiting' },
  sent: { role: 'sent', labelKey: 'mail:threadList.backfillFolders.sent' },
  archive: { role: 'archive', labelKey: 'mail:threadList.backfillFolders.archive' },
  spam: { role: 'spam', labelKey: 'mail:threadList.backfillFolders.spam' },
  trash: { role: 'trash', labelKey: 'mail:threadList.backfillFolders.trash' },
  drafts: { role: 'all', labelKey: 'mail:threadList.backfillFolders.all' },
  starred: { role: 'all', labelKey: 'mail:threadList.backfillFolders.all' },
  snoozed: { role: 'inbox', labelKey: 'mail:threadList.backfillFolders.inbox' },
  all: { role: 'all', labelKey: 'mail:threadList.backfillFolders.all' },
};

const VIRTUAL_THRESHOLD = 60;
const ESTIMATED_ROW_HEIGHT = 108;
const ROW_GAP = 4;
const OVERSCAN_COUNT = 14;
const SWIPE_DEADZONE_PX = 14;
const SWIPE_COMMIT_PX = 76;
const SWIPE_MAX_OFFSET_PX = 108;

export interface BackfillNotice {
  fetched: number;
  hasMore: boolean;
  folderRole: string;
}

interface ThreadListProps {
  resizable?: boolean;
  threads: ThreadSummary[];
  threadsManagedByParent?: boolean;
  loading: boolean;
  hasMore?: boolean;
  loadingMore?: boolean;
  syncingText?: string | null;
  sseStatus?: SSEConnectionState;
  activeFolder: FolderKey;
  folderId?: string | null;
  customFolders?: CustomFolder[];
  accounts?: MailAccount[];
  activeCategory: AICategory;
  activeScope: string;
  selectedThreadId: string | null;
  checkedIds: Set<string>;
  searchQuery: string;
  showAccountBadge: boolean;
  pendingApprovalCount: number;
  aiSidebarOpen: boolean;
  desktopSidebarOpen: boolean;
  aiStatus?: AIStatus;
  isAdmin: boolean;
  billingEnabled?: boolean;
  classifying?: boolean;
  backfilling?: boolean;
  backfillNotice?: BackfillNotice | null;
  backfillQuotaError?: string | null;
  onDismissBackfillQuotaError?: () => void;
  onOpenBilling?: () => void;
  onCategoryChange: (cat: AICategory) => void;
  onSearchChange: (q: string) => void;
  onSelectThread: (thread: ThreadSummary) => void;
  onSelectThreadById?: (threadId: string) => void;
  onCopyOTP: (threadId: string, code: string, unread: boolean) => Promise<boolean>;
  onToggleCheck: (id: string) => void;
  onClearChecked: () => void;
  onBatchAction: (ids: string[], action: string) => void;
  onPermanentDeleteBatch?: (ids: string[]) => Promise<void>;
  onQuickSnooze: (threadId: string) => void;
  onLoadMore?: () => void;
  onBackfill?: (folderRole: string) => void;
  onRefresh: () => void;
  onOpenCommand: () => void;
  onToggleSidebar: () => void;
  onToggleAI: () => void;
  onOpenMCPApprovals: () => void;
  onOpenAISettings: () => void;
  onOpenBYOKSettings?: () => void;
  onTriggerClassify: () => void;
  onCompose: () => void;
  onAddAccount?: () => void;
  onOpenSettings?: () => void;
  screenerCount?: number;
  onOpenScreener?: () => void;
  onOpenRulesSettings?: () => void;
}

function toggleQueryToken(current: string, token: string, isPrefix: boolean): string {
  const trimmed = current.trim();
  if (isPrefix) {
    if (trimmed.toLowerCase().includes(token.toLowerCase())) {
      return current;
    }
    return trimmed ? `${trimmed} ${token}` : token;
  }
  const escaped = token.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const re = new RegExp(`(?:^|\\s)${escaped}(?=\\s|$)`, 'i');
  if (re.test(trimmed)) {
    return trimmed.replace(re, ' ').replace(/\s+/g, ' ').trim();
  }
  return trimmed ? `${trimmed} ${token}` : token;
}

function hasQueryToken(current: string, token: string, isPrefix: boolean): boolean {
  const lower = current.toLowerCase();
  if (isPrefix) {
    return lower.includes(token.toLowerCase());
  }
  const escaped = token.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  return new RegExp(`(?:^|\\s)${escaped}(?=\\s|$)`, 'i').test(lower);
}

export function ThreadList({
  resizable = false,
  threads,
  threadsManagedByParent = false,
  loading,
  hasMore = false,
  loadingMore = false,
  syncingText,
  sseStatus,
  activeFolder,
  folderId,
  customFolders: customFoldersProp,
  accounts: accountsProp,
  activeCategory,
  activeScope,
  selectedThreadId,
  checkedIds,
  searchQuery,
  showAccountBadge,
  pendingApprovalCount,
  aiSidebarOpen,
  desktopSidebarOpen,
  aiStatus,
  isAdmin,
  billingEnabled = true,
  classifying,
  backfilling = false,
  backfillNotice,
  backfillQuotaError = null,
  onDismissBackfillQuotaError,
  onOpenBilling,
  onCategoryChange,
  onSearchChange,
  onSelectThread,
  onSelectThreadById,
  onCopyOTP,
  onToggleCheck,
  onClearChecked,
  onBatchAction,
  onPermanentDeleteBatch,
  onQuickSnooze,
  onLoadMore,
  onBackfill,
  onRefresh,
  onOpenCommand,
  onToggleSidebar,
  onToggleAI,
  onOpenMCPApprovals,
  onOpenAISettings,
  onOpenBYOKSettings,
  onTriggerClassify,
  onCompose,
  onAddAccount,
  onOpenSettings,
  screenerCount = 0,
  onOpenScreener,
  onOpenRulesSettings,
}: ThreadListProps) {
  const { t, i18n } = useTranslation(['mail', 'common']);
  const reduced = useReducedMotion();
  const qc = useQueryClient();
  const checkedArr = Array.from(checkedIds);
  const isTrashOrSpam = activeFolder === 'trash' || activeFolder === 'spam';
  const rawBackfill = FOLDER_BACKFILL_ROLE[activeFolder] ?? {
    role: 'inbox',
    labelKey: 'mail:threadList.backfillFolders.inbox',
  };
  const backfillMeta = { role: rawBackfill.role, label: t(rawBackfill.labelKey) };

  // Fallback account & folder discovery when parent omits optional props
  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: api.listAccounts,
    enabled: accountsProp === undefined,
    staleTime: 30_000,
    retry: false,
  });
  const resolvedAccounts = accountsProp ?? accountsQuery.data?.accounts;

  const foldersQuery = useQuery({
    queryKey: ['folders'],
    queryFn: () => api.listFolders(),
    enabled: customFoldersProp === undefined && (resolvedAccounts?.length ?? 0) > 0,
    staleTime: 30_000,
    retry: false,
  });

  const allFolders = customFoldersProp ?? foldersQuery.data?.folders ?? [];
  const customFolders = useMemo(
    () => allFolders.filter((f) => f.role === 'custom'),
    [allFolders],
  );
  const activeCustomFolder = useMemo(
    () => (folderId ? allFolders.find((f) => f.id === folderId) ?? null : null),
    [allFolders, folderId],
  );

  // Standalone fallback when ThreadList is mounted without App's unified threadsQuery
  const customFolderThreadsQuery = useQuery({
    queryKey: ['threads', 'custom-folder', activeScope, folderId, searchQuery],
    queryFn: () =>
      api.listThreads({
        scope: activeScope,
        folder: 'all',
        folder_id: folderId || undefined,
        q: searchQuery || undefined,
        limit: 100,
      }),
    enabled: Boolean(folderId) && !threadsManagedByParent,
    staleTime: 15_000,
  });

  const activeThreads =
    folderId && !threadsManagedByParent ? (customFolderThreadsQuery.data?.threads ?? threads) : threads;
  const activeLoading =
    folderId && !threadsManagedByParent ? customFolderThreadsQuery.isFetching || loading : loading;

  // Fallback AddAccountModal when OnboardingCard is rendered without parent onAddAccount prop
  const [localAddAccountOpen, setLocalAddAccountOpen] = useState(false);
  const presetsQuery = useQuery({
    queryKey: ['accounts', 'presets'],
    queryFn: api.presets,
    enabled: localAddAccountOpen,
  });

  // Mobile horizontal touch swipe gesture state (right -> archive/restore, left -> trash)
  const touchSwipeRef = useRef<{
    id: string;
    startX: number;
    startY: number;
    axis: 'x' | 'y' | null;
    dx: number;
  } | null>(null);
  const lastSwipeCommitAtRef = useRef(0);
  const [swipeVisual, setSwipeVisual] = useState<{ id: string; offsetX: number } | null>(null);
  const canSwipeRight = isTrashOrSpam || activeFolder !== 'archive';
  const canSwipeLeft = !isTrashOrSpam;

  // Semantic Search toggle, search focus state & debounced query
  const [semanticMode, setSemanticMode] = useState(false);
  const [searchFocused, setSearchFocused] = useState(false);
  const [contextMenu, setContextMenu] = useState<{
    thread: ThreadSummary;
    x: number;
    y: number;
  } | null>(null);
  const [debouncedQuery, setDebouncedQuery] = useState(searchQuery.trim());
  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQuery(searchQuery.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [searchQuery]);

  const scopedAccountId = activeScope && activeScope !== 'all' ? activeScope : undefined;
  const semanticQuery = useQuery({
    queryKey: ['ai', 'search', debouncedQuery, scopedAccountId ?? 'all'],
    queryFn: () => api.hybridSearch(debouncedQuery, 25, scopedAccountId),
    enabled: semanticMode && debouncedQuery.length > 0,
    staleTime: 30_000,
  });

  // Permanent delete confirm dialog state
  const [permDeleteIds, setPermDeleteIds] = useState<string[] | null>(null);
  const [permDeleting, setPermDeleting] = useState(false);

  const handleMoveToFolder = useCallback(
    async (ids: string[], target: CustomFolder) => {
      if (ids.length === 0) return;
      try {
        await api.moveThreadsToFolder(ids, target.id);
        onClearChecked();
        toast.success(
          t('mail:threadList.folderMovedToast', {
            count: ids.length,
            folder: target.display_name,
          }),
        );
        await qc.invalidateQueries({ queryKey: ['threads'] });
        await qc.invalidateQueries({ queryKey: ['folders'] });
        await qc.invalidateQueries({ queryKey: ['unread'] });
      } catch (err) {
        showErrorToast(err, t('mail:threadList.folderMoveFailed'));
      }
    },
    [onClearChecked, qc, t],
  );

  // Checked threads account check for batch "Move to folder"
  const checkedAccountState = useMemo(() => {
    const accIds = new Set<string>();
    for (const th of activeThreads) {
      if (checkedIds.has(th.id)) {
        accIds.add(th.account_id);
      }
    }
    const singleAccountId = accIds.size === 1 ? Array.from(accIds)[0] : null;
    const eligibleFolders = singleAccountId
      ? customFolders.filter((f) => f.account_id === singleAccountId && f.id !== folderId)
      : [];
    return { multiAccount: accIds.size > 1, eligibleFolders };
  }, [activeThreads, checkedIds, customFolders, folderId]);

  // Zero-dependency windowed scrolling state (> 60 threads)
  const scrollRef = useRef<HTMLDivElement>(null);
  const heightCacheRef = useRef<Map<string, number>>(new Map());
  const itemResizeObserverRef = useRef<ResizeObserver | null>(null);
  const mountedItemNodesRef = useRef<Map<string, HTMLLIElement>>(new Map());
  const itemRefCallbacksRef = useRef<Map<string, (node: HTMLLIElement | null) => void>>(new Map());
  const rafScrollRef = useRef<number | null>(null);
  const latestScrollTopRef = useRef(0);
  const wasVirtualRef = useRef(false);
  const useVirtualRef = useRef(false);
  const fallbackHeightRef = useRef(ESTIMATED_ROW_HEIGHT);
  const lastScrolledThreadIdRef = useRef<string | null>(selectedThreadId);
  const pointerSelectedThreadIdRef = useRef<string | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(640);
  const [measureVersion, setMeasureVersion] = useState(0);

  const useVirtual = !semanticMode && activeThreads.length > VIRTUAL_THRESHOLD;
  useVirtualRef.current = useVirtual;

  const viewFilterKey = `${activeScope ?? 'all'}|${activeFolder}|${folderId ?? ''}|${activeCategory}|${semanticMode ? '1' : '0'}`;
  const prevViewFilterKeyRef = useRef(viewFilterKey);
  useLayoutEffect(() => {
    if (prevViewFilterKeyRef.current === viewFilterKey) return;
    prevViewFilterKeyRef.current = viewFilterKey;
    latestScrollTopRef.current = 0;
    setScrollTop(0);
    if (scrollRef.current) {
      scrollRef.current.scrollTop = 0;
    }
  }, [viewFilterKey]);

  useLayoutEffect(() => {
    if (useVirtual && !wasVirtualRef.current) {
      const current = scrollRef.current?.scrollTop ?? latestScrollTopRef.current;
      latestScrollTopRef.current = current;
      setScrollTop(current);
    }
    wasVirtualRef.current = useVirtual;
  }, [useVirtual]);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    setViewportHeight(el.clientHeight || 640);
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const h = entry.contentRect.height;
        if (h > 0) setViewportHeight(h);
      }
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      let shouldBump = false;
      for (const entry of entries) {
        const target = entry.target as HTMLElement;
        const id = target.dataset.threadId;
        if (!id) continue;
        const rawH = entry.borderBoxSize?.[0]?.blockSize ?? target.getBoundingClientRect().height;
        const h = Math.round(rawH);
        if (h > 0) {
          const prev = heightCacheRef.current.get(id);
          if (prev === undefined || Math.abs(prev - h) > 2) {
            heightCacheRef.current.set(id, h);
            if (useVirtualRef.current && Math.abs((prev ?? fallbackHeightRef.current) - h) > 2) {
              shouldBump = true;
            }
          }
        }
      }
      if (shouldBump) {
        setMeasureVersion((v) => v + 1);
      }
    });
    itemResizeObserverRef.current = ro;
    for (const node of mountedItemNodesRef.current.values()) {
      ro.observe(node);
    }
    return () => {
      ro.disconnect();
      itemResizeObserverRef.current = null;
    };
  }, []);

  useEffect(() => {
    return () => {
      if (rafScrollRef.current !== null) {
        window.cancelAnimationFrame(rafScrollRef.current);
      }
    };
  }, []);

  const layout = useMemo(() => {
    void measureVersion;
    let measuredSum = 0;
    let measuredCount = 0;
    for (let i = 0; i < activeThreads.length; i += 1) {
      const cached = heightCacheRef.current.get(activeThreads[i].id);
      if (cached !== undefined) {
        measuredSum += cached;
        measuredCount += 1;
      }
    }
    const adaptiveFallback =
      measuredCount > 0 ? Math.round(measuredSum / measuredCount) : ESTIMATED_ROW_HEIGHT;
    fallbackHeightRef.current = adaptiveFallback;

    const offsets = new Array<number>(activeThreads.length);
    const heights = new Array<number>(activeThreads.length);
    let y = 0;
    for (let i = 0; i < activeThreads.length; i += 1) {
      offsets[i] = y;
      const h = heightCacheRef.current.get(activeThreads[i].id) ?? adaptiveFallback;
      heights[i] = h;
      y += h + ROW_GAP;
    }
    return { offsets, heights, totalHeight: y };
  }, [activeThreads, measureVersion]);

  const effectiveScrollTop =
    useVirtual && !wasVirtualRef.current
      ? (scrollRef.current?.scrollTop ?? latestScrollTopRef.current)
      : scrollTop;

  const virtualWindow = useMemo(() => {
    if (!useVirtual) {
      return { startIndex: 0, endIndex: activeThreads.length, topSpacer: 0, bottomSpacer: 0 };
    }
    const count = activeThreads.length;
    if (count === 0) {
      return { startIndex: 0, endIndex: 0, topSpacer: 0, bottomSpacer: 0 };
    }

    let lo = 0;
    let hi = count - 1;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (layout.offsets[mid] + layout.heights[mid] < effectiveScrollTop) {
        lo = mid + 1;
      } else {
        hi = mid;
      }
    }
    const startIndex = Math.max(0, lo - OVERSCAN_COUNT);

    const maxBottom = effectiveScrollTop + viewportHeight;
    let endIndex = lo;
    while (endIndex < count && layout.offsets[endIndex] <= maxBottom) {
      endIndex += 1;
    }
    endIndex = Math.min(count, endIndex + OVERSCAN_COUNT);

    const topSpacer = startIndex > 0 ? Math.max(0, layout.offsets[startIndex] - ROW_GAP) : 0;
    const lastRenderedBottom =
      endIndex > 0 ? layout.offsets[endIndex - 1] + layout.heights[endIndex - 1] + ROW_GAP : 0;
    const bottomSpacer =
      endIndex < count ? Math.max(0, layout.totalHeight - lastRenderedBottom - ROW_GAP) : 0;

    return { startIndex, endIndex, topSpacer, bottomSpacer };
  }, [useVirtual, activeThreads.length, layout, effectiveScrollTop, viewportHeight]);

  const handleRowPointerSelect = useCallback(
    (item: ThreadSummary) => {
      pointerSelectedThreadIdRef.current = item.id;
      onSelectThread(item);
    },
    [onSelectThread],
  );

  // Keep keyboard/programmatic selected thread (J/K, Prev/Next) scrolled into view
  // without ever pulling scroll back during user scrolling, pagination, or row measurement.
  useEffect(() => {
    if (!selectedThreadId) {
      lastScrolledThreadIdRef.current = null;
      pointerSelectedThreadIdRef.current = null;
      return;
    }
    if (lastScrolledThreadIdRef.current === selectedThreadId) {
      return;
    }
    lastScrolledThreadIdRef.current = selectedThreadId;
    if (pointerSelectedThreadIdRef.current === selectedThreadId) {
      pointerSelectedThreadIdRef.current = null;
      return;
    }
    pointerSelectedThreadIdRef.current = null;
    if (!scrollRef.current) return;
    const idx = activeThreads.findIndex((th) => th.id === selectedThreadId);
    if (idx < 0) return;
    const top = layout.offsets[idx];
    const bottom = top + layout.heights[idx];
    const el = scrollRef.current;
    if (top < el.scrollTop) {
      el.scrollTo({ top: Math.max(0, top - 16), behavior: reduced ? 'auto' : 'smooth' });
    } else if (bottom > el.scrollTop + el.clientHeight) {
      el.scrollTo({
        top: Math.max(0, bottom - el.clientHeight + 24),
        behavior: reduced ? 'auto' : 'smooth',
      });
    }
  }, [selectedThreadId, activeThreads, layout, reduced]);

  const handleScroll = useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    latestScrollTopRef.current = el.scrollTop;

    if (
      !semanticMode &&
      (!folderId || threadsManagedByParent) &&
      hasMore &&
      !loadingMore &&
      onLoadMore &&
      el.scrollHeight - el.scrollTop - el.clientHeight < 480
    ) {
      onLoadMore();
    }

    if (!useVirtual) return;
    if (rafScrollRef.current !== null) return;
    rafScrollRef.current = window.requestAnimationFrame(() => {
      rafScrollRef.current = null;
      if (scrollRef.current) {
        latestScrollTopRef.current = scrollRef.current.scrollTop;
        setScrollTop(scrollRef.current.scrollTop);
      }
    });
  }, [semanticMode, folderId, threadsManagedByParent, hasMore, loadingMore, onLoadMore, useVirtual]);

  const getMeasureRef = useCallback((id: string) => {
    let cb = itemRefCallbacksRef.current.get(id);
    if (!cb) {
      cb = (node: HTMLLIElement | null) => {
        const prevNode = mountedItemNodesRef.current.get(id);
        if (prevNode && prevNode !== node) {
          itemResizeObserverRef.current?.unobserve(prevNode);
          mountedItemNodesRef.current.delete(id);
        }
        if (!node) {
          itemRefCallbacksRef.current.delete(id);
          return;
        }
        mountedItemNodesRef.current.set(id, node);
        const h = Math.round(node.getBoundingClientRect().height) || node.offsetHeight;
        if (h > 0) {
          const prev = heightCacheRef.current.get(id);
          if (prev === undefined || Math.abs(prev - h) > 2) {
            heightCacheRef.current.set(id, h);
            if (useVirtualRef.current && Math.abs((prev ?? fallbackHeightRef.current) - h) > 2) {
              setMeasureVersion((v) => v + 1);
            }
          }
        }
        itemResizeObserverRef.current?.observe(node);
      };
      itemRefCallbacksRef.current.set(id, cb);
    }
    return cb;
  }, []);

  const visibleThreads = useVirtual
    ? activeThreads.slice(virtualWindow.startIndex, virtualWindow.endIndex)
    : activeThreads;

  const rawSemanticHits = semanticQuery.data?.hits ?? [];
  const semanticHits = useMemo(
    () =>
      scopedAccountId
        ? rawSemanticHits.filter((h) => !h.account_id || h.account_id === scopedAccountId)
        : rawSemanticHits,
    [rawSemanticHits, scopedAccountId],
  );
  const showOnboarding =
    Array.isArray(resolvedAccounts) &&
    resolvedAccounts.length === 0 &&
    activeThreads.length === 0 &&
    !activeLoading &&
    !searchQuery.trim() &&
    !folderId;

  return (
    <section
      className={cn(
        'no-print relative h-full w-full min-w-0 shrink-0 flex-col overflow-hidden bg-background px-2 pt-3 pb-2 lg:flex',
        resizable ? 'lg:w-full' : 'lg:w-[372px]',
        selectedThreadId ? 'hidden' : 'flex',
      )}
    >
      {/* 顶部搜索与按需展开的快捷语法条 */}
      <div
        onFocusCapture={() => setSearchFocused(true)}
        onBlurCapture={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
            setSearchFocused(false);
          }
        }}
      >
        <div className="mb-2 flex min-w-0 items-center gap-1.5 px-1">
          <div className={cn('shrink-0', desktopSidebarOpen && 'md:hidden')}>
            <Tooltip delay={400}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="secondary"
                  aria-label={t('mail:sidebar.expand')}
                  className="text-muted hover:text-foreground"
                  onPress={onToggleSidebar}
                >
                  <Bars className="size-4 md:hidden" />
                  <LayoutSideContentLeft className="hidden size-4 md:block" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content>
                <p className="text-xs">{t('mail:sidebar.expandShortcut')}</p>
              </Tooltip.Content>
            </Tooltip>
          </div>

          <SearchField
            fullWidth
            aria-label={t('mail:threadList.searchAria')}
            className="min-w-0 flex-1"
            value={searchQuery}
            onChange={onSearchChange}
          >
            <SearchField.Group className="h-9 w-full min-w-0 pr-1 md:h-8">
              <SearchField.SearchIcon />
              <SearchField.Input
                id="bryfo-search-input"
                className="w-full min-w-0 truncate"
                placeholder={
                  semanticMode
                    ? t('mail:threadList.searchSemanticPlaceholder')
                    : t('mail:threadList.searchKeywordPlaceholder')
                }
              />
              <SearchField.ClearButton className={cn(!searchQuery && 'hidden')} />
              <button
                type="button"
                aria-label={t('mail:threadList.semanticSearchToggle')}
                aria-pressed={semanticMode}
                onClick={() => {
                  setSemanticMode((v) => !v);
                  document.getElementById('bryfo-search-input')?.focus();
                }}
                className={cn(
                  'inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-[11px] font-medium transition-colors',
                  semanticMode
                    ? 'bg-accent/15 text-accent ring-1 ring-inset ring-accent/40'
                    : 'text-muted hover:bg-default/70 hover:text-foreground',
                )}
              >
                <Sparkles className="size-3" />
                <span className="hidden sm:inline">{t('mail:threadList.semanticSearchToggle')}</span>
              </button>
            </SearchField.Group>
          </SearchField>

          <Tooltip delay={400}>
            <Tooltip.Trigger>
              <Button
                size="sm"
                variant="ghost"
                aria-label={t('mail:threadList.commandPaletteAria')}
                className="hidden h-8 min-w-0 shrink-0 px-1.5 text-muted hover:text-foreground md:inline-flex"
                onPress={onOpenCommand}
              >
                <Kbd className="h-5 px-1.5 text-[11px]">⌘K</Kbd>
              </Button>
            </Tooltip.Trigger>
            <Tooltip.Content>
              <p className="text-xs">{t('mail:threadList.openCommandPalette')}</p>
            </Tooltip.Content>
          </Tooltip>

          {pendingApprovalCount > 0 && (
            <Tooltip delay={300}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="secondary"
                  aria-label={t('mail:sidebar.mcpPending')}
                  className="relative shrink-0 text-warning"
                  onPress={onOpenMCPApprovals}
                >
                  <ShieldExclamation className="size-4" />
                  <span className="absolute -top-1 -right-1 flex size-4 items-center justify-center rounded-full bg-warning text-[11px] font-bold text-warning-foreground">
                    {pendingApprovalCount}
                  </span>
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content>
                <p className="text-xs">{t('mail:threadList.mcpPendingTooltip', { count: pendingApprovalCount })}</p>
              </Tooltip.Content>
            </Tooltip>
          )}

          <Button
            size="sm"
            variant="secondary"
            aria-label={t('mail:ai.title')}
            className={cn(
              'shrink-0 gap-1 px-2 text-xs md:hidden',
              aiSidebarOpen ? 'border-accent bg-accent/10 text-accent' : 'text-accent',
            )}
            onPress={onToggleAI}
          >
            <MagicWand className="size-3.5" />
            <span>AI</span>
          </Button>

          <Tooltip delay={400}>
            <Tooltip.Trigger>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={t('mail:threadList.refreshSyncAria')}
                className="shrink-0 text-muted hover:text-foreground max-md:border max-md:border-border max-md:bg-surface max-md:text-foreground"
                onPress={onRefresh}
              >
                <ArrowsRotateRight className={cn('size-4', (activeLoading || !!syncingText) && 'animate-spin')} />
              </Button>
            </Tooltip.Trigger>
            <Tooltip.Content>
              <p className="text-xs">{t('mail:threadList.syncAllAccounts')}</p>
            </Tooltip.Content>
          </Tooltip>

          <Button
            size="sm"
            variant="primary"
            aria-label={t('mail:actions.compose')}
            className="shrink-0 gap-1 px-2 text-xs sm:px-2.5 md:hidden"
            onPress={onCompose}
          >
            <PencilToLine className="size-3.5" />
            <span className="hidden sm:inline">{t('mail:actions.compose')}</span>
          </Button>
        </div>

        {/* 快捷搜索语法条：仅在聚焦搜索框或已存在筛选词时按需展开 */}
        {!semanticMode && (searchFocused || searchQuery.trim().length > 0) && (
          <div className="bryfo-no-scrollbar mb-2 flex items-center gap-1 overflow-x-auto px-1 pb-0.5">
            {QUICK_FILTERS.map((f) => {
              const active = hasQueryToken(searchQuery, f.token, f.focusOnly);
              return (
                <button
                  key={f.token}
                  type="button"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => {
                    const next = toggleQueryToken(searchQuery, f.token, f.focusOnly);
                    onSearchChange(next);
                    if (f.focusOnly) {
                      window.requestAnimationFrame(() => {
                        const input = document.getElementById('bryfo-search-input') as HTMLInputElement | null;
                        if (input) {
                          input.focus();
                          input.setSelectionRange(next.length, next.length);
                        }
                      });
                    }
                  }}
                  className={cn(
                    'shrink-0 cursor-pointer rounded-lg border px-2 py-0.5 text-[11px] transition-colors',
                    active
                      ? 'border-border bg-surface font-semibold text-foreground shadow-xs'
                      : 'border-border/70 bg-surface-secondary text-muted hover:bg-default hover:text-foreground',
                  )}
                >
                  {t(f.labelKey)}
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* 自定义文件夹标题条 */}
      {!semanticMode && folderId && (
        <div className="mx-1 mb-2 flex items-center gap-2 rounded-xl border border-border bg-surface/80 px-3 py-1.5 text-xs text-foreground">
          <FolderOpen className="size-3.5 shrink-0 text-accent" />
          <span className="truncate font-medium">
            {activeCustomFolder
              ? t('mail:threadList.customFolderLabel', { name: activeCustomFolder.display_name })
              : folderId}
          </span>
        </div>
      )}

      {/* 收件箱 AI 智能分类筛选栏 */}
      {!semanticMode && !folderId && activeFolder === 'inbox' && (
        <div className="bryfo-no-scrollbar mb-2 flex items-center gap-0.5 overflow-x-auto px-1 pb-0.5">
          {CATEGORIES.map((c) => {
            const active = activeCategory === c.key;
            return (
              <button
                key={c.key}
                type="button"
                onClick={() => onCategoryChange(c.key)}
                className={cn(
                  'relative z-10 shrink-0 cursor-pointer rounded-xl border px-2.5 py-1 text-xs transition-colors',
                  active
                    ? 'border-border bg-surface font-semibold text-foreground shadow-surface'
                    : 'border-transparent text-muted hover:text-foreground',
                )}
              >
                {t(c.labelKey)}
              </button>
            );
          })}
        </div>
      )}

      {/* 收件箱顶部陌生发件人待审提示条 */}
      {!semanticMode && !folderId && activeFolder === 'inbox' && screenerCount > 0 && onOpenScreener && (
        <ScreenerInboxBanner count={screenerCount} onReview={onOpenScreener} />
      )}

      {/* SSE 断线重连状态指示 */}
      {sseStatus === 'reconnecting' && (
        <div className="mx-1 mb-2 flex items-center gap-2 rounded-xl border border-warning/30 bg-warning/10 px-3 py-1.5 text-xs text-warning">
          <span className="size-2 shrink-0 animate-pulse rounded-full bg-warning" />
          <span className="truncate">{t('mail:threadList.sseReconnecting')}</span>
        </div>
      )}

      {syncingText && (
        <div className="mx-1 mb-2 flex items-center gap-2 rounded-xl bg-surface px-3 py-1.5 text-xs text-muted shadow-surface">
          <ArrowsRotateRight className="size-3.5 shrink-0 animate-spin text-accent" />
          <span className="truncate">{syncingText}</span>
        </div>
      )}

      {/* 语义搜索结果列表 / 常规会话列表（>60 条自动启用零依赖窗口虚拟渲染） */}
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        className={cn(
          'min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-0.5',
          useVirtual && '[overflow-anchor:none]',
        )}
      >
        {semanticMode ? (
          debouncedQuery.length === 0 ? (
            <div className="flex h-full flex-col items-center justify-center gap-3 px-6 py-16 text-center">
              <div className="flex size-12 items-center justify-center rounded-2xl bg-accent/15 text-accent">
                <Sparkles className="size-5" />
              </div>
              <div className="flex flex-col gap-1">
                <p className="text-sm font-medium text-foreground">{t('mail:threadList.semanticPromptTitle')}</p>
                <p className="max-w-[240px] text-xs leading-relaxed text-muted">
                  {t('mail:threadList.semanticPromptDesc')}
                </p>
              </div>
            </div>
          ) : semanticQuery.isFetching ? (
            <div className="flex flex-col items-center justify-center gap-2 py-16 text-xs text-muted">
              <Spinner size="sm" color="accent" />
              <span>{t('mail:threadList.semanticSearching')}</span>
            </div>
          ) : semanticQuery.isError ? (
            <div className="p-2">
              <Alert status="warning">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Title>{t('mail:threadList.semanticUnavailable')}</Alert.Title>
                  <Alert.Description className="text-xs">
                    {semanticQuery.error instanceof Error
                      ? semanticQuery.error.message
                      : t('mail:threadList.semanticNeedEmbedding')}
                  </Alert.Description>
                  <div className="mt-2 flex flex-wrap gap-1.5">
                    {billingEnabled &&
                      semanticQuery.error instanceof ApiError &&
                      (semanticQuery.error.code === 'INSUFFICIENT_CREDITS' ||
                        semanticQuery.error.code === 'PLAN_UPGRADE_REQUIRED' ||
                        semanticQuery.error.code === 'MODEL_NOT_ALLOWED') && (
                        <Button
                          size="sm"
                          variant="primary"
                          onPress={() => {
                            if (onOpenBilling) {
                              onOpenBilling();
                            } else {
                              window.location.assign('/billing');
                            }
                          }}
                        >
                          {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                        </Button>
                      )}
                    <Button size="sm" variant="secondary" onPress={() => setSemanticMode(false)}>
                      {t('mail:threadList.switchToKeyword')}
                    </Button>
                  </div>
                </Alert.Content>
              </Alert>
            </div>
          ) : semanticHits.length > 0 ? (
            <ul className="flex flex-col gap-1 pb-16">
              {semanticHits.map((hit) => {
                const isSelected = hit.thread_id === selectedThreadId;
                const sender = hit.from_name || hit.from_email || t('mail:threadList.unknownSender');
                return (
                  <li key={`${hit.thread_id}-${hit.message_id}`}>
                    <div
                      onClick={() => onSelectThreadById?.(hit.thread_id)}
                      className={cn(
                        'relative flex cursor-pointer items-start gap-3 rounded-2xl p-3 transition-colors outline-none focus-within:ring-2 focus-within:ring-accent',
                        isSelected
                          ? 'bg-accent/[0.08] shadow-surface ring-1 ring-inset ring-accent/35 dark:bg-accent/[0.14]'
                          : 'hover:bg-default/60',
                      )}
                    >
                      {isSelected && (
                        <span
                          aria-hidden
                          className="pointer-events-none absolute top-3 bottom-3 left-0 w-[3px] rounded-r-full bg-accent"
                        />
                      )}
                      <SenderAvatar name={sender} email={hit.from_email} size="md" className="mt-0.5 shrink-0" />
                      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-sm font-medium text-foreground">{sender}</span>
                          <span className="shrink-0 text-xs whitespace-nowrap text-muted tabular-nums">
                            {formatRelativeTime(hit.sent_at, i18n.language)}
                          </span>
                        </div>
                        <button
                          type="button"
                          onClick={(event) => {
                            event.stopPropagation();
                            onSelectThreadById?.(hit.thread_id);
                          }}
                          className="w-full cursor-pointer truncate text-left text-[13px] leading-snug font-medium text-foreground outline-none focus-visible:underline"
                        >
                          {hit.subject || t('mail:ai.noSubject')}
                        </button>
                        <Description className="line-clamp-2 text-xs leading-snug text-muted">{hit.snippet}</Description>
                        {hit.otp_code && activeFolder !== 'spam' && activeFolder !== 'trash' && (
                          <OTPButton
                            key={hit.otp_code}
                            code={hit.otp_code}
                            unread={(hit.unread_count ?? 0) > 0}
                            onCopy={() => onCopyOTP(hit.thread_id, hit.otp_code!, (hit.unread_count ?? 0) > 0)}
                          />
                        )}
                        <div className="mt-1 flex items-center gap-1.5">
                          <Chip size="sm" color="accent" variant="soft" className="h-5 text-[11px]">
                            {t(`mail:threadList.matchSource.${hit.match_source}`, { defaultValue: hit.match_source })}
                          </Chip>
                          <span className="font-mono text-[11px] text-muted tabular-nums">
                            {t('mail:threadList.relevance', {
                              score: Math.round(Math.min(1, Math.max(0, hit.score)) * 100),
                            })}
                          </span>
                        </div>
                      </div>
                    </div>
                  </li>
                );
              })}
            </ul>
          ) : (
            <div className="flex h-full flex-col items-center justify-center gap-3 px-6 py-16 text-center">
              <div className="flex size-12 items-center justify-center rounded-2xl bg-surface shadow-surface">
                <Tray className="size-5 text-muted" />
              </div>
              <div className="flex flex-col gap-1">
                <p className="text-sm font-medium text-foreground">{t('mail:threadList.semanticEmptyTitle')}</p>
                <p className="max-w-[230px] text-xs text-muted">
                  {t('mail:threadList.semanticEmptyDesc')}
                </p>
              </div>
              <Button size="sm" variant="secondary" onPress={() => setSemanticMode(false)}>
                {t('mail:threadList.switchToKeyword')}
              </Button>
            </div>
          )
        ) : !folderId && activeFolder === 'screener' ? (
          <ScreenerBannerAndView
            onSelectThreadById={onSelectThreadById}
            onOpenRulesSettings={onOpenRulesSettings}
            onChanged={onRefresh}
          />
        ) : activeThreads.length > 0 ? (
          <ul className="flex flex-col gap-1 pb-16">
            {useVirtual && virtualWindow.topSpacer > 0 && (
              <li aria-hidden style={{ height: virtualWindow.topSpacer }} className="shrink-0" />
            )}

            {visibleThreads.map((item) => {
              const isSelected = item.id === selectedThreadId;
              const isUnread = item.unread_count > 0;
              const isChecked = checkedIds.has(item.id);
              const firstParticipant = item.participants?.[0];
              const sender =
                firstParticipant?.name || firstParticipant?.email || item.primary_sender || t('mail:threadList.unknownSender');
              const senderEmail = firstParticipant?.email || item.primary_sender;
              const swipeOffset = swipeVisual?.id === item.id ? swipeVisual.offsetX : 0;
              const swipeReady = Math.abs(swipeOffset) >= SWIPE_COMMIT_PX;
              const showRowCategory = Boolean(
                item.ai_category &&
                  item.ai_category !== 'primary' &&
                  (activeFolder !== 'inbox' || Boolean(folderId)),
              );
              const allItemLabels = item.labels ?? [];
              const visibleLabels = allItemLabels.slice(0, 2);
              const hiddenLabels = allItemLabels.slice(2);

              return (
                <li
                  key={item.id}
                  data-thread-id={item.id}
                  ref={getMeasureRef(item.id)}
                  className="relative overflow-hidden rounded-2xl"
                >
                  {swipeOffset !== 0 && (
                    <div
                      aria-hidden
                      className={cn(
                        'pointer-events-none absolute inset-0 flex items-center rounded-2xl px-4 text-xs font-semibold transition-opacity',
                        swipeOffset > 0
                          ? 'justify-start bg-accent/15 text-accent'
                          : 'justify-end bg-danger/15 text-danger',
                        swipeReady ? 'opacity-100' : 'opacity-65',
                      )}
                    >
                      {swipeOffset > 0 ? (
                        <span className="inline-flex items-center gap-1.5">
                          {isTrashOrSpam ? (
                            <ArrowRotateLeft className="size-4" />
                          ) : (
                            <Archive className="size-4" />
                          )}
                          <span>
                            {isTrashOrSpam
                              ? t('mail:threadList.restoreShort')
                              : t('mail:actions.archive')}
                          </span>
                        </span>
                      ) : (
                        <span className="inline-flex items-center gap-1.5">
                          <span>{t('mail:threadList.moveToTrash')}</span>
                          <TrashBin className="size-4" />
                        </span>
                      )}
                    </div>
                  )}
                  <div
                    data-slot="thread-row"
                    onClick={(e) => {
                      if (Date.now() - lastSwipeCommitAtRef.current < 320) {
                        e.preventDefault();
                        return;
                      }
                      handleRowPointerSelect(item);
                    }}
                    onTouchStart={(e) => {
                      if (e.touches.length !== 1 || checkedIds.size > 0) return;
                      const touch = e.touches[0];
                      touchSwipeRef.current = {
                        id: item.id,
                        startX: touch.clientX,
                        startY: touch.clientY,
                        axis: null,
                        dx: 0,
                      };
                    }}
                    onTouchMove={(e) => {
                      const st = touchSwipeRef.current;
                      if (!st || st.id !== item.id || e.touches.length !== 1) return;
                      const touch = e.touches[0];
                      const rawDx = touch.clientX - st.startX;
                      const rawDy = touch.clientY - st.startY;
                      if (st.axis === null) {
                        if (Math.abs(rawDx) < SWIPE_DEADZONE_PX && Math.abs(rawDy) < SWIPE_DEADZONE_PX) {
                          return;
                        }
                        if (Math.abs(rawDy) >= Math.abs(rawDx) * 0.85) {
                          st.axis = 'y';
                          return;
                        }
                        st.axis = 'x';
                      }
                      if (st.axis !== 'x') return;
                      let clamped = rawDx;
                      if (clamped > 0 && !canSwipeRight) clamped = 0;
                      if (clamped < 0 && !canSwipeLeft) clamped = 0;
                      if (Math.abs(clamped) > SWIPE_COMMIT_PX) {
                        const sign = clamped > 0 ? 1 : -1;
                        const extra = (Math.abs(clamped) - SWIPE_COMMIT_PX) * 0.35;
                        clamped = sign * Math.min(SWIPE_MAX_OFFSET_PX, SWIPE_COMMIT_PX + extra);
                      }
                      st.dx = clamped;
                      setSwipeVisual({ id: item.id, offsetX: Math.round(clamped) });
                    }}
                    onTouchEnd={() => {
                      const st = touchSwipeRef.current;
                      touchSwipeRef.current = null;
                      setSwipeVisual(null);
                      if (!st || st.id !== item.id || st.axis !== 'x') return;
                      if (st.dx >= SWIPE_COMMIT_PX && canSwipeRight) {
                        lastSwipeCommitAtRef.current = Date.now();
                        onBatchAction([item.id], isTrashOrSpam ? 'inbox' : 'archive');
                      } else if (st.dx <= -SWIPE_COMMIT_PX && canSwipeLeft) {
                        lastSwipeCommitAtRef.current = Date.now();
                        onBatchAction([item.id], 'trash');
                      }
                    }}
                    onTouchCancel={() => {
                      touchSwipeRef.current = null;
                      setSwipeVisual(null);
                    }}
                    onContextMenu={(e) => {
                      e.preventDefault();
                      setContextMenu({ thread: item, x: e.clientX, y: e.clientY });
                    }}
                    style={
                      swipeOffset !== 0
                        ? { transform: `translate3d(${swipeOffset}px, 0, 0)` }
                        : undefined
                    }
                    className={cn(
                      'group relative flex cursor-pointer items-start gap-3 rounded-2xl bg-background p-3 transition-colors outline-none focus-within:ring-2 focus-within:ring-accent',
                      isSelected
                        ? 'bg-accent/[0.08] shadow-surface ring-1 ring-inset ring-accent/35 dark:bg-accent/[0.14]'
                        : 'hover:bg-default/60',
                      isChecked && 'ring-1 ring-accent/50',
                    )}
                  >
                    {isSelected && (
                      <span
                        aria-hidden
                        className="pointer-events-none absolute top-3 bottom-3 left-0 w-[3px] rounded-r-full bg-accent"
                      />
                    )}
                    {/* 头像 + hover/多选状态多选框 */}
                    <div className="relative mt-0.5 shrink-0" onClick={(e) => e.stopPropagation()}>
                      <SenderAvatar
                        name={sender}
                        email={senderEmail}
                        size="md"
                        className={cn(
                          'transition-opacity',
                          checkedIds.size > 0 || isChecked
                            ? 'opacity-0'
                            : 'group-hover:opacity-0 group-focus-within:opacity-0',
                        )}
                      />
                      <div
                        className={cn(
                          'absolute inset-0 flex items-center justify-center transition-opacity',
                          checkedIds.size > 0 || isChecked
                            ? 'opacity-100'
                            : 'opacity-0 group-hover:opacity-100 group-focus-within:opacity-100',
                        )}
                      >
                        <Checkbox
                          aria-label={t('mail:threadList.selectItemAria', { label: item.subject || sender })}
                          isSelected={isChecked}
                          onChange={() => onToggleCheck(item.id)}
                          className="size-full items-center justify-center"
                        >
                          <Checkbox.Content>
                            <Checkbox.Control>
                              <Checkbox.Indicator />
                            </Checkbox.Control>
                          </Checkbox.Content>
                        </Checkbox>
                      </div>
                    </div>

                    {/* 主内容 */}
                    <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                      <div className="flex min-w-0 items-center justify-between gap-2">
                        <div className="flex min-w-0 flex-1 items-center gap-1.5">
                          {isUnread && (
                            <Tooltip delay={200}>
                              <Tooltip.Trigger
                                aria-label={t('mail:threadList.unreadDotTooltip')}
                                className="inline-flex shrink-0 items-center outline-none"
                              >
                                <span className="size-2 rounded-full bg-accent" />
                              </Tooltip.Trigger>
                              <Tooltip.Content>
                                <p className="text-xs">{t('mail:threadList.unreadDotTooltip')}</p>
                              </Tooltip.Content>
                            </Tooltip>
                          )}
                          <span
                            className={cn(
                              'truncate text-sm leading-snug',
                              isUnread ? 'font-semibold text-foreground' : 'font-medium text-foreground/90',
                            )}
                          >
                            {sender}
                          </span>
                          {item.message_count > 1 && (
                            <Chip size="sm" variant="soft" className="h-4.5 shrink-0 px-1.5 text-[11px] tabular-nums">
                              {item.message_count}
                            </Chip>
                          )}
                        </div>

                        {/* 默认显示账号短标识、附件与相对时间；桌面端 hover 时就地替换为同行紧凑操作按钮 */}
                        <div className="flex shrink-0 items-center gap-1.5 md:group-hover:hidden">
                          {showAccountBadge && item.account_email && (
                            <Tooltip delay={200}>
                              <Tooltip.Trigger
                                aria-label={t('mail:threadList.accountBadgeTooltip', { email: item.account_email })}
                                className="inline-flex max-w-[76px] shrink-0 items-center gap-1 text-[11px] font-medium text-muted outline-none"
                              >
                                <span
                                  aria-hidden
                                  className="size-1.5 shrink-0 rounded-full"
                                  style={{ backgroundColor: item.account_color || 'var(--accent)' }}
                                />
                                <span className="truncate">
                                  {formatShortAccountPrefix(item.account_name, item.account_email)}
                                </span>
                              </Tooltip.Trigger>
                              <Tooltip.Content>
                                <p className="text-xs">
                                  {t('mail:threadList.accountBadgeTooltip', { email: item.account_email })}
                                </p>
                              </Tooltip.Content>
                            </Tooltip>
                          )}
                          {item.has_attachments && (
                            <Tooltip delay={200}>
                              <Tooltip.Trigger
                                aria-label={t('mail:threadList.hasAttachmentsTooltip')}
                                className="inline-flex items-center text-muted outline-none"
                              >
                                <Paperclip className="size-3" />
                              </Tooltip.Trigger>
                              <Tooltip.Content>
                                <p className="text-xs">{t('mail:threadList.hasAttachmentsTooltip')}</p>
                              </Tooltip.Content>
                            </Tooltip>
                          )}
                          <span
                            className={cn(
                              'text-xs leading-tight whitespace-nowrap tabular-nums',
                              isUnread ? 'font-medium text-foreground' : 'text-muted',
                            )}
                          >
                            {formatRelativeTime(item.last_message_at, i18n.language)}
                          </span>
                        </div>

                        <div
                          onClick={(e) => e.stopPropagation()}
                          className="-my-1 hidden shrink-0 items-center gap-0.5 md:group-hover:flex"
                        >
                          <Tooltip delay={150} closeDelay={80}>
                            <Tooltip.Trigger>
                              <Button
                                isIconOnly
                                size="sm"
                                variant="ghost"
                                aria-label={isUnread ? t('mail:threadList.markRead') : t('mail:threadList.markUnread')}
                                className="size-6 min-w-6 text-muted hover:text-foreground"
                                onPress={() => onBatchAction([item.id], isUnread ? 'mark_read' : 'mark_unread')}
                              >
                                {isUnread ? <EnvelopeOpen className="size-3.5" /> : <Envelope className="size-3.5" />}
                              </Button>
                            </Tooltip.Trigger>
                            <Tooltip.Content>
                              <p className="text-xs">
                                {isUnread ? t('mail:threadList.markRead') : t('mail:threadList.markUnread')}
                              </p>
                            </Tooltip.Content>
                          </Tooltip>

                          {isTrashOrSpam ? (
                            <>
                              <Tooltip delay={150} closeDelay={80}>
                                <Tooltip.Trigger>
                                  <Button
                                    isIconOnly
                                    size="sm"
                                    variant="ghost"
                                    aria-label={t('mail:threadList.restoreToInbox')}
                                    className="size-6 min-w-6 text-muted hover:text-foreground"
                                    onPress={() => onBatchAction([item.id], 'inbox')}
                                  >
                                    <ArrowRotateLeft className="size-3.5" />
                                  </Button>
                                </Tooltip.Trigger>
                                <Tooltip.Content>
                                  <p className="text-xs">{t('mail:threadList.restoreToInbox')}</p>
                                </Tooltip.Content>
                              </Tooltip>
                              <Tooltip delay={150} closeDelay={80}>
                                <Tooltip.Trigger>
                                  <Button
                                    isIconOnly
                                    size="sm"
                                    variant="ghost"
                                    aria-label={t('mail:threadList.deleteForever')}
                                    className="size-6 min-w-6 text-muted hover:text-danger"
                                    onPress={() => setPermDeleteIds([item.id])}
                                  >
                                    <TrashBin className="size-3.5" />
                                  </Button>
                                </Tooltip.Trigger>
                                <Tooltip.Content>
                                  <p className="text-xs">{t('mail:threadList.deleteForever')}</p>
                                </Tooltip.Content>
                              </Tooltip>
                            </>
                          ) : (
                            <>
                              {activeFolder !== 'archive' && (
                                <Tooltip delay={150} closeDelay={80}>
                                  <Tooltip.Trigger>
                                    <Button
                                      isIconOnly
                                      size="sm"
                                      variant="ghost"
                                      aria-label={t('mail:actions.archive')}
                                      className="size-6 min-w-6 text-muted hover:text-foreground"
                                      onPress={() => onBatchAction([item.id], 'archive')}
                                    >
                                      <Archive className="size-3.5" />
                                    </Button>
                                  </Tooltip.Trigger>
                                  <Tooltip.Content>
                                    <p className="text-xs">{t('mail:actions.archive')}</p>
                                  </Tooltip.Content>
                                </Tooltip>
                              )}
                              <Tooltip delay={150} closeDelay={80}>
                                <Tooltip.Trigger>
                                  <Button
                                    isIconOnly
                                    size="sm"
                                    variant="ghost"
                                    aria-label={t('mail:threadList.moveToTrash')}
                                    className="size-6 min-w-6 text-muted hover:text-danger"
                                    onPress={() => onBatchAction([item.id], 'trash')}
                                  >
                                    <TrashBin className="size-3.5" />
                                  </Button>
                                </Tooltip.Trigger>
                                <Tooltip.Content>
                                  <p className="text-xs">{t('mail:threadList.moveToTrash')}</p>
                                </Tooltip.Content>
                              </Tooltip>
                            </>
                          )}
                        </div>
                      </div>

                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          if (Date.now() - lastSwipeCommitAtRef.current < 320) {
                            e.preventDefault();
                            return;
                          }
                          handleRowPointerSelect(item);
                        }}
                        className={cn(
                          'w-full cursor-pointer truncate pr-7 text-left text-[13px] leading-snug outline-none focus-visible:text-accent focus-visible:underline',
                          isUnread ? 'font-semibold text-foreground' : 'font-normal text-foreground/88',
                        )}
                      >
                        {item.subject || t('mail:ai.noSubject')}
                      </button>

                      <Description className="truncate pr-7 text-xs leading-snug text-muted">
                        {item.snippet}
                      </Description>

                      {((Boolean(item.otp_code) && activeFolder !== 'spam' && activeFolder !== 'trash') ||
                        Boolean(item.snoozed_until) ||
                        Boolean(item.followup_triggered) ||
                        Boolean(item.followup_at) ||
                        showRowCategory ||
                        visibleLabels.length > 0) && (
                        <div className="mt-1 flex flex-wrap items-center gap-1 pr-6">
                          {item.otp_code && activeFolder !== 'spam' && activeFolder !== 'trash' && (
                            <OTPButton
                              key={item.otp_code}
                              code={item.otp_code}
                              unread={isUnread}
                              onCopy={() => onCopyOTP(item.id, item.otp_code!, isUnread)}
                            />
                          )}
                          {item.snoozed_until && (
                            <span className="inline-flex h-5 items-center gap-1 rounded-md border border-border/70 bg-surface-secondary px-1.5 text-[11px] text-muted">
                              <Clock className="size-2.5 shrink-0" />
                              {t('mail:threadList.snoozedChip')}
                            </span>
                          )}
                          {item.followup_triggered ? (
                            <span className="inline-flex h-5 items-center gap-1 rounded-md border border-warning/60 bg-warning/12 px-1.5 text-[11px] font-medium text-warning">
                              <ClockArrowRotateLeft className="size-2.5 shrink-0" />
                              {t('mail:threadList.followupOverdueChip')}
                            </span>
                          ) : item.followup_at ? (
                            <span className="inline-flex h-5 items-center gap-1 rounded-md border border-border/70 bg-surface-secondary px-1.5 text-[11px] text-muted">
                              <Clock className="size-2.5 shrink-0" />
                              {t('mail:threadList.followupScheduledChip', {
                                time: formatRelativeTime(item.followup_at, i18n.language),
                              })}
                            </span>
                          ) : null}
                          {showRowCategory && item.ai_category && (
                            <Chip size="sm" variant="soft" className="h-5 text-[11px]">
                              {t(`mail:threadList.categories.${item.ai_category}`, { defaultValue: item.ai_category })}
                            </Chip>
                          )}
                          {visibleLabels.map((lb) => (
                            <span
                              key={lb.id}
                              className="inline-flex h-5 max-w-[120px] items-center gap-1 rounded-md border border-border/70 bg-surface-secondary px-1.5 text-[11px] font-medium text-foreground/85"
                            >
                              <span
                                aria-hidden
                                className="h-2.5 w-1 shrink-0 rounded-xs"
                                style={{ backgroundColor: lb.color_hex }}
                              />
                              <span className="truncate">{lb.name}</span>
                            </span>
                          ))}
                          {hiddenLabels.length > 0 && (
                            <Tooltip delay={200}>
                              <Tooltip.Trigger
                                aria-label={t('mail:threadList.moreLabelsTooltip', {
                                  count: hiddenLabels.length,
                                  names: hiddenLabels.map((l) => l.name).join(', '),
                                })}
                                className="inline-flex h-5 shrink-0 items-center rounded-md border border-border/70 bg-surface-secondary px-1.5 text-[11px] font-medium text-muted tabular-nums outline-none"
                              >
                                {t('mail:threadList.moreLabelsCount', { count: hiddenLabels.length })}
                              </Tooltip.Trigger>
                              <Tooltip.Content>
                                <p className="text-xs">
                                  {t('mail:threadList.moreLabelsTooltip', {
                                    count: hiddenLabels.length,
                                    names: hiddenLabels.map((l) => l.name).join(', '),
                                  })}
                                </p>
                              </Tooltip.Content>
                            </Tooltip>
                          )}
                        </div>
                      )}
                    </div>

                    {/* 右下角星标按钮 */}
                    <div
                      onClick={(e) => e.stopPropagation()}
                      className="absolute right-2.5 bottom-2.5"
                    >
                      <Tooltip delay={200}>
                        <Tooltip.Trigger>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={item.is_starred ? t('mail:threadList.unstarAria') : t('mail:threadList.starAria')}
                            className="size-6 min-w-6 p-0"
                            onPress={() => onBatchAction([item.id], item.is_starred ? 'unstar' : 'star')}
                          >
                            {item.is_starred ? (
                              <StarFill className="size-4 text-warning" />
                            ) : (
                              <Star className="size-4 text-muted opacity-40 hover:opacity-90" />
                            )}
                          </Button>
                        </Tooltip.Trigger>
                        <Tooltip.Content>
                          <p className="text-xs">
                            {item.is_starred ? t('mail:threadList.unstarAria') : t('mail:threadList.starAria')}
                          </p>
                        </Tooltip.Content>
                      </Tooltip>
                    </div>
                  </div>
                </li>
              );
            })}

            {useVirtual && virtualWindow.bottomSpacer > 0 && (
              <li aria-hidden style={{ height: virtualWindow.bottomSpacer }} className="shrink-0" />
            )}

            {/* 分页加载更多 / 多文件夹历史回填 */}
            <li className="flex flex-col items-center gap-2 pt-3 pb-2 text-center">
              {(!folderId || threadsManagedByParent) && hasMore && onLoadMore ? (
                <Button
                  size="sm"
                  variant="secondary"
                  isPending={loadingMore}
                  onPress={onLoadMore}
                >
                  {loadingMore ? <Spinner size="sm" color="current" /> : null}
                  {loadingMore ? t('mail:threadList.loadingMore') : t('mail:threadList.loadMore')}
                </Button>
              ) : (
                <>
                  {!folderId && onBackfill && (
                    <Button
                      size="sm"
                      variant="secondary"
                      isPending={backfilling}
                      onPress={() => onBackfill(backfillMeta.role)}
                    >
                      {backfilling ? <Spinner size="sm" color="current" /> : <ArrowRotateLeft className="size-3.5" />}
                      {backfilling
                        ? t('mail:threadList.backfillingLabel', { folder: backfillMeta.label })
                        : t('mail:threadList.backfillOlderLabel', { folder: backfillMeta.label })}
                    </Button>
                  )}
                  {!folderId && backfillQuotaError && (
                    <Alert status="warning" className="w-full text-left">
                      <Alert.Indicator />
                      <Alert.Content>
                        <Alert.Description className="text-xs">{backfillQuotaError}</Alert.Description>
                        {billingEnabled && (
                          <div className="mt-2 flex items-center gap-1.5">
                            <Button
                              size="sm"
                              variant="primary"
                              onPress={() => {
                                if (onOpenBilling) {
                                  onOpenBilling();
                                } else {
                                  window.location.assign('/billing');
                                }
                              }}
                            >
                              {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                            </Button>
                            {onDismissBackfillQuotaError && (
                              <Button size="sm" variant="ghost" onPress={onDismissBackfillQuotaError}>
                                {t('common:close')}
                              </Button>
                            )}
                          </div>
                        )}
                      </Alert.Content>
                    </Alert>
                  )}
                  {!folderId && backfillNotice && (
                    <p className="px-3 text-[11px] text-muted">
                      {backfillNotice.hasMore
                        ? t('mail:threadList.backfillNoticeHasMore', { count: backfillNotice.fetched })
                        : t('mail:threadList.backfillNoticeDone', { count: backfillNotice.fetched })}
                    </p>
                  )}
                </>
              )}
            </li>
          </ul>
        ) : showOnboarding ? (
          <Suspense fallback={null}>
            <OnboardingCard
              hasConnectedAccount={false}
              onConnectAccount={onAddAccount ?? (() => setLocalAddAccountOpen(true))}
              onOpenSettings={onOpenAISettings ?? onOpenSettings}
              onOpenCommand={onOpenCommand}
            />
          </Suspense>
        ) : !activeLoading ? (
          !folderId && activeFolder === 'inbox' && activeCategory !== 'all' && aiStatus ? (
            <div className="flex h-full flex-col items-center justify-center gap-3 px-6 py-16 text-center">
              <div className="flex size-12 items-center justify-center rounded-2xl bg-surface shadow-surface">
                {aiStatus.classification?.running ? (
                  <Spinner size="sm" color="accent" />
                ) : !aiStatus.configured || (aiStatus.classification?.inbox_unclassified ?? 0) > 0 ? (
                  <Sparkles className="size-5 text-accent" />
                ) : (
                  <Tray className="size-5 text-muted" />
                )}
              </div>

              {!aiStatus.configured ? (
                <>
                  <div className="flex flex-col gap-1">
                    <p className="text-sm font-medium text-foreground">{t('mail:threadList.aiClassifyUnconfiguredTitle')}</p>
                    <p className="max-w-[260px] text-xs leading-relaxed text-muted">
                      {t('mail:threadList.aiClassifyUnconfiguredDesc', {
                        category: t(`mail:threadList.categories.${activeCategory}`, { defaultValue: activeCategory }),
                      })}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
                    {isAdmin ? (
                      <Button size="sm" variant="primary" onPress={onOpenAISettings}>
                        <Gear className="size-3.5" />
                        {t('mail:ai.configureAiBtn')}
                      </Button>
                    ) : (
                      <Button size="sm" variant="primary" onPress={onOpenBYOKSettings ?? onOpenAISettings}>
                        <Gear className="size-3.5" />
                        {t('mail:ai.configureByokBtn', { defaultValue: 'Configure Personal AI (BYOK)' })}
                      </Button>
                    )}
                    <Button size="sm" variant="ghost" onPress={() => onCategoryChange('all')}>
                      {t('mail:threadList.viewAllMail')}
                    </Button>
                  </div>
                </>
              ) : aiStatus.classification?.running ? (
                <>
                  <div className="flex flex-col gap-1">
                    <p className="text-sm font-medium text-foreground">{t('mail:threadList.aiClassifyingTitle')}</p>
                    <p className="max-w-[260px] text-xs leading-relaxed text-muted">
                      {t('mail:threadList.aiClassifyingDesc', {
                        done: aiStatus.classification.inbox_classified,
                        total: aiStatus.classification.inbox_total,
                      })}
                    </p>
                  </div>
                  <Button size="sm" variant="ghost" onPress={() => onCategoryChange('all')}>
                    {t('mail:threadList.viewAllMailFirst')}
                  </Button>
                </>
              ) : (aiStatus.classification?.inbox_unclassified ?? 0) > 0 ? (
                <>
                  <div className="flex flex-col gap-1">
                    <p className="text-sm font-medium text-foreground">
                      {t('mail:threadList.categoryEmptyTitle', {
                        category: t(`mail:threadList.categories.${activeCategory}`, { defaultValue: activeCategory }),
                      })}
                    </p>
                    <p className="max-w-[260px] text-xs leading-relaxed text-muted">
                      {t('mail:threadList.categoryUnclassifiedDesc', {
                        count: aiStatus.classification!.inbox_unclassified,
                      })}
                    </p>
                  </div>
                  {aiStatus.classification?.last_error && (
                    <Alert status="danger" className="max-w-[280px] text-left">
                      <Alert.Indicator />
                      <Alert.Content>
                        <Alert.Description className="text-xs break-all">
                          {aiStatus.classification.last_error}
                        </Alert.Description>
                      </Alert.Content>
                    </Alert>
                  )}
                  <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
                    <Button
                      size="sm"
                      variant="primary"
                      isPending={classifying}
                      onPress={onTriggerClassify}
                    >
                      {classifying ? <Spinner size="sm" color="current" /> : <Sparkles className="size-3.5" />}
                      {t('mail:threadList.classifyHistoryButton')}
                    </Button>
                    <Button size="sm" variant="ghost" onPress={() => onCategoryChange('all')}>
                      {t('mail:threadList.viewAllMail')}
                    </Button>
                  </div>
                </>
              ) : (
                <>
                  <div className="flex flex-col gap-1">
                    <p className="text-sm font-medium text-foreground">
                      {t('mail:threadList.categoryEmptyTitle', {
                        category: t(`mail:threadList.categories.${activeCategory}`, { defaultValue: activeCategory }),
                      })}
                    </p>
                    <p className="max-w-[240px] text-xs text-muted">
                      {t('mail:threadList.categoryEmptyDesc')}
                    </p>
                  </div>
                  <Button size="sm" variant="ghost" onPress={() => onCategoryChange('all')}>
                    {t('mail:threadList.viewAllMail')}
                  </Button>
                </>
              )}
            </div>
          ) : (
            <div className="flex h-full flex-col items-center justify-center gap-3 px-6 py-16 text-center">
              <div className="flex size-12 items-center justify-center rounded-2xl bg-surface shadow-surface">
                <Tray className="size-5 text-muted" />
              </div>
              <div className="flex flex-col gap-1">
                <p className="text-sm font-medium text-foreground">{t('mail:threadList.quietTitle')}</p>
                <p className="max-w-[220px] text-xs text-muted">{t('mail:threadList.quietDesc')}</p>
              </div>
              {!folderId && onBackfill && !searchQuery.trim() && (
                <div className="flex flex-col items-center gap-1.5 pt-1">
                  <Button
                    size="sm"
                    variant="secondary"
                    isPending={backfilling}
                    onPress={() => onBackfill(backfillMeta.role)}
                  >
                    {backfilling ? <Spinner size="sm" color="current" /> : <ArrowRotateLeft className="size-3.5" />}
                    {t('mail:threadList.backfillHistoryLabel', { folder: backfillMeta.label })}
                  </Button>
                  {backfillNotice && (
                    <p className="text-[11px] text-muted">
                      {backfillNotice.hasMore
                        ? t('mail:threadList.backfillShortHasMore', { count: backfillNotice.fetched })
                        : t('mail:threadList.backfillShortDone', { count: backfillNotice.fetched })}
                    </p>
                  )}
                </div>
              )}
            </div>
          )
        ) : null}
      </div>

      {/* 底部弹簧浮起批量 ActionBar */}
      <ActionBar isOpen={checkedArr.length > 0} ariaLabel={t('mail:actionBar.toolbarAria')}>
        <Chip size="sm" color="accent" variant="soft" className="tabular-nums">
          {t('mail:threadList.selectedCount')} <AnimatedNumber value={checkedArr.length} className="ml-0.5" />
        </Chip>
        <Separator orientation="vertical" className="h-4 self-center" />
        <Button
          size="sm"
          variant="ghost"
          onPress={() => onBatchAction(checkedArr, 'mark_read')}
        >
          <EnvelopeOpen className="size-3.5" />
          {t('mail:threadList.readShort')}
        </Button>

        {customFolders.length > 0 && (
          <Dropdown>
            <Button size="sm" variant="ghost">
              <FolderArrowRight className="size-3.5" />
              {t('mail:threadList.moveToFolder')}
            </Button>
            <Dropdown.Popover placement="top">
              <Dropdown.Menu
                aria-label={t('mail:threadList.moveToFolderMenuAria')}
                onAction={(key) => {
                  const target = checkedAccountState.eligibleFolders.find((f) => f.id === String(key));
                  if (target) void handleMoveToFolder(checkedArr, target);
                }}
              >
                {checkedAccountState.multiAccount ? (
                  <Dropdown.Item id="__multi" isDisabled textValue={t('mail:threadList.multiAccountMoveErr')}>
                    <HeroLabel>{t('mail:threadList.multiAccountMoveErr')}</HeroLabel>
                  </Dropdown.Item>
                ) : checkedAccountState.eligibleFolders.length === 0 ? (
                  <Dropdown.Item id="__empty" isDisabled textValue={t('mail:threadList.noCustomFolders')}>
                    <HeroLabel>{t('mail:threadList.noCustomFolders')}</HeroLabel>
                  </Dropdown.Item>
                ) : (
                  checkedAccountState.eligibleFolders.map((cf) => (
                    <Dropdown.Item key={cf.id} id={cf.id} textValue={cf.display_name}>
                      <FolderOpen className="size-4 text-muted" />
                      <HeroLabel>{cf.display_name}</HeroLabel>
                    </Dropdown.Item>
                  ))
                )}
              </Dropdown.Menu>
            </Dropdown.Popover>
          </Dropdown>
        )}

        {isTrashOrSpam ? (
          <>
            <Button
              size="sm"
              variant="ghost"
              onPress={() => onBatchAction(checkedArr, 'inbox')}
            >
              <ArrowRotateLeft className="size-3.5" />
              {t('mail:threadList.restoreShort')}
            </Button>
            <Button
              size="sm"
              variant="danger-soft"
              onPress={() => setPermDeleteIds(checkedArr)}
            >
              <TrashBin className="size-3.5" />
              {t('mail:threadList.deleteForever')}
            </Button>
          </>
        ) : (
          <>
            <Button
              size="sm"
              variant="ghost"
              onPress={() => onBatchAction(checkedArr, 'archive')}
            >
              <Archive className="size-3.5" />
              {t('mail:actions.archive')}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onPress={() => onBatchAction(checkedArr, 'spam')}
            >
              <SquareExclamation className="size-3.5" />
              {t('mail:folders.spam')}
            </Button>
            <Button
              size="sm"
              variant="danger-soft"
              onPress={() => onBatchAction(checkedArr, 'trash')}
            >
              <TrashBin className="size-3.5" />
              {t('mail:actions.delete')}
            </Button>
          </>
        )}

        <Tooltip delay={200}>
          <Tooltip.Trigger>
            <Button
              isIconOnly
              size="sm"
              variant="ghost"
              aria-label={t('mail:threadList.clearCheckedAria')}
              onPress={onClearChecked}
            >
              <Xmark className="size-3.5" />
            </Button>
          </Tooltip.Trigger>
          <Tooltip.Content>
            <p className="text-xs">{t('mail:threadList.clearCheckedAria')}</p>
          </Tooltip.Content>
        </Tooltip>
      </ActionBar>

      {/* 邮件列表右键 ContextMenu（复刻 HeroUI Pro ContextMenu） */}
      <FloatingContextMenu
        position={contextMenu ? { x: contextMenu.x, y: contextMenu.y } : null}
        onClose={() => setContextMenu(null)}
        items={
          contextMenu
            ? (() => {
                const threadCustomFolders = customFolders.filter(
                  (f) => f.account_id === contextMenu.thread.account_id && f.id !== folderId,
                );
                return [
                  {
                    id: 'read-toggle',
                    label:
                      contextMenu.thread.unread_count > 0
                        ? t('mail:threadList.markRead')
                        : t('mail:threadList.markUnread'),
                    icon:
                      contextMenu.thread.unread_count > 0 ? (
                        <EnvelopeOpen className="size-3.5" />
                      ) : (
                        <Envelope className="size-3.5" />
                      ),
                    onSelect: () =>
                      onBatchAction(
                        [contextMenu.thread.id],
                        contextMenu.thread.unread_count > 0 ? 'mark_read' : 'mark_unread',
                      ),
                  },
                  {
                    id: 'star-toggle',
                    label: contextMenu.thread.is_starred
                      ? t('mail:threadList.unstarAria')
                      : t('mail:threadList.starAria'),
                    icon: contextMenu.thread.is_starred ? (
                      <StarFill className="size-3.5 text-warning" />
                    ) : (
                      <Star className="size-3.5" />
                    ),
                    onSelect: () =>
                      onBatchAction(
                        [contextMenu.thread.id],
                        contextMenu.thread.is_starred ? 'unstar' : 'star',
                      ),
                  },
                  {
                    id: 'snooze',
                    label: t('mail:threadList.snoozeTomorrow0900'),
                    icon: <Clock className="size-3.5" />,
                    onSelect: () => onQuickSnooze(contextMenu.thread.id),
                  },
                  ...threadCustomFolders.map((cf, idx) => ({
                    id: `move-folder:${cf.id}`,
                    label: `${t('mail:threadList.moveToFolder')} · ${cf.display_name}`,
                    icon: <FolderArrowRight className="size-3.5" />,
                    separatorBefore: idx === 0,
                    onSelect: () => void handleMoveToFolder([contextMenu.thread.id], cf),
                  })),
                  ...(isTrashOrSpam
                    ? [
                        {
                          id: 'restore',
                          label: t('mail:threadList.restoreToInbox'),
                          icon: <ArrowRotateLeft className="size-3.5" />,
                          separatorBefore: true,
                          onSelect: () => onBatchAction([contextMenu.thread.id], 'inbox'),
                        },
                        {
                          id: 'perm-delete',
                          label: t('mail:threadList.deleteForever'),
                          icon: <TrashBin className="size-3.5" />,
                          danger: true,
                          onSelect: () => setPermDeleteIds([contextMenu.thread.id]),
                        },
                      ]
                    : [
                        {
                          id: 'archive',
                          label: t('mail:actions.archive'),
                          icon: <Archive className="size-3.5" />,
                          separatorBefore: true,
                          onSelect: () => onBatchAction([contextMenu.thread.id], 'archive'),
                        },
                        {
                          id: 'spam',
                          label: t('mail:threadList.markSpam'),
                          icon: <SquareExclamation className="size-3.5" />,
                          onSelect: () => onBatchAction([contextMenu.thread.id], 'spam'),
                        },
                        {
                          id: 'trash',
                          label: t('mail:threadList.moveToTrash'),
                          icon: <TrashBin className="size-3.5" />,
                          danger: true,
                          onSelect: () => onBatchAction([contextMenu.thread.id], 'trash'),
                        },
                      ]),
                ] satisfies ContextMenuItem[];
              })()
            : []
        }
      />

      {/* 彻底删除二次确认弹窗 */}
      <AlertDialog.Backdrop
        isOpen={Boolean(permDeleteIds && permDeleteIds.length > 0)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setPermDeleteIds(null);
        }}
      >
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>
                {t('mail:threadList.permDeleteTitle', { count: permDeleteIds?.length ?? 0 })}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs leading-relaxed text-muted">
              {t('mail:threadList.permDeleteDesc')}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={permDeleting}
                onPress={async () => {
                  const ids = permDeleteIds ?? [];
                  if (ids.length === 0) return;
                  setPermDeleting(true);
                  try {
                    if (onPermanentDeleteBatch) {
                      await onPermanentDeleteBatch(ids);
                    } else {
                      onBatchAction(ids, 'delete');
                    }
                    setPermDeleteIds(null);
                  } finally {
                    setPermDeleting(false);
                  }
                }}
              >
                {t('mail:threadList.confirmPermDelete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {localAddAccountOpen && (
        <ErrorBoundary variant="inline" onReset={() => setLocalAddAccountOpen(false)}>
          <Suspense fallback={null}>
            <AddAccountModal
              isOpen={localAddAccountOpen}
              presets={presetsQuery.data?.presets ?? []}
              billingEnabled={billingEnabled}
              onOpenBilling={onOpenBilling}
              onOpenChange={setLocalAddAccountOpen}
              onAdded={() => {
                void qc.invalidateQueries({ queryKey: ['accounts'] });
                void qc.invalidateQueries({ queryKey: ['threads'] });
                void qc.invalidateQueries({ queryKey: ['unread'] });
                void qc.invalidateQueries({ queryKey: ['folders'] });
              }}
            />
          </Suspense>
        </ErrorBoundary>
      )}
    </section>
  );
}
