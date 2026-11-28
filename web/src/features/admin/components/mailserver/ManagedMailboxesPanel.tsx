import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronLeft, ChevronRight, Pause, Pencil, Play, Plus, TrashBin } from '@gravity-ui/icons';
import {
  AlertDialog,
  Button,
  Chip,
  Input,
  Label,
  ListBox,
  Modal,
  Select,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import { listAdminUsers } from '@/lib/api/adminExtras';
import { showErrorToast } from '@/lib/api/errorFeedback';
import {
  isValidLocalpart,
  mailserverApi,
  pollMailServerOperation,
  type AdminMailbox,
  type MailboxPatchInput,
  type MailServerDomain,
} from '@/shared/api/mailserver';
import { formatLocaleBytes } from '@/shared/i18n';
import { useStepUp } from '../../StepUpContext';

const MAILBOXES_PAGE_SIZE = 50;

interface ManagedMailboxesPanelProps {
  domains: MailServerDomain[];
  enabled: boolean;
  externalClientAllowed: boolean;
  onChanged: () => void;
}

function statusChipColor(status: AdminMailbox['status']): 'success' | 'warning' | 'danger' | 'accent' | 'default' {
  switch (status) {
    case 'active':
      return 'success';
    case 'suspended':
      return 'warning';
    case 'provisioning':
      return 'accent';
    case 'deleting':
    case 'failed':
      return 'danger';
    default:
      return 'default';
  }
}

export function ManagedMailboxesPanel({
  domains,
  enabled,
  externalClientAllowed,
  onChanged,
}: ManagedMailboxesPanelProps) {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const { runWithStepUp } = useStepUp();

  const [searchQ, setSearchQ] = useState('');
  const [filterDomainId, setFilterDomainId] = useState('all');
  const [filterStatus, setFilterStatus] = useState('all');
  const [offset, setOffset] = useState(0);

  const [assignOpen, setAssignOpen] = useState(false);
  const [userSearchInput, setUserSearchInput] = useState('');
  const [debouncedUserQ, setDebouncedUserQ] = useState('');
  const [assignUserId, setAssignUserId] = useState('');
  const [assignDomainId, setAssignDomainId] = useState('');
  const [assignLocalpart, setAssignLocalpart] = useState('');
  const [assignQuotaMB, setAssignQuotaMB] = useState('');
  const [assignExtClient, setAssignExtClient] = useState(false);

  const [quotaTarget, setQuotaTarget] = useState<AdminMailbox | null>(null);
  const [editQuotaMB, setEditQuotaMB] = useState('1024');
  const [deleteTarget, setDeleteTarget] = useState<AdminMailbox | null>(null);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedUserQ(userSearchInput.trim());
    }, 250);
    return () => window.clearTimeout(timer);
  }, [userSearchInput]);

  const mailboxesQuery = useQuery({
    queryKey: ['admin', 'mailserver', 'mailboxes', filterDomainId, filterStatus, searchQ, offset],
    queryFn: () =>
      mailserverApi.adminListMailboxes({
        limit: MAILBOXES_PAGE_SIZE,
        offset,
        domain_id: filterDomainId === 'all' ? undefined : filterDomainId,
        status: filterStatus === 'all' ? undefined : filterStatus,
        q: searchQ.trim() || undefined,
      }),
  });

  const usersQuery = useQuery({
    queryKey: ['admin', 'users', 'mailserver-picker', debouncedUserQ],
    queryFn: () => listAdminUsers({ q: debouncedUserQ || undefined, limit: 50, offset: 0 }),
    enabled: assignOpen,
  });

  function refreshAll() {
    void qc.invalidateQueries({ queryKey: ['admin', 'mailserver'] });
    onChanged();
  }

  const assignMut = useMutation({
    mutationFn: async () => {
      const domId = assignDomainId || domains[0]?.id || '';
      const quotaMB = Number(assignQuotaMB);
      const accepted = await runWithStepUp(() =>
        mailserverApi.adminAssignMailbox(
          {
            user_id: assignUserId.trim(),
            domain_id: domId,
            localpart: assignLocalpart.trim().toLowerCase(),
            quota_bytes: Number.isFinite(quotaMB) && quotaMB > 0 ? quotaMB * 1024 * 1024 : undefined,
            external_client_enabled: externalClientAllowed ? assignExtClient : false,
          },
          `mbox-assign-${crypto.randomUUID()}`,
        ),
      );
      if (!accepted) return null;
      return pollMailServerOperation(accepted.status_url);
    },
    onSuccess: (op) => {
      if (!op) return;
      if (op.status === 'succeeded') {
        toast.success(t('admin:mailserver.mailboxes.assignedToast'));
        setAssignOpen(false);
        setAssignLocalpart('');
      } else if (op.status === 'failed') {
        toast.danger(
          op.error_code
            ? t(`common:errors.${op.error_code}`, { defaultValue: op.error_code })
            : t('admin:mailserver.mailboxes.assignFailed'),
        );
      } else {
        toast.info(t('admin:mailserver.operations.queuedPending'));
        setAssignOpen(false);
      }
      refreshAll();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const patchMut = useMutation({
    mutationFn: async ({ id, patch }: { id: string; patch: MailboxPatchInput }) => {
      const accepted = await runWithStepUp(() => mailserverApi.adminPatchMailbox(id, patch));
      if (!accepted) return null;
      return pollMailServerOperation(accepted.status_url);
    },
    onSuccess: (op) => {
      if (!op) return;
      setQuotaTarget(null);
      if (op.status === 'succeeded') {
        toast.success(t('admin:mailserver.mailboxes.updatedToast'));
      } else if (op.status === 'retrying' || op.status === 'pending' || op.status === 'running') {
        toast.info(t('admin:mailserver.operations.queuedPending'));
      } else if (op.status === 'failed') {
        toast.danger(
          op.error_code
            ? t(`common:errors.${op.error_code}`, { defaultValue: op.error_code })
            : t('common:errors.INTERNAL_ERROR'),
        );
      }
      refreshAll();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const deleteMut = useMutation({
    mutationFn: async (id: string) => {
      const accepted = await runWithStepUp(() => mailserverApi.adminDeleteMailbox(id));
      if (!accepted) return null;
      return pollMailServerOperation(accepted.status_url);
    },
    onSuccess: (op) => {
      if (!op) return;
      setDeleteTarget(null);
      if (op.status === 'succeeded') {
        toast.success(t('admin:mailserver.mailboxes.deletedToast'));
      } else {
        toast.info(t('admin:mailserver.operations.queuedPending'));
      }
      refreshAll();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const items = mailboxesQuery.data?.items ?? [];
  const activeDomainForAssign = domains.find((d) => d.id === assignDomainId) ?? domains[0];
  const localpartValid = isValidLocalpart(assignLocalpart.trim().toLowerCase());

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-base font-semibold text-foreground">{t('admin:mailserver.mailboxes.title')}</h2>
          <p className="text-xs text-muted">{t('admin:mailserver.mailboxes.subtitle')}</p>
        </div>
        <Button
          size="sm"
          variant="primary"
          isDisabled={!enabled || domains.length === 0}
          onPress={() => {
            if (!assignDomainId && domains[0]) setAssignDomainId(domains[0].id);
            setAssignOpen(true);
          }}
        >
          <Plus className="size-3.5" />
          {t('admin:mailserver.mailboxes.assignButton')}
        </Button>
      </div>

      {/* Filters */}
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
        <Input
          variant="secondary"
          value={searchQ}
          onChange={(e) => {
            setSearchQ(e.target.value);
            setOffset(0);
          }}
          placeholder={t('admin:mailserver.mailboxes.searchPlaceholder')}
          className="text-xs"
        />
        <Select
          variant="secondary"
          aria-label={t('admin:mailserver.mailboxes.filterDomain')}
          value={filterDomainId}
          onChange={(k) => {
            setFilterDomainId(String(k || 'all'));
            setOffset(0);
          }}
        >
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id="all" textValue={t('admin:mailserver.mailboxes.allDomains')}>
                <Label>{t('admin:mailserver.mailboxes.allDomains')}</Label>
              </ListBox.Item>
              {domains.map((d) => (
                <ListBox.Item key={d.id} id={d.id} textValue={d.domain}>
                  <Label>{d.domain}</Label>
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
        <Select
          variant="secondary"
          aria-label={t('common:status')}
          value={filterStatus}
          onChange={(k) => {
            setFilterStatus(String(k || 'all'));
            setOffset(0);
          }}
        >
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id="all" textValue={t('admin:users.statusAll')}>
                <Label>{t('admin:users.statusAll')}</Label>
              </ListBox.Item>
              {(['active', 'suspended', 'provisioning', 'deleting', 'failed'] as const).map((st) => (
                <ListBox.Item
                  key={st}
                  id={st}
                  textValue={t(`admin:mailserver.mailboxStatus.${st}`)}
                >
                  <Label>{t(`admin:mailserver.mailboxStatus.${st}`)}</Label>
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
      </div>

      {mailboxesQuery.isLoading ? (
        <div className="flex justify-center py-10">
          <Spinner />
        </div>
      ) : items.length === 0 ? (
        <Surface variant="secondary" className="rounded-2xl border border-border p-8 text-center text-xs text-muted">
          {t('admin:mailserver.mailboxes.empty')}
        </Surface>
      ) : (
        <div className="space-y-2.5">
          {items.map((mb) => (
            <Surface
              key={mb.id}
              variant="secondary"
              className="flex flex-col justify-between gap-3 rounded-2xl border border-border p-3.5 sm:flex-row sm:items-center"
            >
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="break-all font-mono text-sm font-semibold text-foreground">
                    {mb.email}
                  </span>
                  <Chip size="sm" variant="soft" color={statusChipColor(mb.status)}>
                    {t(`admin:mailserver.mailboxStatus.${mb.status}`, { defaultValue: mb.status })}
                  </Chip>
                  <Chip size="sm" variant="soft">
                    {mb.created_by === 'self_claim'
                      ? t('admin:mailserver.mailboxes.sourceSelfClaim')
                      : t('admin:mailserver.mailboxes.sourceAdmin')}
                  </Chip>
                  {mb.send_disabled_reasons.length > 0 && (
                    <Chip size="sm" variant="soft" color="warning">
                      {t('admin:mailserver.mailboxes.sendRestricted', {
                        reasons: mb.send_disabled_reasons
                          .map((r) =>
                            t(`admin:mailserver.sendDisabledReasons.${r}`, { defaultValue: r }),
                          )
                          .join(', '),
                      })}
                    </Chip>
                  )}
                </div>
                <div className="flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-muted">
                  <span>
                    {t('admin:mailserver.mailboxes.ownerLabel')}:{' '}
                    <span className="font-mono">{mb.user_email || mb.user_id.slice(0, 8)}</span>
                  </span>
                  <span>
                    {t('admin:mailserver.mailboxes.quotaLabel')}: {formatLocaleBytes(mb.quota_bytes)}
                  </span>
                  {externalClientAllowed && (
                    <span>
                      {t('admin:mailserver.mailboxes.extClientStatus')}:{' '}
                      {mb.external_client_enabled ? t('common:enabled') : t('common:disabled')}
                    </span>
                  )}
                </div>
              </div>

              <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                {(mb.status === 'active' || mb.status === 'suspended') && (
                  <Button
                    size="sm"
                    variant="tertiary"
                    isDisabled={patchMut.isPending}
                    onPress={() => {
                      setQuotaTarget(mb);
                      setEditQuotaMB(String(Math.max(16, Math.round(mb.quota_bytes / (1024 * 1024)))));
                    }}
                  >
                    <Pencil className="size-3.5" />
                    {t('admin:mailserver.mailboxes.editQuotaButton')}
                  </Button>
                )}

                {externalClientAllowed && (mb.status === 'active' || mb.status === 'suspended') && (
                  <Button
                    size="sm"
                    variant="tertiary"
                    isDisabled={patchMut.isPending}
                    onPress={() =>
                      patchMut.mutate({
                        id: mb.id,
                        patch: { external_client_enabled: !mb.external_client_enabled },
                      })
                    }
                  >
                    {mb.external_client_enabled
                      ? t('admin:mailserver.mailboxes.disableExtClient')
                      : t('admin:mailserver.mailboxes.enableExtClient')}
                  </Button>
                )}

                {(mb.status === 'active' || mb.status === 'suspended') && (
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={patchMut.isPending}
                    onPress={() =>
                      patchMut.mutate({
                        id: mb.id,
                        patch: { suspended: mb.status !== 'suspended' },
                      })
                    }
                  >
                    {mb.status === 'suspended' ? (
                      <Play className="size-3.5" />
                    ) : (
                      <Pause className="size-3.5" />
                    )}
                    {mb.status === 'suspended'
                      ? t('admin:mailserver.mailboxes.restoreButton')
                      : t('admin:mailserver.mailboxes.suspendButton')}
                  </Button>
                )}

                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  className="text-muted hover:text-danger"
                  aria-label={t('common:delete')}
                  onPress={() => setDeleteTarget(mb)}
                >
                  <TrashBin className="size-3.5" />
                </Button>
              </div>
            </Surface>
          ))}

          {(offset > 0 || mailboxesQuery.data?.next_offset != null) && (
            <div className="flex items-center justify-end gap-2 pt-2">
              <Button
                size="sm"
                variant="secondary"
                isDisabled={offset <= 0}
                onPress={() => setOffset((prev) => Math.max(0, prev - MAILBOXES_PAGE_SIZE))}
              >
                <ChevronLeft className="size-3.5" />
                {t('admin:users.prevPage')}
              </Button>
              <Button
                size="sm"
                variant="secondary"
                isDisabled={mailboxesQuery.data?.next_offset == null}
                onPress={() => {
                  const next = mailboxesQuery.data?.next_offset;
                  if (next != null) setOffset(next);
                }}
              >
                {t('admin:users.nextPage')}
                <ChevronRight className="size-3.5" />
              </Button>
            </div>
          )}
        </div>
      )}

      {/* Assign Mailbox Modal */}
      <Modal.Backdrop isOpen={assignOpen} variant="opaque" onOpenChange={setAssignOpen}>
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>{t('admin:mailserver.mailboxes.assignModalTitle')}</Modal.Heading>
              <p className="text-xs text-muted">{t('admin:mailserver.mailboxes.assignModalDesc')}</p>
            </Modal.Header>
            <Modal.Body className="space-y-3">
              <TextField value={userSearchInput} onChange={setUserSearchInput}>
                <Label className="text-xs">{t('admin:mailserver.mailboxes.userSearchLabel')}</Label>
                <Input
                  variant="secondary"
                  placeholder={t('admin:users.searchPlaceholder')}
                  className="text-xs"
                />
              </TextField>

              <Select
                variant="secondary"
                value={assignUserId}
                onChange={(k) => setAssignUserId(String(k || ''))}
              >
                <Label className="text-xs">{t('admin:mailserver.mailboxes.selectUserLabel')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {(usersQuery.data?.users ?? []).map((u) => (
                      <ListBox.Item key={u.id} id={u.id} textValue={`${u.email} (${u.display_name})`}>
                        <Label>
                          {u.email}
                          {u.display_name ? ` (${u.display_name})` : ''}
                        </Label>
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <TextField isRequired value={assignLocalpart} onChange={setAssignLocalpart}>
                  <Label className="text-xs">{t('admin:mailserver.mailboxes.localpartLabel')}</Label>
                  <Input variant="secondary" placeholder="alice" className="font-mono text-xs" />
                </TextField>

                <Select
                  variant="secondary"
                  value={assignDomainId || activeDomainForAssign?.id || ''}
                  onChange={(k) => setAssignDomainId(String(k || ''))}
                >
                  <Label className="text-xs">{t('admin:mailserver.domains.domainLabel')}</Label>
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {domains.map((d) => (
                        <ListBox.Item key={d.id} id={d.id} textValue={d.domain}>
                          <Label>@{d.domain}</Label>
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>
              </div>

              {assignLocalpart.trim() !== '' && !localpartValid && (
                <p className="text-[11px] text-danger">{t('common:errors.INVALID_LOCALPART')}</p>
              )}

              <TextField value={assignQuotaMB} onChange={setAssignQuotaMB}>
                <Label className="text-xs">{t('admin:mailserver.mailboxes.quotaOverrideMB')}</Label>
                <Input variant="secondary" type="number" placeholder="1024" className="font-mono text-xs" />
              </TextField>

              {externalClientAllowed && (
                <Switch size="sm" isSelected={assignExtClient} onChange={setAssignExtClient}>
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                    <Label className="text-xs">{t('admin:mailserver.mailboxes.allowExternalToggle')}</Label>
                  </Switch.Content>
                </Switch>
              )}
            </Modal.Body>
            <Modal.Footer>
              <Button size="sm" variant="tertiary" onPress={() => setAssignOpen(false)}>
                {t('common:cancel')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                isPending={assignMut.isPending}
                isDisabled={!assignUserId || !localpartValid || !activeDomainForAssign}
                onPress={() => assignMut.mutate()}
              >
                {assignMut.isPending ? <Spinner size="sm" color="current" /> : <Plus className="size-3.5" />}
                {t('admin:mailserver.mailboxes.assignSubmit')}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Edit Mailbox Quota Modal */}
      <Modal.Backdrop
        isOpen={!!quotaTarget}
        variant="opaque"
        onOpenChange={(o) => !o && setQuotaTarget(null)}
      >
        <Modal.Container size="sm">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>
                {t('admin:mailserver.mailboxes.editQuotaTitle', {
                  email: quotaTarget?.email ?? '',
                })}
              </Modal.Heading>
            </Modal.Header>
            <Modal.Body className="space-y-3">
              <TextField value={editQuotaMB} onChange={setEditQuotaMB}>
                <Label className="text-xs">
                  {t('admin:mailserver.mailboxes.editQuotaMBLabel')}
                </Label>
                <Input variant="secondary" type="number" className="font-mono text-xs" />
              </TextField>
            </Modal.Body>
            <Modal.Footer>
              <Button size="sm" variant="tertiary" onPress={() => setQuotaTarget(null)}>
                {t('common:cancel')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                isPending={patchMut.isPending}
                onPress={() => {
                  if (!quotaTarget) return;
                  const mib = Math.max(16, Number.parseInt(editQuotaMB, 10) || 1024);
                  patchMut.mutate({
                    id: quotaTarget.id,
                    patch: { quota_bytes: mib * 1024 * 1024 },
                  });
                }}
              >
                {t('common:save')}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Delete Mailbox AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={!!deleteTarget}
        variant="opaque"
        onOpenChange={(o) => !o && setDeleteTarget(null)}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('admin:mailserver.mailboxes.deleteTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {t('admin:mailserver.mailboxes.deleteDesc', { email: deleteTarget?.email ?? '' })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deleteMut.isPending}
                onPress={() => deleteTarget && deleteMut.mutate(deleteTarget.id)}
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
