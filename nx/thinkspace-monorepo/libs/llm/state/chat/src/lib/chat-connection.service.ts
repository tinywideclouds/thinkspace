import {
  DestroyRef,
  Injectable,
  computed,
  effect,
  inject,
  signal,
  untracked,
} from '@angular/core';
import { Subscription } from 'rxjs';
import {
  AppEvent,
  BranchJoinMode,
  BranchTagState,
  ContextStage,
  DelegationStrategy,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  EpicGraphPlan,
  EscalationFlow,
  FlowExecutionChatItem,
  FlowRecoveryDecision,
  FlowStagePlanConfig,
  GraphEvent,
  ModelFallbackAction,
  ModelFallbackScope,
  PhaseGateAction,
  PreviewContext,
  ProjectionCoordinate,
  RetryTurnOptions,
  ScaffoldDecisionInput,
  StartAsideOptions,
  SubmitAsidePromptOptions,
  SubmitPromptOptions,
  normalizeScaffoldDecision,
} from '@org/llm-domain-chat';
import { ChallengeRetention } from '@org/llm-domain-thinkspace';
import { ChatSocketService } from '@org/llm-data-access-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { TimelineStore } from './timeline.store';
import { AsideStore } from './aside.store';
import { FlowStore } from './flow.store';
import { CognitiveStore, createDefaultFlowStagePlanConfig } from './cognitive.store';
import { GraphStore } from './graph.store';
import { UiSettingsService } from './ui-settings.service';

export type SessionReadinessPhase =
  | 'connecting'
  | 'resolving_chat'
  | 'hydrating'
  | 'no_chat'
  | 'ready';

export interface SubmitPromptInput extends SubmitPromptOptions {
  text: string;
}

export interface SubmitAsidePromptInput extends SubmitAsidePromptOptions {
  text: string;
}

function isAsideProjection(projectionId: string | undefined): boolean {
  return Boolean(projectionId && projectionId.startsWith('aside-'));
}

function isPrimaryTrackProjection(projectionId: string | undefined): boolean {
  const trimmed = (projectionId || '').trim();
  return trimmed === '' || trimmed === 'main' || trimmed.startsWith('main-');
}

function isExplicitDeepSubmission(
  opts?: Pick<SubmitPromptOptions, 'roleOverride' | 'targetFlow' | 'flowOverride'>
): boolean {
  if (!opts) {
    return false;
  }
  const role = (opts.roleOverride || '').trim().toLowerCase();
  if (role === 'manager' || role === 'architect') {
    return true;
  }
  const targetFlow = (opts.targetFlow || '').trim().toLowerCase();
  if (targetFlow && targetFlow !== 'auto' && targetFlow !== 'aside') {
    return true;
  }
  return (
    opts.flowOverride === EscalationFlow.FANOUT ||
    opts.flowOverride === EscalationFlow.GUIDED_EPIC ||
    opts.flowOverride === EscalationFlow.EPIC
  );
}

function isTurnTerminalTelemetry(eventType: string): boolean {
  const lower = (eventType || '').trim().toLowerCase();
  return (
    lower === 'turn_complete' ||
    lower === 'turn_completed' ||
    lower === 'aside_complete' ||
    lower === 'aside_turn_complete' ||
    lower === 'done'
  );
}

function extractWorkerInstructionsFromPreview(
  previewContext: PreviewContext,
  runningFlow: FlowExecutionChatItem | null
): Record<string, string> {
  const instructions: Record<string, string> = {};
  if (runningFlow && runningFlow.agents.length > 0) {
    for (const agent of runningFlow.agents) {
      if (agent.agentId && agent.instruction) {
        instructions[agent.agentId] = agent.instruction;
      }
    }
    if (Object.keys(instructions).length > 0) {
      return instructions;
    }
  }

  let branchIndex = 1;
  for (const entry of previewContext.recentHistory) {
    const match = /^\[([^\]]+)\]\s*([\s\S]*)$/.exec(entry);
    if (!match) {
      continue;
    }
    const rawRole = match[1].trim();
    const content = match[2].trim();
    if (!content || rawRole === 'user' || rawRole === 'assistant' || rawRole === 'model') {
      continue;
    }
    const agentId = rawRole === 'catalyst' ? `agent-${branchIndex}` : rawRole;
    instructions[agentId] = content;
    branchIndex++;
  }
  return instructions;
}

@Injectable({ providedIn: 'root' })
export class ChatConnectionService {
  private destroyRef = inject(DestroyRef);
  private socket = inject(ChatSocketService);
  private workspace = inject(ThinkspaceStateService);
  private timeline = inject(TimelineStore);
  private aside = inject(AsideStore);
  private flow = inject(FlowStore);
  private cognitive = inject(CognitiveStore);
  private graphStore = inject(GraphStore);
  private uiSettings = inject(UiSettingsService);

  public connected = signal<boolean>(false);
  public hydratedChatKey = signal<string>('');
  public hydrationStatusMessage = signal<string>('');
  public isMainTurnActive = signal<boolean>(false);
  public isMainAwaitingGate = signal<boolean>(false);
  public isTurnRunning = signal<boolean>(false);
  public isDeepTurnEscalated = signal<boolean>(false);
  public turnActivityMessage = signal<string>('');

