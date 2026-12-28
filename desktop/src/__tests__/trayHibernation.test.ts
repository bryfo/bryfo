import { EventEmitter } from 'node:events';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { mockSessions, createdViews, MockWebContentsView } = vi.hoisted(() => {
  const { EventEmitter: EE } = require('node:events') as typeof import('node:events');
  const sessions = new Map<
    string,
    {
      availableSpellCheckerLanguages: string[];
      setSpellCheckerLanguages: ReturnType<typeof vi.fn>;
      setPermissionRequestHandler: ReturnType<typeof vi.fn>;
      setPermissionCheckHandler: ReturnType<typeof vi.fn>;
      setCertificateVerifyProc: ReturnType<typeof vi.fn>;
      clearStorageData: ReturnType<typeof vi.fn>;
      cookies: { set: ReturnType<typeof vi.fn> };
    }
  >();

  let nextId = 1;
  const views: MockView[] = [];

  class MockWC extends EE {
    readonly id = nextId++;
    destroyed = false;
    currentUrl = '';
    throttlingHistory: boolean[] = [];
    loadURL = vi.fn(async (url: string) => {
      this.currentUrl = url;
    });
    reload = vi.fn();
    insertCSS = vi.fn(async () => '');
    setWindowOpenHandler = vi.fn();
    setBackgroundThrottling = vi.fn((throttled: boolean) => {
      this.throttlingHistory.push(throttled);
    });
    getURL = vi.fn(() => this.currentUrl);
    isDestroyed = vi.fn(() => this.destroyed);
    close = vi.fn(() => {
      this.destroyed = true;
    });
  }

  class MockView {
    readonly webContents = new MockWC();
    bounds: { x: number; y: number; width: number; height: number } | null = null;
    constructor(_opts?: unknown) {
      views.push(this);
    }
    setBounds(bounds: { x: number; y: number; width: number; height: number }): void {
      this.bounds = bounds;
    }
  }

  return { mockSessions: sessions, createdViews: views, MockWebContentsView: MockView };
});

vi.mock('electron', () => ({
  app: {
    getLocale: () => 'zh-CN',
    getVersion: () => '0.3.0',
  },
  clipboard: { writeText: vi.fn() },
  Menu: { buildFromTemplate: vi.fn(() => ({ popup: vi.fn() })) },
  nativeTheme: { shouldUseDarkColors: false },
  session: {
    fromPartition: (partition: string) => {
      let ses = mockSessions.get(partition);
      if (!ses) {
        ses = {
          availableSpellCheckerLanguages: ['en-US', 'zh-CN', 'fr'],
          setSpellCheckerLanguages: vi.fn(),
          setPermissionRequestHandler: vi.fn(),
          setPermissionCheckHandler: vi.fn(),
          setCertificateVerifyProc: vi.fn(),
          clearStorageData: vi.fn(async () => {}),
          cookies: { set: vi.fn(async () => {}) },
        };
        mockSessions.set(partition, ses);
      }
      return ses;
    },
  },
  shell: { openExternal: vi.fn() },
  WebContentsView: MockWebContentsView,
}));

import type { BrowserWindow } from 'electron';
import type { LocalRuntimeManager } from '../main/localRuntime';
import { DesktopOAuthCoordinator } from '../main/oauthCoordinator';
import { DesktopConfigStore } from '../main/store';
import {
  extractSameOriginRelativePath,
  LOCAL_SIDECAR_IDLE_SUSPEND_MS,
  resolveSpellCheckerLanguages,
  shouldSuspendIdleLocalSidecar,
  WorkspaceManager,
} from '../main/workspaceManager';

class MockBrowserWindow extends EventEmitter {
  visible = true;
  minimized = false;
  destroyed = false;
  children: unknown[] = [];
  contentView = {
    get children() {
      return this._children;
    },
    _children: [] as unknown[],
    addChildView: (view: unknown) => {
      if (!this.contentView._children.includes(view)) {
        this.contentView._children.push(view);
      }
    },
    removeChildView: (view: unknown) => {
      this.contentView._children = this.contentView._children.filter((c) => c !== view);
    },
  };
  isDestroyed = () => this.destroyed;
  isVisible = () => this.visible;
  isMinimized = () => this.minimized;
  getContentBounds = () => ({ width: 1280, height: 800 });
  setBackgroundColor = vi.fn();
  show = () => {
    this.visible = true;
    this.minimized = false;
    this.emit('show');
  };
  hide = () => {
    this.visible = false;
    this.emit('hide');
  };
}

const tempDirs: string[] = [];

function createTestStore(): DesktopConfigStore {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bryfo-tray-hib-'));
  tempDirs.push(dir);
  return new DesktopConfigStore(path.join(dir, 'config.json'));
}

