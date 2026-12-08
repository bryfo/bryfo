import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  ArrowDownToLine,
  ChevronLeft,
  ChevronRight,
  FileCode,
  MagnifierMinus,
  MagnifierPlus,
  MusicNote,
  Picture,
  Video,
} from '@gravity-ui/icons';
import { Alert, Button, Modal, Spinner, Tooltip } from '@heroui/react';
import type { PDFDocumentProxy, RenderTask } from 'pdfjs-dist';
import { api } from '@/lib/api/client';
import type { AttachmentMeta } from '@/lib/api/types';
import { formatBytes } from '@/lib/utils';

type PreviewKind = 'image' | 'pdf' | 'text' | 'audio' | 'video' | 'unsupported';

function disposePdfDocument(doc: PDFDocumentProxy | null) {
  if (!doc) return;
  void doc.cleanup().catch(() => {});
  void doc.loadingTask.destroy().catch(() => {});
}

const TEXT_EXTENSIONS = new Set([
  'txt',
  'log',
  'md',
  'markdown',
  'csv',
  'tsv',
  'json',
  'xml',
  'yaml',
  'yml',
  'ics',
  'js',
  'mjs',
  'cjs',
  'ts',
  'tsx',
  'jsx',
  'py',
  'go',
  'rs',
  'java',
  'c',
  'cpp',
  'h',
  'hpp',
  'css',
  'scss',
  'html',
  'htm',
  'sh',
  'bash',
  'sql',
  'toml',
  'ini',
  'conf',
  'diff',
  'patch',
  'svg',
]);

const IMAGE_EXTENSIONS = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'ico', 'avif']);
const AUDIO_EXTENSIONS = new Set(['mp3', 'wav', 'ogg', 'm4a', 'aac', 'flac', 'opus']);
const VIDEO_EXTENSIONS = new Set(['mp4', 'webm', 'mov', 'm4v', 'ogv']);

const MAX_TEXT_PREVIEW_BYTES = 512 * 1024; // 512 KiB

function fileExtOf(filename: string): string {
  const idx = filename.lastIndexOf('.');
  if (idx < 0 || idx === filename.length - 1) return '';
  return filename.slice(idx + 1).toLowerCase();
}

export function classifyAttachmentPreview(att: AttachmentMeta): PreviewKind {
  const ct = (att.content_type || '').toLowerCase().split(';')[0].trim();
  const ext = fileExtOf(att.filename || '');

  if (ct === 'image/svg+xml' || ext === 'svg') {
    return 'text';
  }
  if (ct.startsWith('image/') || IMAGE_EXTENSIONS.has(ext)) {
    return 'image';
  }
  if (ct === 'application/pdf' || ext === 'pdf') {
    return 'pdf';
  }
  if (ct.startsWith('audio/') || AUDIO_EXTENSIONS.has(ext)) {
    return 'audio';
  }
  if (ct.startsWith('video/') || VIDEO_EXTENSIONS.has(ext)) {
    return 'video';
  }
  if (
    ct.startsWith('text/') ||
    ct === 'application/json' ||
    ct === 'application/ld+json' ||
    ct === 'application/xml' ||
    ct === 'application/javascript' ||
    ct === 'application/typescript' ||
    ct === 'application/csv' ||
    ct === 'application/ics' ||
    TEXT_EXTENSIONS.has(ext)
  ) {
    return 'text';
  }
  return 'unsupported';
}

export function isPreviewableAttachment(att: AttachmentMeta): boolean {
  return classifyAttachmentPreview(att) !== 'unsupported';
}

interface AttachmentPreviewModalProps {
  attachment: AttachmentMeta | null;
  isOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  onClose?: () => void;
}

