import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { WorkPackage } from '@org/llm-core-facade';
import { EpicPhasePanelComponent } from './epic-phase-panel.component';

describe('EpicPhasePanelComponent', () => {
  let component: EpicPhasePanelComponent;
  let fixture: ComponentFixture<EpicPhasePanelComponent>;
  let componentRef: ComponentRef<EpicPhasePanelComponent>;

  const samplePkg: WorkPackage = {
    id: 'wp-1',
    title: 'Core Specs',
    instruction: 'Define ModelSpec',
    dependsOn: [],
    targetFiles: ['src/config.go'],
    agentCount: 1,
    requireGate: false,
    status: 'pending',
    attempt: 0,
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [EpicPhasePanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(EpicPhasePanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('waveIndex', 0);
    componentRef.setInput('packages', [samplePkg]);
    componentRef.setInput('editable', true);
    fixture.detectChanges();
  });

  it('renders phase packages and emits fanInModeChanged, phaseGateToggled, and packageSelected', () => {
    const modeSpy = vi.spyOn(component.fanInModeChanged, 'emit');
    const gateSpy = vi.spyOn(component.phaseGateToggled, 'emit');
    const pkgSpy = vi.spyOn(component.packageSelected, 'emit');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Graph Only'))?.click();
    expect(modeSpy).toHaveBeenCalledWith('graph_only');

    const checkbox = fixture.nativeElement.querySelector(
      'input[type="checkbox"]'
    ) as HTMLInputElement;
    checkbox.dispatchEvent(new Event('change'));
    expect(gateSpy).toHaveBeenCalledTimes(1);

    buttons.find((b) => b.textContent?.includes('wp-1'))?.click();
    expect(pkgSpy).toHaveBeenCalledWith(samplePkg);
  });
});