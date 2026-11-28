import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Calendar, Check, Clock, MapPin, Person, Xmark } from '@gravity-ui/icons';
import { Button, Chip, Spinner, Surface, toast } from '@heroui/react';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { CalendarEventMeta } from '@/lib/api/types';
import { cn } from '@/lib/utils';

type RsvpChoice = 'ACCEPTED' | 'TENTATIVE' | 'DECLINED';

interface CalendarInviteCardProps {
  messageId: string;
  event: CalendarEventMeta;
  currentUserEmail?: string;
  onRsvpUpdated?: (status: RsvpChoice) => void;
}

function formatEventTimeRange(event: CalendarEventMeta, locale: string, allDayLabel: string): string {
  if (!event.start_at) return '';
  const start = new Date(event.start_at);
  if (Number.isNaN(start.getTime())) return event.start_at;

  const lang = locale.startsWith('zh') ? 'zh-CN' : 'en-US';
  if (event.all_day) {
    const startDate = new Intl.DateTimeFormat(lang, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
    }).format(start);
    return `${startDate} · ${allDayLabel}`;
  }

  const startStr = new Intl.DateTimeFormat(lang, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    weekday: 'short',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).format(start);

  if (!event.end_at) return startStr;
  const end = new Date(event.end_at);
  if (Number.isNaN(end.getTime())) return startStr;

  const sameDay =
    start.getFullYear() === end.getFullYear() &&
    start.getMonth() === end.getMonth() &&
    start.getDate() === end.getDate();

  const endStr = sameDay
    ? new Intl.DateTimeFormat(lang, {
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      }).format(end)
    : new Intl.DateTimeFormat(lang, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      }).format(end);

  return `${startStr} – ${endStr}`;
}

function normalizeAttendeeStatus(raw?: string): 'ACCEPTED' | 'TENTATIVE' | 'DECLINED' | 'NEEDS-ACTION' {
  const upper = (raw || '').trim().toUpperCase();
  if (upper === 'ACCEPTED' || upper === 'TENTATIVE' || upper === 'DECLINED') {
    return upper;
  }
  return 'NEEDS-ACTION';
}

