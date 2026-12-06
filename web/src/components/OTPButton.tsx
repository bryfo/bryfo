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
      className="inline-flex min-h-10 w-fit shrink-0 touch-pan-y items-center rounded-full outline-none focus-visible:ring-2 focus-visible:ring-accent md:min-h-7"
    >
      <span className={cn(
        'inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 font-mono text-xs font-semibold tabular-nums transition-colors',
        copied ? 'bg-success/15 text-success' : unread ? 'bg-accent text-accent-foreground' : 'bg-default text-foreground',
      )}>
        {copied ? <Check aria-hidden className="size-3.5 animate-in fade-in-0 zoom-in-95 motion-reduce:animate-none" /> : <Copy aria-hidden className="size-3.5" />}
        {code}
      </span>
    </button>
  );
}
