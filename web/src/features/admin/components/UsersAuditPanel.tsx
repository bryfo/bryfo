import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowDownToLine,
  ArrowsRotateRight,
  Ban,
  ChevronLeft,
  ChevronRight,
  Shield,
} from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  CloseButton,
  Input,
  Label as HeroLabel,
  ListBox,
  Select,
  Spinner,
  Surface,
  TextField,
  toast,
} from '@heroui/react';
import {
  addAdminBlocklistEntry,
  exportAuditLogsJSONL,
  listAuditActions,
  listAuditLogs,
  useStepUp,
  type AuditLogQueryParams,
} from '@/lib/api/adminExtras';
import type { User } from '@/lib/api/types';
import { formatLocaleDateTime } from '@/shared/i18n';
import { useInlineStepUp } from '@/components/settings/SecuritySettingsPanel';

interface UsersAuditPanelProps {
  currentUser?: User;
  auditOnly?: boolean;
  onError: (msg: string | null) => void;
  onQuickBlockIp?: (ip: string, reason: string) => void;
}

const KNOWN_AUDIT_ACTION_CODES = [
  'auth.login',
  'auth.login_failed',
  'auth.logout',
  'auth.register',
  'auth.step_up',
  'auth.step_up.failed',
  'auth.step_up.token_rejected',
  'auth.password.change',
  'auth.password_reset',
  'auth.verify_code.failed',
  'auth.totp.enable',
  'auth.totp.disable',
  'auth.totp.recovery_regenerated',
  'auth.totp.recovery_used',
  'auth.session.revoke',
  'account.delete',
  'account.export',
  'account.import',
  'mail_account.create',
  'mail_account.add',
  'mail_account.delete',
  'api_token.create',
  'api_token.privacy_update',
  'api_token.revoke',
  'mcp.pending.approve',
  'mcp.pending.reject',
  'mcp.action.approve',
  'mcp.action.reject',
  'admin.user.create',
  'admin.user.delete',
  'admin.user.verify_email',
  'admin.user.status',
  'admin.user.role',
  'admin.user.totp_disable',
  'admin.user.reset_password',
  'admin.user.revoke_sessions',
  'admin.user.sessions_revoke',
  'admin.user.mail_sync',
  'admin.user.credits_adjust',
  'admin.user.plan_change',
  'admin.site_policy.update',
  'admin.smtp_config.update',
  'admin.smtp_config.test',
  'admin.security_alerts.update',
  'admin.blocklist.add',
  'admin.blocklist.remove',
  'admin.audit_logs.export',
  'admin.ai_config.update',
  'admin.ai_pricing.upsert',
  'admin.ai_pricing.delete',
  'admin.ai.embeddings.delete',
  'admin.privacy_config.update',
  'admin.plan.upsert',
  'admin.package.upsert',
  'admin.order.fulfill',
  'admin.order.refund',
  'admin.payments.config.update',
  'admin.redeem.generate',
  'admin.redeem.revoke',
  'admin.infra.gc',
  'admin.queues.archived_retry',
  'admin.queues.archived_clear',
  'admin.queues.task_action',
  'security.blocklist.hit',
  'security.ssrf.blocked',
  'security.idor_scan.suspected',
  'security.account.locked',
  'security.vcode.locked',
  'billing.redeem',
  'billing.plan.downgrade_schedule',
  'billing.plan.downgrade_cancel',
  'billing.webhook.invalid',
];

const AUDIT_PAGE_SIZE = 50;

function formatMetadataSummary(meta?: Record<string, unknown> | null): string {
  if (!meta || typeof meta !== 'object') return '';
  const entries = Object.entries(meta).filter(([, v]) => v !== undefined && v !== null && v !== '');
  if (entries.length === 0) return '';
  return entries
    .map(([k, v]) => `${k}=${typeof v === 'object' ? JSON.stringify(v) : String(v)}`)
    .join(' · ');
}

