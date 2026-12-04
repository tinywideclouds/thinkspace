import { Injectable, signal, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import {
  ChallengeRetention,
  ChallengeTrigger,
  ComposerCommand,
  LLMFallbackConfig,
  LLMFallbackPolicy,
  SpaceSettings,
  ThinkStateShortcut,
} from '@org/llm-core-facade';

export interface Space {
  id: string;
  name: string;
  isConfigured: boolean;
}

export interface ChatMeta {
  id: string;
  name: string;
  createdAt: string;
}

interface ReviewPolicySettingsDTO {
  active: boolean;
  min_tokens: number;
  include_persona: boolean;
}

interface BundleSettingsDTO {
  max_working_memory_events?: number;
  include_mapbook_on_boot: boolean;
}

interface LLMFallbackSettingsDTO {
  disabled?: boolean;
  policy?: string;
  until?: string;
}

interface SpaceSettingsDTO {
  review_policy: ReviewPolicySettingsDTO;
  worker_review_policy: ReviewPolicySettingsDTO;
  bundle?: BundleSettingsDTO;
  llm_fallback?: LLMFallbackSettingsDTO;
  allow_guided_epic: boolean;
  allow_agentic_epic: boolean;
  guided_auto_continue_seconds: number;
  challenge_trigger?: ChallengeTrigger | '';
  challenge_retention?: ChallengeRetention | '';
}

export interface SpaceShortcutsDTO {
  thinkState: string;
  hasChatRole: boolean;
  supportsChallenge?: boolean;
  defaultChallengeTrigger?: ChallengeTrigger | '';
  defaultChallengeRetention?: ChallengeRetention | '';
  shortcuts: ThinkStateShortcut[];
  commands?: ComposerCommand[];
}

export const DEFAULT_SPACE_SETTINGS: SpaceSettings = {
  reviewPolicy: { active: true, minTokens: 200, includePersona: false },
  workerReviewPolicy: { active: true, minTokens: 200, includePersona: false },
  bundle: { maxWorkingMemoryEvents: 50, includeMapbookOnBoot: true },
  allowGuidedEpic: true,
  allowAgenticEpic: false,
  guidedAutoContinueSeconds: 300,
  challengeTrigger: '',
  challengeRetention: '',
};

function normalizeFallbackSlash(raw: string): string {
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

function buildFallbackCommandsFromShortcuts(params: {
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

function normalizeFallbackPolicy(raw?: string): LLMFallbackPolicy {
  switch ((raw || '').trim().toLowerCase()) {
    case 'ask':
      return 'ask';
    case 'always':
    case 'auto':
      return 'always';
    case 'lease':
      return 'lease';
    case 'disabled':
    case 'off':
    case 'never':
      return 'disabled';
    default:
      return '';
  }
}

function mapFromLLMFallbackDTO(dto?: LLMFallbackSettingsDTO): LLMFallbackConfig | undefined {
  if (!dto) {
    return undefined;
  }
  const policy = normalizeFallbackPolicy(dto.policy);
  const until = (dto.until || '').trim();
  const disabled = Boolean(dto.disabled);
  if (!disabled && !policy && !until) {
    return undefined;
  }
  return {
    ...(disabled ? { disabled: true } : {}),
    ...(policy ? { policy } : {}),
    ...(until ? { until } : {}),
  };
}

function mapToLLMFallbackDTO(cfg?: LLMFallbackConfig): LLMFallbackSettingsDTO | undefined {
  if (!cfg) {
    return undefined;
  }
  const policy = normalizeFallbackPolicy(cfg.policy);
  const until = (cfg.until || '').trim();
  const disabled = Boolean(cfg.disabled);
  if (!disabled && !policy && !until) {
    return undefined;
  }
  return {
    ...(disabled ? { disabled: true } : {}),
    ...(policy ? { policy } : {}),
    ...(until ? { until } : {}),
  };
}

function fromSpaceSettingsDTO(dto: SpaceSettingsDTO): SpaceSettings {
  const llmFallback = mapFromLLMFallbackDTO(dto.llm_fallback);
  return {
    reviewPolicy: {
      active: Boolean(dto.review_policy?.active),
      minTokens: dto.review_policy?.min_tokens ?? 200,
      includePersona: Boolean(dto.review_policy?.include_persona),
    },
    workerReviewPolicy: {
      active: Boolean(dto.worker_review_policy?.active),
      minTokens: dto.worker_review_policy?.min_tokens ?? 200,
      includePersona: Boolean(dto.worker_review_policy?.include_persona),
    },
    bundle: dto.bundle
      ? {
          maxWorkingMemoryEvents: dto.bundle.max_working_memory_events,
          includeMapbookOnBoot: Boolean(dto.bundle.include_mapbook_on_boot),
        }
      : undefined,
    ...(llmFallback ? { llmFallback } : {}),
    allowGuidedEpic: dto.allow_guided_epic ?? true,
    allowAgenticEpic: Boolean(dto.allow_agentic_epic),
    guidedAutoContinueSeconds: Math.max(0, dto.guided_auto_continue_seconds ?? 300),
    challengeTrigger: dto.challenge_trigger || '',
    challengeRetention: dto.challenge_retention || '',
  };
}

function toSpaceSettingsDTO(settings: SpaceSettings): SpaceSettingsDTO {
  const llmFallbackDto = mapToLLMFallbackDTO(settings.llmFallback);
  return {
    review_policy: {
      active: settings.reviewPolicy.active,
      min_tokens: settings.reviewPolicy.minTokens,
      include_persona: settings.reviewPolicy.includePersona,
    },
    worker_review_policy: {
      active: settings.workerReviewPolicy.active,
      min_tokens: settings.workerReviewPolicy.minTokens,
      include_persona: settings.workerReviewPolicy.includePersona,
    },
    bundle: settings.bundle
      ? {
          max_working_memory_events: settings.bundle.maxWorkingMemoryEvents,
          include_mapbook_on_boot: settings.bundle.includeMapbookOnBoot,
        }
      : undefined,
    ...(llmFallbackDto ? { llm_fallback: llmFallbackDto } : {}),
    allow_guided_epic: settings.allowGuidedEpic,
    allow_agentic_epic: settings.allowAgenticEpic,
    guided_auto_continue_seconds: Math.max(0, Math.round(settings.guidedAutoContinueSeconds)),
    challenge_trigger: settings.challengeTrigger || undefined,
    challenge_retention: settings.challengeRetention || undefined,
  };
}

@Injectable({ providedIn: 'root' })
export class ThinkspaceStateService {
  private httpClient = inject(HttpClient);

  public spaces = signal<Space[]>([]);
  public activeSpaceId = signal<string | null>(null);

  public chats = signal<ChatMeta[]>([]);
  public activeChatId = signal<string | null>(null);

  public spaceSettings = signal<SpaceSettings>(DEFAULT_SPACE_SETTINGS);
  public activeThinkState = signal<string>('intake');
  public hasChatRole = signal<boolean>(false);
  public supportsChallenge = signal<boolean>(false);
  public defaultChallengeTrigger = signal<ChallengeTrigger | ''>('');
  public defaultChallengeRetention = signal<ChallengeRetention | ''>('');
  public shortcuts = signal<ThinkStateShortcut[]>([]);
  public commands = signal<ComposerCommand[]>([]);

  constructor() {
    void this.loadSpaces();
  }

  public async loadSpaces(): Promise<void> {
    try {
      const response = await firstValueFrom(this.httpClient.get<Space[]>('/api/spaces'));
      this.spaces.set(response);

      const currentSpaces = this.spaces();
      if (currentSpaces.length > 0 && !this.activeSpaceId()) {
        const defaultSpaceId = currentSpaces[0].id;
        this.activeSpaceId.set(defaultSpaceId);
        await this.loadChats(defaultSpaceId);
      }
    } catch (error) {
      console.error('Failed to load spaces', error);
    }
  }

  public async loadChats(spaceId: string): Promise<void> {
    this.activeSpaceId.set(spaceId);
    try {
      const response = await firstValueFrom(
        this.httpClient.get<ChatMeta[]>(`/api/spaces/${encodeURIComponent(spaceId)}/chats`)
      );
      this.chats.set(response);

      const currentChats = this.chats();
      if (currentChats.length > 0) {
        this.activeChatId.set(currentChats[0].id);
      } else {
        this.activeChatId.set(null);
      }
    } catch (error) {
      console.error(`Failed to load chats for space ${spaceId}`, error);
    }
  }

  public async createChat(name: string): Promise<void> {
    const spaceId = this.activeSpaceId();
    if (!spaceId) {
      return;
    }

    try {
      const payload = name ? { name } : {};
      const response = await firstValueFrom(
        this.httpClient.post<ChatMeta>(`/api/spaces/${encodeURIComponent(spaceId)}/chats`, payload)
      );

      this.chats.update((currentChats) => [response, ...currentChats]);
      this.activeChatId.set(response.id);
    } catch (error) {
      console.error('Failed to create chat', error);
    }
  }

  public async loadSpaceSettings(spaceId?: string): Promise<SpaceSettings> {
    const targetSpace = spaceId || this.activeSpaceId();
    if (!targetSpace) {
      return this.spaceSettings();
    }

    try {
      const dto = await firstValueFrom(
        this.httpClient.get<SpaceSettingsDTO>(
          `/api/spaces/${encodeURIComponent(targetSpace)}/settings`
        )
      );
      const mapped = fromSpaceSettingsDTO(dto);
      this.spaceSettings.set(mapped);
      return mapped;
    } catch (error) {
      console.error(`Failed to load space settings for ${targetSpace}`, error);
      return this.spaceSettings();
    }
  }

  public async updateSpaceSettings(
    settings: SpaceSettings,
    spaceId?: string
  ): Promise<SpaceSettings> {
    const targetSpace = spaceId || this.activeSpaceId();
    if (!targetSpace) {
      return this.spaceSettings();
    }

    const dto = await firstValueFrom(
      this.httpClient.put<SpaceSettingsDTO>(
        `/api/spaces/${encodeURIComponent(targetSpace)}/settings`,
        toSpaceSettingsDTO(settings)
      )
    );
    const mapped = fromSpaceSettingsDTO(dto);
    this.spaceSettings.set(mapped);
    return mapped;
  }

  public async loadShortcuts(options?: {
    spaceId?: string;
    chatId?: string | null;
    thinkState?: string;
  }): Promise<ThinkStateShortcut[]> {
    const targetSpace = options?.spaceId || this.activeSpaceId();
    if (!targetSpace) {
      this.shortcuts.set([]);
      this.commands.set([]);
      this.supportsChallenge.set(false);
      this.defaultChallengeTrigger.set('');
      this.defaultChallengeRetention.set('');
      return [];
    }

    let params = new HttpParams();
    const targetChat = options?.chatId !== undefined ? options.chatId : this.activeChatId();
    if (targetChat) {
      params = params.set('chat_id', targetChat);
    }
    if (options?.thinkState) {
      params = params.set('think_state', options.thinkState);
    }

    try {
      const resp = await firstValueFrom(
        this.httpClient.get<SpaceShortcutsDTO>(
          `/api/spaces/${encodeURIComponent(targetSpace)}/shortcuts`,
          { params }
        )
      );
      const hasChatRole = Boolean(resp.hasChatRole);
      const shortcuts = resp.shortcuts || [];
      const currentSettings = this.spaceSettings();

      this.activeThinkState.set(resp.thinkState || 'intake');
      this.hasChatRole.set(hasChatRole);
      this.supportsChallenge.set(Boolean(resp.supportsChallenge));
      this.defaultChallengeTrigger.set(resp.defaultChallengeTrigger || '');
      this.defaultChallengeRetention.set(resp.defaultChallengeRetention || '');
      this.shortcuts.set(shortcuts);
      this.commands.set(
        Array.isArray(resp.commands)
          ? resp.commands
          : buildFallbackCommandsFromShortcuts({
              shortcuts,
              hasChatRole,
              allowGuidedEpic: currentSettings.allowGuidedEpic,
              allowAgenticEpic: currentSettings.allowAgenticEpic,
            })
      );
      return shortcuts;
    } catch (error) {
      console.error(`Failed to load shortcuts for space ${targetSpace}`, error);
      return this.shortcuts();
    }
  }
}