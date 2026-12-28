import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Archive,
  ArrowDownToLine,
  ArrowsRotateRight,
  ArrowUpRightFromSquare,
  Bars,
  BookOpen,
  Envelope,
  EnvelopeOpen,
  EnvelopeOpenXmark,
  LayoutSideContentLeft,
  Paperclip,
  Picture,
  ShieldCheck,
  TriangleExclamation,
} from '@gravity-ui/icons';
import {
  AlertDialog,
  Button,
  Label as HeroLabel,
  ScrollShadow,
  Spinner,
  Switch,
  Tooltip,
  toast,
} from '@heroui/react';
import { SenderAvatar } from '@/components/SenderAvatar';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { mailUxApi } from '@/lib/api/mailUx';
import type { FeedItem, UnsubscribeResult } from '@/lib/api/types';
import {
  detectLinkPhishing,
  plainTextToHtml,
  processMailHtml,
  type LinkPhishingCheck,
} from '@/lib/mailPrivacy';
import { useAppTheme } from '@/lib/theme';
import { cn, formatBytes, formatFullTime, formatRelativeTime, formatShortAccountPrefix } from '@/lib/utils';

const FEED_PAGE_SIZE = 20;

export interface FeedViewProps {
  activeScope?: string;
  desktopSidebarOpen?: boolean;
  onToggleSidebar?: () => void;
  onOpenThread?: (threadId: string) => void;
  onOpenComposeMailto?: (mailtoUri: string, accountId?: string) => void;
  onChanged?: () => void;
}

interface FeedSandboxedBodyProps {
  html: string;
  title: string;
  theme: 'light' | 'dark';
  lazy?: boolean;
  onSuspiciousLink: (check: LinkPhishingCheck) => void;
  onMailtoClick?: (mailtoUri: string) => void;
}

