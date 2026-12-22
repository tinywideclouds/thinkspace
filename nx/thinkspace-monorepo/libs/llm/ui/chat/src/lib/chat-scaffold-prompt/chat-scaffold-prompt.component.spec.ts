import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { PendingScaffoldRequest } from '@org/llm-domain-chat';
import { ChatScaffoldPromptComponent } from './chat-scaffold-prompt.component';

function makeRequest(overrides?: Partial<PendingScaffoldRequest['spec']>): PendingScaffoldRequest {
  return {
    reasoning: 'Initialize Go module and test runner',
    spec: {
      spaceId: 'golang-space',
      sourceRoot: 'main',
      thinkState: 'golang',
      hasToolchain: true,
      recommendedRuntime: 'container',
      recommendedLocalVerify: 'safe',
      scaffoldDirectories: ['src', 'docs'],
      configTargetPath: '/space/chats/configs/golang.yaml',
      configExistsOnDisk: false,
      configYaml: '',
      defaultConfigYaml: '',
      container: {
        supported: true,
        state: 'needs_provision',
        ready: true,
        image: 'thinkspace/golang-plugin:latest',
        supportsChallenge: true,
        requirements: [
          { id: 'docker', name: 'Docker Engine', satisfied: true, detail: 'Docker 27.4.0' },
        ],
        activeCommands: ['go build ./...', 'go test ./...'],
      },
      localProfiles: [
        {
          level: 'none',
          ready: true,
          supportsChallenge: false,
          requirements: [],
          activeCommands: [],
          skippedCommands: ['go build ./...', 'go test ./...'],
        },
        {
          level: 'safe',
          ready: true,
          supportsChallenge: false,
          requirements: [{ id: 'go', name: 'Go Toolchain', satisfied: true, detail: 'go1.24' }],
          activeCommands: ['go build ./...'],
          skippedCommands: ['go test ./...'],
        },
        {
          level: 'full',
          ready: true,
          supportsChallenge: true,
          requirements: [{ id: 'go', name: 'Go Toolchain', satisfied: true, detail: 'go1.24' }],
          activeCommands: ['go build ./...', 'go test ./...'],
          skippedCommands: [],
        },
      ],
      ...overrides,
    },
  };
}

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

    componentRef.setInput('request', makeRequest());
    fixture.detectChanges();
  });

  it('renders container runtime, Docker image, and scaffold directories and emits container approval or denial', () => {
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
    });

    buttons.find((b) => b.textContent?.includes('Deny'))?.click();
    expect(emitSpy).toHaveBeenCalledWith({ approved: false });
  });

  it('supports switching to Local Host with 3-tier verification, warns before selecting Full Local, and supports background container prep', () => {
    componentRef.setInput(
      'request',
      makeRequest({
        thinkState: 'typescript',
        recommendedRuntime: 'local',
        recommendedLocalVerify: 'safe',
        localProfiles: [
          {
            level: 'none',
            ready: true,
            supportsChallenge: false,
            requirements: [],
            activeCommands: [],
            skippedCommands: ['npx tsc --noEmit', 'npx vitest run'],
          },
          {
            level: 'safe',
            ready: true,
            supportsChallenge: false,
            requirements: [
              { id: 'tsc', name: 'TypeScript', satisfied: true, detail: 'v5.8.2' },
            ],
            activeCommands: ['npx tsc --noEmit'],
            skippedCommands: ['npx vitest run'],
          },
          {
            level: 'full',
            ready: true,
            supportsChallenge: true,
            requirements: [],
            activeCommands: ['npx tsc --noEmit', 'npx vitest run'],
            skippedCommands: [],
          },
        ],
      })
    );
    fixture.detectChanges();

    expect(component.selectedRuntime()).toBe('local');
    expect(component.selectedLocalVerify()).toBe('safe');

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('npx vitest run');

    const emitSpy = vi.spyOn(component.scaffoldDecided, 'emit');
    const configSpy = vi.spyOn(component.configureRequested, 'emit');

    // 1. Background container handoff button emits prepareContainerInBackground
    const prepBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Run Local & Prepare Container')
    ) as HTMLButtonElement;
    expect(prepBtn).toBeTruthy();
    prepBtn.click();
    expect(emitSpy).toHaveBeenCalledWith({
      approved: true,
      selectedRuntime: 'local',
      localVerify: 'safe',
      prepareContainerInBackground: true,
    });

    // 2. Selecting Full Local pops warning dialog before mutating selectedLocalVerify
    const fullRadio = Array.from(host.querySelectorAll('[role="radio"]')).find((b) =>
      b.textContent?.includes('Full Local')
    ) as HTMLButtonElement;
    fullRadio.click();
    fixture.detectChanges();

    expect(component.selectedLocalVerify()).toBe('safe');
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

    // Re-trigger warning and explicitly confirm full host execution
    fullRadio.click();
    fixture.detectChanges();

    const confirmUnsafeBtn = Array.from(
      host.querySelectorAll('[role="dialog"] button')
    ).find((b) => b.textContent?.includes('Allow Full Host Execution')) as HTMLButtonElement;
    confirmUnsafeBtn.click();
    fixture.detectChanges();

    expect(component.selectedLocalVerify()).toBe('full');
    const approveFullBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Approve (Full Local)')
    ) as HTMLButtonElement;
    approveFullBtn.click();
    expect(emitSpy).toHaveBeenLastCalledWith({
      approved: true,
      selectedRuntime: 'local',
      localVerify: 'full',
    });
  });
});