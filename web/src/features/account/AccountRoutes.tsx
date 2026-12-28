import { useEffect, useState } from 'react';
import { Navigate, NavLink, Route, Routes, useNavigate } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowLeft,
  ArrowRightFromSquare,
  CreditCard,
  Display,
  LayoutHeaderCellsLarge,
  Person,
  Receipt,
  ShieldCheck,
  ShieldKeyhole,
} from '@gravity-ui/icons';
import { Alert, Spinner } from '@heroui/react';
import { BillingModals } from '@/features/billing/BillingModals';
import { OrdersLedgerSection } from '@/features/billing/OrdersLedgerSection';
import { SubscriptionSection } from '@/features/billing/SubscriptionSection';
import { useBillingController } from '@/features/billing/useBillingController';
import { api, apiRequest, clearStepUpToken } from '@/lib/api/client';
import type { APIToken, User, UserSession } from '@/lib/api/types';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import { ThemeSkinPicker, ThemeSwitcher } from '@/lib/theme';
import { cn, initialsOf } from '@/lib/utils';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';
import { getActiveLocale, loadBillingTranslations, loadSettingsTranslations } from '@/shared/i18n';
import { AccountSectionHeader } from './components/QuotaMeter';
import { DataSovereigntySection } from './DataSovereigntySection';
import { DevicesAndClientsSection } from './DevicesAndClientsSection';
import { OverviewSection } from './OverviewSection';
import { ProfileSecuritySection } from './ProfileSecuritySection';

