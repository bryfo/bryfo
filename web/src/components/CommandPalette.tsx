import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Autocomplete,
  Dialog,
  Header,
  Input,
  Menu,
  MenuItem,
  MenuSection,
  Modal,
  ModalOverlay,
  SearchField,
  Separator as AriaSeparator,
  useFilter,
} from 'react-aria-components';
import {
  Archive,
  ArrowsRotateRight,
  BookOpen,
  CircleQuestion,
  Clock,
  ClockArrowRotateLeft,
  Display,
  EnvelopeOpenXmark,
  FileCode,
  FileText,
  Funnel,
  Gear,
  Layers,
  Magnifier,
  Moon,
  PaperPlane,
  PencilToLine,
  Plus,
  Shield,
  ShieldCheck,
  ShieldExclamation,
  Sparkles,
  SquareExclamation,
  Star,
  Sun,
  Terminal,
  TrashBin,
  Tray,
} from '@gravity-ui/icons';
import { CloseButton, Kbd } from '@heroui/react';
import type { FolderKey, MailAccount } from '@/lib/api/types';
import type { SettingsTab } from '@/components/SettingsModal';
import { useAppTheme } from '@/lib/theme';

interface CommandPaletteProps {
  isOpen: boolean;
  accounts: MailAccount[];
  isLocalMode?: boolean;
  onOpenChange: (open: boolean) => void;
  onSelectScope: (scope: string) => void;
  onSelectFolder: (folder: FolderKey) => void;
  onCompose: () => void;
  onToggleAI: () => void;
  onOpenMCPApprovals: () => void;
  onOpenSubscriptions?: () => void;
  onAddAccount: () => void;
  onOpenSettings: (tab?: SettingsTab) => void;
  onOpenAccount?: () => void;
  onOpenShortcuts?: () => void;
}

interface CommandAction {
  id: string;
  label: string;
  hint?: string;
  icon: typeof Tray;
  run: () => void;
}

