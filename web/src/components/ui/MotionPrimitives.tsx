import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentPropsWithoutRef,
  type CSSProperties,
  type MouseEvent as ReactMouseEvent,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import NumberFlow from '@number-flow/react';
import { Check, ChevronDown, Copy, Envelope, Funnel, Sparkles, TrashBin } from '@gravity-ui/icons';
import { Avatar, Button, Tooltip } from '@heroui/react';
import { AnimatePresence, useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import { Separator } from 'react-resizable-panels';
import { cn } from '@/lib/utils';

/** HeroUI Pro 统一弹簧物理参数 */
export const MOTION_SPRING = {
  snappy: { type: 'spring' as const, bounce: 0, duration: 0.24 },
  standard: { type: 'spring' as const, bounce: 0, duration: 0.3 },
  soft: { type: 'spring' as const, bounce: 0.15, duration: 0.35 },
  popover: { type: 'spring' as const, bounce: 0, duration: 0.2 },
};

export const REDUCED_TRANSITION = { duration: 0.01 } as const;

const CAN_USE_CUSTOM_ELEMENTS =
  typeof window !== 'undefined' &&
  typeof customElements !== 'undefined' &&
  typeof HTMLElement !== 'undefined' &&
  typeof HTMLElement.prototype.attachInternals === 'function';

/**
 * 开源 NumberFlow 数字滚动组件（未读数、统计指标平滑翻牌）。
 * 在不支持 attachInternals 或用户开启减弱动态效果时优雅降级为 tabular-nums 纯文本。
 */
export function AnimatedNumber({
  value,
  className,
  suffix,
  prefix,
}: {
  value: number;
  className?: string;
  suffix?: string;
  prefix?: string;
}) {
  const reduced = useReducedMotion();
  if (!CAN_USE_CUSTOM_ELEMENTS || reduced) {
    return (
      <span className={cn('tabular-nums', className)}>
        {prefix}
        {value}
        {suffix}
      </span>
    );
  }
  return (
    <NumberFlow
      value={value}
      prefix={prefix}
      suffix={suffix}
      className={cn('tabular-nums', className)}
      transformTiming={{ duration: 360, easing: 'cubic-bezier(0.23, 1, 0.32, 1)' }}
      spinTiming={{ duration: 360, easing: 'cubic-bezier(0.23, 1, 0.32, 1)' }}
      opacityTiming={{ duration: 180, easing: 'ease-out' }}
    />
  );
}

/**
 * 复刻 HeroUI Pro ChatMessageActions / CodeBlock 的一键复制按钮：
 * 使用 AnimatePresence mode="popLayout" 实现 Copy <-> Check 图标弹簧切换。
 */
export function CopyButton({
  text,
  label,
  copiedLabel,
  size = 'sm',
  variant = 'ghost',
  className,
  showLabel = false,
}: {
  text: string;
  label?: string;
  copiedLabel?: string;
  size?: 'sm' | 'md';
  variant?: 'ghost' | 'tertiary' | 'secondary';
  className?: string;
  showLabel?: boolean;
}) {
  const { t } = useTranslation('common', { useSuspense: false });
  const resolvedLabel = label ?? t('common:copy', { defaultValue: 'Copy' });
  const resolvedCopiedLabel = copiedLabel ?? t('common:copied', { defaultValue: 'Copied' });
  const reduced = useReducedMotion();
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current) window.clearTimeout(timerRef.current);
    };
  }, []);

  const handleCopy = useCallback(async () => {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      try {
        document.execCommand('copy');
      } finally {
        document.body.removeChild(ta);
      }
    }
    setCopied(true);
    if (timerRef.current) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setCopied(false), 1800);
  }, [text]);

  const icon = (
    <span className="relative inline-flex size-3.5 items-center justify-center">
      <AnimatePresence initial={false} mode="popLayout">
        {copied ? (
          <m.span
            key="copied"
            initial={reduced ? { opacity: 0 } : { opacity: 0, scale: 0.5, filter: 'blur(2px)' }}
            animate={reduced ? { opacity: 1 } : { opacity: 1, scale: 1, filter: 'blur(0px)' }}
            exit={reduced ? { opacity: 0 } : { opacity: 0, scale: 0.5, filter: 'blur(2px)' }}
            transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.standard}
            className="inline-flex text-success"
          >
            <Check className="size-3.5" />
          </m.span>
        ) : (
          <m.span
            key="copy"
            initial={reduced ? { opacity: 0 } : { opacity: 0, scale: 0.5, filter: 'blur(2px)' }}
            animate={reduced ? { opacity: 1 } : { opacity: 1, scale: 1, filter: 'blur(0px)' }}
            exit={reduced ? { opacity: 0 } : { opacity: 0, scale: 0.5, filter: 'blur(2px)' }}
            transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.standard}
            className="inline-flex"
          >
            <Copy className="size-3.5" />
          </m.span>
        )}
      </AnimatePresence>
    </span>
  );

  const button = (
    <Button
      size={size}
      variant={variant}
      isIconOnly={!showLabel}
      aria-label={copied ? resolvedCopiedLabel : resolvedLabel}
      onPress={() => void handleCopy()}
      className={cn(showLabel ? 'gap-1.5 text-xs' : 'text-muted hover:text-foreground', className)}
    >
      {icon}
      {showLabel && <span>{copied ? resolvedCopiedLabel : resolvedLabel}</span>}
    </Button>
  );

  if (showLabel) return button;
  return (
    <Tooltip delay={300}>
      <Tooltip.Trigger>{button}</Tooltip.Trigger>
      <Tooltip.Content>
        <p className="text-xs">{copied ? resolvedCopiedLabel : resolvedLabel}</p>
      </Tooltip.Content>
    </Tooltip>
  );
}

