import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Cpu, FloppyDisk, Sparkles, TrashBin } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  Input,
  Label as HeroLabel,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import { patchAdminAIConfig } from '@/lib/api/adminExtras';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { AIConfig, JevProbeResult } from '@/lib/api/types';

interface JevDecisionPanelProps {
  config: AIConfig | undefined;
  runWithStepUp: <T>(fn: () => Promise<T>) => Promise<T | null | undefined>;
  onError: (msg: string | null) => void;
}

export function JevDecisionPanel({ config, runWithStepUp, onError }: JevDecisionPanelProps) {
  const { t } = useTranslation(['admin', 'settings', 'common']);
  const qc = useQueryClient();

  const [enabled, setEnabled] = useState(false);
  const [baseURL, setBaseURL] = useState('https://api.typesafe.ai/v1');
  const [model, setModel] = useState('jev-latest');
  const [apiKey, setApiKey] = useState('');
  const [saving, setSaving] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [probing, setProbing] = useState(false);
  const [probeRes, setProbeRes] = useState<JevProbeResult | null>(null);
  const [probeErr, setProbeErr] = useState<string | null>(null);

  useEffect(() => {
    if (!config) return;
    setEnabled(!!config.jev_enabled);
    setBaseURL(config.jev_base_url || 'https://api.typesafe.ai/v1');
    setModel(config.jev_model || 'jev-latest');
  }, [config]);

  const hasSavedKey = !!config?.has_jev_api_key;
  const isLiveActive = !!config?.jev_enabled && hasSavedKey;

  async function handleProbe() {
    setProbing(true);
    setProbeErr(null);
    onError(null);
    try {
      const res = await runWithStepUp(() =>
        api.probeJev({
          base_url: baseURL.trim() || undefined,
          api_key: apiKey.trim() || undefined,
          model: model.trim() || undefined,
        }),
      );
      if (!res) return;
      setProbeRes(res);
      toast.success(t('admin:ai.jev.probeOk', { model: res.resolved_model, ms: res.latency_ms }));
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:aiSettings.probeFailed');
      setProbeErr(msg);
      showErrorToast(err);
    } finally {
      setProbing(false);
    }
  }

  async function handleSave() {
    setSaving(true);
    onError(null);
    try {
      const res = await runWithStepUp(() =>
        patchAdminAIConfig({
          jev_enabled: enabled,
          jev_base_url: baseURL.trim() || 'https://api.typesafe.ai/v1',
          jev_model: model.trim() || 'jev-latest',
          jev_api_key: apiKey.trim() ? apiKey.trim() : undefined,
        }),
      );
      if (!res) return;
      setApiKey('');
      await qc.invalidateQueries({ queryKey: ['admin', 'ai', 'config'] });
      await qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      toast.success(t('admin:ai.jev.savedSuccess'));
    } catch (err) {
      showErrorToast(err);
      onError(err instanceof Error ? err.message : t('settings:aiSettings.saveFailed'));
    } finally {
      setSaving(false);
    }
  }

  async function handleClearKey() {
    setClearing(true);
    onError(null);
    try {
      const res = await runWithStepUp(() =>
        patchAdminAIConfig({
          jev_enabled: false,
          clear_jev_api_key: true,
        }),
      );
      if (!res) return;
      setApiKey('');
      setProbeRes(null);
      await qc.invalidateQueries({ queryKey: ['admin', 'ai', 'config'] });
      await qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      toast.success(t('admin:ai.keyClearedSuccess'));
    } catch (err) {
      showErrorToast(err);
      onError(err instanceof Error ? err.message : t('settings:aiSettings.saveFailed'));
    } finally {
      setClearing(false);
    }
  }

  return (
    <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
      <div className="space-y-0.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-1.5">
            <Cpu className="size-4 text-accent" />
            <span className="font-semibold text-foreground">{t('admin:ai.jev.sectionTitle')}</span>
          </div>
          <Chip
            size="sm"
            variant="soft"
            color={isLiveActive ? 'success' : hasSavedKey ? 'accent' : 'default'}
            className="shrink-0"
          >
            {isLiveActive
              ? t('admin:ai.jev.activeBadge')
              : hasSavedKey
                ? t('admin:ai.jev.keySetBadge')
                : t('admin:ai.jev.disabledBadge')}
          </Chip>
        </div>
        <p className="text-muted">{t('admin:ai.jev.sectionDesc')}</p>
      </div>

      <Switch isSelected={enabled} onChange={setEnabled} size="sm">
        <Switch.Control>
          <Switch.Thumb />
        </Switch.Control>
        <Switch.Content>
          <HeroLabel className="text-xs font-medium">{t('admin:ai.jev.enabledSwitch')}</HeroLabel>
        </Switch.Content>
      </Switch>

      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
        <TextField value={baseURL} onChange={setBaseURL} fullWidth>
          <HeroLabel className="text-xs text-muted">{t('admin:ai.jev.baseUrlLabel')}</HeroLabel>
          <Input variant="secondary" placeholder="https://api.typesafe.ai/v1" className="font-mono text-xs" />
        </TextField>

        <TextField value={model} onChange={setModel} fullWidth>
          <HeroLabel className="text-xs text-muted">{t('admin:ai.jev.modelLabel')}</HeroLabel>
          <Input variant="secondary" placeholder="jev-latest" className="font-mono text-xs" />
        </TextField>
      </div>

      <TextField value={apiKey} onChange={setApiKey} type="password" fullWidth>
        <div className="flex items-center justify-between gap-2">
          <HeroLabel className="text-xs text-muted">{t('admin:ai.jev.apiKeyLabel')}</HeroLabel>
          {hasSavedKey && (
            <Button
              size="sm"
              variant="ghost"
              isPending={clearing}
              onPress={() => void handleClearKey()}
              className="h-6 px-2 text-[11px] text-danger"
            >
              <TrashBin className="size-3" />
              {t('admin:ai.clearSavedApiKey')}
            </Button>
          )}
        </div>
        <Input
          variant="secondary"
          placeholder={hasSavedKey ? t('admin:ai.jev.apiKeyKeepPlaceholder') : t('admin:ai.jev.apiKeyPlaceholder')}
          className="font-mono text-xs"
        />
      </TextField>

      {probeRes && !probeErr && (
        <div className="flex items-center gap-2 text-[11px] text-success">
          <span className="font-mono">
            {t('admin:ai.jev.probeOk', { model: probeRes.resolved_model, ms: probeRes.latency_ms })}
          </span>
        </div>
      )}

      {probeErr && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description className="text-xs break-all">{probeErr}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
        <Button size="sm" variant="secondary" isPending={probing} onPress={() => void handleProbe()}>
          {probing ? <Spinner size="sm" color="current" /> : <Sparkles className="size-3.5" />}
          {t('admin:ai.jev.probeButton')}
        </Button>
        <Button size="sm" variant="primary" isPending={saving} onPress={() => void handleSave()}>
          {saving ? <Spinner size="sm" color="current" /> : <FloppyDisk className="size-3.5" />}
          {t('admin:ai.jev.saveButton')}
        </Button>
      </div>
    </Surface>
  );
}
