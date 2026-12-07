import { useEffect, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from '@heroui/react';
import { showErrorToast } from '@/lib/api/errorFeedback';
import {
  commercialApi,
  formatCurrencyAmount,
  type CreditPackage,
  type EnabledPaymentProvider,
  type PaymentOrder,
  type Plan,
  type PlanChangePreview,
} from '@/shared/api/commercial';
import { formatLocaleNumber } from '@/shared/i18n';

export type BillingCurrency = 'CNY' | 'USD';

export const DEFAULT_SEED_PLAN_DESCRIPTIONS: Record<string, ReadonlySet<string>> = {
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

export const DEFAULT_SEED_PACKAGES: Record<string, { name: string; description: string }> = {
  pack_starter: { name: '1,000 Credits', description: 'Starter AI credit pack (never expires)' },
  pack_plus: { name: '6,000 Credits', description: 'Popular AI credit pack (+20% value)' },
  pack_max: { name: '28,000 Credits', description: 'Best value credit pack (+40% value)' },
};

export interface PlanPreviewModalState {
  plan: Plan;
  billingCycle: 'monthly' | 'yearly';
  currency: BillingCurrency;
  preview: PlanChangePreview;
}

export function getPlanMonthlyCents(plan: Plan, currency: BillingCurrency): number {
  if (currency === 'USD') {
    if (typeof plan.monthly_usd_cents === 'number' && plan.monthly_usd_cents > 0) {
      return plan.monthly_usd_cents;
    }
    return plan.monthly_price_cents;
  }
  return plan.monthly_price_cents;
}

export function getPlanYearlyCents(plan: Plan, currency: BillingCurrency): number {
  if (currency === 'USD') {
    if (typeof plan.yearly_usd_cents === 'number' && plan.yearly_usd_cents > 0) {
      return plan.yearly_usd_cents;
    }
    return plan.yearly_price_cents;
  }
  return plan.yearly_price_cents;
}

export function getPackagePriceCents(pkg: CreditPackage, currency: BillingCurrency): number {
  if (currency === 'USD') {
    if (typeof pkg.usd_price_cents === 'number' && pkg.usd_price_cents > 0) {
      return pkg.usd_price_cents;
    }
    return pkg.price_cents;
  }
  return pkg.price_cents;
}

export function formatOrderMoney(cents: number, currency?: string): string {
  return formatCurrencyAmount(cents, (currency || 'CNY').trim().toUpperCase());
}

export function getOrderCurrency(order?: PaymentOrder | null): string | undefined {
  return (order as (PaymentOrder & { currency?: string }) | null | undefined)?.currency;
}

export function orderStatusColor(
  status: PaymentOrder['status'],
): 'success' | 'warning' | 'danger' | 'default' {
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

export function useBillingController(options: { loadCatalog?: boolean; loadHistory?: boolean } = {}) {
  const { loadCatalog = true, loadHistory = false } = options;
  const { t } = useTranslation(['billing', 'common']);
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
    enabled: billingEnabled && loadCatalog,
  });

  const packagesQuery = useQuery({
    queryKey: ['billing', 'packages'],
    queryFn: commercialApi.listPackages,
    enabled: billingEnabled && loadCatalog,
  });

  const [ledgerOffset, setLedgerOffset] = useState(0);
  const [ordersOffset, setOrdersOffset] = useState(0);
  const LEDGER_PAGE_SIZE = 50;
  const ORDERS_PAGE_SIZE = 20;

  const ledgerQuery = useQuery({
    queryKey: ['billing', 'ledger', ledgerOffset],
    queryFn: () => commercialApi.listLedger(LEDGER_PAGE_SIZE, ledgerOffset),
    enabled: billingEnabled && loadHistory,
  });

  const ordersQuery = useQuery({
    queryKey: ['billing', 'orders', ordersOffset],
    queryFn: () => commercialApi.listOrders(ORDERS_PAGE_SIZE, ordersOffset),
    enabled: billingEnabled && loadHistory,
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

  return {
    summaryQuery,
    entitlements,
    billingEnabled,
    stripeEnabled,
    paymentProviders,
    activeProviderObj,
    plansQuery,
    packagesQuery,
    ledgerQuery,
    ordersQuery,
    ledgerOffset,
    setLedgerOffset,
    ordersOffset,
    setOrdersOffset,
    LEDGER_PAGE_SIZE,
    ORDERS_PAGE_SIZE,
    selectedProvider,
    setSelectedProvider,
    selectedChannel,
    setSelectedChannel,
    selectedCurrency,
    setUserCurrencyChoice,
    hasDualCurrency,
    redeemInput,
    setRedeemInput,
    activeOrder,
    setActiveOrder,
    planPreviewModal,
    setPlanPreviewModal,
    previewLoadingKey,
    createOrderMut,
    stripeCheckoutMut,
    stripePortalMut,
    scheduleDowngradeMut,
    cancelDowngradeMut,
    redeemMut,
    handleOpenPlanPreview,
    storageUsed,
    storageQuota,
    storagePct,
    scheduledPlanId,
    scheduledPlanName,
    hasStripeSubscription,
  };
}

export type BillingController = ReturnType<typeof useBillingController>;