describe('tray hibernation & memory helpers', () => {
  it('extracts same-origin relative path including search and hash', () => {
    expect(
      extractSameOriginRelativePath(
        'https://app.bryfo.com/inbox/thread-42?view=compact#reply',
        'https://app.bryfo.com',
      ),
    ).toBe('/inbox/thread-42?view=compact#reply');
    expect(extractSameOriginRelativePath('https://app.bryfo.com/', 'https://app.bryfo.com')).toBe('/');
    expect(extractSameOriginRelativePath('https://evil.example/phish', 'https://app.bryfo.com')).toBeNull();
    expect(extractSameOriginRelativePath('file:///etc/passwd', 'https://app.bryfo.com')).toBeNull();
    expect(extractSameOriginRelativePath('not-a-url', 'https://app.bryfo.com')).toBeNull();
  });

  it('resolves lean spellchecker languages matching active locale', () => {
    expect(resolveSpellCheckerLanguages('en')).toEqual(['en-US']);
    expect(resolveSpellCheckerLanguages('en-US')).toEqual(['en-US']);
    expect(resolveSpellCheckerLanguages('zh-CN')).toEqual(['en-US', 'zh-CN']);
    expect(resolveSpellCheckerLanguages('zh')).toEqual(['en-US', 'zh-CN']);
  });

  it('decides idle local sidecar suspension conservatively', () => {
    const base = {
      hasLocalWorkspace: true,
      activeWorkspaceKind: 'cloud' as const,
      localRunning: true,
      migrationRunning: false,
      lastLocalActiveAt: 1_000,
      now: 1_000 + LOCAL_SIDECAR_IDLE_SUSPEND_MS,
    };
    expect(shouldSuspendIdleLocalSidecar(base)).toBe(true);
    expect(shouldSuspendIdleLocalSidecar({ ...base, now: base.now - 1 })).toBe(false);
    expect(shouldSuspendIdleLocalSidecar({ ...base, activeWorkspaceKind: 'local' })).toBe(false);
    expect(shouldSuspendIdleLocalSidecar({ ...base, migrationRunning: true })).toBe(false);
    expect(shouldSuspendIdleLocalSidecar({ ...base, localRunning: false })).toBe(false);
    expect(shouldSuspendIdleLocalSidecar({ ...base, hasLocalWorkspace: false })).toBe(false);
    expect(shouldSuspendIdleLocalSidecar({ ...base, lastLocalActiveAt: null })).toBe(false);
  });
});

