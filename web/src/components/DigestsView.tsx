import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Archive,
  ArrowUpRightFromSquare,
  Bars,
  Check,
  Clock,
  Gear,
  LayoutSideContentLeft,
  Moon,
  Sparkles,
  Sun,
} from '@gravity-ui/icons';
import {
  Button,
  Chip,
  Label as HeroLabel,
  ScrollShadow,
  Spinner,
  Surface,
  Switch,
  Tooltip,
  toast,
} from '@heroui/react';
import { MarkdownContent } from '@/components/ui/MarkdownContent';
import { ApiError } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { formatFullTime } from '@/lib/utils';
import { commercialApi, type DigestHighlight, type DigestRecord } from '@/shared/api/commercial';

export interface DigestsViewProps {
  desktopSidebarOpen?: boolean;
  billingEnabled?: boolean;
  onToggleSidebar?: () => void;
  onOpenThread?: (threadId: string) => void;
  onOpenAISettings?: () => void;
  onOpenBilling?: () => void;
  onChanged?: () => void;
}

function HighlightRow({
  highlight,
  accent,
  onOpenThread,
}: {
  highlight: DigestHighlight;
  accent?: boolean;
  onOpenThread?: (threadId: string) => void;
}) {
  const { t } = useTranslation(['mail']);
  const sender = highlight?.from_name?.trim() || highlight?.from_email || '';
  const category = highlight?.category?.trim() || '';

  return (
    <button
      type="button"
      onClick={() => {
        if (highlight?.thread_id) {
          onOpenThread?.(highlight.thread_id);
        }
      }}
      className="group flex w-full cursor-pointer items-start justify-between gap-3 rounded-xl border border-border/60 bg-background/60 px-3 py-2.5 text-left transition-colors hover:border-border hover:bg-default/60 focus-visible:ring-2 focus-visible:ring-accent outline-none"
    >
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-1.5">
          <span
            aria-hidden
            className={`size-1.5 shrink-0 rounded-full ${accent ? 'bg-warning' : 'bg-muted'}`}
          />
          {sender && (
            <span className="max-w-[180px] truncate text-xs font-semibold text-foreground">
              {sender}
            </span>
          )}
          <span className="min-w-0 flex-1 truncate text-xs font-medium text-foreground">
            {highlight?.subject || t('mail:ai.noSubject')}
          </span>
          {category && category !== 'primary' && (
            <Chip size="sm" variant="soft" className="h-4 px-1.5 text-[11px]">
              {t(`mail:threadList.categories.${category}`, { defaultValue: category })}
            </Chip>
          )}
        </div>
        {highlight?.one_liner && (
          <p className="pl-3 text-xs leading-relaxed text-muted">{highlight.one_liner}</p>
        )}
      </div>
      <ArrowUpRightFromSquare className="mt-0.5 size-3.5 shrink-0 text-muted opacity-70 transition-opacity group-hover:text-foreground group-hover:opacity-100" />
    </button>
  );
}

