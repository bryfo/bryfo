import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  ArrowsRotateRight,
  ChevronLeft,
  ChevronRight,
  CircleCheck,
  Globe,
  Plus,
  Sliders,
  TrashBin,
} from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Chip,
  Drawer,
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
import { CopyButton } from '@/components/ui/MotionPrimitives';
import { showErrorToast } from '@/lib/api/errorFeedback';
import {
  mailserverApi,
  pollMailServerOperation,
  type AllocationMode,
  type DKIMAlgorithm,
  type DNSRecord,
  type MailServerDomain,
  type PlanID,
} from '@/shared/api/mailserver';
import { formatLocaleBytes, formatLocaleDateTime } from '@/shared/i18n';
import { useStepUp } from '../../StepUpContext';

interface MailServerDomainsPanelProps {
  domains: MailServerDomain[];
  enabled: boolean;
  billingEnabled: boolean;
  isLoading: boolean;
  offset?: number;
  nextOffset?: number | null;
  pageSize?: number;
  onPageChange?: (nextOffset: number) => void;
  onChanged: () => void;
}

function domainStatusColor(
  status?: MailServerDomain['status'],
): 'success' | 'warning' | 'danger' | 'accent' | 'default' {
  switch (status) {
    case 'active':
      return 'success';
    case 'provisioning':
      return 'accent';
    case 'deleting':
    case 'failed':
      return 'danger';
    default:
      return 'default';
  }
}

function dnsStatusColor(status: DNSRecord['status']): 'success' | 'warning' | 'danger' | 'default' {
  switch (status) {
    case 'pass':
      return 'success';
    case 'missing':
      return 'warning';
    case 'mismatch':
    case 'error':
      return 'danger';
    default:
      return 'default';
  }
}

