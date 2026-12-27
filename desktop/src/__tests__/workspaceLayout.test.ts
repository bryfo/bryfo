import { describe, expect, it, vi } from 'vitest';

vi.mock('electron', () => ({
  app: {
    getLocale: () => 'en-US',
    getVersion: () => '0.1.0',
  },
  nativeTheme: {
    shouldUseDarkColors: false,
  },
  session: {
    fromPartition: vi.fn(),
  },
  shell: {
    openExternal: vi.fn(),
  },
  WebContentsView: vi.fn(),
}));

import {
  computeRailVisible,
  computeWorkspaceViewBounds,
  SHELL_RAIL_WIDTH,
  SHELL_TITLEBAR_HEIGHT,
} from '../main/workspaceManager';

describe('computeRailVisible', () => {
  it('never shows the rail during onboarding', () => {
    expect(computeRailVisible(false, 'always', 3)).toBe(false);
    expect(computeRailVisible(false, 'auto', 3)).toBe(false);
    expect(computeRailVisible(false, 'always', 0)).toBe(false);
  });

  it('auto-hides the rail when there is only one workspace', () => {
    expect(computeRailVisible(true, 'auto', 0)).toBe(false);
    expect(computeRailVisible(true, 'auto', 1)).toBe(false);
  });

  it('shows the rail in auto mode when multiple workspaces exist', () => {
    expect(computeRailVisible(true, 'auto', 2)).toBe(true);
    expect(computeRailVisible(true, 'auto', 5)).toBe(true);
  });

  it('always shows the rail after onboarding when railMode is always', () => {
    expect(computeRailVisible(true, 'always', 1)).toBe(true);
    expect(computeRailVisible(true, 'always', 2)).toBe(true);
  });
});

describe('computeWorkspaceViewBounds', () => {
  it('offsets y by titlebar height and uses full width when the rail is hidden', () => {
    expect(SHELL_TITLEBAR_HEIGHT).toBe(36);
    expect(computeWorkspaceViewBounds({ width: 1280, height: 800 }, false)).toEqual({
      x: 0,
      y: 36,
      width: 1280,
      height: 764,
    });
  });

  it('offsets x by rail width and y by titlebar height when the rail is visible', () => {
    expect(SHELL_RAIL_WIDTH).toBe(56);
    expect(computeWorkspaceViewBounds({ width: 1280, height: 800 }, true)).toEqual({
      x: 56,
      y: 36,
      width: 1224,
      height: 764,
    });
  });

  it('clamps width and height to zero for tiny bounds', () => {
    expect(computeWorkspaceViewBounds({ width: 20, height: 10 }, true)).toEqual({
      x: 56,
      y: 36,
      width: 0,
      height: 0,
    });
  });
});