/**
 * 对齐 HeroUI Pro TreeMotion 非对称高度弹簧折叠容器：
 * 展开：spring(bounce: 0, duration: 0.24) + opacity [0.16, 1, 0.3, 1]，结束后 overflow: visible；
 * 收起：height 0.18s [0.4, 0, 1, 1] + opacity 0.1s [0.23, 1, 0.32, 1]。
 */
export function CollapsibleMotion({
  isOpen,
  children,
  className,
}: {
  isOpen: boolean;
  children: ReactNode;
  className?: string;
}) {
  const reduced = useReducedMotion();
  return (
    <AnimatePresence initial={false}>
      {isOpen && (
        <m.div
          initial={reduced ? { opacity: 0 } : { height: 0, opacity: 0, overflow: 'hidden' }}
          animate={
            reduced
              ? { opacity: 1 }
              : {
                  height: 'auto',
                  opacity: 1,
                  overflow: 'hidden',
                  transition: {
                    height: MOTION_SPRING.snappy,
                    opacity: { duration: 0.22, ease: [0.16, 1, 0.3, 1] },
                  },
                  transitionEnd: { overflow: 'visible' },
                }
          }
          exit={
            reduced
              ? { opacity: 0, transition: REDUCED_TRANSITION }
              : {
                  height: 0,
                  opacity: 0,
                  overflow: 'hidden',
                  transition: {
                    height: { duration: 0.18, ease: [0.4, 0, 1, 1] },
                    opacity: { duration: 0.1, ease: [0.23, 1, 0.32, 1] },
                  },
                }
          }
          className={cn(className)}
        >
          {children}
        </m.div>
      )}
    </AnimatePresence>
  );
}

/**
 * 开源双层流光文字组件（参考 HeroUI Pro TextShimmer）：
 * 利用 GPU 合成层 sweep 光束 + text mask 实现流光效果，支持 prefers-reduced-motion 自动降级。
 */
