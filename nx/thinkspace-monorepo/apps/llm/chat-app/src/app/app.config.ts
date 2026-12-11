import {
  ApplicationConfig,
  provideBrowserGlobalErrorListeners,
  provideZonelessChangeDetection,
} from '@angular/core';
import { provideRouter } from '@angular/router';
import { provideHttpClient } from '@angular/common/http';
import { appRoutes } from './app.routes';

import { TransportService } from '@org/llm-core-transport';
import { ThinkspaceStateService, WorkbenchService } from '@org/llm-state-chat';

import { MockTransportService } from './mocks/mock-transport.service';
import { MockWorkbenchService } from './mocks/mock-workbench.service';
import { MockThinkspaceStateService } from './mocks/mock-thinkspace-state.service';

function isMockModeEnabled(): boolean {
  try {
    const meta = import.meta as unknown as { env?: Record<string, string | undefined> };
    return meta.env?.['VITE_USE_MOCK'] === 'true';
  } catch {
    return false;
  }
}

const useMock = isMockModeEnabled();

export const appConfig: ApplicationConfig = {
  providers: [
    provideZonelessChangeDetection(),
    provideBrowserGlobalErrorListeners(),
    provideRouter(appRoutes),
    provideHttpClient(),
    ...(useMock
      ? [
          { provide: TransportService, useClass: MockTransportService },
          { provide: WorkbenchService, useClass: MockWorkbenchService },
          { provide: ThinkspaceStateService, useClass: MockThinkspaceStateService },
        ]
      : []),
  ],
};