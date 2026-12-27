import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CreditCard, Sparkles } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  Input,
  Label,
  ListBox,
  Select,
  Spinner,
  Switch,
  TextArea,
  TextField,
  toast,
} from '@heroui/react';
import { apiRequest } from '@/lib/api/client';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { commercialApi } from '@/shared/api/commercial';
import { formatLocaleDateTime } from '@/shared/i18n';

interface MyAISettingsPanelProps {
  onCloseModal?: () => void;
}

export function MyAISettingsPanel({ onCloseModal }: MyAISettingsPanelProps = {}) {
  const { t } = useTranslation(['settings', 'common']);
  const navigate = useNavigate();
  const qc = useQueryClient();

  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: () =>
      apiRequest<{ billing_enabled?: boolean; deployment_mode?: string }>('/auth/providers'),
    staleTime: 60_000,
  });

  const cfgQuery = useQuery({
    queryKey: ['my-ai-config'],
    queryFn: commercialApi.getMyAIConfig,
  });

  const isLocalMode =
    providersQuery.data?.deployment_mode === 'local' || Boolean(getDesktopBridge()?.isLocalWorkspace);

  const [mode, setMode] = useState<'site' | 'byok'>(() =>
    getDesktopBridge()?.isLocalWorkspace ? 'byok' : 'site',
  );
  const effectiveMode: 'site' | 'byok' = isLocalMode ? 'byok' : mode;
  const [siteChatModel, setSiteChatModel] = useState('');
  const [byokBaseUrl, setByokBaseUrl] = useState('');
  const [byokApiKey, setByokApiKey] = useState('');
  const [byokChatModel, setByokChatModel] = useState('');
  const [byokClassifyModel, setByokClassifyModel] = useState('');
  const [byokUserAgent, setByokUserAgent] = useState('');
  const [probedModels, setProbedModels] = useState<string[]>([]);
  const [probeFillTarget, setProbeFillTarget] = useState<'chat' | 'classify'>('chat');
  const [writingStyleEnabled, setWritingStyleEnabled] = useState(false);
  const [writingStyleProfile, setWritingStyleProfile] = useState('');
  const [autoPreDraftEnabled, setAutoPreDraftEnabled] = useState(false);
  const [digestEnabled, setDigestEnabled] = useState(false);

  useEffect(() => {
    if (isLocalMode) {
      setMode('byok');
    }
  }, [isLocalMode]);

  useEffect(() => {
    const c = cfgQuery.data?.config;
    if (!c) return;
    setMode(isLocalMode ? 'byok' : c.mode === 'byok' ? 'byok' : 'site');
    setSiteChatModel(c.site_chat_model || '');
    setByokBaseUrl(c.byok_base_url || '');
    setByokChatModel(c.byok_chat_model || '');
    setByokClassifyModel(c.byok_classify_model || '');
    setByokUserAgent(c.byok_user_agent || '');
    setWritingStyleEnabled(Boolean(c.writing_style_enabled));
    setWritingStyleProfile(c.writing_style_profile || '');
    setAutoPreDraftEnabled(Boolean(c.auto_predraft_enabled));
    setDigestEnabled(Boolean(c.digest_enabled));
  }, [cfgQuery.data]);

  const saveMut = useMutation({
    mutationFn: () =>
      commercialApi.saveMyAIConfig({
        mode: effectiveMode,
        site_chat_model: siteChatModel.trim(),
        byok_base_url: byokBaseUrl.trim(),
        byok_api_key: byokApiKey.trim() || undefined,
        byok_chat_model: byokChatModel.trim(),
        byok_classify_model: byokClassifyModel.trim(),
        byok_user_agent: byokUserAgent.trim(),
        writing_style_enabled: writingStyleEnabled,
        writing_style_profile: writingStyleProfile.trim(),
        auto_predraft_enabled: autoPreDraftEnabled,
        digest_enabled: digestEnabled,
      }),
    onSuccess: () => {
      setByokApiKey('');
      void qc.invalidateQueries({ queryKey: ['my-ai-config'] });
      void qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      void qc.invalidateQueries({ queryKey: ['ai', 'digests'] });
      toast.success(t('settings:myAI.saved'));
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const clearByokMut = useMutation({
    mutationFn: () =>
      commercialApi.saveMyAIConfig({
        mode: isLocalMode ? 'byok' : 'site',
        site_chat_model: siteChatModel.trim(),
        byok_base_url: '',
        byok_api_key: '',
        byok_chat_model: '',
        byok_classify_model: '',
        byok_user_agent: '',
        writing_style_enabled: writingStyleEnabled,
        writing_style_profile: writingStyleProfile.trim(),
        auto_predraft_enabled: autoPreDraftEnabled,
        digest_enabled: digestEnabled,
      }),
    onSuccess: () => {
      setMode(isLocalMode ? 'byok' : 'site');
      setByokBaseUrl('');
      setByokApiKey('');
      setByokChatModel('');
      setByokClassifyModel('');
      setByokUserAgent('');
      setProbedModels([]);
      void qc.invalidateQueries({ queryKey: ['my-ai-config'] });
      void qc.invalidateQueries({ queryKey: ['ai', 'status'] });
      toast.success(
        isLocalMode
          ? t('settings:myAI.saved')
          : t('settings:myAI.keyCleared', {
              defaultValue: 'Cleared saved BYOK API key and switched to site AI',
            }),
      );
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const probeMut = useMutation({
    mutationFn: () =>
      commercialApi.probeMyBYOKModels({
        base_url: byokBaseUrl.trim() || undefined,
        api_key: byokApiKey.trim() || undefined,
        user_agent: byokUserAgent.trim() || undefined,
      }),
    onSuccess: (res) => {
      const ids = (res.models || []).map((m) => m.id).slice(0, 50);
      setProbedModels(ids);
      toast.success(t('settings:myAI.probeSuccess', { count: res.total }));
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const learnStyleMut = useMutation({
    mutationFn: () => commercialApi.learnMyWritingStyle(),
    onSuccess: (res) => {
      setWritingStyleProfile(res.writing_style_profile || '');
      setWritingStyleEnabled(res.writing_style_enabled ?? true);
      void qc.invalidateQueries({ queryKey: ['my-ai-config'] });
      toast.success(t('settings:myAI.writingStyle.learnedToast', { count: res.sample_count }));
    },
    onError: (err: Error) => showErrorToast(err),
  });

  if (cfgQuery.isLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    );
  }

  const allowBYOK = cfgQuery.data?.config?.allow_byok ?? true;
  const hasKey = cfgQuery.data?.config?.byok_has_api_key ?? false;
  const siteModels = cfgQuery.data?.site_models ?? [];
  const isSelfHosted = providersQuery.data?.billing_enabled === false;
  const savedBaseUrl = (cfgQuery.data?.config?.byok_base_url || '').trim();
  const baseUrlModifiedWithSavedKey =
    effectiveMode === 'byok' &&
    hasKey &&
    savedBaseUrl !== '' &&
    byokBaseUrl.trim() !== savedBaseUrl &&
    !byokApiKey.trim();

  return (
    <div className="flex flex-col gap-5">
      <div>
        <h3 className="text-base font-semibold text-foreground">{t('settings:myAI.title')}</h3>
        <p className="mt-1 text-xs text-muted">
          {isLocalMode
            ? t('settings:myAI.subtitleLocal', {
                defaultValue:
                  'Configure your own OpenAI-compatible API to enable AI features in Local Mode.',
              })
            : isSelfHosted
              ? t('settings:myAI.subtitleSelfHosted')
              : t('settings:myAI.subtitle')}
        </p>
      </div>

      {!isLocalMode && (
        <div className="flex flex-wrap gap-2">
          <Button
            size="sm"
            variant={mode === 'site' ? 'primary' : 'secondary'}
            onPress={() => setMode('site')}
          >
            {t('settings:myAI.modeSite')}
          </Button>
          <Button
            size="sm"
            variant={mode === 'byok' ? 'primary' : 'secondary'}
            isDisabled={!allowBYOK}
            onPress={() => setMode('byok')}
          >
            {isSelfHosted ? t('settings:myAI.modeBYOKSelfHosted') : t('settings:myAI.modeBYOK')}
          </Button>
        </div>
      )}

      {!isLocalMode && !allowBYOK && (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content className="flex w-full flex-wrap items-center justify-between gap-3">
            <Alert.Description className="text-xs">
              {t('settings:myAI.byokDisabledHint')}
            </Alert.Description>
            {!isSelfHosted && (
              <Button
                size="sm"
                variant="primary"
                onPress={() => {
                  onCloseModal?.();
                  navigate('/billing');
                }}
              >
                <CreditCard className="size-3.5" />
                {t('settings:myAI.upgradePlanButton')}
              </Button>
            )}
          </Alert.Content>
        </Alert>
      )}

      {effectiveMode === 'site' ? (
        <div className="flex flex-col gap-3 rounded-2xl bg-surface-secondary p-4 ring-1 ring-inset ring-border/45">
          {isSelfHosted ? (
            <Alert status="accent">
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Title className="text-xs font-semibold">
                  {t('settings:myAI.selfHostedSiteTitle')}
                </Alert.Title>
                <Alert.Description className="text-xs">
                  {t('settings:myAI.selfHostedSiteDesc')}
                </Alert.Description>
              </Alert.Content>
            </Alert>
          ) : (
            <Select
              fullWidth
              variant="secondary"
              value={siteChatModel || '__auto__'}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) {
                  setSiteChatModel(String(k) === '__auto__' ? '' : String(k));
                }
              }}
            >
              <Label className="text-xs font-medium">{t('settings:myAI.siteModelLabel')}</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="__auto__" textValue={t('settings:myAI.siteModelAuto')}>
                    <Label>{t('settings:myAI.siteModelAuto')}</Label>
                  </ListBox.Item>
                  {siteModels
                    .filter((m) => m.model_id !== '*')
                    .map((m) => {
                      const label = `${m.display_name} (${m.model_id})`;
                      return (
                        <ListBox.Item key={m.model_id} id={m.model_id} textValue={label}>
                          <Label>{label}</Label>
                        </ListBox.Item>
                      );
                    })}
                </ListBox>
              </Select.Popover>
            </Select>
          )}
        </div>
      ) : (
        <div className="flex flex-col gap-3.5 rounded-2xl bg-surface-secondary p-4 ring-1 ring-inset ring-border/45">
          <TextField value={byokBaseUrl} onChange={setByokBaseUrl}>
            <Label>{t('settings:myAI.baseUrlLabel')}</Label>
            <Input placeholder={t('settings:myAI.baseUrlPlaceholder')} />
          </TextField>

          {baseUrlModifiedWithSavedKey && (
            <Alert status="accent">
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Description className="text-xs">
                  {t('settings:myAI.baseUrlChangedKeyHint')}
                </Alert.Description>
              </Alert.Content>
            </Alert>
          )}

          <TextField value={byokApiKey} onChange={setByokApiKey} type="password">
            <Label className="flex items-center gap-2">
              <span>{t('settings:myAI.apiKeyLabel')}</span>
              {hasKey && (
                <Chip size="sm" color="success" variant="soft">
                  {t('settings:myAI.apiKeySet')}
                </Chip>
              )}
            </Label>
            <Input
              placeholder={
                baseUrlModifiedWithSavedKey
                  ? t('settings:myAI.apiKeyReenterPlaceholder')
                  : t('settings:myAI.apiKeyPlaceholder')
              }
            />
          </TextField>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <Button
              size="sm"
              variant="secondary"
              isPending={probeMut.isPending}
              onPress={() => probeMut.mutate()}
            >
              {t('settings:myAI.probeButton')}
            </Button>

            {(hasKey || savedBaseUrl !== '') && (
              <Button
                size="sm"
                variant="danger-soft"
                isPending={clearByokMut.isPending}
                onPress={() => clearByokMut.mutate()}
              >
                {t('settings:myAI.clearKeyButton', { defaultValue: 'Clear Saved BYOK Key' })}
              </Button>
            )}
          </div>

          {probedModels.length > 0 && (
            <div className="space-y-2 rounded-xl bg-surface p-2.5 ring-1 ring-inset ring-border/45">
              <div className="flex items-center justify-between gap-2 text-xs">
                <span className="text-muted">
                  {t('settings:myAI.probeFillTargetLabel', {
                    defaultValue: 'Click model to fill:',
                  })}
                </span>
                <div className="flex gap-1">
                  <Button
                    size="sm"
                    variant={probeFillTarget === 'chat' ? 'primary' : 'secondary'}
                    className="h-6 px-2 text-[11px]"
                    onPress={() => setProbeFillTarget('chat')}
                  >
                    {t('settings:myAI.chatModelLabel')}
                  </Button>
                  <Button
                    size="sm"
                    variant={probeFillTarget === 'classify' ? 'primary' : 'secondary'}
                    className="h-6 px-2 text-[11px]"
                    onPress={() => setProbeFillTarget('classify')}
                  >
                    {t('settings:myAI.classifyModelLabel')}
                  </Button>
                </div>
              </div>
              <div className="flex max-h-28 flex-wrap gap-1.5 overflow-y-auto">
                {probedModels.map((id) => (
                  <button
                    key={id}
                    type="button"
                    onClick={() => {
                      if (probeFillTarget === 'classify') {
                        setByokClassifyModel(id);
                      } else {
                        setByokChatModel(id);
                      }
                    }}
                    className="cursor-pointer rounded-lg border border-border bg-default/60 px-2 py-1 text-xs text-foreground hover:bg-accent/15"
                  >
                    {id}
                  </button>
                ))}
              </div>
            </div>
          )}

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <TextField value={byokChatModel} onChange={setByokChatModel}>
              <Label>{t('settings:myAI.chatModelLabel')}</Label>
              <Input placeholder="gpt-4.1-mini" />
            </TextField>
            <TextField value={byokClassifyModel} onChange={setByokClassifyModel}>
              <Label>{t('settings:myAI.classifyModelLabel')}</Label>
              <Input placeholder="gpt-4.1-nano" />
            </TextField>
          </div>

          <TextField value={byokUserAgent} onChange={setByokUserAgent}>
            <Label>{t('settings:myAI.userAgentLabel')}</Label>
            <Input placeholder="Bryfo/1.0" />
          </TextField>
        </div>
      )}

      {/* Personal Writing Style (Voice Matching) */}
      <div className="flex flex-col gap-3 rounded-2xl bg-surface-secondary p-4 ring-1 ring-inset ring-border/45">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <Sparkles className="size-4 shrink-0 text-accent" />
              <h4 className="text-sm font-semibold text-foreground">
                {t('settings:myAI.writingStyle.title')}
              </h4>
            </div>
            <p className="mt-1 text-xs text-muted">{t('settings:myAI.writingStyle.desc')}</p>
          </div>
          <Button
            size="sm"
            variant="secondary"
            isPending={learnStyleMut.isPending}
            onPress={() => learnStyleMut.mutate()}
          >
            <Sparkles className="size-3.5 text-accent" />
            {t('settings:myAI.writingStyle.learnButton')}
          </Button>
        </div>

        <Switch
          size="sm"
          isSelected={writingStyleEnabled}
          onChange={setWritingStyleEnabled}
        >
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
            <Label className="text-xs font-medium text-foreground">
              {t('settings:myAI.writingStyle.enableLabel')}
            </Label>
          </Switch.Content>
        </Switch>

        <TextField value={writingStyleProfile} onChange={setWritingStyleProfile}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Label className="text-xs">{t('settings:myAI.writingStyle.profileLabel')}</Label>
            {cfgQuery.data?.config?.writing_style_updated_at && (
              <span className="text-[11px] text-muted">
                {t('settings:myAI.writingStyle.updatedAt', {
                  time: formatLocaleDateTime(cfgQuery.data?.config?.writing_style_updated_at || ''),
                })}
              </span>
            )}
          </div>
          <TextArea
            rows={3}
            maxLength={1000}
            variant="primary"
            placeholder={t('settings:myAI.writingStyle.profilePlaceholder')}
            className="text-xs"
          />
        </TextField>

        <p className="text-[11px] text-muted">{t('settings:myAI.writingStyle.privacyNote')}</p>
      </div>

      {/* Proactive AI Automation (Auto Pre-Draft & Twice-Daily Briefs) */}
      <div className="flex flex-col gap-3.5 rounded-2xl bg-surface-secondary p-4 ring-1 ring-inset ring-border/45">
        <div>
          <div className="flex items-center gap-2">
            <Sparkles className="size-4 shrink-0 text-accent" />
            <h4 className="text-sm font-semibold text-foreground">
              {t('settings:myAI.proactive.title')}
            </h4>
          </div>
          <p className="mt-1 text-xs text-muted">{t('settings:myAI.proactive.desc')}</p>
        </div>

        <div className="space-y-1">
          <Switch
            size="sm"
            isSelected={autoPreDraftEnabled}
            onChange={setAutoPreDraftEnabled}
          >
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <Label className="text-xs font-medium text-foreground">
                {t('settings:myAI.proactive.autoPreDraftLabel')}
              </Label>
            </Switch.Content>
          </Switch>
          <p className="pl-10 text-xs text-muted">
            {t('settings:myAI.proactive.autoPreDraftDesc')}
          </p>
        </div>

        <div className="space-y-1">
          <Switch
            size="sm"
            isSelected={digestEnabled}
            onChange={setDigestEnabled}
          >
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <Label className="text-xs font-medium text-foreground">
                {t('settings:myAI.proactive.digestLabel')}
              </Label>
            </Switch.Content>
          </Switch>
          <p className="pl-10 text-xs text-muted">
            {t('settings:myAI.proactive.digestDesc')}
          </p>
        </div>
      </div>

      <div className="flex justify-end">
        <Button variant="primary" isPending={saveMut.isPending} onPress={() => saveMut.mutate()}>
          {t('common:save')}
        </Button>
      </div>
    </div>
  );
}
