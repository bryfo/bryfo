import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import type {
  DesktopSettings,
  DesktopStoreData,
  RailMode,
  TrustedCertPin,
  WindowBounds,
  WorkspaceConfig,
  WorkspaceKind,
} from '../shared/types';
import { normalizeServerUrl } from './serverDiscovery';

export const DEFAULT_LOCAL_PORT = 18470;
export const DEFAULT_HIBERNATE_MINUTES = 30;
export const DEFAULT_TRAY_HIBERNATE_MINUTES = 5;
export const DEFAULT_CLOUD_URL = process.env.BRYFO_CLOUD_URL?.trim() || 'https://app.bryfo.com';
export const DEFAULT_RAIL_MODE: RailMode = 'auto';
const LEGACY_PLACEHOLDER_CLOUD_URL = 'https://app.bryfo.example';

const WORKSPACE_COLORS = ['#2563eb', '#0891b2', '#7c3aed', '#059669', '#d97706', '#dc2626'];

export function createDefaultStoreData(cloudUrl = DEFAULT_CLOUD_URL): DesktopStoreData {
  return {
    version: 1,
    onboardingCompleted: false,
    activeWorkspaceId: '',
    workspaces: [],
    trustedCerts: [],
    settings: {
      localPort: DEFAULT_LOCAL_PORT,
      hibernateAfterMinutes: DEFAULT_HIBERNATE_MINUTES,
      trayHibernateAfterMinutes: DEFAULT_TRAY_HIBERNATE_MINUTES,
      minimizeToTray: true,
      defaultCloudUrl: cloudUrl,
      railMode: DEFAULT_RAIL_MODE,
    },
  };
}

export class DesktopConfigStore {
  private readonly filePath: string;
  private data: DesktopStoreData;

  constructor(filePath: string, defaultCloudUrl = DEFAULT_CLOUD_URL) {
    this.filePath = filePath;
    const { data, migrated } = this.load(defaultCloudUrl);
    this.data = data;
    if (migrated) {
      this.save();
    }
  }

