import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowRotateLeft, PaperPlane, Xmark } from '@gravity-ui/icons';
import { Button, Spinner } from '@heroui/react';
import { AnimatePresence, useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import { REDUCED_TRANSITION } from '@/components/ui/MotionPrimitives';

export type UndoToastItem =
  | {
      id: string;
      kind: 'send';
      undoToken: string;
      expiresAt: number;
      totalMs: number;
      draftId?: string;
      subject?: string;
    }
  | {
      id: string;
      kind: 'action';
      label: string;
      expiresAt: number;
      totalMs: number;
      onUndo: () => Promise<void> | void;
    };

interface UndoToastProps {
  items: UndoToastItem[];
  onCancelSend: (item: Extract<UndoToastItem, { kind: 'send' }>) => Promise<void>;
  onDismiss: (id: string) => void;
  onExpired: (item: UndoToastItem) => void;
}

export function UndoToast({ items, onCancelSend, onDismiss, onExpired }: UndoToastProps) {
  const { t } = useTranslation('mail');
  const reduced = useReducedMotion();
  const [now, setNow] = useState(() => Date.now());
  const [busyIds, setBusyIds] = useState<Set<string>>(new Set());

  useEffect(() => {
    if (items.length === 0) return;
    setNow(Date.now());
    const timer = window.setInterval(() => {
      const current = Date.now();
      setNow(current);
    }, 200);
    return () => window.clearInterval(timer);
  }, [items.length]);

  useEffect(() => {
    for (const item of items) {
      if (now >= item.expiresAt && !busyIds.has(item.id)) {
        onExpired(item);
      }
    }
  }, [now, items, busyIds, onExpired]);

  async function handleUndo(item: UndoToastItem) {
    if (busyIds.has(item.id)) return;
    setBusyIds((prev) => new Set(prev).add(item.id));
    try {
      if (item.kind === 'send') {
        await onCancelSend(item);
      } else {
        await item.onUndo();
        onDismiss(item.id);
      }
    } finally {
      setBusyIds((prev) => {
        const next = new Set(prev);
        next.delete(item.id);
        return next;
      });
    }
  }

  return (
    <div
      aria-live="polite"
      className="no-print pointer-events-none fixed inset-x-0 bottom-5 z-50 flex flex-col items-center gap-2 px-4"
    >
      <AnimatePresence>
        {items.map((item) => {
          const remainMs = Math.max(0, item.expiresAt - now);
          const remainSec = Math.max(1, Math.ceil(remainMs / 1000));
          const progress = item.totalMs > 0 ? Math.max(0, Math.min(100, (remainMs / item.totalMs) * 100)) : 0;
          const busy = busyIds.has(item.id);

          return (
            <m.div
              key={item.id}
              initial={reduced ? { opacity: 0 } : { opacity: 0, y: 16, scale: 0.97 }}
              animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0, scale: 1 }}
              exit={reduced ? { opacity: 0 } : { opacity: 0, y: 12, scale: 0.97 }}
              transition={reduced ? REDUCED_TRANSITION : { duration: 0.2, ease: [0.23, 1, 0.32, 1] }}
              className="pointer-events-auto relative w-full max-w-md overflow-hidden rounded-2xl border border-border bg-surface shadow-lg"
            >
              <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
                <div className="flex min-w-0 items-center gap-2.5">
                  <div className="flex size-7 shrink-0 items-center justify-center rounded-xl bg-accent/15 text-accent">
                    {item.kind === 'send' ? (
                      <PaperPlane className="size-3.5" />
                    ) : (
                      <ArrowRotateLeft className="size-3.5" />
                    )}
                  </div>
                  <div className="min-w-0">
                    <p className="truncate text-xs font-medium text-foreground">
                      {item.kind === 'send'
                        ? t('undoToast.sending', { seconds: remainSec })
                        : item.label}
                    </p>
                    {item.kind === 'send' && item.subject && (
                      <p className="truncate text-[11px] text-muted">{item.subject}</p>
                    )}
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-1">
                  <Button
                    size="sm"
                    variant="primary"
                    isPending={busy}
                    className="h-7 px-2.5 text-xs"
                    onPress={() => void handleUndo(item)}
                  >
                    {busy ? <Spinner size="sm" color="current" /> : <ArrowRotateLeft className="size-3" />}
                    {item.kind === 'send' ? t('undoToast.cancelSend') : t('undoToast.undo')}
                  </Button>
                  <Button
                    isIconOnly
                    size="sm"
                    variant="ghost"
                    aria-label={t('undoToast.dismissAria')}
                    className="size-7 min-w-7 text-muted hover:text-foreground"
                    onPress={() => onDismiss(item.id)}
                  >
                    <Xmark className="size-3.5" />
                  </Button>
                </div>
              </div>

              <div className="h-0.5 w-full bg-default/60">
                <div
                  className="h-full bg-accent transition-[width] duration-200 ease-linear"
                  style={{ width: `${progress}%` }}
                />
              </div>
            </m.div>
          );
        })}
      </AnimatePresence>
    </div>
  );
}
