export const UI_PREFERENCES_STORAGE_KEY = 'thinkspace.ui.preferences.v1';

export const LEGACY_FILE_VIEWER_FONT_SCALE_KEY = 'ui.fileViewer.fontScale';
export const LEGACY_FILE_VIEWER_PANEL_ZOOM_KEY = 'ui.fileViewer.panelZoom';
export const LEGACY_RIGHT_PANEL_STORAGE_KEY = 'llm.shell.rightPanelOpen';

export type FileViewerContentCategory = 'markdown' | 'html' | 'code';
export type FileViewerDefaultTextMode = 'preview' | 'new';
export type FileViewerDefaultCodeMode = 'new' | 'split';

export interface PinnedWorkbenchFile {
  path: string;
  ref: string;
}

export interface UiPreferencesDocument {
  version: 1;
  fileViewer: {
    fontScale: number;
    panelZoom: number;
    defaultModes: {
      markdown: FileViewerDefaultTextMode;
      html: FileViewerDefaultTextMode;
      code: FileViewerDefaultCodeMode;
    };
  };
  graph: {
    epicMonitorDocked: boolean;
    followBehavior: 'pan' | 'zoom-to-show';
  };
  shell: {
    rightPanelOpen: boolean;
  };
  workbench: {
    pinnedFilesBySpace: Record<string, PinnedWorkbenchFile[]>;
  };
}

export const MIN_FILE_VIEWER_FONT_SCALE = 75;
export const MAX_FILE_VIEWER_FONT_SCALE = 150;
export const MIN_FILE_VIEWER_PANEL_ZOOM = 80;
export const MAX_FILE_VIEWER_PANEL_ZOOM = 160;
export const MAX_PINNED_FILES_PER_SPACE = 20;

export function makePinnedFileKey(path: string, ref = 'main'): string {
  const cleanRef = (ref || '').trim() || 'main';
  const cleanPath = (path || '').trim();
  return `${cleanRef}::${cleanPath}`;
}

export function createDefaultUiPreferences(): UiPreferencesDocument {
  return {
    version: 1,
    fileViewer: {
      fontScale: 100,
      panelZoom: 100,
      defaultModes: {
        markdown: 'preview',
        html: 'new',
        code: 'new',
      },
    },
    graph: {
      epicMonitorDocked: true,
      followBehavior: 'zoom-to-show',
    },
    shell: {
      rightPanelOpen: true,
    },
    workbench: {
      pinnedFilesBySpace: {},
    },
  };
}

function clampInt(value: unknown, min: number, max: number, fallback: number): number {
  const num = typeof value === 'number' ? value : Number(value);
  if (!Number.isFinite(num)) {
    return fallback;
  }
  return Math.min(max, Math.max(min, Math.round(num)));
}

function parseTextMode(
  raw: unknown,
  fallback: FileViewerDefaultTextMode
): FileViewerDefaultTextMode {
  return raw === 'preview' || raw === 'new' ? raw : fallback;
}

function parseCodeMode(
  raw: unknown,
  fallback: FileViewerDefaultCodeMode
): FileViewerDefaultCodeMode {
  return raw === 'split' || raw === 'new' ? raw : fallback;
}

function sanitizePinnedFilesBySpace(
  raw: unknown
): Record<string, PinnedWorkbenchFile[]> {
  if (!raw || typeof raw !== 'object') {
    return {};
  }

  const out: Record<string, PinnedWorkbenchFile[]> = {};
  for (const [spaceId, entries] of Object.entries(raw as Record<string, unknown>)) {
    const cleanSpace = spaceId.trim();
    if (!cleanSpace || !Array.isArray(entries)) {
      continue;
    }

    const seen = new Set<string>();
    const list: PinnedWorkbenchFile[] = [];
    for (const item of entries) {
      if (!item || typeof item !== 'object') continue;
      const rec = item as Record<string, unknown>;
      const path = typeof rec['path'] === 'string' ? rec['path'].trim() : '';
      const ref =
        typeof rec['ref'] === 'string' && rec['ref'].trim()
          ? rec['ref'].trim()
          : 'main';
      if (!path) continue;
      const key = makePinnedFileKey(path, ref);
      if (seen.has(key)) continue;
      seen.add(key);
      list.push({ path, ref });
      if (list.length >= MAX_PINNED_FILES_PER_SPACE) {
        break;
      }
    }

    if (list.length > 0) {
      out[cleanSpace] = list;
    }
  }

  return out;
}

