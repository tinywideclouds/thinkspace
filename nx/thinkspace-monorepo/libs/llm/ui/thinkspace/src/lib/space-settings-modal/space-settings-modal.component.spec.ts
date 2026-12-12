import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { SpaceSettings } from '@org/llm-domain-thinkspace';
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

  it('should hydrate controls from input settings and hide adversarial options when supportsChallenge is false', () => {
    expect(component.guidedAutoContinueSeconds()).toBe(300);
    expect(component.allowGuidedEpic()).toBe(true);
    expect(component.allowAgenticEpic()).toBe(false);
    expect(fixture.nativeElement.querySelector('#challengeTriggerSelect')).toBeNull();

    const saveSpy = vi.spyOn(component.saved, 'emit');

    component.guidedAutoContinueSeconds.set(60);
    component.allowAgenticEpic.set(true);
    fixture.detectChanges();

    component.onSave();

    expect(saveSpy).toHaveBeenCalledWith({
      ...initialSettings,
      guidedAutoContinueSeconds: 60,
      allowAgenticEpic: true,
      challengeTrigger: '',
      challengeRetention: '',
    });
  });

  it('should render and persist adversarial trigger and retention settings when supportsChallenge is true', () => {
    componentRef.setInput('supportsChallenge', true);
    fixture.detectChanges();

    const triggerSelect = fixture.nativeElement.querySelector(
      '#challengeTriggerSelect'
    ) as HTMLSelectElement;
    const retentionSelect = fixture.nativeElement.querySelector(
      '#challengeRetentionSelect'
    ) as HTMLSelectElement;
    expect(triggerSelect).toBeTruthy();
    expect(retentionSelect).toBeTruthy();

    triggerSelect.value = 'auto_before_review';
    triggerSelect.dispatchEvent(new Event('change'));
    retentionSelect.value = 'ephemeral';
    retentionSelect.dispatchEvent(new Event('change'));
    fixture.detectChanges();

    const saveSpy = vi.spyOn(component.saved, 'emit');
    component.onSave();

    expect(saveSpy).toHaveBeenCalledWith({
      ...initialSettings,
      challengeTrigger: 'auto_before_review',
      challengeRetention: 'ephemeral',
    });
  });
});