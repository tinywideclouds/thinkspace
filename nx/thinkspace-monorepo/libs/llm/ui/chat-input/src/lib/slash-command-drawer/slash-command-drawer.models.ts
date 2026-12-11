import { ComposerCommand, ThinkStateShortcut } from '@org/llm-domain-thinkspace';

export interface SlashFilterContext {
  token: string;
  query: string;
  parentCommand: ComposerCommand | null;
}

const SINGLE_SLASH_TYPING_REGEX = /^\/([a-zA-Z0-9_-]*)$/;
const SUBCOMMAND_TYPING_REGEX = /^(\/[a-zA-Z0-9_-]+)[ \t]+([a-zA-Z0-9_-]*)$/;
const SUBCOMMAND_AUTO_STAGE_REGEX = /^(\/[a-zA-Z0-9_-]+)[ \t]+([a-zA-Z0-9_-]+)[ \t]+([\s\S]*)$/;
const SINGLE_AUTO_STAGE_REGEX = /^(\/[a-zA-Z0-9_-]+)[ \t]+([\s\S]*)$/;
const SUBMIT_SUBCOMMAND_REGEX = /^(\/[a-zA-Z0-9_-]+)[ \t]+([a-zA-Z0-9_-]+)(?:[ \t]+([\s\S]*))?$/;
const SUBMIT_SINGLE_REGEX = /^(\/[a-zA-Z0-9_-]+)(?:[ \t]+([\s\S]*))?$/;

function slugifySegment(raw: string): string {
  return raw
    .trim()
    .toLowerCase()
    .replace(/[\s_]+/g, '-')
    .replace(/[^a-z0-9-]/g, '')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '');
}

export function normalizeSlashCommandToken(raw: string): string {
  const trimmed = (raw || '').trim();
  const withoutLeadingSlash = trimmed.replace(/^\/+/, '');
  if (
    !withoutLeadingSlash ||
    withoutLeadingSlash.includes('/') ||
    withoutLeadingSlash.includes('\\')
  ) {
    return '';
  }

  if (trimmed.startsWith('/') && /\s/.test(withoutLeadingSlash)) {
    const parts = withoutLeadingSlash.split(/\s+/).map(slugifySegment).filter(Boolean);
    if (parts.length === 2) {
      return `/${parts[0]} ${parts[1]}`;
    }
    return '';
  }

  const slug = slugifySegment(withoutLeadingSlash);
  return slug ? `/${slug}` : '';
}

function commandMatchesSingleToken(cmd: ComposerCommand, rawToken: string): boolean {
  const norm = normalizeSlashCommandToken(rawToken);
  if (!norm) {
    return false;
  }
  if (normalizeSlashCommandToken(cmd.slash) === norm) {
    return true;
  }
  return (cmd.aliases || []).some((alias) => normalizeSlashCommandToken(alias) === norm);
}

export function findTopLevelCommand(
  commands: ComposerCommand[],
  rawToken: string
): ComposerCommand | null {
  for (const cmd of commands) {
    if (commandMatchesSingleToken(cmd, rawToken)) {
      return cmd;
    }
  }
  return null;
}

function findMatchingSubcommand(
  parent: ComposerCommand,
  parentToken: string,
  subToken: string
): ComposerCommand | null {
  const subs = parent.subcommands ?? [];
  const normSubSlug = slugifySegment(subToken);
  if (!normSubSlug) {
    return null;
  }
  const combinedCandidate = normalizeSlashCommandToken(`${parentToken} ${normSubSlug}`);

  for (const sub of subs) {
    const normSubSlash = normalizeSlashCommandToken(sub.slash);
    if (normSubSlash === combinedCandidate || normSubSlash === `/${normSubSlug}`) {
      return sub;
    }
    const subTail = normSubSlash.split(' ').pop() || '';
    if (subTail === normSubSlug) {
      return sub;
    }
    if (
      (sub.aliases || []).some((alias) => {
        const normAlias = normalizeSlashCommandToken(alias);
        return (
          normAlias === combinedCandidate ||
          normAlias === `/${normSubSlug}` ||
          normAlias.split(' ').pop() === normSubSlug
        );
      })
    ) {
      return sub;
    }
  }
  return null;
}

