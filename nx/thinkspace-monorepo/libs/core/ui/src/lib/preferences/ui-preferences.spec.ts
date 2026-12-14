import { describe, beforeEach, it, expect } from 'vitest';
import {
  LEGACY_FILE_VIEWER_FONT_SCALE_KEY,
  LEGACY_FILE_VIEWER_PANEL_ZOOM_KEY,
  LEGACY_RIGHT_PANEL_STORAGE_KEY,
  UI_PREFERENCES_STORAGE_KEY,
  loadUiPreferences,
  makePinnedFileKey,
  patchUiPreferences,
} from './ui-preferences';

describe('ui-preferences', () => {
  beforeEach(() => {
    globalThis.localStorage?.removeItem(UI_PREFERENCES_STORAGE_KEY);
    globalThis.localStorage?.removeItem(LEGACY_FILE_VIEWER_FONT_SCALE_KEY);
    globalThis.localStorage?.removeItem(LEGACY_FILE_VIEWER_PANEL_ZOOM_KEY);
    globalThis.localStorage?.removeItem(LEGACY_RIGHT_PANEL_STORAGE_KEY);
  });

  it('returns defaults when localStorage is empty, deduplicates pinned workbench files per space, and clamps out-of-range updates', () => {
    expect(makePinnedFileKey('docs/hymn.md', '')).toBe('main::docs/hymn.md');

    const initial = loadUiPreferences();
    expect(initial.fileViewer.fontScale).toBe(100);
    expect(initial.fileViewer.panelZoom).toBe(100);
    expect(initial.fileViewer.defaultModes.markdown).toBe('preview');
    expect(initial.workbench.pinnedFilesBySpace).toEqual({});

    const updated = patchUiPreferences((cur) => ({
      ...cur,
      fileViewer: {
        ...cur.fileViewer,
        fontScale: 999,
        panelZoom: 20,
        defaultModes: {
          ...cur.fileViewer.defaultModes,
          markdown: 'new',
        },
      },
      shell: {
        ...cur.shell,
        rightPanelOpen: false,
      },
      workbench: {
        pinnedFilesBySpace: {
          'epic-nodes': [
            { path: 'docs/hymn.md', ref: 'main' },
            { path: 'docs/hymn.md', ref: 'main' },
            { path: 'docs/hymn.md', ref: 'proposal-cand-2' },
          ],
        },
      },
    }));

    expect(updated.fileViewer.fontScale).toBe(150);
    expect(updated.fileViewer.panelZoom).toBe(80);
    expect(updated.fileViewer.defaultModes.markdown).toBe('new');
    expect(updated.shell.rightPanelOpen).toBe(false);
    expect(updated.workbench.pinnedFilesBySpace['epic-nodes']).toEqual([
      { path: 'docs/hymn.md', ref: 'main' },
      { path: 'docs/hymn.md', ref: 'proposal-cand-2' },
    ]);

    const reloaded = loadUiPreferences();
    expect(reloaded).toEqual(updated);
  });

  it('transparently migrates legacy scattered localStorage keys when structured document is absent', () => {
    globalThis.localStorage?.setItem(LEGACY_FILE_VIEWER_FONT_SCALE_KEY, '120');
    globalThis.localStorage?.setItem(LEGACY_FILE_VIEWER_PANEL_ZOOM_KEY, '130');
    globalThis.localStorage?.setItem(LEGACY_RIGHT_PANEL_STORAGE_KEY, 'false');

    const migrated = loadUiPreferences();
    expect(migrated.fileViewer.fontScale).toBe(120);
    expect(migrated.fileViewer.panelZoom).toBe(130);
    expect(migrated.shell.rightPanelOpen).toBe(false);
  });
});