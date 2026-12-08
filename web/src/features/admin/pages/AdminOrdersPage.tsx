import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronLeft, ChevronRight, Plus } from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Checkbox,
  Chip,
  CloseButton,
  Input,
  Label,
  ListBox,
  Modal,
  Select,
  Spinner,
  Surface,
  Switch,
  TextArea,
  TextField,
  toast,
} from '@heroui/react';
import { ApiError } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import {
  commercialApi,
  formatCurrencyAmount,
  type CreditPackage,
  type PaymentGatewayConfig,
  type PaymentOrder,
  type StripeGatewayConfig,
} from '@/shared/api/commercial';
import {
  formatLocaleDateTime,
  formatLocaleNumber,
} from '@/shared/i18n';
import { useStepUp } from '../StepUpContext';

type OrdersTab = 'orders' | 'packages' | 'gateways';
type OrderProviderFilter = 'all' | 'epay' | 'alipay' | 'wxpay' | 'stripe';

const ORDERS_PAGE_SIZE = 50;

const EMPTY_STRIPE_CONFIG: StripeGatewayConfig = {
  enabled: false,
  publishable_key: '',
  secret_key: '',
  webhook_secret: '',
  currency: 'usd',
  success_url: '',
  cancel_url: '',
  portal_return_url: '',
};

const EMPTY_GATEWAY_CONFIG: PaymentGatewayConfig = {
  epay: { enabled: false, gateway_url: '', pid: '', key: '', notify_url: '', return_url: '' },
  alipay: {
    enabled: false,
    is_prod: true,
    app_id: '',
    private_key: '',
    alipay_public_key: '',
    notify_url: '',
    return_url: '',
  },
  wxpay: {
    enabled: false,
    mch_id: '',
    app_id: '',
    serial_no: '',
    apiv3_key: '',
    private_key: '',
    notify_url: '',
  },
  stripe: EMPTY_STRIPE_CONFIG,
};

