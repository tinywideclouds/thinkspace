import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { EpicGraphPlan, PhaseGateAction } from '@org/llm-domain-chat';
import { EpicProgressMonitorComponent } from './epic-progress-monitor.component';

describe('EpicProgressMonitorComponent', () => {
  let component: EpicProgressMonitorComponent;
  let fixture: ComponentFixture<EpicProgressMonitorComponent>;
  let componentRef: ComponentRef<EpicProgressMonitorComponent>;

  const plan: EpicGraphPlan = {
    goal: 'Refactor Models',
    invariants: '',
    packages: [
      {
        id: 'wp-1',
        title: 'Core',
        instruction: 'Do 1',
        dependsOn: [],
        targetFiles: ['a.go'],
        agentCount: 1,
        requireGate: false,
        status: 'completed',
        attempt: 1,
      },
      {
        id: 'wp-2',
        title: 'Adapter',
        instruction: 'Do 2',
        dependsOn: ['wp-1'],
        targetFiles: ['b.go'],
        agentCount: 1,
        requireGate: false,
        status: 'running',
        attempt: 1,
      },
    ],
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [EpicProgressMonitorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(EpicProgressMonitorComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('plan', plan);
    fixture.detectChanges();
  });

  it('renders completion progress, active running packages, and emits dockToggled and collapseToggled', () => {
    expect(component.progressPercent()).toBe(50);
    expect(fixture.nativeElement.textContent).toContain('1/2');
    expect(fixture.nativeElement.textContent).toContain('wp-2');
    expect(fixture.nativeElement.textContent).toContain('Undock');

    const dockSpy = vi.spyOn(component.dockToggled, 'emit');
    const collapseSpy = vi.spyOn(component.collapseToggled, 'emit');

    const undockBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Undock progress monitor"]'
    ) as HTMLButtonElement;
    undockBtn.click();
    expect(dockSpy).toHaveBeenCalledTimes(1);

    const collapseBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Collapse progress monitor"]'
    ) as HTMLButtonElement;
    collapseBtn.click();
    expect(collapseSpy).toHaveBeenCalledTimes(1);
  });

  it('hides body when collapsed is true and submits inline Phase Gate steering when expanded', () => {
    componentRef.setInput('collapsed', true);
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).not.toContain('Wave Completion');

    componentRef.setInput('collapsed', false);
    componentRef.setInput('pendingPhaseGate', {
      phaseIndex: 1,
      totalPackages: 2,
      completedPackages: 1,
      completedPackageIds: ['wp-1'],
      nextPackageIds: ['wp-2'],
      prompt: 'Phase 1 done.',
      autoContinueAt: null,
      remainingSeconds: 120,
      paused: true,
    });
    fixture.detectChanges();

    const steerSpy = vi.spyOn(component.phaseGateDecision, 'emit');
    component.steerDraft.set('Add extra nil checks');
    fixture.detectChanges();

    component.submitSteer();
    expect(steerSpy).toHaveBeenCalledWith({
      action: PhaseGateAction.STEER,
      guidance: 'Add extra nil checks',
    });
  });
});