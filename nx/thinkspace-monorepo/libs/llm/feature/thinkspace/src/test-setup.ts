import '@angular/compiler';
import '@analogjs/vitest-angular/setup-snapshots';
import { setupTestBed } from '@analogjs/vitest-angular/setup-testbed';

setupTestBed({ zoneless: true });

if (typeof Element !== 'undefined' && typeof Element.prototype.scrollTo === 'undefined') {
  Element.prototype.scrollTo = function (
    optionsOrX?: ScrollToOptions | number,
    y?: number
  ): void {
    if (typeof optionsOrX === 'number') {
      this.scrollLeft = optionsOrX;
      this.scrollTop = y ?? 0;
    } else if (optionsOrX) {
      if (optionsOrX.left !== undefined) this.scrollLeft = optionsOrX.left;
      if (optionsOrX.top !== undefined) this.scrollTop = optionsOrX.top;
    }
  };
}

if (typeof globalThis.IntersectionObserver === 'undefined') {
  class MockIntersectionObserver {
    readonly root: Element | Document | null = null;
    readonly rootMargin = '0px';
    readonly scrollMargin = '0px';
    readonly thresholds: ReadonlyArray<number> = [0];

    observe(): undefined {
      return undefined;
    }

    unobserve(): undefined {
      return undefined;
    }

    disconnect(): undefined {
      return undefined;
    }

    takeRecords(): IntersectionObserverEntry[] {
      return [];
    }
  }

  globalThis.IntersectionObserver =
    MockIntersectionObserver as unknown as typeof IntersectionObserver;
}