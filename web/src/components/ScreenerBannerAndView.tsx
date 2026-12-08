import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Ban,
  Check,
  ChevronDown,
  Gear,
  ShieldCheck,
} from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  Description,
  Dropdown,
  Label as HeroLabel,
  Spinner,
  Surface,
  Switch,
  toast,
} from '@heroui/react';
import { SenderAvatar } from '@/components/SenderAvatar';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { mailUxApi } from '@/lib/api/mailUx';
import { formatRelativeTime } from '@/lib/utils';

export interface ScreenerInboxBannerProps {
  count: number;
  onReview: () => void;
}

export function ScreenerInboxBanner({ count, onReview }: ScreenerInboxBannerProps) {
  const { t } = useTranslation(['mail']);
  if (count <= 0) return null;

  return (
    <div className="mx-1 mb-2 flex items-center justify-between gap-2 rounded-xl border border-accent/25 bg-accent/10 px-3 py-1.5 text-xs text-foreground">
      <div className="flex min-w-0 items-center gap-2">
        <ShieldCheck className="size-3.5 shrink-0 text-accent" />
        <span className="truncate font-medium">
          {t('mail:screener.inboxBanner', { count })}
        </span>
      </div>
      <Button
        size="sm"
        variant="secondary"
        className="h-6 shrink-0 px-2.5 text-[11px] font-medium text-accent"
        onPress={onReview}
      >
        {t('mail:screener.inboxBannerAction')}
      </Button>
    </div>
  );
}

export interface ScreenerBannerAndViewProps {
  onSelectThreadById?: (threadId: string) => void;
  onOpenRulesSettings?: () => void;
  onChanged?: () => void;
}

function extractDomain(email: string): string {
  const idx = email.lastIndexOf('@');
  if (idx < 0 || idx === email.length - 1) return '';
  return email.slice(idx + 1).trim().toLowerCase();
}

