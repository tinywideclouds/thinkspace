import { Injectable, signal } from '@angular/core';
import {
  ChallengeRetention,
  ChallengeTrigger,
  ChatMeta,
  ComposerCommand,
  DEFAULT_SPACE_SETTINGS,
  Space,
  SpaceSettings,
  ThinkStateShortcut,
} from '@org/llm-domain-thinkspace';
import rawMockGraph from './mock-graph.json';

interface MockGraphScenariosShape {
  scenarios?: Record<string, unknown[]>;
}

const mockGraphScenarios = (rawMockGraph as unknown as MockGraphScenariosShape).scenarios ?? {};

const MOCK_GOLANG_SHORTCUTS: ThinkStateShortcut[] = [
  {
    id: 'explore_fanout',
    label: 'Explore (2x)',
    description: 'Pre-materialize a 2-branch FanOut blueprint with context & gate inspection',
    role: 'manager',
    flow: 'fanout',
    prompt:
      'Explore two competing approaches for extracting the pure projection layer in src/projection.go.',
  },
  {
    id: 'review_codebase',
    label: 'Review',
    description: 'Audit architecture, boundaries, and code quality',
    role: 'manager',
    flow: 'auto',
    prompt:
      'We have reached a milestone and want to review the Go codebase in our active focus. Audit package boundaries, error handling, and structural cleanliness, then summarize findings and propose concrete improvements.',
  },
  {
    id: 'review_tests',
    label: 'Review Tests',
    description: 'Create a phased plan to check and expand unit & integration tests',
    role: 'manager',
    flow: 'guided_epic',
    prompt:
      'We have reached a milestone and now want to review testing across the codebase. Create a comprehensive Guided Epic plan to audit coverage gaps and add idiomatic, additive unit and integration tests without deleting existing assertions.',
  },
  {
    id: 'guided_refactor',
    label: 'Refactor',
    description: 'Draft a timeline-paced multi-phase refactoring plan',
    role: 'manager',
    flow: 'guided_epic',
    prompt:
      'Draft a clean, phased Guided Epic refactoring plan for the packages in focus. Keep shared contracts in early phases, keep concurrent packages strictly disjoint across files, and verify compilation and tests after every phase.',
  },
];

const MOCK_CONCEPT_SHORTCUTS: ThinkStateShortcut[] = [
  {
    id: 'review_docs',
    label: 'Review Docs',
    description: 'Audit consistency and gaps across Markdown specifications',
    role: 'manager',
    flow: 'auto',
    prompt:
      'Review the current Markdown documents in our workspace for conceptual consistency, missing edge cases, and taxonomy alignment, then summarize findings.',
  },
  {
    id: 'draft_spec_suite',
    label: 'Spec Plan',
    description: 'Create a phased Guided Epic plan for a specification suite',
    role: 'manager',
    flow: 'guided_epic',
    prompt:
      'We have enough clarity to structure a formal specification suite. Create a phased Guided Epic plan ordering foundational overview and glossary documents before detailed component specs.',
  },
];

const KNOWN_SCENARIO_META: Record<string, { label: string; description: string }> = {
  delayed: {
    label: 'Delayed Stream',
    description: '5s delayed response testing scroll-lock and the "New Messages ↓" pill.',
  },
  'fanout-blueprint': {
    label: 'FanOut Blueprint (Scripted)',
    description: 'Scripted 2-branch FanOut blueprint review followed by strategy selection.',
  },
  'linked-file': {
    label: 'Linked File Delta',
    description: 'Model response followed by a linked src/user.go FileDelta card.',
  },
  'load-completed-flow': {
    label: 'Completed Flow & Diffs',
    description: 'Completed 2-agent flow card with inspectable subgraph and real file diffs.',
  },
  'multi-agent-failure': {
    label: 'Multi-Agent Failure',
    description: '2 parallel agents where pool-manager fails Go build verification.',
  },
  'multi-agent-success': {
    label: 'Multi-Agent Success',
    description: '2 parallel JWT agents passing verification into the strategy gate.',
  },
  paginate: {
    label: 'History Pagination',
    description: 'Seeds 12 historical turns (page size 3) to test scroll-up cursor pagination.',
  },
  slow: {
    label: 'Slow Streaming',
    description: 'Multi-chunk streaming response testing prompt-top viewport anchoring.',
  },
  'stream-flow': {
    label: 'Live SubGraph Stream',
    description: 'Live parallel frontend + backend subgraph node streaming.',
  },
  transition: {
    label: 'ThinkState Transition',
    description: 'Workspace transition gate from intake/chat into the golang ThinkState.',
  },
  'update-file': {
    label: 'Standalone File Delta',
    description: 'Streams a standalone FileDelta card updating src/main.go.',
  },
};

