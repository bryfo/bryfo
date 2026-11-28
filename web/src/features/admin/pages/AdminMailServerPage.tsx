import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowsRotateRight, ChevronLeft, ChevronRight, Envelope } from '@gravity-ui/icons';
import {
  Button,
  Chip,
  Label,
  ListBox,
  Modal,
  Select,
  Spinner,
  Surface,
  Tabs,
} from '@heroui/react';
import { useReducedMotion } from 'motion/react';
import * as m from 'motion/react-m';
import { MOTION_SPRING, REDUCED_TRANSITION } from '@/components/ui/MotionPrimitives';
import {
  mailserverApi,
  type MailServerOperation,
  type OperationKind,
  type OperationStatus,
} from '@/shared/api/mailserver';
import { formatLocaleDateTime } from '@/shared/i18n';
import { MailServerConnectionCard } from '../components/mailserver/MailServerConnectionCard';
import { MailServerDomainsPanel } from '../components/mailserver/MailServerDomainsPanel';
import { ManagedMailboxesPanel } from '../components/mailserver/ManagedMailboxesPanel';

interface AdminMailServerPageProps {
  billingEnabled: boolean;
}

const DOMAINS_PAGE_SIZE = 50;
const OPS_PAGE_SIZE = 50;

const OPERATION_KINDS: OperationKind[] = [
  'domain_create',
  'domain_delete',
  'account_provision',
  'account_update',
  'account_suspend',
  'account_restore',
  'account_destroy',
  'credential_revoke',
  'orphan_reconcile',
];

const OPERATION_STATUSES: OperationStatus[] = [
  'pending',
  'running',
  'retrying',
  'succeeded',
  'failed',
  'superseded',
];

function opStatusColor(
  status: MailServerOperation['status'],
): 'success' | 'warning' | 'danger' | 'accent' | 'default' {
  switch (status) {
    case 'succeeded':
      return 'success';
    case 'retrying':
    case 'pending':
      return 'warning';
    case 'running':
      return 'accent';
    case 'failed':
      return 'danger';
    default:
      return 'default';
  }
}

