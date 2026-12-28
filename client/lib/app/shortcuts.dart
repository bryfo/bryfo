import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../core/l10n/l10n.dart';
import '../core/theme/theme.dart';

// ---------------------------------------------------------------------------
// Intents
// ---------------------------------------------------------------------------

class NextThreadIntent extends Intent {
  const NextThreadIntent();
}

class PreviousThreadIntent extends Intent {
  const PreviousThreadIntent();
}

class ArchiveThreadIntent extends Intent {
  const ArchiveThreadIntent();
}

class StarThreadIntent extends Intent {
  const StarThreadIntent();
}

class TrashThreadIntent extends Intent {
  const TrashThreadIntent();
}

class ReplyIntent extends Intent {
  const ReplyIntent();
}

class ReplyAllIntent extends Intent {
  const ReplyAllIntent();
}

class ForwardIntent extends Intent {
  const ForwardIntent();
}

class ComposeIntent extends Intent {
  const ComposeIntent();
}

class FocusSearchIntent extends Intent {
  const FocusSearchIntent();
}

class CommandPaletteIntent extends Intent {
  const CommandPaletteIntent();
}

class WorkspaceSwitcherIntent extends Intent {
  const WorkspaceSwitcherIntent();
}

class SwitchWorkspaceIndexIntent extends Intent {
  const SwitchWorkspaceIndexIntent(this.index);
  final int index; // 0-based
}

/// Checks whether the currently focused widget is an editable text input so
/// single-key shortcuts (`j`, `k`, `e`, `s`, `r`, `a`, `f`, `c`, `/`) never
/// hijack typing.
bool isEditableFocusActive() {
  final focus = FocusManager.instance.primaryFocus;
  final ctx = focus?.context;
  if (ctx == null) return false;
  if (ctx.widget is EditableText) return true;
  return ctx.findAncestorWidgetOfExactType<EditableText>() != null;
}

/// Desktop keyboard shortcut wrapper for Bryfo's mail workspace.
class BryfoShortcuts extends StatelessWidget {
  const BryfoShortcuts({
    super.key,
    required this.child,
    this.onNextThread,
    this.onPreviousThread,
    this.onArchive,
    this.onStar,
    this.onTrash,
    this.onReply,
    this.onReplyAll,
    this.onForward,
    this.onCompose,
    this.onFocusSearch,
    this.onOpenCommandPalette,
    this.onOpenWorkspaceSwitcher,
    this.onSwitchWorkspaceIndex,
  });

  final Widget child;
  final VoidCallback? onNextThread;
  final VoidCallback? onPreviousThread;
  final VoidCallback? onArchive;
  final VoidCallback? onStar;
  final VoidCallback? onTrash;
  final VoidCallback? onReply;
  final VoidCallback? onReplyAll;
  final VoidCallback? onForward;
  final VoidCallback? onCompose;
  final VoidCallback? onFocusSearch;
  final VoidCallback? onOpenCommandPalette;
  final VoidCallback? onOpenWorkspaceSwitcher;
  final ValueChanged<int>? onSwitchWorkspaceIndex;

  void _guardPlainKey(VoidCallback? fn) {
    if (fn == null || isEditableFocusActive()) return;
    fn();
  }

