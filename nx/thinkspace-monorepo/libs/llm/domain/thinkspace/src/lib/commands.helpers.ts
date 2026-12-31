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

export function buildFallbackTagCommand(): ComposerCommand {
  return {
    id: 'cmd:tag',
    slash: '/tag',
    aliases: ['/tags'],
    label: 'Focus & Tags',
    description:
      'Manage 3-speed graph tags: switch epoch subjects, add fast turn tags, pin sticky branch lenses, or arm auto-tagging.',
    placeholder:
      'set <tags...> | fast <tags...> | update +add -drop | pin <tags...> | unpin <tags|all> | warm [N] [prompt]',
    kind: 'mode',
    requireArg: false,
    subcommands: [
      {
        id: 'cmd:tag:set',
        slash: '/tag set',
        label: 'Switch Epoch Tags',
        description:
          'Fence prior subject tags and start a new chapter/subject epoch (e.g. /tag set sinners, southern-gothic).',
        placeholder: 'Enter new epoch tags (comma-separated or [bracketed])...',
        kind: 'mode',
        requireArg: true,
      },
      {
        id: 'cmd:tag:fast',
        slash: '/tag fast',
        label: 'Add Fast Turn Tags',
        description:
          'Attach short-lived turn-local tags that recall context now and decay after 1-2 turns.',
        placeholder: 'Enter transient turn-local tags...',
        kind: 'mode',
        requireArg: true,
      },
      {
        id: 'cmd:tag:update',
        slash: '/tag update',
        label: 'Nudge Active Tags',
        description:
          'Add or drop specific tags without resetting current focus (e.g. +blues -noir).',
        placeholder: '+tag-to-add -tag-to-drop...',
        kind: 'mode',
        requireArg: true,
      },
      {
        id: 'cmd:tag:pin',
        slash: '/tag pin',
        label: 'Pin Branch Lenses',
        description:
          'Pin sticky branch tags (e.g. film, auth) that persist across topic switches and digest horizons.',
        placeholder: 'Enter sticky tags to pin on this branch...',
        kind: 'mode',
        requireArg: true,
      },
      {
        id: 'cmd:tag:unpin',
        slash: '/tag unpin',
        label: 'Unpin Branch Lenses',
        description: "Unpin specific sticky tags (or 'all') on this branch.",
        placeholder: "Enter pinned tags to remove (or 'all')...",
        kind: 'mode',
        requireArg: true,
      },
      {
        id: 'cmd:tag:warm',
        slash: '/tag warm',
        label: 'Warm-In Auto-Tagging (3 Turns)',
        description:
          'Arm live 3-speed tag evaluation on the next N turns (default 3; 0 to turn off).',
        placeholder:
          'Optional: [turns] and/or your next message to start warming immediately...',
        kind: 'mode',
        requireArg: false,
      },
    ],
  };
}

export function buildFallbackCommandsFromShortcuts(params: {
  shortcuts: ThinkStateShortcut[];
  hasChatRole: boolean;
  allowGuidedEpic: boolean;
  allowAgenticEpic: boolean;
}): ComposerCommand[] {
  const commands: ComposerCommand[] = [buildFallbackTagCommand()];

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