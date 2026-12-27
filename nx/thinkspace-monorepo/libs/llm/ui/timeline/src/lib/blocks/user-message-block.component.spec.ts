import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { UserMessageBlockComponent } from './user-message-block.component';

describe('UserMessageBlockComponent', () => {
  let component: UserMessageBlockComponent;
  let fixture: ComponentFixture<UserMessageBlockComponent>;
  let componentRef: ComponentRef<UserMessageBlockComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [UserMessageBlockComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(UserMessageBlockComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('id', 'msg-123');
    componentRef.setInput('content', 'Hello World');

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('renders content, optional transitioned_to metadata badge, and suppresses badge when a dedicated transition pill is rendered', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Hello World');
    expect(compiled.textContent).not.toContain('Transitioned to:');

    componentRef.setInput('metadata', { transitioned_to: 'golang' });
    fixture.detectChanges();
    expect(compiled.textContent).toContain('⚡ Transitioned to: golang');

    componentRef.setInput('suppressTransitionBadge', true);
    fixture.detectChanges();
    expect(compiled.textContent).not.toContain('⚡ Transitioned to: golang');
  });

  it('renders attached Wikipedia context chips directly under the user bubble', () => {
    componentRef.setInput('metadata', {
      context_sources: JSON.stringify([
        {
          kind: 'wikipedia',
          title: 'Epic of Gilgamesh',
          url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          description: 'Epic poem from ancient Mesopotamia',
        },
      ]),
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    const region = compiled.querySelector('[aria-label="Attached context sources"]') as HTMLElement;
    expect(region).toBeTruthy();

    const link = region.querySelector('a') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toBe('https://en.wikipedia.org/wiki/Epic_of_Gilgamesh');
    expect(link.textContent).toContain('Epic of Gilgamesh');
  });

  it('renders (!) Retry action on failed/interrupted metadata or isUnanswered input and emits retryRequested', () => {
    const retrySpy = vi.spyOn(component.retryRequested, 'emit');

    componentRef.setInput('metadata', {
      delivery_status: 'failed',
      delivery_error: 'Error 503: high demand',
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Not delivered');
    expect(compiled.textContent).toContain('Error 503: high demand');

    const retryBtn = compiled.querySelector(
      'button[aria-label="Retry unanswered prompt"]'
    ) as HTMLButtonElement;
    retryBtn.click();
    expect(retrySpy).toHaveBeenCalledWith('msg-123');

    componentRef.setInput('metadata', {
      delivery_status: 'interrupted',
      delivery_error: 'Turn interrupted before completion. Retry to continue.',
    });
    fixture.detectChanges();
    expect(compiled.textContent).toContain('Interrupted');

    componentRef.setInput('metadata', {});
    componentRef.setInput('isUnanswered', true);
    fixture.detectChanges();
    expect(compiled.textContent).toContain('No response');
  });

  it('swaps to inline composer in edit mode and emits inlineEditSaved and forkRequested', () => {
    const saveSpy = vi.spyOn(component.inlineEditSaved, 'emit');
    const forkSpy = vi.spyOn(component.forkRequested, 'emit');

    expect(fixture.nativeElement.querySelectorAll('button').length).toBe(0);

    componentRef.setInput('isEditMode', true);
    fixture.detectChanges();

    const buttons = fixture.nativeElement.querySelectorAll('button') as NodeListOf<HTMLButtonElement>;
    expect(buttons.length).toBe(2);
    buttons[1].click();
    expect(forkSpy).toHaveBeenCalledWith('msg-123');

    buttons[0].click();
    fixture.detectChanges();
    expect(component.isEditing()).toBe(true);
    expect(fixture.nativeElement.querySelector('llm-inline-edit-composer')).toBeTruthy();

    component.onSave('Updated prompt');
    expect(saveSpy).toHaveBeenCalledWith({ eventId: 'msg-123', newText: 'Updated prompt' });
    expect(component.isEditing()).toBe(false);
  });
});