export function AdminOrdersPage() {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const [tab, setTab] = useState<OrdersTab>('orders');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [providerFilter, setProviderFilter] = useState<OrderProviderFilter>('all');
  const [searchInput, setSearchInput] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [page, setPage] = useState(0);

  const [confirmFulfillOrder, setConfirmFulfillOrder] = useState<PaymentOrder | null>(null);
  const [refundTarget, setRefundTarget] = useState<PaymentOrder | null>(null);
  const [refundReason, setRefundReason] = useState('');
  const [forceRefund, setForceRefund] = useState(false);
  const [insufficientCreditsWarn, setInsufficientCreditsWarn] = useState(false);

  // Package editor state
  const [pkgId, setPkgId] = useState('');
  const [pkgName, setPkgName] = useState('');
  const [pkgDesc, setPkgDesc] = useState('');
  const [pkgPriceCents, setPkgPriceCents] = useState('1900');
  const [pkgUsdPriceCents, setPkgUsdPriceCents] = useState('290');
  const [pkgCredits, setPkgCredits] = useState('2000');
  const [pkgBonus, setPkgBonus] = useState('200');
  const [pkgSort, setPkgSort] = useState('10');
  const [pkgActive, setPkgActive] = useState(true);

  // Gateway config state
  const [gw, setGw] = useState<PaymentGatewayConfig>(EMPTY_GATEWAY_CONFIG);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQuery(searchInput.trim());
      setPage(0);
    }, 280);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  const ordersQuery = useQuery({
    queryKey: [
      'admin',
      'orders',
      {
        status: statusFilter,
        provider: providerFilter,
        q: debouncedQuery,
        limit: ORDERS_PAGE_SIZE,
        offset: page * ORDERS_PAGE_SIZE,
      },
    ],
    queryFn: () =>
      commercialApi.adminListOrders({
        status: statusFilter,
        provider: providerFilter === 'all' ? undefined : providerFilter,
        q: debouncedQuery || undefined,
        limit: ORDERS_PAGE_SIZE,
        offset: page * ORDERS_PAGE_SIZE,
      }),
    enabled: tab === 'orders',
  });

  const packagesQuery = useQuery({
    queryKey: ['admin', 'packages'],
    queryFn: commercialApi.adminListPackages,
    enabled: tab === 'packages',
  });

  const gwQuery = useQuery({
    queryKey: ['admin', 'payment-config'],
    queryFn: commercialApi.adminGetPaymentConfig,
    enabled: tab === 'gateways',
  });

  useEffect(() => {
    const c = gwQuery.data?.config;
    if (!c) return;
    setGw({
      epay: { ...EMPTY_GATEWAY_CONFIG.epay, ...c.epay, key: '' },
      alipay: {
        ...EMPTY_GATEWAY_CONFIG.alipay,
        ...c.alipay,
        private_key: '',
        alipay_public_key: '',
      },
      wxpay: {
        ...EMPTY_GATEWAY_CONFIG.wxpay,
        ...c.wxpay,
        apiv3_key: '',
        private_key: '',
      },
      stripe: {
        ...EMPTY_STRIPE_CONFIG,
        ...c.stripe,
        currency: (c.stripe?.currency || 'usd').toLowerCase(),
        secret_key: '',
        webhook_secret: '',
      },
    });
  }, [gwQuery.data]);

  const fulfillMut = useMutation({
    mutationFn: (orderNo: string) =>
      runWithStepUp(() => commercialApi.adminFulfillOrder(orderNo, `manual:${Date.now()}`)),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:orders.fulfillSuccess'));
      void qc.invalidateQueries({ queryKey: ['admin', 'orders'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'overview'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const refundMut = useMutation({
    mutationFn: ({
      orderNo,
      reason,
      force,
    }: {
      orderNo: string;
      reason: string;
      force: boolean;
    }) => runWithStepUp(() => commercialApi.adminRefundOrder(orderNo, reason, force)),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:orders.refundSuccess'));
      setRefundTarget(null);
      setRefundReason('');
      setForceRefund(false);
      setInsufficientCreditsWarn(false);
      void qc.invalidateQueries({ queryKey: ['admin', 'orders'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'overview'] });
    },
    onError: (err: Error) => {
      if (err instanceof ApiError && err.code === 'REFUND_INSUFFICIENT_CREDITS') {
        setInsufficientCreditsWarn(true);
        return;
      }
      showErrorToast(err);
    },
  });

  const savePkgMut = useMutation({
    mutationFn: () =>
      runWithStepUp(() =>
        commercialApi.adminUpsertPackage({
          id: pkgId.trim(),
          name: pkgName.trim(),
          description: pkgDesc.trim(),
          price_cents: Number.parseInt(pkgPriceCents, 10) || 0,
          usd_price_cents: Number.parseInt(pkgUsdPriceCents, 10) || 0,
          credits_amount: Number.parseInt(pkgCredits, 10) || 0,
          bonus_credits: Number.parseInt(pkgBonus, 10) || 0,
          sort_order: Number.parseInt(pkgSort, 10) || 0,
          is_active: pkgActive,
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('common:save'));
      void qc.invalidateQueries({ queryKey: ['admin', 'packages'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const saveGwMut = useMutation({
    mutationFn: () =>
      runWithStepUp(() =>
        commercialApi.adminSavePaymentConfig({
          ...gw,
          stripe: {
            ...(gw.stripe ?? EMPTY_STRIPE_CONFIG),
            currency: (gw.stripe?.currency || 'usd').toLowerCase(),
          },
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:orders.gatewaySaved'));
      void qc.invalidateQueries({ queryKey: ['admin', 'payment-config'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  function fillPackageForm(pkg: CreditPackage) {
    setPkgId(pkg.id);
    setPkgName(pkg.name);
    setPkgDesc(pkg.description);
    setPkgPriceCents(String(pkg.price_cents));
    setPkgUsdPriceCents(String(pkg.usd_price_cents ?? 0));
    setPkgCredits(String(pkg.credits_amount));
    setPkgBonus(String(pkg.bonus_credits));
    setPkgSort(String(pkg.sort_order));
    setPkgActive(pkg.is_active);
  }

  function resetPackageForm() {
    setPkgId('');
    setPkgName('');
    setPkgDesc('');
    setPkgPriceCents('1900');
    setPkgUsdPriceCents('290');
    setPkgCredits('2000');
    setPkgBonus('200');
    setPkgSort('10');
    setPkgActive(true);
  }

  const orders = ordersQuery.data?.orders ?? [];
  const totalOrders = ordersQuery.data?.total ?? orders.length;
  const totalPages = Math.max(1, Math.ceil(totalOrders / ORDERS_PAGE_SIZE));
  const stripeState = gw.stripe ?? EMPTY_STRIPE_CONFIG;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-semibold">{t('admin:orders.title')}</h1>
        <div className="flex flex-wrap gap-1.5">
          {(['orders', 'packages', 'gateways'] as OrdersTab[]).map((k) => (
            <Button
              key={k}
              size="sm"
              variant={tab === k ? 'primary' : 'secondary'}
              onPress={() => setTab(k)}
            >
              {t(`admin:orders.${k}Tab`)}
            </Button>
          ))}
        </div>
      </div>

      {/* Tab 1: Orders */}
      {tab === 'orders' && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap gap-1.5">
              {(
                [
                  ['all', 'admin:orders.statusAll'],
                  ['pending', 'admin:orders.statusPending'],
                  ['paid', 'admin:orders.statusPaid'],
                  ['refunded', 'admin:orders.statusRefunded'],
                  ['expired', 'admin:orders.statusExpired'],
                ] as const
              ).map(([st, labelKey]) => (
                <Button
                  key={st}
                  size="sm"
                  variant={statusFilter === st ? 'primary' : 'secondary'}
                  onPress={() => {
                    setStatusFilter(st);
                    setPage(0);
                  }}
                >
                  {t(labelKey)}
                </Button>
              ))}
            </div>

            <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
              <div className="w-full sm:w-44">
                <Select
                  fullWidth
                  aria-label={t('admin:orders.providerFilterLabel')}
                  variant="primary"
                  value={providerFilter}
                  onChange={(k) => {
                    if (k != null && !Array.isArray(k)) {
                      setProviderFilter(String(k) as OrderProviderFilter);
                      setPage(0);
                    }
                  }}
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      <ListBox.Item id="all" textValue={t('admin:orders.providerAll')}>
                        <Label>{t('admin:orders.providerAll')}</Label>
                      </ListBox.Item>
                      <ListBox.Item id="epay" textValue={t('admin:orders.providerEpay')}>
                        <Label>{t('admin:orders.providerEpay')}</Label>
                      </ListBox.Item>
                      <ListBox.Item id="alipay" textValue={t('admin:orders.providerAlipay')}>
                        <Label>{t('admin:orders.providerAlipay')}</Label>
                      </ListBox.Item>
                      <ListBox.Item id="wxpay" textValue={t('admin:orders.providerWxpay')}>
                        <Label>{t('admin:orders.providerWxpay')}</Label>
                      </ListBox.Item>
                      <ListBox.Item id="stripe" textValue={t('admin:orders.providerStripe')}>
                        <Label>{t('admin:orders.providerStripe')}</Label>
                      </ListBox.Item>
                    </ListBox>
                  </Select.Popover>
                </Select>
              </div>

              <div className="w-full sm:w-64">
                <TextField
                  value={searchInput}
                  onChange={setSearchInput}
                  aria-label={t('common:search')}
                >
                  <Input
                    placeholder={t('admin:orders.searchPlaceholder')}
                    variant="primary"
                  />
                </TextField>
              </div>
            </div>
          </div>

          {ordersQuery.isLoading ? (
            <div className="flex justify-center py-14">
              <Spinner />
            </div>
          ) : (
            <>
              <Surface
                variant="secondary"
                className="overflow-x-auto rounded-2xl border border-border"
              >
                <table className="w-full min-w-[840px] text-left text-xs">
                  <thead className="border-b border-border bg-default/40 text-muted">
                    <tr>
                      <th className="px-4 py-2.5">{t('admin:orders.colOrderNo')}</th>
                      <th className="px-4 py-2.5">{t('admin:orders.colUser')}</th>
                      <th className="px-4 py-2.5">{t('admin:orders.colProduct')}</th>
                      <th className="px-4 py-2.5">{t('admin:orders.colProvider')}</th>
                      <th className="px-4 py-2.5 text-right">{t('admin:orders.colAmount')}</th>
                      <th className="px-4 py-2.5">{t('common:status')}</th>
                      <th className="px-4 py-2.5">{t('admin:orders.colDetails')}</th>
                      <th className="px-4 py-2.5 text-right">{t('common:actions')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/60">
                    {orders.length === 0 ? (
                      <tr>
                        <td colSpan={8} className="px-4 py-8 text-center text-muted">
                          {t('common:noData')}
                        </td>
                      </tr>
                    ) : (
                      orders.map((ord) => {
                        const statusLabel =
                          ord.status === 'paid'
                            ? t('admin:orders.statusPaid')
                            : ord.status === 'pending'
                              ? t('admin:orders.statusPending')
                              : ord.status === 'refunded'
                                ? t('admin:orders.statusRefunded')
                                : ord.status === 'expired'
                                  ? t('admin:orders.statusExpired')
                                  : ord.status;
                        const statusColor =
                          ord.status === 'paid'
                            ? 'success'
                            : ord.status === 'pending'
                              ? 'warning'
                              : ord.status === 'refunded'
                                ? 'danger'
                                : 'default';
                        const currencyCode = (ord.currency || 'CNY').toUpperCase();
                        return (
                          <tr key={ord.id}>
                            <td className="px-4 py-2.5">
                              <div className="font-mono text-[11px]">{ord.order_no}</div>
                              {ord.invoice_no && (
                                <div className="mt-0.5 font-mono text-[11px] text-muted">
                                  {t('admin:orders.invoiceNoLabel')}: {ord.invoice_no}
                                </div>
                              )}
                            </td>
                            <td className="px-4 py-2.5">{ord.user_email || ord.user_id}</td>
                            <td className="px-4 py-2.5">
                              {ord.product_type}:{ord.product_id}
                            </td>
                            <td className="px-4 py-2.5">
                              <div>
                                {ord.provider} / {ord.channel}
                              </div>
                              <div className="font-mono text-[11px] text-muted">{currencyCode}</div>
                            </td>
                            <td className="px-4 py-2.5 text-right font-semibold tabular-nums">
                              <div>{formatCurrencyAmount(ord.amount_cents, currencyCode)}</div>
                              {ord.proration_credit_cents != null &&
                                ord.proration_credit_cents > 0 && (
                                  <div className="mt-0.5 text-[11px] font-normal text-muted">
                                    {t('admin:orders.prorationCredit', {
                                      amount: formatCurrencyAmount(
                                        ord.proration_credit_cents,
                                        currencyCode,
                                      ),
                                    })}
                                  </div>
                                )}
                            </td>
                            <td className="px-4 py-2.5">
                              <Chip size="sm" variant="soft" color={statusColor}>
                                {statusLabel}
                              </Chip>
                            </td>
                            <td className="px-4 py-2.5 text-muted">
                              <div>{formatLocaleDateTime(ord.created_at)}</div>
                              {ord.refunded_at && (
                                <div className="mt-0.5 text-[11px] text-danger">
                                  {t('admin:orders.refundedAtLabel')}:{' '}
                                  {formatLocaleDateTime(ord.refunded_at)}
                                </div>
                              )}
                              {ord.refund_reason && (
                                <div className="mt-0.5 max-w-[220px] truncate text-[11px] text-foreground">
                                  {t('admin:orders.refundReasonDetail')}: {ord.refund_reason}
                                </div>
                              )}
                            </td>
                            <td className="px-4 py-2.5 text-right">
                              {ord.status === 'paid' && (
                                <Button
                                  size="sm"
                                  variant="danger-soft"
                                  isDisabled={refundMut.isPending}
                                  onPress={() => {
                                    setRefundTarget(ord);
                                    setRefundReason('');
                                    setForceRefund(false);
                                    setInsufficientCreditsWarn(false);
                                  }}
                                >
                                  {t('admin:orders.refundButton')}
                                </Button>
                              )}
                              {(ord.status === 'pending' || ord.status === 'expired') && (
                                <Button
                                  size="sm"
                                  variant="secondary"
                                  isDisabled={fulfillMut.isPending}
                                  onPress={() => setConfirmFulfillOrder(ord)}
                                >
                                  {t('admin:orders.manualFulfill')}
                                </Button>
                              )}
                            </td>
                          </tr>
                        );
                      })
                    )}
                  </tbody>
                </table>
              </Surface>

              <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
                <span>
                  {t('admin:orders.paginationSummary', {
                    page: page + 1,
                    totalPages,
                    total: totalOrders,
                  })}
                </span>
                <div className="flex items-center gap-1.5">
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={page <= 0 || ordersQuery.isFetching}
                    onPress={() => setPage((p) => Math.max(0, p - 1))}
                  >
                    <ChevronLeft className="size-3.5" />
                    {t('admin:users.prevPage')}
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={page + 1 >= totalPages || ordersQuery.isFetching}
                    onPress={() => setPage((p) => p + 1)}
                  >
                    {t('admin:users.nextPage')}
                    <ChevronRight className="size-3.5" />
                  </Button>
                </div>
              </div>
            </>
          )}
        </div>
      )}

      {/* Tab 2: Credit Packages */}
      {tab === 'packages' && (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
          <Surface
            variant="secondary"
            className="space-y-3 rounded-2xl border border-border p-4 lg:col-span-2"
          >
            {packagesQuery.isLoading ? (
              <div className="flex justify-center py-10">
                <Spinner />
              </div>
            ) : (
              <div className="divide-y divide-border/60 text-xs">
                {(packagesQuery.data?.packages ?? []).map((pkg) => (
                  <div key={pkg.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
                    <div>
                      <div className="font-semibold">
                        {pkg.name} <span className="font-mono text-muted">({pkg.id})</span>
                      </div>
                      <div className="text-muted">
                        CNY {formatCurrencyAmount(pkg.price_cents, 'CNY')} · USD{' '}
                        {formatCurrencyAmount(pkg.usd_price_cents ?? 0, 'USD')} ·{' '}
                        {formatLocaleNumber(pkg.credits_amount)}
                        {pkg.bonus_credits > 0
                          ? ` + ${formatLocaleNumber(pkg.bonus_credits)}`
                          : ''}{' '}
                        {t('admin:orders.creditsUnit')}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      <Chip size="sm" variant="soft" color={pkg.is_active ? 'success' : 'default'}>
                        {pkg.is_active ? t('common:enabled') : t('common:disabled')}
                      </Chip>
                      <Button size="sm" variant="secondary" onPress={() => fillPackageForm(pkg)}>
                        {t('common:edit')}
                      </Button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </Surface>

          <Surface variant="secondary" className="space-y-3 rounded-2xl border border-border p-4 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="font-semibold">{t('admin:orders.packagesTab')}</div>
              <Button size="sm" variant="secondary" onPress={resetPackageForm}>
                <Plus className="size-3.5" />
                {t('admin:orders.resetNewPkg')}
              </Button>
            </div>
            <TextField value={pkgId} onChange={setPkgId}>
              <Label className="text-xs">{t('admin:orders.pkgId')}</Label>
              <Input variant="primary" />
            </TextField>
            <TextField value={pkgName} onChange={setPkgName}>
              <Label className="text-xs">{t('admin:orders.pkgName')}</Label>
              <Input variant="primary" />
            </TextField>
            <TextField value={pkgDesc} onChange={setPkgDesc}>
              <Label className="text-xs">{t('admin:orders.pkgDesc')}</Label>
              <Input variant="primary" />
            </TextField>
            <div className="grid grid-cols-2 gap-2">
              <TextField value={pkgPriceCents} onChange={setPkgPriceCents}>
                <Label className="text-xs">
                  {t('admin:orders.pkgPriceCents')} ·{' '}
                  {formatCurrencyAmount(Number.parseInt(pkgPriceCents, 10) || 0, 'CNY')}
                </Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
              <TextField value={pkgUsdPriceCents} onChange={setPkgUsdPriceCents}>
                <Label className="text-xs">
                  {t('admin:orders.pkgUsdPriceCents')} ·{' '}
                  {formatCurrencyAmount(Number.parseInt(pkgUsdPriceCents, 10) || 0, 'USD')}
                </Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
              <TextField value={pkgCredits} onChange={setPkgCredits}>
                <Label className="text-xs">{t('admin:orders.pkgCredits')}</Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
              <TextField value={pkgBonus} onChange={setPkgBonus}>
                <Label className="text-xs">{t('admin:orders.pkgBonus')}</Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
              <TextField className="col-span-2" value={pkgSort} onChange={setPkgSort}>
                <Label className="text-xs">{t('admin:orders.pkgSort')}</Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
            </div>
            <Switch isSelected={pkgActive} onChange={setPkgActive}>
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
                <span className="text-xs">{t('common:enabled')}</span>
              </Switch.Content>
            </Switch>
            <Button
              fullWidth
              variant="primary"
              isDisabled={!pkgId.trim() || !pkgName.trim() || savePkgMut.isPending}
              onPress={() => savePkgMut.mutate()}
            >
              {savePkgMut.isPending ? t('common:saving') : t('common:save')}
            </Button>
          </Surface>
        </div>
      )}

      {/* Tab 3: Payment Gateways (Stripe + EPay + Alipay + WeChat Pay) */}
      {tab === 'gateways' && (
        <div className="space-y-4 text-xs">
          {gwQuery.isLoading ? (
            <div className="flex justify-center py-14">
              <Spinner />
            </div>
          ) : (
            <>
              {/* Stripe */}
              <Surface
                variant="secondary"
                className="space-y-3 rounded-2xl border border-border p-4"
              >
                <div className="flex items-center justify-between">
                  <div>
                    <span className="text-sm font-semibold">
                      {t('admin:orders.stripeSection')}
                    </span>
                    <p className="mt-0.5 text-muted">{t('admin:orders.stripeDesc')}</p>
                  </div>
                  <Switch
                    isSelected={stripeState.enabled}
                    onChange={(v) =>
                      setGw((s) => ({
                        ...s,
                        stripe: { ...(s.stripe ?? EMPTY_STRIPE_CONFIG), enabled: v },
                      }))
                    }
                  >
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                    </Switch.Content>
                  </Switch>
                </div>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <TextField
                    value={stripeState.publishable_key}
                    onChange={(v) =>
                      setGw((s) => ({
                        ...s,
                        stripe: { ...(s.stripe ?? EMPTY_STRIPE_CONFIG), publishable_key: v },
                      }))
                    }
                  >
                    <Label className="text-xs">{t('admin:orders.stripePublishableKey')}</Label>
                    <Input className="font-mono" placeholder="pk_live_..." variant="primary" />
                  </TextField>

                  <Select
                    fullWidth
                    variant="primary"
                    value={(stripeState.currency || 'usd').toLowerCase()}
                    onChange={(k) => {
                      if (k != null && !Array.isArray(k)) {
                        setGw((s) => ({
                          ...s,
                          stripe: {
                            ...(s.stripe ?? EMPTY_STRIPE_CONFIG),
                            currency: String(k).toLowerCase(),
                          },
                        }));
                      }
                    }}
                  >
                    <Label className="text-xs">{t('admin:orders.stripeCurrency')}</Label>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        {[
                          { id: 'usd', label: 'USD ($)' },
                          { id: 'cny', label: 'CNY (¥)' },
                          { id: 'eur', label: 'EUR (€)' },
                          { id: 'gbp', label: 'GBP (£)' },
                          { id: 'hkd', label: 'HKD (HK$)' },
                          { id: 'sgd', label: 'SGD (S$)' },
                        ].map((cur) => (
                          <ListBox.Item key={cur.id} id={cur.id} textValue={cur.label}>
                            <Label>{cur.label}</Label>
                          </ListBox.Item>
                        ))}
                      </ListBox>
                    </Select.Popover>
                  </Select>

                  <TextField
                    type="password"
                    value={stripeState.secret_key ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({
                        ...s,
                        stripe: { ...(s.stripe ?? EMPTY_STRIPE_CONFIG), secret_key: v },
                      }))
                    }
                  >
                    <Label className="text-xs">
                      {t('admin:orders.stripeSecretKey')}{' '}
                      {gwQuery.data?.config.stripe?.has_secret_key
                        ? t('admin:orders.configuredTag')
                        : ''}
                    </Label>
                    <Input
                      className="font-mono"
                      placeholder={t('admin:orders.keepExistingPlaceholder')}
                      variant="primary"
                    />
                  </TextField>

                  <TextField
                    type="password"
                    value={stripeState.webhook_secret ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({
                        ...s,
                        stripe: { ...(s.stripe ?? EMPTY_STRIPE_CONFIG), webhook_secret: v },
                      }))
                    }
                  >
                    <Label className="text-xs">
                      {t('admin:orders.stripeWebhookSecret')}{' '}
                      {gwQuery.data?.config.stripe?.has_webhook_secret
                        ? t('admin:orders.configuredTag')
                        : ''}
                    </Label>
                    <Input
                      className="font-mono"
                      placeholder={t('admin:orders.keepExistingPlaceholder')}
                      variant="primary"
                    />
                  </TextField>

                  <TextField
                    value={stripeState.success_url ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({
                        ...s,
                        stripe: { ...(s.stripe ?? EMPTY_STRIPE_CONFIG), success_url: v },
                      }))
                    }
                  >
                    <Label className="text-xs">{t('admin:orders.stripeSuccessUrl')}</Label>
                    <Input
                      className="font-mono"
                      placeholder="https://mail.example.com/billing?status=success"
                      variant="primary"
                    />
                  </TextField>

                  <TextField
                    value={stripeState.cancel_url ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({
                        ...s,
                        stripe: { ...(s.stripe ?? EMPTY_STRIPE_CONFIG), cancel_url: v },
                      }))
                    }
                  >
                    <Label className="text-xs">{t('admin:orders.stripeCancelUrl')}</Label>
                    <Input
                      className="font-mono"
                      placeholder="https://mail.example.com/billing?status=cancel"
                      variant="primary"
                    />
                  </TextField>

                  <TextField
                    className="sm:col-span-2"
                    value={stripeState.portal_return_url ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({
                        ...s,
                        stripe: { ...(s.stripe ?? EMPTY_STRIPE_CONFIG), portal_return_url: v },
                      }))
                    }
                  >
                    <Label className="text-xs">{t('admin:orders.stripePortalReturnUrl')}</Label>
                    <Input
                      className="font-mono"
                      placeholder="https://mail.example.com/billing"
                      variant="primary"
                    />
                  </TextField>
                </div>
              </Surface>

              {/* EPay */}
              <Surface variant="secondary" className="space-y-3 rounded-2xl border border-border p-4">
                <div className="flex items-center justify-between">
                  <span className="text-sm font-semibold">{t('admin:orders.epaySection')}</span>
                  <Switch
                    isSelected={gw.epay.enabled}
                    onChange={(v) => setGw((s) => ({ ...s, epay: { ...s.epay, enabled: v } }))}
                  >
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                    </Switch.Content>
                  </Switch>
                </div>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <TextField
                    value={gw.epay.gateway_url}
                    onChange={(v) => setGw((s) => ({ ...s, epay: { ...s.epay, gateway_url: v } }))}
                  >
                    <Label className="text-xs">{t('admin:orders.gatewayUrl')}</Label>
                    <Input variant="primary" placeholder="https://pay.example.com" />
                  </TextField>
                  <TextField
                    value={gw.epay.pid}
                    onChange={(v) => setGw((s) => ({ ...s, epay: { ...s.epay, pid: v } }))}
                  >
                    <Label className="text-xs">{t('admin:orders.merchantPid')}</Label>
                    <Input variant="primary" />
                  </TextField>
                  <TextField
                    type="password"
                    value={gw.epay.key ?? ''}
                    onChange={(v) => setGw((s) => ({ ...s, epay: { ...s.epay, key: v } }))}
                  >
                    <Label className="text-xs">
                      {t('admin:orders.merchantKey')}{' '}
                      {gwQuery.data?.config.epay.has_key ? t('admin:orders.configuredTag') : ''}
                    </Label>
                    <Input variant="primary" placeholder={t('admin:orders.keepExistingPlaceholder')} />
                  </TextField>
                  <TextField
                    value={gw.epay.notify_url}
                    onChange={(v) => setGw((s) => ({ ...s, epay: { ...s.epay, notify_url: v } }))}
                  >
                    <Label className="text-xs">{t('admin:orders.notifyUrl')}</Label>
                    <Input
                      variant="primary"
                      placeholder="https://mail.example.com/api/v1/payments/callback/epay"
                    />
                  </TextField>
                  <TextField
                    className="sm:col-span-2"
                    value={gw.epay.return_url}
                    onChange={(v) => setGw((s) => ({ ...s, epay: { ...s.epay, return_url: v } }))}
                  >
                    <Label className="text-xs">{t('admin:orders.returnUrl')}</Label>
                    <Input
                      className="font-mono"
                      variant="primary"
                      placeholder="https://mail.example.com/billing"
                    />
                  </TextField>
                </div>
              </Surface>

              {/* Alipay */}
              <Surface variant="secondary" className="space-y-3 rounded-2xl border border-border p-4">
                <div className="flex items-center justify-between">
                  <span className="text-sm font-semibold">{t('admin:orders.alipaySection')}</span>
                  <div className="flex items-center gap-4">
                    <Switch
                      isSelected={gw.alipay.is_prod}
                      onChange={(v) => setGw((s) => ({ ...s, alipay: { ...s.alipay, is_prod: v } }))}
                    >
                      <Switch.Content>
                        <Switch.Control>
                          <Switch.Thumb />
                        </Switch.Control>
                        <span>{t('admin:orders.prodEnv')}</span>
                      </Switch.Content>
                    </Switch>
                    <Switch
                      isSelected={gw.alipay.enabled}
                      onChange={(v) => setGw((s) => ({ ...s, alipay: { ...s.alipay, enabled: v } }))}
                    >
                      <Switch.Content>
                        <Switch.Control>
                          <Switch.Thumb />
                        </Switch.Control>
                      </Switch.Content>
                    </Switch>
                  </div>
                </div>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <TextField
                    value={gw.alipay.app_id}
                    onChange={(v) => setGw((s) => ({ ...s, alipay: { ...s.alipay, app_id: v } }))}
                  >
                    <Label className="text-xs">App ID</Label>
                    <Input variant="primary" />
                  </TextField>
                  <TextField
                    value={gw.alipay.notify_url}
                    onChange={(v) =>
                      setGw((s) => ({ ...s, alipay: { ...s.alipay, notify_url: v } }))
                    }
                  >
                    <Label className="text-xs">{t('admin:orders.notifyUrl')}</Label>
                    <Input
                      variant="primary"
                      placeholder="https://mail.example.com/api/v1/payments/callback/alipay"
                    />
                  </TextField>
                  <TextField
                    className="sm:col-span-2"
                    value={gw.alipay.return_url}
                    onChange={(v) =>
                      setGw((s) => ({ ...s, alipay: { ...s.alipay, return_url: v } }))
                    }
                  >
                    <Label className="text-xs">{t('admin:orders.returnUrl')}</Label>
                    <Input
                      className="font-mono"
                      variant="primary"
                      placeholder="https://mail.example.com/billing"
                    />
                  </TextField>
                  <TextField
                    value={gw.alipay.private_key ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({ ...s, alipay: { ...s.alipay, private_key: v } }))
                    }
                  >
                    <Label className="text-xs">
                      {t('admin:orders.appPrivateKey')}{' '}
                      {gwQuery.data?.config.alipay.has_private_key
                        ? t('admin:orders.configuredTag')
                        : ''}
                    </Label>
                    <TextArea
                      rows={3}
                      variant="primary"
                      placeholder={t('admin:orders.keepExistingPlaceholder')}
                    />
                  </TextField>
                  <TextField
                    value={gw.alipay.alipay_public_key ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({ ...s, alipay: { ...s.alipay, alipay_public_key: v } }))
                    }
                  >
                    <Label className="text-xs">
                      {t('admin:orders.alipayPublicKey')}{' '}
                      {gwQuery.data?.config.alipay.has_alipay_public_key
                        ? t('admin:orders.configuredTag')
                        : ''}
                    </Label>
                    <TextArea
                      rows={3}
                      variant="primary"
                      placeholder={t('admin:orders.keepExistingPlaceholder')}
                    />
                  </TextField>
                </div>
              </Surface>

              {/* WeChat Pay V3 */}
              <Surface variant="secondary" className="space-y-3 rounded-2xl border border-border p-4">
                <div className="flex items-center justify-between">
                  <span className="text-sm font-semibold">{t('admin:orders.wxpaySection')}</span>
                  <Switch
                    isSelected={gw.wxpay.enabled}
                    onChange={(v) => setGw((s) => ({ ...s, wxpay: { ...s.wxpay, enabled: v } }))}
                  >
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                    </Switch.Content>
                  </Switch>
                </div>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <TextField
                    value={gw.wxpay.mch_id}
                    onChange={(v) => setGw((s) => ({ ...s, wxpay: { ...s.wxpay, mch_id: v } }))}
                  >
                    <Label className="text-xs">{t('admin:orders.mchId')}</Label>
                    <Input variant="primary" />
                  </TextField>
                  <TextField
                    value={gw.wxpay.app_id}
                    onChange={(v) => setGw((s) => ({ ...s, wxpay: { ...s.wxpay, app_id: v } }))}
                  >
                    <Label className="text-xs">App ID</Label>
                    <Input variant="primary" />
                  </TextField>
                  <TextField
                    value={gw.wxpay.serial_no}
                    onChange={(v) =>
                      setGw((s) => ({ ...s, wxpay: { ...s.wxpay, serial_no: v } }))
                    }
                  >
                    <Label className="text-xs">{t('admin:orders.certSerialNo')}</Label>
                    <Input variant="primary" />
                  </TextField>
                  <TextField
                    type="password"
                    value={gw.wxpay.apiv3_key ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({ ...s, wxpay: { ...s.wxpay, apiv3_key: v } }))
                    }
                  >
                    <Label className="text-xs">
                      {t('admin:orders.apiv3Key')}{' '}
                      {gwQuery.data?.config.wxpay.has_apiv3_key
                        ? t('admin:orders.configuredTag')
                        : ''}
                    </Label>
                    <Input
                      variant="primary"
                      placeholder={t('admin:orders.keepExistingPlaceholder')}
                    />
                  </TextField>
                  <TextField
                    value={gw.wxpay.notify_url}
                    onChange={(v) =>
                      setGw((s) => ({ ...s, wxpay: { ...s.wxpay, notify_url: v } }))
                    }
                  >
                    <Label className="text-xs">{t('admin:orders.notifyUrl')}</Label>
                    <Input
                      variant="primary"
                      placeholder="https://mail.example.com/api/v1/payments/callback/wxpay"
                    />
                  </TextField>
                  <TextField
                    value={gw.wxpay.private_key ?? ''}
                    onChange={(v) =>
                      setGw((s) => ({ ...s, wxpay: { ...s.wxpay, private_key: v } }))
                    }
                  >
                    <Label className="text-xs">
                      {t('admin:orders.merchantPrivateKey')}{' '}
                      {gwQuery.data?.config.wxpay.has_private_key
                        ? t('admin:orders.configuredTag')
                        : ''}
                    </Label>
                    <TextArea
                      rows={3}
                      variant="primary"
                      placeholder={t('admin:orders.keepExistingPlaceholder')}
                    />
                  </TextField>
                </div>
              </Surface>

              <div className="flex justify-end">
                <Button
                  variant="primary"
                  isDisabled={saveGwMut.isPending}
                  onPress={() => saveGwMut.mutate()}
                >
                  {saveGwMut.isPending ? t('common:saving') : t('common:save')}
                </Button>
              </div>
            </>
          )}
        </div>
      )}

      {/* Manual Fulfill Confirmation Dialog (Pending or Late-Paid Expired) */}
      <AlertDialog.Backdrop
        isOpen={!!confirmFulfillOrder}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setConfirmFulfillOrder(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>{t('admin:orders.manualFulfill')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-2 text-xs">
              <p className="text-muted">
                {confirmFulfillOrder?.status === 'expired'
                  ? t('admin:orders.fulfillExpiredConfirm')
                  : t('admin:orders.fulfillConfirm')}
              </p>
              {confirmFulfillOrder && (
                <p className="rounded-lg border border-border bg-default/40 px-2.5 py-1.5 font-mono text-foreground">
                  {confirmFulfillOrder.order_no} (
                  {formatCurrencyAmount(
                    confirmFulfillOrder.amount_cents,
                    confirmFulfillOrder.currency,
                  )}
                  )
                </p>
              )}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                isPending={fulfillMut.isPending}
                onPress={() => {
                  if (!confirmFulfillOrder) return;
                  const target = confirmFulfillOrder.order_no;
                  setConfirmFulfillOrder(null);
                  fulfillMut.mutate(target);
                }}
              >
                {t('common:confirm')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* Refund Order Modal with Manual Merchant Refund Banner & REFUND_INSUFFICIENT_CREDITS Force Option */}
      <Modal.Backdrop
        isOpen={!!refundTarget}
        isDismissable={!refundMut.isPending}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !refundMut.isPending) {
            setRefundTarget(null);
            setForceRefund(false);
            setInsufficientCreditsWarn(false);
          }
        }}
      >
        <Modal.Container size="md">
          <Modal.Dialog aria-label={t('admin:orders.refundModalTitle')} className="space-y-4 p-5">
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-sm font-semibold">{t('admin:orders.refundModalTitle')}</h3>
              <CloseButton
                onPress={() => {
                  if (!refundMut.isPending) {
                    setRefundTarget(null);
                    setForceRefund(false);
                    setInsufficientCreditsWarn(false);
                  }
                }}
              />
            </div>

            <Alert status="warning">
              <Alert.Indicator />
              <Alert.Content className="space-y-1">
                <Alert.Title className="text-xs font-semibold">
                  {t('admin:orders.manualRefundBannerTitle')}
                </Alert.Title>
                <Alert.Description className="text-xs leading-relaxed">
                  {t('admin:orders.refundWarning')}
                </Alert.Description>
              </Alert.Content>
            </Alert>

            {insufficientCreditsWarn && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content className="space-y-2">
                  <Alert.Title className="text-xs font-semibold">
                    {t('admin:orders.insufficientCreditsTitle')}
                  </Alert.Title>
                  <Alert.Description className="text-xs leading-relaxed">
                    {t('admin:orders.insufficientCreditsDesc')}
                  </Alert.Description>
                  <Checkbox isSelected={forceRefund} onChange={setForceRefund}>
                    <Checkbox.Content>
                      <Checkbox.Control>
                        <Checkbox.Indicator />
                      </Checkbox.Control>
                      <span className="text-xs font-medium text-foreground">
                        {t('admin:orders.forceRefundCheckbox')}
                      </span>
                    </Checkbox.Content>
                  </Checkbox>
                </Alert.Content>
              </Alert>
            )}

            {refundTarget && (
              <div className="space-y-1.5 rounded-xl border border-border bg-default/40 p-3 text-xs">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted">{t('admin:orders.colOrderNo')}</span>
                  <span className="font-mono text-foreground">{refundTarget.order_no}</span>
                </div>
                {refundTarget.invoice_no && (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted">{t('admin:orders.invoiceNoLabel')}</span>
                    <span className="font-mono text-foreground">{refundTarget.invoice_no}</span>
                  </div>
                )}
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted">{t('admin:orders.orderUserLabel')}</span>
                  <span className="truncate text-foreground">
                    {refundTarget.user_email || refundTarget.user_id}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted">{t('admin:orders.orderAmountLabel')}</span>
                  <span className="font-semibold tabular-nums text-foreground">
                    {formatCurrencyAmount(refundTarget.amount_cents, refundTarget.currency)}
                  </span>
                </div>
              </div>
            )}

            <TextField value={refundReason} onChange={setRefundReason}>
              <Label className="text-xs">{t('admin:orders.refundReasonLabel')}</Label>
              <Input
                variant="primary"
                placeholder={t('admin:orders.refundReasonPlaceholder')}
              />
            </TextField>

            <div className="flex justify-end gap-2">
              <Button
                variant="secondary"
                isDisabled={refundMut.isPending}
                onPress={() => {
                  setRefundTarget(null);
                  setForceRefund(false);
                  setInsufficientCreditsWarn(false);
                }}
              >
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={refundMut.isPending}
                isDisabled={insufficientCreditsWarn && !forceRefund}
                onPress={() => {
                  if (!refundTarget) return;
                  refundMut.mutate({
                    orderNo: refundTarget.order_no,
                    reason: refundReason.trim() || 'admin_refund',
                    force: forceRefund,
                  });
                }}
              >
                {refundMut.isPending ? t('common:saving') : t('admin:orders.refundButton')}
              </Button>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}
