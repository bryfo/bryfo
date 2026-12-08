import { useState } from 'react';
import { useNavigate } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Copy, CreditCard, Plus, ShieldCheck, ShieldExclamation } from '@gravity-ui/icons';
import {
  Alert,
  AlertDialog,
  Button,
  Checkbox,
  Chip,
  Input,
  Label as HeroLabel,
  ListBox,
  Select,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import { api, apiRequest, getStepUpToken } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { APIToken, APITokenScope, MailAccount } from '@/lib/api/types';
import { formatLocaleDateTime } from '@/shared/i18n';
import { summarizeUserAgent, useInlineStepUp } from './SecuritySettingsPanel';

interface ExtendedAPIToken extends APIToken {
  created_ip?: string;
  last_used_ip?: string;
  last_used_ua?: string;
}

interface MCPTokensResponse {
  tokens: ExtendedAPIToken[];
  allow_mcp?: boolean;
  billing_enabled?: boolean;
}

interface McpSettingsPanelProps {
  accounts: MailAccount[];
  onError: (msg: string | null) => void;
  onCloseModal: () => void;
  onOpenMCPApprovals: () => void;
}

export function McpSettingsPanel({
  accounts,
  onError,
  onCloseModal,
  onOpenMCPApprovals,
}: McpSettingsPanelProps) {
  const { t } = useTranslation(['settings', 'common']);
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { runWithStepUp, stepUpElement } = useInlineStepUp();

  const [tokenName, setTokenName] = useState('');
  const [tokenScope, setTokenScope] = useState<APITokenScope>('confirm_write');
  const [tokenAccounts, setTokenAccounts] = useState<string[]>([]);
  const [tokenDays, setTokenDays] = useState('90');
  const [applyPrivacyFilter, setApplyPrivacyFilter] = useState(true);
  const [createdToken, setCreatedToken] = useState<string | null>(null);
  const [creatingToken, setCreatingToken] = useState(false);
  const [updatingTokenId, setUpdatingTokenId] = useState<string | null>(null);
  const [confirmRevoke, setConfirmRevoke] = useState<{ id: string; name: string } | null>(null);
  const [revoking, setRevoking] = useState(false);

  const tokensQuery = useQuery({
    queryKey: ['mcp', 'tokens'],
    queryFn: () => apiRequest<MCPTokensResponse>('/mcp/tokens'),
  });

  const mcpLocked =
    Boolean(tokensQuery.data?.billing_enabled) && tokensQuery.data?.allow_mcp === false;

  async function copyText(label: string, text: string) {
    await navigator.clipboard.writeText(text);
    toast.success(`${t('common:copied')}${label}`);
  }

  async function handleCreateToken() {
    if (!tokenName.trim() || mcpLocked) return;
    onError(null);
    setCreatingToken(true);
    try {
      const res = await runWithStepUp(() => {
        const stepUp = getStepUpToken();
        return apiRequest<{ token: string; record: ExtendedAPIToken }>('/mcp/tokens', {
          method: 'POST',
          headers: stepUp ? { 'X-Bryfo-Step-Up': stepUp } : undefined,
          body: JSON.stringify({
            name: tokenName.trim(),
            scope: tokenScope,
            allowed_account_ids: tokenAccounts.length > 0 ? tokenAccounts : undefined,
            apply_privacy_filter: applyPrivacyFilter,
            expires_in_days: Number(tokenDays) || 0,
          }),
        });
      });
      if (!res) return;
      setCreatedToken(res.token);
      setTokenName('');
      await qc.invalidateQueries({ queryKey: ['mcp', 'tokens'] });
      toast.success(t('settings:mcp.tokenIssued'));
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:mcp.tokenIssueFailed');
      onError(msg);
      showErrorToast(err, msg);
    } finally {
      setCreatingToken(false);
    }
  }

  async function handleRevokeConfirmed() {
    if (!confirmRevoke) return;
    setRevoking(true);
    onError(null);
    try {
      await api.revokeAPIToken(confirmRevoke.id);
      setConfirmRevoke(null);
      await qc.invalidateQueries({ queryKey: ['mcp', 'tokens'] });
      toast.success(t('settings:mcp.revokedToast'));
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:mcp.revokeFailed');
      onError(msg);
      showErrorToast(err, msg);
    } finally {
      setRevoking(false);
    }
  }

  async function handleToggleTokenPrivacy(tokenId: string, nextValue: boolean) {
    setUpdatingTokenId(tokenId);
    onError(null);
    try {
      const res = await runWithStepUp(() => {
        const stepUp = getStepUpToken();
        return apiRequest<{ ok: boolean }>(`/mcp/tokens/${encodeURIComponent(tokenId)}`, {
          method: 'PATCH',
          headers: stepUp ? { 'X-Bryfo-Step-Up': stepUp } : undefined,
          body: JSON.stringify({ apply_privacy_filter: nextValue }),
        });
      });
      if (!res) return;
      await qc.invalidateQueries({ queryKey: ['mcp', 'tokens'] });
      toast.success(t('settings:mcp.privacyUpdated'));
    } catch (err) {
      const msg = err instanceof Error ? err.message : t('settings:mcp.privacyUpdateFailed');
      onError(msg);
      showErrorToast(err, msg);
    } finally {
      setUpdatingTokenId(null);
    }
  }

  const mcpSnippet = JSON.stringify(
    {
      mcpServers: {
        bryfo: {
          url: `${window.location.origin}/mcp`,
          headers: {
            Authorization: `Bearer ${createdToken || '<YOUR_BRYFO_TOKEN>'}`,
          },
        },
      },
    },
    null,
    2,
  );

  return (
    <div className="space-y-4 text-xs">
      {stepUpElement}

      {mcpLocked && (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content className="flex w-full flex-wrap items-center justify-between gap-3">
            <div className="space-y-0.5">
              <Alert.Title className="text-xs font-semibold">
                {t('settings:mcp.planLockedTitle')}
              </Alert.Title>
              <Alert.Description className="text-xs">
                {t('settings:mcp.planLockedDesc')}
              </Alert.Description>
            </div>
            <Button
              size="sm"
              variant="primary"
              onPress={() => {
                onCloseModal();
                navigate('/billing');
              }}
            >
              <CreditCard className="size-3.5" />
              {t('settings:mcp.upgradePlanButton')}
            </Button>
          </Alert.Content>
        </Alert>
      )}

      <Surface variant="secondary" className="divide-y divide-border/45 rounded-2xl !border-0 px-4">
        <div className="flex flex-wrap items-center justify-between gap-2 py-3.5">
          <div>
            <div className="font-semibold text-foreground">{t('settings:mcp.endpointTitle')}</div>
            <div className="mt-0.5 font-mono text-[11px] text-accent">{window.location.origin}/mcp</div>
          </div>
          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              onCloseModal();
              onOpenMCPApprovals();
            }}
          >
            <ShieldExclamation className="size-3.5 text-warning" />
            {t('settings:mcp.viewApprovals')}
          </Button>
        </div>

        <div className="space-y-3 py-4">
        <div className="font-semibold text-foreground">{t('settings:mcp.issueTokenTitle')}</div>
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
          <TextField isDisabled={mcpLocked} value={tokenName} onChange={setTokenName}>
            <HeroLabel className="text-xs">{t('settings:mcp.tokenNameLabel')}</HeroLabel>
            <Input placeholder={t('settings:mcp.tokenNamePlaceholder')} variant="primary" />
          </TextField>
          <Select
            isDisabled={mcpLocked}
            variant="primary"
            value={tokenScope}
            onChange={(k) => {
              if (k != null && !Array.isArray(k)) setTokenScope(String(k) as APITokenScope);
            }}
          >
            <HeroLabel className="text-xs">{t('settings:mcp.scopeLabel')}</HeroLabel>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                <ListBox.Item id="confirm_write" textValue={t('settings:mcp.scopes.confirm_writeText')}>
                  <HeroLabel>{t('settings:mcp.scopes.confirm_write')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="draft_only" textValue={t('settings:mcp.scopes.draft_onlyText')}>
                  <HeroLabel>{t('settings:mcp.scopes.draft_only')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="read_only" textValue={t('settings:mcp.scopes.read_onlyText')}>
                  <HeroLabel>{t('settings:mcp.scopes.read_only')}</HeroLabel>
                </ListBox.Item>
                <ListBox.Item id="full" textValue={t('settings:mcp.scopes.fullText')}>
                  <HeroLabel>{t('settings:mcp.scopes.full')}</HeroLabel>
                </ListBox.Item>
              </ListBox>
            </Select.Popover>
          </Select>
          <TextField isDisabled={mcpLocked} value={tokenDays} onChange={setTokenDays}>
            <HeroLabel className="text-xs">{t('settings:mcp.expiresDaysLabel')}</HeroLabel>
            <Input className="font-mono" variant="primary" />
          </TextField>
        </div>

        <div className="flex items-center justify-between gap-3 rounded-xl bg-surface p-3">
          <div className="min-w-0">
            <div className="flex items-center gap-1.5 font-medium text-foreground">
              <ShieldCheck className="size-3.5 text-accent" />
              <span>{t('settings:mcp.applyPrivacyCreateLabel')}</span>
            </div>
            <div className="mt-0.5 text-[11px] text-muted">
              {t('settings:mcp.applyPrivacyCreateDesc')}
            </div>
          </div>
          <Switch
            size="sm"
            aria-label={t('settings:mcp.applyPrivacyCreateLabel')}
            isDisabled={mcpLocked}
            isSelected={applyPrivacyFilter}
            onChange={setApplyPrivacyFilter}
          >
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
            </Switch.Content>
          </Switch>
        </div>

        {accounts.length > 0 && (
          <div>
            <div className="mb-1.5 text-muted">{t('settings:mcp.allowedAccountsHint')}</div>
            <div className="flex flex-wrap gap-2">
              {accounts.map((acc) => {
                const checked = tokenAccounts.includes(acc.id);
                return (
                  <Checkbox
                    key={acc.id}
                    isDisabled={mcpLocked}
                    isSelected={checked}
                    onChange={(sel) =>
                      setTokenAccounts((prev) =>
                        sel ? [...prev, acc.id] : prev.filter((id) => id !== acc.id),
                      )
                    }
                  >
                    <Checkbox.Content className="rounded-xl bg-surface px-2.5 py-1.5 text-xs">
                      <Checkbox.Control>
                        <Checkbox.Indicator />
                      </Checkbox.Control>
                      <span>{acc.email}</span>
                    </Checkbox.Content>
                  </Checkbox>
                );
              })}
            </div>
          </div>
        )}

        <div className="flex justify-end">
          <Button
            size="sm"
            variant="primary"
            isPending={creatingToken}
            isDisabled={mcpLocked || !tokenName.trim() || creatingToken}
            onPress={() => void handleCreateToken()}
          >
            {creatingToken ? <Spinner size="sm" color="current" /> : <Plus className="size-3.5" />}
            {t('settings:mcp.generateButton')}
          </Button>
        </div>
        </div>

        {createdToken && (
          <div className="py-3.5">
            <Alert status="success">
              <Alert.Indicator />
              <Alert.Content className="w-full space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <Alert.Title>{t('settings:mcp.createdAlertTitle')}</Alert.Title>
                  <Button
                    size="sm"
                    variant="secondary"
                    onPress={() => void copyText(t('settings:mcp.copyTokenLabel'), createdToken)}
                  >
                    <Copy className="size-3.5" />
                    {t('common:copy')}
                  </Button>
                </div>
                <div className="break-all rounded-xl bg-background/80 p-2 font-mono text-[11px] text-foreground">
                  {createdToken}
                </div>
              </Alert.Content>
            </Alert>
          </div>
        )}

        <div className="space-y-2 py-3.5">
          <div className="flex items-center justify-between text-muted">
            <span>{t('settings:mcp.snippetTitle')}</span>
            <Button
              size="sm"
              variant="ghost"
              onPress={() => void copyText(t('settings:mcp.copyJsonLabel'), mcpSnippet)}
            >
              <Copy className="size-3.5" />
              {t('settings:mcp.copyJsonButton')}
            </Button>
          </div>
          <pre className="overflow-x-auto rounded-xl bg-background/80 p-3 font-mono text-[11px] text-foreground">
            {mcpSnippet}
          </pre>
        </div>
      </Surface>

      <div className="space-y-1.5">
        {(tokensQuery.data?.tokens ?? []).map((tok) => {
          const privacyOn = tok.apply_privacy_filter ?? true;
          return (
            <Surface
              key={tok.id}
              variant="secondary"
              className="flex flex-wrap items-center justify-between gap-3 rounded-xl !border-0 px-3.5 py-2.5"
            >
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium text-foreground">{tok.name}</span>
                  <span className="font-mono text-[11px] text-muted">{tok.token_prefix}…</span>
                  <Chip size="sm" color="accent" variant="soft">
                    {tok.scope}
                  </Chip>
                  <Chip size="sm" color={privacyOn ? 'success' : 'default'} variant="soft">
                    {privacyOn ? t('settings:mcp.privacyBadgeOn') : t('settings:mcp.privacyBadgeOff')}
                  </Chip>
                </div>
                <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-muted">
                  <span>
                    {t('settings:mcp.createdAt', { time: formatLocaleDateTime(tok.created_at) })}
                  </span>
                  {tok.last_used_at && (
                    <span>
                      · {t('settings:mcp.lastUsedAt', { time: formatLocaleDateTime(tok.last_used_at) })}
                    </span>
                  )}
                  {(tok.last_used_ip || tok.created_ip) && (
                    <span className="font-mono">
                      ·{' '}
                      {tok.last_used_ip
                        ? t('settings:mcp.lastUsedIp', { ip: tok.last_used_ip })
                        : t('settings:mcp.createdIp', { ip: tok.created_ip })}
                    </span>
                  )}
                  {tok.last_used_ua && (
                    <span title={tok.last_used_ua}>
                      ·{' '}
                      {t('settings:mcp.lastUsedUa', {
                        ua: summarizeUserAgent(tok.last_used_ua, tok.last_used_ua),
                      })}
                    </span>
                  )}
                </div>
              </div>
              {tok.revoked_at ? (
                <Chip size="sm" color="danger" variant="soft">
                  {t('settings:mcp.revokedChip')}
                </Chip>
              ) : (
                <div className="flex items-center gap-3">
                  <Switch
                    size="sm"
                    aria-label={t('settings:mcp.privacyToggleAria', { name: tok.name })}
                    isDisabled={updatingTokenId === tok.id}
                    isSelected={privacyOn}
                    onChange={(next) => void handleToggleTokenPrivacy(tok.id, next)}
                  >
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                      <HeroLabel className="text-[11px] text-muted">
                        {t('settings:mcp.privacyToggleLabel')}
                      </HeroLabel>
                    </Switch.Content>
                  </Switch>

                  <Button
                    size="sm"
                    variant="danger-soft"
                    onPress={() => setConfirmRevoke({ id: tok.id, name: tok.name })}
                  >
                    {t('settings:mcp.revokeButton')}
                  </Button>
                </div>
              )}
            </Surface>
          );
        })}
      </div>

      <AlertDialog.Backdrop
        isOpen={!!confirmRevoke}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open && !revoking) setConfirmRevoke(null);
        }}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>{t('settings:mcp.revokeTitle')}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs text-muted">
              {confirmRevoke && t('settings:mcp.revokeDesc', { name: confirmRevoke.name })}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={revoking}>
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={revoking}
                onPress={() => void handleRevokeConfirmed()}
              >
                {t('settings:mcp.revokeButton')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}