  @override
  Widget build(BuildContext context) {
    final shortcuts = <ShortcutActivator, Intent>{
      // Plain navigation & triage keys
      const SingleActivator(LogicalKeyboardKey.keyJ): const NextThreadIntent(),
      const SingleActivator(LogicalKeyboardKey.keyK): const PreviousThreadIntent(),
      const SingleActivator(LogicalKeyboardKey.keyE): const ArchiveThreadIntent(),
      const SingleActivator(LogicalKeyboardKey.keyS): const StarThreadIntent(),
      const SingleActivator(LogicalKeyboardKey.delete): const TrashThreadIntent(),
      const SingleActivator(LogicalKeyboardKey.digit3, shift: true):
          const TrashThreadIntent(),
      const SingleActivator(LogicalKeyboardKey.keyR): const ReplyIntent(),
      const SingleActivator(LogicalKeyboardKey.keyA): const ReplyAllIntent(),
      const SingleActivator(LogicalKeyboardKey.keyF): const ForwardIntent(),
      const SingleActivator(LogicalKeyboardKey.keyC): const ComposeIntent(),
      const SingleActivator(LogicalKeyboardKey.slash): const FocusSearchIntent(),

      // Command palette (Cmd/Ctrl+K)
      const SingleActivator(LogicalKeyboardKey.keyK, meta: true):
          const CommandPaletteIntent(),
      const SingleActivator(LogicalKeyboardKey.keyK, control: true):
          const CommandPaletteIntent(),

      // Workspace switcher (Cmd/Ctrl+Shift+M)
      const SingleActivator(LogicalKeyboardKey.keyM, meta: true, shift: true):
          const WorkspaceSwitcherIntent(),
      const SingleActivator(LogicalKeyboardKey.keyM, control: true, shift: true):
          const WorkspaceSwitcherIntent(),

      // Quick workspace switching (Cmd/Ctrl+1..9)
      for (var i = 0; i < 9; i++) ...{
        SingleActivator(
          LogicalKeyboardKey(LogicalKeyboardKey.digit1.keyId + i),
          meta: true,
        ): SwitchWorkspaceIndexIntent(i),
        SingleActivator(
          LogicalKeyboardKey(LogicalKeyboardKey.digit1.keyId + i),
          control: true,
        ): SwitchWorkspaceIndexIntent(i),
      },
    };

    return Shortcuts(
      shortcuts: shortcuts,
      child: Actions(
        actions: <Type, Action<Intent>>{
          NextThreadIntent: CallbackAction<NextThreadIntent>(
            onInvoke: (_) {
              _guardPlainKey(onNextThread);
              return null;
            },
          ),
          PreviousThreadIntent: CallbackAction<PreviousThreadIntent>(
            onInvoke: (_) {
              _guardPlainKey(onPreviousThread);
              return null;
            },
          ),
          ArchiveThreadIntent: CallbackAction<ArchiveThreadIntent>(
            onInvoke: (_) {
              _guardPlainKey(onArchive);
              return null;
            },
          ),
          StarThreadIntent: CallbackAction<StarThreadIntent>(
            onInvoke: (_) {
              _guardPlainKey(onStar);
              return null;
            },
          ),
          TrashThreadIntent: CallbackAction<TrashThreadIntent>(
            onInvoke: (_) {
              _guardPlainKey(onTrash);
              return null;
            },
          ),
          ReplyIntent: CallbackAction<ReplyIntent>(
            onInvoke: (_) {
              _guardPlainKey(onReply);
              return null;
            },
          ),
          ReplyAllIntent: CallbackAction<ReplyAllIntent>(
            onInvoke: (_) {
              _guardPlainKey(onReplyAll);
              return null;
            },
          ),
          ForwardIntent: CallbackAction<ForwardIntent>(
            onInvoke: (_) {
              _guardPlainKey(onForward);
              return null;
            },
          ),
          ComposeIntent: CallbackAction<ComposeIntent>(
            onInvoke: (_) {
              _guardPlainKey(onCompose);
              return null;
            },
          ),
          FocusSearchIntent: CallbackAction<FocusSearchIntent>(
            onInvoke: (_) {
              _guardPlainKey(onFocusSearch);
              return null;
            },
          ),
          CommandPaletteIntent: CallbackAction<CommandPaletteIntent>(
            onInvoke: (_) {
              onOpenCommandPalette?.call();
              return null;
            },
          ),
          WorkspaceSwitcherIntent: CallbackAction<WorkspaceSwitcherIntent>(
            onInvoke: (_) {
              onOpenWorkspaceSwitcher?.call();
              return null;
            },
          ),
          SwitchWorkspaceIndexIntent: CallbackAction<SwitchWorkspaceIndexIntent>(
            onInvoke: (intent) {
              onSwitchWorkspaceIndex?.call(intent.index);
              return null;
            },
          ),
        },
        child: Focus(autofocus: false, child: child),
      ),
    );
  }
}

/// Entry displayed inside [CommandPaletteDialog].
@immutable
class CommandPaletteAction {
  const CommandPaletteAction({
    required this.id,
    required this.label,
    required this.onSelected,
    this.subtitle,
    this.shortcut,
    this.icon = Icons.arrow_forward_rounded,
    this.keywords = const [],
  });

  final String id;
  final String label;
  final String? subtitle;
  final String? shortcut;
  final IconData icon;
  final List<String> keywords;
  final VoidCallback onSelected;
}

/// Keyboard-driven Command Palette dialog (`Cmd/Ctrl+K`).
class CommandPaletteDialog extends StatefulWidget {
  const CommandPaletteDialog({
    super.key,
    required this.actions,
  });

  final List<CommandPaletteAction> actions;

  static Future<void> show(
    BuildContext context, {
    required List<CommandPaletteAction> actions,
  }) {
    return showDialog<void>(
      context: context,
      barrierColor: Colors.black.withValues(alpha: 0.45),
      builder: (_) => CommandPaletteDialog(actions: actions),
    );
  }

  @override
  State<CommandPaletteDialog> createState() => _CommandPaletteDialogState();
}

class _CommandPaletteDialogState extends State<CommandPaletteDialog> {
  final TextEditingController _queryCtrl = TextEditingController();
  int _selectedIndex = 0;

  @override
  void dispose() {
    _queryCtrl.dispose();
    super.dispose();
  }

