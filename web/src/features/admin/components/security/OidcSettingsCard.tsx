import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Copy, FloppyDisk, Globe, ShieldCheck } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  Input,
  Label,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import {
  getAdminOIDCConfig,
  saveAdminOIDCConfig,
  testAdminOIDCConfig,
  type AdminOIDCTestResult,
} from '@/lib/api/adminExtras';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { useStepUp } from '../../StepUpContext';

export function OidcSettingsCard() {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const oidcQuery = useQuery({
    queryKey: ['admin', 'security', 'oidc'],
    queryFn: getAdminOIDCConfig,
  });

  const [enabled, setEnabled] = useState(false);
  const [autoRegister, setAutoRegister] = useState(false);
  const [providerName, setProviderName] = useState('');
  const [issuerUrl, setIssuerUrl] = useState('');
  const [clientId, setClientId] = useState('');
  const [clientSecret, setClientSecret] = useState('');
  const [discoveryResult, setDiscoveryResult] = useState<AdminOIDCTestResult | null>(null);

  useEffect(() => {
    const c = oidcQuery.data?.config;
    if (!c) return;
    setEnabled(Boolean(c.enabled));
    setAutoRegister(Boolean(c.auto_register));
    setProviderName(c.provider_name || '');
    setIssuerUrl(c.issuer_url || '');
    setClientId(c.client_id || '');
  }, [oidcQuery.data]);

  const saveMut = useMutation({
    mutationFn: (clearSecret: boolean) =>
      runWithStepUp(() =>
        saveAdminOIDCConfig({
          enabled,
          auto_register: autoRegister,
          provider_name: providerName.trim(),
          issuer_url: issuerUrl.trim(),
          client_id: clientId.trim(),
          client_secret: clearSecret ? undefined : clientSecret.trim() || undefined,
          clear_secret: clearSecret || undefined,
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      setClientSecret('');
      toast.success(t('admin:security.oidc.savedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'security', 'oidc'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'site-policy'] });
      void qc.invalidateQueries({ queryKey: ['auth', 'providers'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const testMut = useMutation({
    mutationFn: () => runWithStepUp(() => testAdminOIDCConfig(issuerUrl.trim() || undefined)),
    onSuccess: (res) => {
      if (!res) return;
      setDiscoveryResult(res);
      toast.success(t('admin:security.oidc.testSuccessToast'));
    },
    onError: (err: Error) => {
      setDiscoveryResult(null);
      showErrorToast(err);
    },
  });

  const cfg = oidcQuery.data?.config;
  const sourceKey = cfg?.source || 'none';
  const callbackUrl =
    cfg?.callback_url ||
    (typeof window !== 'undefined' ? `${window.location.origin}/api/v1/auth/oidc/callback` : '');

  const copyCallback = async () => {
    if (!callbackUrl) return;
    try {
      await navigator.clipboard.writeText(callbackUrl);
      toast.success(t('common:copied'));
    } catch {
      // ignore clipboard errors
    }
  };

  return (
    <Surface
      variant="secondary"
      className="space-y-3.5 rounded-2xl border border-border p-5 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <div className="flex items-center gap-2">
            <Globe className="size-4 text-accent" />
            <span className="text-sm font-semibold">{t('admin:security.oidc.title')}</span>
          </div>
          <p className="mt-0.5 text-muted">{t('admin:security.oidc.desc')}</p>
        </div>
        <Chip
          size="sm"
          variant="soft"
          color={cfg?.enabled ? 'success' : 'default'}
        >
          {t(`admin:configSource.${sourceKey}`, { defaultValue: sourceKey })}
        </Chip>
      </div>

      {oidcQuery.isLoading ? (
        <div className="flex justify-center py-6">
          <Spinner size="sm" />
        </div>
      ) : (
        <>
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <div className="flex items-center justify-between gap-3 rounded-xl border border-border/70 bg-surface p-3">
              <span className="font-medium">{t('admin:security.oidc.enableLabel')}</span>
              <Switch isSelected={enabled} onChange={setEnabled}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                </Switch.Content>
              </Switch>
            </div>

            <div className="flex items-center justify-between gap-3 rounded-xl border border-border/70 bg-surface p-3">
              <span className="font-medium">{t('admin:security.oidc.autoRegisterLabel')}</span>
              <Switch isSelected={autoRegister} onChange={setAutoRegister}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                </Switch.Content>
              </Switch>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <TextField value={providerName} onChange={setProviderName}>
              <Label className="text-xs">{t('admin:security.oidc.providerNameLabel')}</Label>
              <Input placeholder="Okta / Authentik / Keycloak" variant="primary" />
            </TextField>

            <TextField value={issuerUrl} onChange={setIssuerUrl}>
              <Label className="text-xs">{t('admin:security.oidc.issuerUrlLabel')}</Label>
              <Input
                className="font-mono"
                placeholder="https://idp.example.com"
                variant="primary"
              />
            </TextField>

            <TextField value={clientId} onChange={setClientId}>
              <Label className="text-xs">{t('admin:security.oidc.clientIdLabel')}</Label>
              <Input className="font-mono" variant="primary" />
            </TextField>

            <TextField type="password" value={clientSecret} onChange={setClientSecret}>
              <Label className="text-xs">
                {t('admin:security.oidc.clientSecretLabel')}{' '}
                {cfg?.secret_set ? t('admin:orders.configuredTag') : ''}
              </Label>
              <Input
                className="font-mono"
                placeholder={
                  cfg?.secret_set
                    ? t('admin:orders.keepExistingPlaceholder')
                    : t('admin:security.oidc.clientSecretPlaceholder')
                }
                variant="primary"
              />
            </TextField>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border/70 bg-surface px-3 py-2">
            <div className="min-w-0 flex-1">
              <div className="text-[11px] text-muted">{t('admin:security.oidc.callbackUrlLabel')}</div>
              <div className="truncate font-mono text-xs text-foreground">{callbackUrl}</div>
            </div>
            <Button size="sm" variant="secondary" onPress={() => void copyCallback()}>
              <Copy className="size-3.5" />
              {t('common:copy')}
            </Button>
          </div>

          {discoveryResult && (
            <Alert status="success">
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Title className="text-xs font-semibold">
                  {t('admin:security.oidc.discoveryVerifiedTitle')}
                </Alert.Title>
                <Alert.Description className="mt-1 space-y-0.5 font-mono text-[11px] break-all">
                  <div>issuer: {discoveryResult.issuer}</div>
                  <div>auth: {discoveryResult.authorization_endpoint}</div>
                  <div>token: {discoveryResult.token_endpoint}</div>
                </Alert.Description>
              </Alert.Content>
            </Alert>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
            <Button
              size="sm"
              variant="secondary"
              isDisabled={!issuerUrl.trim() || testMut.isPending}
              onPress={() => testMut.mutate()}
            >
              <ShieldCheck className="size-3.5" />
              {testMut.isPending ? t('common:loading') : t('admin:security.oidc.testButton')}
            </Button>

            <div className="flex flex-wrap items-center gap-2">
              {cfg?.secret_set && (
                <Button
                  size="sm"
                  variant="ghost"
                  isDisabled={saveMut.isPending}
                  onPress={() => saveMut.mutate(true)}
                >
                  {t('admin:security.oidc.clearSecret')}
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
          </div>
        </>
      )}
    </Surface>
  );
}

export default OidcSettingsCard;
