import { Injectable, signal } from '@angular/core';
import { BranchJoinMode } from '@org/llm-core-facade';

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

  /** Chat pagination settings (load up to 20 chat blocks per page; prefetch at index 4) */
  public pagination = signal({ size: 20, prefetchIndex: 4 });
  /** Maximum digests fetched initially for the Table of Contents drawer */
  public digestLimit = signal<number>(10);
  /** 2-layer DOM eviction: core resident window + outer hysteresis margin before trimming */
  public eviction = signal({
    residentBlocks: 40,
    bufferBlocks: 20,
    recheckTurns: 10,
  });
  /** Whether clicking an expanded digest loads unloaded chat blocks (vs scrolling only if mounted) */
  public digestClickLoadsBlocks = signal<boolean>(true);
  /** Whether the left TOC dynamically highlights/groups chapters matching the Focus HUD */
  public tocFollowHud = signal<boolean>(true);
  /** Distraction-free Full Focus mode (suppresses outer shell chrome & fades turn badges to hover) */
  public isFocusMode = signal<boolean>(false);
  public tagFilterMode = signal<'visual' | 'context'>('visual');
  public bulkActionBarPosition = signal<'top' | 'bottom'>('top');

  /** Preferred default merge mode when rejoining an Aside conversation lane onto the primary branch */
  public defaultAsideRejoinMode = signal<BranchJoinMode>('splice');
  /** One-time subtle onboarding hint shown when a primary turn runs while Aside is closed */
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