import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowUpRightFromSquare, CircleCheck, Globe } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  Disclosure,
  Input,
  Label,
  ListBox,
  Modal,
  Select,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import { api, ApiError } from '@/lib/api/client';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import type { MailOAuthProviderInfo, ProviderPreset } from '@/lib/api/types';
import { cn } from '@/lib/utils';
import {
  isReservedLocalpart,
  isValidLocalpart,
  mailserverApi,
  pollMailServerOperation,
  type ClaimableDomain,
} from '@/shared/api/mailserver';

interface AddAccountModalProps {
  isOpen: boolean;
  presets: ProviderPreset[];
  billingEnabled?: boolean;
  onOpenChange: (open: boolean) => void;
  onAdded: () => void;
  onOpenBilling?: () => void;
}

export function AddAccountModal({
  isOpen,
  presets,
  billingEnabled = true,
  onOpenChange,
  onAdded,
  onOpenBilling,
}: AddAccountModalProps) {
  const { t } = useTranslation(['mail', 'common']);
  const defaultPreset = presets[0] ?? {
    id: 'gmail',
    name: 'Gmail',
    imap_host: 'imap.gmail.com',
    imap_port: 993,
    imap_security: 'tls' as const,
    smtp_host: 'smtp.gmail.com',
    smtp_port: 465,
    smtp_security: 'tls' as const,
    server_saves_sent: true,
    default_color: '#ef4444',
    hint: '',
  };

  const [oauthProviders, setOauthProviders] = useState<MailOAuthProviderInfo[]>([]);
  const [claimableDomains, setClaimableDomains] = useState<ClaimableDomain[]>([]);
  const [mode, setMode] = useState<'connect' | 'claim'>('connect');
  const [claimDomainId, setClaimDomainId] = useState('');
  const [claimLocalpart, setClaimLocalpart] = useState('');
  const [claimDisplayName, setClaimDisplayName] = useState('');
  const [claimColorHex, setClaimColorHex] = useState('#6366f1');
  const [claiming, setClaiming] = useState(false);

  const [presetId, setPresetId] = useState(defaultPreset.id);
  const [email, setEmail] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [imapHost, setImapHost] = useState(defaultPreset.imap_host);
  const [imapPort, setImapPort] = useState(String(defaultPreset.imap_port));
  const [imapSec, setImapSec] = useState<'tls' | 'starttls'>(defaultPreset.imap_security);
  const [smtpHost, setSmtpHost] = useState(defaultPreset.smtp_host);
  const [smtpPort, setSmtpPort] = useState(String(defaultPreset.smtp_port));
  const [smtpSec, setSmtpSec] = useState<'tls' | 'starttls'>(defaultPreset.smtp_security);
  const [serverSavesSent, setServerSavesSent] = useState(defaultPreset.server_saves_sent);
  const [colorHex, setColorHex] = useState(defaultPreset.default_color);
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [errorCode, setErrorCode] = useState<string | null>(null);

  useEffect(() => {
    if (!isOpen) return;
    setError(null);
    setErrorCode(null);
    setMode('connect');
    setClaimLocalpart('');
    void api
      .mailOAuthProviders()
      .then((res) => setOauthProviders(res.providers))
      .catch(() => setOauthProviders([]));
    void mailserverApi
      .listClaimableDomains()
      .then((res) => {
        const list = res.domains ?? [];
        setClaimableDomains(list);
        if (list.length > 0) {
          const firstAllowed = list.find((d) => d.claim_allowed) ?? list[0];
          setClaimDomainId(firstAllowed.id);
        }
      })
      .catch(() => setClaimableDomains([]));
  }, [isOpen]);

  const activePreset = presets.find((p) => p.id === presetId) ?? defaultPreset;

  function selectPreset(p: ProviderPreset) {
    setPresetId(p.id);
    setImapHost(p.imap_host);
    setImapPort(String(p.imap_port));
    setImapSec(p.imap_security);
    setSmtpHost(p.smtp_host);
    setSmtpPort(String(p.smtp_port));
    setSmtpSec(p.smtp_security);
    setServerSavesSent(p.server_saves_sent);
    setColorHex(p.default_color);
    setShowAdvanced(p.id === 'custom');
    setError(null);
    setErrorCode(null);
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setErrorCode(null);
    setLoading(true);
    try {
      await api.addAccount({
        email,
        display_name: displayName || email,
        provider_preset: presetId,
        imap_host: imapHost,
        imap_port: Number(imapPort),
        imap_security: imapSec,
        smtp_host: smtpHost,
        smtp_port: Number(smtpPort),
        smtp_security: smtpSec,
        username: username || email,
        password,
        server_saves_sent: serverSavesSent,
        color_hex: colorHex,
      });
      toast.success(t('mail:addAccount.connectedToast', { email }));
      onAdded();
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('mail:addAccount.connectFailed'));
      setErrorCode(err instanceof ApiError ? err.code || null : null);
    } finally {
      setLoading(false);
    }
  }

  const selectedClaimDomain =
    claimableDomains.find((d) => d.id === claimDomainId) ?? claimableDomains[0] ?? null;
  const normClaimLocalpart = claimLocalpart.trim().toLowerCase();
  const claimFormatValid = normClaimLocalpart === '' || isValidLocalpart(normClaimLocalpart);
  const claimIsReserved =
    normClaimLocalpart !== '' &&
    selectedClaimDomain !== null &&
    isReservedLocalpart(normClaimLocalpart, selectedClaimDomain.reserved_localparts ?? []);

  async function handleClaimSubmit(e: FormEvent) {
    e.preventDefault();
    if (!selectedClaimDomain || !isValidLocalpart(normClaimLocalpart) || claimIsReserved) return;
    setError(null);
    setErrorCode(null);
    setClaiming(true);
    try {
      const accepted = await mailserverApi.claimMailbox(
        {
          domain_id: selectedClaimDomain.id,
          localpart: normClaimLocalpart,
          display_name: claimDisplayName.trim() || undefined,
          color_hex: claimColorHex,
        },
        `claim-${crypto.randomUUID()}`,
      );
      const op = await pollMailServerOperation(accepted.status_url);
      if (op.status === 'succeeded') {
        const fullAddr = `${normClaimLocalpart}@${selectedClaimDomain.domain}`;
        toast.success(t('mail:addAccount.claim.claimedToast', { email: fullAddr }));
        onAdded();
        onOpenChange(false);
      } else if (op.status === 'failed') {
        const code = op.error_code || 'INTERNAL_ERROR';
        setErrorCode(code);
        setError(t(`common:errors.${code}`, { defaultValue: t('mail:addAccount.claim.claimFailed') }));
      } else {
        toast.info(t('mail:addAccount.claim.queuedToast'));
        onAdded();
        onOpenChange(false);
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('mail:addAccount.claim.claimFailed'));
      setErrorCode(err instanceof ApiError ? err.code || null : null);
    } finally {
      setClaiming(false);
    }
  }

  const enabledOAuth = oauthProviders.filter((p) => p.enabled);

  return (
    <Modal.Backdrop isOpen={isOpen} variant="opaque" onOpenChange={onOpenChange}>
      <Modal.Container size="lg" scroll="inside">
        <Modal.Dialog>
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>{t('mail:addAccount.title')}</Modal.Heading>
            <p className="text-xs text-muted">{t('mail:addAccount.subtitle')}</p>
          </Modal.Header>

            <Modal.Body className="space-y-4">
              {claimableDomains.length > 0 && (
                <div className="grid grid-cols-2 gap-1.5 rounded-2xl bg-default/65 p-1">
                  <button
                    type="button"
                    onClick={() => {
                      setMode('claim');
                      setError(null);
                      setErrorCode(null);
                    }}
                    className={cn(
                      'flex cursor-pointer items-center justify-center gap-1.5 rounded-xl px-3 py-2 text-xs transition-colors',
                      mode === 'claim'
                        ? 'bryfo-nav-active-pill font-semibold text-foreground'
                        : 'font-medium text-muted hover:text-foreground',
                    )}
                  >
                    <Globe className="size-3.5 text-accent" />
                    <span className="truncate">{t('mail:addAccount.claim.tabLabel')}</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setMode('connect');
                      setError(null);
                      setErrorCode(null);
                    }}
                    className={cn(
                      'flex cursor-pointer items-center justify-center gap-1.5 rounded-xl px-3 py-2 text-xs transition-colors',
                      mode === 'connect'
                        ? 'bryfo-nav-active-pill font-semibold text-foreground'
                        : 'font-medium text-muted hover:text-foreground',
                    )}
                  >
                    <span className="truncate">{t('mail:addAccount.claim.connectExistingTab')}</span>
                  </button>
                </div>
              )}

              {mode === 'claim' && selectedClaimDomain ? (
                <form id="bryfo-claim-mailbox-form" onSubmit={handleClaimSubmit} className="space-y-4">
                  <Surface variant="secondary" className="space-y-3 rounded-2xl p-3.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-xs font-semibold text-foreground">
                        {t('mail:addAccount.claim.cardTitle')}
                      </span>
                      <Chip size="sm" variant="soft" color="accent">
                        {t('mail:addAccount.claim.quotaUsage', {
                          used: selectedClaimDomain.claimed_count,
                          max: selectedClaimDomain.max_mailboxes_per_user,
                        })}
                      </Chip>
                    </div>

                    <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-5">
                      <TextField
                        isRequired
                        className="sm:col-span-3"
                        name="localpart"
                        value={claimLocalpart}
                        onChange={setClaimLocalpart}
                      >
                        <Label className="text-xs">{t('mail:addAccount.claim.localpartLabel')}</Label>
                        <Input
                          variant="primary"
                          placeholder="alice"
                          className="font-mono text-xs"
                        />
                      </TextField>

                      <Select
                        className="sm:col-span-2"
                        variant="primary"
                        value={selectedClaimDomain.id}
                        onChange={(k) => setClaimDomainId(String(k || ''))}
                      >
                        <Label className="text-xs">{t('mail:addAccount.claim.domainLabel')}</Label>
                        <Select.Trigger>
                          <Select.Value />
                          <Select.Indicator />
                        </Select.Trigger>
                        <Select.Popover>
                          <ListBox>
                            {claimableDomains.map((d) => (
                              <ListBox.Item key={d.id} id={d.id} textValue={`@${d.domain}`}>
                                <Label>@{d.domain}</Label>
                              </ListBox.Item>
                            ))}
                          </ListBox>
                        </Select.Popover>
                      </Select>
                    </div>

                    {!claimFormatValid && (
                      <p className="text-xs text-danger">{t('common:errors.INVALID_LOCALPART')}</p>
                    )}
                    {claimFormatValid && claimIsReserved && (
                      <p className="text-xs text-warning">{t('common:errors.MANAGED_MAILBOX_RESERVED')}</p>
                    )}

                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <TextField value={claimDisplayName} onChange={setClaimDisplayName}>
                        <Label className="text-xs">{t('mail:addAccount.displayNameLabel')}</Label>
                        <Input
                          variant="primary"
                          placeholder={t('mail:addAccount.displayNamePlaceholder')}
                        />
                      </TextField>
                      <div className="flex flex-col gap-1.5">
                        <Label className="text-xs">{t('mail:addAccount.colorLabel')}</Label>
                        <div className="flex h-10 items-center gap-2 rounded-xl bg-surface px-3">
                          <input
                            type="color"
                            aria-label={t('mail:addAccount.colorLabel')}
                            value={claimColorHex}
                            onChange={(e) => setClaimColorHex(e.target.value)}
                            className="size-6 cursor-pointer rounded border-0 bg-transparent"
                          />
                          <span className="font-mono text-xs text-muted">{claimColorHex}</span>
                        </div>
                      </div>
                    </div>
                  </Surface>

                  {!selectedClaimDomain.claim_allowed && selectedClaimDomain.claim_block_reason && (
                    <Alert status="warning">
                      <Alert.Indicator />
                      <Alert.Content>
                        <Alert.Description className="text-xs">
                          {t(`common:errors.${selectedClaimDomain.claim_block_reason}`, {
                            defaultValue: selectedClaimDomain.claim_block_reason,
                          })}
                        </Alert.Description>
                        {billingEnabled &&
                          (selectedClaimDomain.claim_block_reason === 'PLAN_REQUIRED' ||
                            selectedClaimDomain.claim_block_reason === 'ACCOUNT_QUOTA_EXCEEDED') && (
                            <div className="mt-2">
                              <Button
                                size="sm"
                                variant="primary"
                                onPress={() => {
                                  onOpenChange(false);
                                  if (onOpenBilling) {
                                    onOpenBilling();
                                  } else {
                                    window.location.assign('/billing');
                                  }
                                }}
                              >
                                {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                              </Button>
                            </div>
                          )}
                      </Alert.Content>
                    </Alert>
                  )}

                  {error && (
                    <Alert status="warning">
                      <Alert.Indicator />
                      <Alert.Content>
                        <Alert.Description className="text-xs">{error}</Alert.Description>
                      </Alert.Content>
                    </Alert>
                  )}
                </form>
              ) : (
                <>
              {enabledOAuth.length > 0 && (
                <Surface variant="secondary" className="rounded-2xl p-3 space-y-2">
                  <div className="text-xs font-medium text-muted">{t('mail:addAccount.oauthTitle')}</div>
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    {enabledOAuth.map((p) => {
                      const desktop = getDesktopBridge();
                      if (desktop) {
                        return (
                          <Button
                            key={p.id}
                            fullWidth
                            size="sm"
                            variant="secondary"
                            onPress={() => {
                              setError(null);
                              void api
                                .startDesktopMailOAuth(p.id)
                                .then(({ auth_url }) =>
                                  desktop.startDesktopOAuth({
                                    kind: 'mail',
                                    provider: p.id,
                                    authUrl: auth_url,
                                  }),
                                )
                                .catch((err) => {
                                  setError(
                                    err instanceof Error ? err.message : t('mail:addAccount.connectFailed'),
                                  );
                                });
                            }}
                          >
                            <ArrowUpRightFromSquare className="size-3.5" />
                            {t('mail:addAccount.connectProvider', { name: p.name })}
                          </Button>
                        );
                      }
                      return (
                        <a key={p.id} href={`/api/v1/accounts/oauth/${p.id}/start`} className="block">
                          <Button fullWidth size="sm" variant="secondary">
                            <ArrowUpRightFromSquare className="size-3.5" />
                            {t('mail:addAccount.connectProvider', { name: p.name })}
                          </Button>
                        </a>
                      );
                    })}
                  </div>
                </Surface>
              )}

              <form id="bryfo-add-account-form" onSubmit={handleSubmit} className="space-y-4">
                <div className="grid grid-cols-3 gap-2">
                  {presets.map((p) => (
                    <button
                      key={p.id}
                      type="button"
                      onClick={() => selectPreset(p)}
                      className={cn(
                        'flex cursor-pointer items-center gap-2 rounded-xl px-3 py-2 text-left text-xs transition-colors',
                        presetId === p.id
                          ? 'bryfo-nav-active-pill font-semibold text-foreground'
                          : 'bg-surface-secondary/75 text-muted ring-1 ring-inset ring-border/45 hover:bg-default/55 hover:text-foreground',
                      )}
                    >
                      <span className="size-2 shrink-0 rounded-full" style={{ backgroundColor: p.default_color }} />
                      <span className="truncate">{p.name}</span>
                    </button>
                  ))}
                </div>

                {activePreset.hint && (
                  <Alert status="accent">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description className="text-xs">{activePreset.hint}</Alert.Description>
                    </Alert.Content>
                  </Alert>
                )}

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <TextField
                    isRequired
                    className="sm:col-span-2"
                    name="email"
                    type="email"
                    value={email}
                    onChange={(val) => {
                      setEmail(val);
                      const lower = val.trim().toLowerCase();
                      const autoMap: Record<string, string> = {
                        '@gmail.com': 'gmail',
                        '@qq.com': 'qq',
                        '@foxmail.com': 'qq',
                        '@icloud.com': 'icloud',
                        '@me.com': 'icloud',
                        '@outlook.com': 'outlook',
                        '@hotmail.com': 'outlook',
                      };
                      for (const [suffix, targetId] of Object.entries(autoMap)) {
                        if (lower.endsWith(suffix) && presetId !== targetId) {
                          const matched = presets.find((p) => p.id === targetId);
                          if (matched) selectPreset(matched);
                          break;
                        }
                      }
                    }}
                  >
                    <Label className="text-xs">{t('mail:addAccount.emailLabel')}</Label>
                    <Input placeholder="name@example.com" variant="primary" />
                  </TextField>

                  <TextField name="display_name" value={displayName} onChange={setDisplayName}>
                    <Label className="text-xs">{t('mail:addAccount.displayNameLabel')}</Label>
                    <Input placeholder={t('mail:addAccount.displayNamePlaceholder')} variant="primary" />
                  </TextField>

                  <div className="flex flex-col gap-1.5">
                    <Label className="text-xs">{t('mail:addAccount.colorLabel')}</Label>
                    <div className="flex h-10 items-center gap-2 rounded-xl border border-field-border bg-field-background px-3">
                      <input
                        type="color"
                        aria-label={t('mail:addAccount.colorLabel')}
                        value={colorHex}
                        onChange={(e) => setColorHex(e.target.value)}
                        className="size-6 cursor-pointer rounded border-0 bg-transparent"
                      />
                      <span className="font-mono text-xs text-muted">{colorHex}</span>
                    </div>
                  </div>

                  <TextField
                    isRequired
                    className="sm:col-span-2"
                    name="password"
                    type="password"
                    value={password}
                    onChange={setPassword}
                  >
                    <Label className="text-xs">{t('mail:addAccount.passwordLabel')}</Label>
                    <Input className="font-mono" placeholder={t('mail:addAccount.passwordPlaceholder')} variant="primary" />
                  </TextField>
                </div>

                <Disclosure isExpanded={showAdvanced} onExpandedChange={setShowAdvanced}>
                  <Disclosure.Heading>
                    <Disclosure.Trigger className="flex items-center gap-1.5 text-xs font-medium text-muted hover:text-foreground">
                      <span>{t('mail:addAccount.advancedToggle')}</span>
                      <Disclosure.Indicator className="size-3.5" />
                    </Disclosure.Trigger>
                  </Disclosure.Heading>
                  <Disclosure.Content>
                    <Surface variant="secondary" className="mt-2.5 grid grid-cols-2 gap-2.5 rounded-2xl p-3 sm:grid-cols-6">
                      <TextField isRequired className="col-span-2 sm:col-span-3" name="imap_host" value={imapHost} onChange={setImapHost}>
                        <Label className="text-xs">{t('mail:addAccount.imapHost')}</Label>
                        <Input variant="primary" />
                      </TextField>
                      <TextField isRequired className="col-span-1" name="imap_port" value={imapPort} onChange={setImapPort}>
                        <Label className="text-xs">{t('mail:addAccount.port')}</Label>
                        <Input className="font-mono" variant="primary" />
                      </TextField>
                      <Select
                        className="col-span-1 sm:col-span-2"
                        variant="primary"
                        value={imapSec}
                        onChange={(k) => setImapSec(String(k) === 'starttls' ? 'starttls' : 'tls')}
                      >
                        <Label className="text-xs">{t('mail:addAccount.security')}</Label>
                        <Select.Trigger>
                          <Select.Value />
                          <Select.Indicator />
                        </Select.Trigger>
                        <Select.Popover>
                          <ListBox>
                            <ListBox.Item id="tls" textValue="SSL/TLS"><Label>SSL/TLS</Label></ListBox.Item>
                            <ListBox.Item id="starttls" textValue="STARTTLS"><Label>STARTTLS</Label></ListBox.Item>
                          </ListBox>
                        </Select.Popover>
                      </Select>

                      <TextField isRequired className="col-span-2 sm:col-span-3" name="smtp_host" value={smtpHost} onChange={setSmtpHost}>
                        <Label className="text-xs">{t('mail:addAccount.smtpHost')}</Label>
                        <Input variant="primary" />
                      </TextField>
                      <TextField isRequired className="col-span-1" name="smtp_port" value={smtpPort} onChange={setSmtpPort}>
                        <Label className="text-xs">{t('mail:addAccount.port')}</Label>
                        <Input className="font-mono" variant="primary" />
                      </TextField>
                      <Select
                        className="col-span-1 sm:col-span-2"
                        variant="primary"
                        value={smtpSec}
                        onChange={(k) => setSmtpSec(String(k) === 'starttls' ? 'starttls' : 'tls')}
                      >
                        <Label className="text-xs">{t('mail:addAccount.security')}</Label>
                        <Select.Trigger>
                          <Select.Value />
                          <Select.Indicator />
                        </Select.Trigger>
                        <Select.Popover>
                          <ListBox>
                            <ListBox.Item id="tls" textValue="SSL/TLS"><Label>SSL/TLS</Label></ListBox.Item>
                            <ListBox.Item id="starttls" textValue="STARTTLS"><Label>STARTTLS</Label></ListBox.Item>
                          </ListBox>
                        </Select.Popover>
                      </Select>

                      <TextField className="col-span-2 sm:col-span-6" name="username" value={username} onChange={setUsername}>
                        <Label className="text-xs">{t('mail:addAccount.usernameLabel')}</Label>
                        <Input variant="primary" />
                      </TextField>

                      <div className="col-span-2 pt-1 sm:col-span-6">
                        <Switch size="sm" isSelected={serverSavesSent} onChange={setServerSavesSent}>
                          <Switch.Content>
                            <Switch.Control>
                              <Switch.Thumb />
                            </Switch.Control>
                            <Label className="text-xs text-muted">
                              {t('mail:addAccount.serverSavesSent')}
                            </Label>
                        
                          </Switch.Content>
                        </Switch>
                      </div>
                    </Surface>
                  </Disclosure.Content>
                </Disclosure>

                {error && (
                  <Alert status={errorCode === 'ACCOUNT_QUOTA_EXCEEDED' ? 'warning' : 'danger'}>
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description>{error}</Alert.Description>
                      {billingEnabled && errorCode === 'ACCOUNT_QUOTA_EXCEEDED' && (
                        <div className="mt-2">
                          <Button
                            size="sm"
                            variant="primary"
                            onPress={() => {
                              onOpenChange(false);
                              if (onOpenBilling) {
                                onOpenBilling();
                              } else {
                                window.location.assign('/billing');
                              }
                            }}
                          >
                            {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                          </Button>
                        </div>
                      )}
                    </Alert.Content>
                  </Alert>
                )}
              </form>
                </>
              )}
            </Modal.Body>

            <Modal.Footer>
              <Button size="sm" variant="tertiary" onPress={() => onOpenChange(false)}>
                {t('common:cancel')}
              </Button>
              {mode === 'claim' && selectedClaimDomain ? (
                <Button
                  size="sm"
                  variant="primary"
                  type="submit"
                  form="bryfo-claim-mailbox-form"
                  isPending={claiming}
                  isDisabled={
                    !selectedClaimDomain.claim_allowed ||
                    !normClaimLocalpart ||
                    !claimFormatValid ||
                    claimIsReserved
                  }
                >
                  {claiming ? <Spinner size="sm" color="current" /> : <CircleCheck className="size-4" />}
                  {t('mail:addAccount.claim.submitButton')}
                </Button>
              ) : (
                <Button
                  size="sm"
                  variant="primary"
                  type="submit"
                  form="bryfo-add-account-form"
                  isPending={loading}
                >
                  {loading ? <Spinner size="sm" color="current" /> : <CircleCheck className="size-4" />}
                  {t('mail:addAccount.saveButton')}
                </Button>
              )}
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
  );
}
