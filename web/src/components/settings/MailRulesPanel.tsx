import { useState } from 'react';
import { isPlainEnterSubmit } from '@/lib/ime';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowDown,
  ArrowUp,
  Ban,
  Check,
  Eye,
  FloppyDisk,
  Funnel,
  MagicWand,
  Pencil,
  Plus,
  ShieldCheck,
  Sparkles,
  TrashBin,
  Xmark,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Checkbox,
  Chip,
  CloseButton,
  Input,
  Label as HeroLabel,
  ListBox,
  Modal,
  Select,
  Spinner,
  Surface,
  Switch,
  Tabs,
  TextField,
  toast,
} from '@heroui/react';
import {
  addTrustedSender,
  createMailRule,
  deleteMailRule,
  deleteTrustedSender,
  listMailRules,
  listTrustedSenders,
  updateMailRule,
  type MailRule,
  type RuleAction,
  type RuleCondition,
  type RuleConditionField,
  type RuleConditionOperator,
} from '@/lib/api/adminExtras';
import type { Label } from '@/lib/api/types';
import { mailUxApi } from '@/lib/api/mailUx';
import { cn } from '@/lib/utils';
import { commercialApi } from '@/shared/api/commercial';
import { formatLocaleDateTime } from '@/shared/i18n';

interface MailRulesPanelProps {
  labels: Label[];
  onError: (msg: string | null) => void;
  onChanged: () => void;
}

const CONDITION_FIELDS: RuleConditionField[] = ['from', 'to', 'subject', 'body', 'has_attachment', 'folder_role'];
const TEXT_OPERATORS: Exclude<RuleConditionOperator, 'is_true' | 'is_false'>[] = [
  'contains',
  'not_contains',
  'equals',
  'starts_with',
  'ends_with',
  'regex',
];
const BOOL_OPERATORS: ('is_true' | 'is_false')[] = ['is_true', 'is_false'];

function defaultCondition(): RuleCondition {
  return { field: 'from', operator: 'contains', value: '' };
}