export function TextShimmer({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  const id = `bryfo-shimmer-${useId().replaceAll(':', '')}`;
  const reduced = useReducedMotion();

  if (reduced) {
    return <span className={cn('inline-block', className)}>{children}</span>;
  }

  return (
    <span className={cn('bryfo-text-shimmer', className)} data-slot="text-shimmer">
      <span id={id} className="bryfo-text-shimmer__text">
        {children}
      </span>
      <span
        aria-hidden="true"
        className="bryfo-text-shimmer__highlight"
      >
        {children}
      </span>
    </span>
  );
}

/**
 * 开源三点跳动对话加载器（参考 HeroUI Pro ChatLoaderDots）。
 */
export function ChatLoaderDots({
  label,
  className,
}: {
  label?: string;
  className?: string;
}) {
  return (
    <span
      role={label ? 'status' : undefined}
      aria-label={label}
      aria-hidden={!label || undefined}
      className={cn('bryfo-chat-loader-dots', className)}
    >
      <span className="bryfo-chat-loader-dot" />
      <span className="bryfo-chat-loader-dot" />
      <span className="bryfo-chat-loader-dot" />
      {label ? <span className="sr-only">{label}</span> : null}
    </span>
  );
}

/**
 * 开源呼吸脉冲点加载器（参考 HeroUI Pro ChatLoaderPulse）。
 */
export function ChatLoaderPulse({
  label,
  className,
}: {
  label?: string;
  className?: string;
}) {
  return (
    <span
      role={label ? 'status' : undefined}
      aria-label={label}
      aria-hidden={!label || undefined}
      className={cn('bryfo-chat-loader-pulse', className)}
    >
      {label ? <span className="sr-only">{label}</span> : null}
    </span>
  );
}

/**
 * 开源可折叠 AI 思考与工具执行流（参考 HeroUI Pro Reasoning / ChainOfThought）：
 * 流式阶段自动展开并带 TextShimmer + ChatLoaderPulse；完成后延迟平滑收起（若用户未手动干预）。
 */
export function ReasoningBlock({
  status,
  streamingLabel,
  completeLabel,
  durationSeconds,
  autoExpand = true,
  collapseDelay = 1000,
  children,
  className,
}: {
  status: 'streaming' | 'complete';
  streamingLabel: string;
  completeLabel: string;
  durationSeconds?: number | null;
  autoExpand?: boolean;
  collapseDelay?: number;
  children: ReactNode;
  className?: string;
}) {
  const isStreaming = status === 'streaming';
  const [expanded, setExpanded] = useState(isStreaming && autoExpand);
  const manualToggleRef = useRef(false);

  useEffect(() => {
    if (isStreaming && autoExpand && !manualToggleRef.current) {
      setExpanded(true);
      return;
    }
    if (!isStreaming && !manualToggleRef.current && Number.isFinite(collapseDelay)) {
      const timer = window.setTimeout(() => setExpanded(false), collapseDelay);
      return () => window.clearTimeout(timer);
    }
    return undefined;
  }, [isStreaming, autoExpand, collapseDelay]);

  const handleToggle = () => {
    manualToggleRef.current = true;
    setExpanded((v) => !v);
  };

  return (
    <div className={cn('rounded-2xl border border-border bg-background/70', className)}>
      <button
        type="button"
        aria-expanded={expanded}
        onClick={handleToggle}
        className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-2xl px-3 py-2 text-left text-[11px] transition-colors hover:bg-default/50"
      >
        <span className="flex min-w-0 items-center gap-2">
          {isStreaming ? (
            <ChatLoaderPulse />
          ) : (
            <Sparkles className="size-3.5 shrink-0 text-accent" />
          )}
          <span className="truncate font-medium text-foreground">
            {isStreaming ? <TextShimmer>{streamingLabel}</TextShimmer> : completeLabel}
          </span>
          {!isStreaming && typeof durationSeconds === 'number' && durationSeconds > 0 && (
            <span className="shrink-0 font-mono text-[10px] text-muted tabular-nums">
              {durationSeconds}s
            </span>
          )}
        </span>
        <ChevronDown
          className={cn(
            'size-3.5 shrink-0 text-muted transition-transform duration-200',
            expanded && 'rotate-180',
          )}
        />
      </button>
      <CollapsibleMotion isOpen={expanded}>
        <div className="space-y-1.5 border-t border-border/80 px-2.5 py-2">{children}</div>
      </CollapsibleMotion>
    </div>
  );
}

/**
 * 复刻 HeroUI Pro PressableFeedback + HoldConfirm：
 * 高危操作（如彻底删除）按住指定时长（默认 1200ms）水平扫光填满后触发，松手自动弹性回退。
 */
export function HoldConfirmButton({
  children,
  holdingLabel,
  duration = 1200,
  disabled = false,
  onConfirm,
  className,
  ariaLabel,
  icon,
}: {
  children: ReactNode;
  holdingLabel?: string;
  duration?: number;
  disabled?: boolean;
  onConfirm: () => void;
  className?: string;
  ariaLabel?: string;
  icon?: ReactNode;
}) {
  const { t } = useTranslation('mail', { useSuspense: false });
  const resolvedHoldingLabel =
    holdingLabel ?? t('mail:motion.holdingConfirm', { defaultValue: 'Keep holding to confirm…' });
  const reduced = useReducedMotion();
  const [holding, setHolding] = useState(false);
  const timerRef = useRef<number | null>(null);
  const onConfirmRef = useRef(onConfirm);

  useEffect(() => {
    onConfirmRef.current = onConfirm;
  }, [onConfirm]);

  const cancel = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    setHolding(false);
  }, []);

  const start = useCallback(() => {
    if (disabled) return;
    cancel();
    setHolding(true);
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      setHolding(false);
      onConfirmRef.current();
    }, duration);
  }, [cancel, disabled, duration]);

  useEffect(() => cancel, [cancel]);

  return (
    <m.button
      type="button"
      disabled={disabled}
      aria-label={ariaLabel}
      whileTap={disabled || reduced ? undefined : { scale: 0.97 }}
      transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
      onPointerDown={(e) => {
        if (!e.isPrimary) return;
        start();
      }}
      onPointerUp={cancel}
      onPointerLeave={cancel}
      onPointerCancel={cancel}
      onBlur={cancel}
      onKeyDown={(e) => {
        if ((e.key === ' ' || e.key === 'Enter') && !e.repeat) {
          e.preventDefault();
          start();
        }
      }}
      onKeyUp={(e) => {
        if (e.key === ' ' || e.key === 'Enter') {
          e.preventDefault();
          cancel();
        }
      }}
      style={
        {
          '--hold-duration': `${duration}ms`,
        } as CSSProperties
      }
      className={cn(
        'bryfo-hold-confirm relative inline-flex h-8 select-none items-center justify-center gap-1.5 overflow-hidden rounded-xl border border-danger/35 bg-danger/10 px-3 text-xs font-medium text-danger transition-colors hover:bg-danger/15 disabled:pointer-events-none disabled:opacity-50',
        holding && 'bryfo-hold-confirm--holding border-danger text-danger-foreground',
        className,
      )}
    >
      <span aria-hidden className="bryfo-hold-confirm__fill" />
      <span className="relative z-10 inline-flex items-center gap-1.5">
        {icon ?? <TrashBin className="size-3.5 shrink-0" />}
        <span>{holding ? resolvedHoldingLabel : children}</span>
      </span>
    </m.button>
  );
}

