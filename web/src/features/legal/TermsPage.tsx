import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeft, Check, ShieldCheck } from '@gravity-ui/icons';
import { Button, Chip, Spinner } from '@heroui/react';
import { api } from '@/lib/api/client';
import { ThemeSkinPicker, ThemeSwitcher } from '@/lib/theme';
import { loadTermsTranslations } from '@/shared/i18n';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';
import { BryfoLogo } from '@/shared/ui/BryfoLogo';

interface TermsSection {
  id: string;
  title: string;
  items: string[];
}

export function TermsPage() {
  const navigate = useNavigate();
  const { t, i18n } = useTranslation(['terms', 'common']);
  const [i18nReady, setI18nReady] = useState(
    () => i18n.hasResourceBundle('en', 'terms') && i18n.hasResourceBundle('zh-CN', 'terms'),
  );

  useEffect(() => {
    let active = true;
    void loadTermsTranslations().then(() => {
      if (active) setI18nReady(true);
    });
    return () => {
      active = false;
    };
  }, []);

  const meQuery = useQuery({
    queryKey: ['auth', 'me'],
    queryFn: api.me,
    retry: false,
    staleTime: 30_000,
  });
  const isSignedIn = Boolean(meQuery.data?.user);

  const handleBack = () => {
    if (typeof window !== 'undefined' && window.history.length > 1) {
      navigate(-1);
      return;
    }
    navigate(isSignedIn ? '/mail' : '/auth/login');
  };

  const appName = t('common:appName', { defaultValue: 'Bryfo' });

  useEffect(() => {
    if (i18nReady && typeof document !== 'undefined') {
      document.title = t('terms:meta.title');
    }
  }, [i18nReady, i18n.resolvedLanguage, t]);

  const sections = useMemo<TermsSection[]>(() => {
    if (!i18nReady) return [];
    const raw = t('terms:sections', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as TermsSection[]) : [];
  }, [i18nReady, appName, t]);

  if (!i18nReady) {
    return (
      <div
        role="status"
        aria-live="polite"
        className="flex min-h-screen items-center justify-center bg-background"
      >
        <Spinner size="lg" />
      </div>
    );
  }

  return (
    <div className="min-h-screen w-full bg-background text-foreground selection:bg-accent/20">
      <header className="sticky top-0 z-40 border-b border-border/50 bg-surface/90 backdrop-blur-md">
        <div className="mx-auto flex h-14 max-w-4xl items-center justify-between gap-3 px-4 sm:px-6">
          <div className="flex items-center gap-3">
            <Button size="sm" variant="ghost" onPress={handleBack}>
              <ArrowLeft className="size-3.5" />
              <span>{t('terms:nav.backToMail')}</span>
            </Button>
            <div className="hidden items-center gap-2 sm:flex">
              <BryfoLogo className="size-6" />
              <span className="text-sm font-semibold text-foreground">{appName}</span>
            </div>
          </div>

          <div className="flex items-center gap-1.5 sm:gap-2">
            <Button
              size="sm"
              variant="ghost"
              className="hidden sm:inline-flex"
              onPress={() => navigate('/privacy')}
            >
              {t('terms:nav.privacyLink')}
            </Button>
            <LanguageSwitcher compact />
            <ThemeSwitcher compact idPrefix="inapp-terms-theme" />
            <div className="hidden sm:flex">
              <ThemeSkinPicker compact idPrefix="inapp-terms-skin" />
            </div>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 sm:py-14">
        <section className="max-w-2xl space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Chip size="sm" variant="soft" color="accent">
              <ShieldCheck className="size-3.5" />
              {t('terms:hero.eyebrow')}
            </Chip>
            <Chip size="sm" variant="soft">
              {t('terms:hero.version')}
            </Chip>
            <button
              type="button"
              onClick={() => navigate('/privacy')}
              className="text-xs font-medium text-accent underline-offset-2 hover:underline sm:hidden"
            >
              {t('terms:nav.privacyLink')}
            </button>
          </div>
          <h1 className="text-2xl leading-tight font-semibold tracking-tight text-foreground sm:text-4xl">
            {t('terms:hero.title', { appName })}
          </h1>
          <p className="text-sm leading-relaxed text-muted sm:text-base sm:leading-7">
            {t('terms:hero.subtitle', { appName })}
          </p>
        </section>

        <div className="mt-8 divide-y divide-border/45 border-t border-border/45">
          {sections.map((sec) => (
            <section key={sec.id} className="py-6">
              <h2 className="text-base font-semibold tracking-tight text-foreground sm:text-lg">
                {sec.title}
              </h2>
              <ul className="mt-3 space-y-2.5 text-xs leading-6 text-foreground/90 sm:text-sm">
                {sec.items.map((item, idx) => (
                  <li key={`${sec.id}-${idx}`} className="flex items-start gap-2.5">
                    <Check className="mt-1 size-3.5 shrink-0 text-accent" />
                    <span>{item}</span>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      </main>
    </div>
  );
}

export default TermsPage;
