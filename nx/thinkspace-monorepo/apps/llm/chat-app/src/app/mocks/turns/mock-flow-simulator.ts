import {
  ApproveContext,
  ContextStage,
  DelegationStrategy,
  GraphEventSchema,
  ReviewDecision,
  SelectStrategy,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import { create, JsonValue, toJson } from '@bufbuild/protobuf';

export interface MockFlowHost {
  emit(event: WSEvent): void;
  getActiveCoord(): { spaceId: string; chatId: string };
  getSupportsChallenge(): boolean;
  upsertSubgraphEvent(graphId: string, eventJson: Record<string, unknown>): void;
  appendCompletedMainEvent(eventJson: JsonValue): void;
  awaitClientAction<T>(actionCase: string): Promise<T>;
  nowIso(): string;
}

export class MockFlowSimulator {
  constructor(private readonly host: MockFlowHost) {}

  public async playInteractiveFanOut(promptText: string): Promise<void> {
    const { spaceId, chatId } = this.host.getActiveCoord();
    const flowId = `flow-${crypto.randomUUID().slice(0, 8)}`;
    const flowEventId = `flow-lifecycle-${crypto.randomUUID().slice(0, 8)}`;
    const userPromptId = `prompt-${crypto.randomUUID().slice(0, 8)}`;
    const architectNodeId = `mgr-${crypto.randomUUID().slice(0, 8)}`;
    const taskTitle =
      promptText.trim() || 'Explore 2 competing approaches for data projection';

    // 1. User Catalyst Prompt on main
    this.emitMainMessage(spaceId, chatId, userPromptId, 1, taskTitle, ['backend', 'golang']);
    await this.delay(200);

    // 2. Architect Proposal on main WITH context_recipe_id (inspectable as Rank 0 root in flow-graph!)
    this.emitMainMessage(
      spaceId,
      chatId,
      architectNodeId,
      2,
      `Proposing a 2-branch competitive FanOut (\`${flowId}\`) to evaluate an isolated struct engine vs. a generic adapter.`,
      ['backend', 'golang'],
      { parent_id: userPromptId },
      { context_recipe_id: `rec-manager-${flowId}` }
    );
    await this.delay(200);

    // 3. Pre-materialize FlowExecution card on main BEFORE blocking on worker context review
    const plannedAgents = [
      {
        agentId: 'agent-1',
        passed: false,
        instruction:
          '[Approach: struct-engine]\nExtract pure ProjectionEngine struct into src/projection.go and wire into src/main.go.',
        rawPayload: '',
        verificationTrace: '',
        stateDelta: '',
        candidateId: '',
        baseRef: 'main',
        targetRef: '',
        files: [],
      },
      {
        agentId: 'agent-2',
        passed: false,
        instruction:
          '[Approach: reflection-adapter]\nExplore generic reflection-based projection adapter in src/reflect_proj.go.',
        rawPayload: '',
        verificationTrace: '',
        stateDelta: '',
        candidateId: '',
        baseRef: 'main',
        targetRef: '',
        files: [],
      },
    ];

    this.emitFlowCard({
      spaceId,
      chatId,
      eventId: flowEventId,
      parentId: architectNodeId,
      flowId,
      task: taskTitle,
      status: 1,
      summary: 'Awaiting blueprint & context review...',
      agents: plannedAgents,
    });

    // 4. Emit Worker PreviewContext (renders on ChatFlowCard + FlowGraph Blueprint instead of modal!)
    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'previewContext',
          value: {
            spaceId,
            chatId,
            previewId: `prev-worker-${flowId}`,
            stage: ContextStage.WORKER,
            managerSystemPrompt:
              'You are an isolated Go worker agent.\n[Formatting Constraints]\nReply with AST JSON patches {"thought": "...", "patches": [...]}.',
            longTermMemory: [
              'Architectural Invariant: Keep projection logic pure and decoupled from HTTP transport.',
            ],
            recentHistory: [
              `[agent-1] ${plannedAgents[0].instruction}`,
              `[agent-2] ${plannedAgents[1].instruction}`,
            ],
            fileContexts: [
              { path: 'src/main.go', level: 'injected', tokenCount: 145 },
              { path: 'src/user.go', level: 'injected', tokenCount: 95 },
              { path: 'src/go.mod', level: 'structural', tokenCount: 18 },
            ],
            focus: {
              primaryFocus: ['backend', 'golang'],
              relatedContext: ['ui'],
              dormantLenses: [],
            },
          },
        },
      })
    );

    const approval = await this.host.awaitClientAction<ApproveContext>('approveContext');
    if (!approval.approved) {
      this.emitFlowCard({
        spaceId,
        chatId,
        eventId: flowEventId,
        parentId: architectNodeId,
        flowId,
        task: taskTitle,
        status: 3,
        summary: 'Flow cancelled during blueprint & context review.',
        agents: plannedAgents,
      });
      return;
    }

    // 5. Execute Parallel Sub-Agents on flow-<uuid> SubGraph
    this.emitFlowTelemetry(flowId, 'flow_start', 'Starting Flow Execution', taskTitle, 2);
    this.emitFlowCard({
      spaceId,
      chatId,
      eventId: flowEventId,
      parentId: architectNodeId,
      flowId,
      task: taskTitle,
      status: 1,
      summary: `Running 2 parallel branches (${approval.retainedFilePaths.length} context file(s) retained)...`,
      agents: plannedAgents,
    });

    const t1Id = `${flowId}-task-1`;
    const t2Id = `${flowId}-task-2`;
    this.host.upsertSubgraphEvent(flowId, {
      id: t1Id,
      timestamp: this.host.nowIso(),
      metadata: { agent_id: 'agent-1' },
      edges: { parent_id: architectNodeId },
      message: { type: 'PROMPT', text: plannedAgents[0].instruction },
    });
    this.host.upsertSubgraphEvent(flowId, {
      id: t2Id,
      timestamp: this.host.nowIso(),
      metadata: { agent_id: 'agent-2' },
      edges: { parent_id: architectNodeId },
      message: { type: 'PROMPT', text: plannedAgents[1].instruction },
    });

    this.emitAgentStatus(flowId, 'agent-1', 1, 'Generating AST patches...');
    this.emitAgentStatus(flowId, 'agent-2', 2, 'Generating AST patches...');
    await this.delay(900);

    const m1Id = `${flowId}-model-1`;
    const m2Id = `${flowId}-model-2`;
    this.host.upsertSubgraphEvent(flowId, {
      id: m1Id,
      timestamp: this.host.nowIso(),
      metadata: {
        agent_id: 'agent-1',
        context_recipe_id: `rec-worker-agent-1-${flowId}`,
      },
      edges: { parent_id: t1Id },
      message: {
        type: 'MODEL',
        text: JSON.stringify({
          thought: 'Extracted pure ProjectionEngine struct and wired startServerWithEngine.',
          patches: [
            { file: 'src/projection.go', action: 'full_replace' },
            { file: 'src/main.go', action: 'full_replace' },
          ],
        }),
      },
    });
    this.host.upsertSubgraphEvent(flowId, {
      id: m2Id,
      timestamp: this.host.nowIso(),
      metadata: {
        agent_id: 'agent-2',
        context_recipe_id: `rec-worker-agent-2-${flowId}`,
      },
      edges: { parent_id: t2Id },
      message: {
        type: 'MODEL',
        text: JSON.stringify({
          thought: 'Drafted reflection adapter in src/reflect_proj.go.',
          patches: [{ file: 'src/reflect_proj.go', action: 'full_replace' }],
        }),
      },
    });

    this.emitAgentStatus(flowId, 'agent-1', 1, 'Running go build && go test ./...');
    this.emitAgentStatus(flowId, 'agent-2', 2, 'Running go build && go test ./...');
    await this.delay(850);

    // Use cand-proj-1 & cand-proj-2 so clicking files in NodeInspector loads real diffs from mock-graph.json!
    const out1Id = `${flowId}-outcome-1`;
    const out2Id = `${flowId}-outcome-2`;
    this.host.upsertSubgraphEvent(flowId, {
      id: out1Id,
      timestamp: this.host.nowIso(),
      metadata: { agent_id: 'agent-1' },
      edges: { parent_id: m1Id },
      candidateResolution: {
        candidateId: 'cand-proj-1',
        accepted: false,
        passed: true,
        verificationStatus: 'verified',
        resolutionStatus: 'pending',
        baseRef: 'main',
        targetRef: 'candidate/cand-proj-1',
        reason: '[VERIFY] go build ./...: OK\n[VERIFY] go test ./...: OK',
        files: [
          { path: 'src/projection.go', status: 'added', additions: 6, deletions: 0 },
          { path: 'src/main.go', status: 'modified', additions: 2, deletions: 1 },
        ],
      },
    });
    this.host.upsertSubgraphEvent(flowId, {
      id: out2Id,
      timestamp: this.host.nowIso(),
      metadata: { agent_id: 'agent-2' },
      edges: { parent_id: m2Id },
      candidateResolution: {
        candidateId: 'cand-proj-2',
        accepted: false,
        passed: false,
        verificationStatus: 'verify_failed',
        resolutionStatus: 'pending',
        baseRef: 'main',
        targetRef: 'candidate/cand-proj-2',
        reason:
          'verification failed:\n[VERIFY] go build ./...: FAILED\nsrc/reflect_proj.go:9: undefined: ProjectReflect',
        files: [{ path: 'src/reflect_proj.go', status: 'added', additions: 5, deletions: 0 }],
      },
    });

    this.emitAgentComplete(flowId, 'agent-1', 1, 'cand-proj-1', true, '[VERIFY] go test ./...: OK');
    this.emitAgentComplete(
      flowId,
      'agent-2',
      2,
      'cand-proj-2',
      false,
      '[VERIFY] go build ./...: FAILED'
    );

    const completedAgents = [
      {
        ...plannedAgents[0],
        passed: true,
        candidateId: 'cand-proj-1',
        targetRef: 'candidate/cand-proj-1',
        verificationTrace: '[VERIFY] go test ./...: OK',
        files: [
          { path: 'src/projection.go', status: 'added', additions: 6, deletions: 0 },
          { path: 'src/main.go', status: 'modified', additions: 2, deletions: 1 },
        ],
      },
      {
        ...plannedAgents[1],
        passed: false,
        candidateId: 'cand-proj-2',
        targetRef: 'candidate/cand-proj-2',
        verificationTrace:
          'verification failed:\n[VERIFY] go build ./...: FAILED\nsrc/reflect_proj.go:9: undefined: ProjectReflect',
        files: [{ path: 'src/reflect_proj.go', status: 'added', additions: 5, deletions: 0 }],
      },
    ];

    const joinId = `${flowId}-join`;
    this.host.upsertSubgraphEvent(flowId, {
      id: joinId,
      timestamp: this.host.nowIso(),
      edges: { parent_0: out1Id, parent_1: out2Id },
      message: {
        type: 'SYSTEM',
        text: 'Generated 2 candidate branches (1 passed verification).',
      },
    });

    this.emitFlowCard({
      spaceId,
      chatId,
      eventId: flowEventId,
      parentId: architectNodeId,
      flowId,
      task: taskTitle,
      status: 1,
      summary: 'Generated 2 candidate branches (1 passed verification). Awaiting Fan-In strategy...',
      agents: completedAgents,
    });

    // 6. Fan-In Strategy Loop (supports Adversarial Audit -> Strategy re-prompt!)
    let challengeCompleted = false;
    let lastAnchorId = joinId;
    let stratDecision: SelectStrategy;

    while (true) {
      const optionsId = `${flowId}-strategy-${challengeCompleted ? 'post-chal' : 'initial'}`;
      this.host.upsertSubgraphEvent(flowId, {
        id: optionsId,
        timestamp: this.host.nowIso(),
        edges: { parent_id: lastAnchorId },
        message: {
          type: 'SYSTEM',
          text: 'Awaiting delegation strategy selection...',
        },
      });
      lastAnchorId = optionsId;

      const canChallenge = this.host.getSupportsChallenge() && !challengeCompleted;
      this.host.emit(
        create(WSEventSchema, {
          payload: {
            case: 'requestStrategy',
            value: { active: true, canChallenge },
          },
        })
      );

      stratDecision = await this.host.awaitClientAction<SelectStrategy>('selectStrategy');

      if (stratDecision.strategyId === DelegationStrategy.CHALLENGE && !challengeCompleted) {
        challengeCompleted = true;
        const retentionLabel = stratDecision.challengeRetention || 'keep_on_fix';

        const chalNodeId = `${flowId}-challenger`;
        this.host.upsertSubgraphEvent(flowId, {
          id: chalNodeId,
          timestamp: this.host.nowIso(),
          metadata: {
            agent_id: 'challenger',
            context_recipe_id: `rec-challenger-${flowId}`,
          },
          edges: { parent_id: lastAnchorId },
          message: {
            type: 'MODEL',
            text: JSON.stringify({
              thought:
                'Blindfolded black-box probe against exported ProjectNodes([]string) int contract: testing nil slice & concurrent callers under -race.',
              patches: [{ file: 'src/projection_adversarial_test.go', action: 'full_replace' }],
            }),
          },
        });
        await this.delay(750);

        const arbNodeId = `${flowId}-arbitrator`;
        this.host.upsertSubgraphEvent(flowId, {
          id: arbNodeId,
          timestamp: this.host.nowIso(),
          metadata: { agent_id: 'wave_reviewer' },
          edges: { parent_id: chalNodeId },
          message: {
            type: 'MODEL',
            text: `adjudicate_challenge (verdict: real_bug, retention: ${retentionLabel}): Nil receiver panicked in ProjectNodes; dispatching locked-test worker repair.`,
          },
        });
        await this.delay(750);

        const repairOutId = `${flowId}-chal-repaired`;
        this.host.upsertSubgraphEvent(flowId, {
          id: repairOutId,
          timestamp: this.host.nowIso(),
          metadata: { agent_id: 'agent-1' },
          edges: { parent_id: arbNodeId },
          candidateResolution: {
            candidateId: 'cand-proj-1',
            accepted: false,
            passed: true,
            verificationStatus: 'verified',
            resolutionStatus: 'pending',
            baseRef: 'main',
            targetRef: 'candidate/cand-proj-1',
            reason: `[VERIFY] go test -race ./...: OK (adversarial bug fixed; retention=${retentionLabel})`,
            files: [
              { path: 'src/projection.go', status: 'added', additions: 8, deletions: 0 },
              { path: 'src/main.go', status: 'modified', additions: 2, deletions: 1 },
            ],
          },
        });
        lastAnchorId = repairOutId;
        continue;
      }

      break;
    }

    if (stratDecision.strategyId === DelegationStrategy.SKIP) {
      this.emitFlowCard({
        spaceId,
        chatId,
        eventId: flowEventId,
        parentId: architectNodeId,
        flowId,
        task: taskTitle,
        status: 2,
        summary: 'Flow skipped by user; main branch left untouched.',
        agents: completedAgents,
      });
      this.emitFlowTelemetry(flowId, 'flow_complete', 'Flow skipped', '', 2);
      return;
    }

    let synthesisCreated = false;
    if (stratDecision.strategyId === DelegationStrategy.REFINE) {
      synthesisCreated = true;
      const synthModelId = `${flowId}-synth-model`;
      this.host.upsertSubgraphEvent(flowId, {
        id: synthModelId,
        timestamp: this.host.nowIso(),
        metadata: {
          agent_id: 'synthesis',
          context_recipe_id: `rec-synthesis-${flowId}`,
        },
        edges: { parent_id: lastAnchorId },
        message: {
          type: 'MODEL',
          text: JSON.stringify({
            thought:
              'Adopting verified src/projection.go and src/main.go from cand-proj-1 via zero-token adopt_files.',
            patches: [],
          }),
        },
      });
      await this.delay(700);

      const synthOutId = `${flowId}-synth-out`;
      this.host.upsertSubgraphEvent(flowId, {
        id: synthOutId,
        timestamp: this.host.nowIso(),
        metadata: { agent_id: 'synthesis' },
        edges: { parent_id: synthModelId },
        candidateResolution: {
          candidateId: 'cand-proj-1',
          accepted: Boolean(stratDecision.autoAccept),
          passed: true,
          verificationStatus: 'verified',
          resolutionStatus: stratDecision.autoAccept ? 'accepted' : 'pending',
          baseRef: 'main',
          targetRef: stratDecision.autoAccept ? 'proposal-cand-proj-1' : 'candidate/cand-proj-1',
          reason: '[VERIFY] go test ./...: OK',
          files: [
            { path: 'src/projection.go', status: 'added', additions: 6, deletions: 0 },
            { path: 'src/main.go', status: 'modified', additions: 2, deletions: 1 },
          ],
        },
      });
      lastAnchorId = synthOutId;

      if (stratDecision.autoAccept) {
        const finalSummary = 'Refined solution synthesized and auto-accepted onto main.';
        this.finishFlow(spaceId, chatId, flowEventId, architectNodeId, flowId, taskTitle, finalSummary, completedAgents);
        return;
      }
    }

    if (stratDecision.strategyId === DelegationStrategy.REVIEW) {
      this.emitMainMessage(
        spaceId,
        chatId,
        `review-${flowId}`,
        2,
        `### Assisted Candidate Review\n- **\`candidate/cand-proj-1\` (agent-1 — PASSED):** Cleanly isolates \`ProjectionEngine\` in \`src/projection.go\` with passing verification.\n- **\`candidate/cand-proj-2\` (agent-2 — FAILED):** Fails compilation on undefined \`ProjectReflect\`.`,
        ['backend'],
        { parent_id: architectNodeId }
      );
    }

    // 7. Final Candidate Roster Review
    const rosterGateId = `${flowId}-manual-review`;
    this.host.upsertSubgraphEvent(flowId, {
      id: rosterGateId,
      timestamp: this.host.nowIso(),
      edges: { parent_id: lastAnchorId },
      message: {
        type: 'SYSTEM',
        text: 'Awaiting manual review of candidate branches...',
      },
    });

    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'requestReview',
          value: {
            branch: 'candidate/cand-proj-1',
            prompt: synthesisCreated
              ? 'Review synthesized candidate or choose a worker branch.'
              : 'Select a candidate branch to merge into main, or reject all.',
            candidates: [
              {
                candidateId: 'cand-proj-1',
                branchRef: 'candidate/cand-proj-1',
                agentId: synthesisCreated ? 'synthesis' : 'agent-1',
                passed: true,
                isSynthesis: synthesisCreated,
                verificationTrace: '[VERIFY] go test ./...: OK',
                files: [
                  { path: 'src/projection.go', status: 'added', additions: 6, deletions: 0 },
                  { path: 'src/main.go', status: 'modified', additions: 2, deletions: 1 },
                ],
              },
              {
                candidateId: 'cand-proj-2',
                branchRef: 'candidate/cand-proj-2',
                agentId: 'agent-2',
                passed: false,
                isSynthesis: false,
                verificationTrace:
                  '[VERIFY] go build ./...: FAILED\nsrc/reflect_proj.go:9: undefined: ProjectReflect',
                files: [
                  { path: 'src/reflect_proj.go', status: 'added', additions: 5, deletions: 0 },
                ],
              },
            ],
          },
        },
      })
    );

    const revDecision = await this.host.awaitClientAction<ReviewDecision>('reviewDecision');
    const chosenCand = (revDecision.branch || 'cand-proj-1').replace(/^candidate\//, '');

    this.host.upsertSubgraphEvent(flowId, {
      id: `${flowId}-final-res`,
      timestamp: this.host.nowIso(),
      metadata: { agent_id: chosenCand === 'cand-proj-2' ? 'agent-2' : 'agent-1' },
      edges: { parent_id: rosterGateId },
      candidateResolution: {
        candidateId: chosenCand,
        accepted: revDecision.accepted,
        passed: chosenCand !== 'cand-proj-2',
        verificationStatus: chosenCand === 'cand-proj-2' ? 'verify_failed' : 'verified',
        resolutionStatus: revDecision.accepted ? 'accepted' : 'rejected',
        baseRef: 'main',
        targetRef: `proposal-${chosenCand}`,
        reason:
          revDecision.reason ||
          (revDecision.accepted ? 'Merged via candidate roster' : 'Rejected via candidate roster'),
        files:
          chosenCand === 'cand-proj-2'
            ? [{ path: 'src/reflect_proj.go', status: 'added', additions: 5, deletions: 0 }]
            : [
                { path: 'src/projection.go', status: 'added', additions: 6, deletions: 0 },
                { path: 'src/main.go', status: 'modified', additions: 2, deletions: 1 },
              ],
      },
    });

    const summary = revDecision.accepted
      ? `Merged \`candidate/${chosenCand}\` onto \`main\`.`
      : 'All candidate branches were rejected during review.';
    this.finishFlow(
      spaceId,
      chatId,
      flowEventId,
      architectNodeId,
      flowId,
      taskTitle,
      summary,
      completedAgents
    );
  }

  private finishFlow(
    spaceId: string,
    chatId: string,
    flowEventId: string,
    parentId: string,
    flowId: string,
    task: string,
    summary: string,
    agents: Record<string, unknown>[]
  ): void {
    this.emitFlowCard({
      spaceId,
      chatId,
      eventId: flowEventId,
      parentId,
      flowId,
      task,
      status: 2,
      summary,
      agents,
    });
    this.emitFlowTelemetry(flowId, 'flow_complete', summary, '', agents.length);

    this.host.appendCompletedMainEvent(
      toJson(
        GraphEventSchema,
        create(GraphEventSchema, {
          id: flowEventId,
          timestamp: this.host.nowIso(),
          tags: ['backend', 'golang'],
          edges: { parent_id: parentId },
          payload: {
            case: 'flowExecution',
            value: {
              flowId,
              taskId: chatId,
              task,
              status: 2,
              summary,
            },
          },
        })
      )
    );
  }

  private delay(ms: number): Promise<void> {
    return new Promise((resolve) => setTimeout(resolve, ms));
  }

  private emitMainMessage(
    spaceId: string,
    chatId: string,
    nodeId: string,
    msgType: number,
    text: string,
    tags: string[] = [],
    edges: Record<string, string> = {},
    metadata: Record<string, string> = {}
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
              metadata,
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
    status: number;
    summary: string;
    agents: Record<string, unknown>[];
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
              tags: ['backend', 'golang'],
              edges: { parent_id: params.parentId },
              payload: {
                case: 'flowExecution',
                value: {
                  flowId: params.flowId,
                  taskId: params.chatId,
                  task: params.task,
                  status: params.status,
                  summary: params.summary,
                  error: '',
                  agents: params.agents as never,
                },
              },
            },
          },
        },
      })
    );
  }

  private emitFlowTelemetry(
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
                value: { flowId, taskId: 'chat-1', agentCount },
              },
            },
          },
        },
      })
    );
  }

  private emitAgentStatus(
    flowId: string,
    agentId: string,
    agentIndex: number,
    message: string
  ): void {
    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'telemetryEvent',
          value: {
            channel: agentId,
            event: {
              id: crypto.randomUUID(),
              type: 'agent_status',
              timestamp: this.host.nowIso(),
              message,
              summary: '',
              payload: {
                case: 'agentPayload',
                value: {
                  flowId,
                  agentId,
                  agentIndex,
                  instruction: '',
                  attempt: 1,
                  trace: '',
                  candidateId: '',
                  passed: false,
                },
              },
            },
          },
        },
      })
    );
  }

  private emitAgentComplete(
    flowId: string,
    agentId: string,
    agentIndex: number,
    candidateId: string,
    passed: boolean,
    trace: string
  ): void {
    this.host.emit(
      create(WSEventSchema, {
        payload: {
          case: 'telemetryEvent',
          value: {
            channel: agentId,
            event: {
              id: crypto.randomUUID(),
              type: passed ? 'agent_complete' : 'agent_error',
              timestamp: this.host.nowIso(),
              message: passed ? 'Verification passed' : 'Verification failed',
              summary: '',
              payload: {
                case: 'agentPayload',
                value: {
                  flowId,
                  agentId,
                  agentIndex,
                  instruction: '',
                  attempt: 1,
                  trace,
                  candidateId,
                  passed,
                },
              },
            },
          },
        },
      })
    );
  }
}