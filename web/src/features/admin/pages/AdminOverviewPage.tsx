import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import {
  Alert,
  Button,
  Spinner,
  Surface,
} from '@heroui/react';
import { ArrowsRotateRight } from '@gravity-ui/icons';
import { useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import {
  AnimatedNumber,
  MOTION_SPRING,
  REDUCED_TRANSITION,
} from '@/components/ui/MotionPrimitives';
import { commercialApi, formatCurrencyAmount } from '@/shared/api/commercial';
import { formatLocaleBytes } from '@/shared/i18n';

export function AdminOverviewPage() {
  const { t } = useTranslation(['admin', 'common']);
  const reduced = useReducedMotion();

  const overviewQuery = useQuery({
    queryKey: ['admin', 'overview'],
    queryFn: () => commercialApi.adminOverview(14),
  });

  if (overviewQuery.isLoading) {
    return (
      <div className="flex items-center justify-center py-20">
        <Spinner size="lg" />
      </div>
    );
  }

  if (overviewQuery.isError || !overviewQuery.data) {
    return (
      <Alert status="danger">
        <Alert.Indicator />
        <Alert.Content>
          <Alert.Description>
            {(overviewQuery.error as Error)?.message || t('common:errors.INTERNAL_ERROR')}
          </Alert.Description>
        </Alert.Content>
      </Alert>
    );
  }

  const data = overviewQuery.data;
  const cny30dCents =
    data.revenue_30d_cny_cents !== undefined
      ? data.revenue_30d_cny_cents
      : data.revenue_30d_cents;
  const usd30dCents = data.revenue_30d_usd_cents ?? 0;

  const chartData = (data.trend ?? []).map((day) => ({
    date: day.date.slice(5),
    revenueCNY: Number(
      (((day.revenue_cny_cents ?? day.revenue_cents) || 0) / 100).toFixed(2),
    ),
    revenueUSD: Number((((day.revenue_usd_cents ?? 0) || 0) / 100).toFixed(2)),
    credits: day.credits_used,
    users: day.new_users,
  }));

  const cards: Array<{ label: string; numeric?: number; formatted?: string }> = [
    {
      label: t('admin:overview.totalUsers'),
      numeric: data.total_users,
    },
    {
      label: t('admin:overview.activeAccounts'),
      numeric: data.active_mail_accounts,
    },
    {
      label: t('admin:overview.aiRequests7d'),
      numeric: data.ai_requests_7d,
    },
    ...(data.billing_enabled
      ? [
          {
            label: t('admin:overview.creditsCharged7d'),
            numeric: data.credits_charged_7d,
          },
          {
            label: t('admin:overview.revenue30dCny'),
            formatted: formatCurrencyAmount(cny30dCents, 'CNY'),
          },
          {
            label: t('admin:overview.revenue30dUsd'),
            formatted: formatCurrencyAmount(usd30dCents, 'USD'),
          },
        ]
      : []),
    {
      label: t('admin:overview.storageUsed'),
      formatted: formatLocaleBytes(data.total_storage_used_bytes),
    },
    {
      label: t('admin:overview.remoteSaved'),
      numeric: data.remote_attachments_count,
    },
  ];

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-3">
        <h1 className="text-xl font-semibold">{t('admin:overview.title')}</h1>
        <Button
          size="sm"
          variant="secondary"
          onPress={() => void overviewQuery.refetch()}
        >
          <ArrowsRotateRight className="size-4" />
          {t('common:refresh')}
        </Button>
      </div>

      {/* Unified KPI Telemetry Matrix */}
      <Surface
        variant="secondary"
        className="overflow-hidden rounded-2xl p-0"
      >
        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4">
          {cards.map((card, idx) => (
            <m.div
              key={card.label}
              initial={reduced ? { opacity: 0 } : { opacity: 0, y: 6 }}
              animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
              transition={
                reduced
                  ? REDUCED_TRANSITION
                  : { ...MOTION_SPRING.snappy, delay: Math.min(idx * 0.025, 0.2) }
              }
              className="border-r border-b border-border/40 p-4"
            >
              <div className="text-xs text-muted">{card.label}</div>
              <div className="mt-1.5 text-2xl font-medium tracking-tight text-foreground tabular-nums">
                {typeof card.numeric === 'number' ? (
                  <AnimatedNumber value={card.numeric} />
                ) : (
                  card.formatted
                )}
              </div>
            </m.div>
          ))}
        </div>
      </Surface>

      {/* 14-day Trend Chart */}
      <Surface
        variant="secondary"
        className="space-y-4 rounded-2xl p-5"
      >
        <h2 className="text-sm font-semibold">{t('admin:overview.trendTitle')}</h2>

        <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
          {data.billing_enabled && (
            <div className="h-64 w-full">
              <div className="mb-2 text-xs text-muted">
                {t('admin:overview.revenueSeriesDual')}
              </div>
              <ResponsiveContainer width="100%" height="90%">
                <AreaChart data={chartData}>
                  <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" strokeOpacity={0.6} />
                  <XAxis dataKey="date" tick={{ fontSize: 11, fill: 'var(--muted)' }} stroke="var(--border)" />
                  <YAxis tick={{ fontSize: 11, fill: 'var(--muted)' }} stroke="var(--border)" />
                  <Tooltip
                    contentStyle={{
                      backgroundColor: 'var(--overlay)',
                      borderColor: 'var(--border)',
                      borderRadius: '0.75rem',
                      color: 'var(--foreground)',
                      fontSize: '12px',
                    }}
                    labelStyle={{ color: 'var(--muted)' }}
                    itemStyle={{ color: 'var(--foreground)' }}
                  />
                  <Area
                    type="monotone"
                    dataKey="revenueCNY"
                    name={t('admin:overview.revenueSeries')}
                    stroke="#0ea5e9"
                    fill="#0ea5e9"
                    fillOpacity={0.18}
                  />
                  <Area
                    type="monotone"
                    dataKey="revenueUSD"
                    name={t('admin:overview.revenueSeriesUsd')}
                    stroke="#f59e0b"
                    fill="#f59e0b"
                    fillOpacity={0.18}
                  />
                </AreaChart>
              </ResponsiveContainer>
            </div>
          )}

          <div className={`h-64 w-full ${data.billing_enabled ? '' : 'lg:col-span-2'}`}>
            <div className="mb-2 text-xs text-muted">
              {data.billing_enabled
                ? `${t('admin:overview.creditsSeries')} / ${t('admin:overview.usersSeries')}`
                : t('admin:overview.usersSeries')}
            </div>
            <ResponsiveContainer width="100%" height="90%">
              <AreaChart data={chartData}>
                <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" strokeOpacity={0.6} />
                <XAxis dataKey="date" tick={{ fontSize: 11, fill: 'var(--muted)' }} stroke="var(--border)" />
                <YAxis tick={{ fontSize: 11, fill: 'var(--muted)' }} stroke="var(--border)" />
                <Tooltip
                  contentStyle={{
                    backgroundColor: 'var(--overlay)',
                    borderColor: 'var(--border)',
                    borderRadius: '0.75rem',
                    color: 'var(--foreground)',
                    fontSize: '12px',
                  }}
                  labelStyle={{ color: 'var(--muted)' }}
                  itemStyle={{ color: 'var(--foreground)' }}
                />
                {data.billing_enabled && (
                  <Area
                    type="monotone"
                    dataKey="credits"
                    name={t('admin:overview.creditsSeries')}
                    stroke="#8b5cf6"
                    fill="#8b5cf6"
                    fillOpacity={0.18}
                  />
                )}
                <Area
                  type="monotone"
                  dataKey="users"
                  name={t('admin:overview.usersSeries')}
                  stroke="#10b981"
                  fill="#10b981"
                  fillOpacity={0.2}
                />
              </AreaChart>
            </ResponsiveContainer>
          </div>
        </div>
      </Surface>
    </div>
  );
}
