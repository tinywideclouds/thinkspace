import {
  Component,
  DestroyRef,
  computed,
  effect,
  inject,
  signal,
  untracked,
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
  ContextStage,
  DelegationStrategy,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  EpicGraphPlan,
  SpaceSettings,
} from '@org/llm-core-facade';
import {
  ChatConnectionService,
  FlowStore,
  CognitiveStore,
  ThinkspaceStateService,
} from '@org/llm-state-chat';
import {
  FlowTrackerComponent,
  FlowInspectorComponent,
  ContextInspectorComponent,
  ChatHeaderComponent,
  PhaseGateDecisionEvent,
  SpaceSettingsModalComponent,
} from '@org/llm-ui-core';
import { ChatInputComponent, BangAutocompleteItem, BangQueryEvent } from '@org/llm-ui-chat-input';
import { TimelineFacade, LinearFeedComponent } from '@org/llm-ui-timeline';
import { CognitiveGraphComponent } from '@org/llm-ui-cognitive-graph';
import { FocusHudComponent } from '@org/llm-ui-hud';
import { DeskComponent } from '@org/llm-ui-workbench';
import { FlowGraphManagerComponent } from '@org/llm-ui-flow-graph';
import {
  EpicGraphManagerComponent,
  EpicPlanDecisionEvent,
} from '@org/llm-ui-epic-graph';

export const RIGHT_PANEL_STORAGE_KEY = 'llm.shell.rightPanelOpen';
export type DagOverlayTab = 'epic_plan' | 'execution_trace';

function loadInitialRightPanelOpen(): boolean {
  try {
    const raw = globalThis.localStorage?.getItem(RIGHT_PANEL_STORAGE_KEY);
    if (raw === 'false') return false;
    return true;
  } catch {
    return true;
  }
}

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
  selector: 'llm-chat-container',
  standalone: true,
  imports: [
    CommonModule,
    ChatInputComponent,
    FlowTrackerComponent,
    FlowInspectorComponent,
    ContextInspectorComponent,
    ChatHeaderComponent,
    SpaceSettingsModalComponent,
    LinearFeedComponent,
    CognitiveGraphComponent,
    FocusHudComponent,
    DeskComponent,
    FlowGraphManagerComponent,
    EpicGraphManagerComponent,
  ],
  templateUrl: './chat-container.component.html',
  styleUrl: './chat-container.component.scss',
  host: {
    class: 'block h-full w-full relative',
    '(document:keydown)': 'onDocumentKeydown($event)',
  },
})
export class ChatContainerComponent {
  public readonly ContextStage = ContextStage;

  private destroyRef = inject(DestroyRef);
  private wikiClient = inject(WikipediaClientService, { optional: true });

  public connection = inject(ChatConnectionService);
  public flow = inject(FlowStore);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  public isRightPanelOpen = signal<boolean>(loadInitialRightPanelOpen());
  public isSettingsOpen = signal<boolean>(false);
  public dagOverlayTab = signal<DagOverlayTab>('epic_plan');
  public parentEpicGraphId = signal<string | null>(null);

  public bangSuggestions = signal<BangAutocompleteItem[]>([]);
  public isBangLoading = signal<boolean>(false);
  private bangQuery$ = new Subject<BangQueryEvent | null>();

  private fallbackFocusMode = signal<boolean>(false);

  public isFocusMode = computed<boolean>(
    () =>
      this.timelineFacade.isFocusMode?.() ??
      this.timelineFacade.uiSettings?.isFocusMode?.() ??
      this.fallbackFocusMode()
  );

  public isEditingEpicBlueprint = computed<boolean>(() => {
    const graphId = this.flow.inspectedGraphId();
    if (!graphId) return false;
    return graphId.startsWith('epic-') && this.cognitive.pendingPlanReview() !== null;
  });

  public inspectedEpicPlan = computed<EpicGraphPlan | null>(() => {
    const pendingReview = this.cognitive.pendingPlanReview();
    if (this.isEditingEpicBlueprint() && pendingReview) {
      return pendingReview.plan;
    }
    const liveItem = this.flow.inspectedLiveFlowItem?.() ?? this.flow.inspectedFlow();
    return liveItem?.epicPlan ?? null;
  });

  public inspectedReviewPrompt = computed<string>(() => {
    return this.cognitive.pendingPlanReview()?.prompt ?? '';
  });