  private load(defaultCloudUrl: string): { data: DesktopStoreData; migrated: boolean } {
    try {
      const raw = fs.readFileSync(this.filePath, 'utf-8');
      const parsed = JSON.parse(raw) as Partial<DesktopStoreData>;
      let migrated = false;
      const rawWorkspaces = Array.isArray(parsed.workspaces) ? parsed.workspaces : [];
      const workspaces = rawWorkspaces.map((w) => {
        if (
          w.id === 'bryfo-cloud' &&
          w.url.replace(/\/+$/, '') === LEGACY_PLACEHOLDER_CLOUD_URL &&
          defaultCloudUrl !== LEGACY_PLACEHOLDER_CLOUD_URL
        ) {
          migrated = true;
          return { ...w, url: defaultCloudUrl };
        }
        return w;
      });
      let onboardingCompleted: boolean;
      if (typeof parsed.onboardingCompleted === 'boolean') {
        onboardingCompleted = parsed.onboardingCompleted;
      } else {
        onboardingCompleted = rawWorkspaces.length > 0;
        migrated = true;
      }
      const activeId =
        typeof parsed.activeWorkspaceId === 'string' &&
        workspaces.some((w) => w.id === parsed.activeWorkspaceId)
          ? parsed.activeWorkspaceId
          : workspaces[0]?.id ?? '';
      const localPort =
        typeof parsed.settings?.localPort === 'number' &&
        parsed.settings.localPort >= 1024 &&
        parsed.settings.localPort <= 65535
          ? parsed.settings.localPort
          : DEFAULT_LOCAL_PORT;
      const hibernateAfterMinutes =
        typeof parsed.settings?.hibernateAfterMinutes === 'number' &&
        Number.isFinite(parsed.settings.hibernateAfterMinutes) &&
        parsed.settings.hibernateAfterMinutes >= 0
          ? Math.floor(parsed.settings.hibernateAfterMinutes)
          : DEFAULT_HIBERNATE_MINUTES;
      const trayHibernateAfterMinutes =
        typeof parsed.settings?.trayHibernateAfterMinutes === 'number' &&
        Number.isFinite(parsed.settings.trayHibernateAfterMinutes) &&
        parsed.settings.trayHibernateAfterMinutes >= 0
          ? Math.floor(parsed.settings.trayHibernateAfterMinutes)
          : DEFAULT_TRAY_HIBERNATE_MINUTES;
      const railMode: RailMode =
        parsed.settings?.railMode === 'always' || parsed.settings?.railMode === 'auto'
          ? parsed.settings.railMode
          : DEFAULT_RAIL_MODE;
      let storedDefaultCloudUrl = parsed.settings?.defaultCloudUrl || defaultCloudUrl;
      if (
        storedDefaultCloudUrl.replace(/\/+$/, '') === LEGACY_PLACEHOLDER_CLOUD_URL &&
        defaultCloudUrl !== LEGACY_PLACEHOLDER_CLOUD_URL
      ) {
        storedDefaultCloudUrl = defaultCloudUrl;
        migrated = true;
      }
      try {
        storedDefaultCloudUrl = normalizeServerUrl(storedDefaultCloudUrl);
      } catch {
        storedDefaultCloudUrl = defaultCloudUrl;
        migrated = true;
      }
      let windowBounds: WindowBounds | undefined;
      const rawBounds = parsed.windowBounds;
      if (
        rawBounds &&
        typeof rawBounds.width === 'number' &&
        Number.isFinite(rawBounds.width) &&
        rawBounds.width >= 400 &&
        typeof rawBounds.height === 'number' &&
        Number.isFinite(rawBounds.height) &&
        rawBounds.height >= 300
      ) {
        windowBounds = {
          width: Math.round(rawBounds.width),
          height: Math.round(rawBounds.height),
          ...(typeof rawBounds.x === 'number' && Number.isFinite(rawBounds.x)
            ? { x: Math.round(rawBounds.x) }
            : {}),
          ...(typeof rawBounds.y === 'number' && Number.isFinite(rawBounds.y)
            ? { y: Math.round(rawBounds.y) }
            : {}),
          ...(typeof rawBounds.maximized === 'boolean' ? { maximized: rawBounds.maximized } : {}),
        };
      }
      return {
        data: {
          version: 1,
          onboardingCompleted,
          activeWorkspaceId: activeId,
          workspaces,
          trustedCerts: Array.isArray(parsed.trustedCerts) ? parsed.trustedCerts : [],
          settings: {
            localPort,
            hibernateAfterMinutes,
            trayHibernateAfterMinutes,
            minimizeToTray: parsed.settings?.minimizeToTray ?? true,
            defaultCloudUrl: storedDefaultCloudUrl,
            railMode,
          },
          ...(windowBounds ? { windowBounds } : {}),
        },
        migrated,
      };
    } catch {
      return { data: createDefaultStoreData(defaultCloudUrl), migrated: false };
    }
  }

  private save(): void {
    fs.mkdirSync(path.dirname(this.filePath), { recursive: true });
    const tmp = `${this.filePath}.tmp-${process.pid}`;
    fs.writeFileSync(tmp, JSON.stringify(this.data, null, 2), { encoding: 'utf-8', mode: 0o600 });
    fs.renameSync(tmp, this.filePath);
  }

  getData(): DesktopStoreData {
    return structuredClone(this.data);
  }

  isOnboardingCompleted(): boolean {
    return this.data.onboardingCompleted;
  }

  setOnboardingCompleted(completed: boolean): void {
    this.data.onboardingCompleted = completed;
    this.save();
  }

  listWorkspaces(): WorkspaceConfig[] {
    return this.data.workspaces.map((w) => ({ ...w }));
  }

  getWorkspace(id: string): WorkspaceConfig | undefined {
    const found = this.data.workspaces.find((w) => w.id === id);
    return found ? { ...found } : undefined;
  }

