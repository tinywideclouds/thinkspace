import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ComposerCommand } from '@org/llm-domain-thinkspace';
import { StagedCommandCardComponent } from './staged-command-card.component';

describe('StagedCommandCardComponent', () => {
  let component: StagedCommandCardComponent;
  let fixture: ComponentFixture<StagedCommandCardComponent>;
  let componentRef: ComponentRef<StagedCommandCardComponent>;

  const templateCmd: ComposerCommand = {
    id: 'shortcut:review_tests',
    slash: '/review-tests',
    label: 'Review Tests',
    description: 'Audit unit tests.',
    kind: 'template',
    role: 'manager',
    flow: 'guided_epic',
    prompt: 'Original template prompt.',
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [StagedCommandCardComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(StagedCommandCardComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('command', templateCmd);
    componentRef.setInput('promptText', 'Original template prompt.');
    fixture.detectChanges();
  });

  it('renders template card, unlocks textarea on edit toggle, shows Reset when modified, and emits clear', () => {
    const editSpy = vi.spyOn(component.editToggled, 'emit');
    const changeSpy = vi.spyOn(component.promptTextChange, 'emit');
    const resetSpy = vi.spyOn(component.resetRequested, 'emit');
    const clearSpy = vi.spyOn(component.cleared, 'emit');

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Review Tests');
    expect(component.isModified()).toBe(false);

    const editBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Edit instruction')
    ) as HTMLButtonElement;
    editBtn.click();
    expect(editSpy).toHaveBeenCalledTimes(1);

    componentRef.setInput('isEditingPrompt', true);
    componentRef.setInput('promptText', 'Modified prompt.');
    fixture.detectChanges();

    expect(component.isModified()).toBe(true);
    const textarea = host.querySelector('textarea') as HTMLTextAreaElement;
    textarea.value = 'Updated again.';
    textarea.dispatchEvent(new Event('input'));
    expect(changeSpy).toHaveBeenCalledWith('Updated again.');

    const resetBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Reset')
    ) as HTMLButtonElement;
    resetBtn.click();
    expect(resetSpy).toHaveBeenCalledTimes(1);

    const clearBtn = host.querySelector(
      'button[aria-label="Remove staged command"]'
    ) as HTMLButtonElement;
    clearBtn.click();
    expect(clearSpy).toHaveBeenCalledTimes(1);
  });
});