import { lazy, Suspense, useEffect, useState } from 'react';
import { Navigate, Route, Routes } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Spinner } from '@heroui/react';
import { api } from '@/lib/api/client';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import { commercialApi } from '@/shared/api/commercial';
import { getActiveLocale, loadAdminTranslations, loadBillingTranslations, loadSettingsTranslations } from '@/shared/i18n';
import { AdminLayout } from './AdminLayout';
import { StepUpProvider } from './StepUpContext';

const AdminOverviewPage = lazy(() =>
  import('./pages/AdminOverviewPage').then((m) => ({ default: m.AdminOverviewPage })),
);
const AdminUsersPage = lazy(() =>
  import('./pages/AdminUsersPage').then((m) => ({ default: m.AdminUsersPage })),
);
const AdminOrdersPage = lazy(() =>
  import('./pages/AdminOrdersPage').then((m) => ({ default: m.AdminOrdersPage })),
);
const AdminPlansPage = lazy(() =>
  import('./pages/AdminPlansPage').then((m) => ({ default: m.AdminPlansPage })),
);
const AdminAIPage = lazy(() =>
  import('./pages/AdminAIPage').then((m) => ({ default: m.AdminAIPage })),
);
const AdminPrivacyPage = lazy(() =>
  import('./pages/AdminPrivacyPage').then((m) => ({ default: m.AdminPrivacyPage })),
);
const AdminInfraPage = lazy(() =>
  import('./pages/AdminInfraPage').then((m) => ({ default: m.AdminInfraPage })),
);
const AdminMailServerPage = lazy(() =>
  import('./pages/AdminMailServerPage').then((m) => ({ default: m.AdminMailServerPage })),
);
const AdminSecurityPage = lazy(() =>
  import('./pages/AdminSecurityPage').then((m) => ({ default: m.AdminSecurityPage })),
);

function AdminPageFallback() {
  return (
    <div className="flex items-center justify-center py-20">
      <Spinner size="lg" />
    </div>
  );
}

export function AdminRoutes() {
  const { t } = useTranslation(['admin', 'common']);
  const [i18nReady, setI18nReady] = useState(false);

  const isLocalWorkspace = Boolean(getDesktopBridge()?.isLocalWorkspace);
  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    staleTime: 60_000,
    enabled: !isLocalWorkspace,
  });
  const isLocalMode = isLocalWorkspace || providersQuery.data?.deployment_mode === 'local';

  useEffect(() => {
    if (isLocalMode) return;
    let active = true;
    const lng = getActiveLocale();
    void Promise.all([
      loadAdminTranslations(),
      loadSettingsTranslations(lng),
      loadBillingTranslations(lng),
    ]).then(() => {
      if (active) setI18nReady(true);
    });
    return () => {
      active = false;
    };
  }, [isLocalMode]);

  const meQuery = useQuery({
    queryKey: ['auth', 'me'],
    queryFn: api.me,
    staleTime: 30_000,
    enabled: !isLocalMode,
  });

  const policyQuery = useQuery({
    queryKey: ['admin', 'site-policy'],
    queryFn: commercialApi.adminGetSitePolicy,
    staleTime: 60_000,
    enabled: !isLocalMode && !providersQuery.isLoading,
  });

  if (isLocalMode) {
    return <Navigate to="/mail" replace />;
  }

  if (!i18nReady || providersQuery.isLoading || meQuery.isLoading || policyQuery.isLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <Spinner size="lg" />
      </div>
    );
  }

  const currentUser = meQuery.data?.user;
  if (!currentUser || currentUser.role !== 'admin') {
    return <Navigate to="/mail" replace />;
  }

  if (policyQuery.isError) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background p-4">
        <div className="w-full max-w-md space-y-3">
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>{t('admin:policyErrorTitle')}</Alert.Title>
              <Alert.Description>
                {policyQuery.error instanceof Error
                  ? policyQuery.error.message
                  : t('common:errors.INTERNAL_ERROR')}
              </Alert.Description>
            </Alert.Content>
          </Alert>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onPress={() => window.location.assign('/mail')}>
              {t('admin:backToMail')}
            </Button>
            <Button variant="primary" onPress={() => void policyQuery.refetch()}>
              {t('common:refresh')}
            </Button>
          </div>
        </div>
      </div>
    );
  }

  const deploymentMode = policyQuery.data?.policy?.deployment_mode ?? 'self_hosted';
  const billingEnabled = Boolean(policyQuery.data?.policy?.billing_enabled);

  return (
    <StepUpProvider currentUser={currentUser}>
      <Suspense fallback={<AdminPageFallback />}>
        <Routes>
          <Route
            element={
              <AdminLayout deploymentMode={deploymentMode} billingEnabled={billingEnabled} />
            }
          >
            <Route index element={<AdminOverviewPage />} />
            <Route path="users" element={<AdminUsersPage billingEnabled={billingEnabled} currentUser={currentUser} />} />
            {billingEnabled && <Route path="orders" element={<AdminOrdersPage />} />}
            {billingEnabled && <Route path="plans" element={<AdminPlansPage />} />}
            <Route path="ai" element={<AdminAIPage billingEnabled={billingEnabled} />} />
            <Route path="privacy" element={<AdminPrivacyPage />} />
            <Route path="mailserver" element={<AdminMailServerPage billingEnabled={billingEnabled} />} />
            <Route path="infra" element={<AdminInfraPage />} />
            <Route path="security" element={<AdminSecurityPage currentUser={currentUser} />} />
            <Route path="*" element={<Navigate to="/admin" replace />} />
          </Route>
        </Routes>
      </Suspense>
    </StepUpProvider>
  );
}

export default AdminRoutes;
