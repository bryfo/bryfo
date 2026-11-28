import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FloppyDisk, Shield } from '@gravity-ui/icons';
import {
  Button,
  Chip,
  Input,
  Label,
  Spinner,
  Surface,
  TextField,
  toast,
} from '@heroui/react';
import { getAdminTurnstileConfig, saveAdminTurnstileConfig } from '@/lib/api/adminExtras';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { useStepUp } from '../../StepUpContext';

export function TurnstileSettingsCard() {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const turnstileQuery = useQuery({
    queryKey: ['admin', 'security', 'turnstile'],
    queryFn: getAdminTurnstileConfig,
  });

  const [siteKey, setSiteKey] = useState('');
  const [secretKey, setSecretKey] = useState('');

  useEffect(() => {
    const c = turnstileQuery.data?.config;
    if (!c) return;
    setSiteKey(c.site_key || '');
  }, [turnstileQuery.data]);

  const saveMut = useMutation({
    mutationFn: (clearSecret: boolean) =>
      runWithStepUp(() =>
        saveAdminTurnstileConfig({
          site_key: siteKey.trim(),
          secret_key: clearSecret ? undefined : secretKey.trim() || undefined,
          clear_secret: clearSecret || undefined,
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      setSecretKey('');
      toast.success(t('admin:security.turnstile.savedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'security', 'turnstile'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'site-policy'] });
      void qc.invalidateQueries({ queryKey: ['auth', 'providers'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const cfg = turnstileQuery.data?.config;
  const sourceKey = cfg?.source || 'none';
  const configured = Boolean(cfg?.site_key && cfg?.secret_set);

  return (
    <Surface
      variant="secondary"
      className="flex flex-col justify-between space-y-4 rounded-2xl border border-border p-5 text-xs"
    >
      <div className="space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-2">
              <Shield className="size-4 text-accent" />
              <span className="text-sm font-semibold">{t('admin:security.turnstile.title')}</span>
            </div>
            <p className="mt-0.5 text-muted">{t('admin:security.turnstile.desc')}</p>
          </div>
          <Chip size="sm" variant="soft" color={configured ? 'success' : 'default'}>
            {t(`admin:configSource.${sourceKey}`, { defaultValue: sourceKey })}
          </Chip>
        </div>

        {turnstileQuery.isLoading ? (
          <div className="flex justify-center py-6">
            <Spinner size="sm" />
          </div>
        ) : (
          <div className="space-y-2.5">
            <TextField value={siteKey} onChange={setSiteKey}>
              <Label className="text-xs">{t('admin:security.turnstile.siteKeyLabel')}</Label>
              <Input className="font-mono" placeholder="0x4AAAAAA..." variant="primary" />
            </TextField>

            <TextField type="password" value={secretKey} onChange={setSecretKey}>
              <Label className="text-xs">
                {t('admin:security.turnstile.secretKeyLabel')}{' '}
                {cfg?.secret_set ? t('admin:orders.configuredTag') : ''}
              </Label>
              <Input
                className="font-mono"
                placeholder={
                  cfg?.secret_set ? t('admin:orders.keepExistingPlaceholder') : '0x4AAAAAA...'
                }
                variant="primary"
              />
            </TextField>
          </div>
        )}
      </div>

      <div className="flex flex-wrap items-center justify-end gap-2">
        {cfg?.secret_set && (
          <Button
            size="sm"
            variant="ghost"
            isDisabled={saveMut.isPending}
            onPress={() => saveMut.mutate(true)}
          >
            {t('admin:security.turnstile.clearSecret')}
          </Button>
        )}
        <Button
          size="sm"
          variant="primary"
          isDisabled={saveMut.isPending}
          onPress={() => saveMut.mutate(false)}
        >
          <FloppyDisk className="size-3.5" />
          {saveMut.isPending ? t('common:saving') : t('common:save')}
        </Button>
      </div>
    </Surface>
  );
}

export default TurnstileSettingsCard;