/**
 * Resolves active slash-autocomplete state from raw textarea input.
 * Supports both top-level `/query` filtering and drilling into `parent.subcommands`
 * when rawInput matches a parent command (e.g. `/d` or `/d query`).
 */
export function resolveSlashContext(
  commands: ComposerCommand[],
  rawInput: string
): SlashFilterContext | null {
  if (!rawInput.startsWith('/')) {
    return null;
  }

  const subMatch = SUBCOMMAND_TYPING_REGEX.exec(rawInput);
  if (subMatch) {
    const parent = findTopLevelCommand(commands, subMatch[1]);
    if (parent?.subcommands && parent.subcommands.length > 0) {
      return {
        token: rawInput,
        query: subMatch[2] || '',
        parentCommand: parent,
      };
    }
    return null;
  }

  const singleMatch = SINGLE_SLASH_TYPING_REGEX.exec(rawInput);
  if (!singleMatch) {
    return null;
  }

  const query = singleMatch[1] || '';
  if (query) {
    const exactParent = findTopLevelCommand(commands, rawInput);
    if (exactParent?.subcommands && exactParent.subcommands.length > 0) {
      return {
        token: rawInput,
        query: '',
        parentCommand: exactParent,
      };
    }
  }

  return {
    token: singleMatch[0],
    query,
    parentCommand: null,
  };
}

/**
 * Detects when the user finishes typing an exact leaf command followed by a space
 * (e.g. `/plan refactor auth` or `/d slow `) so ChatInputComponent can auto-stage it.
 * Container commands with `subcommands` are never auto-staged on their first space.
 */
export function matchAutoStageSlashInput(
  commands: ComposerCommand[],
  rawInput: string
): { command: ComposerCommand; remainder: string } | null {
  if (!rawInput.startsWith('/')) {
    return null;
  }

  const subStageMatch = SUBCOMMAND_AUTO_STAGE_REGEX.exec(rawInput);
  if (subStageMatch) {
    const parent = findTopLevelCommand(commands, subStageMatch[1]);
    if (parent?.subcommands && parent.subcommands.length > 0) {
      const sub = findMatchingSubcommand(parent, subStageMatch[1], subStageMatch[2]);
      if (sub) {
        return {
          command: sub,
          remainder: subStageMatch[3],
        };
      }
      return null;
    }
  }

  const singleStageMatch = SINGLE_AUTO_STAGE_REGEX.exec(rawInput);
  if (!singleStageMatch) {
    return null;
  }

  const cmd = findTopLevelCommand(commands, singleStageMatch[1]);
  if (!cmd || (cmd.subcommands && cmd.subcommands.length > 0)) {
    return null;
  }

  return {
    command: cmd,
    remainder: singleStageMatch[2],
  };
}

/**
 * Resolves a raw submitted string starting with `/` against top-level leaf commands
 * and nested subcommands.
 */
export function matchSubmittedSlashCommand(
  commands: ComposerCommand[],
  rawText: string
): { command: ComposerCommand; remainder: string } | null {
  const trimmed = rawText.trim();
  if (!trimmed.startsWith('/')) {
    return null;
  }

  const subSubmitMatch = SUBMIT_SUBCOMMAND_REGEX.exec(trimmed);
  if (subSubmitMatch) {
    const parent = findTopLevelCommand(commands, subSubmitMatch[1]);
    if (parent?.subcommands && parent.subcommands.length > 0) {
      const sub = findMatchingSubcommand(parent, subSubmitMatch[1], subSubmitMatch[2]);
      if (sub) {
        return {
          command: sub,
          remainder: (subSubmitMatch[3] || '').trim(),
        };
      }
      return null;
    }
  }

  const singleSubmitMatch = SUBMIT_SINGLE_REGEX.exec(trimmed);
  if (!singleSubmitMatch) {
    return null;
  }

  const cmd = findTopLevelCommand(commands, singleSubmitMatch[1]);
  if (!cmd || (cmd.subcommands && cmd.subcommands.length > 0)) {
    return null;
  }

  return {
    command: cmd,
    remainder: (singleSubmitMatch[2] || '').trim(),
  };
}

