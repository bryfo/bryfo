import { lazy, Suspense, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  Spinner,
  Surface,
  toast,
} from '@heroui/react';
import { useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import {
  AnimatedNumber,
  MOTION_SPRING,
  REDUCED_TRANSITION,
} from '@/components/ui/MotionPrimitives';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { commercialApi } from '@/shared/api/commercial';
import { formatLocaleBytes } from '@/shared/i18n';
import { useStepUp } from '../StepUpContext';

const ObjectStorageCard = lazy(() => import('../components/infra/ObjectStorageCard'));
const ObservabilityTuningCard = lazy(() => import('../components/infra/ObservabilityTuningCard'));
const SystemHealthPanel = lazy(() =>
  import('../components/SystemHealthPanel').then((mod) => ({ default: mod.SystemHealthPanel })),
);

export function AdminInfraPage() {
  const { t } = useTranslation(['admin', 'common']);
  const { runWithStepUp } = useStepUp();
  const reduced = useReducedMotion();
  const [errMsg, setErrMsg] = useState<string | null>(null);
  const [confirmGcOpen, setConfirmGcOpen] = useState(false);

  const storageQuery = useQuery({
    queryKey: ['admin', 'storage-stats'],
    queryFn: commercialApi.adminStorageStats,
  });

  const gcMut = useMutation({
    mutationFn: () => runWithStepUp(() => commercialApi.adminTriggerGC()),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:infra.gcTriggered'));
      void storageQuery.refetch();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const stats = storageQuery.data;

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-semibold">{t('admin:infra.title')}</h1>
        <Button
          size="sm"
          variant="primary"
          isDisabled={gcMut.isPending}
          onPress={() => setConfirmGcOpen(true)}
        >
          {gcMut.isPending ? t('common:loading') : t('admin:infra.triggerGC')}
        </Button>
      </div>

      {errMsg && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{errMsg}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {/* Storage Dedupe & On-Demand Metrics */}
      {storageQuery.isLoading ? (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      ) : (
        stats && (
          <m.div
            initial={reduced ? { opacity: 0 } : { opacity: 0, y: 6 }}
            animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
            transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
            className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5"
          >
            <Surface variant="secondary" className="rounded-2xl border border-border p-4">
              <div className="text-xs text-muted">{t('admin:infra.backend')}</div>
              <div className="mt-1.5">
                <Chip size="sm" variant="soft" color="accent">
                  {(stats.dedup.backend || 'local').toUpperCase()}
                </Chip>
              </div>
            </Surface>

            <Surface variant="secondary" className="rounded-2xl border border-border p-4">
              <div className="text-xs text-muted">{t('admin:infra.onDemandThreshold')}</div>
              <div className="mt-1.5 text-lg font-bold tabular-nums">
                {stats.ondemand_threshold_bytes > 0
                  ? formatLocaleBytes(stats.ondemand_threshold_bytes)
                  : t('admin:infra.off')}
              </div>
            </Surface>

            <Surface variant="secondary" className="rounded-2xl border border-border p-4">
              <div className="text-xs text-muted">{t('admin:infra.dedupBlobs')}</div>
              <div className="mt-1.5 text-lg font-bold tabular-nums">
                <AnimatedNumber value={stats.dedup.unique_objects} />
              </div>
              <div className="text-[11px] text-muted">
                {t('admin:infra.refsCount', { count: stats.dedup.total_references })}
              </div>
            </Surface>

            <Surface variant="secondary" className="rounded-2xl border border-border p-4">
              <div className="text-xs text-muted">{t('admin:infra.dedupRatio')}</div>
              <div className="mt-1.5 text-lg font-bold text-success tabular-nums">
                {formatLocaleBytes(stats.dedup.saved_bytes)}
              </div>
              <div className="text-[11px] text-muted">
                {formatLocaleBytes(stats.dedup.stored_bytes)} /{' '}
                {formatLocaleBytes(stats.dedup.logical_bytes)}
              </div>
            </Surface>

            <Surface variant="secondary" className="rounded-2xl border border-border p-4">
              <div className="text-xs text-muted">{t('admin:infra.ephemeralCache')}</div>
              <div className="mt-1.5 text-lg font-bold tabular-nums">
                <AnimatedNumber value={stats.dedup.ephemeral_objects} />
              </div>
            </Surface>
          </m.div>
        )
      )}

      {/* Dynamic Object Storage & Observability / IDLE Configuration */}
      <ErrorBoundary variant="inline">
        <Suspense
          fallback={
            <div className="flex justify-center py-8">
              <Spinner size="sm" />
            </div>
          }
        >
          <div className="grid grid-cols-1 gap-5 xl:grid-cols-2">
            <ObjectStorageCard />
            <ObservabilityTuningCard />
          </div>
        </Suspense>
      </ErrorBoundary>

      {/* Pure Infrastructure Monitoring reusing single-fetch system_status */}
      <ErrorBoundary variant="inline">
        <Suspense
          fallback={
            <div className="flex justify-center py-8">
              <Spinner size="sm" />
            </div>
          }
        >
          <SystemHealthPanel
            onError={setErrMsg}
            systemStatus={stats?.system_status}
            storageBackend={stats?.dedup?.backend}
            isLoadingStatus={storageQuery.isLoading}
            isRefreshingStatus={storageQuery.isFetching}
            onRefreshStatus={() => void storageQuery.refetch()}
          />
        </Suspense>
      </ErrorBoundary>

      {/* GC Secondary Confirmation Dialog */}
      <AlertDialog.Backdrop
        isOpen={confirmGcOpen}
        variant="opaque"
        onOpenChange={setConfirmGcOpen}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>{t('admin:infra.gcConfirmTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {t('admin:infra.gcConfirmDesc')}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                isPending={gcMut.isPending}
                onPress={() => {
                  setConfirmGcOpen(false);
                  gcMut.mutate();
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
