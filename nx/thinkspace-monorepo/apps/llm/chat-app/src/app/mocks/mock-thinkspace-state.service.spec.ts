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

  it('validates all generated mock-graph.json schemas cleanly and binds all 4 mock services to their DI tokens', async () => {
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

    expect(TestBed.inject(ThinkspaceStateService)).toBeInstanceOf(MockThinkspaceStateService);
    expect(TestBed.inject(WorkbenchService)).toBeInstanceOf(MockWorkbenchService);
    expect(TestBed.inject(ChatApiService)).toBeInstanceOf(MockChatApiService);

    const cognitive = TestBed.inject(CognitiveStore);
    const recipe = await cognitive.inspectContextRecipe('rec-worker-agent-1');
    expect(recipe.recipe.role).toBe('worker');
    expect(recipe.delta?.tokenDelta).toBe(42);
  });
});