function FeedSandboxedBody({
  html,
  title,
  theme,
  lazy = false,
  onSuspiciousLink,
  onMailtoClick,
}: FeedSandboxedBodyProps) {
  const iframeRef = useRef<HTMLIFrameElement>(null);
  const cleanupRef = useRef<(() => void) | null>(null);
  const onSuspiciousRef = useRef(onSuspiciousLink);
  onSuspiciousRef.current = onSuspiciousLink;
  const onMailtoRef = useRef(onMailtoClick);
  onMailtoRef.current = onMailtoClick;

  const [height, setHeight] = useState(220);
  const isLightEffective = theme === 'light';

  const srcDoc = useMemo(
    () => `<!doctype html>
<html>
<head>
<meta http-equiv="Content-Security-Policy" content="script-src 'none'; object-src 'none'; base-uri 'none'; default-src 'none'; img-src 'self' data: blob:; style-src 'unsafe-inline'; font-src 'self' data:; media-src 'self' data: blob:; form-action 'none';" />
<meta charset="utf-8" />
<meta name="color-scheme" content="${isLightEffective ? 'light' : 'dark'}" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<base target="_blank" rel="noopener noreferrer" />
<style>
  html {
    margin: 0;
    padding: 0;
    height: auto !important;
    min-height: 0 !important;
    max-width: 100%;
    overflow-x: auto;
    overflow-y: hidden;
    color-scheme: ${isLightEffective ? 'light' : 'dark'};
    background: transparent;
  }
  body {
    margin: 0;
    padding: 4px 0 16px 0;
    height: auto !important;
    min-height: 0 !important;
    max-width: 100%;
    box-sizing: border-box;
    background: transparent;
    color: ${isLightEffective ? '#18181b' : '#e4e4e7'};
    font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Noto Sans SC", sans-serif;
    font-size: 14px;
    line-height: 1.68;
    word-break: break-word;
    overflow-wrap: anywhere;
    overflow-x: auto;
  }
  .bryfo-mail-root {
    max-width: 100%;
    overflow-x: auto;
    -webkit-overflow-scrolling: touch;
  }
  a { color: ${isLightEffective ? '#2563eb' : '#60a5fa'}; }
  img { max-width: 100%; height: auto; }
  table { max-width: 100%; }
  img[data-bryfo-blocked-img="1"] {
    display: inline-block !important;
    width: 44px !important;
    height: 32px !important;
    max-width: 44px !important;
    max-height: 32px !important;
    object-fit: contain !important;
    border: 1.5px dashed ${isLightEffective ? '#71717a' : '#a1a1aa'} !important;
    border-radius: 6px;
    background: ${isLightEffective ? '#f4f4f6' : '#27272a'} !important;
    vertical-align: middle;
    opacity: 1 !important;
  }
  blockquote { border-left: 2px solid rgba(128,128,128,0.35); margin: 8px 0; padding-left: 12px; opacity: 0.85; }
  pre, code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; max-width: 100%; overflow-x: auto; }
</style>
</head>
<body><div class="bryfo-mail-root">${html}</div><style data-bryfo-guard="1">img[data-bryfo-blocked-img="1"],body img[data-bryfo-blocked-img="1"],.bryfo-mail-root img[data-bryfo-blocked-img="1"]{display:inline-block!important;width:44px!important;height:32px!important;max-width:44px!important;max-height:32px!important;min-width:0!important;min-height:0!important;object-fit:contain!important;}</style></body>
</html>`,
    [html, isLightEffective],
  );

  useEffect(() => {
    setHeight(220);
    return () => {
      cleanupRef.current?.();
      cleanupRef.current = null;
    };
  }, [srcDoc]);

  const handleLoad = useCallback(() => {
    cleanupRef.current?.();
    cleanupRef.current = null;

    const iframe = iframeRef.current;
    const doc = iframe?.contentDocument;
    if (!iframe || !doc?.body || !doc?.documentElement) {
      return;
    }

    const measure = () => {
      const d = iframeRef.current?.contentDocument;
      if (!d?.body || !d?.documentElement) return;
      const rootEl = d.querySelector('.bryfo-mail-root') as HTMLElement | null;

      if (rootEl && iframeRef.current) {
        rootEl.style.zoom = '';
        const availW = Math.max(240, d.documentElement.clientWidth - 4);
        const contentW = rootEl.scrollWidth;
        if (availW < 580 && contentW > availW + 8) {
          const scale = Math.max(0.52, Math.min(1, availW / contentW));
          rootEl.style.zoom = String(Number(scale.toFixed(3)));
        }
      }

      const bodyScrollH = d.body.scrollHeight;
      const docScrollH = d.documentElement.scrollHeight;
      const rootScrollH = rootEl ? rootEl.scrollHeight : 0;
      const intrinsicH = Math.max(bodyScrollH, rootScrollH, d.documentElement.offsetHeight);

      setHeight((prev) => {
        if (intrinsicH > 0 && intrinsicH < prev - 8 && docScrollH <= prev) {
          return Math.max(100, Math.ceil(intrinsicH));
        }
        const next = Math.max(100, Math.ceil(Math.max(docScrollH, bodyScrollH, rootScrollH)));
        return Math.abs(next - prev) >= 2 ? next : prev;
      });
    };

    measure();
    const rafId = window.requestAnimationFrame(measure);
    const settleTimer = window.setTimeout(measure, 160);

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(() => {
        measure();
      });
      ro.observe(doc.documentElement);
      ro.observe(doc.body);
      const rootEl = doc.querySelector('.bryfo-mail-root');
      if (rootEl) ro.observe(rootEl);
    }

    const imgs = Array.from(doc.querySelectorAll('img'));
    for (const img of imgs) {
      img.addEventListener('load', measure);
      img.addEventListener('error', measure);
    }

    const onDocClick = (ev: MouseEvent) => {
      if (ev.type === 'auxclick' && ev.button !== 1) {
        return;
      }
      const target = ev.target as HTMLElement | null;
      const linkEl = target?.closest?.('a[href], area[href]') as
        | HTMLAnchorElement
        | HTMLAreaElement
        | null;
      if (!linkEl) return;
      const rawHref = (linkEl.getAttribute('href') ?? '').trim();
      if (!rawHref || rawHref.startsWith('#')) {
        return;
      }
      if (/^mailto:/i.test(rawHref)) {
        ev.preventDefault();
        ev.stopPropagation();
        onMailtoRef.current?.(rawHref);
        return;
      }
      const resolvedHref = linkEl.href || rawHref;
      const displayText = (
        linkEl.textContent ||
        linkEl.getAttribute('alt') ||
        linkEl.getAttribute('title') ||
        ''
      ).trim();
      const check = detectLinkPhishing(displayText, resolvedHref, {
        senderTrusted: false,
      });
      ev.preventDefault();
      ev.stopPropagation();
      if (check.suspicious) {
        onSuspiciousRef.current(check);
      } else if (/^https?:\/\//i.test(resolvedHref)) {
        window.open(resolvedHref, '_blank', 'noopener,noreferrer');
      }
    };

    doc.addEventListener('click', onDocClick, true);
    doc.addEventListener('auxclick', onDocClick, true);

    const onWinResize = () => measure();
    window.addEventListener('resize', onWinResize);

    cleanupRef.current = () => {
      window.cancelAnimationFrame(rafId);
      window.clearTimeout(settleTimer);
      ro?.disconnect();
      for (const img of imgs) {
        img.removeEventListener('load', measure);
        img.removeEventListener('error', measure);
      }
      doc.removeEventListener('click', onDocClick, true);
      doc.removeEventListener('auxclick', onDocClick, true);
      window.removeEventListener('resize', onWinResize);
    };
  }, []);

  return (
    <div className="w-full max-w-full overflow-x-auto">
      <iframe
        ref={iframeRef}
        title={title}
        sandbox="allow-same-origin"
        loading={lazy ? 'lazy' : undefined}
        srcDoc={srcDoc}
        onLoad={handleLoad}
        style={{ height, colorScheme: isLightEffective ? 'light' : 'dark' }}
        className="block w-full rounded-xl border-0 bg-transparent"
      />
    </div>
  );
}

