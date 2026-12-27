import { memo, useMemo, useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Archive,
  ArrowRightFromSquare,
  ArrowsRotateRight,
  BookOpen,
  Clock,
  ClockArrowRotateLeft,
  CreditCard,
  EnvelopeOpenXmark,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  Gear,
  Layers,
  LayoutSideContentLeft,
  PaperPlane,
  Pencil,
  PencilToLine,
  Person,
  Plus,
  ShieldCheck,
  ShieldExclamation,
  ShieldKeyhole,
  Sparkles,
  SquareExclamation,
  Star,
  TrashBin,
  Tray,
} from '@gravity-ui/icons';
import {
  AlertDialog,
  Avatar,
  Button,
  Chip,
  Drawer,
  Input,
  Kbd,
  Label as HeroLabel,
  ListBox,
  Modal,
  ScrollShadow,
  Select,
  Separator,
  TextField,
  Tooltip,
  toast,
} from '@heroui/react';
import { AnimatedNumber } from '@/components/ui/MotionPrimitives';
import { api } from '@/lib/api/client';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { CustomFolder, FolderKey, Label, MailAccount, UnreadSummary, User } from '@/lib/api/types';
import {
  hasDesktopWorkspaceSwitcher,
  isMobileNativeApp,
  openDesktopWorkspaceSwitcher,
} from '@/lib/desktop/bridge';
import { ThemeSkinPicker, ThemeSwitcher } from '@/lib/theme';
import { cn, initialsOf } from '@/lib/utils';

interface SidebarProps {
  user: User;
  accounts: MailAccount[];
  unread?: UnreadSummary;
  labels: Label[];
  customFolders?: CustomFolder[];
  activeScope: string;
  activeFolder: FolderKey;
  activeFolderId?: string | null;
  activeLabelId: string | null;
  pendingApprovalCount: number;
  aiSidebarOpen: boolean;
  desktopOpen: boolean;
  mobileOpen: boolean;
  onToggleDesktop: () => void;
  onMobileOpenChange: (open: boolean) => void;
  onSelectScope: (scope: string) => void;
  onSelectFolder: (folder: FolderKey) => void;
  onSelectCustomFolder?: (folderId: string) => void;
  onSelectLabel: (labelId: string | null) => void;
  onCompose: () => void;
  onAddAccount: () => void;
  onSyncAccount: (accountId: string) => void;
  onToggleAI: () => void;
  onOpenMCPApprovals: () => void;
  onOpenSubscriptions?: () => void;
  onOpenSettings: () => void;
  onOpenAccount?: () => void;
  onOpenBilling?: () => void;
  onOpenAdmin?: () => void;
  onLogout?: () => void;
  isLocalMode?: boolean;
}

// 展开态每项高度 36px + 间距 2px = 38px；迷你栏每项 36px + 间距 4px = 40px
const ITEM_STRIDE_EXPANDED = 38;
const ITEM_STRIDE_RAIL = 40;

