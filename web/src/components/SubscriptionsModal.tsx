import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowUpRightFromSquare,
  Envelope,
  EnvelopeOpenXmark,
} from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Checkbox,
  Chip,
  CloseButton,
  Modal,
  ScrollShadow,
  Spinner,
  Surface,
  toast,
} from '@heroui/react';
import { SenderAvatar } from '@/components/SenderAvatar';
import { showErrorToast } from '@/lib/api/errorFeedback';
import {
  mailUxApi,
  type BulkUnsubscribeFailure,
  type BulkUnsubscribeManualItem,
  type BulkUnsubscribeResult,
} from '@/lib/api/mailUx';
import { cn, formatRelativeTime } from '@/lib/utils';

export interface SubscriptionsModalProps {
  isOpen: boolean;
  onOpenChange: (open: boolean) => void;
  onChanged?: () => void;
  onOpenComposeMailto?: (mailtoUri: string) => void;
}

const BULK_UNSUB_BATCH_CAP = 20;

function isSafeHttpUrl(raw: string): boolean {
  return /^https?:\/\//i.test(raw.trim());
}

function toSafeMailtoHref(raw: string): string {
  const trimmed = raw.trim();
  if (/^mailto:/i.test(trimmed)) return trimmed;
  return `mailto:${trimmed}`;
}

