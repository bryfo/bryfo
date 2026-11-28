import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowsRotateRight,
  ChevronLeft,
  ChevronRight,
  CircleCheck,
  Copy,
  Display,
  Ellipsis,
  Key,
  Persons,
  Plus,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  CloseButton,
  Dropdown,
  Input,
  Label,
  ListBox,
  Modal,
  Select,
  Separator,
  Spinner,
  Surface,
  Switch,
  Tabs,
  TextField,
  toast,
} from '@heroui/react';
import {
  createAdminUser,
  deleteAdminUser,
  disableAdminUserTOTP,
  listAdminUserMailAccounts,
  listAdminUserMcpTokens,
  listAdminUsers,
  listAdminUserSessions,
  resetAdminUserPassword,
  revokeAdminUserMcpToken,
  revokeAdminUserSessionByHash,
  revokeAdminUserSessions,
  setAdminUserRole,
  setAdminUserStatus,
  syncAdminUserMailAccount,
  verifyAdminUserEmail,
  type AdminUserAPIToken,
  type AdminUserSession,
  type AdminUserSummary,
} from '@/lib/api/adminExtras';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { MailAccount, User } from '@/lib/api/types';
import { commercialApi, type CreditLedgerEntry } from '@/shared/api/commercial';
import {
  formatLocaleBytes,
  formatLocaleDateTime,
  formatLocaleNumber,
} from '@/shared/i18n';
import { useStepUp } from '../StepUpContext';

interface AdminUsersPageProps {
  billingEnabled: boolean;
  currentUser?: User;
}

type InspectTab = 'sessions' | 'tokens' | 'mailboxes';

const USERS_PAGE_SIZE = 50;
const LEDGER_PAGE_SIZE = 50;

function summarizeUserAgent(ua?: string): string {
  if (!ua) return '—';
  const trimmed = ua.trim();
  if (!trimmed) return '—';
  const browser =
    trimmed.includes('Edg/')
      ? 'Edge'
      : trimmed.includes('Firefox/')
        ? 'Firefox'
        : trimmed.includes('Chrome/')
          ? 'Chrome'
          : trimmed.includes('Safari/')
            ? 'Safari'
            : trimmed.slice(0, 32);
  const os =
    trimmed.includes('Windows')
      ? 'Windows'
      : trimmed.includes('Mac OS X') || trimmed.includes('Macintosh')
        ? 'macOS'
        : trimmed.includes('Android')
          ? 'Android'
          : trimmed.includes('iPhone') || trimmed.includes('iPad')
            ? 'iOS'
            : trimmed.includes('Linux')
              ? 'Linux'
              : '';
  return os ? `${browser} · ${os}` : browser;
}

