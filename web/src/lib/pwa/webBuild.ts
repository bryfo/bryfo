import { hasUnsavedWork } from './dirtyGuard';

export const WEB_BUILD_HEADER = 'X-Bryfo-Web-Build';
export const WEB_BUILD_SINCE_HEADER = 'X-Bryfo-Web-Target-Since';
export const STALE_RELOAD_STORAGE_KEY = 'bryfo:stale-assets-reload';
export const BROADCAST_CHANNEL_NAME = 'bryfo-pwa';

const PROBE_THROTTLE_MS = 15_000;
const STALE_RELOAD_WINDOW_MS = 60_000;
const SW_ACTIVATION_TIMEOUT_MS = 2_000;
const SW_INSTALL_WAIT_MS = 4_000;

const STALE_ASSET_PATTERNS = [
  'Failed to fetch dynamically imported module',
  'error loading dynamically imported module',
  'Importing a module script failed',
  'Unable to preload CSS',
  'is not a valid JavaScript MIME type',
  'does not provide an export named',
  'import not found',
  'Importing binding name',
  'ChunkLoadError',
];

export interface WebBuildSnapshot {
  runningBuild: string | null;
  targetBuild: string | null;
  targetSince: number | null;
  swNeedRefresh: boolean;
  staleAssets: boolean;
}

export interface StaleReloadRecord {
  build: string;
  at: number;
}

/** Detect dynamic-import or chunk mismatch errors produced after a new frontend deploy. */
export function isStaleAssetError(err: unknown): boolean {
  if (!err) return false;
  if (typeof err === 'object' && 'name' in err && err.name === 'ChunkLoadError') {
    return true;
  }
  let text = '';
  if (err instanceof Error) {
    text = `${err.name} ${err.message}`;
  } else if (typeof err === 'string') {
    text = err;
  } else if (typeof err === 'object' && 'message' in err && typeof err.message === 'string') {
    text = err.message;
  }
  if (!text) return false;
  return STALE_ASSET_PATTERNS.some((pattern) => text.includes(pattern));
}

/** Read the build hash embedded into index.html at build time. */
export function readRunningBuild(
  doc: Document | undefined = typeof document !== 'undefined' ? document : undefined,
): string | null {
  const val = doc?.querySelector('meta[name="bryfo-build"]')?.getAttribute('content')?.trim();
  return val ? val : null;
}

function readDocumentSince(
  doc: Document | undefined = typeof document !== 'undefined' ? document : undefined,
): number | null {
  const raw = doc
    ?.querySelector('meta[name="bryfo-web-target-since"]')
    ?.getAttribute('content')
    ?.trim();
  if (!raw || !/^\d+$/.test(raw)) return null;
  const parsed = Number(raw);
  return Number.isSafeInteger(parsed) ? parsed : null;
}

function defaultReloadPage(): void {
  if (typeof window !== 'undefined') {
    window.location.reload();
  }
}

function postTargetBroadcast(build: string, since: number | null): void {
  if (typeof BroadcastChannel === 'undefined') return;
  try {
    const channel = new BroadcastChannel(BROADCAST_CHANNEL_NAME);
    channel.postMessage({ type: 'target', build, since });
    channel.close();
  } catch {
    // Ignore BroadcastChannel errors in restricted contexts
  }
}

export class WebBuildMonitor {
  #snapshot: WebBuildSnapshot;
  #lastProbeAt = -Infinity;
  #inFlight: Promise<void> | null = null;
  #listeners = new Set<() => void>();
  #lastBroadcastBuild: string | null = null;

