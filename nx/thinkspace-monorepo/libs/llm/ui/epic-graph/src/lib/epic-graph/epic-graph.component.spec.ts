import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { EpicGraphPlan } from '@org/llm-domain-chat';
import { EpicGraphComponent } from './epic-graph.component';

describe('EpicGraphComponent', () => {
  let component: EpicGraphComponent;
  let fixture: ComponentFixture<EpicGraphComponent>;
  let componentRef: ComponentRef<EpicGraphComponent>;

  const plan: EpicGraphPlan = {
    goal: 'Guided Refactor',
    invariants: 'Pure models',
    packages: [
      {
        id: 'wp-1',
        title: 'Contracts',
        instruction: 'Define ModelSpec',
        dependsOn: [],
        targetFiles: ['internal/thinkstate/config.go'],
        agentCount: 1,
        requireGate: true,
        status: 'completed',
        attempt: 1,
      },
      {
        id: 'wp-2',
        title: 'Assembler',
        instruction: 'Implement adopt_files',
        dependsOn: ['wp-1'],
        targetFiles: [
          'internal/session/turn/candidate_assembler.go',
          'internal/session/turn/synthesis.go',
        ],
        agentCount: 2,
        requireGate: false,
        status: 'running',
        recoveryGuidance: 'Preserve verified files',
        attempt: 2,
      },
    ],
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [EpicGraphComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(EpicGraphComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('plan', plan);
    componentRef.setInput('editable', true);
    fixture.detectChanges();
  });

  it('renders Kahn wave lanes, dashed review edges, gate chips, and toggles requireGate directly from the card chip', () => {
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Phase 1');
    expect(text).toContain('Phase 2');
    expect(text).toContain('wp-1');
    expect(text).toContain('🔒 Gate');
    expect(text).toContain('🔓 Gate');
    expect(text).toContain('⚔️ 2 agents');

    const gateSpy = vi.spyOn(component.gateToggled, 'emit');
    const clickSpy = vi.spyOn(component.packageClicked, 'emit');

    const unlockedGateBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: unknown) =>
      (b as HTMLButtonElement).textContent?.includes('🔓 Gate')
    ) as HTMLButtonElement;
    unlockedGateBtn.click();

    expect(gateSpy).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'wp-2', requireGate: true })
    );
    expect(clickSpy).not.toHaveBeenCalled();
  });

  it('emits packageClicked on click, packageZoomRequested on double-click, and phaseSelected on Phase header click', () => {
    const clickSpy = vi.spyOn(component.packageClicked, 'emit');
    const zoomSpy = vi.spyOn(component.packageZoomRequested, 'emit');
    const phaseSpy = vi.spyOn(component.phaseSelected, 'emit');

    const cards = Array.from(
      fixture.nativeElement.querySelectorAll('[role="button"]')
    ) as HTMLElement[];
    const wp2Card = cards.find((c) => c.textContent?.includes('wp-2'));
    wp2Card?.click();
    expect(clickSpy).toHaveBeenCalledWith(plan.packages[1]);

    wp2Card?.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
    expect(zoomSpy).toHaveBeenCalledWith(plan.packages[1]);

    const phaseHeaderBtn = Array.from(
      fixture.nativeElement.querySelectorAll('ui-wave-lanes button')
    ).find((b: unknown) =>
      (b as HTMLButtonElement).textContent?.includes('Phase 2')
    ) as HTMLButtonElement;
    phaseHeaderBtn.click();
    expect(phaseSpy).toHaveBeenCalledWith(1);
  });
});