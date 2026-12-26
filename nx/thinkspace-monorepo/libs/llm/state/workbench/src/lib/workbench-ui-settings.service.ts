import { Injectable, signal } from '@angular/core';

export const SHOW_WORKBENCH_EMPTY_GUIDE_STORAGE_KEY = 'thinkspace.workbench.showEmptyGuide';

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
    console.warn(`[WorkbenchUiSettingsService] Failed reading ${key} from localStorage:`, error);
    return { value: defaultValue, storageAvailable: false };
  }
}

@Injectable({ providedIn: 'root' })
export class WorkbenchUiSettingsService {
  private readonly initialShowEmptyGuide = readStoredBoolean(
    SHOW_WORKBENCH_EMPTY_GUIDE_STORAGE_KEY,
    true
  );
  private storageAvailable = this.initialShowEmptyGuide.storageAvailable;

  public showEmptyGuide = signal<boolean>(this.initialShowEmptyGuide.value);

  public setShowEmptyGuide(show: boolean): void {
    this.showEmptyGuide.set(show);
    if (!this.storageAvailable) {
      return;
    }
    try {
      localStorage.setItem(
        SHOW_WORKBENCH_EMPTY_GUIDE_STORAGE_KEY,
        show ? 'true' : 'false'
      );
    } catch (error) {
      this.storageAvailable = false;
      console.warn(
        `[WorkbenchUiSettingsService] Failed persisting ${SHOW_WORKBENCH_EMPTY_GUIDE_STORAGE_KEY}:`,
        error
      );
    }
  }
}