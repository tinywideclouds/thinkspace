export enum EscalationFlow {
  UNSPECIFIED = 0,
  AUTO = 1,
  FANOUT = 2,
  GUIDED_EPIC = 3,
  EPIC = 4,
}

export interface SubmitPromptOptions {
  flowOverride?: EscalationFlow;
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