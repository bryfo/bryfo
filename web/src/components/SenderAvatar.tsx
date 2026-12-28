import { useState } from 'react';
import { Avatar } from '@heroui/react';
import { cn, initialsOf } from '@/lib/utils';

interface SenderAvatarProps {
  name?: string;
  email?: string;
  size?: 'sm' | 'md';
  className?: string;
}

const MAX_FAILED_DOMAINS = 500;
const FAILED_DOMAIN_TTL_MS = 5 * 60 * 1000;
const failedDomains = new Map<string, number>();

function hasFailedDomain(domain: string): boolean {
  const ts = failedDomains.get(domain);
  if (ts === undefined) return false;
  if (Date.now() - ts > FAILED_DOMAIN_TTL_MS) {
    failedDomains.delete(domain);
    return false;
  }
  return true;
}

function recordFailedDomain(domain: string): void {
  if (!domain) return;
  if (failedDomains.size >= MAX_FAILED_DOMAINS && !failedDomains.has(domain)) {
    const oldest = failedDomains.keys().next().value;
    if (oldest !== undefined) {
      failedDomains.delete(oldest);
    }
  }
  failedDomains.set(domain, Date.now());
}

function extractDomain(email?: string): string {
  if (!email) return '';
  const idx = email.lastIndexOf('@');
  if (idx < 0) return '';
  const domain = email.slice(idx + 1).trim().toLowerCase();
  if (!domain.includes('.') || domain.includes(' ')) return '';
  return domain;
}

export function SenderAvatar({ name, email, size = 'md', className }: SenderAvatarProps) {
  const domain = extractDomain(email);
  const [imgFailed, setImgFailed] = useState(() => !domain || hasFailedDomain(domain));

  return (
    <Avatar
      size={size}
      className={cn('shrink-0', size === 'sm' ? 'size-8' : 'size-9', className)}
    >
      {domain && !imgFailed ? (
        <Avatar.Image
          alt={name || email || ''}
          src={`/api/v1/bimi/${encodeURIComponent(domain)}`}
          loading="lazy"
          decoding="async"
          className="bg-white object-contain p-0.5"
          onError={() => {
            recordFailedDomain(domain);
            setImgFailed(true);
          }}
        />
      ) : null}
      <Avatar.Fallback>{initialsOf(name ?? '', email ?? '')}</Avatar.Fallback>
    </Avatar>
  );
}
