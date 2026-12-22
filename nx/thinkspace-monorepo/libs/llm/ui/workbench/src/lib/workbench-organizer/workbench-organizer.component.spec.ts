import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { WorkbenchOrganizerComponent } from './workbench-organizer.component';

describe('WorkbenchOrganizerComponent', () => {
  let component: WorkbenchOrganizerComponent;
  let fixture: ComponentFixture<WorkbenchOrganizerComponent>;
  let componentRef: ComponentRef<WorkbenchOrganizerComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WorkbenchOrganizerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkbenchOrganizerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('spaceName', 'polyglot');
    componentRef.setInput('roots', [
      { id: 'main', name: 'Go Backend', runtime: 'local', thinkStates: ['golang'] },
    ]);
    componentRef.setInput('availableThinkStates', ['concept', 'golang', 'typescript']);
    fixture.detectChanges();
  });

  it('creates a slugified SourceRoot, updates root runtime/ThinkStates, and saves ThinkState YAML + LocalVerify policy', () => {
    const createSpy = vi.spyOn(component.createRootRequested, 'emit');
    const updateSpy = vi.spyOn(component.updateRootRequested, 'emit');
    const saveTsSpy = vi.spyOn(component.saveThinkStateRequested, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    // 1. Open "+ Add Source Root" and create "Angular Frontend" -> slug "angular-frontend"
    const addBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('+ Add Source Root')
    ) as HTMLButtonElement;
    addBtn.click();
    fixture.detectChanges();

    const nameInput = host.querySelector(
      'input[aria-label="New source root name"]'
    ) as HTMLInputElement;
    nameInput.value = 'Angular Frontend';
    nameInput.dispatchEvent(new Event('input'));
    component.toggleDraftThinkState('typescript');
    fixture.detectChanges();

    const submitBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Create Empty Root')
    ) as HTMLButtonElement;
    submitBtn.click();

    expect(createSpy).toHaveBeenCalledWith({
      id: 'angular-frontend',
      name: 'Angular Frontend',
      runtime: 'local',
      defaultBranch: 'main',
      thinkStates: ['typescript'],
    });

    // 2. Switch runtime on 'main' root to container
    const runtimeSelect = host.querySelector(
      'select[aria-label="Runtime for main"]'
    ) as HTMLSelectElement;
    runtimeSelect.value = 'container';
    runtimeSelect.dispatchEvent(new Event('change'));
    expect(updateSpy).toHaveBeenCalledWith({
      rootId: 'main',
      patch: { runtime: 'container' },
    });

    // 3. Edit and save ThinkState YAML + LocalVerify
    componentRef.setInput('scaffoldSpec', {
      spaceId: 'polyglot',
      sourceRoot: 'angular-frontend',
      thinkState: 'typescript',
      hasToolchain: true,
      recommendedRuntime: 'container',
      currentRootRuntime: 'local',
      recommendedLocalVerify: 'safe',
      currentLocalVerify: 'safe',
      scaffoldDirectories: ['src'],
      configTargetPath: '/polyglot/chats/configs/typescript.yaml',
      configExistsOnDisk: true,
      configYaml: 'typescript:\n  version: 3\n',
      defaultConfigYaml: 'typescript:\n  version: 3\n',
      container: {
        supported: true,
        state: 'needs_provision',
        ready: true,
        image: 'thinkspace/typescript-plugin:latest',
        supportsChallenge: true,
        requirements: [],
        activeCommands: ['npx tsc --noEmit', 'npx vitest run'],
      },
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
          requirements: [],
          activeCommands: ['npx tsc --noEmit'],
          skippedCommands: ['npx vitest run'],
        },
      ],
    });
    fixture.detectChanges();

    const verifySelect = host.querySelector(
      'select[aria-label="ThinkState Local Verification Level"]'
    ) as HTMLSelectElement;
    expect(verifySelect.value).toBe('safe');
    verifySelect.value = 'none';
    verifySelect.dispatchEvent(new Event('change'));

    const yamlArea = host.querySelector(
      'textarea[aria-label="ThinkState YAML editor"]'
    ) as HTMLTextAreaElement;
    yamlArea.value = 'typescript:\n  version: 3\n  system_prompt: "Custom"\n';
    yamlArea.dispatchEvent(new Event('input'));

    const saveBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Save ThinkState Config')
    ) as HTMLButtonElement;
    saveBtn.click();

    expect(saveTsSpy).toHaveBeenCalledWith({
      thinkState: 'typescript',
      request: {
        sourceRoot: 'angular-frontend',
        configYaml: 'typescript:\n  version: 3\n  system_prompt: "Custom"\n',
        localVerify: 'none',
      },
    });
  });
});