interface RippleWave {
  id: number;
  x: number;
  y: number;
  size: number;
}

/**
 * 复刻 HeroUI Pro PressableFeedback Highlight + Ripple 触感反馈容器。
 */
export function PressableSurface({
  children,
  className,
  onClick,
  disabled,
  ...rest
}: ComponentPropsWithoutRef<'button'>) {
  const reduced = useReducedMotion();
  const [ripples, setRipples] = useState<RippleWave[]>([]);
  const nextId = useRef(1);

  const handleClick = (e: ReactMouseEvent<HTMLButtonElement>) => {
    if (!disabled && !reduced) {
      const rect = e.currentTarget.getBoundingClientRect();
      const size = Math.max(rect.width, rect.height) * 1.4;
      const wave: RippleWave = {
        id: nextId.current++,
        x: e.clientX - rect.left - size / 2,
        y: e.clientY - rect.top - size / 2,
        size,
      };
      setRipples((prev) => [...prev.slice(-2), wave]);
      window.setTimeout(() => {
        setRipples((prev) => prev.filter((item) => item.id !== wave.id));
      }, 520);
    }
    onClick?.(e);
  };

  return (
    <button
      type="button"
      disabled={disabled}
      onClick={handleClick}
      className={cn('bryfo-pressable relative overflow-hidden', className)}
      {...rest}
    >
      <span aria-hidden className="bryfo-pressable__highlight" />
      {ripples.map((w) => (
        <span
          key={w.id}
          aria-hidden
          className="bryfo-pressable__ripple"
          style={{ left: w.x, top: w.y, width: w.size, height: w.size }}
        />
      ))}
      <span className="relative z-10 flex w-full items-center">{children}</span>
    </button>
  );
}

/**
 * 复刻 HeroUI Pro Resizable Handle：
 * 1px 视觉细线 + 8px 隐形抓手热区 + 悬停/拖拽态居中胶囊手柄。
 */
