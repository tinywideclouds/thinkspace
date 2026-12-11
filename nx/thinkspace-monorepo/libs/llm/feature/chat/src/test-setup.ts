import '@angular/compiler';
import '@analogjs/vitest-angular/setup-snapshots';
import { setupTestBed } from '@analogjs/vitest-angular/setup-testbed';
import { vi } from 'vitest';

const DEFAULT_EPOCH_MS = 1_792_756_800_000;

interface PolyfillInstant {
  readonly epochMilliseconds: number;
  add(duration: {
    milliseconds?: number;
    seconds?: number;
    minutes?: number;
    hours?: number;
  }): PolyfillInstant;
  toString(): string;
}

function makeInstant(epochMs: number, iso?: string): PolyfillInstant {
  return {
    epochMilliseconds: epochMs,
    add(d) {
      const delta =
        (d.hours ?? 0) * 3_600_000 +
        (d.minutes ?? 0) * 60_000 +
        (d.seconds ?? 0) * 1_000 +
        (d.milliseconds ?? 0);
      return makeInstant(epochMs + delta);
    },
    toString() {
      return iso ?? `epoch:${epochMs}`;
    },
  };
}

if (typeof (globalThis as Record<string, unknown>)['Temporal'] === 'undefined') {
  (globalThis as Record<string, unknown>)['Temporal'] = {
    Now: {
      instant: () => makeInstant(DEFAULT_EPOCH_MS, '2026-10-23T12:00:00Z'),
    },
    Instant: {
      from: (value: string | PolyfillInstant) =>
        typeof value === 'object' && value !== null && 'epochMilliseconds' in value
          ? makeInstant(value.epochMilliseconds, value.toString())
          : makeInstant(DEFAULT_EPOCH_MS, String(value)),
      fromEpochMilliseconds: (ms: number) => makeInstant(ms),
      compare: (a: PolyfillInstant, b: PolyfillInstant): -1 | 0 | 1 =>
        a.epochMilliseconds < b.epochMilliseconds
          ? -1
          : a.epochMilliseconds > b.epochMilliseconds
            ? 1
            : 0,
    },
  };
}

setupTestBed({ zoneless: true });

if (typeof Element !== 'undefined') {
  if (typeof Element.prototype.scrollTo === 'undefined') {
    Element.prototype.scrollTo = vi.fn();
  }
  if (typeof Element.prototype.scrollIntoView === 'undefined') {
    Element.prototype.scrollIntoView = vi.fn();
  }
}

if (typeof globalThis.IntersectionObserver === 'undefined') {
  class MockIntersectionObserver {
    readonly root: Element | Document | null = null;
    readonly rootMargin = '0px';
    readonly scrollMargin = '0px';
    readonly thresholds: ReadonlyArray<number> = [0];
    observe = vi.fn();
    unobserve = vi.fn();
    disconnect = vi.fn();
    takeRecords = vi.fn((): IntersectionObserverEntry[] => []);
  }

  Object.defineProperty(globalThis, 'IntersectionObserver', {
    writable: true,
    configurable: true,
    value: MockIntersectionObserver,
  });
}

if (typeof globalThis.ResizeObserver === 'undefined') {
  class MockResizeObserver {
    observe = vi.fn();
    unobserve = vi.fn();
    disconnect = vi.fn();
  }

  Object.defineProperty(globalThis, 'ResizeObserver', {
    writable: true,
    configurable: true,
    value: MockResizeObserver,
  });
}