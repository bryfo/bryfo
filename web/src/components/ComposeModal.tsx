import { useCallback, useEffect, useRef, useState, type ChangeEvent, type DragEvent, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AnimatePresence, useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import {
  At,
  ChevronDown,
  Clock,
  ClockArrowRotateLeft,
  Copy,
  FileCode,
  FloppyDisk,
  MagicWand,
  Paperclip,
  PaperPlane,
  Shield,
  Sparkles,
  Xmark,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  CloseButton,
  Drawer,
  Input,
  Label,
  ListBox,
  Select,
  Spinner,
  Switch,
  TextField,
  toast,
  Tooltip,
} from '@heroui/react';
import { CollapsibleMotion, MOTION_SPRING, REDUCED_TRANSITION } from '@/components/ui/MotionPrimitives';
import { api, ApiError } from '@/lib/api/client';
import { getErrorSeverity, type ErrorSeverity } from '@/lib/api/errorFeedback';
import { mailUxApi } from '@/lib/api/mailUx';
import type { Draft, MailAccount, Template, UploadedBlob } from '@/lib/api/types';
import { plainTextToHtml, sanitizeDraftBodyHtml, sanitizeQuotedMailHtml } from '@/lib/mailPrivacy';
import { SafeQuotedHtmlPreview } from '@/lib/safeHtml';
import { cn, formatBytes } from '@/lib/utils';
import { commercialApi } from '@/shared/api/commercial';
import { AddressChipInput, mergeAddressLists } from './AddressChipInput';
import { RichEditor } from './RichEditor';
import type { ComposePrefill } from './ThreadView';

export interface UndoQueuedPayload {
  undoToken: string;
  undoExpiresAt: string;
  draftId?: string;
  subject?: string;
}

interface ComposeModalProps {
  isOpen: boolean;
  accounts: MailAccount[];
  templates: Template[];
  defaultAccountId?: string;
  initialDraft?: Draft | null;
  initialPrefill?: ComposePrefill | null;
  billingEnabled?: boolean;
  onOpenChange: (open: boolean) => void;
  onSentOrSaved: () => void;
  onUndoQueued?: (payload: UndoQueuedPayload) => void;
  onOpenBilling?: () => void;
}

const COMPOSE_UPGRADE_CODES = new Set([
  'DAILY_SEND_LIMIT_EXCEEDED',
  'RECIPIENT_LIMIT_EXCEEDED',
  'INSUFFICIENT_CREDITS',
  'PLAN_UPGRADE_REQUIRED',
  'MODEL_NOT_ALLOWED',
  'STORAGE_QUOTA_EXCEEDED',
]);

function buildSignatureBlock(account?: MailAccount): string {
  if (!account) return '';
  if (account.signature_html && account.signature_html.trim()) {
    return `<p><br/></p><p>--</p>${account.signature_html}`;
  }
  if (account.signature_text && account.signature_text.trim()) {
    return `<p><br/></p><p>--</p>${plainTextToHtml(account.signature_text)}`;
  }
  return '';
}

function isSpacerParagraph(el: Element): boolean {
  if (el.tagName !== 'P') return false;
  if (el.querySelectorAll('img, hr, table').length > 0) return false;
  return !(el.textContent ?? '').trim();
}

function replaceAccountSignatureHtml(
  currentHtml: string,
  _prevAccount: MailAccount | undefined,
  nextAccount: MailAccount | undefined,
): string {
  const nextSig = buildSignatureBlock(nextAccount);
  if (!currentHtml.trim()) {
    return nextSig;
  }
  if (typeof DOMParser === 'undefined') {
    return currentHtml;
  }

  const parser = new DOMParser();
  const doc = parser.parseFromString(currentHtml, 'text/html');
  const children = Array.from(doc.body.children);

  let delimiterIdx = -1;
  for (let i = children.length - 1; i >= 0; i -= 1) {
    const child = children[i];
    if (child.tagName === 'P' && (child.textContent ?? '').trim() === '--') {
      delimiterIdx = i;
      break;
    }
  }

  const sigDoc = parser.parseFromString(nextSig, 'text/html');
  const sigNodes = Array.from(sigDoc.body.childNodes);

  if (delimiterIdx >= 0) {
    let startIdx = delimiterIdx;
    if (delimiterIdx > 0 && isSpacerParagraph(children[delimiterIdx - 1])) {
      startIdx = delimiterIdx - 1;
    }
    let endIdx = delimiterIdx + 1;
    while (endIdx < children.length && children[endIdx].tagName !== 'BLOCKQUOTE') {
      endIdx += 1;
    }
    const anchor = endIdx < children.length ? children[endIdx] : null;
    for (let i = startIdx; i < endIdx; i += 1) {
      children[i].remove();
    }
    for (const node of sigNodes) {
      doc.body.insertBefore(node, anchor);
    }
    return doc.body.innerHTML;
  }

  if (!nextSig) {
    return currentHtml;
  }

  const firstQuote = children.find((el) => el.tagName === 'BLOCKQUOTE') ?? null;
  for (const node of sigNodes) {
    doc.body.insertBefore(node, firstQuote);
  }
  return doc.body.innerHTML;
}

function hasMeaningfulUserBody(html: string, text: string): boolean {
  if (!html.trim() && !text.trim()) return false;
  if (typeof DOMParser === 'undefined') {
    return text.replace(/--\s*[\s\S]*$/, '').trim().length > 0;
  }
  const parser = new DOMParser();
  const doc = parser.parseFromString(html, 'text/html');
  const children = Array.from(doc.body.children);
  for (let i = children.length - 1; i >= 0; i -= 1) {
    if (children[i].tagName === 'P' && (children[i].textContent ?? '').trim() === '--') {
      const start = i > 0 && isSpacerParagraph(children[i - 1]) ? i - 1 : i;
      for (let j = start; j < children.length; j += 1) {
        if (children[j].tagName === 'BLOCKQUOTE') break;
        children[j].remove();
      }
      break;
    }
  }
  if (doc.body.querySelector('img, blockquote, table, pre, ul, ol')) {
    return true;
  }
  return (doc.body.textContent ?? '').trim().length > 0;
}

function appendHtmlBeforeSignature(existingHtml: string, incomingHtml: string): string {
  if (!existingHtml.trim()) return incomingHtml;
  if (typeof DOMParser === 'undefined') {
    return `${existingHtml}<p><br/></p>${incomingHtml}`;
  }
  const parser = new DOMParser();
  const doc = parser.parseFromString(existingHtml, 'text/html');
  const incomingDoc = parser.parseFromString(`<p><br/></p>${incomingHtml}`, 'text/html');
  const children = Array.from(doc.body.children);

  let anchor: Element | null = null;
  for (let i = 0; i < children.length; i += 1) {
    const child = children[i];
    if (child.tagName === 'P' && (child.textContent ?? '').trim() === '--') {
      anchor = i > 0 && isSpacerParagraph(children[i - 1]) ? children[i - 1] : child;
      break;
    }
    if (child.tagName === 'BLOCKQUOTE') {
      anchor = child;
      break;
    }
  }

  for (const node of Array.from(incomingDoc.body.childNodes)) {
    doc.body.insertBefore(node, anchor);
  }
  return doc.body.innerHTML;
}

function formatDraftAddresses(addrs?: { name: string; email: string }[]): string[] {
  if (!addrs || addrs.length === 0) return [];
  return addrs
    .map((a) => {
      const email = a.email?.trim();
      if (!email) return '';
      const name = a.name?.trim();
      if (!name || name.toLowerCase() === email.toLowerCase()) return email;
      const safeName = /[,;<>"]/.test(name) ? `"${name.replace(/"/g, '\\"')}"` : name;
      return `${safeName} <${email}>`;
    })
    .filter(Boolean);
}

function hydrateDraftAttachments(
  draft: Draft,
  fallbackLabel: (shortId: string) => string,
): UploadedBlob[] {
  const byId = new Map<string, UploadedBlob>();
  for (const att of draft.attachments ?? []) {
    byId.set(att.id, {
      id: att.id,
      filename: att.filename || fallbackLabel(att.id.slice(0, 6)),
      content_type: att.content_type || 'application/octet-stream',
      size_bytes: att.size_bytes ?? 0,
    });
  }
  const ids = draft.attachment_ids ?? [];
  if (ids.length > 0) {
    return ids.map(
      (id) =>
        byId.get(id) ?? {
          id,
          filename: fallbackLabel(id.slice(0, 6)),
          content_type: 'application/octet-stream',
          size_bytes: 0,
        },
    );
  }
  return Array.from(byId.values());
}

function toDatetimeLocalValue(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime()) || d.getTime() <= Date.now()) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function ComposeModal({
  isOpen,
  accounts,
  templates,
  defaultAccountId,
  initialDraft,
  initialPrefill,
  billingEnabled = true,
  onOpenChange,
  onSentOrSaved,
  onUndoQueued,
  onOpenBilling,
}: ComposeModalProps) {
  const { t } = useTranslation(['mail', 'common']);
  const qc = useQueryClient();
  const reduced = useReducedMotion();

  const [draftId, setDraftId] = useState<string | undefined>(initialDraft?.id);
  const [threadId, setThreadId] = useState<string | undefined>(
    initialDraft?.thread_id || initialPrefill?.thread_id,
  );
  const [inReplyTo, setInReplyTo] = useState<string | undefined>(
    initialDraft?.in_reply_to || initialPrefill?.in_reply_to,
  );
  const [references, setReferences] = useState<string[] | undefined>(
    initialDraft?.references || initialPrefill?.references,
  );
  const [failedBannerReason, setFailedBannerReason] = useState<string | null>(null);

  const [accountId, setAccountId] = useState(
    initialDraft?.account_id || initialPrefill?.account_id || defaultAccountId || accounts[0]?.id || '',
  );
  const [fromAlias, setFromAlias] = useState('');
  const [toList, setToList] = useState<string[]>(() => formatDraftAddresses(initialDraft?.to));
  const [ccList, setCcList] = useState<string[]>(() => formatDraftAddresses(initialDraft?.cc));
  const [bccList, setBccList] = useState<string[]>(() => formatDraftAddresses(initialDraft?.bcc));
  const [toRawInput, setToRawInput] = useState('');
  const [ccRawInput, setCcRawInput] = useState('');
  const [bccRawInput, setBccRawInput] = useState('');
  const [showCcBcc, setShowCcBcc] = useState(
    Boolean(initialDraft?.cc?.length || initialDraft?.bcc?.length),
  );
  const [subject, setSubject] = useState(initialDraft?.subject ?? '');
  const [bodyHTML, setBodyHTML] = useState(initialDraft?.body_html ?? '');
  const [bodyText, setBodyText] = useState(initialDraft?.body_text ?? '');
  const [editorExtHTML, setEditorExtHTML] = useState<string | undefined>(undefined);
  const [editorExtVer, setEditorExtVer] = useState(0);

  const [quotedHtml, setQuotedHtml] = useState('');
  const [quotedText, setQuotedText] = useState('');
  const [quoteExpanded, setQuoteExpanded] = useState(false);

  const [pendingBodyUpdate, setPendingBodyUpdate] = useState<{
    html: string;
    subject?: string;
    source: 'template' | 'ai';
  } | null>(null);

  const [attachments, setAttachments] = useState<UploadedBlob[]>([]);
  const [uploading, setUploading] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  const [scheduleEnabled, setScheduleEnabled] = useState(false);
  const [scheduledLocal, setScheduledLocal] = useState('');
  const [followupDays, setFollowupDays] = useState<'off' | '1' | '3' | '7'>('off');

  const [aiOpen, setAiOpen] = useState(false);
  const [aiInstruction, setAiInstruction] = useState('');
  const [aiLoading, setAiLoading] = useState(false);

  const [generatingAlias, setGeneratingAlias] = useState(false);
  const [generatedAlias, setGeneratedAlias] = useState<string | null>(null);

  const [savingDraft, setSavingDraft] = useState(false);
  const [autoSaveStatus, setAutoSaveStatus] = useState<'idle' | 'saving' | 'saved'>('idle');
  const [dirtyTick, setDirtyTick] = useState(0);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<{
    message: string;
    severity: ErrorSeverity;
    code?: string;
  } | null>(null);

  const readyForDirtyRef = useRef(false);
  const programmaticEditorSyncRef = useRef(false);
  const sentOrClosingRef = useRef(false);
  const dirtyTickRef = useRef(0);
  const draftIdRef = useRef<string | undefined>(initialDraft?.id || initialPrefill?.draft_id);
  const autoSaveTimerRef = useRef<number | null>(null);
  const inFlightAutoSaveRef = useRef<Promise<string | undefined> | null>(null);
  const onSentOrSavedRef = useRef(onSentOrSaved);
  onSentOrSavedRef.current = onSentOrSaved;

  draftIdRef.current = draftId;

  const latestPayloadRef = useRef({
    accountId,
    fromAlias,
    threadId,
    inReplyTo,
    references,
    toList,
    toRawInput,
    ccList,
    ccRawInput,
    bccList,
    bccRawInput,
    subject,
    bodyHTML,
    bodyText,
    quotedHtml,
    quotedText,
    attachments,
  });
  latestPayloadRef.current = {
    accountId,
    fromAlias,
    threadId,
    inReplyTo,
    references,
    toList,
    toRawInput,
    ccList,
    ccRawInput,
    bccList,
    bccRawInput,
    subject,
    bodyHTML,
    bodyText,
    quotedHtml,
    quotedText,
    attachments,
  };

  const markDirty = useCallback(() => {
    if (!readyForDirtyRef.current || sentOrClosingRef.current) return;
    setAutoSaveStatus('idle');
    dirtyTickRef.current += 1;
    setDirtyTick((v) => v + 1);
  }, []);

  const flushUnsavedDraftOnClose = useCallback(() => {
    if (autoSaveTimerRef.current !== null) {
      window.clearTimeout(autoSaveTimerRef.current);
      autoSaveTimerRef.current = null;
    }
    if (dirtyTickRef.current <= 0 || sentOrClosingRef.current) {
      return;
    }
    const snap = latestPayloadRef.current;
    if (!snap.accountId) return;

    const to = mergeAddressLists(snap.toList, snap.toRawInput);
    const cc = mergeAddressLists(snap.ccList, snap.ccRawInput);
    const bcc = mergeAddressLists(snap.bccList, snap.bccRawInput);
    const hasBody = hasMeaningfulUserBody(snap.bodyHTML, snap.bodyText);
    const hasAnyContent =
      to.length > 0 ||
      cc.length > 0 ||
      bcc.length > 0 ||
      snap.subject.trim().length > 0 ||
      snap.attachments.length > 0 ||
      Boolean(snap.fromAlias) ||
      hasBody;

    if (!hasAnyContent && !draftIdRef.current) {
      return;
    }

    sentOrClosingRef.current = true;
    dirtyTickRef.current = 0;

    const finalBodyHtml = snap.quotedHtml ? `${snap.bodyHTML}${snap.quotedHtml}` : snap.bodyHTML;
    const finalBodyText = snap.quotedText
      ? snap.bodyText.trim()
        ? `${snap.bodyText}\n\n${snap.quotedText}`
        : snap.quotedText
      : snap.bodyText;

    const payload = {
      account_id: snap.accountId,
      from_alias: snap.fromAlias || undefined,
      thread_id: snap.threadId || undefined,
      to,
      cc,
      bcc,
      subject: snap.subject,
      body_html: finalBodyHtml,
      body_text: finalBodyText,
      in_reply_to: snap.inReplyTo || undefined,
      references: snap.references?.length ? snap.references : undefined,
      attachment_ids: snap.attachments.map((a) => a.id),
    };

    const priorSave = inFlightAutoSaveRef.current;
    void (async () => {
      try {
        let existingId = draftIdRef.current;
        if (priorSave) {
          const awaitedId = await priorSave.catch(() => undefined);
          if (awaitedId) existingId = awaitedId;
        }
        if (existingId) {
          await api.updateDraft(existingId, payload);
        } else {
          const res = await api.createDraft(payload);
          if (res?.draft?.id) {
            draftIdRef.current = res.draft.id;
          }
        }
        void qc.invalidateQueries({ queryKey: ['drafts'] });
        void qc.invalidateQueries({ queryKey: ['threads'] });
        if (snap.threadId) {
          void qc.invalidateQueries({ queryKey: ['thread', snap.threadId] });
        }
        onSentOrSavedRef.current();
      } catch {
        // Best-effort background save when closing drawer
      }
    })();
  }, [qc]);

  const handleDrawerOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (!nextOpen) {
        flushUnsavedDraftOnClose();
      }
      onOpenChange(nextOpen);
    },
    [flushUnsavedDraftOnClose, onOpenChange],
  );

  const aliasProviderQuery = useQuery({
    queryKey: ['aliases', 'provider'],
    queryFn: mailUxApi.getAliasProvider,
    staleTime: 120_000,
    enabled: isOpen,
  });

  const myAIConfigQuery = useQuery({
    queryKey: ['my-ai-config'],
    queryFn: commercialApi.getMyAIConfig,
    staleTime: 60_000,
    enabled: isOpen,
    retry: false,
  });
  const personalVoiceActive = Boolean(
    myAIConfigQuery.data?.config?.writing_style_enabled &&
      myAIConfigQuery.data?.config?.writing_style_profile?.trim(),
  );

  const selectedAccount = accounts.find((a) => a.id === accountId);
  const managedMailbox = selectedAccount?.managed_mailbox ?? null;
  const managedSendDisabledReasons = managedMailbox?.send_disabled_reasons ?? [];
  const isManagedSendBlocked =
    managedMailbox?.status === 'suspended' || managedSendDisabledReasons.length > 0;
  const sendAsAliases = selectedAccount?.send_as_aliases ?? [];
  const hasSignature = Boolean(
    selectedAccount?.signature_html?.trim() || selectedAccount?.signature_text?.trim(),
  );

  // Sync draft / prefill / default sending account & signature whenever the sheet opens
  useEffect(() => {
    if (!isOpen) {
      readyForDirtyRef.current = false;
      flushUnsavedDraftOnClose();
      if (autoSaveTimerRef.current !== null) {
        window.clearTimeout(autoSaveTimerRef.current);
        autoSaveTimerRef.current = null;
      }
      return;
    }

    readyForDirtyRef.current = false;
    sentOrClosingRef.current = false;
    programmaticEditorSyncRef.current = true;
    dirtyTickRef.current = 0;
    setDirtyTick(0);
    setAutoSaveStatus('idle');
    setPendingBodyUpdate(null);

    const nextAccId =
      initialDraft?.account_id ||
      initialPrefill?.account_id ||
      defaultAccountId ||
      accounts[0]?.id ||
      '';
    const nextAcc = accounts.find((a) => a.id === nextAccId);
    const nextDraftId = initialDraft?.id || initialPrefill?.draft_id;
    const rawFromAlias = initialDraft?.from_alias || initialPrefill?.from_alias || '';
    const normalizedFromAlias =
      rawFromAlias && rawFromAlias !== nextAcc?.email ? rawFromAlias : '';

    setDraftId(nextDraftId);
    draftIdRef.current = nextDraftId;
    setThreadId(initialDraft?.thread_id || initialPrefill?.thread_id || undefined);
    setInReplyTo(initialDraft?.in_reply_to || initialPrefill?.in_reply_to || undefined);
    setReferences(initialDraft?.references || initialPrefill?.references || undefined);
    setFailedBannerReason(
      initialDraft?.send_status === 'failed' && initialDraft.send_error
        ? initialDraft.send_error
        : null,
    );
    setAccountId(nextAccId);
    setFromAlias(normalizedFromAlias);
    setGeneratedAlias(null);
    setToRawInput('');
    setCcRawInput('');
    setBccRawInput('');

    if (initialDraft) {
      // Preserve user's legitimate inline styles/formatting when reopening own saved draft
      const safeDraftHtml = initialDraft.body_html
        ? sanitizeDraftBodyHtml(initialDraft.body_html)
        : '';
      setToList(formatDraftAddresses(initialDraft.to));
      setCcList(formatDraftAddresses(initialDraft.cc));
      setBccList(formatDraftAddresses(initialDraft.bcc));
      setShowCcBcc(Boolean(initialDraft.cc?.length || initialDraft.bcc?.length));
      setSubject(initialDraft.subject ?? '');
      setBodyHTML(safeDraftHtml);
      setBodyText(initialDraft.body_text ?? '');
      setEditorExtHTML(safeDraftHtml);
      setEditorExtVer((v) => v + 1);
      setQuotedHtml('');
      setQuotedText('');
      setQuoteExpanded(false);
      setAttachments(
        hydrateDraftAttachments(initialDraft, (shortId) =>
          t('mail:compose.attachedFallback', { id: shortId }),
        ),
      );
      const localSched = toDatetimeLocalValue(initialDraft.scheduled_send_at);
      setScheduleEnabled(Boolean(localSched));
      setScheduledLocal(localSched);
    } else if (initialPrefill) {
      const sig = buildSignatureBlock(nextAcc);
      const rawInitialBody =
        initialPrefill.body_html ||
        (initialPrefill.body_text ? plainTextToHtml(initialPrefill.body_text) : '');
      const initialBody = rawInitialBody ? sanitizeDraftBodyHtml(rawInitialBody) : '';
      const fullHtml = initialBody
        ? initialBody.includes('<p>--</p>')
          ? initialBody
          : `${initialBody}${sig}`
        : sig;
      const cleanQuote = initialPrefill.quoted_html
        ? sanitizeQuotedMailHtml(initialPrefill.quoted_html)
        : '';
      setToList(initialPrefill.to ?? []);
      setCcList(initialPrefill.cc ?? []);
      setBccList(initialPrefill.bcc ?? []);
      setShowCcBcc(Boolean(initialPrefill.cc?.length || initialPrefill.bcc?.length));
      setSubject(initialPrefill.subject ?? '');
      setBodyHTML(fullHtml);
      setBodyText(initialPrefill.body_text ?? '');
      setEditorExtHTML(fullHtml);
      setEditorExtVer((v) => v + 1);
      setQuotedHtml(cleanQuote);
      setQuotedText(initialPrefill.quoted_text ?? '');
      setQuoteExpanded(false);
      setAttachments(initialPrefill.attachments ?? []);
      setScheduleEnabled(false);
      setScheduledLocal('');
    } else {
      const sig = buildSignatureBlock(nextAcc);
      setToList([]);
      setCcList([]);
      setBccList([]);
      setShowCcBcc(false);
      setSubject('');
      setBodyHTML(sig);
      setBodyText('');
      setEditorExtHTML(sig);
      setEditorExtVer((v) => v + 1);
      setQuotedHtml('');
      setQuotedText('');
      setQuoteExpanded(false);
      setAttachments([]);
      setScheduleEnabled(false);
      setScheduledLocal('');
    }

    setAiOpen(false);
    setAiInstruction('');
    setFollowupDays('off');
    setError(null);

    const readyTimer = window.setTimeout(() => {
      programmaticEditorSyncRef.current = false;
      readyForDirtyRef.current = true;
    }, 60);
    return () => window.clearTimeout(readyTimer);
  }, [isOpen, initialDraft, initialPrefill, defaultAccountId, accounts, flushUnsavedDraftOnClose, t]);

  // Debounced auto-save draft (2.5s after user stops editing)
  useEffect(() => {
    if (!isOpen || dirtyTick === 0 || sending || savingDraft || sentOrClosingRef.current) {
      return;
    }
    if (autoSaveTimerRef.current !== null) {
      window.clearTimeout(autoSaveTimerRef.current);
    }
    autoSaveTimerRef.current = window.setTimeout(() => {
      autoSaveTimerRef.current = null;
      if (sentOrClosingRef.current) return;
      const snap = latestPayloadRef.current;
      if (!snap.accountId) return;

      const to = mergeAddressLists(snap.toList, snap.toRawInput);
      const cc = mergeAddressLists(snap.ccList, snap.ccRawInput);
      const bcc = mergeAddressLists(snap.bccList, snap.bccRawInput);
      const hasBody = hasMeaningfulUserBody(snap.bodyHTML, snap.bodyText);
      const hasAnyContent =
        to.length > 0 ||
        cc.length > 0 ||
        bcc.length > 0 ||
        snap.subject.trim().length > 0 ||
        snap.attachments.length > 0 ||
        Boolean(snap.fromAlias) ||
        hasBody;

      if (!hasAnyContent && !draftIdRef.current) {
        return;
      }

      const savedTick = dirtyTickRef.current;
      const finalBodyHtml = snap.quotedHtml ? `${snap.bodyHTML}${snap.quotedHtml}` : snap.bodyHTML;
      const finalBodyText = snap.quotedText
        ? snap.bodyText.trim()
          ? `${snap.bodyText}\n\n${snap.quotedText}`
          : snap.quotedText
        : snap.bodyText;

      const payload = {
        account_id: snap.accountId,
        from_alias: snap.fromAlias || undefined,
        thread_id: snap.threadId || undefined,
        to,
        cc,
        bcc,
        subject: snap.subject,
        body_html: finalBodyHtml,
        body_text: finalBodyText,
        in_reply_to: snap.inReplyTo || undefined,
        references: snap.references?.length ? snap.references : undefined,
        attachment_ids: snap.attachments.map((a) => a.id),
      };

      setAutoSaveStatus('saving');
      const savePromise = (async (): Promise<string | undefined> => {
        try {
          if (draftIdRef.current) {
            await api.updateDraft(draftIdRef.current, payload);
            if (!sentOrClosingRef.current) {
              if (dirtyTickRef.current === savedTick) {
                dirtyTickRef.current = 0;
                setDirtyTick(0);
              }
              setAutoSaveStatus('saved');
              void qc.invalidateQueries({ queryKey: ['drafts'] });
              if (snap.threadId) {
                void qc.invalidateQueries({ queryKey: ['thread', snap.threadId] });
              }
            }
            return draftIdRef.current;
          }
          const res = await api.createDraft(payload);
          if (!res?.draft?.id) {
            if (!sentOrClosingRef.current) setAutoSaveStatus('idle');
            return draftIdRef.current;
          }
          draftIdRef.current = res.draft.id;
          if (!sentOrClosingRef.current) {
            setDraftId(res.draft.id);
            if (dirtyTickRef.current === savedTick) {
              dirtyTickRef.current = 0;
              setDirtyTick(0);
            }
            setAutoSaveStatus('saved');
            void qc.invalidateQueries({ queryKey: ['drafts'] });
            if (snap.threadId) {
              void qc.invalidateQueries({ queryKey: ['thread', snap.threadId] });
            }
          }
          return res.draft.id;
        } catch {
          if (!sentOrClosingRef.current) {
            setAutoSaveStatus('idle');
          }
          return draftIdRef.current;
        } finally {
          inFlightAutoSaveRef.current = null;
        }
      })();
      inFlightAutoSaveRef.current = savePromise;
    }, 2500);

    return () => {
      if (autoSaveTimerRef.current !== null) {
        window.clearTimeout(autoSaveTimerRef.current);
        autoSaveTimerRef.current = null;
      }
    };
  }, [isOpen, dirtyTick, sending, savingDraft, qc]);

  const handleBodyChange = useCallback(
    (h: string, txt: string) => {
      const changed = latestPayloadRef.current.bodyHTML !== h;
      setBodyHTML(h);
      setBodyText(txt);
      if (changed && !programmaticEditorSyncRef.current) {
        markDirty();
      }
    },
    [markDirty],
  );

  const applyEditorHtml = useCallback(
    (nextHtml: string, markAsDirty = true) => {
      programmaticEditorSyncRef.current = true;
      setBodyHTML(nextHtml);
      setEditorExtHTML(nextHtml);
      setEditorExtVer((v) => v + 1);
      window.setTimeout(() => {
        programmaticEditorSyncRef.current = false;
      }, 20);
      if (markAsDirty) {
        markDirty();
      }
    },
    [markDirty],
  );

  const requestApplyGeneratedContent = useCallback(
    (incomingRawHtml: string, incomingSubject?: string, source: 'template' | 'ai' = 'template') => {
      const cleanHtml = sanitizeQuotedMailHtml(incomingRawHtml);
      if (!hasMeaningfulUserBody(bodyHTML, bodyText)) {
        const sig = buildSignatureBlock(selectedAccount);
        const withSig = sig && !cleanHtml.includes('<p>--</p>') ? `${cleanHtml}${sig}` : cleanHtml;
        if (incomingSubject && !subject.trim()) {
          setSubject(incomingSubject);
        }
        applyEditorHtml(withSig, true);
        return;
      }
      setPendingBodyUpdate({ html: cleanHtml, subject: incomingSubject, source });
    },
    [applyEditorHtml, bodyHTML, bodyText, selectedAccount, subject],
  );

  const [draggingFiles, setDraggingFiles] = useState(false);

  const uploadFiles = useCallback(
    async (files: FileList | File[]) => {
      const arr = Array.from(files);
      if (arr.length === 0) return;
      setUploading(true);
      setError(null);
      try {
        for (const f of arr) {
          const res = await api.uploadAttachment(f);
          setAttachments((prev) => [...prev, res.attachment]);
        }
        markDirty();
      } catch (err) {
        setError({
          message: err instanceof Error ? err.message : t('mail:compose.uploadFailed'),
          severity: getErrorSeverity(err),
          code: err instanceof ApiError ? err.code || undefined : undefined,
        });
      } finally {
        setUploading(false);
      }
    },
    [markDirty, t],
  );

  async function handleFileSelect(e: ChangeEvent<HTMLInputElement>) {
    if (!e.target.files || e.target.files.length === 0) return;
    await uploadFiles(e.target.files);
    e.target.value = '';
  }

  function handleDragOver(e: DragEvent<HTMLFormElement>) {
    if (!Array.from(e.dataTransfer.types).includes('Files')) return;
    e.preventDefault();
    if (!draggingFiles) setDraggingFiles(true);
  }

  function handleDragLeave(e: DragEvent<HTMLFormElement>) {
    if (e.currentTarget.contains(e.relatedTarget as Node | null)) return;
    setDraggingFiles(false);
  }

  function handleDrop(e: DragEvent<HTMLFormElement>) {
    setDraggingFiles(false);
    if (e.defaultPrevented) return;
    if (!e.dataTransfer.files || e.dataTransfer.files.length === 0) return;
    e.preventDefault();
    void uploadFiles(e.dataTransfer.files);
  }

  async function handleSaveDraft() {
    if (!accountId) {
      setError({ message: t('mail:compose.selectAccountErr'), severity: 'warning' });
      return;
    }
    if (autoSaveTimerRef.current !== null) {
      window.clearTimeout(autoSaveTimerRef.current);
      autoSaveTimerRef.current = null;
    }
    if (inFlightAutoSaveRef.current) {
      await inFlightAutoSaveRef.current;
    }

    const to = mergeAddressLists(toList, toRawInput);
    const cc = mergeAddressLists(ccList, ccRawInput);
    const bcc = mergeAddressLists(bccList, bccRawInput);
    setToList(to);
    setCcList(cc);
    setBccList(bcc);

    const finalBodyHtml = quotedHtml ? `${bodyHTML}${quotedHtml}` : bodyHTML;
    const finalBodyText = quotedText
      ? bodyText.trim()
        ? `${bodyText}\n\n${quotedText}`
        : quotedText
      : bodyText;

    setSavingDraft(true);
    setError(null);
    try {
      const payload = {
        account_id: accountId,
        from_alias: fromAlias || undefined,
        thread_id: threadId || undefined,
        to,
        cc,
        bcc,
        subject,
        body_html: finalBodyHtml,
        body_text: finalBodyText,
        in_reply_to: inReplyTo || undefined,
        references: references?.length ? references : undefined,
        attachment_ids: attachments.map((a) => a.id),
      };
      const curDraftId = draftIdRef.current || draftId;
      if (curDraftId) {
        await api.updateDraft(curDraftId, payload);
      } else {
        const res = await api.createDraft(payload);
        if (res?.draft?.id) {
          draftIdRef.current = res.draft.id;
          setDraftId(res.draft.id);
        }
      }
      setFailedBannerReason(null);
      setAutoSaveStatus('saved');
      dirtyTickRef.current = 0;
      setDirtyTick(0);
      toast.success(t('mail:compose.draftSavedToast'));
      if (threadId) {
        void qc.invalidateQueries({ queryKey: ['thread', threadId] });
      }
      onSentOrSaved();
    } catch (err) {
      setError({
        message: err instanceof Error ? err.message : t('mail:compose.draftSaveFailed'),
        severity: getErrorSeverity(err),
        code: err instanceof ApiError ? err.code || undefined : undefined,
      });
    } finally {
      setSavingDraft(false);
    }
  }

  async function handleAIAssist() {
    if (!aiInstruction.trim()) return;
    setAiLoading(true);
    setError(null);
    try {
      const res = await api.composeAssist({
        instruction: aiInstruction.trim(),
        draft_text: bodyText,
        context_thread_id: threadId || undefined,
      });
      requestApplyGeneratedContent(res.body_html, res.subject, 'ai');
      setAiOpen(false);
      setAiInstruction('');
    } catch (err) {
      setError({
        message: err instanceof Error ? err.message : t('mail:compose.aiAssistFailed'),
        severity: getErrorSeverity(err),
        code: err instanceof ApiError ? err.code || undefined : undefined,
      });
    } finally {
      setAiLoading(false);
    }
  }

  async function handleGeneratePrivacyAlias() {
    setGeneratingAlias(true);
    setError(null);
    try {
      const res = await mailUxApi.createPrivacyAlias({
        note: subject.trim() || toList[0] || t('mail:compose.privacyAliasNoteDefault'),
      });
      setGeneratedAlias(res.alias.email);
      try {
        await navigator.clipboard.writeText(res.alias.email);
      } catch {
        // ignore clipboard unavailability
      }
      toast.success(t('mail:compose.privacyAliasToast', { email: res.alias.email }));
    } catch (err) {
      setError({
        message: err instanceof Error ? err.message : t('mail:compose.privacyAliasFailed'),
        severity: getErrorSeverity(err),
        code: err instanceof ApiError ? err.code || undefined : undefined,
      });
    } finally {
      setGeneratingAlias(false);
    }
  }

  function handleInsertSignature() {
    const sig = buildSignatureBlock(selectedAccount);
    if (!sig) return;
    const nextHtml = replaceAccountSignatureHtml(bodyHTML, selectedAccount, selectedAccount);
    applyEditorHtml(nextHtml === bodyHTML ? `${bodyHTML}${sig}` : nextHtml, true);
  }

  async function doSend() {
    setError(null);
    if (autoSaveTimerRef.current !== null) {
      window.clearTimeout(autoSaveTimerRef.current);
      autoSaveTimerRef.current = null;
    }

    const to = mergeAddressLists(toList, toRawInput);
    const cc = mergeAddressLists(ccList, ccRawInput);
    const bcc = mergeAddressLists(bccList, bccRawInput);
    setToList(to);
    setCcList(cc);
    setBccList(bcc);

    if (!accountId) {
      setError({ message: t('mail:compose.connectAccountErr'), severity: 'warning' });
      return;
    }
    if (isManagedSendBlocked) {
      setError({
        message: t('mail:compose.managedSendBlockedDesc', {
          defaultValue:
            'Outbound sending is currently disabled for this hosted mailbox. Switch to another sender account or check mailbox status.',
        }),
        severity: 'warning',
      });
      return;
    }
    if (to.length === 0 && cc.length === 0 && bcc.length === 0) {
      setError({ message: t('mail:compose.recipientRequiredErr'), severity: 'warning' });
      return;
    }
    let scheduledISO: string | undefined;
    if (scheduleEnabled) {
      if (!scheduledLocal) {
        setError({ message: t('mail:compose.scheduleTimeRequiredErr'), severity: 'warning' });
        return;
      }
      const dt = new Date(scheduledLocal);
      if (Number.isNaN(dt.getTime()) || dt.getTime() <= Date.now() + 10_000) {
        setError({ message: t('mail:compose.scheduleTimeFutureErr'), severity: 'warning' });
        return;
      }
      scheduledISO = dt.toISOString();
    }

    sentOrClosingRef.current = true;
    setSending(true);
    try {
      let effectiveDraftId = draftIdRef.current || draftId;
      if (inFlightAutoSaveRef.current) {
        const awaitedId = await inFlightAutoSaveRef.current;
        if (awaitedId) {
          effectiveDraftId = awaitedId;
        }
      }

      const finalBodyHtml = quotedHtml ? `${bodyHTML}${quotedHtml}` : bodyHTML;
      const finalBodyText = quotedText
        ? bodyText.trim()
          ? `${bodyText}\n\n${quotedText}`
          : quotedText
        : bodyText;

      let followupISO: string | undefined;
      if (followupDays !== 'off') {
        const daysNum = Number.parseInt(followupDays, 10);
        if (Number.isFinite(daysNum) && daysNum > 0) {
          const baseMs = scheduledISO ? new Date(scheduledISO).getTime() : Date.now();
          followupISO = new Date(baseMs + daysNum * 86_400_000).toISOString();
        }
      }

      const res = await api.sendEmail({
        account_id: accountId,
        from_alias: fromAlias || undefined,
        to,
        cc,
        bcc,
        subject,
        body_html: finalBodyHtml,
        body_text: finalBodyText,
        in_reply_to: inReplyTo || undefined,
        references: references?.length ? references : undefined,
        attachment_ids: attachments.map((a) => a.id),
        draft_id: effectiveDraftId,
        scheduled_at: scheduledISO,
        followup_at: followupISO,
        undo_seconds:
          !scheduleEnabled && typeof selectedAccount?.undo_send_seconds === 'number'
            ? selectedAccount.undo_send_seconds
            : undefined,
      });

      if (res.status === 'queued' && res.undo_token && res.undo_expires_at && onUndoQueued) {
        onUndoQueued({
          undoToken: res.undo_token,
          undoExpiresAt: res.undo_expires_at,
          draftId: res.draft_id,
          subject: subject.trim() || t('mail:ai.noSubject'),
        });
      } else {
        toast.success(scheduleEnabled ? t('mail:compose.scheduledToast') : t('mail:compose.sentToast'));
      }
      onSentOrSaved();
      onOpenChange(false);
    } catch (err) {
      sentOrClosingRef.current = false;
      const errCode = err instanceof ApiError ? err.code || undefined : undefined;
      if (err instanceof ApiError && err.code === 'RECIPIENT_LIMIT_EXCEEDED') {
        setError({
          message: err.message || t('mail:compose.recipientLimitErr'),
          severity: getErrorSeverity(err),
          code: errCode,
        });
      } else {
        setError({
          message: err instanceof Error ? err.message : t('mail:compose.sendFailed'),
          severity: getErrorSeverity(err),
          code: errCode,
        });
      }
    } finally {
      setSending(false);
    }
  }

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    void doSend();
  }

  return (
    <>
      <Drawer.Backdrop isOpen={isOpen} variant="opaque" onOpenChange={handleDrawerOpenChange}>
        <Drawer.Content placement="right">
          <Drawer.Dialog
            className="w-full max-w-[100vw] sm:w-[580px] sm:max-w-[580px]"
            style={{ touchAction: 'pan-y' }}
          >
            <Drawer.CloseTrigger />
            <Drawer.Header>
              <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5 pr-8">
                <div className="flex items-center gap-2">
                  <Drawer.Heading className="shrink-0 whitespace-nowrap">
                    {initialDraft ? t('mail:compose.titleEditDraft') : t('mail:compose.titleNew')}
                  </Drawer.Heading>
                  {autoSaveStatus !== 'idle' && (
                    <span className="text-[11px] font-normal whitespace-nowrap text-muted">
                      {autoSaveStatus === 'saving'
                        ? t('mail:compose.autoSaving')
                        : t('mail:compose.autoSaved')}
                    </span>
                  )}
                </div>
                <div className="flex items-center gap-1.5">
                  {templates.length > 0 && (
                    <Select
                      aria-label={t('mail:compose.insertTemplateAria')}
                      placeholder={t('mail:compose.templatePlaceholder')}
                      variant="secondary"
                      style={{ width: 'auto' }}
                      className="max-w-[148px] shrink-0"
                      value={null}
                      onChange={(val) => {
                        const tpl = templates.find((item) => item.id === String(val));
                        if (tpl) {
                          requestApplyGeneratedContent(tpl.body_html, tpl.subject, 'template');
                        }
                      }}
                    >
                      <Select.Trigger className="h-8 gap-1.5 px-2.5 text-xs">
                        <FileCode className="size-3.5 shrink-0 text-muted" />
                        <Select.Value className="truncate" />
                        <Select.Indicator />
                      </Select.Trigger>
                      <Select.Popover>
                        <ListBox>
                          {templates.map((tpl) => (
                            <ListBox.Item key={tpl.id} id={tpl.id} textValue={tpl.name}>
                              <Label>{tpl.name}</Label>
                            </ListBox.Item>
                          ))}
                        </ListBox>
                      </Select.Popover>
                    </Select>
                  )}
                  {personalVoiceActive && (
                    <Chip
                      size="sm"
                      color="accent"
                      variant="soft"
                      className="h-6 text-[11px]"
                    >
                      {t('mail:compose.personalVoiceActive')}
                    </Chip>
                  )}
                  <Button
                    size="sm"
                    variant={aiOpen ? 'secondary' : 'ghost'}
                    className="shrink-0 whitespace-nowrap text-accent"
                    onPress={() => setAiOpen((v) => !v)}
                  >
                    <Sparkles className="size-3.5" />
                    {t('mail:compose.aiAssist')}
                  </Button>
                </div>
              </div>
            </Drawer.Header>

            <Drawer.Body>
              <form
                id="bryfo-compose-form"
                onSubmit={handleSubmit}
                onDragOver={handleDragOver}
                onDragLeave={handleDragLeave}
                onDrop={handleDrop}
                className={`relative flex flex-col gap-2.5 rounded-2xl pb-2 transition-colors ${
                  draggingFiles ? 'ring-2 ring-accent ring-offset-2 ring-offset-background' : ''
                }`}
              >
                <AnimatePresence>
                  {draggingFiles && (
                    <m.div
                      initial={{ opacity: 0 }}
                      animate={{ opacity: 1 }}
                      exit={{ opacity: 0 }}
                      transition={reduced ? REDUCED_TRANSITION : { duration: 0.14 }}
                      className="pointer-events-none absolute inset-0 z-20 flex flex-col items-center justify-center gap-1.5 rounded-2xl border-2 border-dashed border-accent bg-surface/90 text-accent backdrop-blur-xs"
                    >
                      <Paperclip className="size-6" />
                      <span className="text-sm font-medium">{t('mail:compose.dropUploadHint')}</span>
                    </m.div>
                  )}
                </AnimatePresence>

                {isManagedSendBlocked && (
                  <Alert status="warning">
                    <Alert.Indicator />
                    <Alert.Content className="min-w-0 flex-1 space-y-1.5">
                      <Alert.Title className="text-xs font-semibold">
                        {t('mail:compose.managedSendBlockedTitle', {
                          defaultValue: 'Outbound sending disabled for this hosted mailbox',
                        })}
                      </Alert.Title>
                      <Alert.Description className="text-xs">
                        {managedSendDisabledReasons.length > 0
                          ? t('mail:compose.managedSendBlockedReasons', {
                              reasons: managedSendDisabledReasons
                                .map((r) =>
                                  t(`mail:compose.sendDisabledReason.${r}`, { defaultValue: r }),
                                )
                                .join(', '),
                              defaultValue: `Reason: ${managedSendDisabledReasons.join(', ')}`,
                            })
                          : t('mail:compose.managedSendBlockedDesc', {
                              defaultValue:
                                'This hosted mailbox is currently suspended and cannot send email.',
                            })}
                      </Alert.Description>
                      {billingEnabled &&
                        managedSendDisabledReasons.includes('plan_downgrade') && (
                          <div className="pt-1">
                            <Button
                              size="sm"
                              variant="primary"
                              onPress={() => {
                                handleDrawerOpenChange(false);
                                if (onOpenBilling) {
                                  onOpenBilling();
                                } else {
                                  window.location.assign('/billing');
                                }
                              }}
                            >
                              {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                            </Button>
                          </div>
                        )}
                    </Alert.Content>
                  </Alert>
                )}

                {failedBannerReason && (
                  <Alert status="danger">
                    <Alert.Indicator />
                    <Alert.Content className="min-w-0 flex-1">
                      <div className="flex items-start justify-between gap-2">
                        <Alert.Title>{t('mail:compose.failedDraftBannerTitle')}</Alert.Title>
                        <CloseButton onPress={() => setFailedBannerReason(null)} />
                      </div>
                      <Alert.Description className="text-xs break-words">
                        {failedBannerReason}
                      </Alert.Description>
                    </Alert.Content>
                  </Alert>
                )}

                {aiOpen && (
                  <div className="flex items-center gap-2 rounded-xl border border-accent/30 bg-accent/5 p-2.5">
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
                          e.preventDefault();
                          void handleAIAssist();
                        }
                      }}
                      placeholder={t('mail:compose.aiInstructionPlaceholder')}
                    />
                    <Button
                      size="sm"
                      variant="primary"
                      isPending={aiLoading}
                      isDisabled={!aiInstruction.trim()}
                      onPress={() => void handleAIAssist()}
                    >
                      <MagicWand className="size-3.5" />
                      {t('mail:compose.aiGenerate')}
                    </Button>
                  </div>
                )}

                <div className="flex flex-col gap-2">
                  <div className="flex items-center gap-2">
                    <span className="w-14 shrink-0 text-xs font-medium text-muted">
                      {t('mail:compose.fromAccount')}
                    </span>
                    <Select
                      aria-label={t('mail:compose.fromAccount')}
                      fullWidth
                      variant="primary"
                      className="min-w-0 flex-1"
                      value={accountId || null}
                      onChange={(k) => {
                        const nextId = String(k ?? '');
                        if (!nextId || nextId === accountId) return;
                        const prevAcc = accounts.find((a) => a.id === accountId);
                        const nextAcc = accounts.find((a) => a.id === nextId);
                        const updatedHtml = replaceAccountSignatureHtml(bodyHTML, prevAcc, nextAcc);
                        setAccountId(nextId);
                        setFromAlias('');
                        if (updatedHtml !== bodyHTML) {
                          applyEditorHtml(updatedHtml, true);
                        } else {
                          markDirty();
                        }
                      }}
                    >
                      <Select.Trigger className="h-9 text-xs">
                        <Select.Value className="truncate" />
                        <Select.Indicator />
                      </Select.Trigger>
                      <Select.Popover>
                        <ListBox>
                          {accounts.map((a) => (
                            <ListBox.Item key={a.id} id={a.id} textValue={`${a.display_name} <${a.email}>`}>
                              <span className="size-2 rounded-full" style={{ backgroundColor: a.color_hex }} />
                              <Label>
                                {a.display_name} &lt;{a.email}&gt;
                              </Label>
                            </ListBox.Item>
                          ))}
                        </ListBox>
                      </Select.Popover>
                    </Select>

                    {aliasProviderQuery.data?.configured && (
                      <Tooltip delay={300}>
                        <Tooltip.Trigger>
                          <Button
                            size="sm"
                            variant="secondary"
                            isPending={generatingAlias}
                            className="h-9 shrink-0"
                            onPress={() => void handleGeneratePrivacyAlias()}
                          >
                            {generatingAlias ? <Spinner size="sm" color="current" /> : <Shield className="size-3.5" />}
                            {t('mail:compose.privacyAlias')}
                          </Button>
                        </Tooltip.Trigger>
                        <Tooltip.Content>
                          <p className="text-xs">{t('mail:compose.privacyAliasTooltip')}</p>
                        </Tooltip.Content>
                      </Tooltip>
                    )}
                  </div>

                  {sendAsAliases.length > 0 && selectedAccount && (
                    <div className="flex items-center gap-2">
                      <span className="w-14 shrink-0 text-xs font-medium text-muted">
                        {t('mail:compose.sendAsLabel')}
                      </span>
                      <Select
                        aria-label={t('mail:compose.sendAsLabel')}
                        fullWidth
                        variant="primary"
                        className="min-w-0 flex-1"
                        value={fromAlias || selectedAccount.email}
                        onChange={(k) => {
                          const picked = String(k ?? '');
                          setFromAlias(picked === selectedAccount.email ? '' : picked);
                          markDirty();
                        }}
                      >
                        <Select.Trigger className="h-9 gap-1.5 text-xs">
                          <At className="size-3.5 shrink-0 text-muted" />
                          <Select.Value className="truncate" />
                          <Select.Indicator />
                        </Select.Trigger>
                        <Select.Popover>
                          <ListBox>
                            <ListBox.Item id={selectedAccount.email} textValue={selectedAccount.email}>
                              <Label>
                                {selectedAccount.email}
                                {t('mail:compose.primaryAddressTag')}
                              </Label>
                            </ListBox.Item>
                            {sendAsAliases.map((al) => (
                              <ListBox.Item key={al} id={al} textValue={al}>
                                <Label>{al}</Label>
                              </ListBox.Item>
                            ))}
                          </ListBox>
                        </Select.Popover>
                      </Select>
                    </div>
                  )}

                  {generatedAlias && (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-accent/25 bg-accent/5 px-3 py-1.5 text-xs">
                      <span className="truncate font-mono text-foreground">
                        {t('mail:compose.newPrivacyAlias', { email: generatedAlias })}
                      </span>
                      <div className="flex shrink-0 items-center gap-1">
                        <Button
                          size="sm"
                          variant="ghost"
                          className="h-6 px-2 text-xs"
                          onPress={() => {
                            void navigator.clipboard.writeText(generatedAlias);
                            toast.success(t('mail:compose.privacyAliasCopied'));
                          }}
                        >
                          <Copy className="size-3" />
                          {t('common:copy')}
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          className="h-6 px-2 text-xs text-accent"
                          onPress={() => {
                            applyEditorHtml(
                              appendHtmlBeforeSignature(bodyHTML, `<p>${generatedAlias}</p>`),
                              true,
                            );
                          }}
                        >
                          {t('mail:compose.insertBody')}
                        </Button>
                      </div>
                    </div>
                  )}
                </div>

                <div className="space-y-2">
                  <div className="flex items-center gap-2">
                    <AddressChipInput
                      id="compose-to"
                      name="to"
                      inlineLabel
                      label={t('mail:compose.toLabel')}
                      placeholder={t('mail:compose.toPlaceholder')}
                      value={toList}
                      onChange={(next) => {
                        setToList(next);
                        markDirty();
                      }}
                      onRawInputChange={(raw) => {
                        setToRawInput(raw);
                        if (raw.trim()) markDirty();
                      }}
                      className="min-w-0 flex-1"
                    />
                    {!showCcBcc && (
                      <Button
                        size="sm"
                        variant="ghost"
                        className="h-8 shrink-0 px-2 text-xs text-muted hover:text-foreground"
                        onPress={() => setShowCcBcc(true)}
                      >
                        {t('mail:compose.ccBccToggle')}
                      </Button>
                    )}
                  </div>

                  {showCcBcc && (
                    <div className="flex flex-col gap-2">
                      <AddressChipInput
                        id="compose-cc"
                        name="cc"
                        inlineLabel
                        label={t('mail:compose.ccLabel')}
                        placeholder={t('mail:compose.optionalPlaceholder')}
                        value={ccList}
                        onChange={(next) => {
                          setCcList(next);
                          markDirty();
                        }}
                        onRawInputChange={(raw) => {
                          setCcRawInput(raw);
                          if (raw.trim()) markDirty();
                        }}
                      />
                      <AddressChipInput
                        id="compose-bcc"
                        name="bcc"
                        inlineLabel
                        label={t('mail:compose.bccLabel')}
                        placeholder={t('mail:compose.optionalPlaceholder')}
                        value={bccList}
                        onChange={(next) => {
                          setBccList(next);
                          markDirty();
                        }}
                        onRawInputChange={(raw) => {
                          setBccRawInput(raw);
                          if (raw.trim()) markDirty();
                        }}
                      />
                    </div>
                  )}
                </div>

                <TextField
                  name="subject"
                  value={subject}
                  onChange={(val) => {
                    setSubject(val);
                    markDirty();
                  }}
                  className="flex flex-row items-center gap-2 space-y-0"
                >
                  <Label className="w-14 shrink-0 text-xs font-medium text-muted">
                    {t('mail:compose.subjectLabel')}
                  </Label>
                  <Input
                    placeholder={t('mail:compose.subjectPlaceholder')}
                    variant="primary"
                    className="h-9 min-w-0 flex-1 text-xs"
                  />
                </TextField>

                <div>
                  {hasSignature && (
                    <div className="mb-1 flex items-center justify-end">
                      <Button
                        size="sm"
                        variant="ghost"
                        className="h-6 px-2 text-[11px] text-muted hover:text-foreground"
                        onPress={handleInsertSignature}
                      >
                        {t('mail:compose.insertSignature')}
                      </Button>
                    </div>
                  )}
                  <RichEditor
                    minHeightClass="min-h-[210px] [--tiptap-min-h:210px]"
                    initialHTML={initialDraft?.body_html ? sanitizeDraftBodyHtml(initialDraft.body_html) : ''}
                    externalHTML={editorExtHTML}
                    externalVersion={editorExtVer}
                    onChange={handleBodyChange}
                    onShortcutSend={() => void doSend()}
                    onUploadedAttachment={(att) => {
                      setAttachments((prev) => [...prev, att]);
                      markDirty();
                    }}
                  />

                  {quotedHtml && (
                    <div className="mt-2 rounded-xl border border-border bg-default/25 p-2">
                      <div className="flex items-center justify-between gap-2">
                        <button
                          type="button"
                          aria-expanded={quoteExpanded}
                          onClick={() => setQuoteExpanded((v) => !v)}
                          className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-2 py-1 text-xs font-medium text-muted transition-colors hover:bg-default/60 hover:text-foreground"
                        >
                          <span className="rounded border border-border bg-surface px-1.5 py-0.5 font-mono text-[11px] leading-none">
                            ⋯
                          </span>
                          <span>
                            {quoteExpanded
                              ? t('mail:compose.hideQuotedText')
                              : t('mail:compose.showQuotedText')}
                          </span>
                          <ChevronDown
                            className={cn(
                              'size-3 transition-transform duration-200',
                              quoteExpanded && 'rotate-180',
                            )}
                          />
                        </button>
                        <div className="flex items-center gap-1">
                          <Button
                            size="sm"
                            variant="ghost"
                            className="h-6 px-2 text-[11px] text-muted hover:text-foreground"
                            onPress={() => {
                              applyEditorHtml(`${bodyHTML}${quotedHtml}`, true);
                              setQuotedHtml('');
                              setQuotedText('');
                            }}
                          >
                            {t('mail:compose.inlineQuoteToEditor')}
                          </Button>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('mail:compose.removeQuotedTextAria')}
                            className="size-6 min-w-6 text-muted hover:text-danger"
                            onPress={() => {
                              setQuotedHtml('');
                              setQuotedText('');
                              markDirty();
                            }}
                          >
                            <Xmark className="size-3" />
                          </Button>
                        </div>
                      </div>
                      <CollapsibleMotion isOpen={quoteExpanded}>
                        <SafeQuotedHtmlPreview
                          html={quotedHtml}
                          className="mt-2 max-h-56 overflow-y-auto border-t border-border/70 pt-2 text-xs leading-relaxed text-muted [&_a]:text-accent [&_blockquote]:m-0 [&_blockquote]:border-l-2 [&_blockquote]:border-border [&_blockquote]:pl-3"
                        />
                      </CollapsibleMotion>
                    </div>
                  )}
                </div>

                {attachments.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    <AnimatePresence initial={false}>
                      {attachments.map((att) => (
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
                              <span className="font-mono text-[11px] text-muted tabular-nums">
                                {formatBytes(att.size_bytes)}
                              </span>
                            )}
                            <button
                              type="button"
                              onClick={() => {
                                setAttachments((prev) => prev.filter((x) => x.id !== att.id));
                                markDirty();
                              }}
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

                <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-default/40 px-3 py-1.5">
                  <Switch size="sm" isSelected={scheduleEnabled} onChange={setScheduleEnabled}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                      <Label className="text-xs">{t('mail:compose.scheduleLabel')}</Label>
                    </Switch.Content>
                  </Switch>

                  {scheduleEnabled ? (
                    <Input
                      type="datetime-local"
                      variant="primary"
                      value={scheduledLocal}
                      onChange={(e) => setScheduledLocal(e.target.value)}
                      className="w-auto text-xs"
                    />
                  ) : (selectedAccount?.undo_send_seconds ?? 8) > 0 ? (
                    <span className="text-[11px] text-muted">
                      {t('mail:compose.undoHint', { seconds: selectedAccount?.undo_send_seconds ?? 8 })}
                    </span>
                  ) : null}
                </div>

                {error && (
                  <Alert status={error.severity}>
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description>{error.message}</Alert.Description>
                      {billingEnabled && error.code && COMPOSE_UPGRADE_CODES.has(error.code) && (
                        <div className="mt-2">
                          <Button
                            size="sm"
                            variant="primary"
                            onPress={() => {
                              handleDrawerOpenChange(false);
                              if (onOpenBilling) {
                                onOpenBilling();
                              } else {
                                window.location.assign('/billing');
                              }
                            }}
                          >
                            {t('mail:billingUpgrade.upgradeOrTopUpCta')}
                          </Button>
                        </div>
                      )}
                    </Alert.Content>
                  </Alert>
                )}
              </form>
            </Drawer.Body>

            <Drawer.Footer className="flex-wrap justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <input
                  ref={fileInputRef}
                  type="file"
                  multiple
                  onChange={(e) => void handleFileSelect(e)}
                  className="hidden"
                />
                <Button
                  size="sm"
                  variant="ghost"
                  isPending={uploading}
                  onPress={() => fileInputRef.current?.click()}
                >
                  {uploading ? <Spinner size="sm" color="current" /> : <Paperclip className="size-4" />}
                  {t('mail:compose.attachButton')}
                </Button>

                <Select
                  aria-label={t('mail:compose.followupLabel')}
                  variant="secondary"
                  style={{ width: 'auto' }}
                  className="max-w-[168px] shrink-0"
                  value={followupDays}
                  onChange={(val) => {
                    if (val != null && !Array.isArray(val)) {
                      setFollowupDays(String(val) as 'off' | '1' | '3' | '7');
                    }
                  }}
                >
                  <Select.Trigger className="h-8 gap-1.5 px-2.5 text-xs">
                    <ClockArrowRotateLeft
                      className={cn(
                        'size-3.5 shrink-0',
                        followupDays !== 'off' ? 'text-accent' : 'text-muted',
                      )}
                    />
                    <Select.Value className="truncate" />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover className="z-[100010]">
                    <ListBox>
                      <ListBox.Item id="off" textValue={t('mail:compose.followupOff')}>
                        <Label>{t('mail:compose.followupOff')}</Label>
                      </ListBox.Item>
                      <ListBox.Item id="1" textValue={t('mail:compose.followup1d')}>
                        <Label>{t('mail:compose.followup1d')}</Label>
                      </ListBox.Item>
                      <ListBox.Item id="3" textValue={t('mail:compose.followup3d')}>
                        <Label>{t('mail:compose.followup3d')}</Label>
                      </ListBox.Item>
                      <ListBox.Item id="7" textValue={t('mail:compose.followup7d')}>
                        <Label>{t('mail:compose.followup7d')}</Label>
                      </ListBox.Item>
                    </ListBox>
                  </Select.Popover>
                </Select>
              </div>

              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  variant="tertiary"
                  isPending={savingDraft}
                  onPress={() => void handleSaveDraft()}
                >
                  <FloppyDisk className="size-3.5" />
                  {t('mail:compose.saveDraft')}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  type="submit"
                  form="bryfo-compose-form"
                  isPending={sending}
                  isDisabled={isManagedSendBlocked}
                >
                  {sending ? (
                    <Spinner size="sm" color="current" />
                  ) : scheduleEnabled ? (
                    <Clock className="size-3.5" />
                  ) : (
                    <PaperPlane className="size-3.5" />
                  )}
                  {scheduleEnabled ? t('mail:compose.sendSchedule') : t('mail:compose.sendEmail')}
                </Button>
              </div>
            </Drawer.Footer>
          </Drawer.Dialog>
        </Drawer.Content>
      </Drawer.Backdrop>

      <AlertDialog.Backdrop
        isOpen={Boolean(pendingBodyUpdate)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setPendingBodyUpdate(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="accent" />
              <AlertDialog.Heading>{t('mail:compose.bodyConflictTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs leading-relaxed text-muted">
              {t('mail:compose.bodyConflictDesc')}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary" onPress={() => setPendingBodyUpdate(null)}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="secondary"
                onPress={() => {
                  if (!pendingBodyUpdate) return;
                  if (pendingBodyUpdate.subject && !subject.trim()) {
                    setSubject(pendingBodyUpdate.subject);
                  }
                  const appended = appendHtmlBeforeSignature(bodyHTML, pendingBodyUpdate.html);
                  setPendingBodyUpdate(null);
                  applyEditorHtml(appended, true);
                }}
              >
                {t('mail:compose.appendBodyBtn')}
              </Button>
              <Button
                variant="primary"
                onPress={() => {
                  if (!pendingBodyUpdate) return;
                  if (pendingBodyUpdate.subject) {
                    setSubject(pendingBodyUpdate.subject);
                  }
                  const sig = buildSignatureBlock(selectedAccount);
                  const replaced =
                    sig && !pendingBodyUpdate.html.includes('<p>--</p>')
                      ? `${pendingBodyUpdate.html}${sig}`
                      : pendingBodyUpdate.html;
                  setPendingBodyUpdate(null);
                  applyEditorHtml(replaced, true);
                }}
              >
                {t('mail:compose.replaceBodyBtn')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}