export function SubscriptionsModal({
  isOpen,
  onOpenChange,
  onChanged,
  onOpenComposeMailto,
}: SubscriptionsModalProps) {
  const { t, i18n } = useTranslation(['mail', 'common']);
  const qc = useQueryClient();

  const [selectedEmails, setSelectedEmails] = useState<Set<string>>(new Set());
  const [archiveExisting, setArchiveExisting] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [lastResult, setLastResult] = useState<BulkUnsubscribeResult | null>(null);

  const subsQuery = useQuery({
    queryKey: ['subscriptions'],
    queryFn: mailUxApi.listSubscriptions,
    enabled: isOpen,
    staleTime: 15_000,
  });

  useEffect(() => {
    if (!isOpen) {
      setSelectedEmails(new Set());
      setLastResult(null);
    }
  }, [isOpen]);

  const subscriptions = subsQuery.data?.subscriptions ?? [];

  const activeSubs = useMemo(
    () => subscriptions.filter((item) => !item.already_unsubscribed),
    [subscriptions],
  );

  const lowReadRateSubs = useMemo(
    () => activeSubs.filter((item) => item.read_rate_pct < 10),
    [activeSubs],
  );

  function toggleEmail(email: string, checked: boolean) {
    setSelectedEmails((prev) => {
      const next = new Set(prev);
      if (checked) {
        next.add(email);
      } else {
        next.delete(email);
      }
      return next;
    });
  }

  function handleSelectLowReadRate() {
    setSelectedEmails(new Set(lowReadRateSubs.map((item) => item.sender_email)));
  }

  function handleSelectAllActive() {
    setSelectedEmails(new Set(activeSubs.map((item) => item.sender_email)));
  }

  function handleClearSelection() {
    setSelectedEmails(new Set());
  }

  async function handleBulkUnsubscribe() {
    const emails = Array.from(selectedEmails);
    if (emails.length === 0 || submitting) return;

    setSubmitting(true);
    setLastResult(null);
    try {
      let unsubscribedCount = 0;
      let archivedThreads = 0;
      const failed: BulkUnsubscribeFailure[] = [];
      const manualRequired: BulkUnsubscribeManualItem[] = [];

      for (let offset = 0; offset < emails.length; offset += BULK_UNSUB_BATCH_CAP) {
        const chunk = emails.slice(offset, offset + BULK_UNSUB_BATCH_CAP);
        const res = await mailUxApi.bulkUnsubscribe({
          sender_emails: chunk,
          archive_existing: archiveExisting,
        });
        unsubscribedCount += res.unsubscribed_count ?? 0;
        archivedThreads += res.archived_threads ?? 0;
        if (Array.isArray(res.failed)) {
          failed.push(...res.failed);
        }
        if (Array.isArray(res.manual_required)) {
          manualRequired.push(...res.manual_required);
        }
      }

      const aggregated: BulkUnsubscribeResult = {
        unsubscribed_count: unsubscribedCount,
        archived_threads: archivedThreads,
        failed,
        manual_required: manualRequired,
      };
      setLastResult(aggregated);
      setSelectedEmails(new Set());

      if (unsubscribedCount > 0 || archivedThreads > 0) {
        const baseMsg = t('mail:subscriptions.batchSuccessToast', { count: unsubscribedCount });
        const suffix =
          archivedThreads > 0
            ? t('mail:subscriptions.batchArchivedSuffix', { archived: archivedThreads })
            : '';
        toast.success(`${baseMsg}${suffix}`);
      }

      await Promise.all([
        qc.invalidateQueries({ queryKey: ['subscriptions'] }),
        qc.invalidateQueries({ queryKey: ['threads'] }),
        qc.invalidateQueries({ queryKey: ['unread'] }),
      ]);
      onChanged?.();
    } catch (err) {
      showErrorToast(err);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Modal.Backdrop isOpen={isOpen} variant="opaque" onOpenChange={onOpenChange}>
      <Modal.Container size="lg">
        <Modal.Dialog
          aria-label={t('mail:subscriptions.title')}
          className="flex max-h-[88dvh] w-full max-w-2xl flex-col overflow-hidden p-0"
        >
          <div className="flex items-start justify-between gap-3 border-b border-border px-5 py-4">
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <EnvelopeOpenXmark className="size-4 shrink-0 text-accent" />
                <h3 className="text-base font-semibold text-foreground">
                  {t('mail:subscriptions.title')}
                </h3>
              </div>
              <p className="mt-1 text-xs text-muted">{t('mail:subscriptions.subtitle')}</p>
            </div>
            <CloseButton onPress={() => onOpenChange(false)} />
          </div>

          {subscriptions.length > 0 && (
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-default/30 px-5 py-2.5 text-xs">
              <span className="text-muted">
                {t('mail:subscriptions.summaryStats', {
                  active: activeSubs.length,
                  lowRate: lowReadRateSubs.length,
                })}
              </span>
              <div className="flex flex-wrap items-center gap-1.5">
                {lowReadRateSubs.length > 0 && (
                  <Button
                    size="sm"
                    variant="secondary"
                    className="h-7 px-2.5 text-xs"
                    onPress={handleSelectLowReadRate}
                  >
                    {t('mail:subscriptions.selectLowReadRate')}
                  </Button>
                )}
                {activeSubs.length > 0 && (
                  <Button
                    size="sm"
                    variant="ghost"
                    className="h-7 px-2 text-xs text-muted hover:text-foreground"
                    onPress={handleSelectAllActive}
                  >
                    {t('mail:subscriptions.selectAllActive')}
                  </Button>
                )}
                {selectedEmails.size > 0 && (
                  <Button
                    size="sm"
                    variant="ghost"
                    className="h-7 px-2 text-xs text-muted hover:text-foreground"
                    onPress={handleClearSelection}
                  >
                    {t('mail:subscriptions.clearSelection')}
                  </Button>
                )}
              </div>
            </div>
          )}

          <ScrollShadow hideScrollBar className="min-h-0 flex-1 overflow-y-auto p-4 sm:p-5">
            <div className="space-y-3">
              {lastResult && lastResult.manual_required.length > 0 && (
                <Alert status="accent">
                  <Alert.Indicator />
                  <Alert.Content className="min-w-0 flex-1 space-y-2">
                    <Alert.Title className="text-xs font-semibold">
                      {t('mail:subscriptions.manualRequiredTitle', {
                        count: lastResult.manual_required.length,
                      })}
                    </Alert.Title>
                    <Alert.Description className="text-xs">
                      {t('mail:subscriptions.manualRequiredDesc')}
                    </Alert.Description>
                    <div className="space-y-1.5 pt-1">
                      {lastResult.manual_required.map((item) => (
                        <div
                          key={`${item.sender_email}-${item.method}`}
                          className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border/70 bg-surface px-3 py-2 text-xs"
                        >
                          <span className="truncate font-mono text-foreground">
                            {item.sender_email}
                          </span>
                          {item.method === 'url' && isSafeHttpUrl(item.target) ? (
                            <a
                              href={item.target.trim()}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="inline-flex items-center gap-1 rounded-lg bg-accent/15 px-2.5 py-1 text-xs font-medium text-accent hover:bg-accent/25"
                            >
                              <ArrowUpRightFromSquare className="size-3" />
                              {t('mail:subscriptions.manualOpenPage')}
                            </a>
                          ) : item.method === 'mailto' ? (
                            onOpenComposeMailto ? (
                              <Button
                                size="sm"
                                variant="secondary"
                                className="h-7 px-2.5 text-xs"
                                onPress={() => {
                                  onOpenChange(false);
                                  onOpenComposeMailto(toSafeMailtoHref(item.target));
                                }}
                              >
                                <Envelope className="size-3" />
                                {t('mail:subscriptions.manualSendEmail')}
                              </Button>
                            ) : (
                              <a
                                href={toSafeMailtoHref(item.target)}
                                className="inline-flex items-center gap-1 rounded-lg bg-default px-2.5 py-1 text-xs font-medium text-foreground hover:bg-default/80"
                              >
                                <Envelope className="size-3" />
                                {t('mail:subscriptions.manualSendEmail')}
                              </a>
                            )
                          ) : null}
                        </div>
                      ))}
                    </div>
                  </Alert.Content>
                </Alert>
              )}

              {lastResult && lastResult.failed.length > 0 && (
                <Alert status="warning">
                  <Alert.Indicator />
                  <Alert.Content className="min-w-0 flex-1 space-y-1">
                    <Alert.Title className="text-xs font-semibold">
                      {t('mail:subscriptions.failedTitle', { count: lastResult.failed.length })}
                    </Alert.Title>
                    <Alert.Description className="text-xs">
                      {lastResult.failed
                        .map((f) => `${f.sender_email}: ${f.error}`)
                        .join(' · ')}
                    </Alert.Description>
                  </Alert.Content>
                </Alert>
              )}

              {subsQuery.isLoading ? (
                <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted">
                  <Spinner size="sm" />
                  <span>{t('mail:subscriptions.loading')}</span>
                </div>
              ) : subscriptions.length === 0 ? (
                <Surface variant="secondary" className="rounded-2xl p-8 text-center">
                  <p className="text-sm font-medium text-foreground">
                    {t('mail:subscriptions.emptyTitle')}
                  </p>
                  <p className="mt-1 text-xs text-muted">{t('mail:subscriptions.emptyDesc')}</p>
                </Surface>
              ) : (
                <div className="space-y-2">
                  {subscriptions.map((sub) => {
                    const checked = selectedEmails.has(sub.sender_email);
                    const displayName = sub.sender_name?.trim() || sub.sender_email;
                    return (
                      <Surface
                        key={sub.sender_email}
                        variant="secondary"
                        className={cn(
                          'flex items-center justify-between gap-3 rounded-2xl px-3.5 py-3 transition-colors',
                          sub.already_unsubscribed && 'opacity-65',
                          checked && 'ring-1 ring-accent/50',
                        )}
                      >
                        <div className="flex min-w-0 flex-1 items-center gap-3">
                          <Checkbox
                            aria-label={t('mail:subscriptions.selectSenderAria', {
                              email: sub.sender_email,
                            })}
                            isSelected={checked}
                            isDisabled={sub.already_unsubscribed}
                            onChange={(val) => toggleEmail(sub.sender_email, val)}
                          >
                            <Checkbox.Content>
                              <Checkbox.Control>
                                <Checkbox.Indicator />
                              </Checkbox.Control>
                            </Checkbox.Content>
                          </Checkbox>

                          <SenderAvatar
                            name={displayName}
                            email={sub.sender_email}
                            size="sm"
                            className="shrink-0"
                          />

                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="truncate text-xs font-semibold text-foreground">
                                {displayName}
                              </span>
                              {sub.sender_name?.trim() &&
                                sub.sender_name.trim().toLowerCase() !==
                                  sub.sender_email.toLowerCase() && (
                                  <span className="truncate font-mono text-[11px] text-muted">
                                    &lt;{sub.sender_email}&gt;
                                  </span>
                                )}
                            </div>
                            <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-muted">
                              <span>
                                {t('mail:subscriptions.messageStats', {
                                  total: sub.total_messages,
                                  unread: sub.unread_messages,
                                })}
                              </span>
                              {sub.latest_sent_at && (
                                <span>
                                  ·{' '}
                                  {t('mail:subscriptions.lastReceived', {
                                    time: formatRelativeTime(sub.latest_sent_at, i18n.language),
                                  })}
                                </span>
                              )}
                            </div>
                          </div>
                        </div>

                        <div className="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
                          <Chip
                            size="sm"
                            variant="soft"
                            color={sub.read_rate_pct < 10 ? 'warning' : 'default'}
                            className="h-5 text-[10px] tabular-nums"
                          >
                            {t('mail:subscriptions.readRateBadge', { pct: sub.read_rate_pct })}
                          </Chip>

                          {sub.already_unsubscribed ? (
                            <Chip size="sm" variant="soft" color="default" className="h-5 text-[10px]">
                              {t('mail:subscriptions.unsubscribedBadge')}
                            </Chip>
                          ) : sub.supports_one_click ? (
                            <Chip size="sm" variant="soft" color="success" className="h-5 text-[10px]">
                              {t('mail:subscriptions.oneClickBadge')}
                            </Chip>
                          ) : (
                            <Chip size="sm" variant="soft" color="accent" className="h-5 text-[10px]">
                              {t('mail:subscriptions.manualBadge')}
                            </Chip>
                          )}
                        </div>
                      </Surface>
                    );
                  })}
                </div>
              )}
            </div>
          </ScrollShadow>

          <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border bg-default/25 px-5 py-3.5">
            <Checkbox isSelected={archiveExisting} onChange={setArchiveExisting}>
              <Checkbox.Content className="text-xs text-foreground">
                <Checkbox.Control>
                  <Checkbox.Indicator />
                </Checkbox.Control>
                <span>{t('mail:subscriptions.archiveExistingLabel')}</span>
              </Checkbox.Content>
            </Checkbox>

            <div className="flex items-center gap-2">
              <Button size="sm" variant="tertiary" onPress={() => onOpenChange(false)}>
                {t('common:close')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                isPending={submitting}
                isDisabled={selectedEmails.size === 0}
                onPress={() => void handleBulkUnsubscribe()}
              >
                {submitting
                  ? t('mail:subscriptions.unsubscribingBtn')
                  : t('mail:subscriptions.unsubscribeBtn', { count: selectedEmails.size })}
              </Button>
            </div>
          </div>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
