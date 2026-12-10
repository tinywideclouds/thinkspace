import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { of, throwError } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import { WikipediaClientService } from '@org/core-wiki-client';
import {
  AsideStore,
  ChatConnectionService,
  CognitiveStore,
  ThinkspaceStateService,
} from '@org/llm-state-chat';
import { ChatInputComponent } from '@org/llm-ui-chat-input';
import { TimelineFacade } from '@org/llm-ui-timeline';
import { ChatComposerComponent } from './chat-composer.component';

describe('ChatComposerComponent', () => {
  let component: ChatComposerComponent;
  let fixture: ComponentFixture<ChatComposerComponent>;

  const submitPromptSpy = vi.fn();
  const submitAsidePromptSpy = vi.fn();
  const retryTurnSpy = vi.fn();
  const pausePhaseGateSpy = vi.fn();
  const closeDrawerSpy = vi.fn();
  const isTurnRunningSig = signal<boolean>(false);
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

  beforeEach(async () => {
    vi.clearAllMocks();
    isTurnRunningSig.set(false);
    isAsideDrawerOpenSig.set(false);
    unansweredTailSig.set(null);

    await TestBed.configureTestingModule({
      imports: [ChatComposerComponent],
      providers: [
        {
          provide: ChatConnectionService,
          useValue: {
            isTurnRunning: isTurnRunningSig,
            submitPrompt: submitPromptSpy,
            submitAsidePrompt: submitAsidePromptSpy,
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
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatComposerComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('queries WikipediaClientService on !w input, survives transient API errors without killing the stream, and forwards contextSources on submit', () => {
    vi.useFakeTimers();

    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;
    const textarea = inputDebug.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    // 1. First query fails -> stream recovers cleanly with []
    searchTitlesSpy.mockReturnValueOnce(throwError(() => new Error('Network offline')));
    textarea.value = '!w fail query';
    chatInput.onAdditionalInput(textarea);
    vi.advanceTimersByTime(200);
    fixture.detectChanges();

    expect(component.bangSuggestions()).toEqual([]);
    expect(component.isBangLoading()).toBe(false);

    // 2. Subsequent query succeeds because catchError preserved the outer stream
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

  it('routes /aside and auto-signaled thinking turns to submitAsidePrompt, keeps /aside sticky on follow-ups, and folds back to main on Backspace', () => {
    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;
    const textarea = inputDebug.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    textarea.value = '/aside modern name for Nimrud';
    chatInput.onAdditionalInput(textarea);
    fixture.detectChanges();

    expect(chatInput.activeCommand()?.slash).toBe('/aside');
    expect(textarea.value).toBe('modern name for Nimrud');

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
    expect(closeDrawerSpy).toHaveBeenCalled();

    submitAsidePromptSpy.mockClear();
    isTurnRunningSig.set(true);
    fixture.detectChanges();

    expect(chatInput.activeCommand()?.slash).toBe('/aside');
    textarea.value = 'Side question while thinking';
    chatInput.submitAndReset(textarea);
    fixture.detectChanges();

    expect(submitAsidePromptSpy).toHaveBeenCalledWith({
      text: 'Side question while thinking',
      additionalContext: undefined,
      contextSources: undefined,
    });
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
});