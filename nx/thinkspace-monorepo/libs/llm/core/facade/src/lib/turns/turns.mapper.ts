import { create } from '@bufbuild/protobuf';
import {
  AsideRejoined,
  AsideStarted,
  ContextSource as ProtoContextSource,
  ContextSourceSchema,
  EscalationFlow as ProtoEscalationFlow,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import { mapDigestMetaFromProto, normalizeBranchJoinMode } from '../graph/graph.mapper';
import { BranchJoinMode, DigestMeta } from '../graph/graph.models';
import {
  ContextSource,
  EscalationFlow,
  StartAsideOptions,
  SubmitAsidePromptOptions,
  SubmitPromptOptions,
  parseShortcutEscalationFlow,
  resolveTargetFlowName,
} from './turns.models';

export function mapEscalationFlowFromProto(flow: ProtoEscalationFlow): EscalationFlow {
  switch (flow) {
    case ProtoEscalationFlow.AUTO:
      return EscalationFlow.AUTO;
    case ProtoEscalationFlow.FANOUT:
      return EscalationFlow.FANOUT;
    case ProtoEscalationFlow.GUIDED_EPIC:
      return EscalationFlow.GUIDED_EPIC;
    case ProtoEscalationFlow.EPIC:
      return EscalationFlow.EPIC;
    default:
      return EscalationFlow.UNSPECIFIED;
  }
}

export function mapEscalationFlowToProto(flow: EscalationFlow): ProtoEscalationFlow {
  switch (flow) {
    case EscalationFlow.AUTO:
      return ProtoEscalationFlow.AUTO;
    case EscalationFlow.FANOUT:
      return ProtoEscalationFlow.FANOUT;
    case EscalationFlow.GUIDED_EPIC:
      return ProtoEscalationFlow.GUIDED_EPIC;
    case EscalationFlow.EPIC:
      return ProtoEscalationFlow.EPIC;
    case EscalationFlow.UNSPECIFIED:
      return ProtoEscalationFlow.UNSPECIFIED;
  }
}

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
        roleOverride: options?.roleOverride || '',
        additionalContext: options?.additionalContext || '',
        targetFlow: resolvedTargetFlow,
        contextSources: mapContextSourcesToProto(options?.contextSources),
      },
    },
  });
}

export function buildRetryTurnEvent(
  spaceId: string,
  chatId: string,
  targetEventId: string,
  options?: Pick<SubmitPromptOptions, 'roleOverride' | 'targetFlow' | 'flowOverride'>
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
        roleOverride: options?.roleOverride || '',
        targetFlow: resolvedTargetFlow,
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
        mode: normalizeBranchJoinMode(mode),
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

export function mapAsideStarted(proto: AsideStarted): {
  spaceId: string;
  chatId: string;
  asideBranch: string;
  forkPoint: string;
} {
  return {
    spaceId: proto.spaceId || '',
    chatId: proto.chatId || '',
    asideBranch: proto.asideBranch || '',
    forkPoint: proto.forkPoint || '',
  };
}

export function mapAsideRejoined(proto: AsideRejoined): {
  spaceId: string;
  chatId: string;
  asideBranch: string;
  parentBranch: string;
  joinNodeId: string;
  mode: BranchJoinMode;
  digests: DigestMeta[];
} {
  return {
    spaceId: proto.spaceId || '',
    chatId: proto.chatId || '',
    asideBranch: proto.asideBranch || '',
    parentBranch: proto.parentBranch || 'main',
    joinNodeId: proto.joinNodeId || '',
    mode: normalizeBranchJoinMode(proto.mode),
    digests: (proto.digests || []).map(mapDigestMetaFromProto),
  };
}