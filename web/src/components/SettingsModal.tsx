import { lazy, Suspense, useEffect, useState } from 'react';
import { useNavigate } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowUpRightFromSquare,
  ArrowsRotateRight,
  CreditCard,
  FileCode,
  FileText,
  Funnel,
  Person,
  Persons,
  ShieldCheck,
  ShieldKeyhole,
  Sparkles,
  Tag,
} from '@gravity-ui/icons';
import { Alert, CloseButton, Modal, ScrollShadow, Spinner } from '@heroui/react';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { apiRequest } from '@/lib/api/client';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import type { Draft, Label, MailAccount, User } from '@/lib/api/types';
import { cn } from '@/lib/utils';
import { getActiveLocale, loadSettingsTranslations } from '@/shared/i18n';

const AccountsSettingsPanel = lazy(() =>
  import('./settings/AccountsSettingsPanel').then((mod) => ({
    default: mod.AccountsSettingsPanel,
  })),
);
const ContactsSettingsPanel = lazy(() =>
  import('./settings/LabelsTemplatesDraftsPanels').then((mod) => ({
    default: mod.ContactsSettingsPanel,
  })),
);
const DraftsSettingsPanel = lazy(() =>
  import('./settings/LabelsTemplatesDraftsPanels').then((mod) => ({
    default: mod.DraftsSettingsPanel,
  })),
);
const LabelsSettingsPanel = lazy(() =>
  import('./settings/LabelsTemplatesDraftsPanels').then((mod) => ({
    default: mod.LabelsSettingsPanel,
  })),
);
const TemplatesSettingsPanel = lazy(() =>
  import('./settings/LabelsTemplatesDraftsPanels').then((mod) => ({
    default: mod.TemplatesSettingsPanel,
  })),
);
const MailRulesPanel = lazy(() =>
  import('./settings/MailRulesPanel').then((mod) => ({ default: mod.MailRulesPanel })),
);
const MyAISettingsPanel = lazy(() =>
  import('./settings/MyAISettingsPanel').then((mod) => ({ default: mod.MyAISettingsPanel })),
);

export type SettingsTab =
  | 'accounts'
  | 'rules'
  | 'labels'
  | 'contacts'
  | 'templates'
  | 'drafts'
  | 'my_ai'
  | 'personal_privacy'
  | 'security'
  | 'mcp';

interface SettingsModalProps {
  isOpen: boolean;
  user: User;
  accounts: MailAccount[];
  labels: Label[];
  initialTab?: SettingsTab;
  onOpenChange: (open: boolean) => void;
  onAddAccount: () => void;
  onOpenDraft: (draft: Draft) => void;
  onOpenMCPApprovals?: () => void;
  onChanged: () => void;
}

interface NavItem {
  key: SettingsTab;
  labelKey: string;
  icon: typeof ArrowsRotateRight;
}

const NAV_ITEMS: NavItem[] = [
  { key: 'accounts', labelKey: 'settings:nav.accounts', icon: ArrowsRotateRight },
  { key: 'rules', labelKey: 'settings:nav.rules', icon: Funnel },
  { key: 'labels', labelKey: 'settings:nav.labels', icon: Tag },
  { key: 'contacts', labelKey: 'settings:nav.contacts', icon: Persons },
  { key: 'templates', labelKey: 'settings:nav.templates', icon: FileCode },
  { key: 'drafts', labelKey: 'settings:nav.drafts', icon: FileText },
  { key: 'my_ai', labelKey: 'settings:nav.myAI', icon: Sparkles },
];

const ACCOUNT_CENTER_REDIRECTS: Partial<Record<SettingsTab, string>> = {
  security: '/account/profile',
  personal_privacy: '/account/data',
  mcp: '/account/devices',
};