interface FeedIssueCardProps {
  item: FeedItem;
  deferRender?: boolean;
  showAccountBadge: boolean;
  resolvedTheme: 'light' | 'dark';
  imagesAllowed: boolean;
  busyAction: string | null;
  onAllowImages: () => void;
  onToggleRead: () => void;
  onArchive: () => void;
  onUnsubscribe: () => void;
  onOpenThread: () => void;
  onSuspiciousLink: (check: LinkPhishingCheck) => void;
  onMailtoClick?: (mailtoUri: string) => void;
}

function FeedIssueCard({
  item,
  deferRender = false,
  showAccountBadge,
  resolvedTheme,
  imagesAllowed,
  busyAction,
  onAllowImages,
  onToggleRead,
  onArchive,
  onUnsubscribe,
  onOpenThread,
  onSuspiciousLink,
  onMailtoClick,
}: FeedIssueCardProps) {
  const { t, i18n } = useTranslation(['mail']);

  const rawHtml = useMemo(() => {
    if (item?.body_html?.trim()) {
      return item.body_html;
    }
    return plainTextToHtml(item?.body_text || item?.snippet || '');
  }, [item?.body_html, item?.body_text, item?.snippet]);

  const processed = useMemo(
    () =>
      processMailHtml(rawHtml, {
        allowRemoteImages: imagesAllowed,
        proxyImages: true,
        stripTrackingParams: true,
      }),
    [rawHtml, imagesAllowed],
  );

  const senderDisplay = item?.from_name?.trim() || item?.from_email || '';
  const hasUnsubscribe = Boolean(item?.list_unsubscribe_url?.trim());
  const attachments = item?.attachments ?? [];
  const isUnread = !item?.is_read;

  return (
    <div
      className={cn(
        'overflow-hidden rounded-2xl bg-surface p-4 ring-1 ring-inset ring-border/60 sm:p-5',
        deferRender && 'bryfo-deferred-card',
      )}
    >
      <article aria-label={item?.subject || t('mail:ai.noSubject')} className="space-y-3.5">
        <header className="space-y-3 border-b border-border/45 pb-3.5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="flex min-w-0 flex-1 items-start gap-3">
              <div className="relative mt-0.5 shrink-0">
                <SenderAvatar name={senderDisplay} email={item?.from_email || ''} size="md" />
                {isUnread && (
                  <span
                    aria-label={t('mail:threadList.filters.unread')}
                    className="absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-accent ring-2 ring-background"
                  />
                )}
              </div>

              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-sm font-semibold text-foreground">
                    {senderDisplay}
                  </span>
                  {item?.from_email && senderDisplay !== item.from_email && (
                    <span className="truncate text-xs text-muted">
                      {item.from_email}
                    </span>
                  )}
                  {showAccountBadge && item?.account_email && (
                    <Tooltip delay={200}>
                      <Tooltip.Trigger
                        aria-label={t('mail:threadList.accountBadgeTooltip', { email: item.account_email })}
                        className="inline-flex max-w-[96px] items-center gap-1 text-[11px] font-medium text-muted outline-none"
                      >
                        <span
                          aria-hidden
                          className="size-1.5 shrink-0 rounded-full"
                          style={{ backgroundColor: item?.account_color || 'var(--accent)' }}
                        />
                        <span className="truncate">
                          {formatShortAccountPrefix(item?.account_name, item.account_email)}
                        </span>
                      </Tooltip.Trigger>
                      <Tooltip.Content>
                        <p className="text-xs">
                          {t('mail:threadList.accountBadgeTooltip', { email: item.account_email })}
                        </p>
                      </Tooltip.Content>
                    </Tooltip>
                  )}
                </div>

                {item?.sent_at && (
                  <div
                    title={formatFullTime(item.sent_at, i18n.language)}
                    className="mt-0.5 text-[11px] text-muted tabular-nums"
                  >
                    {formatRelativeTime(item.sent_at, i18n.language)}
                  </div>
                )}
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <Button
                size="sm"
                variant="ghost"
                isPending={busyAction === `read:${item?.thread_id}`}
                isDisabled={Boolean(busyAction)}
                className="h-7 px-2.5 text-xs"
                onPress={onToggleRead}
              >
                {isUnread ? (
                  <EnvelopeOpen className="size-3.5" />
                ) : (
                  <Envelope className="size-3.5" />
                )}
                {isUnread ? t('mail:feed.markRead') : t('mail:feed.markUnread')}
              </Button>

              <Button
                size="sm"
                variant="ghost"
                isPending={busyAction === `archive:${item?.thread_id}`}
                isDisabled={Boolean(busyAction)}
                className="h-7 px-2.5 text-xs"
                onPress={onArchive}
              >
                <Archive className="size-3.5" />
                {t('mail:feed.archive')}
              </Button>

              {hasUnsubscribe && (
                <Button
                  size="sm"
                  variant="ghost"
                  isPending={busyAction === `unsub:${item?.thread_id}`}
                  isDisabled={Boolean(busyAction)}
                  className="h-7 px-2.5 text-xs text-muted hover:text-foreground"
                  onPress={onUnsubscribe}
                >
                  <EnvelopeOpenXmark className="size-3.5" />
                  {t('mail:feed.unsubscribe')}
                </Button>
              )}

              <Button
                size="sm"
                variant="secondary"
                className="h-7 px-2.5 text-xs"
                onPress={onOpenThread}
              >
                <ArrowUpRightFromSquare className="size-3.5" />
                {t('mail:feed.openThread')}
              </Button>
            </div>
          </div>

          <h2 className="text-base leading-snug font-semibold text-foreground sm:text-lg">
            {item?.subject || t('mail:ai.noSubject')}
          </h2>
        </header>

        {!imagesAllowed && processed.blockedImageCount > 0 && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-surface-secondary/75 px-3 py-2 text-xs ring-1 ring-inset ring-border/55">
            <span className="flex items-center gap-1.5 text-muted">
              <Picture className="size-3.5 shrink-0 text-accent" />
              <span>
                {t('mail:feed.blockedImagesInfo', { count: processed.blockedImageCount })}
                {processed.trackerCount > 0
                  ? t('mail:feed.blockedTrackersSuffix', { count: processed.trackerCount })
                  : ''}
              </span>
            </span>
            <Button
              size="sm"
              variant="secondary"
              className="h-7 px-2.5 text-xs"
              onPress={onAllowImages}
            >
              <ShieldCheck className="size-3.5 text-accent" />
              {t('mail:feed.loadImagesViaProxy')}
            </Button>
          </div>
        )}

        {imagesAllowed && processed.totalRemoteImages > 0 && (
          <div className="flex items-center gap-1.5 rounded-xl bg-accent/10 px-3 py-1.5 text-[11px] text-muted">
            <ShieldCheck className="size-3.5 shrink-0 text-accent" />
            <span>
              {t('mail:feed.proxiedImagesLoaded', { count: processed.totalRemoteImages })}
            </span>
          </div>
        )}

        <FeedSandboxedBody
          html={processed.html}
          title={t('mail:feed.iframeTitle', {
            subject: item?.subject || t('mail:ai.noSubject'),
          })}
          theme={resolvedTheme}
          lazy={deferRender}
          onSuspiciousLink={onSuspiciousLink}
          onMailtoClick={onMailtoClick}
        />

        {attachments.length > 0 && (
          <div className="flex flex-wrap gap-2 border-t border-border/45 pt-3">
            {attachments.map((att) => (
              <a
                key={att.id}
                href={api.getAttachmentUrl(att.id, false, true)}
                download={att.filename}
                aria-label={t('mail:attachment.downloadAria', { filename: att.filename })}
                className="inline-flex items-center gap-2 rounded-xl bg-surface-secondary/75 px-3 py-1.5 text-xs text-foreground ring-1 ring-inset ring-border/55 transition-colors hover:bg-default"
              >
                <Paperclip className="size-3.5 text-muted" />
                <span className="max-w-[180px] truncate font-medium">{att.filename}</span>
                <span className="font-mono text-[11px] text-muted tabular-nums">
                  {formatBytes(att.size_bytes)}
                </span>
                <ArrowDownToLine className="size-3.5 text-muted" />
              </a>
            ))}
          </div>
        )}
      </article>
    </div>
  );
}