function SidebarInner({
  user,
  accounts,
  unread,
  labels,
  customFolders: customFoldersProp,
  activeScope,
  activeFolder,
  activeFolderId,
  activeLabelId,
  pendingApprovalCount,
  aiSidebarOpen,
  idPrefix,
  collapsed = false,
  onCollapse,
  onCloseMobile,
  onSelectScope,
  onSelectFolder,
  onSelectCustomFolder,
  onSelectLabel,
  onCompose,
  onAddAccount,
  onSyncAccount,
  onToggleAI,
  onOpenMCPApprovals,
  onOpenSubscriptions,
  onOpenSettings,
  onOpenAccount,
  onOpenBilling,
  onOpenAdmin,
  onLogout,
  isLocalMode = false,
}: Omit<SidebarProps, 'desktopOpen' | 'mobileOpen' | 'onToggleDesktop' | 'onMobileOpenChange'> & {
  idPrefix: string;
  collapsed?: boolean;
  onCollapse?: () => void;
  onCloseMobile?: () => void;
}) {
  const { t } = useTranslation(['mail', 'common']);
  const qc = useQueryClient();

  const foldersQuery = useQuery({
    queryKey: ['folders'],
    queryFn: () => api.listFolders(),
    enabled: customFoldersProp === undefined && accounts.length > 0,
    staleTime: 30_000,
    retry: false,
  });

  const allCustomFolders = useMemo(() => {
    const raw = customFoldersProp ?? foldersQuery.data?.folders ?? [];
    return raw.filter((f) => f.role === 'custom');
  }, [customFoldersProp, foldersQuery.data]);

  const visibleCustomFolders = useMemo(() => {
    if (activeScope === 'all') return allCustomFolders;
    return allCustomFolders.filter((f) => f.account_id === activeScope);
  }, [allCustomFolders, activeScope]);

  const accountById = useMemo(() => {
    const map = new Map<string, MailAccount>();
    for (const acc of accounts) map.set(acc.id, acc);
    return map;
  }, [accounts]);

  // Custom Folder Create / Rename / Delete state
  const [createOpen, setCreateOpen] = useState(false);
  const [createAccountId, setCreateAccountId] = useState('');
  const [createName, setCreateName] = useState('');
  const [savingFolder, setSavingFolder] = useState(false);

  const [renamingFolder, setRenamingFolder] = useState<CustomFolder | null>(null);
  const [renameValue, setRenameValue] = useState('');

  const [deletingFolder, setDeletingFolder] = useState<CustomFolder | null>(null);
  const [deletingBusy, setDeletingBusy] = useState(false);

  function openCreateFolder() {
    const defaultAcc = activeScope !== 'all' ? activeScope : accounts[0]?.id ?? '';
    setCreateAccountId(defaultAcc);
    setCreateName('');
    setCreateOpen(true);
  }

  async function handleCreateFolder(e: FormEvent) {
    e.preventDefault();
    const name = createName.trim();
    const accId = createAccountId || accounts[0]?.id;
    if (!name || !accId || savingFolder) return;
    setSavingFolder(true);
    try {
      await api.createFolder({ account_id: accId, name });
      await qc.invalidateQueries({ queryKey: ['folders'] });
      toast.success(t('mail:customFolders.createdToast', { name }));
      setCreateOpen(false);
      setCreateName('');
    } catch (err) {
      showErrorToast(err, t('mail:customFolders.createFailed'));
    } finally {
      setSavingFolder(false);
    }
  }

  async function handleRenameFolder(e: FormEvent) {
    e.preventDefault();
    if (!renamingFolder || !renameValue.trim() || savingFolder) return;
    const nextName = renameValue.trim();
    setSavingFolder(true);
    try {
      await api.renameFolder(renamingFolder.id, nextName);
      await qc.invalidateQueries({ queryKey: ['folders'] });
      toast.success(t('mail:customFolders.renamedToast', { name: nextName }));
      setRenamingFolder(null);
    } catch (err) {
      showErrorToast(err, t('mail:customFolders.renameFailed'));
    } finally {
      setSavingFolder(false);
    }
  }

  async function handleDeleteFolder() {
    if (!deletingFolder || deletingBusy) return;
    const target = deletingFolder;
    setDeletingBusy(true);
    try {
      await api.deleteFolder(target.id);
      await qc.invalidateQueries({ queryKey: ['folders'] });
      await qc.invalidateQueries({ queryKey: ['threads'] });
      if (activeFolderId === target.id) {
        onSelectFolder('inbox');
      }
      toast.success(t('mail:customFolders.deletedToast', { name: target.display_name }));
      setDeletingFolder(null);
    } catch (err) {
      showErrorToast(err, t('mail:customFolders.deleteFailed'));
    } finally {
      setDeletingBusy(false);
    }
  }

  const activeScopeIndex =
    activeScope === 'all'
      ? 0
      : (() => {
          const idx = accounts.findIndex((a) => a.id === activeScope);
          return idx >= 0 ? idx + 1 : -1;
        })();

  const showScreenerFolder = Boolean(user.screener_enabled || (unread?.screener_count ?? 0) > 0);
  const visibleFolders = useMemo(
    () => [
      { key: 'inbox' as FolderKey, labelKey: 'mail:folders.inbox', icon: Tray },
      ...(showScreenerFolder
        ? [{ key: 'screener' as FolderKey, labelKey: 'mail:folders.screener', icon: ShieldCheck }]
        : []),
      { key: 'feed' as FolderKey, labelKey: 'mail:folders.feed', icon: BookOpen },
      { key: 'digests' as FolderKey, labelKey: 'mail:folders.digests', icon: Sparkles },
      { key: 'snoozed' as FolderKey, labelKey: 'mail:folders.snoozed', icon: Clock },
      { key: 'awaiting' as FolderKey, labelKey: 'mail:folders.awaiting', icon: ClockArrowRotateLeft },
      { key: 'starred' as FolderKey, labelKey: 'mail:folders.starred', icon: Star },
      { key: 'sent' as FolderKey, labelKey: 'mail:folders.sent', icon: PaperPlane },
      { key: 'drafts' as FolderKey, labelKey: 'mail:folders.drafts', icon: FileText },
      { key: 'archive' as FolderKey, labelKey: 'mail:folders.archive', icon: Archive },
      { key: 'spam' as FolderKey, labelKey: 'mail:folders.spam', icon: SquareExclamation },
      { key: 'trash' as FolderKey, labelKey: 'mail:folders.trash', icon: TrashBin },
    ],
    [showScreenerFolder],
  );

  const hasCustomFolderSelected = Boolean(activeFolderId);
  const activeFolderIndex =
    !activeLabelId && !hasCustomFolderSelected
      ? visibleFolders.findIndex((f) => f.key === activeFolder)
      : -1;

  const activeCustomFolderIndex = hasCustomFolderSelected
    ? visibleCustomFolders.findIndex((f) => f.id === activeFolderId)
    : -1;

  const activeLabelIndex = activeLabelId
    ? labels.findIndex((lb) => lb.id === activeLabelId)
    : -1;

  // 迷你图标栏模式（复刻 HeroUI Pro Sidebar collapsible="icon" 60px 形态，纯 GPU translate3d 指示器）
  if (collapsed) {
    return (
      <div className="flex h-full w-full flex-col items-center py-3 select-none">
        <Tooltip delay={250}>
          <Tooltip.Trigger>
            <Button
              isIconOnly
              size="sm"
              variant="ghost"
              aria-label={t('mail:sidebar.expand')}
              className="mb-2 text-muted hover:text-foreground"
              onPress={onCollapse}
            >
              <LayoutSideContentLeft className="size-4" />
            </Button>
          </Tooltip.Trigger>
          <Tooltip.Content placement="right">
            <p className="text-xs">{t('mail:sidebar.expandShortcut')}</p>
          </Tooltip.Content>
        </Tooltip>

        <Tooltip delay={250}>
          <Tooltip.Trigger>
            <Button
              isIconOnly
              size="sm"
              variant="primary"
              aria-label={t('mail:actions.compose')}
              className="mb-1.5"
              onPress={onCompose}
            >
              <PencilToLine className="size-4" />
            </Button>
          </Tooltip.Trigger>
          <Tooltip.Content placement="right">
            <p className="text-xs">{t('mail:sidebar.composeShortcut')}</p>
          </Tooltip.Content>
        </Tooltip>

        <Tooltip delay={250}>
          <Tooltip.Trigger>
            <Button
              isIconOnly
              size="sm"
              variant={aiSidebarOpen ? 'secondary' : 'ghost'}
              aria-label={t('mail:ai.title')}
              className={cn('mb-1.5', aiSidebarOpen ? 'text-accent' : 'text-muted hover:text-foreground')}
              onPress={onToggleAI}
            >
              <Sparkles className="size-4" />
            </Button>
          </Tooltip.Trigger>
          <Tooltip.Content placement="right">
            <p className="text-xs">{t('mail:sidebar.aiShortcut')}</p>
          </Tooltip.Content>
        </Tooltip>

        {pendingApprovalCount > 0 && (
          <Tooltip delay={250}>
            <Tooltip.Trigger>
              <Button
                isIconOnly
                size="sm"
                variant="secondary"
                aria-label={t('mail:sidebar.mcpPending')}
                className="relative mb-1.5 text-warning"
                onPress={onOpenMCPApprovals}
              >
                <ShieldExclamation className="size-4" />
                <span className="absolute top-1 right-1 size-2 rounded-full bg-warning" />
              </Button>
            </Tooltip.Trigger>
            <Tooltip.Content placement="right">
              <p className="text-xs">{t('mail:sidebar.mcpPendingCount', { count: pendingApprovalCount })}</p>
            </Tooltip.Content>
          </Tooltip>
        )}

        <Separator className="my-2 w-6 bg-border/40" />

        <ScrollShadow hideScrollBar className="flex min-h-0 w-full flex-1 flex-col items-center overflow-y-auto px-1.5">
          {/* 账号列表（纯 GPU 合成层滑动高亮） */}
          <div className="relative flex flex-col items-center gap-1">
            {activeScopeIndex >= 0 && (
              <span
                aria-hidden
                style={{ transform: `translate3d(0, ${activeScopeIndex * ITEM_STRIDE_RAIL}px, 0)` }}
                className="bryfo-nav-active-pill pointer-events-none absolute top-0 left-0 size-9 rounded-xl transition-transform duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] will-change-transform"
              />
            )}

            <Tooltip delay={250}>
              <Tooltip.Trigger>
                <button
                  type="button"
                  aria-label={t('mail:sidebar.allAccounts')}
                  onClick={() => onSelectScope('all')}
                  className={cn(
                    'relative z-10 flex size-9 cursor-pointer items-center justify-center rounded-xl transition-colors duration-150',
                    activeScope === 'all' ? 'text-foreground' : 'text-muted hover:bg-default/60 hover:text-foreground',
                  )}
                >
                  <Layers className="size-4" />
                </button>
              </Tooltip.Trigger>
              <Tooltip.Content placement="right">
                <p className="text-xs">
                  {t('mail:sidebar.allAccounts')}
                  {(unread?.total_inbox ?? 0) > 0 ? ` (${unread?.total_inbox})` : ''}
                </p>
              </Tooltip.Content>
            </Tooltip>

            {accounts.map((acc) => {
              const isSelected = activeScope === acc.id;
              const cnt = unread?.by_account?.[acc.id] ?? 0;
              return (
                <Tooltip key={acc.id} delay={250}>
                  <Tooltip.Trigger>
                    <button
                      type="button"
                      aria-label={acc.email}
                      onClick={() => onSelectScope(acc.id)}
                      className={cn(
                        'relative z-10 flex size-9 cursor-pointer items-center justify-center rounded-xl transition-colors duration-150',
                        isSelected ? 'text-foreground' : 'text-muted hover:bg-default/60',
                      )}
                    >
                      <span
                        className="size-2.5 rounded-full ring-2 ring-background"
                        style={{ backgroundColor: acc.color_hex }}
                      />
                      {cnt > 0 && (
                        <span className="absolute top-1.5 right-1.5 size-1.5 rounded-full bg-accent" />
                      )}
                    </button>
                  </Tooltip.Trigger>
                  <Tooltip.Content placement="right">
                    <p className="text-xs">
                      {acc.email}
                      {cnt > 0 ? ` (${cnt})` : ''}
                    </p>
                  </Tooltip.Content>
                </Tooltip>
              );
            })}
          </div>

          <Separator className="my-2 w-6 bg-border/40" />

          {/* 文件夹图标（纯 GPU 合成层滑动高亮） */}
          <div className="relative flex flex-col items-center gap-1">
            {activeFolderIndex >= 0 && (
              <span
                aria-hidden
                style={{ transform: `translate3d(0, ${activeFolderIndex * ITEM_STRIDE_RAIL}px, 0)` }}
                className="bryfo-nav-active-pill pointer-events-none absolute top-0 left-0 size-9 rounded-xl transition-transform duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] will-change-transform"
              />
            )}

            {visibleFolders.map(({ key, labelKey, icon: Icon }) => {
              const isSelected = !activeLabelId && !hasCustomFolderSelected && activeFolder === key;
              const badge =
                key === 'awaiting'
                  ? unread?.awaiting_count
                  : key === 'screener'
                    ? unread?.screener_count
                    : key === 'inbox' || key === 'spam'
                      ? unread?.by_role?.[key]
                      : unread?.total_by_role?.[key];
              const isDueWarning = key === 'awaiting' && (unread?.followup_due_count ?? 0) > 0;
              return (
                <Tooltip key={key} delay={250}>
                  <Tooltip.Trigger>
                    <button
                      type="button"
                      aria-label={t(labelKey)}
                      onClick={() => {
                        onSelectLabel(null);
                        onSelectFolder(key);
                      }}
                      className={cn(
                        'relative z-10 flex size-9 cursor-pointer items-center justify-center rounded-xl transition-colors duration-150',
                        isSelected ? 'text-foreground' : 'text-muted hover:bg-default/60 hover:text-foreground',
                      )}
                    >
                      <Icon className={cn('size-4', isDueWarning && 'text-warning')} />
                      {badge && badge > 0 ? (
                        <span
                          className={cn(
                            'absolute top-1.5 right-1.5 size-1.5 rounded-full',
                            isDueWarning ? 'bg-warning' : 'bg-accent',
                          )}
                        />
                      ) : null}
                    </button>
                  </Tooltip.Trigger>
                  <Tooltip.Content placement="right">
                    <p className="text-xs">
                      {t(labelKey)}
                      {badge && badge > 0 ? ` (${badge})` : ''}
                    </p>
                  </Tooltip.Content>
                </Tooltip>
              );
            })}
          </div>

          {visibleCustomFolders.length > 0 && (
            <>
              <Separator className="my-2 w-6 bg-border/40" />
              <div className="relative flex flex-col items-center gap-1">
                {visibleCustomFolders.map((cf) => {
                  const isSelected = activeFolderId === cf.id;
                  return (
                    <Tooltip key={cf.id} delay={250}>
                      <Tooltip.Trigger>
                        <button
                          type="button"
                          aria-label={cf.display_name}
                          onClick={() => {
                            onSelectLabel(null);
                            onSelectCustomFolder?.(cf.id);
                          }}
                          className={cn(
                            'relative z-10 flex size-9 cursor-pointer items-center justify-center rounded-xl transition-colors duration-150',
                            isSelected
                              ? 'bryfo-nav-active-pill text-foreground'
                              : 'text-muted hover:bg-default/60 hover:text-foreground',
                          )}
                        >
                          {isSelected ? <FolderOpen className="size-4" /> : <Folder className="size-4" />}
                          {cf.unread_count > 0 && (
                            <span className="absolute top-1.5 right-1.5 size-1.5 rounded-full bg-accent" />
                          )}
                        </button>
                      </Tooltip.Trigger>
                      <Tooltip.Content placement="right">
                        <p className="text-xs">
                          {cf.display_name}
                          {cf.unread_count > 0 ? ` (${cf.unread_count})` : ''}
                        </p>
                      </Tooltip.Content>
                    </Tooltip>
                  );
                })}
              </div>
            </>
          )}
        </ScrollShadow>

        <div className="mt-2 flex flex-col items-center gap-1 border-t border-border/40 pt-2">
          {onOpenSubscriptions && (
            <Tooltip delay={250}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('mail:sidebar.subscriptions')}
                  className="text-muted hover:text-foreground"
                  onPress={onOpenSubscriptions}
                >
                  <EnvelopeOpenXmark className="size-4" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content placement="right">
                <p className="text-xs">{t('mail:sidebar.subscriptions')}</p>
              </Tooltip.Content>
            </Tooltip>
          )}

          {onOpenAccount && (
            <Tooltip delay={250}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={
                    isLocalMode
                      ? t('common:nav.localDataAndMcp', { defaultValue: 'Data & MCP' })
                      : t('common:nav.accountCenter')
                  }
                  className="text-muted hover:text-foreground"
                  onPress={onOpenAccount}
                >
                  <Person className="size-4" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content placement="right">
                <p className="text-xs">
                  {isLocalMode
                    ? t('common:nav.localDataAndMcp', { defaultValue: 'Data & MCP' })
                    : t('common:nav.accountCenter')}
                </p>
              </Tooltip.Content>
            </Tooltip>
          )}

          {onOpenBilling && !onOpenAccount && (
            <Tooltip delay={250}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('common:nav.billing')}
                  className="text-muted hover:text-foreground"
                  onPress={onOpenBilling}
                >
                  <CreditCard className="size-4" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content placement="right">
                <p className="text-xs">{t('common:nav.billing')}</p>
              </Tooltip.Content>
            </Tooltip>
          )}

          {onOpenAdmin && !isLocalMode && user.role === 'admin' && (
            <Tooltip delay={250}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('common:nav.admin')}
                  className="text-accent hover:text-accent"
                  onPress={onOpenAdmin}
                >
                  <ShieldKeyhole className="size-4" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content placement="right">
                <p className="text-xs">{t('common:nav.admin')}</p>
              </Tooltip.Content>
            </Tooltip>
          )}

          <Tooltip delay={250}>
            <Tooltip.Trigger>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={t('common:nav.settings')}
                className="text-muted hover:text-foreground"
                onPress={onOpenSettings}
              >
                <Gear className="size-4" />
              </Button>
            </Tooltip.Trigger>
            <Tooltip.Content placement="right">
              <p className="text-xs">{t('common:nav.settings')}</p>
            </Tooltip.Content>
          </Tooltip>

          {onLogout && (
            <Tooltip delay={250}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('common:nav.logout')}
                  className="text-muted hover:text-danger"
                  onPress={() => {
                    onCloseMobile?.();
                    onLogout();
                  }}
                >
                  <ArrowRightFromSquare className="size-4" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content placement="right">
                <p className="text-xs">{t('common:nav.logout')}</p>
              </Tooltip.Content>
            </Tooltip>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="flex h-full w-full flex-col select-none">
      {/* 顶部用户信息 + 折叠到迷你图标栏按钮 */}
      <div className="flex items-center justify-between gap-2 px-3 pt-3 pb-1.5">
        <div className="flex min-w-0 items-center gap-2.5">
          <Avatar size="sm" className="size-9 shrink-0">
            <Avatar.Fallback className="bg-accent text-xs font-semibold text-accent-foreground">
              {initialsOf(user.display_name, user.email)}
            </Avatar.Fallback>
          </Avatar>
          <div className="flex min-w-0 flex-col">
            <span className="truncate text-sm leading-tight font-semibold text-foreground">
              {user.display_name || 'Bryfo'}
            </span>
            <span className="truncate text-xs leading-tight text-muted">{user.email}</span>
          </div>
        </div>

        {onCollapse && (
          <Tooltip delay={350}>
            <Tooltip.Trigger>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={t('mail:sidebar.collapse')}
                className="shrink-0 text-muted hover:text-foreground"
                onPress={onCollapse}
              >
                <LayoutSideContentLeft className="size-4" />
              </Button>
            </Tooltip.Trigger>
            <Tooltip.Content>
              <p className="text-xs">
                {onCloseMobile ? t('mail:sidebar.collapseMobile') : t('mail:sidebar.collapseDesktop')}
              </p>
            </Tooltip.Content>
          </Tooltip>
        )}
      </div>

      {/* 写信主按钮 + AI 助手 / MCP 审批入口 */}
      <div className="space-y-1 px-3 py-1.5">
        <Button
          fullWidth
          size="sm"
          variant="primary"
          onPress={() => {
            onCloseMobile?.();
            onCompose();
          }}
        >
          <PencilToLine className="size-4" />
          {t('mail:actions.compose')}
        </Button>

        <Button
          fullWidth
          size="sm"
          variant={aiSidebarOpen ? 'secondary' : 'ghost'}
          className="justify-between px-2.5"
          onPress={() => {
            onCloseMobile?.();
            onToggleAI();
          }}
        >
          <span className="flex items-center gap-2">
            <Sparkles className="size-4 text-accent" />
            <span>{t('mail:ai.title')}</span>
          </span>
          <Kbd className="text-[11px]">⌘J</Kbd>
        </Button>

        {pendingApprovalCount > 0 && (
          <Button
            fullWidth
            size="sm"
            variant="secondary"
            className="justify-between border border-warning/30 bg-warning/10 px-2.5 text-warning"
            onPress={() => {
              onCloseMobile?.();
              onOpenMCPApprovals();
            }}
          >
            <span className="flex items-center gap-2">
              <ShieldExclamation className="size-4" />
              <span>{t('mail:sidebar.mcpPending')}</span>
            </span>
            <Chip size="sm" color="warning" variant="primary">
              <AnimatedNumber value={pendingApprovalCount} />
            </Chip>
          </Button>
        )}
      </div>

      <ScrollShadow hideScrollBar className="min-h-0 flex-1 overflow-y-auto px-2 py-1.5">
        <div className="space-y-3.5 pb-2">
          {/* 多账号统一视图 */}
          <div>
            <div className="mb-1 flex items-center justify-between px-2">
              <span className="text-[11px] font-semibold tracking-wide text-muted">
                {t('mail:sidebar.accountsSection')}
              </span>
              <Tooltip delay={400}>
                <Tooltip.Trigger>
                  <Button
                    isIconOnly
                    size="sm"
                    variant="ghost"
                    aria-label={t('mail:sidebar.addAccountAria')}
                    className="size-6 min-w-6 text-muted hover:text-foreground"
                    onPress={() => {
                      onCloseMobile?.();
                      onAddAccount();
                    }}
                  >
                    <Plus className="size-3.5" />
                  </Button>
                </Tooltip.Trigger>
                <Tooltip.Content>
                  <p className="text-xs">{t('mail:sidebar.connectNewAccount')}</p>
                </Tooltip.Content>
              </Tooltip>
            </div>

            <div className="relative space-y-0.5">
              {/* 纯 GPU 合成层滑动高亮底板（不受主线程列表渲染阻塞，稳跑 60/120fps） */}
              {activeScopeIndex >= 0 && (
                <span
                  aria-hidden
                  style={{ transform: `translate3d(0, ${activeScopeIndex * ITEM_STRIDE_EXPANDED}px, 0)` }}
                  className="bryfo-nav-active-pill pointer-events-none absolute top-0 right-0 left-0 h-9 rounded-xl transition-transform duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] will-change-transform"
                />
              )}

              <button
                type="button"
                onClick={() => {
                  onSelectScope('all');
                  onCloseMobile?.();
                }}
                className={cn(
                  'relative z-10 flex h-9 w-full cursor-pointer items-center justify-between rounded-xl px-2.5 text-xs transition-colors duration-150',
                  activeScope === 'all'
                    ? 'font-semibold text-foreground'
                    : 'font-normal text-muted hover:bg-default/50 hover:text-foreground',
                )}
              >
                <span className="flex min-w-0 items-center gap-2.5">
                  <Layers className={cn('size-4 shrink-0', activeScope === 'all' && 'text-accent')} />
                  <span className="truncate">{t('mail:sidebar.allAccounts')}</span>
                </span>
                {(unread?.total_inbox ?? 0) > 0 && (
                  <Chip size="sm" variant="soft" className="h-5 px-1.5 text-[11px] tabular-nums">
                    <AnimatedNumber value={unread?.total_inbox ?? 0} />
                  </Chip>
                )}
              </button>

              {accounts.map((acc) => {
                const cnt = unread?.by_account?.[acc.id] ?? 0;
                const isSelected = activeScope === acc.id;
                const hasSyncError =
                  acc.sync_status === 'error' ||
                  acc.sync_status === 'auth_required' ||
                  Boolean(acc.last_error);
                const rawErrLower = (acc.last_error ?? '').toLowerCase();
                const syncErrorHint =
                  rawErrLower.includes('permission denied') &&
                  (rawErrLower.includes('storage.') || rawErrLower.includes('/data/blobs'))
                    ? t('mail:sidebar.syncHintStoragePerm')
                    : rawErrLower.includes('unsafe login')
                      ? t('mail:sidebar.syncHintUnsafeLogin')
                      : acc.last_error || acc.sync_status;
                return (
                  <div key={acc.id} className="group relative z-10 flex h-9 items-center gap-0.5">
                    <button
                      type="button"
                      onClick={() => {
                        onSelectScope(acc.id);
                        onCloseMobile?.();
                      }}
                      className={cn(
                        'flex h-9 min-w-0 flex-1 cursor-pointer items-center justify-between rounded-xl px-2.5 text-xs transition-colors duration-150',
                        isSelected
                          ? 'font-semibold text-foreground'
                          : 'font-normal text-muted hover:bg-default/50 hover:text-foreground',
                      )}
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        <span
                          className="size-2 shrink-0 rounded-full"
                          style={{ backgroundColor: acc.color_hex }}
                        />
                        <span className="truncate">{acc.email}</span>
                      </span>
                      {cnt > 0 && (
                        <Chip size="sm" variant="soft" className="h-5 px-1.5 text-[11px] tabular-nums">
                          <AnimatedNumber value={cnt} />
                        </Chip>
                      )}
                    </button>

                    {hasSyncError && (
                      <Tooltip delay={200}>
                        <Tooltip.Trigger>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="ghost"
                            aria-label={t('mail:sidebar.syncErrorAria')}
                            className="size-7 min-w-7 shrink-0 text-danger"
                            onPress={() => {
                              onOpenSettings();
                              onCloseMobile?.();
                            }}
                          >
                            <SquareExclamation className="size-3.5" />
                          </Button>
                        </Tooltip.Trigger>
                        <Tooltip.Content className="max-w-xs">
                          <p className="text-xs leading-relaxed">{syncErrorHint}</p>
                        </Tooltip.Content>
                      </Tooltip>
                    )}

                    {acc.sync_status === 'syncing' ? (
                      <span className="flex size-7 shrink-0 items-center justify-center">
                        <ArrowsRotateRight className="size-3.5 animate-spin text-accent" />
                      </span>
                    ) : (
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        aria-label={t('mail:sidebar.syncNow')}
                        className="size-7 min-w-7 shrink-0 text-muted opacity-100 transition-opacity hover:text-foreground md:opacity-0 md:group-hover:opacity-100 focus-visible:opacity-100"
                        onPress={() => onSyncAccount(acc.id)}
                      >
                        <ArrowsRotateRight className="size-3.5" />
                      </Button>
                    )}
                  </div>
                );
              })}

              {accounts.length === 0 && (
                <Button
                  fullWidth
                  size="sm"
                  variant="outline"
                  className="mt-1 border-dashed"
                  onPress={() => {
                    onCloseMobile?.();
                    onAddAccount();
                  }}
                >
                  <Plus className="size-3.5" />
                  {t('mail:sidebar.connectFirstAccount')}
                </Button>
              )}
            </div>
          </div>

          {/* 文件夹列表 */}
          <div>
            <div className="mb-1 px-2 text-[11px] font-semibold tracking-wide text-muted">
              {t('mail:sidebar.foldersSection')}
            </div>
            <nav aria-label={t('mail:sidebar.foldersAria')} className="relative space-y-0.5">
              {/* 纯 GPU 合成层滑动高亮底板 */}
              {activeFolderIndex >= 0 && (
                <span
                  aria-hidden
                  style={{ transform: `translate3d(0, ${activeFolderIndex * ITEM_STRIDE_EXPANDED}px, 0)` }}
                  className="bryfo-nav-active-pill pointer-events-none absolute top-0 right-0 left-0 h-9 rounded-xl transition-transform duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] will-change-transform"
                />
              )}

              {visibleFolders.map(({ key, labelKey, icon: Icon }) => {
                const isSelected = !activeLabelId && !hasCustomFolderSelected && activeFolder === key;
                const badge =
                  key === 'awaiting'
                    ? unread?.awaiting_count
                    : key === 'screener'
                      ? unread?.screener_count
                      : key === 'inbox' || key === 'spam'
                        ? unread?.by_role?.[key]
                        : unread?.total_by_role?.[key];
                const isDueWarning = key === 'awaiting' && (unread?.followup_due_count ?? 0) > 0;
                const chipColor = isDueWarning
                  ? 'warning'
                  : key === 'screener' || (key === 'inbox' && isSelected)
                    ? 'accent'
                    : 'default';
                return (
                  <button
                    key={key}
                    type="button"
                    onClick={() => {
                      onSelectLabel(null);
                      onSelectFolder(key);
                      onCloseMobile?.();
                    }}
                    className={cn(
                      'relative z-10 flex h-9 w-full cursor-pointer items-center justify-between rounded-xl px-2.5 text-xs transition-colors duration-150',
                      isSelected
                        ? 'font-semibold text-foreground'
                        : 'font-normal text-muted hover:bg-default/50 hover:text-foreground',
                    )}
                  >
                    <span className="flex items-center gap-2.5">
                      <Icon
                        className={cn(
                          'size-4 shrink-0',
                          isDueWarning ? 'text-warning' : isSelected && 'text-accent',
                        )}
                      />
                      <span>{t(labelKey)}</span>
                    </span>
                    {badge && badge > 0 ? (
                      <Chip
                        size="sm"
                        variant="soft"
                        color={chipColor}
                        className="h-5 px-1.5 text-[11px] tabular-nums"
                      >
                        <AnimatedNumber value={badge} />
                      </Chip>
                    ) : null}
                  </button>
                );
              })}
            </nav>
          </div>

          {/* 自定义文件夹（按账号） */}
          {accounts.length > 0 && (
            <>
              <div>
                <div className="mb-1 flex items-center justify-between px-2">
                  <span className="text-[11px] font-semibold tracking-wide text-muted">
                    {t('mail:customFolders.sectionTitle')}
                  </span>
                  <Tooltip delay={400}>
                    <Tooltip.Trigger>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        aria-label={t('mail:customFolders.createAria')}
                        className="size-6 min-w-6 text-muted hover:text-foreground"
                        onPress={openCreateFolder}
                      >
                        <FolderPlus className="size-3.5" />
                      </Button>
                    </Tooltip.Trigger>
                    <Tooltip.Content>
                      <p className="text-xs">{t('mail:customFolders.createTitle')}</p>
                    </Tooltip.Content>
                  </Tooltip>
                </div>

                {visibleCustomFolders.length === 0 ? (
                  <p className="px-2.5 py-1 text-[11px] text-muted/80">{t('mail:customFolders.empty')}</p>
                ) : (
                  <div className="relative space-y-0.5">
                    {activeCustomFolderIndex >= 0 && (
                      <span
                        aria-hidden
                        style={{
                          transform: `translate3d(0, ${activeCustomFolderIndex * ITEM_STRIDE_EXPANDED}px, 0)`,
                        }}
                        className="bryfo-nav-active-pill pointer-events-none absolute top-0 right-0 left-0 h-9 rounded-xl transition-transform duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] will-change-transform"
                      />
                    )}
                    {visibleCustomFolders.map((cf) => {
                      const isSelected = activeFolderId === cf.id;
                      const acc = accountById.get(cf.account_id);
                      return (
                        <div key={cf.id} className="group relative z-10 flex h-9 items-center gap-0.5">
                          <button
                            type="button"
                            onClick={() => {
                              onSelectLabel(null);
                              onSelectCustomFolder?.(cf.id);
                              onCloseMobile?.();
                            }}
                            className={cn(
                              'flex h-9 min-w-0 flex-1 cursor-pointer items-center justify-between rounded-xl px-2.5 text-xs transition-colors duration-150',
                              isSelected
                                ? 'font-semibold text-foreground'
                                : 'font-normal text-muted hover:bg-default/50 hover:text-foreground',
                            )}
                          >
                            <span className="flex min-w-0 items-center gap-2">
                              {isSelected ? (
                                <FolderOpen className="size-4 shrink-0 text-accent" />
                              ) : (
                                <Folder className="size-4 shrink-0" />
                              )}
                              <span className="truncate">{cf.display_name}</span>
                              {activeScope === 'all' && acc && accounts.length > 1 && (
                                <span
                                  className="size-1.5 shrink-0 rounded-full opacity-75"
                                  style={{ backgroundColor: acc.color_hex }}
                                  title={acc.email}
                                />
                              )}
                            </span>
                            {cf.unread_count > 0 && (
                              <Chip size="sm" variant="soft" className="h-5 px-1.5 text-[11px] tabular-nums">
                                <AnimatedNumber value={cf.unread_count} />
                              </Chip>
                            )}
                          </button>

                          <div className="flex shrink-0 items-center opacity-100 transition-opacity md:opacity-0 md:group-hover:opacity-100 focus-within:opacity-100">
                            <Button
                              isIconOnly
                              size="sm"
                              variant="ghost"
                              aria-label={t('mail:customFolders.renameAction')}
                              className="size-6 min-w-6 text-muted hover:text-foreground"
                              onPress={() => {
                                setRenamingFolder(cf);
                                setRenameValue(cf.display_name);
                              }}
                            >
                              <Pencil className="size-3" />
                            </Button>
                            <Button
                              isIconOnly
                              size="sm"
                              variant="ghost"
                              aria-label={t('mail:customFolders.deleteAction')}
                              className="size-6 min-w-6 text-muted hover:text-danger"
                              onPress={() => setDeletingFolder(cf)}
                            >
                              <TrashBin className="size-3" />
                            </Button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </>
          )}

          {/* 自定义标签 */}
          {labels.length > 0 && (
            <>
              <div>
                <div className="mb-1 px-2 text-[11px] font-semibold tracking-wide text-muted">
                  {t('mail:sidebar.labelsSection')}
                </div>
                <div className="relative space-y-0.5">
                  {activeLabelIndex >= 0 && (
                    <span
                      aria-hidden
                      style={{ transform: `translate3d(0, ${activeLabelIndex * ITEM_STRIDE_EXPANDED}px, 0)` }}
                      className="bryfo-nav-active-pill pointer-events-none absolute top-0 right-0 left-0 h-9 rounded-xl transition-transform duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] will-change-transform"
                    />
                  )}
                  {labels.map((lb) => {
                    const isSelected = activeLabelId === lb.id;
                    return (
                      <button
                        key={lb.id}
                        type="button"
                        onClick={() => {
                          onSelectLabel(isSelected ? null : lb.id);
                          if (!isSelected) onSelectFolder('all');
                          onCloseMobile?.();
                        }}
                        className={cn(
                          'relative z-10 flex h-9 w-full cursor-pointer items-center justify-start gap-2.5 rounded-xl px-2.5 text-xs transition-colors duration-150',
                          isSelected
                            ? 'font-semibold text-foreground'
                            : 'font-normal text-muted hover:bg-default/50 hover:text-foreground',
                        )}
                      >
                        <span
                          className="size-2 shrink-0 rounded-full"
                          style={{ backgroundColor: lb.color_hex }}
                        />
                        <span className="truncate">{lb.name}</span>
                      </button>
                    );
                  })}
                </div>
              </div>
            </>
          )}
        </div>
      </ScrollShadow>

      {/* 底部：亮色/暗色 + 主题皮肤切换 + 快捷入口 + 设置/退出 */}
      <div className="space-y-1 border-t border-border/40 px-2.5 py-2">
        <div className="flex flex-wrap items-center justify-between gap-1.5 pb-0.5">
          <ThemeSwitcher compact idPrefix={`${idPrefix}sidebar-theme`} />
          <ThemeSkinPicker compact idPrefix={`${idPrefix}sidebar-skin`} />
        </div>
        {isMobileNativeApp() && hasDesktopWorkspaceSwitcher() && (
          <Button
            fullWidth
            size="sm"
            variant="ghost"
            className="h-7 justify-start gap-1.5 px-2 text-xs text-muted hover:text-foreground"
            onPress={() => {
              onCloseMobile?.();
              openDesktopWorkspaceSwitcher();
            }}
          >
            <Layers className="size-3.5 shrink-0" />
            <span className="truncate">{t('common:nav.desktopWorkspaces')}</span>
          </Button>
        )}
        {(onOpenSubscriptions || onOpenAccount || onOpenBilling) && (
          <div className="flex items-center gap-1">
            {onOpenSubscriptions && (
              <Button
                size="sm"
                variant="ghost"
                className="h-7 min-w-0 flex-1 justify-start gap-1.5 px-2 text-xs text-muted hover:text-foreground"
                onPress={() => {
                  onCloseMobile?.();
                  onOpenSubscriptions();
                }}
              >
                <EnvelopeOpenXmark className="size-3.5 shrink-0 text-muted" />
                <span className="truncate">{t('mail:sidebar.subscriptions')}</span>
              </Button>
            )}
            {onOpenAccount && (
              <Button
                size="sm"
                variant="ghost"
                className="h-7 min-w-0 flex-1 justify-start gap-1.5 px-2 text-xs text-muted hover:text-foreground"
                onPress={() => {
                  onCloseMobile?.();
                  onOpenAccount();
                }}
              >
                <Person className="size-3.5 shrink-0 text-muted" />
                <span className="truncate">
                  {isLocalMode
                    ? t('common:nav.localDataAndMcp', { defaultValue: 'Data & MCP' })
                    : t('common:nav.accountCenter')}
                </span>
              </Button>
            )}
            {onOpenBilling && !onOpenAccount && (
              <Button
                size="sm"
                variant="ghost"
                className="h-7 min-w-0 flex-1 justify-start gap-1.5 px-2 text-xs text-muted hover:text-foreground"
                onPress={() => {
                  onCloseMobile?.();
                  onOpenBilling();
                }}
              >
                <CreditCard className="size-3.5 shrink-0 text-muted" />
                <span className="truncate">{t('common:nav.billing')}</span>
              </Button>
            )}
          </div>
        )}
        <div className="flex items-center justify-between gap-1">
          <Button
            size="sm"
            variant="ghost"
            className="h-7 min-w-0 flex-1 justify-start gap-1.5 px-2 text-xs text-muted hover:text-foreground"
            onPress={() => {
              onCloseMobile?.();
              onOpenSettings();
            }}
          >
            <Gear className="size-3.5 shrink-0" />
            <span className="truncate">{t('common:nav.settings')}</span>
          </Button>

          {onOpenAdmin && !isLocalMode && user.role === 'admin' && (
            <Button
              size="sm"
              variant="ghost"
              className="h-7 shrink-0 justify-start gap-1.5 px-2 text-xs font-medium text-accent hover:bg-accent/10"
              onPress={() => {
                onCloseMobile?.();
                onOpenAdmin();
              }}
            >
              <ShieldKeyhole className="size-3.5 shrink-0" />
              <span className="truncate">{t('common:nav.admin')}</span>
            </Button>
          )}

          {onLogout && (
            <Tooltip delay={350}>
              <Tooltip.Trigger>
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label={t('common:nav.logout')}
                  className="size-7 min-w-7 shrink-0 text-muted hover:text-danger"
                  onPress={() => {
                    onCloseMobile?.();
                    onLogout();
                  }}
                >
                  <ArrowRightFromSquare className="size-3.5" />
                </Button>
              </Tooltip.Trigger>
              <Tooltip.Content>
                <p className="text-xs">{t('common:nav.logout')}</p>
              </Tooltip.Content>
            </Tooltip>
          )}
        </div>
      </div>

      {/* Create Custom Folder Modal */}
      <Modal.Backdrop isOpen={createOpen} variant="opaque" onOpenChange={setCreateOpen}>
        <Modal.Container size="sm">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>{t('mail:customFolders.createTitle')}</Modal.Heading>
            </Modal.Header>
            <form onSubmit={(e) => void handleCreateFolder(e)}>
              <Modal.Body className="space-y-3">
                {accounts.length > 1 && (
                  <Select
                    fullWidth
                    variant="secondary"
                    value={createAccountId || null}
                    onChange={(k) => setCreateAccountId(String(k ?? ''))}
                  >
                    <HeroLabel>{t('mail:customFolders.accountLabel')}</HeroLabel>
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        {accounts.map((acc) => (
                          <ListBox.Item key={acc.id} id={acc.id} textValue={acc.email}>
                            <span className="size-2 rounded-full" style={{ backgroundColor: acc.color_hex }} />
                            <HeroLabel>{acc.email}</HeroLabel>
                          </ListBox.Item>
                        ))}
                      </ListBox>
                    </Select.Popover>
                  </Select>
                )}
                <TextField
                  isRequired
                  name="folder-name"
                  value={createName}
                  onChange={setCreateName}
                >
                  <HeroLabel>{t('mail:customFolders.nameLabel')}</HeroLabel>
                  <Input
                    autoFocus
                    variant="secondary"
                    placeholder={t('mail:customFolders.namePlaceholder')}
                  />
                </TextField>
              </Modal.Body>
              <Modal.Footer>
                <Button size="sm" variant="tertiary" onPress={() => setCreateOpen(false)}>
                  {t('common:cancel')}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  type="submit"
                  isPending={savingFolder}
                  isDisabled={!createName.trim()}
                >
                  {t('common:create')}
                </Button>
              </Modal.Footer>
            </form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Rename Custom Folder Modal */}
      <Modal.Backdrop
        isOpen={Boolean(renamingFolder)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setRenamingFolder(null);
        }}
      >
        <Modal.Container size="sm">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>{t('mail:customFolders.renameTitle')}</Modal.Heading>
            </Modal.Header>
            <form onSubmit={(e) => void handleRenameFolder(e)}>
              <Modal.Body>
                <TextField
                  isRequired
                  name="rename-folder-name"
                  value={renameValue}
                  onChange={setRenameValue}
                >
                  <HeroLabel>{t('mail:customFolders.nameLabel')}</HeroLabel>
                  <Input autoFocus variant="secondary" />
                </TextField>
              </Modal.Body>
              <Modal.Footer>
                <Button size="sm" variant="tertiary" onPress={() => setRenamingFolder(null)}>
                  {t('common:cancel')}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  type="submit"
                  isPending={savingFolder}
                  isDisabled={!renameValue.trim()}
                >
                  {t('common:save')}
                </Button>
              </Modal.Footer>
            </form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* Delete Custom Folder Confirm Dialog */}
      <AlertDialog.Backdrop
        isOpen={Boolean(deletingFolder)}
        variant="opaque"
        onOpenChange={(open) => {
          if (!open) setDeletingFolder(null);
        }}
      >
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>
                {t('mail:customFolders.deleteTitle', { name: deletingFolder?.display_name ?? '' })}
              </AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-xs leading-relaxed text-muted">
              {t('mail:customFolders.deleteDesc')}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                {t('common:cancel')}
              </Button>
              <Button
                variant="danger"
                isPending={deletingBusy}
                onPress={() => void handleDeleteFolder()}
              >
                {t('mail:customFolders.deleteAction')}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}

export const Sidebar = memo(function Sidebar({
  desktopOpen,
  mobileOpen,
  onToggleDesktop,
  onMobileOpenChange,
  ...rest
}: SidebarProps) {
  const { t } = useTranslation(['mail']);
  return (
    <>
      {/* 桌面端双模侧边栏：纯 CSS 宽过渡（复刻 HeroUI Pro sidebar.css，无 JS rAF 阻塞） */}
      <aside
        data-state={desktopOpen ? 'expanded' : 'collapsed'}
        className={cn(
          'no-print hidden h-full shrink-0 overflow-hidden border-r border-border/60 bg-background transition-[width] duration-200 ease-[cubic-bezier(0.23,1,0.32,1)] md:block',
          desktopOpen ? 'w-[260px]' : 'w-[60px]',
        )}
      >
        <SidebarInner
          {...rest}
          idPrefix="desktop-"
          collapsed={!desktopOpen}
          onCollapse={onToggleDesktop}
        />
      </aside>

      {/* 移动端 HeroUI Drawer 左侧抽屉 */}
      <Drawer.Backdrop isOpen={mobileOpen} variant="opaque" onOpenChange={onMobileOpenChange}>
        <Drawer.Content placement="left">
          <Drawer.Dialog
            aria-label={t('mail:sidebar.navMenuAria')}
            className="bryfo-safe-area-shell w-[280px] max-w-[85vw] p-0 sm:w-[280px]"
            style={{ touchAction: 'pan-y' }}
          >
            <SidebarInner
              {...rest}
              idPrefix="mobile-"
              collapsed={false}
              onCollapse={() => onMobileOpenChange(false)}
              onCloseMobile={() => onMobileOpenChange(false)}
            />
          </Drawer.Dialog>
        </Drawer.Content>
      </Drawer.Backdrop>
    </>
  );
});
