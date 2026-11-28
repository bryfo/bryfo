import { useId } from 'react';

interface BryfoLogoProps {
  className?: string;
}

export function BryfoLogo({ className = 'size-8' }: BryfoLogoProps) {
  const uid = useId().replace(/:/g, '');
  const bgId = `bryfo-bg-${uid}`;
  const upId = `bryfo-up-${uid}`;
  const loId = `bryfo-lo-${uid}`;
  const shId = `bryfo-sh-${uid}`;

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 512 512"
      fill="none"
      aria-hidden="true"
      className={className}
    >
      <defs>
        <linearGradient id={bgId} x1="64" y1="32" x2="448" y2="480" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#11192C" />
          <stop offset="100%" stopColor="#080B12" />
        </linearGradient>
        <linearGradient id={upId} x1="140" y1="130" x2="366" y2="246" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#1D4ED8" />
          <stop offset="100%" stopColor="#3B82F6" />
        </linearGradient>
        <linearGradient id={loId} x1="237" y1="256" x2="376" y2="388" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#2563EB" />
          <stop offset="100%" stopColor="#1D4ED8" />
        </linearGradient>
        <linearGradient id={shId} x1="130" y1="336" x2="237" y2="276" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#DCE6F7" />
          <stop offset="100%" stopColor="#F8FAFC" />
        </linearGradient>
      </defs>
      <rect
        x="24"
        y="24"
        width="464"
        height="464"
        rx="112"
        fill={`url(#${bgId})`}
        stroke="#1E293B"
        strokeWidth="6"
      />
      <path
        d="M130 170L267 110L348 150C360 156 366 167 366 181V210C366 223 358 234 345 240L237 256L130 170Z"
        fill={`url(#${upId})`}
      />
      <path
        d="M130 170L267 110L352 152L241 212C234 215.8 225.5 215.5 218.8 211.2L130 170Z"
        fill="#FFFFFF"
      />
      <path d="M237 256L320 243L368 268C377 273 382 282 382 293V324L237 256Z" fill="#F8FAFC" />
      <path d="M237 256L382 324L237 388V256Z" fill={`url(#${loId})`} />
      <path d="M130 170L237 256L130 336V170Z" fill="#FFFFFF" />
      <path d="M130 336L237 256V388L130 336Z" fill={`url(#${shId})`} />
    </svg>
  );
}
