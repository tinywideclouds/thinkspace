import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { ActionBarComponent } from './action-bar.component';
import { describe, beforeEach, it, expect, vi } from 'vitest';

describe('ActionBarComponent', () => {
  let component: ActionBarComponent;
  let fixture: ComponentFixture<ActionBarComponent>;
  let componentRef: ComponentRef<ActionBarComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ActionBarComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ActionBarComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('selectedCount', 3);
    componentRef.setInput('position', 'bottom');
    componentRef.setInput('existingTags', ['noir', 'bogart']);

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('displays the selected turn count and applies the position class', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    const container = compiled.firstElementChild as HTMLElement;

    expect(compiled.textContent).toContain('3');
    expect(compiled.textContent).toContain('Turns Selected');
    expect(container.className).toContain('bottom-6');
    expect(container.className).not.toContain('top-6');
  });

  it('emits bulk actions and opens inline batch tag editor to submit add/remove/replace payloads', () => {
    const emitSpy = vi.spyOn(component.actionRequested, 'emit');
    const tagBatchSpy = vi.spyOn(component.tagBatchSubmitted, 'emit');
    const cancelSpy = vi.spyOn(component.cancelRequested, 'emit');
    const host = fixture.nativeElement as HTMLElement;
    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Tag Context'))?.click();
    fixture.detectChanges();
    expect(emitSpy).toHaveBeenCalledWith('tag');
    expect(component.isTagEditorOpen()).toBe(true);

    // Mark 'noir' for removal and add '[Sinners], #Blues'
    const removeNoirBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('#noir')
    ) as HTMLButtonElement;
    removeNoirBtn.click();

    const inputEl = host.querySelector(
      'input[aria-label="Batch tags to add or replace"]'
    ) as HTMLInputElement;
    inputEl.value = '[Sinners], #Blues';
    inputEl.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const applyBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Apply Tags')
    ) as HTMLButtonElement;
    applyBtn.click();

    expect(tagBatchSpy).toHaveBeenCalledWith({
      addTags: ['sinners', 'blues'],
      removeTags: ['noir'],
    });
    expect(component.isTagEditorOpen()).toBe(false);

    buttons.find((b) => b.textContent?.includes('Tombstone'))?.click();
    expect(emitSpy).toHaveBeenCalledWith('tombstone');

    buttons.find((b) => b.textContent?.includes('Fork Branch'))?.click();
    expect(emitSpy).toHaveBeenCalledWith('fork');

    buttons.find((b) => b.textContent?.includes('Pin UI'))?.click();
    expect(emitSpy).toHaveBeenCalledWith('pin_ui');

    buttons.find((b) => b.textContent?.includes('Pin LLM'))?.click();
    expect(emitSpy).toHaveBeenCalledWith('pin_context');

    buttons.find((b) => b.textContent?.includes('Cancel'))?.click();
    expect(cancelSpy).toHaveBeenCalled();

    buttons.find((b) => b.textContent?.includes('Detach'))?.click();
    expect(emitSpy).toHaveBeenCalledWith('detach');
  });
});