export function ScreenerBannerAndView({
  onSelectThreadById,
  onOpenRulesSettings,
  onChanged,
}: ScreenerBannerAndViewProps) {
  const { t, i18n } = useTranslation(['mail', 'common']);
  const qc = useQueryClient();
  const [decidingKey, setDecidingKey] = useState<string | null>(null);
  const [togglingEnabled, setTogglingEnabled] = useState(false);

  const screenerQuery = useQuery({
    queryKey: ['screener'],
    queryFn: mailUxApi.getScreener,
    staleTime: 10_000,
  });

  const enabled = screenerQuery.data?.enabled ?? false;
  const pending = screenerQuery.data?.pending ?? [];

  async function handleToggleEnabled(next: boolean) {
    if (togglingEnabled) return;
    setTogglingEnabled(true);
    try {
      await mailUxApi.updateScreenerSettings(next);
      toast.success(t('mail:screener.settingsUpdatedToast'));
      await Promise.all([
        qc.invalidateQueries({ queryKey: ['screener'] }),
        qc.invalidateQueries({ queryKey: ['auth', 'me'] }),
        qc.invalidateQueries({ queryKey: ['unread'] }),
        qc.invalidateQueries({ queryKey: ['threads'] }),
      ]);
      onChanged?.();
    } catch (err) {
      showErrorToast(err);
    } finally {
      setTogglingEnabled(false);
    }
  }

  async function handleDecide(senderMatch: string, decision: 'allow' | 'block') {
    if (!senderMatch || decidingKey) return;
    const busyId = `${decision}:${senderMatch}`;
    setDecidingKey(busyId);
    try {
      const res = await mailUxApi.decideScreenerSender({
        sender_match: senderMatch,
        decision,
      });
      if (decision === 'allow') {
        toast.success(
          t('mail:screener.allowedToast', {
            target: senderMatch,
            count: res.affected_threads ?? 0,
          }),
        );
      } else {
        toast(t('mail:screener.blockedToast', { target: senderMatch }));
      }
      await Promise.all([
        qc.invalidateQueries({ queryKey: ['screener'] }),
        qc.invalidateQueries({ queryKey: ['threads'] }),
        qc.invalidateQueries({ queryKey: ['unread'] }),
      ]);
      onChanged?.();
    } catch (err) {
      showErrorToast(err);
    } finally {
      setDecidingKey(null);
    }
  }

  return (
    <div className="flex flex-col gap-3 px-1 pb-12">
      <Surface variant="secondary" className="space-y-2.5 rounded-2xl p-3.5">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <ShieldCheck className="size-4 shrink-0 text-accent" />
              <h2 className="text-sm font-semibold text-foreground">
                {t('mail:screener.title')}
              </h2>
            </div>
            <p className="mt-1 text-xs leading-relaxed text-muted">
              {t('mail:screener.subtitle')}
            </p>
          </div>
          {onOpenRulesSettings && (
            <Button
              size="sm"
              variant="ghost"
              className="h-7 shrink-0 px-2 text-xs text-muted hover:text-foreground"
              onPress={onOpenRulesSettings}
            >
              <Gear className="size-3.5" />
              {t('mail:screener.manageRulesBtn')}
            </Button>
          )}
        </div>

        <div className="flex items-center justify-between border-t border-border/70 pt-2.5">
          <Switch
            size="sm"
            isSelected={enabled}
            isDisabled={togglingEnabled || screenerQuery.isLoading}
            onChange={(val) => void handleToggleEnabled(val)}
          >
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <HeroLabel className="text-xs text-foreground">
                {t('mail:screener.toggleLabel')}
              </HeroLabel>
            </Switch.Content>
          </Switch>
        </div>
      </Surface>

      {!screenerQuery.isLoading && !enabled && (
        <Alert status="accent">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description className="text-xs">
              {t('mail:screener.disabledNotice')}
            </Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {screenerQuery.isLoading ? (
        <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted">
          <Spinner size="sm" />
          <span>{t('mail:screener.loading')}</span>
        </div>
      ) : pending.length === 0 ? (
        <div className="flex flex-col items-center justify-center gap-2 px-6 py-14 text-center">
          <div className="flex size-11 items-center justify-center rounded-2xl bg-surface shadow-surface">
            <ShieldCheck className="size-5 text-muted" />
          </div>
          <p className="text-sm font-medium text-foreground">
            {t('mail:screener.emptyPendingTitle')}
          </p>
          <p className="max-w-[240px] text-xs leading-relaxed text-muted">
            {t('mail:screener.emptyPendingDesc')}
          </p>
        </div>
      ) : (
        <div className="space-y-2">
          {pending.map((item) => {
            const displayName = item.sender_name?.trim() || item.sender_email;
            const domain = extractDomain(item.sender_email);
            const isAllowing = decidingKey === `allow:${item.sender_email}`;
            const isBlocking = decidingKey === `block:${item.sender_email}`;
            const isBusy = Boolean(decidingKey);

            return (
              <Surface
                key={item.sender_email}
                variant="secondary"
                className="space-y-2.5 rounded-2xl p-3.5"
              >
                <div className="flex items-start gap-3">
                  <SenderAvatar
                    name={displayName}
                    email={item.sender_email}
                    size="md"
                    className="mt-0.5 shrink-0"
                  />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-sm font-semibold text-foreground">
                        {displayName}
                      </span>
                      <span className="shrink-0 text-[11px] whitespace-nowrap text-muted tabular-nums">
                        {formatRelativeTime(item.latest_at, i18n.language)}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="truncate font-mono text-[11px] text-muted">
                        {item.sender_email}
                      </span>
                      {item.thread_count > 1 && (
                        <Chip size="sm" variant="soft" className="h-4 px-1.5 text-[11px] tabular-nums">
                          {t('mail:screener.threadCount', { count: item.thread_count })}
                        </Chip>
                      )}
                    </div>

                    <button
                      type="button"
                      onClick={() => {
                        if (item.latest_thread_id) {
                          onSelectThreadById?.(item.latest_thread_id);
                        }
                      }}
                      className="mt-1.5 block w-full cursor-pointer text-left outline-none focus-visible:underline"
                    >
                      <div className="truncate text-xs font-medium text-foreground">
                        {item.latest_subject || t('mail:ai.noSubject')}
                      </div>
                      {item.latest_snippet && (
                        <Description className="mt-0.5 line-clamp-2 text-xs text-muted">
                          {item.latest_snippet}
                        </Description>
                      )}
                    </button>
                  </div>
                </div>

                <div className="flex flex-wrap items-center justify-end gap-1.5 border-t border-border/60 pt-2.5">
                  <Button
                    size="sm"
                    variant="primary"
                    isPending={isAllowing}
                    isDisabled={isBusy && !isAllowing}
                    className="h-7 px-3 text-xs"
                    onPress={() => void handleDecide(item.sender_email, 'allow')}
                  >
                    <Check className="size-3.5" />
                    {t('mail:screener.allowBtn')}
                  </Button>

                  <Button
                    size="sm"
                    variant="danger-soft"
                    isPending={isBlocking}
                    isDisabled={isBusy && !isBlocking}
                    className="h-7 px-3 text-xs"
                    onPress={() => void handleDecide(item.sender_email, 'block')}
                  >
                    <Ban className="size-3.5" />
                    {t('mail:screener.blockBtn')}
                  </Button>

                  {domain && (
                    <Dropdown>
                      <Button
                        size="sm"
                        variant="secondary"
                        isDisabled={isBusy}
                        aria-label={t('mail:screener.domainMenuAria', { domain })}
                        className="h-7 gap-1 px-2 text-xs"
                      >
                        <span className="max-w-[110px] truncate font-mono text-[11px]">
                          @{domain}
                        </span>
                        <ChevronDown className="size-3" />
                      </Button>
                      <Dropdown.Popover placement="bottom end">
                        <Dropdown.Menu
                          aria-label={t('mail:screener.domainMenuAria', { domain })}
                          onAction={(key) => {
                            const k = String(key);
                            if (k === 'allow_domain') {
                              void handleDecide(`@${domain}`, 'allow');
                            } else if (k === 'block_domain') {
                              void handleDecide(`@${domain}`, 'block');
                            }
                          }}
                        >
                          <Dropdown.Item
                            id="allow_domain"
                            textValue={t('mail:screener.allowDomain', { domain })}
                          >
                            <Check className="size-3.5 text-success" />
                            <HeroLabel>{t('mail:screener.allowDomain', { domain })}</HeroLabel>
                          </Dropdown.Item>
                          <Dropdown.Item
                            id="block_domain"
                            variant="danger"
                            textValue={t('mail:screener.blockDomain', { domain })}
                          >
                            <Ban className="size-3.5" />
                            <HeroLabel>{t('mail:screener.blockDomain', { domain })}</HeroLabel>
                          </Dropdown.Item>
                        </Dropdown.Menu>
                      </Dropdown.Popover>
                    </Dropdown>
                  )}
                </div>
              </Surface>
            );
          })}
        </div>
      )}
    </div>
  );
}

export { ScreenerBannerAndView as ScreenerView };