function readLegacyOverrides(
  storage: Pick<Storage, 'getItem'> | undefined,
  defaults: UiPreferencesDocument
): UiPreferencesDocument {
  if (!storage) {
    return defaults;
  }

  let fontScale = defaults.fileViewer.fontScale;
  let panelZoom = defaults.fileViewer.panelZoom;
  let rightPanelOpen = defaults.shell.rightPanelOpen;

  try {
    const legacyFont = storage.getItem(LEGACY_FILE_VIEWER_FONT_SCALE_KEY);
    if (legacyFont !== null && legacyFont !== '') {
      fontScale = clampInt(
        Number(legacyFont),
        MIN_FILE_VIEWER_FONT_SCALE,
        MAX_FILE_VIEWER_FONT_SCALE,
        fontScale
      );
    }

    const legacyZoom = storage.getItem(LEGACY_FILE_VIEWER_PANEL_ZOOM_KEY);
    if (legacyZoom !== null && legacyZoom !== '') {
      panelZoom = clampInt(
        Number(legacyZoom),
        MIN_FILE_VIEWER_PANEL_ZOOM,
        MAX_FILE_VIEWER_PANEL_ZOOM,
        panelZoom
      );
    }

    const legacyRightPanel = storage.getItem(LEGACY_RIGHT_PANEL_STORAGE_KEY);
    if (legacyRightPanel === 'false') {
      rightPanelOpen = false;
    } else if (legacyRightPanel === 'true') {
      rightPanelOpen = true;
    }
  } catch {
    return defaults;
  }

  return {
    ...defaults,
    fileViewer: {
      ...defaults.fileViewer,
      fontScale,
      panelZoom,
    },
    shell: {
      ...defaults.shell,
      rightPanelOpen,
    },
  };
}

export function sanitizeUiPreferences(
  raw: unknown,
  fallback: UiPreferencesDocument = createDefaultUiPreferences()
): UiPreferencesDocument {
  if (!raw || typeof raw !== 'object') {
    return fallback;
  }

  const doc = raw as Record<string, unknown>;
  const fv =
    doc['fileViewer'] && typeof doc['fileViewer'] === 'object'
      ? (doc['fileViewer'] as Record<string, unknown>)
      : {};
  const modes =
    fv['defaultModes'] && typeof fv['defaultModes'] === 'object'
      ? (fv['defaultModes'] as Record<string, unknown>)
      : {};
  const gr =
    doc['graph'] && typeof doc['graph'] === 'object'
      ? (doc['graph'] as Record<string, unknown>)
      : {};
  const sh =
    doc['shell'] && typeof doc['shell'] === 'object'
      ? (doc['shell'] as Record<string, unknown>)
      : {};
  const wb =
    doc['workbench'] && typeof doc['workbench'] === 'object'
      ? (doc['workbench'] as Record<string, unknown>)
      : {};

  return {
    version: 1,
    fileViewer: {
      fontScale: clampInt(
        fv['fontScale'],
        MIN_FILE_VIEWER_FONT_SCALE,
        MAX_FILE_VIEWER_FONT_SCALE,
        fallback.fileViewer.fontScale
      ),
      panelZoom: clampInt(
        fv['panelZoom'],
        MIN_FILE_VIEWER_PANEL_ZOOM,
        MAX_FILE_VIEWER_PANEL_ZOOM,
        fallback.fileViewer.panelZoom
      ),
      defaultModes: {
        markdown: parseTextMode(
          modes['markdown'],
          fallback.fileViewer.defaultModes.markdown
        ),
        html: parseTextMode(modes['html'], fallback.fileViewer.defaultModes.html),
        code: parseCodeMode(modes['code'], fallback.fileViewer.defaultModes.code),
      },
    },
    graph: {
      epicMonitorDocked:
        typeof gr['epicMonitorDocked'] === 'boolean'
          ? gr['epicMonitorDocked']
          : fallback.graph.epicMonitorDocked,
      followBehavior:
        gr['followBehavior'] === 'pan' || gr['followBehavior'] === 'zoom-to-show'
          ? gr['followBehavior']
          : fallback.graph.followBehavior,
    },
    shell: {
      rightPanelOpen:
        typeof sh['rightPanelOpen'] === 'boolean'
          ? sh['rightPanelOpen']
          : fallback.shell.rightPanelOpen,
    },
    workbench: {
      pinnedFilesBySpace:
        wb['pinnedFilesBySpace'] !== undefined
          ? sanitizePinnedFilesBySpace(wb['pinnedFilesBySpace'])
          : fallback.workbench.pinnedFilesBySpace,
    },
  };
}

export function loadUiPreferences(
  storage: Pick<Storage, 'getItem'> | undefined = globalThis.localStorage
): UiPreferencesDocument {
  const defaults = createDefaultUiPreferences();
  if (!storage) {
    return defaults;
  }

  const withLegacy = readLegacyOverrides(storage, defaults);

  try {
    const rawJson = storage.getItem(UI_PREFERENCES_STORAGE_KEY);
    if (!rawJson) {
      return withLegacy;
    }
    return sanitizeUiPreferences(JSON.parse(rawJson), withLegacy);
  } catch {
    return withLegacy;
  }
}

export function saveUiPreferences(
  next: UiPreferencesDocument,
  storage: Pick<Storage, 'setItem'> | undefined = globalThis.localStorage
): UiPreferencesDocument {
  const sanitized = sanitizeUiPreferences(next);
  if (!storage) {
    return sanitized;
  }
  try {
    storage.setItem(UI_PREFERENCES_STORAGE_KEY, JSON.stringify(sanitized));
  } catch {
    // Ignore storage quota or restricted context errors
  }
  return sanitized;
}

export function patchUiPreferences(
  updater: (current: UiPreferencesDocument) => UiPreferencesDocument,
  storage: Pick<Storage, 'getItem' | 'setItem'> | undefined = globalThis.localStorage
): UiPreferencesDocument {
  const current = loadUiPreferences(storage);
  return saveUiPreferences(updater(current), storage);
}