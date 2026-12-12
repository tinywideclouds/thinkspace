import '@angular/compiler';
import '@analogjs/vitest-angular/setup-snapshots';
import { setupTestBed } from '@analogjs/vitest-angular/setup-testbed';

setupTestBed({ zoneless: true });

if (typeof (globalThis as Record<string, unknown>)['Temporal'] === 'undefined') {
  (globalThis as Record<string, unknown>)['Temporal'] = {
    Now: {
      instant: () => ({
        epochMilliseconds: 1_792_756_800_000,
        toString: () => '2026-10-23T12:00:00Z',
      }),
    },
    Instant: {
      from: (s: string) => ({
        epochMilliseconds: Date.parse(s) || 1_792_756_800_000,
        toString: () => s,
      }),
    },
  };
}