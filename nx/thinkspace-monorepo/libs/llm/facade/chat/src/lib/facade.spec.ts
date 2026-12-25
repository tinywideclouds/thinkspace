import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ContainerProfileState as ProtoContainerProfileState,
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  DigestKind as ProtoDigestKind,
  DigestsUpsertedSchema,
  EscalationFlow as ProtoEscalationFlow,
  FlowStatus,
  GraphEventSchema,
  LocalVerifyLevel as ProtoLocalVerifyLevel,
  MessageType,
  PhaseGateAction as ProtoPhaseGateAction,
  RecoveryAction as ProtoRecoveryAction,
  RequestFlowRecoverySchema,
  RequestScaffoldSchema,
  RuntimeKind as ProtoRuntimeKind,
  SyncHistorySchema,
  SyncSubGraphSchema,
  WSEventSchema,
  WorkPackageStatus as ProtoWorkPackageStatus,
} from '@org/llm-core-protos';
import {
  DelegationStrategy,
  EscalationFlow,
  PhaseGateAction,
} from '@org/llm-domain-chat';
import { ChatRestFacade, ChatWsFacade } from './facade';

describe('ChatWsFacade & ChatRestFacade', () => {
  it('routes inbound WSEvent payloads (including digestsUpserted, unified requestScaffold.spec, and requestFlowRecovery) and builds outbound WSEvent commands', () => {
    expect(ChatWsFacade.toDomain(create(WSEventSchema))).toBeNull();

    expect(
      ChatWsFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'chatStream',
            value: {
              nodeId: 'n-2',
              text: 'aside chunk',
              coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'aside-0195' },
            },
          },
        })
      )
    ).toEqual({
      type: 'chat_stream',
      nodeId: 'n-2',
      text: 'aside chunk',
      coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'aside-0195' },
    });

    expect(
      ChatWsFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'digestsUpserted',
            value: create(DigestsUpsertedSchema, {
              spaceId: 'golang',
              chatId: 'chat-1',
              digests: [
                {
                  id: 'd-1',
                  kind: ProtoDigestKind.MAIN,
                  title: 'Ur III',
                  summary: 'Summary',
                },
              ],
            }),
          },
        })
      )
    ).toEqual({
      type: 'digests_upserted',
      spaceId: 'golang',
      chatId: 'chat-1',
      digests: [
        {
          id: 'd-1',
          kind: 'main',
          title: 'Ur III',
          summary: 'Summary',
          isSticky: false,
          tags: [],
          summarizedEvents: [],
        },
      ],
    });

    const mappedScaffold = ChatWsFacade.toDomain(
      create(WSEventSchema, {
        payload: {
          case: 'requestScaffold',
          value: create(RequestScaffoldSchema, {
            reasoning: 'Setup TypeScript AST & tests',
            spec: {
              spaceId: 'ts-space',
              sourceRoot: 'ng-ui',
              thinkState: 'typescript',
              hasToolchain: true,
              recommendedRuntime: ProtoRuntimeKind.CONTAINER,
              recommendedLocalVerify: ProtoLocalVerifyLevel.SAFE,
              scaffoldDirectories: ['src', 'docs'],
              configTargetPath: '/space/chats/configs/typescript.yaml',
              container: {
                supported: true,
                state: ProtoContainerProfileState.NEEDS_PROVISION,
                ready: true,
                image: 'thinkspace/typescript-plugin:latest',
                supportsChallenge: true,
                activeCommands: ['npx tsc --noEmit', 'npx vitest run'],
              },
              localProfiles: [
                {
                  level: ProtoLocalVerifyLevel.SAFE,
                  ready: true,
                  supportsChallenge: false,
                  activeCommands: ['npx tsc --noEmit'],
                  skippedCommands: ['npx vitest run'],
                },
              ],
            },
          }),
        },
      })
    );
    expect(mappedScaffold?.type).toBe('request_scaffold');
    if (mappedScaffold?.type === 'request_scaffold') {
      expect(mappedScaffold.reasoning).toBe('Setup TypeScript AST & tests');
      expect(mappedScaffold.spec.sourceRoot).toBe('ng-ui');
      expect(mappedScaffold.spec.thinkState).toBe('typescript');
      expect(mappedScaffold.spec.recommendedRuntime).toBe('container');
      expect(mappedScaffold.spec.recommendedLocalVerify).toBe('safe');
      expect(mappedScaffold.spec.container.state).toBe('needs_provision');
      expect(mappedScaffold.spec.localProfiles[0].skippedCommands).toEqual(['npx vitest run']);
    }

    const scaffoldOut = ChatWsFacade.createScaffoldDecision({
      approved: true,
      selectedRuntime: 'local',
      localVerify: 'none',
      customConfigYaml: 'typescript:\n  version: 3\n',
    });
    expect(scaffoldOut.payload.case).toBe('scaffoldDecision');
    if (scaffoldOut.payload.case === 'scaffoldDecision') {
      expect(scaffoldOut.payload.value.approved).toBe(true);
      expect(scaffoldOut.payload.value.selectedRuntime).toBe(ProtoRuntimeKind.LOCAL);
      expect(scaffoldOut.payload.value.localVerify).toBe(ProtoLocalVerifyLevel.NONE);
      expect(scaffoldOut.payload.value.customConfigYaml).toContain('version: 3');
    }

    const mappedRecovery = ChatWsFacade.toDomain(
      create(WSEventSchema, {
        payload: {
          case: 'requestFlowRecovery',
          value: create(RequestFlowRecoverySchema, {
            prompt: 'Automatic retry failed: 429 RESOURCE_EXHAUSTED',
            failedPackages: [
              {
                id: 'agent-1',
                title: 'agent-1',
                instruction: 'Write Ur-Nammu',
                targetFiles: ['sumerian/ur-3/code-of-ur-nammu.md'],
                status: ProtoWorkPackageStatus.FAILED,
                failureTrace: '429 RESOURCE_EXHAUSTED',
              },
            ],
          }),
        },
      })
    );
    expect(mappedRecovery?.type).toBe('request_flow_recovery');
    if (mappedRecovery?.type === 'request_flow_recovery') {
      expect(mappedRecovery.request.prompt).toContain('429 RESOURCE_EXHAUSTED');
      expect(mappedRecovery.request.failedPackages).toHaveLength(1);
      expect(mappedRecovery.request.failedPackages[0].id).toBe('agent-1');
    }

    const recoveryOut = ChatWsFacade.createFlowRecoveryDecision({
      action: 'retry',
      targetPackageIds: ['agent-1'],
      guidance: 'Budget topped up',
      agentCount: 2,
    });
    expect(recoveryOut.payload.case).toBe('flowRecoveryDecision');
    if (recoveryOut.payload.case === 'flowRecoveryDecision') {
      expect(recoveryOut.payload.value.action).toBe(ProtoRecoveryAction.RETRY);
      expect(recoveryOut.payload.value.guidance).toBe('Budget topped up');
      expect(recoveryOut.payload.value.targetPackageIds).toEqual(['agent-1']);
    }

    expect(
      ChatWsFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'requestStrategy',
            value: { active: true, canChallenge: true },
          },
        })
      )
    ).toEqual({ type: 'request_strategy', active: true, canChallenge: true });

    expect(
      ChatWsFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'previewContext',
            value: { spaceId: 'golang', chatId: 'c1', stage: ProtoContextStage.MANAGER },
          },
        })
      )?.type
    ).toBe('preview_context');

    const submitEvent = ChatWsFacade.createSubmitPrompt('Hi', 'golang', 'c1', {
      flowOverride: EscalationFlow.GUIDED_EPIC,
      roleOverride: 'manager',
    });
    expect(submitEvent.payload.case).toBe('submitPrompt');
    if (submitEvent.payload.case === 'submitPrompt') {
      expect(submitEvent.payload.value.flowOverride).toBe(ProtoEscalationFlow.GUIDED_EPIC);
    }

    const strategyEvent = ChatWsFacade.createSelectStrategy(
      DelegationStrategy.CHALLENGE,
      false,
      'ephemeral'
    );
    expect(strategyEvent.payload.case).toBe('selectStrategy');
    if (strategyEvent.payload.case === 'selectStrategy') {
      expect(strategyEvent.payload.value.strategyId).toBe(ProtoDelegationStrategy.CHALLENGE);
    }

    const phaseGateEvent = ChatWsFacade.createPhaseGateDecision(PhaseGateAction.STOP);
    expect(phaseGateEvent.payload.case).toBe('phaseGateDecision');
    if (phaseGateEvent.payload.case === 'phaseGateDecision') {
      expect(phaseGateEvent.payload.value.action).toBe(ProtoPhaseGateAction.STOP);
    }
  });

  it('maps GraphEvents, SyncHistory, SyncSubGraph, Digests, and Recipe inspections (including routing provenance)', () => {
    const flowProto = create(GraphEventSchema, {
      id: 'ev-4',
      timestamp: '2026-10-23T12:00:00Z',
      payload: {
        case: 'flowExecution',
        value: {
          flowId: 'epic-123',
          taskId: 'task-1',
          task: 'Refactor API',
          status: FlowStatus.RUNNING,
          summary: 'In progress',
          agents: [],
        },
      },
    });
    const events = ChatRestFacade.parseGraphEvents({
      events: [
        {
          id: 'ev-1',
          timestamp: '2026-10-23T12:00:00Z',
          message: { type: MessageType.PROMPT, text: 'Translate Shuruppak' },
        },
      ],
    });
    expect(events).toHaveLength(1);
    expect(events[0].type).toBe('prompt');

    const syncHist = ChatWsFacade.toDomain(
      create(WSEventSchema, {
        payload: {
          case: 'syncHistory',
          value: create(SyncHistorySchema, {
            spaceId: 'golang',
            chatId: 'chat-1',
            projectionId: 'main',
            nextCursor: 'cur-2',
            hasMore: true,
            recentEvents: [flowProto],
          }),
        },
      })
    );
    expect(syncHist?.type).toBe('sync_history');

    const syncSub = ChatWsFacade.toDomain(
      create(WSEventSchema, {
        payload: {
          case: 'syncSubGraph',
          value: create(SyncSubGraphSchema, {
            spaceId: 'golang',
            chatId: 'chat-1',
            projectionId: 'flow-9',
            events: [],
          }),
        },
      })
    );
    expect(syncSub?.type).toBe('sync_subgraph');

    const recipeCmp = ChatRestFacade.parseRecipeInspection({
      mode: 'RECIPE_INSPECTION_MODE_COMPARE',
      recipe: {
        id: 'rec-1',
        targetNodeId: 'node-1',
        subGraphName: 'main',
        role: 'chat',
        intention: 'simple_chat',
        model: 'gemini-4-neon',
        thinking: 'low',
        contextStrategy: 'medium',
        routerMode: 'deterministic',
        routingReason: 'warm workspace prefix active',
        cacheAffinityHit: true,
        thinkState: 'concept',
        configScope: 'CONFIG_SCOPE_SPACE',
        tokenSummary: { totalTokens: 512, cachedTokens: 420 },
      },
      asSent: {
        persona: 'Sumerian scholar',
        catalyst: { role: 'user', content: 'Translate' },
      },
      delta: { identical: true },
    });
    expect(recipeCmp.mode).toBe('compare');
    expect(recipeCmp.recipe.configScope).toBe('space');
    expect(recipeCmp.recipe.intention).toBe('simple_chat');
    expect(recipeCmp.recipe.routerMode).toBe('deterministic');
    expect(recipeCmp.recipe.routingReason).toBe('warm workspace prefix active');
    expect(recipeCmp.recipe.cacheAffinityHit).toBe(true);
    expect(recipeCmp.recipe.tokenSummary.totalTokens).toBe(512);
    expect(recipeCmp.recipe.tokenSummary.cachedTokens).toBe(420);
    expect(recipeCmp.delta?.identical).toBe(true);
  });
});