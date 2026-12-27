import type { CSSProperties, MouseEvent } from 'react';
import {
  ArrowDownToLine,
  ArrowsRotateRight,
  ChevronDown,
  Cloud,
  Gear,
  HardDrive,
  Server,
} from '@gravity-ui/icons';
import type { DesktopUpdateState } from '../shared/types';
import { BryfoLogo } from './BryfoLogo';

export const SHELL_TITLEBAR_HEIGHT = 36;

export interface TitleBarWorkspace {
  name: string;
  kind: 'cloud' | 'self_hosted' | 'local';
  url: string;
}

export interface TitleBarProps {
  platform: NodeJS.Platform;
  lang: 'zh-CN' | 'en';
  isMaximized: boolean;
  isFullScreen?: boolean;
  onboardingActive: boolean;
  activeWorkspace?: TitleBarWorkspace | null;
  localEngineRunning?: boolean;
  updateState?: DesktopUpdateState;
  showUtilityActions?: boolean;
  onOpenSwitcher?: () => void;
  onReloadWorkspace?: () => void;
  onOpenSettings?: () => void;
  onOpenUpdate?: () => void;
  onMinimize: () => void;
  onToggleMaximize: () => void;
  onClose: () => void;
}

interface ElectronDragStyle extends CSSProperties {
  WebkitAppRegion?: 'drag' | 'no-drag';
}

const DRAG_REGION_STYLE: ElectronDragStyle = { WebkitAppRegion: 'drag' };
const NO_DRAG_STYLE: ElectronDragStyle = { WebkitAppRegion: 'no-drag' };

const COPY = {
  'zh-CN': {
    cloud: '云端',
    selfHosted: '自部署',
    local: '本地',
    localRunning: '引擎运行中',
    localStopped: '引擎未启动',
    switchWorkspace: '切换模式或工作区 (Ctrl+Shift+M)',
    switchWorkspaceMac: '切换模式或工作区 (⌘⇧M)',
    reloadWorkspace: '重新加载工作区',
    openSettings: '桌面端设置',
    updateAvailable: (ver?: string) => (ver ? `新版本 v${ver}` : '有新版本'),
    updateReady: (ver?: string) => (ver ? `重启更新 v${ver}` : '重启更新'),
    minimize: '最小化',
    maximize: '最大化',
    restore: '还原',
    close: '关闭窗口',
  },
  en: {
    cloud: 'Cloud',
    selfHosted: 'Self-hosted',
    local: 'Local',
    localRunning: 'Engine running',
    localStopped: 'Engine stopped',
    switchWorkspace: 'Switch mode or workspace (Ctrl+Shift+M)',
    switchWorkspaceMac: 'Switch mode or workspace (⌘⇧M)',
    reloadWorkspace: 'Reload workspace',
    openSettings: 'Desktop settings',
    updateAvailable: (ver?: string) => (ver ? `Update v${ver}` : 'Update'),
    updateReady: (ver?: string) => (ver ? `Restart v${ver}` : 'Restart to update'),
    minimize: 'Minimize',
    maximize: 'Maximize',
    restore: 'Restore',
    close: 'Close window',
  },
} as const;

function getModeLabel(kind: TitleBarWorkspace['kind'], lang: 'zh-CN' | 'en'): string {
  const t = COPY[lang];
  if (kind === 'cloud') return t.cloud;
  if (kind === 'local') return t.local;
  return t.selfHosted;
}

function WorkspaceKindIcon({
  kind,
  localEngineRunning,
}: {
  kind: TitleBarWorkspace['kind'];
  localEngineRunning?: boolean;
}) {
  if (kind === 'cloud') {
    return <Cloud className="size-3.5 shrink-0 text-[var(--muted)]" aria-hidden="true" />;
  }
  if (kind === 'local') {
    return (
      <span className="relative inline-flex size-3.5 shrink-0 items-center justify-center" aria-hidden="true">
        <HardDrive className="size-3.5 text-[var(--muted)]" />
        {localEngineRunning ? (
          <span className="absolute -right-0.5 -bottom-0.5 size-1.5 rounded-full bg-[var(--success)] ring-1 ring-[var(--surface)]" />
        ) : null}
      </span>
    );
  }
  return <Server className="size-3.5 shrink-0 text-[var(--muted)]" aria-hidden="true" />;
}

