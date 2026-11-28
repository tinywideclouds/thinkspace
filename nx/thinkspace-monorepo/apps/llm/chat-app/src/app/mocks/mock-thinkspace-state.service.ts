import { Injectable, signal } from '@angular/core';
import { SpaceSettings, ThinkStateShortcut } from '@org/llm-core-facade';
import { DEFAULT_SPACE_SETTINGS } from '@org/llm-state-chat';

const MOCK_GOLANG_SHORTCUTS: ThinkStateShortcut[] = [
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

@Injectable({ providedIn: 'root' })
export class MockThinkspaceStateService {
  private chatSeq = 2;

  public activeSpaceId = signal<string | null>('project-alpha');
  public activeChatId = signal<string | null>('chat-1');

  public spaces = signal([
    { id: 'project-alpha', name: 'Alpha Project (Mock)', isConfigured: true },
    { id: 'project-beta', name: 'Beta Project (Mock)', isConfigured: false },
  ]);

  public chats = signal([
    {
      id: 'chat-1',
      name: 'Refactoring Timeline',
      createdAt: Temporal.Now.instant().toString(),
    },
    {
      id: 'chat-2',
      name: 'Database Migration',
      createdAt: Temporal.Now.instant().toString(),
    },
  ]);

  public spaceSettings = signal<SpaceSettings>({ ...DEFAULT_SPACE_SETTINGS });
  public activeThinkState = signal<string>('golang');
  public hasChatRole = signal<boolean>(true);
  public shortcuts = signal<ThinkStateShortcut[]>(MOCK_GOLANG_SHORTCUTS);

  public loadSpaces(): void {
    console.log('[MockThinkspaceStateService] Intercepted loadSpaces()');
  }

  public loadChats(spaceId: string): void {
    this.activeSpaceId.set(spaceId);
    console.log(`[MockThinkspaceStateService] Intercepted loadChats(${spaceId})`);
  }

  public async createChat(name: string): Promise<void> {
    this.chatSeq += 1;
    const newChat = {
      id: `chat-${this.chatSeq}`,
      name: name.trim() || 'New Mock Chat',
      createdAt: Temporal.Now.instant().toString(),
    };
    this.chats.update((current) => [newChat, ...current]);
    this.activeChatId.set(newChat.id);
  }

  public async loadSpaceSettings(_spaceId?: string): Promise<SpaceSettings> {
    return this.spaceSettings();
  }

  public async updateSpaceSettings(settings: SpaceSettings): Promise<SpaceSettings> {
    this.spaceSettings.set({ ...settings });
    return this.spaceSettings();
  }

  public async loadShortcuts(_options?: {
    spaceId?: string;
    chatId?: string | null;
    thinkState?: string;
  }): Promise<ThinkStateShortcut[]> {
    return this.shortcuts();
  }
}