import {
  ComposerCommand,
  ThinkStateShortcut,
} from './models';

export function normalizeFallbackSlash(raw: string): string {
  const trimmed = raw.trim().toLowerCase().replace(/^\/+/, '');
  if (!trimmed || trimmed.includes('/') || trimmed.includes('\\')) {
    return '';
  }
  const slug = trimmed
    .replace(/[\s_]+/g, '-')
    .replace(/[^a-z0-9-]/g, '')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '');
  return slug ? `/${slug}` : '';
}

export function buildFallbackCommandsFromShortcuts(params: {
  shortcuts: ThinkStateShortcut[];
  hasChatRole: boolean;
  allowGuidedEpic: boolean;
  allowAgenticEpic: boolean;
}): ComposerCommand[] {
  const commands: ComposerCommand[] = [];

  if (params.allowGuidedEpic) {
    commands.push({
      id: 'flow:guided_epic',
      slash: '/guided',
      label: 'Guided Epic',
      description:
        'Compile a dependency-ordered multi-phase DAG that reports milestones and pauses between verified waves.',
      placeholder: 'Describe the multi-phase feature, audit, or refactoring goal...',
      kind: 'mode',
      flow: 'guided_epic',
      requireArg: false,
    });
  }

  if (params.allowAgenticEpic) {
    commands.push({
      id: 'flow:epic',
      slash: '/epic',
      label: 'Autonomous Epic',
      description:
        'Compile and execute a multi-wave dependency DAG autonomously through wave review to final staging.',
      placeholder: 'Describe the multi-wave objective...',
      kind: 'mode',
      flow: 'epic',
      requireArg: false,
    });
  }

  if (params.hasChatRole) {
    commands.push({
      id: 'role:architect',
      slash: '/architect',
      aliases: ['/plan'],
      label: 'Architect',
      description:
        'Route directly to the Lead Architect (manager) role to plan or delegate changes, skipping conversational triage.',
      placeholder: 'Describe what to plan, audit, or implement...',
      kind: 'mode',
      role: 'manager',
      requireArg: true,
    });
    commands.push({
      id: 'role:chat',
      slash: '/chat',
      label: 'Chat Advisor',
      description:
        'Keep this turn in fast conversational ideation mode without invoking the Architect.',
      placeholder: 'Ask a question or explore trade-offs...',
      kind: 'mode',
      role: 'chat',
      requireArg: true,
    });
  }

  for (const sc of params.shortcuts) {
    const slash = normalizeFallbackSlash(sc.slash || sc.id || sc.label);
    if (!slash) {
      continue;
    }
    const flow = sc.flow && sc.flow.toLowerCase() !== 'auto' ? sc.flow : undefined;
    if (flow === 'guided_epic' && !params.allowGuidedEpic) {
      continue;
    }
    if (flow === 'epic' && !params.allowAgenticEpic) {
      continue;
    }
    commands.push({
      id: `shortcut:${sc.id}`,
      slash,
      label: sc.label,
      description: sc.description || sc.prompt,
      placeholder: 'Add extra context, target files, or constraints... (optional)',
      kind: 'template',
      role: sc.role,
      flow,
      prompt: sc.prompt,
    });
  }

  return commands;
}