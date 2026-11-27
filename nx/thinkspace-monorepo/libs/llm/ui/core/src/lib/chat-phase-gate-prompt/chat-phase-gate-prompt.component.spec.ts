import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import { PhaseGateAction, PhaseGateState } from '@org/llm-core-facade';
import { ChatPhaseGatePromptComponent } from './chat-phase-gate-prompt.component';

describe('ChatPhaseGatePromptComponent', () => {
  let component: ChatPhaseGatePromptComponent;
  let fixture: ComponentFixture<ChatPhaseGatePromptComponent>;
  let componentRef: ComponentRef<ChatPhaseGatePromptComponent>;

  let fakeNowMs: number;

  beforeEach(async () => {
    vi.useFakeTimers();
    fakeNowMs = 1_795_800_000_000;

    vi.stubGlobal('Temporal', {
      Now: {
        instant: () => ({ epochMilliseconds: fakeNowMs }),
      },
      Instant: {
        from: (s: string) => ({ epochMilliseconds: Date.parse(s), toString: () => s }),
      },
    });

    await TestBed.configureTestingModule({
      imports: [ChatPhaseGatePromptComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatPhaseGatePromptComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('should render phase progress, live countdown, and tick down each second', () => {
    const deadlineMs = fakeNowMs + 65_000;
    const gate: PhaseGateState = {
      phaseIndex: 1,
      totalPackages: 3,
      completedPackages: 1,
      completedPackageIds: ['wp-1'],
      nextPackageIds: ['wp-2', 'wp-3'],
      prompt: 'Phase 1 merged and verified.',
      autoContinueAt: { epochMilliseconds: deadlineMs } as unknown as Temporal.Instant,
      remainingSeconds: 65,
      paused: false,
    };

    componentRef.setInput('gate', gate);
    fixture.detectChanges();

    expect(component.formattedCountdown()).toBe('1:05');
    expect(fixture.nativeElement.textContent).toContain('Phase 1 Complete');
    expect(fixture.nativeElement.textContent).toContain('wp-2');

    fakeNowMs += 5_000;
    vi.advanceTimersByTime(5_000);
    fixture.detectChanges();

    expect(component.formattedCountdown()).toBe('1:00');
  });

  it('should emit decision and pauseToggled actions on button clicks', () => {
    const gate: PhaseGateState = {
      phaseIndex: 2,
      totalPackages: 4,
      completedPackages: 2,
      completedPackageIds: ['wp-2'],
      nextPackageIds: ['wp-3'],
      prompt: 'Phase 2 complete.',
      autoContinueAt: null,
      remainingSeconds: 120,
      paused: true,
    };

    componentRef.setInput('gate', gate);
    fixture.detectChanges();

    const decisionSpy = vi.spyOn(component.decision, 'emit');
    const pauseSpy = vi.spyOn(component.pauseToggled, 'emit');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Continue Now'))?.click();
    expect(decisionSpy).toHaveBeenCalledWith({ action: PhaseGateAction.CONTINUE });

    buttons.find((b) => b.textContent?.includes('Resume Timer'))?.click();
    expect(pauseSpy).toHaveBeenCalledWith(false);

    buttons.find((b) => b.textContent?.includes('Stop Epic'))?.click();
    expect(decisionSpy).toHaveBeenCalledWith({ action: PhaseGateAction.STOP });
  });
});