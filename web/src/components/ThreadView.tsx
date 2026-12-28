import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Archive,
  ArrowDownToLine,
  ArrowLeft,
  ArrowRight,
  ArrowRotateLeft,
  ArrowShapeTurnUpLeft,
  ArrowShapeTurnUpRight,
  ArrowUpRightFromSquare,
  ArrowUturnCcwLeft,
  At,
  ChevronDown,
  ChevronLeft,
  Clock,
  ClockArrowRotateLeft,
  Comment,
  Copy,
  CopyCheck,
  Ellipsis,
  EnvelopeOpen,
  Eye,
  FileCode,
  LayoutSideContentLeft,
  MagicWand,
  Moon,
  Paperclip,
  PaperPlane,
  PencilToLine,
  Picture,
  Pin,
  Plus,
  Printer,
  Shield,
  ShieldCheck,
  ShieldExclamation,
  Sparkles,
  SquareExclamation,
  Star,
  StarFill,
  Sun,
  Tag,
  TrashBin,
  Tray,
  TriangleExclamation,
  Xmark,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  CloseButton,
  Dropdown,
  Input,
  Label as HeroLabel,
  ListBox,
  Modal,
  ScrollShadow,
  Select,
  Separator,
  Spinner,
  Surface,
  TextField,
  toast,
  Tooltip,
} from '@heroui/react';
import { AnimatePresence, useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import { api, ApiError } from '@/lib/api/client';
import { getErrorSeverity, showErrorToast } from '@/lib/api/errorFeedback';
import { mailUxApi } from '@/lib/api/mailUx';
import type {
  AttachmentMeta,
  Draft,
  Label,
  MailAccount,
  MessageAuthResults,
  MessageDetail,
  Note,
  SendEmailResponse,
  Template,
  ThreadDetail,
  UnsubscribeResult,
  UploadedBlob,
} from '@/lib/api/types';
import {
  detectLinkPhishing,
  escapeHtml,
  isSenderTrusted,
  plainTextToHtml,
  processMailHtml,
  sanitizeQuotedMailHtml,
  type LinkPhishingCheck,
} from '@/lib/mailPrivacy';
import { useAppTheme } from '@/lib/theme';
import { cn, formatBytes, formatFullTime } from '@/lib/utils';
import { MarkdownContent } from '@/components/ui/MarkdownContent';
import {
  CopyButton,
  HoldConfirmButton,
  MOTION_SPRING,
  REDUCED_TRANSITION,
  SenderHoverCard,
} from '@/components/ui/MotionPrimitives';
import { isPreviewableAttachment } from '@/lib/attachmentPreview';
import { extractEmailAddress, parseAddressInput } from './AddressChipInput';
import { ErrorBoundary } from './ErrorBoundary';
import { SenderAvatar } from './SenderAvatar';

const RichEditor = lazy(() =>
  import('./RichEditor').then((mod) => ({ default: mod.RichEditor })),
);
const AttachmentPreviewModal = lazy(() =>
  import('./AttachmentPreviewModal').then((mod) => ({ default: mod.AttachmentPreviewModal })),
);
const CalendarInviteCard = lazy(() =>
  import('./CalendarInviteCard').then((mod) => ({ default: mod.CalendarInviteCard })),
);

export interface ComposePrefill {
  draft_id?: string;
  account_id?: string;
  from_alias?: string;
  thread_id?: string;
  in_reply_to?: string;
  references?: string[];
  to?: string[];
  cc?: string[];
  bcc?: string[];
  subject?: string;
  body_html?: string;
  body_text?: string;
  quoted_html?: string;
  quoted_text?: string;
  attachments?: UploadedBlob[];
}

type ReplyMode = 'reply' | 'reply_all' | 'forward';

const THREAD_UPGRADE_CODES = new Set([
  'INSUFFICIENT_CREDITS',
  'BACKFILL_QUOTA_EXCEEDED',
  'PLAN_UPGRADE_REQUIRED',
  'MODEL_NOT_ALLOWED',
  'DAILY_SEND_LIMIT_EXCEEDED',
  'RECIPIENT_LIMIT_EXCEEDED',
]);

interface InlineReplySnapshot {
  replyOpen: boolean;
  replyMode: ReplyMode;
  replyTargetMsgId: string | null;
  replyToRaw: string;
  replyCcRaw: string;
  replyBccRaw: string;
  replyShowCcBcc: boolean;
  replySubject: string;
  replyFromAlias: string;
  replyHTML: string;
  replyText: string;
  replyAttachments: UploadedBlob[];
  carriedOrigAttIds: string[];
  updatedAt: number;
}

const inlineReplyMemoryCache = new Map<string, InlineReplySnapshot>();
const INLINE_REPLY_STORAGE_PREFIX = 'bryfo:inline-reply:';

function loadInlineReplySnapshot(tid: string): InlineReplySnapshot | null {
  const mem = inlineReplyMemoryCache.get(tid);
  if (mem) return mem;
  if (typeof window === 'undefined') return null;
  try {
    const raw = window.sessionStorage.getItem(`${INLINE_REPLY_STORAGE_PREFIX}${tid}`);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as InlineReplySnapshot;
    if (parsed && typeof parsed === 'object') {
      inlineReplyMemoryCache.set(tid, parsed);
      return parsed;
    }
  } catch {
    // ignore storage errors
  }
  return null;
}

function saveInlineReplySnapshot(tid: string, snap: InlineReplySnapshot | null) {
  if (!tid) return;
  if (!snap || !snap.replyOpen) {
    inlineReplyMemoryCache.delete(tid);
    if (typeof window !== 'undefined') {
      try {
        window.sessionStorage.removeItem(`${INLINE_REPLY_STORAGE_PREFIX}${tid}`);
      } catch {
        // ignore
      }
    }
    return;
  }
  inlineReplyMemoryCache.set(tid, snap);
  if (typeof window !== 'undefined') {
    try {
      window.sessionStorage.setItem(`${INLINE_REPLY_STORAGE_PREFIX}${tid}`, JSON.stringify(snap));
    } catch {
      // ignore quota errors
    }
  }
}

interface ThreadViewProps {
  detail: ThreadDetail | null;
  loading: boolean;
  accounts?: MailAccount[];
  labels: Label[];
  templates: Template[];
  drafts?: Draft[];
  billingEnabled?: boolean;
  backfillQuotaError?: string | null;
  onDismissBackfillQuotaError?: () => void;
  onOpenBilling?: () => void;
  desktopSidebarOpen: boolean;
  dismissOverlaysSignal?: number;
  threadIndex?: number;
  threadTotal?: number;
  onSelectPrevThread?: () => void;
  onSelectNextThread?: () => void;
  onFilterBySender?: (email: string) => void;
  onToggleSidebar: () => void;
  onBack?: () => void;
  onAction: (action: string) => void;
  onPermanentDelete?: (threadId: string) => Promise<void>;
  onSnooze: (threadId: string, until: string | null) => Promise<void>;
  onSetFollowup?: (threadId: string, followupAt: string | null) => Promise<void>;
  onToggleLabel: (threadId: string, labelId: string, hasLabel: boolean) => Promise<void>;
  onAskAI: () => void;
  onOpenComposePrefill?: (prefill: ComposePrefill) => void;
  onOpenDraft?: (draft: Draft) => void;
  onReplySend: (payload: {
    account_id: string;
    from_alias?: string;
    to: string[];
    cc?: string[];
    bcc?: string[];
    subject: string;
    body_html: string;
    body_text: string;
    in_reply_to?: string;
    references?: string[];
    attachment_ids?: string[];
    draft_id?: string;
    undo_seconds?: number;
  }) => Promise<SendEmailResponse | void>;
}

interface SandboxedMailBodyProps {
  html: string;
  lightPaper: boolean;
  theme: 'light' | 'dark';
  senderTrusted?: boolean;
  lazy?: boolean;
  onSuspiciousLink: (check: LinkPhishingCheck) => void;
  onMailtoClick?: (mailtoUri: string) => void;
}

function SandboxedMailBody({
  html,
  lightPaper,
  theme,
  senderTrusted = false,
  lazy = false,
  onSuspiciousLink,
  onMailtoClick,
}: SandboxedMailBodyProps) {
  const iframeRef = useRef<HTMLIFrameElement>(null);
  const cleanupRef = useRef<(() => void) | null>(null);
  const senderTrustedRef = useRef(senderTrusted);
  senderTrustedRef.current = senderTrusted;
  const onSuspiciousRef = useRef(onSuspiciousLink);
  onSuspiciousRef.current = onSuspiciousLink;
  const onMailtoRef = useRef(onMailtoClick);
  onMailtoRef.current = onMailtoClick;

  const [height, setHeight] = useState(260);
  const isLightEffective = lightPaper || theme === 'light';

  const srcDoc = useMemo(
    () => `<!doctype html>
<html>
<head>
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src 'self' data: blob:; style-src 'unsafe-inline'; font-src 'self' data:; media-src 'self' data: blob:; form-action 'none'; script-src 'none'; object-src 'none'; base-uri 'none';" />
<meta charset="utf-8" />
<meta name="color-scheme" content="${isLightEffective ? 'light' : 'dark'}" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<base target="_blank" rel="noopener noreferrer" />
<style>
  html {
    margin: 0;
    padding: 0;
    height: auto !important;
    min-height: 0 !important;
    max-width: 100%;
    overflow-x: auto;
    overflow-y: hidden;
    color-scheme: ${isLightEffective ? 'light' : 'dark'};
    background: ${lightPaper ? '#ffffff' : 'transparent'};
  }
  body {
    margin: 0;
    padding: ${lightPaper ? '16px 16px 24px 16px' : '4px 0 20px 0'};
    height: auto !important;
    min-height: 0 !important;
    max-width: 100%;
    box-sizing: border-box;
    background: ${lightPaper ? '#ffffff' : 'transparent'};
    color: ${isLightEffective ? '#18181b' : '#e4e4e7'};
    font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Noto Sans SC", sans-serif;
    font-size: 14px;
    line-height: 1.65;
    word-break: break-word;
    overflow-wrap: anywhere;
    overflow-x: auto;
  }
  .bryfo-mail-root {
    max-width: 100%;
    overflow-x: auto;
    -webkit-overflow-scrolling: touch;
  }
  a { color: ${isLightEffective ? '#2563eb' : '#60a5fa'}; }
  img { max-width: 100%; height: auto; }
  table { max-width: 100%; }
  img[data-bryfo-blocked-img="1"] {
    display: inline-block !important;
    width: 44px !important;
    height: 32px !important;
    max-width: 44px !important;
    max-height: 32px !important;
    object-fit: contain !important;
    border: 1.5px dashed ${isLightEffective ? '#71717a' : '#a1a1aa'} !important;
    border-radius: 6px;
    background: ${isLightEffective ? '#f4f4f6' : '#27272a'} !important;
    vertical-align: middle;
    opacity: 1 !important;
  }
  blockquote { border-left: 2px solid rgba(128,128,128,0.35); margin: 8px 0; padding-left: 12px; opacity: 0.85; }
  pre, code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; max-width: 100%; overflow-x: auto; }
</style>
</head>
<body><div class="bryfo-mail-root">${html}</div><style data-bryfo-guard="1">img[data-bryfo-blocked-img="1"],body img[data-bryfo-blocked-img="1"],.bryfo-mail-root img[data-bryfo-blocked-img="1"]{display:inline-block!important;width:44px!important;height:32px!important;max-width:44px!important;max-height:32px!important;min-width:0!important;min-height:0!important;object-fit:contain!important;}</style></body>
</html>`,
    [html, lightPaper, isLightEffective],
  );

  useEffect(() => {
    setHeight(260);
    return () => {
      cleanupRef.current?.();
      cleanupRef.current = null;
    };
  }, [srcDoc]);

  const handleLoad = useCallback(() => {
    cleanupRef.current?.();
    cleanupRef.current = null;

    const iframe = iframeRef.current;
    const doc = iframe?.contentDocument;
    if (!iframe || !doc?.body || !doc?.documentElement) {
      return;
    }

    const measure = () => {
      const d = iframeRef.current?.contentDocument;
      if (!d?.body || !d?.documentElement) return;
      const rootEl = d.querySelector('.bryfo-mail-root') as HTMLElement | null;

      // 窄屏（手机端）自动按比例缩放固定宽度的营销 HTML 表格（如 600px Steam 模板），避免裁掉右半边
      if (rootEl && iframeRef.current) {
        rootEl.style.zoom = '';
        const availW = Math.max(240, d.documentElement.clientWidth - 4);
        const contentW = rootEl.scrollWidth;
        if (availW < 580 && contentW > availW + 8) {
          const scale = Math.max(0.52, Math.min(1, availW / contentW));
          rootEl.style.zoom = String(Number(scale.toFixed(3)));
        }
      }

      const bodyScrollH = d.body.scrollHeight;
      const docScrollH = d.documentElement.scrollHeight;
      const rootScrollH = rootEl ? rootEl.scrollHeight : 0;
      const intrinsicH = Math.max(bodyScrollH, rootScrollH, d.documentElement.offsetHeight);

      setHeight((prev) => {
        if (intrinsicH > 0 && intrinsicH < prev - 8 && docScrollH <= prev) {
          return Math.max(120, Math.ceil(intrinsicH));
        }
        const next = Math.max(120, Math.ceil(Math.max(docScrollH, bodyScrollH, rootScrollH)));
        return Math.abs(next - prev) >= 2 ? next : prev;
      });
    };

    measure();
    const rafId = window.requestAnimationFrame(measure);
    const settleTimer = window.setTimeout(measure, 160);

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(() => {
        measure();
      });
      ro.observe(doc.documentElement);
      ro.observe(doc.body);
      const rootEl = doc.querySelector('.bryfo-mail-root');
      if (rootEl) ro.observe(rootEl);
    }

    const imgs = Array.from(doc.querySelectorAll('img'));
    for (const img of imgs) {
      img.addEventListener('load', measure);
      img.addEventListener('error', measure);
    }

    const onDocClick = (ev: MouseEvent) => {
      if (ev.type === 'auxclick' && ev.button !== 1) {
        return;
      }
      const target = ev.target as HTMLElement | null;
      const linkEl = target?.closest?.('a[href], area[href]') as
        | HTMLAnchorElement
        | HTMLAreaElement
        | null;
      if (!linkEl) return;
      const rawHref = (linkEl.getAttribute('href') ?? '').trim();
      if (!rawHref || rawHref.startsWith('#')) {
        return;
      }
      if (/^mailto:/i.test(rawHref)) {
        if (onMailtoRef.current) {
          ev.preventDefault();
          ev.stopPropagation();
          onMailtoRef.current(rawHref);
        }
        return;
      }
      const displayText = (
        linkEl.textContent ||
        linkEl.getAttribute('alt') ||
        linkEl.getAttribute('title') ||
        ''
      ).trim();
      const check = detectLinkPhishing(displayText, linkEl.href || rawHref, {
        senderTrusted: senderTrustedRef.current,
      });
      if (check.suspicious) {
        ev.preventDefault();
        ev.stopPropagation();
        onSuspiciousRef.current(check);
      }
    };
    doc.addEventListener('click', onDocClick, true);
    doc.addEventListener('auxclick', onDocClick, true);

    const onWinResize = () => measure();
    window.addEventListener('resize', onWinResize);

    cleanupRef.current = () => {
      window.cancelAnimationFrame(rafId);
      window.clearTimeout(settleTimer);
      ro?.disconnect();
      for (const img of imgs) {
        img.removeEventListener('load', measure);
        img.removeEventListener('error', measure);
      }
      doc.removeEventListener('click', onDocClick, true);
      doc.removeEventListener('auxclick', onDocClick, true);
      window.removeEventListener('resize', onWinResize);
    };
  }, []);

  return (
    <div className="w-full max-w-full overflow-x-auto">
      <iframe
        ref={iframeRef}
        title="mail-body"
        sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
        loading={lazy ? 'lazy' : undefined}
        srcDoc={srcDoc}
        onLoad={handleLoad}
        style={{ height, colorScheme: isLightEffective ? 'light' : 'dark' }}
        className={cn(
          'block w-full rounded-xl border-0 bg-transparent transition-colors',
          lightPaper && 'bg-white shadow-xs',
        )}
      />
    </div>
  );
}

function evaluateAuthResults(auth?: MessageAuthResults): {
  level: 'pass' | 'warn' | 'neutral';
  labelKey: string;
  summary: string;
  fallbackKey?: string;
} | null {
  if (!auth) return null;
  const entries = [
    auth.spf ? `SPF: ${auth.spf}` : null,
    auth.dkim ? `DKIM: ${auth.dkim}` : null,
    auth.dmarc ? `DMARC: ${auth.dmarc}` : null,
  ].filter(Boolean) as string[];
  if (entries.length === 0 && !auth.raw) return null;

  const vals = [auth.spf, auth.dkim, auth.dmarc]
    .filter((v): v is string => Boolean(v))
    .map((v) => v.toLowerCase());

  const hasFail = vals.some((v) => v.includes('fail') || v.includes('permerror') || v.includes('temperror'));
  const hasPass = vals.some((v) => v === 'pass');
  const allPass = vals.length > 0 && vals.every((v) => v === 'pass');

  if (hasFail) {
    return {
      level: 'warn',
      labelKey: 'mail:threadView.authWarn',
      summary: entries.join(' · ') || auth.raw || '',
      fallbackKey: 'mail:threadView.authSummaryFail',
    };
  }
  if (allPass || hasPass) {
    return {
      level: 'pass',
      labelKey: 'mail:threadView.authPass',
      summary: entries.join(' · '),
    };
  }
  return {
    level: 'neutral',
    labelKey: 'mail:threadView.authInfo',
    summary: entries.join(' · ') || auth.raw || '',
    fallbackKey: 'mail:threadView.authSummaryUnknown',
  };
}

