import { useEffect, useRef, useState } from 'react';
import { Check, Copy } from '@gravity-ui/icons';
import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';

export function OTPButton({
  code,
  unread,
  onCopy,
}: {
  code: string;
  unread: boolean;
  onCopy: () => Promise<boolean>;
}) {
  const { t } = useTranslation('mail');
  const [copied, setCopied] = useState(false);
  const timeout = useRef<number | undefined>(undefined);

  useEffect(() => () => window.clearTimeout(timeout.current), []);

  return (
    <button
      type="button"
      aria-label={t(copied ? 'otp.copied' : 'otp.copyCode', { code })}
      onClick={async (event) => {
        event.stopPropagation();
        if (await onCopy()) {
          setCopied(true);
          window.clearTimeout(timeout.current);
          timeout.current = window.setTimeout(() => setCopied(false), 1800);
        }
      }}
      onKeyDown={(event) => {
        if (event.key === 'Enter' || event.key === ' ') event.stopPropagation();
      }}
      onTouchStart={(event) => event.stopPropagation()}
      onTouchMove={(event) => event.stopPropagation()}
      onTouchEnd={(event) => event.stopPropagation()}
      onTouchCancel={(event) => event.stopPropagation()}
      onContextMenu={(event) => event.stopPropagation()}
      className="inline-flex h-6 w-fit shrink-0 cursor-pointer touch-pan-y items-center rounded-md outline-none focus-visible:ring-2 focus-visible:ring-accent"
    >
      <span className={cn(
        'inline-flex h-5 items-center gap-1 rounded-md border px-1.5 font-mono text-[11px] font-semibold tabular-nums transition-colors',
        copied
          ? 'border-success/50 bg-success/15 text-success'
          : unread
            ? 'border-accent/65 bg-accent/10 text-accent hover:bg-accent/15'
            : 'border-border/80 bg-surface-secondary text-foreground hover:bg-default',
      )}>
        {copied ? <Check aria-hidden className="size-3 animate-in fade-in-0 zoom-in-95 motion-reduce:animate-none" /> : <Copy aria-hidden className="size-3" />}
        {code}
      </span>
    </button>
  );
}
