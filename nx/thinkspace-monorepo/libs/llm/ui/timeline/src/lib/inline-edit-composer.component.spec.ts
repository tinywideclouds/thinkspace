import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { InlineEditComposerComponent } from './inline-edit-composer.component';
import { describe, beforeEach, it, expect, vi } from 'vitest';

describe('InlineEditComposerComponent', () => {
  let component: InlineEditComposerComponent;
  let fixture: ComponentFixture<InlineEditComposerComponent>;
  let componentRef: ComponentRef<InlineEditComposerComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [InlineEditComposerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(InlineEditComposerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('initialText', 'Original prompt');
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('initializes with the provided text', () => {
    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;
    expect(component.editText()).toBe('Original prompt');
    expect(textarea.value).toBe('Original prompt');
  });

  it('emits save with new text when Save is clicked', () => {
    const emitSpy = vi.spyOn(component.save, 'emit');
    component.editText.set('Updated prompt');
    fixture.detectChanges();

    const saveButton = fixture.nativeElement.querySelectorAll('button')[1] as HTMLButtonElement;
    saveButton.click();

    expect(emitSpy).toHaveBeenCalledWith('Updated prompt');
  });

  it('disables save button if text has not changed', () => {
    const saveButton = fixture.nativeElement.querySelectorAll('button')[1] as HTMLButtonElement;
    expect(saveButton.disabled).toBe(true);
  });

  it('emits exit when Cancel is clicked', () => {
    const emitSpy = vi.spyOn(component.exit, 'emit');
    const cancelButton = fixture.nativeElement.querySelectorAll('button')[0] as HTMLButtonElement;
    cancelButton.click();

    expect(emitSpy).toHaveBeenCalled();
  });
});