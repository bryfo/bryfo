import { type ChangeEvent, type ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import { isPlainEnterSubmit } from '@/lib/ime';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowDownToLine,
  ArrowUpFromLine,
  CircleCheck,
  FloppyDisk,
  Flask,
  Gear,
  Magnifier,
  Pencil,
  Plus,
  Shield,
  ShieldCheck,
  Sparkles,
  TrashBin,
  Xmark,
} from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  CloseButton,
  Disclosure,
  Input,
  Label as HeroLabel,
  ListBox,
  Modal,
  Select,
  Separator,
  Spinner,
  Surface,
  Switch,
  TextArea,
  TextField,
  toast,
} from '@heroui/react';
import {
  exportPrivacyRules,
  getPrivacyConfig,
  getPrivacyStats,
  importPrivacyRules,
  testPrivacyFilter,
  updatePrivacyConfig,
  useStepUp,
  type PrivacyArchiveRetention,
  type PrivacyConfig,
  type PrivacyEmbeddingMode,
  type PrivacyHit,
  type PrivacyMode,
  type PrivacyObservabilityRetention,
  type PrivacyRule,
  type PrivacyTryItResult,
} from '@/lib/api/adminExtras';
import { cn } from '@/lib/utils';
import { useInlineStepUp } from '@/components/settings/SecuritySettingsPanel';

interface PrivacyFilterPanelProps {
  onError: (msg: string | null) => void;
}

const KIND_STYLE_META: Record<
  string,
  { chipColor: 'default' | 'accent' | 'success' | 'warning' | 'danger'; markClass: string }
> = {
  EMAIL: {
    chipColor: 'accent',
    markClass: 'bg-accent/15 text-accent border-accent/30',
  },
  PHONE: {
    chipColor: 'success',
    markClass: 'bg-success/15 text-success border-success/30',
  },
  ID_CARD: {
    chipColor: 'danger',
    markClass: 'bg-danger/15 text-danger border-danger/30',
  },
  BANK_CARD: {
    chipColor: 'danger',
    markClass: 'bg-danger/15 text-danger border-danger/30',
  },
  OTP: {
    chipColor: 'warning',
    markClass: 'bg-warning/20 text-warning border-warning/35',
  },
  SECRET: {
    chipColor: 'danger',
    markClass: 'bg-danger/15 text-danger border-danger/30',
  },
  IP: {
    chipColor: 'default',
    markClass: 'bg-default text-foreground border-border',
  },
  CUSTOM: {
    chipColor: 'accent',
    markClass: 'bg-accent/15 text-accent border-accent/30',
  },
};

const PRESET_KINDS = ['EMAIL', 'PHONE', 'ID_CARD', 'BANK_CARD', 'OTP', 'SECRET', 'IP', 'CUSTOM'];

function getKindStyle(kind: string) {
  return (
    KIND_STYLE_META[kind.toUpperCase()] ?? {
      chipColor: 'accent' as const,
      markClass: 'bg-accent/15 text-accent border-accent/30',
    }
  );
}

function clonePrivacyConfig(cfg: PrivacyConfig): PrivacyConfig {
  return {
    ...cfg,
    scopes: { ...cfg.scopes },
    allowlist: [...(cfg.allowlist ?? [])],
    rules: (cfg.rules ?? []).map((r) => ({ ...r })),
  };
}

function renderHighlightedText(text: string, hits: PrivacyHit[]): ReactNode {
  if (!hits.length) {
    return <span className="whitespace-pre-wrap break-words">{text}</span>;
  }
  const runes = Array.from(text);
  const sorted = hits.toSorted((a, b) => a.start - b.start);
  const parts: ReactNode[] = [];
  let cursor = 0;

  sorted.forEach((hit, idx) => {
    const start = Math.max(cursor, Math.min(hit.start, runes.length));
    const end = Math.max(start, Math.min(hit.end, runes.length));
    if (start > cursor) {
      parts.push(
        <span key={`t-${idx}-${cursor}`} className="whitespace-pre-wrap break-words">
          {runes.slice(cursor, start).join('')}
        </span>,
      );
    }
    if (end > start) {
      const style = getKindStyle(hit.kind);
      parts.push(
        <mark
          key={`h-${idx}-${start}`}
          title={`${hit.rule_name} (${hit.kind}) → ${hit.surrogate}`}
          className={cn(
            'rounded-md border px-1 py-0.5 font-mono text-[11px] font-medium whitespace-pre-wrap break-all',
            style.markClass,
          )}
        >
          {runes.slice(start, end).join('')}
        </mark>,
      );
    }
    cursor = end;
  });

  if (cursor < runes.length) {
    parts.push(
      <span key={`tail-${cursor}`} className="whitespace-pre-wrap break-words">
        {runes.slice(cursor).join('')}
      </span>,
    );
  }
  return parts;
}

