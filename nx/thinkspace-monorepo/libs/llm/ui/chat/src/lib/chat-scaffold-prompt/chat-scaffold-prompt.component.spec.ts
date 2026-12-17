import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatScaffoldPromptComponent } from './chat-scaffold-prompt.component';

describe('ChatScaffoldPromptComponent', () => {
  let component: ChatScaffoldPromptComponent;
  let fixture: ComponentFixture<ChatScaffoldPromptComponent>;
  let componentRef: ComponentRef<ChatScaffoldPromptComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatScaffoldPromptComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatScaffoldPromptComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('request', {
      targetThinkState: 'golang',
      reasoning: 'Initialize Go module and test runner',
      runtime: 'container',
      image: 'thinkspace/golang-plugin:latest',
      scaffoldDirectories: ['src', 'docs'],
    });
    fixture.detectChanges();
  });

  it('renders container runtime, Docker image, and scaffold directories when no safe-local overrides apply', () => {
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('golang');
    expect(text).toContain('Container Runtime');
    expect(text).toContain('thinkspace/golang-plugin:latest');
    expect(text).toContain('src/');
    expect(text).toContain('docs/');

    const emitSpy = vi.spyOn(component.scaffoldDecided, 'emit');
    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Approve'))?.click();
    expect(emitSpy).toHaveBeenCalledWith({
      approved: true,
      selectedRuntime: 'container',
      localSafeMode: false,
    });

    buttons.find((b) => b.textContent?.includes('Deny'))?.click();
    expect(emitSpy).toHaveBeenCalledWith({ approved: false });
  });

  it('defaults Safe Local Mode ON when uncontainerized, warns in a dialog before disabling Safe Local, and supports Run Safe & Prepare Container', () => {
    componentRef.setInput('request', {
      targetThinkState: 'typescript',
      reasoning: 'Typecheck and edit TS AST',
      runtime: 'container',
      scaffoldDirectories: ['src'],
      configTargetPath: '/space/chats/configs/typescript.yaml',
      supportsLocalSafeMode: true,
      defaultLocalSafeMode: true,
      skippedInLocalSafeCommands: ['npx vitest run'],
    });
    fixture.detectChanges();

    expect(component.safeLocalEnabled()).toBe(true);
    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Run in Safe Local Mode');
    expect(host.textContent).toContain('npx vitest run');

    const emitSpy = vi.spyOn(component.scaffoldDecided, 'emit');
    const configSpy = vi.spyOn(component.configureRequested, 'emit');

    // 1. Background container handoff button emits prepareContainerInBackground
    const prepBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Run Safe & Prepare Container')
    ) as HTMLButtonElement;
    expect(prepBtn).toBeTruthy();
    prepBtn.click();
    expect(emitSpy).toHaveBeenCalledWith({
      approved: true,
      selectedRuntime: 'local',
      localSafeMode: true,
      prepareContainerInBackground: true,
    });

    // 2. Unchecking Safe Local pops warning dialog without flipping safeLocalEnabled until confirmed
    const checkbox = host.querySelector(
      'input[aria-label="Run in Safe Local Mode"]'
    ) as HTMLInputElement;
    checkbox.checked = false;
    checkbox.dispatchEvent(new Event('change'));
    fixture.detectChanges();

    expect(component.safeLocalEnabled()).toBe(true);
    const dialog = host.querySelector('[role="dialog"][aria-label="Unsafe Local Execution Warning"]');
    expect(dialog).toBeTruthy();

    // Clicking "Configure Container / YAML…" closes warning and emits configureRequested
    const dialogConfigBtn = Array.from(dialog!.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Configure Container / YAML')
    ) as HTMLButtonElement;
    dialogConfigBtn.click();
    fixture.detectChanges();
    expect(configSpy).toHaveBeenCalledTimes(1);
    expect(component.showUnsafeWarningDialog()).toBe(false);

    // Re-trigger warning and explicitly confirm unsafe host execution
    checkbox.checked = false;
    checkbox.dispatchEvent(new Event('change'));
    fixture.detectChanges();

    const confirmUnsafeBtn = Array.from(
      host.querySelectorAll('[role="dialog"] button')
    ).find((b) => b.textContent?.includes('Allow Unsafe Host Execution')) as HTMLButtonElement;
    confirmUnsafeBtn.click();
    fixture.detectChanges();

    expect(component.safeLocalEnabled()).toBe(false);
    const approveUnsafeBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Approve (Unsafe Local)')
    ) as HTMLButtonElement;
    approveUnsafeBtn.click();
    expect(emitSpy).toHaveBeenLastCalledWith({
      approved: true,
      selectedRuntime: 'local',
      localSafeMode: false,
    });
  });
});