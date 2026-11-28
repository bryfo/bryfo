import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Check, CircleCheck, Gear, Keyboard, Plus, ShieldCheck } from '@gravity-ui/icons';
import { Button, Chip, Surface } from '@heroui/react';
import { cn } from '@/lib/utils';

const ONBOARDING_STORAGE_KEY = 'bryfo-onboarding-steps';

function loadCompletedSteps(): Set<string> {
  try {
    const raw = window.localStorage.getItem(ONBOARDING_STORAGE_KEY);
    if (!raw) return new Set();
    const arr = JSON.parse(raw) as unknown;
    return Array.isArray(arr) ? new Set(arr.filter((v): v is string => typeof v === 'string')) : new Set();
  } catch {
    return new Set();
  }
}

function saveCompletedSteps(steps: Set<string>) {
  try {
    window.localStorage.setItem(ONBOARDING_STORAGE_KEY, JSON.stringify(Array.from(steps)));
  } catch {
    // ignore storage errors
  }
}

interface OnboardingCardProps {
  hasConnectedAccount?: boolean;
  onConnectAccount?: () => void;
  onOpenSettings?: () => void;
  onOpenCommand?: () => void;
  className?: string;
}

export function OnboardingCard({
  hasConnectedAccount = false,
  onConnectAccount,
  onOpenSettings,
  onOpenCommand,
  className,
}: OnboardingCardProps) {
  const { t } = useTranslation('mail');
  const [manualDone, setManualDone] = useState<Set<string>>(() => loadCompletedSteps());

  const toggleManualStep = (id: string) => {
    setManualDone((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      saveCompletedSteps(next);
      return next;
    });
  };

  const step1Done = hasConnectedAccount;
  const step2Done = manualDone.has('ai_privacy');
  const step3Done = manualDone.has('shortcuts');
  const doneCount = Number(step1Done) + Number(step2Done) + Number(step3Done);
  const progressPct = Math.round((doneCount / 3) * 100);

  return (
    <div className={cn('mx-auto flex w-full max-w-md flex-col gap-3 px-2 py-4', className)}>
      <Surface variant="secondary" className="rounded-2xl border border-border p-4 space-y-4">
        <div className="space-y-1.5">
          <div className="flex items-center justify-between gap-2">
            <Chip size="sm" color="accent" variant="soft" className="h-5 text-[11px]">
              {t('onboarding.badge')}
            </Chip>
            <span className="font-mono text-[11px] text-muted tabular-nums">
              {t('onboarding.progress', { done: doneCount, total: 3 })}
            </span>
          </div>
          <h2 className="text-base font-semibold text-foreground">{t('onboarding.title')}</h2>
          <p className="text-xs leading-relaxed text-muted">{t('onboarding.subtitle')}</p>
          <div className="h-1.5 w-full overflow-hidden rounded-full bg-default">
            <div
              className="h-full rounded-full bg-accent transition-[width] duration-300"
              style={{ width: `${progressPct}%` }}
            />
          </div>
        </div>

        <div className="space-y-2.5">
          {/* Step 1: Connect mailbox */}
          <div
            className={cn(
              'rounded-xl border p-3 transition-colors',
              step1Done ? 'border-success/35 bg-success/5' : 'border-border bg-surface/80',
            )}
          >
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0 space-y-1">
                <div className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                  {step1Done ? (
                    <CircleCheck className="size-4 shrink-0 text-success" />
                  ) : (
                    <Plus className="size-4 shrink-0 text-accent" />
                  )}
                  <span>{t('onboarding.step1Title')}</span>
                </div>
                <p className="text-[11px] leading-relaxed text-muted">{t('onboarding.step1Desc')}</p>
              </div>
              {step1Done ? (
                <Chip size="sm" color="success" variant="soft" className="h-6 shrink-0 text-[11px]">
                  {t('onboarding.step1Done')}
                </Chip>
              ) : onConnectAccount ? (
                <Button
                  size="sm"
                  variant="primary"
                  className="h-7 shrink-0 px-2.5 text-xs"
                  onPress={onConnectAccount}
                >
                  <Plus className="size-3.5" />
                  {t('onboarding.step1Action')}
                </Button>
              ) : null}
            </div>
          </div>

          {/* Step 2: Configure AI & Privacy */}
          <div
            className={cn(
              'rounded-xl border p-3 transition-colors',
              step2Done ? 'border-success/35 bg-success/5' : 'border-border bg-surface/80',
            )}
          >
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0 space-y-1">
                <div className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                  {step2Done ? (
                    <CircleCheck className="size-4 shrink-0 text-success" />
                  ) : (
                    <ShieldCheck className="size-4 shrink-0 text-accent" />
                  )}
                  <span>{t('onboarding.step2Title')}</span>
                </div>
                <p className="text-[11px] leading-relaxed text-muted">{t('onboarding.step2Desc')}</p>
              </div>
              <div className="flex shrink-0 flex-col items-end gap-1">
                {onOpenSettings && (
                  <Button
                    size="sm"
                    variant="secondary"
                    className="h-7 px-2.5 text-xs"
                    onPress={() => {
                      if (!step2Done) toggleManualStep('ai_privacy');
                      onOpenSettings();
                    }}
                  >
                    <Gear className="size-3.5" />
                    {t('onboarding.step2Action')}
                  </Button>
                )}
                <button
                  type="button"
                  onClick={() => toggleManualStep('ai_privacy')}
                  className="inline-flex cursor-pointer items-center gap-1 text-[11px] text-muted hover:text-foreground"
                >
                  <Check className="size-3" />
                  {step2Done ? t('onboarding.completed') : t('onboarding.markDone')}
                </button>
              </div>
            </div>
          </div>

          {/* Step 3: Learn Keyboard Shortcuts */}
          <div
            className={cn(
              'rounded-xl border p-3 transition-colors',
              step3Done ? 'border-success/35 bg-success/5' : 'border-border bg-surface/80',
            )}
          >
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0 space-y-1">
                <div className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                  {step3Done ? (
                    <CircleCheck className="size-4 shrink-0 text-success" />
                  ) : (
                    <Keyboard className="size-4 shrink-0 text-accent" />
                  )}
                  <span>{t('onboarding.step3Title')}</span>
                </div>
                <p className="font-mono text-[11px] leading-relaxed text-muted">
                  {t('onboarding.step3Desc')}
                </p>
              </div>
              <div className="flex shrink-0 flex-col items-end gap-1">
                {onOpenCommand && (
                  <Button
                    size="sm"
                    variant="secondary"
                    className="h-7 px-2.5 text-xs"
                    onPress={() => {
                      if (!step3Done) toggleManualStep('shortcuts');
                      onOpenCommand();
                    }}
                  >
                    {t('onboarding.step3Action')}
                  </Button>
                )}
                <button
                  type="button"
                  onClick={() => toggleManualStep('shortcuts')}
                  className="inline-flex cursor-pointer items-center gap-1 text-[11px] text-muted hover:text-foreground"
                >
                  <Check className="size-3" />
                  {step3Done ? t('onboarding.completed') : t('onboarding.markDone')}
                </button>
              </div>
            </div>
          </div>
        </div>
      </Surface>
    </div>
  );
}
