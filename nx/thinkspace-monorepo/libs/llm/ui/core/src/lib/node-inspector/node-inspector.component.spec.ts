import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { NodeInspectorComponent } from './node-inspector.component';
import { CandidateResolutionChatItem, FlowExecutionChatItem } from '@org/llm-state-chat';

describe('NodeInspectorComponent', () => {
  let component: NodeInspectorComponent;
  let fixture: ComponentFixture<NodeInspectorComponent>;
  let componentRef: ComponentRef<NodeInspectorComponent>;

  beforeEach(async () => {
    vi.stubGlobal('Temporal', {
      Now: { instant: () => ({ toString: () => '2026-10-23T12:00:00Z' }) },
      Instant: { from: (s: string) => ({ toString: () => s }) },
    });

    await TestBed.configureTestingModule({
      imports: [NodeInspectorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(NodeInspectorComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    fixture.detectChanges();
  });

  it('renders compact file list without repeating long candidate IDs and emits requestFileInspect on click', () => {
    const emitSpy = vi.spyOn(component.requestFileInspect, 'emit');
    const outcomeNode: CandidateResolutionChatItem = {
      id: 'out-1',
      type: 'candidate_resolution',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:01Z'),
      tombstoned: false,
      content: 'Candidate verified (1 file changed)',
      candidateId: 'basic-server-flow-01a21738-agent-2',
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'pending',
      baseRef: 'main',
      targetRef: 'candidate/basic-server-flow-01a21738-agent-2',
      reason: '[VERIFY] go test ./...: OK',
      files: [{ path: 'src/cmd/server/main.go', status: 'added', additions: 41, deletions: 0 }],
    };

    componentRef.setInput('node', outcomeNode);
    componentRef.setInput('contextItems', [outcomeNode]);
    fixture.detectChanges();

    const changes = component.fileChanges();
    expect(changes).toHaveLength(1);

    const fileButtons = Array.from(
      fixture.nativeElement.querySelectorAll('section button')
    ) as HTMLButtonElement[];
    const mainGoButton = fileButtons.find((b) => b.textContent?.includes('src/cmd/server/main.go'));
    expect(mainGoButton).toBeTruthy();
    expect(mainGoButton?.textContent).not.toContain('Open @');

    mainGoButton?.click();
    expect(emitSpy).toHaveBeenCalledWith({
      path: 'src/cmd/server/main.go',
      oldPath: undefined,
      status: 'added',
      additions: 41,
      deletions: 0,
      ref: 'candidate/basic-server-flow-01a21738-agent-2',
      baseRef: 'main',
      candidateId: 'basic-server-flow-01a21738-agent-2',
    });
  });

  it('extracts file changes for a flow_execution node with agent pointer manifests', () => {
    const flowItem: FlowExecutionChatItem = {
      id: 'flow-node-1',
      type: 'flow_execution',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      content: 'Completed refactor',
      flowId: 'flow-1',
      taskId: 'task-1',
      task: 'Refactor service',
      status: 'COMPLETED',
      error: '',
      agents: [
        {
          agentId: 'agent-1',
          candidateId: 'cand-42',
          passed: true,
          instruction: 'Update service',
          rawPayload: '',
          verificationTrace: 'Tests passed',
          stateDelta: '',
          baseRef: 'main',
          targetRef: 'proposal-cand-42',
          files: [{ path: 'src/service.ts', status: 'modified', additions: 4, deletions: 1 }],
        },
      ],
    };

    componentRef.setInput('node', flowItem);
    componentRef.setInput('contextItems', [
      flowItem,
      {
        id: 'res-1',
        type: 'candidate_resolution',
        timestamp: Temporal.Instant.from('2026-10-23T12:00:01Z'),
        tombstoned: false,
        content: 'Proposal ACCEPTED',
        candidateId: 'cand-42',
        accepted: true,
        resolutionStatus: 'accepted',
        targetRef: 'proposal-cand-42',
        reason: 'verified',
      },
    ]);
    fixture.detectChanges();

    const changes = component.fileChanges();
    expect(changes).toHaveLength(1);
    expect(changes[0].path).toBe('src/service.ts');
    expect(changes[0].accepted).toBe(true);
    expect(changes[0].additions).toBe(4);
    expect(component.resolveRefForChange(changes[0])).toBe('proposal-cand-42');
  });

  it('renders full prompt text and parses worker JSON model proposals cleanly', () => {
    const longPrompt = 'Build an HTTP server.\nLine 2 of instructions.\nLine 3 of instructions.\nLine 4 of instructions.';
    componentRef.setInput('node', {
      id: 'prompt-1',
      type: 'prompt',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      metadata: { agent_id: 'agent-1' },
      content: longPrompt,
    });
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Full Prompt');
    expect(text).toContain('Line 4 of instructions.');

    componentRef.setInput('node', {
      id: 'model-1',
      type: 'model',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:02Z'),
      tombstoned: false,
      metadata: { agent_id: 'agent-1' },
      content: JSON.stringify({
        thought: 'Separated HTTP handler from router setup.',
        patches: [{ file: 'src/server.go', action: 'full_replace' }],
      }),
    });
    fixture.detectChanges();

    const modelText = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(modelText).toContain('Agent Reasoning');
    expect(modelText).toContain('Separated HTTP handler from router setup.');
    expect(modelText).toContain('src/server.go');
  });

  it('emits inspectorClosed when closed', () => {
    const closeSpy = vi.spyOn(component.inspectorClosed, 'emit');
    componentRef.setInput('node', {
      id: 'prompt-1',
      type: 'prompt',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      content: 'Hello',
    });
    fixture.detectChanges();

    const closeBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Close inspector"]'
    ) as HTMLButtonElement;
    closeBtn.click();
    expect(closeSpy).toHaveBeenCalled();
  });
});