import { Injectable, Signal, inject } from '@angular/core';
import { Observable } from 'rxjs';
import { filter, map } from 'rxjs/operators';
import { TransportService } from '@org/llm-core-transport';
import {
  AppEvent,
  BranchJoinMode,
  DelegationStrategy,
  EpicGraphPlan,
  FlowRecoveryDecision,
  ModelFallbackAction,
  ModelFallbackScope,
  PhaseGateAction,
  RetryTurnOptions,
  ScaffoldDecisionInput,
  StartAsideOptions,
  SubmitAsidePromptOptions,
  SubmitPromptOptions,
} from '@org/llm-domain-chat';
import { ChallengeRetention } from '@org/llm-domain-thinkspace';
import { ChatWsFacade } from '@org/llm-facade-chat';

@Injectable({ providedIn: 'root' })
export class ChatSocketService {
  private transport = inject(TransportService);

  public readonly connected: Signal<boolean> = this.transport.connected;

  public connect(url: string): Observable<AppEvent> {
    return this.transport.connect(url).pipe(
      map((protoEvent) => ChatWsFacade.toDomain(protoEvent)),
      filter((domainEvent): domainEvent is AppEvent => domainEvent !== null)
    );
  }

  public disconnect(): void {
    this.transport.disconnect();
  }

  public submitPrompt(
    text: string,
    spaceId: string,
    chatId: string,
    options?: SubmitPromptOptions
  ): void {
    this.transport.send(ChatWsFacade.createSubmitPrompt(text, spaceId, chatId, options));
  }

  public startAside(spaceId: string, chatId: string, options?: StartAsideOptions): void {
    this.transport.send(ChatWsFacade.createStartAside(spaceId, chatId, options));
  }

  public submitAsidePrompt(
    spaceId: string,
    chatId: string,
    asideBranch: string,
    text: string,
    options?: SubmitAsidePromptOptions
  ): void {
    this.transport.send(
      ChatWsFacade.createSubmitAsidePrompt(spaceId, chatId, asideBranch, text, options)
    );
  }

  public rejoinAside(
    spaceId: string,
    chatId: string,
    asideBranch: string,
    mode: BranchJoinMode = 'splice'
  ): void {
    this.transport.send(ChatWsFacade.createRejoinAside(spaceId, chatId, asideBranch, mode));
  }

  public cancelAsideTurn(spaceId: string, chatId: string, asideBranch = ''): void {
    this.transport.send(ChatWsFacade.createCancelAsideTurn(spaceId, chatId, asideBranch));
  }

  public parkAside(spaceId: string, chatId: string, asideBranch: string): void {
    this.transport.send(ChatWsFacade.createParkAside(spaceId, chatId, asideBranch));
  }

  public retryTurn(
    spaceId: string,
    chatId: string,
    targetEventId: string,
    options?: RetryTurnOptions
  ): void {
    this.transport.send(ChatWsFacade.createRetryTurn(spaceId, chatId, targetEventId, options));
  }

  public cancelTurn(spaceId: string, chatId: string): void {
    this.transport.send(ChatWsFacade.createCancelTurn(spaceId, chatId));
  }

  public loadHistory(
    spaceId: string,
    chatId: string,
    cursor: string,
    limit: number,
    digestLimit = 0
  ): void {
    this.transport.send(
      ChatWsFacade.createLoadHistory(spaceId, chatId, cursor, limit, digestLimit)
    );
  }

  public loadSubGraph(spaceId: string, chatId: string, graphId: string): void {
    this.transport.send(ChatWsFacade.createLoadSubGraph(spaceId, chatId, graphId));
  }

  public approveContext(
    approved: boolean,
    retainedFilePaths: string[] = [],
    retainedHistoryIndices: number[] = [],
    branchInstructions: Record<string, string> = {},
    retainedDigestIndices?: number[]
  ): void {
    this.transport.send(
      ChatWsFacade.createApproveContext(
        approved,
        retainedFilePaths,
        retainedHistoryIndices,
        branchInstructions,
        retainedDigestIndices
      )
    );
  }

  public selectStrategy(
    strategy: DelegationStrategy,
    autoAccept = false,
    challengeRetention: ChallengeRetention | '' = ''
  ): void {
    this.transport.send(
      ChatWsFacade.createSelectStrategy(strategy, autoAccept, challengeRetention)
    );
  }

  public submitReviewDecision(
    branch: string,
    accepted: boolean,
    reason = '',
    selectedBranches: string[] = []
  ): void {
    this.transport.send(
      ChatWsFacade.createReviewDecision(branch, accepted, reason, selectedBranches)
    );
  }

  public submitScaffoldDecision(decision: ScaffoldDecisionInput): void {
    this.transport.send(ChatWsFacade.createScaffoldDecision(decision));
  }

  public submitPhaseGateDecision(action: PhaseGateAction, guidance = ''): void {
    this.transport.send(ChatWsFacade.createPhaseGateDecision(action, guidance));
  }

  public pausePhaseGate(paused: boolean): void {
    this.transport.send(ChatWsFacade.createPausePhaseGate(paused));
  }

  public submitPlanReviewDecision(
    approved: boolean,
    tunedPlan?: EpicGraphPlan,
    reason = ''
  ): void {
    this.transport.send(ChatWsFacade.createPlanReviewDecision(approved, tunedPlan, reason));
  }

  public submitModelFallbackDecision(
    action: ModelFallbackAction,
    scope: ModelFallbackScope | '' = ''
  ): void {
    this.transport.send(ChatWsFacade.createModelFallbackDecision(action, scope));
  }

  public submitFlowRecoveryDecision(decision: FlowRecoveryDecision): void {
    this.transport.send(ChatWsFacade.createFlowRecoveryDecision(decision));
  }

  public forkChat(spaceId: string, chatId: string, targetEventId: string): void {
    this.transport.send(ChatWsFacade.createForkChat(spaceId, chatId, targetEventId));
  }

  public inlineEdit(
    spaceId: string,
    chatId: string,
    targetEventId: string,
    newText: string
  ): void {
    this.transport.send(ChatWsFacade.createInlineEdit(spaceId, chatId, targetEventId, newText));
  }

  public switchBranch(spaceId: string, chatId: string, targetBranch: string): void {
    this.transport.send(ChatWsFacade.createSwitchBranch(spaceId, chatId, targetBranch));
  }
}