import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ClipboardEvent,
  type KeyboardEvent,
} from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Xmark } from '@gravity-ui/icons';
import { Chip, Label } from '@heroui/react';
import { api } from '@/lib/api/client';
import type { Contact } from '@/lib/api/types';
import { cn, splitAddresses } from '@/lib/utils';

const SIMPLE_EMAIL_RE = /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/;
const RFC5322_ANGLE_RE =
  /^(?:(?:"((?:\\.|[^"\\])*)"|([^<>"]*?))\s*)?<\s*([^\s@<>]+@[^\s@<>]+\.[^\s@<>]+)\s*>$/;

export function extractEmailAddress(token: string): string {
  const trimmed = token.trim();
  const angleMatch = RFC5322_ANGLE_RE.exec(trimmed);
  if (angleMatch) {
    return angleMatch[3].trim().toLowerCase();
  }
  return trimmed.toLowerCase();
}

export function formatChipLabel(token: string): { label: string; email: string; valid: boolean } {
  const trimmed = token.trim();
  const angleMatch = RFC5322_ANGLE_RE.exec(trimmed);
  if (angleMatch) {
    const rawName = angleMatch[1] !== undefined ? angleMatch[1].replace(/\\"/g, '"') : angleMatch[2] || '';
    const displayName = rawName.trim();
    const email = angleMatch[3].trim();
    return {
      label: displayName || email,
      email,
      valid: SIMPLE_EMAIL_RE.test(email),
    };
  }
  return {
    label: trimmed,
    email: trimmed,
    valid: SIMPLE_EMAIL_RE.test(trimmed),
  };
}

function splitTopLevelDelimiters(raw: string): string[] {
  const out: string[] = [];
  let buf = '';
  let inQuotes = false;
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (ch === '"' && (i === 0 || raw[i - 1] !== '\\')) {
      inQuotes = !inQuotes;
      buf += ch;
      continue;
    }
    if (!inQuotes && (ch === ',' || ch === ';' || ch === '，' || ch === '；' || ch === '\n' || ch === '\r')) {
      if (buf.trim()) out.push(buf.trim());
      buf = '';
      continue;
    }
    buf += ch;
  }
  if (buf.trim()) out.push(buf.trim());
  return out;
}

export function parseAddressInput(raw: string): string[] {
  const chunks = splitTopLevelDelimiters(raw);
  const out: string[] = [];
  for (const chunk of chunks) {
    if (RFC5322_ANGLE_RE.test(chunk)) {
      out.push(chunk);
    } else {
      for (const email of splitAddresses(chunk)) {
        out.push(email);
      }
    }
  }
  return out;
}

export function mergeAddressLists(existing: string[], incomingRaw: string): string[] {
  const parsed = parseAddressInput(incomingRaw);
  if (parsed.length === 0) return existing;
  const seen = new Set(existing.map(extractEmailAddress));
  const next = [...existing];
  for (const item of parsed) {
    const key = extractEmailAddress(item);
    if (!key || seen.has(key)) continue;
    seen.add(key);
    next.push(item);
  }
  return next;
}

