import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { of } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import { WikipediaClientService } from '@org/core-wiki-client';
import {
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
  const retryTurnSpy = vi.fn();
  const pausePhaseGateSpy = vi.fn();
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
    unansweredTailSig.set(null);

    await TestBed.configureTestingModule({
      imports: [ChatComposerComponent],
      providers: [
        {
          provide: ChatConnectionService,
          useValue: {
            submitPrompt: submitPromptSpy,
            retryTurn: retryTurnSpy,
            pausePhaseGateOnActivity: pausePhaseGateSpy,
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

  it('queries WikipediaClientService on !w input, populates bangSuggestions, and forwards contextSources on submit', () => {
    vi.useFakeTimers();

    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;
    const textarea = inputDebug.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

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