import { Component, computed, effect, inject, signal, untracked } from '@angular/core';
import { CommonModule } from '@angular/common';
import { EpicGraphPlan, SpaceSettings } from '@org/llm-core-facade';
import {
  ChatConnectionService,
  FlowStore,
  CognitiveStore,
  ThinkspaceStateService,
} from '@org/llm-state-chat';
import {
  ChatInputComponent,
  FlowTrackerComponent,
  FlowInspectorComponent,
  ContextInspectorComponent,
  ChatHeaderComponent,
  SpaceSettingsModalComponent,
} from '@org/llm-ui-core';
import { TimelineFacade, LinearFeedComponent } from '@org/llm-ui-timeline';
import { CognitiveGraphComponent } from '@org/llm-ui-cognitive-graph';
import { FocusHudComponent } from '@org/llm-ui-hud';
import { DeskComponent } from '@org/llm-ui-workbench';
import { FlowGraphManagerComponent } from '@org/llm-ui-flow-graph';
import {
  EpicGraphManagerComponent,
  EpicPlanDecisionEvent,
} from '@org/llm-ui-epic-graph';

export type DagOverlayTab = 'epic_plan' | 'execution_trace';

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
  },
})
export class ChatContainerComponent {
  public connection = inject(ChatConnectionService);
  public flow = inject(FlowStore);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  public isSettingsOpen = signal<boolean>(false);
  public dagOverlayTab = signal<DagOverlayTab>('epic_plan');

  public inspectedEpicPlan = computed<EpicGraphPlan | null>(() => {
    const liveItem = this.flow.inspectedLiveFlowItem?.() ?? this.flow.inspectedFlow();
    return liveItem?.epicPlan ?? null;
  });

  constructor() {
    effect(() => {
      const spaceId = this.workspaceState.activeSpaceId();
      const chatId = this.workspaceState.activeChatId();
      if (!spaceId) return;

      untracked(() => {
        void this.workspaceState.loadSpaceSettings(spaceId);
        void this.workspaceState.loadShortcuts({ spaceId, chatId });
      });
    });

    // Default to Wave Plan tab whenever an Epic graph is opened, or Execution Trace for standard FanOut flows
    effect(() => {
      const graphId = this.flow.inspectedGraphId();
      const hasPlan = this.inspectedEpicPlan() !== null;
      if (!graphId) return;

      untracked(() => {
        this.dagOverlayTab.set(hasPlan ? 'epic_plan' : 'execution_trace');
      });
    });
  }

  public onSpaceSelected(spaceId: string): void {
    this.workspaceState.loadChats(spaceId);
    this.connection.clearSession();
  }

  public onChatSelected(chatId: string): void {
    this.workspaceState.activeChatId.set(chatId);
    this.connection.clearSession();
  }

  public onNewChatRequested(): void {
    const name = prompt('Enter a name for the new chat (or leave blank for auto):');
    if (name !== null) {
      this.workspaceState.createChat(name);
      this.connection.clearSession();
    }
  }

  public openSettings(): void {
    const spaceId = this.workspaceState.activeSpaceId();
    if (spaceId) {
      void this.workspaceState.loadSpaceSettings(spaceId);
    }
    this.isSettingsOpen.set(true);
  }

  public async onSettingsSaved(settings: SpaceSettings): Promise<void> {
    await this.workspaceState.updateSpaceSettings(settings);
    this.isSettingsOpen.set(false);
  }

  public onPlanReviewDecided(event: EpicPlanDecisionEvent): void {
    this.connection.submitPlanReviewDecision({
      approved: event.approved,
      tunedPlan: event.tunedPlan,
      reason: event.reason,
    });
  }

  public switchToExecutionTrace(_flowId?: string): void {
    this.dagOverlayTab.set('execution_trace');
  }
}