export enum EscalationFlow {
  UNSPECIFIED = 0,
  AUTO = 1,
  FANOUT = 2,
  GUIDED_EPIC = 3,
  EPIC = 4,
}

export interface SubmitPromptOptions {
  flowOverride?: EscalationFlow;
  targetFlow?: string;
  roleOverride?: string;
  additionalContext?: string;
}

export function parseShortcutEscalationFlow(raw?: string): EscalationFlow {
  switch ((raw || '').trim().toLowerCase()) {
    case 'auto':
      return EscalationFlow.AUTO;
    case 'fanout':
      return EscalationFlow.FANOUT;
    case 'guided_epic':
    case 'guided':
      return EscalationFlow.GUIDED_EPIC;
    case 'epic':
      return EscalationFlow.EPIC;
    default:
      return EscalationFlow.UNSPECIFIED;
  }
}

export function resolveTargetFlowName(
  rawTargetFlow?: string,
  flowOverride?: EscalationFlow
): string {
  const trimmed = (rawTargetFlow || '').trim();
  if (trimmed) {
    const lower = trimmed.toLowerCase();
    if (lower === 'auto') {
      return '';
    }
    if (lower === 'guided') {
      return 'guided_epic';
    }
    return trimmed;
  }

  switch (flowOverride) {
    case EscalationFlow.FANOUT:
      return 'fanout';
    case EscalationFlow.GUIDED_EPIC:
      return 'guided_epic';
    case EscalationFlow.EPIC:
      return 'epic';
    default:
      return '';
  }
}