export function PrivacyFilterPanel({ onError }: PrivacyFilterPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const adminStepUp = useStepUp();
  const inlineStepUp = useInlineStepUp();
  const runWithStepUp = adminStepUp.hasStepUpProvider
    ? adminStepUp.runWithStepUp
    : inlineStepUp.runWithStepUp;
  const stepUpElement = adminStepUp.hasStepUpProvider ? null : inlineStepUp.stepUpElement;

  const configQuery = useQuery({
    queryKey: ['admin', 'privacy', 'config'],
    queryFn: getPrivacyConfig,
  });

  const statsQuery = useQuery({
    queryKey: ['admin', 'privacy', 'stats', 30],
    queryFn: () => getPrivacyStats(30),
  });

  const [draft, setDraft] = useState<PrivacyConfig | null>(null);
  const [saving, setSaving] = useState(false);
  const [saveNotice, setSaveNotice] = useState<string | null>(null);
  const [advancedOpen, setAdvancedOpen] = useState(false);

  const [allowInput, setAllowInput] = useState('');

  const [ruleSearch, setRuleSearch] = useState('');
  const [sourceFilter, setSourceFilter] = useState<'all' | 'builtin' | 'custom'>('all');
  const [kindFilter, setKindFilter] = useState<string>('ALL');

  const [ruleModalOpen, setRuleModalOpen] = useState(false);
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);
  const [ruleName, setRuleName] = useState('');
  const [ruleKind, setRuleKind] = useState('CUSTOM');
  const [rulePattern, setRulePattern] = useState('');
  const [ruleHighRisk, setRuleHighRisk] = useState(false);
  const [ruleEnabled, setRuleEnabled] = useState(true);
  const [ruleFormErr, setRuleFormErr] = useState<string | null>(null);

  const [importModalOpen, setImportModalOpen] = useState(false);
  const [importMode, setImportMode] = useState<'merge' | 'replace'>('merge');
  const [importText, setImportText] = useState('');
  const [importing, setImporting] = useState(false);
  const [importErr, setImportErr] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const [testText, setTestText] = useState(() => t('settings:privacyFilter.tryIt.sampleEmailText'));
  const [testedTextSnapshot, setTestedTextSnapshot] = useState('');
  const [testHighRiskOnly, setTestHighRiskOnly] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<PrivacyTryItResult | null>(null);
  const [testErr, setTestErr] = useState<string | null>(null);

  useEffect(() => {
    if (configQuery.data?.config) {
      setDraft(clonePrivacyConfig(configQuery.data.config));
    }
  }, [configQuery.data]);

  const isDirty = useMemo(() => {
    if (!draft || !configQuery.data?.config) return false;
    return JSON.stringify(draft) !== JSON.stringify(configQuery.data.config);
  }, [draft, configQuery.data]);

  const availableKinds = useMemo(() => {
    const set = new Set<string>(PRESET_KINDS);
    for (const r of draft?.rules ?? []) {
      if (r.kind) set.add(r.kind.toUpperCase());
    }
    return Array.from(set);
  }, [draft?.rules]);

  const filteredRules = useMemo(() => {
    if (!draft) return [];
    const q = ruleSearch.trim().toLowerCase();
    return draft.rules.filter((r) => {
      if (sourceFilter === 'builtin' && !r.builtin) return false;
      if (sourceFilter === 'custom' && r.builtin) return false;
      if (kindFilter !== 'ALL' && r.kind.toUpperCase() !== kindFilter) return false;
      if (q) {
        const hay = `${r.name} ${r.id} ${r.kind} ${r.pattern}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [draft, ruleSearch, sourceFilter, kindFilter]);

  function kindLabel(kind: string): string {
    return t(`settings:privacyFilter.kinds.${kind.toUpperCase()}`, {
      defaultValue: kind || t('settings:privacyFilter.kinds.CUSTOM'),
    });
  }

  function featureLabel(feat: string): string {
    return t(`settings:privacyFilter.features.${feat}`, { defaultValue: feat });
  }

  function updateDraft(updater: (prev: PrivacyConfig) => PrivacyConfig) {
    setSaveNotice(null);
    setDraft((prev) => (prev ? updater(prev) : prev));
  }

  function handleAddAllowlist() {
    const val = allowInput.trim();
    if (!val || !draft) return;
    if (draft.allowlist.some((item) => item.toLowerCase() === val.toLowerCase())) {
      setAllowInput('');
      return;
    }
    updateDraft((prev) => ({ ...prev, allowlist: [...prev.allowlist, val] }));
    setAllowInput('');
  }

  function handleRemoveAllowlist(target: string) {
    updateDraft((prev) => ({
      ...prev,
      allowlist: prev.allowlist.filter((item) => item !== target),
    }));
  }

  function openNewRuleModal() {
    setEditingRuleId(null);
    setRuleName('');
    setRuleKind('CUSTOM');
    setRulePattern('');
    setRuleHighRisk(false);
    setRuleEnabled(true);
    setRuleFormErr(null);
    setRuleModalOpen(true);
  }

  function openEditRuleModal(rule: PrivacyRule) {
    setEditingRuleId(rule.id);
    setRuleName(rule.name);
    setRuleKind(rule.kind || 'CUSTOM');
    setRulePattern(rule.pattern);
    setRuleHighRisk(rule.high_risk);
    setRuleEnabled(rule.enabled);
    setRuleFormErr(null);
    setRuleModalOpen(true);
  }

  function handleSaveCustomRule() {
    const trimmedName = ruleName.trim();
    const trimmedPattern = rulePattern.trim();
    const normalizedKind = (ruleKind.trim() || 'CUSTOM').toUpperCase().replace(/[^A-Z0-9_]/g, '_');

    if (!trimmedName) {
      setRuleFormErr(t('settings:privacyFilter.ruleModal.nameRequired'));
      return;
    }
    if (!trimmedPattern) {
      setRuleFormErr(t('settings:privacyFilter.ruleModal.patternRequired'));
      return;
    }
    try {
      const re = new RegExp(trimmedPattern);
      if (re.test('')) {
        setRuleFormErr(t('settings:privacyFilter.ruleModal.emptyMatchErr'));
        return;
      }
    } catch {
      // Go RE2 flags like (?i) are validated on backend
    }

    const nextRule: PrivacyRule = {
      id: editingRuleId ?? `custom_${Date.now().toString(36)}`,
      name: trimmedName,
      kind: normalizedKind || 'CUSTOM',
      pattern: trimmedPattern,
      builtin: false,
      enabled: ruleEnabled,
      high_risk: ruleHighRisk,
    };

    updateDraft((prev) => {
      const exists = prev.rules.some((r) => r.id === nextRule.id);
      return {
        ...prev,
        rules: exists ? prev.rules.map((r) => (r.id === nextRule.id ? nextRule : r)) : [...prev.rules, nextRule],
      };
    });
    setRuleModalOpen(false);
    toast.success(
      editingRuleId
        ? t('settings:privacyFilter.ruleModal.updatedToast')
        : t('settings:privacyFilter.ruleModal.addedToast'),
    );
  }

  function handleDeleteCustomRule(id: string) {
    updateDraft((prev) => ({
      ...prev,
      rules: prev.rules.filter((r) => r.id !== id),
    }));
  }

  async function handleExportRules() {
    onError(null);
    try {
      const exported = await exportPrivacyRules(false);
      const blob = new Blob([JSON.stringify(exported, null, 2)], { type: 'application/json;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'bryfo-privacy-rules.json';
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      toast.success(t('settings:privacyFilter.export.success', { count: exported.rules.length }));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:privacyFilter.export.failed'));
    }
  }

  async function handleImportFileChange(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    try {
      const content = await file.text();
      setImportText(content);
      setImportErr(null);
    } catch {
      setImportErr(t('settings:privacyFilter.importModal.readFileErr'));
    } finally {
      e.target.value = '';
    }
  }

  async function handleConfirmImport() {
    setImportErr(null);
    let parsed: { rules?: PrivacyRule[]; allowlist?: string[] };
    try {
      parsed = JSON.parse(importText) as { rules?: PrivacyRule[]; allowlist?: string[] };
    } catch {
      setImportErr(t('settings:privacyFilter.importModal.invalidJson'));
      return;
    }
    if (!Array.isArray(parsed.rules) || parsed.rules.length === 0) {
      setImportErr(t('settings:privacyFilter.importModal.missingRules'));
      return;
    }
    setImporting(true);
    try {
      const res = await runWithStepUp(() =>
        importPrivacyRules({
          rules: parsed.rules!,
          allowlist: Array.isArray(parsed.allowlist) ? parsed.allowlist : undefined,
          mode: importMode,
        }),
      );
      if (!res) return;
      setDraft(clonePrivacyConfig(res.config));
      await qc.invalidateQueries({ queryKey: ['admin', 'privacy', 'config'] });
      setImportModalOpen(false);
      setImportText('');
      toast.success(t('settings:privacyFilter.importModal.importedToast', { count: res.imported }));
    } catch (err) {
      setImportErr(err instanceof Error ? err.message : t('settings:privacyFilter.importModal.importFailed'));
    } finally {
      setImporting(false);
    }
  }

  async function handleRunTest() {
    if (!draft) return;
    setTesting(true);
    setTestErr(null);
    try {
      const res = await testPrivacyFilter({
        text: testText,
        config: draft,
        high_risk_only: testHighRiskOnly,
      });
      setTestResult(res);
      setTestedTextSnapshot(testText);
    } catch (err) {
      setTestErr(err instanceof Error ? err.message : t('settings:privacyFilter.tryIt.testFailed'));
    } finally {
      setTesting(false);
    }
  }

  async function handleSaveConfig() {
    if (!draft) return;
    setSaving(true);
    setSaveNotice(null);
    onError(null);
    try {
      const res = await runWithStepUp(() =>
        updatePrivacyConfig({
          enabled: draft.enabled,
          mode: draft.mode,
          apply_to_upstream: draft.apply_to_upstream,
          observability_retention: draft.observability_retention,
          archive_retention: draft.archive_retention,
          scopes: {
            chat: draft.scopes.chat,
            classify: draft.scopes.classify,
            embedding_mode: draft.scopes.embedding_mode,
          },
          allowlist: draft.allowlist,
          rules: draft.rules,
          ner_endpoint: draft.ner_endpoint,
        }),
      );
      if (!res) return;
      setDraft(clonePrivacyConfig(res.config));
      await qc.invalidateQueries({ queryKey: ['admin', 'privacy', 'config'] });
      setSaveNotice(t('settings:privacyFilter.saveBar.savedNotice'));
      toast.success(t('settings:privacyFilter.saveBar.savedToast'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:privacyFilter.saveBar.saveFailed'));
    } finally {
      setSaving(false);
    }
  }

  if (configQuery.isLoading || !draft) {
    return (
      <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted">
        <Spinner size="sm" />
        {t('settings:privacyFilter.loading')}
      </div>
    );
  }

  if (configQuery.isError) {
    return (
      <Alert status="danger">
        <Alert.Indicator />
        <Alert.Content>
          <Alert.Title>{t('settings:privacyFilter.loadFailedTitle')}</Alert.Title>
          <Alert.Description>
            {configQuery.error instanceof Error
              ? configQuery.error.message
              : t('settings:privacyFilter.loadFailedFallback')}
          </Alert.Description>
        </Alert.Content>
      </Alert>
    );
  }

  const stats = statsQuery.data;
  const statsKindEntries = Object.entries(stats?.by_kind ?? {}).sort((a, b) => b[1] - a[1]);
  const statsFeatureEntries = Object.entries(stats?.by_feature ?? {}).sort((a, b) => b[1] - a[1]);

  return (
    <div className="space-y-4 text-xs">
      {stepUpElement}

      {/* 1. Header master switch & scopes */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-4">
        <div className="flex items-start justify-between gap-3">
          <div className="flex min-w-0 flex-1 items-start gap-2.5">
            <div className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-xl bg-accent/12 text-accent">
              <ShieldCheck className="size-4" />
            </div>
            <div className="space-y-0.5">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-semibold text-foreground">
                  {t('settings:privacyFilter.headerTitle')}
                </span>
                <Chip size="sm" variant="soft" color={draft.enabled ? 'success' : 'default'}>
                  {draft.enabled
                    ? t('settings:privacyFilter.statusProtected')
                    : t('settings:privacyFilter.statusDisabled')}
                </Chip>
                {isDirty && (
                  <Chip size="sm" variant="soft" color="warning">
                    {t('settings:privacyFilter.unsavedChanges')}
                  </Chip>
                )}
              </div>
              <p className="text-muted">{t('settings:privacyFilter.headerDesc')}</p>
            </div>
          </div>

          <Switch
            aria-label={t('settings:privacyFilter.enableAria')}
            isSelected={draft.enabled}
            onChange={(val) => updateDraft((prev) => ({ ...prev, enabled: val }))}
          >
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
            </Switch.Content>
          </Switch>
        </div>

        <Separator />

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div className="flex items-center justify-between gap-2 rounded-xl border border-border/70 bg-surface p-3">
            <div className="min-w-0">
              <div className="font-medium text-foreground">{t('settings:privacyFilter.scopes.chatTitle')}</div>
              <div className="mt-0.5 text-[11px] text-muted">{t('settings:privacyFilter.scopes.chatDesc')}</div>
            </div>
            <Switch
              size="sm"
              aria-label={t('settings:privacyFilter.scopes.chatAria')}
              isSelected={draft.scopes.chat}
              onChange={(val) =>
                updateDraft((prev) => ({ ...prev, scopes: { ...prev.scopes, chat: val } }))
              }
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
              </Switch.Content>
            </Switch>
          </div>

          <div className="flex items-center justify-between gap-2 rounded-xl border border-border/70 bg-surface p-3">
            <div className="min-w-0">
              <div className="font-medium text-foreground">
                {t('settings:privacyFilter.scopes.classifyTitle')}
              </div>
              <div className="mt-0.5 text-[11px] text-muted">
                {t('settings:privacyFilter.scopes.classifyDesc')}
              </div>
            </div>
            <Switch
              size="sm"
              aria-label={t('settings:privacyFilter.scopes.classifyAria')}
              isSelected={draft.scopes.classify}
              onChange={(val) =>
                updateDraft((prev) => ({ ...prev, scopes: { ...prev.scopes, classify: val } }))
              }
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
              </Switch.Content>
            </Switch>
          </div>

          <div className="rounded-xl border border-border/70 bg-surface p-2.5">
            <Select
              fullWidth
              variant="secondary"
              value={draft.scopes.embedding_mode}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) {
                  updateDraft((prev) => ({
                    ...prev,
                    scopes: { ...prev.scopes, embedding_mode: String(k) as PrivacyEmbeddingMode },
                  }));
                }
              }}
            >
              <HeroLabel className="text-[11px] font-medium text-muted">
                {t('settings:privacyFilter.scopes.embLabel')}
              </HeroLabel>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="high_risk_only" textValue={t('settings:privacyFilter.scopes.embHighRisk')}>
                    <HeroLabel>{t('settings:privacyFilter.scopes.embHighRisk')}</HeroLabel>
                  </ListBox.Item>
                  <ListBox.Item id="full" textValue={t('settings:privacyFilter.scopes.embFull')}>
                    <HeroLabel>{t('settings:privacyFilter.scopes.embFull')}</HeroLabel>
                  </ListBox.Item>
                  <ListBox.Item id="off" textValue={t('settings:privacyFilter.scopes.embOff')}>
                    <HeroLabel>{t('settings:privacyFilter.scopes.embOff')}</HeroLabel>
                  </ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>
          </div>
        </div>
      </Surface>

      {/* 2. Replacement mode cards */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div>
          <div className="font-semibold text-foreground">{t('settings:privacyFilter.modes.title')}</div>
          <p className="mt-0.5 text-muted">{t('settings:privacyFilter.modes.desc')}</p>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <button
            type="button"
            onClick={() => updateDraft((prev) => ({ ...prev, mode: 'obfuscate' as PrivacyMode }))}
            className={cn(
              'group flex cursor-pointer flex-col gap-3 rounded-2xl border p-3.5 text-left transition-all',
              draft.mode === 'obfuscate'
                ? 'border-accent bg-accent/5 ring-2 ring-accent/20'
                : 'border-border bg-surface hover:border-foreground/25',
            )}
          >
            <div className="flex items-start justify-between gap-2">
              <div className="space-y-0.5">
                <div className="flex items-center gap-2">
                  <span className="text-sm font-semibold text-foreground">
                    {t('settings:privacyFilter.modes.obfuscateTitle')}
                  </span>
                  <Chip size="sm" variant="soft" color="accent">
                    {t('settings:privacyFilter.modes.obfuscateBadge')}
                  </Chip>
                </div>
                <p className="text-[11px] text-muted">{t('settings:privacyFilter.modes.obfuscateDesc')}</p>
              </div>
              <span
                className={cn(
                  'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border transition-colors',
                  draft.mode === 'obfuscate' ? 'border-accent bg-accent' : 'border-muted/50 bg-transparent',
                )}
              >
                {draft.mode === 'obfuscate' && <span className="size-1.5 rounded-full bg-white" />}
              </span>
            </div>

            <div className="space-y-1.5 rounded-xl bg-background/80 p-2.5 font-mono text-[11px]">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[11px] text-muted">EMAIL</span>
                <span className="truncate rounded-md bg-accent/15 px-1.5 py-0.5 text-accent">
                  cgbpn.vzzgt@corp-mail.invalid
                </span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-[11px] text-muted">PHONE</span>
                <span className="rounded-md bg-success/15 px-1.5 py-0.5 text-success">13879782196</span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-[11px] text-muted">SECRET</span>
                <span className="rounded-md bg-danger/15 px-1.5 py-0.5 text-danger">ghp_Wz1x6M6j...</span>
              </div>
            </div>
          </button>

          <button
            type="button"
            onClick={() => updateDraft((prev) => ({ ...prev, mode: 'placeholder' as PrivacyMode }))}
            className={cn(
              'group flex cursor-pointer flex-col gap-3 rounded-2xl border p-3.5 text-left transition-all',
              draft.mode === 'placeholder'
                ? 'border-accent bg-accent/5 ring-2 ring-accent/20'
                : 'border-border bg-surface hover:border-foreground/25',
            )}
          >
            <div className="flex items-start justify-between gap-2">
              <div className="space-y-0.5">
                <div className="flex items-center gap-2">
                  <span className="text-sm font-semibold text-foreground">
                    {t('settings:privacyFilter.modes.placeholderTitle')}
                  </span>
                  <Chip size="sm" variant="soft">
                    {t('settings:privacyFilter.modes.placeholderBadge')}
                  </Chip>
                </div>
                <p className="text-[11px] text-muted">{t('settings:privacyFilter.modes.placeholderDesc')}</p>
              </div>
              <span
                className={cn(
                  'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border transition-colors',
                  draft.mode === 'placeholder' ? 'border-accent bg-accent' : 'border-muted/50 bg-transparent',
                )}
              >
                {draft.mode === 'placeholder' && <span className="size-1.5 rounded-full bg-white" />}
              </span>
            </div>

            <div className="flex flex-wrap gap-1.5 rounded-xl bg-background/80 p-2.5 font-mono text-[11px]">
              <span className="rounded-full border border-accent/30 bg-accent/12 px-2 py-0.5 text-accent">
                {'{{EMAIL_tpwa5g4h}}'}
              </span>
              <span className="rounded-full border border-success/30 bg-success/12 px-2 py-0.5 text-success">
                {'{{PHONE_gfcv75kc}}'}
              </span>
              <span className="rounded-full border border-danger/30 bg-danger/12 px-2 py-0.5 text-danger">
                {'{{SECRET_tkv62qwn}}'}
              </span>
            </div>
          </button>
        </div>
      </Surface>

      {/* 3. Masking & Retention policies */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="font-semibold text-foreground">{t('settings:privacyFilter.options.title')}</div>

        <div className="flex items-center justify-between gap-3 rounded-xl border border-border/70 bg-surface p-3">
          <div>
            <div className="font-medium text-foreground">{t('settings:privacyFilter.options.upstreamTitle')}</div>
            <div className="mt-0.5 text-[11px] text-muted">{t('settings:privacyFilter.options.upstreamDesc')}</div>
          </div>
          <Switch
            size="sm"
            aria-label={t('settings:privacyFilter.options.upstreamAria')}
            isSelected={draft.apply_to_upstream}
            onChange={(val) => updateDraft((prev) => ({ ...prev, apply_to_upstream: val }))}
          >
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
            </Switch.Content>
          </Switch>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Select
            fullWidth
            variant="primary"
            value={draft.observability_retention}
            onChange={(k) => {
              if (k != null && !Array.isArray(k)) {
                updateDraft((prev) => ({
                  ...prev,
                  observability_retention: String(k) as PrivacyObservabilityRetention,
                }));
              }
            }}
          >
            <HeroLabel className="text-xs">{t('settings:privacyFilter.options.obsLabel')}</HeroLabel>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                <ListBox.Item id="surrogate" textValue={t('settings:privacyFilter.options.obsSurrogateText')}>
                  <HeroLabel>{t('settings:privacyFilter.options.obsSurrogate')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="redact" textValue={t('settings:privacyFilter.options.obsRedactText')}>
                  <HeroLabel>{t('settings:privacyFilter.options.obsRedact')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="original" textValue={t('settings:privacyFilter.options.obsOriginalText')}>
                  <HeroLabel>{t('settings:privacyFilter.options.obsOriginal')}</HeroLabel>
                </ListBox.Item>
              </ListBox>
            </Select.Popover>
          </Select>

          <Select
            fullWidth
            variant="primary"
            value={draft.archive_retention}
            onChange={(k) => {
              if (k != null && !Array.isArray(k)) {
                updateDraft((prev) => ({
                  ...prev,
                  archive_retention: String(k) as PrivacyArchiveRetention,
                }));
              }
            }}
          >
            <HeroLabel className="text-xs">{t('settings:privacyFilter.options.archiveLabel')}</HeroLabel>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                <ListBox.Item id="original" textValue={t('settings:privacyFilter.options.archiveOriginalText')}>
                  <HeroLabel>{t('settings:privacyFilter.options.archiveOriginal')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="surrogate" textValue={t('settings:privacyFilter.options.archiveSurrogateText')}>
                  <HeroLabel>{t('settings:privacyFilter.options.archiveSurrogate')}</HeroLabel>
                </ListBox.Item>
              </ListBox>
            </Select.Popover>
          </Select>
        </div>

        <Disclosure isExpanded={advancedOpen} onExpandedChange={setAdvancedOpen}>
          <Disclosure.Heading>
            <Button slot="trigger" size="sm" variant="ghost" className="px-2 text-muted hover:text-foreground">
              <Gear className="size-3.5" />
              {t('settings:privacyFilter.options.nerDisclosure')}
              <Disclosure.Indicator />
            </Button>
          </Disclosure.Heading>
          <Disclosure.Content>
            <Disclosure.Body className="mt-2 rounded-xl border border-border/70 bg-surface p-3 space-y-2">
              <TextField
                value={draft.ner_endpoint}
                onChange={(val) => updateDraft((prev) => ({ ...prev, ner_endpoint: val }))}
              >
                <HeroLabel className="text-xs">{t('settings:privacyFilter.options.nerUrlLabel')}</HeroLabel>
                <Input
                  className="font-mono text-xs"
                  placeholder={t('settings:privacyFilter.options.nerUrlPlaceholder')}
                  variant="secondary"
                />
              </TextField>
              <p className="text-[11px] text-muted">{t('settings:privacyFilter.options.nerHint')}</p>
            </Disclosure.Body>
          </Disclosure.Content>
        </Disclosure>
      </Surface>

      {/* 4. Allowlist */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div>
          <div className="font-semibold text-foreground">{t('settings:privacyFilter.allowlist.title')}</div>
          <p className="mt-0.5 text-muted">
            {t('settings:privacyFilter.allowlist.descPrefix')}{' '}
            <span className="font-mono">noreply@example.com</span>,{' '}
            <span className="font-mono">@public.org</span> {t('settings:privacyFilter.allowlist.descOr')}{' '}
            <span className="font-mono">*.docs.example.com</span>.
          </p>
        </div>

        <div className="flex items-center gap-2">
          <Input
            fullWidth
            variant="primary"
            value={allowInput}
            onChange={(e) => setAllowInput(e.target.value)}
            onKeyDown={(e) => {
              if (isPlainEnterSubmit(e)) {
                e.preventDefault();
                handleAddAllowlist();
              }
            }}
            placeholder={t('settings:privacyFilter.allowlist.inputPlaceholder')}
            className="font-mono text-xs"
          />
          <Button
            isIconOnly
            size="md"
            variant="primary"
            aria-label={t('settings:privacyFilter.allowlist.addAria')}
            isDisabled={!allowInput.trim()}
            onPress={handleAddAllowlist}
          >
            <Plus className="size-4" />
          </Button>
        </div>

        {draft.allowlist.length > 0 ? (
          <div className="flex flex-wrap gap-1.5">
            {draft.allowlist.map((entry) => (
              <span
                key={entry}
                className="inline-flex items-center gap-1.5 rounded-full border border-border bg-surface px-2.5 py-1 font-mono text-[11px] text-foreground"
              >
                <span>{entry}</span>
                <button
                  type="button"
                  aria-label={t('settings:privacyFilter.allowlist.removeAria', { entry })}
                  onClick={() => handleRemoveAllowlist(entry)}
                  className="cursor-pointer rounded-full p-0.5 text-muted transition-colors hover:bg-danger/15 hover:text-danger"
                >
                  <Xmark className="size-3" />
                </button>
              </span>
            ))}
          </div>
        ) : (
          <div className="text-[11px] text-muted">{t('settings:privacyFilter.allowlist.empty')}</div>
        )}
      </Surface>

      {/* 5. Rules Table */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="font-semibold text-foreground">
              {t('settings:privacyFilter.rulesSection.title', {
                enabled: draft.rules.filter((r) => r.enabled).length,
                total: draft.rules.length,
              })}
            </div>
            <p className="mt-0.5 text-muted">{t('settings:privacyFilter.rulesSection.desc')}</p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="sm"
              variant="secondary"
              onPress={() => {
                setImportErr(null);
                setImportModalOpen(true);
              }}
            >
              <ArrowUpFromLine className="size-3.5" />
              {t('settings:privacyFilter.rulesSection.importJson')}
            </Button>
            <Button size="sm" variant="secondary" onPress={() => void handleExportRules()}>
              <ArrowDownToLine className="size-3.5" />
              {t('settings:privacyFilter.rulesSection.exportJson')}
            </Button>
            <Button size="sm" variant="primary" onPress={openNewRuleModal}>
              <Plus className="size-3.5" />
              {t('settings:privacyFilter.rulesSection.newRule')}
            </Button>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-2 sm:grid-cols-12">
          <div className="relative sm:col-span-6">
            <Magnifier className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted" />
            <Input
              fullWidth
              variant="primary"
              value={ruleSearch}
              onChange={(e) => setRuleSearch(e.target.value)}
              placeholder={t('settings:privacyFilter.rulesSection.searchPlaceholder')}
              className="pl-8 text-xs"
            />
          </div>

          <div className="sm:col-span-3">
            <Select
              fullWidth
              aria-label={t('settings:privacyFilter.rulesSection.sourceAria')}
              variant="primary"
              value={sourceFilter}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) {
                  setSourceFilter(String(k) as 'all' | 'builtin' | 'custom');
                }
              }}
            >
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="all" textValue={t('settings:privacyFilter.rulesSection.sourceAll')}>
                    <HeroLabel>{t('settings:privacyFilter.rulesSection.sourceAll')}</HeroLabel>
                  </ListBox.Item>
                  <ListBox.Item id="builtin" textValue={t('settings:privacyFilter.rulesSection.sourceBuiltin')}>
                    <HeroLabel>{t('settings:privacyFilter.rulesSection.sourceBuiltin')}</HeroLabel>
                  </ListBox.Item>
                  <ListBox.Item id="custom" textValue={t('settings:privacyFilter.rulesSection.sourceCustom')}>
                    <HeroLabel>{t('settings:privacyFilter.rulesSection.sourceCustom')}</HeroLabel>
                  </ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>
          </div>

          <div className="sm:col-span-3">
            <Select
              fullWidth
              aria-label={t('settings:privacyFilter.rulesSection.kindAria')}
              variant="primary"
              value={kindFilter}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) {
                  setKindFilter(String(k));
                }
              }}
            >
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="ALL" textValue={t('settings:privacyFilter.rulesSection.kindAll')}>
                    <HeroLabel>{t('settings:privacyFilter.rulesSection.kindAll')}</HeroLabel>
                  </ListBox.Item>
                  {availableKinds.map((kind) => (
                    <ListBox.Item key={kind} id={kind} textValue={`${kind} ${kindLabel(kind)}`}>
                      <HeroLabel>{kind}</HeroLabel>
                    </ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
            </Select>
          </div>
        </div>

        <div className="overflow-x-auto rounded-xl border border-border bg-surface">
          <table className="w-full border-collapse text-left text-xs">
            <thead>
              <tr className="border-b border-border bg-default/40 text-[11px] text-muted">
                <th className="w-14 px-3 py-2 font-medium">{t('settings:privacyFilter.rulesSection.colEnable')}</th>
                <th className="px-3 py-2 font-medium">{t('settings:privacyFilter.rulesSection.colNamePattern')}</th>
                <th className="w-28 px-3 py-2 font-medium">{t('settings:privacyFilter.rulesSection.colKind')}</th>
                <th className="w-20 px-3 py-2 font-medium">{t('settings:privacyFilter.rulesSection.colSource')}</th>
                <th className="w-20 px-3 py-2 text-right font-medium">
                  {t('settings:privacyFilter.rulesSection.colActions')}
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/70">
              {filteredRules.map((rule) => {
                const style = getKindStyle(rule.kind);
                return (
                  <tr key={rule.id} className="transition-colors hover:bg-default/25">
                    <td className="px-3 py-2.5 align-middle">
                      <Switch
                        size="sm"
                        aria-label={t('settings:privacyFilter.rulesSection.enableRuleAria', {
                          name: rule.name,
                        })}
                        isSelected={rule.enabled}
                        onChange={(val) =>
                          updateDraft((prev) => ({
                            ...prev,
                            rules: prev.rules.map((r) => (r.id === rule.id ? { ...r, enabled: val } : r)),
                          }))
                        }
                      >
                        <Switch.Content>
                          <Switch.Control>
                            <Switch.Thumb />
                          </Switch.Control>
                        </Switch.Content>
                      </Switch>
                    </td>
                    <td className="px-3 py-2.5 align-middle">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className={cn('font-medium', rule.enabled ? 'text-foreground' : 'text-muted line-through')}>
                          {rule.name}
                        </span>
                        {rule.high_risk && (
                          <Chip size="sm" variant="soft" color="danger">
                            {t('settings:privacyFilter.rulesSection.highRiskBadge')}
                          </Chip>
                        )}
                      </div>
                      <div className="mt-0.5 max-w-md truncate font-mono text-[11px] text-muted" title={rule.pattern}>
                        {rule.id} · {rule.pattern}
                      </div>
                    </td>
                    <td className="px-3 py-2.5 align-middle">
                      <Chip size="sm" variant="soft" color={style.chipColor}>
                        {rule.kind}
                      </Chip>
                    </td>
                    <td className="px-3 py-2.5 align-middle">
                      <Chip size="sm" variant="soft" color={rule.builtin ? 'default' : 'accent'}>
                        {rule.builtin
                          ? t('settings:privacyFilter.rulesSection.sourceBuiltinChip')
                          : t('settings:privacyFilter.rulesSection.sourceCustomChip')}
                      </Chip>
                    </td>
                    <td className="px-3 py-2.5 text-right align-middle">
                      {rule.builtin ? (
                        <span className="text-[11px] text-muted">—</span>
                      ) : (
                        <div className="inline-flex items-center gap-0.5">
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('settings:privacyFilter.rulesSection.editRuleAria')}
                            onPress={() => openEditRuleModal(rule)}
                          >
                            <Pencil className="size-3.5" />
                          </Button>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('settings:privacyFilter.rulesSection.deleteRuleAria')}
                            className="text-muted hover:text-danger"
                            onPress={() => handleDeleteCustomRule(rule.id)}
                          >
                            <TrashBin className="size-3.5" />
                          </Button>
                        </div>
                      )}
                    </td>
                  </tr>
                );
              })}
              {filteredRules.length === 0 && (
                <tr>
                  <td colSpan={5} className="px-3 py-6 text-center text-muted">
                    {t('settings:privacyFilter.rulesSection.empty')}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Surface>

      {/* 6. Try It Live Sandbox */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Flask className="size-4 text-accent" />
            <div>
              <div className="font-semibold text-foreground">{t('settings:privacyFilter.tryIt.title')}</div>
              <p className="text-[11px] text-muted">{t('settings:privacyFilter.tryIt.desc')}</p>
            </div>
          </div>

          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              setTestText(t('settings:privacyFilter.tryIt.sampleEmailText'));
              setTestErr(null);
            }}
          >
            <Sparkles className="size-3.5" />
            {t('settings:privacyFilter.tryIt.fillSample')}
          </Button>
        </div>

        <TextField value={testText} onChange={setTestText}>
          <HeroLabel className="text-xs">{t('settings:privacyFilter.tryIt.textLabel')}</HeroLabel>
          <TextArea
            rows={5}
            variant="primary"
            placeholder={t('settings:privacyFilter.tryIt.textPlaceholder')}
            className="font-mono text-xs"
          />
        </TextField>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <Switch size="sm" isSelected={testHighRiskOnly} onChange={setTestHighRiskOnly}>
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <HeroLabel className="text-xs text-muted">
                {t('settings:privacyFilter.tryIt.highRiskOnly')}
              </HeroLabel>
            </Switch.Content>
          </Switch>

          <Button
            size="sm"
            variant="primary"
            isPending={testing}
            isDisabled={!testText.trim()}
            onPress={() => void handleRunTest()}
          >
            {testing ? <Spinner size="sm" color="current" /> : <Shield className="size-3.5" />}
            {t('settings:privacyFilter.tryIt.runTest')}
          </Button>
        </div>

        {testErr && (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>{testErr}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}

        {testResult && (
          <div className="space-y-3 rounded-2xl border border-border bg-surface p-3.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <Chip size="sm" variant="soft" color={testResult.hits.length > 0 ? 'accent' : 'default'}>
                  {t('settings:privacyFilter.tryIt.hitsTotal', { count: testResult.hits.length })}
                </Chip>
                {Object.entries(testResult.summary_by_kind).map(([kind, count]) => (
                  <Chip key={kind} size="sm" variant="soft" color={getKindStyle(kind).chipColor}>
                    {kind}: {count}
                  </Chip>
                ))}
              </div>
              {testResult.restored_text === testedTextSnapshot && (
                <Chip size="sm" variant="soft" color="success">
                  <CircleCheck className="size-3" />
                  {t('settings:privacyFilter.tryIt.roundtripOk')}
                </Chip>
              )}
            </div>

            <div className="space-y-1">
              <div className="text-[11px] font-medium text-muted">
                {t('settings:privacyFilter.tryIt.highlightedTitle')}
              </div>
              <div className="rounded-xl border border-border/70 bg-background/80 p-3 text-xs leading-relaxed">
                {renderHighlightedText(testedTextSnapshot, testResult.hits)}
              </div>
            </div>

            {testResult.hits.length > 0 && (
              <div className="space-y-1">
                <div className="text-[11px] font-medium text-muted">
                  {t('settings:privacyFilter.tryIt.hitsListTitle')}
                </div>
                <div className="max-h-48 overflow-y-auto rounded-xl border border-border/70">
                  <table className="w-full border-collapse text-left text-[11px]">
                    <thead>
                      <tr className="border-b border-border bg-default/40 text-muted">
                        <th className="px-2.5 py-1.5 font-medium">{t('settings:privacyFilter.tryIt.colKind')}</th>
                        <th className="px-2.5 py-1.5 font-medium">{t('settings:privacyFilter.tryIt.colRule')}</th>
                        <th className="px-2.5 py-1.5 font-medium">{t('settings:privacyFilter.tryIt.colMapping')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border/60">
                      {testResult.hits.map((hit, i) => (
                        <tr key={`${hit.rule_id}-${hit.start}-${i}`}>
                          <td className="px-2.5 py-1.5 align-top">
                            <Chip size="sm" variant="soft" color={getKindStyle(hit.kind).chipColor}>
                              {hit.kind}
                            </Chip>
                          </td>
                          <td className="px-2.5 py-1.5 align-top text-muted">{hit.rule_name}</td>
                          <td className="px-2.5 py-1.5 align-top font-mono">
                            <span className="break-all text-danger">{hit.original}</span>
                            <span className="mx-1.5 text-muted">→</span>
                            <span className="break-all text-success">{hit.surrogate}</span>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <div className="flex items-center justify-between text-[11px] font-medium text-foreground">
                  <span>{t('settings:privacyFilter.tryIt.upstreamTitle')}</span>
                  <span className="text-muted">
                    {draft.mode === 'obfuscate'
                      ? t('settings:privacyFilter.tryIt.modeObfuscate')
                      : t('settings:privacyFilter.tryIt.modePlaceholder')}
                  </span>
                </div>
                <pre className="max-h-56 overflow-auto rounded-xl border border-border/70 bg-background/80 p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-words text-foreground">
                  {testResult.masked_text}
                </pre>
              </div>
              <div className="space-y-1">
                <div className="flex items-center justify-between text-[11px] font-medium text-foreground">
                  <span>{t('settings:privacyFilter.tryIt.restoredTitle')}</span>
                  <span className="text-success">{t('settings:privacyFilter.tryIt.autoRestored')}</span>
                </div>
                <pre className="max-h-56 overflow-auto rounded-xl border border-border/70 bg-background/80 p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-words text-foreground">
                  {testResult.restored_text}
                </pre>
              </div>
            </div>
          </div>
        )}
      </Surface>

      {/* 7. 30-day statistics */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="font-semibold text-foreground">{t('settings:privacyFilter.stats.title')}</div>
          <span className="font-mono text-[11px] text-muted">
            {t('settings:privacyFilter.stats.totalPrefix')}{' '}
            <strong className="text-foreground">{stats?.total_hits ?? 0}</strong>{' '}
            {t('settings:privacyFilter.stats.totalUnit')}
          </span>
        </div>

        {statsKindEntries.length > 0 ? (
          <div className="space-y-2">
            <div className="flex flex-wrap gap-1.5">
              {statsKindEntries.map(([kind, count]) => (
                <Chip key={kind} size="sm" variant="soft" color={getKindStyle(kind).chipColor}>
                  {kindLabel(kind)} ({kind}): {count}
                </Chip>
              ))}
            </div>
            {statsFeatureEntries.length > 0 && (
              <div className="flex flex-wrap items-center gap-3 text-[11px] text-muted">
                <span>{t('settings:privacyFilter.stats.byFeatureLabel')}</span>
                {statsFeatureEntries.map(([feat, count]) => (
                  <span key={feat}>
                    {featureLabel(feat)}{' '}
                    <strong className="font-mono text-foreground">{count}</strong>
                  </span>
                ))}
              </div>
            )}
          </div>
        ) : (
          <div className="text-[11px] text-muted">{t('settings:privacyFilter.stats.empty')}</div>
        )}
      </Surface>

      {/* 8. Explicit Save Bar */}
      {saveNotice && (
        <Alert status="success">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{saveNotice}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2 rounded-2xl border border-border bg-surface px-4 py-3">
        <div className="text-[11px] text-muted">
          {isDirty ? t('settings:privacyFilter.saveBar.dirtyHint') : t('settings:privacyFilter.saveBar.syncedHint')}
        </div>
        <div className="flex items-center gap-2">
          {isDirty && configQuery.data?.config && (
            <Button
              size="sm"
              variant="tertiary"
              onPress={() => {
                setDraft(clonePrivacyConfig(configQuery.data.config));
                setSaveNotice(null);
              }}
            >
              {t('settings:privacyFilter.saveBar.discardChanges')}
            </Button>
          )}
          <Button size="sm" variant="primary" isPending={saving} onPress={() => void handleSaveConfig()}>
            {saving ? <Spinner size="sm" color="current" /> : <FloppyDisk className="size-3.5" />}
            {t('settings:privacyFilter.saveBar.saveButton')}
          </Button>
        </div>
      </div>

      {/* Custom Rule Modal */}
      <Modal.Backdrop isOpen={ruleModalOpen} variant="opaque" onOpenChange={setRuleModalOpen}>
        <Modal.Container size="md">
          <Modal.Dialog
            aria-label={
              editingRuleId
                ? t('settings:privacyFilter.ruleModal.editTitle')
                : t('settings:privacyFilter.ruleModal.createTitle')
            }
            className="p-0"
          >
            <div className="flex items-center justify-between border-b border-border px-5 py-3.5">
              <h4 className="text-sm font-semibold text-foreground">
                {editingRuleId
                  ? t('settings:privacyFilter.ruleModal.editTitle')
                  : t('settings:privacyFilter.ruleModal.createTitle')}
              </h4>
              <CloseButton onPress={() => setRuleModalOpen(false)} />
            </div>

              <div className="space-y-3 p-5 text-xs">
                {ruleFormErr && (
                  <Alert status="danger">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description>{ruleFormErr}</Alert.Description>
                    </Alert.Content>
                  </Alert>
                )}

                <TextField value={ruleName} onChange={setRuleName}>
                  <HeroLabel className="text-xs">{t('settings:privacyFilter.ruleModal.nameLabel')}</HeroLabel>
                  <Input
                    placeholder={t('settings:privacyFilter.ruleModal.namePlaceholder')}
                    variant="primary"
                  />
                </TextField>

                <div className="space-y-1.5">
                  <TextField value={ruleKind} onChange={setRuleKind}>
                    <HeroLabel className="text-xs">{t('settings:privacyFilter.ruleModal.kindLabel')}</HeroLabel>
                    <Input className="font-mono" placeholder="CUSTOM" variant="primary" />
                  </TextField>
                  <div className="flex flex-wrap gap-1">
                    {PRESET_KINDS.map((k) => (
                      <button
                        key={k}
                        type="button"
                        onClick={() => setRuleKind(k)}
                        className={cn(
                          'cursor-pointer rounded-lg border px-2 py-0.5 font-mono text-[11px] transition-colors',
                          ruleKind.toUpperCase() === k
                            ? 'border-accent bg-accent/15 text-accent'
                            : 'border-border bg-default/40 text-muted hover:text-foreground',
                        )}
                      >
                        {k}
                      </button>
                    ))}
                  </div>
                </div>

                <TextField value={rulePattern} onChange={setRulePattern}>
                  <HeroLabel className="text-xs">{t('settings:privacyFilter.ruleModal.patternLabel')}</HeroLabel>
                  <Input
                    className="font-mono"
                    placeholder={t('settings:privacyFilter.ruleModal.patternPlaceholder')}
                    variant="primary"
                  />
                </TextField>

                <div className="flex flex-col gap-2.5 rounded-xl border border-border bg-default/30 p-3">
                  <Switch size="sm" isSelected={ruleHighRisk} onChange={setRuleHighRisk}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                      <HeroLabel className="text-xs text-foreground">
                        {t('settings:privacyFilter.ruleModal.highRiskSwitch')}
                      </HeroLabel>
                    </Switch.Content>
                  </Switch>

                  <Switch size="sm" isSelected={ruleEnabled} onChange={setRuleEnabled}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                      <HeroLabel className="text-xs text-foreground">
                        {t('settings:privacyFilter.ruleModal.enabledSwitch')}
                      </HeroLabel>
                    </Switch.Content>
                  </Switch>
                </div>

                <div className="flex justify-end gap-2 pt-2">
                  <Button size="sm" variant="tertiary" onPress={() => setRuleModalOpen(false)}>
                    {t('common:cancel')}
                  </Button>
                <Button size="sm" variant="primary" onPress={handleSaveCustomRule}>
                  {t('common:confirm')}
                </Button>
              </div>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Import Rules JSON Modal */}
      <Modal.Backdrop isOpen={importModalOpen} variant="opaque" onOpenChange={setImportModalOpen}>
        <Modal.Container size="md">
          <Modal.Dialog aria-label={t('settings:privacyFilter.importModal.title')} className="p-0">
            <div className="flex items-center justify-between border-b border-border px-5 py-3.5">
              <h4 className="text-sm font-semibold text-foreground">
                {t('settings:privacyFilter.importModal.title')}
              </h4>
              <CloseButton onPress={() => setImportModalOpen(false)} />
            </div>

            <div className="space-y-3 p-5 text-xs">
              {importErr && (
                <Alert status="danger">
                  <Alert.Indicator />
                  <Alert.Content>
                    <Alert.Description>{importErr}</Alert.Description>
                  </Alert.Content>
                </Alert>
              )}

                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Select
                    className="w-56"
                    variant="primary"
                    value={importMode}
                    onChange={(k) => {
                      if (k != null && !Array.isArray(k)) {
                        setImportMode(String(k) as 'merge' | 'replace');
                      }
                    }}
                  >
                    <HeroLabel className="text-xs">{t('settings:privacyFilter.importModal.modeLabel')}</HeroLabel>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        <ListBox.Item id="merge" textValue={t('settings:privacyFilter.importModal.modeMergeText')}>
                          <HeroLabel>{t('settings:privacyFilter.importModal.modeMerge')}</HeroLabel>
                        </ListBox.Item>
                        <ListBox.Item id="replace" textValue={t('settings:privacyFilter.importModal.modeReplaceText')}>
                          <HeroLabel>{t('settings:privacyFilter.importModal.modeReplace')}</HeroLabel>
                        </ListBox.Item>
                      </ListBox>
                    </Select.Popover>
                  </Select>

                  <div className="pt-4">
                    <input
                      ref={fileInputRef}
                      type="file"
                      accept=".json,application/json"
                      className="hidden"
                      onChange={(e) => void handleImportFileChange(e)}
                    />
                    <Button size="sm" variant="secondary" onPress={() => fileInputRef.current?.click()}>
                      <ArrowUpFromLine className="size-3.5" />
                      {t('settings:privacyFilter.importModal.pickFile')}
                    </Button>
                  </div>
                </div>

                <TextField value={importText} onChange={setImportText}>
                  <HeroLabel className="text-xs">{t('settings:privacyFilter.importModal.jsonLabel')}</HeroLabel>
                  <TextArea
                    rows={7}
                    variant="primary"
                    placeholder={t('settings:privacyFilter.importModal.jsonPlaceholder')}
                    className="font-mono text-[11px]"
                  />
                </TextField>

                <div className="flex justify-end gap-2 pt-1">
                  <Button size="sm" variant="tertiary" onPress={() => setImportModalOpen(false)}>
                    {t('common:cancel')}
                  </Button>
                  <Button
                    size="sm"
                    variant="primary"
                    isPending={importing}
                    isDisabled={!importText.trim()}
                    onPress={() => void handleConfirmImport()}
                  >
                    {importing ? <Spinner size="sm" color="current" /> : <ArrowUpFromLine className="size-3.5" />}
                    {t('settings:privacyFilter.importModal.importSave')}
                  </Button>
                </div>
              </div>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
    </div>
  );
}