describe('WorkspaceManager tray deep hibernation & idle sidecar suspend', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    createdViews.length = 0;
    mockSessions.clear();
  });

  afterEach(() => {
    vi.useRealTimers();
    while (tempDirs.length > 0) {
      fs.rmSync(tempDirs.pop()!, { recursive: true, force: true });
    }
  });

  it('destroys all views after trayHibernateAfterMinutes, keeps local sidecar alive, and restores saved URL on show', async () => {
    const store = createTestStore();
    const cloud = store.upsertCloudWorkspace('https://app.bryfo.com');
    const local = store.upsertLocalWorkspace('http://127.0.0.1:18470');
    const win = new MockBrowserWindow();

    let localRunning = true;
    const localRuntime = {
      isRunning: vi.fn(() => localRunning),
      start: vi.fn(async () => {
        localRunning = true;
        return { state: 'running' as const, url: 'http://127.0.0.1:18470', port: 18470 };
      }),
      stop: vi.fn(async () => {
        localRunning = false;
        return { state: 'stopped' as const };
      }),
      bootstrapSessionCookie: vi.fn(async () => ({ url: 'http://127.0.0.1:18470', sessionId: 'sid-1' })),
    };

    const onStateUpdated = vi.fn();
    const mgr = new WorkspaceManager({
      mainWindow: win as unknown as BrowserWindow,
      store,
      oauth: new DesktopOAuthCoordinator(),
      localRuntime: localRuntime as unknown as LocalRuntimeManager,
      workspacePreloadPath: '/tmp/preload.js',
      onStateUpdated,
    });

    mgr.activateWorkspace(local.id);
    mgr.activateWorkspace(cloud.id);
    await Promise.resolve();

    expect(createdViews).toHaveLength(2);
    const localView = createdViews[0];
    const cloudView = createdViews[1];
    // Inactive local view is throttled; active cloud view is unthrottled.
    expect(localView.webContents.setBackgroundThrottling).toHaveBeenLastCalledWith(true);
    expect(cloudView.webContents.setBackgroundThrottling).toHaveBeenLastCalledWith(false);
    // Spellchecker configured to lean language list.
    expect(mockSessions.get(`persist:bryfo-${cloud.id}`)?.setSpellCheckerLanguages).toHaveBeenCalledWith([
      'en-US',
      'zh-CN',
    ]);

    // Simulate user reading a specific thread in the active cloud workspace.
    cloudView.webContents.currentUrl = 'https://app.bryfo.com/mail/inbox/99?filter=unread#msg-3';

    // Hide window to tray -> timer starts (default 5 minutes).
    win.hide();
    expect(cloudView.webContents.setBackgroundThrottling).toHaveBeenLastCalledWith(true);

    // Just before 5 minutes: still alive.
    await vi.advanceTimersByTimeAsync(4 * 60_000 + 59_000);
    expect(mgr.isWorkspaceHibernated(cloud.id)).toBe(false);
    expect(mgr.isWorkspaceHibernated(local.id)).toBe(false);

    // Cross 5 minutes: ALL views destroyed, localRuntime stays alive!
    await vi.advanceTimersByTimeAsync(1_000);
    expect(mgr.isWorkspaceHibernated(cloud.id)).toBe(true);
    expect(mgr.isWorkspaceHibernated(local.id)).toBe(true);
    expect(cloudView.webContents.destroyed).toBe(true);
    expect(localView.webContents.destroyed).toBe(true);
    expect(localRuntime.stop).not.toHaveBeenCalled();

    // Show window -> active workspace view recreated and navigated to saved relative path!
    win.show();
    expect(mgr.isWorkspaceHibernated(cloud.id)).toBe(false);
    expect(mgr.isWorkspaceHibernated(local.id)).toBe(true);
    const restoredView = createdViews[2];
    expect(restoredView.webContents.loadURL).toHaveBeenCalledWith(
      'https://app.bryfo.com/mail/inbox/99?filter=unread#msg-3',
    );
    expect(restoredView.webContents.setBackgroundThrottling).toHaveBeenLastCalledWith(false);

    mgr.destroy();
  });

  it('cancels pending tray hibernation timer on show and honors trayHibernateAfterMinutes=0', async () => {
    const store = createTestStore();
    const cloud = store.upsertCloudWorkspace('https://app.bryfo.com');
    const win = new MockBrowserWindow();

    const mgr = new WorkspaceManager({
      mainWindow: win as unknown as BrowserWindow,
      store,
      oauth: new DesktopOAuthCoordinator(),
      workspacePreloadPath: '/tmp/preload.js',
      onStateUpdated: vi.fn(),
    });

    mgr.activateWorkspace(cloud.id);
    win.hide();
    await vi.advanceTimersByTimeAsync(3 * 60_000);
    win.show();
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    expect(mgr.isWorkspaceHibernated(cloud.id)).toBe(false);

    // Disable tray hibernation explicitly.
    store.updateSettings({ trayHibernateAfterMinutes: 0 });
    win.hide();
    await vi.advanceTimersByTimeAsync(60 * 60_000);
    expect(mgr.isWorkspaceHibernated(cloud.id)).toBe(false);

    mgr.destroy();
  });

  it('auto-suspends idle local sidecar after 30 minutes away unless migration is running, and restarts on switch back', async () => {
    const store = createTestStore();
    const local = store.upsertLocalWorkspace('http://127.0.0.1:18470');
    const cloud = store.upsertCloudWorkspace('https://app.bryfo.com');
    const win = new MockBrowserWindow();

    let localRunning = true;
    let migrationActive = true;
    const localRuntime = {
      isRunning: vi.fn(() => localRunning),
      start: vi.fn(async () => {
        localRunning = true;
        return { state: 'running' as const, url: 'http://127.0.0.1:18470', port: 18470 };
      }),
      stop: vi.fn(async () => {
        localRunning = false;
        return { state: 'stopped' as const };
      }),
      bootstrapSessionCookie: vi.fn(async () => ({ url: 'http://127.0.0.1:18470', sessionId: 'sid-2' })),
    };

    const mgr = new WorkspaceManager({
      mainWindow: win as unknown as BrowserWindow,
      store,
      oauth: new DesktopOAuthCoordinator(),
      localRuntime: localRuntime as unknown as LocalRuntimeManager,
      isMigrationRunning: () => migrationActive,
      workspacePreloadPath: '/tmp/preload.js',
      onStateUpdated: vi.fn(),
    });

    // Activate local, then switch away to cloud.
    mgr.activateWorkspace(local.id);
    mgr.activateWorkspace(cloud.id);

    // While migration is running, local sidecar must NOT suspend even after 30 min.
    await vi.advanceTimersByTimeAsync(31 * 60_000);
    expect(localRuntime.stop).not.toHaveBeenCalled();

    // Once migration completes, next sweep suspends the idle local sidecar.
    migrationActive = false;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(localRuntime.stop).toHaveBeenCalledTimes(1);
    expect(localRunning).toBe(false);

    // Switching back to local transparently restarts it via ensureLocalRunning().
    localRuntime.start.mockClear();
    mgr.activateWorkspace(local.id);
    await Promise.resolve();
    expect(localRuntime.start).toHaveBeenCalledWith(18470);

    mgr.destroy();
  });
});