function toIsoOrUndefined(localDateTime: string): string | undefined {
  const trimmed = localDateTime.trim();
  if (!trimmed) return undefined;
  const parsed = new Date(trimmed);
  if (Number.isNaN(parsed.getTime())) return undefined;
  return parsed.toISOString();
}

export function UsersAuditPanel({
  onError,
  onQuickBlockIp,
}: UsersAuditPanelProps) {
  const { t } = useTranslation(['admin', 'settings', 'common']);
  const qc = useQueryClient();
  const adminStepUp = useStepUp();
  const inlineStepUp = useInlineStepUp();
  const runWithStepUp = adminStepUp.hasStepUpProvider
    ? adminStepUp.runWithStepUp
    : inlineStepUp.runWithStepUp;
  const stepUpElement = adminStepUp.hasStepUpProvider ? null : inlineStepUp.stepUpElement;

  const [actionFilter, setActionFilter] = useState('ALL');
  const [statusFilter, setStatusFilter] = useState('ALL');
  const [ipInput, setIpInput] = useState('');
  const [queryInput, setQueryInput] = useState('');
  const [debouncedIp, setDebouncedIp] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [fromTime, setFromTime] = useState('');
  const [toTime, setToTime] = useState('');
  const [auditPage, setAuditPage] = useState(0);
  const [exporting, setExporting] = useState(false);
  const [lastExportMeta, setLastExportMeta] = useState<{
    filename: string;
    sha256?: string;
    count?: number;
  } | null>(null);
  const [blockingIp, setBlockingIp] = useState<string | null>(null);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedIp(ipInput.trim());
      setDebouncedQuery(queryInput.trim());
      setAuditPage(0);
    }, 280);
    return () => window.clearTimeout(timer);
  }, [ipInput, queryInput]);

  const actionsQuery = useQuery({
    queryKey: ['admin', 'audit-logs', 'actions'],
    queryFn: listAuditActions,
    staleTime: 60_000,
  });

  const actionOptions = useMemo(() => {
    const set = new Set<string>(KNOWN_AUDIT_ACTION_CODES);
    for (const act of actionsQuery.data?.actions ?? []) {
      if (act?.trim()) set.add(act.trim());
    }
    return Array.from(set).sort();
  }, [actionsQuery.data?.actions]);

  const filterParams = useMemo<AuditLogQueryParams>(
    () => ({
      action: actionFilter === 'ALL' ? undefined : actionFilter,
      status: statusFilter === 'ALL' ? undefined : statusFilter,
      ip_address: debouncedIp || undefined,
      q: debouncedQuery || undefined,
      from: toIsoOrUndefined(fromTime),
      to: toIsoOrUndefined(toTime),
      limit: AUDIT_PAGE_SIZE,
      offset: auditPage * AUDIT_PAGE_SIZE,
    }),
    [actionFilter, statusFilter, debouncedIp, debouncedQuery, fromTime, toTime, auditPage],
  );

  const auditQuery = useQuery({
    queryKey: ['admin', 'audit-logs', filterParams],
    queryFn: () => listAuditLogs(filterParams),
  });

  function actionLabel(code: string): string {
    const normalized = code.replace(/\./g, '_');
    const settingsVal = t(`settings:usersAudit.auditActions.${normalized}`, {
      defaultValue: '__MISSING__',
    });
    if (settingsVal !== '__MISSING__') return settingsVal;
    return t(`admin:security.audit.actions.${normalized}`, { defaultValue: code });
  }

  async function handleExportJSONL() {
    onError(null);
    setExporting(true);
    try {
      const exportParams: AuditLogQueryParams = {
        action: filterParams.action,
        status: filterParams.status,
        ip_address: filterParams.ip_address,
        q: filterParams.q,
        from: filterParams.from,
        to: filterParams.to,
      };
      const res = await runWithStepUp(() => exportAuditLogsJSONL(exportParams));
      if (!res) return;
      setLastExportMeta(res);
      if (res.sha256 || res.count !== undefined) {
        toast.success(
          t('admin:security.audit.exportedMetaToast', {
            filename: res.filename,
            count: res.count ?? 0,
          }),
        );
      } else {
        toast.success(t('admin:security.audit.exportedToast'));
      }
      void qc.invalidateQueries({ queryKey: ['admin', 'audit-logs'] });
    } catch (err) {
      onError(err instanceof Error ? err.message : t('common:errors.INTERNAL_ERROR'));
    } finally {
      setExporting(false);
    }
  }

  async function handleBlockIpRow(ip: string, action: string) {
    const reason = `audit:${action}`;
    if (onQuickBlockIp) {
      onQuickBlockIp(ip, reason);
      return;
    }
    onError(null);
    setBlockingIp(ip);
    try {
      const res = await runWithStepUp(() =>
        addAdminBlocklistEntry({
          block_type: 'ip',
          target: ip,
          reason,
          expires_in_hours: 24,
        }),
      );
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'security', 'blocklist'] });
      await qc.invalidateQueries({ queryKey: ['admin', 'security', 'posture'] });
      toast.success(t('admin:security.blocklist.addedToast', { target: ip }));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('common:errors.INTERNAL_ERROR'));
    } finally {
      setBlockingIp(null);
    }
  }

  const auditLogs = auditQuery.data?.logs ?? [];
  const auditTotal = auditQuery.data?.total ?? 0;
  const totalPages = Math.max(1, Math.ceil(auditTotal / AUDIT_PAGE_SIZE));

  return (
    <div className="space-y-3 text-xs">
      {stepUpElement}

      <Surface variant="secondary" className="space-y-3 rounded-2xl border border-border p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="text-sm font-semibold text-foreground">
              {t('admin:security.audit.sectionTitle')}
            </div>
            <p className="mt-0.5 text-muted">{t('admin:security.audit.sectionDesc')}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              variant="secondary"
              isPending={exporting}
              onPress={() => void handleExportJSONL()}
            >
              <ArrowDownToLine className="size-3.5" />
              {t('admin:security.audit.exportJsonl')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              isPending={auditQuery.isFetching}
              onPress={() => void auditQuery.refetch()}
            >
              <ArrowsRotateRight className="size-3.5" />
              {t('common:refresh')}
            </Button>
          </div>
        </div>

        {lastExportMeta && (
          <Alert status="success">
            <Alert.Indicator />
            <Alert.Content className="flex w-full items-start justify-between gap-2">
              <div className="space-y-0.5 font-mono text-[11px]">
                <div className="font-sans text-xs font-medium text-foreground">
                  {t('admin:security.audit.exportedFileSummary', {
                    filename: lastExportMeta.filename,
                  })}
                </div>
                {lastExportMeta.count !== undefined && (
                  <div className="text-muted">
                    X-Audit-Export-Count: {lastExportMeta.count}
                  </div>
                )}
                {lastExportMeta.sha256 && (
                  <div className="break-all text-muted">
                    X-Audit-Export-SHA256: {lastExportMeta.sha256}
                  </div>
                )}
              </div>
              <CloseButton onPress={() => setLastExportMeta(null)} />
            </Alert.Content>
          </Alert>
        )}

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-6">
          <Select
            className="lg:col-span-2"
            variant="primary"
            value={actionFilter}
            onChange={(k) => {
              if (k != null && !Array.isArray(k)) {
                setActionFilter(String(k));
                setAuditPage(0);
              }
            }}
          >
            <HeroLabel className="text-xs">
              {t('settings:usersAudit.audit.actionFilterLabel')}
            </HeroLabel>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                <ListBox.Item id="ALL" textValue={t('settings:usersAudit.audit.allActions')}>
                  <HeroLabel>{t('settings:usersAudit.audit.allActions')}</HeroLabel>
                </ListBox.Item>
                {actionOptions.map((code) => {
                  const label = actionLabel(code);
                  const display = label === code ? code : `${label} (${code})`;
                  return (
                    <ListBox.Item key={code} id={code} textValue={`${label} ${code}`}>
                      <HeroLabel>{display}</HeroLabel>
                    </ListBox.Item>
                  );
                })}
              </ListBox>
            </Select.Popover>
          </Select>

          <Select
            variant="primary"
            value={statusFilter}
            onChange={(k) => {
              if (k != null && !Array.isArray(k)) {
                setStatusFilter(String(k));
                setAuditPage(0);
              }
            }}
          >
            <HeroLabel className="text-xs">
              {t('settings:usersAudit.audit.statusFilterLabel')}
            </HeroLabel>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                <ListBox.Item id="ALL" textValue={t('settings:usersAudit.audit.allStatuses')}>
                  <HeroLabel>{t('settings:usersAudit.audit.allStatuses')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="success" textValue={t('settings:usersAudit.audit.statusSuccess')}>
                  <HeroLabel>{t('settings:usersAudit.audit.statusSuccess')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="failure" textValue={t('settings:usersAudit.audit.statusFailure')}>
                  <HeroLabel>{t('settings:usersAudit.audit.statusFailure')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="blocked" textValue={t('admin:security.audit.statusBlocked')}>
                  <HeroLabel>{t('admin:security.audit.statusBlocked')}</HeroLabel>
                </ListBox.Item>
              </ListBox>
            </Select.Popover>
          </Select>

          <TextField value={ipInput} onChange={setIpInput}>
            <HeroLabel className="text-xs">{t('admin:security.audit.ipFilterLabel')}</HeroLabel>
            <Input
              className="font-mono text-xs"
              placeholder={t('admin:security.audit.ipFilterPlaceholder')}
              variant="primary"
            />
          </TextField>

          <TextField value={queryInput} onChange={setQueryInput} className="lg:col-span-2">
            <HeroLabel className="text-xs">{t('admin:security.audit.keywordFilterLabel')}</HeroLabel>
            <Input
              className="text-xs"
              placeholder={t('admin:security.audit.keywordPlaceholder')}
              variant="primary"
            />
          </TextField>

          <TextField
            type="datetime-local"
            value={fromTime}
            onChange={(v) => {
              setFromTime(v);
              setAuditPage(0);
            }}
            className="lg:col-span-3"
          >
            <HeroLabel className="text-xs">{t('admin:security.audit.fromTimeLabel')}</HeroLabel>
            <Input className="font-mono text-xs" variant="primary" />
          </TextField>

          <TextField
            type="datetime-local"
            value={toTime}
            onChange={(v) => {
              setToTime(v);
              setAuditPage(0);
            }}
            className="lg:col-span-3"
          >
            <HeroLabel className="text-xs">{t('admin:security.audit.toTimeLabel')}</HeroLabel>
            <Input className="font-mono text-xs" variant="primary" />
          </TextField>
        </div>
      </Surface>

      {auditQuery.isLoading ? (
        <div className="flex items-center justify-center gap-2 py-8 text-muted">
          <Spinner size="sm" />
          {t('settings:usersAudit.audit.loadingLogs')}
        </div>
      ) : auditQuery.isError ? (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>
              {auditQuery.error instanceof Error
                ? auditQuery.error.message
                : t('settings:usersAudit.audit.loadLogsFailed')}
            </Alert.Description>
          </Alert.Content>
        </Alert>
      ) : (
        <>
          <div className="overflow-x-auto rounded-2xl border border-border bg-surface">
            <table className="w-full min-w-[780px] border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-border bg-default/40 text-[11px] text-muted">
                  <th className="px-3 py-2 font-medium">{t('settings:usersAudit.audit.colTime')}</th>
                  <th className="px-3 py-2 font-medium">{t('settings:usersAudit.audit.colStatus')}</th>
                  <th className="px-3 py-2 font-medium">{t('settings:usersAudit.audit.colEvent')}</th>
                  <th className="px-3 py-2 font-medium">{t('settings:usersAudit.audit.colActorIp')}</th>
                  <th className="px-3 py-2 font-medium">{t('settings:usersAudit.audit.colTarget')}</th>
                  <th className="px-3 py-2 text-right font-medium">{t('common:actions')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border/70">
                {auditLogs.map((log) => {
                  const metaSummary = formatMetadataSummary(log.metadata);
                  const cleanIp = (log.ip_address || '').trim();
                  return (
                    <tr key={log.id} className="hover:bg-default/25">
                      <td className="whitespace-nowrap px-3 py-2 font-mono text-[11px] text-muted">
                        {formatLocaleDateTime(log.created_at)}
                      </td>
                      <td className="px-3 py-2">
                        <Chip
                          size="sm"
                          variant="soft"
                          color={
                            log.status === 'success'
                              ? 'success'
                              : log.status === 'blocked'
                                ? 'warning'
                                : 'danger'
                          }
                        >
                          {log.status === 'success'
                            ? t('settings:usersAudit.audit.statusSuccess')
                            : log.status === 'blocked'
                              ? t('admin:security.audit.statusBlocked')
                              : t('settings:usersAudit.audit.statusFailure')}
                        </Chip>
                      </td>
                      <td className="px-3 py-2">
                        <div className="font-medium text-foreground">{actionLabel(log.action)}</div>
                        <div className="font-mono text-[11px] text-muted">{log.action}</div>
                      </td>
                      <td className="px-3 py-2">
                        <div className="font-mono text-[11px] text-foreground">
                          {log.actor_email || '-'}
                        </div>
                        {cleanIp && (
                          <div className="font-mono text-[11px] text-muted">{cleanIp}</div>
                        )}
                      </td>
                      <td className="max-w-xs px-3 py-2">
                        {(log.target_type || log.target_id) && (
                          <div className="truncate font-mono text-[11px] text-foreground">
                            {log.target_type}
                            {log.target_id ? `:${log.target_id}` : ''}
                          </div>
                        )}
                        {metaSummary && (
                          <div
                            className="truncate font-mono text-[11px] text-muted"
                            title={metaSummary}
                          >
                            {metaSummary}
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-2 text-right">
                        {cleanIp ? (
                          <Button
                            size="sm"
                            variant="danger-soft"
                            isDisabled={blockingIp === cleanIp}
                            onPress={() => void handleBlockIpRow(cleanIp, log.action)}
                          >
                            <Ban className="size-3.5" />
                            {t('admin:security.audit.quickBlockIp')}
                          </Button>
                        ) : (
                          <span className="text-muted">—</span>
                        )}
                      </td>
                    </tr>
                  );
                })}
                {auditLogs.length === 0 && (
                  <tr>
                    <td colSpan={6} className="px-3 py-8 text-center text-muted">
                      <div className="inline-flex items-center gap-1.5">
                        <Shield className="size-4" />
                        {t('settings:usersAudit.audit.emptyLogs')}
                      </div>
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted">
            <span>
              {t('settings:usersAudit.audit.pagination', {
                page: auditPage + 1,
                totalPages,
                total: auditTotal,
              })}
            </span>
            <div className="flex items-center gap-1.5">
              <Button
                size="sm"
                variant="secondary"
                isDisabled={auditPage <= 0 || auditQuery.isFetching}
                onPress={() => setAuditPage((p) => Math.max(0, p - 1))}
              >
                <ChevronLeft className="size-3.5" />
                {t('settings:usersAudit.audit.prevPage')}
              </Button>
              <Button
                size="sm"
                variant="secondary"
                isDisabled={auditPage + 1 >= totalPages || auditQuery.isFetching}
                onPress={() => setAuditPage((p) => p + 1)}
              >
                {t('settings:usersAudit.audit.nextPage')}
                <ChevronRight className="size-3.5" />
              </Button>
            </div>
          </div>
        </>
      )}
    </div>
  );
}
