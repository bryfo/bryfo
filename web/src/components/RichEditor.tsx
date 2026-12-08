import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useEditor, useEditorState, EditorContent } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import Placeholder from '@tiptap/extension-placeholder';
import { Bold, Code, Italic, ListOl, ListUl, QuoteClose } from '@gravity-ui/icons';
import { Button, Spinner, Toolbar, Tooltip, toast } from '@heroui/react';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { UploadedBlob } from '@/lib/api/types';
import { cn } from '@/lib/utils';

interface RichEditorProps {
  placeholder?: string;
  initialHTML?: string;
  externalHTML?: string;
  externalVersion?: number;
  onChange: (html: string, text: string) => void;
  onShortcutSend?: () => void;
  onUploadedAttachment?: (blob: UploadedBlob) => void;
  onUploadFiles?: (files: File[]) => Promise<void> | void;
  minHeightClass?: string;
}

const UNSAFE_TAGS_SELECTOR = 'script,iframe,object,embed,applet,meta,base,link,style,svg,math,form';
const UNSAFE_URL_RE = /^\s*(?:javascript|vbscript|data\s*:\s*text\/html)/i;

function sanitizePastedHtml(rawHtml: string): string {
  if (!rawHtml || typeof DOMParser === 'undefined') return rawHtml;
  const parser = new DOMParser();
  const doc = parser.parseFromString(rawHtml, 'text/html');
  doc.querySelectorAll(UNSAFE_TAGS_SELECTOR).forEach((el) => el.remove());
  doc.querySelectorAll('*').forEach((el) => {
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (name.startsWith('on') || name === 'srcdoc') {
        el.removeAttribute(attr.name);
        continue;
      }
      if (
        (name === 'href' || name === 'src' || name === 'xlink:href' || name === 'formaction') &&
        UNSAFE_URL_RE.test(attr.value)
      ) {
        el.removeAttribute(attr.name);
      }
    }
  });
  return doc.body.innerHTML;
}

function collectClipboardImageFiles(clipboardData: DataTransfer | null): File[] {
  if (!clipboardData) return [];
  const out: File[] = [];
  const seen = new Set<string>();

  const pushFile = (file: File | null) => {
    if (!file || !file.type.startsWith('image/')) return;
    const sig = `${file.name}:${file.size}:${file.type}`;
    if (seen.has(sig)) return;
    seen.add(sig);
    out.push(file);
  };

  if (clipboardData.files) {
    for (const f of Array.from(clipboardData.files)) {
      pushFile(f);
    }
  }
  if (clipboardData.items) {
    for (const item of Array.from(clipboardData.items)) {
      if (item.kind === 'file' && item.type.startsWith('image/')) {
        pushFile(item.getAsFile());
      }
    }
  }
  return out;
}

