import { Injectable, signal } from '@angular/core';
import { BranchJoinMode } from '@org/llm-domain-chat';

const ASIDE_HINT_DISMISSED_STORAGE_KEY = 'thinkspace.asideHintDismissed';
const SHOW_NEW_SPACE_GUIDE_STORAGE_KEY = 'thinkspace.showNewSpaceGuide';

function readStoredBoolean(
  key: string,
  defaultValue: boolean
): { value: boolean; storageAvailable: boolean } {
  if (typeof localStorage === 'undefined') {
    return { value: defaultValue, storageAvailable: false };
  }
  try {
    const raw = localStorage.getItem(key);
    if (raw === null) {
      return { value: defaultValue, storageAvailable: true };
    }
    return { value: raw === 'true', storageAvailable: true };
  } catch (error) {
    console.warn(`[UiSettingsService] Failed reading ${key} from localStorage:`, error);
    return { value: defaultValue, storageAvailable: false };
  }
}

@Injectable({ providedIn: 'root' })
export class UiSettingsService {
  private readonly initialAsideHint = readStoredBoolean(ASIDE_HINT_DISMISSED_STORAGE_KEY, false);
  private readonly initialNewSpaceGuide = readStoredBoolean(SHOW_NEW_SPACE_GUIDE_STORAGE_KEY, true);
  private storageAvailable =
    this.initialAsideHint.storageAvailable &&
    this.initialNewSpaceGuide.storageAvailable;

  public pagination = signal({ size: 20, prefetchIndex: 4 });
  public digestLimit = signal<number>(10);
  public eviction = signal({
    residentBlocks: 40,
    bufferBlocks: 20,
    recheckTurns: 10,
  });
  public digestClickLoadsBlocks = signal<boolean>(true);
  public tocFollowHud = signal<boolean>(true);
  public isFocusMode = signal<boolean>(false);
  public tagFilterMode = signal<'visual' | 'context'>('visual');
  public bulkActionBarPosition = signal<'top' | 'bottom'>('top');

  public defaultAsideRejoinMode = signal<BranchJoinMode>('splice');
  public asideHintDismissed = signal<boolean>(this.initialAsideHint.value);
  public showNewSpaceGuide = signal<boolean>(this.initialNewSpaceGuide.value);

  private persistBoolean(key: string, value: boolean): void {
    if (!this.storageAvailable) {
      return;
    }
    try {
      localStorage.setItem(key, value ? 'true' : 'false');
    } catch (error) {
      this.storageAvailable = false;
      console.warn(`[UiSettingsService] Failed persisting ${key} to localStorage:`, error);
    }
  }

  public dismissAsideHint(): void {
    this.asideHintDismissed.set(true);
    this.persistBoolean(ASIDE_HINT_DISMISSED_STORAGE_KEY, true);
  }

  public setShowNewSpaceGuide(show: boolean): void {
    this.showNewSpaceGuide.set(show);
    this.persistBoolean(SHOW_NEW_SPACE_GUIDE_STORAGE_KEY, show);
  }
}