function DigestCard({
  digest,
  isArchived,
  isArchiving,
  onArchiveLowPriority,
  onOpenThread,
}: {
  digest: DigestRecord;
  isArchived: boolean;
  isArchiving: boolean;
  onArchiveLowPriority: () => void;
  onOpenThread?: (threadId: string) => void;
}) {
  const { t, i18n } = useTranslation(['mail']);

  const period = digest?.period_label || 'manual';
  const periodLabel =
    period === 'morning'
      ? t('mail:digests.periodMorning')
      : period === 'evening'
        ? t('mail:digests.periodEvening')
        : t('mail:digests.periodManual');
  const PeriodIcon = period === 'morning' ? Sun : period === 'evening' ? Moon : Sparkles;

  const highlights = digest?.highlights ?? [];
  const actionHighlights = highlights.filter((h) => Boolean(h?.action_needed));
  const lowPriorityHighlights = highlights.filter((h) => !h?.action_needed);

  return (
    <Surface
      variant="secondary"
      className="space-y-4 rounded-2xl border border-border/80 p-4 shadow-xs sm:p-5"
    >
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 pb-3">
        <div className="flex flex-wrap items-center gap-2">
          <Chip
            size="sm"
            variant="soft"
            color={period === 'morning' ? 'warning' : period === 'evening' ? 'accent' : 'default'}
          >
            <PeriodIcon className="size-3" />
            {periodLabel}
          </Chip>

          <Chip size="sm" variant="soft" className="tabular-nums">
            {t('mail:digests.threadCountBadge', { count: digest?.thread_count ?? 0 })}
          </Chip>
        </div>

        {digest?.created_at && (
          <span className="flex items-center gap-1 text-[11px] text-muted tabular-nums">
            <Clock className="size-3" />
            {formatFullTime(digest.created_at, i18n.language)}
          </span>
        )}
      </header>

      {digest?.summary_markdown && (
        <div className="rounded-xl bg-background/50 p-3.5">
          <MarkdownContent content={digest.summary_markdown} />
        </div>
      )}

      {actionHighlights.length > 0 && (
        <div className="space-y-2">
          <div className="flex items-center gap-2">
            <span className="text-xs font-semibold text-foreground">
              {t('mail:digests.needsActionTitle')}
            </span>
            <Chip size="sm" color="warning" variant="soft" className="h-4 px-1.5 text-[11px] tabular-nums">
              {actionHighlights.length}
            </Chip>
          </div>
          <div className="space-y-1.5">
            {actionHighlights.map((hl, idx) => (
              <HighlightRow
                key={`${hl?.thread_id || 'act'}-${idx}`}
                highlight={hl}
                accent
                onOpenThread={onOpenThread}
              />
            ))}
          </div>
        </div>
      )}

      {lowPriorityHighlights.length > 0 && (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="text-xs font-semibold text-foreground">
                {t('mail:digests.updatesAndReadsTitle')}
              </span>
              <Chip size="sm" variant="soft" className="h-4 px-1.5 text-[11px] tabular-nums">
                {lowPriorityHighlights.length}
              </Chip>
            </div>

            <Button
              size="sm"
              variant={isArchived ? 'tertiary' : 'secondary'}
              isDisabled={isArchived}
              isPending={isArchiving}
              className="h-7 px-2.5 text-xs"
              onPress={onArchiveLowPriority}
            >
              {isArchived ? <Check className="size-3.5 text-success" /> : <Archive className="size-3.5" />}
              {isArchived
                ? t('mail:digests.archivedLowPriorityBtn')
                : t('mail:digests.archiveLowPriorityBtn')}
            </Button>
          </div>

          <div className="space-y-1.5">
            {lowPriorityHighlights.map((hl, idx) => (
              <HighlightRow
                key={`${hl?.thread_id || 'upd'}-${idx}`}
                highlight={hl}
                onOpenThread={onOpenThread}
              />
            ))}
          </div>
        </div>
      )}
    </Surface>
  );
}

