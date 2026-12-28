import type { AttachmentMeta } from '@/lib/api/types';

export type PreviewKind = 'image' | 'pdf' | 'text' | 'audio' | 'video' | 'unsupported';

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
