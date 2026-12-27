import { useState, type FormEvent } from 'react';
import {
  ArrowLeft,
  ArrowRight,
  ArrowsRotateRight,
  Check,
  ChevronDown,
  CircleCheck,
  Cloud,
  Globe,
  HardDrive,
  Moon,
  Server,
  Sun,
  TriangleExclamation,
} from '@gravity-ui/icons';
import type { BryfoAppearance, DiscoveryResult, LocalEngineStatus } from '../shared/types';
import { BryfoLogo } from './BryfoLogo';
import type { ShellMessages } from './i18n';

export interface OnboardingViewProps {
  t: ShellMessages;
  appearance: BryfoAppearance;
  localEngine: LocalEngineStatus;
  canDismiss: boolean;
  onDismiss?: () => void;
  onChooseLocal: () => Promise<void>;
  onChooseCloud: () => Promise<void>;
  onDiscoverServer: (url: string) => Promise<DiscoveryResult>;
  onChooseSelfHosted: (input: { name: string; url: string }) => Promise<void>;
  onToggleTheme: () => void;
  onToggleLang: () => void;
}

type BusyTarget = 'local' | 'cloud' | 'self_hosted' | null;

export function OnboardingView({
  t,
  appearance,
  localEngine,
  canDismiss,
  onDismiss,
  onChooseLocal,
  onChooseCloud,
  onDiscoverServer,
  onChooseSelfHosted,
  onToggleTheme,
  onToggleLang,
}: OnboardingViewProps) {
  const [busy, setBusy] = useState<BusyTarget>(null);
  const [localError, setLocalError] = useState<string | null>(null);
  const [cloudError, setCloudError] = useState<string | null>(null);

  const [selfHostedOpen, setSelfHostedOpen] = useState(false);
  const [serverUrl, setServerUrl] = useState('');
  const [serverName, setServerName] = useState('');
  const [probing, setProbing] = useState(false);
  const [probeResult, setProbeResult] = useState<DiscoveryResult | null>(null);
  const [selfHostedError, setSelfHostedError] = useState<string | null>(null);

  const isDark = appearance.resolvedTheme === 'dark';
  const isBusy = busy !== null;
  const localStarting = busy === 'local' || localEngine.state === 'starting';

  const handleLocal = async () => {
    if (isBusy) return;
    setBusy('local');
    setLocalError(null);
    setCloudError(null);
    try {
      await onChooseLocal();
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  };

  const handleCloud = async () => {
    if (isBusy) return;
    setBusy('cloud');
    setCloudError(null);
    setLocalError(null);
    try {
      await onChooseCloud();
    } catch (err) {
      setCloudError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  };

  const handleProbe = async () => {
    const raw = serverUrl.trim();
    if (!raw || probing) return;
    setProbing(true);
    setProbeResult(null);
    setSelfHostedError(null);
    try {
      const res = await onDiscoverServer(raw);
      setProbeResult(res);
      if (res.ok && !serverName.trim()) {
        setServerName(res.siteName);
      }
    } catch (err) {
      setSelfHostedError(err instanceof Error ? err.message : String(err));
    } finally {
      setProbing(false);
    }
  };

  const handleSelfHostedSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const raw = serverUrl.trim();
    if (!raw || isBusy) return;
    setBusy('self_hosted');
    setSelfHostedError(null);
    try {
      const targetUrl = probeResult?.ok ? probeResult.normalizedUrl : raw;
      await onChooseSelfHosted({
        name: serverName.trim() || probeResult?.siteName || targetUrl,
        url: targetUrl,
      });
    } catch (err) {
      setSelfHostedError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  };

  const displayedLocalError = localError || (localEngine.state === 'error' ? localEngine.error ?? null : null);

  return (
    <div className="flex min-h-full w-full flex-col bg-[var(--background)] text-[var(--foreground)]">
      {/* Lightweight top-right toolbar */}
      <header className="flex w-full shrink-0 items-center justify-end gap-1.5 px-5 pt-4 pb-2">
        {canDismiss && onDismiss && (
          <button
            type="button"
            onClick={onDismiss}
            className="shell-ghost-btn mr-auto inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[12px] font-medium"
          >
            <ArrowLeft className="size-3.5" />
            <span>{t.onboardingBackBtn}</span>
          </button>
        )}

        <button
          type="button"
          onClick={onToggleTheme}
          title={isDark ? t.onboardingThemeToLight : t.onboardingThemeToDark}
          aria-label={isDark ? t.onboardingThemeToLight : t.onboardingThemeToDark}
          className="shell-ghost-btn flex size-8 cursor-pointer items-center justify-center rounded-lg"
        >
          {isDark ? <Sun className="size-4" /> : <Moon className="size-4" />}
        </button>

        <button
          type="button"
          onClick={onToggleLang}
          aria-label={t.onboardingLangSwitchAria}
          className="shell-ghost-btn inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[12px] font-medium"
        >
          <Globe className="size-3.5" />
          <span>{t.onboardingLangSwitch}</span>
        </button>
      </header>

      {/* Centered onboarding canvas */}
      <div className="flex flex-1 flex-col items-center justify-center px-6 pt-2 pb-10">
        <div className="w-full max-w-[740px]">
          <div className="mb-7 flex flex-col items-center text-center">
            <BryfoLogo className="size-10 rounded-xl" />
            <h1 className="mt-4 text-[22px] font-semibold tracking-tight text-[var(--foreground)]">
              {t.onboardingTitle}
            </h1>
            <p className="mt-1.5 max-w-[520px] text-[13px] leading-relaxed text-[var(--muted)]">
              {t.onboardingSubtitle}
            </p>
          </div>

          {/* 2-column primary mode cards */}
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            {/* Card 1: Standalone Local Mode (SQLite) */}
            <section className="shell-card flex flex-col justify-between rounded-2xl p-5">
              <div>
                <div className="flex items-start justify-between gap-3">
                  <div className="flex items-center gap-2.5">
                    <div className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-[var(--surface-secondary)] text-[var(--foreground)]">
                      <HardDrive className="size-4" />
                    </div>
                    <h2 className="text-[15px] leading-snug font-semibold tracking-tight text-[var(--foreground)]">
                      {t.onboardingLocalTitle}
                    </h2>
                  </div>
                  <span className="shell-status-neutral shrink-0 rounded-full px-2 py-0.5 font-mono text-[11px] leading-tight">
                    {t.onboardingLocalTag}
                  </span>
                </div>

                <ul className="mt-4 space-y-2">
                  {t.onboardingLocalBullets.map((item) => (
                    <li key={item} className="flex items-start gap-2 text-[12px] leading-relaxed text-[var(--muted)]">
                      <Check className="mt-1 size-3.5 shrink-0 text-[var(--foreground)]" />
                      <span>{item}</span>
                    </li>
                  ))}
                </ul>
              </div>

              <div className="mt-5">
                <div className="shell-divider mb-4 h-px w-full" />

                {localStarting && (
                  <div className="mb-2.5 flex items-center gap-2 text-[11px] text-[var(--muted)]">
                    <ArrowsRotateRight className="size-3.5 shrink-0 animate-spin" />
                    <span>{t.onboardingLocalStarting}</span>
                  </div>
                )}

                {displayedLocalError && (
                  <div className="shell-status-danger mb-2.5 flex items-start gap-2 rounded-xl px-3 py-2 text-[11px] leading-relaxed">
                    <TriangleExclamation className="mt-0.5 size-3.5 shrink-0" />
                    <span className="min-w-0 break-words">{displayedLocalError}</span>
                  </div>
                )}

                <button
                  type="button"
                  disabled={isBusy}
                  onClick={() => void handleLocal()}
                  className="shell-btn-secondary inline-flex h-9 w-full cursor-pointer items-center justify-center gap-1.5 rounded-xl px-4 text-[13px] font-semibold disabled:cursor-not-allowed disabled:opacity-55"
                >
                  <span>{busy === 'local' ? t.startingBtn : t.onboardingLocalAction}</span>
                  <ArrowRight className="size-3.5" />
                </button>
              </div>
            </section>

            {/* Card 2: Bryfo Cloud (app.bryfo.com) */}
            <section className="shell-card flex flex-col justify-between rounded-2xl p-5">
              <div>
                <div className="flex items-start justify-between gap-3">
                  <div className="flex items-center gap-2.5">
                    <div className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-[var(--surface-secondary)] text-[var(--accent)]">
                      <Cloud className="size-4" />
                    </div>
                    <h2 className="text-[15px] leading-snug font-semibold tracking-tight text-[var(--foreground)]">
                      {t.onboardingCloudTitle}
                    </h2>
                  </div>
                  <span className="shell-status-neutral shrink-0 rounded-full px-2 py-0.5 font-mono text-[11px] leading-tight">
                    {t.onboardingCloudTag}
                  </span>
                </div>

                <ul className="mt-4 space-y-2">
                  {t.onboardingCloudBullets.map((item) => (
                    <li key={item} className="flex items-start gap-2 text-[12px] leading-relaxed text-[var(--muted)]">
                      <Check className="mt-1 size-3.5 shrink-0 text-[var(--accent)]" />
                      <span>{item}</span>
                    </li>
                  ))}
                </ul>
              </div>

              <div className="mt-5">
                <div className="shell-divider mb-4 h-px w-full" />

                {busy === 'cloud' && (
                  <div className="mb-2.5 flex items-center gap-2 text-[11px] text-[var(--muted)]">
                    <ArrowsRotateRight className="size-3.5 shrink-0 animate-spin" />
                    <span>{t.onboardingCloudConnecting}</span>
                  </div>
                )}

                {cloudError && (
                  <div className="shell-status-danger mb-2.5 flex items-start gap-2 rounded-xl px-3 py-2 text-[11px] leading-relaxed">
                    <TriangleExclamation className="mt-0.5 size-3.5 shrink-0" />
                    <span className="min-w-0 break-words">{cloudError}</span>
                  </div>
                )}

                <button
                  type="button"
                  disabled={isBusy}
                  onClick={() => void handleCloud()}
                  className="shell-btn-primary inline-flex h-9 w-full cursor-pointer items-center justify-center gap-1.5 rounded-xl px-4 text-[13px] font-semibold disabled:cursor-not-allowed disabled:opacity-55"
                >
                  <span>{busy === 'cloud' ? t.connectingBtn : t.onboardingCloudAction}</span>
                  <ArrowRight className="size-3.5" />
                </button>
              </div>
            </section>
          </div>

          {/* Secondary collapsible self-hosted instance section */}
          <div className="shell-surface-secondary mt-4 overflow-hidden rounded-2xl">
            <button
              type="button"
              aria-expanded={selfHostedOpen}
              onClick={() => setSelfHostedOpen((open) => !open)}
              className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-[color-mix(in_oklab,var(--default)_45%,transparent)]"
            >
              <span className="flex min-w-0 items-center gap-2.5">
                <Server className="size-4 shrink-0 text-[var(--muted)]" />
                <span className="truncate text-[13px] font-medium text-[var(--foreground)]">
                  {t.onboardingSelfHostedToggle}
                </span>
              </span>
              <ChevronDown
                className={`size-4 shrink-0 text-[var(--muted)] transition-transform duration-150 ${
                  selfHostedOpen ? 'rotate-180' : ''
                }`}
              />
            </button>

            {selfHostedOpen && (
              <>
                <div className="shell-divider h-px w-full" />
                <form onSubmit={(e) => void handleSelfHostedSubmit(e)} className="space-y-3.5 p-4">
                  <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                    <div>
                      <label
                        className="mb-1.5 block text-[12px] font-medium text-[var(--foreground)]"
                        htmlFor="onboarding-server-url"
                      >
                        {t.serverUrlLabel}
                      </label>
                      <div className="flex gap-2">
                        <input
                          id="onboarding-server-url"
                          type="text"
                          required
                          value={serverUrl}
                          onChange={(e) => setServerUrl(e.target.value)}
                          placeholder={t.serverUrlPlaceholder}
                          className="shell-input min-w-0 flex-1 px-3 py-2 text-[13px]"
                        />
                        <button
                          type="button"
                          disabled={probing || !serverUrl.trim()}
                          onClick={() => void handleProbe()}
                          className="shell-btn-secondary shrink-0 cursor-pointer rounded-xl px-3.5 py-2 text-[12px] font-medium disabled:opacity-50"
                        >
                          {probing ? t.checkingBtn : t.checkBtn}
                        </button>
                      </div>
                    </div>

                    <div>
                      <label
                        className="mb-1.5 block text-[12px] font-medium text-[var(--foreground)]"
                        htmlFor="onboarding-server-name"
                      >
                        {t.displayNameLabel}
                      </label>
                      <input
                        id="onboarding-server-name"
                        type="text"
                        value={serverName}
                        onChange={(e) => setServerName(e.target.value)}
                        placeholder={t.displayNamePlaceholder}
                        className="shell-input w-full px-3 py-2 text-[13px]"
                      />
                    </div>
                  </div>

                  {probeResult && (
                    <div
                      className={`flex items-start gap-2 rounded-xl px-3 py-2.5 text-[12px] ${
                        probeResult.ok ? 'shell-status-success' : 'shell-status-warning'
                      }`}
                    >
                      {probeResult.ok ? (
                        <CircleCheck className="mt-0.5 size-4 shrink-0" />
                      ) : (
                        <TriangleExclamation className="mt-0.5 size-4 shrink-0" />
                      )}
                      <div className="min-w-0 space-y-0.5">
                        {probeResult.ok ? (
                          <>
                            <div className="font-medium">
                              {t.probeConnected(probeResult.siteName, probeResult.deploymentMode)}
                            </div>
                            <div className="font-mono text-[11px] opacity-85 tabular-nums">
                              {t.probeVersion(probeResult.serverVersion, probeResult.desktopCapabilities.oauth_exchange)}
                            </div>
                          </>
                        ) : (
                          <div>{t.probeWarning(probeResult.error || 'Unknown error')}</div>
                        )}
                      </div>
                    </div>
                  )}

                  {selfHostedError && (
                    <div className="shell-status-danger flex items-start gap-2 rounded-xl px-3 py-2 text-[11px] leading-relaxed">
                      <TriangleExclamation className="mt-0.5 size-3.5 shrink-0" />
                      <span className="min-w-0 break-words">{selfHostedError}</span>
                    </div>
                  )}

                  <div className="flex justify-end">
                    <button
                      type="submit"
                      disabled={isBusy || !serverUrl.trim()}
                      className="shell-btn-primary inline-flex h-9 cursor-pointer items-center gap-1.5 rounded-xl px-4 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-55"
                    >
                      <span>
                        {busy === 'self_hosted' ? t.onboardingSelfHostedConnecting : t.onboardingSelfHostedAction}
                      </span>
                      <ArrowRight className="size-3.5" />
                    </button>
                  </div>
                </form>
              </>
            )}
          </div>

          <p className="mt-5 text-center text-[11px] text-[var(--muted)]">
            {t.onboardingShortcutPrefix}
            <kbd className="mx-1.5 inline-block rounded border border-[var(--border)] bg-[var(--surface)] px-1.5 py-0.5 font-mono text-[11px] leading-none text-[var(--foreground)] tabular-nums">
              Ctrl/Cmd + Shift + M
            </kbd>
            {t.onboardingShortcutSuffix}
          </p>
        </div>
      </div>
    </div>
  );
}
