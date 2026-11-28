import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronLeft, ChevronRight, Persons, Plus } from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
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
  TextField,
  toast,
} from '@heroui/react';
import { showErrorToast } from '@/lib/api/errorFeedback';
import {
  commercialApi,
  formatCurrencyAmount,
  type Plan,
  type RedeemCodeRecord,
  type RedeemCodeUsageRecord,
} from '@/shared/api/commercial';
import {
  formatLocaleBytes,
  formatLocaleDateTime,
  formatLocaleNumber,
} from '@/shared/i18n';
import { useStepUp } from '../StepUpContext';

type PlansTab = 'plans' | 'redeem';
type RedeemStatusFilter = 'all' | 'active' | 'exhausted' | 'expired' | 'revoked';
type RedeemRewardFilter = 'all' | 'credits' | 'plan_days';

const REDEEM_PAGE_SIZE = 50;

function escapeCsvCell(raw: string | undefined | null): string {
  const val = String(raw ?? '');
  const formulaSafe = /^[=+\-@\t\r]/.test(val) ? `'${val}` : val;
  return `"${formulaSafe.replace(/"/g, '""')}"`;
}

export function AdminPlansPage() {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const [tab, setTab] = useState<PlansTab>('plans');

  // Plan editor (Route B defaults; preserves original sort_order & protects 'free' plan)
  const [editId, setEditId] = useState('pro');
  const [editName, setEditName] = useState('Pro');
  const [editDesc, setEditDesc] = useState('');
  const [editMonthlyCents, setEditMonthlyCents] = useState('500');
  const [editYearlyCents, setEditYearlyCents] = useState('4800');
  const [editMonthlyUsdCents, setEditMonthlyUsdCents] = useState('200');
  const [editYearlyUsdCents, setEditYearlyUsdCents] = useState('1500');
  const [editMaxAccounts, setEditMaxAccounts] = useState('15');
  const [editQuotaMB, setEditQuotaMB] = useState('10240');
  const [editBonusCredits, setEditBonusCredits] = useState('600');
  const [editFreeClassify, setEditFreeClassify] = useState('2000');
  const [editBackfillLimit, setEditBackfillLimit] = useState('2000');
  const [editMaxRecipients, setEditMaxRecipients] = useState('50');
  const [editDailySendLimit, setEditDailySendLimit] = useState('300');
  const [editSortOrder, setEditSortOrder] = useState('10');
  const [editAllowBYOK, setEditAllowBYOK] = useState(true);
  const [editAllowMCP, setEditAllowMCP] = useState(true);
  const [editAllowPrivacy, setEditAllowPrivacy] = useState(true);
  const [editActive, setEditActive] = useState(true);
  const [hydratedInitialPlan, setHydratedInitialPlan] = useState(false);
  const [confirmSaveImpactOpen, setConfirmSaveImpactOpen] = useState(false);

  // Redeem batch generator
  const [count, setCount] = useState('10');
  const [batchLabel, setBatchLabel] = useState('');
  const [rewardType, setRewardType] = useState<'credits' | 'plan_days'>('credits');
  const [creditsAmount, setCreditsAmount] = useState('1000');
  const [planId, setPlanId] = useState('pro');
  const [planDays, setPlanDays] = useState('30');
  const [maxUses, setMaxUses] = useState('1');
  const [expiresHours, setExpiresHours] = useState('720');
  const [generatedCodes, setGeneratedCodes] = useState<
    Array<{ id: string; code: string; code_hint: string; batch_label?: string }>
  >([]);

  // Redeem list search / batch / status / reward_type filter / pagination / usages modal
  const [redeemSearchInput, setRedeemSearchInput] = useState('');
  const [batchFilterInput, setBatchFilterInput] = useState('');
  const [debouncedRedeemQ, setDebouncedRedeemQ] = useState('');
  const [debouncedBatchFilter, setDebouncedBatchFilter] = useState('');
  const [redeemStatusFilter, setRedeemStatusFilter] = useState<RedeemStatusFilter>('all');
  const [redeemRewardFilter, setRedeemRewardFilter] = useState<RedeemRewardFilter>('all');
  const [redeemPage, setRedeemPage] = useState(0);
  const [usageTarget, setUsageTarget] = useState<RedeemCodeRecord | null>(null);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedRedeemQ(redeemSearchInput.trim());
      setDebouncedBatchFilter(batchFilterInput.trim());
      setRedeemPage(0);
    }, 280);
    return () => window.clearTimeout(timer);
  }, [redeemSearchInput, batchFilterInput]);

  const normalizedEditId = editId.trim();
  const isFreePlan = normalizedEditId.toLowerCase() === 'free';

  const plansQuery = useQuery({
    queryKey: ['admin', 'plans'],
    queryFn: commercialApi.adminListPlans,
  });

  useEffect(() => {
    if (hydratedInitialPlan) return;
    const initial = (plansQuery.data?.plans ?? []).find((p) => p.id === 'pro');
    if (!initial) return;
    setHydratedInitialPlan(true);
    setEditId(initial.id);
    setEditName(initial.name);
    setEditDesc(initial.description || '');
    setEditMonthlyCents(String(initial.monthly_price_cents));
    setEditYearlyCents(String(initial.yearly_price_cents));
    setEditMonthlyUsdCents(String(initial.monthly_usd_cents ?? 0));
    setEditYearlyUsdCents(String(initial.yearly_usd_cents ?? 0));
    setEditMaxAccounts(String(initial.max_mail_accounts));
    setEditQuotaMB(String(Math.round(initial.storage_quota_bytes / (1024 * 1024))));
    setEditBonusCredits(String(initial.monthly_bonus_credits));
    setEditFreeClassify(String(initial.monthly_free_classifications));
    setEditBackfillLimit(String(initial.history_backfill_limit));
    setEditMaxRecipients(String(initial.max_recipients_per_email ?? 50));
    setEditDailySendLimit(String(initial.daily_send_limit ?? 300));
    setEditSortOrder(String(initial.sort_order));
    setEditAllowBYOK(initial.allow_byok);
    setEditAllowMCP(initial.allow_mcp);
    setEditAllowPrivacy(initial.allow_personal_privacy);
    setEditActive(initial.is_active);
  }, [hydratedInitialPlan, plansQuery.data]);

  const matchedExistingPlan = (plansQuery.data?.plans ?? []).find(
    (p) => p.id === normalizedEditId,
  );
  const activeSubscribersCount = matchedExistingPlan?.active_subscribers ?? 0;

  const redeemQuery = useQuery({
    queryKey: [
      'admin',
      'redeem-codes',
      {
        q: debouncedRedeemQ,
        batch_label: debouncedBatchFilter,
        status: redeemStatusFilter,
        reward_type: redeemRewardFilter,
        limit: REDEEM_PAGE_SIZE,
        offset: redeemPage * REDEEM_PAGE_SIZE,
      },
    ],
    queryFn: () =>
      commercialApi.adminListRedeemCodes({
        q: debouncedRedeemQ || undefined,
        batch_label: debouncedBatchFilter || undefined,
        status: redeemStatusFilter === 'all' ? undefined : redeemStatusFilter,
        reward_type: redeemRewardFilter === 'all' ? undefined : redeemRewardFilter,
        limit: REDEEM_PAGE_SIZE,
        offset: redeemPage * REDEEM_PAGE_SIZE,
      }),
    enabled: tab === 'redeem',
  });

  const usagesQuery = useQuery({
    queryKey: ['admin', 'redeem-usages', usageTarget?.id],
    queryFn: () => commercialApi.adminListRedeemCodeUsages(usageTarget!.id),
    enabled: !!usageTarget,
  });

  const savePlanMut = useMutation({
    mutationFn: () => {
      const existingPlan = (plansQuery.data?.plans ?? []).find((p) => p.id === normalizedEditId);
      const parsedSort = Number.parseInt(editSortOrder, 10);
      const sortOrder = Number.isFinite(parsedSort)
        ? parsedSort
        : (existingPlan?.sort_order ?? 0);
      return runWithStepUp(() =>
        commercialApi.adminUpsertPlan({
          id: normalizedEditId,
          name: editName.trim(),
          description: editDesc.trim(),
          monthly_price_cents: Number.parseInt(editMonthlyCents, 10) || 0,
          yearly_price_cents: Number.parseInt(editYearlyCents, 10) || 0,
          monthly_usd_cents: Number.parseInt(editMonthlyUsdCents, 10) || 0,
          yearly_usd_cents: Number.parseInt(editYearlyUsdCents, 10) || 0,
          max_mail_accounts: Number.parseInt(editMaxAccounts, 10) || 1,
          storage_quota_bytes: (Number.parseInt(editQuotaMB, 10) || 0) * 1024 * 1024,
          monthly_bonus_credits: Number.parseInt(editBonusCredits, 10) || 0,
          monthly_free_classifications: Number.parseInt(editFreeClassify, 10) || 0,
          history_backfill_limit: Number.parseInt(editBackfillLimit, 10) || 0,
          max_recipients_per_email: Number.parseInt(editMaxRecipients, 10) || 0,
          daily_send_limit: Number.parseInt(editDailySendLimit, 10) || 0,
          sort_order: sortOrder,
          allow_byok: editAllowBYOK,
          allow_mcp: editAllowMCP,
          allow_personal_privacy: editAllowPrivacy,
          is_active: normalizedEditId.toLowerCase() === 'free' ? true : editActive,
        }),
      );
    },
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('common:save'));
      void qc.invalidateQueries({ queryKey: ['admin', 'plans'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const genMut = useMutation({
    mutationFn: () =>
      runWithStepUp(() =>
        commercialApi.adminGenerateRedeemCodes({
          count: Math.min(200, Math.max(1, Number.parseInt(count, 10) || 1)),
          batch_label: batchLabel.trim() || undefined,
          reward_type: rewardType,
          credits_amount: rewardType === 'credits' ? Number.parseInt(creditsAmount, 10) || 0 : 0,
          plan_id: rewardType === 'plan_days' ? planId : '',
          plan_days: rewardType === 'plan_days' ? Number.parseInt(planDays, 10) || 0 : 0,
          max_uses: Number.parseInt(maxUses, 10) || 1,
          expires_in_hours: Number.parseInt(expiresHours, 10) || 0,
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      setGeneratedCodes(res.codes);
      void qc.invalidateQueries({ queryKey: ['admin', 'redeem-codes'] });
      toast.success(t('admin:plans.generatedToast', { count: res.codes.length }));
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const revokeMut = useMutation({
    mutationFn: (id: string) => runWithStepUp(() => commercialApi.adminRevokeRedeemCode(id)),
    onSuccess: (res) => {
      if (!res) return;
      void qc.invalidateQueries({ queryKey: ['admin', 'redeem-codes'] });
      toast.success(t('admin:plans.revoke'));
    },
    onError: (err: Error) => showErrorToast(err),
  });

  function loadPlan(p: Plan) {
    setEditId(p.id);
    setEditName(p.name);
    setEditDesc(p.description);
    setEditMonthlyCents(String(p.monthly_price_cents));
    setEditYearlyCents(String(p.yearly_price_cents));
    setEditMonthlyUsdCents(String(p.monthly_usd_cents ?? 0));
    setEditYearlyUsdCents(String(p.yearly_usd_cents ?? 0));
    setEditMaxAccounts(String(p.max_mail_accounts));
    setEditQuotaMB(String(Math.round(p.storage_quota_bytes / (1024 * 1024))));
    setEditBonusCredits(String(p.monthly_bonus_credits));
    setEditFreeClassify(String(p.monthly_free_classifications));
    setEditBackfillLimit(String(p.history_backfill_limit));
    setEditMaxRecipients(String(p.max_recipients_per_email ?? 50));
    setEditDailySendLimit(String(p.daily_send_limit ?? 300));
    setEditSortOrder(String(p.sort_order ?? 0));
    setEditAllowBYOK(p.allow_byok);
    setEditAllowMCP(p.allow_mcp);
    setEditAllowPrivacy(p.allow_personal_privacy);
    setEditActive(p.id.toLowerCase() === 'free' ? true : p.is_active);
  }

  function resetPlanForm() {
    setEditId('');
    setEditName('');
    setEditDesc('');
    setEditMonthlyCents('0');
    setEditYearlyCents('0');
    setEditMonthlyUsdCents('0');
    setEditYearlyUsdCents('0');
    setEditMaxAccounts('5');
    setEditQuotaMB('1024');
    setEditBonusCredits('1000');
    setEditFreeClassify('500');
    setEditBackfillLimit('1000');
    setEditMaxRecipients('50');
    setEditDailySendLimit('200');
    setEditSortOrder('20');
    setEditAllowBYOK(false);
    setEditAllowMCP(false);
    setEditAllowPrivacy(false);
    setEditActive(true);
  }

  function handleSavePlanPress() {
    if (!normalizedEditId || !editName.trim()) return;
    if (activeSubscribersCount > 0) {
      setConfirmSaveImpactOpen(true);
      return;
    }
    savePlanMut.mutate();
  }

  function exportCSV() {
    if (generatedCodes.length === 0) return;
    const header = ['id', 'code', 'hint', 'batch_label'].map(escapeCsvCell).join(',');
    const rows = generatedCodes.map((c) =>
      [c.id, c.code, c.code_hint, c.batch_label ?? batchLabel.trim()]
        .map(escapeCsvCell)
        .join(','),
    );
    const csv = [header, ...rows].join('\n');
    const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `bryfo-redeem-codes-${Date.now()}.csv`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  const codes = redeemQuery.data?.codes ?? [];
  const totalCodes = redeemQuery.data?.total ?? codes.length;
  const totalPages = Math.max(1, Math.ceil(totalCodes / REDEEM_PAGE_SIZE));

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-semibold">{t('admin:plans.title')}</h1>
        <div className="flex gap-1.5">
          <Button
            size="sm"
            variant={tab === 'plans' ? 'primary' : 'secondary'}
            onPress={() => setTab('plans')}
          >
            {t('admin:plans.plansTab')}
          </Button>
          <Button
            size="sm"
            variant={tab === 'redeem' ? 'primary' : 'secondary'}
            onPress={() => setTab('redeem')}
          >
            {t('admin:plans.redeemTab')}
          </Button>
        </div>
      </div>

      {/* Tab 1: Plans */}
      {tab === 'plans' && (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
          <div className="space-y-3 lg:col-span-2">
            {plansQuery.isLoading ? (
              <div className="flex justify-center py-12">
                <Spinner />
              </div>
            ) : (
              (plansQuery.data?.plans ?? []).map((p) => {
                const subCount = p.active_subscribers ?? 0;
                return (
                  <Surface
                    key={p.id}
                    variant="secondary"
                    className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-border p-4 text-xs"
                  >
                    <div className="space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-semibold">{p.name}</span>
                        <Chip size="sm" variant="soft">
                          {p.id}
                        </Chip>
                        <Chip size="sm" variant="soft">
                          #{p.sort_order}
                        </Chip>
                        <Chip size="sm" variant="soft" color={p.is_active ? 'success' : 'default'}>
                          {p.is_active ? t('common:active') : t('common:disabled')}
                        </Chip>
                        <Chip
                          size="sm"
                          variant="soft"
                          color={subCount > 0 ? 'accent' : 'default'}
                        >
                          <Persons className="mr-1 size-3" />
                          {t('admin:plans.activeSubscribersBadge', { count: subCount })}
                        </Chip>
                      </div>
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-muted">
                        <span className="font-medium text-foreground">
                          CNY {formatCurrencyAmount(p.monthly_price_cents, 'CNY')}
                          {t('admin:plans.perMonth')} ·{' '}
                          {formatCurrencyAmount(p.yearly_price_cents, 'CNY')}
                          {t('admin:plans.perYear')}
                        </span>
                        <span>|</span>
                        <span className="font-medium text-foreground">
                          USD {formatCurrencyAmount(p.monthly_usd_cents ?? 0, 'USD')}
                          {t('admin:plans.perMonth')} ·{' '}
                          {formatCurrencyAmount(p.yearly_usd_cents ?? 0, 'USD')}
                          {t('admin:plans.perYear')}
                        </span>
                      </div>
                      <div className="text-muted">
                        {t('admin:plans.accountsShort')}: {p.max_mail_accounts} ·{' '}
                        {t('admin:plans.quotaShort')}: {formatLocaleBytes(p.storage_quota_bytes)} ·{' '}
                        {t('admin:plans.bonusShort')}: {formatLocaleNumber(p.monthly_bonus_credits)}
                      </div>
                    </div>
                    <Button size="sm" variant="secondary" onPress={() => loadPlan(p)}>
                      {t('common:edit')}
                    </Button>
                  </Surface>
                );
              })
            )}
          </div>

          <Surface variant="secondary" className="space-y-3 rounded-2xl border border-border p-4 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="font-semibold">{t('admin:plans.plansTab')}</div>
              <Button size="sm" variant="secondary" onPress={resetPlanForm}>
                <Plus className="size-3.5" />
                {t('admin:plans.resetNewPlan')}
              </Button>
            </div>

            {activeSubscribersCount > 0 && (
              <Alert status="warning">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs leading-relaxed">
                    {t('admin:plans.activeSubscribersImpactNotice', {
                      count: activeSubscribersCount,
                    })}
                  </Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            <div className="grid grid-cols-2 gap-2">
              <TextField value={editId} onChange={setEditId}>
                <Label className="text-xs">{t('admin:plans.editId')}</Label>
                <Input variant="primary" />
              </TextField>
              <TextField value={editName} onChange={setEditName}>
                <Label className="text-xs">{t('admin:plans.editName')}</Label>
                <Input variant="primary" />
              </TextField>
            </div>
            <TextField value={editDesc} onChange={setEditDesc}>
              <Label className="text-xs">{t('admin:plans.editDesc')}</Label>
              <Input variant="primary" />
            </TextField>
            <div className="grid grid-cols-2 gap-2">
              <TextField value={editMonthlyCents} onChange={setEditMonthlyCents}>
                <Label className="text-xs">
                  {t('admin:plans.monthlyCents')} ·{' '}
                  {formatCurrencyAmount(Number.parseInt(editMonthlyCents, 10) || 0, 'CNY')}
                </Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
              <TextField value={editYearlyCents} onChange={setEditYearlyCents}>
                <Label className="text-xs">
                  {t('admin:plans.yearlyCents')} ·{' '}
                  {formatCurrencyAmount(Number.parseInt(editYearlyCents, 10) || 0, 'CNY')}
                </Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
              <TextField value={editMonthlyUsdCents} onChange={setEditMonthlyUsdCents}>
                <Label className="text-xs">
                  {t('admin:plans.monthlyUsdCents')} ·{' '}
                  {formatCurrencyAmount(Number.parseInt(editMonthlyUsdCents, 10) || 0, 'USD')}
                </Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
              <TextField value={editYearlyUsdCents} onChange={setEditYearlyUsdCents}>
                <Label className="text-xs">
                  {t('admin:plans.yearlyUsdCents')} ·{' '}
                  {formatCurrencyAmount(Number.parseInt(editYearlyUsdCents, 10) || 0, 'USD')}
                </Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
              <TextField value={editMaxAccounts} onChange={setEditMaxAccounts}>
                <Label className="text-xs">{t('admin:plans.maxAccounts')}</Label>
                <Input variant="primary" />
              </TextField>
              <TextField value={editQuotaMB} onChange={setEditQuotaMB}>
                <Label className="text-xs">{t('admin:plans.quotaMiB')}</Label>
                <Input variant="primary" />
              </TextField>
              <TextField value={editBonusCredits} onChange={setEditBonusCredits}>
                <Label className="text-xs">{t('admin:plans.monthlyBonus')}</Label>
                <Input variant="primary" />
              </TextField>
              <TextField value={editFreeClassify} onChange={setEditFreeClassify}>
                <Label className="text-xs">{t('admin:plans.freeClassify')}</Label>
                <Input variant="primary" />
              </TextField>
            </div>
            <div className="grid grid-cols-2 gap-2">
              <TextField value={editBackfillLimit} onChange={setEditBackfillLimit}>
                <Label className="text-xs">{t('admin:plans.backfillLimit')}</Label>
                <Input variant="primary" />
              </TextField>
              <TextField value={editSortOrder} onChange={setEditSortOrder}>
                <Label className="text-xs">{t('admin:plans.sortOrder')}</Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>
            </div>
            <div className="grid grid-cols-2 gap-2">
              <TextField value={editMaxRecipients} onChange={setEditMaxRecipients}>
                <Label className="text-xs">{t('admin:plans.maxRecipients')}</Label>
                <Input variant="primary" />
              </TextField>
              <TextField value={editDailySendLimit} onChange={setEditDailySendLimit}>
                <Label className="text-xs">{t('admin:plans.dailySendLimit')}</Label>
                <Input variant="primary" />
              </TextField>
            </div>
            <div className="grid grid-cols-2 gap-2 pt-1">
              <Switch isSelected={editAllowBYOK} onChange={setEditAllowBYOK}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <span>{t('admin:plans.allowByok')}</span>
                </Switch.Content>
              </Switch>
              <Switch isSelected={editAllowMCP} onChange={setEditAllowMCP}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <span>{t('admin:plans.allowMcp')}</span>
                </Switch.Content>
              </Switch>
              <Switch isSelected={editAllowPrivacy} onChange={setEditAllowPrivacy}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <span>{t('admin:plans.allowPrivacy')}</span>
                </Switch.Content>
              </Switch>
              <Switch
                isSelected={isFreePlan ? true : editActive}
                isDisabled={isFreePlan}
                onChange={setEditActive}
              >
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <span>{t('common:enabled')}</span>
                </Switch.Content>
              </Switch>
            </div>
            {isFreePlan && (
              <p className="text-[11px] text-muted">{t('admin:plans.freePlanProtectedHint')}</p>
            )}
            <Button
              fullWidth
              variant="primary"
              isDisabled={!normalizedEditId || !editName.trim() || savePlanMut.isPending}
              onPress={handleSavePlanPress}
            >
              {savePlanMut.isPending ? t('common:saving') : t('common:save')}
            </Button>
          </Surface>
        </div>
      )}

      {/* Tab 2: Redeem Codes */}
      {tab === 'redeem' && (
        <div className="space-y-5 text-xs">
          <Surface variant="secondary" className="space-y-4 rounded-2xl border border-border p-4">
            <div className="text-sm font-semibold">{t('admin:plans.generateBatch')}</div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3 lg:grid-cols-4">
              <TextField value={count} onChange={setCount}>
                <Label className="text-xs">{t('admin:plans.countLabel')}</Label>
                <Input variant="primary" />
              </TextField>

              <TextField value={batchLabel} onChange={setBatchLabel}>
                <Label className="text-xs">{t('admin:plans.batchLabel')}</Label>
                <Input
                  variant="primary"
                  placeholder={t('admin:plans.batchLabelPlaceholder')}
                />
              </TextField>

              <Select
                fullWidth
                variant="primary"
                value={rewardType}
                onChange={(k) => {
                  if (k != null && !Array.isArray(k)) {
                    setRewardType(String(k) as 'credits' | 'plan_days');
                  }
                }}
              >
                <Label className="text-xs">{t('admin:plans.rewardType')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="credits" textValue={t('admin:plans.rewardCredits')}>
                      <Label>{t('admin:plans.rewardCredits')}</Label>
                    </ListBox.Item>
                    <ListBox.Item id="plan_days" textValue={t('admin:plans.rewardPlan')}>
                      <Label>{t('admin:plans.rewardPlan')}</Label>
                    </ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>

              {rewardType === 'credits' ? (
                <TextField value={creditsAmount} onChange={setCreditsAmount}>
                  <Label className="text-xs">{t('admin:plans.creditsAmount')}</Label>
                  <Input variant="primary" />
                </TextField>
              ) : (
                <>
                  <Select
                    fullWidth
                    variant="primary"
                    value={planId}
                    onChange={(k) => {
                      if (k != null && !Array.isArray(k)) {
                        setPlanId(String(k));
                      }
                    }}
                  >
                    <Label className="text-xs">{t('admin:plans.planId')}</Label>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        {((plansQuery.data?.plans ?? []).length > 0
                          ? plansQuery.data!.plans.map((p) => ({
                              id: p.id,
                              label: `${p.name} (${p.id})`,
                            }))
                          : [
                              { id: 'free', label: 'Free (free)' },
                              { id: 'pro', label: 'Pro (pro)' },
                              { id: 'ultra', label: 'Ultra (ultra)' },
                            ]
                        ).map((opt) => (
                          <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                            <Label>{opt.label}</Label>
                          </ListBox.Item>
                        ))}
                      </ListBox>
                    </Select.Popover>
                  </Select>
                  <TextField value={planDays} onChange={setPlanDays}>
                    <Label className="text-xs">{t('admin:plans.planDays')}</Label>
                    <Input variant="primary" />
                  </TextField>
                </>
              )}

              <TextField value={maxUses} onChange={setMaxUses}>
                <Label className="text-xs">{t('admin:plans.maxUses')}</Label>
                <Input variant="primary" />
              </TextField>
              <TextField value={expiresHours} onChange={setExpiresHours}>
                <Label className="text-xs">{t('admin:plans.expiresHours')}</Label>
                <Input variant="primary" />
              </TextField>
            </div>

            <div className="flex flex-wrap gap-2">
              <Button
                variant="primary"
                isDisabled={genMut.isPending}
                onPress={() => genMut.mutate()}
              >
                {genMut.isPending ? t('common:saving') : t('admin:plans.generateBatch')}
              </Button>
              {generatedCodes.length > 0 && (
                <Button variant="secondary" onPress={exportCSV}>
                  {t('admin:plans.exportCsv')} ({generatedCodes.length})
                </Button>
              )}
            </div>

            {generatedCodes.length > 0 && (
              <Alert status="success">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>
                    <pre className="mt-1 max-h-40 overflow-auto rounded-lg bg-surface p-2 font-mono text-[11px]">
                      {generatedCodes.map((c) => c.code).join('\n')}
                    </pre>
                  </Alert.Description>
                </Alert.Content>
              </Alert>
            )}
          </Surface>

          {/* Redeem codes search, batch, status & reward_type filters */}
          <Surface
            variant="secondary"
            className="grid grid-cols-1 gap-3 rounded-2xl border border-border p-3.5 sm:grid-cols-2 lg:grid-cols-4"
          >
            <TextField value={redeemSearchInput} onChange={setRedeemSearchInput}>
              <Label className="text-xs">{t('common:search')}</Label>
              <Input
                placeholder={t('admin:plans.redeemSearchPlaceholder')}
                variant="primary"
              />
            </TextField>
            <TextField value={batchFilterInput} onChange={setBatchFilterInput}>
              <Label className="text-xs">{t('admin:plans.batchFilterLabel')}</Label>
              <Input
                placeholder={t('admin:plans.batchLabelPlaceholder')}
                variant="primary"
              />
            </TextField>
            <Select
              fullWidth
              variant="primary"
              value={redeemStatusFilter}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) {
                  setRedeemStatusFilter(String(k) as RedeemStatusFilter);
                  setRedeemPage(0);
                }
              }}
            >
              <Label className="text-xs">{t('admin:plans.redeemStatusFilterLabel')}</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="all" textValue={t('admin:plans.redeemStatusAll')}>
                    <Label>{t('admin:plans.redeemStatusAll')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="active" textValue={t('admin:plans.redeemStatusActive')}>
                    <Label>{t('admin:plans.redeemStatusActive')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="exhausted" textValue={t('admin:plans.redeemStatusExhausted')}>
                    <Label>{t('admin:plans.redeemStatusExhausted')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="expired" textValue={t('admin:plans.redeemStatusExpired')}>
                    <Label>{t('admin:plans.redeemStatusExpired')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="revoked" textValue={t('admin:plans.redeemStatusRevoked')}>
                    <Label>{t('admin:plans.redeemStatusRevoked')}</Label>
                  </ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>
            <Select
              fullWidth
              variant="primary"
              value={redeemRewardFilter}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) {
                  setRedeemRewardFilter(String(k) as RedeemRewardFilter);
                  setRedeemPage(0);
                }
              }}
            >
              <Label className="text-xs">{t('admin:plans.redeemRewardFilterLabel')}</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="all" textValue={t('admin:plans.redeemRewardAll')}>
                    <Label>{t('admin:plans.redeemRewardAll')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="credits" textValue={t('admin:plans.rewardCredits')}>
                    <Label>{t('admin:plans.rewardCredits')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="plan_days" textValue={t('admin:plans.rewardPlan')}>
                    <Label>{t('admin:plans.rewardPlan')}</Label>
                  </ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>
          </Surface>

          {/* Existing codes table */}
          <Surface variant="secondary" className="overflow-x-auto rounded-2xl border border-border">
            <table className="w-full min-w-[760px] text-left text-xs">
              <thead className="border-b border-border bg-default/40 text-muted">
                <tr>
                  <th className="px-4 py-2.5">{t('admin:plans.colHint')}</th>
                  <th className="px-4 py-2.5">{t('admin:plans.colBatch')}</th>
                  <th className="px-4 py-2.5">{t('admin:plans.colReward')}</th>
                  <th className="px-4 py-2.5">{t('admin:plans.colUsage')}</th>
                  <th className="px-4 py-2.5">{t('admin:plans.colExpires')}</th>
                  <th className="px-4 py-2.5">{t('common:status')}</th>
                  <th className="px-4 py-2.5 text-right">{t('common:actions')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border/60">
                {codes.length === 0 ? (
                  <tr>
                    <td colSpan={7} className="px-4 py-8 text-center text-muted">
                      {t('common:noData')}
                    </td>
                  </tr>
                ) : (
                  codes.map((c) => {
                    const isRevoked = Boolean(c.revoked_at);
                    const isExpired =
                      !isRevoked &&
                      Boolean(c.expires_at && new Date(c.expires_at).getTime() < Date.now());
                    const isExhausted =
                      !isRevoked && !isExpired && c.max_uses > 0 && c.used_count >= c.max_uses;
                    const statusColor = isRevoked
                      ? 'danger'
                      : isExpired
                        ? 'warning'
                        : isExhausted
                          ? 'default'
                          : 'success';
                    const statusText = isRevoked
                      ? t('admin:plans.redeemStatusRevoked')
                      : isExpired
                        ? t('admin:plans.redeemStatusExpired')
                        : isExhausted
                          ? t('admin:plans.redeemStatusExhausted')
                          : t('admin:plans.redeemStatusActive');

                    return (
                      <tr key={c.id}>
                        <td className="px-4 py-2.5 font-mono">{c.code_hint}</td>
                        <td className="px-4 py-2.5">
                          {c.batch_label ? (
                            <Chip size="sm" variant="soft">
                              {c.batch_label}
                            </Chip>
                          ) : (
                            <span className="text-muted">—</span>
                          )}
                        </td>
                        <td className="px-4 py-2.5">
                          {c.reward_type === 'credits'
                            ? t('admin:plans.creditsValue', { count: c.credits_amount })
                            : t('admin:plans.planDaysValue', {
                                planId: c.plan_id,
                                days: c.plan_days,
                              })}
                        </td>
                        <td className="px-4 py-2.5 tabular-nums">
                          {c.used_count} / {c.max_uses}
                        </td>
                        <td className="px-4 py-2.5 text-muted">
                          {c.expires_at ? formatLocaleDateTime(c.expires_at) : '-'}
                        </td>
                        <td className="px-4 py-2.5">
                          <Chip size="sm" variant="soft" color={statusColor}>
                            {statusText}
                          </Chip>
                        </td>
                        <td className="px-4 py-2.5 text-right">
                          <div className="flex justify-end gap-1.5">
                            <Button
                              size="sm"
                              variant="secondary"
                              onPress={() => setUsageTarget(c)}
                            >
                              {t('admin:plans.viewUsages')}
                            </Button>
                            {!isRevoked && (
                              <Button
                                size="sm"
                                variant="danger-soft"
                                isDisabled={revokeMut.isPending}
                                onPress={() => revokeMut.mutate(c.id)}
                              >
                                {t('admin:plans.revoke')}
                              </Button>
                            )}
                          </div>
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
              {t('admin:plans.paginationSummary', {
                page: redeemPage + 1,
                totalPages,
                total: totalCodes,
              })}
            </span>
            <div className="flex items-center gap-1.5">
              <Button
                size="sm"
                variant="secondary"
                isDisabled={redeemPage <= 0 || redeemQuery.isFetching}
                onPress={() => setRedeemPage((p) => Math.max(0, p - 1))}
              >
                <ChevronLeft className="size-3.5" />
                {t('admin:users.prevPage')}
              </Button>
              <Button
                size="sm"
                variant="secondary"
                isDisabled={redeemPage + 1 >= totalPages || redeemQuery.isFetching}
                onPress={() => setRedeemPage((p) => p + 1)}
              >
                {t('admin:users.nextPage')}
                <ChevronRight className="size-3.5" />
              </Button>
            </div>
          </div>
        </div>
      )}

      {/* Active Subscribers Impact Confirmation Dialog */}
      <AlertDialog.Backdrop
        isOpen={confirmSaveImpactOpen}
        variant="opaque"
        onOpenChange={setConfirmSaveImpactOpen}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>
                {t('admin:plans.activeSubscribersConfirmTitle')}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {t('admin:plans.activeSubscribersImpactNotice', { count: activeSubscribersCount })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                isPending={savePlanMut.isPending}
                onPress={() => {
                  setConfirmSaveImpactOpen(false);
                  savePlanMut.mutate();
                }}
              >
                {t('common:confirm')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* Redeem Code Usages Detail Modal */}
      <Modal.Backdrop
        isOpen={!!usageTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setUsageTarget(null);
        }}
      >
        <Modal.Container size="md">
          <Modal.Dialog
            aria-label={t('admin:plans.usagesModalTitle')}
            className="space-y-4 p-5 text-xs"
          >
            <div className="flex items-center justify-between gap-2">
              <div>
                <h3 className="text-sm font-semibold">{t('admin:plans.usagesModalTitle')}</h3>
                {usageTarget && (
                  <p className="mt-0.5 font-mono text-[11px] text-muted">
                    {usageTarget.code_hint} ({usageTarget.used_count}/{usageTarget.max_uses})
                  </p>
                )}
              </div>
              <CloseButton onPress={() => setUsageTarget(null)} />
            </div>

            <div className="max-h-[55vh] overflow-auto rounded-xl border border-border">
              {usagesQuery.isLoading ? (
                <div className="flex justify-center py-10">
                  <Spinner size="sm" />
                </div>
              ) : (usagesQuery.data?.usages ?? []).length === 0 ? (
                <div className="py-8 text-center text-muted">{t('admin:plans.emptyUsages')}</div>
              ) : (
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-border bg-default/40 text-muted">
                    <tr>
                      <th className="px-3 py-2">{t('admin:users.colUser')}</th>
                      <th className="px-3 py-2 text-right">{t('admin:plans.colRedeemedAt')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/50">
                    {(usagesQuery.data?.usages ?? []).map(
                      (u: RedeemCodeUsageRecord, idx: number) => (
                        <tr key={u.id || `${u.user_id}-${idx}`}>
                          <td className="px-3 py-2">
                            <div className="font-medium text-foreground">
                              {u.display_name || u.user_email}
                            </div>
                            <div className="font-mono text-[11px] text-muted">{u.user_email}</div>
                          </td>
                          <td className="px-3 py-2 text-right whitespace-nowrap text-muted">
                            {formatLocaleDateTime(u.redeemed_at)}
                          </td>
                        </tr>
                      ),
                    )}
                  </tbody>
                </table>
              )}
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}
