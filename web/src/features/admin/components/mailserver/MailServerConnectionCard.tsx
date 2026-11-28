import { useEffect, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CircleCheck, CircleXmark, FloppyDisk, PlugConnection } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Chip,
  Input,
  Label,
  ListBox,
  Select,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from '@heroui/react';
import { showErrorToast } from '@/lib/api/errorFeedback';
import {
  mailserverApi,
  type ConnectionCheck,
  type MailServerConfigInput,
  type MailServerConfigResponse,
} from '@/shared/api/mailserver';
import { useStepUp } from '../../StepUpContext';

interface MailServerConnectionCardProps {
  configData: MailServerConfigResponse | undefined;
  onSaved: () => void;
}

export function MailServerConnectionCard({ configData, onSaved }: MailServerConnectionCardProps) {
  const { t } = useTranslation(['admin', 'common']);
  const { runWithStepUp } = useStepUp();

  const isCloud = configData?.capabilities.mode === 'cloud';

  const [enabled, setEnabled] = useState(false);
  const [providerKind, setProviderKind] = useState<'sidecar' | 'external'>('sidecar');
  const [publicHostname, setPublicHostname] = useState('');
  const [publicIPv4, setPublicIPv4] = useState('');
  const [publicIPv6, setPublicIPv6] = useState('');
  const [jmapBaseURL, setJmapBaseURL] = useState('http://stalwart:8080');
  const [jmapAuth, setJmapAuth] = useState<'basic' | 'bearer'>('basic');
  const [adminUsername, setAdminUsername] = useState('admin');
  const [adminSecret, setAdminSecret] = useState('');

  const [imapHost, setImapHost] = useState('stalwart');
  const [imapPort, setImapPort] = useState('993');
  const [imapSec, setImapSec] = useState<'tls' | 'starttls' | 'none'>('tls');
  const [imapSNI, setImapSNI] = useState('');

  const [smtpHost, setSmtpHost] = useState('stalwart');
  const [smtpPort, setSmtpPort] = useState('465');
  const [smtpSec, setSmtpSec] = useState<'tls' | 'starttls' | 'none'>('tls');
  const [smtpSNI, setSmtpSNI] = useState('');

  const [enableExternalClient, setEnableExternalClient] = useState(false);
  const [extImapHost, setExtImapHost] = useState('');
  const [extImapPort, setExtImapPort] = useState('993');
  const [extImapSec, setExtImapSec] = useState<'tls' | 'starttls'>('tls');
  const [extSmtpHost, setExtSmtpHost] = useState('');
  const [extSmtpPort, setExtSmtpPort] = useState('465');
  const [extSmtpSec, setExtSmtpSec] = useState<'tls' | 'starttls'>('tls');

  const [checks, setChecks] = useState<ConnectionCheck[] | null>(null);

  useEffect(() => {
    const cfg = configData?.config;
    if (!cfg) return;
    setEnabled(cfg.enabled);
    setProviderKind(cfg.provider_kind);
    setPublicHostname(cfg.public_hostname);
    setPublicIPv4(cfg.public_ipv4 ?? '');
    setPublicIPv6(cfg.public_ipv6 ?? '');
    setJmapBaseURL(cfg.jmap_base_url);
    setJmapAuth(cfg.jmap_auth);
    setAdminUsername(cfg.admin_username ?? '');
    setAdminSecret('');
    setImapHost(cfg.internal_imap.host);
    setImapPort(String(cfg.internal_imap.port));
    setImapSec(cfg.internal_imap.security);
    setImapSNI(cfg.internal_imap.tls_server_name ?? '');
    setSmtpHost(cfg.internal_smtp.host);
    setSmtpPort(String(cfg.internal_smtp.port));
    setSmtpSec(cfg.internal_smtp.security);
    setSmtpSNI(cfg.internal_smtp.tls_server_name ?? '');
    if (!isCloud && cfg.external_client) {
      setEnableExternalClient(true);
      setExtImapHost(cfg.external_client.imap.host);
      setExtImapPort(String(cfg.external_client.imap.port));
      setExtImapSec(cfg.external_client.imap.security === 'starttls' ? 'starttls' : 'tls');
      setExtSmtpHost(cfg.external_client.smtp.host);
      setExtSmtpPort(String(cfg.external_client.smtp.port));
      setExtSmtpSec(cfg.external_client.smtp.security === 'starttls' ? 'starttls' : 'tls');
    } else {
      setEnableExternalClient(false);
    }
  }, [configData, isCloud]);

  function buildPayload(): MailServerConfigInput {
    const trimmedHost = publicHostname.trim();
    return {
      enabled,
      provider_kind: providerKind,
      public_hostname: trimmedHost,
      public_ipv4: publicIPv4.trim() || undefined,
      public_ipv6: publicIPv6.trim() || undefined,
      jmap_base_url: jmapBaseURL.trim(),
      jmap_auth: jmapAuth,
      admin_username: jmapAuth === 'basic' ? adminUsername.trim() : null,
      internal_imap: {
        host: imapHost.trim(),
        port: Number(imapPort) || 993,
        security: imapSec,
        tls_server_name: imapSNI.trim() || undefined,
      },
      internal_smtp: {
        host: smtpHost.trim(),
        port: Number(smtpPort) || 465,
        security: smtpSec,
        tls_server_name: smtpSNI.trim() || undefined,
      },
      external_client:
        !isCloud && enableExternalClient
          ? {
              imap: {
                host: extImapHost.trim() || trimmedHost,
                port: Number(extImapPort) || 993,
                security: extImapSec,
              },
              smtp: {
                host: extSmtpHost.trim() || trimmedHost,
                port: Number(extSmtpPort) || 465,
                security: extSmtpSec,
              },
            }
          : null,
      admin_secret: adminSecret.trim() ? adminSecret.trim() : undefined,
    };
  }

  const saveMut = useMutation({
    mutationFn: () => runWithStepUp(() => mailserverApi.adminSaveConfig(buildPayload())),
    onSuccess: (res) => {
      if (!res) return;
      setAdminSecret('');
      toast.success(t('admin:mailserver.config.savedToast'));
      onSaved();
    },
    onError: (err: Error) => showErrorToast(err),
  });

  const testMut = useMutation({
    mutationFn: () => runWithStepUp(() => mailserverApi.adminTestConnection(buildPayload())),
    onSuccess: (res) => {
      if (!res) return;
      setChecks(res.checks);
      const allPass = res.checks.every((c) => c.status === 'pass');
      if (allPass) {
        toast.success(t('admin:mailserver.config.testAllPassed'));
      } else {
        toast.warning(t('admin:mailserver.config.testPartialFailed'));
      }
    },
    onError: (err: Error) => showErrorToast(err),
  });

  return (
    <Surface variant="secondary" className="space-y-5 rounded-2xl border border-border p-4 sm:p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="space-y-1">
          <h2 className="text-base font-semibold text-foreground">{t('admin:mailserver.config.title')}</h2>
          <p className="text-xs text-muted">{t('admin:mailserver.config.subtitle')}</p>
        </div>
        <Switch size="sm" isSelected={enabled} onChange={setEnabled}>
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
            <Label className="text-xs font-medium">{t('admin:mailserver.config.enableToggle')}</Label>
          </Switch.Content>
        </Switch>
      </div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <Select
          variant="primary"
          value={providerKind}
          onChange={(k) => {
            const next = String(k) === 'external' ? 'external' : 'sidecar';
            setProviderKind(next);
            if (next === 'sidecar' && !jmapBaseURL) {
              setJmapBaseURL('http://stalwart:8080');
            }
          }}
        >
          <Label className="text-xs">{t('admin:mailserver.config.providerKind')}</Label>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id="sidecar" textValue={t('admin:mailserver.config.providerSidecar')}>
                <Label>{t('admin:mailserver.config.providerSidecar')}</Label>
              </ListBox.Item>
              <ListBox.Item id="external" textValue={t('admin:mailserver.config.providerExternal')}>
                <Label>{t('admin:mailserver.config.providerExternal')}</Label>
              </ListBox.Item>
            </ListBox>
          </Select.Popover>
        </Select>

        <TextField isRequired value={publicHostname} onChange={setPublicHostname}>
          <Label className="text-xs">{t('admin:mailserver.config.publicHostname')}</Label>
          <Input variant="primary" placeholder="mx.example.com" className="font-mono text-xs" />
        </TextField>

        <TextField value={publicIPv4} onChange={setPublicIPv4}>
          <Label className="text-xs">{t('admin:mailserver.config.publicIPv4')}</Label>
          <Input variant="primary" placeholder="203.0.113.10" className="font-mono text-xs" />
        </TextField>

        <TextField value={publicIPv6} onChange={setPublicIPv6}>
          <Label className="text-xs">{t('admin:mailserver.config.publicIPv6')}</Label>
          <Input variant="primary" placeholder="2001:db8::1" className="font-mono text-xs" />
        </TextField>

        <TextField isRequired className="sm:col-span-2" value={jmapBaseURL} onChange={setJmapBaseURL}>
          <Label className="text-xs">{t('admin:mailserver.config.jmapBaseUrl')}</Label>
          <Input
            variant="primary"
            placeholder={providerKind === 'sidecar' ? 'http://stalwart:8080' : 'https://mx.example.com'}
            className="font-mono text-xs"
          />
        </TextField>

        <Select
          variant="primary"
          value={jmapAuth}
          onChange={(k) => setJmapAuth(String(k) === 'bearer' ? 'bearer' : 'basic')}
        >
          <Label className="text-xs">{t('admin:mailserver.config.jmapAuth')}</Label>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id="basic" textValue="HTTP Basic">
                <Label>HTTP Basic</Label>
              </ListBox.Item>
              <ListBox.Item id="bearer" textValue="Bearer API Key">
                <Label>Bearer API Key</Label>
              </ListBox.Item>
            </ListBox>
          </Select.Popover>
        </Select>

        {jmapAuth === 'basic' && (
          <TextField isRequired value={adminUsername} onChange={setAdminUsername}>
            <Label className="text-xs">{t('admin:mailserver.config.adminUsername')}</Label>
            <Input variant="primary" placeholder="admin" className="font-mono text-xs" />
          </TextField>
        )}

        <TextField
          type="password"
          className={jmapAuth === 'bearer' ? 'sm:col-span-2' : ''}
          value={adminSecret}
          onChange={setAdminSecret}
        >
          <Label className="text-xs">{t('admin:mailserver.config.adminSecret')}</Label>
          <Input
            variant="primary"
            className="font-mono text-xs"
            placeholder={
              configData?.admin_secret_set
                ? t('admin:mailserver.config.secretSavedPlaceholder')
                : t('admin:mailserver.config.secretRequiredPlaceholder')
            }
          />
        </TextField>
      </div>

      {/* Internal IMAP & SMTP endpoints */}
      <div className="grid grid-cols-1 gap-3 border-t border-border pt-4 lg:grid-cols-2">
        <div className="space-y-2.5 rounded-xl border border-border/70 bg-surface p-3">
          <div className="text-xs font-semibold text-foreground">{t('admin:mailserver.config.internalImapTitle')}</div>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            <TextField className="col-span-2" value={imapHost} onChange={setImapHost}>
              <Label className="text-[11px]">{t('admin:mailserver.config.host')}</Label>
              <Input variant="secondary" className="font-mono text-xs" />
            </TextField>
            <TextField value={imapPort} onChange={setImapPort}>
              <Label className="text-[11px]">{t('admin:mailserver.config.port')}</Label>
              <Input variant="secondary" className="font-mono text-xs" />
            </TextField>
            <Select
              variant="secondary"
              value={imapSec}
              onChange={(k) => setImapSec(String(k) === 'starttls' ? 'starttls' : 'tls')}
            >
              <Label className="text-[11px]">{t('admin:mailserver.config.security')}</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="tls" textValue="TLS"><Label>TLS</Label></ListBox.Item>
                  <ListBox.Item id="starttls" textValue="STARTTLS"><Label>STARTTLS</Label></ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>
            <TextField className="col-span-2 sm:col-span-4" value={imapSNI} onChange={setImapSNI}>
              <Label className="text-[11px]">{t('admin:mailserver.config.tlsServerName')}</Label>
              <Input variant="secondary" placeholder={publicHostname || 'mx.example.com'} className="font-mono text-xs" />
            </TextField>
          </div>
        </div>

        <div className="space-y-2.5 rounded-xl border border-border/70 bg-surface p-3">
          <div className="text-xs font-semibold text-foreground">{t('admin:mailserver.config.internalSmtpTitle')}</div>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            <TextField className="col-span-2" value={smtpHost} onChange={setSmtpHost}>
              <Label className="text-[11px]">{t('admin:mailserver.config.host')}</Label>
              <Input variant="secondary" className="font-mono text-xs" />
            </TextField>
            <TextField value={smtpPort} onChange={setSmtpPort}>
              <Label className="text-[11px]">{t('admin:mailserver.config.port')}</Label>
              <Input variant="secondary" className="font-mono text-xs" />
            </TextField>
            <Select
              variant="secondary"
              value={smtpSec}
              onChange={(k) => setSmtpSec(String(k) === 'starttls' ? 'starttls' : 'tls')}
            >
              <Label className="text-[11px]">{t('admin:mailserver.config.security')}</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="tls" textValue="TLS"><Label>TLS</Label></ListBox.Item>
                  <ListBox.Item id="starttls" textValue="STARTTLS"><Label>STARTTLS</Label></ListBox.Item>
                </ListBox>
              </Select.Popover>
            </Select>
            <TextField className="col-span-2 sm:col-span-4" value={smtpSNI} onChange={setSmtpSNI}>
              <Label className="text-[11px]">{t('admin:mailserver.config.tlsServerName')}</Label>
              <Input variant="secondary" placeholder={publicHostname || 'mx.example.com'} className="font-mono text-xs" />
            </TextField>
          </div>
        </div>
      </div>

      {/* External IMAP/SMTP Client Access (self_hosted only) */}
      <div className="border-t border-border pt-4 space-y-3">
        {isCloud ? (
          <Alert status="accent">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title className="text-xs">{t('admin:mailserver.config.cloudExternalDisabledTitle')}</Alert.Title>
              <Alert.Description className="text-xs">
                {t('admin:mailserver.config.cloudExternalDisabledDesc')}
              </Alert.Description>
            </Alert.Content>
          </Alert>
        ) : (
          <>
            <Switch size="sm" isSelected={enableExternalClient} onChange={setEnableExternalClient}>
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
                <Label className="text-xs font-medium">{t('admin:mailserver.config.externalClientToggle')}</Label>
              </Switch.Content>
            </Switch>
            {enableExternalClient && (
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="grid grid-cols-2 gap-2 rounded-xl border border-border/70 bg-surface p-3 sm:grid-cols-4">
                  <TextField className="col-span-2" value={extImapHost} onChange={setExtImapHost}>
                    <Label className="text-[11px]">{t('admin:mailserver.config.extImapHost')}</Label>
                    <Input variant="secondary" placeholder={publicHostname || 'mx.example.com'} className="font-mono text-xs" />
                  </TextField>
                  <TextField value={extImapPort} onChange={setExtImapPort}>
                    <Label className="text-[11px]">{t('admin:mailserver.config.port')}</Label>
                    <Input variant="secondary" className="font-mono text-xs" />
                  </TextField>
                  <Select
                    variant="secondary"
                    value={extImapSec}
                    onChange={(k) => {
                      const v = String(k);
                      setExtImapSec(v === 'starttls' ? 'starttls' : 'tls');
                    }}
                  >
                    <Label className="text-[11px]">{t('admin:mailserver.config.security')}</Label>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        <ListBox.Item id="tls" textValue="TLS"><Label>TLS</Label></ListBox.Item>
                        <ListBox.Item id="starttls" textValue="STARTTLS"><Label>STARTTLS</Label></ListBox.Item>
                      </ListBox>
                    </Select.Popover>
                  </Select>
                </div>
                <div className="grid grid-cols-2 gap-2 rounded-xl border border-border/70 bg-surface p-3 sm:grid-cols-4">
                  <TextField className="col-span-2" value={extSmtpHost} onChange={setExtSmtpHost}>
                    <Label className="text-[11px]">{t('admin:mailserver.config.extSmtpHost')}</Label>
                    <Input variant="secondary" placeholder={publicHostname || 'mx.example.com'} className="font-mono text-xs" />
                  </TextField>
                  <TextField value={extSmtpPort} onChange={setExtSmtpPort}>
                    <Label className="text-[11px]">{t('admin:mailserver.config.port')}</Label>
                    <Input variant="secondary" className="font-mono text-xs" />
                  </TextField>
                  <Select
                    variant="secondary"
                    value={extSmtpSec}
                    onChange={(k) => {
                      const v = String(k);
                      setExtSmtpSec(v === 'starttls' ? 'starttls' : 'tls');
                    }}
                  >
                    <Label className="text-[11px]">{t('admin:mailserver.config.security')}</Label>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        <ListBox.Item id="tls" textValue="TLS"><Label>TLS</Label></ListBox.Item>
                        <ListBox.Item id="starttls" textValue="STARTTLS"><Label>STARTTLS</Label></ListBox.Item>
                      </ListBox>
                    </Select.Popover>
                  </Select>
                </div>
              </div>
            )}
          </>
        )}
      </div>

      {/* Live probe check badges */}
      {checks && (
        <div className="flex flex-wrap gap-2 rounded-xl border border-border/70 bg-surface p-3">
          {checks.map((c) => (
            <Chip
              key={c.service}
              size="sm"
              variant="soft"
              color={c.status === 'pass' ? 'success' : c.status === 'fail' ? 'danger' : 'default'}
            >
              {c.status === 'pass' ? <CircleCheck className="size-3.5" /> : <CircleXmark className="size-3.5" />}
              <span className="font-mono uppercase">{c.service}</span>
              {c.duration_ms != null && <span className="tabular-nums">({c.duration_ms}ms)</span>}
              {c.code && <span>· {c.code}</span>}
            </Chip>
          ))}
        </div>
      )}

      <div className="flex flex-wrap items-center justify-end gap-2">
        <Button
          size="sm"
          variant="secondary"
          isPending={testMut.isPending}
          isDisabled={!publicHostname.trim() || !jmapBaseURL.trim()}
          onPress={() => testMut.mutate()}
        >
          {testMut.isPending ? <Spinner size="sm" color="current" /> : <PlugConnection className="size-3.5" />}
          {t('admin:mailserver.config.testButton')}
        </Button>
        <Button
          size="sm"
          variant="primary"
          isPending={saveMut.isPending}
          isDisabled={!publicHostname.trim() || !jmapBaseURL.trim()}
          onPress={() => saveMut.mutate()}
        >
          {saveMut.isPending ? <Spinner size="sm" color="current" /> : <FloppyDisk className="size-3.5" />}
          {t('common:save')}
        </Button>
      </div>
    </Surface>
  );
}
