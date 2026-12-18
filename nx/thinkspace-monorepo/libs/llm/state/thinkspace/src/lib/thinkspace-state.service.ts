import { Injectable, computed, inject, signal } from '@angular/core';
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
  ThinkStateScaffoldPreview,
  ThinkStateShortcut,
  buildFallbackCommandsFromShortcuts,
} from '@org/llm-domain-thinkspace';
import { ThinkspaceApiService } from '@org/llm-data-access-thinkspace';

@Injectable({ providedIn: 'root' })
export class ThinkspaceStateService {
  private api = inject(ThinkspaceApiService);

  public supportedThinkStates = signal<string[]>([]);
  public spaces = signal<Space[]>([]);
  public activeSpaceId = signal<string | null>(null);

  public chats = signal<ChatMeta[]>([]);
  public activeChatId = signal<string | null>(null);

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

  public spaceSettings = signal<SpaceSettings>(DEFAULT_SPACE_SETTINGS);
  public activeThinkState = signal<string>('intake');
  public hasChatRole = signal<boolean>(false);
  public supportsChallenge = signal<boolean>(false);
  public defaultChallengeTrigger = signal<ChallengeTrigger | ''>('');
  public defaultChallengeRetention = signal<ChallengeRetention | ''>('');
  public shortcuts = signal<ThinkStateShortcut[]>([]);
  public commands = signal<ComposerCommand[]>([]);

  public activeScaffoldPreview = signal<ThinkStateScaffoldPreview | null>(null);
  public containerReadiness = signal<ContainerReadinessStatus | null>(null);
  public isPreparingContainer = signal<boolean>(false);

  private loadChatsNonce = 0;
  private loadSettingsNonce = 0;
  private loadShortcutsNonce = 0;
  private loadScaffoldNonce = 0;
  private prepareContainerNonce = 0;

  constructor() {
    void this.loadAppConfig();
    void this.loadSpaces();
  }

  public async loadAppConfig(): Promise<string[]> {
    if (typeof this.api.getAppConfig !== 'function') {
      return this.supportedThinkStates();
    }
    try {
      const cfg = await this.api.getAppConfig();
      const states = cfg.supportedThinkStates || [];
      this.supportedThinkStates.set(states);
      return states;
    } catch (error) {
      console.error('Failed to load app config', error);
      return this.supportedThinkStates();
    }
  }

  public async loadSpaces(): Promise<void> {
    try {
      const parsed = (await this.api.getSpaces()).map((s) => ({
        id: s.id,
        name: s.name,
        isConfigured: Boolean(s.isConfigured),
      }));
      this.spaces.set(parsed);

      const currentActive = this.activeSpaceId();
      if (parsed.length > 0) {
        if (!currentActive || !parsed.some((s) => s.id === currentActive)) {
          await this.loadChats(parsed[0].id);
        }
      }
    } catch (error) {
      console.error('Failed to load spaces', error);
    }
  }

  public async createSpace(
    input: CreateSpaceInput,
    options?: { createInitialChat?: boolean; initialChatName?: string }
  ): Promise<{ space: Space; initialChat: ChatMeta | null } | null> {
    try {
      const info = await this.api.createSpace(input);
      const createdSpace: Space = {
        id: info.id,
        name: info.name || info.id,
        isConfigured: Boolean(info.isConfigured),
      };

      this.spaces.update((curr) => {
        const exists = curr.some((s) => s.id === createdSpace.id);
        return exists
          ? curr.map((s) => (s.id === createdSpace.id ? createdSpace : s))
          : [...curr, createdSpace];
      });

      this.loadChatsNonce++;
      this.activeSpaceId.set(createdSpace.id);
      this.chats.set([]);
      this.activeChatId.set(null);
      this.activeScaffoldPreview.set(null);
      this.containerReadiness.set(null);
      this.isPreparingContainer.set(false);

      let initialChat: ChatMeta | null = null;
      if (options?.createInitialChat) {
        initialChat = await this.createChat({
          name: options.initialChatName || '',
          ...(input.thinkState ? { activeThinkState: input.thinkState } : {}),
        });
      }

      return { space: createdSpace, initialChat };
    } catch (error) {
      console.error('Failed to create ThinkSpace', error);
      throw error;
    }
  }

  public async loadChats(
    spaceId: string,
    preferredChatId?: string | null
  ): Promise<void> {
    const reqNonce = ++this.loadChatsNonce;
    const spaceChanged = this.activeSpaceId() !== spaceId;
    this.activeSpaceId.set(spaceId);
    if (spaceChanged) {
      this.activeScaffoldPreview.set(null);
      this.containerReadiness.set(null);
      this.isPreparingContainer.set(false);
    }
    if (preferredChatId) {
      this.activeChatId.set(preferredChatId);
    }

    try {
      const chats = await this.api.getChats(spaceId);
      if (reqNonce !== this.loadChatsNonce || this.activeSpaceId() !== spaceId) {
        return;
      }

      this.chats.set(chats);
      const keepPreferred =
        preferredChatId && chats.some((c) => c.id === preferredChatId)
          ? preferredChatId
          : null;
      this.activeChatId.set(keepPreferred ?? (chats.length > 0 ? chats[0].id : null));
    } catch (error) {
      console.error(`Failed to load chats for space ${spaceId}`, error);
    }
  }

  public async createChat(input: string | CreateChatInput): Promise<ChatMeta | null> {
    const spaceId = this.activeSpaceId();
    if (!spaceId) {
      return null;
    }

    try {
      const created = await this.api.createChat(spaceId, input);
      if (this.activeSpaceId() !== spaceId) {
        return created;
      }

      this.chats.update((currentChats) => [created, ...currentChats]);
      this.activeChatId.set(created.id);
      return created;
    } catch (error) {
      console.error('Failed to create chat', error);
      return null;
    }
  }

