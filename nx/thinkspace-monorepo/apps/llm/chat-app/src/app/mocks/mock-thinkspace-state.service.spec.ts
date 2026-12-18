import { describe, it, expect } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { filterComposerCommands, resolveSlashContext } from '@org/llm-ui-chat-input';
import { TransportService } from '@org/llm-core-transport';
import { ChatApiService } from '@org/llm-data-access-chat';
import { CognitiveStore } from '@org/llm-state-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import { MockChatApiService } from './mock-chat-api.service';
import { MockThinkspaceStateService } from './mock-thinkspace-state.service';
import { MockTransportService } from './mock-transport.service';
import { MockWorkbenchService } from './mock-workbench.service';

describe('MockThinkspaceStateService & Mock DI Wiring', () => {
  it('exposes a single /d command on loadShortcuts whose subcommands list all mock scenarios', async () => {
    const service = new MockThinkspaceStateService();
    await service.loadShortcuts({ spaceId: 'project-alpha' });

    const allCommands = service.commands();
    const debugParent = allCommands.find((cmd) => cmd.slash === '/d');
    expect(debugParent).toBeTruthy();
    expect(debugParent?.subcommands?.length).toBeGreaterThanOrEqual(10);

    const ctxOnD = resolveSlashContext(allCommands, '/d');
    expect(ctxOnD?.parentCommand?.slash).toBe('/d');
    expect(ctxOnD?.query).toBe('');

    const ctxOnPaginate = resolveSlashContext(allCommands, '/d pa');
    expect(ctxOnPaginate?.parentCommand?.slash).toBe('/d');
    const narrowed = filterComposerCommands(
      ctxOnPaginate!.parentCommand!.subcommands!,
      ctxOnPaginate!.query
    );
    expect(narrowed.map((c) => c.slash)).toEqual(['/d paginate']);
  });

  it('validates all generated mock-graph.json schemas cleanly, binds all 4 mock services to their DI tokens, and supports multi-root space/chat creation', async () => {
    TestBed.configureTestingModule({
      providers: [
        CognitiveStore,
        { provide: TransportService, useClass: MockTransportService },
        { provide: ChatApiService, useClass: MockChatApiService },
        { provide: WorkbenchService, useClass: MockWorkbenchService },
        { provide: ThinkspaceStateService, useClass: MockThinkspaceStateService },
      ],
    });

    const transport = TestBed.inject(TransportService) as unknown as MockTransportService;
    expect(transport).toBeInstanceOf(MockTransportService);
    expect(transport.validateMockGraph()).toBe(true);

    const mockSpaces = TestBed.inject(
      ThinkspaceStateService
    ) as unknown as MockThinkspaceStateService;
    const mockWb = TestBed.inject(WorkbenchService) as unknown as MockWorkbenchService;
    expect(mockSpaces).toBeInstanceOf(MockThinkspaceStateService);
    expect(mockWb).toBeInstanceOf(MockWorkbenchService);
    expect(TestBed.inject(ChatApiService)).toBeInstanceOf(MockChatApiService);

    // Multi-root parity in mock mode: switching to chat-2 automatically selects 'ng-ui' SourceRoot
    expect(mockSpaces.activeChatSourceRoot()).toBe('main');
    mockSpaces.activeChatId.set('chat-2');
    TestBed.flushEffects();
    expect(mockSpaces.activeChatSourceRoot()).toBe('ng-ui');
    expect(mockWb.activeSourceRoot()).toBe('ng-ui');

    const uiContent = await mockWb.selectFile('src/app.component.ts', 'main');
    expect(uiContent).toContain('ThinkSpace Angular UI');

    const createdSpace = await mockSpaces.createSpace(
      { name: 'Mediterranean Trade', thinkState: 'concept' },
      { createInitialChat: true }
    );
    expect(createdSpace?.space.id).toBe('mediterranean-trade');
    expect(createdSpace?.initialChat?.activeThinkState).toBe('concept');

    const cognitive = TestBed.inject(CognitiveStore);
    const recipe = await cognitive.inspectContextRecipe('rec-worker-agent-1');
    expect(recipe.recipe.role).toBe('worker');
    expect(recipe.delta?.tokenDelta).toBe(42);
  });
});