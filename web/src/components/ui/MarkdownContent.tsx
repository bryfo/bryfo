import { isValidElement, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { CopyButton } from '@/components/ui/MotionPrimitives';
import { cn } from '@/lib/utils';

function extractCodeText(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(extractCodeText).join('');
  if (isValidElement<{ children?: ReactNode }>(node)) {
    return extractCodeText(node.props.children);
  }
  return '';
}

function extractLanguage(node: ReactNode): string {
  if (isValidElement<{ className?: string }>(node) && typeof node.props.className === 'string') {
    const match = /language-([\w-]+)/.exec(node.props.className);
    if (match) return match[1];
  }
  return '';
}

function isSafeMarkdownHref(href?: string): boolean {
  if (!href) return false;
  const trimmed = href.trim();
  if (!trimmed) return false;
  if (trimmed.startsWith('#') || (trimmed.startsWith('/') && !trimmed.startsWith('//'))) return true;
  return /^(?:https?:|mailto:|tel:)/i.test(trimmed);
}

/**
 * 统一 Markdown 渲染器（复刻 HeroUI Pro Markdown + CodeBlock 视觉与一键复制微动效）：
 * 用于 AI 会话摘要卡与 AI 助手流式回复，完整支持标题、加粗、列表、引用、表格与带语言栏代码块。
 */
export function MarkdownContent({
  content,
  className,
  compact = false,
}: {
  content: string;
  className?: string;
  compact?: boolean;
}) {
  const { t } = useTranslation('mail', { useSuspense: false });
  const copyCodeLabel = t('editor.copyCode', { defaultValue: 'Copy code' });

  return (
    <div className={cn('bryfo-markdown', compact && 'bryfo-markdown--compact', className)}>
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          a: ({ href, children }) =>
            isSafeMarkdownHref(href) ? (
              <a href={href} target="_blank" rel="noopener noreferrer">
                {children}
              </a>
            ) : (
              <span>{children}</span>
            ),
          pre: ({ children }) => {
            const rawCode = extractCodeText(children).replace(/\n$/, '');
            const lang = extractLanguage(children);
            return (
              <div className="bryfo-code-block group my-2.5 overflow-hidden rounded-xl border border-border bg-surface-secondary">
                <div className="flex items-center justify-between border-b border-border/70 bg-default/50 px-3 py-1.5">
                  <span className="font-mono text-[11px] font-medium uppercase tracking-wide text-muted">
                    {lang || 'code'}
                  </span>
                  <CopyButton text={rawCode} label={copyCodeLabel} className="size-6" />
                </div>
                <pre className="m-0 overflow-x-auto bg-transparent p-3 font-mono text-xs leading-relaxed">
                  {children}
                </pre>
              </div>
            );
          },
        }}
      >
        {content}
      </ReactMarkdown>
    </div>
  );
}
