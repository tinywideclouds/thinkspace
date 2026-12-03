import { Injectable, signal } from '@angular/core';

@Injectable({ providedIn: 'root' })
export class UiSettingsService {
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
}