import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { isPlainEnterSubmit } from '@/lib/ime';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowDownToLine,
  ArrowRightFromSquare,
  ArrowsRotateRight,
  Bell,
  Copy,
  Display,
  Fingerprint,
  Key,
  Lock,
  Shield,
  ShieldKeyhole,
  TrashBin,
} from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  CloseButton,
  Disclosure,
  Input,
  InputOTP,
  Label as HeroLabel,
  Modal,
  REGEXP_ONLY_DIGITS,
  Separator,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import { QRCodeSVG } from 'qrcode.react';
import {
  changeOwnPassword,
  enableTOTPWithRecovery,
  regenerateTOTPRecoveryCodes,
} from '@/lib/api/adminExtras';
import {
  ApiError,
  api,
  apiRequest,
  clearStepUpToken,
  getStepUpToken,
  setStepUpToken,
} from '@/lib/api/client';
import { getErrorSeverity, type ErrorSeverity } from '@/lib/api/errorFeedback';
import type { MigrationExportScope, User } from '@/lib/api/types';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import { getPasskeyCapabilities, verifyStepUpWithPasskey } from '@/lib/webauthn/passkeys';
import { PasskeyManagementCard } from '@/components/settings/PasskeyManagementCard';
import { ThemeSkinPicker, ThemeSwitcher } from '@/lib/theme';
import { commercialApi } from '@/shared/api/commercial';
import { formatLocaleDateTime, translateErrorCode } from '@/shared/i18n';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';
import { DualImpactChecklist } from '@/features/account/components/QuotaMeter';

