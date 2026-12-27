import { type ChangeEvent, useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import { isPlainEnterSubmit } from '@/lib/ime';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowRotateLeft,
  ArrowsRotateRight,
  ArrowUpFromLine,
  At,
  Bell,
  Copy,
  Ellipsis,
  Envelope,
  FloppyDisk,
  Key,
  Pause,
  Pencil,
  Play,
  Plus,
  Shield,
  Sliders,
  TrashBin,
  Xmark,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Checkbox,
  Chip,
  Dropdown,
  Input,
  Label as HeroLabel,
  ListBox,
  Select,
  Separator,
  Slider,
  Spinner,
  Surface,
  Switch,
  TextArea,
  TextField,
  toast,
  Tooltip,
} from '@heroui/react';
import {
  backfillAccountWithRole,
  createPrivacyAlias,
  getAliasProvider,
  listPrivacyAliases,
  saveAliasProvider,
  togglePrivacyAlias,
  updateAccountProfile,
  type AliasProviderKind,
  type BackfillFolderRole,
  type MailAccountExtended,
} from '@/lib/api/adminExtras';
import { api, ApiError, apiRequest } from '@/lib/api/client';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { AccountImportResult, MailAccount, PushPreferences, User } from '@/lib/api/types';
import {
  mailserverApi,
  pollMailServerOperation,
  type ClientPasswordResponse,
} from '@/shared/api/mailserver';
import { formatLocaleBytes, formatLocaleDateTime, getActiveLocale } from '@/shared/i18n';
import { ManagedClientPasswordModal } from './ManagedMailboxModals';
import { InlineStepUpModal } from './SecuritySettingsPanel';
import { DualImpactChecklist } from '@/features/account/components/QuotaMeter';

type PushPreferencesWithTimezone = PushPreferences & { timezone?: string; locale?: string };

function detectBrowserTimezone(): string {
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (tz && tz.trim()) return tz.trim();
  } catch {
    // ignore environments without Intl timezone support
  }
  return 'Asia/Shanghai';
}

interface AccountsSettingsPanelProps {
  user?: User;
  accounts: MailAccount[];
  onError: (msg: string | null) => void;
  onAddAccount: () => void;
  onCloseModal: () => void;
  onChanged: () => void;
}

const BACKFILL_ROLE_IDS: BackfillFolderRole[] = ['inbox', 'sent', 'archive', 'spam', 'all'];
const HHMM_RE = /^([01]\d|2[0-3]):[0-5]\d$/;

