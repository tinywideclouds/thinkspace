import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { SpaceSettings } from '@org/llm-core-facade';
import { SpaceSettingsModalComponent } from './space-settings-modal.component';

describe('SpaceSettingsModalComponent', () => {
  let component: SpaceSettingsModalComponent;
  let fixture: ComponentFixture<SpaceSettingsModalComponent>;
  let componentRef: ComponentRef<SpaceSettingsModalComponent>;

  const initialSettings: SpaceSettings = {
    reviewPolicy: { active: true, minTokens: 200, includePersona: false },
    workerReviewPolicy: { active: true, minTokens: 200, includePersona: false },
    allowGuidedEpic: true,
    allowAgenticEpic: false,
    guidedAutoContinueSeconds: 300,
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [SpaceSettingsModalComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(SpaceSettingsModalComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('spaceName', 'golang');
    componentRef.setInput('settings', initialSettings);
    fixture.detectChanges();
  });

  it('should hydrate controls from input settings and emit updated SpaceSettings on Save', () => {
    expect(component.guidedAutoContinueSeconds()).toBe(300);
    expect(component.allowGuidedEpic()).toBe(true);
    expect(component.allowAgenticEpic()).toBe(false);

    const saveSpy = vi.spyOn(component.saved, 'emit');

    component.guidedAutoContinueSeconds.set(60);
    component.allowAgenticEpic.set(true);
    fixture.detectChanges();

    component.onSave();

    expect(saveSpy).toHaveBeenCalledWith({
      ...initialSettings,
      guidedAutoContinueSeconds: 60,
      allowAgenticEpic: true,
    });
  });
});