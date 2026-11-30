import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ContextStage, FlowStagePlanConfig } from '@org/llm-core-facade';
import { ChatItem } from '@org/llm-state-chat';
import { FlowOverviewPanelComponent } from './flow-overview-panel.component';

describe('FlowOverviewPanelComponent', () => {
  let component: FlowOverviewPanelComponent;
  let fixture: ComponentFixture<FlowOverviewPanelComponent>;
  let componentRef: ComponentRef<FlowOverviewPanelComponent>;

  const baseConfig: FlowStagePlanConfig = {
    fanInPreset: 'ask_at_gate',
    autoAccept: false,
    challengePreset: 'on_demand',
    challengeRetention: '',
    retainedFilePaths: ['src/main.go'],
    branchInstructions: {},
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [FlowOverviewPanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FlowOverviewPanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('flowId', 'flow-123');
    componentRef.setInput('config', baseConfig);
  });

  it('renders objective, Architect recipe button, shared worker files, branch roster, and gate presets', () => {
    const rootNode: ChatItem = {
      id: 'mgr-1',
      type: 'model',
      content: 'Delegating 2 branches',
      metadata: { context_recipe_id: 'rec-mgr-1' },
      timestamp: { toString: () => '2026-11-30T12:00:00Z' } as unknown as Temporal.Instant,
      tombstoned: false,
    };

    componentRef.setInput('editable', true);
    componentRef.setInput('supportsChallenge', true);
    componentRef.setInput('rootNode', rootNode);
    componentRef.setInput('workerPreview', {
      spaceId: 'golang',
      chatId: 'chat-1',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Rules',
      longTermMemory: ['Pure projection invariant'],
      recentHistory: [],
      fileContexts: [{ path: 'src/main.go', level: 'injected', tokenCount: 145 }],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    componentRef.setInput('branches', [
      {
        agentId: 'agent-1',
        instruction: 'Struct engine approach',
        status: 'planned',
        targetNodeId: 'planned-branch-agent-1',
        isPlanned: true,
        fileCount: 1,
      },
    ]);
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Flow Overview & Pipeline');
    expect(text).toContain('Inspect Architect Context Recipe');
    expect(text).toContain('~145t');
    expect(text).toContain('agent-1');
    expect(text).toContain('Adversarial Audit');

    const rootSpy = vi.spyOn(component.rootNodeSelected, 'emit');
    const branchSpy = vi.spyOn(component.branchSelected, 'emit');
    const cfgSpy = vi.spyOn(component.configChange, 'emit');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Inspect Architect Context Recipe'))?.click();
    expect(rootSpy).toHaveBeenCalledWith(rootNode);

    buttons.find((b) => b.textContent?.includes('agent-1'))?.click();
    expect(branchSpy).toHaveBeenCalledWith('agent-1');

    buttons.find((b) => b.textContent?.includes('Auto-Refine'))?.click();
    expect(cfgSpy).toHaveBeenCalledWith(expect.objectContaining({ fanInPreset: 'refine' }));
  });
});