  getActiveWorkspaceId(): string {
    return this.data.activeWorkspaceId;
  }

  setActiveWorkspace(id: string): boolean {
    if (!this.data.workspaces.some((w) => w.id === id)) return false;
    this.data.activeWorkspaceId = id;
    this.save();
    return true;
  }

  addWorkspace(input: {
    name: string;
    url: string;
    kind: WorkspaceKind;
    color?: string;
    deploymentMode?: 'cloud' | 'self_hosted' | 'local';
    serverVersion?: string;
  }): WorkspaceConfig {
    const cleanUrl = normalizeServerUrl(input.url);
    const existing = this.data.workspaces.find((w) => w.url.replace(/\/+$/, '') === cleanUrl);
    if (existing) {
      existing.name = input.name.trim() || existing.name;
      if (input.deploymentMode) existing.deploymentMode = input.deploymentMode;
      if (input.serverVersion) existing.serverVersion = input.serverVersion;
      this.data.activeWorkspaceId = existing.id;
      this.data.onboardingCompleted = true;
      this.save();
      return { ...existing };
    }
    const ws: WorkspaceConfig = {
      id: `ws-${crypto.randomBytes(6).toString('hex')}`,
      name: input.name.trim() || new URL(cleanUrl).hostname,
      url: cleanUrl,
      kind: input.kind,
      color: input.color || WORKSPACE_COLORS[this.data.workspaces.length % WORKSPACE_COLORS.length],
      deploymentMode: input.deploymentMode,
      serverVersion: input.serverVersion,
      createdAt: new Date().toISOString(),
    };
    this.data.workspaces.push(ws);
    this.data.activeWorkspaceId = ws.id;
    this.data.onboardingCompleted = true;
    this.save();
    return { ...ws };
  }

  upsertCloudWorkspace(url?: string, name?: string, serverVersion?: string): WorkspaceConfig {
    const cleanUrl = normalizeServerUrl(url || this.data.settings.defaultCloudUrl || DEFAULT_CLOUD_URL);
    const existing = this.data.workspaces.find(
      (w) =>
        w.id === 'bryfo-cloud' ||
        w.kind === 'cloud' ||
        w.url.replace(/\/+$/, '') === cleanUrl,
    );
    if (existing) {
      existing.url = cleanUrl;
      if (name?.trim()) existing.name = name.trim();
      if (serverVersion) existing.serverVersion = serverVersion;
      this.data.activeWorkspaceId = existing.id;
      this.data.onboardingCompleted = true;
      this.save();
      return { ...existing };
    }
    const ws: WorkspaceConfig = {
      id: 'bryfo-cloud',
      name: name?.trim() || 'Bryfo Cloud',
      url: cleanUrl,
      kind: 'cloud',
      color: '#0038a8',
      deploymentMode: 'cloud',
      serverVersion,
      createdAt: new Date().toISOString(),
    };
    this.data.workspaces.push(ws);
    this.data.activeWorkspaceId = ws.id;
    this.data.onboardingCompleted = true;
    this.save();
    return { ...ws };
  }

  upsertLocalWorkspace(url: string, serverVersion?: string): WorkspaceConfig {
    const cleanUrl = normalizeServerUrl(url);
    const existing = this.data.workspaces.find((w) => w.kind === 'local' || w.id === 'bryfo-local');
    if (existing) {
      existing.url = cleanUrl;
      existing.deploymentMode = 'local';
      if (serverVersion) existing.serverVersion = serverVersion;
      this.data.activeWorkspaceId = existing.id;
      this.data.onboardingCompleted = true;
      this.save();
      return { ...existing };
    }
    const ws: WorkspaceConfig = {
      id: 'bryfo-local',
      name: 'Bryfo Local',
      url: cleanUrl,
      kind: 'local',
      color: '#059669',
      deploymentMode: 'local',
      serverVersion,
      createdAt: new Date().toISOString(),
    };
    this.data.workspaces.push(ws);
    this.data.activeWorkspaceId = ws.id;
    this.data.onboardingCompleted = true;
    this.save();
    return { ...ws };
  }

