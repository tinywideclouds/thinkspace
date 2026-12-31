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
import { RouterOutlet } from '@angular/router';
import { BadgerExplorerComponent } from '@org/badger-feature-explorer';
import {
  ApplyStrategyInput,
  CreateChatInput,
  Space,
  SpaceSettings,
  SpaceStrategiesCatalog,
} from '@org/llm-domain-thinkspace';
import { ChatItem } from '@org/llm-domain-chat';
import {
  DEFAULT_SOURCE_ROOT_ID,
  SourceRoot,
  normalizeCandidateId,
} from '@org/llm-domain-workbench';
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
  DigestTagsUpdateEvent,
  DigestTocDrawerComponent,
} from '@org/llm-ui-timeline';
import { WorkbenchProposalMetadata } from '@org/llm-ui-workbench';
import { ChatContainerComponent } from '@org/llm-feature-chat';
import {
  WORKBENCH_SHELL_BRIDGE,
  WorkbenchReviewDecisionRequest,
  WorkbenchShellBridge,
  WorkbenchViewerComponent,
} from '@org/llm-feature-workbench';
import { ThinkspaceUrlCoordinator } from '../thinkspace-url.coordinator';

export type { ThinkspaceSurfaceMode };
export type ChatLeftDrawerPanel = 'chats' | 'toc' | null;

function buildProposalMetadataMap(
  nodes: ReadonlyMap<string, ChatItem> | null | undefined
): ReadonlyMap<string, WorkbenchProposalMetadata> {
  const map = new Map<string, WorkbenchProposalMetadata>();
  if (!nodes || nodes.size === 0) return map;

  for (const item of nodes.values()) {
    if (item.type === 'flow_execution') {
      const title = item.task?.trim() || undefined;
      const explanation =
        item.content?.trim() && item.content.trim() !== 'Flow completed.'
          ? item.content.trim()
          : undefined;
      const meta: WorkbenchProposalMetadata = { title, explanation, flowId: item.flowId };
      if (item.flowId) map.set(item.flowId, meta);
      for (const ag of item.agents) {
        const normCand = ag.candidateId ? normalizeCandidateId(ag.candidateId) : '';
        if (normCand) map.set(normCand, { ...map.get(normCand), ...meta });
      }
    } else if (item.type === 'candidate_resolution' && item.candidateId) {
      const normCand = normalizeCandidateId(item.candidateId);
      if (!normCand) continue;
      const reason =
        item.reason?.trim() && item.reason.trim() !== 'Accepted via roster review'
          ? item.reason.trim()
          : undefined;
      if (reason) {
        map.set(normCand, { ...map.get(normCand), explanation: reason });
      }
    }
  }
  return map;
}

