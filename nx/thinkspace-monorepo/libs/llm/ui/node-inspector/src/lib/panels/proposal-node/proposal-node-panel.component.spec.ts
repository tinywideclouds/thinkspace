import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { CandidateProposalChatItem } from '@org/llm-core-facade';
import { ProposalNodePanelComponent } from './proposal-node-panel.component';

describe('ProposalNodePanelComponent', () => {
  let fixture: ComponentFixture<ProposalNodePanelComponent>;
  let componentRef: ComponentRef<ProposalNodePanelComponent>;

  const ts = () => Temporal.Now.instant();

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ProposalNodePanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ProposalNodePanelComponent);
    componentRef = fixture.componentRef;
  });

  it('renders candidateId badge, description, and optional diffSnippet', () => {
    const proposal: CandidateProposalChatItem = {
      id: 'prop-1',
      type: 'candidate_proposal',
      timestamp: ts(),
      tombstoned: false,
      content: 'Fallback content',
      candidateId: 'cand-prop-1',
      description: 'Introduce pure ProjectionEngine struct',
      files: ['src/projection.go'],
      diffSnippet: '+type ProjectionEngine struct{}',
    };

    componentRef.setInput('item', proposal);
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Proposal Details');
    expect(text).toContain('cand-prop-1');
    expect(text).toContain('Introduce pure ProjectionEngine struct');
    expect(text).toContain('+type ProjectionEngine struct{}');
  });
});