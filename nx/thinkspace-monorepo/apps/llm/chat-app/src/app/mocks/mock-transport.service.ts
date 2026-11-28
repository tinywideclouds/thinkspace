import { Injectable, inject } from '@angular/core';
import { Observable, Subject } from 'rxjs';
import {
  AttentionFocus,
  DigestMeta,
  EpicGraphPlan,
  EpicGraphPlanSchema,
  EscalationFlow,
  GraphEventSchema,
  PhaseGateAction,
  PhaseGateDecision,
  PlanReviewDecision,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import { create, fromJson, JsonValue, toJson } from '@bufbuild/protobuf';
import { ThinkspaceStateService, UiSettingsService } from '@org/llm-state-chat';
import { scheduleKahnWaves } from '@org/llm-ui-graph';
import { LoggerService } from '@org/core-logger';
import rawMockGraph from './mock-graph.json';

export interface MockScenarioStep {
  offsetMs: number;
  payload?: JsonValue;
  latencyMs?: number;
  awaitAction?: string;
  uiSettings?: {
    pagination: {
      size: number;
      prefetchIndex: number;
    };
  };
}

export interface MockGraphData {
  events: JsonValue[];
  digests: Record<string, DigestMeta>;
  focus: AttentionFocus;
  scenarios: Record<string, MockScenarioStep[]>;
  files: Record<string, string>;
  diffs?: Record<string, string>;
  subgraphs: Record<string, JsonValue[]>;
  epics?: Record<string, JsonValue>;
}

const mockGraph = rawMockGraph as unknown as MockGraphData;
const PROTO_PARSE_OPTS = { ignoreUnknownFields: true } as const;

interface MockActivePhaseGate {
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

@Injectable({ providedIn: 'root' })
export class MockTransportService {
  private logger = inject(LoggerService);
  private inbound$ = new Subject<WSEvent>();
  private allEvents: JsonValue[] = [...mockGraph.events];
  private dynamicSubgraphs = new Map<string, JsonValue[]>();
  private uiSettings = inject(UiSettingsService);
  private workspaceState = inject(ThinkspaceStateService);
  private currentLatencyMs = 500;

  private pendingActionResolver: ((value: unknown) => void) | null = null;
  private expectedAction: string | null = null;
  private activeMockPhaseGate: MockActivePhaseGate | null = null;

  constructor() {
    this.validateMockGraph();
  }

  private validateMockGraph(): void {
    let hasErrors = false;
    this.logger.info('MockTransport', 'Validating mock-graph.json structure...');

    this.allEvents.forEach((event, index) => {
      const ev = event as Record<string, unknown>;
      if (ev['type'] || (ev['payload'] && (ev['payload'] as Record<string, unknown>)['case'])) {
        this.logger.error(
          'MockTransport',
          `[Invalid History Event] Index ${index} (ID: ${ev['id']}): Uses legacy format. Expected standard Protobuf JSON.`
        );
        hasErrors = true;
      }
      if (ev['branchId']) {
        this.logger.error(
          'MockTransport',
          `[Invalid History Event] Index ${index} (ID: ${ev['id']}): Contains deprecated branchId field.`
        );
        hasErrors = true;
      }
    });

    for (const [scenarioName, steps] of Object.entries(mockGraph.scenarios)) {
      steps.forEach((step, index) => {
        if (step.payload) {
          const payload = step.payload as Record<string, unknown>;
          if (
            payload['case'] ||
            (payload['payload'] && (payload['payload'] as Record<string, unknown>)['case'])
          ) {
            this.logger.error(
              'MockTransport',
              `[Invalid Scenario Step] Scenario "${scenarioName}" Step ${index}: Uses legacy "case/value" format.`
            );
            hasErrors = true;
          }

          const streamed = payload['streamedGraphEvent'] as Record<string, unknown>;
          if (streamed?.['event'] && (streamed['event'] as Record<string, unknown>)['type']) {
            this.logger.error(
              'MockTransport',
              `[Invalid Scenario Step] Scenario "${scenarioName}" Step ${index}: Nested GraphEvent uses legacy format.`
            );
            hasErrors = true;
          }
          if (streamed?.['event'] && (streamed['event'] as Record<string, unknown>)['branchId']) {
            this.logger.error(
              'MockTransport',
              `[Invalid Scenario Step] Scenario "${scenarioName}" Step ${index}: Nested GraphEvent contains deprecated branchId.`
            );
            hasErrors = true;
          }
        }
      });
    }

    if (hasErrors) {
      this.logger.error(
        'MockTransport',
        'Mock graph validation failed! Run `npx nx run chat-app:generate-mock` after updating tools/scripts/llm/data.'
      );
    } else {
      this.logger.success('MockTransport', 'Mock graph is valid Protobuf JSON.');
    }
  }

  public connect(_url: string): Observable<WSEvent> {
    this.logger.info('MockTransport', '🔌 Connected. Send "/debug [name]" or "/guided" to trigger a scenario.');
    setTimeout(
      () => this.handleLoadHistory({ limit: this.uiSettings.pagination().size, cursor: '' }),
      150
    );
    return this.inbound$.asObservable();
  }

  public send(message: WSEvent): void {
    if (!message.payload || message.payload.case === undefined) return;

    const actionCase = message.payload.case;

    if (actionCase === 'pausePhaseGate' && this.activeMockPhaseGate) {
      const paused = message.payload.value.paused;
      this.activeMockPhaseGate.paused = paused;
      this.emitMockPhaseGateState(this.activeMockPhaseGate);
      return;
    }

    if (actionCase === 'phaseGateDecision' && this.activeMockPhaseGate) {
      const val = message.payload.value as PhaseGateDecision;
      const gate = this.activeMockPhaseGate;
      this.activeMockPhaseGate = null;
      gate.resolve({ action: val.action, guidance: val.guidance || '' });
      return;
    }

    if (this.pendingActionResolver && actionCase === this.expectedAction) {
      const resolver = this.pendingActionResolver;
      this.pendingActionResolver = null;
      this.expectedAction = null;
      resolver(message.payload.value);
      return;
    }

    if (actionCase === 'loadHistory') {
      this.showMockSnackbar(`📡 Pagination Triggered: Loading ${message.payload.value.limit} items`);
      this.handleLoadHistory(message.payload.value);
    } else if (actionCase === 'loadSubGraph') {
      this.showMockSnackbar(
        `🕸️ DAG Projection Triggered: Loading SubGraph ${message.payload.value.graphId}`
      );
      this.handleLoadSubGraph(message.payload.value);
    } else if (actionCase === 'submitPrompt') {
      const submitVal = message.payload.value;
      const text = submitVal.text.trim();

      if (this.activeMockPhaseGate) {
        const steerText = [text, (submitVal.additionalContext || '').trim()]
          .filter(Boolean)
          .join('\n\n');
        const gate = this.activeMockPhaseGate;
        this.activeMockPhaseGate = null;
        gate.resolve({ action: PhaseGateAction.STEER, guidance: steerText });
        return;
      }

      if (text.startsWith('/debug ') || text.startsWith('/d ')) {
        const scenarioName = text.replace('/d ', '').replace('/debug ', '').trim();
        if (scenarioName === 'guided-epic' || scenarioName === 'epic' || scenarioName === 'epic_0017') {
          void this.playInteractiveGuidedEpic(
            'Run Guided Epic refactor (epic_0017)',
            'guided/epic_0017'
          );
        } else {
          void this.playScenario(scenarioName);
        }
      } else if (
        text.startsWith('/guided') ||
        text.startsWith('/epic') ||
        submitVal.flowOverride === EscalationFlow.GUIDED_EPIC ||
        submitVal.flowOverride === EscalationFlow.EPIC
      ) {
        const displayPrompt = [
          text.replace(/^\/(guided|epic)\s*/i, '') || 'Execute Guided Epic plan',
          submitVal.additionalContext ? `\n\nAdditional Context:\n${submitVal.additionalContext}` : '',
        ].join('');
        void this.playInteractiveGuidedEpic(displayPrompt, 'guided/epic_0017');
      } else {
        this.handleFakeTurn(text);
      }
    }
  }

  public disconnect(): void {
    this.inbound$.complete();
  }

  private activeCoord() {
    return {
      spaceId: this.workspaceState.activeSpaceId() || 'project-alpha',
      chatId: this.workspaceState.activeChatId() || 'chat-1',
    };
  }

  private handleLoadHistory(payload: { cursor?: string; limit: number }): void {
    setTimeout(() => {
      let endIndex = this.allEvents.length;
      if (payload.cursor) {
        const cursorIdx = this.allEvents.findIndex(
          (e) => (e as Record<string, unknown>)['id'] === payload.cursor
        );
        if (cursorIdx !== -1) endIndex = cursorIdx;
      }

      const startIndex = Math.max(0, endIndex - payload.limit);
      const page = this.allEvents.slice(startIndex, endIndex);

      const hasMore = startIndex > 0;
      const nextCursor =
        page.length > 0
          ? ((page[0] as Record<string, unknown>)['id'] as string)
          : payload.cursor || '';

      const { spaceId, chatId } = this.activeCoord();

      try {
        const mappedEvents = page.map((e) => fromJson(GraphEventSchema, e, PROTO_PARSE_OPTS));

        this.inbound$.next(
          create(WSEventSchema, {
            payload: {
              case: 'syncHistory',
              value: {
                recentEvents: mappedEvents,
                digests: payload.cursor ? {} : mockGraph.digests,
                focus: payload.cursor ? undefined : mockGraph.focus,
                nextCursor,
                hasMore,
                spaceId,
                chatId,
                projectionId: 'main',
              },
            },
          })
        );
      } catch (err) {
        this.logger.error('MockTransport', 'FATAL: Failed to construct syncHistory payload!', err);
      }
    }, this.currentLatencyMs);
  }

  private handleLoadSubGraph(payload: { spaceId: string; chatId: string; graphId: string }): void {
    setTimeout(() => {
      const graphData =
        this.dynamicSubgraphs.get(payload.graphId) || mockGraph.subgraphs[payload.graphId] || [];

      try {
        const mappedEvents = graphData.map((e) => fromJson(GraphEventSchema, e, PROTO_PARSE_OPTS));

        this.inbound$.next(
          create(WSEventSchema, {
            payload: {
              case: 'syncSubGraph',
              value: {
                events: mappedEvents,
                spaceId: payload.spaceId,
                chatId: payload.chatId,
                projectionId: payload.graphId,
              },
            },
          })
        );
      } catch (err) {
        this.logger.error('MockTransport', 'FATAL: Failed to construct syncSubGraph payload!', err);
      }
    }, this.currentLatencyMs);
  }

  private delay(ms: number): Promise<void> {
    return new Promise((resolve) => setTimeout(resolve, ms));
  }

  private awaitClientAction<T>(actionCase: string): Promise<T> {
    this.logger.info('MockTransport', `⏸️ Waiting for client action: ${actionCase}`);
    return new Promise<T>((resolve) => {
      this.expectedAction = actionCase;
      this.pendingActionResolver = (val) => resolve(val as T);
    });
  }

  private emitMockPhaseGateState(gate: MockActivePhaseGate): void {
    const autoContinueAt = gate.paused
      ? ''
      : Temporal.Now.instant().add({ seconds: gate.remainingSeconds }).toString();

    this.inbound$.next(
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

  private appendSubgraphEvent(epicId: string, evJson: Record<string, unknown>): void {
    const { spaceId, chatId } = this.activeCoord();
    const list = this.dynamicSubgraphs.get(epicId) ?? [];
    const existingIdx = list.findIndex(
      (n) => (n as Record<string, unknown>)['id'] === evJson['id']
    );
    if (existingIdx >= 0) {
      list[existingIdx] = evJson as JsonValue;
    } else {
      list.push(evJson as JsonValue);
    }
    this.dynamicSubgraphs.set(epicId, list);

    this.inbound$.next(
      create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId,
            chatId,
            projectionId: epicId,
            event: fromJson(GraphEventSchema, evJson as JsonValue, PROTO_PARSE_OPTS),
          },
        },
      })
    );
  }

  private loadSeedEpicPlan(epicKey: string): EpicGraphPlan {
    const raw =
      mockGraph.epics?.[epicKey] ??
      mockGraph.epics?.['epic_0017'] ?? {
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
            status: 'pending',
          },
          {
            id: 'wp-2',
            title: 'Adapter & Facade Wiring',
            instruction: 'Wire adapters onto the new contracts.',
            dependsOn: ['wp-1'],
            targetFiles: ['internal/llm/gemini/adapter.go'],
            agentCount: 1,
            requireGate: false,
            status: 'pending',
          },
        ],
      };

    return fromJson(EpicGraphPlanSchema, raw, PROTO_PARSE_OPTS);
  }

  private async playInteractiveGuidedEpic(promptText: string, epicKey: string): Promise<void> {
    const { spaceId, chatId } = this.activeCoord();
    const epicFlowId = 'epic-0017-guided';
    const flowEventId = `epic-lifecycle-${crypto.randomUUID().slice(0, 8)}`;
    const userPromptId = `prompt-${crypto.randomUUID().slice(0, 8)}`;
    const architectNodeId = `mgr-${crypto.randomUUID().slice(0, 8)}`;

    // 1. User prompt + Architect delegation node on main timeline
    this.inbound$.next(
      create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId,
            chatId,
            projectionId: 'main',
            event: {
              id: userPromptId,
              timestamp: this.nowIso(),
              tags: ['epic', 'architecture'],
              payload: { case: 'message', value: { type: 1, text: promptText } },
            },
          },
        },
      })
    );

    await this.delay(250);
    const seedPlan = this.loadSeedEpicPlan(epicKey);

    this.inbound$.next(
      create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId,
            chatId,
            projectionId: 'main',
            event: {
              id: architectNodeId,
              timestamp: this.nowIso(),
              tags: ['epic', 'architecture'],
              edges: { parent_id: userPromptId },
              payload: {
                case: 'message',
                value: {
                  type: 2,
                  text: `Planning Guided Epic: ${seedPlan.goal}`,
                },
              },
            },
          },
        },
      })
    );

    // 2. Stream initial RUNNING FlowExecution card with compiled EpicGraphPlan
    await this.delay(300);
    let livePlan = create(EpicGraphPlanSchema, seedPlan);

    const pushMainFlowCard = (status: number, summary: string, error = '') => {
      this.inbound$.next(
        create(WSEventSchema, {
          payload: {
            case: 'streamedGraphEvent',
            value: {
              spaceId,
              chatId,
              projectionId: 'main',
              event: {
                id: flowEventId,
                timestamp: this.nowIso(),
                tags: ['epic', 'architecture'],
                edges: { parent_id: architectNodeId },
                payload: {
                  case: 'flowExecution',
                  value: {
                    flowId: epicFlowId,
                    taskId: 'epic-0017',
                    task: livePlan.goal,
                    status,
                    summary,
                    error,
                    agents: [],
                    epicPlan: livePlan,
                  },
                },
              },
            },
          },
        })
      );
    };

    const planNodeId = 'epic-0017-planner';
    this.appendSubgraphEvent(epicFlowId, {
      id: planNodeId,
      timestamp: this.nowIso(),
      metadata: { agent_id: 'planner' },
      message: {
        type: 'MODEL',
        text: `Compiled ${livePlan.packages.length}-package dependency DAG for "${livePlan.goal}".`,
      },
    });

    pushMainFlowCard(1, 'Awaiting Blueprint Review & Tuning...');

    // 3. Emit RequestPlanReview and pause for interactive Blueprint Review / Editing!
    await this.delay(200);
    this.inbound$.next(
      create(WSEventSchema, {
        payload: {
          case: 'requestPlanReview',
          value: {
            plan: livePlan,
            prompt: `Review and tune the ${livePlan.packages.length}-package Guided Epic blueprint before Wave 1 launches.`,
          },
        },
      })
    );

    const reviewDecision = await this.awaitClientAction<PlanReviewDecision>('planReviewDecision');
    if (!reviewDecision.approved) {
      const reason = reviewDecision.reason || 'Cancelled at Blueprint Review';
      pushMainFlowCard(3, `Guided Epic cancelled: ${reason}`);
      return;
    }

    if (reviewDecision.tunedPlan && reviewDecision.tunedPlan.packages.length > 0) {
      livePlan = create(EpicGraphPlanSchema, reviewDecision.tunedPlan);
    }

    // 4. Compute Kahn Waves dynamically from the approved/tuned plan!
    const schedule = scheduleKahnWaves(
      livePlan.packages.map((p) => ({
        id: p.id,
        dependsOn: p.dependsOn,
        targetFiles: p.targetFiles,
        agentCount: p.agentCount,
      }))
    );

    let lastSubgraphAnchor = planNodeId;
    let lastMilestoneNodeId = architectNodeId;
    let didSimulateWaveRework = false;

    for (let wIdx = 0; wIdx < schedule.waves.length; wIdx++) {
      const wave = schedule.waves[wIdx];
      const waveNumber = wIdx + 1;
      const wavePkgIds = wave.nodes.map((n) => n.id);

      // Mark wave packages as running
      for (const pkg of livePlan.packages) {
        if (wavePkgIds.includes(pkg.id)) {
          pkg.status = 'running';
          pkg.attempt = (pkg.attempt || 0) + 1;
        }
      }
      pushMainFlowCard(
        1,
        `Executing Phase ${waveNumber}/${schedule.waves.length}: ${wavePkgIds.join(', ')}...`
      );

      await this.delay(650);

      // Subgraph worker nodes for this wave
      const waveOutcomeIds: string[] = [];
      for (const pkgId of wavePkgIds) {
        const pkg = livePlan.packages.find((p) => p.id === pkgId);
        if (!pkg) continue;

        const promptId = `${epicFlowId}-${pkg.id}-prompt-${pkg.attempt}`;
        const outId = `${epicFlowId}-${pkg.id}-out-${pkg.attempt}`;
        const candId = `cand-${pkg.id}-v${pkg.attempt}`;

        this.appendSubgraphEvent(epicFlowId, {
          id: promptId,
          timestamp: this.nowIso(),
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

        await this.delay(350);

        this.appendSubgraphEvent(epicFlowId, {
          id: outId,
          timestamp: this.nowIso(),
          metadata: { agent_id: pkg.id },
          edges: { parent_id: promptId },
          candidateResolution: {
            candidateId: candId,
            accepted: false,
            passed: true,
            verificationStatus: 'verified',
            resolutionStatus: 'pending',
            baseRef: 'main',
            targetRef: `candidate/${candId}`,
            reason: '[VERIFY] go build ./... && go test ./...: OK',
            files: pkg.targetFiles.slice(0, 3).map((path) => ({
              path,
              status: 'modified',
              additions: 18,
              deletions: 4,
            })),
          },
        });

        pkg.candidateId = candId;
        waveOutcomeIds.push(outId);
      }

      // Simulate a 2-step wave_reviewer selective rework beat on the first multi-package wave!
      if (!didSimulateWaveRework && wavePkgIds.length >= 2) {
        didSimulateWaveRework = true;
        const reworkTargetId = wavePkgIds[wavePkgIds.length - 1];
        const survivingIds = wavePkgIds.slice(0, -1);

        for (const pkg of livePlan.packages) {
          if (survivingIds.includes(pkg.id)) {
            pkg.status = 'completed';
          } else if (pkg.id === reworkTargetId) {
            pkg.status = 'pending';
            pkg.recoveryGuidance =
              'wave_reviewer: Filter part.Thought chunks before appending text in GenerateContentStream.';
          }
        }

        const reviewNodeId = `${epicFlowId}-wave-review-${waveNumber}a`;
        const edgesMap: Record<string, string> = {};
        waveOutcomeIds.forEach((id, idx) => {
          edgesMap[`parent_${idx}`] = id;
        });
        this.appendSubgraphEvent(epicFlowId, {
          id: reviewNodeId,
          timestamp: this.nowIso(),
          metadata: { agent_id: 'wave_reviewer' },
          edges: edgesMap,
          message: {
            type: 'MODEL',
            text: `adjudicate_wave: Cherry-picked ${survivingIds.join(', ')} onto main; queued ${reworkTargetId} for targeted rework.`,
          },
        });
        lastSubgraphAnchor = reviewNodeId;

        pushMainFlowCard(
          1,
          `Wave ${waveNumber} Reviewer: Cherry-picked ${survivingIds.length} package(s); reworking ${reworkTargetId}...`
        );
        await this.delay(900);

        // Run rework pass for the flagged package
        const reworkPkg = livePlan.packages.find((p) => p.id === reworkTargetId);
        if (reworkPkg) {
          reworkPkg.status = 'running';
          reworkPkg.attempt = (reworkPkg.attempt || 1) + 1;
          pushMainFlowCard(1, `Reworking ${reworkTargetId} (attempt ${reworkPkg.attempt})...`);
          await this.delay(650);

          const retryOutId = `${epicFlowId}-${reworkPkg.id}-out-${reworkPkg.attempt}`;
          this.appendSubgraphEvent(epicFlowId, {
            id: retryOutId,
            timestamp: this.nowIso(),
            metadata: { agent_id: reworkPkg.id },
            edges: { parent_id: reviewNodeId },
            candidateResolution: {
              candidateId: `cand-${reworkPkg.id}-v${reworkPkg.attempt}`,
              accepted: true,
              passed: true,
              verificationStatus: 'verified',
              resolutionStatus: 'accepted',
              baseRef: 'main',
              targetRef: `proposal-cand-${reworkPkg.id}-v${reworkPkg.attempt}`,
              reason: 'wave_reviewer verified rework and merged.',
              files: reworkPkg.targetFiles.slice(0, 2).map((path) => ({
                path,
                status: 'modified',
                additions: 12,
                deletions: 2,
              })),
            },
          });
          lastSubgraphAnchor = retryOutId;
          reworkPkg.status = 'completed';
          reworkPkg.candidateId = `cand-${reworkPkg.id}-v${reworkPkg.attempt}`;
        }
      } else {
        // Clean single-pass wave_reviewer approval
        const reviewNodeId = `${epicFlowId}-wave-review-${waveNumber}`;
        const edgesMap: Record<string, string> = {};
        waveOutcomeIds.forEach((id, idx) => {
          edgesMap[`parent_${idx}`] = id;
        });
        this.appendSubgraphEvent(epicFlowId, {
          id: reviewNodeId,
          timestamp: this.nowIso(),
          metadata: { agent_id: 'wave_reviewer' },
          edges: edgesMap,
          candidateResolution: {
            candidateId: `cand-wave-${waveNumber}-merged`,
            accepted: true,
            passed: true,
            verificationStatus: 'verified',
            resolutionStatus: 'accepted',
            baseRef: 'main',
            targetRef: `proposal-cand-wave-${waveNumber}-merged`,
            reason: `adjudicate_wave: Wave ${waveNumber} verified & merged with zero token regeneration.`,
            files: [],
          },
        });
        lastSubgraphAnchor = reviewNodeId;

        for (const pkg of livePlan.packages) {
          if (wavePkgIds.includes(pkg.id)) {
            pkg.status = 'completed';
          }
        }
      }

      const completedCount = livePlan.packages.filter((p) => p.status === 'completed').length;
      const nextWave = schedule.waves[wIdx + 1];
      const nextIds = nextWave ? nextWave.nodes.map((n) => n.id) : [];

      pushMainFlowCard(
        1,
        `Phase ${waveNumber} merged (${completedCount}/${livePlan.packages.length} packages complete).`
      );

      // Stream wave_reviewer milestone summary onto main timeline
      const milestoneId = `milestone-${epicFlowId}-${waveNumber}`;
      const milestoneText =
        nextIds.length > 0
          ? `### Phase ${waveNumber} Verified & Merged\nCompleted **${wavePkgIds.join('**, **')}** (${completedCount}/${livePlan.packages.length} packages). Up next in Phase ${waveNumber + 1}: \`${nextIds.join('`, `')}\`.`
          : `### Final Phase ${waveNumber} Verified & Merged\nCompleted **${wavePkgIds.join('**, **')}**. All ${livePlan.packages.length} Guided Epic work packages have been verified and merged cleanly.`;

      this.inbound$.next(
        create(WSEventSchema, {
          payload: {
            case: 'streamedGraphEvent',
            value: {
              spaceId,
              chatId,
              projectionId: 'main',
              event: {
                id: milestoneId,
                timestamp: this.nowIso(),
                tags: ['epic'],
                edges: { parent_id: lastMilestoneNodeId },
                payload: { case: 'message', value: { type: 2, text: milestoneText } },
              },
            },
          },
        })
      );
      lastMilestoneNodeId = milestoneId;

      // Pause at timed Phase Gate if more waves remain
      if (nextIds.length > 0) {
        const autoSec = this.workspaceState.spaceSettings().guidedAutoContinueSeconds ?? 300;
        const gateDecision = await new Promise<{ action: PhaseGateAction; guidance: string }>(
          (resolve) => {
            const gateObj: MockActivePhaseGate = {
              phaseIndex: waveNumber,
              totalPackages: livePlan.packages.length,
              completedPackages: completedCount,
              completedPackageIds: wavePkgIds,
              nextPackageIds: nextIds,
              prompt: `Phase ${waveNumber} merged and verified. Next up: ${nextIds.join(', ')}.`,
              summaryNodeId: milestoneId,
              remainingSeconds: autoSec,
              paused: autoSec === 0,
              resolve,
            };
            this.activeMockPhaseGate = gateObj;
            this.emitMockPhaseGateState(gateObj);
          }
        );

        if (gateDecision.action === PhaseGateAction.STOP) {
          pushMainFlowCard(
            2,
            `Guided Epic stopped after phase ${waveNumber} (${completedCount}/${livePlan.packages.length} package(s) merged).`
          );
          return;
        }

        if (gateDecision.action === PhaseGateAction.STEER && gateDecision.guidance.trim()) {
          const steerNodeId = `steer-${crypto.randomUUID().slice(0, 8)}`;
          this.inbound$.next(
            create(WSEventSchema, {
              payload: {
                case: 'streamedGraphEvent',
                value: {
                  spaceId,
                  chatId,
                  projectionId: 'main',
                  event: {
                    id: steerNodeId,
                    timestamp: this.nowIso(),
                    tags: ['epic'],
                    edges: { parent_id: milestoneId },
                    payload: {
                      case: 'message',
                      value: { type: 1, text: gateDecision.guidance.trim() },
                    },
                  },
                },
              },
            })
          );
          lastMilestoneNodeId = steerNodeId;
          // Attach steering note onto upcoming wave packages so it's visible in the Epic Graph Inspector!
          for (const pkg of livePlan.packages) {
            if (nextIds.includes(pkg.id)) {
              pkg.recoveryGuidance = `User steering: ${gateDecision.guidance.trim()}`;
            }
          }
        }
      }
    }

    // All waves finished!
    pushMainFlowCard(
      2,
      `Epic completed (${livePlan.packages.length} package(s) merged).`
    );

    // Persist into mock history so switching projections retains the completed Epic card
    this.allEvents.push(
      toJson(GraphEventSchema, create(GraphEventSchema, {
        id: flowEventId,
        timestamp: this.nowIso(),
        tags: ['epic', 'architecture'],
        payload: {
          case: 'flowExecution',
          value: {
            flowId: epicFlowId,
            taskId: 'epic-0017',
            task: livePlan.goal,
            status: 2,
            summary: `Epic completed (${livePlan.packages.length} package(s) merged).`,
            epicPlan: livePlan,
          },
        },
      }))
    );
  }

  private async playScenario(name: string): Promise<void> {
    const scenarioData = mockGraph.scenarios[name];
    if (!scenarioData || !Array.isArray(scenarioData)) {
      this.logger.warn('MockTransport', `Scenario "${name}" not found in mock-graph.scenarios`);
      return;
    }

    this.logger.info('MockTransport', `🎬 Playing scenario: ${name}`);

    for (const step of scenarioData) {
      if (step.offsetMs) {
        await new Promise((resolve) => setTimeout(resolve, step.offsetMs));
      }

      if (step.latencyMs !== undefined) {
        this.currentLatencyMs = step.latencyMs;
      }

      if (step.uiSettings?.pagination !== undefined) {
        this.uiSettings.pagination.set(step.uiSettings.pagination);
      }

      if (step.payload) {
        try {
          const payloadRecord = step.payload as Record<string, unknown>;
          if (payloadRecord['syncHistory']) {
            this.allEvents = (payloadRecord['syncHistory'] as Record<string, unknown>)[
              'recentEvents'
            ] as JsonValue[];
            this.handleLoadHistory({ limit: this.uiSettings.pagination().size, cursor: '' });
          } else {
            if (payloadRecord['streamedGraphEvent']) {
              const sge = payloadRecord['streamedGraphEvent'] as Record<string, unknown>;
              sge['spaceId'] = sge['spaceId'] || 'project-alpha';
              sge['chatId'] = sge['chatId'] || 'chat-1';
              sge['projectionId'] = sge['projectionId'] || 'main';
            }
            const parsedEvent = fromJson(WSEventSchema, step.payload, PROTO_PARSE_OPTS);
            this.inbound$.next(parsedEvent);
          }
        } catch (err) {
          this.logger.error(
            'MockTransport',
            `[DEBUG FATAL] Failed to parse scenario payload: ${JSON.stringify(step.payload)}`,
            err
          );
        }
      }

      const awaitedAction = step.awaitAction;
      if (awaitedAction) {
        await this.awaitClientAction(awaitedAction);
        this.logger.info('MockTransport', `▶️ Resuming scenario after receiving ${awaitedAction}`);
      }
    }
  }

  private nowIso(): string {
    return Temporal.Now.instant().toString();
  }

  private handleFakeTurn(promptText: string): void {
    const flowId = `flow-${crypto.randomUUID()}`;
    const taskId = 'task-' + flowId.substring(5, 10);
    const durableEventId = crypto.randomUUID();
    const messageNodeId = crypto.randomUUID();
    const { spaceId, chatId } = this.activeCoord();

    setTimeout(() => {
      const startAnchor = create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId,
            chatId,
            projectionId: 'main',
            event: {
              id: durableEventId,
              timestamp: this.nowIso(),
              tags: [],
              tombstoned: false,
              metadata: {},
              payload: {
                case: 'flowExecution',
                value: {
                  summary: 'Orchestrating agents...',
                  flowId,
                  taskId,
                  task: 'Synthesize Response',
                  status: 1,
                  error: '',
                  agents: [],
                },
              },
            },
          },
        },
      });
      this.inbound$.next(startAnchor);
    }, 100);

    setTimeout(() => {
      this.inbound$.next(
        create(WSEventSchema, {
          payload: {
            case: 'telemetryEvent',
            value: {
              channel: 'manager',
              event: {
                id: crypto.randomUUID(),
                type: 'flow_start',
                timestamp: this.nowIso(),
                message: 'Starting Flow Execution',
                summary: 'Synthesizing response...',
                payload: {
                  case: 'flowPayload',
                  value: { flowId, taskId, agentCount: 1 },
                },
              },
            },
          },
        })
      );
    }, 200);

    setTimeout(() => {
      this.inbound$.next(
        create(WSEventSchema, {
          payload: {
            case: 'streamedGraphEvent',
            value: {
              spaceId,
              chatId,
              projectionId: 'main',
              event: {
                id: messageNodeId,
                timestamp: this.nowIso(),
                tags: [],
                tombstoned: false,
                metadata: {},
                payload: {
                  case: 'message',
                  value: { type: 2, text: '' },
                },
              },
            },
          },
        })
      );
    }, 300);

    setTimeout(() => {
      this.inbound$.next(
        fromJson(
          WSEventSchema,
          { chatStream: { nodeId: messageNodeId, text: `Mock response to: "${promptText}"` } },
          PROTO_PARSE_OPTS
        )
      );
    }, 800);

    setTimeout(() => {
      this.inbound$.next(
        create(WSEventSchema, {
          payload: {
            case: 'telemetryEvent',
            value: {
              channel: 'manager',
              event: {
                id: crypto.randomUUID(),
                type: 'flow_complete',
                timestamp: this.nowIso(),
                message: 'Flow pipeline completed',
                summary: '',
                payload: {
                  case: 'agentPayload',
                  value: {
                    flowId,
                    agentId: 'mock-agent',
                    agentIndex: 1,
                    instruction: 'Write answer',
                    attempt: 1,
                    trace: '',
                    candidateId: 'cand-mock-1',
                    passed: true,
                  },
                },
              },
            },
          },
        })
      );
    }, 1200);

    setTimeout(() => {
      const endAnchor = create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId,
            chatId,
            projectionId: 'main',
            event: {
              id: durableEventId,
              timestamp: this.nowIso(),
              tags: [],
              tombstoned: false,
              metadata: {},
              payload: {
                case: 'flowExecution',
                value: {
                  summary: 'Response synthesized successfully.',
                  flowId,
                  taskId,
                  task: 'Synthesize Response',
                  status: 2,
                  error: '',
                  agents: [
                    {
                      agentId: 'mock-agent',
                      candidateId: 'cand-mock-1',
                      passed: true,
                      instruction: 'Write answer',
                      verificationTrace: '[VERIFY] go test ./...: OK',
                      baseRef: 'main',
                      targetRef: 'candidate/cand-mock-1',
                      files: [
                        {
                          path: 'src/main.go',
                          status: 'modified',
                          additions: 3,
                          deletions: 1,
                        },
                      ],
                    },
                  ],
                },
              },
            },
          },
        },
      });
      this.inbound$.next(endAnchor);
    }, 1300);
  }

  private showMockSnackbar(message: string): void {
    const toast = document.createElement('div');
    toast.textContent = message;
    toast.style.cssText = `
      position: fixed;
      bottom: 80px;
      left: 50%;
      transform: translateX(-50%);
      background-color: #1e1e1e;
      color: #4ade80;
      padding: 10px 20px;
      border-radius: 8px;
      z-index: 99999;
      font-family: monospace;
      font-size: 12px;
      font-weight: bold;
      box-shadow: 0 4px 12px rgba(0,0,0,0.3);
      pointer-events: none;
      transition: opacity 0.3s;
    `;
    document.body.appendChild(toast);
    setTimeout(() => {
      toast.style.opacity = '0';
      setTimeout(() => toast.remove(), 300);
    }, 2500);
  }
}