export function ResizableHandle({
  className,
  ariaLabel,
}: {
  className?: string;
  ariaLabel?: string;
}) {
  const { t } = useTranslation('mail', { useSuspense: false });
  const resolvedAria = ariaLabel ?? t('mail:motion.resizePanelAria', { defaultValue: 'Resize panel' });
  return (
    <Separator
      aria-label={resolvedAria}
      className={cn('bryfo-resizable-handle', className)}
    >
      <span aria-hidden className="bryfo-resizable-handle__pill" />
    </Separator>
  );
}

/**
 * 复刻 HeroUI Pro HoverCard：悬停发件人展示头像、完整邮箱、一键复制、筛选来信与快速写信。
 */
export function SenderHoverCard({
  name,
  email,
  children,
  onFilterBySender,
  onComposeTo,
}: {
  name?: string;
  email: string;
  children: ReactNode;
  onFilterBySender?: (email: string) => void;
  onComposeTo?: (email: string) => void;
}) {
  const { t } = useTranslation('mail', { useSuspense: false });
  const reduced = useReducedMotion();
  const [open, setOpen] = useState(false);
  const [coords, setCoords] = useState<{ top: number; left: number }>({ top: 0, left: 0 });
  const triggerRef = useRef<HTMLSpanElement | null>(null);
  const openTimer = useRef<number | null>(null);
  const closeTimer = useRef<number | null>(null);

  const clearTimers = () => {
    if (openTimer.current) window.clearTimeout(openTimer.current);
    if (closeTimer.current) window.clearTimeout(closeTimer.current);
    openTimer.current = null;
    closeTimer.current = null;
  };

  useEffect(() => clearTimers, []);

  const scheduleOpen = () => {
    if (closeTimer.current) {
      window.clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
    if (open) return;
    openTimer.current = window.setTimeout(() => {
      const rect = triggerRef.current?.getBoundingClientRect();
      if (!rect) return;
      const cardW = 288;
      const left = Math.min(Math.max(12, rect.left), window.innerWidth - cardW - 12);
      const top =
        rect.bottom + 150 > window.innerHeight ? Math.max(12, rect.top - 144) : rect.bottom + 8;
      setCoords({ top, left });
      setOpen(true);
    }, 320);
  };

  const scheduleClose = () => {
    if (openTimer.current) {
      window.clearTimeout(openTimer.current);
      openTimer.current = null;
    }
    closeTimer.current = window.setTimeout(() => setOpen(false), 180);
  };

  const initials = (name || email || '?').trim().slice(0, 2).toUpperCase();

  return (
    <>
      <span
        ref={triggerRef}
        onMouseEnter={scheduleOpen}
        onMouseLeave={scheduleClose}
        className="inline-flex max-w-full"
      >
        {children}
      </span>
      {typeof document !== 'undefined' &&
        createPortal(
          <AnimatePresence>
            {open && (
              <m.div
                initial={reduced ? { opacity: 0 } : { opacity: 0, y: 4, scale: 0.96 }}
                animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0, scale: 1 }}
                exit={reduced ? { opacity: 0 } : { opacity: 0, y: 4, scale: 0.96 }}
                transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.popover}
                style={{ top: coords.top, left: coords.left }}
                onMouseEnter={scheduleOpen}
                onMouseLeave={scheduleClose}
                className="bryfo-hover-card fixed z-[99980] w-72 rounded-2xl border border-border bg-overlay p-3.5 text-foreground shadow-overlay"
              >
                <div className="flex items-start gap-3">
                  <Avatar size="sm" className="shrink-0">
                    <Avatar.Fallback>{initials}</Avatar.Fallback>
                  </Avatar>
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-sm font-semibold text-foreground">
                      {name || email}
                    </div>
                    <div className="mt-0.5 flex items-center gap-1 text-xs text-muted">
                      <span className="truncate font-mono text-[11px]">{email}</span>
                      <CopyButton
                        text={email}
                        label={t('mail:motion.copyEmailAria', { defaultValue: 'Copy email address' })}
                        className="size-6 shrink-0"
                      />
                    </div>
                  </div>
                </div>
                {(onFilterBySender || onComposeTo) && (
                  <div className="mt-3 flex items-center gap-1.5 border-t border-border/70 pt-2.5">
                    {onFilterBySender && (
                      <Button
                        size="sm"
                        variant="tertiary"
                        className="h-7 flex-1 gap-1.5 text-xs"
                        onPress={() => {
                          setOpen(false);
                          onFilterBySender(email);
                        }}
                      >
                        <Funnel className="size-3.5" />
                        {t('mail:motion.filterBySender', { defaultValue: 'Filter mail' })}
                      </Button>
                    )}
                    {onComposeTo && (
                      <Button
                        size="sm"
                        variant="secondary"
                        className="h-7 flex-1 gap-1.5 text-xs"
                        onPress={() => {
                          setOpen(false);
                          onComposeTo(email);
                        }}
                      >
                        <Envelope className="size-3.5" />
                        {t('mail:motion.composeToSender', { defaultValue: 'Compose' })}
                      </Button>
                    )}
                  </div>
                )}
              </m.div>
            )}
          </AnimatePresence>,
          document.body,
        )}
    </>
  );
}

