import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowUpRightFromSquare, CircleCheck, CreditCard, Flask, Plus, Shield, Sparkles, TrashBin } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  Disclosure,
  Input,
  Label,
  ListBox,
  Select,
  Spinner,
  Surface,
  Switch,
  TextArea,
  TextField,
  toast,
} from '@heroui/react';
import { apiRequest } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { PrivacyTryItResult } from '@/lib/api/types';
import { commercialApi, type UserPrivacyOverlay } from '@/shared/api/commercial';

type CustomPrivacyRule = UserPrivacyOverlay['custom_rules'][number];

interface MyPrivacyConfigResponse {
  config: UserPrivacyOverlay;
  allow_personal_privacy?: boolean;
  billing_enabled?: boolean;
}

interface PersonalPrivacyPanelProps {
  onCloseModal?: () => void;
}

export function PersonalPrivacyPanel({ onCloseModal }: PersonalPrivacyPanelProps = {}) {
  const { t } = useTranslation(['settings', 'common']);
  const navigate = useNavigate();
  const qc = useQueryClient();

  const query = useQuery({
    queryKey: ['my-privacy-config'],
    queryFn: () => apiRequest<MyPrivacyConfigResponse>('/privacy/my-config'),
  });

  const [enabled, setEnabled] = useState(false);
  const [mode, setMode] = useState<'' | 'obfuscate' | 'placeholder'>('');
  const [allowText, setAllowText] = useState('');
  const [rules, setRules] = useState<CustomPrivacyRule[]>([]);
  const [rulesJSON, setRulesJSON] = useState('[]');
  const [jsonOpen, setJsonOpen] = useState(false);

  // Visual rule builder inputs
  const [newRuleName, setNewRuleName] = useState('');
  const [newRuleKind, setNewRuleKind] = useState('custom_secret');
  const [newRulePattern, setNewRulePattern] = useState('');
  const [ruleBuilderErr, setRuleBuilderErr] = useState<string | null>(null);

  // Live PII Redaction Preview Sandbox state
  const [testText, setTestText] = useState(() => t('settings:personalPrivacy.sandbox.sampleEmailText'));
  const [testedSnapshot, setTestedSnapshot] = useState('');
  const [highRiskOnly, setHighRiskOnly] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<PrivacyTryItResult | null>(null);
  const [testErr, setTestErr] = useState<string | null>(null);

  useEffect(() => {
    const c = query.data?.config;
    if (!c) return;
    setEnabled(Boolean(c.enabled));
    setMode(c.mode || '');
    setAllowText((c.allowlist || []).join('\n'));
    const nextRules = Array.isArray(c.custom_rules) ? c.custom_rules : [];
    setRules(nextRules);
    setRulesJSON(JSON.stringify(nextRules, null, 2));
  }, [query.data]);

  function syncRules(next: CustomPrivacyRule[]) {
    setRules(next);
    setRulesJSON(JSON.stringify(next, null, 2));
  }

  function handleAddVisualRule() {
    setRuleBuilderErr(null);
    const name = newRuleName.trim();
    const pattern = newRulePattern.trim();
    const kind = newRuleKind.trim() || 'custom_secret';
    if (!name || !pattern) {
      setRuleBuilderErr(t('settings:personalPrivacy.rulePatternRequired'));
      return;
    }
    try {
      new RegExp(pattern);
    } catch (e) {
      setRuleBuilderErr(t('settings:personalPrivacy.ruleRegexInvalid', { msg: (e as Error).message }));
      return;
    }
    const id = `personal-${Date.now().toString(36)}`;
    syncRules([...rules, { id, name, kind, pattern, enabled: true }]);
    setNewRuleName('');
    setNewRulePattern('');
  }

  function handleApplyJson() {
    setRuleBuilderErr(null);
    try {
      const parsed = JSON.parse(rulesJSON || '[]') as CustomPrivacyRule[];
      if (!Array.isArray(parsed)) {
        setRuleBuilderErr(t('settings:personalPrivacy.invalidRulesArray'));
        return;
      }
      setRules(parsed);
    } catch (e) {
      setRuleBuilderErr(t('settings:personalPrivacy.invalidRulesJson', { msg: (e as Error).message }));
    }
  }

  function buildDraftOverlay(): UserPrivacyOverlay {
    let resolvedRules = rules;
    if (jsonOpen) {
      let parsedRules: CustomPrivacyRule[] = [];
      try {
        parsedRules = JSON.parse(rulesJSON || '[]') as CustomPrivacyRule[];
        if (!Array.isArray(parsedRules)) {
          throw new Error(t('settings:personalPrivacy.invalidRulesArray'));
        }
      } catch (e) {
        throw new Error(t('settings:personalPrivacy.invalidRulesJson', { msg: (e as Error).message }));
      }
      resolvedRules = parsedRules;
    }
    return {
      enabled,
      mode,
      allowlist: allowText
        .split('\n')
        .map((s) => s.trim())
        .filter(Boolean),
      custom_rules: resolvedRules,
    };
  }

  const saveMut = useMutation({
    mutationFn: async () => commercialApi.saveMyPrivacyConfig(buildDraftOverlay()),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['my-privacy-config'] });
      toast.success(t('settings:personalPrivacy.saved'));
    },
    onError: (err: Error) => showErrorToast(err),
  });

  async function handleRunSandbox() {
    setTestErr(null);
    let overlay: UserPrivacyOverlay;
    try {
      overlay = buildDraftOverlay();
    } catch (err) {
      setTestErr(err instanceof Error ? err.message : t('settings:personalPrivacy.sandbox.testFailed'));
      return;
    }
    setTesting(true);
    try {
      const res = await commercialApi.testMyPrivacyFilter({
        text: testText,
        overlay,
        high_risk_only: highRiskOnly,
      });
      setTestResult(res);
      setTestedSnapshot(testText);
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:personalPrivacy.sandbox.testFailed');
      setTestErr(msg);
      showErrorToast(err, msg);
    } finally {
      setTesting(false);
    }
  }

  if (query.isLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    );
  }

  const privacyLocked =
    Boolean(query.data?.billing_enabled) && query.data?.allow_personal_privacy === false;

  return (
    <div className="flex flex-col gap-5 text-xs">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <h3 className="text-base font-semibold text-foreground">{t('settings:personalPrivacy.title')}</h3>
          <p className="mt-1 text-xs text-muted">{t('settings:personalPrivacy.subtitle')}</p>
        </div>
        <Button
          size="sm"
          variant="secondary"
          className="shrink-0"
          onPress={() => {
            onCloseModal?.();
            navigate('/privacy');
          }}
        >
          <span>{t('settings:personalPrivacy.viewDataPolicy')}</span>
          <ArrowUpRightFromSquare className="size-3.5" />
        </Button>
      </div>

      {privacyLocked && (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content className="flex w-full flex-wrap items-center justify-between gap-3">
            <div className="space-y-0.5">
              <Alert.Title className="text-xs font-semibold">
                {t('settings:personalPrivacy.planLockedTitle')}
              </Alert.Title>
              <Alert.Description className="text-xs">
                {t('settings:personalPrivacy.planLockedDesc')}
              </Alert.Description>
            </div>
            <Button
              size="sm"
              variant="primary"
              onPress={() => {
                onCloseModal?.();
                navigate('/billing');
              }}
            >
              <CreditCard className="size-3.5" />
              {t('settings:personalPrivacy.upgradePlanButton')}
            </Button>
          </Alert.Content>
        </Alert>
      )}

      <Surface variant="secondary" className="divide-y divide-border/45 rounded-2xl !border-0 px-4">
        <div className="space-y-3 py-4">
          <div className="flex items-center justify-between">
            <span className="text-sm font-medium text-foreground">{t('settings:personalPrivacy.enabledLabel')}</span>
            <Switch
              aria-label={t('settings:personalPrivacy.enabledLabel')}
              isDisabled={privacyLocked}
              isSelected={enabled}
              onChange={setEnabled}
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
              </Switch.Content>
            </Switch>
          </div>

          {!enabled && !privacyLocked && (
            <Alert status="warning">
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Description className="text-xs">
                  {t('settings:personalPrivacy.pausedNotice')}
                </Alert.Description>
              </Alert.Content>
            </Alert>
          )}
        </div>

        <div className="flex flex-col gap-4 py-4">
        <Select
          fullWidth
          isDisabled={privacyLocked}
          variant="primary"
          value={mode || '__inherit__'}
          onChange={(k) => {
            if (k != null && !Array.isArray(k)) {
              const next = String(k);
              setMode(next === '__inherit__' ? '' : (next as 'obfuscate' | 'placeholder'));
            }
          }}
        >
          <Label className="text-xs font-medium">{t('settings:personalPrivacy.modeLabel')}</Label>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id="__inherit__" textValue={t('settings:personalPrivacy.modeInherit')}>
                <Label>{t('settings:personalPrivacy.modeInherit')}</Label>
              </ListBox.Item>
              <ListBox.Item id="obfuscate" textValue={t('settings:personalPrivacy.modeObfuscate')}>
                <Label>{t('settings:personalPrivacy.modeObfuscate')}</Label>
              </ListBox.Item>
              <ListBox.Item id="placeholder" textValue={t('settings:personalPrivacy.modePlaceholder')}>
                <Label>{t('settings:personalPrivacy.modePlaceholder')}</Label>
              </ListBox.Item>
            </ListBox>
          </Select.Popover>
        </Select>

        <TextField isDisabled={privacyLocked} value={allowText} onChange={setAllowText}>
          <Label className="text-xs font-medium">{t('settings:personalPrivacy.allowlistLabel')}</Label>
          <TextArea
            rows={3}
            variant="primary"
            placeholder={t('settings:personalPrivacy.allowlistPlaceholder')}
            className="font-mono text-xs"
          />
        </TextField>

        {/* Visual Custom Rule Builder */}
        <div className="space-y-3 border-t border-border/45 pt-3">
          <div className="text-xs font-semibold text-foreground">
            {t('settings:personalPrivacy.customRulesCount', { count: rules.length })}
          </div>

          {rules.length === 0 ? (
            <div className="rounded-xl bg-surface/80 px-3 py-3 text-muted ring-1 ring-inset ring-border/40">
              {t('settings:personalPrivacy.noCustomRules')}
            </div>
          ) : (
            <div className="space-y-1.5">
              {rules.map((r, idx) => {
                const isRuleEnabled = r.enabled !== false;
                return (
                  <div
                    key={r.id || `${r.name}-${idx}`}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-surface px-3 py-2 ring-1 ring-inset ring-border/45"
                  >
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-medium text-foreground">{r.name}</span>
                        <Chip size="sm" variant="soft" color="accent">
                          {r.kind || 'custom_secret'}
                        </Chip>
                      </div>
                      <div className="truncate font-mono text-[11px] text-muted">{r.pattern}</div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      <Switch
                        size="sm"
                        aria-label={t('settings:personalPrivacy.ruleToggleAria', { name: r.name })}
                        isDisabled={privacyLocked}
                        isSelected={isRuleEnabled}
                        onChange={(nextVal) =>
                          syncRules(
                            rules.map((item, itemIdx) =>
                              itemIdx === idx ? { ...item, enabled: nextVal } : item,
                            ),
                          )
                        }
                      >
                        <Switch.Content>
                          <Switch.Control>
                            <Switch.Thumb />
                          </Switch.Control>
                        </Switch.Content>
                      </Switch>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        isDisabled={privacyLocked}
                        aria-label={t('settings:personalPrivacy.ruleRemoveAria')}
                        className="text-muted hover:text-danger"
                        onPress={() => syncRules(rules.filter((_, itemIdx) => itemIdx !== idx))}
                      >
                        <TrashBin className="size-3.5" />
                      </Button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}

          {ruleBuilderErr && (
            <Alert status="danger">
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Description className="text-xs">{ruleBuilderErr}</Alert.Description>
              </Alert.Content>
            </Alert>
          )}

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-6">
            <TextField
              className="sm:col-span-2"
              isDisabled={privacyLocked}
              value={newRuleName}
              onChange={setNewRuleName}
            >
              <Label className="text-xs">{t('settings:personalPrivacy.ruleNameLabel')}</Label>
              <Input
                variant="primary"
                placeholder={t('settings:personalPrivacy.ruleNamePlaceholder')}
              />
            </TextField>
            <TextField
              className="sm:col-span-2"
              isDisabled={privacyLocked}
              value={newRuleKind}
              onChange={setNewRuleKind}
            >
              <Label className="text-xs">{t('settings:personalPrivacy.ruleKindLabel')}</Label>
              <Input
                variant="primary"
                className="font-mono"
                placeholder={t('settings:personalPrivacy.ruleKindPlaceholder')}
              />
            </TextField>
            <TextField
              className="sm:col-span-2"
              isDisabled={privacyLocked}
              value={newRulePattern}
              onChange={setNewRulePattern}
            >
              <Label className="text-xs">{t('settings:personalPrivacy.rulePatternLabel')}</Label>
              <Input
                variant="primary"
                className="font-mono"
                placeholder={t('settings:personalPrivacy.rulePatternPlaceholder')}
              />
            </TextField>
          </div>
          <div className="flex justify-end">
            <Button
              size="sm"
              variant="secondary"
              isDisabled={privacyLocked}
              onPress={handleAddVisualRule}
            >
              <Plus className="size-3.5" />
              {t('settings:personalPrivacy.addRuleButton')}
            </Button>
          </div>

          <Disclosure isExpanded={jsonOpen} onExpandedChange={setJsonOpen}>
            <Disclosure.Heading>
              <Disclosure.Trigger className="flex items-center gap-1.5 text-[11px] font-medium text-muted hover:text-foreground">
                <span>{t('settings:personalPrivacy.jsonEditorToggle')}</span>
                <Disclosure.Indicator className="size-3.5" />
              </Disclosure.Trigger>
            </Disclosure.Heading>
            <Disclosure.Content className="space-y-2 pt-2">
              <TextField isDisabled={privacyLocked} value={rulesJSON} onChange={setRulesJSON}>
                <Label className="text-xs">{t('settings:personalPrivacy.customRulesLabel')}</Label>
                <TextArea rows={5} variant="primary" className="font-mono text-xs" />
              </TextField>
              <div className="flex justify-end">
                <Button
                  size="sm"
                  variant="tertiary"
                  isDisabled={privacyLocked}
                  onPress={handleApplyJson}
                >
                  {t('settings:personalPrivacy.jsonSyncButton')}
                </Button>
              </div>
            </Disclosure.Content>
          </Disclosure>

          <div className="flex justify-end pt-1">
            <Button
              variant="primary"
              isPending={saveMut.isPending}
              isDisabled={privacyLocked || saveMut.isPending}
              onPress={() => saveMut.mutate()}
            >
              {t('common:save')}
            </Button>
          </div>
        </div>
        </div>
      </Surface>

      {/* Live PII Redaction Preview Sandbox */}
      <Surface variant="secondary" className="rounded-2xl !border-0 p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-start gap-2">
            <Flask className="mt-0.5 size-4 shrink-0 text-accent" />
            <div>
              <div className="font-semibold text-foreground">
                {t('settings:personalPrivacy.sandbox.title')}
              </div>
              <p className="text-[11px] text-muted">
                {t('settings:personalPrivacy.sandbox.subtitle')}
              </p>
            </div>
          </div>

          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              setTestText(t('settings:personalPrivacy.sandbox.sampleEmailText'));
              setTestErr(null);
            }}
          >
            <Sparkles className="size-3.5" />
            {t('settings:personalPrivacy.sandbox.fillSample')}
          </Button>
        </div>

        <TextField value={testText} onChange={setTestText}>
          <Label className="text-xs">{t('settings:personalPrivacy.sandbox.textLabel')}</Label>
          <TextArea
            rows={4}
            variant="primary"
            placeholder={t('settings:personalPrivacy.sandbox.textPlaceholder')}
            className="font-mono text-xs"
          />
        </TextField>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <Switch size="sm" isSelected={highRiskOnly} onChange={setHighRiskOnly}>
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <Label className="text-xs text-muted">
                {t('settings:personalPrivacy.sandbox.highRiskOnly')}
              </Label>
            </Switch.Content>
          </Switch>

          <Button
            size="sm"
            variant="primary"
            isPending={testing}
            isDisabled={!testText.trim()}
            onPress={() => void handleRunSandbox()}
          >
            {testing ? <Spinner size="sm" color="current" /> : <Shield className="size-3.5" />}
            {t('settings:personalPrivacy.sandbox.runTest')}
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
          <div className="space-y-3 rounded-2xl bg-surface p-3.5 ring-1 ring-inset ring-border/45">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <Chip size="sm" variant="soft" color={testResult.hits.length > 0 ? 'accent' : 'default'}>
                  {t('settings:personalPrivacy.sandbox.hitsTotal', { count: testResult.hits.length })}
                </Chip>
                {Object.entries(testResult.summary_by_kind ?? {}).map(([kind, count]) => (
                  <Chip key={kind} size="sm" variant="soft">
                    {kind}: {count}
                  </Chip>
                ))}
              </div>
              {testResult.restored_text === testedSnapshot && (
                <Chip size="sm" variant="soft" color="success">
                  <CircleCheck className="size-3" />
                  {t('settings:personalPrivacy.sandbox.roundtripOk')}
                </Chip>
              )}
            </div>

            {testResult.hits.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-muted">
                  {t('settings:personalPrivacy.sandbox.hitsTitle')}
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {testResult.hits.map((hit, idx) => (
                    <span
                      key={`${hit.rule_id}-${hit.start}-${idx}`}
                      className="inline-flex items-center gap-1.5 rounded-lg bg-surface-secondary px-2 py-1 font-mono text-[11px] ring-1 ring-inset ring-border/45"
                    >
                      <Chip size="sm" variant="soft" color={hit.high_risk ? 'danger' : 'accent'}>
                        {hit.kind}
                      </Chip>
                      <span className="text-danger">{hit.original}</span>
                      <span className="text-muted">→</span>
                      <span className="text-success">{hit.surrogate}</span>
                    </span>
                  ))}
                </div>
              </div>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <div className="text-[11px] font-medium text-foreground">
                  {t('settings:personalPrivacy.sandbox.maskedTitle')}
                </div>
                <pre className="max-h-44 overflow-auto rounded-xl bg-surface-secondary/75 p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-words text-foreground ring-1 ring-inset ring-border/45">
                  {testResult.masked_text}
                </pre>
              </div>
              <div className="space-y-1">
                <div className="text-[11px] font-medium text-foreground">
                  {t('settings:personalPrivacy.sandbox.restoredTitle')}
                </div>
                <pre className="max-h-44 overflow-auto rounded-xl bg-surface-secondary/75 p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-words text-foreground ring-1 ring-inset ring-border/45">
                  {testResult.restored_text}
                </pre>
              </div>
            </div>
          </div>
        )}
      </Surface>
    </div>
  );
}
