import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { Space, SpaceSettings } from '@org/llm-domain-thinkspace';
import { ChatItem } from '@org/llm-domain-chat';
import { normalizeCandidateId } from '@org/llm-domain-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import {
  ChatConnectionService,
  ChatSessionCoordinator,
  CognitiveStore,
  GraphStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import { LeftDrawerComponent, LeftDrawerEdgeTab } from '@org/core-ui';
import { ChatListPanelComponent } from '@org/llm-ui-chat';
import {
  SpaceSettingsModalComponent,
  ThinkspaceHeaderComponent,
  ThinkspaceSurfaceMode,
} from '@org/llm-ui-thinkspace';
import {
  DigestPinChangeEvent,
  DigestTocDrawerComponent,
} from '@org/llm-ui-timeline';
import { WorkbenchProposalMetadata } from '@org/llm-ui-workbench';
import { ChatContainerComponent } from '@org/llm-feature-chat';
import {
  WorkbenchReviewDecisionRequest,
  WorkbenchViewerComponent,
} from '@org/llm-feature-workbench';

export type { ThinkspaceSurfaceMode };
export type ChatLeftDrawerPanel = 'chats' | 'toc' | null;

function buildProposalMetadataMap(
  nodes: ReadonlyMap<string, ChatItem> | null | undefined
): ReadonlyMap<string, WorkbenchProposalMetadata> {
  const map = new Map<string, WorkbenchProposalMetadata>();
  if (!nodes || nodes.size === 0) {
    return map;
  }

  for (const item of nodes.values()) {
    if (item.type === 'flow_execution') {
      const title = item.task?.trim() || undefined;
      const explanation =
        item.content?.trim() && item.content.trim() !== 'Flow completed.'
          ? item.content.trim()
          : undefined;
      const meta: WorkbenchProposalMetadata = {
        title,
        explanation,
        flowId: item.flowId,
      };
      if (item.flowId) {
        map.set(item.flowId, meta);
      }
      for (const ag of item.agents) {
        const normCand = ag.candidateId ? normalizeCandidateId(ag.candidateId) : '';
        if (normCand) {
          map.set(normCand, { ...map.get(normCand), ...meta });
        }
      }
    } else if (item.type === 'candidate_resolution' && item.candidateId) {
      const normCand = normalizeCandidateId(item.candidateId);
      if (!normCand) continue;
      const reason =
        item.reason?.trim() && item.reason.trim() !== 'Accepted via roster review'
          ? item.reason.trim()
          : undefined;
      if (reason) {
        const existing = map.get(normCand);
        map.set(normCand, {
          ...existing,
          explanation: reason,
        });
      }
    }
  }

  return map;
}

@Component({
  selector: 'feature-thinkspace',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    ChatContainerComponent,
    WorkbenchViewerComponent,
    LeftDrawerComponent,
    ChatListPanelComponent,
    DigestTocDrawerComponent,
    ThinkspaceHeaderComponent,
    SpaceSettingsModalComponent,
  ],
  templateUrl: './thinkspace-shell.component.html',
  host: {
    class: 'block h-full w-full overflow-hidden',
    '(document:keydown.escape)': 'onEscapeKey($event)',
  },
})
export class ThinkspaceShellComponent {
  public workspace = inject(ThinkspaceStateService);
  public connection = inject(ChatConnectionService);
  public coordinator = inject(ChatSessionCoordinator);
  public timeline = inject(TimelineFacade);
  public workbench = inject(WorkbenchService);
  private graphStore = inject(GraphStore, { optional: true });
  private cognitive = inject(CognitiveStore, { optional: true });

  private spaceFilterInput = viewChild<ElementRef<HTMLInputElement>>('spaceFilterInput');

  public activeSurface = signal<ThinkspaceSurfaceMode>('chat');
  public activeDrawerPanel = signal<ChatLeftDrawerPanel>(null);
  public isSpacePickerOpen = signal<boolean>(false);
  public isSettingsOpen = signal<boolean>(false);
  public spaceFilterQuery = signal<string>('');
  public deepLinkedFilePath = signal<string | null>(null);
  public deepLinkedRef = signal<string | null>(null);

  private lastWorkbenchOpenNonce = 0;

  public workbenchProposalMetadata = computed<ReadonlyMap<string, WorkbenchProposalMetadata>>(
    () => buildProposalMetadataMap(this.graphStore?.nodes?.())
  );

  public reviewableCandidateIds = computed<ReadonlyArray<string>>(() => {
    const pending = this.cognitive?.pendingReview?.();
    if (!pending) return [];
    return (pending.candidates ?? []).map((c) => c.candidateId || c.branchRef);
  });

  public activeSpace = computed<Space | null>(() => {
    const id = this.workspace.activeSpaceId();
    return this.workspace.spaces().find((s) => s.id === id) ?? null;
  });

  public activeSpaceLabel = computed<string>(() => {
    const sp = this.activeSpace();
    return sp?.name || this.workspace.activeSpaceId() || 'Select ThinkSpace';
  });

  public activeChatLabel = computed<string>(() => {
    const id = this.workspace.activeChatId();
    if (!id) return 'Conversations';
    const hit = this.workspace.chats().find((c) => c.id === id);
    return hit?.name || id;
  });

