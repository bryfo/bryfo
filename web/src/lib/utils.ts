import { clsx, type ClassValue } from 'clsx';
import { twMerge } from 'tailwind-merge';

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

export function formatRelativeTime(iso: string, locale = 'en'): string {
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  const isZh = locale.toLowerCase().startsWith('zh');
  const isEn = !isZh;
  const now = new Date();
  const diffMs = now.getTime() - dt.getTime();
  if (diffMs < 60_000) return isEn ? 'Just now' : '刚刚';

  const sameDay =
    dt.getFullYear() === now.getFullYear() &&
    dt.getMonth() === now.getMonth() &&
    dt.getDate() === now.getDate();
  if (sameDay) {
    return dt.toLocaleTimeString(isEn ? 'en-US' : 'zh-CN', {
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    });
  }

  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (
    dt.getFullYear() === yesterday.getFullYear() &&
    dt.getMonth() === yesterday.getMonth() &&
    dt.getDate() === yesterday.getDate()
  ) {
    return isEn ? 'Yesterday' : '昨天';
  }

  if (dt.getFullYear() === now.getFullYear()) {
    if (isEn) {
      return dt.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
    }
    return `${dt.getMonth() + 1}月${dt.getDate()}日`;
  }
  if (isEn) {
    return dt.toLocaleDateString('en-US', { year: 'numeric', month: 'short', day: 'numeric' });
  }
  return `${dt.getFullYear()}/${dt.getMonth() + 1}/${dt.getDate()}`;
}

export function formatFullTime(iso: string, locale = 'en'): string {
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  const isZh = locale.toLowerCase().startsWith('zh');
  const isEn = !isZh;
  return dt.toLocaleString(isEn ? 'en-US' : 'zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function initialsOf(name: string, email: string): string {
  const rawName = (name || '').trim();
  const cleanedName = rawName
    .replace(/\([^)]*\)|（[^）]*）|\[[^\]]*\]|<[^>]*>/g, ' ')
    .trim();
  const base =
    cleanedName ||
    rawName ||
    (email || '').trim().split('@')[0] ||
    '';
  const tokens = base.match(/[\p{L}\p{N}]+/gu) ?? [];
  const firstToken = tokens[0];
  const secondToken = tokens[1];
  if (firstToken && secondToken) {
    return ((Array.from(firstToken)[0] ?? '') + (Array.from(secondToken)[0] ?? '')).toUpperCase();
  }
  if (firstToken) {
    return Array.from(firstToken).slice(0, 2).join('').toUpperCase();
  }
  const fallback = Array.from((name || email || '?').trim())[0];
  return (fallback || '?').toUpperCase();
}

export function splitAddresses(raw: string): string[] {
  return raw
    .split(/[,;，；\s]+/)
    .map((s) => s.trim())
    .filter((s) => s.includes('@'));
}

export function formatShortAccountPrefix(accountName?: string, accountEmail?: string): string {
  const name = accountName?.trim() ?? '';
  if (name && !name.includes('@')) {
    return name;
  }
  const email = (accountEmail || name).trim();
  if (!email) return '';
  return email.split('@')[0] || email;
}
