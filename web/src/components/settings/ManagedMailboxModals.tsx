import { useTranslation } from 'react-i18next';
import { Copy, Key } from '@gravity-ui/icons';
import { Alert, Button, Modal, Surface, toast } from '@heroui/react';
import type { ClientPasswordResponse } from '@/shared/api/mailserver';

interface ManagedClientPasswordModalProps {
  credential: ClientPasswordResponse | null;
  onClose: () => void;
}

export function ManagedClientPasswordModal({ credential, onClose }: ManagedClientPasswordModalProps) {
  const { t } = useTranslation(['settings', 'common']);

  async function copyVal(val: string) {
    await navigator.clipboard.writeText(val);
    toast.success(t('common:copied'));
  }

  return (
    <Modal.Backdrop isOpen={!!credential} variant="opaque" onOpenChange={(o) => !o && onClose()}>
      <Modal.Container size="md">
        <Modal.Dialog>
          <Modal.CloseTrigger />
          <Modal.Header>
            <div className="flex items-center gap-2">
              <Key className="size-4 text-accent" />
              <Modal.Heading>{t('settings:accounts.managed.clientPasswordModalTitle')}</Modal.Heading>
            </div>
            <p className="text-xs text-muted">{t('settings:accounts.managed.clientPasswordModalSubtitle')}</p>
          </Modal.Header>

          {credential && (
            <Modal.Body className="space-y-3 text-xs">
              <Alert status="warning">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs">
                    {t('settings:accounts.managed.clientPasswordOneTimeWarning')}
                  </Alert.Description>
                </Alert.Content>
              </Alert>

              <Surface variant="secondary" className="space-y-2.5 rounded-xl border border-border p-3">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted">{t('settings:accounts.managed.usernameLabel')}</span>
                  <div className="flex min-w-0 items-center gap-1">
                    <code className="truncate font-mono text-foreground">{credential.username}</code>
                    <Button
                      isIconOnly
                      size="sm"
                      variant="ghost"
                      aria-label={t('common:copy')}
                      onPress={() => void copyVal(credential.username)}
                    >
                      <Copy className="size-3.5" />
                    </Button>
                  </div>
                </div>

                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted">{t('settings:accounts.managed.passwordLabel')}</span>
                  <div className="flex min-w-0 items-center gap-1">
                    <code className="truncate rounded bg-surface px-2 py-0.5 font-mono font-semibold text-foreground">
                      {credential.password}
                    </code>
                    <Button
                      isIconOnly
                      size="sm"
                      variant="ghost"
                      aria-label={t('common:copy')}
                      onPress={() => void copyVal(credential.password)}
                    >
                      <Copy className="size-3.5" />
                    </Button>
                  </div>
                </div>
              </Surface>

              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <Surface variant="secondary" className="space-y-1 rounded-xl border border-border p-3">
                  <div className="font-semibold text-foreground">IMAP</div>
                  <div className="break-all font-mono text-[11px] text-muted">
                    {credential.imap.host}:{credential.imap.port} ({credential.imap.security.toUpperCase()})
                  </div>
                </Surface>
                <Surface variant="secondary" className="space-y-1 rounded-xl border border-border p-3">
                  <div className="font-semibold text-foreground">SMTP</div>
                  <div className="break-all font-mono text-[11px] text-muted">
                    {credential.smtp.host}:{credential.smtp.port} ({credential.smtp.security.toUpperCase()})
                  </div>
                </Surface>
              </div>
            </Modal.Body>
          )}

          <Modal.Footer>
            <Button size="sm" variant="primary" onPress={onClose}>
              {t('common:close')}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
