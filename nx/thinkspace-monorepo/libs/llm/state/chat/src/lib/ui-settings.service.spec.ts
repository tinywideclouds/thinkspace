import { TestBed } from '@angular/core/testing';
import { UiSettingsService } from './ui-settings.service';
import { describe, beforeEach, it, expect } from 'vitest';

describe('UiSettingsService', () => {
  let service: UiSettingsService;

  beforeEach(() => {
    try {
      localStorage.removeItem('thinkspace.asideHintDismissed');
      localStorage.removeItem('thinkspace.showNewSpaceGuide');
    } catch {
      // Ignore when localStorage is unavailable.
    }
    TestBed.configureTestingModule({
      providers: [UiSettingsService],
    });
    service = TestBed.inject(UiSettingsService);
  });

  it('initializes with 20 chat blocks, 10 digests, 2-layer DOM eviction settings, TOC Follow HUD, Aside defaults, chat guide toggle, and isFocusMode false', () => {
    expect(service).toBeTruthy();
    expect(service.pagination().size).toBe(20);
    expect(service.pagination().prefetchIndex).toBe(4);
    expect(service.digestLimit()).toBe(10);
    expect(service.eviction()).toEqual({
      residentBlocks: 40,
      bufferBlocks: 20,
      recheckTurns: 10,
    });
    expect(service.digestClickLoadsBlocks()).toBe(true);
    expect(service.tocFollowHud()).toBe(true);
    expect(service.isFocusMode()).toBe(false);
    expect(service.defaultAsideRejoinMode()).toBe('splice');
    expect(service.asideHintDismissed()).toBe(false);
    expect(service.showNewSpaceGuide()).toBe(true);
  });

  it('allows updating pagination, digest, TOC, focus mode, aside hint dismissal, and persisted chat guide preference', () => {
    service.pagination.set({ size: 30, prefetchIndex: 6 });
    service.digestLimit.set(15);
    service.tocFollowHud.set(false);
    service.isFocusMode.set(true);
    service.defaultAsideRejoinMode.set('aside_digest');
    service.dismissAsideHint();
    service.setShowNewSpaceGuide(false);

    expect(service.pagination().size).toBe(30);
    expect(service.digestLimit()).toBe(15);
    expect(service.tocFollowHud()).toBe(false);
    expect(service.isFocusMode()).toBe(true);
    expect(service.defaultAsideRejoinMode()).toBe('aside_digest');
    expect(service.asideHintDismissed()).toBe(true);
    expect(service.showNewSpaceGuide()).toBe(false);
    expect(localStorage.getItem('thinkspace.showNewSpaceGuide')).toBe('false');
  });

  it('initializes with default tag filter and bulk action bar settings', () => {
    expect(service.tagFilterMode()).toBe('visual');
    expect(service.bulkActionBarPosition()).toBe('top');
  });
});