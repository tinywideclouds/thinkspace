import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ComposerCommand } from '@org/llm-core-facade';
import { SlashCommandDrawerComponent } from './slash-command-drawer.component';

describe('SlashCommandDrawerComponent', () => {
  let component: SlashCommandDrawerComponent;
  let fixture: ComponentFixture<SlashCommandDrawerComponent>;
  let componentRef: ComponentRef<SlashCommandDrawerComponent>;

  const nestedGroup: ComposerCommand = {
    id: 'group:sub',
    slash: '/sub',
    label: 'Nested Commands',
    description: 'Browse nested subcommands.',
    kind: 'mode',
    subcommands: [
      {
        id: 'sub:alpha',
        slash: '/sub alpha',
        label: 'Alpha Action',
        description: 'Run alpha workflow.',
        kind: 'mode',
        flow: 'alpha_flow',
      },
      {
        id: 'sub:beta',
        slash: '/sub beta',
        label: 'Beta Action',
        description: 'Run beta workflow.',
        kind: 'mode',
        flow: 'beta_flow',
      },
    ],
  };

  const sampleCommands: ComposerCommand[] = [
    {
      id: 'flow:guided_epic',
      slash: '/guided',
      label: 'Guided Epic',
      description: 'Run a timeline-paced multi-phase DAG.',
      kind: 'mode',
      flow: 'guided_epic',
    },
    {
      id: 'role:architect',
      slash: '/architect',
      aliases: ['/plan'],
      label: 'Architect',
      description: 'Route directly to the Lead Architect.',
      kind: 'mode',
      role: 'manager',
      requireArg: true,
    },
    nestedGroup,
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
      imports: [SlashCommandDrawerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(SlashCommandDrawerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('commands', sampleCommands);
    componentRef.setInput('isOpen', true);
    fixture.detectChanges();
  });

  it('shows top-level pills on bare "/", narrows by query, and drills into parentCommand subcommands', () => {
    componentRef.setInput('slashActive', true);
    componentRef.setInput('filterQuery', '');
    fixture.detectChanges();

    expect(component.modeCommands()).toHaveLength(3);
    expect(component.templateCommands()).toHaveLength(1);

    componentRef.setInput('filterQuery', 'plan');
    fixture.detectChanges();
    expect(component.filteredCommands().map((c) => c.slash)).toEqual(['/architect']);

    // Drill into parentCommand subcommands
    componentRef.setInput('parentCommand', nestedGroup);
    componentRef.setInput('filterQuery', '');
    fixture.detectChanges();

    expect(component.filteredCommands().map((c) => c.slash)).toEqual([
      '/sub alpha',
      '/sub beta',
    ]);

    componentRef.setInput('filterQuery', 'be');
    fixture.detectChanges();
    expect(component.filteredCommands().map((c) => c.slash)).toEqual(['/sub beta']);

    const backSpy = vi.spyOn(component.backToRootRequested, 'emit');
    const backBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Back to all slash commands"]'
    ) as HTMLButtonElement;
    expect(backBtn).toBeTruthy();
    backBtn.click();
    expect(backSpy).toHaveBeenCalledTimes(1);
  });

  it('reveals rollover explanation on hover and emits commandSelected when a pill is clicked', () => {
    const selectSpy = vi.spyOn(component.commandSelected, 'emit');

    const aboutBtn = fixture.nativeElement.querySelector(
      'button[aria-label="What are slash commands?"]'
    ) as HTMLButtonElement;
    expect(aboutBtn).toBeTruthy();

    aboutBtn.dispatchEvent(new Event('mouseenter'));
    fixture.detectChanges();
    expect(component.isHelpVisible()).toBe(true);
    expect(fixture.nativeElement.textContent).toContain('Modes & Workflows');
    expect(fixture.nativeElement.textContent).toContain('Task Templates');

    const options = Array.from(
      fixture.nativeElement.querySelectorAll('button[role="option"]')
    ) as HTMLButtonElement[];
    const guidedOption = options.find((el) => el.textContent?.includes('/guided'));
    expect(guidedOption).toBeTruthy();
    if (guidedOption)
        guidedOption.click();

    expect(selectSpy).toHaveBeenCalledWith(sampleCommands[0]);
  });
});