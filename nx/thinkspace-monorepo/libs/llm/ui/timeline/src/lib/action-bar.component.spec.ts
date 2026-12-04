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

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('should display the selected turn count and apply the position class', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    const container = compiled.firstElementChild as HTMLElement;

    expect(compiled.textContent).toContain('3');
    expect(compiled.textContent).toContain('Turns Selected');
    expect(container.className).toContain('bottom-6');
    expect(container.className).not.toContain('top-6');
  });

  it('should emit tag, tombstone, fork, pin_ui, pin_context, and cancelRequested actions', () => {
    const emitSpy = vi.spyOn(component.actionRequested, 'emit');
    const cancelSpy = vi.spyOn(component.cancelRequested, 'emit');
    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Tag Context'))?.click();
    expect(emitSpy).toHaveBeenCalledWith('tag');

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