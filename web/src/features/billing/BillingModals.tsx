import { useTranslation } from 'react-i18next';
import { QRCodeSVG } from 'qrcode.react';
import { ArrowUpRightFromSquare, TriangleExclamation } from '@gravity-ui/icons';
import { Alert, Button, Chip, CloseButton, Modal, Spinner } from '@heroui/react';
import { formatCurrencyAmount } from '@/shared/api/commercial';
import { formatLocaleDateTime } from '@/shared/i18n';
import {
  formatOrderMoney,
  getOrderCurrency,
  type BillingController,
  type BillingCurrency,
} from './useBillingController';

export function BillingModals({ ctrl }: { ctrl: BillingController }) {
  const { t } = useTranslation(['billing', 'common']);
  const {
    entitlements,
    paymentProviders,
    stripeEnabled,
    hasDualCurrency,
    hasStripeSubscription,
    planPreviewModal,
    setPlanPreviewModal,
    previewLoadingKey,
    setUserCurrencyChoice,
    handleOpenPlanPreview,
    createOrderMut,
    stripeCheckoutMut,
    scheduleDowngradeMut,
    activeOrder,
    setActiveOrder,
  } = ctrl;

  return (
    <>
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

            {planPreviewModal &&
              (() => {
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
    </>
  );
}
