import { create } from '@bufbuild/protobuf';
import {
  ContextSource as ProtoContextSource,
  ContextSourceSchema,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import {
  BranchJoinMode,
  ContextSource,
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
  normalizeScaffoldDecision,
  parseShortcutEscalationFlow,
  resolveTargetFlowName,
} from '@org/llm-domain-chat';
import { ChallengeRetention } from '@org/llm-domain-thinkspace';
import {
  mapChallengeRetentionToProto,
  mapContextStrategyToProto,
  mapLocalVerifyLevelToProto,
} from '@org/llm-facade-thinkspace';
import { mapEpicPlanToProto } from './graph.mappers';
import {
  mapBranchJoinModeToProto,
  mapDelegationStrategyToProto,
  mapEscalationFlowToProto,
  mapModelFallbackActionToProto,
  mapModelFallbackScopeToProto,
  mapPhaseGateActionToProto,
  mapRecoveryActionToProto,
  mapRuntimeKindToProto,
} from './shared.mappers';

function mapContextSourcesToProto(sources?: ContextSource[]): ProtoContextSource[] {
  return (sources || [])
    .filter((s) => Boolean(s && s.url?.trim()))
    .map((s) => {
      const url = s.url.trim();
      const retrievalUrl = s.retrievalUrl?.trim() || url;
      return create(ContextSourceSchema, {
        kind: (s.kind || 'web').trim(),
        title: (s.title || '').trim(),
        url,
        retrievalUrl,
        description: (s.description || '').trim(),
      });
    });
}

export function buildSubmitPromptEvent(
  text: string,
  spaceId: string,
  chatId: string,
  options?: SubmitPromptOptions
): WSEvent {
  const resolvedEnum =
    options?.flowOverride ?? parseShortcutEscalationFlow(options?.targetFlow);
  const resolvedTargetFlow = resolveTargetFlowName(
    options?.targetFlow,
    options?.flowOverride
  );

  return create(WSEventSchema, {
    payload: {
      case: 'submitPrompt',
      value: {
        text,
        spaceId,
        chatId,
        flowOverride: mapEscalationFlowToProto(resolvedEnum),
        roleOverride: (options?.roleOverride || '').trim(),
        additionalContext: options?.additionalContext || '',
        targetFlow: resolvedTargetFlow,
        contextSources: mapContextSourcesToProto(options?.contextSources),
        contextStrategy: mapContextStrategyToProto(options?.contextStrategy),
        modelOverride: (options?.modelOverride || '').trim(),
        thinkingOverride: (options?.thinkingOverride || '').trim(),
      },
    },
  });
}

export function buildRetryTurnEvent(
  spaceId: string,
  chatId: string,
  targetEventId: string,
  options?: RetryTurnOptions
): WSEvent {
  const resolvedTargetFlow = resolveTargetFlowName(
    options?.targetFlow,
    options?.flowOverride
  );

  return create(WSEventSchema, {
    payload: {
      case: 'retryTurn',
      value: {
        spaceId,
        chatId,
        targetEventId,
        roleOverride: (options?.roleOverride || '').trim(),
        targetFlow: resolvedTargetFlow,
        contextStrategy: mapContextStrategyToProto(options?.contextStrategy),
        modelOverride: (options?.modelOverride || '').trim(),
        thinkingOverride: (options?.thinkingOverride || '').trim(),
      },
    },
  });
}

export function buildCancelTurnEvent(spaceId: string, chatId: string): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'cancelTurn',
      value: {
        spaceId,
        chatId,
      },
    },
  });
}

export function buildStartAsideEvent(
  spaceId: string,
  chatId: string,
  options?: StartAsideOptions
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'startAside',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        forkPoint: (options?.forkPoint || '').trim(),
        initialPrompt: options?.initialPrompt || '',
        contextSources: mapContextSourcesToProto(options?.contextSources),
        contextStrategy: mapContextStrategyToProto(options?.contextStrategy),
      },
    },
  });
}

export function buildSubmitAsidePromptEvent(
  spaceId: string,
  chatId: string,
  asideBranch: string,
  text: string,
  options?: SubmitAsidePromptOptions
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'submitAsidePrompt',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        asideBranch: asideBranch.trim(),
        text,
        additionalContext: options?.additionalContext || '',
        contextSources: mapContextSourcesToProto(options?.contextSources),
        contextStrategy: mapContextStrategyToProto(options?.contextStrategy),
        modelOverride: (options?.modelOverride || '').trim(),
        thinkingOverride: (options?.thinkingOverride || '').trim(),
      },
    },
  });
}

export function buildRejoinAsideEvent(
  spaceId: string,
  chatId: string,
  asideBranch: string,
  mode: BranchJoinMode = 'splice'
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'rejoinAside',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        asideBranch: asideBranch.trim(),
        mode: mapBranchJoinModeToProto(mode),
      },
    },
  });
}

export function buildCancelAsideTurnEvent(
  spaceId: string,
  chatId: string,
  asideBranch = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'cancelAsideTurn',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        asideBranch: asideBranch.trim(),
      },
    },
  });
}

