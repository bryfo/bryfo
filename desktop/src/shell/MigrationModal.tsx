import { useEffect, useRef, useState, type FormEvent } from 'react';
import {
  ArrowDownToLine,
  ArrowRight,
  ArrowsRotateRight,
  Check,
  CircleCheck,
  Cloud,
  HardDrive,
  Lock,
  Server,
  ShieldCheck,
  TriangleExclamation,
  Xmark,
} from '@gravity-ui/icons';
import type {
  DesktopMigrationRequest,
  DesktopMigrationSummary,
  MigrationProgress,
  MigrationScope,
  MigrationSourceInspectResult,
  WorkspaceConfig,
} from '../shared/types';
import { BryfoLogo } from './BryfoLogo';
import type { ShellMessages } from './i18n';

export interface MigrationModalProps {
  t: ShellMessages;
  remoteWorkspaces: WorkspaceConfig[];
  progress: MigrationProgress;
  onInspectSource: (workspaceId: string) => Promise<MigrationSourceInspectResult>;
  onStartMigration: (req: DesktopMigrationRequest) => Promise<DesktopMigrationSummary>;
  onOpenLocalWorkspace: () => Promise<void>;
  onFocusSourceWorkspace: (workspaceId: string) => void;
  onClose: () => void;
}

const PROGRESS_STAGES = ['authenticating', 'downloading', 'starting_local', 'restoring'] as const;
type ProgressStage = (typeof PROGRESS_STAGES)[number];

function isActivePhase(phase: MigrationProgress['phase']): phase is ProgressStage {
  return (
    phase === 'authenticating' ||
    phase === 'downloading' ||
    phase === 'starting_local' ||
    phase === 'restoring'
  );
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '0 KB';
  if (bytes < 1024) return `${bytes} B`;
  const kb = bytes / 1024;
  if (kb < 1024) return `${kb.toFixed(kb >= 100 ? 0 : 1)} KB`;
  const mb = kb / 1024;
  return `${mb.toFixed(mb >= 100 ? 0 : 2)} MB`;
}

function initialsOf(name: string): string {
  const cleaned = name.trim();
  if (!cleaned) return 'B';
  if (/[\u4e00-\u9fff]/.test(cleaned)) {
    return cleaned.slice(0, 1);
  }
  const parts = cleaned.split(/\s+/).filter(Boolean);
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return (parts[0][0] + parts[1][0]).toUpperCase();
}

