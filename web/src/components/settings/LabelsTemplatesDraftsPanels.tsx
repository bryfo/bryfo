import { useState } from 'react';
import { isPlainEnterSubmit } from '@/lib/ime';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Clock,
  FileText,
  Magnifier,
  Pencil,
  Persons,
  Plus,
  TrashBin,
  TriangleExclamation,
} from '@gravity-ui/icons';
import {
  AlertDialog,
  Button,
  Chip,
  Input,
  Label as HeroLabel,
  Spinner,
  Surface,
  TextArea,
  TextField,
  toast,
} from '@heroui/react';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { AttachmentMeta, Contact, Draft, Label, Template } from '@/lib/api/types';
import { formatLocaleDateTime } from '@/shared/i18n';

type DraftWithSendStatus = Draft & {
  send_status?: string;
  send_error?: string | null;
  attachments?: AttachmentMeta[];
  in_reply_to?: string;
  references?: string[];
};

// ============================================================
// 1. Labels Management Panel
// ============================================================

interface LabelsSettingsPanelProps {
  labels: Label[];
  onError: (msg: string | null) => void;
  onChanged: () => void;
}

export function LabelsSettingsPanel({ labels, onError, onChanged }: LabelsSettingsPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const [newLabelName, setNewLabelName] = useState('');
  const [newLabelColor, setNewLabelColor] = useState('#6366f1');
  const [confirmDelete, setConfirmDelete] = useState<Label | null>(null);
  const [deleting, setDeleting] = useState(false);

  async function handleConfirmDeleteLabel() {
    if (!confirmDelete) return;
    setDeleting(true);
    onError(null);
    try {
      await api.deleteLabel(confirmDelete.id);
      setConfirmDelete(null);
      onChanged();
      toast.success(t('settings:labels.deleted'));
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:labels.deleteFailed');
      onError(msg);
      showErrorToast(err, msg);
    } finally {
      setDeleting(false);
    }
  }

  async function handleCreateLabel() {
    if (!newLabelName.trim()) return;
    onError(null);
    try {
      await api.createLabel(newLabelName.trim(), newLabelColor);
      setNewLabelName('');
      onChanged();
      toast.success(t('settings:labels.created'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:labels.createFailed'));
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2">
        <div className="flex h-10 items-center rounded-xl bg-default/70 px-2">
          <input
            type="color"
            value={newLabelColor}
            onChange={(e) => setNewLabelColor(e.target.value)}
            className="size-6 cursor-pointer bg-transparent"
          />
        </div>
        <Input
          fullWidth
          variant="secondary"
          value={newLabelName}
          onChange={(e) => setNewLabelName(e.target.value)}
          onKeyDown={(e) => {
            if (isPlainEnterSubmit(e)) {
              e.preventDefault();
              void handleCreateLabel();
            }
          }}
          placeholder={t('settings:labels.inputPlaceholder')}
        />
        <Button size="md" variant="primary" onPress={() => void handleCreateLabel()}>
          {t('settings:labels.addButton')}
        </Button>
      </div>

      <div className="space-y-1.5">
        {labels.map((lb) => (
          <Surface
            key={lb.id}
            variant="secondary"
            className="flex items-center justify-between rounded-xl px-3.5 py-2.5 text-xs"
          >
            <span className="flex items-center gap-2.5 font-medium text-foreground">
              <span className="size-2.5 rounded-full" style={{ backgroundColor: lb.color_hex }} />
              {lb.name}
            </span>
            <Button
              isIconOnly
              size="sm"
              variant="ghost"
              aria-label={t('settings:labels.deleteAria')}
              className="text-muted hover:text-danger"
              onPress={() => setConfirmDelete(lb)}
            >
              <TrashBin className="size-3.5" />
            </Button>
          </Surface>
        ))}
        {labels.length === 0 && <div className="text-xs text-muted">{t('settings:labels.empty')}</div>}
      </div>

      <AlertDialog.Backdrop
        isOpen={!!confirmDelete}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !deleting) setConfirmDelete(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('settings:labels.deleteTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {confirmDelete && t('settings:labels.deleteDesc', { name: confirmDelete.name })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={deleting}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deleting}
                onPress={() => void handleConfirmDeleteLabel()}
              >
                {t('common:delete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}

// ============================================================
// 2. Contacts Management Panel
// ============================================================

interface ContactsSettingsPanelProps {
  onError: (msg: string | null) => void;
}

export function ContactsSettingsPanel({ onError }: ContactsSettingsPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const [search, setSearch] = useState('');
  const [editingId, setEditingId] = useState<string | null>(null);
  const [email, setEmail] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [notes, setNotes] = useState('');
  const [saving, setSaving] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState<Contact | null>(null);
  const [deleting, setDeleting] = useState(false);

  const contactsQuery = useQuery({
    queryKey: ['contacts', search.trim()],
    queryFn: () => api.listContacts(search.trim(), 100),
  });

  function startEdit(c: Contact) {
    setEditingId(c.id);
    setEmail(c.email);
    setDisplayName(c.display_name || '');
    setNotes(c.notes || '');
  }

  function resetForm() {
    setEditingId(null);
    setEmail('');
    setDisplayName('');
    setNotes('');
  }

  async function handleSaveContact() {
    const trimmedEmail = email.trim();
    if (!trimmedEmail) {
      onError(t('settings:contacts.emailRequired'));
      return;
    }
    onError(null);
    setSaving(true);
    try {
      await api.upsertContact({
        email: trimmedEmail,
        display_name: displayName.trim(),
        notes: notes.trim(),
      });
      resetForm();
      await qc.invalidateQueries({ queryKey: ['contacts'] });
      toast.success(t('settings:contacts.saved'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:contacts.saveFailed'));
    } finally {
      setSaving(false);
    }
  }

  async function handleConfirmDelete() {
    if (!confirmDelete) return;
    setDeleting(true);
    onError(null);
    try {
      await api.deleteContact(confirmDelete.id);
      if (editingId === confirmDelete.id) resetForm();
      setConfirmDelete(null);
      await qc.invalidateQueries({ queryKey: ['contacts'] });
      toast.success(t('settings:contacts.deleted'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:contacts.deleteFailed'));
    } finally {
      setDeleting(false);
    }
  }

  const contacts = contactsQuery.data?.contacts ?? [];

  return (
    <div className="space-y-4 text-xs">
      <div className="flex items-start gap-2">
        <Persons className="mt-0.5 size-4 shrink-0 text-accent" />
        <div>
          <div className="font-semibold text-foreground">{t('settings:contacts.title')}</div>
          <p className="mt-0.5 text-muted">{t('settings:contacts.subtitle')}</p>
        </div>
      </div>

      {/* Add / Edit Contact Card */}
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="font-semibold text-foreground">
          {editingId ? t('settings:contacts.editTitle') : t('settings:contacts.addTitle')}
        </div>
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <TextField value={email} onChange={setEmail} isDisabled={!!editingId}>
            <HeroLabel className="text-xs">{t('settings:contacts.emailLabel')}</HeroLabel>
            <Input
              variant="primary"
              placeholder={t('settings:contacts.emailPlaceholder')}
              className="font-mono"
            />
          </TextField>
          <TextField value={displayName} onChange={setDisplayName}>
            <HeroLabel className="text-xs">{t('settings:contacts.displayNameLabel')}</HeroLabel>
            <Input variant="primary" placeholder={t('settings:contacts.displayNamePlaceholder')} />
          </TextField>
        </div>
        <TextField value={notes} onChange={setNotes}>
          <HeroLabel className="text-xs">{t('settings:contacts.notesLabel')}</HeroLabel>
          <TextArea
            rows={2}
            variant="primary"
            placeholder={t('settings:contacts.notesPlaceholder')}
          />
        </TextField>
        <div className="flex justify-end gap-2">
          {editingId && (
            <Button size="sm" variant="tertiary" onPress={resetForm}>
              {t('settings:contacts.cancelEdit')}
            </Button>
          )}
          <Button
            size="sm"
            variant="primary"
            isPending={saving}
            isDisabled={!email.trim()}
            onPress={() => void handleSaveContact()}
          >
            <Plus className="size-3.5" />
            {t('settings:contacts.saveButton')}
          </Button>
        </div>
      </Surface>

      {/* Search */}
      <div className="relative">
        <Magnifier className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted" />
        <Input
          fullWidth
          variant="secondary"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder={t('settings:contacts.searchPlaceholder')}
          className="pl-8 text-xs"
        />
      </div>

      {/* Contact List */}
      {contactsQuery.isLoading ? (
        <div className="flex items-center justify-center gap-2 py-8 text-muted">
          <Spinner size="sm" />
          {t('common:loading')}
        </div>
      ) : contacts.length === 0 ? (
        <Surface variant="secondary" className="rounded-2xl p-6 text-center text-muted">
          {t('settings:contacts.empty')}
        </Surface>
      ) : (
        <div className="space-y-2">
          {contacts.map((c) => (
            <Surface
              key={c.id}
              variant="secondary"
              className="flex items-start justify-between gap-3 rounded-2xl p-3.5"
            >
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium text-foreground">{c.display_name || c.email}</span>
                  {c.display_name && (
                    <span className="font-mono text-[11px] text-muted">{c.email}</span>
                  )}
                  <Chip size="sm" variant="soft">
                    {t('settings:contacts.interactions', {
                      count: c.interaction_count,
                    })}
                  </Chip>
                </div>
                {c.notes && <p className="text-xs text-foreground/85">{c.notes}</p>}
                {c.last_contacted_at && (
                  <div className="text-[11px] text-muted">
                    {t('settings:contacts.lastContacted', {
                      time: formatLocaleDateTime(c.last_contacted_at),
                    })}
                  </div>
                )}
              </div>

              <div className="flex shrink-0 items-center gap-0.5">
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('settings:contacts.editAria')}
                  onPress={() => startEdit(c)}
                >
                  <Pencil className="size-3.5" />
                </Button>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('settings:contacts.deleteAria')}
                  className="text-muted hover:text-danger"
                  onPress={() => setConfirmDelete(c)}
                >
                  <TrashBin className="size-3.5" />
                </Button>
              </div>
            </Surface>
          ))}
        </div>
      )}

      {/* Delete Contact Confirmation AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={!!confirmDelete}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setConfirmDelete(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('settings:contacts.deleteTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {confirmDelete &&
                t('settings:contacts.deleteDesc', { email: confirmDelete.email })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deleting}
                onPress={() => void handleConfirmDelete()}
              >
                {t('common:delete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}

// ============================================================
// 3. Templates Panel
// ============================================================

interface TemplatesSettingsPanelProps {
  onError: (msg: string | null) => void;
}

export function TemplatesSettingsPanel({ onError }: TemplatesSettingsPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const [tplName, setTplName] = useState('');
  const [tplSubject, setTplSubject] = useState('');
  const [tplBody, setTplBody] = useState('');
  const [editingTplId, setEditingTplId] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<Template | null>(null);
  const [deleting, setDeleting] = useState(false);

  async function handleConfirmDeleteTemplate() {
    if (!confirmDelete) return;
    setDeleting(true);
    onError(null);
    try {
      await api.deleteTemplate(confirmDelete.id);
      if (editingTplId === confirmDelete.id) {
        setEditingTplId(null);
        setTplName('');
        setTplSubject('');
        setTplBody('');
      }
      setConfirmDelete(null);
      await qc.invalidateQueries({ queryKey: ['templates'] });
      toast.success(t('settings:templates.deleted'));
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:templates.deleteFailed');
      onError(msg);
      showErrorToast(err, msg);
    } finally {
      setDeleting(false);
    }
  }

  const templatesQuery = useQuery({
    queryKey: ['templates'],
    queryFn: api.listTemplates,
  });

  const HTML_TAG_HINT_RE =
    /<\/?(?:p|div|br|span|strong|b|em|i|u|a|ul|ol|li|table|thead|tbody|tr|td|th|blockquote|h[1-6]|hr|pre|code)\b/i;

  function serializeTemplateBodyHtml(raw: string): string {
    if (HTML_TAG_HINT_RE.test(raw)) {
      return raw;
    }
    const escaped = raw
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
    return `<p>${escaped.replace(/\r?\n/g, '<br/>')}</p>`;
  }

  function deserializeTemplateBodyForEdit(bodyHtml: string): string {
    const m = bodyHtml.trim().match(/^<p>((?:[^<]|<br\s*\/?>)*)<\/p>$/i);
    if (!m) return bodyHtml;
    return m[1]
      .replace(/<br\s*\/?>/gi, '\n')
      .replace(/&#39;/g, "'")
      .replace(/&quot;/g, '"')
      .replace(/&gt;/g, '>')
      .replace(/&lt;/g, '<')
      .replace(/&amp;/g, '&');
  }

  async function handleSaveTemplate() {
    if (!tplName.trim()) return;
    onError(null);
    try {
      const bodyHtml = serializeTemplateBodyHtml(tplBody);
      if (editingTplId) {
        await api.updateTemplate(editingTplId, { name: tplName.trim(), subject: tplSubject, body_html: bodyHtml });
      } else {
        await api.createTemplate({ name: tplName.trim(), subject: tplSubject, body_html: bodyHtml });
      }
      setTplName('');
      setTplSubject('');
      setTplBody('');
      setEditingTplId(null);
      await qc.invalidateQueries({ queryKey: ['templates'] });
      toast.success(t('settings:templates.saved'));
    } catch (err) {
      onError(err instanceof Error ? err.message : t('settings:templates.saveFailed'));
    }
  }

  function startEditTemplate(tpl: Template) {
    setEditingTplId(tpl.id);
    setTplName(tpl.name);
    setTplSubject(tpl.subject);
    setTplBody(deserializeTemplateBodyForEdit(tpl.body_html));
  }

  return (
    <div className="space-y-4">
      <Surface variant="secondary" className="rounded-2xl p-4 space-y-3">
        <div className="text-xs font-semibold text-foreground">
          {editingTplId ? t('settings:templates.editTitle') : t('settings:templates.createTitle')}
        </div>
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <TextField value={tplName} onChange={setTplName}>
            <HeroLabel className="text-xs">{t('settings:templates.nameLabel')}</HeroLabel>
            <Input placeholder={t('settings:templates.namePlaceholder')} variant="primary" />
          </TextField>
          <TextField value={tplSubject} onChange={setTplSubject}>
            <HeroLabel className="text-xs">{t('settings:templates.subjectLabel')}</HeroLabel>
            <Input placeholder={t('settings:templates.subjectPlaceholder')} variant="primary" />
          </TextField>
        </div>
        <TextField value={tplBody} onChange={setTplBody}>
          <HeroLabel className="text-xs">{t('settings:templates.bodyLabel')}</HeroLabel>
          <TextArea rows={4} placeholder={t('settings:templates.bodyPlaceholder')} variant="primary" />
        </TextField>
        <div className="flex justify-end gap-2">
          {editingTplId && (
            <Button
              size="sm"
              variant="tertiary"
              onPress={() => {
                setEditingTplId(null);
                setTplName('');
                setTplSubject('');
                setTplBody('');
              }}
            >
              {t('settings:templates.cancelEdit')}
            </Button>
          )}
          <Button size="sm" variant="primary" onPress={() => void handleSaveTemplate()}>
            {t('settings:templates.saveButton')}
          </Button>
        </div>
      </Surface>

      <div className="space-y-2">
        {(templatesQuery.data?.templates ?? []).map((tpl) => (
          <Surface
            key={tpl.id}
            variant="secondary"
            className="flex items-start justify-between gap-2 rounded-2xl p-3.5 text-xs"
          >
            <div className="min-w-0">
              <div className="font-medium text-foreground">{tpl.name}</div>
              {tpl.subject && (
                <div className="mt-0.5 text-muted">
                  {t('settings:templates.subjectPrefix', { subject: tpl.subject })}
                </div>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-0.5">
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={t('settings:templates.editAria')}
                onPress={() => startEditTemplate(tpl)}
              >
                <Pencil className="size-3.5" />
              </Button>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={t('settings:templates.deleteAria')}
                className="text-muted hover:text-danger"
                onPress={() => setConfirmDelete(tpl)}
              >
                <TrashBin className="size-3.5" />
              </Button>
            </div>
          </Surface>
        ))}
      </div>

      <AlertDialog.Backdrop
        isOpen={!!confirmDelete}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !deleting) setConfirmDelete(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('settings:templates.deleteTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {confirmDelete && t('settings:templates.deleteDesc', { name: confirmDelete.name })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={deleting}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deleting}
                onPress={() => void handleConfirmDeleteTemplate()}
              >
                {t('common:delete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}

// ============================================================
// 4. Drafts & Scheduled Send Panel
// ============================================================

interface DraftsSettingsPanelProps {
  onOpenDraft: (draft: Draft) => void;
  onCloseModal: () => void;
  onChanged: () => void;
}

export function DraftsSettingsPanel({ onOpenDraft, onCloseModal, onChanged }: DraftsSettingsPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const [confirmDelete, setConfirmDelete] = useState<Draft | null>(null);
  const [deleting, setDeleting] = useState(false);

  async function handleConfirmDeleteDraft() {
    if (!confirmDelete) return;
    setDeleting(true);
    try {
      await api.deleteDraft(confirmDelete.id);
      setConfirmDelete(null);
      await qc.invalidateQueries({ queryKey: ['drafts'] });
      onChanged();
      toast.success(t('settings:drafts.deleted'));
    } catch (err) {
      showErrorToast(err, t('settings:drafts.deleteFailed'));
    } finally {
      setDeleting(false);
    }
  }

  const draftsQuery = useQuery({
    queryKey: ['drafts'],
    queryFn: api.listDrafts,
  });

  const scheduledQuery = useQuery({
    queryKey: ['scheduled'],
    queryFn: api.listScheduled,
  });

  return (
    <div className="space-y-5 text-xs">
      <div className="space-y-2">
        <div className="flex items-center gap-1.5 font-semibold text-foreground">
          <Clock className="size-4 text-warning" />
          {t('settings:drafts.scheduledTitle', { count: scheduledQuery.data?.scheduled.length ?? 0 })}
        </div>
        {(scheduledQuery.data?.scheduled ?? []).map((sm) => (
          <Surface
            key={sm.id}
            variant="secondary"
            className="flex items-center justify-between gap-2 rounded-2xl p-3.5"
          >
            <div className="min-w-0">
              <div className="truncate font-medium text-foreground">
                {sm.subject || t('settings:drafts.noSubject')}
              </div>
              <div className="mt-0.5 text-muted">
                {t('settings:drafts.recipientsLabel', {
                  to: sm.to?.map((a) => a.email).join(', ') || '-',
                })}{' '}
                · {sm.scheduled_send_at ? formatLocaleDateTime(sm.scheduled_send_at) : sm.send_status}
              </div>
              {sm.send_error && <div className="mt-0.5 text-danger">{sm.send_error}</div>}
            </div>
            {sm.send_status === 'scheduled' && (
              <Button
                size="sm"
                variant="secondary"
                onPress={() =>
                  void api
                    .cancelScheduled(sm.id)
                    .then(() => {
                      void qc.invalidateQueries({ queryKey: ['scheduled'] });
                      void qc.invalidateQueries({ queryKey: ['drafts'] });
                      toast(t('settings:drafts.cancelledToast'));
                    })
                    .catch((err) => showErrorToast(err, t('settings:drafts.cancelFailed')))
                }
              >
                {t('settings:drafts.cancelSchedule')}
              </Button>
            )}
          </Surface>
        ))}
        {(scheduledQuery.data?.scheduled.length ?? 0) === 0 && (
          <div className="text-muted">{t('settings:drafts.noScheduled')}</div>
        )}
      </div>

      <div className="space-y-2">
        <div className="flex items-center gap-1.5 font-semibold text-foreground">
          <FileText className="size-4" />
          {t('settings:drafts.localDraftsTitle', { count: draftsQuery.data?.drafts.length ?? 0 })}
        </div>
        {((draftsQuery.data?.drafts ?? []) as DraftWithSendStatus[])
          .toSorted((a, b) => {
            const af = a.send_status === 'failed' ? 0 : 1;
            const bf = b.send_status === 'failed' ? 0 : 1;
            return af - bf;
          })
          .map((d) => {
            const isFailed = d.send_status === 'failed';
            return (
              <Surface
                key={d.id}
                variant="secondary"
                className={
                  isFailed
                    ? 'flex flex-wrap items-center justify-between gap-2.5 rounded-2xl border border-danger/40 bg-danger/5 p-3.5'
                    : 'flex flex-wrap items-center justify-between gap-2 rounded-2xl p-3.5'
                }
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="truncate font-medium text-foreground">
                      {d.subject || t('settings:drafts.noSubjectDraft')}
                    </span>
                    {isFailed && (
                      <Chip size="sm" color="danger" variant="soft">
                        {t('settings:drafts.sendFailedBadge')}
                      </Chip>
                    )}
                  </div>
                  <div className="truncate text-muted">
                    {t('settings:drafts.recipientsLabel', {
                      to: d.to?.map((a) => a.email).join(', ') || t('settings:drafts.emptyRecipient'),
                    })}{' '}
                    · {t('settings:drafts.updatedAtLabel', { time: formatLocaleDateTime(d.updated_at) })}
                  </div>
                  {isFailed && (
                    <div className="flex items-start gap-1.5 rounded-lg border border-danger/30 bg-danger/10 px-2.5 py-1.5 text-[11px] text-danger">
                      <TriangleExclamation className="mt-0.5 size-3.5 shrink-0" />
                      <span>
                        {t('settings:drafts.sendErrorReason', {
                          reason: d.send_error || t('settings:drafts.sendFailedFallback'),
                        })}
                      </span>
                    </div>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-1.5">
                  <Button
                    size="sm"
                    variant="primary"
                    onPress={() => {
                      onCloseModal();
                      onOpenDraft(d);
                    }}
                  >
                    {isFailed ? t('settings:drafts.reEditAndSend') : t('settings:drafts.continueEdit')}
                  </Button>
                  <Button
                    isIconOnly
                    size="sm"
                    variant="ghost"
                    aria-label={t('settings:drafts.deleteAria')}
                    className="text-muted hover:text-danger"
                    onPress={() => setConfirmDelete(d)}
                  >
                    <TrashBin className="size-3.5" />
                  </Button>
                </div>
              </Surface>
            );
          })}
        {(draftsQuery.data?.drafts.length ?? 0) === 0 && (
          <div className="text-muted">{t('settings:drafts.noDrafts')}</div>
        )}
      </div>

      <AlertDialog.Backdrop
        isOpen={!!confirmDelete}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !deleting) setConfirmDelete(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('settings:drafts.deleteTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {confirmDelete &&
                t('settings:drafts.deleteDesc', {
                  subject: confirmDelete.subject || t('settings:drafts.noSubjectDraft'),
                })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={deleting}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deleting}
                onPress={() => void handleConfirmDeleteDraft()}
              >
                {t('common:delete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}