export interface ContextMenuItem {
  id: string;
  label: string;
  icon?: ReactNode;
  danger?: boolean;
  disabled?: boolean;
  separatorBefore?: boolean;
  onSelect: () => void;
}

/**
 * 复刻 HeroUI Pro ContextMenu：邮件列表右键菜单，带弹簧动画、视口边界防溢出与 ESC 关闭。
 */
export function FloatingContextMenu({
  position,
  items,
  onClose,
}: {
  position: { x: number; y: number } | null;
  items: ContextMenuItem[];
  onClose: () => void;
}) {
  const reduced = useReducedMotion();
  const menuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!position) return;
    const handleKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    const handlePointer = (e: PointerEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        onClose();
      }
    };
    window.addEventListener('keydown', handleKey);
    window.addEventListener('pointerdown', handlePointer, true);
    window.addEventListener('scroll', onClose, true);
    return () => {
      window.removeEventListener('keydown', handleKey);
      window.removeEventListener('pointerdown', handlePointer, true);
      window.removeEventListener('scroll', onClose, true);
    };
  }, [position, onClose]);

  if (typeof document === 'undefined') return null;

  const menuW = 216;
  const estH = items.length * 34 + 24;
  const left = position ? Math.min(position.x, Math.max(8, window.innerWidth - menuW - 8)) : 0;
  const top = position ? Math.min(position.y, Math.max(8, window.innerHeight - estH - 8)) : 0;

  return createPortal(
    <AnimatePresence>
      {position && items.length > 0 && (
        <m.div
          ref={menuRef}
          role="menu"
          initial={reduced ? { opacity: 0 } : { opacity: 0, scale: 0.94, y: -4 }}
          animate={reduced ? { opacity: 1 } : { opacity: 1, scale: 1, y: 0 }}
          exit={reduced ? { opacity: 0 } : { opacity: 0, scale: 0.94, y: -4 }}
          transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.popover}
          style={{ top, left, transformOrigin: 'top left' }}
          className="bryfo-context-menu fixed z-[99990] min-w-[208px] max-w-[260px] rounded-2xl border border-border bg-overlay p-1.5 text-foreground shadow-overlay"
        >
          {items.map((item) => (
            <div key={item.id}>
              {item.separatorBefore && <div className="my-1 h-px bg-separator" />}
              <button
                type="button"
                role="menuitem"
                disabled={item.disabled}
                onClick={() => {
                  if (item.disabled) return;
                  onClose();
                  item.onSelect();
                }}
                className={cn(
                  'flex w-full items-center gap-2.5 rounded-xl px-2.5 py-1.5 text-left text-xs font-medium transition-colors',
                  item.disabled
                    ? 'cursor-not-allowed text-muted opacity-50'
                    : item.danger
                      ? 'cursor-pointer text-danger hover:bg-danger/10'
                      : 'cursor-pointer text-foreground hover:bg-default/80',
                )}
              >
                {item.icon && (
                  <span className="inline-flex size-3.5 shrink-0 items-center justify-center opacity-80">
                    {item.icon}
                  </span>
                )}
                <span className="truncate">{item.label}</span>
              </button>
            </div>
          ))}
        </m.div>
      )}
    </AnimatePresence>,
    document.body,
  );
}
