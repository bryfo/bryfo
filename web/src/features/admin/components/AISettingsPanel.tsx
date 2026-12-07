import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Trans, useTranslation } from 'react-i18next';
import { ArrowsRotateRight, Cpu, FloppyDisk, Gear, Sparkles, TrashBin } from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  Disclosure,
  Input,
  Label as HeroLabel,
  ProgressBar,
  Separator,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import { patchAdminAIConfig, useStepUp } from '@/lib/api/adminExtras';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { PiModelMatch, PiModelMeta, ProbeModelsResult } from '@/lib/api/types';
import { AIModelPicker, type ModelOption } from '@/components/AIModelPicker';
import { useInlineStepUp } from '@/components/settings/SecuritySettingsPanel';
import { JevDecisionPanel } from './JevDecisionPanel';

interface AISettingsPanelProps {
  onError: (msg: string | null) => void;
}

export function AISettingsPanel({ onError }: AISettingsPanelProps) {
  const { t } = useTranslation(['admin', 'settings', 'common']);
  const qc = useQueryClient();
  const adminStepUp = useStepUp();
  const inlineStepUp = useInlineStepUp();
  const runWithStepUp = adminStepUp.hasStepUpProvider
    ? adminStepUp.runWithStepUp
    : inlineStepUp.runWithStepUp;
  const stepUpElement = adminStepUp.hasStepUpProvider ? null : inlineStepUp.stepUpElement;

  // Chat / Classify models state
  const [aiBaseURL, setAiBaseURL] = useState('');
  const [aiAPIKey, setAiAPIKey] = useState('');
  const [aiChatModel, setAiChatModel] = useState('');
  const [aiClassifyModel, setAiClassifyModel] = useState('');
  const [aiUserAgent, setAiUserAgent] = useState('');
  const [aiSaving, setAiSaving] = useState(false);
  const [clearingKeyKind, setClearingKeyKind] = useState<'chat' | 'emb' | 'reset' | null>(null);
  const [confirmResetOpen, setConfirmResetOpen] = useState(false);
  const [chatAdvancedOpen, setChatAdvancedOpen] = useState(false);
  const [probingChat, setProbingChat] = useState(false);
  const [chatProbeRes, setChatProbeRes] = useState<ProbeModelsResult | null>(null);
  const [chatProbeErr, setChatProbeErr] = useState<string | null>(null);
  const [chatCatalogSuggestions, setChatCatalogSuggestions] = useState<PiModelMeta[]>([]);
  const [remoteChatMatch, setRemoteChatMatch] = useState<PiModelMatch | null>(null);
  const [remoteClassifyMatch, setRemoteClassifyMatch] = useState<PiModelMatch | null>(null);

  // Embedding models state
  const [embBaseURL, setEmbBaseURL] = useState('');
  const [embAPIKey, setEmbAPIKey] = useState('');
  const [embModel, setEmbModel] = useState('');
  const [embUserAgent, setEmbUserAgent] = useState('');
  const [embSaving, setEmbSaving] = useState(false);
  const [embAdvancedOpen, setEmbAdvancedOpen] = useState(false);
  const [probingEmb, setProbingEmb] = useState(false);
  const [embProbeRes, setEmbProbeRes] = useState<ProbeModelsResult | null>(null);
  const [embProbeErr, setEmbProbeErr] = useState<string | null>(null);

  const [classifyingMode, setClassifyingMode] = useState<'unclassified' | 'all' | null>(null);
  const [reindexing, setReindexing] = useState(false);
  const [wipeOldEmb, setWipeOldEmb] = useState(false);
  const [deletingEmbId, setDeletingEmbId] = useState<number | null>(null);

  const aiConfigQuery = useQuery({
    queryKey: ['admin', 'ai', 'config'],
    queryFn: api.getAIConfig,
  });

  const aiStatusQuery = useQuery({
    queryKey: ['ai', 'status'],
    queryFn: api.aiStatus,
    refetchInterval: (query) => (query.state.data?.classification?.running ? 2500 : false),
  });

  const embModelsQuery = useQuery({
    queryKey: ['admin', 'ai', 'embeddings'],
    queryFn: api.listEmbeddingModels,
    refetchInterval: (query) => {
      const models = query.state.data?.models ?? [];
      return models.some((m) => m.status === 'building') ? 3000 : false;
    },
  });

  useEffect(() => {
    const data = aiConfigQuery.data;
    if (!data?.config) return;
    setAiBaseURL(data.config.base_url);
    setAiChatModel(data.config.chat_model);
    setAiClassifyModel(data.config.classify_model);
    setAiUserAgent(data.config.user_agent ?? '');
    setEmbBaseURL(data.config.embedding_base_url ?? '');
    setEmbModel(data.config.embedding_model);
    setEmbUserAgent(data.config.embedding_user_agent ?? '');
    setRemoteChatMatch(data.chat_model_meta ?? null);
    setRemoteClassifyMatch(data.classify_model_meta ?? null);
    setChatCatalogSuggestions(data.suggested_chat_models ?? []);
  }, [aiConfigQuery.data]);

  const chatModelOptions = useMemo<ModelOption[]>(() => {
    if (chatProbeRes?.models && chatProbeRes.models.length > 0) {
      return chatProbeRes.models.map((m) => ({
        id: m.id,
        subtitle: m.owned_by || undefined,
        recommended: m.recommended,
        piMatch: m.pi_match,
      }));
    }
    return chatCatalogSuggestions.map((m) => ({
      id: m.id,
      piMatch: {
        matched: true,
        source: 'provider_url',
        catalog_version: '',
        provider: m.provider,
        model: m,
      },
    }));
  }, [chatProbeRes, chatCatalogSuggestions]);

  const embModelOptions = useMemo<ModelOption[]>(() => {
    if (embProbeRes?.models && embProbeRes.models.length > 0) {
      return embProbeRes.models.map((m) => ({
        id: m.id,
        subtitle: m.owned_by || undefined,
        recommended: m.recommended,
        piMatch: m.pi_match,
      }));
    }
    return [];
  }, [embProbeRes]);

  const localChatMatch = useMemo(
    () => chatModelOptions.find((o) => o.id === aiChatModel)?.piMatch ?? null,
    [chatModelOptions, aiChatModel],
  );
  const localClassifyMatch = useMemo(
    () => chatModelOptions.find((o) => o.id === aiClassifyModel)?.piMatch ?? null,
    [chatModelOptions, aiClassifyModel],
  );

  useEffect(() => {
    if (localChatMatch || !aiChatModel.trim()) return;
    if (
      aiChatModel === aiConfigQuery.data?.config.chat_model &&
      aiBaseURL === aiConfigQuery.data?.config.base_url
    ) {
      return;
    }
    const timer = window.setTimeout(() => {
      void api
        .lookupAIModel(aiBaseURL, aiChatModel)
        .then((res) => {
          setRemoteChatMatch(res.match);
          if (!chatProbeRes && res.suggested_models) {
            setChatCatalogSuggestions(res.suggested_models);
          }
        })
        .catch(() => {});
    }, 450);
    return () => window.clearTimeout(timer);
  }, [
    localChatMatch,
    aiBaseURL,
    aiChatModel,
    chatProbeRes,
    aiConfigQuery.data?.config.chat_model,
    aiConfigQuery.data?.config.base_url,
  ]);

  useEffect(() => {
    if (localClassifyMatch || !aiClassifyModel.trim()) return;
    if (
      aiClassifyModel === aiConfigQuery.data?.config.classify_model &&
      aiBaseURL === aiConfigQuery.data?.config.base_url
    ) {
      return;
    }
    const timer = window.setTimeout(() => {
      void api
        .lookupAIModel(aiBaseURL, aiClassifyModel)
        .then((res) => setRemoteClassifyMatch(res.match))
        .catch(() => {});
    }, 450);
    return () => window.clearTimeout(timer);
  }, [
    localClassifyMatch,
    aiBaseURL,
    aiClassifyModel,
    aiConfigQuery.data?.config.classify_model,
    aiConfigQuery.data?.config.base_url,
  ]);

  async function handleSaveChatConfig() {
    setAiSaving(true);
    onError(null);
    try {
      const res = await runWithStepUp(() =>
        api.updateAIConfig({
          base_url: aiBaseURL,
          api_key: aiAPIKey.trim() ? aiAPIKey.trim() : undefined,
          chat_model: aiChatModel,
          classify_model: aiClassifyModel,
          user_agent: aiUserAgent,
        }),
      );
      if (!res) return;
      setAiAPIKey('');
      if (res.chat_model_meta) setRemoteChatMatch(res.chat_model_meta);
      if (res.classify_model_meta) setRemoteClassifyMatch(res.classify_model_meta);
      await qc.invalidateQueries({ queryKey: ['admin', 'ai', 'config'] });
      await qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      if (res.classify_queued && res.classify_queued > 0) {
        toast.success(t('settings:aiSettings.chatSavedWithClassify', { count: res.classify_queued }));
      } else {
        toast.success(t('settings:aiSettings.chatSaved'));
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:aiSettings.chatSaveFailed'));
    } finally {
      setAiSaving(false);
    }
  }

  async function handleClearOrResetConfig(action: 'chat' | 'emb' | 'reset') {
    setClearingKeyKind(action);
    onError(null);
    try {
      const payload =
        action === 'chat'
          ? { clear_api_key: true }
          : action === 'emb'
            ? { clear_embedding_api_key: true }
            : { reset_to_defaults: true };
      const res = await runWithStepUp(() => patchAdminAIConfig(payload));
      if (!res) return;
      setAiAPIKey('');
      setEmbAPIKey('');
      if (res.chat_model_meta) setRemoteChatMatch(res.chat_model_meta);
      if (res.classify_model_meta) setRemoteClassifyMatch(res.classify_model_meta);
      await qc.invalidateQueries({ queryKey: ['admin', 'ai', 'config'] });
      await qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      toast.success(
        action === 'reset'
          ? t('admin:ai.resetDefaultsSuccess', { defaultValue: 'Restored .env defaults' })
          : t('admin:ai.keyClearedSuccess', { defaultValue: 'Saved API key cleared' }),
      );
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:aiSettings.chatSaveFailed'));
    } finally {
      setClearingKeyKind(null);
    }
  }

  async function handleSaveEmbConfig() {
    setEmbSaving(true);
    onError(null);
    try {
      const res = await runWithStepUp(() =>
        api.updateAIConfig({
          embedding_base_url: embBaseURL,
          embedding_api_key: embAPIKey.trim() ? embAPIKey.trim() : undefined,
          embedding_model: embModel,
          embedding_user_agent: embUserAgent,
        }),
      );
      if (!res) return;
      setEmbAPIKey('');
      await qc.invalidateQueries({ queryKey: ['admin', 'ai', 'config'] });
      await qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      toast.success(t('settings:aiSettings.embSaved'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:aiSettings.embSaveFailed'));
    } finally {
      setEmbSaving(false);
    }
  }

  async function handleProbeModels(kind: 'chat' | 'embedding') {
    if (kind === 'chat') {
      setProbingChat(true);
      setChatProbeErr(null);
    } else {
      setProbingEmb(true);
      setEmbProbeErr(null);
    }
    try {
      const res = await runWithStepUp(() =>
        api.probeAIModels({
          kind,
          base_url: kind === 'chat' ? aiBaseURL : embBaseURL,
          api_key: kind === 'chat' ? aiAPIKey.trim() || undefined : embAPIKey.trim() || undefined,
          user_agent: kind === 'chat' ? aiUserAgent : embUserAgent,
        }),
      );
      if (!res) return;
      if (kind === 'chat') {
        setChatProbeRes(res);
      } else {
        setEmbProbeRes(res);
      }
      toast.success(t('settings:aiSettings.probeSuccess', { count: res.total }));
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:aiSettings.probeFailed');
      if (kind === 'chat') setChatProbeErr(msg);
      else setEmbProbeErr(msg);
    } finally {
      if (kind === 'chat') setProbingChat(false);
      else setProbingEmb(false);
    }
  }

  async function handleClassifyHistory(force: boolean) {
    setClassifyingMode(force ? 'all' : 'unclassified');
    onError(null);
    try {
      const res = await runWithStepUp(() => api.adminClassifyHistory(force));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      if (res.queued === 0) {
        toast(t('settings:aiSettings.classifyNoneQueued'));
      } else {
        toast.success(t('settings:aiSettings.classifyQueued', { count: res.queued }));
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:aiSettings.classifyFailed'));
    } finally {
      setClassifyingMode(null);
    }
  }

  async function handleReindexEmbeddings() {
    setReindexing(true);
    onError(null);
    try {
      const updated = await runWithStepUp(() =>
        api.updateAIConfig({
          embedding_base_url: embBaseURL,
          embedding_api_key: embAPIKey.trim() ? embAPIKey.trim() : undefined,
          embedding_model: embModel,
          embedding_user_agent: embUserAgent,
        }),
      );
      if (!updated) return;
      setEmbAPIKey('');
      const reindexed = await runWithStepUp(() =>
        api.reindexEmbeddings({
          model_name: embModel,
          base_url: embBaseURL,
          wipe_old: wipeOldEmb,
        }),
      );
      if (!reindexed) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'ai', 'config'] });
      await qc.invalidateQueries({ queryKey: ['admin', 'ai', 'embeddings'] });
      await qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      toast.success(t('settings:aiSettings.reindexStarted'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:aiSettings.reindexFailed'));
    } finally {
      setReindexing(false);
    }
  }

  async function handleDeleteEmbeddingModel(id: number) {
    setDeletingEmbId(id);
    onError(null);
    try {
      const res = await runWithStepUp(() => api.deleteEmbeddingModel(id));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'ai', 'embeddings'] });
      toast.success(t('common:delete'));
    } catch (err) {
      showErrorToast(err);
      onError(err instanceof Error ? err.message : t('common:errors.INTERNAL_ERROR'));
    } finally {
      setDeletingEmbId(null);
    }
  }

  const defaultUA = aiConfigQuery.data?.default_user_agent ?? 'Bryfo/1.0';
  const hasChatKey = !!aiConfigQuery.data?.config.has_api_key;
  const hasJevReady = !!(aiConfigQuery.data?.config.jev_enabled && aiConfigQuery.data?.config.has_jev_api_key);
  const hasClassifyReady = hasChatKey || hasJevReady;
  const hasEmbKey = !!aiConfigQuery.data?.config.has_embedding_api_key;
  const hasEmbReady = !!(hasEmbKey && aiConfigQuery.data?.config.embedding_base_url);

  const cls = aiStatusQuery.data?.classification;
  const inboxTotal = cls?.inbox_total ?? 0;
  const inboxClassified = cls?.inbox_classified ?? 0;
  const inboxUnclassified = cls?.inbox_unclassified ?? 0;
  const clsRunning = !!cls?.running;
  const clsPct =
    clsRunning && (cls?.total ?? 0) > 0
      ? Math.min(100, Math.round(((cls?.done ?? 0) / cls!.total) * 100))
      : inboxTotal > 0
        ? Math.min(100, Math.round((inboxClassified / inboxTotal) * 100))
        : 0;

  return (
    <div className="space-y-4 text-xs">
      {stepUpElement}

      {/* 1. Chat & Classification Models */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="space-y-0.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-semibold text-foreground">
              {t('settings:aiSettings.chatSectionTitle')}
            </span>
            <div className="flex items-center gap-2">
              <Chip size="sm" variant="soft" color={hasChatKey ? 'success' : 'warning'} className="shrink-0">
                {hasChatKey ? t('settings:aiSettings.chatKeySet') : t('settings:aiSettings.chatKeyUnset')}
              </Chip>
              <Button
                size="sm"
                variant="ghost"
                isDisabled={clearingKeyKind !== null}
                onPress={() => setConfirmResetOpen(true)}
              >
                <ArrowsRotateRight className="size-3.5" />
                {t('admin:ai.resetToEnvDefaults', { defaultValue: 'Reset to Default Models' })}
              </Button>
            </div>
          </div>
          <p className="text-muted">{t('settings:aiSettings.chatSectionDesc')}</p>
        </div>

        <div className="space-y-2.5">
          <TextField value={aiBaseURL} onChange={setAiBaseURL}>
            <HeroLabel className="text-xs">{t('settings:aiSettings.baseUrlLabel')}</HeroLabel>
            <Input className="font-mono" placeholder="https://api.openai.com/v1" variant="primary" />
          </TextField>

          <div className="flex flex-wrap items-end gap-2">
            <TextField className="min-w-0 flex-1" type="password" value={aiAPIKey} onChange={setAiAPIKey}>
              <HeroLabel className="text-xs">{t('settings:aiSettings.apiKeyLabel')}</HeroLabel>
              <Input
                className="font-mono"
                placeholder={hasChatKey ? t('settings:aiSettings.apiKeyKeepPlaceholder') : 'sk-...'}
                variant="primary"
              />
            </TextField>
            {hasChatKey && (
              <Button
                size="sm"
                variant="danger-soft"
                isPending={clearingKeyKind === 'chat'}
                isDisabled={clearingKeyKind !== null}
                className="h-9 shrink-0"
                onPress={() => void handleClearOrResetConfig('chat')}
              >
                <TrashBin className="size-3.5" />
                {t('admin:ai.clearSavedApiKey', { defaultValue: 'Clear Saved Key' })}
              </Button>
            )}
            <Button
              size="sm"
              variant="secondary"
              isPending={probingChat}
              className="h-9 shrink-0"
              onPress={() => void handleProbeModels('chat')}
            >
              {probingChat ? <Spinner size="sm" color="current" /> : <ArrowsRotateRight className="size-3.5" />}
              {t('settings:aiSettings.probeButton')}
            </Button>
          </div>
        </div>

        {chatProbeErr && (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description className="text-xs break-all">{chatProbeErr}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}

        {chatProbeRes && (
          <div className="rounded-xl bg-surface/70 px-3 py-1.5 text-[11px] text-muted">
            <Trans
              i18nKey="settings:aiSettings.probeFoundCount"
              values={{ count: chatProbeRes.total }}
              components={{ strong: <strong className="text-foreground" /> }}
            />
          </div>
        )}

        <div className="space-y-3">
          <AIModelPicker
            label={t('settings:aiSettings.chatModelLabel')}
            placeholder={t('settings:aiSettings.modelPlaceholder')}
            value={aiChatModel}
            onChange={setAiChatModel}
            options={chatModelOptions}
            modelMatch={localChatMatch ?? remoteChatMatch}
            showModelSpecs
          />

          <AIModelPicker
            label={t('settings:aiSettings.classifyModelLabel')}
            placeholder={t('settings:aiSettings.modelPlaceholder')}
            value={aiClassifyModel}
            onChange={setAiClassifyModel}
            options={chatModelOptions}
            modelMatch={localClassifyMatch ?? remoteClassifyMatch}
            showModelSpecs
          />
        </div>

        <Disclosure isExpanded={chatAdvancedOpen} onExpandedChange={setChatAdvancedOpen}>
          <Disclosure.Heading>
            <Button slot="trigger" size="sm" variant="ghost" className="px-2 text-muted hover:text-foreground">
              <Gear className="size-3.5" />
              {t('settings:aiSettings.advancedTitle')}
              <Disclosure.Indicator />
            </Button>
          </Disclosure.Heading>
          <Disclosure.Content>
            <Disclosure.Body className="mt-2 rounded-xl border border-border/70 bg-surface/60 p-3 space-y-2">
              <div className="flex items-end gap-2">
                <TextField className="min-w-0 flex-1" value={aiUserAgent} onChange={setAiUserAgent}>
                  <HeroLabel className="text-xs">{t('settings:aiSettings.userAgentLabel')}</HeroLabel>
                  <Input
                    className="font-mono text-xs"
                    placeholder={t('settings:aiSettings.userAgentDefaultPlaceholder', { ua: defaultUA })}
                    variant="primary"
                  />
                </TextField>
                {aiUserAgent.trim() !== '' && (
                  <Button size="sm" variant="ghost" className="h-9 shrink-0 text-muted" onPress={() => setAiUserAgent('')}>
                    {t('settings:aiSettings.resetDefault')}
                  </Button>
                )}
              </div>
              <p className="text-[11px] text-muted">{t('settings:aiSettings.chatUserAgentHint')}</p>
            </Disclosure.Body>
          </Disclosure.Content>
        </Disclosure>

        <div className="flex justify-end">
          <Button size="sm" variant="primary" isPending={aiSaving} onPress={() => void handleSaveChatConfig()}>
            {aiSaving ? <Spinner size="sm" color="current" /> : <FloppyDisk className="size-3.5" />}
            {t('settings:aiSettings.saveChatButton')}
          </Button>
        </div>
      </Surface>

      {/* 1.5 Jev Decision Engine */}
      <JevDecisionPanel
        config={aiConfigQuery.data?.config}
        runWithStepUp={runWithStepUp}
        onError={onError}
      />

      {/* 2. Inbox AI Classification */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="space-y-0.5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5">
              <Sparkles className="size-4 text-accent" />
              <span className="font-semibold text-foreground">{t('settings:aiSettings.classifyTitle')}</span>
            </div>
            <Chip
              size="sm"
              variant="soft"
              color={
                !hasClassifyReady
                  ? 'warning'
                  : clsRunning
                    ? 'accent'
                    : inboxUnclassified === 0
                      ? 'success'
                      : 'default'
              }
              className="shrink-0"
            >
              {!hasClassifyReady
                ? t('settings:aiSettings.chatKeyUnset')
                : clsRunning
                  ? t('settings:aiSettings.classifyRunning')
                  : inboxUnclassified === 0
                    ? t('settings:aiSettings.classifyDoneAll')
                    : t('settings:aiSettings.classifyPendingCount', { count: inboxUnclassified })}
            </Chip>
          </div>
          <p className="text-muted">{t('settings:aiSettings.classifyDesc')}</p>
        </div>

        <div className="flex items-center justify-between font-mono text-[11px] text-muted">
          <span>
            {t('settings:aiSettings.classifyStats', {
              classified: inboxClassified,
              total: inboxTotal,
            })}
          </span>
          <span>
            {clsRunning && (cls?.total ?? 0) > 0
              ? t('settings:aiSettings.classifyProgress', {
                  done: cls?.done ?? 0,
                  total: cls?.total ?? 0,
                  pct: clsPct,
                })
              : `${clsPct}%`}
          </span>
        </div>

        {inboxTotal > 0 && (clsRunning || inboxClassified > 0) && (
          <ProgressBar aria-label={t('settings:aiSettings.classifyProgressAria')} color="accent" size="sm" value={clsPct}>
            <ProgressBar.Track>
              <ProgressBar.Fill />
            </ProgressBar.Track>
          </ProgressBar>
        )}

        {cls?.last_error && (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description className="text-xs break-all">{cls.last_error}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button
            size="sm"
            variant="secondary"
            isDisabled={!hasClassifyReady || clsRunning || inboxTotal === 0}
            isPending={classifyingMode === 'all'}
            onPress={() => void handleClassifyHistory(true)}
          >
            {classifyingMode === 'all' ? (
              <Spinner size="sm" color="current" />
            ) : (
              <ArrowsRotateRight className="size-3.5" />
            )}
            {t('settings:aiSettings.classifyAllButton')}
          </Button>
          <Button
            size="sm"
            variant="primary"
            isDisabled={!hasClassifyReady || clsRunning || inboxUnclassified === 0}
            isPending={classifyingMode === 'unclassified'}
            onPress={() => void handleClassifyHistory(false)}
          >
            {classifyingMode === 'unclassified' ? (
              <Spinner size="sm" color="current" />
            ) : (
              <Sparkles className="size-3.5" />
            )}
            {t('settings:aiSettings.classifyUnclassifiedButton')}
          </Button>
        </div>
      </Surface>

      {/* 3. Embedding Model & Vector Index */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="space-y-0.5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5">
              <Cpu className="size-4 text-accent" />
              <span className="font-semibold text-foreground">{t('settings:aiSettings.embTitle')}</span>
            </div>
            <Chip size="sm" variant="soft" color={hasEmbReady ? 'success' : 'warning'} className="shrink-0">
              {hasEmbReady ? t('settings:aiSettings.embReady') : t('settings:aiSettings.embUnconfigured')}
            </Chip>
          </div>
          <p className="text-muted">{t('settings:aiSettings.embDesc')}</p>
        </div>

        <div className="space-y-2.5">
          <TextField value={embBaseURL} onChange={setEmbBaseURL}>
            <HeroLabel className="text-xs">{t('settings:aiSettings.embBaseUrlLabel')}</HeroLabel>
            <Input
              className="font-mono"
              placeholder="https://api.openai.com/v1"
              variant="primary"
            />
          </TextField>

          <div className="flex flex-wrap items-end gap-2">
            <TextField className="min-w-0 flex-1" type="password" value={embAPIKey} onChange={setEmbAPIKey}>
              <HeroLabel className="text-xs">{t('settings:aiSettings.embApiKeyLabel')}</HeroLabel>
              <Input
                className="font-mono"
                placeholder={
                  hasEmbKey
                    ? t('settings:aiSettings.apiKeyKeepPlaceholder')
                    : t('settings:aiSettings.embApiKeyNewPlaceholder')
                }
                variant="primary"
              />
            </TextField>
            {hasEmbKey && (
              <Button
                size="sm"
                variant="danger-soft"
                isPending={clearingKeyKind === 'emb'}
                isDisabled={clearingKeyKind !== null}
                className="h-9 shrink-0"
                onPress={() => void handleClearOrResetConfig('emb')}
              >
                <TrashBin className="size-3.5" />
                {t('admin:ai.clearSavedApiKey', { defaultValue: 'Clear Saved Key' })}
              </Button>
            )}
            <Button
              size="sm"
              variant="secondary"
              isPending={probingEmb}
              className="h-9 shrink-0"
              onPress={() => void handleProbeModels('embedding')}
            >
              {probingEmb ? <Spinner size="sm" color="current" /> : <ArrowsRotateRight className="size-3.5" />}
              {t('settings:aiSettings.probeButton')}
            </Button>
          </div>
        </div>

        {embProbeErr && (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description className="text-xs break-all">{embProbeErr}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}

        {embProbeRes && (
          <div className="rounded-xl bg-surface/70 px-3 py-1.5 text-[11px] text-muted">
            <Trans
              i18nKey="settings:aiSettings.embProbeFoundCount"
              values={{ count: embProbeRes.total }}
              components={{ strong: <strong className="text-foreground" /> }}
            />
          </div>
        )}

        <AIModelPicker
          label={t('settings:aiSettings.embModelLabel')}
          placeholder={t('settings:aiSettings.embModelPlaceholder')}
          value={embModel}
          onChange={setEmbModel}
          options={embModelOptions}
          emptyHint={t('settings:aiSettings.embEmptyHint')}
        />

        <Disclosure isExpanded={embAdvancedOpen} onExpandedChange={setEmbAdvancedOpen}>
          <Disclosure.Heading>
            <Button slot="trigger" size="sm" variant="ghost" className="px-2 text-muted hover:text-foreground">
              <Gear className="size-3.5" />
              {t('settings:aiSettings.advancedTitle')}
              <Disclosure.Indicator />
            </Button>
          </Disclosure.Heading>
          <Disclosure.Content>
            <Disclosure.Body className="mt-2 rounded-xl border border-border/70 bg-surface/60 p-3 space-y-2">
              <div className="flex items-end gap-2">
                <TextField className="min-w-0 flex-1" value={embUserAgent} onChange={setEmbUserAgent}>
                  <HeroLabel className="text-xs">{t('settings:aiSettings.embUserAgentLabel')}</HeroLabel>
                  <Input
                    className="font-mono text-xs"
                    placeholder={t('settings:aiSettings.userAgentDefaultPlaceholder', { ua: defaultUA })}
                    variant="primary"
                  />
                </TextField>
                {embUserAgent.trim() !== '' && (
                  <Button size="sm" variant="ghost" className="h-9 shrink-0 text-muted" onPress={() => setEmbUserAgent('')}>
                    {t('settings:aiSettings.resetDefault')}
                  </Button>
                )}
              </div>
              <p className="text-[11px] text-muted">{t('settings:aiSettings.embUserAgentHint')}</p>
            </Disclosure.Body>
          </Disclosure.Content>
        </Disclosure>

        <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
          <Switch size="sm" isSelected={wipeOldEmb} onChange={setWipeOldEmb}>
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <HeroLabel className="text-xs text-muted">{t('settings:aiSettings.wipeOldLabel')}</HeroLabel>
            </Switch.Content>
          </Switch>

          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="secondary" isPending={embSaving} onPress={() => void handleSaveEmbConfig()}>
              {embSaving ? <Spinner size="sm" color="current" /> : <FloppyDisk className="size-3.5" />}
              {t('settings:aiSettings.saveEmbButton')}
            </Button>
            <Button size="sm" variant="primary" isPending={reindexing} onPress={() => void handleReindexEmbeddings()}>
              {reindexing ? <Spinner size="sm" color="current" /> : <Sparkles className="size-3.5" />}
              {t('settings:aiSettings.reindexButton')}
            </Button>
          </div>
        </div>

        <Separator />

        <div className="space-y-2">
          {(embModelsQuery.data?.models ?? []).map((m) => {
            const pct =
              m.total_messages > 0 ? Math.min(100, Math.round((m.done_messages / m.total_messages) * 100)) : 100;
            return (
              <div key={m.id} className="rounded-xl border border-border bg-surface p-3 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono font-medium text-foreground">{m.model_name}</span>
                    <Chip size="sm" variant="soft">
                      {t('settings:aiSettings.dimsUnit', { dims: m.dimensions })}
                    </Chip>
                    <Chip
                      size="sm"
                      variant="soft"
                      color={
                        m.status === 'active'
                          ? 'success'
                          : m.status === 'building'
                            ? 'accent'
                            : m.status === 'failed'
                              ? 'danger'
                              : 'default'
                      }
                    >
                      {m.status}
                    </Chip>
                  </div>
                  {m.status !== 'active' && (
                    <Button
                      size="sm"
                      variant="danger-soft"
                      isPending={deletingEmbId === m.id}
                      isDisabled={deletingEmbId !== null}
                      onPress={() => void handleDeleteEmbeddingModel(m.id)}
                    >
                      {t('settings:aiSettings.cleanupButton')}
                    </Button>
                  )}
                </div>

                <div className="flex items-center justify-between font-mono text-[11px] text-muted">
                  <span>{t('settings:aiSettings.indexPrefix', { name: m.index_name })}</span>
                  <span>
                    {m.done_messages}/{m.total_messages} ({pct}%)
                  </span>
                </div>

                {m.status === 'building' && (
                  <ProgressBar aria-label={t('settings:aiSettings.rebuildProgressAria')} color="accent" size="sm" value={pct}>
                    <ProgressBar.Track>
                      <ProgressBar.Fill />
                    </ProgressBar.Track>
                  </ProgressBar>
                )}

                {m.last_error && <div className="text-danger">{m.last_error}</div>}
              </div>
            );
          })}
          {(embModelsQuery.data?.models.length ?? 0) === 0 && (
            <div className="text-muted">{t('settings:aiSettings.emptyIndexes')}</div>
          )}
        </div>
      </Surface>

      {/* Confirm Reset to Default Models AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={confirmResetOpen}
        variant="opaque"
        onOpenChange={setConfirmResetOpen}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>
                {t('admin:ai.resetToEnvDefaults', { defaultValue: 'Reset to Default Models' })}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {t('admin:ai.resetToEnvConfirmDesc', {
                defaultValue:
                  'Remove saved AI endpoint overrides and revert to the built-in default model configuration?',
              })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={clearingKeyKind === 'reset'}
                onPress={() => {
                  setConfirmResetOpen(false);
                  void handleClearOrResetConfig('reset');
                }}
              >
                {t('common:confirm')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}