export function AccountsSettingsPanel({
  user,
  accounts,
  onError,
  onAddAccount,
  onCloseModal,
  onChanged,
}: AccountsSettingsPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const navigate = useNavigate();

  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    staleTime: 60_000,
  });
  const isLocalMode =
    providersQuery.data?.deployment_mode === 'local' ||
    Boolean(getDesktopBridge()?.isLocalWorkspace);

  // Basic mailbox config edit
  const [editingAccId, setEditingAccId] = useState<string | null>(null);
  const [editAccName, setEditAccName] = useState('');
  const [editAccColor, setEditAccColor] = useState('#6366f1');
  const [editAccPwd, setEditAccPwd] = useState('');
  const [savingAcc, setSavingAcc] = useState(false);
  const [confirmDeleteAcc, setConfirmDeleteAcc] = useState<MailAccount | null>(null);
  const [deletingAcc, setDeletingAcc] = useState(false);
  const [issuedClientCred, setIssuedClientCred] = useState<ClientPasswordResponse | null>(null);
  const [rotatingPwdId, setRotatingPwdId] = useState<string | null>(null);
  const [stepUpOpen, setStepUpOpen] = useState(false);
  const pendingStepUpActionRef = useRef<(() => Promise<void>) | null>(null);

  // Multi-folder backfill
  const [backfillAccId, setBackfillAccId] = useState<string | null>(null);
  const [backfillRole, setBackfillRole] = useState<BackfillFolderRole>('inbox');
  const [backfillingId, setBackfillingId] = useState<string | null>(null);

  // Signature / Send-As aliases / Undo Send
  const [profileAccId, setProfileAccId] = useState<string | null>(null);
  const [sigHtml, setSigHtml] = useState('');
  const [sigText, setSigText] = useState('');
  const [sendAsAliases, setSendAsAliases] = useState<string[]>([]);
  const [newAliasInput, setNewAliasInput] = useState('');
  const [undoSeconds, setUndoSeconds] = useState(8);
  const [savingProfile, setSavingProfile] = useState(false);

  // EML / MBOX / ZIP Import
  const [importAccId, setImportAccId] = useState<string>('');
  const [importFile, setImportFile] = useState<File | null>(null);
  const [importing, setImporting] = useState(false);
  const [importResult, setImportResult] = useState<AccountImportResult | null>(null);
  const importFileRef = useRef<HTMLInputElement | null>(null);

  // Fine-grained Web Push Preferences
  const [pushEnabled, setPushEnabled] = useState(true);
  const [pushPrimaryOnly, setPushPrimaryOnly] = useState(false);
  const [pushHidePreview, setPushHidePreview] = useState(false);
  const [quietStart, setQuietStart] = useState('');
  const [quietEnd, setQuietEnd] = useState('');
  const [disabledPushAccIds, setDisabledPushAccIds] = useState<string[]>([]);
  const [savingPushPrefs, setSavingPushPrefs] = useState(false);

  // Privacy alias service (SimpleLogin / Addy.io)
  const [aliasProvider, setAliasProvider] = useState<AliasProviderKind>('simplelogin');
  const [aliasEndpoint, setAliasEndpoint] = useState('https://app.simplelogin.io');
  const [aliasApiKey, setAliasApiKey] = useState('');
  const [savingProvider, setSavingProvider] = useState(false);
  const [newPrivacyNote, setNewPrivacyNote] = useState('');
  const [newPrivacyPrefix, setNewPrivacyPrefix] = useState('');
  const [newPrivacyDomain, setNewPrivacyDomain] = useState('');
  const [creatingAlias, setCreatingAlias] = useState(false);
  const [togglingAliasId, setTogglingAliasId] = useState<string | null>(null);

  const browserTimezone = detectBrowserTimezone();
  const [pushTimezone, setPushTimezone] = useState<string>(browserTimezone);
  const [pushLocale, setPushLocale] = useState<string>(() => getActiveLocale());

  const pushPrefsQuery = useQuery({
    queryKey: ['push', 'preferences'],
    queryFn: () => apiRequest<{ preferences: PushPreferencesWithTimezone }>('/push/preferences'),
    enabled: !isLocalMode,
  });

  const aliasProviderQuery = useQuery({
    queryKey: ['aliases', 'provider'],
    queryFn: getAliasProvider,
  });

  const privacyAliasesQuery = useQuery({
    queryKey: ['aliases', 'list'],
    queryFn: listPrivacyAliases,
    enabled: !!aliasProviderQuery.data?.configured,
  });

  useEffect(() => {
    if (accounts.length === 0) {
      if (importAccId) setImportAccId('');
      return;
    }
    if (!accounts.some((a) => a.id === importAccId)) {
      setImportAccId(accounts[0].id);
    }
  }, [accounts, importAccId]);

  useEffect(() => {
    const p = pushPrefsQuery.data?.preferences;
    if (!p) return;
    setPushEnabled(p.enabled ?? true);
    setPushPrimaryOnly(Boolean(p.primary_only));
    setPushHidePreview(Boolean(p.hide_preview));
    setQuietStart(p.quiet_hours_start ?? '');
    setQuietEnd(p.quiet_hours_end ?? '');
    setDisabledPushAccIds(Array.isArray(p.disabled_account_ids) ? p.disabled_account_ids : []);
    setPushTimezone(p.timezone?.trim() || detectBrowserTimezone());
    setPushLocale(p.locale?.trim() || getActiveLocale());
  }, [pushPrefsQuery.data]);

  useEffect(() => {
    const data = aliasProviderQuery.data;
    if (!data?.configured) return;
    const prov: AliasProviderKind = data.provider === 'addy' ? 'addy' : 'simplelogin';
    setAliasProvider(prov);
    setAliasEndpoint(
      data.endpoint || (prov === 'addy' ? 'https://app.addy.io' : 'https://app.simplelogin.io'),
    );
  }, [aliasProviderQuery.data]);

  function startEditAccount(acc: MailAccount) {
    setProfileAccId(null);
    setBackfillAccId(null);
    setEditingAccId(acc.id);
    setEditAccName(acc.display_name);
    setEditAccColor(acc.color_hex);
    setEditAccPwd('');
  }

  function startEditProfile(acc: MailAccount) {
    const ext = acc as MailAccountExtended;
    setEditingAccId(null);
    setBackfillAccId(null);
    setProfileAccId(acc.id);
    setSigHtml(ext.signature_html ?? '');
    setSigText(ext.signature_text ?? '');
    setSendAsAliases(Array.isArray(ext.send_as_aliases) ? [...ext.send_as_aliases] : []);
    setNewAliasInput('');
    setUndoSeconds(
      typeof ext.undo_send_seconds === 'number' && ext.undo_send_seconds >= 0 && ext.undo_send_seconds <= 30
        ? ext.undo_send_seconds
        : 8,
    );
  }

  async function runManagedWithStepUp(action: () => Promise<void>) {
    try {
      await action();
    } catch (err) {
      if (err instanceof ApiError && err.code === 'STEP_UP_REQUIRED') {
        pendingStepUpActionRef.current = action;
        setStepUpOpen(true);
        return;
      }
      showErrorToast(err);
    }
  }

  async function handleRotateClientPassword(acc: MailAccount) {
    const mb = acc.managed_mailbox;
    if (!mb) return;
    await runManagedWithStepUp(async () => {
      setRotatingPwdId(mb.id);
      try {
        const cred = await mailserverApi.resetClientPassword(mb.id);
        setIssuedClientCred(cred);
      } finally {
        setRotatingPwdId(null);
      }
    });
  }

  async function saveAccountEdit(id: string) {
    setSavingAcc(true);
    onError(null);
    const targetAcc = accounts.find((a) => a.id === id);
    try {
      await api.updateAccount(id, {
        display_name: editAccName,
        color_hex: editAccColor,
        password: !targetAcc?.is_managed && editAccPwd.trim() ? editAccPwd : undefined,
      });
      setEditingAccId(null);
      onChanged();
      toast.success(t('settings:accounts.updated'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:accounts.updateFailed'));
    } finally {
      setSavingAcc(false);
    }
  }

  async function handleConfirmDeleteAccount() {
    if (!confirmDeleteAcc) return;
    const target = confirmDeleteAcc;
    if (target.is_managed && target.managed_mailbox) {
      const mailboxId = target.managed_mailbox.id;
      const targetEmail = target.email;
      const performManagedDelete = async () => {
        setDeletingAcc(true);
        onError(null);
        try {
          const accepted = await mailserverApi.deleteMyMailbox(mailboxId);
          setConfirmDeleteAcc(null);
          const op = await pollMailServerOperation(accepted.status_url);
          if (op.status === 'succeeded') {
            toast.success(t('settings:accounts.managed.deletedToast', { email: targetEmail }));
          } else {
            toast.info(t('settings:accounts.managed.deleteQueuedToast', { email: targetEmail }));
          }
          onChanged();
        } finally {
          setDeletingAcc(false);
        }
      };
      try {
        await performManagedDelete();
      } catch (err) {
        if (err instanceof ApiError && err.code === 'STEP_UP_REQUIRED') {
          setConfirmDeleteAcc(null);
          pendingStepUpActionRef.current = performManagedDelete;
          setStepUpOpen(true);
          return;
        }
        showErrorToast(err);
      }
      return;
    }

    setDeletingAcc(true);
    onError(null);
    try {
      await api.deleteAccount(target.id);
      setConfirmDeleteAcc(null);
      onChanged();
    } catch (err) {
      showErrorToast(err);
    } finally {
      setDeletingAcc(false);
    }
  }

  async function handleRunBackfill(accId: string) {
    setBackfillingId(accId);
    onError(null);
    try {
      const res = await backfillAccountWithRole(accId, backfillRole, false);
      const roleLabel = t(`settings:accounts.backfill.roles.${backfillRole}`);
      if (res.queued) {
        toast.success(t('settings:accounts.backfill.queued', { role: roleLabel }));
      } else {
        const fetched = res.fetched ?? 0;
        if (fetched === 0 && !res.has_more) {
          toast(t('settings:accounts.backfill.allSynced', { role: roleLabel }));
        } else if (res.has_more) {
          toast.success(t('settings:accounts.backfill.fetchedMore', { role: roleLabel, count: fetched }));
        } else {
          toast.success(t('settings:accounts.backfill.fetchedDone', { role: roleLabel, count: fetched }));
        }
      }
      onChanged();
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:accounts.backfill.failed'));
    } finally {
      setBackfillingId(null);
    }
  }

  function handleAddSendAsAlias() {
    const val = newAliasInput.trim().toLowerCase();
    if (!val) return;
    if (!val.includes('@') || /\s/.test(val)) {
      onError(t('settings:accounts.profile.sendAsInvalidEmail'));
      return;
    }
    onError(null);
    if (!sendAsAliases.includes(val)) {
      setSendAsAliases((prev) => [...prev, val]);
    }
    setNewAliasInput('');
  }

  async function handleSaveProfile(accId: string) {
    setSavingProfile(true);
    onError(null);
    try {
      await updateAccountProfile(accId, {
        signature_html: sigHtml,
        signature_text: sigText,
        send_as_aliases: sendAsAliases,
        undo_send_seconds: undoSeconds,
      });
      setProfileAccId(null);
      onChanged();
      toast.success(t('settings:accounts.profile.saved'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:accounts.profile.saveFailed'));
    } finally {
      setSavingProfile(false);
    }
  }

  function handleImportFileChange(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0] ?? null;
    setImportFile(file);
    setImportResult(null);
  }

  async function handleRunImport() {
    if (!importAccId || !importFile) return;
    setImporting(true);
    onError(null);
    setImportResult(null);
    try {
      const res = await api.importAccountArchive(importAccId, importFile);
      setImportResult(res.result);
      setImportFile(null);
      if (importFileRef.current) {
        importFileRef.current.value = '';
      }
      onChanged();
      toast.success(
        t('settings:accounts.importCard.resultSummary', {
          imported: res.result.imported,
          skipped: res.result.skipped,
          failed: res.result.failed,
        }),
      );
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:accounts.importCard.failed');
      onError(msg);
      showErrorToast(err, msg);
    } finally {
      setImporting(false);
    }
  }

  async function handleSavePushPreferences() {
    onError(null);
    const start = quietStart.trim();
    const end = quietEnd.trim();
    if ((start !== '' && end === '') || (start === '' && end !== '')) {
      onError(t('settings:accounts.pushPrefs.quietHoursInvalid'));
      return;
    }
    if (start !== '' && (!HHMM_RE.test(start) || !HHMM_RE.test(end))) {
      onError(t('settings:accounts.pushPrefs.quietHoursInvalid'));
      return;
    }
    setSavingPushPrefs(true);
    const localTimezone = detectBrowserTimezone();
    const activeLocale = getActiveLocale();
    try {
      await apiRequest<{ preferences: PushPreferencesWithTimezone }>('/push/preferences', {
        method: 'PUT',
        body: JSON.stringify({
          enabled: pushEnabled,
          primary_only: pushPrimaryOnly,
          hide_preview: pushHidePreview,
          quiet_hours_start: start,
          quiet_hours_end: end,
          disabled_account_ids: disabledPushAccIds,
          timezone: localTimezone,
          locale: activeLocale,
        }),
      });
      setPushTimezone(localTimezone);
      setPushLocale(activeLocale);
      await qc.invalidateQueries({ queryKey: ['push', 'preferences'] });
      toast.success(t('settings:accounts.pushPrefs.saved'));
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('common:errors.BAD_REQUEST');
      onError(msg);
      showErrorToast(err, msg);
    } finally {
      setSavingPushPrefs(false);
    }
  }

  async function handleSaveAliasProvider() {
    setSavingProvider(true);
    onError(null);
    try {
      await saveAliasProvider({
        provider: aliasProvider,
        endpoint: aliasEndpoint.trim(),
        api_key: aliasApiKey.trim() || undefined,
      });
      setAliasApiKey('');
      await qc.invalidateQueries({ queryKey: ['aliases', 'provider'] });
      await qc.invalidateQueries({ queryKey: ['aliases', 'list'] });
      toast.success(t('settings:accounts.aliasService.saved'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:accounts.aliasService.saveFailed'));
    } finally {
      setSavingProvider(false);
    }
  }

  async function handleCreatePrivacyAlias() {
    setCreatingAlias(true);
    onError(null);
    try {
      const res = await createPrivacyAlias({
        note: newPrivacyNote.trim() || undefined,
        prefix: aliasProvider === 'addy' ? newPrivacyPrefix.trim() || undefined : undefined,
        domain: aliasProvider === 'addy' ? newPrivacyDomain.trim() || undefined : undefined,
      });
      setNewPrivacyNote('');
      setNewPrivacyPrefix('');
      setNewPrivacyDomain('');
      await qc.invalidateQueries({ queryKey: ['aliases', 'list'] });
      toast.success(t('settings:accounts.aliasService.created', { email: res.alias.email }));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:accounts.aliasService.createFailed'));
    } finally {
      setCreatingAlias(false);
    }
  }

  async function handleTogglePrivacyAlias(aliasId: string, nextEnabled: boolean) {
    setTogglingAliasId(aliasId);
    onError(null);
    try {
      await togglePrivacyAlias(aliasId, nextEnabled);
      await qc.invalidateQueries({ queryKey: ['aliases', 'list'] });
      toast(
        nextEnabled
          ? t('settings:accounts.aliasService.toggleOn')
          : t('settings:accounts.aliasService.toggleOff'),
      );
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:accounts.aliasService.toggleFailed'));
    } finally {
      setTogglingAliasId(null);
    }
  }

  async function copyText(label: string, text: string) {
    await navigator.clipboard.writeText(text);
    toast.success(`${t('common:copied')}${label}`);
  }

  const providerView = aliasProviderQuery.data;
  const aliases = privacyAliasesQuery.data?.aliases ?? [];

  return (
    <div className="space-y-4 text-xs">
      {/* Header action bar */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="text-muted">{t('settings:accounts.summary', { count: accounts.length })}</div>
        <Button
          size="sm"
          variant="primary"
          onPress={() => {
            onCloseModal();
            onAddAccount();
          }}
        >
          <Plus className="size-3.5" />
          {t('settings:accounts.addNew')}
        </Button>
      </div>

      {/* Connected mailboxes list */}
      <div className="space-y-3">
        {accounts.map((acc) => {
          const ext = acc as MailAccountExtended;
          const aliasCount = Array.isArray(ext.send_as_aliases) ? ext.send_as_aliases.length : 0;
          const configuredUndo = typeof ext.undo_send_seconds === 'number' ? ext.undo_send_seconds : 8;

          return (
            <Surface key={acc.id} variant="secondary" className="rounded-2xl p-3.5 space-y-3">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span
                      className="size-2.5 shrink-0 rounded-full"
                      style={{ backgroundColor: acc.color_hex }}
                    />
                    <span className="truncate text-sm font-medium text-foreground">{acc.email}</span>
                    {acc.is_managed ? (
                      <Chip size="sm" variant="soft" color="accent">
                        {t('settings:accounts.managed.badge')}
                      </Chip>
                    ) : (
                      <Chip size="sm" variant="soft">
                        {acc.provider_preset} · {acc.auth_type}
                      </Chip>
                    )}
                    {acc.managed_mailbox && acc.managed_mailbox.send_disabled_reasons.length > 0 && (
                      <Chip size="sm" variant="soft" color="warning">
                        {t('settings:accounts.managed.sendDisabledBadge')}
                      </Chip>
                    )}
                    {aliasCount > 0 && (
                      <Chip size="sm" variant="soft" color="accent">
                        {t('settings:accounts.aliasCount', { count: aliasCount })}
                      </Chip>
                    )}
                    <Chip size="sm" variant="soft" color={configuredUndo > 0 ? 'success' : 'default'}>
                      {configuredUndo > 0
                        ? t('settings:accounts.undoBuffer', { seconds: configuredUndo })
                        : t('settings:accounts.instantSend')}
                    </Chip>
                  </div>
                  <div className="mt-1 font-mono text-[11px] text-muted">
                    {t('settings:accounts.statusLabel', { status: acc.sync_status })}
                    {acc.last_sync_at
                      ? ` · ${t('settings:accounts.lastSync', {
                          time: formatLocaleDateTime(acc.last_sync_at),
                        })}`
                      : ''}
                  </div>
                  {acc.last_error && (
                    <div className="mt-1 space-y-1">
                      <div className="text-xs text-danger">{acc.last_error}</div>
                      {acc.last_error.toLowerCase().includes('permission denied') &&
                        (acc.last_error.toLowerCase().includes('storage.') ||
                          acc.last_error.toLowerCase().includes('/data/blobs')) && (
                          <div className="rounded-lg border border-warning/30 bg-warning/10 px-2.5 py-1.5 text-[11px] leading-relaxed text-foreground">
                            {t('settings:accounts.hintStoragePerm')}
                          </div>
                        )}
                      {acc.last_error.toLowerCase().includes('unsafe login') && (
                        <div className="rounded-lg border border-warning/30 bg-warning/10 px-2.5 py-1.5 text-[11px] leading-relaxed text-foreground">
                          {t('settings:accounts.hintUnsafeLogin')}
                        </div>
                      )}
                    </div>
                  )}
                </div>

                <div className="flex shrink-0 items-center gap-0.5">
                  <Tooltip delay={400}>
                    <Tooltip.Trigger>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        aria-label={t('settings:accounts.syncNow')}
                        onPress={() =>
                          void api
                            .syncAccount(acc.id)
                            .then(() => toast.success(t('settings:accounts.syncTriggered')))
                            .catch((err) => showErrorToast(err))
                        }
                      >
                        <ArrowsRotateRight className="size-3.5" />
                      </Button>
                    </Tooltip.Trigger>
                    <Tooltip.Content>
                      <p className="text-xs">{t('settings:accounts.syncNow')}</p>
                    </Tooltip.Content>
                  </Tooltip>

                  <Tooltip delay={400}>
                    <Tooltip.Trigger>
                      <Button
                        isIconOnly
                        size="sm"
                        variant={editingAccId === acc.id ? 'secondary' : 'ghost'}
                        aria-label={t('settings:accounts.editAria')}
                        onPress={() => (editingAccId === acc.id ? setEditingAccId(null) : startEditAccount(acc))}
                      >
                        <Pencil className="size-3.5" />
                      </Button>
                    </Tooltip.Trigger>
                    <Tooltip.Content>
                      <p className="text-xs">{t('settings:accounts.editConfig')}</p>
                    </Tooltip.Content>
                  </Tooltip>

                  <Dropdown>
                    <Button
                      isIconOnly
                      size="sm"
                      variant={
                        profileAccId === acc.id || backfillAccId === acc.id ? 'secondary' : 'ghost'
                      }
                      isPending={
                        Boolean(acc.managed_mailbox) && rotatingPwdId === acc.managed_mailbox?.id
                      }
                      aria-label={t('settings:accounts.moreActionsAria')}
                    >
                      <Ellipsis className="size-3.5" />
                    </Button>
                    <Dropdown.Popover placement="bottom end">
                      <Dropdown.Menu
                        aria-label={t('settings:accounts.moreActionsAria')}
                        onAction={(key) => {
                          const k = String(key);
                          if (k === 'profile') {
                            if (profileAccId === acc.id) setProfileAccId(null);
                            else startEditProfile(acc);
                          } else if (k === 'backfill') {
                            setEditingAccId(null);
                            setProfileAccId(null);
                            setBackfillAccId(backfillAccId === acc.id ? null : acc.id);
                          } else if (k === 'toggle_sync') {
                            void api
                              .updateAccount(acc.id, { paused: acc.sync_status !== 'paused' })
                              .then(() => {
                                onChanged();
                                toast(
                                  acc.sync_status === 'paused'
                                    ? t('settings:accounts.resumed')
                                    : t('settings:accounts.paused'),
                                );
                              })
                              .catch((err) => showErrorToast(err));
                          } else if (k === 'client_password') {
                            void handleRotateClientPassword(acc);
                          } else if (k === 'delete') {
                            setConfirmDeleteAcc(acc);
                          }
                        }}
                      >
                        <Dropdown.Item id="profile" textValue={t('settings:accounts.profileTitle')}>
                          <Sliders className="size-4 text-muted" />
                          <HeroLabel>{t('settings:accounts.profileTitle')}</HeroLabel>
                        </Dropdown.Item>
                        <Dropdown.Item id="backfill" textValue={t('settings:accounts.backfillTitle')}>
                          <ArrowRotateLeft className="size-4 text-muted" />
                          <HeroLabel>{t('settings:accounts.backfillTitle')}</HeroLabel>
                        </Dropdown.Item>
                        <Dropdown.Item
                          id="toggle_sync"
                          textValue={
                            acc.sync_status === 'paused'
                              ? t('settings:accounts.resumeSync')
                              : t('settings:accounts.pauseSync')
                          }
                        >
                          {acc.sync_status === 'paused' ? (
                            <Play className="size-4 text-muted" />
                          ) : (
                            <Pause className="size-4 text-muted" />
                          )}
                          <HeroLabel>
                            {acc.sync_status === 'paused'
                              ? t('settings:accounts.resumeSync')
                              : t('settings:accounts.pauseSync')}
                          </HeroLabel>
                        </Dropdown.Item>
                        {acc.managed_mailbox?.external_client_allowed &&
                          acc.managed_mailbox?.external_client_enabled &&
                          acc.managed_mailbox?.status === 'active' && (
                            <Dropdown.Item
                              id="client_password"
                              textValue={t('settings:accounts.managed.clientPasswordButton')}
                            >
                              <Key className="size-4 text-muted" />
                              <HeroLabel>{t('settings:accounts.managed.clientPasswordButton')}</HeroLabel>
                            </Dropdown.Item>
                          )}
                        <Dropdown.Item
                          id="delete"
                          variant="danger"
                          textValue={t('settings:accounts.deleteAccount')}
                        >
                          <TrashBin className="size-4 text-danger" />
                          <HeroLabel className="text-danger">{t('settings:accounts.deleteAccount')}</HeroLabel>
                        </Dropdown.Item>
                      </Dropdown.Menu>
                    </Dropdown.Popover>
                  </Dropdown>
                </div>
              </div>

              {/* Backfill folder section */}
              {backfillAccId === acc.id && (
                <div className="flex flex-wrap items-end justify-between gap-2.5 border-t border-border pt-3">
                  <Select
                    className="w-48"
                    variant="primary"
                    value={backfillRole}
                    onChange={(k) => {
                      if (k != null && !Array.isArray(k)) setBackfillRole(String(k) as BackfillFolderRole);
                    }}
                  >
                    <HeroLabel className="text-xs">{t('settings:accounts.backfill.folderLabel')}</HeroLabel>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        {BACKFILL_ROLE_IDS.map((roleId) => {
                          const label = t(`settings:accounts.backfill.roles.${roleId}`);
                          return (
                            <ListBox.Item key={roleId} id={roleId} textValue={label}>
                              <HeroLabel>{label}</HeroLabel>
                            </ListBox.Item>
                          );
                        })}
                      </ListBox>
                    </Select.Popover>
                  </Select>

                  <div className="flex items-center gap-2">
                    <Button size="sm" variant="tertiary" onPress={() => setBackfillAccId(null)}>
                      {t('settings:accounts.backfill.collapse')}
                    </Button>
                    <Button
                      size="sm"
                      variant="primary"
                      isPending={backfillingId === acc.id}
                      onPress={() => void handleRunBackfill(acc.id)}
                    >
                      {backfillingId === acc.id ? (
                        <Spinner size="sm" color="current" />
                      ) : (
                        <ArrowRotateLeft className="size-3.5" />
                      )}
                      {t('settings:accounts.backfill.fetchMore')}
                    </Button>
                  </div>
                </div>
              )}

              {/* Edit display name / color / password */}
              {editingAccId === acc.id && (
                <div className="grid grid-cols-1 gap-2.5 border-t border-border pt-3 sm:grid-cols-3">
                  <Input
                    variant="primary"
                    value={editAccName}
                    onChange={(e) => setEditAccName(e.target.value)}
                    placeholder={t('settings:accounts.edit.displayNamePlaceholder')}
                  />
                  <div className="flex h-10 items-center gap-2 rounded-xl bg-surface px-3 shadow-xs">
                    <input
                      type="color"
                      value={editAccColor}
                      onChange={(e) => setEditAccColor(e.target.value)}
                      className="size-6 cursor-pointer bg-transparent"
                    />
                    <span className="font-mono text-xs text-muted">{editAccColor}</span>
                  </div>
                  {!acc.is_managed && (
                    <Input
                      type="password"
                      variant="primary"
                      value={editAccPwd}
                      onChange={(e) => setEditAccPwd(e.target.value)}
                      placeholder={t('settings:accounts.edit.newPasswordPlaceholder')}
                      className="font-mono"
                    />
                  )}
                  <div className="flex justify-end gap-2 sm:col-span-3">
                    <Button size="sm" variant="tertiary" onPress={() => setEditingAccId(null)}>
                      {t('common:cancel')}
                    </Button>
                    <Button
                      size="sm"
                      variant="primary"
                      isPending={savingAcc}
                      onPress={() => void saveAccountEdit(acc.id)}
                    >
                      <FloppyDisk className="size-3.5" />
                      {t('common:save')}
                    </Button>
                  </div>
                </div>
              )}

              {/* Sender profile: undo send, send-as aliases, signatures */}
              {profileAccId === acc.id && (
                <div className="space-y-3.5 border-t border-border pt-3">
                  <div className="flex items-center gap-1.5 font-semibold text-foreground">
                    <Envelope className="size-3.5 text-accent" />
                    {t('settings:accounts.profile.title')}
                  </div>

                  <div className="space-y-2 rounded-xl bg-surface p-3 ring-1 ring-inset ring-border/45">
                    <div className="flex items-center justify-between">
                      <span className="font-medium text-foreground">{t('settings:accounts.profile.undoLabel')}</span>
                      <Chip size="sm" variant="soft" color={undoSeconds > 0 ? 'accent' : 'default'}>
                        {undoSeconds > 0
                          ? t('settings:accounts.profile.undoSeconds', { seconds: undoSeconds })
                          : t('settings:accounts.profile.undoOff')}
                      </Chip>
                    </div>
                    <Slider
                      aria-label={t('settings:accounts.profile.undoAriaLabel')}
                      minValue={0}
                      maxValue={30}
                      step={1}
                      value={undoSeconds}
                      onChange={(val) => setUndoSeconds(Array.isArray(val) ? val[0] : val)}
                    >
                      <Slider.Track>
                        <Slider.Fill />
                        <Slider.Thumb />
                      </Slider.Track>
                    </Slider>
                    <div className="flex justify-between font-mono text-[11px] text-muted">
                      <span>{t('settings:accounts.profile.mark0')}</span>
                      <span>{t('settings:accounts.profile.mark8')}</span>
                      <span>{t('settings:accounts.profile.mark15')}</span>
                      <span>{t('settings:accounts.profile.mark30')}</span>
                    </div>
                  </div>

                  {!acc.is_managed && (
                    <div className="space-y-2">
                      <HeroLabel className="text-xs">{t('settings:accounts.profile.sendAsLabel')}</HeroLabel>
                      <div className="flex items-center gap-2">
                        <Input
                          fullWidth
                          variant="primary"
                          value={newAliasInput}
                          onChange={(e) => setNewAliasInput(e.target.value)}
                          onKeyDown={(e) => {
                            if (isPlainEnterSubmit(e)) {
                              e.preventDefault();
                              handleAddSendAsAlias();
                            }
                          }}
                          placeholder={t('settings:accounts.profile.sendAsPlaceholder')}
                          className="font-mono text-xs"
                        />
                        <Button
                          isIconOnly
                          size="md"
                          variant="secondary"
                          aria-label={t('settings:accounts.profile.sendAsAddAria')}
                          isDisabled={!newAliasInput.trim()}
                          onPress={handleAddSendAsAlias}
                        >
                          <Plus className="size-4" />
                        </Button>
                      </div>
                      {sendAsAliases.length > 0 && (
                        <div className="flex flex-wrap gap-1.5">
                          {sendAsAliases.map((alias) => (
                            <span
                              key={alias}
                              className="inline-flex items-center gap-1.5 rounded-full border border-border bg-surface px-2.5 py-0.5 font-mono text-[11px] text-foreground"
                            >
                              <span>{alias}</span>
                              <button
                                type="button"
                                aria-label={t('settings:accounts.profile.sendAsRemoveAria', { alias })}
                                onClick={() => setSendAsAliases((prev) => prev.filter((a) => a !== alias))}
                                className="cursor-pointer rounded-full p-0.5 text-muted hover:text-danger"
                              >
                                <Xmark className="size-3" />
                              </button>
                            </span>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <TextField value={sigHtml} onChange={setSigHtml}>
                      <HeroLabel className="text-xs">{t('settings:accounts.profile.sigHtmlLabel')}</HeroLabel>
                      <TextArea
                        rows={4}
                        variant="primary"
                        placeholder={t('settings:accounts.profile.sigHtmlPlaceholder')}
                        className="font-mono text-xs"
                      />
                    </TextField>

                    <TextField value={sigText} onChange={setSigText}>
                      <HeroLabel className="text-xs">{t('settings:accounts.profile.sigTextLabel')}</HeroLabel>
                      <TextArea
                        rows={4}
                        variant="primary"
                        placeholder={t('settings:accounts.profile.sigTextPlaceholder')}
                        className="font-mono text-xs"
                      />
                    </TextField>
                  </div>

                  <div className="flex justify-end gap-2">
                    <Button size="sm" variant="tertiary" onPress={() => setProfileAccId(null)}>
                      {t('common:cancel')}
                    </Button>
                    <Button
                      size="sm"
                      variant="primary"
                      isPending={savingProfile}
                      onPress={() => void handleSaveProfile(acc.id)}
                    >
                      {savingProfile ? <Spinner size="sm" color="current" /> : <FloppyDisk className="size-3.5" />}
                      {t('settings:accounts.profile.saveButton')}
                    </Button>
                  </div>
                </div>
              )}
            </Surface>
          );
        })}

        {accounts.length === 0 && (
          <Surface variant="secondary" className="rounded-2xl p-6 text-center text-muted">
            {t('settings:accounts.empty')}
          </Surface>
        )}
      </div>

      {/* EML / MBOX / ZIP Import Card */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="flex items-start gap-2">
          <ArrowUpFromLine className="mt-0.5 size-4 shrink-0 text-accent" />
          <div>
            <div className="font-semibold text-foreground">{t('settings:accounts.importCard.title')}</div>
            <p className="mt-0.5 text-muted">{t('settings:accounts.importCard.description')}</p>
          </div>
        </div>

        {accounts.length === 0 ? (
          <div className="rounded-xl bg-surface px-3 py-2 text-muted ring-1 ring-inset ring-border/45">
            {t('settings:accounts.importCard.noAccountsHint')}
          </div>
        ) : (
          <div className="space-y-3">
            <div className="grid grid-cols-1 items-end gap-2.5 sm:grid-cols-12">
              <Select
                className="sm:col-span-5"
                variant="primary"
                value={importAccId}
                onChange={(k) => {
                  if (k != null && !Array.isArray(k)) setImportAccId(String(k));
                }}
              >
                <HeroLabel className="text-xs">{t('settings:accounts.importCard.accountLabel')}</HeroLabel>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {accounts.map((acc) => (
                      <ListBox.Item key={acc.id} id={acc.id} textValue={acc.email}>
                        <HeroLabel>{acc.email}</HeroLabel>
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>

              <div className="flex flex-wrap items-center gap-2 sm:col-span-7">
                <input
                  ref={importFileRef}
                  type="file"
                  accept=".eml,.mbox,.zip,message/rfc822,application/mbox,application/zip"
                  className="hidden"
                  onChange={handleImportFileChange}
                />
                <Button
                  size="sm"
                  variant="secondary"
                  className="h-9"
                  onPress={() => importFileRef.current?.click()}
                >
                  <ArrowUpFromLine className="size-3.5" />
                  {t('settings:accounts.importCard.chooseFile')}
                </Button>
                <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-muted">
                  {importFile
                    ? `${importFile.name} (${formatLocaleBytes(importFile.size)})`
                    : t('settings:accounts.importCard.noFile')}
                </span>
                <Button
                  size="sm"
                  variant="primary"
                  className="h-9 shrink-0"
                  isPending={importing}
                  isDisabled={!importAccId || !importFile || importing}
                  onPress={() => void handleRunImport()}
                >
                  {t('settings:accounts.importCard.startImport')}
                </Button>
              </div>
            </div>

            {importResult && (
              <Alert status={importResult.failed > 0 ? 'warning' : 'success'}>
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs">
                    {t('settings:accounts.importCard.resultSummary', {
                      imported: importResult.imported,
                      skipped: importResult.skipped,
                      failed: importResult.failed,
                    })}
                  </Alert.Description>
                </Alert.Content>
              </Alert>
            )}
          </div>
        )}
      </Surface>

      {/* Migration & Restore Shortcut (Plan M2) */}
      <Surface variant="secondary" className="flex flex-wrap items-center justify-between gap-3 rounded-2xl p-4">
        <div className="min-w-0 space-y-0.5">
          <div className="flex items-center gap-2 font-semibold text-foreground">
            <ArrowUpFromLine className="size-4 shrink-0 text-accent" />
            <span>
              {t('settings:migration.restoreTitle', {
                defaultValue: 'Restore from Migration Archive',
              })}
            </span>
          </div>
          <p className="text-muted">
            {t('settings:migration.openFromAccountsHint', {
              defaultValue: 'Export or restore mailbox accounts, rules, labels, templates, and offline mail.',
            })}
          </p>
        </div>
        <Button
          size="sm"
          variant="secondary"
          onPress={() => {
            onCloseModal();
            navigate('/account/data');
          }}
        >
          <ArrowUpFromLine className="size-3.5" />
          {t('settings:migration.openFromAccountsBtn', {
            defaultValue: 'Open Migration & Restore',
          })}
        </Button>
      </Surface>

      {/* Web Push Fine-Grained Preferences */}
      {!isLocalMode && (
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3.5">
        <div className="flex items-start gap-2">
          <Bell className="mt-0.5 size-4 shrink-0 text-accent" />
          <div>
            <div className="font-semibold text-foreground">{t('settings:accounts.pushPrefs.title')}</div>
            <p className="mt-0.5 text-muted">{t('settings:accounts.pushPrefs.description')}</p>
          </div>
        </div>

        {pushPrefsQuery.isLoading ? (
          <div className="flex items-center gap-2 py-3 text-muted">
            <Spinner size="sm" />
            {t('common:loading')}
          </div>
        ) : (
          <div className="space-y-3">
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              <div className="flex items-center justify-between gap-2 rounded-xl bg-surface p-3 ring-1 ring-inset ring-border/45">
                <span className="font-medium text-foreground">
                  {t('settings:accounts.pushPrefs.enabled')}
                </span>
                <Switch
                  size="sm"
                  aria-label={t('settings:accounts.pushPrefs.enabled')}
                  isSelected={pushEnabled}
                  onChange={setPushEnabled}
                >
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                  </Switch.Content>
                </Switch>
              </div>

              <div className="flex items-center justify-between gap-2 rounded-xl bg-surface p-3 ring-1 ring-inset ring-border/45">
                <span className="font-medium text-foreground">
                  {t('settings:accounts.pushPrefs.primaryOnly')}
                </span>
                <Switch
                  size="sm"
                  aria-label={t('settings:accounts.pushPrefs.primaryOnly')}
                  isSelected={pushPrimaryOnly}
                  onChange={setPushPrimaryOnly}
                >
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                  </Switch.Content>
                </Switch>
              </div>

              <div className="flex items-center justify-between gap-2 rounded-xl bg-surface p-3 ring-1 ring-inset ring-border/45">
                <span className="font-medium text-foreground">
                  {t('settings:accounts.pushPrefs.hidePreview')}
                </span>
                <Switch
                  size="sm"
                  aria-label={t('settings:accounts.pushPrefs.hidePreview')}
                  isSelected={pushHidePreview}
                  onChange={setPushHidePreview}
                >
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                  </Switch.Content>
                </Switch>
              </div>
            </div>

            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <TextField value={quietStart} onChange={setQuietStart}>
                <HeroLabel className="text-xs">{t('settings:accounts.pushPrefs.quietHoursStart')}</HeroLabel>
                <Input variant="primary" placeholder="22:00" maxLength={5} className="font-mono" />
              </TextField>
              <TextField value={quietEnd} onChange={setQuietEnd}>
                <HeroLabel className="text-xs">{t('settings:accounts.pushPrefs.quietHoursEnd')}</HeroLabel>
                <Input variant="primary" placeholder="07:00" maxLength={5} className="font-mono" />
              </TextField>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted">
              <span>{t('settings:accounts.pushPrefs.quietHoursHint')}</span>
              <div className="flex flex-wrap items-center gap-1.5">
                <Chip size="sm" variant="soft" color="accent">
                  {t('settings:accounts.pushPrefs.timezoneBadge', {
                    timezone: pushTimezone || browserTimezone,
                  })}
                </Chip>
                <Chip size="sm" variant="soft">
                  {t('settings:accounts.pushPrefs.localeBadge', {
                    locale: pushLocale || getActiveLocale(),
                  })}
                </Chip>
              </div>
            </div>
            {pushTimezone && pushTimezone !== browserTimezone && (
              <p className="text-[11px] text-accent">
                {t('settings:accounts.pushPrefs.timezoneSyncHint', {
                  saved: pushTimezone,
                  browser: browserTimezone,
                })}
              </p>
            )}

            {accounts.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] text-muted">
                  {t('settings:accounts.pushPrefs.mutedAccountsLabel')}
                </div>
                <div className="flex flex-wrap gap-2">
                  {accounts.map((acc) => {
                    const muted = disabledPushAccIds.includes(acc.id);
                    return (
                      <Checkbox
                        key={acc.id}
                        isSelected={muted}
                        onChange={(sel) =>
                          setDisabledPushAccIds((prev) =>
                            sel ? [...prev, acc.id] : prev.filter((id) => id !== acc.id),
                          )
                        }
                      >
                        <Checkbox.Content className="rounded-xl bg-surface px-2.5 py-1.5 text-xs">
                          <Checkbox.Control>
                            <Checkbox.Indicator />
                          </Checkbox.Control>
                          <span>{acc.email}</span>
                        </Checkbox.Content>
                      </Checkbox>
                    );
                  })}
                </div>
              </div>
            )}

            <div className="flex justify-end">
              <Button
                size="sm"
                variant="primary"
                isPending={savingPushPrefs}
                onPress={() => void handleSavePushPreferences()}
              >
                <FloppyDisk className="size-3.5" />
                {t('settings:accounts.pushPrefs.saveButton')}
              </Button>
            </div>
          </div>
        )}
      </Surface>
      )}

      <Separator />

      {/* Privacy Alias Service (SimpleLogin / Addy.io) */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-start gap-2">
            <Shield className="mt-0.5 size-4 shrink-0 text-accent" />
            <div>
              <div className="font-semibold text-foreground">{t('settings:accounts.aliasService.title')}</div>
              <p className="mt-0.5 text-muted">{t('settings:accounts.aliasService.description')}</p>
            </div>
          </div>
          <Chip size="sm" variant="soft" color={providerView?.configured ? 'success' : 'default'}>
            {providerView?.configured
              ? t('settings:accounts.aliasService.connected', {
                  provider: providerView.provider === 'addy' ? 'Addy.io' : 'SimpleLogin',
                })
              : t('settings:accounts.aliasService.notConfigured')}
          </Chip>
        </div>

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-12">
          <Select
            className="sm:col-span-3"
            variant="primary"
            value={aliasProvider}
            onChange={(k) => {
              if (k != null && !Array.isArray(k)) {
                const next = String(k) as AliasProviderKind;
                setAliasProvider(next);
                if (!aliasEndpoint.trim() || aliasEndpoint.includes('simplelogin.io') || aliasEndpoint.includes('addy.io')) {
                  setAliasEndpoint(next === 'addy' ? 'https://app.addy.io' : 'https://app.simplelogin.io');
                }
              }
            }}
          >
            <HeroLabel className="text-xs">{t('settings:accounts.aliasService.providerLabel')}</HeroLabel>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                <ListBox.Item id="simplelogin" textValue="SimpleLogin">
                  <HeroLabel>SimpleLogin</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="addy" textValue="Addy.io">
                  <HeroLabel>Addy.io</HeroLabel>
                </ListBox.Item>
              </ListBox>
            </Select.Popover>
          </Select>

          <TextField className="sm:col-span-5" value={aliasEndpoint} onChange={setAliasEndpoint}>
            <HeroLabel className="text-xs">{t('settings:accounts.aliasService.endpointLabel')}</HeroLabel>
            <Input
              className="font-mono"
              placeholder={aliasProvider === 'addy' ? 'https://app.addy.io' : 'https://app.simplelogin.io'}
              variant="primary"
            />
          </TextField>

          <TextField className="sm:col-span-4" type="password" value={aliasApiKey} onChange={setAliasApiKey}>
            <HeroLabel className="text-xs">{t('settings:accounts.aliasService.apiKeyLabel')}</HeroLabel>
            <Input
              className="font-mono"
              placeholder={
                providerView?.has_api_key
                  ? t('settings:accounts.aliasService.apiKeyKeepPlaceholder')
                  : t('settings:accounts.aliasService.apiKeyNewPlaceholder')
              }
              variant="primary"
            />
          </TextField>
        </div>

        <div className="flex justify-end">
          <Button
            size="sm"
            variant="primary"
            isPending={savingProvider}
            onPress={() => void handleSaveAliasProvider()}
          >
            {savingProvider ? <Spinner size="sm" color="current" /> : <FloppyDisk className="size-3.5" />}
            {t('settings:accounts.aliasService.saveButton')}
          </Button>
        </div>

        {providerView?.configured && (
          <div className="space-y-3 border-t border-border pt-3">
            <div className="flex flex-wrap items-end gap-2">
              <TextField className="min-w-[180px] flex-1" value={newPrivacyNote} onChange={setNewPrivacyNote}>
                <HeroLabel className="text-xs">{t('settings:accounts.aliasService.noteLabel')}</HeroLabel>
                <Input placeholder={t('settings:accounts.aliasService.notePlaceholder')} variant="primary" />
              </TextField>

              {aliasProvider === 'addy' && (
                <>
                  <TextField className="w-32" value={newPrivacyPrefix} onChange={setNewPrivacyPrefix}>
                    <HeroLabel className="text-xs">{t('settings:accounts.aliasService.prefixLabel')}</HeroLabel>
                    <Input className="font-mono" placeholder="shop" variant="primary" />
                  </TextField>
                  <TextField className="w-40" value={newPrivacyDomain} onChange={setNewPrivacyDomain}>
                    <HeroLabel className="text-xs">{t('settings:accounts.aliasService.domainLabel')}</HeroLabel>
                    <Input className="font-mono" placeholder="anonaddy.me" variant="primary" />
                  </TextField>
                </>
              )}

              <Button
                size="sm"
                variant="secondary"
                className="h-9 shrink-0"
                isPending={creatingAlias}
                onPress={() => void handleCreatePrivacyAlias()}
              >
                {creatingAlias ? <Spinner size="sm" color="current" /> : <Plus className="size-3.5" />}
                {t('settings:accounts.aliasService.createButton')}
              </Button>
            </div>

            {privacyAliasesQuery.isError && (
              <Alert status="warning">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>
                    {t('settings:accounts.aliasService.listError', {
                      msg:
                        privacyAliasesQuery.error instanceof Error
                          ? privacyAliasesQuery.error.message
                          : t('settings:accounts.aliasService.listErrorFallback'),
                    })}
                  </Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            {privacyAliasesQuery.isLoading ? (
              <div className="flex items-center gap-2 py-3 text-muted">
                <Spinner size="sm" />
                {t('settings:accounts.aliasService.syncingList')}
              </div>
            ) : aliases.length > 0 ? (
              <div className="max-h-56 space-y-1.5 overflow-y-auto pr-0.5">
                {aliases.map((al) => (
                  <div
                    key={al.id}
                    className="flex items-center justify-between gap-2 rounded-xl bg-surface px-3 py-2 ring-1 ring-inset ring-border/45"
                  >
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5">
                        <At className="size-3.5 shrink-0 text-accent" />
                        <span className="truncate font-mono font-medium text-foreground">{al.email}</span>
                        <Button
                          isIconOnly
                          size="sm"
                          variant="ghost"
                          aria-label={t('settings:accounts.aliasService.copyAria')}
                          onPress={() => void copyText(t('settings:accounts.aliasService.copyLabel'), al.email)}
                        >
                          <Copy className="size-3" />
                        </Button>
                      </div>
                      <div className="mt-0.5 flex flex-wrap items-center gap-2 text-[11px] text-muted">
                        {al.note && <span>{al.note}</span>}
                        <span>
                          {t('settings:accounts.aliasService.stats', {
                            forward: al.forward_count,
                            block: al.block_count,
                          })}
                        </span>
                      </div>
                    </div>

                    <Switch
                      size="sm"
                      aria-label={t('settings:accounts.aliasService.toggleAria', { email: al.email })}
                      isDisabled={togglingAliasId === al.id}
                      isSelected={al.enabled}
                      onChange={(next) => void handleTogglePrivacyAlias(al.id, next)}
                    >
                      <Switch.Content>
                        <Switch.Control>
                          <Switch.Thumb />
                        </Switch.Control>
                      </Switch.Content>
                    </Switch>
                  </div>
                ))}
              </div>
            ) : (
              <div className="text-[11px] text-muted">{t('settings:accounts.aliasService.emptyList')}</div>
            )}
          </div>
        )}
      </Surface>

      {/* Delete Mailbox Confirmation AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={!!confirmDeleteAcc}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setConfirmDeleteAcc(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>
                {confirmDeleteAcc?.is_managed
                  ? t('settings:accounts.managed.deleteConfirmTitle')
                  : t('settings:accounts.deleteConfirmTitle')}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-3 text-xs text-muted">
              <p>
                {confirmDeleteAcc &&
                  (confirmDeleteAcc.is_managed
                    ? t('settings:accounts.managed.deleteConfirmDesc', {
                        email: confirmDeleteAcc.email,
                      })
                    : t('settings:accounts.deleteConfirmDesc', { email: confirmDeleteAcc.email }))}
              </p>

              {confirmDeleteAcc && !confirmDeleteAcc.is_managed && (
                <DualImpactChecklist
                  deletedTitle={t('settings:accounts.deleteImpact.deletedTitle')}
                  deletedItems={[
                    t('settings:accounts.deleteImpact.deletedLocalCache'),
                    t('settings:accounts.deleteImpact.deletedSyncState'),
                  ]}
                  keptTitle={t('settings:accounts.deleteImpact.keptTitle')}
                  keptItems={[
                    t('settings:accounts.deleteImpact.keptRemoteMail'),
                    t('settings:accounts.deleteImpact.keptRemoteFolders'),
                  ]}
                />
              )}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deletingAcc}
                onPress={() => void handleConfirmDeleteAccount()}
              >
                {confirmDeleteAcc?.is_managed
                  ? t('settings:accounts.managed.deleteConfirmAction')
                  : t('common:delete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      <ManagedClientPasswordModal
        credential={issuedClientCred}
        onClose={() => setIssuedClientCred(null)}
      />

      <InlineStepUpModal
        isOpen={stepUpOpen}
        user={user}
        onClose={() => {
          setStepUpOpen(false);
          pendingStepUpActionRef.current = null;
        }}
        onVerified={() => {
          setStepUpOpen(false);
          const fn = pendingStepUpActionRef.current;
          pendingStepUpActionRef.current = null;
          if (fn) {
            void fn().catch((err) => showErrorToast(err));
          }
        }}
      />
    </div>
  );
}
