import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { vi, describe, beforeEach, afterEach, it, expect } from 'vitest';
import { ContextStage } from '@org/llm-domain-chat';
import { ContextInspectorComponent } from './context-inspector.component';

describe('ContextInspectorComponent', () => {
  let component: ContextInspectorComponent;
  let fixture: ComponentFixture<ContextInspectorComponent>;
  let componentRef: ComponentRef<ContextInspectorComponent>;

  beforeEach(async () => {
    Object.assign(navigator, {
      clipboard: {
        writeText: vi.fn().mockResolvedValue(undefined),
      },
    });

    await TestBed.configureTestingModule({
      imports: [ContextInspectorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ContextInspectorComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('context', {
      spaceId: 'golang',
      chatId: 'chat-1',
      previewId: 'prev-123',
      stage: ContextStage.MANAGER,
      managerSystemPrompt: 'Test Manager Rules',
      longTermMemory: ['Sticky rule 1'],
      recentHistory: ['[prompt] user message', '[model] reply', '[catalyst] Build HTTP server'],
      fileContexts: [
        { path: 'src/main.go', level: 'injected', tokenCount: 150 },
        { path: 'src/utils.go', level: 'injected', tokenCount: 20 },
        { path: 'internal/handler/hello.go', level: 'skeleton', tokenCount: 0 },
        { path: 'go.mod', level: 'structural', tokenCount: 0 },
      ],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    fixture.detectChanges();
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('auto-focuses the Approve & Send button when a context preview mounts', async () => {
    await fixture.whenStable();
    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    const approveBtn = buttons.find((button) => button.textContent?.includes('Approve & Send'));
    expect(approveBtn).toBeTruthy();
    expect(document.activeElement).toBe(approveBtn);
  });

  it('splits file contexts into injected and mapbook computed arrays and sums injected tokens', () => {
    expect(component.injectedFiles().length).toBe(2);
    expect(component.mapbookFiles().length).toBe(2);
    expect(component.totalFileTokens()).toBe(170);
  });

  it('renders the catalyst as a non-removable Prompt block separate from history checkboxes on Manager stage', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('JIT Context Preview');
    expect(compiled.textContent).toContain('Long-Term Memory:');
    expect(compiled.textContent).toContain('Sticky rule 1');
    expect(compiled.textContent).toContain('Prompt');
    expect(compiled.textContent).toContain('Build HTTP server');
    expect(component.historyEntries().length).toBe(2);
  });

  it('renders mapbook file names inside a collapsed details block by default', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    const detailsEls = Array.from(compiled.querySelectorAll('details'));
    const mapbookDetails = detailsEls.find((el) =>
      el.textContent?.includes('Workspace Mapbook (2)')
    );
    expect(mapbookDetails).toBeTruthy();
    expect(mapbookDetails?.open).toBe(false);
    expect(mapbookDetails?.textContent).toContain('internal/handler/hello.go');
    expect(mapbookDetails?.textContent).toContain('go.mod');
  });

  it('dynamically updates tokens when an injected file is toggled off', () => {
    component.toggleFile('src/utils.go');
    fixture.detectChanges();
    expect(component.totalFileTokens()).toBe(150);
  });

  it('retains the catalyst index when approving even if all history items are unchecked', () => {
    const emitSpy = vi.spyOn(component.approve, 'emit');

    component.toggleHistory(0);
    component.toggleHistory(1);
    fixture.detectChanges();

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    const approveBtn = buttons.find((button) => button.textContent?.includes('Approve & Send'));
    approveBtn?.click();

    expect(emitSpy).toHaveBeenCalledWith({
      retainedFilePaths: ['src/main.go', 'src/utils.go'],
      retainedHistoryIndices: [2],
    });
  });

  it('emits reviewCancelled and copyFull(previewId) in preview mode', () => {
    const cancelSpy = vi.spyOn(component.reviewCancelled, 'emit');
    const copySpy = vi.spyOn(component.copyFull, 'emit');
    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((button) => button.textContent?.includes('Cancel Prompt'))?.click();
    expect(cancelSpy).toHaveBeenCalled();

    buttons.find((button) => button.textContent?.includes('Copy Full Payload'))?.click();
    expect(copySpy).toHaveBeenCalledWith('prev-123');
  });

  it('renders Sub-Agent Context Preview, unlocks per-branch task edits, and emits branchInstructions when edited', () => {
    componentRef.setInput('context', {
      spaceId: 'golang',
      chatId: 'chat-1',
      previewId: 'prev-worker',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Worker Patcher Rules',
      longTermMemory: ['Shared architectural digest'],
      recentHistory: ['[agent-1] Iterative implementation', '[catalyst] Recursive implementation'],
      fileContexts: [
        { path: 'src/main.go', level: 'injected', tokenCount: 150 },
        { path: 'go.mod', level: 'structural', tokenCount: 0 },
      ],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Sub-Agent Context Preview');
    expect(compiled.textContent).toContain('Sub-Agent Tasks (2)');

    const emitSpy = vi.spyOn(component.approve, 'emit');
    let buttons = Array.from(compiled.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((button) => button.textContent?.includes('Approve & Run'))?.click();

    expect(emitSpy).toHaveBeenCalledWith({
      retainedFilePaths: ['src/main.go'],
      retainedHistoryIndices: [0, 1],
    });

    emitSpy.mockClear();

    const editAgent1Btn = compiled.querySelector(
      'button[aria-label="Edit agent-1 instruction"]'
    ) as HTMLButtonElement;
    editAgent1Btn.click();
    fixture.detectChanges();

    const textarea = compiled.querySelector(
      'textarea[aria-label="Instruction for agent-1"]'
    ) as HTMLTextAreaElement;
    textarea.value = 'Iterative implementation with sync.Pool';
    textarea.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    buttons = Array.from(compiled.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((button) => button.textContent?.includes('Approve & Run'))?.click();

    expect(emitSpy).toHaveBeenCalledWith({
      retainedFilePaths: ['src/main.go'],
      retainedHistoryIndices: [0, 1],
      branchInstructions: {
        'agent-1': 'Iterative implementation with sync.Pool',
      },
    });
  });

  it('supports recipe inspection mode, copies Markdown locally without emitting copyFull, and emits expandToOverlay/closed', async () => {
    const expandSpy = vi.spyOn(component.expandToOverlay, 'emit');
    const closeSpy = vi.spyOn(component.closed, 'emit');
    const copyFullSpy = vi.spyOn(component.copyFull, 'emit');
    const clipboardSpy = vi.spyOn(navigator.clipboard, 'writeText');

    componentRef.setInput('context', null);
    componentRef.setInput('allowExpandOverlay', true);
    componentRef.setInput('showCloseButton', true);
    componentRef.setInput('inspection', {
      mode: 'compare',
      recipe: {
        id: 'rec-1',
        targetNodeId: 'node-1',
        subGraphName: 'main',
        role: 'manager',
        model: 'gemini-3.8-flash',
        thinkState: 'golang',
        configScope: 'space',
        iteration: 0,
        createdAt: '2026-10-23T12:00:00Z',
        workbenchHeads: {},
        primaryFocus: ['golang'],
        relatedContext: [],
        dormantLenses: [],
        droppedNodeIds: [],
        droppedFilePaths: [],
        tokenSummary: {
          rulesTokens: 100,
          mapbookTokens: 20,
          longTermTokens: 30,
          workingMemTokens: 40,
          catalystTokens: 10,
          workbenchTokens: 50,
          totalTokens: 250,
        },
      },
      asSent: {
        persona: 'Sent persona',
        formattingConstraints: '',
        mapbookLayers: [],
        longTermMemory: [],
        workingMemory: [],
        catalyst: { role: 'user', content: 'Sent catalyst' },
        workbench: [],
        activeTags: ['golang'],
      },
      asNow: {
        persona: 'Now persona',
        formattingConstraints: '',
        mapbookLayers: [],
        longTermMemory: ['New digest'],
        workingMemory: [],
        catalyst: { role: 'user', content: 'Now catalyst' },
        workbench: [],
        activeTags: ['golang'],
      },
      currentConfigScope: 'chat',
      delta: {
        identical: false,
        configChanged: true,
        oldConfigScope: 'space',
        newConfigScope: 'chat',
        personaChanged: true,
        formattingChanged: false,
        changedMapbookLayers: [],
        addedLongTermCount: 1,
        removedLongTermCount: 0,
        workingMemoryOldCount: 0,
        workingMemoryNewCount: 0,
        workingMemoryChanged: false,
        catalystChanged: true,
        fileDeltas: [],
        tokenDelta: 35,
      },
    });
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('What Changed Since Dispatch (Sent ↔ Now)');
    expect(text).toContain('+35 Δ');

    component.selectMode('sent');
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('Sent catalyst');

    component.selectMode('now');
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('Now catalyst');

    await component.onCopyAction();
    expect(clipboardSpy).toHaveBeenCalled();
    expect(copyFullSpy).not.toHaveBeenCalled();

    const expandBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((button) => (button as HTMLButtonElement).textContent?.includes('Expand')) as HTMLButtonElement;
    expandBtn.click();
    expect(expandSpy).toHaveBeenCalledWith('now');

    const closeBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Close context inspector"]'
    ) as HTMLButtonElement;
    closeBtn.click();
    expect(closeSpy).toHaveBeenCalled();
  });
});