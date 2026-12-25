import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { SendOptionsPanelComponent } from './send-options-panel.component';

describe('SendOptionsPanelComponent', () => {
  let component: SendOptionsPanelComponent;
  let fixture: ComponentFixture<SendOptionsPanelComponent>;
  let componentRef: ComponentRef<SendOptionsPanelComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [SendOptionsPanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(SendOptionsPanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('hasChatRole', true);
    componentRef.setInput('modePresets', [
      { id: 'auto', label: 'Auto', defaultStrategy: 'medium' },
      {
        id: 'chat',
        label: 'Chat',
        role: 'chat',
        model: 'gemini-4-neon',
        thinking: 'low',
        defaultStrategy: 'medium',
      },
      {
        id: 'architect',
        label: 'Architect',
        role: 'manager',
        model: 'gemini-4-carbon',
        thinking: 'high',
        defaultStrategy: 'long',
      },
    ]);
    fixture.detectChanges();
  });

  it('renders Space availableModels engine tier cards (or derives fallback cards from modePresets) and emits model, memory, role, pin, and reset events across tabs', () => {
    const presetSpy = vi.spyOn(component.modePresetSelected, 'emit');
    const stratSpy = vi.spyOn(component.contextStrategyChanged, 'emit');
    const modelSpy = vi.spyOn(component.modelOverrideChanged, 'emit');
    const pinSpy = vi.spyOn(component.modelPinToggled, 'emit');
    const resetSpy = vi.spyOn(component.resetRequested, 'emit');

    const host = fixture.nativeElement as HTMLElement;

    // Fallback engine options derived from modePresets when availableModels is empty
    const fallbackRadios = Array.from(
      host.querySelectorAll('button[role="radio"]')
    ) as HTMLButtonElement[];
    expect(fallbackRadios).toHaveLength(3); // Default + neon + carbon

    // Supply Space-scoped availableModels tiers (fast, chat, deep)
    componentRef.setInput('availableModels', [
      { id: 'chat', family: 'gemini', name: 'gemini-4-neon', description: 'Balanced chat' },
      { id: 'deep', family: 'gemini', name: 'gemini-4-carbon', description: 'Deep architect' },
      { id: 'fast', family: 'gemini', name: 'gemini-4-helium', description: 'Fast generation' },
    ]);
    fixture.detectChanges();

    // Tab 1 (default): Model selection + Pin model
    const fastBtn = host.querySelector(
      'button[aria-label="Select model fast"]'
    ) as HTMLButtonElement;
    expect(fastBtn).toBeTruthy();
    expect(fastBtn.textContent).toContain('fast');
    expect(fastBtn.textContent).toContain('gemini-4-helium');
    fastBtn.click();
    expect(modelSpy).toHaveBeenCalledWith('fast');

    const pinBtn = host.querySelector(
      'button[aria-label="Pin model choice across turns"]'
    ) as HTMLButtonElement;
    pinBtn.click();
    expect(pinSpy).toHaveBeenCalledTimes(1);

    // Tab 2: Memory strategy selection
    const tabs = Array.from(host.querySelectorAll('button[role="tab"]')) as HTMLButtonElement[];
    tabs[1].click();
    fixture.detectChanges();
    Array.from(host.querySelectorAll('button'))
      .find((b) => b.textContent?.includes('Short'))
      ?.click();
    expect(stratSpy).toHaveBeenCalledWith('short');

    // Tab 3: Role preset selection
    tabs[2].click();
    fixture.detectChanges();
    Array.from(host.querySelectorAll('button'))
      .find((b) => b.textContent?.includes('Architect'))
      ?.click();
    expect(presetSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'architect' }));

    // Reset all button appears when any non-default option is active
    componentRef.setInput('selectedContextStrategy', 'short');
    fixture.detectChanges();
    const resetBtn = host.querySelector(
      'button[aria-label="Reset send options"]'
    ) as HTMLButtonElement;
    resetBtn.click();
    expect(resetSpy).toHaveBeenCalledTimes(1);
  });
});