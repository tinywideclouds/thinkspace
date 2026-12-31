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

  it('hydrates controls from input settings and hides adversarial options when supportsChallenge is false', () => {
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

  it('renders and persists adversarial trigger/retention settings and emits spaceStrategyApplied on the Memory & Tagging tab', () => {
    const strategySpy = vi.spyOn(component.spaceStrategyApplied, 'emit');

    componentRef.setInput('supportsChallenge', true);
    componentRef.setInput('strategiesCatalog', {
      spaceStrategy: {
        taggingProfile: 'cohesive',
        digestProfile: 'continuous',
        cadence: 'on_action',
        autoStampEpoch: true,
        fastDepth: 2,
      },
      effectiveStrategy: {
        taggingProfile: 'cohesive',
        digestProfile: 'continuous',
        cadence: 'on_action',
        autoStampEpoch: true,
        fastDepth: 2,
      },
      presets: [
        {
          id: 'cohesive_architecture',
          label: 'Cohesive Architecture & Code',
          description: 'Steady domain focus.',
          taggingProfile: 'cohesive',
          digestProfile: 'continuous',
          cadence: 'on_action',
          autoStampEpoch: true,
          fastDepth: 2,
        },
        {
          id: 'episodic_salon',
          label: 'Episodic Salon & Reviews',
          description: 'Clean work/subject epochs.',
          taggingProfile: 'episodic',
          digestProfile: 'episodic',
          cadence: 'on_turn',
          autoStampEpoch: false,
          fastDepth: 1,
        },
      ],
    });
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    const triggerSelect = host.querySelector(
      '#challengeTriggerSelect'
    ) as HTMLSelectElement;
    const retentionSelect = host.querySelector(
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

    // Switch to Memory & Tagging Defaults tab and apply episodic_salon at space scope
    const strategyTabBtn = Array.from(
      host.querySelectorAll('button[role="tab"]')
    ).find((b) => b.textContent?.includes('Memory & Tagging')) as HTMLButtonElement;
    expect(strategyTabBtn).toBeTruthy();
    strategyTabBtn.click();
    fixture.detectChanges();

    const episodicCard = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Episodic Salon & Reviews')
    ) as HTMLButtonElement;
    episodicCard.click();

    const intentArea = host.querySelector(
      'textarea[aria-label="Tailor space strategy intent"]'
    ) as HTMLTextAreaElement;
    intentArea.value = 'Fence each film review into its own chapter.';
    intentArea.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const applyBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Apply Space Strategy')
    ) as HTMLButtonElement;
    applyBtn.click();

    expect(strategySpy).toHaveBeenCalledWith({
      scope: 'space',
      presetId: 'episodic_salon',
      userIntent: 'Fence each film review into its own chapter.',
    });
  });
});