export function DigestsView({
  desktopSidebarOpen = true,
  billingEnabled = true,
  onToggleSidebar,
  onOpenThread,
  onOpenAISettings,
  onOpenBilling,
  onChanged,
}: DigestsViewProps) {
  const { t } = useTranslation(['mail', 'common']);
  const qc = useQueryClient();

  const [archivedDigestIds, setArchivedDigestIds] = useState<Set<string>>(() => new Set());
  const [archivingDigestId, setArchivingDigestId] = useState<string | null>(null);

  const digestsQuery = useQuery({
    queryKey: ['ai', 'digests'],
    queryFn: () => commercialApi.listAIDigests(),
    staleTime: 15_000,
  });

  const digests = digestsQuery.data?.digests ?? [];
  const digestEnabled = Boolean(digestsQuery.data?.digest_enabled);

  const generateMut = useMutation({
    mutationFn: () => commercialApi.generateAIDigest(),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: ['ai', 'digests'] });
      toast.success(t('mail:digests.generatedToast'));
    },
    onError: (err: Error) => {
      if (
        billingEnabled &&
        onOpenBilling &&
        err instanceof ApiError &&
        (err.code === 'INSUFFICIENT_CREDITS' || err.code === 'PLAN_UPGRADE_REQUIRED')
      ) {
        toast.warning(err.message, {
          actionProps: {
            children: t('mail:billingUpgrade.upgradeOrTopUpCta'),
            onPress: onOpenBilling,
          },
        });
        return;
      }
      showErrorToast(err);
    },
  });

  const toggleScheduleMut = useMutation({
    mutationFn: async (nextEnabled: boolean) => {
      const existing = await commercialApi.getMyAIConfig().catch(() => null);
      const c = existing?.config;
      return commercialApi.saveMyAIConfig({
        mode: c?.mode === 'byok' ? 'byok' : 'site',
        site_chat_model: c?.site_chat_model || '',
        byok_base_url: c?.byok_base_url || '',
        byok_chat_model: c?.byok_chat_model || '',
        byok_classify_model: c?.byok_classify_model || '',
        byok_user_agent: c?.byok_user_agent || '',
        writing_style_enabled: c?.writing_style_enabled,
        writing_style_profile: c?.writing_style_profile,
        auto_predraft_enabled: c?.auto_predraft_enabled,
        digest_enabled: nextEnabled,
      });
    },
    onSuccess: async () => {
      await Promise.all([
        qc.invalidateQueries({ queryKey: ['ai', 'digests'] }),
        qc.invalidateQueries({ queryKey: ['my-ai-config'] }),
      ]);
      toast.success(t('mail:digests.scheduleUpdatedToast'));
    },
    onError: (err: Error) => showErrorToast(err),
  });

  async function handleArchiveLowPriority(digestId: string) {
    if (!digestId || archivingDigestId) return;
    setArchivingDigestId(digestId);
    try {
      const res = await commercialApi.archiveDigestLowPriority(digestId);
      setArchivedDigestIds((prev) => {
        const next = new Set(prev);
        next.add(digestId);
        return next;
      });
      toast.success(
        t('mail:digests.archivedLowPriorityToast', {
          count: res?.archived_threads ?? 0,
        }),
      );
      await Promise.all([
        qc.invalidateQueries({ queryKey: ['threads'] }),
        qc.invalidateQueries({ queryKey: ['unread'] }),
        qc.invalidateQueries({ queryKey: ['feed'] }),
        qc.invalidateQueries({ queryKey: ['ai', 'digests'] }),
      ]);
      onChanged?.();
    } catch (err) {
      showErrorToast(err);
    } finally {
      setArchivingDigestId(null);
    }
  }

  return (
    <section
      aria-label={t('mail:digests.title')}
      className="flex h-full min-w-0 flex-1 flex-col bg-background"
    >
      <div className="border-b border-border/70 bg-background/90 px-4 py-3 sm:px-6">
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
              <div className="flex flex-wrap items-center gap-2">
                <Sparkles className="size-4 shrink-0 text-accent" />
                <h1 className="truncate text-base font-semibold text-foreground">
                  {t('mail:digests.title')}
                </h1>
                <span className="text-xs text-muted">
                  ·{' '}
                  {digestEnabled
                    ? t('mail:digests.autoScheduleOnHint')
                    : t('mail:digests.autoScheduleOffHint')}
                </span>
              </div>
              <p className="mt-0.5 hidden text-xs text-muted sm:block">
                {t('mail:digests.subtitle')}
              </p>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2.5">
            <Switch
              size="sm"
              isSelected={digestEnabled}
              isDisabled={toggleScheduleMut.isPending || digestsQuery.isLoading}
              onChange={(next) => toggleScheduleMut.mutate(next)}
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
                <HeroLabel className="text-xs font-medium text-foreground">
                  {t('mail:digests.autoScheduleToggle')}
                </HeroLabel>
              </Switch.Content>
            </Switch>

            {onOpenAISettings && (
              <Button
                size="sm"
                variant="ghost"
                className="h-8 px-2.5 text-xs text-muted hover:text-foreground"
                onPress={onOpenAISettings}
              >
                <Gear className="size-3.5" />
                {t('mail:digests.aiSettingsBtn')}
              </Button>
            )}

            <Button
              size="sm"
              variant="primary"
              isPending={generateMut.isPending}
              className="h-8 px-3 text-xs"
              onPress={() => generateMut.mutate()}
            >
              <Sparkles className="size-3.5" />
              {generateMut.isPending
                ? t('mail:digests.generatingBtn')
                : t('mail:digests.generateNowBtn')}
            </Button>
          </div>
        </div>
      </div>

      <ScrollShadow className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto w-full max-w-3xl space-y-4 px-4 py-5 pb-16 sm:px-6">
          {digestsQuery.isLoading ? (
            <div className="flex items-center justify-center gap-2 py-16 text-xs text-muted">
              <Spinner size="sm" />
              <span>{t('mail:digests.loading')}</span>
            </div>
          ) : digests.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2.5 px-6 py-20 text-center">
              <div className="flex size-12 items-center justify-center rounded-2xl bg-surface shadow-surface">
                <Sparkles className="size-5 text-accent" />
              </div>
              <h2 className="text-sm font-semibold text-foreground">
                {t('mail:digests.emptyTitle')}
              </h2>
              <p className="max-w-xs text-xs leading-relaxed text-muted">
                {t('mail:digests.emptyDesc')}
              </p>
            </div>
          ) : (
            digests.map((digest) => (
              <DigestCard
                key={digest.id}
                digest={digest}
                isArchived={archivedDigestIds.has(digest.id)}
                isArchiving={archivingDigestId === digest.id}
                onArchiveLowPriority={() => void handleArchiveLowPriority(digest.id)}
                onOpenThread={onOpenThread}
              />
            ))
          )}
        </div>
      </ScrollShadow>
    </section>
  );
}
