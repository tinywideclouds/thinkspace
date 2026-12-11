import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  effect,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { ChatMeta } from '@org/llm-domain-thinkspace';

@Component({
  selector: 'llm-chat-list-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'flex flex-col h-full w-full overflow-hidden' },
  template: `
    <header class="px-3.5 py-2 bg-gray-50 border-b border-gray-200 flex items-center justify-between gap-2 shrink-0">
      <strong
        style="font-size: calc(0.72rem * var(--llm-font-scale, 1))"
        class="font-bold uppercase tracking-wider text-gray-700 truncate">
        Conversations
      </strong>

      <button
        type="button"
        (click)="startNewChat()"
        aria-label="New conversation"
        style="font-size: calc(0.66rem * var(--llm-font-scale, 1))"
        class="px-2.5 py-1 rounded-md font-bold bg-blue-600 hover:bg-blue-700 text-white cursor-pointer transition-colors">
        + New Chat
      </button>
    </header>

    <div class="flex-1 overflow-y-auto p-3 flex flex-col gap-2">
      @if (isCreating()) {
        <div class="p-2.5 rounded-lg bg-blue-50/70 border border-blue-200 flex flex-col gap-2">
          <input
            #newChatTitleInput
            type="text"
            aria-label="New chat title"
            [value]="draftTitle()"
            (input)="onDraftInput($event)"
            (keydown.enter)="submitNewChat()"
            (keydown.escape)="cancelNewChat()"
            placeholder="Chat title (optional)..."
            class="w-full px-2.5 py-1.5 text-xs bg-white border border-blue-300 rounded-md focus:outline-none focus:ring-2 focus:ring-blue-500" />
          <div class="flex items-center justify-end gap-1.5">
            <button
              type="button"
              (click)="cancelNewChat()"
              class="px-2 py-1 text-[11px] font-semibold text-gray-600 hover:text-gray-900 bg-white border border-gray-200 rounded cursor-pointer">
              Cancel
            </button>
            <button
              type="button"
              (click)="submitNewChat()"
              class="px-2.5 py-1 text-[11px] font-bold text-white bg-blue-600 hover:bg-blue-700 rounded cursor-pointer">
              Create
            </button>
          </div>
        </div>
      }

      @if (chats().length === 0) {
        <div class="p-6 text-center text-xs text-gray-400 italic">
          No conversations in this space yet. Click <strong>+ New Chat</strong> to start one.
        </div>
      } @else {
        <div class="flex flex-col gap-1">
          @for (chat of chats(); track chat.id) {
            @let isCurrent = activeChatId() === chat.id;
            <button
              type="button"
              (click)="chatSelected.emit(chat.id)"
              [class]="isCurrent
                ? 'w-full text-left px-3 py-2 rounded-lg border transition-all cursor-pointer flex items-center justify-between gap-2 bg-blue-50/90 border-blue-300 text-blue-950 font-bold shadow-2xs'
                : 'w-full text-left px-3 py-2 rounded-lg border transition-all cursor-pointer flex items-center justify-between gap-2 bg-white border-gray-200 hover:border-blue-200 hover:bg-gray-50 text-gray-800 font-medium'">
              <div class="min-w-0 flex-1 flex flex-col gap-0.5">
                <span
                  style="font-size: calc(0.76rem * var(--llm-font-scale, 1))"
                  class="truncate">
                  {{ chat.name || chat.id }}
                </span>
                @if (chat.createdAt) {
                  <span class="text-[10px] font-mono text-gray-400 truncate">
                    {{ chat.createdAt.slice(0, 10) }}
                  </span>
                }
              </div>
              @if (isCurrent) {
                <span class="w-2 h-2 rounded-full bg-blue-600 shrink-0"></span>
              }
            </button>
          }
        </div>
      }
    </div>
  `,
})
export class ChatListPanelComponent {
  private newChatTitleInput = viewChild<ElementRef<HTMLInputElement>>('newChatTitleInput');

  public chats = input<ChatMeta[]>([]);
  public activeChatId = input<string | null>(null);

  public chatSelected = output<string>();
  public newChatCreated = output<string>();

  public isCreating = signal<boolean>(false);
  public draftTitle = signal<string>('');

  constructor() {
    effect(() => {
      const inputEl = this.newChatTitleInput()?.nativeElement;
      if (this.isCreating() && inputEl) {
        queueMicrotask(() => inputEl.focus());
      }
    });
  }

  public startNewChat(): void {
    this.draftTitle.set('');
    this.isCreating.set(true);
  }

  public cancelNewChat(): void {
    this.isCreating.set(false);
    this.draftTitle.set('');
  }

  public onDraftInput(event: Event): void {
    this.draftTitle.set((event.target as HTMLInputElement).value);
  }

  public submitNewChat(): void {
    const trimmed = this.draftTitle().trim();
    this.isCreating.set(false);
    this.draftTitle.set('');
    this.newChatCreated.emit(trimmed);
  }
}