export function buildParkAsideEvent(
  spaceId: string,
  chatId: string,
  asideBranch: string
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'parkAside',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        asideBranch: asideBranch.trim(),
      },
    },
  });
}

export function buildLoadHistoryEvent(
  spaceId: string,
  chatId: string,
  cursor: string,
  limit: number,
  digestLimit = 0
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'loadHistory',
      value: { spaceId, chatId, cursor, limit, digestLimit },
    },
  });
}

export function buildLoadSubGraphEvent(
  spaceId: string,
  chatId: string,
  graphId: string
): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'loadSubGraph', value: { spaceId, chatId, graphId } },
  });
}

export function buildForkChatEvent(
  spaceId: string,
  chatId: string,
  targetEventId: string
): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'forkChat', value: { spaceId, chatId, targetEventId } },
  });
}

export function buildInlineEditEvent(
  spaceId: string,
  chatId: string,
  targetEventId: string,
  newText: string
): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'inlineEdit', value: { spaceId, chatId, targetEventId, newText } },
  });
}

export function buildSwitchBranchEvent(
  spaceId: string,
  chatId: string,
  targetBranch: string
): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'switchBranch', value: { spaceId, chatId, targetBranch } },
  });
}

export function buildApproveContextEvent(
  approved: boolean,
  retainedFilePaths: string[] = [],
  retainedHistoryIndices: number[] = [],
  branchInstructions: Record<string, string> = {},
  retainedDigestIndices?: number[]
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'approveContext',
      value: {
        approved,
        retainedFilePaths,
        retainedHistoryIndices,
        branchInstructions,
        ...(retainedDigestIndices !== undefined
          ? { retainedDigestIndices: [...retainedDigestIndices] }
          : {}),
      },
    },
  });
}

export function buildSelectStrategyEvent(
  strategy: DelegationStrategy,
  autoAccept = false,
  challengeRetention: ChallengeRetention | '' = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'selectStrategy',
      value: {
        strategyId: mapDelegationStrategyToProto(strategy),
        autoAccept,
        challengeRetention: mapChallengeRetentionToProto(challengeRetention),
      },
    },
  });
}

export function buildReviewDecisionEvent(
  branch: string,
  accepted: boolean,
  reason = '',
  selectedBranches: string[] = []
): WSEvent {
  const cleanSelected = Array.from(
    new Set(selectedBranches.map((b) => b.trim()).filter(Boolean))
  );
  const primaryBranch = branch.trim() || cleanSelected[0] || '';
  if (accepted && primaryBranch && cleanSelected.length === 0) {
    cleanSelected.push(primaryBranch);
  }
  return create(WSEventSchema, {
    payload: {
      case: 'reviewDecision',
      value: {
        branch: accepted ? primaryBranch : '',
        accepted,
        reason,
        selectedBranches: accepted ? cleanSelected : [],
      },
    },
  });
}

export function buildScaffoldDecisionEvent(decision: ScaffoldDecisionInput): WSEvent {
  const normalized = normalizeScaffoldDecision(decision);
  return create(WSEventSchema, {
    payload: {
      case: 'scaffoldDecision',
      value: {
        approved: normalized.approved,
        selectedRuntime: mapRuntimeKindToProto(normalized.selectedRuntime),
        localVerify: mapLocalVerifyLevelToProto(normalized.localVerify),
        customConfigYaml: normalized.customConfigYaml || '',
      },
    },
  });
}

export function buildPhaseGateDecisionEvent(
  action: PhaseGateAction,
  guidance = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'phaseGateDecision',
      value: {
        action: mapPhaseGateActionToProto(action),
        guidance,
      },
    },
  });
}

export function buildPausePhaseGateEvent(paused: boolean): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'pausePhaseGate',
      value: { paused },
    },
  });
}

export function buildPlanReviewDecisionEvent(
  approved: boolean,
  tunedPlan?: EpicGraphPlan,
  reason = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'planReviewDecision',
      value: {
        approved,
        tunedPlan: mapEpicPlanToProto(tunedPlan),
        reason,
      },
    },
  });
}

export function buildModelFallbackDecisionEvent(
  action: ModelFallbackAction,
  scope: ModelFallbackScope | '' = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'modelFallbackDecision',
      value: {
        action: mapModelFallbackActionToProto(action),
        scope: mapModelFallbackScopeToProto(scope),
      },
    },
  });
}

export function buildFlowRecoveryDecisionEvent(
  decision: FlowRecoveryDecision
): WSEvent {
  const cleanIds = Array.from(
    new Set((decision.targetPackageIds ?? []).map((id) => id.trim()).filter(Boolean))
  );
  return create(WSEventSchema, {
    payload: {
      case: 'flowRecoveryDecision',
      value: {
        action: mapRecoveryActionToProto(decision.action),
        targetPackageIds: cleanIds,
        guidance: (decision.guidance || '').trim(),
        agentCount: decision.agentCount && decision.agentCount > 0 ? decision.agentCount : 0,
      },
    },
  });
}