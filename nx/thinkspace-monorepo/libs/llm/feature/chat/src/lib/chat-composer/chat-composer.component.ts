import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
} from '@angular/core';
import { Subject, of } from 'rxjs';
import {
  catchError,
  debounceTime,
  distinctUntilChanged,
  finalize,
  map,
  switchMap,
} from 'rxjs/operators';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { WikipediaClientService, WikiSuggestion } from '@org/core-wiki-client';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  AsideStore,
  ChatConnectionService,
  CognitiveStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import {
  ChatInputComponent,
  ChatInputSubmission,
  BangAutocompleteItem,
  BangQueryEvent,
} from '@org/llm-ui-chat-input';

function mapWikiSuggestionToAutocompleteItem(item: WikiSuggestion): BangAutocompleteItem {
  return {
    id: `wiki-${item.pageId}`,
    kind: 'wikipedia',
    title: item.title,
    url: item.url,
    retrievalUrl: item.url,
    ...(item.description ? { description: item.description } : {}),
    ...(item.thumbnailUrl ? { thumbnailUrl: item.thumbnailUrl } : {}),
  };
}

@Component({
  selector: 'feature-chat-composer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [ChatInputComponent],
  host: { class: 'block w-full' },
  template: `
    <llm-chat-input
      [commands]="workspaceState.commands()"
      [shortcuts]="workspaceState.shortcuts()"
      [hasChatRole]="workspaceState.hasChatRole()"
      [enableAsideCommand]="true"
      [asideModeActive]="isAsideComposerActive()"
      [asideHintActive]="isEscalatedAsideHintActive()"
      [phaseGateActive]="cognitive.pendingPhaseGate() !== null"
      [unansweredPromptActive]="hasUnansweredTailPrompt()"
      [bangSuggestions]="bangSuggestions()"
      [isBangLoading]="isBangLoading()"
      (bangQueryChanged)="onBangQueryChanged($event)"
      (asideModeExited)="onAsideModeExited()"
      (retryLastPrompt)="onRetryUnansweredTail()"
      (userActivity)="connection.pausePhaseGateOnActivity()"
      (sendPrompt)="onSendPrompt($event)">
    </llm-chat-input>
  `,
})
export class ChatComposerComponent {
  private destroyRef = inject(DestroyRef);
  private wikiClient = inject(WikipediaClientService, { optional: true });
  private asideStore = inject(AsideStore, { optional: true });

  public connection = inject(ChatConnectionService);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  public bangSuggestions = signal<BangAutocompleteItem[]>([]);
  public isBangLoading = signal<boolean>(false);
  private bangQuery$ = new Subject<BangQueryEvent | null>();

  public isAsideComposerActive = computed<boolean>(() => {
    if (this.cognitive.pendingPhaseGate() !== null) {
      return false;
    }
    return Boolean(this.asideStore?.isDrawerOpen());
  });

  public isEscalatedAsideHintActive = computed<boolean>(() => {
    if (this.cognitive.pendingPhaseGate() !== null || this.asideStore?.isDrawerOpen()) {
      return false;
    }
    return Boolean(this.connection.isDeepTurnEscalated?.());
  });

  public hasUnansweredTailPrompt = computed<boolean>(
    () => (this.timelineFacade.unansweredTailPromptId?.() ?? null) !== null
  );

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
            catchError(() => of<BangAutocompleteItem[]>([])),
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

  public onRetryUnansweredTail(): void {
    const promptId = this.timelineFacade.unansweredTailPromptId?.();
    if (promptId) {
      this.connection.retryTurn(promptId);
    }
  }

  public onAsideModeExited(): void {
    if (this.connection.parkAside) {
      this.connection.parkAside();
    } else {
      this.asideStore?.closeDrawer();
    }
  }

  public onSendPrompt(payload: string | ChatInputSubmission): void {
    if (typeof payload !== 'string' && payload.isAside) {
      this.connection.submitAsidePrompt({
        text: payload.text,
        additionalContext: payload.additionalContext,
        contextSources: payload.contextSources,
      });
      return;
    }

    if (this.connection.parkAside) {
      this.connection.parkAside();
    } else {
      this.asideStore?.closeDrawer();
    }
    this.connection.submitPrompt(payload);
  }
}