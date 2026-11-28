import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FloppyDisk, HardDrive, ShieldCheck } from '@gravity-ui/icons';
import {
  AlertDialog,
  Button,
  Chip,
  Input,
  Label,
  ListBox,
  Select,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import {
  getAdminObjectStorageConfig,
  saveAdminObjectStorageConfig,
  testAdminObjectStorageConfig,
} from '@/lib/api/adminExtras';
import { ApiError } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { useStepUp } from '../../StepUpContext';

const MIB = 1024 * 1024;

export function ObjectStorageCard() {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const storageCfgQuery = useQuery({
    queryKey: ['admin', 'infra', 'storage-config'],
    queryFn: getAdminObjectStorageConfig,
  });

  const [backend, setBackend] = useState<'local' | 's3'>('local');
  const [endpoint, setEndpoint] = useState('');
  const [bucket, setBucket] = useState('');
  const [region, setRegion] = useState('auto');
  const [accessKeyId, setAccessKeyId] = useState('');
  const [secretAccessKey, setSecretAccessKey] = useState('');
  const [forcePathStyle, setForcePathStyle] = useState(false);
  const [presignDownload, setPresignDownload] = useState(false);
  const [ondemandMiB, setOndemandMiB] = useState('0');
  const [pendingForceSave, setPendingForceSave] = useState<{ clearSecret: boolean } | null>(null);

  useEffect(() => {
    const c = storageCfgQuery.data?.config;
    if (!c) return;
    setBackend(c.backend === 's3' ? 's3' : 'local');
    setEndpoint(c.s3_endpoint || '');
    setBucket(c.s3_bucket || '');
    setRegion(c.s3_region || 'auto');
    setAccessKeyId(c.s3_access_key_id || '');
    setForcePathStyle(Boolean(c.s3_force_path_style));
    setPresignDownload(Boolean(c.s3_presign_download));
    const mib =
      c.ondemand_threshold_bytes > 0
        ? Number((c.ondemand_threshold_bytes / MIB).toFixed(2))
        : 0;
    setOndemandMiB(String(mib));
  }, [storageCfgQuery.data]);

  const saveMut = useMutation({
    mutationFn: (opts: { clearSecret?: boolean; force?: boolean }) => {
      const clearSecret = Boolean(opts.clearSecret);
      const parsedMiB = Math.max(0, Number.parseFloat(ondemandMiB) || 0);
      return runWithStepUp(() =>
        saveAdminObjectStorageConfig({
          backend,
          s3_endpoint: endpoint.trim(),
          s3_bucket: bucket.trim(),
          s3_region: region.trim() || 'auto',
          s3_access_key_id: accessKeyId.trim(),
          s3_secret_access_key: clearSecret ? undefined : secretAccessKey.trim() || undefined,
          clear_secret: clearSecret || undefined,
          s3_force_path_style: forcePathStyle,
          s3_presign_download: presignDownload,
          ondemand_threshold_bytes: Math.round(parsedMiB * MIB),
          force: opts.force || undefined,
        }),
      );
    },
    onSuccess: (res) => {
      if (!res) return;
      setPendingForceSave(null);
      setSecretAccessKey('');
      toast.success(t('admin:infra.storageConfig.savedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'infra', 'storage-config'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'storage-stats'] });
    },
    onError: (err: Error, vars) => {
      if (err instanceof ApiError && err.code === 'STORAGE_BUCKET_IN_USE' && !vars.force) {
        setPendingForceSave({ clearSecret: Boolean(vars.clearSecret) });
        return;
      }
      showErrorToast(err);
    },
  });

  const testMut = useMutation({
    mutationFn: () =>
      runWithStepUp(() =>
        testAdminObjectStorageConfig({
          s3_endpoint: endpoint.trim() || undefined,
          s3_bucket: bucket.trim() || undefined,
          s3_region: region.trim() || undefined,
          s3_access_key_id: accessKeyId.trim() || undefined,
          s3_secret_access_key: secretAccessKey.trim() || undefined,
          s3_force_path_style: forcePathStyle,
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:infra.storageConfig.testSuccessToast'));
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const cfg = storageCfgQuery.data?.config;
  const sourceKey = cfg?.source || 'env';

  return (
    <Surface
      variant="secondary"
      className="space-y-4 rounded-2xl border border-border p-5 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <div className="flex items-center gap-2">
            <HardDrive className="size-4 text-accent" />
            <span className="text-sm font-semibold">{t('admin:infra.storageConfig.title')}</span>
          </div>
          <p className="mt-0.5 text-muted">{t('admin:infra.storageConfig.desc')}</p>
        </div>
        <Chip size="sm" variant="soft" color="accent">
          {t(`admin:configSource.${sourceKey}`, { defaultValue: sourceKey })}
        </Chip>
      </div>

      {storageCfgQuery.isLoading ? (
        <div className="flex justify-center py-6">
          <Spinner size="sm" />
        </div>
      ) : (
        <>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Select
              fullWidth
              variant="primary"
              value={backend}
              onChange={(k) => {
                if (k === 'local' || k === 's3') setBackend(k);
              }}
            >
              <Label className="text-xs">{t('admin:infra.storageConfig.backendLabel')}</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="local" textValue={t('admin:infra.storageConfig.backendLocal')}>
                    <Label>{t('admin:infra.storageConfig.backendLocal')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="s3" textValue={t('admin:infra.storageConfig.backendS3')}>
                    <Label>{t('admin:infra.storageConfig.backendS3')}</Label>
                  </ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>

            <TextField value={ondemandMiB} onChange={setOndemandMiB}>
              <Label className="text-xs">
                {t('admin:infra.storageConfig.ondemandThresholdMiBLabel')}
              </Label>
              <Input className="font-mono" inputMode="decimal" placeholder="0" variant="primary" />
            </TextField>
          </div>

          {backend === 's3' && (
            <div className="space-y-3 rounded-xl border border-border/70 bg-surface p-4">
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                <TextField className="sm:col-span-2" value={endpoint} onChange={setEndpoint}>
                  <Label className="text-xs">{t('admin:infra.storageConfig.endpointLabel')}</Label>
                  <Input
                    className="font-mono"
                    placeholder="https://<account>.r2.cloudflarestorage.com"
                    variant="primary"
                  />
                </TextField>

                <TextField value={region} onChange={setRegion}>
                  <Label className="text-xs">{t('admin:infra.storageConfig.regionLabel')}</Label>
                  <Input className="font-mono" placeholder="auto" variant="primary" />
                </TextField>
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                <TextField value={bucket} onChange={setBucket}>
                  <Label className="text-xs">{t('admin:infra.storageConfig.bucketLabel')}</Label>
                  <Input className="font-mono" placeholder="bryfo-blobs" variant="primary" />
                </TextField>

                <TextField value={accessKeyId} onChange={setAccessKeyId}>
                  <Label className="text-xs">
                    {t('admin:infra.storageConfig.accessKeyLabel')}
                  </Label>
                  <Input className="font-mono" variant="primary" />
                </TextField>

                <TextField
                  type="password"
                  value={secretAccessKey}
                  onChange={setSecretAccessKey}
                >
                  <Label className="text-xs">
                    {t('admin:infra.storageConfig.secretKeyLabel')}{' '}
                    {cfg?.s3_secret_set ? t('admin:orders.configuredTag') : ''}
                  </Label>
                  <Input
                    className="font-mono"
                    placeholder={
                      cfg?.s3_secret_set ? t('admin:orders.keepExistingPlaceholder') : ''
                    }
                    variant="primary"
                  />
                </TextField>
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <div className="flex items-center justify-between gap-3 rounded-xl border border-border/70 bg-default/25 p-3">
                  <span>{t('admin:infra.storageConfig.forcePathStyleLabel')}</span>
                  <Switch isSelected={forcePathStyle} onChange={setForcePathStyle}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                    </Switch.Content>
                  </Switch>
                </div>

                <div className="flex items-center justify-between gap-3 rounded-xl border border-border/70 bg-default/25 p-3">
                  <span>{t('admin:infra.storageConfig.presignDownloadLabel')}</span>
                  <Switch isSelected={presignDownload} onChange={setPresignDownload}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                    </Switch.Content>
                  </Switch>
                </div>
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
            <div>
              {backend === 's3' && (
                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={!bucket.trim() || testMut.isPending}
                  onPress={() => testMut.mutate()}
                >
                  <ShieldCheck className="size-3.5" />
                  {testMut.isPending
                    ? t('common:loading')
                    : t('admin:infra.storageConfig.testButton')}
                </Button>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {cfg?.s3_secret_set && (
                <Button
                  size="sm"
                  variant="ghost"
                  isDisabled={saveMut.isPending}
                  onPress={() => saveMut.mutate({ clearSecret: true })}
                >
                  {t('admin:infra.storageConfig.clearSecret')}
                </Button>
              )}
              <Button
                size="sm"
                variant="primary"
                isDisabled={saveMut.isPending}
                onPress={() => saveMut.mutate({ clearSecret: false })}
              >
                <FloppyDisk className="size-3.5" />
                {saveMut.isPending ? t('common:saving') : t('common:save')}
              </Button>
            </div>
          </div>
        </>
      )}

      <AlertDialog.Backdrop
        isOpen={Boolean(pendingForceSave)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setPendingForceSave(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>
                {t('admin:infra.storageConfig.bucketInUseConfirmTitle')}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs leading-relaxed text-muted">
              {t('admin:infra.storageConfig.bucketInUseConfirmDesc')}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isDisabled={saveMut.isPending}
                onPress={() => {
                  const next = pendingForceSave;
                  setPendingForceSave(null);
                  if (next) {
                    saveMut.mutate({ clearSecret: next.clearSecret, force: true });
                  }
                }}
              >
                {t('admin:infra.storageConfig.bucketInUseConfirmAction')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </Surface>
  );
}

export default ObjectStorageCard;