export function AdminMailServerPage({ billingEnabled }: AdminMailServerPageProps) {
  const { t } = useTranslation(['admin', 'common']);
  const qc = useQueryClient();
  const reduced = useReducedMotion();
  const [activeTab, setActiveTab] = useState<'connection' | 'domains' | 'mailboxes' | 'tasks'>(
    'connection',
  );
  const [domainsOffset, setDomainsOffset] = useState(0);
  const [opsOffset, setOpsOffset] = useState(0);
  const [opsStatusFilter, setOpsStatusFilter] = useState<string>('all');
  const [opsKindFilter, setOpsKindFilter] = useState<string>('all');
  const [selectedOpId, setSelectedOpId] = useState<string | null>(null);

  const configQuery = useQuery({
    queryKey: ['admin', 'mailserver', 'config'],
    queryFn: mailserverApi.adminGetConfig,
  });

  const domainsQuery = useQuery({
    queryKey: ['admin', 'mailserver', 'domains', domainsOffset],
    queryFn: () =>
      mailserverApi.adminListDomains({ limit: DOMAINS_PAGE_SIZE, offset: domainsOffset }),
  });

  const allDomainsQuery = useQuery({
    queryKey: ['admin', 'mailserver', 'domains', 'all'],
    queryFn: () => mailserverApi.adminListDomains({ limit: 200, offset: 0 }),
    enabled: domainsOffset > 0 || Boolean(domainsQuery.data?.next_offset != null),
  });

  const opsQuery = useQuery({
    queryKey: ['admin', 'mailserver', 'cleanup-tasks', opsStatusFilter, opsKindFilter, opsOffset],
    queryFn: () =>
      mailserverApi.adminListOperations({
        limit: OPS_PAGE_SIZE,
        offset: opsOffset,
        status: opsStatusFilter === 'all' ? undefined : opsStatusFilter,
        kind: opsKindFilter === 'all' ? undefined : opsKindFilter,
      }),
  });

  const opDetailQuery = useQuery({
    queryKey: ['admin', 'mailserver', 'cleanup-task-detail', selectedOpId],
    queryFn: () => mailserverApi.adminGetOperation(selectedOpId!),
    enabled: Boolean(selectedOpId),
  });

  const capabilities = configQuery.data?.capabilities;
  const domains = domainsQuery.data?.items ?? [];
  const allDomains = allDomainsQuery.data?.items ?? domains;
  const totalDomainsCount =
    (domainsQuery.data as { total?: number } | undefined)?.total ?? allDomains.length;
  const operations = opsQuery.data?.items ?? [];
  const pendingOpsCount = operations.filter(
    (op) => op.status === 'pending' || op.status === 'running' || op.status === 'retrying',
  ).length;

  function invalidateAll() {
    void qc.invalidateQueries({ queryKey: ['admin', 'mailserver'] });
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <Envelope className="size-5 text-accent" />
            <h1 className="text-xl font-semibold text-foreground">
              {t('admin:mailserver.title')}
            </h1>
            {capabilities && (
              <Chip size="sm" variant="soft" color={capabilities.enabled ? 'success' : 'default'}>
                {capabilities.enabled ? t('common:enabled') : t('common:disabled')}
              </Chip>
            )}
            {pendingOpsCount > 0 && (
              <Chip size="sm" variant="soft" color="warning">
                {t('admin:mailserver.operations.pendingBadge', { count: pendingOpsCount })}
              </Chip>
            )}
          </div>
          <p className="text-xs text-muted">{t('admin:mailserver.subtitle')}</p>
        </div>

        <Button size="sm" variant="secondary" onPress={invalidateAll}>
          <ArrowsRotateRight className="size-3.5" />
          {t('common:refresh')}
        </Button>
      </div>

      <Tabs
        selectedKey={activeTab}
        onSelectionChange={(key) =>
          setActiveTab(String(key) as 'connection' | 'domains' | 'mailboxes' | 'tasks')
        }
      >
        <Tabs.ListContainer className="bryfo-no-scrollbar overflow-x-auto">
          <Tabs.List aria-label={t('admin:mailserver.title')} className="w-max min-w-full sm:w-auto">
            <Tabs.Tab id="connection">
              {t('admin:mailserver.tabs.connection')}
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="domains">
              {t('admin:mailserver.tabs.domains', { count: totalDomainsCount })}
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="mailboxes">
              {t('admin:mailserver.tabs.mailboxes')}
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="tasks">
              {t('admin:mailserver.tabs.tasks', { count: pendingOpsCount })}
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        <Tabs.Panel id="connection" className="pt-4">
          <m.div
            initial={reduced ? { opacity: 0 } : { opacity: 0, y: 4 }}
            animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
            transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
          >
            {configQuery.isLoading ? (
              <div className="flex justify-center py-10">
                <Spinner />
              </div>
            ) : (
              <MailServerConnectionCard configData={configQuery.data} onSaved={invalidateAll} />
            )}
          </m.div>
        </Tabs.Panel>

        <Tabs.Panel id="domains" className="pt-4">
          <m.div
            initial={reduced ? { opacity: 0 } : { opacity: 0, y: 4 }}
            animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
            transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
          >
            <MailServerDomainsPanel
              domains={domains}
              enabled={Boolean(capabilities?.enabled)}
              billingEnabled={billingEnabled}
              isLoading={domainsQuery.isLoading}
              offset={domainsOffset}
              nextOffset={domainsQuery.data?.next_offset ?? null}
              pageSize={DOMAINS_PAGE_SIZE}
              onPageChange={setDomainsOffset}
              onChanged={invalidateAll}
            />
          </m.div>
        </Tabs.Panel>

        <Tabs.Panel id="mailboxes" className="pt-4">
          <m.div
            initial={reduced ? { opacity: 0 } : { opacity: 0, y: 4 }}
            animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
            transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
          >
            <ManagedMailboxesPanel
              domains={allDomains}
              enabled={Boolean(capabilities?.enabled)}
              externalClientAllowed={Boolean(capabilities?.external_client_allowed)}
              onChanged={invalidateAll}
            />
          </m.div>
        </Tabs.Panel>

        <Tabs.Panel id="tasks" className="pt-4">
          <m.div
            initial={reduced ? { opacity: 0 } : { opacity: 0, y: 4 }}
            animate={reduced ? { opacity: 1 } : { opacity: 1, y: 0 }}
            transition={reduced ? REDUCED_TRANSITION : MOTION_SPRING.snappy}
            className="space-y-3"
          >
            <div className="flex flex-wrap items-end justify-between gap-3">
              <div>
                <h2 className="text-base font-semibold text-foreground">
                  {t('admin:mailserver.operations.title')}
                </h2>
                <p className="text-xs text-muted">{t('admin:mailserver.operations.subtitle')}</p>
              </div>

              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <Select
                  variant="secondary"
                  aria-label={t('common:status')}
                  value={opsStatusFilter}
                  onChange={(k) => {
                    setOpsStatusFilter(String(k || 'all'));
                    setOpsOffset(0);
                  }}
                >
                  <Select.Trigger className="min-w-[150px]">
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      <ListBox.Item id="all" textValue={t('admin:users.statusAll')}>
                        <Label>{t('admin:users.statusAll')}</Label>
                      </ListBox.Item>
                      {OPERATION_STATUSES.map((st) => (
                        <ListBox.Item
                          key={st}
                          id={st}
                          textValue={t(`admin:mailserver.operationStatus.${st}`)}
                        >
                          <Label>{t(`admin:mailserver.operationStatus.${st}`)}</Label>
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>

                <Select
                  variant="secondary"
                  aria-label={t('admin:mailserver.operations.kindFilterAria')}
                  value={opsKindFilter}
                  onChange={(k) => {
                    setOpsKindFilter(String(k || 'all'));
                    setOpsOffset(0);
                  }}
                >
                  <Select.Trigger className="min-w-[180px]">
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      <ListBox.Item
                        id="all"
                        textValue={t('admin:mailserver.operations.allKinds')}
                      >
                        <Label>{t('admin:mailserver.operations.allKinds')}</Label>
                      </ListBox.Item>
                      {OPERATION_KINDS.map((kind) => (
                        <ListBox.Item
                          key={kind}
                          id={kind}
                          textValue={t(`admin:mailserver.operationKinds.${kind}`)}
                        >
                          <Label>{t(`admin:mailserver.operationKinds.${kind}`)}</Label>
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>
              </div>
            </div>

            {opsQuery.isLoading ? (
              <div className="flex justify-center py-10">
                <Spinner />
              </div>
            ) : operations.length === 0 ? (
              <Surface
                variant="secondary"
                className="rounded-2xl border border-border p-8 text-center text-xs text-muted"
              >
                {t('admin:mailserver.operations.empty')}
              </Surface>
            ) : (
              <div className="space-y-2">
                {operations.map((op) => (
                  <Surface
                    key={op.operation_id}
                    variant="secondary"
                    className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border p-3 text-xs"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium text-foreground">
                          {t(`admin:mailserver.operationKinds.${op.kind}`, {
                            defaultValue: op.kind,
                          })}
                        </span>
                        <Chip size="sm" variant="soft" color={opStatusColor(op.status)}>
                          {t(`admin:mailserver.operationStatus.${op.status}`, {
                            defaultValue: op.status,
                          })}
                        </Chip>
                        {op.error_code && (
                          <Chip size="sm" variant="soft" color="danger">
                            {op.error_code}
                          </Chip>
                        )}
                      </div>
                      <div className="font-mono text-[11px] text-muted">
                        ID: {op.operation_id.slice(0, 8)} ·{' '}
                        {t('admin:mailserver.operations.attempts', { count: op.attempts })} ·{' '}
                        {formatLocaleDateTime(op.updated_at)}
                      </div>
                    </div>

                    <Button
                      size="sm"
                      variant="tertiary"
                      onPress={() => setSelectedOpId(op.operation_id)}
                    >
                      {t('admin:mailserver.operations.detailsButton')}
                    </Button>
                  </Surface>
                ))}

                {(opsOffset > 0 || opsQuery.data?.next_offset != null) && (
                  <div className="flex items-center justify-end gap-2 pt-2">
                    <Button
                      size="sm"
                      variant="secondary"
                      isDisabled={opsOffset <= 0}
                      onPress={() => setOpsOffset((prev) => Math.max(0, prev - OPS_PAGE_SIZE))}
                    >
                      <ChevronLeft className="size-3.5" />
                      {t('admin:users.prevPage')}
                    </Button>
                    <Button
                      size="sm"
                      variant="secondary"
                      isDisabled={opsQuery.data?.next_offset == null}
                      onPress={() => {
                        const next = opsQuery.data?.next_offset;
                        if (next != null) setOpsOffset(next);
                      }}
                    >
                      {t('admin:users.nextPage')}
                      <ChevronRight className="size-3.5" />
                    </Button>
                  </div>
                )}
              </div>
            )}
          </m.div>
        </Tabs.Panel>
      </Tabs>

      {/* Operation Detail Modal */}
      <Modal.Backdrop
        isOpen={Boolean(selectedOpId)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setSelectedOpId(null);
        }}
      >
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>{t('admin:mailserver.operations.detailTitle')}</Modal.Heading>
            </Modal.Header>
            <Modal.Body className="space-y-2.5 text-xs">
              {opDetailQuery.isLoading ? (
                <div className="flex justify-center py-8">
                  <Spinner size="sm" />
                </div>
              ) : opDetailQuery.data ? (
                <div className="space-y-2 rounded-xl border border-border bg-surface p-3.5 font-mono text-xs">
                  <div>
                    <span className="text-muted">operation_id: </span>
                    <span className="break-all">{opDetailQuery.data.operation_id}</span>
                  </div>
                  <div>
                    <span className="text-muted">kind: </span>
                    <span>
                      {t(`admin:mailserver.operationKinds.${opDetailQuery.data.kind}`, {
                        defaultValue: opDetailQuery.data.kind,
                      })}{' '}
                      ({opDetailQuery.data.kind})
                    </span>
                  </div>
                  <div>
                    <span className="text-muted">status: </span>
                    <span>
                      {t(`admin:mailserver.operationStatus.${opDetailQuery.data.status}`, {
                        defaultValue: opDetailQuery.data.status,
                      })}
                    </span>
                  </div>
                  <div>
                    <span className="text-muted">attempts: </span>
                    <span>{opDetailQuery.data.attempts}</span>
                  </div>
                  {opDetailQuery.data.domain_id && (
                    <div>
                      <span className="text-muted">domain_id: </span>
                      <span className="break-all">{opDetailQuery.data.domain_id}</span>
                    </div>
                  )}
                  {opDetailQuery.data.mailbox_id && (
                    <div>
                      <span className="text-muted">mailbox_id: </span>
                      <span className="break-all">{opDetailQuery.data.mailbox_id}</span>
                    </div>
                  )}
                  {opDetailQuery.data.next_retry_at && (
                    <div>
                      <span className="text-muted">next_retry_at: </span>
                      <span>{formatLocaleDateTime(opDetailQuery.data.next_retry_at)}</span>
                    </div>
                  )}
                  {opDetailQuery.data.error_code && (
                    <div className="text-danger">
                      <span className="text-muted">error_code: </span>
                      <span>{opDetailQuery.data.error_code}</span>
                    </div>
                  )}
                  {opDetailQuery.data.last_error && (
                    <div className="break-words text-danger">
                      <span className="text-muted">last_error: </span>
                      <span>{opDetailQuery.data.last_error}</span>
                    </div>
                  )}
                  <div>
                    <span className="text-muted">created_at: </span>
                    <span>{formatLocaleDateTime(opDetailQuery.data.created_at)}</span>
                  </div>
                  <div>
                    <span className="text-muted">updated_at: </span>
                    <span>{formatLocaleDateTime(opDetailQuery.data.updated_at)}</span>
                  </div>
                </div>
              ) : null}
            </Modal.Body>
            <Modal.Footer>
              <Button size="sm" variant="primary" onPress={() => setSelectedOpId(null)}>
                {t('common:close')}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}
