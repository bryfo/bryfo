import type { KeyboardEvent } from 'react';

/**
 * Returns true only for a non-IME plain Enter keydown (no modifiers, not composing).
 * Includes the `keyCode === 229` guard for Safari's compositionend/keydown ordering bug.
 */
export function isPlainEnterSubmit(e: KeyboardEvent): boolean {
  if (e.key !== 'Enter') return false;
  if (e.shiftKey || e.ctrlKey || e.metaKey || e.altKey) return false;
  if (e.nativeEvent.isComposing || e.keyCode === 229) return false;
  return true;
}
