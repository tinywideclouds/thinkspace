import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { Observable, Subject, firstValueFrom, of, timer } from 'rxjs';
import {
  catchError,
  debounce,
  distinctUntilChanged,
  finalize,
  map,
  switchMap,
} from 'rxjs/operators';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ContentClientService, ContentSuggestion } from '@org/core-content-client';
import { FileIndexClientService, FileSuggestion } from '@org/core-file-client';
import { WikipediaClientService, WikiSuggestion } from '@org/core-wiki-client';
import { ContextSource } from '@org/llm-domain-chat';
import { ContextStrategy } from '@org/llm-domain-thinkspace';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import {
  AsideStore,
  ChatConnectionService,
  CognitiveStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import {
  BangAutocompleteItem,
  BangPipeRequestEvent,
  BangQueryEvent,
  ChatInputComponent,
  ChatInputSubmission,
  StagedSourceInspectionView,
  suggestWorkbenchSnapshotPath,
} from '@org/llm-ui-chat-input';

interface NormalizedBangLookup {
  providerId: string;
  query: string;
  scope: string;
}

export interface PendingPipeDialogState {
  source: ContextSource;
  rawCommand?: string;
  destinationPath: string;
  replaceStagedUrl?: string;
  openInWorkbenchAfter: boolean;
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

function mapContentSuggestionToAutocompleteItem(
  item: ContentSuggestion
): BangAutocompleteItem {
  const langSuffix =
    item.languages && item.languages.length > 0 ? ` [${item.languages.join(', ')}]` : '';
  const desc = item.subtitle
    ? `${item.subtitle}${langSuffix} · #${item.id}`
    : `Project Gutenberg #${item.id}${langSuffix}`;
  return {
    id: `pg-${item.id}`,
    kind: 'gutenberg',
    title: item.title,
    url: item.uri,
    retrievalUrl: item.uri,
    description: desc,
  };
}

@Component({
  selector: 'feature-chat-composer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [ChatInputComponent],
  host: {
    class: 'block w-full',
    '(document:keydown.escape)': 'onEscapeKey($event)',
  },
  template: `
    @if (pipeBanner(); as banner) {
      <div
        role="status"
        aria-live="polite"
        [class]="banner.isError
          ? 'mb-2 mx-auto max-w-[88ch] px-3 py-1.5 rounded-lg border border-red-200 bg-red-50 text-red-900 text-xs flex items-center justify-between gap-2'
          : 'mb-2 mx-auto max-w-[88ch] px-3 py-1.5 rounded-lg border border-emerald-200 bg-emerald-50 text-emerald-950 text-xs flex items-center justify-between gap-2'">
        <span class="truncate">{{ banner.message }}</span>
        <div class="flex items-center gap-2 shrink-0">
          @if (banner.savedPath) {
            <button
              type="button"
              (click)="openPipedPathInWorkbench(banner.savedPath, banner.sourceRoot)"
              class="px-2 py-0.5 rounded bg-emerald-700 hover:bg-emerald-800 text-white text-[11px] font-bold cursor-pointer transition-colors">
              Open in Workbench
            </button>
          }
          <button
            type="button"
            (click)="pipeBanner.set(null)"
            aria-label="Dismiss workbench pipe notice"
            class="px-1.5 text-xs font-bold opacity-60 hover:opacity-100 cursor-pointer">
            ×
          </button>
        </div>
      </div>
    }

    <llm-chat-input
      #chatInput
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
      [sourceInspections]="sourceInspections()"
      [pipingSourceUrls]="pipingSourceUrls()"
      (modePresetChanged)="onModePresetChanged($event)"
      (contextStrategyChanged)="onContextStrategyChanged($event)"
      (bangQueryChanged)="onBangQueryChanged($event)"
      (sourceStaged)="onSourceStaged($event)"
      (pipeSourceRequested)="onPipeSourceRequested($event)"
      (asideModeExited)="onAsideModeExited()"
      (retryLastPrompt)="onRetryUnansweredTail()"
      (userActivity)="connection.pausePhaseGateOnActivity()"
      (sendPrompt)="onSendPrompt($event)">
    </llm-chat-input>

    <!-- Pipe Reference to Workbench Confirmation Dialog -->
    @if (pendingPipeDialog(); as dialog) {
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Pipe Reference to Workbench"
        class="fixed inset-0 z-50 flex items-center justify-center p-4">
        <button
          type="button"
          tabindex="-1"
          aria-label="Close pipe confirmation backdrop"
          (click)="cancelPipeDialog()"
          class="fixed inset-0 bg-black/45 border-0 cursor-default">
        </button>

        <div class="relative z-10 w-full max-w-lg rounded-xl bg-white border border-gray-200 shadow-2xl overflow-hidden flex flex-col">
          <div class="px-4 py-3 bg-emerald-50/90 border-b border-emerald-200 flex items-center justify-between gap-2">
            <div class="flex items-center gap-2 min-w-0">
              <span class="px-2 py-0.5 rounded bg-emerald-600 text-white font-mono text-[10px] font-bold uppercase tracking-wider shrink-0">
                ⇥ Pipe
              </span>
              <h3 class="m-0 text-sm font-bold text-emerald-950 truncate">
                Pipe to Workbench
              </h3>
            </div>
            <button
              type="button"
              [disabled]="isConfirmingPipe()"
              (click)="cancelPipeDialog()"
              aria-label="Cancel pipe to workbench"
              class="px-1.5 text-sm font-bold text-gray-400 hover:text-gray-700 cursor-pointer disabled:opacity-40">
              ×
            </button>
          </div>

          <div class="p-4 flex flex-col gap-3 text-xs">
            <div class="rounded-lg border border-gray-200 bg-gray-50/80 px-3 py-2 flex flex-col gap-0.5">
              <span class="text-[10px] font-bold uppercase tracking-wider text-gray-400">
                Source Reference
              </span>
              <span class="text-xs font-bold text-gray-900">
                {{ dialog.source.title || dialog.source.url }}
              </span>
              <code class="text-[11px] font-mono text-gray-500 break-all">
                {{ dialog.source.url }}
              </code>
            </div>

            <div class="flex flex-col gap-1">
              <label
                for="pipe-destination-path-input"
                class="text-[11px] font-bold text-gray-700 flex items-center justify-between">
                <span>Destination Path in Workbench</span>
                <span class="font-mono text-[10px] font-normal text-gray-400">
                  root: {{ workspaceState.activeChatSourceRoot() || 'main' }}
                </span>
              </label>
              <input
                id="pipe-destination-path-input"
                type="text"
                [value]="dialog.destinationPath"
                [disabled]="isConfirmingPipe()"
                (input)="onPipeDestinationInput($event)"
                (keydown.enter)="$event.preventDefault(); confirmPipeDialog()"
                placeholder="references/wiki/en/Article.md"
                class="w-full px-3 py-1.5 font-mono text-xs bg-white border border-gray-300 rounded-md focus:outline-none focus:ring-2 focus:ring-emerald-500 focus:border-transparent" />
              <span class="text-[11px] text-gray-500 leading-snug">
                Saves an audited Markdown snapshot (with revision ID, timestamp, SHA-256 &amp; Information AST links) into Git and records a deterministic turn in this chat.
              </span>
            </div>

            <label class="inline-flex items-center gap-2 cursor-pointer select-none text-xs text-gray-700">
              <input
                type="checkbox"
                [checked]="dialog.openInWorkbenchAfter"
                [disabled]="isConfirmingPipe()"
                (change)="onToggleOpenAfterPipe($event)"
                class="rounded border-gray-300 text-emerald-600 focus:ring-emerald-500" />
              <span>Open snapshot in Workbench viewer after piping</span>
            </label>
          </div>

          <div class="px-4 py-3 bg-gray-50 border-t border-gray-200 flex items-center justify-end gap-2">
            <button
              type="button"
              [disabled]="isConfirmingPipe()"
              (click)="cancelPipeDialog()"
              class="px-3 py-1.5 rounded-md border border-gray-300 bg-white hover:bg-gray-100 text-xs font-semibold text-gray-700 cursor-pointer transition-colors disabled:opacity-50">
              Cancel
            </button>
            <button
              type="button"
              [disabled]="isConfirmingPipe() || !dialog.destinationPath.trim()"
              (click)="confirmPipeDialog()"
              class="px-4 py-1.5 rounded-md bg-emerald-600 hover:bg-emerald-700 text-xs font-bold text-white shadow-2xs cursor-pointer transition-colors disabled:opacity-50">
              {{ isConfirmingPipe() ? 'Piping…' : 'Pipe to Workbench ⇥' }}
            </button>
          </div>
        </div>
      </div>
    }
  `,
})
export class ChatComposerComponent {
  private destroyRef = inject(DestroyRef);
  private wikiClient = inject(WikipediaClientService, { optional: true });
  private fileClient = inject(FileIndexClientService, { optional: true });
  private contentClient = inject(ContentClientService, { optional: true });
  private workbenchService = inject(WorkbenchService, { optional: true });
  private asideStore = inject(AsideStore, { optional: true });

  public chatInputRef = viewChild<ChatInputComponent>('chatInput');

  public connection = inject(ChatConnectionService);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  public bangSuggestions = signal<BangAutocompleteItem[]>([]);
  public isBangLoading = signal<boolean>(false);
  public sourceInspections = signal<Record<string, StagedSourceInspectionView>>({});
  public pipingSourceUrls = signal<Set<string>>(new Set());
  public pendingPipeDialog = signal<PendingPipeDialogState | null>(null);
  public isConfirmingPipe = signal<boolean>(false);
  public pipeBanner = signal<{
    message: string;
    isError: boolean;
    savedPath?: string;
    sourceRoot?: string;
  } | null>(null);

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
    gutenberg: (lookup) => {
      if (!this.contentClient || !lookup.query) {
        return of([]);
      }
      return this.contentClient
        .searchContent(lookup.query, {
          source: 'gutenberg',
          limit: 8,
        })
        .pipe(map((items) => items.map(mapContentSuggestionToAutocompleteItem)));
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
          if (
            !resolver ||
            ((lookup.providerId === 'wikipedia' || lookup.providerId === 'gutenberg') &&
              !lookup.query)
          ) {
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

  public async onSourceStaged(source: ContextSource): Promise<void> {
    if (!this.contentClient) {
      return;
    }
    const kind = (source.kind || '').trim().toLowerCase();
    const url = (source.url || '').trim();
    if (kind !== 'gutenberg' && !url.startsWith('gutenberg://')) {
      return;
    }

    const baseKey = url.split('#')[0];
    if (this.sourceInspections()[baseKey]?.status === 'ready') {
      return;
    }

    this.sourceInspections.update((cur) => ({
      ...cur,
      [baseKey]: {
        status: 'loading',
        uri: baseKey,
      },
    }));

    const insp = await firstValueFrom(this.contentClient.inspectUri(baseKey));
    if (!insp) {
      this.sourceInspections.update((cur) => ({
        ...cur,
        [baseKey]: {
          status: 'error',
          uri: baseKey,
        },
      }));
      return;
    }

    const readyView: StagedSourceInspectionView = {
      status: 'ready',
      uri: insp.uri,
      tocUri: insp.tocUri,
      fullUri: insp.fullUri,
      title: insp.title,
      estimatedTokens: insp.estimatedTokens,
      softMaxTokens: insp.softMaxTokens,
      oversized: insp.oversized,
      warning: insp.warning,
      sections: insp.sections.map((s) => ({
        id: s.id,
        heading: s.heading,
        level: s.level,
        estimatedTokens: s.estimatedTokens,
        uri: s.uri,
      })),
    };

    this.sourceInspections.update((cur) => ({
      ...cur,
      [baseKey]: readyView,
      [insp.uri]: readyView,
    }));
  }

  public onPipeSourceRequested(event: BangPipeRequestEvent): void {
    if (!this.workbenchService?.pipeReferenceToWorkbench) {
      this.pipeBanner.set({
        message: 'Workbench pipe service is unavailable.',
        isError: true,
      });
      return;
    }

    const suggestedPath = suggestWorkbenchSnapshotPath(event.source, event.path);
    this.pendingPipeDialog.set({
      source: event.source,
      rawCommand: event.rawCommand,
      destinationPath: suggestedPath,
      replaceStagedUrl: event.replaceStagedUrl,
      openInWorkbenchAfter: !event.replaceStagedUrl,
    });
  }

  public onPipeDestinationInput(event: Event): void {
    const input = event.target as HTMLInputElement | null;
    const nextPath = input?.value ?? '';
    this.pendingPipeDialog.update((cur) =>
      cur ? { ...cur, destinationPath: nextPath } : null
    );
  }

  public onToggleOpenAfterPipe(event: Event): void {
    const input = event.target as HTMLInputElement | null;
    const checked = Boolean(input?.checked);
    this.pendingPipeDialog.update((cur) =>
      cur ? { ...cur, openInWorkbenchAfter: checked } : null
    );
  }

  public cancelPipeDialog(): void {
    if (this.isConfirmingPipe()) {
      return;
    }
    this.pendingPipeDialog.set(null);
  }

  public onEscapeKey(event?: Event): void {
    if (this.pendingPipeDialog() !== null && !this.isConfirmingPipe()) {
      event?.preventDefault();
      event?.stopPropagation();
      this.pendingPipeDialog.set(null);
    }
  }

  public openPipedPathInWorkbench(path: string, sourceRoot?: string): void {
    if (!path) return;
    this.timelineFacade.requestOpenInWorkbench?.(path, undefined, sourceRoot);
  }

  public async confirmPipeDialog(): Promise<void> {
    const dialog = this.pendingPipeDialog();
    if (!dialog || this.isConfirmingPipe() || !this.workbenchService?.pipeReferenceToWorkbench) {
      return;
    }

    const cleanDest = dialog.destinationPath.trim().replace(/^\/+/, '');
    if (!cleanDest) {
      return;
    }

    const targetUrl = dialog.source.url;
    const isChipConversion = Boolean(dialog.replaceStagedUrl);

    this.isConfirmingPipe.set(true);
    this.pipingSourceUrls.update((set) => {
      const next = new Set(set);
      next.add(targetUrl);
      return next;
    });

    try {
      const res = await this.workbenchService.pipeReferenceToWorkbench({
        uri: targetUrl,
        command: dialog.rawCommand,
        path: cleanDest,
        recordTurn: true,
      });

      this.pendingPipeDialog.set(null);

      if (isChipConversion && dialog.replaceStagedUrl) {
        this.chatInputRef()?.replaceStagedSource(dialog.replaceStagedUrl, {
          kind: 'file',
          title: res.title || dialog.source.title,
          url: res.fsUri,
          retrievalUrl: res.fsUri,
          description: `${res.path} (~${res.tokenCount} tok)`,
        });
      }

      const linkedNote =
        res.relatedLocal.length > 0
          ? ` · ${res.relatedLocal.length} connected in workbench`
          : '';
      this.pipeBanner.set({
        message: `📌 Piped "${res.title}" → ${res.path} (~${res.tokenCount} tok${linkedNote})`,
        isError: false,
        savedPath: res.path,
        sourceRoot: res.sourceRoot,
      });

      if (dialog.openInWorkbenchAfter && res.path) {
        this.timelineFacade.requestOpenInWorkbench?.(
          res.path,
          undefined,
          res.sourceRoot
        );
      }
    } catch (err) {
      this.pendingPipeDialog.set(null);
      this.pipeBanner.set({
        message:
          err instanceof Error
            ? `Pipe failed: ${err.message}`
            : `Failed piping "${dialog.source.title || targetUrl}" to workbench.`,
        isError: true,
      });
    } finally {
      this.isConfirmingPipe.set(false);
      this.pipingSourceUrls.update((set) => {
        const next = new Set(set);
        next.delete(targetUrl);
        return next;
      });
    }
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
    this.pipeBanner.set(null);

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