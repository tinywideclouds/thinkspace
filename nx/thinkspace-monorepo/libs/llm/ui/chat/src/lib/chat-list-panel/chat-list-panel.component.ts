import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { ChatMeta, CreateChatInput } from '@org/llm-domain-thinkspace';
import { DEFAULT_SOURCE_ROOT_ID, SourceRoot } from '@org/llm-domain-workbench';

@Component({
  selector: 'llm-chat-list-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-list-panel.component.html',
  host: { class: 'flex flex-col h-full w-full overflow-hidden' },
})
export class ChatListPanelComponent {
  private newChatTitleInput = viewChild<ElementRef<HTMLInputElement>>('newChatTitleInput');

  public chats = input<ChatMeta[]>([]);
  public activeChatId = input<string | null>(null);
  public roots = input<ReadonlyArray<SourceRoot>>([]);
  public availableThinkStates = input<ReadonlyArray<string>>([]);
  public defaultSourceRoot = input<string>(DEFAULT_SOURCE_ROOT_ID);
  public defaultThinkState = input<string>('');

  public chatSelected = output<string>();
  public newChatCreated = output<string>();
  public newConfiguredChatCreated = output<CreateChatInput>();

  public isCreating = signal<boolean>(false);
  public showOptions = signal<boolean>(false);
  public draftTitle = signal<string>('');
  public draftSourceRoot = signal<string>(DEFAULT_SOURCE_ROOT_ID);
  public draftThinkState = signal<string>('');
  public draftFocusPrompt = signal<string>('');

  public effectiveRoots = computed<ReadonlyArray<SourceRoot>>(() => {
    const list = this.roots();
    return list.length > 0
      ? list
      : [{ id: DEFAULT_SOURCE_ROOT_ID, name: 'Main', thinkStates: [] }];
  });

  public selectableThinkStates = computed<string[]>(() =>
    this.availableThinkStates().filter((ts) => Boolean(ts && ts !== 'intake'))
  );

  constructor() {
    effect(() => {
      const inputEl = this.newChatTitleInput()?.nativeElement;
      if (this.isCreating() && inputEl) {
        queueMicrotask(() => inputEl.focus());
      }
    });
  }

  public startNewChat(withOptions = false): void {
    this.draftTitle.set('');
    this.draftSourceRoot.set(this.defaultSourceRoot() || DEFAULT_SOURCE_ROOT_ID);
    this.draftThinkState.set(
      withOptions && this.defaultThinkState() && this.defaultThinkState() !== 'intake'
        ? this.defaultThinkState()
        : ''
    );
    this.draftFocusPrompt.set('');
    this.showOptions.set(withOptions);
    this.isCreating.set(true);
  }

  public toggleOptionsExpanded(): void {
    this.showOptions.update((v) => !v);
  }

  public cancelNewChat(): void {
    this.isCreating.set(false);
    this.showOptions.set(false);
    this.draftTitle.set('');
    this.draftFocusPrompt.set('');
  }

  public onDraftInput(event: Event): void {
    this.draftTitle.set((event.target as HTMLInputElement).value);
  }

  public onDraftRootChange(event: Event): void {
    const rootId = (event.target as HTMLSelectElement).value || DEFAULT_SOURCE_ROOT_ID;
    this.draftSourceRoot.set(rootId);
    const matchedRoot = this.effectiveRoots().find((r) => r.id === rootId);
    if (matchedRoot && matchedRoot.thinkStates.length === 1 && !this.draftThinkState()) {
      this.draftThinkState.set(matchedRoot.thinkStates[0]);
    }
  }

  public onDraftThinkStateChange(event: Event): void {
    this.draftThinkState.set((event.target as HTMLSelectElement).value);
  }

  public onDraftFocusInput(event: Event): void {
    this.draftFocusPrompt.set((event.target as HTMLTextAreaElement).value);
  }

  public onTitleEnter(event: Event): void {
    event.preventDefault();
    this.submitNewChat();
  }

  public submitNewChat(): void {
    const trimmedTitle = this.draftTitle().trim();
    const chosenRoot = this.draftSourceRoot().trim();
    const chosenState = this.draftThinkState().trim();
    const focusPrompt = this.draftFocusPrompt().trim();
    const hasCustomOptions =
      this.showOptions() &&
      ((chosenRoot !== '' && chosenRoot !== DEFAULT_SOURCE_ROOT_ID) ||
        chosenState !== '' ||
        focusPrompt !== '');

    this.isCreating.set(false);
    this.showOptions.set(false);
    this.draftTitle.set('');
    this.draftFocusPrompt.set('');

    if (hasCustomOptions) {
      this.newConfiguredChatCreated.emit({
        name: trimmedTitle,
        ...(chosenRoot ? { sourceRoot: chosenRoot } : {}),
        ...(chosenState ? { activeThinkState: chosenState } : {}),
        ...(focusPrompt ? { focusPrompt } : {}),
      });
      return;
    }

    this.newChatCreated.emit(trimmedTitle);
  }
}