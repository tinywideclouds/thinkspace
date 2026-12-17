import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { DelegationStrategy } from '@org/llm-domain-chat';
import { GateActionPanelComponent } from './gate-action-panel.component';

describe('GateActionPanelComponent', () => {
  let component: GateActionPanelComponent;
  let fixture: ComponentFixture<GateActionPanelComponent>;
  let componentRef: ComponentRef<GateActionPanelComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [GateActionPanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(GateActionPanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    fixture.detectChanges();
  });

  it('renders nothing when no gate is active', () => {
    expect(component.hasActiveGate()).toBe(false);
    expect((fixture.nativeElement as HTMLElement).querySelector('section')).toBeNull();
  });

  it('renders scaffold prompt with container metadata and emits scaffoldDecided payload', () => {
    const spy = vi.spyOn(component.scaffoldDecided, 'emit');
    componentRef.setInput('pendingScaffold', {
      targetThinkState: 'golang',
      reasoning: 'Requires Go toolchain',
      runtime: 'container',
      image: 'thinkspace/golang-plugin:latest',
      scaffoldDirectories: ['src'],
    });
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Action Required');
    expect(text).toContain('golang');
    expect(text).toContain('thinkspace/golang-plugin:latest');

    const approveBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: unknown) => (b as HTMLButtonElement).textContent?.includes('Approve')) as HTMLButtonElement;
    approveBtn.click();

    expect(spy).toHaveBeenCalledWith({
      approved: true,
      selectedRuntime: 'container',
      localSafeMode: false,
    });
  });

  it('renders strategy prompt with verification warning and canChallenge and emits strategySelected', () => {
    const spy = vi.spyOn(component.strategySelected, 'emit');
    componentRef.setInput('pendingStrategy', true);
    componentRef.setInput('canChallenge', true);
    componentRef.setInput('hasVerificationFailure', true);
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Sub-agent verification failed');
    expect(text).toContain('Adversarial Audit');

    const manualBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: unknown) => (b as HTMLButtonElement).textContent?.includes('Manual Review')) as HTMLButtonElement;
    manualBtn.click();

    expect(spy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.MANUAL,
      autoAccept: false,
    });
  });

  it('renders candidate roster review, maps file badge clicks to requestFileInspect, and emits reviewDecided', () => {
    const fileSpy = vi.spyOn(component.requestFileInspect, 'emit');
    const reviewSpy = vi.spyOn(component.reviewDecided, 'emit');

    componentRef.setInput('pendingReview', {
      branch: 'candidate/cand-1',
      prompt: 'Pick a branch to merge',
      candidates: [
        {
          candidateId: 'cand-1',
          branchRef: 'candidate/cand-1',
          agentId: 'agent-1',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [{ path: 'src/handler.go', status: 'modified', additions: 7, deletions: 2 }],
        },
      ],
    });
    fixture.detectChanges();

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    const fileBtn = buttons.find((b) => b.textContent?.includes('src/handler.go'));
    fileBtn?.click();
    expect(fileSpy).toHaveBeenCalledWith({
      path: 'src/handler.go',
      oldPath: undefined,
      status: 'modified',
      additions: 7,
      deletions: 2,
      ref: 'candidate/cand-1',
      candidateId: 'cand-1',
    });

    const mergeBtn = buttons.find((b) => b.textContent?.includes('Merge Selected'));
    mergeBtn?.click();
    expect(reviewSpy).toHaveBeenCalledWith({
      selectedBranch: 'candidate/cand-1',
      accepted: true,
      reason: '',
    });
  });
});