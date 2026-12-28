import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import {
  DEFAULT_CLOUD_URL,
  DEFAULT_HIBERNATE_MINUTES,
  DEFAULT_LOCAL_PORT,
  DEFAULT_RAIL_MODE,
  DEFAULT_TRAY_HIBERNATE_MINUTES,
  DesktopConfigStore,
} from '../main/store';

const tempDirs: string[] = [];

function createTempStorePath(prefix: string): string {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  tempDirs.push(tmpDir);
  return path.join(tmpDir, 'config.json');
}

afterEach(() => {
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop()!;
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

describe('DesktopConfigStore', () => {
  it('starts fresh installs uninitialized with empty workspaces and default settings', () => {
    const storePath = createTempStorePath('bryfo-desktop-fresh-');
    const store = new DesktopConfigStore(storePath);

    expect(DEFAULT_CLOUD_URL).toBe('https://app.bryfo.com');
    expect(DEFAULT_RAIL_MODE).toBe('auto');
    expect(store.isOnboardingCompleted()).toBe(false);
    expect(store.listWorkspaces()).toEqual([]);
    expect(store.getActiveWorkspaceId()).toBe('');
    expect(DEFAULT_TRAY_HIBERNATE_MINUTES).toBe(5);
    expect(store.getSettings()).toEqual({
      localPort: DEFAULT_LOCAL_PORT,
      hibernateAfterMinutes: DEFAULT_HIBERNATE_MINUTES,
      trayHibernateAfterMinutes: DEFAULT_TRAY_HIBERNATE_MINUTES,
      minimizeToTray: true,
      defaultCloudUrl: 'https://app.bryfo.com',
      railMode: 'auto',
    });
    expect(fs.existsSync(storePath)).toBe(false);
  });

  it('migrates legacy config without onboardingCompleted and replaces placeholder cloud URL on disk', () => {
    const storePath = createTempStorePath('bryfo-desktop-migrate-');
    const legacyConfig = {
      version: 1,
      activeWorkspaceId: 'bryfo-cloud',
      workspaces: [
        {
          id: 'bryfo-cloud',
          name: 'Bryfo Cloud',
          url: 'https://app.bryfo.example/',
          kind: 'cloud',
          color: '#2563eb',
          deploymentMode: 'cloud',
          createdAt: '2026-01-01T00:00:00.000Z',
        },
      ],
      trustedCerts: [],
      settings: {
        localPort: 18471,
        hibernateAfterMinutes: 45,
        minimizeToTray: false,
        defaultCloudUrl: 'https://app.bryfo.example',
      },
    };
    fs.writeFileSync(storePath, JSON.stringify(legacyConfig, null, 2), 'utf-8');

    const migrated = new DesktopConfigStore(storePath, 'https://app.bryfo.com');
    expect(migrated.isOnboardingCompleted()).toBe(true);
    expect(migrated.getWorkspace('bryfo-cloud')?.url).toBe('https://app.bryfo.com');
    expect(migrated.getSettings().defaultCloudUrl).toBe('https://app.bryfo.com');
    expect(migrated.getSettings().localPort).toBe(18471);
    expect(migrated.getSettings().hibernateAfterMinutes).toBe(45);
    expect(migrated.getSettings().trayHibernateAfterMinutes).toBe(5);
    expect(migrated.getSettings().minimizeToTray).toBe(false);
    expect(migrated.getSettings().railMode).toBe('auto');

    // Ensure migration was written back to disk.
    const raw = JSON.parse(fs.readFileSync(storePath, 'utf-8')) as {
      onboardingCompleted: boolean;
      workspaces: Array<{ id: string; url: string }>;
      settings: { defaultCloudUrl: string; railMode: string };
    };
    expect(raw.onboardingCompleted).toBe(true);
    expect(raw.workspaces.find((w) => w.id === 'bryfo-cloud')?.url).toBe('https://app.bryfo.com');
    expect(raw.settings.defaultCloudUrl).toBe('https://app.bryfo.com');
    expect(raw.settings.railMode).toBe('auto');
  });

  it('infers onboardingCompleted=false for legacy config with empty workspaces and persists it', () => {
    const storePath = createTempStorePath('bryfo-desktop-legacy-empty-');
    fs.writeFileSync(
      storePath,
      JSON.stringify({
        version: 1,
        activeWorkspaceId: 'missing-id',
        workspaces: [],
        settings: { railMode: 'invalid' },
      }),
      'utf-8',
    );

    const store = new DesktopConfigStore(storePath, 'https://app.bryfo.com');
    expect(store.isOnboardingCompleted()).toBe(false);
    expect(store.getActiveWorkspaceId()).toBe('');
    expect(store.getSettings().railMode).toBe('auto');

    const raw = JSON.parse(fs.readFileSync(storePath, 'utf-8')) as { onboardingCompleted: boolean };
    expect(raw.onboardingCompleted).toBe(false);
  });

  it('coexists upsertCloudWorkspace and upsertLocalWorkspace idempotently and marks onboarding completed', () => {
    const storePath = createTempStorePath('bryfo-desktop-upsert-');
    const store = new DesktopConfigStore(storePath);
    expect(store.isOnboardingCompleted()).toBe(false);

    const cloud = store.upsertCloudWorkspace();
    expect(cloud.id).toBe('bryfo-cloud');
    expect(cloud.name).toBe('Bryfo Cloud');
    expect(cloud.url).toBe('https://app.bryfo.com');
    expect(cloud.kind).toBe('cloud');
    expect(cloud.color).toBe('#0038a8');
    expect(cloud.deploymentMode).toBe('cloud');
    expect(store.isOnboardingCompleted()).toBe(true);
    expect(store.getActiveWorkspaceId()).toBe('bryfo-cloud');

    const cloudUpdated = store.upsertCloudWorkspace('https://cloud.example.com/', 'My Cloud', '1.2.3');
    expect(cloudUpdated.id).toBe('bryfo-cloud');
    expect(cloudUpdated.url).toBe('https://cloud.example.com');
    expect(cloudUpdated.name).toBe('My Cloud');
    expect(cloudUpdated.serverVersion).toBe('1.2.3');
    expect(store.listWorkspaces()).toHaveLength(1);

    const local = store.upsertLocalWorkspace('http://127.0.0.1:18470/', '1.2.3');
    expect(local.id).toBe('bryfo-local');
    expect(local.url).toBe('http://127.0.0.1:18470');
    expect(local.kind).toBe('local');
    expect(store.getActiveWorkspaceId()).toBe('bryfo-local');
    expect(store.listWorkspaces()).toHaveLength(2);

    const localUpdated = store.upsertLocalWorkspace('http://127.0.0.1:18480', '1.2.4');
    expect(localUpdated.id).toBe('bryfo-local');
    expect(localUpdated.url).toBe('http://127.0.0.1:18480');
    expect(localUpdated.serverVersion).toBe('1.2.4');
    expect(store.listWorkspaces()).toHaveLength(2);

    const reloaded = new DesktopConfigStore(storePath);
    expect(reloaded.isOnboardingCompleted()).toBe(true);
    expect(reloaded.listWorkspaces()).toHaveLength(2);
    expect(reloaded.getActiveWorkspaceId()).toBe('bryfo-local');
    expect(reloaded.getWorkspace('bryfo-cloud')?.url).toBe('https://cloud.example.com');
    expect(reloaded.getWorkspace('bryfo-local')?.url).toBe('http://127.0.0.1:18480');
  });

  it('persists railMode setting and onboarding toggle across reload', () => {
    const storePath = createTempStorePath('bryfo-desktop-settings-');
    const store = new DesktopConfigStore(storePath);
    expect(store.getSettings().railMode).toBe('auto');

    store.updateSettings({ railMode: 'always' });
    store.setOnboardingCompleted(true);
    const reloaded = new DesktopConfigStore(storePath);
    expect(reloaded.getSettings().railMode).toBe('always');
    expect(reloaded.isOnboardingCompleted()).toBe(true);

    reloaded.updateSettings({ railMode: 'bogus' as 'auto' });
    expect(reloaded.getSettings().railMode).toBe('always');

    reloaded.setOnboardingCompleted(false);
    const reloadedAgain = new DesktopConfigStore(storePath);
    expect(reloadedAgain.isOnboardingCompleted()).toBe(false);
  });

  it('defaults trayHibernateAfterMinutes to 5, persists valid updates, and ignores invalid values', () => {
    const storePath = createTempStorePath('bryfo-desktop-tray-hibernate-');
    const store = new DesktopConfigStore(storePath);
    expect(store.getSettings().trayHibernateAfterMinutes).toBe(5);

    store.updateSettings({ trayHibernateAfterMinutes: 15 });
    expect(store.getSettings().trayHibernateAfterMinutes).toBe(15);

    const reloaded = new DesktopConfigStore(storePath);
    expect(reloaded.getSettings().trayHibernateAfterMinutes).toBe(15);

    // 0 explicitly disables tray hibernation
    reloaded.updateSettings({ trayHibernateAfterMinutes: 0 });
    expect(new DesktopConfigStore(storePath).getSettings().trayHibernateAfterMinutes).toBe(0);

    // Fractional minutes are floored
    reloaded.updateSettings({ trayHibernateAfterMinutes: 7.9 });
    expect(reloaded.getSettings().trayHibernateAfterMinutes).toBe(7);

    // Negative / NaN values are ignored
    reloaded.updateSettings({ trayHibernateAfterMinutes: -5 });
    expect(reloaded.getSettings().trayHibernateAfterMinutes).toBe(7);
    reloaded.updateSettings({ trayHibernateAfterMinutes: Number.NaN });
    expect(reloaded.getSettings().trayHibernateAfterMinutes).toBe(7);

    // Corrupted on-disk value falls back to default 5
    const raw = JSON.parse(fs.readFileSync(storePath, 'utf-8')) as {
      settings: Record<string, unknown>;
    };
    raw.settings.trayHibernateAfterMinutes = 'invalid';
    fs.writeFileSync(storePath, JSON.stringify(raw, null, 2), 'utf-8');
    expect(new DesktopConfigStore(storePath).getSettings().trayHibernateAfterMinutes).toBe(5);
  });

  it('persists workspaces, cert pins, and prevents removing the last workspace', () => {
    const storePath = createTempStorePath('bryfo-desktop-test-');
    const store = new DesktopConfigStore(storePath);
    expect(store.getSettings().localPort).toBe(DEFAULT_LOCAL_PORT);
    expect(store.listWorkspaces()).toHaveLength(0);

    const cloud = store.upsertCloudWorkspace();
    expect(store.listWorkspaces()).toHaveLength(1);
    expect(store.isOnboardingCompleted()).toBe(true);

    const added = store.addWorkspace({
      name: 'Home NAS',
      url: 'https://nas.example.com/',
      kind: 'self_hosted',
    });
    expect(added.url).toBe('https://nas.example.com');
    expect(store.getActiveWorkspaceId()).toBe(added.id);

    store.trustCert({
      hostPort: 'nas.example.com:443',
      fingerprintSha256: 'sha256/AABBCC',
      subjectName: 'nas.example.com',
      issuerName: 'Self-Signed',
    });

    // Reload from disk to verify atomic persistence.
    const reloaded = new DesktopConfigStore(storePath);
    expect(reloaded.listWorkspaces()).toHaveLength(2);
    expect(reloaded.isCertTrusted('nas.example.com:443', 'sha256/aabbcc')).toBe(true);
    expect(reloaded.isCertTrusted('nas.example.com:443', 'sha256/WRONG')).toBe(false);

    expect(reloaded.removeWorkspace(added.id)).toBe(true);
    expect(reloaded.listWorkspaces()).toHaveLength(1);
    expect(reloaded.getActiveWorkspaceId()).toBe(cloud.id);
    // Cannot remove the last remaining workspace.
    expect(reloaded.removeWorkspace(reloaded.listWorkspaces()[0].id)).toBe(false);
  });

  it('falls back to fresh uninitialized state when config file is corrupted', () => {
    const storePath = createTempStorePath('bryfo-desktop-corrupt-');
    fs.writeFileSync(storePath, '{not valid json', 'utf-8');

    const store = new DesktopConfigStore(storePath);
    expect(store.isOnboardingCompleted()).toBe(false);
    expect(store.listWorkspaces()).toEqual([]);
    expect(store.getActiveWorkspaceId()).toBe('');
    expect(store.getSettings().railMode).toBe('auto');
  });

  it('rejects non-http(s) URLs in workspace mutations and defaultCloudUrl setting', () => {
    const storePath = createTempStorePath('bryfo-desktop-url-guard-');
    const store = new DesktopConfigStore(storePath);

    expect(() =>
      store.addWorkspace({ name: 'Bad File', url: 'file:///etc/passwd', kind: 'self_hosted' }),
    ).toThrow(/http|invalid url/i);
    expect(() =>
      store.addWorkspace({ name: 'Bad JS', url: 'javascript:alert(1)', kind: 'self_hosted' }),
    ).toThrow(/http|invalid url/i);
    expect(() => store.upsertCloudWorkspace('file:///tmp/x')).toThrow(/http|invalid url/i);
    expect(() => store.upsertLocalWorkspace('javascript:alert(1)')).toThrow(/http|invalid url/i);
    expect(() => store.updateSettings({ defaultCloudUrl: 'file:///etc/hosts' })).toThrow(/http|invalid url/i);
    expect(() => store.updateSettings({ defaultCloudUrl: 'javascript:void(0)' })).toThrow(/http|invalid url/i);

    expect(store.listWorkspaces()).toEqual([]);
    expect(store.getSettings().defaultCloudUrl).toBe('https://app.bryfo.com');
  });

  it('persists valid windowBounds and ignores malformed bounds on reload', () => {
    const storePath = createTempStorePath('bryfo-desktop-bounds-');
    const store = new DesktopConfigStore(storePath);
    expect(store.getWindowBounds()).toBeUndefined();

    store.setWindowBounds({ x: 40, y: 24, width: 1200, height: 700, maximized: true });
    const reloaded = new DesktopConfigStore(storePath);
    expect(reloaded.getWindowBounds()).toEqual({
      x: 40,
      y: 24,
      width: 1200,
      height: 700,
      maximized: true,
    });

    // Ignoring invalid dimensions
    reloaded.setWindowBounds({ width: 10, height: 10 });
    expect(reloaded.getWindowBounds()?.width).toBe(1200);

    // Malformed bounds on disk are dropped cleanly
    const raw = JSON.parse(fs.readFileSync(storePath, 'utf-8')) as Record<string, unknown>;
    raw.windowBounds = { width: 'bad', height: 500 };
    fs.writeFileSync(storePath, JSON.stringify(raw, null, 2), 'utf-8');
    const reloadedBad = new DesktopConfigStore(storePath);
    expect(reloadedBad.getWindowBounds()).toBeUndefined();
  });
});