  public totalDigestCount = computed<number>(
    () =>
      this.timeline.pinnedTocEntries().length +
      this.timeline.hudRelevantTocEntries().length +
      this.timeline.otherTocEntries().length
  );

  public leftDrawerTabs = computed<LeftDrawerEdgeTab[]>(() => [
    {
      id: 'chats',
      icon: '💬',
      label: 'Chats',
      badgeCount: this.workspace.chats().length,
      accent: 'blue',
      ariaLabel: 'Open Conversations',
    },
    {
      id: 'toc',
      icon: '📑',
      label: 'TOC',
      badgeCount: this.totalDigestCount(),
      accent: 'indigo',
      ariaLabel: 'Open Table of Contents',
    },
  ]);

  public filteredSpaces = computed<Space[]>(() => {
    const q = this.spaceFilterQuery().trim().toLowerCase();
    const all = this.workspace.spaces();
    if (!q) return all;
    return all.filter(
      (s) => s.name.toLowerCase().includes(q) || s.id.toLowerCase().includes(q)
    );
  });

  public isFocusMode = computed<boolean>(
    () => this.activeSurface() === 'chat' && this.timeline.isFocusMode()
  );

  constructor() {
    effect(() => {
      const panel = this.activeDrawerPanel();
      this.timeline.externalLeftDrawerOpen.set(panel !== null);
    });

    effect(() => {
      const inputEl = this.spaceFilterInput()?.nativeElement;
      if (this.isSpacePickerOpen() && inputEl) {
        queueMicrotask(() => inputEl.focus());
      }
    });

    effect(() => {
      const req = this.timeline.workbenchOpenRequest();
      if (!req || req.nonce === this.lastWorkbenchOpenNonce) {
        return;
      }
      this.lastWorkbenchOpenNonce = req.nonce;
      untracked(() => {
        this.openFileInWorkbench(req.path, req.ref ?? null);
      });
    });
  }

  public toggleSpacePicker(): void {
    const next = !this.isSpacePickerOpen();
    this.isSpacePickerOpen.set(next);
    if (next) {
      this.spaceFilterQuery.set('');
    }
  }

  public onSpaceFilterInput(event: Event): void {
    this.spaceFilterQuery.set((event.target as HTMLInputElement).value);
  }

  public async selectSpace(spaceId: string): Promise<void> {
    this.isSpacePickerOpen.set(false);
    if (!spaceId || spaceId === this.workspace.activeSpaceId()) {
      return;
    }
    this.deepLinkedFilePath.set(null);
    this.deepLinkedRef.set(null);
    await this.workspace.loadChats(spaceId);
    if (!this.workspace.activeChatId() || !this.connection.connected()) {
      this.connection.clearSession();
    }
  }

  public switchSurface(mode: ThinkspaceSurfaceMode): void {
    this.activeSurface.set(mode);
  }

  public onDrawerTabSelected(tabId: string): void {
    const target: ChatLeftDrawerPanel = tabId === 'chats' ? 'chats' : 'toc';
    this.activeDrawerPanel.update((cur) => (cur === target ? null : target));
  }

  public closeLeftDrawer(): void {
    this.activeDrawerPanel.set(null);
  }

  public openConversationsDrawer(): void {
    this.activeSurface.set('chat');
    this.activeDrawerPanel.update((cur) => (cur === 'chats' ? null : 'chats'));
  }

  public onChatSelectedFromDrawer(chatId: string): void {
    if (!chatId || chatId === this.workspace.activeChatId()) {
      return;
    }
    this.workspace.activeChatId.set(chatId);
    if (!this.connection.connected()) {
      this.connection.clearSession();
    }
  }

  public async onNewChatCreatedFromDrawer(name: string): Promise<void> {
    await this.workspace.createChat(name);
    if (!this.connection.connected()) {
      this.connection.clearSession();
    }
  }

  public onJumpToDigestFromDrawer(digestId: string): void {
    void this.coordinator.jumpToDigest(digestId);
  }

  public onDigestPinChangedFromDrawer(ev: DigestPinChangeEvent): void {
    void this.coordinator.setDigestPin(ev.digestId, {
      pinUI: ev.pinUI,
      pinContext: ev.pinContext,
    });
  }

  public openFileInWorkbench(path: string, ref: string | null = null): void {
    this.deepLinkedRef.set(ref);
    this.deepLinkedFilePath.set(path);
    this.activeSurface.set('workbench');
  }

  public onWorkbenchReviewDecision(req: WorkbenchReviewDecisionRequest): void {
    this.connection.submitReview?.({
      selectedBranch: req.selectedBranch,
      accepted: req.accepted,
      reason: req.reason,
    });
  }

  public openSettings(): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (spaceId) {
      void this.workspace.loadSpaceSettings(spaceId);
      void this.workspace.loadShortcuts({ spaceId, chatId });
    }
    this.isSettingsOpen.set(true);
  }

  public async onSettingsSaved(settings: SpaceSettings): Promise<void> {
    await this.workspace.updateSpaceSettings(settings);
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (spaceId) {
      await this.workspace.loadShortcuts({ spaceId, chatId });
    }
    this.isSettingsOpen.set(false);
  }

  public onEscapeKey(event?: Event): void {
    if (this.isSpacePickerOpen()) {
      event?.preventDefault();
      event?.stopPropagation();
      this.isSpacePickerOpen.set(false);
    }
  }
}