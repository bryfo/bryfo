import { useTranslation } from 'react-i18next';
import { ArrowUpRightFromSquare, Receipt } from '@gravity-ui/icons';
import { Button, Chip, Surface } from '@heroui/react';
import { commercialApi, type PaymentOrder } from '@/shared/api/commercial';
import { formatLocaleDateTime, formatLocaleNumber } from '@/shared/i18n';
import {
  formatOrderMoney,
  getOrderCurrency,
  orderStatusColor,
  type BillingController,
} from './useBillingController';

export function OrdersLedgerSection({ ctrl }: { ctrl: BillingController }) {
  const { t } = useTranslation(['billing', 'common']);
  const {
    ordersQuery,
    ledgerQuery,
    ordersOffset,
    setOrdersOffset,
    ledgerOffset,
    setLedgerOffset,
    ORDERS_PAGE_SIZE,
    LEDGER_PAGE_SIZE,
  } = ctrl;

  const orders = ordersQuery.data?.orders ?? [];
  const entries = ledgerQuery.data?.entries ?? [];

  function formatOrderProduct(order: PaymentOrder): string {
    const typeLabel = t(`billing:orders.productTypes.${order.product_type}`, {
      defaultValue: order.product_type,
    });
    return `${typeLabel} (${order.product_id})`;
  }

  return (
    <div className="space-y-6">
      {/* Order History & Receipts */}
      <section className="space-y-3">
        <h2 className="flex items-center gap-2 text-base font-semibold">
          <Receipt className="size-4 text-accent" />
          {t('billing:orders.title')}
        </h2>
        <Surface
          variant="secondary"
          className="overflow-x-auto rounded-2xl border border-border/70"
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
                        <div className="text-[11px] text-muted">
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
              onPress={() => setOrdersOffset((prev) => Math.max(0, prev - ORDERS_PAGE_SIZE))}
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
          className="overflow-x-auto rounded-2xl border border-border/70"
        >
          <table className="w-full min-w-[560px] text-left text-xs">
            <thead className="border-b border-border bg-default/40 text-muted">
              <tr>
                <th className="px-4 py-2.5 font-medium">{t('billing:ledger.time')}</th>
                <th className="px-4 py-2.5 font-medium">{t('billing:ledger.reason')}</th>
                <th className="px-4 py-2.5 font-medium">{t('billing:ledger.pool')}</th>
                <th className="px-4 py-2.5 text-right font-medium">{t('billing:ledger.delta')}</th>
                <th className="px-4 py-2.5 text-right font-medium">
                  {t('billing:ledger.balanceAfter')}
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/60">
              {entries.length === 0 ? (
                <tr>
                  <td colSpan={5} className="px-4 py-8 text-center text-muted">
                    {t('common:noData')}
                  </td>
                </tr>
              ) : (
                entries.map((entry) => (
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
        {(ledgerOffset > 0 || entries.length >= LEDGER_PAGE_SIZE) && (
          <div className="flex items-center justify-end gap-2">
            <Button
              size="sm"
              variant="secondary"
              isDisabled={ledgerOffset <= 0 || ledgerQuery.isFetching}
              onPress={() => setLedgerOffset((prev) => Math.max(0, prev - LEDGER_PAGE_SIZE))}
            >
              {t('billing:pagination.prev')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              isDisabled={entries.length < LEDGER_PAGE_SIZE || ledgerQuery.isFetching}
              onPress={() => setLedgerOffset((prev) => prev + LEDGER_PAGE_SIZE)}
            >
              {t('billing:pagination.next')}
            </Button>
          </div>
        )}
      </section>
    </div>
  );
}
