import { create } from '@bufbuild/protobuf';
import {
  ContextSourceSchema,
  EscalationFlow as ProtoEscalationFlow,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import {
  EscalationFlow,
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
  const protoSources = (options?.contextSources || [])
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

  return create(WSEventSchema, {
    payload: {
      case: 'submitPrompt',
      value: {
        text,
        spaceId,
        chatId,
        flowOverride: resolvedEnum as unknown as ProtoEscalationFlow,
        roleOverride: options?.roleOverride || '',
        additionalContext: options?.additionalContext || '',
        targetFlow: resolvedTargetFlow,
        contextSources: protoSources,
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