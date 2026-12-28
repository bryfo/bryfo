import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import {
  ArrowDownToLine,
  ArrowsRotateRight,
  Check,
  CircleCheck,
  Cloud,
  Copy,
  FolderOpen,
  Gear,
  HardDrive,
  Play,
  Plus,
  ShieldExclamation,
  Stop,
  TrashBin,
  TriangleExclamation,
  Xmark,
} from '@gravity-ui/icons';
import type {
  BryfoAppearance,
  BryfoShellBridge,
  BryfoSkin,
  DesktopMigrationRequest,
  DesktopMigrationSummary,
  DiscoveryResult,
  MigrationProgress,
  MigrationSourceInspectResult,
  RailMode,
  ShellStateSnapshot,
  WorkspaceConfig,
} from '../shared/types';
import { BryfoLogo } from './BryfoLogo';
import { MigrationModal } from './MigrationModal';
import { OnboardingView } from './OnboardingView';
import { TitleBar } from './TitleBar';
import { getShellMessages } from './i18n';

declare global {
  interface Window {
    __BRYFO_SHELL__?: BryfoShellBridge;
  }
}

// 36px item + 4px gap = 40px, matching web/src/components/Sidebar.tsx collapsed rail stride
const RAIL_ITEM_STRIDE = 40;
const VALID_SKINS = new Set<BryfoSkin>(['contrast', 'default', 'glass', 'mouve', 'brutalism']);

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

function getPreviewOverrides(): {
  appearance?: Partial<BryfoAppearance>;
  modal?: 'add' | 'settings' | 'cert' | 'migrate';
  onboarding?: boolean;
  railHidden?: boolean;
} {
  if (typeof window === 'undefined' || window.__BRYFO_SHELL__) return {};
  const params = new URLSearchParams(window.location.search);
  const skinParam = params.get('skin');
  const themeParam = params.get('theme');
  const langParam = params.get('lang');
  const modalParam = params.get('modal');
  const onboardingParam = params.get('onboarding');
  const railParam = params.get('rail');
  const appearance: Partial<BryfoAppearance> = {};
  if (skinParam && VALID_SKINS.has(skinParam as BryfoSkin)) {
    appearance.skin = skinParam as BryfoSkin;
  }
  if (themeParam === 'light' || themeParam === 'dark') {
    appearance.resolvedTheme = themeParam;
  }
  if (langParam === 'zh-CN' || langParam === 'en') {
    appearance.lang = langParam;
  }
  const modal =
    modalParam === 'add' ||
    modalParam === 'settings' ||
    modalParam === 'cert' ||
    modalParam === 'migrate'
      ? modalParam
      : undefined;
  return {
    appearance,
    modal,
    onboarding: onboardingParam === '1',
    railHidden: railParam === 'hidden',
  };
}

function buildFallbackAppearance(): BryfoAppearance {
  const prefersDark =
    typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches;
  const isZh =
    typeof navigator !== 'undefined' && (navigator.language || '').toLowerCase().startsWith('zh');
  return {
    resolvedTheme: prefersDark ? 'dark' : 'light',
    skin: 'contrast',
    lang: isZh ? 'zh-CN' : 'en',
  };
}

function buildPreviewSnapshot(overrides: ReturnType<typeof getPreviewOverrides>): ShellStateSnapshot {
  const base = buildFallbackAppearance();
  const appearance: BryfoAppearance = {
    resolvedTheme: overrides.appearance?.resolvedTheme ?? base.resolvedTheme,
    skin: overrides.appearance?.skin ?? base.skin,
    lang: overrides.appearance?.lang ?? base.lang,
  };
  const workspaces: WorkspaceConfig[] = overrides.onboarding
    ? []
    : overrides.railHidden
      ? [
          {
            id: 'bryfo-cloud',
            name: 'Bryfo Cloud',
            url: 'https://app.bryfo.com',
            kind: 'cloud',
            color: '#0038a8',
            deploymentMode: 'cloud',
            unreadCount: 3,
            createdAt: '2026-12-27T00:00:00Z',
          },
        ]
      : [
          {
            id: 'bryfo-cloud',
            name: 'Bryfo Cloud',
            url: 'https://app.bryfo.com',
            kind: 'cloud',
            color: '#0038a8',
            deploymentMode: 'cloud',
            unreadCount: 3,
            createdAt: '2026-12-27T00:00:00Z',
          },
          {
            id: 'bryfo-local',
            name: 'Bryfo Local',
            url: 'http://127.0.0.1:18470',
            kind: 'local',
            color: '#005a2b',
            deploymentMode: 'local',
            createdAt: '2026-12-27T00:00:00Z',
          },
          {
            id: 'ws-nas',
            name: '家庭 NAS',
            url: 'https://mail.home.example',
            kind: 'self_hosted',
            color: '#7c3aed',
            deploymentMode: 'self_hosted',
            unreadCount: 12,
            createdAt: '2026-12-27T00:00:00Z',
          },
        ];

  return {
    onboardingCompleted: !overrides.onboarding,
    railVisible: !overrides.onboarding && !overrides.railHidden,
    windowMaximized: false,
    windowFullScreen: false,
    updateState: {
      status: 'idle',
      canAutoInstall: false,
      releaseUrl: 'https://github.com/bryfo/bryfo/releases/latest',
    },
    workspaces,
    activeWorkspaceId: workspaces[0]?.id ?? '',
    settings: {
      localPort: 18470,
      hibernateAfterMinutes: 30,
      trayHibernateAfterMinutes: 5,
      minimizeToTray: true,
      defaultCloudUrl: 'https://app.bryfo.com',
      railMode: 'auto',
    },
    pendingCertPrompt:
      overrides.modal === 'cert'
        ? {
            requestId: 'preview-cert',
            workspaceId: 'ws-nas',
            hostPort: 'mail.home.example:443',
            url: 'https://mail.home.example',
            subjectName: 'CN=mail.home.example',
            issuerName: 'CN=Home Self-Signed CA',
            fingerprintSha256: 'sha256/4F8E9B2C1D0A7E6F5C4B3A291817161514131211',
            errorCode: 'ERR_CERT_AUTHORITY_INVALID',
          }
        : null,
    localEngine: {
      state: overrides.onboarding ? 'stopped' : 'running',
      port: 18470,
      url: 'http://127.0.0.1:18470',
      mcpUrl: 'http://127.0.0.1:18470/mcp',
    },
    appearance,
    appVersion: '0.1.0',
    platform: 'linux',
  };
}

