import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { QRCodeSVG } from 'qrcode.react';
import {
  ArrowUpRightFromSquare,
  Check,
  ChevronLeft,
  CreditCard,
  Gift,
  HardDrive,
  Receipt,
  Sparkles,
  Ticket,
  TriangleExclamation,
} from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  CloseButton,
  Input,
  Modal,
  Spinner,
  Surface,
  TextField,
  toast,
} from '@heroui/react';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { ThemeSwitcher } from '@/lib/theme';
import {
  commercialApi,
  formatCurrencyAmount,
  type CreditPackage,
  type EnabledPaymentProvider,
  type PaymentOrder,
  type Plan,
  type PlanChangePreview,
} from '@/shared/api/commercial';
import {
  formatLocaleBytes,
  formatLocaleDateTime,
  formatLocaleNumber,
} from '@/shared/i18n';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';

type BillingCurrency = 'CNY' | 'USD';

const DEFAULT_SEED_PLAN_DESCRIPTIONS: Record<string, ReadonlySet<string>> = {
  free: new Set([
    'Personal starter tier with core multi-account webmail and monthly AI allowance',
    'Personal starter tier with 5 mailboxes, 1 GiB cache, zero-fee BYOK & monthly AI allowance',
  ]),
  pro: new Set([
    'Power users: more accounts, 10 GiB storage, BYOK, MCP access & generous AI credits',
    'Daily workflow tier: 15 mailboxes, 10 GiB storage, BYOK, MCP access & monthly AI credits',
  ]),
  ultra: new Set([
    'Heavy workflows & teams: 50 accounts, 50 GiB storage, BYOK, MCP & maximum AI credits',
    'High-volume workflows: 50 mailboxes, 50 GiB storage, BYOK, MCP & higher AI limits',
  ]),
};

const DEFAULT_SEED_PACKAGES: Record<string, { name: string; description: string }> = {
  pack_starter: { name: '1,000 Credits', description: 'Starter AI credit pack (never expires)' },
  pack_plus: { name: '6,000 Credits', description: 'Popular AI credit pack (+20% value)' },
  pack_max: { name: '28,000 Credits', description: 'Best value credit pack (+40% value)' },
};

interface PlanPreviewModalState {
  plan: Plan;
  billingCycle: 'monthly' | 'yearly';
  currency: BillingCurrency;
  preview: PlanChangePreview;
}

function getPlanMonthlyCents(plan: Plan, currency: BillingCurrency): number {
  if (currency === 'USD') {
    if (typeof plan.monthly_usd_cents === 'number' && plan.monthly_usd_cents > 0) {
      return plan.monthly_usd_cents;
    }
    return plan.monthly_price_cents;
  }
  return plan.monthly_price_cents;
}

function getPlanYearlyCents(plan: Plan, currency: BillingCurrency): number {
  if (currency === 'USD') {
    if (typeof plan.yearly_usd_cents === 'number' && plan.yearly_usd_cents > 0) {
      return plan.yearly_usd_cents;
    }
    return plan.yearly_price_cents;
  }
  return plan.yearly_price_cents;
}

function getPackagePriceCents(pkg: CreditPackage, currency: BillingCurrency): number {
  if (currency === 'USD') {
    if (typeof pkg.usd_price_cents === 'number' && pkg.usd_price_cents > 0) {
      return pkg.usd_price_cents;
    }
    return pkg.price_cents;
  }
  return pkg.price_cents;
}

