import { useEffect, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowsRotateRight, FloppyDisk, Sparkles, TrashBin } from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  Input,
  Label,
  ListBox,
  Select,
  Separator,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import { AISettingsPanel } from '@/features/admin/components/AISettingsPanel';
import {
  getAIUsage,
  updateAILimits,
  type AIUsageBucket,
  type AIUsageTopUser,
} from '@/lib/api/adminExtras';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { commercialApi, type AIModelPricing } from '@/shared/api/commercial';
import { formatLocaleNumber } from '@/shared/i18n';
import { useStepUp } from '../StepUpContext';

interface AdminAIPageProps {
  billingEnabled: boolean;
}

function UsageBucketTable({
  title,
  buckets,
  labelMap,
  emptyText,
}: {
  title: string;
  buckets: AIUsageBucket[];
  labelMap?: Record<string, string>;
  emptyText: string;
}) {
  const { t } = useTranslation(['admin']);
  const maxTokens = Math.max(1, ...buckets.map((b) => b.total_tokens || 0));
  return (
    <Surface variant="secondary" className="space-y-2.5 rounded-2xl border border-border p-4 text-xs">
      <div className="font-semibold text-foreground">{title}</div>
      {buckets.length === 0 ? (
        <div className="text-[11px] text-muted">{emptyText}</div>
      ) : (
        <div className="overflow-x-auto rounded-xl border border-border bg-surface">
          <table className="w-full border-collapse text-left text-[11px]">
            <thead>
              <tr className="border-b border-border bg-default/40 text-muted">
                <th className="px-3 py-2 font-medium">{t('admin:ai.usage.colDimension')}</th>
                <th className="px-3 py-2 text-right font-medium">{t('admin:ai.usage.colCalls')}</th>
                <th className="px-3 py-2 text-right font-medium">
                  {t('admin:ai.usage.colInputTokens')}
                </th>
                <th className="px-3 py-2 text-right font-medium">
                  {t('admin:ai.usage.colOutputTokens')}
                </th>
                <th className="px-3 py-2 text-right font-medium">
                  {t('admin:ai.usage.colTotalTokens')}
                </th>
                <th className="px-3 py-2 text-right font-medium">
                  {t('admin:ai.usage.colPrivacyHits')}
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/70">
              {buckets.map((b) => {
                const pct = Math.min(100, Math.round((b.total_tokens / maxTokens) * 100));
                return (
                  <tr key={b.key} className="hover:bg-default/20">
                    <td className="px-3 py-2">
                      <div className="font-medium text-foreground">{labelMap?.[b.key] ?? b.key}</div>
                      <div className="mt-1 h-1 w-28 overflow-hidden rounded-full bg-default">
                        <div className="h-full rounded-full bg-accent" style={{ width: `${pct}%` }} />
                      </div>
                    </td>
                    <td className="px-3 py-2 text-right font-mono text-foreground">
                      {formatLocaleNumber(b.calls)}
                    </td>
                    <td className="px-3 py-2 text-right font-mono text-muted">
                      {formatLocaleNumber(b.prompt_tokens)}
                    </td>
                    <td className="px-3 py-2 text-right font-mono text-muted">
                      {formatLocaleNumber(b.completion_tokens)}
                    </td>
                    <td className="px-3 py-2 text-right font-mono font-medium text-foreground">
                      {formatLocaleNumber(b.total_tokens)}
                    </td>
                    <td className="px-3 py-2 text-right font-mono text-accent">
                      {formatLocaleNumber(b.privacy_hits)}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </Surface>
  );
}

export function AdminAIPage({ billingEnabled }: AdminAIPageProps) {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();
  const [errMsg, setErrMsg] = useState<string | null>(null);

  // Model pricing state
  const [modelId, setModelId] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [minPlanId, setMinPlanId] = useState('free');
  const [inputPer1M, setInputPer1M] = useState('150');
  const [outputPer1M, setOutputPer1M] = useState('600');
  const [minCharge, setMinCharge] = useState('1');
  const [classifyFixed, setClassifyFixed] = useState('1');
  const [enabled, setEnabled] = useState(true);
  const [isDefaultChat, setIsDefaultChat] = useState(false);
  const [isDefaultClassify, setIsDefaultClassify] = useState(false);
  const [deletePricingTarget, setDeletePricingTarget] = useState<AIModelPricing | null>(null);

  // Daily AI rate limits & usage telemetry state
  const [usageDays, setUsageDays] = useState('30');
  const [chatLimit, setChatLimit] = useState('0');
  const [classifyLimit, setClassifyLimit] = useState('0');

  const pricingQuery = useQuery({
    queryKey: ['admin', 'ai-pricing'],
    queryFn: commercialApi.adminListModelPricing,
    enabled: billingEnabled,
  });

  const plansQuery = useQuery({
    queryKey: ['admin', 'plans'],
    queryFn: commercialApi.adminListPlans,
    enabled: billingEnabled,
  });

  const usageQuery = useQuery({
    queryKey: ['admin', 'ai', 'usage', Number(usageDays)],
    queryFn: () => getAIUsage(Number(usageDays) || 30),
  });

  useEffect(() => {
    const limits = usageQuery.data?.limits;
    if (!limits) return;
    setChatLimit(String(limits.daily_chat_limit ?? 0));
    setClassifyLimit(String(limits.daily_classify_limit ?? 0));
  }, [usageQuery.data?.limits]);

  const planOptions = useMemo(() => {
    const fetched = plansQuery.data?.plans ?? [];
    const options =
      fetched.length > 0
        ? fetched.map((p) => ({ id: p.id, label: `${p.name} (${p.id})` }))
        : [
            { id: 'free', label: 'Free (free)' },
            { id: 'pro', label: 'Pro (pro)' },
            { id: 'ultra', label: 'Ultra (ultra)' },
          ];
    if (minPlanId && !options.some((p) => p.id === minPlanId)) {
      options.push({ id: minPlanId, label: minPlanId });
    }
    return options;
  }, [plansQuery.data?.plans, minPlanId]);

  const savePricingMut = useMutation({
    mutationFn: () =>
      runWithStepUp(() =>
        commercialApi.adminUpsertModelPricing({
          model_id: modelId.trim(),
          display_name: displayName.trim() || modelId.trim(),
          min_plan_id: minPlanId.trim() || 'free',
          input_credits_per_1m: Number.parseInt(inputPer1M, 10) || 0,
          output_credits_per_1m: Number.parseInt(outputPer1M, 10) || 0,
          min_charge_credits: Number.parseInt(minCharge, 10) || 0,
          classify_fixed_credits: Number.parseInt(classifyFixed, 10) || 0,
          enabled,
          is_default_chat: isDefaultChat,
          is_default_classify: isDefaultClassify,
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:ai.pricingSaved'));
      void qc.invalidateQueries({ queryKey: ['admin', 'ai-pricing'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const deletePricingMut = useMutation({
    mutationFn: (id: string) =>
      runWithStepUp(() => commercialApi.adminDeleteModelPricing(id)),
    onSuccess: (res) => {
      if (!res) return;
      setDeletePricingTarget(null);
      toast.success(t('admin:ai.pricingDeleted'));
      void qc.invalidateQueries({ queryKey: ['admin', 'ai-pricing'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const saveLimitsMut = useMutation({
    mutationFn: () => {
      const parsedChat = Number.parseInt(chatLimit, 10);
      const parsedClassify = Number.parseInt(classifyLimit, 10);
      if (
        !Number.isFinite(parsedChat) ||
        parsedChat < 0 ||
        !Number.isFinite(parsedClassify) ||
        parsedClassify < 0
      ) {
        throw new Error(t('admin:ai.usage.limitsInvalid'));
      }
      return runWithStepUp(() =>
        updateAILimits({
          daily_chat_limit: parsedChat,
          daily_classify_limit: parsedClassify,
        }),
      );
    },
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:ai.usage.limitsSaved'));
      void qc.invalidateQueries({ queryKey: ['admin', 'ai', 'usage'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  function fillModel(m: AIModelPricing) {
    setModelId(m.model_id);
    setDisplayName(m.display_name);
    setMinPlanId(m.min_plan_id);
    setInputPer1M(String(m.input_credits_per_1m));
    setOutputPer1M(String(m.output_credits_per_1m));
    setMinCharge(String(m.min_charge_credits));
    setClassifyFixed(String(m.classify_fixed_credits));
    setEnabled(m.enabled);
    setIsDefaultChat(m.is_default_chat);
    setIsDefaultClassify(m.is_default_classify);
  }

  const usage = usageQuery.data;
  const errorCalls =
    usage?.summary?.error_calls ??
    usage?.summary?.totals?.error_calls ??
    usage?.totals?.error_calls ??
    0;
  const errorRate =
    usage?.summary?.error_rate ??
    usage?.summary?.totals?.error_rate ??
    usage?.totals?.error_rate ??
    0;
  const avgLatencyMs =
    usage?.summary?.avg_latency_ms ??
    usage?.summary?.totals?.avg_latency_ms ??
    usage?.totals?.avg_latency_ms ??
    0;
  const byErrorCode = usage?.summary?.by_error_code ?? usage?.by_error_code ?? {};
  const topUsers: AIUsageTopUser[] = usage?.summary?.top_users ?? usage?.top_users ?? [];

  const featureLabels: Record<string, string> = {
    chat: t('admin:ai.usage.featureChat'),
    summarize: t('admin:ai.usage.featureSummarize'),
    compose: t('admin:ai.usage.featureCompose'),
    classify: t('admin:ai.usage.featureClassify'),
    embedding: t('admin:ai.usage.featureEmbedding'),
  };

  return (
    <div className="space-y-6">
      <h1 className="text-xl font-semibold">{t('admin:ai.title')}</h1>

      {errMsg && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{errMsg}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {/* 1. Site AI Upstream & Embeddings Config */}
      <AISettingsPanel onError={setErrMsg} />

      {/* 2. Cloud Model Pricing Table */}
      {billingEnabled && (
        <div className="space-y-4">
          <h2 className="text-base font-semibold">{t('admin:ai.pricingTitle')}</h2>

          <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
            <Surface
              variant="secondary"
              className="overflow-x-auto rounded-2xl border border-border lg:col-span-2"
            >
              {pricingQuery.isLoading ? (
                <div className="flex justify-center py-10">
                  <Spinner />
                </div>
              ) : (
                <table className="w-full min-w-[620px] text-left text-xs">
                  <thead className="border-b border-border bg-default/40 text-muted">
                    <tr>
                      <th className="px-4 py-2.5">{t('admin:ai.modelId')}</th>
                      <th className="px-4 py-2.5">{t('common:status')}</th>
                      <th className="px-4 py-2.5">{t('admin:ai.minPlan')}</th>
                      <th className="px-4 py-2.5 text-right">{t('admin:ai.colInOut')}</th>
                      <th className="px-4 py-2.5 text-right">{t('admin:ai.colMinCls')}</th>
                      <th className="px-4 py-2.5 text-right">{t('common:actions')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/60">
                    {(pricingQuery.data?.models ?? []).map((m) => {
                      const isWildcard = m.model_id === '*';
                      return (
                        <tr key={m.model_id}>
                          <td className="px-4 py-2.5">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="font-semibold">{m.display_name}</span>
                              {m.is_default_chat && (
                                <Chip size="sm" variant="soft" color="accent">
                                  {t('admin:ai.defaultChat')}
                                </Chip>
                              )}
                              {m.is_default_classify && (
                                <Chip size="sm" variant="soft">
                                  {t('admin:ai.defaultClassify')}
                                </Chip>
                              )}
                            </div>
                            <div className="font-mono text-[11px] text-muted">{m.model_id}</div>
                          </td>
                          <td className="px-4 py-2.5">
                            <Chip
                              size="sm"
                              variant="soft"
                              color={m.enabled ? 'success' : 'default'}
                            >
                              {m.enabled ? t('common:enabled') : t('common:disabled')}
                            </Chip>
                          </td>
                          <td className="px-4 py-2.5">
                            <Chip size="sm" variant="soft">
                              {m.min_plan_id}
                            </Chip>
                          </td>
                          <td className="px-4 py-2.5 text-right tabular-nums">
                            {formatLocaleNumber(m.input_credits_per_1m)} /{' '}
                            {formatLocaleNumber(m.output_credits_per_1m)}
                          </td>
                          <td className="px-4 py-2.5 text-right tabular-nums">
                            {m.min_charge_credits} / {m.classify_fixed_credits}
                          </td>
                          <td className="px-4 py-2.5 text-right">
                            <div className="flex justify-end gap-1.5">
                              <Button size="sm" variant="secondary" onPress={() => fillModel(m)}>
                                {t('common:edit')}
                              </Button>
                              {!isWildcard && (
                                <Button
                                  size="sm"
                                  variant="danger-soft"
                                  isDisabled={deletePricingMut.isPending}
                                  onPress={() => setDeletePricingTarget(m)}
                                >
                                  <TrashBin className="size-3.5" />
                                  {t('common:delete')}
                                </Button>
                              )}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              )}
            </Surface>

            <Surface
              variant="secondary"
              className="space-y-3 rounded-2xl border border-border p-4 text-xs"
            >
              <div className="font-semibold">{t('admin:ai.addModel')}</div>
              <TextField value={modelId} onChange={setModelId}>
                <Label className="text-xs">{t('admin:ai.modelId')}</Label>
                <Input variant="primary" placeholder="gpt-4o-mini or *" />
              </TextField>
              <TextField value={displayName} onChange={setDisplayName}>
                <Label className="text-xs">{t('admin:ai.displayName')}</Label>
                <Input variant="primary" />
              </TextField>
              <Select
                fullWidth
                variant="primary"
                value={minPlanId || 'free'}
                onChange={(k) => {
                  if (k != null && !Array.isArray(k)) {
                    setMinPlanId(String(k));
                  }
                }}
              >
                <Label className="text-xs">{t('admin:ai.minPlan')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {planOptions.map((opt) => (
                      <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                        <Label>{opt.label}</Label>
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
              <div className="grid grid-cols-2 gap-2">
                <TextField value={inputPer1M} onChange={setInputPer1M}>
                  <Label className="text-xs">{t('admin:ai.inputPer1M')}</Label>
                  <Input variant="primary" />
                </TextField>
                <TextField value={outputPer1M} onChange={setOutputPer1M}>
                  <Label className="text-xs">{t('admin:ai.outputPer1M')}</Label>
                  <Input variant="primary" />
                </TextField>
                <TextField value={minCharge} onChange={setMinCharge}>
                  <Label className="text-xs">{t('admin:ai.minCharge')}</Label>
                  <Input variant="primary" />
                </TextField>
                <TextField value={classifyFixed} onChange={setClassifyFixed}>
                  <Label className="text-xs">{t('admin:ai.classifyFixed')}</Label>
                  <Input variant="primary" />
                </TextField>
              </div>
              <div className="flex flex-wrap gap-3 pt-1">
                <Switch isSelected={enabled} onChange={setEnabled}>
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                    <span>{t('common:enabled')}</span>
                  </Switch.Content>
                </Switch>
                <Switch isSelected={isDefaultChat} onChange={setIsDefaultChat}>
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                    <span>{t('admin:ai.defaultChat')}</span>
                  </Switch.Content>
                </Switch>
                <Switch isSelected={isDefaultClassify} onChange={setIsDefaultClassify}>
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                    <span>{t('admin:ai.defaultClassify')}</span>
                  </Switch.Content>
                </Switch>
              </div>
              <Button
                fullWidth
                variant="primary"
                isDisabled={!modelId.trim() || savePricingMut.isPending}
                onPress={() => savePricingMut.mutate()}
              >
                {savePricingMut.isPending ? t('common:saving') : t('common:save')}
              </Button>
            </Surface>
          </div>
        </div>
      )}

      <Separator />

      {/* 3. Daily AI Rate Limits & Token / Latency / Error / Top Users Telemetry */}
      <div className="space-y-4 text-xs">
        <h2 className="text-base font-semibold">{t('admin:ai.usage.sectionTitle')}</h2>

        <Surface variant="secondary" className="space-y-3 rounded-2xl border border-border p-4">
          <div className="flex items-center gap-2">
            <Sparkles className="size-4 text-accent" />
            <div>
              <div className="font-semibold text-foreground">{t('admin:ai.usage.limitsTitle')}</div>
              <p className="mt-0.5 text-muted">{t('admin:ai.usage.limitsDesc')}</p>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <TextField value={chatLimit} onChange={setChatLimit}>
              <Label className="text-xs">{t('admin:ai.usage.chatLimitLabel')}</Label>
              <Input
                className="font-mono"
                placeholder={t('admin:ai.usage.zeroPlaceholder')}
                variant="primary"
              />
            </TextField>

            <TextField value={classifyLimit} onChange={setClassifyLimit}>
              <Label className="text-xs">{t('admin:ai.usage.classifyLimitLabel')}</Label>
              <Input
                className="font-mono"
                placeholder={t('admin:ai.usage.zeroPlaceholder')}
                variant="primary"
              />
            </TextField>
          </div>

          <div className="flex justify-end">
            <Button
              size="sm"
              variant="primary"
              isPending={saveLimitsMut.isPending}
              onPress={() => saveLimitsMut.mutate()}
            >
              <FloppyDisk className="size-3.5" />
              {saveLimitsMut.isPending
                ? t('common:saving')
                : t('admin:ai.usage.saveLimitsButton')}
            </Button>
          </div>
        </Surface>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-sm font-semibold text-foreground">
            {t('admin:ai.usage.statsTitle')}
          </div>
          <div className="flex items-center gap-2">
            <Select
              className="w-36"
              aria-label={t('admin:ai.usage.rangeAria')}
              variant="primary"
              value={usageDays}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) setUsageDays(String(k));
              }}
            >
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="7" textValue={t('admin:ai.usage.range7')}>
                    <Label>{t('admin:ai.usage.range7')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="30" textValue={t('admin:ai.usage.range30')}>
                    <Label>{t('admin:ai.usage.range30')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="90" textValue={t('admin:ai.usage.range90')}>
                    <Label>{t('admin:ai.usage.range90')}</Label>
                  </ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>
            <Button
              size="sm"
              variant="secondary"
              isPending={usageQuery.isFetching}
              onPress={() => void usageQuery.refetch()}
            >
              <ArrowsRotateRight className="size-3.5" />
              {t('common:refresh')}
            </Button>
          </div>
        </div>

        {usageQuery.isLoading ? (
          <div className="flex justify-center py-10">
            <Spinner size="sm" />
          </div>
        ) : usage ? (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
              <Surface variant="secondary" className="rounded-2xl border border-border p-3.5">
                <div className="text-[11px] text-muted">
                  {t('admin:ai.usage.totalCalls', { days: usage.days })}
                </div>
                <div className="mt-1 font-mono text-lg font-semibold text-foreground tabular-nums">
                  {formatLocaleNumber(usage.totals.calls)}
                </div>
              </Surface>

              <Surface variant="secondary" className="rounded-2xl border border-border p-3.5">
                <div className="text-[11px] text-muted">{t('admin:ai.usage.totalTokens')}</div>
                <div className="mt-1 font-mono text-lg font-semibold text-foreground tabular-nums">
                  {formatLocaleNumber(usage.totals.total_tokens)}
                </div>
                <div className="mt-0.5 font-mono text-[10px] text-muted">
                  {formatLocaleNumber(usage.totals.prompt_tokens)} +{' '}
                  {formatLocaleNumber(usage.totals.completion_tokens)}
                </div>
              </Surface>

              <Surface variant="secondary" className="rounded-2xl border border-border p-3.5">
                <div className="text-[11px] text-muted">{t('admin:ai.usage.errorRate')}</div>
                <div
                  className={`mt-1 font-mono text-lg font-semibold tabular-nums ${
                    errorCalls > 0 ? 'text-danger' : 'text-success'
                  }`}
                >
                  {(errorRate * 100).toFixed(1)}%
                </div>
                <div className="mt-0.5 font-mono text-[10px] text-muted">
                  {t('admin:ai.usage.errorCallsCount', { count: errorCalls })}
                </div>
              </Surface>

              <Surface variant="secondary" className="rounded-2xl border border-border p-3.5">
                <div className="text-[11px] text-muted">{t('admin:ai.usage.avgLatency')}</div>
                <div className="mt-1 font-mono text-lg font-semibold text-foreground tabular-nums">
                  {Math.round(avgLatencyMs)} ms
                </div>
              </Surface>

              <Surface variant="secondary" className="rounded-2xl border border-border p-3.5">
                <div className="text-[11px] text-muted">{t('admin:ai.usage.privacyHits')}</div>
                <div className="mt-1 font-mono text-lg font-semibold text-accent tabular-nums">
                  {formatLocaleNumber(usage.totals.privacy_hits)}
                </div>
              </Surface>
            </div>

            {Object.keys(byErrorCode).length > 0 && (
              <Surface variant="secondary" className="space-y-2 rounded-2xl border border-border p-4">
                <div className="font-semibold text-foreground">
                  {t('admin:ai.usage.errorCodesTitle')}
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {Object.entries(byErrorCode).map(([code, cnt]) => (
                    <Chip key={code} size="sm" variant="soft" color="danger">
                      {code}: {formatLocaleNumber(cnt)}
                    </Chip>
                  ))}
                </div>
              </Surface>
            )}

            {/* Top Consuming Users Leaderboard */}
            <Surface variant="secondary" className="space-y-2.5 rounded-2xl border border-border p-4">
              <div className="font-semibold text-foreground">{t('admin:ai.usage.topUsersTitle')}</div>
              {topUsers.length === 0 ? (
                <div className="text-[11px] text-muted">{t('admin:ai.usage.emptyTopUsers')}</div>
              ) : (
                <div className="overflow-x-auto rounded-xl border border-border bg-surface">
                  <table className="w-full min-w-[620px] text-left text-[11px]">
                    <thead className="border-b border-border bg-default/40 text-muted">
                      <tr>
                        <th className="px-3 py-2">{t('admin:users.colUser')}</th>
                        <th className="px-3 py-2 text-right">{t('admin:ai.usage.colCalls')}</th>
                        <th className="px-3 py-2 text-right">{t('admin:ai.usage.errorRate')}</th>
                        <th className="px-3 py-2 text-right">{t('admin:ai.usage.avgLatency')}</th>
                        <th className="px-3 py-2 text-right">
                          {t('admin:ai.usage.colTotalTokens')}
                        </th>
                        <th className="px-3 py-2 text-right">
                          {t('admin:ai.usage.colPrivacyHits')}
                        </th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border/60">
                      {topUsers.map((u) => (
                        <tr key={u.user_id}>
                          <td className="px-3 py-2">
                            <div className="font-medium text-foreground">
                              {u.display_name || u.user_email}
                            </div>
                            <div className="font-mono text-[10px] text-muted">{u.user_email}</div>
                          </td>
                          <td className="px-3 py-2 text-right font-mono tabular-nums">
                            {formatLocaleNumber(u.calls)}
                          </td>
                          <td className="px-3 py-2 text-right font-mono tabular-nums">
                            {((u.error_rate ?? 0) * 100).toFixed(1)}%
                          </td>
                          <td className="px-3 py-2 text-right font-mono tabular-nums">
                            {Math.round(u.avg_latency_ms ?? 0)} ms
                          </td>
                          <td className="px-3 py-2 text-right font-mono font-semibold tabular-nums">
                            {formatLocaleNumber(u.total_tokens)}
                          </td>
                          <td className="px-3 py-2 text-right font-mono text-accent tabular-nums">
                            {formatLocaleNumber(u.privacy_hits)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Surface>

            <UsageBucketTable
              title={t('admin:ai.usage.byFeatureTitle')}
              buckets={usage.by_feature ?? []}
              labelMap={featureLabels}
              emptyText={t('common:noData')}
            />
            <UsageBucketTable
              title={t('admin:ai.usage.byModelTitle')}
              buckets={usage.by_model ?? []}
              emptyText={t('common:noData')}
            />
            <UsageBucketTable
              title={t('admin:ai.usage.byDayTitle')}
              buckets={usage.by_day ?? []}
              emptyText={t('common:noData')}
            />
          </div>
        ) : null}
      </div>

      {/* Delete Model Pricing Confirmation Dialog */}
      <AlertDialog.Backdrop
        isOpen={!!deletePricingTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setDeletePricingTarget(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('admin:ai.deletePricingTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-2 text-xs">
              <p className="text-muted">
                {t('admin:ai.deletePricingConfirm', {
                  modelId: deletePricingTarget?.model_id ?? '',
                })}
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deletePricingMut.isPending}
                onPress={() => {
                  if (!deletePricingTarget) return;
                  deletePricingMut.mutate(deletePricingTarget.model_id);
                }}
              >
                {t('common:delete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}