export function ShellApp() {
  const shellApi = window.__BRYFO_SHELL__;
  const [previewOverrides] = useState(() => getPreviewOverrides());
  const [snapshot, setSnapshot] = useState<ShellStateSnapshot | null>(() =>
    shellApi ? null : buildPreviewSnapshot(previewOverrides),
  );
  const [switcherOpen, setSwitcherOpen] = useState(() => previewOverrides.modal === 'add');
  const [settingsOpen, setSettingsOpen] = useState(() => previewOverrides.modal === 'settings');
  const [migrationOpen, setMigrationOpen] = useState(() => previewOverrides.modal === 'migrate');
  const [migrationProgress, setMigrationProgress] = useState<MigrationProgress>({ phase: 'idle' });
  const [reopenedOnboarding, setReopenedOnboarding] = useState(false);

  // Add self-hosted server form state
  const [serverUrl, setServerUrl] = useState('');
  const [serverName, setServerName] = useState('');
  const [probing, setProbing] = useState(false);
  const [probeResult, setProbeResult] = useState<DiscoveryResult | null>(null);
  const [adding, setAdding] = useState(false);
  const [enablingLocal, setEnablingLocal] = useState(false);
  const [enablingCloud, setEnablingCloud] = useState(false);
  const [switcherError, setSwitcherError] = useState<string | null>(null);
  const [mcpCopied, setMcpCopied] = useState(false);

  // Settings form state
  const [localPortInput, setLocalPortInput] = useState('18470');
  const [hibernateInput, setHibernateInput] = useState('30');
  const [trayHibernateInput, setTrayHibernateInput] = useState('5');
  const [minimizeToTray, setMinimizeToTray] = useState(true);
  const [railMode, setRailMode] = useState<RailMode>('auto');
  const wasSettingsOpenRef = useRef(false);

  useEffect(() => {
    if (!shellApi) return;
    let alive = true;
    void shellApi.getState().then((s) => {
      if (!alive) return;
      setSnapshot(s);
      setLocalPortInput(String(s.settings.localPort));
      setHibernateInput(String(s.settings.hibernateAfterMinutes));
      setTrayHibernateInput(String(s.settings.trayHibernateAfterMinutes ?? 5));
      setMinimizeToTray(s.settings.minimizeToTray);
      setRailMode(s.settings.railMode ?? 'auto');
    });
    const unsubState = shellApi.onStateChange((next) => {
      setSnapshot(next);
    });
    const unsubMigration = shellApi.onMigrationProgress((progress) => {
      setMigrationProgress(progress);
    });
    const unsubCmd = shellApi.onShellCommand((cmd) => {
      if (cmd.kind === 'open-switcher') {
        setSettingsOpen(false);
        setMigrationOpen(false);
        setReopenedOnboarding(false);
        setSwitcherError(null);
        setSwitcherOpen(true);
      } else if (cmd.kind === 'open-settings') {
        setSwitcherOpen(false);
        setMigrationOpen(false);
        setReopenedOnboarding(false);
        setSettingsOpen(true);
      } else if (cmd.kind === 'open-onboarding') {
        setSwitcherOpen(false);
        setSettingsOpen(false);
        setMigrationOpen(false);
        setReopenedOnboarding(true);
      } else if (cmd.kind === 'open-migration') {
        setSwitcherOpen(false);
        setSettingsOpen(false);
        setReopenedOnboarding(false);
        setMigrationProgress((prev) =>
          prev.phase === 'authenticating' ||
          prev.phase === 'downloading' ||
          prev.phase === 'starting_local' ||
          prev.phase === 'restoring'
            ? prev
            : { phase: 'idle' },
        );
        setMigrationOpen(true);
      }
    });
    return () => {
      alive = false;
      unsubState();
      unsubMigration();
      unsubCmd();
    };
  }, [shellApi]);

  // Synchronize settings fields only when the Settings modal opens (avoid clobbering edits on live state ticks)
  useEffect(() => {
    if (settingsOpen && !wasSettingsOpenRef.current && snapshot) {
      setLocalPortInput(String(snapshot.settings.localPort));
      setHibernateInput(String(snapshot.settings.hibernateAfterMinutes));
      setTrayHibernateInput(String(snapshot.settings.trayHibernateAfterMinutes ?? 5));
      setMinimizeToTray(snapshot.settings.minimizeToTray);
      setRailMode(snapshot.settings.railMode ?? 'auto');
    }
    wasSettingsOpenRef.current = settingsOpen;
  }, [settingsOpen, snapshot]);

  const appearance = snapshot?.appearance ?? buildFallbackAppearance();
  const t = getShellMessages(appearance.lang);

  // Synchronize HTML root classes, data-skin, color-scheme, and lang with active workspace
  useEffect(() => {
    const root = document.documentElement;
    root.classList.remove('light', 'dark');
    root.classList.add(appearance.resolvedTheme);
    root.setAttribute('data-theme', appearance.resolvedTheme);
    root.setAttribute('data-skin', appearance.skin);
    root.lang = appearance.lang;
    const meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
    if (meta) {
      meta.content = appearance.resolvedTheme;
    }
  }, [appearance.resolvedTheme, appearance.skin, appearance.lang]);

  const certPrompt = snapshot?.pendingCertPrompt ?? null;
  const onboardingActive = Boolean(snapshot && (!snapshot.onboardingCompleted || reopenedOnboarding));
  const showOnboarding = onboardingActive && !certPrompt;
  const hideRail = !snapshot || !snapshot.railVisible || onboardingActive;

  const migrationInProgress =
    migrationProgress.phase === 'authenticating' ||
    migrationProgress.phase === 'downloading' ||
    migrationProgress.phase === 'starting_local' ||
    migrationProgress.phase === 'restoring';

  const anyModalOpen =
    switcherOpen ||
    settingsOpen ||
    migrationOpen ||
    reopenedOnboarding ||
    Boolean(certPrompt) ||
    Boolean(snapshot && !snapshot.onboardingCompleted);

  useEffect(() => {
    if (!shellApi) return;
    void shellApi.setModalOverlayActive(anyModalOpen);
  }, [shellApi, anyModalOpen]);

  // Escape key closes switcher / settings / migration (when not actively mid-transfer) / reopened onboarding
  useEffect(() => {
    const canDismissReopened = reopenedOnboarding && Boolean(snapshot?.onboardingCompleted);
    const canDismissMigration = migrationOpen && !migrationInProgress;
    if (!switcherOpen && !settingsOpen && !canDismissMigration && !canDismissReopened) return;
    const onKeyDown = (evt: KeyboardEvent) => {
      if (evt.key === 'Escape') {
        setSwitcherOpen(false);
        setSettingsOpen(false);
        if (canDismissMigration) {
          setMigrationOpen(false);
        }
        if (canDismissReopened) {
          setReopenedOnboarding(false);
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [switcherOpen, settingsOpen, migrationOpen, migrationInProgress, reopenedOnboarding, snapshot?.onboardingCompleted]);

  const handleToggleTheme = () => {
    const nextTheme = appearance.resolvedTheme === 'dark' ? 'light' : 'dark';
    setSnapshot((prev) =>
      prev
        ? {
            ...prev,
            appearance: { ...prev.appearance, resolvedTheme: nextTheme },
          }
        : prev,
    );
    void shellApi?.setShellAppearancePreference({ resolvedTheme: nextTheme });
  };

  const handleToggleLang = () => {
    const nextLang = appearance.lang === 'zh-CN' ? 'en' : 'zh-CN';
    setSnapshot((prev) =>
      prev
        ? {
            ...prev,
            appearance: { ...prev.appearance, lang: nextLang },
          }
        : prev,
    );
    void shellApi?.setShellAppearancePreference({ lang: nextLang });
  };

  const handleDiscoverServer = async (url: string): Promise<DiscoveryResult> => {
    if (!shellApi) {
      return {
        ok: false,
        normalizedUrl: url.trim(),
        siteName: '',
        deploymentMode: 'self_hosted',
        serverVersion: '',
        oidcEnabled: false,
        oidcProviderName: '',
        desktopCapabilities: { oauth_exchange: false, mail_oauth_desktop: false },
        error: 'Preview mode: desktop bridge unavailable',
      };
    }
    return shellApi.discoverServer(url);
  };

  const handleProbe = async () => {
    if (!serverUrl.trim()) return;
    setProbing(true);
    setProbeResult(null);
    setSwitcherError(null);
    try {
      const res = await handleDiscoverServer(serverUrl);
      setProbeResult(res);
      if (res.ok && !serverName.trim()) {
        setServerName(res.siteName);
      }
    } catch (err) {
      setSwitcherError(err instanceof Error ? err.message : String(err));
    } finally {
      setProbing(false);
    }
  };

  const handleAddSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!shellApi || !serverUrl.trim()) return;
    setAdding(true);
    setSwitcherError(null);
    try {
      const targetUrl = probeResult?.ok ? probeResult.normalizedUrl : serverUrl.trim();
      await shellApi.addWorkspace({
        name: serverName.trim() || probeResult?.siteName || targetUrl,
        url: targetUrl,
        kind: probeResult?.deploymentMode === 'cloud' ? 'cloud' : 'self_hosted',
      });
      setServerUrl('');
      setServerName('');
      setProbeResult(null);
      setSwitcherOpen(false);
    } catch (err) {
      setSwitcherError(err instanceof Error ? err.message : String(err));
    } finally {
      setAdding(false);
    }
  };

  const handleEnableLocal = async () => {
    if (!shellApi) return;
    setEnablingLocal(true);
    setSwitcherError(null);
    try {
      await shellApi.enableLocalWorkspace();
      setSwitcherOpen(false);
      setSettingsOpen(false);
    } catch (err) {
      setSwitcherError(err instanceof Error ? err.message : String(err));
    } finally {
      setEnablingLocal(false);
    }
  };

  const handleEnableCloud = async () => {
    if (!shellApi) return;
    setEnablingCloud(true);
    setSwitcherError(null);
    try {
      await shellApi.enableCloudWorkspace();
      setSwitcherOpen(false);
      setSettingsOpen(false);
    } catch (err) {
      setSwitcherError(err instanceof Error ? err.message : String(err));
    } finally {
      setEnablingCloud(false);
    }
  };

  const handleOnboardingLocal = async () => {
    if (!shellApi) return;
    await shellApi.completeOnboardingLocal();
    setReopenedOnboarding(false);
  };

  const handleOnboardingCloud = async () => {
    if (!shellApi) return;
    await shellApi.completeOnboardingCloud();
    setReopenedOnboarding(false);
  };

  const handleOnboardingSelfHosted = async (input: { name: string; url: string }) => {
    if (!shellApi) return;
    await shellApi.completeOnboardingSelfHosted(input);
    setReopenedOnboarding(false);
  };

  const handleReopenOnboarding = () => {
    setSettingsOpen(false);
    setSwitcherOpen(false);
    setMigrationOpen(false);
    setReopenedOnboarding(true);
    void shellApi?.reopenOnboarding();
  };

  const handleOpenMigration = () => {
    setSettingsOpen(false);
    setSwitcherOpen(false);
    setReopenedOnboarding(false);
    if (!migrationInProgress) {
      setMigrationProgress({ phase: 'idle' });
    }
    setMigrationOpen(true);
  };

  const handleInspectMigrationSource = useCallback(
    async (workspaceId: string): Promise<MigrationSourceInspectResult> => {
      if (!shellApi) {
        return {
          loggedIn: true,
          email: 'demo@example.com',
          displayName: 'Demo User',
          hasPassword: true,
          totpEnabled: workspaceId === 'ws-nas',
        };
      }
      return shellApi.inspectMigrationSource(workspaceId);
    },
    [shellApi],
  );

  const handleStartMigration = async (
    req: DesktopMigrationRequest,
  ): Promise<DesktopMigrationSummary> => {
    if (!shellApi) {
      throw new Error('Preview mode: desktop bridge unavailable');
    }
    return shellApi.startWorkspaceMigration(req);
  };

  const handleOpenLocalAfterMigration = async () => {
    setMigrationOpen(false);
    setMigrationProgress({ phase: 'idle' });
    if (shellApi) {
      await shellApi.enableLocalWorkspace();
    }
  };

  const handleFocusSourceWorkspace = (workspaceId: string) => {
    setMigrationOpen(false);
    void shellApi?.selectWorkspace(workspaceId);
  };

  const handleCopyMcpUrl = async (mcpUrl: string) => {
    try {
      await navigator.clipboard.writeText(mcpUrl);
      setMcpCopied(true);
      window.setTimeout(() => setMcpCopied(false), 1800);
    } catch {
      // ignore clipboard failures in restricted environments
    }
  };

  const handleSaveSettings = async (e: FormEvent) => {
    e.preventDefault();
    const port = Number.parseInt(localPortInput, 10);
    const hibernate = Number.parseInt(hibernateInput, 10);
    const trayHibernate = Number.parseInt(trayHibernateInput, 10);
    const nextSettings = {
      localPort: Number.isFinite(port) ? port : 18470,
      hibernateAfterMinutes: Number.isFinite(hibernate) ? hibernate : 30,
      trayHibernateAfterMinutes: Number.isFinite(trayHibernate) && trayHibernate >= 0 ? trayHibernate : 5,
      minimizeToTray,
      railMode,
    };
    if (shellApi) {
      await shellApi.updateSettings(nextSettings);
    } else {
      setSnapshot((prev) =>
        prev
          ? {
              ...prev,
              railVisible: railMode === 'always' || prev.workspaces.length > 1,
              settings: { ...prev.settings, ...nextSettings },
            }
          : prev,
      );
    }
    setSettingsOpen(false);
  };

  const workspaces: WorkspaceConfig[] = snapshot?.workspaces ?? [];
  const activeId = snapshot?.activeWorkspaceId ?? '';
  const activeIndex = workspaces.findIndex((w) => w.id === activeId);
  const activeWorkspace = activeIndex >= 0 ? workspaces[activeIndex] : null;
  const localEngine = snapshot?.localEngine ?? { state: 'stopped' as const };
  const updateState = snapshot?.updateState ?? { status: 'idle' as const };
  const hasLocalWorkspace = workspaces.some((w) => w.kind === 'local');
  const hasCloudWorkspace = workspaces.some((w) => w.kind === 'cloud');
  const remoteWorkspaces = workspaces.filter((w) => w.kind === 'cloud' || w.kind === 'self_hosted');
  const parsedLocalPort = Number.parseInt(localPortInput, 10);
  const localPortDirty =
    Number.isFinite(parsedLocalPort) &&
    snapshot &&
    (parsedLocalPort !== snapshot.settings.localPort ||
      (localEngine.state === 'running' &&
        typeof localEngine.port === 'number' &&
        parsedLocalPort !== localEngine.port));

  const engineBadgeClass =
    localEngine.state === 'running'
      ? 'shell-status-success'
      : localEngine.state === 'error'
        ? 'shell-status-danger'
        : 'shell-status-neutral';

  return (
    <div className="flex h-screen w-screen flex-col overflow-hidden bg-[var(--background)] text-[var(--foreground)] select-none">
      {/* Custom 36px Frameless TitleBar (syncs all 5 skins x light/dark + right window controls) */}
      <TitleBar
        platform={snapshot?.platform ?? 'linux'}
        lang={appearance.lang}
        isMaximized={Boolean(snapshot?.windowMaximized)}
        isFullScreen={Boolean(snapshot?.windowFullScreen)}
        onboardingActive={onboardingActive}
        activeWorkspace={
          activeWorkspace
            ? { name: activeWorkspace.name, kind: activeWorkspace.kind, url: activeWorkspace.url }
            : null
        }
        localEngineRunning={localEngine.state === 'running'}
        updateState={updateState}
        showUtilityActions={Boolean(snapshot?.onboardingCompleted && !onboardingActive)}
        onOpenSwitcher={() => {
          setSettingsOpen(false);
          setMigrationOpen(false);
          setReopenedOnboarding(false);
          setSwitcherOpen((v) => !v);
        }}
        onReloadWorkspace={() => void shellApi?.reloadActiveWorkspace()}
        onOpenSettings={() => {
          setSwitcherOpen(false);
          setMigrationOpen(false);
          setReopenedOnboarding(false);
          setSettingsOpen((v) => !v);
        }}
        onOpenUpdate={() => {
          setSwitcherOpen(false);
          setMigrationOpen(false);
          setReopenedOnboarding(false);
          setSettingsOpen(true);
        }}
        onMinimize={() => void shellApi?.windowMinimize()}
        onToggleMaximize={() => {
          if (shellApi) {
            void shellApi.windowToggleMaximize();
          } else {
            setSnapshot((prev) => (prev ? { ...prev, windowMaximized: !prev.windowMaximized } : prev));
          }
        }}
        onClose={() => void shellApi?.windowClose()}
      />

      <div className="flex min-h-0 flex-1 overflow-hidden">
      {/* 56px Left Workspace Rail — hidden during onboarding or auto-hidden on single workspace */}
      {!hideRail && (
        <aside
          aria-label={t.workspacesAria}
          className="shell-rail flex w-14 shrink-0 flex-col items-center justify-between py-3"
        >
          <div className="flex flex-col items-center">
            {/* Active workspace stack with GPU translate3d pill & 3px accent bar */}
            <div className="relative flex flex-col items-center gap-1">
              {activeIndex >= 0 && (
                <>
                  <span
                    aria-hidden="true"
                    style={{ transform: `translate3d(0, ${activeIndex * RAIL_ITEM_STRIDE}px, 0)` }}
                    className="bryfo-nav-active-pill pointer-events-none absolute top-0 left-0 size-9 rounded-xl transition-transform duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] will-change-transform"
                  />
                  <span
                    aria-hidden="true"
                    style={{ transform: `translate3d(0, ${activeIndex * RAIL_ITEM_STRIDE + 8}px, 0)` }}
                    className="pointer-events-none absolute top-0 -left-2.5 h-5 w-[3px] rounded-r-full bg-[var(--accent)] transition-transform duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] will-change-transform"
                  />
                </>
              )}

              {workspaces.map((ws) => {
                const active = ws.id === activeId;
                const unread = ws.unreadCount ?? 0;
                return (
                  <button
                    key={ws.id}
                    type="button"
                    title={`${ws.name} · ${ws.url}`}
                    aria-label={ws.name}
                    aria-current={active ? 'page' : undefined}
                    onClick={() => {
                      setSwitcherOpen(false);
                      setSettingsOpen(false);
                      setMigrationOpen(false);
                      setReopenedOnboarding(false);
                      void shellApi?.selectWorkspace(ws.id);
                    }}
                    className={`relative z-10 flex size-9 cursor-pointer items-center justify-center rounded-xl transition-colors duration-150 ${
                      active
                        ? 'text-[var(--foreground)]'
                        : 'text-[var(--muted)] hover:bg-[color-mix(in_oklab,var(--default)_65%,transparent)] hover:text-[var(--foreground)]'
                    }`}
                  >
                    {ws.kind === 'cloud' ? (
                      <BryfoLogo className="size-6 rounded-[6px]" />
                    ) : ws.kind === 'local' ? (
                      <span className="relative flex items-center justify-center">
                        <HardDrive className="size-4" />
                        {localEngine.state === 'running' && (
                          <span
                            aria-hidden="true"
                            className="absolute -right-1 -bottom-1 size-2 rounded-full bg-[var(--success)] ring-2 ring-[var(--surface)]"
                          />
                        )}
                      </span>
                    ) : (
                      <span className="relative flex size-7 items-center justify-center rounded-lg bg-[var(--surface-secondary)] text-[12px] font-semibold tracking-tight text-[var(--foreground)]">
                        {initialsOf(ws.name)}
                        <span
                          aria-hidden="true"
                          style={{ backgroundColor: ws.color }}
                          className="absolute -right-0.5 -bottom-0.5 size-2 rounded-full ring-2 ring-[var(--surface)]"
                        />
                      </span>
                    )}

                    {unread > 0 && (
                      <span className="absolute -top-1.5 -right-2 flex h-4 min-w-4 items-center justify-center rounded-full bg-[var(--accent)] px-1 text-[11px] leading-none font-semibold text-[var(--accent-foreground)] tabular-nums ring-2 ring-[var(--surface)]">
                        {unread > 99 ? '99+' : unread}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>

            <div className="shell-divider my-2.5 h-px w-6" />

            <div className="flex flex-col items-center gap-1">
              <button
                type="button"
                title={t.switcherTitle}
                aria-label={t.switcherTitle}
                onClick={() => {
                  setSettingsOpen(false);
                  setMigrationOpen(false);
                  setReopenedOnboarding(false);
                  setSwitcherError(null);
                  setSwitcherOpen((v) => !v);
                }}
                className={`flex size-9 cursor-pointer items-center justify-center rounded-xl ${
                  switcherOpen ? 'bryfo-nav-active-pill text-[var(--foreground)]' : 'shell-ghost-btn'
                }`}
              >
                <Plus className="size-4" />
              </button>

              {!hasLocalWorkspace && (
                <button
                  type="button"
                  title={t.localModeRail}
                  aria-label={t.localModeRail}
                  disabled={enablingLocal}
                  onClick={() => void handleEnableLocal()}
                  className="shell-ghost-btn flex size-9 cursor-pointer items-center justify-center rounded-xl disabled:opacity-50"
                >
                  <HardDrive className="size-4" />
                </button>
              )}
            </div>
          </div>

          <div className="flex flex-col items-center gap-1">
            <div className="shell-divider mb-1.5 h-px w-6" />
            <button
              type="button"
              title={t.reloadWorkspace}
              aria-label={t.reloadWorkspace}
              onClick={() => void shellApi?.reloadActiveWorkspace()}
              className="shell-ghost-btn flex size-9 cursor-pointer items-center justify-center rounded-xl"
            >
              <ArrowsRotateRight className="size-4" />
            </button>
            <button
              type="button"
              title={t.desktopSettings}
              aria-label={t.desktopSettings}
              onClick={() => {
                setSwitcherOpen(false);
                setMigrationOpen(false);
                setReopenedOnboarding(false);
                setSettingsOpen((v) => !v);
              }}
              className={`flex size-9 cursor-pointer items-center justify-center rounded-xl ${
                settingsOpen ? 'bryfo-nav-active-pill text-[var(--foreground)]' : 'shell-ghost-btn'
              }`}
            >
              <Gear className="size-4" />
            </button>
          </div>
        </aside>
      )}

      {/* Main Content Area (WebContentsView occupies this region when no modal or onboarding is open) */}
      <main
        className={`relative flex flex-1 overflow-y-auto ${
          showOnboarding ? 'p-0' : 'items-center justify-center p-6'
        }`}
      >
        {!anyModalOpen && snapshot && (
          <div className="flex flex-col items-center gap-3 text-center">
            <BryfoLogo className="size-10 rounded-xl opacity-90" />
            <p className="text-[13px] font-medium text-[var(--muted)]">{t.loadingWorkspace}</p>
          </div>
        )}

        {/* First-run / Reopened Onboarding View */}
        {showOnboarding && snapshot && (
          <OnboardingView
            t={t}
            appearance={appearance}
            localEngine={localEngine}
            canDismiss={snapshot.onboardingCompleted}
            onDismiss={() => setReopenedOnboarding(false)}
            onChooseLocal={handleOnboardingLocal}
            onChooseCloud={handleOnboardingCloud}
            onDiscoverServer={handleDiscoverServer}
            onChooseSelfHosted={handleOnboardingSelfHosted}
            onToggleTheme={handleToggleTheme}
            onToggleLang={handleToggleLang}
          />
        )}

        {/* Switch Mode / Manage Workspaces Modal */}
        {switcherOpen && !showOnboarding && (
          <section
            role="dialog"
            aria-modal="true"
            aria-labelledby="switcher-modal-title"
            className="shell-card w-full max-w-[520px] rounded-2xl p-6"
          >
            <div className="mb-1 flex items-start justify-between gap-3">
              <div>
                <h1
                  id="switcher-modal-title"
                  className="text-[15px] font-semibold tracking-tight text-[var(--foreground)]"
                >
                  {t.switcherTitle}
                </h1>
                <p className="mt-1 text-[12px] leading-relaxed text-[var(--muted)]">{t.switcherHint}</p>
              </div>
              <button
                type="button"
                aria-label={t.close}
                onClick={() => setSwitcherOpen(false)}
                className="shell-ghost-btn -mt-1 -mr-1 flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg"
              >
                <Xmark className="size-4" />
              </button>
            </div>

            {/* Active / connected workspace switcher list */}
            {workspaces.length > 0 && (
              <div className="mt-4">
                <div className="mb-2 text-[11px] font-medium text-[var(--muted)]">
                  {t.switcherActiveWorkspaces}
                </div>
                <div className="space-y-1.5">
                  {workspaces.map((ws) => {
                    const active = ws.id === activeId;
                    const unread = ws.unreadCount ?? 0;
                    return (
                      <button
                        key={ws.id}
                        type="button"
                        onClick={() => {
                          setSwitcherOpen(false);
                          void shellApi?.selectWorkspace(ws.id);
                        }}
                        className={`relative flex w-full cursor-pointer items-center justify-between gap-3 rounded-xl px-3 py-2.5 text-left transition-colors ${
                          active
                            ? 'bryfo-nav-active-pill text-[var(--foreground)]'
                            : 'shell-surface-secondary hover:bg-[var(--surface-tertiary)]'
                        }`}
                      >
                        {active && (
                          <span
                            aria-hidden="true"
                            className="absolute top-2 bottom-2 left-0 w-[3px] rounded-r-full bg-[var(--accent)]"
                          />
                        )}
                        <div className="flex min-w-0 items-center gap-2.5">
                          {ws.kind === 'cloud' ? (
                            <BryfoLogo className="size-6 shrink-0 rounded-[6px]" />
                          ) : ws.kind === 'local' ? (
                            <span className="flex size-6 shrink-0 items-center justify-center rounded-[6px] bg-[var(--surface)] text-[var(--foreground)]">
                              <HardDrive className="size-3.5" />
                            </span>
                          ) : (
                            <span className="relative flex size-6 shrink-0 items-center justify-center rounded-[6px] bg-[var(--surface)] text-[11px] font-semibold text-[var(--foreground)]">
                              {initialsOf(ws.name)}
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
                              {active && (
                                <span className="text-[11px] font-medium text-[var(--accent)]">
                                  {t.switcherActiveBadge}
                                </span>
                              )}
                            </div>
                            <div className="mt-0.5 truncate font-mono text-[11px] text-[var(--muted)]">
                              {ws.url}
                            </div>
                          </div>
                        </div>

                        {unread > 0 && (
                          <span className="flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full bg-[var(--accent)] px-1.5 text-[11px] leading-none font-semibold text-[var(--accent-foreground)] tabular-nums">
                            {unread > 99 ? '99+' : unread}
                          </span>
                        )}
                      </button>
                    );
                  })}
                </div>
              </div>
            )}

            {/* Quick 1-click Cloud & Local launchers */}
            <div className="mt-4">
              <div className="mb-2 text-[11px] font-medium text-[var(--muted)]">{t.switcherQuickModes}</div>
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <div className="shell-surface-secondary flex flex-col justify-between gap-3 rounded-xl p-3">
                  <div className="flex items-start gap-2.5">
                    <div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-[var(--surface)] text-[var(--accent)]">
                      <Cloud className="size-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="text-[12px] font-semibold text-[var(--foreground)]">{t.cloudCardTitle}</div>
                      <p className="mt-0.5 text-[11px] leading-relaxed text-[var(--muted)]">{t.cloudCardDesc}</p>
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={enablingCloud}
                    onClick={() => void handleEnableCloud()}
                    className={`${
                      hasCloudWorkspace ? 'shell-btn-secondary' : 'shell-btn-primary'
                    } w-full cursor-pointer rounded-xl px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50`}
                  >
                    {enablingCloud
                      ? t.connectingBtn
                      : hasCloudWorkspace
                        ? t.switchCloudBtn
                        : t.connectCloudBtn}
                  </button>
                </div>

                <div className="shell-surface-secondary flex flex-col justify-between gap-3 rounded-xl p-3">
                  <div className="flex items-start gap-2.5">
                    <div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-[var(--surface)] text-[var(--foreground)]">
                      <HardDrive className="size-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="text-[12px] font-semibold text-[var(--foreground)]">{t.localCardTitle}</div>
                      <p className="mt-0.5 text-[11px] leading-relaxed text-[var(--muted)]">{t.localCardDesc}</p>
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={enablingLocal}
                    onClick={() => void handleEnableLocal()}
                    className="shell-btn-secondary w-full cursor-pointer rounded-xl px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                  >
                    {enablingLocal
                      ? t.startingBtn
                      : hasLocalWorkspace
                        ? t.switchLocalBtn
                        : t.enableLocalBtn}
                  </button>
                </div>
              </div>
              {remoteWorkspaces.length > 0 && (
                <button
                  type="button"
                  onClick={handleOpenMigration}
                  className="shell-surface-secondary mt-2.5 flex w-full cursor-pointer items-center justify-between gap-3 rounded-xl px-3 py-2.5 text-left transition-colors hover:bg-[var(--surface-tertiary)]"
                >
                  <div className="flex min-w-0 items-center gap-2.5">
                    <span className="flex size-7 shrink-0 items-center justify-center rounded-lg bg-[var(--surface)] text-[var(--accent)]">
                      <ArrowDownToLine className="size-3.5" />
                    </span>
                    <div className="min-w-0">
                      <div className="text-[12px] font-semibold text-[var(--foreground)]">
                        {t.migrateEntrySwitcher}
                      </div>
                      <div className="truncate text-[11px] text-[var(--muted)]">
                        {t.migrateEntrySwitcherHint}
                      </div>
                    </div>
                  </div>
                </button>
              )}
              {switcherError && (
                <div className="shell-status-danger mt-2.5 rounded-xl px-3 py-2 text-[11px] leading-relaxed">
                  {switcherError}
                </div>
              )}
            </div>

            <div className="shell-divider my-5 h-px w-full" />

            {/* Add Self-Hosted Instance Form */}
            <form onSubmit={(e) => void handleAddSubmit(e)} className="space-y-3.5">
              <div className="text-[12px] font-semibold text-[var(--foreground)]">{t.addSelfHostedHeading}</div>
              <div>
                <label
                  className="mb-1.5 block text-[12px] font-medium text-[var(--foreground)]"
                  htmlFor="bryfo-server-url"
                >
                  {t.serverUrlLabel}
                </label>
                <div className="flex gap-2">
                  <input
                    id="bryfo-server-url"
                    type="text"
                    required
                    value={serverUrl}
                    onChange={(e) => setServerUrl(e.target.value)}
                    placeholder={t.serverUrlPlaceholder}
                    className="shell-input flex-1 px-3 py-2 text-[13px]"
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

              <div>
                <label
                  className="mb-1.5 block text-[12px] font-medium text-[var(--foreground)]"
                  htmlFor="bryfo-server-name"
                >
                  {t.displayNameLabel}
                </label>
                <input
                  id="bryfo-server-name"
                  type="text"
                  value={serverName}
                  onChange={(e) => setServerName(e.target.value)}
                  placeholder={t.displayNamePlaceholder}
                  className="shell-input w-full px-3 py-2 text-[13px]"
                />
              </div>

              <div className="flex items-center justify-end gap-2 pt-1">
                <button
                  type="button"
                  onClick={() => setSwitcherOpen(false)}
                  className="shell-btn-secondary cursor-pointer rounded-xl px-3.5 py-2 text-[12px] font-medium"
                >
                  {t.cancel}
                </button>
                <button
                  type="submit"
                  disabled={adding || !serverUrl.trim()}
                  className="shell-btn-primary cursor-pointer rounded-xl px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
                >
                  {adding ? t.addingBtn : t.addWorkspaceBtn}
                </button>
              </div>
            </form>
          </section>
        )}

        {/* Desktop Settings Modal */}
        {settingsOpen && !showOnboarding && (
          <section
            role="dialog"
            aria-modal="true"
            aria-labelledby="desktop-settings-title"
            className="shell-card w-full max-w-[500px] rounded-2xl p-6"
          >
            <div className="mb-1 flex items-start justify-between gap-3">
              <div>
                <h1
                  id="desktop-settings-title"
                  className="text-[15px] font-semibold tracking-tight text-[var(--foreground)]"
                >
                  {t.settingsTitle}
                </h1>
                <p className="mt-1 text-[12px] leading-relaxed text-[var(--muted)]">{t.settingsSubtitle}</p>
              </div>
              <button
                type="button"
                aria-label={t.close}
                onClick={() => setSettingsOpen(false)}
                className="shell-ghost-btn -mt-1 -mr-1 flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg"
              >
                <Xmark className="size-4" />
              </button>
            </div>

            <form onSubmit={(e) => void handleSaveSettings(e)} className="mt-5 space-y-4">
              {/* Workspace Rail Visibility segmented control */}
              <div>
                <div className="mb-1.5 text-[12px] font-medium text-[var(--foreground)]">{t.railModeLabel}</div>
                <div
                  role="radiogroup"
                  aria-label={t.railModeLabel}
                  className="shell-surface-secondary grid grid-cols-1 gap-1 rounded-xl p-1 sm:grid-cols-2"
                >
                  {(['auto', 'always'] as const).map((mode) => {
                    const selected = railMode === mode;
                    return (
                      <button
                        key={mode}
                        type="button"
                        role="radio"
                        aria-checked={selected}
                        onClick={() => setRailMode(mode)}
                        className={`cursor-pointer rounded-lg px-2.5 py-1.5 text-[12px] font-medium transition-colors ${
                          selected
                            ? 'bryfo-nav-active-pill text-[var(--foreground)]'
                            : 'text-[var(--muted)] hover:text-[var(--foreground)]'
                        }`}
                      >
                        {mode === 'auto' ? t.railModeAuto : t.railModeAlways}
                      </button>
                    );
                  })}
                </div>
              </div>

              <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
                <div>
                  <label
                    className="mb-1.5 block text-[12px] font-medium text-[var(--foreground)]"
                    htmlFor="bryfo-local-port"
                  >
                    {t.localPortLabel}
                  </label>
                  <input
                    id="bryfo-local-port"
                    type="number"
                    min={1024}
                    max={65535}
                    value={localPortInput}
                    onChange={(e) => setLocalPortInput(e.target.value)}
                    className="shell-input w-full px-3 py-2 font-mono text-[12px] tabular-nums"
                  />
                </div>

                <div>
                  <label
                    className="mb-1.5 block text-[12px] font-medium text-[var(--foreground)]"
                    htmlFor="bryfo-hibernate-mins"
                  >
                    {t.hibernateLabel}
                  </label>
                  <input
                    id="bryfo-hibernate-mins"
                    type="number"
                    min={0}
                    max={1440}
                    value={hibernateInput}
                    onChange={(e) => setHibernateInput(e.target.value)}
                    className="shell-input w-full px-3 py-2 font-mono text-[12px] tabular-nums"
                  />
                </div>
              </div>
              <p className="-mt-1.5 text-[11px] leading-relaxed text-[var(--muted)]">{t.localPortDesc}</p>
              {localPortDirty && (
                <p className="shell-status-warning -mt-2 rounded-lg px-2.5 py-1.5 text-[11px] leading-relaxed">
                  {t.localPortRestartHint}
                </p>
              )}

              <label className="flex cursor-pointer items-center gap-2.5 text-[12px] text-[var(--foreground)]">
                <input
                  type="checkbox"
                  checked={minimizeToTray}
                  onChange={(e) => setMinimizeToTray(e.target.checked)}
                  className="size-4 accent-[var(--accent)]"
                />
                <span>{t.minimizeToTrayLabel}</span>
              </label>

              <div>
                <div className="flex items-center justify-between gap-3">
                  <label
                    className="text-[12px] font-medium text-[var(--foreground)]"
                    htmlFor="bryfo-tray-hibernate-mins"
                  >
                    {t.trayHibernateLabel}
                  </label>
                  <select
                    id="bryfo-tray-hibernate-mins"
                    value={trayHibernateInput}
                    onChange={(e) => setTrayHibernateInput(e.target.value)}
                    className="shell-input w-28 px-2.5 py-1.5 font-mono text-[12px] tabular-nums"
                  >
                    {(() => {
                      const base = [0, 1, 5, 15, 30];
                      const current = Number.parseInt(trayHibernateInput, 10);
                      const values =
                        Number.isFinite(current) && current >= 0 && !base.includes(current)
                          ? [...base, current].sort((a, b) => a - b)
                          : base;
                      return values.map((mins) => (
                        <option key={mins} value={String(mins)}>
                          {mins === 0 ? t.trayHibernateOff : t.trayHibernateMinutes(mins)}
                        </option>
                      ));
                    })()}
                  </select>
                </div>
                <p className="mt-1 text-[11px] leading-relaxed text-[var(--muted)]">
                  {t.trayHibernateDesc}
                </p>
              </div>

              {/* Local SQLite Engine Status & Controls */}
              <div className="shell-surface-secondary rounded-xl p-3.5">
                <div className="mb-2.5 flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-[13px] font-semibold text-[var(--foreground)]">
                    <HardDrive className="size-4 text-[var(--muted)]" />
                    <span>{t.localEngineTitle}</span>
                  </div>
                  <span className={`rounded-full px-2.5 py-0.5 text-[11px] font-medium ${engineBadgeClass}`}>
                    {t.engineStates[localEngine.state]}
                  </span>
                </div>

                {localEngine.mcpUrl && (
                  <div className="mb-2.5 flex items-center justify-between gap-2 rounded-lg bg-[var(--surface)] px-2.5 py-1.5 font-mono text-[11px] text-[var(--foreground)] tabular-nums">
                    <span className="truncate">{localEngine.mcpUrl}</span>
                    <button
                      type="button"
                      onClick={() => void handleCopyMcpUrl(localEngine.mcpUrl!)}
                      className="shell-ghost-btn inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 py-0.5 text-[11px] font-medium"
                    >
                      {mcpCopied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                      <span>{mcpCopied ? t.copied : t.copyMcp}</span>
                    </button>
                  </div>
                )}

                {localEngine.error && (
                  <div className="shell-status-danger mb-2.5 break-words rounded-lg px-2.5 py-1.5 text-[11px]">
                    {localEngine.error}
                  </div>
                )}

                <div className="flex flex-wrap gap-2">
                  <button
                    type="button"
                    onClick={() => void handleEnableLocal()}
                    disabled={enablingLocal}
                    className="shell-btn-secondary inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[11px] font-medium disabled:opacity-50"
                  >
                    <Play className="size-3.5" />
                    <span>{localEngine.state === 'running' ? t.openLocalBtn : t.startLocal}</span>
                  </button>
                  {localEngine.state === 'running' && (
                    <>
                      <button
                        type="button"
                        onClick={() => void shellApi?.restartLocalEngine()}
                        className="shell-btn-secondary inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[11px] font-medium"
                      >
                        <ArrowsRotateRight className="size-3.5" />
                        <span>{t.restart}</span>
                      </button>
                      <button
                        type="button"
                        onClick={() => void shellApi?.stopLocalEngine()}
                        className="shell-btn-danger-soft inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[11px] font-medium"
                      >
                        <Stop className="size-3.5" />
                        <span>{t.stop}</span>
                      </button>
                    </>
                  )}
                  <button
                    type="button"
                    onClick={() => void shellApi?.openLocalDataDir()}
                    className="shell-btn-secondary inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[11px] font-medium"
                  >
                    <FolderOpen className="size-3.5" />
                    <span>{t.dataFolder}</span>
                  </button>
                  {remoteWorkspaces.length > 0 && (
                    <button
                      type="button"
                      onClick={handleOpenMigration}
                      className="shell-btn-secondary inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[11px] font-medium"
                    >
                      <ArrowDownToLine className="size-3.5" />
                      <span>{t.migrateEntrySettings}</span>
                    </button>
                  )}
                </div>
              </div>

              {/* App Auto-Updater Section */}
              <div className="shell-surface-secondary rounded-xl p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2 text-[13px] font-semibold text-[var(--foreground)]">
                      <span>{t.updateSectionTitle}</span>
                      <span className="font-mono text-[11px] font-normal text-[var(--muted)] tabular-nums">
                        v{snapshot?.appVersion || '0.1.0'}
                      </span>
                    </div>
                    {updateState.status !== 'idle' && (
                      <p className="mt-0.5 text-[11px] leading-relaxed text-[var(--muted)] tabular-nums">
                        {updateState.status === 'checking'
                          ? t.updateChecking
                          : updateState.status === 'available'
                            ? `${t.updateAvailable}${updateState.version ? ` (v${updateState.version})` : ''}`
                            : updateState.status === 'downloading'
                              ? `${t.updateDownloading}${typeof updateState.percent === 'number' ? ` ${updateState.percent}%` : ''}`
                              : updateState.status === 'downloaded'
                                ? `${t.updateReady}${updateState.version ? ` (v${updateState.version})` : ''}`
                                : updateState.status === 'not-available'
                                  ? t.updateUpToDate
                                  : `${t.updateError}${updateState.message ? `: ${updateState.message}` : ''}`}
                      </p>
                    )}
                  </div>

                  <div className="flex shrink-0 flex-wrap items-center gap-2">
                    {(updateState.status === 'idle' ||
                      updateState.status === 'not-available' ||
                      updateState.status === 'error') && (
                      <button
                        type="button"
                        onClick={() => void shellApi?.checkForUpdates()}
                        className="shell-btn-secondary cursor-pointer rounded-lg px-2.5 py-1.5 text-[11px] font-medium"
                      >
                        {t.updateCheckBtn}
                      </button>
                    )}

                    {updateState.status === 'available' && updateState.canAutoInstall !== false && (
                      <button
                        type="button"
                        onClick={() => void shellApi?.downloadUpdate()}
                        className="shell-btn-primary cursor-pointer rounded-lg px-2.5 py-1.5 text-[11px] font-semibold"
                      >
                        {t.updateDownloadBtn}
                      </button>
                    )}

                    {updateState.status === 'downloaded' && (
                      <button
                        type="button"
                        onClick={() => void shellApi?.quitAndInstallUpdate()}
                        className="shell-btn-primary cursor-pointer rounded-lg px-2.5 py-1.5 text-[11px] font-semibold"
                      >
                        {t.updateInstallBtn}
                      </button>
                    )}

                    {(updateState.status === 'available' || updateState.status === 'error') && (
                      <button
                        type="button"
                        onClick={() => void shellApi?.openReleasePage(updateState.releaseUrl)}
                        className="shell-btn-secondary cursor-pointer rounded-lg px-2.5 py-1.5 text-[11px] font-medium"
                      >
                        {t.updateOpenReleaseBtn}
                      </button>
                    )}
                  </div>
                </div>
              </div>

              {workspaces.length > 1 && (
                <div className="pt-1">
                  <div className="mb-2 text-[12px] font-medium text-[var(--foreground)]">
                    {t.configuredWorkspaces}
                  </div>
                  <div className="space-y-1.5">
                    {workspaces.map((ws) => (
                      <div
                        key={ws.id}
                        className="shell-surface-secondary flex items-center justify-between gap-2 rounded-xl px-3 py-2"
                      >
                        <div className="min-w-0">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate text-[12px] font-medium text-[var(--foreground)]">
                              {ws.name}
                            </span>
                            <span className="shell-status-neutral rounded px-1.5 py-0.5 text-[11px] leading-none">
                              {t.kindLabels[ws.kind]}
                            </span>
                          </div>
                          <div className="mt-0.5 truncate font-mono text-[11px] text-[var(--muted)]">{ws.url}</div>
                        </div>
                        <button
                          type="button"
                          onClick={() => void shellApi?.removeWorkspace(ws.id)}
                          aria-label={`${t.remove} ${ws.name}`}
                          className="shell-btn-danger-soft inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-lg px-2.5 py-1 text-[11px] font-medium"
                        >
                          <TrashBin className="size-3.5" />
                          <span>{t.remove}</span>
                        </button>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 pt-2">
                <div className="flex items-center gap-2.5">
                  <span className="font-mono text-[11px] text-[var(--muted)] tabular-nums">
                    v{snapshot?.appVersion || '0.1.0'}
                  </span>
                  <button
                    type="button"
                    onClick={handleReopenOnboarding}
                    className="shell-btn-secondary cursor-pointer rounded-lg px-2.5 py-1 text-[11px] font-medium"
                  >
                    {t.reopenOnboardingBtn}
                  </button>
                </div>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => setSettingsOpen(false)}
                    className="shell-btn-secondary cursor-pointer rounded-xl px-3.5 py-2 text-[12px] font-medium"
                  >
                    {t.cancel}
                  </button>
                  <button
                    type="submit"
                    className="shell-btn-primary cursor-pointer rounded-xl px-4 py-2 text-[12px] font-semibold"
                  >
                    {t.saveSettings}
                  </button>
                </div>
              </div>
            </form>
          </section>
        )}

        {/* One-Click Migration Wizard Modal */}
        {migrationOpen && !showOnboarding && !certPrompt && (
          <MigrationModal
            t={t}
            remoteWorkspaces={remoteWorkspaces}
            progress={migrationProgress}
            onInspectSource={handleInspectMigrationSource}
            onStartMigration={handleStartMigration}
            onOpenLocalWorkspace={handleOpenLocalAfterMigration}
            onFocusSourceWorkspace={handleFocusSourceWorkspace}
            onClose={() => {
              if (!migrationInProgress) {
                setMigrationOpen(false);
              }
            }}
          />
        )}

        {/* Self-Signed Certificate Fingerprint Confirmation Modal */}
        {certPrompt && (
          <section
            role="dialog"
            aria-modal="true"
            aria-labelledby="cert-prompt-title"
            className="shell-card w-full max-w-[500px] rounded-2xl p-6"
          >
            <div className="mb-3 flex items-start gap-3">
              <div className="shell-status-warning flex size-9 shrink-0 items-center justify-center rounded-xl">
                <ShieldExclamation className="size-5" />
              </div>
              <div>
                <h1
                  id="cert-prompt-title"
                  className="text-[15px] font-semibold tracking-tight text-[var(--foreground)]"
                >
                  {t.certTitle(certPrompt.hostPort)}
                </h1>
                <p className="mt-1 text-[12px] leading-relaxed text-[var(--muted)]">
                  {t.certDesc(certPrompt.errorCode)}
                </p>
              </div>
            </div>

            <div className="shell-surface-secondary mb-5 space-y-2 rounded-xl p-3.5 text-[12px]">
              <div className="flex gap-2">
                <span className="w-24 shrink-0 text-[var(--muted)]">{t.certSubject}</span>
                <span className="min-w-0 break-all font-mono text-[11px] text-[var(--foreground)]">
                  {certPrompt.subjectName}
                </span>
              </div>
              <div className="flex gap-2">
                <span className="w-24 shrink-0 text-[var(--muted)]">{t.certIssuer}</span>
                <span className="min-w-0 break-all font-mono text-[11px] text-[var(--foreground)]">
                  {certPrompt.issuerName}
                </span>
              </div>
              <div className="flex gap-2">
                <span className="w-24 shrink-0 text-[var(--muted)]">{t.certFingerprint}</span>
                <span className="min-w-0 break-all font-mono text-[11px] font-medium text-[var(--foreground)] tabular-nums">
                  {certPrompt.fingerprintSha256}
                </span>
              </div>
            </div>

            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => void shellApi?.respondCertPrompt(certPrompt.requestId, false)}
                className="shell-btn-secondary cursor-pointer rounded-xl px-4 py-2 text-[12px] font-medium"
              >
                {t.cancel}
              </button>
              <button
                type="button"
                onClick={() => void shellApi?.respondCertPrompt(certPrompt.requestId, true)}
                className="shell-btn-primary cursor-pointer rounded-xl px-4 py-2 text-[12px] font-semibold"
              >
                {t.trustCert(certPrompt.hostPort)}
              </button>
            </div>
          </section>
        )}
      </main>
      </div>
    </div>
  );
}