  public effectiveEpicFinalResolution = computed<EpicFinalResolutionPrompt | null>(() => {
    const explicit = this.cognitive.pendingEpicFinalResolution();
    if (explicit) {
      return {
        ...explicit,
        canChallenge:
          explicit.canChallenge ?? this.cognitive.pendingStrategyCanChallenge(),
      };
    }

    const graphId = this.flow.inspectedGraphId();
    const plan = this.inspectedEpicPlan();
    if (!graphId || !graphId.startsWith('epic-') || !plan || !this.cognitive.pendingStrategy()) {
      return null;
    }

    const liveItem = this.flow.inspectedLiveFlowItem?.() ?? this.flow.inspectedFlow();
    const targetRef = liveItem?.agents?.[0]?.targetRef || `candidate/${graphId}-final`;
    const completed = plan.packages.filter((p) => p.status === 'completed').length;

    return {
      epicFlowId: graphId,
      goal: plan.goal,
      branchName: targetRef,
      completedPackages: completed,
      totalPackages: plan.packages.length,
      summary:
        liveItem?.content ||
        `All waves staged on ${targetRef}. Choose how to resolve onto the main branch.`,
      canChallenge: this.cognitive.pendingStrategyCanChallenge(),
    };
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

    effect(() => {
      const spaceId = this.workspaceState.activeSpaceId();
      const chatId = this.workspaceState.activeChatId();
      if (!spaceId) return;

      untracked(() => {
        void this.workspaceState.loadSpaceSettings(spaceId);
        void this.workspaceState.loadShortcuts({ spaceId, chatId });
      });
    });

    effect(() => {
      const graphId = this.flow.inspectedGraphId();
      const hasPlan = this.inspectedEpicPlan() !== null;
      if (!graphId) {
        untracked(() => this.parentEpicGraphId.set(null));
        return;
      }

      untracked(() => {
        this.dagOverlayTab.set(hasPlan ? 'epic_plan' : 'execution_trace');
      });
    });
  }

  public onBangQueryChanged(event: BangQueryEvent | null): void {
    if (!event || !event.query.trim()) {
      this.bangSuggestions.set([]);
      this.isBangLoading.set(false);
    }
    this.bangQuery$.next(event);
  }

  public toggleRightPanel(): void {
    const next = !this.isRightPanelOpen();
    this.isRightPanelOpen.set(next);
    try {
      globalThis.localStorage?.setItem(RIGHT_PANEL_STORAGE_KEY, String(next));
    } catch {
      // Ignore storage errors in restricted environments
    }
  }

  public toggleFocusMode(): void {
    const next = !this.isFocusMode();
    if (this.timelineFacade.setFocusMode) {
      this.timelineFacade.setFocusMode(next);
    } else if (this.timelineFacade.uiSettings?.isFocusMode) {
      this.timelineFacade.uiSettings.isFocusMode.set(next);
      if (next) {
        this.timelineFacade.viewMode.set('linear');
      }
    } else {
      this.fallbackFocusMode.set(next);
    }
  }

  public onDocumentKeydown(event: KeyboardEvent): void {
    if ((event.ctrlKey || event.metaKey) && event.key === '\\') {
      event.preventDefault();
      this.toggleFocusMode();
      return;
    }

    if (event.key === 'Escape' && !event.defaultPrevented && this.isFocusMode()) {
      const target = event.target as HTMLElement | null;
      const tagName = target?.tagName?.toLowerCase();
      if (tagName === 'textarea' || tagName === 'input' || tagName === 'select') {
        return;
      }
      if (
        this.isSettingsOpen() ||
        this.flow.inspectedGraphId() !== null ||
        this.flow.inspectedFlow() !== null ||
        this.timelineFacade.modalRecipeInspection() !== null ||
        (this.cognitive.pendingContextReview() !== null &&
          this.cognitive.pendingContextReview()?.stage !== ContextStage.WORKER)
      ) {
        return;
      }
      event.preventDefault();
      this.toggleFocusMode();
    }
  }

  public onSpaceSelected(spaceId: string): void {
    void this.workspaceState.loadChats(spaceId);
    this.connection.clearSession();
  }

  public onChatSelected(chatId: string): void {
    this.workspaceState.activeChatId.set(chatId);
    this.connection.clearSession();
  }

  public onNewChatRequested(): void {
    const name = prompt('Enter a name for the new chat (or leave blank for auto):');
    if (name !== null) {
      void this.workspaceState.createChat(name);
      this.connection.clearSession();
    }
  }

  public openSettings(): void {
    const spaceId = this.workspaceState.activeSpaceId();
    const chatId = this.workspaceState.activeChatId();
    if (spaceId) {
      void this.workspaceState.loadSpaceSettings(spaceId);
      void this.workspaceState.loadShortcuts({ spaceId, chatId });
    }
    this.isSettingsOpen.set(true);
  }

  public async onSettingsSaved(settings: SpaceSettings): Promise<void> {
    await this.workspaceState.updateSpaceSettings(settings);
    const spaceId = this.workspaceState.activeSpaceId();
    const chatId = this.workspaceState.activeChatId();
    if (spaceId) {
      await this.workspaceState.loadShortcuts({ spaceId, chatId });
    }
    this.isSettingsOpen.set(false);
  }

  public closeDagOverlay(): void {
    this.parentEpicGraphId.set(null);
    this.flow.inspectedGraphId.set(null);
    this.flow.inspectedFlow.set(null);
  }

  public onPlanReviewDecided(event: EpicPlanDecisionEvent): void {
    this.connection.submitPlanReviewDecision({
      approved: event.approved,
      tunedPlan: event.tunedPlan,
      reason: event.reason,
    });

    if (!event.approved) {
      this.closeDagOverlay();
    } else {
      this.dagOverlayTab.set('epic_plan');
    }
  }

  public onGraphPhaseGateDecision(event: PhaseGateDecisionEvent): void {
    this.connection.submitPhaseGateDecision(event);
  }

  public onGraphPhaseGatePauseToggled(paused: boolean): void {
    this.connection.setPhaseGatePaused(paused);
  }

  public onFinalResolutionDecided(action: EpicFinalAction): void {
    const prompt = this.effectiveEpicFinalResolution();
    const hadActiveResolutionGate =
      this.cognitive.pendingEpicFinalResolution() !== null ||
      this.cognitive.pendingStrategy();
    this.cognitive.pendingEpicFinalResolution.set(null);

    if (hadActiveResolutionGate) {
      switch (action) {
        case 'cancel':
          this.connection.selectStrategy({
            strategy: DelegationStrategy.SKIP,
            autoAccept: false,
          });
          this.closeDagOverlay();
          return;
        case 'assisted_review':
          this.connection.selectStrategy({
            strategy: DelegationStrategy.REVIEW,
            autoAccept: false,
          });
          return;
        case 'adversarial_audit':
          this.connection.selectStrategy({
            strategy: DelegationStrategy.CHALLENGE,
            autoAccept: false,
          });
          return;
        case 'auto_refine':
          this.connection.selectStrategy({
            strategy: DelegationStrategy.REFINE,
            autoAccept: false,
          });
          return;
        case 'manual_review':
          this.connection.selectStrategy({
            strategy: DelegationStrategy.MANUAL,
            autoAccept: false,
          });
          this.dagOverlayTab.set('execution_trace');
          return;
      }
    }

    const branchLabel = prompt?.branchName || 'staging branch';
    if (action === 'cancel') {
      this.flow.appendSystemLog('INFO', `Epic cancelled on ${branchLabel}; main branch left untouched.`);
      this.closeDagOverlay();
      return;
    }

    if (action === 'assisted_review') {
      this.flow.appendSystemLog('INFO', `Requested timeline review of ${branchLabel}.`);
      this.connection.submitPrompt(
        `Review the completed changes on ${branchLabel} and summarize findings before merging to main.`
      );
      return;
    }

    if (action === 'adversarial_audit') {
      this.flow.appendSystemLog('INFO', `Requested adversarial black-box audit on ${branchLabel}.`);
      this.connection.selectStrategy({
        strategy: DelegationStrategy.CHALLENGE,
        autoAccept: false,
      });
      return;
    }

    if (action === 'auto_refine') {
      this.flow.appendSystemLog('INFO', `Running final refinement pass on ${branchLabel}.`);
      this.connection.submitPrompt(
        `Run a final polish and test verification pass on ${branchLabel} before merging to main.`
      );
      return;
    }

    this.flow.appendSystemLog('INFO', `Opening manual review on ${branchLabel}.`);
    this.dagOverlayTab.set('execution_trace');
  }

  public switchToExecutionTrace(_flowId?: string): void {
    this.dagOverlayTab.set('execution_trace');
  }

  public openChildSubGraph(subGraphId: string): void {
    const currentId = this.flow.inspectedGraphId();
    if (!subGraphId) return;
    if (subGraphId === currentId) {
      this.dagOverlayTab.set('execution_trace');
      return;
    }
    if (currentId) {
      this.parentEpicGraphId.set(currentId);
    }
    this.flow.inspectedGraphId.set(subGraphId);
  }

  public returnToParentEpic(): void {
    const parentId = this.parentEpicGraphId();
    if (!parentId) return;
    this.parentEpicGraphId.set(null);
    this.flow.inspectedGraphId.set(parentId);
    this.dagOverlayTab.set('epic_plan');
  }

  public fontScaleRatio(): number {
    return (this.timelineFacade.fontScale?.() ?? 100) / 100;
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
}