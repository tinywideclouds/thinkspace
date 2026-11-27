import { Injectable, signal } from '@angular/core';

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
}