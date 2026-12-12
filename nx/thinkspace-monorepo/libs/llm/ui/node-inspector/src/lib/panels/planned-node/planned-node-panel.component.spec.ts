import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  ContextStage,
  FlowStagePlanConfig,
  PlannedFlowStageNode,
  PreviewContext,
} from '@org/llm-domain-chat';
import { PlannedNodePanelComponent } from './planned-node-panel.component';

describe('PlannedNodePanelComponent', () => {
  let component: PlannedNodePanelComponent;
  let fixture: ComponentFixture<PlannedNodePanelComponent>;
  let componentRef: ComponentRef<PlannedNodePanelComponent>;

  const defaultConfig: FlowStagePlanConfig = {
    fanInPreset: 'ask_at_gate',
    autoAccept: false,
    challengePreset: 'on_demand',
    challengeRetention: 'keep_on_fix',
    retainedFilePaths: ['src/auth.go', 'src/middleware.go'],
    branchInstructions: {},
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [PlannedNodePanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(PlannedNodePanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders branch context files with token counts, toggles file retention, edits instruction, and previews files', () => {
    const branchStage: PlannedFlowStageNode = {
      id: 'planned-branch-agent-1',
      kind: 'branch',
      title: 'Branch: agent-1',
      subtitle: 'Iterative implementation',
      agentId: 'agent-1',
      instruction: 'Implement iterative token parser',
    };
    const preview: PreviewContext = {
      spaceId: 'golang',
      chatId: 'chat-1',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Worker AST JSON rules',
      longTermMemory: ['Preserve public interfaces'],
      recentHistory: [],
      fileContexts: [
        { path: 'src/auth.go', level: 'injected', tokenCount: 120 },
        { path: 'src/middleware.go', level: 'injected', tokenCount: 80 },
        { path: 'src/go.mod', level: 'structural', tokenCount: 0 },
      ],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    };

    componentRef.setInput('item', branchStage);
    componentRef.setInput('config', defaultConfig);
    componentRef.setInput('workerPreview', preview);
    componentRef.setInput('editable', true);
    fixture.detectChanges();

    expect(component.retainedTokens()).toBe(200);

    const cfgSpy = vi.spyOn(component.configChange, 'emit');
    const fileSpy = vi.spyOn(component.requestFileInspect, 'emit');

    component.toggleFile('src/middleware.go');
    expect(cfgSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        retainedFilePaths: ['src/auth.go'],
      })
    );

    const textarea = fixture.nativeElement.querySelector(
      'textarea[aria-label="Branch instruction"]'
    ) as HTMLTextAreaElement;
    textarea.value = 'Updated iterative instruction';
    textarea.dispatchEvent(new Event('input'));
    expect(cfgSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        branchInstructions: { 'agent-1': 'Updated iterative instruction' },
      })
    );

    const fileBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: unknown) =>
      (b as HTMLButtonElement).textContent?.includes('src/auth.go')
    ) as HTMLButtonElement;
    fileBtn.click();
    expect(fileSpy).toHaveBeenCalledWith({
      path: 'src/auth.go',
      status: 'modified',
      ref: 'main',
      baseRef: 'main',
    });
  });

  it('configures fan_in, adversarial_audit (when supportsChallenge is true), and merge presets', () => {
    const cfgSpy = vi.spyOn(component.configChange, 'emit');

    componentRef.setInput('item', {
      id: 'planned-fan-in',
      kind: 'fan_in',
      title: 'Fan-In Gate',
      subtitle: 'Pause & Ask',
    });
    componentRef.setInput('config', defaultConfig);
    fixture.detectChanges();

    component.setFanInPreset('refine');
    expect(cfgSpy).toHaveBeenCalledWith(
      expect.objectContaining({ fanInPreset: 'refine' })
    );

    componentRef.setInput('item', {
      id: 'planned-challenge',
      kind: 'adversarial_audit',
      title: 'Adversarial Audit',
      subtitle: 'On-Demand',
    });
    componentRef.setInput('supportsChallenge', true);
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Adversarial Black-Box Audit');
    component.setChallengePreset('auto');
    expect(cfgSpy).toHaveBeenCalledWith(
      expect.objectContaining({ challengePreset: 'auto' })
    );

    componentRef.setInput('item', {
      id: 'planned-merge',
      kind: 'merge',
      title: 'Merge Resolution',
      subtitle: 'Roster Approval',
    });
    fixture.detectChanges();

    component.toggleAutoAccept();
    expect(cfgSpy).toHaveBeenCalledWith(
      expect.objectContaining({ autoAccept: true })
    );
  });
});