export function MigrationModal({
  t,
  remoteWorkspaces,
  progress,
  onInspectSource,
  onStartMigration,
  onOpenLocalWorkspace,
  onFocusSourceWorkspace,
  onClose,
}: MigrationModalProps) {
  const [selectedId, setSelectedId] = useState<string>(() => remoteWorkspaces[0]?.id ?? '');
  const [inspecting, setInspecting] = useState(false);
  const [sourceInfo, setSourceInfo] = useState<MigrationSourceInspectResult | null>(null);
  const [scope, setScope] = useState<MigrationScope>('config_only');
  const [includeCredentials, setIncludeCredentials] = useState(true);
  const [stepUpPassword, setStepUpPassword] = useState('');
  const [stepUpTotp, setStepUpTotp] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [localError, setLocalError] = useState<string | null>(null);
  const [localSummary, setLocalSummary] = useState<DesktopMigrationSummary | null>(null);
  const [openingLocal, setOpeningLocal] = useState(false);
  const [cancelling, setCancelling] = useState(false);

  const inspectSeqRef = useRef(0);
  const lastInspectedIdRef = useRef<string | null>(null);
  const onInspectSourceRef = useRef(onInspectSource);
  onInspectSourceRef.current = onInspectSource;

  // Keep selectedId valid if remoteWorkspaces changes
  useEffect(() => {
    if (remoteWorkspaces.length === 0) {
      setSelectedId('');
      setSourceInfo(null);
      lastInspectedIdRef.current = null;
      return;
    }
    if (!remoteWorkspaces.some((w) => w.id === selectedId)) {
      setSelectedId(remoteWorkspaces[0].id);
    }
  }, [remoteWorkspaces, selectedId]);

  const inProgress = isActivePhase(progress.phase);
  const doneSummary = progress.phase === 'done' ? (progress.summary ?? localSummary) : null;
  const isDone = Boolean(progress.phase === 'done' && doneSummary);

  useEffect(() => {
    if (!inProgress && cancelling) {
      setCancelling(false);
    }
  }, [inProgress, cancelling]);

  const runInspect = (workspaceId: string) => {
    const seq = ++inspectSeqRef.current;
    setInspecting(true);
    setSourceInfo(null);
    setLocalError(null);
    setStepUpPassword('');
    setStepUpTotp('');
    void onInspectSourceRef.current(workspaceId)
      .then((res) => {
        if (inspectSeqRef.current !== seq) return;
        setSourceInfo(res);
      })
      .catch((err) => {
        if (inspectSeqRef.current !== seq) return;
        setSourceInfo({
          loggedIn: false,
          error: err instanceof Error ? err.message : String(err),
        });
      })
      .finally(() => {
        if (inspectSeqRef.current !== seq) return;
        setInspecting(false);
      });
  };

  // Inspect source session whenever selectedId changes while configuring
  useEffect(() => {
    if (!selectedId || inProgress || isDone) return;
    if (lastInspectedIdRef.current === selectedId) return;
    lastInspectedIdRef.current = selectedId;
    runInspect(selectedId);
  }, [selectedId, inProgress, isDone]);

  const handleRecheckSession = () => {
    if (!selectedId || inspecting || inProgress) return;
    lastInspectedIdRef.current = selectedId;
    runInspect(selectedId);
  };

  const handleCancelMigration = async () => {
    if (cancelling) return;
    setCancelling(true);
    try {
      const shell = (window as unknown as { __BRYFO_SHELL__?: { cancelMigration?: () => Promise<boolean> } }).__BRYFO_SHELL__;
      await shell?.cancelMigration?.();
    } catch {
      setCancelling(false);
    }
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!selectedId || !sourceInfo?.loggedIn || submitting || inProgress) return;

    const trimmedPassword = stepUpPassword.trim();
    const trimmedTotp = stepUpTotp.trim();
    const requiresTotp = Boolean(sourceInfo.totpEnabled);
    const requiresPassword = !requiresTotp && sourceInfo.hasPassword !== false;
    const isPasskeyOnly = Boolean(
      sourceInfo.hasPasskeys && !sourceInfo.hasPassword && !sourceInfo.totpEnabled,
    );

    if (isPasskeyOnly) {
      setLocalError(t.migratePasskeyOnlyHint);
      return;
    }
    if ((requiresTotp && !trimmedTotp) || (requiresPassword && !trimmedPassword)) {
      setLocalError(t.migrateEmptyStepUpError);
      return;
    }

    setSubmitting(true);
    setLocalError(null);
    setLocalSummary(null);
    try {
      const req: DesktopMigrationRequest = {
        sourceWorkspaceId: selectedId,
        scope,
        includeCredentials,
        stepUpPassword: trimmedPassword || undefined,
        stepUpTotp: trimmedTotp || undefined,
      };
      const summary = await onStartMigration(req);
      setLocalSummary(summary);
      setStepUpPassword('');
      setStepUpTotp('');
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  const handleOpenLocal = async () => {
    if (openingLocal) return;
    setOpeningLocal(true);
    try {
      await onOpenLocalWorkspace();
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setOpeningLocal(false);
    }
  };

  const errorMessage = localError || (progress.phase === 'error' ? progress.error || null : null);
  const needsReauth = Boolean(errorMessage && errorMessage.includes('STEP_UP_REAUTH_REQUIRED'));
  const showPasswordInput = sourceInfo?.loggedIn && sourceInfo.hasPassword !== false;
  const showTotpInput = Boolean(sourceInfo?.loggedIn && sourceInfo.totpEnabled);
  const isPasskeyOnly = Boolean(
    sourceInfo?.loggedIn && sourceInfo.hasPasskeys && !sourceInfo.hasPassword && !sourceInfo.totpEnabled,
  );
  const showOidcFreshNote = Boolean(
    sourceInfo?.loggedIn && sourceInfo.hasPassword === false && !sourceInfo.totpEnabled && !sourceInfo.hasPasskeys,
  );
  const canCancel = progress.phase === 'downloading' || progress.phase === 'restoring';
  const omittedRemoteCount = doneSummary?.omitted_remote_attachments ?? 0;
  const activeStageIndex = isActivePhase(progress.phase) ? PROGRESS_STAGES.indexOf(progress.phase) : -1;
  const extrasTotal = doneSummary
    ? doneSummary.trusted_senders_restored +
      doneSummary.screener_senders_restored +
      doneSummary.unsubscribed_restored +
      doneSummary.notes_restored
    : 0;

  return (
    <section
      role="dialog"
      aria-modal="true"
      aria-labelledby="migration-modal-title"
      className="shell-card w-full max-w-[520px] rounded-2xl p-6"
    >
      {/* Header */}
      <div className="mb-4 flex items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-2.5">
          <div className="shell-surface-secondary mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg text-[var(--accent)]">
            <ArrowDownToLine className="size-4" />
          </div>
          <div className="min-w-0">
            <h1
              id="migration-modal-title"
              className="text-[15px] font-semibold tracking-tight text-[var(--foreground)]"
            >
              {t.migrateTitle}
            </h1>
            <p className="mt-1 text-[12px] leading-relaxed text-[var(--muted)]">{t.migrateSubtitle}</p>
          </div>
        </div>
        <button
          type="button"
          aria-label={t.close}
          disabled={inProgress}
          onClick={onClose}
          className="shell-ghost-btn -mt-1 -mr-1 flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg disabled:cursor-not-allowed disabled:opacity-40"
        >
          <Xmark className="size-4" />
        </button>
      </div>

      {/* Step 2: In Progress */}
      {inProgress && (
        <div className="space-y-4">
          <div className="shell-surface-secondary rounded-xl p-4">
            <div className="mb-3 flex items-center justify-between gap-2">
              <div className="text-[13px] font-semibold text-[var(--foreground)]">
                {t.migrateProgressTitle}
              </div>
              {typeof progress.bytesTransferred === 'number' && progress.bytesTransferred > 0 && (
                <span className="shell-status-neutral rounded-full px-2.5 py-0.5 font-mono text-[11px] tabular-nums">
                  {t.migrateTransferredLabel}: {formatBytes(progress.bytesTransferred)}
                </span>
              )}
            </div>

            <ol className="space-y-2.5">
              {PROGRESS_STAGES.map((stage, idx) => {
                const completed = idx < activeStageIndex;
                const current = idx === activeStageIndex;
                return (
                  <li
                    key={stage}
                    className={`flex items-start gap-2.5 rounded-lg px-2.5 py-2 transition-colors ${
                      current ? 'bryfo-nav-active-pill text-[var(--foreground)]' : ''
                    }`}
                  >
                    <span className="mt-0.5 flex size-4 shrink-0 items-center justify-center">
                      {completed ? (
                        <CircleCheck className="size-4 text-[var(--success)]" />
                      ) : current ? (
                        <ArrowsRotateRight className="size-4 animate-spin text-[var(--accent)]" />
                      ) : (
                        <span
                          aria-hidden="true"
                          className="size-2 rounded-full bg-[color-mix(in_oklab,var(--muted)_45%,transparent)]"
                        />
                      )}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div
                        className={`text-[12px] leading-snug ${
                          current
                            ? 'font-semibold text-[var(--foreground)]'
                            : completed
                              ? 'font-medium text-[var(--foreground)]'
                              : 'text-[var(--muted)]'
                        }`}
                      >
                        {t.migrateStages[stage]}
                      </div>
                      {current && progress.message && (
                        <div className="mt-0.5 break-words font-mono text-[11px] text-[var(--muted)] tabular-nums">
                          {progress.message}
                        </div>
                      )}
                    </div>
                  </li>
                );
              })}
            </ol>
          </div>

          {progress.fallbackLegacyExport && (
            <div className="shell-status-warning flex items-start gap-2 rounded-xl px-3 py-2 text-[11px] leading-relaxed">
              <TriangleExclamation className="mt-0.5 size-3.5 shrink-0" />
              <span>{t.migrateFallbackLegacyNote}</span>
            </div>
          )}

          <div className="flex items-center justify-between gap-2">
            <p className="text-[11px] leading-relaxed text-[var(--muted)]">{t.migrateProgressKeepOpen}</p>
            {canCancel && (
              <button
                type="button"
                disabled={cancelling}
                onClick={() => void handleCancelMigration()}
                className="shell-btn-secondary shrink-0 cursor-pointer rounded-lg px-3 py-1.5 text-[11px] font-semibold disabled:opacity-50"
              >
                {cancelling ? t.migrateCancelling : t.migrateCancelBtn}
              </button>
            )}
          </div>
        </div>
      )}

      {/* Step 3: Done Summary */}
      {!inProgress && isDone && doneSummary && (
        <div className="space-y-4">
          <div className="shell-status-success flex items-center justify-between gap-3 rounded-xl px-3.5 py-3">
            <div className="flex min-w-0 items-center gap-2.5">
              <CircleCheck className="size-5 shrink-0" />
              <span className="text-[13px] font-semibold">{t.migrateDoneTitle}</span>
            </div>
            <span className="shrink-0 rounded-md bg-[var(--surface)] px-2 py-0.5 text-[11px] font-medium text-[var(--foreground)]">
              {doneSummary.scope === 'full' ? t.migrateDoneScopeFull : t.migrateDoneScopeConfig}
            </span>
          </div>

          {/* Structured summary grid */}
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <div className="shell-surface-secondary rounded-xl p-3">
              <div className="text-[11px] font-medium text-[var(--muted)]">{t.migrateSummaryAccounts}</div>
              <div className="mt-1 font-mono text-[15px] font-semibold text-[var(--foreground)] tabular-nums">
                {doneSummary.accounts_created + doneSummary.accounts_updated}
              </div>
              <div className="mt-0.5 font-mono text-[11px] text-[var(--muted)] tabular-nums">
                {t.migrateSummaryAccountsDetail(doneSummary.accounts_created, doneSummary.accounts_updated)}
              </div>
            </div>

            <div className="shell-surface-secondary rounded-xl p-3">
              <div className="text-[11px] font-medium text-[var(--muted)]">{t.migrateSummaryCreds}</div>
              <div className="mt-1 font-mono text-[15px] font-semibold text-[var(--foreground)] tabular-nums">
                {doneSummary.accounts_credentials_restored}
              </div>
              <div className="mt-1 flex flex-wrap gap-1">
                {doneSummary.privacy_restored && (
                  <span className="shell-status-neutral rounded px-1.5 py-0.5 text-[11px] leading-none">
                    {t.migrateSummaryPrivacyRestored}
                  </span>
                )}
                {doneSummary.ai_config_restored && (
                  <span className="shell-status-neutral rounded px-1.5 py-0.5 text-[11px] leading-none">
                    {t.migrateSummaryAiRestored}
                  </span>
                )}
                {doneSummary.ai_key_restored && (
                  <span className="shell-status-neutral rounded px-1.5 py-0.5 text-[11px] leading-none">
                    {t.migrateSummaryAiKeyRestored}
                  </span>
                )}
                {doneSummary.alias_key_restored && (
                  <span className="shell-status-neutral rounded px-1.5 py-0.5 text-[11px] leading-none">
                    {t.migrateSummaryAliasKeyRestored}
                  </span>
                )}
              </div>
            </div>
          </div>

          {/* Configs breakdown */}
          <div className="shell-surface-secondary rounded-xl p-3">
            <div className="mb-2 text-[11px] font-medium text-[var(--muted)]">{t.migrateSummaryConfigs}</div>
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              <div>
                <div className="text-[11px] text-[var(--muted)]">{t.migrateSummaryConfigsLabels}</div>
                <div className="font-mono text-[13px] font-semibold text-[var(--foreground)] tabular-nums">
                  {doneSummary.labels_restored}
                </div>
              </div>
              <div>
                <div className="text-[11px] text-[var(--muted)]">{t.migrateSummaryConfigsRules}</div>
                <div className="font-mono text-[13px] font-semibold text-[var(--foreground)] tabular-nums">
                  {doneSummary.rules_restored}
                </div>
              </div>
              <div>
                <div className="text-[11px] text-[var(--muted)]">{t.migrateSummaryConfigsTemplates}</div>
                <div className="font-mono text-[13px] font-semibold text-[var(--foreground)] tabular-nums">
                  {doneSummary.templates_restored}
                </div>
              </div>
              <div>
                <div className="text-[11px] text-[var(--muted)]">{t.migrateSummaryConfigsContacts}</div>
                <div className="font-mono text-[13px] font-semibold text-[var(--foreground)] tabular-nums">
                  {doneSummary.contacts_restored}
                </div>
              </div>
            </div>
            {extrasTotal > 0 && (
              <div className="mt-2 border-t border-[color-mix(in_oklab,var(--border)_40%,transparent)] pt-2 font-mono text-[11px] text-[var(--muted)] tabular-nums">
                {t.migrateSummaryExtras}:{' '}
                {t.migrateSummaryExtrasDetail(
                  doneSummary.trusted_senders_restored,
                  doneSummary.screener_senders_restored,
                  doneSummary.unsubscribed_restored,
                  doneSummary.notes_restored,
                )}
              </div>
            )}
          </div>

          {/* Messages archive breakdown */}
          <div className="shell-surface-secondary rounded-xl p-3">
            <div className="mb-1.5 text-[11px] font-medium text-[var(--muted)]">
              {t.migrateSummaryMessages}
            </div>
            {doneSummary.scope === 'full' ||
            doneSummary.messages_imported > 0 ||
            doneSummary.messages_skipped > 0 ||
            doneSummary.messages_failed > 0 ? (
              <div className="grid grid-cols-3 gap-2">
                <div>
                  <div className="text-[11px] text-[var(--muted)]">{t.migrateSummaryMessagesImported}</div>
                  <div className="font-mono text-[13px] font-semibold text-[var(--foreground)] tabular-nums">
                    {doneSummary.messages_imported}
                  </div>
                </div>
                <div>
                  <div className="text-[11px] text-[var(--muted)]">{t.migrateSummaryMessagesSkipped}</div>
                  <div className="font-mono text-[13px] font-semibold text-[var(--foreground)] tabular-nums">
                    {doneSummary.messages_skipped}
                  </div>
                </div>
                <div>
                  <div className="text-[11px] text-[var(--muted)]">{t.migrateSummaryMessagesFailed}</div>
                  <div
                    className={`font-mono text-[13px] font-semibold tabular-nums ${
                      doneSummary.messages_failed > 0 ? 'text-[var(--danger)]' : 'text-[var(--foreground)]'
                    }`}
                  >
                    {doneSummary.messages_failed}
                  </div>
                </div>
              </div>
            ) : (
              <p className="text-[11px] leading-relaxed text-[var(--muted)]">
                {t.migrateSummaryConfigOnlyNote}
              </p>
            )}
          </div>

          {doneSummary.has_credentials_vault && !doneSummary.credentials_unlocked && (
            <div className="shell-status-warning flex items-start gap-2 rounded-xl px-3 py-2.5 text-[11px] leading-relaxed">
              <TriangleExclamation className="mt-0.5 size-4 shrink-0" />
              <span>{t.migrateVaultLockedWarning}</span>
            </div>
          )}

          {omittedRemoteCount > 0 && (
            <div className="shell-status-warning flex items-start gap-2 rounded-xl px-3 py-2.5 text-[11px] leading-relaxed">
              <TriangleExclamation className="mt-0.5 size-4 shrink-0" />
              <span>{t.migrateOmittedRemoteWarn(omittedRemoteCount)}</span>
            </div>
          )}

          {doneSummary.auth_required_accounts.length > 0 && (
            <div className="shell-status-warning rounded-xl px-3 py-2.5">
              <div className="flex items-start gap-2">
                <TriangleExclamation className="mt-0.5 size-4 shrink-0" />
                <div className="min-w-0 space-y-1">
                  <div className="text-[12px] font-semibold">{t.migrateAuthRequiredTitle}</div>
                  <p className="text-[11px] leading-relaxed opacity-90">{t.migrateAuthRequiredDesc}</p>
                  <ul className="mt-1 space-y-0.5">
                    {doneSummary.auth_required_accounts.map((email) => (
                      <li key={email} className="truncate font-mono text-[11px]">
                        • {email}
                      </li>
                    ))}
                  </ul>
                </div>
              </div>
            </div>
          )}

          <div className="flex items-center justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              className="shell-btn-secondary cursor-pointer rounded-xl px-3.5 py-2 text-[12px] font-medium"
            >
              {t.close}
            </button>
            <button
              type="button"
              disabled={openingLocal}
              onClick={() => void handleOpenLocal()}
              className="shell-btn-primary inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              <HardDrive className="size-3.5" />
              <span>{openingLocal ? t.startingBtn : t.migrateOpenLocalBtn}</span>
              <ArrowRight className="size-3.5" />
            </button>
          </div>
        </div>
      )}

      {/* Step 1: Configure & Authenticate */}
      {!inProgress && !isDone && (
        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          {remoteWorkspaces.length === 0 ? (
            <div className="shell-status-warning rounded-xl px-3.5 py-3 text-[12px] leading-relaxed">
              {t.migrateNoRemoteSources}
            </div>
          ) : (
            <>
              {/* Source workspace selector */}
              <div>
                <div className="mb-1.5 text-[12px] font-medium text-[var(--foreground)]">
                  {t.migrateSourceLabel}
                </div>
                <div role="radiogroup" aria-label={t.migrateSourceLabel} className="space-y-1.5">
                  {remoteWorkspaces.map((ws) => {
                    const selected = ws.id === selectedId;
                    return (
                      <button
                        key={ws.id}
                        type="button"
                        role="radio"
                        aria-checked={selected}
                        onClick={() => setSelectedId(ws.id)}
                        className={`relative flex w-full cursor-pointer items-center justify-between gap-3 rounded-xl px-3 py-2 text-left transition-colors ${
                          selected
                            ? 'bryfo-nav-active-pill text-[var(--foreground)]'
                            : 'shell-surface-secondary hover:bg-[var(--surface-tertiary)]'
                        }`}
                      >
                        {selected && (
                          <span
                            aria-hidden="true"
                            className="absolute top-2 bottom-2 left-0 w-[3px] rounded-r-full bg-[var(--accent)]"
                          />
                        )}
                        <div className="flex min-w-0 items-center gap-2.5">
                          {ws.kind === 'cloud' ? (
                            <BryfoLogo className="size-6 shrink-0 rounded-[6px]" />
                          ) : (
                            <span className="relative flex size-6 shrink-0 items-center justify-center rounded-[6px] bg-[var(--surface)] text-[11px] font-semibold text-[var(--foreground)]">
                              {ws.kind === 'self_hosted' ? initialsOf(ws.name) : <Server className="size-3.5" />}
                              <span
                                aria-hidden="true"
                                style={{ backgroundColor: ws.color }}
                                className="absolute -right-0.5 -bottom-0.5 size-2 rounded-full ring-1 ring-[var(--surface)]"
                              />
                            </span>
                          )}
                          <div className="min-w-0">
                            <div className="flex items-center gap-1.5">
                              <span className="truncate text-[13px] font-medium text-[var(--foreground)]">
                                {ws.name}
                              </span>
                              <span className="shell-status-neutral shrink-0 rounded px-1.5 py-0.5 text-[11px] leading-none">
                                {t.kindLabels[ws.kind]}
                              </span>
                            </div>
                            <div className="mt-0.5 truncate font-mono text-[11px] text-[var(--muted)]">
                              {ws.url}
                            </div>
                          </div>
                        </div>
                        {selected && <Check className="size-4 shrink-0 text-[var(--accent)]" />}
                      </button>
                    );
                  })}
                </div>
              </div>

              {/* Source session status */}
              {inspecting && (
                <div className="shell-surface-secondary flex items-center gap-2 rounded-xl px-3 py-2 text-[12px] text-[var(--muted)]">
                  <ArrowsRotateRight className="size-3.5 animate-spin text-[var(--accent)]" />
                  <span>{t.migrateInspecting}</span>
                </div>
              )}

              {!inspecting && sourceInfo && !sourceInfo.loggedIn && (
                <div className="shell-status-warning flex flex-col gap-2.5 rounded-xl px-3.5 py-3">
                  <div className="flex items-start gap-2">
                    <TriangleExclamation className="mt-0.5 size-4 shrink-0" />
                    <div className="min-w-0 space-y-0.5">
                      <div className="text-[12px] font-semibold">{t.migrateNotLoggedInTitle}</div>
                      <p className="text-[11px] leading-relaxed opacity-90">{t.migrateNotLoggedInDesc}</p>
                      {sourceInfo.error && (
                        <p className="mt-0.5 break-words font-mono text-[11px] opacity-80">
                          {sourceInfo.error}
                        </p>
                      )}
                    </div>
                  </div>
                  <div className="flex flex-wrap justify-end gap-2">
                    <button
                      type="button"
                      onClick={handleRecheckSession}
                      className="shell-btn-secondary inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-3 py-1.5 text-[11px] font-medium"
                    >
                      <ArrowsRotateRight className="size-3.5" />
                      <span>{t.migrateRecheckBtn}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => onFocusSourceWorkspace(selectedId)}
                      className="shell-btn-secondary inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-3 py-1.5 text-[11px] font-semibold"
                    >
                      <Cloud className="size-3.5" />
                      <span>{t.migrateGoSignInBtn}</span>
                      <ArrowRight className="size-3.5" />
                    </button>
                  </div>
                </div>
              )}

              {!inspecting && sourceInfo?.loggedIn && (
                <div className="shell-status-success flex items-center justify-between gap-2 rounded-xl px-3 py-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <CircleCheck className="size-4 shrink-0" />
                    <span className="shrink-0 text-[11px] font-medium">{t.migrateLoggedInLabel}</span>
                    <span className="truncate font-mono text-[12px] font-semibold">
                      {sourceInfo.email || sourceInfo.displayName || '—'}
                    </span>
                  </div>
                  {sourceInfo.displayName &&
                    sourceInfo.email &&
                    sourceInfo.displayName !== sourceInfo.email && (
                      <span className="hidden shrink-0 text-[11px] opacity-85 sm:inline">
                        {sourceInfo.displayName}
                      </span>
                    )}
                </div>
              )}

              {/* Migration scope 2-card choice */}
              <div>
                <div className="mb-1.5 text-[12px] font-medium text-[var(--foreground)]">
                  {t.migrateScopeLabel}
                </div>
                <div role="radiogroup" aria-label={t.migrateScopeLabel} className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                  {(
                    [
                      {
                        value: 'config_only' as const,
                        title: t.migrateScopeConfigTitle,
                        tag: t.migrateScopeConfigTag,
                        desc: t.migrateScopeConfigDesc,
                      },
                      {
                        value: 'full' as const,
                        title: t.migrateScopeFullTitle,
                        tag: undefined,
                        desc: t.migrateScopeFullDesc,
                      },
                    ] as const
                  ).map((opt) => {
                    const selected = scope === opt.value;
                    return (
                      <button
                        key={opt.value}
                        type="button"
                        role="radio"
                        aria-checked={selected}
                        onClick={() => setScope(opt.value)}
                        className={`flex cursor-pointer flex-col items-start gap-1.5 rounded-xl p-3 text-left transition-colors ${
                          selected
                            ? 'bryfo-nav-active-pill text-[var(--foreground)]'
                            : 'shell-surface-secondary hover:bg-[var(--surface-tertiary)]'
                        }`}
                      >
                        <div className="flex w-full items-center justify-between gap-1.5">
                          <div className="flex min-w-0 items-center gap-1.5">
                            <span className="text-[12px] font-semibold text-[var(--foreground)]">
                              {opt.title}
                            </span>
                            {opt.tag && (
                              <span className="shell-status-neutral shrink-0 rounded px-1.5 py-0.5 text-[11px] leading-none font-medium">
                                {opt.tag}
                              </span>
                            )}
                          </div>
                          <span
                            aria-hidden="true"
                            className={`flex size-4 shrink-0 items-center justify-center rounded-full border ${
                              selected
                                ? 'border-[var(--accent)] bg-[var(--accent)] text-[var(--accent-foreground)]'
                                : 'border-[var(--field-border)] bg-[var(--surface)]'
                            }`}
                          >
                            {selected && <Check className="size-2.5" />}
                          </span>
                        </div>
                        <p className="text-[11px] leading-relaxed text-[var(--muted)]">{opt.desc}</p>
                      </button>
                    );
                  })}
                </div>
              </div>

              {/* Credentials checkbox + security note */}
              <div className="shell-surface-secondary space-y-1.5 rounded-xl p-3">
                <label className="flex cursor-pointer items-start gap-2.5 text-[12px] text-[var(--foreground)]">
                  <input
                    type="checkbox"
                    checked={includeCredentials}
                    onChange={(e) => setIncludeCredentials(e.target.checked)}
                    className="mt-0.5 size-4 shrink-0 accent-[var(--accent)]"
                  />
                  <span className="font-medium leading-snug">{t.migrateIncludeCredsLabel}</span>
                </label>
                <div className="flex items-start gap-1.5 pl-6 text-[11px] leading-relaxed text-[var(--muted)]">
                  <ShieldCheck className="mt-0.5 size-3.5 shrink-0 text-[var(--success)]" />
                  <span>{t.migrateIncludeCredsNote}</span>
                </div>
              </div>

              {/* Step-Up Verification */}
              {sourceInfo?.loggedIn && (
                <div className="shell-surface-secondary space-y-2.5 rounded-xl p-3">
                  <div className="flex items-center gap-1.5 text-[12px] font-semibold text-[var(--foreground)]">
                    <Lock className="size-3.5 text-[var(--muted)]" />
                    <span>{t.migrateStepUpTitle}</span>
                  </div>

                  {showPasswordInput && (
                    <div>
                      <label
                        htmlFor="bryfo-migrate-password"
                        className="mb-1 block text-[11px] font-medium text-[var(--foreground)]"
                      >
                        {t.migratePasswordLabel}
                      </label>
                      <input
                        id="bryfo-migrate-password"
                        type="password"
                        autoComplete="current-password"
                        value={stepUpPassword}
                        onChange={(e) => setStepUpPassword(e.target.value)}
                        placeholder={t.migratePasswordPlaceholder}
                        className="shell-input w-full px-3 py-2 text-[12px]"
                      />
                    </div>
                  )}

                  {showTotpInput && (
                    <div>
                      <label
                        htmlFor="bryfo-migrate-totp"
                        className="mb-1 block text-[11px] font-medium text-[var(--foreground)]"
                      >
                        {t.migrateTotpLabel}
                      </label>
                      <input
                        id="bryfo-migrate-totp"
                        type="text"
                        autoComplete="one-time-code"
                        value={stepUpTotp}
                        onChange={(e) => setStepUpTotp(e.target.value)}
                        placeholder={t.migrateTotpPlaceholder}
                        className="shell-input w-full px-3 py-2 font-mono text-[12px] tabular-nums"
                      />
                    </div>
                  )}

                  {isPasskeyOnly && (
                    <div className="shell-status-warning flex items-start gap-2 rounded-lg px-2.5 py-2 text-[11px] leading-relaxed">
                      <TriangleExclamation className="mt-0.5 size-3.5 shrink-0" />
                      <span>{t.migratePasskeyOnlyHint}</span>
                    </div>
                  )}

                  {showOidcFreshNote && (
                    <p className="text-[11px] leading-relaxed text-[var(--muted)]">{t.migrateOidcFreshNote}</p>
                  )}
                </div>
              )}
            </>
          )}

          {errorMessage && (
            <div className="shell-status-danger flex flex-col gap-2 rounded-xl px-3 py-2.5 text-[11px] leading-relaxed">
              <div className="flex items-start gap-2">
                <TriangleExclamation className="mt-0.5 size-4 shrink-0" />
                <div className="min-w-0 space-y-0.5">
                  <div className="break-words font-medium">{errorMessage}</div>
                  <div className="opacity-85">{t.migrateRetryHint}</div>
                </div>
              </div>
              {needsReauth && selectedId && (
                <div className="flex justify-end">
                  <button
                    type="button"
                    onClick={() => onFocusSourceWorkspace(selectedId)}
                    className="shell-btn-secondary inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-3 py-1.5 text-[11px] font-semibold"
                  >
                    <Cloud className="size-3.5" />
                    <span>{t.migrateReauthBtn}</span>
                    <ArrowRight className="size-3.5" />
                  </button>
                </div>
              )}
            </div>
          )}

          <div className="flex items-center justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              className="shell-btn-secondary cursor-pointer rounded-xl px-3.5 py-2 text-[12px] font-medium"
            >
              {t.cancel}
            </button>
            <button
              type="submit"
              disabled={!selectedId || inspecting || !sourceInfo?.loggedIn || isPasskeyOnly || submitting}
              className="shell-btn-primary inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              <ArrowDownToLine className="size-3.5" />
              <span>{submitting ? t.migrateStartingBtn : t.migrateStartBtn}</span>
            </button>
          </div>
        </form>
      )}
    </section>
  );
}
