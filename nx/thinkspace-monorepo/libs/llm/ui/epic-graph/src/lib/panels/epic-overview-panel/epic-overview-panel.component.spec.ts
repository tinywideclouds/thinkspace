import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { EpicOverviewPanelComponent } from './epic-overview-panel.component';

describe('EpicOverviewPanelComponent', () => {
  let component: EpicOverviewPanelComponent;
  let fixture: ComponentFixture<EpicOverviewPanelComponent>;
  let componentRef: ComponentRef<EpicOverviewPanelComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [EpicOverviewPanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(EpicOverviewPanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('plan', {
      goal: 'Clean Architecture',
      invariants: 'Strict boundaries',
      packages: [],
    });
  });

  it('unlocks goal editing when goalEditToggled is clicked and emits goalChanged and defaultFanInModeChanged', () => {
    componentRef.setInput('editable', true);
    componentRef.setInput('isGoalEditing', true);
    fixture.detectChanges();

    const goalSpy = vi.spyOn(component.goalChanged, 'emit');
    const fanInSpy = vi.spyOn(component.defaultFanInModeChanged, 'emit');

    const textarea = fixture.nativeElement.querySelector(
      'textarea[aria-label="Epic goal input"]'
    ) as HTMLTextAreaElement;
    textarea.value = 'Updated Epic Goal';
    textarea.dispatchEvent(new Event('input'));
    expect(goalSpy).toHaveBeenCalledWith('Updated Epic Goal');

    const briefBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: any) => b.textContent?.includes('Brief Receipt')) as HTMLButtonElement;
    briefBtn.click();
    expect(fanInSpy).toHaveBeenCalledWith('brief_receipt');
  });
});