function formatContactAddress(contact: Contact): string {
  const name = (contact.display_name || '').trim();
  const email = contact.email.trim();
  if (!name || name.toLowerCase() === email.toLowerCase()) {
    return email;
  }
  const safeName = /[,;<>"]/.test(name) ? `"${name.replace(/"/g, '\\"')}"` : name;
  return `${safeName} <${email}>`;
}

interface AddressChipInputProps {
  id?: string;
  name?: string;
  label?: string;
  inlineLabel?: boolean;
  labelClassName?: string;
  placeholder?: string;
  ariaLabel?: string;
  value: string[];
  onChange: (next: string[]) => void;
  onRawInputChange?: (raw: string) => void;
  variant?: 'primary' | 'secondary';
  className?: string;
  disabled?: boolean;
}

export function AddressChipInput({
  id,
  name,
  label,
  inlineLabel = false,
  labelClassName,
  placeholder,
  ariaLabel,
  value,
  onChange,
  onRawInputChange,
  variant = 'secondary',
  className,
  disabled = false,
}: AddressChipInputProps) {
  const { t } = useTranslation('mail');
  const reactId = useId();
  const listboxId = `${id || reactId}-listbox`;
  const [rawInput, setRawInput] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [focused, setFocused] = useState(false);
  const [highlightIdx, setHighlightIdx] = useState(-1);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const onRawInputChangeRef = useRef(onRawInputChange);
  onRawInputChangeRef.current = onRawInputChange;

  useEffect(() => {
    onRawInputChangeRef.current?.(rawInput);
  }, [rawInput]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQuery(rawInput.trim());
    }, 180);
    return () => window.clearTimeout(timer);
  }, [rawInput]);

  const contactsQuery = useQuery({
    queryKey: ['contacts', 'autocomplete', debouncedQuery],
    queryFn: () => api.listContacts(debouncedQuery, 8),
    enabled: focused && !disabled,
    staleTime: 30_000,
    retry: false,
  });

  const existingEmailSet = useMemo(() => new Set(value.map(extractEmailAddress)), [value]);

  const suggestions = useMemo(() => {
    const list = contactsQuery.data?.contacts ?? [];
    return list.filter((c) => !existingEmailSet.has(c.email.trim().toLowerCase()));
  }, [contactsQuery.data, existingEmailSet]);

  const showDropdown = focused && !disabled && suggestions.length > 0 && rawInput.trim().length > 0;

  useEffect(() => {
    setHighlightIdx(showDropdown ? 0 : -1);
  }, [showDropdown, suggestions.length]);

  function commitRaw(raw: string) {
    const trimmed = raw.trim();
    if (!trimmed) return;
    const parsed = parseAddressInput(trimmed);
    if (parsed.length > 0) {
      onChange(mergeAddressLists(value, trimmed));
      setRawInput('');
      return;
    }
    if (trimmed.includes('@')) {
      onChange(mergeAddressLists(value, trimmed));
      setRawInput('');
    }
  }

  function addContact(contact: Contact) {
    const formatted = formatContactAddress(contact);
    const key = contact.email.trim().toLowerCase();
    if (!existingEmailSet.has(key)) {
      onChange([...value, formatted]);
    }
    setRawInput('');
    setHighlightIdx(-1);
    inputRef.current?.focus();
  }

  function removeAt(index: number) {
    onChange(value.filter((_, idx) => idx !== index));
    inputRef.current?.focus();
  }

  function handleInputChange(nextRaw: string) {
    if (/[,;，；\n\r]/.test(nextRaw)) {
      const hasTrailingDelimiter = /[,;，；\n\r]\s*$/.test(nextRaw);
      const segments = splitTopLevelDelimiters(nextRaw);
      if (hasTrailingDelimiter) {
        const merged = mergeAddressLists(value, nextRaw);
        onChange(merged);
        setRawInput('');
        return;
      }
      if (segments.length > 1) {
        const head = segments.slice(0, -1).join(', ');
        const tail = segments[segments.length - 1];
        onChange(mergeAddressLists(value, head));
        setRawInput(tail);
        return;
      }
    }
    setRawInput(nextRaw);
  }

  function handlePaste(e: ClipboardEvent<HTMLInputElement>) {
    const text = e.clipboardData.getData('text/plain');
    if (!text) return;
    if (/[,;，；\n\r]/.test(text) || parseAddressInput(text).length > 1) {
      e.preventDefault();
      const combined = rawInput ? `${rawInput}, ${text}` : text;
      const merged = mergeAddressLists(value, combined);
      if (merged.length !== value.length) {
        onChange(merged);
        setRawInput('');
      }
    }
  }

  function handleKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.nativeEvent.isComposing || e.keyCode === 229) {
      return;
    }
    if (showDropdown) {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setHighlightIdx((prev) => (prev + 1) % suggestions.length);
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        setHighlightIdx((prev) => (prev <= 0 ? suggestions.length - 1 : prev - 1));
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        setHighlightIdx(-1);
        setFocused(false);
        return;
      }
      if (e.key === 'Enter' && highlightIdx >= 0 && suggestions[highlightIdx]) {
        e.preventDefault();
        addContact(suggestions[highlightIdx]);
        return;
      }
    }

    if (e.key === 'Enter' || e.key === 'Tab') {
      if (rawInput.trim()) {
        e.preventDefault();
        commitRaw(rawInput);
      }
      return;
    }

    if (e.key === 'Backspace' && rawInput === '' && value.length > 0) {
      e.preventDefault();
      onChange(value.slice(0, -1));
    }
  }

  return (
    <div
      className={cn(
        'relative',
        inlineLabel ? 'flex items-center gap-2' : 'flex flex-col gap-1',
        className,
      )}
    >
      {label && (
        <Label
          htmlFor={id}
          className={cn(
            'text-xs font-medium',
            inlineLabel && 'w-14 shrink-0 text-muted',
            labelClassName,
          )}
        >
          {label}
        </Label>
      )}
      <div
        data-slot="address-chip-group"
        onClick={() => inputRef.current?.focus()}
        className={cn(
          'flex min-h-9 min-w-0 flex-1 flex-wrap items-center gap-1.5 rounded-xl border px-2.5 py-1 text-xs transition-colors',
          !inlineLabel && 'w-full',
          variant === 'primary'
            ? 'border-border bg-surface'
            : 'border-field-border bg-field-background',
          focused && 'ring-2 ring-accent',
          disabled && 'pointer-events-none opacity-60',
        )}
      >
        {value.map((token, idx) => {
          const parsed = formatChipLabel(token);
          return (
            <Chip
              key={`${parsed.email}-${idx}`}
              size="sm"
              color={parsed.valid ? 'default' : 'danger'}
              variant="soft"
              title={parsed.valid ? parsed.email : t('addressChip.invalidHint')}
              className="h-6 max-w-full gap-1 pr-1 text-xs"
            >
              <Chip.Label className="max-w-[200px] truncate">{parsed.label}</Chip.Label>
              <button
                type="button"
                aria-label={t('addressChip.removeAria', { address: parsed.email })}
                onClick={(ev) => {
                  ev.stopPropagation();
                  removeAt(idx);
                }}
                className="cursor-pointer rounded-full p-0.5 text-muted hover:text-danger"
              >
                <Xmark className="size-3" />
              </button>
            </Chip>
          );
        })}

        <input
          ref={inputRef}
          id={id}
          name={name}
          type="text"
          role="combobox"
          aria-expanded={showDropdown}
          aria-controls={showDropdown ? listboxId : undefined}
          aria-activedescendant={
            showDropdown && highlightIdx >= 0 && suggestions[highlightIdx]
              ? `${listboxId}-option-${suggestions[highlightIdx].id}`
              : undefined
          }
          aria-autocomplete="list"
          aria-label={ariaLabel || label}
          disabled={disabled}
          value={rawInput}
          placeholder={value.length === 0 ? placeholder : ''}
          onFocus={() => setFocused(true)}
          onBlur={() => {
            commitRaw(rawInput);
            setFocused(false);
          }}
          onChange={(e) => handleInputChange(e.target.value)}
          onPaste={handlePaste}
          onKeyDown={handleKeyDown}
          className="min-w-[120px] flex-1 bg-transparent py-0.5 text-xs text-foreground placeholder:text-muted outline-none"
        />
      </div>

      {showDropdown && (
        <ul
          id={listboxId}
          role="listbox"
          aria-label={t('addressChip.suggestionsAria')}
          className="absolute top-full right-0 left-0 z-50 mt-1 max-h-56 overflow-y-auto rounded-2xl border border-border bg-overlay p-1.5 shadow-overlay"
        >
          {suggestions.map((contact, idx) => {
            const highlighted = idx === highlightIdx;
            return (
              <li
                id={`${listboxId}-option-${contact.id}`}
                key={contact.id}
                role="option"
                aria-selected={highlighted}
                onMouseDown={(e) => {
                  // Prevent input blur before selection completes
                  e.preventDefault();
                  addContact(contact);
                }}
                className={cn(
                  'flex w-full cursor-pointer items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 text-left text-xs transition-colors',
                  highlighted ? 'bg-default text-foreground' : 'text-foreground hover:bg-default/70',
                )}
              >
                <div className="min-w-0 flex-1">
                  <div className="truncate font-medium">
                    {contact.display_name || contact.email}
                  </div>
                  {contact.display_name && (
                    <div className="truncate font-mono text-[11px] text-muted">
                      {contact.email}
                    </div>
                  )}
                </div>
                {contact.interaction_count > 0 && (
                  <span className="shrink-0 font-mono text-[11px] text-muted tabular-nums">
                    {t('addressChip.interactions', { count: contact.interaction_count })}
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