export function SettingsModal({
  isOpen,
  user,
  accounts,
  labels,
  initialTab = 'accounts',
  onOpenChange,
  onAddAccount,
  onOpenDraft,
  onOpenMCPApprovals: _onOpenMCPApprovals,
  onChanged,
}: SettingsModalProps) {
  const { t, i18n } = useTranslation(['settings', 'common']);
  const navigate = useNavigate();
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [errMsg, setErrMsg] = useState<string | null>(null);
  const [settingsI18nReady, setSettingsI18nReady] = useState(() =>
    i18n.hasResourceBundle(getActiveLocale(), 'settings'),
  );
  const isAdmin = user.role === 'admin';

  useEffect(() => {
    if (!isOpen) return;
    let active = true;
    const lng = getActiveLocale();
    if (i18n.hasResourceBundle(lng, 'settings')) {
      setSettingsI18nReady(true);
      return;
    }
    setSettingsI18nReady(false);
    void loadSettingsTranslations(lng).then(() => {
      if (active) setSettingsI18nReady(true);
    });
    return () => {
      active = false;
    };
  }, [isOpen, i18n, i18n.resolvedLanguage]);

  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: () =>
      apiRequest<{ billing_enabled?: boolean; deployment_mode?: string }>('/auth/providers'),
    staleTime: 60_000,
  });
  const showBillingLink = providersQuery.data?.billing_enabled !== false;
  const isLocalMode =
    providersQuery.data?.deployment_mode === 'local' || Boolean(getDesktopBridge()?.isLocalWorkspace);

  useEffect(() => {
    if (isOpen) {
      const redirectTo = ACCOUNT_CENTER_REDIRECTS[initialTab];
      if (redirectTo) {
        onOpenChange(false);
        navigate(redirectTo);
        return;
      }
      const requested = NAV_ITEMS.find((n) => n.key === initialTab);
      setTab(requested ? initialTab : 'accounts');
      setErrMsg(null);
    }
  }, [isOpen, initialTab, navigate, onOpenChange]);

  const currentNav = NAV_ITEMS.find((n) => n.key === tab);

  function renderNavButton({ key, labelKey, icon: Icon }: NavItem) {
    return (
      <button
        key={key}
        type="button"
        role="tab"
        aria-selected={tab === key}
        onClick={() => {
          setTab(key);
          setErrMsg(null);
        }}
        className={cn(
          'flex shrink-0 cursor-pointer items-center gap-2 rounded-xl px-2.5 py-2 text-left text-xs transition-colors sm:w-full',
          tab === key
            ? 'bryfo-nav-active-pill font-semibold text-foreground'
            : 'text-muted hover:bg-default/60 hover:text-foreground',
        )}
      >
        <Icon className={cn('size-4 shrink-0', tab === key && 'text-accent')} />
        <span className="truncate">{t(labelKey)}</span>
      </button>
    );
  }

  return (
    <Modal.Backdrop isOpen={isOpen} variant="opaque" onOpenChange={onOpenChange}>
      <Modal.Container size="lg">
        <Modal.Dialog
          aria-label={t('common:nav.settings')}
          className="flex h-[90dvh] max-h-[760px] w-full max-w-5xl flex-col overflow-hidden p-0 sm:h-[88vh] sm:flex-row"
        >
          {/* Sidebar / top navigation */}
          <div className="shrink-0 border-b border-border/50 bg-surface-secondary/55 p-2 sm:flex sm:w-56 sm:flex-col sm:overflow-y-auto sm:border-r sm:border-border/50 sm:border-b-0 sm:p-3">
            <div className="mb-2 hidden px-2.5 text-sm font-semibold text-foreground sm:mb-3 sm:block">
              {t('common:nav.settings')}
            </div>

            <div
              role="tablist"
              aria-label={t('common:nav.settings')}
              className="bryfo-no-scrollbar flex gap-1 overflow-x-auto pr-4 sm:flex-1 sm:flex-col sm:gap-1 sm:pr-0"
            >
              {NAV_ITEMS.map(renderNavButton)}
            </div>

            <div className="bryfo-no-scrollbar mt-2 flex gap-1 overflow-x-auto border-t border-border/45 pt-2 sm:mt-3 sm:flex-col sm:overflow-visible sm:pt-2.5">
              <button
                type="button"
                onClick={() => {
                  onOpenChange(false);
                  navigate(isLocalMode ? '/account/devices' : '/account');
                }}
                className="flex shrink-0 cursor-pointer items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 text-left text-xs text-muted transition-colors hover:bg-default/60 hover:text-foreground sm:w-full"
              >
                <span className="flex items-center gap-2 truncate">
                  <Person className="size-4 shrink-0 text-muted" />
                  <span className="truncate">
                    {isLocalMode
                      ? t('common:nav.localDataAndMcp', { defaultValue: 'Data & MCP' })
                      : t('common:nav.accountCenter')}
                  </span>
                </span>
                <ArrowUpRightFromSquare className="size-3.5 shrink-0 opacity-60" />
              </button>

              {showBillingLink && !isLocalMode && (
                <button
                  type="button"
                  onClick={() => {
                    onOpenChange(false);
                    navigate('/account/subscription');
                  }}
                  className="flex shrink-0 cursor-pointer items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 text-left text-xs text-muted transition-colors hover:bg-default/60 hover:text-foreground sm:w-full"
                >
                  <span className="flex items-center gap-2 truncate">
                    <CreditCard className="size-4 shrink-0 text-muted" />
                    <span className="truncate">{t('common:nav.billing')}</span>
                  </span>
                  <ArrowUpRightFromSquare className="size-3.5 shrink-0 opacity-60" />
                </button>
              )}

              <button
                type="button"
                onClick={() => {
                  onOpenChange(false);
                  navigate('/privacy');
                }}
                className="flex shrink-0 cursor-pointer items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 text-left text-xs text-muted transition-colors hover:bg-default/60 hover:text-foreground sm:w-full"
              >
                <span className="flex items-center gap-2 truncate">
                  <ShieldCheck className="size-4 shrink-0 text-muted" />
                  <span className="truncate">{t('common:nav.privacyGuide')}</span>
                </span>
                <ArrowUpRightFromSquare className="size-3.5 shrink-0 opacity-60" />
              </button>

              {isAdmin && !isLocalMode && (
                <button
                  type="button"
                  onClick={() => {
                    onOpenChange(false);
                    navigate('/admin');
                  }}
                  className="flex shrink-0 cursor-pointer items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 text-left text-xs font-medium text-accent transition-colors hover:bg-accent/10 sm:w-full"
                >
                  <span className="flex items-center gap-2 truncate">
                    <ShieldKeyhole className="size-4 shrink-0" />
                    <span className="truncate">{t('common:nav.admin')}</span>
                  </span>
                  <ArrowUpRightFromSquare className="size-3.5 shrink-0" />
                </button>
              )}
            </div>
            </div>

            {/* Main content area */}
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
              <div className="flex items-center justify-between border-b border-border/50 px-5 py-3">
                <h3 className="text-sm font-semibold text-foreground">
                  {currentNav ? t(currentNav.labelKey) : t('common:nav.settings')}
                </h3>
                <CloseButton onPress={() => onOpenChange(false)} />
              </div>

              <ScrollShadow hideScrollBar className="min-h-0 flex-1 overflow-y-auto p-4 sm:p-5">
                <div className="space-y-4">
                  {errMsg && (
                    <Alert status="danger">
                      <Alert.Indicator />
                      <Alert.Content>
                        <Alert.Description>{errMsg}</Alert.Description>
                      </Alert.Content>
                    </Alert>
                  )}

                  <ErrorBoundary variant="inline" resetKey={tab}>
                    {!settingsI18nReady ? (
                      <div className="flex justify-center py-10">
                        <Spinner size="sm" />
                      </div>
                    ) : (
                    <Suspense
                      fallback={
                        <div className="flex justify-center py-10">
                          <Spinner size="sm" />
                        </div>
                      }
                    >
                      {tab === 'accounts' && (
                        <AccountsSettingsPanel
                          user={user}
                          accounts={accounts}
                          onError={setErrMsg}
                          onAddAccount={onAddAccount}
                          onCloseModal={() => onOpenChange(false)}
                          onChanged={onChanged}
                        />
                      )}

                      {tab === 'rules' && (
                        <MailRulesPanel labels={labels} onError={setErrMsg} onChanged={onChanged} />
                      )}

                      {tab === 'labels' && (
                        <LabelsSettingsPanel
                          labels={labels}
                          onError={setErrMsg}
                          onChanged={onChanged}
                        />
                      )}

                      {tab === 'contacts' && <ContactsSettingsPanel onError={setErrMsg} />}

                      {tab === 'templates' && <TemplatesSettingsPanel onError={setErrMsg} />}

                      {tab === 'drafts' && (
                        <DraftsSettingsPanel
                          onOpenDraft={onOpenDraft}
                          onCloseModal={() => onOpenChange(false)}
                          onChanged={onChanged}
                        />
                      )}

                      {tab === 'my_ai' && (
                        <MyAISettingsPanel onCloseModal={() => onOpenChange(false)} />
                      )}
                    </Suspense>
                    )}
                  </ErrorBoundary>
                </div>
              </ScrollShadow>
            </div>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
  );
}
