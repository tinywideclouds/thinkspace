import {
  ComposerCommand,
  ContextSource,
  EscalationFlow,
  SubmitPromptOptions,
  parseShortcutEscalationFlow,
  resolveTargetFlowName,
} from '@org/llm-core-facade';
import { matchSubmittedSlashCommand } from '../slash-command-drawer/slash-command-drawer.models';

export interface ChatInputSubmission extends SubmitPromptOptions {
  text: string;
}

export interface BuildChatInputSubmissionParams {
  rawText: string;
  activeCommand: ComposerCommand | null;
  shortcutPromptText: string;
  effectiveCommands: ComposerCommand[];
  phaseGateActive: boolean;
  hasChatRole: boolean;
  selectedRole: 'chat' | 'manager';
  stagedSources: ReadonlyArray<ContextSource>;
}

export interface BuildChatInputSubmissionResult {
  submission: ChatInputSubmission | null;
  matchedInlineTemplatePrompt?: string;
}

/**
 * Pure builder resolving a chat input submit attempt (handling staged commands, inline `/slash` tokens,
 * template instruction overrides, role toggles, and `!` attached context sources).
 */
export function buildChatInputSubmission(
  params: BuildChatInputSubmissionParams
): BuildChatInputSubmissionResult {
  let staged = params.activeCommand;
  let extra = params.rawText.trim();
  let matchedInlineTemplatePrompt: string | undefined;

  const sources = params.stagedSources;
  const contextSourcesOpt =
    sources.length > 0 ? { contextSources: [...sources] } : {};

  if (!staged && !params.phaseGateActive && extra.startsWith('/')) {
    const matched = matchSubmittedSlashCommand(params.effectiveCommands, extra);
    if (matched) {
      staged = matched.command;
      extra = matched.remainder;
      if (staged.kind === 'template') {
        matchedInlineTemplatePrompt = staged.prompt || '';
      }
    }
  }

  if (staged) {
    const flowOverride = parseShortcutEscalationFlow(staged.flow);
    const targetFlow = resolveTargetFlowName(staged.flow, flowOverride);

    if (staged.kind === 'template') {
      const coreText = (
        params.activeCommand?.id === staged.id
          ? params.shortcutPromptText
          : staged.prompt || ''
      ).trim();

      if (!coreText && !extra && sources.length === 0) {
        return { submission: null, matchedInlineTemplatePrompt };
      }

      return {
        matchedInlineTemplatePrompt,
        submission: {
          text: coreText,
          additionalContext: extra || undefined,
          roleOverride: staged.role || undefined,
          flowOverride: flowOverride !== EscalationFlow.UNSPECIFIED ? flowOverride : undefined,
          ...(targetFlow ? { targetFlow } : {}),
          ...contextSourcesOpt,
        },
      };
    }

    if ((staged.requireArg || !targetFlow) && !extra && sources.length === 0) {
      return { submission: null };
    }

    return {
      submission: {
        text: extra,
        roleOverride: staged.role || undefined,
        flowOverride: flowOverride !== EscalationFlow.UNSPECIFIED ? flowOverride : undefined,
        ...(targetFlow ? { targetFlow } : {}),
        ...contextSourcesOpt,
      },
    };
  }

  if (!extra && sources.length === 0) {
    return { submission: null };
  }

  const roleOverride =
    params.hasChatRole && params.selectedRole === 'manager' ? 'manager' : undefined;

  return {
    submission: {
      text: extra,
      roleOverride,
      ...contextSourcesOpt,
    },
  };
}