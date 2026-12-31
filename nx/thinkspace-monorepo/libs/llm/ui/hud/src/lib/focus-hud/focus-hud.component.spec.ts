import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { AttentionFocus, BranchTagState } from '@org/llm-domain-chat';
import { FocusHudComponent } from './focus-hud.component';

describe('FocusHudComponent', () => {
  let component: FocusHudComponent;
  let fixture: ComponentFixture<FocusHudComponent>;
  let componentRef: ComponentRef<FocusHudComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [FocusHudComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FocusHudComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    const mockFocus: AttentionFocus = {
      primaryFocus: ['architecture'],
      relatedContext: ['auth'],
      dormantLenses: ['database'],
    };

    componentRef.setInput('focus', mockFocus);
    componentRef.setInput('activeHoverTag', null);
    fixture.detectChanges();
  });

  it('renders fallback primaryFocus and relatedContext tag pills when tagState is null and emits hover/click events', () => {
    const hoverSpy = vi.spyOn(component.tagHovered, 'emit');
    const clickSpy = vi.spyOn(component.tagClicked, 'emit');

    const host = fixture.nativeElement as HTMLElement;
    const epochGroup = host.querySelector('[aria-label="Active epoch tags"]') as HTMLElement;
    const relatedGroup = host.querySelector('[aria-label="Related context tags"]') as HTMLElement;
    expect(epochGroup.textContent).toContain('#architecture');
    expect(relatedGroup.textContent).toContain('#auth');

    const authBtn = relatedGroup.querySelector('button') as HTMLButtonElement;
    authBtn.dispatchEvent(new MouseEvent('mouseenter'));
    expect(hoverSpy).toHaveBeenCalledWith('auth');

    authBtn.dispatchEvent(new MouseEvent('mouseleave'));
    expect(hoverSpy).toHaveBeenCalledWith(null);

    const archBtn = epochGroup.querySelector('button') as HTMLButtonElement;
    archBtn.click();
    expect(clickSpy).toHaveBeenCalledWith('architecture');
  });

  it('renders 3-speed BranchTagState tiers (Pinned, Epoch, Fast), dispatches /tag commands, toggles Visual/Context mode, and applies chat strategy', () => {
    const cmdSpy = vi.spyOn(component.tagCommandRequested, 'emit');
    const modeSpy = vi.spyOn(component.tagFilterModeChanged, 'emit');
    const stratSpy = vi.spyOn(component.chatStrategyApplied, 'emit');

    const tagState: BranchTagState = {
      pinnedTags: ['film'],
      epochTags: ['sinners'],
      fastTags: ['delta-blues'],
      warmTurnsRemaining: 2,
    };
    componentRef.setInput('tagState', tagState);
    componentRef.setInput('tagWarmTurns', 2);
    componentRef.setInput('strategyPresets', [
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
    ]);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('[aria-label="Pinned branch tags"]')?.textContent).toContain('#film');
    expect(host.querySelector('[aria-label="Active epoch tags"]')?.textContent).toContain('#sinners');
    expect(host.querySelector('[aria-label="Fast turn-local tags"]')?.textContent).toContain('#delta-blues');

    // Unpin button emits /tag unpin film
    (host.querySelector('button[aria-label="Unpin film"]') as HTMLButtonElement).click();
    expect(cmdSpy).toHaveBeenCalledWith({
      kind: 'unpin',
      commandText: '/tag unpin film',
    });

    // Warm (2) button disarms auto-tagging via /tag warm 0
    const warmBtn = host.querySelector('button[aria-label="Toggle auto-tagging warm-in"]') as HTMLButtonElement;
    expect(warmBtn.textContent).toContain('Warm (2)');
    warmBtn.click();
    expect(cmdSpy).toHaveBeenCalledWith({
      kind: 'warm',
      commandText: '/tag warm 0',
    });

    // Visual | Context mode toggle
    const contextBtn = Array.from(
      host.querySelectorAll('[aria-label="Tag click mode"] button')
    ).find((b) => b.textContent?.includes('Context')) as HTMLButtonElement;
    contextBtn.click();
    expect(modeSpy).toHaveBeenCalledWith('context');

    // Quick tag composer submits /tag set
    (host.querySelector('button[aria-label="Set or pin focus tags"]') as HTMLButtonElement).click();
    fixture.detectChanges();
    const tagInput = host.querySelector('input[aria-label="Focus tags input"]') as HTMLInputElement;
    tagInput.value = '[Heat], Michael-Mann';
    tagInput.dispatchEvent(new Event('input'));
    tagInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }));
    expect(cmdSpy).toHaveBeenCalledWith({
      kind: 'set',
      commandText: '/tag set heat, michael-mann',
    });

    // Chat strategy popover emits scope: 'chat'
    (host.querySelector('button[aria-label="Configure chat tagging and memory strategy"]') as HTMLButtonElement).click();
    fixture.detectChanges();
    const applyBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Apply to This Chat')
    ) as HTMLButtonElement;
    applyBtn.click();
    expect(stratSpy).toHaveBeenCalledWith({
      scope: 'chat',
      presetId: 'episodic_salon',
      pinnedTags: ['film'],
    });
  });
});