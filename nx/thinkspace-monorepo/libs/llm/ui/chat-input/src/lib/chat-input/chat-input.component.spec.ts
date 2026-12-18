import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { vi, describe, beforeEach, it, expect } from 'vitest';
import { EscalationFlow } from '@org/llm-domain-chat';
import {
  ComposerCommand,
  ThinkStateShortcut,
} from '@org/llm-domain-thinkspace';
import { ChatInputComponent } from './chat-input.component';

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

  it('emits sendPrompt with trimmed text on normal submit', () => {
    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');

    component.submit(' Hello World ');

    expect(emitSpy).toHaveBeenCalledWith({
      text: 'Hello World',
      roleOverride: undefined,
    });
  });

  it('does not emit if input is empty and no command or context chip is active', () => {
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

  it('supports !f / !file Workbench Files and !w Wikipedia autocomplete without prefix collision, stages chips, and emits contextSources', () => {
    const querySpy = vi.spyOn(component.bangQueryChanged, 'emit');
    const sendSpy = vi.spyOn(component.sendPrompt, 'emit');
    const host = fixture.nativeElement as HTMLElement;
    const textarea = host.querySelector('textarea') as HTMLTextAreaElement;

    textarea.value = '!';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.isBangActive()).toBe(true);
    expect(component.activeBangProvider()).toBeNull();
    expect(host.textContent).toContain('!f');
    expect(host.textContent).toContain('Workbench Files');
    expect(host.textContent).toContain('!w');
    expect(host.textContent).toContain('Wikipedia');

    // Tab selects the first provider (!f Workbench Files)
    component.onKeydown(new KeyboardEvent('keydown', { key: 'Tab', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(textarea.value).toBe('!f ');
    expect(component.activeBangProvider()?.id).toBe('file');
    expect(host.textContent).toContain('Searches files inside this ThinkSpace workbench only');

    // Typing !file alias also resolves cleanly to 'file'
    textarea.value = '!file death of unama';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.activeBangProvider()?.id).toBe('file');
    expect(querySpy).toHaveBeenLastCalledWith({
      providerId: 'file',
      query: 'death of unama',
    });

    componentRef.setInput('bangSuggestions', [
      {
        id: 'epic-nodes:main/sumerian/ur-3/death-of-ur-nammu.md',
        kind: 'file',
        title: 'The Death of Ur-Nammu',
        url: 'fs://main/sumerian/ur-3/death-of-ur-nammu.md',
        description: 'main/sumerian/ur-3/death-of-ur-nammu.md — Royal elegy',
      },
    ]);
    fixture.detectChanges();

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(textarea.value).toBe('');
    expect(component.stagedSources()).toHaveLength(1);
    expect(component.stagedSources()[0].kind).toBe('file');
    expect(component.stagedSources()[0].url).toBe('fs://main/sumerian/ur-3/death-of-ur-nammu.md');

    // Also attach a !w Wikipedia chip in the same turn
    textarea.value = '!w the epic of';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.activeBangProvider()?.id).toBe('wikipedia');
    expect(querySpy).toHaveBeenLastCalledWith({
      providerId: 'wikipedia',
      query: 'the epic of',
    });

    componentRef.setInput('bangSuggestions', [
      {
        id: 'wiki-101',
        kind: 'wikipedia',
        title: 'Epic of Gilgamesh',
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        description: 'Epic poem from ancient Mesopotamia',
      },
    ]);
    fixture.detectChanges();

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(component.stagedSources()).toHaveLength(2);

    const removeWikiBtn = host.querySelector(
      'button[aria-label="Remove Epic of Gilgamesh"]'
    ) as HTMLButtonElement;
    expect(removeWikiBtn).toBeTruthy();
    removeWikiBtn.click();
    fixture.detectChanges();
    expect(component.stagedSources()).toHaveLength(1);

    textarea.value = 'Summarize the Netherworld gifts section';
    component.submitAndReset(textarea);
    fixture.detectChanges();

    expect(sendSpy).toHaveBeenCalledWith({
      text: 'Summarize the Netherworld gifts section',
      roleOverride: undefined,
      contextSources: [
        {
          kind: 'file',
          title: 'The Death of Ur-Nammu',
          url: 'fs://main/sumerian/ur-3/death-of-ur-nammu.md',
          retrievalUrl: 'fs://main/sumerian/ur-3/death-of-ur-nammu.md',
          description: 'main/sumerian/ur-3/death-of-ur-nammu.md — Royal elegy',
        },
      ],
    });
    expect(component.stagedSources()).toEqual([]);
  });

  it('drills into subcommands when a parent command is typed or clicked and stages/executes the chosen subcommand', () => {
    componentRef.setInput('commands', sampleCommands);
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');
    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    textarea.value = '/sub';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.activeSlashParent()?.id).toBe('group:sub');
    expect(component.filteredCommands().map((c) => c.slash)).toEqual([
      '/sub one',
      '/sub two',
    ]);

    textarea.value = '/sub tw';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.filteredCommands().map((c) => c.slash)).toEqual(['/sub two']);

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
    chipBtn?.click();
    fixture.detectChanges();

    expect(component.activeShortcut()?.id).toBe('review_tests');
    expect(component.isEditingShortcutPrompt()).toBe(false);
    expect(activitySpy).toHaveBeenCalled();

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    const editBtn = buttons.find((b) => b.textContent?.includes('Edit instruction'));
    expect(editBtn).toBeTruthy();
    editBtn?.click();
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

  it('passes roleOverride manager when Chat/Architect toggle is set to manager', () => {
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