export function MailServerDomainsPanel({
  domains,
  enabled,
  billingEnabled,
  isLoading,
  offset = 0,
  nextOffset = null,
  pageSize = 50,
  onPageChange,
  onChanged,
}: MailServerDomainsPanelProps) {
  const { t } = useTranslation(['admin', 'common']);
  const { runWithStepUp } = useStepUp();

  const [addOpen, setAddOpen] = useState(false);
  const [newDomain, setNewDomain] = useState('');
  const [newDkimAlg, setNewDkimAlg] = useState<DKIMAlgorithm>('ed25519');
  const [newMinPlan, setNewMinPlan] = useState<PlanID>('pro');
  const [newMaxPerUser, setNewMaxPerUser] = useState('1');
  const [newQuotaMB, setNewQuotaMB] = useState('1024');

  const [dnsDrawerDom, setDnsDrawerDom] = useState<MailServerDomain | null>(null);
  const [editDom, setEditDom] = useState<MailServerDomain | null>(null);
  const [editAlloc, setEditAlloc] = useState<AllocationMode>('admin_only');
  const [editMinPlan, setEditMinPlan] = useState<PlanID>('pro');
  const [editMaxPerUser, setEditMaxPerUser] = useState('1');
  const [editQuotaMB, setEditQuotaMB] = useState('1024');
  const [editReservedText, setEditReservedText] = useState('');
  const [editActive, setEditActive] = useState(true);

  const [deleteDom, setDeleteDom] = useState<MailServerDomain | null>(null);

  const createMut = useMutation({
    mutationFn: async () => {
      const accepted = await runWithStepUp(() =>
        mailserverApi.adminCreateDomain(
          {
            domain: newDomain.trim(),
            dkim_algorithm: newDkimAlg,
            min_plan_id: newMinPlan,
            max_mailboxes_per_user: Math.max(1, Math.min(50, Number(newMaxPerUser) || 1)),
            default_quota_bytes: Math.max(16, Number(newQuotaMB) || 1024) * 1024 * 1024,
          },
          `dom-create-${crypto.randomUUID()}`,
        ),
      );
      if (!accepted) return null;
      return pollMailServerOperation(accepted.status_url);
    },
    onSuccess: (op) => {
      if (!op) return;
      if (op.status === 'succeeded') {
        toast.success(t('admin:mailserver.domains.createdToast'));
        setAddOpen(false);
        setNewDomain('');
      } else if (op.status === 'failed') {
        toast.danger(
          op.error_code
            ? t(`common:errors.${op.error_code}`, { defaultValue: op.error_code })
            : t('admin:mailserver.domains.createFailed'),
        );
      } else {
        toast.info(t('admin:mailserver.operations.queuedPending'));
        setAddOpen(false);
      }
      onChanged();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const patchMut = useMutation({
    mutationFn: () => {
      if (!editDom) return Promise.resolve(undefined);
      const customReserved = editReservedText
        .split(/[\s,]+/)
        .map((s) => s.trim().toLowerCase())
        .filter(Boolean);
      return runWithStepUp(() =>
        mailserverApi.adminPatchDomain(editDom.id, {
          allocation_mode: editAlloc,
          min_plan_id: editMinPlan,
          max_mailboxes_per_user: Math.max(1, Math.min(50, Number(editMaxPerUser) || 1)),
          default_quota_bytes: Math.max(16, Number(editQuotaMB) || 1024) * 1024 * 1024,
          custom_reserved_localparts: customReserved,
          is_active: editActive,
        }),
      );
    },
    onSuccess: (res) => {
      if (!res) return;
      toast.success(t('admin:mailserver.domains.updatedToast'));
      setEditDom(null);
      onChanged();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const verifyMut = useMutation({
    mutationFn: (domainId: string) =>
      runWithStepUp(() => mailserverApi.adminVerifyDomainDNS(domainId)),
    onSuccess: (updated) => {
      if (!updated) return;
      setDnsDrawerDom(updated);
      if (updated.dns_verified) {
        toast.success(t('admin:mailserver.dns.allPassedToast'));
      } else {
        toast.warning(t('admin:mailserver.dns.incompleteToast'));
      }
      onChanged();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const deleteMut = useMutation({
    mutationFn: async (domainId: string) => {
      const accepted = await runWithStepUp(() => mailserverApi.adminDeleteDomain(domainId));
      if (!accepted) return null;
      return pollMailServerOperation(accepted.status_url);
    },
    onSuccess: (op) => {
      if (!op) return;
      setDeleteDom(null);
      if (op.status === 'succeeded') {
        toast.success(t('admin:mailserver.domains.deletedToast'));
      } else if (op.status === 'failed') {
        toast.danger(
          op.error_code
            ? t(`common:errors.${op.error_code}`, { defaultValue: op.error_code })
            : t('admin:mailserver.domains.deleteFailed'),
        );
      } else {
        toast.info(t('admin:mailserver.operations.queuedPending'));
      }
      onChanged();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  function openEdit(d: MailServerDomain) {
    setEditDom(d);
    setEditAlloc(d.allocation_mode);
    setEditMinPlan(d.min_plan_id);
    setEditMaxPerUser(String(d.max_mailboxes_per_user));
    setEditQuotaMB(String(Math.max(16, Math.round(d.default_quota_bytes / (1024 * 1024)))));
    setEditReservedText((d.custom_reserved_localparts ?? []).join(', '));
    setEditActive(d.is_active);
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-base font-semibold text-foreground">{t('admin:mailserver.domains.title')}</h2>
          <p className="text-xs text-muted">{t('admin:mailserver.domains.subtitle')}</p>
        </div>
        <Button
          size="sm"
          variant="primary"
          isDisabled={!enabled}
          onPress={() => setAddOpen(true)}
        >
          <Plus className="size-3.5" />
          {t('admin:mailserver.domains.addButton')}
        </Button>
      </div>

      {!enabled && (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description className="text-xs">
              {t('admin:mailserver.domains.enableFirstHint')}
            </Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {isLoading ? (
        <div className="flex justify-center py-10">
          <Spinner />
        </div>
      ) : domains.length === 0 ? (
        <Surface variant="secondary" className="rounded-2xl border border-border p-8 text-center text-xs text-muted">
          {t('admin:mailserver.domains.empty')}
        </Surface>
      ) : (
        <div className="space-y-3">
          {domains.map((dom) => (
            <Surface
              key={dom.id}
              variant="secondary"
              className="flex flex-col justify-between gap-3 rounded-2xl border border-border p-4 sm:flex-row sm:items-center"
            >
              <div className="min-w-0 space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <Globe className="size-4 shrink-0 text-accent" />
                  <span className="break-all font-mono text-sm font-semibold text-foreground">
                    {dom.domain}
                  </span>
                  {dom.status && (
                    <Chip size="sm" variant="soft" color={domainStatusColor(dom.status)}>
                      {t(`admin:mailserver.domainStatus.${dom.status}`, {
                        defaultValue: dom.status,
                      })}
                    </Chip>
                  )}
                  <Chip size="sm" variant="soft" color={dom.dns_verified ? 'success' : 'warning'}>
                    {dom.dns_verified
                      ? t('admin:mailserver.dns.verifiedBadge')
                      : t('admin:mailserver.dns.unverifiedBadge')}
                  </Chip>
                  <Chip
                    size="sm"
                    variant="soft"
                    color={dom.allocation_mode === 'self_claim' ? 'accent' : 'default'}
                  >
                    {dom.allocation_mode === 'self_claim'
                      ? t('admin:mailserver.domains.modeSelfClaim')
                      : t('admin:mailserver.domains.modeAdminOnly')}
                  </Chip>
                  {!dom.is_active && (
                    <Chip size="sm" variant="soft" color="danger">
                      {t('common:disabled')}
                    </Chip>
                  )}
                </div>
                <div className="flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-muted">
                  <span>
                    DKIM: <span className="font-mono">{dom.dkim_selector} ({dom.dkim_algorithm})</span>
                  </span>
                  {billingEnabled && (
                    <span>
                      {t('admin:mailserver.domains.minPlanSummary', { plan: dom.min_plan_id.toUpperCase() })}
                    </span>
                  )}
                  <span>
                    {t('admin:mailserver.domains.maxPerUserSummary', { count: dom.max_mailboxes_per_user })}
                  </span>
                  <span>
                    {t('admin:mailserver.domains.quotaSummary', {
                      quota: formatLocaleBytes(dom.default_quota_bytes),
                    })}
                  </span>
                </div>
              </div>

              <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                <Button size="sm" variant="secondary" onPress={() => setDnsDrawerDom(dom)}>
                  <CircleCheck className="size-3.5" />
                  {t('admin:mailserver.dns.wizardButton')}
                </Button>
                <Button size="sm" variant="tertiary" onPress={() => openEdit(dom)}>
                  <Sliders className="size-3.5" />
                  {t('admin:mailserver.domains.policyButton')}
                </Button>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  className="text-muted hover:text-danger"
                  aria-label={t('common:delete')}
                  onPress={() => setDeleteDom(dom)}
                >
                  <TrashBin className="size-3.5" />
                </Button>
              </div>
            </Surface>
          ))}

          {onPageChange && (offset > 0 || nextOffset != null) && (
            <div className="flex items-center justify-end gap-2 pt-2">
              <Button
                size="sm"
                variant="secondary"
                isDisabled={offset <= 0}
                onPress={() => onPageChange(Math.max(0, offset - pageSize))}
              >
                <ChevronLeft className="size-3.5" />
                {t('admin:users.prevPage')}
              </Button>
              <Button
                size="sm"
                variant="secondary"
                isDisabled={nextOffset == null}
                onPress={() => nextOffset != null && onPageChange(nextOffset)}
              >
                {t('admin:users.nextPage')}
                <ChevronRight className="size-3.5" />
              </Button>
            </div>
          )}
        </div>
      )}

      {/* Add Domain Modal */}
      <Modal.Backdrop isOpen={addOpen} variant="opaque" onOpenChange={setAddOpen}>
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>{t('admin:mailserver.domains.addModalTitle')}</Modal.Heading>
              <p className="text-xs text-muted">{t('admin:mailserver.domains.addModalDesc')}</p>
            </Modal.Header>
            <Modal.Body className="space-y-3">
              <TextField isRequired value={newDomain} onChange={setNewDomain}>
                <Label className="text-xs">{t('admin:mailserver.domains.domainLabel')}</Label>
                <Input variant="secondary" placeholder="example.com" className="font-mono text-xs" />
              </TextField>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Select
                  variant="secondary"
                  value={newDkimAlg}
                  onChange={(k) => setNewDkimAlg(String(k) === 'rsa2048' ? 'rsa2048' : 'ed25519')}
                >
                  <Label className="text-xs">{t('admin:mailserver.domains.dkimAlgorithm')}</Label>
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      <ListBox.Item
                        id="ed25519"
                        textValue={t('admin:mailserver.domains.dkimEd25519')}
                      >
                        <Label>{t('admin:mailserver.domains.dkimEd25519')}</Label>
                      </ListBox.Item>
                      <ListBox.Item
                        id="rsa2048"
                        textValue={t('admin:mailserver.domains.dkimRsa2048')}
                      >
                        <Label>{t('admin:mailserver.domains.dkimRsa2048')}</Label>
                      </ListBox.Item>
                    </ListBox>
                  </Select.Popover>
                </Select>

                {billingEnabled && (
                  <Select
                    variant="secondary"
                    value={newMinPlan}
                    onChange={(k) => setNewMinPlan(String(k) as PlanID)}
                  >
                    <Label className="text-xs">{t('admin:mailserver.domains.minPlanLabel')}</Label>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        <ListBox.Item id="free" textValue="Free"><Label>Free</Label></ListBox.Item>
                        <ListBox.Item id="pro" textValue="Pro"><Label>Pro</Label></ListBox.Item>
                        <ListBox.Item id="ultra" textValue="Ultra"><Label>Ultra</Label></ListBox.Item>
                      </ListBox>
                    </Select.Popover>
                  </Select>
                )}

                <TextField value={newMaxPerUser} onChange={setNewMaxPerUser}>
                  <Label className="text-xs">{t('admin:mailserver.domains.maxPerUserLabel')}</Label>
                  <Input variant="secondary" type="number" className="font-mono text-xs" />
                </TextField>

                <TextField value={newQuotaMB} onChange={setNewQuotaMB}>
                  <Label className="text-xs">{t('admin:mailserver.domains.defaultQuotaMBLabel')}</Label>
                  <Input variant="secondary" type="number" className="font-mono text-xs" />
                </TextField>
              </div>
            </Modal.Body>
            <Modal.Footer>
              <Button size="sm" variant="tertiary" onPress={() => setAddOpen(false)}>
                {t('common:cancel')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                isPending={createMut.isPending}
                isDisabled={!newDomain.trim()}
                onPress={() => createMut.mutate()}
              >
                {createMut.isPending ? <Spinner size="sm" color="current" /> : <Plus className="size-3.5" />}
                {t('common:create')}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Edit Domain Policy Modal */}
      <Modal.Backdrop isOpen={!!editDom} variant="opaque" onOpenChange={(o) => !o && setEditDom(null)}>
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>
                {t('admin:mailserver.domains.editModalTitle', { domain: editDom?.domain ?? '' })}
              </Modal.Heading>
            </Modal.Header>
            <Modal.Body className="space-y-3">
              <Select
                variant="secondary"
                value={editAlloc}
                onChange={(k) => setEditAlloc(String(k) === 'self_claim' ? 'self_claim' : 'admin_only')}
              >
                <Label className="text-xs">{t('admin:mailserver.domains.allocationModeLabel')}</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="admin_only" textValue={t('admin:mailserver.domains.modeAdminOnly')}>
                      <Label>{t('admin:mailserver.domains.modeAdminOnly')}</Label>
                    </ListBox.Item>
                    <ListBox.Item
                      id="self_claim"
                      isDisabled={!editDom?.dns_verified}
                      textValue={t('admin:mailserver.domains.modeSelfClaim')}
                    >
                      <Label>{t('admin:mailserver.domains.modeSelfClaim')}</Label>
                    </ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>
              {!editDom?.dns_verified && (
                <p className="text-[11px] text-warning">{t('admin:mailserver.domains.selfClaimNeedsDns')}</p>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                {billingEnabled && (
                  <Select
                    variant="secondary"
                    value={editMinPlan}
                    onChange={(k) => setEditMinPlan(String(k) as PlanID)}
                  >
                    <Label className="text-xs">{t('admin:mailserver.domains.minPlanLabel')}</Label>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        <ListBox.Item id="free" textValue="Free"><Label>Free</Label></ListBox.Item>
                        <ListBox.Item id="pro" textValue="Pro"><Label>Pro</Label></ListBox.Item>
                        <ListBox.Item id="ultra" textValue="Ultra"><Label>Ultra</Label></ListBox.Item>
                      </ListBox>
                    </Select.Popover>
                  </Select>
                )}
                <TextField value={editMaxPerUser} onChange={setEditMaxPerUser}>
                  <Label className="text-xs">{t('admin:mailserver.domains.maxPerUserLabel')}</Label>
                  <Input variant="secondary" type="number" className="font-mono text-xs" />
                </TextField>
                <TextField value={editQuotaMB} onChange={setEditQuotaMB}>
                  <Label className="text-xs">{t('admin:mailserver.domains.defaultQuotaMBLabel')}</Label>
                  <Input variant="secondary" type="number" className="font-mono text-xs" />
                </TextField>
              </div>

              <TextField value={editReservedText} onChange={setEditReservedText}>
                <Label className="text-xs">{t('admin:mailserver.domains.customReservedLabel')}</Label>
                <Input variant="secondary" placeholder="team, vip, ops" className="font-mono text-xs" />
              </TextField>

              <Switch size="sm" isSelected={editActive} onChange={setEditActive}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <Label className="text-xs">{t('admin:mailserver.domains.activeToggle')}</Label>
                </Switch.Content>
              </Switch>
            </Modal.Body>
            <Modal.Footer>
              <Button size="sm" variant="tertiary" onPress={() => setEditDom(null)}>
                {t('common:cancel')}
              </Button>
              <Button size="sm" variant="primary" isPending={patchMut.isPending} onPress={() => patchMut.mutate()}>
                {t('common:save')}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* DNS Verification Drawer */}
      <Drawer.Backdrop
        isOpen={!!dnsDrawerDom}
        variant="opaque"
        onOpenChange={(open) => !open && setDnsDrawerDom(null)}
      >
        <Drawer.Content placement="right">
          <Drawer.Dialog className="w-full max-w-xl p-0">
            <Drawer.CloseTrigger />
            <Drawer.Header className="border-b border-border px-5 py-4 text-left">
              <Drawer.Heading className="text-base font-semibold">
                {t('admin:mailserver.dns.drawerTitle', { domain: dnsDrawerDom?.domain ?? '' })}
              </Drawer.Heading>
              <p className="mt-1 text-xs text-muted">{t('admin:mailserver.dns.drawerSubtitle')}</p>
            </Drawer.Header>
            <Drawer.Body className="space-y-3 p-5">
              {dnsDrawerDom?.dns_checked_at && (
                <div className="text-[11px] text-muted">
                  {t('admin:mailserver.dns.lastChecked', {
                    time: formatLocaleDateTime(dnsDrawerDom.dns_checked_at),
                  })}
                </div>
              )}

              {(dnsDrawerDom?.dns_records ?? []).map((rec) => (
                <Surface
                  key={`${rec.purpose}-${rec.name}`}
                  variant="secondary"
                  className="space-y-2 rounded-xl border border-border p-3"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <Chip size="sm" variant="soft" color="accent">
                        {rec.type}
                      </Chip>
                      <span className="text-xs font-semibold uppercase text-foreground">
                        {rec.purpose}
                      </span>
                    </div>
                    <Chip size="sm" variant="soft" color={dnsStatusColor(rec.status)}>
                      {t(`admin:mailserver.dns.status.${rec.status}`, { defaultValue: rec.status })}
                    </Chip>
                  </div>

                  <div className="space-y-1 text-[11px]">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-muted">{t('admin:mailserver.dns.hostLabel')}:</span>
                      <div className="flex min-w-0 items-center gap-1">
                        <code className="truncate font-mono text-foreground">{rec.name}</code>
                        <CopyButton
                          text={rec.name}
                          label={t('common:copy')}
                          copiedLabel={t('common:copied')}
                          className="size-6 shrink-0"
                        />
                      </div>
                    </div>

                    <div className="space-y-1">
                      <div className="flex items-center justify-between">
                        <span className="text-muted">{t('admin:mailserver.dns.expectedLabel')}:</span>
                        <CopyButton
                          text={rec.expected}
                          label={t('common:copy')}
                          copiedLabel={t('common:copied')}
                          showLabel
                          className="h-6 px-2 text-[11px]"
                        />
                      </div>
                      <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded-lg bg-surface p-2 font-mono text-[11px] text-foreground">
                        {rec.expected}
                      </pre>
                    </div>

                    {rec.found.length > 0 && (
                      <div className="text-[11px] text-muted">
                        <span>{t('admin:mailserver.dns.foundLabel')}: </span>
                        <span className="break-all font-mono">{rec.found.join(' | ')}</span>
                      </div>
                    )}
                  </div>
                </Surface>
              ))}
            </Drawer.Body>
            <Drawer.Footer className="border-t border-border px-5 py-3">
              <Button size="sm" variant="tertiary" onPress={() => setDnsDrawerDom(null)}>
                {t('common:close')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                isPending={verifyMut.isPending}
                onPress={() => dnsDrawerDom && verifyMut.mutate(dnsDrawerDom.id)}
              >
                {verifyMut.isPending ? (
                  <Spinner size="sm" color="current" />
                ) : (
                  <ArrowsRotateRight className="size-3.5" />
                )}
                {t('admin:mailserver.dns.verifyNowButton')}
              </Button>
            </Drawer.Footer>
          </Drawer.Dialog>
        </Drawer.Content>
      </Drawer.Backdrop>

      {/* Delete Domain AlertDialog */}
      <AlertDialog.Backdrop
        isOpen={!!deleteDom}
        variant="opaque"
        onOpenChange={(o) => !o && setDeleteDom(null)}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('admin:mailserver.domains.deleteTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {t('admin:mailserver.domains.deleteDesc', { domain: deleteDom?.domain ?? '' })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deleteMut.isPending}
                onPress={() => deleteDom && deleteMut.mutate(deleteDom.id)}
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