  constructor() {
    const runningBuild = readRunningBuild();
    this.#snapshot = {
      runningBuild,
      targetBuild: runningBuild,
      targetSince: runningBuild ? readDocumentSince() : null,
      swNeedRefresh: false,
      staleAssets: false,
    };
  }

  subscribe = (listener: () => void): (() => void) => {
    this.#listeners.add(listener);
    return () => {
      this.#listeners.delete(listener);
    };
  };

  getSnapshot = (): WebBuildSnapshot => this.#snapshot;

  #emit(): void {
    for (const listener of this.#listeners) {
      listener();
    }
  }

  #setSnapshot(partial: Partial<WebBuildSnapshot>): void {
    const next: WebBuildSnapshot = {
      runningBuild: partial.runningBuild !== undefined ? partial.runningBuild : this.#snapshot.runningBuild,
      targetBuild: partial.targetBuild !== undefined ? partial.targetBuild : this.#snapshot.targetBuild,
      targetSince: partial.targetSince !== undefined ? partial.targetSince : this.#snapshot.targetSince,
      swNeedRefresh: partial.swNeedRefresh !== undefined ? partial.swNeedRefresh : this.#snapshot.swNeedRefresh,
      staleAssets: partial.staleAssets !== undefined ? partial.staleAssets : this.#snapshot.staleAssets,
    };
    if (
      next.runningBuild === this.#snapshot.runningBuild &&
      next.targetBuild === this.#snapshot.targetBuild &&
      next.targetSince === this.#snapshot.targetSince &&
      next.swNeedRefresh === this.#snapshot.swNeedRefresh &&
      next.staleAssets === this.#snapshot.staleAssets
    ) {
      return;
    }
    this.#snapshot = next;
    this.#emit();
  }

  syncRunningBuild(): string | null {
    const runningBuild = readRunningBuild();
    if (runningBuild !== this.#snapshot.runningBuild) {
      const updates: Partial<WebBuildSnapshot> = { runningBuild };
      if (this.#snapshot.targetBuild === null && runningBuild !== null) {
        updates.targetBuild = runningBuild;
      }
      if (this.#snapshot.targetSince === null && runningBuild !== null) {
        updates.targetSince = readDocumentSince();
      }
      this.#setSnapshot(updates);
    }
    return runningBuild;
  }

  observeTarget(build: string | null | undefined, since?: number | null, broadcast = true): void {
    const normalized = build?.trim();
    if (!normalized) return;

    const runningBuild = this.syncRunningBuild();
    const validSince =
      since !== undefined && since !== null && Number.isSafeInteger(since) && since >= 0
        ? since
        : null;
    const currentSince = this.#snapshot.targetSince;
    if (currentSince !== null && validSince !== null && validSince < currentSince) {
      return;
    }

    const nextSince = validSince ?? currentSince;
    this.#setSnapshot({
      targetBuild: normalized,
      targetSince: nextSince,
    });

    if (
      broadcast &&
      runningBuild &&
      normalized !== runningBuild &&
      this.#lastBroadcastBuild !== normalized
    ) {
      this.#lastBroadcastBuild = normalized;
      postTargetBroadcast(normalized, nextSince);
    }
  }

  observeHeaders(headers: Headers): void {
    const build = headers.get(WEB_BUILD_HEADER);
    if (!build) return;
    const rawSince = headers.get(WEB_BUILD_SINCE_HEADER)?.trim();
    const since = rawSince && /^\d+$/.test(rawSince) ? Number(rawSince) : null;
    this.observeTarget(build, since, true);
  }

  markSwNeedRefresh(value: boolean): void {
    this.syncRunningBuild();
    this.#setSnapshot({ swNeedRefresh: value });
  }

  markStaleAssets(value = true): void {
    this.syncRunningBuild();
    this.#setSnapshot({ staleAssets: value });
  }

  async probe(options?: { force?: boolean; fetchImpl?: typeof fetch }): Promise<void> {
    const runningBuild = this.syncRunningBuild();
    if (!runningBuild) return;
    if (this.#inFlight) return this.#inFlight;

    const now = Date.now();
    if (!options?.force && now - this.#lastProbeAt < PROBE_THROTTLE_MS) {
      return;
    }
    this.#lastProbeAt = now;

    const fetchFn = options?.fetchImpl ?? (typeof fetch === 'function' ? fetch : null);
    if (!fetchFn) return;

    const task = fetchFn('/version.json', {
      cache: 'no-store',
      credentials: 'same-origin',
      priority: 'low',
    } as RequestInit)
      .then(async (res) => {
        this.observeHeaders(res.headers);
        if (!res.ok) return;
        const ct = res.headers.get('content-type') || '';
        if (ct && !ct.includes('json')) return;
        const body = (await res.json().catch(() => null)) as {
          build?: unknown;
          since?: unknown;
        } | null;
        if (body && typeof body.build === 'string') {
          const since =
            typeof body.since === 'number' && Number.isSafeInteger(body.since) ? body.since : null;
          this.observeTarget(body.build, since, true);
        }
      })
      .catch(() => {
        // Offline or transient probe failures are handled silently
      })
      .finally(() => {
        this.#inFlight = null;
      });

    this.#inFlight = task;
    return task;
  }

  resetForTest(): void {
    const runningBuild = readRunningBuild();
    this.#lastProbeAt = -Infinity;
    this.#inFlight = null;
    this.#lastBroadcastBuild = null;
    this.#snapshot = {
      runningBuild,
      targetBuild: runningBuild,
      targetSince: runningBuild ? readDocumentSince() : null,
      swNeedRefresh: false,
      staleAssets: false,
    };
    this.#emit();
  }
}

