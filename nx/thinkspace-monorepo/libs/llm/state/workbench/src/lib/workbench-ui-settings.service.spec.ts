import { TestBed } from '@angular/core/testing';
import { describe, beforeEach, it, expect } from 'vitest';
import {
  SHOW_WORKBENCH_EMPTY_GUIDE_STORAGE_KEY,
  WorkbenchUiSettingsService,
} from './workbench-ui-settings.service';

describe('WorkbenchUiSettingsService', () => {
  beforeEach(() => {
    try {
      localStorage.removeItem(SHOW_WORKBENCH_EMPTY_GUIDE_STORAGE_KEY);
    } catch {
      // Ignore when localStorage is unavailable.
    }
  });

  it('defaults showEmptyGuide to true, persists updates to localStorage, and rehydrates on instantiation', () => {
    TestBed.configureTestingModule({
      providers: [WorkbenchUiSettingsService],
    });
    const service = TestBed.inject(WorkbenchUiSettingsService);

    expect(service.showEmptyGuide()).toBe(true);

    service.setShowEmptyGuide(false);
    expect(service.showEmptyGuide()).toBe(false);
    expect(localStorage.getItem(SHOW_WORKBENCH_EMPTY_GUIDE_STORAGE_KEY)).toBe('false');

    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [WorkbenchUiSettingsService],
    });
    const rehydrated = TestBed.inject(WorkbenchUiSettingsService);
    expect(rehydrated.showEmptyGuide()).toBe(false);
  });
});