export function AttachmentPreviewModal({
  attachment,
  isOpen,
  onOpenChange,
  onClose,
}: AttachmentPreviewModalProps) {
  const { t } = useTranslation('mail');
  const open = isOpen ?? Boolean(attachment);
  const kind: PreviewKind = attachment ? classifyAttachmentPreview(attachment) : 'unsupported';

  // Text preview state
  const [textContent, setTextContent] = useState('');
  const [textTruncated, setTextTruncated] = useState(false);
  const [textLoading, setTextLoading] = useState(false);

  // PDF preview state
  const [pdfDoc, setPdfDoc] = useState<PDFDocumentProxy | null>(null);
  const [pdfPage, setPdfPage] = useState(1);
  const [pdfNumPages, setPdfNumPages] = useState(0);
  const [pdfZoom, setPdfZoom] = useState(1.2);
  const [pdfLoading, setPdfLoading] = useState(false);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);

  // Shared preview error
  const [error, setError] = useState<string | null>(null);
  const [mediaError, setMediaError] = useState(false);

  const handleClose = () => {
    onOpenChange?.(false);
    onClose?.();
  };

  // Load text / PDF content when attachment changes
  useEffect(() => {
    setError(null);
    setMediaError(false);
    setTextContent('');
    setTextTruncated(false);
    setTextLoading(false);
    setPdfPage(1);
    setPdfNumPages(0);
    setPdfZoom(1.2);

    if (!open || !attachment) {
      setPdfDoc((prev) => {
        disposePdfDocument(prev);
        return null;
      });
      return;
    }

    if (kind !== 'text' && kind !== 'pdf') {
      return;
    }

    const controller = new AbortController();
    let cancelled = false;
    let loadedDoc: PDFDocumentProxy | null = null;

    if (kind === 'text') {
      setTextLoading(true);
      void (async () => {
        try {
          const res = await fetch(api.getAttachmentUrl(attachment.id, true), {
            credentials: 'include',
            signal: controller.signal,
          });
          if (!res.ok) {
            throw new Error(`HTTP ${res.status}`);
          }

          let bytes: Uint8Array;
          let truncated = false;
          const reader = res.body?.getReader();
          if (reader) {
            const chunks: Uint8Array[] = [];
            let total = 0;
            while (true) {
              const { done, value } = await reader.read();
              if (done) break;
              if (!value) continue;
              const remaining = MAX_TEXT_PREVIEW_BYTES - total;
              if (value.byteLength > remaining) {
                chunks.push(value.subarray(0, remaining));
                total += remaining;
                truncated = true;
                try {
                  await reader.cancel();
                } catch {
                  // ignore reader cancel failure
                }
                break;
              }
              chunks.push(value);
              total += value.byteLength;
              if (total >= MAX_TEXT_PREVIEW_BYTES) {
                truncated = attachment.size_bytes > MAX_TEXT_PREVIEW_BYTES;
                break;
              }
            }
            bytes = new Uint8Array(total);
            let offset = 0;
            for (const c of chunks) {
              bytes.set(c, offset);
              offset += c.byteLength;
            }
          } else {
            const rawBuf = await res.arrayBuffer();
            if (rawBuf.byteLength > MAX_TEXT_PREVIEW_BYTES) {
              truncated = true;
              bytes = new Uint8Array(rawBuf, 0, MAX_TEXT_PREVIEW_BYTES);
            } else {
              bytes = new Uint8Array(rawBuf);
            }
          }

          if (cancelled) return;
          const decoded = new TextDecoder('utf-8', { fatal: false }).decode(bytes);
          setTextContent(decoded);
          setTextTruncated(truncated);
        } catch (err) {
          if (cancelled || (err instanceof DOMException && err.name === 'AbortError')) return;
          setError(err instanceof Error ? err.message : t('attachment.previewFailed'));
        } finally {
          if (!cancelled) setTextLoading(false);
        }
      })();
    } else if (kind === 'pdf') {
      setPdfLoading(true);
      void (async () => {
        try {
          const res = await fetch(api.getAttachmentUrl(attachment.id, true), {
            credentials: 'include',
            signal: controller.signal,
          });
          if (!res.ok) {
            throw new Error(`HTTP ${res.status}`);
          }
          const buf = await res.arrayBuffer();
          if (cancelled) return;

          const pdfjsLib = await import('pdfjs-dist');
          if (cancelled) return;
          pdfjsLib.GlobalWorkerOptions.workerSrc = new URL(
            'pdfjs-dist/build/pdf.worker.min.mjs',
            import.meta.url,
          ).toString();

          const loadingTask = pdfjsLib.getDocument({ data: new Uint8Array(buf) });
          const doc = await loadingTask.promise;
          if (cancelled) {
            disposePdfDocument(doc);
            return;
          }
          loadedDoc = doc;
          setPdfDoc((prev) => {
            if (prev && prev !== doc) disposePdfDocument(prev);
            return doc;
          });
          setPdfNumPages(doc.numPages);
          setPdfPage(1);
        } catch (err) {
          if (cancelled || (err instanceof DOMException && err.name === 'AbortError')) return;
          setError(err instanceof Error ? err.message : t('attachment.previewFailed'));
        } finally {
          if (!cancelled) setPdfLoading(false);
        }
      })();
    }

    return () => {
      cancelled = true;
      controller.abort();
      if (loadedDoc) {
        disposePdfDocument(loadedDoc);
      }
    };
  }, [attachment, kind, open, t]);

  // Render active PDF page onto canvas
  useEffect(() => {
    if (!open || kind !== 'pdf' || !pdfDoc || !canvasRef.current) return;
    let cancelled = false;
    let activeTask: RenderTask | null = null;

    void (async () => {
      try {
        const page = await pdfDoc.getPage(pdfPage);
        if (cancelled || !canvasRef.current) return;

        const canvas = canvasRef.current;
        const dpr = typeof window !== 'undefined' ? Math.min(window.devicePixelRatio || 1, 2) : 1;
        const viewport = page.getViewport({ scale: pdfZoom * dpr });
        const cssViewport = page.getViewport({ scale: pdfZoom });

        canvas.width = Math.max(1, Math.floor(viewport.width));
        canvas.height = Math.max(1, Math.floor(viewport.height));
        canvas.style.width = `${Math.max(1, Math.floor(cssViewport.width))}px`;
        canvas.style.height = `${Math.max(1, Math.floor(cssViewport.height))}px`;

        const ctx = canvas.getContext('2d');
        if (!ctx) return;
        activeTask = page.render({
          canvas,
          canvasContext: ctx,
          viewport,
        });
        await activeTask.promise;
      } catch (err) {
        if (cancelled) return;
        const name = err instanceof Error ? err.name : '';
        if (name === 'RenderingCancelledException') return;
        setError(err instanceof Error ? err.message : t('attachment.previewFailed'));
      }
    })();

    return () => {
      cancelled = true;
      if (activeTask) {
        activeTask.cancel();
      }
    };
  }, [open, kind, pdfDoc, pdfPage, pdfZoom, t]);

  if (!attachment) return null;

  const downloadHref = api.getAttachmentUrl(attachment.id, false, true);
  const inlineHref = api.getAttachmentUrl(attachment.id, true);

  const HeaderIcon =
    kind === 'image' ? Picture : kind === 'audio' ? MusicNote : kind === 'video' ? Video : FileCode;

  return (
    <Modal.Backdrop
      isOpen={open}
      variant="opaque"
      onOpenChange={(next) => {
        if (!next) handleClose();
      }}
    >
      <Modal.Container size="lg" scroll="inside">
        <Modal.Dialog className="sm:max-w-4xl">
          <Modal.CloseTrigger />
          <Modal.Header>
            <div className="flex items-center gap-2.5 pr-8">
              <div className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-default text-foreground">
                <HeaderIcon className="size-4" />
              </div>
              <div className="min-w-0">
                <Modal.Heading className="truncate">{attachment.filename}</Modal.Heading>
                <p className="truncate font-mono text-xs text-muted">
                  {attachment.content_type || 'application/octet-stream'} · {formatBytes(attachment.size_bytes)}
                </p>
              </div>
            </div>
          </Modal.Header>

          <Modal.Body className="space-y-3">
            {error && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Title>{t('attachment.previewFailed')}</Alert.Title>
                  <Alert.Description className="text-xs">{error}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            {kind === 'image' && !mediaError && (
              <div className="flex max-h-[68vh] items-center justify-center overflow-auto rounded-xl bg-surface-secondary/75 p-3 ring-1 ring-inset ring-border/45">
                <img
                  src={inlineHref}
                  alt={attachment.filename}
                  onError={() => setMediaError(true)}
                  className="max-h-[62vh] max-w-full rounded-lg object-contain"
                />
              </div>
            )}

            {kind === 'image' && mediaError && (
              <Alert status="warning">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs">{t('attachment.previewFailed')}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            {kind === 'pdf' && (
              <div className="space-y-2.5">
                {pdfDoc && pdfNumPages > 0 && (
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-surface-secondary/75 px-3 py-1.5 ring-1 ring-inset ring-border/45">
                    <div className="flex items-center gap-1">
                      <Tooltip delay={200}>
                        <Tooltip.Trigger>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('attachment.pdfPrevPage')}
                            isDisabled={pdfPage <= 1}
                            onPress={() => setPdfPage((p) => Math.max(1, p - 1))}
                          >
                            <ChevronLeft className="size-4" />
                          </Button>
                        </Tooltip.Trigger>
                        <Tooltip.Content>
                          <p className="text-xs">{t('attachment.pdfPrevPage')}</p>
                        </Tooltip.Content>
                      </Tooltip>
                      <span className="px-2 font-mono text-xs text-foreground tabular-nums">
                        {t('attachment.pdfPageOf', { page: pdfPage, total: pdfNumPages })}
                      </span>
                      <Tooltip delay={200}>
                        <Tooltip.Trigger>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('attachment.pdfNextPage')}
                            isDisabled={pdfPage >= pdfNumPages}
                            onPress={() => setPdfPage((p) => Math.min(pdfNumPages, p + 1))}
                          >
                            <ChevronRight className="size-4" />
                          </Button>
                        </Tooltip.Trigger>
                        <Tooltip.Content>
                          <p className="text-xs">{t('attachment.pdfNextPage')}</p>
                        </Tooltip.Content>
                      </Tooltip>
                    </div>

                    <div className="flex items-center gap-1">
                      <Tooltip delay={200}>
                        <Tooltip.Trigger>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('attachment.pdfZoomOut')}
                            isDisabled={pdfZoom <= 0.6}
                            onPress={() => setPdfZoom((z) => Math.max(0.5, Number((z - 0.25).toFixed(2))))}
                          >
                            <MagnifierMinus className="size-4" />
                          </Button>
                        </Tooltip.Trigger>
                        <Tooltip.Content>
                          <p className="text-xs">{t('attachment.pdfZoomOut')}</p>
                        </Tooltip.Content>
                      </Tooltip>
                      <span className="w-12 text-center font-mono text-xs text-muted tabular-nums">
                        {Math.round(pdfZoom * 100)}%
                      </span>
                      <Tooltip delay={200}>
                        <Tooltip.Trigger>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('attachment.pdfZoomIn')}
                            isDisabled={pdfZoom >= 2.5}
                            onPress={() => setPdfZoom((z) => Math.min(2.5, Number((z + 0.25).toFixed(2))))}
                          >
                            <MagnifierPlus className="size-4" />
                          </Button>
                        </Tooltip.Trigger>
                        <Tooltip.Content>
                          <p className="text-xs">{t('attachment.pdfZoomIn')}</p>
                        </Tooltip.Content>
                      </Tooltip>
                    </div>
                  </div>
                )}

                {pdfLoading ? (
                  <div className="flex flex-col items-center justify-center gap-2 py-14 text-xs text-muted">
                    <Spinner size="md" />
                    <span>{t('attachment.pdfLoading')}</span>
                  </div>
                ) : pdfDoc ? (
                  <div className="flex max-h-[62vh] justify-center overflow-auto rounded-xl bg-surface-secondary/65 p-3 ring-1 ring-inset ring-border/45">
                    <canvas ref={canvasRef} className="rounded-md bg-white shadow-sm" />
                  </div>
                ) : null}
              </div>
            )}

            {kind === 'text' && (
              <div className="space-y-2">
                {textTruncated && (
                  <Alert status="warning">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description className="text-xs">{t('attachment.textTruncated')}</Alert.Description>
                    </Alert.Content>
                  </Alert>
                )}
                {textLoading ? (
                  <div className="flex flex-col items-center justify-center gap-2 py-14 text-xs text-muted">
                    <Spinner size="md" />
                    <span>{t('attachment.textLoading')}</span>
                  </div>
                ) : (
                  <pre className="max-h-[62vh] overflow-auto rounded-xl bg-surface-secondary/75 p-3.5 font-mono text-xs leading-relaxed whitespace-pre-wrap break-words text-foreground ring-1 ring-inset ring-border/45">
                    {textContent}
                  </pre>
                )}
              </div>
            )}

            {kind === 'audio' && !mediaError && (
              <div className="rounded-xl bg-surface-secondary/75 p-4 ring-1 ring-inset ring-border/45">
                <audio
                  controls
                  src={inlineHref}
                  onError={() => setMediaError(true)}
                  className="w-full"
                />
              </div>
            )}

            {kind === 'video' && !mediaError && (
              <div className="flex items-center justify-center overflow-hidden rounded-xl bg-black ring-1 ring-inset ring-border/45">
                <video
                  controls
                  src={inlineHref}
                  onError={() => setMediaError(true)}
                  className="max-h-[64vh] w-full"
                />
              </div>
            )}

            {(kind === 'audio' || kind === 'video') && mediaError && (
              <Alert status="warning">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs">{t('attachment.previewFailed')}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            {kind === 'unsupported' && (
              <Alert status="accent">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs">{t('attachment.unsupportedPreview')}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}
          </Modal.Body>

          <Modal.Footer className="justify-between">
            <a
              href={downloadHref}
              download={attachment.filename}
              className="inline-flex h-8 items-center gap-1.5 rounded-xl bg-accent px-3 text-xs font-medium text-accent-foreground transition-opacity hover:opacity-90"
            >
              <ArrowDownToLine className="size-3.5" />
              {t('attachment.download')}
            </a>
            <Button size="sm" variant="tertiary" onPress={handleClose}>
              {t('attachment.closePreview')}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