function humanizeScenarioKey(key: string): string {
  return key
    .split(/[-_]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ');
}

function safeNowIso(): string {
  if (typeof Temporal !== 'undefined' && Temporal.Now?.instant) {
    return Temporal.Now.instant().toString();
  }
  return new Date().toISOString();
}

function buildMockDebugCommand(): ComposerCommand {
  const interactiveSubcommands: ComposerCommand[] = [
    {
      id: 'debug:guided-epic',
      slash: '/d guided-epic',
      aliases: ['/debug guided-epic', '/d epic'],
      label: 'Guided Epic (Interactive)',
      description:
        'Full 4-wave Guided Epic simulator with blueprint tuning, wave_reviewer rework, and timed phase gates.',
      placeholder: 'Press Enter or click Send to launch Guided Epic simulation...',
      kind: 'mode',
      flow: 'debug:guided-epic',
      requireArg: false,
    },
    {
      id: 'debug:fanout',
      slash: '/d fanout',
      aliases: ['/debug fanout', '/d blueprint'],
      label: 'FanOut (Interactive)',
      description:
        'Interactive 2-branch FanOut with worker context review, blindfolded challenger, synthesis, and roster review.',
      placeholder: 'Press Enter or click Send to launch FanOut simulation...',
      kind: 'mode',
      flow: 'debug:fanout',
      requireArg: false,
    },
  ];

  const dynamicKeys = Object.keys(mockGraphScenarios).sort((a, b) => a.localeCompare(b));
  const scriptedSubcommands: ComposerCommand[] = dynamicKeys.map((key) => {
    const meta = KNOWN_SCENARIO_META[key];
    return {
      id: `debug:${key}`,
      slash: `/d ${key}`,
      aliases: [`/debug ${key}`],
      label: meta?.label ?? humanizeScenarioKey(key),
      description:
        meta?.description ?? `Play scripted mock scenario "${key}" from mock-graph.json.`,
      placeholder: `Press Enter or click Send to play "${key}"...`,
      kind: 'mode',
      flow: `debug:${key}`,
      requireArg: false,
    };
  });

  return {
    id: 'mock:debug',
    slash: '/d',
    aliases: ['/debug'],
    label: 'Debug Scenarios',
    description: 'Browse scripted and interactive mock scenarios available in mock mode.',
    kind: 'mode',
    subcommands: [...interactiveSubcommands, ...scriptedSubcommands],
  };
}

@Injectable({ providedIn: 'root' })
export class MockThinkspaceStateService {
  private chatSeq = 2;

  public activeSpaceId = signal<string | null>('project-alpha');
  public activeChatId = signal<string | null>('chat-1');

  public spaces = signal<Space[]>([
    { id: 'project-alpha', name: 'Alpha Project (Go Mock)', isConfigured: true },
    { id: 'project-beta', name: 'Beta Project (Concept Mock)', isConfigured: true },
  ]);

  public chats = signal<ChatMeta[]>([
    {
      id: 'chat-1',
      name: 'Refactoring Timeline',
      createdAt: safeNowIso(),
    },
    {
      id: 'chat-2',
      name: 'Database Migration',
      createdAt: safeNowIso(),
    },
  ]);

  public spaceSettings = signal<SpaceSettings>({ ...DEFAULT_SPACE_SETTINGS });
  public activeThinkState = signal<string>('golang');
  public hasChatRole = signal<boolean>(true);
  public supportsChallenge = signal<boolean>(true);
  public defaultChallengeTrigger = signal<ChallengeTrigger | ''>('on_demand');
  public defaultChallengeRetention = signal<ChallengeRetention | ''>('keep_on_fix');
  public shortcuts = signal<ThinkStateShortcut[]>(MOCK_GOLANG_SHORTCUTS);
  public commands = signal<ComposerCommand[]>([]);

  constructor() {
    this.rebuildCommands();
  }

  public async loadSpaces(): Promise<void> {
    console.log('[MockThinkspaceStateService] Intercepted loadSpaces()');
  }

  public async loadChats(
    spaceId: string,
    preferredChatId?: string | null
  ): Promise<void> {
    this.activeSpaceId.set(spaceId);
    if (preferredChatId && this.chats().some((c) => c.id === preferredChatId)) {
      this.activeChatId.set(preferredChatId);
    } else if (!this.activeChatId() && this.chats().length > 0) {
      this.activeChatId.set(this.chats()[0].id);
    }
    const isConceptSpace = spaceId === 'project-beta';
    this.applyThinkState(isConceptSpace ? 'concept' : 'golang');
    console.log(`[MockThinkspaceStateService] Intercepted loadChats(${spaceId})`);
  }

  public async createChat(name: string): Promise<void> {
    this.chatSeq += 1;
    const newChat: ChatMeta = {
      id: `chat-${this.chatSeq}`,
      name: name.trim() || 'New Mock Chat',
      createdAt: safeNowIso(),
    };
    this.chats.update((current) => [newChat, ...current]);
    this.activeChatId.set(newChat.id);
  }

  public async loadSpaceSettings(_spaceId?: string): Promise<SpaceSettings> {
    return this.spaceSettings();
  }

  public async updateSpaceSettings(
    settings: SpaceSettings,
    _spaceId?: string
  ): Promise<SpaceSettings> {
    this.spaceSettings.set({ ...settings });
    this.rebuildCommands();
    return this.spaceSettings();
  }

  public async loadShortcuts(options?: {
    spaceId?: string;
    chatId?: string | null;
    thinkState?: string;
  }): Promise<ThinkStateShortcut[]> {
    if (options?.thinkState) {
      this.applyThinkState(options.thinkState);
    } else if (options?.spaceId) {
      this.applyThinkState(options.spaceId === 'project-beta' ? 'concept' : 'golang');
    } else {
      this.rebuildCommands();
    }
    return this.shortcuts();
  }

  private applyThinkState(thinkState: string): void {
    const isGolang = thinkState === 'golang';
    this.activeThinkState.set(thinkState);
    this.hasChatRole.set(thinkState !== 'intake');
    this.supportsChallenge.set(isGolang);
    this.defaultChallengeTrigger.set(isGolang ? 'on_demand' : '');
    this.defaultChallengeRetention.set(isGolang ? 'keep_on_fix' : '');
    this.shortcuts.set(isGolang ? MOCK_GOLANG_SHORTCUTS : MOCK_CONCEPT_SHORTCUTS);
    this.rebuildCommands();
  }

  private rebuildCommands(): void {
    const settings = this.spaceSettings();
    const hasChat = this.hasChatRole();
    const currentShortcuts = this.shortcuts();

    const modes: ComposerCommand[] = [];
    if (settings.allowGuidedEpic) {
      modes.push({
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
    if (settings.allowAgenticEpic) {
      modes.push({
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
    modes.push({
      id: 'flow:fanout',
      slash: '/fanout',
      aliases: ['/flow'],
      label: 'Parallel FanOut',
      description:
        'Launch the interactive 2-branch FanOut blueprint & diamond verification simulator.',
      placeholder: 'Describe what competing approaches to explore...',
      kind: 'mode',
      flow: 'fanout',
      requireArg: false,
    });

    if (hasChat) {
      modes.push({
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
      modes.push({
        id: 'role:chat',
        slash: '/chat',
        label: 'Chat Advisor',
        description: 'Keep this turn in fast conversational ideation mode.',
        placeholder: 'Ask a question or explore trade-offs...',
        kind: 'mode',
        role: 'chat',
        requireArg: true,
      });
    }

    modes.push(buildMockDebugCommand());

    const templates: ComposerCommand[] = currentShortcuts
      .filter((sc) => {
        if (sc.flow === 'guided_epic' && !settings.allowGuidedEpic) return false;
        if (sc.flow === 'epic' && !settings.allowAgenticEpic) return false;
        return true;
      })
      .map((sc) => ({
        id: `shortcut:${sc.id}`,
        slash: `/${sc.id.replace(/_/g, '-')}`,
        label: sc.label,
        description: sc.description || sc.prompt,
        placeholder: 'Add extra context, target files, or constraints... (optional)',
        kind: 'template' as const,
        role: sc.role,
        flow: sc.flow && sc.flow !== 'auto' ? sc.flow : undefined,
        prompt: sc.prompt,
      }));

    this.commands.set([...modes, ...templates]);
  }
}