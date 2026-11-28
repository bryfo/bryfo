import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowsRotateRight, Copy, FloppyDisk, Pulse } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  Input,
  Label,
  ListBox,
  Modal,
  Select,
  Separator,
  Spinner,
  Surface,
  TextField,
  toast,
} from '@heroui/react';
import {
  getAdminObservabilityConfig,
  saveAdminObservabilityConfig,
} from '@/lib/api/adminExtras';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { useStepUp } from '../../StepUpContext';

type LogLevel = 'debug' | 'info' | 'warn' | 'error';

export function ObservabilityTuningCard() {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const obsQuery = useQuery({
    queryKey: ['admin', 'infra', 'observability'],
    queryFn: getAdminObservabilityConfig,
  });

  const [logLevel, setLogLevel] = useState<LogLevel>('info');
  const [sentryDsn, setSentryDsn] = useState('');
  const [metricsToken, setMetricsToken] = useState('');
  const [idleActiveMin, setIdleActiveMin] = useState('30');
  const [idlePollMin, setIdlePollMin] = useState('15');
  const [revealedMetricsToken, setRevealedMetricsToken] = useState<string | null>(null);

  useEffect(() => {
    const c = obsQuery.data?.config;
    if (!c) return;
    const lvl = (c.log_level || 'info').toLowerCase();
    if (lvl === 'debug' || lvl === 'info' || lvl === 'warn' || lvl === 'error') {
      setLogLevel(lvl);
    }
    setIdleActiveMin(String(c.idle_active_window_minutes ?? 30));
    setIdlePollMin(String(c.idle_offline_poll_interval_minutes ?? 15));
  }, [obsQuery.data]);

  const saveMut = useMutation({
    mutationFn: (opts?: {
      rotateMetrics?: boolean;
      clearMetrics?: boolean;
      clearSentry?: boolean;
    }) =>
      runWithStepUp(() =>
        saveAdminObservabilityConfig({
          log_level: logLevel,
          sentry_dsn: opts?.clearSentry ? undefined : sentryDsn.trim() || undefined,
          clear_sentry_dsn: opts?.clearSentry || undefined,
          metrics_token:
            opts?.rotateMetrics || opts?.clearMetrics
              ? undefined
              : metricsToken.trim() || undefined,
          rotate_metrics_token: opts?.rotateMetrics || undefined,
          clear_metrics_token: opts?.clearMetrics || undefined,
          idle_active_window_minutes: Math.max(1, Number.parseInt(idleActiveMin, 10) || 30),
          idle_offline_poll_interval_minutes: Math.max(1, Number.parseInt(idlePollMin, 10) || 15),
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      setSentryDsn('');
      setMetricsToken('');
      if (res.generated_metrics_token) {
        setRevealedMetricsToken(res.generated_metrics_token);
      }
      toast.success(t('admin:infra.observability.savedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'infra', 'observability'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'site-policy'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const cfg = obsQuery.data?.config;
  const sourceKey = cfg?.source || 'env';

  const copyToken = async () => {
    if (!revealedMetricsToken) return;
    try {
      await navigator.clipboard.writeText(revealedMetricsToken);
      toast.success(t('common:copied'));
    } catch {
      // ignore clipboard errors
    }
  };

  return (
    <>
      <Surface
        variant="secondary"
        className="space-y-4 rounded-2xl border border-border p-5 text-xs"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-2">
              <Pulse className="size-4 text-accent" />
              <span className="text-sm font-semibold">{t('admin:infra.observability.title')}</span>
            </div>
            <p className="mt-0.5 text-muted">{t('admin:infra.observability.desc')}</p>
          </div>
          <Chip size="sm" variant="soft" color="accent">
            {t(`admin:configSource.${sourceKey}`, { defaultValue: sourceKey })}
          </Chip>
        </div>

        {obsQuery.isLoading ? (
          <div className="flex justify-center py-6">
            <Spinner size="sm" />
          </div>
        ) : (
          <>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Select
                fullWidth
                variant="primary"
                value={logLevel}
                onChange={(k) => {
                  if (k === 'debug' || k === 'info' || k === 'warn' || k === 'error') {
                    setLogLevel(k);
                  }
                }}
              >
                <Label className="text-xs">{t('admin:infra.observability.logLevelLabel')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {(['debug', 'info', 'warn', 'error'] as const).map((lvl) => (
                      <ListBox.Item key={lvl} id={lvl} textValue={lvl.toUpperCase()}>
                        <Label className="font-mono">{lvl.toUpperCase()}</Label>
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>

              <TextField value={idleActiveMin} onChange={setIdleActiveMin}>
                <Label className="text-xs">{t('admin:infra.observability.idleActiveLabel')}</Label>
                <Input className="font-mono" inputMode="numeric" variant="primary" />
              </TextField>

              <TextField value={idlePollMin} onChange={setIdlePollMin}>
                <Label className="text-xs">{t('admin:infra.observability.idlePollLabel')}</Label>
                <Input className="font-mono" inputMode="numeric" variant="primary" />
              </TextField>
            </div>

            <Separator />

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-2">
                <TextField type="password" value={sentryDsn} onChange={setSentryDsn}>
                  <Label className="text-xs">
                    {t('admin:infra.observability.sentryDsnLabel')}{' '}
                    {cfg?.sentry_configured ? t('admin:orders.configuredTag') : ''}
                  </Label>
                  <Input
                    className="font-mono"
                    placeholder={
                      cfg?.sentry_dsn_masked ||
                      (cfg?.sentry_configured
                        ? t('admin:orders.keepExistingPlaceholder')
                        : 'https://...@sentry.example.com/1')
                    }
                    variant="primary"
                  />
                </TextField>
                {cfg?.sentry_configured && (
                  <Button
                    size="sm"
                    variant="ghost"
                    isDisabled={saveMut.isPending}
                    onPress={() => saveMut.mutate({ clearSentry: true })}
                  >
                    {t('admin:infra.observability.clearSentry')}
                  </Button>
                )}
              </div>

              <div className="space-y-2">
                <TextField type="password" value={metricsToken} onChange={setMetricsToken}>
                  <Label className="text-xs">
                    {t('admin:infra.observability.metricsTokenLabel')}{' '}
                    {cfg?.metrics_token_set ? t('admin:orders.configuredTag') : ''}
                  </Label>
                  <Input
                    className="font-mono"
                    placeholder={
                      cfg?.metrics_token_set
                        ? t('admin:orders.keepExistingPlaceholder')
                        : t('admin:infra.observability.metricsTokenPlaceholder')
                    }
                    variant="primary"
                  />
                </TextField>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={saveMut.isPending}
                    onPress={() => saveMut.mutate({ rotateMetrics: true })}
                  >
                    <ArrowsRotateRight className="size-3.5" />
                    {t('admin:infra.observability.rotateMetricsToken')}
                  </Button>
                  {cfg?.metrics_token_set && (
                    <Button
                      size="sm"
                      variant="ghost"
                      isDisabled={saveMut.isPending}
                      onPress={() => saveMut.mutate({ clearMetrics: true })}
                    >
                      {t('admin:infra.observability.clearMetricsToken')}
                    </Button>
                  )}
                </div>
              </div>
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

      {/* One-time generated METRICS_TOKEN modal */}
      <Modal.Backdrop
        isOpen={Boolean(revealedMetricsToken)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setRevealedMetricsToken(null);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>{t('admin:infra.observability.tokenModalTitle')}</Modal.Heading>
            </Modal.Header>
            <Modal.Body className="space-y-3 text-xs">
              <Alert status="warning">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>
                    {t('admin:infra.observability.tokenModalOnceWarn')}
                  </Alert.Description>
                </Alert.Content>
              </Alert>
              <div className="flex items-center justify-between gap-2 rounded-xl border border-border bg-surface p-3">
                <code className="min-w-0 flex-1 break-all font-mono text-xs">
                  {revealedMetricsToken}
                </code>
                <Button size="sm" variant="secondary" onPress={() => void copyToken()}>
                  <Copy className="size-3.5" />
                  {t('common:copy')}
                </Button>
              </div>
            </Modal.Body>
            <Modal.Footer>
              <Button variant="primary" onPress={() => setRevealedMetricsToken(null)}>
                {t('common:close')}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </>
  );
}

export default ObservabilityTuningCard;