  List<CommandPaletteAction> get _filtered {
    final q = _queryCtrl.text.trim().toLowerCase();
    if (q.isEmpty) return widget.actions;
    return widget.actions.where((a) {
      if (a.label.toLowerCase().contains(q)) return true;
      if (a.subtitle != null && a.subtitle!.toLowerCase().contains(q)) {
        return true;
      }
      return a.keywords.any((k) => k.toLowerCase().contains(q));
    }).toList(growable: false);
  }

  void _execute(CommandPaletteAction action) {
    Navigator.pop(context);
    action.onSelected();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.bryfo;
    final s = AppStrings.maybeOf(context);
    final items = _filtered;
    final safeIdx = items.isEmpty ? 0 : _selectedIndex.clamp(0, items.length - 1);

    return Dialog(
      alignment: const Alignment(0, -0.35),
      insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 560, maxHeight: 420),
        child: CallbackShortcuts(
          bindings: <ShortcutActivator, VoidCallback>{
            const SingleActivator(LogicalKeyboardKey.arrowDown): () {
              if (items.isNotEmpty) {
                setState(() => _selectedIndex = (safeIdx + 1) % items.length);
              }
            },
            const SingleActivator(LogicalKeyboardKey.arrowUp): () {
              if (items.isNotEmpty) {
                setState(
                  () => _selectedIndex =
                      (safeIdx - 1 + items.length) % items.length,
                );
              }
            },
            const SingleActivator(LogicalKeyboardKey.enter): () {
              if (items.isNotEmpty) _execute(items[safeIdx]);
            },
          },
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(14, 10, 14, 8),
                child: TextField(
                  controller: _queryCtrl,
                  autofocus: true,
                  onChanged: (_) => setState(() => _selectedIndex = 0),
                  style: TextStyle(fontSize: 14, color: c.foreground),
                  decoration: InputDecoration(
                    hintText: s.isZh ? '输入命令或跳转视图...' : 'Type a command or jump to...',
                    prefixIcon: Icon(Icons.search_rounded, size: 18, color: c.muted),
                    border: InputBorder.none,
                    enabledBorder: InputBorder.none,
                    focusedBorder: InputBorder.none,
                    filled: false,
                  ),
                ),
              ),
              Divider(color: c.separator, height: 1),
              Flexible(
                child: items.isEmpty
                    ? Padding(
                        padding: const EdgeInsets.all(24),
                        child: Text(
                          s.noResults,
                          textAlign: TextAlign.center,
                          style: TextStyle(fontSize: 13, color: c.muted),
                        ),
                      )
                    : ListView.builder(
                        shrinkWrap: true,
                        padding: const EdgeInsets.symmetric(vertical: 6),
                        itemCount: items.length,
                        itemBuilder: (context, index) {
                          final action = items[index];
                          final active = index == safeIdx;
                          return Material(
                            color: active ? c.activePillBg : Colors.transparent,
                            child: InkWell(
                              onTap: () => _execute(action),
                              onHover: (hovered) {
                                if (hovered) {
                                  setState(() => _selectedIndex = index);
                                }
                              },
                              child: Padding(
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 14,
                                  vertical: 9,
                                ),
                                child: Row(
                                  children: [
                                    Icon(
                                      action.icon,
                                      size: 16,
                                      color: active ? c.foreground : c.muted,
                                    ),
                                    const SizedBox(width: 10),
                                    Expanded(
                                      child: Column(
                                        crossAxisAlignment:
                                            CrossAxisAlignment.start,
                                        children: [
                                          Text(
                                            action.label,
                                            style: TextStyle(
                                              fontSize: 13,
                                              fontWeight: active
                                                  ? FontWeight.w600
                                                  : FontWeight.w400,
                                              color: c.foreground,
                                            ),
                                          ),
                                          if (action.subtitle != null)
                                            Text(
                                              action.subtitle!,
                                              style: TextStyle(
                                                fontSize: 11.5,
                                                color: c.muted,
                                              ),
                                            ),
                                        ],
                                      ),
                                    ),
                                    if (action.shortcut != null)
                                      Container(
                                        padding: const EdgeInsets.symmetric(
                                          horizontal: 6,
                                          vertical: 2,
                                        ),
                                        decoration: BoxDecoration(
                                          color: c.surfaceSecondary,
                                          borderRadius:
                                              BorderRadius.circular(5),
                                          border: Border.all(
                                            color: c.border.withValues(alpha: 0.4),
                                            width: 1,
                                          ),
                                        ),
                                        child: Text(
                                          action.shortcut!,
                                          style: BryfoTypography.monoMeta(
                                            c,
                                            fontSize: 11,
                                            color: c.muted,
                                          ),
                                        ),
                                      ),
                                  ],
                                ),
                              ),
                            ),
                          );
                        },
                      ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
