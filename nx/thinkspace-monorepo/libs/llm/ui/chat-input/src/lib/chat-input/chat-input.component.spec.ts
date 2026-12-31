import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { vi, describe, beforeEach, it, expect } from 'vitest';
import { EscalationFlow } from '@org/llm-domain-chat';
import {
  ComposerCommand,
  ThinkStateShortcut,
  buildFallbackTagCommand,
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

  it('starts with drawers collapsed and toggles commands and options drawers mutually exclusively', () => {
    componentRef.setInput('shortcuts', sampleShortcuts);
    componentRef.setInput('hasChatRole', true);
    fixture.detectChanges();

    expect(component.isDrawerVisible()).toBe(false);
    expect(component.isCommandsDrawerOpen()).toBe(false);
    expect(component.isOptionsDrawerOpen()).toBe(false);

    const commandsBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Toggle role and task shortcuts"]'
    ) as HTMLButtonElement;
    const optionsBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Toggle send and context options"]'
    ) as HTMLButtonElement;
    expect(commandsBtn).toBeTruthy();
    expect(optionsBtn).toBeTruthy();
    expect(commandsBtn.getAttribute('aria-expanded')).toBe('false');
    expect(optionsBtn.getAttribute('aria-expanded')).toBe('false');

    // Open commands drawer via left button
    commandsBtn.click();
    fixture.detectChanges();
    expect(component.isCommandsDrawerOpen()).toBe(true);
    expect(component.isOptionsDrawerOpen()).toBe(false);
    expect(commandsBtn.getAttribute('aria-expanded')).toBe('true');
    expect(optionsBtn.getAttribute('aria-expanded')).toBe('false');

    // Clicking right options button switches cleanly to options and closes commands
    optionsBtn.click();
    fixture.detectChanges();
    expect(component.isCommandsDrawerOpen()).toBe(false);
    expect(component.isOptionsDrawerOpen()).toBe(true);
    expect(commandsBtn.getAttribute('aria-expanded')).toBe('false');
    expect(optionsBtn.getAttribute('aria-expanded')).toBe('true');

    // Clicking right options button again collapses options
    optionsBtn.click();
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
    expect(component.isCommandsDrawerOpen()).toBe(true);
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

    component.toggleCommandsDrawer();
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

  it('opens the full-width tabbed options drawer via the right status pill, updates live summary text, and pins model choice across turns', () => {
    const sendSpy = vi.spyOn(component.sendPrompt, 'emit');

    componentRef.setInput('hasChatRole', true);
    componentRef.setInput('modePresets', [
      { id: 'auto', label: 'Auto', defaultStrategy: 'medium' },
      { id: 'chat', label: 'Chat', role: 'chat', model: 'gemini-4-neon', defaultStrategy: 'medium' },
      { id: 'architect', label: 'Architect', role: 'manager', model: 'gemini-4-carbon', defaultStrategy: 'long' },
    ]);
    componentRef.setInput('availableModels', [
      { id: 'chat', family: 'gemini', name: 'gemini-4-neon', description: 'Balanced chat' },
      { id: 'deep', family: 'gemini', name: 'gemini-4-carbon', description: 'Deep architect' },
      { id: 'fast', family: 'gemini', name: 'gemini-4-helium', description: 'Fast worker' },
    ]);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    const rightToggleBtn = host.querySelector(
      'button[aria-label="Toggle send and context options"]'
    ) as HTMLButtonElement;
    expect(rightToggleBtn.textContent).toContain('Auto');

    rightToggleBtn.click();
    fixture.detectChanges();

    expect(component.isOptionsDrawerOpen()).toBe(true);
    expect(component.isCommandsDrawerOpen()).toBe(false);

    const panel = host.querySelector('[aria-label="Send and context options"]') as HTMLElement;

    // Default tab is Model -> pick 'fast'
    const fastModelBtn = panel.querySelector(
      'button[aria-label="Select model fast"]'
    ) as HTMLButtonElement;
    fastModelBtn.click();
    fixture.detectChanges();

    // Switch to Memory tab -> pick 'Short'
    const tabs = Array.from(panel.querySelectorAll('button[role="tab"]')) as HTMLButtonElement[];
    tabs[1].click();
    fixture.detectChanges();
    Array.from(panel.querySelectorAll('button'))
      .find((b) => b.textContent?.includes('Short'))
      ?.click();
    fixture.detectChanges();

    // Switch to Role tab -> pick 'Architect'
    tabs[2].click();
    fixture.detectChanges();
    Array.from(panel.querySelectorAll('button'))
      .find((b) => b.textContent?.includes('Architect'))
      ?.click();
    fixture.detectChanges();

    expect(component.sendOptionsSummaryLabel()).toBe('Architect · Short · fast');
    expect(rightToggleBtn.textContent).toContain('Architect · Short · fast');

    const textarea = host.querySelector('textarea') as HTMLTextAreaElement;
    textarea.value = 'One-shot turn';
    component.submitAndReset(textarea);
    fixture.detectChanges();

    expect(sendSpy).toHaveBeenLastCalledWith({
      text: 'One-shot turn',
      roleOverride: 'manager',
      contextStrategy: 'short',
      modelOverride: 'fast',
    });

    // Unpinned: model, memory, and role all reset to auto / default after submitAndReset
    expect(component.selectedModePresetId()).toBe('auto');
    expect(component.selectedContextStrategy()).toBe('auto');
    expect(component.modelOverride()).toBe('');
    expect(component.isOptionsDrawerOpen()).toBe(false);
    expect(component.sendOptionsSummaryLabel()).toBe('Auto');

    // Reopen on Model tab, select 'fast' + click 'Pin model', and verify model stays pinned across submitAndReset
    rightToggleBtn.click();
    fixture.detectChanges();
    tabs[0].click();
    fixture.detectChanges();

    (panel.querySelector('button[aria-label="Select model fast"]') as HTMLButtonElement).click();
    (panel.querySelector('button[aria-label="Pin model choice across turns"]') as HTMLButtonElement).click();
    fixture.detectChanges();

    textarea.value = 'Pinned model turn';
    component.submitAndReset(textarea);
    fixture.detectChanges();

    expect(component.isModelPinned()).toBe(true);
    expect(component.modelOverride()).toBe('fast');
    expect(component.sendOptionsSummaryLabel()).toBe('fast');
  });

  it('keeps textarea editable while canSubmit is false, blocks Enter/Send without clearing draft, and submits once ready', () => {
    const sendSpy = vi.spyOn(component.sendPrompt, 'emit');
    const host = fixture.nativeElement as HTMLElement;
    const textarea = host.querySelector('textarea') as HTMLTextAreaElement;

    componentRef.setInput('canSubmit', false);
    componentRef.setInput('submitBlockedLabel', 'Syncing…');
    fixture.detectChanges();

    expect(textarea.disabled).toBe(false);
    textarea.value = 'Draft typed during cold hydration';
    component.onAdditionalInput(textarea);

    const sendBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Syncing…')
    ) as HTMLButtonElement;
    expect(sendBtn).toBeTruthy();
    expect(sendBtn.disabled).toBe(true);

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(sendSpy).not.toHaveBeenCalled();
    expect(textarea.value).toBe('Draft typed during cold hydration');

    componentRef.setInput('canSubmit', true);
    fixture.detectChanges();

    expect(sendBtn.disabled).toBe(false);
    expect(sendBtn.textContent?.trim()).toBe('Send');

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(sendSpy).toHaveBeenCalledWith({
      text: 'Draft typed during cold hydration',
      roleOverride: undefined,
    });
    expect(textarea.value).toBe('');
  });

  it('supports !g Gutenberg staging, oversized section picker slicing, and | wb direct workbench piping', () => {
    const stagedSpy = vi.spyOn(component.sourceStaged, 'emit');
    const pipeSpy = vi.spyOn(component.pipeSourceRequested, 'emit');
    const host = fixture.nativeElement as HTMLElement;
    const textarea = host.querySelector('textarea') as HTMLTextAreaElement;

    // 1. Direct pipe syntax `!w gilgamesh | wb` emits pipeSourceRequested without staging a chip
    textarea.value = '!w gilgamesh | wb';
    component.onAdditionalInput(textarea);
    componentRef.setInput('bangSuggestions', [
      {
        id: 'wiki-101',
        kind: 'wikipedia',
        title: 'Epic of Gilgamesh',
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
      },
    ]);
    fixture.detectChanges();

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(pipeSpy).toHaveBeenCalledWith({
      source: {
        kind: 'wikipedia',
        title: 'Epic of Gilgamesh',
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        retrievalUrl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
      },
      rawCommand: '!w gilgamesh | wb',
    });
    expect(component.stagedSources()).toEqual([]);

    // 2. Stage `!g frankenstein` -> emits sourceStaged -> receives oversized inspection -> user picks Letter 1
    textarea.value = '!g frankenstein';
    component.onAdditionalInput(textarea);
    componentRef.setInput('bangSuggestions', [
      {
        id: 'pg-84',
        kind: 'gutenberg',
        title: 'Frankenstein',
        url: 'gutenberg://84',
        description: 'Shelley, Mary',
      },
    ]);
    fixture.detectChanges();

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    expect(stagedSpy).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'gutenberg', url: 'gutenberg://84' })
    );

    componentRef.setInput('sourceInspections', {
      'gutenberg://84': {
        status: 'ready',
        uri: 'gutenberg://84.md',
        tocUri: 'gutenberg://84.md#toc',
        fullUri: 'gutenberg://84.md#full',
        title: 'Frankenstein',
        estimatedTokens: 105000,
        softMaxTokens: 25000,
        oversized: true,
        warning: 'Exceeds 25k soft budget',
        sections: [
          {
            id: 'letter-1',
            heading: 'Letter 1',
            level: 2,
            estimatedTokens: 1350,
            uri: 'gutenberg://84.md#letter-1',
          },
        ],
      },
    });
    fixture.detectChanges();

    const pickSectionBtn = host.querySelector(
      'button[aria-label="Choose section for Frankenstein"]'
    ) as HTMLButtonElement;
    expect(pickSectionBtn).toBeTruthy();
    expect(pickSectionBtn.textContent).toContain('Pick section');
    pickSectionBtn.click();
    fixture.detectChanges();

    const letter1Btn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Letter 1')
    ) as HTMLButtonElement;
    expect(letter1Btn).toBeTruthy();
    letter1Btn.click();
    fixture.detectChanges();

    expect(component.stagedSources()[0].url).toBe('gutenberg://84.md#letter-1');
    expect(component.stagedSources()[0].title).toBe('Frankenstein · Letter 1');
  });

  
  it('preserves prefix-dispatched /tag subcommands verbatim (both with arguments and zero-arg /tag warm)', () => {
    const tagCommand = buildFallbackTagCommand();
    componentRef.setInput('commands', [tagCommand, ...sampleCommands]);
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.sendPrompt, 'emit');
    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    // 1. Typing '/tag set ' auto-stages /tag set, requires an argument, and reconstructs '/tag set sinners, southern-gothic'
    textarea.value = '/tag set sinners, southern-gothic';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(component.activeCommand()?.slash).toBe('/tag set');
    expect(textarea.value).toBe('sinners, southern-gothic');
    expect(component.submit('   ')).toBe(false);

    component.submitAndReset(textarea);
    expect(emitSpy).toHaveBeenLastCalledWith({
      text: '/tag set sinners, southern-gothic',
      roleOverride: undefined,
    });

    // 2. Selecting zero-arg '/tag warm' submits '/tag warm' immediately on Enter with empty textarea
    textarea.value = '/tag warm';
    component.onAdditionalInput(textarea);
    fixture.detectChanges();

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();
    expect(component.activeCommand()?.slash).toBe('/tag warm');

    component.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();
    expect(emitSpy).toHaveBeenLastCalledWith({
      text: '/tag warm',
      roleOverride: undefined,
    });
  });

});