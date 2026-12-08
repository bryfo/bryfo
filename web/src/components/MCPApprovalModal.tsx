import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, CircleXmark, ShieldExclamation } from '@gravity-ui/icons';
import { Alert, Button, Chip, Modal, Spinner, Surface, toast } from '@heroui/react';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import { formatFullTime } from '@/lib/utils';

interface MCPApprovalModalProps {
  isOpen: boolean;
  onOpenChange: (open: boolean) => void;
  onDecided: () => void;
}

const STATUS_COLOR: Record<string, 'warning' | 'success' | 'default' | 'danger'> = {
  pending: 'warning',
  executed: 'success',
  rejected: 'default',
  expired: 'default',
  failed: 'danger',
};

function humanizeToolName(toolName: string): string {
  return toolName
    .split('_')
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ');
}

export function MCPApprovalModal({ isOpen, onOpenChange, onDecided }: MCPApprovalModalProps) {
  const { t, i18n } = useTranslation(['mail', 'common']);
  const qc = useQueryClient();
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const pendingQuery = useQuery({
    queryKey: ['mcp', 'pending'],
    queryFn: api.listMCPPending,
    enabled: isOpen,
  });

  const actions = pendingQuery.data?.actions ?? [];

  async function handleApprove(id: string) {
    setBusyId(id);
    setError(null);
    try {
      await api.approveMCPPending(id);
      await qc.invalidateQueries({ queryKey: ['mcp', 'pending'] });
      toast.success(t('mail:mcp.approvedToast'));
      onDecided();
    } catch (err) {
      showErrorToast(err, t('mail:mcp.approveFailed'));
      setError(err instanceof Error ? err.message : t('mail:mcp.approveFailed'));
    } finally {
      setBusyId(null);
    }
  }

  async function handleReject(id: string) {
    setBusyId(id);
    setError(null);
    try {
      await api.rejectMCPPending(id);
      await qc.invalidateQueries({ queryKey: ['mcp', 'pending'] });
      toast(t('mail:mcp.rejectedToast'));
      onDecided();
    } catch (err) {
      showErrorToast(err, t('mail:mcp.rejectFailed'));
      setError(err instanceof Error ? err.message : t('mail:mcp.rejectFailed'));
    } finally {
      setBusyId(null);
    }
  }

  return (
    <Modal.Backdrop isOpen={isOpen} variant="opaque" onOpenChange={onOpenChange}>
      <Modal.Container size="lg" scroll="inside">
        <Modal.Dialog>
          <Modal.CloseTrigger />
          <Modal.Header>
            <div className="flex items-center gap-2.5">
              <div className="flex size-9 items-center justify-center rounded-xl bg-warning/15 text-warning">
                <ShieldExclamation className="size-4" />
              </div>
              <div>
                <Modal.Heading>{t('mail:mcp.title')}</Modal.Heading>
                <p className="text-xs text-muted">{t('mail:mcp.subtitle')}</p>
              </div>
            </div>
          </Modal.Header>

          <Modal.Body className="space-y-3">
            {error && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>{error}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            {pendingQuery.isLoading && (
              <div className="flex justify-center py-10">
                <Spinner size="md" />
              </div>
            )}

            {!pendingQuery.isLoading && actions.length === 0 && (
              <div className="py-12 text-center text-xs text-muted">{t('mail:mcp.empty')}</div>
            )}

            {actions.map((act) => (
              <Surface key={act.id} variant="secondary" className="rounded-2xl p-3.5 space-y-2.5">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="text-sm font-medium text-foreground">
                      {t(`mail:mcp.tools.${act.tool_name}`, {
                        defaultValue: t(`common:mcpTools.${act.tool_name}`, {
                          defaultValue: humanizeToolName(act.tool_name),
                        }),
                      })}
                    </span>
                    <span className="font-mono text-[11px] text-muted">{act.tool_name}</span>
                  </div>
                  <Chip size="sm" variant="soft" color={STATUS_COLOR[act.status] ?? 'default'}>
                    {t(`mail:mcp.status.${act.status}`, { defaultValue: act.status })}
                  </Chip>
                </div>

                <pre className="max-h-40 overflow-auto rounded-xl bg-surface p-2.5 font-mono text-[11px] text-foreground ring-1 ring-inset ring-border/45">
                  {JSON.stringify(act.payload, null, 2)}
                </pre>

                <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted">
                  <span>
                    {t('mail:mcp.createdAt', { time: formatFullTime(act.created_at, i18n.language) })}
                    {act.status === 'pending'
                      ? t('mail:mcp.expiresAt', { time: formatFullTime(act.expires_at, i18n.language) })
                      : ''}
                  </span>
                  {act.result_text && <span className="truncate text-foreground">{act.result_text}</span>}
                </div>

                {act.status === 'pending' && (
                  <div className="flex items-center justify-end gap-2 pt-1">
                    <Button
                      size="sm"
                      variant="danger-soft"
                      isDisabled={busyId === act.id}
                      onPress={() => void handleReject(act.id)}
                    >
                      <CircleXmark className="size-3.5" />
                      {t('mail:mcp.reject')}
                    </Button>
                    <Button
                      size="sm"
                      variant="primary"
                      isPending={busyId === act.id}
                      onPress={() => void handleApprove(act.id)}
                    >
                      {busyId === act.id ? <Spinner size="sm" color="current" /> : <Check className="size-3.5" />}
                      {t('mail:mcp.approve')}
                    </Button>
                  </div>
                )}
              </Surface>
            ))}
          </Modal.Body>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
