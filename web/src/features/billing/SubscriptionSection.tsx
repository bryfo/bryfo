import { useTranslation } from 'react-i18next';
import {
  ArrowUpRightFromSquare,
  Check,
  CreditCard,
  Gift,
  HardDrive,
  ShieldCheck,
  Sparkles,
  Ticket,
} from '@gravity-ui/icons';
import { Alert, Button, Chip, Input, Surface, TextField } from '@heroui/react';
import { formatCurrencyAmount } from '@/shared/api/commercial';
import { formatLocaleBytes, formatLocaleDateTime, formatLocaleNumber } from '@/shared/i18n';
import {
  DEFAULT_SEED_PACKAGES,
  DEFAULT_SEED_PLAN_DESCRIPTIONS,
  getPackagePriceCents,
  getPlanMonthlyCents,
  getPlanYearlyCents,
  type BillingController,
} from './useBillingController';

export function SubscriptionSection({ ctrl }: { ctrl: BillingController }) {
  const { t } = useTranslation(['billing', 'common']);
  const {
    entitlements,
    billingEnabled,
    stripeEnabled,
    paymentProviders,
    activeProviderObj,
    plansQuery,
    packagesQuery,
    selectedProvider,
    setSelectedProvider,
    selectedChannel,
    setSelectedChannel,
    selectedCurrency,
    setUserCurrencyChoice,
    hasDualCurrency,
    redeemInput,
    setRedeemInput,
    previewLoadingKey,
    createOrderMut,
    stripeCheckoutMut,
    stripePortalMut,
    cancelDowngradeMut,
    redeemMut,
    handleOpenPlanPreview,
    storageUsed,
    storageQuota,
    storagePct,
    scheduledPlanId,
    scheduledPlanName,
    hasStripeSubscription,
  } = ctrl;

  return (
    <div className="space-y-6">
      {!billingEnabled && (
        <Alert status="accent">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{t('billing:selfHostedNotice')}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {entitlements?.in_grace_period && (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content className="space-y-1">
            <Alert.Title>{t('billing:gracePeriod.title')}</Alert.Title>
            <Alert.Description className="text-xs">
              {t('billing:gracePeriod.description')}
              {entitlements.subscription.grace_period_end && (
                <span className="ml-2 font-medium">
                  {t('billing:gracePeriod.endsAt', {
                    time: formatLocaleDateTime(entitlements.subscription.grace_period_end),
                  })}
                </span>
              )}
            </Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {scheduledPlanId && (
        <Alert status="accent">
          <Alert.Indicator />
          <Alert.Content className="flex w-full flex-wrap items-center justify-between gap-3">
            <div className="space-y-0.5">
              <Alert.Title>{t('billing:scheduledDowngrade.title')}</Alert.Title>
              <Alert.Description className="text-xs">
                {t('billing:scheduledDowngrade.description', {
                  plan: scheduledPlanName,
                  time: formatLocaleDateTime(entitlements?.subscription.current_period_end),
                })}
              </Alert.Description>
            </div>
            <Button
              size="sm"
              variant="secondary"
              isPending={cancelDowngradeMut.isPending}
              onPress={() => cancelDowngradeMut.mutate()}
            >
              {t('billing:scheduledDowngrade.cancelButton')}
            </Button>
          </Alert.Content>
        </Alert>
      )}

      {/* Top Summary Cards */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        {/* Dual-pool Credit Wallet */}
        <Surface
          variant="secondary"
          className="flex flex-col justify-between gap-4 rounded-2xl border border-border/70 p-5"
        >
          <div className="space-y-3">
            <div className="flex items-center justify-between">
              <span className="flex items-center gap-2 text-sm font-semibold">
                <Sparkles className="size-4 text-accent" />
                {t('billing:wallet.totalCredits')}
              </span>
              <Chip size="sm" variant="soft" color="accent">
                {entitlements?.deployment_mode === 'cloud'
                  ? t('billing:modeCloud')
                  : t('billing:modeSelfHosted')}
              </Chip>
            </div>
            <div className="text-3xl font-bold tracking-tight tabular-nums">
              {formatLocaleNumber(entitlements?.wallet.total_credits ?? 0)}
            </div>
            <div className="grid grid-cols-2 gap-2 text-xs">
              <div className="rounded-xl bg-surface p-2.5">
                <div className="text-muted">{t('billing:wallet.paidCredits')}</div>
                <div className="mt-0.5 font-semibold tabular-nums">
                  {formatLocaleNumber(entitlements?.wallet.paid_credits ?? 0)}
                </div>
              </div>
              <div className="rounded-xl bg-surface p-2.5">
                <div className="text-muted">{t('billing:wallet.bonusCredits')}</div>
                <div className="mt-0.5 font-semibold tabular-nums">
                  {formatLocaleNumber(entitlements?.wallet.bonus_credits ?? 0)}
                </div>
              </div>
            </div>
          </div>

          {entitlements?.deployment_mode === 'cloud' && (
            <div className="rounded-xl bg-surface px-3 py-2 text-xs text-muted ring-1 ring-inset ring-border/45">
              {(entitlements.connected_accounts_count ?? 0) === 0
                ? t('billing:wallet.welcomeCreditsLocked')
                : t('billing:wallet.welcomeCreditsUnlocked')}
            </div>
          )}

          {billingEnabled && (
            <div className="border-t border-border/70 pt-3 text-xs">
              <div className="mb-1.5 font-medium text-muted">
                {t('billing:wallet.bucketsTitle')}
              </div>
              {entitlements?.buckets && entitlements.buckets.length > 0 ? (
                <div className="space-y-1">
                  {entitlements.buckets.slice(0, 3).map((b) => (
                    <div key={b.id} className="flex items-center justify-between gap-2">
                      <span className="font-medium tabular-nums">
                        +{formatLocaleNumber(b.remaining_credits)}
                      </span>
                      <span className="truncate text-muted">
                        {t('billing:wallet.expiresAt', {
                          time: formatLocaleDateTime(b.expires_at),
                        })}
                      </span>
                    </div>
                  ))}
                </div>
              ) : (
                <div className="text-muted">{t('billing:wallet.noBuckets')}</div>
              )}
            </div>
          )}
        </Surface>

        {/* Current Plan & Entitlements */}
        <Surface
          variant="secondary"
          className="flex flex-col justify-between gap-4 rounded-2xl border border-border/70 p-5"
        >
          <div className="space-y-3">
            <div className="flex items-center justify-between">
              <span className="flex items-center gap-2 text-sm font-semibold">
                <CreditCard className="size-4 text-accent" />
                {t('billing:subscription.title')}
              </span>
              <Chip size="sm" variant="primary" color="accent">
                {entitlements?.plan.name || t('billing:subscription.freeFallback')}
              </Chip>
            </div>

            {entitlements?.subscription.current_period_end && (
              <div className="text-xs text-muted">
                {t('billing:subscription.expiresAt', {
                  time: formatLocaleDateTime(entitlements.subscription.current_period_end),
                })}
              </div>
            )}

            <ul className="space-y-1.5 text-xs text-foreground">
              <li className="flex items-center gap-2">
                <Check className="size-3.5 text-success" />
                <span>
                  {t('billing:subscription.maxAccounts', {
                    count: entitlements?.plan.max_mail_accounts ?? 0,
                  })}{' '}
                  ({t('billing:subscription.connectedCount', {
                    count: entitlements?.connected_accounts_count ?? 0,
                  })})
                </span>
              </li>
              <li className="flex items-center gap-2">
                <Check className="size-3.5 text-success" />
                <span>
                  {t('billing:subscription.freeClassify', {
                    used: entitlements?.subscription.monthly_classify_used ?? 0,
                    total: entitlements?.plan.monthly_free_classifications ?? 0,
                  })}
                </span>
              </li>
              <li className="flex items-center gap-2">
                <Check
                  className={
                    entitlements?.plan.allow_byok ? 'size-3.5 text-success' : 'size-3.5 text-muted'
                  }
                />
                <span className={entitlements?.plan.allow_byok ? '' : 'text-muted'}>
                  {entitlements?.plan.allow_byok
                    ? t('billing:subscription.byokAllowed')
                    : t('billing:subscription.byokLocked')}
                </span>
              </li>
              {entitlements?.plan.allow_mcp && (
                <li className="flex items-center gap-2">
                  <Check className="size-3.5 text-success" />
                  <span>{t('billing:subscription.mcpAllowed')}</span>
                </li>
              )}
            </ul>
          </div>

          {billingEnabled && stripeEnabled && (
            <Button
              fullWidth
              size="sm"
              variant="secondary"
              isPending={stripePortalMut.isPending}
              onPress={() => stripePortalMut.mutate()}
            >
              <ArrowUpRightFromSquare className="size-3.5" />
              {t('billing:subscription.manageStripePortal')}
            </Button>
          )}
        </Surface>

        {/* Storage Quota */}
        <Surface
          variant="secondary"
          className="flex flex-col justify-between gap-4 rounded-2xl border border-border/70 p-5"
        >
          <div className="space-y-3">
            <div className="flex items-center justify-between">
              <span className="flex items-center gap-2 text-sm font-semibold">
                <HardDrive className="size-4 text-accent" />
                {t('billing:storage.title')}
              </span>
              <span className="text-xs font-medium tabular-nums text-muted">
                {storageQuota > 0 ? `${storagePct}%` : t('billing:storage.unlimited')}
              </span>
            </div>

            <div className="text-sm font-semibold tabular-nums">
              {storageQuota > 0
                ? t('billing:storage.usedOf', {
                    used: formatLocaleBytes(storageUsed),
                    quota: formatLocaleBytes(storageQuota),
                  })
                : formatLocaleBytes(storageUsed)}
            </div>

            {storageQuota > 0 && (
              <div
                role="progressbar"
                aria-valuenow={storagePct}
                aria-valuemin={0}
                aria-valuemax={100}
                aria-label={t('billing:storage.title')}
                className="h-1.5 w-full overflow-hidden rounded-full bg-default"
              >
                <div
                  className={`h-full rounded-full transition-all ${
                    storagePct >= 95
                      ? 'bg-danger'
                      : storagePct >= 80
                        ? 'bg-warning'
                        : 'bg-success'
                  }`}
                  style={{ width: `${storagePct}%` }}
                />
              </div>
            )}
          </div>

          {(entitlements?.ondemand_threshold_bytes ?? 0) > 0 && (
            <p className="text-xs leading-relaxed text-muted">
              {t('billing:storage.onDemandHint', {
                threshold: formatLocaleBytes(entitlements!.ondemand_threshold_bytes),
              })}
            </p>
          )}
        </Surface>
      </div>

      {billingEnabled && (
        <>
          {/* Region / Currency Switcher (Domestic CNY ¥ <-> Global Stripe USD $) */}
          {hasDualCurrency && (
            <Surface
              variant="secondary"
              data-testid="billing-currency-switcher"
              className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-border/70 px-5 py-3.5 text-xs"
            >
              <div className="flex flex-wrap items-center gap-2.5">
                <span className="font-medium text-muted">
                  {t('billing:currency.regionLabel')}:
                </span>
                <div
                  role="group"
                  aria-label={t('billing:currency.regionLabel')}
                  className="flex flex-wrap gap-1.5"
                >
                  <Button
                    size="sm"
                    variant={selectedCurrency === 'CNY' ? 'primary' : 'secondary'}
                    onPress={() => setUserCurrencyChoice('CNY')}
                  >
                    {t('billing:currency.domesticCny')}
                  </Button>
                  <Button
                    size="sm"
                    variant={selectedCurrency === 'USD' ? 'primary' : 'secondary'}
                    onPress={() => setUserCurrencyChoice('USD')}
                  >
                    {t('billing:currency.globalUsd')}
                  </Button>
                </div>
              </div>

              {selectedCurrency === 'USD' && (
                <span className="text-[11px] text-muted">
                  {t('billing:currency.stripeUsdHint')}
                </span>
              )}
            </Surface>
          )}

          {/* Payment Channel Selector */}
          {paymentProviders.length > 0 && (!hasDualCurrency || selectedCurrency === 'CNY') && (
            <Surface
              variant="secondary"
              className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-border/70 px-5 py-3.5 text-xs"
            >
              <div className="flex flex-wrap items-center gap-3">
                <span className="font-medium text-muted">
                  {t('billing:topup.providerLabel')}:
                </span>
                <div className="flex flex-wrap gap-1.5">
                  {paymentProviders.map((p) => (
                    <Button
                      key={p.provider}
                      size="sm"
                      variant={selectedProvider === p.provider ? 'primary' : 'secondary'}
                      onPress={() => {
                        setUserCurrencyChoice('CNY');
                        setSelectedProvider(p.provider);
                        if (p.channels.length > 0 && !p.channels.includes(selectedChannel)) {
                          setSelectedChannel(p.channels[0]);
                        }
                      }}
                    >
                      {p.provider.toUpperCase()}
                    </Button>
                  ))}
                </div>
              </div>

              {activeProviderObj && activeProviderObj.channels.length > 0 && (
                <div className="flex flex-wrap items-center gap-3">
                  <span className="font-medium text-muted">
                    {t('billing:topup.channelLabel')}:
                  </span>
                  <div className="flex gap-1.5">
                    {activeProviderObj.channels.map((ch) => (
                      <Button
                        key={ch}
                        size="sm"
                        variant={selectedChannel === ch ? 'primary' : 'secondary'}
                        onPress={() => {
                          setUserCurrencyChoice('CNY');
                          setSelectedChannel(ch);
                        }}
                      >
                        {ch === 'alipay'
                          ? t('billing:topup.channelAlipay')
                          : t('billing:topup.channelWxpay')}
                      </Button>
                    ))}
                  </div>
                </div>
              )}
            </Surface>
          )}

          {/* Subscription Plans */}
          {plansQuery.data && plansQuery.data.plans.length > 0 && (
            <section className="space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-base font-semibold">{t('billing:subscription.plansTitle')}</h2>
                <Chip size="sm" variant="soft" color="accent">
                  {selectedCurrency === 'USD'
                    ? t('billing:currency.usdBadge')
                    : t('billing:currency.cnyBadge')}
                </Chip>
              </div>
              <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
                {plansQuery.data.plans
                  .filter((p) => p.is_active)
                  .map((plan) => {
                    const isCurrent = entitlements?.plan.id === plan.id;
                    const isFreePlan =
                      plan.id === 'free' ||
                      (plan.monthly_price_cents === 0 &&
                        plan.yearly_price_cents === 0 &&
                        (plan.monthly_usd_cents ?? 0) === 0 &&
                        (plan.yearly_usd_cents ?? 0) === 0);
                    const canDowngradeToFree =
                      isFreePlan && !isCurrent && entitlements?.plan.id !== 'free';
                    const currentPlan = entitlements?.plan;
                    const isLowerPaidPlan = Boolean(
                      currentPlan &&
                        currentPlan.id !== 'free' &&
                        !isFreePlan &&
                        !isCurrent &&
                        ((plan.sort_order ?? 0) < (currentPlan.sort_order ?? 0) ||
                          plan.monthly_price_cents < currentPlan.monthly_price_cents),
                    );
                    const monthlyDisplayCents = getPlanMonthlyCents(plan, selectedCurrency);
                    const yearlyDisplayCents = getPlanYearlyCents(plan, selectedCurrency);
                    const isDefaultPlanSeed =
                      plan.id in DEFAULT_SEED_PLAN_DESCRIPTIONS &&
                      (!plan.description ||
                        DEFAULT_SEED_PLAN_DESCRIPTIONS[plan.id].has(plan.description));
                    const planDescription = isDefaultPlanSeed
                      ? t(`billing:catalog.plans.${plan.id}`, {
                          defaultValue: plan.description ?? '',
                        })
                      : plan.description;

                    return (
                      <Surface
                        key={plan.id}
                        variant="secondary"
                        className={`flex flex-col justify-between gap-4 rounded-2xl border p-5 ${
                          isCurrent ? 'border-accent' : 'border-border/70'
                        }`}
                      >
                        <div className="space-y-2">
                          <div className="flex items-center justify-between">
                            <h3 className="text-base font-semibold">{plan.name}</h3>
                            {isCurrent && (
                              <Chip size="sm" color="accent" variant="soft">
                                {t('billing:subscription.currentPlan')}
                              </Chip>
                            )}
                          </div>
                          <p className="text-xs leading-relaxed text-muted">{planDescription}</p>
                          <div className="pt-1 text-2xl font-bold tabular-nums">
                            {formatCurrencyAmount(monthlyDisplayCents, selectedCurrency)}
                            <span className="text-xs font-normal text-muted">
                              {' '}
                              {t('billing:subscription.perMonth')}
                            </span>
                          </div>
                          <ul className="space-y-1 pt-2 text-xs text-muted">
                            <li>
                              •{' '}
                              {t('billing:subscription.maxAccounts', {
                                count: plan.max_mail_accounts,
                              })}
                            </li>
                            <li>
                              • {t('billing:storage.title')}:{' '}
                              {plan.storage_quota_bytes > 0
                                ? formatLocaleBytes(plan.storage_quota_bytes)
                                : t('billing:storage.unlimited')}
                            </li>
                            <li>
                              •{' '}
                              {t('billing:subscription.monthlyCreditsBonus', {
                                credits: formatLocaleNumber(plan.monthly_bonus_credits),
                              })}
                            </li>
                            <li>
                              •{' '}
                              {plan.allow_byok
                                ? t('billing:subscription.byokAllowed')
                                : t('billing:subscription.byokLocked')}
                            </li>
                          </ul>
                        </div>

                        <div className="flex flex-col gap-2">
                          {monthlyDisplayCents > 0 && (
                            <Button
                              fullWidth
                              size="sm"
                              variant="primary"
                              isPending={
                                previewLoadingKey === `${plan.id}:monthly:${selectedCurrency}`
                              }
                              isDisabled={
                                previewLoadingKey !== null ||
                                createOrderMut.isPending ||
                                stripeCheckoutMut.isPending
                              }
                              onPress={() => void handleOpenPlanPreview(plan, 'monthly')}
                            >
                              {t('billing:subscription.upgradeMonthly', {
                                price: formatCurrencyAmount(monthlyDisplayCents, selectedCurrency),
                              })}
                            </Button>
                          )}
                          {yearlyDisplayCents > 0 && (
                            <Button
                              fullWidth
                              size="sm"
                              variant="secondary"
                              isPending={
                                previewLoadingKey === `${plan.id}:yearly:${selectedCurrency}`
                              }
                              isDisabled={
                                previewLoadingKey !== null ||
                                createOrderMut.isPending ||
                                stripeCheckoutMut.isPending
                              }
                              onPress={() => void handleOpenPlanPreview(plan, 'yearly')}
                            >
                              {t('billing:subscription.upgradeYearly', {
                                price: formatCurrencyAmount(yearlyDisplayCents, selectedCurrency),
                              })}
                            </Button>
                          )}
                          {isLowerPaidPlan && !hasStripeSubscription && (
                            <p className="rounded-xl bg-surface px-2.5 py-2 text-[11px] leading-relaxed text-muted ring-1 ring-inset ring-border/45">
                              {t('billing:subscription.nonStripeDowngradeHint')}
                            </p>
                          )}
                          {canDowngradeToFree && (
                            <Button
                              fullWidth
                              size="sm"
                              variant="secondary"
                              isPending={
                                previewLoadingKey === `${plan.id}:monthly:${selectedCurrency}`
                              }
                              isDisabled={previewLoadingKey !== null}
                              onPress={() => void handleOpenPlanPreview(plan, 'monthly')}
                            >
                              {t('billing:subscription.switchToFree')}
                            </Button>
                          )}
                        </div>
                      </Surface>
                    );
                  })}
              </div>

              {/* Kettu-style Transparent Guarantees */}
              <div className="grid grid-cols-1 gap-3 pt-2 md:grid-cols-3">
                {(['noDataLoss', 'byokZeroFee', 'openSource'] as const).map((key) => (
                  <div
                    key={key}
                    className="space-y-1 rounded-2xl border border-border/60 bg-surface/60 p-4 text-xs"
                  >
                    <div className="flex items-center gap-1.5 font-semibold text-foreground">
                      <ShieldCheck className="size-3.5 shrink-0 text-success" />
                      <span>{t(`billing:guarantees.${key}.title`)}</span>
                    </div>
                    <p className="leading-relaxed text-muted">
                      {t(`billing:guarantees.${key}.desc`)}
                    </p>
                  </div>
                ))}
              </div>
            </section>
          )}

          {/* Credit Packages + Redeem Code */}
          <div className="grid grid-cols-1 gap-6 lg:grid-cols-3">
            <section className="space-y-3 lg:col-span-2">
              <h2 className="flex items-center gap-2 text-base font-semibold">
                <Gift className="size-4 text-accent" />
                {t('billing:topup.title')}
              </h2>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                {(packagesQuery.data?.packages ?? [])
                  .filter((pkg) => pkg.is_active)
                  .map((pkg) => {
                    const pkgDisplayCents = getPackagePriceCents(pkg, selectedCurrency);
                    const defaultPkg = DEFAULT_SEED_PACKAGES[pkg.id];
                    const pkgName =
                      defaultPkg && pkg.name === defaultPkg.name
                        ? t(`billing:catalog.packages.${pkg.id}.name`, {
                            defaultValue: pkg.name,
                          })
                        : pkg.name;
                    const pkgDescription =
                      defaultPkg && pkg.description === defaultPkg.description
                        ? t(`billing:catalog.packages.${pkg.id}.description`, {
                            defaultValue: pkg.description,
                          })
                        : pkg.description;
                    return (
                      <Surface
                        key={pkg.id}
                        variant="secondary"
                        className="flex flex-col justify-between gap-3 rounded-2xl border border-border/70 p-4"
                      >
                        <div className="space-y-1">
                          <div className="text-sm font-semibold">{pkgName}</div>
                          <div className="text-xl font-bold text-accent tabular-nums">
                            {t('billing:topup.creditsCount', {
                              credits: formatLocaleNumber(pkg.credits_amount),
                            })}
                          </div>
                          {pkg.bonus_credits > 0 && (
                            <Chip size="sm" color="success" variant="soft">
                              +{formatLocaleNumber(pkg.bonus_credits)}
                            </Chip>
                          )}
                          {pkgDescription && (
                            <p className="pt-1 text-xs text-muted">{pkgDescription}</p>
                          )}
                        </div>

                        <div className="space-y-2 pt-2">
                          <div className="text-base font-bold tabular-nums">
                            {formatCurrencyAmount(pkgDisplayCents, selectedCurrency)}
                          </div>
                          {paymentProviders.length > 0 && (
                            <Button
                              fullWidth
                              size="sm"
                              variant={selectedCurrency === 'CNY' ? 'primary' : 'secondary'}
                              isDisabled={createOrderMut.isPending || stripeCheckoutMut.isPending}
                              onPress={() => {
                                setUserCurrencyChoice('CNY');
                                createOrderMut.mutate({
                                  product_type: 'credits_pack',
                                  product_id: pkg.id,
                                });
                              }}
                            >
                              {t('billing:topup.buyNow')}
                            </Button>
                          )}
                          {stripeEnabled && (
                            <Button
                              fullWidth
                              size="sm"
                              variant={
                                selectedCurrency === 'USD' || paymentProviders.length === 0
                                  ? 'primary'
                                  : 'secondary'
                              }
                              isPending={stripeCheckoutMut.isPending}
                              isDisabled={createOrderMut.isPending || stripeCheckoutMut.isPending}
                              onPress={() => {
                                setUserCurrencyChoice('USD');
                                stripeCheckoutMut.mutate({
                                  product_type: 'credits_pack',
                                  product_id: pkg.id,
                                });
                              }}
                            >
                              {t('billing:topup.payWithStripe')}
                            </Button>
                          )}
                        </div>
                      </Surface>
                    );
                  })}
              </div>
            </section>

            {/* Redeem Code Card */}
            <section className="space-y-3">
              <h2 className="flex items-center gap-2 text-base font-semibold">
                <Ticket className="size-4 text-accent" />
                {t('billing:redeem.title')}
              </h2>
              <Surface
                variant="secondary"
                className="flex flex-col gap-3 rounded-2xl border border-border/70 p-4"
              >
                <TextField
                  value={redeemInput}
                  onChange={setRedeemInput}
                  aria-label={t('billing:redeem.title')}
                >
                  <Input placeholder={t('billing:redeem.placeholder')} variant="primary" />
                </TextField>
                <Button
                  fullWidth
                  variant="primary"
                  isDisabled={!redeemInput.trim() || redeemMut.isPending}
                  onPress={() => redeemMut.mutate()}
                >
                  {redeemMut.isPending ? t('common:saving') : t('billing:redeem.submit')}
                </Button>
              </Surface>
            </section>
          </div>
        </>
      )}
    </div>
  );
}
