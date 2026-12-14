import { Injectable, inject, signal } from '@angular/core';
import {
  ChallengeRetention,
  ChallengeTrigger,
  ChatMeta,
  ComposerCommand,
  DEFAULT_SPACE_SETTINGS,
  Space,
  SpaceSettings,
  ThinkStateShortcut,
  buildFallbackCommandsFromShortcuts,
} from '@org/llm-domain-thinkspace';
import { ThinkspaceApiService } from '@org/llm-data-access-thinkspace';

@Injectable({ providedIn: 'root' })
export class ThinkspaceStateService {
  private api = inject(ThinkspaceApiService);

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

  public async loadChats(
    spaceId: string,
    preferredChatId?: string | null
  ): Promise<void> {
    const reqNonce = ++this.loadChatsNonce;
    this.activeSpaceId.set(spaceId);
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

  public async createChat(name: string): Promise<void> {
    const spaceId = this.activeSpaceId();
    if (!spaceId) {
      return;
    }

    try {
      const created = await this.api.createChat(spaceId, name);
      if (this.activeSpaceId() !== spaceId) {
        return;
      }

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
}