export const webBuildMonitor = new WebBuildMonitor();

async function clearWorkboxPrecacheOnly(): Promise<void> {
  if (typeof window === 'undefined' || !('caches' in window)) return;
  try {
    const names = await window.caches.keys();
    await Promise.all(
      names
        .filter((name) => name.startsWith('workbox-precache'))
        .map((name) => window.caches.delete(name)),
    );
  } catch {
    // Ignore CacheStorage access errors
  }
}

async function warmFreshDocumentCache(): Promise<void> {
  if (typeof window === 'undefined' || typeof fetch !== 'function') return;
  try {
    await fetch(window.location.href, {
      cache: 'reload',
      credentials: 'same-origin',
      headers: { Accept: 'text/html' },
    });
  } catch {
    // Ignore offline or transient network errors before reload
  }
}

function activateWaitingWorkerAndReload(
  worker: ServiceWorker,
  reloadFn: () => void,
): void {
  const sw = navigator.serviceWorker;
  let settled = false;
  let timerId: number | null = null;

  const finish = () => {
    if (settled) return;
    settled = true;
    sw.removeEventListener('controllerchange', finish);
    if (timerId !== null) window.clearTimeout(timerId);
    reloadFn();
  };

  sw.addEventListener('controllerchange', finish);
  timerId = window.setTimeout(finish, SW_ACTIVATION_TIMEOUT_MS);
  worker.postMessage({ type: 'SKIP_WAITING' });
}

