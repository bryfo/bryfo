import type { ReactNode } from 'react';
import { Toolbar } from '@heroui/react';
import { AnimatePresence, useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import { REDUCED_TRANSITION } from '@/components/ui/MotionPrimitives';
import { cn } from '@/lib/utils';

interface ActionBarProps {
  isOpen: boolean;
  children: ReactNode;
  className?: string;
  ariaLabel?: string;
}

export function ActionBar({ isOpen, children, className, ariaLabel = 'Bulk email actions' }: ActionBarProps) {
  const reduced = useReducedMotion();
  return (
    <AnimatePresence>
      {isOpen && (
        <m.div
          initial={reduced ? { opacity: 0 } : { opacity: 0, y: 12, scale: 0.98 }}
          animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0, scale: 1 }}
          exit={reduced ? { opacity: 0 } : { opacity: 0, y: 12, scale: 0.98 }}
          transition={reduced ? REDUCED_TRANSITION : { type: 'spring', bounce: 0, duration: 0.3 }}
          className={cn(
            'no-print pointer-events-auto fixed bottom-5 left-1/2 z-40 -translate-x-1/2',
            className,
          )}
        >
          <Toolbar
            aria-label={ariaLabel}
            className="flex items-center gap-1.5 rounded-2xl border border-border bg-surface/95 px-3 py-1.5 shadow-surface backdrop-blur-md"
          >
            {children}
          </Toolbar>
        </m.div>
      )}
    </AnimatePresence>
  );
}
