import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation } from 'react-router';
import { Alert, AlertDialog, Button, toast } from '@heroui/react';
import { hasUnsavedWork } from '@/lib/pwa/dirtyGuard';
import {
  BROADCAST_CHANNEL_NAME,
  reloadPageWithSwHandling,
  webBuildMonitor,
} from '@/lib/pwa/webBuild';
import { loadRegisterSW } from '@/lib/pwa/swRegister';
import { isDesktopApp } from '@/lib/desktop/bridge';
import { cn } from '@/lib/utils';

const VERSION_POLL_INTERVAL_MS = 60_000;
const VISIBILITY_THROTTLE_MS = 250;

export interface PwaUpdatePromptProps {
  /** Override reload execution in automated tests. */
  onReload?: () => void;
}

export function PwaUpdatePrompt({ onReload }: PwaUpdatePromptProps) {
  const { t } = useTranslation(['common']);
  const location = useLocation();
  const snap = useSyncExternalStore(
    webBuildMonitor.subscribe,
    webBuildMonitor.getSnapshot,
    webBuildMonitor.getSnapshot,
  );

  const [dismissedKey, setDismissedKey] = useState<string | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [isOnline, setIsOnline] = useState(() =>
    typeof navigator !== 'undefined' ? navigator.onLine !== false : true,
  );

  const updateSwRef = useRef<((reloadPage?: boolean) => Promise<void>) | null>(null);
  const swRegRef = useRef<ServiceWorkerRegistration | null>(null);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const handleOnline = () => setIsOnline(true);
    const handleOffline = () => setIsOnline(false);
    setIsOnline(typeof navigator !== 'undefined' ? navigator.onLine !== false : true);
    window.addEventListener('online', handleOnline);
    window.addEventListener('offline', handleOffline);
    return () => {
      window.removeEventListener('online', handleOnline);
      window.removeEventListener('offline', handleOffline);
    };
  }, []);

  const isOutdated =
    snap.runningBuild !== null &&
    snap.targetBuild !== null &&
    snap.targetBuild !== snap.runningBuild;

  const hasOffer = snap.staleAssets || isOutdated || snap.swNeedRefresh;
  const offerKey = snap.staleAssets
    ? `stale:${snap.targetBuild ?? '1'}`
    : hasOffer
      ? `update:${snap.targetBuild ?? 'sw'}`
      : null;

  const offerRef = useRef(hasOffer);
  offerRef.current = hasOffer;

  // Register Service Worker globally once in production builds
  useEffect(() => {
    webBuildMonitor.syncRunningBuild();

    if (
      typeof window === 'undefined' ||
      typeof navigator === 'undefined' ||
      !('serviceWorker' in navigator) ||
      isDesktopApp() ||
      !import.meta.env.PROD
    ) {
      return;
    }

    let cancelled = false;
    void loadRegisterSW()
      .then(({ registerSW }) => {
        if (cancelled) return;
        updateSwRef.current = registerSW({
          immediate: true,
          // Prevent vite-plugin-pwa's internal 'controlling' listener from firing duplicate or
          // unsolicited window.location.reload() calls across tabs; reloadPageWithSwHandling owns reload.
          onNeedReload() {},
          onNeedRefresh() {
            void (async () => {
              await webBuildMonitor.probe({ force: true });
              if (cancelled) return;
              const current = webBuildMonitor.getSnapshot();
              if (
                current.runningBuild !== null &&
                current.targetBuild !== null &&
                current.runningBuild === current.targetBuild &&
                !current.staleAssets
              ) {
                // Page DOM & JS are already running the latest server build (e.g. user clicked refresh
                // before the new SW finished precaching). Silently promote the waiting SW without
                // prompting or reloading a second time.
                const reg =
                  swRegRef.current ??
                  (await navigator.serviceWorker.getRegistration().catch(() => undefined));
                if (reg?.waiting) {
                  reg.waiting.postMessage({ type: 'SKIP_WAITING' });
                } else {
                  void updateSwRef.current?.(false);
                }
                webBuildMonitor.markSwNeedRefresh(false);
                return;
              }
              webBuildMonitor.markSwNeedRefresh(true);
            })();
          },
          onOfflineReady() {
            if (!offerRef.current) {
              toast.success(t('common:pwa.offlineReady'));
            }
          },
          onRegisteredSW(_swUrl, registration) {
            if (!registration) return;
            swRegRef.current = registration;
            void registration.update().catch(() => {});
          },
        });
      })
      .catch(() => {
        // Ignore SW registration failures in private or restricted environments
      });

    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Poll /version.json and trigger SW update checks on load, visibility, focus, and online events
  useEffect(() => {
    if (typeof window === 'undefined' || typeof document === 'undefined') return;

    const checkNow = (force: boolean) => {
      void swRegRef.current?.update().catch(() => {});
      void webBuildMonitor.probe({ force });
    };

    const initialTimer = window.setTimeout(() => checkNow(true), 0);

    let intervalId: number | null = null;
    const startInterval = () => {
      if (intervalId !== null) return;
      intervalId = window.setInterval(() => checkNow(true), VERSION_POLL_INTERVAL_MS);
    };
    const stopInterval = () => {
      if (intervalId === null) return;
      window.clearInterval(intervalId);
      intervalId = null;
    };

    if (document.visibilityState === 'visible') {
      startInterval();
    }

    let lastWakeAt = -Infinity;
    const onWake = () => {
      if (document.visibilityState !== 'visible') return;
      const now = performance.now();
      if (now - lastWakeAt < VISIBILITY_THROTTLE_MS) return;
      lastWakeAt = now;
      checkNow(true);
    };

    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        startInterval();
        onWake();
      } else {
        stopInterval();
      }
    };

    document.addEventListener('visibilitychange', onVisibilityChange);
    window.addEventListener('focus', onWake);
    window.addEventListener('online', onWake);

    return () => {
      window.clearTimeout(initialTimer);
      stopInterval();
      document.removeEventListener('visibilitychange', onVisibilityChange);
      window.removeEventListener('focus', onWake);
      window.removeEventListener('online', onWake);
    };
  }, []);

  // Sync newly discovered builds immediately across open tabs
  useEffect(() => {
    if (typeof BroadcastChannel === 'undefined') return;
    let channel: BroadcastChannel | null = null;
    try {
      channel = new BroadcastChannel(BROADCAST_CHANNEL_NAME);
    } catch {
      return;
    }
    const onMessage = (event: MessageEvent) => {
      if (event.origin && event.origin !== window.location.origin) return;
      const data = event.data as { type?: unknown; build?: unknown; since?: unknown } | null;
      if (data?.type === 'target' && typeof data.build === 'string') {
        const since = typeof data.since === 'number' ? data.since : null;
        webBuildMonitor.observeTarget(data.build, since, false);
      }
    };
    channel.addEventListener('message', onMessage);
    return () => {
      channel?.removeEventListener('message', onMessage);
      channel?.close();
    };
  }, []);

  // Probe on client-side navigation transitions
  useEffect(() => {
    void webBuildMonitor.probe({ force: false });
  }, [location.pathname, location.search]);

  // Proactively pull updated SW whenever API/version probe spots a new server build
  useEffect(() => {
    if (isOutdated) {
      void swRegRef.current?.update().catch(() => {});
    }
  }, [isOutdated, snap.targetBuild]);

  const executeReload = useCallback(() => {
    if (reloading) return;
    setReloading(true);
    void reloadPageWithSwHandling({
      reloadFn: onReload,
      updateSw: updateSwRef.current,
      registration: swRegRef.current,
    });
  }, [onReload, reloading]);

  const handleUpdatePress = useCallback(() => {
    if (reloading) return;
    if (hasUnsavedWork()) {
      setConfirmOpen(true);
      return;
    }
    executeReload();
  }, [executeReload, reloading]);

  const isVisible = offerKey !== null && dismissedKey !== offerKey;
  if (!isVisible && !confirmOpen) {
    return null;
  }

  const title = snap.staleAssets
    ? t('common:pwa.staleAssets.title')
    : t('common:pwa.updateAvailable.title');
  const body = snap.staleAssets
    ? t('common:pwa.staleAssets.body')
    : t('common:pwa.updateAvailable.body');
  const actionLabel = snap.staleAssets
    ? t('common:pwa.staleAssets.action')
    : t('common:pwa.updateAvailable.action');
  const dismissLabel = snap.staleAssets
    ? t('common:pwa.staleAssets.dismiss')
    : t('common:pwa.updateAvailable.dismiss');

  return (
    <>
      {isVisible && (
        <div
          data-testid="pwa-update-prompt"
          data-toast-avoid=""
          data-online={isOnline ? 'true' : 'false'}
          role="region"
          aria-label={title}
          aria-live="polite"
          style={{ marginBottom: 'env(safe-area-inset-bottom, 0px)' }}
          className={cn(
            'no-print fixed right-[calc(1rem+env(safe-area-inset-right))] z-50 w-[min(24rem,calc(100vw-2rem))] transition-[bottom] duration-200',
            isOnline ? 'bottom-4' : 'bottom-16',
          )}
        >
          <Alert status="accent" className="border border-border/60 shadow-lg">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>{title}</Alert.Title>
              <Alert.Description>{body}</Alert.Description>
              <div className="mt-3 flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={reloading}
                  onPress={() => setDismissedKey(offerKey)}
                >
                  {dismissLabel}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  isDisabled={reloading}
                  onPress={handleUpdatePress}
                >
                  {reloading ? t('common:pwa.staleAssets.reloading') : actionLabel}
                </Button>
              </div>
            </Alert.Content>
          </Alert>
        </div>
      )}

      <AlertDialog.Backdrop isOpen={confirmOpen} variant="opaque" onOpenChange={setConfirmOpen}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>{t('common:pwa.unsavedConfirm.title')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs leading-relaxed text-muted">
              {t('common:pwa.unsavedConfirm.body')}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="primary"
                isDisabled={reloading}
                onPress={() => {
                  setConfirmOpen(false);
                  executeReload();
                }}
              >
                {actionLabel}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}
