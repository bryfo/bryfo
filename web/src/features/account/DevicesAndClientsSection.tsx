import { useState } from 'react';
import { useNavigate } from 'react-router';
import { useTranslation } from 'react-i18next';
import { Alert } from '@heroui/react';
import { McpSettingsPanel } from '@/components/settings/McpSettingsPanel';
import { SecuritySettingsPanel } from '@/components/settings/SecuritySettingsPanel';
import type { MailAccount, User } from '@/lib/api/types';
import { AccountSectionHeader } from './components/QuotaMeter';

interface DevicesAndClientsSectionProps {
  user: User;
  accounts: MailAccount[];
  isLocalMode?: boolean;
}

export function DevicesAndClientsSection({
  user,
  accounts,
  isLocalMode = false,
}: DevicesAndClientsSectionProps) {
  const { t } = useTranslation(['settings', 'common']);
  const navigate = useNavigate();
  const [errMsg, setErrMsg] = useState<string | null>(null);

  return (
    <div className="space-y-5">
      <AccountSectionHeader
        title={
          isLocalMode
            ? t('settings:accountCenter.devices.localTitle', {
                defaultValue: 'Local MCP Integration',
              })
            : t('settings:accountCenter.devices.title')
        }
        lede={
          isLocalMode
            ? t('settings:accountCenter.devices.localLede', {
                defaultValue:
                  'Create read-only or approval-gated MCP tokens so local AI tools can safely access your mailbox.',
              })
            : t('settings:accountCenter.devices.lede')
        }
      />

      {errMsg && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{errMsg}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {!isLocalMode && (
        <>
          {/* Active Browser / PWA Sessions */}
          <SecuritySettingsPanel user={user} onError={setErrMsg} mode="sessions_only" />

          <p className="px-1 text-xs leading-relaxed text-muted">
            {t('settings:accountCenter.devices.signOutCalmNote')}
          </p>
        </>
      )}

      {/* Authorized MCP Agent Tokens */}
      <McpSettingsPanel
        accounts={accounts}
        onError={setErrMsg}
        onCloseModal={() => navigate('/mail')}
        onOpenMCPApprovals={() => navigate('/mail?mcp_approval=1')}
      />
    </div>
  );
}
