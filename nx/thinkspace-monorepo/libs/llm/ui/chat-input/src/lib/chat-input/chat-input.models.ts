import {
  ContextSource,
  EscalationFlow,
  SubmitPromptOptions,
  parseShortcutEscalationFlow,
  resolveTargetFlowName,
} from '@org/llm-domain-chat';
import {
  ComposerCommand,
  ContextStrategy,
} from '@org/llm-domain-thinkspace';
import { matchSubmittedSlashCommand } from '../slash-command-drawer/slash-command-drawer.models';

export const ASIDE_COMMAND_ID = 'mode:aside';

export const ASIDE_COMPOSER_COMMAND: ComposerCommand = {
  id: ASIDE_COMMAND_ID,
  slash: '/aside',
  label: 'Aside',
  description:
    'Explore a dependent side question off the main context (ignored by default; optional Digest or Keep Context).',
  placeholder:
    'Ask an aside question... (Backspace or × to return to main chat)',
  kind: 'mode',
  flow: 'aside',
  requireArg: true,
};

export function isAsideComposerCommand(cmd: ComposerCommand | null | undefined): boolean {
  if (!cmd) {
    return false;
  }
  return (
    cmd.id === ASIDE_COMMAND_ID ||
    cmd.slash.trim().toLowerCase() === '/aside' ||
    (cmd.flow || '').trim().toLowerCase() === 'aside'
  );
}

export function isPrefixDispatchedModeCommand(
  cmd: ComposerCommand,
  resolvedTargetFlow: string
): boolean {
  if (cmd.kind !== 'mode' || isAsideComposerCommand(cmd)) {
    return false;
  }
  return !resolvedTargetFlow && !(cmd.role || '').trim();
}

export interface ChatInputSubmission extends SubmitPromptOptions {
  text: string;
  isAside?: boolean;
}

export interface BuildChatInputSubmissionParams {
  rawText: string;
  activeCommand: ComposerCommand | null;
  shortcutPromptText: string;
  effectiveCommands: ComposerCommand[];
  phaseGateActive: boolean;
  hasChatRole: boolean;
  selectedRole: 'auto' | 'chat' | 'manager';
  contextStrategy?: ContextStrategy;
  modelOverride?: string;
  thinkingOverride?: string;
  stagedSources: ReadonlyArray<ContextSource>;
}

export interface BuildChatInputSubmissionResult {
  submission: ChatInputSubmission | null;
  matchedInlineTemplatePrompt?: string;
}

export function buildChatInputSubmission(
  params: BuildChatInputSubmissionParams
): BuildChatInputSubmissionResult {
  let staged = params.activeCommand;
  let extra = params.rawText.trim();
  let matchedInlineTemplatePrompt: string | undefined;

  const sources = params.stagedSources;
  const contextSourcesOpt =
    sources.length > 0 ? { contextSources: [...sources] } : {};

  const cleanStrategy =
    params.contextStrategy && params.contextStrategy !== 'auto'
      ? params.contextStrategy
      : undefined;
  const cleanModel = (params.modelOverride || '').trim() || undefined;
  const cleanThinking = (params.thinkingOverride || '').trim() || undefined;

  const dispatchOverridesOpt = {
    ...(cleanStrategy ? { contextStrategy: cleanStrategy } : {}),
    ...(cleanModel ? { modelOverride: cleanModel } : {}),
    ...(cleanThinking ? { thinkingOverride: cleanThinking } : {}),
  };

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
    if (isAsideComposerCommand(staged)) {
      if (!extra && sources.length === 0) {
        return { submission: null };
      }
      return {
        submission: {
          text: extra,
          isAside: true,
          ...dispatchOverridesOpt,
          ...contextSourcesOpt,
        },
      };
    }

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
          ...dispatchOverridesOpt,
          ...contextSourcesOpt,
        },
      };
    }

    if (isPrefixDispatchedModeCommand(staged, targetFlow)) {
      if (staged.requireArg && !extra) {
        return { submission: null };
      }
      const slashPrefix = staged.slash.trim();
      const fullCommandText = extra ? `${slashPrefix} ${extra}` : slashPrefix;
      return {
        submission: {
          text: fullCommandText,
          roleOverride: undefined,
          ...dispatchOverridesOpt,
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
        ...dispatchOverridesOpt,
        ...contextSourcesOpt,
      },
    };
  }

  if (!extra && sources.length === 0) {
    return { submission: null };
  }

  let roleOverride: string | undefined;
  if (params.selectedRole === 'manager') {
    roleOverride = 'manager';
  } else if (params.hasChatRole && params.selectedRole === 'chat') {
    roleOverride = 'chat';
  }

  return {
    submission: {
      text: extra,
      roleOverride,
      ...dispatchOverridesOpt,
      ...contextSourcesOpt,
    },
  };
}