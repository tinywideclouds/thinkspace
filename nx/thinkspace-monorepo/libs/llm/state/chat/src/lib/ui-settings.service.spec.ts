import { TestBed } from '@angular/core/testing';
import { UiSettingsService } from './ui-settings.service';
import { describe, beforeEach, it, expect } from 'vitest';

describe('UiSettingsService', () => {
  let service: UiSettingsService;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [UiSettingsService],
    });
    service = TestBed.inject(UiSettingsService);
  });

  it('initializes with 20 chat blocks, 10 digests, 2-layer DOM eviction settings, TOC Follow HUD, and isFocusMode false', () => {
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
  });

  it('allows updating pagination, digest, TOC, and focus mode settings', () => {
    service.pagination.set({ size: 30, prefetchIndex: 6 });
    service.digestLimit.set(15);
    service.tocFollowHud.set(false);
    service.isFocusMode.set(true);
    expect(service.pagination().size).toBe(30);
    expect(service.digestLimit()).toBe(15);
    expect(service.tocFollowHud()).toBe(false);
    expect(service.isFocusMode()).toBe(true);
  });

  it('initializes with default tag filter and bulk action bar settings', () => {
    expect(service.tagFilterMode()).toBe('visual');
    expect(service.bulkActionBarPosition()).toBe('top');
  });
});