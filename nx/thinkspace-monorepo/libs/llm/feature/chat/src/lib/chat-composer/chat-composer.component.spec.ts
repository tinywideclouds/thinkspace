import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { of, throwError } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import { FileIndexClientService } from '@org/core-file-client';
import { WikipediaClientService } from '@org/core-wiki-client';
import { AvailableModel } from '@org/llm-domain-thinkspace';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  AsideStore,
  ChatConnectionService,
  CognitiveStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import { ChatInputComponent } from '@org/llm-ui-chat-input';
import { ChatComposerComponent } from './chat-composer.component';

describe('ChatComposerComponent', () => {
  let component: ChatComposerComponent;
  let fixture: ComponentFixture<ChatComposerComponent>;

  const submitPromptSpy = vi.fn();
  const submitAsidePromptSpy = vi.fn();
  const parkAsideSpy = vi.fn();
  const retryTurnSpy = vi.fn();
  const pausePhaseGateSpy = vi.fn();
  const closeDrawerSpy = vi.fn();
  const activeSpaceIdSig = signal<string | null>('epic-nodes');
  const availableModelsSig = signal<AvailableModel[]>([
    { id: 'chat', family: 'gemini', name: 'gemini-4-neon', description: 'Balanced chat' },
    { id: 'deep', family: 'gemini', name: 'gemini-4-carbon', description: 'Deep architect' },
    { id: 'fast', family: 'gemini', name: 'gemini-4-helium', description: 'Fast worker' },
  ]);
  const sessionPhaseSig = signal<
    'connecting' | 'resolving_chat' | 'hydrating' | 'no_chat' | 'ready'
  >('ready');
  const isSessionReadySig = signal<boolean>(true);
  const isTurnRunningSig = signal<boolean>(false);
  const isDeepTurnEscalatedSig = signal<boolean>(false);
  const isAsideDrawerOpenSig = signal<boolean>(false);
  const unansweredTailSig = signal<string | null>(null);

  const searchTitlesSpy = vi.fn(() =>
    of([
      {
        pageId: 101,
        title: 'Epic of Gilgamesh',
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        retrievalUrl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        description: 'Epic poem from ancient Mesopotamia',
      },
    ])
  );

  const searchFilesSpy = vi.fn(() =>
    of([
      {
        id: 'epic-nodes:main/sumerian/ur-3/death-of-ur-nammu.md',
        scope: 'epic-nodes',
        path: 'main/sumerian/ur-3/death-of-ur-nammu.md',
        uri: 'fs://main/sumerian/ur-3/death-of-ur-nammu.md',
        title: 'The Death of Ur-Nammu',
        description: 'main/sumerian/ur-3/death-of-ur-nammu.md — Royal elegy',
        score: 3.1,
      },
    ])
  );

  beforeEach(async () => {
    vi.clearAllMocks();
    activeSpaceIdSig.set('epic-nodes');
    sessionPhaseSig.set('ready');
    isSessionReadySig.set(true);
    isTurnRunningSig.set(false);
    isDeepTurnEscalatedSig.set(false);
    isAsideDrawerOpenSig.set(false);
    unansweredTailSig.set(null);

    await TestBed.configureTestingModule({
      imports: [ChatComposerComponent],
      providers: [
        {
          provide: ChatConnectionService,
          useValue: {
            sessionPhase: sessionPhaseSig,
            isSessionReady: isSessionReadySig,
            isTurnRunning: isTurnRunningSig,
            isDeepTurnEscalated: isDeepTurnEscalatedSig,
            submitPrompt: submitPromptSpy,
            submitAsidePrompt: submitAsidePromptSpy,
            parkAside: parkAsideSpy,
            retryTurn: retryTurnSpy,
            pausePhaseGateOnActivity: pausePhaseGateSpy,
          },
        },
        {
          provide: AsideStore,
          useValue: {
            isDrawerOpen: isAsideDrawerOpenSig,
            closeDrawer: closeDrawerSpy,
          },
        },
        {
          provide: CognitiveStore,
          useValue: {
            pendingPhaseGate: signal(null),
          },
        },
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: activeSpaceIdSig,
            availableModels: availableModelsSig,
            commands: signal([
              {
                id: 'flow:guided_epic',
                slash: '/guided',
                label: 'Guided Epic',
                description: 'Timeline-paced DAG',
                kind: 'mode',
                flow: 'guided_epic',
              },
            ]),
            shortcuts: signal([]),
            modePresets: signal([]),
            selectedModePresetId: signal('auto'),
            selectedContextStrategy: signal('auto'),
            setModePreset: vi.fn(),
            setContextStrategy: vi.fn(),
            hasChatRole: signal(true),
          },
        },
        {
          provide: TimelineFacade,
          useValue: {
            unansweredTailPromptId: unansweredTailSig,
          },
        },
        {
          provide: WikipediaClientService,
          useValue: {
            searchTitles: searchTitlesSpy,
          },
        },
        {
          provide: FileIndexClientService,
          useValue: {
            searchFiles: searchFilesSpy,
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatComposerComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('binds workspaceState.availableModels into ChatInputComponent and forwards selected engine tier override on submit', () => {
    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;
    const host = inputDebug.nativeElement as HTMLElement;

    expect(chatInput.availableModels().map((m) => m.id)).toEqual(['chat', 'deep', 'fast']);

    const optionsToggle = host.querySelector(
      'button[aria-label="Toggle send and context options"]'
    ) as HTMLButtonElement;
    optionsToggle.click();
    fixture.detectChanges();

    const fastBtn = host.querySelector(
      'button[aria-label="Select model fast"]'
    ) as HTMLButtonElement;
    expect(fastBtn).toBeTruthy();
    fastBtn.click();
    fixture.detectChanges();

    const textarea = host.querySelector('textarea') as HTMLTextAreaElement;
    textarea.value = 'Quick syntax check';
    chatInput.submitAndReset(textarea);
    fixture.detectChanges();

    expect(submitPromptSpy).toHaveBeenCalledWith({
      text: 'Quick syntax check',
      roleOverride: undefined,
      modelOverride: 'fast',
    });
  });

  it('queries FileIndexClientService scoped to activeSpaceId on !f / !file input and forwards fs:// contextSources on submit', () => {
    vi.useFakeTimers();

    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;
    const textarea = inputDebug.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    textarea.value = '!f the death of unama';
    chatInput.onAdditionalInput(textarea);
    fixture.detectChanges();

    vi.advanceTimersByTime(200);
    fixture.detectChanges();

    expect(searchFilesSpy).toHaveBeenCalledWith('the death of unama', {
      scope: 'epic-nodes',
      limit: 8,
      allowEmptyQuery: true,
    });
    expect(component.bangSuggestions()).toHaveLength(1);
    expect(component.bangSuggestions()[0].title).toBe('The Death of Ur-Nammu');

    chatInput.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    textarea.value = 'Check the Susa recension details';
    chatInput.submitAndReset(textarea);
    fixture.detectChanges();

    expect(submitPromptSpy).toHaveBeenCalledWith({
      text: 'Check the Susa recension details',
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
  });

  it('queries WikipediaClientService on !w input, survives transient API errors without killing the stream, and forwards contextSources on submit', () => {
    vi.useFakeTimers();

    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;
    const textarea = inputDebug.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    searchTitlesSpy.mockReturnValueOnce(throwError(() => new Error('Network offline')));
    textarea.value = '!w fail query';
    chatInput.onAdditionalInput(textarea);
    vi.advanceTimersByTime(200);
    fixture.detectChanges();

    expect(component.bangSuggestions()).toEqual([]);
    expect(component.isBangLoading()).toBe(false);

    textarea.value = '!w the epic of';
    chatInput.onAdditionalInput(textarea);
    fixture.detectChanges();

    vi.advanceTimersByTime(200);
    fixture.detectChanges();

    expect(searchTitlesSpy).toHaveBeenCalledWith('the epic of', { limit: 8 });
    expect(component.bangSuggestions()).toHaveLength(1);
    expect(component.bangSuggestions()[0].title).toBe('Epic of Gilgamesh');

    chatInput.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    textarea.value = 'Summarize Tablet XI';
    chatInput.submitAndReset(textarea);
    fixture.detectChanges();

    expect(submitPromptSpy).toHaveBeenCalledWith({
      text: 'Summarize Tablet XI',
      roleOverride: undefined,
      contextSources: [
        {
          kind: 'wikipedia',
          title: 'Epic of Gilgamesh',
          url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          retrievalUrl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          description: 'Epic poem from ancient Mesopotamia',
        },
      ],
    });
  });

  it('keeps composer un-hijacked on normal chat turns, shows subtle Ask /aside hint only on deep turn escalation, and parks aside on exit', () => {
    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;
    const textarea = inputDebug.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    isTurnRunningSig.set(true);
    isDeepTurnEscalatedSig.set(false);
    fixture.detectChanges();

    expect(chatInput.activeCommand()).toBeNull();
    expect(chatInput.showAsideHint()).toBe(false);
    expect(fixture.nativeElement.querySelector('llm-staged-command-card')).toBeNull();

    isDeepTurnEscalatedSig.set(true);
    fixture.detectChanges();

    expect(chatInput.activeCommand()).toBeNull();
    expect(chatInput.showAsideHint()).toBe(true);
    expect(fixture.nativeElement.querySelector('llm-staged-command-card')).toBeNull();

    const hintBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b) => (b as HTMLButtonElement).textContent?.includes('Ask /aside')) as HTMLButtonElement;
    expect(hintBtn).toBeTruthy();

    hintBtn.click();
    fixture.detectChanges();

    expect(chatInput.activeCommand()?.slash).toBe('/aside');
    expect(fixture.nativeElement.querySelector('llm-staged-command-card')).toBeTruthy();

    textarea.value = 'modern name for Nimrud';
    chatInput.submitAndReset(textarea);
    fixture.detectChanges();

    expect(submitAsidePromptSpy).toHaveBeenCalledWith({
      text: 'modern name for Nimrud',
      additionalContext: undefined,
      contextSources: undefined,
    });
    expect(chatInput.activeCommand()?.slash).toBe('/aside');

    chatInput.onKeydown(
      new KeyboardEvent('keydown', { key: 'Backspace', cancelable: true }),
      textarea
    );
    fixture.detectChanges();
    expect(chatInput.activeCommand()).toBeNull();
    expect(parkAsideSpy).toHaveBeenCalled();
  });

  it('pauses active phase gate on user activity and retries unanswered tail prompts', () => {
    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;

    chatInput.userActivity.emit();
    expect(pausePhaseGateSpy).toHaveBeenCalled();

    unansweredTailSig.set('prompt-tail-99');
    fixture.detectChanges();

    chatInput.retryLastPrompt.emit();
    expect(retryTurnSpy).toHaveBeenCalledWith('prompt-tail-99');
  });

  it('gates ChatInputComponent submission with truthful phase labels until sessionPhase reaches ready', () => {
    sessionPhaseSig.set('hydrating');
    isSessionReadySig.set(false);
    fixture.detectChanges();

    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;

    expect(chatInput.canSubmit()).toBe(false);
    expect(chatInput.submitBlockedLabel()).toBe('Syncing…');

    sessionPhaseSig.set('connecting');
    fixture.detectChanges();
    expect(chatInput.submitBlockedLabel()).toBe('Connecting…');

    sessionPhaseSig.set('ready');
    isSessionReadySig.set(true);
    fixture.detectChanges();
    expect(chatInput.canSubmit()).toBe(true);
  });
});