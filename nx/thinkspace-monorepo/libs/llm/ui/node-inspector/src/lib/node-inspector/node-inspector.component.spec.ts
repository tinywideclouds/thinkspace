import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { DelegationStrategy } from '@org/llm-core-facade';
import { ChatItem } from '@org/llm-state-chat';
import { NodeInspectorComponent } from './node-inspector.component';

describe('NodeInspectorComponent', () => {
  let component: NodeInspectorComponent;
  let fixture: ComponentFixture<NodeInspectorComponent>;
  let componentRef: ComponentRef<NodeInspectorComponent>;

  const ts = () => ({ toString: () => '2026-10-23T12:00:00Z' }) as unknown as Temporal.Instant;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [NodeInspectorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(NodeInspectorComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('routes worker JSON model nodes to ModelNodePanel and surfaces linked child failure traces', () => {
    const modelNode: ChatItem = {
      id: 'model-synth-1',
      type: 'model',
      timestamp: ts(),
      tombstoned: false,
      metadata: { agent_id: 'synthesis', context_recipe_id: 'recipe-123' },
      content: JSON.stringify({
        thought: 'Merged handler and math packages',
        patches: [{ file: 'src/math.go', action: 'full_replace' }],
      }),
    };
    const failedOutcome: ChatItem = {
      id: 'out-synth-1',
      type: 'candidate_resolution',
      timestamp: ts(),
      tombstoned: false,
      edges: { parent_id: 'model-synth-1' },
      content: 'Candidate verification failed',
      candidateId: 'cand-synth',
      accepted: false,
      passed: false,
      verificationStatus: 'verify_failed',
      resolutionStatus: 'pending',
      reason: '[VERIFY] go test ./...: FAILED\nsrc/math_test.go:11: expected 4, got 5',
      files: [],
    };

    componentRef.setInput('node', modelNode);
    componentRef.setInput('contextItems', [modelNode, failedOutcome]);
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Agent Reasoning');
    expect(text).toContain('Merged handler and math packages');
    expect(text).toContain('src/math.go');
    expect(text).toContain('expected 4, got 5');

    const ctxSpy = vi.spyOn(component.requestContextInspect, 'emit');
    const ctxBtn = Array.from(fixture.nativeElement.querySelectorAll('button')).find((b: any) =>
      b.textContent.includes('Context')
    ) as HTMLButtonElement;
    ctxBtn.click();
    expect(ctxSpy).toHaveBeenCalledWith('recipe-123');
  });

  it('embeds GateActionPanel when strategy or candidate roster review is pending and forwards choices', () => {
    const gateNode: ChatItem = {
      id: 'sys-gate-1',
      type: 'system',
      timestamp: ts(),
      tombstoned: false,
      content: 'Awaiting delegation strategy selection...',
    };

    componentRef.setInput('node', gateNode);
    componentRef.setInput('pendingStrategy', true);
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Action Required');

    const stratSpy = vi.spyOn(component.strategySelected, 'emit');
    const refineBtn = Array.from(fixture.nativeElement.querySelectorAll('button')).find((b: any) =>
      b.textContent.includes('Auto-Refine')
    ) as HTMLButtonElement;
    refineBtn.click();
    expect(stratSpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.REFINE,
      autoAccept: false,
    });

    // Switch to pending candidate roster review and verify file badge click forwards to requestFileInspect
    componentRef.setInput('pendingStrategy', false);
    componentRef.setInput('pendingReview', {
      branch: 'candidate/cand-1',
      prompt: 'Choose a branch to merge',
      candidates: [
        {
          candidateId: 'cand-1',
          branchRef: 'candidate/cand-1',
          agentId: 'agent-1',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'src/server.go', status: 'modified', additions: 5, deletions: 1 }],
        },
      ],
    });
    fixture.detectChanges();

    const fileSpy = vi.spyOn(component.requestFileInspect, 'emit');
    const fileBtn = Array.from(fixture.nativeElement.querySelectorAll('button')).find((b: any) =>
      b.textContent.includes('src/server.go')
    ) as HTMLButtonElement;
    fileBtn.click();
    expect(fileSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        path: 'src/server.go',
        ref: 'candidate/cand-1',
        candidateId: 'cand-1',
      })
    );
  });
});