export function BillingPage() {
  const { t } = useTranslation(['billing', 'common']);
  const navigate = useNavigate();
  const qc = useQueryClient();

  const summaryQuery = useQuery({
    queryKey: ['billing', 'summary'],
    queryFn: commercialApi.billingSummary,
  });

  const entitlements = summaryQuery.data?.entitlements;
  const billingEnabled = Boolean(
    entitlements?.billing_enabled ?? summaryQuery.data?.billing_enabled,
  );
  const stripeEnabled = Boolean(summaryQuery.data?.stripe_enabled);
  const paymentProviders: EnabledPaymentProvider[] =
    summaryQuery.data?.payment_providers ?? [];

  const plansQuery = useQuery({
    queryKey: ['billing', 'plans'],
    queryFn: commercialApi.listPlans,
    enabled: billingEnabled,
  });

  const packagesQuery = useQuery({
    queryKey: ['billing', 'packages'],
    queryFn: commercialApi.listPackages,
    enabled: billingEnabled,
  });

  const [ledgerOffset, setLedgerOffset] = useState(0);
  const [ordersOffset, setOrdersOffset] = useState(0);
  const LEDGER_PAGE_SIZE = 50;
  const ORDERS_PAGE_SIZE = 20;

  const ledgerQuery = useQuery({
    queryKey: ['billing', 'ledger', ledgerOffset],
    queryFn: () => commercialApi.listLedger(LEDGER_PAGE_SIZE, ledgerOffset),
    enabled: billingEnabled,
  });

  const ordersQuery = useQuery({
    queryKey: ['billing', 'orders', ordersOffset],
    queryFn: () => commercialApi.listOrders(ORDERS_PAGE_SIZE, ordersOffset),
    enabled: billingEnabled,
  });

  const [selectedProvider, setSelectedProvider] = useState<string>('');
  const [selectedChannel, setSelectedChannel] = useState<'alipay' | 'wxpay'>('alipay');
  const [userCurrencyChoice, setUserCurrencyChoice] = useState<BillingCurrency | null>(null);
  const [redeemInput, setRedeemInput] = useState('');
  const [activeOrder, setActiveOrder] = useState<PaymentOrder | null>(null);
  const [planPreviewModal, setPlanPreviewModal] = useState<PlanPreviewModalState | null>(null);
  const [previewLoadingKey, setPreviewLoadingKey] = useState<string | null>(null);

  const hasDomesticGateway = paymentProviders.length > 0;
  const hasDualCurrency = hasDomesticGateway && stripeEnabled;
  const selectedCurrency: BillingCurrency =
    !hasDomesticGateway && stripeEnabled
      ? 'USD'
      : hasDualCurrency
        ? (userCurrencyChoice ?? 'CNY')
        : 'CNY';

  useEffect(() => {
    const sp = new URLSearchParams(window.location.search);
    const stripeState = sp.get('stripe');
    if (stripeState === 'success') {
      toast.success(t('billing:topup.stripeSuccess'));
      void qc.invalidateQueries({ queryKey: ['billing'] });
      void qc.invalidateQueries({ queryKey: ['my-ai-config'] });
      sp.delete('stripe');
      sp.delete('order');
      window.history.replaceState({}, '', sp.toString() ? `?${sp.toString()}` : window.location.pathname);
    } else if (stripeState === 'cancel') {
      toast.warning(t('billing:topup.stripeCancelled'));
      sp.delete('stripe');
      sp.delete('order');
      window.history.replaceState({}, '', sp.toString() ? `?${sp.toString()}` : window.location.pathname);
    }
  }, [qc, t]);

  useEffect(() => {
    if (paymentProviders.length === 0) return;
    const exists = paymentProviders.find((p) => p.provider === selectedProvider);
    const picked = exists ?? paymentProviders[0];
    if (picked.provider !== selectedProvider) {
      setSelectedProvider(picked.provider);
    }
    if (picked.channels.length > 0 && !picked.channels.includes(selectedChannel)) {
      setSelectedChannel(picked.channels[0]);
    }
  }, [paymentProviders, selectedProvider, selectedChannel]);

  const activeProviderObj = useMemo(
    () => paymentProviders.find((p) => p.provider === selectedProvider) ?? paymentProviders[0],
    [paymentProviders, selectedProvider],
  );

  const createOrderMut = useMutation({
    mutationFn: (payload: {
      product_type: 'credits_pack' | 'plan_monthly' | 'plan_yearly';
      product_id: string;
    }) => {
      const provider = activeProviderObj?.provider;
      if (!provider) {
        throw new Error(t('common:errors.PAYMENT_FAILED'));
      }
      const channel = activeProviderObj.channels.includes(selectedChannel)
        ? selectedChannel
        : activeProviderObj.channels[0] ?? 'alipay';
      return commercialApi.createOrder({
        provider,
        channel,
        product_type: payload.product_type,
        product_id: payload.product_id,
      });
    },
    onSuccess: (res) => {
      setPlanPreviewModal(null);
      setActiveOrder(res.order);
      void qc.invalidateQueries({ queryKey: ['billing', 'orders'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const stripeCheckoutMut = useMutation({
    mutationFn: (payload: {
      product_type: 'credits_pack' | 'plan_monthly' | 'plan_yearly';
      product_id: string;
    }) => commercialApi.createStripeCheckout(payload),
    onSuccess: (res) => {
      if (typeof res.url === 'string' && /^https?:\/\//i.test(res.url.trim())) {
        window.location.assign(res.url.trim());
      }
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const stripePortalMut = useMutation({
    mutationFn: () => commercialApi.createStripePortal(window.location.href),
    onSuccess: (res) => {
      if (typeof res.url === 'string' && /^https?:\/\//i.test(res.url.trim())) {
        window.location.assign(res.url.trim());
      }
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const scheduleDowngradeMut = useMutation({
    mutationFn: (targetPlanId: string) => commercialApi.scheduleDowngrade(targetPlanId),
    onSuccess: (_res, targetPlanId) => {
      const targetName =
        plansQuery.data?.plans.find((p) => p.id === targetPlanId)?.name || targetPlanId;
      setPlanPreviewModal(null);
      toast.success(t('billing:planPreview.downgradeScheduled', { plan: targetName }));
      void qc.invalidateQueries({ queryKey: ['billing'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const cancelDowngradeMut = useMutation({
    mutationFn: commercialApi.cancelScheduledDowngrade,
    onSuccess: () => {
      toast.success(t('billing:scheduledDowngrade.cancelSuccess'));
      void qc.invalidateQueries({ queryKey: ['billing'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const redeemMut = useMutation({
    mutationFn: () => commercialApi.redeemCode(redeemInput.trim()),
    onSuccess: (res) => {
      setRedeemInput('');
      void qc.invalidateQueries({ queryKey: ['billing'] });
      void qc.invalidateQueries({ queryKey: ['my-ai-config'] });
      if (res.result.reward_type === 'credits') {
        toast.success(
          t('billing:redeem.successCredits', {
            credits: formatLocaleNumber(res.result.credits_amount ?? 0),
          }),
        );
      } else {
        toast.success(
          t('billing:redeem.successPlan', {
            plan: res.result.plan_id ?? '',
            days: res.result.plan_days ?? 0,
          }),
        );
      }
    },
    onError: (err: Error) => showErrorToast(err),
  });

  async function handleOpenPlanPreview(
    plan: Plan,
    billingCycle: 'monthly' | 'yearly',
    currencyOverride?: BillingCurrency,
  ) {
    const targetCurrency: BillingCurrency = currencyOverride ?? selectedCurrency;
    const key = `${plan.id}:${billingCycle}:${targetCurrency}`;
    setPreviewLoadingKey(key);
    try {
      const res = await commercialApi.previewPlanChange({
        target_plan_id: plan.id,
        billing_cycle: billingCycle,
        currency: targetCurrency,
      });
      const resolvedCurrency: BillingCurrency =
        res.preview.currency?.trim().toUpperCase() === 'USD' ? 'USD' : targetCurrency;
      setPlanPreviewModal({
        plan,
        billingCycle,
        currency: resolvedCurrency,
        preview: res.preview,
      });
    } catch (err) {
      showErrorToast(err);
    } finally {
      setPreviewLoadingKey(null);
    }
  }

  // Poll pending payment order every 3s while modal is open
  useEffect(() => {
    if (!activeOrder || activeOrder.status !== 'pending') return;
    let cancelled = false;
    const timer = window.setInterval(() => {
      void commercialApi
        .getOrder(activeOrder.order_no)
        .then((res) => {
          if (cancelled) return;
          setActiveOrder(res.order);
          if (res.order.status === 'paid') {
            toast.success(t('billing:topup.paidSuccess'));
            void qc.invalidateQueries({ queryKey: ['billing'] });
            void qc.invalidateQueries({ queryKey: ['my-ai-config'] });
          }
        })
        .catch(() => {
          // Transient polling errors ignored; next interval retries
        });
    }, 3000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [activeOrder, qc, t]);

  const storageUsed = entitlements?.storage_used_bytes ?? 0;
  const storageQuota = entitlements?.storage_quota_bytes ?? 0;
  const storagePct =
    storageQuota > 0 ? Math.min(100, Math.round((storageUsed / storageQuota) * 100)) : 0;

  const scheduledPlanId = entitlements?.subscription?.scheduled_plan_id?.trim() || '';
  const scheduledPlanName =
    plansQuery.data?.plans.find((p) => p.id === scheduledPlanId)?.name || scheduledPlanId;
  const hasStripeSubscription = Boolean(
    entitlements?.subscription?.stripe_subscription_id?.trim(),
  );

  const orders = ordersQuery.data?.orders ?? [];

  function formatOrderMoney(cents: number, currency?: string): string {
    return formatCurrencyAmount(cents, (currency || 'CNY').trim().toUpperCase());
  }

  function getOrderCurrency(order?: PaymentOrder | null): string | undefined {
    return (order as (PaymentOrder & { currency?: string }) | null | undefined)?.currency;
  }

  function formatOrderProduct(order: PaymentOrder): string {
    const typeLabel = t(`billing:orders.productTypes.${order.product_type}`, {
      defaultValue: order.product_type,
    });
    return `${typeLabel} (${order.product_id})`;
  }

  function orderStatusColor(status: PaymentOrder['status']): 'success' | 'warning' | 'danger' | 'default' {
    switch (status) {
      case 'paid':
        return 'success';
      case 'pending':
        return 'warning';
      case 'refunded':
        return 'danger';
      default:
        return 'default';
    }
  }

  return (
    <div className="min-h-screen bg-background text-foreground">
      <header className="sticky top-0 z-20 border-b border-border bg-background/95 backdrop-blur-sm">
        <div className="mx-auto flex max-w-6xl items-center justify-between gap-3 px-4 py-3 sm:px-6">
          <div className="flex min-w-0 items-center gap-3">
            <Button
              size="sm"
              variant="secondary"
              onPress={() => navigate('/mail')}
            >
              <ChevronLeft className="size-4" />
              {t('billing:backToMail')}
            </Button>
            <div className="min-w-0">
              <h1 className="truncate text-base font-semibold sm:text-lg">
                {t('billing:title')}
              </h1>
              <p className="hidden truncate text-xs text-muted sm:block">
                {t('billing:subtitle')}
              </p>
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <LanguageSwitcher compact />
            <ThemeSwitcher compact idPrefix="billing-theme" />
          </div>
        </div>
      </header>

      <main className="mx-auto flex max-w-6xl flex-col gap-6 px-4 py-6 sm:px-6">
        {summaryQuery.isLoading ? (
          <div className="flex items-center justify-center py-20">
            <Spinner size="lg" />
          </div>
        ) : summaryQuery.isError ? (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>
                {(summaryQuery.error as Error)?.message || t('common:errors.INTERNAL_ERROR')}
              </Alert.Description>
            </Alert.Content>
          </Alert>
        ) : (
          <>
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
              <Surface variant="secondary" className="flex flex-col justify-between gap-4 rounded-2xl border border-border p-5">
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
                  <div className="rounded-xl border border-border/70 bg-surface px-3 py-2 text-xs text-muted">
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
              <Surface variant="secondary" className="flex flex-col justify-between gap-4 rounded-2xl border border-border p-5">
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
                          entitlements?.plan.allow_byok
                            ? 'size-3.5 text-success'
                            : 'size-3.5 text-muted'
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
              <Surface variant="secondary" className="flex flex-col justify-between gap-4 rounded-2xl border border-border p-5">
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
                      className="h-2.5 w-full overflow-hidden rounded-full bg-default"
                    >
                      <div
                        className={`h-full rounded-full transition-all ${
                          storagePct >= 90 ? 'bg-danger' : 'bg-accent'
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
                    className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-border px-5 py-3.5 text-xs"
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
                  <Surface variant="secondary" className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-border px-5 py-3.5 text-xs">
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
                                isCurrent ? 'border-accent' : 'border-border'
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
                                <p className="text-xs text-muted">{planDescription}</p>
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
                                      price: formatCurrencyAmount(
                                        monthlyDisplayCents,
                                        selectedCurrency,
                                      ),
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
                                      price: formatCurrencyAmount(
                                        yearlyDisplayCents,
                                        selectedCurrency,
                                      ),
                                    })}
                                  </Button>
                                )}
                                {isLowerPaidPlan && !hasStripeSubscription && (
                                  <p className="rounded-xl border border-border/70 bg-surface px-2.5 py-2 text-[11px] leading-relaxed text-muted">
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
                              className="flex flex-col justify-between gap-3 rounded-2xl border border-border p-4"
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
                      className="flex flex-col gap-3 rounded-2xl border border-border p-4"
                    >
                      <TextField
                        value={redeemInput}
                        onChange={setRedeemInput}
                        aria-label={t('billing:redeem.title')}
                      >
                        <Input
                          placeholder={t('billing:redeem.placeholder')}
                          variant="primary"
                        />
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

                {/* Order History & Receipts */}
                <section className="space-y-3">
                  <h2 className="flex items-center gap-2 text-base font-semibold">
                    <Receipt className="size-4 text-accent" />
                    {t('billing:orders.title')}
                  </h2>
                  <Surface
                    variant="secondary"
                    className="overflow-x-auto rounded-2xl border border-border"
                  >
                    <table className="w-full min-w-[720px] text-left text-xs">
                      <thead className="border-b border-border bg-default/40 text-muted">
                        <tr>
                          <th className="px-4 py-2.5 font-medium">{t('billing:orders.orderNo')}</th>
                          <th className="px-4 py-2.5 font-medium">{t('billing:orders.invoiceNo')}</th>
                          <th className="px-4 py-2.5 font-medium">{t('billing:orders.product')}</th>
                          <th className="px-4 py-2.5 text-right font-medium">{t('billing:orders.amount')}</th>
                          <th className="px-4 py-2.5 font-medium">{t('billing:orders.status')}</th>
                          <th className="px-4 py-2.5 font-medium">{t('billing:orders.paidAt')}</th>
                          <th className="px-4 py-2.5 text-right font-medium">{t('billing:orders.receipt')}</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border/60">
                        {orders.length === 0 ? (
                          <tr>
                            <td colSpan={7} className="px-4 py-8 text-center text-muted">
                              {t('common:noData')}
                            </td>
                          </tr>
                        ) : (
                          orders.map((order) => (
                            <tr key={order.id}>
                              <td className="px-4 py-2.5 font-mono text-[11px]">{order.order_no}</td>
                              <td className="px-4 py-2.5 font-mono text-[11px] text-muted">
                                {order.invoice_no || '—'}
                              </td>
                              <td className="px-4 py-2.5 font-medium">{formatOrderProduct(order)}</td>
                              <td className="px-4 py-2.5 text-right tabular-nums">
                                <div className="font-semibold">
                                  {formatOrderMoney(order.amount_cents, getOrderCurrency(order))}
                                </div>
                                {(order.proration_credit_cents ?? 0) > 0 && (
                                  <div className="text-[10px] text-muted">
                                    {t('billing:orders.prorationNote', {
                                      credit: formatOrderMoney(
                                        order.proration_credit_cents!,
                                        getOrderCurrency(order),
                                      ),
                                    })}
                                  </div>
                                )}
                              </td>
                              <td className="px-4 py-2.5">
                                <Chip size="sm" variant="soft" color={orderStatusColor(order.status)}>
                                  {t(`billing:orders.statuses.${order.status}`, {
                                    defaultValue: order.status,
                                  })}
                                </Chip>
                              </td>
                              <td className="px-4 py-2.5 whitespace-nowrap text-muted">
                                {formatLocaleDateTime(order.paid_at || order.created_at)}
                              </td>
                              <td className="px-4 py-2.5 text-right">
                                {order.status === 'paid' || order.status === 'refunded' ? (
                                  <a
                                    href={commercialApi.getOrderReceiptUrl(order.order_no)}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className="inline-flex items-center gap-1 rounded-lg border border-border bg-surface px-2.5 py-1 text-[11px] font-medium text-foreground transition-colors hover:bg-default/60"
                                  >
                                    <span>{t('billing:orders.viewReceipt')}</span>
                                    <ArrowUpRightFromSquare className="size-3" />
                                  </a>
                                ) : (
                                  <span className="text-muted">—</span>
                                )}
                              </td>
                            </tr>
                          ))
                        )}
                      </tbody>
                    </table>
                  </Surface>
                  {(ordersOffset > 0 || orders.length >= ORDERS_PAGE_SIZE) && (
                    <div className="flex items-center justify-end gap-2">
                      <Button
                        size="sm"
                        variant="secondary"
                        isDisabled={ordersOffset <= 0 || ordersQuery.isFetching}
                        onPress={() =>
                          setOrdersOffset((prev) => Math.max(0, prev - ORDERS_PAGE_SIZE))
                        }
                      >
                        {t('billing:pagination.prev')}
                      </Button>
                      <Button
                        size="sm"
                        variant="secondary"
                        isDisabled={orders.length < ORDERS_PAGE_SIZE || ordersQuery.isFetching}
                        onPress={() => setOrdersOffset((prev) => prev + ORDERS_PAGE_SIZE)}
                      >
                        {t('billing:pagination.next')}
                      </Button>
                    </div>
                  )}
                </section>

                {/* Credit Ledger */}
                <section className="space-y-3">
                  <h2 className="text-base font-semibold">{t('billing:ledger.title')}</h2>
                  <Surface
                    variant="secondary"
                    className="overflow-x-auto rounded-2xl border border-border"
                  >
                    <table className="w-full min-w-[560px] text-left text-xs">
                      <thead className="border-b border-border bg-default/40 text-muted">
                        <tr>
                          <th className="px-4 py-2.5 font-medium">{t('billing:ledger.time')}</th>
                          <th className="px-4 py-2.5 font-medium">{t('billing:ledger.reason')}</th>
                          <th className="px-4 py-2.5 font-medium">{t('billing:ledger.pool')}</th>
                          <th className="px-4 py-2.5 text-right font-medium">
                            {t('billing:ledger.delta')}
                          </th>
                          <th className="px-4 py-2.5 text-right font-medium">
                            {t('billing:ledger.balanceAfter')}
                          </th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border/60">
                        {(ledgerQuery.data?.entries ?? []).length === 0 ? (
                          <tr>
                            <td colSpan={5} className="px-4 py-8 text-center text-muted">
                              {t('common:noData')}
                            </td>
                          </tr>
                        ) : (
                          (ledgerQuery.data?.entries ?? []).map((entry) => (
                            <tr key={entry.id}>
                              <td className="px-4 py-2.5 whitespace-nowrap text-muted">
                                {formatLocaleDateTime(entry.created_at)}
                              </td>
                              <td className="px-4 py-2.5 font-medium">{entry.reason}</td>
                              <td className="px-4 py-2.5">
                                <Chip size="sm" variant="soft">
                                  {entry.pool === 'bonus'
                                    ? t('billing:ledger.poolBonus')
                                    : t('billing:ledger.poolPaid')}
                                </Chip>
                              </td>
                              <td
                                className={`px-4 py-2.5 text-right font-semibold tabular-nums ${
                                  entry.delta_credits >= 0 ? 'text-success' : 'text-danger'
                                }`}
                              >
                                {entry.delta_credits >= 0 ? '+' : ''}
                                {formatLocaleNumber(entry.delta_credits)}
                              </td>
                                <td className="px-4 py-2.5 text-right tabular-nums">
                                  {formatLocaleNumber(entry.balance_after)}
                                </td>
                              </tr>
                            ))
                          )}
                        </tbody>
                      </table>
                    </Surface>
                    {(ledgerOffset > 0 ||
                      (ledgerQuery.data?.entries ?? []).length >= LEDGER_PAGE_SIZE) && (
                      <div className="flex items-center justify-end gap-2">
                        <Button
                          size="sm"
                          variant="secondary"
                          isDisabled={ledgerOffset <= 0 || ledgerQuery.isFetching}
                          onPress={() =>
                            setLedgerOffset((prev) => Math.max(0, prev - LEDGER_PAGE_SIZE))
                          }
                        >
                          {t('billing:pagination.prev')}
                        </Button>
                        <Button
                          size="sm"
                          variant="secondary"
                          isDisabled={
                            (ledgerQuery.data?.entries ?? []).length < LEDGER_PAGE_SIZE ||
                            ledgerQuery.isFetching
                          }
                          onPress={() => setLedgerOffset((prev) => prev + LEDGER_PAGE_SIZE)}
                        >
                          {t('billing:pagination.next')}
                        </Button>
                      </div>
                    )}
                  </section>
              </>
            )}
          </>
        )}
      </main>

      {/* Plan Change Preview Modal */}
      <Modal.Backdrop
        isOpen={!!planPreviewModal}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setPlanPreviewModal(null);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog aria-label={t('billing:planPreview.title')} className="space-y-4 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold">{t('billing:planPreview.title')}</h3>
              <CloseButton onPress={() => setPlanPreviewModal(null)} />
            </div>

              {planPreviewModal && (() => {
                const previewCurrency: BillingCurrency =
                  planPreviewModal.preview.currency?.trim().toUpperCase() === 'USD'
                    ? 'USD'
                    : planPreviewModal.currency;
                const standardCycleDays = planPreviewModal.billingCycle === 'yearly' ? 365 : 30;
                const targetDays = planPreviewModal.preview.target_plan_days ?? standardCycleDays;
                const hasExtendedDays =
                  planPreviewModal.preview.change_type !== 'downgrade' &&
                  targetDays > standardCycleDays;
                const minPayableCents = previewCurrency === 'USD' ? 50 : 1;
                const minPayableFormatted = formatCurrencyAmount(minPayableCents, previewCurrency);
                const isMinLocked =
                  planPreviewModal.preview.change_type !== 'downgrade' &&
                  (planPreviewModal.preview.proration_credit_cents ?? 0) > 0 &&
                  planPreviewModal.preview.payable_cents === minPayableCents;
                const paidSubCurrency =
                  entitlements?.subscription?.paid_currency?.trim().toUpperCase() || '';
                const isCrossCurrencyNoCredit =
                  planPreviewModal.preview.change_type === 'upgrade' &&
                  (entitlements?.subscription?.paid_amount_cents ?? 0) > 0 &&
                  paidSubCurrency !== '' &&
                  paidSubCurrency !== previewCurrency &&
                  (planPreviewModal.preview.proration_credit_cents ?? 0) === 0;

                return (
                  <div className="space-y-4 text-xs">
                    {hasDualCurrency && planPreviewModal.preview.change_type !== 'downgrade' && (
                      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border/70 bg-default/30 px-3 py-2">
                        <span className="text-[11px] font-medium text-muted">
                          {t('billing:planPreview.settlementCurrency')}:
                        </span>
                        <div className="flex flex-wrap gap-1.5">
                          <Button
                            size="sm"
                            variant={previewCurrency === 'CNY' ? 'primary' : 'secondary'}
                            isDisabled={previewLoadingKey !== null}
                            onPress={() => {
                              if (previewCurrency !== 'CNY') {
                                setUserCurrencyChoice('CNY');
                                void handleOpenPlanPreview(
                                  planPreviewModal.plan,
                                  planPreviewModal.billingCycle,
                                  'CNY',
                                );
                              }
                            }}
                          >
                            {t('billing:currency.domesticCny')}
                          </Button>
                          <Button
                            size="sm"
                            variant={previewCurrency === 'USD' ? 'primary' : 'secondary'}
                            isDisabled={previewLoadingKey !== null}
                            onPress={() => {
                              if (previewCurrency !== 'USD') {
                                setUserCurrencyChoice('USD');
                                void handleOpenPlanPreview(
                                  planPreviewModal.plan,
                                  planPreviewModal.billingCycle,
                                  'USD',
                                );
                              }
                            }}
                          >
                            {t('billing:currency.globalUsd')}
                          </Button>
                        </div>
                      </div>
                    )}

                    <div className="flex items-center justify-between rounded-xl border border-border bg-default/40 px-3.5 py-2.5">
                      <div>
                        <div className="font-semibold text-foreground">
                          {planPreviewModal.plan.name}
                        </div>
                        <div className="text-[11px] text-muted">
                          {planPreviewModal.billingCycle === 'yearly'
                            ? t('billing:planPreview.cycleYearly')
                            : t('billing:planPreview.cycleMonthly')}
                        </div>
                      </div>
                      <Chip
                        size="sm"
                        variant="soft"
                        color={
                          planPreviewModal.preview.change_type === 'downgrade'
                            ? 'warning'
                            : 'accent'
                        }
                      >
                        {t(
                          `billing:planPreview.changeType.${planPreviewModal.preview.change_type}`,
                          { defaultValue: planPreviewModal.preview.change_type },
                        )}
                      </Chip>
                    </div>

                    <div className="space-y-2 rounded-xl border border-border bg-surface p-3.5">
                      <div className="flex items-center justify-between">
                        <span className="text-muted">{t('billing:planPreview.basePrice')}</span>
                        <span className="font-mono font-medium">
                          {formatCurrencyAmount(
                            planPreviewModal.preview.base_price_cents,
                            previewCurrency,
                          )}
                        </span>
                      </div>
                      <div className="flex items-center justify-between">
                        <span className="text-muted">{t('billing:planPreview.remainingDays')}</span>
                        <span className="font-mono">
                          {t('billing:planPreview.daysCount', {
                            days: planPreviewModal.preview.remaining_days,
                          })}
                        </span>
                      </div>
                      <div className="flex items-center justify-between">
                        <span className="text-muted">{t('billing:planPreview.prorationCredit')}</span>
                        <span className="font-mono text-success">
                          -
                          {formatCurrencyAmount(
                            planPreviewModal.preview.proration_credit_cents,
                            previewCurrency,
                          )}
                        </span>
                      </div>
                      {planPreviewModal.preview.change_type !== 'downgrade' && targetDays > 0 && (
                        <div className="flex items-center justify-between">
                          <span className="text-muted">
                            {t('billing:planPreview.targetPlanDays')}
                          </span>
                          <span
                            className={`font-mono ${
                              hasExtendedDays ? 'font-semibold text-accent' : ''
                            }`}
                          >
                            {t('billing:planPreview.daysCount', { days: targetDays })}
                          </span>
                        </div>
                      )}
                      <div className="flex items-center justify-between border-t border-border pt-2 font-semibold">
                        <span>{t('billing:planPreview.payableAmount')}</span>
                        <span className="font-mono text-base text-accent">
                          {formatCurrencyAmount(
                            planPreviewModal.preview.payable_cents,
                            previewCurrency,
                          )}
                        </span>
                      </div>
                      {isMinLocked && !hasExtendedDays && (
                        <div className="text-right text-[11px] text-muted">
                          {t('billing:planPreview.minPayableHint', {
                            minAmount: minPayableFormatted,
                          })}
                        </div>
                      )}
                      {planPreviewModal.preview.effective_at && (
                        <div className="flex items-center justify-between text-[11px] text-muted">
                          <span>{t('billing:planPreview.effectiveAt')}</span>
                          <span>{formatLocaleDateTime(planPreviewModal.preview.effective_at)}</span>
                        </div>
                      )}
                    </div>

                    {hasExtendedDays && (
                      <Alert status="accent">
                        <Alert.Indicator />
                        <Alert.Content>
                          <Alert.Description className="text-xs leading-relaxed">
                            {t('billing:planPreview.extendedDaysNotice', {
                              days: targetDays,
                              minAmount: minPayableFormatted,
                            })}
                          </Alert.Description>
                        </Alert.Content>
                      </Alert>
                    )}

                    {isCrossCurrencyNoCredit && (
                      <Alert status="warning">
                        <Alert.Indicator />
                        <Alert.Content>
                          <Alert.Description className="text-xs leading-relaxed">
                            {t('billing:planPreview.crossCurrencyProrationNote', {
                              fromCurrency: paidSubCurrency,
                              toCurrency: previewCurrency,
                            })}
                          </Alert.Description>
                        </Alert.Content>
                      </Alert>
                    )}

                    {planPreviewModal.preview.change_type === 'downgrade' ? (
                      <Alert status="warning">
                        <Alert.Indicator />
                        <Alert.Content className="space-y-1.5">
                          <Alert.Description className="text-xs">
                            {!hasStripeSubscription &&
                            planPreviewModal.preview.target_plan_id !== 'free'
                              ? t('billing:planPreview.nonStripeDowngradeRule')
                              : t('billing:planPreview.downgradeNotice')}
                          </Alert.Description>
                          {!hasStripeSubscription &&
                            planPreviewModal.preview.target_plan_id === 'free' && (
                              <p className="text-[11px] text-muted">
                                {t('billing:planPreview.nonStripeFreeDowngradeNote')}
                              </p>
                            )}
                        </Alert.Content>
                      </Alert>
                    ) : null}

                    <div className="flex flex-wrap justify-end gap-2 pt-1">
                      <Button
                        size="sm"
                        variant="secondary"
                        onPress={() => setPlanPreviewModal(null)}
                      >
                        {t('common:cancel')}
                      </Button>

                      {planPreviewModal.preview.change_type === 'downgrade' ? (
                        !hasStripeSubscription &&
                        planPreviewModal.preview.target_plan_id !== 'free' ? (
                          <Button
                            size="sm"
                            variant="primary"
                            isPending={scheduleDowngradeMut.isPending}
                            onPress={() => scheduleDowngradeMut.mutate('free')}
                          >
                            <TriangleExclamation className="size-3.5" />
                            {t('billing:planPreview.confirmDowngradeToFree')}
                          </Button>
                        ) : (
                          <Button
                            size="sm"
                            variant="primary"
                            isPending={scheduleDowngradeMut.isPending}
                            onPress={() =>
                              scheduleDowngradeMut.mutate(planPreviewModal.preview.target_plan_id)
                            }
                          >
                            <TriangleExclamation className="size-3.5" />
                            {t('billing:planPreview.confirmDowngrade')}
                          </Button>
                        )
                      ) : (
                        <>
                          {paymentProviders.length > 0 && (
                            <Button
                              size="sm"
                              variant={previewCurrency === 'CNY' ? 'primary' : 'secondary'}
                              isPending={createOrderMut.isPending}
                              isDisabled={createOrderMut.isPending || stripeCheckoutMut.isPending}
                              onPress={() =>
                                createOrderMut.mutate({
                                  product_type:
                                    planPreviewModal.billingCycle === 'yearly'
                                      ? 'plan_yearly'
                                      : 'plan_monthly',
                                  product_id: planPreviewModal.preview.target_plan_id,
                                })
                              }
                            >
                              {t('billing:planPreview.payWithGateway')}
                            </Button>
                          )}
                          {stripeEnabled && (
                            <Button
                              size="sm"
                              variant={
                                previewCurrency === 'USD' || paymentProviders.length === 0
                                  ? 'primary'
                                  : 'secondary'
                              }
                              isPending={stripeCheckoutMut.isPending}
                              isDisabled={createOrderMut.isPending || stripeCheckoutMut.isPending}
                              onPress={() =>
                                stripeCheckoutMut.mutate({
                                  product_type:
                                    planPreviewModal.billingCycle === 'yearly'
                                      ? 'plan_yearly'
                                      : 'plan_monthly',
                                  product_id: planPreviewModal.preview.target_plan_id,
                                })
                              }
                            >
                              {t('billing:planPreview.payWithStripe')}
                            </Button>
                          )}
                        </>
                      )}
                    </div>
                  </div>
                );
              })()}
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>

      {/* Checkout Modal (QR / Pay URL) */}
      <Modal.Backdrop
        isOpen={!!activeOrder}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setActiveOrder(null);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog aria-label={t('billing:topup.checkoutTitle')} className="space-y-4 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold">{t('billing:topup.checkoutTitle')}</h3>
              <CloseButton onPress={() => setActiveOrder(null)} />
            </div>

            {activeOrder && (
              <div className="space-y-4 text-center text-xs">
                <div className="space-y-1">
                  <div className="text-muted">
                    {t('billing:topup.orderNo', { orderNo: activeOrder.order_no })}
                  </div>
                  <div className="text-lg font-bold text-foreground tabular-nums">
                    {t('billing:topup.amount', {
                      amount: formatOrderMoney(
                        activeOrder.amount_cents,
                        getOrderCurrency(activeOrder),
                      ),
                    })}
                  </div>
                </div>

                {activeOrder.status === 'paid' ? (
                  <Alert status="success">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description>{t('billing:topup.paidSuccess')}</Alert.Description>
                    </Alert.Content>
                  </Alert>
                ) : (
                  <>
                    {activeOrder.qr_code && (
                      <div className="flex flex-col items-center gap-3">
                        <div className="rounded-2xl bg-white p-4 shadow-sm">
                          <QRCodeSVG value={activeOrder.qr_code} size={200} />
                        </div>
                        <p className="text-muted">{t('billing:topup.scanQrHint')}</p>
                      </div>
                    )}

                    {typeof activeOrder.pay_url === 'string' &&
                      /^https?:\/\//i.test(activeOrder.pay_url.trim()) && (
                      <a
                        href={activeOrder.pay_url.trim()}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex w-full items-center justify-center gap-2 rounded-xl bg-accent px-4 py-2.5 text-sm font-medium text-accent-foreground transition-opacity hover:opacity-90"
                      >
                        <span>{t('billing:topup.openPayLink')}</span>
                        <ArrowUpRightFromSquare className="size-4" />
                      </a>
                    )}

                    <div className="flex items-center justify-center gap-2 text-muted">
                      <Spinner size="sm" />
                      <span>{t('billing:topup.waitingPayment')}</span>
                    </div>
                  </>
                )}
              </div>
            )}
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}

export default BillingPage;
