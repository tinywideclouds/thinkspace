import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { EpicGraphPlan } from '@org/llm-core-facade';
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
        targetFiles: ['internal/session/turn/candidate_assembler.go', 'internal/session/turn/synthesis.go'],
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

  it('renders Kahn wave lanes, dashed review edges, status badges, gate badges, and competitive agent counts', () => {
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Phase 1');
    expect(text).toContain('Phase 2');
    expect(text).toContain('wp-1');
    expect(text).toContain('MERGED');
    expect(text).toContain('🔒 Gate');
    expect(text).toContain('⚔️ 2 agents');
    expect(text).toContain('v2');
    expect(text).toContain('2 files');

    const path = fixture.nativeElement.querySelector('svg path') as SVGPathElement;
    expect(path).toBeTruthy();
    expect(path.getAttribute('stroke-dasharray')).toBe('6 4');
  });

  it('emits packageClicked when a work package node card is clicked', () => {
    const clickSpy = vi.spyOn(component.packageClicked, 'emit');
    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    const wp2Card = buttons.find((b) => b.textContent?.includes('wp-2'));
    wp2Card?.click();

    expect(clickSpy).toHaveBeenCalledWith(plan.packages[1]);
  });
});