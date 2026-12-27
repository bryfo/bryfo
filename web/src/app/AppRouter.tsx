import { lazy, Suspense, useEffect, useState } from 'react';
import { Navigate, Route, Routes, useLocation, useNavigate } from 'react-router';
import { I18nProvider } from 'react-aria-components';
import { useQuery } from '@tanstack/react-query';
import { Spinner } from '@heroui/react';
import { api } from '@/lib/api/client';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { PwaUpdatePrompt } from '@/components/PwaUpdatePrompt';
import { getActiveLocale, i18n, normalizeLocale, type SupportedLocale } from '@/shared/i18n';
import { App } from './App';

// Lazy-load auth, legal, billing, and admin bundles so the authenticated inbox initial load stays minimal
const AuthRoutes = lazy(() => import('@/features/auth/AuthRoutes'));
const PrivacyPage = lazy(() => import('@/features/legal/PrivacyPage'));
const TermsPage = lazy(() => import('@/features/legal/TermsPage'));
const AccountRoutes = lazy(() => import('@/features/account/AccountRoutes'));
const AdminRoutes = lazy(() => import('@/features/admin/AdminRoutes'));

function RouteLoadingFallback() {
  return (
    <div role="status" aria-live="polite" className="flex min-h-screen items-center justify-center bg-background">
      <Spinner size="lg" />
    </div>
  );
}

function RequireAuthenticated({
  requireAdmin = false,
  children,
}: {
  requireAdmin?: boolean;
  children: React.ReactNode;
}) {
  const meQuery = useQuery({
    queryKey: ['auth', 'me'],
    queryFn: api.me,
    retry: false,
    staleTime: 30_000,
  });

  if (meQuery.isLoading) {
    return <RouteLoadingFallback />;
  }
  const user = meQuery.data?.user;
  if (!user) {
    return <Navigate to="/auth/login" replace />;
  }
  if (requireAdmin && user.role !== 'admin') {
    return <Navigate to="/mail" replace />;
  }
  return <>{children}</>;
}

function LegacyBillingRedirect() {
  const location = useLocation();
  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    retry: false,
    staleTime: 60_000,
  });

  if (providersQuery.isLoading) {
    return <RouteLoadingFallback />;
  }
  if (providersQuery.data?.billing_enabled === false) {
    return <Navigate to="/account" replace />;
  }
  return <Navigate to={`/account/subscription${location.search}`} replace />;
}

function RequireAdminNonLocal({ children }: { children: React.ReactNode }) {
  const isLocalWorkspace = Boolean(getDesktopBridge()?.isLocalWorkspace);
  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    retry: false,
    staleTime: 60_000,
    enabled: !isLocalWorkspace,
  });

  if (isLocalWorkspace || providersQuery.data?.deployment_mode === 'local') {
    return <Navigate to="/mail" replace />;
  }
  if (providersQuery.isLoading) {
    return <RouteLoadingFallback />;
  }
  return <RequireAuthenticated requireAdmin>{children}</RequireAuthenticated>;
}

export function AppRouter() {
  const [locale, setLocale] = useState<SupportedLocale>(() => getActiveLocale());
  const navigate = useNavigate();
  const location = useLocation();

  useEffect(() => {
    const onLanguageChanged = (lng: string) => {
      setLocale(normalizeLocale(lng));
    };
    i18n.on('languageChanged', onLanguageChanged);
    return () => {
      i18n.off('languageChanged', onLanguageChanged);
    };
  }, []);

  // Soft-navigate to /mail when a Web Push notification is clicked while user is on /admin or /billing
  useEffect(() => {
    if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return;
    const onSwMessage = (ev: MessageEvent) => {
      const data = ev.data as { type?: string; url?: string; threadId?: string } | null;
      if (!data || data.type !== 'OPEN_THREAD') return;
      const p = location.pathname;
      const inMailWorkspace = p === '/' || p === '/mail' || p.startsWith('/mail/') || p.startsWith('/threads/');
      if (inMailWorkspace) return;

      if (data.threadId) {
        navigate(`/mail?thread=${encodeURIComponent(data.threadId)}`);
        return;
      }
      if (data.url) {
        try {
          const parsed = new URL(data.url, window.location.origin);
          if (
            parsed.origin !== window.location.origin ||
            (parsed.protocol !== 'https:' && parsed.protocol !== 'http:')
          ) {
            navigate('/mail');
            return;
          }
          if (parsed.searchParams.get('mcp_approval') === '1' || parsed.searchParams.get('mcp') === '1') {
            navigate('/mail?mcp_approval=1');
            return;
          }
          const tid = parsed.searchParams.get('thread') || parsed.searchParams.get('thread_id');
          if (tid) {
            navigate(`/mail?thread=${encodeURIComponent(tid)}`);
            return;
          }
          navigate(`${parsed.pathname}${parsed.search}`);
        } catch {
          navigate('/mail');
        }
      }
    };
    navigator.serviceWorker.addEventListener('message', onSwMessage);
    return () => navigator.serviceWorker.removeEventListener('message', onSwMessage);
  }, [location.pathname, navigate]);

  return (
    <I18nProvider locale={locale}>
      <PwaUpdatePrompt />
      <ErrorBoundary>
        <Suspense fallback={<RouteLoadingFallback />}>
          <Routes>
            <Route path="/" element={<App />} />
            <Route path="/login" element={<AuthRoutes />} />
            <Route path="/register" element={<AuthRoutes />} />
            <Route path="/auth/*" element={<AuthRoutes />} />
            <Route path="/privacy" element={<PrivacyPage />} />
            <Route path="/privacy/*" element={<Navigate to="/privacy" replace />} />
            <Route path="/terms" element={<TermsPage />} />
            <Route path="/terms/*" element={<Navigate to="/terms" replace />} />
            <Route
              path="/account/*"
              element={
                <RequireAuthenticated>
                  <AccountRoutes />
                </RequireAuthenticated>
              }
            />
            <Route
              path="/billing/*"
              element={
                <RequireAuthenticated>
                  <LegacyBillingRedirect />
                </RequireAuthenticated>
              }
            />
            <Route
              path="/admin/*"
              element={
                <RequireAdminNonLocal>
                  <AdminRoutes />
                </RequireAdminNonLocal>
              }
            />
            <Route path="/mail/*" element={<App />} />
            <Route path="/threads/:threadId" element={<App />} />
            <Route path="*" element={<Navigate to="/mail" replace />} />
          </Routes>
        </Suspense>
      </ErrorBoundary>
    </I18nProvider>
  );
}
