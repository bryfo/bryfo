import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import {
  ArrowsRotateRight,
  CircleCheck,
  Clock,
  Cpu,
  Database,
  HardDrive,
  Pulse,
  Server,
  TrashBin,
  TriangleExclamation,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  ProgressBar,
  Spinner,
  Surface,
  toast,
} from '@heroui/react';
import {
  actOnQueueTask,
  clearArchivedQueueTasks,
  getSystemStatus,
  retryArchivedQueueTasks,
  useStepUp,
  type SystemStatus,
} from '@/lib/api/adminExtras';
import { formatLocaleBytes, formatLocaleDateTime, formatLocaleNumber } from '@/shared/i18n';
import { useInlineStepUp } from '@/components/settings/SecuritySettingsPanel';

interface SystemHealthPanelProps {
  onError: (msg: string | null) => void;
  systemStatus?: SystemStatus | null;
  storageBackend?: string;
  isLoadingStatus?: boolean;
  isRefreshingStatus?: boolean;
  onRefreshStatus?: () => void;
}

function ratioColor(ratio: number): 'success' | 'warning' | 'danger' {
  if (ratio >= 0.85) return 'danger';
  if (ratio >= 0.65) return 'warning';
  return 'success';
}

function localizeOperationalWarning(
  warning: string,
  t: TFunction<readonly ['settings', 'common']>,
): string {
  if (warning === 'PostgreSQL 连接或状态采集异常') {
    return t('settings:systemHealth.warnings.postgres');
  }
  if (warning === 'Valkey 连接或状态采集异常') {
    return t('settings:systemHealth.warnings.valkey');
  }
  if (warning === 'asynq 任务队列状态采集异常') {
    return t('settings:systemHealth.warnings.asynq');
  }
  const valkeyMem = warning.match(/^Valkey 内存使用率已达 ([\d.]+)%/);
  if (valkeyMem) {
    return t('settings:systemHealth.warnings.valkeyMemory', { pct: valkeyMem[1] });
  }
  const archived = warning.match(/^asynq 队列存在 (\d+) 个已归档失败任务/);
  if (archived) {
    return t('settings:systemHealth.warnings.archivedTasks', { count: Number(archived[1]) });
  }
  const accErrors = warning.match(/^存在 (\d+) 个邮箱账号最近同步报错$/);
  if (accErrors) {
    return t('settings:systemHealth.warnings.accountErrors', { count: Number(accErrors[1]) });
  }
  const blobErr = warning.match(/^Blob 存储统计异常:\s*(.+)$/);
  if (blobErr) {
    return t('settings:systemHealth.warnings.blobStat', { error: blobErr[1] });
  }
  const blobDisk = warning.match(/^Blob 所在文件系统使用率已达 ([\d.]+)%$/);
  if (blobDisk) {
    return t('settings:systemHealth.warnings.blobDisk', { pct: blobDisk[1] });
  }
  return warning;
}

