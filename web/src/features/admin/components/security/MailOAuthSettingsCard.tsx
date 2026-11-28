import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { At, Copy, FloppyDisk } from '@gravity-ui/icons';
import {
  Button,
  Chip,
  Input,
  Label,
  Separator,
  Spinner,
  Surface,
  TextField,
  toast,
} from '@heroui/react';
import { getAdminMailOAuthConfig, saveAdminMailOAuthConfig } from '@/lib/api/adminExtras';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { useStepUp } from '../../StepUpContext';

export function MailOAuthSettingsCard() {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const oauthQuery = useQuery({
    queryKey: ['admin', 'security', 'oauth'],
    queryFn: getAdminMailOAuthConfig,
  });

  const [googleClientId, setGoogleClientId] = useState('');
  const [googleSecret, setGoogleSecret] = useState('');
  const [msClientId, setMsClientId] = useState('');
  const [msSecret, setMsSecret] = useState('');

  useEffect(() => {
    const c = oauthQuery.data?.config;
    if (!c) return;
    setGoogleClientId(c.google_client_id || '');
    setMsClientId(c.microsoft_client_id || '');
  }, [oauthQuery.data]);

  const saveMut = useMutation({
    mutationFn: (opts?: { clearGoogle?: boolean; clearMicrosoft?: boolean }) =>
      runWithStepUp(() =>
        saveAdminMailOAuthConfig({
          google_client_id: googleClientId.trim(),
          google_client_secret: opts?.clearGoogle
            ? undefined
            : googleSecret.trim() || undefined,
          clear_google_secret: opts?.clearGoogle || undefined,
          microsoft_client_id: msClientId.trim(),
          microsoft_client_secret: opts?.clearMicrosoft
            ? undefined
            : msSecret.trim() || undefined,
          clear_microsoft_secret: opts?.clearMicrosoft || undefined,
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      setGoogleSecret('');
      setMsSecret('');
      toast.success(t('admin:security.oauth.savedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'security', 'oauth'] });
      void qc.invalidateQueries({ queryKey: ['mail', 'oauth-providers'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const cfg = oauthQuery.data?.config;
  const sourceKey = cfg?.source || 'none';
  const configured = Boolean(
    (cfg?.google_client_id && cfg?.google_secret_set) ||
      (cfg?.microsoft_client_id && cfg?.microsoft_secret_set),
  );

  const copyUrl = async (url: string) => {
    if (!url) return;
    try {
      await navigator.clipboard.writeText(url);
      toast.success(t('common:copied'));
    } catch {
      // ignore clipboard errors
    }
  };

  return (
    <Surface
      variant="secondary"
      className="space-y-4 rounded-2xl border border-border p-5 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <div className="flex items-center gap-2">
            <At className="size-4 text-accent" />
            <span className="text-sm font-semibold">{t('admin:security.oauth.title')}</span>
          </div>
          <p className="mt-0.5 text-muted">{t('admin:security.oauth.desc')}</p>
        </div>
        <Chip size="sm" variant="soft" color={configured ? 'success' : 'default'}>
          {t(`admin:configSource.${sourceKey}`, { defaultValue: sourceKey })}
        </Chip>
      </div>

      {oauthQuery.isLoading ? (
        <div className="flex justify-center py-6">
          <Spinner size="sm" />
        </div>
      ) : (
        <>
          {/* Google XOAUTH2 */}
          <div className="space-y-2.5">
            <div className="font-semibold text-foreground">
              {t('admin:security.oauth.googleTitle')}
            </div>
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <TextField value={googleClientId} onChange={setGoogleClientId}>
                <Label className="text-xs">{t('admin:security.oauth.clientIdLabel')}</Label>
                <Input
                  className="font-mono"
                  placeholder="...apps.googleusercontent.com"
                  variant="primary"
                />
              </TextField>

              <TextField type="password" value={googleSecret} onChange={setGoogleSecret}>
                <Label className="text-xs">
                  {t('admin:security.oauth.clientSecretLabel')}{' '}
                  {cfg?.google_secret_set ? t('admin:orders.configuredTag') : ''}
                </Label>
                <Input
                  className="font-mono"
                  placeholder={
                    cfg?.google_secret_set
                      ? t('admin:orders.keepExistingPlaceholder')
                      : 'GOCSPX-...'
                  }
                  variant="primary"
                />
              </TextField>
            </div>

            {cfg?.google_redirect_url && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border/70 bg-surface px-3 py-2">
                <div className="min-w-0 flex-1">
                  <div className="text-[11px] text-muted">
                    {t('admin:security.oauth.redirectUrlLabel')}
                  </div>
                  <div className="truncate font-mono text-xs">{cfg.google_redirect_url}</div>
                </div>
                <Button
                  size="sm"
                  variant="secondary"
                  onPress={() => void copyUrl(cfg.google_redirect_url)}
                >
                  <Copy className="size-3.5" />
                  {t('common:copy')}
                </Button>
              </div>
            )}

            {cfg?.google_secret_set && (
              <div className="flex justify-end">
                <Button
                  size="sm"
                  variant="ghost"
                  isDisabled={saveMut.isPending}
                  onPress={() => saveMut.mutate({ clearGoogle: true })}
                >
                  {t('admin:security.oauth.clearGoogleSecret')}
                </Button>
              </div>
            )}
          </div>

          <Separator />

          {/* Microsoft XOAUTH2 */}
          <div className="space-y-2.5">
            <div className="font-semibold text-foreground">
              {t('admin:security.oauth.microsoftTitle')}
            </div>
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <TextField value={msClientId} onChange={setMsClientId}>
                <Label className="text-xs">{t('admin:security.oauth.clientIdLabel')}</Label>
                <Input
                  className="font-mono"
                  placeholder="00000000-0000-0000-0000-000000000000"
                  variant="primary"
                />
              </TextField>

              <TextField type="password" value={msSecret} onChange={setMsSecret}>
                <Label className="text-xs">
                  {t('admin:security.oauth.clientSecretLabel')}{' '}
                  {cfg?.microsoft_secret_set ? t('admin:orders.configuredTag') : ''}
                </Label>
                <Input
                  className="font-mono"
                  placeholder={
                    cfg?.microsoft_secret_set ? t('admin:orders.keepExistingPlaceholder') : ''
                  }
                  variant="primary"
                />
              </TextField>
            </div>

            {cfg?.microsoft_redirect_url && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border/70 bg-surface px-3 py-2">
                <div className="min-w-0 flex-1">
                  <div className="text-[11px] text-muted">
                    {t('admin:security.oauth.redirectUrlLabel')}
                  </div>
                  <div className="truncate font-mono text-xs">{cfg.microsoft_redirect_url}</div>
                </div>
                <Button
                  size="sm"
                  variant="secondary"
                  onPress={() => void copyUrl(cfg.microsoft_redirect_url)}
                >
                  <Copy className="size-3.5" />
                  {t('common:copy')}
                </Button>
              </div>
            )}

            {cfg?.microsoft_secret_set && (
              <div className="flex justify-end">
                <Button
                  size="sm"
                  variant="ghost"
                  isDisabled={saveMut.isPending}
                  onPress={() => saveMut.mutate({ clearMicrosoft: true })}
                >
                  {t('admin:security.oauth.clearMicrosoftSecret')}
                </Button>
              </div>
            )}
          </div>

          <div className="flex justify-end pt-1">
            <Button
              size="sm"
              variant="primary"
              isDisabled={saveMut.isPending}
              onPress={() => saveMut.mutate({})}
            >
              <FloppyDisk className="size-3.5" />
              {saveMut.isPending ? t('common:saving') : t('common:save')}
            </Button>
          </div>
        </>
      )}
    </Surface>
  );
}

export default MailOAuthSettingsCard;