function safeDecodeUriComponent(raw: string): string {
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

function parseMailtoUri(mailto: string): {
  to: string[];
  cc: string[];
  bcc: string[];
  subject?: string;
  body?: string;
} {
  const stripped = mailto.trim().replace(/^mailto:/i, '');
  const qIdx = stripped.indexOf('?');
  const addrPart = qIdx >= 0 ? stripped.slice(0, qIdx) : stripped;
  const queryPart = qIdx >= 0 ? stripped.slice(qIdx + 1) : '';

  const toList = parseAddressInput(safeDecodeUriComponent(addrPart));
  const ccList: string[] = [];
  const bccList: string[] = [];
  let subject: string | undefined;
  let body: string | undefined;

  if (queryPart) {
    const sp = new URLSearchParams(queryPart);
    for (const [k, v] of sp.entries()) {
      const key = k.toLowerCase();
      if (key === 'to') {
        toList.push(...parseAddressInput(v));
      } else if (key === 'cc') {
        ccList.push(...parseAddressInput(v));
      } else if (key === 'bcc') {
        bccList.push(...parseAddressInput(v));
      } else if (key === 'subject' && subject === undefined) {
        subject = v;
      } else if (key === 'body' && body === undefined) {
        body = v;
      }
    }
  }

  const dedupe = (items: string[]) => {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const item of items) {
      const k = extractEmailAddress(item);
      if (!k || !k.includes('@') || seen.has(k)) continue;
      seen.add(k);
      out.push(item);
    }
    return out;
  };

  return {
    to: dedupe(toList),
    cc: dedupe(ccList),
    bcc: dedupe(bccList),
    subject,
    body,
  };
}

