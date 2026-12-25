import { Injectable, computed, signal } from '@angular/core';
import {
  ChallengeRetention,
  ChallengeTrigger,
  ChatMeta,
  ComposerCommand,
  ContainerReadinessStatus,
  CreateChatInput,
  CreateSpaceInput,
  DEFAULT_SPACE_SETTINGS,
  SaveThinkStateConfigRequest,
  Space,
  SpaceSettings,
  ThinkStateScaffoldSpec,
  ThinkStateShortcut,
  ComposerModePreset, ContextStrategy, buildFallbackModePresets, normalizeContextStrategy,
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

function slugifyMockId(raw: string, fallback: string): string {
  const slug = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48);
  return slug || fallback;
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
  private spaceSeq = 2;

  private readonly chatsBySpace = new Map<string, ChatMeta[]>([
    [
      'project-alpha',
      [
        {
          id: 'chat-1',
          name: 'Refactoring Timeline',
          createdAt: safeNowIso(),
          sourceRoot: 'main',
          activeThinkState: 'golang',
          activeBranch: 'main',
        },
        {
          id: 'chat-2',
          name: 'Frontend Signals UI',
          createdAt: safeNowIso(),
          sourceRoot: 'ng-ui',
          activeThinkState: 'typescript',
          activeBranch: 'main',
        },
      ],
    ],
    [
      'project-beta',
      [
        {
          id: 'beta-chat-1',
          name: 'Architecture Notes',
          createdAt: safeNowIso(),
          sourceRoot: 'main',
          activeThinkState: 'concept',
          activeBranch: 'main',
        },
      ],
    ],
  ]);

  public supportedThinkStates = signal<string[]>([
    'concept',
    'golang',
    'typescript',
    'angular',
  ]);

  public activeSpaceId = signal<string | null>('project-alpha');
  public activeChatId = signal<string | null>('chat-1');

  public spaces = signal<Space[]>([
    { id: 'project-alpha', name: 'Alpha Project (Polyglot Mock)', isConfigured: true },
    { id: 'project-beta', name: 'Beta Project (Concept Mock)', isConfigured: true },
  ]);

  public chats = signal<ChatMeta[]>([
    ...(this.chatsBySpace.get('project-alpha') ?? []),
  ]);

  public activeChat = computed<ChatMeta | null>(() => {
    const id = this.activeChatId();
    if (!id) {
      return null;
    }
    return this.chats().find((c) => c.id === id) ?? null;
  });

  public activeChatSourceRoot = computed<string>(() => {
    const raw = (this.activeChat()?.sourceRoot || '').trim();
    return raw || 'main';
  });

  public spaceSettings = signal<SpaceSettings>({ ...DEFAULT_SPACE_SETTINGS });
  public activeThinkState = signal<string>('golang');
  public hasChatRole = signal<boolean>(true);
  public supportsChallenge = signal<boolean>(true);
  public defaultChallengeTrigger = signal<ChallengeTrigger | ''>('on_demand');
  public defaultChallengeRetention = signal<ChallengeRetention | ''>('keep_on_fix');
  public shortcuts = signal<ThinkStateShortcut[]>(MOCK_GOLANG_SHORTCUTS);
  public commands = signal<ComposerCommand[]>([]);

  public modePresets = signal<ComposerModePreset[]>([
    {
      id: 'auto',
      label: 'Auto',
      description: 'Fast Chat (gemini-4-neon) with automatic escalation to Architect (gemini-4-carbon)',
      defaultStrategy: 'medium',
    },
    {
      id: 'chat',
      label: 'Chat',
      description: 'Fast conversational advisor without automatic Architect escalation',
      role: 'chat',
      model: 'gemini-4-neon',
      thinking: 'low',
      defaultStrategy: 'medium',
    },
    {
      id: 'architect',
      label: 'Architect',
      description: 'Deep architectural reasoning, planning, and workspace delegation',
      role: 'manager',
      model: 'gemini-4-carbon',
      thinking: 'high',
      defaultStrategy: 'long',
    },
  ]);
  public selectedModePresetId = signal<string>('auto');
  public selectedContextStrategy = signal<ContextStrategy>('auto');

  public activeModePreset = computed<ComposerModePreset>(() => {
    const presets = this.modePresets();
    const selectedId = this.selectedModePresetId();
    return presets.find((p) => p.id === selectedId) ?? presets[0] ?? buildFallbackModePresets(true)[0];
  });

  public effectiveContextStrategy = computed<ContextStrategy>(() => {
    const explicit = this.selectedContextStrategy();
    if (explicit !== 'auto') {
      return explicit;
    }
    return this.activeModePreset().defaultStrategy ?? (this.hasChatRole() ? 'medium' : 'long');
  });

  public setModePreset(presetId: string): void {
    const trimmed = (presetId || '').trim() || 'auto';
    const exists = this.modePresets().some((p) => p.id === trimmed);
    this.selectedModePresetId.set(exists ? trimmed : 'auto');
  }

  public setContextStrategy(strategy: ContextStrategy | string): void {
    this.selectedContextStrategy.set(normalizeContextStrategy(strategy) ?? 'auto');
  }

  public resetComposerSelections(): void {
    this.selectedModePresetId.set('auto');
    this.selectedContextStrategy.set('auto');
  }

  public activeScaffoldSpec = signal<ThinkStateScaffoldSpec | null>(null);
  public containerReadiness = signal<ContainerReadinessStatus | null>(null);
  public isPreparingContainer = signal<boolean>(false);

  constructor() {
    this.rebuildCommands();
  }

  public async loadAppConfig(): Promise<string[]> {
    return this.supportedThinkStates();
  }

  public async loadSpaces(): Promise<void> {
    console.log('[MockThinkspaceStateService] Intercepted loadSpaces()');
  }

  public async createSpace(
    input: CreateSpaceInput,
    options?: { createInitialChat?: boolean; initialChatName?: string }
  ): Promise<{ space: Space; initialChat: ChatMeta | null } | null> {
    this.spaceSeq += 1;
    const baseId = slugifyMockId(input.id || input.name, `mock-space-${this.spaceSeq}`);
    const uniqueId = this.spaces().some((s) => s.id === baseId)
      ? `${baseId}-${this.spaceSeq}`
      : baseId;

    const createdSpace: Space = {
      id: uniqueId,
      name: input.name.trim() || uniqueId,
      isConfigured: Boolean(input.thinkState),
    };

    this.spaces.update((curr) => [...curr, createdSpace]);
    this.chatsBySpace.set(uniqueId, []);
    this.activeSpaceId.set(uniqueId);
    this.chats.set([]);
    this.activeChatId.set(null);
    this.activeScaffoldSpec.set(null);
    this.containerReadiness.set(null);
    this.isPreparingContainer.set(false);

    if (input.thinkState) {
      this.applyThinkState(input.thinkState);
    }

    let initialChat: ChatMeta | null = null;
    if (options?.createInitialChat) {
      initialChat = await this.createChat({
        name: options.initialChatName || 'New Conversation',
        ...(input.thinkState ? { activeThinkState: input.thinkState } : {}),
      });
    }

    return { space: createdSpace, initialChat };
  }

  public async loadChats(
    spaceId: string,
    preferredChatId?: string | null
  ): Promise<void> {
    this.activeSpaceId.set(spaceId);
    const spaceChats = [...(this.chatsBySpace.get(spaceId) ?? [])];
    this.chats.set(spaceChats);

    const resolvedChatId =
      preferredChatId && spaceChats.some((c) => c.id === preferredChatId)
        ? preferredChatId
        : spaceChats.length > 0
          ? spaceChats[0].id
          : null;
    this.activeChatId.set(resolvedChatId);

    const selectedChat = spaceChats.find((c) => c.id === resolvedChatId);
    const fallbackState = spaceId === 'project-beta' ? 'concept' : 'golang';
    this.applyThinkState(selectedChat?.activeThinkState || fallbackState);
    console.log(`[MockThinkspaceStateService] Intercepted loadChats(${spaceId})`);
  }

  public async createChat(input: string | CreateChatInput): Promise<ChatMeta | null> {
    const spaceId = this.activeSpaceId();
    if (!spaceId) {
      return null;
    }

    this.chatSeq += 1;
    const opts: CreateChatInput = typeof input === 'string' ? { name: input } : input;
    const sourceRoot = (opts.sourceRoot || '').trim() || 'main';
    const thinkState =
      (opts.activeThinkState || '').trim() || this.activeThinkState() || 'golang';

    const newChat: ChatMeta = {
      id: `chat-${this.chatSeq}`,
      name: (opts.name || '').trim() || `New Conversation (${this.chatSeq})`,
      createdAt: safeNowIso(),
      sourceRoot,
      activeThinkState: thinkState,
      activeBranch: 'main',
    };

    const updated = [newChat, ...(this.chatsBySpace.get(spaceId) ?? [])];
    this.chatsBySpace.set(spaceId, updated);
    this.chats.set(updated);
    this.activeChatId.set(newChat.id);
    this.applyThinkState(thinkState);
    return newChat;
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
    sourceRoot?: string;
  }): Promise<ThinkStateShortcut[]> {
    if (options?.thinkState) {
      this.applyThinkState(options.thinkState);
    } else if (options?.chatId) {
      const chat = this.chats().find((c) => c.id === options.chatId);
      if (chat?.activeThinkState) {
        this.applyThinkState(chat.activeThinkState);
      } else {
        this.rebuildCommands();
      }
    } else if (options?.spaceId) {
      this.applyThinkState(options.spaceId === 'project-beta' ? 'concept' : 'golang');
    } else {
      this.rebuildCommands();
    }
    return this.shortcuts();
  }

  public async loadScaffoldSpec(
    thinkState?: string,
    spaceId?: string,
    sourceRoot?: string
  ): Promise<ThinkStateScaffoldSpec | null> {
    const targetSpace = spaceId || this.activeSpaceId() || 'project-alpha';
    const targetState = (thinkState || this.activeThinkState() || 'golang').trim();
    const targetRoot = (sourceRoot || this.activeChatSourceRoot() || 'main').trim();
    const isContainerState = targetState === 'typescript' || targetState === 'angular';

    const defaultYaml = `${targetState}:\n  version: 3\n  type: "thinkstate"\n  runtime: "${
      isContainerState ? 'container' : 'local'
    }"\n  local_verify: "safe"\n  name: "${targetState}"\n`;

    const verifyCmds = isContainerState
      ? ['npx tsc --noEmit', 'npx vitest run']
      : ['go build ./...', 'go test ./...'];
    const safeCmds = isContainerState ? ['npx tsc --noEmit'] : ['go build ./...'];
    const skippedInSafe = isContainerState ? ['npx vitest run'] : ['go test ./...'];

    const spec: ThinkStateScaffoldSpec = {
      spaceId: targetSpace,
      sourceRoot: targetRoot,
      thinkState: targetState,
      hasToolchain: targetState !== 'concept',
      recommendedRuntime: isContainerState ? 'container' : 'local',
      currentRootRuntime: isContainerState ? 'container' : 'local',
      recommendedLocalVerify: 'safe',
      currentLocalVerify: 'safe',
      scaffoldDirectories: isContainerState ? ['src', 'e2e'] : ['cmd', 'internal'],
      configTargetPath: `/mock/${targetSpace}/chats/configs/${targetState}.yaml`,
      configExistsOnDisk: true,
      configYaml: defaultYaml,
      defaultConfigYaml: defaultYaml,
      container: {
        supported: isContainerState || targetState === 'golang',
        state: 'ready',
        ready: true,
        ...(isContainerState || targetState === 'golang'
          ? { image: `thinkspace/${targetState}-plugin:latest` }
          : {}),
        supportsChallenge: true,
        requirements: [
          { id: 'docker', name: 'Docker Engine', satisfied: true, detail: 'Mock Docker 27.x' },
        ],
        activeCommands: verifyCmds,
      },
      localProfiles: [
        {
          level: 'none',
          ready: true,
          supportsChallenge: false,
          requirements: [],
          activeCommands: [],
          skippedCommands: verifyCmds,
        },
        {
          level: 'safe',
          ready: true,
          supportsChallenge: false,
          requirements: [],
          activeCommands: safeCmds,
          skippedCommands: skippedInSafe,
        },
        {
          level: 'full',
          ready: true,
          supportsChallenge: true,
          requirements: [],
          activeCommands: verifyCmds,
          skippedCommands: [],
        },
      ],
    };

    this.activeScaffoldSpec.set(spec);
    return spec;
  }

  public async saveScaffoldConfig(
    thinkState: string,
    req: SaveThinkStateConfigRequest,
    spaceId?: string
  ): Promise<ThinkStateScaffoldSpec | null> {
    const targetSpace = spaceId || this.activeSpaceId() || 'project-alpha';
    const targetRoot = (req.sourceRoot || this.activeChatSourceRoot() || 'main').trim();
    const base =
      this.activeScaffoldSpec() ??
      (await this.loadScaffoldSpec(thinkState, targetSpace, targetRoot));
    if (!base) {
      return null;
    }

    const updated: ThinkStateScaffoldSpec = {
      ...base,
      spaceId: targetSpace,
      sourceRoot: targetRoot,
      thinkState,
      currentRootRuntime: req.selectedRuntime ?? base.currentRootRuntime ?? base.recommendedRuntime,
      currentLocalVerify: req.localVerify ?? base.currentLocalVerify ?? base.recommendedLocalVerify,
      configExistsOnDisk: true,
      configYaml: req.configYaml?.trim() ? req.configYaml : base.configYaml,
    };
    this.activeScaffoldSpec.set(updated);
    return updated;
  }

  public async prepareContainerInBackground(
    thinkState: string,
    spaceId?: string,
    sourceRoot?: string
  ): Promise<ContainerReadinessStatus | null> {
    const targetSpace = spaceId || this.activeSpaceId() || 'project-alpha';
    const targetRoot = (sourceRoot || this.activeChatSourceRoot() || 'main').trim();
    this.isPreparingContainer.set(true);
    await new Promise((resolve) => setTimeout(resolve, 180));
    const status: ContainerReadinessStatus = {
      spaceId: targetSpace,
      sourceRoot: targetRoot,
      thinkState,
      ready: true,
      state: 'ready',
      endpoint: '127.0.0.1:50051',
      image: `thinkspace/${thinkState}-plugin:latest`,
      message: 'Mock workbench container is ready.',
      requirements: [],
    };
    this.isPreparingContainer.set(false);
    this.containerReadiness.set(status);
    return status;
  }

  public async activatePreparedContainer(
    thinkState?: string,
    spaceId?: string,
    sourceRoot?: string
  ): Promise<ThinkStateScaffoldSpec | null> {
    const ready = this.containerReadiness();
    const targetSpace = spaceId || ready?.spaceId || this.activeSpaceId() || 'project-alpha';
    const targetState =
      thinkState || ready?.thinkState || this.activeThinkState() || 'typescript';
    const targetRoot =
      sourceRoot || ready?.sourceRoot || this.activeChatSourceRoot() || 'main';

    const updated = await this.saveScaffoldConfig(
      targetState,
      {
        sourceRoot: targetRoot,
        selectedRuntime: 'container',
      },
      targetSpace
    );
    this.containerReadiness.set(null);
    return updated;
  }

  public dismissContainerReadiness(): void {
    this.containerReadiness.set(null);
  }

  private applyThinkState(thinkState: string): void {
    const isCodeDomain =
      thinkState === 'golang' ||
      thinkState === 'typescript' ||
      thinkState === 'angular';
    this.activeThinkState.set(thinkState);
    this.hasChatRole.set(thinkState !== 'intake');
    this.supportsChallenge.set(isCodeDomain);
    this.defaultChallengeTrigger.set(isCodeDomain ? 'on_demand' : '');
    this.defaultChallengeRetention.set(isCodeDomain ? 'keep_on_fix' : '');
    this.shortcuts.set(
      thinkState === 'concept' ? MOCK_CONCEPT_SHORTCUTS : MOCK_GOLANG_SHORTCUTS
    );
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