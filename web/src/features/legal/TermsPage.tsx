import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeft, Check, ShieldCheck } from '@gravity-ui/icons';
import { Button, Card, Chip, Spinner } from '@heroui/react';
import { api } from '@/lib/api/client';
import { ThemeSwitcher } from '@/lib/theme';
import { loadTermsTranslations } from '@/shared/i18n';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';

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
    <div className="min-h-screen bg-background text-foreground">
      <header className="sticky top-0 z-20 border-b border-border bg-background/85 backdrop-blur-md">
        <div className="mx-auto flex max-w-4xl flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-6">
          <Button size="sm" variant="secondary" onPress={handleBack}>
            <ArrowLeft className="size-4" />
            {t('terms:nav.backToMail')}
          </Button>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="ghost" onPress={() => navigate('/privacy')}>
              {t('terms:nav.privacyLink')}
            </Button>
            <LanguageSwitcher />
            <ThemeSwitcher />
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-4xl space-y-6 px-4 py-8 sm:px-6 sm:py-12">
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Chip size="sm" variant="soft" color="accent">
              <ShieldCheck className="size-3.5" />
              {t('terms:hero.eyebrow')}
            </Chip>
            <Chip size="sm" variant="soft">
              {t('terms:hero.version')}
            </Chip>
          </div>
          <h1 className="text-2xl font-bold tracking-tight sm:text-3xl">
            {t('terms:hero.title', { appName })}
          </h1>
          <p className="max-w-2xl text-sm leading-relaxed text-muted">
            {t('terms:hero.subtitle', { appName })}
          </p>
        </div>

        <div className="space-y-4">
          {sections.map((sec) => (
            <Card key={sec.id} className="rounded-2xl border border-border bg-surface p-5">
              <h2 className="text-base font-semibold text-foreground">{sec.title}</h2>
              <ul className="mt-3 space-y-2 text-xs leading-relaxed text-muted">
                {sec.items.map((item, idx) => (
                  <li key={`${sec.id}-${idx}`} className="flex items-start gap-2">
                    <Check className="mt-0.5 size-3.5 shrink-0 text-accent" />
                    <span>{item}</span>
                  </li>
                ))}
              </ul>
            </Card>
          ))}
        </div>
      </main>
    </div>
  );
}

export default TermsPage;
