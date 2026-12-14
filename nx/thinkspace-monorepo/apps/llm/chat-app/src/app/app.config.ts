import {
  ApplicationConfig,
  provideBrowserGlobalErrorListeners,
  provideZonelessChangeDetection,
} from '@angular/core';
import { provideRouter, withComponentInputBinding } from '@angular/router';
import { provideHttpClient } from '@angular/common/http';
import { appRoutes } from './app.routes';

import { TransportService } from '@org/llm-core-transport';
import { ChatApiService } from '@org/llm-data-access-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';

import { MockTransportService } from './mocks/mock-transport.service';
import { MockChatApiService } from './mocks/mock-chat-api.service';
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
    provideRouter(appRoutes, withComponentInputBinding()),
    provideHttpClient(),
    ...(useMock
      ? [
          { provide: TransportService, useClass: MockTransportService },
          { provide: ChatApiService, useClass: MockChatApiService },
          { provide: WorkbenchService, useClass: MockWorkbenchService },
          { provide: ThinkspaceStateService, useClass: MockThinkspaceStateService },
        ]
      : []),
  ],
};