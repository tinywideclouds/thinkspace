import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { EscalationFlow, ThinkStateShortcut } from '@org/llm-core-facade';
import { ChatInputComponent } from './chat-input.component';
import { vi, describe, beforeEach, it, expect } from 'vitest';

describe('ChatInputComponent', () => {
  let component: ChatInputComponent;
  let fixture: ComponentFixture<ChatInputComponent>;
  let componentRef: ComponentRef<ChatInputComponent>;

  const sampleShortcuts: ThinkStateShortcut[] = [
    {
      id: 'review_tests',
      label: 'Review Tests',
      role: 'manager',
      flow: 'guided_epic',
      prompt: 'Audit and expand unit tests across packages.',
    },
  ];

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatInputComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatInputComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    fixture.detectChanges();
  });

  it('should emit sendPrompt with trimmed text on normal submit', () => {
    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');

    component.submit(' Hello World ');

    expect(emitSpy).toHaveBeenCalledWith({
      text: 'Hello World',
      roleOverride: undefined,
    });
  });

  it('should not emit if input is empty and no shortcut is active', () => {
    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');

    component.submit('   ');

    expect(emitSpy).not.toHaveBeenCalled();
  });

  it('starts with the shortcuts & role drawer collapsed and toggles open via the left button', () => {
    componentRef.setInput('shortcuts', sampleShortcuts);
    componentRef.setInput('hasChatRole', true);
    fixture.detectChanges();

    expect(component.isToolbarOpen()).toBe(false);

    const toggleBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Toggle role and task shortcuts"]'
    ) as HTMLButtonElement;
    expect(toggleBtn).toBeTruthy();
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('false');

    toggleBtn.click();
    fixture.detectChanges();
    expect(component.isToolbarOpen()).toBe(true);
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('true');

    toggleBtn.click();
    fixture.detectChanges();
    expect(component.isToolbarOpen()).toBe(false);
  });

  it('should insert a locked shortcut chip, allow explicit Edit instruction unlock, and submit with separate additionalContext', () => {
    componentRef.setInput('shortcuts', sampleShortcuts);
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');
    const activitySpy = vi.spyOn(component.userActivity, 'emit');

    // Open toolbar and click shortcut chip
    component.toggleToolbar();
    fixture.detectChanges();

    const chipBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: any) => b.textContent?.includes('Review Tests')) as HTMLButtonElement;
    chipBtn.click();
    fixture.detectChanges();

    expect(component.activeShortcut()?.id).toBe('review_tests');
    expect(component.isEditingShortcutPrompt()).toBe(false);
    expect(activitySpy).toHaveBeenCalled();

    // Unlock core instruction via "Edit instruction" button
    const editBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: any) => b.textContent?.includes('Edit instruction')) as HTMLButtonElement;
    editBtn.click();
    fixture.detectChanges();

    expect(component.isEditingShortcutPrompt()).toBe(true);
    component.shortcutPromptText.set('Audit session tests only.');
    fixture.detectChanges();

    expect(component.isShortcutModified()).toBe(true);

    // Submit with separate "Add to" notes
    component.submit('Focus on turn/helpers.go');

    expect(emitSpy).toHaveBeenCalledWith({
      text: 'Audit session tests only.',
      additionalContext: 'Focus on turn/helpers.go',
      roleOverride: 'manager',
      flowOverride: EscalationFlow.GUIDED_EPIC,
    });
  });

  it('should pass roleOverride manager when Chat/Architect toggle is set to manager', () => {
    componentRef.setInput('hasChatRole', true);
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');
    component.selectedRole.set('manager');
    component.submit('Draft a refactor plan');

    expect(emitSpy).toHaveBeenCalledWith({
      text: 'Draft a refactor plan',
      roleOverride: 'manager',
    });
  });
});