export function MailRulesPanel({ labels, onError, onChanged }: MailRulesPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const [subTab, setSubTab] = useState<'rules' | 'screener' | 'trusted'>('rules');

  const rulesQuery = useQuery({
    queryKey: ['mail', 'rules'],
    queryFn: listMailRules,
  });

  const screenerQuery = useQuery({
    queryKey: ['screener'],
    queryFn: mailUxApi.getScreener,
  });

  const trustedQuery = useQuery({
    queryKey: ['privacy', 'trusted-senders'],
    queryFn: listTrustedSenders,
  });

  // Rule modal state
  const [modalOpen, setModalOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<MailRule | null>(null);
  const [confirmDeleteRule, setConfirmDeleteRule] = useState<MailRule | null>(null);
  const [deletingRule, setDeletingRule] = useState(false);
  const [aiRulePrompt, setAiRulePrompt] = useState('');
  const [generatingRule, setGeneratingRule] = useState(false);
  const [name, setName] = useState('');
  const [priority, setPriority] = useState('100');
  const [enabled, setEnabled] = useState(true);
  const [matchMode, setMatchMode] = useState<'all' | 'any'>('all');
  const [conditions, setConditions] = useState<RuleCondition[]>([defaultCondition()]);

  // Action toggles
  const [actArchive, setActArchive] = useState(false);
  const [actMarkRead, setActMarkRead] = useState(false);
  const [actMoveTrash, setActMoveTrash] = useState(false);
  const [actSkipAI, setActSkipAI] = useState(false);
  const [actAddLabel, setActAddLabel] = useState(false);
  const [actLabelValue, setActLabelValue] = useState('');

  const [savingRule, setSavingRule] = useState(false);
  const [formErr, setFormErr] = useState<string | null>(null);
  const [reorderingId, setReorderingId] = useState<string | null>(null);

  // Trusted senders & Screener state
  const [newSender, setNewSender] = useState('');
  const [addingSender, setAddingSender] = useState(false);
  const [screenerFilter, setScreenerFilter] = useState<'all' | 'allow' | 'block'>('all');
  const [togglingScreener, setTogglingScreener] = useState(false);
  const [deletingScreenerId, setDeletingScreenerId] = useState<string | null>(null);

  const rules = rulesQuery.data?.rules ?? [];
  const screenerEnabled = screenerQuery.data?.enabled ?? false;
  const screenerRules = screenerQuery.data?.rules ?? [];
  const filteredScreenerRules =
    screenerFilter === 'all'
      ? screenerRules
      : screenerRules.filter((r) => r.decision === screenerFilter);
  const trustedSenders = trustedQuery.data?.trusted_senders ?? [];

  function fieldLabel(field: RuleConditionField): string {
    return t(`settings:rules.fields.${field}`, { defaultValue: field });
  }

  function operatorLabel(op: RuleConditionOperator): string {
    return t(`settings:rules.operators.${op}`, { defaultValue: op });
  }

  function actionLabel(actionType: string): string {
    return t(`settings:rules.actions.${actionType}`, { defaultValue: actionType });
  }

  function formatConditionSummary(c: RuleCondition): string {
    if (c.field === 'has_attachment') {
      return c.operator === 'is_false'
        ? operatorLabel('is_false')
        : operatorLabel('is_true');
    }
    return t('settings:rules.conditionSummary', {
      field: fieldLabel(c.field),
      operator: operatorLabel(c.operator),
      value: c.value,
    });
  }

  function resolveLabelName(val?: string): string {
    if (!val) return '';
    const hit = labels.find((l) => l.id === val || l.name.toLowerCase() === val.toLowerCase());
    return hit ? hit.name : val;
  }

  function openCreateModal() {
    setEditingRule(null);
    setAiRulePrompt('');
    setName('');
    setPriority(String(rules.length > 0 ? Math.max(...rules.map((r) => r.priority)) + 10 : 100));
    setEnabled(true);
    setMatchMode('all');
    setConditions([defaultCondition()]);
    setActArchive(false);
    setActMarkRead(false);
    setActMoveTrash(false);
    setActSkipAI(false);
    setActAddLabel(false);
    setActLabelValue(labels[0]?.name ?? '');
    setFormErr(null);
    setModalOpen(true);
  }

  function openEditModal(rule: MailRule) {
    setEditingRule(rule);
    setAiRulePrompt('');
    setName(rule.name);
    setPriority(String(rule.priority));
    setEnabled(rule.enabled);
    setMatchMode(rule.match_mode === 'any' ? 'any' : 'all');
    setConditions(rule.conditions.length > 0 ? rule.conditions.map((c) => ({ ...c })) : [defaultCondition()]);
    setActArchive(rule.actions.some((a) => a.type === 'archive'));
    setActMarkRead(rule.actions.some((a) => a.type === 'mark_read'));
    setActMoveTrash(rule.actions.some((a) => a.type === 'move_trash'));
    setActSkipAI(rule.actions.some((a) => a.type === 'skip_ai'));
    const labelAction = rule.actions.find((a) => a.type === 'add_label');
    setActAddLabel(!!labelAction);
    setActLabelValue(labelAction ? resolveLabelName(labelAction.value) : labels[0]?.name ?? '');
    setFormErr(null);
    setModalOpen(true);
  }

  function updateCondition(idx: number, patch: Partial<RuleCondition>) {
    setConditions((prev) =>
      prev.map((c, i) => {
        if (i !== idx) return c;
        const next = { ...c, ...patch };
        if (patch.field === 'has_attachment' && next.operator !== 'is_true' && next.operator !== 'is_false') {
          next.operator = 'is_true';
          next.value = '';
        } else if (
          patch.field &&
          patch.field !== 'has_attachment' &&
          (next.operator === 'is_true' || next.operator === 'is_false')
        ) {
          next.operator = 'contains';
        }
        return next;
      }),
    );
  }

  async function handleSaveRule() {
    setFormErr(null);
    if (!name.trim()) {
      setFormErr(t('settings:rules.validation.nameRequired'));
      return;
    }
    const cleanConditions = conditions.map((c) => ({
      field: c.field,
      operator: c.operator,
      value: c.field === 'has_attachment' ? '' : c.value.trim(),
    }));
    if (cleanConditions.length === 0) {
      setFormErr(t('settings:rules.validation.conditionRequired'));
      return;
    }
    for (const c of cleanConditions) {
      if (c.field !== 'has_attachment' && !c.value) {
        setFormErr(t('settings:rules.validation.valueRequired', { field: fieldLabel(c.field) }));
        return;
      }
    }

    const actions: RuleAction[] = [];
    if (actArchive) actions.push({ type: 'archive' });
    if (actMarkRead) actions.push({ type: 'mark_read' });
    if (actMoveTrash) actions.push({ type: 'move_trash' });
    if (actSkipAI) actions.push({ type: 'skip_ai' });
    if (actAddLabel) {
      const labelVal = actLabelValue.trim();
      if (!labelVal) {
        setFormErr(t('settings:rules.validation.labelRequired'));
        return;
      }
      actions.push({ type: 'add_label', value: labelVal });
    }
    if (actions.length === 0) {
      setFormErr(t('settings:rules.validation.actionRequired'));
      return;
    }

    const parsedPriority = Number.parseInt(priority, 10);
    const finalPriority = Number.isFinite(parsedPriority) ? parsedPriority : 100;

    setSavingRule(true);
    try {
      if (editingRule) {
        await updateMailRule(editingRule.id, {
          name: name.trim(),
          priority: finalPriority,
          enabled,
          match_mode: matchMode,
          conditions: cleanConditions,
          actions,
        });
        toast.success(t('settings:rules.toast.updated'));
      } else {
        await createMailRule({
          name: name.trim(),
          priority: finalPriority,
          enabled,
          match_mode: matchMode,
          conditions: cleanConditions,
          actions,
        });
        toast.success(t('settings:rules.toast.created'));
      }
      setModalOpen(false);
      await qc.invalidateQueries({ queryKey: ['mail', 'rules'] });
      onChanged();
    } catch (err) {
      setFormErr(err instanceof Error ? err.message : t('settings:rules.toast.saveFailed'));
    } finally {
      setSavingRule(false);
    }
  }

  async function handleToggleRule(rule: MailRule, nextEnabled: boolean) {
    onError(null);
    try {
      await updateMailRule(rule.id, { enabled: nextEnabled });
      await qc.invalidateQueries({ queryKey: ['mail', 'rules'] });
      toast(
        nextEnabled
          ? t('settings:rules.toast.enabled', { name: rule.name })
          : t('settings:rules.toast.disabled', { name: rule.name }),
      );
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:rules.toast.toggleFailed'));
    }
  }

  async function handleMovePriority(idx: number, dir: -1 | 1) {
    const targetIdx = idx + dir;
    if (targetIdx < 0 || targetIdx >= rules.length) return;
    const current = rules[idx];
    const neighbor = rules[targetIdx];
    setReorderingId(current.id);
    onError(null);
    try {
      const curPrio = current.priority;
      const neighborPrio = neighbor.priority;
      const nextCurPrio = curPrio === neighborPrio ? neighborPrio + dir : neighborPrio;
      const nextNeighborPrio = curPrio === neighborPrio ? curPrio - dir : curPrio;
      await Promise.all([
        updateMailRule(current.id, { priority: nextCurPrio }),
        updateMailRule(neighbor.id, { priority: nextNeighborPrio }),
      ]);
      await qc.invalidateQueries({ queryKey: ['mail', 'rules'] });
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:rules.toast.reorderFailed'));
    } finally {
      setReorderingId(null);
    }
  }

  async function handleConfirmDeleteRule() {
    if (!confirmDeleteRule) return;
    setDeletingRule(true);
    onError(null);
    try {
      await deleteMailRule(confirmDeleteRule.id);
      setConfirmDeleteRule(null);
      await qc.invalidateQueries({ queryKey: ['mail', 'rules'] });
      toast(t('settings:rules.toast.deleted'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:rules.toast.deleteFailed'));
    } finally {
      setDeletingRule(false);
    }
  }

  async function handleAddTrustedSender() {
    const pattern = newSender.trim();
    if (!pattern) return;
    setAddingSender(true);
    onError(null);
    try {
      await addTrustedSender(pattern);
      setNewSender('');
      await qc.invalidateQueries({ queryKey: ['privacy', 'trusted-senders'] });
      toast.success(t('settings:rules.trustedAdded'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:rules.trustedAddFailed'));
    } finally {
      setAddingSender(false);
    }
  }

  async function handleDeleteTrustedSender(id: string) {
    onError(null);
    try {
      await deleteTrustedSender(id);
      await qc.invalidateQueries({ queryKey: ['privacy', 'trusted-senders'] });
      toast(t('settings:rules.trustedRemoved'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:rules.trustedRemoveFailed'));
    }
  }

  async function handleGenerateRuleWithAI() {
    const prompt = aiRulePrompt.trim();
    if (!prompt || generatingRule) return;
    setGeneratingRule(true);
    setFormErr(null);
    try {
      const res = await commercialApi.generateMailRule(prompt);
      const gen = res.rule;
      if (gen.name?.trim()) {
        setName(gen.name.trim());
      }
      if (gen.match_mode === 'any' || gen.match_mode === 'all') {
        setMatchMode(gen.match_mode);
      }
      if (Array.isArray(gen.conditions) && gen.conditions.length > 0) {
        setConditions(
          gen.conditions.map((c) => ({
            field: c.field,
            operator: c.operator,
            value: c.field === 'has_attachment' ? '' : (c.value ?? ''),
          })),
        );
      }
      if (Array.isArray(gen.actions)) {
        setActArchive(gen.actions.some((a) => a.type === 'archive'));
        setActMarkRead(gen.actions.some((a) => a.type === 'mark_read'));
        setActMoveTrash(gen.actions.some((a) => a.type === 'move_trash'));
        setActSkipAI(gen.actions.some((a) => a.type === 'skip_ai'));
        const lblAct = gen.actions.find((a) => a.type === 'add_label');
        setActAddLabel(Boolean(lblAct));
        if (lblAct?.value) {
          setActLabelValue(resolveLabelName(lblAct.value));
        }
      }
      toast.success(t('settings:rules.modal.aiGeneratedToast'));
    } catch (err) {
      setFormErr(err instanceof Error ? err.message : t('settings:rules.toast.saveFailed'));
    } finally {
      setGeneratingRule(false);
    }
  }

  async function handleToggleScreener(next: boolean) {
    if (togglingScreener) return;
    setTogglingScreener(true);
    onError(null);
    try {
      await mailUxApi.updateScreenerSettings(next);
      await Promise.all([
        qc.invalidateQueries({ queryKey: ['screener'] }),
        qc.invalidateQueries({ queryKey: ['auth', 'me'] }),
        qc.invalidateQueries({ queryKey: ['unread'] }),
        qc.invalidateQueries({ queryKey: ['threads'] }),
      ]);
      toast.success(
        next ? t('settings:rules.screener.enabledToast') : t('settings:rules.screener.disabledToast'),
      );
      onChanged();
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:rules.toast.saveFailed'));
    } finally {
      setTogglingScreener(false);
    }
  }

  async function handleDeleteScreenerRule(id: string) {
    if (deletingScreenerId) return;
    setDeletingScreenerId(id);
    onError(null);
    try {
      await mailUxApi.deleteScreenerSender(id);
      await qc.invalidateQueries({ queryKey: ['screener'] });
      toast(t('settings:rules.screener.removedToast'));
      onChanged();
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:rules.screener.removeFailed'));
    } finally {
      setDeletingScreenerId(null);
    }
  }

  return (
    <div className="space-y-4 text-xs">
      <Tabs
        selectedKey={subTab}
        onSelectionChange={(k) => setSubTab(String(k) as 'rules' | 'screener' | 'trusted')}
      >
        <Tabs.ListContainer>
          <Tabs.List aria-label={t('settings:rules.ariaLabel')}>
            <Tabs.Tab id="rules" className="text-xs">
              {t('settings:rules.tabRules', { count: rules.length })}
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="screener" className="text-xs">
              {t('settings:rules.tabScreener', { count: screenerRules.length })}
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="trusted" className="text-xs">
              {t('settings:rules.tabTrusted', { count: trustedSenders.length })}
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        {/* Sub-tab 1: Server-side Auto-Filter Rules */}
        <Tabs.Panel id="rules" className="space-y-3 pt-3">
          <Surface variant="secondary" className="flex flex-wrap items-center justify-between gap-2 rounded-2xl p-3.5">
            <div className="flex items-start gap-2">
              <Funnel className="mt-0.5 size-4 shrink-0 text-accent" />
              <div>
                <div className="font-semibold text-foreground">{t('settings:rules.bannerTitle')}</div>
                <p className="mt-0.5 text-muted">{t('settings:rules.bannerDesc')}</p>
              </div>
            </div>
            <Button size="sm" variant="primary" onPress={openCreateModal}>
              <Plus className="size-3.5" />
              {t('settings:rules.createRule')}
            </Button>
          </Surface>

          {rulesQuery.isLoading ? (
            <div className="flex items-center justify-center gap-2 py-8 text-muted">
              <Spinner size="sm" />
              {t('settings:rules.loading')}
            </div>
          ) : rules.length === 0 ? (
            <Surface variant="secondary" className="rounded-2xl p-6 text-center text-muted">
              {t('settings:rules.empty')}
            </Surface>
          ) : (
            <div className="space-y-2.5">
              {rules.map((rule, idx) => (
                <Surface key={rule.id} variant="secondary" className="rounded-2xl p-3.5 space-y-2.5">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="flex items-start gap-2.5 min-w-0">
                      <Switch
                        size="sm"
                        aria-label={t('settings:rules.toggleAria', { name: rule.name })}
                        isSelected={rule.enabled}
                        onChange={(val) => void handleToggleRule(rule, val)}
                      >
                        <Switch.Content>
                          <Switch.Control>
                            <Switch.Thumb />
                          </Switch.Control>
                        </Switch.Content>
                      </Switch>
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className={cn('font-semibold', rule.enabled ? 'text-foreground' : 'text-muted line-through')}>
                            {rule.name}
                          </span>
                          <Chip size="sm" variant="soft">
                            {t('settings:rules.priorityBadge', { priority: rule.priority })}
                          </Chip>
                          <Chip size="sm" variant="soft" color="accent">
                            {rule.match_mode === 'any'
                              ? t('settings:rules.matchAny')
                              : t('settings:rules.matchAll')}
                          </Chip>
                        </div>
                      </div>
                    </div>

                    <div className="flex shrink-0 items-center gap-0.5">
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        aria-label={t('settings:rules.raisePriorityAria')}
                        isDisabled={idx === 0 || reorderingId === rule.id}
                        onPress={() => void handleMovePriority(idx, -1)}
                      >
                        <ArrowUp className="size-3.5" />
                      </Button>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        aria-label={t('settings:rules.lowerPriorityAria')}
                        isDisabled={idx === rules.length - 1 || reorderingId === rule.id}
                        onPress={() => void handleMovePriority(idx, 1)}
                      >
                        <ArrowDown className="size-3.5" />
                      </Button>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        aria-label={t('settings:rules.editRuleAria')}
                        onPress={() => openEditModal(rule)}
                      >
                        <Pencil className="size-3.5" />
                      </Button>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        aria-label={t('settings:rules.deleteRuleAria')}
                        className="text-muted hover:text-danger"
                        onPress={() => setConfirmDeleteRule(rule)}
                      >
                        <TrashBin className="size-3.5" />
                      </Button>
                    </div>
                  </div>

                  <div className="grid grid-cols-1 gap-2 rounded-xl bg-surface p-2.5 ring-1 ring-inset ring-border/45 sm:grid-cols-2">
                    <div className="space-y-1">
                      <div className="text-[11px] font-medium text-muted">
                        {t('settings:rules.triggerConditions')}
                      </div>
                      <div className="flex flex-wrap gap-1">
                        {rule.conditions.map((c, i) => (
                          <span
                            key={i}
                            className="rounded-lg bg-default/60 px-2 py-0.5 text-[11px] text-foreground"
                          >
                            {formatConditionSummary(c)}
                          </span>
                        ))}
                      </div>
                    </div>
                    <div className="space-y-1">
                      <div className="text-[11px] font-medium text-muted">
                        {t('settings:rules.executeActions')}
                      </div>
                      <div className="flex flex-wrap gap-1">
                        {rule.actions.map((a, i) => (
                          <Chip
                            key={i}
                            size="sm"
                            variant="soft"
                            color={a.type === 'move_trash' ? 'danger' : a.type === 'skip_ai' ? 'warning' : 'success'}
                          >
                            {actionLabel(a.type)}
                            {a.type === 'add_label' && a.value ? `: ${resolveLabelName(a.value)}` : ''}
                          </Chip>
                        ))}
                      </div>
                    </div>
                  </div>
                </Surface>
              ))}
            </div>
          )}
        </Tabs.Panel>

        {/* Sub-tab 2: First-Time Sender Screener */}
        <Tabs.Panel id="screener" className="space-y-3 pt-3">
          <Surface variant="secondary" className="space-y-3 rounded-2xl p-4">
            <div className="flex items-start gap-2.5">
              <ShieldCheck className="mt-0.5 size-4 shrink-0 text-accent" />
              <div>
                <div className="font-semibold text-foreground">
                  {t('settings:rules.screener.title')}
                </div>
                <p className="mt-0.5 text-muted">{t('settings:rules.screener.desc')}</p>
              </div>
            </div>

            <div className="border-t border-border/70 pt-3">
              <Switch
                size="sm"
                isSelected={screenerEnabled}
                isDisabled={togglingScreener || screenerQuery.isLoading}
                onChange={(val) => void handleToggleScreener(val)}
              >
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <HeroLabel className="text-xs font-medium text-foreground">
                    {t('settings:rules.screener.enableSwitch')}
                  </HeroLabel>
                </Switch.Content>
              </Switch>
            </div>
          </Surface>

          {screenerRules.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              <Button
                size="sm"
                variant={screenerFilter === 'all' ? 'primary' : 'secondary'}
                className="h-7 px-2.5 text-xs"
                onPress={() => setScreenerFilter('all')}
              >
                {t('settings:rules.screener.filterAll', { count: screenerRules.length })}
              </Button>
              <Button
                size="sm"
                variant={screenerFilter === 'allow' ? 'primary' : 'secondary'}
                className="h-7 px-2.5 text-xs"
                onPress={() => setScreenerFilter('allow')}
              >
                {t('settings:rules.screener.filterAllow', {
                  count: screenerRules.filter((r) => r.decision === 'allow').length,
                })}
              </Button>
              <Button
                size="sm"
                variant={screenerFilter === 'block' ? 'primary' : 'secondary'}
                className="h-7 px-2.5 text-xs"
                onPress={() => setScreenerFilter('block')}
              >
                {t('settings:rules.screener.filterBlock', {
                  count: screenerRules.filter((r) => r.decision === 'block').length,
                })}
              </Button>
            </div>
          )}

          {screenerQuery.isLoading ? (
            <div className="flex items-center justify-center gap-2 py-8 text-muted">
              <Spinner size="sm" />
              {t('common:loading')}
            </div>
          ) : filteredScreenerRules.length === 0 ? (
            <Surface variant="secondary" className="rounded-2xl p-6 text-center text-muted">
              {t('settings:rules.screener.empty')}
            </Surface>
          ) : (
            <div className="space-y-1.5">
              {filteredScreenerRules.map((rule) => (
                <Surface
                  key={rule.id}
                  variant="secondary"
                  className="flex items-center justify-between gap-2 rounded-xl px-3.5 py-2.5"
                >
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <Chip
                      size="sm"
                      variant="soft"
                      color={rule.decision === 'allow' ? 'success' : 'danger'}
                    >
                      {rule.decision === 'allow' ? (
                        <Check className="size-3" />
                      ) : (
                        <Ban className="size-3" />
                      )}
                      {rule.decision === 'allow'
                        ? t('settings:rules.screener.decisionAllow')
                        : t('settings:rules.screener.decisionBlock')}
                    </Chip>
                    <span className="truncate font-mono font-medium text-foreground">
                      {rule.sender_match}
                    </span>
                    {rule.display_name && (
                      <span className="truncate text-[11px] text-muted">({rule.display_name})</span>
                    )}
                    <span className="shrink-0 text-[11px] text-muted">
                      · {formatLocaleDateTime(rule.updated_at)}
                    </span>
                  </div>
                  <Button
                    isIconOnly
                    size="sm"
                    variant="ghost"
                    aria-label={t('settings:rules.screener.removeAria', {
                      match: rule.sender_match,
                    })}
                    isPending={deletingScreenerId === rule.id}
                    className="text-muted hover:text-danger"
                    onPress={() => void handleDeleteScreenerRule(rule.id)}
                  >
                    <TrashBin className="size-3.5" />
                  </Button>
                </Surface>
              ))}
            </div>
          )}
        </Tabs.Panel>

        {/* Sub-tab 3: Trusted Senders */}
        <Tabs.Panel id="trusted" className="space-y-3 pt-3">
          <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
            <div className="flex items-start gap-2.5">
              <ShieldCheck className="mt-0.5 size-4 shrink-0 text-success" />
              <div>
                <div className="font-semibold text-foreground">{t('settings:rules.trustedTitle')}</div>
                <p className="mt-0.5 text-muted">
                  {t('settings:rules.trustedDescPrefix')}{' '}
                  <span className="font-mono">@github.com</span>
                  {t('settings:rules.trustedDescSuffix')}
                </p>
              </div>
            </div>

            <div className="flex items-center gap-2">
              <Input
                fullWidth
                variant="primary"
                value={newSender}
                onChange={(e) => setNewSender(e.target.value)}
                onKeyDown={(e) => {
                  if (isPlainEnterSubmit(e)) {
                    e.preventDefault();
                    void handleAddTrustedSender();
                  }
                }}
                placeholder={t('settings:rules.trustedPlaceholder')}
                className="font-mono text-xs"
              />
              <Button
                size="md"
                variant="primary"
                isPending={addingSender}
                isDisabled={!newSender.trim()}
                onPress={() => void handleAddTrustedSender()}
              >
                <Plus className="size-3.5" />
                {t('settings:rules.addButton')}
              </Button>
            </div>
          </Surface>

          {trustedQuery.isLoading ? (
            <div className="flex items-center justify-center gap-2 py-8 text-muted">
              <Spinner size="sm" />
              {t('settings:rules.trustedLoading')}
            </div>
          ) : trustedSenders.length === 0 ? (
            <Surface variant="secondary" className="rounded-2xl p-6 text-center text-muted">
              {t('settings:rules.trustedEmpty')}
            </Surface>
          ) : (
            <div className="space-y-1.5">
              {trustedSenders.map((ts) => (
                <Surface
                  key={ts.id}
                  variant="secondary"
                  className="flex items-center justify-between gap-2 rounded-xl px-3.5 py-2.5"
                >
                  <div className="flex items-center gap-2 min-w-0">
                    <Eye className="size-3.5 shrink-0 text-success" />
                    <span className="truncate font-mono font-medium text-foreground">{ts.sender_pattern}</span>
                    <span className="shrink-0 text-[11px] text-muted">
                      · {formatLocaleDateTime(ts.created_at)}
                    </span>
                  </div>
                  <Button
                    isIconOnly
                    size="sm"
                    variant="ghost"
                    aria-label={t('settings:rules.removeTrustedAria')}
                    className="text-muted hover:text-danger"
                    onPress={() => void handleDeleteTrustedSender(ts.id)}
                  >
                    <TrashBin className="size-3.5" />
                  </Button>
                </Surface>
              ))}
            </div>
          )}
        </Tabs.Panel>
      </Tabs>

      {/* Create / Edit Rule Modal */}
      <Modal.Backdrop isOpen={modalOpen} variant="opaque" onOpenChange={setModalOpen}>
        <Modal.Container size="lg">
          <Modal.Dialog
            aria-label={editingRule ? t('settings:rules.modal.editTitle') : t('settings:rules.modal.createTitle')}
            className="max-h-[85vh] overflow-y-auto p-0"
          >
            <div className="flex items-center justify-between border-b border-border px-5 py-3.5">
              <h4 className="text-sm font-semibold text-foreground">
                {editingRule ? t('settings:rules.modal.editTitle') : t('settings:rules.modal.createTitle')}
              </h4>
              <CloseButton onPress={() => setModalOpen(false)} />
            </div>

              <div className="space-y-4 p-5 text-xs">
                {formErr && (
                  <Alert status="danger">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description>{formErr}</Alert.Description>
                    </Alert.Content>
                  </Alert>
                )}

                <div className="space-y-2 rounded-2xl border border-accent/25 bg-accent/5 p-3.5">
                  <div className="flex items-center gap-1.5 font-semibold text-foreground">
                    <Sparkles className="size-3.5 text-accent" />
                    <span>{t('settings:rules.modal.aiTitle')}</span>
                  </div>
                  <div className="flex items-center gap-2">
                    <Input
                      fullWidth
                      variant="primary"
                      aria-label={t('settings:rules.modal.aiTitle')}
                      value={aiRulePrompt}
                      onChange={(e) => setAiRulePrompt(e.target.value)}
                      onKeyDown={(e) => {
                        if (
                          e.key === 'Enter' &&
                          !e.nativeEvent.isComposing &&
                          e.keyCode !== 229
                        ) {
                          e.preventDefault();
                          void handleGenerateRuleWithAI();
                        }
                      }}
                      placeholder={t('settings:rules.modal.aiPlaceholder')}
                    />
                    <Button
                      size="sm"
                      variant="primary"
                      isPending={generatingRule}
                      isDisabled={!aiRulePrompt.trim()}
                      onPress={() => void handleGenerateRuleWithAI()}
                    >
                      <MagicWand className="size-3.5" />
                      {t('settings:rules.modal.aiGenerateBtn')}
                    </Button>
                  </div>
                  <p className="text-[11px] text-muted">{t('settings:rules.modal.aiPrivacyHint')}</p>
                </div>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-12">
                  <TextField className="sm:col-span-6" value={name} onChange={setName}>
                    <HeroLabel className="text-xs">{t('settings:rules.modal.ruleName')}</HeroLabel>
                    <Input placeholder={t('settings:rules.modal.ruleNamePlaceholder')} variant="primary" />
                  </TextField>

                  <Select
                    className="sm:col-span-4"
                    variant="primary"
                    value={matchMode}
                    onChange={(k) => {
                      if (k != null && !Array.isArray(k)) setMatchMode(String(k) as 'all' | 'any');
                    }}
                  >
                    <HeroLabel className="text-xs">{t('settings:rules.modal.matchMode')}</HeroLabel>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        <ListBox.Item id="all" textValue={t('settings:rules.matchAll')}>
                          <HeroLabel>{t('settings:rules.modal.matchAllOpt')}</HeroLabel>
                        </ListBox.Item>
                        <ListBox.Item id="any" textValue={t('settings:rules.matchAny')}>
                          <HeroLabel>{t('settings:rules.modal.matchAnyOpt')}</HeroLabel>
                        </ListBox.Item>
                      </ListBox>
                    </Select.Popover>
                  </Select>

                  <TextField className="sm:col-span-2" value={priority} onChange={setPriority}>
                    <HeroLabel className="text-xs">{t('settings:rules.modal.priority')}</HeroLabel>
                    <Input className="font-mono" placeholder="100" variant="primary" />
                  </TextField>
                </div>

                <div className="space-y-2 rounded-2xl border border-border bg-default/25 p-3.5">
                  <div className="flex items-center justify-between">
                    <span className="font-semibold text-foreground">
                      {t('settings:rules.modal.conditionsSection')}
                    </span>
                    <Button
                      size="sm"
                      variant="secondary"
                      onPress={() => setConditions((prev) => [...prev, defaultCondition()])}
                    >
                      <Plus className="size-3.5" />
                      {t('settings:rules.modal.addCondition')}
                    </Button>
                  </div>

                  <div className="space-y-2">
                    {conditions.map((cond, idx) => (
                      <div key={idx} className="grid grid-cols-1 items-center gap-2 sm:grid-cols-12">
                        <Select
                          className="sm:col-span-3"
                          aria-label={t('settings:rules.modal.fieldAria')}
                          variant="primary"
                          value={cond.field}
                          onChange={(k) => {
                            if (k != null && !Array.isArray(k)) {
                              updateCondition(idx, { field: String(k) as RuleConditionField });
                            }
                          }}
                        >
                          <Select.Trigger>
                            <Select.Value />
                            <Select.Indicator />
                          </Select.Trigger>
                          <Select.Popover>
                            <ListBox>
                              {CONDITION_FIELDS.map((f) => (
                                <ListBox.Item key={f} id={f} textValue={fieldLabel(f)}>
                                  <HeroLabel>{fieldLabel(f)}</HeroLabel>
                                </ListBox.Item>
                              ))}
                            </ListBox>
                          </Select.Popover>
                        </Select>

                        <Select
                          className={cond.field === 'has_attachment' ? 'sm:col-span-8' : 'sm:col-span-3'}
                          aria-label={t('settings:rules.modal.operatorAria')}
                          variant="primary"
                          value={cond.operator}
                          onChange={(k) => {
                            if (k != null && !Array.isArray(k)) {
                              updateCondition(idx, { operator: String(k) as RuleConditionOperator });
                            }
                          }}
                        >
                          <Select.Trigger>
                            <Select.Value />
                            <Select.Indicator />
                          </Select.Trigger>
                          <Select.Popover>
                            <ListBox>
                              {cond.field === 'has_attachment'
                                ? BOOL_OPERATORS.map((op) => (
                                    <ListBox.Item key={op} id={op} textValue={operatorLabel(op)}>
                                      <HeroLabel>{operatorLabel(op)}</HeroLabel>
                                    </ListBox.Item>
                                  ))
                                : TEXT_OPERATORS.map((op) => (
                                    <ListBox.Item key={op} id={op} textValue={operatorLabel(op)}>
                                      <HeroLabel>{operatorLabel(op)}</HeroLabel>
                                    </ListBox.Item>
                                  ))}
                            </ListBox>
                          </Select.Popover>
                        </Select>

                        {cond.field !== 'has_attachment' && (
                          <div className="sm:col-span-5">
                            <Input
                              fullWidth
                              variant="primary"
                              value={cond.value}
                              onChange={(e) => updateCondition(idx, { value: e.target.value })}
                              placeholder={
                                cond.field === 'from'
                                  ? t('settings:rules.modal.valuePlaceholderFrom')
                                  : cond.field === 'folder_role'
                                    ? t('settings:rules.modal.valuePlaceholderFolder')
                                    : t('settings:rules.modal.valuePlaceholderDefault')
                              }
                            />
                          </div>
                        )}

                        <div className="flex justify-end sm:col-span-1">
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('settings:rules.modal.removeConditionAria')}
                            isDisabled={conditions.length <= 1}
                            onPress={() => setConditions((prev) => prev.filter((_, i) => i !== idx))}
                          >
                            <Xmark className="size-3.5" />
                          </Button>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>

                <div className="space-y-2.5 rounded-2xl border border-border bg-default/25 p-3.5">
                  <div className="font-semibold text-foreground">
                    {t('settings:rules.modal.actionsSection')}
                  </div>
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <Checkbox isSelected={actArchive} onChange={setActArchive}>
                      <Checkbox.Content className="text-xs">
                        <Checkbox.Control>
                          <Checkbox.Indicator />
                        </Checkbox.Control>
                        <span>{t('settings:rules.modal.actArchive')}</span>
                      </Checkbox.Content>
                    </Checkbox>

                    <Checkbox isSelected={actMarkRead} onChange={setActMarkRead}>
                      <Checkbox.Content className="text-xs">
                        <Checkbox.Control>
                          <Checkbox.Indicator />
                        </Checkbox.Control>
                        <span>{t('settings:rules.modal.actMarkRead')}</span>
                      </Checkbox.Content>
                    </Checkbox>

                    <Checkbox isSelected={actMoveTrash} onChange={setActMoveTrash}>
                      <Checkbox.Content className="text-xs">
                        <Checkbox.Control>
                          <Checkbox.Indicator />
                        </Checkbox.Control>
                        <span>{t('settings:rules.modal.actMoveTrash')}</span>
                      </Checkbox.Content>
                    </Checkbox>

                    <Checkbox isSelected={actSkipAI} onChange={setActSkipAI}>
                      <Checkbox.Content className="text-xs">
                        <Checkbox.Control>
                          <Checkbox.Indicator />
                        </Checkbox.Control>
                        <span>{t('settings:rules.modal.actSkipAI')}</span>
                      </Checkbox.Content>
                    </Checkbox>
                  </div>

                  <div className="space-y-2 border-t border-border/70 pt-2.5">
                    <Checkbox isSelected={actAddLabel} onChange={setActAddLabel}>
                      <Checkbox.Content className="text-xs">
                        <Checkbox.Control>
                          <Checkbox.Indicator />
                        </Checkbox.Control>
                        <span>{t('settings:rules.modal.actAddLabel')}</span>
                      </Checkbox.Content>
                    </Checkbox>

                    {actAddLabel && (
                      <div className="space-y-1.5 pl-6">
                        <Input
                          fullWidth
                          variant="primary"
                          value={actLabelValue}
                          onChange={(e) => setActLabelValue(e.target.value)}
                          placeholder={t('settings:rules.modal.actLabelPlaceholder')}
                        />
                        {labels.length > 0 && (
                          <div className="flex flex-wrap gap-1">
                            {labels.map((lb) => (
                              <button
                                key={lb.id}
                                type="button"
                                onClick={() => setActLabelValue(lb.name)}
                                className={cn(
                                  'inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] transition-colors',
                                  actLabelValue === lb.name
                                    ? 'border-accent bg-accent/15 text-accent'
                                    : 'border-border bg-surface text-muted hover:text-foreground',
                                )}
                              >
                                <span className="size-2 rounded-full" style={{ backgroundColor: lb.color_hex }} />
                                {lb.name}
                              </button>
                            ))}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                </div>

                <div className="flex items-center justify-between pt-1">
                  <Switch size="sm" isSelected={enabled} onChange={setEnabled}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                      <HeroLabel className="text-xs text-muted">
                        {t('settings:rules.modal.enableOnSave')}
                      </HeroLabel>
                    </Switch.Content>
                  </Switch>

                  <div className="flex items-center gap-2">
                    <Button size="sm" variant="tertiary" onPress={() => setModalOpen(false)}>
                      {t('common:cancel')}
                    </Button>
                    <Button size="sm" variant="primary" isPending={savingRule} onPress={() => void handleSaveRule()}>
                      {savingRule ? <Spinner size="sm" color="current" /> : <FloppyDisk className="size-3.5" />}
                      {t('settings:rules.modal.saveRule')}
                    </Button>
                  </div>
                </div>
              </div>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>

      <AlertDialog.Backdrop
        isOpen={!!confirmDeleteRule}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !deletingRule) setConfirmDeleteRule(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('settings:rules.deleteTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {confirmDeleteRule &&
                t('settings:rules.deleteDesc', { name: confirmDeleteRule.name })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={deletingRule}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deletingRule}
                onPress={() => void handleConfirmDeleteRule()}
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
