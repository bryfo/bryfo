import { app, shell } from 'electron';
import { autoUpdater, type ProgressInfo, type UpdateInfo } from 'electron-updater';
import type { DesktopUpdateState } from '../shared/types';

export const DEFAULT_RELEASES_URL = 'https://github.com/bryfo/bryfo/releases/latest';
const SIX_HOURS_MS = 6 * 60 * 60 * 1000;
const INITIAL_DELAY_MS = 15_000;

export function supportsAutoInstall(platform: NodeJS.Platform = process.platform): boolean {
  if (platform === 'linux') {
    return Boolean(process.env.APPIMAGE);
  }
  if (platform === 'win32') {
    return true;
  }
  if (platform === 'darwin') {
    return true;
  }
  return false;
}

export function resolveSafeReleaseUrl(rawUrl?: string): string {
  const candidate = rawUrl?.trim();
  if (!candidate) return DEFAULT_RELEASES_URL;
  try {
    const parsed = new URL(candidate);
    if (
      parsed.protocol === 'https:' &&
      parsed.hostname.toLowerCase() === 'github.com' &&
      parsed.pathname.startsWith('/bryfo/bryfo/releases')
    ) {
      return parsed.toString();
    }
  } catch {
    // fall back to default releases page
  }
  return DEFAULT_RELEASES_URL;
}

function releaseUrlForVersion(version?: string): string {
  if (!version?.trim()) return DEFAULT_RELEASES_URL;
  const clean = version.trim().replace(/^v/i, '');
  if (!/^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$/.test(clean)) {
    return DEFAULT_RELEASES_URL;
  }
  return `https://github.com/bryfo/bryfo/releases/tag/v${clean}`;
}

export class DesktopUpdaterManager {
  private readonly onStateChange: (state: DesktopUpdateState) => void;
  private readonly canAutoInstall: boolean;
  private state: DesktopUpdateState;
  private checkInFlight: Promise<DesktopUpdateState> | null = null;
  private initialTimer: NodeJS.Timeout | null = null;
  private periodicTimer: NodeJS.Timeout | null = null;
  private listenersAttached = false;

  constructor(opts: { onStateChange: (state: DesktopUpdateState) => void }) {
    this.onStateChange = opts.onStateChange;
    this.canAutoInstall = supportsAutoInstall();
    this.state = {
      status: 'idle',
      releaseUrl: DEFAULT_RELEASES_URL,
      canAutoInstall: this.canAutoInstall,
    };

    autoUpdater.autoDownload = false;
    autoUpdater.autoInstallOnAppQuit = true;
    this.attachListeners();
  }

  getState(): DesktopUpdateState {
    return { ...this.state };
  }

  private setState(next: DesktopUpdateState): void {
    this.state = {
      ...next,
      releaseUrl: next.releaseUrl || DEFAULT_RELEASES_URL,
      canAutoInstall: this.canAutoInstall,
    };
    this.onStateChange(this.getState());
  }

  private attachListeners(): void {
    if (this.listenersAttached) return;
    this.listenersAttached = true;

    autoUpdater.on('checking-for-update', () => {
      this.setState({
        status: 'checking',
        releaseUrl: DEFAULT_RELEASES_URL,
      });
    });

    autoUpdater.on('update-available', (info: UpdateInfo) => {
      const version = info?.version?.trim() || undefined;
      this.setState({
        status: 'available',
        version,
        releaseUrl: releaseUrlForVersion(version),
      });
    });

    autoUpdater.on('update-not-available', (info: UpdateInfo) => {
      this.setState({
        status: 'not-available',
        version: info?.version?.trim() || app.getVersion(),
        releaseUrl: DEFAULT_RELEASES_URL,
      });
    });

    autoUpdater.on('download-progress', (progress: ProgressInfo) => {
      const pct = Number.isFinite(progress?.percent)
        ? Math.max(0, Math.min(100, Math.round(progress.percent)))
        : 0;
      this.setState({
        status: 'downloading',
        version: this.state.version,
        percent: pct,
        releaseUrl: this.state.releaseUrl,
      });
    });

    autoUpdater.on('update-downloaded', (info: UpdateInfo) => {
      const version = info?.version?.trim() || this.state.version;
      this.setState({
        status: 'downloaded',
        version,
        percent: 100,
        releaseUrl: releaseUrlForVersion(version),
      });
    });

    autoUpdater.on('error', (err: Error) => {
      this.setState({
        status: 'error',
        version: this.state.version,
        releaseUrl: this.state.releaseUrl || DEFAULT_RELEASES_URL,
        message: err?.message || 'Update check failed',
      });
    });
  }

  async checkForUpdates(): Promise<DesktopUpdateState> {
    if (!app.isPackaged) {
      this.setState({
        status: 'not-available',
        version: app.getVersion(),
        releaseUrl: DEFAULT_RELEASES_URL,
      });
      return this.getState();
    }
    if (this.checkInFlight) {
      return this.checkInFlight;
    }

    this.checkInFlight = (async () => {
      this.setState({
        status: 'checking',
        releaseUrl: DEFAULT_RELEASES_URL,
      });
      try {
        await autoUpdater.checkForUpdates();
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        this.setState({
          status: 'error',
          releaseUrl: DEFAULT_RELEASES_URL,
          message: msg,
        });
      }
      return this.getState();
    })().finally(() => {
      this.checkInFlight = null;
    });

    return this.checkInFlight;
  }

  async downloadUpdate(): Promise<void> {
    if (!app.isPackaged) return;
    if (!this.canAutoInstall) {
      await this.openReleasePage(this.state.releaseUrl);
      return;
    }
    if (this.state.status !== 'available' && this.state.status !== 'error') {
      return;
    }
    this.setState({
      status: 'downloading',
      version: this.state.version,
      percent: 0,
      releaseUrl: this.state.releaseUrl,
    });
    try {
      await autoUpdater.downloadUpdate();
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      this.setState({
        status: 'error',
        version: this.state.version,
        releaseUrl: this.state.releaseUrl || DEFAULT_RELEASES_URL,
        message: msg,
      });
    }
  }

  quitAndInstall(): void {
    if (!app.isPackaged || this.state.status !== 'downloaded') return;
    autoUpdater.quitAndInstall(false, true);
  }

  async openReleasePage(url?: string): Promise<void> {
    await shell.openExternal(resolveSafeReleaseUrl(url || this.state.releaseUrl));
  }

  startPeriodicChecks(): void {
    if (!app.isPackaged) return;
    this.stop();
    this.initialTimer = setTimeout(() => {
      void this.checkForUpdates().catch(() => {
        // Ignore background update check failures when offline.
      });
    }, INITIAL_DELAY_MS);
    this.initialTimer.unref?.();

    this.periodicTimer = setInterval(() => {
      void this.checkForUpdates().catch(() => {
        // Ignore background update check failures when offline.
      });
    }, SIX_HOURS_MS);
    this.periodicTimer.unref?.();
  }

  stop(): void {
    if (this.initialTimer) {
      clearTimeout(this.initialTimer);
      this.initialTimer = null;
    }
    if (this.periodicTimer) {
      clearInterval(this.periodicTimer);
      this.periodicTimer = null;
    }
  }
}
