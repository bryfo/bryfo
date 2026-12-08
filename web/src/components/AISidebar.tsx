import { useCallback, useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowDown,
  ChevronDown,
  CircleCheck,
  CircleStop,
  Gear,
  PaperPlane,
  Plus,
  Sparkles,
  TrashBin,
  Wrench,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  CloseButton,
  Drawer,
  Label,
  ListBox,
  Select,
  Switch,
  TextArea,
  Tooltip,
} from '@heroui/react';
import { AnimatePresence, useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import { MarkdownContent } from '@/components/ui/MarkdownContent';
import {
  ChatLoaderDots,
  ChatLoaderPulse,
  CollapsibleMotion,
  CopyButton,
  MOTION_SPRING,
  REDUCED_TRANSITION,
  ReasoningBlock,
  TextShimmer,
} from '@/components/ui/MotionPrimitives';
import { api, ApiError, streamAIChat } from '@/lib/api/client';
import { getErrorSeverity, showErrorToast, type ErrorSeverity } from '@/lib/api/errorFeedback';
import type { AIChatMessage } from '@/lib/api/types';
import { cn } from '@/lib/utils';
import { translateErrorCode } from '@/shared/i18n';

const BILLING_UPGRADE_CODES = new Set([
  'INSUFFICIENT_CREDITS',
  'PLAN_UPGRADE_REQUIRED',
  'MODEL_NOT_ALLOWED',
]);

interface AISidebarProps {
  open: boolean;
  embedded?: boolean;
  selectedThreadId: string | null;
  selectedThreadSubject?: string;
  isAdmin: boolean;
  billingEnabled?: boolean;
  onClose: () => void;
  onOpenAISettings: () => void;
  onOpenBYOKSettings?: () => void;
  onOpenBilling?: () => void;
}

interface LiveToolStep {
  id: string;
  name: string;
  preview?: string;
  done: boolean;
}

function useIsDesktop() {
  const [desktop, setDesktop] = useState(() =>
    typeof window !== 'undefined' ? window.matchMedia('(min-width: 1024px)').matches : true,
  );
  useEffect(() => {
    const mq = window.matchMedia('(min-width: 1024px)');
    const handler = (e: MediaQueryListEvent) => setDesktop(e.matches);
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, []);
  return desktop;
}

/**
 * 复刻 HeroUI Pro ChatTool + TreeMotion 高度弹簧折叠卡片（bounce: 0, duration: 0.24）。
 */
function ChatToolCard({
  name,
  preview,
  done,
}: {
  name: string;
  preview?: string;
  done: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const canExpand = Boolean(preview);

  return (
    <div className="overflow-hidden rounded-xl bg-surface-secondary/50 ring-1 ring-inset ring-border/55">
      <button
        type="button"
        disabled={!canExpand}
        aria-expanded={expanded}
        onClick={() => canExpand && setExpanded((v) => !v)}
        className={cn(
          'flex w-full items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11px] transition-colors',
          canExpand ? 'cursor-pointer hover:bg-default/60' : 'cursor-default',
        )}
      >
        <span className="flex min-w-0 items-center gap-1.5 font-mono">
          {done ? (
            <CircleCheck className="size-3.5 shrink-0 text-success" />
          ) : (
            <ChatLoaderPulse />
          )}
          <Wrench className="size-3 shrink-0 text-muted" />
          <span className={cn('truncate', done && 'text-foreground')}>
            {done ? name : <TextShimmer className="font-medium text-foreground">{name}</TextShimmer>}
          </span>
        </span>
        {canExpand && (
          <ChevronDown
            className={cn(
              'size-3 shrink-0 text-muted transition-transform duration-200',
              expanded && 'rotate-180',
            )}
          />
        )}
      </button>
      <CollapsibleMotion isOpen={expanded && Boolean(preview)}>
        <pre className="max-h-32 overflow-auto border-t border-border/50 px-2.5 py-2 font-mono text-[11px] whitespace-pre-wrap text-muted">
          {preview}
        </pre>
      </CollapsibleMotion>
    </div>
  );
}

interface ToolGroupStep {
  key: string;
  name: string;
  preview?: string;
  done: boolean;
}

function summarizeToolNames(names: string[]): string {
  const counts = new Map<string, number>();
  const order: string[] = [];
  for (const name of names) {
    if (!counts.has(name)) {
      order.push(name);
    }
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  const parts = order.slice(0, 3).map((name) => {
    const n = counts.get(name) ?? 1;
    return n > 1 ? `${name} ×${n}` : name;
  });
  if (order.length > 3) {
    parts.push('…');
  }
  return parts.join(', ');
}

function ChatToolGroup({ steps }: { steps: ToolGroupStep[] }) {
  const { t } = useTranslation(['mail']);

  if (steps.length === 0) return null;
  if (steps.length === 1) {
    const only = steps[0];
    return <ChatToolCard name={only.name} preview={only.preview} done={only.done} />;
  }

  const doneCount = steps.filter((s) => s.done).length;
  const allDone = doneCount === steps.length;
  const summary = summarizeToolNames(steps.map((s) => s.name));

  return (
    <ReasoningBlock
      status={allDone ? 'complete' : 'streaming'}
      streamingLabel={t('mail:ai.toolsRunningSummary', { done: doneCount, total: steps.length })}
      completeLabel={t('mail:ai.toolsGroupSummary', { count: steps.length, summary })}
      autoExpand={!allDone}
      collapseDelay={900}
    >
      {steps.map((step) => (
        <ChatToolCard key={step.key} name={step.name} preview={step.preview} done={step.done} />
      ))}
    </ReasoningBlock>
  );
}

function AISidebarContent({
  open,
  selectedThreadId,
  selectedThreadSubject,
  isAdmin,
  billingEnabled = true,
  onClose,
  onOpenAISettings,
  onOpenBYOKSettings,
  onOpenBilling,
}: AISidebarProps) {
  const { t } = useTranslation(['mail', 'common']);
  const reduced = useReducedMotion();
  const qc = useQueryClient();
  const [activeConvId, setActiveConvId] = useState<string | null>(null);
  const [includeContext, setIncludeContext] = useState(true);
  const [input, setInput] = useState('');
  const [streaming, setStreaming] = useState(false);
  const [liveUserMsg, setLiveUserMsg] = useState<string | null>(null);
  const [liveAssistantText, setLiveAssistantText] = useState('');
  const [liveTools, setLiveTools] = useState<LiveToolStep[]>([]);
  const [error, setError] = useState<{
    message: string;
    code?: string;
    status: ErrorSeverity;
  } | null>(null);
  const [atBottom, setAtBottom] = useState(true);
  const [deleteChatConfirmOpen, setDeleteChatConfirmOpen] = useState(false);
  const [deletingChat, setDeletingChat] = useState(false);
  const scrollRef = useRef<HTMLDivElement>(null);
  const bottomRef = useRef<HTMLDivElement>(null);

  const statusQuery = useQuery({
    queryKey: ['ai', 'status'],
    queryFn: api.aiStatus,
    enabled: open,
  });

  const convsQuery = useQuery({
    queryKey: ['ai', 'conversations'],
    queryFn: api.listConversations,
    enabled: open,
  });

  const convDetailQuery = useQuery({
    queryKey: ['ai', 'conversation', activeConvId],
    queryFn: () => api.getConversation(activeConvId!),
    enabled: open && !!activeConvId,
  });

  const conversations = convsQuery.data?.conversations ?? [];
  const messages: AIChatMessage[] = convDetailQuery.data?.messages ?? [];

  useEffect(() => {
    if (!activeConvId && conversations.length > 0) {
      setActiveConvId(conversations[0].id);
    }
  }, [activeConvId, conversations]);

  const handleScroll = useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
    setAtBottom(distance < 48);
  }, []);

  const scrollToBottom = useCallback(
    (smooth = true) => {
      bottomRef.current?.scrollIntoView({ behavior: smooth && !reduced ? 'smooth' : 'auto' });
      setAtBottom(true);
    },
    [reduced],
  );

  // 自动吸底（仅在用户原本处于底部时跟随流式输出，往上翻阅时不抢滚动条）
  useEffect(() => {
    if (atBottom) {
      bottomRef.current?.scrollIntoView({ behavior: streaming || reduced ? 'auto' : 'smooth' });
    }
  }, [messages.length, liveAssistantText, liveTools.length, atBottom, streaming, reduced]);

  const rawQuickPrompts = t('mail:ai.quickPrompts', { returnObjects: true });
  const quickPrompts = Array.isArray(rawQuickPrompts) ? (rawQuickPrompts as string[]) : [];
  const abortControllerRef = useRef<AbortController | null>(null);

  useEffect(() => {
    return () => {
      abortControllerRef.current?.abort();
    };
  }, []);

  function handleStopStreaming() {
    abortControllerRef.current?.abort();
    abortControllerRef.current = null;
  }

  async function ensureConversation(): Promise<string> {
    if (activeConvId) return activeConvId;
    const res = await api.createConversation(
      t('mail:ai.newChatTitle'),
      includeContext && selectedThreadId ? selectedThreadId : undefined,
    );
    setActiveConvId(res.conversation.id);
    await qc.invalidateQueries({ queryKey: ['ai', 'conversations'] });
    return res.conversation.id;
  }

  async function handleNewChat() {
    handleStopStreaming();
    setError(null);
    try {
      const res = await api.createConversation(
        t('mail:ai.newChatTitle'),
        includeContext && selectedThreadId ? selectedThreadId : undefined,
      );
      setActiveConvId(res.conversation.id);
      await qc.invalidateQueries({ queryKey: ['ai', 'conversations'] });
    } catch (err) {
      showErrorToast(err);
    }
  }

  async function handleDeleteChatConfirmed() {
    if (!activeConvId) return;
    handleStopStreaming();
    setDeletingChat(true);
    try {
      await api.deleteConversation(activeConvId);
      setActiveConvId(null);
      setDeleteChatConfirmOpen(false);
      await qc.invalidateQueries({ queryKey: ['ai', 'conversations'] });
    } catch (err) {
      showErrorToast(err, t('mail:ai.deleteChatFailed'));
    } finally {
      setDeletingChat(false);
    }
  }

  async function handleSend(promptText?: string) {
    const text = (promptText ?? input).trim();
    if (!text || streaming) return;
    setError(null);
    setInput('');
    setStreaming(true);
    setAtBottom(true);
    setLiveUserMsg(text);
    setLiveAssistantText('');
    setLiveTools([]);

    const controller = new AbortController();
    abortControllerRef.current = controller;

    try {
      const convId = await ensureConversation();
      await streamAIChat(
        convId,
        {
          content: text,
          context_thread_id: includeContext && selectedThreadId ? selectedThreadId : undefined,
        },
        (event, data) => {
          if (event === 'delta' && typeof data.text === 'string') {
            setLiveAssistantText((prev) => prev + data.text);
          } else if (event === 'tool_call') {
            setLiveTools((prev) => [
              ...prev,
              { id: String(data.id ?? prev.length), name: String(data.name ?? 'tool'), done: false },
            ]);
          } else if (event === 'tool_result') {
            const id = String(data.id ?? '');
            const preview = typeof data.preview === 'string' ? data.preview : '';
            setLiveTools((prev) =>
              prev.map((t) => (t.id === id ? { ...t, preview, done: true } : t)),
            );
          } else if (event === 'error' && typeof data.error === 'string') {
            const code = typeof data.code === 'string' ? data.code : undefined;
            const localizedMessage = code ? translateErrorCode(code, data.error) : data.error;
            const status = code
              ? getErrorSeverity(new ApiError(code === 'INSUFFICIENT_CREDITS' ? 402 : 403, localizedMessage, code))
              : 'danger';
            setError({ message: localizedMessage, code, status });
          }
        },
        controller.signal,
      );
      await qc.invalidateQueries({ queryKey: ['ai', 'conversation', convId] });
      await qc.invalidateQueries({ queryKey: ['ai', 'conversations'] });
    } catch (err) {
      if (
        controller.signal.aborted ||
        (err instanceof DOMException && err.name === 'AbortError')
      ) {
        if (activeConvId) {
          void qc.invalidateQueries({ queryKey: ['ai', 'conversation', activeConvId] });
        }
        return;
      }
      const code =
        err instanceof ApiError
          ? err.code || (err.status === 402 ? 'INSUFFICIENT_CREDITS' : undefined)
          : undefined;
      setError({
        message: err instanceof Error ? err.message : t('mail:ai.chatFailed'),
        code,
        status: getErrorSeverity(err),
      });
    } finally {
      if (abortControllerRef.current === controller) {
        abortControllerRef.current = null;
      }
      setStreaming(false);
      setLiveUserMsg(null);
      setLiveAssistantText('');
      setLiveTools([]);
    }
  }

  const aiConfigured = statusQuery.data?.configured ?? false;

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      {/* 顶部栏 */}
      <div className="flex items-center justify-between gap-2 border-b border-border/60 px-3.5 py-2.5">
        <div className="flex min-w-0 items-center gap-2.5">
          <div className="flex size-7 shrink-0 items-center justify-center rounded-xl bg-accent/12 text-accent">
            <Sparkles className="size-3.5" />
          </div>
          <div className="min-w-0">
            <div className="truncate text-sm leading-tight font-semibold text-foreground">{t('mail:ai.title')}</div>
            <div className="truncate font-mono text-[11px] leading-tight text-muted">
              {statusQuery.data?.chat_model || t('mail:ai.unconfiguredModel')}
            </div>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <Tooltip delay={400}>
            <Tooltip.Trigger>
              <Button isIconOnly size="sm" variant="ghost" aria-label={t('mail:ai.newChat')} onPress={() => void handleNewChat()}>
                <Plus className="size-4" />
              </Button>
            </Tooltip.Trigger>
            <Tooltip.Content><p className="text-xs">{t('mail:ai.newChat')}</p></Tooltip.Content>
          </Tooltip>
          {activeConvId && (
            <Tooltip delay={400}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('mail:ai.deleteChat')}
                  className="text-muted hover:text-danger"
                  onPress={() => setDeleteChatConfirmOpen(true)}
                >
                  <TrashBin className="size-4" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content><p className="text-xs">{t('mail:ai.deleteChat')}</p></Tooltip.Content>
            </Tooltip>
          )}
          <CloseButton onPress={onClose} />
        </div>
      </div>

      {/* 历史会话切换 */}
      {conversations.length > 0 && (
        <div className="border-b border-border/45 bg-default/20 px-3 py-1.5">
          <Select
            fullWidth
            aria-label={t('mail:ai.switchChat')}
            variant="secondary"
            value={activeConvId}
            onChange={(k) => {
              handleStopStreaming();
              setActiveConvId(k ? String(k) : null);
            }}
          >
            <Select.Trigger className="h-7 text-xs">
              <Select.Value className="truncate" />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {conversations.map((c) => (
                  <ListBox.Item key={c.id} id={c.id} textValue={c.title}>
                    <Label>{c.title}</Label>
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>
        </div>
      )}

      {/* 未配置提示 */}
      {statusQuery.isSuccess && !aiConfigured && (
        <div className="p-3">
          <Alert status="warning">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>{t('mail:ai.unconfiguredTitle')}</Alert.Title>
              <Alert.Description>
                {t('mail:ai.unconfiguredDesc')}
              </Alert.Description>
              <div className="mt-2">
                {isAdmin ? (
                  <Button size="sm" variant="secondary" onPress={onOpenAISettings}>
                    <Gear className="size-3.5" />
                    {t('mail:ai.configureAiBtn')}
                  </Button>
                ) : (
                  <Button
                    size="sm"
                    variant="secondary"
                    onPress={onOpenBYOKSettings ?? onOpenAISettings}
                  >
                    <Gear className="size-3.5" />
                    {t('mail:ai.configureByokBtn', {
                      defaultValue: 'Configure Personal AI (BYOK)',
                    })}
                  </Button>
                )}
              </div>
            </Alert.Content>
          </Alert>
        </div>
      )}

      {/* 消息流（带上下羽化渐变遮罩 + 自动吸底 + 弹簧回到底部按钮） */}
      <div className="relative min-h-0 flex-1">
        <div
          ref={scrollRef}
          onScroll={handleScroll}
          className="bryfo-chat-scroll-mask h-full overflow-y-auto px-3.5 py-3"
        >
          <div className="space-y-3 pb-2">
            {messages.length === 0 && !liveUserMsg && (
              <div className="space-y-3 py-6">
                <div className="flex flex-col items-center gap-1.5 text-center">
                  <div className="flex size-11 items-center justify-center rounded-2xl bg-default/70 text-accent">
                    <Sparkles className="size-5" />
                  </div>
                  <p className="text-sm font-medium text-foreground">{t('mail:ai.emptyTitle')}</p>
                  <p className="max-w-[240px] text-xs text-muted">
                    {t('mail:ai.emptyDesc')}
                  </p>
                </div>
                <div className="space-y-1.5 pt-2">
                  {quickPrompts.map((p) => (
                    <m.button
                      key={p}
                      type="button"
                      whileTap={reduced ? undefined : { scale: 0.98 }}
                      transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
                      disabled={!aiConfigured || streaming}
                      onClick={() => void handleSend(p)}
                      className="w-full cursor-pointer rounded-2xl bg-surface-secondary/55 px-3 py-2.5 text-left text-xs text-foreground ring-1 ring-inset ring-border/60 transition-colors hover:bg-default/65 hover:ring-accent/55 disabled:cursor-not-allowed disabled:opacity-40"
                    >
                      {p}
                    </m.button>
                  ))}
                </div>
              </div>
            )}

            {messages.map((msg) => (
              <m.div
                key={msg.id}
                initial={reduced ? { opacity: 0 } : { opacity: 0, y: 6 }}
                animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
                transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
                className="group space-y-1.5"
              >
                {msg.tool_calls && msg.tool_calls.length > 0 && (
                  <div className="mr-3">
                    <ChatToolGroup
                      steps={msg.tool_calls.map((tc, idx) => ({
                        key: `${tc.name}-${idx}`,
                        name: tc.name,
                        preview: tc.result,
                        done: true,
                      }))}
                    />
                  </div>
                )}
                <div
                  className={cn(
                    'rounded-2xl px-3.5 py-2.5 text-xs leading-relaxed',
                    msg.role === 'user'
                      ? 'ml-8 bg-accent text-accent-foreground'
                      : 'mr-2 bg-surface-secondary/55 text-foreground ring-1 ring-inset ring-border/55',
                  )}
                >
                  {msg.role === 'user' ? (
                    <div className="whitespace-pre-wrap break-words">{msg.content}</div>
                  ) : (
                    <MarkdownContent content={msg.content} compact />
                  )}
                </div>
                {msg.role === 'assistant' && msg.content && (
                  <div className="flex items-center gap-1 pl-1 opacity-70 transition-opacity group-hover:opacity-100">
                    <CopyButton
                      text={msg.content}
                      label={t('mail:ai.copyReply')}
                      copiedLabel={t('common:copied')}
                      className="size-6"
                    />
                  </div>
                )}
              </m.div>
            ))}

            {liveUserMsg && (
              <m.div
                initial={reduced ? { opacity: 0 } : { opacity: 0, y: 6 }}
                animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
                transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
                className="ml-8 rounded-2xl bg-accent px-3.5 py-2.5 text-xs leading-relaxed text-accent-foreground"
              >
                {liveUserMsg}
              </m.div>
            )}

            {streaming && (
              <div className="mr-2 space-y-2">
                {liveTools.length > 0 && (
                  <ChatToolGroup
                    steps={liveTools.map((step) => ({
                      key: step.id,
                      name: step.name,
                      preview: step.preview,
                      done: step.done,
                    }))}
                  />
                )}
                <div className="rounded-2xl bg-surface-secondary/55 px-3.5 py-2.5 text-xs ring-1 ring-inset ring-border/55">
                  {liveAssistantText ? (
                    <div className="space-y-2">
                      <MarkdownContent content={liveAssistantText} compact />
                      <div className="flex items-center gap-2 text-[11px] font-medium text-foreground">
                        <ChatLoaderDots />
                        <TextShimmer>{t('mail:ai.thinking')}</TextShimmer>
                      </div>
                    </div>
                  ) : (
                    <div className="flex items-center gap-2 text-xs font-medium text-foreground">
                      <ChatLoaderDots label={t('mail:ai.thinking')} />
                      <TextShimmer>{t('mail:ai.thinking')}</TextShimmer>
                    </div>
                  )}
                </div>
              </div>
            )}

            {error && (
              <Alert status={error.status}>
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>{error.message}</Alert.Description>
                  {error.code && BILLING_UPGRADE_CODES.has(error.code) && (
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {billingEnabled && (
                        <Button
                          size="sm"
                          variant="primary"
                          onPress={() => {
                            if (onOpenBilling) {
                              onOpenBilling();
                            } else {
                              window.location.assign('/billing');
                            }
                          }}
                        >
                          {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                        </Button>
                      )}
                      <Button
                        size="sm"
                        variant="secondary"
                        onPress={onOpenBYOKSettings ?? onOpenAISettings}
                      >
                        {t('mail:ai.byokCta')}
                      </Button>
                    </div>
                  )}
                </Alert.Content>
              </Alert>
            )}
            <div ref={bottomRef} className="h-px w-full shrink-0" />
          </div>
        </div>

        {/* 悬浮回到底部按钮（复刻 HeroUI Pro ChatConversation ScrollButton） */}
        <AnimatePresence>
          {!atBottom && (messages.length > 0 || streaming) && (
            <m.div
              initial={reduced ? { opacity: 0 } : { opacity: 0, y: 8, scale: 0.9 }}
              animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0, scale: 1 }}
              exit={reduced ? { opacity: 0 } : { opacity: 0, y: 8, scale: 0.9 }}
              transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
              className="pointer-events-none absolute inset-x-0 bottom-3 z-10 flex justify-center"
            >
              <Button
                size="sm"
                variant="secondary"
                aria-label={t('mail:ai.scrollBottom')}
                className="pointer-events-auto h-7 gap-1 rounded-full border border-border bg-surface/95 px-2.5 text-[11px] shadow-surface backdrop-blur-md"
                onPress={() => scrollToBottom(true)}
              >
                <ArrowDown className="size-3" />
                {t('mail:ai.scrollBottom')}
              </Button>
            </m.div>
          )}
        </AnimatePresence>
      </div>

      {/* 输入区 */}
      <div className="space-y-1.5 border-t border-border/55 p-2.5">
        {selectedThreadId && (
          <Switch size="sm" isSelected={includeContext} onChange={setIncludeContext}>
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <Label className="max-w-[270px] truncate text-xs text-muted">
                {t('mail:ai.includeContext', {
                  subject: selectedThreadSubject || t('mail:ai.noSubject'),
                })}
              </Label>
          
            </Switch.Content>
          </Switch>
        )}
        <div className="flex items-end gap-2">
          <TextArea
            rows={2}
            variant="secondary"
            value={input}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => {
              if (
                e.key === 'Enter' &&
                !e.shiftKey &&
                !e.nativeEvent.isComposing &&
                e.keyCode !== 229
              ) {
                e.preventDefault();
                void handleSend();
              }
            }}
            placeholder={t('mail:ai.inputPlaceholder')}
            className="min-w-0 flex-1 resize-none text-xs"
          />
          {streaming ? (
            <Button
              isIconOnly
              size="md"
              variant="danger-soft"
              aria-label={t('mail:ai.stopGenerating', { defaultValue: 'Stop generating' })}
              className="shrink-0"
              onPress={handleStopStreaming}
            >
              <CircleStop className="size-4" />
            </Button>
          ) : (
            <Button
              isIconOnly
              size="md"
              variant="primary"
              aria-label={t('mail:ai.send')}
              isDisabled={!input.trim()}
              className="shrink-0"
              onPress={() => void handleSend()}
            >
              <PaperPlane className="size-4" />
            </Button>
          )}
        </div>
      </div>

      <AlertDialog.Backdrop
        isOpen={deleteChatConfirmOpen}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !deletingChat) setDeleteChatConfirmOpen(false);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('mail:ai.deleteChatTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {t('mail:ai.deleteChatDesc')}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={deletingChat}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deletingChat}
                onPress={() => void handleDeleteChatConfirmed()}
              >
                {t('common:delete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}

export function AISidebar(props: AISidebarProps) {
  const { t } = useTranslation(['mail']);
  const reduced = useReducedMotion();
  const isDesktop = useIsDesktop();

  if (!isDesktop) {
    return (
      <Drawer.Backdrop isOpen={props.open} variant="opaque" onOpenChange={(o) => !o && props.onClose()}>
        <Drawer.Content placement="right">
          <Drawer.Dialog
            aria-label={t('mail:ai.title')}
            className="w-full max-w-[100vw] p-0 sm:w-[420px] sm:max-w-[420px]"
            style={{ touchAction: 'pan-y' }}
          >
            <AISidebarContent {...props} />
          </Drawer.Dialog>
        </Drawer.Content>
      </Drawer.Backdrop>
    );
  }

  // 嵌入可拖拽分栏时直接充满 Panel 宽度
  if (props.embedded) {
    return (
      <m.div
        initial={reduced ? { opacity: 0 } : { opacity: 0, x: 16 }}
        animate={reduced ? { opacity: 1 } : { opacity: 1, x: 0 }}
        transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.standard}
        className="h-full w-full py-3 pr-3 pl-1"
      >
        <div className="bryfo-glass-pane flex h-full w-full flex-col overflow-hidden rounded-2xl bg-surface shadow-surface">
          <AISidebarContent {...props} />
        </div>
      </m.div>
    );
  }

  return (
    <m.aside
      initial={false}
      animate={{
        width: props.open ? 372 : 0,
        opacity: props.open ? 1 : 0,
      }}
      transition={reduced ? REDUCED_TRANSITION : { duration: 0.3, ease: [0.23, 1, 0.32, 1] }}
      className="hidden h-full shrink-0 overflow-hidden bg-background lg:block"
    >
      <div className="h-full w-[372px] py-3 pr-3 pl-0.5">
        <div className="bryfo-glass-pane flex h-full w-full flex-col overflow-hidden rounded-2xl bg-surface shadow-surface">
          {props.open && <AISidebarContent {...props} />}
        </div>
      </div>
    </m.aside>
  );
}
