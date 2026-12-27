import { useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronLeft, Fingerprint } from '@gravity-ui/icons';
import { Turnstile, type TurnstileInstance } from '@marsidev/react-turnstile';
import { Alert, Button, Card, Checkbox, Input, Label, Tabs, TextField, toast } from '@heroui/react';
import { api, ApiError } from '@/lib/api/client';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import { getErrorSeverity, type ErrorSeverity } from '@/lib/api/errorFeedback';
import type { User } from '@/lib/api/types';
import { getPasskeyCapabilities, loginWithPasskey } from '@/lib/webauthn/passkeys';
import { commercialApi } from '@/shared/api/commercial';
import { ThemeSkinPicker, ThemeSwitcher } from '@/lib/theme';
import { i18n, normalizeLocale, setLanguagePreference, translateErrorCode } from '@/shared/i18n';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';
import { BryfoLogo } from '@/shared/ui/BryfoLogo';

interface AuthPageProps {
  onSuccess: (user: User) => void;
}

const TOS_VERSION = '2026-11';

function detectInitialAuthMode(): 'login' | 'register' | 'forgot' {
  if (typeof window === 'undefined') return 'login';
  const sp = new URLSearchParams(window.location.search);
  const qMode = sp.get('mode')?.trim().toLowerCase();
  if (qMode === 'register' || qMode === 'signup') return 'register';
  if (qMode === 'forgot' || qMode === 'reset') return 'forgot';
  const path = window.location.pathname.toLowerCase();
  if (path.endsWith('/register') || path.endsWith('/signup')) return 'register';
  if (path.endsWith('/forgot')) return 'forgot';
  return 'login';
}

