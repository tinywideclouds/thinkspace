import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import {
  ComposerCommand,
  EscalationFlow,
  ThinkStateShortcut,
} from '@org/llm-core-facade';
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

  const sampleCommands: ComposerCommand[] = [
    {
      id: 'flow:guided_epic',
      slash: '/guided',
      label: 'Guided Epic',
      description: 'Run a timeline-paced multi-phase DAG.',
      kind: 'mode',
      flow: 'guided_epic',
      requireArg: false,
    },
    {
      id: 'flow:audit_race',
      slash: '/race-audit',
      label: 'Race Audit',
      description: 'Run black-box adversarial race pipeline.',
      kind: 'mode',
      flow: 'audit_race',
      requireArg: true,
    },
    {
      id: 'role:architect',
      slash: '/architect',
      aliases: ['/plan'],
      label: 'Architect',
      description: 'Route directly to Lead Architect.',
      kind: 'mode',
      role: 'manager',
      requireArg: true,
    },
    {
      id: 'group:sub',
      slash: '/sub',
      aliases: ['/submenu'],
      label: 'Subcommands',
      description: 'Group of nested subcommands.',
      kind: 'mode',
      subcommands: [
        {
          id: 'sub:one',
          slash: '/sub one',
          label: 'First Subcommand',
          description: 'Execute first nested flow.',
          kind: 'mode',
          flow: 'sub_flow_one',
          requireArg: false,
        },
        {
          id: 'sub:two',
          slash: '/sub two',
          label: 'Second Subcommand',
          description: 'Execute second nested flow.',
          kind: 'mode',
          flow: 'sub_flow_two',
          requireArg: false,
        },
      ],
    },
    {
      id: 'shortcut:review_tests',
      slash: '/review-tests',
      label: 'Review Tests',
      description: 'Audit and expand unit tests across packages.',
      kind: 'template',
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

  it('should not emit if input is empty and no command is active', () => {
    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');

    component.submit('   ');

    expect(emitSpy).not.toHaveBeenCalled();
  });

  it('starts with the drawer collapsed and toggles open via the left button', () => {
    componentRef.setInput('shortcuts', sampleShortcuts);
    componentRef.setInput('hasChatRole', true);
    fixture.detectChanges();

    expect(component.isDrawerVisible()).toBe(false);

    const toggleBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Toggle role and task shortcuts"]'
    ) as HTMLButtonElement;
    expect(toggleBtn).toBeTruthy();
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('false');

    toggleBtn.click();
    fixture.detectChanges();
    expect(component.isDrawerVisible()).toBe(true);
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('true');

    toggleBtn.click();
    fixture.detectChanges();
    expect(component.isDrawerVisible()).toBe(false);
  });

  it('opens the slash command drawer when "/" is typed, narrows options, and stages a mode command above textarea', () => {
    componentRef.setInput('commands', sampleCommands);
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');
    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    textarea.value = '/';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.isSlashFiltering()).toBe(true);
    expect(component.isDrawerVisible()).toBe(true);
    expect(component.filteredCommands()).toHaveLength(5);

    textarea.value = '/race';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.filteredCommands().map((c) => c.slash)).toEqual(['/race-audit']);

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Tab', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(component.activeCommand()?.slash).toBe('/race-audit');
    expect(component.activeCommand()?.kind).toBe('mode');
    expect(textarea.value).toBe('');
    expect(fixture.nativeElement.textContent).toContain('Race Audit');
    expect(fixture.nativeElement.textContent).toContain('flow: audit_race');

    expect(component.submit('   ')).toBe(false);
    expect(component.submit('Audit token cache concurrency')).toBe(true);
    expect(emitSpy).toHaveBeenCalledWith({
      text: 'Audit token cache concurrency',
      roleOverride: undefined,
      flowOverride: undefined,
      targetFlow: 'audit_race',
    });

    component.clearCommand();
    textarea.value = '/plan Extract pure session helpers';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.activeCommand()?.slash).toBe('/architect');
    expect(textarea.value).toBe('Extract pure session helpers');

    component.clearCommand();
    textarea.value = '/etc/hosts';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.isSlashFiltering()).toBe(false);
  });

  it('drills into subcommands when a parent command is typed or clicked and stages/executes the chosen subcommand', () => {
    componentRef.setInput('commands', sampleCommands);
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');
    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    // 1. Typing "/sub" immediately drills into /sub's subcommands
    textarea.value = '/sub';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.activeSlashParent()?.id).toBe('group:sub');
    expect(component.filteredCommands().map((c) => c.slash)).toEqual([
      '/sub one',
      '/sub two',
    ]);

    // 2. Typing "/sub tw" narrows subcommands
    textarea.value = '/sub tw';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.filteredCommands().map((c) => c.slash)).toEqual(['/sub two']);

    // 3. Pressing Enter stages the subcommand; second Enter dispatches its targetFlow
    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(component.activeCommand()?.id).toBe('sub:two');
    expect(textarea.value).toBe('');

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(emitSpy).toHaveBeenCalledWith({
      text: '',
      roleOverride: undefined,
      flowOverride: undefined,
      targetFlow: 'sub_flow_two',
    });
  });

  it('stages a template shortcut above textarea, allows Edit instruction unlock, and submits with separate additionalContext', () => {
    componentRef.setInput('shortcuts', sampleShortcuts);
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');
    const activitySpy = vi.spyOn(component.userActivity, 'emit');

    component.toggleToolbar();
    fixture.detectChanges();

    const options = Array.from(
      fixture.nativeElement.querySelectorAll('button[role="option"]')
    ) as HTMLButtonElement[];
    const chipBtn = options.find((b) => b.textContent?.includes('Review Tests'));
    expect(chipBtn).toBeTruthy();
    chipBtn!.click();
    fixture.detectChanges();

    expect(component.activeShortcut()?.id).toBe('review_tests');
    expect(component.isEditingShortcutPrompt()).toBe(false);
    expect(activitySpy).toHaveBeenCalled();

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    const editBtn = buttons.find((b) => b.textContent?.includes('Edit instruction'));
    expect(editBtn).toBeTruthy();
    editBtn!.click();
    fixture.detectChanges();

    expect(component.isEditingShortcutPrompt()).toBe(true);
    component.shortcutPromptText.set('Audit session tests only.');
    fixture.detectChanges();

    expect(component.isShortcutModified()).toBe(true);

    component.submit('Focus on turn/helpers.go');

    expect(emitSpy).toHaveBeenCalledWith({
      text: 'Audit session tests only.',
      additionalContext: 'Focus on turn/helpers.go',
      roleOverride: 'manager',
      flowOverride: EscalationFlow.GUIDED_EPIC,
      targetFlow: 'guided_epic',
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