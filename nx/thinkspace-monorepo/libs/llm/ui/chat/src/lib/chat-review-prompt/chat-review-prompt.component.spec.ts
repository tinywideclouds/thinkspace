import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChatReviewPromptComponent } from './chat-review-prompt.component';
import { ComponentRef } from '@angular/core';
import { vi, describe, beforeEach, it, expect } from 'vitest';

describe('ChatReviewPromptComponent', () => {
  let component: ChatReviewPromptComponent;
  let fixture: ComponentFixture<ChatReviewPromptComponent>;
  let componentRef: ComponentRef<ChatReviewPromptComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatReviewPromptComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatReviewPromptComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('branch', 'candidate/test-123');
    fixture.detectChanges();
  });

  it('emits accepted true with selectedBranch and reason when a single branch is accepted', () => {
    const emitSpy = vi.spyOn(component.reviewDecided, 'emit');
    const inputEl = fixture.nativeElement.querySelector('input[type="text"]') as HTMLInputElement;
    inputEl.value = 'Looks solid';
    inputEl.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    component.decide(true);
    expect(emitSpy).toHaveBeenCalledWith({
      selectedBranch: 'candidate/test-123',
      accepted: true,
      reason: 'Looks solid',
    });
  });

  it('emits accepted false with empty selectedBranch and empty reason by default when rejected', () => {
    const emitSpy = vi.spyOn(component.reviewDecided, 'emit');
    component.decide(false);
    expect(emitSpy).toHaveBeenCalledWith({
      selectedBranch: '',
      accepted: false,
      reason: '',
    });
  });

  it('supports multi-select across disjoint branches via Select All Disjoint and blocks overlapping file conflicts', () => {
    const emitSpy = vi.spyOn(component.reviewDecided, 'emit');

    componentRef.setInput('review', {
      branch: 'candidate/cand-1',
      prompt: 'Select candidate branch(es)',
      candidates: [
        {
          candidateId: 'cand-1',
          branchRef: 'candidate/cand-1',
          agentId: 'agent-1',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'docs/part-1.md', status: 'added', additions: 20, deletions: 0 }],
        },
        {
          candidateId: 'cand-2',
          branchRef: 'candidate/cand-2',
          agentId: 'agent-2',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'docs/part-2.md', status: 'added', additions: 25, deletions: 0 }],
        },
      ],
    });
    fixture.detectChanges();

    const selectAllBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b) =>
      (b as HTMLButtonElement).textContent?.includes('Select All Disjoint (2)')
    ) as HTMLButtonElement;
    expect(selectAllBtn).toBeTruthy();
    selectAllBtn.click();
    fixture.detectChanges();

    expect(component.selectedBranches()).toEqual([
      'candidate/cand-1',
      'candidate/cand-2',
    ]);
    expect(component.hasConflicts()).toBe(false);

    component.decide(true);
    expect(emitSpy).toHaveBeenCalledWith({
      selectedBranch: 'candidate/cand-1',
      selectedBranches: ['candidate/cand-1', 'candidate/cand-2'],
      accepted: true,
      reason: '',
    });

    // Now test overlapping file conflict guard
    componentRef.setInput('review', {
      branch: 'candidate/cand-a',
      prompt: 'Overlapping candidates',
      candidates: [
        {
          candidateId: 'cand-a',
          branchRef: 'candidate/cand-a',
          agentId: 'agent-1',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'src/server.go', status: 'modified', additions: 10, deletions: 2 }],
        },
        {
          candidateId: 'cand-b',
          branchRef: 'candidate/cand-b',
          agentId: 'agent-2',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'src/server.go', status: 'modified', additions: 8, deletions: 3 }],
        },
      ],
    });
    fixture.detectChanges();

    component.toggleOption('candidate/cand-b');
    fixture.detectChanges();

    expect(component.hasConflicts()).toBe(true);
    expect(component.canSubmitMerge()).toBe(false);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'Overlapping File Conflict'
    );
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('src/server.go');
  });

  it('defaults selection to first passing worker when synthesis failed verification and allows switching', () => {
    componentRef.setInput('review', {
      branch: 'candidate/cand-synth',
      prompt: 'Synthesis failed verification. Select a branch to merge or reject all.',
      candidates: [
        {
          candidateId: 'cand-synth',
          branchRef: 'candidate/cand-synth',
          agentId: 'synthesis',
          passed: false,
          isSynthesis: true,
          verificationTrace: '[VERIFY] go test ./...: FAILED',
          files: [{ path: 'src/merged.go', status: 'modified', additions: 6, deletions: 2 }],
        },
        {
          candidateId: 'cand-agent-1',
          branchRef: 'candidate/cand-agent-1',
          agentId: 'agent-1',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'src/agent1.go', status: 'added', additions: 10, deletions: 0 }],
        },
      ],
    });
    fixture.detectChanges();

    expect(component.selectedBranch()).toBe('candidate/cand-agent-1');

    component.selectOption('candidate/cand-synth');
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.reviewDecided, 'emit');
    component.decide(true);
    expect(emitSpy).toHaveBeenCalledWith({
      selectedBranch: 'candidate/cand-synth',
      accepted: true,
      reason: '',
    });
  });

  it('emits fileClicked and selects the owning candidate when an unselected file badge is clicked', () => {
    componentRef.setInput('review', {
      branch: 'candidate/cand-1',
      prompt: 'Select candidate',
      candidates: [
        {
          candidateId: 'cand-1',
          branchRef: 'candidate/cand-1',
          agentId: 'agent-1',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'src/a.go', status: 'added', additions: 4, deletions: 0 }],
        },
        {
          candidateId: 'cand-2',
          branchRef: 'candidate/cand-2',
          agentId: 'agent-2',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'src/b.go', status: 'modified', additions: 2, deletions: 1 }],
        },
      ],
    });
    fixture.detectChanges();

    const fileSpy = vi.spyOn(component.fileClicked, 'emit');
    const fileButtons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    fileButtons.find((b) => b.textContent?.includes('src/b.go'))?.click();

    expect(component.selectedBranch()).toBe('candidate/cand-2');
    expect(fileSpy).toHaveBeenCalledWith({
      candidateId: 'cand-2',
      branchRef: 'candidate/cand-2',
      file: { path: 'src/b.go', status: 'modified', additions: 2, deletions: 1 },
    });
  });
});