export function AccountRoutes() {
  const { t, i18n } = useTranslation(['settings', 'billing', 'common']);
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [i18nReady, setI18nReady] = useState(() => {
    const lng = getActiveLocale();
    return i18n.hasResourceBundle(lng, 'settings') && i18n.hasResourceBundle(lng, 'billing');
  });

  useEffect(() => {
    let active = true;
    const lng = getActiveLocale();
    if (i18n.hasResourceBundle(lng, 'settings') && i18n.hasResourceBundle(lng, 'billing')) {
      setI18nReady(true);
      return;
    }
    setI18nReady(false);
    void Promise.all([loadSettingsTranslations(lng), loadBillingTranslations(lng)]).then(() => {
      if (active) setI18nReady(true);
    });
    return () => {
      active = false;
    };
  }, [i18n, i18n.resolvedLanguage]);

  const meQuery = useQuery({
    queryKey: ['auth', 'me'],
    queryFn: api.me,
    staleTime: 30_000,
  });

  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: api.listAccounts,
    staleTime: 30_000,
  });

  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    staleTime: 60_000,
  });

  const isLocalMode =
    providersQuery.data?.deployment_mode === 'local' ||
    Boolean(getDesktopBridge()?.isLocalWorkspace);

  const sessionsQuery = useQuery({
    queryKey: ['security', 'sessions'],
    queryFn: () => apiRequest<{ sessions: UserSession[] }>('/security/sessions'),
    staleTime: 30_000,
    enabled: !isLocalMode,
  });

  const mcpTokensQuery = useQuery({
    queryKey: ['mcp', 'tokens'],
    queryFn: () => apiRequest<{ tokens: APIToken[] }>('/mcp/tokens'),
    staleTime: 30_000,
  });

  const ctrl = useBillingController({ loadCatalog: true, loadHistory: true });
  const { summaryQuery, billingEnabled } = ctrl;

  const user: User | null | undefined = meQuery.data?.user;

  function handleLogout() {
    void api
      .logout()
      .catch(() => {
        // Clear local session state even if network request fails
      })
      .finally(() => {
        clearStepUpToken();
        qc.setQueryData(['auth', 'me'], null);
        qc.removeQueries({
          predicate: (query) => !(query.queryKey[0] === 'auth' && query.queryKey[1] === 'me'),
        });
        navigate('/auth/login', { replace: true });
      });
  }

  if (!i18nReady || meQuery.isLoading || summaryQuery.isLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <Spinner size="lg" />
      </div>
    );
  }

  if (!user) {
    return <Navigate to="/auth/login" replace />;
  }

  const displayTitle = user.display_name?.trim() || user.email.split('@')[0] || user.email;
  const avatarInitial = initialsOf(user.display_name, user.email);
  const activeSessionCount = sessionsQuery.data?.sessions?.length ?? 1;
  const mcpTokenCount = mcpTokensQuery.data?.tokens?.length ?? 0;

  const navItems = [
    {
      to: '/account',
      end: true,
      label: t('settings:accountCenter.nav.overview'),
      icon: LayoutHeaderCellsLarge,
    },
    ...(!isLocalMode
      ? [
          {
            to: '/account/profile',
            end: false,
            label: t('settings:accountCenter.nav.profile'),
            icon: Person,
          },
        ]
      : []),
    {
      to: '/account/devices',
      end: false,
      label: isLocalMode
        ? t('settings:accountCenter.nav.localMcp', { defaultValue: 'Local MCP' })
        : t('settings:accountCenter.nav.devices'),
      icon: Display,
      badge: isLocalMode
        ? mcpTokenCount > 0
          ? mcpTokenCount
          : undefined
        : activeSessionCount > 0
          ? activeSessionCount
          : undefined,
    },
    ...(billingEnabled && !isLocalMode
      ? [
          {
            to: '/account/subscription',
            end: false,
            label: t('settings:accountCenter.nav.subscription'),
            icon: CreditCard,
          },
          {
            to: '/account/orders',
            end: false,
            label: t('settings:accountCenter.nav.orders'),
            icon: Receipt,
          },
        ]
      : []),
    {
      to: '/account/data',
      end: false,
      label: t('settings:accountCenter.nav.data'),
      icon: ShieldCheck,
    },
  ];

  return (
    <div className="min-h-screen bg-background text-foreground">
      {/* Subtle top utility bar */}
      <header className="sticky top-0 z-20 border-b border-border/50 bg-background/90 backdrop-blur-md">
        <div className="mx-auto flex h-13 max-w-[1060px] items-center justify-between gap-3 px-4 sm:px-6">
          <button
            type="button"
            onClick={() => navigate('/mail')}
            className="inline-flex cursor-pointer items-center gap-2 rounded-xl px-2.5 py-1.5 text-xs font-medium text-muted transition-colors hover:bg-default/55 hover:text-foreground"
          >
            <ArrowLeft className="size-3.5" />
            <span>{t('settings:accountCenter.nav.backToMail')}</span>
          </button>

          <div className="flex items-center gap-2">
            <LanguageSwitcher compact />
            <ThemeSwitcher compact idPrefix="account-center-theme" />
            <div className="hidden sm:flex">
              <ThemeSkinPicker compact idPrefix="account-center-skin" />
            </div>
          </div>
        </div>
      </header>

      {/* Kettu-inspired 236px Sticky Rail + Focused Single-Column Main Stage */}
      <div className="mx-auto grid max-w-[1060px] grid-cols-1 gap-6 px-4 pt-6 pb-20 sm:px-6 lg:grid-cols-[236px_minmax(0,1fr)] lg:gap-10 lg:pt-8">
        <aside className="space-y-3.5 lg:sticky lg:top-20 lg:self-start">
          {/* Identity Header (clean borderless header matching workspace Sidebar) */}
          <div className="flex items-center gap-3 px-2 py-1">
            <div
              aria-hidden
              className="flex size-9 shrink-0 items-center justify-center rounded-full bg-accent text-xs font-semibold text-accent-foreground"
            >
              {avatarInitial}
            </div>
            <div className="min-w-0 flex-1">
              <div className="truncate text-sm font-semibold text-foreground">{displayTitle}</div>
              <div className="truncate text-xs text-muted">{user.email}</div>
            </div>
          </div>

          {/* Primary Navigation (vertical on desktop, horizontal pill bar on mobile) */}
          <nav
            aria-label={t('settings:accountCenter.nav.ariaLabel')}
            className="bryfo-no-scrollbar flex gap-1 overflow-x-auto pb-0.5 lg:grid lg:gap-0.5 lg:overflow-visible"
          >
            {navItems.map(({ to, end, label, icon: Icon, badge }) => (
              <NavLink
                key={to}
                to={to}
                end={end}
                className={({ isActive }) =>
                  cn(
                    'flex h-9 shrink-0 items-center gap-2.5 rounded-xl px-2.5 text-xs transition-colors',
                    isActive
                      ? 'bryfo-nav-active-pill font-semibold text-foreground'
                      : 'font-normal text-muted hover:bg-default/50 hover:text-foreground',
                  )
                }
              >
                {({ isActive }) => (
                  <>
                    <Icon className={cn('size-4 shrink-0', isActive && 'text-accent')} />
                    <span className="truncate">{label}</span>
                    {typeof badge === 'number' && (
                      <span className="ml-auto rounded-md bg-default/70 px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-muted">
                        {badge}
                      </span>
                    )}
                  </>
                )}
              </NavLink>
            ))}
          </nav>

          {/* Quiet Secondary Footer Links (.k-ub__nav--quiet style) */}
          <nav className="hidden gap-0.5 border-t border-border/45 pt-3 lg:grid">
            <button
              type="button"
              onClick={() => navigate('/privacy')}
              className="flex h-8.5 w-full cursor-pointer items-center gap-2.5 rounded-xl px-2.5 text-left text-xs text-muted transition-colors hover:bg-default/50 hover:text-foreground"
            >
              <ShieldCheck className="size-3.5 shrink-0 text-muted" />
              <span className="truncate">{t('common:nav.privacyGuide')}</span>
            </button>

            {user.role === 'admin' && !isLocalMode && (
              <button
                type="button"
                onClick={() => navigate('/admin')}
                className="flex h-8.5 w-full cursor-pointer items-center gap-2.5 rounded-xl px-2.5 text-left text-xs font-medium text-accent transition-colors hover:bg-accent/10"
              >
                <ShieldKeyhole className="size-3.5 shrink-0" />
                <span className="truncate">{t('common:nav.admin')}</span>
              </button>
            )}

            {!isLocalMode && (
              <button
                type="button"
                onClick={handleLogout}
                className="flex h-8.5 w-full cursor-pointer items-center gap-2.5 rounded-xl px-2.5 text-left text-xs text-muted transition-colors hover:bg-danger/10 hover:text-danger"
              >
                <ArrowRightFromSquare className="size-3.5 shrink-0" />
                <span className="truncate">{t('common:nav.logout')}</span>
              </button>
            )}
          </nav>
        </aside>

        {/* Focused Single-Column Main Area */}
        <main id="main-content" className="min-w-0">
          {summaryQuery.isError && (
            <div className="mb-4">
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>
                    {(summaryQuery.error as Error)?.message || t('common:errors.INTERNAL_ERROR')}
                  </Alert.Description>
                </Alert.Content>
              </Alert>
            </div>
          )}

          <Routes>
            <Route
              index
              element={
                <OverviewSection
                  user={user}
                  ctrl={ctrl}
                  activeSessionCount={activeSessionCount}
                  mcpTokenCount={mcpTokenCount}
                  accountsCount={accountsQuery.data?.accounts?.length ?? 0}
                  isLocalMode={isLocalMode}
                />
              }
            />
            <Route
              path="profile"
              element={
                isLocalMode ? (
                  <Navigate to="/account" replace />
                ) : (
                  <ProfileSecuritySection user={user} />
                )
              }
            />
            <Route
              path="devices"
              element={
                <DevicesAndClientsSection
                  user={user}
                  accounts={accountsQuery.data?.accounts ?? []}
                  isLocalMode={isLocalMode}
                />
              }
            />
            <Route
              path="subscription"
              element={
                billingEnabled && !isLocalMode ? (
                  <div className="space-y-6">
                    <AccountSectionHeader
                      title={t('settings:accountCenter.subscription.title')}
                      lede={t('settings:accountCenter.subscription.lede')}
                    />
                    <SubscriptionSection ctrl={ctrl} />
                  </div>
                ) : (
                  <Navigate to="/account" replace />
                )
              }
            />
            <Route
              path="orders"
              element={
                billingEnabled && !isLocalMode ? (
                  <div className="space-y-6">
                    <AccountSectionHeader
                      title={t('settings:accountCenter.orders.title')}
                      lede={t('settings:accountCenter.orders.lede')}
                    />
                    <OrdersLedgerSection ctrl={ctrl} />
                  </div>
                ) : (
                  <Navigate to="/account" replace />
                )
              }
            />
            <Route
              path="data"
              element={<DataSovereigntySection user={user} isLocalMode={isLocalMode} />}
            />
            <Route path="*" element={<Navigate to="/account" replace />} />
          </Routes>
        </main>
      </div>

      <BillingModals ctrl={ctrl} />
    </div>
  );
}

export default AccountRoutes;