export function RichEditor({
  placeholder,
  initialHTML = '',
  externalHTML,
  externalVersion = 0,
  onChange,
  onShortcutSend,
  onUploadedAttachment,
  onUploadFiles,
  minHeightClass = 'min-h-[180px]',
}: RichEditorProps) {
  const { t } = useTranslation('mail');
  const resolvedPlaceholder = placeholder ?? t('editor.placeholder');
  const [uploadingImage, setUploadingImage] = useState(false);

  const onShortcutSendRef = useRef(onShortcutSend);
  const onUploadedAttachmentRef = useRef(onUploadedAttachment);
  const onUploadFilesRef = useRef(onUploadFiles);
  onShortcutSendRef.current = onShortcutSend;
  onUploadedAttachmentRef.current = onUploadedAttachment;
  onUploadFilesRef.current = onUploadFiles;

  const handleImageFilesRef = useRef<(files: File[]) => void>(() => {});
  handleImageFilesRef.current = (files: File[]) => {
    if (files.length === 0) return;
    if (onUploadFilesRef.current) {
      void onUploadFilesRef.current(files);
      return;
    }
    setUploadingImage(true);
    void (async () => {
      try {
        for (const f of files) {
          const res = await api.uploadAttachment(f);
          onUploadedAttachmentRef.current?.(res.attachment);
          toast.success(t('editor.imageAttached', { filename: res.attachment.filename }));
        }
      } catch (err) {
        showErrorToast(err, t('editor.imageUploadFailed'));
      } finally {
        setUploadingImage(false);
      }
    })();
  };

  const editor = useEditor({
    immediatelyRender: false,
    shouldRerenderOnTransaction: false,
    extensions: [
      StarterKit.configure({
        link: { openOnClick: false },
      }),
      Placeholder.configure({ placeholder: resolvedPlaceholder }),
    ],
    content: initialHTML,
    onUpdate: ({ editor: ed }) => {
      onChange(ed.getHTML(), ed.getText());
    },
    editorProps: {
      transformPastedHTML: sanitizePastedHtml,
      handleKeyDown: (_view, event) => {
        if ((event.metaKey || event.ctrlKey) && event.key === 'Enter' && onShortcutSendRef.current) {
          event.preventDefault();
          onShortcutSendRef.current();
          return true;
        }
        return false;
      },
      handlePaste: (_view, event) => {
        const images = collectClipboardImageFiles(event.clipboardData);
        if (images.length === 0) return false;
        event.preventDefault();
        handleImageFilesRef.current(images);
        return true;
      },
      handleDrop: (_view, event, _slice, moved) => {
        if (moved || !event.dataTransfer?.files || event.dataTransfer.files.length === 0) {
          return false;
        }
        const images = Array.from(event.dataTransfer.files).filter((f) => f.type.startsWith('image/'));
        if (images.length === 0) return false;
        event.preventDefault();
        event.stopPropagation();
        handleImageFilesRef.current(images);
        return true;
      },
    },
  });

  const activeState = useEditorState({
    editor,
    selector: ({ editor: ed }) => ({
      bold: ed?.isActive('bold') ?? false,
      italic: ed?.isActive('italic') ?? false,
      bulletList: ed?.isActive('bulletList') ?? false,
      orderedList: ed?.isActive('orderedList') ?? false,
      blockquote: ed?.isActive('blockquote') ?? false,
      codeBlock: ed?.isActive('codeBlock') ?? false,
    }),
  });

  useEffect(() => {
    if (!editor || externalVersion === 0 || externalHTML === undefined) return;
    editor.commands.setContent(externalHTML, { emitUpdate: false });
    onChange(editor.getHTML(), editor.getText());
  }, [editor, externalHTML, externalVersion, onChange]);

  if (!editor) return null;

  const actions = [
    {
      key: 'bold',
      label: t('editor.bold'),
      icon: Bold,
      active: activeState?.bold ?? false,
      run: () => editor.chain().focus().toggleBold().run(),
    },
    {
      key: 'italic',
      label: t('editor.italic'),
      icon: Italic,
      active: activeState?.italic ?? false,
      run: () => editor.chain().focus().toggleItalic().run(),
    },
    {
      key: 'bullet',
      label: t('editor.bulletList'),
      icon: ListUl,
      active: activeState?.bulletList ?? false,
      run: () => editor.chain().focus().toggleBulletList().run(),
    },
    {
      key: 'ordered',
      label: t('editor.orderedList'),
      icon: ListOl,
      active: activeState?.orderedList ?? false,
      run: () => editor.chain().focus().toggleOrderedList().run(),
    },
    {
      key: 'quote',
      label: t('editor.quote'),
      icon: QuoteClose,
      active: activeState?.blockquote ?? false,
      run: () => editor.chain().focus().toggleBlockquote().run(),
    },
    {
      key: 'code',
      label: t('editor.codeBlock'),
      icon: Code,
      active: activeState?.codeBlock ?? false,
      run: () => editor.chain().focus().toggleCodeBlock().run(),
    },
  ];

  return (
    <div className="flex flex-col overflow-hidden rounded-xl border border-border bg-background/60">
      <Toolbar
        aria-label={t('editor.toolbar')}
        className="flex w-full items-center justify-between gap-1 rounded-none border-b border-border px-2 py-1"
      >
        <div className="flex items-center gap-0.5">
          {actions.map(({ key, label, icon: Icon, active, run }) => (
            <Tooltip key={key} delay={400}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant={active ? 'secondary' : 'ghost'}
                  aria-label={label}
                  onPress={run}
                >
                  <Icon className="size-3.5" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content>
                <p className="text-xs">{label}</p>
              </Tooltip.Content>
            </Tooltip>
          ))}
        </div>
        {uploadingImage && (
          <span className="inline-flex items-center gap-1.5 pr-1 text-[11px] text-muted">
            <Spinner size="sm" color="accent" />
            <span>{t('editor.imageUploading')}</span>
          </span>
        )}
      </Toolbar>
      <div className={cn('overflow-y-auto px-3.5 py-3', minHeightClass)}>
        <EditorContent editor={editor} />
      </div>
    </div>
  );
}