/** Activate any pending Service Worker without unregistering Push subscriptions, then reload. */
export async function reloadPageWithSwHandling(options?: {
  reloadFn?: () => void;
  updateSw?: ((reloadPage?: boolean) => Promise<void>) | null;
  registration?: ServiceWorkerRegistration | null;
}): Promise<void> {
  const reload = options?.reloadFn ?? defaultReloadPage;
  const snap = webBuildMonitor.getSnapshot();
  const hasWaiting = Boolean(options?.registration?.waiting);

  if (options?.updateSw && (snap.swNeedRefresh || hasWaiting)) {
    let settled = false;
    let timerId: number | null = null;
    const sw = typeof navigator !== 'undefined' && 'serviceWorker' in navigator
      ? navigator.serviceWorker
      : null;

    const finish = () => {
      if (settled) return;
      settled = true;
      sw?.removeEventListener('controllerchange', finish);
      if (timerId !== null) window.clearTimeout(timerId);
      reload();
    };

    sw?.addEventListener('controllerchange', finish);
    timerId = window.setTimeout(finish, SW_ACTIVATION_TIMEOUT_MS);
    try {
      await options.updateSw(true);
    } catch {
      finish();
    }
    return;
  }

  if (
    typeof navigator !== 'undefined' &&
    'serviceWorker' in navigator &&
    navigator.serviceWorker.controller
  ) {
    const reg =
      options?.registration ??
      (await navigator.serviceWorker.getRegistration().catch(() => undefined));

    if (reg) {
      await Promise.race([
        reg.update().catch(() => undefined),
        new Promise<void>((resolve) => window.setTimeout(resolve, 2_000)),
      ]);

      const installing = reg.installing;
      if (installing && !reg.waiting) {
        await new Promise<void>((resolve) => {
          const timeoutId = window.setTimeout(() => {
            installing.removeEventListener('statechange', onStateChange);
            resolve();
          }, SW_INSTALL_WAIT_MS);
          const onStateChange = () => {
            if (installing.state === 'installed' || installing.state === 'redundant') {
              installing.removeEventListener('statechange', onStateChange);
              window.clearTimeout(timeoutId);
              resolve();
            }
          };
          installing.addEventListener('statechange', onStateChange);
        });
      }

      if (reg.waiting) {
        activateWaitingWorkerAndReload(reg.waiting, reload);
        return;
      }
    }

    // Preserve the SW registration (and any Web Push subscription) while dropping stale precache entries
    // and forcing a fresh HTML revalidation into the browser cache before reloading.
    await clearWorkboxPrecacheOnly();
    await warmFreshDocumentCache();
    reload();
    return;
  }

  await warmFreshDocumentCache();
  reload();
}

/** Decide whether a preload chunk failure should auto-reload once or prompt the user cleanly. */
export function decidePreloadRecovery(params: {
  runningBuild: string | null;
  stored: StaleReloadRecord | null;
  now: number;
  dirty: boolean;
}): 'reload' | 'prompt' {
  if (params.dirty) return 'prompt';
  const effectiveBuild = params.runningBuild || 'unknown';
  if (
    params.stored &&
    params.stored.build === effectiveBuild &&
    params.now - params.stored.at < STALE_RELOAD_WINDOW_MS
  ) {
    return 'prompt';
  }
  return 'reload';
}

function readStoredPreloadReload(): StaleReloadRecord | null {
  try {
    const raw = window.sessionStorage.getItem(STALE_RELOAD_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as unknown;
    if (
      parsed &&
      typeof parsed === 'object' &&
      'build' in parsed &&
      typeof parsed.build === 'string' &&
      'at' in parsed &&
      typeof parsed.at === 'number'
    ) {
      return { build: parsed.build, at: parsed.at };
    }
  } catch {
    // Ignore storage read/parse errors
  }
  return null;
}

function writeStoredPreloadReload(record: StaleReloadRecord): void {
  try {
    window.sessionStorage.setItem(STALE_RELOAD_STORAGE_KEY, JSON.stringify(record));
  } catch {
    // Ignore storage quota/privacy errors
  }
}

/** Install a global vite:preloadError listener for stale lazy-chunk recovery across all routes. */
export function installPreloadErrorHandler(reloadFn?: () => void): () => void {
  if (typeof window === 'undefined') {
    return () => {};
  }

  const onPreloadError = (event: Event) => {
    const runningBuild = webBuildMonitor.syncRunningBuild();
    const now = Date.now();
    const action = decidePreloadRecovery({
      runningBuild,
      stored: readStoredPreloadReload(),
      now,
      dirty: hasUnsavedWork(),
    });

    if (action === 'reload') {
      event.preventDefault();
      writeStoredPreloadReload({ build: runningBuild || 'unknown', at: now });
      void reloadPageWithSwHandling({ reloadFn });
      return;
    }

    webBuildMonitor.markStaleAssets(true);
  };

  window.addEventListener('vite:preloadError', onPreloadError);
  return () => {
    window.removeEventListener('vite:preloadError', onPreloadError);
  };
}
