import { useCallback, useContext, useEffect, useRef, useState } from 'react';
import { QueryClientContext } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowRightFromSquare, Fingerprint, ShieldKeyhole } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  CloseButton,
  Input,
  Label,
  Modal,
  TextField,
  toast,
} from '@heroui/react';
import {
  InlineStepUpDelegateProvider,
  type StepUpRunnerDelegate,
} from '@/components/settings/SecuritySettingsPanel';
import {
  StepUpContext,
  useStepUp,
  type StepUpContextValue,
} from '@/lib/api/adminExtras';
import { ApiError, setStepUpToken } from '@/lib/api/client';
import { isPlainEnterSubmit } from '@/lib/ime';
import { getErrorSeverity, type ErrorSeverity } from '@/lib/api/errorFeedback';
import type { User } from '@/lib/api/types';
import { getPasskeyCapabilities, verifyStepUpWithPasskey } from '@/lib/webauthn/passkeys';
import { commercialApi } from '@/shared/api/commercial';

export { StepUpContext, useStepUp, type StepUpContextValue };

type StepUpUser = User & { has_password?: boolean };

let activeProviderCount = 0;
export let hasStepUpProvider = false;

export function StepUpProvider({
  children,
  currentUser,
}: {
  children: React.ReactNode;
  currentUser?: StepUpUser;
}) {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useContext(QueryClientContext);
  const [open, setOpen] = useState(false);
  const [password, setPassword] = useState('');
  const [totpCode, setTotpCode] = useState('');
  const [error, setError] = useState<{ message: string; status: ErrorSeverity } | null>(null);
  const [reauthRequired, setReauthRequired] = useState(false);
  const [busy, setBusy] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [passkeysSupported, setPasskeysSupported] = useState(false);

  const pendingResolversRef = useRef<Array<(ok: boolean) => void>>([]);

  const cachedMe = qc?.getQueryData<{ user?: StepUpUser }>(['auth', 'me'])?.user;
  const user = currentUser ?? cachedMe;
  const totpEnabled = Boolean(user?.totp_enabled);
  const hasPassword = user?.has_password !== false;
  const hasPasskeys = Boolean(user?.has_passkeys);
  const isPureOidcNoTotp = !totpEnabled && user?.has_password === false;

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
    activeProviderCount += 1;
    hasStepUpProvider = activeProviderCount > 0;
    return () => {
      activeProviderCount = Math.max(0, activeProviderCount - 1);
      hasStepUpProvider = activeProviderCount > 0;
      const stranded = pendingResolversRef.current.splice(0);
      for (const resolve of stranded) {
        resolve(false);
      }
    };
  }, []);

  const requestStepUp = useCallback(() => {
    return new Promise<boolean>((resolve) => {
      const wasIdle = pendingResolversRef.current.length === 0;
      pendingResolversRef.current.push(resolve);
      if (wasIdle) {
        setPassword('');
        setTotpCode('');
        setError(null);
        setReauthRequired(false);
      }
      setOpen(true);
    });
  }, []);

  const closeModal = useCallback((verified: boolean) => {
    setOpen(false);
    const resolvers = pendingResolversRef.current.splice(0);
    for (const resolve of resolvers) {
      resolve(verified);
    }
  }, []);

  const handleVerifyWithPasskey = useCallback(async () => {
    setPasskeyBusy(true);
    setError(null);
    setReauthRequired(false);
    try {
      const ok = await verifyStepUpWithPasskey();
      if (ok) {
        toast.success(t('common:stepUp.verified'));
        closeModal(true);
      }
    } catch (err) {
      setError({
        message: err instanceof Error ? err.message : t('common:errors.FORBIDDEN'),
        status: getErrorSeverity(err),
      });
    } finally {
      setPasskeyBusy(false);
    }
  }, [t, closeModal]);

  const handleVerify = useCallback(async () => {
    if (totpEnabled) {
      if (!totpCode.trim()) {
        setError({
          message: t('admin:stepUp.totpRequiredError'),
          status: 'warning',
        });
        return;
      }
    } else if (!isPureOidcNoTotp && !password.trim() && !totpCode.trim()) {
      setError({ message: t('common:errors.BAD_REQUEST'), status: 'warning' });
      return;
    }

    setBusy(true);
    setError(null);
    setReauthRequired(false);
    try {
      const payload = isPureOidcNoTotp
        ? {}
        : {
            password: hasPassword && password.trim() ? password.trim() : undefined,
            totp_code: totpCode.trim() || undefined,
          };
      const res = await commercialApi.verifyStepUp(payload);
      setStepUpToken(res.token, res.expires_in);
      toast.success(t('common:stepUp.verified'));
      closeModal(true);
    } catch (err) {
      if (err instanceof ApiError && err.code === 'STEP_UP_REAUTH_REQUIRED') {
        setReauthRequired(true);
        setError({
          message: t('admin:stepUp.reauthRequiredDesc'),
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
  }, [totpEnabled, isPureOidcNoTotp, hasPassword, password, totpCode, t, closeModal]);

  const runWithStepUp = useCallback(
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

  useEffect(() => {
    const win = window as unknown as { __BRYFO_STEP_UP_DELEGATE__?: StepUpRunnerDelegate | null };
    win.__BRYFO_STEP_UP_DELEGATE__ = { hasStepUpProvider: true, runWithStepUp };
    return () => {
      win.__BRYFO_STEP_UP_DELEGATE__ = null;
    };
  }, [runWithStepUp]);

  return (
    <StepUpContext.Provider value={{ hasStepUpProvider: true, runWithStepUp }}>
      <InlineStepUpDelegateProvider value={{ hasStepUpProvider: true, runWithStepUp }}>
        {children}
      </InlineStepUpDelegateProvider>

      <Modal.Backdrop
        isOpen={open}
        variant="opaque"
        className="z-[100050]"
        onOpenChange={(isOpen) => {
          if (!isOpen) closeModal(false);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog aria-label={t('common:stepUp.title')} className="space-y-4 p-5">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <ShieldKeyhole className="size-5 text-accent" />
                <h3 className="text-base font-semibold">{t('common:stepUp.title')}</h3>
              </div>
              <CloseButton onPress={() => closeModal(false)} />
            </div>

            <p className="text-xs leading-relaxed text-muted">
              {totpEnabled
                ? t('admin:stepUp.totpRequiredHint')
                : isPureOidcNoTotp
                  ? t('admin:stepUp.ssoSessionHint')
                  : t('common:stepUp.description')}
            </p>

            {error && (
              <Alert status={error.status}>
                <Alert.Indicator />
                <Alert.Content className="space-y-2">
                  <Alert.Description className="text-xs leading-relaxed">
                    {error.message}
                  </Alert.Description>
                  {reauthRequired && (
                    <div>
                      <Button
                        size="sm"
                        variant="primary"
                        onPress={() => window.location.assign('/api/v1/auth/oidc/start')}
                      >
                        <ArrowRightFromSquare className="size-3.5" />
                        {t('admin:stepUp.reauthSsoButton')}
                      </Button>
                    </div>
                  )}
                </Alert.Content>
              </Alert>
            )}

            {isPureOidcNoTotp ? (
              <div className="rounded-xl border border-border bg-default/40 px-3 py-2.5 text-xs text-foreground">
                {t('admin:stepUp.ssoVerifyPrompt')}
              </div>
            ) : (
              <div className="space-y-3">
                {totpEnabled ? (
                  <>
                    <TextField value={totpCode} onChange={setTotpCode}>
                      <Label className="text-xs">{t('admin:stepUp.totpRequiredLabel')}</Label>
                      <Input
                        variant="primary"
                        autoComplete="one-time-code"
                        placeholder="000000"
                        onKeyDown={(e) => {
                          if (isPlainEnterSubmit(e)) {
                            e.preventDefault();
                            void handleVerify();
                          }
                        }}
                      />
                    </TextField>
                    {hasPassword && (
                      <TextField type="password" value={password} onChange={setPassword}>
                        <Label className="text-xs">{t('admin:stepUp.optionalPasswordLabel')}</Label>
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
                  </>
                ) : (
                  <>
                    <TextField type="password" value={password} onChange={setPassword}>
                      <Label className="text-xs">{t('common:stepUp.passwordLabel')}</Label>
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

                    <TextField value={totpCode} onChange={setTotpCode}>
                      <Label className="text-xs">{t('common:stepUp.totpLabel')}</Label>
                      <Input
                        variant="primary"
                        autoComplete="one-time-code"
                        placeholder="000000"
                        onKeyDown={(e) => {
                          if (isPlainEnterSubmit(e)) {
                            e.preventDefault();
                            void handleVerify();
                          }
                        }}
                      />
                    </TextField>
                  </>
                )}
              </div>
            )}

            {hasPasskeys && passkeysSupported && (
              <Button
                variant="secondary"
                className="w-full"
                isDisabled={busy || passkeyBusy}
                onPress={() => void handleVerifyWithPasskey()}
              >
                <Fingerprint className="size-4" />
                {passkeyBusy ? t('common:loading') : t('common:stepUp.verifyWithPasskey')}
              </Button>
            )}

            <div className="flex justify-end gap-2 pt-2">
              <Button variant="secondary" onPress={() => closeModal(false)}>
                {t('common:cancel')}
              </Button>
              <Button variant="primary" isDisabled={busy} onPress={() => void handleVerify()}>
                {busy
                  ? t('common:loading')
                  : isPureOidcNoTotp
                    ? t('admin:stepUp.ssoConfirmButton')
                    : t('common:stepUp.verify')}
              </Button>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </StepUpContext.Provider>
  );
}
