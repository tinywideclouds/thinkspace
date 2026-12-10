import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { DelegationStrategy, FlowStagePlanConfig } from '@org/llm-core-facade';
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

  it('routes worker JSON model nodes to ModelNodePanel, surfaces linked failure traces, and opens inline Context accordion', () => {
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
    fixture.detectChanges();

    expect(ctxSpy).toHaveBeenCalledWith('recipe-123');
    expect(component.isContextAccordionOpen()).toBe(true);
    expect(fixture.nativeElement.querySelector('llm-context-inspector')).toBeTruthy();
  });

  it('excludes serialized context_sources, url_sources, citations, context_recipe_id, and blank values from Topology & Metadata', () => {
    const groundedModelNode: ChatItem = {
      id: 'model-wiki-1',
      type: 'model',
      timestamp: ts(),
      tombstoned: false,
      metadata: {
        context_recipe_id: 'recipe-999',
        context_sources: JSON.stringify([
          { kind: 'wikipedia', title: 'Hurrian songs', url: 'https://en.wikipedia.org/wiki/Hurrian_songs' },
        ]),
        url_sources: JSON.stringify([
          { url: 'https://en.wikipedia.org/wiki/Hurrian_songs', status: 'VIRTUAL_WORKBENCH_OK' },
        ]),
        citations: JSON.stringify([
          { startIndex: 0, endIndex: 12, url: 'https://en.wikipedia.org/wiki/Hurrian_songs' },
        ]),
        delivery_status: '',
        prompt_tokens: '420',
        total_tokens: '512',
      },
      content: 'Hurrian Hymn No. 6 was dedicated to Nikkal.',
    };

    componentRef.setInput('node', groundedModelNode);
    fixture.detectChanges();

    expect(component.metadataEntries()).toEqual([
      { key: 'prompt_tokens', value: '420' },
      { key: 'total_tokens', value: '512' },
    ]);

    const hostText = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(hostText).toContain('prompt_tokens');
    expect(hostText).toContain('420');
    expect(hostText).not.toContain('VIRTUAL_WORKBENCH_OK');
    expect(hostText).not.toContain('context_sources');
    expect(hostText).not.toContain('url_sources');
    expect(hostText).not.toContain('citations');
    expect(hostText).not.toContain('recipe-999');

    // When a node ONLY carries hidden grounding/recipe keys, the Topology & Metadata card is omitted completely
    const onlyHiddenMetaPrompt: ChatItem = {
      id: 'prompt-wiki-1',
      type: 'prompt',
      timestamp: ts(),
      tombstoned: false,
      metadata: {
        context_sources: JSON.stringify([
          { kind: 'wikipedia', title: 'Hurrian songs', url: 'https://en.wikipedia.org/wiki/Hurrian_songs' },
        ]),
      },
      content: 'Explain the Ugarit notation.',
    };
    componentRef.setInput('node', onlyHiddenMetaPrompt);
    fixture.detectChanges();

    expect(component.metadataEntries()).toEqual([]);
    expect((fixture.nativeElement as HTMLElement).textContent).not.toContain('Topology & Metadata');
  });

  it('renders PlannedNodePanel when a virtual plannedStage is selected and routes candidate_proposal to ProposalNodePanel', () => {
    const planCfg: FlowStagePlanConfig = {
      fanInPreset: 'ask_at_gate',
      autoAccept: false,
      challengePreset: 'on_demand',
      challengeRetention: '',
      retainedFilePaths: ['src/a.go'],
      branchInstructions: {},
    };

    componentRef.setInput('node', null);
    componentRef.setInput('plannedStage', {
      id: 'planned-fan-in',
      kind: 'fan_in',
      title: 'Fan-In Strategy Gate',
      subtitle: 'Pause & Ask',
    });
    componentRef.setInput('stagePlanConfig', planCfg);
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Planned Fan-In');
    expect(fixture.nativeElement.querySelector('llm-planned-node-panel')).toBeTruthy();

    const cfgSpy = vi.spyOn(component.stagePlanConfigChange, 'emit');
    const autoRefineBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: any) => b.textContent?.includes('Auto-Refine')) as HTMLButtonElement;
    autoRefineBtn.click();

    expect(cfgSpy).toHaveBeenCalledWith(
      expect.objectContaining({ fanInPreset: 'refine' })
    );

    const proposalNode: ChatItem = {
      id: 'prop-99',
      type: 'candidate_proposal',
      timestamp: ts(),
      tombstoned: false,
      content: 'Proposal content',
      candidateId: 'cand-99',
      description: 'Extract pure ProjectionEngine',
      files: ['src/projection.go'],
      diffSnippet: '',
    };
    componentRef.setInput('plannedStage', null);
    componentRef.setInput('node', proposalNode);
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-proposal-node-panel')).toBeTruthy();
    expect(fixture.nativeElement.textContent).toContain('Extract pure ProjectionEngine');
  });

  it('embeds GateActionPanel when strategy or candidate roster review is pending on the matching gate node and renders durable Candidate Branches + Updated Files', () => {
    const strategyGateNode: ChatItem = {
      id: 'sys-gate-1',
      type: 'system',
      timestamp: ts(),
      tombstoned: false,
      metadata: { gate_kind: 'strategy', candidate_ids: 'cand-1' },
      content: 'Awaiting delegation strategy selection...',
    };

    componentRef.setInput('node', strategyGateNode);
    componentRef.setInput('pendingStrategy', true);
    componentRef.setInput('pendingStrategyCanChallenge', true);
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Strategy Gate');
    expect(fixture.nativeElement.textContent).toContain('Action Required');
    expect(fixture.nativeElement.textContent).toContain('Adversarial Audit');

    const stratSpy = vi.spyOn(component.strategySelected, 'emit');
    const refineBtn = Array.from(fixture.nativeElement.querySelectorAll('button')).find((b: any) =>
      b.textContent.includes('Auto-Refine')
    ) as HTMLButtonElement;
    refineBtn.click();
    expect(stratSpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.REFINE,
      autoAccept: false,
    });

    const reviewGateNode: ChatItem = {
      id: 'sys-review-1',
      type: 'system',
      timestamp: ts(),
      tombstoned: false,
      metadata: {
        gate_kind: 'candidate_review',
        flow_id: 'flow-1',
        candidate_ids: 'cand-1',
      },
      content: 'Awaiting manual review of candidate branches...',
    };
    const candOutcome: ChatItem = {
      id: 'res-cand-1',
      type: 'candidate_resolution',
      timestamp: ts(),
      tombstoned: false,
      metadata: { agent_id: 'agent-1' },
      content: 'Proposal ACCEPTED',
      candidateId: 'cand-1',
      accepted: true,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'accepted',
      targetRef: 'proposal-cand-1',
      reason: 'Merged Shuruppak draft',
      files: [{ path: 'src/server.go', status: 'modified', additions: 5, deletions: 1 }],
    };

    componentRef.setInput('node', reviewGateNode);
    componentRef.setInput('contextItems', [candOutcome, reviewGateNode]);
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

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Review Gate');
    expect(text).toContain('Candidate Branch Review');
    expect(text).toContain('Candidate Branches (1)');
    expect(text).toContain('MERGED');
    expect(text).toContain('proposal-cand-1');
    expect(text).toContain('Merged Shuruppak draft');
    expect(text).toContain('Updated Files (1)');

    const fileSpy = vi.spyOn(component.requestFileInspect, 'emit');
    const fileBtn = Array.from(fixture.nativeElement.querySelectorAll('button')).find((b: any) =>
      b.textContent.includes('src/server.go')
    ) as HTMLButtonElement;
    fileBtn.click();
    expect(fileSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        path: 'src/server.go',
        candidateId: 'cand-1',
      })
    );
  });
});