import {
  Component,
  DestroyRef,
  inject,
  signal,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { Subject, of } from 'rxjs';
import {
  debounceTime,
  distinctUntilChanged,
  finalize,
  map,
  switchMap,
} from 'rxjs/operators';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { WikipediaClientService, WikiSuggestion } from '@org/core-wiki-client';
import {
  ChatConnectionService,
  CognitiveStore,
  ThinkspaceStateService,
  SubmitPromptInput,
} from '@org/llm-state-chat';
import {
  ChatInputComponent,
  BangAutocompleteItem,
  BangQueryEvent,
} from '@org/llm-ui-chat-input';
import { TimelineFacade } from '@org/llm-ui-timeline';

function mapWikiSuggestionToAutocompleteItem(item: WikiSuggestion): BangAutocompleteItem {
  return {
    id: `wiki-${item.pageId}`,
    kind: 'wikipedia',
    title: item.title,
    url: item.url,
    ...(item.retrievalUrl ? { retrievalUrl: item.retrievalUrl } : {}),
    ...(item.description ? { description: item.description } : {}),
    ...(item.thumbnailUrl ? { thumbnailUrl: item.thumbnailUrl } : {}),
  };
}

@Component({
  selector: 'feature-chat-composer',
  standalone: true,
  imports: [CommonModule, ChatInputComponent],
  host: { class: 'block w-full' },
  template: `
    <llm-chat-input
      [commands]="workspaceState.commands()"
      [shortcuts]="workspaceState.shortcuts()"
      [hasChatRole]="workspaceState.hasChatRole()"
      [phaseGateActive]="cognitive.pendingPhaseGate() !== null"
      [unansweredPromptActive]="hasUnansweredTailPrompt()"
      [bangSuggestions]="bangSuggestions()"
      [isBangLoading]="isBangLoading()"
      (bangQueryChanged)="onBangQueryChanged($event)"
      (retryLastPrompt)="onRetryUnansweredTail()"
      (userActivity)="connection.pausePhaseGateOnActivity()"
      (sendPrompt)="onSendPrompt($event)">
    </llm-chat-input>
  `,
})
export class ChatComposerComponent {
  private destroyRef = inject(DestroyRef);
  private wikiClient = inject(WikipediaClientService, { optional: true });

  public connection = inject(ChatConnectionService);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  public bangSuggestions = signal<BangAutocompleteItem[]>([]);
  public isBangLoading = signal<boolean>(false);
  private bangQuery$ = new Subject<BangQueryEvent | null>();

  constructor() {
    this.bangQuery$
      .pipe(
        map((ev) => {
          if (!ev || ev.providerId !== 'wikipedia') {
            return '';
          }
          return ev.query.trim();
        }),
        distinctUntilChanged(),
        debounceTime(180),
        switchMap((query) => {
          if (!query || !this.wikiClient) {
            this.isBangLoading.set(false);
            return of<BangAutocompleteItem[]>([]);
          }
          this.isBangLoading.set(true);
          return this.wikiClient.searchTitles(query, { limit: 8 }).pipe(
            map((items) => items.map(mapWikiSuggestionToAutocompleteItem)),
            finalize(() => this.isBangLoading.set(false))
          );
        }),
        takeUntilDestroyed(this.destroyRef)
      )
      .subscribe((results) => {
        this.bangSuggestions.set(results);
      });
  }

  public onBangQueryChanged(event: BangQueryEvent | null): void {
    if (!event || !event.query.trim()) {
      this.bangSuggestions.set([]);
      this.isBangLoading.set(false);
    }
    this.bangQuery$.next(event);
  }

  public hasUnansweredTailPrompt(): boolean {
    return (this.timelineFacade.unansweredTailPromptId?.() ?? null) !== null;
  }

  public onRetryUnansweredTail(): void {
    const promptId = this.timelineFacade.unansweredTailPromptId?.();
    if (promptId) {
      this.connection.retryTurn?.(promptId);
    }
  }

  public onSendPrompt(payload: string | SubmitPromptInput): void {
    this.connection.submitPrompt(payload);
  }
}