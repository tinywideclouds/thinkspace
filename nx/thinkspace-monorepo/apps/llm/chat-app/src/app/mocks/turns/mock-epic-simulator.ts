import {
  DelegationStrategy,
  EpicGraphPlan,
  EpicGraphPlanSchema,
  FanInMode as ProtoFanInMode,
  FlowStatus,
  GraphEventSchema,
  MessageType,
  PhaseGateAction,
  PhaseGateDecision,
  PlanReviewDecision,
  WorkPackageStatus,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import { create, fromJson, JsonValue, toJson } from '@bufbuild/protobuf';
import { normalizeRelativePath } from '@org/core-file-utils';
import { scheduleKahnWaves } from '@org/core-ui-graph';

const PROTO_PARSE_OPTS = { ignoreUnknownFields: true } as const;

export interface MockEpicHost {
  emit(event: WSEvent): void;
  getActiveCoord(): { spaceId: string; chatId: string };
  getAutoContinueSeconds(): number;
  getSupportsChallenge?(): boolean;
  upsertSubgraphEvent(graphId: string, eventJson: Record<string, unknown>): void;
  setSubgraph(graphId: string, eventsJson: JsonValue[]): void;
  appendCompletedMainEvent(eventJson: JsonValue): void;
  awaitClientAction<T>(actionCase: string): Promise<T>;
  nowIso(): string;
}

interface ActivePhaseGateLease {
  phaseIndex: number;
  totalPackages: number;
  completedPackages: number;
  completedPackageIds: string[];
  nextPackageIds: string[];
  prompt: string;
  summaryNodeId: string;
  remainingSeconds: number;
  paused: boolean;
  resolve: (decision: { action: PhaseGateAction; guidance: string }) => void;
}

interface PendingEpicFinalContext {
  spaceId: string;
  chatId: string;
  epicFlowId: string;
  flowEventId: string;
  parentId: string;
  stagingBranch: string;
  plan: EpicGraphPlan;
}

export class MockEpicSimulator {
  private activePhaseGate: ActivePhaseGateLease | null = null;
  private pendingFinalContext: PendingEpicFinalContext | null = null;

  constructor(private readonly host: MockEpicHost) {}

  public handlePausePhaseGate(paused: boolean): boolean {
    if (!this.activePhaseGate) {
      return false;
    }
    this.activePhaseGate.paused = paused;
    this.emitPhaseGateState(this.activePhaseGate);
    return true;
  }

  public handlePhaseGateDecision(decision: PhaseGateDecision): boolean {
    if (!this.activePhaseGate) {
      return false;
    }
    const gate = this.activePhaseGate;
    this.activePhaseGate = null;
    gate.resolve({
      action: decision.action,
      guidance: decision.guidance || '',
    });
    return true;
  }

  public handleSteerFromPrompt(text: string, additionalContext?: string): boolean {
    if (!this.activePhaseGate) {
      return false;
    }
    const steerText = [text.trim(), (additionalContext || '').trim()]
      .filter(Boolean)
      .join('\n\n');
    const gate = this.activePhaseGate;
    this.activePhaseGate = null;
    gate.resolve({
      action: PhaseGateAction.STEER,
      guidance: steerText,
    });
    return true;
  }

  public handleFinalResolution(actionCase: string, rawPayload: unknown): boolean {
    if (!this.pendingFinalContext) {
      return false;
    }
    const ctx = this.pendingFinalContext;
    this.pendingFinalContext = null;

    const payloadRec = (rawPayload ?? {}) as Record<string, unknown>;
    let action = String(payloadRec['action'] || '');
    if (!action && actionCase === 'selectStrategy') {
      const strat = Number(payloadRec['strategyId'] ?? 0);
      if (strat === DelegationStrategy.REFINE) action = 'auto_refine';
      else if (strat === DelegationStrategy.REVIEW) action = 'assisted_review';
      else if (strat === DelegationStrategy.CHALLENGE) action = 'adversarial_audit';
      else if (strat === DelegationStrategy.SKIP) action = 'cancel';
      else action = 'manual_review';
    }

    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'requestStrategy',
          value: { active: false, canChallenge: false },
        },
      })
    );

    const summary =
      action === 'cancel'
        ? `Left staged changes on \`${ctx.stagingBranch}\` without merging onto \`main\`.`
        : action === 'adversarial_audit'
          ? `Adversarial black-box suite passed on \`${ctx.stagingBranch}\` and squash-merged onto \`main\`.`
          : action === 'assisted_review'
            ? `Architect summarized all ${ctx.plan.packages.length} verified packages on \`${ctx.stagingBranch}\` and merged onto \`main\`.`
            : `Squash-merged \`${ctx.stagingBranch}\` (${ctx.plan.packages.length} verified packages) onto \`main\`.`;

    this.emitFlowCard({
      spaceId: ctx.spaceId,
      chatId: ctx.chatId,
      eventId: ctx.flowEventId,
      parentId: ctx.parentId,
      flowId: ctx.epicFlowId,
      task: ctx.plan.goal,
      status: FlowStatus.COMPLETED,
      summary,
      epicPlan: ctx.plan,
    });

    this.emitMainMessage(
      ctx.spaceId,
      ctx.chatId,
      `epic-final-${crypto.randomUUID().slice(0, 8)}`,
      MessageType.MODEL,
      `✅ **Guided Epic Complete:** ${summary}`,
      ['epic', 'architecture'],
      { parent_id: ctx.flowEventId }
    );
    return true;
  }

  public async playInteractiveGuidedEpic(
    promptText: string,
    epicKey: string,
    seedEpics?: Record<string, JsonValue>
  ): Promise<void> {
    const { spaceId, chatId } = this.host.getActiveCoord();
    const epicFlowId = `epic-${crypto.randomUUID().slice(0, 8)}`;
    const flowEventId = `epic-lifecycle-${crypto.randomUUID().slice(0, 8)}`;
    const userPromptId = `prompt-${crypto.randomUUID().slice(0, 8)}`;
    const architectNodeId = `mgr-${crypto.randomUUID().slice(0, 8)}`;
    const stagingBranch = `candidate/${epicFlowId}`;

    this.emitMainMessage(
      spaceId,
      chatId,
      userPromptId,
      MessageType.PROMPT,
      promptText,
      ['epic', 'architecture']
    );

    await this.delay(250);
    const seedPlan = this.loadSeedEpicPlan(epicKey, seedEpics);

    this.emitMainMessage(
      spaceId,
      chatId,
      architectNodeId,
      MessageType.MODEL,
      `Escalated to Architect — compiling a multi-phase Guided Epic blueprint on branch \`${stagingBranch}\` for: **${seedPlan.goal}**`,
      ['epic', 'architecture'],
      { parent_id: userPromptId }
    );

    await this.delay(250);
    this.emitFlowCard({
      spaceId,
      chatId,
      eventId: flowEventId,
      parentId: architectNodeId,
      flowId: epicFlowId,
      task: seedPlan.goal,
      status: FlowStatus.RUNNING,
      summary: 'Planner compiling dependency DAG and verifying file-disjoint waves...',
    });

    this.emitFlowLifecycleTelemetry(
      epicFlowId,
      'flow_start',
      'Preparing Guided Epic blueprint...',
      seedPlan.goal,
      seedPlan.packages.length
    );

    await this.delay(1100);

    let livePlan = create(EpicGraphPlanSchema, seedPlan);
    const fanInOverrides = new Map<number, ProtoFanInMode>();

    const planNodeId = `${epicFlowId}-planner`;
    this.host.upsertSubgraphEvent(epicFlowId, {
      id: planNodeId,
      timestamp: this.host.nowIso(),
      metadata: { agent_id: 'planner' },
      message: {
        type: 'MODEL',
        text: `Compiled ${livePlan.packages.length}-package dependency DAG for "${livePlan.goal}".`,
      },
    });

    this.emitFlowCard({
      spaceId,
      chatId,
      eventId: flowEventId,
      parentId: architectNodeId,
      flowId: epicFlowId,
      task: livePlan.goal,
      status: FlowStatus.RUNNING,
      summary: `Epic ready for approval (${livePlan.packages.length} work packages compiled). Click Edit Graph to inspect & tune.`,
      epicPlan: livePlan,
    });

    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'requestPlanReview',
          value: {
            plan: livePlan,
            prompt: `Review and tune the ${livePlan.packages.length}-package Guided Epic blueprint before Phase 1 launches.`,
          },
        },
      })
    );

    const reviewDecision =
      await this.host.awaitClientAction<PlanReviewDecision>('planReviewDecision');
    if (!reviewDecision.approved) {
      const reason = reviewDecision.reason || 'Cancelled at Blueprint Review';
      this.emitFlowCard({
        spaceId,
        chatId,
        eventId: flowEventId,
        parentId: architectNodeId,
        flowId: epicFlowId,
        task: livePlan.goal,
        status: FlowStatus.FAILED,
        summary: `Guided Epic cancelled: ${reason}`,
        epicPlan: livePlan,
      });
      return;
    }

    if (reviewDecision.tunedPlan && reviewDecision.tunedPlan.packages.length > 0) {
      livePlan = create(EpicGraphPlanSchema, reviewDecision.tunedPlan);
      if (reviewDecision.tunedPlan.phaseFanInModes) {
        for (const [k, v] of Object.entries(reviewDecision.tunedPlan.phaseFanInModes)) {
          if (v !== ProtoFanInMode.UNSPECIFIED) {
            fanInOverrides.set(Number(k), v);
          }
        }
      }
    }

    const schedule = scheduleKahnWaves(
      livePlan.packages.map((p) => ({
        id: p.id,
        dependsOn: p.dependsOn,
        resourceKeys: (p.targetFiles ?? []).map(normalizeRelativePath).filter(Boolean),
        exclusive: (p.agentCount ?? 1) > 1,
      }))
    );

    let lastSubgraphAnchor = planNodeId;
    let lastMilestoneNodeId = architectNodeId;
    let didSimulateWaveRework = false;
    let globalAgentSeq = 1;

    for (let wIdx = 0; wIdx < schedule.waves.length; wIdx++) {
      const wave = schedule.waves[wIdx];
      const waveNumber = wIdx + 1;
      const wavePkgIds = wave.nodes.map((n) => n.id);
      const fanInMode: ProtoFanInMode =
        fanInOverrides.get(wIdx) ??
        (livePlan.defaultFanInMode !== ProtoFanInMode.UNSPECIFIED
          ? livePlan.defaultFanInMode
          : ProtoFanInMode.TIMELINE_REVIEW);

      for (const pkg of livePlan.packages) {
        if (wavePkgIds.includes(pkg.id)) {
          pkg.status = WorkPackageStatus.RUNNING;
          pkg.attempt = (pkg.attempt || 0) + 1;
          this.emitAgentTelemetry({
            flowId: epicFlowId,
            agentId: pkg.id,
            agentIndex: globalAgentSeq++,
            type: 'agent_status',
            message:
              pkg.agentCount > 1
                ? `Spawning ${pkg.agentCount} competitive workers...`
                : 'Applying AST patches...',
            instruction: pkg.instruction,
            attempt: pkg.attempt,
          });
        }
      }

      this.emitFlowCard({
        spaceId,
        chatId,
        eventId: flowEventId,
        parentId: architectNodeId,
        flowId: epicFlowId,
        task: livePlan.goal,
        status: FlowStatus.RUNNING,
        summary: `Executing Phase ${waveNumber}/${schedule.waves.length} on \`${stagingBranch}\`: ${wavePkgIds.join(', ')}...`,
        epicPlan: livePlan,
      });

      await this.delay(950);

      for (const pkgId of wavePkgIds) {
        const pkg = livePlan.packages.find((p) => p.id === pkgId);
        if (!pkg) continue;
        this.emitAgentTelemetry({
          flowId: epicFlowId,
          agentId: pkg.id,
          agentIndex: 1,
          type: 'agent_status',
          message: 'Running go build && go test ./...',
          instruction: pkg.instruction,
          attempt: pkg.attempt,
        });
      }

      await this.delay(850);

      const waveOutcomeIds: string[] = [];
      const touchedFiles: string[] = [];
      for (const pkgId of wavePkgIds) {
        const pkg = livePlan.packages.find((p) => p.id === pkgId);
        if (!pkg) continue;

        if (pkg.agentCount > 1) {
          const childSubFlowId = `flow-${epicFlowId}-${pkg.id}`;
          pkg.subFlowId = childSubFlowId;
          this.seedCompetitiveSubFlowGraph(childSubFlowId, pkg.title, pkg.targetFiles);
        }

        const promptId = `${epicFlowId}-${pkg.id}-prompt-${pkg.attempt}`;
        const outId = `${epicFlowId}-${pkg.id}-out-${pkg.attempt}`;
        const candId = `cand-${pkg.id}-v${pkg.attempt}`;

        this.host.upsertSubgraphEvent(epicFlowId, {
          id: promptId,
          timestamp: this.host.nowIso(),
          metadata: { agent_id: pkg.id },
          edges: { parent_id: lastSubgraphAnchor },
          message: {
            type: 'PROMPT',
            text:
              pkg.agentCount > 1
                ? `[Competitive FanOut: ${pkg.agentCount} agents] ${pkg.instruction}`
                : pkg.instruction,
          },
        });

        this.host.upsertSubgraphEvent(epicFlowId, {
          id: outId,
          timestamp: this.host.nowIso(),
          metadata: { agent_id: pkg.id },
          edges: { parent_id: promptId },
          candidateResolution: {
            candidateId: candId,
            accepted: false,
            passed: true,
            verificationStatus: 'CANDIDATE_VERIFICATION_STATUS_VERIFIED',
            resolutionStatus: 'CANDIDATE_RESOLUTION_STATUS_PENDING',
            baseRef: stagingBranch,
            targetRef: `candidate/${candId}`,
            reason: '[VERIFY] go build ./... && go test ./...: OK',
            files: pkg.targetFiles.slice(0, 3).map((filePath) => {
              touchedFiles.push(filePath);
              return {
                path: filePath,
                status: 'FILE_CHANGE_STATUS_MODIFIED',
                additions: 18,
                deletions: 4,
              };
            }),
          },
        });

        pkg.candidateId = candId;
        waveOutcomeIds.push(outId);
      }

      if (!didSimulateWaveRework && wavePkgIds.length >= 2) {
        didSimulateWaveRework = true;
        const reworkTargetId = wavePkgIds[wavePkgIds.length - 1];
        const survivingIds = wavePkgIds.slice(0, -1);

        for (const pkg of livePlan.packages) {
          if (survivingIds.includes(pkg.id)) {
            pkg.status = WorkPackageStatus.COMPLETED;
            this.emitAgentTelemetry({
              flowId: epicFlowId,
              agentId: pkg.id,
              agentIndex: 1,
              type: 'agent_complete',
              message: `Staged onto ${stagingBranch}`,
              instruction: pkg.instruction,
              attempt: pkg.attempt,
              candidateId: pkg.candidateId,
              passed: true,
            });
          } else if (pkg.id === reworkTargetId) {
            pkg.status = WorkPackageStatus.PENDING;
            pkg.recoveryGuidance =
              'wave_reviewer: Filter part.Thought chunks before appending text in GenerateContentStream.';
            this.emitAgentTelemetry({
              flowId: epicFlowId,
              agentId: pkg.id,
              agentIndex: 1,
              type: 'agent_error',
              message: 'Queued for targeted rework by wave_reviewer',
              instruction: pkg.instruction,
              attempt: pkg.attempt,
              passed: false,
            });
          }
        }

        const reviewNodeId = `${epicFlowId}-wave-review-${waveNumber}a`;
        const edgesMap: Record<string, string> = {};
        waveOutcomeIds.forEach((id, idx) => {
          edgesMap[`parent_${idx}`] = id;
        });
        this.host.upsertSubgraphEvent(epicFlowId, {
          id: reviewNodeId,
          timestamp: this.host.nowIso(),
          metadata: { agent_id: 'wave_reviewer' },
          edges: edgesMap,
          message: {
            type: 'MODEL',
            text: `adjudicate_wave: Staged ${survivingIds.join(', ')} onto ${stagingBranch}; queued ${reworkTargetId} for targeted rework.`,
          },
        });
        lastSubgraphAnchor = reviewNodeId;

        this.emitFlowCard({
          spaceId,
          chatId,
          eventId: flowEventId,
          parentId: architectNodeId,
          flowId: epicFlowId,
          task: livePlan.goal,
          status: FlowStatus.RUNNING,
          summary: `Wave ${waveNumber} Reviewer: Staged ${survivingIds.length} package(s); reworking ${reworkTargetId}...`,
          epicPlan: livePlan,
        });
        await this.delay(1400);

        const reworkPkg = livePlan.packages.find((p) => p.id === reworkTargetId);
        if (reworkPkg) {
          reworkPkg.status = WorkPackageStatus.RUNNING;
          reworkPkg.attempt = (reworkPkg.attempt || 1) + 1;
          this.emitAgentTelemetry({
            flowId: epicFlowId,
            agentId: reworkPkg.id,
            agentIndex: 1,
            type: 'agent_status',
            message: 'Applying wave_reviewer critique...',
            instruction: reworkPkg.instruction,
            attempt: reworkPkg.attempt,
          });

          this.emitFlowCard({
            spaceId,
            chatId,
            eventId: flowEventId,
            parentId: architectNodeId,
            flowId: epicFlowId,
            task: livePlan.goal,
            status: FlowStatus.RUNNING,
            summary: `Reworking ${reworkTargetId} (attempt ${reworkPkg.attempt})...`,
            epicPlan: livePlan,
          });
          await this.delay(1100);

          const retryOutId = `${epicFlowId}-${reworkPkg.id}-out-${reworkPkg.attempt}`;
          this.host.upsertSubgraphEvent(epicFlowId, {
            id: retryOutId,
            timestamp: this.host.nowIso(),
            metadata: { agent_id: reworkPkg.id },
            edges: { parent_id: reviewNodeId },
            candidateResolution: {
              candidateId: `cand-${reworkPkg.id}-v${reworkPkg.attempt}`,
              accepted: true,
              passed: true,
              verificationStatus: 'CANDIDATE_VERIFICATION_STATUS_VERIFIED',
              resolutionStatus: 'CANDIDATE_RESOLUTION_STATUS_ACCEPTED',
              baseRef: stagingBranch,
              targetRef: `proposal-cand-${reworkPkg.id}-v${reworkPkg.attempt}`,
              reason: `wave_reviewer verified rework and staged onto ${stagingBranch}.`,
              files: reworkPkg.targetFiles.slice(0, 2).map((filePath) => ({
                path: filePath,
                status: 'FILE_CHANGE_STATUS_MODIFIED',
                additions: 12,
                deletions: 2,
              })),
            },
          });
          lastSubgraphAnchor = retryOutId;
          reworkPkg.status = WorkPackageStatus.COMPLETED;
          reworkPkg.candidateId = `cand-${reworkPkg.id}-v${reworkPkg.attempt}`;
          this.emitAgentTelemetry({
            flowId: epicFlowId,
            agentId: reworkPkg.id,
            agentIndex: 1,
            type: 'agent_complete',
            message: `Rework verified & staged on ${stagingBranch}`,
            instruction: reworkPkg.instruction,
            attempt: reworkPkg.attempt,
            candidateId: reworkPkg.candidateId,
            passed: true,
          });
        }
      } else {
        const reviewNodeId = `${epicFlowId}-wave-review-${waveNumber}`;
        const edgesMap: Record<string, string> = {};
        waveOutcomeIds.forEach((id, idx) => {
          edgesMap[`parent_${idx}`] = id;
        });
        this.host.upsertSubgraphEvent(epicFlowId, {
          id: reviewNodeId,
          timestamp: this.host.nowIso(),
          metadata: { agent_id: 'wave_reviewer' },
          edges: edgesMap,
          candidateResolution: {
            candidateId: `cand-wave-${waveNumber}-merged`,
            accepted: true,
            passed: true,
            verificationStatus: 'CANDIDATE_VERIFICATION_STATUS_VERIFIED',
            resolutionStatus: 'CANDIDATE_RESOLUTION_STATUS_ACCEPTED',
            baseRef: stagingBranch,
            targetRef: `proposal-cand-wave-${waveNumber}-merged`,
            reason: `adjudicate_wave: Wave ${waveNumber} verified & staged onto ${stagingBranch}.`,
            files: [],
          },
        });
        lastSubgraphAnchor = reviewNodeId;

        for (const pkg of livePlan.packages) {
          if (wavePkgIds.includes(pkg.id)) {
            pkg.status = WorkPackageStatus.COMPLETED;
            this.emitAgentTelemetry({
              flowId: epicFlowId,
              agentId: pkg.id,
              agentIndex: 1,
              type: 'agent_complete',
              message: `Verified & staged on ${stagingBranch}`,
              instruction: pkg.instruction,
              attempt: pkg.attempt,
              candidateId: pkg.candidateId,
              passed: true,
            });
          }
        }
      }

      const completedCount = livePlan.packages.filter(
        (p) => p.status === WorkPackageStatus.COMPLETED
      ).length;
      const nextWave = schedule.waves[wIdx + 1];
      const nextIds = nextWave ? nextWave.nodes.map((n) => n.id) : [];

      this.emitFlowCard({
        spaceId,
        chatId,
        eventId: flowEventId,
        parentId: architectNodeId,
        flowId: epicFlowId,
        task: livePlan.goal,
        status: FlowStatus.RUNNING,
        summary: `Phase ${waveNumber} staged on \`${stagingBranch}\` (${completedCount}/${livePlan.packages.length} packages complete).`,
        epicPlan: livePlan,
      });

      const milestoneId = `milestone-${epicFlowId}-${waveNumber}`;
      if (fanInMode === ProtoFanInMode.TIMELINE_REVIEW) {
        const milestoneText =
          nextIds.length > 0
            ? `### Phase ${waveNumber} Verified on \`${stagingBranch}\`\nStaged **${wavePkgIds.join('**, **')}** (${completedCount}/${livePlan.packages.length} packages). Up next in Phase ${waveNumber + 1}: \`${nextIds.join('`, `')}\`.`
            : `### Final Phase ${waveNumber} Verified on \`${stagingBranch}\`\nStaged **${wavePkgIds.join('**, **')}**. All ${livePlan.packages.length} packages are ready for final resolution.`;

        this.emitMainMessage(
          spaceId,
          chatId,
          milestoneId,
          MessageType.MODEL,
          milestoneText,
          ['epic'],
          { parent_id: lastMilestoneNodeId }
        );
        lastMilestoneNodeId = milestoneId;
      } else if (fanInMode === ProtoFanInMode.BRIEF_RECEIPT) {
        const filesNote =
          touchedFiles.length > 0 ? ` (${touchedFiles.slice(0, 3).join(', ')})` : '';
        this.emitMainMessage(
          spaceId,
          chatId,
          milestoneId,
          MessageType.SYSTEM,
          `Phase ${waveNumber} receipt: staged ${wavePkgIds.join(', ')}${filesNote} onto ${stagingBranch}.`,
          ['epic'],
          { parent_id: lastMilestoneNodeId }
        );
        lastMilestoneNodeId = milestoneId;
      }

      if (nextIds.length > 0) {
        const autoSec = this.host.getAutoContinueSeconds();
        const gateDecision = await new Promise<{ action: PhaseGateAction; guidance: string }>(
          (resolve) => {
            const gateObj: ActivePhaseGateLease = {
              phaseIndex: waveNumber,
              totalPackages: livePlan.packages.length,
              completedPackages: completedCount,
              completedPackageIds: wavePkgIds,
              nextPackageIds: nextIds,
              prompt: `Phase ${waveNumber} staged on ${stagingBranch}. Next up: ${nextIds.join(', ')}.`,
              summaryNodeId: milestoneId,
              remainingSeconds: autoSec,
              paused: autoSec === 0,
              resolve,
            };
            this.activePhaseGate = gateObj;
            this.emitPhaseGateState(gateObj);
          }
        );

        if (gateDecision.action === PhaseGateAction.STOP) {
          this.emitFlowCard({
            spaceId,
            chatId,
            eventId: flowEventId,
            parentId: architectNodeId,
            flowId: epicFlowId,
            task: livePlan.goal,
            status: FlowStatus.COMPLETED,
            summary: `Guided Epic stopped after phase ${waveNumber} on \`${stagingBranch}\` (${completedCount}/${livePlan.packages.length} package(s) staged; \`main\` untouched).`,
            epicPlan: livePlan,
          });
          return;
        }

        if (gateDecision.action === PhaseGateAction.STEER && gateDecision.guidance.trim()) {
          const steerNodeId = `steer-${crypto.randomUUID().slice(0, 8)}`;
          this.emitMainMessage(
            spaceId,
            chatId,
            steerNodeId,
            MessageType.PROMPT,
            gateDecision.guidance.trim(),
            ['epic'],
            { parent_id: milestoneId }
          );
          lastMilestoneNodeId = steerNodeId;
          for (const pkg of livePlan.packages) {
            if (nextIds.includes(pkg.id)) {
              pkg.recoveryGuidance = `User steering: ${gateDecision.guidance.trim()}`;
            }
          }
        }
      }
    }

    this.emitFlowLifecycleTelemetry(
      epicFlowId,
      'flow_complete',
      `Guided Epic staged on ${stagingBranch}; awaiting final resolution.`,
      '',
      livePlan.packages.length
    );

    const readySummary = `All waves verified on \`${stagingBranch}\` — awaiting final resolution.`;
    this.emitFlowCard({
      spaceId,
      chatId,
      eventId: flowEventId,
      parentId: architectNodeId,
      flowId: epicFlowId,
      task: livePlan.goal,
      status: FlowStatus.RUNNING,
      summary: readySummary,
      epicPlan: livePlan,
    });

    this.pendingFinalContext = {
      spaceId,
      chatId,
      epicFlowId,
      flowEventId,
      parentId: architectNodeId,
      stagingBranch,
      plan: livePlan,
    };

    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'requestStrategy',
          value: {
            active: true,
            canChallenge: this.host.getSupportsChallenge?.() ?? true,
          },
        },
      })
    );

    this.host.appendCompletedMainEvent(
      toJson(
        GraphEventSchema,
        create(GraphEventSchema, {
          id: flowEventId,
          timestamp: this.host.nowIso(),
          tags: ['epic', 'architecture'],
          payload: {
            case: 'flowExecution',
            value: {
              flowId: epicFlowId,
              taskId: 'epic-0017',
              task: livePlan.goal,
              status: FlowStatus.COMPLETED,
              summary: readySummary,
              epicPlan: livePlan,
            },
          },
        })
      )
    );
  }

  private delay(ms: number): Promise<void> {
    return new Promise((resolve) => setTimeout(resolve, ms));
  }

  private loadSeedEpicPlan(
    epicKey: string,
    seedEpics?: Record<string, JsonValue>
  ): EpicGraphPlan {
    const raw =
      seedEpics?.[epicKey] ??
      seedEpics?.['epic_0017'] ?? {
        goal: 'Guided Epic Refactoring Plan',
        invariants: 'Keep contracts in early waves and disjoint target_files per wave.',
        packages: [
          {
            id: 'wp-1',
            title: 'Core Domain Contracts',
            instruction: 'Extract pure domain contracts and unit tests.',
            dependsOn: [],
            targetFiles: ['internal/thinkstate/config.go'],
            agentCount: 1,
            requireGate: true,
            status: 'WORK_PACKAGE_STATUS_PENDING',
          },
          {
            id: 'wp-2',
            title: 'Adapter & Facade Wiring',
            instruction: 'Wire adapters onto the new contracts.',
            dependsOn: ['wp-1'],
            targetFiles: ['internal/llm/gemini/adapter.go'],
            agentCount: 1,
            requireGate: false,
            status: 'WORK_PACKAGE_STATUS_PENDING',
          },
        ],
      };

    return fromJson(EpicGraphPlanSchema, raw, PROTO_PARSE_OPTS);
  }

  private emitMainMessage(
    spaceId: string,
    chatId: string,
    nodeId: string,
    msgType: MessageType,
    text: string,
    tags: string[] = [],
    edges: Record<string, string> = {}
  ): void {
    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId,
            chatId,
            projectionId: 'main',
            event: {
              id: nodeId,
              timestamp: this.host.nowIso(),
              tags,
              edges,
              payload: { case: 'message', value: { type: msgType, text } },
            },
          },
        },
      })
    );
  }

  private emitFlowCard(params: {
    spaceId: string;
    chatId: string;
    eventId: string;
    parentId: string;
    flowId: string;
    task: string;
    status: FlowStatus;
    summary: string;
    error?: string;
    epicPlan?: EpicGraphPlan;
  }): void {
    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId: params.spaceId,
            chatId: params.chatId,
            projectionId: 'main',
            event: {
              id: params.eventId,
              timestamp: this.host.nowIso(),
              tags: ['epic', 'architecture'],
              edges: { parent_id: params.parentId },
              payload: {
                case: 'flowExecution',
                value: {
                  flowId: params.flowId,
                  taskId: 'epic-0017',
                  task: params.task,
                  status: params.status,
                  summary: params.summary,
                  error: params.error || '',
                  agents: [],
                  epicPlan: params.epicPlan,
                },
              },
            },
          },
        },
      })
    );
  }

  private emitPhaseGateState(gate: ActivePhaseGateLease): void {
    const autoContinueAt = gate.paused
      ? ''
      : Temporal.Now.instant().add({ seconds: gate.remainingSeconds }).toString();

    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'requestPhaseGate',
          value: {
            phaseIndex: gate.phaseIndex,
            totalPackages: gate.totalPackages,
            completedPackages: gate.completedPackages,
            completedPackageIds: gate.completedPackageIds,
            nextPackageIds: gate.nextPackageIds,
            prompt: gate.prompt,
            summaryNodeId: gate.summaryNodeId,
            autoContinueAt,
            remainingSeconds: gate.remainingSeconds,
            paused: gate.paused,
          },
        },
      })
    );
  }

  private emitFlowLifecycleTelemetry(
    flowId: string,
    type: 'flow_start' | 'flow_complete',
    message: string,
    summary: string,
    agentCount: number
  ): void {
    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'telemetryEvent',
          value: {
            channel: 'manager',
            event: {
              id: crypto.randomUUID(),
              type,
              timestamp: this.host.nowIso(),
              message,
              summary,
              payload: {
                case: 'flowPayload',
                value: { flowId, taskId: 'epic-0017', agentCount },
              },
            },
          },
        },
      })
    );
  }

  private emitAgentTelemetry(params: {
    flowId: string;
    agentId: string;
    agentIndex: number;
    type: 'agent_status' | 'agent_complete' | 'agent_error';
    message: string;
    instruction: string;
    attempt: number;
    candidateId?: string;
    passed?: boolean;
    trace?: string;
  }): void {
    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'telemetryEvent',
          value: {
            channel: params.agentId,
            event: {
              id: crypto.randomUUID(),
              type: params.type,
              timestamp: this.host.nowIso(),
              message: params.message,
              summary: '',
              payload: {
                case: 'agentPayload',
                value: {
                  flowId: params.flowId,
                  agentId: params.agentId,
                  agentIndex: params.agentIndex,
                  instruction: params.instruction,
                  attempt: params.attempt,
                  trace: params.trace || '',
                  candidateId: params.candidateId || '',
                  passed: Boolean(params.passed),
                },
              },
            },
          },
        },
      })
    );
  }

  private seedCompetitiveSubFlowGraph(
    subFlowId: string,
    pkgTitle: string,
    files: string[]
  ): void {
    const rootId = `${subFlowId}-root`;
    const a1Id = `${subFlowId}-a1`;
    const a2Id = `${subFlowId}-a2`;
    const synthId = `${subFlowId}-synth`;

    this.host.setSubgraph(subFlowId, [
      {
        id: rootId,
        timestamp: this.host.nowIso(),
        metadata: { agent_id: 'manager' },
        message: { type: 'SYSTEM', text: `Competitive FanOut for "${pkgTitle}"` },
      },
      {
        id: a1Id,
        timestamp: this.host.nowIso(),
        metadata: { agent_id: 'approach-1' },
        edges: { parent_id: rootId },
        candidateResolution: {
          candidateId: `cand-${subFlowId}-1`,
          accepted: false,
          passed: true,
          verificationStatus: 'CANDIDATE_VERIFICATION_STATUS_VERIFIED',
          resolutionStatus: 'CANDIDATE_RESOLUTION_STATUS_SUPERSEDED',
          baseRef: 'main',
          targetRef: `candidate/cand-${subFlowId}-1`,
          reason: '[VERIFY] go test ./...: OK',
          files: files.slice(0, 2).map((filePath) => ({
            path: filePath,
            status: 'FILE_CHANGE_STATUS_MODIFIED',
            additions: 22,
            deletions: 3,
          })),
        },
      },
      {
        id: a2Id,
        timestamp: this.host.nowIso(),
        metadata: { agent_id: 'approach-2' },
        edges: { parent_id: rootId },
        candidateResolution: {
          candidateId: `cand-${subFlowId}-2`,
          accepted: false,
          passed: true,
          verificationStatus: 'CANDIDATE_VERIFICATION_STATUS_VERIFIED',
          resolutionStatus: 'CANDIDATE_RESOLUTION_STATUS_SUPERSEDED',
          baseRef: 'main',
          targetRef: `candidate/cand-${subFlowId}-2`,
          reason: '[VERIFY] go test ./...: OK',
          files: files.slice(0, 2).map((filePath) => ({
            path: filePath,
            status: 'FILE_CHANGE_STATUS_MODIFIED',
            additions: 19,
            deletions: 4,
          })),
        },
      },
      {
        id: synthId,
        timestamp: this.host.nowIso(),
        metadata: { agent_id: 'synthesis' },
        edges: { parent_0: a1Id, parent_1: a2Id },
        candidateResolution: {
          candidateId: `cand-${subFlowId}-synth`,
          accepted: true,
          passed: true,
          verificationStatus: 'CANDIDATE_VERIFICATION_STATUS_VERIFIED',
          resolutionStatus: 'CANDIDATE_RESOLUTION_STATUS_ACCEPTED',
          baseRef: 'main',
          targetRef: `proposal-cand-${subFlowId}-synth`,
          reason: 'Zero-token adopt_files synthesis verified and merged.',
          files: files.slice(0, 3).map((filePath) => ({
            path: filePath,
            status: 'FILE_CHANGE_STATUS_MODIFIED',
            additions: 24,
            deletions: 4,
          })),
        },
      },
    ]);
  }
}