export function AuthPage({ onSuccess }: AuthPageProps) {
  const { t } = useTranslation(['auth', 'common']);
  const [mode, setMode] = useState<'login' | 'register' | 'forgot'>(detectInitialAuthMode);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [inviteCode, setInviteCode] = useState('');
  const [verifyCode, setVerifyCode] = useState('');
  const [totpCode, setTotpCode] = useState('');
  const [totpRequired, setTotpRequired] = useState(false);
  const [oidcChallengeToken, setOidcChallengeToken] = useState<string | null>(null);
  const [tosAccepted, setTosAccepted] = useState(false);
  const [turnstileToken, setTurnstileToken] = useState('');
  const turnstileRef = useRef<TurnstileInstance | undefined>(undefined);
  const [cooldown, setCooldown] = useState(0);

  const resetTurnstile = () => {
    setTurnstileToken('');
    turnstileRef.current?.reset();
  };
  const [sendingCode, setSendingCode] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [passkeysSupported, setPasskeysSupported] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const conditionalAbortRef = useRef<AbortController | null>(null);
  const [error, setError] = useState<{
    message: string;
    code?: string;
    status: ErrorSeverity;
  } | null>(null);

  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    retry: false,
    staleTime: 60_000,
  });

  useEffect(() => {
    const syncUrlAuthParams = () => {
      const sp = new URLSearchParams(window.location.search);
      let mutated = false;

      const oidcTotp = sp.get('oidc_totp')?.trim();
      if (oidcTotp) {
        setOidcChallengeToken(oidcTotp);
        setMode('login');
        setTotpRequired(false);
        setTotpCode('');
        setError(null);
        sp.delete('oidc_totp');
        mutated = true;
      }

      const urlLang = sp.get('lang')?.trim();
      if (urlLang) {
        const lowerLang = urlLang.toLowerCase();
        if (lowerLang === 'zh' || lowerLang.startsWith('zh-') || lowerLang === 'en' || lowerLang.startsWith('en-')) {
          void setLanguagePreference(normalizeLocale(urlLang));
        }
        sp.delete('lang');
        mutated = true;
      }

      const rawErr = sp.get('error')?.trim();
      const authErr = sp.get('auth_error')?.trim();
      if (rawErr) {
        const upperCode = rawErr.toUpperCase();
        const localized = translateErrorCode(upperCode, rawErr);
        const severity = getErrorSeverity(new ApiError(403, localized, upperCode));
        setError({ message: localized, code: upperCode, status: severity });
        sp.delete('error');
        mutated = true;
      } else if (authErr) {
        const upperCode = authErr.toUpperCase();
        const localized = translateErrorCode(upperCode, authErr);
        setError({ message: localized, code: upperCode, status: 'danger' });
        sp.delete('auth_error');
        mutated = true;
      }

      if (mutated) {
        const nextQs = sp.toString();
        window.history.replaceState({}, '', nextQs ? `?${nextQs}` : window.location.pathname);
      }
    };

    syncUrlAuthParams();
    window.addEventListener('popstate', syncUrlAuthParams);
    return () => window.removeEventListener('popstate', syncUrlAuthParams);
  }, []);

  useEffect(() => {
    if (cooldown <= 0) return;
    const timer = window.setInterval(() => {
      setCooldown((c) => (c > 0 ? c - 1 : 0));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [cooldown]);

  const providers = providersQuery.data;
  const openRegistration = Boolean(providers?.open_registration);
  const requireEmailVerify = Boolean(providers?.require_email_verify);
  const turnstileSiteKey = providers?.turnstile_site_key?.trim() || '';
  const smtpReady = Boolean(providers?.system_smtp_configured);
  const passkeysEnabled = providers?.passkeys_enabled !== false;

  // Detect WebAuthn capability and arm Conditional UI autofill on the dedicated sign-in screen.
  useEffect(() => {
    let active = true;
    conditionalAbortRef.current?.abort();
    conditionalAbortRef.current = null;
    if (mode !== 'login' || oidcChallengeToken || !passkeysEnabled) {
      return;
    }
    void getPasskeyCapabilities().then((caps) => {
      if (!active) return;
      setPasskeysSupported(caps.supported);
      if (!caps.conditionalGet) return;
      const controller = new AbortController();
      conditionalAbortRef.current = controller;
      void loginWithPasskey({ conditional: true, signal: controller.signal })
        .then((user) => {
          if (active && user) {
            onSuccess(user);
          }
        })
        .catch((err) => {
          if (!active || controller.signal.aborted) return;
          setError({
            message: err instanceof ApiError ? err.message : t('common:errors.INVALID_CREDENTIALS'),
            code: err instanceof ApiError ? err.code || undefined : undefined,
            status: getErrorSeverity(err),
          });
        });
    });
    return () => {
      active = false;
      conditionalAbortRef.current?.abort();
      conditionalAbortRef.current = null;
    };
  }, [mode, oidcChallengeToken, passkeysEnabled, onSuccess, t]);

  const handlePasskeySignIn = async () => {
    setError(null);
    // Abort any pending Conditional Get request before triggering explicit passkey modal.
    conditionalAbortRef.current?.abort();
    conditionalAbortRef.current = null;
    setPasskeyBusy(true);
    try {
      const user = await loginWithPasskey();
      if (user) {
        onSuccess(user);
      }
    } catch (err) {
      setError({
        message: err instanceof ApiError ? err.message : t('common:errors.INVALID_CREDENTIALS'),
        code: err instanceof ApiError ? err.code || undefined : undefined,
        status: getErrorSeverity(err),
      });
    } finally {
      setPasskeyBusy(false);
    }
  };

  useEffect(() => {
    const desktop = getDesktopBridge();
    if (!desktop) return;
    return desktop.onOAuthDone((payload) => {
      if (payload.kind !== 'oidc') return;
      if (payload.error) {
        setError({ message: payload.error, status: 'danger' });
        return;
      }
      if (!payload.ticket || !payload.codeVerifier) return;
      setSubmitting(true);
      setError(null);
      void api
        .exchangeDesktopOIDC(payload.ticket, payload.codeVerifier)
        .then((res) => {
          if (res.totp_required && res.challenge_token) {
            setOidcChallengeToken(res.challenge_token);
            setMode('login');
            setTotpRequired(false);
            setTotpCode('');
            return;
          }
          if (res.user) {
            onSuccess(res.user);
          }
        })
        .catch((err) => {
          setError({
            message: err instanceof ApiError ? err.message : t('common:errors.INTERNAL_ERROR'),
            code: err instanceof ApiError ? err.code || undefined : undefined,
            status: getErrorSeverity(err),
          });
        })
        .finally(() => {
          setSubmitting(false);
        });
    });
  }, [onSuccess, t]);

  const handleStartOIDC = () => {
    const desktop = getDesktopBridge();
    if (desktop && providers?.desktop_capabilities?.oauth_exchange !== false) {
      void desktop
        .startDesktopOAuth({ kind: 'oidc', startPath: '/api/v1/auth/oidc/start' })
        .catch((err) => {
          setError({
            message: err instanceof Error ? err.message : t('common:errors.INTERNAL_ERROR'),
            status: 'danger',
          });
        });
      return;
    }
    window.location.href = '/api/v1/auth/oidc/start';
  };

  const handleSendCode = async (purpose: 'register' | 'reset_password') => {
    setError(null);
    if (!email.trim()) {
      setError({ message: t('auth:emailPlaceholder'), status: 'warning' });
      return;
    }
    if (turnstileSiteKey && !turnstileToken) {
      setError({ message: t('auth:turnstileHint'), status: 'warning' });
      return;
    }
    setSendingCode(true);
    try {
      await commercialApi.sendVerificationCode({
        email: email.trim(),
        purpose,
        turnstile_token: turnstileToken || undefined,
      });
      setCooldown(60);
      toast.success(t('auth:codeSent'));
    } catch (err) {
      setError({
        message: err instanceof ApiError ? err.message : t('common:errors.BAD_REQUEST'),
        code: err instanceof ApiError ? err.code || undefined : undefined,
        status: getErrorSeverity(err),
      });
    } finally {
      setSendingCode(false);
      if (turnstileSiteKey) {
        resetTurnstile();
      }
    }
  };

  const handleOidcTotpSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!oidcChallengeToken) return;
    setError(null);
    const code = totpCode.trim();
    if (!code) {
      setError({ message: t('common:oidcTotp.codeRequired'), status: 'warning' });
      return;
    }
    setSubmitting(true);
    try {
      const res = await api.completeOIDCTOTP(oidcChallengeToken, code);
      onSuccess(res.user);
    } catch (err) {
      setError({
        message: err instanceof ApiError ? err.message : t('common:errors.INTERNAL_ERROR'),
        code: err instanceof ApiError ? err.code || undefined : undefined,
        status: getErrorSeverity(err),
      });
    } finally {
      setSubmitting(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!email.trim() || !password) {
      setError({ message: t('auth:emailPlaceholder') + ' / ' + t('auth:passwordPlaceholder'), status: 'warning' });
      return;
    }
    if (mode === 'register' && !tosAccepted) {
      setError({ message: t('auth:tosRequired'), status: 'warning' });
      return;
    }
    setSubmitting(true);
    try {
      if (mode === 'login') {
        const res = await api.login(email.trim(), password, totpRequired ? totpCode.trim() : undefined);
        if (res.totp_required) {
          setTotpRequired(true);
          return;
        }
        if (res.user) {
          onSuccess(res.user);
        }
      } else if (mode === 'register') {
        if (!tosAccepted) {
          setError({ message: t('auth:tosRequired'), status: 'warning' });
          return;
        }
        if (turnstileSiteKey && !turnstileToken) {
          setError({ message: t('auth:turnstileHint'), status: 'warning' });
          return;
        }
        const res = await commercialApi.registerCloud({
          email: email.trim(),
          display_name: displayName.trim(),
          password,
          invite_code: inviteCode.trim() || undefined,
          verify_code: verifyCode.trim() || undefined,
          turnstile_token: turnstileToken || undefined,
          tos_accepted: tosAccepted,
          tos_version: TOS_VERSION,
        });
        onSuccess(res.user);
      } else {
        await commercialApi.resetPassword({
          email: email.trim(),
          code: verifyCode.trim(),
          new_password: password,
        });
        toast.success(t('auth:resetSuccess'));
        setMode('login');
        setPassword('');
        setVerifyCode('');
        resetTurnstile();
      }
    } catch (err) {
      if (turnstileSiteKey && (mode === 'register' || mode === 'forgot')) {
        resetTurnstile();
      }
      setError({
        message: err instanceof ApiError ? err.message : t('common:errors.INTERNAL_ERROR'),
        code: err instanceof ApiError ? err.code || undefined : undefined,
        status: getErrorSeverity(err),
      });
    } finally {
      setSubmitting(false);
    }
  };

  const displayedErrorMessage = error
    ? error.code
      ? translateErrorCode(error.code, error.message)
      : error.message
    : null;

  const appName = t('common:appName');
  const marketingBaseUrl = (() => {
    const envUrl = String(import.meta.env.VITE_MARKETING_URL ?? '').trim().replace(/\/+$/, '');
    if (envUrl) return envUrl;
    if (typeof window !== 'undefined') {
      const m = window.location.hostname.match(/^(?:app|mail)\.([a-z0-9-]+(?:\.[a-z0-9-]+)+)$/i);
      if (m && m[1].toLowerCase() !== 'localhost') {
        return `${window.location.protocol}//${m[1]}`;
      }
    }
    return '';
  })();
  const isZhActive = (i18n.resolvedLanguage || i18n.language || '').toLowerCase().startsWith('zh');
  const backHomeHref = marketingBaseUrl
    ? `${marketingBaseUrl}${isZhActive ? '/zh' : '/'}`
    : '/';
  const showBackToHome =
    Boolean(marketingBaseUrl) || (typeof window !== 'undefined' && window.location.pathname !== '/');
  const backLinkClass =
    'inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium text-muted transition-colors hover:bg-default/60 hover:text-foreground';

  return (
    <div className="flex min-h-dvh flex-col bg-background px-4 py-4 sm:px-6 sm:py-6">
      <div
        data-testid="auth-topbar"
        className="mx-auto flex w-full max-w-6xl items-center justify-between gap-2"
      >
        <div className="min-w-0">
          {showBackToHome && (
            <a href={backHomeHref} className={backLinkClass}>
              <ChevronLeft className="size-3.5 shrink-0" />
              <span>{t('auth:backToHome')}</span>
            </a>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <LanguageSwitcher compact />
          <ThemeSwitcher compact idPrefix="auth-theme" />
          <div className="hidden sm:flex">
            <ThemeSkinPicker compact idPrefix="auth-skin" />
          </div>
        </div>
      </div>

      <div className="my-auto flex w-full flex-col items-center justify-center gap-4 py-4 sm:py-6">
        <Card className="w-full max-w-md border border-border bg-surface p-4 shadow-sm sm:p-6">
        <Card.Header className="flex flex-col items-center gap-1 pb-4 text-center">
          <BryfoLogo className="size-12 drop-shadow-xs" />
          <h1 className="mt-2 text-xl font-semibold text-foreground">{appName}</h1>
          <p className="text-xs text-muted">
            {oidcChallengeToken ? t('common:oidcTotp.title') : t('auth:subtitle')}
          </p>
        </Card.Header>

        <Card.Content className="flex flex-col gap-4">
          {oidcChallengeToken ? (
            <>
              <p className="rounded-xl bg-surface-secondary/75 px-3 py-2.5 text-xs leading-relaxed text-muted ring-1 ring-inset ring-border/45">
                {t('common:oidcTotp.description')}
              </p>

              {error && displayedErrorMessage && (
                <Alert status={error.status}>
                  <Alert.Indicator />
                  <Alert.Content>
                    <Alert.Description className="text-xs font-medium">
                      {displayedErrorMessage}
                    </Alert.Description>
                  </Alert.Content>
                </Alert>
              )}

              <form noValidate onSubmit={handleOidcTotpSubmit} className="flex flex-col gap-3.5">
                <TextField isRequired value={totpCode} onChange={setTotpCode} name="totp_code">
                  <Label>{t('auth:totpLabel')}</Label>
                  <Input
                    name="totp_code"
                    placeholder={t('auth:totpPlaceholder')}
                    autoComplete="one-time-code"
                    autoFocus
                  />
                </TextField>

                <Button type="submit" variant="primary" isPending={submitting} className="mt-1 w-full">
                  {t('auth:totpVerifyButton')}
                </Button>

                <Button
                  type="button"
                  variant="secondary"
                  className="w-full"
                  onPress={() => {
                    setOidcChallengeToken(null);
                    setTotpCode('');
                    setError(null);
                  }}
                >
                  {t('auth:backToSignIn')}
                </Button>
              </form>
            </>
          ) : (
            <>
              <Tabs
                selectedKey={mode}
                onSelectionChange={(key) => {
                  setMode(String(key) as 'login' | 'register' | 'forgot');
                  setError(null);
                  setTotpRequired(false);
                  setTosAccepted(false);
                  resetTurnstile();
                }}
              >
                <Tabs.ListContainer>
                  <Tabs.List aria-label={t('auth:modeAriaLabel')} className="grid w-full grid-cols-3">
                    <Tabs.Tab id="login">
                      {t('auth:signInTab')}
                      <Tabs.Indicator />
                    </Tabs.Tab>
                    <Tabs.Tab id="register">
                      {t('auth:registerTab')}
                      <Tabs.Indicator />
                    </Tabs.Tab>
                    <Tabs.Tab id="forgot" isDisabled={!smtpReady}>
                      {t('auth:forgotTab')}
                      <Tabs.Indicator />
                    </Tabs.Tab>
                  </Tabs.List>
                </Tabs.ListContainer>
              </Tabs>

              {error && displayedErrorMessage && (
                <Alert status={error.status}>
                  <Alert.Indicator />
                  <Alert.Content>
                    <Alert.Description className="text-xs font-medium">
                      {displayedErrorMessage}
                    </Alert.Description>
                  </Alert.Content>
                </Alert>
              )}

              <form noValidate onSubmit={handleSubmit} className="flex flex-col gap-3.5">
                <TextField isRequired value={email} onChange={setEmail} type="email" name="email">
                  <Label>{t('auth:emailLabel')}</Label>
                  <Input
                    name="email"
                    placeholder={t('auth:emailPlaceholder')}
                    autoComplete={mode === 'login' ? 'username webauthn' : 'email'}
                  />
                </TextField>

                {mode === 'register' && (
                  <TextField value={displayName} onChange={setDisplayName} name="display_name">
                    <Label>{t('auth:displayNameLabel')}</Label>
                    <Input name="display_name" placeholder={t('auth:displayNamePlaceholder')} />
                  </TextField>
                )}

                {(mode === 'register' && openRegistration && requireEmailVerify) || mode === 'forgot' ? (
                  <div className="flex flex-wrap items-end gap-2 sm:flex-nowrap">
                    <TextField isRequired value={verifyCode} onChange={setVerifyCode} name="verify_code" className="min-w-0 flex-1">
                      <Label>{t('auth:verifyCodeLabel')}</Label>
                      <Input
                        name="verify_code"
                        placeholder={t('auth:verifyCodePlaceholder')}
                        maxLength={6}
                        className="w-full min-w-0"
                      />
                    </TextField>
                    <Button
                      type="button"
                      variant="secondary"
                      className="shrink-0"
                      isDisabled={cooldown > 0 || sendingCode}
                      onPress={() => handleSendCode(mode === 'forgot' ? 'reset_password' : 'register')}
                    >
                      {cooldown > 0 ? t('auth:resendCode', { seconds: cooldown }) : t('auth:sendCode')}
                    </Button>
                  </div>
                ) : null}

                <TextField isRequired value={password} onChange={setPassword} type="password" name="password">
                  <Label>{mode === 'forgot' ? t('auth:newPasswordLabel') : t('auth:passwordLabel')}</Label>
                  <Input
                    name="password"
                    minLength={8}
                    placeholder={t('auth:passwordPlaceholder')}
                    autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
                  />
                </TextField>

                {mode === 'login' && !totpRequired && smtpReady && (
                  <div className="-mt-1 flex justify-end">
                    <button
                      type="button"
                      onClick={() => {
                        setMode('forgot');
                        setError(null);
                        setTotpRequired(false);
                        setTotpCode('');
                        resetTurnstile();
                      }}
                      className="cursor-pointer text-xs text-muted underline-offset-4 transition-colors hover:text-accent hover:underline"
                    >
                      {t('auth:forgotPasswordLink')}
                    </button>
                  </div>
                )}

                {mode === 'login' && totpRequired && (
                  <TextField isRequired value={totpCode} onChange={setTotpCode} name="totp_code">
                    <Label>{t('auth:totpLabel')}</Label>
                    <Input name="totp_code" placeholder={t('auth:totpPlaceholder')} autoFocus />
                  </TextField>
                )}

                {mode === 'register' && (!openRegistration || inviteCode.trim().length > 0) && (
                  <TextField isRequired={!openRegistration} value={inviteCode} onChange={setInviteCode} name="invite_code">
                    <Label>{openRegistration ? t('auth:inviteCodeOptional') : t('auth:inviteCodeLabel')}</Label>
                    <Input name="invite_code" placeholder={t('auth:inviteCodePlaceholder')} />
                  </TextField>
                )}

                {turnstileSiteKey && (mode === 'register' || mode === 'forgot') && (
                  <div className="flex justify-center pt-1">
                    <Turnstile
                      ref={turnstileRef}
                      siteKey={turnstileSiteKey}
                      onSuccess={(tok) => setTurnstileToken(tok)}
                      onExpire={() => setTurnstileToken('')}
                      onError={() => setTurnstileToken('')}
                    />
                  </div>
                )}

                {mode === 'register' && (
                  <div className="flex flex-col gap-1.5">
                    <Checkbox
                      isRequired
                      name="tos_accepted"
                      isSelected={tosAccepted}
                      onChange={setTosAccepted}
                    >
                      <Checkbox.Content className="items-start text-xs leading-relaxed text-muted">
                        <Checkbox.Control className="mt-0.5 shrink-0">
                          <Checkbox.Indicator />
                        </Checkbox.Control>
                        <span>{t('auth:tosConsent')}</span>
                      </Checkbox.Content>
                    </Checkbox>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 pl-6 text-xs">
                      <a
                        href="/terms"
                        target="_blank"
                        rel="noopener noreferrer"
                        className="text-accent underline-offset-4 transition-colors hover:underline"
                      >
                        {t('auth:tosTermsLink')}
                      </a>
                      <span aria-hidden="true" className="text-muted">
                        ·
                      </span>
                      <a
                        href="/privacy"
                        target="_blank"
                        rel="noopener noreferrer"
                        className="text-accent underline-offset-4 transition-colors hover:underline"
                      >
                        {t('auth:tosPrivacyLink')}
                      </a>
                    </div>
                  </div>
                )}

                <Button type="submit" variant="primary" isPending={submitting} className="mt-1 w-full">
                  {mode === 'login'
                    ? totpRequired
                      ? t('auth:totpVerifyButton')
                      : t('auth:signInButton')
                    : mode === 'register'
                      ? t('auth:registerButton')
                      : t('auth:resetPasswordButton')}
                </Button>

                {mode === 'login' && totpRequired && (
                  <Button
                    type="button"
                    variant="secondary"
                    className="w-full"
                    onPress={() => {
                      setTotpRequired(false);
                      setTotpCode('');
                      setError(null);
                    }}
                  >
                    {t('auth:backToSignIn')}
                  </Button>
                )}
              </form>

              {mode === 'login' && ((passkeysEnabled && passkeysSupported) || providers?.oidc_enabled) && (
                <>
                  <div className="flex items-center gap-2 text-xs text-muted">
                    <span className="h-px flex-1 bg-border/45" />
                    <span>{t('auth:orContinueWith')}</span>
                    <span className="h-px flex-1 bg-border/45" />
                  </div>
                  <div className="flex flex-col gap-2">
                    {passkeysEnabled && passkeysSupported && (
                      <Button
                        variant="secondary"
                        className="w-full"
                        isPending={passkeyBusy}
                        onPress={() => void handlePasskeySignIn()}
                      >
                        <Fingerprint className="size-4" />
                        {t('auth:passkeyLogin')}
                      </Button>
                    )}
                    {providers?.oidc_enabled && (
                      <Button
                        variant="secondary"
                        className="w-full"
                        onPress={handleStartOIDC}
                      >
                        {t('auth:oidcLogin', { provider: providers.oidc_provider_name || 'SSO' })}
                      </Button>
                    )}
                  </div>
                </>
              )}
            </>
          )}
        </Card.Content>
      </Card>

      <a
        href="/privacy"
        target="_blank"
        rel="noopener noreferrer"
        className="text-xs text-muted underline-offset-4 transition-colors hover:text-foreground hover:underline"
      >
        {t('auth:privacyGuideLink')}
      </a>
      </div>
    </div>
  );
}