function formatRfc5322Address(name: string | undefined, email: string | undefined): string {
  const cleanEmail = (email || '').trim();
  if (!cleanEmail) return '';
  const cleanName = (name || '').trim();
  if (!cleanName || cleanName.toLowerCase() === cleanEmail.toLowerCase()) {
    return cleanEmail;
  }
  const safeName = /[,;<>"]/.test(cleanName)
    ? `"${cleanName.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`
    : cleanName;
  return `${safeName} <${cleanEmail}>`;
}

function buildAccountSignatureHtml(account?: MailAccount): string {
  if (!account) return '';
  if (account.signature_html && account.signature_html.trim()) {
    return `<p><br/></p><p>--</p>${account.signature_html}`;
  }
  if (account.signature_text && account.signature_text.trim()) {
    return `<p><br/></p><p>--</p>${plainTextToHtml(account.signature_text)}`;
  }
  return '';
}

function computeSnoozePreset(kind: 'later' | 'tomorrow' | 'next_week'): string {
  const now = new Date();
  if (kind === 'later') {
    return new Date(now.getTime() + 3 * 3600 * 1000).toISOString();
  }
  const d = new Date(now);
  if (kind === 'tomorrow') {
    d.setDate(d.getDate() + 1);
    d.setHours(9, 0, 0, 0);
    return d.toISOString();
  }
  const day = d.getDay();
  const delta = day === 0 ? 1 : 8 - day;
  d.setDate(d.getDate() + delta);
  d.setHours(9, 0, 0, 0);
  return d.toISOString();
}

function computeFollowupDays(days: 1 | 3 | 7): string {
  return new Date(Date.now() + days * 86_400_000).toISOString();
}

export function ThreadView({
  detail,
  loading,
  accounts = [],
  labels,
  templates,
  drafts = [],
  billingEnabled = true,
  backfillQuotaError = null,
  onDismissBackfillQuotaError,
  onOpenBilling,
  desktopSidebarOpen,
  dismissOverlaysSignal = 0,
  threadIndex = -1,
  threadTotal = 0,
  onSelectPrevThread,
  onSelectNextThread,
  onFilterBySender,
  onToggleSidebar,
  onBack,
  onAction,
  onPermanentDelete,
  onSnooze,
  onSetFollowup,
  onToggleLabel,
  onAskAI,
  onOpenComposePrefill,
  onOpenDraft,
  onReplySend,
}: ThreadViewProps) {
  const { t, i18n } = useTranslation(['mail', 'common']);
  const reduced = useReducedMotion();
  const qc = useQueryClient();
  const { resolvedTheme } = useAppTheme();
  const [paperMode, setPaperMode] = useState<'adaptive' | 'paper'>('adaptive');
  const lightPaper = paperMode === 'paper';
  const [previewAttachment, setPreviewAttachment] = useState<AttachmentMeta | null>(null);

  // Privacy: per-message one-time remote image loading & phishing confirmation
  const [loadedRemoteIds, setLoadedRemoteIds] = useState<Set<string>>(new Set());
  const [trustingSender, setTrustingSender] = useState<string | null>(null);
  const [suspiciousLink, setSuspiciousLink] = useState<LinkPhishingCheck | null>(null);

  // Unsubscribe state
  const [unsubscribing, setUnsubscribing] = useState(false);
  const [unsubscribedDone, setUnsubscribedDone] = useState(false);
  const [unsubDialog, setUnsubDialog] = useState<UnsubscribeResult | null>(null);

  // Permanent delete confirm
  const [permDeleteOpen, setPermDeleteOpen] = useState(false);
  const [permDeleting, setPermDeleting] = useState(false);

  // Raw EML viewer modal
  const [rawModalMsg, setRawModalMsg] = useState<MessageDetail | null>(null);
  const [rawLoading, setRawLoading] = useState(false);
  const [rawContent, setRawContent] = useState<string>('');
  const [rawError, setRawError] = useState<string | null>(null);
  const [rawCopied, setRawCopied] = useState(false);

  // Inline Reply / Reply All / Forward state
  const [replyOpen, setReplyOpen] = useState(false);
  const [replyMode, setReplyMode] = useState<ReplyMode>('reply');
  const [replyTargetMsg, setReplyTargetMsg] = useState<MessageDetail | null>(null);
  const [replyToRaw, setReplyToRaw] = useState('');
  const [replyCcRaw, setReplyCcRaw] = useState('');
  const [replyBccRaw, setReplyBccRaw] = useState('');
  const [replyShowCcBcc, setReplyShowCcBcc] = useState(false);
  const [replySubject, setReplySubject] = useState('');
  const [replyFromAlias, setReplyFromAlias] = useState('');
  const [replyHTML, setReplyHTML] = useState('');
  const [replyText, setReplyText] = useState('');
  const [editorExtHTML, setEditorExtHTML] = useState<string | undefined>(undefined);
  const [editorExtVer, setEditorExtVer] = useState(0);
  const [replyAttachments, setReplyAttachments] = useState<UploadedBlob[]>([]);
  const [replyUploading, setReplyUploading] = useState(false);
  const [carryingOrigAttId, setCarryingOrigAttId] = useState<string | null>(null);
  const [carriedOrigAttIds, setCarriedOrigAttIds] = useState<Set<string>>(new Set());
  const replyFileInputRef = useRef<HTMLInputElement>(null);
  const replyBoxRef = useRef<HTMLDivElement>(null);
  const [generatingAlias, setGeneratingAlias] = useState(false);
  const [lastPrivacyAlias, setLastPrivacyAlias] = useState<string | null>(null);

  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [sendErrorCode, setSendErrorCode] = useState<string | null>(null);

  const [notesOpen, setNotesOpen] = useState(false);
  const [newNoteText, setNewNoteText] = useState('');
  const [savingNote, setSavingNote] = useState(false);

  const [summaryText, setSummaryText] = useState<string | null>(null);
  const [summarizing, setSummarizing] = useState(false);
  const [summaryError, setSummaryError] = useState<string | null>(null);
  const [summaryErrorCode, setSummaryErrorCode] = useState<string | null>(null);

  const [aiPromptOpen, setAiPromptOpen] = useState(false);
  const [aiInstruction, setAiInstruction] = useState('');
  const [aiAssisting, setAiAssisting] = useState(false);
  const [discardingDraftId, setDiscardingDraftId] = useState<string | null>(null);
  const [expandedMsgIds, setExpandedMsgIds] = useState<Set<string>>(new Set());
  const [expandAllMessages, setExpandAllMessages] = useState(false);

  const threadId = detail?.thread.id ?? null;
  const activeThreadIdRef = useRef<string | null>(null);
  const hydratingReplyRef = useRef(false);

  const threadDrafts = useMemo(
    () => (threadId ? drafts.filter((d) => d.thread_id === threadId) : []),
    [drafts, threadId],
  );

  useEffect(() => {
    if (!dismissOverlaysSignal) return;
    setPreviewAttachment(null);
    setSuspiciousLink(null);
    setUnsubDialog(null);
    setPermDeleteOpen(false);
    setRawModalMsg(null);
  }, [dismissOverlaysSignal]);

  const notesQuery = useQuery({
    queryKey: ['thread', threadId, 'notes'],
    queryFn: () => api.listThreadNotes(threadId!),
    enabled: !!threadId,
  });

  const trustedSendersQuery = useQuery({
    queryKey: ['privacy', 'trusted-senders'],
    queryFn: mailUxApi.listTrustedSenders,
    staleTime: 60_000,
    enabled: !!threadId,
  });

  const aliasProviderQuery = useQuery({
    queryKey: ['aliases', 'provider'],
    queryFn: mailUxApi.getAliasProvider,
    staleTime: 120_000,
    enabled: replyOpen,
  });

  const trustedPatterns = useMemo(
    () => (trustedSendersQuery.data?.trusted_senders ?? []).map((t) => t.sender_pattern),
    [trustedSendersQuery.data],
  );

  useEffect(() => {
    hydratingReplyRef.current = true;
    activeThreadIdRef.current = threadId;

    setPaperMode('adaptive');
    setPreviewAttachment(null);
    setLoadedRemoteIds(new Set());
    setSuspiciousLink(null);
    setUnsubscribedDone(false);
    setUnsubDialog(null);
    setPermDeleteOpen(false);
    setRawModalMsg(null);
    setRawContent('');
    setRawError(null);
    setLastPrivacyAlias(null);
    setSendError(null);
    setSendErrorCode(null);
    setSummaryText(null);
    setSummaryError(null);
    setSummaryErrorCode(null);
    setAiPromptOpen(false);
    setAiInstruction('');
    setExpandedMsgIds(new Set());
    setExpandAllMessages(false);

    const cached = threadId ? loadInlineReplySnapshot(threadId) : null;
    if (cached && cached.replyOpen) {
      setReplyOpen(true);
      setReplyMode(cached.replyMode);
      setReplyTargetMsg(null);
      setReplyToRaw(cached.replyToRaw);
      setReplyCcRaw(cached.replyCcRaw);
      setReplyBccRaw(cached.replyBccRaw);
      setReplyShowCcBcc(cached.replyShowCcBcc);
      setReplySubject(cached.replySubject);
      setReplyFromAlias(cached.replyFromAlias);
      setReplyHTML(cached.replyHTML);
      setReplyText(cached.replyText);
      setEditorExtHTML(cached.replyHTML);
      setEditorExtVer((v) => v + 1);
      setReplyAttachments(cached.replyAttachments ?? []);
      setCarriedOrigAttIds(new Set(cached.carriedOrigAttIds ?? []));
    } else {
      setReplyOpen(false);
      setReplyMode('reply');
      setReplyTargetMsg(null);
      setReplyToRaw('');
      setReplyCcRaw('');
      setReplyBccRaw('');
      setReplyShowCcBcc(false);
      setReplySubject('');
      setReplyFromAlias('');
      setReplyHTML('');
      setReplyText('');
      setEditorExtHTML(undefined);
      setEditorExtVer(0);
      setReplyAttachments([]);
      setCarriedOrigAttIds(new Set());
    }

    const timer = window.setTimeout(() => {
      hydratingReplyRef.current = false;
    }, 30);
    return () => window.clearTimeout(timer);
  }, [threadId]);

  // Bind restored replyTargetMsg once detail.messages arrives
  useEffect(() => {
    if (!threadId || !detail?.messages?.length || !replyOpen || replyTargetMsg) return;
    const cached = loadInlineReplySnapshot(threadId);
    if (cached?.replyTargetMsgId) {
      const matched = detail.messages.find((m) => !m.is_draft && m.id === cached.replyTargetMsgId);
      if (matched) setReplyTargetMsg(matched);
    }
  }, [threadId, detail?.messages, replyOpen, replyTargetMsg]);

  // Persist unsent inline reply draft per thread.id in memory + sessionStorage across thread switches
  useEffect(() => {
    if (hydratingReplyRef.current || !threadId || activeThreadIdRef.current !== threadId) return;
    if (!replyOpen) return;
    saveInlineReplySnapshot(threadId, {
      replyOpen,
      replyMode,
      replyTargetMsgId: replyTargetMsg?.id ?? null,
      replyToRaw,
      replyCcRaw,
      replyBccRaw,
      replyShowCcBcc,
      replySubject,
      replyFromAlias,
      replyHTML,
      replyText,
      replyAttachments,
      carriedOrigAttIds: Array.from(carriedOrigAttIds),
      updatedAt: Date.now(),
    });
  }, [
    threadId,
    replyOpen,
    replyMode,
    replyTargetMsg?.id,
    replyToRaw,
    replyCcRaw,
    replyBccRaw,
    replyShowCcBcc,
    replySubject,
    replyFromAlias,
    replyHTML,
    replyText,
    replyAttachments,
    carriedOrigAttIds,
  ]);

  const handleReplyChange = useCallback((h: string, t: string) => {
    setReplyHTML(h);
    setReplyText(t);
  }, []);

  useEffect(() => {
    if (!replyOpen) return;
    const timer = window.setTimeout(() => {
      replyBoxRef.current?.scrollIntoView({
        block: 'end',
        behavior: reduced ? 'auto' : 'smooth',
      });
    }, 90);
    return () => window.clearTimeout(timer);
  }, [replyOpen, reduced]);

  if (loading) {
    return (
      <main className="flex h-full w-full flex-1 items-center justify-center bg-background">
        <Spinner size="md" />
      </main>
    );
  }

  if (!detail) {
    return (
      <main className="hidden h-full w-full flex-1 flex-col items-center justify-center gap-3 bg-background px-6 text-center lg:flex">
        <div className="flex size-12 items-center justify-center rounded-2xl bg-surface shadow-surface">
          <Tray className="size-5 text-muted" />
        </div>
        <div className="flex flex-col gap-1">
          <h2 className="text-base font-semibold text-foreground">{t('mail:threadView.emptyTitle')}</h2>
          <p className="mt-1 font-mono text-[11px] text-muted/80">
            {t('mail:threadView.emptyShortcuts')}
          </p>
        </div>
      </main>
    );
  }

  const { thread, messages } = detail;
  const visibleMessages = messages.filter((m) => !m.is_draft);
  const lastMsg: MessageDetail | undefined = visibleMessages[visibleMessages.length - 1];
  const notes: Note[] = notesQuery.data?.notes ?? [];
  const threadLabelIds = new Set((thread.labels ?? []).map((l) => l.id));
  const threadAccount = accounts.find((a) => a.id === thread.account_id);
  const sendAsAliases = threadAccount?.send_as_aliases ?? [];
  const hasUnsubscribe = visibleMessages.some((msg) => Boolean(msg.list_unsubscribe_url));
  const isTrashOrSpam = thread.primary_role === 'trash' || thread.primary_role === 'spam';

  // Isolate all thread drafts (from detail.drafts, listDrafts cache, or legacy is_draft rows)
  const combinedThreadDrafts: Draft[] = (() => {
    const map = new Map<string, Draft>();
    for (const d of detail.drafts ?? []) {
      map.set(d.id, d);
    }
    for (const d of threadDrafts) {
      const existing = map.get(d.id);
      map.set(
        d.id,
        existing
          ? {
              ...d,
              ...existing,
              from_alias: existing.from_alias || d.from_alias,
              is_ai_predraft: existing.is_ai_predraft ?? d.is_ai_predraft,
            }
          : d,
      );
    }
    for (const msg of messages) {
      if (!msg.is_draft || map.has(msg.id)) continue;
      map.set(msg.id, {
        id: msg.id,
        account_id: msg.account_id,
        from_alias: msg.from_alias,
        thread_id: msg.thread_id,
        to: msg.to ?? [],
        cc: msg.cc ?? [],
        bcc: [],
        subject: msg.subject ?? '',
        body_html: msg.body_html ?? '',
        body_text: msg.body_text ?? '',
        in_reply_to: msg.in_reply_to || undefined,
        references: msg.references?.length ? msg.references : undefined,
        attachment_ids: (msg.attachments ?? []).map((a) => a.id),
        attachments: msg.attachments ?? [],
        send_status: msg.send_status ?? 'draft',
        send_error: msg.send_error ?? null,
        is_ai_predraft: msg.is_ai_predraft,
        updated_at: msg.sent_at,
      });
    }
    return Array.from(map.values());
  })();

  const aiPreDrafts = combinedThreadDrafts.filter(
    (d) =>
      d.is_ai_predraft === true &&
      d.send_status !== 'failed' &&
      d.send_status !== 'scheduled' &&
      !d.scheduled_send_at,
  );
  const regularThreadDrafts = combinedThreadDrafts.filter(
    (d) =>
      !(
        d.is_ai_predraft === true &&
        d.send_status !== 'failed' &&
        d.send_status !== 'scheduled' &&
        !d.scheduled_send_at
      ),
  );

  const associatedUnsentDraft = combinedThreadDrafts.find(
    (d) => d.send_status !== 'scheduled' && d.send_status !== 'sending',
  );

  function openBillingUpgrade() {
    if (onOpenBilling) {
      onOpenBilling();
    } else {
      window.location.assign('/billing');
    }
  }

  async function applyThreadFollowup(followupAt: string | null) {
    try {
      if (onSetFollowup) {
        await onSetFollowup(thread.id, followupAt);
      } else {
        await mailUxApi.setThreadFollowup(thread.id, followupAt);
        toast.success(
          followupAt
            ? t('mail:threadView.followupSetToast')
            : t('mail:threadView.followupClearedToast'),
        );
        await Promise.all([
          qc.invalidateQueries({ queryKey: ['thread', thread.id] }),
          qc.invalidateQueries({ queryKey: ['threads'] }),
          qc.invalidateQueries({ queryKey: ['unread'] }),
        ]);
      }
    } catch (err) {
      showErrorToast(err);
    }
  }

  function handleResumeDraft(draft: Draft) {
    if (onOpenDraft) {
      onOpenDraft(draft);
      return;
    }
    onOpenComposePrefill?.({
      draft_id: draft.id,
      account_id: draft.account_id,
      from_alias: draft.from_alias,
      thread_id: draft.thread_id,
      in_reply_to: draft.in_reply_to,
      references: draft.references,
      to: draft.to.map((a) => formatRfc5322Address(a.name, a.email)).filter(Boolean),
      cc: draft.cc.map((a) => formatRfc5322Address(a.name, a.email)).filter(Boolean),
      bcc: draft.bcc.map((a) => formatRfc5322Address(a.name, a.email)).filter(Boolean),
      subject: draft.subject,
      body_html: draft.body_html,
      body_text: draft.body_text,
    });
  }

  async function handleDiscardDraft(draft: Draft) {
    if (discardingDraftId) return;
    setDiscardingDraftId(draft.id);
    try {
      if (draft.send_status === 'scheduled') {
        await api.cancelScheduled(draft.id).catch(() => {});
      }
      await api.deleteDraft(draft.id);
      toast.success(t('mail:threadView.draftDiscardedToast'));
      await Promise.all([
        qc.invalidateQueries({ queryKey: ['drafts'] }),
        qc.invalidateQueries({ queryKey: ['thread', thread.id] }),
        qc.invalidateQueries({ queryKey: ['threads'] }),
        qc.invalidateQueries({ queryKey: ['scheduled'] }),
        qc.invalidateQueries({ queryKey: ['unread'] }),
      ]);
    } catch (err) {
      showErrorToast(err, t('mail:threadView.draftDiscardFailed'));
    } finally {
      setDiscardingDraftId(null);
    }
  }

  function resolveReplyRecipients(mode: ReplyMode, target: MessageDetail) {
    const selfEmails = new Set<string>(
      [thread.account_email, ...(threadAccount?.send_as_aliases ?? [])]
        .filter(Boolean)
        .map((e) => e.trim().toLowerCase()),
    );
    const dedupeAddresses = (candidates: string[], excludeSelf: boolean): string[] => {
      const seen = new Set<string>();
      const out: string[] = [];
      for (const raw of candidates) {
        const clean = raw.trim();
        const emailLower = extractEmailAddress(clean);
        if (!clean || !emailLower.includes('@')) continue;
        if (excludeSelf && selfEmails.has(emailLower)) continue;
        if (!seen.has(emailLower)) {
          seen.add(emailLower);
          out.push(clean);
        }
      }
      return out;
    };

    // Respect RFC 5322 Reply-To header when non-empty, falling back to From
    const replyToFormatted = (target.reply_to ?? [])
      .map((a) => formatRfc5322Address(a.name, a.email))
      .filter(Boolean);
    const fallbackSender = formatRfc5322Address(
      target.from_name,
      target.from_email || thread.primary_sender,
    );
    const preferredSenders =
      replyToFormatted.length > 0
        ? replyToFormatted
        : fallbackSender
          ? [fallbackSender]
          : [];
    const targetToFormatted = (target.to ?? [])
      .map((a) => formatRfc5322Address(a.name, a.email))
      .filter(Boolean);
    const targetCcFormatted = (target.cc ?? [])
      .map((a) => formatRfc5322Address(a.name, a.email))
      .filter(Boolean);

    if (mode === 'reply') {
      let toList = dedupeAddresses(preferredSenders, true);
      if (toList.length === 0) {
        toList = dedupeAddresses(targetToFormatted, true);
      }
      if (toList.length === 0) {
        toList = dedupeAddresses(preferredSenders, false);
      }
      const baseSubj = thread.subject || target.subject || '';
      const subj = baseSubj.toLowerCase().startsWith('re:') ? baseSubj : `Re: ${baseSubj}`;
      return { toList, ccList: [] as string[], subj };
    }

    if (mode === 'reply_all') {
      const primaryTo = dedupeAddresses([...preferredSenders, ...targetToFormatted], true);
      const toSet = new Set(primaryTo.map(extractEmailAddress));
      const ccList = dedupeAddresses(targetCcFormatted, true).filter(
        (addr) => !toSet.has(extractEmailAddress(addr)),
      );
      const finalTo = primaryTo.length > 0 ? primaryTo : dedupeAddresses(preferredSenders, false);
      const baseSubj = thread.subject || target.subject || '';
      const subj = baseSubj.toLowerCase().startsWith('re:') ? baseSubj : `Re: ${baseSubj}`;
      return { toList: finalTo, ccList, subj };
    }

    const baseSubj = thread.subject || target.subject || t('mail:ai.noSubject');
    const subj = baseSubj.toLowerCase().startsWith('fwd:') ? baseSubj : `Fwd: ${baseSubj}`;
    return { toList: [] as string[], ccList: [] as string[], subj };
  }

  function buildSanitizedQuotedBlock(mode: ReplyMode, target: MessageDetail): { html: string; text: string } {
    const cleanOrigHtml = sanitizeQuotedMailHtml(
      target.body_html ? target.body_html : plainTextToHtml(target.body_text || ''),
    );
    const baseSubj = thread.subject || target.subject || t('mail:ai.noSubject');
    const fromLine = target.from_name
      ? `${escapeHtml(target.from_name)} &lt;${escapeHtml(target.from_email)}&gt;`
      : escapeHtml(target.from_email);

    if (mode === 'forward') {
      const toLine = escapeHtml((target.to ?? []).map((a) => a.email).join(', ') || thread.account_email);
      const ccLine = target.cc?.length
        ? `<br/>${escapeHtml(t('mail:threadView.forwardCc'))}${escapeHtml(target.cc.map((a) => a.email).join(', '))}`
        : '';
      const html = `<blockquote><p><strong>${escapeHtml(t('mail:threadView.forwardBanner'))}</strong><br/>${escapeHtml(t('mail:threadView.forwardFrom'))}${fromLine}<br/>${escapeHtml(t('mail:threadView.forwardDate'))}${escapeHtml(formatFullTime(target.sent_at, i18n.language))}<br/>${escapeHtml(t('mail:threadView.forwardSubject'))}${escapeHtml(baseSubj)}<br/>${escapeHtml(t('mail:threadView.forwardTo'))}${toLine}${ccLine}</p>${cleanOrigHtml}</blockquote>`;
      const text = `${t('mail:threadView.forwardBanner')}\n${t('mail:threadView.forwardFrom')}${target.from_email}\n${t('mail:threadView.forwardSubject')}${baseSubj}\n\n${target.body_text || ''}`;
      return { html, text };
    }

    const senderDisplay = target.from_name
      ? `${target.from_name} <${target.from_email}>`
      : target.from_email;
    const attrHeader = t('mail:threadView.quoteAttribution', {
      date: formatFullTime(target.sent_at, i18n.language),
      sender: senderDisplay,
    });
    const html = `<blockquote><p>${escapeHtml(attrHeader)}</p>${cleanOrigHtml}</blockquote>`;
    const quotedLines = (target.body_text || '')
      .split('\n')
      .map((line) => `> ${line}`)
      .join('\n');
    const text = `${attrHeader}\n${quotedLines}`;
    return { html, text };
  }

  function openFullComposeForReply(mode: ReplyMode, sourceMsg?: MessageDetail, carryInlineDraft = false) {
    const target = sourceMsg ?? replyTargetMsg ?? lastMsg;
    if (!target || !onOpenComposePrefill) return;

    const { toList, ccList, subj } = resolveReplyRecipients(mode, target);
    const refs = mode === 'forward' ? [] : [...(target.references ?? [])];
    if (mode !== 'forward' && target.rfc_message_id && !refs.includes(target.rfc_message_id)) {
      refs.push(target.rfc_message_id);
    }
    const quoted = buildSanitizedQuotedBlock(mode, target);

    const effectiveTo = carryInlineDraft && replyToRaw.trim() ? parseAddressInput(replyToRaw) : toList;
    const effectiveCc = carryInlineDraft && replyCcRaw.trim() ? parseAddressInput(replyCcRaw) : ccList;
    const effectiveBcc = carryInlineDraft && replyBccRaw.trim() ? parseAddressInput(replyBccRaw) : [];
    const effectiveSubject = carryInlineDraft && replySubject.trim() ? replySubject : subj;
    const carriedAttachments =
      carryInlineDraft && replyAttachments.length > 0 ? [...replyAttachments] : undefined;
    const carriedFromAlias = carryInlineDraft
      ? replyFromAlias || associatedUnsentDraft?.from_alias || undefined
      : mode !== 'forward'
        ? associatedUnsentDraft?.from_alias
        : undefined;
    const linkedDraftId =
      carryInlineDraft || mode !== 'forward' ? associatedUnsentDraft?.id : undefined;

    if (carryInlineDraft) {
      saveInlineReplySnapshot(thread.id, null);
      setReplyOpen(false);
      setReplyHTML('');
      setReplyText('');
      setReplyAttachments([]);
      setCarriedOrigAttIds(new Set());
      setReplyFromAlias('');
    }

    onOpenComposePrefill({
      draft_id: linkedDraftId,
      account_id: thread.account_id,
      from_alias: carriedFromAlias,
      thread_id: thread.id,
      in_reply_to: mode === 'forward' ? undefined : target.rfc_message_id || undefined,
      references: refs.length > 0 ? refs : undefined,
      to: effectiveTo,
      cc: effectiveCc,
      bcc: effectiveBcc,
      subject: effectiveSubject,
      body_html: carryInlineDraft ? replyHTML : undefined,
      body_text: carryInlineDraft ? replyText : undefined,
      quoted_html: quoted.html,
      quoted_text: quoted.text,
      attachments: carriedAttachments,
    });
  }

  function openComposer(mode: ReplyMode, sourceMsg?: MessageDetail) {
    const target = sourceMsg ?? lastMsg;
    if (!target) return;

    const sigHtml = buildAccountSignatureHtml(threadAccount);
    const { toList, ccList, subj } = resolveReplyRecipients(mode, target);

    setReplyMode(mode);
    setReplyTargetMsg(target);
    setReplyFromAlias('');
    setReplyAttachments([]);
    setCarriedOrigAttIds(new Set());
    setLastPrivacyAlias(null);
    setSendError(null);
    setSendErrorCode(null);

    if (mode === 'reply') {
      setReplyToRaw(toList.join(', '));
      setReplyCcRaw('');
      setReplyBccRaw('');
      setReplyShowCcBcc(false);
      setReplySubject(subj);
      setEditorExtHTML(sigHtml);
      setEditorExtVer((v) => v + 1);
    } else if (mode === 'reply_all') {
      setReplyToRaw(toList.join(', '));
      setReplyCcRaw(ccList.join(', '));
      setReplyBccRaw('');
      setReplyShowCcBcc(ccList.length > 0);
      setReplySubject(subj);
      setEditorExtHTML(sigHtml);
      setEditorExtVer((v) => v + 1);
    } else {
      const quoted = buildSanitizedQuotedBlock('forward', target);
      const fwdHtml = `<p><br/></p>${sigHtml}${quoted.html}`;
      setReplyToRaw('');
      setReplyCcRaw('');
      setReplyBccRaw('');
      setReplyShowCcBcc(false);
      setReplySubject(subj);
      setEditorExtHTML(fwdHtml);
      setEditorExtVer((v) => v + 1);
    }

    setReplyOpen(true);
  }

  async function handleTrustSender(senderEmail: string) {
    if (!senderEmail) return;
    setTrustingSender(senderEmail);
    try {
      await mailUxApi.addTrustedSender(senderEmail);
      await qc.invalidateQueries({ queryKey: ['privacy', 'trusted-senders'] });
      toast.success(t('mail:threadView.trustSenderSuccess', { email: senderEmail }));
    } catch (err) {
      showErrorToast(err, t('mail:threadView.trustSenderFailed'));
    } finally {
      setTrustingSender(null);
    }
  }

  async function handleUnsubscribe() {
    setUnsubscribing(true);
    try {
      const res = await mailUxApi.unsubscribeThread(thread.id);
      if (res.executed) {
        setUnsubscribedDone(true);
        toast.success(res.message || t('mail:threadView.unsubSuccess'));
      } else {
        setUnsubDialog(res);
      }
    } catch (err) {
      showErrorToast(err, t('mail:threadView.unsubFailed'));
    } finally {
      setUnsubscribing(false);
    }
  }

  async function handleOpenRawModal(msg: MessageDetail) {
    setRawModalMsg(msg);
    setRawLoading(true);
    setRawError(null);
    setRawContent('');
    setRawCopied(false);
    try {
      const text = await mailUxApi.getRawMessage(msg.id);
      setRawContent(text);
    } catch (err) {
      setRawError(err instanceof Error ? err.message : t('mail:threadView.rawReadFailed'));
    } finally {
      setRawLoading(false);
    }
  }

  async function handleCopyRaw() {
    if (!rawContent) return;
    try {
      await navigator.clipboard.writeText(rawContent);
      setRawCopied(true);
      toast.success(t('mail:threadView.rawCopiedToast'));
      window.setTimeout(() => setRawCopied(false), 2000);
    } catch {
      showErrorToast(null, t('mail:threadView.rawCopyFailed'));
    }
  }

  function handleDownloadRaw() {
    if (!rawContent || !rawModalMsg) return;
    const blob = new Blob([rawContent], { type: 'message/rfc822;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    const safeName = (rawModalMsg.subject || rawModalMsg.id).replace(/[\\/:*?"<>|]+/g, '_').slice(0, 60);
    a.download = `${safeName || 'message'}.eml`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  async function handleReplyFileSelect(e: ChangeEvent<HTMLInputElement>) {
    const files = e.target.files;
    if (!files || files.length === 0) return;
    setReplyUploading(true);
    setSendError(null);
    try {
      for (const f of Array.from(files)) {
        const res = await api.uploadAttachment(f);
        setReplyAttachments((prev) => [...prev, res.attachment]);
      }
    } catch (err) {
      setSendError(err instanceof Error ? err.message : t('mail:compose.uploadFailed'));
    } finally {
      setReplyUploading(false);
      e.target.value = '';
    }
  }

  async function handleCarryOriginalAttachment(att: AttachmentMeta) {
    if (carriedOrigAttIds.has(att.id)) return;
    setCarryingOrigAttId(att.id);
    setSendError(null);
    try {
      const resp = await fetch(`/api/v1/attachments/${encodeURIComponent(att.id)}`, {
        credentials: 'include',
      });
      if (!resp.ok) throw new Error(t('mail:threadView.downloadOrigAttFailed', { status: resp.status }));
      const blob = await resp.blob();
      const file = new File([blob], att.filename, {
        type: att.content_type || 'application/octet-stream',
      });
      const uploaded = await api.uploadAttachment(file);
      setReplyAttachments((prev) => [...prev, uploaded.attachment]);
      setCarriedOrigAttIds((prev) => new Set(prev).add(att.id));
    } catch (err) {
      setSendError(err instanceof Error ? err.message : t('mail:threadView.carryOrigAttFailed'));
    } finally {
      setCarryingOrigAttId(null);
    }
  }

  async function handleGeneratePrivacyAlias() {
    setGeneratingAlias(true);
    setSendError(null);
    try {
      const res = await mailUxApi.createPrivacyAlias({
        note: t('mail:threadView.aliasReplyNote', { target: thread.subject || thread.primary_sender }),
      });
      setLastPrivacyAlias(res.alias.email);
      try {
        await navigator.clipboard.writeText(res.alias.email);
      } catch {
        // ignore clipboard permission errors
      }
      toast.success(t('mail:threadView.aliasGeneratedToast', { email: res.alias.email }));
    } catch (err) {
      setSendError(err instanceof Error ? err.message : t('mail:compose.privacyAliasFailed'));
    } finally {
      setGeneratingAlias(false);
    }
  }

  async function submitReply() {
    const sourceMsg = replyTargetMsg ?? lastMsg;
    if (!sourceMsg) return;
    const to = parseAddressInput(replyToRaw);
    const cc = parseAddressInput(replyCcRaw);
    const bcc = parseAddressInput(replyBccRaw);
    if (to.length === 0 && cc.length === 0 && bcc.length === 0) {
      setSendError(t('mail:compose.recipientRequiredErr'));
      return;
    }
    if (!replyText.trim() && !replyHTML.trim() && replyAttachments.length === 0) {
      setSendError(t('mail:threadView.bodyRequiredErr'));
      return;
    }

    const linkedDraftId = replyMode !== 'forward' ? associatedUnsentDraft?.id : undefined;
    const extraDraftIdsToClean =
      replyMode !== 'forward'
        ? combinedThreadDrafts
            .filter(
              (d) =>
                d.id !== linkedDraftId &&
                d.send_status !== 'scheduled' &&
                d.send_status !== 'sending',
            )
            .map((d) => d.id)
        : [];

    setSending(true);
    setSendError(null);
    setSendErrorCode(null);
    try {
      const refs = replyMode === 'forward' ? [] : [...(sourceMsg.references ?? [])];
      if (replyMode !== 'forward' && sourceMsg.rfc_message_id && !refs.includes(sourceMsg.rfc_message_id)) {
        refs.push(sourceMsg.rfc_message_id);
      }
      const subj =
        replySubject.trim() ||
        (replyMode === 'forward'
          ? `Fwd: ${thread.subject}`
          : thread.subject.toLowerCase().startsWith('re:')
            ? thread.subject
            : `Re: ${thread.subject}`);

      const sendRes = await onReplySend({
        account_id: thread.account_id,
        from_alias: replyFromAlias || undefined,
        to,
        cc: cc.length > 0 ? cc : undefined,
        bcc: bcc.length > 0 ? bcc : undefined,
        subject: subj,
        body_html: replyHTML,
        body_text: replyText,
        in_reply_to: replyMode === 'forward' ? undefined : sourceMsg.rfc_message_id || undefined,
        references: refs.length > 0 ? refs : undefined,
        attachment_ids: replyAttachments.length > 0 ? replyAttachments.map((a) => a.id) : undefined,
        draft_id: linkedDraftId,
        undo_seconds:
          typeof threadAccount?.undo_send_seconds === 'number'
            ? threadAccount.undo_send_seconds
            : undefined,
      });

      if (extraDraftIdsToClean.length > 0) {
        await Promise.all(extraDraftIdsToClean.map((id) => api.deleteDraft(id).catch(() => {})));
      }
      if (linkedDraftId && (!sendRes || sendRes.status !== 'queued')) {
        void qc.invalidateQueries({ queryKey: ['drafts'] });
        void qc.invalidateQueries({ queryKey: ['thread', thread.id] });
      }
      saveInlineReplySnapshot(thread.id, null);
      setReplyOpen(false);
      setReplyHTML('');
      setReplyText('');
      setReplyAttachments([]);
      setCarriedOrigAttIds(new Set());
    } catch (err) {
      setSendError(err instanceof Error ? err.message : t('mail:compose.sendFailed'));
      setSendErrorCode(err instanceof ApiError ? err.code || null : null);
    } finally {
      setSending(false);
    }
  }

  async function handleSummarize() {
    setSummarizing(true);
    setSummaryError(null);
    setSummaryErrorCode(null);
    try {
      const res = await api.summarizeThread(thread.id);
      setSummaryText(res.summary);
    } catch (err) {
      setSummaryError(err instanceof Error ? err.message : t('mail:threadView.summarizeFailed'));
      setSummaryErrorCode(err instanceof ApiError ? err.code || null : null);
    } finally {
      setSummarizing(false);
    }
  }

  async function handleCreateNote() {
    if (!newNoteText.trim()) return;
    setSavingNote(true);
    try {
      await api.createNote(thread.id, { content: newNoteText.trim(), color: 'default', is_pinned: false });
      setNewNoteText('');
      await qc.invalidateQueries({ queryKey: ['thread', thread.id, 'notes'] });
    } catch (err) {
      showErrorToast(err);
    } finally {
      setSavingNote(false);
    }
  }

  async function handleTogglePinNote(note: Note) {
    try {
      await api.updateNote(note.id, { content: note.content, color: note.color, is_pinned: !note.is_pinned });
      await qc.invalidateQueries({ queryKey: ['thread', thread.id, 'notes'] });
    } catch (err) {
      showErrorToast(err);
    }
  }

  async function handleDeleteNote(noteId: string) {
    try {
      await api.deleteNote(noteId);
      await qc.invalidateQueries({ queryKey: ['thread', thread.id, 'notes'] });
    } catch (err) {
      showErrorToast(err);
    }
  }

  async function handleReplyAIAssist() {
    if (!aiInstruction.trim()) return;
    setAiAssisting(true);
    setSendError(null);
    setSendErrorCode(null);
    try {
      const res = await api.composeAssist({
        instruction: aiInstruction.trim(),
        draft_text: replyText,
        context_thread_id: thread.id,
      });
      setEditorExtHTML(sanitizeQuotedMailHtml(res.body_html));
      setEditorExtVer((v) => v + 1);
      setAiPromptOpen(false);
      setAiInstruction('');
    } catch (err) {
      setSendError(err instanceof Error ? err.message : t('mail:compose.aiAssistFailed'));
      setSendErrorCode(err instanceof ApiError ? err.code || null : null);
    } finally {
      setAiAssisting(false);
    }
  }

  const forwardableOrigAtts =
    replyMode === 'forward' && replyTargetMsg
      ? replyTargetMsg.attachments.filter((a) => !a.is_inline)
      : [];

  return (
    <main className="@container flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-clip bg-background lg:py-3 lg:pr-3 lg:pl-1">
      <div className="bryfo-glass-pane flex max-h-full flex-1 flex-col gap-4 overflow-clip bg-surface p-3.5 lg:rounded-2xl lg:p-4">
        {/* 移动端单行顶部栏（每个按钮均有清晰文案，次要动作收纳进带标签「更多」菜单，永不溢出换行） */}
        <div className="no-print flex items-center justify-between gap-2 border-b border-border/60 pb-2.5 md:hidden">
          {onBack ? (
            <Button
              size="sm"
              variant="secondary"
              className="gap-1 px-2.5 text-xs"
              onPress={onBack}
            >
              <ChevronLeft className="size-4" />
              {t('common:back')}
            </Button>
          ) : (
            <span />
          )}

          <div className="flex items-center gap-1.5">
            {isTrashOrSpam ? (
              <>
                <Button
                  size="sm"
                  variant="secondary"
                  className="gap-1 px-2.5 text-xs"
                  onPress={() => onAction('inbox')}
                >
                  <ArrowRotateLeft className="size-3.5" />
                  {t('mail:threadList.restoreShort')}
                </Button>
                {onPermanentDelete && (
                  <Button
                    size="sm"
                    variant="danger-soft"
                    className="gap-1 px-2.5 text-xs"
                    onPress={() => setPermDeleteOpen(true)}
                  >
                    <TrashBin className="size-3.5" />
                    {t('mail:threadList.deleteForever')}
                  </Button>
                )}
              </>
            ) : (
              <>
                <Button
                  size="sm"
                  variant="secondary"
                  className="gap-1 px-2.5 text-xs"
                  onPress={() => onAction('archive')}
                >
                  <Archive className="size-3.5" />
                  {t('mail:actions.archive')}
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  className="gap-1 px-2.5 text-xs hover:text-danger"
                  onPress={() => onAction('trash')}
                >
                  <TrashBin className="size-3.5" />
                  {t('mail:actions.delete')}
                </Button>
              </>
            )}

            <Dropdown>
              <Button
                size="sm"
                variant="secondary"
                aria-label={t('mail:threadView.moreActionsAria')}
                className="gap-1 px-2.5 text-xs"
              >
                <Ellipsis className="size-4" />
                {t('mail:actions.more')}
              </Button>
              <Dropdown.Popover placement="bottom end" className="min-w-[210px]">
                <Dropdown.Menu
                  aria-label={t('mail:threadView.moreMenuAria')}
                  onAction={(key) => {
                    const k = String(key);
                    if (k === 'read_toggle') {
                      onAction(thread.unread_count > 0 ? 'mark_read' : 'mark_unread');
                    } else if (k === 'star_toggle') {
                      onAction(thread.is_starred ? 'unstar' : 'star');
                    } else if (k === 'spam') {
                      onAction('spam');
                    } else if (k === 'snooze_later') {
                      void onSnooze(thread.id, computeSnoozePreset('later'));
                    } else if (k === 'snooze_tomorrow') {
                      void onSnooze(thread.id, computeSnoozePreset('tomorrow'));
                    } else if (k === 'snooze_next_week') {
                      void onSnooze(thread.id, computeSnoozePreset('next_week'));
                    } else if (k === 'unsnooze') {
                      void onSnooze(thread.id, null);
                    } else if (k === 'followup_3d') {
                      void applyThreadFollowup(computeFollowupDays(3));
                    } else if (k === 'followup_clear') {
                      void applyThreadFollowup(null);
                    } else if (k === 'notes') {
                      setNotesOpen((v) => !v);
                    } else if (k === 'summarize') {
                      void handleSummarize();
                    } else if (k === 'ask_ai') {
                      onAskAI();
                    } else if (k === 'paper') {
                      setPaperMode(lightPaper ? 'adaptive' : 'paper');
                    } else if (k === 'print') {
                      window.print();
                    } else if (k.startsWith('label:')) {
                      const lid = k.slice('label:'.length);
                      void onToggleLabel(thread.id, lid, threadLabelIds.has(lid));
                    }
                  }}
                >
                  <Dropdown.Item
                    id="read_toggle"
                    textValue={thread.unread_count > 0 ? t('mail:threadList.markRead') : t('mail:threadList.markUnread')}
                  >
                    <EnvelopeOpen className="size-4 text-muted" />
                    <HeroLabel>{thread.unread_count > 0 ? t('mail:threadList.markRead') : t('mail:threadList.markUnread')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item
                    id="star_toggle"
                    textValue={thread.is_starred ? t('mail:threadView.starToggleRemove') : t('mail:threadView.starToggleAdd')}
                  >
                    {thread.is_starred ? (
                      <StarFill className="size-4 text-warning" />
                    ) : (
                      <Star className="size-4 text-muted" />
                    )}
                    <HeroLabel>{thread.is_starred ? t('mail:threadView.starToggleRemove') : t('mail:threadView.starToggleAdd')}</HeroLabel>
                  </Dropdown.Item>
                  {!isTrashOrSpam ? (
                    <Dropdown.Item id="spam" textValue={t('mail:threadList.markSpam')}>
                      <SquareExclamation className="size-4 text-muted" />
                      <HeroLabel>{t('mail:threadList.markSpam')}</HeroLabel>
                    </Dropdown.Item>
                  ) : null}
                  <Dropdown.Item id="snooze_tomorrow" textValue={t('mail:threadView.snoozeTomorrow')}>
                    <Clock className="size-4 text-muted" />
                    <HeroLabel>{t('mail:threadView.snoozeTomorrow')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="snooze_later" textValue={t('mail:threadView.snooze3Hours')}>
                    <Clock className="size-4 text-muted" />
                    <HeroLabel>{t('mail:threadView.snooze3Hours')}</HeroLabel>
                  </Dropdown.Item>
                  {thread.snoozed_until ? (
                    <Dropdown.Item id="unsnooze" textValue={t('mail:threadView.unsnooze')} variant="danger">
                      <Clock className="size-4" />
                      <HeroLabel>{t('mail:threadView.unsnooze')}</HeroLabel>
                    </Dropdown.Item>
                  ) : null}
                  <Dropdown.Item id="followup_3d" textValue={t('mail:threadView.followup3d')}>
                    <ClockArrowRotateLeft className="size-4 text-muted" />
                    <HeroLabel>{t('mail:threadView.followup3d')}</HeroLabel>
                  </Dropdown.Item>
                  {thread.followup_at || thread.followup_triggered ? (
                    <Dropdown.Item
                      id="followup_clear"
                      textValue={t('mail:threadView.followupClear')}
                      variant="danger"
                    >
                      <ClockArrowRotateLeft className="size-4" />
                      <HeroLabel>{t('mail:threadView.followupClear')}</HeroLabel>
                    </Dropdown.Item>
                  ) : null}
                  <Dropdown.Item id="notes" textValue={t('mail:threadView.notes')}>
                    <Comment className="size-4 text-muted" />
                    <HeroLabel>
                      {t('mail:threadView.notes')}{notes.length > 0 ? ` (${notes.length})` : ''}
                    </HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="summarize" textValue={t('mail:threadView.summarizeThread')}>
                    <Sparkles className="size-4 text-accent" />
                    <HeroLabel>{t('mail:threadView.summarizeThread')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="ask_ai" textValue={t('mail:threadView.discussInAi')}>
                    <MagicWand className="size-4 text-accent" />
                    <HeroLabel>{t('mail:threadView.discussInAi')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item
                    id="paper"
                    textValue={lightPaper ? t('mail:threadView.paperDark') : t('mail:threadView.paperLight')}
                  >
                    {lightPaper ? <Moon className="size-4 text-muted" /> : <Sun className="size-4 text-muted" />}
                    <HeroLabel>{lightPaper ? t('mail:threadView.paperDark') : t('mail:threadView.paperLight')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="print" textValue={t('mail:threadView.printBtn')}>
                    <Printer className="size-4 text-muted" />
                    <HeroLabel>{t('mail:threadView.printBtn')}</HeroLabel>
                  </Dropdown.Item>
                  {labels.map((lb) => (
                    <Dropdown.Item
                      key={lb.id}
                      id={`label:${lb.id}`}
                      textValue={threadLabelIds.has(lb.id) ? t('mail:threadView.labelRemove', { name: lb.name }) : t('mail:threadView.labelAdd', { name: lb.name })}
                    >
                      <span className="size-2.5 rounded-full" style={{ backgroundColor: lb.color_hex }} />
                      <HeroLabel>
                        {threadLabelIds.has(lb.id)
                          ? t('mail:threadView.labelRemove', { name: lb.name })
                          : t('mail:threadView.labelAdd', { name: lb.name })}
                      </HeroLabel>
                    </Dropdown.Item>
                  ))}
                </Dropdown.Menu>
              </Dropdown.Popover>
            </Dropdown>
          </div>
        </div>

        {/* 桌面端顶部单行工具栏（md 及以上，低频工具收纳进「更多」，常规桌面稳定单行不折行） */}
        <div className="no-print hidden min-w-0 items-center justify-between gap-2 md:flex">
          <div className="flex min-w-0 items-center gap-0.5">
            {!desktopSidebarOpen && (
              <div className="hidden shrink-0 md:inline-flex lg:hidden">
                <Tooltip delay={400}>
                  <Tooltip.Trigger>
                    <Button
                      isIconOnly
                      size="sm"
                      variant="secondary"
                      aria-label={t('mail:sidebar.expand')}
                      className="text-muted hover:text-foreground"
                      onPress={onToggleSidebar}
                    >
                      <LayoutSideContentLeft className="size-4" />
                    </Button>
                  </Tooltip.Trigger>
                  <Tooltip.Content>
                    <p className="text-xs">{t('mail:sidebar.expandShortcut')}</p>
                  </Tooltip.Content>
                </Tooltip>
              </div>
            )}
            {onBack && (
              <>
                <Button
                  isIconOnly
                  size="sm"
                  variant="secondary"
                  aria-label={t('mail:threadView.backToListAria')}
                  className="mr-1 lg:hidden"
                  onPress={onBack}
                >
                  <ChevronLeft className="size-4" />
                </Button>
                <CloseButton
                  aria-label={t('mail:threadView.closePaneAria')}
                  className="hidden lg:inline-flex"
                  onPress={onBack}
                />
                <Separator orientation="vertical" className="mx-1 hidden h-4 self-center lg:block" />
              </>
            )}

            {isTrashOrSpam ? (
              <>
                <Tooltip delay={400}>
                  <Tooltip.Trigger>
                    <Button
                      size="sm"
                      variant="secondary"
                      className="gap-1 text-xs"
                      onPress={() => onAction('inbox')}
                    >
                      <ArrowRotateLeft className="size-3.5" />
                      {t('mail:threadList.restoreToInbox')}
                    </Button>
                  </Tooltip.Trigger>
                  <Tooltip.Content><p className="text-xs">{t('mail:threadView.restoreToInboxTooltip')}</p></Tooltip.Content>
                </Tooltip>
                {onPermanentDelete && (
                  <Tooltip delay={400}>
                    <Tooltip.Trigger>
                      <Button
                        size="sm"
                        variant="danger-soft"
                        className="gap-1 text-xs"
                        onPress={() => setPermDeleteOpen(true)}
                      >
                        <TrashBin className="size-3.5" />
                        {t('mail:threadList.deleteForever')}
                      </Button>
                    </Tooltip.Trigger>
                    <Tooltip.Content><p className="text-xs">{t('mail:threadView.deleteForeverTooltip')}</p></Tooltip.Content>
                  </Tooltip>
                )}
              </>
            ) : (
              <>
                <Tooltip delay={400}>
                  <Tooltip.Trigger>
                    <Button
                      isIconOnly
                      size="sm"
                      variant="ghost"
                      aria-label={t('mail:actions.archive')}
                      className="text-muted hover:text-foreground"
                      onPress={() => onAction('archive')}
                    >
                      <Archive className="size-4" />
                    </Button>
                  </Tooltip.Trigger>
                  <Tooltip.Content><p className="text-xs">{t('mail:threadView.archiveShortcutTooltip')}</p></Tooltip.Content>
                </Tooltip>

                <Tooltip delay={400}>
                  <Tooltip.Trigger>
                    <Button
                      isIconOnly
                      size="sm"
                      variant="ghost"
                      aria-label={t('mail:threadList.moveToTrash')}
                      className="text-muted hover:text-danger"
                      onPress={() => onAction('trash')}
                    >
                      <TrashBin className="size-4" />
                    </Button>
                  </Tooltip.Trigger>
                  <Tooltip.Content><p className="text-xs">{t('mail:threadList.moveToTrash')}</p></Tooltip.Content>
                </Tooltip>

                <Tooltip delay={400}>
                  <Tooltip.Trigger>
                    <Button
                      isIconOnly
                      size="sm"
                      variant="ghost"
                      aria-label={t('mail:threadList.markSpam')}
                      className="text-muted hover:text-foreground"
                      onPress={() => onAction('spam')}
                    >
                      <SquareExclamation className="size-4" />
                    </Button>
                  </Tooltip.Trigger>
                  <Tooltip.Content><p className="text-xs">{t('mail:threadList.markSpam')}</p></Tooltip.Content>
                </Tooltip>
              </>
            )}

            <Separator orientation="vertical" className="mx-1 h-4 self-center" />

            <Tooltip delay={400}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={thread.unread_count > 0 ? t('mail:threadList.markRead') : t('mail:threadList.markUnread')}
                  className="text-muted hover:text-foreground"
                  onPress={() => onAction(thread.unread_count > 0 ? 'mark_read' : 'mark_unread')}
                >
                  <EnvelopeOpen className="size-4" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content>
                <p className="text-xs">{thread.unread_count > 0 ? t('mail:threadList.markRead') : t('mail:threadList.markUnread')}</p>
              </Tooltip.Content>
            </Tooltip>

            <Tooltip delay={400}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('mail:folders.starred')}
                  className="text-muted hover:text-warning"
                  onPress={() => onAction(thread.is_starred ? 'unstar' : 'star')}
                >
                  {thread.is_starred ? (
                    <StarFill className="size-4 text-warning" />
                  ) : (
                    <Star className="size-4" />
                  )}
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content><p className="text-xs">{t('mail:threadView.starShortcutTooltip')}</p></Tooltip.Content>
            </Tooltip>

            {/* Snooze Dropdown */}
            <Dropdown>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={t('mail:threadView.snoozeAria')}
                className={cn(thread.snoozed_until ? 'text-warning' : 'text-muted hover:text-foreground')}
              >
                <Clock className="size-4" />
              </Button>
              <Dropdown.Popover placement="bottom start">
                <Dropdown.Menu
                  aria-label={t('mail:threadView.snoozeMenuAria')}
                  onAction={(key) => {
                    const k = String(key);
                    if (k === 'unsnooze') {
                      void onSnooze(thread.id, null);
                    } else if (k === 'later' || k === 'tomorrow' || k === 'next_week') {
                      void onSnooze(thread.id, computeSnoozePreset(k));
                    }
                  }}
                >
                  <Dropdown.Item id="later" textValue={t('mail:threadView.snoozeLater3h')}>
                    <HeroLabel>{t('mail:threadView.snoozeLater3h')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="tomorrow" textValue={t('mail:threadView.snoozeTomorrow0900')}>
                    <HeroLabel>{t('mail:threadView.snoozeTomorrow0900')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="next_week" textValue={t('mail:threadView.snoozeNextWeek')}>
                    <HeroLabel>{t('mail:threadView.snoozeNextWeek')}</HeroLabel>
                  </Dropdown.Item>
                  {thread.snoozed_until ? (
                    <Dropdown.Item id="unsnooze" textValue={t('mail:threadView.unsnooze')} variant="danger">
                      <HeroLabel>{t('mail:threadView.unsnoozeToInbox')}</HeroLabel>
                    </Dropdown.Item>
                  ) : null}
                </Dropdown.Menu>
              </Dropdown.Popover>
            </Dropdown>

            {/* 标签多选 Dropdown */}
            <Dropdown>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={t('mail:threadView.manageLabelsAria')}
                className="text-muted hover:text-foreground"
              >
                <Tag className="size-4" />
              </Button>
              <Dropdown.Popover placement="bottom start">
                <Dropdown.Menu
                  aria-label={t('mail:threadView.threadLabelsAria')}
                  selectionMode="multiple"
                  selectedKeys={threadLabelIds}
                  onAction={(key) => {
                    const lid = String(key);
                    if (lid === '__empty') return;
                    void onToggleLabel(thread.id, lid, threadLabelIds.has(lid));
                  }}
                >
                  {labels.length === 0 ? (
                    <Dropdown.Item id="__empty" isDisabled textValue={t('mail:threadView.noLabelsHint')}>
                      <HeroLabel>{t('mail:threadView.createLabelHint')}</HeroLabel>
                    </Dropdown.Item>
                  ) : (
                    labels.map((lb) => (
                      <Dropdown.Item key={lb.id} id={lb.id} textValue={lb.name}>
                        <span className="size-2 rounded-full" style={{ backgroundColor: lb.color_hex }} />
                        <HeroLabel>{lb.name}</HeroLabel>
                        <Dropdown.ItemIndicator />
                      </Dropdown.Item>
                    ))
                  )}
                </Dropdown.Menu>
              </Dropdown.Popover>
            </Dropdown>

            {/* 已有笔记或笔记面板打开时直接露出快捷计数开关 */}
            {(notes.length > 0 || notesOpen) && (
              <div className="hidden @[500px]:inline-flex">
                <Tooltip delay={400}>
                  <Tooltip.Trigger>
                    <Button
                      size="sm"
                      variant={notesOpen ? 'secondary' : 'ghost'}
                      aria-label={t('mail:threadView.notes')}
                      className={cn(
                        'gap-1 px-2',
                        notes.length > 0 ? 'text-warning' : 'text-muted hover:text-foreground',
                      )}
                      onPress={() => setNotesOpen((v) => !v)}
                    >
                      <Comment className="size-4" />
                      {notes.length > 0 && <span className="text-xs tabular-nums">{notes.length}</span>}
                    </Button>
                  </Tooltip.Trigger>
                  <Tooltip.Content><p className="text-xs">{t('mail:threadView.notes')}</p></Tooltip.Content>
                </Tooltip>
              </div>
            )}

            {/* AI 一键总结 */}
            <Separator orientation="vertical" className="mx-1 hidden h-4 self-center @[500px]:block" />
            <div className="hidden @[500px]:inline-flex">
              <Tooltip delay={400}>
                <Tooltip.Trigger>
                  <Button
                    size="sm"
                    variant="ghost"
                    isPending={summarizing}
                    aria-label={t('mail:threadView.aiSummaryShort')}
                    className="shrink-0 gap-1.5 px-2 text-xs text-accent"
                    onPress={() => void handleSummarize()}
                  >
                    {summarizing ? <Spinner size="sm" color="current" /> : <Sparkles className="size-4" />}
                    <span className="hidden @[620px]:inline">{t('mail:threadView.aiSummaryShort')}</span>
                  </Button>
                </Tooltip.Trigger>
                <Tooltip.Content><p className="text-xs">{t('mail:threadView.summarizeThread')}</p></Tooltip.Content>
              </Tooltip>
            </div>
          </div>

          {/* 右侧：上/下一封 + 更多低频工具 + 回复组 */}
          <div className="flex shrink-0 items-center gap-1">
            {threadIndex >= 0 && threadTotal > 1 && (
              <>
                <div className="hidden items-center gap-0.5 pr-0.5 @[700px]:flex">
                  <span className="px-1 font-mono text-xs whitespace-nowrap text-muted tabular-nums">
                    {threadIndex + 1} / {threadTotal}
                  </span>
                  <Tooltip delay={400}>
                    <Tooltip.Trigger>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        isDisabled={!onSelectPrevThread}
                        aria-label={t('mail:threadView.prevThreadAria')}
                        className="size-7 min-w-7 text-muted hover:text-foreground"
                        onPress={onSelectPrevThread}
                      >
                        <ArrowLeft className="size-3.5" />
                      </Button>
                    </Tooltip.Trigger>
                    <Tooltip.Content><p className="text-xs">{t('mail:threadView.prevThreadTooltip')}</p></Tooltip.Content>
                  </Tooltip>
                  <Tooltip delay={400}>
                    <Tooltip.Trigger>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        isDisabled={!onSelectNextThread}
                        aria-label={t('mail:threadView.nextThreadAria')}
                        className="size-7 min-w-7 text-muted hover:text-foreground"
                        onPress={onSelectNextThread}
                      >
                        <ArrowRight className="size-3.5" />
                      </Button>
                    </Tooltip.Trigger>
                    <Tooltip.Content><p className="text-xs">{t('mail:threadView.nextThreadTooltip')}</p></Tooltip.Content>
                  </Tooltip>
                </div>
                <Separator orientation="vertical" className="mx-0.5 hidden h-4 self-center @[700px]:block" />
              </>
            )}

            {/* 低频动作收纳菜单（在 AI 助手中讨论、未回提醒、私密笔记、白纸/自适应、打印，窄分栏补齐全部回复与转发） */}
            <Dropdown>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={t('mail:threadView.moreActionsAria')}
                className={cn(
                  thread.followup_triggered
                    ? 'text-warning'
                    : thread.followup_at || lightPaper
                      ? 'text-accent'
                      : 'text-muted hover:text-foreground',
                )}
              >
                <Ellipsis className="size-4" />
              </Button>
              <Dropdown.Popover placement="bottom end" className="min-w-[210px]">
                <Dropdown.Menu
                  aria-label={t('mail:threadView.moreMenuAria')}
                  onAction={(key) => {
                    const k = String(key);
                    if (k === 'reply_all') {
                      openComposer('reply_all');
                    } else if (k === 'forward') {
                      openComposer('forward');
                    } else if (k === 'summarize') {
                      void handleSummarize();
                    } else if (k === 'ask_ai') {
                      onAskAI();
                    } else if (k === 'followup_1d') {
                      void applyThreadFollowup(computeFollowupDays(1));
                    } else if (k === 'followup_3d') {
                      void applyThreadFollowup(computeFollowupDays(3));
                    } else if (k === 'followup_7d') {
                      void applyThreadFollowup(computeFollowupDays(7));
                    } else if (k === 'followup_clear') {
                      void applyThreadFollowup(null);
                    } else if (k === 'notes') {
                      setNotesOpen((v) => !v);
                    } else if (k === 'paper') {
                      setPaperMode(lightPaper ? 'adaptive' : 'paper');
                    } else if (k === 'print') {
                      window.print();
                    }
                  }}
                >
                  <Dropdown.Item id="reply_all" className="@[560px]:hidden" textValue={t('mail:actions.replyAll')}>
                    <ArrowUturnCcwLeft className="size-4 text-muted" />
                    <HeroLabel>{t('mail:actions.replyAll')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="forward" className="@[560px]:hidden" textValue={t('mail:actions.forward')}>
                    <ArrowShapeTurnUpRight className="size-4 text-muted" />
                    <HeroLabel>{t('mail:actions.forward')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="summarize" className="@[500px]:hidden" textValue={t('mail:threadView.summarizeThread')}>
                    <Sparkles className="size-4 text-accent" />
                    <HeroLabel>{t('mail:threadView.summarizeThread')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="ask_ai" textValue={t('mail:threadView.discussInAi')}>
                    <MagicWand className="size-4 text-accent" />
                    <HeroLabel>{t('mail:threadView.discussInAi')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="notes" textValue={t('mail:threadView.notes')}>
                    <Comment className="size-4 text-muted" />
                    <HeroLabel>
                      {t('mail:threadView.notes')}{notes.length > 0 ? ` (${notes.length})` : ''}
                    </HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="followup_1d" textValue={t('mail:threadView.followup1d')}>
                    <ClockArrowRotateLeft className="size-4 text-muted" />
                    <HeroLabel>{t('mail:threadView.followup1d')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="followup_3d" textValue={t('mail:threadView.followup3d')}>
                    <ClockArrowRotateLeft className="size-4 text-muted" />
                    <HeroLabel>{t('mail:threadView.followup3d')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="followup_7d" textValue={t('mail:threadView.followup7d')}>
                    <ClockArrowRotateLeft className="size-4 text-muted" />
                    <HeroLabel>{t('mail:threadView.followup7d')}</HeroLabel>
                  </Dropdown.Item>
                  {thread.followup_at || thread.followup_triggered ? (
                    <Dropdown.Item
                      id="followup_clear"
                      textValue={t('mail:threadView.followupClear')}
                      variant="danger"
                    >
                      <ClockArrowRotateLeft className="size-4" />
                      <HeroLabel>{t('mail:threadView.followupClear')}</HeroLabel>
                    </Dropdown.Item>
                  ) : null}
                  <Dropdown.Item
                    id="paper"
                    textValue={lightPaper ? t('mail:threadView.paperDark') : t('mail:threadView.paperLight')}
                  >
                    {lightPaper ? <Moon className="size-4 text-muted" /> : <Sun className="size-4 text-muted" />}
                    <HeroLabel>{lightPaper ? t('mail:threadView.paperDark') : t('mail:threadView.paperLight')}</HeroLabel>
                  </Dropdown.Item>
                  <Dropdown.Item id="print" textValue={t('mail:threadView.printBtn')}>
                    <Printer className="size-4 text-muted" />
                    <HeroLabel>{t('mail:threadView.printBtn')}</HeroLabel>
                  </Dropdown.Item>
                </Dropdown.Menu>
              </Dropdown.Popover>
            </Dropdown>

            <Separator orientation="vertical" className="mx-0.5 h-4 self-center" />

            <Tooltip delay={400}>
              <Tooltip.Trigger>
                <Button
                  size="sm"
                  variant="secondary"
                  className="hidden h-8 px-2.5 text-xs @[560px]:inline-flex"
                  onPress={() => openComposer('reply_all')}
                >
                  <ArrowUturnCcwLeft className="size-3.5" />
                  {t('mail:actions.replyAll')}
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content><p className="text-xs">{t('mail:threadView.replyAllTooltip')}</p></Tooltip.Content>
            </Tooltip>

            <Tooltip delay={400}>
              <Tooltip.Trigger>
                <Button
                  size="sm"
                  variant="secondary"
                  className="hidden h-8 px-2.5 text-xs @[560px]:inline-flex"
                  onPress={() => openComposer('forward')}
                >
                  <ArrowShapeTurnUpRight className="size-3.5" />
                  {t('mail:actions.forward')}
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content><p className="text-xs">{t('mail:threadView.forwardTooltip')}</p></Tooltip.Content>
            </Tooltip>

            <Button
              size="sm"
              variant={replyOpen ? 'secondary' : 'primary'}
              className="h-8 px-3 text-xs"
              onPress={() => openComposer('reply')}
            >
              <ArrowShapeTurnUpLeft className="size-3.5" />
              {t('mail:actions.reply')}
            </Button>
          </div>
        </div>

        {/* 邮件阅读主体 */}
        <ScrollShadow hideScrollBar className="min-h-0 flex-1 overflow-y-auto lg:px-5">
          <div className="flex flex-col gap-5 pb-6">
            {/* 主题、一键退订与标签/延后胶囊 */}
            {(() => {
              const collapsibleReadIds =
                visibleMessages.length > 1
                  ? visibleMessages
                      .slice(0, -1)
                      .filter((m) => m.is_read)
                      .map((m) => m.id)
                  : [];
              const collapsedCount = expandAllMessages
                ? 0
                : collapsibleReadIds.filter((id) => !expandedMsgIds.has(id)).length;

              return (
                <div className="space-y-2">
                  <h1 className="min-w-0 text-base leading-snug font-semibold text-foreground sm:text-lg">
                    {thread.subject || t('mail:ai.noSubject')}
                  </h1>

                  {(collapsibleReadIds.length > 0 ||
                    hasUnsubscribe ||
                    Boolean(thread.labels?.length) ||
                    Boolean(thread.snoozed_until) ||
                    Boolean(thread.followup_triggered) ||
                    Boolean(thread.followup_at)) && (
                    <div className="flex flex-wrap items-center gap-1.5">
                      {collapsibleReadIds.length > 0 && (
                        <button
                          type="button"
                          onClick={() => {
                            if (collapsedCount > 0) {
                              setExpandAllMessages(true);
                            } else {
                              setExpandAllMessages(false);
                              setExpandedMsgIds(new Set());
                            }
                          }}
                          className="no-print inline-flex h-6 cursor-pointer items-center gap-1 rounded-md border border-border/80 bg-surface-secondary px-2 text-xs font-medium text-foreground transition-colors hover:bg-default"
                        >
                          <ChevronDown className={cn('size-3 text-muted transition-transform', collapsedCount === 0 && 'rotate-180')} />
                          {collapsedCount > 0
                            ? t('mail:threadView.expandAllMessages', { count: visibleMessages.length })
                            : t('mail:threadView.collapseReadMessages')}
                        </button>
                      )}
                      {thread.snoozed_until && (
                        <span className="inline-flex h-6 items-center gap-1 rounded-md border border-border/80 bg-surface-secondary px-2 text-xs text-muted">
                          <Clock className="size-3 shrink-0" />
                          {t('mail:threadView.snoozedUntil', { time: formatFullTime(thread.snoozed_until, i18n.language) })}
                        </span>
                      )}
                      {thread.followup_triggered ? (
                        <span className="inline-flex h-6 items-center gap-1.5 rounded-md border border-warning/60 bg-warning/12 px-2 text-xs font-medium text-warning">
                          <ClockArrowRotateLeft className="size-3 shrink-0" />
                          <span>{t('mail:threadView.followupOverdueBadge')}</span>
                          <button
                            type="button"
                            aria-label={t('mail:threadView.followupClear')}
                            onClick={() => void applyThreadFollowup(null)}
                            className="cursor-pointer rounded-full p-0.5 opacity-75 hover:opacity-100"
                          >
                            <Xmark className="size-3" />
                          </button>
                        </span>
                      ) : thread.followup_at ? (
                        <span className="inline-flex h-6 items-center gap-1.5 rounded-md border border-border/80 bg-surface-secondary px-2 text-xs text-muted">
                          <Clock className="size-3 shrink-0" />
                          <span>
                            {t('mail:threadView.followupScheduledBadge', {
                              time: formatFullTime(thread.followup_at, i18n.language),
                            })}
                          </span>
                          <button
                            type="button"
                            aria-label={t('mail:threadView.followupClear')}
                            onClick={() => void applyThreadFollowup(null)}
                            className="cursor-pointer rounded-full p-0.5 opacity-75 hover:opacity-100"
                          >
                            <Xmark className="size-3" />
                          </button>
                        </span>
                      ) : null}
                      {thread.labels?.map((lb) => (
                        <span
                          key={lb.id}
                          className="inline-flex h-6 items-center gap-1.5 rounded-md border border-border/80 bg-surface-secondary px-2 text-xs font-medium text-foreground"
                        >
                          <span
                            aria-hidden
                            className="h-3 w-1 shrink-0 rounded-xs"
                            style={{ backgroundColor: lb.color_hex }}
                          />
                          {lb.name}
                          <button
                            type="button"
                            onClick={() => void onToggleLabel(thread.id, lb.id, true)}
                            className="cursor-pointer text-muted opacity-80 hover:text-foreground hover:opacity-100"
                          >
                            <Xmark className="size-3" />
                          </button>
                        </span>
                      ))}
                      {hasUnsubscribe && (
                        <button
                          type="button"
                          disabled={unsubscribedDone || unsubscribing}
                          onClick={() => void handleUnsubscribe()}
                          className="no-print inline-flex h-6 cursor-pointer items-center gap-1 rounded-md border border-border/80 bg-surface px-2 text-xs text-muted transition-colors hover:bg-default hover:text-foreground disabled:cursor-default disabled:opacity-60"
                        >
                          {unsubscribing ? <Spinner size="sm" color="current" /> : null}
                          {unsubscribedDone ? t('mail:threadView.unsubscribed') : t('mail:threadView.oneClickUnsub')}
                        </button>
                      )}
                    </div>
                  )}
                </div>
              );
            })()}

            {backfillQuotaError && (
              <Alert status="warning" className="no-print">
                <Alert.Indicator />
                <Alert.Content className="min-w-0 flex-1">
                  <div className="flex items-start justify-between gap-2">
                    <Alert.Description className="text-xs">{backfillQuotaError}</Alert.Description>
                    {onDismissBackfillQuotaError && (
                      <CloseButton onPress={onDismissBackfillQuotaError} />
                    )}
                  </div>
                  {billingEnabled && (
                    <div className="mt-2">
                      <Button size="sm" variant="primary" onPress={openBillingUpgrade}>
                        {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                      </Button>
                    </div>
                  )}
                </Alert.Content>
              </Alert>
            )}

            {/* AI 摘要卡（完整 GFM Markdown 渲染 + 一键复制弹簧图标切换） */}
            <AnimatePresence>
              {(summaryText || summaryError) && (
                <m.div
                  initial={reduced ? { opacity: 0 } : { opacity: 0, y: -6, scale: 0.99 }}
                  animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0, scale: 1 }}
                  exit={reduced ? { opacity: 0 } : { opacity: 0, y: -6, scale: 0.99 }}
                  transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
                >
                  <Alert
                    status={
                      summaryError
                        ? summaryErrorCode
                          ? getErrorSeverity(new ApiError(402, summaryError, summaryErrorCode))
                          : 'danger'
                        : 'accent'
                    }
                  >
                    <Alert.Indicator>
                      <Sparkles className="size-4" />
                    </Alert.Indicator>
                    <Alert.Content className="min-w-0 flex-1">
                      <div className="flex items-center justify-between gap-2">
                        <Alert.Title>{t('mail:threadView.aiSummaryTitle')}</Alert.Title>
                        <div className="flex items-center gap-1">
                          {summaryText && !summaryError && (
                            <CopyButton
                              text={summaryText}
                              label={t('mail:threadView.copySummary')}
                              copiedLabel={t('mail:threadView.copiedSummary')}
                              className="size-7"
                            />
                          )}
                          <CloseButton
                            onPress={() => {
                              setSummaryText(null);
                              setSummaryError(null);
                              setSummaryErrorCode(null);
                            }}
                          />
                        </div>
                      </div>
                      {summaryError ? (
                        <>
                          <Alert.Description className="mt-1 whitespace-pre-wrap leading-relaxed">
                            {summaryError}
                          </Alert.Description>
                          {billingEnabled &&
                            summaryErrorCode &&
                            THREAD_UPGRADE_CODES.has(summaryErrorCode) && (
                              <div className="mt-2">
                                <Button size="sm" variant="primary" onPress={openBillingUpgrade}>
                                  {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                                </Button>
                              </div>
                            )}
                        </>
                      ) : summaryText ? (
                        <div className="mt-2">
                          <MarkdownContent content={summaryText} compact />
                        </div>
                      ) : null}
                    </Alert.Content>
                  </Alert>
                </m.div>
              )}
            </AnimatePresence>

            {/* 私密线程笔记面板 */}
            <AnimatePresence>
              {notesOpen && (
                <m.div
                  initial={reduced ? { opacity: 0 } : { opacity: 0, height: 0 }}
                  animate={reduced ? { opacity: 1 } : { opacity: 1, height: 'auto' }}
                  exit={reduced ? { opacity: 0 } : { opacity: 0, height: 0 }}
                  transition={reduced ? REDUCED_TRANSITION : { duration: 0.22, ease: [0.23, 1, 0.32, 1] }}
                  className="no-print overflow-hidden"
                >
                  <Surface variant="secondary" className="rounded-2xl border border-warning/30 p-3.5 space-y-2.5">
                    <div className="flex items-center justify-between text-xs font-medium text-warning">
                      <span className="flex items-center gap-1.5">
                        <Comment className="size-3.5" />
                        {t('mail:threadView.notesPrivateHeader')}
                      </span>
                      <CloseButton onPress={() => setNotesOpen(false)} />
                    </div>
                    <div className="space-y-2">
                      {notes.map((n) => (
                        <div
                          key={n.id}
                          className="flex items-start justify-between gap-2 rounded-xl bg-surface px-3 py-2 text-xs shadow-xs"
                        >
                          <div className="min-w-0 flex-1 whitespace-pre-wrap text-foreground">{n.content}</div>
                          <div className="flex shrink-0 items-center gap-0.5">
                            <Button
                              isIconOnly
                              size="sm"
                              variant="ghost"
                              aria-label={n.is_pinned ? t('mail:threadView.noteUnpinAria') : t('mail:threadView.notePinAria')}
                              className={cn('size-6 min-w-6', n.is_pinned ? 'text-warning' : 'text-muted')}
                              onPress={() => void handleTogglePinNote(n)}
                            >
                              <Pin className="size-3" />
                            </Button>
                            <Button
                              isIconOnly
                              size="sm"
                              variant="ghost"
                              aria-label={t('mail:threadView.noteDeleteAria')}
                              className="size-6 min-w-6 text-muted hover:text-danger"
                              onPress={() => void handleDeleteNote(n.id)}
                            >
                              <TrashBin className="size-3" />
                            </Button>
                          </div>
                        </div>
                      ))}
                      <div className="flex gap-2">
                        <Input
                          fullWidth
                          variant="primary"
                          value={newNoteText}
                          onChange={(e) => setNewNoteText(e.target.value)}
                          onKeyDown={(e) => {
                            if (
                              e.key === 'Enter' &&
                              !e.nativeEvent.isComposing &&
                              e.keyCode !== 229
                            ) {
                              void handleCreateNote();
                            }
                          }}
                          placeholder={t('mail:threadView.notePlaceholder')}
                        />
                        <Button
                          size="sm"
                          variant="primary"
                          isPending={savingNote}
                          isDisabled={!newNoteText.trim()}
                          onPress={() => void handleCreateNote()}
                        >
                          <Plus className="size-3.5" />
                          {t('mail:threadView.noteAddBtn')}
                        </Button>
                      </div>
                    </div>
                  </Surface>
                </m.div>
              )}
            </AnimatePresence>

            {/* 正式往来邮件消息流（多封会话默认折叠较早已读旧邮件，聚焦最新未读与待回复正文） */}
            <div className="flex flex-col gap-4">
              {visibleMessages.map((msg, index) => {
                const isLastMessage = index === visibleMessages.length - 1;
                const canCollapseMsg = visibleMessages.length > 1 && !isLastMessage && msg.is_read;
                const isMsgExpanded = !canCollapseMsg || expandAllMessages || expandedMsgIds.has(msg.id);
                const senderLabel = msg.from_name || msg.from_email;

                if (!isMsgExpanded) {
                  const collapsedPreview = (
                    msg.body_text?.trim() ||
                    (msg.body_html ? msg.body_html.replace(/<[^>]+>/g, ' ') : '')
                  )
                    .replace(/\s+/g, ' ')
                    .trim();

                  return (
                    <div key={msg.id} className="bryfo-deferred-row flex flex-col">
                      <button
                        type="button"
                        aria-expanded={false}
                        aria-label={t('mail:threadView.expandMessageAria', { sender: senderLabel })}
                        onClick={() =>
                          setExpandedMsgIds((prev) => {
                            const next = new Set(prev);
                            next.add(msg.id);
                            return next;
                          })
                        }
                        className="group flex w-full cursor-pointer items-center gap-3 rounded-xl border border-border/60 bg-surface-secondary/60 px-3 py-2 text-left transition-colors hover:bg-default/70"
                      >
                        <SenderAvatar name={msg.from_name} email={msg.from_email} size="sm" />
                        <span className="max-w-[140px] shrink-0 truncate text-xs font-medium text-foreground sm:max-w-[200px]">
                          {senderLabel}
                        </span>
                        <span className="min-w-0 flex-1 truncate text-xs text-muted">
                          {collapsedPreview || msg.subject || t('mail:threadView.noSubject')}
                        </span>
                        <div className="flex shrink-0 items-center gap-2">
                          {msg.attachments.length > 0 && (
                            <Paperclip className="size-3 text-muted" />
                          )}
                          <span className="font-mono text-[11px] whitespace-nowrap text-muted tabular-nums">
                            {formatFullTime(msg.sent_at, i18n.language)}
                          </span>
                          <ChevronDown className="size-3.5 text-muted transition-transform group-hover:text-foreground" />
                        </div>
                      </button>
                    </div>
                  );
                }

                const senderTrusted = isSenderTrusted(msg.from_email, trustedPatterns);
                const allowRemote = senderTrusted || loadedRemoteIds.has(msg.id);
                const rawBody = msg.body_html ? msg.body_html : plainTextToHtml(msg.body_text);
                const processed = processMailHtml(rawBody, {
                  allowRemoteImages: allowRemote,
                  proxyImages: true,
                  stripTrackingParams: true,
                });
                const authBadge = evaluateAuthResults(msg.auth_results);

                return (
                  <div key={msg.id} className="flex flex-col gap-3.5">
                    {index > 0 && <Separator />}
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="flex min-w-0 flex-1 gap-3">
                        <SenderHoverCard
                          name={msg.from_name}
                          email={msg.from_email}
                          onFilterBySender={onFilterBySender}
                          onComposeTo={
                            onOpenComposePrefill
                              ? (addr) => onOpenComposePrefill({ account_id: thread.account_id, to: [addr] })
                              : undefined
                          }
                        >
                          <SenderAvatar name={msg.from_name} email={msg.from_email} size="md" />
                        </SenderHoverCard>
                        <div className="flex min-w-0 flex-col">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <SenderHoverCard
                              name={msg.from_name}
                              email={msg.from_email}
                              onFilterBySender={onFilterBySender}
                              onComposeTo={
                                onOpenComposePrefill
                                  ? (addr) => onOpenComposePrefill({ account_id: thread.account_id, to: [addr] })
                                  : undefined
                              }
                            >
                              <span className="cursor-default truncate text-sm leading-tight font-medium text-foreground hover:underline decoration-border underline-offset-2">
                                {senderLabel}
                              </span>
                            </SenderHoverCard>
                            {authBadge && (
                              <Tooltip delay={200}>
                                <Tooltip.Trigger>
                                  <span
                                    className={cn(
                                      'inline-flex cursor-help items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium',
                                      authBadge.level === 'pass' && 'bg-success/15 text-success',
                                      authBadge.level === 'warn' && 'bg-warning/15 text-warning',
                                      authBadge.level === 'neutral' && 'bg-default text-muted',
                                    )}
                                  >
                                    {authBadge.level === 'pass' ? (
                                      <ShieldCheck className="size-3" />
                                    ) : authBadge.level === 'warn' ? (
                                      <ShieldExclamation className="size-3" />
                                    ) : (
                                      <Shield className="size-3" />
                                    )}
                                    {t(authBadge.labelKey)}
                                  </span>
                                </Tooltip.Trigger>
                                <Tooltip.Content className="max-w-xs">
                                  <div className="space-y-1 text-xs">
                                    <p className="font-medium">{t('mail:threadView.authTooltipTitle')}</p>
                                    <p className="font-mono text-[11px] opacity-90">
                                      {authBadge.summary || (authBadge.fallbackKey ? t(authBadge.fallbackKey) : '')}
                                    </p>
                                    {msg.auth_results?.raw && (
                                      <p className="line-clamp-3 font-mono text-[11px] opacity-70 break-all">
                                        {msg.auth_results.raw}
                                      </p>
                                    )}
                                  </div>
                                </Tooltip.Content>
                              </Tooltip>
                            )}
                          </div>
                          <span className="truncate text-xs leading-tight text-muted">
                            {msg.from_email}
                          </span>
                          <span className="mt-0.5 truncate text-xs leading-tight text-muted">
                            {t('mail:threadView.recipientPrefix')}{msg.to?.map((a) => a.email).join(', ') || thread.account_email}
                            {msg.cc?.length ? `${t('mail:threadView.ccInlinePrefix')}${msg.cc.map((a) => a.email).join(', ')}` : ''}
                          </span>
                        </div>
                      </div>

                      <div className="flex shrink-0 flex-col items-end gap-1">
                        <div className="flex items-center gap-1">
                          <span className="font-mono text-xs whitespace-nowrap text-muted tabular-nums">
                            {formatFullTime(msg.sent_at, i18n.language)}
                          </span>
                          {canCollapseMsg && (
                            <Button
                              isIconOnly
                              size="sm"
                              variant="ghost"
                              aria-label={t('mail:threadView.collapseMessageAria', { sender: senderLabel })}
                              className="no-print size-6 min-w-6 text-muted hover:text-foreground"
                              onPress={() => {
                                if (expandAllMessages) {
                                  setExpandAllMessages(false);
                                  const keepOther = new Set(
                                    visibleMessages
                                      .slice(0, -1)
                                      .filter((m) => m.is_read && m.id !== msg.id)
                                      .map((m) => m.id),
                                  );
                                  setExpandedMsgIds(keepOther);
                                } else {
                                  setExpandedMsgIds((prev) => {
                                    const next = new Set(prev);
                                    next.delete(msg.id);
                                    return next;
                                  });
                                }
                              }}
                            >
                              <ChevronDown className="size-3.5 rotate-180" />
                            </Button>
                          )}
                        </div>
                        {/* 移动端合并为带清晰文案的「操作」菜单，避免 4 个无字小箭头让人猜 */}
                        <div className="no-print sm:hidden">
                          <Dropdown>
                            <Button
                              size="sm"
                              variant="ghost"
                              aria-label={t('mail:threadView.msgActionsAria')}
                              className="h-7 gap-1 px-2 text-xs text-muted hover:text-foreground"
                            >
                              <Ellipsis className="size-3.5" />
                              {t('mail:threadView.msgActionsBtn')}
                            </Button>
                            <Dropdown.Popover placement="bottom end">
                              <Dropdown.Menu
                                aria-label={t('mail:threadView.msgActionsMenuAria')}
                                onAction={(key) => {
                                  const k = String(key);
                                  if (k === 'reply') openComposer('reply', msg);
                                  else if (k === 'reply_all') openComposer('reply_all', msg);
                                  else if (k === 'forward') openComposer('forward', msg);
                                  else if (k === 'reply_modal') openFullComposeForReply('reply', msg, false);
                                  else if (k === 'raw') void handleOpenRawModal(msg);
                                }}
                              >
                                <Dropdown.Item id="reply" textValue={t('mail:threadView.replySender')}>
                                  <ArrowShapeTurnUpLeft className="size-4 text-muted" />
                                  <HeroLabel>{t('mail:threadView.replySender')}</HeroLabel>
                                </Dropdown.Item>
                                <Dropdown.Item id="reply_all" textValue={t('mail:threadView.replyAll')}>
                                  <ArrowUturnCcwLeft className="size-4 text-muted" />
                                  <HeroLabel>{t('mail:threadView.replyAll')}</HeroLabel>
                                </Dropdown.Item>
                                <Dropdown.Item id="forward" textValue={t('mail:threadView.forwardMsg')}>
                                  <ArrowShapeTurnUpRight className="size-4 text-muted" />
                                  <HeroLabel>{t('mail:threadView.forwardMsg')}</HeroLabel>
                                </Dropdown.Item>
                                {onOpenComposePrefill && (
                                  <Dropdown.Item id="reply_modal" textValue={t('mail:threadView.expandToModalBtn')}>
                                    <ArrowUpRightFromSquare className="size-4 text-muted" />
                                    <HeroLabel>{t('mail:threadView.expandToModalBtn')}</HeroLabel>
                                  </Dropdown.Item>
                                )}
                                <Dropdown.Item id="raw" textValue={t('mail:threadView.viewRawEml')}>
                                  <FileCode className="size-4 text-muted" />
                                  <HeroLabel>{t('mail:threadView.viewRawEml')}</HeroLabel>
                                </Dropdown.Item>
                              </Dropdown.Menu>
                            </Dropdown.Popover>
                          </Dropdown>
                        </div>

                        {/* 桌面端快捷图标按钮（带悬停 Tooltip） */}
                        <div className="no-print hidden items-center gap-0.5 sm:flex">
                          <Tooltip delay={350}>
                            <Tooltip.Trigger>
                              <Button
                                isIconOnly
                                size="sm"
                                variant="ghost"
                                aria-label={t('mail:threadView.reply')}
                                className="size-7 min-w-7 text-muted hover:text-foreground"
                                onPress={() => openComposer('reply', msg)}
                              >
                                <ArrowShapeTurnUpLeft className="size-3.5" />
                              </Button>
                            </Tooltip.Trigger>
                            <Tooltip.Content><p className="text-xs">{t('mail:threadView.reply')}</p></Tooltip.Content>
                          </Tooltip>
                          <Tooltip delay={350}>
                            <Tooltip.Trigger>
                              <Button
                                isIconOnly
                                size="sm"
                                variant="ghost"
                                aria-label={t('mail:threadView.replyAll')}
                                className="size-7 min-w-7 text-muted hover:text-foreground"
                                onPress={() => openComposer('reply_all', msg)}
                              >
                                <ArrowUturnCcwLeft className="size-3.5" />
                              </Button>
                            </Tooltip.Trigger>
                            <Tooltip.Content><p className="text-xs">{t('mail:threadView.replyAll')}</p></Tooltip.Content>
                          </Tooltip>
                          <Tooltip delay={350}>
                            <Tooltip.Trigger>
                              <Button
                                isIconOnly
                                size="sm"
                                variant="ghost"
                                aria-label={t('mail:threadView.forward')}
                                className="size-7 min-w-7 text-muted hover:text-foreground"
                                onPress={() => openComposer('forward', msg)}
                              >
                                <ArrowShapeTurnUpRight className="size-3.5" />
                              </Button>
                            </Tooltip.Trigger>
                            <Tooltip.Content><p className="text-xs">{t('mail:threadView.forward')}</p></Tooltip.Content>
                          </Tooltip>
                          {onOpenComposePrefill && (
                            <Tooltip delay={350}>
                              <Tooltip.Trigger>
                                <Button
                                  isIconOnly
                                  size="sm"
                                  variant="ghost"
                                  aria-label={t('mail:threadView.expandToModalBtn')}
                                  className="size-7 min-w-7 text-muted hover:text-foreground"
                                  onPress={() => openFullComposeForReply('reply', msg, false)}
                                >
                                  <ArrowUpRightFromSquare className="size-3.5" />
                                </Button>
                              </Tooltip.Trigger>
                              <Tooltip.Content><p className="text-xs">{t('mail:threadView.expandToModalBtn')}</p></Tooltip.Content>
                            </Tooltip>
                          )}
                          <Tooltip delay={350}>
                            <Tooltip.Trigger>
                              <Button
                                isIconOnly
                                size="sm"
                                variant="ghost"
                                aria-label={t('mail:threadView.viewRaw')}
                                className="size-7 min-w-7 text-muted hover:text-foreground"
                                onPress={() => void handleOpenRawModal(msg)}
                              >
                                <FileCode className="size-3.5" />
                              </Button>
                            </Tooltip.Trigger>
                            <Tooltip.Content><p className="text-xs">{t('mail:threadView.viewRawEml')}</p></Tooltip.Content>
                          </Tooltip>
                        </div>
                      </div>
                    </div>

                    {/* Proton 级隐私反追踪横幅 */}
                    {processed.blockedImageCount > 0 ? (
                      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-default/40 px-3 py-2 text-xs">
                        <div className="flex min-w-0 items-center gap-2 text-muted">
                          <ShieldCheck className="size-4 shrink-0 text-accent" />
                          <span className="leading-snug">
                            {t('mail:threadView.blockedImagesPrefix')}{' '}
                            <strong className="text-foreground">{processed.blockedImageCount}</strong>{' '}
                            {t('mail:threadView.blockedImagesUnit')}
                            {processed.trackerCount > 0 ? (
                              <>
                                {t('mail:threadView.blockedTrackersPrefix')}{' '}
                                <strong className="text-warning">{processed.trackerCount}</strong>{' '}
                                {t('mail:threadView.blockedTrackersSuffix')}
                              </>
                            ) : null}
                            {processed.strippedLinkCount > 0
                              ? t('mail:threadView.strippedLinksInline', { count: processed.strippedLinkCount })
                              : ''}
                          </span>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <Button
                            size="sm"
                            variant="secondary"
                            className="h-7 px-2.5 text-xs"
                            onPress={() =>
                              setLoadedRemoteIds((prev) => {
                                const next = new Set(prev);
                                next.add(msg.id);
                                return next;
                              })
                            }
                          >
                            <Picture className="size-3.5" />
                            {t('mail:threadView.loadRemoteImages')}
                          </Button>
                          {msg.from_email && (
                            <Button
                              size="sm"
                              variant="ghost"
                              isPending={trustingSender === msg.from_email}
                              className="h-7 px-2 text-xs text-muted hover:text-foreground"
                              onPress={() => void handleTrustSender(msg.from_email)}
                            >
                              {t('mail:threadView.alwaysTrustSender')}
                            </Button>
                          )}
                        </div>
                      </div>
                    ) : processed.totalRemoteImages > 0 || processed.strippedLinkCount > 0 ? (
                      <div className="flex flex-wrap items-center gap-2 text-[11px] text-muted">
                        <ShieldCheck className="size-3.5 shrink-0 text-success" />
                        <span>
                          {processed.totalRemoteImages > 0
                            ? t('mail:threadView.proxiedImagesNotice', { count: processed.totalRemoteImages })
                            : ''}
                          {processed.totalRemoteImages > 0 && processed.strippedLinkCount > 0 ? ' · ' : ''}
                          {processed.strippedLinkCount > 0
                            ? t('mail:threadView.strippedLinksNotice', { count: processed.strippedLinkCount })
                            : ''}
                        </span>
                      </div>
                    ) : null}

                    <SandboxedMailBody
                      html={processed.html}
                      lightPaper={lightPaper}
                      theme={resolvedTheme}
                      senderTrusted={senderTrusted}
                      lazy={!isLastMessage && index > 0}
                      onSuspiciousLink={setSuspiciousLink}
                      onMailtoClick={
                        onOpenComposePrefill
                          ? (mailtoUri) => {
                              const parsed = parseMailtoUri(mailtoUri);
                              onOpenComposePrefill({
                                account_id: thread.account_id,
                                to: parsed.to,
                                cc: parsed.cc.length > 0 ? parsed.cc : undefined,
                                bcc: parsed.bcc.length > 0 ? parsed.bcc : undefined,
                                subject: parsed.subject,
                                body_text: parsed.body,
                                body_html: parsed.body ? plainTextToHtml(parsed.body) : undefined,
                              });
                            }
                          : undefined
                      }
                    />

                    {msg.calendar_event && (
                      <Suspense fallback={null}>
                        <CalendarInviteCard
                          messageId={msg.id}
                          event={msg.calendar_event}
                          currentUserEmail={thread.account_email}
                        />
                      </Suspense>
                    )}

                    {msg.attachments.length > 0 && (
                      <div className="flex flex-wrap gap-2 pt-1">
                        {msg.attachments.map((att) => {
                          const previewable = isPreviewableAttachment(att);
                          const downloadHref = api.getAttachmentUrl(att.id, false, true);
                          if (previewable) {
                            return (
                              <div
                                key={att.id}
                                className="inline-flex items-center overflow-hidden rounded-xl border border-border bg-default/50 text-xs text-foreground"
                              >
                                <button
                                  type="button"
                                  aria-label={t('mail:attachment.previewAria', { filename: att.filename })}
                                  onClick={() => setPreviewAttachment(att)}
                                  className="inline-flex cursor-pointer items-center gap-2 px-3 py-1.5 transition-colors hover:bg-default"
                                >
                                  <Eye className="size-3.5 text-accent" />
                                  <span className="max-w-[180px] truncate font-medium">{att.filename}</span>
                                  <span className="font-mono text-[11px] text-muted">
                                    {formatBytes(att.size_bytes)}
                                  </span>
                                  {att.stored_remotely && (
                                    <Chip size="sm" variant="soft" color="accent">
                                      {t('mail:attachment.remoteOnDemand')}
                                    </Chip>
                                  )}
                                </button>
                                <a
                                  href={downloadHref}
                                  download={att.filename}
                                  aria-label={t('mail:attachment.downloadAria', { filename: att.filename })}
                                  className="inline-flex h-full items-center border-l border-border/70 px-2.5 py-1.5 text-muted transition-colors hover:bg-default hover:text-foreground"
                                >
                                  <ArrowDownToLine className="size-3.5" />
                                </a>
                              </div>
                            );
                          }
                          return (
                            <a
                              key={att.id}
                              href={downloadHref}
                              download={att.filename}
                              aria-label={t('mail:attachment.downloadAria', { filename: att.filename })}
                              className="inline-flex items-center gap-2 rounded-xl border border-border bg-default/50 px-3 py-1.5 text-xs text-foreground transition-colors hover:bg-default"
                            >
                              <Paperclip className="size-3.5 text-muted" />
                              <span className="max-w-[180px] truncate font-medium">{att.filename}</span>
                              <span className="font-mono text-[11px] text-muted">{formatBytes(att.size_bytes)}</span>
                              {att.stored_remotely && (
                                <Chip size="sm" variant="soft" color="accent">
                                  {t('mail:attachment.remoteOnDemand')}
                                </Chip>
                              )}
                              <ArrowDownToLine className="size-3.5 text-muted" />
                            </a>
                          );
                        })}
                      </div>
                    )}
                  </div>
                );
              })}

              {!replyOpen && aiPreDrafts.length > 0 && (
                <div className="no-print space-y-2.5 border-t border-dashed border-accent/35 pt-4">
                  {aiPreDrafts.map((d) => {
                    const toSummary = (d.to ?? [])
                      .map((a) => a.name || a.email)
                      .filter(Boolean)
                      .join(', ');
                    const plainFromHtml = d.body_html
                      ? d.body_html.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ').trim()
                      : '';
                    const snippetLine =
                      d.body_text?.trim().replace(/\s+/g, ' ').slice(0, 220) ||
                      plainFromHtml.slice(0, 220) ||
                      d.subject ||
                      t('mail:threadView.unsentDraftNotice');

                    return (
                      <Surface
                        key={d.id}
                        variant="secondary"
                        className="space-y-2.5 rounded-2xl border border-accent/35 bg-accent/5 p-4"
                      >
                        <div className="flex flex-wrap items-start justify-between gap-3">
                          <div className="min-w-0 flex-1 space-y-1.5">
                            <div className="flex flex-wrap items-center gap-2">
                              <Sparkles className="size-4 shrink-0 text-accent" />
                              <span className="text-xs font-semibold text-foreground">
                                {t('mail:threadView.aiPreDraftTitle')}
                              </span>
                              {toSummary && (
                                <span className="truncate text-xs text-muted">
                                  · {t('mail:threadView.recipientPrefix')}
                                  {toSummary}
                                </span>
                              )}
                            </div>
                            <p className="line-clamp-3 text-xs leading-relaxed text-muted">
                              {snippetLine}
                            </p>
                          </div>

                          <div className="flex shrink-0 items-center gap-1.5">
                            <Button
                              size="sm"
                              variant="danger-soft"
                              isPending={discardingDraftId === d.id}
                              onPress={() => void handleDiscardDraft(d)}
                            >
                              <TrashBin className="size-3.5" />
                              {t('mail:threadView.aiPreDraftDiscardBtn')}
                            </Button>
                            <Button
                              size="sm"
                              variant="primary"
                              onPress={() => handleResumeDraft(d)}
                            >
                              <PencilToLine className="size-3.5" />
                              {t('mail:threadView.aiPreDraftReviewBtn')}
                            </Button>
                          </div>
                        </div>
                      </Surface>
                    );
                  })}
                </div>
              )}

              {regularThreadDrafts.length > 0 && (
                <div className="no-print space-y-2.5 border-t border-dashed border-border pt-4">
                  <div className="flex items-center gap-2 text-xs font-medium text-muted">
                    <PencilToLine className="size-3.5 text-warning" />
                    <span>
                      {t('mail:threadView.draftSectionTitle', { count: regularThreadDrafts.length })}
                    </span>
                  </div>
                  {regularThreadDrafts.map((d) => {
                    const isFailed = d.send_status === 'failed';
                    const isScheduled =
                      d.send_status === 'scheduled' || Boolean(d.scheduled_send_at);
                    const toSummary = (d.to ?? [])
                      .map((a) => a.name || a.email)
                      .filter(Boolean)
                      .join(', ');
                    const previewLine =
                      d.body_text?.trim().replace(/\s+/g, ' ').slice(0, 140) ||
                      d.subject ||
                      t('mail:threadView.unsentDraftNotice');

                    return (
                      <Surface
                        key={d.id}
                        variant="secondary"
                        className={cn(
                          'rounded-2xl border p-3.5 space-y-2',
                          isFailed
                            ? 'border-danger/35 bg-danger/5'
                            : isScheduled
                              ? 'border-accent/35 bg-accent/5'
                              : 'border-warning/35 bg-warning/5',
                        )}
                      >
                        <div className="flex flex-wrap items-start justify-between gap-2">
                          <div className="min-w-0 flex-1 space-y-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Chip
                                size="sm"
                                variant="soft"
                                color={isFailed ? 'danger' : isScheduled ? 'accent' : 'warning'}
                              >
                                {isFailed ? (
                                  <TriangleExclamation className="size-3" />
                                ) : isScheduled ? (
                                  <Clock className="size-3" />
                                ) : (
                                  <PencilToLine className="size-3" />
                                )}
                                {isFailed
                                  ? t('mail:threadView.draftStatusFailed')
                                  : isScheduled
                                    ? t('mail:threadView.draftStatusScheduled')
                                    : t('mail:threadView.draftStatusUnsent')}
                              </Chip>
                              {d.from_alias && (
                                <span className="font-mono text-[11px] text-muted">
                                  {d.from_alias}
                                </span>
                              )}
                              {toSummary && (
                                <span className="truncate text-xs text-muted">
                                  {t('mail:threadView.recipientPrefix')}
                                  {toSummary}
                                </span>
                              )}
                            </div>

                            <div className="truncate text-xs font-medium text-foreground">
                              {d.subject || t('mail:ai.noSubject')}
                            </div>

                            {isFailed && d.send_error ? (
                              <p className="text-xs break-words text-danger">{d.send_error}</p>
                            ) : (
                              <p className="line-clamp-2 text-xs text-muted">{previewLine}</p>
                            )}

                            <div className="text-[11px] text-muted">
                              {isScheduled && d.scheduled_send_at
                                ? t('mail:threadView.draftScheduledAt', {
                                    time: formatFullTime(d.scheduled_send_at, i18n.language),
                                  })
                                : d.updated_at
                                  ? t('mail:threadView.draftUpdatedAt', {
                                      time: formatFullTime(d.updated_at, i18n.language),
                                    })
                                  : null}
                            </div>
                          </div>

                          <div className="flex shrink-0 items-center gap-1.5">
                            <Button
                              size="sm"
                              variant="danger-soft"
                              isPending={discardingDraftId === d.id}
                              onPress={() => void handleDiscardDraft(d)}
                            >
                              <TrashBin className="size-3.5" />
                              {t('mail:threadView.draftDiscardBtn')}
                            </Button>
                            <Button
                              size="sm"
                              variant={isFailed ? 'primary' : 'secondary'}
                              onPress={() => handleResumeDraft(d)}
                            >
                              <PencilToLine className="size-3.5" />
                              {isFailed
                                ? t('mail:threadView.resumeFailedDraftBtn')
                                : t('mail:threadView.draftContinueEditBtn')}
                            </Button>
                          </div>
                        </div>
                      </Surface>
                    );
                  })}
                </div>
              )}
            </div>

            {/* 内联回复 / 全部回复 / 转发编辑区 */}
            <AnimatePresence>
              {replyOpen && (replyTargetMsg ?? lastMsg) && (
                <m.div
                  ref={replyBoxRef}
                  initial={reduced ? { opacity: 0 } : { opacity: 0, y: 10 }}
                  animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
                  exit={reduced ? { opacity: 0 } : { opacity: 0, y: 10 }}
                  transition={reduced ? REDUCED_TRANSITION : { duration: 0.22, ease: [0.23, 1, 0.32, 1] }}
                  className="no-print"
                >
                  <Surface variant="secondary" className="space-y-2.5 rounded-2xl border border-border p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="inline-flex h-6 shrink-0 items-center rounded-md border border-border/80 bg-surface px-2 text-xs font-semibold text-foreground">
                          {replyMode === 'reply'
                            ? t('mail:threadView.reply')
                            : replyMode === 'reply_all'
                              ? t('mail:threadView.replyAll')
                              : t('mail:threadView.forward')}
                        </span>
                        {sendAsAliases.length > 0 ? (
                          <Select
                            aria-label={t('mail:threadView.fromAliasAria')}
                            placeholder={t('mail:threadView.primaryEmailPlaceholder')}
                            variant="secondary"
                            style={{ width: 'auto' }}
                            className="min-w-0 max-w-[220px] sm:max-w-[260px]"
                            value={replyFromAlias || thread.account_email}
                            onChange={(val) => {
                              const picked = String(val ?? '');
                              setReplyFromAlias(picked === thread.account_email ? '' : picked);
                            }}
                          >
                            <Select.Trigger className="h-8 max-w-full gap-2 overflow-hidden px-2.5 text-xs">
                              <At className="size-3.5 shrink-0 text-muted" />
                              <Select.Value className="min-w-0 flex-1 truncate pr-1 text-left" />
                              <Select.Indicator className="shrink-0" />
                            </Select.Trigger>
                            <Select.Popover>
                              <ListBox>
                                <ListBox.Item
                                  id={thread.account_email}
                                  textValue={thread.account_email}
                                >
                                  <HeroLabel>{t('mail:threadView.defaultEmailOption', { email: thread.account_email })}</HeroLabel>
                                </ListBox.Item>
                                {sendAsAliases.map((al) => (
                                  <ListBox.Item key={al} id={al} textValue={al}>
                                    <HeroLabel>{al}</HeroLabel>
                                  </ListBox.Item>
                                ))}
                              </ListBox>
                            </Select.Popover>
                          </Select>
                        ) : (
                          <span className="truncate">
                            {t('mail:threadView.fromAccountPrefix')}<strong className="text-foreground">{thread.account_email}</strong>
                          </span>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-1">
                        {aliasProviderQuery.data?.configured && (
                          <Tooltip delay={300}>
                            <Tooltip.Trigger>
                              <Button
                                size="sm"
                                variant="ghost"
                                isPending={generatingAlias}
                                className="h-8 px-2 text-xs text-muted hover:text-foreground"
                                onPress={() => void handleGeneratePrivacyAlias()}
                              >
                                {generatingAlias ? <Spinner size="sm" color="current" /> : <Shield className="size-3.5" />}
                                {t('mail:threadView.privacyAliasBtn')}
                              </Button>
                            </Tooltip.Trigger>
                            <Tooltip.Content><p className="text-xs">{t('mail:threadView.privacyAliasTooltip')}</p></Tooltip.Content>
                          </Tooltip>
                        )}

                        {templates.length > 0 && (
                          <Select
                            aria-label={t('mail:threadView.insertTemplateAria')}
                            placeholder={t('mail:threadView.insertTemplateAria')}
                            variant="secondary"
                            style={{ width: 'auto' }}
                            className="min-w-0 max-w-[136px]"
                            value={null}
                            onChange={(val) => {
                              const tpl = templates.find((item) => item.id === String(val));
                              if (tpl) {
                                setEditorExtHTML(sanitizeQuotedMailHtml(tpl.body_html));
                                setEditorExtVer((v) => v + 1);
                              }
                            }}
                          >
                            <Select.Trigger className="h-8 max-w-full gap-1.5 overflow-hidden px-2.5 text-xs">
                              <FileCode className="size-3.5 shrink-0 text-muted" />
                              <Select.Value className="min-w-0 flex-1 truncate text-left" />
                              <Select.Indicator className="shrink-0" />
                            </Select.Trigger>
                            <Select.Popover>
                              <ListBox>
                                {templates.map((tpl) => (
                                  <ListBox.Item key={tpl.id} id={tpl.id} textValue={tpl.name}>
                                    <HeroLabel>{tpl.name}</HeroLabel>
                                  </ListBox.Item>
                                ))}
                              </ListBox>
                            </Select.Popover>
                          </Select>
                        )}

                        <Button
                          size="sm"
                          variant={aiPromptOpen ? 'secondary' : 'ghost'}
                          className="h-8 px-2 text-xs text-accent"
                          onPress={() => setAiPromptOpen((v) => !v)}
                        >
                          <Sparkles className="size-3.5" />
                          {t('mail:threadView.aiWriteBtn')}
                        </Button>
                        {onOpenComposePrefill && (
                          <Tooltip delay={300}>
                            <Tooltip.Trigger>
                              <Button
                                isIconOnly
                                size="sm"
                                variant="ghost"
                                aria-label={t('mail:threadView.expandToModalBtn')}
                                className="size-7 min-w-7 text-muted hover:text-foreground"
                                onPress={() => openFullComposeForReply(replyMode, replyTargetMsg ?? lastMsg, true)}
                              >
                                <ArrowUpRightFromSquare className="size-3.5" />
                              </Button>
                            </Tooltip.Trigger>
                            <Tooltip.Content>
                              <p className="text-xs">{t('mail:threadView.expandToModalBtn')}</p>
                            </Tooltip.Content>
                          </Tooltip>
                        )}
                        <CloseButton
                          onPress={() => {
                            saveInlineReplySnapshot(thread.id, null);
                            setReplyOpen(false);
                          }}
                        />
                      </div>
                    </div>

                    {lastPrivacyAlias && (
                      <div className="flex items-center justify-between gap-2 rounded-xl border border-accent/25 bg-accent/5 px-3 py-1.5 text-xs">
                        <span className="truncate font-mono text-foreground">
                          {t('mail:threadView.privacyAliasGenerated', { email: lastPrivacyAlias })}
                        </span>
                        <Button
                          size="sm"
                          variant="ghost"
                          className="h-6 px-2 text-xs"
                          onPress={() => {
                            void navigator.clipboard.writeText(lastPrivacyAlias);
                            toast.success(t('mail:threadView.privacyAliasCopied'));
                          }}
                        >
                          <Copy className="size-3" />
                          {t('mail:threadView.copyBtn')}
                        </Button>
                      </div>
                    )}

                    {/* 收件人 / 抄送 / 密送 / 主题（单行紧凑水平排布） */}
                    <div className="space-y-2">
                      <div className="flex items-center gap-2">
                        <TextField
                          className="flex min-w-0 flex-1 flex-row items-center gap-2"
                          name="reply-to"
                          value={replyToRaw}
                          onChange={setReplyToRaw}
                        >
                          <HeroLabel className="shrink-0 text-xs text-muted">{t('mail:threadView.toLabel')}</HeroLabel>
                          <Input
                            placeholder={t('mail:threadView.toPlaceholder')}
                            variant="primary"
                            className="h-8 min-w-0 flex-1 text-xs"
                          />
                        </TextField>
                        {!replyShowCcBcc && (
                          <Button size="sm" variant="ghost" className="h-8 shrink-0 px-2 text-xs" onPress={() => setReplyShowCcBcc(true)}>
                            {t('mail:threadView.ccBccBtn')}
                          </Button>
                        )}
                      </div>

                      {replyShowCcBcc && (
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                          <TextField className="flex flex-row items-center gap-2" name="reply-cc" value={replyCcRaw} onChange={setReplyCcRaw}>
                            <HeroLabel className="shrink-0 text-xs text-muted">{t('mail:threadView.ccLabel')}</HeroLabel>
                            <Input placeholder={t('mail:threadView.optionalCommaPlaceholder')} variant="primary" className="h-8 min-w-0 flex-1 text-xs" />
                          </TextField>
                          <TextField className="flex flex-row items-center gap-2" name="reply-bcc" value={replyBccRaw} onChange={setReplyBccRaw}>
                            <HeroLabel className="shrink-0 text-xs text-muted">{t('mail:threadView.bccLabel')}</HeroLabel>
                            <Input placeholder={t('mail:threadView.optionalCommaPlaceholder')} variant="primary" className="h-8 min-w-0 flex-1 text-xs" />
                          </TextField>
                        </div>
                      )}

                      {replyMode === 'forward' && (
                        <TextField className="flex flex-row items-center gap-2" name="reply-subject" value={replySubject} onChange={setReplySubject}>
                          <HeroLabel className="shrink-0 text-xs text-muted">{t('mail:threadView.subjectLabel')}</HeroLabel>
                          <Input placeholder={t('mail:threadView.forwardSubjectPlaceholder')} variant="primary" className="h-8 min-w-0 flex-1 text-xs" />
                        </TextField>
                      )}
                    </div>

                    {aiPromptOpen && (
                      <div className="flex items-center gap-2">
                        <Input
                          fullWidth
                          variant="primary"
                          value={aiInstruction}
                          onChange={(e) => setAiInstruction(e.target.value)}
                          onKeyDown={(e) => {
                            if (
                              e.key === 'Enter' &&
                              !e.nativeEvent.isComposing &&
                              e.keyCode !== 229
                            ) {
                              void handleReplyAIAssist();
                            }
                          }}
                          placeholder={t('mail:threadView.aiPromptPlaceholder')}
                        />
                        <Button
                          size="sm"
                          variant="primary"
                          isPending={aiAssisting}
                          isDisabled={!aiInstruction.trim()}
                          onPress={() => void handleReplyAIAssist()}
                        >
                          <MagicWand className="size-3.5" />
                          {t('mail:threadView.generateBtn')}
                        </Button>
                      </div>
                    )}

                    <ErrorBoundary variant="inline">
                      <Suspense
                        fallback={
                          <div className="flex min-h-[96px] items-center justify-center rounded-xl border border-border bg-background/60">
                            <Spinner size="sm" />
                          </div>
                        }
                      >
                        <RichEditor
                          placeholder={
                            replyMode === 'forward'
                              ? t('mail:threadView.forwardEditorPlaceholder')
                              : t('mail:threadView.replyEditorPlaceholder')
                          }
                          minHeightClass="min-h-[96px] [--tiptap-min-h:96px]"
                          externalHTML={editorExtHTML}
                          externalVersion={editorExtVer}
                          onChange={handleReplyChange}
                          onShortcutSend={() => void submitReply()}
                          onUploadedAttachment={(att) => setReplyAttachments((prev) => [...prev, att])}
                        />
                      </Suspense>
                    </ErrorBoundary>

                    {/* 转发原附件快捷携带 */}
                    {forwardableOrigAtts.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5 rounded-xl bg-background/60 px-2.5 py-2 text-xs">
                        <span className="text-muted">{t('mail:threadView.origAttachmentsPrefix')}</span>
                        {forwardableOrigAtts.map((att) => {
                          const carried = carriedOrigAttIds.has(att.id);
                          const busy = carryingOrigAttId === att.id;
                          return (
                            <Button
                              key={att.id}
                              size="sm"
                              variant={carried ? 'tertiary' : 'secondary'}
                              isDisabled={carried}
                              isPending={busy}
                              className="h-6 px-2 text-[11px]"
                              onPress={() => void handleCarryOriginalAttachment(att)}
                            >
                              <Paperclip className="size-3" />
                              <span className="max-w-[140px] truncate">{att.filename}</span>
                              <span>{carried ? t('mail:threadView.attAttached') : t('mail:threadView.attCarry')}</span>
                            </Button>
                          );
                        })}
                      </div>
                    )}

                    {/* 已上传附件列表（DropZone 弹簧布局重排） */}
                    {replyAttachments.length > 0 && (
                      <div className="flex flex-wrap gap-1.5">
                        <AnimatePresence initial={false}>
                          {replyAttachments.map((att) => (
                            <m.div
                              key={att.id}
                              layout={!reduced}
                              initial={reduced ? { opacity: 0 } : { opacity: 0, scale: 0.9 }}
                              animate={reduced ? { opacity: 1 } : { opacity: 1, scale: 1 }}
                              exit={reduced ? { opacity: 0 } : { opacity: 0, scale: 0.85 }}
                              transition={
                                reduced ? REDUCED_TRANSITION : { layout: MOTION_SPRING.soft, opacity: { duration: 0.16 } }
                              }
                            >
                              <Chip size="sm" variant="soft" className="gap-1.5 pr-1">
                                <Paperclip className="size-3 text-muted" />
                                <Chip.Label className="max-w-[160px] truncate">{att.filename}</Chip.Label>
                                {att.size_bytes > 0 && (
                                  <span className="font-mono text-[11px] text-muted">{formatBytes(att.size_bytes)}</span>
                                )}
                                <button
                                  type="button"
                                  onClick={() =>
                                    setReplyAttachments((prev) => prev.filter((x) => x.id !== att.id))
                                  }
                                  className="cursor-pointer rounded-full p-0.5 text-muted hover:text-danger"
                                >
                                  <Xmark className="size-3" />
                                </button>
                              </Chip>
                            </m.div>
                          ))}
                        </AnimatePresence>
                      </div>
                    )}

                    {sendError && (
                      <Alert
                        status={
                          sendErrorCode
                            ? getErrorSeverity(new ApiError(402, sendError, sendErrorCode))
                            : 'danger'
                        }
                      >
                        <Alert.Indicator />
                        <Alert.Content>
                          <Alert.Description>{sendError}</Alert.Description>
                          {billingEnabled && sendErrorCode && THREAD_UPGRADE_CODES.has(sendErrorCode) && (
                            <div className="mt-2">
                              <Button size="sm" variant="primary" onPress={openBillingUpgrade}>
                                {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                              </Button>
                            </div>
                          )}
                        </Alert.Content>
                      </Alert>
                    )}

                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-1.5">
                        <input
                          ref={replyFileInputRef}
                          type="file"
                          multiple
                          onChange={(e) => void handleReplyFileSelect(e)}
                          className="hidden"
                        />
                        <Button
                          size="sm"
                          variant="ghost"
                          isPending={replyUploading}
                          onPress={() => replyFileInputRef.current?.click()}
                        >
                          {replyUploading ? <Spinner size="sm" color="current" /> : <Paperclip className="size-3.5" />}
                          {t('mail:threadView.uploadAttachment')}
                        </Button>
                        {(threadAccount?.signature_html || threadAccount?.signature_text) && (
                          <Button
                            size="sm"
                            variant="ghost"
                            className="text-xs text-muted hover:text-foreground"
                            onPress={() => {
                              const sig = buildAccountSignatureHtml(threadAccount);
                              if (!sig) return;
                              setEditorExtHTML(`${replyHTML}${sig}`);
                              setEditorExtVer((v) => v + 1);
                            }}
                          >
                            {t('mail:threadView.insertSignature')}
                          </Button>
                        )}
                      </div>

                      <div className="flex items-center gap-2">
                        <Button
                          size="sm"
                          variant="tertiary"
                          onPress={() => {
                            saveInlineReplySnapshot(thread.id, null);
                            setReplyOpen(false);
                          }}
                        >
                          {t('mail:threadView.cancelBtn')}
                        </Button>
                        <Button size="sm" variant="primary" isPending={sending} onPress={() => void submitReply()}>
                          {sending ? <Spinner size="sm" color="current" /> : <PaperPlane className="size-3.5" />}
                          {replyMode === 'forward' ? t('mail:threadView.sendForwardBtn') : t('mail:threadView.sendReplyBtn')}
                        </Button>
                      </div>
                    </div>
                  </Surface>
                </m.div>
              )}
            </AnimatePresence>
          </div>
        </ScrollShadow>

        {/* 移动端底部拇指可达操作栏 */}
        {!replyOpen && (
          <div className="no-print flex items-center gap-1.5 border-t border-border/70 pt-2.5 pb-[max(0.25rem,env(safe-area-inset-bottom))] md:hidden">
            <Button
              size="sm"
              variant="primary"
              className="flex-1 gap-1 text-xs"
              onPress={() => openComposer('reply')}
            >
              <ArrowShapeTurnUpLeft className="size-3.5" />
              {t('mail:threadView.reply')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              className="flex-1 gap-1 text-xs"
              onPress={() => openComposer('reply_all')}
            >
              <ArrowUturnCcwLeft className="size-3.5" />
              {t('mail:threadView.replyAll')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              className="gap-1 px-2.5 text-xs"
              onPress={() => openComposer('forward')}
            >
              <ArrowShapeTurnUpRight className="size-3.5" />
              {t('mail:threadView.forward')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              isPending={summarizing}
              className="gap-1 px-2.5 text-xs text-accent"
              onPress={() => void handleSummarize()}
            >
              {summarizing ? <Spinner size="sm" color="current" /> : <Sparkles className="size-3.5" />}
              {t('mail:threadView.mobileSummarizeBtn')}
            </Button>
          </div>
        )}
      </div>

      {/* 外链钓鱼二次确认弹窗 */}
      <AlertDialog.Backdrop
        isOpen={Boolean(suspiciousLink)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setSuspiciousLink(null);
        }}
      >
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[460px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning">
                <TriangleExclamation className="size-5" />
              </AlertDialog.Icon>
              <AlertDialog.Heading>{t('mail:threadView.phishingTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-3 text-xs leading-relaxed">
              <p className="text-muted">
                {suspiciousLink?.reason || t('mail:threadView.phishingDefaultReason')}
              </p>
              <div className="space-y-1.5 rounded-xl border border-border bg-default/40 p-3">
                {suspiciousLink?.displayHost && (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted">{t('mail:threadView.phishingDisplayHost')}</span>
                    <span className="font-mono font-medium text-foreground">{suspiciousLink.displayHost}</span>
                  </div>
                )}
                {suspiciousLink?.targetHost && (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted">{t('mail:threadView.phishingTargetHost')}</span>
                    <span className="font-mono font-semibold text-warning">{suspiciousLink.targetHost}</span>
                  </div>
                )}
                <div className="border-t border-border pt-1.5">
                  <div className="text-[11px] text-muted">{t('mail:threadView.phishingFullUrl')}</div>
                  <div className="mt-0.5 font-mono text-[11px] break-all text-foreground">
                    {suspiciousLink?.targetUrl}
                  </div>
                </div>
              </div>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                {t('mail:threadView.phishingCancel')}
              </Button>
              <Button
                variant="danger-soft"
                onPress={() => {
                  const url = suspiciousLink?.targetUrl;
                  setSuspiciousLink(null);
                  if (url) {
                    window.open(url, '_blank', 'noopener,noreferrer');
                  }
                }}
              >
                {t('mail:threadView.phishingProceed')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* 非静默退订引导弹窗 */}
      <AlertDialog.Backdrop
        isOpen={Boolean(unsubDialog)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setUnsubDialog(null);
        }}
      >
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[440px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="accent" />
              <AlertDialog.Heading>{t('mail:threadView.unsubModalTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="space-y-2.5 text-xs leading-relaxed">
              <p className="text-muted">{unsubDialog?.message}</p>
              {(unsubDialog?.url || unsubDialog?.mailto) && (
                <div className="rounded-xl border border-border bg-default/40 p-2.5 font-mono text-[11px] break-all text-foreground">
                  {unsubDialog.url || unsubDialog.mailto}
                </div>
              )}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                {t('mail:threadView.closeBtn')}
              </Button>
              {unsubDialog?.method === 'mailto' && unsubDialog.mailto ? (
                <Button
                  variant="primary"
                  onPress={() => {
                    const parsed = parseMailtoUri(unsubDialog.mailto!);
                    setUnsubDialog(null);
                    if (onOpenComposePrefill) {
                      onOpenComposePrefill({
                        account_id: thread.account_id,
                        to: parsed.to,
                        cc: parsed.cc.length > 0 ? parsed.cc : undefined,
                        bcc: parsed.bcc.length > 0 ? parsed.bcc : undefined,
                        subject: parsed.subject || 'Unsubscribe',
                        body_text: parsed.body || 'Unsubscribe',
                        body_html: `<p>${escapeHtml(parsed.body || 'Unsubscribe')}</p>`,
                      });
                    } else {
                      window.location.href = unsubDialog.mailto!;
                    }
                  }}
                >
                  {t('mail:threadView.unsubOpenCompose')}
                </Button>
              ) : unsubDialog?.url ? (
                <Button
                  variant="primary"
                  onPress={() => {
                    const url = unsubDialog.url!;
                    setUnsubDialog(null);
                    window.open(url, '_blank', 'noopener,noreferrer');
                  }}
                >
                  {t('mail:threadView.unsubOpenPage')}
                </Button>
              ) : null}
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* 永久删除确认弹窗 */}
      <AlertDialog.Backdrop
        isOpen={permDeleteOpen}
        variant="opaque"
        onOpenChange={setPermDeleteOpen}
      >
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('mail:threadView.permDeleteTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs leading-relaxed text-muted">
              {t('mail:threadView.permDeleteDesc')}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                {t('mail:threadView.cancelBtn')}
              </Button>
              <HoldConfirmButton
                duration={1000}
                disabled={permDeleting}
                holdingLabel={t('mail:threadView.permDeleteHolding')}
                ariaLabel={t('mail:threadView.permDeleteHoldAria')}
                onConfirm={() => {
                  if (!onPermanentDelete) return;
                  setPermDeleting(true);
                  void onPermanentDelete(thread.id)
                    .then(() => setPermDeleteOpen(false))
                    .finally(() => setPermDeleting(false));
                }}
              >
                {t('mail:threadView.permDeleteHoldAria')}
              </HoldConfirmButton>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      {/* 查看原始邮件 (.eml) 弹窗 */}
      <Modal.Backdrop
        isOpen={Boolean(rawModalMsg)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setRawModalMsg(null);
        }}
      >
        <Modal.Container size="lg" scroll="inside">
          <Modal.Dialog className="sm:max-w-3xl">
            <Modal.CloseTrigger />
            <Modal.Header>
              <div className="flex items-center gap-2.5 pr-8">
                <div className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-default text-foreground">
                  <FileCode className="size-4" />
                </div>
                <div className="min-w-0">
                  <Modal.Heading className="truncate">{t('mail:threadView.rawModalTitle')}</Modal.Heading>
                  <p className="truncate text-xs text-muted">
                    {rawModalMsg?.subject || t('mail:threadView.noSubject')} · {rawModalMsg?.from_email}
                  </p>
                </div>
              </div>
            </Modal.Header>
            <Modal.Body>
              {rawLoading ? (
                <div className="flex items-center justify-center py-12">
                  <Spinner size="md" />
                </div>
              ) : rawError ? (
                <Alert status="danger">
                  <Alert.Indicator />
                  <Alert.Content>
                    <Alert.Description>{rawError}</Alert.Description>
                  </Alert.Content>
                </Alert>
              ) : (
                <pre className="max-h-[60vh] overflow-auto rounded-xl border border-border bg-background p-3.5 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-all text-foreground">
                  {rawContent || t('mail:threadView.rawEmpty')}
                </pre>
              )}
            </Modal.Body>
            <Modal.Footer className="justify-between">
              <Button
                size="sm"
                variant="secondary"
                isDisabled={!rawContent}
                onPress={handleDownloadRaw}
              >
                <ArrowDownToLine className="size-3.5" />
                {t('mail:threadView.downloadEml')}
              </Button>
              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  variant="primary"
                  isDisabled={!rawContent}
                  onPress={() => void handleCopyRaw()}
                >
                  {rawCopied ? <CopyCheck className="size-3.5" /> : <Copy className="size-3.5" />}
                  {rawCopied ? t('mail:threadView.copiedBtn') : t('mail:threadView.copyAllBtn')}
                </Button>
                <Button slot="close" size="sm" variant="tertiary">
                  {t('mail:threadView.closeBtn')}
                </Button>
              </div>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {previewAttachment && (
        <Suspense fallback={null}>
          <AttachmentPreviewModal
            attachment={previewAttachment}
            onClose={() => setPreviewAttachment(null)}
          />
        </Suspense>
      )}
    </main>
  );
}