@Component({
  selector: 'feature-thinkspace',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  providers: [
    ThinkspaceUrlCoordinator,
    { provide: WORKBENCH_SHELL_BRIDGE, useExisting: ThinkspaceShellComponent },
  ],
  imports: [
    RouterOutlet,
    BadgerExplorerComponent,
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
export class ThinkspaceShellComponent implements WorkbenchShellBridge {
  public urlCoordinator = inject(ThinkspaceUrlCoordinator);
  public workspace = inject(ThinkspaceStateService);
  public connection = inject(ChatConnectionService);
  public coordinator = inject(ChatSessionCoordinator);
  public timeline = inject(TimelineFacade);
  public workbench = inject(WorkbenchService);
  private graphStore = inject(GraphStore, { optional: true });
  private cognitive = inject(CognitiveStore, { optional: true });

  private spaceFilterInput = viewChild<ElementRef<HTMLInputElement>>('spaceFilterInput');
  private newSpaceNameInput = viewChild<ElementRef<HTMLInputElement>>('newSpaceNameInput');

  public activeSurface = this.urlCoordinator.activeSurface;
  public deepLinkedFilePath = this.urlCoordinator.deepLinkedFilePath;
  public deepLinkedRef = this.urlCoordinator.deepLinkedRef;
  public deepLinkedSourceRoot = this.urlCoordinator.deepLinkedSourceRoot;
  public deepLinkedWorkbenchTab = this.urlCoordinator.deepLinkedWorkbenchTab;

  public activeDrawerPanel = signal<ChatLeftDrawerPanel>(null);
  public isSpacePickerOpen = signal<boolean>(false);
  public isCreatingSpace = signal<boolean>(false);
  public isSubmittingSpace = signal<boolean>(false);
  public newSpaceName = signal<string>('');
  public newSpaceInitialChatName = signal<string>('');
  public newSpaceThinkState = signal<string>('');
  public createSpaceError = signal<string | null>(null);
  public isSettingsOpen = signal<boolean>(false);
  public isBadgerExplorerOpen = signal<boolean>(false);
  public spaceFilterQuery = signal<string>('');

  private lastWorkbenchOpenNonce = 0;

  public strategiesCatalog = computed<SpaceStrategiesCatalog | null>(
    () => this.workspace.strategiesCatalog?.() ?? null
  );

  public isApplyingStrategy = computed<boolean>(
    () => Boolean(this.workspace.isApplyingStrategy?.())
  );

  public proposalMetadata = computed<ReadonlyMap<string, WorkbenchProposalMetadata>>(
    () => buildProposalMetadataMap(this.graphStore?.nodes?.())
  );

  public reviewableCandidateIds = computed<ReadonlyArray<string>>(() => {
    const pending = this.cognitive?.pendingReview?.();
    return pending ? (pending.candidates ?? []).map((c) => c.candidateId || c.branchRef) : [];
  });

  public activeSpace = computed<Space | null>(() => {
    const id = this.workspace.activeSpaceId();
    return this.workspace.spaces().find((s) => s.id === id) ?? null;
  });

  public activeSpaceLabel = computed<string>(
    () => this.activeSpace()?.name || this.workspace.activeSpaceId() || 'Select ThinkSpace'
  );

  public activeChatLabel = computed<string>(() => {
    const id = this.workspace.activeChatId();
    if (!id) return 'Conversations';
    return this.workspace.chats().find((c) => c.id === id)?.name || id;
  });

  public availableRoots = computed<ReadonlyArray<SourceRoot>>(() => {
    const roots = this.workbench.roots?.();
    return roots && roots.length > 0
      ? roots
      : [{ id: DEFAULT_SOURCE_ROOT_ID, name: 'Main', thinkStates: [] }];
  });

  public activeWorkbenchRoot = computed<string>(
    () => this.workbench.activeSourceRoot?.() || DEFAULT_SOURCE_ROOT_ID
  );

  public activeChatSourceRoot = computed<string>(
    () => this.workspace.activeChatSourceRoot?.() || DEFAULT_SOURCE_ROOT_ID
  );

  public activeThinkState = computed<string>(
    () => this.workspace.activeThinkState?.() || ''
  );

  public supportedThinkStates = computed<ReadonlyArray<string>>(() => {
    const states = this.workspace.supportedThinkStates?.() ?? [];
    return states.length > 0 ? states : ['concept', 'golang', 'typescript'];
  });

  public selectableThinkStates = computed<string[]>(() =>
    this.supportedThinkStates().filter((ts) => Boolean(ts && ts !== 'intake'))
  );

  public canSubmitNewSpace = computed<boolean>(
    () => Boolean(this.newSpaceName().trim()) && !this.isSubmittingSpace()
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
      badgeCount:
        this.timeline.pinnedTocEntries().length +
        this.timeline.hudRelevantTocEntries().length +
        this.timeline.otherTocEntries().length,
      accent: 'indigo',
      ariaLabel: 'Open Table of Contents',
    },
  ]);

  public filteredSpaces = computed<Space[]>(() => {
    const q = this.spaceFilterQuery().trim().toLowerCase();
    const all = this.workspace.spaces();
    return q
      ? all.filter((s) => s.name.toLowerCase().includes(q) || s.id.toLowerCase().includes(q))
      : all;
  });

  public isFocusMode = computed<boolean>(
    () => this.activeSurface() === 'chat' && this.timeline.isFocusMode()
  );

  constructor() {
    effect(() => {
      this.timeline.externalLeftDrawerOpen.set(this.activeDrawerPanel() !== null);
    });

    effect(() => {
      const spaceId = this.workspace.activeSpaceId();
      if (!spaceId) return;
      untracked(() => {
        void this.workbench.fetchRoots?.(spaceId);
      });
    });

    effect(() => {
      const inputEl = this.spaceFilterInput()?.nativeElement;
      if (this.isSpacePickerOpen() && !this.isCreatingSpace() && inputEl) {
        queueMicrotask(() => inputEl.focus());
      }
    });

    effect(() => {
      const nameEl = this.newSpaceNameInput()?.nativeElement;
      if (this.isSpacePickerOpen() && this.isCreatingSpace() && nameEl) {
        queueMicrotask(() => nameEl.focus());
      }
    });

    effect(() => {
      const req = this.timeline.workbenchOpenRequest();
      if (!req || req.nonce === this.lastWorkbenchOpenNonce) return;
      this.lastWorkbenchOpenNonce = req.nonce;
      untracked(() =>
        this.openFileInWorkbench(req.path, req.ref ?? null, req.sourceRoot ?? null)
      );
    });
  }

  public toggleSpacePicker(): void {
    const next = !this.isSpacePickerOpen();
    this.isSpacePickerOpen.set(next);
    if (next) {
      this.spaceFilterQuery.set('');
      this.isCreatingSpace.set(false);
      this.createSpaceError.set(null);
    }
  }

  public closeSpacePicker(): void {
    this.isSpacePickerOpen.set(false);
    this.isCreatingSpace.set(false);
    this.createSpaceError.set(null);
  }

  public startCreatingSpace(): void {
    this.newSpaceName.set(this.spaceFilterQuery().trim());
    this.newSpaceInitialChatName.set('');
    this.newSpaceThinkState.set('');
    this.createSpaceError.set(null);
    this.isCreatingSpace.set(true);
  }

  public cancelCreatingSpace(): void {
    this.isCreatingSpace.set(false);
    this.createSpaceError.set(null);
  }

  public onNewSpaceNameInput(event: Event): void {
    this.newSpaceName.set((event.target as HTMLInputElement).value);
  }

  public onNewSpaceInitialChatNameInput(event: Event): void {
    this.newSpaceInitialChatName.set((event.target as HTMLInputElement).value);
  }

  public onNewSpaceThinkStateChange(event: Event): void {
    this.newSpaceThinkState.set((event.target as HTMLSelectElement).value);
  }

  public async submitNewSpace(openOrganizer: boolean): Promise<void> {
    const trimmedName = this.newSpaceName().trim();
    if (!trimmedName || this.isSubmittingSpace() || !this.workspace.createSpace) {
      return;
    }

    this.isSubmittingSpace.set(true);
    this.createSpaceError.set(null);

    try {
      const thinkState = this.newSpaceThinkState().trim() || undefined;
      const initialChatName = this.newSpaceInitialChatName().trim() || 'thoughts';
      const result = await this.workspace.createSpace(
        { name: trimmedName, ...(thinkState ? { thinkState } : {}) },
        openOrganizer
          ? { createInitialChat: false }
          : { createInitialChat: true, initialChatName }
      );
      if (!result) {
        this.createSpaceError.set('Failed to create ThinkSpace.');
        return;
      }

      this.closeSpacePicker();
      if (!result.initialChat || !this.connection.connected()) {
        this.connection.clearSession();
      }

      if (openOrganizer) {
        this.urlCoordinator.openWorkbenchOrganizer(result.space.id);
      } else {
        this.urlCoordinator.navigateToChat(
          result.space.id,
          result.initialChat?.id ?? null
        );
      }
    } catch (err) {
      this.createSpaceError.set(
        err instanceof Error ? err.message : 'Failed to create ThinkSpace.'
      );
    } finally {
      this.isSubmittingSpace.set(false);
    }
  }

  public onSpaceFilterInput(event: Event): void {
    this.spaceFilterQuery.set((event.target as HTMLInputElement).value);
  }

  public async selectSpace(spaceId: string): Promise<void> {
    this.closeSpacePicker();
    if (!spaceId || spaceId === this.workspace.activeSpaceId()) return;
    await this.workspace.loadChats(spaceId);
    if (!this.workspace.activeChatId() || !this.connection.connected()) {
      this.connection.clearSession();
    }
    this.urlCoordinator.navigateToSpace(spaceId, this.workspace.activeChatId());
  }

  public switchSurface(mode: ThinkspaceSurfaceMode): void {
    this.urlCoordinator.navigateToSurface(mode);
  }

  public returnToChat(): void {
    this.switchSurface('chat');
  }

  public onDrawerTabSelected(tabId: string): void {
    const target: ChatLeftDrawerPanel = tabId === 'chats' ? 'chats' : 'toc';
    this.activeDrawerPanel.update((cur) => (cur === target ? null : target));
  }

  public closeLeftDrawer(): void {
    this.activeDrawerPanel.set(null);
  }

  public openConversationsDrawer(): void {
    this.switchSurface('chat');
    this.activeDrawerPanel.update((cur) => (cur === 'chats' ? null : 'chats'));
  }

  public onChatSelectedFromDrawer(chatId: string): void {
    if (!chatId || chatId === this.workspace.activeChatId()) return;
    this.workspace.activeChatId.set(chatId);
    if (!this.connection.connected()) this.connection.clearSession();
    const spaceId = this.workspace.activeSpaceId();
    if (spaceId) this.urlCoordinator.navigateToChat(spaceId, chatId);
  }

  public async onNewChatCreatedFromDrawer(name: string): Promise<void> {
    await this.workspace.createChat(name);
    if (!this.connection.connected()) this.connection.clearSession();
    const spaceId = this.workspace.activeSpaceId();
    if (spaceId) this.urlCoordinator.navigateToChat(spaceId, this.workspace.activeChatId());
  }

  public async onNewConfiguredChatCreatedFromDrawer(
    input: CreateChatInput
  ): Promise<void> {
    await this.workspace.createChat(input);
    if (!this.connection.connected()) this.connection.clearSession();
    const spaceId = this.workspace.activeSpaceId();
    if (spaceId) this.urlCoordinator.navigateToChat(spaceId, this.workspace.activeChatId());
  }

  public async startChatFromWorkbench(input: CreateChatInput): Promise<void> {
    await this.workspace.createChat(input);
    if (!this.connection.connected()) this.connection.clearSession();
    const spaceId = this.workspace.activeSpaceId();
    if (spaceId) {
      this.urlCoordinator.navigateToChat(spaceId, this.workspace.activeChatId());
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

  public onDigestTagsUpdatedFromDrawer(ev: DigestTagsUpdateEvent): void {
    void this.coordinator.updateDigestTags?.(ev.digestId, ev.tags, true);
  }

  public openFileInWorkbench(
    path: string,
    ref: string | null = null,
    sourceRoot: string | null = null
  ): void {
    this.urlCoordinator.openFileInWorkbench(path, ref, sourceRoot);
  }

  public submitReviewDecision(req: WorkbenchReviewDecisionRequest): void {
    this.connection.submitReview?.({
      selectedBranch: req.selectedBranch,
      accepted: req.accepted,
      reason: req.reason,
    });
  }

  public toggleBadgerExplorer(): void {
    this.isBadgerExplorerOpen.update((open) => !open);
  }

  public closeBadgerExplorer(): void {
    this.isBadgerExplorerOpen.set(false);
  }

  public openSettings(): void {
    const spaceId = this.workspace.activeSpaceId();
    if (spaceId) {
      void this.workspace.loadSpaceSettings(spaceId);
      void this.workspace.loadStrategies?.(spaceId, this.workspace.activeChatId());
      void this.workspace.loadShortcuts({ spaceId, chatId: this.workspace.activeChatId() });
    }
    this.isSettingsOpen.set(true);
  }

  public async onSettingsSaved(settings: SpaceSettings): Promise<void> {
    await this.workspace.updateSpaceSettings(settings);
    const spaceId = this.workspace.activeSpaceId();
    if (spaceId) {
      await this.workspace.loadShortcuts({ spaceId, chatId: this.workspace.activeChatId() });
    }
    this.isSettingsOpen.set(false);
  }

  public async onSpaceStrategyApplied(input: ApplyStrategyInput): Promise<void> {
    if (!this.workspace.applyStrategy) return;
    await this.workspace.applyStrategy({
      ...input,
      scope: 'space',
    });
    this.isSettingsOpen.set(false);
  }

  public onEscapeKey(event?: Event): void {
    if (this.isBadgerExplorerOpen()) {
      event?.preventDefault();
      event?.stopPropagation();
      this.closeBadgerExplorer();
      return;
    }
    if (this.isSpacePickerOpen()) {
      event?.preventDefault();
      event?.stopPropagation();
      this.closeSpacePicker();
    }
  }
}