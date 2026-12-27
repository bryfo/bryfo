import { Link } from 'react-router';
import { useTranslation } from 'react-i18next';
import {
  ArrowRight,
  CreditCard,
  Display,
  Envelope,
  Shield,
  ShieldCheck,
  Sparkles,
} from '@gravity-ui/icons';
import { Button, Chip, Spinner, Surface } from '@heroui/react';
import type { User } from '@/lib/api/types';
import { formatLocaleBytes, formatLocaleDateTime, formatLocaleNumber } from '@/shared/i18n';
import type { BillingController } from '@/features/billing/useBillingController';
import { AccountSectionHeader, QuotaMeter } from './components/QuotaMeter';

interface OverviewSectionProps {
  user: User;
  ctrl: BillingController;
  activeSessionCount: number;
  mcpTokenCount: number;
  accountsCount?: number;
  isLocalMode?: boolean;
}

export function OverviewSection({
  user,
  ctrl,
  activeSessionCount,
  mcpTokenCount,
  accountsCount = 0,
  isLocalMode = false,
}: OverviewSectionProps) {
  const { t } = useTranslation(['settings', 'billing', 'common']);
  const { summaryQuery, entitlements, billingEnabled, storageUsed, storageQuota } = ctrl;
  const showBilling = billingEnabled && !isLocalMode;

  const trimmedName = user.display_name?.trim() || '';
  const welcomeTitle = trimmedName
    ? t('settings:accountCenter.overview.welcomeNamed', { name: trimmedName })
    : t('settings:accountCenter.overview.welcomeDefault');
  const joinedText = user.created_at
    ? t('settings:accountCenter.overview.memberSince', {
        date: formatLocaleDateTime(user.created_at),
      })
    : t('settings:accountCenter.overview.lede');

  const connectedAccounts = entitlements?.connected_accounts_count ?? accountsCount;
  const maxAccounts = showBilling ? (entitlements?.plan.max_mail_accounts ?? 0) : 0;
  const classifyUsed = entitlements?.subscription.monthly_classify_used ?? 0;
  const classifyLimit = showBilling
    ? (entitlements?.plan.monthly_free_classifications ?? 0)
    : 0;
  const planName = isLocalMode
    ? t('billing:modeLocal', { defaultValue: 'Local Mode (SQLite)' })
    : showBilling
      ? entitlements?.plan.name || t('billing:subscription.freeFallback')
      : t('billing:modeSelfHosted');

  if (summaryQuery.isLoading) {
    return (
      <div className="flex items-center justify-center py-20">
        <Spinner size="md" />
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <AccountSectionHeader title={welcomeTitle} lede={joinedText} />

      {/* Current Tier & Credits Highlight */}
      <Surface
        variant="secondary"
        className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-border/70 p-5"
      >
        <div className="space-y-1.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-base font-semibold text-foreground">{planName}</span>
            <Chip size="sm" variant="soft" color="accent">
              {isLocalMode
                ? t('billing:modeLocal', { defaultValue: 'Local Mode (SQLite)' })
                : showBilling
                  ? t('billing:modeCloud')
                  : t('billing:modeSelfHosted')}
            </Chip>
            {!isLocalMode && entitlements?.in_grace_period && (
              <Chip size="sm" variant="soft" color="warning">
                {t('billing:gracePeriod.title')}
              </Chip>
            )}
          </div>
          <p className="max-w-xl text-xs leading-relaxed text-muted">
            {isLocalMode
              ? t('billing:localModeNotice', {
                  defaultValue:
                    'All mail, attachment indexes, and settings stay privately in your local SQLite database.',
                })
              : showBilling
                ? entitlements?.subscription.current_period_end
                  ? t('billing:subscription.expiresAt', {
                      time: formatLocaleDateTime(entitlements.subscription.current_period_end),
                    })
                  : t('settings:accountCenter.overview.freePlanHint')
                : t('billing:selfHostedNotice')}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-3">
          {showBilling && (
            <div className="rounded-xl bg-surface px-3.5 py-2 text-right">
              <div className="text-[11px] text-muted">{t('billing:wallet.totalCredits')}</div>
              <div className="text-lg font-bold tracking-tight text-foreground tabular-nums">
                {formatLocaleNumber(entitlements?.wallet.total_credits ?? 0)}
              </div>
            </div>
          )}

          <Link to={showBilling ? '/account/subscription' : '/mail'}>
            <Button size="sm" variant="primary">
              {showBilling
                ? t('settings:accountCenter.overview.managePlanBtn')
                : t('settings:accountCenter.nav.backToMail')}
            </Button>
          </Link>
        </div>
      </Surface>

      {/* Kettu-style 4px Quota Meters */}
      <Surface
        variant="secondary"
        className="divide-y divide-border/45 rounded-2xl !border-0 p-5"
      >
        <QuotaMeter
          label={t('settings:accountCenter.limits.mailboxesLabel')}
          hint={t('settings:accountCenter.limits.mailboxesHint')}
          valueLabel={
            maxAccounts > 0
              ? t('settings:accountCenter.limits.mailboxesUsedCap', {
                  used: connectedAccounts,
                  limit: maxAccounts,
                })
              : t('settings:accountCenter.limits.mailboxesUsedUnlimited', {
                  used: connectedAccounts,
                })
          }
          overLimitNote={t('settings:accountCenter.limits.overLimitCalmNote')}
          used={connectedAccounts}
          limit={maxAccounts}
        />

        <QuotaMeter
          label={t('billing:storage.title')}
          hint={t('settings:accountCenter.limits.storageHint')}
          valueLabel={
            storageQuota > 0
              ? t('billing:storage.usedOf', {
                  used: formatLocaleBytes(storageUsed),
                  quota: formatLocaleBytes(storageQuota),
                })
              : `${formatLocaleBytes(storageUsed)} · ${t('billing:storage.unlimited')}`
          }
          overLimitNote={t('settings:accountCenter.limits.overLimitCalmNote')}
          used={storageUsed}
          limit={storageQuota}
        />

        {showBilling && classifyLimit > 0 && (
          <QuotaMeter
            label={t('settings:accountCenter.limits.aiClassifyLabel')}
            hint={t('settings:accountCenter.limits.aiClassifyHint')}
            valueLabel={`${formatLocaleNumber(classifyUsed)} / ${formatLocaleNumber(classifyLimit)}`}
            used={classifyUsed}
            limit={classifyLimit}
          />
        )}
      </Surface>

      {/* Unified Quick Navigation Grid */}
      <Surface
        variant="secondary"
        className="grid grid-cols-1 divide-y divide-border/45 overflow-hidden rounded-2xl !border-0 sm:grid-cols-2 sm:divide-y-0"
      >
        {!isLocalMode && (
          <Link
            to="/account/profile"
            className="group flex flex-col justify-between gap-2 p-4 transition-colors hover:bg-default/45 sm:border-r sm:border-b sm:border-border/45"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="flex items-center gap-2 text-sm font-semibold text-foreground">
                <Shield className="size-4 text-accent" />
                {t('settings:accountCenter.cards.profileTitle')}
              </span>
              <Chip size="sm" variant="soft" color={user.totp_enabled ? 'success' : 'default'}>
                {user.totp_enabled
                  ? t('settings:security.totpEnabled')
                  : t('settings:accountCenter.cards.totpRecommend')}
              </Chip>
            </div>
            <div className="flex items-center justify-between gap-2 text-xs text-muted">
              <span>{t('settings:accountCenter.cards.profileDesc')}</span>
              <ArrowRight className="size-3.5 shrink-0 transition-transform group-hover:translate-x-0.5" />
            </div>
          </Link>
        )}

        <Link
          to="/account/devices"
          className={`group flex flex-col justify-between gap-2 p-4 transition-colors hover:bg-default/45 sm:border-b sm:border-border/45${isLocalMode ? ' sm:border-r' : ''}`}
        >
          <div className="flex items-center justify-between gap-2">
            <span className="flex items-center gap-2 text-sm font-semibold text-foreground">
              <Display className="size-4 text-accent" />
              {isLocalMode
                ? t('settings:accountCenter.nav.localMcp', { defaultValue: 'Local MCP' })
                : t('settings:accountCenter.cards.devicesTitle')}
            </span>
            <Chip size="sm" variant="soft">
              {isLocalMode
                ? t('settings:accountCenter.cards.localMcpBadge', {
                    tokens: mcpTokenCount,
                    defaultValue: '{{tokens}} MCP tokens',
                  })
                : t('settings:accountCenter.cards.devicesBadge', {
                    sessions: activeSessionCount,
                    tokens: mcpTokenCount,
                  })}
            </Chip>
          </div>
          <div className="flex items-center justify-between gap-2 text-xs text-muted">
            <span>
              {isLocalMode
                ? t('settings:accountCenter.cards.localMcpDesc', {
                    defaultValue: 'Manage MCP tokens for local AI clients.',
                  })
                : t('settings:accountCenter.cards.devicesDesc')}
            </span>
            <ArrowRight className="size-3.5 shrink-0 transition-transform group-hover:translate-x-0.5" />
          </div>
        </Link>

        <Link
          to={showBilling ? '/account/orders' : '/mail'}
          className={`group flex flex-col justify-between gap-2 p-4 transition-colors hover:bg-default/45 ${isLocalMode ? 'sm:border-b sm:border-border/45' : 'sm:border-r sm:border-border/45'}`}
        >
          <div className="flex items-center justify-between gap-2">
            <span className="flex items-center gap-2 text-sm font-semibold text-foreground">
              {showBilling ? (
                <CreditCard className="size-4 text-accent" />
              ) : (
                <Envelope className="size-4 text-accent" />
              )}
              {showBilling
                ? t('settings:accountCenter.cards.ordersTitle')
                : t('settings:accountCenter.cards.mailWorkspaceTitle')}
            </span>
            {!showBilling && (
              <Sparkles className="size-3.5 shrink-0 text-accent" />
            )}
          </div>
          <div className="flex items-center justify-between gap-2 text-xs text-muted">
            <span>
              {showBilling
                ? t('settings:accountCenter.cards.ordersDesc')
                : t('settings:accountCenter.cards.mailWorkspaceDesc')}
            </span>
            <ArrowRight className="size-3.5 shrink-0 transition-transform group-hover:translate-x-0.5" />
          </div>
        </Link>

        <Link
          to="/account/data"
          className={`group flex flex-col justify-between gap-2 p-4 transition-colors hover:bg-default/45${isLocalMode ? ' sm:col-span-2' : ''}`}
        >
          <div className="flex items-center justify-between gap-2">
            <span className="flex items-center gap-2 text-sm font-semibold text-foreground">
              <ShieldCheck className="size-4 text-success" />
              {t('settings:accountCenter.cards.dataTitle')}
            </span>
          </div>
          <div className="flex items-center justify-between gap-2 text-xs text-muted">
            <span>{t('settings:accountCenter.cards.dataDesc')}</span>
            <ArrowRight className="size-3.5 shrink-0 transition-transform group-hover:translate-x-0.5" />
          </div>
        </Link>
      </Surface>
    </div>
  );
}
