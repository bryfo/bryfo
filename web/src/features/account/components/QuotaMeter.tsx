import type { ReactNode } from 'react';
import { CircleCheck, TrashBin } from '@gravity-ui/icons';
import { cn } from '@/lib/utils';

export type MeterTone = 'normal' | 'warn' | 'bad';

export function resolveMeterTone(pct: number): MeterTone {
  if (pct >= 95) return 'bad';
  if (pct >= 80) return 'warn';
  return 'normal';
}

interface QuotaMeterProps {
  label: string;
  valueLabel: string;
  hint?: string;
  overLimitNote?: string;
  used: number;
  limit: number;
  ariaLabel?: string;
}

export function QuotaMeter({
  label,
  valueLabel,
  hint,
  overLimitNote,
  used,
  limit,
  ariaLabel,
}: QuotaMeterProps) {
  const hasCap = limit > 0;
  const rawPct = hasCap ? Math.round((used / limit) * 100) : 0;
  const clampedPct = Math.max(0, Math.min(100, rawPct));
  const tone = hasCap ? resolveMeterTone(rawPct) : 'normal';
  const isOverOrAtLimit = hasCap && used >= limit;

  return (
    <div className="space-y-2 py-2.5 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <div className="min-w-0">
          <span className="text-sm font-medium text-foreground">{label}</span>
          {hint && <span className="ml-2 text-xs text-muted">{hint}</span>}
        </div>
        <span className="text-xs font-medium tabular-nums text-muted">{valueLabel}</span>
      </div>

      {hasCap && (
        <div
          role="progressbar"
          aria-label={ariaLabel ?? label}
          aria-valuenow={clampedPct}
          aria-valuemin={0}
          aria-valuemax={100}
          className="h-1 w-full overflow-hidden rounded-full bg-default/80"
        >
          <div
            style={{ width: `${clampedPct}%` }}
            className={cn(
              'h-full rounded-full transition-[width] duration-300',
              tone === 'bad' && 'bg-danger',
              tone === 'warn' && 'bg-warning',
              tone === 'normal' && 'bg-success',
            )}
          />
        </div>
      )}

      {isOverOrAtLimit && overLimitNote && (
        <p className="text-xs leading-relaxed text-muted">{overLimitNote}</p>
      )}
    </div>
  );
}

interface DualImpactChecklistProps {
  deletedTitle: string;
  deletedItems: string[];
  keptTitle: string;
  keptItems: string[];
  className?: string;
}

export function DualImpactChecklist({
  deletedTitle,
  deletedItems,
  keptTitle,
  keptItems,
  className,
}: DualImpactChecklistProps) {
  return (
    <div
      className={cn(
        'grid grid-cols-1 gap-px overflow-hidden rounded-2xl bg-border/45 text-xs sm:grid-cols-2',
        className,
      )}
    >
      <div className="space-y-1.5 bg-surface-secondary p-3.5">
        <div className="flex items-center gap-1.5 font-semibold text-danger">
          <TrashBin className="size-3.5 shrink-0" />
          <span>{deletedTitle}</span>
        </div>
        <ul className="space-y-1 text-[11px] leading-relaxed text-muted">
          {deletedItems.map((item) => (
            <li key={item} className="flex items-start gap-1.5">
              <span aria-hidden className="mt-1.5 size-1 shrink-0 rounded-full bg-danger/70" />
              <span>{item}</span>
            </li>
          ))}
        </ul>
      </div>

      <div className="space-y-1.5 bg-surface-secondary p-3.5">
        <div className="flex items-center gap-1.5 font-semibold text-success">
          <CircleCheck className="size-3.5 shrink-0" />
          <span>{keptTitle}</span>
        </div>
        <ul className="space-y-1 text-[11px] leading-relaxed text-muted">
          {keptItems.map((item) => (
            <li key={item} className="flex items-start gap-1.5">
              <span aria-hidden className="mt-1.5 size-1 shrink-0 rounded-full bg-success/80" />
              <span>{item}</span>
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}

export function AccountSectionHeader({
  title,
  lede,
  action,
}: {
  title: string;
  lede: string;
  action?: ReactNode;
}) {
  return (
    <header className="flex flex-wrap items-end justify-between gap-3">
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight text-foreground sm:text-[28px]">
          {title}
        </h1>
        <p className="max-w-xl text-sm leading-relaxed text-muted">{lede}</p>
      </div>
      {action}
    </header>
  );
}
