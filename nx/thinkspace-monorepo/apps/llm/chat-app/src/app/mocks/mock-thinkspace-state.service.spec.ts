import { describe, it, expect } from 'vitest';
import { filterComposerCommands, resolveSlashContext } from '@org/llm-ui-chat-input';
import { MockThinkspaceStateService } from './mock-thinkspace-state.service';

describe('MockThinkspaceStateService /d subcommands', () => {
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
});