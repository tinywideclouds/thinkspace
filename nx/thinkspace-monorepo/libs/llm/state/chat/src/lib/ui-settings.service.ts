import { Injectable, signal } from '@angular/core';
import { BranchJoinMode } from '@org/llm-domain-chat';

const ASIDE_HINT_DISMISSED_STORAGE_KEY = 'thinkspace.asideHintDismissed';

function readInitialAsideHintDismissed(): {
  dismissed: boolean;
  storageAvailable: boolean;
} {
  if (typeof localStorage === 'undefined') {
    return { dismissed: false, storageAvailable: false };
  }
  try {
    return {
      dismissed: localStorage.getItem(ASIDE_HINT_DISMISSED_STORAGE_KEY) === 'true',
      storageAvailable: true,
    };
  } catch (error) {
    console.warn('[UiSettingsService] Failed reading Aside hint state from localStorage:', error);
    return { dismissed: false, storageAvailable: false };
  }
}

@Injectable({ providedIn: 'root' })
export class UiSettingsService {
  private readonly initialHintState = readInitialAsideHintDismissed();
  private storageAvailable = this.initialHintState.storageAvailable;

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
  public asideHintDismissed = signal<boolean>(this.initialHintState.dismissed);

  public dismissAsideHint(): void {
    this.asideHintDismissed.set(true);
    if (!this.storageAvailable) {
      return;
    }
    try {
      localStorage.setItem(ASIDE_HINT_DISMISSED_STORAGE_KEY, 'true');
    } catch (error) {
      this.storageAvailable = false;
      console.warn('[UiSettingsService] Failed persisting Aside hint dismissal to localStorage:', error);
    }
  }
}