  removeWorkspace(id: string): boolean {
    if (this.data.workspaces.length <= 1) return false;
    const idx = this.data.workspaces.findIndex((w) => w.id === id);
    if (idx < 0) return false;
    this.data.workspaces.splice(idx, 1);
    if (this.data.activeWorkspaceId === id) {
      this.data.activeWorkspaceId = this.data.workspaces[0].id;
    }
    this.save();
    return true;
  }

  updateSettings(patch: Partial<DesktopSettings>): DesktopSettings {
    const next: DesktopSettings = { ...this.data.settings };
    if (typeof patch.localPort === 'number' && patch.localPort >= 1024 && patch.localPort <= 65535) {
      next.localPort = Math.floor(patch.localPort);
    }
    if (
      typeof patch.hibernateAfterMinutes === 'number' &&
      Number.isFinite(patch.hibernateAfterMinutes) &&
      patch.hibernateAfterMinutes >= 0
    ) {
      next.hibernateAfterMinutes = Math.floor(patch.hibernateAfterMinutes);
    }
    if (
      typeof patch.trayHibernateAfterMinutes === 'number' &&
      Number.isFinite(patch.trayHibernateAfterMinutes) &&
      patch.trayHibernateAfterMinutes >= 0
    ) {
      next.trayHibernateAfterMinutes = Math.floor(patch.trayHibernateAfterMinutes);
    }
    if (typeof patch.minimizeToTray === 'boolean') {
      next.minimizeToTray = patch.minimizeToTray;
    }
    if (typeof patch.defaultCloudUrl === 'string' && patch.defaultCloudUrl.trim()) {
      next.defaultCloudUrl = normalizeServerUrl(patch.defaultCloudUrl);
    }
    if (patch.railMode === 'auto' || patch.railMode === 'always') {
      next.railMode = patch.railMode;
    }
    this.data.settings = next;
    this.save();
    return { ...next };
  }

  getSettings(): DesktopSettings {
    return { ...this.data.settings };
  }

  getWindowBounds(): WindowBounds | undefined {
    return this.data.windowBounds ? { ...this.data.windowBounds } : undefined;
  }

  setWindowBounds(bounds: WindowBounds): void {
    if (
      !Number.isFinite(bounds.width) ||
      !Number.isFinite(bounds.height) ||
      bounds.width < 400 ||
      bounds.height < 300
    ) {
      return;
    }
    const next: WindowBounds = {
      width: Math.round(bounds.width),
      height: Math.round(bounds.height),
      ...(typeof bounds.x === 'number' && Number.isFinite(bounds.x) ? { x: Math.round(bounds.x) } : {}),
      ...(typeof bounds.y === 'number' && Number.isFinite(bounds.y) ? { y: Math.round(bounds.y) } : {}),
      ...(typeof bounds.maximized === 'boolean' ? { maximized: bounds.maximized } : {}),
    };
    this.data.windowBounds = next;
    this.save();
  }

  isCertTrusted(hostPort: string, fingerprintSha256: string): boolean {
    const normHost = hostPort.trim().toLowerCase();
    const normFp = fingerprintSha256.trim().toLowerCase();
    return this.data.trustedCerts.some(
      (c) => c.hostPort.toLowerCase() === normHost && c.fingerprintSha256.toLowerCase() === normFp,
    );
  }

  trustCert(pin: Omit<TrustedCertPin, 'trustedAt'>): void {
    const normHost = pin.hostPort.trim().toLowerCase();
    const normFp = pin.fingerprintSha256.trim().toLowerCase();
    const filtered = this.data.trustedCerts.filter((c) => c.hostPort.toLowerCase() !== normHost);
    filtered.push({
      hostPort: normHost,
      fingerprintSha256: normFp,
      subjectName: pin.subjectName,
      issuerName: pin.issuerName,
      trustedAt: new Date().toISOString(),
    });
    this.data.trustedCerts = filtered;
    this.save();
  }
}