  public async loadSpaceSettings(spaceId?: string): Promise<SpaceSettings> {
    const targetSpace = spaceId || this.activeSpaceId();
    if (!targetSpace) {
      return this.spaceSettings();
    }

    const reqNonce = ++this.loadSettingsNonce;
    try {
      const mapped = await this.api.getSpaceSettings(targetSpace);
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

    const mapped = await this.api.updateSpaceSettings(targetSpace, settings);
    if (this.activeSpaceId() === targetSpace) {
      this.spaceSettings.set(mapped);
    }
    return mapped;
  }

  public async loadShortcuts(options?: {
    spaceId?: string;
    chatId?: string | null;
    thinkState?: string;
    sourceRoot?: string;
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
    const targetChat = options?.chatId !== undefined ? options.chatId : this.activeChatId();

    try {
      const catalog = await this.api.getShortcuts(targetSpace, {
        chatId: targetChat,
        thinkState: options?.thinkState,
        sourceRoot: options?.sourceRoot,
      });
      if (reqNonce !== this.loadShortcutsNonce || this.activeSpaceId() !== targetSpace) {
        return this.shortcuts();
      }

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

  public async loadScaffoldPreview(
    thinkState?: string,
    spaceId?: string,
    sourceRoot?: string
  ): Promise<ThinkStateScaffoldPreview | null> {
    const targetSpace = spaceId || this.activeSpaceId();
    const targetState = (thinkState || this.activeThinkState() || '').trim();
    if (!targetSpace || !targetState) {
      return null;
    }

    const targetRoot = (sourceRoot || this.activeChatSourceRoot() || '').trim();
    const reqNonce = ++this.loadScaffoldNonce;
    try {
      const preview = await this.api.getScaffoldPreview(
        targetSpace,
        targetState,
        targetRoot || undefined
      );
      if (reqNonce === this.loadScaffoldNonce && this.activeSpaceId() === targetSpace) {
        this.activeScaffoldPreview.set(preview);
      }
      return preview;
    } catch (error) {
      console.error(`Failed to load scaffold preview for ${targetSpace}/${targetState}`, error);
      return null;
    }
  }

  public async saveScaffoldConfig(
    thinkState: string,
    req: SaveThinkStateConfigRequest,
    spaceId?: string
  ): Promise<ThinkStateScaffoldPreview | null> {
    const targetSpace = spaceId || this.activeSpaceId();
    const targetState = thinkState.trim();
    if (!targetSpace || !targetState) {
      return null;
    }

    const effectiveReq: SaveThinkStateConfigRequest = {
      ...req,
      sourceRoot: (req.sourceRoot || this.activeChatSourceRoot() || '').trim() || undefined,
    };

    const updated = await this.api.saveScaffoldConfig(targetSpace, targetState, effectiveReq);
    if (this.activeSpaceId() === targetSpace) {
      this.activeScaffoldPreview.set(updated);
      await this.loadShortcuts({
        spaceId: targetSpace,
        chatId: this.activeChatId(),
        thinkState: targetState,
        sourceRoot: effectiveReq.sourceRoot,
      });
    }
    return updated;
  }

  public async prepareContainerInBackground(
    thinkState: string,
    spaceId?: string,
    sourceRoot?: string
  ): Promise<ContainerReadinessStatus | null> {
    const targetSpace = spaceId || this.activeSpaceId();
    const targetState = thinkState.trim();
    if (!targetSpace || !targetState) {
      return null;
    }

    const targetRoot = (sourceRoot || this.activeChatSourceRoot() || '').trim();
    const reqNonce = ++this.prepareContainerNonce;
    this.isPreparingContainer.set(true);
    try {
      const status = await this.api.checkContainerReadiness(
        targetSpace,
        targetState,
        targetRoot || undefined
      );
      if (reqNonce === this.prepareContainerNonce && this.activeSpaceId() === targetSpace) {
        this.containerReadiness.set(status);
      }
      return status;
    } catch (error) {
      const failedStatus: ContainerReadinessStatus = {
        spaceId: targetSpace,
        ...(targetRoot ? { sourceRoot: targetRoot } : {}),
        thinkState: targetState,
        ready: false,
        message: error instanceof Error ? error.message : 'Container readiness check failed.',
      };
      if (reqNonce === this.prepareContainerNonce && this.activeSpaceId() === targetSpace) {
        this.containerReadiness.set(failedStatus);
      }
      return failedStatus;
    } finally {
      if (reqNonce === this.prepareContainerNonce) {
        this.isPreparingContainer.set(false);
      }
    }
  }

  public async activatePreparedContainer(
    thinkState?: string,
    spaceId?: string,
    sourceRoot?: string
  ): Promise<ThinkStateScaffoldPreview | null> {
    const ready = this.containerReadiness();
    const targetSpace = spaceId || ready?.spaceId || this.activeSpaceId() || '';
    const targetState = (thinkState || ready?.thinkState || this.activeThinkState() || '').trim();
    const targetRoot = (
      sourceRoot ||
      ready?.sourceRoot ||
      this.activeChatSourceRoot() ||
      ''
    ).trim();
    if (!targetSpace || !targetState) {
      return null;
    }

    const updated = await this.saveScaffoldConfig(
      targetState,
      {
        ...(targetRoot ? { sourceRoot: targetRoot } : {}),
        selectedRuntime: 'container',
        localSafeMode: false,
      },
      targetSpace
    );
    if (this.activeSpaceId() === targetSpace) {
      this.containerReadiness.set(null);
    }
    return updated;
  }

  public dismissContainerReadiness(): void {
    this.containerReadiness.set(null);
  }
}