export function TitleBar({
  platform,
  lang,
  isMaximized,
  isFullScreen = false,
  onboardingActive,
  activeWorkspace,
  localEngineRunning = false,
  updateState,
  showUtilityActions = false,
  onOpenSwitcher,
  onReloadWorkspace,
  onOpenSettings,
  onOpenUpdate,
  onMinimize,
  onToggleMaximize,
  onClose,
}: TitleBarProps) {
  const isMac = platform === 'darwin';
  const t = COPY[lang];
  const switchLabel = isMac ? t.switchWorkspaceMac : t.switchWorkspace;
  const showWorkspaceTrigger = !onboardingActive && Boolean(activeWorkspace);
  const showUtilities = showUtilityActions && !onboardingActive;
  const showUpdatePill =
    updateState?.status === 'available' || updateState?.status === 'downloaded';

  const handleHeaderDoubleClick = (event: MouseEvent<HTMLElement>) => {
    // Let macOS handle native titlebar double-click behavior (zoom/minimize).
    if (isMac) return;
    const target = event.target;
    if (
      target instanceof Element &&
      target.closest('button, a, input, select, textarea, [role="button"], [data-no-drag="true"]')
    ) {
      return;
    }
    onToggleMaximize();
  };

  const switcherTitle = activeWorkspace
    ? activeWorkspace.kind === 'local'
      ? `${activeWorkspace.name} · ${t.local} (${localEngineRunning ? t.localRunning : t.localStopped}) — ${switchLabel}`
      : `${activeWorkspace.name} · ${getModeLabel(activeWorkspace.kind, lang)} — ${switchLabel}`
    : switchLabel;

  return (
    <header
      className={[
        'shell-titlebar relative z-40 flex h-9 w-full shrink-0 select-none items-center justify-between',
        'bg-[var(--surface)] border-b border-b-[var(--border)] [border-bottom-width:var(--border-width)]',
        isMac && !isFullScreen ? 'pl-[76px] pr-2.5' : isMac ? 'pl-3 pr-2.5' : 'pl-3',
      ].join(' ')}
      style={DRAG_REGION_STYLE}
      onDoubleClick={handleHeaderDoubleClick}
    >
      {/* Left: Brand identity + workspace switcher trigger */}
      <div className="flex min-w-0 items-center gap-2">
        <div className="flex shrink-0 items-center gap-2">
          <BryfoLogo className="size-4 shrink-0 rounded-[4px]" />
          <span className="text-[12px] font-semibold tracking-tight text-[var(--foreground)] leading-none">
            Bryfo
          </span>
        </div>

        {showWorkspaceTrigger && activeWorkspace ? (
          <>
            <span
              className="h-3.5 w-px shrink-0 bg-[color-mix(in_oklab,var(--border)_55%,transparent)]"
              aria-hidden="true"
            />
            <button
              type="button"
              data-no-drag="true"
              style={NO_DRAG_STYLE}
              onClick={onOpenSwitcher}
              aria-label={switchLabel}
              title={switcherTitle}
              className="shell-ghost-btn inline-flex h-[26px] min-w-0 max-w-[320px] items-center gap-1.5 rounded-md px-2 text-[var(--foreground)] focus-visible:outline-offset-[-2px]"
            >
              <WorkspaceKindIcon
                kind={activeWorkspace.kind}
                localEngineRunning={localEngineRunning}
              />
              <span className="max-w-[180px] truncate text-[12px] font-medium leading-none text-[var(--foreground)]">
                {activeWorkspace.name}
              </span>
              <span className="shrink-0 text-[11px] font-normal leading-none text-[var(--muted)]">
                {getModeLabel(activeWorkspace.kind, lang)}
              </span>
              <ChevronDown className="size-3 shrink-0 text-[var(--muted)]" aria-hidden="true" />
            </button>
          </>
        ) : null}
      </div>

      {/* Right: Update pill + utility actions + platform window controls (Linux / Windows) */}
      <div className="flex h-full shrink-0 items-center">
        {showUpdatePill ? (
          <button
            type="button"
            data-no-drag="true"
            style={NO_DRAG_STYLE}
            onClick={onOpenUpdate ?? onOpenSettings}
            className={[
              'mr-1.5 inline-flex h-[22px] shrink-0 cursor-pointer items-center gap-1 rounded-full px-2 text-[11px] font-medium leading-none tabular-nums transition-opacity hover:opacity-90 focus-visible:outline-offset-[-2px]',
              updateState?.status === 'downloaded' ? 'shell-status-success' : 'shell-status-neutral',
            ].join(' ')}
          >
            <ArrowDownToLine className="size-3 shrink-0" aria-hidden="true" />
            <span>
              {updateState?.status === 'downloaded'
                ? t.updateReady(updateState.version)
                : t.updateAvailable(updateState?.version)}
            </span>
          </button>
        ) : null}

        {showUtilities ? (
          <div className="flex items-center gap-0.5">
            <button
              type="button"
              data-no-drag="true"
              style={NO_DRAG_STYLE}
              onClick={onReloadWorkspace}
              aria-label={t.reloadWorkspace}
              title={t.reloadWorkspace}
              className="shell-ghost-btn inline-flex size-7 shrink-0 items-center justify-center rounded-lg focus-visible:outline-offset-[-2px]"
            >
              <ArrowsRotateRight className="size-3.5" aria-hidden="true" />
            </button>
            <button
              type="button"
              data-no-drag="true"
              style={NO_DRAG_STYLE}
              onClick={onOpenSettings}
              aria-label={t.openSettings}
              title={t.openSettings}
              className="shell-ghost-btn inline-flex size-7 shrink-0 items-center justify-center rounded-lg focus-visible:outline-offset-[-2px]"
            >
              <Gear className="size-3.5" aria-hidden="true" />
            </button>
          </div>
        ) : null}

        {!isMac ? (
          <div className="flex h-full shrink-0 items-center">
            {showUtilities ? (
              <span
                className="mx-1 h-4 w-px shrink-0 bg-[color-mix(in_oklab,var(--border)_55%,transparent)]"
                aria-hidden="true"
              />
            ) : null}

            <button
              type="button"
              data-no-drag="true"
              style={NO_DRAG_STYLE}
              onClick={onMinimize}
              aria-label={t.minimize}
              title={t.minimize}
              className="inline-flex h-9 w-11 shrink-0 items-center justify-center rounded-none text-[var(--muted)] transition-colors duration-100 hover:bg-[color-mix(in_oklab,var(--default)_82%,transparent)] hover:text-[var(--foreground)] focus-visible:outline-offset-[-2px]"
            >
              <svg viewBox="0 0 12 12" fill="none" aria-hidden="true" className="size-3">
                <line
                  x1="2"
                  y1="6"
                  x2="10"
                  y2="6"
                  stroke="currentColor"
                  strokeWidth="1.25"
                  strokeLinecap="round"
                />
              </svg>
            </button>

            <button
              type="button"
              data-no-drag="true"
              style={NO_DRAG_STYLE}
              onClick={onToggleMaximize}
              aria-label={isMaximized ? t.restore : t.maximize}
              title={isMaximized ? t.restore : t.maximize}
              className="inline-flex h-9 w-11 shrink-0 items-center justify-center rounded-none text-[var(--muted)] transition-colors duration-100 hover:bg-[color-mix(in_oklab,var(--default)_82%,transparent)] hover:text-[var(--foreground)] focus-visible:outline-offset-[-2px]"
            >
              {isMaximized ? (
                <svg viewBox="0 0 12 12" fill="none" aria-hidden="true" className="size-3">
                  <path
                    d="M4 4V2H10V8H8"
                    stroke="currentColor"
                    strokeWidth="1.25"
                    strokeLinejoin="miter"
                  />
                  <rect x="2" y="4" width="6" height="6" stroke="currentColor" strokeWidth="1.25" />
                </svg>
              ) : (
                <svg viewBox="0 0 12 12" fill="none" aria-hidden="true" className="size-3">
                  <rect x="2" y="2" width="8" height="8" stroke="currentColor" strokeWidth="1.25" />
                </svg>
              )}
            </button>

            <button
              type="button"
              data-no-drag="true"
              style={NO_DRAG_STYLE}
              onClick={onClose}
              aria-label={t.close}
              title={t.close}
              className="inline-flex h-9 w-11 shrink-0 items-center justify-center rounded-none text-[var(--muted)] transition-colors duration-100 hover:bg-[var(--danger)] hover:text-[var(--danger-foreground)] active:brightness-95 focus-visible:outline-offset-[-2px]"
            >
              <svg viewBox="0 0 12 12" fill="none" aria-hidden="true" className="size-3">
                <path
                  d="M2.5 2.5L9.5 9.5M9.5 2.5L2.5 9.5"
                  stroke="currentColor"
                  strokeWidth="1.25"
                  strokeLinecap="round"
                />
              </svg>
            </button>
          </div>
        ) : null}
      </div>
    </header>
  );
}
