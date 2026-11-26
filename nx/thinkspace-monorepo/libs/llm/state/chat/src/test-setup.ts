import '@angular/compiler';
import '@analogjs/vitest-angular/setup-snapshots';
import { setupTestBed } from '@analogjs/vitest-angular/setup-testbed';

setupTestBed({ zoneless: true });

interface MockDurationLike {
  hours?: number;
  minutes?: number;
  seconds?: number;
  milliseconds?: number;
}

interface PolyfillInstant {
  readonly epochMilliseconds: number;
  add(duration: MockDurationLike): PolyfillInstant;
  toString(): string;
}

function createPolyfillInstant(epochMs: number, isoOverride?: string): PolyfillInstant {
  return {
    epochMilliseconds: epochMs,
    add(duration: MockDurationLike): PolyfillInstant {
      const deltaMs =
        (duration.hours ?? 0) * 3_600_000 +
        (duration.minutes ?? 0) * 60_000 +
        (duration.seconds ?? 0) * 1_000 +
        (duration.milliseconds ?? 0);
      return createPolyfillInstant(epochMs + deltaMs);
    },
    toString(): string {
      return isoOverride ?? `epoch:${epochMs}`;
    },
  };
}

const DEFAULT_EPOCH_MS = 1_792_756_800_000; // 2026-10-23T12:00:00Z

if (typeof (globalThis as Record<string, unknown>)['Temporal'] === 'undefined') {
  (globalThis as Record<string, unknown>)['Temporal'] = {
    Now: {
      instant: () => createPolyfillInstant(DEFAULT_EPOCH_MS, '2026-10-23T12:00:00Z'),
    },
    Instant: {
      from: (value: string | PolyfillInstant): PolyfillInstant => {
        if (typeof value === 'object' && value !== null && 'epochMilliseconds' in value) {
          return createPolyfillInstant(value.epochMilliseconds, value.toString());
        }
        return createPolyfillInstant(DEFAULT_EPOCH_MS, String(value));
      },
      fromEpochMilliseconds: (ms: number): PolyfillInstant => createPolyfillInstant(ms),
      compare: (a: PolyfillInstant, b: PolyfillInstant): -1 | 0 | 1 => {
        if (a.epochMilliseconds < b.epochMilliseconds) return -1;
        if (a.epochMilliseconds > b.epochMilliseconds) return 1;
        return 0;
      },
    },
  };
}