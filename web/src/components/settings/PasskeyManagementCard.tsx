import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Fingerprint, Key, Pencil, TrashBin } from '@gravity-ui/icons';
import { Alert, AlertDialog, Button, Chip, Input, Spinner, Surface, TextField, toast } from '@heroui/react';
import { isPlainEnterSubmit } from '@/lib/ime';
import {
  deletePasskey,
  getPasskeyCapabilities,
  listPasskeys,
  registerPasskey,
  renamePasskey,
  signalAllAcceptedCredentials,
  type PasskeyRecord,
} from '@/lib/webauthn/passkeys';
import { formatLocaleDateTime } from '@/shared/i18n';

interface PasskeyManagementCardProps {
  runWithStepUp: <T>(action: () => Promise<T>) => Promise<T | undefined>;
  onError: (msg: string) => void;
}

export function PasskeyManagementCard({ runWithStepUp, onError }: PasskeyManagementCardProps) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const [canCreate, setCanCreate] = useState<boolean>(false);
  const [registering, setRegistering] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editingName, setEditingName] = useState('');
  const [savingRename, setSavingRename] = useState(false);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<PasskeyRecord | null>(null);

  const passkeysQuery = useQuery({
    queryKey: ['auth', 'passkeys'],
    queryFn: listPasskeys,
    retry: false,
  });

  useEffect(() => {
    let active = true;
    void getPasskeyCapabilities().then((caps) => {
      if (active) setCanCreate(caps.supported);
    });
    return () => {
      active = false;
    };
  }, []);

  // Synchronize accepted credentials with the user's password manager on panel load.
  useEffect(() => {
    const data = passkeysQuery.data;
    if (!data?.rp_id || !data?.passkey_user_id) return;
    void signalAllAcceptedCredentials(
      data.rp_id,
      data.passkey_user_id,
      data.passkeys.map((p) => p.credential_id),
    );
  }, [passkeysQuery.data]);

  const handleRegister = async () => {
    setRegistering(true);
    try {
      const created = await runWithStepUp(() => registerPasskey(undefined, false));
      if (created) {
        toast.success(t('settings:security.passkeys.registeredToast', { name: created.name }));
        await qc.invalidateQueries({ queryKey: ['auth', 'passkeys'] });
        await qc.invalidateQueries({ queryKey: ['auth', 'me'] });
      }
    } catch (err) {
      const name = err && typeof err === 'object' && 'name' in err ? String((err as { name?: unknown }).name) : '';
      if (name === 'InvalidStateError') {
        onError(t('settings:security.passkeys.alreadyExistsError'));
      } else {
        onError(err instanceof Error ? err.message : t('settings:security.passkeys.registerFailed'));
      }
    } finally {
      setRegistering(false);
    }
  };

  const handleSaveRename = async (pk: PasskeyRecord) => {
    const trimmed = editingName.trim();
    if (!trimmed) return;
    setSavingRename(true);
    try {
      await renamePasskey(pk.id, trimmed);
      toast.success(t('settings:security.passkeys.renamedToast'));
      setEditingId(null);
      setEditingName('');
      await qc.invalidateQueries({ queryKey: ['auth', 'passkeys'] });
    } catch (err) {
      onError(err instanceof Error ? err.message : t('common:errors.BAD_REQUEST'));
    } finally {
      setSavingRename(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!confirmDelete) return;
    const pk = confirmDelete;
    setDeletingId(pk.id);
    try {
      const res = await runWithStepUp(() => deletePasskey(pk.id));
      if (res !== undefined) {
        setConfirmDelete(null);
        toast.success(t('settings:security.passkeys.deletedToast'));
        await qc.invalidateQueries({ queryKey: ['auth', 'passkeys'] });
        await qc.invalidateQueries({ queryKey: ['auth', 'me'] });
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : t('common:errors.INTERNAL_ERROR'));
    } finally {
      setDeletingId(null);
    }
  };

  const items = passkeysQuery.data?.passkeys ?? [];

  return (
    <Surface variant="secondary" className="space-y-3 rounded-2xl p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2.5">
          <Fingerprint className="size-4 text-accent" />
          <div>
            <div className="font-semibold text-foreground">{t('settings:security.passkeys.title')}</div>
            <div className="text-muted">{t('settings:security.passkeys.desc')}</div>
          </div>
        </div>
        {canCreate && (
          <Button
            size="sm"
            variant="primary"
            isPending={registering}
            onPress={() => void handleRegister()}
          >
            {registering ? <Spinner size="sm" color="current" /> : <Key className="size-3.5" />}
            {t('settings:security.passkeys.addButton')}
          </Button>
        )}
      </div>

      {!canCreate && (
        <p className="rounded-xl border border-border/70 bg-surface px-3 py-2 text-[11px] text-muted">
          {t('settings:security.passkeys.unsupportedHint')}
        </p>
      )}

      {passkeysQuery.isLoading ? (
        <div className="flex items-center gap-2 py-2 text-muted">
          <Spinner size="sm" />
          <span>{t('common:loading')}</span>
        </div>
      ) : passkeysQuery.isError ? (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content className="flex flex-wrap items-center justify-between gap-2">
            <Alert.Description className="text-xs">
              {t('settings:security.passkeyLoadError', {
                defaultValue: 'Failed to load passkeys. Please try again.',
              })}
            </Alert.Description>
            <Button size="sm" variant="secondary" onPress={() => void passkeysQuery.refetch()}>
              {t('common:refresh')}
            </Button>
          </Alert.Content>
        </Alert>
      ) : items.length === 0 ? (
        <div className="rounded-xl border border-dashed border-border/70 bg-surface/60 px-3 py-3 text-center text-[11px] text-muted">
          {t('settings:security.passkeys.empty')}
        </div>
      ) : (
        <div className="space-y-2">
          {items.map((pk) => {
            const isEditing = editingId === pk.id;
            return (
              <div
                key={pk.id}
                className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3 py-2.5"
              >
                <div className="min-w-0 flex-1 space-y-1">
                  {isEditing ? (
                    <div className="flex items-center gap-2">
                      <TextField
                        aria-label={t('settings:security.passkeys.renamePlaceholder')}
                        value={editingName}
                        onChange={setEditingName}
                        className="max-w-xs flex-1"
                      >
                        <Input
                          variant="primary"
                          autoFocus
                          maxLength={64}
                          placeholder={t('settings:security.passkeys.renamePlaceholder')}
                          onKeyDown={(e) => {
                            if (e.key === 'Escape') {
                              e.preventDefault();
                              setEditingId(null);
                              setEditingName('');
                              return;
                            }
                            if (isPlainEnterSubmit(e)) {
                              e.preventDefault();
                              void handleSaveRename(pk);
                            }
                          }}
                        />
                      </TextField>
                      <Button
                        size="sm"
                        variant="primary"
                        isPending={savingRename}
                        isDisabled={!editingName.trim()}
                        onPress={() => void handleSaveRename(pk)}
                      >
                        {t('common:save')}
                      </Button>
                      <Button
                        size="sm"
                        variant="secondary"
                        onPress={() => {
                          setEditingId(null);
                          setEditingName('');
                        }}
                      >
                        {t('common:cancel')}
                      </Button>
                    </div>
                  ) : (
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="truncate font-medium text-foreground">{pk.name}</span>
                      {pk.provider_name && pk.provider_name !== pk.name && (
                        <Chip size="sm" variant="soft" color="default">
                          {pk.provider_name}
                        </Chip>
                      )}
                      {pk.backup_state && (
                        <Chip size="sm" variant="soft" color="success">
                          {t('settings:security.passkeys.syncedBadge')}
                        </Chip>
                      )}
                      {pk.clone_warning && (
                        <Chip size="sm" variant="soft" color="warning">
                          {t('settings:security.passkeyCloneWarning', {
                            defaultValue: 'Possible clone detected',
                          })}
                        </Chip>
                      )}
                    </div>
                  )}
                  <div className="flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] text-muted">
                    <span>
                      {t('settings:security.passkeys.createdAt', {
                        date: formatLocaleDateTime(pk.created_at),
                      })}
                    </span>
                    {pk.last_used_at && (
                      <span>
                        {t('settings:security.passkeys.lastUsedAt', {
                          date: formatLocaleDateTime(pk.last_used_at),
                        })}
                      </span>
                    )}
                  </div>
                </div>

                {!isEditing && (
                  <div className="flex shrink-0 items-center gap-1">
                    <Button
                      size="sm"
                      variant="ghost"
                      isIconOnly
                      aria-label={t('settings:security.passkeys.renameAria')}
                      onPress={() => {
                        setEditingId(pk.id);
                        setEditingName(pk.name);
                      }}
                    >
                      <Pencil className="size-3.5" />
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      isIconOnly
                      isDisabled={deletingId === pk.id}
                      aria-label={t('settings:security.passkeys.deleteAria')}
                      onPress={() => setConfirmDelete(pk)}
                    >
                      <TrashBin className="size-3.5 text-danger" />
                    </Button>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      <AlertDialog.Backdrop
        isOpen={!!confirmDelete}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !deletingId) setConfirmDelete(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>
                {t('settings:security.passkeyDeleteConfirmTitle', {
                  defaultValue: 'Remove passkey?',
                })}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {confirmDelete &&
                t('settings:security.passkeyDeleteConfirmDesc', {
                  name: confirmDelete.name,
                  defaultValue:
                    'Remove "{{name}}" from your account? You will no longer be able to use it to sign in or verify sensitive actions.',
                })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={Boolean(deletingId)}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={Boolean(deletingId)}
                onPress={() => void handleConfirmDelete()}
              >
                {t('common:delete')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </Surface>
  );
}
