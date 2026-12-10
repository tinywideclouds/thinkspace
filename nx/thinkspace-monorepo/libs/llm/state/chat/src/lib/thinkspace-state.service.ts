import { Injectable, signal, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import {
  ChallengeRetention,
  ChallengeTrigger,
  ChatMeta,
  ComposerCommand,
  RestFacade,
  SpaceSettings,
  ThinkStateShortcut,
} from '@org/llm-core-facade';

export interface Space {
  id: string;
  name: string;
  isConfigured: boolean;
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

  private loadChatsNonce = 0;
  private loadSettingsNonce = 0;
  private loadShortcutsNonce = 0;

  constructor() {
    void this.loadSpaces();
  }

  public async loadSpaces(): Promise<void> {
    try {
      const raw = await firstValueFrom(this.httpClient.get<unknown>('/api/spaces'));
      const parsed = RestFacade.parseSpaces(raw).map((s) => ({
        id: s.id,
        name: s.name,
        isConfigured: Boolean(s.isConfigured),
      }));
      this.spaces.set(parsed);

      const currentSpaces = this.spaces();
      if (currentSpaces.length > 0 && !this.activeSpaceId()) {
        const defaultSpaceId = currentSpaces[0].id;
        await this.loadChats(defaultSpaceId);
      }
    } catch (error) {
      console.error('Failed to load spaces', error);
    }
  }

  public async loadChats(spaceId: string): Promise<void> {
    const reqNonce = ++this.loadChatsNonce;
    this.activeSpaceId.set(spaceId);

    try {
      const raw = await firstValueFrom(
        this.httpClient.get<unknown>(`/api/spaces/${encodeURIComponent(spaceId)}/chats`)
      );
      if (reqNonce !== this.loadChatsNonce || this.activeSpaceId() !== spaceId) {
        return;
      }

      const chats = RestFacade.parseChatList(raw);
      this.chats.set(chats);
      this.activeChatId.set(chats.length > 0 ? chats[0].id : null);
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
      const body = RestFacade.buildCreateChatBody(name);
      const raw = await firstValueFrom(
        this.httpClient.post<unknown>(`/api/spaces/${encodeURIComponent(spaceId)}/chats`, body)
      );
      if (this.activeSpaceId() !== spaceId) {
        return;
      }

      const created = RestFacade.parseChatMeta(raw);
      this.chats.update((currentChats) => [created, ...currentChats]);
      this.activeChatId.set(created.id);
    } catch (error) {
      console.error('Failed to create chat', error);
    }
  }

  public async loadSpaceSettings(spaceId?: string): Promise<SpaceSettings> {
    const targetSpace = spaceId || this.activeSpaceId();
    if (!targetSpace) {
      return this.spaceSettings();
    }

    const reqNonce = ++this.loadSettingsNonce;
    try {
      const raw = await firstValueFrom(
        this.httpClient.get<unknown>(
          `/api/spaces/${encodeURIComponent(targetSpace)}/settings`
        )
      );
      const mapped = RestFacade.parseSpaceSettings(raw);
      if (reqNonce === this.loadSettingsNonce && this.activeSpaceId() === targetSpace) {
        this.spaceSettings.set(mapped);
      }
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

    const raw = await firstValueFrom(
      this.httpClient.put<unknown>(
        `/api/spaces/${encodeURIComponent(targetSpace)}/settings`,
        RestFacade.buildSpaceSettingsBody(settings)
      )
    );
    const mapped = RestFacade.parseSpaceSettings(raw);
    if (this.activeSpaceId() === targetSpace) {
      this.spaceSettings.set(mapped);
    }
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

    const reqNonce = ++this.loadShortcutsNonce;
    let params = new HttpParams();
    const targetChat = options?.chatId !== undefined ? options.chatId : this.activeChatId();
    if (targetChat) {
      params = params.set('chat_id', targetChat);
    }
    if (options?.thinkState) {
      params = params.set('think_state', options.thinkState);
    }

    try {
      const raw = await firstValueFrom(
        this.httpClient.get<unknown>(
          `/api/spaces/${encodeURIComponent(targetSpace)}/shortcuts`,
          { params }
        )
      );
      if (reqNonce !== this.loadShortcutsNonce || this.activeSpaceId() !== targetSpace) {
        return this.shortcuts();
      }

      const catalog = RestFacade.parseSpaceShortcuts(raw);
      const hasChatRole = Boolean(catalog.hasChatRole);
      const shortcuts = catalog.shortcuts || [];
      const currentSettings = this.spaceSettings();

      this.activeThinkState.set(catalog.thinkState || 'intake');
      this.hasChatRole.set(hasChatRole);
      this.supportsChallenge.set(Boolean(catalog.supportsChallenge));
      this.defaultChallengeTrigger.set(catalog.defaultChallengeTrigger || '');
      this.defaultChallengeRetention.set(catalog.defaultChallengeRetention || '');
      this.shortcuts.set(shortcuts);
      this.commands.set(
        catalog.commands && catalog.commands.length > 0
          ? catalog.commands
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