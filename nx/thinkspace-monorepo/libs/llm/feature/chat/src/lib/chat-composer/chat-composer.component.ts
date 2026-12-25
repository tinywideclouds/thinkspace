import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
} from '@angular/core';
import { Observable, Subject, of, timer } from 'rxjs';
import {
  catchError,
  debounce,
  distinctUntilChanged,
  finalize,
  map,
  switchMap,
} from 'rxjs/operators';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FileIndexClientService, FileSuggestion } from '@org/core-file-client';
import { WikipediaClientService, WikiSuggestion } from '@org/core-wiki-client';
import { ContextStrategy } from '@org/llm-domain-thinkspace';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  AsideStore,
  ChatConnectionService,
  CognitiveStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import {
  BangAutocompleteItem,
  BangQueryEvent,
  ChatInputComponent,
  ChatInputSubmission,
} from '@org/llm-ui-chat-input';

interface NormalizedBangLookup {
  providerId: string;
  query: string;
  scope: string;
}

type BangSearchResolver = (lookup: NormalizedBangLookup) => Observable<BangAutocompleteItem[]>;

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

function mapFileSuggestionToAutocompleteItem(item: FileSuggestion): BangAutocompleteItem {
  return {
    id: item.id,
    kind: 'file',
    title: item.title,
    url: item.uri,
    retrievalUrl: item.uri,
    description: item.description || item.path,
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
      [modePresets]="workspaceState.modePresets()"
      [availableModels]="workspaceState.availableModels()"
      [activeModePresetId]="workspaceState.selectedModePresetId()"
      [activeContextStrategy]="workspaceState.selectedContextStrategy()"
      [hasChatRole]="workspaceState.hasChatRole()"
      [enableAsideCommand]="true"
      [canSubmit]="canSubmitPrompt()"
      [submitBlockedLabel]="submitBlockedLabel()"
      [asideModeActive]="isAsideComposerActive()"
      [asideHintActive]="isEscalatedAsideHintActive()"
      [phaseGateActive]="cognitive.pendingPhaseGate() !== null"
      [unansweredPromptActive]="hasUnansweredTailPrompt()"
      [bangSuggestions]="bangSuggestions()"
      [isBangLoading]="isBangLoading()"
      (modePresetChanged)="onModePresetChanged($event)"
      (contextStrategyChanged)="onContextStrategyChanged($event)"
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
  private fileClient = inject(FileIndexClientService, { optional: true });
  private asideStore = inject(AsideStore, { optional: true });

  public connection = inject(ChatConnectionService);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  public bangSuggestions = signal<BangAutocompleteItem[]>([]);
  public isBangLoading = signal<boolean>(false);
  private bangQuery$ = new Subject<BangQueryEvent | null>();

  private readonly bangResolvers: Readonly<Record<string, BangSearchResolver>> = {
    file: (lookup) => {
      if (!this.fileClient || !lookup.scope) {
        return of([]);
      }
      return this.fileClient
        .searchFiles(lookup.query, {
          scope: lookup.scope,
          limit: 8,
          allowEmptyQuery: true,
        })
        .pipe(map((items) => items.map(mapFileSuggestionToAutocompleteItem)));
    },
    wikipedia: (lookup) => {
      if (!this.wikiClient || !lookup.query) {
        return of([]);
      }
      return this.wikiClient
        .searchTitles(lookup.query, { limit: 8 })
        .pipe(map((items) => items.map(mapWikiSuggestionToAutocompleteItem)));
    },
  };

  public canSubmitPrompt = computed<boolean>(
    () => this.connection.isSessionReady?.() ?? true
  );

  public submitBlockedLabel = computed<string>(() => {
    const phase = this.connection.sessionPhase?.() ?? 'ready';
    switch (phase) {
      case 'connecting':
        return 'Connecting…';
      case 'resolving_chat':
        return 'Loading…';
      case 'hydrating':
        return 'Syncing…';
      case 'no_chat':
        return 'No chat';
      default:
        return 'Syncing…';
    }
  });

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
        map((ev): NormalizedBangLookup | null => {
          if (!ev) {
            return null;
          }
          const providerId = ev.providerId.trim().toLowerCase();
          if (!this.bangResolvers[providerId]) {
            return null;
          }
          return {
            providerId,
            query: ev.query.trim(),
            scope: (this.workspaceState.activeSpaceId?.() || '').trim(),
          };
        }),
        distinctUntilChanged(
          (a, b) =>
            a?.providerId === b?.providerId &&
            a?.query === b?.query &&
            a?.scope === b?.scope
        ),
        debounce((lookup) => (lookup && lookup.query ? timer(180) : of(0))),
        switchMap((lookup) => {
          if (!lookup) {
            this.isBangLoading.set(false);
            return of<BangAutocompleteItem[]>([]);
          }
          const resolver = this.bangResolvers[lookup.providerId];
          if (!resolver || (lookup.providerId === 'wikipedia' && !lookup.query)) {
            this.isBangLoading.set(false);
            return of<BangAutocompleteItem[]>([]);
          }
          this.isBangLoading.set(true);
          return resolver(lookup).pipe(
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

  public onModePresetChanged(presetId: string): void {
    this.workspaceState.setModePreset?.(presetId);
  }

  public onContextStrategyChanged(strategy: ContextStrategy): void {
    this.workspaceState.setContextStrategy?.(strategy);
  }

  public onBangQueryChanged(event: BangQueryEvent | null): void {
    if (!event) {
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
        ...(payload.contextStrategy ? { contextStrategy: payload.contextStrategy } : {}),
        ...(payload.modelOverride ? { modelOverride: payload.modelOverride } : {}),
        ...(payload.thinkingOverride ? { thinkingOverride: payload.thinkingOverride } : {}),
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