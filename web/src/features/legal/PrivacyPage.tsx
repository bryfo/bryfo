import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowLeft,
  ArrowUpRightFromSquare,
  Check,
  Clock,
  Cpu,
  HardDrive,
  Lock,
  ShieldCheck,
  ShieldKeyhole,
  Terminal,
} from '@gravity-ui/icons';
import { Button, Card, Chip, Spinner } from '@heroui/react';
import { api } from '@/lib/api/client';
import { ThemeSwitcher } from '@/lib/theme';
import { loadPrivacyTranslations } from '@/shared/i18n';
import { LanguageSwitcher } from '@/shared/i18n/LanguageSwitcher';

interface HighlightItem {
  key: string;
  title: string;
  desc: string;
}

interface DataRow {
  category: string;
  details: string;
  purpose: string;
}

interface LabeledItem {
  label: string;
  desc: string;
}

interface RetentionRow {
  record: string;
  retention: string;
  control: string;
}

const HIGHLIGHT_ICONS: Record<string, typeof ShieldCheck> = {
  noTraining: ShieldKeyhole,
  encryption: Lock,
  redaction: ShieldCheck,
  control: HardDrive,
};

export function PrivacyPage() {
  const navigate = useNavigate();
  const { t, i18n } = useTranslation(['privacy', 'common']);
  const [i18nReady, setI18nReady] = useState(
    () => i18n.hasResourceBundle('en', 'privacy') && i18n.hasResourceBundle('zh-CN', 'privacy'),
  );

  useEffect(() => {
    let active = true;
    void loadPrivacyTranslations().then(() => {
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

  const appName = t('common:appName', { defaultValue: 'Bryfo' });
  const brandInitial = (appName.trim()[0] || 'B').toUpperCase();
  const isSignedIn = Boolean(meQuery.data?.user);

  useEffect(() => {
    if (i18nReady && typeof document !== 'undefined') {
      document.title = t('privacy:meta.title');
    }
  }, [i18nReady, i18n.resolvedLanguage, t]);

  const highlights = useMemo<HighlightItem[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:highlights', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as HighlightItem[]) : [];
  }, [i18nReady, appName, t]);

  const commitmentItems = useMemo<string[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.commitments.items', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as string[]) : [];
  }, [i18nReady, appName, t]);

  const dataRows = useMemo<DataRow[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.dataProcessed.rows', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as DataRow[]) : [];
  }, [i18nReady, appName, t]);

  const aiItems = useMemo<LabeledItem[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.aiPrivacy.items', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as LabeledItem[]) : [];
  }, [i18nReady, appName, t]);

  const mcpItems = useMemo<string[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.mcp.items', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as string[]) : [];
  }, [i18nReady, appName, t]);

  const storageItems = useMemo<LabeledItem[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.storageEncryption.items', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as LabeledItem[]) : [];
  }, [i18nReady, appName, t]);

  const selfHostedPoints = useMemo<string[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.deploymentModes.selfHosted.points', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as string[]) : [];
  }, [i18nReady, appName, t]);

  const cloudPoints = useMemo<string[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.deploymentModes.cloud.points', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as string[]) : [];
  }, [i18nReady, appName, t]);

  const retentionRows = useMemo<RetentionRow[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.retentionDeletion.rows', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as RetentionRow[]) : [];
  }, [i18nReady, appName, t]);

  const gdprActions = useMemo<LabeledItem[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.retentionDeletion.gdprActions', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as LabeledItem[]) : [];
  }, [i18nReady, appName, t]);

  const verificationItems = useMemo<string[]>(() => {
    if (!i18nReady) return [];
    const raw = t('privacy:sections.verification.items', { appName, returnObjects: true });
    return Array.isArray(raw) ? (raw as string[]) : [];
  }, [i18nReady, appName, t]);

  if (!i18nReady) {
    return (
      <div role="status" aria-live="polite" className="flex min-h-screen items-center justify-center bg-background">
        <Spinner size="lg" />
      </div>
    );
  }

  const tocSections = [
    { id: 'commitments', title: t('privacy:sections.commitments.title') },
    { id: 'data-processed', title: t('privacy:sections.dataProcessed.title') },
    { id: 'ai-privacy', title: t('privacy:sections.aiPrivacy.title') },
    { id: 'mcp', title: t('privacy:sections.mcp.title') },
    { id: 'storage-encryption', title: t('privacy:sections.storageEncryption.title') },
    { id: 'deployment-modes', title: t('privacy:sections.deploymentModes.title') },
    { id: 'retention-deletion', title: t('privacy:sections.retentionDeletion.title') },
    { id: 'verification', title: t('privacy:sections.verification.title') },
  ];

  const handleBack = () => {
    if (typeof window !== 'undefined' && window.history.length > 1) {
      navigate(-1);
      return;
    }
    navigate(isSignedIn ? '/mail' : '/auth/login');
  };

  return (
    <div className="min-h-screen w-full bg-background text-foreground selection:bg-accent/20">
      <header className="sticky top-0 z-40 border-b border-border/80 bg-surface/90 backdrop-blur-md">
        <div className="mx-auto flex h-14 max-w-5xl items-center justify-between gap-3 px-4 sm:px-6">
          <div className="flex items-center gap-3">
            <Button size="sm" variant="ghost" onPress={handleBack}>
              <ArrowLeft className="size-3.5" />
              <span>{t('privacy:nav.backToMail')}</span>
            </Button>
            <div className="hidden items-center gap-2 sm:flex">
              <span className="flex size-6 items-center justify-center rounded-lg bg-accent text-xs font-bold text-accent-foreground">
                {brandInitial}
              </span>
              <span className="text-sm font-semibold text-foreground">{appName}</span>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <LanguageSwitcher />
            <ThemeSwitcher compact idPrefix="inapp-privacy-theme" />
            <Button
              size="sm"
              variant="secondary"
              onPress={() => navigate(isSignedIn ? '/mail' : '/auth/login')}
            >
              <span>{isSignedIn ? t('common:nav.mail') : t('privacy:nav.signIn')}</span>
              <ArrowUpRightFromSquare className="size-3.5" />
            </Button>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-5xl px-4 py-10 sm:px-6 sm:py-14">
        <section className="max-w-3xl">
          <div className="flex flex-wrap items-center gap-2">
            <Chip size="sm" variant="soft" color="accent">
              {t('privacy:hero.eyebrow')}
            </Chip>
            <Chip size="sm" variant="soft" color="default">
              {t('privacy:hero.version')}
            </Chip>
          </div>

          <h1 className="mt-4 text-2xl leading-tight font-semibold tracking-tight text-foreground sm:text-4xl">
            {t('privacy:hero.title', { appName })}
          </h1>
          <p className="mt-3 text-sm leading-relaxed text-muted sm:text-base sm:leading-7">
            {t('privacy:hero.subtitle', { appName })}
          </p>
        </section>

        <section className="mt-8 grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {highlights.map((item) => {
            const Icon = HIGHLIGHT_ICONS[item.key] || ShieldCheck;
            return (
              <Card key={item.key} className="border border-border bg-surface p-4">
                <Card.Header className="flex flex-col items-start gap-2.5 pb-1.5">
                  <div className="flex size-8 items-center justify-center rounded-xl border border-border bg-default/40 text-accent">
                    <Icon className="size-4" />
                  </div>
                  <Card.Title className="text-sm font-semibold text-foreground">{item.title}</Card.Title>
                </Card.Header>
                <Card.Content>
                  <p className="text-xs leading-5 text-muted">{item.desc}</p>
                </Card.Content>
              </Card>
            );
          })}
        </section>

        <nav
          aria-label={t('privacy:nav.tocLabel')}
          className="mt-8 flex flex-wrap gap-2 rounded-2xl border border-border bg-default/35 p-3"
        >
          {tocSections.map((sec) => (
            <a
              key={sec.id}
              href={`#${sec.id}`}
              className="rounded-lg border border-border/80 bg-surface px-2.5 py-1 text-xs font-medium text-muted transition-colors hover:border-accent/40 hover:text-foreground"
            >
              {sec.title}
            </a>
          ))}
        </nav>

        <div className="mt-10 space-y-10">
          <section id="commitments" className="scroll-mt-20 space-y-3">
            <h2 className="text-lg font-semibold tracking-tight text-foreground sm:text-xl">
              {t('privacy:sections.commitments.title')}
            </h2>
            <p className="text-sm leading-relaxed text-muted">
              {t('privacy:sections.commitments.intro', { appName })}
            </p>
            <ul className="space-y-2.5">
              {commitmentItems.map((line) => (
                <li
                  key={line}
                  className="flex items-start gap-2.5 rounded-xl border border-border bg-surface px-4 py-3 text-xs leading-6 text-foreground/90 sm:text-sm"
                >
                  <Check className="mt-1 size-4 shrink-0 text-success" />
                  <span>{line}</span>
                </li>
              ))}
            </ul>
          </section>

          <section id="data-processed" className="scroll-mt-20 space-y-3">
            <h2 className="text-lg font-semibold tracking-tight text-foreground sm:text-xl">
              {t('privacy:sections.dataProcessed.title')}
            </h2>
            <p className="text-sm leading-relaxed text-muted">
              {t('privacy:sections.dataProcessed.intro')}
            </p>
            <div className="overflow-x-auto rounded-2xl border border-border bg-surface">
              <table className="w-full min-w-[600px] border-collapse text-left text-xs sm:text-sm">
                <thead>
                  <tr className="border-b border-border bg-default/40 text-xs font-semibold text-muted">
                    <th className="px-4 py-3">{t('privacy:sections.dataProcessed.columns.category')}</th>
                    <th className="px-4 py-3">{t('privacy:sections.dataProcessed.columns.details')}</th>
                    <th className="px-4 py-3">{t('privacy:sections.dataProcessed.columns.purpose')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border/80">
                  {dataRows.map((row) => (
                    <tr key={row.category} className="align-top">
                      <td className="px-4 py-3 font-medium text-foreground whitespace-nowrap">
                        {row.category}
                      </td>
                      <td className="px-4 py-3 leading-6 text-muted">{row.details}</td>
                      <td className="px-4 py-3 leading-6 text-foreground/90">{row.purpose}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>

          <section id="ai-privacy" className="scroll-mt-20 space-y-3">
            <div className="flex items-center gap-2">
              <Cpu className="size-5 text-accent" />
              <h2 className="text-lg font-semibold tracking-tight text-foreground sm:text-xl">
                {t('privacy:sections.aiPrivacy.title')}
              </h2>
            </div>
            <p className="text-sm leading-relaxed text-muted">
              {t('privacy:sections.aiPrivacy.intro')}
            </p>
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              {aiItems.map((item) => (
                <Card key={item.label} className="border border-border bg-surface p-4">
                  <Card.Header className="pb-1.5">
                    <Card.Title className="text-sm font-semibold text-foreground">{item.label}</Card.Title>
                  </Card.Header>
                  <Card.Content>
                    <p className="text-xs leading-6 text-muted sm:text-[13px]">{item.desc}</p>
                  </Card.Content>
                </Card>
              ))}
            </div>
          </section>

          <section id="mcp" className="scroll-mt-20 space-y-3">
            <div className="flex items-center gap-2">
              <Terminal className="size-5 text-accent" />
              <h2 className="text-lg font-semibold tracking-tight text-foreground sm:text-xl">
                {t('privacy:sections.mcp.title')}
              </h2>
            </div>
            <p className="text-sm leading-relaxed text-muted">{t('privacy:sections.mcp.intro')}</p>
            <ul className="space-y-2.5">
              {mcpItems.map((line) => (
                <li
                  key={line}
                  className="flex items-start gap-2.5 rounded-xl border border-border bg-surface px-4 py-3 text-xs leading-6 text-foreground/90 sm:text-sm"
                >
                  <ShieldCheck className="mt-1 size-4 shrink-0 text-accent" />
                  <span>{line}</span>
                </li>
              ))}
            </ul>
          </section>

          <section id="storage-encryption" className="scroll-mt-20 space-y-3">
            <div className="flex items-center gap-2">
              <Lock className="size-5 text-accent" />
              <h2 className="text-lg font-semibold tracking-tight text-foreground sm:text-xl">
                {t('privacy:sections.storageEncryption.title')}
              </h2>
            </div>
            <p className="text-sm leading-relaxed text-muted">
              {t('privacy:sections.storageEncryption.intro')}
            </p>
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              {storageItems.map((item) => (
                <Card key={item.label} className="border border-border bg-surface p-4">
                  <Card.Header className="pb-1.5">
                    <Card.Title className="text-sm font-semibold text-foreground">{item.label}</Card.Title>
                  </Card.Header>
                  <Card.Content>
                    <p className="text-xs leading-6 text-muted sm:text-[13px]">{item.desc}</p>
                  </Card.Content>
                </Card>
              ))}
            </div>
          </section>

          <section id="deployment-modes" className="scroll-mt-20 space-y-3">
            <h2 className="text-lg font-semibold tracking-tight text-foreground sm:text-xl">
              {t('privacy:sections.deploymentModes.title')}
            </h2>
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <Card className="border border-border bg-surface p-5">
                <Card.Header className="flex flex-col items-start gap-2 pb-2">
                  <Chip size="sm" variant="soft" color="success">
                    {t('privacy:sections.deploymentModes.selfHosted.badge')}
                  </Chip>
                  <Card.Title className="text-base font-semibold text-foreground">
                    {t('privacy:sections.deploymentModes.selfHosted.title')}
                  </Card.Title>
                </Card.Header>
                <Card.Content>
                  <ul className="space-y-2 text-xs leading-6 text-muted sm:text-[13px]">
                    {selfHostedPoints.map((pt) => (
                      <li key={pt} className="flex items-start gap-2">
                        <Check className="mt-1 size-3.5 shrink-0 text-success" />
                        <span>{pt}</span>
                      </li>
                    ))}
                  </ul>
                </Card.Content>
              </Card>

              <Card className="border border-border bg-surface p-5">
                <Card.Header className="flex flex-col items-start gap-2 pb-2">
                  <Chip size="sm" variant="soft" color="accent">
                    {t('privacy:sections.deploymentModes.cloud.badge')}
                  </Chip>
                  <Card.Title className="text-base font-semibold text-foreground">
                    {t('privacy:sections.deploymentModes.cloud.title')}
                  </Card.Title>
                </Card.Header>
                <Card.Content>
                  <ul className="space-y-2 text-xs leading-6 text-muted sm:text-[13px]">
                    {cloudPoints.map((pt) => (
                      <li key={pt} className="flex items-start gap-2">
                        <Check className="mt-1 size-3.5 shrink-0 text-accent" />
                        <span>{pt}</span>
                      </li>
                    ))}
                  </ul>
                </Card.Content>
              </Card>
            </div>
          </section>

          <section id="retention-deletion" className="scroll-mt-20 space-y-4">
            <div className="flex items-center gap-2">
              <Clock className="size-5 text-accent" />
              <h2 className="text-lg font-semibold tracking-tight text-foreground sm:text-xl">
                {t('privacy:sections.retentionDeletion.title')}
              </h2>
            </div>
            <p className="text-sm leading-relaxed text-muted">
              {t('privacy:sections.retentionDeletion.intro')}
            </p>
            <div className="overflow-x-auto rounded-2xl border border-border bg-surface">
              <table className="w-full min-w-[560px] border-collapse text-left text-xs sm:text-sm">
                <thead>
                  <tr className="border-b border-border bg-default/40 text-xs font-semibold text-muted">
                    <th className="px-4 py-3">{t('privacy:sections.retentionDeletion.columns.record')}</th>
                    <th className="px-4 py-3">{t('privacy:sections.retentionDeletion.columns.retention')}</th>
                    <th className="px-4 py-3">{t('privacy:sections.retentionDeletion.columns.control')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border/80">
                  {retentionRows.map((row) => (
                    <tr key={row.record} className="align-top">
                      <td className="px-4 py-3 font-medium text-foreground">{row.record}</td>
                      <td className="px-4 py-3 font-mono text-xs text-accent whitespace-nowrap">
                        {row.retention}
                      </td>
                      <td className="px-4 py-3 leading-6 text-muted">{row.control}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              {gdprActions.map((act) => (
                <Card key={act.label} className="border border-border bg-default/30 p-4">
                  <Card.Header className="pb-1.5">
                    <Card.Title className="text-sm font-semibold text-foreground">{act.label}</Card.Title>
                  </Card.Header>
                  <Card.Content>
                    <p className="text-xs leading-6 text-muted sm:text-[13px]">{act.desc}</p>
                  </Card.Content>
                </Card>
              ))}
            </div>
          </section>

          <section id="verification" className="scroll-mt-20 space-y-3">
            <h2 className="text-lg font-semibold tracking-tight text-foreground sm:text-xl">
              {t('privacy:sections.verification.title')}
            </h2>
            <div className="space-y-2.5 rounded-2xl border border-border bg-surface p-5 text-xs leading-6 text-muted sm:text-sm">
              {verificationItems.map((line) => (
                <p key={line}>{line}</p>
              ))}
            </div>
          </section>
        </div>
      </main>
    </div>
  );
}

export default PrivacyPage;
