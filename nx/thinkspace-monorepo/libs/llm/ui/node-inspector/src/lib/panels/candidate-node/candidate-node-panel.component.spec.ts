import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { CandidateResolutionChatItem } from '@org/llm-domain-chat';
import { CandidateNodePanelComponent } from './candidate-node-panel.component';

describe('CandidateNodePanelComponent', () => {
  let component: CandidateNodePanelComponent;
  let fixture: ComponentFixture<CandidateNodePanelComponent>;
  let componentRef: ComponentRef<CandidateNodePanelComponent>;

  const ts = () => Temporal.Now.instant();

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [CandidateNodePanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(CandidateNodePanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('computes status summary and parses structured verification trace steps', () => {
    const item: CandidateResolutionChatItem = {
      id: 'c-1',
      type: 'candidate_resolution',
      timestamp: ts(),
      tombstoned: false,
      content: 'Candidate verification failed',
      candidateId: 'cand-1',
      accepted: false,
      passed: false,
      verificationStatus: 'verify_failed',
      resolutionStatus: 'pending',
      targetRef: 'candidate/cand-1',
      reason: [
        '[VERIFY] go build ./...: SUCCESS',
        '[VERIFY] go test ./...: FAILED',
        '--- FAIL: TestDivideByZero (0.00s)',
      ].join('\n'),
    };

    componentRef.setInput('item', item);
    fixture.detectChanges();

    expect(component.statusSummary()).toBe('VERIFY FAILED · PENDING REVIEW');
    expect(component.structuredSteps()).toHaveLength(2);

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('candidate/cand-1');
    expect(text).toContain('go test ./...');
    expect(text).toContain('TestDivideByZero');
  });

  it('renders plain-text reason and MERGED status when accepted without structured trace headers', () => {
    const mergedItem: CandidateResolutionChatItem = {
      id: 'c-2',
      type: 'candidate_resolution',
      timestamp: ts(),
      tombstoned: false,
      content: 'Proposal ACCEPTED',
      candidateId: 'cand-2',
      accepted: true,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'accepted',
      targetRef: 'proposal-cand-2',
      reason: 'Clean implementation merged by user',
    };

    componentRef.setInput('item', mergedItem);
    fixture.detectChanges();

    expect(component.statusSummary()).toBe('VERIFIED · MERGED');
    expect(component.structuredSteps()).toEqual([]);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'Clean implementation merged by user'
    );
  });
});