export function AdminUsersPage({ billingEnabled, currentUser }: AdminUsersPageProps) {
  const { t } = useTranslation(['admin', 'billing', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const [sectionTab, setSectionTab] = useState<'users' | 'invites'>('users');

  // Server-side filters & pagination
  const [searchInput, setSearchInput] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [roleFilter, setRoleFilter] = useState<'ALL' | 'admin' | 'member'>('ALL');
  const [statusFilter, setStatusFilter] = useState<'ALL' | 'active' | 'disabled'>('ALL');
  const [page, setPage] = useState(0);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQuery(searchInput.trim());
      setPage(0);
    }, 280);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  // Create user modal state
  const [createOpen, setCreateOpen] = useState(false);
  const [createEmail, setCreateEmail] = useState('');
  const [createDisplayName, setCreateDisplayName] = useState('');
  const [createPassword, setCreatePassword] = useState('');
  const [createRole, setCreateRole] = useState<'member' | 'admin'>('member');
  const [createEmailVerified, setCreateEmailVerified] = useState(true);
  const [createErr, setCreateErr] = useState<string | null>(null);

  // Billing modals
  const [creditTarget, setCreditTarget] = useState<AdminUserSummary | null>(null);
  const [deltaCredits, setDeltaCredits] = useState('1000');
  const [creditPool, setCreditPool] = useState<'paid' | 'bonus'>('bonus');
  const [creditReason, setCreditReason] = useState('');
  const [expiresDays, setExpiresDays] = useState('30');

  const [planTarget, setPlanTarget] = useState<AdminUserSummary | null>(null);
  const [targetPlanId, setTargetPlanId] = useState('pro');
  const [planDays, setPlanDays] = useState('30');

  const [ledgerTarget, setLedgerTarget] = useState<AdminUserSummary | null>(null);
  const [ledgerPage, setLedgerPage] = useState(0);

  // Governance modals & confirm dialogs
  const [busyUserId, setBusyUserId] = useState<string | null>(null);
  const [freezeTarget, setFreezeTarget] = useState<AdminUserSummary | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<AdminUserSummary | null>(null);
  const [roleTarget, setRoleTarget] = useState<AdminUserSummary | null>(null);
  const [totpRescueTarget, setTotpRescueTarget] = useState<AdminUserSummary | null>(null);

  const [inspectTarget, setInspectTarget] = useState<AdminUserSummary | null>(null);
  const [inspectTab, setInspectTab] = useState<InspectTab>('sessions');
  const [revokingSessionHash, setRevokingSessionHash] = useState<string | null>(null);
  const [revokingTokenId, setRevokingTokenId] = useState<string | null>(null);
  const [syncingAccountId, setSyncingAccountId] = useState<string | null>(null);

  const [resetTarget, setResetTarget] = useState<AdminUserSummary | null>(null);
  const [resetPwd, setResetPwd] = useState('');
  const [resetPwdConfirm, setResetPwdConfirm] = useState('');
  const [resetErr, setResetErr] = useState<string | null>(null);
  const [resetting, setResetting] = useState(false);

  // Invite code creation
  const [inviteMaxUses, setInviteMaxUses] = useState('5');
  const [inviteExpiresHours, setInviteExpiresHours] = useState('168');
  const [createdInviteCode, setCreatedInviteCode] = useState<string | null>(null);

  const isActiveParam =
    statusFilter === 'active' ? true : statusFilter === 'disabled' ? false : undefined;

  const usersQuery = useQuery({
    queryKey: [
      'admin',
      'users',
      {
        q: debouncedQuery,
        role: roleFilter === 'ALL' ? '' : roleFilter,
        is_active: isActiveParam,
        limit: USERS_PAGE_SIZE,
        offset: page * USERS_PAGE_SIZE,
      },
    ],
    queryFn: () =>
      listAdminUsers({
        q: debouncedQuery || undefined,
        role: roleFilter === 'ALL' ? undefined : roleFilter,
        is_active: isActiveParam,
        limit: USERS_PAGE_SIZE,
        offset: page * USERS_PAGE_SIZE,
      }),
    enabled: sectionTab === 'users',
  });

  const invitesQuery = useQuery({
    queryKey: ['admin', 'invites'],
    queryFn: api.listInvites,
    enabled: sectionTab === 'invites',
  });

  const plansQuery = useQuery({
    queryKey: ['admin', 'plans'],
    queryFn: commercialApi.adminListPlans,
    enabled: billingEnabled,
  });

  const ledgerQuery = useQuery({
    queryKey: ['admin', 'user-ledger', ledgerTarget?.id, ledgerPage],
    queryFn: () =>
      commercialApi.adminGetUserLedger(
        ledgerTarget!.id,
        LEDGER_PAGE_SIZE,
        ledgerPage * LEDGER_PAGE_SIZE,
      ),
    enabled: billingEnabled && !!ledgerTarget,
  });

  const userSessionsQuery = useQuery({
    queryKey: ['admin', 'user-sessions', inspectTarget?.id],
    queryFn: () => listAdminUserSessions(inspectTarget!.id),
    enabled: !!inspectTarget && inspectTab === 'sessions',
  });

  const userTokensQuery = useQuery({
    queryKey: ['admin', 'user-mcp-tokens', inspectTarget?.id],
    queryFn: () => listAdminUserMcpTokens(inspectTarget!.id),
    enabled: !!inspectTarget && inspectTab === 'tokens',
  });

  const userMailAccountsQuery = useQuery({
    queryKey: ['admin', 'user-mail-accounts', inspectTarget?.id],
    queryFn: () => listAdminUserMailAccounts(inspectTarget!.id),
    enabled: !!inspectTarget && inspectTab === 'mailboxes',
  });

  const createUserMut = useMutation({
    mutationFn: async () => {
      const email = createEmail.trim();
      if (!email || !email.includes('@')) {
        throw new Error(t('common:errors.BAD_REQUEST'));
      }
      if (createPassword.length < 8) {
        throw new Error(t('admin:users.passwordTooShort'));
      }
      return runWithStepUp(() =>
        createAdminUser({
          email,
          display_name: createDisplayName.trim(),
          password: createPassword,
          role: createRole,
          email_verified: createEmailVerified,
        }),
      );
    },
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:users.createUserSuccess', { email: res.user.email }));
      setCreateOpen(false);
      setCreateEmail('');
      setCreateDisplayName('');
      setCreatePassword('');
      setCreateRole('member');
      setCreateEmailVerified(true);
      setCreateErr(null);
      void qc.invalidateQueries({ queryKey: ['admin', 'users'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'overview'] });
    },
    onError: (err: Error) => {
      setCreateErr(err.message);
      showErrorToast(err);
    },
  });

  const adjustMut = useMutation({
    mutationFn: async () => {
      if (!creditTarget) return;
      const delta = Number.parseInt(deltaCredits, 10);
      if (!Number.isFinite(delta) || delta === 0) {
        throw new Error(t('common:errors.BAD_REQUEST'));
      }
      return runWithStepUp(() =>
        commercialApi.adminAdjustUserCredits(creditTarget.id, {
          delta_credits: delta,
          pool: creditPool,
          reason: creditReason.trim() || 'admin_adjust',
          expires_days: creditPool === 'bonus' ? Number.parseInt(expiresDays, 10) || 0 : 0,
        }),
      );
    },
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:users.adjustSuccess'));
      setCreditTarget(null);
      setCreditReason('');
      void qc.invalidateQueries({ queryKey: ['admin', 'users'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'user-ledger'] });
      void qc.invalidateQueries({ queryKey: ['admin', 'overview'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const planMut = useMutation({
    mutationFn: async () => {
      if (!planTarget) return;
      return runWithStepUp(() =>
        commercialApi.adminSetUserPlan(planTarget.id, {
          plan_id: targetPlanId,
          duration_days: Number.parseInt(planDays, 10) || 0,
        }),
      );
    },
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:users.planSuccess'));
      setPlanTarget(null);
      void qc.invalidateQueries({ queryKey: ['admin', 'users'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const createInviteMut = useMutation({
    mutationFn: () => {
      const max = Math.max(1, Number.parseInt(inviteMaxUses, 10) || 1);
      const hours = Math.max(0, Number.parseInt(inviteExpiresHours, 10) || 0);
      return runWithStepUp(() => api.createInvite(max, hours));
    },
    onSuccess: (res) => {
      if (!res) return;
      setCreatedInviteCode(res.code);
      toast.success(t('admin:users.invites.createdToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'invites'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const revokeInviteMut = useMutation({
    mutationFn: (id: string) => runWithStepUp(() => api.revokeInvite(id)),
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:users.invites.revokedToast'));
      void qc.invalidateQueries({ queryKey: ['admin', 'invites'] });
    },
    onError: (err: Error) => showErrorToast(err),
  });

  function openCreateModal() {
    setCreateEmail('');
    setCreateDisplayName('');
    setCreatePassword('');
    setCreateRole('member');
    setCreateEmailVerified(true);
    setCreateErr(null);
    setCreateOpen(true);
  }

  async function executeVerifyEmail(u: AdminUserSummary) {
    setBusyUserId(u.id);
    try {
      const res = await runWithStepUp(() => verifyAdminUserEmail(u.id, true));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'users'] });
      toast.success(t('admin:users.emailVerifiedToast', { email: u.email }));
    } catch (err) {
      showErrorToast(err);
    } finally {
      setBusyUserId(null);
    }
  }

  async function executeSetUserStatus(u: AdminUserSummary, nextActive: boolean) {
    setBusyUserId(u.id);
    try {
      const res = await runWithStepUp(() => setAdminUserStatus(u.id, nextActive));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'users'] });
      toast.success(
        nextActive
          ? t('admin:users.statusEnabled', { email: u.email })
          : t('admin:users.statusDisabled', { email: u.email }),
      );
    } catch (err) {
      showErrorToast(err);
    } finally {
      setBusyUserId(null);
    }
  }

  async function executeDeleteUser(u: AdminUserSummary) {
    if (currentUser?.id === u.id) return;
    setBusyUserId(u.id);
    try {
      const res = await runWithStepUp(() => deleteAdminUser(u.id));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'users'] });
      await qc.invalidateQueries({ queryKey: ['admin', 'overview'] });
      toast.success(t('admin:users.deleteUserSuccess', { email: u.email }));
    } catch (err) {
      showErrorToast(err);
    } finally {
      setBusyUserId(null);
    }
  }

  async function executeToggleRole(u: AdminUserSummary) {
    if (currentUser?.id === u.id) return;
    const nextRole = u.role === 'admin' ? 'member' : 'admin';
    setBusyUserId(u.id);
    try {
      const res = await runWithStepUp(() => setAdminUserRole(u.id, nextRole));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'users'] });
      toast.success(
        nextRole === 'admin'
          ? t('admin:users.rolePromotedToast', { email: u.email })
          : t('admin:users.roleDemotedToast', { email: u.email }),
      );
    } catch (err) {
      showErrorToast(err);
    } finally {
      setBusyUserId(null);
    }
  }

  async function executeDisableUserTOTP(u: AdminUserSummary) {
    setBusyUserId(u.id);
    try {
      const res = await runWithStepUp(() => disableAdminUserTOTP(u.id));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'users'] });
      toast.success(t('admin:users.totpDisabledToast', { email: u.email }));
    } catch (err) {
      showErrorToast(err);
    } finally {
      setBusyUserId(null);
    }
  }

  async function handleRevokeSessions(u: AdminUserSummary) {
    setBusyUserId(u.id);
    try {
      const res = await runWithStepUp(() => revokeAdminUserSessions(u.id));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'user-sessions', u.id] });
      toast.success(t('admin:users.sessionsRevoked', { email: u.email, count: res.revoked_count }));
    } catch (err) {
      showErrorToast(err);
    } finally {
      setBusyUserId(null);
    }
  }

  async function handleRevokeSingleSession(userId: string, hash: string) {
    setRevokingSessionHash(hash);
    try {
      const res = await runWithStepUp(() => revokeAdminUserSessionByHash(userId, hash));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'user-sessions', userId] });
      toast.success(t('admin:users.singleSessionRevokedToast'));
    } catch (err) {
      showErrorToast(err);
    } finally {
      setRevokingSessionHash(null);
    }
  }

  async function handleRevokeUserMcpToken(userId: string, tokenId: string) {
    setRevokingTokenId(tokenId);
    try {
      const res = await runWithStepUp(() => revokeAdminUserMcpToken(userId, tokenId));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'user-mcp-tokens', userId] });
      toast.success(t('admin:users.mcpTokenRevokedToast'));
    } catch (err) {
      showErrorToast(err);
    } finally {
      setRevokingTokenId(null);
    }
  }

  async function handleSyncMailAccount(userId: string, acc: MailAccount) {
    setSyncingAccountId(acc.id);
    try {
      const res = await runWithStepUp(() => syncAdminUserMailAccount(userId, acc.id));
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['admin', 'user-mail-accounts', userId] });
      toast.success(t('admin:users.mailSyncTriggeredToast', { email: acc.email }));
    } catch (err) {
      showErrorToast(err);
    } finally {
      setSyncingAccountId(null);
    }
  }

  async function handleConfirmResetPassword() {
    if (!resetTarget) return;
    setResetErr(null);
    if (resetPwd.length < 8) {
      setResetErr(t('admin:users.passwordTooShort'));
      return;
    }
    if (resetPwd !== resetPwdConfirm) {
      setResetErr(t('admin:users.passwordMismatch'));
      return;
    }
    setResetting(true);
    try {
      const res = await runWithStepUp(() => resetAdminUserPassword(resetTarget.id, resetPwd));
      if (!res) return;
      toast.success(t('admin:users.passwordResetSuccess', { email: resetTarget.email }));
      setResetTarget(null);
    } catch (err) {
      showErrorToast(err);
    } finally {
      setResetting(false);
    }
  }

  function handleUserMenuAction(u: AdminUserSummary, key: string) {
    const isSelf = currentUser?.id === u.id;
    switch (key) {
      case 'verify-email':
        void executeVerifyEmail(u);
        break;
      case 'inspect-mail':
        setInspectTarget(u);
        setInspectTab('mailboxes');
        break;
      case 'adjust-credits':
        setCreditTarget(u);
        setDeltaCredits('1000');
        setCreditPool('bonus');
        setCreditReason('');
        break;
      case 'change-plan':
        setPlanTarget(u);
        setTargetPlanId(u.plan_id || plansQuery.data?.plans?.[0]?.id || 'pro');
        setPlanDays('30');
        break;
      case 'view-ledger':
        setLedgerPage(0);
        setLedgerTarget(u);
        break;
      case 'toggle-role':
        if (!isSelf) setRoleTarget(u);
        break;
      case 'disable-totp':
        if (!isSelf) setTotpRescueTarget(u);
        break;
      case 'reset-password':
        if (!isSelf) {
          setResetTarget(u);
          setResetPwd('');
          setResetPwdConfirm('');
          setResetErr(null);
        }
        break;
      case 'toggle-status':
        if (!isSelf) {
          if (u.is_active) setFreezeTarget(u);
          else void executeSetUserStatus(u, true);
        }
        break;
      case 'delete-user':
        if (!isSelf) setDeleteTarget(u);
        break;
      default:
        break;
    }
  }

  const users = usersQuery.data?.users ?? [];
  const totalUsers = usersQuery.data?.total ?? users.length;
  const totalPages = Math.max(1, Math.ceil(totalUsers / USERS_PAGE_SIZE));
  const ledgerEntries = ledgerQuery.data?.entries ?? [];

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold">{t('admin:users.title')}</h1>
          <p className="mt-0.5 text-xs text-muted">{t('admin:users.subtitle')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="primary" onPress={openCreateModal}>
            <Plus className="size-3.5" />
            {t('admin:users.createUserButton')}
          </Button>
          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              if (sectionTab === 'users') void usersQuery.refetch();
              else void invitesQuery.refetch();
            }}
          >
            <ArrowsRotateRight className="size-3.5" />
            {t('common:refresh')}
          </Button>
        </div>
      </div>

      <Tabs
        selectedKey={sectionTab}
        onSelectionChange={(k) => setSectionTab(String(k) as 'users' | 'invites')}
      >
        <Tabs.ListContainer>
          <Tabs.List aria-label={t('admin:users.title')}>
            <Tabs.Tab id="users" className="text-xs">
              <Persons className="mr-1.5 size-3.5" />
              {t('admin:users.tabUsers')}
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="invites" className="text-xs">
              <Key className="mr-1.5 size-3.5" />
              {t('admin:users.tabInvites')}
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        {/* Tab 1: Authoritative Users & Governance */}
        <Tabs.Panel id="users" className="space-y-4 pt-3">
          <Surface
            variant="secondary"
            className="grid grid-cols-1 gap-3 rounded-2xl border border-border p-3.5 text-xs sm:grid-cols-12"
          >
            <div className="sm:col-span-6">
              <TextField
                value={searchInput}
                onChange={setSearchInput}
                aria-label={t('common:search')}
              >
                <Label className="text-xs">{t('common:search')}</Label>
                <Input placeholder={t('admin:users.searchPlaceholder')} variant="primary" />
              </TextField>
            </div>

            <div className="sm:col-span-3">
              <Select
                fullWidth
                variant="primary"
                value={roleFilter}
                onChange={(k) => {
                  if (k != null && !Array.isArray(k)) {
                    setRoleFilter(String(k) as 'ALL' | 'admin' | 'member');
                    setPage(0);
                  }
                }}
              >
                <Label className="text-xs">{t('admin:users.filterRole')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="ALL" textValue={t('admin:users.roleAll')}>
                      <Label>{t('admin:users.roleAll')}</Label>
                    </ListBox.Item>
                    <ListBox.Item id="admin" textValue={t('admin:users.roleAdmin')}>
                      <Label>{t('admin:users.roleAdmin')}</Label>
                    </ListBox.Item>
                    <ListBox.Item id="member" textValue={t('admin:users.roleMember')}>
                      <Label>{t('admin:users.roleMember')}</Label>
                    </ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>
            </div>

            <div className="sm:col-span-3">
              <Select
                fullWidth
                variant="primary"
                value={statusFilter}
                onChange={(k) => {
                  if (k != null && !Array.isArray(k)) {
                    setStatusFilter(String(k) as 'ALL' | 'active' | 'disabled');
                    setPage(0);
                  }
                }}
              >
                <Label className="text-xs">{t('admin:users.filterStatus')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="ALL" textValue={t('admin:users.statusAll')}>
                      <Label>{t('admin:users.statusAll')}</Label>
                    </ListBox.Item>
                    <ListBox.Item id="active" textValue={t('common:active')}>
                      <Label>{t('common:active')}</Label>
                    </ListBox.Item>
                    <ListBox.Item id="disabled" textValue={t('common:disabled')}>
                      <Label>{t('common:disabled')}</Label>
                    </ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>
            </div>
          </Surface>

          {usersQuery.isLoading ? (
            <div className="flex items-center justify-center py-16">
              <Spinner />
            </div>
          ) : (
            <>
              <Surface
                variant="secondary"
                className="overflow-x-auto rounded-2xl border border-border"
              >
                <table className="w-full min-w-[860px] text-left text-xs">
                  <thead className="border-b border-border bg-default/40 text-muted">
                    <tr>
                      <th className="px-4 py-2.5 font-medium">{t('admin:users.colUser')}</th>
                      <th className="px-4 py-2.5 font-medium">{t('admin:users.colRole')}</th>
                      <th className="px-4 py-2.5 font-medium">{t('common:status')}</th>
                      <th className="px-4 py-2.5 font-medium">{t('admin:users.colPlanCredits')}</th>
                      <th className="px-4 py-2.5 font-medium">{t('admin:users.colMailStorage')}</th>
                      <th className="px-4 py-2.5 font-medium">{t('admin:users.colActivity')}</th>
                      <th className="px-4 py-2.5 text-right font-medium">{t('common:actions')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/60">
                    {users.length === 0 ? (
                      <tr>
                        <td colSpan={7} className="px-4 py-10 text-center text-muted">
                          {t('common:noData')}
                        </td>
                      </tr>
                    ) : (
                      users.map((u) => {
                        const isSelf = currentUser?.id === u.id;
                        const isBusy = busyUserId === u.id;
                        const isEmailVerified = Boolean(u.email_verified_at);
                        return (
                          <tr key={u.id} className="hover:bg-default/20">
                            <td className="px-4 py-3">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <span className="font-medium text-foreground">
                                  {u.display_name || u.email}
                                </span>
                                {isSelf && (
                                  <Chip size="sm" variant="soft">
                                    {t('admin:users.selfBadge')}
                                  </Chip>
                                )}
                              </div>
                              <div className="font-mono text-[11px] text-muted">{u.email}</div>
                              <div className="mt-1 flex flex-wrap items-center gap-1.5">
                                <Chip
                                  size="sm"
                                  variant="soft"
                                  color={isEmailVerified ? 'success' : 'warning'}
                                >
                                  {isEmailVerified
                                    ? t('admin:users.emailVerifiedBadge')
                                    : t('admin:users.emailUnverifiedBadge')}
                                </Chip>
                                {!isEmailVerified && (
                                  <Button
                                    size="sm"
                                    variant="ghost"
                                    className="h-6 px-2 text-[11px]"
                                    isDisabled={isBusy}
                                    onPress={() => void executeVerifyEmail(u)}
                                  >
                                    <CircleCheck className="size-3" />
                                    {t('admin:users.verifyEmailAction')}
                                  </Button>
                                )}
                              </div>
                            </td>

                            <td className="px-4 py-3">
                              <div className="flex flex-wrap items-center gap-1">
                                <Chip
                                  size="sm"
                                  variant="soft"
                                  color={u.role === 'admin' ? 'accent' : 'default'}
                                >
                                  {u.role === 'admin'
                                    ? t('admin:users.roleAdmin')
                                    : t('admin:users.roleMember')}
                                </Chip>
                                {u.totp_enabled && (
                                  <Chip size="sm" variant="soft" color="success">
                                    2FA
                                  </Chip>
                                )}
                              </div>
                            </td>

                            <td className="px-4 py-3">
                              <Chip
                                size="sm"
                                variant="soft"
                                color={u.is_active ? 'success' : 'danger'}
                              >
                                {u.is_active ? t('common:active') : t('common:disabled')}
                              </Chip>
                            </td>

                            <td className="px-4 py-3">
                              <div className="flex items-center gap-1.5">
                                <Chip size="sm" variant="soft">
                                  {u.plan_id || 'free'}
                                </Chip>
                              </div>
                              {billingEnabled && (
                                <div className="mt-1 font-mono text-[11px] tabular-nums text-muted">
                                  {formatLocaleNumber(u.total_credits ?? 0)}{' '}
                                  <span className="text-[10px]">
                                    ({formatLocaleNumber(u.paid_credits ?? 0)}+
                                    {formatLocaleNumber(u.bonus_credits ?? 0)})
                                  </span>
                                </div>
                              )}
                            </td>

                            <td className="px-4 py-3 tabular-nums">
                              <button
                                type="button"
                                className="cursor-pointer text-left font-medium text-accent hover:underline"
                                onClick={() => {
                                  setInspectTarget(u);
                                  setInspectTab('mailboxes');
                                }}
                              >
                                {t('admin:users.mailboxesCount', {
                                  count: u.mail_account_count ?? 0,
                                })}
                              </button>
                              <div className="font-mono text-[11px] text-muted">
                                {formatLocaleBytes(u.storage_used_bytes ?? 0)}
                              </div>
                            </td>

                            <td className="px-4 py-3 whitespace-nowrap text-[11px] text-muted">
                              <div>
                                {t('admin:users.lastActivePrefix')}:{' '}
                                <span className="text-foreground">
                                  {u.last_active_at ? formatLocaleDateTime(u.last_active_at) : '—'}
                                </span>
                              </div>
                              <div className="mt-0.5">
                                {t('admin:users.colCreated')}: {formatLocaleDateTime(u.created_at)}
                              </div>
                            </td>

                            <td className="px-4 py-3 text-right">
                              <div className="flex items-center justify-end gap-1.5 whitespace-nowrap">
                                <Button
                                  size="sm"
                                  variant="secondary"
                                  onPress={() => {
                                    setInspectTarget(u);
                                    setInspectTab('sessions');
                                  }}
                                >
                                  <Display className="size-3.5" />
                                  {t('admin:users.inspectDevicesTokens')}
                                </Button>

                                <Dropdown>
                                  <Button
                                    size="sm"
                                    variant="secondary"
                                    isDisabled={isBusy}
                                    aria-label={t('admin:users.moreActionsAria', { email: u.email })}
                                  >
                                    <Ellipsis className="size-4" />
                                  </Button>
                                  <Dropdown.Popover placement="bottom end">
                                    <Dropdown.Menu
                                      aria-label={t('admin:users.moreActionsAria', {
                                        email: u.email,
                                      })}
                                      onAction={(k) => handleUserMenuAction(u, String(k))}
                                    >
                                      <Dropdown.Item
                                        id="inspect-mail"
                                        textValue={t('admin:users.mailAccountsTab')}
                                      >
                                        <Label>{t('admin:users.mailAccountsTab')}</Label>
                                      </Dropdown.Item>

                                      {!isEmailVerified && (
                                        <Dropdown.Item
                                          id="verify-email"
                                          textValue={t('admin:users.verifyEmailAction')}
                                        >
                                          <Label>{t('admin:users.verifyEmailAction')}</Label>
                                        </Dropdown.Item>
                                      )}

                                      {billingEnabled && (
                                        <>
                                          <Dropdown.Item
                                            id="adjust-credits"
                                            textValue={t('admin:users.adjustCredits')}
                                          >
                                            <Label>{t('admin:users.adjustCredits')}</Label>
                                          </Dropdown.Item>
                                          <Dropdown.Item
                                            id="change-plan"
                                            textValue={t('admin:users.changePlan')}
                                          >
                                            <Label>{t('admin:users.changePlan')}</Label>
                                          </Dropdown.Item>
                                          <Dropdown.Item
                                            id="view-ledger"
                                            textValue={t('billing:ledger.title')}
                                          >
                                            <Label>{t('billing:ledger.title')}</Label>
                                          </Dropdown.Item>
                                        </>
                                      )}

                                      {!isSelf && (
                                        <>
                                          <Separator />
                                          <Dropdown.Item
                                            id="toggle-role"
                                            textValue={
                                              u.role === 'admin'
                                                ? t('admin:users.demoteAdmin')
                                                : t('admin:users.promoteAdmin')
                                            }
                                          >
                                            <Label>
                                              {u.role === 'admin'
                                                ? t('admin:users.demoteAdmin')
                                                : t('admin:users.promoteAdmin')}
                                            </Label>
                                          </Dropdown.Item>

                                          {u.totp_enabled && (
                                            <Dropdown.Item
                                              id="disable-totp"
                                              textValue={t('admin:users.disableTotp')}
                                            >
                                              <Label>{t('admin:users.disableTotp')}</Label>
                                            </Dropdown.Item>
                                          )}

                                          <Dropdown.Item
                                            id="reset-password"
                                            textValue={t('admin:users.resetPassword')}
                                          >
                                            <Label>{t('admin:users.resetPassword')}</Label>
                                          </Dropdown.Item>

                                          <Dropdown.Item
                                            id="toggle-status"
                                            variant={u.is_active ? 'danger' : 'default'}
                                            textValue={
                                              u.is_active
                                                ? t('admin:users.disable')
                                                : t('admin:users.enable')
                                            }
                                          >
                                            <Label>
                                              {u.is_active
                                                ? t('admin:users.disable')
                                                : t('admin:users.enable')}
                                            </Label>
                                          </Dropdown.Item>

                                          <Separator />
                                          <Dropdown.Item
                                            id="delete-user"
                                            variant="danger"
                                            textValue={t('admin:users.deleteUserAction')}
                                          >
                                            <Label>{t('admin:users.deleteUserAction')}</Label>
                                          </Dropdown.Item>
                                        </>
                                      )}
                                    </Dropdown.Menu>
                                  </Dropdown.Popover>
                                </Dropdown>
                              </div>
                            </td>
                          </tr>
                        );
                      })
                    )}
                  </tbody>
                </table>
              </Surface>

              <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
                <span>
                  {t('admin:users.paginationSummary', {
                    page: page + 1,
                    totalPages,
                    total: totalUsers,
                  })}
                </span>
                <div className="flex items-center gap-1.5">
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={page <= 0 || usersQuery.isFetching}
                    onPress={() => setPage((p) => Math.max(0, p - 1))}
                  >
                    <ChevronLeft className="size-3.5" />
                    {t('admin:users.prevPage')}
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={page + 1 >= totalPages || usersQuery.isFetching}
                    onPress={() => setPage((p) => p + 1)}
                  >
                    {t('admin:users.nextPage')}
                    <ChevronRight className="size-3.5" />
                  </Button>
                </div>
              </div>
            </>
          )}
        </Tabs.Panel>

        {/* Tab 2: Unified Invite Codes Management */}
        <Tabs.Panel id="invites" className="space-y-4 pt-3 text-xs">
          <Surface variant="secondary" className="space-y-4 rounded-2xl border border-border p-4">
            <div>
              <div className="text-sm font-semibold text-foreground">
                {t('admin:users.invites.createTitle')}
              </div>
              <p className="mt-0.5 text-muted">{t('admin:users.invites.createDesc')}</p>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <TextField value={inviteMaxUses} onChange={setInviteMaxUses}>
                <Label className="text-xs">{t('admin:users.invites.maxUsesLabel')}</Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>

              <TextField value={inviteExpiresHours} onChange={setInviteExpiresHours}>
                <Label className="text-xs">{t('admin:users.invites.expiresHoursLabel')}</Label>
                <Input variant="primary" inputMode="numeric" />
              </TextField>

              <div className="flex items-end">
                <Button
                  fullWidth
                  variant="primary"
                  isDisabled={createInviteMut.isPending}
                  onPress={() => createInviteMut.mutate()}
                >
                  <Plus className="size-3.5" />
                  {createInviteMut.isPending
                    ? t('common:saving')
                    : t('admin:users.invites.generateButton')}
                </Button>
              </div>
            </div>

            {createdInviteCode && (
              <Alert status="success">
                <Alert.Indicator />
                <Alert.Content className="flex w-full flex-wrap items-center justify-between gap-2">
                  <div>
                    <div className="text-xs font-medium">
                      {t('admin:users.invites.oneTimeNotice')}
                    </div>
                    <div className="mt-0.5 font-mono text-sm font-semibold">
                      {createdInviteCode}
                    </div>
                  </div>
                  <Button
                    size="sm"
                    variant="secondary"
                    onPress={() => {
                      void navigator.clipboard.writeText(createdInviteCode);
                      toast.success(t('common:copied'));
                    }}
                  >
                    <Copy className="size-3.5" />
                    {t('common:copy')}
                  </Button>
                </Alert.Content>
              </Alert>
            )}
          </Surface>

          <Surface variant="secondary" className="overflow-x-auto rounded-2xl border border-border">
            {invitesQuery.isLoading ? (
              <div className="flex justify-center py-12">
                <Spinner />
              </div>
            ) : (
              <table className="w-full min-w-[640px] text-left text-xs">
                <thead className="border-b border-border bg-default/40 text-muted">
                  <tr>
                    <th className="px-4 py-2.5">{t('admin:users.invites.colCodeHint')}</th>
                    <th className="px-4 py-2.5">{t('admin:users.invites.colUsage')}</th>
                    <th className="px-4 py-2.5">{t('admin:users.invites.colExpires')}</th>
                    <th className="px-4 py-2.5">{t('admin:users.colCreated')}</th>
                    <th className="px-4 py-2.5">{t('common:status')}</th>
                    <th className="px-4 py-2.5 text-right">{t('common:actions')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border/60">
                  {(invitesQuery.data?.invites ?? []).length === 0 ? (
                    <tr>
                      <td colSpan={6} className="px-4 py-8 text-center text-muted">
                        {t('admin:users.invites.empty')}
                      </td>
                    </tr>
                  ) : (
                    (invitesQuery.data?.invites ?? []).map((inv) => {
                      const isExpired =
                        !!inv.expires_at && new Date(inv.expires_at).getTime() < Date.now();
                      const isExhausted = inv.max_uses > 0 && inv.used_count >= inv.max_uses;
                      const isRevoked = !!inv.revoked_at;
                      return (
                        <tr key={inv.id}>
                          <td className="px-4 py-2.5 font-mono font-medium">{inv.code_hint}</td>
                          <td className="px-4 py-2.5 tabular-nums">
                            {inv.used_count} / {inv.max_uses}
                          </td>
                          <td className="px-4 py-2.5 text-muted">
                            {inv.expires_at
                              ? formatLocaleDateTime(inv.expires_at)
                              : t('admin:users.invites.neverExpires')}
                          </td>
                          <td className="px-4 py-2.5 text-muted">
                            {formatLocaleDateTime(inv.created_at)}
                          </td>
                          <td className="px-4 py-2.5">
                            <Chip
                              size="sm"
                              variant="soft"
                              color={
                                isRevoked
                                  ? 'danger'
                                  : isExpired || isExhausted
                                    ? 'warning'
                                    : 'success'
                              }
                            >
                              {isRevoked
                                ? t('admin:users.invites.statusRevoked')
                                : isExpired
                                  ? t('admin:users.invites.statusExpired')
                                  : isExhausted
                                    ? t('admin:users.invites.statusExhausted')
                                    : t('common:active')}
                            </Chip>
                          </td>
                          <td className="px-4 py-2.5 text-right">
                            {!isRevoked && (
                              <Button
                                size="sm"
                                variant="danger-soft"
                                isDisabled={revokeInviteMut.isPending}
                                onPress={() => revokeInviteMut.mutate(inv.id)}
                              >
                                {t('admin:users.invites.revokeButton')}
                              </Button>
                            )}
                          </td>
                        </tr>
                      );
                    })
                  )}
                </tbody>
              </table>
            )}
          </Surface>
        </Tabs.Panel>
      </Tabs>

      {/* Create New User Modal */}
      <Modal.Backdrop
        isOpen={createOpen}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !createUserMut.isPending) setCreateOpen(false);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog
            aria-label={t('admin:users.createUserModalTitle')}
            className="space-y-4 p-5 text-xs"
          >
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-sm font-semibold">{t('admin:users.createUserModalTitle')}</h3>
              <CloseButton
                onPress={() => {
                  if (!createUserMut.isPending) setCreateOpen(false);
                }}
              />
            </div>

            {createErr && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs">{createErr}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            <div className="space-y-3">
              <TextField type="email" value={createEmail} onChange={setCreateEmail}>
                <Label className="text-xs">{t('admin:users.createEmailLabel')}</Label>
                <Input
                  className="font-mono"
                  placeholder="user@example.com"
                  variant="primary"
                />
              </TextField>

              <TextField value={createDisplayName} onChange={setCreateDisplayName}>
                <Label className="text-xs">{t('admin:users.createDisplayNameLabel')}</Label>
                <Input variant="primary" />
              </TextField>

              <TextField type="password" value={createPassword} onChange={setCreatePassword}>
                <Label className="text-xs">{t('admin:users.createPasswordLabel')}</Label>
                <Input autoComplete="new-password" variant="primary" />
              </TextField>

              <Select
                fullWidth
                variant="primary"
                value={createRole}
                onChange={(k) => {
                  if (k != null && !Array.isArray(k)) {
                    setCreateRole(String(k) as 'member' | 'admin');
                  }
                }}
              >
                <Label className="text-xs">{t('admin:users.createRoleLabel')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="member" textValue={t('admin:users.roleMember')}>
                      <Label>{t('admin:users.roleMember')}</Label>
                    </ListBox.Item>
                    <ListBox.Item id="admin" textValue={t('admin:users.roleAdmin')}>
                      <Label>{t('admin:users.roleAdmin')}</Label>
                    </ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>

              <Switch isSelected={createEmailVerified} onChange={setCreateEmailVerified}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <span className="text-xs">{t('admin:users.createMarkVerifiedLabel')}</span>
                </Switch.Content>
              </Switch>
            </div>

            <div className="flex justify-end gap-2 pt-1">
              <Button
                variant="secondary"
                isDisabled={createUserMut.isPending}
                onPress={() => setCreateOpen(false)}
              >
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                isPending={createUserMut.isPending}
                isDisabled={!createEmail.trim() || createPassword.length < 8}
                onPress={() => createUserMut.mutate()}
              >
                {createUserMut.isPending ? t('common:saving') : t('common:create')}
              </Button>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* 5-Way Containment Freeze Confirmation AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={!!freezeTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setFreezeTarget(null);
        }}
      >
        <AlertDialog.Container size="md">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('admin:users.freezeConfirmTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-2.5 text-xs">
              <p className="text-foreground">
                {t('admin:users.freezeConfirmDesc', { email: freezeTarget?.email ?? '' })}
              </p>
              <div className="rounded-xl border border-danger/30 bg-danger/10 p-3 text-xs">
                <div className="font-semibold text-danger">
                  {t('admin:users.freezeContainmentTitle')}
                </div>
                <ul className="mt-1.5 list-disc space-y-1 pl-4 text-muted">
                  <li>{t('admin:users.freezeStep1')}</li>
                  <li>{t('admin:users.freezeStep2')}</li>
                  <li>{t('admin:users.freezeStep3')}</li>
                  <li>{t('admin:users.freezeStep4')}</li>
                  <li>{t('admin:users.freezeStep5')}</li>
                </ul>
              </div>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                onPress={() => {
                  if (!freezeTarget) return;
                  const target = freezeTarget;
                  setFreezeTarget(null);
                  void executeSetUserStatus(target, false);
                }}
              >
                {t('admin:users.confirmDisable')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* Permanent User Deletion AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={!!deleteTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
      >
        <AlertDialog.Container size="md">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('admin:users.deleteConfirmTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-2 text-xs">
              <p className="text-foreground">
                {t('admin:users.deleteConfirmDesc', { email: deleteTarget?.email ?? '' })}
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                onPress={() => {
                  if (!deleteTarget || currentUser?.id === deleteTarget.id) return;
                  const target = deleteTarget;
                  setDeleteTarget(null);
                  void executeDeleteUser(target);
                }}
              >
                {t('admin:users.confirmDeleteUser')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* Role Promotion / Demotion Confirmation AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={!!roleTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setRoleTarget(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>
                {roleTarget?.role === 'admin'
                  ? t('admin:users.demoteConfirmTitle')
                  : t('admin:users.promoteConfirmTitle')}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-2 text-xs">
              <p className="text-muted">
                {roleTarget?.role === 'admin'
                  ? t('admin:users.demoteConfirmDesc', { email: roleTarget?.email ?? '' })
                  : t('admin:users.promoteConfirmDesc', { email: roleTarget?.email ?? '' })}
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                onPress={() => {
                  if (!roleTarget) return;
                  const target = roleTarget;
                  setRoleTarget(null);
                  void executeToggleRole(target);
                }}
              >
                {t('common:confirm')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* Emergency Disable TOTP 2FA Rescue AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={!!totpRescueTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setTotpRescueTarget(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>{t('admin:users.totpRescueTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-2 text-xs">
              <p className="text-muted">
                {t('admin:users.totpRescueDesc', { email: totpRescueTarget?.email ?? '' })}
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                onPress={() => {
                  if (!totpRescueTarget) return;
                  const target = totpRescueTarget;
                  setTotpRescueTarget(null);
                  void executeDisableUserTOTP(target);
                }}
              >
                {t('admin:users.disableTotp')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* User Online Sessions, MCP Tokens & Mail Accounts Sync Diagnostics Modal */}
      <Modal.Backdrop
        isOpen={!!inspectTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setInspectTarget(null);
        }}
      >
        <Modal.Container size="lg">
          <Modal.Dialog
            aria-label={t('admin:users.inspectModalTitle')}
            className="space-y-4 p-5 text-xs"
          >
            <div className="flex items-center justify-between gap-2">
              <div>
                <h3 className="text-sm font-semibold">
                  {t('admin:users.inspectModalTitle')} — {inspectTarget?.email}
                </h3>
                <p className="mt-0.5 text-[11px] text-muted">
                  {t('admin:users.inspectModalSubtitle')}
                </p>
              </div>
              <CloseButton onPress={() => setInspectTarget(null)} />
            </div>

            <Tabs
              selectedKey={inspectTab}
              onSelectionChange={(k) => setInspectTab(String(k) as InspectTab)}
            >
              <Tabs.ListContainer>
                <Tabs.List aria-label={t('admin:users.inspectModalTitle')}>
                  <Tabs.Tab id="sessions" className="text-xs">
                    {t('admin:users.sessionsTab')}
                    <Tabs.Indicator />
                  </Tabs.Tab>
                  <Tabs.Tab id="tokens" className="text-xs">
                    {t('admin:users.mcpTokensTab')}
                    <Tabs.Indicator />
                  </Tabs.Tab>
                  <Tabs.Tab id="mailboxes" className="text-xs">
                    {t('admin:users.mailAccountsTab')}
                    <Tabs.Indicator />
                  </Tabs.Tab>
                </Tabs.List>
              </Tabs.ListContainer>

              <Tabs.Panel id="sessions" className="space-y-3 pt-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-muted">
                    {t('admin:users.sessionsCount', {
                      count: userSessionsQuery.data?.sessions?.length ?? 0,
                    })}
                  </span>
                  {inspectTarget && currentUser?.id !== inspectTarget.id && (
                    <Button
                      size="sm"
                      variant="danger-soft"
                      isDisabled={busyUserId === inspectTarget.id}
                      onPress={() => void handleRevokeSessions(inspectTarget)}
                    >
                      {t('admin:users.revokeSessions')}
                    </Button>
                  )}
                </div>

                <div className="max-h-[52vh] overflow-auto rounded-xl border border-border">
                  {userSessionsQuery.isLoading ? (
                    <div className="flex justify-center py-10">
                      <Spinner size="sm" />
                    </div>
                  ) : (userSessionsQuery.data?.sessions ?? []).length === 0 ? (
                    <div className="py-8 text-center text-muted">{t('common:noData')}</div>
                  ) : (
                    <table className="w-full text-left text-xs">
                      <thead className="border-b border-border bg-default/40 text-muted">
                        <tr>
                          <th className="px-3 py-2">{t('admin:users.colDevice')}</th>
                          <th className="px-3 py-2">{t('admin:users.colIpMethod')}</th>
                          <th className="px-3 py-2">{t('admin:users.colLastActive')}</th>
                          <th className="px-3 py-2">{t('common:status')}</th>
                          <th className="px-3 py-2 text-right">{t('common:actions')}</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border/50">
                        {(userSessionsQuery.data?.sessions ?? []).map((s: AdminUserSession) => {
                          const isOwnCurrentSession =
                            currentUser?.id === inspectTarget?.id && Boolean(s.is_current);
                          return (
                            <tr key={s.session_id_hash}>
                              <td className="max-w-[220px] px-3 py-2">
                                <div className="flex flex-wrap items-center gap-1 font-medium text-foreground">
                                  <span>{summarizeUserAgent(s.user_agent)}</span>
                                  {s.is_current && (
                                    <Chip size="sm" variant="soft" color="accent">
                                      {t('admin:users.currentSessionBadge')}
                                    </Chip>
                                  )}
                                </div>
                                <div
                                  className="truncate font-mono text-[10px] text-muted"
                                  title={s.user_agent}
                                >
                                  {s.user_agent || '—'}
                                </div>
                              </td>
                              <td className="px-3 py-2 font-mono text-[11px]">
                                <div>{s.last_used_ip || s.ip_address || '—'}</div>
                                <div className="text-[10px] text-muted">
                                  {s.login_method || 'password'}
                                </div>
                              </td>
                              <td className="px-3 py-2 whitespace-nowrap text-[11px] text-muted">
                                <div>{formatLocaleDateTime(s.last_active_at)}</div>
                                <div className="text-[10px]">
                                  {t('admin:users.colCreated')}: {formatLocaleDateTime(s.created_at)}
                                </div>
                              </td>
                              <td className="px-3 py-2">
                                <Chip
                                  size="sm"
                                  variant="soft"
                                  color={s.revoked_at ? 'default' : 'success'}
                                >
                                  {s.revoked_at
                                    ? t('admin:users.sessionRevoked')
                                    : t('common:active')}
                                </Chip>
                              </td>
                              <td className="px-3 py-2 text-right">
                                {!s.revoked_at && inspectTarget && !isOwnCurrentSession ? (
                                  <Button
                                    size="sm"
                                    variant="danger-soft"
                                    isPending={revokingSessionHash === s.session_id_hash}
                                    isDisabled={revokingSessionHash !== null}
                                    onPress={() =>
                                      void handleRevokeSingleSession(
                                        inspectTarget.id,
                                        s.session_id_hash,
                                      )
                                    }
                                  >
                                    {t('admin:users.kickSessionButton')}
                                  </Button>
                                ) : (
                                  <span className="text-muted">—</span>
                                )}
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  )}
                </div>
              </Tabs.Panel>

              <Tabs.Panel id="tokens" className="space-y-3 pt-3">
                <div className="max-h-[52vh] overflow-auto rounded-xl border border-border">
                  {userTokensQuery.isLoading ? (
                    <div className="flex justify-center py-10">
                      <Spinner size="sm" />
                    </div>
                  ) : (userTokensQuery.data?.tokens ?? []).length === 0 ? (
                    <div className="py-8 text-center text-muted">{t('common:noData')}</div>
                  ) : (
                    <table className="w-full text-left text-xs">
                      <thead className="border-b border-border bg-default/40 text-muted">
                        <tr>
                          <th className="px-3 py-2">{t('admin:users.colTokenName')}</th>
                          <th className="px-3 py-2">{t('admin:users.colTokenScope')}</th>
                          <th className="px-3 py-2">{t('admin:users.colTokenForensics')}</th>
                          <th className="px-3 py-2">{t('common:status')}</th>
                          <th className="px-3 py-2 text-right">{t('common:actions')}</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border/50">
                        {(userTokensQuery.data?.tokens ?? []).map((tok: AdminUserAPIToken) => (
                          <tr key={tok.id}>
                            <td className="px-3 py-2">
                              <div className="font-medium text-foreground">{tok.name}</div>
                              <div className="font-mono text-[10px] text-muted">
                                {tok.token_prefix}…
                              </div>
                            </td>
                            <td className="px-3 py-2">
                              <Chip size="sm" variant="soft">
                                {tok.scope}
                              </Chip>
                            </td>
                            <td className="px-3 py-2 font-mono text-[11px] text-muted">
                              <div>{tok.last_used_ip || tok.created_ip || '—'}</div>
                              <div className="text-[10px]">
                                {tok.last_used_at ? formatLocaleDateTime(tok.last_used_at) : '—'}
                              </div>
                            </td>
                            <td className="px-3 py-2">
                              <Chip
                                size="sm"
                                variant="soft"
                                color={tok.revoked_at ? 'danger' : 'success'}
                              >
                                {tok.revoked_at
                                  ? t('admin:users.tokenRevoked')
                                  : t('common:active')}
                              </Chip>
                            </td>
                            <td className="px-3 py-2 text-right">
                              {!tok.revoked_at && inspectTarget && (
                                <Button
                                  size="sm"
                                  variant="danger-soft"
                                  isDisabled={revokingTokenId === tok.id}
                                  onPress={() =>
                                    void handleRevokeUserMcpToken(inspectTarget.id, tok.id)
                                  }
                                >
                                  {t('admin:users.revokeTokenButton')}
                                </Button>
                              )}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  )}
                </div>
              </Tabs.Panel>

              <Tabs.Panel id="mailboxes" className="space-y-3 pt-3">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted">
                    {t('admin:users.mailboxesCount', {
                      count: userMailAccountsQuery.data?.accounts?.length ?? 0,
                    })}
                  </span>
                  <Button
                    size="sm"
                    variant="secondary"
                    isPending={userMailAccountsQuery.isFetching}
                    onPress={() => void userMailAccountsQuery.refetch()}
                  >
                    <ArrowsRotateRight className="size-3.5" />
                    {t('common:refresh')}
                  </Button>
                </div>

                <div className="max-h-[52vh] space-y-2 overflow-auto">
                  {userMailAccountsQuery.isLoading ? (
                    <div className="flex justify-center py-10">
                      <Spinner size="sm" />
                    </div>
                  ) : (userMailAccountsQuery.data?.accounts ?? []).length === 0 ? (
                    <div className="rounded-xl border border-border py-8 text-center text-muted">
                      {t('admin:users.emptyMailAccounts')}
                    </div>
                  ) : (
                    (userMailAccountsQuery.data?.accounts ?? []).map((acc: MailAccount) => {
                      const statusColor =
                        acc.sync_status === 'error' || acc.sync_status === 'auth_required'
                          ? 'danger'
                          : acc.sync_status === 'syncing'
                            ? 'accent'
                            : acc.sync_status === 'paused'
                              ? 'warning'
                              : 'success';
                      return (
                        <div
                          key={acc.id}
                          className="space-y-2 rounded-xl border border-border bg-surface p-3"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div>
                              <div className="flex flex-wrap items-center gap-1.5">
                                <span className="font-mono font-semibold text-foreground">
                                  {acc.email}
                                </span>
                                <Chip size="sm" variant="soft" color={statusColor}>
                                  {acc.sync_status}
                                </Chip>
                                <Chip size="sm" variant="soft">
                                  {acc.provider_preset || acc.imap_host}
                                </Chip>
                              </div>
                              <div className="mt-0.5 font-mono text-[10px] text-muted">
                                {t('admin:users.lastSyncPrefix')}:{' '}
                                {acc.last_sync_at ? formatLocaleDateTime(acc.last_sync_at) : '—'}
                              </div>
                            </div>

                            {inspectTarget && (
                              <Button
                                size="sm"
                                variant="secondary"
                                isPending={syncingAccountId === acc.id}
                                isDisabled={syncingAccountId !== null}
                                onPress={() =>
                                  void handleSyncMailAccount(inspectTarget.id, acc)
                                }
                              >
                                <ArrowsRotateRight className="size-3.5" />
                                {t('admin:users.triggerMailSync')}
                              </Button>
                            )}
                          </div>

                          {acc.last_error && (
                            <div className="rounded-lg border border-danger/30 bg-danger/10 px-2.5 py-1.5 font-mono text-[11px] break-all text-danger">
                              {acc.last_error}
                            </div>
                          )}
                        </div>
                      );
                    })
                  )}
                </div>
              </Tabs.Panel>
            </Tabs>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Adjust Credits Modal */}
      <Modal.Backdrop
        isOpen={!!creditTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setCreditTarget(null);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog aria-label={t('admin:users.adjustCredits')} className="space-y-4 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-semibold">
                {t('admin:users.adjustCredits')} — {creditTarget?.email}
              </h3>
              <CloseButton onPress={() => setCreditTarget(null)} />
            </div>

            <div className="space-y-3 text-xs">
              <TextField value={deltaCredits} onChange={setDeltaCredits}>
                <Label className="text-xs">{t('admin:users.deltaLabel')}</Label>
                <Input variant="primary" />
              </TextField>

              <div className="space-y-1.5">
                <div className="font-medium">{t('admin:users.poolLabel')}</div>
                <div className="flex gap-2">
                  <Button
                    size="sm"
                    variant={creditPool === 'bonus' ? 'primary' : 'secondary'}
                    onPress={() => setCreditPool('bonus')}
                  >
                    {t('billing:ledger.poolBonus')}
                  </Button>
                  <Button
                    size="sm"
                    variant={creditPool === 'paid' ? 'primary' : 'secondary'}
                    onPress={() => setCreditPool('paid')}
                  >
                    {t('billing:ledger.poolPaid')}
                  </Button>
                </div>
              </div>

              {creditPool === 'bonus' && (
                <TextField value={expiresDays} onChange={setExpiresDays}>
                  <Label className="text-xs">{t('admin:users.daysLabel')}</Label>
                  <Input variant="primary" />
                </TextField>
              )}

              <TextField value={creditReason} onChange={setCreditReason}>
                <Label className="text-xs">{t('admin:users.reasonLabel')}</Label>
                <Input variant="primary" placeholder="support_compensation" />
              </TextField>
            </div>

            <div className="flex justify-end gap-2">
              <Button variant="secondary" onPress={() => setCreditTarget(null)}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                isDisabled={adjustMut.isPending}
                onPress={() => adjustMut.mutate()}
              >
                {adjustMut.isPending ? t('common:saving') : t('common:confirm')}
              </Button>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Change Plan Modal */}
      <Modal.Backdrop
        isOpen={!!planTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setPlanTarget(null);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog aria-label={t('admin:users.changePlan')} className="space-y-4 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-semibold">
                {t('admin:users.changePlan')} — {planTarget?.email}
              </h3>
              <CloseButton onPress={() => setPlanTarget(null)} />
            </div>

            <div className="space-y-3 text-xs">
              <Select
                fullWidth
                variant="primary"
                value={targetPlanId}
                onChange={(k) => {
                  if (k != null && !Array.isArray(k)) {
                    setTargetPlanId(String(k));
                  }
                }}
              >
                <Label className="text-xs">{t('admin:users.planLabel')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {(plansQuery.data?.plans ?? []).map((p) => {
                      const label = `${p.name} (${p.id})`;
                      return (
                        <ListBox.Item key={p.id} id={p.id} textValue={label}>
                          <Label>{label}</Label>
                        </ListBox.Item>
                      );
                    })}
                  </ListBox>
                </Select.Popover>
              </Select>

              <TextField value={planDays} onChange={setPlanDays}>
                <Label className="text-xs">{t('admin:users.daysLabel')}</Label>
                <Input variant="primary" />
              </TextField>
            </div>

            <div className="flex justify-end gap-2">
              <Button variant="secondary" onPress={() => setPlanTarget(null)}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                isDisabled={planMut.isPending}
                onPress={() => planMut.mutate()}
              >
                {planMut.isPending ? t('common:saving') : t('common:confirm')}
              </Button>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* User Credit Ledger Modal with Offset Pagination */}
      <Modal.Backdrop
        isOpen={!!ledgerTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setLedgerTarget(null);
        }}
      >
        <Modal.Container size="lg">
          <Modal.Dialog aria-label={t('billing:ledger.title')} className="space-y-4 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-semibold">
                {t('billing:ledger.title')} — {ledgerTarget?.email}
              </h3>
              <CloseButton onPress={() => setLedgerTarget(null)} />
            </div>

            <div className="max-h-[55vh] overflow-auto">
              {ledgerQuery.isLoading ? (
                <div className="flex justify-center py-8">
                  <Spinner />
                </div>
              ) : ledgerEntries.length === 0 ? (
                <div className="py-8 text-center text-xs text-muted">{t('common:noData')}</div>
              ) : (
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-border text-muted">
                    <tr>
                      <th className="px-3 py-2">{t('billing:ledger.time')}</th>
                      <th className="px-3 py-2">{t('billing:ledger.reason')}</th>
                      <th className="px-3 py-2">{t('billing:ledger.pool')}</th>
                      <th className="px-3 py-2 text-right">{t('billing:ledger.delta')}</th>
                      <th className="px-3 py-2 text-right">{t('billing:ledger.balanceAfter')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/50">
                    {ledgerEntries.map((e: CreditLedgerEntry) => (
                      <tr key={e.id}>
                        <td className="px-3 py-2 text-muted">{formatLocaleDateTime(e.created_at)}</td>
                        <td className="px-3 py-2">{e.reason}</td>
                        <td className="px-3 py-2">{e.pool}</td>
                        <td
                          className={`px-3 py-2 text-right font-semibold tabular-nums ${
                            e.delta_credits >= 0 ? 'text-success' : 'text-danger'
                          }`}
                        >
                          {e.delta_credits >= 0 ? '+' : ''}
                          {formatLocaleNumber(e.delta_credits)}
                        </td>
                        <td className="px-3 py-2 text-right tabular-nums">
                          {formatLocaleNumber(e.balance_after)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3 text-xs text-muted">
              <span>{t('admin:users.ledgerPageIndicator', { page: ledgerPage + 1 })}</span>
              <div className="flex items-center gap-1.5">
                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={ledgerPage <= 0 || ledgerQuery.isFetching}
                  onPress={() => setLedgerPage((p) => Math.max(0, p - 1))}
                >
                  <ChevronLeft className="size-3.5" />
                  {t('admin:users.prevPage')}
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={ledgerEntries.length < LEDGER_PAGE_SIZE || ledgerQuery.isFetching}
                  onPress={() => setLedgerPage((p) => p + 1)}
                >
                  {t('admin:users.nextPage')}
                  <ChevronRight className="size-3.5" />
                </Button>
              </div>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Reset Password Modal */}
      <Modal.Backdrop
        isOpen={!!resetTarget}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setResetTarget(null);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog aria-label={t('admin:users.resetPasswordTitle')} className="space-y-4 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-semibold">
                {t('admin:users.resetPasswordTitle')} — {resetTarget?.email}
              </h3>
              <CloseButton onPress={() => setResetTarget(null)} />
            </div>

            <div className="space-y-3 text-xs">
              {resetErr && (
                <p className="rounded-lg border border-danger/40 bg-danger/10 px-3 py-2 text-xs text-danger">
                  {resetErr}
                </p>
              )}
              <TextField type="password" value={resetPwd} onChange={setResetPwd}>
                <Label className="text-xs">{t('admin:users.newPasswordLabel')}</Label>
                <Input variant="primary" />
              </TextField>
              <TextField type="password" value={resetPwdConfirm} onChange={setResetPwdConfirm}>
                <Label className="text-xs">{t('admin:users.confirmPasswordLabel')}</Label>
                <Input variant="primary" />
              </TextField>
            </div>

            <div className="flex justify-end gap-2">
              <Button variant="secondary" onPress={() => setResetTarget(null)}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                isDisabled={resetting}
                onPress={() => void handleConfirmResetPassword()}
              >
                {resetting ? t('common:saving') : t('common:confirm')}
              </Button>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}
