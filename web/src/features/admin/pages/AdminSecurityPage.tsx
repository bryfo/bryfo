import { lazy, Suspense, useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowsRotateRight,
  Ban,
  Bell,
  FloppyDisk,
  Plus,
  Pulse,
  ShieldCheck,
  ShieldKeyhole,
  TrashBin,
  TriangleExclamation,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  Input,
  Label,
  ListBox,
  Select,
  Separator,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import {
  addAdminBlocklistEntry,
  getAdminSecurityAlerts,
  getAdminSecurityPosture,
  getAdminSMTPConfig,
  listAdminBlocklist,
  removeAdminBlocklistEntry,
  saveAdminSecurityAlerts,
  saveAdminSMTPConfig,
  testAdminSMTPConfig,
  type BlocklistEntry,
} from '@/lib/api/adminExtras';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { User } from '@/lib/api/types';
import { commercialApi } from '@/shared/api/commercial';
import { formatLocaleDateTime, formatLocaleNumber } from '@/shared/i18n';
import { useStepUp } from '../StepUpContext';

const OidcSettingsCard = lazy(() => import('../components/security/OidcSettingsCard'));
const MailOAuthSettingsCard = lazy(() => import('../components/security/MailOAuthSettingsCard'));
const TurnstileSettingsCard = lazy(() => import('../components/security/TurnstileSettingsCard'));
const UsersAuditPanel = lazy(() =>
  import('../components/UsersAuditPanel').then((mod) => ({ default: mod.UsersAuditPanel })),
);

interface AdminSecurityPageProps {
  currentUser: User;
}

export function AdminSecurityPage({ currentUser }: AdminSecurityPageProps) {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();
  const [errMsg, setErrMsg] = useState<string | null>(null);

  // 1. 24h Security Posture
  const postureQuery = useQuery({
    queryKey: ['admin', 'security', 'posture'],
    queryFn: getAdminSecurityPosture,
  });

  // 2. Site Policy & 5 Emergency Circuit Breakers
  const policyQuery = useQuery({
    queryKey: ['admin', 'site-policy'],
    queryFn: commercialApi.adminGetSitePolicy,
  });

  const [openReg, setOpenReg] = useState(false);
  const [requireVerify, setRequireVerify] = useState(false);
  const [billingEnabled, setBillingEnabled] = useState(false);
  const [emergencyReadOnly, setEmergencyReadOnly] = useState(false);
  const [outboundSmtpPaused, setOutboundSmtpPaused] = useState(false);
  const [mcpDisabled, setMcpDisabled] = useState(false);
  const [aiDisabled, setAiDisabled] = useState(false);
  const [inviteOidcPaused, setInviteOidcPaused] = useState(false);
  const [maintenanceBanner, setMaintenanceBanner] = useState('');

  useEffect(() => {
    const p = policyQuery.data?.policy;
    if (!p) return;
    setOpenReg(p.open_registration);
    setRequireVerify(p.require_email_verify);
    setBillingEnabled(Boolean(p.billing_enabled));
    setEmergencyReadOnly(Boolean(p.emergency_read_only));
    setOutboundSmtpPaused(Boolean(p.outbound_smtp_paused));
    setMcpDisabled(Boolean(p.mcp_disabled));
    setAiDisabled(Boolean(p.ai_disabled));
    setInviteOidcPaused(Boolean(p.invite_and_oidc_register_paused));
    setMaintenanceBanner(p.maintenance_banner ?? '');
  }, [policyQuery.data]);

  const savePolicyMut = useMutation({
    mutationFn: () =>
      runWithStepUp(() =>
        commercialApi.adminSaveSitePolicy({
          open_registration: openReg,
          require_email_verify: policyQuery.data?.policy?.system_smtp_configured
            ? requireVerify
            : false,
          billing_enabled: billingEnabled,
          emergency_read_only: emergencyReadOnly,
          outbound_smtp_paused: outboundSmtpPaused,
          mcp_disabled: mcpDisabled,
          ai_disabled: aiDisabled,
          invite_and_oidc_register_paused: inviteOidcPaused,
          maintenance_banner: maintenanceBanner.trim(),
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:security.sitePolicySaved'));
      void qc.invalidateQueries({ queryKey: ['admin', 'site-policy'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'overview'] });
      void qc.invalidateQueries({ queryKey: ['auth', 'providers'] });
      void qc.invalidateQueries({ queryKey: ['billing'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  // 3a. System Transactional SMTP Config
  const smtpQuery = useQuery({
    queryKey: ['admin', 'smtp-config'],
    queryFn: getAdminSMTPConfig,
  });

  const [smtpHost, setSmtpHost] = useState('');
  const [smtpPort, setSmtpPort] = useState('587');
  const [smtpSecurity, setSmtpSecurity] = useState('starttls');
  const [smtpFrom, setSmtpFrom] = useState('');
  const [smtpUsername, setSmtpUsername] = useState('');
  const [smtpPassword, setSmtpPassword] = useState('');
  const [testToEmail, setTestToEmail] = useState(currentUser.email || '');

  useEffect(() => {
    const c = smtpQuery.data?.config;
    if (!c) return;
    setSmtpHost(c.host || '');
    setSmtpPort(String(c.port || 587));
    setSmtpSecurity(c.security || 'starttls');
    setSmtpFrom(c.from || '');
    setSmtpUsername(c.username || '');
  }, [smtpQuery.data]);

  const saveSmtpMut = useMutation({
    mutationFn: (clearPwd: boolean) =>
      runWithStepUp(() =>
        saveAdminSMTPConfig({
          host: smtpHost.trim(),
          port: Number.parseInt(smtpPort, 10) || 587,
          security: smtpSecurity,
          from: smtpFrom.trim(),
          username: smtpUsername.trim(),
          password: clearPwd ? undefined : smtpPassword.trim() || undefined,
          clear_password: clearPwd || undefined,
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      setSmtpPassword('');
      toast.success(t('admin:security.smtp.savedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'smtp-config'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'site-policy'] });
      void qc.invalidateQueries({ queryKey: ['auth', 'providers'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const testSmtpMut = useMutation({
    mutationFn: () => runWithStepUp(() => testAdminSMTPConfig(testToEmail.trim() || undefined)),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(
        t('admin:security.smtp.testSentToast', {
          email: testToEmail.trim() || currentUser.email,
        }),
      );
    },
    onError: (err: Error) => showErrorToast(err),
  });

  // 3b. High-Risk Real-Time Security Alerts
  const alertsQuery = useQuery({
    queryKey: ['admin', 'security', 'alerts'],
    queryFn: getAdminSecurityAlerts,
  });

  const [alertsEnabled, setAlertsEnabled] = useState(false);
  const [webhookUrl, setWebhookUrl] = useState('');
  const [alertEmail, setAlertEmail] = useState('');

  useEffect(() => {
    const c = alertsQuery.data?.config;
    if (!c) return;
    setAlertsEnabled(Boolean(c.enabled));
    setWebhookUrl(c.webhook_url || '');
    setAlertEmail(c.alert_email || '');
  }, [alertsQuery.data]);

  const saveAlertsMut = useMutation({
    mutationFn: (clearWebhook: boolean) =>
      runWithStepUp(() =>
        saveAdminSecurityAlerts({
          enabled: alertsEnabled,
          webhook_url: clearWebhook ? '' : webhookUrl.trim(),
          clear_webhook_url: clearWebhook || undefined,
          alert_email: alertEmail.trim(),
        }),
      ),
    onSuccess: (res) => {
      if (!res) return;
      setWebhookUrl('');
      toast.success(t('admin:security.alerts.savedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'security', 'alerts'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  // 4. Dynamic Blocklist Wall
  const [blockFilterType, setBlockFilterType] = useState<'ALL' | 'ip' | 'email_domain'>('ALL');
  const [blockType, setBlockType] = useState<'ip' | 'email_domain'>('ip');
  const [blockTarget, setBlockTarget] = useState('');
  const [blockReason, setBlockReason] = useState('');
  const [blockExpiresHours, setBlockExpiresHours] = useState('24');
  const [quickBlockDialog, setQuickBlockDialog] = useState<{ ip: string; reason: string } | null>(
    null,
  );
  const [quickBlockHours, setQuickBlockHours] = useState('24');

  const blocklistQuery = useQuery({
    queryKey: ['admin', 'security', 'blocklist', blockFilterType],
    queryFn: () => listAdminBlocklist(blockFilterType === 'ALL' ? undefined : blockFilterType),
  });

  const addBlockMut = useMutation({
    mutationFn: (payload: {
      block_type: 'ip' | 'email_domain';
      target: string;
      reason?: string;
      expires_in_hours?: number;
    }) => runWithStepUp(() => addAdminBlocklistEntry(payload)),
    onSuccess: (res, vars) => {
      if (!res) return;
      setBlockTarget('');
      setBlockReason('');
      setQuickBlockDialog(null);
      toast.success(t('admin:security.blocklist.addedToast', { target: vars.target }));
      void qc.invalidateQueries({ queryKey: ['admin', 'security', 'blocklist'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'security', 'posture'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const removeBlockMut = useMutation({
    mutationFn: (entry: BlocklistEntry) =>
      runWithStepUp(() => removeAdminBlocklistEntry(entry.id)),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:security.blocklist.removedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'security', 'blocklist'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'security', 'posture'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const p = policyQuery.data?.policy;
  const posture = postureQuery.data?.posture;
  const smtpReady = Boolean(p?.system_smtp_configured || smtpQuery.data?.config?.host);
  const anyBreakerActive =
    emergencyReadOnly ||
    outboundSmtpPaused ||
    mcpDisabled ||
    aiDisabled ||
    inviteOidcPaused;

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold">{t('admin:security.title')}</h1>
          <p className="mt-0.5 text-xs text-muted">{t('admin:security.subtitle')}</p>
        </div>
        <Button
          size="sm"
          variant="secondary"
          onPress={() => {
            void postureQuery.refetch();
            void policyQuery.refetch();
            void smtpQuery.refetch();
            void alertsQuery.refetch();
            void blocklistQuery.refetch();
            void qc.invalidateQueries({ queryKey: ['admin', 'audit-logs'] });
          }}
        >
          <ArrowsRotateRight className="size-3.5" />
          {t('common:refresh')}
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

      {/* 1. 24h Blue-Team Security Posture Dashboard */}
      <Surface
        variant="secondary"
        className="space-y-3.5 rounded-2xl border border-border p-5 text-xs"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Pulse className="size-4 text-accent" />
            <span className="text-sm font-semibold">{t('admin:security.posture.title')}</span>
          </div>
          {posture?.generated_at && (
            <span className="font-mono text-[11px] text-muted">
              {formatLocaleDateTime(posture.generated_at)}
            </span>
          )}
        </div>

        {postureQuery.isLoading ? (
          <div className="flex justify-center py-6">
            <Spinner size="sm" />
          </div>
        ) : (
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
            {[
              {
                label: t('admin:security.posture.failedLogins'),
                val: posture?.failed_logins_24h ?? 0,
                warn: (posture?.failed_logins_24h ?? 0) > 10,
              },
              {
                label: t('admin:security.posture.ssrfBlocked'),
                val: posture?.ssrf_blocked_24h ?? 0,
                danger: (posture?.ssrf_blocked_24h ?? 0) > 0,
              },
              {
                label: t('admin:security.posture.idorSuspected'),
                val: posture?.idor_scan_suspected_24h ?? 0,
                danger: (posture?.idor_scan_suspected_24h ?? 0) > 0,
              },
              {
                label: t('admin:security.posture.vcodeLockouts'),
                val: posture?.verification_lockouts_24h ?? 0,
                warn: (posture?.verification_lockouts_24h ?? 0) > 0,
              },
              {
                label: t('admin:security.posture.activeAdminSessions'),
                val: posture?.active_admin_sessions ?? 0,
              },
              {
                label: t('admin:security.posture.activeBlocklistRules'),
                val: posture?.active_blocklist_rules ?? 0,
              },
            ].map((item) => (
              <div
                key={item.label}
                className="rounded-xl border border-border/80 bg-surface p-3.5"
              >
                <div className="text-[11px] text-muted">{item.label}</div>
                <div
                  className={`mt-1.5 font-mono text-2xl font-bold tabular-nums ${
                    item.danger
                      ? 'text-danger'
                      : item.warn
                        ? 'text-warning'
                        : 'text-foreground'
                  }`}
                >
                  {formatLocaleNumber(item.val)}
                </div>
              </div>
            ))}
          </div>
        )}
      </Surface>

      {/* 2. Site Registration Policy & 5 Emergency Circuit Breakers */}
      <Surface
        variant="secondary"
        className="space-y-4 rounded-2xl border border-border p-5 text-xs"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <ShieldKeyhole className="size-4 text-accent" />
            <span className="text-sm font-semibold">{t('admin:security.policySectionTitle')}</span>
          </div>
          {anyBreakerActive && (
            <Chip size="sm" variant="soft" color="danger">
              {t('admin:security.breakersActiveBadge')}
            </Chip>
          )}
        </div>

        {policyQuery.isLoading ? (
          <div className="flex justify-center py-6">
            <Spinner />
          </div>
        ) : (
          <>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div className="flex items-center justify-between gap-3 rounded-xl border border-border/70 bg-surface p-3">
                <span className="font-medium">{t('admin:security.openRegister')}</span>
                <Switch isSelected={openReg} onChange={setOpenReg}>
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                  </Switch.Content>
                </Switch>
              </div>

              <div className="space-y-1.5 rounded-xl border border-border/70 bg-surface p-3">
                <div className="flex items-center justify-between gap-3">
                  <span className="font-medium">{t('admin:security.requireEmailVerify')}</span>
                  <Switch
                    isSelected={smtpReady ? requireVerify : false}
                    isDisabled={!smtpReady}
                    onChange={setRequireVerify}
                  >
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                    </Switch.Content>
                  </Switch>
                </div>
                {!smtpReady && (
                  <p className="text-[11px] text-warning">
                    {t('admin:security.requireEmailVerifySmtpHint')}
                  </p>
                )}
              </div>

              <div className="space-y-1 rounded-xl border border-border/70 bg-surface p-3">
                <div className="flex items-center justify-between gap-3">
                  <span className="font-medium">{t('admin:security.billingEnabledToggle')}</span>
                  <Switch isSelected={billingEnabled} onChange={setBillingEnabled}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                    </Switch.Content>
                  </Switch>
                </div>
                <p className="text-[11px] text-muted">
                  {t('admin:security.billingEnabledDesc')}
                </p>
              </div>
            </div>

            <TextField
              value={maintenanceBanner}
              onChange={(v) => setMaintenanceBanner(v.slice(0, 500))}
            >
              <Label className="text-xs">{t('admin:security.maintenanceBannerLabel')}</Label>
              <Input
                placeholder={t('admin:security.maintenanceBannerPlaceholder')}
                variant="primary"
              />
            </TextField>

            <Separator />

            <div className="space-y-2.5">
              <div className="flex items-center gap-1.5 font-semibold text-danger">
                <TriangleExclamation className="size-4" />
                <span>{t('admin:security.breakersTitle')}</span>
              </div>
              <p className="text-[11px] text-muted">{t('admin:security.breakersDesc')}</p>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                {[
                  {
                    id: 'emergency_read_only',
                    title: t('admin:security.breakers.emergencyReadOnly'),
                    desc: t('admin:security.breakers.emergencyReadOnlyDesc'),
                    val: emergencyReadOnly,
                    set: setEmergencyReadOnly,
                  },
                  {
                    id: 'outbound_smtp_paused',
                    title: t('admin:security.breakers.outboundSmtpPaused'),
                    desc: t('admin:security.breakers.outboundSmtpPausedDesc'),
                    val: outboundSmtpPaused,
                    set: setOutboundSmtpPaused,
                  },
                  {
                    id: 'mcp_disabled',
                    title: t('admin:security.breakers.mcpDisabled'),
                    desc: t('admin:security.breakers.mcpDisabledDesc'),
                    val: mcpDisabled,
                    set: setMcpDisabled,
                  },
                  {
                    id: 'ai_disabled',
                    title: t('admin:security.breakers.aiDisabled'),
                    desc: t('admin:security.breakers.aiDisabledDesc'),
                    val: aiDisabled,
                    set: setAiDisabled,
                  },
                  {
                    id: 'invite_and_oidc_register_paused',
                    title: t('admin:security.breakers.registerPaused'),
                    desc: t('admin:security.breakers.registerPausedDesc'),
                    val: inviteOidcPaused,
                    set: setInviteOidcPaused,
                  },
                ].map((b) => (
                  <div
                    key={b.id}
                    className={`flex items-start justify-between gap-3 rounded-xl border p-3 ${
                      b.val
                        ? 'border-danger/50 bg-danger/10'
                        : 'border-border/70 bg-surface'
                    }`}
                  >
                    <div className="space-y-0.5">
                      <div className="font-medium text-foreground">{b.title}</div>
                      <div className="text-[11px] text-muted">{b.desc}</div>
                    </div>
                    <Switch isSelected={b.val} onChange={b.set}>
                      <Switch.Content>
                        <Switch.Control>
                          <Switch.Thumb />
                        </Switch.Control>
                      </Switch.Content>
                    </Switch>
                  </div>
                ))}
              </div>
            </div>

            <div className="flex justify-end">
              <Button
                size="sm"
                variant="primary"
                isDisabled={savePolicyMut.isPending}
                onPress={() => savePolicyMut.mutate()}
              >
                <FloppyDisk className="size-3.5" />
                {savePolicyMut.isPending ? t('common:saving') : t('common:save')}
              </Button>
            </div>
          </>
        )}
      </Surface>

      {/* 2b. Dynamic Identity, Mail XOAUTH2 & Bot Shield Controls */}
      <ErrorBoundary variant="inline">
        <Suspense
          fallback={
            <div className="flex justify-center py-8">
              <Spinner size="sm" />
            </div>
          }
        >
          <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
            <OidcSettingsCard />
            <TurnstileSettingsCard />
          </div>
          <MailOAuthSettingsCard />
        </Suspense>
      </ErrorBoundary>

      {/* 3. System Transactional SMTP & High-Risk Security Alerts */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        {/* 3a. System Transactional SMTP */}
        <Surface
          variant="secondary"
          className="space-y-3.5 rounded-2xl border border-border p-5 text-xs"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div className="flex items-center gap-2">
                <ShieldCheck className="size-4 text-accent" />
                <span className="text-sm font-semibold">{t('admin:security.smtp.title')}</span>
              </div>
              <p className="mt-0.5 text-muted">{t('admin:security.smtp.desc')}</p>
            </div>
            <Chip
              size="sm"
              variant="soft"
              color={smtpQuery.data?.config?.host ? 'success' : 'default'}
            >
              {t(`admin:configSource.${smtpQuery.data?.config?.source || 'none'}`, {
                defaultValue: smtpQuery.data?.config?.source || 'none',
              })}
            </Chip>
          </div>

          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
            <TextField className="sm:col-span-2" value={smtpHost} onChange={setSmtpHost}>
              <Label className="text-xs">{t('admin:security.smtp.hostLabel')}</Label>
              <Input className="font-mono" placeholder="smtp.example.com" variant="primary" />
            </TextField>
            <TextField value={smtpPort} onChange={setSmtpPort}>
              <Label className="text-xs">{t('admin:security.smtp.portLabel')}</Label>
              <Input className="font-mono" inputMode="numeric" variant="primary" />
            </TextField>
          </div>

          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <Select
              fullWidth
              variant="primary"
              value={smtpSecurity}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) setSmtpSecurity(String(k));
              }}
            >
              <Label className="text-xs">{t('admin:security.smtp.securityLabel')}</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="starttls" textValue={t('admin:security.smtp.secStarttls')}>
                    <Label>{t('admin:security.smtp.secStarttls')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="tls" textValue={t('admin:security.smtp.secTls')}>
                    <Label>{t('admin:security.smtp.secTls')}</Label>
                  </ListBox.Item>
                  <ListBox.Item id="none" textValue={t('admin:security.smtp.secNone')}>
                    <Label>{t('admin:security.smtp.secNone')}</Label>
                  </ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>

            <TextField value={smtpFrom} onChange={setSmtpFrom}>
              <Label className="text-xs">{t('admin:security.smtp.fromLabel')}</Label>
              <Input
                className="font-mono"
                placeholder="Bryfo <noreply@example.com>"
                variant="primary"
              />
            </TextField>

            <TextField value={smtpUsername} onChange={setSmtpUsername}>
              <Label className="text-xs">{t('admin:security.smtp.usernameLabel')}</Label>
              <Input className="font-mono" variant="primary" />
            </TextField>

            <TextField type="password" value={smtpPassword} onChange={setSmtpPassword}>
              <Label className="text-xs">
                {t('admin:security.smtp.passwordLabel')}{' '}
                {smtpQuery.data?.config?.has_password ? t('admin:orders.configuredTag') : ''}
              </Label>
              <Input
                className="font-mono"
                placeholder={t('admin:orders.keepExistingPlaceholder')}
                variant="primary"
              />
            </TextField>
          </div>

          <div className="flex flex-wrap items-center justify-end gap-2">
            {smtpQuery.data?.config?.has_password && (
              <Button
                size="sm"
                variant="ghost"
                isDisabled={saveSmtpMut.isPending}
                onPress={() => saveSmtpMut.mutate(true)}
              >
                {t('admin:security.smtp.clearPassword')}
              </Button>
            )}
            <Button
              size="sm"
              variant="primary"
              isDisabled={saveSmtpMut.isPending}
              onPress={() => saveSmtpMut.mutate(false)}
            >
              <FloppyDisk className="size-3.5" />
              {saveSmtpMut.isPending ? t('common:saving') : t('common:save')}
            </Button>
          </div>

          <Separator />

          <div className="flex flex-wrap items-end gap-2">
            <TextField className="min-w-0 flex-1" value={testToEmail} onChange={setTestToEmail}>
              <Label className="text-xs">{t('admin:security.smtp.testEmailLabel')}</Label>
              <Input
                className="font-mono"
                placeholder={currentUser.email}
                variant="primary"
              />
            </TextField>
            <Button
              size="sm"
              variant="secondary"
              className="h-9"
              isDisabled={testSmtpMut.isPending || !smtpHost.trim()}
              onPress={() => testSmtpMut.mutate()}
            >
              {testSmtpMut.isPending
                ? t('common:loading')
                : t('admin:security.smtp.sendTestButton')}
            </Button>
          </div>
        </Surface>

        {/* 3b. High-Risk Real-Time Security Alerts */}
        <Surface
          variant="secondary"
          className="flex flex-col justify-between space-y-4 rounded-2xl border border-border p-5 text-xs"
        >
          <div className="space-y-3.5">
            <div className="flex items-center justify-between gap-3">
              <div>
                <div className="flex items-center gap-2">
                  <Bell className="size-4 text-accent" />
                  <span className="text-sm font-semibold">{t('admin:security.alerts.title')}</span>
                </div>
                <p className="mt-0.5 text-muted">{t('admin:security.alerts.desc')}</p>
              </div>
              <Switch isSelected={alertsEnabled} onChange={setAlertsEnabled}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                </Switch.Content>
              </Switch>
            </div>

            <TextField type="password" value={webhookUrl} onChange={setWebhookUrl}>
              <Label className="text-xs">
                {t('admin:security.alerts.webhookLabel')}{' '}
                {alertsQuery.data?.config?.webhook_configured ? t('admin:orders.configuredTag') : ''}
              </Label>
              <Input
                className="font-mono"
                placeholder={
                  alertsQuery.data?.config?.webhook_url_masked ||
                  (alertsQuery.data?.config?.webhook_configured
                    ? t('admin:orders.keepExistingPlaceholder')
                    : 'https://hooks.slack.com/services/...')
                }
                variant="primary"
              />
            </TextField>

            <TextField value={alertEmail} onChange={setAlertEmail}>
              <Label className="text-xs">{t('admin:security.alerts.emailLabel')}</Label>
              <Input
                className="font-mono"
                placeholder="secops@example.com"
                variant="primary"
              />
            </TextField>

            <div className="rounded-xl border border-border/70 bg-surface p-3 text-[11px] text-muted">
              {t('admin:security.alerts.eventsHint')}
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-end gap-2">
            {alertsQuery.data?.config?.webhook_configured && (
              <Button
                size="sm"
                variant="ghost"
                isDisabled={saveAlertsMut.isPending}
                onPress={() => saveAlertsMut.mutate(true)}
              >
                {t('admin:security.alerts.clearWebhook')}
              </Button>
            )}
            <Button
              size="sm"
              variant="primary"
              isDisabled={saveAlertsMut.isPending}
              onPress={() => saveAlertsMut.mutate(false)}
            >
              <FloppyDisk className="size-3.5" />
              {saveAlertsMut.isPending ? t('common:saving') : t('common:save')}
            </Button>
          </div>
        </Surface>
      </div>

      {/* 4. Dynamic IP/CIDR & Email Domain Blocklist Wall */}
      <Surface
        variant="secondary"
        className="space-y-4 rounded-2xl border border-border p-5 text-xs"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-2">
              <Ban className="size-4 text-danger" />
              <span className="text-sm font-semibold">{t('admin:security.blocklist.title')}</span>
            </div>
            <p className="mt-0.5 text-muted">{t('admin:security.blocklist.desc')}</p>
          </div>

          <div className="flex gap-1.5">
            {(['ALL', 'ip', 'email_domain'] as const).map((bt) => (
              <Button
                key={bt}
                size="sm"
                variant={blockFilterType === bt ? 'primary' : 'secondary'}
                onPress={() => setBlockFilterType(bt)}
              >
                {bt === 'ALL'
                  ? t('admin:security.blocklist.filterAll')
                  : bt === 'ip'
                    ? t('admin:security.blocklist.typeIp')
                    : t('admin:security.blocklist.typeDomain')}
              </Button>
            ))}
          </div>
        </div>

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-12">
          <div className="sm:col-span-3">
            <Select
              fullWidth
              variant="primary"
              value={blockType}
              onChange={(k) => {
                if (k != null && !Array.isArray(k)) {
                  setBlockType(String(k) as 'ip' | 'email_domain');
                }
              }}
            >
              <Label className="text-xs">{t('admin:security.blocklist.typeLabel')}</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="ip" textValue={t('admin:security.blocklist.typeIp')}>
                    <Label>{t('admin:security.blocklist.typeIp')}</Label>
                  </ListBox.Item>
                  <ListBox.Item
                    id="email_domain"
                    textValue={t('admin:security.blocklist.typeDomain')}
                  >
                    <Label>{t('admin:security.blocklist.typeDomain')}</Label>
                  </ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>
          </div>

          <div className="sm:col-span-3">
            <TextField value={blockTarget} onChange={setBlockTarget}>
              <Label className="text-xs">{t('admin:security.blocklist.targetLabel')}</Label>
              <Input
                className="font-mono"
                placeholder={blockType === 'ip' ? '203.0.113.0/24' : 'disposable.example'}
                variant="primary"
              />
            </TextField>
          </div>

          <div className="sm:col-span-3">
            <TextField value={blockReason} onChange={setBlockReason}>
              <Label className="text-xs">{t('admin:security.blocklist.reasonLabel')}</Label>
              <Input
                placeholder={t('admin:security.blocklist.reasonPlaceholder')}
                variant="primary"
              />
            </TextField>
          </div>

          <div className="sm:col-span-3 flex items-end gap-2">
            <TextField className="min-w-0 flex-1" value={blockExpiresHours} onChange={setBlockExpiresHours}>
              <Label className="text-xs">{t('admin:security.blocklist.expiresHoursLabel')}</Label>
              <Input className="font-mono" inputMode="numeric" variant="primary" />
            </TextField>
            <Button
              size="sm"
              variant="danger"
              className="h-9 shrink-0"
              isDisabled={!blockTarget.trim() || addBlockMut.isPending}
              onPress={() =>
                addBlockMut.mutate({
                  block_type: blockType,
                  target: blockTarget.trim(),
                  reason: blockReason.trim() || undefined,
                  expires_in_hours: Number.parseInt(blockExpiresHours, 10) || 0,
                })
              }
            >
              <Plus className="size-3.5" />
              {t('admin:security.blocklist.addButton')}
            </Button>
          </div>
        </div>

        <div className="overflow-x-auto rounded-xl border border-border bg-surface">
          {blocklistQuery.isLoading ? (
            <div className="flex justify-center py-8">
              <Spinner size="sm" />
            </div>
          ) : (
            <table className="w-full min-w-[640px] text-left text-xs">
              <thead className="border-b border-border bg-default/40 text-muted">
                <tr>
                  <th className="px-3 py-2">{t('admin:security.blocklist.colType')}</th>
                  <th className="px-3 py-2">{t('admin:security.blocklist.colTarget')}</th>
                  <th className="px-3 py-2">{t('admin:security.blocklist.colReason')}</th>
                  <th className="px-3 py-2">{t('admin:security.blocklist.colExpires')}</th>
                  <th className="px-3 py-2 text-right">{t('common:actions')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border/60">
                {(blocklistQuery.data?.entries ?? []).length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-3 py-6 text-center text-muted">
                      {t('admin:security.blocklist.empty')}
                    </td>
                  </tr>
                ) : (
                  (blocklistQuery.data?.entries ?? []).map((entry) => (
                    <tr key={entry.id}>
                      <td className="px-3 py-2">
                        <Chip
                          size="sm"
                          variant="soft"
                          color={entry.block_type === 'ip' ? 'danger' : 'warning'}
                        >
                          {entry.block_type === 'ip'
                            ? t('admin:security.blocklist.typeIp')
                            : t('admin:security.blocklist.typeDomain')}
                        </Chip>
                      </td>
                      <td className="px-3 py-2 font-mono font-medium">{entry.target}</td>
                      <td className="px-3 py-2 text-muted">{entry.reason || '—'}</td>
                      <td className="px-3 py-2 text-muted">
                        {entry.expires_at
                          ? formatLocaleDateTime(entry.expires_at)
                          : t('admin:security.blocklist.permanent')}
                      </td>
                      <td className="px-3 py-2 text-right">
                        <Button
                          size="sm"
                          variant="ghost"
                          isDisabled={removeBlockMut.isPending}
                          onPress={() => removeBlockMut.mutate(entry)}
                        >
                          <TrashBin className="size-3.5" />
                          {t('admin:security.blocklist.unblockButton')}
                        </Button>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          )}
        </div>
      </Surface>

      {/* 5. Full Security Audit Logs (UsersAuditPanel in pure audit-only mode) */}
      <ErrorBoundary variant="inline">
        <Suspense
          fallback={
            <div className="flex justify-center py-8">
              <Spinner size="sm" />
            </div>
          }
        >
          <UsersAuditPanel
            auditOnly
            currentUser={currentUser}
            onError={setErrMsg}
            onQuickBlockIp={(ip, reason) => {
              setQuickBlockHours('24');
              setQuickBlockDialog({ ip, reason });
            }}
          />
        </Suspense>
      </ErrorBoundary>

      {/* Quick Block IP from Audit Log Confirmation Dialog */}
      <AlertDialog.Backdrop
        isOpen={!!quickBlockDialog}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setQuickBlockDialog(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('admin:security.audit.quickBlockIp')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-3 text-xs">
              <p className="text-muted">
                {t('admin:security.audit.quickBlockDesc', { ip: quickBlockDialog?.ip ?? '' })}
              </p>
              <TextField value={quickBlockHours} onChange={setQuickBlockHours}>
                <Label className="text-xs">{t('admin:security.blocklist.expiresHoursLabel')}</Label>
                <Input className="font-mono" inputMode="numeric" variant="primary" />
              </TextField>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isDisabled={addBlockMut.isPending}
                onPress={() => {
                  if (!quickBlockDialog) return;
                  addBlockMut.mutate({
                    block_type: 'ip',
                    target: quickBlockDialog.ip,
                    reason: quickBlockDialog.reason,
                    expires_in_hours: Number.parseInt(quickBlockHours, 10) || 0,
                  });
                }}
              >
                {t('admin:security.blocklist.addButton')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}