export function CommandPalette({
  isOpen,
  accounts,
  isLocalMode = false,
  onOpenChange,
  onSelectScope,
  onSelectFolder,
  onCompose,
  onToggleAI,
  onOpenMCPApprovals,
  onOpenSubscriptions,
  onAddAccount,
  onOpenSettings,
  onOpenAccount,
  onOpenShortcuts,
}: CommandPaletteProps) {
  const { t } = useTranslation(['mail', 'common']);
  const { contains } = useFilter({ sensitivity: 'base' });
  const { setTheme, setSkin } = useAppTheme();

  const sections = useMemo(
    () => [
      {
        id: 'actions',
        title: t('mail:palette.sections.actions'),
        items: [
          { id: 'compose', label: t('mail:palette.items.compose'), hint: 'C', icon: PencilToLine, run: onCompose },
          { id: 'ai', label: t('mail:palette.items.ai'), hint: '⌘J', icon: Sparkles, run: onToggleAI },
          ...(onOpenSubscriptions
            ? [
                {
                  id: 'subscriptions',
                  label: t('mail:palette.items.subscriptions'),
                  icon: EnvelopeOpenXmark,
                  run: onOpenSubscriptions,
                },
              ]
            : []),
          { id: 'mcp', label: t('mail:palette.items.mcp'), icon: ShieldExclamation, run: onOpenMCPApprovals },
          { id: 'add-acc', label: t('mail:palette.items.addAccount'), icon: Plus, run: onAddAccount },
          { id: 'settings', label: t('mail:palette.items.settings'), icon: Gear, run: () => onOpenSettings('accounts') },
          ...(onOpenShortcuts
            ? [
                {
                  id: 'shortcuts',
                  label: t('common:shortcuts.title'),
                  hint: '?',
                  icon: CircleQuestion,
                  run: onOpenShortcuts,
                },
              ]
            : []),
        ] as CommandAction[],
      },
      {
        id: 'folders',
        title: t('mail:palette.sections.folders'),
        items: [
          { id: 'scope-all', label: t('mail:palette.items.allMail'), icon: Layers, run: () => onSelectScope('all') },
          { id: 'folder-inbox', label: t('mail:folders.inbox'), icon: Tray, run: () => onSelectFolder('inbox') },
          { id: 'folder-screener', label: t('mail:folders.screener'), icon: ShieldCheck, run: () => onSelectFolder('screener') },
          { id: 'folder-feed', label: t('mail:folders.feed'), icon: BookOpen, run: () => onSelectFolder('feed') },
          { id: 'folder-digests', label: t('mail:folders.digests'), icon: Sparkles, run: () => onSelectFolder('digests') },
          { id: 'folder-snoozed', label: t('mail:folders.snoozed'), icon: Clock, run: () => onSelectFolder('snoozed') },
          { id: 'folder-awaiting', label: t('mail:folders.awaiting'), icon: ClockArrowRotateLeft, run: () => onSelectFolder('awaiting') },
          { id: 'folder-starred', label: t('mail:folders.starred'), icon: Star, run: () => onSelectFolder('starred') },
          { id: 'folder-sent', label: t('mail:folders.sent'), icon: PaperPlane, run: () => onSelectFolder('sent') },
          { id: 'folder-drafts', label: t('mail:folders.drafts'), icon: FileText, run: () => onSelectFolder('drafts') },
          { id: 'folder-archive', label: t('mail:folders.archive'), icon: Archive, run: () => onSelectFolder('archive') },
          { id: 'folder-spam', label: t('mail:folders.spam'), icon: SquareExclamation, run: () => onSelectFolder('spam') },
          { id: 'folder-trash', label: t('mail:folders.trash'), icon: TrashBin, run: () => onSelectFolder('trash') },
        ] as CommandAction[],
      },
      {
        id: 'settings-panels',
        title: t('mail:palette.sections.settings'),
        items: [
          { id: 'settings-accounts', label: t('mail:palette.items.settingsAccounts'), icon: ArrowsRotateRight, run: () => onOpenSettings('accounts') },
          { id: 'settings-rules', label: t('mail:palette.items.settingsRules'), icon: Funnel, run: () => onOpenSettings('rules') },
          { id: 'settings-templates', label: t('mail:palette.items.settingsTemplates'), icon: FileCode, run: () => onOpenSettings('templates') },
          { id: 'settings-drafts', label: t('mail:palette.items.settingsDrafts'), icon: FileText, run: () => onOpenSettings('drafts') },
          { id: 'settings-my-ai', label: t('mail:palette.items.settingsMyAI'), icon: Sparkles, run: () => onOpenSettings('my_ai') },
          {
            id: 'settings-security',
            label: t('common:nav.accountCenter'),
            icon: Shield,
            run: () => (isLocalMode && onOpenAccount ? onOpenAccount() : onOpenSettings('security')),
          },
          { id: 'settings-privacy', label: t('mail:palette.items.settingsPrivacy'), icon: ShieldCheck, run: () => onOpenSettings('personal_privacy') },
          { id: 'settings-mcp', label: t('mail:palette.items.settingsMcp'), icon: Terminal, run: () => onOpenSettings('mcp') },
        ] as CommandAction[],
      },
      ...(accounts.length > 0
        ? [
            {
              id: 'accounts',
              title: t('mail:palette.sections.accounts'),
              items: accounts.map((acc) => ({
                id: `acc-${acc.id}`,
                label: acc.email,
                hint: acc.provider_preset,
                icon: Tray,
                run: () => onSelectScope(acc.id),
              })),
            },
          ]
        : []),
      {
        id: 'theme',
        title: t('mail:palette.sections.theme'),
        items: [
          { id: 'theme-light', label: t('mail:palette.items.themeLight'), icon: Sun, run: () => setTheme('light') },
          { id: 'theme-dark', label: t('mail:palette.items.themeDark'), icon: Moon, run: () => setTheme('dark') },
          { id: 'theme-system', label: t('mail:palette.items.themeSystem'), icon: Display, run: () => setTheme('system') },
          {
            id: 'skin-contrast',
            label: t('common:theme.skins.contrast.label'),
            icon: ShieldCheck,
            run: () => setSkin('contrast'),
          },
        ] as CommandAction[],
      },
    ],
    [
      t,
      accounts,
      isLocalMode,
      onCompose,
      onToggleAI,
      onOpenMCPApprovals,
      onOpenSubscriptions,
      onAddAccount,
      onOpenSettings,
      onOpenAccount,
      onOpenShortcuts,
      onSelectScope,
      onSelectFolder,
      setTheme,
      setSkin,
    ],
  );

  const actionMap = useMemo(() => {
    const map = new Map<string, CommandAction>();
    for (const sec of sections) {
      for (const it of sec.items) map.set(it.id, it);
    }
    return map;
  }, [sections]);

  return (
    <ModalOverlay
      isOpen={isOpen}
      onOpenChange={onOpenChange}
      isDismissable
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/50 p-4 pt-[12vh] backdrop-blur-xs transition-opacity data-[entering]:animate-in data-[entering]:fade-in-0 data-[entering]:duration-150 data-[exiting]:animate-out data-[exiting]:fade-out-0 data-[exiting]:duration-100"
    >
      <Modal className="w-full max-w-lg overflow-hidden rounded-2xl border border-border bg-surface shadow-surface outline-none data-[entering]:animate-in data-[entering]:zoom-in-95 data-[entering]:duration-150 data-[exiting]:animate-out data-[exiting]:zoom-out-95 data-[exiting]:duration-100">
        <Dialog aria-label={t('mail:palette.ariaLabel')} className="flex flex-col outline-none">
          <Autocomplete filter={contains}>
            <SearchField
              data-slot="command-palette-search"
              aria-label={t('mail:palette.searchAria')}
              autoFocus
              className="flex items-center gap-2.5 border-b border-border px-4 py-3"
            >
              <Magnifier className="size-4 shrink-0 text-muted" />
              <Input
                placeholder={t('mail:palette.placeholder')}
                className="min-w-0 flex-1 bg-transparent text-sm text-foreground placeholder:text-muted outline-none"
              />
              <CloseButton onPress={() => onOpenChange(false)} />
            </SearchField>

            <Menu
              className="max-h-80 overflow-y-auto p-2 outline-none"
              renderEmptyState={() => (
                <div className="py-10 text-center text-xs text-muted">{t('mail:palette.empty')}</div>
              )}
              onAction={(key) => {
                const act = actionMap.get(String(key));
                if (act) {
                  act.run();
                  onOpenChange(false);
                }
              }}
            >
              {sections.map((sec, idx) => (
                <MenuSection key={sec.id} className="mb-1.5 last:mb-0">
                  {idx > 0 && <AriaSeparator className="my-1.5 h-px bg-border" />}
                  <Header className="px-2.5 py-1 text-[11px] font-medium text-muted">
                    {sec.title}
                  </Header>
                  {sec.items.map((item) => {
                    const Icon = item.icon;
                    return (
                      <MenuItem
                        key={item.id}
                        id={item.id}
                        textValue={`${item.label} ${item.hint ?? ''}`}
                        className="flex cursor-pointer items-center justify-between rounded-xl px-2.5 py-2 text-xs text-foreground outline-none transition-colors data-[focused]:bg-default data-[hovered]:bg-default/70"
                      >
                        <span className="flex items-center gap-2.5">
                          <Icon className="size-4 text-muted" />
                          <span>{item.label}</span>
                        </span>
                        {item.hint && <Kbd className="text-[11px]">{item.hint}</Kbd>}
                      </MenuItem>
                    );
                  })}
                </MenuSection>
              ))}
            </Menu>

            <div className="flex items-center justify-between border-t border-border bg-default/30 px-4 py-2 text-[11px] text-muted">
              <span className="flex items-center gap-2">
                <Kbd>↑</Kbd>
                <Kbd>↓</Kbd>
                {t('mail:palette.footer.select')}
                <Kbd>↵</Kbd>
                {t('mail:palette.footer.run')}
              </span>
              <span className="flex items-center gap-1.5">
                <Kbd>ESC</Kbd>
                {t('mail:palette.footer.close')}
              </span>
            </div>
          </Autocomplete>
        </Dialog>
      </Modal>
    </ModalOverlay>
  );
}