export function SystemHealthPanel({
  onError,
  systemStatus,
  storageBackend,
  isLoadingStatus,
  isRefreshingStatus,
  onRefreshStatus,
}: SystemHealthPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const adminStepUp = useStepUp();
  const inlineStepUp = useInlineStepUp();
  const runWithStepUp = adminStepUp.hasStepUpProvider
    ? adminStepUp.runWithStepUp
    : inlineStepUp.runWithStepUp;
  const stepUpElement = adminStepUp.hasStepUpProvider ? null : inlineStepUp.stepUpElement;

  const [queueBusy, setQueueBusy] = useState<string | null>(null);
  const [confirmClearArchivedOpen, setConfirmClearArchivedOpen] = useState(false);

  const useExternalStatus = systemStatus !== undefined && systemStatus !== null;

  const statusQuery = useQuery({
    queryKey: ['admin', 'system', 'status'],
    queryFn: getSystemStatus,
    enabled: !useExternalStatus,
  });

  function formatDuration(seconds: number): string {
    if (!Number.isFinite(seconds) || seconds < 0) return '-';
    const s = Math.floor(seconds);
    const days = Math.floor(s / 86400);
    const hours = Math.floor((s % 86400) / 3600);
    const mins = Math.floor((s % 3600) / 60);
    if (days > 0) {
      return t('settings:systemHealth.durationDaysHoursMins', { days, hours, mins });
    }
    if (hours > 0) {
      return t('settings:systemHealth.durationHoursMins', { hours, mins });
    }
    return t('settings:systemHealth.durationMinsSecs', { mins, secs: s % 60 });
  }

  const st = useExternalStatus ? (systemStatus ?? undefined) : statusQuery.data;
  const loading = useExternalStatus ? Boolean(isLoadingStatus && !st) : statusQuery.isLoading;
  const fetching = useExternalStatus ? Boolean(isRefreshingStatus) : statusQuery.isFetching;
  const archivedTotal = (st?.queues.queues ?? []).reduce((sum, q) => sum + (q.archived || 0), 0);

  const isS3Storage =
    (storageBackend || st?.blob_storage.backend || '').toLowerCase() === 's3' ||
    st?.blob_storage.dir === 's3';

  async function refreshQueuePanels() {
    if (onRefreshStatus) {
      onRefreshStatus();
    } else {
      await qc.invalidateQueries({ queryKey: ['admin', 'system', 'status'] });
    }
    await qc.invalidateQueries({ queryKey: ['admin', 'storage-stats'] });
  }

  async function handleRetryAllArchived() {
    onError(null);
    setQueueBusy('retry-all');
    try {
      const res = await runWithStepUp(() => retryArchivedQueueTasks());
      if (!res) return;
      await refreshQueuePanels();
      toast.success(t('settings:systemHealth.queues.retriedToast', { count: res.retried_count }));
    } catch (err) {
      onError(
        err instanceof Error ? err.message : t('settings:systemHealth.queues.queueActionFailed'),
      );
    } finally {
      setQueueBusy(null);
    }
  }

  async function handleClearAllArchived() {
    onError(null);
    setQueueBusy('clear-all');
    try {
      const res = await runWithStepUp(() => clearArchivedQueueTasks());
      if (!res) return;
      await refreshQueuePanels();
      toast.success(t('settings:systemHealth.queues.clearedToast', { count: res.deleted_count }));
    } catch (err) {
      onError(
        err instanceof Error ? err.message : t('settings:systemHealth.queues.queueActionFailed'),
      );
    } finally {
      setQueueBusy(null);
    }
  }

  async function handleTaskAction(queue: string, id: string, action: 'retry' | 'delete') {
    onError(null);
    setQueueBusy(`${action}:${id}`);
    try {
      const res = await runWithStepUp(() => actOnQueueTask({ queue, id, action }));
      if (!res) return;
      await refreshQueuePanels();
      toast.success(
        t(
          action === 'retry'
            ? 'settings:systemHealth.queues.taskRetriedToast'
            : 'settings:systemHealth.queues.taskDeletedToast',
        ),
      );
    } catch (err) {
      onError(
        err instanceof Error ? err.message : t('settings:systemHealth.queues.queueActionFailed'),
      );
    } finally {
      setQueueBusy(null);
    }
  }

  return (
    <div className="space-y-4 text-xs">
      {stepUpElement}

      {loading ? (
        <div className="flex items-center justify-center gap-2 py-12 text-muted">
          <Spinner size="sm" />
          {t('settings:systemHealth.loadingMetrics')}
        </div>
      ) : (!useExternalStatus && statusQuery.isError) || !st ? (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>{t('settings:systemHealth.loadErrorTitle')}</Alert.Title>
            <Alert.Description>
              {statusQuery.error instanceof Error
                ? statusQuery.error.message
                : t('settings:systemHealth.loadErrorFallback')}
            </Alert.Description>
          </Alert.Content>
        </Alert>
      ) : (
        <>
          <Surface variant="secondary" className="space-y-3.5 rounded-2xl p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2.5">
                <Pulse className="size-4 text-accent" />
                <div>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-semibold text-foreground">
                      {t('settings:systemHealth.overviewTitle')}
                    </span>
                    <Chip
                      size="sm"
                      variant="soft"
                      color={st.status === 'healthy' ? 'success' : 'warning'}
                    >
                      {st.status === 'healthy'
                        ? t('settings:systemHealth.statusHealthy')
                        : t('settings:systemHealth.statusAlert')}
                    </Chip>
                    <Chip
                      size="sm"
                      variant="soft"
                      color={st.imap_idle.worker_running ? 'success' : 'default'}
                    >
                      {st.imap_idle.worker_running
                        ? t('settings:systemHealth.workerOnline')
                        : t('settings:systemHealth.workerUnmanaged')}
                    </Chip>
                  </div>
                  <div className="mt-0.5 font-mono text-[11px] text-muted">
                    {t('settings:systemHealth.collectedUptime', {
                      time: formatLocaleDateTime(st.collected_at),
                      uptime: formatDuration(st.runtime.uptime_seconds),
                    })}
                  </div>
                </div>
              </div>

              <Button
                size="sm"
                variant="secondary"
                isPending={fetching}
                onPress={() => {
                  if (onRefreshStatus) onRefreshStatus();
                  else void statusQuery.refetch();
                }}
              >
                <ArrowsRotateRight className="size-3.5" />
                {t('settings:systemHealth.refreshStatus')}
              </Button>
            </div>

            {st.warnings && st.warnings.length > 0 && (
              <Alert status="warning">
                <Alert.Indicator />
                <Alert.Content className="space-y-1">
                  <Alert.Title>
                    {t('settings:systemHealth.warningsTitle', { count: st.warnings.length })}
                  </Alert.Title>
                  <ul className="list-disc space-y-0.5 pl-4 text-xs">
                    {st.warnings.map((w, i) => (
                      <li key={i}>{localizeOperationalWarning(w, t)}</li>
                    ))}
                  </ul>
                  {archivedTotal > 0 && (
                    <div className="flex flex-wrap gap-2 pt-1.5">
                      <Button
                        size="sm"
                        variant="secondary"
                        isPending={queueBusy === 'retry-all'}
                        isDisabled={queueBusy !== null}
                        onPress={() => void handleRetryAllArchived()}
                      >
                        <ArrowsRotateRight className="size-3.5" />
                        {t('settings:systemHealth.queues.retryAllArchived', {
                          count: archivedTotal,
                        })}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        isPending={queueBusy === 'clear-all'}
                        isDisabled={queueBusy !== null}
                        onPress={() => setConfirmClearArchivedOpen(true)}
                      >
                        <TrashBin className="size-3.5" />
                        {t('settings:systemHealth.queues.clearAllArchived')}
                      </Button>
                    </div>
                  )}
                </Alert.Content>
              </Alert>
            )}

            <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
              <div className="rounded-xl border border-border/70 bg-surface p-3">
                <div className="text-[11px] text-muted">
                  {t('settings:systemHealth.cards.heapTitle')}
                </div>
                <div className="mt-1 font-mono text-sm font-semibold text-foreground">
                  {formatLocaleBytes(st.runtime.heap_alloc_bytes)}
                </div>
                <div className="mt-0.5 font-mono text-[11px] text-muted">
                  {t('settings:systemHealth.cards.heapSub', {
                    sys: formatLocaleBytes(st.runtime.sys_bytes),
                    cycles: st.runtime.gc_cycles,
                  })}
                </div>
              </div>

              <div className="rounded-xl border border-border/70 bg-surface p-3">
                <div className="text-[11px] text-muted">
                  {t('settings:systemHealth.cards.goroutinesTitle')}
                </div>
                <div className="mt-1 font-mono text-sm font-semibold text-foreground">
                  {st.runtime.goroutines}
                </div>
                <div className="mt-0.5 font-mono text-[11px] text-muted">
                  {t('settings:systemHealth.cards.goroutinesSub', {
                    version: st.runtime.go_version,
                    cpus: st.runtime.num_cpu,
                  })}
                </div>
              </div>

              <div className="rounded-xl border border-border/70 bg-surface p-3">
                <div className="text-[11px] text-muted">
                  {t('settings:systemHealth.cards.idleTitle')}
                </div>
                <div className="mt-1 font-mono text-sm font-semibold text-foreground">
                  {st.imap_idle.online_connections} / {st.imap_idle.active_accounts}
                </div>
                <div className="mt-0.5 text-[11px] text-muted">
                  {t('settings:systemHealth.cards.idleSub', { total: st.imap_idle.total_accounts })}
                </div>
              </div>

              <div className="rounded-xl border border-border/70 bg-surface p-3">
                <div className="text-[11px] text-muted">
                  {t('settings:systemHealth.cards.dbTitle')}
                </div>
                <div className="mt-1 font-mono text-sm font-semibold text-foreground">
                  {formatLocaleBytes(st.database.total_size_bytes)}
                </div>
                <div className="mt-0.5 font-mono text-[11px] text-muted">
                  {t('settings:systemHealth.cards.dbSub', {
                    acquired: st.database.pool_acquired_conns,
                    max: st.database.pool_max_conns,
                  })}
                </div>
              </div>
            </div>
          </Surface>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Surface variant="secondary" className="space-y-2.5 rounded-2xl p-4">
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-1.5 font-semibold text-foreground">
                  <Cpu className="size-4 text-accent" />
                  {t('settings:systemHealth.valkey.title')}
                </div>
                <Chip size="sm" variant="soft" color={st.valkey.healthy ? 'success' : 'danger'}>
                  {st.valkey.healthy
                    ? t('settings:systemHealth.valkey.healthy')
                    : t('settings:systemHealth.valkey.unhealthy')}
                </Chip>
              </div>

              {st.valkey.error ? (
                <div className="text-danger">{st.valkey.error}</div>
              ) : (
                <>
                  <div className="flex items-center justify-between font-mono text-[11px]">
                    <span className="text-foreground">
                      {formatLocaleBytes(st.valkey.used_memory_bytes)}
                      {st.valkey.maxmemory_bytes > 0
                        ? ` / ${formatLocaleBytes(st.valkey.maxmemory_bytes)}`
                        : t('settings:systemHealth.valkey.unlimited')}
                    </span>
                    <span className="text-muted">
                      {st.valkey.maxmemory_bytes > 0
                        ? `${Math.round((st.valkey.memory_usage_ratio || 0) * 100)}%`
                        : t('settings:systemHealth.valkey.peak', {
                            size: formatLocaleBytes(st.valkey.used_memory_peak_bytes),
                          })}
                    </span>
                  </div>

                  {st.valkey.maxmemory_bytes > 0 && (
                    <ProgressBar
                      aria-label={t('settings:systemHealth.valkey.progressAria')}
                      size="sm"
                      color={ratioColor(st.valkey.memory_usage_ratio)}
                      value={Math.min(100, Math.round((st.valkey.memory_usage_ratio || 0) * 100))}
                    >
                      <ProgressBar.Track>
                        <ProgressBar.Fill />
                      </ProgressBar.Track>
                    </ProgressBar>
                  )}

                  <div className="flex flex-wrap gap-x-3 gap-y-1 font-mono text-[11px] text-muted">
                    <span>
                      {t('settings:systemHealth.valkey.policy', {
                        policy: st.valkey.maxmemory_policy || '-',
                      })}
                    </span>
                    <span>
                      {t('settings:systemHealth.valkey.clients', {
                        count: st.valkey.connected_clients,
                      })}
                    </span>
                    <span>
                      {t('settings:systemHealth.valkey.keys', {
                        count: formatLocaleNumber(st.valkey.db_keys),
                      })}
                    </span>
                    <span>
                      {t('settings:systemHealth.valkey.aof', {
                        state: st.valkey.aof_enabled
                          ? t('settings:systemHealth.valkey.aofOn')
                          : t('settings:systemHealth.valkey.aofOff'),
                      })}
                    </span>
                  </div>
                </>
              )}
            </Surface>

            <Surface variant="secondary" className="space-y-2.5 rounded-2xl p-4">
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-1.5 font-semibold text-foreground">
                  <HardDrive className="size-4 text-accent" />
                  {t('settings:systemHealth.blob.title')}
                </div>
                <div className="flex items-center gap-1.5">
                  {isS3Storage && (
                    <Chip size="sm" variant="soft" color="accent">
                      S3
                    </Chip>
                  )}
                  <Chip
                    size="sm"
                    variant="soft"
                    color={st.blob_storage.error ? 'danger' : 'success'}
                  >
                    {t('settings:systemHealth.blob.fileCount', {
                      count: formatLocaleNumber(st.blob_storage.file_count),
                    })}
                  </Chip>
                </div>
              </div>

              {st.blob_storage.error ? (
                <div className="text-danger">{st.blob_storage.error}</div>
              ) : isS3Storage ? (
                <div className="flex items-center justify-between font-mono text-[11px]">
                  <span className="text-foreground">
                    {t('settings:systemHealth.blob.used', {
                      size: formatLocaleBytes(st.blob_storage.total_bytes),
                    })}
                  </span>
                  <span className="text-muted">{t('settings:systemHealth.blob.s3BackendLabel')}</span>
                </div>
              ) : (
                <>
                  <div className="flex items-center justify-between font-mono text-[11px]">
                    <span className="text-foreground">
                      {t('settings:systemHealth.blob.used', {
                        size: formatLocaleBytes(st.blob_storage.total_bytes),
                      })}
                    </span>
                    <span className="text-muted">
                      {t('settings:systemHealth.blob.free', {
                        size: formatLocaleBytes(st.blob_storage.fs_available_bytes),
                      })}
                    </span>
                  </div>

                  {st.blob_storage.fs_total_bytes > 0 && (
                    <ProgressBar
                      aria-label={t('settings:systemHealth.blob.progressAria')}
                      size="sm"
                      color={ratioColor(st.blob_storage.fs_used_ratio)}
                      value={Math.min(100, Math.round((st.blob_storage.fs_used_ratio || 0) * 100))}
                    >
                      <ProgressBar.Track>
                        <ProgressBar.Fill />
                      </ProgressBar.Track>
                    </ProgressBar>
                  )}

                  <div
                    className="truncate font-mono text-[11px] text-muted"
                    title={st.blob_storage.dir}
                  >
                    {t('settings:systemHealth.blob.dirMeta', {
                      dir: st.blob_storage.dir || '-',
                      total: formatLocaleBytes(st.blob_storage.fs_total_bytes),
                    })}
                  </div>
                </>
              )}
            </Surface>
          </div>

          <Surface variant="secondary" className="space-y-2.5 rounded-2xl p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 font-semibold text-foreground">
                <Database className="size-4 text-accent" />
                {t('settings:systemHealth.postgres.title')}
              </div>
              <div className="flex flex-wrap items-center gap-2 font-mono text-[11px] text-muted">
                <span>
                  {t('settings:systemHealth.postgres.activeConns', {
                    count: st.database.active_connections,
                  })}
                </span>
                <span>·</span>
                <span>
                  {t('settings:systemHealth.postgres.poolSummary', {
                    acquired: st.database.pool_acquired_conns,
                    idle: st.database.pool_idle_conns,
                    max: st.database.pool_max_conns,
                  })}
                </span>
              </div>
            </div>

            {st.database.error ? (
              <div className="text-danger">{st.database.error}</div>
            ) : st.database.tables && st.database.tables.length > 0 ? (
              <div className="overflow-x-auto rounded-xl border border-border bg-surface">
                <table className="w-full border-collapse text-left text-[11px]">
                  <thead>
                    <tr className="border-b border-border bg-default/40 text-muted">
                      <th className="px-3 py-1.5 font-medium">
                        {t('settings:systemHealth.postgres.colTable')}
                      </th>
                      <th className="px-3 py-1.5 text-right font-medium">
                        {t('settings:systemHealth.postgres.colRows')}
                      </th>
                      <th className="px-3 py-1.5 text-right font-medium">
                        {t('settings:systemHealth.postgres.colTableSize')}
                      </th>
                      <th className="px-3 py-1.5 text-right font-medium">
                        {t('settings:systemHealth.postgres.colIndexSize')}
                      </th>
                      <th className="px-3 py-1.5 text-right font-medium">
                        {t('settings:systemHealth.postgres.colTotalSize')}
                      </th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/70">
                    {st.database.tables.slice(0, 8).map((tbl) => (
                      <tr key={tbl.name}>
                        <td className="px-3 py-1.5 font-mono font-medium text-foreground">
                          {tbl.name}
                        </td>
                        <td className="px-3 py-1.5 text-right font-mono text-muted">
                          {formatLocaleNumber(tbl.estimated_rows)}
                        </td>
                        <td className="px-3 py-1.5 text-right font-mono text-muted">
                          {formatLocaleBytes(tbl.table_bytes)}
                        </td>
                        <td className="px-3 py-1.5 text-right font-mono text-muted">
                          {formatLocaleBytes(tbl.index_bytes)}
                        </td>
                        <td className="px-3 py-1.5 text-right font-mono font-medium text-foreground">
                          {formatLocaleBytes(tbl.total_bytes)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <div className="text-[11px] text-muted">
                {t('settings:systemHealth.postgres.emptyTables')}
              </div>
            )}
          </Surface>

          <Surface variant="secondary" className="space-y-3 rounded-2xl p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 font-semibold text-foreground">
                <Server className="size-4 text-accent" />
                {t('settings:systemHealth.queues.title')}
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {archivedTotal > 0 && (
                  <>
                    <Button
                      size="sm"
                      variant="secondary"
                      isPending={queueBusy === 'retry-all'}
                      isDisabled={queueBusy !== null}
                      onPress={() => void handleRetryAllArchived()}
                    >
                      <ArrowsRotateRight className="size-3.5" />
                      {t('settings:systemHealth.queues.retryAllArchived', { count: archivedTotal })}
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      isPending={queueBusy === 'clear-all'}
                      isDisabled={queueBusy !== null}
                      onPress={() => setConfirmClearArchivedOpen(true)}
                    >
                      <TrashBin className="size-3.5" />
                      {t('settings:systemHealth.queues.clearAllArchived')}
                    </Button>
                  </>
                )}
                <Chip size="sm" variant="soft" color={st.queues.healthy ? 'success' : 'danger'}>
                  {st.queues.healthy
                    ? t('settings:systemHealth.queues.healthy')
                    : t('settings:systemHealth.queues.unhealthy')}
                </Chip>
              </div>
            </div>

            {st.queues.error ? (
              <div className="text-danger">{st.queues.error}</div>
            ) : (
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                {(st.queues.queues ?? []).map((q) => (
                  <div
                    key={q.name}
                    className="space-y-2 rounded-xl border border-border/70 bg-surface p-3"
                  >
                    <div className="flex items-center justify-between gap-1">
                      <span className="font-medium text-foreground">
                        {t(`settings:systemHealth.queues.names.${q.name}`, {
                          defaultValue: q.name,
                        })}
                      </span>
                      {q.paused && (
                        <Chip size="sm" variant="soft" color="warning">
                          {t('settings:systemHealth.queues.paused')}
                        </Chip>
                      )}
                    </div>
                    <div className="grid grid-cols-3 gap-1 font-mono text-[11px]">
                      <div>
                        <div className="text-[11px] text-muted">
                          {t('settings:systemHealth.queues.pending')}
                        </div>
                        <div
                          className={
                            q.pending > 0 ? 'font-semibold text-warning' : 'text-foreground'
                          }
                        >
                          {q.pending}
                        </div>
                      </div>
                      <div>
                        <div className="text-[11px] text-muted">
                          {t('settings:systemHealth.queues.active')}
                        </div>
                        <div className="text-accent">{q.active}</div>
                      </div>
                      <div>
                        <div className="text-[11px] text-muted">
                          {t('settings:systemHealth.queues.retryArchived')}
                        </div>
                        <div
                          className={
                            q.retry + q.archived > 0
                              ? 'font-semibold text-danger'
                              : 'text-foreground'
                          }
                        >
                          {q.retry}/{q.archived}
                        </div>
                      </div>
                    </div>
                    <div className="flex items-center justify-between border-t border-border/60 pt-1.5 font-mono text-[11px] text-muted">
                      <span>
                        {t('settings:systemHealth.queues.processedToday', {
                          count: q.processed_today,
                        })}
                      </span>
                      <span>
                        {t('settings:systemHealth.queues.failedToday', { count: q.failed_today })}
                      </span>
                    </div>
                  </div>
                ))}
              </div>
            )}

            {st.queues.recent_failed_tasks && st.queues.recent_failed_tasks.length > 0 && (
              <div className="space-y-1.5">
                <div className="flex items-center gap-1.5 text-[11px] font-medium text-danger">
                  <TriangleExclamation className="size-3.5" />
                  {t('settings:systemHealth.queues.failedTasksTitle', {
                    count: st.queues.recent_failed_tasks.length,
                  })}
                </div>
                <div className="max-h-48 space-y-1.5 overflow-y-auto">
                  {st.queues.recent_failed_tasks.map((task) => (
                    <div
                      key={task.id}
                      className="rounded-xl border border-danger/25 bg-surface px-3 py-2 text-[11px]"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-1.5">
                        <div className="flex items-center gap-1.5">
                          <Chip size="sm" variant="soft" color="danger">
                            {task.queue} · {task.state}
                          </Chip>
                          <span className="font-mono font-medium text-foreground">{task.type}</span>
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="font-mono text-[11px] text-muted">
                            {t('settings:systemHealth.queues.retryMeta', {
                              retried: task.retried,
                              max: task.max_retry,
                            })}
                            {task.last_failed_at
                              ? ` · ${formatLocaleDateTime(task.last_failed_at)}`
                              : ''}
                          </span>
                          <Button
                            size="sm"
                            variant="secondary"
                            isPending={queueBusy === `retry:${task.id}`}
                            isDisabled={queueBusy !== null}
                            onPress={() => void handleTaskAction(task.queue, task.id, 'retry')}
                          >
                            {t('settings:systemHealth.queues.retryTask')}
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            isPending={queueBusy === `delete:${task.id}`}
                            isDisabled={queueBusy !== null}
                            onPress={() => void handleTaskAction(task.queue, task.id, 'delete')}
                          >
                            {t('settings:systemHealth.queues.deleteTask')}
                          </Button>
                        </div>
                      </div>
                      {task.last_err && (
                        <div className="mt-1 break-all font-mono text-[11px] text-danger">
                          {task.last_err}
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </Surface>

          <Surface variant="secondary" className="space-y-2.5 rounded-2xl p-4">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-1.5 font-semibold text-foreground">
                <Clock className="size-4 text-accent" />
                {t('settings:systemHealth.syncErrors.title')}
              </div>
              <Chip
                size="sm"
                variant="soft"
                color={
                  (st.imap_idle.recent_sync_errors?.length ?? 0) === 0 ? 'success' : 'danger'
                }
              >
                {(st.imap_idle.recent_sync_errors?.length ?? 0) === 0
                  ? t('settings:systemHealth.syncErrors.allOk')
                  : t('settings:systemHealth.syncErrors.errorCount', {
                      count: st.imap_idle.recent_sync_errors.length,
                    })}
              </Chip>
            </div>

            {(st.imap_idle.recent_sync_errors?.length ?? 0) === 0 ? (
              <div className="flex items-center gap-1.5 text-[11px] text-success">
                <CircleCheck className="size-3.5" />
                {t('settings:systemHealth.syncErrors.allOkDesc')}
              </div>
            ) : (
              <div className="space-y-2">
                {st.imap_idle.recent_sync_errors.map((errItem) => (
                  <div
                    key={errItem.account_id}
                    className="rounded-xl border border-danger/25 bg-surface px-3 py-2.5"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="font-mono font-medium text-foreground">
                          {errItem.email}
                        </span>
                        <Chip size="sm" variant="soft" color="danger">
                          {errItem.sync_status}
                        </Chip>
                        <Chip size="sm" variant="soft">
                          {errItem.provider_preset}
                        </Chip>
                      </div>
                      <span className="font-mono text-[11px] text-muted">
                        {formatLocaleDateTime(errItem.updated_at)}
                      </span>
                    </div>
                    <div className="mt-1 break-all text-[11px] text-danger">
                      {errItem.last_error}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </Surface>
        </>
      )}

      {/* Secondary Confirmation Dialog for Clearing Dead-Letter Archived Queue Tasks */}
      <AlertDialog.Backdrop
        isOpen={confirmClearArchivedOpen}
        variant="opaque"
        onOpenChange={setConfirmClearArchivedOpen}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>
                {t('settings:systemHealth.queues.clearAllArchived')}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {t('settings:systemHealth.warnings.archivedTasks', { count: archivedTotal })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={queueBusy === 'clear-all'}
                onPress={() => {
                  setConfirmClearArchivedOpen(false);
                  void handleClearAllArchived();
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