export function CalendarInviteCard({
  messageId,
  event,
  currentUserEmail,
  onRsvpUpdated,
}: CalendarInviteCardProps) {
  const { t, i18n } = useTranslation('mail');
  const initialRsvp = (() => {
    if (!currentUserEmail || !event.attendees) return null;
    const match = event.attendees.find(
      (a) => a.email.trim().toLowerCase() === currentUserEmail.trim().toLowerCase(),
    );
    const st = match?.status?.trim().toUpperCase();
    if (st === 'ACCEPTED' || st === 'TENTATIVE' || st === 'DECLINED') return st;
    return null;
  })();

  const [selectedRsvp, setSelectedRsvp] = useState<RsvpChoice | null>(initialRsvp);
  const [submitting, setSubmitting] = useState<RsvpChoice | null>(null);

  const isCancelled =
    event.method?.toUpperCase() === 'CANCEL' || event.status?.toUpperCase() === 'CANCELLED';

  const timeRange = formatEventTimeRange(event, i18n.language, t('calendar.allDay'));
  const attendees = event.attendees ?? [];

  async function handleRsvp(choice: RsvpChoice) {
    if (submitting || isCancelled) return;
    setSubmitting(choice);
    try {
      await api.rsvpMessage(messageId, choice);
      setSelectedRsvp(choice);
      onRsvpUpdated?.(choice);
      toast.success(
        t('calendar.rsvpUpdated', {
          status: t(`calendar.status.${choice}`),
        }),
      );
    } catch (err) {
      showErrorToast(err, t('calendar.rsvpFailed'));
    } finally {
      setSubmitting(null);
    }
  }

  return (
    <Surface
      variant="secondary"
      className="rounded-2xl border border-accent/25 bg-accent/5 p-3.5 space-y-3"
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 items-start gap-2.5">
          <div className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-accent/15 text-accent">
            <Calendar className="size-4" />
          </div>
          <div className="min-w-0 space-y-0.5">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[11px] font-medium text-accent">{t('calendar.inviteTitle')}</span>
              {isCancelled && (
                <Chip size="sm" color="danger" variant="soft" className="h-5 text-[10px]">
                  {t('calendar.cancelled')}
                </Chip>
              )}
            </div>
            <h3 className="text-sm font-semibold text-foreground break-words">
              {event.summary || t('calendar.inviteTitle')}
            </h3>
          </div>
        </div>

        {!isCancelled && (
          <div className="no-print flex flex-wrap items-center gap-1.5">
            <Button
              size="sm"
              variant={selectedRsvp === 'ACCEPTED' ? 'primary' : 'secondary'}
              isPending={submitting === 'ACCEPTED'}
              isDisabled={submitting !== null}
              className="h-7 px-2.5 text-xs"
              onPress={() => void handleRsvp('ACCEPTED')}
            >
              {submitting === 'ACCEPTED' ? (
                <Spinner size="sm" color="current" />
              ) : (
                <Check className="size-3.5" />
              )}
              {t('calendar.rsvpAccepted')}
            </Button>
            <Button
              size="sm"
              variant={selectedRsvp === 'TENTATIVE' ? 'primary' : 'secondary'}
              isPending={submitting === 'TENTATIVE'}
              isDisabled={submitting !== null}
              className="h-7 px-2.5 text-xs"
              onPress={() => void handleRsvp('TENTATIVE')}
            >
              {submitting === 'TENTATIVE' ? (
                <Spinner size="sm" color="current" />
              ) : (
                <Clock className="size-3.5" />
              )}
              {t('calendar.rsvpTentative')}
            </Button>
            <Button
              size="sm"
              variant={selectedRsvp === 'DECLINED' ? 'danger' : 'secondary'}
              isPending={submitting === 'DECLINED'}
              isDisabled={submitting !== null}
              className="h-7 px-2.5 text-xs"
              onPress={() => void handleRsvp('DECLINED')}
            >
              {submitting === 'DECLINED' ? (
                <Spinner size="sm" color="current" />
              ) : (
                <Xmark className="size-3.5" />
              )}
              {t('calendar.rsvpDeclined')}
            </Button>
          </div>
        )}
      </div>

      <div className="grid grid-cols-1 gap-1.5 text-xs text-muted sm:grid-cols-2">
        {timeRange && (
          <div className="flex items-center gap-1.5 text-foreground">
            <Clock className="size-3.5 shrink-0 text-muted" />
            <span>{timeRange}</span>
          </div>
        )}
        {event.location && (
          <div className="flex items-center gap-1.5 min-w-0">
            <MapPin className="size-3.5 shrink-0 text-muted" />
            <span className="truncate text-foreground">{event.location}</span>
          </div>
        )}
        {(event.organizer_cn || event.organizer) && (
          <div className="flex items-center gap-1.5 min-w-0 sm:col-span-2">
            <Person className="size-3.5 shrink-0 text-muted" />
            <span className="shrink-0">{t('calendar.organizer')}:</span>
            <span className="truncate font-medium text-foreground">
              {event.organizer_cn
                ? event.organizer
                  ? `${event.organizer_cn} <${event.organizer}>`
                  : event.organizer_cn
                : event.organizer}
            </span>
          </div>
        )}
      </div>

      {attendees.length > 0 && (
        <div className="space-y-1.5 border-t border-border/60 pt-2">
          <div className="text-[11px] font-medium text-muted">
            {t('calendar.attendees', { count: attendees.length })}
          </div>
          <div className="flex flex-wrap gap-1.5">
            {attendees.map((att) => {
              const statusKey =
                currentUserEmail &&
                att.email.trim().toLowerCase() === currentUserEmail.trim().toLowerCase() &&
                selectedRsvp
                  ? selectedRsvp
                  : normalizeAttendeeStatus(att.status);
              const color =
                statusKey === 'ACCEPTED'
                  ? 'success'
                  : statusKey === 'TENTATIVE'
                    ? 'warning'
                    : statusKey === 'DECLINED'
                      ? 'danger'
                      : 'default';
              return (
                <Chip
                  key={att.email}
                  size="sm"
                  color={color}
                  variant="soft"
                  className={cn('h-6 max-w-full gap-1.5 text-[11px]')}
                >
                  <span className="max-w-[180px] truncate">{att.name || att.email}</span>
                  <span className="opacity-75">· {t(`calendar.status.${statusKey}`)}</span>
                </Chip>
              );
            })}
          </div>
        </div>
      )}

      {event.description && (
        <p className="border-t border-border/60 pt-2 text-xs leading-relaxed whitespace-pre-wrap text-muted">
          {event.description}
        </p>
      )}
    </Surface>
  );
}
