import {
  Component,
  DestroyRef,
  computed,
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
  AsideStore,
  ChatConnectionService,
  CognitiveStore,
  ThinkspaceStateService,
} from '@org/llm-state-chat';
import {
  ChatInputComponent,
  ChatInputSubmission,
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
      [enableAsideCommand]="true"
      [asideModeActive]="isAsideComposerActive()"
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

  /**
   * Auto-signals Aside composer mode whenever an Aside track is open OR a primary main turn is actively thinking
   * (excluding active Guided Epic phase gates where typing steers the next phase).
   */
  public isAsideComposerActive = computed<boolean>(() => {
    if (this.cognitive.pendingPhaseGate() !== null) {
      return false;
    }
    if (this.asideStore?.isDrawerOpen?.()) {
      return true;
    }
    return Boolean(this.connection.isTurnRunning?.());
  });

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

  public onAsideModeExited(): void {
    this.asideStore?.closeDrawer();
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

    // Submitting a normal main prompt automatically folds any open Aside into its closed (ignored) state
    this.asideStore?.closeDrawer();
    this.connection.submitPrompt(payload);
  }
}