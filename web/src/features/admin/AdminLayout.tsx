import { Suspense, useState } from 'react';
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router';
import { useTranslation } from 'react-i18next';
import {
  ChartAreaStacked,
  ChevronLeft,
  CreditCard,
  Envelope,
  Gift,
  LayoutSideContentLeft,
  Persons,
  Server,
  ShieldCheck,
  ShieldKeyhole,
  Sparkles,
} from '@gravity-ui/icons';
import { Button, Chip, Drawer, Spinner } from '@heroui/react';
import { useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { MOTION_SPRING, REDUCED_TRANSITION } from '@/components/ui/MotionPrimitives';
import { ThemeSkinPicker, ThemeSwitcher } from '@/lib/theme';
import { cn } from '@/lib/utils';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';

interface AdminLayoutProps {
  deploymentMode: 'self_hosted' | 'cloud';
  billingEnabled: boolean;
}

interface AdminNavItem {
  to: string;
  end?: boolean;
  labelKey: string;
  icon: typeof ChartAreaStacked;
  billingOnly?: boolean;
}

const ADMIN_NAV_ITEMS: AdminNavItem[] = [
  { to: '/admin', end: true, labelKey: 'admin:nav.overview', icon: ChartAreaStacked },
  { to: '/admin/users', labelKey: 'admin:nav.users', icon: Persons },
  { to: '/admin/orders', labelKey: 'admin:nav.orders', icon: CreditCard, billingOnly: true },
  { to: '/admin/plans', labelKey: 'admin:nav.plans', icon: Gift, billingOnly: true },
  { to: '/admin/ai', labelKey: 'admin:nav.ai', icon: Sparkles },
  { to: '/admin/privacy', labelKey: 'admin:nav.privacy', icon: ShieldCheck },
  { to: '/admin/mailserver', labelKey: 'admin:nav.mailserver', icon: Envelope },
  { to: '/admin/infra', labelKey: 'admin:nav.infra', icon: Server },
  { to: '/admin/security', labelKey: 'admin:nav.security', icon: ShieldKeyhole },
];

export function AdminLayout({ deploymentMode, billingEnabled }: AdminLayoutProps) {
  const { t } = useTranslation(['admin', 'common']);
  const navigate = useNavigate();
  const location = useLocation();
  const reduced = useReducedMotion();
  const [mobileOpen, setMobileOpen] = useState(false);

  const visibleItems = ADMIN_NAV_ITEMS.filter((item) => !item.billingOnly || billingEnabled);

  function renderNavList(_layoutScope: 'desktop' | 'mobile', onSelect?: () => void) {
    return (
      <div className="flex h-full flex-col">
        <div className="space-y-2 border-b border-border/45 px-4 py-3.5">
          <div className="flex items-center gap-2">
            <ShieldKeyhole className="size-5 text-accent" />
            <span className="text-sm font-semibold text-foreground">{t('admin:brand')}</span>
          </div>
          <Chip
            size="sm"
            variant="soft"
            color={deploymentMode === 'cloud' ? 'accent' : 'default'}
          >
            {deploymentMode === 'cloud' ? t('admin:modeCloud') : t('admin:modeSelfHosted')}
          </Chip>
        </div>

        <nav className="flex-1 space-y-1 overflow-y-auto p-3">
          {visibleItems.map((item) => {
            const Icon = item.icon;
            return (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.end}
                onClick={onSelect}
                className={({ isActive }) =>
                  cn(
                    'relative flex items-center gap-2.5 rounded-xl px-3 py-2 text-xs transition-colors',
                    isActive
                      ? 'bryfo-nav-active-pill font-semibold text-foreground'
                      : 'text-muted hover:bg-default/60 hover:text-foreground',
                  )
                }
              >
                {({ isActive }) => (
                  <>
                    <Icon className={cn('size-4 shrink-0', isActive && 'text-accent')} />
                    <span className="truncate">{t(item.labelKey)}</span>
                  </>
                )}
              </NavLink>
            );
          })}
        </nav>

        <div className="space-y-2.5 border-t border-border/45 p-3">
          {_layoutScope === 'mobile' && (
            <div className="flex items-center justify-between gap-2 px-1">
              <span className="text-xs text-muted">{t('common:theme.skinAria')}</span>
              <ThemeSkinPicker compact idPrefix="admin-mobile-skin" />
            </div>
          )}
          <Button
            fullWidth
            size="sm"
            variant="secondary"
            onPress={() => {
              onSelect?.();
              navigate('/mail');
            }}
          >
            <ChevronLeft className="size-4" />
            {t('admin:backToMail')}
          </Button>
        </div>
      </div>
    );
  }

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <a
        href="#admin-main-content"
        className="no-print sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-[100020] focus:rounded-xl focus:border focus:border-border focus:bg-surface focus:px-3 focus:py-2 focus:text-xs focus:font-semibold focus:text-foreground focus:shadow-surface"
      >
        {t('admin:skipToMain')}
      </a>

      {/* Desktop Sidebar */}
      <aside className="no-print hidden w-60 shrink-0 border-r border-border/50 bg-surface-secondary/50 lg:block">
        <div className="sticky top-0 h-screen">{renderNavList('desktop')}</div>
      </aside>

      {/* Mobile Drawer */}
      <Drawer.Backdrop isOpen={mobileOpen} variant="opaque" onOpenChange={setMobileOpen}>
        <Drawer.Content placement="left">
          <Drawer.Dialog
            aria-label={t('admin:brand')}
            className="w-[260px] max-w-[85vw] p-0 sm:w-[260px]"
            style={{ touchAction: 'pan-y' }}
          >
            {renderNavList('mobile', () => setMobileOpen(false))}
          </Drawer.Dialog>
        </Drawer.Content>
      </Drawer.Backdrop>

      {/* Main Content */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="no-print sticky top-0 z-20 flex items-center justify-between gap-2 border-b border-border/50 bg-background/95 px-3 py-2.5 backdrop-blur-sm sm:gap-3 sm:px-6">
          <div className="flex min-w-0 items-center gap-2">
            <Button
              isIconOnly
              size="sm"
              variant="ghost"
              aria-label={t('admin:brand')}
              className="shrink-0 lg:hidden"
              onPress={() => setMobileOpen(true)}
            >
              <LayoutSideContentLeft className="size-4" />
            </Button>
            <span className="truncate text-sm font-semibold lg:hidden">{t('admin:brand')}</span>
          </div>

          <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
            <LanguageSwitcher compact />
            <ThemeSwitcher compact idPrefix="admin-theme" />
            <div className="hidden md:flex">
              <ThemeSkinPicker compact idPrefix="admin-skin" />
            </div>
            <Button
              size="sm"
              variant="secondary"
              aria-label={t('admin:backToMail')}
              className="lg:hidden"
              onPress={() => navigate('/mail')}
            >
              <ChevronLeft className="size-4" />
              <span className="hidden sm:inline">{t('admin:backToMail')}</span>
            </Button>
          </div>
        </header>

        <main id="admin-main-content" tabIndex={-1} className="mx-auto w-full max-w-6xl flex-1 p-4 outline-none sm:p-6">
          <ErrorBoundary variant="inline" resetKey={location.pathname}>
            <Suspense
              fallback={
                <div className="flex items-center justify-center py-20">
                  <Spinner size="lg" />
                </div>
              }
            >
              <m.div
                key={location.pathname}
                initial={reduced ? { opacity: 0 } : { opacity: 0, y: 6 }}
                animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
                transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
              >
                <Outlet />
              </m.div>
            </Suspense>
          </ErrorBoundary>
        </main>
      </div>
    </div>
  );
}