export function InlineStepUpModal({
  isOpen,
  onClose,
  onVerified,
  user: userProp,
}: {
  isOpen: boolean;
  onClose: () => void;
  onVerified: () => void;
  user?: User | null;
}) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const cachedMe = qc.getQueryData<{ user?: User | null }>(['auth', 'me']);
  const meQuery = useQuery({
    queryKey: ['auth', 'me'],
    queryFn: api.me,
    staleTime: 30_000,
    enabled: isOpen && !userProp && !cachedMe?.user,
    retry: false,
  });
  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    staleTime: 60_000,
    enabled: isOpen,
    retry: false,
  });
  const isLocalMode =
    providersQuery.data?.deployment_mode === 'local' ||
    Boolean(getDesktopBridge()?.isLocalWorkspace);
  const effectiveUser = userProp ?? cachedMe?.user ?? meQuery.data?.user ?? null;
  const totpEnabled = Boolean(effectiveUser?.totp_enabled);
  const hasPassword = effectiveUser?.has_password !== false;
  const hasPasskeys = Boolean(effectiveUser?.has_passkeys);
  const isPasswordlessOidc = effectiveUser?.has_password === false && !totpEnabled;

  const [password, setPassword] = useState('');
  const [totpCode, setTotpCode] = useState('');
  const [error, setError] = useState<{ message: string; status: ErrorSeverity } | null>(null);
  const [reauthRequired, setReauthRequired] = useState(false);
  const [busy, setBusy] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [passkeysSupported, setPasskeysSupported] = useState(false);

  useEffect(() => {
    let active = true;
    void getPasskeyCapabilities().then((caps) => {
      if (active) setPasskeysSupported(caps.supported);
    });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    if (isOpen) {
      setPassword('');
      setTotpCode('');
      setError(null);
      setReauthRequired(false);
    }
  }, [isOpen]);

  async function handleVerifyPasskey() {
    setPasskeyBusy(true);
    setError(null);
    setReauthRequired(false);
    try {
      const ok = await verifyStepUpWithPasskey();
      if (ok) {
        toast.success(t('common:stepUp.verified'));
        onVerified();
      }
    } catch (err) {
      setError({
        message: err instanceof Error ? err.message : t('common:errors.FORBIDDEN'),
        status: getErrorSeverity(err),
      });
    } finally {
      setPasskeyBusy(false);
    }
  }

  async function handleVerify() {
    if (totpEnabled) {
      if (!totpCode.trim()) {
        setError({ message: t('settings:security.stepUpTotpRequired'), status: 'warning' });
        return;
      }
    } else if (!isPasswordlessOidc && !password.trim() && !totpCode.trim()) {
      setError({ message: t('common:errors.BAD_REQUEST'), status: 'warning' });
      return;
    }

    setBusy(true);
    setError(null);
    setReauthRequired(false);
    try {
      const payload: { password?: string; totp_code?: string } = {};
      if (hasPassword && password.trim()) {
        payload.password = password.trim();
      }
      if (totpCode.trim()) {
        payload.totp_code = totpCode.trim();
      }
      const res = await commercialApi.verifyStepUp(payload);
      setStepUpToken(res.token, res.expires_in);
      toast.success(t('common:stepUp.verified'));
      onVerified();
    } catch (err) {
      if (err instanceof ApiError && err.code === 'STEP_UP_REAUTH_REQUIRED') {
        setReauthRequired(true);
        setError({
          message: t('settings:security.stepUpOidcReauthDesc'),
          status: 'warning',
        });
      } else {
        setError({
          message: err instanceof Error ? err.message : t('common:errors.FORBIDDEN'),
          status: getErrorSeverity(err),
        });
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop
      isOpen={isOpen}
      variant="opaque"
      className="z-[100050]"
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <Modal.Container size="sm">
        <Modal.Dialog aria-label={t('common:stepUp.title')} className="space-y-4 p-5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <ShieldKeyhole className="size-5 text-accent" />
              <h3 className="text-base font-semibold">{t('common:stepUp.title')}</h3>
            </div>
            <CloseButton onPress={onClose} />
          </div>

          <p className="text-xs leading-relaxed text-muted">
            {isLocalMode
              ? t('settings:security.stepUpLocalHint', {
                  defaultValue: 'Confirm your identity to continue this sensitive action in Local Mode.',
                })
              : isPasswordlessOidc
                ? t('settings:security.stepUpOidcFreshHint')
                : t('common:stepUp.description')}
          </p>

          {error && (
            <Alert status={error.status}>
              <Alert.Indicator />
              <Alert.Content className="space-y-2">
                <Alert.Description>{error.message}</Alert.Description>
                {reauthRequired && (
                  <Button
                    size="sm"
                    variant="secondary"
                    onPress={() => window.location.assign('/api/v1/auth/oidc/start')}
                  >
                    <ArrowRightFromSquare className="size-3.5" />
                    {t('settings:security.stepUpOidcReauthButton')}
                  </Button>
                )}
              </Alert.Content>
            </Alert>
          )}

          {!isPasswordlessOidc && (
            <div className="space-y-3">
              {hasPassword && (
                <TextField type="password" value={password} onChange={setPassword}>
                  <HeroLabel className="text-xs">
                    {totpEnabled
                      ? t('settings:security.stepUpPasswordOptionalLabel')
                      : t('common:stepUp.passwordLabel')}
                  </HeroLabel>
                  <Input
                    variant="primary"
                    autoComplete="current-password"
                    onKeyDown={(e) => {
                      if (isPlainEnterSubmit(e)) {
                        e.preventDefault();
                        void handleVerify();
                      }
                    }}
                  />
                </TextField>
              )}

              <TextField value={totpCode} onChange={setTotpCode}>
                <HeroLabel className="text-xs">
                  {totpEnabled
                    ? t('settings:security.stepUpTotpLabel')
                    : t('common:stepUp.totpLabel')}
                </HeroLabel>
                <Input
                  variant="primary"
                  inputMode={totpEnabled ? 'text' : 'numeric'}
                  placeholder={
                    totpEnabled ? t('settings:security.stepUpTotpPlaceholder') : '000000'
                  }
                  onKeyDown={(e) => {
                    if (isPlainEnterSubmit(e)) {
                      e.preventDefault();
                      void handleVerify();
                    }
                  }}
                />
              </TextField>
            </div>
          )}

          {hasPasskeys && passkeysSupported && (
            <Button
              variant="secondary"
              className="w-full"
              isDisabled={busy || passkeyBusy}
              onPress={() => void handleVerifyPasskey()}
            >
              <Fingerprint className="size-4" />
              {passkeyBusy ? t('common:loading') : t('common:stepUp.verifyWithPasskey')}
            </Button>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <Button variant="secondary" onPress={onClose}>
              {t('common:cancel')}
            </Button>
            <Button variant="primary" isDisabled={busy} onPress={() => void handleVerify()}>
              {busy ? t('common:loading') : t('common:stepUp.verify')}
            </Button>
          </div>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

export interface StepUpRunnerDelegate {
  runWithStepUp: <T>(action: () => Promise<T>) => Promise<T | undefined>;
  hasStepUpProvider?: boolean;
}

const InlineStepUpDelegateContext = createContext<StepUpRunnerDelegate | null>(null);
export const InlineStepUpDelegateProvider = InlineStepUpDelegateContext.Provider;

export interface UserSessionRecord {
  session_id_hash: string;
  ip_address: string;
  last_used_ip: string;
  user_agent: string;
  login_method: string;
  created_at: string;
  last_active_at: string;
  expires_at: string;
  is_current: boolean;
}

export function summarizeUserAgent(rawUA: string | undefined | null, fallbackLabel = 'Web'): string {
  const ua = (rawUA || '').trim();
  if (!ua) return fallbackLabel;

  let client = '';
  if (/Claude/i.test(ua)) client = 'Claude';
  else if (/Cursor/i.test(ua)) client = 'Cursor';
  else if (/curl\//i.test(ua)) client = 'curl';
  else if (/Edg\//i.test(ua)) client = 'Edge';
  else if (/Brave/i.test(ua)) client = 'Brave';
  else if (/OPR\/|Opera/i.test(ua)) client = 'Opera';
  else if (/Firefox\//i.test(ua)) client = 'Firefox';
  else if (/Chrome\//i.test(ua) && !/Chromium\//i.test(ua)) client = 'Chrome';
  else if (/Chromium\//i.test(ua)) client = 'Chromium';
  else if (/Safari\//i.test(ua) && !/Chrome\//i.test(ua)) client = 'Safari';

  let os = '';
  if (/iPhone|iPad|iPod/i.test(ua)) os = 'iOS';
  else if (/Android/i.test(ua)) os = 'Android';
  else if (/Windows NT/i.test(ua)) os = 'Windows';
  else if (/Mac OS X|Macintosh/i.test(ua)) os = 'macOS';
  else if (/Linux/i.test(ua)) os = 'Linux';

  if (client && os) return `${client} · ${os}`;
  if (client) return client;
  if (os) return os;
  return ua.length > 44 ? `${ua.slice(0, 44)}…` : ua;
}

export function useInlineStepUp(
  externalStepUp?: StepUpRunnerDelegate | null,
  currentUser?: User | null,
) {
  const ctxDelegate = useContext(InlineStepUpDelegateContext);
  const globalAdminDelegate =
    typeof window !== 'undefined' && window.location.pathname.startsWith('/admin')
      ? ((window as unknown as { __BRYFO_STEP_UP_DELEGATE__?: StepUpRunnerDelegate | null })
          .__BRYFO_STEP_UP_DELEGATE__ ?? null)
      : null;

  const activeDelegate =
    externalStepUp && externalStepUp.hasStepUpProvider !== false
      ? externalStepUp
      : ctxDelegate && ctxDelegate.hasStepUpProvider !== false
        ? ctxDelegate
        : globalAdminDelegate;

  const [open, setOpen] = useState(false);
  const pendingResolversRef = useRef<Array<(ok: boolean) => void>>([]);

  useEffect(() => {
    return () => {
      const stranded = pendingResolversRef.current.splice(0);
      for (const resolve of stranded) {
        resolve(false);
      }
    };
  }, []);

  const requestStepUp = useCallback(() => {
    return new Promise<boolean>((resolve) => {
      pendingResolversRef.current.push(resolve);
      setOpen(true);
    });
  }, []);

  const handleClose = useCallback(() => {
    setOpen(false);
    const resolvers = pendingResolversRef.current.splice(0);
    for (const resolve of resolvers) {
      resolve(false);
    }
  }, []);

  const handleVerified = useCallback(() => {
    setOpen(false);
    const resolvers = pendingResolversRef.current.splice(0);
    for (const resolve of resolvers) {
      resolve(true);
    }
  }, []);

  const localRunWithStepUp = useCallback(
    async <T,>(action: () => Promise<T>): Promise<T | undefined> => {
      try {
        return await action();
      } catch (err) {
        if (err instanceof ApiError && err.code === 'STEP_UP_REQUIRED') {
          const ok = await requestStepUp();
          if (!ok) return undefined;
          return action();
        }
        throw err;
      }
    },
    [requestStepUp],
  );

  const runWithStepUp = activeDelegate ? activeDelegate.runWithStepUp : localRunWithStepUp;
  const stepUpElement = activeDelegate ? null : (
    <InlineStepUpModal
      isOpen={open}
      onClose={handleClose}
      onVerified={handleVerified}
      user={currentUser}
    />
  );

  return { runWithStepUp, stepUpElement };
}

export type SecurityPanelMode = 'full' | 'profile_security' | 'sessions_only' | 'data_danger';

interface SecuritySettingsPanelProps {
  user: User;
  onError: (msg: string | null) => void;
  mode?: SecurityPanelMode;
  hideDeleteAccount?: boolean;
}

function urlBase64ToUint8Array(base64String: string): Uint8Array<ArrayBuffer> {
  const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');
  const rawData = window.atob(base64);
  const buffer = new ArrayBuffer(rawData.length);
  const outputArray = new Uint8Array(buffer);
  for (let i = 0; i < rawData.length; ++i) {
    outputArray[i] = rawData.charCodeAt(i);
  }
  return outputArray;
}

function hasNonMainSwScript(reg?: ServiceWorkerRegistration | null): boolean {
  if (!reg) return false;
  const scriptURL =
    reg.active?.scriptURL || reg.waiting?.scriptURL || reg.installing?.scriptURL || '';
  if (!scriptURL) return false;
  return !/\/sw\.js(?:$|\?)/.test(scriptURL);
}

async function waitForActivatedServiceWorker(
  reg: ServiceWorkerRegistration,
  timeoutMs = 8000,
): Promise<ServiceWorkerRegistration> {
  if (reg.waiting) {
    try {
      reg.waiting.postMessage({ type: 'SKIP_WAITING' });
    } catch {
      // ignore postMessage errors on restricted workers
    }
  }
  if (reg.active && (!reg.active.state || reg.active.state === 'activated')) {
    return reg;
  }

  const candidate = reg.installing || reg.waiting || reg.active;
  if (candidate && typeof candidate.addEventListener === 'function') {
    await new Promise<void>((resolve) => {
      let settled = false;
      const finish = () => {
        if (settled) return;
        settled = true;
        window.clearTimeout(timer);
        candidate.removeEventListener('statechange', onStateChange);
        resolve();
      };
      const onStateChange = () => {
        if (candidate.state === 'activated' || candidate.state === 'redundant') {
          finish();
        }
      };
      const timer = window.setTimeout(finish, timeoutMs);
      if (candidate.state === 'activated') {
        finish();
        return;
      }
      candidate.addEventListener('statechange', onStateChange);
    });
  }

  if (!reg.active && navigator.serviceWorker.ready) {
    const ready = await Promise.race([
      navigator.serviceWorker.ready,
      new Promise<ServiceWorkerRegistration>((resolve) =>
        window.setTimeout(() => resolve(reg), 6000),
      ),
    ]);
    return ready || reg;
  }
  return reg;
}

async function resolvePushRegistration(
  registerIfMissing: boolean,
): Promise<ServiceWorkerRegistration | undefined> {
  let reg =
    (await navigator.serviceWorker.getRegistration('/')) ||
    (await navigator.serviceWorker.getRegistration('/sw.js')) ||
    (await navigator.serviceWorker.getRegistration());

  if (registerIfMissing && (!reg || hasNonMainSwScript(reg))) {
    reg = await navigator.serviceWorker.register('/sw.js', { scope: '/' });
  }
  if (!reg) return undefined;
  if (registerIfMissing) {
    reg = await waitForActivatedServiceWorker(reg);
  }
  return reg;
}

async function subscribePushWithRecovery(
  reg: ServiceWorkerRegistration,
  publicKey: string,
): Promise<PushSubscription> {
  const options: PushSubscriptionOptionsInit = {
    userVisibleOnly: true,
    applicationServerKey: urlBase64ToUint8Array(publicKey),
  };
  try {
    return await reg.pushManager.subscribe(options);
  } catch (err) {
    const domErr = err as { name?: string };
    if (domErr?.name === 'InvalidStateError') {
      const stale = await reg.pushManager.getSubscription();
      if (stale) {
        await stale.unsubscribe();
        return await reg.pushManager.subscribe(options);
      }
    }
    throw err;
  }
}

function classifyPushError(err: unknown): {
  key?: 'pushPermissionDenied' | 'pushServiceUnavailable' | 'pushStateMismatch' | 'pushFailed';
  detail?: string;
  rawFallback?: string;
} {
  const raw = err instanceof Error ? err.message : '';
  const name = (err as { name?: string } | null)?.name ?? '';
  if (name === 'NotAllowedError') {
    return { key: 'pushPermissionDenied' };
  }
  if (
    name === 'AbortError' ||
    /retrieving push subscription|push service|registration failed/i.test(raw)
  ) {
    return { key: 'pushServiceUnavailable', detail: raw || name || 'AbortError' };
  }
  if (name === 'InvalidStateError') {
    return { key: 'pushStateMismatch', detail: raw || name };
  }
  return raw ? { rawFallback: raw } : { key: 'pushFailed' };
}

export function SecuritySettingsPanel({
  user,
  onError,
  mode = 'full',
  hideDeleteAccount = false,
}: SecuritySettingsPanelProps) {
  const showProfileSecurity = mode === 'full' || mode === 'profile_security';
  const showSessions = mode === 'full' || mode === 'sessions_only';
  const showDataDanger = mode === 'full' || mode === 'data_danger';
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp, stepUpElement } = useInlineStepUp(undefined, user);
  const hasPassword = user.has_password !== false;
  const isPasswordlessOidc = user.has_password === false && !user.totp_enabled;

  // Change password
  const [curPassword, setCurPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [changingPwd, setChangingPwd] = useState(false);

  // TOTP & recovery codes
  const [totpSecret, setTotpSecret] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [totpCode, setTotpCode] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [regenOpen, setRegenOpen] = useState(false);
  const [regenPassword, setRegenPassword] = useState('');
  const [regenTotpCode, setRegenTotpCode] = useState('');
  const [regenerating, setRegenerating] = useState(false);

  // Web Push
  const [pushSubscribed, setPushSubscribed] = useState(false);
  const [pushBusy, setPushBusy] = useState(false);

  // Active device sessions & GDPR archive export
  const [revokingSessionHash, setRevokingSessionHash] = useState<string | null>(null);
  const [exportingScope, setExportingScope] = useState<MigrationExportScope | null>(null);
  const [includeExportCreds, setIncludeExportCreds] = useState(false);
  const [exportPassphrase, setExportPassphrase] = useState('');
  const [exportPassphraseErr, setExportPassphraseErr] = useState<string | null>(null);
  const exportingArchive = exportingScope !== null;

  const sessionsQuery = useQuery({
    queryKey: ['security', 'sessions'],
    queryFn: () => apiRequest<{ sessions: UserSessionRecord[] }>('/security/sessions'),
    enabled: showSessions,
  });

  // GDPR Account Deletion
  const [deleteModalOpen, setDeleteModalOpen] = useState(false);
  const [deleteStepUpPassword, setDeleteStepUpPassword] = useState('');
  const [deleteStepUpTotp, setDeleteStepUpTotp] = useState('');
  const [deleteStepUpOk, setDeleteStepUpOk] = useState(false);
  const [deleteVerifying, setDeleteVerifying] = useState(false);
  const [deletePasskeyBusy, setDeletePasskeyBusy] = useState(false);
  const [deletePasskeysSupported, setDeletePasskeysSupported] = useState(false);
  const [deleteReauthRequired, setDeleteReauthRequired] = useState(false);
  const [deleteConfirmation, setDeleteConfirmation] = useState('');
  const [deletingAccount, setDeletingAccount] = useState(false);
  const [deleteErr, setDeleteErr] = useState<string | null>(null);

  useEffect(() => {
    if (!showDataDanger || hideDeleteAccount) return;
    let active = true;
    void getPasskeyCapabilities().then((caps) => {
      if (active) setDeletePasskeysSupported(caps.supported);
    });
    return () => {
      active = false;
    };
  }, [showDataDanger, hideDeleteAccount]);

  useEffect(() => {
    if ('serviceWorker' in navigator && 'PushManager' in window) {
      void (async () => {
        const reg = await resolvePushRegistration(false);
        const sub = await reg?.pushManager.getSubscription();
        setPushSubscribed(!!sub);
      })().catch(() => setPushSubscribed(false));
    }
  }, []);

  async function copyText(label: string, text: string) {
    await navigator.clipboard.writeText(text);
    toast.success(`${t('common:copied')}${label}`);
  }

  async function handleChangePassword() {
    onError(null);
    if (!curPassword) {
      onError(t('settings:security.pwdCurrentRequired'));
      return;
    }
    if (newPassword.length < 8) {
      onError(t('settings:security.pwdMinLength'));
      return;
    }
    if (newPassword !== confirmPassword) {
      onError(t('settings:security.pwdMismatch'));
      return;
    }
    setChangingPwd(true);
    try {
      await changeOwnPassword({
        current_password: curPassword,
        new_password: newPassword,
      });
      setCurPassword('');
      setNewPassword('');
      setConfirmPassword('');
      void qc.invalidateQueries({ queryKey: ['security', 'sessions'] });
      toast.success(t('settings:security.pwdUpdated'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:security.pwdFailed'));
    } finally {
      setChangingPwd(false);
    }
  }

  async function handleSetupTOTP() {
    onError(null);
    try {
      const res = await api.setupTOTP();
      setTotpSecret(res);
      setTotpCode('');
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:security.setupFailed'));
    }
  }

  async function handleEnableTOTP(code?: string) {
    onError(null);
    try {
      const res = await enableTOTPWithRecovery(code ?? totpCode);
      setTotpSecret(null);
      setTotpCode('');
      if (Array.isArray(res.recovery_codes) && res.recovery_codes.length > 0) {
        setRecoveryCodes(res.recovery_codes);
      }
      await qc.invalidateQueries({ queryKey: ['auth', 'me'] });
      toast.success(t('settings:security.totpEnabledToast'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:security.totpInvalid'));
    }
  }

  async function handleDisableTOTP(code?: string) {
    onError(null);
    try {
      await api.disableTOTP(code ?? totpCode);
      setTotpCode('');
      setRecoveryCodes(null);
      await qc.invalidateQueries({ queryKey: ['auth', 'me'] });
      toast.success(t('settings:security.totpDisabledToast'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:security.totpInvalid'));
    }
  }

  async function handleRegenerateRecoveryCodes() {
    onError(null);
    const pwd = hasPassword ? regenPassword : '';
    const totp = regenTotpCode.trim() || undefined;
    if (hasPassword && !pwd.trim()) {
      onError(t('settings:security.regenPwdRequired'));
      return;
    }
    setRegenerating(true);
    try {
      let mintedStepUp = false;
      if (!getStepUpToken() && totp) {
        const stepRes = await commercialApi.verifyStepUp({
          password: pwd.trim() || undefined,
          totp_code: totp,
        });
        setStepUpToken(stepRes.token, stepRes.expires_in);
        mintedStepUp = true;
      }
      const res = await runWithStepUp(() =>
        regenerateTOTPRecoveryCodes(pwd, mintedStepUp ? undefined : totp),
      );
      if (!res) return;
      setRecoveryCodes(res.recovery_codes);
      setRegenPassword('');
      setRegenTotpCode('');
      setRegenOpen(false);
      toast.success(t('settings:security.regenSuccess'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:security.regenFailed'));
    } finally {
      setRegenerating(false);
    }
  }

  async function handleToggleWebPush(next: boolean) {
    onError(null);
    if (!window.isSecureContext || !('serviceWorker' in navigator) || !('PushManager' in window)) {
      onError(t('settings:security.pushHttpsRequired'));
      return;
    }
    setPushBusy(true);
    try {
      const reg = await resolvePushRegistration(true);
      if (!reg) {
        throw new Error(t('settings:security.pushFailed'));
      }
      const existing = await reg.pushManager.getSubscription();
      if (!next && existing) {
        await api.unsubscribePush(existing.endpoint);
        await existing.unsubscribe();
        setPushSubscribed(false);
        toast(t('settings:security.pushDisabledToast'));
      } else if (next) {
        if (!reg.active) {
          throw new Error(t('settings:security.pushSwNotActive'));
        }
        const perm = await Notification.requestPermission();
        if (perm !== 'granted') {
          onError(t('settings:security.pushPermissionDenied'));
          return;
        }
        const { public_key } = await api.getVAPIDKey();
        const sub = await subscribePushWithRecovery(reg, public_key);
        const json = sub.toJSON();
        if (!json.endpoint || !json.keys?.p256dh || !json.keys?.auth) {
          throw new Error(t('settings:security.pushIncompleteKeys'));
        }
        await api.subscribePush({
          endpoint: json.endpoint,
          keys: { p256dh: json.keys.p256dh, auth: json.keys.auth },
        });
        setPushSubscribed(true);
        toast.success(t('settings:security.pushEnabledToast'));
      }
    } catch (err) {
      const info = classifyPushError(err);
      if (info.rawFallback) {
        onError(info.rawFallback);
      } else if (info.key === 'pushPermissionDenied') {
        onError(t('settings:security.pushPermissionDenied'));
      } else if (info.key === 'pushServiceUnavailable') {
        onError(t('settings:security.pushServiceUnavailable', { detail: info.detail ?? '' }));
      } else if (info.key === 'pushStateMismatch') {
        onError(t('settings:security.pushStateMismatch', { detail: info.detail ?? '' }));
      } else {
        onError(t('settings:security.pushFailed'));
      }
    } finally {
      setPushBusy(false);
    }
  }

  async function handleRevokeSession(sessionHash: string) {
    onError(null);
    setRevokingSessionHash(sessionHash);
    try {
      const res = await runWithStepUp(() => {
        const stepUp = getStepUpToken();
        return apiRequest<{ ok: boolean }>(
          `/security/sessions/${encodeURIComponent(sessionHash)}`,
          {
            method: 'DELETE',
            headers: stepUp ? { 'X-Bryfo-Step-Up': stepUp } : undefined,
          },
        );
      });
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['security', 'sessions'] });
      toast.success(t('settings:security.sessions.revokedToast'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:security.sessions.revokeFailed'));
    } finally {
      setRevokingSessionHash(null);
    }
  }

  async function handleExportArchive(scope: MigrationExportScope = 'full') {
    onError(null);
    setExportPassphraseErr(null);
    if (includeExportCreds && exportPassphrase.length < 12) {
      setExportPassphraseErr(
        t('settings:migration.passphraseMinError', {
          defaultValue: 'Passphrase must be at least 12 characters.',
        }),
      );
      return;
    }

    const useEncryptedPost = includeExportCreds;
    const passphraseSnapshot = exportPassphrase;
    setExportingScope(scope);
    try {
      const downloaded = await runWithStepUp(async () => {
        const stepUp = getStepUpToken();
        const headers: Record<string, string> = {};
        if (stepUp) {
          headers['X-Bryfo-Step-Up'] = stepUp;
        }
        const res = useEncryptedPost
          ? await fetch('/api/v1/account/export', {
              method: 'POST',
              credentials: 'include',
              headers: {
                ...headers,
                'Content-Type': 'application/json',
              },
              body: JSON.stringify({
                scope,
                include_credentials: true,
                passphrase: passphraseSnapshot,
              }),
            })
          : await fetch(api.exportAccountArchiveUrl(scope), {
              method: 'GET',
              credentials: 'include',
              headers,
            });
        if (!res.ok) {
          let msg = `HTTP ${res.status}`;
          let code = '';
          try {
            const body = (await res.json()) as { code?: string; error?: string };
            if (body.code) code = body.code;
            if (body.error) msg = body.error;
          } catch {
            // ignore non-json error body
          }
          if (res.status === 403 && !code) {
            code = 'STEP_UP_REQUIRED';
          }
          throw new ApiError(res.status, code ? translateErrorCode(code, msg) : msg, code);
        }

        const cd = res.headers.get('Content-Disposition') || '';
        const match = /filename\*?=(?:UTF-8''|")?([^";\r\n]+)/i.exec(cd);
        const fallbackPrefix = scope === 'config_only' ? 'bryfo-config' : 'bryfo-export';
        const filename = match?.[1]
          ? decodeURIComponent(match[1].replace(/"/g, '').trim())
          : `${fallbackPrefix}-${new Date().toISOString().slice(0, 10)}.zip`;
        const blob = await res.blob();
        const blobUrl = URL.createObjectURL(blob);
        try {
          const link = document.createElement('a');
          link.href = blobUrl;
          link.download = filename.endsWith('.zip') ? filename : `${filename}.zip`;
          document.body.appendChild(link);
          link.click();
          link.remove();
        } finally {
          window.setTimeout(() => URL.revokeObjectURL(blobUrl), 1000);
        }
        return true;
      });
      if (downloaded) {
        if (useEncryptedPost) {
          setExportPassphrase('');
          setExportPassphraseErr(null);
        }
        toast.success(
          t('settings:migration.exportSuccess', {
            defaultValue: t('settings:security.exportSuccess'),
          }),
        );
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:security.exportFailed'));
    } finally {
      setExportingScope(null);
    }
  }

  function openDeleteAccountModal() {
    setDeleteStepUpPassword('');
    setDeleteStepUpTotp('');
    setDeleteStepUpOk(false);
    setDeleteReauthRequired(false);
    setDeleteConfirmation('');
    setDeleteErr(null);
    setDeleteModalOpen(true);
  }

  async function handleVerifyDeleteStepUp() {
    setDeleteErr(null);
    setDeleteReauthRequired(false);
    if (user.totp_enabled) {
      if (!deleteStepUpTotp.trim()) {
        setDeleteErr(t('settings:security.stepUpTotpRequired'));
        return;
      }
    } else if (!isPasswordlessOidc && !deleteStepUpPassword.trim() && !deleteStepUpTotp.trim()) {
      setDeleteErr(t('common:errors.BAD_REQUEST'));
      return;
    }

    setDeleteVerifying(true);
    try {
      const payload: { password?: string; totp_code?: string } = {};
      if (hasPassword && deleteStepUpPassword.trim()) {
        payload.password = deleteStepUpPassword.trim();
      }
      if (deleteStepUpTotp.trim()) {
        payload.totp_code = deleteStepUpTotp.trim();
      }
      const res = await commercialApi.verifyStepUp(payload);
      setStepUpToken(res.token, res.expires_in);
      setDeleteStepUpOk(true);
      toast.success(t('common:stepUp.verified'));
    } catch (err) {
      if (err instanceof ApiError && err.code === 'STEP_UP_REAUTH_REQUIRED') {
        setDeleteReauthRequired(true);
        setDeleteErr(t('settings:security.stepUpOidcReauthDesc'));
      } else {
        setDeleteErr(err instanceof Error ? err.message : t('common:errors.INVALID_CREDENTIALS'));
      }
    } finally {
      setDeleteVerifying(false);
    }
  }

  async function handleVerifyDeleteStepUpWithPasskey() {
    setDeleteErr(null);
    setDeleteReauthRequired(false);
    setDeletePasskeyBusy(true);
    try {
      const ok = await verifyStepUpWithPasskey();
      if (ok) {
        setDeleteStepUpOk(true);
        toast.success(t('common:stepUp.verified'));
      }
    } catch (err) {
      setDeleteErr(err instanceof Error ? err.message : t('common:errors.FORBIDDEN'));
    } finally {
      setDeletePasskeyBusy(false);
    }
  }

  const deleteConfirmMatches =
    deleteConfirmation.trim().toUpperCase() === 'DELETE' ||
    deleteConfirmation.trim().toLowerCase() === user.email.toLowerCase();

  async function handleDeleteMyAccount() {
    setDeleteErr(null);
    if (!deleteStepUpOk) {
      setDeleteErr(t('common:errors.STEP_UP_REQUIRED'));
      return;
    }
    if (!deleteConfirmMatches) {
      setDeleteErr(t('settings:security.deleteConfirmMismatch'));
      return;
    }
    setDeletingAccount(true);
    try {
      await api.deleteMyAccount(deleteConfirmation.trim());
      clearStepUpToken();
      qc.clear();
      toast.success(t('settings:security.deleteSuccess'));
      window.location.assign('/');
    } catch (err) {
      if (err instanceof ApiError && err.code === 'STEP_UP_REQUIRED') {
        setDeleteStepUpOk(false);
      }
      setDeleteErr(err instanceof Error ? err.message : t('common:errors.INTERNAL_ERROR'));
    } finally {
      setDeletingAccount(false);
    }
  }

  const activeSessions = Array.isArray(sessionsQuery.data?.sessions)
    ? sessionsQuery.data.sessions
    : [];

  return (
    <div className="space-y-4 text-xs">
      {stepUpElement}

      {/* 1. Appearance & Skins */}
      {showProfileSecurity && (
        <>
      <Surface variant="secondary" className="space-y-4 rounded-2xl p-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <Display className="size-4 text-accent" />
            <div>
              <div className="font-semibold text-foreground">{t('settings:security.appearanceTitle')}</div>
              <div className="text-muted">{t('settings:security.appearanceDesc')}</div>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <LanguageSwitcher compact />
            <ThemeSwitcher idPrefix="settings-theme" />
          </div>
        </div>
        <ThemeSkinPicker idPrefix="settings-skin" />
      </Surface>

      {/* 2. Change Password */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="flex items-center gap-2.5">
          <Lock className="size-4 text-accent" />
          <div>
            <div className="font-semibold text-foreground">{t('settings:security.passwordTitle')}</div>
            <div className="text-muted">{t('settings:security.passwordDesc')}</div>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
          <TextField type="password" value={curPassword} onChange={setCurPassword}>
            <HeroLabel className="text-xs">{t('settings:security.currentPwdLabel')}</HeroLabel>
            <Input placeholder={t('settings:security.currentPwdPlaceholder')} variant="primary" />
          </TextField>
          <TextField type="password" value={newPassword} onChange={setNewPassword}>
            <HeroLabel className="text-xs">{t('settings:security.newPwdLabel')}</HeroLabel>
            <Input placeholder={t('settings:security.newPwdPlaceholder')} variant="primary" />
          </TextField>
          <TextField type="password" value={confirmPassword} onChange={setConfirmPassword}>
            <HeroLabel className="text-xs">{t('settings:security.confirmPwdLabel')}</HeroLabel>
            <Input placeholder={t('settings:security.confirmPwdPlaceholder')} variant="primary" />
          </TextField>
        </div>

        <div className="flex justify-end">
          <Button
            size="sm"
            variant="primary"
            isPending={changingPwd}
            isDisabled={!curPassword || !newPassword || !confirmPassword}
            onPress={() => void handleChangePassword()}
          >
            {changingPwd ? <Spinner size="sm" color="current" /> : <Key className="size-3.5" />}
            {t('settings:security.updatePwdButton')}
          </Button>
        </div>
      </Surface>

      {/* 2b. Passkeys (WebAuthn passwordless login & Step-Up) */}
      <PasskeyManagementCard runWithStepUp={runWithStepUp} onError={onError} />

      {/* 3. Two-Factor Auth (TOTP 2FA) & 10 One-Time Recovery Codes */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2.5">
            <Shield className="size-4 text-success" />
            <div>
              <div className="font-semibold text-foreground">{t('settings:security.totpTitle')}</div>
              <div className="text-muted">{t('settings:security.totpDesc')}</div>
            </div>
          </div>
          <Chip size="sm" variant="soft" color={user.totp_enabled ? 'success' : 'default'}>
            {user.totp_enabled ? t('settings:security.totpEnabled') : t('settings:security.totpDisabled')}
          </Chip>
        </div>

        {!user.totp_enabled && !totpSecret && (
          <Button size="sm" variant="primary" onPress={() => void handleSetupTOTP()}>
            {t('settings:security.setupButton')}
          </Button>
        )}

        {!user.totp_enabled && totpSecret && (
          <div className="space-y-3 rounded-xl border border-border bg-surface p-3.5">
            {totpSecret.otpauth_url && (
              <div className="flex flex-col items-center gap-2 rounded-xl border border-border/70 bg-default/30 p-3">
                <div className="rounded-xl bg-white p-2 shadow-xs">
                  <QRCodeSVG value={totpSecret.otpauth_url} size={156} level="M" includeMargin />
                </div>
                <span className="text-[11px] text-muted">
                  {t('settings:security.scanQrHint', {
                    defaultValue: 'Scan with your authenticator app or copy the secret key below',
                  })}
                </span>
              </div>
            )}
            <div>
              <div className="mb-1 text-muted">{t('settings:security.manualSecretLabel')}</div>
              <div className="flex items-center justify-between gap-2 rounded-xl bg-default/60 px-3 py-2 font-mono text-xs text-success">
                <span className="break-all">{totpSecret.secret}</span>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('settings:security.copySecretAria')}
                  onPress={() => void copyText(t('settings:security.copySecretLabel'), totpSecret.secret)}
                >
                  <Copy className="size-3.5" />
                </Button>
              </div>
            </div>
            <div>
              <div className="mb-1 text-muted">{t('settings:security.otpauthUriLabel')}</div>
              <div className="break-all rounded-xl bg-default/60 px-3 py-2 font-mono text-[11px] text-muted">
                {totpSecret.otpauth_url}
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-3 pt-1">
              <InputOTP
                maxLength={6}
                pattern={REGEXP_ONLY_DIGITS}
                value={totpCode}
                variant="secondary"
                onChange={setTotpCode}
                onComplete={(val) => void handleEnableTOTP(val)}
              >
                <InputOTP.Group>
                  <InputOTP.Slot index={0} />
                  <InputOTP.Slot index={1} />
                  <InputOTP.Slot index={2} />
                </InputOTP.Group>
                <InputOTP.Separator />
                <InputOTP.Group>
                  <InputOTP.Slot index={3} />
                  <InputOTP.Slot index={4} />
                  <InputOTP.Slot index={5} />
                </InputOTP.Group>
              </InputOTP>
              <Button
                size="sm"
                variant="primary"
                isDisabled={totpCode.length < 6}
                onPress={() => void handleEnableTOTP()}
              >
                {t('settings:security.verifyAndEnable')}
              </Button>
            </div>
          </div>
        )}

        {recoveryCodes && recoveryCodes.length > 0 && (
          <Alert status="warning">
            <Alert.Indicator />
            <Alert.Content className="w-full space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <Alert.Title>{t('settings:security.recoveryTitle', { count: recoveryCodes.length })}</Alert.Title>
                  <Alert.Description>{t('settings:security.recoveryDesc')}</Alert.Description>
                </div>
                <Button
                  size="sm"
                  variant="secondary"
                  onPress={() => void copyText(t('settings:security.copyAllRecoveryLabel'), recoveryCodes.join('\n'))}
                >
                  <Copy className="size-3.5" />
                  {t('settings:security.copyAllRecovery')}
                </Button>
              </div>

              <div className="grid grid-cols-2 gap-1.5 sm:grid-cols-5">
                {recoveryCodes.map((code, i) => (
                  <div
                    key={`${code}-${i}`}
                    className="rounded-lg border border-border bg-surface px-2.5 py-1.5 text-center font-mono text-[11px] font-semibold text-foreground"
                  >
                    {code}
                  </div>
                ))}
              </div>
            </Alert.Content>
          </Alert>
        )}

        {user.totp_enabled && (
          <div className="space-y-3">
            <Disclosure isExpanded={regenOpen} onExpandedChange={setRegenOpen}>
              <Disclosure.Heading>
                <Button slot="trigger" size="sm" variant="secondary">
                  <ArrowsRotateRight className="size-3.5" />
                  {t('settings:security.regenDisclosure')}
                  <Disclosure.Indicator />
                </Button>
              </Disclosure.Heading>
              <Disclosure.Content>
                <Disclosure.Body className="mt-2 rounded-xl border border-border bg-surface p-3 space-y-2.5">
                  <p className="text-[11px] text-muted">
                    {hasPassword
                      ? t('settings:security.regenDesc')
                      : t('settings:security.regenDescOidc')}
                  </p>
                  <div className="flex flex-wrap items-end gap-2">
                    {hasPassword && (
                      <TextField
                        className="min-w-[180px] flex-1"
                        type="password"
                        value={regenPassword}
                        onChange={setRegenPassword}
                      >
                        <HeroLabel className="text-xs">{t('settings:security.regenPwdLabel')}</HeroLabel>
                        <Input placeholder={t('settings:security.regenPwdPlaceholder')} variant="secondary" />
                      </TextField>
                    )}
                    <TextField
                      className="min-w-[180px] flex-1"
                      value={regenTotpCode}
                      onChange={setRegenTotpCode}
                    >
                      <HeroLabel className="text-xs">{t('settings:security.regenTotpLabel')}</HeroLabel>
                      <Input
                        placeholder={t('settings:security.regenTotpPlaceholder')}
                        variant="secondary"
                      />
                    </TextField>
                    <Button
                      size="sm"
                      variant="primary"
                      className="h-9"
                      isPending={regenerating}
                      isDisabled={regenerating || (hasPassword && !regenPassword)}
                      onPress={() => void handleRegenerateRecoveryCodes()}
                    >
                      {regenerating ? <Spinner size="sm" color="current" /> : <Key className="size-3.5" />}
                      {t('settings:security.regenConfirmButton')}
                    </Button>
                  </div>
                </Disclosure.Body>
              </Disclosure.Content>
            </Disclosure>

            <Separator />

            <div className="space-y-1.5">
              <div className="text-[11px] text-muted">{t('settings:security.disablePrompt')}</div>
              <div className="flex flex-wrap items-center gap-3">
                <InputOTP
                  maxLength={6}
                  pattern={REGEXP_ONLY_DIGITS}
                  value={totpCode}
                  variant="primary"
                  onChange={setTotpCode}
                >
                  <InputOTP.Group>
                    <InputOTP.Slot index={0} />
                    <InputOTP.Slot index={1} />
                    <InputOTP.Slot index={2} />
                  </InputOTP.Group>
                  <InputOTP.Separator />
                  <InputOTP.Group>
                    <InputOTP.Slot index={3} />
                    <InputOTP.Slot index={4} />
                    <InputOTP.Slot index={5} />
                  </InputOTP.Group>
                </InputOTP>
                <Button
                  size="sm"
                  variant="danger-soft"
                  isDisabled={totpCode.length < 6}
                  onPress={() => void handleDisableTOTP()}
                >
                  {t('settings:security.disableButton')}
                </Button>
              </div>
            </div>
          </div>
        )}
      </Surface>
        </>
      )}

      {/* 4. Active Login Devices & Sessions */}
      {showSessions && (
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2.5">
            <Display className="size-4 text-accent" />
            <div>
              <div className="font-semibold text-foreground">
                {t('settings:security.sessions.title')}
              </div>
              <div className="text-muted">{t('settings:security.sessions.desc')}</div>
            </div>
          </div>
          <Button
            size="sm"
            variant="secondary"
            isDisabled={sessionsQuery.isFetching}
            onPress={() => void sessionsQuery.refetch()}
          >
            <ArrowsRotateRight className="size-3.5" />
            {t('common:refresh')}
          </Button>
        </div>

        {sessionsQuery.isLoading ? (
          <div className="flex items-center gap-2 py-3 text-muted">
            <Spinner size="sm" />
            <span>{t('common:loading')}</span>
          </div>
        ) : activeSessions.length === 0 ? (
          <div className="rounded-xl bg-surface px-3 py-2.5 text-muted">
            {t('settings:security.sessions.empty')}
          </div>
        ) : (
          <div className="divide-y divide-border/45 overflow-hidden rounded-xl bg-surface">
            {activeSessions.map((sess) => {
              const deviceSummary = summarizeUserAgent(
                sess.user_agent,
                t('settings:security.sessions.unknownDevice'),
              );
              const ipDisplay = sess.last_used_ip || sess.ip_address || '—';
              const methodLabel =
                sess.login_method === 'oidc'
                  ? t('settings:security.sessions.methodOidc')
                  : sess.login_method === 'passkey'
                    ? t('settings:security.methodPasskey', { defaultValue: 'Passkey' })
                    : sess.login_method === 'local_boot'
                      ? t('settings:security.methodLocal', { defaultValue: 'Local session' })
                      : t('settings:security.sessions.methodPassword');

              return (
                <div
                  key={sess.session_id_hash}
                  className="flex flex-wrap items-center justify-between gap-2.5 px-3.5 py-2.5"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span
                        className="font-medium text-foreground"
                        title={sess.user_agent || undefined}
                      >
                        {deviceSummary}
                      </span>
                      {sess.is_current && (
                        <Chip size="sm" color="success" variant="soft">
                          {t('settings:security.sessions.currentBadge')}
                        </Chip>
                      )}
                      <Chip size="sm" variant="soft">
                        {methodLabel}
                      </Chip>
                    </div>
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-muted">
                      <span className="font-mono">
                        {t('settings:security.sessions.ipLabel', { ip: ipDisplay })}
                      </span>
                      <span>·</span>
                      <span>
                        {t('settings:security.sessions.lastActive', {
                          time: formatLocaleDateTime(sess.last_active_at),
                        })}
                      </span>
                      <span>·</span>
                      <span>
                        {t('settings:security.sessions.createdAt', {
                          time: formatLocaleDateTime(sess.created_at),
                        })}
                      </span>
                    </div>
                  </div>

                  {!sess.is_current && (
                    <Button
                      size="sm"
                      variant="danger-soft"
                      isPending={revokingSessionHash === sess.session_id_hash}
                      onPress={() => void handleRevokeSession(sess.session_id_hash)}
                    >
                      <ArrowRightFromSquare className="size-3.5" />
                      {t('settings:security.sessions.revokeButton')}
                    </Button>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </Surface>
      )}

      {/* 5. Browser Web Push Subscription */}
      {showProfileSecurity && (
      <Surface variant="secondary" className="flex items-center justify-between gap-3 rounded-2xl p-4">
        <div className="flex items-center gap-2.5">
          <Bell className="size-4 text-accent" />
          <div>
            <div className="font-semibold text-foreground">{t('settings:security.pushTitle')}</div>
            <div className="text-muted">{t('settings:security.pushDesc')}</div>
          </div>
        </div>
        <Switch
          aria-label={t('settings:security.pushAria')}
          isDisabled={pushBusy}
          isSelected={pushSubscribed}
          onChange={(next) => void handleToggleWebPush(next)}
        >
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
          </Switch.Content>
        </Switch>
      </Surface>
      )}

      {/* 6. GDPR Export All Mail Data & Permanent Account Deletion (Step-Up Protected) */}
      {showDataDanger && (
        <>
      <Surface variant="secondary" className="divide-y divide-border/45 rounded-2xl px-4">
        <div className="space-y-3 py-4">
          <div className="flex items-start gap-2.5">
            <ArrowDownToLine className="mt-0.5 size-4 shrink-0 text-accent" />
            <div className="min-w-0 space-y-1">
              <div className="font-semibold text-foreground">
                {t('settings:migration.exportTitle', {
                  defaultValue: t('settings:security.exportTitle'),
                })}
              </div>
              <div className="text-xs leading-relaxed text-muted">
                {t('settings:migration.exportDesc', {
                  defaultValue: t('settings:security.exportDesc'),
                })}
              </div>
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border/45 bg-surface px-3 py-2.5">
            <div className="flex min-w-0 items-start gap-2">
              <Lock className="mt-0.5 size-3.5 shrink-0 text-muted" />
              <div className="min-w-0">
                <div className="text-xs font-medium text-foreground">
                  {t('settings:migration.includeCredsLabel', {
                    defaultValue: 'Encrypt mailbox & AI credentials with a temporary passphrase',
                  })}
                </div>
                <div className="text-[11px] leading-relaxed text-muted">
                  {t('settings:migration.includeCredsHint', {
                    defaultValue:
                      'Allows restoring accounts without re-entering passwords or API keys. Passphrase is never stored.',
                  })}
                </div>
              </div>
            </div>
            <Switch
              aria-label={t('settings:migration.includeCredsLabel', {
                defaultValue: 'Encrypt mailbox & AI credentials with a temporary passphrase',
              })}
              isDisabled={exportingArchive}
              isSelected={includeExportCreds}
              onChange={(next) => {
                setIncludeExportCreds(next);
                setExportPassphraseErr(null);
                if (!next) {
                  setExportPassphrase('');
                }
              }}
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
              </Switch.Content>
            </Switch>
          </div>

          {includeExportCreds && (
            <TextField
              type="password"
              value={exportPassphrase}
              isInvalid={Boolean(exportPassphraseErr)}
              onChange={(val) => {
                setExportPassphrase(val);
                if (exportPassphraseErr && val.length >= 12) {
                  setExportPassphraseErr(null);
                }
              }}
            >
              <HeroLabel className="text-xs font-medium text-foreground">
                {t('settings:migration.passphraseLabel', {
                  defaultValue: 'Temporary Encryption Passphrase',
                })}
              </HeroLabel>
              <Input
                variant="primary"
                autoComplete="new-password"
                disabled={exportingArchive}
                placeholder={t('settings:migration.passphrasePlaceholder', {
                  defaultValue: 'At least 12 characters',
                })}
                onKeyDown={(e) => {
                  if (isPlainEnterSubmit(e) && !exportingArchive) {
                    e.preventDefault();
                    void handleExportArchive('full');
                  }
                }}
              />
              {exportPassphraseErr && (
                <p className="text-[11px] text-danger">{exportPassphraseErr}</p>
              )}
            </TextField>
          )}

          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <div className="flex flex-col justify-between gap-2.5 rounded-xl border border-border/45 bg-surface p-3">
              <div className="space-y-0.5">
                <div className="text-xs font-semibold text-foreground">
                  {t('settings:migration.scopeConfigLabel', {
                    defaultValue: 'Config Bundle (Lightweight)',
                  })}
                </div>
                <div className="text-[11px] leading-relaxed text-muted">
                  {t('settings:migration.scopeConfigDesc', {
                    defaultValue: 'Accounts, rules, labels, templates, contacts & privacy settings.',
                  })}
                </div>
              </div>
              <Button
                size="sm"
                variant="secondary"
                className="self-start"
                isPending={exportingScope === 'config_only'}
                isDisabled={exportingArchive}
                onPress={() => void handleExportArchive('config_only')}
              >
                {exportingScope === 'config_only' ? (
                  <Spinner size="sm" color="current" />
                ) : (
                  <ArrowDownToLine className="size-3.5" />
                )}
                {exportingScope === 'config_only'
                  ? t('settings:migration.exportingBtn', { defaultValue: 'Exporting...' })
                  : t('settings:migration.exportConfigBtn', {
                      defaultValue: 'Export Config Bundle',
                    })}
              </Button>
            </div>

            <div className="flex flex-col justify-between gap-2.5 rounded-xl border border-border/45 bg-surface p-3">
              <div className="space-y-0.5">
                <div className="text-xs font-semibold text-foreground">
                  {t('settings:migration.scopeFullLabel', {
                    defaultValue: 'Full Archive (With Mail)',
                  })}
                </div>
                <div className="text-[11px] leading-relaxed text-muted">
                  {t('settings:migration.scopeFullDesc', {
                    defaultValue: 'Complete config bundle plus cached messages and attachments.',
                  })}
                </div>
              </div>
              <Button
                size="sm"
                variant="secondary"
                className="self-start"
                isPending={exportingScope === 'full'}
                isDisabled={exportingArchive}
                onPress={() => void handleExportArchive('full')}
              >
                {exportingScope === 'full' ? (
                  <Spinner size="sm" color="current" />
                ) : (
                  <ArrowDownToLine className="size-3.5" />
                )}
                {exportingScope === 'full'
                  ? t('settings:migration.exportingBtn', { defaultValue: 'Exporting...' })
                  : t('settings:migration.exportFullBtn', {
                      defaultValue: 'Export Full Archive',
                    })}
              </Button>
            </div>
          </div>
        </div>

        {!hideDeleteAccount && (
          <div className="flex flex-wrap items-center justify-between gap-3 py-4">
            <div className="flex items-start gap-2.5">
              <TrashBin className="mt-0.5 size-4 shrink-0 text-danger" />
              <div>
                <div className="font-semibold text-danger">{t('settings:security.dangerTitle')}</div>
                <div className="leading-relaxed text-muted">{t('settings:security.dangerDesc')}</div>
              </div>
            </div>
            <Button size="sm" variant="danger-soft" onPress={openDeleteAccountModal}>
              <TrashBin className="size-3.5" />
              {t('settings:security.deleteButton')}
            </Button>
          </div>
        )}
      </Surface>

      {/* Permanent Account Deletion Modal */}
      {!hideDeleteAccount && (
        <Modal.Backdrop
          isOpen={deleteModalOpen}
          variant="opaque"
          onOpenChange={(open) => {
            if (!open) setDeleteModalOpen(false);
          }}
        >
          <Modal.Container size="sm">
            <Modal.Dialog aria-label={t('settings:security.deleteModalTitle')} className="space-y-4 p-5">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <TrashBin className="size-4 text-danger" />
                  <h3 className="text-sm font-semibold text-danger">
                    {t('settings:security.deleteModalTitle')}
                  </h3>
                </div>
                <CloseButton onPress={() => setDeleteModalOpen(false)} />
              </div>

              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs">
                    {t('settings:security.deleteModalWarn')}
                  </Alert.Description>
                </Alert.Content>
              </Alert>

              <DualImpactChecklist
                deletedTitle={t('settings:security.deleteImpact.deletedTitle')}
                deletedItems={[
                  t('settings:security.deleteImpact.deletedAccount'),
                  t('settings:security.deleteImpact.deletedCache'),
                  t('settings:security.deleteImpact.deletedAiAndTokens'),
                ]}
                keptTitle={t('settings:security.deleteImpact.keptTitle')}
                keptItems={[
                  t('settings:security.deleteImpact.keptRemoteMail'),
                  t('settings:security.deleteImpact.keptRemoteFolders'),
                ]}
              />

              {deleteErr && (
                <Alert status="warning">
                  <Alert.Indicator />
                  <Alert.Content className="space-y-2">
                    <Alert.Description className="text-xs">{deleteErr}</Alert.Description>
                    {deleteReauthRequired && (
                      <Button
                        size="sm"
                        variant="secondary"
                        onPress={() => window.location.assign('/api/v1/auth/oidc/start')}
                      >
                        <ArrowRightFromSquare className="size-3.5" />
                        {t('settings:security.stepUpOidcReauthButton')}
                      </Button>
                    )}
                  </Alert.Content>
                </Alert>
              )}

              {!deleteStepUpOk ? (
                <div className="space-y-3 rounded-xl border border-border bg-default/30 p-3 text-xs">
                  <div className="font-medium text-foreground">
                    {isPasswordlessOidc
                      ? t('settings:security.deleteStepUpOidcPrompt')
                      : !hasPassword && user.totp_enabled
                        ? t('settings:security.deleteStepUpTotpPrompt')
                        : t('settings:security.deleteStepUpPrompt')}
                  </div>
                  {isPasswordlessOidc ? (
                    <p className="leading-relaxed text-muted">
                      {t('settings:security.stepUpOidcFreshHint')}
                    </p>
                  ) : (
                    <>
                      {hasPassword && (
                        <TextField
                          type="password"
                          value={deleteStepUpPassword}
                          onChange={setDeleteStepUpPassword}
                        >
                          <HeroLabel className="text-xs">
                            {user.totp_enabled
                              ? t('settings:security.stepUpPasswordOptionalLabel')
                              : t('common:stepUp.passwordLabel')}
                          </HeroLabel>
                          <Input variant="primary" autoComplete="current-password" />
                        </TextField>
                      )}
                      <TextField value={deleteStepUpTotp} onChange={setDeleteStepUpTotp}>
                        <HeroLabel className="text-xs">
                          {user.totp_enabled
                            ? t('settings:security.stepUpTotpLabel')
                            : t('common:stepUp.totpLabel')}
                        </HeroLabel>
                        <Input
                          variant="primary"
                          inputMode={user.totp_enabled ? 'text' : 'numeric'}
                          placeholder={
                            user.totp_enabled
                              ? t('settings:security.stepUpTotpPlaceholder')
                              : '000000'
                          }
                        />
                      </TextField>
                    </>
                  )}
                  {user.has_passkeys && deletePasskeysSupported && (
                    <Button
                      fullWidth
                      size="sm"
                      variant="secondary"
                      isPending={deletePasskeyBusy}
                      isDisabled={deleteVerifying || deletePasskeyBusy}
                      onPress={() => void handleVerifyDeleteStepUpWithPasskey()}
                    >
                      <Fingerprint className="size-4" />
                      {t('settings:security.passkeyStepUpBtn', {
                        defaultValue: 'Verify with Passkey',
                      })}
                    </Button>
                  )}
                  <Button
                    fullWidth
                    size="sm"
                    variant="primary"
                    isPending={deleteVerifying}
                    isDisabled={deleteVerifying || deletePasskeyBusy}
                    onPress={() => void handleVerifyDeleteStepUp()}
                  >
                    {t('common:stepUp.verify')}
                  </Button>
                </div>
              ) : (
                <Alert status="success">
                  <Alert.Indicator />
                  <Alert.Content>
                    <Alert.Description className="text-xs">
                      {t('settings:security.deleteStepUpVerified')}
                    </Alert.Description>
                  </Alert.Content>
                </Alert>
              )}

              <TextField value={deleteConfirmation} onChange={setDeleteConfirmation}>
                <HeroLabel className="text-xs">
                  {t('settings:security.deleteConfirmLabel', { email: user.email })}
                </HeroLabel>
                <Input
                  variant="primary"
                  placeholder={t('settings:security.deleteConfirmPlaceholder')}
                  className="font-mono"
                />
              </TextField>

              <div className="flex justify-end gap-2 pt-1">
                <Button size="sm" variant="secondary" onPress={() => setDeleteModalOpen(false)}>
                  {t('common:cancel')}
                </Button>
                <Button
                  size="sm"
                  variant="danger"
                  isPending={deletingAccount}
                  isDisabled={!deleteStepUpOk || !deleteConfirmMatches}
                  onPress={() => void handleDeleteMyAccount()}
                >
                  {t('settings:security.deleteExecuteButton')}
                </Button>
              </div>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      )}
        </>
      )}
    </div>
  );
}