export function FeedView({
  activeScope = 'all',
  desktopSidebarOpen = true,
  onToggleSidebar,
  onOpenThread,
  onOpenComposeMailto,
  onChanged,
}: FeedViewProps) {
  const { t } = useTranslation(['mail', 'common']);
  const qc = useQueryClient();
  const { resolvedTheme } = useAppTheme();

  const [unreadOnly, setUnreadOnly] = useState(false);
  const [allowedImageKeys, setAllowedImageKeys] = useState<Set<string>>(() => new Set());
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [suspiciousLink, setSuspiciousLink] = useState<LinkPhishingCheck | null>(null);
  const [unsubDialog, setUnsubDialog] = useState<{
    result: UnsubscribeResult;
    accountId?: string;
  } | null>(null);

  const feedQuery = useInfiniteQuery({
    queryKey: ['feed', activeScope, unreadOnly],
    initialPageParam: 0,
    staleTime: 15_000,
    queryFn: ({ pageParam }) =>
      mailUxApi.listFeed({
        scope: activeScope,
        unread_only: unreadOnly,
        limit: FEED_PAGE_SIZE,
        offset: pageParam,
      }),
    getNextPageParam: (lastPage, allPages) => {
      const pageItems = lastPage?.items ?? [];
      if (pageItems.length < FEED_PAGE_SIZE) return undefined;
      return allPages.reduce((sum, p) => sum + (p?.items ?? []).length, 0);
    },
  });

  const items = useMemo(() => {
    const pages = feedQuery.data?.pages ?? [];
    const seen = new Set<string>();
    const merged: FeedItem[] = [];
    for (const page of pages) {
      for (const it of page?.items ?? []) {
        const key = it?.thread_id || it?.message_id;
        if (key && !seen.has(key)) {
          seen.add(key);
          merged.push(it);
        }
      }
    }
    return merged;
  }, [feedQuery.data]);

  const invalidateFeedAndMail = useCallback(async () => {
    await Promise.all([
      qc.invalidateQueries({ queryKey: ['feed'] }),
      qc.invalidateQueries({ queryKey: ['threads'] }),
      qc.invalidateQueries({ queryKey: ['unread'] }),
    ]);
    onChanged?.();
  }, [onChanged, qc]);

  const handleToggleRead = useCallback(
    async (item: FeedItem) => {
      if (!item?.thread_id || busyAction) return;
      const key = `read:${item.thread_id}`;
      setBusyAction(key);
      try {
        await api.batchUpdateThreads(
          [item.thread_id],
          item.is_read ? 'mark_unread' : 'mark_read',
        );
        await invalidateFeedAndMail();
        void qc.invalidateQueries({ queryKey: ['thread', item.thread_id] });
      } catch (err) {
        showErrorToast(err);
      } finally {
        setBusyAction(null);
      }
    },
    [busyAction, invalidateFeedAndMail, qc],
  );

  const handleArchive = useCallback(
    async (item: FeedItem) => {
      if (!item?.thread_id || busyAction) return;
      const key = `archive:${item.thread_id}`;
      setBusyAction(key);
      try {
        await api.batchUpdateThreads([item.thread_id], 'archive');
        toast.success(t('mail:feed.archivedToast'));
        await invalidateFeedAndMail();
      } catch (err) {
        showErrorToast(err);
      } finally {
        setBusyAction(null);
      }
    },
    [busyAction, invalidateFeedAndMail, t],
  );

  const handleUnsubscribe = useCallback(
    async (item: FeedItem) => {
      if (!item?.thread_id || busyAction) return;
      const key = `unsub:${item.thread_id}`;
      setBusyAction(key);
      try {
        const res = await mailUxApi.unsubscribeThread(item.thread_id);
        if (res?.executed) {
          toast.success(t('mail:threadView.unsubSuccess'));
          await Promise.all([
            qc.invalidateQueries({ queryKey: ['feed'] }),
            qc.invalidateQueries({ queryKey: ['subscriptions'] }),
          ]);
        } else if (res?.url || res?.mailto) {
          setUnsubDialog({ result: res, accountId: item.account_id });
        } else {
          toast(res?.message || t('mail:threadView.unsubscribed'));
        }
      } catch (err) {
        showErrorToast(err, t('mail:threadView.unsubFailed'));
      } finally {
        setBusyAction(null);
      }
    },
    [busyAction, qc, t],
  );

  const handleOpenThread = useCallback(
    (item: FeedItem) => {
      if (!item?.thread_id) return;
      if (!item.is_read) {
        void api.batchUpdateThreads([item.thread_id], 'mark_read').then(() => {
          void invalidateFeedAndMail();
        });
      }
      onOpenThread?.(item.thread_id);
    },
    [invalidateFeedAndMail, onOpenThread],
  );

  const safeUnsubUrl = useMemo(() => {
    const raw = unsubDialog?.result?.url?.trim() || '';
    return /^https?:\/\//i.test(raw) ? raw : '';
  }, [unsubDialog]);

  return (
    <section
      aria-label={t('mail:feed.title')}
      className="flex h-full min-w-0 flex-1 flex-col bg-background"
    >
      <div className="border-b border-border/50 bg-background/90 px-4 py-3 sm:px-6">
        <div className="mx-auto flex w-full max-w-3xl flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-2.5">
            {onToggleSidebar && (
              <>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('mail:sidebar.expand')}
                  className="shrink-0 md:hidden"
                  onPress={onToggleSidebar}
                >
                  <Bars className="size-4" />
                </Button>
                {!desktopSidebarOpen && (
                  <Tooltip delay={300}>
                    <Tooltip.Trigger>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        aria-label={t('mail:sidebar.expand')}
                        className="hidden shrink-0 text-muted hover:text-foreground md:inline-flex"
                        onPress={onToggleSidebar}
                      >
                        <LayoutSideContentLeft className="size-4" />
                      </Button>
                    </Tooltip.Trigger>
                    <Tooltip.Content>
                      <p className="text-xs">{t('mail:sidebar.expandShortcut')}</p>
                    </Tooltip.Content>
                  </Tooltip>
                )}
              </>
            )}

            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <BookOpen className="size-4 shrink-0 text-accent" />
                <h1 className="truncate text-base font-semibold text-foreground">
                  {t('mail:feed.title')}
                </h1>
              </div>
              <p className="mt-0.5 hidden text-xs text-muted sm:block">
                {t('mail:feed.subtitle')}
              </p>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-3">
            <Switch size="sm" isSelected={unreadOnly} onChange={setUnreadOnly}>
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
                <HeroLabel className="text-xs font-medium text-foreground">
                  {t('mail:feed.unreadOnly')}
                </HeroLabel>
              </Switch.Content>
            </Switch>

            <Button
              size="sm"
              variant="secondary"
              isPending={feedQuery.isFetching && !feedQuery.isFetchingNextPage}
              className="h-8 px-3 text-xs"
              onPress={() => void feedQuery.refetch()}
            >
              <ArrowsRotateRight
                className={cn(
                  'size-3.5',
                  feedQuery.isFetching && !feedQuery.isFetchingNextPage && 'animate-spin',
                )}
              />
              {t('mail:feed.refresh')}
            </Button>
          </div>
        </div>
      </div>

      <ScrollShadow className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto w-full max-w-3xl space-y-4 px-4 py-5 pb-16 sm:px-6">
          {feedQuery.isLoading ? (
            <div className="flex items-center justify-center gap-2 py-16 text-xs text-muted">
              <Spinner size="sm" />
              <span>{t('mail:feed.loading')}</span>
            </div>
          ) : items.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2.5 px-6 py-20 text-center">
              <div className="flex size-12 items-center justify-center rounded-2xl bg-surface shadow-surface">
                <BookOpen className="size-5 text-muted" />
              </div>
              <h2 className="text-sm font-semibold text-foreground">
                {unreadOnly ? t('mail:feed.emptyUnreadTitle') : t('mail:feed.emptyTitle')}
              </h2>
              <p className="max-w-xs text-xs leading-relaxed text-muted">
                {unreadOnly ? t('mail:feed.emptyUnreadDesc') : t('mail:feed.emptyDesc')}
              </p>
            </div>
          ) : (
            <>
              {items.map((item, idx) => {
                const cardKey = item.message_id || item.thread_id;
                return (
                  <FeedIssueCard
                    key={cardKey}
                    item={item}
                    deferRender={idx >= 2}
                    showAccountBadge={activeScope === 'all'}
                    resolvedTheme={resolvedTheme}
                    imagesAllowed={allowedImageKeys.has(cardKey)}
                    busyAction={busyAction}
                    onAllowImages={() =>
                      setAllowedImageKeys((prev) => {
                        const next = new Set(prev);
                        next.add(cardKey);
                        return next;
                      })
                    }
                    onToggleRead={() => void handleToggleRead(item)}
                    onArchive={() => void handleArchive(item)}
                    onUnsubscribe={() => void handleUnsubscribe(item)}
                    onOpenThread={() => handleOpenThread(item)}
                    onSuspiciousLink={setSuspiciousLink}
                    onMailtoClick={
                      onOpenComposeMailto
                        ? (uri) => onOpenComposeMailto(uri, item.account_id)
                        : undefined
                    }
                  />
                );
              })}

              {feedQuery.hasNextPage && (
                <div className="flex justify-center pt-2">
                  <Button
                    size="sm"
                    variant="secondary"
                    isPending={feedQuery.isFetchingNextPage}
                    onPress={() => void feedQuery.fetchNextPage()}
                  >
                    {t('mail:feed.loadMore')}
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      </ScrollShadow>

      <AlertDialog.Backdrop
        isOpen={Boolean(suspiciousLink)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setSuspiciousLink(null);
        }}
      >
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[460px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning">
                <TriangleExclamation className="size-5" />
              </AlertDialog.Icon>
              <AlertDialog.Heading>{t('mail:threadView.phishingTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-3 text-xs leading-relaxed">
              <p className="text-muted">
                {suspiciousLink?.reason || t('mail:threadView.phishingDefaultReason')}
              </p>
              <div className="space-y-1.5 rounded-xl border border-border bg-default/40 p-3">
                {suspiciousLink?.displayHost && (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted">{t('mail:threadView.phishingDisplayHost')}</span>
                    <span className="font-mono font-medium text-foreground">
                      {suspiciousLink.displayHost}
                    </span>
                  </div>
                )}
                {suspiciousLink?.targetHost && (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted">{t('mail:threadView.phishingTargetHost')}</span>
                    <span className="font-mono font-semibold text-warning">
                      {suspiciousLink.targetHost}
                    </span>
                  </div>
                )}
                <div className="border-t border-border pt-1.5">
                  <div className="text-[11px] text-muted">
                    {t('mail:threadView.phishingFullUrl')}
                  </div>
                  <div className="mt-0.5 font-mono text-[11px] break-all text-foreground">
                    {suspiciousLink?.targetUrl}
                  </div>
                </div>
              </div>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                {t('mail:threadView.phishingCancel')}
              </Button>
              <Button
                variant="danger-soft"
                onPress={() => {
                  const url = suspiciousLink?.targetUrl;
                  setSuspiciousLink(null);
                  if (url && /^https?:\/\//i.test(url)) {
                    window.open(url, '_blank', 'noopener,noreferrer');
                  }
                }}
              >
                {t('mail:threadView.phishingProceed')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      <AlertDialog.Backdrop
        isOpen={Boolean(unsubDialog)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setUnsubDialog(null);
        }}
      >
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[440px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="accent" />
              <AlertDialog.Heading>{t('mail:threadView.unsubModalTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-2.5 text-xs leading-relaxed">
              <p className="text-muted">{unsubDialog?.result?.message}</p>
              {(safeUnsubUrl || unsubDialog?.result?.mailto) && (
                <div className="rounded-xl border border-border bg-default/40 p-2.5 font-mono text-[11px] break-all text-foreground">
                  {safeUnsubUrl || unsubDialog?.result?.mailto}
                </div>
              )}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                {t('mail:threadView.closeBtn')}
              </Button>
              {unsubDialog?.result?.method === 'mailto' && unsubDialog.result.mailto ? (
                <Button
                  variant="primary"
                  onPress={() => {
                    const mailto = unsubDialog.result.mailto!;
                    const accId = unsubDialog.accountId;
                    setUnsubDialog(null);
                    if (onOpenComposeMailto) {
                      onOpenComposeMailto(mailto, accId);
                    }
                  }}
                >
                  {t('mail:threadView.unsubOpenCompose')}
                </Button>
              ) : safeUnsubUrl ? (
                <Button
                  variant="primary"
                  onPress={() => {
                    const url = safeUnsubUrl;
                    setUnsubDialog(null);
                    window.open(url, '_blank', 'noopener,noreferrer');
                  }}
                >
                  {t('mail:threadView.unsubOpenPage')}
                </Button>
              ) : null}
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </section>
  );
}