  public sessionPhase = computed<SessionReadinessPhase>(() => {
    if (!this.connected()) {
      return 'connecting';
    }
    if (this.workspace.isResolvingCatalog?.()) {
      return 'resolving_chat';
    }
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) {
      return 'no_chat';
    }
    const expectedKey = `${spaceId}:${chatId}`;
    if (this.hydratedChatKey() !== expectedKey) {
      return 'hydrating';
    }
    return 'ready';
  });

  public isSessionReady = computed<boolean>(() => this.sessionPhase() === 'ready');

  private wsSub: Subscription | null = null;
  private lastHydratedCoordinate = '';
  private pendingPaginationChatKey: string | null = null;
  private baselineWorkerInstructions: Record<string, string> = {};
  private queuedAsidePrompts: SubmitAsidePromptInput[] = [];

  constructor() {
    this.destroyRef.onDestroy(() => {
      this.wsSub?.unsubscribe();
      this.wsSub = null;
    });

    effect(() => {
      const socketConnected = this.socket.connected();
      if (this.wsSub !== null) {
        this.connected.set(socketConnected);
      }
    });

    effect(() => {
      const isConnected = this.connected();
      const spaceId = this.workspace.activeSpaceId();
      const chatId = this.workspace.activeChatId();

      if (!isConnected || !spaceId || !chatId) {
        this.lastHydratedCoordinate = '';
        untracked(() => {
          this.hydratedChatKey.set('');
          this.hydrationStatusMessage.set('');
        });
        return;
      }

      const coordKey = `${spaceId}:${chatId}`;
      if (this.lastHydratedCoordinate === coordKey) {
        return;
      }
      this.lastHydratedCoordinate = coordKey;

      untracked(() => {
        this.clearSession();
        this.loadInitialHistory();
      });
    });
  }

  private markMainExecuting(activityMessage?: string): void {
    this.isMainTurnActive.set(true);
    this.isMainAwaitingGate.set(false);
    this.isTurnRunning.set(true);
    if (activityMessage !== undefined) {
      this.turnActivityMessage.set(activityMessage);
    }
  }

  private markTurnIdle(): void {
    this.isMainTurnActive.set(false);
    this.isMainAwaitingGate.set(false);
    this.isTurnRunning.set(false);
    this.isDeepTurnEscalated.set(false);
    this.turnActivityMessage.set('');
  }

  private pauseTurnAtHumanGate(): void {
    this.isMainTurnActive.set(true);
    this.isMainAwaitingGate.set(true);
    this.isTurnRunning.set(false);
    this.turnActivityMessage.set('');
  }

  public reportViewportAnchor(anchorEventId: string, force = false): void {
    this.timeline.reportViewportAnchor(
      anchorEventId,
      this.cognitive.pinnedTurnUiIds(),
      force,
      this.aside.protectedProjectionKeys()
    );
  }

  public connect(url: string): void {
    this.wsSub?.unsubscribe();
    this.wsSub = this.socket.connect(url).subscribe({
      next: (domainEvent) => {
        this.routeIncomingEvent(domainEvent);
      },
      error: (err) => {
        this.flow.appendSystemLog('ERROR', `Connection error: ${err}`);
        this.hydratedChatKey.set('');
        this.hydrationStatusMessage.set('');
        this.markTurnIdle();
        this.aside.markAsideIdle();
        this.connected.set(false);
      },
      complete: () => {
        this.flow.appendSystemLog('INFO', 'Connection closed.');
        this.hydratedChatKey.set('');
        this.hydrationStatusMessage.set('');
        this.markTurnIdle();
        this.aside.markAsideIdle();
        this.connected.set(false);
      },
    });

    this.connected.set(this.socket.connected());
  }

  public disconnect(): void {
    this.wsSub?.unsubscribe();
    this.wsSub = null;
    this.socket.disconnect();
    this.hydratedChatKey.set('');
    this.hydrationStatusMessage.set('');
    this.markTurnIdle();
    this.aside.markAsideIdle();
    this.connected.set(false);
  }

  public clearSession(): void {
    this.pendingPaginationChatKey = null;
    this.baselineWorkerInstructions = {};
    this.queuedAsidePrompts = [];
    this.hydratedChatKey.set('');
    this.hydrationStatusMessage.set('');
    this.markTurnIdle();
    this.aside.clearSession();
    this.graphStore.clear();
    this.flow.clearSession();
    this.cognitive.clearSession();
    this.timeline.setHistoryMetadata('', false, 'main');
  }

  private resolveComposerDefaults(
    explicit?: Pick<
      SubmitPromptOptions,
      'roleOverride' | 'contextStrategy' | 'modelOverride' | 'thinkingOverride'
    >
  ): Pick<
    SubmitPromptOptions,
    'roleOverride' | 'contextStrategy' | 'modelOverride' | 'thinkingOverride'
  > {
    const presetRole = this.workspace.activeModePreset?.()?.role || '';
    const selectedStrategy = this.workspace.selectedContextStrategy?.() || 'auto';

    const roleOverride = explicit?.roleOverride ?? (presetRole || undefined);
    const contextStrategy =
      explicit?.contextStrategy ??
      (selectedStrategy !== 'auto' ? selectedStrategy : undefined);

    return {
      ...(roleOverride ? { roleOverride } : {}),
      ...(contextStrategy ? { contextStrategy } : {}),
      ...(explicit?.modelOverride ? { modelOverride: explicit.modelOverride } : {}),
      ...(explicit?.thinkingOverride ? { thinkingOverride: explicit.thinkingOverride } : {}),
    };
  }

  public submitPrompt(input: string | SubmitPromptInput): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId || !this.connected()) return;

    const req: SubmitPromptInput = typeof input === 'string' ? { text: input } : input;
    const composerDefaults = this.resolveComposerDefaults(req);

    const submitOptions: SubmitPromptOptions = {
      flowOverride: req.flowOverride,
      roleOverride: composerDefaults.roleOverride,
      ...(composerDefaults.contextStrategy
        ? { contextStrategy: composerDefaults.contextStrategy }
        : {}),
      ...(composerDefaults.modelOverride
        ? { modelOverride: composerDefaults.modelOverride }
        : {}),
      ...(composerDefaults.thinkingOverride
        ? { thinkingOverride: composerDefaults.thinkingOverride }
        : {}),
      additionalContext: req.additionalContext,
      ...(req.targetFlow !== undefined ? { targetFlow: req.targetFlow } : {}),
      ...(req.contextSources && req.contextSources.length > 0
        ? { contextSources: req.contextSources }
        : {}),
    };

    this.baselineWorkerInstructions = {};
    this.markMainExecuting('Thinking...');
    this.isDeepTurnEscalated.set(
      isExplicitDeepSubmission(submitOptions) || !this.workspace.hasChatRole()
    );
    this.flow.resetTurn();
    this.cognitive.resetTurn();

    this.socket.submitPrompt(req.text, spaceId, chatId, submitOptions);
  }

  public startAside(options?: StartAsideOptions): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    if (this.aside.isStartingAside()) {
      if (options?.initialPrompt?.trim() || options?.contextSources?.length) {
        this.queuedAsidePrompts.push({
          text: options.initialPrompt || '',
          contextSources: options.contextSources,
        });
      }
      return;
    }

    const hasInitialTurn =
      Boolean(options?.initialPrompt?.trim()) ||
      Boolean(options?.contextSources && options.contextSources.length > 0);

    this.aside.openDrawer(options?.forkPoint, this.isMainTurnActive());
    this.aside.isStartingAside.set(true);
    if (hasInitialTurn) {
      this.aside.isAsideTurnRunning.set(true);
      this.aside.asideActivityMessage.set('Thinking...');
    }

    this.socket.startAside(spaceId, chatId, options);
  }

  public submitAsidePrompt(input: string | SubmitAsidePromptInput, asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const req: SubmitAsidePromptInput = typeof input === 'string' ? { text: input } : input;
    const candidateBranch = (asideBranch || this.aside.activeAsideBranch() || '').trim();
    if (!spaceId || !chatId) return;

    const existingRec = candidateBranch ? this.aside.threads().get(candidateBranch) : undefined;
    const isSealed =
      existingRec !== undefined &&
      (existingRec.lifecycle === 'sealed' || existingRec.resolution !== 'ignored');

    if (!candidateBranch || isSealed) {
      if (this.aside.isStartingAside()) {
        this.queuedAsidePrompts.push(req);
        return;
      }
      this.startAside({
        forkPoint: !isSealed ? this.aside.forkPointId() || undefined : undefined,
        initialPrompt: req.text,
        contextSources: req.contextSources,
        ...(req.contextStrategy ? { contextStrategy: req.contextStrategy } : {}),
      });
      return;
    }

    this.aside.markAsideActiveOpen(candidateBranch);
    this.aside.activeAsideBranch.set(candidateBranch);
    this.aside.expandedAsideBranch.set(candidateBranch);
    this.aside.isDrawerOpen.set(true);
    this.aside.asideError.set(null);
    this.aside.isAsideTurnRunning.set(true);
    this.aside.asideActivityMessage.set('Thinking...');

    this.socket.submitAsidePrompt(spaceId, chatId, candidateBranch, req.text, {
      additionalContext: req.additionalContext,
      contextSources: req.contextSources,
      ...(req.contextStrategy ? { contextStrategy: req.contextStrategy } : {}),
      ...(req.modelOverride ? { modelOverride: req.modelOverride } : {}),
      ...(req.thinkingOverride ? { thinkingOverride: req.thinkingOverride } : {}),
    });
  }

  public parkAside(asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const { branchToPark, wasOpen } = this.aside.parkAsideLocally(asideBranch);

    if (spaceId && chatId && branchToPark && wasOpen) {
      this.socket.parkAside(spaceId, chatId, branchToPark);
    }
  }

  public rejoinAside(mode?: BranchJoinMode, asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const branch = (asideBranch || this.aside.activeAsideBranch() || '').trim();
    if (!spaceId || !chatId || !branch) return;

    const effectiveMode: BranchJoinMode =
      mode ||
      this.aside.selectedRejoinMode() ||
      this.uiSettings.defaultAsideRejoinMode() ||
      'splice';

    this.aside.asideError.set(null);
    this.aside.isRejoining.set(true);
    this.aside.asideActivityMessage.set(
      effectiveMode === 'splice'
        ? 'Rejoining onto main timeline...'
        : 'Distilling digest & rejoining...'
    );

    this.socket.rejoinAside(spaceId, chatId, branch, effectiveMode);
  }

  public cancelAsideTurn(asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const branch = (asideBranch ?? this.aside.activeAsideBranch() ?? '').trim();

    this.aside.markAsideIdle();

    if (spaceId && chatId) {
      this.socket.cancelAsideTurn(spaceId, chatId, branch);
    }
  }

  public retryTurn(targetEventId: string, options?: RetryTurnOptions): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId || !targetEventId) return;

    const composerDefaults = this.resolveComposerDefaults(options);
    const effectiveOptions: RetryTurnOptions | undefined =
      options ||
      composerDefaults.roleOverride ||
      composerDefaults.contextStrategy ||
      composerDefaults.modelOverride ||
      composerDefaults.thinkingOverride
        ? {
            ...options,
            ...composerDefaults,
          }
        : undefined;

    this.baselineWorkerInstructions = {};
    this.markMainExecuting('Thinking...');
    this.isDeepTurnEscalated.set(
      isExplicitDeepSubmission(effectiveOptions) || !this.workspace.hasChatRole()
    );
    this.flow.resetTurn();
    this.cognitive.resetTurn();

    this.graphStore.patchNodeMetadata(targetEventId, {
      delivery_status: '',
      delivery_error: '',
    });

    this.socket.retryTurn(spaceId, chatId, targetEventId, effectiveOptions);
  }

  public cancelTurn(): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    this.baselineWorkerInstructions = {};
    this.markTurnIdle();
    this.cognitive.resetTurn();
    this.flow.appendSystemLog('INFO', 'Turn cancellation requested.');

    if (spaceId && chatId) {
      this.socket.cancelTurn(spaceId, chatId);
    }
  }

  public loadInitialHistory(): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    const digestLimit = this.uiSettings.digestLimit();
    this.pendingPaginationChatKey = null;
    this.hydrationStatusMessage.set('');
    this.timeline.isLoadingHistory.set(true);
    this.socket.loadHistory(
      spaceId,
      chatId,
      '',
      this.uiSettings.pagination().size,
      digestLimit
    );
  }

  public loadHistoryPage(): void {
    if (this.timeline.isLoadingHistory() || !this.timeline.hasMore()) return;
    const cursor = this.timeline.nextCursor();
    if (!cursor) return;

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.pendingPaginationChatKey = `${spaceId}:${chatId}`;
    this.timeline.isLoadingHistory.set(true);
    this.socket.loadHistory(spaceId, chatId, cursor, this.uiSettings.pagination().size);
  }

  public loadSubGraph(graphId: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const trimmed = graphId.trim();
    if (!spaceId || !chatId || !trimmed) return;

    if (isAsideProjection(trimmed)) {
      if (this.aside.isBranchSubGraphLoading(trimmed)) {
        return;
      }
      this.aside.markSubGraphLoading(trimmed);
    }

    this.socket.loadSubGraph(spaceId, chatId, trimmed);
  }

  public submitContextApproval(
    approved: boolean,
    paths: string[] = [],
    indices: number[] = [],
    branchInstructions?: Record<string, string>,
    stagePlan?: FlowStagePlanConfig | null,
    retainedDigestIndices?: number[]
  ): void {
    const pendingPreview = this.cognitive.pendingContextReview();
    const isWorkerStage = pendingPreview?.stage === ContextStage.WORKER;

    if (stagePlan !== undefined) {
      this.cognitive.setFlowStagePlan(stagePlan);
    }

    const activeStagePlan = this.cognitive.activeFlowStagePlan();
    let effectiveBranchInstructions: Record<string, string> = {};

    if (branchInstructions && Object.keys(branchInstructions).length > 0) {
      effectiveBranchInstructions = { ...branchInstructions };
    } else if (approved && isWorkerStage && activeStagePlan) {
      for (const [agentId, instruction] of Object.entries(activeStagePlan.branchInstructions)) {
        const trimmed = instruction.trim();
        if (trimmed && trimmed !== (this.baselineWorkerInstructions[agentId] || '').trim()) {
          effectiveBranchInstructions[agentId] = trimmed;
        }
      }
    }

    this.cognitive.pendingContextReview.set(null);
    this.baselineWorkerInstructions = {};

    if (!approved) {
      this.markTurnIdle();
      this.cognitive.activeFlowStagePlan.set(null);
      this.flow.appendSystemLog('INFO', 'Context review cancelled by user.');
    } else {
      this.markMainExecuting(
        isWorkerStage ? 'Running worker branches...' : 'Thinking...'
      );
      if (isWorkerStage) {
        this.isDeepTurnEscalated.set(true);
      }
    }

    if (retainedDigestIndices !== undefined) {
      this.socket.approveContext(
        approved,
        paths,
        indices,
        effectiveBranchInstructions,
        retainedDigestIndices
      );
    } else {
      this.socket.approveContext(approved, paths, indices, effectiveBranchInstructions);
    }
  }

  public selectStrategy(decision: {
    strategy: DelegationStrategy;
    autoAccept: boolean;
    challengeRetention?: ChallengeRetention | '';
  }): void {
    this.flow.resetTurn();
    this.cognitive.pendingStrategy.set(false);
    this.cognitive.pendingStrategyCanChallenge.set(false);
    this.cognitive.pendingStrategyCanMerge.set(false);
    this.cognitive.pendingEpicFinalResolution.set(null);
    if (decision.strategy === DelegationStrategy.SKIP) {
      this.markTurnIdle();
    } else if (decision.strategy === DelegationStrategy.MANUAL) {
      this.pauseTurnAtHumanGate();
    } else if (decision.strategy === DelegationStrategy.MERGE) {
      this.markMainExecuting('Merging disjoint candidate branches...');
      this.isDeepTurnEscalated.set(true);
    } else {
      this.markMainExecuting('Synthesizing & verifying candidates...');
      this.isDeepTurnEscalated.set(true);
    }
    if (decision.strategy !== DelegationStrategy.CHALLENGE) {
      this.cognitive.activeFlowStagePlan.set(null);
    }
    this.socket.selectStrategy(
      decision.strategy,
      decision.autoAccept,
      decision.challengeRetention || ''
    );
  }

  public submitEpicFinalResolution(
    action: EpicFinalAction,
    options?: { autoAccept?: boolean; challengeRetention?: ChallengeRetention | '' }
  ): void {
    switch (action) {
      case 'manual_review':
        this.selectStrategy({ strategy: DelegationStrategy.MANUAL, autoAccept: false });
        break;
      case 'assisted_review':
        this.selectStrategy({ strategy: DelegationStrategy.REVIEW, autoAccept: false });
        break;
      case 'auto_refine':
        this.selectStrategy({
          strategy: DelegationStrategy.REFINE,
          autoAccept: options?.autoAccept ?? true,
        });
        break;
      case 'adversarial_audit':
        this.selectStrategy({
          strategy: DelegationStrategy.CHALLENGE,
          autoAccept: false,
          challengeRetention: options?.challengeRetention || '',
        });
        break;
      case 'cancel':
        this.selectStrategy({ strategy: DelegationStrategy.SKIP, autoAccept: false });
        break;
    }
  }

  public submitReview(decision: {
    selectedBranch?: string;
    selectedBranches?: string[];
    accepted: boolean;
    reason: string;
  }): void {
    this.flow.resetTurn();
    const activeReview = this.cognitive.pendingReview();
    this.cognitive.pendingReview.set(null);
    this.cognitive.pendingEpicFinalResolution.set(null);

    const multi = (decision.selectedBranches ?? [])
      .map((b) => b.trim())
      .filter(Boolean);
    const targetBranch = decision.accepted
      ? decision.selectedBranch?.trim() || multi[0] || activeReview?.branch || ''
      : '';
    const effectiveBranches = decision.accepted
      ? multi.length > 0
        ? multi
        : targetBranch
          ? [targetBranch]
          : []
      : [];

    if (effectiveBranches.length > 1) {
      this.markMainExecuting(`Merging ${effectiveBranches.length} selected branches...`);
    } else {
      this.markTurnIdle();
    }

    if (effectiveBranches.length > 1) {
      this.socket.submitReviewDecision(
        targetBranch,
        decision.accepted,
        decision.reason,
        effectiveBranches
      );
    } else {
      this.socket.submitReviewDecision(targetBranch, decision.accepted, decision.reason);
    }
  }

  public submitScaffoldDecision(input: ScaffoldDecisionInput): void {
    const normalized = normalizeScaffoldDecision(input);
    const pendingReq = this.cognitive.pendingScaffold();
    const targetThinkState = pendingReq?.spec.thinkState || '';
    const targetSourceRoot = pendingReq?.spec.sourceRoot?.trim() || undefined;

    this.flow.resetTurn();
    this.cognitive.pendingScaffold.set(null);

    const modeLabel =
      normalized.selectedRuntime === 'local'
        ? normalized.localVerify === 'none'
          ? 'Draft Local'
          : normalized.localVerify === 'safe'
            ? 'Safe Local'
            : 'Full Local'
        : normalized.selectedRuntime === 'container'
          ? 'Container'
          : '';

    if (!normalized.approved) {
      this.markTurnIdle();
    } else {
      this.markMainExecuting(
        modeLabel
          ? `Provisioning environment (${modeLabel})...`
          : 'Provisioning environment...'
      );
      this.isDeepTurnEscalated.set(true);
    }

    this.flow.appendSystemLog(
      'INFO',
      normalized.approved
        ? modeLabel
          ? `Environment scaffolding approved in ${modeLabel} mode.`
          : 'Environment scaffolding approved.'
        : 'Environment scaffolding denied.'
    );

    this.socket.submitScaffoldDecision(input);

    if (
      normalized.approved &&
      normalized.prepareContainerInBackground &&
      targetThinkState &&
      typeof this.workspace.prepareContainerInBackground === 'function'
    ) {
      this.flow.appendSystemLog(
        'INFO',
        `Preparing containerized ${targetThinkState} workbench in the background...`
      );
      if (targetSourceRoot) {
        void this.workspace.prepareContainerInBackground(
          targetThinkState,
          undefined,
          targetSourceRoot
        );
      } else {
        void this.workspace.prepareContainerInBackground(targetThinkState);
      }
    }
  }

  public submitPhaseGateDecision(decision: {
    action: PhaseGateAction;
    guidance?: string;
  }): void {
    this.flow.resetTurn();
    this.cognitive.pendingPhaseGate.set(null);
    if (decision.action === PhaseGateAction.STOP) {
      this.markTurnIdle();
    } else {
      this.markMainExecuting('Advancing to next phase...');
      this.isDeepTurnEscalated.set(true);
    }
    this.socket.submitPhaseGateDecision(decision.action, decision.guidance || '');
  }

  public submitPlanReviewDecision(decision: {
    approved: boolean;
    tunedPlan?: EpicGraphPlan;
    reason?: string;
  }): void {
    const fallbackPlan = this.cognitive.pendingPlanReview()?.plan;
    this.cognitive.pendingPlanReview.set(null);
    if (!decision.approved) {
      this.markTurnIdle();
    } else {
      this.markMainExecuting('Executing planned waves...');
      this.isDeepTurnEscalated.set(true);
    }
    this.flow.appendSystemLog(
      'INFO',
      decision.approved ? 'Epic blueprint approved.' : 'Epic blueprint cancelled.'
    );
    this.socket.submitPlanReviewDecision(
      decision.approved,
      decision.tunedPlan ?? fallbackPlan,
      decision.reason || ''
    );
  }

  public submitModelFallbackDecision(decision: {
    action: ModelFallbackAction;
    scope?: ModelFallbackScope | '';
  }): void {
    const pending = this.cognitive.pendingModelFallback();
    this.cognitive.pendingModelFallback.set(null);

    if (decision.action === 'cancel') {
      this.markTurnIdle();
    } else {
      const chosenModel =
        decision.action === 'use_fallback'
          ? pending?.fallbackModel || 'fallback model'
          : pending?.primaryModel || 'primary model';
      this.markMainExecuting(`Thinking (${chosenModel})...`);
      if (pending?.role === 'manager') {
        this.isDeepTurnEscalated.set(true);
      }
    }

    this.socket.submitModelFallbackDecision(decision.action, decision.scope || '');

    if (decision.scope && decision.scope !== 'ask') {
      void this.workspace.loadSpaceSettings();
    }
  }

  public submitFlowRecoveryDecision(decision: FlowRecoveryDecision): void {
    this.cognitive.pendingFlowRecovery.set(null);

    if (decision.action === 'skip') {
      this.markTurnIdle();
      this.flow.appendSystemLog('INFO', 'Flow recovery cancelled by user.');
    } else {
      this.markMainExecuting('Retrying flow tasks...');
      this.isDeepTurnEscalated.set(true);
      this.flow.appendSystemLog('INFO', 'Retrying failed flow tasks...');
    }

    this.socket.submitFlowRecoveryDecision(decision);
  }

  public setPhaseGatePaused(paused: boolean): void {
    const current = this.cognitive.pendingPhaseGate();
    if (!current || current.paused === paused) {
      return;
    }
    this.socket.pausePhaseGate(paused);
  }

  public pausePhaseGateOnActivity(): void {
    const current = this.cognitive.pendingPhaseGate();
    if (!current || current.paused || current.autoContinueAt === null) {
      return;
    }
    this.setPhaseGatePaused(true);
  }

  public forkChat(targetEventId: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.pendingPaginationChatKey = null;
    this.hydratedChatKey.set('');
    this.hydrationStatusMessage.set('');
    this.markTurnIdle();
    this.aside.clearSession();
    this.timeline.isLoadingHistory.set(true);
    this.socket.forkChat(spaceId, chatId, targetEventId);
  }

  public inlineEdit(targetEventId: string, newText: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.socket.inlineEdit(spaceId, chatId, targetEventId, newText);
  }

  public switchBranch(targetBranch: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const trimmed = targetBranch.trim();
    if (!spaceId || !chatId || !trimmed) return;

    this.pendingPaginationChatKey = null;
    this.hydratedChatKey.set('');
    this.hydrationStatusMessage.set('');
    this.markTurnIdle();
    this.aside.clearSession();
    this.graphStore.clear();
    this.timeline.isLoadingHistory.set(true);

    this.socket.switchBranch(spaceId, chatId, trimmed);
  }

  private findActiveRunningFlow(prefix?: 'epic-' | 'flow-'): FlowExecutionChatItem | null {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.timeline.activeProjectionId() || 'main';

    const items =
      spaceId && chatId
        ? this.graphStore.getProjectionItems({ spaceId, chatId, projectionId })
        : Array.from(this.graphStore.nodes().values());

    for (let i = items.length - 1; i >= 0; i--) {
      const item = items[i];
      if (
        item.type === 'flow_execution' &&
        item.status === 'RUNNING' &&
        (!prefix || item.flowId.startsWith(prefix))
      ) {
        return item;
      }
    }
    return null;
  }

  private buildEpicFinalResolutionPrompt(
    epicItem: FlowExecutionChatItem,
    canChallenge: boolean
  ): EpicFinalResolutionPrompt {
    const packages = epicItem.epicPlan?.packages ?? [];
    const completedPackages = packages.filter((pkg) => pkg.status === 'completed').length;
    const primaryAgent = epicItem.agents[0];
    const branchName =
      primaryAgent?.targetRef ||
      (primaryAgent?.candidateId ? `candidate/${primaryAgent.candidateId}` : '');

    return {
      epicFlowId: epicItem.flowId,
      goal: epicItem.epicPlan?.goal || epicItem.task,
      branchName,
      completedPackages,
      totalPackages: packages.length,
      summary: epicItem.content || '',
      canChallenge,
    };
  }

  private handleRequestStrategyGate(
    active: boolean,
    canChallenge: boolean,
    canMerge: boolean
  ): void {
    if (!active) {
      this.cognitive.pendingStrategy.set(false);
      this.cognitive.pendingStrategyCanChallenge.set(false);
      this.cognitive.pendingStrategyCanMerge.set(false);
      this.cognitive.pendingEpicFinalResolution.set(null);
      return;
    }

    const stagePlan = this.cognitive.activeFlowStagePlan();
    if (stagePlan) {
      const alreadyChallenged = this.cognitive.activeTurnAutoChallenged();
      if (stagePlan.challengePreset === 'auto' && canChallenge && !alreadyChallenged) {
        this.cognitive.activeTurnAutoChallenged.set(true);
        this.selectStrategy({
          strategy: DelegationStrategy.CHALLENGE,
          autoAccept: false,
          challengeRetention: stagePlan.challengeRetention,
        });
        return;
      }

      if (stagePlan.fanInPreset === 'merge' && canMerge) {
        this.selectStrategy({
          strategy: DelegationStrategy.MERGE,
          autoAccept: stagePlan.autoAccept,
          challengeRetention: stagePlan.challengeRetention,
        });
        return;
      }

      if (stagePlan.fanInPreset !== 'ask_at_gate' && stagePlan.fanInPreset !== 'merge') {
        const mappedStrategy =
          stagePlan.fanInPreset === 'refine'
            ? DelegationStrategy.REFINE
            : stagePlan.fanInPreset === 'review'
              ? DelegationStrategy.REVIEW
              : DelegationStrategy.MANUAL;
        this.selectStrategy({
          strategy: mappedStrategy,
          autoAccept: stagePlan.fanInPreset === 'refine' ? stagePlan.autoAccept : false,
          challengeRetention: stagePlan.challengeRetention,
        });
        return;
      }
    }

    this.pauseTurnAtHumanGate();

    const runningEpic = this.findActiveRunningFlow('epic-');
    if (runningEpic) {
      this.cognitive.pendingStrategy.set(false);
      this.cognitive.pendingStrategyCanChallenge.set(false);
      this.cognitive.pendingStrategyCanMerge.set(false);
      this.cognitive.pendingEpicFinalResolution.set(
        this.buildEpicFinalResolutionPrompt(runningEpic, canChallenge)
      );
      return;
    }

    const allowChallengeAtGate = canChallenge && stagePlan?.challengePreset !== 'off';
    this.cognitive.pendingStrategy.set(true);
    this.cognitive.pendingStrategyCanChallenge.set(allowChallengeAtGate);
    this.cognitive.pendingStrategyCanMerge.set(canMerge);
  }

  private resolveChatStreamCoordinate(
    nodeId: string,
    explicit?: ProjectionCoordinate
  ): ProjectionCoordinate | null {
    if (!explicit?.projectionId && this.aside.hasActiveAside()) {
      console.warn(
        `[ChatConnectionService] chat_stream for node ${nodeId} arrived without coordinate.projectionId while an aside branch is active.`
      );
    }

    const spaceId = explicit?.spaceId || this.workspace.activeSpaceId() || '';
    const chatId = explicit?.chatId || this.workspace.activeChatId() || '';
    const projectionId =
      explicit?.projectionId || this.timeline.activeProjectionId() || 'main';

    if (!spaceId || !chatId) {
      return null;
    }
    return { spaceId, chatId, projectionId };
  }

  private isCurrentChat(spaceId: string, chatId: string): boolean {
    return (
      this.workspace.activeSpaceId() === spaceId &&
      this.workspace.activeChatId() === chatId
    );
  }

  private applyServerRuntimeState(event: Extract<AppEvent, { type: 'chat_runtime_state' }>): void {
    if (!this.isCurrentChat(event.spaceId, event.chatId)) {
      return;
    }

    this.aside.syncActiveAsideBranches(event.activeAsideBranches);

    if (event.tagWarmTurns !== undefined) {
      const clampedWarm = Math.max(0, event.tagWarmTurns);
      this.cognitive.tagWarmTurns.set(clampedWarm);
      this.cognitive.activeTagState.update((cur) =>
        cur ? { ...cur, warmTurnsRemaining: clampedWarm } : null
      );
    } else if (!event.mainTurnActive) {
      this.cognitive.tagWarmTurns.set(0);
      this.cognitive.activeTagState.update((cur) =>
        cur ? { ...cur, warmTurnsRemaining: 0 } : null
      );
    }

    if (!event.mainTurnActive) {
      this.markTurnIdle();
      return;
    }

    this.isMainTurnActive.set(true);
    this.isMainAwaitingGate.set(event.mainAwaitingHumanGate);
    this.isTurnRunning.set(!event.mainAwaitingHumanGate);

    if (!event.mainAwaitingHumanGate && !this.turnActivityMessage()) {
      this.turnActivityMessage.set('Thinking...');
    }
  }

  private applyStreamedTagReceipt(ev: GraphEvent): void {
    if (ev.type !== 'system') {
      return;
    }
    const action = (ev.metadata?.['action'] || '').trim().toLowerCase();
    if (!action.startsWith('tag_')) {
      return;
    }

    const splitCsv = (raw?: string): string[] =>
      (raw || '')
        .split(',')
        .map((t) => t.trim())
        .filter(Boolean);

    if (action === 'tag_warm' && ev.metadata?.['warm_turns'] !== undefined) {
      const parsedWarm = Number.parseInt(ev.metadata['warm_turns'], 10);
      if (!Number.isNaN(parsedWarm)) {
        const clamped = Math.max(0, parsedWarm);
        this.cognitive.tagWarmTurns.set(clamped);
        this.cognitive.activeTagState.update((cur) =>
          cur ? { ...cur, warmTurnsRemaining: clamped } : null
        );
      }
      if (!ev.tags || ev.tags.length === 0) {
        return;
      }
    }

    const curState: BranchTagState = this.cognitive.activeTagState() ?? {
      pinnedTags: [],
      epochTags: [],
      fastTags: [],
      warmTurnsRemaining: this.cognitive.tagWarmTurns(),
    };

    let pinned = [...curState.pinnedTags];
    let epoch = [...curState.epochTags];
    let fast = [...curState.fastTags];

    if (action === 'tag_pin') {
      pinned = Array.from(new Set([...pinned, ...(ev.tags || [])]));
      epoch = epoch.filter((t) => !pinned.includes(t));
      fast = fast.filter((t) => !pinned.includes(t));
    } else if (action === 'tag_unpin') {
      if (ev.metadata?.['clear_all'] === 'true') {
        pinned = [];
      } else {
        const dropSet = new Set(ev.tags || []);
        pinned = pinned.filter((t) => !dropSet.has(t));
      }
    } else if (action === 'tag_fast') {
      const fastList = splitCsv(ev.metadata?.['fast_tags']);
      const incomingFast = fastList.length > 0 ? fastList : ev.tags || [];
      fast = Array.from(
        new Set([...fast, ...incomingFast].filter((t) => !pinned.includes(t) && !epoch.includes(t)))
      );
    } else if (
      action === 'tag_switch' ||
      action === 'tag_update' ||
      (action === 'tag_warm' && (ev.tags?.length || ev.metadata?.['tag_mode'] === 'replace'))
    ) {
      const isReplace = (ev.metadata?.['tag_mode'] || '').toLowerCase() === 'replace';
      const explicitEpoch = splitCsv(ev.metadata?.['epoch_tags']);
      const explicitFast = splitCsv(ev.metadata?.['fast_tags']);
      const droppedSet = new Set(splitCsv(ev.metadata?.['dropped_tags']));

      if (isReplace) {
        epoch =
          explicitEpoch.length > 0
            ? explicitEpoch.filter((t) => !pinned.includes(t))
            : (ev.tags || []).filter((t) => !pinned.includes(t) && !explicitFast.includes(t));
        fast = explicitFast.filter((t) => !pinned.includes(t) && !epoch.includes(t));
      } else {
        epoch = epoch.filter((t) => !droppedSet.has(t));
        for (const e of explicitEpoch) {
          if (!pinned.includes(e) && !epoch.includes(e)) epoch.push(e);
        }
        fast = fast.filter((t) => !droppedSet.has(t));
        for (const f of explicitFast) {
          if (!pinned.includes(f) && !epoch.includes(f) && !fast.includes(f)) fast.push(f);
        }
      }
    } else {
      return;
    }

    const nextPrimary = Array.from(new Set([...pinned, ...epoch, ...fast])).sort();
    this.cognitive.activeTagState.set({
      ...curState,
      pinnedTags: pinned,
      epochTags: epoch,
      fastTags: fast,
    });
    this.cognitive.activeFocus.update((focus) => ({
      primaryFocus: nextPrimary,
      relatedContext: (focus?.relatedContext || []).filter((t) => !nextPrimary.includes(t)),
      dormantLenses: focus?.dormantLenses || [],
    }));
  }

  private routeIncomingEvent(event: AppEvent): void {
    switch (event.type) {
      case 'chat_runtime_state': {
        this.applyServerRuntimeState(event);
        break;
      }

      case 'aside_started': {
        if (!this.isCurrentChat(event.spaceId, event.chatId)) {
          this.queuedAsidePrompts = [];
          break;
        }
        this.aside.onAsideStarted(event.asideBranch, event.forkPoint);
        this.loadSubGraph(event.asideBranch);
        if (this.queuedAsidePrompts.length > 0) {
          const pending = [...this.queuedAsidePrompts];
          this.queuedAsidePrompts = [];
          for (const item of pending) {
            this.submitAsidePrompt(item, event.asideBranch);
          }
        }
        break;
      }

      case 'aside_rejoined': {
        if (!this.isCurrentChat(event.spaceId, event.chatId)) {
          break;
        }
        if (event.digests.length > 0) {
          this.cognitive.upsertDigests(event.digests);
        }
        this.aside.completeRejoin({
          asideBranch: event.asideBranch,
          mode: event.mode,
          joinNodeId: event.joinNodeId,
          digestId: event.digests[0]?.id,
        });
        if (event.mode === 'splice') {
          this.loadInitialHistory();
        }
        break;
      }

      case 'digests_upserted': {
        if (!this.isCurrentChat(event.spaceId, event.chatId)) {
          break;
        }
        if (event.digests.length > 0) {
          this.cognitive.upsertDigests(event.digests);
        }
        break;
      }

      case 'sync_history': {
        this.graphStore.upsert(event.recentEvents);

        if (event.coordinate) {
          const historyIds = event.recentEvents.map((e) => e.id);
          const chatKey = `${event.coordinate.spaceId}:${event.coordinate.chatId}`;
          const isPaginatedAppend = this.pendingPaginationChatKey === chatKey;
          this.pendingPaginationChatKey = null;

          if (isPaginatedAppend) {
            this.graphStore.prependToProjection(
              event.coordinate,
              historyIds,
              event.hasMore
            );
            if (this.isCurrentChat(event.coordinate.spaceId, event.coordinate.chatId)) {
              this.aside.hydrateTopologyEvents(event.recentEvents);
            }
            if (this.timeline.isActiveView(event.coordinate)) {
              this.timeline.setHistoryMetadata(
                event.nextCursor,
                event.hasMore,
                event.coordinate.projectionId
              );
            }
          } else {
            this.graphStore.hydrateProjection(
              event.coordinate,
              historyIds,
              event.hasMore
            );

            const matchesChat = this.isCurrentChat(
              event.coordinate.spaceId,
              event.coordinate.chatId
            );
            const isPrimaryTrack = isPrimaryTrackProjection(event.coordinate.projectionId);

            if (
              matchesChat &&
              (isPrimaryTrack || this.timeline.isActiveView(event.coordinate))
            ) {
              this.hydratedChatKey.set(chatKey);
              this.hydrationStatusMessage.set('');
              this.timeline.setHistoryMetadata(
                event.nextCursor,
                event.hasMore,
                event.coordinate.projectionId || 'main'
              );
              const digestLimit = this.uiSettings.digestLimit();
              this.cognitive.activeFocus.set(event.focus);
              if (event.tagState) {
                this.cognitive.activeTagState.set(event.tagState);
                this.cognitive.tagWarmTurns.set(event.tagState.warmTurnsRemaining);
              } else {
                this.cognitive.activeTagState.set(null);
              }
              this.cognitive.activeDigests.set(event.digests);
              this.cognitive.hasMoreDigests.set(
                Object.keys(event.digests).length >= digestLimit
              );

              const openAsideBranch = this.aside.hydrateTopologyEvents(
                event.recentEvents,
                { restoreOpenAside: true }
              );
              if (openAsideBranch) {
                this.aside.restoreOpenAsideOnHydration(openAsideBranch);
                this.loadSubGraph(openAsideBranch);
              }

              void this.workspace.loadShortcuts({
                spaceId: event.coordinate.spaceId,
                chatId: event.coordinate.chatId,
              });
            }
          }
        }
        this.timeline.isLoadingHistory.set(false);
        break;
      }

      case 'sync_subgraph': {
        this.graphStore.upsert(event.events);

        if (event.coordinate) {
          const subGraphIds = event.events.map((e) => e.id);
          const existingIds =
            this.graphStore.projections().get(GraphStore.makeKey(event.coordinate)) || [];
          const mergedIds = isAsideProjection(event.coordinate.projectionId)
            ? [
                ...subGraphIds,
                ...existingIds.filter((id) => !subGraphIds.includes(id)),
              ]
            : subGraphIds;
          this.graphStore.resetProjection(event.coordinate, mergedIds, false);

          if (
            isAsideProjection(event.coordinate.projectionId) &&
            this.isCurrentChat(event.coordinate.spaceId, event.coordinate.chatId)
          ) {
            this.aside.markSubGraphLoaded(event.coordinate.projectionId);
            if (!this.aside.activeRuntimeBranches().has(event.coordinate.projectionId)) {
              const asideItems = this.aside.getAsideItemsForBranch(event.coordinate.projectionId);
              const tailAsideItem = asideItems[asideItems.length - 1];
              if (
                tailAsideItem?.type === 'model' &&
                (tailAsideItem.content.trim().length > 0 ||
                  Boolean(tailAsideItem.metadata?.['context_recipe_id']))
              ) {
                this.aside.isAsideTurnRunning.set(false);
                this.aside.asideActivityMessage.set('');
              }
            }
          }
        }
        break;
      }

      case 'streamed_graph_event': {
        const activeProj = this.timeline.activeProjectionId() || 'main';
        const projId = event.coordinate.projectionId || activeProj;
        const normalizedCoordinate: ProjectionCoordinate = {
          ...event.coordinate,
          projectionId: projId,
        };
        const isAsideEvent = isAsideProjection(projId);

        const existingNode = this.graphStore.nodes().get(event.event.id);
        const mergedEvent =
          event.event.type === 'model' &&
          !event.event.content &&
          existingNode?.type === 'model' &&
          existingNode.content
            ? { ...event.event, content: existingNode.content }
            : event.event;

        const hasCompletedModelContent =
          mergedEvent.type === 'model' &&
          (mergedEvent.content.length > 0 ||
            Boolean(mergedEvent.metadata?.['context_recipe_id']) ||
            mergedEvent.metadata?.['stream_interrupted'] === 'true');

        const isFailedOrInterruptedPrompt =
          mergedEvent.type === 'prompt' &&
          (mergedEvent.metadata?.['delivery_status'] === 'failed' ||
            mergedEvent.metadata?.['delivery_status'] === 'interrupted');

        if (this.cognitive.pendingPhaseGate() && projId === activeProj) {
          this.cognitive.pendingPhaseGate.set(null);
        }
        if (
          mergedEvent.type === 'flow_execution' &&
          (mergedEvent.status === 'COMPLETED' || mergedEvent.status === 'FAILED') &&
          this.cognitive.pendingEpicFinalResolution()?.epicFlowId === mergedEvent.flowId
        ) {
          this.cognitive.pendingEpicFinalResolution.set(null);
        }

        if (
          !isAsideEvent &&
          this.isCurrentChat(normalizedCoordinate.spaceId, normalizedCoordinate.chatId) &&
          (mergedEvent.type === 'branch_fork' || mergedEvent.type === 'branch_join')
        ) {
          this.aside.hydrateTopologyEvents([mergedEvent]);
        }

        if (
          isAsideEvent &&
          this.isCurrentChat(normalizedCoordinate.spaceId, normalizedCoordinate.chatId)
        ) {
          if (!this.aside.threads().has(projId)) {
            this.aside.onAsideStarted(
              projId,
              this.aside.forkPointId() || '',
              this.isMainTurnActive()
            );
          }

          const matchesActiveOrTrackedAside =
            this.aside.activeAsideBranch() === projId ||
            this.aside.expandedAsideBranch() === projId ||
            this.aside.threads().has(projId);

          if (
            matchesActiveOrTrackedAside &&
            (hasCompletedModelContent || isFailedOrInterruptedPrompt)
          ) {
            this.aside.isAsideTurnRunning.set(false);
            this.aside.asideActivityMessage.set('');
          }
        }

        if (
          !isAsideEvent &&
          this.isCurrentChat(normalizedCoordinate.spaceId, normalizedCoordinate.chatId) &&
          projId === activeProj
        ) {
          if (mergedEvent.type === 'flow_execution' && mergedEvent.status === 'RUNNING') {
            this.isMainTurnActive.set(true);
            if (!this.isMainAwaitingGate()) {
              this.isTurnRunning.set(true);
            }
            this.isDeepTurnEscalated.set(true);
          } else if (isFailedOrInterruptedPrompt) {
            this.markTurnIdle();
          } else if (
            mergedEvent.type === 'flow_execution' &&
            (mergedEvent.status === 'COMPLETED' || mergedEvent.status === 'FAILED')
          ) {
            this.markTurnIdle();
          } else if (
            hasCompletedModelContent &&
            (!this.isDeepTurnEscalated() ||
              (mergedEvent.content.trim().length > 0 && !this.findActiveRunningFlow()))
          ) {
            this.markTurnIdle();
          }
        }

        if (
          !isAsideEvent &&
          this.isCurrentChat(normalizedCoordinate.spaceId, normalizedCoordinate.chatId) &&
          projId === activeProj
        ) {
          this.applyStreamedTagReceipt(mergedEvent);
        }

        this.graphStore.upsert([mergedEvent]);
        this.graphStore.appendToProjection(normalizedCoordinate, [mergedEvent.id]);
        break;
      }

      case 'preview_context': {
        const hasFocus =
          event.context.focus.primaryFocus.length > 0 ||
          event.context.focus.relatedContext.length > 0 ||
          event.context.focus.dormantLenses.length > 0;
        if (event.context.stage !== ContextStage.WORKER || hasFocus) {
          this.cognitive.activeFocus.set(event.context.focus);
        }
        this.cognitive.activeWorkbench.set(event.context.fileContexts);

        const injectedPaths = event.context.fileContexts
          .filter((f) => f.level === 'injected')
          .map((f) => f.path);

        if (event.context.stage === ContextStage.WORKER) {
          this.isDeepTurnEscalated.set(true);
          const runningFlow = this.findActiveRunningFlow('flow-');
          const extractedInstructions = extractWorkerInstructionsFromPreview(
            event.context,
            runningFlow
          );
          this.baselineWorkerInstructions = { ...extractedInstructions };

          if (!this.cognitive.autoApproveContext()) {
            const supportsChallenge = this.workspace.supportsChallenge();
            const defaultRetention =
              this.workspace.spaceSettings().challengeRetention ||
              this.workspace.defaultChallengeRetention() ||
              '';
            this.cognitive.setFlowStagePlan(
              createDefaultFlowStagePlanConfig({
                retainedFilePaths: injectedPaths,
                branchInstructions: extractedInstructions,
                supportsChallenge,
                defaultChallengeRetention: defaultRetention,
              })
            );
          }
        }

        if (this.cognitive.autoApproveContext()) {
          const historyIndices = event.context.recentHistory.map((_, i) => i);
          this.submitContextApproval(true, injectedPaths, historyIndices);
        } else {
          this.pauseTurnAtHumanGate();
          this.cognitive.pendingContextReview.set(event.context);
        }
        break;
      }

      case 'chat_stream': {
        if (!event.text) {
          break;
        }

        const targetCoord = this.resolveChatStreamCoordinate(event.nodeId, event.coordinate);
        if (
          event.coordinate &&
          event.coordinate.spaceId &&
          event.coordinate.chatId &&
          !this.isCurrentChat(event.coordinate.spaceId, event.coordinate.chatId)
        ) {
          break;
        }

        const isAsideStream = isAsideProjection(targetCoord?.projectionId);
        const existing = this.graphStore.nodes().get(event.nodeId);
        if (existing) {
          this.graphStore.nodes.update((map) => {
            const next = new Map(map);
            const cur = next.get(event.nodeId);
            if (cur) {
              next.set(event.nodeId, {
                ...cur,
                content: (cur.content || '') + event.text,
              });
            }
            return next;
          });
        } else {
          this.graphStore.upsert([
            {
              id: event.nodeId,
              type: 'model',
              timestamp: Temporal.Now.instant(),
              tombstoned: false,
              tags: [],
              metadata: {},
              edges: {},
              content: event.text,
            },
          ]);
          if (targetCoord) {
            this.graphStore.appendToProjection(targetCoord, [event.nodeId]);
          }
        }

        if (isAsideStream) {
          this.aside.asideActivityMessage.set('');
        } else {
          this.isMainTurnActive.set(true);
          this.isMainAwaitingGate.set(false);
          this.isTurnRunning.set(true);
          this.turnActivityMessage.set('');
        }
        break;
      }

      case 'telemetry_event': {
        if (event.channel === 'aside') {
          if (
            event.eventType === 'turn_cancelled' ||
            isTurnTerminalTelemetry(event.eventType)
          ) {
            this.aside.markAsideIdle();
          } else if (event.eventType === 'error') {
            this.aside.markAsideIdle();
            this.aside.asideError.set(event.message || 'Aside error');
          } else if (this.aside.isAsideTurnRunning() && event.message) {
            this.aside.asideActivityMessage.set(event.message);
          }
          break;
        }

        if (
          event.channel === 'system' &&
          (event.eventType === 'session_hydrating' ||
            event.eventType === 'session_recovering_flow')
        ) {
          this.hydrationStatusMessage.set(event.message || 'Hydrating chat history...');
          this.flow.processTelemetry(event);
          break;
        }

        this.flow.processTelemetry(event);
        if (
          event.payload?.type === 'escalation' ||
          event.payload?.type === 'flow' ||
          event.payload?.type === 'agent'
        ) {
          this.isDeepTurnEscalated.set(true);
        }

        if (
          event.eventType === 'turn_cancelled' ||
          isTurnTerminalTelemetry(event.eventType)
        ) {
          this.markTurnIdle();
        } else if (
          event.eventType === 'flow_complete' &&
          !this.findActiveRunningFlow()
        ) {
          this.markTurnIdle();
        } else if (
          (event.channel === 'system' || event.channel === 'manager') &&
          event.eventType === 'error'
        ) {
          this.markTurnIdle();
        } else if (
          this.isMainTurnActive() &&
          event.channel === 'manager' &&
          event.message &&
          !event.message.startsWith('Raw propose_change payload:')
        ) {
          this.turnActivityMessage.set(event.message);
        }
        if (event.payload?.type === 'transition') {
          void this.workspace.loadShortcuts({
            thinkState: event.payload.targetThinkState,
          });
        }
        break;
      }

      case 'request_strategy':
        this.handleRequestStrategyGate(
          event.active,
          Boolean(event.canChallenge),
          Boolean(event.canMerge)
        );
        break;

      case 'request_review':
        this.pauseTurnAtHumanGate();
        this.cognitive.pendingReview.set({
          branch: event.branch,
          prompt: event.prompt,
          candidates: event.candidates,
        });
        break;

      case 'request_scaffold': {
        this.pauseTurnAtHumanGate();
        const { type: _ignoredType, ...scaffoldRequest } = event;
        this.cognitive.pendingScaffold.set(scaffoldRequest);
        break;
      }

      case 'request_phase_gate':
        this.pauseTurnAtHumanGate();
        this.cognitive.pendingPhaseGate.set(event.gate);
        break;

      case 'request_plan_review':
        this.pauseTurnAtHumanGate();
        this.cognitive.pendingPlanReview.set(event.review);
        break;

      case 'request_model_fallback':
        this.pauseTurnAtHumanGate();
        this.cognitive.pendingModelFallback.set(event.request);
        break;

      case 'request_flow_recovery':
        this.pauseTurnAtHumanGate();
        this.cognitive.pendingFlowRecovery.set(event.request);
        break;
    }
  }
}