export function buildComposerCommandsFromShortcuts(
  shortcuts: ThinkStateShortcut[],
  hasChatRole: boolean
): ComposerCommand[] {
  const out: ComposerCommand[] = [];

  if (hasChatRole) {
    out.push({
      id: 'role:architect',
      slash: '/architect',
      aliases: ['/plan'],
      label: 'Architect',
      description:
        'Route directly to the Lead Architect (manager) role to plan or delegate changes.',
      placeholder: 'Describe what to plan, audit, or implement...',
      kind: 'mode',
      role: 'manager',
      requireArg: true,
    });
    out.push({
      id: 'role:chat',
      slash: '/chat',
      aliases: [],
      label: 'Chat Advisor',
      description: 'Keep this turn in fast conversational ideation mode.',
      placeholder: 'Ask a question or explore trade-offs...',
      kind: 'mode',
      role: 'chat',
      requireArg: true,
    });
  }

  for (const sc of shortcuts) {
    const slash = normalizeSlashCommandToken(sc.slash || sc.id || sc.label);
    if (!slash) {
      continue;
    }
    const flow = sc.flow && sc.flow.toLowerCase() !== 'auto' ? sc.flow : undefined;
    out.push({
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

  return out;
}

function scoreCommandMatch(cmd: ComposerCommand, query: string): number {
  const bareSlash = cmd.slash.replace(/^\/+/, '').toLowerCase();
  const slashTokens = bareSlash.split(/\s+/).filter(Boolean);
  const aliasTokenSets = (cmd.aliases || []).map((a) =>
    a.replace(/^\/+/, '').toLowerCase().split(/\s+/).filter(Boolean)
  );
  const label = cmd.label.toLowerCase();
  const labelWords = label.split(/[\s:()-]+/).filter(Boolean);
  const flow = (cmd.flow || '').toLowerCase();
  const role = (cmd.role || '').toLowerCase();
  const desc = (cmd.description || '').toLowerCase();

  if (
    bareSlash === query ||
    slashTokens.includes(query) ||
    aliasTokenSets.some((tokens) => tokens.join(' ') === query || tokens.includes(query))
  ) {
    return 100;
  }

  if (
    bareSlash.startsWith(query) ||
    slashTokens.some((t) => t.startsWith(query)) ||
    aliasTokenSets.some(
      (tokens) => tokens.join(' ').startsWith(query) || tokens.some((t) => t.startsWith(query))
    )
  ) {
    return 85;
  }

  if (label.startsWith(query) || labelWords.some((w) => w.startsWith(query))) {
    return 75;
  }

  if (query.length < 3) {
    return 0;
  }

  if (
    bareSlash.includes(query) ||
    aliasTokenSets.some((tokens) => tokens.join(' ').includes(query))
  ) {
    return 65;
  }
  if (label.includes(query)) return 55;
  if (flow.includes(query) || role.includes(query)) return 45;
  if (desc.includes(query)) return 30;
  return 0;
}

/**
 * Returns ordered ComposerCommands matching rawQuery, grouping 'mode' commands
 * ahead of 'template' commands when rawQuery is empty.
 */
export function filterComposerCommands(
  commands: ComposerCommand[],
  rawQuery: string
): ComposerCommand[] {
  const query = rawQuery.trim().toLowerCase().replace(/^\/+/, '');
  if (!query) {
    const modes = commands.filter((cmd) => cmd.kind === 'mode');
    const templates = commands.filter((cmd) => cmd.kind === 'template');
    return [...modes, ...templates];
  }

  return commands
    .map((cmd, idx) => ({ cmd, idx, score: scoreCommandMatch(cmd, query) }))
    .filter((entry) => entry.score > 0)
    .sort((a, b) => (b.score !== a.score ? b.score - a.score : a.idx - b.idx))
    .map((entry) => entry.cmd);
}

export function findExactSlashCommand(
  commands: ComposerCommand[],
  rawToken: string
): ComposerCommand | null {
  const matched = matchSubmittedSlashCommand(commands, rawToken);
  if (matched && matched.remainder === '') {
    return matched.command;
  }
  return null;
}