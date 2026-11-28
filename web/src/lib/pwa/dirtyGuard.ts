import { useEffect } from 'react';

type DirtyCheck = () => boolean;

const dirtyGuards = new Set<DirtyCheck>();

/** Register a callback that reports whether the page currently has unsaved work. */
export function registerDirtyGuard(check: DirtyCheck): () => void {
  dirtyGuards.add(check);
  return () => {
    dirtyGuards.delete(check);
  };
}

/** React hook that marks the active view as dirty while `isDirty` is true. */
export function useDirtyGuard(isDirty: boolean): void {
  useEffect(() => {
    if (!isDirty) return undefined;
    return registerDirtyGuard(() => true);
  }, [isDirty]);
}

/** Return true if any registered guard reports unsaved work (or fails defensively). */
export function hasUnsavedWork(): boolean {
  for (const check of dirtyGuards) {
    try {
      if (check()) return true;
    } catch {
      return true;
    }
  }
  return false;
}

export function resetDirtyGuardsForTest(): void {
  dirtyGuards.clear();
}
