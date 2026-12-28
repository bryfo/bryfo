import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router';
import { useTranslation } from 'react-i18next';
import { ChevronLeft } from '@gravity-ui/icons';
import { Alert, Button, Spinner } from '@heroui/react';
import { ThemeSwitcher } from '@/lib/theme';
import { getActiveLocale, loadBillingTranslations } from '@/shared/i18n';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';
import { BillingModals } from './BillingModals';
import { OrdersLedgerSection } from './OrdersLedgerSection';
import { SubscriptionSection } from './SubscriptionSection';
import { useBillingController } from './useBillingController';

export function BillingPage() {
  const { t, i18n } = useTranslation(['billing', 'common']);
  const navigate = useNavigate();
  const [i18nReady, setI18nReady] = useState(() =>
    i18n.hasResourceBundle(getActiveLocale(), 'billing'),
  );
  const ctrl = useBillingController({ loadCatalog: true, loadHistory: true });
  const { summaryQuery, billingEnabled } = ctrl;

  useEffect(() => {
    let active = true;
    const lng = getActiveLocale();
    if (i18n.hasResourceBundle(lng, 'billing')) {
      setI18nReady(true);
      return;
    }
    setI18nReady(false);
    void loadBillingTranslations(lng).then(() => {
      if (active) setI18nReady(true);
    });
    return () => {
      active = false;
    };
  }, [i18n, i18n.resolvedLanguage]);

  if (!i18nReady) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <Spinner size="lg" />
      </div>
    );
  }

  return (
    <div className="min-h-screen bg-background text-foreground">
      <header className="sticky top-0 z-20 border-b border-border bg-background/95 backdrop-blur-sm">
        <div className="mx-auto flex max-w-6xl items-center justify-between gap-3 px-4 py-3 sm:px-6">
          <div className="flex min-w-0 items-center gap-3">
            <Button size="sm" variant="secondary" onPress={() => navigate('/mail')}>
              <ChevronLeft className="size-4" />
              {t('billing:backToMail')}
            </Button>
            <div className="min-w-0">
              <h1 className="truncate text-base font-semibold sm:text-lg">
                {t('billing:title')}
              </h1>
              <p className="hidden truncate text-xs text-muted sm:block">
                {t('billing:subtitle')}
              </p>
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <LanguageSwitcher compact />
            <ThemeSwitcher compact idPrefix="billing-theme" />
          </div>
        </div>
      </header>

      <main className="mx-auto flex max-w-6xl flex-col gap-6 px-4 py-6 sm:px-6">
        {summaryQuery.isLoading ? (
          <div className="flex items-center justify-center py-20">
            <Spinner size="lg" />
          </div>
        ) : summaryQuery.isError ? (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>
                {(summaryQuery.error as Error)?.message || t('common:errors.INTERNAL_ERROR')}
              </Alert.Description>
            </Alert.Content>
          </Alert>
        ) : (
          <>
            <SubscriptionSection ctrl={ctrl} />
            {billingEnabled && <OrdersLedgerSection ctrl={ctrl} />}
          </>
        )}
      </main>

      <BillingModals ctrl={ctrl} />
    </div>
  );
}

export default BillingPage;
